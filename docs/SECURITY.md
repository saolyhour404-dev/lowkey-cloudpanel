# L0wkey Cloudpanel — Security Model

Security is a primary requirement of L0wkey Cloudpanel. This document describes the
threat model, implemented controls, and operational expectations.

## 1. Threat model

| Asset | Threat | Mitigation |
|-------|--------|-----------|
| Administrator accounts | Credential stuffing, brute force, session theft | Argon2id, login rate limiting, HttpOnly+SameSite session cookies, session revocation, optional TOTP 2FA, audit logging |
| API access | CSRF, token leakage | SameSite cookies + double-submit CSRF header, opaque API tokens stored as SHA-256 hashes, scope checks, security headers |
| Control plane ↔ Agent channel | Impersonation, MITM, replay, rogue nodes | Mutual TLS 1.3 with platform CA, per-node client certificates, serial-based CRL check on every handshake, node disable/credential revocation, certificate rotation |
| Node enrollment | Token theft/replay | Short-lived (15 min default), single-use, hashed enrollment tokens; token exchanged once for a certificate; CSR private key generated on the node |
| Secrets (env vars, DB passwords, registry creds, cert keys, webhook secrets) | Database exfiltration | AES-256-GCM envelope encryption at rest with a 256-bit master key kept outside the database (`/opt/lowkey/config/master.key`, 0600) |
| Container workloads | Container escape, host access, privilege escalation | Non-root user by default, `no-new-privileges`, dropped capabilities, CPU/memory limits, never mount the Docker socket, only the declared app port is published (loopback for Caddy + one random public port on the first replica for the default access URL, opened in UFW), dedicated bridge network |
| Build pipeline | Malicious repositories / Dockerfiles | Treated as untrusted: builds run in isolated BuildKit containers, never on the API host; git clone uses `https` only with protocol restrictions; user-supplied build fields validated and never interpolated into shell strings unsafely |
| File manager / volumes | Path traversal, symlink escape | Canonical path checks against managed roots on both API and agent, symlink resolution checks, size limits, no execution |
| Agent API | Unauthorized Docker access | No public Agent API; command channel is outbound mTLS; local status listener bound to loopback with mTLS; fixed allow-listed methods, no arbitrary shell |
| Control plane | SSRF, command injection | Outgoing webhook URLs resolved and checked against private/link-local/metadata ranges; all process execution uses `exec.Command` with fixed binaries and validated arguments (never `sh -c` with user input) |
| Webhooks | Forged GitHub pushes | HMAC-SHA256 verification of `X-Hub-Signature-256` with constant-time compare |
| Backups | Data exposure | Archives written 0600 on the control plane; S3 uploads use HTTPS when `use_ssl` is enabled (default) — enable default bucket encryption / SSE on the bucket since the platform does not request server-side encryption itself; backups contain secrets (master key, CA key) and are documented as highly sensitive |

## 2. Authentication

- **Administrators only.** No public registration. The first administrator is created
  through a one-time setup endpoint that atomically refuses once any administrator
  exists (or seeded by the installer from environment variables).
- **Passwords**: Argon2id (time=1, memory=64 MiB, threads=4, 16-byte salt, 32-byte key).
  Minimum 12 characters enforced by validation. Passwords are never logged.
- **Sessions**: 256-bit random opaque tokens. Only SHA-256 hashes are stored. Cookie
  `lk_session`: `HttpOnly`, `SameSite=Lax`, `Secure` when the public URL is HTTPS,
  `Path=/`. Default lifetime 12 hours (sliding on use, absolute cap 7 days). Every
  session lists device/IP/user agent and can be revoked.
- **CSRF**: On login a random CSRF token is stored per session and also set in the
  non-HttpOnly `lk_csrf` cookie. Every state-changing request authenticated by cookie
  must send `X-CSRF-Token` matching the session's stored token (constant-time compare).
  API token requests are exempt (not ambient credentials).
- **2FA**: TOTP (RFC 6238, SHA-1, 6 digits, 30s period) with ±1 step skew. Secret is
  encrypted at rest. Enabling requires a valid code; disabling requires the password.
- **API tokens**: `lk_<prefix>_<secret>`; only SHA-256 hashes (plus an 8-character lookup
  prefix) are stored; scoped (`read`, `deploy`, `admin`), optional expiry, last-used
  tracking, revocable. Token scopes can never exceed the owning administrator's role.
- **Login throttling**: Redis fixed-window counters — `POST /auth/login` allows 30 requests
  per 15 minutes per IP and 8 per 5 minutes per IP+account; `/auth/login/2fa` allows 20 per
  5 minutes per IP; `/auth/setup` 10 per 15 minutes; `/agent/enroll` 10 per 5 minutes.
  Exceeding a limit returns 429 with `Retry-After`. Failed password checks add a 250 ms
  delay. Unknown-account and wrong-password responses are identical (no user enumeration).
- **Roles (RBAC)**: `owner`, `admin`, `operator`, `viewer`. Permission checks go through
  the `authz.RoleCan(role, permission)` and `authz.ScopesCan(scopes, permission)` matrices
  (`read`, `deploy`, `operate`, `manage`, `admin`) so finer-grained roles can be added.

## 3. Transport & headers

- Public traffic terminates at Caddy with TLS (automatic Let's Encrypt or imported certs).
- API security headers on all responses: `X-Content-Type-Options: nosniff`,
  `X-Frame-Options: DENY`, `Referrer-Policy: no-referrer`,
  `Permissions-Policy: camera=(), microphone=(), geolocation=(), payment=()`,
  `Cross-Origin-Opener-Policy: same-origin`, `Cross-Origin-Resource-Policy: same-origin`,
  `Content-Security-Policy: default-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'`,
  and `Strict-Transport-Security: max-age=31536000; includeSubDomains`.
- Next.js sets CSP, `X-Content-Type-Options`, `X-Frame-Options: DENY`,
  `Referrer-Policy: strict-origin-when-cross-origin` and `Permissions-Policy` for the
  dashboard (`connect-src` limited to self and `ws:`/`wss:`; no `unsafe-eval` in production).
- CORS is not enabled; the dashboard is same-origin via Caddy/Next rewrites.
- WebSocket upgrades validate `Origin` against the configured public URL (and explicit
  `LOWKEY_ALLOWED_ORIGINS`) and require an authenticated session or agent certificate.

## 4. Secrets at rest

- Master key: 32 random bytes, base64 in `LOWKEY_ENCRYPTION_KEY` or
  `/opt/lowkey/config/master.key` (mode 0600). Never stored in the database.
- Ciphertext format: `v1:` + base64(nonce(12) || AES-256-GCM ciphertext+tag), with a fresh
  random nonce for every encryption. Decryption rejects unknown prefixes, truncated or
  tampered ciphertexts (GCM authentication).
- Encrypted fields: application/worker env var values, database passwords, registry
  passwords, GitHub App private key/client secret/webhook secret, notification channel
  configs, incoming/outgoing webhook secrets, SSH private keys, imported TLS private
  keys, TOTP secrets, S3 credentials for backup schedules.
- API responses never return secret values by default. Environment variables marked
  secret are masked; revealing requires an explicit, audited `POST .../reveal` call.

## 5. PKI & mTLS

- Platform root CA: ECDSA P-256, 10-year validity, generated on first start into
  `<config>/ca/ca.key` (0600) and `ca.crt`. Agents embed `ca.crt` as their trust root.
- Gateway server certificate: signed by the CA, SANs = public hostname, `localhost`,
  and any `LOWKEY_AGENT_GATEWAY_IPS`. Rotated automatically when < 30 days remain.
- Node certificates: ECDSA P-256 keys generated on the node; CSR signed by the CA with
  CN = node UUID, EKU = ClientAuth, 365-day validity, random 128-bit serial.
- Revocation: serials stored in `node_credentials`. The gateway's TLS verification
  callback checks each presented certificate against the database (short TTL cache)
  and rejects unknown or revoked serials. Revoking credentials disconnects live
  sessions immediately. Rotation issues a new serial and revokes the old one.
- The CA private key never leaves the control-plane host.

## 6. Agent hardening

- Agent runs as root (it needs the Docker socket and managed host paths under
  `/opt/lowkey`) under systemd with `Restart=always` and a stop timeout. Process sandboxing
  on the agent unit is intentionally minimal (`NoNewPrivileges=false`, `ProtectSystem=false`)
  because it manages containers and host directories; compromise containment relies on the
  fixed protocol, local re-validation of every request, and host firewall.
- The control-plane → agent protocol is an explicit allow-list of operations. Shell
  execution exists only for the administrator-authorized functions (interactive
  container terminal, cron/one-off commands inside containers) and is audited.
- Firewall tasks validate port numbers (1–65535), protocol (`tcp`/`udp`), action
  (`allow`/`deny`/`limit`) and CIDR sources, then execute `ufw` directly with argument
  arrays. The SSH port can never be denied by platform-managed rules.
- Git clones are restricted to `https://` URLs, using `GIT_TERMINAL_PROMPT=0`,
  `protocol.ext.allow=never`, `protocol.file.allow=never`, and `--` separators.
- File operations resolve symlinks and confirm the final path stays inside the
  managed root (`/opt/lowkey/data/volumes`, `/opt/lowkey/data/databases`).
- Agent self-update always verifies the SHA-256 checksum before swapping binaries. When an
  Ed25519 public key (base64) is installed at `/etc/lowkey/agent/update.pub`, a valid
  signature is mandatory; an update command without a signature is refused. If no key file
  exists, signature verification is only performed when the control plane supplies one
  (and fails because no key is installed).

## 7. Container isolation

- Application containers: `--user` defaults to `1000:1000` (image override possible
  via `run_as_user`), `--security-opt no-new-privileges`, capabilities dropped
  (`ALL`, adding only `NET_BIND_SERVICE` when needed), `--cap-drop ALL` default,
  `--pids-limit`, CPU/memory limits, `--restart unless-stopped`.
- No container receives `/var/run/docker.sock`. Compose files are inspected on the agent
  and rejected if they request privileged mode, added capabilities, host network/PID/IPC,
  or host root mounts, unless the administrator explicitly enables `allow_privileged` on
  the application (audited).
- Databases are not published to the host by default. Enabling external access
  publishes only the database port and adds a warning plus an audit entry.
- Uploaded archives: extracted with path validation (zip-slip protection), size limits,
  and symlink rejection.

## 8. Cloud metadata & SSRF protection

- Outgoing webhooks and notification channels: URL must be `http(s)`; the host is
  resolved and every resolved IP is checked against loopback, private, link-local
  (including `169.254.169.254`), CGNAT, multicast and unspecified ranges. A system
  setting (`allow_private_webhooks`) can explicitly allow private destinations for
  private deployments (audited).
- No API endpoint fetches arbitrary administrator-supplied URLs server-side except
  webhook tests, which apply the above checks. DNS verification only performs DNS
  lookups. GitHub requests only go to the fixed GitHub API base URL.
- Private registry credentials are sent only to the worker node that performs the pull.

## 9. Audit logging

Security-relevant and mutating actions are written to `audit_logs` with actor, action,
resource, metadata, IP and user agent. Login failures and security events are recorded
even without an authenticated session. Audit logs are immutable via the API (no update
or delete endpoints) and are pruned only by the retention job.

## 10. Backups

- Archives are written with mode 0600. Platform backups include `pg_dump`, platform
  configuration (including the master key and CA key so secrets are recoverable) and a
  manifest. Treat backup artifacts as highly sensitive; store them encrypted.
- Backups are verified (SHA-256 + archive integrity) before being marked `verified`.
- Restores require explicit confirmation and are audited.

## 11. Operational checklist for administrators

1. Use a domain with HTTPS for the dashboard; IP-only access is HTTP and explicitly
   flagged as insecure in the UI.
2. Restrict the agent gateway port (8443) to worker-node IPs with the host firewall.
3. Keep `/opt/lowkey/config` mode 0700 and owned only by the `lowkey` service account (it
   holds the master key, CA private key and database/Redis passwords).
4. Enable 2FA for every administrator account.
5. Store backup artifacts in encrypted storage; test restores periodically.
6. Rotate node certificates (Servers / Nodes → node → Actions → Rotate certificate) and
   revoke credentials for decommissioned nodes.
7. Review Security Events and the Activity audit trail regularly.
8. Put a release public key in `update.conf` / pass `--public-key` to the installers so
   release manifests are signature-verified on update; put an `update.pub` key on nodes to
   require signed agent self-updates.

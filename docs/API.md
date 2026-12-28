# L0wkey Cloudpanel — API Guide

The control plane exposes a JSON REST API under `/api/v1` plus three WebSocket endpoints. The
machine-readable contract is **`services/api/openapi.yaml`**, embedded into the binary and served at
`GET /api/v1/openapi.yaml` (linked from **Developer Tools → API & Webhooks → API reference**).

- Base URL: `https://<panel-host>/api/v1` (same origin as the dashboard; Caddy routes `/api/*` to the Go API).
- Content type: `application/json` for requests and responses (binary endpoints excepted).
- Timestamps are RFC 3339 UTC; IDs are UUIDs unless noted.

## Authentication

### Browser sessions (dashboard)

1. `POST /auth/login` with `{ "email", "password" }`.
   - If TOTP is enabled on the account and no `code` is supplied, the response is
     `{ "requires_2fa": true, "challenge_token": "..." }` (valid 5 minutes, single use).
     Complete with `POST /auth/login/2fa` `{ "challenge_token", "code" }`.
2. On success the API sets two cookies:
   - `lk_session` — HttpOnly, SameSite=Lax, `Secure` when the public URL is HTTPS. Opaque 256-bit
     token; only its SHA-256 hash is stored.
   - `lk_csrf` — readable by JavaScript, bound to the session.
3. **Every** state-changing request (`POST`, `PUT`, `PATCH`, `DELETE`) made with the session cookie
   must include `X-CSRF-Token: <value of lk_csrf>`. Requests without it are rejected (`403 csrf_invalid`).
4. `POST /auth/logout` revokes the session. Sessions expire after `LOWKEY_SESSION_TTL_HOURS` (12h)
   idle or `LOWKEY_SESSION_MAX_HOURS` (168h) absolute.

Login, setup and 2FA endpoints are rate limited per IP and per account; failures are recorded in the
audit log (`auth.login_failed`) and return `429` with `Retry-After` when exceeded.

### API tokens (CLI, CI, integrations)

Create tokens in **Developer Tools → API & Webhooks → API tokens** (or `POST /auth/api-tokens` from a
browser session). The full token is shown once: `lk_<8-char prefix>_<secret>`. Only its SHA-256 hash
and lookup prefix are stored.

```
Authorization: Bearer lk_ab12cd34_<43-char secret>
```

| Scope | Grants |
|-------|--------|
| `read` | Read everything the account can read |
| `deploy` | `read` + deployments, rollbacks, cron runs, and workload operations (start/stop/restart, backups, restores, env vars, files) |
| `admin` | Full access (only owners/admins may issue it) |

Token permissions never exceed the role of the administrator who owns the token. Tokens bypass CSRF
(they are not attached automatically by browsers). Revoke with `DELETE /auth/api-tokens/{id}`;
`last_used_at` tracks usage. Invalid/revoked/expired tokens return `401`.

### Roles

| Role | Permissions |
|------|-------------|
| `owner` | All, including managing other owners |
| `admin` | All (`read`, `deploy`, `operate`, `manage`, `admin`) |
| `operator` | `read`, `deploy`, `operate`, `manage` (no platform settings / admin accounts) |
| `viewer` | `read` |

## Errors

```json
{ "error": { "code": "validation_error", "message": "Please correct the highlighted fields.", "fields": { "name": "Name is required." } } }
```

| HTTP | Typical `code` | Meaning |
|------|----------------|---------|
| 400 | `bad_request` | Malformed JSON or invalid input |
| 401 | `unauthorized`, `invalid_credentials`, `invalid_2fa_code`, `challenge_expired` | Not authenticated |
| 403 | `forbidden`, `csrf_invalid`, `origin_not_allowed`, `invalid_token` | Missing permission, bad CSRF header or disallowed WebSocket origin |
| 404 | `not_found` | Unknown resource or route |
| 405 | `method_not_allowed` | Wrong HTTP method |
| 409 | `conflict` | State conflict (already deploying, node offline, project not empty, duplicate email, …) |
| 413 | `payload_too_large` | Upload above the limit |
| 422 | `validation_error` / domain codes | Validation failure (`fields` present) or failed backup verification |
| 429 | `rate_limited` | Too many requests (`Retry-After` header) |
| 500 | `internal_error` | Unexpected server error (details only in server logs) |
| 502/503 | `agent_error`, `delivery_failed` | Node agent failed/unreachable or outbound delivery failed |

## Rate limits

- `POST /auth/setup`: 10 per 15 min per IP.
- `POST /auth/login`: 30 per 15 min per IP and 8 per 5 min per IP+account.
- `POST /auth/login/2fa`: 20 per 5 min per IP.
- `/agent/enroll`: 10 per 5 min per IP.
- Authenticated API endpoints share a generous per-principal limiter to absorb runaway clients.

Limits are implemented with Redis counters and return `429` with `Retry-After`.

## Pagination & filtering

List endpoints accept `limit` (default 50, max 200 in most handlers) and `offset`. List responses
return a named array plus `total` where pagination is supported (`/activity`, `/logs`,
`/notifications`, `/deployments`). Filters are documented per endpoint in `openapi.yaml` and the
in-app reference.

## Core workflows (examples)

### First-run setup

```bash
curl -s https://panel.example.com/api/v1/auth/setup-status
# {"needs_setup":true,"secure_transport":true}

curl -s -c cookies.txt -X POST https://panel.example.com/api/v1/auth/setup \
  -H 'Content-Type: application/json' \
  -d '{"name":"Owner","email":"owner@example.com","password":"a-long-passphrase"}'
```

The response sets the session cookies and returns `csrf_token`. For subsequent mutations read the
`lk_csrf` cookie value and send it as `X-CSRF-Token`.

### Register a node, enroll an agent

```bash
# 1. Create the node (session or token with manage permission)
curl -s -X POST https://panel.example.com/api/v1/nodes \
  -H "Authorization: Bearer $LOWKEY_TOKEN" -H 'Content-Type: application/json' \
  -d '{"name":"eu-frankfurt-1","public_ip":"203.0.113.10","location":"eu-central"}'

# 2. Generate a single-use, short-lived enrollment command (15 min default)
curl -s -X POST https://panel.example.com/api/v1/nodes/<node-id>/enrollment-token \
  -H "Authorization: Bearer $LOWKEY_TOKEN"
# -> { "token": "enr_...", "expires_at": "...", "install_command": "curl -fsSL .../node.sh | sudo bash -s -- --control-plane ... --enroll enr_..." }
```

The agent generates an ECDSA P-256 keypair locally, sends a CSR to `POST /agent/enroll`, and receives
a client certificate (CN = node ID, `ExtKeyUsageClientAuth`, signed by the platform CA) plus the
`gateway_url`. The enrollment response derives `gateway_url` from the web domain the agent reached the
panel on (request `Host` / `X-Forwarded-Host`), extending the gateway TLS certificate to cover that
domain when needed, so node installs keep working even if the panel's configured public URL still
names an older domain. The generated node install command is likewise built from the domain the
administrator is browsing. The agent then dials `wss://<panel>:8443/agent/v1/connect` with mTLS
(TLS 1.3). The gateway looks up the presented serial in `node_credentials` and rejects
missing/revoked/expired certificates.

### Deploy an application

```bash
TOKEN=lk_xxx_yyy
curl -s -X POST https://panel.example.com/api/v1/applications \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"project_id":"<project-id>","name":"web","source_type":"git","repo_url":"https://github.com/acme/web.git","repo_branch":"main","port":3000,"domain":"web.example.com"}'

curl -s -X POST https://panel.example.com/api/v1/applications/<app-id>/deploy \
  -H "Authorization: Bearer $TOKEN"
# -> 202 { "deployment": { "id": "...", "status": "queued" } }

curl -s https://panel.example.com/api/v1/deployments/<deployment-id>/logs -H "Authorization: Bearer $TOKEN"
```

Live logs are also streamed on `/ws/events` (topic `deployments`) and `/ws/logs?application_id=...`.
Rollback: `POST /applications/{id}/rollback` (latest previous good deployment) or
`POST /deployments/{id}/rollback` (specific one). Scale: `POST /applications/{id}/scale`
`{ "replicas": 3 }`. Lifecycle: `POST /applications/{id}/actions/{start|stop|restart}`.

When a deployment completes, the first replica is also published on the node's public interface
with a random host port. The application JSON then contains `public_port` and `default_url`
(`http://<node public ip>:<random port>`) — a ready-to-open default domain that needs no DNS
setup; the port is opened in UFW on the node when its firewall is active and kept when the
firewall is re-applied. The deployment log line `Default access URL: …` records it too.

### Environment variables

```bash
curl -s -X POST https://panel.example.com/api/v1/applications/<app-id>/env \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"key":"DATABASE_URL","value":"postgres://...","is_secret":true}'
```

Secret values are encrypted (AES-256-GCM) and returned masked (`••••••••`). Reveal with
`POST /env/{envId}/reveal` (permission `manage` or `operate`, written to the audit log).

### Managed databases

```bash
curl -s -X POST https://panel.example.com/api/v1/databases \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"project_id":"<project-id>","name":"main-db","type":"postgres"}'
# 201; provisioning continues asynchronously (status: creating -> running)
curl -s -X POST https://panel.example.com/api/v1/databases/<db-id>/credentials/reveal \
  -H "Authorization: Bearer $TOKEN"
```

Engines: PostgreSQL 14-17, MySQL 8.0/8.4, MariaDB 10.11/11.4, MongoDB 6.0/7.0 and Redis 7.2/7.4.
Each engine has a minimum memory limit (`min_memory_mb` on `GET /databases/types`): MySQL 8.4 and
MongoDB need at least 512 MB, MariaDB 256 MB, PostgreSQL 128 MB and Redis 64 MB; lower values are
rejected with a field error and a crash-looping engine fails provisioning immediately with its logs.

Databases are reachable only on the shared `lowkey-net` Docker network by container name unless
`external_access` was requested at creation (a random high port is then published on the node and
opened in UFW). The connection values map directly to application environment variables — for
example Laravel `DB_CONNECTION` (`pgsql`/`mysql`/`mariadb`), `DB_HOST`, `DB_PORT`, `DB_DATABASE`,
`DB_USERNAME`, `DB_PASSWORD` (or `REDIS_HOST`/`REDIS_PORT`/`REDIS_PASSWORD`), and for Python Flask
`DATABASE_URL=postgresql+psycopg2://user:pass@host:5432/db` (or `mysql+pymysql://…`), `MONGO_URI` or
`REDIS_URL`. The database detail page in the dashboard generates ready-to-copy snippets for Laravel,
Python (Flask), Node.js and the raw URL. `POST /databases/{id}/credentials/reveal` returns the
password and URI (audited). Delete without data loss: `DELETE /databases/{id}`. Permanent deletion
requires `?delete_volume=true&confirm=<database name>`.

### Domains & proxy

- `POST /domains` validates the hostname, checks that the application/upstream exists, renders the
  desired Caddy routes for the node and pushes them through the agent. Caddy obtains/renews
  certificates via ACME for `ssl_mode` `auto`/`letsencrypt`; `custom` uses an imported certificate
  (`POST /ssl/certificates`); `none` serves plain HTTP.
- Payload fields: `domain`, `application_id` or `upstream_url`/`upstream_port`, `redirect_to`,
  `redirect_code`, `ssl_mode`, `certificate_id`, `proxy_config` (`headers`, `body_limit_mb`,
  `timeout_sec`, `basic_auth`). Rate limiting is rejected (not supported by the bundled Caddy build).
- `POST /domains/{id}/verify-dns` performs a real DNS lookup (A/AAAA/CNAME/TXT) and compares the
  resolved addresses with the assigned node's public IP, then performs a live verified TLS handshake
  to `<domain>:443` (SNI, chain trusted by the system roots, hostname match, expiry; imported
  certificates must be byte-identical to the one attached to the domain). It returns
  `verification` (DNS) and `certificate_verification` (TLS), and persists `dns_status`,
  `cert_verified`, `cert_checked_at`, `cert_issuer` on the domain plus `verified`, `checked_at`,
  `issuer`, `not_before`/`not_after`, `last_error` on the linked certificate.
  `POST /domains/{id}/verify-certificate` runs only the TLS check. Creating, updating and applying a
  domain also re-runs DNS verification; `POST /domains/{id}/apply` returns both results.
- The background verifier (`domains:verify`, every 2 minutes) refreshes DNS for unverified/stale
  domains and live-verifies every HTTPS domain's served certificate, updating issuer/expiry/status.
- `POST /ssl/certificates/{id}/renew` re-applies node configuration and live-verifies the served
  certificate on each attached domain; `POST /ssl/certificates/{id}/verify` runs the live check
  on demand for every domain using that certificate.
- `GET /proxy/configs` and `GET /proxy/nodes/{nodeId}/config` expose the rendered configuration and
  live Caddy status; `POST /proxy/nodes/{nodeId}/apply` re-renders and reloads atomically.

### Backups & restore

```bash
# Start a backup of a database to S3-compatible storage
curl -s -X POST https://panel.example.com/api/v1/backups \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"type":"database","target_id":"<db-id>","storage":"s3",
       "s3":{"endpoint":"s3.eu-central-1.amazonaws.com","region":"eu-central-1","bucket":"backups",
             "access_key":"...","secret_key":"...","use_ssl":true,"prefix":"lowkey"}}'

curl -s -X POST https://panel.example.com/api/v1/backups/<backup-id>/verify -H "Authorization: Bearer $TOKEN"
# Restore requires the backup to be completed AND verified, and the exact backup name as confirmation:
curl -s -X POST https://panel.example.com/api/v1/backups/<backup-id>/restore \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"confirm":"main-db backup 20260101-030000"}'
```

Platform backups cannot be restored via the API (they replace the running control-plane database);
download a local one with `GET /backups/{id}/download` (admin) and restore offline with
`sudo lowkey restore <archive>`.

### Files

Volumes only; every path is relative to the volume root and re-validated on the agent (symlinks
resolved, traversal rejected):

| Method | Path | Purpose |
|--------|------|---------|
| GET | `/files/volumes` | Volumes available for browsing |
| GET | `/files/list?volume_id=&path=` | List a directory (`entries`, `usage`) |
| GET | `/files/read?volume_id=&path=` | Read a file (text, or base64 for binary, with `truncated` flag) |
| PUT | `/files/write` | `{volume_id, path, content(base64), append?}` |
| POST | `/files/mkdir` | `{volume_id, path}` |
| POST | `/files/rename` | `{volume_id, from, to}` |
| POST | `/files/chmod` | `{volume_id, path, mode}` (octal) |
| DELETE | `/files?volume_id=&path=&recursive=true` | Delete file/directory |

All writes are audited and capped by `LOWKEY_MAX_FILE_TRANSFER_MB` (default 16).

### Application project files

Browse and edit the files of a running application container (the application's **Files** tab).
Paths are relative to the container's working directory (the project root, normally `/app`; static
sites use `/usr/share/nginx/html`). Edits target the first replica's live container filesystem, are
audited, and are replaced on the next deployment:

| Method | Path | Purpose |
|--------|------|---------|
| GET | `/applications/{id}/files?path=` | List a project directory (`root`, `entries`) |
| GET | `/applications/{id}/files/read?path=` | Read a file (text, or base64 for binary) |
| PUT | `/applications/{id}/files/write` | `{path, content(base64)}` (max 32 MB) |
| POST | `/applications/{id}/files/mkdir` | `{path}` |
| POST | `/applications/{id}/files/rename` | `{from, to}` |
| DELETE | `/applications/{id}/files?path=&recursive=true` | Delete a file or directory |

Listing uses `find` in Debian-based images and falls back to Docker's archive API for Alpine/BusyBox
or shell-less images; reads and writes use the archive API with the container's runtime user, so
files created through the editor stay owned by the application user.

### API tokens & outgoing webhooks

```bash
# Create a 30-day read+deploy token (must be done from a browser session, not another token)
curl -s -X POST https://panel.example.com/api/v1/auth/api-tokens -b cookies.txt \
  -H "X-CSRF-Token: $CSRF" -H 'Content-Type: application/json' \
  -d '{"name":"ci","scopes":["read","deploy"],"expires_in_days":30}'

# Subscribe an endpoint (admin)
curl -s -X POST https://panel.example.com/api/v1/webhooks \
  -H "Authorization: Bearer $ADMIN_TOKEN" -H 'Content-Type: application/json' \
  -d '{"name":"ops","url":"https://hooks.example.com/lowkey","events":["deployment.succeeded","deployment.failed"]}'
```

Events: `*`, `deployment.succeeded`, `deployment.failed`, `backup.succeeded`, `backup.failed`,
`restore.succeeded`, `restore.failed`, `cron.succeeded`, `cron.failed`, `alert.triggered`,
`alert.resolved`. Deliveries are POSTed JSON and signed:

```
X-Lowkey-Event: deployment.succeeded
X-Lowkey-Delivery: <random id>
X-Lowkey-Signature: sha256=<hex(HMAC_SHA256(secret, rawBody))>   # when a secret is configured
```

Verify by recomputing the HMAC over the raw body and comparing in constant time. Redirects are not
followed and outbound URLs are SSRF-checked (loopback, private, link-local, CGNAT and metadata ranges
are blocked unless `allow_private_webhooks` is enabled in settings; Slack/Discord channels are
restricted to their official hosts).

**GitHub pushes** arrive at `POST /webhooks/github`, authenticated with
`X-Hub-Signature-256: sha256=<HMAC-SHA256(webhook_secret, body)>` (GitHub App webhook secret), and
trigger deployments for matching applications with `auto_deploy` enabled on the pushed branch.

Notification channels (`/notification-channels`) subscribe to notification **categories**:
`*`, `deployment`, `backup`, `database`, `cron`, `alert`.

## Realtime WebSockets

WebSocket upgrades enforce an `Origin` allow-list (the configured public URL, extra
`LOWKEY_ALLOWED_ORIGINS`, and localhost origins in development) and require a valid session cookie.

### `/ws/events`

Multiplexed event stream. Optional query `topics=deployments,nodes,notifications` (comma separated).
Client frames: `{"action":"subscribe","topics":["alerts"]}`, `{"action":"unsubscribe","topics":["…"]}`,
`{"action":"ping"}`. Server frames: `{"topic":"deployments","event":"deployment.updated","data":{…}}`.
Topics include `deployments`, `applications`, `nodes`, `notifications`, `alerts`, `databases`,
`workers`, `backups`, `cron`, `activity`, `proxy`.

### `/ws/logs`

Query one of: `application_id=<id>`, `worker_id=<id>`, `database_id=<id>`, or
`node_id=<id>&container=<name>`; optional `tail=10..2000` (default 200). Frames:
`{"type":"started","containers":[…]}` → `{"type":"data","data":"<base64 or text>","text":true}` …
terminated by `{"type":"end","error":null}` or `{"type":"error","error":"…"}`.

### `/ws/terminal`

`/ws/terminal?node_id=<id>&container=<name>` (requires `operate`). Server sends
`{"type":"started","container":…}` and `{"type":"data","data":"<base64 pty bytes>"}`. Client sends
`{"type":"input","data":"<base64>"}` and `{"type":"resize","cols":100,"rows":30}`. Session open/close
is recorded in the audit log. The `lowkey-caddy` proxy container cannot be targeted.

## Endpoint index

The full list with request/response schemas is in `openapi.yaml`; the router is
`services/api/internal/server/router.go`. Groups:

| Group | Highlights |
|-------|-----------|
| Public | `/healthz`, `/openapi.yaml`, `/auth/setup*`, `/auth/login*`, `/agent/enroll`, `/agent/download/{arch}`, `/agent/artifacts/{appID}`, `/webhooks/github`, `/integrations/github/callback` |
| Auth & account | `/auth/me`, `/auth/profile`, `/auth/password`, `/auth/2fa/{setup,enable,disable}`, `/auth/sessions*`, `/auth/api-tokens*` |
| System | `/dashboard/summary`, `/monitoring/series`, `/monitoring/overview`, `/search`, `/activity`, `/notifications*`, `/system/info`, `/system/check-updates`, `/settings`, `/administrators*` |
| Projects | `/projects*`, `/projects/{id}/environments` |
| Applications | `/applications*`, `/applications/{id}/{deploy,rollback,scale,actions/:action,source,logs,metrics,replicas,env,volumes}`, `/env/{envId}*`, `/deployments*` |
| Workers & cron | `/workers*`, `/cron-jobs*`, `/cron-runs*` |
| Nodes & containers | `/nodes*`, `/containers*` |
| Databases | `/databases*` (types, CRUD, actions, logs, metrics, credentials/reveal) |
| Domains, SSL & proxy | `/domains*`, `/ssl/certificates*`, `/proxy/*`, `/networking` |
| Security | `/firewall*`, `/ssh-keys*`, `/security/events` |
| Developer tools | `/integrations/github*`, `/registries*`, `/extensions*`, `/files*`, `/webhooks*` |
| Operations | `/alerts*`, `/logs`, `/logs/export`, `/backups*`, `/backup-schedules*`, `/notification-channels*` |
| Templates | `/templates`, `/templates/{key}/deploy` |
| WebSockets | `/ws/events`, `/ws/logs`, `/ws/terminal` |

## CLI

The `lowkey` CLI wraps these APIs with an API token and adds host-level commands:

```bash
lowkey login --url https://panel.example.com          # interactive; or --token lk_...
lowkey whoami
lowkey apps list
lowkey deploy ./my-app --project <project> --name api --follow
lowkey node list | status <node> | inspect <node> | restart <node> | drain <node> | sync-proxy <node> | token <node>
# host-level (root on the control-plane host):
lowkey status | update [--check] | rollback | repair | logs [api|web|caddy|update] | backup [--to s3://…] | restore <archive> | uninstall [--purge]
```

Authentication for the CLI is stored in `~/.config/lowkey/config.json` (mode 0600) or provided via
`--url`/`--token`, `LOWKEY_API_URL`/`LOWKEY_API_TOKEN`.

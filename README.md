# L0wkey Cloudpanel

**Private, self-hosted cloud infrastructure & deployment management platform.**
A single-tenant control plane for your own VPS fleet: deploy applications from Git, Dockerfiles or
images, provision managed databases, manage domains with automatic HTTPS, run background workers
and cron jobs, monitor nodes, and back everything up — with no billing, no subscriptions and no
public registration.

Built as a **Control Plane + Worker Agent** system:

- **Dashboard** — Next.js 16, React 19, TypeScript, Tailwind v4, shadcn-style components (dark by default, light theme included)
- **Control Plane API** — Go (Gin), PostgreSQL, Redis + Asynq, mTLS agent gateway
- **Worker Agent** — Go, single static binary per VPS; drives Docker Engine over the local socket and manages Caddy
- **CLI** — Go (`lowkey`) for host maintenance and API operations
- **Installers & deployment** — `install.sh` / `node.sh`, update/rollback/repair/backup/restore/uninstall, systemd units, Caddy, Dockerfiles, Compose

> Status: this repository contains the complete implementation described in [docs/ROADMAP.md](docs/ROADMAP.md).
> Backend behaviour is exercised by a Docker-backed end-to-end suite (71 checks) and Go unit tests; the
> dashboard type-checks, lints, and builds for production. Items with known limits are marked `[~]` in the roadmap.

## Feature overview

| Area | What you get |
|------|--------------|
| **Applications** | Git URL / GitHub App / prebuilt image / Docker Compose / ZIP upload sources (single-folder archives are auto-unwrapped); auto runtime detection (Node.js, Bun, Python — FastAPI/Flask/Django, PHP — Laravel/Symfony, Go, Rust, Java, Ruby, .NET, static sites — Vite/React/Vue/Angular/Astro/Gatsby/plain HTML); Dockerfile, Compose, BuildKit (`docker buildx`), prebuilt image or generated buildpack Dockerfile; custom build/install/start commands; env vars (encrypted, masked, audited reveal); persistent volumes; replicas, health checks, CPU/memory limits, run-as user, restart policy; start/stop/restart, scale, rollback, cancel; live logs over WebSocket; metrics; every deploy gets a ready **default URL** (`http://<node public ip>:<port>`) published on the node's public interface — the port is assigned on the first deploy and kept across restarts, redeploys, rollbacks and scaling |
| **Deployments** | Queue-based pipeline, real-time build/deploy logs, history, rollback to any previous successful deployment, GitHub push-to-deploy (HMAC verified) |
| **Nodes** | Add VPS → one-time single-use enrollment code → outbound mTLS agent enrollment (private key never leaves the node); live CPU/RAM/disk/network/load metrics; containers & actions; inspect; maintenance / drain; enable/disable; certificate rotation & revocation; agent self-update (checksum + Ed25519); non-destructive removal |
| **Scheduler** | Capacity reservations, node capabilities (Docker/Buildx/Compose), label selectors, location preference, manual node pinning, drain/maintenance awareness |
| **Networking** | Per-node `lowkey-caddy` reverse proxy rendered from semantic routes by the control plane; app replicas publish on `127.0.0.1:<port>` for Caddy and the first replica publishes a stable public port on the node's public IP for the default access URL (opened in UFW automatically, reused across restarts, redeploys and rollbacks); shared private `lowkey-net`; domains, redirects, custom headers, body limits, timeouts, basic auth; real DNS verification against the node IP plus live TLS certificate verification (chain, hostname, expiry, issuer, imported-cert match; re-checked every 2 minutes); automatic ACME certificates via Caddy, imported custom/wildcard certificates, expiry monitoring; single-host workers inject domain routes into the panel's system Caddy via `/etc/caddy/lowkey-apps.caddy` |
| **Databases** | Managed PostgreSQL, MySQL, MariaDB, MongoDB, Redis: generated credentials (encrypted), resource limits with per-engine memory minimums, persistent host data, internal-only by default with a `lowkey-net` hostname apps can use directly, optional external port (opened in UFW), start/stop/restart, logs, metrics, dumps & restores, plus copy-ready connection snippets for Laravel (`.env`), Python Flask, Node.js and raw URLs |
| **Platform services** | Background workers, cron jobs (5-field cron + timezone, run history, output capture, manual run), volumes, file manager (confined to volume roots), application **Files** tab (browse and edit project files inside the running container with live effect), extensions catalog (per-app runtime image injection, per-node allow-listed installs) |
| **Security** | Admin-only auth (Argon2id, opaque sessions, CSRF, TOTP 2FA, rate limits, RBAC roles, scoped API tokens), audit trail, AES-256-GCM secrets at rest, platform ECDSA CA + TLS 1.3 mTLS gateway with serial CRL checks, SSRF-safe outbound requests, validated UFW arguments, path traversal/symlink confinement on the agent, non-root app containers, no Docker socket exposure to the control plane or browser |
| **Operations** | Dashboard, monitoring & alert center (node offline, CPU/memory/disk, unhealthy apps, certificate expiry); **event-driven realtime updates over WebSocket** (deployment progress/logs, node metrics, applications, domains/SSL, databases, workers, cron, backups, firewall, extensions, alerts, activity, system logs and notifications keep every page live without waiting for polling); in-app notifications, Slack/Discord/email/webhook channels, signed outgoing webhooks with delivery log, backups (platform/database/volume → local or S3-compatible) with checksum verification, schedules & retention, restores |
| **Developer tools** | GitHub App integration, private registry credentials, extension catalog, file manager, browser terminal (audited), API tokens, outgoing webhooks, OpenAPI 3.1 spec + in-app API reference |

## Repository layout

```
apps/web                 Next.js dashboard (App Router, TanStack Query, Zustand, RHF + Zod)
packages/ui              shadcn-style component library (Radix + Tailwind v4) and design tokens
packages/types           Shared TypeScript API types
packages/config          Shared frontend config
services/api             Go control plane (Gin): REST + WS, mTLS gateway, orchestrator, store, crypto
  cmd/lowkey-api         serve | migrate | version
  internal/              config, crypto, store, gateway, realtime, orchestrator, queue, server, …
  migrations/            0001_init.sql (38 tables, embedded)
  openapi.yaml           OpenAPI 3.1 description (embedded, served at /api/v1/openapi.yaml)
services/agent           Go worker agent: enrollment, mTLS client, Docker Engine API, builds, Caddy, DBs, files, firewall, self-update
  cmd/lowkey-agent       run | enroll | status | version
pkg/protocol             Shared agent ↔ control-plane protocol types
cli/lowkey               Go CLI (host maintenance + API operations)
installer/               install.sh (control plane), install-node.sh (served as /node.sh), update.sh, repair.sh, backup.sh, restore.sh, uninstall.sh
deploy/                  docker/ (Dockerfiles), caddy/ (Compose Caddyfile), systemd/ (unit files)
scripts/                 sync-installers.sh, build-release.sh, dev/ (E2E harness & helpers)
docs/                    ARCHITECTURE, DATABASE, API, SECURITY, INSTALLATION, ROADMAP
docker-compose.yml       Single-host stack (postgres, redis, api, web, caddy)
```

## Quick start

### Docker Compose (evaluation / small installs)

```bash
cp .env.example .env
# Edit .env: set POSTGRES_PASSWORD, REDIS_PASSWORD, LOWKEY_ENCRYPTION_KEY (openssl rand -base64 32)
# and LOWKEY_PUBLIC_URL (e.g. http://192.168.1.10 or https://panel.example.com with LOWKEY_DOMAIN).
docker compose up -d --build
```

- Dashboard: `http://<host>` (Caddy → web:3000 for the UI and api:8080 for `/api/*`, `/node.sh`, `/install.sh`).
- API: `127.0.0.1:8080` on the host; agent gateway: `:8443` (mTLS).
- During an interactive install the installer prompts for the owner login email and password (or pass `--admin-email` / `--admin-password`); leave the email blank to get the one-time owner setup screen on first visit.
- Enroll worker nodes by adding a node in the dashboard and running the generated command on each VPS.

### Production installers (Ubuntu 22.04 / 24.04)

Repository: <https://github.com/saolyhour404-dev/lowkey-cloudpanel>

**One-command control-plane install** on a fresh Ubuntu 22.04/24.04 VPS (run as root/sudo; DNS for
the domain should already point at the server):

```bash
curl -fsSL https://raw.githubusercontent.com/saolyhour404-dev/lowkey-cloudpanel/main/installer/install.sh | sudo bash -s -- --domain panel.example.com --email admin@example.com
```

Without `--domain` it installs in HTTP mode on the server's IP (fine for evaluation; add a domain
for automatic HTTPS). The script downloads the latest signed release from
[GitHub Releases](https://github.com/saolyhour404-dev/lowkey-cloudpanel/releases), verifies the
Ed25519 manifest signature (key embedded in `install.sh`, override with `--public-key`) and every
SHA-256 checksum before installing.

Other release sources / options:

```bash
# From a local bundle built with scripts/build-release.sh:
sudo bash installer/install.sh --bundle dist/lowkey-0.1.0-linux-amd64.tar.gz --domain panel.example.com
# From your own release mirror (must serve manifest.json, manifest.json.sig, lowkey-<version>-linux-<arch>.tar.gz):
curl -fsSL https://panel.example.com/install.sh | sudo bash -s -- --domain panel.example.com --release-url https://releases.example.com/lowkey
# Build and sign a release yourself:
bash scripts/build-release.sh --version 0.1.0 --channel stable --signing-key /path/to/ed25519.pem
```

Worker node (command generated in **Infrastructure → Servers / Nodes → Add node**):

```bash
curl -fsSL https://panel.example.com/node.sh | sudo bash -s -- \
  --control-plane https://panel.example.com --enroll <ONE_TIME_CODE>
```

Maintenance on the control-plane host:

```bash
sudo lowkey status | update --check | update | rollback | repair
sudo lowkey backup [--to s3://bucket/prefix]
sudo lowkey restore /opt/lowkey/backups/platform/lowkey-platform-<ts>.tar.gz
sudo lowkey logs api
```

See [docs/INSTALLATION.md](docs/INSTALLATION.md) for every stage, option and prerequisite.

### Local development

Prerequisites: Go ≥ 1.26, Node ≥ 20.9, pnpm ≥ 9 (`corepack enable`), Docker (for PostgreSQL/Redis).

```bash
make deps            # go work sync + pnpm install
make dev-deps        # docker compose up -d postgres redis (dev credentials: lowkey / lowkey_dev_pw)
make api-dev         # API on :8080 with auto-migrate and dev defaults
make web-dev         # Next.js on :3000 (rewrites /api/v1, /node.sh, /install.sh to :8080)
make test            # Go unit tests + web typecheck + lint
make build-release   # full Linux release bundle in dist/
```

Environment variables for every component are documented in [`.env.example`](.env.example).

## Testing

| Suite | What it covers | How to run |
|-------|----------------|------------|
| Go unit tests | Crypto (AES-GCM box, Argon2id, tokens, TOTP, PKI, Ed25519), authz role/scope matrix, config origin policy, SSRF/URL validation, cron validation & next-run, GitHub webhook HMAC & App JWT, DB identifier/spec validation, volume path cleaning, scheduler label/capability matching, platform backup archive write/verify/tamper detection, buildpack runtime/framework detection, start-command selection, version inference & Dockerfile generation | `go test ./services/api/... ./services/agent/... ./cli/lowkey/...` |
| Buildpack runtime matrix (`scripts/dev/runtime_matrix.py`) | Deploys sample apps for every buildpack runtime/framework through the real panel API → worker agent → Docker → health check → default access URL: Node (Express/ESM/Next.js/Next static export incl. folder-marker ZIP entries/SvelteKit), Bun, Python (FastAPI incl. custom app object in a subdirectory, Flask, Django, Pipenv, pyproject), PHP (plain, Laravel 12, asset builds that read Composer `vendor/`), Go, Rust (axum), Java (Maven/Spring Boot, Gradle), Ruby (Sinatra, Rails 8), .NET (net8.0 + net9.0 version inference), static (HTML, wrapped ZIP, Vite npm/pnpm) | `LOWKEY_URL=https://panel.example.com LOWKEY_API_TOKEN=lk_... python3 scripts/dev/runtime_matrix.py` (needs a connected worker node; `--only name1,name2`, `--keep`, `--report file.json`) |
| Frontend checks | TypeScript typecheck, ESLint, production build of all 38 routes | `pnpm --filter @lowkey/web typecheck && pnpm --filter @lowkey/web lint && pnpm --filter @lowkey/web build` |
| End-to-end (`scripts/dev/e2e.sh`, `scripts/dev/e2e.py`) | Real PostgreSQL, Redis 7, Docker, Caddy and a real mTLS agent on Linux/WSL: auth/CSRF/setup, enrollment & single-use tokens, metrics, image deploy, logs, Caddy proxy, DNS check, redeploy/rollback, start/stop/restart, ZIP upload + BuildKit build, static buildpack build, secret masking/reveal, file manager + traversal rejection, volume backup/verify/restore, managed Postgres lifecycle + restore, worker, cron, platform backup/download, monitoring, alerts, logs, activity, search, templates, extensions, security, networking, containers/commands, scoped API tokens, DB delete | `wsl -d Ubuntu-24.04 -- bash scripts/dev/e2e.sh` (requires a prepared WSL Ubuntu with sudo, Docker and the E2E database, see the script) |
| Release bundle smoke test | `scripts/build-release.sh` produces `dist/`; `node dist/release/web/start.js` serves the dashboard | `bash scripts/build-release.sh` |

## CLI

```bash
lowkey version | help
lowkey login --url https://panel.example.com            # or --token lk_... / LOWKEY_API_TOKEN
lowkey whoami | logout
lowkey apps list
lowkey deploy <dir> --project <project> --name <app> [--follow]   # zip upload, build & deploy
lowkey node list | status <node> | inspect <node> | restart <node> | disable|enable <node> \
             drain|undrain <node> | maintenance|maintenance-off <node> | sync-proxy <node> | token <node> \
             revoke <node> | remove <node>
# host-level (Linux control-plane host, as root):
lowkey status | update [--check] [--channel stable|beta] | rollback | repair | logs [api|web|caddy|update]
lowkey backup [--to s3://bucket/prefix] | restore <archive> | uninstall [--purge]
```

## Documentation

- [Architecture](docs/ARCHITECTURE.md) — topology, trust boundaries, components, data flows, agent protocol, deployment pipeline
- [Database](docs/DATABASE.md) — schema map, conventions, migrations, backup layout, retention, troubleshooting queries
- [API](docs/API.md) — authentication, errors, rate limits, workflows, webhooks, WebSockets, endpoint index, CLI
- [Security](docs/SECURITY.md) — threat model, controls, secret handling, agent trust, firewall, hardening checklist
- [Installation](docs/INSTALLATION.md) — control plane & worker installers, updates, backups, Docker Compose, local development
- [Roadmap](docs/ROADMAP.md) — implementation checklist per phase and known limitations

## Design principles

1. **Private by construction** — no public registration, no billing; the first-run setup creates the single owner and disables itself permanently. Additional administrators are invited with roles.
2. **No fake success** — every action maps to a real backend operation. Deployments report success only after the agent built, started and health-checked containers; backups report success only after the archive was read back and checksummed.
3. **The agent is the only component with Docker access** — it dials out to the control plane over mTLS, exposes a fixed allow-listed protocol, and validates every request again locally.
4. **Secrets are encrypted at rest and never echoed** — AES-256-GCM under a master key that stays on the control-plane host; reveal actions are explicit and audited.
5. **Non-destructive defaults** — removing a node, application or database from the panel never deletes host data unless you explicitly confirm permanent data deletion.

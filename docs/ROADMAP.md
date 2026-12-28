# L0wkey Cloudpanel — Roadmap & Implementation Checklist

This file is the live checklist for the platform. Items are marked as implemented only when backed
by working code, tests or verified behaviour in this repository.

Legend: `[x]` implemented and wired end-to-end · `[~]` functional with documented limits or not
exercised in a clean environment here · `[ ]` not implemented

## Phase 1 — Foundation
- [x] Monorepo (pnpm workspaces + Go workspace), shared packages (`ui`, `types`, `config`, `pkg/protocol`), docs
- [x] PostgreSQL schema (38 tables) + embedded migrations (`lowkey-api migrate`, advisory lock, per-file transactions)
- [x] Redis + Asynq background jobs (health, alerts, cron dispatch, backups, sweeps, pruning, webhook delivery)
- [x] Administrator authentication (Argon2id, opaque hashed sessions, CSRF, rate limiting, optional TOTP 2FA)
- [x] API tokens for CLI/API access, hashed with lookup prefix, scopes `read`/`deploy`/`admin`, expiry
- [x] AES-256-GCM secret encryption at rest (`v1:` ciphertexts, master key from env or `master.key` 0600)
- [x] Design system (Tailwind v4, shadcn-style components, dark default + light theme)
- [x] App shell: collapsible sidebar, project switcher, topbar with notifications/health/theme/admin menu, command palette
- [x] Dashboard with live statistics, cluster charts, node health, recent deployments, activity and alerts
- [x] Every navigation item leads to a functional page backed by real APIs (30 nav items, 35 dashboard pages including detail views, 38 routes in total with auth/callback pages)
- [x] Audit logging for every mutation and security event
- [x] Verified: web typecheck + ESLint (0 errors) + production build of all routes; every nav page and the main settings/node tabs were opened against a live local API in the in-app browser with no runtime or console errors (login, dashboard, activity, projects, applications, workers, cron, deployments, templates, nodes + node detail tabs, databases, storage, docker, networking, domains, ssl, virtual-hosts, firewall, ssh-keys, security, integrations/github, registries, extensions, files, terminal, developer, monitoring, logs, backups, notifications + creating/deleting a channel, settings tabs); Go unit tests for authz/config

## Phase 2 — Infrastructure
- [x] Go Agent: enrollment over HTTPS with short-lived single-use token, locally generated ECDSA key + CSR
- [x] mTLS agent gateway (TLS 1.3, serial lookup against `node_credentials`, revocation, rotation in both directions); the gateway certificate covers DNS names and IP literals, including IP-only installs (`http://<ip>` → `wss://<ip>:8443`) and hosts auto-detected from enrollment requests; the agent closes its gateway connection on SIGTERM so restarts are immediate
- [x] Agent outbound WebSocket transport with reconnect/backoff; loopback-only local mTLS status listener
- [x] Node management: add, inspect, enable/disable, maintenance, drain, restart, sync proxy, rotate cert, revoke credentials, update agent, non-destructive remove
- [x] Real metrics collection (CPU, RAM, disk, network, load, uptime, Docker status, container counts) → PostgreSQL time series
- [x] Node metrics history charts + container inspection/actions via Docker Engine API
- [x] Intelligent scheduler (filters, reservations, capability checks, label selectors, scoring) and manual node selection
- [x] Node health monitoring job + offline detection + alert/notification
- [x] Verified: E2E checks for enrollment, single-use token, 0600 key, mTLS connection, metrics, history, node containers/commands, node actions

## Phase 3 — Application Deployment
- [x] Projects & environments
- [x] Applications CRUD, settings, scaling, start/stop/restart, rollback
- [x] Sources: Git URL, GitHub App, prebuilt image, Docker Compose, ZIP upload, CLI upload; ZIP extraction creates every directory (explicit or implied) before writing files and treats zero-byte folder markers without a trailing slash (for example `_next/data` in Next.js static exports) as directories instead of files
- [x] Runtime & build-method detection (package.json + Vite/React/Vue/Angular/Astro/Gatsby/SvelteKit configs, requirements.txt, pyproject.toml, Pipfile, manage.py, composer.json, artisan, index.php, go.mod, Cargo.toml, pom.xml, build.gradle, Gemfile, .csproj, index.html, Dockerfile, compose files); single-folder ZIP archives are auto-unwrapped
- [x] Build methods: Dockerfile, Compose, BuildKit (`docker buildx`, with `docker build` fallback), prebuilt image, generated buildpack Dockerfile (node, bun, python, php, go, rust, java, ruby, dotnet, static) with framework-aware commands (Laravel assets/composer/runtime extensions, FastAPI/Flask/Django, pnpm/yarn/bun runtime corepack, static builds served by nginx), custom build/install/start commands; Railpack/Nixpacks selectable only if available on the node
- [x] Buildpack hardening: `/app` is owned by the non-root runtime user (1000:1000) so apps can write their working directory; Next.js static export (`output: 'export'`) served by nginx; SvelteKit adapter-node (`node build`, detected before the Vite check) and Nuxt server entry; FastAPI app objects with custom variable names and Flask application factories in subdirectories; Pipenv without a lockfile (`--skip-lock`), pyproject-only projects; PHP/Laravel builds run Composer, PHP (the app's version) and Node in a single build stage so `vendor/` exists before the Vite/Tailwind asset build (Filament presets and theme CSS, `php artisan` from Vite plugins such as Wayfinder) and the runtime image includes `gd` alongside pdo_mysql/pdo_pgsql/mbstring/bcmath/zip/intl/exif/pcntl; Laravel `APP_KEY` generation, file session/cache defaults, composer `--ignore-platform-reqs` and direct PHP built-in-server start via Laravel's router; Ruby prefers `config.ru` over `app.rb`; container health checks reject crash-looping containers and HTTP 5xx instead of reporting false success; base image versions inferred from project files (`.nvmrc`/`.node-version`/`engines.node`, `.python-version`/`requires-python`/Pipfile, `go.mod`, `*.csproj` `TargetFramework`, `.ruby-version`/Gemfile, `composer.json` PHP requirement, `pom.xml`/Gradle Java version)
- [x] Deployment pipeline with live streaming logs (WebSocket) and persisted build/deploy logs; realtime dashboard/query invalidation for deployments, applications, nodes/metrics, domains/SSL, databases, workers, cron, backups, firewall, extensions, activity, logs and notifications
- [x] Environment variables (encrypted, masked, audited reveal) for applications and workers
- [x] Volumes, ports, health checks, resource limits, restart policy, run-as user; default access URL (`http://<node public ip>:<port>`) published by the first replica on a stable public port: assigned on the first deploy and reused across restarts, redeploys, rollbacks and scaling (the old first replica holding the port is stopped for the rollout and restarted if the rollout fails; a fresh port is allocated only if the old one can no longer be bound); opened in UFW, shown in the dashboard and deployment log; loopback and public host ports are reserved explicitly to avoid Docker ephemeral-port collisions; the container environment's `PORT` is always forced to the application's configured container port so an app-supplied `PORT` variable (for example copied from the public URL) cannot make the process listen somewhere else and leave the published URL refusing connections; verified on a real app (redeploy, stop/start, restart, rollback and panel/agent restart all keep the identical URL)
- [x] GitHub App integration (config, installation callback, installation tokens, repositories, branches, HMAC-verified push webhook, auto-deploy)
- [x] Registry credentials for private image pulls
- [x] Deployment history, cancellation, rollback (latest good or specific deployment)
- [x] Verified: E2E checks for image deploy, logs, metrics, redeploy/rollback, lifecycle actions, ZIP + BuildKit Dockerfile build, static buildpack build (78/78 checks pass with the current binaries), plus `scripts/dev/runtime_matrix.py` deploying every runtime/framework end-to-end through a real panel on a VPS (Node, Bun, Python, PHP/Laravel, Go, Rust, Java, Ruby/Sinatra/Rails, .NET, static): **26/26** in the full matrix run (real Docker build, health check and HTTP content check on the default access URL), the regression cases added afterwards (`node-next-export-folder-markers` for ZIP folder markers and `php-vendor-assets` for vendor-dependent PHP asset builds) passing, and two real user-uploaded apps deploying with HTTP 200 for pages and assets: a Next.js static export ("Portfolio") and a Laravel 11 + Filament 3 admin panel (107 Composer packages, Vite/Tailwind theme built from `vendor/filament`, Filament CSS/JS and `/build/assets/*` served); the 78-check E2E suite passes with the same 0.1.6-dev API/agent binaries

## Phase 4 — Networking
- [x] Domains: assign to an application/upstream or redirect, validation, real DNS record lookup (A/AAAA/CNAME/TXT) compared with the node IP, and live TLS certificate verification (verified handshake on `<domain>:443` checking chain, hostname, expiry, issuer and imported-certificate match; re-checked every 2 minutes and shown in the dashboard)
- [x] Caddy reverse proxy per node (`lowkey-caddy`), semantic routes rendered by the control plane and translated to Caddy JSON by the agent (atomic `/load`, rejected configs keep the previous routes)
- [x] SSL: automatic Let's Encrypt/ACME via Caddy (HTTP-01 / TLS-ALPN), imported custom certificates, wildcard via imported certificate, expiry scanning, live served-certificate verification with issuer/expiry status, alerts
- [x] Proxy options: redirects, load balancing across replicas, WebSockets, custom headers, request body limits, timeouts, basic auth; validated on API and re-validated on the agent
- [~] DNS-01 wildcard issuance requires a Caddy build with the DNS provider module; imported wildcard certificates work today. Rate limiting is rejected (not in the bundled Caddy build).
- [x] Internal networking (`lowkey-net`), loopback-only upstream publishing, external database access opt-in
- [x] Firewall rule management via validated `ufw` arguments (rules blocking SSH rejected on API and agent)
- [x] Networking overview page
- [x] Verified: E2E checks for domain creation, proxy apply, Caddy routing via Host header, DNS + certificate verification fields, default IP:port access URL after deploy, networking overview

## Phase 5 — Platform Services
- [x] Managed databases: PostgreSQL, MySQL, MariaDB, MongoDB, Redis (create, encrypted credentials, limits, storage, start/stop/restart, delete with optional explicit data deletion, logs, metrics, internal-only by default, optional external port opened in UFW, backups, verify, restore). Per-engine minimum memory (MySQL 8.4 and MongoDB need 512 MB; MariaDB 256 MB, PostgreSQL 128 MB, Redis 64 MB) is enforced with a field error, and a crash-looping engine fails provisioning immediately with its logs instead of waiting out the health timeout. The database page generates ready-to-copy connection snippets for Laravel (`.env`), Python Flask (SQLAlchemy/PyMongo/redis-py), Node.js and the raw URL — verified end-to-end on a real VPS panel: a Flask probe app connected to all five engines over `lowkey-net` and wrote/read data through SQLAlchemy (PostgreSQL/MySQL/MariaDB), PyMongo and redis-py; PHP PDO running inside the deployed Laravel container connected to managed PostgreSQL, MySQL and MariaDB; an external-access PostgreSQL port accepted connections from outside; and memory limits below the per-engine minimum are rejected with a field error.
- [x] Workers: long-running worker containers built from the application image with custom command, replicas, env, logs, metrics, start/stop/restart
- [x] Cron jobs: 5-field cron + timezone validation, command, execution history, output capture, manual run, failure notifications/webhooks
- [x] Persistent volumes on nodes under `/opt/lowkey/data/volumes/<id>` with node disk usage overview
- [~] File manager: list, read/edit text files, create files/folders, rename, delete, chmod, confined to volume roots (API + agent). Binary upload/download is not exposed through the API/UI — use volume backups for whole-volume copies.
- [x] Application project files: an application **Files** tab edits files inside the running container (first replica), relative to its working directory (`/app` for built apps, `/usr/share/nginx/html` for static sites): list, read, create/edit (max 32 MB), mkdir, rename, delete, with traversal rejection and audit logging. Reads/writes use Docker's archive API with the container's runtime user (files stay owned by the app user) and listing falls back to the archive stream for Alpine/BusyBox or shell-less images. Changes apply live and are replaced on the next deployment.
- [x] Browser terminal for containers (interactive exec over WebSocket, requires `operate`, audited, proxy container excluded)
- [x] Extensions: catalog, per-node install from a compile-time apt allow-list, per-application runtime image injection in generated Dockerfiles
- [x] Verified: E2E checks for managed Postgres lifecycle/backup/restore/delete, worker deploy/logs/stop, cron manual run, volume backup/restore, file write/read/traversal rejection, extensions catalog, terminal bridge present

## Phase 6 — Operations
- [x] Monitoring overview, per-node metric history charts, per-application/database/worker live container stats, alert center with acknowledge/resolve
- [x] Alerts: node offline, high CPU, high memory, disk nearly full, application unhealthy (failed deployment, nothing healthy running), SSL certificate expiring
- [x] Logs: live container logs over WebSocket, deployment logs, cron output, platform/system logs with source/level/node/application/search/time filters and text export
- [x] In-app notifications + channels (webhook, Slack, Discord, email/SMTP) subscribed by category
- [x] Outgoing webhooks with HMAC-SHA256 signatures, SSRF checks, delivery log, retries
- [x] Backups: platform (pg_dump + config), database dumps, volume archives; local + S3-compatible storage; schedules with timezone and retention; checksum verification before success is reported; restore (database/volume via API + agent; platform offline via CLI)
- [x] Verified: E2E checks for platform backup/verify/download, database backup/verify/restore, volume backup/restore, monitoring overview, alerts, logs, activity

## Phase 7 — Production Readiness
- [~] Installer scripts: `install.sh` (control plane) and `install-node.sh` (served as `/node.sh`), plus `update.sh`, `repair.sh`, `backup.sh`, `restore.sh`, `uninstall.sh`. `install.sh --bundle … --with-docker --non-interactive` (signed local v0.1.5 bundle) and the served `/node.sh` node enrollment were executed successfully on a clean Ubuntu 24.04 VPS: PostgreSQL, Redis 7, Caddy, Node.js, Docker, systemd services, UFW, mTLS agent connection and first admin seed all came up. The worker installer leaves an existing shared `/opt/lowkey` data root at its original permissions, and the agent skips its own proxy when 80/443 are already in use. The maintenance scripts (`update.sh`, `repair.sh`, `backup.sh`, `restore.sh`, `uninstall.sh`) remain syntax-checked only. `install.sh` installs distro PostgreSQL (16 on 24.04 / 14 on 22.04), Redis 7 (redis.io repo with distro fallback), Caddy, Node.js 20/22 and optionally Docker.
- [x] systemd unit files (`deploy/systemd`), Compose Caddyfile (`deploy/caddy`), Dockerfiles (`deploy/docker`), `docker-compose.yml`
- [x] CLI `lowkey`: version, status, update, rollback, repair, logs, backup, restore, uninstall, login, logout, whoami, deploy, apps, node commands
- [~] Release pipeline (`scripts/build-release.sh`): builds static Linux binaries + Next.js standalone dashboard, packages `dist/lowkey-<version>-linux-<arch>.tar.gz`, writes `manifest.json` (per-file + artifact SHA-256). Ed25519 signing of the manifest is implemented (`--signing-key`), and `install.sh` / `update.sh` verify signature + checksums, take a pre-update DB dump, migrate, switch atomically and roll back on failed health checks. Verified in this workspace: bundle build (including the dashboard server smoke test) and script syntax; **signing + a full remote update cycle were not exercised here**.
- [x] OpenAPI 3.1 document covering every router endpoint (`services/api/openapi.yaml`, served at `/api/v1/openapi.yaml`, validated: all `$ref`s resolve, all routes present) + in-app API reference page
- [x] Automated tests: Go unit tests (crypto/PKI, authz, config, SSRF/cron/GitHub/DB validation, archive verification, buildpack detection/framework/start-command/version inference, gateway certificate names), the Docker-backed E2E suite (78 checks passing) and the runtime matrix (`scripts/dev/runtime_matrix.py`, real builds + HTTP checks for every buildpack runtime through a panel)
- [x] Documentation set: `README`, `ARCHITECTURE`, `DATABASE`, `API`, `SECURITY`, `INSTALLATION`, `ROADMAP`

## Known limitations / next steps
- DNS-01 wildcard automation requires a custom Caddy image with the chosen DNS provider module; imported wildcard certificates are fully supported.
- File manager API is text-oriented: binary files are read-only in the UI and there is no HTTP upload/download endpoint for volume files (backups cover whole-volume copies). Requests are capped by `LOWKEY_MAX_FILE_TRANSFER_MB` (default 16 MiB).
- Compose deployments run the repository's Compose file after an agent-side security inspection; per-service scaling in the UI applies to single-container applications.
- arm64 binaries build from source (`scripts/build-release.sh --arch arm64`), but installers and containers were only exercised for amd64.
- Single-host installs (worker agent on the control-plane VPS): the panel's system Caddy owns ports 80/443, so the worker agent does not start `lowkey-caddy`; it renders application domain routes into `/etc/caddy/lowkey-apps.caddy` imported by the panel Caddyfile and reloads host Caddy (verified with a Cloudflare-proxied domain: HTTP and HTTPS both reach the app, Let's Encrypt origin cert issued, routes survive Caddy/agent restarts and replica loopback port changes on redeploy). Dedicated worker nodes use `lowkey-caddy` as before.
- Buildpack databases: generated Dockerfiles default to file/sync storage for Laravel sessions/cache (override with runtime env vars) and do not run framework migrations; connect a managed database and run migrations as part of your deploy command when needed.
- The installer scripts (`install.sh`, `install-node.sh`, `update.sh`, `repair.sh`, `backup.sh`, `restore.sh`, `uninstall.sh`) follow the documented flow and were reviewed and syntax-checked, but need a clean-VM validation pass before being treated as battle-tested. Unit tests currently cover the security-critical libraries rather than the shell scripts.
- Container stdout/stderr is streamed live and via tail snapshots; only platform/deployment/cron/audit logs are persisted in PostgreSQL.
- Frontend lint reports 3 informational React Compiler warnings about `react-hook-form`'s `watch()` (no rule violations).

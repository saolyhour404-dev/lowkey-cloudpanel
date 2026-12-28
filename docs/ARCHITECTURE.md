# L0wkey Cloudpanel — Architecture

> Private cloud infrastructure & deployment management platform.
> Control Plane + Worker Node (Go Agent) architecture.

## 1. High-level topology

```
                          ┌──────────────────────────────────────────────┐
  Administrator ──────▶   │  Caddy (TLS termination, 80/443)             │
  (browser, CLI)          │   ├── /            → Next.js dashboard :3000 │
                          │   ├── /api/*       → Go Control Plane :8080  │
                          │   └── /node.sh     → install-node.sh (static)│
                          └──────────────────────────────────────────────┘
                                          │
                          ┌───────────────┴──────────────────────────────┐
                          │  Control Plane host                          │
                          │   • lowkey-api (Go, Gin)  REST + WS  :8080   │
                          │   • agent gateway (mTLS + WSS)       :8443   │
                          │   • PostgreSQL 16 (metadata, state)  :5432   │
                          │   • Redis 7 (queues, rate limits, hub)       │
                          │   • Asynq workers (alerts, cron, backups)    │
                          │   • CA (node certs), encrypted secrets store │
                          └───────────────┬──────────────────────────────┘
                                          │  mTLS WebSocket (agent initiated)
              ┌───────────────────────────┼───────────────────────────┐
              ▼                           ▼                           ▼
   ┌────────────────────┐      ┌────────────────────┐      ┌────────────────────┐
   │ Worker Node A      │      │ Worker Node B      │      │ Worker Node N      │
   │  lowkey-agent      │      │  lowkey-agent      │      │  lowkey-agent      │
   │  Docker Engine     │      │  Docker Engine     │      │  Docker Engine     │
   │  Caddy container   │      │  Caddy container   │      │  Caddy container   │
   │  App / DB / Worker │      │  App / DB / Worker │      │  App / DB / Worker │
   │  containers        │      │  containers        │      │  containers        │
   └────────────────────┘      └────────────────────┘      └────────────────────┘
```

### Trust boundaries

| Zone | Components | Exposure |
|------|------------|----------|
| Public edge | Caddy on control plane (443/80) | Internet, TLS |
| Private control plane | `lowkey-api` REST/WS (8080), PostgreSQL, Redis | Loopback only (Caddy proxies) |
| Agent gateway | `lowkey-api` mTLS listener (8443) | Worker nodes only; mutual TLS with node certificates |
| Worker node | Docker Engine, `lowkey-agent` | Agent has no public API; local mTLS status listener on loopback |
| Workloads | Application / database / worker containers | Replicas publish loopback ports for node Caddy; the first replica of each app also publishes a stable public port on `0.0.0.0` as its default `http://<node-ip>:<port>` access URL (assigned once, reused on redeploy/rollback, opened in UFW). DB ports are never published unless explicitly enabled |

Docker sockets never leave the node. The agent is the only process with Docker access,
and it exposes a **fixed, allow-listed command protocol** — never an arbitrary shell.

## 2. Components

### 2.1 Dashboard — `apps/web` (Next.js 16, React 19, TypeScript)

- App Router, client-rendered dashboard modules backed by TanStack Query.
- shadcn/ui-style component library in `packages/ui` (Radix primitives + Tailwind v4).
- Zustand stores for UI state (sidebar, active project, command menu).
- React Hook Form + Zod for every form.
- Live updates over three WebSocket endpoints:
  - `/api/v1/ws/events` — deployment progress, node status, notifications, global log tail.
  - `/api/v1/ws/logs` — container log streaming.
  - `/api/v1/ws/terminal` — interactive `docker exec` sessions.
- Next.js `proxy.ts` guards dashboard routes by session-cookie presence; all real
  authorization happens in the Go API.

### 2.2 Control Plane API — `services/api` (Go, Gin)

Layered packages:

| Package | Responsibility |
|---------|----------------|
| `internal/config` | Typed env configuration, validation, secret key loading |
| `internal/crypto` | Argon2id passwords, AES-256-GCM secret box, opaque tokens, TOTP, internal CA/PKI |
| `internal/store` | pgxpool, embedded migrations, one file per domain with explicit SQL |
| `internal/gateway` | Agent gateway (mTLS listener, connection registry, request/response, streams, CRL checks) |
| `internal/realtime` | Browser WebSocket hub (topics, auth via session, origin checks) |
| `internal/orchestrator` | Deployments, scheduling, proxy rendering, databases, workers, cron, backups, alerts, files, firewall, extensions |
| `internal/queue` | Asynq client/server, periodic tasks, webhook deliveries |
| `internal/server` | HTTP router, middleware, handlers grouped by domain |
| `internal/audit` | Audit trail writer |
| `internal/version` | Build version injected via ldflags |
| `migrations/` | Versioned SQL migrations (embedded, applied in order inside transactions) |
| `openapi.yaml` | Versioned OpenAPI 3.1 description served at `/api/v1/openapi.yaml` |

Background jobs (Asynq on Redis):

| Task | Schedule | Purpose |
|------|----------|---------|
| `nodes:health` | 30s | Mark nodes offline after missed heartbeats, emit notifications/alerts |
| `alerts:evaluate` | 60s | Threshold evaluation, alert lifecycle, notification fan-out |
| `cron:dispatch` | 30s | Evaluate due cron jobs and dispatch to agents |
| `backups:schedule` | 60s | Start scheduled backups |
| `backups:recover` | 5m | Fail stuck backup runs |
| `deployments:sweep` | 2m | Fail abandoned deployments |
| `metrics:prune` | 1h | Apply metrics retention |
| `audit:prune` | 24h | Apply audit retention |
| `webhooks:deliver` | on demand | Signed outgoing webhook delivery with retries |

### 2.3 Worker Agent — `services/agent` (Go)

- Single static binary installed as `lowkey-agent.service` (systemd).
- Enrollment: generates an ECDSA P-256 keypair + CSR locally, exchanges a short-lived,
  single-use enrollment token over HTTPS for a node certificate signed by the
  platform CA. Private keys never leave the node.
- Runtime: maintains an outbound mTLS WebSocket connection to the control-plane
  gateway, reconnects with exponential backoff + jitter, sends a metrics snapshot
  every 10 seconds.
- Also serves a local mTLS status API (`/healthz`, `/v1/info`) on `127.0.0.1:<agent_port>`
  (configurable bind address; never exposed publicly).
- Capabilities:
  - Docker Engine API over unix socket (containers, images, exec, logs, stats, networks, volumes).
  - Builds via `docker buildx build --load` (BuildKit) and `docker compose`.
  - Git clone (https only, hardened options) and runtime detection/buildpack Dockerfile generation.
  - Caddy container lifecycle and admin-API configuration (JSON config rendered by the control plane).
  - Direct filesystem management inside managed data roots only (volumes, databases, backups).
  - Database dumps/restores executed inside the database containers (no host DB tools required).
  - Firewall rules applied with validated `ufw` arguments (never a shell string).
  - Extension installation from a compile-time package allow-list.
  - Signed, checksum-verified self-update; certificate rotation.

### 2.4 CLI — `cli/lowkey` (Go, Cobra)

`lowkey` is a single binary. Host-level commands (`status`, `update`, `rollback`,
`repair`, `backup`, `restore`, `uninstall`, `logs`, `version`) run locally against
`/opt/lowkey` and systemd, delegating the operational steps to the maintenance scripts in
`/opt/lowkey/bin/*.sh`. Node/application commands call the Control Plane API using a scoped
API token stored in `~/.config/lowkey/config.json` (0600).

### 2.5 Shared protocol — `pkg/protocol` (Go module)

Envelope and payload definitions shared by API and Agent for the gateway protocol.

## 3. Agent gateway protocol

Transport: WebSocket over TLS 1.3 with mutual TLS. The agent dials the gateway
(`wss://<panel>:8443/agent/v1/connect`). The certificate presented by the agent is
issued by the platform CA; the gateway maps the certificate serial → node, rejects
revoked/unknown serials, and rejects disabled nodes.

Envelope (JSON text frames):

```json
{ "id": "uuid", "type": "request" | "response" | "event", "method": "deploy.run", "params": { }, "result": { }, "error": { "code": "…", "message": "…" } }
```

- `request` / `response`: correlated by `id`; either side may initiate.
- `event`: one-way notifications (`metrics.snapshot`, `deploy.progress`,
  `stream.data`, `stream.end`, `node.event`).
- Long-running calls (`deploy.run`, `cron.run`, `backup.*`, log streaming, terminal)
  emit `event`s carrying `params.stream_id`.

Agent-initiated requests to the control plane: `cert.rotate` (new CSR → new cert).

## 4. Deployment pipeline

```
Admin / webhook / CLI
      │  POST /applications/:id/deploy (or push webhook, or CLI deploy)
      ▼
Control Plane
  • creates application_deployments row (queued)
  • resolves node: manual or intelligent scheduler
  • builds deployment spec (build method, repo/commit or uploaded artifact, env, limits, extensions)
  • calls gateway `deploy.run`
      ▼
Agent
  1. prepare workspace /opt/lowkey/builds/<deployment-id>
  2. obtain source: git clone (shallow, hardened) or download uploaded artifact (signed URL)
  3. detect runtime/build method (package.json, go.mod, Cargo.toml, …) with manual overrides
  4. build image: dockerfile | compose | railpack | nixpacks | image pull | generated buildpack Dockerfile
  5. stream progress events → CP → DB log + realtime hub topic `deployment:<id>`
  6. create containers (non-root by default, cpu/mem limits, no-new-privileges, loopback port; the
     first replica also publishes the app port on a random public host port for the default access
     URL, env vars, volumes, shared `lowkey-net` network)
  7. health-check, then report replicas + host/public ports
      ▼
Control Plane
  • marks deployment running, sets current image/deployment, updates replicas, stores `default_url`
    (`http://<node public ip>:<public port>`) on the application
  • re-renders Caddy routes for all domains of the app and pushes `proxy.apply` to the node
  • DNS and live TLS certificate verification run on demand and from a periodic job every 2 minutes
  • stops/removes previous containers (rollback keeps previous image reference for one-click rollback)
  • writes audit log, emits deployment notifications and outgoing webhooks
```

Build methods:

| Method | Behaviour |
|--------|-----------|
| `auto` | Detect from repository files; Dockerfile → dockerfile, compose → compose, otherwise generated buildpack Dockerfile |
| `dockerfile` | `docker buildx build --load` with configured dockerfile path, base dir, build args |
| `compose` | `docker compose -p lk-<slug> up -d --build`; domains target published loopback ports |
| `railpack` / `nixpacks` | Uses the binary installed on the node when present; clear error otherwise |
| `image` | Pull prebuilt image (with registry credentials when required) |
| `buildpack` (generated) | Multi-stage Dockerfile templates for Node.js/Bun (Next.js, Nuxt, NestJS, Express), Python (FastAPI, Flask, Django), PHP (Laravel with Vite asset build and writable storage, Symfony), Go, Rust, Java, Ruby, .NET and static frontends (Vite, Create React App, Vue CLI, Angular, Astro, Gatsby, SvelteKit, plain HTML) served by nginx, with runtime version, build/start commands, and runtime extensions |

Rollback: creates a new deployment that reuses the image of a previous successful
deployment (no rebuild) and re-points the app.

## 5. Intelligent scheduler

Score-based placement. Hard filters:

- node status `online`, not disabled, not in maintenance, schedulable flag enabled;
- label constraints (`node_selector` key/value pairs on the application);
- location preference (if set, only nodes in that location);
- runtime compatibility (agent capability flags reported at enrollment/heartbeat).

Soft score (higher is better), using *effective* free resources after existing
reservations from applications, workers and databases:

```
score = 40 * freeCPUratio + 40 * freeMemRatio + 10 * freeDiskRatio + 10 * (1 - appCount/20)
```

Manual node selection (`node_id` on the application) bypasses the scheduler.

## 6. Networking model

- **Ingress**: one Caddy container per worker node (`lowkey-caddy`, host network,
  admin API bound to the dedicated loopback port `127.0.0.1:20219` - never Caddy's default
  2019, which a host-level Caddy may own). The control plane renders the full Caddy JSON
  config per node from `domains`, `proxy_configs` and certificate records and pushes it
  via the agent. When TCP ports 80/443 are already bound by the control plane's own system
  Caddy on a single-host install, the agent does not start `lowkey-caddy`: it renders the
  domain routes into `/etc/caddy/lowkey-apps.caddy`, imported by `/etc/caddy/Caddyfile`
  (written by the installer and appended automatically for existing installs), and reloads
  the host Caddy (a rejected config restores the previous routes). Automatic-TLS domains get
  explicit HTTP and HTTPS site blocks so they work both behind a TLS-terminating proxy such
  as Cloudflare and with direct Caddy ACME certificates. Separate worker nodes with ports
  80/443 free keep using the dedicated `lowkey-caddy` container with JSON config loads.
- **Application upstreams**: every replica publishes on `127.0.0.1:<allocated_port>`;
  Caddy load-balances across replica ports. The first replica of each application additionally
  binds the app container port to `0.0.0.0:<public_port>`; the control plane records
  `public_port`/`default_url` (`http://<node public ip>:<public_port>`) so a freshly deployed app is
  reachable immediately without DNS. The public port is chosen on the first deployment and reused
  by every later deployment (redeploy, rollback, scale): the agent stops the previous first replica
  that holds the port for the rollout and restarts it if the new replica fails, falling back to a
  fresh port only when the old one can no longer be bound. It is opened in UFW by the agent when
  UFW is active and kept when the firewall is re-applied from the panel.
- **Container network**: `lowkey-net` Docker bridge per node for application ↔ database
  traffic by container name. Databases publish no host ports unless external access is
  explicitly enabled (and then only the database port, with a firewall rule).
- **Shared data layout on nodes** (bind mounts, not named volumes, so backup and file
  manager operate on controlled host directories):
  - `/opt/lowkey/data/volumes/<volume-id>/` — application persistent volumes
  - `/opt/lowkey/data/databases/<database-id>/` — database data directories
  - `/opt/lowkey/data/caddy/{data,config,certs}` — Caddy state
  - `/opt/lowkey/builds/<deployment-id>/` — transient build workspaces
  - `/opt/lowkey/backups/` — local backup archives

## 7. Real-time architecture

- **Browser → API**: `/ws/events` multiplexes topics. The hub lives in the API process
  and is fanned out via Redis pub/sub (`lowkey:events`), so multiple API replicas stay
  consistent. Subscribers authenticate with the session cookie and an Origin check.
- **Agent → API**: gateway events are forwarded into the hub (metrics, deployment logs,
  log streams, terminal streams, node status).

## 8. Monorepo layout

```
lowkey-cloudpanel/
├── apps/web/                 Next.js dashboard
├── services/api/             Go control plane
├── services/agent/           Go worker agent
├── pkg/protocol/             Shared Go gateway protocol
├── packages/ui/              Shared React/shadcn-style components
├── packages/types/           Shared TypeScript API types
├── packages/config/          Shared tsconfig base
├── cli/lowkey/               Go CLI
├── deploy/docker|caddy|systemd
├── installer/                Bash installers and maintenance scripts
├── docs/
├── scripts/
├── docker-compose.yml
├── .env.example
└── README.md
```

## 9. Design decisions & trade-offs

- **Outbound mTLS agent connection** instead of the control plane dialling agents:
  worker nodes need no inbound management port; NAT and firewalls are not a problem.
  The `agent_port` field configures the agent's loopback mTLS status listener.
- **Host-path bind mounts under `/opt/lowkey/data`** instead of opaque Docker volumes:
  enables safe file management, direct backup/restore, and volume inspection. Paths are
  confined by the agent and validated against traversal/symlink escapes.
- **Caddy container in host network mode**: lets Caddy reach loopback-only upstream
  ports and bind 80/443 without exposing container ports.
- **Generated buildpack Dockerfiles as the default for non-Dockerfile repos**: makes
  railpack/nixpacks optional accelerators rather than mandatory host dependencies.
- **Asynq + Redis for background work**, with all durable state in PostgreSQL.
- **Real-world limitations** (tracked in `docs/ROADMAP.md`): DNS-01 wildcard issuance
  requires a custom Caddy build with the DNS provider module (imported wildcard
  certificates are supported); S3-compatible storage uses the MinIO Go client;
  arm64 installs are supported for builds but verified at runtime by the installer.

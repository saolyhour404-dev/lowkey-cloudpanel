# L0wkey Cloudpanel — Installation Guide

## Supported platforms

| Component | OS | Architecture |
|-----------|----|--------------|
| Control Plane | Ubuntu 22.04 LTS, Ubuntu 24.04 LTS | amd64 (arm64 validated at runtime) |
| Worker Node | Ubuntu 22.04 LTS, Ubuntu 24.04 LTS | amd64 (arm64 validated at runtime) |

Requirements: root/sudo, systemd, a public IPv4 address, ports 22/80/443 free
(plus 8443 for the agent gateway on the control plane unless firewalled to nodes).

## 1. One-command Control Plane install

On a fresh Ubuntu 22.04/24.04 server (root/sudo; point your domain's DNS A/AAAA record at the
server first):

```bash
curl -fsSL https://raw.githubusercontent.com/saolyhour404-dev/lowkey-cloudpanel/main/installer/install.sh | sudo bash -s -- --domain panel.example.com --email admin@example.com
```

Omit `--domain` to install in HTTP mode on the server's IP. By default the installer fetches the
latest signed release from GitHub Releases
(`https://github.com/saolyhour404-dev/lowkey-cloudpanel/releases/latest/download`), verifies the
Ed25519 manifest signature with the embedded release key and checks every SHA-256.

With more options (flags; most also have environment equivalents):

```bash
curl -fsSL https://raw.githubusercontent.com/saolyhour404-dev/lowkey-cloudpanel/main/installer/install.sh | sudo bash -s -- \
  --domain panel.example.com \
  --email admin@example.com \
  --admin-email you@example.com \
  --admin-password 'a-long-passphrase' \
  --release-url https://releases.example.com/lowkey \
  --public-key /root/release.pub
```

Or from a built bundle / your own mirror:

```bash
sudo bash installer/install.sh --bundle dist/lowkey-0.1.0-linux-amd64.tar.gz --domain panel.example.com
curl -fsSL https://panel.example.com/install.sh | sudo bash -s -- --domain panel.example.com --release-url https://releases.example.com/lowkey
```

The installer (`installer/install.sh`) runs these stages and stops on the first failure:

1. OS + architecture detection (Ubuntu 22.04/24.04, x86_64/arm64).
2. Hardware check (≥ 2 vCPU, ≥ 4 GB RAM, ≥ 15 GB free disk; stricter values require `--force`).
3. Port conflict check (3000, 8080, 8443; existing L0wkey services are restarted).
4. Install dependencies: PostgreSQL (Ubuntu package: 16 on 24.04, 14 on 22.04), Redis 7
   (redis.io repository when the distro ships 6.x, with fallback), Caddy 2 (official
   repository, distro fallback), Node.js 22 LTS via NodeSource (distro fallback if ≥ 20),
   UFW, git, curl, openssl, jq, rsync, tar, ca-certificates. Docker Engine is **not**
   installed on the control plane unless `--with-docker` is passed (the control plane does
   not need Docker; worker nodes do).
5. Resolve the release from `--release-url` (default: the project's GitHub "latest release"
   assets; manifest + signature + tarball — remote releases require a verified Ed25519
   signature unless `--allow-unsigned` is given), `--bundle` (directory or `.tar.gz`, local
   or URL) or a bundle placed next to the script. Verify SHA-256 of the artifact and of
   every file listed in `manifest.json`.
6. Configure PostgreSQL: dedicated `lowkey` role with a random password, database `lowkey`.
7. Configure Redis: loopback bind, `requirepass`, systemd supervision (original config kept
   as `/etc/redis/redis.conf.lowkey.bak`).
8. Install the release into `/opt/lowkey/releases/<version>/` and atomically switch
   `/opt/lowkey/current`; install maintenance scripts into `/opt/lowkey/bin/` and symlink
   `/usr/local/bin/lowkey`.
9. Write `/opt/lowkey/config/lowkey.env` (0600) with `LOWKEY_ENV=production`, the public URL,
   `LOWKEY_HTTP_ADDR=127.0.0.1:8080`, `LOWKEY_AGENT_GATEWAY_ADDR=0.0.0.0:8443`, database/Redis
   URLs, a generated `LOWKEY_ENCRYPTION_KEY`, and the update manifest URL when configured.
   Also write `/opt/lowkey/config/update.conf` and store `release.pub` when a public key was given.
10. Render `/etc/caddy/Caddyfile` and validate it with `caddy validate`:
    - `https://<domain>` (or `:80` without a domain / with `--http-only`) → dashboard on `127.0.0.1:3000`
    - `/api/*`, `/ws/*` (streaming-friendly), `/node.sh`, `/install.sh`, `/install/*` → API `127.0.0.1:8080`
    - ACME email from `--email` when a domain is used.
11. Install and enable systemd units `lowkey-api.service` (runs `lowkey-api migrate` in
    `ExecStartPre`, then `serve` as the `lowkey` system user) and `lowkey-web.service`
    (Node running `/opt/lowkey/current/web/start.js` on 127.0.0.1:3000).
12. Set the first owner login. In an interactive terminal (not `--non-interactive`) the
    installer prompts for the admin email and a hidden password (min 12 chars, entered twice);
    leave the email prompt blank to skip seeding and create the owner on the first-run setup
    screen instead. Scripted installs can pass `--admin-email` / `--admin-password` /
    `--admin-name` (without `--admin-password` a random one is generated and printed once in
    the summary). Seeded credentials are appended to the env file for the first boot and
    removed again once the API is healthy.
13. Run migrations, start `lowkey-api`, wait for `/api/v1/healthz`, start `lowkey-web`, restart `caddy`.
14. Configure UFW (unless `--skip-firewall`): allow SSH (current port), 80, 443, 443/udp and
    8443/tcp (the script reminds you to restrict 8443 to your worker nodes).
15. Print the access URL and next steps.

Useful flags: `--http-only`, `--channel stable|beta`, `--non-interactive`, `--force`,
`--no-seed`, `--skip-firewall`, `--with-docker`, `--bundle`, `--release-url`, `--public-key`,
`--allow-unsigned`. Run `bash installer/install.sh --help` for the full list.

### Release bundles

`scripts/build-release.sh` builds everything for Linux and produces `dist/`:

```
dist/
├── lowkey-<version>-linux-<arch>.tar.gz   # lowkey-api, lowkey-agent, lowkey, web.tar.gz, installer/, manifest.json
├── manifest.json                          # version, channel, commit, per-file SHA-256, artifact SHA-256/size, notes
├── manifest.json.sig                      # base64 Ed25519 signature (when --signing-key is used)
└── release/                               # unpacked directory bundle (same contents)
```

```bash
openssl genpkey -algorithm ED25519 -out release-signing.pem      # once
openssl pkey -in release-signing.pem -pubout -out release.pub
bash scripts/build-release.sh --version 0.1.0 --channel stable --signing-key release-signing.pem
```

Publish the tarball, `manifest.json` and `manifest.json.sig` at your release URL and pass
`--release-url https://releases.example.com/lowkey --public-key release.pub` to the installer.
The dashboard is the Next.js standalone output served by `node web/start.js`.

### Installation directory

```
/opt/lowkey/
├── bin/            # lowkey CLI (+ lowkey-api, lowkey-web launcher)
├── releases/       # immutable releases: <version>/{api,web,agent,cli,manifest.json}
├── current -> releases/<version>
├── config/         # lowkey.env, master.key, ca/{ca.key,ca.crt,gateway.crt,gateway.key}
├── data/           # uploads, platform artifacts, backups staging
├── builds/         # (worker role) build workspaces
├── logs/           # lowkey-api.log, lowkey-web.log
└── backups/        # platform + agent backups (mode 0700)
```

Secrets/persistent data (`config/`, `data/`, `backups/`) are separate from immutable
release directories. Updates never overwrite them.

### First-time access

Open `https://<domain>` (or `http://<ip>` — the dashboard shows an explicit insecure
transport warning). If no administrator was seeded, the setup screen lets you create
the owner account once; after that the endpoint is permanently disabled.

## 2. Worker Node install

In the dashboard: **Infrastructure → Nodes → Add Node**. After creating the node, the
dashboard generates a short-lived, single-use enrollment token and an install command:

```bash
curl -fsSL https://panel.example.com/node.sh | sudo bash -s -- --control-plane https://panel.example.com --enroll <ONE_TIME_CODE> --gateway-host panel.example.com
```

Or without parameters (interactive prompts, code never echoed to logs):

```bash
curl -fsSL https://panel.example.com/node.sh | sudo bash
```

The node installer (`installer/install-node.sh`, served as `/node.sh`):

1. Verifies Ubuntu 22.04/24.04 and CPU architecture.
2. Checks CPU, RAM, disk, network connectivity to the control plane (`/api/v1/healthz`) and loopback port availability.
3. Installs Docker Engine (official repository, distro `docker.io` fallback), Buildx, Compose plugin, UFW, git, curl, openssl, jq, and creates the `lowkey` deploy user plus `/opt/lowkey/{data/{volumes,databases,caddy},backups,builds}`.
4. Resolves the `lowkey-agent` binary: `--agent-binary <path|url>` first, then files next to the script (`lowkey-agent-linux-<arch>`, `lowkey-agent`), then the agent bundled in the control plane at `<control-plane>/api/v1/agent/download/<arch>` (override with `--agent-url`). Release builds embed `lowkey-agent` into `lowkey-api` for exactly this purpose (v0.1.1+). Optional `--agent-sha256 <hex>` verifies the checksum.
5. Installs the agent into `/opt/lowkey/bin/` and writes `/etc/systemd/system/lowkey-agent.service`.
6. Runs `lowkey-agent enroll`: the agent generates an ECDSA keypair + CSR locally and
   exchanges the enrollment code at `POST /api/v1/agent/enroll` for a signed node
   certificate (code is single-use and expires in 15 minutes; the installer hands it to
   the agent through a private temporary file, never on the command line or in logs).
7. Writes `/etc/lowkey/agent/{agent.key,agent.crt,ca.crt,config.json}` (key and config 0600).
8. Configures UFW to allow 80/443 and the SSH port; the agent needs **no inbound port**
   (it dials the control plane gateway on 8443). Optional local status listener binds
   to 127.0.0.1 only.
9. Starts `lowkey-agent.service`, which connects over mTLS, reports metrics, and the
   node appears **Online** in the dashboard.
10. The agent pulls and starts the `lowkey-caddy` reverse-proxy container on first use. Its
    admin API uses the dedicated loopback port `127.0.0.1:20219` (not Caddy's default 2019)
    and it is not started when TCP ports 80/443 are already in use on the host. When the
    agent runs on the control-plane VPS itself (single-host), the panel's system Caddy owns
    those ports, so the agent instead writes application domain routes to
    `/etc/caddy/lowkey-apps.caddy` (imported by `/etc/caddy/Caddyfile`; added by
    `install.sh` and appended automatically for existing installs) and reloads Caddy.
    Default `http://<ip>:<port>` deployments and custom domains (automatic HTTPS or HTTP
    behind Cloudflare) both work on the same host. The installer also leaves an existing
    shared `/opt/lowkey` data root at its original permissions so the control-plane services
    keep working.

The node install command and the `gateway_url` written to the agent's config are derived from the
web domain you use to open the panel (auto-detected from the request host, with `LOWKEY_PUBLIC_URL`
as fallback), and the control plane extends its gateway TLS certificate to cover that domain during
enrollment. Changing the panel's domain therefore does not require hand-editing agent configs —
generate a fresh enrollment command in the dashboard and re-run it on the node.

Agent config (`/etc/lowkey/agent/config.json`):

```json
{
  "node_id": "…",
  "gateway_url": "wss://panel.example.com:8443/agent/v1/connect",
  "agent_port": 9443,
  "listen_addr": "127.0.0.1",
  "data_dir": "/opt/lowkey/data",
  "backup_dir": "/opt/lowkey/backups",
  "builds_dir": "/opt/lowkey/builds"
}
```

## 3. Updates

```bash
sudo lowkey update --check     # fetch signed manifest, compare versions
sudo lowkey update             # backup DB → download → verify → migrate → atomic switch → health checks
sudo lowkey rollback           # switch to previous release, restart, health check
```

`update.sh` reads `/opt/lowkey/config/update.conf` (release base URL, channel, public key),
fetches `manifest.json` (+ `manifest.json.sig`), verifies the Ed25519 signature and the
artifact/manifest SHA-256 checksums, takes a PostgreSQL custom-format dump into
`/opt/lowkey/backups/pre-update/pre-update-<version>-<ts>.dump`, installs the new release
into `/opt/lowkey/releases/<version>/`, runs migrations with the new binary, switches the
`current` symlink (keeping `previous`), restarts `lowkey-api` and `lowkey-web`, and checks
`/api/v1/healthz` plus the dashboard. If the new release fails health checks it switches
back to the previous release automatically. Everything is appended to
`/opt/lowkey/logs/update.log`.

Channels: `stable` (default) or `beta` (`--channel` or `LOWKEY_UPDATE_CHANNEL` in `update.conf` /
`lowkey.env`). `lowkey update --check` only compares the installed version with the manifest.

## 4. Repair, backup, restore, uninstall

```bash
sudo lowkey repair                 # re-verify/repair directories, permissions, symlinks, scripts, services, migrations, Caddy, health
sudo lowkey backup                 # platform backup archive (pg_dump + config) in the API-compatible format
sudo lowkey backup --to s3://bucket/prefix         # also upload with the AWS CLI (aws s3 cp)
sudo lowkey restore /opt/lowkey/backups/platform/lowkey-platform-<ts>.tar.gz
sudo lowkey uninstall              # removes services + release files; keeps config, data and backups
sudo lowkey uninstall --purge      # additionally removes /opt/lowkey, /etc/lowkey and drops the platform database/role
```

`backup.sh` writes `lowkey-platform-backup/v1` archives (manifest.json + database.dump +
config/) with mode 0600 into `/opt/lowkey/backups/platform/` and verifies them by reading
the archive back. `restore.sh` stops `lowkey-web`/`lowkey-api`, resets the `public` schema,
restores the dump with `pg_restore`, restores `config/` (keeping a safety copy of the
previous config in `backups/config-before-restore-<ts>.tar.gz`), and restarts services.

`uninstall.sh` (default) refuses to delete `/opt/lowkey/config`, `data`, `backups` or Docker
volumes; `--purge` deletes them, drops the `lowkey` database and role, and removes
`/etc/lowkey` (worker agent config, if present). System packages (PostgreSQL, Redis, Caddy,
Node.js) are left installed. Removing a node from the dashboard never deletes workloads or
data on the node automatically.

> Note: all installer and maintenance scripts are syntax-checked and wired into the API/CLI,
> but have not yet had a clean-VM end-to-end validation pass in this workspace (see
> `docs/ROADMAP.md`). Test `install.sh`, `update.sh` and `restore.sh` on a disposable VM
> before relying on them in production.

## 5. Docker Compose quickstart (single host / evaluation)

```bash
cp .env.example .env
# edit LOWKEY_PUBLIC_URL, LOWKEY_ENCRYPTION_KEY (openssl rand -base64 32)
docker compose up -d --build
```

Services: `postgres`, `redis`, `api` (HTTP 8080 + mTLS gateway 8443), `web` (3000),
`caddy` (80/443). For a real worker node, install the agent via the Node installer
pointing at `https://<host>`.

## 6. Local development

Prerequisites: Go ≥ 1.26, Node ≥ 20.9, pnpm ≥ 9 (`corepack enable`), Docker (for
PostgreSQL/Redis), make (optional).

```bash
make deps            # go work sync + pnpm install
make dev-deps        # docker compose up -d postgres redis
make api-dev         # runs migrations and starts API on :8080 (auto-migrate, dev defaults)
make web-dev         # Next.js dev server on :3000 (rewrites /api/v1, /node.sh, /install.sh → :8080)
make agent-dev       # optional: agent locally (needs Linux + Docker + enrollment)
make test            # Go unit tests + web typecheck + lint
make build-linux     # static Linux binaries into bin/linux/
make build-release   # Linux release bundle into dist/
```

The API serves embedded installer scripts at `/install.sh` and `/node.sh`. After editing
`installer/*.sh`, run `bash scripts/sync-installers.sh` (or `make sync-installers` / `make
build-linux` / `make build-release`, which run it automatically) before rebuilding the API.

On Windows, `scripts/build-release.sh` works from Git Bash (Node.js and Go required);
`bash -n` syntax checks can be run in WSL.

-- L0wkey Cloudpanel — initial schema
-- All primary keys are UUIDs (pgcrypto.gen_random_uuid()). Timestamps are timestamptz.

CREATE EXTENSION IF NOT EXISTS pgcrypto;

-- ---------------------------------------------------------------------------
-- Administrators, sessions, API tokens
-- ---------------------------------------------------------------------------
CREATE TABLE administrators (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    email           text NOT NULL,
    name            text NOT NULL,
    password_hash   text NOT NULL,
    role            text NOT NULL DEFAULT 'owner' CHECK (role IN ('owner','admin','operator','viewer')),
    totp_secret     text,
    totp_enabled    boolean NOT NULL DEFAULT false,
    is_active       boolean NOT NULL DEFAULT true,
    last_login_at   timestamptz,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX administrators_email_lower_uq ON administrators (lower(email));

CREATE TABLE sessions (
    id                    uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    admin_id              uuid NOT NULL REFERENCES administrators(id) ON DELETE CASCADE,
    token_hash            text NOT NULL UNIQUE,
    csrf_token_hash       text NOT NULL,
    ip                    text,
    user_agent            text,
    expires_at            timestamptz NOT NULL,
    absolute_expires_at   timestamptz NOT NULL,
    revoked_at            timestamptz,
    last_seen_at          timestamptz NOT NULL DEFAULT now(),
    created_at            timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX sessions_admin_idx ON sessions (admin_id);

CREATE TABLE api_tokens (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    admin_id      uuid NOT NULL REFERENCES administrators(id) ON DELETE CASCADE,
    name          text NOT NULL,
    token_prefix  text NOT NULL UNIQUE,
    token_hash    text NOT NULL UNIQUE,
    scopes        text[] NOT NULL DEFAULT '{read}',
    expires_at    timestamptz,
    last_used_at  timestamptz,
    revoked_at    timestamptz,
    created_at    timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX api_tokens_admin_idx ON api_tokens (admin_id);

-- ---------------------------------------------------------------------------
-- Projects & environments
-- ---------------------------------------------------------------------------
CREATE TABLE projects (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name        text NOT NULL,
    slug        text NOT NULL UNIQUE,
    description text NOT NULL DEFAULT '',
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    deleted_at  timestamptz
);

CREATE TABLE environments (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id  uuid NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    name        text NOT NULL,
    slug        text NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    UNIQUE (project_id, slug)
);

-- ---------------------------------------------------------------------------
-- Nodes, enrollment, credentials, metrics, commands, containers
-- ---------------------------------------------------------------------------
CREATE TABLE nodes (
    id                 uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name               text NOT NULL UNIQUE,
    public_ip          text NOT NULL,
    private_ip         text,
    ssh_port           integer NOT NULL DEFAULT 22 CHECK (ssh_port BETWEEN 1 AND 65535),
    agent_port         integer NOT NULL DEFAULT 9443 CHECK (agent_port BETWEEN 1 AND 65535),
    location           text NOT NULL DEFAULT '',
    description        text NOT NULL DEFAULT '',
    tags               text[] NOT NULL DEFAULT '{}',
    labels             jsonb NOT NULL DEFAULT '{}',
    status             text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','online','offline','disabled','maintenance')),
    maintenance_mode   boolean NOT NULL DEFAULT false,
    schedulable        boolean NOT NULL DEFAULT true,
    drain              boolean NOT NULL DEFAULT false,
    agent_version      text,
    os_info            text,
    arch               text,
    hostname           text,
    docker_version     text,
    caddy_version      text,
    capabilities       jsonb NOT NULL DEFAULT '{}',
    cpu_cores          integer,
    total_memory_mb    bigint,
    total_disk_mb      bigint,
    caddy_status       text,
    last_heartbeat_at  timestamptz,
    enrolled_at        timestamptz,
    disabled_at        timestamptz,
    created_at         timestamptz NOT NULL DEFAULT now(),
    updated_at         timestamptz NOT NULL DEFAULT now(),
    deleted_at         timestamptz
);
CREATE INDEX nodes_status_idx ON nodes (status) WHERE deleted_at IS NULL;

CREATE TABLE node_enrollment_tokens (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    node_id      uuid NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    token_hash   text NOT NULL UNIQUE,
    token_prefix text NOT NULL,
    expires_at   timestamptz NOT NULL,
    used_at      timestamptz,
    created_by   uuid REFERENCES administrators(id) ON DELETE SET NULL,
    created_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX node_enrollment_tokens_node_idx ON node_enrollment_tokens (node_id);

CREATE TABLE node_credentials (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    node_id         uuid NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    cert_serial     text NOT NULL UNIQUE,
    cert_pem        text NOT NULL,
    cert_expires_at timestamptz NOT NULL,
    revoked_at      timestamptz,
    rotated_at      timestamptz,
    created_at      timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX node_credentials_node_idx ON node_credentials (node_id);

CREATE TABLE node_metrics (
    id                  bigserial PRIMARY KEY,
    node_id             uuid NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    ts                  timestamptz NOT NULL DEFAULT now(),
    cpu_percent         real NOT NULL DEFAULT 0,
    mem_used_mb         bigint NOT NULL DEFAULT 0,
    mem_total_mb        bigint NOT NULL DEFAULT 0,
    disk_used_mb        bigint NOT NULL DEFAULT 0,
    disk_total_mb       bigint NOT NULL DEFAULT 0,
    net_rx_bytes        bigint NOT NULL DEFAULT 0,
    net_tx_bytes        bigint NOT NULL DEFAULT 0,
    load1               real NOT NULL DEFAULT 0,
    load5               real NOT NULL DEFAULT 0,
    load15              real NOT NULL DEFAULT 0,
    uptime_seconds      bigint NOT NULL DEFAULT 0,
    container_count     integer NOT NULL DEFAULT 0,
    running_containers  integer NOT NULL DEFAULT 0,
    docker_ok           boolean NOT NULL DEFAULT true
);
CREATE INDEX node_metrics_node_ts_idx ON node_metrics (node_id, ts DESC);
CREATE INDEX node_metrics_ts_idx ON node_metrics (ts);

CREATE TABLE node_commands (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    node_id      uuid NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    kind         text NOT NULL,
    params       jsonb NOT NULL DEFAULT '{}',
    status       text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','sent','succeeded','failed','timeout')),
    result       jsonb,
    error        text,
    requested_by uuid REFERENCES administrators(id) ON DELETE SET NULL,
    duration_ms  integer,
    created_at   timestamptz NOT NULL DEFAULT now(),
    finished_at  timestamptz
);
CREATE INDEX node_commands_node_idx ON node_commands (node_id, created_at DESC);

CREATE TABLE containers (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    node_id         uuid NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    docker_id       text NOT NULL,
    container_name  text NOT NULL,
    image           text NOT NULL DEFAULT '',
    state           text NOT NULL DEFAULT '',
    status          text NOT NULL DEFAULT '',
    kind            text NOT NULL DEFAULT 'other',
    application_id  uuid,
    database_id     uuid,
    worker_id       uuid,
    labels          jsonb NOT NULL DEFAULT '{}',
    ports           jsonb NOT NULL DEFAULT '[]',
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    UNIQUE (node_id, docker_id)
);
CREATE INDEX containers_node_idx ON containers (node_id);

-- ---------------------------------------------------------------------------
-- Applications, deployments, replicas
-- ---------------------------------------------------------------------------
CREATE TABLE applications (
    id                  uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id          uuid NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    environment_id      uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
    name                text NOT NULL,
    slug                text NOT NULL,
    description         text NOT NULL DEFAULT '',
    node_id             uuid REFERENCES nodes(id) ON DELETE SET NULL,
    node_selector       jsonb NOT NULL DEFAULT '{}',
    location_preference text NOT NULL DEFAULT '',
    build_method        text NOT NULL DEFAULT 'auto' CHECK (build_method IN ('auto','dockerfile','compose','railpack','nixpacks','image','buildpack')),
    source_type         text NOT NULL DEFAULT 'git' CHECK (source_type IN ('git','image','compose','upload','cli')),
    repo_url            text,
    repo_branch         text NOT NULL DEFAULT 'main',
    github_repo         text,
    docker_image        text,
    docker_tag          text NOT NULL DEFAULT 'latest',
    dockerfile_path     text NOT NULL DEFAULT 'Dockerfile',
    base_directory      text NOT NULL DEFAULT '',
    build_command       text,
    start_command       text,
    install_command     text,
    publish_directory   text,
    runtime             text,
    runtime_version     text,
    port                integer NOT NULL DEFAULT 3000 CHECK (port BETWEEN 1 AND 65535),
    health_check_path   text NOT NULL DEFAULT '/',
    health_check_port   integer,
    replicas            integer NOT NULL DEFAULT 1 CHECK (replicas BETWEEN 0 AND 50),
    cpu_limit           double precision NOT NULL DEFAULT 0.5,
    memory_limit_mb     integer NOT NULL DEFAULT 512,
    pids_limit          integer NOT NULL DEFAULT 512,
    run_as_user         text NOT NULL DEFAULT '1000:1000',
    restart_policy      text NOT NULL DEFAULT 'unless-stopped' CHECK (restart_policy IN ('no','always','on-failure','unless-stopped')),
    auto_deploy         boolean NOT NULL DEFAULT false,
    compose_file        text NOT NULL DEFAULT 'docker-compose.yml',
    compose_content     text,
    build_args          jsonb NOT NULL DEFAULT '{}',
    extensions          text[] NOT NULL DEFAULT '{}',
    registry_id         uuid,
    status              text NOT NULL DEFAULT 'created',
    status_message      text,
    current_image       text,
    current_deployment_id uuid,
    deployed_commit     text,
    last_deployed_at    timestamptz,
    created_at          timestamptz NOT NULL DEFAULT now(),
    updated_at          timestamptz NOT NULL DEFAULT now(),
    deleted_at          timestamptz,
    UNIQUE (project_id, slug)
);
CREATE INDEX applications_node_idx ON applications (node_id);
CREATE INDEX applications_project_idx ON applications (project_id);

CREATE TABLE application_deployments (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    application_id   uuid NOT NULL REFERENCES applications(id) ON DELETE CASCADE,
    node_id          uuid REFERENCES nodes(id) ON DELETE SET NULL,
    status           text NOT NULL DEFAULT 'queued' CHECK (status IN ('queued','building','deploying','running','failed','cancelled')),
    trigger          text NOT NULL DEFAULT 'manual',
    commit_sha       text,
    commit_message   text,
    image_ref        text,
    runtime_detected text,
    build_method_used text,
    log_text         text NOT NULL DEFAULT '',
    error            text,
    duration_ms      integer,
    rollback_of      uuid REFERENCES application_deployments(id) ON DELETE SET NULL,
    created_by       uuid REFERENCES administrators(id) ON DELETE SET NULL,
    created_at       timestamptz NOT NULL DEFAULT now(),
    started_at       timestamptz,
    finished_at      timestamptz
);
CREATE INDEX application_deployments_app_idx ON application_deployments (application_id, created_at DESC);
CREATE INDEX application_deployments_status_idx ON application_deployments (status);

ALTER TABLE applications
    ADD CONSTRAINT applications_current_deployment_fk
    FOREIGN KEY (current_deployment_id) REFERENCES application_deployments(id) ON DELETE SET NULL;

CREATE TABLE application_replicas (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    application_id  uuid NOT NULL REFERENCES applications(id) ON DELETE CASCADE,
    deployment_id   uuid REFERENCES application_deployments(id) ON DELETE SET NULL,
    node_id         uuid REFERENCES nodes(id) ON DELETE SET NULL,
    replica_index   integer NOT NULL,
    container_name  text NOT NULL,
    container_id    text NOT NULL DEFAULT '',
    host_port       integer NOT NULL,
    status          text NOT NULL DEFAULT 'running',
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    UNIQUE (application_id, replica_index)
);

CREATE TABLE environment_variables (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    application_id   uuid REFERENCES applications(id) ON DELETE CASCADE,
    worker_id        uuid,
    key              text NOT NULL,
    value_encrypted  text NOT NULL,
    is_secret        boolean NOT NULL DEFAULT false,
    scope            text NOT NULL DEFAULT 'runtime' CHECK (scope IN ('runtime','build','both')),
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now(),
    CHECK ((application_id IS NOT NULL) <> (worker_id IS NOT NULL))
);
CREATE UNIQUE INDEX env_vars_app_key_uq ON environment_variables (application_id, key) WHERE application_id IS NOT NULL;
CREATE UNIQUE INDEX env_vars_worker_key_uq ON environment_variables (worker_id, key) WHERE worker_id IS NOT NULL;

-- ---------------------------------------------------------------------------
-- Domains, certificates, proxy configs
-- ---------------------------------------------------------------------------
CREATE TABLE ssl_certificates (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    domain          text NOT NULL,
    provider        text NOT NULL DEFAULT 'letsencrypt' CHECK (provider IN ('letsencrypt','custom')),
    challenge       text NOT NULL DEFAULT 'http-01' CHECK (challenge IN ('http-01','dns-01','tls-alpn')),
    cert_pem        text,
    key_encrypted   text,
    chain_pem       text,
    not_before      timestamptz,
    not_after       timestamptz,
    auto_renew      boolean NOT NULL DEFAULT true,
    status          text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','issued','expiring','expired','error')),
    last_error      text,
    issued_at       timestamptz,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ssl_certificates_domain_idx ON ssl_certificates (domain);
CREATE UNIQUE INDEX ssl_certificates_managed_uq ON ssl_certificates (domain) WHERE provider = 'letsencrypt';

CREATE TABLE domains (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    domain          text NOT NULL UNIQUE,
    application_id  uuid REFERENCES applications(id) ON DELETE CASCADE,
    node_id         uuid REFERENCES nodes(id) ON DELETE SET NULL,
    upstream_url    text,
    upstream_port   integer CHECK (upstream_port BETWEEN 1 AND 65535),
    ssl_mode        text NOT NULL DEFAULT 'auto' CHECK (ssl_mode IN ('auto','letsencrypt','custom','none')),
    certificate_id  uuid REFERENCES ssl_certificates(id) ON DELETE SET NULL,
    redirect_to     text,
    redirect_code   integer NOT NULL DEFAULT 308 CHECK (redirect_code IN (301,302,307,308)),
    proxy_config    jsonb NOT NULL DEFAULT '{}',
    dns_status      text NOT NULL DEFAULT 'pending' CHECK (dns_status IN ('pending','verified','mismatch')),
    dns_records     jsonb NOT NULL DEFAULT '[]',
    dns_checked_at  timestamptz,
    status          text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','active','error')),
    last_error      text,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX domains_app_idx ON domains (application_id);
CREATE INDEX domains_node_idx ON domains (node_id);

CREATE TABLE proxy_configs (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    node_id     uuid NOT NULL UNIQUE REFERENCES nodes(id) ON DELETE CASCADE,
    config      jsonb NOT NULL DEFAULT '{}',
    checksum    text NOT NULL DEFAULT '',
    status      text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','applied','error')),
    last_error  text,
    applied_at  timestamptz,
    updated_at  timestamptz NOT NULL DEFAULT now()
);

-- ---------------------------------------------------------------------------
-- Workers, cron jobs
-- ---------------------------------------------------------------------------
CREATE TABLE workers (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    application_id   uuid NOT NULL REFERENCES applications(id) ON DELETE CASCADE,
    name             text NOT NULL,
    worker_type      text NOT NULL DEFAULT 'custom' CHECK (worker_type IN ('queue','nodejs','python','laravel','celery','bullmq','custom')),
    command          text NOT NULL,
    replicas         integer NOT NULL DEFAULT 1 CHECK (replicas BETWEEN 0 AND 20),
    concurrency      integer NOT NULL DEFAULT 1 CHECK (concurrency BETWEEN 1 AND 1000),
    cpu_limit        double precision NOT NULL DEFAULT 0.25,
    memory_limit_mb  integer NOT NULL DEFAULT 256,
    restart_policy   text NOT NULL DEFAULT 'unless-stopped' CHECK (restart_policy IN ('no','always','on-failure','unless-stopped')),
    status           text NOT NULL DEFAULT 'stopped',
    container_names  text[] NOT NULL DEFAULT '{}',
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now(),
    deleted_at       timestamptz
);
CREATE INDEX workers_app_idx ON workers (application_id);

ALTER TABLE environment_variables
    ADD CONSTRAINT environment_variables_worker_fk
    FOREIGN KEY (worker_id) REFERENCES workers(id) ON DELETE CASCADE;

CREATE TABLE cron_jobs (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    application_id  uuid NOT NULL REFERENCES applications(id) ON DELETE CASCADE,
    worker_id       uuid REFERENCES workers(id) ON DELETE SET NULL,
    name            text NOT NULL,
    schedule        text NOT NULL,
    timezone        text NOT NULL DEFAULT 'UTC',
    command         text NOT NULL,
    enabled         boolean NOT NULL DEFAULT true,
    last_run_at     timestamptz,
    last_status     text,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    deleted_at      timestamptz
);
CREATE INDEX cron_jobs_app_idx ON cron_jobs (application_id);

CREATE TABLE cron_job_runs (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    cron_job_id  uuid NOT NULL REFERENCES cron_jobs(id) ON DELETE CASCADE,
    status       text NOT NULL DEFAULT 'running' CHECK (status IN ('running','success','failed')),
    trigger      text NOT NULL DEFAULT 'schedule' CHECK (trigger IN ('schedule','manual')),
    started_at   timestamptz NOT NULL DEFAULT now(),
    finished_at  timestamptz,
    exit_code    integer,
    output       text NOT NULL DEFAULT '',
    error        text,
    duration_ms  integer
);
CREATE INDEX cron_job_runs_job_idx ON cron_job_runs (cron_job_id, started_at DESC);

-- ---------------------------------------------------------------------------
-- Databases, storage, SSH keys, firewall
-- ---------------------------------------------------------------------------
CREATE TABLE databases (
    id                 uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id         uuid NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    environment_id     uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
    name               text NOT NULL,
    type               text NOT NULL CHECK (type IN ('postgres','mysql','mariadb','mongo','redis')),
    version            text NOT NULL,
    node_id            uuid REFERENCES nodes(id) ON DELETE SET NULL,
    cpu_limit          double precision NOT NULL DEFAULT 0.5,
    memory_limit_mb    integer NOT NULL DEFAULT 512,
    storage_mb         integer NOT NULL DEFAULT 5120,
    db_name            text NOT NULL,
    username           text NOT NULL,
    password_encrypted text NOT NULL,
    external_access    boolean NOT NULL DEFAULT false,
    external_port      integer,
    container_name     text NOT NULL DEFAULT '',
    internal_host      text NOT NULL DEFAULT '',
    internal_port      integer NOT NULL DEFAULT 0,
    status             text NOT NULL DEFAULT 'creating',
    status_message     text,
    created_at         timestamptz NOT NULL DEFAULT now(),
    updated_at         timestamptz NOT NULL DEFAULT now(),
    deleted_at         timestamptz
);
CREATE INDEX databases_project_idx ON databases (project_id);
CREATE INDEX databases_node_idx ON databases (node_id);

ALTER TABLE containers
    ADD CONSTRAINT containers_database_fk FOREIGN KEY (database_id) REFERENCES databases(id) ON DELETE SET NULL;
ALTER TABLE containers
    ADD CONSTRAINT containers_application_fk FOREIGN KEY (application_id) REFERENCES applications(id) ON DELETE SET NULL;
ALTER TABLE containers
    ADD CONSTRAINT containers_worker_fk FOREIGN KEY (worker_id) REFERENCES workers(id) ON DELETE SET NULL;

CREATE TABLE storage_volumes (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    node_id         uuid REFERENCES nodes(id) ON DELETE SET NULL,
    name            text NOT NULL,
    relative_path   text NOT NULL,
    application_id  uuid REFERENCES applications(id) ON DELETE CASCADE,
    database_id     uuid REFERENCES databases(id) ON DELETE CASCADE,
    mount_path      text NOT NULL DEFAULT '',
    size_bytes      bigint,
    used_bytes      bigint,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    deleted_at      timestamptz
);
CREATE INDEX storage_volumes_node_idx ON storage_volumes (node_id);
CREATE INDEX storage_volumes_app_idx ON storage_volumes (application_id);

CREATE TABLE ssh_keys (
    id                    uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name                  text NOT NULL,
    public_key            text NOT NULL,
    fingerprint           text NOT NULL UNIQUE,
    private_key_encrypted text,
    created_at            timestamptz NOT NULL DEFAULT now(),
    updated_at            timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE firewall_rules (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    node_id     uuid NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    name        text NOT NULL DEFAULT '',
    action      text NOT NULL CHECK (action IN ('allow','deny','limit')),
    protocol    text NOT NULL CHECK (protocol IN ('tcp','udp')),
    port_start  integer NOT NULL CHECK (port_start BETWEEN 1 AND 65535),
    port_end    integer NOT NULL CHECK (port_end BETWEEN 1 AND 65535),
    source      text NOT NULL DEFAULT 'any',
    enabled     boolean NOT NULL DEFAULT true,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX firewall_rules_node_idx ON firewall_rules (node_id);

-- ---------------------------------------------------------------------------
-- Registries, integrations, extensions
-- ---------------------------------------------------------------------------
CREATE TABLE registries (
    id                 uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name               text NOT NULL,
    url                text NOT NULL,
    username           text NOT NULL DEFAULT '',
    password_encrypted text NOT NULL DEFAULT '',
    created_at         timestamptz NOT NULL DEFAULT now(),
    updated_at         timestamptz NOT NULL DEFAULT now()
);

ALTER TABLE applications
    ADD CONSTRAINT applications_registry_fk FOREIGN KEY (registry_id) REFERENCES registries(id) ON DELETE SET NULL;

CREATE TABLE integrations (
    id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    provider          text NOT NULL UNIQUE,
    config            jsonb NOT NULL DEFAULT '{}',
    secrets_encrypted text NOT NULL DEFAULT '',
    status            text NOT NULL DEFAULT 'configured',
    last_synced_at    timestamptz,
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE node_extensions (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    node_id        uuid NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    extension_key  text NOT NULL,
    status         text NOT NULL DEFAULT 'installed',
    version        text,
    last_error     text,
    installed_at   timestamptz,
    updated_at     timestamptz NOT NULL DEFAULT now(),
    UNIQUE (node_id, extension_key)
);

-- ---------------------------------------------------------------------------
-- Backups
-- ---------------------------------------------------------------------------
CREATE TABLE backup_schedules (
    id                   uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name                 text NOT NULL,
    type                 text NOT NULL CHECK (type IN ('platform','database','volume')),
    target_id            uuid,
    node_id              uuid REFERENCES nodes(id) ON DELETE SET NULL,
    cron                 text NOT NULL,
    timezone             text NOT NULL DEFAULT 'UTC',
    storage              text NOT NULL DEFAULT 'local' CHECK (storage IN ('local','s3')),
    s3_config_encrypted  text,
    retention_days       integer NOT NULL DEFAULT 14 CHECK (retention_days BETWEEN 1 AND 3650),
    enabled              boolean NOT NULL DEFAULT true,
    last_run_at          timestamptz,
    created_at           timestamptz NOT NULL DEFAULT now(),
    updated_at           timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE backups (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name            text NOT NULL,
    type            text NOT NULL CHECK (type IN ('platform','database','volume')),
    target_id       uuid,
    node_id         uuid REFERENCES nodes(id) ON DELETE SET NULL,
    storage         text NOT NULL DEFAULT 'local' CHECK (storage IN ('local','s3')),
    file_name       text NOT NULL DEFAULT '',
    size_bytes      bigint,
    checksum_sha256 text,
    status          text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','running','completed','failed')),
    verified        boolean NOT NULL DEFAULT false,
    verified_at     timestamptz,
    error           text,
    schedule_id     uuid REFERENCES backup_schedules(id) ON DELETE SET NULL,
    created_by      uuid REFERENCES administrators(id) ON DELETE SET NULL,
    started_at      timestamptz,
    finished_at     timestamptz,
    created_at      timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX backups_created_idx ON backups (created_at DESC);

-- ---------------------------------------------------------------------------
-- Alerts, notifications, webhooks, logs, audit, settings
-- ---------------------------------------------------------------------------
CREATE TABLE alerts (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    type            text NOT NULL,
    severity        text NOT NULL DEFAULT 'warning' CHECK (severity IN ('warning','critical')),
    node_id         uuid REFERENCES nodes(id) ON DELETE CASCADE,
    application_id  uuid REFERENCES applications(id) ON DELETE CASCADE,
    title           text NOT NULL,
    message         text NOT NULL DEFAULT '',
    status          text NOT NULL DEFAULT 'active' CHECK (status IN ('active','acknowledged','resolved')),
    metadata        jsonb NOT NULL DEFAULT '{}',
    first_seen_at   timestamptz NOT NULL DEFAULT now(),
    last_seen_at    timestamptz NOT NULL DEFAULT now(),
    resolved_at     timestamptz,
    acknowledged_at timestamptz,
    acknowledged_by uuid REFERENCES administrators(id) ON DELETE SET NULL
);
CREATE INDEX alerts_status_idx ON alerts (status, last_seen_at DESC);

CREATE TABLE notifications (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    type        text NOT NULL DEFAULT 'info' CHECK (type IN ('info','success','warning','error')),
    category    text NOT NULL DEFAULT 'system',
    title       text NOT NULL,
    message     text NOT NULL DEFAULT '',
    link        text,
    read_at     timestamptz,
    created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX notifications_created_idx ON notifications (created_at DESC);

CREATE TABLE notification_channels (
    id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name              text NOT NULL,
    kind              text NOT NULL CHECK (kind IN ('webhook','slack','discord','email')),
    config_encrypted  text NOT NULL,
    events            text[] NOT NULL DEFAULT '{}',
    enabled           boolean NOT NULL DEFAULT true,
    last_status       text,
    last_used_at      timestamptz,
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE webhooks (
    id                 uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name               text NOT NULL,
    url                text NOT NULL,
    secret_encrypted   text NOT NULL DEFAULT '',
    events             text[] NOT NULL DEFAULT '{}',
    enabled            boolean NOT NULL DEFAULT true,
    last_triggered_at  timestamptz,
    last_status        text,
    created_at         timestamptz NOT NULL DEFAULT now(),
    updated_at         timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE webhook_deliveries (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    webhook_id   uuid NOT NULL REFERENCES webhooks(id) ON DELETE CASCADE,
    event        text NOT NULL,
    url          text NOT NULL,
    status_code  integer,
    success      boolean NOT NULL DEFAULT false,
    error        text,
    duration_ms  integer,
    created_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX webhook_deliveries_webhook_idx ON webhook_deliveries (webhook_id, created_at DESC);

CREATE TABLE log_entries (
    id              bigserial PRIMARY KEY,
    ts              timestamptz NOT NULL DEFAULT now(),
    source          text NOT NULL DEFAULT 'system',
    level           text NOT NULL DEFAULT 'info',
    node_id         uuid REFERENCES nodes(id) ON DELETE SET NULL,
    application_id  uuid REFERENCES applications(id) ON DELETE SET NULL,
    message         text NOT NULL,
    metadata        jsonb NOT NULL DEFAULT '{}'
);
CREATE INDEX log_entries_ts_idx ON log_entries (ts DESC);
CREATE INDEX log_entries_source_ts_idx ON log_entries (source, ts DESC);

CREATE TABLE audit_logs (
    id             bigserial PRIMARY KEY,
    ts             timestamptz NOT NULL DEFAULT now(),
    admin_id       uuid REFERENCES administrators(id) ON DELETE SET NULL,
    actor_type     text NOT NULL DEFAULT 'system',
    actor_label    text NOT NULL DEFAULT 'system',
    action         text NOT NULL,
    resource_type  text NOT NULL DEFAULT '',
    resource_id    text NOT NULL DEFAULT '',
    metadata       jsonb NOT NULL DEFAULT '{}',
    ip             text NOT NULL DEFAULT '',
    user_agent     text NOT NULL DEFAULT ''
);
CREATE INDEX audit_logs_ts_idx ON audit_logs (ts DESC);
CREATE INDEX audit_logs_action_idx ON audit_logs (action, ts DESC);
CREATE INDEX audit_logs_resource_idx ON audit_logs (resource_type, resource_id);

CREATE TABLE system_settings (
    key         text PRIMARY KEY,
    value       jsonb NOT NULL,
    updated_at  timestamptz NOT NULL DEFAULT now(),
    updated_by  uuid REFERENCES administrators(id) ON DELETE SET NULL
);

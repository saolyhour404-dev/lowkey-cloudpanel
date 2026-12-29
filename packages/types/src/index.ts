// Shared API types for L0wkey Cloudpanel (mirrors services/api JSON responses).

export type Role = "owner" | "admin" | "operator" | "viewer";
export type ApiPermission = "read" | "deploy" | "operate" | "manage" | "admin";

export interface Administrator {
  id: string;
  email: string;
  name: string;
  role: Role;
  totp_enabled: boolean;
  is_active: boolean;
  last_login_at: string | null;
  created_at: string;
  updated_at: string;
}

export interface SessionInfo {
  id: string;
  admin_id: string;
  ip: string | null;
  user_agent: string | null;
  expires_at: string;
  last_seen_at: string;
  created_at: string;
}

export interface MeResponse {
  admin: Administrator;
  auth_method: string;
  permissions: ApiPermission[];
  csrf_token: string;
  session?: { id: string; expires_at: string; last_seen_at: string };
}

export interface ApiToken {
  id: string;
  admin_id: string;
  name: string;
  token_prefix: string;
  scopes: string[];
  expires_at: string | null;
  last_used_at: string | null;
  revoked_at: string | null;
  created_at: string;
}

export interface Project {
  id: string;
  name: string;
  slug: string;
  description: string;
  created_at: string;
  updated_at: string;
}

export interface ProjectWithStats extends Project {
  app_count: number;
  running_apps: number;
  database_count: number;
  worker_count: number;
  deployment_count: number;
}

export interface Environment {
  id: string;
  project_id: string;
  name: string;
  slug: string;
  created_at: string;
}

export type NodeStatus = "pending" | "online" | "offline" | "disabled" | "maintenance";

export interface Node {
  id: string;
  name: string;
  public_ip: string;
  private_ip: string | null;
  ssh_port: number;
  agent_port: number;
  location: string;
  description: string;
  tags: string[];
  labels: Record<string, string>;
  status: NodeStatus;
  maintenance_mode: boolean;
  schedulable: boolean;
  drain: boolean;
  agent_version: string | null;
  os_info: string | null;
  arch: string | null;
  hostname: string | null;
  docker_version: string | null;
  caddy_version: string | null;
  capabilities: Record<string, boolean>;
  cpu_cores: number | null;
  total_memory_mb: number | null;
  total_disk_mb: number | null;
  caddy_status: string | null;
  last_heartbeat_at: string | null;
  enrolled_at: string | null;
  disabled_at: string | null;
  created_at: string;
  updated_at: string;
  connected: boolean;
}

export interface NodeUsage {
  id: string;
  name: string;
  status: NodeStatus;
  location: string;
  public_ip: string;
  private_ip: string | null;
  maintenance_mode: boolean;
  drain: boolean;
  connected: boolean;
  cpu_percent: number | null;
  mem_used_mb: number | null;
  mem_total_mb: number | null;
  disk_used_mb: number | null;
  disk_total_mb: number | null;
  container_count: number | null;
  running_containers: number | null;
  metrics_at: string | null;
  last_heartbeat_at: string | null;
}

export interface NodeListItem extends Node {
  usage: NodeUsage | null;
  app_count: number;
  database_count: number;
}

export interface NodeMetric {
  id: number;
  node_id: string;
  ts: string;
  cpu_percent: number;
  mem_used_mb: number;
  mem_total_mb: number;
  disk_used_mb: number;
  disk_total_mb: number;
  net_rx_bytes: number;
  net_tx_bytes: number;
  load1: number;
  load5: number;
  load15: number;
  uptime_seconds: number;
  container_count: number;
  running_containers: number;
  docker_ok: boolean;
}

export interface NodeCredential {
  id: string;
  node_id: string;
  cert_serial: string;
  cert_expires_at: string;
  revoked_at: string | null;
  rotated_at: string | null;
  created_at: string;
}

export interface NodeCommand {
  id: string;
  node_id: string;
  kind: string;
  params: Record<string, unknown>;
  status: string;
  result: Record<string, unknown> | null;
  error: string | null;
  duration_ms: number | null;
  created_at: string;
  finished_at: string | null;
}

export type BuildMethod = "auto" | "dockerfile" | "compose" | "railpack" | "nixpacks" | "image" | "buildpack";
export type SourceType = "git" | "image" | "compose" | "upload" | "cli" | "template";

export interface Application {
  id: string;
  project_id: string;
  environment_id: string;
  name: string;
  slug: string;
  description: string;
  node_id: string | null;
  node_selector: Record<string, string> | null;
  location_preference: string;
  build_method: BuildMethod;
  source_type: SourceType;
  repo_url: string | null;
  repo_branch: string;
  github_repo: string | null;
  docker_image: string | null;
  docker_tag: string;
  dockerfile_path: string;
  base_directory: string;
  build_command: string | null;
  start_command: string | null;
  install_command: string | null;
  publish_directory: string | null;
  runtime: string | null;
  runtime_version: string | null;
  port: number;
  health_check_path: string;
  health_check_port: number | null;
  replicas: number;
  cpu_limit: number;
  memory_limit_mb: number;
  pids_limit: number;
  run_as_user: string;
  restart_policy: string;
  auto_deploy: boolean;
  compose_file: string;
  compose_content: string | null;
  build_args: Record<string, string> | null;
  extensions: string[];
  registry_id: string | null;
  status: string;
  status_message: string | null;
  current_image: string | null;
  current_deployment_id: string | null;
  deployed_commit: string | null;
  last_deployed_at: string | null;
  /** Random public host port published by the first replica for default IP:port access. */
  public_port: number | null;
  /** Default direct access URL (http://<node public ip>:<random port>) assigned on deploy. */
  default_url: string | null;
  created_at: string;
  updated_at: string;
}

export interface ApplicationListItem extends Application {
  project_name: string;
  environment_name: string;
  node_name: string | null;
  replica_count: number;
  domain_count: number;
}

export interface Replica {
  id: string;
  application_id: string;
  deployment_id: string | null;
  node_id: string | null;
  replica_index: number;
  container_name: string;
  container_id: string;
  host_port: number;
  status: string;
  created_at: string;
}

export type DeploymentStatus = "queued" | "building" | "deploying" | "running" | "failed" | "cancelled";

export interface Deployment {
  id: string;
  application_id: string;
  node_id: string | null;
  status: DeploymentStatus;
  trigger: string;
  commit_sha: string | null;
  commit_message: string | null;
  image_ref: string | null;
  runtime_detected: string | null;
  build_method_used: string | null;
  error: string | null;
  duration_ms: number | null;
  rollback_of: string | null;
  created_by: string | null;
  created_at: string;
  started_at: string | null;
  finished_at: string | null;
  application_name?: string;
  project_name?: string;
  node_name?: string | null;
}

export interface DeploymentDetail {
  deployment: Deployment;
  logs: string;
  application?: Application;
}

export interface EnvVar {
  id: string;
  key: string;
  value: string | null;
  masked?: string;
  is_secret: boolean;
  scope: "runtime" | "build" | "both";
  created_at: string;
  updated_at: string;
}

export interface DomainWithMeta {
  id: string;
  domain: string;
  application_id: string | null;
  node_id: string | null;
  upstream_url: string | null;
  upstream_port: number | null;
  ssl_mode: "auto" | "letsencrypt" | "custom" | "none";
  certificate_id: string | null;
  redirect_to: string | null;
  redirect_code: number;
  proxy_config: Record<string, unknown>;
  dns_status: string;
  dns_records: { type: string; name: string; value: string }[];
  dns_checked_at: string | null;
  status: string;
  last_error: string | null;
  /** Whether the certificate actually served on https://<domain> passed live verification. */
  cert_verified: boolean;
  cert_checked_at: string | null;
  cert_issuer: string | null;
  created_at: string;
  updated_at: string;
  application_name?: string | null;
  project_id?: string | null;
  node_name?: string | null;
  node_public_ip?: string | null;
  cert_provider?: string | null;
  cert_not_after?: string | null;
  cert_status?: string | null;
}

export interface SSLCertificate {
  id: string;
  domain: string;
  provider: "letsencrypt" | "custom";
  challenge: string;
  auto_renew: boolean;
  status: string;
  not_before: string | null;
  not_after: string | null;
  issued_at: string | null;
  last_error: string | null;
  has_private_key: boolean;
  /** Live TLS verification result against the domain. */
  verified: boolean;
  checked_at: string | null;
  issuer: string | null;
  created_at: string;
  updated_at: string;
  domain_count?: number;
}

export interface Worker {
  id: string;
  application_id: string;
  name: string;
  worker_type: string;
  command: string;
  replicas: number;
  concurrency: number;
  cpu_limit: number;
  memory_limit_mb: number;
  restart_policy: string;
  status: string;
  container_names: string[];
  created_at: string;
  updated_at: string;
  application_name?: string;
  project_name?: string;
  project_id?: string;
  node_id?: string | null;
  node_name?: string | null;
  current_image?: string | null;
}

export interface CronJob {
  id: string;
  application_id: string;
  worker_id: string | null;
  name: string;
  schedule: string;
  timezone: string;
  command: string;
  enabled: boolean;
  last_run_at: string | null;
  last_status: string | null;
  created_at: string;
  updated_at: string;
  application_name?: string;
  project_name?: string;
  project_id?: string;
  node_id?: string | null;
  node_name?: string | null;
  current_image?: string | null;
}

export interface CronJobRun {
  id: string;
  cron_job_id: string;
  status: "running" | "success" | "failed";
  trigger: string;
  started_at: string;
  finished_at: string | null;
  exit_code: number | null;
  output: string;
  error: string | null;
  duration_ms: number | null;
  job_name?: string;
  application_name?: string;
}

export type DatabaseType = "postgres" | "mysql" | "mariadb" | "mongo" | "redis";

export interface DatabaseInstance {
  id: string;
  project_id: string;
  environment_id: string;
  name: string;
  type: DatabaseType;
  version: string;
  node_id: string | null;
  cpu_limit: number;
  memory_limit_mb: number;
  storage_mb: number;
  db_name: string;
  username: string;
  external_access: boolean;
  external_port: number | null;
  container_name: string;
  internal_host: string;
  internal_port: number;
  status: string;
  status_message: string | null;
  created_at: string;
  updated_at: string;
  project_name?: string;
  environment_name?: string;
  node_name?: string | null;
  node_public_ip?: string | null;
  node_private_ip?: string | null;
}

export interface StorageVolume {
  id: string;
  node_id: string | null;
  name: string;
  relative_path: string;
  application_id: string | null;
  database_id: string | null;
  mount_path: string;
  size_bytes: number | null;
  used_bytes: number | null;
  created_at: string;
  updated_at: string;
  node_name?: string | null;
  application_name?: string | null;
  database_name?: string | null;
}

export interface SSHKey {
  id: string;
  name: string;
  public_key: string;
  fingerprint: string;
  has_private_key: boolean;
  created_at: string;
  updated_at: string;
}

export interface FirewallRule {
  id: string;
  node_id: string;
  name: string;
  action: "allow" | "deny" | "limit";
  protocol: "tcp" | "udp";
  port_start: number;
  port_end: number;
  source: string;
  enabled: boolean;
  created_at: string;
}

export interface Registry {
  id: string;
  name: string;
  url: string;
  username: string;
  has_password: boolean;
  created_at: string;
  updated_at: string;
}

export interface GitHubIntegration {
  configured: boolean;
  config?: { app_id: number; slug: string; client_id: string; installation_id: number; account: string };
  secrets_configured?: { client_secret: boolean; private_key: boolean; webhook_secret: boolean };
  installed?: boolean;
  install_url?: string;
  webhook_url?: string;
  callback_url?: string;
}

export interface GitHubRepo {
  full_name: string;
  private: boolean;
  default_branch: string;
  description: string;
  html_url: string;
  language: string;
  updated_at: string;
}

export interface Backup {
  id: string;
  name: string;
  type: "platform" | "database" | "volume";
  target_id: string | null;
  node_id: string | null;
  storage: string;
  file_name: string;
  size_bytes: number | null;
  checksum_sha256: string | null;
  status: string;
  verified: boolean;
  verified_at: string | null;
  error: string | null;
  schedule_id: string | null;
  started_at: string | null;
  finished_at: string | null;
  created_at: string;
  target_name?: string | null;
  node_name?: string | null;
}

export interface BackupSchedule {
  id: string;
  name: string;
  type: "platform" | "database" | "volume";
  target_id: string | null;
  node_id: string | null;
  cron: string;
  timezone: string;
  storage: string;
  retention_days: number;
  enabled: boolean;
  last_run_at: string | null;
  created_at: string;
  target_name?: string | null;
  node_name?: string | null;
  has_s3_config: boolean;
}

export interface Alert {
  id: string;
  type: string;
  severity: "warning" | "critical";
  node_id: string | null;
  application_id: string | null;
  title: string;
  message: string;
  status: "active" | "acknowledged" | "resolved";
  first_seen_at: string;
  last_seen_at: string;
  resolved_at: string | null;
  node_name?: string | null;
  app_name?: string | null;
}

export interface Notification {
  id: string;
  type: "info" | "success" | "warning" | "error";
  category: string;
  title: string;
  message: string;
  link: string | null;
  read_at: string | null;
  created_at: string;
}

export interface NotificationChannel {
  id: string;
  name: string;
  kind: "webhook" | "slack" | "discord" | "email";
  events: string[];
  enabled: boolean;
  last_status: string | null;
  last_used_at: string | null;
  created_at: string;
  target?: string;
}

export interface Webhook {
  id: string;
  name: string;
  url: string;
  events: string[];
  enabled: boolean;
  has_secret?: boolean;
  last_triggered_at: string | null;
  last_status: string | null;
  created_at: string;
}

export interface WebhookDelivery {
  id: string;
  webhook_id: string;
  webhook_name?: string;
  event: string;
  url: string;
  status_code: number | null;
  success: boolean;
  error: string | null;
  duration_ms: number | null;
  created_at: string;
}

export interface LogEntry {
  id: number;
  ts: string;
  source: string;
  level: string;
  node_id: string | null;
  application_id: string | null;
  message: string;
  node_name?: string | null;
  app_name?: string | null;
}

export interface AuditLog {
  id: number;
  ts: string;
  admin_id: string | null;
  actor_type: string;
  actor_label: string;
  action: string;
  resource_type: string;
  resource_id: string;
  metadata: Record<string, unknown>;
  ip: string;
  user_agent: string;
}

export interface ContainerRow {
  id: string;
  node_id?: string;
  node_name?: string;
  docker_id: string;
  container_name: string;
  image: string;
  state: string;
  status: string;
  kind: string;
  application_id: string | null;
  database_id: string | null;
  worker_id: string | null;
  ports: { host_ip?: string; host_port?: number; container_port: number; protocol: string }[];
}

export interface ContainerStat {
  container: string;
  cpu_percent: number;
  mem_used_mb: number;
  mem_limit_mb: number;
  mem_percent: number;
  net_rx_bytes: number;
  net_tx_bytes: number;
  restarts: number;
  state: string;
  health?: string;
  uptime_seconds?: number;
}

export interface PlatformSettings {
  platform_name: string;
  workspace_name: string;
  alert_thresholds: {
    cpu_percent: number;
    memory_percent: number;
    disk_percent: number;
    ssl_expiry_days: number;
    offline_after_seconds: number;
    deployment_timeout_minutes: number;
  };
  metrics_retention_days: number;
  log_retention_days: number;
  audit_retention_days: number;
  backup_retention_days: number;
  allow_private_webhooks: boolean;
  acme_email: string;
  update_channel: string;
  installer_domain: string;
}

export interface ClusterMetricPoint {
  ts: string;
  cpu_percent: number;
  mem_used_mb: number;
  mem_total_mb: number;
  disk_used_mb: number;
  disk_total_mb: number;
}

export interface DashboardSummary {
  stats: {
    applications_total: number;
    applications_running: number;
    deployments_today: number;
    deployments_failed_today: number;
    nodes_total: number;
    nodes_online: number;
    databases_total: number;
    databases_running: number;
    workers_total: number;
    cron_jobs_enabled: number;
    domains_total: number;
    active_alerts: number;
    unread_notifications: number;
    cpu_cores_total: number;
    memory_total_mb: number;
  };
  usage: { cpu_percent: number; mem_used_mb: number; mem_total_mb: number; disk_used_mb: number; disk_total_mb: number };
  resources: { range: string; series: ClusterMetricPoint[] };
  nodes: NodeUsage[];
  recent_deployments: Deployment[];
  recent_activity: AuditLog[];
  alerts: Alert[];
  generated_at: string;
}

export interface SystemInfo {
  version: string;
  commit: string;
  build_date: string;
  channel: string;
  environment: string;
  public_url: string;
  secure_transport: boolean;
  uptime_seconds: number;
  started_at: string;
  database_ok: boolean;
  redis_ok: boolean;
  agent_gateway: { connected_agents: number; public_url: string };
  node_status_counts: Record<string, number>;
  host: { hostname: string; os: string; arch: string };
  paths: { data_dir: string; config_dir: string; backup_dir: string };
  update_manifest_configured: boolean;
}

export interface RuntimeInfo {
  key: string;
  label: string;
  default_version: string;
  versions: string[];
  detection_files: string[];
}

export interface ExtensionInfo {
  key: string;
  name: string;
  category: string;
  description: string;
  per_app: boolean;
  node_install: boolean;
  note?: string;
  tools?: string[];
  paths?: string[];
  env?: Record<string, string>;
}

export interface TemplateInfo {
  key: string;
  name: string;
  description: string;
  category: string;
  icon: string;
  source_type: SourceType;
  build_method: BuildMethod;
  repo_url?: string;
  repo_branch?: string;
  base_directory?: string;
  docker_image?: string;
  docker_tag?: string;
  port: number;
  runtime?: string;
  runtime_version?: string;
  start_command?: string;
  health_check_path: string;
  default_env?: Record<string, string>;
  secret_env?: string[];
  homepage?: string;
  volume_mount?: string;
  tags: string[];
}

export interface DatabaseTypeInfo {
  type: DatabaseType;
  label: string;
  description: string;
  default_version: string;
  versions: string[];
  default_port: number;
  has_username: boolean;
  min_memory_mb: number;
}

export interface NodeExtension {
  id: string;
  node_id: string;
  extension_key: string;
  status: string;
  version: string | null;
  last_error: string | null;
  installed_at: string | null;
  updated_at: string;
  node_name?: string;
}

export interface FileEntry {
  name: string;
  path: string;
  is_dir: boolean;
  size: number;
  mode: string;
  mod_time: string;
  is_symlink?: boolean;
}

export interface NotificationInput {
  name: string;
  kind: "webhook" | "slack" | "discord" | "email";
  config: Record<string, unknown>;
  events: string[];
  enabled: boolean;
}

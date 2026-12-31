"use client";

import * as React from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { AlertTriangle, Container, Cpu, FileCode2, FolderOpen, HardDrive, Network, Pencil, Plus, RefreshCw, Rocket, Scale, Server, Settings2, TerminalSquare, Trash2, Users } from "lucide-react";
import { toast } from "sonner";
import {
  Alert,
  AlertDescription,
  AlertTitle,
  Badge,
  Button,
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
  Checkbox,
  Field,
  Input,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  cn,
  formatBytes,
  formatMB,
  formatUptime,
  timeAgo,
} from "@lowkey/ui";
import type { ContainerStat, ExtensionInfo, RuntimeInfo, StorageVolume } from "@lowkey/types";
import { ExtensionPaths } from "@/components/extension-paths";
import { LogViewer, type SnapshotLog } from "@/components/logs";
import { TerminalSession } from "@/components/terminal";
import { ConfirmDialog, EmptyState, InfoRow, RelativeTime, StatusBadge } from "@/components/shared";
import { RuntimeIcon } from "@/components/runtime-icon";
import { apiDelete, apiGet, apiPost, errorMessage } from "@/lib/api";
import type { TabProps } from "@/lib/app-detail";

// ------------------------------------------------------------------ Build & Runtime
export function BuildTab({ detail, can, onEditConfig }: TabProps) {
  const { application: app } = detail;
  const { data: catalog } = useQuery({
    queryKey: ["templates"],
    queryFn: () => apiGet<{ runtimes: RuntimeInfo[]; extensions: ExtensionInfo[] }>("/templates"),
    staleTime: 10 * 60_000,
  });
  const extensionCatalog = React.useMemo(() => {
    const map: Record<string, ExtensionInfo> = {};
    for (const e of catalog?.extensions ?? []) map[e.key] = e;
    return map;
  }, [catalog?.extensions]);
  const buildArgs = Object.entries(app.build_args ?? {});
  const isImage = app.source_type === "image";

  return (
    <div className="grid gap-5 lg:grid-cols-3">
      <div className="space-y-5 lg:col-span-2">
        <Card>
          <CardHeader className="flex-row items-start justify-between gap-3">
            <div>
              <CardTitle className="flex items-center gap-2">
                <FileCode2 className="size-4 text-primary" /> Source & build configuration
              </CardTitle>
              <CardDescription>How the control plane builds and launches this application</CardDescription>
            </div>
            <Button variant="outline" size="sm" onClick={onEditConfig} disabled={!can("manage")}>
              <Pencil /> Edit build & runtime
            </Button>
          </CardHeader>
          <CardContent className="pt-0">
            <div className="grid gap-x-8 md:grid-cols-2">
              <div className="divide-y divide-border/60">
                <InfoRow label="Source type">
                  <span className="capitalize">{app.source_type === "git" ? "Git repository" : app.source_type === "image" ? "Prebuilt image" : app.source_type === "compose" ? "Docker Compose" : "Uploaded archive"}</span>
                </InfoRow>
                {isImage ? (
                  <>
                    <InfoRow label="Image">
                      <span className="break-all font-mono text-[11.5px]">{app.docker_image}</span>
                    </InfoRow>
                    <InfoRow label="Tag">
                      <span className="font-mono text-[11.5px]">{app.docker_tag}</span>
                    </InfoRow>
                  </>
                ) : (
                  <>
                    {app.repo_url ? (
                      <InfoRow label="Repository">
                        <span className="break-all font-mono text-[11.5px]">{app.repo_url.replace(/^https:\/\//, "")}</span>
                      </InfoRow>
                    ) : null}
                    {app.repo_url ? (
                      <InfoRow label="Branch">
                        <span className="font-mono text-[11.5px]">{app.repo_branch}</span>
                      </InfoRow>
                    ) : null}
                    <InfoRow label="Build method">{app.build_method.replace("_", " ")}</InfoRow>
                    <InfoRow label="Runtime">
                      <span className="inline-flex items-center gap-1.5">
                        <RuntimeIcon runtime={app.runtime} size={13} />
                        {app.runtime ? `${app.runtime}${app.runtime_version ? " " + app.runtime_version : ""}` : "Auto-detect"}
                      </span>
                    </InfoRow>
                  </>
                )}
                <InfoRow label="Auto-deploy on push">{app.auto_deploy ? <Badge variant="success">Enabled</Badge> : <span className="text-muted-foreground">Disabled</span>}</InfoRow>
                {app.source_type === "compose" || app.build_method === "compose" ? (
                  <>
                    <InfoRow label="Compose file">
                      <span className="font-mono text-[11.5px]">{app.compose_file}</span>
                    </InfoRow>
                    <InfoRow label="Inline compose override">{app.compose_content ? "Provided" : "None"}</InfoRow>
                  </>
                ) : null}
              </div>
              <div className="divide-y divide-border/60">
                {!isImage ? (
                  <>
                    <InfoRow label="Dockerfile">
                      <span className="font-mono text-[11.5px]">{app.dockerfile_path}</span>
                    </InfoRow>
                    <InfoRow label="Base directory">
                      <span className="font-mono text-[11.5px]">{app.base_directory || "(repository root)"}</span>
                    </InfoRow>
                    <InfoRow label="Install command">
                      <span className="break-all font-mono text-[11.5px]">{app.install_command || "auto"}</span>
                    </InfoRow>
                    <InfoRow label="Build command">
                      <span className="break-all font-mono text-[11.5px]">{app.build_command || "auto"}</span>
                    </InfoRow>
                    <InfoRow label="Start command">
                      <span className="break-all font-mono text-[11.5px]">{app.start_command || "auto"}</span>
                    </InfoRow>
                    <InfoRow label="Publish directory">
                      <span className="font-mono text-[11.5px]">{app.publish_directory || "auto"}</span>
                    </InfoRow>
                  </>
                ) : (
                  <>
                    <InfoRow label="Container port">
                      <span className="font-mono text-[11.5px]">{app.port}</span>
                    </InfoRow>
                    <InfoRow label="Run as user">
                      <span className="font-mono text-[11.5px]">{app.run_as_user || "image default"}</span>
                    </InfoRow>
                  </>
                )}
                <InfoRow label="Health check">
                  <span className="font-mono text-[11.5px]">GET {app.health_check_path}</span>
                </InfoRow>
                <InfoRow label="CPU / memory">
                  {app.cpu_limit} CPU · {formatMB(app.memory_limit_mb)}
                </InfoRow>
                <InfoRow label="Replicas">{app.replicas}</InfoRow>
              </div>
            </div>
            {buildArgs.length > 0 ? (
              <div className="mt-4 border-t border-border/60 pt-4">
                <div className="mb-2 text-[11px] font-semibold uppercase tracking-wider text-muted-foreground">Build arguments</div>
                <div className="flex flex-wrap gap-1.5">
                  {buildArgs.map(([k, v]) => (
                    <span key={k} className="rounded-md border border-border bg-background/50 px-2 py-1 font-mono text-[11.5px]">
                      {k}=<span className="text-muted-foreground">{String(v)}</span>
                    </span>
                  ))}
                </div>
              </div>
            ) : null}
            {(app.extensions ?? []).length > 0 ? (
              <div className="mt-4 border-t border-border/60 pt-4">
                <div className="mb-2 text-[11px] font-semibold uppercase tracking-wider text-muted-foreground">Runtime extensions</div>
                <div className="space-y-2">
                  {app.extensions.map((e) => {
                    const info = extensionCatalog[e];
                    return (
                      <div key={e} className="rounded-lg border border-border/60 bg-background/40 px-2.5 py-2">
                        <div className="flex flex-wrap items-center gap-1.5">
                          <Badge key={e} variant="default">
                            {e}
                          </Badge>
                          {info ? <span className="text-[12px] font-medium">{info.name}</span> : null}
                        </div>
                        {info ? <ExtensionPaths ext={info} className="mt-1.5" /> : null}
                      </div>
                    );
                  })}
                </div>
                <p className="mt-2 text-[11.5px] text-muted-foreground">Extensions are injected into the runtime stage of generated L0wkey buildpack images. Custom Dockerfiles and prebuilt images control their own packages.</p>
              </div>
            ) : null}
          </CardContent>
        </Card>
      </div>

      <div className="space-y-5">
        <Card>
          <CardHeader>
            <CardTitle className="text-[14px]">Runtime detection</CardTitle>
            <CardDescription>Files inspected by auto-detection, in order</CardDescription>
          </CardHeader>
          <CardContent className="space-y-2.5">
            <p className="text-[12px] leading-relaxed text-muted-foreground">
              <span className="font-medium text-foreground">Precedence:</span> Dockerfile → Compose file → runtime files below. Ambiguous or custom projects can override the build method and runtime in settings.
            </p>
            <div className="space-y-1.5">
              {(catalog?.runtimes ?? []).map((r) => (
                <div key={r.key} className="flex items-start justify-between gap-3 rounded-md border border-border/60 px-2.5 py-1.5">
                  <span className="flex items-center gap-2 text-[12.5px] font-medium">
                    <RuntimeIcon runtime={r.key} size={13} />
                    {r.label}
                  </span>
                  <span className="text-right font-mono text-[10.5px] leading-relaxed text-muted-foreground">{r.detection_files.join(" · ")}</span>
                </div>
              ))}
            </div>
          </CardContent>
        </Card>
        <Card>
          <CardHeader>
            <CardTitle className="text-[14px]">Deployment pipeline</CardTitle>
          </CardHeader>
          <CardContent className="space-y-2.5 text-[12.5px] text-muted-foreground">
            <p>1. Source is cloned or downloaded into an isolated build workspace on the node.</p>
            <p>2. Images are built with BuildKit / generated buildpack Dockerfiles / Compose.</p>
            <p>3. New containers start on fresh loopback ports and must pass health checks.</p>
            <p>4. Traffic switches to the new replicas, then old containers are removed.</p>
            <p>5. Previous images stay on the node so you can roll back instantly.</p>
          </CardContent>
        </Card>
      </div>
    </div>
  );
}

// ------------------------------------------------------------------ Logs
export function LogsTab({ detail }: TabProps) {
  const { application: app, replicas, node } = detail;
  const { data } = useQuery({
    queryKey: ["applications", app.id, "logs"],
    queryFn: () => apiGet<{ containers: SnapshotLog[] }>(`/applications/${app.id}/logs?tail=300`),
    refetchInterval: 30_000,
    retry: false,
    enabled: replicas.length > 0,
  });
  if (replicas.length === 0) {
    return <EmptyState icon={TerminalSquare} title="No containers to stream from" description="Deploy the application first, then logs from all replicas will stream here in real time." />;
  }
  return (
    <div className="space-y-3">
      <div className="flex flex-col gap-1 sm:flex-row sm:items-center sm:justify-between">
        <div>
          <h2 className="text-[15px] font-semibold tracking-tight">Live logs</h2>
          <p className="mt-0.5 text-[13px] text-muted-foreground">Streaming stdout/stderr from {replicas.length} container{replicas.length === 1 ? "" : "s"} on {node?.name ?? "the node"}. Last 300 lines are preloaded.</p>
        </div>
        <Badge variant="outline" className="w-fit">
          {replicas.map((r) => r.container_name).join(", ")}
        </Badge>
      </div>
      <LogViewer wsPath={`/ws/logs?application_id=${app.id}&tail=300`} snapshots={data?.containers ?? []} height="h-[480px]" />
    </div>
  );
}

// ------------------------------------------------------------------ Metrics
export function MetricsTab({ detail }: TabProps) {
  const { application: app, replicas, node } = detail;
  const { data, isLoading, refetch, isFetching } = useQuery({
    queryKey: ["applications", app.id, "metrics"],
    queryFn: () => apiGet<{ stats: ContainerStat[]; offline: boolean }>(`/applications/${app.id}/metrics`),
    refetchInterval: 8_000,
    enabled: replicas.length > 0,
  });
  if (replicas.length === 0) {
    return <EmptyState icon={Cpu} title="No running containers" description="Deploy the application to see CPU, memory and network usage for each replica." />;
  }
  const stats = data?.stats ?? [];
  return (
    <div className="space-y-4">
      <div className="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
        <div>
          <h2 className="text-[15px] font-semibold tracking-tight">Container metrics</h2>
          <p className="mt-0.5 text-[13px] text-muted-foreground">Live resource usage sampled from Docker every few seconds on {node?.name ?? "the node"}.</p>
        </div>
        <Button variant="outline" size="sm" onClick={() => void refetch()} loading={isFetching}>
          <RefreshCw /> Refresh
        </Button>
      </div>
      {data?.offline ? (
        <Alert variant="warning">
          <div>
            <AlertTitle>Node agent offline</AlertTitle>
            <AlertDescription>Metrics cannot be collected while {node?.name ?? "the node"} is unreachable.</AlertDescription>
          </div>
        </Alert>
      ) : null}
      <div className="grid gap-4 md:grid-cols-2">
        {replicas.map((r) => {
          const s = stats.find((x) => x.container === r.container_name);
          return (
            <Card key={r.id}>
              <CardHeader className="flex-row items-center justify-between gap-2 pb-3">
                <div className="min-w-0">
                  <CardTitle className="truncate font-mono text-[13px]">{r.container_name}</CardTitle>
                  <CardDescription>127.0.0.1:{r.host_port}</CardDescription>
                </div>
                <StatusBadge status={s?.state ?? r.status} />
              </CardHeader>
              <CardContent className="space-y-4">
                {isLoading || !s ? (
                  <div className="text-[13px] text-muted-foreground">Collecting sample…</div>
                ) : s.state === "missing" ? (
                  <div className="text-[13px] text-destructive">Container not found on the node.</div>
                ) : (
                  <>
                    <div className="grid grid-cols-2 gap-4">
                      <div>
                        <div className="flex items-baseline justify-between text-[12px]">
                          <span className="text-muted-foreground">CPU</span>
                          <span className="font-mono font-medium tabular-nums">{s.cpu_percent.toFixed(1)}%</span>
                        </div>
                        <div className="mt-1.5 h-1.5 overflow-hidden rounded-full bg-muted">
                          <div className={cn("h-full rounded-full", s.cpu_percent > 85 ? "bg-destructive" : s.cpu_percent > 65 ? "bg-warning" : "bg-primary")} style={{ width: `${Math.min(100, s.cpu_percent)}%` }} />
                        </div>
                      </div>
                      <div>
                        <div className="flex items-baseline justify-between text-[12px]">
                          <span className="text-muted-foreground">Memory</span>
                          <span className="font-mono font-medium tabular-nums">
                            {formatMB(s.mem_used_mb)} / {formatMB(s.mem_limit_mb)}
                          </span>
                        </div>
                        <div className="mt-1.5 h-1.5 overflow-hidden rounded-full bg-muted">
                          <div className={cn("h-full rounded-full", s.mem_percent > 85 ? "bg-destructive" : s.mem_percent > 65 ? "bg-warning" : "bg-chart-2")} style={{ width: `${Math.min(100, s.mem_percent)}%` }} />
                        </div>
                      </div>
                    </div>
                    <div className="grid grid-cols-2 gap-3 border-t border-border/60 pt-3 text-[12px] sm:grid-cols-4">
                      <div>
                        <div className="text-muted-foreground">Network RX</div>
                        <div className="mt-0.5 font-mono">{formatBytes(s.net_rx_bytes)}</div>
                      </div>
                      <div>
                        <div className="text-muted-foreground">Network TX</div>
                        <div className="mt-0.5 font-mono">{formatBytes(s.net_tx_bytes)}</div>
                      </div>
                      <div>
                        <div className="text-muted-foreground">Restarts</div>
                        <div className="mt-0.5 font-mono">{s.restarts}</div>
                      </div>
                      <div>
                        <div className="text-muted-foreground">Uptime</div>
                        <div className="mt-0.5 font-mono">{formatUptime(s.uptime_seconds)}</div>
                      </div>
                    </div>
                    {s.health ? (
                      <div className="text-[12px] text-muted-foreground">
                        Docker health: <span className="font-medium text-foreground">{s.health}</span>
                      </div>
                    ) : null}
                  </>
                )}
              </CardContent>
            </Card>
          );
        })}
      </div>
    </div>
  );
}

// ------------------------------------------------------------------ Storage
export function StorageTab({ detail, can, refresh }: TabProps) {
  const { application: app } = detail;
  const qc = useQueryClient();
  const [addOpen, setAddOpen] = React.useState(false);
  const [name, setName] = React.useState("");
  const [mountPath, setMountPath] = React.useState("");
  const [formError, setFormError] = React.useState<unknown>(null);
  const [deleting, setDeleting] = React.useState<StorageVolume | null>(null);
  const [deleteData, setDeleteData] = React.useState(false);

  const addMut = useMutation({
    mutationFn: () => apiPost(`/applications/${app.id}/volumes`, { name: name.trim(), mount_path: mountPath.trim() }),
    onSuccess: () => {
      toast.success("Volume created", { description: "Redeploy the application to mount it into the containers." });
      setAddOpen(false);
      setName("");
      setMountPath("");
      void qc.invalidateQueries({ queryKey: ["applications", app.id] });
      void qc.invalidateQueries({ queryKey: ["storage"] });
      refresh();
    },
    onError: (e) => setFormError(e),
  });
  const deleteMut = useMutation({
    mutationFn: (v: StorageVolume) => apiDelete(`/applications/${app.id}/volumes/${v.id}${deleteData ? "?delete_data=true" : ""}`),
    onSuccess: () => {
      toast.success("Volume removed");
      setDeleting(null);
      setDeleteData(false);
      void qc.invalidateQueries({ queryKey: ["applications", app.id] });
      refresh();
    },
    onError: (e) => toast.error(errorMessage(e)),
  });

  const volumes = detail.volumes ?? [];

  return (
    <div className="space-y-4">
      <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
        <div>
          <h2 className="text-[15px] font-semibold tracking-tight">Persistent storage</h2>
          <p className="mt-0.5 text-[13px] text-muted-foreground">Volumes live on the application&apos;s node under /opt/lowkey/data/volumes and survive redeployments. Volume data is kept when an application is deleted unless you opt in.</p>
        </div>
        <Button
          onClick={() => {
            setFormError(null);
            setAddOpen(true);
          }}
          disabled={!can("manage") || !app.node_id}
          title={!app.node_id ? "Deploy the application or select a node first" : undefined}
        >
          <Plus /> Add volume
        </Button>
      </div>

      <Card>
        {volumes.length === 0 ? (
          <EmptyState icon={HardDrive} title="No persistent volumes" description="Add a volume to keep uploads, caches or user data across deployments." className="m-4 border-0" />
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full text-left text-[13px]">
              <thead>
                <tr className="border-b border-border/70 text-[11px] uppercase tracking-wider text-muted-foreground">
                  <th className="px-4 py-2.5 font-medium">Volume</th>
                  <th className="px-3 py-2.5 font-medium">Mount path</th>
                  <th className="hidden px-3 py-2.5 font-medium md:table-cell">Node</th>
                  <th className="hidden px-3 py-2.5 font-medium lg:table-cell">Host directory</th>
                  <th className="px-4 py-2.5 text-right font-medium">Actions</th>
                </tr>
              </thead>
              <tbody>
                {volumes.map((v) => (
                  <tr key={v.id} className="border-b border-border/50 last:border-0 hover:bg-muted/30">
                    <td className="px-4 py-3">
                      <div className="font-medium">{v.name}</div>
                      <div className="mt-0.5 font-mono text-[11px] text-muted-foreground">{v.id.slice(0, 8)}</div>
                    </td>
                    <td className="px-3 py-3 font-mono text-[12px]">{v.mount_path || "—"}</td>
                    <td className="hidden px-3 py-3 md:table-cell">{v.node_name ?? "—"}</td>
                    <td className="hidden px-3 py-3 lg:table-cell">
                      <span className="font-mono text-[11.5px] text-muted-foreground">/opt/lowkey/data/{v.relative_path}</span>
                    </td>
                    <td className="px-4 py-3">
                      <div className="flex justify-end gap-1.5">
                        <Button variant="outline" size="sm" asChild>
                          <Link href={`/files?volume=${v.id}`}>
                            <FolderOpen /> Browse
                          </Link>
                        </Button>
                        <Button
                          variant="ghost"
                          size="icon-sm"
                          className="hover:text-destructive"
                          onClick={() => {
                            setDeleteData(false);
                            setDeleting(v);
                          }}
                          disabled={!can("manage")}
                          aria-label="Remove volume"
                        >
                          <Trash2 />
                        </Button>
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Card>

      <Alert>
        <div>
          <AlertTitle>Mounting volumes</AlertTitle>
          <AlertDescription>New or changed volume mounts take effect on the next deployment. Data is stored on the node, so keep the application pinned to that node if you need the volume.</AlertDescription>
        </div>
      </Alert>

      <ConfirmDialog
        open={addOpen}
        onOpenChange={setAddOpen}
        title="Add persistent volume"
        description="Choose a name and the absolute path inside the container where the volume is mounted."
        confirmLabel="Create volume"
        loading={addMut.isPending}
        confirmDisabled={!name.trim() || !mountPath.trim()}
        onConfirm={() => addMut.mutate()}
      >
        <div className="space-y-3">
          {formError ? <div className="text-[12.5px] text-destructive">{errorMessage(formError)}</div> : null}
          <Field label="Name" htmlFor="vol-name" required>
            <Input id="vol-name" placeholder="uploads" value={name} onChange={(e) => setName(e.target.value)} />
          </Field>
          <Field label="Container mount path" htmlFor="vol-path" required hint="Absolute path, e.g. /app/uploads or /var/www/html/storage">
            <Input id="vol-path" placeholder="/app/uploads" value={mountPath} onChange={(e) => setMountPath(e.target.value)} className="font-mono text-[12.5px]" />
          </Field>
        </div>
      </ConfirmDialog>

      <ConfirmDialog
        open={!!deleting}
        onOpenChange={(o) => {
          if (!o) {
            setDeleting(null);
            setDeleteData(false);
          }
        }}
        title={`Remove volume ${deleting?.name ?? ""}?`}
        description="The volume is detached from the application on the next deployment. Existing files stay on the node unless you explicitly delete them."
        confirmLabel={deleteData ? "Remove volume & delete data" : "Remove volume"}
        destructive
        loading={deleteMut.isPending}
        onConfirm={() => deleting && deleteMut.mutate(deleting)}
      >
        <label className="flex items-start gap-2.5 rounded-lg border border-destructive/30 bg-destructive/5 px-3 py-2.5 text-[13px]">
          <Checkbox checked={deleteData} onCheckedChange={(c) => setDeleteData(c === true)} className="mt-0.5" />
          <span>
            <span className="font-medium">Permanently delete all files in this volume</span>
            <span className="mt-0.5 block text-[12px] text-muted-foreground">This cannot be undone. Requires the node to be online.</span>
          </span>
        </label>
      </ConfirmDialog>
    </div>
  );
}

// ------------------------------------------------------------------ Workers
export function WorkersTab({ detail, can }: TabProps) {
  const { application: app } = detail;
  const workers = detail.workers ?? [];
  return (
    <div className="space-y-4">
      <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
        <div>
          <h2 className="text-[15px] font-semibold tracking-tight">Background workers</h2>
          <p className="mt-0.5 text-[13px] text-muted-foreground">Workers run long-lived processes from this application&apos;s current image (queue consumers, schedulers, bots) with their own command, replicas and limits.</p>
        </div>
        <Button asChild disabled={!can("manage")}>
          <Link href={`/workers?new=1&app=${app.id}`}>
            <Plus /> Add worker
          </Link>
        </Button>
      </div>
      <Card>
        {workers.length === 0 ? (
          <EmptyState
            icon={Users}
            title="No workers configured"
            description="Create a worker with a custom command such as `php artisan queue:work` or `node worker.js`. It uses the same image as this application."
            action={
              <Button asChild>
                <Link href={`/workers?new=1&app=${app.id}`}>
                  <Plus /> Add worker
                </Link>
              </Button>
            }
            className="m-4 border-0"
          />
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full text-left text-[13px]">
              <thead>
                <tr className="border-b border-border/70 text-[11px] uppercase tracking-wider text-muted-foreground">
                  <th className="px-4 py-2.5 font-medium">Worker</th>
                  <th className="px-3 py-2.5 font-medium">Type</th>
                  <th className="hidden px-3 py-2.5 font-medium md:table-cell">Command</th>
                  <th className="px-3 py-2.5 text-center font-medium">Replicas</th>
                  <th className="px-3 py-2.5 font-medium">Status</th>
                  <th className="px-4 py-2.5 text-right font-medium">Manage</th>
                </tr>
              </thead>
              <tbody>
                {workers.map((w) => (
                  <tr key={w.id} className="border-b border-border/50 last:border-0 hover:bg-muted/30">
                    <td className="px-4 py-2.5 font-medium">{w.name}</td>
                    <td className="px-3 py-2.5">
                      <Badge variant="outline">{w.worker_type}</Badge>
                    </td>
                    <td className="hidden max-w-[260px] px-3 py-2.5 md:table-cell">
                      <span className="block truncate font-mono text-[11.5px] text-muted-foreground">{w.command}</span>
                    </td>
                    <td className="px-3 py-2.5 text-center font-mono text-[12px]">{w.replicas}</td>
                    <td className="px-3 py-2.5">
                      <StatusBadge status={w.status} />
                    </td>
                    <td className="px-4 py-2.5 text-right">
                      <Button variant="ghost" size="sm" asChild>
                        <Link href={`/workers?app=${app.id}`}>Open in Workers</Link>
                      </Button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Card>
      <p className="text-[12.5px] text-muted-foreground">
        Cron jobs for this application are managed on the <Link href={`/cron?app=${app.id}`} className="text-primary hover:underline">Cron Jobs</Link> page.
      </p>
    </div>
  );
}

// ------------------------------------------------------------------ Terminal
export function TerminalTab({ detail, can }: TabProps) {
  const { replicas, node } = detail;
  const [container, setContainer] = React.useState<string>("");
  React.useEffect(() => {
    if (replicas.length > 0 && !replicas.some((r) => r.container_name === container)) setContainer(replicas[0].container_name);
  }, [replicas, container]);

  if (!can("operate")) return <EmptyState icon={TerminalSquare} title="Insufficient permissions" description="Your role or API token cannot open interactive terminals." />;
  if (!node || replicas.length === 0) return <EmptyState icon={TerminalSquare} title="No running containers" description="Deploy the application to open an interactive shell inside its containers." />;
  return (
    <div className="space-y-4">
      <div className="flex flex-col gap-3 sm:flex-row sm:items-end sm:justify-between">
        <div>
          <h2 className="text-[15px] font-semibold tracking-tight">Container terminal</h2>
          <p className="mt-0.5 text-[13px] text-muted-foreground">Open a shell inside a running replica. The default user of the container image applies; sessions are audited.</p>
        </div>
        <div className="w-full sm:w-72">
          <Select value={container || undefined} onValueChange={setContainer}>
            <SelectTrigger>
              <SelectValue placeholder="Select container" />
            </SelectTrigger>
            <SelectContent>
              {replicas.map((r) => (
                <SelectItem key={r.container_name} value={r.container_name}>
                  {r.container_name}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
      </div>
      {container ? <TerminalSession nodeId={node.id} container={container} height={460} /> : null}
    </div>
  );
}

// ------------------------------------------------------------------ Settings
export function SettingsTab({ detail, can, onEditConfig }: TabProps) {
  const { application: app } = detail;
  const router = useRouter();
  const qc = useQueryClient();
  const [replicas, setReplicas] = React.useState(String(app.replicas));
  const [deleteOpen, setDeleteOpen] = React.useState(false);
  const [deleteVolumes, setDeleteVolumes] = React.useState(false);

  React.useEffect(() => setReplicas(String(app.replicas)), [app.replicas]);

  const scaleMut = useMutation({
    mutationFn: () => apiPost(`/applications/${app.id}/scale`, { replicas: Number(replicas) }),
    onSuccess: () => {
      toast.success("Scaling deployment queued", { description: `Target replicas: ${replicas}. A new deployment will roll out the change.` });
      void qc.invalidateQueries({ queryKey: ["applications", app.id] });
      void qc.invalidateQueries({ queryKey: ["deployments"] });
    },
    onError: (e) => toast.error(errorMessage(e)),
  });
  const deleteMut = useMutation({
    mutationFn: () => apiDelete(`/applications/${app.id}${deleteVolumes ? "?delete_volumes=true" : ""}`),
    onSuccess: () => {
      toast.success("Application deleted");
      void qc.invalidateQueries({ queryKey: ["applications"] });
      router.push("/applications");
    },
    onError: (e) => toast.error(errorMessage(e)),
  });

  return (
    <div className="space-y-5">
      <div className="grid gap-5 lg:grid-cols-2">
        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2">
              <Pencil className="size-4 text-primary" /> Configuration
            </CardTitle>
            <CardDescription>Source, build settings, resources, placement and runtime extensions</CardDescription>
          </CardHeader>
          <CardContent>
            <div className="mb-4 space-y-2 text-[13px] text-muted-foreground">
              <p>Changes are saved to the platform immediately and take effect on the next deployment. Running containers keep their current configuration until then.</p>
            </div>
            <Button onClick={onEditConfig} disabled={!can("manage")}>
              <Settings2 /> Edit configuration
            </Button>
          </CardContent>
        </Card>
        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2">
              <Scale className="size-4 text-primary" /> Scale replicas
            </CardTitle>
            <CardDescription>Run more copies of the current image behind the reverse proxy</CardDescription>
          </CardHeader>
          <CardContent>
            <div className="flex flex-wrap items-end gap-3">
              <Field label="Replicas" htmlFor="scale-replicas" className="w-32">
                <Input id="scale-replicas" type="number" min={1} max={20} value={replicas} onChange={(e) => setReplicas(e.target.value)} />
              </Field>
              <Button onClick={() => scaleMut.mutate()} loading={scaleMut.isPending} disabled={!can("deploy") || Number(replicas) === app.replicas || Number(replicas) < 1 || Number(replicas) > 20}>
                <Scale /> Apply scale
              </Button>
            </div>
            <p className="mt-3 text-[12px] text-muted-foreground">Scaling re-deploys the current image with rolling replacement and updates Caddy upstreams automatically.</p>
          </CardContent>
        </Card>
      </div>

      <Card>
        <CardHeader>
          <CardTitle className="text-[14px]">Application metadata</CardTitle>
        </CardHeader>
        <CardContent className="grid gap-x-8 pt-0 text-[13px] md:grid-cols-2">
          <div className="divide-y divide-border/60">
            <InfoRow label="Application ID">
              <span className="font-mono text-[11.5px]">{app.id}</span>
            </InfoRow>
            <InfoRow label="Slug">
              <span className="font-mono text-[11.5px]">{app.slug}</span>
            </InfoRow>
            <InfoRow label="Created">
              <RelativeTime value={app.created_at} />
            </InfoRow>
          </div>
          <div className="divide-y divide-border/60">
            <InfoRow label="Environment">{detail.project?.name} / {detail.environment?.name ?? "—"}</InfoRow>
            <InfoRow label="Last updated">
              <RelativeTime value={app.updated_at} />
            </InfoRow>
            <InfoRow label="Last deployed">{app.last_deployed_at ? timeAgo(app.last_deployed_at) : "Never"}</InfoRow>
          </div>
        </CardContent>
      </Card>

      <Card className="border-destructive/30">
        <CardHeader>
          <CardTitle className="flex items-center gap-2 text-destructive">
            <AlertTriangle className="size-4" /> Danger zone
          </CardTitle>
          <CardDescription>Deleting an application removes its containers and platform configuration. Persistent volumes are preserved on the node unless you opt in.</CardDescription>
        </CardHeader>
        <CardContent>
          <Button variant="destructive" onClick={() => setDeleteOpen(true)} disabled={!can("manage")}>
            <Trash2 /> Delete application
          </Button>
        </CardContent>
      </Card>

      <ConfirmDialog
        open={deleteOpen}
        onOpenChange={(o) => {
          setDeleteOpen(o);
          if (!o) setDeleteVolumes(false);
        }}
        title={`Delete ${app.name}?`}
        description="Containers on the node are stopped and removed. This cannot be undone."
        confirmLabel="Delete application"
        destructive
        loading={deleteMut.isPending}
        onConfirm={() => deleteMut.mutate()}
      >
        <label className="flex items-start gap-2.5 rounded-lg border border-border bg-background/40 px-3 py-2.5 text-[13px]">
          <Checkbox checked={deleteVolumes} onCheckedChange={(c) => setDeleteVolumes(c === true)} className="mt-0.5" />
          <span>
            <span className="font-medium">Also permanently delete persistent volume data</span>
            <span className="mt-0.5 block text-[12px] text-muted-foreground">By default volume data stays on the node.</span>
          </span>
        </label>
      </ConfirmDialog>
    </div>
  );
}

export { Container, Network, Rocket, Server, formatBytes };

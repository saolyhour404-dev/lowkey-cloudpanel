"use client";

import * as React from "react";
import Link from "next/link";
import { useParams, useRouter } from "next/navigation";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  Activity,
  ArrowLeft,
  Ban,
  Boxes,
  Braces,
  CheckCircle2,
  Container as ContainerIcon,
  Cpu,
  Database,
  DownloadCloud,
  Gauge,
  Globe,
  HardDrive,
  KeyRound,
  Network,
  Plus,
  Power,
  RefreshCw,
  RotateCcw,
  ScrollText,
  Server,
  Settings,
  ShieldAlert,
  ShieldCheck,
  Trash2,
  Wrench,
  Zap,
} from "lucide-react";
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
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
  Field,
  Input,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
  Textarea,
  cn,
  formatDate,
  formatDuration,
  formatMB,
  formatUptime,
  timeAgo,
} from "@lowkey/ui";
import type { ApplicationListItem, DatabaseInstance, Node, NodeCommand, NodeCredential, NodeMetric, NodeUsage, StorageVolume } from "@lowkey/types";
import { NodeMetricChart, UsageBar } from "@/components/charts";
import { CodeBlock } from "@/components/code-block";
import { DeploymentsTable } from "@/components/deployments-table";
import { ConfirmDialog, EmptyState, ErrorState, InfoRow, LoadingState, RelativeTime, StatCard, StatusBadge } from "@/components/shared";
import { apiDelete, apiGet, apiPatch, apiPost, errorMessage, qs } from "@/lib/api";

interface NodeDetail {
  node: Node;
  usage: NodeUsage | null;
  credentials: NodeCredential[];
  enrollment: { expires_at: string; used_at: string | null; created_at: string; active: boolean } | null;
  commands: NodeCommand[];
  applications: ApplicationListItem[];
  databases: DatabaseInstance[];
  volumes: StorageVolume[];
  proxy: { status: string; checksum: string; applied_at: string | null; last_error: string | null; updated_at: string } | null;
}

interface ContainerRow {
  id: string;
  docker_id: string;
  container_name: string;
  image: string;
  state: string;
  status: string;
  kind: string;
  ports: { host_ip?: string; host_port?: number; container_port: number; protocol: string }[];
}

const TABS = [
  { value: "overview", label: "Overview", icon: Gauge },
  { value: "applications", label: "Applications", icon: Boxes },
  { value: "containers", label: "Containers", icon: ContainerIcon },
  { value: "deployments", label: "Deployments", icon: Zap },
  { value: "metrics", label: "Metrics", icon: Activity },
  { value: "storage", label: "Storage", icon: HardDrive },
  { value: "networking", label: "Networking", icon: Network },
  { value: "logs", label: "Logs", icon: ScrollText },
  { value: "settings", label: "Settings", icon: Settings },
];

function ResourceChartCard({ nodeId }: { nodeId: string }) {
  const [range, setRange] = React.useState("24h");
  const { data, isLoading } = useQuery({
    queryKey: ["nodes", nodeId, "metrics", range],
    queryFn: () => apiGet<{ metrics: NodeMetric[]; range: string }>(`/nodes/${nodeId}/metrics${qs({ range })}`),
    refetchInterval: 30_000,
  });
  return (
    <Card>
      <CardHeader className="flex-row items-start justify-between gap-3">
        <div>
          <CardTitle className="flex items-center gap-2">
            <Activity className="size-4 text-primary" /> Resource usage
          </CardTitle>
          <CardDescription>CPU, memory and disk utilization reported by the agent</CardDescription>
        </div>
        <Select value={range} onValueChange={setRange}>
          <SelectTrigger className="h-8 w-28 text-[12.5px]">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="1h">Last hour</SelectItem>
            <SelectItem value="6h">Last 6 hours</SelectItem>
            <SelectItem value="24h">Last 24 hours</SelectItem>
            <SelectItem value="7d">Last 7 days</SelectItem>
          </SelectContent>
        </Select>
      </CardHeader>
      <CardContent>
        {isLoading ? <div className="h-[240px] animate-pulse rounded-lg bg-muted/50" /> : <NodeMetricChart metrics={data?.metrics ?? []} height={252} />}
        <div className="mt-3 flex flex-wrap items-center gap-4 text-[11.5px] text-muted-foreground">
          <span className="inline-flex items-center gap-1.5">
            <span className="h-0.5 w-4 rounded-full bg-chart-1" /> CPU %
          </span>
          <span className="inline-flex items-center gap-1.5">
            <span className="h-0.5 w-4 rounded-full bg-chart-2" /> Memory %
          </span>
          <span className="inline-flex items-center gap-1.5">
            <span className="h-0.5 w-4 rounded-full bg-chart-3" /> Disk %
          </span>
          <span className="ml-auto">Samples every 10 seconds, downsampled for display</span>
        </div>
      </CardContent>
    </Card>
  );
}

function ContainersTab({ nodeId, connected }: { nodeId: string; connected: boolean }) {
  const { data: me } = useQuery({ queryKey: ["me"], queryFn: () => apiGet<{ permissions: string[] }>("/auth/me"), staleTime: 30_000 });
  const can = (p: string) => (me?.permissions ?? []).includes(p);
  const qc = useQueryClient();
  const { data, isLoading, error, refetch, isFetching } = useQuery({
    queryKey: ["nodes", nodeId, "containers"],
    queryFn: () => apiGet<{ containers: ContainerRow[]; offline: boolean }>(`/nodes/${nodeId}/containers`),
    refetchInterval: connected ? 10_000 : false,
  });
  const actionMut = useMutation({
    mutationFn: ({ container, action }: { container: string; action: string }) => apiPost(`/containers/${nodeId}/${encodeURIComponent(container)}/actions/${action}`),
    onSuccess: (_r, v) => {
      toast.success(`Container ${v.action === "remove" ? "removed" : v.action + "ed"}`);
      void qc.invalidateQueries({ queryKey: ["nodes", nodeId, "containers"] });
      void refetch();
    },
    onError: (e) => toast.error(errorMessage(e)),
  });
  if (error) return <ErrorState error={error} onRetry={() => void refetch()} />;
  if (isLoading) return <LoadingState label="Loading containers…" />;
  const containers = data?.containers ?? [];
  return (
    <div className="space-y-3">
      {data?.offline ? (
        <Alert variant="warning">
          <div>
            <AlertTitle>Agent offline — showing last known snapshot</AlertTitle>
            <AlertDescription>Container actions require the node agent to be connected.</AlertDescription>
          </div>
        </Alert>
      ) : null}
      <Card>
        <div className="flex items-center justify-between border-b border-border/70 p-4">
          <div>
            <div className="text-[14px] font-semibold">Containers on this node</div>
            <div className="text-[12.5px] text-muted-foreground">{containers.length} container{containers.length === 1 ? "" : "s"} · the reverse proxy container is platform-managed</div>
          </div>
          <Button variant="outline" size="sm" onClick={() => void refetch()} loading={isFetching}>
            <RefreshCw /> Refresh
          </Button>
        </div>
        {containers.length === 0 ? (
          <EmptyState icon={ContainerIcon} title="No containers" description="Deploy an application, database or worker to this node and containers will appear here." className="m-4 border-0" />
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full text-left text-[13px]">
              <thead>
                <tr className="border-b border-border/70 text-[11px] uppercase tracking-wider text-muted-foreground">
                  <th className="px-4 py-2.5 font-medium">Container</th>
                  <th className="px-3 py-2.5 font-medium">Kind</th>
                  <th className="hidden px-3 py-2.5 font-medium lg:table-cell">Image</th>
                  <th className="px-3 py-2.5 font-medium">State</th>
                  <th className="hidden px-3 py-2.5 font-medium xl:table-cell">Ports</th>
                  <th className="px-4 py-2.5 text-right font-medium">Actions</th>
                </tr>
              </thead>
              <tbody>
                {containers.map((c) => (
                  <tr key={c.id || c.docker_id} className="border-b border-border/50 last:border-0 hover:bg-muted/30">
                    <td className="px-4 py-2.5">
                      <div className="font-mono text-[12px] font-medium">{c.container_name}</div>
                      <div className="mt-0.5 text-[11px] text-muted-foreground">{c.status}</div>
                    </td>
                    <td className="px-3 py-2.5">
                      <Badge variant={c.kind === "proxy" ? "info" : c.kind === "database" ? "secondary" : "outline"}>{c.kind}</Badge>
                    </td>
                    <td className="hidden max-w-[220px] px-3 py-2.5 lg:table-cell">
                      <span className="block truncate font-mono text-[11.5px] text-muted-foreground">{c.image}</span>
                    </td>
                    <td className="px-3 py-2.5">
                      <StatusBadge status={c.state} />
                    </td>
                    <td className="hidden px-3 py-2.5 xl:table-cell">
                      <span className="font-mono text-[11px] text-muted-foreground">
                        {(c.ports ?? []).map((p) => `${p.host_ip ?? "0.0.0.0"}:${p.host_port ?? "-"}→${p.container_port}/${p.protocol}`).join(", ") || "—"}
                      </span>
                    </td>
                    <td className="px-4 py-2.5">
                      {c.kind === "proxy" ? (
                        <span className="block text-right text-[11.5px] text-muted-foreground">managed</span>
                      ) : (
                        <div className="flex justify-end gap-1">
                          <Button variant="ghost" size="icon-sm" title="Start" onClick={() => actionMut.mutate({ container: c.container_name, action: "start" })} disabled={!can("operate") || c.state === "running"}>
                            <Power />
                          </Button>
                          <Button variant="ghost" size="icon-sm" title="Restart" onClick={() => actionMut.mutate({ container: c.container_name, action: "restart" })} disabled={!can("operate")}>
                            <RefreshCw />
                          </Button>
                          <Button variant="ghost" size="icon-sm" title="Stop" onClick={() => actionMut.mutate({ container: c.container_name, action: "stop" })} disabled={!can("operate") || c.state !== "running"}>
                            <Ban />
                          </Button>
                          <Button
                            variant="ghost"
                            size="icon-sm"
                            title="Remove"
                            className="hover:text-destructive"
                            disabled={!can("operate")}
                            onClick={() => {
                              if (confirm(`Remove container ${c.container_name}? Platform metadata is not updated automatically.`)) actionMut.mutate({ container: c.container_name, action: "remove" });
                            }}
                          >
                            <Trash2 />
                          </Button>
                        </div>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Card>
    </div>
  );
}

function NodeDetailView({ id }: { id: string }) {
  const router = useRouter();
  const qc = useQueryClient();
  const [tab, setTab] = React.useState("overview");
  const { data: me } = useQuery({ queryKey: ["me"], queryFn: () => apiGet<{ permissions: string[] }>("/auth/me"), staleTime: 30_000 });
  const can = (p: string) => (me?.permissions ?? []).includes(p);

  const { data: detail, isLoading, error, refetch } = useQuery({
    queryKey: ["nodes", id],
    queryFn: () => apiGet<NodeDetail>(`/nodes/${id}`),
    refetchInterval: 15_000,
  });

  const [inspectResult, setInspectResult] = React.useState<unknown>(null);
  const [confirmAction, setConfirmAction] = React.useState<{ action: string; title: string; description: string; destructive?: boolean } | null>(null);
  const [updateOpen, setUpdateOpen] = React.useState(false);
  const [updateForm, setUpdateForm] = React.useState({ url: "", sha256: "", signature: "", version: "" });
  const [removeOpen, setRemoveOpen] = React.useState(false);
  const [removeConfirm, setRemoveConfirm] = React.useState("");
  const [enrollment, setEnrollment] = React.useState<{ install_command: string; expires_at: string } | null>(null);
  const [edit, setEdit] = React.useState({ name: "", public_ip: "", private_ip: "", ssh_port: "22", agent_port: "9443", location: "", description: "", tags: "", labels: "" });

  React.useEffect(() => {
    if (!detail?.node) return;
    const n = detail.node;
    setEdit({
      name: n.name,
      public_ip: n.public_ip,
      private_ip: n.private_ip ?? "",
      ssh_port: String(n.ssh_port),
      agent_port: String(n.agent_port),
      location: n.location,
      description: n.description,
      tags: (n.tags ?? []).join(", "),
      labels: Object.entries(n.labels ?? {}).map(([k, v]) => `${k}=${v}`).join("\n"),
    });
  }, [detail?.node]);

  const invalidate = () => {
    void qc.invalidateQueries({ queryKey: ["nodes"] });
    void qc.invalidateQueries({ queryKey: ["nodes", id] });
    void qc.invalidateQueries({ queryKey: ["dashboard"] });
  };

  const actionMut = useMutation({
    mutationFn: ({ action, body }: { action: string; body?: unknown }) => apiPost<Record<string, unknown>>(`/nodes/${id}/actions/${action}`, body),
    onSuccess: (res, v) => {
      if (v.action === "inspect") {
        setInspectResult(res.inspection ?? res);
      } else if (v.action === "ping") {
        toast.success("Agent responded", { description: `Version ${String((res.result as { version?: string } | undefined)?.version ?? "unknown")}` });
      } else {
        toast.success(`Action "${v.action.replace(/-/g, " ")}" completed`);
      }
      invalidate();
    },
    onError: (e) => toast.error(errorMessage(e)),
  });

  const updateAgentMut = useMutation({
    mutationFn: () => apiPost(`/nodes/${id}/actions/update-agent`, updateForm),
    onSuccess: () => {
      toast.success("Agent update started", { description: "The agent verifies the checksum (and signature) then restarts automatically." });
      setUpdateOpen(false);
    },
    onError: (e) => toast.error(errorMessage(e)),
  });
  const removeMut = useMutation({
    mutationFn: () => apiDelete(`/nodes/${id}?confirm=${encodeURIComponent(removeConfirm)}`),
    onSuccess: () => {
      toast.success("Node removed from the platform", { description: "Containers and data on the host were left untouched." });
      void qc.invalidateQueries({ queryKey: ["nodes"] });
      router.push("/nodes");
    },
    onError: (e) => toast.error(errorMessage(e)),
  });
  const enrollMut = useMutation({
    mutationFn: () => apiPost<{ install_command: string; expires_at: string }>(`/nodes/${id}/enrollment-token`),
    onSuccess: (res) => setEnrollment(res),
    onError: (e) => toast.error(errorMessage(e)),
  });
  const editMut = useMutation({
    mutationFn: () => {
      const labels: Record<string, string> = {};
      for (const line of edit.labels.split("\n")) {
        const t = line.trim();
        const i = t.indexOf("=");
        if (i > 0) labels[t.slice(0, i).trim()] = t.slice(i + 1).trim();
      }
      return apiPatch(`/nodes/${id}`, {
        name: edit.name.trim(),
        public_ip: edit.public_ip.trim(),
        private_ip: edit.private_ip.trim(),
        ssh_port: Number(edit.ssh_port) || 22,
        agent_port: Number(edit.agent_port) || 9443,
        location: edit.location.trim(),
        description: edit.description.trim(),
        tags: edit.tags.split(",").map((t) => t.trim()).filter(Boolean),
        labels,
      });
    },
    onSuccess: () => {
      toast.success("Node updated");
      invalidate();
    },
    onError: (e) => toast.error(errorMessage(e)),
  });

  const { data: logsData, refetch: refetchLogs, isFetching: logsFetching } = useQuery({
    queryKey: ["nodes", id, "logs"],
    queryFn: () => apiGet<{ items: { id: number; ts: string; source: string; level: string; message: string }[] }>(`/nodes/${id}/logs?lines=200`),
    enabled: tab === "logs",
    refetchInterval: tab === "logs" ? 10_000 : false,
  });

  if (isLoading) return <LoadingState label="Loading node…" />;
  if (error || !detail) {
    return (
      <div className="space-y-4">
        <ErrorState error={error ?? new Error("Node not found")} onRetry={() => void refetch()} />
        <Button asChild variant="outline">
          <Link href="/nodes">
            <ArrowLeft /> Back to nodes
          </Link>
        </Button>
      </div>
    );
  }

  const n = detail.node;
  const u = detail.usage;
  const connected = n.connected;
  const memPct = u?.mem_used_mb && u?.mem_total_mb ? (u.mem_used_mb / u.mem_total_mb) * 100 : 0;
  const diskPct = u?.disk_used_mb && u?.disk_total_mb ? (u.disk_used_mb / u.disk_total_mb) * 100 : 0;

  const requestConfirm = (action: string, title: string, description: string, destructive = false) => {
    if (destructive || ["restart-agent", "disable", "revoke-credentials"].includes(action)) setConfirmAction({ action, title, description, destructive });
    else actionMut.mutate({ action });
  };

  return (
    <div className="lk-enter">
      <div className="mb-5">
        <Link href="/nodes" className="inline-flex items-center gap-1.5 text-[12.5px] text-muted-foreground hover:text-foreground">
          <ArrowLeft className="size-3.5" /> Servers / Nodes
        </Link>
        <div className="mt-2 flex flex-col gap-4 lg:flex-row lg:items-start lg:justify-between">
          <div className="flex items-start gap-3.5">
            <span className={cn("mt-0.5 flex size-10 shrink-0 items-center justify-center rounded-xl border", n.status === "online" ? "border-success/25 bg-success/10 text-success" : "border-border bg-card text-muted-foreground")}>
              <Server className="size-5" />
            </span>
            <div className="min-w-0">
              <div className="flex flex-wrap items-center gap-2.5">
                <h1 className="text-[22px] font-semibold leading-tight tracking-[-0.02em]">{n.name}</h1>
                <StatusBadge status={n.status} pulse={n.status === "online"} />
                {n.maintenance_mode ? <Badge variant="warning">Maintenance</Badge> : null}
                {n.drain ? <Badge variant="warning">Drain</Badge> : null}
              </div>
              <div className="mt-1.5 flex flex-wrap items-center gap-x-3 gap-y-1 text-[12.5px] text-muted-foreground">
                <span className="font-mono">{n.public_ip}</span>
                {n.private_ip ? <span className="font-mono">· private {n.private_ip}</span> : null}
                {n.location ? <span>· {n.location}</span> : null}
                {n.os_info ? <span>· {n.os_info}</span> : null}
                {n.agent_version ? <span>· agent {n.agent_version}</span> : null}
              </div>
              {(n.tags ?? []).length > 0 ? (
                <div className="mt-2 flex flex-wrap gap-1.5">
                  {n.tags.map((t) => (
                    <Badge key={t} variant="outline">
                      {t}
                    </Badge>
                  ))}
                </div>
              ) : null}
            </div>
          </div>
          <div className="flex shrink-0 flex-wrap items-center gap-2">
            <Button variant="outline" size="sm" onClick={() => actionMut.mutate({ action: "inspect" })} loading={actionMut.isPending && actionMut.variables?.action === "inspect"} disabled={!connected}>
              <Braces /> Inspect
            </Button>
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <Button variant="outline" size="sm">
                  <Wrench /> Actions
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end" className="w-60">
                <DropdownMenuLabel>Agent</DropdownMenuLabel>
                <DropdownMenuItem disabled={!connected} onSelect={() => actionMut.mutate({ action: "ping" })}>
                  <Activity /> Ping agent
                </DropdownMenuItem>
                <DropdownMenuItem disabled={!connected || !can("operate")} onSelect={() => requestConfirm("restart-agent", "Restart the node agent?", "Running containers are not affected. The agent reconnects automatically within a few seconds.")}>
                  <RotateCcw /> Restart agent
                </DropdownMenuItem>
                <DropdownMenuItem disabled={!connected || !can("operate")} onSelect={() => actionMut.mutate({ action: "sync-proxy" })}>
                  <Globe /> Re-apply reverse proxy
                </DropdownMenuItem>
                <DropdownMenuItem disabled={!can("operate")} onSelect={() => setUpdateOpen(true)}>
                  <DownloadCloud /> Update agent…
                </DropdownMenuItem>
                <DropdownMenuSeparator />
                <DropdownMenuLabel>Scheduling</DropdownMenuLabel>
                <DropdownMenuItem disabled={!can("operate")} onSelect={() => actionMut.mutate({ action: n.maintenance_mode ? "maintenance-off" : "maintenance-on" })}>
                  <Wrench /> {n.maintenance_mode ? "Exit maintenance mode" : "Enter maintenance mode"}
                </DropdownMenuItem>
                <DropdownMenuItem disabled={!can("operate")} onSelect={() => actionMut.mutate({ action: n.drain ? "undrain" : "drain" })}>
                  <Ban /> {n.drain ? "Resume scheduling (undrain)" : "Drain node"}
                </DropdownMenuItem>
                <DropdownMenuSeparator />
                <DropdownMenuLabel>Credentials</DropdownMenuLabel>
                <DropdownMenuItem disabled={!connected || !can("operate")} onSelect={() => requestConfirm("rotate-certificate", "Rotate node certificate?", "A new key pair is generated on the node and the old certificate is revoked immediately. The agent reconnects with the new certificate.")}>
                  <KeyRound /> Rotate certificate
                </DropdownMenuItem>
                <DropdownMenuItem disabled={!can("manage")} onSelect={() => enrollMut.mutate()}>
                  <ShieldCheck /> Generate enrollment command
                </DropdownMenuItem>
                <DropdownMenuItem destructive disabled={!can("manage")} onSelect={() => requestConfirm("revoke-credentials", "Revoke all node credentials?", "The agent is disconnected immediately and cannot reconnect until you generate a new enrollment command. Workloads keep running on the host.", true)}>
                  <ShieldAlert /> Revoke credentials
                </DropdownMenuItem>
                <DropdownMenuSeparator />
                {n.status === "disabled" ? (
                  <DropdownMenuItem disabled={!can("manage")} onSelect={() => actionMut.mutate({ action: "enable" })}>
                    <Power /> Enable node
                  </DropdownMenuItem>
                ) : (
                  <DropdownMenuItem destructive disabled={!can("manage")} onSelect={() => requestConfirm("disable", "Disable this node?", "Agent connections are rejected until the node is enabled again. Running workloads keep running on the host.", true)}>
                    <Power /> Disable node
                  </DropdownMenuItem>
                )}
                <DropdownMenuItem destructive disabled={!can("manage")} onSelect={() => { setRemoveConfirm(""); setRemoveOpen(true); }}>
                  <Trash2 /> Remove node…
                </DropdownMenuItem>
              </DropdownMenuContent>
            </DropdownMenu>
          </div>
        </div>
      </div>

      {!connected && n.status === "online" ? (
        <Alert variant="warning" className="mb-5">
          <div>
            <AlertTitle>Agent not connected</AlertTitle>
            <AlertDescription>The control plane has no active mTLS session for this node. Actions that require the agent are disabled until it reconnects.</AlertDescription>
          </div>
        </Alert>
      ) : null}

      <Tabs value={tab} onValueChange={setTab}>
        <div className="-mx-4 overflow-x-auto px-4 pb-1 sm:mx-0 sm:px-0">
          <TabsList className="w-max">
            {TABS.map((t) => (
              <TabsTrigger key={t.value} value={t.value}>
                <t.icon className="hidden sm:block" /> {t.label}
              </TabsTrigger>
            ))}
          </TabsList>
        </div>

        <TabsContent value="overview" className="space-y-5">
          <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
            <StatCard label="CPU usage" value={`${(u?.cpu_percent ?? 0).toFixed(1)}%`} hint={`${n.cpu_cores ?? "?"} vCPU · load ${detail.usage ? "reported by agent" : "—"}`} icon={Cpu} tone={(u?.cpu_percent ?? 0) > 85 ? "destructive" : "default"} />
            <StatCard label="Memory" value={`${memPct.toFixed(0)}%`} hint={`${formatMB(u?.mem_used_mb ?? 0)} of ${formatMB(u?.mem_total_mb ?? 0)}`} icon={Activity} tone={memPct > 90 ? "destructive" : memPct > 75 ? "warning" : "info"} />
            <StatCard label="Disk" value={`${diskPct.toFixed(0)}%`} hint={`${formatMB(u?.disk_used_mb ?? 0)} of ${formatMB(u?.disk_total_mb ?? 0)}`} icon={HardDrive} tone={diskPct > 85 ? "destructive" : diskPct > 70 ? "warning" : "success"} />
            <StatCard label="Containers" value={`${u?.running_containers ?? 0} / ${u?.container_count ?? 0}`} hint="running / total" icon={ContainerIcon} tone="default" />
          </div>

          <div className="grid gap-5 xl:grid-cols-3">
            <div className="xl:col-span-2">
              <ResourceChartCard nodeId={id} />
            </div>
            <Card>
              <CardHeader>
                <CardTitle className="text-[14px]">Host & agent</CardTitle>
                <CardDescription>Reported by the node over mTLS</CardDescription>
              </CardHeader>
              <CardContent className="divide-y divide-border/60 pt-0">
                <InfoRow label="Hostname">
                  <span className="font-mono text-[12px]">{n.hostname ?? "—"}</span>
                </InfoRow>
                <InfoRow label="Operating system">{n.os_info ?? "—"}</InfoRow>
                <InfoRow label="Architecture">
                  <span className="font-mono text-[12px]">{n.arch ?? "—"}</span>
                </InfoRow>
                <InfoRow label="Docker Engine">{n.docker_version ?? "—"}</InfoRow>
                <InfoRow label="Agent version">{n.agent_version ?? "—"}</InfoRow>
                <InfoRow label="Reverse proxy">
                  <StatusBadge status={n.caddy_status === "running" ? "running" : n.caddy_status ?? "unknown"} label={n.caddy_status ?? "unknown"} />
                </InfoRow>
                <InfoRow label="Last heartbeat">
                  <RelativeTime value={n.last_heartbeat_at} />
                </InfoRow>
                <InfoRow label="Enrolled">
                  <RelativeTime value={n.enrolled_at} />
                </InfoRow>
                <div className="pt-3">
                  <div className="mb-1.5 text-[11px] font-semibold uppercase tracking-wider text-muted-foreground">Agent capabilities</div>
                  <div className="flex flex-wrap gap-1.5">
                    {Object.entries(n.capabilities ?? {}).length === 0 ? (
                      <span className="text-[12px] text-muted-foreground">Unknown</span>
                    ) : (
                      Object.entries(n.capabilities).map(([k, v]) => (
                        <Badge key={k} variant={v ? "success" : "muted"}>
                          {k}
                        </Badge>
                      ))
                    )}
                  </div>
                </div>
              </CardContent>
            </Card>
          </div>

          <div className="grid gap-5 xl:grid-cols-2">
            <Card>
              <CardHeader className="flex-row items-center justify-between">
                <div>
                  <CardTitle className="text-[14px]">Node credentials</CardTitle>
                  <CardDescription>Certificates issued by the platform CA</CardDescription>
                </div>
                <Button variant="outline" size="sm" onClick={() => enrollMut.mutate()} loading={enrollMut.isPending} disabled={!can("manage")}>
                  <Plus /> Enrollment command
                </Button>
              </CardHeader>
              <CardContent>
                {detail.credentials.length === 0 ? (
                  <p className="text-[13px] text-muted-foreground">No certificate has been issued yet. Generate an enrollment command and run it on the server.</p>
                ) : (
                  <div className="overflow-hidden rounded-lg border border-border">
                    <table className="w-full text-left text-[12px]">
                      <thead>
                        <tr className="border-b border-border/70 text-[10.5px] uppercase tracking-wider text-muted-foreground">
                          <th className="px-3 py-2 font-medium">Serial</th>
                          <th className="px-3 py-2 font-medium">Issued</th>
                          <th className="px-3 py-2 font-medium">Expires</th>
                          <th className="px-3 py-2 font-medium">Status</th>
                        </tr>
                      </thead>
                      <tbody>
                        {detail.credentials.map((c) => (
                          <tr key={c.id} className="border-b border-border/50 last:border-0">
                            <td className="px-3 py-2 font-mono text-[11px]">{c.cert_serial.slice(0, 14)}…</td>
                            <td className="px-3 py-2 text-muted-foreground">{timeAgo(c.created_at)}</td>
                            <td className="px-3 py-2 text-muted-foreground">{formatDate(c.cert_expires_at)}</td>
                            <td className="px-3 py-2">
                              <StatusBadge status={c.revoked_at ? "revoked" : new Date(c.cert_expires_at) < new Date() ? "expired" : "active"} label={c.revoked_at ? "revoked" : new Date(c.cert_expires_at) < new Date() ? "expired" : "valid"} />
                            </td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                )}
                {detail.enrollment ? (
                  <p className="mt-3 text-[12px] text-muted-foreground">
                    Latest enrollment code: {detail.enrollment.used_at ? `used ${timeAgo(detail.enrollment.used_at)}` : detail.enrollment.active ? `unused, expires ${timeAgo(detail.enrollment.expires_at)}` : "expired"}
                  </p>
                ) : null}
              </CardContent>
            </Card>

            <Card>
              <CardHeader>
                <CardTitle className="text-[14px]">Recent agent commands</CardTitle>
                <CardDescription>Operations executed through the mTLS gateway</CardDescription>
              </CardHeader>
              <CardContent>
                {detail.commands.length === 0 ? (
                  <p className="text-[13px] text-muted-foreground">No commands recorded yet.</p>
                ) : (
                  <div className="max-h-[260px] overflow-y-auto rounded-lg border border-border">
                    <table className="w-full text-left text-[12px]">
                      <thead className="sticky top-0 bg-card">
                        <tr className="border-b border-border/70 text-[10.5px] uppercase tracking-wider text-muted-foreground">
                          <th className="px-3 py-2 font-medium">Command</th>
                          <th className="px-3 py-2 font-medium">Status</th>
                          <th className="px-3 py-2 text-right font-medium">Duration</th>
                          <th className="px-3 py-2 text-right font-medium">When</th>
                        </tr>
                      </thead>
                      <tbody>
                        {detail.commands.slice(0, 25).map((cmd: NodeCommand) => (
                          <tr key={cmd.id} className="border-b border-border/50 last:border-0">
                            <td className="px-3 py-2 font-mono text-[11.5px]">{cmd.kind}</td>
                            <td className="px-3 py-2">
                              <StatusBadge status={cmd.status === "succeeded" ? "success" : cmd.status} label={cmd.status} />
                            </td>
                            <td className="px-3 py-2 text-right font-mono text-[11px] text-muted-foreground">{cmd.duration_ms !== null ? formatDuration(cmd.duration_ms) : "—"}</td>
                            <td className="px-3 py-2 text-right text-muted-foreground">
                              <RelativeTime value={cmd.created_at} />
                            </td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                )}
              </CardContent>
            </Card>
          </div>
        </TabsContent>

        <TabsContent value="applications">
          <Card>
            <CardHeader>
              <CardTitle className="text-[14px]">Applications on {n.name}</CardTitle>
              <CardDescription>{detail.applications.length} application{detail.applications.length === 1 ? "" : "s"} and {detail.databases.length} database{detail.databases.length === 1 ? "" : "s"} placed here</CardDescription>
            </CardHeader>
            <CardContent>
              {detail.applications.length === 0 && detail.databases.length === 0 ? (
                <EmptyState icon={Boxes} title="Nothing scheduled on this node" description="Applications and databases appear here once the scheduler places them on this node or you pin them manually." className="border-0 py-8" />
              ) : (
                <div className="space-y-6">
                  {detail.applications.length > 0 ? (
                    <div className="overflow-x-auto rounded-lg border border-border">
                      <table className="w-full text-left text-[13px]">
                        <thead>
                          <tr className="border-b border-border/70 text-[11px] uppercase tracking-wider text-muted-foreground">
                            <th className="px-3 py-2 font-medium">Application</th>
                            <th className="px-3 py-2 font-medium">Project</th>
                            <th className="px-3 py-2 font-medium">Status</th>
                            <th className="px-3 py-2 text-center font-medium">Replicas</th>
                          </tr>
                        </thead>
                        <tbody>
                          {detail.applications.map((a) => (
                            <tr key={a.id} className="border-b border-border/50 last:border-0 hover:bg-muted/30">
                              <td className="px-3 py-2.5">
                                <Link href={`/applications/${a.id}`} className="font-medium hover:text-primary hover:underline underline-offset-4">
                                  {a.name}
                                </Link>
                              </td>
                              <td className="px-3 py-2.5 text-muted-foreground">{a.project_name}</td>
                              <td className="px-3 py-2.5">
                                <StatusBadge status={a.status} />
                              </td>
                              <td className="px-3 py-2.5 text-center font-mono text-[12px]">{a.replica_count}</td>
                            </tr>
                          ))}
                        </tbody>
                      </table>
                    </div>
                  ) : null}
                  {detail.databases.length > 0 ? (
                    <div>
                      <div className="mb-2 text-[12px] font-semibold uppercase tracking-wider text-muted-foreground">Databases</div>
                      <div className="grid gap-2.5 sm:grid-cols-2">
                        {detail.databases.map((d) => (
                          <Link key={d.id} href={`/databases/${d.id}`} className="flex items-center gap-3 rounded-lg border border-border/70 px-3 py-2.5 hover:bg-accent/50">
                            <Database className="size-4 text-info" />
                            <span className="min-w-0 flex-1">
                              <span className="block truncate text-[13px] font-medium">{d.name}</span>
                              <span className="block truncate text-[11.5px] text-muted-foreground">
                                {d.type} {d.version} · {formatMB(d.memory_limit_mb)}
                              </span>
                            </span>
                            <StatusBadge status={d.status} />
                          </Link>
                        ))}
                      </div>
                    </div>
                  ) : null}
                </div>
              )}
            </CardContent>
          </Card>
        </TabsContent>

        <TabsContent value="containers">
          <ContainersTab nodeId={id} connected={connected} />
        </TabsContent>

        <TabsContent value="deployments">
          <DeploymentsTable nodeId={id} limit={15} />
        </TabsContent>

        <TabsContent value="metrics" className="space-y-5">
          <ResourceChartCard nodeId={id} />
          <LatestMetricCard nodeId={id} />
        </TabsContent>

        <TabsContent value="storage">
          <Card>
            <CardHeader>
              <CardTitle className="text-[14px]">Volumes on {n.name}</CardTitle>
              <CardDescription>Host directories under /opt/lowkey/data/volumes — managed, backed up and browsable from the file manager</CardDescription>
            </CardHeader>
            <CardContent>
              {detail.volumes.length === 0 ? (
                <EmptyState icon={HardDrive} title="No volumes on this node" description="Add persistent volumes from an application's Storage tab; they are created here on the host." className="border-0 py-8" />
              ) : (
                <div className="overflow-x-auto rounded-lg border border-border">
                  <table className="w-full text-left text-[13px]">
                    <thead>
                      <tr className="border-b border-border/70 text-[11px] uppercase tracking-wider text-muted-foreground">
                        <th className="px-3 py-2 font-medium">Volume</th>
                        <th className="px-3 py-2 font-medium">Application</th>
                        <th className="px-3 py-2 font-medium">Mount path</th>
                        <th className="px-3 py-2 text-right font-medium">Browse</th>
                      </tr>
                    </thead>
                    <tbody>
                      {detail.volumes.map((v) => (
                        <tr key={v.id} className="border-b border-border/50 last:border-0">
                          <td className="px-3 py-2.5">
                            <div className="font-medium">{v.name}</div>
                            <div className="font-mono text-[11px] text-muted-foreground">/opt/lowkey/data/{v.relative_path}</div>
                          </td>
                          <td className="px-3 py-2.5 text-muted-foreground">{v.application_name ?? "—"}</td>
                          <td className="px-3 py-2.5 font-mono text-[12px]">{v.mount_path}</td>
                          <td className="px-3 py-2.5 text-right">
                            <Button variant="outline" size="sm" asChild>
                              <Link href={`/files?volume=${v.id}`}>Open</Link>
                            </Button>
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
            </CardContent>
          </Card>
        </TabsContent>

        <TabsContent value="networking" className="space-y-5">
          <div className="grid gap-5 lg:grid-cols-2">
            <Card>
              <CardHeader>
                <CardTitle className="text-[14px]">Addresses & ports</CardTitle>
                <CardDescription>Public ingress happens through Caddy; agents connect outbound</CardDescription>
              </CardHeader>
              <CardContent className="divide-y divide-border/60 pt-0">
                <InfoRow label="Public IP">
                  <span className="font-mono text-[12px]">{n.public_ip}</span>
                </InfoRow>
                <InfoRow label="Private IP">
                  <span className="font-mono text-[12px]">{n.private_ip ?? "not configured"}</span>
                </InfoRow>
                <InfoRow label="SSH port">{n.ssh_port}</InfoRow>
                <InfoRow label="Agent status port">
                  <span className="font-mono text-[12px]">127.0.0.1:{n.agent_port} (mTLS, loopback)</span>
                </InfoRow>
                <InfoRow label="Agent gateway">
                  <span className="font-mono text-[12px]">{connected ? "connected (outbound wss :8443)" : "disconnected"}</span>
                </InfoRow>
                <InfoRow label="Container network">
                  <span className="font-mono text-[12px]">lowkey-net (bridge)</span>
                </InfoRow>
                <InfoRow label="Application upstreams">127.0.0.1:&lt;loopback port&gt;</InfoRow>
                <InfoRow label="HTTP / HTTPS">80 / 443 via lowkey-caddy container</InfoRow>
              </CardContent>
            </Card>
            <Card>
              <CardHeader className="flex-row items-center justify-between">
                <div>
                  <CardTitle className="text-[14px]">Reverse proxy</CardTitle>
                  <CardDescription>Desired configuration rendered by the control plane</CardDescription>
                </div>
                <Button variant="outline" size="sm" onClick={() => actionMut.mutate({ action: "sync-proxy" })} disabled={!connected || !can("operate")} loading={actionMut.isPending && actionMut.variables?.action === "sync-proxy"}>
                  <RefreshCw /> Apply
                </Button>
              </CardHeader>
              <CardContent className="divide-y divide-border/60 pt-0">
                <InfoRow label="Proxy status">
                  {detail.proxy ? <StatusBadge status={detail.proxy.status} /> : <Badge variant="outline">not configured</Badge>}
                </InfoRow>
                <InfoRow label="Caddy container">
                  <StatusBadge status={n.caddy_status === "running" ? "running" : n.caddy_status ?? "unknown"} label={n.caddy_status ?? "unknown"} />
                </InfoRow>
                <InfoRow label="Applied at">{detail.proxy?.applied_at ? timeAgo(detail.proxy.applied_at) : "—"}</InfoRow>
                <InfoRow label="Checksum">
                  <span className="font-mono text-[11px]">{detail.proxy?.checksum ? detail.proxy.checksum.slice(0, 16) + "…" : "—"}</span>
                </InfoRow>
                {detail.proxy?.last_error ? <div className="pt-3 text-[12.5px] text-destructive">{detail.proxy.last_error}</div> : null}
                <div className="flex flex-wrap gap-2 pt-3">
                  <Button variant="outline" size="sm" asChild>
                    <Link href="/virtual-hosts">Virtual hosts</Link>
                  </Button>
                  <Button variant="outline" size="sm" asChild>
                    <Link href={`/firewall?node=${id}`}>Firewall rules</Link>
                  </Button>
                </div>
              </CardContent>
            </Card>
          </div>
        </TabsContent>

        <TabsContent value="logs">
          <Card>
            <CardHeader className="flex-row items-center justify-between">
              <div>
                <CardTitle className="text-[14px]">Node event log</CardTitle>
                <CardDescription>Agent connections, deployments, commands and platform events for this node</CardDescription>
              </div>
              <Button variant="outline" size="sm" onClick={() => void refetchLogs()} loading={logsFetching}>
                <RefreshCw /> Refresh
              </Button>
            </CardHeader>
            <CardContent>
              {(logsData?.items ?? []).length === 0 ? (
                <EmptyState icon={ScrollText} title="No log entries" description="Node-related system events appear here. Container stdout/stderr is available from each application's Logs tab." className="border-0 py-8" />
              ) : (
                <div className="max-h-[520px] space-y-1 overflow-y-auto rounded-lg border border-border bg-background/40 p-3 font-mono text-[12px]">
                  {logsData!.items.map((l) => (
                    <div key={l.id} className="flex gap-3 py-0.5">
                      <span className="shrink-0 text-muted-foreground">{new Date(l.ts).toLocaleString()}</span>
                      <span className={cn("w-12 shrink-0 uppercase", l.level === "error" ? "text-destructive" : l.level === "warn" ? "text-warning" : "text-info")}>{l.level}</span>
                      <span className="shrink-0 text-muted-foreground">[{l.source}]</span>
                      <span className="break-all">{l.message}</span>
                    </div>
                  ))}
                </div>
              )}
            </CardContent>
          </Card>
        </TabsContent>

        <TabsContent value="settings" className="space-y-5">
          <Card>
            <CardHeader>
              <CardTitle className="text-[14px]">Node settings</CardTitle>
              <CardDescription>Metadata and placement attributes used by the scheduler and domain verification</CardDescription>
            </CardHeader>
            <CardContent>
              <form
                className="grid gap-4 sm:grid-cols-2"
                onSubmit={(e) => {
                  e.preventDefault();
                  editMut.mutate();
                }}
              >
                <Field label="Node name" htmlFor="edit-name" required>
                  <Input id="edit-name" value={edit.name} onChange={(e) => setEdit((s) => ({ ...s, name: e.target.value }))} className="font-mono text-[12.5px]" />
                </Field>
                <Field label="Public IPv4" htmlFor="edit-ip" required hint="Used for DNS verification guidance. Changing it does not move the server.">
                  <Input id="edit-ip" value={edit.public_ip} onChange={(e) => setEdit((s) => ({ ...s, public_ip: e.target.value }))} className="font-mono text-[12.5px]" />
                </Field>
                <Field label="Private IP" htmlFor="edit-private">
                  <Input id="edit-private" value={edit.private_ip} onChange={(e) => setEdit((s) => ({ ...s, private_ip: e.target.value }))} className="font-mono text-[12.5px]" />
                </Field>
                <Field label="Location" htmlFor="edit-location">
                  <Input id="edit-location" value={edit.location} onChange={(e) => setEdit((s) => ({ ...s, location: e.target.value }))} />
                </Field>
                <Field label="SSH port" htmlFor="edit-ssh">
                  <Input id="edit-ssh" type="number" value={edit.ssh_port} onChange={(e) => setEdit((s) => ({ ...s, ssh_port: e.target.value }))} />
                </Field>
                <Field label="Agent status port" htmlFor="edit-agent">
                  <Input id="edit-agent" type="number" value={edit.agent_port} onChange={(e) => setEdit((s) => ({ ...s, agent_port: e.target.value }))} />
                </Field>
                <Field label="Tags" htmlFor="edit-tags" hint="Comma separated" className="sm:col-span-2">
                  <Input id="edit-tags" value={edit.tags} onChange={(e) => setEdit((s) => ({ ...s, tags: e.target.value }))} />
                </Field>
                <Field label="Labels" htmlFor="edit-labels" hint="One key=value per line (node_selector compatibility)" className="sm:col-span-2">
                  <Textarea id="edit-labels" rows={3} value={edit.labels} onChange={(e) => setEdit((s) => ({ ...s, labels: e.target.value }))} className="font-mono text-[12.5px]" />
                </Field>
                <Field label="Description" htmlFor="edit-desc" className="sm:col-span-2">
                  <Input id="edit-desc" value={edit.description} onChange={(e) => setEdit((s) => ({ ...s, description: e.target.value }))} />
                </Field>
                <div className="sm:col-span-2">
                  <Button type="submit" loading={editMut.isPending} disabled={!can("manage")}>
                    Save node settings
                  </Button>
                </div>
              </form>
            </CardContent>
          </Card>

          <Card className="border-destructive/30">
            <CardHeader>
              <CardTitle className="flex items-center gap-2 text-destructive">
                <ShieldAlert className="size-4" /> Danger zone
              </CardTitle>
              <CardDescription>
                Removing a node only deletes it from the platform and revokes its certificates. Containers, volumes and data on the host are never deleted automatically. Nodes hosting applications or databases must be emptied first.
              </CardDescription>
            </CardHeader>
            <CardContent>
              <Button
                variant="destructive"
                disabled={!can("manage")}
                onClick={() => {
                  setRemoveConfirm("");
                  setRemoveOpen(true);
                }}
              >
                <Trash2 /> Remove node…
              </Button>
            </CardContent>
          </Card>
        </TabsContent>
      </Tabs>

      {/* Inspect result */}
      <Dialog open={inspectResult !== null} onOpenChange={(o) => !o && setInspectResult(null)}>
        <DialogContent size="xl" className="max-h-[90vh]">
          <DialogHeader>
            <DialogTitle>Live inspection · {n.name}</DialogTitle>
            <DialogDescription>Node info, proxy status and container inventory returned by the agent over mTLS.</DialogDescription>
          </DialogHeader>
          <CodeBlock code={JSON.stringify(inspectResult ?? {}, null, 2)} maxHeight={480} />
        </DialogContent>
      </Dialog>

      {/* Confirm action */}
      <ConfirmDialog
        open={!!confirmAction}
        onOpenChange={(o) => !o && setConfirmAction(null)}
        title={confirmAction?.title ?? ""}
        description={confirmAction?.description}
        confirmLabel={confirmAction ? confirmAction.action.replace(/-/g, " ") : "Confirm"}
        destructive={confirmAction?.destructive}
        loading={actionMut.isPending}
        onConfirm={() => {
          if (!confirmAction) return;
          const action = confirmAction.action;
          setConfirmAction(null);
          actionMut.mutate({ action });
        }}
      />

      {/* Update agent */}
      <Dialog open={updateOpen} onOpenChange={setUpdateOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Update agent binary</DialogTitle>
            <DialogDescription>The agent downloads the artifact, verifies the SHA-256 checksum (and Ed25519 signature when an update public key is installed on the node), swaps its binary and restarts via systemd.</DialogDescription>
          </DialogHeader>
          <div className="space-y-3">
            <Field label="Artifact URL (HTTPS)" htmlFor="upd-url" required>
              <Input id="upd-url" placeholder="https://releases.example.com/lowkey/v0.2.0/lowkey-agent-linux-amd64" value={updateForm.url} onChange={(e) => setUpdateForm((s) => ({ ...s, url: e.target.value }))} className="font-mono text-[12px]" />
            </Field>
            <Field label="SHA-256 checksum" htmlFor="upd-sha" required>
              <Input id="upd-sha" placeholder="64 hex characters" value={updateForm.sha256} onChange={(e) => setUpdateForm((s) => ({ ...s, sha256: e.target.value }))} className="font-mono text-[12px]" />
            </Field>
            <div className="grid gap-3 sm:grid-cols-2">
              <Field label="Ed25519 signature (base64)" htmlFor="upd-sig" hint="Required when the node has an update.pub key.">
                <Input id="upd-sig" value={updateForm.signature} onChange={(e) => setUpdateForm((s) => ({ ...s, signature: e.target.value }))} className="font-mono text-[12px]" />
              </Field>
              <Field label="Version label" htmlFor="upd-ver">
                <Input id="upd-ver" placeholder="0.2.0" value={updateForm.version} onChange={(e) => setUpdateForm((s) => ({ ...s, version: e.target.value }))} />
              </Field>
            </div>
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setUpdateOpen(false)}>
              Cancel
            </Button>
            <Button onClick={() => updateAgentMut.mutate()} loading={updateAgentMut.isPending} disabled={!updateForm.url || updateForm.sha256.length !== 64}>
              <DownloadCloud /> Update agent
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      {/* Remove node */}
      <Dialog open={removeOpen} onOpenChange={setRemoveOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Remove {n.name} from the platform?</DialogTitle>
            <DialogDescription>
              This revokes the node&apos;s certificates and deletes its monitoring history from the control plane. Containers, volumes, databases and backups on the server are <span className="font-medium text-foreground">not touched</span>. Type the node name to confirm.
            </DialogDescription>
          </DialogHeader>
          <Input value={removeConfirm} onChange={(e) => setRemoveConfirm(e.target.value)} placeholder={n.name} className="font-mono" />
          <DialogFooter>
            <Button variant="outline" onClick={() => setRemoveOpen(false)}>
              Cancel
            </Button>
            <Button variant="destructive" disabled={removeConfirm !== n.name} loading={removeMut.isPending} onClick={() => removeMut.mutate()}>
              <Trash2 /> Remove node
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      {/* Enrollment command */}
      <Dialog open={!!enrollment} onOpenChange={(o) => !o && setEnrollment(null)}>
        <DialogContent size="lg">
          <DialogHeader>
            <DialogTitle>Enrollment command for {n.name}</DialogTitle>
            <DialogDescription>
              Run this on the server as root. The code is single-use and expires {enrollment ? timeAgo(enrollment.expires_at) : "soon"}. Generating a new code invalidates any previous one.
            </DialogDescription>
          </DialogHeader>
          <CodeBlock code={enrollment?.install_command ?? ""} wrap maxHeight={160} />
          <p className="text-[12px] text-muted-foreground">If the node already has credentials, the new certificate replaces them on enrollment. Revoke credentials first if the old agent must be disconnected.</p>
          <DialogFooter>
            <Button onClick={() => setEnrollment(null)}>Done</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}

function LatestMetricCard({ nodeId }: { nodeId: string }) {
  const { data } = useQuery({
    queryKey: ["nodes", nodeId, "metrics", "latest"],
    queryFn: () => apiGet<{ metrics: NodeMetric[] }>(`/nodes/${nodeId}/metrics?range=1h`),
    refetchInterval: 30_000,
  });
  const latest = (data?.metrics ?? []).slice(-1)[0];
  if (!latest) return null;
  const items = [
    { label: "CPU", value: `${latest.cpu_percent.toFixed(1)}%` },
    { label: "Memory", value: `${formatMB(latest.mem_used_mb)} / ${formatMB(latest.mem_total_mb)}` },
    { label: "Disk", value: `${formatMB(latest.disk_used_mb)} / ${formatMB(latest.disk_total_mb)}` },
    { label: "Load average (1 / 5 / 15m)", value: `${latest.load1.toFixed(2)} / ${latest.load5.toFixed(2)} / ${latest.load15.toFixed(2)}` },
    { label: "Network RX / TX", value: `${formatMB(latest.net_rx_bytes / (1024 * 1024))} / ${formatMB(latest.net_tx_bytes / (1024 * 1024))} (cumulative)` },
    { label: "Uptime", value: formatUptime(latest.uptime_seconds) },
    { label: "Containers", value: `${latest.running_containers} running / ${latest.container_count} total` },
    { label: "Docker daemon", value: latest.docker_ok ? "Healthy" : "Unreachable" },
  ];
  return (
    <Card>
      <CardHeader>
        <CardTitle className="text-[14px]">Latest sample</CardTitle>
        <CardDescription>Collected {timeAgo(latest.ts)}</CardDescription>
      </CardHeader>
      <CardContent className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
        {items.map((i) => (
          <div key={i.label} className="rounded-lg border border-border/70 bg-background/40 p-3">
            <div className="text-[11px] uppercase tracking-wider text-muted-foreground">{i.label}</div>
            <div className="mt-1 font-mono text-[12.5px] font-medium">{i.value}</div>
          </div>
        ))}
      </CardContent>
    </Card>
  );
}

export default function NodeDetailPage() {
  const params = useParams<{ id: string }>();
  return <NodeDetailView id={params.id} />;
}

export { UsageBar, CheckCircle2 };

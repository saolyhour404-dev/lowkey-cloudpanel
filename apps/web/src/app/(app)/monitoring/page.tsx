"use client";

import * as React from "react";
import Link from "next/link";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Activity, AlertTriangle, BellRing, CheckCheck, CheckCircle2, Cpu, Gauge, HardDrive, RefreshCw, Server, Settings2, ShieldAlert } from "lucide-react";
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
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  cn,
  formatMB,
  timeAgo,
} from "@lowkey/ui";
import type { Alert as AlertRow, ClusterMetricPoint, NodeUsage, PlatformSettings } from "@lowkey/types";
import { ClusterResourceChart, UsageBar } from "@/components/charts";
import { EmptyState, ErrorState, LoadingState, PageHeader, StatCard, StatusBadge } from "@/components/shared";
import { apiGet, apiPost, errorMessage, qs } from "@/lib/api";

interface MonitoringOverview {
  nodes: NodeUsage[];
  alerts_active: AlertRow[];
  alerts_resolved: AlertRow[];
  thresholds: PlatformSettings["alert_thresholds"];
  series_1h: ClusterMetricPoint[];
}

function severityVariant(sev: string): "destructive" | "warning" {
  return sev === "critical" ? "destructive" : "warning";
}

function AlertCard({ alert, can, onAction, busy }: { alert: AlertRow; can: boolean; onAction: (a: AlertRow, action: "acknowledge" | "resolve") => void; busy: boolean }) {
  return (
    <div className={cn("rounded-xl border p-4", alert.status === "resolved" ? "border-border/70 bg-card" : alert.severity === "critical" ? "border-destructive/35 bg-destructive/[0.04]" : "border-warning/35 bg-warning/[0.04]")}>
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="flex min-w-0 items-start gap-3">
          <span className={cn("mt-0.5 flex size-8 shrink-0 items-center justify-center rounded-lg", alert.severity === "critical" ? "bg-destructive/12 text-destructive" : "bg-warning/12 text-warning")}>
            {alert.severity === "critical" ? <ShieldAlert className="size-4" /> : <AlertTriangle className="size-4" />}
          </span>
          <div className="min-w-0">
            <div className="flex flex-wrap items-center gap-2">
              <span className="text-[13.5px] font-semibold">{alert.title}</span>
              <Badge variant={severityVariant(alert.severity)}>{alert.severity}</Badge>
              <StatusBadge status={alert.status} />
            </div>
            <p className="mt-1 text-[12.5px] leading-relaxed text-muted-foreground">{alert.message}</p>
            <div className="mt-1.5 flex flex-wrap items-center gap-x-3 gap-y-1 text-[11.5px] text-muted-foreground">
              <span className="font-mono">{alert.type}</span>
              <span>first seen {timeAgo(alert.first_seen_at)}</span>
              <span>last seen {timeAgo(alert.last_seen_at)}</span>
              {alert.node_id ? (
                <Link href={`/nodes/${alert.node_id}`} className="hover:text-foreground hover:underline">
                  node {alert.node_name ?? alert.node_id.slice(0, 8)}
                </Link>
              ) : null}
              {alert.application_id ? (
                <Link href={`/applications/${alert.application_id}`} className="hover:text-foreground hover:underline">
                  app {alert.app_name ?? alert.application_id.slice(0, 8)}
                </Link>
              ) : null}
            </div>
          </div>
        </div>
        {alert.status !== "resolved" ? (
          <div className="flex shrink-0 gap-1.5">
            {alert.status === "active" ? (
              <Button variant="outline" size="sm" disabled={!can} loading={busy} onClick={() => onAction(alert, "acknowledge")}>
                Acknowledge
              </Button>
            ) : null}
            <Button variant="outline" size="sm" disabled={!can} loading={busy} onClick={() => onAction(alert, "resolve")}>
              <CheckCheck /> Resolve
            </Button>
          </div>
        ) : alert.resolved_at ? (
          <span className="shrink-0 text-[11.5px] text-muted-foreground">resolved {timeAgo(alert.resolved_at)}</span>
        ) : null}
      </div>
    </div>
  );
}

export default function MonitoringPage() {
  const qc = useQueryClient();
  const [range, setRange] = React.useState("24h");
  const [alertFilter, setAlertFilter] = React.useState<"active" | "resolved" | "all">("active");

  const { data: me } = useQuery({ queryKey: ["me"], queryFn: () => apiGet<{ permissions: string[] }>("/auth/me"), staleTime: 30_000 });
  const can = (me?.permissions ?? []).includes("operate");

  const { data, isLoading, error, refetch, isFetching } = useQuery({
    queryKey: ["monitoring", "overview"],
    queryFn: () => apiGet<MonitoringOverview>("/monitoring/overview"),
    refetchInterval: 20_000,
  });
  const { data: seriesData } = useQuery({
    queryKey: ["monitoring", "series", range],
    queryFn: () => apiGet<{ range: string; series: ClusterMetricPoint[] }>(`/monitoring/series${qs({ range })}`),
    refetchInterval: 30_000,
  });
  const { data: alertsData, refetch: refetchAlerts } = useQuery({
    queryKey: ["alerts", alertFilter],
    queryFn: () => apiGet<{ alerts: AlertRow[] }>(`/alerts${qs({ status: alertFilter, limit: 100 })}`),
    refetchInterval: 20_000,
  });

  const alertMut = useMutation({
    mutationFn: ({ alert, action }: { alert: AlertRow; action: "acknowledge" | "resolve" }) => apiPost(`/alerts/${alert.id}/${action}`),
    onSuccess: (_r, v) => {
      toast.success(v.action === "acknowledge" ? "Alert acknowledged" : "Alert resolved");
      void qc.invalidateQueries({ queryKey: ["alerts"] });
      void qc.invalidateQueries({ queryKey: ["monitoring"] });
      void refetchAlerts();
      void qc.invalidateQueries({ queryKey: ["dashboard"] });
    },
    onError: (e) => toast.error(errorMessage(e)),
  });

  const nodes = data?.nodes ?? [];
  const series = seriesData?.series ?? data?.series_1h ?? [];
  const alerts = alertsData?.alerts ?? [];
  const active = data?.alerts_active ?? [];
  const th = data?.thresholds;

  const totalMemUsed = nodes.reduce((a, n) => a + (n.mem_used_mb ?? 0), 0);
  const totalMem = nodes.reduce((a, n) => a + (n.mem_total_mb ?? 0), 0);
  const totalDiskUsed = nodes.reduce((a, n) => a + (n.disk_used_mb ?? 0), 0);
  const totalDisk = nodes.reduce((a, n) => a + (n.disk_total_mb ?? 0), 0);
  const cpuSeries = nodes.filter((n) => n.cpu_percent !== null);
  const avgCpu = cpuSeries.length ? cpuSeries.reduce((a, n) => a + (n.cpu_percent ?? 0), 0) / cpuSeries.length : 0;
  const withMetrics = nodes.filter((n) => n.metrics_at);
  const critical = active.filter((a) => a.severity === "critical");
  const updatedAt = withMetrics.map((n) => n.metrics_at as string).sort().slice(-1)[0];

  return (
    <div className="lk-enter">
      <PageHeader
        title="Monitoring"
        description="Cluster health at a glance: CPU, memory and disk utilization reported every 10 seconds by each node agent, with alerts for resource thresholds, node availability, unhealthy applications and certificate expiry."
        actions={
          <>
            <Button variant="outline" size="sm" asChild>
              <Link href="/settings?tab=thresholds">
                <Settings2 /> Thresholds
              </Link>
            </Button>
            <Button variant="outline" size="sm" onClick={() => { void refetch(); void refetchAlerts(); }} loading={isFetching}>
              <RefreshCw /> Refresh
            </Button>
          </>
        }
      />

      {error ? (
        <ErrorState error={error} onRetry={() => void refetch()} />
      ) : isLoading ? (
        <LoadingState label="Loading monitoring data…" />
      ) : (
        <div className="space-y-5">
          {critical.length > 0 ? (
            <Alert variant="destructive">
              <div>
                <AlertTitle className="flex items-center gap-1.5">
                  <ShieldAlert className="size-4" /> {critical.length} critical alert{critical.length === 1 ? "" : "s"} need attention
                </AlertTitle>
                <AlertDescription>
                  {critical
                    .slice(0, 3)
                    .map((a) => a.title)
                    .join(" · ")}
                  {critical.length > 3 ? ` · +${critical.length - 3} more` : ""}
                </AlertDescription>
              </div>
            </Alert>
          ) : null}

          <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
            <StatCard label="Nodes online" value={`${nodes.filter((n) => n.connected).length} / ${nodes.length}`} hint={nodes.length === 0 ? "No worker nodes yet" : `${nodes.filter((n) => n.status === "online").length} reporting as online`} icon={Server} tone={nodes.length > 0 && nodes.every((n) => n.connected) ? "success" : "warning"} />
            <StatCard label="Average CPU" value={`${avgCpu.toFixed(1)}%`} hint={`across ${cpuSeries.length} node${cpuSeries.length === 1 ? "" : "s"} with metrics`} icon={Cpu} tone={avgCpu > 85 ? "destructive" : avgCpu > 70 ? "warning" : "info"} />
            <StatCard label="Memory in use" value={totalMem > 0 ? `${Math.round((totalMemUsed / totalMem) * 100)}%` : "—"} hint={totalMem > 0 ? `${formatMB(totalMemUsed)} of ${formatMB(totalMem)} cluster-wide` : "Waiting for metrics"} icon={Activity} tone={totalMem > 0 && totalMemUsed / totalMem > 0.9 ? "destructive" : "default"} />
            <StatCard label="Disk in use" value={totalDisk > 0 ? `${Math.round((totalDiskUsed / totalDisk) * 100)}%` : "—"} hint={totalDisk > 0 ? `${formatMB(totalDiskUsed)} of ${formatMB(totalDisk)} cluster-wide` : "Waiting for metrics"} icon={HardDrive} tone={totalDisk > 0 && totalDiskUsed / totalDisk > 0.85 ? "destructive" : "success"} />
          </div>

          <Card>
            <CardHeader className="flex-row items-start justify-between gap-3">
              <div>
                <CardTitle className="flex items-center gap-2 text-[15px]">
                  <Gauge className="size-4 text-primary" /> Cluster resource usage
                </CardTitle>
                <CardDescription>Aggregated across all worker nodes · {updatedAt ? `last sample ${timeAgo(updatedAt)}` : "no samples yet"}</CardDescription>
              </div>
              <Select value={range} onValueChange={setRange}>
                <SelectTrigger className="h-8 w-32 text-[12.5px]">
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
              <ClusterResourceChart series={series} range={range} height={280} />
            </CardContent>
          </Card>

          <div className="grid gap-5 xl:grid-cols-[minmax(0,1.15fr)_minmax(0,1fr)]">
            <Card>
              <CardHeader className="flex-row items-start justify-between gap-3">
                <div>
                  <CardTitle className="flex items-center gap-2 text-[15px]">
                    <BellRing className="size-4 text-primary" /> Alerts
                  </CardTitle>
                  <CardDescription>
                    {active.length} active/acknowledged · {data?.alerts_resolved.length ?? 0} recently resolved
                  </CardDescription>
                </div>
                <div className="flex items-center gap-1 rounded-lg border border-border bg-background/40 p-0.5">
                  {(["active", "resolved", "all"] as const).map((f) => (
                    <button
                      key={f}
                      type="button"
                      onClick={() => setAlertFilter(f)}
                      className={cn("rounded-md px-2.5 py-1 text-[11.5px] font-medium capitalize transition-colors", alertFilter === f ? "bg-primary text-primary-foreground" : "text-muted-foreground hover:text-foreground")}
                    >
                      {f}
                    </button>
                  ))}
                </div>
              </CardHeader>
              <CardContent className="space-y-2.5">
                {alerts.length === 0 ? (
                  <div className="rounded-xl border border-dashed border-border px-5 py-10 text-center">
                    <CheckCircle2 className="mx-auto size-6 text-success" />
                    <div className="mt-2 text-[13.5px] font-medium">{alertFilter === "active" ? "No active alerts" : "No alerts found"}</div>
                    <p className="mx-auto mt-1 max-w-sm text-[12.5px] text-muted-foreground">
                      {alertFilter === "active"
                        ? "All monitored thresholds are within limits. Alerts are evaluated every 30 seconds against live node metrics, application health and SSL certificate expiry."
                        : "Nothing to show for this filter yet."}
                    </p>
                  </div>
                ) : (
                  alerts.map((a) => <AlertCard key={a.id} alert={a} can={can} busy={alertMut.isPending && alertMut.variables?.alert.id === a.id} onAction={(alert, action) => alertMut.mutate({ alert, action })} />)
                )}
              </CardContent>
            </Card>

            <div className="space-y-5">
              <Card>
                <CardHeader>
                  <CardTitle className="text-[15px]">Node health</CardTitle>
                  <CardDescription>Live utilization and reachability</CardDescription>
                </CardHeader>
                <CardContent className="space-y-3">
                  {nodes.length === 0 ? (
                    <EmptyState icon={Server} title="No worker nodes" description="Add a node to begin collecting metrics." action={<Button asChild size="sm"><Link href="/nodes?new=1">Add node</Link></Button>} className="border-0 py-6" />
                  ) : (
                    nodes.map((n) => {
                      const memPct = n.mem_used_mb && n.mem_total_mb ? (n.mem_used_mb / n.mem_total_mb) * 100 : 0;
                      return (
                        <div key={n.id} className="rounded-lg border border-border/70 p-3.5">
                          <div className="flex items-center justify-between gap-2">
                            <Link href={`/nodes/${n.id}`} className="flex min-w-0 items-center gap-2 text-[13px] font-semibold hover:text-primary">
                              <span className={cn("size-2 shrink-0 rounded-full", n.connected ? "bg-success" : n.status === "online" ? "bg-warning" : "bg-destructive")} />
                              <span className="truncate">{n.name}</span>
                            </Link>
                            <div className="flex shrink-0 items-center gap-1.5">
                              {n.maintenance_mode ? <Badge variant="warning">maintenance</Badge> : null}
                              <StatusBadge status={n.status} />
                            </div>
                          </div>
                          <div className="mt-3 grid grid-cols-3 gap-3">
                            <div>
                              <div className="mb-1 flex justify-between text-[11px] text-muted-foreground">
                                <span>CPU</span>
                                <span className="font-mono">{n.cpu_percent !== null ? `${n.cpu_percent.toFixed(0)}%` : "—"}</span>
                              </div>
                              <UsageBar label="" used={n.cpu_percent ?? 0} total={100} showValues={false} />
                            </div>
                            <div>
                              <div className="mb-1 flex justify-between text-[11px] text-muted-foreground">
                                <span>Mem</span>
                                <span className="font-mono">{n.mem_used_mb !== null ? `${memPct.toFixed(0)}%` : "—"}</span>
                              </div>
                              <UsageBar label="" used={n.mem_used_mb ?? 0} total={n.mem_total_mb ?? 0} showValues={false} />
                            </div>
                            <div>
                              <div className="mb-1 flex justify-between text-[11px] text-muted-foreground">
                                <span>Disk</span>
                                <span className="font-mono">{n.disk_total_mb ? `${Math.round(((n.disk_used_mb ?? 0) / n.disk_total_mb) * 100)}%` : "—"}</span>
                              </div>
                              <UsageBar label="" used={n.disk_used_mb ?? 0} total={n.disk_total_mb ?? 0} showValues={false} />
                            </div>
                          </div>
                          <div className="mt-2.5 flex items-center justify-between text-[11px] text-muted-foreground">
                            <span>{n.metrics_at ? `metrics ${timeAgo(n.metrics_at)}` : "no metrics yet"}</span>
                            <span>
                              {n.running_containers ?? 0}/{n.container_count ?? 0} containers
                            </span>
                          </div>
                        </div>
                      );
                    })
                  )}
                </CardContent>
              </Card>

              {th ? (
                <Card>
                  <CardHeader>
                    <CardTitle className="text-[15px]">Active thresholds</CardTitle>
                    <CardDescription>Evaluated every 30 seconds; change them in System Settings</CardDescription>
                  </CardHeader>
                  <CardContent className="grid grid-cols-2 gap-2.5 sm:grid-cols-3">
                    {[
                      { label: "CPU", value: `${th.cpu_percent}%` },
                      { label: "Memory", value: `${th.memory_percent}%` },
                      { label: "Disk", value: `${th.disk_percent}%` },
                      { label: "Node offline after", value: `${th.offline_after_seconds}s` },
                      { label: "SSL expiry warning", value: `${th.ssl_expiry_days} days` },
                      { label: "Deployment timeout", value: `${th.deployment_timeout_minutes} min` },
                    ].map((t) => (
                      <div key={t.label} className="rounded-lg border border-border/70 bg-background/40 px-3 py-2.5">
                        <div className="text-[11px] text-muted-foreground">{t.label}</div>
                        <div className="mt-0.5 font-mono text-[13px] font-medium">{t.value}</div>
                      </div>
                    ))}
                  </CardContent>
                </Card>
              ) : null}
            </div>
          </div>

          <div className="flex flex-wrap items-center gap-x-5 gap-y-1 text-[11.5px] text-muted-foreground">
            <span>CPU, memory and disk are collected by each node agent every 10 seconds.</span>
            <span>Metrics are downsampled for display and purged according to the metrics retention setting.</span>
          </div>
        </div>
      )}
    </div>
  );
}



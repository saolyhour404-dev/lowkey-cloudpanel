"use client";

import Link from "next/link";
import {
  Activity,
  AlertTriangle,
  ArrowRight,
  ArrowUpRight,
  Boxes,
  ChevronRight,
  Database,
  GitCommitHorizontal,
  Plus,
  Rocket,
  Server,
  ShieldAlert,
  SquareActivity,
} from "lucide-react";
import {
  Badge,
  Button,
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
  cn,
  formatDuration,
  formatMB,
  pct,
  timeAgo,
} from "@lowkey/ui";
import type { Deployment, NodeUsage } from "@lowkey/types";
import { ChartLegend, ClusterResourceChart, UsageBar } from "@/components/charts";
import { CardsSkeleton, EmptyState, ErrorState, PageHeader, RelativeTime, StatCard, StatusBadge, TableSkeleton, statusTone } from "@/components/shared";
import { actionTone, humanAction, triggerLabel } from "@/lib/format";
import { useDashboard, useMe } from "@/lib/queries";

function greeting() {
  const h = new Date().getHours();
  if (h < 12) return "Good morning";
  if (h < 18) return "Good afternoon";
  return "Good evening";
}

function NodeHealthRow({ node }: { node: NodeUsage }) {
  const hasMetrics = node.cpu_percent !== null;
  return (
    <Link
      href={`/nodes/${node.id}`}
      className="group flex flex-col gap-3 rounded-lg border border-border/70 bg-background/40 px-3.5 py-3 transition-colors hover:border-border hover:bg-accent/50 sm:flex-row sm:items-center"
    >
      <div className="flex min-w-0 flex-1 items-center gap-3">
        <span className={cn("flex size-8 shrink-0 items-center justify-center rounded-lg", node.status === "online" ? "bg-success/12 text-success" : "bg-muted text-muted-foreground")}>
          <Server className="size-4" />
        </span>
        <div className="min-w-0">
          <div className="flex items-center gap-2">
            <span className="truncate text-[13.5px] font-medium">{node.name}</span>
            <StatusBadge status={node.status} pulse={node.status === "online"} />
          </div>
          <div className="mt-0.5 truncate text-[11.5px] text-muted-foreground">
            {node.location ? `${node.location} · ` : ""}
            {node.public_ip}
            {node.running_containers !== null ? ` · ${node.running_containers}/${node.container_count} containers running` : ""}
          </div>
        </div>
      </div>
      {hasMetrics ? (
        <div className="grid w-full grid-cols-2 gap-3 sm:w-[290px]">
          <UsageBar label="CPU" used={node.cpu_percent ?? 0} total={100} showValues format="percent" />
          <UsageBar label="RAM" used={node.mem_used_mb} total={node.mem_total_mb} format="mb" />
        </div>
      ) : (
        <span className="text-[12px] text-muted-foreground">Waiting for metrics…</span>
      )}
      <ChevronRight className="hidden size-4 shrink-0 text-muted-foreground/50 transition-transform group-hover:translate-x-0.5 group-hover:text-foreground sm:block" />
    </Link>
  );
}

function DeploymentRow({ d }: { d: Deployment }) {
  const isActive = ["queued", "building", "deploying"].includes(d.status);
  return (
    <tr className="border-b border-border/60 last:border-0">
      <td className="py-3 pl-1 pr-3">
        <Link href={`/applications/${d.application_id}`} className="font-medium hover:text-primary hover:underline underline-offset-4">
          {d.application_name ?? "Application"}
        </Link>
        <div className="mt-0.5 text-[11.5px] text-muted-foreground">{d.project_name}</div>
      </td>
      <td className="px-3 py-3">
        <StatusBadge status={d.status} pulse={isActive} />
      </td>
      <td className="hidden px-3 py-3 text-[12.5px] text-muted-foreground md:table-cell">
        <span className="inline-flex items-center gap-1.5">
          <GitCommitHorizontal className="size-3.5" />
          {triggerLabel(d.trigger)}
          {d.commit_sha ? <span className="font-mono text-[11px]">· {d.commit_sha.slice(0, 7)}</span> : null}
        </span>
      </td>
      <td className="hidden px-3 py-3 text-[12.5px] text-muted-foreground lg:table-cell">{d.node_name ?? "—"}</td>
      <td className="hidden px-3 py-3 text-right font-mono text-[11.5px] text-muted-foreground sm:table-cell">{formatDuration(d.duration_ms)}</td>
      <td className="py-3 pl-3 pr-1 text-right text-[12px] text-muted-foreground">
        <RelativeTime value={d.created_at} />
      </td>
    </tr>
  );
}

export default function DashboardPage() {
  const { data, isLoading, error, refetch } = useDashboard();
  const { data: me } = useMe();
  const firstName = me?.admin.name.split(" ")[0] ?? "Administrator";

  return (
    <div className="lk-stagger">
      <PageHeader
        title={`${greeting()}, ${firstName}`}
        description="Here is what is happening across your infrastructure right now."
        actions={
          <>
            <Button variant="outline" asChild>
              <Link href="/nodes?new=1">
                <Plus /> Add node
              </Link>
            </Button>
            <Button asChild>
              <Link href="/applications?new=1">
                <Rocket /> Deploy application
              </Link>
            </Button>
          </>
        }
      />

      {error ? <ErrorState error={error} onRetry={() => void refetch()} /> : null}

      {isLoading ? (
        <div className="space-y-5">
          <CardsSkeleton count={4} />
          <div className="grid gap-5 lg:grid-cols-3">
            <div className="h-[340px] rounded-xl border border-border bg-card lg:col-span-2" />
            <div className="h-[340px] rounded-xl border border-border bg-card" />
          </div>
          <TableSkeleton rows={5} cols={4} />
        </div>
      ) : data ? (
        <div className="space-y-5">
          {data.alerts.length > 0 ? (
            <div className="flex flex-col gap-2">
              {data.alerts.slice(0, 2).map((alert) => (
                <Link
                  key={alert.id}
                  href="/monitoring"
                  className={cn(
                    "flex items-start gap-3 rounded-xl border px-4 py-3 text-[13px] transition-colors",
                    alert.severity === "critical" ? "border-destructive/30 bg-destructive/8 hover:bg-destructive/12" : "border-warning/30 bg-warning/8 hover:bg-warning/12",
                  )}
                >
                  {alert.severity === "critical" ? <ShieldAlert className="mt-0.5 size-4 shrink-0 text-destructive" /> : <AlertTriangle className="mt-0.5 size-4 shrink-0 text-warning" />}
                  <span className="min-w-0 flex-1">
                    <span className="font-medium">{alert.title}</span>
                    <span className="ml-2 text-muted-foreground">{alert.message}</span>
                  </span>
                  <span className="shrink-0 text-[11.5px] text-muted-foreground">{timeAgo(alert.last_seen_at)}</span>
                </Link>
              ))}
            </div>
          ) : null}

          {/* KPI row */}
          <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
            <StatCard
              label="Running applications"
              value={
                <span>
                  {data.stats.applications_running}
                  <span className="ml-1 text-[15px] font-medium text-muted-foreground">/ {data.stats.applications_total}</span>
                </span>
              }
              hint={`${data.stats.deployments_today} deployment${data.stats.deployments_today === 1 ? "" : "s"} today${data.stats.deployments_failed_today ? ` · ${data.stats.deployments_failed_today} failed` : ""}`}
              icon={Boxes}
              tone="default"
            />
            <StatCard
              label="Nodes online"
              value={
                <span>
                  {data.stats.nodes_online}
                  <span className="ml-1 text-[15px] font-medium text-muted-foreground">/ {data.stats.nodes_total}</span>
                </span>
              }
              hint={data.stats.nodes_total === 0 ? "Add your first worker node to start deploying" : data.stats.nodes_online === data.stats.nodes_total ? "All worker agents connected" : `${data.stats.nodes_total - data.stats.nodes_online} node(s) need attention`}
              icon={Server}
              tone={data.stats.nodes_total > 0 && data.stats.nodes_online === 0 ? "destructive" : "success"}
            />
            <StatCard
              label="Databases"
              value={
                <span>
                  {data.stats.databases_running}
                  <span className="ml-1 text-[15px] font-medium text-muted-foreground">/ {data.stats.databases_total}</span>
                </span>
              }
              hint={`${data.stats.workers_total} worker${data.stats.workers_total === 1 ? "" : "s"} · ${data.stats.cron_jobs_enabled} cron job${data.stats.cron_jobs_enabled === 1 ? "" : "s"} enabled`}
              icon={Database}
              tone="info"
            />
            <StatCard
              label="Average CPU load"
              value={`${data.usage.cpu_percent.toFixed(1)}%`}
              hint={`${formatMB(data.usage.mem_used_mb)} of ${formatMB(data.usage.mem_total_mb)} memory in use`}
              icon={Activity}
              tone={data.usage.cpu_percent > 90 ? "destructive" : data.usage.cpu_percent > 75 ? "warning" : "default"}
            />
          </div>

          {/* Charts + capacity */}
          <div className="grid gap-5 lg:grid-cols-3">
            <Card className="lg:col-span-2">
              <CardHeader className="flex-row items-start justify-between gap-4">
                <div>
                  <CardTitle className="flex items-center gap-2">
                    <SquareActivity className="size-4 text-primary" /> Cluster resource usage
                  </CardTitle>
                  <CardDescription>CPU and memory utilization across online nodes · last 24 hours</CardDescription>
                </div>
                <Badge variant="outline" className="shrink-0">
                  {data.stats.nodes_online} node{data.stats.nodes_online === 1 ? "" : "s"} reporting
                </Badge>
              </CardHeader>
              <CardContent>
                <ClusterResourceChart series={data.resources.series} range="24h" height={252} />
                <div className="mt-3 flex items-center justify-between">
                  <ChartLegend
                    items={[
                      { label: "CPU %", color: "var(--chart-1)" },
                      { label: "Memory %", color: "var(--chart-2)" },
                    ]}
                  />
                  <span className="text-[11px] text-muted-foreground">15-minute averages</span>
                </div>
              </CardContent>
            </Card>

            <Card>
              <CardHeader>
                <CardTitle>Capacity</CardTitle>
                <CardDescription>Aggregate utilization of connected nodes</CardDescription>
              </CardHeader>
              <CardContent className="space-y-5">
                <UsageBar label="CPU" used={data.usage.cpu_percent} total={100} />
                <UsageBar label="Memory" used={data.usage.mem_used_mb} total={data.usage.mem_total_mb} format="mb" />
                <UsageBar label="Disk" used={data.usage.disk_used_mb} total={data.usage.disk_total_mb} format="mb" />
                <div className="grid grid-cols-2 gap-3 border-t border-border/70 pt-4">
                  <div>
                    <div className="text-[11.5px] text-muted-foreground">vCPU capacity</div>
                    <div className="mt-0.5 text-[17px] font-semibold tabular-nums">{data.stats.cpu_cores_total || "—"}</div>
                  </div>
                  <div>
                    <div className="text-[11.5px] text-muted-foreground">Memory capacity</div>
                    <div className="mt-0.5 text-[17px] font-semibold tabular-nums">{data.stats.memory_total_mb ? formatMB(data.stats.memory_total_mb) : "—"}</div>
                  </div>
                  <div>
                    <div className="text-[11.5px] text-muted-foreground">Domains</div>
                    <div className="mt-0.5 text-[17px] font-semibold tabular-nums">{data.stats.domains_total}</div>
                  </div>
                  <div>
                    <div className="text-[11.5px] text-muted-foreground">Active alerts</div>
                    <div className={cn("mt-0.5 text-[17px] font-semibold tabular-nums", data.stats.active_alerts > 0 && "text-warning")}>{data.stats.active_alerts}</div>
                  </div>
                </div>
              </CardContent>
            </Card>
          </div>

          {/* Nodes + activity */}
          <div className="grid gap-5 lg:grid-cols-3">
            <div className="space-y-5 lg:col-span-2">
              <Card>
                <CardHeader className="flex-row items-center justify-between">
                  <div>
                    <CardTitle>Node health</CardTitle>
                    <CardDescription>Live status of worker nodes in your fleet</CardDescription>
                  </div>
                  <Button variant="ghost" size="sm" asChild>
                    <Link href="/nodes">
                      All nodes <ArrowRight />
                    </Link>
                  </Button>
                </CardHeader>
                <CardContent className="space-y-2.5">
                  {data.nodes.length === 0 ? (
                    <EmptyState
                      icon={Server}
                      title="No worker nodes yet"
                      description="Add a VPS node and run the secure enrollment command to start deploying workloads."
                      action={
                        <Button asChild>
                          <Link href="/nodes?new=1">
                            <Plus /> Add your first node
                          </Link>
                        </Button>
                      }
                      className="py-10"
                    />
                  ) : (
                    data.nodes.map((n) => <NodeHealthRow key={n.id} node={n} />)
                  )}
                </CardContent>
              </Card>

              <Card>
                <CardHeader className="flex-row items-center justify-between">
                  <div>
                    <CardTitle>Recent deployments</CardTitle>
                    <CardDescription>Latest build and release activity</CardDescription>
                  </div>
                  <Button variant="ghost" size="sm" asChild>
                    <Link href="/deployments">
                      View all <ArrowRight />
                    </Link>
                  </Button>
                </CardHeader>
                <CardContent className="px-3 pb-2">
                  {data.recent_deployments.length === 0 ? (
                    <EmptyState
                      icon={Rocket}
                      title="No deployments yet"
                      description="Deploy an application from a Git repository, Docker image, Compose file or a local upload."
                      action={
                        <Button asChild>
                          <Link href="/applications?new=1">
                            <Rocket /> Deploy application
                          </Link>
                        </Button>
                      }
                      className="border-0 bg-transparent py-10"
                    />
                  ) : (
                    <table className="w-full text-left text-[13px]">
                      <thead>
                        <tr className="text-[11px] uppercase tracking-wider text-muted-foreground">
                          <th className="pb-2 pl-2 pr-3 font-medium">Application</th>
                          <th className="px-3 pb-2 font-medium">Status</th>
                          <th className="hidden px-3 pb-2 font-medium md:table-cell">Trigger</th>
                          <th className="hidden px-3 pb-2 font-medium lg:table-cell">Node</th>
                          <th className="hidden px-3 pb-2 text-right font-medium sm:table-cell">Duration</th>
                          <th className="pb-2 pl-3 pr-2 text-right font-medium">When</th>
                        </tr>
                      </thead>
                      <tbody>
                        {data.recent_deployments.map((d) => (
                          <DeploymentRow key={d.id} d={d} />
                        ))}
                      </tbody>
                    </table>
                  )}
                </CardContent>
              </Card>
            </div>

            <div className="space-y-5">
              <Card>
                <CardHeader className="flex-row items-center justify-between">
                  <div>
                    <CardTitle>Recent activity</CardTitle>
                    <CardDescription>Administrator and system actions</CardDescription>
                  </div>
                  <Button variant="ghost" size="sm" asChild>
                    <Link href="/activity">
                      All <ArrowRight />
                    </Link>
                  </Button>
                </CardHeader>
                <CardContent>
                  {data.recent_activity.length === 0 ? (
                    <p className="py-6 text-center text-[13px] text-muted-foreground">No activity recorded yet.</p>
                  ) : (
                    <ol className="relative space-y-3.5 before:absolute before:bottom-2 before:left-[5px] before:top-2 before:w-px before:bg-border">
                      {data.recent_activity.map((a) => {
                        const tone = actionTone(a.action);
                        return (
                          <li key={a.id} className="relative flex gap-3 pl-5">
                            <span
                              className={cn(
                                "absolute left-0 top-1.5 size-[11px] rounded-full border-2 border-card",
                                tone === "success" ? "bg-success" : tone === "destructive" ? "bg-destructive" : tone === "info" ? "bg-info" : "bg-primary",
                              )}
                            />
                            <div className="min-w-0 flex-1">
                              <div className="text-[12.5px] font-medium leading-5">{humanAction(a.action)}</div>
                              <div className="mt-0.5 flex items-center gap-1.5 text-[11.5px] text-muted-foreground">
                                <span className="truncate">{a.actor_label}</span>
                                <span>·</span>
                                <span className="shrink-0">{timeAgo(a.ts)}</span>
                              </div>
                            </div>
                          </li>
                        );
                      })}
                    </ol>
                  )}
                </CardContent>
              </Card>

              <Card>
                <CardHeader className="flex-row items-center justify-between">
                  <div>
                    <CardTitle>Active alerts</CardTitle>
                    <CardDescription>Conditions needing attention</CardDescription>
                  </div>
                  <Button variant="ghost" size="sm" asChild>
                    <Link href="/monitoring">
                      Monitor <ArrowUpRight />
                    </Link>
                  </Button>
                </CardHeader>
                <CardContent>
                  {data.alerts.length === 0 ? (
                    <div className="flex items-center gap-3 rounded-lg border border-success/20 bg-success/8 px-3.5 py-3">
                      <span className="flex size-8 items-center justify-center rounded-lg bg-success/15 text-success">
                        <ArrowUpRight className="size-4" />
                      </span>
                      <div>
                        <div className="text-[13px] font-medium">Everything looks healthy</div>
                        <div className="text-[11.5px] text-muted-foreground">No active alerts across your fleet.</div>
                      </div>
                    </div>
                  ) : (
                    <ul className="space-y-2.5">
                      {data.alerts.map((a) => (
                        <li key={a.id} className="flex items-start gap-2.5 rounded-lg border border-border/70 px-3 py-2.5">
                          <span className={cn("mt-1 size-2 shrink-0 rounded-full", a.severity === "critical" ? "bg-destructive" : "bg-warning")} />
                          <div className="min-w-0 flex-1">
                            <div className="text-[12.5px] font-medium leading-5">{a.title}</div>
                            <div className="mt-0.5 text-[11.5px] text-muted-foreground">{timeAgo(a.last_seen_at)}</div>
                          </div>
                        </li>
                      ))}
                    </ul>
                  )}
                </CardContent>
              </Card>
            </div>
          </div>
        </div>
      ) : null}
    </div>
  );
}

export { pct, statusTone };

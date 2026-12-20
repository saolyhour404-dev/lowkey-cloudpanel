"use client";

import * as React from "react";
import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Ban, Boxes, Container as ContainerIcon, Play, RefreshCw, Trash2 } from "lucide-react";
import { toast } from "sonner";
import { Alert, AlertDescription, AlertTitle, Badge, Button, Card, Select, SelectContent, SelectItem, SelectTrigger, SelectValue, cn, formatMB } from "@lowkey/ui";
import type { ContainerStat, NodeListItem } from "@lowkey/types";
import { EmptyState, ErrorState, PageHeader, StatCard, StatusBadge, TableSkeleton } from "@/components/shared";
import { apiGet, apiPost, errorMessage, qs } from "@/lib/api";

interface ContainerRow {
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

function DockerContent() {
  const params = useSearchParams();
  const qc = useQueryClient();
  const { data: me } = useQuery({ queryKey: ["me"], queryFn: () => apiGet<{ permissions: string[] }>("/auth/me"), staleTime: 30_000 });
  const can = (p: string) => (me?.permissions ?? []).includes(p);
  const { data: nodesData, isLoading: nodesLoading } = useQuery({ queryKey: ["nodes"], queryFn: () => apiGet<{ nodes: NodeListItem[] }>("/nodes") });
  const nodes = nodesData?.nodes ?? [];
  const [nodeId, setNodeId] = React.useState(params.get("node") ?? "");

  React.useEffect(() => {
    const list = nodesData?.nodes ?? [];
    if (!nodeId && list.length > 0) {
      const preferred = list.find((n) => n.connected) ?? list[0];
      setNodeId(preferred.id);
    }
  }, [nodesData, nodeId]);

  const { data, isLoading, error, refetch, isFetching } = useQuery({
    queryKey: ["containers", nodeId],
    queryFn: () => apiGet<{ containers: ContainerRow[]; offline: boolean }>(`/containers${qs({ node_id: nodeId })}`),
    enabled: !!nodeId,
    refetchInterval: 8000,
  });
  const containers = data?.containers ?? [];
  const running = containers.filter((c) => c.state === "running").map((c) => c.container_name);
  const { data: statsData } = useQuery({
    queryKey: ["containers", nodeId, "stats", running.join(",")],
    queryFn: () => apiPost<ContainerStat[]>("/containers/stats", { node_id: nodeId, containers: running }),
    enabled: !!nodeId && running.length > 0 && !data?.offline,
    refetchInterval: 8000,
  });
  const statsByName = React.useMemo(() => {
    const map: Record<string, ContainerStat> = {};
    for (const s of statsData ?? []) map[s.container] = s;
    return map;
  }, [statsData]);

  const actionMut = useMutation({
    mutationFn: ({ container, action }: { container: string; action: string }) => apiPost(`/containers/${nodeId}/${encodeURIComponent(container)}/actions/${action}`),
    onSuccess: (_r, v) => {
      toast.success(`Container ${v.action === "remove" ? "removed" : v.action + "ed"}`);
      void qc.invalidateQueries({ queryKey: ["containers", nodeId] });
      void refetch();
    },
    onError: (e) => toast.error(errorMessage(e)),
  });

  const selectedNode = nodes.find((n) => n.id === nodeId);

  return (
    <div className="lk-enter">
      <PageHeader
        title="Docker"
        description="Inspect and control containers running on your worker nodes. Containers created by the platform carry ownership labels; use the Nodes page for full lifecycle management."
        actions={
          <>
            <Select value={nodeId || undefined} onValueChange={setNodeId}>
              <SelectTrigger className="w-52">
                <SelectValue placeholder={nodesLoading ? "Loading nodes…" : "Select a node"} />
              </SelectTrigger>
              <SelectContent>
                {nodes.map((n) => (
                  <SelectItem key={n.id} value={n.id}>
                    {n.name} · {n.status}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
            <Button variant="outline" size="sm" onClick={() => void refetch()} loading={isFetching} disabled={!nodeId}>
              <RefreshCw /> Refresh
            </Button>
          </>
        }
      />

      {nodes.length === 0 && !nodesLoading ? (
        <EmptyState icon={ContainerIcon} title="No nodes connected" description="Add a worker node to manage Docker containers." action={<Button asChild><Link href="/nodes?new=1">Add node</Link></Button>} />
      ) : (
        <div className="space-y-5">
          {data?.offline ? (
            <Alert variant="warning">
              <div>
                <AlertTitle>Node agent offline</AlertTitle>
                <AlertDescription>Showing the last known container snapshot for {selectedNode?.name}. Container actions are unavailable until the agent reconnects.</AlertDescription>
              </div>
            </Alert>
          ) : null}

          <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
            <StatCard label="Containers" value={containers.length} hint={`on ${selectedNode?.name ?? "node"}`} icon={ContainerIcon} />
            <StatCard label="Running" value={containers.filter((c) => c.state === "running").length} hint="currently active" icon={Play} tone="success" />
            <StatCard label="Stopped / exited" value={containers.filter((c) => c.state !== "running").length} hint="stopped containers keep their data" icon={Ban} tone="warning" />
            <StatCard label="Managed by platform" value={containers.filter((c) => c.kind !== "other").length} hint="applications, databases, workers, proxy" icon={Boxes} tone="info" />
          </div>

          <Card>
            <div className="flex items-center justify-between border-b border-border/70 p-4">
              <div>
                <div className="text-[14px] font-semibold">Containers</div>
                <div className="text-[12.5px] text-muted-foreground">CPU and memory update every 8 seconds while the agent is online</div>
              </div>
            </div>
            {error ? (
              <div className="p-4">
                <ErrorState error={error} onRetry={() => void refetch()} />
              </div>
            ) : isLoading || !nodeId ? (
              <div className="p-4">
                <TableSkeleton rows={5} cols={5} />
              </div>
            ) : containers.length === 0 ? (
              <EmptyState icon={ContainerIcon} title="No containers on this node" description="Deploy an application or database to this node to see containers here." className="m-4 border-0" />
            ) : (
              <div className="overflow-x-auto">
                <table className="w-full text-left text-[13px]">
                  <thead>
                    <tr className="border-b border-border/70 text-[11px] uppercase tracking-wider text-muted-foreground">
                      <th className="px-4 py-2.5 font-medium">Container</th>
                      <th className="hidden px-3 py-2.5 font-medium lg:table-cell">Image</th>
                      <th className="px-3 py-2.5 font-medium">State</th>
                      <th className="hidden px-3 py-2.5 text-right font-medium md:table-cell">CPU</th>
                      <th className="hidden px-3 py-2.5 text-right font-medium md:table-cell">Memory</th>
                      <th className="hidden px-3 py-2.5 font-medium xl:table-cell">Ports</th>
                      <th className="px-4 py-2.5 text-right font-medium">Actions</th>
                    </tr>
                  </thead>
                  <tbody>
                    {containers.map((c) => {
                      const s = statsByName[c.container_name];
                      return (
                        <tr key={c.docker_id} className="border-b border-border/50 last:border-0 hover:bg-muted/30">
                          <td className="px-4 py-2.5">
                            <div className="flex items-center gap-2">
                              <span className="truncate font-mono text-[12px] font-medium">{c.container_name}</span>
                              <Badge variant={c.kind === "proxy" ? "info" : c.kind === "database" ? "secondary" : c.kind === "app" ? "default" : "outline"}>{c.kind}</Badge>
                            </div>
                            <div className="mt-0.5 flex items-center gap-2 text-[11px] text-muted-foreground">
                              <span className="font-mono">{c.docker_id.slice(0, 12)}</span>
                              {c.application_id ? (
                                <Link href={`/applications/${c.application_id}`} className="text-primary hover:underline">
                                  open app
                                </Link>
                              ) : null}
                              {c.database_id ? (
                                <Link href={`/databases/${c.database_id}`} className="text-primary hover:underline">
                                  open database
                                </Link>
                              ) : null}
                            </div>
                          </td>
                          <td className="hidden max-w-[220px] px-3 py-2.5 lg:table-cell">
                            <span className="block truncate font-mono text-[11.5px] text-muted-foreground">{c.image}</span>
                          </td>
                          <td className="px-3 py-2.5">
                            <StatusBadge status={c.state} />
                            <div className="mt-0.5 max-w-[160px] truncate text-[11px] text-muted-foreground">{c.status}</div>
                          </td>
                          <td className="hidden px-3 py-2.5 text-right font-mono text-[11.5px] tabular-nums md:table-cell">
                            {s && c.state === "running" ? <span className={cn(s.cpu_percent > 80 && "text-destructive")}>{s.cpu_percent.toFixed(1)}%</span> : <span className="text-muted-foreground">—</span>}
                          </td>
                          <td className="hidden px-3 py-2.5 text-right font-mono text-[11.5px] tabular-nums md:table-cell">
                            {s && c.state === "running" ? `${formatMB(s.mem_used_mb)} / ${formatMB(s.mem_limit_mb)}` : <span className="text-muted-foreground">—</span>}
                          </td>
                          <td className="hidden max-w-[200px] px-3 py-2.5 xl:table-cell">
                            <span className="block truncate font-mono text-[11px] text-muted-foreground">
                              {(c.ports ?? []).map((p) => `${p.host_ip ?? "0.0.0.0"}:${p.host_port ?? "-"}→${p.container_port}`).join(", ") || "—"}
                            </span>
                          </td>
                          <td className="px-4 py-2.5">
                            {c.kind === "proxy" ? (
                              <span className="block text-right text-[11.5px] text-muted-foreground">managed by platform</span>
                            ) : (
                              <div className="flex justify-end gap-1">
                                <Button variant="ghost" size="icon-sm" title="Start" disabled={!can("operate") || data?.offline || c.state === "running"} onClick={() => actionMut.mutate({ container: c.container_name, action: "start" })}>
                                  <Play />
                                </Button>
                                <Button variant="ghost" size="icon-sm" title="Restart" disabled={!can("operate") || data?.offline} onClick={() => actionMut.mutate({ container: c.container_name, action: "restart" })}>
                                  <RefreshCw />
                                </Button>
                                <Button variant="ghost" size="icon-sm" title="Stop" disabled={!can("operate") || data?.offline || c.state !== "running"} onClick={() => actionMut.mutate({ container: c.container_name, action: "stop" })}>
                                  <Ban />
                                </Button>
                                <Button
                                  variant="ghost"
                                  size="icon-sm"
                                  title="Remove"
                                  className="hover:text-destructive"
                                  disabled={!can("operate") || data?.offline}
                                  onClick={() => {
                                    if (confirm(`Remove container ${c.container_name}? Platform records are not updated automatically.`)) actionMut.mutate({ container: c.container_name, action: "remove" });
                                  }}
                                >
                                  <Trash2 />
                                </Button>
                              </div>
                            )}
                          </td>
                        </tr>
                      );
                    })}
                  </tbody>
                </table>
              </div>
            )}
          </Card>
        </div>
      )}
    </div>
  );
}

export default function DockerPage() {
  return (
    <React.Suspense fallback={null}>
      <DockerContent />
    </React.Suspense>
  );
}

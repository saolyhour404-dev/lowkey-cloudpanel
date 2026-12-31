"use client";

import * as React from "react";
import Link from "next/link";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowDownToLine, ChevronLeft, ChevronRight, GitCommitHorizontal, RefreshCw, Rocket, RotateCcw, Square, XCircle } from "lucide-react";
import { toast } from "sonner";
import {
  Badge,
  Button,
  Card,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  Sheet,
  SheetContent,
  SheetDescription,
  SheetTitle,
  cn,
  formatDate,
  formatDuration,
  timeAgo,
} from "@lowkey/ui";
import type { Deployment, DeploymentDetail } from "@lowkey/types";
import { ConfirmDialog, EmptyState, ErrorState, RelativeTime, StatusBadge, TableSkeleton } from "@/components/shared";
import { RuntimeIcon } from "@/components/runtime-icon";
import { apiGet, apiPost, errorMessage, qs } from "@/lib/api";
import { triggerLabel } from "@/lib/format";
import { useTopic } from "@/lib/realtime";

const PAGE_SIZE = 15;

function DeploymentLogs({ dep, detail, onChanged }: { dep: Deployment; detail: DeploymentDetail | undefined; onChanged: () => void }) {
  const [text, setText] = React.useState(detail?.logs ?? "");
  const [progress, setProgress] = React.useState<{ phase: string; message: string; percent: number } | null>(null);
  const scrollRef = React.useRef<HTMLDivElement>(null);
  const [autoScroll, setAutoScroll] = React.useState(true);
  const active = ["queued", "building", "deploying"].includes(dep.status);

  // Reset buffered text when switching deployments or when the server log grows.
  React.useEffect(() => {
    setText((prev) => {
      const server = detail?.logs ?? "";
      if (server.length >= prev.length) return server;
      return prev;
    });
  }, [detail?.logs]);

  React.useEffect(() => {
    setProgress(null);
  }, [dep.id]);

  React.useEffect(() => {
    if (!active) setProgress(null);
  }, [active]);

  useTopic(`deployment:${dep.id}`, (event, data) => {
    const d = data as { line?: string; status?: string; phase?: string; message?: string; percent?: number } | undefined;
    if (event === "log" && d?.line) {
      setText((prev) => (prev + d.line!).slice(-500_000));
    }
    if (event === "progress" && d) {
      setProgress((prev) => ({
        phase: d.phase ?? "",
        message: d.message ?? "",
        percent: d.percent && d.percent > 0 ? d.percent : (prev?.percent ?? 0),
      }));
    }
    if (event === "status" || event === "queued") onChanged();
  });

  React.useEffect(() => {
    if (autoScroll && scrollRef.current) scrollRef.current.scrollTop = scrollRef.current.scrollHeight;
  }, [text, autoScroll]);

  const lines = React.useMemo(() => text.split(/\r?\n/), [text]);
  const download = () => {
    const blob = new Blob([text], { type: "text/plain;charset=utf-8" });
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = `deployment-${dep.id}.log`;
    a.click();
    URL.revokeObjectURL(url);
  };

  return (
    <div className="overflow-hidden rounded-xl border border-border bg-[#0a0b0e]">
      <div className="flex items-center gap-2 border-b border-white/8 bg-white/[0.03] px-3 py-2">
        <span className="inline-flex items-center gap-1.5 rounded-md bg-white/[0.05] px-2 py-1 text-[11px] font-medium text-zinc-300">
          <span className={cn("size-1.5 rounded-full", active ? "bg-warning animate-pulse" : dep.status === "running" ? "bg-success" : dep.status === "failed" ? "bg-destructive" : "bg-zinc-500")} />
          {active ? (
            <>
              Streaming build output
              {progress?.phase ? <span className="text-zinc-500">· {progress.phase}</span> : null}
              {progress && progress.percent > 0 ? <span className="font-mono text-zinc-400">{progress.percent}%</span> : null}
            </>
          ) : (
            "Build & deployment log"
          )}
        </span>
        <div className="ml-auto flex gap-1">
          <Button variant="ghost" size="icon-sm" className="text-zinc-400 hover:bg-white/10 hover:text-zinc-100" onClick={() => setText(detail?.logs ?? "")} aria-label="Reload log snapshot" title="Reload log snapshot">
            <RefreshCw />
          </Button>
          <Button variant="ghost" size="icon-sm" className="text-zinc-400 hover:bg-white/10 hover:text-zinc-100" onClick={download} aria-label="Download log">
            <ArrowDownToLine />
          </Button>
        </div>
      </div>
      {active && progress && progress.percent > 0 ? (
        <div className="h-0.5 w-full bg-white/[0.04]">
          <div className="h-full bg-warning transition-all duration-500" style={{ width: `${Math.min(100, Math.max(0, progress.percent))}%` }} />
        </div>
      ) : null}
      <div
        ref={scrollRef}
        onScroll={(e) => {
          const el = e.currentTarget;
          setAutoScroll(el.scrollHeight - el.scrollTop - el.clientHeight < 40);
        }}
        className="h-[380px] overflow-auto px-4 py-3 font-mono text-[12px] leading-[1.65]"
      >
        {text ? (
          lines.map((line, i) => (
            <div
              key={i}
              className={cn(
                "whitespace-pre-wrap break-words text-zinc-300",
                /\b(error|failed|fatal|panic)\b/i.test(line) && "text-red-300",
                /^\[(warning|warn)\]|\bwarn(ing)?\b/i.test(line) && "text-amber-300",
                /^\[(build|deploy|health|source|detect|prepare|cleanup)\]/.test(line) && "text-violet-300",
                line.startsWith("==>") && "font-semibold text-zinc-100",
              )}
            >
              {line || "\u00A0"}
            </div>
          ))
        ) : (
          <div className="flex h-full items-center justify-center text-zinc-500">{active ? "Waiting for build output…" : "No logs recorded for this deployment."}</div>
        )}
      </div>
    </div>
  );
}

export function DeploymentsTable({
  applicationId,
  projectId,
  nodeId,
  limit = PAGE_SIZE,
  showRefresh = true,
  initialOpenId,
}: {
  applicationId?: string;
  projectId?: string;
  nodeId?: string;
  limit?: number;
  showRefresh?: boolean;
  initialOpenId?: string | null;
}) {
  const qc = useQueryClient();
  const [status, setStatus] = React.useState("all");
  const [offset, setOffset] = React.useState(0);
  const [selectedId, setSelectedId] = React.useState<string | null>(initialOpenId ?? null);
  const [rollbackTarget, setRollbackTarget] = React.useState<Deployment | null>(null);

  const { data, isLoading, error, refetch, isFetching } = useQuery({
    queryKey: ["deployments", { applicationId, projectId, nodeId, status, offset, limit }],
    queryFn: () =>
      apiGet<{ items: Deployment[]; total: number }>(
        `/deployments${qs({ application_id: applicationId, project_id: projectId, node_id: nodeId, status: status === "all" ? "" : status, limit, offset })}`,
      ),
    refetchInterval: (query) => {
      const items = (query.state.data as { items?: Deployment[] } | undefined)?.items ?? [];
      return items.some((d) => ["queued", "building", "deploying"].includes(d.status)) ? 2500 : false;
    },
  });

  const { data: detail } = useQuery({
    queryKey: ["deployments", selectedId],
    queryFn: () => apiGet<DeploymentDetail>(`/deployments/${selectedId}`),
    enabled: !!selectedId,
    refetchInterval: (query) => {
      const d = query.state.data as DeploymentDetail | undefined;
      return d && ["queued", "building", "deploying"].includes(d.deployment.status) ? 2500 : false;
    },
  });
  const selected = detail?.deployment;

  // Refresh the list whenever a deployment event arrives over the realtime channel.
  useTopic("deployments", () => {
    void qc.invalidateQueries({ queryKey: ["deployments"] });
  });

  const invalidateAll = () => {
    void qc.invalidateQueries({ queryKey: ["deployments"] });
    void qc.invalidateQueries({ queryKey: ["applications"] });
    void qc.invalidateQueries({ queryKey: ["dashboard"] });
    if (selectedId) void qc.invalidateQueries({ queryKey: ["deployments", selectedId] });
  };

  const cancelMut = useMutation({
    mutationFn: (id: string) => apiPost(`/deployments/${id}/cancel`),
    onSuccess: () => {
      toast.success("Deployment cancelled");
      invalidateAll();
    },
    onError: (e) => toast.error(errorMessage(e)),
  });
  const rollbackMut = useMutation({
    mutationFn: (id: string) => apiPost<{ deployment: Deployment }>(`/deployments/${id}/rollback`),
    onSuccess: (res) => {
      toast.success("Rollback deployment queued", { description: `Deployment ${res.deployment.id.slice(0, 8)} is rolling back.` });
      setRollbackTarget(null);
      invalidateAll();
      setSelectedId(res.deployment.id);
    },
    onError: (e) => {
      toast.error(errorMessage(e));
      setRollbackTarget(null);
    },
  });

  const items = data?.items ?? [];
  const total = data?.total ?? 0;

  return (
    <>
      <Card>
        <div className="flex flex-col gap-3 border-b border-border/70 p-4 sm:flex-row sm:items-center">
          <Select value={status} onValueChange={(v) => { setStatus(v); setOffset(0); }}>
            <SelectTrigger className="w-full sm:w-44">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="all">All statuses</SelectItem>
              <SelectItem value="running">Running</SelectItem>
              <SelectItem value="deploying">Deploying</SelectItem>
              <SelectItem value="building">Building</SelectItem>
              <SelectItem value="queued">Queued</SelectItem>
              <SelectItem value="failed">Failed</SelectItem>
              <SelectItem value="cancelled">Cancelled</SelectItem>
            </SelectContent>
          </Select>
          <div className="ml-auto flex items-center gap-2">
            <span className="text-[12px] text-muted-foreground">{total} deployment{total === 1 ? "" : "s"}</span>
            {showRefresh ? (
              <Button variant="outline" size="sm" onClick={() => void refetch()} loading={isFetching}>
                <RefreshCw /> Refresh
              </Button>
            ) : null}
          </div>
        </div>

        {error ? (
          <div className="p-4">
            <ErrorState error={error} onRetry={() => void refetch()} />
          </div>
        ) : isLoading ? (
          <div className="p-4">
            <TableSkeleton rows={5} cols={4} />
          </div>
        ) : items.length === 0 ? (
          <EmptyState icon={Rocket} title="No deployments yet" description="Deploy an application to see build and release history here." className="m-4 border-0" />
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full text-left text-[13px]">
              <thead>
                <tr className="border-b border-border/70 text-[11px] uppercase tracking-wider text-muted-foreground">
                  {!applicationId ? <th className="px-4 py-2.5 font-medium">Application</th> : null}
                  <th className="px-3 py-2.5 font-medium">Status</th>
                  <th className="hidden px-3 py-2.5 font-medium md:table-cell">Trigger</th>
                  <th className="hidden px-3 py-2.5 font-medium xl:table-cell">Image / commit</th>
                  <th className="hidden px-3 py-2.5 font-medium lg:table-cell">Node</th>
                  <th className="hidden px-3 py-2.5 text-right font-medium sm:table-cell">Duration</th>
                  <th className="px-4 py-2.5 text-right font-medium">Started</th>
                </tr>
              </thead>
              <tbody>
                {items.map((d) => {
                  const active = ["queued", "building", "deploying"].includes(d.status);
                  return (
                    <tr key={d.id} className="cursor-pointer border-b border-border/50 transition-colors last:border-0 hover:bg-muted/30" onClick={() => setSelectedId(d.id)}>
                      <td className="px-4 py-2.5">
                        {applicationId ? (
                          <div className="flex items-center gap-2">
                            <span className="font-mono text-[11.5px] text-muted-foreground">{d.id.slice(0, 8)}</span>
                            {d.rollback_of ? <Badge variant="outline">rollback</Badge> : null}
                          </div>
                        ) : (
                          <>
                            <Link href={`/applications/${d.application_id}`} className="font-medium hover:text-primary hover:underline underline-offset-4" onClick={(e) => e.stopPropagation()}>
                              {d.application_name ?? "Application"}
                            </Link>
                            <div className="mt-0.5 text-[11.5px] text-muted-foreground">
                              {d.project_name}
                              {d.rollback_of ? " · rollback" : ""}
                            </div>
                          </>
                        )}
                      </td>
                      <td className="px-3 py-2.5">
                        <StatusBadge status={d.status} pulse={active} />
                      </td>
                      <td className="hidden px-3 py-2.5 text-muted-foreground md:table-cell">
                        <span className="inline-flex items-center gap-1.5">
                          <GitCommitHorizontal className="size-3.5" />
                          {triggerLabel(d.trigger)}
                        </span>
                      </td>
                      <td className="hidden max-w-[260px] px-3 py-2.5 xl:table-cell">
                        <div className="truncate font-mono text-[11.5px] text-muted-foreground">{d.image_ref ?? "—"}</div>
                        {d.commit_sha ? <div className="truncate text-[11.5px] text-muted-foreground">{d.commit_sha.slice(0, 7)} · {d.commit_message ?? ""}</div> : null}
                      </td>
                      <td className="hidden px-3 py-2.5 text-muted-foreground lg:table-cell">{d.node_name ?? "—"}</td>
                      <td className="hidden px-3 py-2.5 text-right font-mono text-[11.5px] text-muted-foreground sm:table-cell">{formatDuration(d.duration_ms)}</td>
                      <td className="px-4 py-2.5 text-right text-[12px] text-muted-foreground">
                        <RelativeTime value={d.created_at} />
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}

        {total > limit ? (
          <div className="flex items-center justify-between border-t border-border/70 px-4 py-3 text-[12.5px] text-muted-foreground">
            <span>
              Showing {offset + 1}–{Math.min(offset + limit, total)} of {total}
            </span>
            <div className="flex gap-2">
              <Button variant="outline" size="sm" disabled={offset === 0} onClick={() => setOffset(Math.max(0, offset - limit))}>
                <ChevronLeft /> Previous
              </Button>
              <Button variant="outline" size="sm" disabled={offset + limit >= total} onClick={() => setOffset(offset + limit)}>
                Next <ChevronRight />
              </Button>
            </div>
          </div>
        ) : null}
      </Card>

      <Sheet open={!!selectedId} onOpenChange={(o) => !o && setSelectedId(null)}>
        <SheetContent className="max-w-3xl gap-4 p-0">
          <div className="space-y-1 border-b border-border/70 px-6 pb-4 pt-5 pr-12">
            <SheetTitle className="flex flex-wrap items-center gap-2 text-[16px]">
              Deployment <span className="font-mono text-[13px] text-muted-foreground">{selectedId?.slice(0, 8)}</span>
              {selected ? <StatusBadge status={selected.status} pulse={["queued", "building", "deploying"].includes(selected.status)} /> : null}
            </SheetTitle>
            <SheetDescription>
              {selected ? (
                <>
                  {selected.application_name ? `${selected.application_name} · ` : ""}
                  {triggerLabel(selected.trigger)} · started {timeAgo(selected.created_at)} · {formatDuration(selected.duration_ms)}
                </>
              ) : (
                "Loading deployment…"
              )}
            </SheetDescription>
          </div>
          {selected ? (
            <div className="flex-1 space-y-4 overflow-y-auto px-6 pb-6">
              {selected.error ? (
                <div className="rounded-lg border border-destructive/30 bg-destructive/8 px-3.5 py-3 text-[13px]">
                  <div className="font-medium text-destructive">Deployment failed</div>
                  <div className="mt-1 break-words text-muted-foreground">{selected.error}</div>
                </div>
              ) : null}
              <div className="grid grid-cols-2 gap-3 text-[12.5px] sm:grid-cols-3">
                <div className="rounded-lg border border-border bg-background/40 p-3">
                  <div className="text-[10.5px] uppercase tracking-wider text-muted-foreground">Image</div>
                  <div className="mt-1 break-all font-mono text-[11.5px]">{selected.image_ref ?? "—"}</div>
                </div>
                <div className="rounded-lg border border-border bg-background/40 p-3">
                  <div className="text-[10.5px] uppercase tracking-wider text-muted-foreground">Build method</div>
                  <div className="mt-1">{selected.build_method_used ?? "—"}</div>
                </div>
                <div className="rounded-lg border border-border bg-background/40 p-3">
                  <div className="text-[10.5px] uppercase tracking-wider text-muted-foreground">Runtime</div>
                  <div className="mt-1 flex items-center gap-1.5">
                    <RuntimeIcon text={selected.runtime_detected} size={12} />
                    <span className="truncate">{selected.runtime_detected ?? "—"}</span>
                  </div>
                </div>
                <div className="rounded-lg border border-border bg-background/40 p-3">
                  <div className="text-[10.5px] uppercase tracking-wider text-muted-foreground">Node</div>
                  <div className="mt-1">{selected.node_name ?? "—"}</div>
                </div>
                <div className="rounded-lg border border-border bg-background/40 p-3">
                  <div className="text-[10.5px] uppercase tracking-wider text-muted-foreground">Commit</div>
                  <div className="mt-1 truncate font-mono text-[11.5px]">{selected.commit_sha ? selected.commit_sha.slice(0, 12) : "—"}</div>
                </div>
                <div className="rounded-lg border border-border bg-background/40 p-3">
                  <div className="text-[10.5px] uppercase tracking-wider text-muted-foreground">Finished</div>
                  <div className="mt-1">{selected.finished_at ? formatDate(selected.finished_at) : "—"}</div>
                </div>
              </div>

              <div className="flex flex-wrap gap-2">
                {["queued", "building", "deploying"].includes(selected.status) ? (
                  <Button variant="outline" size="sm" onClick={() => cancelMut.mutate(selected.id)} loading={cancelMut.isPending}>
                    <XCircle /> Cancel deployment
                  </Button>
                ) : null}
                {selected.status === "running" && selected.image_ref && selected.application_id ? (
                  <Button variant="outline" size="sm" onClick={() => setRollbackTarget(selected)}>
                    <RotateCcw /> Roll back to this version
                  </Button>
                ) : null}
                {selected.status === "failed" && selected.application_id ? (
                  <Button variant="outline" size="sm" asChild>
                    <Link href={`/applications/${selected.application_id}`}>Open application</Link>
                  </Button>
                ) : null}
              </div>

              <DeploymentLogs dep={selected} detail={detail} onChanged={invalidateAll} />
            </div>
          ) : null}
        </SheetContent>
      </Sheet>

      <ConfirmDialog
        open={!!rollbackTarget}
        onOpenChange={(o) => !o && setRollbackTarget(null)}
        title="Roll back to this deployment?"
        description={
          rollbackTarget ? (
            <>
              A new deployment will reuse the image <code className="font-mono text-[12px]">{rollbackTarget.image_ref}</code> from {formatDate(rollbackTarget.created_at)}. The current containers stay online until the rollback is healthy.
            </>
          ) : null
        }
        confirmLabel="Start rollback"
        onConfirm={() => rollbackTarget && rollbackMutation(rollbackTarget.id)}
        loading={rollbackMut.isPending}
      />
    </>
  );

  function rollbackMutation(id: string) {
    rollbackMut.mutate(id);
  }
}

export { Square };

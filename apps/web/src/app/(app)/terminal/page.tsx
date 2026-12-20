"use client";

import * as React from "react";
import Link from "next/link";
import { useQuery } from "@tanstack/react-query";
import { Lock, Server, SquareTerminal } from "lucide-react";
import { Alert, AlertDescription, AlertTitle, Badge, Button, Card, CardContent, CardDescription, CardHeader, CardTitle, Select, SelectContent, SelectItem, SelectTrigger, SelectValue, cn } from "@lowkey/ui";
import type { ContainerRow, NodeListItem } from "@lowkey/types";
import { EmptyState, ErrorState, PageHeader, StatusBadge } from "@/components/shared";
import { TerminalSession } from "@/components/terminal";
import { apiGet, qs } from "@/lib/api";

export default function TerminalPage() {
  const [nodeId, setNodeId] = React.useState("");
  const [container, setContainer] = React.useState("");

  const { data: me } = useQuery({ queryKey: ["me"], queryFn: () => apiGet<{ permissions: string[] }>("/auth/me"), staleTime: 30_000 });
  const canOperate = (me?.permissions ?? []).includes("operate");

  const { data: nodesData, isLoading: nodesLoading } = useQuery({ queryKey: ["nodes"], queryFn: () => apiGet<{ nodes: NodeListItem[] }>("/nodes") });
  const nodes = (nodesData?.nodes ?? []).filter((n) => n.connected);

  React.useEffect(() => {
    if (!nodeId && nodes.length > 0) setNodeId(nodes[0].id);
  }, [nodes, nodeId]);

  const { data, isLoading, error, refetch } = useQuery({
    queryKey: ["containers", nodeId, "terminal"],
    queryFn: () => apiGet<{ containers: ContainerRow[]; offline: boolean }>(`/containers${qs({ node_id: nodeId })}`),
    enabled: !!nodeId,
  });
  const containers = (data?.containers ?? []).filter((c) => c.kind !== "proxy");
  const selected = containers.find((c) => c.container_name === container) ?? null;

  React.useEffect(() => {
    setContainer("");
  }, [nodeId]);

  return (
    <div className="lk-enter">
      <PageHeader
        title="Terminal"
        description="Open an interactive shell inside any container running on a worker node. Sessions are bridged over the agent's mutual-TLS channel and every session start and end is recorded in the audit log."
      />

      <Alert className="mb-5">
        <div>
          <AlertTitle className="flex items-center gap-1.5">
            <Lock className="size-4 text-primary" /> Controlled access
          </AlertTitle>
          <AlertDescription>
            The terminal requires the <code className="rounded bg-muted px-1 font-mono text-[11.5px]">operate</code> permission. Commands run inside the selected container with its own user and filesystem — changes to containers are not tracked by the platform, and the terminal is intended for diagnostics.
          </AlertDescription>
        </div>
      </Alert>

      {!canOperate ? (
        <EmptyState icon={Lock} title="Your role cannot open terminals" description="Ask an owner or administrator to grant you an operator role if you need interactive container access." />
      ) : nodes.length === 0 && !nodesLoading ? (
        <EmptyState
          icon={Server}
          title="No connected nodes"
          description="A node with a connected agent is required to open a container terminal. Add or re-enroll a node first."
          action={
            <Button asChild>
              <Link href="/nodes">Open nodes</Link>
            </Button>
          }
        />
      ) : (
        <div className="grid gap-5 xl:grid-cols-[300px_minmax(0,1fr)]">
          <Card className="h-fit">
            <CardHeader>
              <CardTitle className="flex items-center gap-2 text-[14px]">
                <SquareTerminal className="size-4 text-primary" /> Target container
              </CardTitle>
              <CardDescription>Pick a node, then a running container</CardDescription>
            </CardHeader>
            <CardContent className="space-y-4">
              <div className="space-y-1.5">
                <label className="text-[12px] font-medium text-muted-foreground" htmlFor="term-node">
                  Node
                </label>
                <Select value={nodeId || undefined} onValueChange={setNodeId}>
                  <SelectTrigger id="term-node">
                    <SelectValue placeholder={nodesLoading ? "Loading nodes…" : "Select a node"} />
                  </SelectTrigger>
                  <SelectContent>
                    {nodes.map((n) => (
                      <SelectItem key={n.id} value={n.id}>
                        {n.name}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>

              <div className="space-y-1.5">
                <div className="flex items-center justify-between">
                  <span className="text-[12px] font-medium text-muted-foreground">Container</span>
                  {isLoading ? <span className="text-[11px] text-muted-foreground">loading…</span> : <span className="text-[11px] text-muted-foreground">{containers.length} available</span>}
                </div>
                {error ? (
                  <ErrorState error={error} onRetry={() => void refetch()} />
                ) : isLoading ? (
                  <div className="space-y-2">
                    {[0, 1, 2].map((i) => (
                      <div key={i} className="h-12 animate-pulse rounded-lg bg-muted/40" />
                    ))}
                  </div>
                ) : containers.length === 0 ? (
                  <p className="rounded-lg border border-dashed border-border px-3 py-4 text-[12.5px] text-muted-foreground">No containers on this node yet.</p>
                ) : (
                  <div className="max-h-[420px] space-y-1.5 overflow-y-auto pr-0.5">
                    {containers.map((c) => (
                      <button
                        key={c.docker_id}
                        type="button"
                        onClick={() => setContainer(c.container_name)}
                        className={cn(
                          "flex w-full items-center gap-2 rounded-lg border px-3 py-2 text-left transition-colors",
                          container === c.container_name ? "border-primary/50 bg-primary/[0.06]" : "border-border/70 hover:bg-accent/50",
                        )}
                      >
                        <span className={cn("size-1.5 shrink-0 rounded-full", c.state === "running" ? "bg-success" : "bg-muted-foreground/40")} />
                        <span className="min-w-0 flex-1">
                          <span className="block truncate font-mono text-[12px] font-medium">{c.container_name}</span>
                          <span className="mt-0.5 block truncate text-[11px] text-muted-foreground">
                            {c.kind} · {c.state}
                          </span>
                        </span>
                        {c.state !== "running" ? <Badge variant="outline">stopped</Badge> : null}
                      </button>
                    ))}
                  </div>
                )}
              </div>
            </CardContent>
          </Card>

          <div className="min-w-0 space-y-3">
            {nodeId && container ? (
              <>
                <div className="flex flex-wrap items-center gap-2 text-[12.5px] text-muted-foreground">
                  <StatusBadge status={selected?.state ?? "running"} />
                  <span className="font-mono">{container}</span>
                  <span>on</span>
                  <span className="font-medium text-foreground">{nodes.find((n) => n.id === nodeId)?.name}</span>
                  {selected ? <Badge variant="outline">{selected.image}</Badge> : null}
                </div>
                <TerminalSession key={`${nodeId}:${container}`} nodeId={nodeId} container={container} height={520} />
              </>
            ) : (
              <Card>
                <CardContent className="flex flex-col items-center justify-center px-6 py-16 text-center">
                  <span className="flex size-12 items-center justify-center rounded-2xl border border-border bg-background/60 text-primary">
                    <SquareTerminal className="size-5" />
                  </span>
                  <div className="mt-4 text-[14px] font-semibold">Select a container to start a shell</div>
                  <p className="mt-1 max-w-sm text-[12.5px] leading-relaxed text-muted-foreground">
                    An interactive terminal opens on the right. Try <code className="rounded bg-muted px-1 font-mono text-[11.5px]">ls -la</code>, <code className="rounded bg-muted px-1 font-mono text-[11.5px]">env</code> or check logs for a running service.
                  </p>
                </CardContent>
              </Card>
            )}
          </div>
        </div>
      )}
    </div>
  );
}

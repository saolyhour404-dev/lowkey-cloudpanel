"use client";

import * as React from "react";
import Link from "next/link";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Braces, Globe, Pencil, RefreshCw, Waypoints, Zap } from "lucide-react";
import { toast } from "sonner";
import {
  Alert,
  AlertDescription,
  AlertTitle,
  Badge,
  Button,
  Card,
  CardDescription,
  CardHeader,
  CardTitle,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  cn,
} from "@lowkey/ui";
import type { DomainWithMeta } from "@lowkey/types";
import { CodeBlock } from "@/components/code-block";
import { DomainDialog } from "@/components/domain-dialog";
import { EmptyState, ErrorState, PageHeader, RelativeTime, StatusBadge } from "@/components/shared";
import { apiGet, apiPost, errorMessage } from "@/lib/api";

interface ProxyConfigRow {
  node_id: string;
  node_name: string;
  checksum: string;
  status: string;
  last_error: string | null;
  applied_at: string | null;
  updated_at: string;
}

interface NodeConfigResponse {
  node_id: string;
  node_name: string;
  connected: boolean;
  config: unknown;
  checksum?: string;
  status?: string;
  last_error?: string | null;
  applied_at?: string | null;
  updated_at?: string;
  live?: unknown;
}

export default function VirtualHostsPage() {
  const qc = useQueryClient();
  const [selectedNode, setSelectedNode] = React.useState<string>("");
  const [editing, setEditing] = React.useState<DomainWithMeta | null>(null);
  const [dialogOpen, setDialogOpen] = React.useState(false);
  const [configOpen, setConfigOpen] = React.useState(false);

  const { data: me } = useQuery({ queryKey: ["me"], queryFn: () => apiGet<{ permissions: string[] }>("/auth/me"), staleTime: 30_000 });
  const can = (p: string) => (me?.permissions ?? []).includes(p);

  const { data: configsData, isLoading: configsLoading, error: configsError, refetch: refetchConfigs } = useQuery({ queryKey: ["proxy", "configs"], queryFn: () => apiGet<{ configs: ProxyConfigRow[] }>("/proxy/configs"), refetchInterval: 20_000 });
  const { data: domainsData, refetch: refetchDomains } = useQuery({ queryKey: ["domains"], queryFn: () => apiGet<{ domains: DomainWithMeta[] }>("/domains"), refetchInterval: 30_000 });
  const { data: nodesData } = useQuery({ queryKey: ["nodes"], queryFn: () => apiGet<{ nodes: { id: string; name: string }[] }>("/nodes") });

  const configs = configsData?.configs ?? [];
  const domains = domainsData?.domains ?? [];
  const nodes = nodesData?.nodes ?? [];

  React.useEffect(() => {
    const list = configsData?.configs ?? [];
    if (!selectedNode && list.length > 0) setSelectedNode(list[0].node_id);
  }, [configsData, selectedNode]);

  const { data: nodeConfig, refetch: refetchNodeConfig, isFetching: configFetching } = useQuery({
    queryKey: ["proxy", "nodes", selectedNode],
    queryFn: () => apiGet<NodeConfigResponse>(`/proxy/nodes/${selectedNode}/config`),
    enabled: !!selectedNode,
  });

  const applyMut = useMutation({
    mutationFn: (nodeId: string) => apiPost(`/proxy/nodes/${nodeId}/apply`),
    onSuccess: () => {
      toast.success("Proxy configuration applied", { description: "Caddy reloaded the rendered routes on the node." });
      void qc.invalidateQueries({ queryKey: ["proxy"] });
      void qc.invalidateQueries({ queryKey: ["domains"] });
    },
    onError: (e) => toast.error(errorMessage(e)),
  });

  return (
    <div className="lk-enter">
      <PageHeader
        title="Virtual Hosts"
        description="Caddy runs as a managed container on every worker node. The control plane renders the full configuration from your domains and proxy options and applies it over the agent's admin API bridge."
        actions={
          <>
            <Button variant="outline" size="sm" onClick={() => { void refetchConfigs(); void refetchDomains(); }}>
              <RefreshCw /> Refresh
            </Button>
            <Button
              size="sm"
              onClick={() => {
                setEditing(null);
                setDialogOpen(true);
              }}
              disabled={!can("manage")}
            >
              <Globe /> Add route
            </Button>
          </>
        }
      />

      <div className="mb-6 grid gap-5 lg:grid-cols-2">
        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2 text-[14px]">
              <Waypoints className="size-4 text-primary" /> Reverse proxy nodes
            </CardTitle>
            <CardDescription>Per-node configuration status. Applied automatically after every deployment and domain change.</CardDescription>
          </CardHeader>
          <div className="px-5 pb-5">
            {configsError ? (
              <ErrorState error={configsError} onRetry={() => void refetchConfigs()} />
            ) : configsLoading ? (
              <div className="h-24 animate-pulse rounded-lg bg-muted/40" />
            ) : configs.length === 0 ? (
              <p className="text-[13px] text-muted-foreground">No proxy configuration has been rendered yet. Add a domain assigned to an application on a node.</p>
            ) : (
              <div className="space-y-2.5">
                {configs.map((c) => (
                  <div key={c.node_id} className={cn("flex flex-col gap-3 rounded-lg border px-3.5 py-3 sm:flex-row sm:items-center", selectedNode === c.node_id ? "border-primary/40 bg-primary/[0.04]" : "border-border/70")}>
                    <button type="button" className="min-w-0 flex-1 text-left" onClick={() => setSelectedNode(c.node_id)}>
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="text-[13.5px] font-medium">{c.node_name}</span>
                        <StatusBadge status={c.status} />
                      </div>
                      <div className="mt-1 text-[11.5px] text-muted-foreground">
                        {c.applied_at ? (
                          <>
                            applied <RelativeTime value={c.applied_at} /> · checksum <span className="font-mono">{c.checksum.slice(0, 12)}</span>
                          </>
                        ) : (
                          "not applied yet"
                        )}
                      </div>
                      {c.last_error ? <div className="mt-1 max-w-md truncate text-[11.5px] text-destructive">{c.last_error}</div> : null}
                    </button>
                    <div className="flex shrink-0 gap-1.5">
                      <Button
                        variant="outline"
                        size="sm"
                        onClick={() => {
                          setSelectedNode(c.node_id);
                          setConfigOpen(true);
                        }}
                      >
                        <Braces /> View config
                      </Button>
                      <Button variant="outline" size="sm" onClick={() => applyMut.mutate(c.node_id)} loading={applyMut.isPending && applyMut.variables === c.node_id} disabled={!can("operate")}>
                        <Zap /> Apply
                      </Button>
                    </div>
                  </div>
                ))}
              </div>
            )}
          </div>
        </Card>

        <Card>
          <CardHeader className="flex-row items-center justify-between gap-3">
            <div>
              <CardTitle className="text-[14px]">Rendered configuration</CardTitle>
              <CardDescription>What the control plane wants Caddy to run on the selected node</CardDescription>
            </div>
            <Select value={selectedNode || undefined} onValueChange={setSelectedNode}>
              <SelectTrigger className="h-8 w-44 text-[12.5px]">
                <SelectValue placeholder="Select node" />
              </SelectTrigger>
              <SelectContent>
                {nodes.map((n) => (
                  <SelectItem key={n.id} value={n.id}>
                    {n.name}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </CardHeader>
          <div className="px-5 pb-5">
            {!selectedNode ? (
              <p className="text-[13px] text-muted-foreground">Select a node to view its configuration.</p>
            ) : nodeConfig ? (
              <>
                <div className="mb-3 flex flex-wrap items-center gap-2 text-[12px] text-muted-foreground">
                  <StatusBadge status={nodeConfig.status ?? "pending"} />
                  <Badge variant="outline">{nodeConfig.connected ? "agent connected" : "agent offline"}</Badge>
                  {nodeConfig.checksum ? <span className="font-mono">sha256:{nodeConfig.checksum.slice(0, 16)}</span> : null}
                  <Button variant="ghost" size="sm" className="ml-auto h-7 text-xs" onClick={() => void refetchNodeConfig()} loading={configFetching}>
                    Refresh
                  </Button>
                </div>
                <CodeBlock code={JSON.stringify(nodeConfig.config, null, 2)} maxHeight={280} />
              </>
            ) : (
              <div className="h-24 animate-pulse rounded-lg bg-muted/40" />
            )}
          </div>
        </Card>
      </div>

      <Card>
        <CardHeader>
          <CardTitle className="text-[14px]">Routes</CardTitle>
          <CardDescription>Every domain routed through the reverse proxy, with its upstream, TLS mode and proxy options</CardDescription>
        </CardHeader>
        <div className="px-0 pb-0">
          {domains.length === 0 ? (
            <EmptyState
              icon={Globe}
              title="No routes configured"
              description="Add a domain and point it at an application, an upstream URL/port or a redirect."
              action={
                <Button
                  onClick={() => {
                    setEditing(null);
                    setDialogOpen(true);
                  }}
                >
                  Add route
                </Button>
              }
              className="m-4 mt-0 border-0"
            />
          ) : (
            <div className="overflow-x-auto">
              <table className="w-full text-left text-[13px]">
                <thead>
                  <tr className="border-y border-border/70 text-[11px] uppercase tracking-wider text-muted-foreground">
                    <th className="px-5 py-2.5 font-medium">Domain</th>
                    <th className="px-3 py-2.5 font-medium">Upstream / action</th>
                    <th className="px-3 py-2.5 font-medium">TLS</th>
                    <th className="hidden px-3 py-2.5 font-medium xl:table-cell">Proxy options</th>
                    <th className="px-3 py-2.5 font-medium">Status</th>
                    <th className="px-5 py-2.5 text-right font-medium">Actions</th>
                  </tr>
                </thead>
                <tbody>
                  {domains.map((d) => {
                    const pc = (d.proxy_config ?? {}) as { headers?: Record<string, string>; body_limit_mb?: number; timeout_sec?: number; basic_auth?: { username?: string } };
                    const opts: string[] = [];
                    if (pc.body_limit_mb) opts.push(`body ≤ ${pc.body_limit_mb} MB`);
                    if (pc.timeout_sec) opts.push(`timeout ${pc.timeout_sec}s`);
                    if (pc.headers && Object.keys(pc.headers).length) opts.push(`${Object.keys(pc.headers).length} header(s)`);
                    if (pc.basic_auth?.username) opts.push(`basic auth: ${pc.basic_auth.username}`);
                    if (d.redirect_to) opts.push("websocket passthrough");
                    return (
                      <tr key={d.id} className="border-b border-border/50 last:border-0 hover:bg-muted/30">
                        <td className="px-5 py-3">
                          <span className="font-mono text-[12.5px] font-medium">{d.domain}</span>
                          {d.node_name ? <div className="mt-0.5 text-[11px] text-muted-foreground">on {d.node_name}</div> : <div className="mt-0.5 text-[11px] text-warning">no node assigned</div>}
                        </td>
                        <td className="max-w-[240px] px-3 py-3">
                          {d.redirect_to ? (
                            <span className="text-[12.5px]">
                              Redirect <span className="font-mono">{d.redirect_code}</span> → <span className="break-all font-mono text-[11.5px]">{d.redirect_to}</span>
                            </span>
                          ) : d.application_id ? (
                            <Link href={`/applications/${d.application_id}`} className="text-[12.5px] font-medium hover:text-primary hover:underline">
                              {d.application_name ?? "Application"} → loopback replicas
                            </Link>
                          ) : (
                            <span className="break-all font-mono text-[11.5px] text-muted-foreground">{d.upstream_url ?? `http://127.0.0.1:${d.upstream_port ?? "?"}`}</span>
                          )}
                        </td>
                        <td className="px-3 py-3">
                          {d.ssl_mode === "none" ? (
                            <Badge variant="muted">HTTP only</Badge>
                          ) : d.ssl_mode === "custom" ? (
                            <Badge variant="default">Imported certificate</Badge>
                          ) : (
                            <Badge variant="success">Automatic (Let&apos;s Encrypt)</Badge>
                          )}
                        </td>
                        <td className="hidden max-w-[220px] px-3 py-3 xl:table-cell">
                          <span className="text-[11.5px] text-muted-foreground">{opts.length > 0 ? opts.join(" · ") : "defaults · websocket supported"}</span>
                        </td>
                        <td className="px-3 py-3">
                          <StatusBadge status={d.status} />
                        </td>
                        <td className="px-5 py-3 text-right">
                          <Button
                            variant="ghost"
                            size="icon-sm"
                            aria-label="Edit route"
                            disabled={!can("manage")}
                            onClick={() => {
                              setEditing(d);
                              setDialogOpen(true);
                            }}
                          >
                            <Pencil />
                          </Button>
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          )}
        </div>
      </Card>

      <Alert className="mt-5">
        <div>
          <AlertTitle>How proxy configuration is validated</AlertTitle>
          <AlertDescription>
            Domains, upstream URLs, header names/values, body limits, timeouts and basic-auth credentials are validated by the control plane; the agent independently re-validates upstreams and renders a fresh Caddy JSON document that Caddy accepts atomically (a rejected config leaves the previous routes active). Rate limiting is not part of the bundled Caddy build.
          </AlertDescription>
        </div>
      </Alert>

      <DomainDialog open={dialogOpen} onOpenChange={setDialogOpen} domain={editing} onSaved={() => { void refetchDomains(); void refetchConfigs(); }} />

      <Dialog open={configOpen} onOpenChange={setConfigOpen}>
        <DialogContent size="xl" className="max-h-[90vh]">
          <DialogHeader>
            <DialogTitle>Proxy configuration · {nodeConfig?.node_name ?? "node"}</DialogTitle>
            <DialogDescription>Semantic routes rendered by the control plane. The agent translates these into Caddy JSON (TLS policies, reverse_proxy, headers, authentication, request_body).</DialogDescription>
          </DialogHeader>
          <CodeBlock code={JSON.stringify(nodeConfig?.config ?? {}, null, 2)} maxHeight={260} />
          {nodeConfig?.live ? (
            <>
              <div className="pt-1 text-[12px] font-semibold uppercase tracking-wider text-muted-foreground">Live agent status</div>
              <CodeBlock code={JSON.stringify(nodeConfig.live, null, 2)} maxHeight={180} />
            </>
          ) : null}
        </DialogContent>
      </Dialog>
    </div>
  );
}

export { errorMessage };

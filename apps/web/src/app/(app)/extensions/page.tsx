"use client";

import * as React from "react";
import Link from "next/link";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Boxes, Download, Info, Puzzle, RefreshCw, Server, CheckCircle2 } from "lucide-react";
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
  Field,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  cn,
  timeAgo,
} from "@lowkey/ui";
import type { ExtensionInfo, NodeExtension } from "@lowkey/types";
import { ExtensionPaths } from "@/components/extension-paths";
import { ErrorState, LoadingState, PageHeader } from "@/components/shared";
import { apiGet, apiPost, errorMessage } from "@/lib/api";

interface ExtensionsResponse {
  catalog: ExtensionInfo[];
  installed: NodeExtension[];
  nodes: { id: string; name: string; status: string; connected: boolean }[];
}

const CATEGORY_LABELS: Record<string, string> = {
  media: "Media",
  browser: "Browsers",
  runtime: "Runtimes",
  database: "Databases",
  tools: "Tools",
  network: "Networking",
  ai: "AI / ML",
  observability: "Observability",
  security: "Security",
};

export default function ExtensionsPage() {
  const qc = useQueryClient();
  const [installKey, setInstallKey] = React.useState<ExtensionInfo | null>(null);
  const [nodeId, setNodeId] = React.useState("");

  const { data: me } = useQuery({ queryKey: ["me"], queryFn: () => apiGet<{ permissions: string[] }>("/auth/me"), staleTime: 30_000 });
  const can = (p: string) => (me?.permissions ?? []).includes(p);

  const { data, isLoading, error, refetch, isFetching } = useQuery({
    queryKey: ["extensions"],
    queryFn: () => apiGet<ExtensionsResponse>("/extensions"),
    refetchInterval: 30_000,
  });

  const installMut = useMutation({
    mutationFn: () => apiPost<{ note?: string }>("/extensions/install", { node_id: nodeId, key: installKey?.key }),
    onSuccess: () => {
      toast.success(`${installKey?.name} installed`, { description: "The node package was installed through the agent." });
      setInstallKey(null);
      void qc.invalidateQueries({ queryKey: ["extensions"] });
    },
    onError: (e) => toast.error(errorMessage(e)),
  });

  const catalog = data?.catalog ?? [];
  const installed = data?.installed ?? [];
  const nodes = (data?.nodes ?? []).filter((n) => n.connected);
  const categories = Array.from(new Set(catalog.map((e) => e.category)));
  const availableNodeExt = catalog.filter((e) => e.node_install);

  return (
    <div className="lk-enter">
      <PageHeader
        title="Extensions"
        description="Optional tools you can add to applications or install on worker nodes. Per-application extensions are baked into the generated runtime image for that app only; node extensions are installed on the host over the agent."
        actions={
          <Button variant="outline" size="sm" onClick={() => void refetch()} loading={isFetching}>
            <RefreshCw /> Refresh
          </Button>
        }
      />

      {error ? (
        <ErrorState error={error} onRetry={() => void refetch()} />
      ) : isLoading ? (
        <LoadingState label="Loading extensions…" />
      ) : (
        <div className="space-y-6">
          {categories.map((cat) => (
            <div key={cat}>
              <h2 className="mb-3 text-[12px] font-semibold uppercase tracking-wider text-muted-foreground">{CATEGORY_LABELS[cat] ?? cat}</h2>
              <div className="grid gap-4 md:grid-cols-2 xl:grid-cols-3">
                {catalog
                  .filter((e) => e.category === cat)
                  .map((e) => (
                    <Card key={e.key} className="flex flex-col p-5">
                      <div className="flex items-start justify-between gap-2">
                        <div className="flex items-center gap-2.5">
                          <span className="flex size-8 items-center justify-center rounded-lg bg-primary/12 text-primary">
                            <Puzzle className="size-4" />
                          </span>
                          <div>
                            <div className="text-[14px] font-semibold">{e.name}</div>
                            <div className="font-mono text-[11px] text-muted-foreground">{e.key}</div>
                          </div>
                        </div>
                        <div className="flex flex-col items-end gap-1">
                          {e.per_app ? <Badge variant="secondary">per-app</Badge> : null}
                          {e.node_install ? <Badge variant="info">node</Badge> : null}
                        </div>
                      </div>
                      <p className="mt-3 flex-1 text-[12.5px] leading-relaxed text-muted-foreground">{e.description}</p>
                      <ExtensionPaths ext={e} className="mt-2.5" />
                      {e.note ? (
                        <div className="mt-3 flex items-start gap-1.5 rounded-lg border border-border/70 bg-background/40 px-2.5 py-2 text-[11.5px] leading-relaxed text-muted-foreground">
                          <Info className="mt-0.5 size-3.5 shrink-0 text-primary" />
                          <span>{e.note}</span>
                        </div>
                      ) : null}
                      <div className="mt-4 flex items-center justify-between gap-2 border-t border-border/60 pt-3">
                        {e.per_app ? (
                          <Button variant="ghost" size="sm" asChild>
                            <Link href="/applications">
                              <Boxes /> Enable on an app
                            </Link>
                          </Button>
                        ) : (
                          <span className="text-[11.5px] text-muted-foreground">Host-level package</span>
                        )}
                        {e.node_install ? (
                          <Button
                            variant="outline"
                            size="sm"
                            disabled={!can("operate") || nodes.length === 0}
                            onClick={() => {
                              setNodeId(nodes[0]?.id ?? "");
                              setInstallKey(e);
                            }}
                          >
                            <Download /> Install on node
                          </Button>
                        ) : null}
                      </div>
                    </Card>
                  ))}
              </div>
            </div>
          ))}

          {availableNodeExt.length === 0 ? (
            <Alert>
              <div>
                <AlertTitle>Node extensions</AlertTitle>
                <AlertDescription>There are no host-level extensions in this catalog.</AlertDescription>
              </div>
            </Alert>
          ) : null}

          <Card>
            <CardHeader>
              <CardTitle className="flex items-center gap-2 text-[15px]">
                <Server className="size-4 text-primary" /> Installed on nodes
              </CardTitle>
              <CardDescription>Host extensions installed through the agent (apt packages, verified against an allowlist on the node).</CardDescription>
            </CardHeader>
            <CardContent>
              {installed.length === 0 ? (
                <p className="text-[13px] text-muted-foreground">No node extensions installed yet. Choose an extension above and select a connected node to install it.</p>
              ) : (
                <div className="overflow-x-auto rounded-lg border border-border">
                  <table className="w-full text-left text-[13px]">
                    <thead>
                      <tr className="border-b border-border/70 text-[11px] uppercase tracking-wider text-muted-foreground">
                        <th className="px-3 py-2 font-medium">Extension</th>
                        <th className="px-3 py-2 font-medium">Node</th>
                        <th className="px-3 py-2 font-medium">Status</th>
                        <th className="px-3 py-2 font-medium">Version</th>
                        <th className="px-3 py-2 font-medium">Installed</th>
                      </tr>
                    </thead>
                    <tbody>
                      {installed.map((i) => {
                        const meta = catalog.find((c) => c.key === i.extension_key);
                        return (
                          <tr key={i.id} className="border-b border-border/50 last:border-0">
                            <td className="px-3 py-2.5">
                              <div className="font-medium">{meta?.name ?? i.extension_key}</div>
                              <div className="font-mono text-[11px] text-muted-foreground">{i.extension_key}</div>
                              {i.last_error ? <div className="mt-0.5 max-w-md truncate text-[11.5px] text-destructive">{i.last_error}</div> : null}
                            </td>
                            <td className="px-3 py-2.5">
                              {i.node_name ? (
                                <Link href={`/nodes/${i.node_id}?tab=overview`} className="hover:text-primary hover:underline">
                                  {i.node_name}
                                </Link>
                              ) : (
                                "—"
                              )}
                            </td>
                            <td className="px-3 py-2.5">
                              <Badge variant={i.status === "installed" ? "success" : i.status === "failed" ? "destructive" : "warning"}>
                                {i.status === "installed" ? <CheckCircle2 /> : null}
                                {i.status}
                              </Badge>
                            </td>
                            <td className="px-3 py-2.5 font-mono text-[12px]">{i.version ?? "—"}</td>
                            <td className="px-3 py-2.5 text-[12px] text-muted-foreground">{timeAgo(i.installed_at ?? i.updated_at)}</td>
                          </tr>
                        );
                      })}
                    </tbody>
                  </table>
                </div>
              )}
            </CardContent>
          </Card>
        </div>
      )}

      <Dialog open={!!installKey} onOpenChange={(o) => !o && setInstallKey(null)}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Install {installKey?.name} on a node</DialogTitle>
            <DialogDescription>
              The agent runs an allowlisted package installation on the selected host. No shell strings are passed: each extension maps to fixed package names and commands on the agent.
            </DialogDescription>
          </DialogHeader>
          {installKey?.note ? <p className="text-[12.5px] leading-relaxed text-muted-foreground">{installKey.note}</p> : null}
          <Field label="Target node" hint={nodes.length === 0 ? "No connected nodes. Enroll a node first." : "Only nodes with a connected agent are listed."}>
            <Select value={nodeId || undefined} onValueChange={setNodeId}>
              <SelectTrigger>
                <SelectValue placeholder="Select a node" />
              </SelectTrigger>
              <SelectContent>
                {nodes.map((n) => (
                  <SelectItem key={n.id} value={n.id}>
                    {n.name} · {n.status}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </Field>
          {installMut.error ? <p className={cn("text-[12.5px] text-destructive")}>{errorMessage(installMut.error)}</p> : null}
          <DialogFooter>
            <Button variant="outline" onClick={() => setInstallKey(null)}>
              Cancel
            </Button>
            <Button onClick={() => installMut.mutate()} loading={installMut.isPending} disabled={!nodeId}>
              <Download /> Install
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}

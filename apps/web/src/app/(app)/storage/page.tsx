"use client";

import * as React from "react";
import Link from "next/link";
import { useQuery } from "@tanstack/react-query";
import { Archive, FolderOpen, HardDrive, Server } from "lucide-react";
import { Badge, Button, Card, CardContent, CardDescription, CardHeader, CardTitle, cn, formatMB, timeAgo } from "@lowkey/ui";
import type { NodeListItem, StorageVolume } from "@lowkey/types";
import { UsageBar } from "@/components/charts";
import { EmptyState, ErrorState, PageHeader, TableSkeleton } from "@/components/shared";
import { apiGet } from "@/lib/api";

export default function StoragePage() {
  const { data: volumesData, isLoading, error, refetch } = useQuery({ queryKey: ["storage", "volumes"], queryFn: () => apiGet<{ volumes: StorageVolume[] }>("/files/volumes") });
  const { data: nodesData } = useQuery({ queryKey: ["nodes"], queryFn: () => apiGet<{ nodes: NodeListItem[] }>("/nodes"), refetchInterval: 15_000 });

  const volumes = volumesData?.volumes ?? [];
  const nodes = nodesData?.nodes ?? [];

  return (
    <div className="lk-enter">
      <PageHeader
        title="Storage"
        description="Persistent volumes live on worker nodes under /opt/lowkey/data/volumes, are mounted into application containers, and can be browsed, backed up and restored."
      />

      {error ? <ErrorState error={error} onRetry={() => void refetch()} /> : null}

      <div className="mb-6 grid gap-4 md:grid-cols-2 xl:grid-cols-3">
        {nodes.length === 0 ? (
          <Card className="md:col-span-2 xl:col-span-3">
            <CardContent className="flex items-center justify-between gap-4 p-5">
              <div className="text-[13px] text-muted-foreground">Add a worker node to see disk utilization.</div>
              <Button size="sm" asChild>
                <Link href="/nodes?new=1">Add node</Link>
              </Button>
            </CardContent>
          </Card>
        ) : (
          nodes.map((n) => {
            const u = n.usage;
            const diskPct = u?.disk_used_mb && u?.disk_total_mb ? (u.disk_used_mb / u.disk_total_mb) * 100 : 0;
            return (
              <Card key={n.id} className="p-5">
                <div className="flex items-center justify-between gap-2">
                  <Link href={`/nodes/${n.id}`} className="flex min-w-0 items-center gap-2.5 text-[13.5px] font-semibold hover:text-primary">
                    <span className={cn("flex size-8 items-center justify-center rounded-lg", n.status === "online" ? "bg-success/12 text-success" : "bg-muted text-muted-foreground")}>
                      <Server className="size-4" />
                    </span>
                    <span className="truncate">{n.name}</span>
                  </Link>
                  <Badge variant="outline">{n.status}</Badge>
                </div>
                <div className="mt-4">
                  <UsageBar label="Disk" used={u?.disk_used_mb} total={u?.disk_total_mb} format="mb" />
                </div>
                <div className="mt-3 flex items-center justify-between text-[12px] text-muted-foreground">
                  <span>{diskPct.toFixed(0)}% used on /opt/lowkey/data</span>
                  <span>{n.labels && Object.keys(n.labels).length > 0 ? "labelled" : n.location || "—"}</span>
                </div>
              </Card>
            );
          })
        )}
      </div>

      <Card>
        <CardHeader className="flex-row items-center justify-between">
          <div>
            <CardTitle className="flex items-center gap-2 text-[15px]">
              <HardDrive className="size-4 text-primary" /> Persistent volumes
            </CardTitle>
            <CardDescription>Application volumes managed by the platform. Each volume maps to a host directory on its node.</CardDescription>
          </div>
          <Badge variant="outline">{volumes.length} volume{volumes.length === 1 ? "" : "s"}</Badge>
        </CardHeader>
        <CardContent className="px-0 pb-0">
          {isLoading ? (
            <div className="px-5 pb-5">
              <TableSkeleton rows={3} cols={4} />
            </div>
          ) : volumes.length === 0 ? (
            <EmptyState icon={HardDrive} title="No volumes yet" description="Open an application's Storage tab to add a persistent volume, or deploy a template that includes one (for example n8n, Grafana or Vaultwarden)." className="m-4 mt-0 border-0" />
          ) : (
            <div className="overflow-x-auto">
              <table className="w-full text-left text-[13px]">
                <thead>
                  <tr className="border-y border-border/70 text-[11px] uppercase tracking-wider text-muted-foreground">
                    <th className="px-5 py-2.5 font-medium">Volume</th>
                    <th className="px-3 py-2.5 font-medium">Application</th>
                    <th className="px-3 py-2.5 font-medium">Node</th>
                    <th className="hidden px-3 py-2.5 font-medium md:table-cell">Mount path</th>
                    <th className="hidden px-3 py-2.5 font-medium xl:table-cell">Host directory</th>
                    <th className="hidden px-3 py-2.5 font-medium lg:table-cell">Created</th>
                    <th className="px-5 py-2.5 text-right font-medium">Actions</th>
                  </tr>
                </thead>
                <tbody>
                  {volumes.map((v) => (
                    <tr key={v.id} className="border-b border-border/50 last:border-0 hover:bg-muted/30">
                      <td className="px-5 py-3">
                        <div className="font-medium">{v.name}</div>
                        <div className="mt-0.5 font-mono text-[11px] text-muted-foreground">{v.id.slice(0, 8)}</div>
                      </td>
                      <td className="px-3 py-3">
                        {v.application_id ? (
                          <Link href={`/applications/${v.application_id}`} className="text-[12.5px] font-medium hover:text-primary hover:underline">
                            {v.application_name ?? "Application"}
                          </Link>
                        ) : (
                          <span className="text-muted-foreground">—</span>
                        )}
                      </td>
                      <td className="px-3 py-3">
                        {v.node_id ? (
                          <Link href={`/nodes/${v.node_id}`} className="text-[12.5px] hover:text-primary hover:underline">
                            {v.node_name ?? "Node"}
                          </Link>
                        ) : (
                          <span className="text-muted-foreground">—</span>
                        )}
                      </td>
                      <td className="hidden px-3 py-3 font-mono text-[12px] md:table-cell">{v.mount_path || "—"}</td>
                      <td className="hidden px-3 py-3 xl:table-cell">
                        <span className="font-mono text-[11.5px] text-muted-foreground">/opt/lowkey/data/{v.relative_path}</span>
                      </td>
                      <td className="hidden px-3 py-3 text-[12px] text-muted-foreground lg:table-cell">{timeAgo(v.created_at)}</td>
                      <td className="px-5 py-3">
                        <div className="flex justify-end gap-1.5">
                          <Button variant="outline" size="sm" asChild>
                            <Link href={`/files?volume=${v.id}`}>
                              <FolderOpen /> Files
                            </Link>
                          </Button>
                          <Button variant="ghost" size="sm" asChild>
                            <Link href={`/backups?new=1&type=volume&target=${v.id}&name=${encodeURIComponent(v.name)}`}>
                              <Archive /> Back up
                            </Link>
                          </Button>
                        </div>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </CardContent>
      </Card>

      <div className="mt-5 grid gap-4 md:grid-cols-3">
        {[
          { title: "Where data lives", text: "Volumes are bind-mounted host directories: /opt/lowkey/data/volumes/<id>. They survive redeploys and application deletion unless you explicitly delete them." },
          { title: "File manager safety", text: "All file operations resolve symlinks and stay inside the volume root. Traversal attempts, symlink escapes and oversized transfers are rejected on the agent." },
          { title: "Backups & restores", text: "Volume backups create a checksum-verified tar.gz, stored locally on the node or uploaded to S3. Restores snapshot the current contents first and roll back on failure." },
        ].map((c) => (
          <div key={c.title} className="rounded-xl border border-border bg-card p-4">
            <div className="text-[13px] font-semibold">{c.title}</div>
            <p className="mt-1.5 text-[12.5px] leading-relaxed text-muted-foreground">{c.text}</p>
          </div>
        ))}
      </div>
    </div>
  );
}

export { formatMB };

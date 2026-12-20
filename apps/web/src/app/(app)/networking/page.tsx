"use client";

import * as React from "react";
import Link from "next/link";
import { useQuery } from "@tanstack/react-query";
import { ArrowRight, ArrowRightLeft, Globe, Lock, Network, RefreshCw, Router, Server, ShieldCheck } from "lucide-react";
import { Badge, Button, Card, CardContent, CardDescription, CardHeader, CardTitle, cn } from "@lowkey/ui";
import { EmptyState, ErrorState, PageHeader, StatusBadge } from "@/components/shared";
import { apiGet } from "@/lib/api";

interface NetworkingNode {
  id: string;
  name: string;
  public_ip: string;
  private_ip: string | null;
  location: string;
  status: string;
  connected: boolean;
  networks: string[];
  domain_count: number;
  databases_internal: number;
  databases_external: number;
  container_count: number;
  proxy_status: string;
  caddy_status: string;
}

export default function NetworkingPage() {
  const { data, isLoading, error, refetch, isFetching } = useQuery({ queryKey: ["networking"], queryFn: () => apiGet<{ nodes: NetworkingNode[] }>("/networking"), refetchInterval: 15_000 });
  const nodes = data?.nodes ?? [];

  return (
    <div className="lk-enter">
      <PageHeader
        title="Networking"
        description="How traffic reaches your workloads: Caddy terminates TLS on ports 80/443, proxies to loopback-only upstreams, and databases stay on the private container network."
        actions={
          <Button variant="outline" size="sm" onClick={() => void refetch()} loading={isFetching}>
            <RefreshCw /> Refresh
          </Button>
        }
      />

      <div className="mb-6 grid gap-4 md:grid-cols-2 xl:grid-cols-4">
        {[
          { icon: Globe, title: "Public ingress", text: "Caddy container per node (host network) binds 80/443 and obtains certificates automatically." },
          { icon: ArrowRightLeft, title: "Loopback upstreams", text: "Every app replica publishes on 127.0.0.1:<random port>. Nothing is exposed on 0.0.0.0." },
          { icon: Lock, title: "Private service network", text: "Apps and databases share the lowkey-net bridge. Databases have no host ports unless you enable external access." },
          { icon: ShieldCheck, title: "Agent channel", text: "Agents dial the control plane gateway over outbound mTLS (port 8443). No inbound agent port is required." },
        ].map((f) => (
          <div key={f.title} className="rounded-xl border border-border bg-card p-4">
            <span className="flex size-8 items-center justify-center rounded-lg bg-primary/12 text-primary">
              <f.icon className="size-4" />
            </span>
            <div className="mt-3 text-[13px] font-semibold">{f.title}</div>
            <p className="mt-1 text-[12.5px] leading-relaxed text-muted-foreground">{f.text}</p>
          </div>
        ))}
      </div>

      {error ? (
        <ErrorState error={error} onRetry={() => void refetch()} />
      ) : isLoading ? (
        <div className="h-48 animate-pulse rounded-xl bg-muted/40" />
      ) : nodes.length === 0 ? (
        <EmptyState icon={Network} title="No nodes to network yet" description="Add a worker node to configure ingress, private networking and firewall rules." action={<Button asChild><Link href="/nodes?new=1">Add node</Link></Button>} />
      ) : (
        <div className="grid gap-5 lg:grid-cols-2">
          {nodes.map((n) => (
            <Card key={n.id} className="p-5">
              <div className="flex items-start justify-between gap-3">
                <div className="flex min-w-0 items-center gap-3">
                  <span className={cn("flex size-9 shrink-0 items-center justify-center rounded-lg", n.status === "online" ? "bg-success/12 text-success" : "bg-muted text-muted-foreground")}>
                    <Server className="size-4" />
                  </span>
                  <div className="min-w-0">
                    <Link href={`/nodes/${n.id}`} className="flex items-center gap-2 text-[14.5px] font-semibold hover:text-primary">
                      <span className="truncate">{n.name}</span>
                      <StatusBadge status={n.status} />
                    </Link>
                    <div className="mt-0.5 text-[12px] text-muted-foreground">
                      <span className="font-mono">{n.public_ip}</span>
                      {n.private_ip ? <span className="font-mono"> · {n.private_ip}</span> : null}
                      {n.location ? <span> · {n.location}</span> : null}
                    </div>
                  </div>
                </div>
                <Badge variant="outline">{n.connected ? "agent connected" : "agent offline"}</Badge>
              </div>

              <div className="mt-4 flex flex-wrap gap-1.5">
                {n.networks.map((net) => (
                  <Badge key={net} variant="secondary" className="font-mono text-[11px]">
                    {net}
                  </Badge>
                ))}
              </div>

              <div className="mt-4 grid grid-cols-2 gap-3 sm:grid-cols-4">
                <div className="rounded-lg border border-border/70 bg-background/40 p-3">
                  <div className="text-[11px] text-muted-foreground">Domains</div>
                  <div className="mt-1 text-[16px] font-semibold tabular-nums">{n.domain_count}</div>
                </div>
                <div className="rounded-lg border border-border/70 bg-background/40 p-3">
                  <div className="text-[11px] text-muted-foreground">Containers</div>
                  <div className="mt-1 text-[16px] font-semibold tabular-nums">{n.container_count}</div>
                </div>
                <div className="rounded-lg border border-border/70 bg-background/40 p-3">
                  <div className="text-[11px] text-muted-foreground">DBs internal</div>
                  <div className="mt-1 text-[16px] font-semibold tabular-nums">{n.databases_internal}</div>
                </div>
                <div className={cn("rounded-lg border p-3", n.databases_external > 0 ? "border-warning/40 bg-warning/8" : "border-border/70 bg-background/40")}>
                  <div className="text-[11px] text-muted-foreground">DBs external</div>
                  <div className={cn("mt-1 text-[16px] font-semibold tabular-nums", n.databases_external > 0 && "text-warning")}>{n.databases_external}</div>
                </div>
              </div>

              <div className="mt-4 flex flex-wrap items-center justify-between gap-2 border-t border-border/60 pt-4">
                <div className="flex flex-wrap items-center gap-2 text-[12px] text-muted-foreground">
                  <span>Proxy config:</span>
                  <StatusBadge status={n.proxy_status} />
                  <span>· Caddy:</span>
                  <StatusBadge status={n.caddy_status === "running" ? "running" : n.caddy_status === "unknown" ? "unknown" : n.caddy_status} label={n.caddy_status} />
                </div>
                <div className="flex gap-1.5">
                  <Button variant="outline" size="sm" asChild>
                    <Link href="/virtual-hosts">
                      Proxy config <ArrowRight />
                    </Link>
                  </Button>
                  <Button variant="ghost" size="sm" asChild>
                    <Link href={`/firewall?node=${n.id}`}>Firewall</Link>
                  </Button>
                </div>
              </div>
            </Card>
          ))}
        </div>
      )}

      <Card className="mt-6">
        <CardHeader>
          <CardTitle className="flex items-center gap-2 text-[14px]">
            <Router className="size-4 text-primary" /> Request flow
          </CardTitle>
          <CardDescription>From the public internet to your container</CardDescription>
        </CardHeader>
        <CardContent>
          <div className="flex flex-col items-stretch gap-2 text-[12.5px] lg:flex-row lg:items-center">
            {[
              { title: "Internet", sub: "DNS A/AAAA record → node public IP" },
              { title: "Caddy :80 / :443", sub: "TLS termination, redirects, headers, auth, body limits" },
              { title: "127.0.0.1:<port>", sub: "Loopback upstream per replica (load balanced)" },
              { title: "lowkey-net bridge", sub: "App container ↔ database containers by name" },
            ].map((step, i, arr) => (
              <React.Fragment key={step.title}>
                <div className="flex-1 rounded-lg border border-border bg-background/40 px-3.5 py-3">
                  <div className="font-mono text-[12px] font-semibold text-primary">{step.title}</div>
                  <div className="mt-1 text-[11.5px] leading-relaxed text-muted-foreground">{step.sub}</div>
                </div>
                {i < arr.length - 1 ? <ArrowRight className="mx-auto hidden size-4 shrink-0 text-muted-foreground/50 lg:block" /> : null}
              </React.Fragment>
            ))}
          </div>
        </CardContent>
      </Card>
    </div>
  );
}

"use client";

import * as React from "react";
import { useQuery } from "@tanstack/react-query";
import { Globe, RefreshCw, Search } from "lucide-react";
import { Button, Card, Input } from "@lowkey/ui";
import type { DomainWithMeta } from "@lowkey/types";
import { DomainsTable } from "@/components/application/domains-tab";
import { EmptyState, ErrorState, PageHeader, TableSkeleton } from "@/components/shared";
import { apiGet, qs } from "@/lib/api";

export default function DomainsPage() {
  const [search, setSearch] = React.useState("");
  const [debounced, setDebounced] = React.useState("");
  React.useEffect(() => {
    const t = setTimeout(() => setDebounced(search.trim()), 250);
    return () => clearTimeout(t);
  }, [search]);

  const { data: me } = useQuery({ queryKey: ["me"], queryFn: () => apiGet<{ permissions: string[] }>("/auth/me"), staleTime: 30_000 });
  const can = (p: string) => (me?.permissions ?? []).includes(p);

  const { data, isLoading, error, refetch, isFetching } = useQuery({
    queryKey: ["domains", { debounced }],
    queryFn: () => apiGet<{ domains: DomainWithMeta[] }>(`/domains${qs({ q: debounced })}`),
    refetchInterval: 30_000,
  });
  const domains = data?.domains ?? [];

  return (
    <div className="lk-enter">
      <PageHeader
        title="Domains"
        description="Route domains to applications, Compose services or redirects. Caddy on each node handles HTTPS automatically; DNS checks compare records with the assigned node's public IP and live TLS verification confirms the certificate actually served on port 443."
        actions={
          <Button variant="outline" size="sm" onClick={() => void refetch()} loading={isFetching}>
            <RefreshCw /> Refresh
          </Button>
        }
      />

      <div className="mb-4 grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
        {[
          { label: "Total domains", value: domains.length, hint: "across all nodes and applications" },
          { label: "DNS verified", value: domains.filter((d) => d.dns_status === "verified").length, hint: "records match the assigned node" },
          { label: "HTTPS enabled", value: domains.filter((d) => d.ssl_mode !== "none").length, hint: "automatic Let's Encrypt or imported certificates" },
          { label: "Certificates verified", value: domains.filter((d) => d.cert_verified).length, hint: "live TLS handshake valid on port 443" },
        ].map((s) => (
          <Card key={s.label} className="p-4">
            <div className="text-[12px] text-muted-foreground">{s.label}</div>
            <div className="mt-1 text-[22px] font-semibold tabular-nums">{s.value}</div>
            <div className="mt-0.5 text-[11.5px] text-muted-foreground">{s.hint}</div>
          </Card>
        ))}
      </div>

      <div className="relative mb-4 max-w-sm">
        <Search className="pointer-events-none absolute left-2.5 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" />
        <Input value={search} onChange={(e) => setSearch(e.target.value)} placeholder="Search domains…" className="pl-8" />
      </div>

      {error ? (
        <ErrorState error={error} onRetry={() => void refetch()} />
      ) : isLoading ? (
        <TableSkeleton rows={4} cols={4} />
      ) : domains.length === 0 && debounced ? (
        <EmptyState icon={Globe} title="No domains match your search" description="Try a different search term." />
      ) : (
        <DomainsTable domains={domains} can={can} onChanged={() => void refetch()} />
      )}
    </div>
  );
}

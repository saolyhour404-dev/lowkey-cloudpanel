"use client";

import * as React from "react";
import Link from "next/link";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { AlertTriangle, CheckCircle2, ExternalLink, Globe, Pencil, Plus, RefreshCw, ShieldCheck, Trash2, Zap } from "lucide-react";
import { toast } from "sonner";
import { Badge, Button, Card, cn } from "@lowkey/ui";
import type { DomainWithMeta } from "@lowkey/types";
import { DomainDialog } from "@/components/domain-dialog";
import { ConfirmDialog, EmptyState, RelativeTime, StatusBadge } from "@/components/shared";
import { apiDelete, apiPost, errorMessage } from "@/lib/api";

interface DNSVerification {
  status: string;
  message?: string;
  records: { type: string; name: string; value: string }[];
}

interface CertificateVerification {
  status: string;
  verified?: boolean;
  issuer?: string;
  not_after?: string;
  days_remaining?: number;
  message?: string;
  checked_at?: string;
}

interface DomainVerifyResponse {
  verification: DNSVerification;
  certificate_verification?: CertificateVerification;
}

export function DomainsTable({
  domains,
  nodeIp,
  appId,
  can,
  onChanged,
}: {
  domains: DomainWithMeta[];
  nodeIp?: string;
  appId?: string;
  can: (p: "read" | "deploy" | "operate" | "manage" | "admin") => boolean;
  onChanged: () => void;
}) {
  const qc = useQueryClient();
  const [dialogOpen, setDialogOpen] = React.useState(false);
  const [editing, setEditing] = React.useState<DomainWithMeta | null>(null);
  const [deleting, setDeleting] = React.useState<DomainWithMeta | null>(null);

  const invalidate = () => {
    void qc.invalidateQueries({ queryKey: ["domains"] });
    void qc.invalidateQueries({ queryKey: ["ssl"] });
    void qc.invalidateQueries({ queryKey: ["proxy"] });
    if (appId) void qc.invalidateQueries({ queryKey: ["applications", appId] });
    onChanged();
  };

  const verifyMut = useMutation({
    mutationFn: (d: DomainWithMeta) => apiPost<DomainVerifyResponse>(`/domains/${d.id}/verify-dns`),
    onSuccess: (res) => {
      const v = res.verification;
      if (v.status === "verified") toast.success("DNS verified", { description: v.message });
      else if (v.status === "mismatch") toast.warning("DNS mismatch", { description: v.message });
      else toast.info("DNS check pending", { description: v.message });
      const c = res.certificate_verification;
      if (c) {
        if (c.status === "verified") toast.success("Certificate verified", { description: c.message });
        else if (c.status === "skipped") toast.info("Certificate check skipped", { description: c.message });
        else toast.warning("Certificate not verified yet", { description: c.message });
      }
      invalidate();
    },
    onError: (e) => toast.error(errorMessage(e)),
  });
  const applyMut = useMutation({
    mutationFn: (d: DomainWithMeta) => apiPost<DomainVerifyResponse & { ok: boolean }>(`/domains/${d.id}/apply`),
    onSuccess: (res) => {
      const c = res.certificate_verification;
      if (res.verification?.status === "verified" && c?.verified) {
        toast.success("Proxy applied — DNS and certificate verified", { description: c.message });
      } else {
        toast.success("Proxy configuration applied", { description: c?.status === "verified" ? c.message : c?.message });
      }
      invalidate();
    },
    onError: (e) => toast.error(errorMessage(e)),
  });
  const deleteMut = useMutation({
    mutationFn: (d: DomainWithMeta) => apiDelete(`/domains/${d.id}`),
    onSuccess: () => {
      toast.success("Domain removed");
      setDeleting(null);
      invalidate();
    },
    onError: (e) => toast.error(errorMessage(e)),
  });

  return (
    <div className="space-y-4">
      <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
        <div>
          <h2 className="text-[15px] font-semibold tracking-tight">Domains</h2>
          <p className="mt-0.5 text-[13px] text-muted-foreground">Point DNS at the node; Caddy terminates TLS using automatic or imported certificates and load-balances across replicas.</p>
        </div>
        <Button
          onClick={() => {
            setEditing(null);
            setDialogOpen(true);
          }}
          disabled={!can("manage")}
        >
          <Plus /> Add domain
        </Button>
      </div>

      <Card>
        {domains.length === 0 ? (
          <EmptyState
            icon={Globe}
            title="No domains configured"
            description={appId ? "Add a domain to expose this application over HTTP or HTTPS." : "Add a domain and route it to an application, upstream or redirect."}
            action={
              <Button
                onClick={() => {
                  setEditing(null);
                  setDialogOpen(true);
                }}
                disabled={!can("manage")}
              >
                <Plus /> Add domain
              </Button>
            }
            className="m-4 border-0"
          />
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full text-left text-[13px]">
              <thead>
                <tr className="border-b border-border/70 text-[11px] uppercase tracking-wider text-muted-foreground">
                  <th className="px-4 py-2.5 font-medium">Domain</th>
                  {!appId ? <th className="hidden px-3 py-2.5 font-medium lg:table-cell">Target</th> : null}
                  <th className="px-3 py-2.5 font-medium">DNS</th>
                  <th className="px-3 py-2.5 font-medium">HTTPS</th>
                  <th className="hidden px-3 py-2.5 font-medium md:table-cell">Proxy status</th>
                  <th className="px-4 py-2.5 text-right font-medium">Actions</th>
                </tr>
              </thead>
              <tbody>
                {domains.map((d) => {
                  const target = d.application_name ? d.application_name : d.redirect_to ? `Redirect → ${d.redirect_to}` : d.upstream_url ?? (d.upstream_port ? `127.0.0.1:${d.upstream_port}` : "—");
                  return (
                    <tr key={d.id} className="border-b border-border/50 align-top last:border-0 hover:bg-muted/30">
                      <td className="px-4 py-3">
                        <a
                          href={`${d.ssl_mode === "none" ? "http" : "https"}://${d.domain.replace(/^\*\./, "www.")}`}
                          target="_blank"
                          rel="noreferrer noopener"
                          className="inline-flex items-center gap-1.5 font-mono text-[12.5px] font-medium hover:text-primary hover:underline"
                        >
                          {d.domain} <ExternalLink className="size-3" />
                        </a>
                        <div className="mt-1 flex flex-wrap gap-1.5">
                          {(d.dns_records ?? []).slice(0, 3).map((r, i) => (
                            <span key={i} className="rounded bg-muted px-1.5 py-0.5 font-mono text-[10.5px] text-muted-foreground">
                              {r.type} {r.value}
                            </span>
                          ))}
                        </div>
                        {d.last_error ? <div className="mt-1 max-w-[280px] text-[11.5px] text-destructive">{d.last_error}</div> : null}
                      </td>
                      {!appId ? (
                        <td className="hidden px-3 py-3 lg:table-cell">
                          {d.application_id ? (
                            <Link href={`/applications/${d.application_id}`} className="text-[12.5px] hover:text-primary hover:underline">
                              {target}
                            </Link>
                          ) : (
                            <span className="max-w-[200px] truncate text-[12.5px] text-muted-foreground">{target}</span>
                          )}
                          {d.node_name ? <div className="mt-0.5 text-[11px] text-muted-foreground">on {d.node_name}</div> : <div className="mt-0.5 text-[11px] text-warning">no node assigned yet</div>}
                        </td>
                      ) : null}
                      <td className="px-3 py-3">
                        <StatusBadge status={d.dns_status === "verified" ? "verified" : d.dns_status === "mismatch" ? "mismatch" : "pending"} label={d.dns_status} />
                        {d.dns_status !== "verified" && nodeIp && !d.domain.startsWith("*.") ? <div className="mt-1 font-mono text-[10.5px] text-muted-foreground">A → {nodeIp}</div> : null}
                        <div className="mt-1 text-[11px] text-muted-foreground">{d.dns_checked_at ? <RelativeTime value={d.dns_checked_at} /> : "not checked"}</div>
                      </td>
                      <td className="px-3 py-3">
                        <div className="flex flex-wrap items-center gap-1.5">
                          {d.ssl_mode === "none" ? (
                            <Badge variant="muted">HTTP only</Badge>
                          ) : d.ssl_mode === "custom" ? (
                            <Badge variant={d.cert_status === "expired" ? "destructive" : "default"}>
                              <ShieldCheck /> Custom cert
                            </Badge>
                          ) : (
                            <Badge variant={d.cert_status === "issued" ? "success" : d.cert_status === "expired" ? "destructive" : "secondary"}>
                              <ShieldCheck /> {d.cert_status ?? "pending"}
                            </Badge>
                          )}
                        </div>
                        {d.cert_not_after ? <div className="mt-1 text-[11px] text-muted-foreground">expires {new Date(d.cert_not_after).toLocaleDateString()}</div> : null}
                        {d.ssl_mode !== "none" ? (
                          <>
                            <div className="mt-1.5 text-[11px]">
                              {d.domain.startsWith("*.") && d.ssl_mode === "custom" ? (
                                <span className="text-muted-foreground">Wildcard — verify a concrete subdomain</span>
                              ) : d.cert_verified ? (
                                <span className="inline-flex items-center gap-1 text-success">
                                  <CheckCircle2 className="size-3" /> Live cert verified
                                </span>
                              ) : d.cert_checked_at ? (
                                <span className="inline-flex items-center gap-1 text-warning">
                                  <AlertTriangle className="size-3" /> Cert not verified yet
                                </span>
                              ) : (
                                <span className="text-muted-foreground">cert not checked yet</span>
                              )}
                            </div>
                            {d.cert_issuer ? <div className="mt-0.5 text-[11px] text-muted-foreground">Issuer: {d.cert_issuer}</div> : null}
                            {d.cert_checked_at ? (
                              <div className="mt-0.5 text-[11px] text-muted-foreground">
                                checked <RelativeTime value={d.cert_checked_at} />
                              </div>
                            ) : null}
                          </>
                        ) : null}
                      </td>
                      <td className="hidden px-3 py-3 md:table-cell">
                        <StatusBadge status={d.status} />
                      </td>
                      <td className="px-4 py-3">
                        <div className="flex justify-end gap-1">
                          <Button variant="ghost" size="icon-sm" title="Verify DNS & certificate (live TLS)" onClick={() => verifyMut.mutate(d)} loading={verifyMut.isPending && verifyMut.variables?.id === d.id} disabled={!can("operate")}>
                            <RefreshCw />
                          </Button>
                          <Button variant="ghost" size="icon-sm" title="Apply proxy configuration" onClick={() => applyMut.mutate(d)} loading={applyMut.isPending && applyMut.variables?.id === d.id} disabled={!can("operate")}>
                            <Zap />
                          </Button>
                          <Button
                            variant="ghost"
                            size="icon-sm"
                            title="Edit domain"
                            onClick={() => {
                              setEditing(d);
                              setDialogOpen(true);
                            }}
                            disabled={!can("manage")}
                          >
                            <Pencil />
                          </Button>
                          <Button variant="ghost" size="icon-sm" className={cn("hover:text-destructive")} title="Delete domain" onClick={() => setDeleting(d)} disabled={!can("manage")}>
                            <Trash2 />
                          </Button>
                        </div>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
      </Card>

      <DomainDialog open={dialogOpen} onOpenChange={setDialogOpen} domain={editing} defaultApplicationId={appId} onSaved={invalidate} />
      <ConfirmDialog
        open={!!deleting}
        onOpenChange={(o) => !o && setDeleting(null)}
        title={`Delete ${deleting?.domain ?? "domain"}?`}
        description="The route is removed from the reverse proxy on the node and the domain is detached. Certificates managed by Caddy are removed automatically."
        confirmLabel="Delete domain"
        destructive
        loading={deleteMut.isPending}
        onConfirm={() => deleting && deleteMut.mutate(deleting)}
      />
    </div>
  );
}

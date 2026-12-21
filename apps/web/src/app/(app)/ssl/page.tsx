"use client";

import * as React from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { CheckCircle2, Clock, FileKey2, RefreshCw, ShieldAlert, ShieldCheck, Trash2, Upload } from "lucide-react";
import { toast } from "sonner";
import {
  Badge,
  Button,
  Card,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  Field,
  Input,
  Textarea,
  formatDate,
} from "@lowkey/ui";
import type { SSLCertificate } from "@lowkey/types";
import { CodeBlock } from "@/components/code-block";
import { ConfirmDialog, EmptyState, ErrorState, FormError, PageHeader, StatusBadge, TableSkeleton } from "@/components/shared";
import { ApiError, apiDelete, apiGet, apiPost, errorMessage } from "@/lib/api";

function daysUntil(iso: string | null): number | null {
  if (!iso) return null;
  return Math.ceil((new Date(iso).getTime() - Date.now()) / 86_400_000);
}

function ImportCertificateDialog({ open, onOpenChange }: { open: boolean; onOpenChange: (o: boolean) => void }) {
  const qc = useQueryClient();
  const [form, setForm] = React.useState({ domain: "", certificate_pem: "", private_key_pem: "", chain_pem: "" });
  const [error, setError] = React.useState<unknown>(null);
  const fields = error instanceof ApiError ? (error.fields ?? {}) : {};

  React.useEffect(() => {
    if (open) {
      setForm({ domain: "", certificate_pem: "", private_key_pem: "", chain_pem: "" });
      setError(null);
    }
  }, [open]);

  const mut = useMutation({
    mutationFn: () => apiPost("/ssl/certificates", form),
    onSuccess: () => {
      toast.success("Certificate imported", { description: "Assign it to a domain with SSL mode 'Imported certificate'." });
      void qc.invalidateQueries({ queryKey: ["ssl"] });
      onOpenChange(false);
    },
    onError: (e) => setError(e),
  });

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent size="lg" className="max-h-[92vh]">
        <DialogHeader>
          <DialogTitle>Import TLS certificate</DialogTitle>
          <DialogDescription>
            Upload a PEM certificate and its matching private key. Wildcard certificates (<code className="font-mono">*.example.com</code>) are supported. The private key is encrypted at rest with AES-256-GCM and only sent to nodes that serve the domain.
          </DialogDescription>
        </DialogHeader>
        <form
          className="space-y-4"
          onSubmit={(e) => {
            e.preventDefault();
            setError(null);
            mut.mutate();
          }}
        >
          {error ? <FormError error={error} /> : null}
          <Field label="Domain" htmlFor="cert-domain" error={fields.domain} required hint="Must be covered by the certificate's SAN (wildcards allowed).">
            <Input id="cert-domain" value={form.domain} onChange={(e) => setForm((s) => ({ ...s, domain: e.target.value }))} placeholder="app.example.com or *.example.com" className="font-mono text-[12.5px]" />
          </Field>
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label="Certificate (PEM)" htmlFor="cert-pem" error={fields.certificate_pem} required>
              <Textarea id="cert-pem" rows={5} value={form.certificate_pem} onChange={(e) => setForm((s) => ({ ...s, certificate_pem: e.target.value }))} placeholder="-----BEGIN CERTIFICATE-----" className="font-mono text-[11.5px]" />
            </Field>
            <Field label="Private key (PEM)" htmlFor="key-pem" error={fields.private_key_pem} required>
              <Textarea id="key-pem" rows={5} value={form.private_key_pem} onChange={(e) => setForm((s) => ({ ...s, private_key_pem: e.target.value }))} placeholder="-----BEGIN PRIVATE KEY-----" className="font-mono text-[11.5px]" />
            </Field>
          </div>
          <Field label="Intermediate chain (PEM, optional)" htmlFor="chain-pem" error={fields.chain_pem} hint="Needed when the certificate was issued by an intermediate CA (most commercial CAs).">
            <Textarea id="chain-pem" rows={3} value={form.chain_pem} onChange={(e) => setForm((s) => ({ ...s, chain_pem: e.target.value }))} placeholder="-----BEGIN CERTIFICATE-----" className="font-mono text-[11.5px]" />
          </Field>
          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
              Cancel
            </Button>
            <Button type="submit" loading={mut.isPending}>
              <Upload /> Import certificate
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

export default function SSLPage() {
  const qc = useQueryClient();
  const [importOpen, setImportOpen] = React.useState(false);
  const [deleting, setDeleting] = React.useState<SSLCertificate | null>(null);
  const [viewing, setViewing] = React.useState<SSLCertificate | null>(null);

  const { data: me } = useQuery({ queryKey: ["me"], queryFn: () => apiGet<{ permissions: string[] }>("/auth/me"), staleTime: 30_000 });
  const can = (p: string) => (me?.permissions ?? []).includes(p);

  const { data, isLoading, error, refetch, isFetching } = useQuery({
    queryKey: ["ssl", "certificates"],
    queryFn: () => apiGet<{ certificates: SSLCertificate[] }>("/ssl/certificates"),
    refetchInterval: 60_000,
  });
  const { data: detail } = useQuery({
    queryKey: ["ssl", "certificates", viewing?.id],
    queryFn: () => apiGet<{ certificate: SSLCertificate; domains: { id: string; domain: string; status: string }[] }>(`/ssl/certificates/${viewing?.id}`),
    enabled: !!viewing,
  });

  const renewMut = useMutation({
    mutationFn: (c: SSLCertificate) => apiPost<{ note?: string; verified?: boolean }>(`/ssl/certificates/${c.id}/renew`),
    onSuccess: (res) => {
      if (res.verified) toast.success("Certificate verified live", { description: res.note });
      else toast.success("Certificate configuration re-applied", { description: res.note });
      void qc.invalidateQueries({ queryKey: ["ssl"] });
      void qc.invalidateQueries({ queryKey: ["domains"] });
    },
    onError: (e) => toast.error(errorMessage(e)),
  });
  const verifyMut = useMutation({
    mutationFn: (c: SSLCertificate) => apiPost<{ verified: boolean; message?: string }>(`/ssl/certificates/${c.id}/verify`),
    onSuccess: (res) => {
      if (res.verified) toast.success("Certificate verified live", { description: res.message });
      else toast.warning("Certificate not verified yet", { description: res.message });
      void qc.invalidateQueries({ queryKey: ["ssl"] });
      void qc.invalidateQueries({ queryKey: ["domains"] });
    },
    onError: (e) => toast.error(errorMessage(e)),
  });
  const deleteMut = useMutation({
    mutationFn: (c: SSLCertificate) => apiDelete(`/ssl/certificates/${c.id}`),
    onSuccess: () => {
      toast.success("Certificate deleted");
      setDeleting(null);
      void qc.invalidateQueries({ queryKey: ["ssl"] });
    },
    onError: (e) => {
      toast.error(errorMessage(e));
      setDeleting(null);
    },
  });

  const certs = data?.certificates ?? [];
  const managed = certs.filter((c) => c.provider === "letsencrypt");
  const expiring = certs.filter((c) => {
    const d = daysUntil(c.not_after);
    return c.not_after && d !== null && d <= 14;
  });

  return (
    <div className="lk-enter">
      <PageHeader
        title="SSL Certificates"
        description="Automatic Let's Encrypt certificates issued and renewed by Caddy for managed domains, plus imported custom and wildcard certificates."
        actions={
          <>
            <Button variant="outline" size="sm" onClick={() => void refetch()} loading={isFetching}>
              <RefreshCw /> Refresh
            </Button>
            <Button size="sm" onClick={() => setImportOpen(true)} disabled={!can("manage")}>
              <Upload /> Import certificate
            </Button>
          </>
        }
      />

      <div className="mb-5 grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
        <Card className="p-4">
          <div className="flex items-center gap-2 text-[12px] text-muted-foreground">
            <ShieldCheck className="size-3.5 text-success" /> Managed by Caddy
          </div>
          <div className="mt-1.5 text-[22px] font-semibold tabular-nums">{managed.length}</div>
          <div className="text-[11.5px] text-muted-foreground">ACME certificates, renewed before expiry</div>
        </Card>
        <Card className="p-4">
          <div className="flex items-center gap-2 text-[12px] text-muted-foreground">
            <FileKey2 className="size-3.5 text-primary" /> Imported
          </div>
          <div className="mt-1.5 text-[22px] font-semibold tabular-nums">{certs.length - managed.length}</div>
          <div className="text-[11.5px] text-muted-foreground">custom or wildcard certificates</div>
        </Card>
        <Card className="p-4">
          <div className="flex items-center gap-2 text-[12px] text-muted-foreground">
            <Clock className="size-3.5 text-warning" /> Expiring within 14 days
          </div>
          <div className="mt-1.5 text-[22px] font-semibold tabular-nums">{expiring.length}</div>
          <div className="text-[11.5px] text-muted-foreground">alerts are raised automatically</div>
        </Card>
        <Card className="p-4">
          <div className="flex items-center gap-2 text-[12px] text-muted-foreground">
            <ShieldAlert className="size-3.5 text-destructive" /> Expired
          </div>
          <div className="mt-1.5 text-[22px] font-semibold tabular-nums">{certs.filter((c) => c.status === "expired").length}</div>
          <div className="text-[11.5px] text-muted-foreground">replace or re-apply immediately</div>
        </Card>
      </div>

      {error ? (
        <ErrorState error={error} onRetry={() => void refetch()} />
      ) : isLoading ? (
        <TableSkeleton rows={4} cols={5} />
      ) : certs.length === 0 ? (
        <EmptyState
          icon={ShieldCheck}
          title="No certificates yet"
          description="Add a domain with automatic HTTPS and Caddy will obtain a Let's Encrypt certificate as soon as DNS points to the node. You can also import an existing certificate."
          action={
            <Button onClick={() => setImportOpen(true)} disabled={!can("manage")}>
              <Upload /> Import certificate
            </Button>
          }
        />
      ) : (
        <Card>
          <div className="overflow-x-auto">
            <table className="w-full text-left text-[13px]">
              <thead>
                <tr className="border-b border-border/70 text-[11px] uppercase tracking-wider text-muted-foreground">
                  <th className="px-4 py-2.5 font-medium">Domain</th>
                  <th className="px-3 py-2.5 font-medium">Provider</th>
                  <th className="px-3 py-2.5 font-medium">Status</th>
                  <th className="hidden px-3 py-2.5 font-medium md:table-cell">Valid until</th>
                  <th className="hidden px-3 py-2.5 text-center font-medium lg:table-cell">Domains</th>
                  <th className="px-4 py-2.5 text-right font-medium">Actions</th>
                </tr>
              </thead>
              <tbody>
                {certs.map((c) => {
                  const days = daysUntil(c.not_after);
                  return (
                    <tr key={c.id} className="border-b border-border/50 last:border-0 hover:bg-muted/30">
                      <td className="px-4 py-3">
                        <div className="flex items-center gap-2 font-mono text-[12.5px] font-medium">
                          <ShieldCheck className="size-3.5 text-primary" /> {c.domain}
                        </div>
                        {c.last_error ? <div className="mt-1 max-w-[320px] truncate text-[11.5px] text-destructive">{c.last_error}</div> : null}
                      </td>
                      <td className="px-3 py-3">
                        {c.provider === "letsencrypt" ? (
                          <Badge variant="default">Let&apos;s Encrypt (Caddy)</Badge>
                        ) : (
                          <Badge variant="secondary">Imported</Badge>
                        )}
                        {c.provider === "letsencrypt" ? <div className="mt-1 text-[11px] text-muted-foreground">{c.challenge} · auto-renew {c.auto_renew ? "on" : "off"}</div> : null}
                      </td>
                      <td className="px-3 py-3">
                        <StatusBadge status={c.status} />
                        <div className="mt-1 text-[11px]">
                          {c.verified ? (
                            <span className="inline-flex items-center gap-1 text-success">
                              <CheckCircle2 className="size-3" /> Live verified
                            </span>
                          ) : c.checked_at ? (
                            <span className="inline-flex items-center gap-1 text-warning">
                              <ShieldAlert className="size-3" /> Not verified live
                            </span>
                          ) : (
                            <span className="text-muted-foreground">live check pending</span>
                          )}
                        </div>
                        {c.checked_at ? <div className="mt-0.5 text-[11px] text-muted-foreground">checked {formatDate(c.checked_at)}</div> : null}
                      </td>
                      <td className="hidden px-3 py-3 md:table-cell">
                        {c.not_after ? (
                          <>
                            <div className="text-[12.5px]">{formatDate(c.not_after)}</div>
                            <div className={`text-[11.5px] ${days !== null && days <= 14 ? "text-warning" : "text-muted-foreground"}`}>{days !== null ? (days < 0 ? `expired ${-days} days ago` : `${days} days remaining`) : ""}</div>
                          </>
                        ) : (
                          <span className="text-[12px] text-muted-foreground">{c.provider === "letsencrypt" ? "issued on first HTTPS request" : "—"}</span>
                        )}
                      </td>
                      <td className="hidden px-3 py-3 text-center lg:table-cell">
                        <span className="font-mono text-[12px]">{c.domain_count ?? 0}</span>
                      </td>
                      <td className="px-4 py-3">
                        <div className="flex justify-end gap-1">
                          <Button variant="ghost" size="sm" onClick={() => setViewing(c)}>
                            Details
                          </Button>
                          <Button variant="ghost" size="icon-sm" title="Verify served certificate (live TLS)" onClick={() => verifyMut.mutate(c)} loading={verifyMut.isPending && verifyMut.variables?.id === c.id} disabled={!can("operate")}>
                            <ShieldCheck />
                          </Button>
                          {c.provider === "letsencrypt" ? (
                            <Button variant="ghost" size="icon-sm" title="Re-apply & refresh status" onClick={() => renewMut.mutate(c)} loading={renewMut.isPending && renewMut.variables?.id === c.id} disabled={!can("operate")}>
                              <RefreshCw />
                            </Button>
                          ) : (
                            <Button variant="ghost" size="icon-sm" title="Delete certificate" className="hover:text-destructive" onClick={() => setDeleting(c)} disabled={!can("manage") || (c.domain_count ?? 0) > 0}>
                              <Trash2 />
                            </Button>
                          )}
                        </div>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        </Card>
      )}

      <div className="mt-5 grid gap-4 md:grid-cols-2">
        <div className="rounded-xl border border-border bg-card p-4">
          <div className="text-[13px] font-semibold">How automatic certificates work</div>
          <p className="mt-1.5 text-[12.5px] leading-relaxed text-muted-foreground">
            With SSL mode <span className="font-medium text-foreground">Automatic HTTPS</span> or <span className="font-medium text-foreground">Let&apos;s Encrypt</span>, Caddy performs HTTP-01 or TLS-ALPN challenges on ports 80/443, stores certificates in its data directory and renews them automatically. The control plane scans issued certificates and raises expiry alerts.
          </p>
        </div>
        <div className="rounded-xl border border-border bg-card p-4">
          <div className="text-[13px] font-semibold">Wildcards & DNS-01</div>
          <p className="mt-1.5 text-[12.5px] leading-relaxed text-muted-foreground">
            Wildcard issuance (<span className="font-mono text-[11.5px]">*.example.com</span>) needs a DNS-01 challenge and a Caddy build with your DNS provider&apos;s module, which is outside the bundled standard Caddy image. Import a wildcard certificate here and select it on the domain instead.
          </p>
        </div>
      </div>

      <ImportCertificateDialog open={importOpen} onOpenChange={setImportOpen} />
      <ConfirmDialog
        open={!!deleting}
        onOpenChange={(o) => !o && setDeleting(null)}
        title={`Delete certificate for ${deleting?.domain ?? ""}?`}
        description="The certificate and its encrypted private key are removed from the platform. Domains using it must be detached first."
        confirmLabel="Delete certificate"
        destructive
        loading={deleteMut.isPending}
        onConfirm={() => deleting && deleteMut.mutate(deleting)}
      />
      <Dialog open={!!viewing} onOpenChange={(o) => !o && setViewing(null)}>
        <DialogContent size="lg">
          {viewing ? (
            <>
              <DialogHeader>
                <DialogTitle className="font-mono text-[15px]">{viewing.domain}</DialogTitle>
                <DialogDescription>
                  {viewing.provider === "letsencrypt" ? "Managed by Caddy (ACME)" : "Imported certificate"} · issued {viewing.issued_at ? formatDate(viewing.issued_at) : "on first request"}
                </DialogDescription>
              </DialogHeader>
              <div className="grid grid-cols-2 gap-3 text-[13px]">
                <div className="rounded-lg border border-border p-3">
                  <div className="text-[11px] uppercase tracking-wider text-muted-foreground">Status</div>
                  <div className="mt-1.5">
                    <StatusBadge status={viewing.status} />
                  </div>
                </div>
                <div className="rounded-lg border border-border p-3">
                  <div className="text-[11px] uppercase tracking-wider text-muted-foreground">Expires</div>
                  <div className="mt-1.5">{viewing.not_after ? formatDate(viewing.not_after) : "—"}</div>
                </div>
              </div>
              <div className="grid grid-cols-2 gap-3 text-[13px]">
                <div className="rounded-lg border border-border p-3">
                  <div className="text-[11px] uppercase tracking-wider text-muted-foreground">Live TLS check</div>
                  <div className="mt-1.5">
                    {viewing.verified ? (
                      <Badge variant="success">
                        <CheckCircle2 className="size-3" /> Verified
                      </Badge>
                    ) : (
                      <Badge variant={viewing.checked_at ? "destructive" : "muted"}>{viewing.checked_at ? "Not verified" : "Pending"}</Badge>
                    )}
                  </div>
                  <div className="mt-1 text-[11.5px] text-muted-foreground">{viewing.checked_at ? `checked ${formatDate(viewing.checked_at)}` : "not checked yet"}</div>
                </div>
                <div className="rounded-lg border border-border p-3">
                  <div className="text-[11px] uppercase tracking-wider text-muted-foreground">Issuer</div>
                  <div className="mt-1.5 break-all text-[12.5px]">{viewing.issuer ?? "—"}</div>
                </div>
              </div>
              <div>
                <div className="mb-1.5 text-[11px] font-semibold uppercase tracking-wider text-muted-foreground">Domains using this certificate</div>
                {(detail?.domains ?? []).length === 0 ? (
                  <p className="text-[12.5px] text-muted-foreground">Not attached to any domain yet.</p>
                ) : (
                  <div className="flex flex-wrap gap-1.5">
                    {detail!.domains.map((d) => (
                      <Badge key={d.id} variant="outline" className="font-mono">
                        {d.domain}
                      </Badge>
                    ))}
                  </div>
                )}
              </div>
              {viewing.last_error ? <CodeBlock code={viewing.last_error} maxHeight={140} /> : null}
            </>
          ) : null}
        </DialogContent>
      </Dialog>
    </div>
  );
}

export { CheckCircle2 };

"use client";

import * as React from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Controller, useForm } from "react-hook-form";
import { zodResolver } from "@hookform/resolvers/zod";
import { z } from "zod";
import { toast } from "sonner";
import {
  Alert,
  AlertDescription,
  AlertTitle,
  Button,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  Field,
  Input,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  Textarea,
} from "@lowkey/ui";
import type { ApplicationListItem, DomainWithMeta, SSLCertificate } from "@lowkey/types";
import { FormError } from "@/components/shared";
import { ApiError, apiGet, apiPatch, apiPost } from "@/lib/api";

const schema = z.object({
  domain: z.string().trim().min(4, "Enter a domain, e.g. app.example.com or *.example.com."),
  application_id: z.string().optional(),
  ssl_mode: z.enum(["auto", "letsencrypt", "custom", "none"]),
  certificate_id: z.string().optional(),
  upstream_url: z.string().optional(),
  upstream_port: z.string().optional(),
  redirect_to: z.string().optional(),
  redirect_code: z.coerce.number().int().optional(),
  body_limit_mb: z.coerce.number().int().min(0).max(1024).optional(),
  timeout_sec: z.coerce.number().int().min(0).max(600).optional(),
  headers_text: z.string().optional(),
  basic_auth_username: z.string().optional(),
  basic_auth_password: z.string().optional(),
});
type FormInput = z.input<typeof schema>;
type FormOutput = z.output<typeof schema>;

function parseHeaders(text: string | undefined): { headers: Record<string, string>; error?: string } {
  const headers: Record<string, string> = {};
  for (const raw of (text ?? "").split("\n")) {
    const line = raw.trim();
    if (!line) continue;
    const idx = line.indexOf(":");
    if (idx <= 0) return { headers, error: `Use "Header-Name: value" format (problem line: ${line})` };
    headers[line.slice(0, idx).trim()] = line.slice(idx + 1).trim();
  }
  return { headers };
}

function initialFor(domain: DomainWithMeta | null | undefined, defaultApplicationId?: string): FormInput {
  const pc = (domain?.proxy_config ?? {}) as { headers?: Record<string, string>; body_limit_mb?: number; timeout_sec?: number; basic_auth?: { username?: string } };
  return {
    domain: domain?.domain ?? "",
    application_id: domain?.application_id ?? defaultApplicationId ?? "",
    ssl_mode: (domain?.ssl_mode as FormInput["ssl_mode"]) ?? "auto",
    certificate_id: domain?.certificate_id ?? "",
    upstream_url: domain?.upstream_url ?? "",
    upstream_port: domain?.upstream_port ? String(domain.upstream_port) : "",
    redirect_to: domain?.redirect_to ?? "",
    redirect_code: domain?.redirect_code ?? 308,
    body_limit_mb: pc.body_limit_mb ?? 0,
    timeout_sec: pc.timeout_sec ?? 0,
    headers_text: pc.headers ? Object.entries(pc.headers).map(([k, v]) => `${k}: ${v}`).join("\n") : "",
    basic_auth_username: pc.basic_auth?.username ?? "",
    basic_auth_password: "",
  };
}

export function DomainDialog({
  open,
  onOpenChange,
  domain,
  defaultApplicationId,
  defaultSSLMode,
  onSaved,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  domain?: DomainWithMeta | null;
  defaultApplicationId?: string;
  defaultSSLMode?: FormInput["ssl_mode"];
  onSaved?: () => void;
}) {
  const qc = useQueryClient();
  const editing = !!domain;
  const [formError, setFormError] = React.useState<unknown>(null);

  const { data: appsData } = useQuery({ queryKey: ["applications"], queryFn: () => apiGet<{ applications: ApplicationListItem[] }>("/applications"), enabled: open });
  const { data: certsData } = useQuery({ queryKey: ["ssl", "certificates"], queryFn: () => apiGet<{ certificates: SSLCertificate[] }>("/ssl/certificates"), enabled: open });

  const {
    register,
    handleSubmit,
    watch,
    control,
    reset,
    setError,
    formState: { errors, isSubmitting },
  } = useForm<FormInput, unknown, FormOutput>({
    resolver: zodResolver(schema),
    defaultValues: initialFor(domain, defaultApplicationId),
  });

  React.useEffect(() => {
    if (open) {
      const base = initialFor(domain, defaultApplicationId);
      if (defaultSSLMode && !domain) base.ssl_mode = defaultSSLMode;
      reset(base);
      setFormError(null);
    }
  }, [open, domain, defaultApplicationId, defaultSSLMode, reset]);

  const sslMode = watch("ssl_mode");
  const appId = watch("application_id");
  const customCerts = (certsData?.certificates ?? []).filter((c) => c.provider === "custom");
  const managedCerts = (certsData?.certificates ?? []).filter((c) => c.provider === "letsencrypt" && c.domain === domain?.domain);

  const submit = async (v: FormOutput) => {
    setFormError(null);
    const { headers, error } = parseHeaders(v.headers_text);
    if (error) {
      setError("headers_text", { message: error });
      return;
    }
    const proxy_config: Record<string, unknown> = {
      headers: Object.keys(headers).length > 0 ? headers : undefined,
      body_limit_mb: v.body_limit_mb || 0,
      timeout_sec: v.timeout_sec || 0,
    };
    if (v.basic_auth_username) {
      proxy_config.basic_auth = { username: v.basic_auth_username.trim(), password: v.basic_auth_password ?? "" };
    }
    const body = {
      domain: v.domain.trim().toLowerCase(),
      application_id: v.application_id ?? "",
      ssl_mode: v.ssl_mode,
      certificate_id: v.ssl_mode === "custom" ? (v.certificate_id ?? "") : "",
      upstream_url: (v.upstream_url ?? "").trim(),
      upstream_port: v.upstream_port ? Number(v.upstream_port) : 0,
      redirect_to: (v.redirect_to ?? "").trim(),
      redirect_code: v.redirect_code || 308,
      proxy_config,
    };
    try {
      if (editing && domain) await apiPatch(`/domains/${domain.id}`, body);
      else await apiPost("/domains", body);
      toast.success(editing ? "Domain updated" : "Domain added", { description: "The reverse proxy configuration was pushed to the node." });
      void qc.invalidateQueries({ queryKey: ["domains"] });
      void qc.invalidateQueries({ queryKey: ["ssl"] });
      void qc.invalidateQueries({ queryKey: ["proxy"] });
      void qc.invalidateQueries({ queryKey: ["networking"] });
      if (domain?.application_id) void qc.invalidateQueries({ queryKey: ["applications", domain.application_id] });
      if (defaultApplicationId) void qc.invalidateQueries({ queryKey: ["applications", defaultApplicationId] });
      onOpenChange(false);
      onSaved?.();
    } catch (err) {
      if (err instanceof ApiError && err.fields) {
        for (const [k, msg] of Object.entries(err.fields)) {
          if (k in v) setError(k as keyof FormInput, { type: "server", message: msg });
        }
        setFormError(new ApiError(err.status, err.code, Object.values(err.fields).join(" ")));
      } else setFormError(err);
    }
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent size="lg" className="max-h-[92vh]">
        <DialogHeader>
          <DialogTitle>{editing ? `Edit ${domain?.domain}` : "Add domain"}</DialogTitle>
          <DialogDescription>Domains are served by Caddy on the application&apos;s node. DNS verification and certificates are managed automatically where possible.</DialogDescription>
        </DialogHeader>
        <form onSubmit={handleSubmit(submit)} className="space-y-4" noValidate>
          {formError ? <FormError error={formError} /> : null}
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label="Domain" htmlFor="domain" error={errors.domain?.message} required hint="Wildcard domains (*.example.com) require an imported certificate.">
              <Input id="domain" placeholder="app.example.com" {...register("domain")} aria-invalid={!!errors.domain} className="font-mono text-[12.5px]" />
            </Field>
            <Field label="Application" hint="Traffic is load-balanced across the app's healthy replicas.">
              <Controller
                control={control}
                name="application_id"
                render={({ field }) => (
                  <Select value={field.value || "__none__"} onValueChange={(val) => field.onChange(val === "__none__" ? "" : val)}>
                    <SelectTrigger>
                      <SelectValue placeholder="Select an application" />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="__none__">None (upstream URL or redirect only)</SelectItem>
                      {(appsData?.applications ?? []).map((a) => (
                        <SelectItem key={a.id} value={a.id}>
                          {a.name} · {a.project_name}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                )}
              />
            </Field>
          </div>

          {!appId ? (
            <div className="grid gap-4 rounded-lg border border-border bg-background/40 p-3.5 sm:grid-cols-2">
              <Field label="Upstream URL (optional)" htmlFor="upstream_url" hint="Loopback or internal service, e.g. http://127.0.0.1:8081 or http://service:3000 (Compose stacks).">
                <Input id="upstream_url" placeholder="http://127.0.0.1:8081" {...register("upstream_url")} className="font-mono text-[12.5px]" />
              </Field>
              <Field label="Upstream port (optional)" htmlFor="upstream_port" hint="Loopback port published by a Compose service.">
                <Input id="upstream_port" type="number" placeholder="8081" {...register("upstream_port")} />
              </Field>
              <Field label="Redirect to (optional)" htmlFor="redirect_to" hint="Redirect all requests instead of proxying. Use /path or https://… (append {uri} to keep the path)." className="sm:col-span-2">
                <Input id="redirect_to" placeholder="https://www.example.com{uri}" {...register("redirect_to")} />
              </Field>
            </div>
          ) : null}

          <div className="grid gap-4 sm:grid-cols-2">
            <Field label="SSL / HTTPS">
              <Controller
                control={control}
                name="ssl_mode"
                render={({ field }) => (
                  <Select value={field.value} onValueChange={field.onChange}>
                    <SelectTrigger>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="auto">Automatic HTTPS (Let&apos;s Encrypt via Caddy)</SelectItem>
                      <SelectItem value="letsencrypt">Let&apos;s Encrypt (HTTP-01 / TLS-ALPN)</SelectItem>
                      <SelectItem value="custom">Imported certificate</SelectItem>
                      <SelectItem value="none">HTTP only (no TLS)</SelectItem>
                    </SelectContent>
                  </Select>
                )}
              />
            </Field>
            {sslMode === "custom" ? (
              <Field label="Certificate" error={errors.certificate_id?.message} required hint="Import certificates under Domains & Security → SSL Certificates.">
                <Controller
                  control={control}
                  name="certificate_id"
                  render={({ field }) => (
                    <Select value={field.value || undefined} onValueChange={field.onChange}>
                      <SelectTrigger>
                        <SelectValue placeholder="Select an imported certificate" />
                      </SelectTrigger>
                      <SelectContent>
                        {customCerts.length === 0 ? (
                          <SelectItem value="__none__" disabled>
                            No imported certificates yet
                          </SelectItem>
                        ) : (
                          customCerts.map((c) => (
                            <SelectItem key={c.id} value={c.id}>
                              {c.domain} · expires {c.not_after ? new Date(c.not_after).toLocaleDateString() : "—"}
                            </SelectItem>
                          ))
                        )}
                      </SelectContent>
                    </Select>
                  )}
                />
              </Field>
            ) : null}
            {sslMode === "auto" || sslMode === "letsencrypt" ? (
              <Field label="Certificate record" hint="Certificate issuance and renewal are handled by Caddy as soon as DNS points to the node.">
                <div className="flex h-9 items-center rounded-lg border border-dashed border-border px-3 text-[12.5px] text-muted-foreground">
                  {managedCerts[0] ? `Managed certificate · ${managedCerts[0].status}` : editing ? "Managed certificate (renewed automatically)" : "Created automatically with the domain"}
                </div>
              </Field>
            ) : null}
          </div>

          <details className="group rounded-lg border border-border bg-background/40">
            <summary className="cursor-pointer select-none px-3.5 py-2.5 text-[13px] font-medium">Advanced proxy settings</summary>
            <div className="grid gap-4 border-t border-border/70 p-3.5 sm:grid-cols-2">
              <Field label="Request body limit (MB)" htmlFor="body_limit_mb" hint="0 = unlimited (Caddy default).">
                <Input id="body_limit_mb" type="number" min={0} {...register("body_limit_mb")} />
              </Field>
              <Field label="Upstream timeout (seconds)" htmlFor="timeout_sec" hint="Response header & dial timeout. 0 = default.">
                <Input id="timeout_sec" type="number" min={0} {...register("timeout_sec")} />
              </Field>
              <Field label="Custom response headers" htmlFor="headers_text" hint="One per line: Header-Name: value" className="sm:col-span-2">
                <Textarea id="headers_text" rows={2} placeholder="X-Frame-Options: SAMEORIGIN" className="font-mono text-[12.5px]" {...register("headers_text")} />
              </Field>
              <Field label="Basic auth username" htmlFor="basic_auth_username" hint="Protect this domain with HTTP basic authentication.">
                <Input id="basic_auth_username" autoComplete="off" {...register("basic_auth_username")} />
              </Field>
              <Field label="Basic auth password" htmlFor="basic_auth_password" error={errors.basic_auth_password?.message} hint={editing ? "Leave blank to keep the existing password." : "8–128 characters. Stored as a bcrypt hash."}>
                <Input id="basic_auth_password" type="password" autoComplete="new-password" {...register("basic_auth_password")} />
              </Field>
              <p className="text-[11.5px] text-muted-foreground sm:col-span-2">WebSocket upgrades pass through automatically. Rate limiting is not available in the bundled Caddy build.</p>
            </div>
          </details>

          <Alert>
            <div>
              <AlertTitle>DNS requirements</AlertTitle>
              <AlertDescription>
                Create an A record (or AAAA) for this domain pointing to the node&apos;s public IP, or a CNAME to a hostname resolving there. Verify propagation from the Domains page.
              </AlertDescription>
            </div>
          </Alert>

          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)} disabled={isSubmitting}>
              Cancel
            </Button>
            <Button type="submit" loading={isSubmitting}>
              {editing ? "Save domain" : "Add domain"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

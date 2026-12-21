"use client";

import * as React from "react";
import Link from "next/link";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { BookOpen, CheckCircle2, Code2, Copy, KeyRound, Pencil, Plus, RefreshCw, Send, Trash2, Webhook as WebhookIcon, XCircle } from "lucide-react";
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
  Checkbox,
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
  Switch,
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
  formatDate,
  timeAgo,
} from "@lowkey/ui";
import type { ApiToken, Webhook, WebhookDelivery } from "@lowkey/types";
import { CodeBlock } from "@/components/code-block";
import { ConfirmDialog, EmptyState, ErrorState, FormError, PageHeader, StatusBadge, TableSkeleton } from "@/components/shared";
import { apiDelete, apiGet, apiPatch, apiPost, errorMessage, qs } from "@/lib/api";

const SCOPES = [
  { value: "read", label: "read", hint: "Read projects, applications, deployments, logs and infrastructure state." },
  { value: "deploy", label: "deploy", hint: "Everything in read, plus deployments, rollbacks and workload operations (start/stop/restart, backups, restores, env vars, files)." },
  { value: "admin", label: "admin", hint: "Full access including creating/deleting resources, administrators, integrations and security settings. Only owners and admins can issue this scope." },
];

const EVENT_OPTIONS = [
  { value: "*", label: "All events" },
  { value: "deployment.succeeded", label: "Deployment succeeded" },
  { value: "deployment.failed", label: "Deployment failed" },
  { value: "backup.succeeded", label: "Backup succeeded" },
  { value: "backup.failed", label: "Backup failed" },
  { value: "restore.succeeded", label: "Restore succeeded" },
  { value: "restore.failed", label: "Restore failed" },
  { value: "cron.succeeded", label: "Cron job succeeded" },
  { value: "cron.failed", label: "Cron job failed" },
  { value: "alert.triggered", label: "Alert triggered" },
  { value: "alert.resolved", label: "Alert resolved" },
];

function eventLabel(ev: string): string {
  return EVENT_OPTIONS.find((e) => e.value === ev)?.label ?? ev;
}

function TokensTab({ can }: { can: (p: string) => boolean }) {
  const qc = useQueryClient();
  const [createOpen, setCreateOpen] = React.useState(false);
  const [name, setName] = React.useState("");
  const [scopes, setScopes] = React.useState<string[]>(["read"]);
  const [expires, setExpires] = React.useState("90");
  const [formError, setFormError] = React.useState<unknown>(null);
  const [created, setCreated] = React.useState<{ token: string; api_token: ApiToken } | null>(null);
  const [revoking, setRevoking] = React.useState<ApiToken | null>(null);

  const { data: me } = useQuery({ queryKey: ["me"], queryFn: () => apiGet<{ auth_method: string }>("/auth/me"), staleTime: 30_000 });
  const { data, isLoading, error, refetch, isFetching } = useQuery({ queryKey: ["api-tokens"], queryFn: () => apiGet<{ api_tokens: ApiToken[] }>("/auth/api-tokens") });
  const tokens = data?.api_tokens ?? [];

  const createMut = useMutation({
    mutationFn: () =>
      apiPost<{ token: string; api_token: ApiToken }>("/auth/api-tokens", {
        name: name.trim(),
        scopes,
        expires_in_days: Number(expires) || 0,
      }),
    onSuccess: (res) => {
      setCreated(res);
      setCreateOpen(false);
      void qc.invalidateQueries({ queryKey: ["api-tokens"] });
    },
    onError: (e) => setFormError(e),
  });
  const revokeMut = useMutation({
    mutationFn: (t: ApiToken) => apiDelete(`/auth/api-tokens/${t.id}`),
    onSuccess: () => {
      toast.success("API token revoked");
      setRevoking(null);
      void qc.invalidateQueries({ queryKey: ["api-tokens"] });
    },
    onError: (e) => {
      toast.error(errorMessage(e));
      setRevoking(null);
    },
  });

  const fields = formError instanceof Error && "fields" in formError ? ((formError as { fields?: Record<string, string> }).fields ?? {}) : {};
  const toggleScope = (s: string) => setScopes((cur) => (cur.includes(s) ? cur.filter((x) => x !== s) : [...cur, s]));
  const sessionOnly = me?.auth_method === "session";

  return (
    <div className="space-y-5">
      <Alert>
        <div>
          <AlertTitle>Using the API</AlertTitle>
          <AlertDescription>
            Send <code className="rounded bg-muted px-1 font-mono text-[11.5px]">Authorization: Bearer lk_…</code> with each request. API tokens are scoped, can expire, and bypass CSRF because they are not sent automatically by browsers. Full request and response schemas are in the{" "}
            <a href="/api/v1/openapi.yaml" target="_blank" rel="noreferrer" className="font-medium text-primary hover:underline">
              OpenAPI specification
            </a>
            .
          </AlertDescription>
        </div>
      </Alert>

      <Card>
        <CardHeader className="flex-row items-center justify-between gap-3">
          <div>
            <CardTitle className="flex items-center gap-2 text-[15px]">
              <KeyRound className="size-4 text-primary" /> API tokens
            </CardTitle>
            <CardDescription>Long-lived credentials for the CLI, CI pipelines and integrations. Only a hash is stored; the token is shown once.</CardDescription>
          </div>
          <div className="flex shrink-0 gap-2">
            <Button variant="outline" size="sm" onClick={() => void refetch()} loading={isFetching}>
              <RefreshCw /> Refresh
            </Button>
            <Button
              size="sm"
              disabled={!sessionOnly}
              title={!sessionOnly ? "Create tokens from a browser session" : undefined}
              onClick={() => {
                setName("");
                setScopes(["read"]);
                setExpires("90");
                setFormError(null);
                setCreateOpen(true);
              }}
            >
              <Plus /> Create token
            </Button>
          </div>
        </CardHeader>
        <CardContent className="px-0 pb-0">
          {error ? (
            <div className="px-5 pb-5">
              <ErrorState error={error} onRetry={() => void refetch()} />
            </div>
          ) : isLoading ? (
            <div className="px-5 pb-5">
              <TableSkeleton rows={3} cols={5} />
            </div>
          ) : tokens.length === 0 ? (
            <EmptyState icon={KeyRound} title="No API tokens" description="Create a scoped token to automate deployments or use the lowkey CLI without a browser session." className="m-4 mt-0 border-0" />
          ) : (
            <div className="overflow-x-auto">
              <table className="w-full text-left text-[13px]">
                <thead>
                  <tr className="border-y border-border/70 text-[11px] uppercase tracking-wider text-muted-foreground">
                    <th className="px-5 py-2.5 font-medium">Name</th>
                    <th className="px-3 py-2.5 font-medium">Token</th>
                    <th className="px-3 py-2.5 font-medium">Scopes</th>
                    <th className="hidden px-3 py-2.5 font-medium md:table-cell">Expires</th>
                    <th className="hidden px-3 py-2.5 font-medium lg:table-cell">Last used</th>
                    <th className="px-5 py-2.5 text-right font-medium">Actions</th>
                  </tr>
                </thead>
                <tbody>
                  {tokens.map((t) => {
                    const expired = !!t.expires_at && new Date(t.expires_at) < new Date();
                    const revoked = !!t.revoked_at;
                    return (
                      <tr key={t.id} className="border-b border-border/50 last:border-0 hover:bg-muted/30">
                        <td className="px-5 py-3">
                          <div className="font-medium">{t.name}</div>
                          <div className="text-[11.5px] text-muted-foreground">created {timeAgo(t.created_at)}</div>
                        </td>
                        <td className="px-3 py-3 font-mono text-[12px] text-muted-foreground">lk_{t.token_prefix}_…</td>
                        <td className="px-3 py-3">
                          <div className="flex flex-wrap gap-1">
                            {t.scopes.map((s) => (
                              <Badge key={s} variant={s === "admin" ? "warning" : s === "deploy" ? "secondary" : "outline"} className="font-mono text-[10.5px]">
                                {s}
                              </Badge>
                            ))}
                          </div>
                        </td>
                        <td className="hidden px-3 py-3 text-[12px] text-muted-foreground md:table-cell">{t.expires_at ? formatDate(t.expires_at) : "never"}</td>
                        <td className="hidden px-3 py-3 text-[12px] text-muted-foreground lg:table-cell">{t.last_used_at ? timeAgo(t.last_used_at) : "never"}</td>
                        <td className="px-5 py-3">
                          <div className="flex items-center justify-end gap-2">
                            {revoked ? (
                              <Badge variant="destructive">revoked</Badge>
                            ) : expired ? (
                              <Badge variant="warning">expired</Badge>
                            ) : (
                              <Button variant="ghost" size="icon-sm" className="hover:text-destructive" disabled={!sessionOnly} onClick={() => setRevoking(t)} aria-label="Revoke token">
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
          )}
        </CardContent>
      </Card>

      <Dialog open={createOpen} onOpenChange={setCreateOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Create API token</DialogTitle>
            <DialogDescription>Grant only the scopes the automation needs. A token can never exceed the permissions of your account role.</DialogDescription>
          </DialogHeader>
          <form
            className="space-y-4"
            onSubmit={(e) => {
              e.preventDefault();
              setFormError(null);
              createMut.mutate();
            }}
          >
            {formError ? <FormError error={formError} /> : null}
            <Field label="Token name" htmlFor="tok-name" error={fields.name} required>
              <Input id="tok-name" value={name} onChange={(e) => setName(e.target.value)} placeholder="e.g. GitHub Actions — production" />
            </Field>
            <Field label="Expires in" hint="Avoid tokens that never expire. Choose 0 only when rotation is handled elsewhere.">
              <Select value={expires} onValueChange={setExpires}>
                <SelectTrigger>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="7">7 days</SelectItem>
                  <SelectItem value="30">30 days</SelectItem>
                  <SelectItem value="90">90 days</SelectItem>
                  <SelectItem value="365">1 year</SelectItem>
                  <SelectItem value="0">Never expires</SelectItem>
                </SelectContent>
              </Select>
            </Field>
            <div>
              <div className="mb-2 text-[12.5px] font-medium">Scopes</div>
              <div className="space-y-1.5">
                {SCOPES.map((s) => (
                  <label key={s.value} className="flex cursor-pointer items-start gap-2.5 rounded-lg border border-border/70 px-3 py-2 hover:bg-accent/40">
                    <Checkbox checked={scopes.includes(s.value)} onCheckedChange={() => toggleScope(s.value)} className="mt-0.5" disabled={s.value === "admin" && !can("admin")} />
                    <span>
                      <span className="font-mono text-[12px] font-medium">{s.label}</span>
                      <span className="block text-[11.5px] leading-relaxed text-muted-foreground">{s.hint}</span>
                    </span>
                  </label>
                ))}
              </div>
            </div>
            <DialogFooter>
              <Button type="button" variant="outline" onClick={() => setCreateOpen(false)}>
                Cancel
              </Button>
              <Button type="submit" loading={createMut.isPending} disabled={!name.trim() || scopes.length === 0}>
                Create token
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      <Dialog open={!!created} onOpenChange={(o) => !o && setCreated(null)}>
        <DialogContent size="lg">
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2">
              <CheckCircle2 className="size-4 text-success" /> Token created
            </DialogTitle>
            <DialogDescription>Copy this token now. It will not be shown again — only its hash is stored on the server.</DialogDescription>
          </DialogHeader>
          <CodeBlock code={created?.token ?? ""} wrap maxHeight={80} />
          <div className="rounded-lg border border-border bg-background/40 p-3">
            <div className="mb-1.5 text-[11px] font-semibold uppercase tracking-wider text-muted-foreground">Try it</div>
            <CodeBlock
              code={`curl -H "Authorization: Bearer ${created?.token ?? ""}" \\\n  "${typeof window !== "undefined" ? window.location.origin : ""}/api/v1/auth/me"`}
              wrap
              maxHeight={90}
            />
          </div>
          <DialogFooter>
            <Button onClick={() => setCreated(null)}>Done</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <ConfirmDialog
        open={!!revoking}
        onOpenChange={(o) => !o && setRevoking(null)}
        title={`Revoke token ${revoking?.name ?? ""}?`}
        description="Any automation using this token starts receiving 401 responses immediately. This cannot be undone."
        confirmLabel="Revoke token"
        destructive
        loading={revokeMut.isPending}
        onConfirm={() => revoking && revokeMut.mutate(revoking)}
      />
    </div>
  );
}

function WebhooksTab({ can }: { can: (p: string) => boolean }) {
  const qc = useQueryClient();
  const [dialogOpen, setDialogOpen] = React.useState(false);
  const [editing, setEditing] = React.useState<Webhook | null>(null);
  const [deleting, setDeleting] = React.useState<Webhook | null>(null);
  const [testing, setTesting] = React.useState<string | null>(null);
  const [revealed, setRevealed] = React.useState<{ secret: string; name: string } | null>(null);
  const [form, setForm] = React.useState({ name: "", url: "", secret: "", events: [] as string[], enabled: true });
  const [formError, setFormError] = React.useState<unknown>(null);
  const [deliveriesFor, setDeliveriesFor] = React.useState<Webhook | null>(null);

  const { data, isLoading, error, refetch, isFetching } = useQuery({ queryKey: ["webhooks"], queryFn: () => apiGet<{ webhooks: Webhook[] }>("/webhooks") });
  const { data: deliveriesData, isLoading: deliveriesLoading } = useQuery({
    queryKey: ["webhooks", "deliveries", deliveriesFor?.id],
    queryFn: () => apiGet<{ deliveries: WebhookDelivery[] }>(`/webhooks/deliveries${qs({ webhook_id: deliveriesFor?.id, limit: 50 })}`),
    enabled: !!deliveriesFor,
    refetchInterval: deliveriesFor ? 8000 : false,
  });
  const webhooks = data?.webhooks ?? [];

  const saveMut = useMutation({
    mutationFn: () => {
      const body = { name: form.name.trim(), url: form.url.trim(), events: form.events, enabled: form.enabled };
      if (editing) return apiPatch<{ webhook: Webhook }>(`/webhooks/${editing.id}`, body);
      return apiPost<{ webhook: Webhook; secret?: string }>("/webhooks", { ...body, secret: form.secret.trim() });
    },
    onSuccess: (res, _v) => {
      const created = res as { webhook: Webhook; secret?: string };
      toast.success(editing ? "Webhook updated" : "Webhook created");
      if (!editing && created.secret) setRevealed({ secret: created.secret, name: created.webhook.name });
      setDialogOpen(false);
      void qc.invalidateQueries({ queryKey: ["webhooks"] });
    },
    onError: (e) => setFormError(e),
  });
  const deleteMut = useMutation({
    mutationFn: (w: Webhook) => apiDelete(`/webhooks/${w.id}`),
    onSuccess: () => {
      toast.success("Webhook deleted");
      setDeleting(null);
      void qc.invalidateQueries({ queryKey: ["webhooks"] });
    },
    onError: (e) => {
      toast.error(errorMessage(e));
      setDeleting(null);
    },
  });

  const openCreate = () => {
    setEditing(null);
    setForm({ name: "", url: "", secret: "", events: ["*"], enabled: true });
    setFormError(null);
    setDialogOpen(true);
  };
  const openEdit = (w: Webhook) => {
    setEditing(w);
    setForm({ name: w.name, url: w.url, secret: "", events: w.events ?? [], enabled: w.enabled });
    setFormError(null);
    setDialogOpen(true);
  };
  const toggleEvent = (ev: string) => {
    setForm((f) => {
      if (ev === "*") return { ...f, events: f.events.includes("*") ? [] : ["*"] };
      const rest = f.events.filter((e) => e !== "*");
      return { ...f, events: rest.includes(ev) ? rest.filter((e) => e !== ev) : [...rest, ev] };
    });
  };
  const test = async (w: Webhook) => {
    setTesting(w.id);
    try {
      await apiPost(`/webhooks/${w.id}/test`);
      toast.success("Test delivery succeeded", { description: `A signed test event was delivered to ${w.url}.` });
      void qc.invalidateQueries({ queryKey: ["webhooks"] });
    } catch (e) {
      toast.error(errorMessage(e));
    } finally {
      setTesting(null);
    }
  };

  const fields = formError instanceof Error && "fields" in formError ? ((formError as { fields?: Record<string, string> }).fields ?? {}) : {};

  return (
    <div className="space-y-5">
      <Alert>
        <div>
          <AlertTitle>Signed outgoing webhooks</AlertTitle>
          <AlertDescription>
            The control plane POSTs JSON events (<code className="rounded bg-muted px-1 font-mono text-[11.5px]">{"{ event, timestamp, data, platform }"}</code>) to your endpoint with <code className="rounded bg-muted px-1 font-mono text-[11.5px]">X-Lowkey-Event</code>, <code className="rounded bg-muted px-1 font-mono text-[11.5px]">X-Lowkey-Delivery</code> and, when a secret is configured, <code className="rounded bg-muted px-1 font-mono text-[11.5px]">X-Lowkey-Signature: sha256=…</code> (hex HMAC-SHA256 of the raw body). Outbound URLs are SSRF-checked and redirects are not followed; private address ranges are blocked unless enabled in System Settings.
          </AlertDescription>
        </div>
      </Alert>

      <Card>
        <CardHeader className="flex-row items-center justify-between gap-3">
          <div>
            <CardTitle className="flex items-center gap-2 text-[15px]">
              <WebhookIcon className="size-4 text-primary" /> Webhooks
            </CardTitle>
            <CardDescription>Receive deployment, backup, alert and cron events on your own endpoints.</CardDescription>
          </div>
          <div className="flex shrink-0 gap-2">
            <Button variant="outline" size="sm" onClick={() => void refetch()} loading={isFetching}>
              <RefreshCw /> Refresh
            </Button>
            <Button size="sm" onClick={openCreate} disabled={!can("admin")}>
              <Plus /> Add webhook
            </Button>
          </div>
        </CardHeader>
        <CardContent className="px-0 pb-0">
          {error ? (
            <div className="px-5 pb-5">
              <ErrorState error={error} onRetry={() => void refetch()} />
            </div>
          ) : isLoading ? (
            <div className="px-5 pb-5">
              <TableSkeleton rows={3} cols={5} />
            </div>
          ) : webhooks.length === 0 ? (
            <EmptyState icon={WebhookIcon} title="No outgoing webhooks" description="Add a webhook endpoint to notify your own systems when deployments finish, backups fail or alerts fire." action={<Button onClick={openCreate} disabled={!can("admin")}><Plus /> Add webhook</Button>} className="m-4 mt-0 border-0" />
          ) : (
            <div className="overflow-x-auto">
              <table className="w-full text-left text-[13px]">
                <thead>
                  <tr className="border-y border-border/70 text-[11px] uppercase tracking-wider text-muted-foreground">
                    <th className="px-5 py-2.5 font-medium">Webhook</th>
                    <th className="px-3 py-2.5 font-medium">Events</th>
                    <th className="px-3 py-2.5 font-medium">Status</th>
                    <th className="hidden px-3 py-2.5 font-medium lg:table-cell">Last delivery</th>
                    <th className="px-5 py-2.5 text-right font-medium">Actions</th>
                  </tr>
                </thead>
                <tbody>
                  {webhooks.map((w) => (
                    <tr key={w.id} className="border-b border-border/50 last:border-0 hover:bg-muted/30">
                      <td className="px-5 py-3">
                        <div className="font-medium">{w.name}</div>
                        <div className="mt-0.5 max-w-[280px] truncate font-mono text-[11.5px] text-muted-foreground">{w.url}</div>
                      </td>
                      <td className="px-3 py-3">
                        <div className="flex max-w-[260px] flex-wrap gap-1">
                          {(w.events ?? []).length === 0 ? <span className="text-[11.5px] text-muted-foreground">none</span> : w.events.map((ev) => <Badge key={ev} variant="outline" className="text-[10.5px]">{eventLabel(ev)}</Badge>)}
                        </div>
                      </td>
                      <td className="px-3 py-3">
                        <Badge variant={w.enabled ? "success" : "muted"}>{w.enabled ? "enabled" : "disabled"}</Badge>
                      </td>
                      <td className="hidden px-3 py-3 lg:table-cell">
                        {w.last_triggered_at ? (
                          <div className="flex items-center gap-2 text-[12px]">
                            <StatusBadge status={w.last_status === "ok" || w.last_status === "success" ? "success" : w.last_status ? "failed" : "pending"} label={w.last_status ?? "—"} />
                            <span className="text-muted-foreground">{timeAgo(w.last_triggered_at)}</span>
                          </div>
                        ) : (
                          <span className="text-[12px] text-muted-foreground">never</span>
                        )}
                      </td>
                      <td className="px-5 py-3">
                        <div className="flex justify-end gap-1">
                          <Button variant="outline" size="sm" onClick={() => setDeliveriesFor(w)}>
                            Deliveries
                          </Button>
                          <Button variant="ghost" size="icon-sm" title="Send test event" disabled={!can("admin")} loading={testing === w.id} onClick={() => void test(w)} aria-label="Test webhook">
                            <Send />
                          </Button>
                          <Button variant="ghost" size="icon-sm" title="Edit" disabled={!can("admin")} onClick={() => openEdit(w)} aria-label="Edit webhook">
                            <Pencil />
                          </Button>
                          <Button variant="ghost" size="icon-sm" className="hover:text-destructive" title="Delete" disabled={!can("admin")} onClick={() => setDeleting(w)} aria-label="Delete webhook">
                            <Trash2 />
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

      <Dialog open={dialogOpen} onOpenChange={setDialogOpen}>
        <DialogContent className="max-h-[92vh]">
          <DialogHeader>
            <DialogTitle>{editing ? `Edit webhook ${editing.name}` : "Add outgoing webhook"}</DialogTitle>
            <DialogDescription>The endpoint must be HTTPS (or HTTP for private networks when allowed). It receives a JSON body and an HMAC-SHA256 signature header.</DialogDescription>
          </DialogHeader>
          <form
            className="space-y-4"
            onSubmit={(e) => {
              e.preventDefault();
              setFormError(null);
              saveMut.mutate();
            }}
          >
            {formError ? <FormError error={formError} /> : null}
            <Field label="Name" htmlFor="wh-name" error={fields.name} required>
              <Input id="wh-name" value={form.name} onChange={(e) => setForm((s) => ({ ...s, name: e.target.value }))} placeholder="e.g. Ops automation" />
            </Field>
            <Field label="Endpoint URL" htmlFor="wh-url" error={fields.url} required>
              <Input id="wh-url" value={form.url} onChange={(e) => setForm((s) => ({ ...s, url: e.target.value }))} placeholder="https://automation.example.com/hooks/lowkey" className="font-mono text-[12.5px]" />
            </Field>
            {!editing ? (
              <Field label="Signing secret (optional)" htmlFor="wh-secret" error={fields.secret} hint="Leave blank to generate a strong secret. It is shown once, then stored encrypted.">
                <Input id="wh-secret" type="password" value={form.secret} onChange={(e) => setForm((s) => ({ ...s, secret: e.target.value }))} autoComplete="new-password" />
              </Field>
            ) : null}
            <div>
              <div className="mb-2 text-[12.5px] font-medium">Events</div>
              <div className="grid grid-cols-2 gap-1.5">
                {EVENT_OPTIONS.map((ev) => (
                  <label key={ev.value} className="flex cursor-pointer items-center gap-2 rounded-md border border-border/70 px-2.5 py-1.5 text-[12.5px] hover:bg-accent/40">
                    <Checkbox checked={form.events.includes(ev.value)} onCheckedChange={() => toggleEvent(ev.value)} />
                    {ev.label}
                  </label>
                ))}
              </div>
              {fields.events ? <p className="mt-1 text-[12px] text-destructive">{fields.events}</p> : null}
            </div>
            <label className="flex items-center justify-between rounded-lg border border-border/70 px-3 py-2 text-[13px]">
              <span>Enabled</span>
              <Switch checked={form.enabled} onCheckedChange={(c) => setForm((s) => ({ ...s, enabled: c }))} />
            </label>
            <DialogFooter>
              <Button type="button" variant="outline" onClick={() => setDialogOpen(false)}>
                Cancel
              </Button>
              <Button type="submit" loading={saveMut.isPending}>
                {editing ? "Save changes" : "Create webhook"}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      <Dialog open={!!revealed} onOpenChange={(o) => !o && setRevealed(null)}>
        <DialogContent size="lg">
          <DialogHeader>
            <DialogTitle>Signing secret for {revealed?.name}</DialogTitle>
            <DialogDescription>Store this secret in your receiving service to verify webhook signatures. It is only shown once.</DialogDescription>
          </DialogHeader>
          <CodeBlock code={revealed?.secret ?? ""} wrap maxHeight={80} />
          <p className="text-[12.5px] leading-relaxed text-muted-foreground">
            Verify by computing <code className="rounded bg-muted px-1 font-mono text-[11.5px]">hex(HMAC_SHA256(secret, rawBody))</code> and comparing it (constant time) with the value after{" "}
            <code className="rounded bg-muted px-1 font-mono text-[11.5px]">sha256=</code> in the <code className="rounded bg-muted px-1 font-mono text-[11.5px]">X-Lowkey-Signature</code> header.
          </p>
          <DialogFooter>
            <Button onClick={() => setRevealed(null)}>Done</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog open={!!deliveriesFor} onOpenChange={(o) => !o && setDeliveriesFor(null)}>
        <DialogContent size="xl" className="max-h-[90vh]">
          <DialogHeader>
            <DialogTitle>Deliveries · {deliveriesFor?.name}</DialogTitle>
            <DialogDescription>Last 50 delivery attempts with response status, duration and error details. Refreshes every 8 seconds.</DialogDescription>
          </DialogHeader>
          {deliveriesLoading ? (
            <TableSkeleton rows={4} cols={4} />
          ) : (deliveriesData?.deliveries ?? []).length === 0 ? (
            <p className="text-[13px] text-muted-foreground">No deliveries recorded yet. Use the test button or trigger an event.</p>
          ) : (
            <div className="max-h-[420px] overflow-auto rounded-lg border border-border">
              <table className="w-full text-left text-[12.5px]">
                <thead className="sticky top-0 bg-card">
                  <tr className="border-b border-border/70 text-[10.5px] uppercase tracking-wider text-muted-foreground">
                    <th className="px-3 py-2 font-medium">Time</th>
                    <th className="px-3 py-2 font-medium">Event</th>
                    <th className="px-3 py-2 font-medium">Result</th>
                    <th className="px-3 py-2 font-medium">Duration</th>
                    <th className="px-3 py-2 font-medium">Detail</th>
                  </tr>
                </thead>
                <tbody>
                  {(deliveriesData?.deliveries ?? []).map((d) => (
                    <tr key={d.id} className="border-b border-border/50 last:border-0">
                      <td className="whitespace-nowrap px-3 py-2 text-muted-foreground">{timeAgo(d.created_at)}</td>
                      <td className="px-3 py-2 font-mono text-[11.5px]">{d.event}</td>
                      <td className="px-3 py-2">
                        <span className={`inline-flex items-center gap-1 text-[12px] ${d.success ? "text-success" : "text-destructive"}`}>
                          {d.success ? <CheckCircle2 className="size-3.5" /> : <XCircle className="size-3.5" />}
                          {d.status_code ?? "error"}
                        </span>
                      </td>
                      <td className="px-3 py-2 font-mono text-[11.5px] text-muted-foreground">{d.duration_ms !== null ? `${d.duration_ms} ms` : "—"}</td>
                      <td className="max-w-[320px] px-3 py-2 text-[11.5px] text-muted-foreground">
                        <span className="block truncate" title={d.error ?? ""}>
                          {d.error ?? "—"}
                        </span>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </DialogContent>
      </Dialog>

      <ConfirmDialog
        open={!!deleting}
        onOpenChange={(o) => !o && setDeleting(null)}
        title={`Delete webhook ${deleting?.name ?? ""}?`}
        description="The endpoint stops receiving events and its delivery history is removed."
        confirmLabel="Delete webhook"
        destructive
        loading={deleteMut.isPending}
        onConfirm={() => deleting && deleteMut.mutate(deleting)}
      />
    </div>
  );
}

function ReferenceTab() {
  const origin = typeof window !== "undefined" ? window.location.origin : "https://panel.example.com";
  const examples = [
    {
      title: "Authenticate",
      code: `# Browser session (cookie) or API token\ncurl -s ${origin}/api/v1/auth/me \\\n  -H "Authorization: Bearer lk_…"`,
    },
    {
      title: "List applications",
      code: `curl -s "${origin}/api/v1/applications" \\\n  -H "Authorization: Bearer lk_…"`,
    },
    {
      title: "Trigger a deployment",
      code: `curl -s -X POST "${origin}/api/v1/applications/<app-id>/deploy" \\\n  -H "Authorization: Bearer lk_…"`,
    },
    {
      title: "Create a database",
      code: `curl -s -X POST "${origin}/api/v1/databases" \\\n  -H "Authorization: Bearer lk_…" \\\n  -H "Content-Type: application/json" \\\n  -d '{"project_id":"<project-id>","name":"main-db","type":"postgres"}'`,
    },
    {
      title: "Stream deployment logs (WebSocket)",
      code: `GET ${origin.replace(/^http/, "ws")}/api/v1/ws/events?topics=deployments\nCookie: lk_session=…`,
    },
  ];
  const groups: { group: string; items: [string, string][] }[] = [
    {
      group: "Auth & account",
      items: [
        ["POST", "/api/v1/auth/login"],
        ["POST", "/api/v1/auth/logout"],
        ["GET", "/api/v1/auth/me"],
        ["GET/POST", "/api/v1/auth/api-tokens"],
        ["GET", "/api/v1/auth/sessions"],
        ["POST", "/api/v1/auth/2fa/setup"],
      ],
    },
    {
      group: "Applications & deployments",
      items: [
        ["GET/POST", "/api/v1/applications"],
        ["GET/PATCH/DELETE", "/api/v1/applications/:id"],
        ["POST", "/api/v1/applications/:id/deploy"],
        ["POST", "/api/v1/applications/:id/rollback"],
        ["POST", "/api/v1/applications/:id/scale"],
        ["POST", "/api/v1/applications/:id/actions/:action"],
        ["GET/POST", "/api/v1/applications/:id/env"],
        ["GET", "/api/v1/deployments"],
        ["GET", "/api/v1/deployments/:id/logs"],
        ["POST", "/api/v1/deployments/:id/rollback"],
      ],
    },
    {
      group: "Infrastructure",
      items: [
        ["GET/POST", "/api/v1/nodes"],
        ["POST", "/api/v1/nodes/:id/enrollment-token"],
        ["POST", "/api/v1/nodes/:id/actions/:action"],
        ["GET", "/api/v1/nodes/:id/metrics"],
        ["GET/POST", "/api/v1/databases"],
        ["POST", "/api/v1/databases/:id/credentials/reveal"],
        ["GET/POST", "/api/v1/domains"],
        ["POST", "/api/v1/domains/:id/verify-dns"],
        ["POST", "/api/v1/domains/:id/verify-certificate"],
        ["GET", "/api/v1/ssl/certificates"],
        ["POST", "/api/v1/ssl/certificates/:id/verify"],
        ["GET", "/api/v1/proxy/configs"],
      ],
    },
    {
      group: "Operations",
      items: [
        ["GET/POST", "/api/v1/backups"],
        ["POST", "/api/v1/backups/:id/verify"],
        ["POST", "/api/v1/backups/:id/restore"],
        ["GET/POST", "/api/v1/backup-schedules"],
        ["GET", "/api/v1/alerts"],
        ["GET", "/api/v1/logs"],
        ["GET/POST", "/api/v1/webhooks"],
        ["GET", "/api/v1/monitoring/overview"],
        ["GET", "/api/v1/search"],
      ],
    },
  ];

  return (
    <div className="space-y-5">
      <Card>
        <CardHeader className="flex-row items-start justify-between gap-3">
          <div>
            <CardTitle className="flex items-center gap-2 text-[15px]">
              <BookOpen className="size-4 text-primary" /> OpenAPI specification
            </CardTitle>
            <CardDescription>Machine-readable specification for every endpoint, including request and response schemas. Import it into Postman, Insomnia or generate a client.</CardDescription>
          </div>
          <Button variant="outline" size="sm" asChild>
            <a href="/api/v1/openapi.yaml" target="_blank" rel="noreferrer">
              <Code2 /> Open openapi.yaml
            </a>
          </Button>
        </CardHeader>
        <CardContent>
          <CodeBlock code={`curl -s ${origin}/api/v1/openapi.yaml -o lowkey-openapi.yaml`} wrap maxHeight={70} />
        </CardContent>
      </Card>

      <div className="grid gap-5 lg:grid-cols-2">
        {examples.map((ex) => (
          <Card key={ex.title}>
            <CardHeader>
              <CardTitle className="text-[14px]">{ex.title}</CardTitle>
            </CardHeader>
            <CardContent>
              <CodeBlock code={ex.code} wrap maxHeight={170} />
            </CardContent>
          </Card>
        ))}
      </div>

      <Card>
        <CardHeader>
          <CardTitle className="text-[15px]">Endpoint index</CardTitle>
          <CardDescription>All routes live under <code className="font-mono">/api/v1</code>. Errors use the shape <code className="font-mono">{`{ "error": { "code", "message", "fields?" } }`}</code>.</CardDescription>
        </CardHeader>
        <CardContent className="grid gap-5 md:grid-cols-2">
          {groups.map((g) => (
            <div key={g.group}>
              <div className="mb-2 text-[11px] font-semibold uppercase tracking-wider text-muted-foreground">{g.group}</div>
              <div className="space-y-1 rounded-lg border border-border">
                {g.items.map(([method, path]) => (
                  <div key={path} className="flex items-center gap-2 border-b border-border/50 px-3 py-1.5 text-[12px] last:border-0">
                    <span className="w-36 shrink-0 font-mono text-[10.5px] font-semibold text-primary">{method}</span>
                    <span className="truncate font-mono text-[11.5px]">{path}</span>
                  </div>
                ))}
              </div>
            </div>
          ))}
        </CardContent>
      </Card>

      <Alert>
        <div>
          <AlertTitle>CSRF for cookie sessions</AlertTitle>
          <AlertDescription>
            Requests authenticated with the session cookie must send the <code className="rounded bg-muted px-1 font-mono text-[11.5px]">X-CSRF-Token</code> header (value of the <code className="rounded bg-muted px-1 font-mono text-[11.5px]">lk_csrf</code> cookie) on every POST, PUT, PATCH and DELETE. Bearer tokens do not need it. Try the API from the CLI with <code className="rounded bg-muted px-1 font-mono text-[11.5px]">lowkey login</code> or create a token above.
          </AlertDescription>
        </div>
      </Alert>
    </div>
  );
}

export default function DeveloperPage() {
  const { data: me } = useQuery({ queryKey: ["me"], queryFn: () => apiGet<{ permissions: string[] }>("/auth/me"), staleTime: 30_000 });
  const can = (p: string) => (me?.permissions ?? []).includes(p);

  return (
    <div className="lk-enter">
      <PageHeader
        title="API & Webhooks"
        description="Automate L0wkey Cloudpanel with scoped API tokens and the REST API, or receive signed events from the platform through outgoing webhooks."
        actions={
          <Button variant="outline" size="sm" asChild>
            <Link href="/activity">
              <Code2 /> View API activity
            </Link>
          </Button>
        }
      />
      <Tabs defaultValue="tokens">
        <div className="-mx-4 overflow-x-auto px-4 pb-1 sm:mx-0 sm:px-0">
          <TabsList>
            <TabsTrigger value="tokens">
              <KeyRound className="hidden sm:block" /> API tokens
            </TabsTrigger>
            <TabsTrigger value="webhooks">
              <WebhookIcon className="hidden sm:block" /> Outgoing webhooks
            </TabsTrigger>
            <TabsTrigger value="reference">
              <BookOpen className="hidden sm:block" /> API reference
            </TabsTrigger>
          </TabsList>
        </div>
        <TabsContent value="tokens">
          <TokensTab can={can} />
        </TabsContent>
        <TabsContent value="webhooks">
          <WebhooksTab can={can} />
        </TabsContent>
        <TabsContent value="reference">
          <ReferenceTab />
        </TabsContent>
      </Tabs>
    </div>
  );
}

export { Copy };

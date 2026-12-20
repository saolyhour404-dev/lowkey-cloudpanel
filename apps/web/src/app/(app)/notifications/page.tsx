"use client";

import * as React from "react";
import Link from "next/link";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { AlertTriangle, Bell, BellRing, CheckCheck, ExternalLink, Hash, Mail, MessageSquare, Pencil, Plus, RefreshCw, Send, Trash2, Webhook as WebhookIcon, XCircle, CheckCircle2, Info } from "lucide-react";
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
  Switch,
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
  Textarea,
  cn,
  timeAgo,
} from "@lowkey/ui";
import type { Notification, NotificationChannel } from "@lowkey/types";
import { ConfirmDialog, EmptyState, ErrorState, FormError, PageHeader, TableSkeleton } from "@/components/shared";
import { apiDelete, apiGet, apiPatch, apiPost, errorMessage, qs } from "@/lib/api";

type ChannelKind = "webhook" | "slack" | "discord" | "email";

const CHANNEL_EVENTS = [
  { value: "*", label: "All events", hint: "Everything the platform notifies about" },
  { value: "deployment", label: "Deployments", hint: "Deployment succeeded or failed" },
  { value: "backup", label: "Backups & restores", hint: "Backup and restore results" },
  { value: "database", label: "Databases", hint: "Provisioning finished or failed" },
  { value: "cron", label: "Cron jobs", hint: "Scheduled job failures" },
  { value: "alert", label: "Alerts", hint: "Resource, node and certificate alerts" },
];

const KIND_META: Record<ChannelKind, { label: string; icon: typeof WebhookIcon; description: string }> = {
  webhook: { label: "Webhook", icon: WebhookIcon, description: "POST JSON to any HTTPS endpoint (optionally HMAC-signed)." },
  slack: { label: "Slack", icon: Hash, description: "Post to a Slack incoming webhook (hooks.slack.com)." },
  discord: { label: "Discord", icon: MessageSquare, description: "Post to a Discord channel webhook." },
  email: { label: "Email", icon: Mail, description: "Send through your SMTP server." },
};

function eventLabel(ev: string): string {
  return CHANNEL_EVENTS.find((e) => e.value === ev)?.label ?? ev;
}

interface ChannelForm {
  name: string;
  kind: ChannelKind;
  events: string[];
  enabled: boolean;
  // webhook / slack / discord
  url: string;
  webhook_url: string;
  secret: string;
  // email
  smtp_host: string;
  smtp_port: string;
  username: string;
  password: string;
  from: string;
  to: string;
  use_tls: boolean;
}

const EMPTY_FORM: ChannelForm = {
  name: "",
  kind: "slack",
  events: ["*"],
  enabled: true,
  url: "",
  webhook_url: "",
  secret: "",
  smtp_host: "",
  smtp_port: "587",
  username: "",
  password: "",
  from: "",
  to: "",
  use_tls: true,
};

function ChannelDialog({ open, onOpenChange, editing }: { open: boolean; onOpenChange: (o: boolean) => void; editing: NotificationChannel | null }) {
  const qc = useQueryClient();
  const [form, setForm] = React.useState<ChannelForm>(EMPTY_FORM);
  const [error, setError] = React.useState<unknown>(null);
  const [replaceConfig, setReplaceConfig] = React.useState(false);

  React.useEffect(() => {
    if (!open) return;
    setError(null);
    setReplaceConfig(false);
    if (editing) {
      setForm({ ...EMPTY_FORM, name: editing.name, kind: editing.kind, events: editing.events ?? [], enabled: editing.enabled });
    } else {
      setForm(EMPTY_FORM);
    }
  }, [open, editing]);

  const set = <K extends keyof ChannelForm>(k: K, v: ChannelForm[K]) => setForm((s) => ({ ...s, [k]: v }));
  const keepConfig = !!editing && !replaceConfig;

  const buildConfig = (): Record<string, unknown> => {
    if (form.kind === "webhook") return { url: form.url.trim(), secret: form.secret };
    if (form.kind === "slack" || form.kind === "discord") return { webhook_url: form.webhook_url.trim() };
    return {
      smtp_host: form.smtp_host.trim(),
      smtp_port: Number(form.smtp_port) || 587,
      username: form.username.trim(),
      password: form.password,
      from: form.from.trim(),
      to: form.to
        .split(/[\n,;]+/)
        .map((t) => t.trim())
        .filter(Boolean),
      use_tls: form.use_tls,
    };
  };

  const mut = useMutation({
    mutationFn: () => {
      const body: Record<string, unknown> = { name: form.name.trim(), events: form.events, enabled: form.enabled };
      if (!editing) {
        body.kind = form.kind;
        body.config = buildConfig();
        return apiPost("/notification-channels", body);
      }
      if (!keepConfig) body.config = buildConfig();
      return apiPatch(`/notification-channels/${editing.id}`, body);
    },
    onSuccess: () => {
      toast.success(editing ? "Channel updated" : "Notification channel added", { description: "Use the test button to confirm deliveries arrive." });
      void qc.invalidateQueries({ queryKey: ["notification-channels"] });
      onOpenChange(false);
    },
    onError: (e) => setError(e),
  });

  const fields = error instanceof Error && "fields" in error ? ((error as { fields?: Record<string, string> }).fields ?? {}) : {};
  const toggleEvent = (ev: string) => {
    setForm((f) => {
      if (ev === "*") return { ...f, events: f.events.includes("*") ? [] : ["*"] };
      const rest = f.events.filter((e) => e !== "*");
      return { ...f, events: rest.includes(ev) ? rest.filter((e) => e !== ev) : [...rest, ev] };
    });
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent size="lg" className="max-h-[92vh]">
        <DialogHeader>
          <DialogTitle>{editing ? `Edit channel ${editing.name}` : "Add notification channel"}</DialogTitle>
          <DialogDescription>Channels receive platform notifications such as deployment results, backup outcomes, database provisioning and alerts. Configuration is stored encrypted at rest.</DialogDescription>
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

          {!editing ? (
            <div className="grid grid-cols-2 gap-2.5 sm:grid-cols-4">
              {(Object.keys(KIND_META) as ChannelKind[]).map((k) => {
                const meta = KIND_META[k];
                return (
                  <button
                    key={k}
                    type="button"
                    onClick={() => set("kind", k)}
                    className={cn("rounded-lg border px-3 py-2.5 text-left transition-colors", form.kind === k ? "border-primary/60 bg-primary/[0.07]" : "border-border hover:bg-accent/60")}
                  >
                    <meta.icon className={cn("size-4", form.kind === k ? "text-primary" : "text-muted-foreground")} />
                    <div className="mt-1.5 text-[12.5px] font-semibold">{meta.label}</div>
                  </button>
                );
              })}
            </div>
          ) : null}
          {!editing ? <p className="text-[12px] text-muted-foreground">{KIND_META[form.kind].description}</p> : null}

          <div className="grid gap-4 sm:grid-cols-2">
            <Field label="Channel name" htmlFor="ch-name" error={fields.name} required>
              <Input id="ch-name" value={form.name} onChange={(e) => set("name", e.target.value)} placeholder="e.g. Ops Slack" />
            </Field>
            <div>
              <div className="mb-1.5 text-[12.5px] font-medium">Send notifications for</div>
              <div className="grid grid-cols-2 gap-1.5">
                {CHANNEL_EVENTS.map((ev) => (
                  <label key={ev.value} className="flex cursor-pointer items-center gap-2 rounded-md border border-border/70 px-2.5 py-1.5 text-[12px] hover:bg-accent/40" title={ev.hint}>
                    <Checkbox checked={form.events.includes(ev.value)} onCheckedChange={() => toggleEvent(ev.value)} />
                    {ev.label}
                  </label>
                ))}
              </div>
              {fields.events ? <p className="mt-1 text-[12px] text-destructive">{fields.events}</p> : null}
            </div>
          </div>

          {editing && !replaceConfig ? (
            <label className="flex items-center justify-between gap-3 rounded-lg border border-border/70 bg-background/40 px-3 py-2.5 text-[13px]">
              <span>
                Keep the stored destination configuration
                <span className="block text-[11.5px] text-muted-foreground">Secrets are never returned by the API. Enable the switch to enter new destination details.</span>
              </span>
              <Switch checked={!replaceConfig} onCheckedChange={(c) => setReplaceConfig(!c)} />
            </label>
          ) : null}

          {!keepConfig && form.kind === "webhook" ? (
            <div className="space-y-4">
              <Field label="Endpoint URL" htmlFor="ch-url" error={fields.url} required hint="HTTPS endpoint. Private and loopback addresses are blocked unless enabled in System Settings.">
                <Input id="ch-url" value={form.url} onChange={(e) => set("url", e.target.value)} placeholder="https://hooks.example.com/lowkey" className="font-mono text-[12.5px]" />
              </Field>
              <Field label="Signing secret (optional)" htmlFor="ch-secret" error={fields.secret} hint="If set, requests include X-Lowkey-Signature: sha256=<HMAC-SHA256 of the raw body>.">
                <Input id="ch-secret" type="password" value={form.secret} onChange={(e) => set("secret", e.target.value)} autoComplete="new-password" />
              </Field>
            </div>
          ) : null}

          {!keepConfig && (form.kind === "slack" || form.kind === "discord") ? (
            <Field
              label={form.kind === "slack" ? "Slack incoming webhook URL" : "Discord webhook URL"}
              htmlFor="ch-wh"
              error={fields.webhook_url}
              required
              hint={form.kind === "slack" ? "Starts with https://hooks.slack.com/services/…" : "Starts with https://discord.com/api/webhooks/…"}
            >
              <Input
                id="ch-wh"
                value={form.webhook_url}
                onChange={(e) => set("webhook_url", e.target.value)}
                placeholder={form.kind === "slack" ? "https://hooks.slack.com/services/T000/B000/XXXX" : "https://discord.com/api/webhooks/123/abc"}
                className="font-mono text-[12.5px]"
              />
            </Field>
          ) : null}

          {!keepConfig && form.kind === "email" ? (
            <div className="space-y-4 rounded-lg border border-border bg-background/40 p-4">
              <div className="grid gap-4 sm:grid-cols-3">
                <Field label="SMTP host" htmlFor="ch-smtp" error={fields.smtp_host} required className="sm:col-span-2">
                  <Input id="ch-smtp" value={form.smtp_host} onChange={(e) => set("smtp_host", e.target.value)} placeholder="smtp.example.com" className="font-mono text-[12.5px]" />
                </Field>
                <Field label="Port" htmlFor="ch-port" error={fields.smtp_port} required>
                  <Input id="ch-port" type="number" value={form.smtp_port} onChange={(e) => set("smtp_port", e.target.value)} placeholder="587" />
                </Field>
                <Field label="Username" htmlFor="ch-user" error={fields.username}>
                  <Input id="ch-user" value={form.username} onChange={(e) => set("username", e.target.value)} autoComplete="off" />
                </Field>
                <Field label="Password" htmlFor="ch-pass" error={fields.password}>
                  <Input id="ch-pass" type="password" value={form.password} onChange={(e) => set("password", e.target.value)} autoComplete="new-password" />
                </Field>
                <Field label="From address" htmlFor="ch-from" error={fields.from} required>
                  <Input id="ch-from" value={form.from} onChange={(e) => set("from", e.target.value)} placeholder="lowkey@example.com" />
                </Field>
              </div>
              <Field label="Recipients" htmlFor="ch-to" error={fields.to} required hint="One email address per line (or comma separated), up to 20.">
                <Textarea id="ch-to" rows={2} value={form.to} onChange={(e) => set("to", e.target.value)} placeholder="ops@example.com" className="font-mono text-[12.5px]" />
              </Field>
              <label className="flex items-center justify-between gap-2 text-[13px]">
                <span>Use STARTTLS / TLS</span>
                <Switch checked={form.use_tls} onCheckedChange={(c) => set("use_tls", c)} />
              </label>
            </div>
          ) : null}

          <label className="flex items-center justify-between rounded-lg border border-border/70 px-3 py-2 text-[13px]">
            <span>Enabled</span>
            <Switch checked={form.enabled} onCheckedChange={(c) => set("enabled", c)} />
          </label>

          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
              Cancel
            </Button>
            <Button type="submit" loading={mut.isPending} disabled={!form.name.trim() || form.events.length === 0}>
              {editing ? "Save changes" : "Add channel"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function InboxTab() {
  const qc = useQueryClient();
  const [unreadOnly, setUnreadOnly] = React.useState(false);
  const [limit, setLimit] = React.useState(30);

  const { data, isLoading, error, refetch, isFetching } = useQuery({
    queryKey: ["notifications", { unreadOnly, limit }],
    queryFn: () => apiGet<{ items: Notification[]; total: number; unread_count: number }>(`/notifications${qs({ unread: unreadOnly ? "true" : undefined, limit, offset: 0 })}`),
    refetchInterval: 20_000,
  });

  const invalidate = () => {
    void qc.invalidateQueries({ queryKey: ["notifications"] });
    void qc.invalidateQueries({ queryKey: ["notifications", "unread-count"] });
  };
  const readMut = useMutation({
    mutationFn: (n: Notification) => apiPost(`/notifications/${n.id}/read`),
    onSuccess: invalidate,
    onError: (e) => toast.error(errorMessage(e)),
  });
  const readAllMut = useMutation({
    mutationFn: () => apiPost("/notifications/read-all"),
    onSuccess: () => {
      toast.success("All notifications marked as read");
      invalidate();
    },
    onError: (e) => toast.error(errorMessage(e)),
  });
  const deleteMut = useMutation({
    mutationFn: (n: Notification) => apiDelete(`/notifications/${n.id}`),
    onSuccess: () => {
      toast.success("Notification removed");
      invalidate();
    },
    onError: (e) => {
      toast.error(errorMessage(e));
      invalidate();
    },
  });

  const items = data?.items ?? [];
  const total = data?.total ?? 0;
  const unread = data?.unread_count ?? 0;

  const iconFor = (n: Notification) => {
    if (n.type === "error") return <XCircle className="size-4 text-destructive" />;
    if (n.type === "warning") return <AlertTriangle className="size-4 text-warning" />;
    if (n.type === "success") return <CheckCircle2 className="size-4 text-success" />;
    return <Info className="size-4 text-info" />;
  };

  return (
    <Card>
      <CardHeader className="flex-row flex-wrap items-center justify-between gap-3">
        <div>
          <CardTitle className="flex items-center gap-2 text-[15px]">
            <Bell className="size-4 text-primary" /> Inbox
          </CardTitle>
          <CardDescription>
            {unread} unread · {total} total notifications. New notifications also arrive in real time in the top bar.
          </CardDescription>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <label className="flex items-center gap-2 rounded-lg border border-border px-2.5 py-1.5 text-[12.5px]">
            <Checkbox checked={unreadOnly} onCheckedChange={(c) => setUnreadOnly(c === true)} /> Unread only
          </label>
          <Button variant="outline" size="sm" onClick={() => void refetch()} loading={isFetching}>
            <RefreshCw /> Refresh
          </Button>
          <Button size="sm" onClick={() => readAllMut.mutate()} loading={readAllMut.isPending} disabled={unread === 0}>
            <CheckCheck /> Mark all read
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
            <TableSkeleton rows={4} cols={3} />
          </div>
        ) : items.length === 0 ? (
          <EmptyState
            icon={Bell}
            title={unreadOnly ? "You're all caught up" : "No notifications yet"}
            description="Deployment results, backup outcomes, database provisioning and alerts generate notifications here and in configured channels."
            action={unreadOnly ? <Button variant="outline" onClick={() => setUnreadOnly(false)}>Show all</Button> : undefined}
            className="m-4 mt-0 border-0"
          />
        ) : (
          <div className="divide-y divide-border/60 border-t border-border/70">
            {items.map((n) => (
              <div key={n.id} className={cn("flex items-start gap-3 px-5 py-3.5 transition-colors", !n.read_at && "bg-primary/[0.035]")}>
                <span className="mt-0.5 shrink-0">{iconFor(n)}</span>
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className={cn("text-[13.5px]", n.read_at ? "font-medium text-muted-foreground" : "font-semibold")}>{n.title}</span>
                    <Badge variant="outline" className="text-[10.5px] capitalize">
                      {n.category}
                    </Badge>
                    {!n.read_at ? <span className="size-1.5 rounded-full bg-primary" /> : null}
                  </div>
                  <p className={cn("mt-1 text-[12.5px] leading-relaxed", n.read_at ? "text-muted-foreground" : "text-foreground/90")}>{n.message}</p>
                  <div className="mt-1.5 flex flex-wrap items-center gap-3 text-[11.5px] text-muted-foreground">
                    <span>{timeAgo(n.created_at)}</span>
                    {n.link ? (
                      <Link href={n.link} className="inline-flex items-center gap-1 font-medium text-primary hover:underline">
                        Open <ExternalLink className="size-3" />
                      </Link>
                    ) : null}
                    {!n.read_at ? (
                      <button type="button" className="hover:text-foreground hover:underline" onClick={() => readMut.mutate(n)}>
                        Mark as read
                      </button>
                    ) : null}
                    <button type="button" className="hover:text-destructive" onClick={() => deleteMut.mutate(n)}>
                      Delete
                    </button>
                  </div>
                </div>
              </div>
            ))}
          </div>
        )}
        {items.length < total ? (
          <div className="border-t border-border/70 p-3 text-center">
            <Button variant="outline" size="sm" onClick={() => setLimit((l) => l + 30)}>
              Load more ({total - items.length} remaining)
            </Button>
          </div>
        ) : null}
      </CardContent>
    </Card>
  );
}

function ChannelsTab({ can }: { can: (p: string) => boolean }) {
  const qc = useQueryClient();
  const [dialogOpen, setDialogOpen] = React.useState(false);
  const [editing, setEditing] = React.useState<NotificationChannel | null>(null);
  const [deleting, setDeleting] = React.useState<NotificationChannel | null>(null);
  const [testing, setTesting] = React.useState<string | null>(null);

  const { data, isLoading, error, refetch, isFetching } = useQuery({
    queryKey: ["notification-channels"],
    queryFn: () => apiGet<{ channels: NotificationChannel[] }>("/notification-channels"),
  });
  const channels = data?.channels ?? [];

  const toggleMut = useMutation({
    mutationFn: (ch: NotificationChannel) => apiPatch(`/notification-channels/${ch.id}`, { name: ch.name, events: ch.events ?? [], enabled: !ch.enabled }),
    onSuccess: () => {
      toast.success("Channel updated");
      void qc.invalidateQueries({ queryKey: ["notification-channels"] });
    },
    onError: (e) => toast.error(errorMessage(e)),
  });
  const deleteMut = useMutation({
    mutationFn: (ch: NotificationChannel) => apiDelete(`/notification-channels/${ch.id}`),
    onSuccess: () => {
      toast.success("Channel deleted");
      setDeleting(null);
      void qc.invalidateQueries({ queryKey: ["notification-channels"] });
    },
    onError: (e) => {
      toast.error(errorMessage(e));
      setDeleting(null);
    },
  });
  const test = async (ch: NotificationChannel) => {
    setTesting(ch.id);
    try {
      await apiPost(`/notification-channels/${ch.id}/test`);
      toast.success("Test notification sent", { description: `Delivered through "${ch.name}". Check the destination.` });
      void qc.invalidateQueries({ queryKey: ["notification-channels"] });
    } catch (e) {
      toast.error("Test failed", { description: errorMessage(e) });
      void qc.invalidateQueries({ queryKey: ["notification-channels"] });
    } finally {
      setTesting(null);
    }
  };

  return (
    <>
      <Card>
        <CardHeader className="flex-row flex-wrap items-center justify-between gap-3">
          <div>
            <CardTitle className="flex items-center gap-2 text-[15px]">
              <BellRing className="size-4 text-primary" /> Notification channels
            </CardTitle>
            <CardDescription>Deliver platform notifications to Slack, Discord, email or your own webhook endpoint.</CardDescription>
          </div>
          <div className="flex gap-2">
            <Button variant="outline" size="sm" onClick={() => void refetch()} loading={isFetching}>
              <RefreshCw /> Refresh
            </Button>
            <Button
              size="sm"
              disabled={!can("admin")}
              onClick={() => {
                setEditing(null);
                setDialogOpen(true);
              }}
            >
              <Plus /> Add channel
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
          ) : channels.length === 0 ? (
            <EmptyState
              icon={BellRing}
              title="No notification channels"
              description="In-app notifications always work. Add Slack, Discord, email or webhook channels to be notified when deployments fail, backups finish, databases are ready or alerts fire."
              action={
                <Button
                  disabled={!can("admin")}
                  onClick={() => {
                    setEditing(null);
                    setDialogOpen(true);
                  }}
                >
                  <Plus /> Add channel
                </Button>
              }
              className="m-4 mt-0 border-0"
            />
          ) : (
            <div className="overflow-x-auto">
              <table className="w-full text-left text-[13px]">
                <thead>
                  <tr className="border-y border-border/70 text-[11px] uppercase tracking-wider text-muted-foreground">
                    <th className="px-5 py-2.5 font-medium">Channel</th>
                    <th className="px-3 py-2.5 font-medium">Destination</th>
                    <th className="px-3 py-2.5 font-medium">Categories</th>
                    <th className="px-3 py-2.5 font-medium">Last delivery</th>
                    <th className="px-3 py-2.5 font-medium">Enabled</th>
                    <th className="px-5 py-2.5 text-right font-medium">Actions</th>
                  </tr>
                </thead>
                <tbody>
                  {channels.map((ch) => {
                    const meta = KIND_META[ch.kind];
                    const failed = !!ch.last_status && ch.last_status !== "ok";
                    return (
                      <tr key={ch.id} className="border-b border-border/50 align-top last:border-0 hover:bg-muted/30">
                        <td className="px-5 py-3">
                          <div className="flex items-center gap-2.5">
                            <span className="flex size-8 shrink-0 items-center justify-center rounded-lg bg-primary/10 text-primary">
                              <meta.icon className="size-4" />
                            </span>
                            <div>
                              <div className="font-medium">{ch.name}</div>
                              <div className="text-[11.5px] text-muted-foreground">{meta.label}</div>
                            </div>
                          </div>
                        </td>
                        <td className="px-3 py-3">
                          <span className="block max-w-[240px] truncate font-mono text-[11.5px] text-muted-foreground" title={ch.target ?? ""}>
                            {ch.target ?? "—"}
                          </span>
                        </td>
                        <td className="px-3 py-3">
                          <div className="flex max-w-[220px] flex-wrap gap-1">
                            {(ch.events ?? []).length === 0 ? (
                              <Badge variant="muted">none</Badge>
                            ) : (
                              ch.events.map((ev) => (
                                <Badge key={ev} variant={ev === "*" ? "default" : "outline"} className="text-[10.5px]">
                                  {ev === "*" ? "All events" : eventLabel(ev)}
                                </Badge>
                              ))
                            )}
                          </div>
                        </td>
                        <td className="px-3 py-3">
                          {ch.last_used_at || ch.last_status ? (
                            <div>
                              <span className={cn("inline-flex items-center gap-1 text-[12px] font-medium", failed ? "text-destructive" : "text-success")}>
                                {failed ? <XCircle className="size-3.5" /> : <CheckCircle2 className="size-3.5" />}
                                {failed ? "failed" : "ok"}
                              </span>
                              {ch.last_used_at ? <div className="mt-0.5 text-[11px] text-muted-foreground">{timeAgo(ch.last_used_at)}</div> : null}
                              {failed ? <div className="mt-0.5 max-w-[220px] truncate text-[11px] text-destructive" title={ch.last_status ?? ""}>{ch.last_status}</div> : null}
                            </div>
                          ) : (
                            <span className="text-[12px] text-muted-foreground">not used yet</span>
                          )}
                        </td>
                        <td className="px-3 py-3">
                          <Switch checked={ch.enabled} onCheckedChange={() => toggleMut.mutate(ch)} disabled={!can("admin") || toggleMut.isPending} aria-label={`Toggle channel ${ch.name}`} />
                        </td>
                        <td className="px-5 py-3">
                          <div className="flex justify-end gap-1">
                            <Button variant="outline" size="sm" disabled={!can("admin")} loading={testing === ch.id} onClick={() => void test(ch)}>
                              <Send /> Test
                            </Button>
                            <Button
                              variant="ghost"
                              size="icon-sm"
                              title="Edit channel"
                              disabled={!can("admin")}
                              onClick={() => {
                                setEditing(ch);
                                setDialogOpen(true);
                              }}
                              aria-label="Edit channel"
                            >
                              <Pencil />
                            </Button>
                            <Button variant="ghost" size="icon-sm" className="hover:text-destructive" title="Delete channel" disabled={!can("admin")} onClick={() => setDeleting(ch)} aria-label="Delete channel">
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
        </CardContent>
      </Card>

      <Alert className="mt-5">
        <div>
          <AlertTitle>Delivery & security</AlertTitle>
          <AlertDescription>
            Dispatch runs asynchronously with timeouts so a slow or failing endpoint never blocks deployments or backups. Channel configuration (including SMTP passwords and webhook URLs) is encrypted with AES-256-GCM. Outbound requests to private and loopback addresses are blocked unless <span className="font-medium text-foreground">Allow private webhook targets</span> is enabled in System Settings.
          </AlertDescription>
        </div>
      </Alert>

      <ChannelDialog open={dialogOpen} onOpenChange={setDialogOpen} editing={editing} />
      <ConfirmDialog
        open={!!deleting}
        onOpenChange={(o) => !o && setDeleting(null)}
        title={`Delete channel ${deleting?.name ?? ""}?`}
        description="Notifications stop being delivered to this destination and its encrypted configuration is removed."
        confirmLabel="Delete channel"
        destructive
        loading={deleteMut.isPending}
        onConfirm={() => deleting && deleteMut.mutate(deleting)}
      />
    </>
  );
}

export default function NotificationsPage() {
  const { data: me } = useQuery({ queryKey: ["me"], queryFn: () => apiGet<{ permissions: string[] }>("/auth/me"), staleTime: 30_000 });
  const can = (p: string) => (me?.permissions ?? []).includes(p);

  return (
    <div className="lk-enter">
      <PageHeader
        title="Notifications"
        description="In-app notification history and the channels that deliver platform events to Slack, Discord, email or custom webhooks."
      />
      <Tabs defaultValue="inbox">
        <div className="-mx-4 overflow-x-auto px-4 pb-1 sm:mx-0 sm:px-0">
          <TabsList>
            <TabsTrigger value="inbox">
              <Bell className="hidden sm:block" /> Inbox
            </TabsTrigger>
            <TabsTrigger value="channels">
              <BellRing className="hidden sm:block" /> Channels
            </TabsTrigger>
          </TabsList>
        </div>
        <TabsContent value="inbox">
          <InboxTab />
        </TabsContent>
        <TabsContent value="channels">
          <ChannelsTab can={can} />
        </TabsContent>
      </Tabs>
    </div>
  );
}

export { Alert };

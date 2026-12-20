"use client";

import * as React from "react";
import { useRouter, useSearchParams } from "next/navigation";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  BellRing,
  CheckCircle2,
  DownloadCloud,
  Globe,
  KeyRound,
  Laptop,
  Lock,
  MonitorSmartphone,
  RefreshCw,
  Save,
  Server,
  Settings as SettingsIcon,
  Shield,
  ShieldCheck,
  SlidersHorizontal,
  Trash2,
  UserPlus,
  Users,
} from "lucide-react";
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
  formatDuration,
  timeAgo,
} from "@lowkey/ui";
import type { Administrator, ApiToken, MeResponse, PlatformSettings, Role, SessionInfo, SystemInfo } from "@lowkey/types";
import { CodeBlock } from "@/components/code-block";
import { ConfirmDialog, ErrorState, FormError, InfoRow, LoadingState, PageHeader, StatusBadge, TableSkeleton } from "@/components/shared";
import { apiDelete, apiGet, apiPatch, apiPost, apiPut, errorMessage } from "@/lib/api";

const ROLE_INFO: Record<Role, { label: string; hint: string; badge: "default" | "secondary" | "info" | "outline" }> = {
  owner: { label: "Owner", hint: "Full access, including managing other owners.", badge: "default" },
  admin: { label: "Admin", hint: "Full access to the platform, settings and integrations.", badge: "secondary" },
  operator: { label: "Operator", hint: "Deploy, operate workloads and manage resources. No admin settings.", badge: "info" },
  viewer: { label: "Viewer", hint: "Read-only access to the dashboard and API.", badge: "outline" },
};

// ---------------------------------------------------------------------------
// General settings
// ---------------------------------------------------------------------------

function GeneralTab({ settings, canAdmin }: { settings: PlatformSettings; canAdmin: boolean }) {
  const qc = useQueryClient();
  const [form, setForm] = React.useState<PlatformSettings>(settings);
  const [error, setError] = React.useState<unknown>(null);

  React.useEffect(() => {
    setForm(settings);
  }, [settings]);

  const dirty = JSON.stringify(form) !== JSON.stringify(settings);
  const mut = useMutation({
    mutationFn: () => apiPut<{ settings: PlatformSettings }>("/settings", form),
    onSuccess: () => {
      toast.success("Settings saved");
      setError(null);
      void qc.invalidateQueries({ queryKey: ["settings"] });
      void qc.invalidateQueries({ queryKey: ["monitoring"] });
      void qc.invalidateQueries({ queryKey: ["dashboard"] });
    },
    onError: (e) => setError(e),
  });
  const fields = error instanceof Error && "fields" in error ? ((error as { fields?: Record<string, string> }).fields ?? {}) : {};
  const set = <K extends keyof PlatformSettings>(k: K, v: PlatformSettings[K]) => setForm((s) => ({ ...s, [k]: v }));

  return (
    <form
      className="space-y-5"
      onSubmit={(e) => {
        e.preventDefault();
        setError(null);
        mut.mutate();
      }}
    >
      {error ? <FormError error={error} /> : null}
      {!canAdmin ? (
        <Alert>
          <div>
            <AlertDescription>Only owners and administrators can change platform settings. You can review the current values below.</AlertDescription>
          </div>
        </Alert>
      ) : null}

      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2 text-[15px]">
            <SettingsIcon className="size-4 text-primary" /> Branding & workspace
          </CardTitle>
          <CardDescription>Shown in the dashboard title, sidebar and installer scripts.</CardDescription>
        </CardHeader>
        <CardContent className="grid gap-4 sm:grid-cols-2">
          <Field label="Platform name" htmlFor="set-platform" error={fields.platform_name} required hint="Displayed at the top of the sidebar and login page.">
            <Input id="set-platform" value={form.platform_name} onChange={(e) => set("platform_name", e.target.value)} disabled={!canAdmin} />
          </Field>
          <Field label="Workspace name" htmlFor="set-workspace" error={fields.workspace_name} required hint="Default project workspace label across the dashboard.">
            <Input id="set-workspace" value={form.workspace_name} onChange={(e) => set("workspace_name", e.target.value)} disabled={!canAdmin} />
          </Field>
          <Field label="Installer domain" htmlFor="set-installer-domain" error={fields.installer_domain} hint="Domain used in copy-paste install commands and links. Leave blank to use the current request host." className="sm:col-span-2">
            <Input id="set-installer-domain" value={form.installer_domain} onChange={(e) => set("installer_domain", e.target.value)} placeholder="panel.example.com" className="font-mono text-[12.5px]" disabled={!canAdmin} />
          </Field>
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2 text-[15px]">
            <ShieldCheck className="size-4 text-primary" /> Certificates & updates
          </CardTitle>
          <CardDescription>ACME registration used by Caddy on nodes and the release channel for update checks.</CardDescription>
        </CardHeader>
        <CardContent className="grid gap-4 sm:grid-cols-2">
          <Field label="ACME email" htmlFor="set-acme" error={fields.acme_email} hint="Recommended by Let's Encrypt for expiry notices. Optional.">
            <Input id="set-acme" type="email" value={form.acme_email} onChange={(e) => set("acme_email", e.target.value)} placeholder="ops@example.com" disabled={!canAdmin} />
          </Field>
          <Field label="Update channel" error={fields.update_channel} hint="Stable receives tested releases; beta receives early builds.">
            <Select value={form.update_channel} onValueChange={(v) => set("update_channel", v)} disabled={!canAdmin}>
              <SelectTrigger>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="stable">Stable</SelectItem>
                <SelectItem value="beta">Beta</SelectItem>
              </SelectContent>
            </Select>
          </Field>
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2 text-[15px]">
            <BellRing className="size-4 text-primary" /> Outbound network policy
          </CardTitle>
          <CardDescription>Controls where outgoing webhooks, notification channels and backup S3 uploads may connect.</CardDescription>
        </CardHeader>
        <CardContent>
          <label className="flex items-start justify-between gap-4 rounded-lg border border-border/70 px-3.5 py-3">
            <span>
              <span className="text-[13px] font-medium">Allow private webhook targets</span>
              <span className="mt-0.5 block text-[12px] leading-relaxed text-muted-foreground">
                By default outbound webhook and notification requests are blocked from resolving to loopback, link-local and private (RFC 1918) addresses to prevent SSRF. Enable only when your endpoints legitimately live on a private network. Slack and Discord webhooks must always use their official hosts.
              </span>
            </span>
            <Switch checked={form.allow_private_webhooks} onCheckedChange={(c) => set("allow_private_webhooks", c)} disabled={!canAdmin} />
          </label>
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2 text-[15px]">
            <SlidersHorizontal className="size-4 text-primary" /> Data retention
          </CardTitle>
          <CardDescription>A background maintenance job prunes old metrics, logs, audits and backups beyond these windows.</CardDescription>
        </CardHeader>
        <CardContent className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
          <Field label="Metrics (days)" htmlFor="set-metrics-ret" error={fields.metrics_retention_days} hint="1–90 days">
            <Input id="set-metrics-ret" type="number" min={1} max={90} value={form.metrics_retention_days} onChange={(e) => set("metrics_retention_days", Number(e.target.value))} disabled={!canAdmin} />
          </Field>
          <Field label="System logs (days)" htmlFor="set-logs-ret" error={fields.log_retention_days} hint="1–365 days">
            <Input id="set-logs-ret" type="number" min={1} max={365} value={form.log_retention_days} onChange={(e) => set("log_retention_days", Number(e.target.value))} disabled={!canAdmin} />
          </Field>
          <Field label="Audit trail (days)" htmlFor="set-audit-ret" error={fields.audit_retention_days} hint="7–3650 days">
            <Input id="set-audit-ret" type="number" min={7} max={3650} value={form.audit_retention_days} onChange={(e) => set("audit_retention_days", Number(e.target.value))} disabled={!canAdmin} />
          </Field>
          <Field label="Backups (days)" htmlFor="set-backup-ret" error={fields.backup_retention_days} hint="1–3650 days">
            <Input id="set-backup-ret" type="number" min={1} max={3650} value={form.backup_retention_days} onChange={(e) => set("backup_retention_days", Number(e.target.value))} disabled={!canAdmin} />
          </Field>
        </CardContent>
      </Card>

      {canAdmin ? (
        <div className="sticky bottom-4 z-10 flex items-center justify-between gap-3 rounded-xl border border-border bg-card/95 px-4 py-3 shadow-lg backdrop-blur">
          <span className="text-[12.5px] text-muted-foreground">{dirty ? "You have unsaved changes." : "All changes saved."}</span>
          <div className="flex gap-2">
            <Button type="button" variant="outline" size="sm" disabled={!dirty || mut.isPending} onClick={() => { setForm(settings); setError(null); }}>
              Discard
            </Button>
            <Button type="submit" size="sm" loading={mut.isPending} disabled={!dirty}>
              <Save /> Save settings
            </Button>
          </div>
        </div>
      ) : null}
    </form>
  );
}

// ---------------------------------------------------------------------------
// Thresholds
// ---------------------------------------------------------------------------

function ThresholdsTab({ settings, canAdmin }: { settings: PlatformSettings; canAdmin: boolean }) {
  const qc = useQueryClient();
  const [form, setForm] = React.useState(settings);
  const [error, setError] = React.useState<unknown>(null);
  React.useEffect(() => setForm(settings), [settings]);

  const dirty = JSON.stringify(form) !== JSON.stringify(settings);
  const mut = useMutation({
    mutationFn: () => apiPut<{ settings: PlatformSettings }>("/settings", form),
    onSuccess: () => {
      toast.success("Alert thresholds saved");
      setError(null);
      void qc.invalidateQueries({ queryKey: ["settings"] });
      void qc.invalidateQueries({ queryKey: ["monitoring"] });
    },
    onError: (e) => setError(e),
  });
  const fields = error instanceof Error && "fields" in error ? ((error as { fields?: Record<string, string> }).fields ?? {}) : {};
  const th = form.alert_thresholds;
  const setTh = <K extends keyof PlatformSettings["alert_thresholds"]>(k: K, v: number) => setForm((s) => ({ ...s, alert_thresholds: { ...s.alert_thresholds, [k]: v } }));
  const rows: { key: keyof PlatformSettings["alert_thresholds"]; label: string; hint: string; min: number; max: number; unit: string }[] = [
    { key: "cpu_percent", label: "CPU usage", hint: "Alert when a node's CPU utilization stays above this percentage.", min: 10, max: 100, unit: "%" },
    { key: "memory_percent", label: "Memory usage", hint: "Alert when memory utilization exceeds this percentage.", min: 10, max: 100, unit: "%" },
    { key: "disk_percent", label: "Disk usage", hint: "Alert when disk utilization on a node exceeds this percentage.", min: 10, max: 100, unit: "%" },
    { key: "offline_after_seconds", label: "Node offline after", hint: "Mark a node offline and raise an alert after this many seconds without a heartbeat. 60–120 is typical.", min: 30, max: 900, unit: "seconds" },
    { key: "ssl_expiry_days", label: "Certificate expiry warning", hint: "Raise a warning when a certificate expires within this many days.", min: 1, max: 90, unit: "days" },
    { key: "deployment_timeout_minutes", label: "Deployment timeout", hint: "A deployment still running after this long is marked failed and cleaned up.", min: 5, max: 240, unit: "minutes" },
  ];

  return (
    <form
      className="space-y-5"
      onSubmit={(e) => {
        e.preventDefault();
        setError(null);
        mut.mutate();
      }}
    >
      {error ? <FormError error={error} /> : null}
      <Card>
        <CardHeader>
          <CardTitle className="text-[15px]">Alert thresholds</CardTitle>
          <CardDescription>Evaluated every 30 seconds by the scheduler. When a threshold is crossed an alert is created, a notification is sent to your channels and a webhook event fires; when the condition clears the alert resolves automatically.</CardDescription>
        </CardHeader>
        <CardContent className="grid gap-4 sm:grid-cols-2 xl:grid-cols-3">
          {rows.map((r) => (
            <Field key={r.key} label={`${r.label} (${r.unit})`} htmlFor={`th-${r.key}`} error={fields[r.key]} hint={r.hint}>
              <Input
                id={`th-${r.key}`}
                type="number"
                min={r.min}
                max={r.max}
                value={th[r.key]}
                onChange={(e) => setTh(r.key, Number(e.target.value))}
                disabled={!canAdmin}
                className="max-w-[180px] font-mono"
              />
            </Field>
          ))}
        </CardContent>
      </Card>
      <Alert>
        <div>
          <AlertTitle>How alerts behave</AlertTitle>
          <AlertDescription>
            Resource alerts fire when usage crosses the threshold and auto-resolve when usage drops below it. A node is marked offline when no heartbeat arrives for the configured window, an application whose latest deployment failed with no healthy version is flagged unhealthy, and certificates raise a warning as they approach expiry. Failed deployments and backups send notifications and webhook events immediately. You can acknowledge or resolve alerts manually on the Monitoring page.
          </AlertDescription>
        </div>
      </Alert>
      {canAdmin ? (
        <div className="flex justify-end gap-2">
          <Button type="button" variant="outline" disabled={!dirty || mut.isPending} onClick={() => setForm(settings)}>
            Discard
          </Button>
          <Button type="submit" loading={mut.isPending} disabled={!dirty}>
            <Save /> Save thresholds
          </Button>
        </div>
      ) : null}
    </form>
  );
}

// ---------------------------------------------------------------------------
// Profile
// ---------------------------------------------------------------------------

function ProfileTab({ me }: { me: MeResponse }) {
  const qc = useQueryClient();
  const [profile, setProfile] = React.useState({ name: me.admin.name, email: me.admin.email });
  const [profileError, setProfileError] = React.useState<unknown>(null);
  const [pw, setPw] = React.useState({ current_password: "", new_password: "", confirm: "" });
  const [pwError, setPwError] = React.useState<string | null>(null);
  const [twoFaSetup, setTwoFaSetup] = React.useState<{ secret: string; otpauth_url: string } | null>(null);
  const [code, setCode] = React.useState("");
  const [disableOpen, setDisableOpen] = React.useState(false);
  const [disableForm, setDisableForm] = React.useState({ password: "", code: "" });

  React.useEffect(() => {
    setProfile({ name: me.admin.name, email: me.admin.email });
  }, [me.admin.name, me.admin.email]);

  const { data: sessionsData, refetch: refetchSessions } = useQuery({ queryKey: ["sessions"], queryFn: () => apiGet<{ sessions: SessionInfo[]; current_session_id: string }>("/auth/sessions") });
  const { data: tokensData } = useQuery({ queryKey: ["api-tokens"], queryFn: () => apiGet<{ api_tokens: ApiToken[] }>("/auth/api-tokens") });

  const profileMut = useMutation({
    mutationFn: () => apiPatch("/auth/profile", { name: profile.name.trim(), email: profile.email.trim() }),
    onSuccess: () => {
      toast.success("Profile updated");
      setProfileError(null);
      void qc.invalidateQueries({ queryKey: ["me"] });
    },
    onError: (e) => setProfileError(e),
  });
  const pwMut = useMutation({
    mutationFn: () => apiPost("/auth/password", { current_password: pw.current_password, new_password: pw.new_password }),
    onSuccess: () => {
      toast.success("Password changed", { description: "All other sessions were signed out." });
      setPw({ current_password: "", new_password: "", confirm: "" });
      setPwError(null);
      void refetchSessions();
    },
    onError: (e) => setPwError(errorMessage(e)),
  });
  const setupMut = useMutation({
    mutationFn: () => apiPost<{ secret: string; otpauth_url: string }>("/auth/2fa/setup"),
    onSuccess: (res) => {
      setTwoFaSetup(res);
      setCode("");
    },
    onError: (e) => toast.error(errorMessage(e)),
  });
  const enableMut = useMutation({
    mutationFn: () => apiPost("/auth/2fa/enable", { code: code.trim() }),
    onSuccess: () => {
      toast.success("Two-factor authentication enabled");
      setTwoFaSetup(null);
      setCode("");
      void qc.invalidateQueries({ queryKey: ["me"] });
    },
    onError: (e) => toast.error(errorMessage(e)),
  });
  const disableMut = useMutation({
    mutationFn: () => apiPost("/auth/2fa/disable", disableForm),
    onSuccess: () => {
      toast.success("Two-factor authentication disabled");
      setDisableOpen(false);
      setDisableForm({ password: "", code: "" });
      void qc.invalidateQueries({ queryKey: ["me"] });
    },
    onError: (e) => toast.error(errorMessage(e)),
  });
  const revokeMut = useMutation({
    mutationFn: (id: string) => apiDelete(`/auth/sessions/${id}`),
    onSuccess: () => {
      toast.success("Session revoked");
      void refetchSessions();
    },
    onError: (e) => toast.error(errorMessage(e)),
  });
  const revokeOthersMut = useMutation({
    mutationFn: () => apiDelete("/auth/sessions"),
    onSuccess: () => {
      toast.success("Other sessions revoked");
      void refetchSessions();
    },
    onError: (e) => toast.error(errorMessage(e)),
  });

  const profileFields = profileError instanceof Error && "fields" in profileError ? ((profileError as { fields?: Record<string, string> }).fields ?? {}) : {};
  const sessions = sessionsData?.sessions ?? [];
  const currentSessionId = sessionsData?.current_session_id ?? "";
  const activeTokens = (tokensData?.api_tokens ?? []).filter((t) => !t.revoked_at && (!t.expires_at || new Date(t.expires_at) > new Date())).length;
  const pwMismatch = pw.confirm.length > 0 && pw.new_password !== pw.confirm;
  const pwShort = pw.new_password.length > 0 && pw.new_password.length < 12;

  return (
    <div className="space-y-5">
      <div className="grid gap-5 lg:grid-cols-2">
        <Card>
          <CardHeader>
            <CardTitle className="text-[15px]">Profile</CardTitle>
            <CardDescription>Your name and sign-in email.</CardDescription>
          </CardHeader>
          <CardContent>
            <form
              className="space-y-4"
              onSubmit={(e) => {
                e.preventDefault();
                profileMut.mutate();
              }}
            >
              {profileError ? <FormError error={profileError} /> : null}
              <Field label="Name" htmlFor="pf-name" error={profileFields.name} required>
                <Input id="pf-name" value={profile.name} onChange={(e) => setProfile((s) => ({ ...s, name: e.target.value }))} />
              </Field>
              <Field label="Email" htmlFor="pf-email" error={profileFields.email} required>
                <Input id="pf-email" type="email" value={profile.email} onChange={(e) => setProfile((s) => ({ ...s, email: e.target.value }))} />
              </Field>
              <div className="flex items-center justify-between">
                <Badge variant={ROLE_INFO[me.admin.role].badge}>{ROLE_INFO[me.admin.role].label}</Badge>
                <Button type="submit" size="sm" loading={profileMut.isPending} disabled={profile.name === me.admin.name && profile.email === me.admin.email}>
                  <Save /> Save profile
                </Button>
              </div>
            </form>
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2 text-[15px]">
              <Lock className="size-4 text-primary" /> Password
            </CardTitle>
            <CardDescription>At least 12 characters. Argon2id hashed. Changing it signs out all other sessions.</CardDescription>
          </CardHeader>
          <CardContent>
            <form
              className="space-y-4"
              onSubmit={(e) => {
                e.preventDefault();
                setPwError(null);
                pwMut.mutate();
              }}
            >
              {pwError ? (
                <Alert variant="destructive">
                  <div>
                    <AlertTitle>Could not change password</AlertTitle>
                    <AlertDescription>{pwError}</AlertDescription>
                  </div>
                </Alert>
              ) : null}
              <Field label="Current password" htmlFor="pw-current" required>
                <Input id="pw-current" type="password" value={pw.current_password} onChange={(e) => setPw((s) => ({ ...s, current_password: e.target.value }))} autoComplete="current-password" />
              </Field>
              <div className="grid gap-4 sm:grid-cols-2">
                <Field label="New password" htmlFor="pw-new" required hint={pwShort ? undefined : "Minimum 12 characters."} error={pwShort ? "Password must be at least 12 characters." : undefined}>
                  <Input id="pw-new" type="password" value={pw.new_password} onChange={(e) => setPw((s) => ({ ...s, new_password: e.target.value }))} autoComplete="new-password" />
                </Field>
                <Field label="Confirm new password" htmlFor="pw-confirm" required error={pwMismatch ? "Passwords do not match." : undefined}>
                  <Input id="pw-confirm" type="password" value={pw.confirm} onChange={(e) => setPw((s) => ({ ...s, confirm: e.target.value }))} autoComplete="new-password" />
                </Field>
              </div>
              <div className="flex justify-end">
                <Button type="submit" size="sm" loading={pwMut.isPending} disabled={!pw.current_password || pw.new_password.length < 12 || pwMismatch || !pw.confirm}>
                  <KeyRound /> Change password
                </Button>
              </div>
            </form>
          </CardContent>
        </Card>
      </div>

      <Card>
        <CardHeader className="flex-row flex-wrap items-start justify-between gap-3">
          <div>
            <CardTitle className="flex items-center gap-2 text-[15px]">
              <Shield className="size-4 text-primary" /> Two-factor authentication
            </CardTitle>
            <CardDescription>Protect your account with a TOTP authenticator app (1Password, Bitwarden, Google Authenticator, Aegis…).</CardDescription>
          </div>
          {me.admin.totp_enabled ? (
            <Badge variant="success">
              <CheckCircle2 /> Enabled
            </Badge>
          ) : (
            <Badge variant="warning">Not enabled</Badge>
          )}
        </CardHeader>
        <CardContent className="space-y-4">
          {me.admin.totp_enabled ? (
            <div className="flex flex-wrap items-center justify-between gap-3">
              <p className="max-w-xl text-[13px] text-muted-foreground">
                Signing in requires your password and a 6-digit code from your authenticator app. Disabling two-factor authentication requires your password and a current code.
              </p>
              <Button variant="outline" size="sm" onClick={() => { setDisableForm({ password: "", code: "" }); setDisableOpen(true); }}>
                Disable 2FA…
              </Button>
            </div>
          ) : twoFaSetup ? (
            <div className="space-y-4">
              <Alert>
                <div>
                  <AlertTitle>Add this account to your authenticator app</AlertTitle>
                  <AlertDescription>Enter the setup key manually in your authenticator app (time-based, 6 digits, SHA-1), or paste the otpauth:// URI if your app supports it. Then enter the generated code below.</AlertDescription>
                </div>
              </Alert>
              <div className="grid gap-4 md:grid-cols-2">
                <div>
                  <div className="mb-1.5 text-[11px] font-semibold uppercase tracking-wider text-muted-foreground">Setup key</div>
                  <CodeBlock code={twoFaSetup.secret} wrap maxHeight={70} />
                </div>
                <div>
                  <div className="mb-1.5 text-[11px] font-semibold uppercase tracking-wider text-muted-foreground">otpauth URI</div>
                  <CodeBlock code={twoFaSetup.otpauth_url} wrap maxHeight={70} />
                </div>
              </div>
              <div className="flex flex-wrap items-end gap-2">
                <Field label="6-digit code" htmlFor="totp-code">
                  <Input id="totp-code" value={code} onChange={(e) => setCode(e.target.value.replace(/\D/g, "").slice(0, 6))} placeholder="123456" className="w-36 font-mono tracking-[0.3em]" inputMode="numeric" autoComplete="one-time-code" />
                </Field>
                <Button onClick={() => enableMut.mutate()} loading={enableMut.isPending} disabled={code.length !== 6}>
                  Verify & enable
                </Button>
                <Button variant="ghost" onClick={() => setTwoFaSetup(null)}>
                  Cancel
                </Button>
              </div>
            </div>
          ) : (
            <div className="flex flex-wrap items-center justify-between gap-3">
              <p className="max-w-xl text-[13px] leading-relaxed text-muted-foreground">
                Two-factor authentication adds a second step to every sign-in. We strongly recommend enabling it for all administrators, especially when the panel is reachable from the internet.
              </p>
              <Button size="sm" onClick={() => setupMut.mutate()} loading={setupMut.isPending}>
                <ShieldCheck /> Set up 2FA
              </Button>
            </div>
          )}
        </CardContent>
      </Card>

      <div className="grid gap-5 lg:grid-cols-3">
        <Card className="lg:col-span-2">
          <CardHeader className="flex-row items-center justify-between gap-3">
            <div>
              <CardTitle className="flex items-center gap-2 text-[15px]">
                <MonitorSmartphone className="size-4 text-primary" /> Active sessions
              </CardTitle>
              <CardDescription>Browser sessions signed in to your account. Revoke anything you do not recognize.</CardDescription>
            </div>
            <Button variant="outline" size="sm" onClick={() => revokeOthersMut.mutate()} loading={revokeOthersMut.isPending} disabled={sessions.filter((s) => s.id !== currentSessionId).length === 0}>
              Sign out all others
            </Button>
          </CardHeader>
          <CardContent className="px-0 pb-0">
            {sessions.length === 0 ? (
              <p className="px-5 pb-5 text-[13px] text-muted-foreground">No active sessions. You are authenticated with an API token or the session list has expired.</p>
            ) : (
              <div className="overflow-x-auto">
                <table className="w-full text-left text-[12.5px]">
                  <thead>
                    <tr className="border-y border-border/70 text-[11px] uppercase tracking-wider text-muted-foreground">
                      <th className="px-5 py-2 font-medium">Device</th>
                      <th className="px-3 py-2 font-medium">IP</th>
                      <th className="px-3 py-2 font-medium">Last seen</th>
                      <th className="px-3 py-2 font-medium">Expires</th>
                      <th className="px-5 py-2 text-right font-medium">Action</th>
                    </tr>
                  </thead>
                  <tbody>
                    {sessions.map((s) => {
                      const current = s.id === currentSessionId;
                      return (
                        <tr key={s.id} className="border-b border-border/50 last:border-0">
                          <td className="px-5 py-2.5">
                            <div className="flex items-center gap-2">
                              <Laptop className="size-3.5 text-muted-foreground" />
                              <span className="max-w-[260px] truncate" title={s.user_agent ?? ""}>
                                {s.user_agent || "Unknown device"}
                              </span>
                              {current ? <Badge variant="success">this device</Badge> : null}
                            </div>
                          </td>
                          <td className="px-3 py-2.5 font-mono text-[11.5px] text-muted-foreground">{s.ip || "—"}</td>
                          <td className="px-3 py-2.5 text-muted-foreground">{timeAgo(s.last_seen_at)}</td>
                          <td className="px-3 py-2.5 text-muted-foreground">{formatDate(s.expires_at)}</td>
                          <td className="px-5 py-2.5 text-right">
                            {current ? (
                              <span className="text-[11.5px] text-muted-foreground">current</span>
                            ) : (
                              <Button variant="ghost" size="icon-sm" className="hover:text-destructive" onClick={() => revokeMut.mutate(s.id)} aria-label="Revoke session">
                                <Trash2 />
                              </Button>
                            )}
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

        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2 text-[15px]">
              <KeyRound className="size-4 text-primary" /> API tokens
            </CardTitle>
            <CardDescription>Automation credentials attached to your account.</CardDescription>
          </CardHeader>
          <CardContent className="space-y-3">
            <div className="text-[28px] font-semibold tabular-nums">{activeTokens}</div>
            <p className="text-[12.5px] leading-relaxed text-muted-foreground">Active (non-revoked, unexpired) tokens. Create, inspect and revoke tokens on the API &amp; Webhooks page.</p>
            <Button variant="outline" size="sm" asChild>
              <a href="/developer">Manage API tokens</a>
            </Button>
          </CardContent>
        </Card>
      </div>

      <Dialog open={disableOpen} onOpenChange={setDisableOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Disable two-factor authentication?</DialogTitle>
            <DialogDescription>Confirm your password and a current authenticator code. Your account will be protected by password only until you enable 2FA again.</DialogDescription>
          </DialogHeader>
          <div className="space-y-4">
            <Field label="Password" htmlFor="dis-pw" required>
              <Input id="dis-pw" type="password" value={disableForm.password} onChange={(e) => setDisableForm((s) => ({ ...s, password: e.target.value }))} autoComplete="current-password" />
            </Field>
            <Field label="Authenticator code" htmlFor="dis-code" required>
              <Input id="dis-code" value={disableForm.code} onChange={(e) => setDisableForm((s) => ({ ...s, code: e.target.value.replace(/\D/g, "").slice(0, 6) }))} placeholder="123456" className="w-36 font-mono tracking-[0.3em]" inputMode="numeric" />
            </Field>
            {disableMut.error ? <p className="text-[12.5px] text-destructive">{errorMessage(disableMut.error)}</p> : null}
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setDisableOpen(false)}>
              Cancel
            </Button>
            <Button variant="destructive" loading={disableMut.isPending} disabled={!disableForm.password || disableForm.code.length !== 6} onClick={() => disableMut.mutate()}>
              Disable 2FA
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}

// ---------------------------------------------------------------------------
// Administrators
// ---------------------------------------------------------------------------

function AdminsTab({ me, canAdmin }: { me: MeResponse; canAdmin: boolean }) {
  const qc = useQueryClient();
  const [addOpen, setAddOpen] = React.useState(false);
  const [form, setForm] = React.useState({ name: "", email: "", password: "", role: "operator" as Role });
  const [formError, setFormError] = React.useState<unknown>(null);
  const [deleting, setDeleting] = React.useState<Administrator | null>(null);

  const { data, isLoading, error, refetch, isFetching } = useQuery({ queryKey: ["administrators"], queryFn: () => apiGet<{ administrators: Administrator[] }>("/administrators") });
  const admins = data?.administrators ?? [];

  const addMut = useMutation({
    mutationFn: () => apiPost("/administrators", { name: form.name.trim(), email: form.email.trim(), password: form.password, role: form.role }),
    onSuccess: () => {
      toast.success("Administrator created");
      setAddOpen(false);
      setForm({ name: "", email: "", password: "", role: "operator" });
      void qc.invalidateQueries({ queryKey: ["administrators"] });
    },
    onError: (e) => setFormError(e),
  });
  const patchMut = useMutation({
    mutationFn: ({ id, body }: { id: string; body: { role?: Role; is_active?: boolean } }) => apiPatch(`/administrators/${id}`, body),
    onSuccess: () => {
      toast.success("Administrator updated");
      void qc.invalidateQueries({ queryKey: ["administrators"] });
    },
    onError: (e) => toast.error(errorMessage(e)),
  });
  const deleteMut = useMutation({
    mutationFn: (a: Administrator) => apiDelete(`/administrators/${a.id}`),
    onSuccess: () => {
      toast.success("Administrator removed");
      setDeleting(null);
      void qc.invalidateQueries({ queryKey: ["administrators"] });
    },
    onError: (e) => {
      toast.error(errorMessage(e));
      setDeleting(null);
    },
  });

  const fields = formError instanceof Error && "fields" in formError ? ((formError as { fields?: Record<string, string> }).fields ?? {}) : {};
  const isOwner = me.admin.role === "owner";

  return (
    <div className="space-y-5">
      <Alert>
        <div>
          <AlertTitle>Private by design: no public registration</AlertTitle>
          <AlertDescription>Only the first-run owner account can be created without signing in. Every other administrator is invited here by an owner or admin. Roles control what each person can do; API tokens cannot exceed their owner&apos;s role.</AlertDescription>
        </div>
      </Alert>

      <Card>
        <CardHeader className="flex-row flex-wrap items-center justify-between gap-3">
          <div>
            <CardTitle className="text-[15px]">Administrators</CardTitle>
            <CardDescription>{admins.length} account{admins.length === 1 ? "" : "s"} with access to this panel</CardDescription>
          </div>
          <div className="flex gap-2">
            <Button variant="outline" size="sm" onClick={() => void refetch()} loading={isFetching}>
              <RefreshCw /> Refresh
            </Button>
            <Button
              size="sm"
              disabled={!canAdmin}
              onClick={() => {
                setForm({ name: "", email: "", password: "", role: "operator" });
                setFormError(null);
                setAddOpen(true);
              }}
            >
              <UserPlus /> Add administrator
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
          ) : (
            <div className="overflow-x-auto">
              <table className="w-full text-left text-[13px]">
                <thead>
                  <tr className="border-y border-border/70 text-[11px] uppercase tracking-wider text-muted-foreground">
                    <th className="px-5 py-2.5 font-medium">Administrator</th>
                    <th className="px-3 py-2.5 font-medium">Role</th>
                    <th className="px-3 py-2.5 font-medium">2FA</th>
                    <th className="hidden px-3 py-2.5 font-medium md:table-cell">Last login</th>
                    <th className="px-3 py-2.5 font-medium">Active</th>
                    <th className="px-5 py-2.5 text-right font-medium">Actions</th>
                  </tr>
                </thead>
                <tbody>
                  {admins.map((a) => {
                    const self = a.id === me.admin.id;
                    const locked = !canAdmin || self || (a.role === "owner" && !isOwner);
                    return (
                      <tr key={a.id} className="border-b border-border/50 last:border-0 hover:bg-muted/30">
                        <td className="px-5 py-3">
                          <div className="flex items-center gap-2">
                            <span className="font-medium">{a.name}</span>
                            {self ? <Badge variant="outline">you</Badge> : null}
                          </div>
                          <div className="mt-0.5 text-[11.5px] text-muted-foreground">{a.email}</div>
                        </td>
                        <td className="px-3 py-3">
                          {locked ? (
                            <Badge variant={ROLE_INFO[a.role].badge}>{ROLE_INFO[a.role].label}</Badge>
                          ) : (
                            <Select value={a.role} onValueChange={(v) => patchMut.mutate({ id: a.id, body: { role: v as Role } })} disabled={patchMut.isPending}>
                              <SelectTrigger className="h-8 w-32 text-[12px]">
                                <SelectValue />
                              </SelectTrigger>
                              <SelectContent>
                                {(Object.keys(ROLE_INFO) as Role[]).map((r) => (
                                  <SelectItem key={r} value={r} disabled={r === "owner" && !isOwner}>
                                    {ROLE_INFO[r].label}
                                  </SelectItem>
                                ))}
                              </SelectContent>
                            </Select>
                          )}
                        </td>
                        <td className="px-3 py-3">{a.totp_enabled ? <Badge variant="success">enabled</Badge> : <Badge variant="outline">off</Badge>}</td>
                        <td className="hidden px-3 py-3 text-[12px] text-muted-foreground md:table-cell">{a.last_login_at ? timeAgo(a.last_login_at) : "never"}</td>
                        <td className="px-3 py-3">
                          <Switch
                            checked={a.is_active}
                            disabled={locked || patchMut.isPending}
                            onCheckedChange={(c) => patchMut.mutate({ id: a.id, body: { is_active: c } })}
                            aria-label={`Toggle active for ${a.email}`}
                          />
                        </td>
                        <td className="px-5 py-3 text-right">
                          <Button variant="ghost" size="icon-sm" className="hover:text-destructive" disabled={locked} onClick={() => setDeleting(a)} aria-label="Delete administrator">
                            <Trash2 />
                          </Button>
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

      <div className="grid gap-4 md:grid-cols-2 xl:grid-cols-4">
        {(Object.keys(ROLE_INFO) as Role[]).map((r) => (
          <div key={r} className="rounded-xl border border-border bg-card p-4">
            <Badge variant={ROLE_INFO[r].badge}>{ROLE_INFO[r].label}</Badge>
            <p className="mt-2 text-[12.5px] leading-relaxed text-muted-foreground">{ROLE_INFO[r].hint}</p>
          </div>
        ))}
      </div>

      <Dialog open={addOpen} onOpenChange={setAddOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Add administrator</DialogTitle>
            <DialogDescription>They can sign in immediately with this email and password. Share the password through a secure channel and ask them to change it and enable 2FA.</DialogDescription>
          </DialogHeader>
          <form
            className="space-y-4"
            onSubmit={(e) => {
              e.preventDefault();
              setFormError(null);
              addMut.mutate();
            }}
          >
            {formError ? <FormError error={formError} /> : null}
            <div className="grid gap-4 sm:grid-cols-2">
              <Field label="Name" htmlFor="adm-name" error={fields.name} required>
                <Input id="adm-name" value={form.name} onChange={(e) => setForm((s) => ({ ...s, name: e.target.value }))} />
              </Field>
              <Field label="Email" htmlFor="adm-email" error={fields.email} required>
                <Input id="adm-email" type="email" value={form.email} onChange={(e) => setForm((s) => ({ ...s, email: e.target.value }))} autoComplete="off" />
              </Field>
              <Field label="Temporary password" htmlFor="adm-pass" error={fields.password} required hint="At least 12 characters.">
                <Input id="adm-pass" type="password" value={form.password} onChange={(e) => setForm((s) => ({ ...s, password: e.target.value }))} autoComplete="new-password" />
              </Field>
              <Field label="Role" error={fields.role} required>
                <Select value={form.role} onValueChange={(v) => setForm((s) => ({ ...s, role: v as Role }))}>
                  <SelectTrigger>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {(Object.keys(ROLE_INFO) as Role[]).map((r) => (
                      <SelectItem key={r} value={r} disabled={r === "owner" && !isOwner}>
                        {ROLE_INFO[r].label}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </Field>
            </div>
            <DialogFooter>
              <Button type="button" variant="outline" onClick={() => setAddOpen(false)}>
                Cancel
              </Button>
              <Button type="submit" loading={addMut.isPending}>
                <UserPlus /> Add administrator
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      <ConfirmDialog
        open={!!deleting}
        onOpenChange={(o) => !o && setDeleting(null)}
        title={`Remove administrator ${deleting?.name ?? ""}?`}
        description="Their sessions are revoked immediately and they can no longer sign in. API tokens they created are revoked with the account."
        confirmLabel="Remove administrator"
        destructive
        loading={deleteMut.isPending}
        onConfirm={() => deleting && deleteMut.mutate(deleting)}
      />
    </div>
  );
}

// ---------------------------------------------------------------------------
// System
// ---------------------------------------------------------------------------

function SystemTab() {
  const { data: info, isLoading, error, refetch, isFetching } = useQuery({ queryKey: ["system", "info"], queryFn: () => apiGet<SystemInfo>("/system/info"), refetchInterval: 30_000 });
  const [updateResult, setUpdateResult] = React.useState<{ configured: boolean; current: string; latest?: string; update_available?: boolean; released_at?: string; notes?: string; message?: string; error?: string } | null>(null);
  const { data: backupsData } = useQuery({ queryKey: ["backups"], queryFn: () => apiGet<{ backups: { type: string; status: string }[] }>("/backups?limit=100"), staleTime: 60_000 });

  const checkMut = useMutation({
    mutationFn: () => apiPost<NonNullable<typeof updateResult>>("/system/check-updates"),
    onSuccess: (res) => {
      setUpdateResult(res);
      if (res.update_available) toast.info(`Update available: ${res.latest}`);
      else if (res.error) toast.warning("Update check failed", { description: res.error });
      else if (!res.configured) toast.info("Update manifest not configured", { description: res.message });
      else toast.success("You are running the latest version");
    },
    onError: (e) => toast.error(errorMessage(e)),
  });

  if (isLoading) return <LoadingState label="Loading system information…" />;
  if (error || !info) return <ErrorState error={error ?? new Error("System info unavailable")} onRetry={() => void refetch()} />;

  const backups = backupsData?.backups ?? [];

  return (
    <div className="space-y-5">
      <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
        <Card className="p-4">
          <div className="text-[12px] text-muted-foreground">Control plane version</div>
          <div className="mt-1 font-mono text-[18px] font-semibold">{info.version}</div>
          <div className="mt-0.5 text-[11.5px] text-muted-foreground">channel {info.channel} · {info.environment}</div>
        </Card>
        <Card className="p-4">
          <div className="text-[12px] text-muted-foreground">Uptime</div>
          <div className="mt-1 text-[18px] font-semibold">{formatDuration(info.uptime_seconds * 1000)}</div>
          <div className="mt-0.5 text-[11.5px] text-muted-foreground">since {formatDate(info.started_at)}</div>
        </Card>
        <Card className="p-4">
          <div className="text-[12px] text-muted-foreground">Core services</div>
          <div className="mt-2 flex flex-wrap gap-1.5">
            <Badge variant={info.database_ok ? "success" : "destructive"}>PostgreSQL {info.database_ok ? "ok" : "down"}</Badge>
            <Badge variant={info.redis_ok ? "success" : "destructive"}>Redis {info.redis_ok ? "ok" : "down"}</Badge>
          </div>
          <div className="mt-1.5 text-[11.5px] text-muted-foreground">{info.agent_gateway.connected_agents} agent{info.agent_gateway.connected_agents === 1 ? "" : "s"} connected</div>
        </Card>
        <Card className="p-4">
          <div className="text-[12px] text-muted-foreground">Transport security</div>
          <div className="mt-1.5">
            <Badge variant={info.secure_transport ? "success" : "warning"}>{info.secure_transport ? "HTTPS" : "HTTP (not secure)"}</Badge>
          </div>
          <div className="mt-1.5 truncate font-mono text-[11.5px] text-muted-foreground" title={info.public_url}>
            {info.public_url || "public URL not configured"}
          </div>
        </Card>
      </div>

      <div className="grid gap-5 lg:grid-cols-2">
        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2 text-[15px]">
              <Server className="size-4 text-primary" /> Control plane host
            </CardTitle>
            <CardDescription>Runtime details of the API process serving this dashboard</CardDescription>
          </CardHeader>
          <CardContent className="divide-y divide-border/60 pt-0">
            <InfoRow label="Hostname">
              <span className="font-mono text-[12px]">{info.host.hostname}</span>
            </InfoRow>
            <InfoRow label="Platform">
              <span className="font-mono text-[12px]">
                {info.host.os}/{info.host.arch}
              </span>
            </InfoRow>
            <InfoRow label="Commit">
              <span className="font-mono text-[12px]">{info.commit}</span>
            </InfoRow>
            <InfoRow label="Build date">{info.build_date || "—"}</InfoRow>
            <InfoRow label="Data directory">
              <span className="font-mono text-[11.5px]">{info.paths.data_dir}</span>
            </InfoRow>
            <InfoRow label="Config directory">
              <span className="font-mono text-[11.5px]">{info.paths.config_dir}</span>
            </InfoRow>
            <InfoRow label="Backup directory">
              <span className="font-mono text-[11.5px]">{info.paths.backup_dir}</span>
            </InfoRow>
            <InfoRow label="Agent gateway">
              <span className="font-mono text-[11.5px]">{info.agent_gateway.public_url}</span>
            </InfoRow>
            <div className="flex flex-wrap gap-1.5 pt-3">
              {Object.entries(info.node_status_counts).map(([st, n]) => (
                <Badge key={st} variant="outline">
                  {n} {st}
                </Badge>
              ))}
            </div>
          </CardContent>
        </Card>

        <div className="space-y-5">
          <Card>
            <CardHeader className="flex-row items-start justify-between gap-3">
              <div>
                <CardTitle className="flex items-center gap-2 text-[15px]">
                  <DownloadCloud className="size-4 text-primary" /> Updates
                </CardTitle>
                <CardDescription>Control plane, agent and CLI update together through the signed release manifests handled by the lowkey CLI.</CardDescription>
              </div>
              <Button variant="outline" size="sm" onClick={() => checkMut.mutate()} loading={checkMut.isPending}>
                Check for updates
              </Button>
            </CardHeader>
            <CardContent className="space-y-3">
              {updateResult ? (
                <Alert variant={updateResult.error ? "warning" : updateResult.update_available ? "info" : "success"}>
                  <div>
                    <AlertTitle>
                      {updateResult.error
                        ? "Update check failed"
                        : !updateResult.configured
                          ? "Update manifest not configured"
                          : updateResult.update_available
                            ? `Version ${updateResult.latest} is available`
                            : "You are running the latest version"}
                    </AlertTitle>
                    <AlertDescription>
                      {updateResult.error ?? updateResult.message ?? (updateResult.update_available ? `Current ${updateResult.current} → latest ${updateResult.latest}. Upgrade from the host with: sudo lowkey update` : `Current ${updateResult.current}.`)}
                      {updateResult.update_available && updateResult.released_at ? ` Released ${formatDate(updateResult.released_at)}.` : ""}
                    </AlertDescription>
                  </div>
                </Alert>
              ) : null}
              <CodeBlock code={`# on the control-plane host\nsudo lowkey update --check\nsudo lowkey update\nsudo lowkey rollback   # revert to the previous release`} wrap maxHeight={120} />
              <p className="text-[12px] leading-relaxed text-muted-foreground">
                {info.update_manifest_configured ? "A release manifest URL is configured on the server." : "LOWKEY_UPDATE_MANIFEST_URL is not configured on the server; the CLI can still update from a local release directory."} Updates verify checksums and signatures, take a pre-update backup and roll back automatically if the new API fails its health check.
              </p>
            </CardContent>
          </Card>

          <Card>
            <CardHeader>
              <CardTitle className="flex items-center gap-2 text-[15px]">
                <Globe className="size-4 text-primary" /> Host-level operations
              </CardTitle>
              <CardDescription>Maintenance commands run on the control-plane host via the lowkey CLI</CardDescription>
            </CardHeader>
            <CardContent className="space-y-3">
              {backups.filter((b) => b.type === "platform" && b.status === "completed").length === 0 ? (
                <Alert variant="warning">
                  <div>
                    <AlertTitle>No completed platform backup yet</AlertTitle>
                    <AlertDescription>Create one from the Backups page before upgrading. The CLI also takes a safety backup automatically during updates.</AlertDescription>
                  </div>
                </Alert>
              ) : null}
              <CodeBlock
                code={`sudo lowkey status            # services, versions, disk\nsudo lowkey backup            # platform backup now\nsudo lowkey restore <file>    # restore a platform backup\nsudo lowkey repair            # repair services, permissions, proxy\nsudo lowkey logs api          # service logs\nsudo lowkey rollback          # previous release`}
                wrap
                maxHeight={170}
              />
              <div className="flex flex-wrap gap-2">
                <Button variant="outline" size="sm" asChild>
                  <a href="/backups">Open backups</a>
                </Button>
                <Button variant="outline" size="sm" onClick={() => void refetch()} loading={isFetching}>
                  <RefreshCw /> Refresh info
                </Button>
              </div>
            </CardContent>
          </Card>
        </div>
      </div>
    </div>
  );
}

// ---------------------------------------------------------------------------
// Page
// ---------------------------------------------------------------------------

const TABS = [
  { value: "general", label: "General", icon: SettingsIcon },
  { value: "thresholds", label: "Alert thresholds", icon: SlidersHorizontal },
  { value: "profile", label: "Profile & security", icon: Shield },
  { value: "admins", label: "Administrators", icon: Users },
  { value: "system", label: "System", icon: Server },
];

function SettingsContent() {
  const params = useSearchParams();
  const router = useRouter();
  const initial = params.get("tab");
  const [tab, setTab] = React.useState(initial && TABS.some((t) => t.value === initial) ? initial : "general");

  React.useEffect(() => {
    const t = params.get("tab");
    if (t && TABS.some((x) => x.value === t)) setTab(t);
  }, [params]);

  const { data: me, isLoading: meLoading, error: meError, refetch: refetchMe } = useQuery({ queryKey: ["me"], queryFn: () => apiGet<MeResponse>("/auth/me"), staleTime: 30_000 });
  const { data: settingsData, isLoading: settingsLoading, error: settingsError, refetch: refetchSettings } = useQuery({ queryKey: ["settings"], queryFn: () => apiGet<{ settings: PlatformSettings }>("/settings") });

  const canAdmin = (me?.permissions ?? []).includes("admin");

  const changeTab = (v: string) => {
    setTab(v);
    const q = v === "general" ? "" : `?tab=${v}`;
    router.replace(`/settings${q}`, { scroll: false });
  };

  return (
    <div className="lk-enter">
      <PageHeader
        title="System Settings"
        description="Platform configuration, alert thresholds, your account security, administrators and control-plane diagnostics."
      />

      {meError ? (
        <ErrorState error={meError} onRetry={() => void refetchMe()} />
      ) : meLoading || !me ? (
        <LoadingState label="Loading settings…" />
      ) : (
        <Tabs value={tab} onValueChange={changeTab}>
          <div className="-mx-4 overflow-x-auto px-4 pb-1 sm:mx-0 sm:px-0">
            <TabsList className="w-max">
              {TABS.map((t) => (
                <TabsTrigger key={t.value} value={t.value}>
                  <t.icon className="hidden sm:block" /> {t.label}
                </TabsTrigger>
              ))}
            </TabsList>
          </div>

          <TabsContent value="general">
            {settingsError ? (
              <ErrorState error={settingsError} onRetry={() => void refetchSettings()} />
            ) : settingsLoading || !settingsData ? (
              <LoadingState label="Loading settings…" />
            ) : (
              <GeneralTab settings={settingsData.settings} canAdmin={canAdmin} />
            )}
          </TabsContent>
          <TabsContent value="thresholds">
            {settingsError ? (
              <ErrorState error={settingsError} onRetry={() => void refetchSettings()} />
            ) : settingsLoading || !settingsData ? (
              <LoadingState label="Loading thresholds…" />
            ) : (
              <ThresholdsTab settings={settingsData.settings} canAdmin={canAdmin} />
            )}
          </TabsContent>
          <TabsContent value="profile">
            <ProfileTab me={me} />
          </TabsContent>
          <TabsContent value="admins">
            <AdminsTab me={me} canAdmin={canAdmin} />
          </TabsContent>
          <TabsContent value="system">
            <SystemTab />
          </TabsContent>
        </Tabs>
      )}
    </div>
  );
}

export default function SettingsPage() {
  return (
    <React.Suspense fallback={null}>
      <SettingsContent />
    </React.Suspense>
  );
}

export { StatusBadge };

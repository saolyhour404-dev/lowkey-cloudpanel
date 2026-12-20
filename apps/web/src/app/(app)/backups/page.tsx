"use client";

import * as React from "react";
import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  Archive,
  CalendarClock,
  CheckCircle2,
  Clock,
  Cloud,
  Database,
  Download,
  HardDrive,
  History,
  Pencil,
  Play,
  Plus,
  RefreshCw,
  RotateCcw,
  ShieldCheck,
  Trash2,
  XCircle,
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
  cn,
  formatBytes,
  formatDate,
  timeAgo,
} from "@lowkey/ui";
import type { Backup, BackupSchedule, DatabaseInstance, StorageVolume } from "@lowkey/types";
import { CodeBlock } from "@/components/code-block";
import { ConfirmDialog, EmptyState, ErrorState, FormError, PageHeader, RelativeTime, StatusBadge, TableSkeleton } from "@/components/shared";
import { apiDelete, apiDownloadUrl, apiGet, apiPatch, apiPost, errorMessage } from "@/lib/api";

type BackupType = "platform" | "database" | "volume";
type StorageKind = "local" | "s3";

interface S3Form {
  endpoint: string;
  region: string;
  bucket: string;
  access_key: string;
  secret_key: string;
  use_ssl: boolean;
  prefix: string;
}

const EMPTY_S3: S3Form = { endpoint: "", region: "", bucket: "", access_key: "", secret_key: "", use_ssl: true, prefix: "" };

function S3Fields({ value, onChange, errors }: { value: S3Form; onChange: (v: S3Form) => void; errors: Record<string, string> }) {
  const set = <K extends keyof S3Form>(k: K, v: S3Form[K]) => onChange({ ...value, [k]: v });
  return (
    <div className="space-y-4 rounded-lg border border-border bg-background/40 p-4">
      <div className="flex items-center gap-2 text-[13px] font-medium">
        <Cloud className="size-4 text-primary" /> S3-compatible storage
      </div>
      <div className="grid gap-4 sm:grid-cols-2">
        <Field label="Endpoint" htmlFor="s3-endpoint" error={errors["s3.endpoint"] ?? errors.endpoint} required hint="e.g. s3.eu-central-1.amazonaws.com or minio.example.com:9000">
          <Input id="s3-endpoint" value={value.endpoint} onChange={(e) => set("endpoint", e.target.value)} placeholder="s3.amazonaws.com" className="font-mono text-[12.5px]" />
        </Field>
        <Field label="Region" htmlFor="s3-region" error={errors["s3.region"] ?? errors.region} hint="Defaults to us-east-1 if blank.">
          <Input id="s3-region" value={value.region} onChange={(e) => set("region", e.target.value)} placeholder="eu-central-1" className="font-mono text-[12.5px]" />
        </Field>
        <Field label="Bucket" htmlFor="s3-bucket" error={errors["s3.bucket"] ?? errors.bucket} required>
          <Input id="s3-bucket" value={value.bucket} onChange={(e) => set("bucket", e.target.value)} placeholder="lowkey-backups" className="font-mono text-[12.5px]" />
        </Field>
        <Field label="Key prefix" htmlFor="s3-prefix" error={errors["s3.prefix"] ?? errors.prefix} hint="Optional folder prefix inside the bucket.">
          <Input id="s3-prefix" value={value.prefix} onChange={(e) => set("prefix", e.target.value)} placeholder="prod/lowkey" className="font-mono text-[12.5px]" />
        </Field>
        <Field label="Access key" htmlFor="s3-access" error={errors["s3.access_key"] ?? errors.access_key} required>
          <Input id="s3-access" value={value.access_key} onChange={(e) => set("access_key", e.target.value)} autoComplete="off" className="font-mono text-[12.5px]" />
        </Field>
        <Field label="Secret key" htmlFor="s3-secret" error={errors["s3.secret_key"] ?? errors.secret_key} required hint="Encrypted at rest; sent only to the node performing the upload/download.">
          <Input id="s3-secret" type="password" value={value.secret_key} onChange={(e) => set("secret_key", e.target.value)} autoComplete="new-password" />
        </Field>
      </div>
      <label className="flex items-center justify-between rounded-lg border border-border/70 px-3 py-2 text-[13px]">
        <span>
          Use TLS (HTTPS)
          <span className="block text-[11.5px] text-muted-foreground">Disable only for a private MinIO instance without certificates.</span>
        </span>
        <Switch checked={value.use_ssl} onCheckedChange={(c) => set("use_ssl", c)} />
      </label>
    </div>
  );
}

function S3Payload(s3: S3Form) {
  return {
    endpoint: s3.endpoint.trim(),
    region: s3.region.trim(),
    bucket: s3.bucket.trim(),
    access_key: s3.access_key.trim(),
    secret_key: s3.secret_key,
    use_ssl: s3.use_ssl,
    prefix: s3.prefix.trim(),
  };
}

function CreateBackupDialog({
  open,
  onOpenChange,
  preset,
}: {
  open: boolean;
  onOpenChange: (o: boolean) => void;
  preset?: { type?: BackupType; targetId?: string };
}) {
  const qc = useQueryClient();
  const [type, setType] = React.useState<BackupType>("platform");
  const [targetId, setTargetId] = React.useState("");
  const [storage, setStorage] = React.useState<StorageKind>("local");
  const [s3, setS3] = React.useState<S3Form>(EMPTY_S3);
  const [error, setError] = React.useState<unknown>(null);

  const { data: dbsData } = useQuery({ queryKey: ["databases"], queryFn: () => apiGet<{ databases: DatabaseInstance[] }>("/databases"), enabled: open });
  const { data: volsData } = useQuery({ queryKey: ["files", "volumes"], queryFn: () => apiGet<{ volumes: StorageVolume[] }>("/files/volumes"), enabled: open });
  const dbs = dbsData?.databases ?? [];
  const vols = volsData?.volumes ?? [];

  React.useEffect(() => {
    if (open) {
      const t = preset?.type ?? "platform";
      setType(t);
      setTargetId(preset?.targetId ?? "");
      setStorage("local");
      setS3(EMPTY_S3);
      setError(null);
    }
  }, [open, preset?.type, preset?.targetId]);

  const mut = useMutation({
    mutationFn: () =>
      apiPost<{ backup: Backup }>("/backups", {
        type,
        target_id: type === "platform" ? "" : targetId,
        storage,
        s3: storage === "s3" ? S3Payload(s3) : undefined,
      }),
    onSuccess: () => {
      toast.success("Backup started", { description: "Progress is shown here; you will get a notification when it finishes." });
      void qc.invalidateQueries({ queryKey: ["backups"] });
      onOpenChange(false);
    },
    onError: (e) => setError(e),
  });

  const fields = error instanceof Error && "fields" in error ? ((error as { fields?: Record<string, string> }).fields ?? {}) : {};
  const dbTargets = dbs.filter((d) => d.status === "running");

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent size="lg" className="max-h-[92vh]">
        <DialogHeader>
          <DialogTitle>Create backup</DialogTitle>
          <DialogDescription>Platform backups capture the control-plane database and configuration. Database and volume backups run on the worker node and are checksum-verified.</DialogDescription>
        </DialogHeader>
        <form
          className="space-y-4"
          onSubmit={(e) => {
            e.preventDefault();
            setError(null);
            if (type !== "platform" && !targetId) {
              setError(new Error(type === "database" ? "Choose a running database to back up." : "Choose a volume to back up."));
              return;
            }
            mut.mutate();
          }}
        >
          {error ? <FormError error={error} /> : null}
          <div>
            <div className="mb-2 text-[12.5px] font-medium">What to back up</div>
            <div className="grid gap-2.5 sm:grid-cols-3">
              {[
                { value: "platform" as const, icon: ShieldCheck, title: "Platform", text: "Control-plane DB + config" },
                { value: "database" as const, icon: Database, title: "Database", text: "Managed DB dump" },
                { value: "volume" as const, icon: HardDrive, title: "Volume", text: "Application files tar.gz" },
              ].map((t) => (
                <button
                  key={t.value}
                  type="button"
                  onClick={() => {
                    setType(t.value);
                    setTargetId("");
                  }}
                  className={cn("rounded-lg border px-3 py-2.5 text-left transition-colors", type === t.value ? "border-primary/60 bg-primary/[0.07]" : "border-border hover:bg-accent/60")}
                >
                  <t.icon className={cn("size-4", type === t.value ? "text-primary" : "text-muted-foreground")} />
                  <div className="mt-1.5 text-[13px] font-semibold">{t.title}</div>
                  <div className="text-[11.5px] text-muted-foreground">{t.text}</div>
                </button>
              ))}
            </div>
          </div>

          {type === "database" ? (
            <Field label="Database" error={fields.target_id} required hint={dbs.filter((d) => d.status === "running").length === 0 ? "No running databases. Start a database first." : "Only running databases can be backed up."}>
              <Select value={targetId || undefined} onValueChange={setTargetId}>
                <SelectTrigger>
                  <SelectValue placeholder="Select a database" />
                </SelectTrigger>
                <SelectContent>
                  {dbTargets.map((d) => (
                    <SelectItem key={d.id} value={d.id}>
                      {d.name} · {d.type} {d.version}
                      {d.node_name ? ` · ${d.node_name}` : ""}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </Field>
          ) : null}

          {type === "volume" ? (
            <Field label="Volume" error={fields.target_id} required hint={vols.length === 0 ? "No volumes exist yet. Add a volume from an application's Storage tab." : "The archive contains everything inside the volume's host directory."}>
              <Select value={targetId || undefined} onValueChange={setTargetId}>
                <SelectTrigger>
                  <SelectValue placeholder="Select a volume" />
                </SelectTrigger>
                <SelectContent>
                  {vols.map((v) => (
                    <SelectItem key={v.id} value={v.id}>
                      {v.name}
                      {v.application_name ? ` · ${v.application_name}` : ""}
                      {v.node_name ? ` · ${v.node_name}` : ""}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </Field>
          ) : null}

          <div>
            <div className="mb-2 text-[12.5px] font-medium">Store backup in</div>
            <div className="grid gap-2.5 sm:grid-cols-2">
              <button
                type="button"
                onClick={() => setStorage("local")}
                className={cn("flex items-center gap-2.5 rounded-lg border px-3 py-2.5 text-left text-[13px] transition-colors", storage === "local" ? "border-primary/60 bg-primary/[0.07]" : "border-border hover:bg-accent/60")}
              >
                <HardDrive className="size-4 text-primary" />
                <span>
                  <span className="block font-medium">Local</span>
                  <span className="block text-[11.5px] text-muted-foreground">{type === "platform" ? "Control-plane host backup directory" : "Node disk (/opt/lowkey/data/backups)"}</span>
                </span>
              </button>
              <button
                type="button"
                onClick={() => setStorage("s3")}
                className={cn("flex items-center gap-2.5 rounded-lg border px-3 py-2.5 text-left text-[13px] transition-colors", storage === "s3" ? "border-primary/60 bg-primary/[0.07]" : "border-border hover:bg-accent/60")}
              >
                <Cloud className="size-4 text-primary" />
                <span>
                  <span className="block font-medium">S3-compatible bucket</span>
                  <span className="block text-[11.5px] text-muted-foreground">Amazon S3, MinIO, Wasabi, R2…</span>
                </span>
              </button>
            </div>
          </div>

          {storage === "s3" ? <S3Fields value={s3} onChange={setS3} errors={fields} /> : null}

          {type === "platform" ? (
            <Alert>
              <div>
                <AlertDescription>
                  Platform backups are restored offline with <code className="rounded bg-muted px-1 font-mono text-[11.5px]">sudo lowkey restore &lt;archive&gt;</code> on the control-plane host, or downloaded from this page. Keep them somewhere other than the panel server.
                </AlertDescription>
              </div>
            </Alert>
          ) : null}

          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
              Cancel
            </Button>
            <Button type="submit" loading={mut.isPending}>
              <Archive /> Start backup
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function RestoreDialog({ backup, can, onClose }: { backup: Backup | null; can: boolean; onClose: () => void }) {
  const qc = useQueryClient();
  const [confirm, setConfirm] = React.useState("");

  React.useEffect(() => {
    setConfirm("");
  }, [backup?.id]);

  const mut = useMutation({
    mutationFn: () => apiPost<{ message: string }>(`/backups/${backup!.id}/restore`, { confirm: confirm.trim() }),
    onSuccess: (res) => {
      toast.success("Restore queued", { description: res.message });
      void qc.invalidateQueries({ queryKey: ["backups"] });
      void qc.invalidateQueries({ queryKey: ["notifications"] });
      onClose();
    },
    onError: (e) => toast.error(errorMessage(e)),
  });

  if (!backup) return null;
  const isPlatform = backup.type === "platform";
  const ready = backup.status === "completed" && backup.verified && !isPlatform;
  const matches = confirm.trim() === backup.name;

  return (
    <Dialog open={!!backup} onOpenChange={(o) => !o && onClose()}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <RotateCcw className="size-4 text-primary" /> Restore backup
          </DialogTitle>
          <DialogDescription>
            {isPlatform
              ? "Platform backups cannot be restored from the dashboard because doing so replaces the control-plane database while the API is running."
              : backup.type === "database"
                ? `The dump is downloaded on the node and applied to the database ${backup.target_name ? `"${backup.target_name}"` : ""}, replacing its current contents.`
                : `The archive is extracted over the volume ${backup.target_name ? `"${backup.target_name}"` : ""} on its node. The agent snapshots the current contents first and rolls back if extraction fails.`}
          </DialogDescription>
        </DialogHeader>

        {isPlatform ? (
          <div className="space-y-3">
            <Alert>
              <div>
                <AlertTitle>Offline restore procedure</AlertTitle>
                <AlertDescription>On the control-plane host, stop the API service, then restore the downloaded archive and start the service again.</AlertDescription>
              </div>
            </Alert>
            <CodeBlock
              code={`sudo lowkey restore ${backup.file_name}\n# or manually:\n# sudo systemctl stop lowkey-api\n# sudo lowkey restore ${backup.file_name}\n# sudo systemctl start lowkey-api`}
              wrap
              maxHeight={150}
            />
            <DialogFooter>
              <Button variant="outline" onClick={onClose}>
                Close
              </Button>
            </DialogFooter>
          </div>
        ) : !ready ? (
          <div className="space-y-3">
            <Alert variant="warning">
              <div>
                <AlertTitle>This backup cannot be restored yet</AlertTitle>
                <AlertDescription>
                  {backup.status !== "completed"
                    ? `The backup status is "${backup.status}". Only completed backups can be restored.`
                    : "The backup has not been verified. Run Verify first so the checksum is confirmed before overwriting live data."}
                </AlertDescription>
              </div>
            </Alert>
            <DialogFooter>
              <Button variant="outline" onClick={onClose}>
                Close
              </Button>
            </DialogFooter>
          </div>
        ) : (
          <div className="space-y-4">
            <Alert variant="warning">
              <div>
                <AlertTitle>This overwrites current data</AlertTitle>
                <AlertDescription>
                  {backup.type === "database"
                    ? "Existing tables and rows are replaced by the dump contents. Active application connections may be interrupted briefly."
                    : "Files currently in the volume that are not in the archive are removed after the restore succeeds."}
                </AlertDescription>
              </div>
            </Alert>
            <div className="grid grid-cols-2 gap-3 text-[12.5px]">
              <div className="rounded-lg border border-border p-3">
                <div className="text-[11px] uppercase tracking-wider text-muted-foreground">Backup</div>
                <div className="mt-1 break-all font-medium">{backup.name}</div>
              </div>
              <div className="rounded-lg border border-border p-3">
                <div className="text-[11px] uppercase tracking-wider text-muted-foreground">Created</div>
                <div className="mt-1">{formatDate(backup.created_at)}</div>
              </div>
            </div>
            <Field label="Type the backup name to confirm" htmlFor="restore-confirm" required hint={<span>Expected: <span className="font-mono text-foreground">{backup.name}</span></span>}>
              <Input id="restore-confirm" value={confirm} onChange={(e) => setConfirm(e.target.value)} placeholder={backup.name} className="font-mono text-[12.5px]" autoComplete="off" />
            </Field>
            <DialogFooter>
              <Button variant="outline" onClick={onClose}>
                Cancel
              </Button>
              <Button variant="destructive" disabled={!matches || !can} loading={mut.isPending} onClick={() => mut.mutate()}>
                <RotateCcw /> Restore {backup.type}
              </Button>
            </DialogFooter>
          </div>
        )}
      </DialogContent>
    </Dialog>
  );
}

function ScheduleDialog({ open, onOpenChange, editing }: { open: boolean; onOpenChange: (o: boolean) => void; editing: BackupSchedule | null }) {
  const qc = useQueryClient();
  const [form, setForm] = React.useState({ name: "", type: "platform" as BackupType, target_id: "", cron: "0 3 * * *", timezone: "UTC", storage: "local" as StorageKind, retention_days: "14", enabled: true });
  const [s3, setS3] = React.useState<S3Form>(EMPTY_S3);
  const [error, setError] = React.useState<unknown>(null);

  const { data: dbsData } = useQuery({ queryKey: ["databases"], queryFn: () => apiGet<{ databases: DatabaseInstance[] }>("/databases"), enabled: open });
  const { data: volsData } = useQuery({ queryKey: ["files", "volumes"], queryFn: () => apiGet<{ volumes: StorageVolume[] }>("/files/volumes"), enabled: open });

  React.useEffect(() => {
    if (!open) return;
    setError(null);
    setS3(EMPTY_S3);
    if (editing) {
      setForm({
        name: editing.name,
        type: editing.type,
        target_id: editing.target_id ?? "",
        cron: editing.cron,
        timezone: editing.timezone || "UTC",
        storage: editing.storage === "s3" ? "s3" : "local",
        retention_days: String(editing.retention_days),
        enabled: editing.enabled,
      });
    } else {
      setForm({ name: "", type: "platform", target_id: "", cron: "0 3 * * *", timezone: "UTC", storage: "local", retention_days: "14", enabled: true });
    }
  }, [open, editing]);

  const mut = useMutation({
    mutationFn: () => {
      const body = {
        name: form.name.trim(),
        type: form.type,
        target_id: form.type === "platform" ? "" : form.target_id,
        cron: form.cron.trim(),
        timezone: form.timezone.trim() || "UTC",
        storage: form.storage,
        retention_days: Number(form.retention_days) || 14,
        enabled: form.enabled,
        s3: form.storage === "s3" && !(editing && editing.has_s3_config && !s3.endpoint.trim() && !s3.access_key.trim()) ? S3Payload(s3) : undefined,
      };
      if (!body.s3) delete (body as { s3?: unknown }).s3;
      return editing ? apiPatch(`/backup-schedules/${editing.id}`, body) : apiPost("/backup-schedules", body);
    },
    onSuccess: () => {
      toast.success(editing ? "Schedule updated" : "Backup schedule created");
      void qc.invalidateQueries({ queryKey: ["backup-schedules"] });
      void qc.invalidateQueries({ queryKey: ["backups"] });
      onOpenChange(false);
    },
    onError: (e) => setError(e),
  });

  const fields = error instanceof Error && "fields" in error ? ((error as { fields?: Record<string, string> }).fields ?? {}) : {};
  const targets = form.type === "database" ? (dbsData?.databases ?? []) : form.type === "volume" ? (volsData?.volumes ?? []) : [];
  const set = <K extends keyof typeof form>(k: K, v: (typeof form)[K]) => setForm((s) => ({ ...s, [k]: v }));
  const keepExistingS3 = !!editing && editing.storage === "s3" && editing.has_s3_config;

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent size="lg" className="max-h-[92vh]">
        <DialogHeader>
          <DialogTitle>{editing ? `Edit schedule ${editing.name}` : "New backup schedule"}</DialogTitle>
          <DialogDescription>Scheduled backups run in the worker queue using the cron expression and timezone below. Old backups beyond the retention window are pruned automatically.</DialogDescription>
        </DialogHeader>
        <form
          className="space-y-4"
          onSubmit={(e) => {
            e.preventDefault();
            setError(null);
            if (form.type !== "platform" && !form.target_id) {
              setError(new Error("Choose a target for this schedule."));
              return;
            }
            mut.mutate();
          }}
        >
          {error ? <FormError error={error} /> : null}
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label="Schedule name" htmlFor="bs-name" error={fields.name} required>
              <Input id="bs-name" value={form.name} onChange={(e) => set("name", e.target.value)} placeholder="e.g. Nightly databases" />
            </Field>
            <Field label="Backup type" error={fields.type} hint={editing ? "The backup type cannot be changed after creation." : undefined}>
              <Select
                value={form.type}
                onValueChange={(v) => {
                  set("type", v as BackupType);
                  set("target_id", "");
                }}
                disabled={!!editing}
              >
                <SelectTrigger>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="platform">Platform (control-plane DB + config)</SelectItem>
                  <SelectItem value="database">Database</SelectItem>
                  <SelectItem value="volume">Volume</SelectItem>
                </SelectContent>
              </Select>
            </Field>
          </div>

          {form.type !== "platform" ? (
            <Field label={form.type === "database" ? "Database" : "Volume"} error={fields.target_id} required>
              <Select value={form.target_id || undefined} onValueChange={(v) => set("target_id", v)} disabled={!!editing}>
                <SelectTrigger>
                  <SelectValue placeholder={form.type === "database" ? "Select a database" : "Select a volume"} />
                </SelectTrigger>
                <SelectContent>
                  {targets.map((t) => (
                    <SelectItem key={t.id} value={t.id}>
                      {t.name}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </Field>
          ) : null}

          <div className="grid gap-4 sm:grid-cols-3">
            <Field label="Cron expression" htmlFor="bs-cron" error={fields.cron} required hint="5 fields: minute hour day month weekday">
              <Input id="bs-cron" value={form.cron} onChange={(e) => set("cron", e.target.value)} placeholder="0 3 * * *" className="font-mono text-[12.5px]" />
            </Field>
            <Field label="Timezone" htmlFor="bs-tz" error={fields.timezone} hint="IANA name, e.g. Europe/Berlin">
              <Input id="bs-tz" value={form.timezone} onChange={(e) => set("timezone", e.target.value)} placeholder="UTC" className="font-mono text-[12.5px]" />
            </Field>
            <Field label="Retention (days)" htmlFor="bs-retention" error={fields.retention_days} hint="Backups older than this are deleted.">
              <Input id="bs-retention" type="number" min={1} max={3650} value={form.retention_days} onChange={(e) => set("retention_days", e.target.value)} />
            </Field>
          </div>
          <div className="flex flex-wrap gap-1.5">
            {[
              { label: "Daily 03:00", cron: "0 3 * * *" },
              { label: "Every 6 hours", cron: "0 */6 * * *" },
              { label: "Weekly Sun 04:00", cron: "0 4 * * 0" },
              { label: "Hourly", cron: "0 * * * *" },
            ].map((p) => (
              <button key={p.cron} type="button" onClick={() => set("cron", p.cron)} className={cn("rounded-md border px-2 py-0.5 font-mono text-[11px] transition-colors", form.cron === p.cron ? "border-primary/60 bg-primary/10 text-primary" : "border-border text-muted-foreground hover:bg-accent")}>
                {p.label}
              </button>
            ))}
          </div>

          <div className="grid gap-4 sm:grid-cols-2">
            <Field label="Storage" error={fields.storage}>
              <Select value={form.storage} onValueChange={(v) => set("storage", v as StorageKind)}>
                <SelectTrigger>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="local">Local disk</SelectItem>
                  <SelectItem value="s3">S3-compatible bucket</SelectItem>
                </SelectContent>
              </Select>
            </Field>
            <div className="flex items-end">
              <label className="flex h-9 w-full items-center justify-between gap-2 rounded-lg border border-input bg-background/60 px-3 text-[13px]">
                <span>Schedule enabled</span>
                <Switch checked={form.enabled} onCheckedChange={(c) => set("enabled", c)} />
              </label>
            </div>
          </div>

          {form.storage === "s3" ? (
            <>
              {keepExistingS3 ? (
                <Alert>
                  <div>
                    <AlertDescription>An S3 configuration is already stored for this schedule. Leave the fields below empty to keep it, or fill all fields to replace it.</AlertDescription>
                  </div>
                </Alert>
              ) : null}
              <S3Fields value={s3} onChange={setS3} errors={fields} />
            </>
          ) : null}

          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
              Cancel
            </Button>
            <Button type="submit" loading={mut.isPending}>
              {editing ? "Save schedule" : "Create schedule"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function BackupsContent() {
  const router = useRouter();
  const params = useSearchParams();
  const qc = useQueryClient();
  const qType = params.get("type");
  const qTarget = params.get("target") ?? "";
  const preset = params.get("new") === "1" ? { type: qType === "database" || qType === "volume" || qType === "platform" ? (qType as BackupType) : "platform", targetId: qTarget } : undefined;

  const [tab, setTab] = React.useState("backups");
  const [createOpen, setCreateOpen] = React.useState(!!preset);
  const [createPreset, setCreatePreset] = React.useState(preset);
  const [typeFilter, setTypeFilter] = React.useState("all");
  const [restoring, setRestoring] = React.useState<Backup | null>(null);
  const [deleting, setDeleting] = React.useState<Backup | null>(null);
  const [verifyResult, setVerifyResult] = React.useState<{ name: string; ok: boolean; message: string; sha256?: string } | null>(null);
  const [busyId, setBusyId] = React.useState<string | null>(null);
  const [scheduleDialog, setScheduleDialog] = React.useState<{ open: boolean; editing: BackupSchedule | null }>({ open: false, editing: null });
  const [deletingSchedule, setDeletingSchedule] = React.useState<BackupSchedule | null>(null);

  React.useEffect(() => {
    if (preset) {
      setCreatePreset(preset);
      setCreateOpen(true);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [params]);

  const closeCreate = (o: boolean) => {
    setCreateOpen(o);
    if (!o && params.get("new")) router.replace("/backups");
  };

  const { data: me } = useQuery({ queryKey: ["me"], queryFn: () => apiGet<{ permissions: string[] }>("/auth/me"), staleTime: 30_000 });
  const can = (p: string) => (me?.permissions ?? []).includes(p);

  const { data, isLoading, error, refetch, isFetching } = useQuery({
    queryKey: ["backups"],
    queryFn: () => apiGet<{ backups: Backup[] }>("/backups?limit=100"),
    refetchInterval: (query) => {
      const list = (query.state.data as { backups?: Backup[] } | undefined)?.backups ?? [];
      return list.some((b) => b.status === "running" || b.status === "pending" || b.status === "queued") ? 4000 : 20_000;
    },
  });
  const { data: schedulesData, isLoading: schedulesLoading, refetch: refetchSchedules } = useQuery({
    queryKey: ["backup-schedules"],
    queryFn: () => apiGet<{ schedules: BackupSchedule[] }>("/backup-schedules"),
  });

  const backups = data?.backups ?? [];
  const schedules = schedulesData?.schedules ?? [];
  const filtered = backups.filter((b) => typeFilter === "all" || b.type === typeFilter);
  const running = backups.filter((b) => ["running", "pending", "queued"].includes(b.status)).length;
  const lastCompleted = backups.filter((b) => b.status === "completed").sort((a, b) => b.created_at.localeCompare(a.created_at))[0];

  const deleteMut = useMutation({
    mutationFn: (b: Backup) => apiDelete(`/backups/${b.id}`),
    onSuccess: () => {
      toast.success("Backup deleted");
      setDeleting(null);
      void qc.invalidateQueries({ queryKey: ["backups"] });
    },
    onError: (e) => {
      toast.error(errorMessage(e));
      setDeleting(null);
    },
  });

  const toggleScheduleMut = useMutation({
    mutationFn: (s: BackupSchedule) =>
      apiPatch(`/backup-schedules/${s.id}`, {
        name: s.name,
        type: s.type,
        target_id: s.target_id ?? "",
        cron: s.cron,
        timezone: s.timezone,
        storage: s.storage,
        retention_days: s.retention_days,
        enabled: !s.enabled,
      }),
    onSuccess: () => {
      toast.success("Schedule updated");
      void qc.invalidateQueries({ queryKey: ["backup-schedules"] });
    },
    onError: (e) => toast.error(errorMessage(e)),
  });

  const deleteScheduleMut = useMutation({
    mutationFn: (s: BackupSchedule) => apiDelete(`/backup-schedules/${s.id}`),
    onSuccess: () => {
      toast.success("Schedule deleted");
      setDeletingSchedule(null);
      void qc.invalidateQueries({ queryKey: ["backup-schedules"] });
    },
    onError: (e) => {
      toast.error(errorMessage(e));
      setDeletingSchedule(null);
    },
  });

  const verify = async (b: Backup) => {
    setBusyId(b.id);
    try {
      const res = await apiPost<{ verified: boolean; sha256: string }>(`/backups/${b.id}/verify`);
      setVerifyResult({ name: b.name, ok: true, message: "Checksum matches the recorded SHA-256.", sha256: res.sha256 });
      toast.success("Backup verified", { description: `SHA-256 ${res.sha256.slice(0, 16)}…` });
      void qc.invalidateQueries({ queryKey: ["backups"] });
    } catch (e) {
      setVerifyResult({ name: b.name, ok: false, message: errorMessage(e) });
      toast.error("Verification failed", { description: errorMessage(e) });
      void qc.invalidateQueries({ queryKey: ["backups"] });
    } finally {
      setBusyId(null);
    }
  };

  const typeLabel: Record<string, string> = { platform: "Platform", database: "Database", volume: "Volume" };
  const typeIcon = (t: string) => (t === "platform" ? ShieldCheck : t === "database" ? Database : HardDrive);

  return (
    <div className="lk-enter">
      <PageHeader
        title="Backups"
        description="Platform, database and volume backups with checksum verification, S3-compatible offsite storage, restore workflows and cron schedules with retention policies."
        actions={
          <>
            <Button variant="outline" size="sm" onClick={() => { void refetch(); void refetchSchedules(); }} loading={isFetching}>
              <RefreshCw /> Refresh
            </Button>
            <Button size="sm" onClick={() => { setCreatePreset(undefined); setCreateOpen(true); }} disabled={!can("operate")}>
              <Plus /> Create backup
            </Button>
          </>
        }
      />

      <div className="mb-5 grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
        <Card className="p-4">
          <div className="flex items-center gap-2 text-[12px] text-muted-foreground">
            <Archive className="size-3.5 text-primary" /> Total backups
          </div>
          <div className="mt-1.5 text-[22px] font-semibold tabular-nums">{backups.length}</div>
          <div className="text-[11.5px] text-muted-foreground">{backups.filter((b) => b.verified).length} verified</div>
        </Card>
        <Card className="p-4">
          <div className="flex items-center gap-2 text-[12px] text-muted-foreground">
            <Clock className={cn("size-3.5", running > 0 ? "text-info" : "text-muted-foreground")} /> In progress
          </div>
          <div className="mt-1.5 text-[22px] font-semibold tabular-nums">{running}</div>
          <div className="text-[11.5px] text-muted-foreground">refreshes automatically</div>
        </Card>
        <Card className="p-4">
          <div className="flex items-center gap-2 text-[12px] text-muted-foreground">
            <CalendarClock className="size-3.5 text-primary" /> Schedules
          </div>
          <div className="mt-1.5 text-[22px] font-semibold tabular-nums">{schedules.length}</div>
          <div className="text-[11.5px] text-muted-foreground">{schedules.filter((s) => s.enabled).length} enabled</div>
        </Card>
        <Card className="p-4">
          <div className="flex items-center gap-2 text-[12px] text-muted-foreground">
            <History className="size-3.5 text-primary" /> Latest successful
          </div>
          <div className="mt-1.5 text-[15px] font-semibold">{lastCompleted ? timeAgo(lastCompleted.created_at) : "never"}</div>
          <div className="mt-0.5 truncate text-[11.5px] text-muted-foreground">{lastCompleted ? lastCompleted.name : "No completed backup yet"}</div>
        </Card>
      </div>

      <Tabs value={tab} onValueChange={setTab}>
        <div className="-mx-4 overflow-x-auto px-4 pb-1 sm:mx-0 sm:px-0">
          <TabsList>
            <TabsTrigger value="backups">
              <Archive className="hidden sm:block" /> Backups
            </TabsTrigger>
            <TabsTrigger value="schedules">
              <CalendarClock className="hidden sm:block" /> Schedules
            </TabsTrigger>
          </TabsList>
        </div>

        <TabsContent value="backups" className="space-y-4">
          <div className="flex flex-wrap items-center gap-1.5">
            {["all", "platform", "database", "volume"].map((f) => (
              <button
                key={f}
                type="button"
                onClick={() => setTypeFilter(f)}
                className={cn(
                  "rounded-md border px-2.5 py-1 text-[12px] font-medium capitalize transition-colors",
                  typeFilter === f ? "border-primary/50 bg-primary/10 text-primary" : "border-border text-muted-foreground hover:bg-accent hover:text-foreground",
                )}
              >
                {f === "all" ? "All types" : typeLabel[f]}
              </button>
            ))}
          </div>

          {error ? (
            <ErrorState error={error} onRetry={() => void refetch()} />
          ) : isLoading ? (
            <TableSkeleton rows={5} cols={6} />
          ) : filtered.length === 0 ? (
            <EmptyState
              icon={Archive}
              title={typeFilter === "all" ? "No backups yet" : `No ${typeFilter} backups yet`}
              description="Create a backup of the platform, a managed database or an application volume. Verify it, download platform backups, or restore database and volume backups in place."
              action={
                <Button onClick={() => { setCreatePreset(undefined); setCreateOpen(true); }} disabled={!can("operate")}>
                  <Plus /> Create backup
                </Button>
              }
            />
          ) : (
            <Card>
              <div className="overflow-x-auto">
                <table className="w-full text-left text-[13px]">
                  <thead>
                    <tr className="border-b border-border/70 text-[11px] uppercase tracking-wider text-muted-foreground">
                      <th className="px-4 py-2.5 font-medium">Backup</th>
                      <th className="px-3 py-2.5 font-medium">Target</th>
                      <th className="px-3 py-2.5 font-medium">Storage</th>
                      <th className="px-3 py-2.5 font-medium">Status</th>
                      <th className="hidden px-3 py-2.5 font-medium md:table-cell">Integrity</th>
                      <th className="hidden px-3 py-2.5 text-right font-medium lg:table-cell">Size</th>
                      <th className="hidden px-3 py-2.5 text-right font-medium xl:table-cell">Created</th>
                      <th className="px-4 py-2.5 text-right font-medium">Actions</th>
                    </tr>
                  </thead>
                  <tbody>
                    {filtered.map((b) => {
                      const Icon = typeIcon(b.type);
                      const complete = b.status === "completed";
                      return (
                        <tr key={b.id} className="border-b border-border/50 align-top last:border-0 hover:bg-muted/30">
                          <td className="px-4 py-3">
                            <div className="flex items-start gap-2.5">
                              <span className="mt-0.5 flex size-7 shrink-0 items-center justify-center rounded-lg bg-primary/10 text-primary">
                                <Icon className="size-3.5" />
                              </span>
                              <div className="min-w-0">
                                <div className="font-medium">{b.name}</div>
                                <div className="mt-0.5 max-w-[260px] truncate font-mono text-[11px] text-muted-foreground" title={b.file_name}>
                                  {b.file_name || "—"}
                                </div>
                                {b.schedule_id ? <Badge variant="outline" className="mt-1 text-[10.5px]">scheduled</Badge> : null}
                              </div>
                            </div>
                          </td>
                          <td className="px-3 py-3">
                            <Badge variant={b.type === "platform" ? "secondary" : b.type === "database" ? "info" : "outline"}>{typeLabel[b.type]}</Badge>
                            {b.target_name ? (
                              <div className="mt-1 max-w-[160px] truncate text-[12px]">
                                {b.type === "database" && b.target_id ? (
                                  <Link href={`/databases/${b.target_id}`} className="hover:text-primary hover:underline">
                                    {b.target_name}
                                  </Link>
                                ) : b.type === "volume" && b.target_id ? (
                                  <Link href={`/files?volume=${b.target_id}`} className="hover:text-primary hover:underline">
                                    {b.target_name}
                                  </Link>
                                ) : (
                                  b.target_name
                                )}
                              </div>
                            ) : null}
                            {b.node_name ? <div className="mt-0.5 text-[11px] text-muted-foreground">{b.node_name}</div> : null}
                          </td>
                          <td className="px-3 py-3">
                            <span className="inline-flex items-center gap-1.5 text-[12px]">
                              {b.storage === "s3" ? <Cloud className="size-3.5 text-info" /> : <HardDrive className="size-3.5 text-muted-foreground" />}
                              {b.storage === "s3" ? "S3 bucket" : b.type === "platform" ? "Control plane" : "Node disk"}
                            </span>
                          </td>
                          <td className="px-3 py-3">
                            <StatusBadge status={b.status} pulse={["running", "pending", "queued"].includes(b.status)} />
                            {b.error ? <div className="mt-1 max-w-[200px] break-words text-[11px] text-destructive">{b.error}</div> : null}
                          </td>
                          <td className="hidden px-3 py-3 md:table-cell">
                            {b.verified ? (
                              <div>
                                <span className="inline-flex items-center gap-1 text-[12px] font-medium text-success">
                                  <CheckCircle2 className="size-3.5" /> verified
                                </span>
                                <div className="mt-0.5 font-mono text-[10.5px] text-muted-foreground" title={b.checksum_sha256 ?? ""}>
                                  {b.checksum_sha256 ? `${b.checksum_sha256.slice(0, 10)}…` : ""}
                                </div>
                              </div>
                            ) : complete ? (
                              <Badge variant="outline">not verified</Badge>
                            ) : (
                              <span className="text-[12px] text-muted-foreground">—</span>
                            )}
                          </td>
                          <td className="hidden px-3 py-3 text-right font-mono text-[11.5px] text-muted-foreground lg:table-cell">{b.size_bytes ? formatBytes(b.size_bytes) : "—"}</td>
                          <td className="hidden px-3 py-3 text-right text-[12px] text-muted-foreground xl:table-cell">
                            <RelativeTime value={b.created_at} />
                          </td>
                          <td className="px-4 py-3">
                            <div className="flex flex-wrap justify-end gap-1">
                              {complete ? (
                                <Button variant="outline" size="sm" className="h-7 px-2 text-[11.5px]" onClick={() => void verify(b)} loading={busyId === b.id} disabled={!can("operate")}>
                                  <ShieldCheck /> Verify
                                </Button>
                              ) : null}
                              {b.type === "platform" && b.storage === "local" && complete ? (
                                <Button variant="outline" size="sm" className="h-7 px-2 text-[11.5px]" asChild>
                                  <a href={apiDownloadUrl(`/backups/${b.id}/download`)} download>
                                    <Download /> Download
                                  </a>
                                </Button>
                              ) : null}
                              <Button
                                variant="outline"
                                size="sm"
                                className="h-7 px-2 text-[11.5px]"
                                onClick={() => setRestoring(b)}
                                disabled={!can("operate") || b.type === "platform" || b.status !== "completed" || !b.verified}
                                title={b.type === "platform" ? "Restore platform backups offline with the CLI" : b.status !== "completed" ? "Backup is not completed" : !b.verified ? "Verify the backup before restoring" : "Restore this backup"}
                              >
                                <RotateCcw /> Restore
                              </Button>
                              <Button
                                variant="ghost"
                                size="icon-sm"
                                className="hover:text-destructive"
                                aria-label="Delete backup"
                                disabled={!can("operate") || b.status === "running" || b.status === "pending"}
                                onClick={() => setDeleting(b)}
                              >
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
            </Card>
          )}

          {verifyResult ? (
            <Alert variant={verifyResult.ok ? "success" : "destructive"}>
              <div className="flex items-start justify-between gap-3">
                <div>
                  <AlertTitle className="flex items-center gap-1.5">
                    {verifyResult.ok ? <CheckCircle2 className="size-4" /> : <XCircle className="size-4" />}
                    {verifyResult.ok ? "Integrity verified" : "Verification failed"} · {verifyResult.name}
                  </AlertTitle>
                  <AlertDescription>
                    {verifyResult.message}
                    {verifyResult.sha256 ? (
                      <>
                        {" "}
                        Computed SHA-256: <span className="font-mono text-[11.5px]">{verifyResult.sha256}</span>
                      </>
                    ) : null}
                  </AlertDescription>
                </div>
                <Button variant="ghost" size="sm" onClick={() => setVerifyResult(null)}>
                  Dismiss
                </Button>
              </div>
            </Alert>
          ) : null}

          <Alert>
            <div>
              <AlertTitle>Restore requirements</AlertTitle>
              <AlertDescription>
                Only <span className="font-medium text-foreground">completed and verified</span> database or volume backups can be restored from the panel. Platform backups are retained locally on the control-plane host and on the configured S3 bucket, and are restored offline with the CLI. Scheduled backups automatically prune copies older than their retention window.
              </AlertDescription>
            </div>
          </Alert>
        </TabsContent>

        <TabsContent value="schedules" className="space-y-4">
          <Card>
            <CardHeader className="flex-row items-center justify-between gap-3">
              <div>
                <CardTitle className="text-[15px]">Backup schedules</CardTitle>
                <CardDescription>Recurring backups evaluated by the scheduler in each schedule&apos;s timezone.</CardDescription>
              </div>
              <Button size="sm" onClick={() => setScheduleDialog({ open: true, editing: null })} disabled={!can("operate")}>
                <Plus /> New schedule
              </Button>
            </CardHeader>
            <CardContent className="px-0 pb-0">
              {schedulesLoading ? (
                <div className="px-5 pb-5">
                  <TableSkeleton rows={3} cols={5} />
                </div>
              ) : schedules.length === 0 ? (
                <EmptyState
                  icon={CalendarClock}
                  title="No backup schedules"
                  description="Create a schedule to automatically back up databases, volumes or the whole platform on a cron cadence with automatic retention pruning."
                  action={
                    <Button onClick={() => setScheduleDialog({ open: true, editing: null })} disabled={!can("operate")}>
                      <Plus /> New schedule
                    </Button>
                  }
                  className="m-4 mt-0 border-0"
                />
              ) : (
                <div className="overflow-x-auto">
                  <table className="w-full text-left text-[13px]">
                    <thead>
                      <tr className="border-y border-border/70 text-[11px] uppercase tracking-wider text-muted-foreground">
                        <th className="px-5 py-2.5 font-medium">Schedule</th>
                        <th className="px-3 py-2.5 font-medium">Target</th>
                        <th className="px-3 py-2.5 font-medium">When</th>
                        <th className="px-3 py-2.5 font-medium">Storage</th>
                        <th className="hidden px-3 py-2.5 font-medium lg:table-cell">Retention</th>
                        <th className="hidden px-3 py-2.5 font-medium xl:table-cell">Last run</th>
                        <th className="px-3 py-2.5 font-medium">Enabled</th>
                        <th className="px-5 py-2.5 text-right font-medium">Actions</th>
                      </tr>
                    </thead>
                    <tbody>
                      {schedules.map((s) => (
                        <tr key={s.id} className="border-b border-border/50 last:border-0 hover:bg-muted/30">
                          <td className="px-5 py-3">
                            <div className="font-medium">{s.name}</div>
                            <div className="mt-0.5 text-[11.5px] text-muted-foreground">{typeLabel[s.type]} backup</div>
                          </td>
                          <td className="px-3 py-3">
                            {s.type === "platform" ? (
                              <span className="text-[12.5px] text-muted-foreground">Control plane</span>
                            ) : (
                              <span className="text-[12.5px]">{s.target_name ?? "—"}</span>
                            )}
                            {s.node_name ? <div className="mt-0.5 text-[11px] text-muted-foreground">{s.node_name}</div> : null}
                          </td>
                          <td className="px-3 py-3">
                            <code className="rounded bg-muted px-1.5 py-0.5 font-mono text-[11.5px]">{s.cron}</code>
                            <div className="mt-1 text-[11px] text-muted-foreground">{s.timezone}</div>
                          </td>
                          <td className="px-3 py-3">
                            <span className="inline-flex items-center gap-1.5 text-[12px]">
                              {s.storage === "s3" ? <Cloud className="size-3.5 text-info" /> : <HardDrive className="size-3.5 text-muted-foreground" />}
                              {s.storage === "s3" ? "S3 bucket" : s.type === "platform" ? "Control plane" : "Node disk"}
                            </span>
                          </td>
                          <td className="hidden px-3 py-3 text-[12px] text-muted-foreground lg:table-cell">{s.retention_days} day{s.retention_days === 1 ? "" : "s"}</td>
                          <td className="hidden px-3 py-3 text-[12px] text-muted-foreground xl:table-cell">{s.last_run_at ? timeAgo(s.last_run_at) : "never"}</td>
                          <td className="px-3 py-3">
                            <Switch checked={s.enabled} onCheckedChange={() => toggleScheduleMut.mutate(s)} disabled={!can("operate") || toggleScheduleMut.isPending} aria-label={`Toggle schedule ${s.name}`} />
                          </td>
                          <td className="px-5 py-3">
                            <div className="flex justify-end gap-1">
                              <Button variant="ghost" size="icon-sm" title="Edit schedule" disabled={!can("operate")} onClick={() => setScheduleDialog({ open: true, editing: s })} aria-label="Edit schedule">
                                <Pencil />
                              </Button>
                              <Button variant="ghost" size="icon-sm" className="hover:text-destructive" title="Delete schedule" disabled={!can("operate")} onClick={() => setDeletingSchedule(s)} aria-label="Delete schedule">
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
          <Alert>
            <div>
              <AlertTitle>About schedule runs</AlertTitle>
              <AlertDescription>
                Each run creates a regular backup entry above with <span className="font-medium text-foreground">scheduled</span> marked. Failed runs raise an alert, send a notification, fire the <code className="rounded bg-muted px-1 font-mono text-[11.5px]">backup.failed</code> webhook event and keep their error message on the backup entry.
              </AlertDescription>
            </div>
          </Alert>
        </TabsContent>
      </Tabs>

      <CreateBackupDialog open={createOpen} onOpenChange={closeCreate} preset={createPreset} />
      <RestoreDialog backup={restoring} can={can("operate")} onClose={() => setRestoring(null)} />
      <ScheduleDialog open={scheduleDialog.open} editing={scheduleDialog.editing} onOpenChange={(o) => setScheduleDialog((s) => ({ ...s, open: o }))} />

      <ConfirmDialog
        open={!!deleting}
        onOpenChange={(o) => !o && setDeleting(null)}
        title={`Delete backup ${deleting?.name ?? ""}?`}
        description={
          deleting?.storage === "s3"
            ? "The object is deleted from the S3 bucket using the stored configuration. This cannot be undone."
            : deleting?.type === "platform"
              ? "The archive is removed from the control-plane backup directory. This cannot be undone."
              : "The archive is deleted from the node where it is stored. This cannot be undone."
        }
        confirmLabel="Delete backup"
        destructive
        loading={deleteMut.isPending}
        onConfirm={() => deleting && deleteMut.mutate(deleting)}
      />

      <ConfirmDialog
        open={!!deletingSchedule}
        onOpenChange={(o) => !o && setDeletingSchedule(null)}
        title={`Delete schedule ${deletingSchedule?.name ?? ""}?`}
        description="Future runs stop immediately. Backups that were already created are kept until you delete them or their retention window passes."
        confirmLabel="Delete schedule"
        destructive
        loading={deleteScheduleMut.isPending}
        onConfirm={() => deletingSchedule && deleteScheduleMut.mutate(deletingSchedule)}
      />
    </div>
  );
}

export default function BackupsPage() {
  return (
    <React.Suspense fallback={null}>
      <BackupsContent />
    </React.Suspense>
  );
}

export { Play, formatDate };

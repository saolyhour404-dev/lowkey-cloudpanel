"use client";

import * as React from "react";
import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Clock, History, Pencil, Play, Plus, SquareTerminal, Trash2 } from "lucide-react";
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
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  Sheet,
  SheetContent,
  SheetDescription,
  SheetTitle,
  Switch,
  Textarea,
  cn,
  formatDuration,
  timeAgo,
} from "@lowkey/ui";
import type { ApplicationListItem, CronJob, CronJobRun } from "@lowkey/types";
import { ConfirmDialog, EmptyState, ErrorState, FormError, LoadingState, PageHeader, RelativeTime, StatusBadge, TableSkeleton } from "@/components/shared";
import { apiDelete, apiGet, apiPatch, apiPost, errorMessage, qs } from "@/lib/api";
import { cronToHuman } from "@/lib/format";

const TIMEZONES: string[] = (() => {
  try {
    const intl = Intl as unknown as { supportedValuesOf?: (k: string) => string[] };
    const zones = intl.supportedValuesOf?.("timeZone") ?? [];
    return zones.includes("UTC") ? zones : ["UTC", ...zones];
  } catch {
    return ["UTC", "Europe/Berlin", "Europe/London", "America/New_York", "America/Los_Angeles", "Asia/Singapore", "Asia/Tokyo", "Australia/Sydney"];
  }
})();

const PRESETS = [
  { expr: "*/5 * * * *", label: "Every 5 minutes" },
  { expr: "*/15 * * * *", label: "Every 15 minutes" },
  { expr: "0 * * * *", label: "Every hour" },
  { expr: "0 */6 * * *", label: "Every 6 hours" },
  { expr: "0 3 * * *", label: "Daily at 03:00" },
  { expr: "0 0 * * 0", label: "Weekly (Sunday 00:00)" },
  { expr: "0 0 1 * *", label: "Monthly (1st, 00:00)" },
];

interface CronFormValues {
  application_id: string;
  name: string;
  schedule: string;
  timezone: string;
  command: string;
  enabled: boolean;
}

function CronDialog({ open, onOpenChange, job, defaultAppId, apps }: { open: boolean; onOpenChange: (o: boolean) => void; job: CronJob | null; defaultAppId?: string; apps: ApplicationListItem[] }) {
  const qc = useQueryClient();
  const [values, setValues] = React.useState<CronFormValues>({ application_id: "", name: "", schedule: "0 3 * * *", timezone: "UTC", command: "", enabled: true });
  const [formError, setFormError] = React.useState<unknown>(null);

  React.useEffect(() => {
    if (open) {
      setFormError(null);
      setValues(job ? { application_id: job.application_id, name: job.name, schedule: job.schedule, timezone: job.timezone, command: job.command, enabled: job.enabled } : { application_id: defaultAppId ?? "", name: "", schedule: "0 3 * * *", timezone: "UTC", command: "", enabled: true });
    }
  }, [open, job, defaultAppId]);

  const mut = useMutation({
    mutationFn: () => {
      const body = { ...values, name: values.name.trim(), schedule: values.schedule.trim(), command: values.command.trim() };
      return job ? apiPatch(`/cron-jobs/${job.id}`, body) : apiPost("/cron-jobs", body);
    },
    onSuccess: () => {
      toast.success(job ? "Cron job updated" : "Cron job created", { description: job ? undefined : "Enable it or trigger a manual run from the list." });
      void qc.invalidateQueries({ queryKey: ["cron-jobs"] });
      onOpenChange(false);
    },
    onError: (e) => setFormError(e),
  });
  const set = <K extends keyof CronFormValues>(k: K, v: CronFormValues[K]) => setValues((s) => ({ ...s, [k]: v }));
  const fields = formError instanceof Error && "fields" in formError ? ((formError as { fields?: Record<string, string> }).fields ?? {}) : {};

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent size="lg" className="max-h-[92vh]">
        <DialogHeader>
          <DialogTitle>{job ? `Edit ${job.name}` : "New cron job"}</DialogTitle>
          <DialogDescription>Cron jobs run a one-off command in a fresh container created from the application&apos;s current image. Use standard 5-field cron expressions.</DialogDescription>
        </DialogHeader>
        <form
          className="space-y-4"
          onSubmit={(e) => {
            e.preventDefault();
            setFormError(null);
            if (!job && !values.application_id) return setFormError(new Error("Choose an application."));
            mut.mutate();
          }}
        >
          {formError ? <FormError error={formError} /> : null}
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label="Application" required={!job}>
              <Select value={values.application_id || undefined} onValueChange={(v) => set("application_id", v)} disabled={!!job}>
                <SelectTrigger>
                  <SelectValue placeholder="Select application" />
                </SelectTrigger>
                <SelectContent>
                  {apps.map((a) => (
                    <SelectItem key={a.id} value={a.id}>
                      {a.name} · {a.project_name}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </Field>
            <Field label="Name" htmlFor="cron-name" error={fields.name} required>
              <Input id="cron-name" value={values.name} onChange={(e) => set("name", e.target.value)} placeholder="e.g. Nightly cleanup" />
            </Field>
          </div>
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label="Schedule" htmlFor="cron-schedule" error={fields.schedule} required hint={`${cronToHuman(values.schedule)} · minute hour day-of-month month day-of-week`}>
              <Input id="cron-schedule" value={values.schedule} onChange={(e) => set("schedule", e.target.value)} placeholder="0 3 * * *" className="font-mono text-[12.5px]" />
            </Field>
            <Field label="Timezone" error={fields.timezone}>
              <Select value={values.timezone} onValueChange={(v) => set("timezone", v)}>
                <SelectTrigger>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent className="max-h-72">
                  {TIMEZONES.map((tz) => (
                    <SelectItem key={tz} value={tz}>
                      {tz}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </Field>
          </div>
          <div className="flex flex-wrap gap-1.5">
            {PRESETS.map((p) => (
              <button key={p.expr} type="button" onClick={() => set("schedule", p.expr)} className={cn("rounded-md border px-2 py-1 text-[11.5px] transition-colors", values.schedule === p.expr ? "border-primary/50 bg-primary/10 text-primary" : "border-border text-muted-foreground hover:bg-accent")}>
                {p.label}
              </button>
            ))}
          </div>
          <Field label="Command" htmlFor="cron-command" error={fields.command} required hint="Executed with sh -c inside the container. Output and exit code are recorded for every run.">
            <Textarea id="cron-command" rows={3} value={values.command} onChange={(e) => set("command", e.target.value)} placeholder="php artisan schedule:run" className="font-mono text-[12.5px]" />
          </Field>
          <label className="flex items-center justify-between rounded-lg border border-border bg-background/40 px-3 py-2.5 text-[13px]">
            <span>
              <span className="font-medium">Enabled</span>
              <span className="ml-2 text-[12px] text-muted-foreground">Disabled jobs keep their history but are not scheduled.</span>
            </span>
            <Switch checked={values.enabled} onCheckedChange={(c) => set("enabled", c)} />
          </label>
          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
              Cancel
            </Button>
            <Button type="submit" loading={mut.isPending}>
              {job ? "Save cron job" : "Create cron job"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function RunsSheet({ jobId, open, onOpenChange }: { jobId: string | null; open: boolean; onOpenChange: (o: boolean) => void }) {
  const [selectedRun, setSelectedRun] = React.useState<string | null>(null);
  const { data, isLoading, error, refetch } = useQuery({
    queryKey: ["cron-jobs", jobId],
    queryFn: () => apiGet<{ cron_job: CronJob; runs: CronJobRun[] }>(`/cron-jobs/${jobId}?limit=40`),
    enabled: !!jobId && open,
    refetchInterval: (query) => {
      const runs = (query.state.data as { runs?: CronJobRun[] } | undefined)?.runs ?? [];
      return runs.some((r) => r.status === "running") ? 2000 : false;
    },
  });
  React.useEffect(() => {
    if (open) setSelectedRun(null);
  }, [open, jobId]);

  const runs = data?.runs ?? [];
  const job = data?.cron_job;
  const active = runs.find((r) => r.id === selectedRun) ?? runs[0];

  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent className="max-w-2xl gap-0 p-0">
        <div className="border-b border-border/70 px-6 pb-4 pt-5 pr-12">
          <SheetTitle className="flex flex-wrap items-center gap-2">
            {job?.name ?? "Cron job"} <Badge variant="outline" className="font-mono">{job?.schedule}</Badge>
          </SheetTitle>
          <SheetDescription>
            {job?.timezone} · {job?.command}
          </SheetDescription>
        </div>
        {isLoading ? (
          <LoadingState />
        ) : error ? (
          <div className="p-6">
            <ErrorState error={error} onRetry={() => void refetch()} />
          </div>
        ) : runs.length === 0 ? (
          <EmptyState icon={History} title="No runs yet" description="Trigger a manual run or wait for the schedule to fire. Execution history and logs appear here." className="m-6 border-0" />
        ) : (
          <div className="flex-1 space-y-4 overflow-y-auto px-6 py-4">
            <div className="overflow-hidden rounded-xl border border-border">
              <table className="w-full text-left text-[12.5px]">
                <thead>
                  <tr className="border-b border-border/70 text-[10.5px] uppercase tracking-wider text-muted-foreground">
                    <th className="px-3 py-2 font-medium">Started</th>
                    <th className="px-3 py-2 font-medium">Trigger</th>
                    <th className="px-3 py-2 font-medium">Status</th>
                    <th className="px-3 py-2 text-right font-medium">Duration</th>
                  </tr>
                </thead>
                <tbody>
                  {runs.map((r) => (
                    <tr key={r.id} className={cn("cursor-pointer border-b border-border/50 last:border-0 hover:bg-muted/30", active?.id === r.id && "bg-primary/[0.06]")} onClick={() => setSelectedRun(r.id)}>
                      <td className="px-3 py-2">
                        <RelativeTime value={r.started_at} />
                      </td>
                      <td className="px-3 py-2 capitalize text-muted-foreground">{r.trigger}</td>
                      <td className="px-3 py-2">
                        <StatusBadge status={r.status} pulse={r.status === "running"} />
                      </td>
                      <td className="px-3 py-2 text-right font-mono text-[11.5px] text-muted-foreground">{formatDuration(r.duration_ms)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
            {active ? (
              <div>
                <div className="mb-2 flex items-center justify-between">
                  <div className="text-[12px] font-semibold uppercase tracking-wider text-muted-foreground">Run output</div>
                  <span className="text-[11.5px] text-muted-foreground">
                    exit code {active.exit_code ?? "—"} · {timeAgo(active.started_at)}
                  </span>
                </div>
                {active.error ? <div className="mb-2 rounded-lg border border-destructive/30 bg-destructive/8 px-3 py-2 text-[12.5px] text-destructive">{active.error}</div> : null}
                <div className="max-h-[300px] overflow-auto rounded-xl border border-border bg-[#0a0b0e] px-4 py-3 font-mono text-[12px] leading-relaxed text-zinc-300">
                  {active.output ? (
                    <pre className="whitespace-pre-wrap break-words">{active.output}</pre>
                  ) : (
                    <span className="text-zinc-500">{active.status === "running" ? "Running…" : "No output captured."}</span>
                  )}
                </div>
              </div>
            ) : null}
          </div>
        )}
      </SheetContent>
    </Sheet>
  );
}

function CronContent() {
  const params = useSearchParams();
  const router = useRouter();
  const qc = useQueryClient();
  const appFilter = params.get("app") ?? "";
  const [dialogOpen, setDialogOpen] = React.useState(params.get("new") === "1");
  const [editing, setEditing] = React.useState<CronJob | null>(null);
  const [runsJob, setRunsJob] = React.useState<string | null>(null);
  const [deleting, setDeleting] = React.useState<CronJob | null>(null);

  const { data: me } = useQuery({ queryKey: ["me"], queryFn: () => apiGet<{ permissions: string[] }>("/auth/me"), staleTime: 30_000 });
  const can = (p: string) => (me?.permissions ?? []).includes(p);

  const { data: appsData } = useQuery({ queryKey: ["applications"], queryFn: () => apiGet<{ applications: ApplicationListItem[] }>("/applications") });
  const { data, isLoading, error, refetch, isFetching } = useQuery({ queryKey: ["cron-jobs", { appFilter }], queryFn: () => apiGet<{ cron_jobs: CronJob[] }>(`/cron-jobs${qs({ application_id: appFilter })}`), refetchInterval: 15_000 });

  React.useEffect(() => {
    if (params.get("new") === "1") {
      setEditing(null);
      setDialogOpen(true);
    }
  }, [params]);

  const closeDialog = (o: boolean) => {
    setDialogOpen(o);
    if (!o) {
      setEditing(null);
      if (params.get("new")) router.replace(`/cron${appFilter ? `?app=${appFilter}` : ""}`);
    }
  };

  const invalidate = () => void qc.invalidateQueries({ queryKey: ["cron-jobs"] });
  const toggleMut = useMutation({
    mutationFn: (job: CronJob) => apiPatch(`/cron-jobs/${job.id}`, { application_id: job.application_id, name: job.name, schedule: job.schedule, timezone: job.timezone, command: job.command, enabled: !job.enabled }),
    onSuccess: (_r, job) => {
      toast.success(job.enabled ? "Cron job disabled" : "Cron job enabled");
      invalidate();
    },
    onError: (e) => toast.error(errorMessage(e)),
  });
  const runMut = useMutation({
    mutationFn: (job: CronJob) => apiPost<{ run: CronJobRun }>(`/cron-jobs/${job.id}/run`),
    onSuccess: (res, job) => {
      toast.success("Manual run queued", { description: job.name });
      invalidate();
      setRunsJob(job.id);
    },
    onError: (e) => toast.error(errorMessage(e)),
  });
  const deleteMut = useMutation({
    mutationFn: (id: string) => apiDelete(`/cron-jobs/${id}`),
    onSuccess: () => {
      toast.success("Cron job deleted");
      setDeleting(null);
      invalidate();
    },
    onError: (e) => toast.error(errorMessage(e)),
  });

  const apps = appsData?.applications ?? [];
  const jobs = data?.cron_jobs ?? [];

  return (
    <div className="lk-enter">
      <PageHeader
        title="Cron Jobs"
        description="Scheduled commands executed in isolated one-off containers using your application images, with full execution history and logs."
        actions={
          <>
            <Select value={appFilter || "__all__"} onValueChange={(v) => router.replace(`/cron${v === "__all__" ? "" : `?app=${v}`}`)}>
              <SelectTrigger className="w-48">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="__all__">All applications</SelectItem>
                {apps.map((a) => (
                  <SelectItem key={a.id} value={a.id}>
                    {a.name}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
            <Button
              onClick={() => {
                setEditing(null);
                setDialogOpen(true);
              }}
              disabled={!can("manage")}
            >
              <Plus /> New cron job
            </Button>
          </>
        }
      />

      {error ? (
        <ErrorState error={error} onRetry={() => void refetch()} />
      ) : isLoading ? (
        <TableSkeleton rows={4} cols={4} />
      ) : jobs.length === 0 ? (
        <EmptyState
          icon={Clock}
          title="No cron jobs scheduled"
          description="Automate recurring tasks such as database cleanups, report generation, cache warming or backups. Jobs run in fresh containers built from an application image."
          action={
            apps.length > 0 ? (
              <Button
                onClick={() => {
                  setEditing(null);
                  setDialogOpen(true);
                }}
              >
                <Plus /> New cron job
              </Button>
            ) : (
              <Button asChild>
                <Link href="/applications?new=1">Deploy an application first</Link>
              </Button>
            )
          }
        />
      ) : (
        <Card>
          <div className="overflow-x-auto">
            <table className="w-full text-left text-[13px]">
              <thead>
                <tr className="border-b border-border/70 text-[11px] uppercase tracking-wider text-muted-foreground">
                  <th className="px-4 py-2.5 font-medium">Job</th>
                  <th className="px-3 py-2.5 font-medium">Schedule</th>
                  <th className="hidden px-3 py-2.5 font-medium lg:table-cell">Command</th>
                  <th className="px-3 py-2.5 font-medium">Last run</th>
                  <th className="px-3 py-2.5 font-medium">Enabled</th>
                  <th className="px-4 py-2.5 text-right font-medium">Actions</th>
                </tr>
              </thead>
              <tbody>
                {jobs.map((j) => (
                  <tr key={j.id} className="border-b border-border/50 last:border-0 hover:bg-muted/30">
                    <td className="px-4 py-3">
                      <button type="button" className="text-left font-medium hover:text-primary" onClick={() => setRunsJob(j.id)}>
                        {j.name}
                      </button>
                      <div className="mt-0.5 text-[11.5px] text-muted-foreground">{j.application_name}</div>
                    </td>
                    <td className="px-3 py-3">
                      <div className="font-mono text-[12px]">{j.schedule}</div>
                      <div className="mt-0.5 text-[11.5px] text-muted-foreground">
                        {cronToHuman(j.schedule)} · {j.timezone}
                      </div>
                    </td>
                    <td className="hidden max-w-[280px] px-3 py-3 lg:table-cell">
                      <span className="block truncate font-mono text-[11.5px] text-muted-foreground">{j.command}</span>
                    </td>
                    <td className="px-3 py-3">
                      {j.last_run_at ? (
                        <div className="flex items-center gap-2">
                          <StatusBadge status={j.last_status ?? "pending"} />
                          <RelativeTime value={j.last_run_at} className="text-[11.5px] text-muted-foreground" />
                        </div>
                      ) : (
                        <span className="text-[12px] text-muted-foreground">Never run</span>
                      )}
                    </td>
                    <td className="px-3 py-3">
                      <Switch checked={j.enabled} onCheckedChange={() => toggleMut.mutate(j)} disabled={!can("manage") || toggleMut.isPending} aria-label="Toggle cron job" />
                    </td>
                    <td className="px-4 py-3">
                      <div className="flex justify-end gap-1">
                        <Button variant="ghost" size="icon-sm" title="Run now" onClick={() => runMut.mutate(j)} disabled={!can("deploy") || !j.current_image} loading={runMut.isPending && runMut.variables?.id === j.id}>
                          <Play />
                        </Button>
                        <Button variant="ghost" size="icon-sm" title="Execution history" onClick={() => setRunsJob(j.id)}>
                          <History />
                        </Button>
                        <Button
                          variant="ghost"
                          size="icon-sm"
                          title="Edit"
                          onClick={() => {
                            setEditing(j);
                            setDialogOpen(true);
                          }}
                          disabled={!can("manage")}
                        >
                          <Pencil />
                        </Button>
                        <Button variant="ghost" size="icon-sm" title="Delete" className="hover:text-destructive" onClick={() => setDeleting(j)} disabled={!can("manage")}>
                          <Trash2 />
                        </Button>
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          <div className="flex items-center justify-between border-t border-border/70 px-4 py-2.5 text-[12px] text-muted-foreground">
            <span>Next runs are evaluated every 30 seconds in each job&apos;s timezone.</span>
            <Button variant="ghost" size="sm" className="h-7 text-xs" onClick={() => void refetch()} disabled={isFetching}>
              Refresh
            </Button>
          </div>
        </Card>
      )}

      <CronDialog open={dialogOpen} onOpenChange={closeDialog} job={editing} defaultAppId={appFilter} apps={apps} />
      <RunsSheet jobId={runsJob} open={!!runsJob} onOpenChange={(o) => !o && setRunsJob(null)} />
      <ConfirmDialog
        open={!!deleting}
        onOpenChange={(o) => !o && setDeleting(null)}
        title={`Delete ${deleting?.name ?? "cron job"}?`}
        description="The schedule and its execution history are removed. Already running executions are not affected."
        confirmLabel="Delete cron job"
        destructive
        loading={deleteMut.isPending}
        onConfirm={() => deleting && deleteMut.mutate(deleting.id)}
      />
    </div>
  );
}

export default function CronPage() {
  return (
    <React.Suspense fallback={null}>
      <CronContent />
    </React.Suspense>
  );
}

export { SquareTerminal };

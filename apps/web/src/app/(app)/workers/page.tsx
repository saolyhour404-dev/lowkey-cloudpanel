"use client";

import * as React from "react";
import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Cpu, Plus, RefreshCw, Rocket, ScrollText, Settings2, Square, Trash2, Users, Play } from "lucide-react";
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
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
  formatMB,
  formatUptime,
  timeAgo,
} from "@lowkey/ui";
import type { ApplicationListItem, ContainerStat, EnvVar, Worker } from "@lowkey/types";
import { LogViewer } from "@/components/logs";
import { ConfirmDialog, EmptyState, ErrorState, FormError, InfoRow, LoadingState, PageHeader, StatusBadge, TableSkeleton } from "@/components/shared";
import { apiDelete, apiGet, apiPatch, apiPost, errorMessage, qs } from "@/lib/api";

const WORKER_TYPES = [
  { value: "queue", label: "Queue worker (generic)" },
  { value: "nodejs", label: "Node.js worker" },
  { value: "python", label: "Python worker" },
  { value: "laravel", label: "Laravel queue worker" },
  { value: "celery", label: "Celery worker" },
  { value: "bullmq", label: "BullMQ worker" },
  { value: "custom", label: "Custom process" },
];

interface WorkerFormValues {
  application_id: string;
  name: string;
  worker_type: string;
  command: string;
  replicas: number;
  concurrency: number;
  cpu_limit: number;
  memory_limit_mb: number;
  restart_policy: string;
}

function WorkerDialog({ open, onOpenChange, worker, defaultAppId, apps }: { open: boolean; onOpenChange: (o: boolean) => void; worker: Worker | null; defaultAppId?: string; apps: ApplicationListItem[] }) {
  const qc = useQueryClient();
  const [values, setValues] = React.useState<WorkerFormValues>({ application_id: "", name: "", worker_type: "queue", command: "", replicas: 1, concurrency: 1, cpu_limit: 0.25, memory_limit_mb: 256, restart_policy: "unless-stopped" });
  const [deployAfter, setDeployAfter] = React.useState(true);
  const [formError, setFormError] = React.useState<unknown>(null);

  React.useEffect(() => {
    if (open) {
      setFormError(null);
      setValues(
        worker
          ? {
              application_id: worker.application_id,
              name: worker.name,
              worker_type: worker.worker_type,
              command: worker.command,
              replicas: worker.replicas,
              concurrency: worker.concurrency,
              cpu_limit: worker.cpu_limit,
              memory_limit_mb: worker.memory_limit_mb,
              restart_policy: worker.restart_policy,
            }
          : { application_id: defaultAppId ?? "", name: "", worker_type: "queue", command: "", replicas: 1, concurrency: 1, cpu_limit: 0.25, memory_limit_mb: 256, restart_policy: "unless-stopped" },
      );
    }
  }, [open, worker, defaultAppId]);

  const selectedApp = apps.find((a) => a.id === values.application_id);

  const mut = useMutation({
    mutationFn: async () => {
      const body = { ...values, name: values.name.trim(), command: values.command.trim() };
      const res = worker ? await apiPatch<{ worker: Worker }>(`/workers/${worker.id}`, body) : await apiPost<{ worker: Worker }>("/workers", body);
      if (!worker && deployAfter && selectedApp?.current_image) {
        try {
          await apiPost(`/workers/${res.worker.id}/actions/deploy`);
        } catch (e) {
          toast.warning("Worker created, but the first deployment failed", { description: errorMessage(e) });
        }
      }
      return res;
    },
    onSuccess: () => {
      toast.success(worker ? "Worker updated" : "Worker created");
      void qc.invalidateQueries({ queryKey: ["workers"] });
      onOpenChange(false);
    },
    onError: (e) => setFormError(e),
  });

  const set = <K extends keyof WorkerFormValues>(k: K, v: WorkerFormValues[K]) => setValues((s) => ({ ...s, [k]: v }));

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent size="lg" className="max-h-[92vh]">
        <DialogHeader>
          <DialogTitle>{worker ? `Edit ${worker.name}` : "New worker"}</DialogTitle>
          <DialogDescription>Workers run a long-lived command from the application&apos;s current image. The image must be deployed before a worker can start.</DialogDescription>
        </DialogHeader>
        <form
          className="space-y-4"
          onSubmit={(e) => {
            e.preventDefault();
            setFormError(null);
            if (!worker && !values.application_id) return setFormError(new Error("Choose an application."));
            if (!values.name.trim()) return setFormError(new Error("Worker name is required."));
            if (!values.command.trim()) return setFormError(new Error("Worker command is required."));
            mut.mutate();
          }}
        >
          {formError ? <FormError error={formError} /> : null}
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label="Application" required={!worker}>
              <Select value={values.application_id || undefined} onValueChange={(v) => set("application_id", v)} disabled={!!worker}>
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
            <Field label="Worker name" htmlFor="worker-name" required>
              <Input id="worker-name" value={values.name} onChange={(e) => set("name", e.target.value)} placeholder="e.g. Email Queue" />
            </Field>
            <Field label="Worker type">
              <Select value={values.worker_type} onValueChange={(v) => set("worker_type", v)}>
                <SelectTrigger>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {WORKER_TYPES.map((t) => (
                    <SelectItem key={t.value} value={t.value}>
                      {t.label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </Field>
            <Field label="Start command" htmlFor="worker-command" required hint="Runs via sh -c inside the container, e.g. php artisan queue:work --tries=3" className="sm:col-span-2">
              <Input id="worker-command" value={values.command} onChange={(e) => set("command", e.target.value)} placeholder="node worker.js" className="font-mono text-[12.5px]" />
            </Field>
            <Field label="Replicas" htmlFor="worker-replicas" hint="0 = keep the container definitions but run none.">
              <Input id="worker-replicas" type="number" min={0} max={10} value={values.replicas} onChange={(e) => set("replicas", Number(e.target.value))} />
            </Field>
            <Field label="Concurrency" htmlFor="worker-concurrency" hint="Exposed to the process as WORKER_CONCURRENCY.">
              <Input id="worker-concurrency" type="number" min={1} max={1000} value={values.concurrency} onChange={(e) => set("concurrency", Number(e.target.value))} />
            </Field>
            <Field label="CPU limit (cores)" htmlFor="worker-cpu">
              <Input id="worker-cpu" type="number" step="0.05" min={0.05} value={values.cpu_limit} onChange={(e) => set("cpu_limit", Number(e.target.value))} />
            </Field>
            <Field label="Memory limit (MB)" htmlFor="worker-mem">
              <Input id="worker-mem" type="number" step="32" min={32} value={values.memory_limit_mb} onChange={(e) => set("memory_limit_mb", Number(e.target.value))} />
            </Field>
            <Field label="Restart policy">
              <Select value={values.restart_policy} onValueChange={(v) => set("restart_policy", v)}>
                <SelectTrigger>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="unless-stopped">Unless stopped</SelectItem>
                  <SelectItem value="always">Always</SelectItem>
                  <SelectItem value="on-failure">On failure</SelectItem>
                  <SelectItem value="no">Never</SelectItem>
                </SelectContent>
              </Select>
            </Field>
            {!worker ? (
              <div className="flex items-end">
                <label className="flex h-9 w-full items-center justify-between gap-2 rounded-lg border border-input bg-background/60 px-3 text-[13px]">
                  <span>Deploy immediately</span>
                  <Switch checked={deployAfter} onCheckedChange={setDeployAfter} />
                </label>
              </div>
            ) : null}
          </div>
          {!selectedApp?.current_image && !worker && values.application_id ? (
            <p className="rounded-lg border border-warning/30 bg-warning/8 px-3 py-2 text-[12.5px] text-muted-foreground">This application has not been deployed yet. The worker is saved as stopped until you deploy it.</p>
          ) : null}
          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
              Cancel
            </Button>
            <Button type="submit" loading={mut.isPending}>
              {worker ? "Save worker" : "Create worker"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function WorkerDetailSheet({ workerId, open, onOpenChange, can, onEdit }: { workerId: string | null; open: boolean; onOpenChange: (o: boolean) => void; can: (p: string) => boolean; onEdit: (w: Worker) => void }) {
  const qc = useQueryClient();
  const { data, isLoading, error } = useQuery({ queryKey: ["workers", workerId], queryFn: () => apiGet<{ worker: Worker; env: EnvVar[]; application?: ApplicationListItem }>(`/workers/${workerId}`), enabled: !!workerId && open });
  const [envKey, setEnvKey] = React.useState("");
  const [envValue, setEnvValue] = React.useState("");
  const [envSecret, setEnvSecret] = React.useState(true);
  const [deleteOpen, setDeleteOpen] = React.useState(false);

  const invalidate = () => {
    void qc.invalidateQueries({ queryKey: ["workers"] });
    if (workerId) void qc.invalidateQueries({ queryKey: ["workers", workerId] });
  };
  const actionMut = useMutation({
    mutationFn: (action: string) => apiPost(`/workers/${workerId}/actions/${action}`),
    onSuccess: (_r, action) => {
      toast.success(`Worker ${action === "deploy" ? "deployed" : action + (action === "stop" ? "ped" : "ed")}`);
      invalidate();
    },
    onError: (e) => toast.error(errorMessage(e)),
  });
  const envMut = useMutation({
    mutationFn: () => apiPost(`/workers/${workerId}/env`, { key: envKey.trim(), value: envValue, is_secret: envSecret }),
    onSuccess: () => {
      toast.success("Variable saved");
      setEnvKey("");
      setEnvValue("");
      invalidate();
    },
    onError: (e) => toast.error(errorMessage(e)),
  });
  const delEnvMut = useMutation({
    mutationFn: (id: string) => apiDelete(`/env/${id}`),
    onSuccess: () => {
      toast.success("Variable deleted");
      invalidate();
    },
    onError: (e) => toast.error(errorMessage(e)),
  });
  const deleteMut = useMutation({
    mutationFn: () => apiDelete(`/workers/${workerId}`),
    onSuccess: () => {
      toast.success("Worker deleted");
      setDeleteOpen(false);
      onOpenChange(false);
      invalidate();
    },
    onError: (e) => {
      toast.error(errorMessage(e));
      setDeleteOpen(false);
    },
  });

  const worker = data?.worker;
  const metrics = useQuery({
    queryKey: ["workers", workerId, "metrics"],
    queryFn: () => apiGet<{ stats: ContainerStat[]; offline: boolean }>(`/workers/${workerId}/metrics`),
    enabled: !!workerId && open,
    refetchInterval: 8000,
  });

  return (
    <>
      <Sheet open={open} onOpenChange={onOpenChange}>
        <SheetContent className="max-w-2xl gap-0 p-0">
          {isLoading || !worker ? (
            <div className="p-6">{error ? <ErrorState error={error} /> : <LoadingState />}</div>
          ) : (
            <>
              <div className="border-b border-border/70 px-6 pb-4 pt-5 pr-12">
                <SheetTitle className="flex flex-wrap items-center gap-2">
                  {worker.name} <StatusBadge status={worker.status} /> <Badge variant="outline">{worker.worker_type}</Badge>
                </SheetTitle>
                <SheetDescription>
                  {data?.application?.name} · {worker.replicas} replica{worker.replicas === 1 ? "" : "s"} · {worker.cpu_limit} CPU · {formatMB(worker.memory_limit_mb)}
                </SheetDescription>
              </div>
              <div className="flex flex-wrap gap-2 border-b border-border/70 px-6 py-3">
                <Button size="sm" onClick={() => actionMut.mutate("deploy")} loading={actionMut.isPending && actionMut.variables === "deploy"} disabled={!can("deploy")}>
                  <Rocket /> Deploy
                </Button>
                <Button size="sm" variant="outline" onClick={() => actionMut.mutate("start")} disabled={!can("operate")}>
                  <Play /> Start
                </Button>
                <Button size="sm" variant="outline" onClick={() => actionMut.mutate("restart")} disabled={!can("operate")}>
                  <RefreshCw /> Restart
                </Button>
                <Button size="sm" variant="outline" onClick={() => actionMut.mutate("stop")} disabled={!can("operate")}>
                  <Square /> Stop
                </Button>
                <Button size="sm" variant="outline" onClick={() => onEdit(worker)} disabled={!can("manage")}>
                  <Settings2 /> Edit
                </Button>
                <Button size="sm" variant="ghost" className="ml-auto text-destructive hover:bg-destructive/10 hover:text-destructive" onClick={() => setDeleteOpen(true)} disabled={!can("manage")}>
                  <Trash2 /> Delete
                </Button>
              </div>
              <div className="flex-1 overflow-y-auto px-6 py-4">
                <Tabs defaultValue="overview">
                  <TabsList>
                    <TabsTrigger value="overview">Overview</TabsTrigger>
                    <TabsTrigger value="env">Environment</TabsTrigger>
                    <TabsTrigger value="logs">Logs</TabsTrigger>
                    <TabsTrigger value="metrics">Metrics</TabsTrigger>
                  </TabsList>
                  <TabsContent value="overview" className="space-y-3 text-[13px]">
                    <div className="divide-y divide-border/60 rounded-xl border border-border px-4">
                      <InfoRow label="Command">
                        <span className="break-all font-mono text-[12px]">{worker.command}</span>
                      </InfoRow>
                      <InfoRow label="Containers">
                        <span className="font-mono text-[11.5px]">{worker.container_names.length ? worker.container_names.join(", ") : "—"}</span>
                      </InfoRow>
                      <InfoRow label="Concurrency">{worker.concurrency}</InfoRow>
                      <InfoRow label="Restart policy">{worker.restart_policy}</InfoRow>
                      <InfoRow label="Last updated">{timeAgo(worker.updated_at)}</InfoRow>
                    </div>
                    <p className="text-[12px] text-muted-foreground">Workers use the application&apos;s current image and inherit its environment variables; worker-specific variables override them. Changing configuration requires a redeploy.</p>
                  </TabsContent>
                  <TabsContent value="env" className="space-y-4">
                    {data && data.env.length > 0 ? (
                      <div className="overflow-hidden rounded-xl border border-border">
                        <table className="w-full text-left text-[12.5px]">
                          <tbody>
                            {data.env.map((v) => (
                              <tr key={v.id} className="border-b border-border/60 last:border-0">
                                <td className="px-3 py-2 font-mono font-medium">{v.key}</td>
                                <td className="px-3 py-2 font-mono text-[11.5px] text-muted-foreground">{v.is_secret ? v.masked : v.value}</td>
                                <td className="px-3 py-2 text-right">
                                  <Button variant="ghost" size="icon-sm" className="hover:text-destructive" onClick={() => delEnvMut.mutate(v.id)} disabled={!can("manage")} aria-label="Delete variable">
                                    <Trash2 />
                                  </Button>
                                </td>
                              </tr>
                            ))}
                          </tbody>
                        </table>
                      </div>
                    ) : (
                      <p className="text-[13px] text-muted-foreground">No worker-specific variables. The worker inherits the application&apos;s environment.</p>
                    )}
                    <div className="grid gap-2 rounded-xl border border-border p-3 sm:grid-cols-[1fr_1fr_auto]">
                      <Input placeholder="KEY" value={envKey} onChange={(e) => setEnvKey(e.target.value)} className="font-mono text-[12.5px]" />
                      <Input placeholder="value" value={envValue} onChange={(e) => setEnvValue(e.target.value)} className="font-mono text-[12.5px]" />
                      <Button onClick={() => envMut.mutate()} loading={envMut.isPending} disabled={!can("manage") || !envKey.trim()}>
                        <Plus /> Add
                      </Button>
                      <label className="flex items-center gap-2 text-[12px] text-muted-foreground sm:col-span-3">
                        <Switch checked={envSecret} onCheckedChange={setEnvSecret} /> Store as secret (masked + encrypted)
                      </label>
                    </div>
                  </TabsContent>
                  <TabsContent value="logs">
                    <LogViewer wsPath={`/ws/logs?worker_id=${worker.id}&tail=200`} height="h-[420px]" />
                  </TabsContent>
                  <TabsContent value="metrics">
                    {metrics.data?.offline ? (
                      <p className="text-[13px] text-muted-foreground">The application node is offline or the worker has no containers yet.</p>
                    ) : (metrics.data?.stats ?? []).length === 0 ? (
                      <p className="text-[13px] text-muted-foreground">No metrics samples yet.</p>
                    ) : (
                      <div className="space-y-3">
                        {metrics.data!.stats.map((s) => (
                          <div key={s.container} className="rounded-xl border border-border p-4">
                            <div className="flex items-center justify-between gap-2">
                              <span className="truncate font-mono text-[12px] font-medium">{s.container}</span>
                              <StatusBadge status={s.state} />
                            </div>
                            <div className="mt-3 grid grid-cols-2 gap-3 text-[12.5px] sm:grid-cols-4">
                              <div>
                                <div className="text-muted-foreground">CPU</div>
                                <div className="font-mono">{s.cpu_percent.toFixed(1)}%</div>
                              </div>
                              <div>
                                <div className="text-muted-foreground">Memory</div>
                                <div className="font-mono">{formatMB(s.mem_used_mb)}</div>
                              </div>
                              <div>
                                <div className="text-muted-foreground">Restarts</div>
                                <div className="font-mono">{s.restarts}</div>
                              </div>
                              <div>
                                <div className="text-muted-foreground">Uptime</div>
                                <div className="font-mono">{formatUptime(s.uptime_seconds)}</div>
                              </div>
                            </div>
                          </div>
                        ))}
                      </div>
                    )}
                  </TabsContent>
                </Tabs>
              </div>
            </>
          )}
        </SheetContent>
      </Sheet>
      <ConfirmDialog
        open={deleteOpen}
        onOpenChange={setDeleteOpen}
        title={`Delete worker ${worker?.name ?? ""}?`}
        description="The worker containers are removed from the node and the worker configuration is deleted. The application image is not affected."
        confirmLabel="Delete worker"
        destructive
        loading={deleteMut.isPending}
        onConfirm={() => deleteMut.mutate()}
      />
    </>
  );
}

function WorkersContent() {
  const params = useSearchParams();
  const router = useRouter();
  const qc = useQueryClient();
  const appFilter = params.get("app") ?? "";
  const [dialogOpen, setDialogOpen] = React.useState(params.get("new") === "1");
  const [editing, setEditing] = React.useState<Worker | null>(null);
  const [inspectId, setInspectId] = React.useState<string | null>(null);
  const [defaultApp, setDefaultApp] = React.useState(appFilter);

  const { data: me } = useQuery({ queryKey: ["me"], queryFn: () => apiGet<{ permissions: string[] }>("/auth/me"), staleTime: 30_000 });
  const can = (p: string) => (me?.permissions ?? []).includes(p);

  const { data: appsData } = useQuery({ queryKey: ["applications"], queryFn: () => apiGet<{ applications: ApplicationListItem[] }>("/applications") });
  const { data, isLoading, error, refetch } = useQuery({ queryKey: ["workers", { appFilter }], queryFn: () => apiGet<{ workers: Worker[] }>(`/workers${qs({ application_id: appFilter })}`) });

  React.useEffect(() => {
    if (params.get("new") === "1") {
      setDefaultApp(appFilter);
      setEditing(null);
      setDialogOpen(true);
    }
  }, [params, appFilter]);

  const closeDialog = (o: boolean) => {
    setDialogOpen(o);
    if (!o) {
      setEditing(null);
      if (params.get("new")) router.replace(`/workers${appFilter ? `?app=${appFilter}` : ""}`);
    }
  };

  const quickAction = useMutation({
    mutationFn: ({ id, action }: { id: string; action: string }) => apiPost(`/workers/${id}/actions/${action}`),
    onSuccess: (_r, v) => {
      toast.success(v.action === "deploy" ? "Worker deployed" : `Worker ${v.action} requested`);
      void qc.invalidateQueries({ queryKey: ["workers"] });
    },
    onError: (e) => toast.error(errorMessage(e)),
  });

  const apps = appsData?.applications ?? [];
  const workers = data?.workers ?? [];

  return (
    <div className="lk-enter">
      <PageHeader
        title="Workers"
        description="Long-running background processes: queue consumers, schedulers and bots built from your application images."
        actions={
          <>
            <Select value={appFilter || "__all__"} onValueChange={(v) => router.replace(`/workers${v === "__all__" ? "" : `?app=${v}`}`)}>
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
                setDefaultApp(appFilter);
                setEditing(null);
                setDialogOpen(true);
              }}
              disabled={!can("manage")}
            >
              <Plus /> New worker
            </Button>
          </>
        }
      />

      {error ? (
        <ErrorState error={error} onRetry={() => void refetch()} />
      ) : isLoading ? (
        <TableSkeleton rows={4} cols={4} />
      ) : workers.length === 0 ? (
        <EmptyState
          icon={Cpu}
          title="No workers yet"
          description="Workers run independently from web traffic using the same image as an application. Deploy the application first, then add a worker with its own command."
          action={
            apps.length > 0 ? (
              <Button
                onClick={() => {
                  setDefaultApp(appFilter);
                  setEditing(null);
                  setDialogOpen(true);
                }}
              >
                <Plus /> New worker
              </Button>
            ) : (
              <Button asChild>
                <Link href="/applications?new=1">
                  <Rocket /> Deploy an application first
                </Link>
              </Button>
            )
          }
        />
      ) : (
        <div className="grid gap-4 lg:grid-cols-2">
          {workers.map((w) => (
            <Card key={w.id} className="flex flex-col p-5">
              <div className="flex items-start justify-between gap-3">
                <button type="button" className="flex min-w-0 items-start gap-3 text-left" onClick={() => setInspectId(w.id)}>
                  <span className="flex size-9 shrink-0 items-center justify-center rounded-lg bg-primary/12 text-primary">
                    <Cpu className="size-4" />
                  </span>
                  <span className="min-w-0">
                    <span className="flex flex-wrap items-center gap-2">
                      <span className="truncate text-[14.5px] font-semibold hover:text-primary">{w.name}</span>
                      <StatusBadge status={w.status} />
                    </span>
                    <span className="mt-0.5 block truncate text-[12px] text-muted-foreground">
                      {w.application_name} · {w.worker_type} · {w.replicas} replica{w.replicas === 1 ? "" : "s"} · concurrency {w.concurrency}
                    </span>
                  </span>
                </button>
                <Badge variant="outline" className="shrink-0">
                  {w.cpu_limit} CPU · {formatMB(w.memory_limit_mb)}
                </Badge>
              </div>
              <div className="mt-3.5 truncate rounded-lg border border-border/70 bg-background/50 px-3 py-2 font-mono text-[12px] text-muted-foreground">{w.command}</div>
              <div className="mt-4 flex flex-wrap items-center gap-2">
                <Button size="sm" variant="outline" onClick={() => quickAction.mutate({ id: w.id, action: "deploy" })} loading={quickAction.isPending && quickAction.variables?.id === w.id && quickAction.variables?.action === "deploy"} disabled={!can("deploy")}>
                  <Rocket /> Deploy
                </Button>
                <Button size="sm" variant="outline" onClick={() => quickAction.mutate({ id: w.id, action: "restart" })} disabled={!can("operate") || w.container_names.length === 0}>
                  <RefreshCw /> Restart
                </Button>
                <Button size="sm" variant="ghost" onClick={() => setInspectId(w.id)}>
                  <ScrollText /> Details & logs
                </Button>
                <Button size="sm" variant="ghost" className="ml-auto" onClick={() => { setEditing(w); setDialogOpen(true); }} disabled={!can("manage")}>
                  <Settings2 /> Edit
                </Button>
              </div>
            </Card>
          ))}
        </div>
      )}

      <WorkerDialog open={dialogOpen} onOpenChange={closeDialog} worker={editing} defaultAppId={defaultApp} apps={apps} />
      <WorkerDetailSheet
        workerId={inspectId}
        open={!!inspectId}
        onOpenChange={(o) => !o && setInspectId(null)}
        can={can}
        onEdit={(w) => {
          setInspectId(null);
          setEditing(w);
          setDialogOpen(true);
        }}
      />
    </div>
  );
}

export default function WorkersPage() {
  return (
    <React.Suspense fallback={null}>
      <WorkersContent />
    </React.Suspense>
  );
}

export { Users };

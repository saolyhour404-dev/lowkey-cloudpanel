"use client";

import * as React from "react";
import Link from "next/link";
import { useParams, useRouter } from "next/navigation";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowLeft, Boxes, Clock, Cpu, Database, FolderKanban, Layers, Pencil, Plus, Rocket, Trash2 } from "lucide-react";
import { toast } from "sonner";
import {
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
  Textarea,
  formatMB,
} from "@lowkey/ui";
import type { ApplicationListItem, CronJob, DatabaseInstance, Environment, Project, Worker } from "@lowkey/types";
import { ConfirmDialog, EmptyState, ErrorState, FormError, LoadingState, StatusBadge } from "@/components/shared";
import { apiDelete, apiGet, apiPatch, apiPost, errorMessage } from "@/lib/api";
import { dbTypeLabel } from "@/lib/format";
import { useUIStore } from "@/stores/ui-store";

interface ProjectDetail {
  project: Project;
  environments: Environment[];
  applications: ApplicationListItem[];
  databases: DatabaseInstance[];
  workers: Worker[];
  cron_jobs: CronJob[];
}

export default function ProjectDetailPage() {
  const params = useParams<{ id: string }>();
  const router = useRouter();
  const qc = useQueryClient();
  const setActiveProject = useUIStore((s) => s.setActiveProject);
  const id = params.id;
  const { data, isLoading, error, refetch } = useQuery({ queryKey: ["projects", id], queryFn: () => apiGet<ProjectDetail>(`/projects/${id}`) });

  const [editOpen, setEditOpen] = React.useState(false);
  const [name, setName] = React.useState("");
  const [description, setDescription] = React.useState("");
  const [deleteOpen, setDeleteOpen] = React.useState(false);
  const [envOpen, setEnvOpen] = React.useState(false);
  const [envName, setEnvName] = React.useState("");
  const [formError, setFormError] = React.useState<unknown>(null);

  React.useEffect(() => {
    if (data?.project) {
      setName(data.project.name);
      setDescription(data.project.description);
    }
  }, [data?.project]);

  const editMut = useMutation({
    mutationFn: () => apiPatch(`/projects/${id}`, { name: name.trim(), description: description.trim() }),
    onSuccess: () => {
      toast.success("Project updated");
      setEditOpen(false);
      void qc.invalidateQueries({ queryKey: ["projects"] });
    },
    onError: (e) => setFormError(e),
  });
  const deleteMut = useMutation({
    mutationFn: () => apiDelete(`/projects/${id}`),
    onSuccess: () => {
      toast.success("Project deleted");
      void qc.invalidateQueries({ queryKey: ["projects"] });
      router.push("/projects");
    },
    onError: (e) => {
      toast.error(errorMessage(e));
      setDeleteOpen(false);
    },
  });
  const envMut = useMutation({
    mutationFn: () => apiPost(`/projects/${id}/environments`, { name: envName.trim() }),
    onSuccess: () => {
      toast.success("Environment created");
      setEnvOpen(false);
      setEnvName("");
      void qc.invalidateQueries({ queryKey: ["projects", id] });
    },
    onError: (e) => setFormError(e),
  });

  if (isLoading) return <LoadingState label="Loading project…" />;
  if (error || !data) {
    return (
      <div className="space-y-4">
        <ErrorState error={error ?? new Error("Project not found")} onRetry={() => void refetch()} />
        <Button asChild variant="outline">
          <Link href="/projects">
            <ArrowLeft /> Back to projects
          </Link>
        </Button>
      </div>
    );
  }
  const { project, environments, applications, databases, workers, cron_jobs } = data;

  return (
    <div className="lk-enter">
      <Link href="/projects" className="inline-flex items-center gap-1.5 text-[12.5px] text-muted-foreground hover:text-foreground">
        <ArrowLeft className="size-3.5" /> Projects
      </Link>
      <div className="mb-6 mt-2 flex flex-col gap-4 lg:flex-row lg:items-start lg:justify-between">
        <div className="flex items-start gap-3.5">
          <span className="mt-0.5 flex size-10 shrink-0 items-center justify-center rounded-xl bg-primary/12 text-primary">
            <FolderKanban className="size-5" />
          </span>
          <div>
            <h1 className="text-[22px] font-semibold leading-tight tracking-[-0.02em]">{project.name}</h1>
            <p className="mt-1 max-w-2xl text-[13.5px] text-muted-foreground">{project.description || "No description provided."}</p>
            <div className="mt-2 flex flex-wrap items-center gap-2 text-[12px] text-muted-foreground">
              <Badge variant="outline" className="font-mono">
                {project.slug}
              </Badge>
              {environments.map((e) => (
                <Badge key={e.id} variant="secondary">
                  <Layers className="size-3" /> {e.name}
                </Badge>
              ))}
            </div>
          </div>
        </div>
        <div className="flex flex-wrap gap-2">
          <Button
            variant="outline"
            onClick={() => {
              setFormError(null);
              setEditOpen(true);
            }}
          >
            <Pencil /> Edit
          </Button>
          <Button variant="outline" onClick={() => setDeleteOpen(true)}>
            <Trash2 /> Delete
          </Button>
          <Button
            onClick={() => {
              setActiveProject(project.id);
              router.push("/applications?new=1");
            }}
          >
            <Plus /> New application
          </Button>
        </div>
      </div>

      <div className="grid gap-5 lg:grid-cols-3">
        <div className="space-y-5 lg:col-span-2">
          <Card>
            <CardHeader className="flex-row items-center justify-between">
              <div>
                <CardTitle className="flex items-center gap-2">
                  <Boxes className="size-4 text-primary" /> Applications
                </CardTitle>
                <CardDescription>{applications.length} application{applications.length === 1 ? "" : "s"} in this project</CardDescription>
              </div>
              <Button
                size="sm"
                onClick={() => {
                  setActiveProject(project.id);
                  router.push("/applications?new=1");
                }}
              >
                <Plus /> Add
              </Button>
            </CardHeader>
            <CardContent className="px-3 pb-3">
              {applications.length === 0 ? (
                <EmptyState icon={Boxes} title="No applications yet" description="Deploy a Git repository, image, Compose stack or upload to get started." className="border-0 bg-transparent py-8" />
              ) : (
                <div className="divide-y divide-border/60">
                  {applications.map((a) => (
                    <Link key={a.id} href={`/applications/${a.id}`} className="flex items-center gap-3 rounded-lg px-2.5 py-2.5 transition-colors hover:bg-accent/50">
                      <span className="flex size-8 shrink-0 items-center justify-center rounded-lg border border-border bg-background/60 font-mono text-[10.5px] font-semibold text-primary">
                        {a.name.slice(0, 2).toUpperCase()}
                      </span>
                      <span className="min-w-0 flex-1">
                        <span className="block truncate text-[13.5px] font-medium">{a.name}</span>
                        <span className="mt-0.5 block truncate text-[11.5px] text-muted-foreground">
                          {a.environment_name} · {a.node_name ?? "auto node"} · {a.replica_count} replica{a.replica_count === 1 ? "" : "s"}
                        </span>
                      </span>
                      <StatusBadge status={a.status} />
                    </Link>
                  ))}
                </div>
              )}
            </CardContent>
          </Card>

          <Card>
            <CardHeader>
              <CardTitle className="flex items-center gap-2">
                <Database className="size-4 text-primary" /> Databases
              </CardTitle>
              <CardDescription>{databases.length} managed database{databases.length === 1 ? "" : "s"}</CardDescription>
            </CardHeader>
            <CardContent>
              {databases.length === 0 ? (
                <p className="text-[13px] text-muted-foreground">
                  No databases in this project yet.{" "}
                  <Link href="/databases?new=1" className="text-primary hover:underline">
                    Create one
                  </Link>
                  .
                </p>
              ) : (
                <div className="grid gap-2.5 sm:grid-cols-2">
                  {databases.map((d) => (
                    <Link key={d.id} href={`/databases/${d.id}`} className="flex items-center gap-3 rounded-lg border border-border/70 px-3 py-2.5 transition-colors hover:bg-accent/50">
                      <span className="flex size-8 shrink-0 items-center justify-center rounded-lg bg-info/12 text-info">
                        <Database className="size-4" />
                      </span>
                      <span className="min-w-0 flex-1">
                        <span className="block truncate text-[13px] font-medium">{d.name}</span>
                        <span className="block truncate text-[11.5px] text-muted-foreground">
                          {dbTypeLabel(d.type)} {d.version} · {formatMB(d.memory_limit_mb)}
                        </span>
                      </span>
                      <StatusBadge status={d.status} />
                    </Link>
                  ))}
                </div>
              )}
            </CardContent>
          </Card>

          <Card>
            <CardHeader>
              <CardTitle className="flex items-center gap-2">
                <Cpu className="size-4 text-primary" /> Workers & scheduled jobs
              </CardTitle>
              <CardDescription>Background processes attached to applications in this project</CardDescription>
            </CardHeader>
            <CardContent>
              {workers.length === 0 && cron_jobs.length === 0 ? (
                <p className="text-[13px] text-muted-foreground">No workers or cron jobs yet. Add them from an application&apos;s Workers tab or the Cron Jobs page.</p>
              ) : (
                <div className="space-y-2">
                  {workers.map((w) => (
                    <Link key={w.id} href={`/workers?app=${w.application_id}`} className="flex items-center gap-3 rounded-lg border border-border/70 px-3 py-2 transition-colors hover:bg-accent/50">
                      <Cpu className="size-3.5 text-muted-foreground" />
                      <span className="flex-1 truncate text-[13px] font-medium">{w.name}</span>
                      <span className="text-[11.5px] text-muted-foreground">{w.application_name} · {w.worker_type}</span>
                      <StatusBadge status={w.status} />
                    </Link>
                  ))}
                  {cron_jobs.map((c) => (
                    <Link key={c.id} href={`/cron?app=${c.application_id}`} className="flex items-center gap-3 rounded-lg border border-border/70 px-3 py-2 transition-colors hover:bg-accent/50">
                      <Clock className="size-3.5 text-muted-foreground" />
                      <span className="flex-1 truncate text-[13px] font-medium">{c.name}</span>
                      <span className="font-mono text-[11.5px] text-muted-foreground">{c.schedule}</span>
                      <StatusBadge status={c.enabled ? (c.last_status ?? "active") : "disabled"} label={c.enabled ? c.last_status ?? "never run" : "disabled"} />
                    </Link>
                  ))}
                </div>
              )}
            </CardContent>
          </Card>
        </div>

        <div className="space-y-5">
          <Card>
            <CardHeader className="flex-row items-center justify-between">
              <div>
                <CardTitle className="text-[14px]">Environments</CardTitle>
                <CardDescription>Isolate production, staging and preview workloads</CardDescription>
              </div>
              <Button
                variant="outline"
                size="icon-sm"
                aria-label="Add environment"
                onClick={() => {
                  setFormError(null);
                  setEnvName("");
                  setEnvOpen(true);
                }}
              >
                <Plus />
              </Button>
            </CardHeader>
            <CardContent className="space-y-2">
              {environments.map((e) => (
                <div key={e.id} className="flex items-center justify-between rounded-lg border border-border/70 px-3 py-2">
                  <span className="text-[13px] font-medium">{e.name}</span>
                  <span className="font-mono text-[11px] text-muted-foreground">{e.slug}</span>
                </div>
              ))}
            </CardContent>
          </Card>
          <Card>
            <CardHeader>
              <CardTitle className="text-[14px]">Quick actions</CardTitle>
            </CardHeader>
            <CardContent className="space-y-2">
              <Button variant="outline" className="w-full justify-start" asChild>
                <Link href="/databases?new=1">
                  <Database /> Create database
                </Link>
              </Button>
              <Button variant="outline" className="w-full justify-start" asChild>
                <Link href="/templates">
                  <Rocket /> Deploy from template
                </Link>
              </Button>
              <Button variant="outline" className="w-full justify-start" asChild>
                <Link href={`/deployments`}>
                  <Layers /> View deployments
                </Link>
              </Button>
            </CardContent>
          </Card>
        </div>
      </div>

      <Dialog open={editOpen} onOpenChange={setEditOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Edit project</DialogTitle>
            <DialogDescription>Update the project name and description.</DialogDescription>
          </DialogHeader>
          <form
            className="space-y-4"
            onSubmit={(e) => {
              e.preventDefault();
              setFormError(null);
              editMut.mutate();
            }}
          >
            {formError ? <FormError error={formError} /> : null}
            <Field label="Name" htmlFor="edit-project-name" required>
              <Input id="edit-project-name" value={name} onChange={(e) => setName(e.target.value)} />
            </Field>
            <Field label="Description" htmlFor="edit-project-description">
              <Textarea id="edit-project-description" rows={3} value={description} onChange={(e) => setDescription(e.target.value)} />
            </Field>
            <DialogFooter>
              <Button type="button" variant="outline" onClick={() => setEditOpen(false)}>
                Cancel
              </Button>
              <Button type="submit" loading={editMut.isPending}>
                Save changes
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      <Dialog open={envOpen} onOpenChange={setEnvOpen}>
        <DialogContent size="sm">
          <DialogHeader>
            <DialogTitle>Add environment</DialogTitle>
            <DialogDescription>Environments let you separate production from staging or preview deployments.</DialogDescription>
          </DialogHeader>
          <form
            className="space-y-4"
            onSubmit={(e) => {
              e.preventDefault();
              setFormError(null);
              if (!envName.trim()) return;
              envMut.mutate();
            }}
          >
            {formError ? <FormError error={formError} /> : null}
            <Field label="Environment name" htmlFor="env-name" required>
              <Input id="env-name" value={envName} onChange={(e) => setEnvName(e.target.value)} placeholder="e.g. Staging" autoFocus />
            </Field>
            <DialogFooter>
              <Button type="button" variant="outline" onClick={() => setEnvOpen(false)}>
                Cancel
              </Button>
              <Button type="submit" loading={envMut.isPending} disabled={!envName.trim()}>
                Create environment
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      <ConfirmDialog
        open={deleteOpen}
        onOpenChange={setDeleteOpen}
        title={`Delete ${project.name}?`}
        description="The project and its environments are removed. Projects containing applications or databases cannot be deleted."
        confirmLabel="Delete project"
        destructive
        loading={deleteMut.isPending}
        onConfirm={() => deleteMut.mutate()}
      />
    </div>
  );
}

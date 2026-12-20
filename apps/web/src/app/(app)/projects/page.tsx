"use client";

import * as React from "react";
import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Boxes, Database, FolderKanban, MoreHorizontal, Pencil, Plus, Rocket, Trash2 } from "lucide-react";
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
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
  Field,
  Input,
  Textarea,
  timeAgo,
} from "@lowkey/ui";
import type { ProjectWithStats } from "@lowkey/types";
import { ConfirmDialog, EmptyState, ErrorState, FormError, PageHeader, TableSkeleton } from "@/components/shared";
import { apiDelete, apiGet, apiPatch, apiPost, errorMessage } from "@/lib/api";

function ProjectDialog({ open, onOpenChange, project }: { open: boolean; onOpenChange: (o: boolean) => void; project: ProjectWithStats | null }) {
  const qc = useQueryClient();
  const [name, setName] = React.useState("");
  const [description, setDescription] = React.useState("");
  const [formError, setFormError] = React.useState<unknown>(null);
  React.useEffect(() => {
    if (open) {
      setName(project?.name ?? "");
      setDescription(project?.description ?? "");
      setFormError(null);
    }
  }, [open, project]);
  const mut = useMutation({
    mutationFn: () => (project ? apiPatch(`/projects/${project.id}`, { name: name.trim(), description: description.trim() }) : apiPost("/projects", { name: name.trim(), description: description.trim() })),
    onSuccess: () => {
      toast.success(project ? "Project updated" : "Project created");
      void qc.invalidateQueries({ queryKey: ["projects"] });
      onOpenChange(false);
    },
    onError: (e) => setFormError(e),
  });
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{project ? "Edit project" : "New project"}</DialogTitle>
          <DialogDescription>Projects group applications, databases and environments (production, staging, …).</DialogDescription>
        </DialogHeader>
        <form
          className="space-y-4"
          onSubmit={(e) => {
            e.preventDefault();
            setFormError(null);
            if (!name.trim()) {
              setFormError(new Error("Project name is required."));
              return;
            }
            mut.mutate();
          }}
        >
          {formError ? <FormError error={formError} /> : null}
          <Field label="Project name" htmlFor="project-name" required>
            <Input id="project-name" value={name} onChange={(e) => setName(e.target.value)} placeholder="e.g. Acme Platform" autoFocus />
          </Field>
          <Field label="Description" htmlFor="project-description">
            <Textarea id="project-description" rows={3} value={description} onChange={(e) => setDescription(e.target.value)} placeholder="Optional notes about this project" />
          </Field>
          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
              Cancel
            </Button>
            <Button type="submit" loading={mut.isPending}>
              {project ? "Save project" : "Create project"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function ProjectsContent() {
  const router = useRouter();
  const params = useSearchParams();
  const qc = useQueryClient();
  const [dialogOpen, setDialogOpen] = React.useState(params.get("new") === "1");
  const [editing, setEditing] = React.useState<ProjectWithStats | null>(null);
  const [deleting, setDeleting] = React.useState<ProjectWithStats | null>(null);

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
      if (params.get("new")) router.replace("/projects");
    }
  };

  const { data, isLoading, error, refetch } = useQuery({ queryKey: ["projects"], queryFn: () => apiGet<{ projects: ProjectWithStats[] }>("/projects") });
  const deleteMut = useMutation({
    mutationFn: (id: string) => apiDelete(`/projects/${id}`),
    onSuccess: () => {
      toast.success("Project deleted");
      setDeleting(null);
      void qc.invalidateQueries({ queryKey: ["projects"] });
    },
    onError: (e) => {
      toast.error(errorMessage(e));
      setDeleting(null);
    },
  });

  const projects = data?.projects ?? [];

  return (
    <div className="lk-enter">
      <PageHeader
        title="Projects"
        description="Organize applications, databases and environments by product or team."
        actions={
          <Button
            onClick={() => {
              setEditing(null);
              setDialogOpen(true);
            }}
          >
            <Plus /> New project
          </Button>
        }
      />
      {error ? (
        <ErrorState error={error} onRetry={() => void refetch()} />
      ) : isLoading ? (
        <TableSkeleton rows={4} cols={3} />
      ) : projects.length === 0 ? (
        <EmptyState
          icon={FolderKanban}
          title="No projects yet"
          description="Create a project to group related applications and databases. Every project starts with a Production environment."
          action={
            <Button
              onClick={() => {
                setEditing(null);
                setDialogOpen(true);
              }}
            >
              <Plus /> New project
            </Button>
          }
        />
      ) : (
        <div className="grid gap-4 md:grid-cols-2 xl:grid-cols-3">
          {projects.map((p) => (
            <Card key={p.id} className="group relative flex flex-col transition-colors hover:border-primary/40">
              <div className="flex flex-1 flex-col p-5">
                <div className="flex items-start justify-between gap-3">
                  <Link href={`/projects/${p.id}`} className="flex min-w-0 items-center gap-3">
                    <span className="flex size-9 shrink-0 items-center justify-center rounded-lg bg-primary/12 text-primary">
                      <FolderKanban className="size-4" />
                    </span>
                    <span className="min-w-0">
                      <span className="block truncate text-[15px] font-semibold tracking-tight group-hover:text-primary">{p.name}</span>
                      <span className="block truncate font-mono text-[11px] text-muted-foreground">{p.slug}</span>
                    </span>
                  </Link>
                  <DropdownMenu>
                    <DropdownMenuTrigger asChild>
                      <Button variant="ghost" size="icon-sm" aria-label="Project actions">
                        <MoreHorizontal />
                      </Button>
                    </DropdownMenuTrigger>
                    <DropdownMenuContent align="end" className="w-40">
                      <DropdownMenuItem
                        onSelect={() => {
                          setEditing(p);
                          setDialogOpen(true);
                        }}
                      >
                        <Pencil /> Edit
                      </DropdownMenuItem>
                      <DropdownMenuSeparator />
                      <DropdownMenuItem destructive onSelect={() => setDeleting(p)}>
                        <Trash2 /> Delete
                      </DropdownMenuItem>
                    </DropdownMenuContent>
                  </DropdownMenu>
                </div>
                <p className="mt-3 line-clamp-2 min-h-[34px] text-[13px] leading-relaxed text-muted-foreground">{p.description || "No description."}</p>
                <div className="mt-4 grid grid-cols-3 gap-2 border-t border-border/60 pt-4">
                  <Link href={`/projects/${p.id}`} className="rounded-lg bg-background/50 px-2.5 py-2 transition-colors hover:bg-accent">
                    <div className="flex items-center gap-1.5 text-[11px] text-muted-foreground">
                      <Boxes className="size-3" /> Apps
                    </div>
                    <div className="mt-0.5 text-[15px] font-semibold tabular-nums">
                      {p.running_apps}
                      <span className="text-[12px] font-medium text-muted-foreground"> / {p.app_count}</span>
                    </div>
                  </Link>
                  <Link href="/databases" className="rounded-lg bg-background/50 px-2.5 py-2 transition-colors hover:bg-accent">
                    <div className="flex items-center gap-1.5 text-[11px] text-muted-foreground">
                      <Database className="size-3" /> Databases
                    </div>
                    <div className="mt-0.5 text-[15px] font-semibold tabular-nums">{p.database_count}</div>
                  </Link>
                  <Link href="/deployments" className="rounded-lg bg-background/50 px-2.5 py-2 transition-colors hover:bg-accent">
                    <div className="flex items-center gap-1.5 text-[11px] text-muted-foreground">
                      <Rocket className="size-3" /> Deploys
                    </div>
                    <div className="mt-0.5 text-[15px] font-semibold tabular-nums">{p.deployment_count}</div>
                  </Link>
                </div>
                <div className="mt-4 flex items-center justify-between text-[11.5px] text-muted-foreground">
                  <span>Created {timeAgo(p.created_at)}</span>
                  <Badge variant="outline">{p.worker_count} worker{p.worker_count === 1 ? "" : "s"}</Badge>
                </div>
              </div>
            </Card>
          ))}
        </div>
      )}

      <ProjectDialog open={dialogOpen} onOpenChange={closeDialog} project={editing} />
      <ConfirmDialog
        open={!!deleting}
        onOpenChange={(o) => !o && setDeleting(null)}
        title={`Delete ${deleting?.name ?? "project"}?`}
        description="Projects can only be deleted once they contain no applications or databases."
        confirmLabel="Delete project"
        destructive
        loading={deleteMut.isPending}
        onConfirm={() => deleting && deleteMut.mutate(deleting.id)}
      />
    </div>
  );
}

export default function ProjectsPage() {
  return (
    <React.Suspense fallback={null}>
      <ProjectsContent />
    </React.Suspense>
  );
}

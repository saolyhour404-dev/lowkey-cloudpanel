"use client";

import * as React from "react";
import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Boxes, Copy, ExternalLink, Globe, MoreHorizontal, Plus, RefreshCw, Rocket, Search, Trash2 } from "lucide-react";
import { toast } from "sonner";
import {
  Badge,
  Button,
  Card,
  Checkbox,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
  Input,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@lowkey/ui";
import type { ApplicationListItem, ProjectWithStats } from "@lowkey/types";
import { ApplicationForm, type ApplicationPayload } from "@/components/application-form";
import { ConfirmDialog, EmptyState, ErrorState, PageHeader, RelativeTime, StatusBadge, TableSkeleton } from "@/components/shared";
import { RuntimeIcon } from "@/components/runtime-icon";
import { apiDelete, apiGet, apiPost, errorMessage, qs } from "@/lib/api";
import { copyText } from "@/lib/clipboard";
import { useUIStore } from "@/stores/ui-store";

function sourceLabel(a: ApplicationListItem): string {
  if (a.source_type === "image") return `${a.docker_image ?? "image"}:${a.docker_tag}`;
  if (a.source_type === "upload" || a.source_type === "cli") return "Uploaded source";
  const url = a.repo_url ?? "";
  return url.replace(/^https?:\/\/(www\.)?/, "").replace(/\.git$/, "") || "Git repository";
}

function ApplicationsContent() {
  const router = useRouter();
  const params = useSearchParams();
  const qc = useQueryClient();
  const { activeProjectId, setActiveProject } = useUIStore();
  const [search, setSearch] = React.useState("");
  const [debounced, setDebounced] = React.useState("");
  const [status, setStatus] = React.useState("all");
  const [createOpen, setCreateOpen] = React.useState(params.get("new") === "1");
  const [deleting, setDeleting] = React.useState<ApplicationListItem | null>(null);
  const [deleteVolumes, setDeleteVolumes] = React.useState(false);

  React.useEffect(() => {
    const t = setTimeout(() => setDebounced(search.trim()), 250);
    return () => clearTimeout(t);
  }, [search]);

  React.useEffect(() => {
    if (params.get("new") === "1") setCreateOpen(true);
  }, [params]);

  const closeCreate = () => {
    setCreateOpen(false);
    if (params.get("new")) router.replace("/applications");
  };

  const { data: projectsData } = useQuery({ queryKey: ["projects"], queryFn: () => apiGet<{ projects: ProjectWithStats[] }>("/projects") });
  const { data, isLoading, error, refetch, isFetching } = useQuery({
    queryKey: ["applications", { project: activeProjectId, status, debounced }],
    queryFn: () =>
      apiGet<{ applications: ApplicationListItem[] }>(
        `/applications${qs({ project_id: activeProjectId ?? "", status: status === "all" ? "" : status, q: debounced })}`,
      ),
  });

  const createMut = useMutation({
    mutationFn: (payload: ApplicationPayload) => apiPost<{ application: { id: string; name: string } }>("/applications", payload),
    onSuccess: (res) => {
      void qc.invalidateQueries({ queryKey: ["applications"] });
      void qc.invalidateQueries({ queryKey: ["projects"] });
      void qc.invalidateQueries({ queryKey: ["dashboard"] });
      toast.success("Application created", { description: "Deploy it when your source is ready." });
      setCreateOpen(false);
      if (params.get("new")) router.replace(`/applications/${res.application.id}`);
      else router.push(`/applications/${res.application.id}`);
    },
  });

  const deleteMut = useMutation({
    mutationFn: ({ id, volumes }: { id: string; volumes: boolean }) => apiDelete(`/applications/${id}${volumes ? "?delete_volumes=true" : ""}`),
    onSuccess: () => {
      toast.success("Application deleted");
      setDeleting(null);
      setDeleteVolumes(false);
      void qc.invalidateQueries({ queryKey: ["applications"] });
      void qc.invalidateQueries({ queryKey: ["dashboard"] });
      void qc.invalidateQueries({ queryKey: ["projects"] });
    },
    onError: (e) => toast.error(errorMessage(e)),
  });

  const deployMut = useMutation({
    mutationFn: (id: string) => apiPost<{ deployment: { id: string } }>(`/applications/${id}/deploy`),
    onSuccess: (res) => {
      toast.success("Deployment queued");
      void qc.invalidateQueries({ queryKey: ["applications"] });
      void qc.invalidateQueries({ queryKey: ["deployments"] });
      router.push(`/deployments?open=${res.deployment.id}`);
    },
    onError: (e) => toast.error(errorMessage(e)),
  });

  const apps = data?.applications ?? [];

  return (
    <div className="lk-enter">
      <PageHeader
        title="Applications"
        description="Deploy and operate web services, APIs and background apps across your worker nodes."
        actions={
          <Button onClick={() => setCreateOpen(true)}>
            <Plus /> New application
          </Button>
        }
      />

      <Card>
        <div className="flex flex-col gap-3 border-b border-border/70 p-4 md:flex-row md:items-center">
          <div className="relative max-w-sm flex-1">
            <Search className="pointer-events-none absolute left-2.5 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" />
            <Input value={search} onChange={(e) => setSearch(e.target.value)} placeholder="Search by name, description or repository…" className="pl-8" />
          </div>
          <div className="flex flex-1 flex-col gap-2 sm:flex-row md:justify-end">
            <Select value={activeProjectId ?? "__all__"} onValueChange={(v) => setActiveProject(v === "__all__" ? null : v)}>
              <SelectTrigger className="w-full sm:w-48">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="__all__">All projects</SelectItem>
                {(projectsData?.projects ?? []).map((p) => (
                  <SelectItem key={p.id} value={p.id}>
                    {p.name}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
            <Select value={status} onValueChange={setStatus}>
              <SelectTrigger className="w-full sm:w-40">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="all">All statuses</SelectItem>
                <SelectItem value="running">Running</SelectItem>
                <SelectItem value="stopped">Stopped</SelectItem>
                <SelectItem value="deploying">Deploying</SelectItem>
                <SelectItem value="degraded">Degraded</SelectItem>
                <SelectItem value="failed">Failed</SelectItem>
                <SelectItem value="created">Not deployed</SelectItem>
              </SelectContent>
            </Select>
            <Button variant="outline" size="icon" onClick={() => void refetch()} aria-label="Refresh" disabled={isFetching}>
              <RefreshCw className={isFetching ? "animate-spin" : ""} />
            </Button>
          </div>
        </div>

        {error ? (
          <div className="p-4">
            <ErrorState error={error} onRetry={() => void refetch()} />
          </div>
        ) : isLoading ? (
          <div className="p-4">
            <TableSkeleton rows={5} cols={5} />
          </div>
        ) : apps.length === 0 ? (
          <EmptyState
            icon={Boxes}
            title={debounced || status !== "all" || activeProjectId ? "No applications match these filters" : "Deploy your first application"}
            description={
              debounced || status !== "all" || activeProjectId
                ? "Try clearing the search or filters."
                : "Connect a Git repository, run a prebuilt Docker image, deploy a Compose stack, or upload a ZIP archive."
            }
            action={
              debounced || status !== "all" || activeProjectId ? (
                <Button variant="outline" onClick={() => { setSearch(""); setStatus("all"); setActiveProject(null); }}>
                  Clear filters
                </Button>
              ) : (
                <Button onClick={() => setCreateOpen(true)}>
                  <Plus /> New application
                </Button>
              )
            }
            className="m-4 border-0"
          />
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full text-left text-[13px]">
              <thead>
                <tr className="border-b border-border/70 text-[11px] uppercase tracking-wider text-muted-foreground">
                  <th className="px-4 py-2.5 font-medium">Application</th>
                  <th className="px-3 py-2.5 font-medium">Status</th>
                  <th className="hidden px-3 py-2.5 font-medium lg:table-cell">Source</th>
                  <th className="hidden px-3 py-2.5 font-medium md:table-cell">Node</th>
                  <th className="hidden px-3 py-2.5 text-center font-medium sm:table-cell">Replicas</th>
                  <th className="hidden px-3 py-2.5 text-center font-medium xl:table-cell">Domains</th>
                  <th className="hidden px-3 py-2.5 font-medium lg:table-cell">Last deploy</th>
                  <th className="px-4 py-2.5 text-right font-medium">Actions</th>
                </tr>
              </thead>
              <tbody>
                {apps.map((a) => (
                  <tr key={a.id} className="border-b border-border/50 transition-colors last:border-0 hover:bg-muted/30">
                    <td className="px-4 py-3">
                      <Link href={`/applications/${a.id}`} className="group flex items-center gap-3">
                        <span className="flex size-8 shrink-0 items-center justify-center rounded-lg border border-border bg-background/60 font-mono text-[11px] font-semibold text-primary">
                          {a.name.slice(0, 2).toUpperCase()}
                        </span>
                        <span className="min-w-0">
                          <span className="block truncate font-medium group-hover:text-primary">{a.name}</span>
                          <span className="mt-0.5 block truncate text-[11.5px] text-muted-foreground">
                            {a.project_name} / {a.environment_name}
                          </span>
                        </span>
                      </Link>
                    </td>
                    <td className="px-3 py-3">
                      <StatusBadge status={a.status} pulse={["deploying", "building"].includes(a.status)} />
                      {a.status_message && ["failed", "degraded"].includes(a.status) ? (
                        <div className="mt-1 max-w-[180px] truncate text-[11px] text-destructive" title={a.status_message}>
                          {a.status_message}
                        </div>
                      ) : null}
                    </td>
                    <td className="hidden max-w-[240px] px-3 py-3 lg:table-cell">
                      <div className="truncate font-mono text-[12px] text-muted-foreground">{sourceLabel(a)}</div>
                      <div className="mt-0.5 flex items-center gap-1.5 text-[11px] text-muted-foreground">
                        <RuntimeIcon runtime={a.runtime} text={a.runtime ?? a.build_method} size={11} />
                        <span className="truncate">
                          {a.build_method === "auto" ? "auto build" : a.build_method}
                          {a.runtime ? ` · ${a.runtime}` : ""}
                        </span>
                      </div>
                    </td>
                    <td className="hidden px-3 py-3 md:table-cell">
                      {a.node_name ? (
                        <Badge variant="outline">{a.node_name}</Badge>
                      ) : (
                        <span className="text-[12px] text-muted-foreground">Auto</span>
                      )}
                    </td>
                    <td className="hidden px-3 py-3 text-center sm:table-cell">
                      <span className="font-mono text-[12px]">{a.replica_count || "—"}</span>
                    </td>
                    <td className="hidden px-3 py-3 text-center xl:table-cell">
                      <span className="font-mono text-[12px]">{a.domain_count || "—"}</span>
                    </td>
                    <td className="hidden px-3 py-3 text-[12.5px] text-muted-foreground lg:table-cell">
                      <RelativeTime value={a.last_deployed_at} />
                    </td>
                    <td className="px-4 py-3 text-right">
                      <DropdownMenu>
                        <DropdownMenuTrigger asChild>
                          <Button variant="ghost" size="icon-sm" aria-label="Application actions">
                            <MoreHorizontal />
                          </Button>
                        </DropdownMenuTrigger>
                        <DropdownMenuContent align="end" className="w-48">
                          <DropdownMenuItem onSelect={() => router.push(`/applications/${a.id}`)}>
                            <ExternalLink /> Open
                          </DropdownMenuItem>
                          <DropdownMenuItem onSelect={() => deployMut.mutate(a.id)}>
                            <Rocket /> Deploy now
                          </DropdownMenuItem>
                          {a.default_url ? (
                            <>
                              <DropdownMenuItem onSelect={() => window.open(a.default_url!, "_blank", "noopener,noreferrer")}>
                                <Globe /> Open default URL
                              </DropdownMenuItem>
                              <DropdownMenuItem
                                onSelect={() => {
                                  void copyText(a.default_url!).then((ok) =>
                                    ok
                                      ? toast.success("Default URL copied", { description: a.default_url! })
                                      : toast.error("Could not access the clipboard"),
                                  );
                                }}
                              >
                                <Copy /> Copy default URL
                              </DropdownMenuItem>
                            </>
                          ) : null}
                          <DropdownMenuItem
                            onSelect={() => {
                              void copyText(a.id).then((ok) => (ok ? toast.success("Application ID copied") : toast.error("Could not access the clipboard")));
                            }}
                          >
                            <Copy /> Copy ID
                          </DropdownMenuItem>
                          <DropdownMenuSeparator />
                          <DropdownMenuItem destructive onSelect={() => setDeleting(a)}>
                            <Trash2 /> Delete
                          </DropdownMenuItem>
                        </DropdownMenuContent>
                      </DropdownMenu>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Card>

      <Dialog open={createOpen} onOpenChange={(o) => (o ? setCreateOpen(true) : closeCreate())}>
        <DialogContent size="xl" className="max-h-[92vh]">
          <DialogHeader>
            <DialogTitle>New application</DialogTitle>
            <DialogDescription>Choose a source, build configuration and resources. You can fine-tune everything later.</DialogDescription>
          </DialogHeader>
          <ApplicationForm
            mode="create"
            defaultProjectId={activeProjectId ?? undefined}
            onCancel={closeCreate}
            submitting={createMut.isPending}
            onSubmit={async (payload) => {
              await createMut.mutateAsync(payload);
            }}
          />
        </DialogContent>
      </Dialog>

      <ConfirmDialog
        open={!!deleting}
        onOpenChange={(o) => {
          if (!o) {
            setDeleting(null);
            setDeleteVolumes(false);
          }
        }}
        title={deleting ? `Delete ${deleting.name}?` : "Delete application?"}
        description="The application's containers are stopped and removed from its node, and its configuration is deleted. This cannot be undone."
        confirmLabel="Delete application"
        destructive
        loading={deleteMut.isPending}
        onConfirm={() => deleting && deleteMut.mutate({ id: deleting.id, volumes: deleteVolumes })}
      >
        <label className="flex items-start gap-2.5 rounded-lg border border-border bg-background/40 px-3 py-2.5 text-[13px]">
          <Checkbox checked={deleteVolumes} onCheckedChange={(c) => setDeleteVolumes(c === true)} className="mt-0.5" />
          <span>
            <span className="font-medium">Also permanently delete persistent volume data</span>
            <span className="mt-0.5 block text-[12px] text-muted-foreground">By default volumes are kept on the node so nothing is destroyed silently.</span>
          </span>
        </label>
      </ConfirmDialog>
    </div>
  );
}

export default function ApplicationsPage() {
  return (
    <React.Suspense fallback={null}>
      <ApplicationsContent />
    </React.Suspense>
  );
}

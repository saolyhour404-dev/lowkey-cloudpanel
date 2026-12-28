"use client";

import * as React from "react";
import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Database, MoreHorizontal, Plus, RefreshCw, Search, Trash2, ExternalLink } from "lucide-react";
import { toast } from "sonner";
import {
  Alert,
  AlertDescription,
  AlertTitle,
  Badge,
  Button,
  Card,
  Checkbox,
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
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  Switch,
  formatMB,
} from "@lowkey/ui";
import type { DatabaseInstance, DatabaseTypeInfo, NodeListItem, ProjectWithStats } from "@lowkey/types";
import { ConfirmDialog, EmptyState, ErrorState, FormError, PageHeader, StatusBadge, TableSkeleton } from "@/components/shared";
import { apiDelete, apiGet, apiPost, errorMessage } from "@/lib/api";
import { dbTypeLabel } from "@/lib/format";

const DB_ICON_COLORS: Record<string, string> = {
  postgres: "bg-info/12 text-info",
  mysql: "bg-warning/12 text-warning",
  mariadb: "bg-warning/12 text-warning",
  mongo: "bg-success/12 text-success",
  redis: "bg-destructive/12 text-destructive",
};

export function CreateDatabaseDialog({ open, onOpenChange, defaultProjectId }: { open: boolean; onOpenChange: (o: boolean) => void; defaultProjectId?: string }) {
  const router = useRouter();
  const qc = useQueryClient();
  const [form, setForm] = React.useState({ project_id: "", name: "", type: "postgres", version: "", node_id: "", cpu_limit: "0.5", memory_limit_mb: "512", storage_mb: "5120", external_access: false });
  const [error, setError] = React.useState<unknown>(null);

  const { data: typesData } = useQuery({ queryKey: ["databases", "types"], queryFn: () => apiGet<{ types: DatabaseTypeInfo[] }>("/databases/types"), enabled: open, staleTime: 5 * 60_000 });
  const { data: projectsData } = useQuery({ queryKey: ["projects"], queryFn: () => apiGet<{ projects: ProjectWithStats[] }>("/projects"), enabled: open });
  const { data: nodesData } = useQuery({ queryKey: ["nodes"], queryFn: () => apiGet<{ nodes: NodeListItem[] }>("/nodes"), enabled: open });

  React.useEffect(() => {
    if (open) {
      const types = typesData?.types ?? [];
      const def = types.find((t) => t.type === "postgres") ?? types[0];
      setForm({
        project_id: defaultProjectId ?? projectsData?.projects[0]?.id ?? "",
        name: "",
        type: def?.type ?? "postgres",
        version: def?.default_version ?? "",
        node_id: "",
        cpu_limit: "0.5",
        memory_limit_mb: "512",
        storage_mb: "5120",
        external_access: false,
      });
      setError(null);
    }
  }, [open, defaultProjectId, typesData, projectsData]);

  const types = typesData?.types ?? [];
  const activeType = types.find((t) => t.type === form.type);
  const set = <K extends keyof typeof form>(k: K, v: (typeof form)[K]) => setForm((s) => ({ ...s, [k]: v }));

  const mut = useMutation({
    mutationFn: () =>
      apiPost<{ database: DatabaseInstance }>("/databases", {
        project_id: form.project_id,
        name: form.name.trim(),
        type: form.type,
        version: form.version || activeType?.default_version || "",
        node_id: form.node_id,
        cpu_limit: Number(form.cpu_limit),
        memory_limit_mb: Number(form.memory_limit_mb),
        storage_mb: Number(form.storage_mb),
        external_access: form.external_access,
      }),
    onSuccess: (res) => {
      toast.success("Database provisioning started", { description: "The node is pulling the image and initializing storage." });
      void qc.invalidateQueries({ queryKey: ["databases"] });
      onOpenChange(false);
      router.push(`/databases/${res.database.id}`);
    },
    onError: (e) => setError(e),
  });
  const serverFields = error instanceof Error && "fields" in error ? ((error as { fields?: Record<string, string> }).fields ?? {}) : {};
  const nodes = (nodesData?.nodes ?? []).filter((n) => n.status !== "disabled");

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent size="lg" className="max-h-[92vh]">
        <DialogHeader>
          <DialogTitle>Create managed database</DialogTitle>
          <DialogDescription>Databases run as containers on a worker node with persistent host storage, generated credentials and internal-only networking by default.</DialogDescription>
        </DialogHeader>
        <form
          className="space-y-4"
          onSubmit={(e) => {
            e.preventDefault();
            setError(null);
            if (!form.project_id) return setError(new Error("Choose a project."));
            mut.mutate();
          }}
        >
          {error ? <FormError error={error} /> : null}
          <div className="grid gap-2.5 sm:grid-cols-5">
            {types.map((t) => (
              <button
                key={t.type}
                type="button"
                onClick={() => setForm((s) => ({ ...s, type: t.type, version: t.default_version, memory_limit_mb: String(Math.max(Number(s.memory_limit_mb) || 0, t.min_memory_mb || 64)) }))}
                className={`rounded-lg border px-2.5 py-2.5 text-left transition-colors ${form.type === t.type ? "border-primary/60 bg-primary/8" : "border-border hover:bg-accent/60"}`}
              >
                <div className="flex items-center gap-2">
                  <span className={`flex size-6 items-center justify-center rounded-md ${DB_ICON_COLORS[t.type] ?? "bg-muted"}`}>
                    <Database className="size-3.5" />
                  </span>
                  <span className="text-[12.5px] font-semibold">{t.label}</span>
                </div>
                <div className="mt-1.5 text-[11px] text-muted-foreground">v{t.default_version}</div>
              </button>
            ))}
          </div>
          {activeType ? <p className="text-[12.5px] text-muted-foreground">{activeType.description}</p> : null}
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label="Project" error={serverFields.project_id} required>
              <Select value={form.project_id || undefined} onValueChange={(v) => set("project_id", v)}>
                <SelectTrigger>
                  <SelectValue placeholder="Select a project" />
                </SelectTrigger>
                <SelectContent>
                  {(projectsData?.projects ?? []).map((p) => (
                    <SelectItem key={p.id} value={p.id}>
                      {p.name}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </Field>
            <Field label="Instance name" htmlFor="db-name" error={serverFields.name} required hint="A safe database and user name are derived automatically.">
              <Input id="db-name" value={form.name} onChange={(e) => set("name", e.target.value)} placeholder="e.g. Main DB" />
            </Field>
            <Field label="Engine version" error={serverFields.type}>
              <Select value={form.version || activeType?.default_version || undefined} onValueChange={(v) => set("version", v)}>
                <SelectTrigger>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {(activeType?.versions ?? []).map((v) => (
                    <SelectItem key={v} value={v}>
                      {activeType?.label} {v}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </Field>
            <Field label="Target node" error={serverFields.node_id} hint="Automatic uses the intelligent scheduler (capacity, health, labels).">
              <Select value={form.node_id || "__auto__"} onValueChange={(v) => set("node_id", v === "__auto__" ? "" : v)}>
                <SelectTrigger>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="__auto__">Automatic (scheduler)</SelectItem>
                  {nodes.map((n) => (
                    <SelectItem key={n.id} value={n.id}>
                      {n.name} · {n.status}
                      {n.location ? ` · ${n.location}` : ""}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </Field>
            <Field label="CPU limit (cores)" htmlFor="db-cpu" error={serverFields.cpu_limit}>
              <Input id="db-cpu" type="number" step="0.05" min={0.05} value={form.cpu_limit} onChange={(e) => set("cpu_limit", e.target.value)} />
            </Field>
            <Field
              label="Memory limit (MB)"
              htmlFor="db-mem"
              error={serverFields.memory_limit_mb}
              hint={activeType ? `Minimum ${activeType.min_memory_mb ?? 64} MB for ${activeType.label} (MySQL 8.4 and MongoDB need at least 512 MB).` : undefined}
            >
              <Input id="db-mem" type="number" step="64" min={activeType?.min_memory_mb ?? 64} value={form.memory_limit_mb} onChange={(e) => set("memory_limit_mb", e.target.value)} />
            </Field>
            <Field label="Storage reservation (MB)" htmlFor="db-storage" error={serverFields.storage_mb} hint="Used for scheduling capacity. Data lives on the node's disk.">
              <Input id="db-storage" type="number" step="512" min={128} value={form.storage_mb} onChange={(e) => set("storage_mb", e.target.value)} />
            </Field>
            <div className="flex items-end">
              <label className="flex h-9 w-full items-center justify-between gap-2 rounded-lg border border-input bg-background/60 px-3 text-[13px]">
                <span>External access</span>
                <Switch checked={form.external_access} onCheckedChange={(c) => set("external_access", c)} />
              </label>
            </div>
          </div>
          {form.external_access ? (
            <Alert variant="warning">
              <div>
                <AlertTitle>External access publishes the database port</AlertTitle>
                <AlertDescription>
                  The container port is published on the node&apos;s public interface with a random high port. Make sure the node firewall only allows trusted sources before relying on it. Leave this off to keep the database reachable only from containers on lowkey-net.
                </AlertDescription>
              </div>
            </Alert>
          ) : null}
          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
              Cancel
            </Button>
            <Button type="submit" loading={mut.isPending} disabled={!form.name.trim()}>
              <Database /> Provision database
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function DatabasesContent() {
  const params = useSearchParams();
  const router = useRouter();
  const qc = useQueryClient();
  const [createOpen, setCreateOpen] = React.useState(params.get("new") === "1");
  const [search, setSearch] = React.useState("");
  const [deleting, setDeleting] = React.useState<DatabaseInstance | null>(null);
  const [deleteData, setDeleteData] = React.useState(false);

  React.useEffect(() => {
    if (params.get("new") === "1") setCreateOpen(true);
  }, [params]);
  const closeCreate = (o: boolean) => {
    setCreateOpen(o);
    if (!o && params.get("new")) router.replace("/databases");
  };

  const { data, isLoading, error, refetch, isFetching } = useQuery({
    queryKey: ["databases"],
    queryFn: () => apiGet<{ databases: DatabaseInstance[] }>("/databases"),
    refetchInterval: (query) => {
      const dbs = (query.state.data as { databases?: DatabaseInstance[] } | undefined)?.databases ?? [];
      return dbs.some((d) => d.status === "creating") ? 3000 : 15_000;
    },
  });
  const deleteMut = useMutation({
    mutationFn: (db: DatabaseInstance) => apiDelete(`/databases/${db.id}${deleteData ? `?delete_volume=true&confirm=${encodeURIComponent(db.name)}` : ""}`),
    onSuccess: () => {
      toast.success("Database removed");
      setDeleting(null);
      setDeleteData(false);
      void qc.invalidateQueries({ queryKey: ["databases"] });
    },
    onError: (e) => {
      toast.error(errorMessage(e));
      setDeleting(null);
    },
  });

  const q = search.trim().toLowerCase();
  const dbs = (data?.databases ?? []).filter((d) => !q || `${d.name} ${d.type} ${d.project_name ?? ""}`.toLowerCase().includes(q));

  return (
    <div className="lk-enter">
      <PageHeader
        title="Databases"
        description="Managed PostgreSQL, MySQL, MariaDB, MongoDB and Redis instances on your worker nodes with persistent storage, credentials and backups."
        actions={
          <Button onClick={() => setCreateOpen(true)}>
            <Plus /> Create database
          </Button>
        }
      />

      <Card>
        <div className="flex flex-col gap-3 border-b border-border/70 p-4 sm:flex-row sm:items-center">
          <div className="relative max-w-sm flex-1">
            <Search className="pointer-events-none absolute left-2.5 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" />
            <Input value={search} onChange={(e) => setSearch(e.target.value)} placeholder="Search databases…" className="pl-8" />
          </div>
          <span className="text-[12px] text-muted-foreground sm:ml-auto">{dbs.length} database{dbs.length === 1 ? "" : "s"}</span>
          <Button variant="outline" size="sm" onClick={() => void refetch()} loading={isFetching}>
            <RefreshCw /> Refresh
          </Button>
        </div>
        {error ? (
          <div className="p-4">
            <ErrorState error={error} onRetry={() => void refetch()} />
          </div>
        ) : isLoading ? (
          <div className="p-4">
            <TableSkeleton rows={4} cols={5} />
          </div>
        ) : dbs.length === 0 ? (
          <EmptyState
            icon={Database}
            title="No managed databases yet"
            description="Provision a database on any worker node. Credentials are generated automatically, encrypted at rest and never exposed publicly unless you opt in."
            action={
              <Button onClick={() => setCreateOpen(true)}>
                <Plus /> Create database
              </Button>
            }
            className="m-4 border-0"
          />
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full text-left text-[13px]">
              <thead>
                <tr className="border-b border-border/70 text-[11px] uppercase tracking-wider text-muted-foreground">
                  <th className="px-4 py-2.5 font-medium">Database</th>
                  <th className="hidden px-3 py-2.5 font-medium lg:table-cell">Project</th>
                  <th className="hidden px-3 py-2.5 font-medium md:table-cell">Node</th>
                  <th className="hidden px-3 py-2.5 font-medium xl:table-cell">Resources</th>
                  <th className="px-3 py-2.5 font-medium">Access</th>
                  <th className="px-3 py-2.5 font-medium">Status</th>
                  <th className="px-4 py-2.5 text-right font-medium">Actions</th>
                </tr>
              </thead>
              <tbody>
                {dbs.map((d) => (
                  <tr key={d.id} className="border-b border-border/50 last:border-0 hover:bg-muted/30">
                    <td className="px-4 py-3">
                      <Link href={`/databases/${d.id}`} className="flex items-center gap-3">
                        <span className={`flex size-8 shrink-0 items-center justify-center rounded-lg ${DB_ICON_COLORS[d.type] ?? "bg-muted"}`}>
                          <Database className="size-4" />
                        </span>
                        <span className="min-w-0">
                          <span className="block truncate font-medium hover:text-primary">{d.name}</span>
                          <span className="mt-0.5 block truncate text-[11.5px] text-muted-foreground">
                            {dbTypeLabel(d.type)} {d.version} · {d.internal_port ? `:${d.internal_port}` : "provisioning"}
                          </span>
                        </span>
                      </Link>
                    </td>
                    <td className="hidden px-3 py-3 text-muted-foreground lg:table-cell">{d.project_name ?? "—"}</td>
                    <td className="hidden px-3 py-3 md:table-cell">{d.node_name ? <Badge variant="outline">{d.node_name}</Badge> : "—"}</td>
                    <td className="hidden px-3 py-3 xl:table-cell">
                      <span className="font-mono text-[11.5px] text-muted-foreground">
                        {d.cpu_limit} CPU · {formatMB(d.memory_limit_mb)} · {formatMB(d.storage_mb)}
                      </span>
                    </td>
                    <td className="px-3 py-3">
                      {d.external_access ? (
                        <Badge variant="warning">
                          <ExternalLink /> External :{d.external_port ?? "?"}
                        </Badge>
                      ) : (
                        <Badge variant="success">Internal only</Badge>
                      )}
                    </td>
                    <td className="px-3 py-3">
                      <StatusBadge status={d.status} pulse={d.status === "creating"} />
                      {d.status_message && d.status === "failed" ? <div className="mt-1 max-w-[200px] truncate text-[11px] text-destructive">{d.status_message}</div> : null}
                    </td>
                    <td className="px-4 py-3 text-right">
                      <DropdownMenu>
                        <DropdownMenuTrigger asChild>
                          <Button variant="ghost" size="icon-sm" aria-label="Database actions">
                            <MoreHorizontal />
                          </Button>
                        </DropdownMenuTrigger>
                        <DropdownMenuContent align="end" className="w-44">
                          <DropdownMenuItem onSelect={() => router.push(`/databases/${d.id}`)}>Open</DropdownMenuItem>
                          <DropdownMenuSeparator />
                          <DropdownMenuItem destructive onSelect={() => { setDeleteData(false); setDeleting(d); }}>
                            <Trash2 /> Delete…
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

      <CreateDatabaseDialog open={createOpen} onOpenChange={closeCreate} />
      <ConfirmDialog
        open={!!deleting}
        onOpenChange={(o) => {
          if (!o) {
            setDeleting(null);
            setDeleteData(false);
          }
        }}
        title={`Delete database ${deleting?.name ?? ""}?`}
        description="The database container is stopped and removed. Without the option below, the data directory stays on the node so nothing is destroyed silently."
        confirmLabel={deleteData ? "Delete database & data" : "Delete database"}
        destructive
        loading={deleteMut.isPending}
        onConfirm={() => deleting && deleteMut.mutate(deleting)}
      >
        <label className="flex items-start gap-2.5 rounded-lg border border-destructive/30 bg-destructive/5 px-3 py-2.5 text-[13px]">
          <Checkbox checked={deleteData} onCheckedChange={(c) => setDeleteData(c === true)} className="mt-0.5" />
          <span>
            <span className="font-medium">Also permanently delete the database data directory</span>
            <span className="mt-0.5 block text-[12px] text-muted-foreground">This cannot be undone. The node must be online.</span>
          </span>
        </label>
      </ConfirmDialog>
    </div>
  );
}

export default function DatabasesPage() {
  return (
    <React.Suspense fallback={null}>
      <DatabasesContent />
    </React.Suspense>
  );
}

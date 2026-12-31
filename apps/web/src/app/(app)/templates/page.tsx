"use client";

import * as React from "react";
import { useRouter } from "next/navigation";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  Activity,
  BarChart3,
  Database,
  ExternalLink,
  FlaskConical,
  GitBranch,
  KeyRound,
  Layers,
  LayoutTemplate,
  Music,
  Newspaper,
  PenTool,
  Rocket,
  Search,
  Workflow,
  type LucideIcon,
} from "lucide-react";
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
  Switch,
  cn,
  formatMB,
} from "@lowkey/ui";
import type { Node, ProjectWithStats, RuntimeInfo, TemplateInfo } from "@lowkey/types";
import { EmptyState, ErrorState, FormError, LoadingState, PageHeader } from "@/components/shared";
import { RuntimeIcon } from "@/components/runtime-icon";
import { apiGet, apiPost, errorMessage } from "@/lib/api";

const ICONS: Record<string, LucideIcon> = {
  Workflow,
  Activity,
  ChartLine: BarChart3,
  KeyRound,
  GitBranch,
  Newspaper,
  BarChart3,
  PenTool,
  Layers,
  FlaskConical,
  Database,
  Music,
};

interface TemplateCatalogResponse {
  templates: TemplateInfo[];
  runtimes: RuntimeInfo[];
  build_methods: { key: string; label: string; description: string }[];
}

function DeployTemplateDialog({ template, open, onOpenChange }: { template: TemplateInfo | null; open: boolean; onOpenChange: (o: boolean) => void }) {
  const router = useRouter();
  const qc = useQueryClient();
  const [projectId, setProjectId] = React.useState("");
  const [nodeId, setNodeId] = React.useState("");
  const [name, setName] = React.useState("");
  const [deploy, setDeploy] = React.useState(true);
  const [formError, setFormError] = React.useState<unknown>(null);

  const { data: projectsData } = useQuery({ queryKey: ["projects"], queryFn: () => apiGet<{ projects: ProjectWithStats[] }>("/projects"), enabled: open });
  const { data: nodesData } = useQuery({ queryKey: ["nodes"], queryFn: () => apiGet<{ nodes: Node[] }>("/nodes"), enabled: open });

  React.useEffect(() => {
    if (open && template) {
      setProjectId(projectsData?.projects[0]?.id ?? "");
      setNodeId("");
      setName(template.name);
      setDeploy(true);
      setFormError(null);
    }
  }, [open, template, projectsData]);

  const mut = useMutation({
    mutationFn: () => apiPost<{ application: { id: string; name: string }; deployment?: { id: string }; deploy_error?: string }>(`/templates/${template?.key}/deploy`, { project_id: projectId, name: name.trim(), node_id: nodeId, deploy }),
    onSuccess: (res) => {
      void qc.invalidateQueries({ queryKey: ["applications"] });
      void qc.invalidateQueries({ queryKey: ["projects"] });
      void qc.invalidateQueries({ queryKey: ["deployments"] });
      if (res.deploy_error) toast.warning("Application created, deployment not started", { description: res.deploy_error });
      else toast.success(`${res.application.name} created`, { description: deploy ? "The first deployment is running." : "Deploy it whenever you are ready." });
      onOpenChange(false);
      router.push(`/applications/${res.application.id}`);
    },
    onError: (e) => setFormError(e),
  });

  if (!template) return null;
  const nodes = (nodesData?.nodes ?? []).filter((n) => n.status !== "disabled");

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Deploy {template.name}</DialogTitle>
          <DialogDescription>{template.description}</DialogDescription>
        </DialogHeader>
        <form
          className="space-y-4"
          onSubmit={(e) => {
            e.preventDefault();
            setFormError(null);
            if (!projectId) return setFormError(new Error("Choose a project."));
            mut.mutate();
          }}
        >
          {formError ? <FormError error={formError} /> : null}
          <Field label="Project" required>
            <Select value={projectId || undefined} onValueChange={setProjectId}>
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
          <Field label="Application name" htmlFor="tpl-name" required>
            <Input id="tpl-name" value={name} onChange={(e) => setName(e.target.value)} />
          </Field>
          <Field label="Target node" hint={template.volume_mount ? "This template uses a persistent volume, so it is pinned to the selected node." : "Automatic lets the scheduler choose the node with the most free resources."}>
            <Select value={nodeId || "__auto__"} onValueChange={(v) => setNodeId(v === "__auto__" ? "" : v)}>
              <SelectTrigger>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="__auto__">Automatic (intelligent scheduler)</SelectItem>
                {nodes.map((n) => (
                  <SelectItem key={n.id} value={n.id} disabled={n.status === "online" ? false : !n.connected}>
                    {n.name} · {n.status}
                    {n.location ? ` · ${n.location}` : ""}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </Field>
          <label className="flex items-center justify-between rounded-lg border border-border bg-background/40 px-3 py-2.5 text-[13px]">
            <span>
              <span className="font-medium">Deploy immediately</span>
              <span className="ml-2 text-[12px] text-muted-foreground">Pull and start the app right away.</span>
            </span>
            <Switch checked={deploy} onCheckedChange={setDeploy} />
          </label>
          <div className="rounded-lg border border-border/70 bg-background/40 px-3 py-2.5 text-[12px] text-muted-foreground">
            Port <span className="font-mono text-foreground">{template.port}</span> · source{" "}
            <span className="font-mono text-foreground">{template.source_type === "image" ? `${template.docker_image}:${template.docker_tag}` : template.repo_url?.replace("https://github.com/", "github:")}</span>
            {template.volume_mount ? (
              <>
                {" "}
                · volume <span className="font-mono text-foreground">{template.volume_mount}</span>
              </>
            ) : null}
            {template.secret_env?.length ? (
              <div className="mt-1.5">
                Auto-generates secret <span className="font-mono text-foreground">{template.secret_env.join(", ")}</span> — connection details appear on the app page.
              </div>
            ) : null}
            {template.homepage ? (
              <div className="mt-1.5">
                <a href={template.homepage} target="_blank" rel="noreferrer noopener" className="inline-flex items-center gap-1 text-primary hover:underline">
                  Project page <ExternalLink className="size-3" />
                </a>
              </div>
            ) : null}
          </div>
          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
              Cancel
            </Button>
            <Button type="submit" loading={mut.isPending} disabled={!name.trim()}>
              <Rocket /> {deploy ? "Deploy template" : "Create application"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

export default function TemplatesPage() {
  const [search, setSearch] = React.useState("");
  const [category, setCategory] = React.useState("All");
  const [selected, setSelected] = React.useState<TemplateInfo | null>(null);

  const { data, isLoading, error, refetch } = useQuery({ queryKey: ["templates"], queryFn: () => apiGet<TemplateCatalogResponse>("/templates"), staleTime: 5 * 60_000 });
  const templates = data?.templates ?? [];
  const categories = ["All", ...Array.from(new Set(templates.map((t) => t.category)))];
  const q = search.trim().toLowerCase();
  const filtered = templates.filter((t) => (category === "All" || t.category === category) && (!q || `${t.name} ${t.description} ${t.tags.join(" ")} ${t.category}`.toLowerCase().includes(q)));

  return (
    <div className="lk-enter">
      <PageHeader title="Templates" description="Deploy popular self-hosted services and starter applications in one click. Templates create a preconfigured application that you can customize afterwards." />

      {error ? (
        <ErrorState error={error} onRetry={() => void refetch()} />
      ) : isLoading ? (
        <LoadingState label="Loading template catalog…" />
      ) : (
        <>
          <div className="mb-5 flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
            <div className="relative max-w-sm flex-1">
              <Search className="pointer-events-none absolute left-2.5 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" />
              <Input value={search} onChange={(e) => setSearch(e.target.value)} placeholder="Search templates…" className="pl-8" />
            </div>
            <div className="flex flex-wrap gap-1.5">
              {categories.map((c) => (
                <button
                  key={c}
                  type="button"
                  onClick={() => setCategory(c)}
                  className={cn("rounded-lg border px-3 py-1.5 text-[12.5px] font-medium transition-colors", category === c ? "border-primary/50 bg-primary/12 text-primary" : "border-border text-muted-foreground hover:bg-accent hover:text-foreground")}
                >
                  {c}
                </button>
              ))}
            </div>
          </div>

          {filtered.length === 0 ? (
            <EmptyState icon={LayoutTemplate} title="No templates match your search" description="Try another keyword or category." action={<Button variant="outline" onClick={() => { setSearch(""); setCategory("All"); }}>Clear filters</Button>} />
          ) : (
            <div className="lk-stagger grid gap-4 sm:grid-cols-2 xl:grid-cols-3">
              {filtered.map((t) => {
                const Icon = ICONS[t.icon] ?? LayoutTemplate;
                return (
                  <Card key={t.key} className="group flex flex-col p-5 transition-colors hover:border-primary/40">
                    <div className="flex items-start gap-3.5">
                      <span className="flex size-10 shrink-0 items-center justify-center rounded-xl border border-border bg-background/60 text-primary shadow-xs">
                        <Icon className="size-5" />
                      </span>
                      <div className="min-w-0 flex-1">
                        <div className="flex items-center justify-between gap-2">
                          {t.homepage ? (
                            <a href={t.homepage} target="_blank" rel="noreferrer noopener" className="inline-flex min-w-0 items-center gap-1 truncate text-[14.5px] font-semibold tracking-tight hover:text-primary">
                              <span className="truncate">{t.name}</span>
                              <ExternalLink className="size-3 shrink-0 opacity-60" />
                            </a>
                          ) : (
                            <h3 className="truncate text-[14.5px] font-semibold tracking-tight">{t.name}</h3>
                          )}
                          <Badge variant="outline">{t.category}</Badge>
                        </div>
                        <p className="mt-1.5 line-clamp-2 min-h-[38px] text-[12.5px] leading-relaxed text-muted-foreground">{t.description}</p>
                      </div>
                    </div>
                    <div className="mt-4 flex flex-wrap items-center gap-1.5">
                      <Badge variant="secondary">: {t.port}</Badge>
                      <Badge variant="outline">{t.source_type === "image" ? `${t.docker_image?.split("/").pop()}:${t.docker_tag}` : "Git + buildpack"}</Badge>
                      {t.volume_mount ? <Badge variant="outline">persistent volume</Badge> : null}
                      {t.secret_env?.length ? <Badge variant="outline">auto password</Badge> : null}
                      {t.runtime ? (
                        <Badge variant="outline" className="gap-1.5">
                          <RuntimeIcon runtime={t.runtime} size={10} />
                          {t.runtime} {t.runtime_version}
                        </Badge>
                      ) : null}
                    </div>
                    <div className="mt-4 flex items-center justify-between border-t border-border/60 pt-4">
                      <div className="flex flex-wrap gap-1">
                        {t.tags.slice(0, 3).map((tag) => (
                          <span key={tag} className="text-[11px] text-muted-foreground">
                            #{tag}
                          </span>
                        ))}
                      </div>
                      <Button size="sm" onClick={() => setSelected(t)}>
                        <Rocket /> Deploy
                      </Button>
                    </div>
                  </Card>
                );
              })}
            </div>
          )}

          <div className="mt-10">
            <h2 className="text-[15px] font-semibold tracking-tight">Supported runtimes</h2>
            <p className="mt-1 text-[13px] text-muted-foreground">The L0wkey buildpack generates multi-stage Dockerfiles for these runtimes when a repository has no Dockerfile. Versions are configurable per application.</p>
            <Card className="mt-4 overflow-hidden">
              <div className="overflow-x-auto">
                <table className="w-full text-left text-[13px]">
                  <thead>
                    <tr className="border-b border-border/70 text-[11px] uppercase tracking-wider text-muted-foreground">
                      <th className="px-4 py-2.5 font-medium">Runtime</th>
                      <th className="px-3 py-2.5 font-medium">Default version</th>
                      <th className="px-3 py-2.5 font-medium">Available versions</th>
                      <th className="hidden px-4 py-2.5 font-medium lg:table-cell">Detected from</th>
                    </tr>
                  </thead>
                  <tbody>
                    {(data?.runtimes ?? []).map((r) => (
                      <tr key={r.key} className="border-b border-border/50 last:border-0">
                        <td className="px-4 py-2.5 font-medium">
                          <span className="flex items-center gap-2">
                            <RuntimeIcon runtime={r.key} size={14} />
                            {r.label}
                          </span>
                        </td>
                        <td className="px-3 py-2.5 font-mono text-[12px]">{r.default_version || "—"}</td>
                        <td className="px-3 py-2.5">
                          <div className="flex flex-wrap gap-1">
                            {r.versions.length === 0 ? (
                              <span className="text-muted-foreground">—</span>
                            ) : (
                              r.versions.map((v) => (
                                <Badge key={v} variant="outline" className="font-mono">
                                  {v}
                                </Badge>
                              ))
                            )}
                          </div>
                        </td>
                        <td className="hidden px-4 py-2.5 font-mono text-[11.5px] text-muted-foreground lg:table-cell">{r.detection_files.join(", ")}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </Card>
          </div>
        </>
      )}

      <DeployTemplateDialog template={selected} open={!!selected} onOpenChange={(o) => !o && setSelected(null)} />
    </div>
  );
}

export { Database, formatMB, errorMessage };

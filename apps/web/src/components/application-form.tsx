"use client";

import * as React from "react";
import { useQuery } from "@tanstack/react-query";
import { Controller, useForm } from "react-hook-form";
import { zodResolver } from "@hookform/resolvers/zod";
import { z } from "zod";
import { Check, ChevronDown, GitBranch, Info, Layers, Puzzle } from "lucide-react";
import {
  Alert,
  AlertDescription,
  AlertTitle,
  Button,
  Checkbox,
  Field,
  Input,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  Textarea,
  cn,
} from "@lowkey/ui";
import type { Application, BuildMethod, Environment, ExtensionInfo, ProjectWithStats, Registry, RuntimeInfo, SourceType } from "@lowkey/types";
import { ExtensionPaths } from "@/components/extension-paths";
import { RuntimeIcon } from "@/components/runtime-icon";
import { FormError } from "@/components/shared";
import { ApiError, apiGet, qs } from "@/lib/api";

export interface ApplicationPayload {
  project_id?: string;
  environment_id?: string;
  name: string;
  description: string;
  node_id: string;
  node_selector: Record<string, string>;
  location_preference: string;
  build_method: BuildMethod;
  source_type: SourceType;
  repo_url: string;
  repo_branch: string;
  github_repo: string;
  docker_image: string;
  docker_tag: string;
  dockerfile_path: string;
  base_directory: string;
  build_command: string;
  start_command: string;
  install_command: string;
  publish_directory: string;
  runtime: string;
  runtime_version: string;
  port: number;
  health_check_path: string;
  replicas: number;
  cpu_limit: number;
  memory_limit_mb: number;
  pids_limit: number;
  run_as_user: string;
  restart_policy: "no" | "always" | "on-failure" | "unless-stopped";
  auto_deploy: boolean;
  compose_file: string;
  compose_content: string;
  build_args: Record<string, string>;
  extensions: string[];
  registry_id: string;
}

const schema = z
  .object({
    project_id: z.string().optional(),
    environment_id: z.string().optional(),
    name: z.string().trim().min(1, "Name is required.").max(80, "Name must be 80 characters or fewer."),
    description: z.string().max(500, "Description must be 500 characters or fewer.").optional(),
    node_id: z.string().optional(),
    location_preference: z.string().optional(),
    source_type: z.enum(["git", "image", "compose", "upload", "cli", "template"]),
    build_method: z.enum(["auto", "dockerfile", "compose", "railpack", "nixpacks", "image", "buildpack"]),
    repo_url: z.string().optional(),
    repo_branch: z.string().optional(),
    github_repo: z.string().optional(),
    docker_image: z.string().optional(),
    docker_tag: z.string().optional(),
    dockerfile_path: z.string().optional(),
    base_directory: z.string().optional(),
    build_command: z.string().optional(),
    start_command: z.string().optional(),
    install_command: z.string().optional(),
    publish_directory: z.string().optional(),
    runtime: z.string().optional(),
    runtime_version: z.string().optional(),
    port: z.coerce.number().int("Port must be a whole number.").min(1, "Port must be between 1 and 65535.").max(65535, "Port must be between 1 and 65535."),
    health_check_path: z.string().optional(),
    replicas: z.coerce.number().int().min(1, "At least 1 replica.").max(20, "At most 20 replicas."),
    cpu_limit: z.coerce.number().min(0.05, "Minimum 0.05 CPU.").max(64, "Maximum 64 CPU."),
    memory_limit_mb: z.coerce.number().int().min(32, "Minimum 32 MB.").max(262144, "Maximum 262144 MB."),
    pids_limit: z.coerce.number().int().min(16).max(65536),
    run_as_user: z.string().optional(),
    restart_policy: z.enum(["no", "always", "on-failure", "unless-stopped"]),
    auto_deploy: z.boolean(),
    compose_file: z.string().optional(),
    compose_content: z.string().optional(),
    build_args_text: z.string().optional(),
    extensions: z.array(z.string()),
    registry_id: z.string().optional(),
  })
  .superRefine((v, ctx) => {
    if ((v.source_type === "git" || v.source_type === "compose") && !v.compose_content) {
      if (!v.repo_url || !/^https:\/\/[^\s]+$/.test(v.repo_url)) {
        ctx.addIssue({ code: "custom", path: ["repo_url"], message: "Enter a valid HTTPS Git repository URL." });
      }
    }
    if (v.source_type === "image" && !v.docker_image) {
      ctx.addIssue({ code: "custom", path: ["docker_image"], message: "Docker image is required." });
    }
    if (v.source_type === "compose" && !v.compose_content && !v.compose_file) {
      ctx.addIssue({ code: "custom", path: ["compose_file"], message: "Compose file path is required." });
    }
  });

type FormInput = z.input<typeof schema>;
type FormOutput = z.output<typeof schema>;

export function applicationToPayload(app: Application): ApplicationPayload {
  return {
    project_id: app.project_id,
    environment_id: app.environment_id,
    name: app.name,
    description: app.description,
    node_id: app.node_id ?? "",
    node_selector: app.node_selector ?? {},
    location_preference: app.location_preference,
    build_method: app.build_method,
    source_type: app.source_type,
    repo_url: app.repo_url ?? "",
    repo_branch: app.repo_branch,
    github_repo: app.github_repo ?? "",
    docker_image: app.docker_image ?? "",
    docker_tag: app.docker_tag,
    dockerfile_path: app.dockerfile_path,
    base_directory: app.base_directory,
    build_command: app.build_command ?? "",
    start_command: app.start_command ?? "",
    install_command: app.install_command ?? "",
    publish_directory: app.publish_directory ?? "",
    runtime: app.runtime ?? "",
    runtime_version: app.runtime_version ?? "",
    port: app.port,
    health_check_path: app.health_check_path,
    replicas: app.replicas,
    cpu_limit: app.cpu_limit,
    memory_limit_mb: app.memory_limit_mb,
    pids_limit: app.pids_limit,
    run_as_user: app.run_as_user,
    restart_policy: (app.restart_policy as ApplicationPayload["restart_policy"]) || "unless-stopped",
    auto_deploy: app.auto_deploy,
    compose_file: app.compose_file,
    compose_content: app.compose_content ?? "",
    build_args: app.build_args ?? {},
    extensions: app.extensions ?? [],
    registry_id: app.registry_id ?? "",
  };
}

function defaultValues(initial: ApplicationPayload | undefined, defaultProjectId: string | undefined, defaultSource: SourceType | undefined): FormInput {
  const i = initial;
  const source = i?.source_type ?? defaultSource ?? "git";
  return {
    project_id: i?.project_id ?? defaultProjectId ?? "",
    environment_id: i?.environment_id ?? "",
    name: i?.name ?? "",
    description: i?.description ?? "",
    node_id: i?.node_id ?? "",
    location_preference: i?.location_preference ?? "",
    source_type: source,
    build_method: i?.build_method ?? (source === "image" ? "image" : source === "compose" ? "compose" : "auto"),
    repo_url: i?.repo_url ?? "",
    repo_branch: i?.repo_branch ?? "main",
    github_repo: i?.github_repo ?? "",
    docker_image: i?.docker_image ?? "",
    docker_tag: i?.docker_tag ?? "latest",
    dockerfile_path: i?.dockerfile_path ?? "Dockerfile",
    base_directory: i?.base_directory ?? "",
    build_command: i?.build_command ?? "",
    start_command: i?.start_command ?? "",
    install_command: i?.install_command ?? "",
    publish_directory: i?.publish_directory ?? "",
    runtime: i?.runtime ?? "",
    runtime_version: i?.runtime_version ?? "",
    port: i?.port ?? (source === "image" ? 80 : 3000),
    health_check_path: i?.health_check_path ?? "/",
    replicas: i?.replicas ?? 1,
    cpu_limit: i?.cpu_limit ?? 0.5,
    memory_limit_mb: i?.memory_limit_mb ?? 512,
    pids_limit: i?.pids_limit ?? 512,
    run_as_user: i?.run_as_user ?? "",
    restart_policy: i?.restart_policy ?? "unless-stopped",
    auto_deploy: i?.auto_deploy ?? false,
    compose_file: i?.compose_file ?? "docker-compose.yml",
    compose_content: i?.compose_content ?? "",
    build_args_text: i && i.build_args && Object.keys(i.build_args).length > 0 ? Object.entries(i.build_args).map(([k, v]) => `${k}=${v}`).join("\n") : "",
    extensions: i?.extensions ?? [],
    registry_id: i?.registry_id ?? "",
  };
}

function parseKeyValues(text: string | undefined): { map: Record<string, string>; error?: string } {
  const map: Record<string, string> = {};
  for (const raw of (text ?? "").split("\n")) {
    const line = raw.trim();
    if (!line) continue;
    const eq = line.indexOf("=");
    if (eq <= 0) return { map, error: `Expected KEY=value format: "${line}"` };
    map[line.slice(0, eq).trim()] = line.slice(eq + 1);
  }
  return { map };
}

function toPayload(v: FormOutput): { payload?: ApplicationPayload; error?: string } {
  const { map, error } = parseKeyValues(v.build_args_text);
  if (error) return { error };
  return {
    payload: {
      project_id: v.project_id,
      environment_id: v.environment_id,
      name: v.name.trim(),
      description: (v.description ?? "").trim(),
      node_id: v.node_id ?? "",
      node_selector: {},
      location_preference: (v.location_preference ?? "").trim(),
      build_method: v.build_method,
      source_type: v.source_type,
      repo_url: (v.repo_url ?? "").trim(),
      repo_branch: (v.repo_branch ?? "main").trim(),
      github_repo: (v.github_repo ?? "").trim(),
      docker_image: (v.docker_image ?? "").trim(),
      docker_tag: (v.docker_tag ?? "latest").trim(),
      dockerfile_path: (v.dockerfile_path ?? "Dockerfile").trim(),
      base_directory: (v.base_directory ?? "").trim(),
      build_command: (v.build_command ?? "").trim(),
      start_command: (v.start_command ?? "").trim(),
      install_command: (v.install_command ?? "").trim(),
      publish_directory: (v.publish_directory ?? "").trim(),
      runtime: v.runtime === "auto" ? "" : (v.runtime ?? ""),
      runtime_version: (v.runtime_version ?? "").trim(),
      port: v.port,
      health_check_path: (v.health_check_path ?? "/").trim() || "/",
      replicas: v.replicas,
      cpu_limit: v.cpu_limit,
      memory_limit_mb: v.memory_limit_mb,
      pids_limit: v.pids_limit,
      run_as_user: (v.run_as_user ?? "").trim(),
      restart_policy: v.restart_policy,
      auto_deploy: v.auto_deploy,
      compose_file: (v.compose_file ?? "docker-compose.yml").trim() || "docker-compose.yml",
      compose_content: v.compose_content ?? "",
      build_args: map,
      extensions: v.extensions,
      registry_id: v.registry_id ?? "",
    },
  };
}

const SOURCE_OPTIONS: { value: SourceType; label: string; desc: string }[] = [
  { value: "git", label: "Git repository", desc: "Build from a public or GitHub App repository" },
  { value: "image", label: "Docker image", desc: "Run a prebuilt image from Docker Hub or a registry" },
  { value: "compose", label: "Docker Compose", desc: "Deploy a multi-container Compose stack" },
  { value: "upload", label: "ZIP upload", desc: "Upload source code from your computer or CLI" },
];

const BUILD_METHODS: { value: BuildMethod; label: string; desc: string }[] = [
  { value: "auto", label: "Auto-detect", desc: "Detect Dockerfile, Compose or runtime files automatically" },
  { value: "dockerfile", label: "Dockerfile (BuildKit)", desc: "Build with the repository's Dockerfile" },
  { value: "buildpack", label: "L0wkey buildpack", desc: "Generate a multi-stage Dockerfile for the detected runtime" },
  { value: "railpack", label: "Railpack", desc: "Requires railpack on the worker node" },
  { value: "nixpacks", label: "Nixpacks", desc: "Requires nixpacks on the worker node" },
];

function Section({ title, description, children, defaultOpen = true, icon: Icon }: { title: string; description?: string; children: React.ReactNode; defaultOpen?: boolean; icon?: React.ElementType }) {
  const [open, setOpen] = React.useState(defaultOpen);
  return (
    <div className="rounded-xl border border-border bg-card">
      <button type="button" onClick={() => setOpen((o) => !o)} className="flex w-full items-center gap-3 px-4 py-3.5 text-left">
        {Icon ? (
          <span className="flex size-7 items-center justify-center rounded-lg bg-primary/10 text-primary">
            <Icon className="size-3.5" />
          </span>
        ) : null}
        <span className="min-w-0 flex-1">
          <span className="block text-[13.5px] font-semibold">{title}</span>
          {description ? <span className="mt-0.5 block text-[12px] text-muted-foreground">{description}</span> : null}
        </span>
        <ChevronDown className={cn("size-4 text-muted-foreground transition-transform", open && "rotate-180")} />
      </button>
      {open ? <div className="border-t border-border/70 p-4">{children}</div> : null}
    </div>
  );
}

export function ApplicationForm({
  mode,
  initial,
  defaultProjectId,
  defaultSource,
  onCancel,
  onSubmit,
  submitLabel,
  submitting,
  serverError,
}: {
  mode: "create" | "edit";
  initial?: ApplicationPayload;
  defaultProjectId?: string;
  defaultSource?: SourceType;
  onCancel?: () => void;
  onSubmit: (payload: ApplicationPayload) => Promise<void> | void;
  submitLabel?: string;
  submitting?: boolean;
  serverError?: unknown;
}) {
  const { data: projectsData } = useQuery({ queryKey: ["projects"], queryFn: () => apiGet<{ projects: ProjectWithStats[] }>("/projects") });
  const { data: nodesData } = useQuery({ queryKey: ["nodes"], queryFn: () => apiGet<{ nodes: { id: string; name: string; status: string; location: string; connected: boolean }[] }>("/nodes") });
  const { data: catalog } = useQuery({
    queryKey: ["templates"],
    queryFn: () => apiGet<{ runtimes: RuntimeInfo[]; extensions: ExtensionInfo[] }>("/templates"),
    staleTime: 5 * 60_000,
  });
  const { data: registriesData } = useQuery({ queryKey: ["registries"], queryFn: () => apiGet<{ registries: Registry[] }>("/registries") });
  const { data: gh } = useQuery({
    queryKey: ["integrations", "github"],
    queryFn: () => apiGet<{ configured: boolean; installed?: boolean }>("/integrations/github"),
    retry: false,
  });

  const {
    register,
    handleSubmit,
    watch,
    setValue,
    control,
    formState: { errors },
  } = useForm<FormInput, unknown, FormOutput>({
    resolver: zodResolver(schema),
    defaultValues: defaultValues(initial, defaultProjectId, defaultSource),
  });

  const [localError, setLocalError] = React.useState<unknown>(null);
  const sourceType = watch("source_type") as SourceType;
  const buildMethod = watch("build_method") as BuildMethod;
  const projectId = watch("project_id");
  const runtime = watch("runtime");
  const extensions = (watch("extensions") as string[] | undefined) ?? [];
  const lockSource = mode === "edit";
  const isImage = sourceType === "image";
  const isCompose = sourceType === "compose";

  // Environments follow the selected project.
  const { data: projectDetail } = useQuery({
    queryKey: ["projects", projectId],
    queryFn: () => apiGet<{ environments: Environment[] }>(`/projects/${projectId}`),
    enabled: mode === "create" && !!projectId,
  });

  // Branch suggestions from GitHub when available.
  const [branches, setBranches] = React.useState<string[]>([]);
  const { data: reposData } = useQuery({
    queryKey: ["github", "repos"],
    queryFn: () => apiGet<{ repos: { full_name: string; default_branch: string; private: boolean }[] }>("/integrations/github/repos"),
    enabled: !!gh?.configured && !!gh?.installed,
    retry: false,
    staleTime: 5 * 60_000,
  });
  const repoFullName = watch("github_repo");
  React.useEffect(() => {
    if (!repoFullName || !repoFullName.includes("/")) {
      setBranches([]);
      return;
    }
    let cancelled = false;
    const [owner, repo] = repoFullName.split("/");
    apiGet<{ branches: { name: string }[] }>(`/integrations/github/repos/${owner}/${repo}/branches`)
      .then((d) => !cancelled && setBranches(d.branches.map((b) => b.name)))
      .catch(() => !cancelled && setBranches([]));
    return () => {
      cancelled = true;
    };
  }, [repoFullName]);

  const onSourceChange = (next: SourceType) => {
    setValue("source_type", next, { shouldDirty: true });
    if (next === "image") {
      setValue("build_method", "image");
      if (!watch("docker_tag")) setValue("docker_tag", "latest");
    } else if (next === "compose") {
      setValue("build_method", "compose");
    } else if (buildMethod === "image" || buildMethod === "compose") {
      setValue("build_method", "auto");
    }
  };

  const submit = async (values: FormOutput) => {
    setLocalError(null);
    if (mode === "create" && !values.project_id) {
      setLocalError(new ApiError(422, "validation_failed", "Please choose a project for this application."));
      return;
    }
    const { payload, error } = toPayload(values);
    if (error || !payload) {
      setLocalError(new ApiError(422, "validation_failed", error ?? "Invalid build arguments."));
      return;
    }
    try {
      await onSubmit(payload);
    } catch (err) {
      setLocalError(err);
    }
  };

  const extensionList = (catalog?.extensions ?? []).filter((e) => e.per_app);
  const extensionGroups = React.useMemo(() => {
    const groups: Record<string, ExtensionInfo[]> = {};
    for (const e of extensionList) (groups[e.category] ??= []).push(e);
    return groups;
  }, [extensionList]);
  const catLabel: Record<string, string> = { browser: "Browser automation", media: "Media processing", devtools: "Developer utilities" };

  return (
    <form onSubmit={handleSubmit(submit)} className="space-y-4" noValidate>
      {localError ? <FormError error={localError} /> : null}
      {serverError && !localError ? <FormError error={serverError} /> : null}

      <Section title="Basics" description="Name, project and placement" icon={Layers}>
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label="Application name" htmlFor="name" error={errors.name?.message} required className="sm:col-span-2">
            <Input id="name" placeholder="e.g. Marketing Site" {...register("name")} aria-invalid={!!errors.name} />
          </Field>
          {mode === "create" ? (
            <>
              <Field label="Project" htmlFor="project_id" error={errors.project_id?.message} required>
                <Controller
                  control={control}
                  name="project_id"
                  render={({ field }) => (
                    <Select
                      value={field.value || undefined}
                      onValueChange={(v) => {
                        field.onChange(v);
                        setValue("environment_id", "");
                      }}
                    >
                      <SelectTrigger id="project_id">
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
                  )}
                />
              </Field>
              <Field label="Environment" htmlFor="environment_id" error={errors.environment_id?.message}>
                <Controller
                  control={control}
                  name="environment_id"
                  render={({ field }) => (
                    <Select value={field.value || undefined} onValueChange={field.onChange} disabled={!projectId}>
                      <SelectTrigger id="environment_id">
                        <SelectValue placeholder={projectDetail?.environments?.length ? "Production (default)" : "Select a project first"} />
                      </SelectTrigger>
                      <SelectContent>
                        {(projectDetail?.environments ?? []).map((e) => (
                          <SelectItem key={e.id} value={e.id}>
                            {e.name}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  )}
                />
              </Field>
            </>
          ) : null}
          <Field label="Description" htmlFor="description" error={errors.description?.message} className="sm:col-span-2">
            <Input id="description" placeholder="What does this application do?" {...register("description")} />
          </Field>
          <Field label="Target node" htmlFor="node_id" hint="Leave on automatic to let the scheduler pick the best node.">
            <Controller
              control={control}
              name="node_id"
              render={({ field }) => (
                <Select value={field.value || "__auto__"} onValueChange={(v) => field.onChange(v === "__auto__" ? "" : v)}>
                  <SelectTrigger id="node_id">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="__auto__">Automatic (intelligent scheduler)</SelectItem>
                    {(nodesData?.nodes ?? []).map((n) => (
                      <SelectItem key={n.id} value={n.id} disabled={n.status === "disabled"}>
                        {n.name} · {n.status}
                        {n.location ? ` · ${n.location}` : ""}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              )}
            />
          </Field>
          <Field label="Location preference" htmlFor="location_preference" hint="Optional: scheduler prefers nodes in this location.">
            <Input id="location_preference" placeholder="e.g. eu-central" {...register("location_preference")} />
          </Field>
        </div>
      </Section>

      <Section title="Source" description="Where the code or image comes from" icon={GitBranch}>
        {lockSource ? (
          <Alert className="mb-4">
            <div>
              <AlertTitle className="capitalize">{sourceType === "git" ? "Git repository" : sourceType === "image" ? "Docker image" : sourceType === "compose" ? "Docker Compose" : "ZIP upload"} source</AlertTitle>
              <AlertDescription>The source type cannot be changed after creation. Upload new archives from the application overview.</AlertDescription>
            </div>
          </Alert>
        ) : (
          <div className="mb-4 grid gap-2.5 sm:grid-cols-2">
            {SOURCE_OPTIONS.map((o) => (
              <button
                key={o.value}
                type="button"
                onClick={() => onSourceChange(o.value)}
                className={cn(
                  "flex items-start gap-3 rounded-lg border px-3.5 py-3 text-left transition-colors",
                  sourceType === o.value ? "border-primary/60 bg-primary/8" : "border-border bg-background/40 hover:bg-accent/60",
                )}
              >
                <span className={cn("mt-0.5 flex size-4 items-center justify-center rounded-full border", sourceType === o.value ? "border-primary bg-primary text-primary-foreground" : "border-input")}>
                  {sourceType === o.value ? <Check className="size-2.5" strokeWidth={3} /> : null}
                </span>
                <span>
                  <span className="block text-[13px] font-medium">{o.label}</span>
                  <span className="mt-0.5 block text-[12px] text-muted-foreground">{o.desc}</span>
                </span>
              </button>
            ))}
          </div>
        )}

        {sourceType === "git" || sourceType === "compose" ? (
          <div className="grid gap-4">
            {gh?.configured && gh?.installed ? (
              <Field label="GitHub repository (optional)" hint="Select a repository from your GitHub App installation to deploy private repos and enable push-to-deploy.">
                <Controller
                  control={control}
                  name="github_repo"
                  render={({ field }) => (
                    <Select
                      value={field.value || "__none__"}
                      onValueChange={(v) => {
                        const repo = v === "__none__" ? "" : v;
                        field.onChange(repo);
                        if (repo) {
                          const found = reposData?.repos.find((r) => r.full_name === repo);
                          setValue("repo_url", `https://github.com/${repo}.git`);
                          setValue("repo_branch", found?.default_branch ?? "main");
                        }
                      }}
                    >
                      <SelectTrigger>
                        <SelectValue placeholder="Choose a repository" />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectItem value="__none__">Manual repository URL</SelectItem>
                        {(reposData?.repos ?? []).map((r) => (
                          <SelectItem key={r.full_name} value={r.full_name}>
                            {r.full_name} {r.private ? "· private" : ""}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  )}
                />
              </Field>
            ) : null}
            <div className="grid gap-4 sm:grid-cols-3">
              <Field label="Repository URL" htmlFor="repo_url" error={errors.repo_url?.message} required={!isCompose} className="sm:col-span-2">
                <Input id="repo_url" placeholder="https://github.com/owner/repo.git" {...register("repo_url")} aria-invalid={!!errors.repo_url} />
              </Field>
              <Field label="Branch" htmlFor="repo_branch" error={errors.repo_branch?.message}>
                {branches.length > 0 ? (
                  <Controller
                    control={control}
                    name="repo_branch"
                    render={({ field }) => (
                      <Select value={field.value || "main"} onValueChange={field.onChange}>
                        <SelectTrigger id="repo_branch">
                          <SelectValue />
                        </SelectTrigger>
                        <SelectContent>
                          {branches.map((b) => (
                            <SelectItem key={b} value={b}>
                              {b}
                            </SelectItem>
                          ))}
                        </SelectContent>
                      </Select>
                    )}
                  />
                ) : (
                  <Input id="repo_branch" placeholder="main" {...register("repo_branch")} />
                )}
              </Field>
            </div>
            {isCompose ? (
              <div className="grid gap-4 sm:grid-cols-2">
                <Field label="Compose file" htmlFor="compose_file" error={errors.compose_file?.message} hint="Relative to the base directory, e.g. docker-compose.yml">
                  <Input id="compose_file" placeholder="docker-compose.yml" {...register("compose_file")} />
                </Field>
                <Field label="Compose file content (optional)" htmlFor="compose_content" hint="Paste a Compose file to override the repository file or deploy without a git repo." className="sm:col-span-2">
                  <Textarea id="compose_content" rows={5} className="font-mono text-[12px]" placeholder={"services:\n  web:\n    build: .\n    ports:\n      - \"127.0.0.1:8080:80\""} {...register("compose_content")} />
                </Field>
              </div>
            ) : null}
            {gh?.configured && gh?.installed ? (
              <label className="flex items-start gap-2.5 rounded-lg border border-border bg-background/40 px-3.5 py-3 text-[13px]">
                <Controller control={control} name="auto_deploy" render={({ field }) => <Checkbox checked={field.value} onCheckedChange={(c) => field.onChange(c === true)} className="mt-0.5" />} />
                <span>
                  <span className="font-medium">Deploy automatically on push</span>
                  <span className="mt-0.5 block text-[12px] text-muted-foreground">GitHub push webhooks to this branch trigger a new deployment (requires a GitHub App repository above).</span>
                </span>
              </label>
            ) : null}
          </div>
        ) : null}

        {sourceType === "image" ? (
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label="Image" htmlFor="docker_image" error={errors.docker_image?.message} required hint="Lowercase reference, e.g. nginxinc/nginx-unprivileged or ghcr.io/owner/app">
              <Input id="docker_image" placeholder="nginxinc/nginx-unprivileged" {...register("docker_image")} aria-invalid={!!errors.docker_image} className="font-mono text-[12.5px]" />
            </Field>
            <Field label="Tag" htmlFor="docker_tag" error={errors.docker_tag?.message}>
              <Input id="docker_tag" placeholder="latest" {...register("docker_tag")} className="font-mono text-[12.5px]" />
            </Field>
            <Field label="Registry credentials (optional)" hint="Used when pulling from a private registry.">
              <Controller
                control={control}
                name="registry_id"
                render={({ field }) => (
                  <Select value={field.value || "__none__"} onValueChange={(v) => field.onChange(v === "__none__" ? "" : v)}>
                    <SelectTrigger>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="__none__">No credentials (public image)</SelectItem>
                      {(registriesData?.registries ?? []).map((r) => (
                        <SelectItem key={r.id} value={r.id}>
                          {r.name} ({r.url})
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                )}
              />
            </Field>
          </div>
        ) : null}

        {sourceType === "upload" && mode === "create" ? (
          <Alert variant="info">
            <div>
              <AlertTitle>Upload after creating the application</AlertTitle>
              <AlertDescription>
                Create the application first. Then upload a ZIP archive from the Overview tab, or deploy from your terminal with <code className="rounded bg-muted px-1 py-0.5 font-mono text-[11.5px]">lowkey deploy . --app &lt;id&gt;</code>.
              </AlertDescription>
            </div>
          </Alert>
        ) : null}
      </Section>

      {!isImage ? (
        <Section title="Build & runtime" description="How the image is built and started" icon={Info} defaultOpen={!isCompose}>
          <div className="grid gap-4 sm:grid-cols-2">
            {!isCompose ? (
              <Field label="Build method" hint={BUILD_METHODS.find((b) => b.value === buildMethod)?.desc}>
                <Controller
                  control={control}
                  name="build_method"
                  render={({ field }) => (
                    <Select value={field.value} onValueChange={field.onChange}>
                      <SelectTrigger>
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        {BUILD_METHODS.map((b) => (
                          <SelectItem key={b.value} value={b.value}>
                            {b.label}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  )}
                />
              </Field>
            ) : null}
            <Field label="Runtime" hint="Used by the L0wkey buildpack and for runtime detection.">
              <Controller
                control={control}
                name="runtime"
                render={({ field }) => (
                  <Select
                    value={field.value || "auto"}
                    onValueChange={(v) => {
                      const next = v === "auto" ? "" : v;
                      if (next !== (field.value || "")) setValue("runtime_version", "", { shouldDirty: true });
                      field.onChange(next);
                    }}
                  >
                    <SelectTrigger>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="auto">Auto-detect from source files</SelectItem>
                      {(catalog?.runtimes ?? []).map((r) => (
                        <SelectItem key={r.key} value={r.key}>
                          <span className="flex items-center gap-2">
                            <RuntimeIcon runtime={r.key} size={13} />
                            <span>{r.label}</span>
                          </span>
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                )}
              />
            </Field>
            {runtime && runtime !== "auto" ? (
              <Field label="Runtime version" hint="Base image version, e.g. 22, 3.12, 1.23.">
                <Controller
                  control={control}
                  name="runtime_version"
                  render={({ field }) => {
                    const info = catalog?.runtimes.find((r) => r.key === runtime);
                    if (info && info.versions.length > 0) {
                      return (
                        <Select value={field.value || info.default_version} onValueChange={field.onChange}>
                          <SelectTrigger>
                            <SelectValue />
                          </SelectTrigger>
                          <SelectContent>
                            {info.versions.map((v) => (
                              <SelectItem key={v} value={v}>
                                {v}
                              </SelectItem>
                            ))}
                          </SelectContent>
                        </Select>
                      );
                    }
                    return <Input placeholder="default" {...field} />;
                  }}
                />
              </Field>
            ) : null}
            {!isCompose ? (
              <>
                <Field label="Dockerfile path" htmlFor="dockerfile_path" hint="Relative to the base directory (dockerfile build method).">
                  <Input id="dockerfile_path" placeholder="Dockerfile" {...register("dockerfile_path")} className="font-mono text-[12.5px]" />
                </Field>
                <Field label="Base directory" htmlFor="base_directory" hint="Optional subdirectory containing the application.">
                  <Input id="base_directory" placeholder="e.g. apps/web" {...register("base_directory")} className="font-mono text-[12.5px]" />
                </Field>
                <Field label="Install command" htmlFor="install_command" hint="Overrides the buildpack dependency install step.">
                  <Input id="install_command" placeholder="e.g. npm ci" {...register("install_command")} className="font-mono text-[12.5px]" />
                </Field>
                <Field label="Build command" htmlFor="build_command" hint="Overrides the buildpack build step.">
                  <Input id="build_command" placeholder="e.g. npm run build" {...register("build_command")} className="font-mono text-[12.5px]" />
                </Field>
                <Field label="Start command" htmlFor="start_command" hint="Overrides the process started in the container.">
                  <Input id="start_command" placeholder="e.g. node server.js" {...register("start_command")} className="font-mono text-[12.5px]" />
                </Field>
                <Field label="Publish directory" htmlFor="publish_directory" hint="Static sites: build output folder (dist, build, out…).">
                  <Input id="publish_directory" placeholder="dist" {...register("publish_directory")} className="font-mono text-[12.5px]" />
                </Field>
              </>
            ) : null}
            <Field label="Build arguments" htmlFor="build_args_text" hint="One KEY=value per line. Passed to Docker builds." className="sm:col-span-2">
              <Textarea id="build_args_text" rows={2} placeholder="NODE_ENV=production" className="font-mono text-[12.5px]" {...register("build_args_text")} />
            </Field>
          </div>
          {isCompose ? (
            <Alert className="mt-4">
              <div>
                <AlertTitle>Compose deployments</AlertTitle>
                <AlertDescription>
                  The Compose file runs as provided. Privileged containers, host networking/PID, Docker socket mounts and absolute host paths are rejected for safety. Publish service ports on <code className="font-mono">127.0.0.1</code> and point a domain&apos;s upstream to that port.
                </AlertDescription>
              </div>
            </Alert>
          ) : null}
        </Section>
      ) : null}

      <Section title="Network, resources & health" description="Port, replicas, limits and health checks" icon={Layers} defaultOpen>
        <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
          <Field label="Container port" htmlFor="port" error={errors.port?.message} required hint="The port your app listens on inside the container.">
            <Input id="port" type="number" {...register("port")} aria-invalid={!!errors.port} />
          </Field>
          <Field label="Replicas" htmlFor="replicas" error={errors.replicas?.message} required hint="Containers started behind the reverse proxy.">
            <Input id="replicas" type="number" min={1} max={20} {...register("replicas")} aria-invalid={!!errors.replicas} />
          </Field>
          <Field label="Health check path" htmlFor="health_check_path" hint="HTTP path polled before traffic is switched. Leave / for bots or workers with no HTTP server — they become healthy once the process stays running for 20s.">
            <Input id="health_check_path" placeholder="/" {...register("health_check_path")} className="font-mono text-[12.5px]" />
          </Field>
          <Field label="CPU limit (cores)" htmlFor="cpu_limit" error={errors.cpu_limit?.message} required>
            <Input id="cpu_limit" type="number" step="0.05" {...register("cpu_limit")} aria-invalid={!!errors.cpu_limit} />
          </Field>
          <Field label="Memory limit (MB)" htmlFor="memory_limit_mb" error={errors.memory_limit_mb?.message} required>
            <Input id="memory_limit_mb" type="number" step="32" {...register("memory_limit_mb")} aria-invalid={!!errors.memory_limit_mb} />
          </Field>
          <Field label="Restart policy" htmlFor="restart_policy">
            <Controller
              control={control}
              name="restart_policy"
              render={({ field }) => (
                <Select value={field.value} onValueChange={field.onChange}>
                  <SelectTrigger id="restart_policy">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="unless-stopped">Unless stopped</SelectItem>
                    <SelectItem value="always">Always</SelectItem>
                    <SelectItem value="on-failure">On failure</SelectItem>
                    <SelectItem value="no">Never</SelectItem>
                  </SelectContent>
                </Select>
              )}
            />
          </Field>
          <Field
            label="Run as user"
            htmlFor="run_as_user"
            hint={isImage ? "Leave empty to keep the image's default user." : "Numeric UID or UID:GID. Built apps default to non-root 1000:1000."}
          >
            <Input id="run_as_user" placeholder={isImage ? "image default" : "1000:1000"} {...register("run_as_user")} className="font-mono text-[12.5px]" />
          </Field>
          <Field label="PIDs limit" htmlFor="pids_limit" error={errors.pids_limit?.message} hint="Maximum processes inside each container.">
            <Input id="pids_limit" type="number" {...register("pids_limit")} />
          </Field>
        </div>
      </Section>

      <Section title="Runtime extensions" description="Optional tools injected into generated buildpack images" icon={Puzzle} defaultOpen={extensions.length > 0}>
        <p className="mb-4 text-[12.5px] text-muted-foreground">
          Extensions add packages to the runtime stage of L0wkey buildpack images (ignored for custom Dockerfiles and prebuilt images, where you control the image contents).
        </p>
        <div className="grid gap-4 md:grid-cols-3">
          {Object.entries(extensionGroups).map(([cat, exts]) => (
            <div key={cat}>
              <div className="mb-2 text-[11px] font-semibold uppercase tracking-wider text-muted-foreground">{catLabel[cat] ?? cat}</div>
              <div className="space-y-1.5">
                {exts.map((e) => {
                  const checked = extensions.includes(e.key);
                  return (
                    <label key={e.key} className={cn("flex cursor-pointer items-start gap-2.5 rounded-lg border px-2.5 py-2 transition-colors", checked ? "border-primary/50 bg-primary/8" : "border-border/70 hover:bg-accent/50")}>
                      <Checkbox
                        checked={checked}
                        onCheckedChange={(c) => {
                          const next = c === true ? [...extensions, e.key] : extensions.filter((k) => k !== e.key);
                          setValue("extensions", next, { shouldDirty: true });
                        }}
                        className="mt-0.5"
                      />
                      <span className="min-w-0">
                        <span className="block text-[12.5px] font-medium">{e.name}</span>
                        <span className="mt-0.5 block text-[11.5px] leading-snug text-muted-foreground">{e.description}</span>
                        <ExtensionPaths ext={e} className="mt-1.5" />
                      </span>
                    </label>
                  );
                })}
              </div>
            </div>
          ))}
        </div>
      </Section>

      <div className="flex flex-col-reverse gap-2 pt-1 sm:flex-row sm:justify-end">
        {onCancel ? (
          <Button type="button" variant="outline" onClick={onCancel} disabled={submitting}>
            Cancel
          </Button>
        ) : null}
        <Button type="submit" loading={submitting}>
          {submitLabel ?? (mode === "create" ? "Create application" : "Save changes")}
        </Button>
      </div>
      <p className="text-[11.5px] text-muted-foreground">
        Need arbitrary placement rules? After creation, the API accepts <code className="font-mono">node_selector</code> labels on <code className="font-mono">PATCH /applications/:id</code>.
      </p>
    </form>
  );
}

// Re-exported for pages that build query strings.
export { qs };

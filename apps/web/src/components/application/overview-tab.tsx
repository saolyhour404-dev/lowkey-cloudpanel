"use client";

import * as React from "react";
import Link from "next/link";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { AlertTriangle, ArrowUpRight, Boxes, CheckCircle2, Copy, Cpu, ExternalLink, FileArchive, GitBranch, Globe, HardDrive, Rocket, Server, UploadCloud } from "lucide-react";
import { toast } from "sonner";
import { Alert, AlertDescription, AlertTitle, Badge, Button, Card, CardContent, CardDescription, CardHeader, CardTitle, Checkbox, formatMB, timeAgo } from "@lowkey/ui";
import { DeploymentsTable } from "@/components/deployments-table";
import { CodeBlock } from "@/components/code-block";
import { LavalinkConnectCard } from "@/components/application/lavalink-connect";
import { ExtensionPaths } from "@/components/extension-paths";
import { RuntimeIcon } from "@/components/runtime-icon";
import { InfoRow } from "@/components/shared";
import { apiGet, apiPost, apiUpload, errorMessage } from "@/lib/api";
import { copyText } from "@/lib/clipboard";
import type { ExtensionInfo } from "@lowkey/types";
import type { TabProps } from "@/lib/app-detail";

function SourceUploadCard({ appId, onUploaded, canDeploy }: { appId: string; onUploaded: () => void; canDeploy: boolean }) {
  const [file, setFile] = React.useState<File | null>(null);
  const [deployNow, setDeployNow] = React.useState(true);
  const [progress, setProgress] = React.useState(false);
  const inputRef = React.useRef<HTMLInputElement>(null);

  const upload = async () => {
    if (!file) return;
    if (!file.name.toLowerCase().endsWith(".zip")) {
      toast.error("Upload a ZIP archive", { description: "Compress your project folder as a .zip file first." });
      return;
    }
    setProgress(true);
    try {
      const fd = new FormData();
      fd.append("file", file);
      const res = await apiUpload<{ artifact: { sha256: string; size: number }; deployment?: { id: string }; deploy_error?: string }>(`/applications/${appId}/source?deploy=${deployNow ? "true" : "false"}`, fd);
      toast.success("Source archive uploaded", { description: `${(res.artifact.size / 1024).toFixed(1)} KB · SHA-256 ${res.artifact.sha256.slice(0, 12)}…` });
      if (res.deploy_error) toast.error("Deployment could not start", { description: res.deploy_error });
      setFile(null);
      if (inputRef.current) inputRef.current.value = "";
      onUploaded();
    } catch (err) {
      toast.error(errorMessage(err));
    } finally {
      setProgress(false);
    }
  };

  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          <FileArchive className="size-4 text-primary" /> Upload source archive
        </CardTitle>
        <CardDescription>
          Upload a ZIP of your project. Repositories with a Dockerfile build with BuildKit; other runtimes are detected automatically by the L0wkey buildpack.
        </CardDescription>
      </CardHeader>
      <CardContent className="space-y-3">
        <div className="flex flex-col gap-2 sm:flex-row sm:items-center">
          <input
            ref={inputRef}
            type="file"
            accept=".zip,application/zip"
            onChange={(e) => setFile(e.target.files?.[0] ?? null)}
            className="block w-full cursor-pointer rounded-lg border border-dashed border-border bg-background/50 text-[12.5px] text-muted-foreground file:mr-3 file:cursor-pointer file:rounded-l-lg file:border-0 file:bg-secondary file:px-3 file:py-2 file:text-[12.5px] file:font-medium file:text-secondary-foreground hover:file:bg-secondary/80"
          />
          <Button onClick={() => void upload()} disabled={!file || progress || !canDeploy} loading={progress} className="shrink-0">
            <UploadCloud /> Upload{deployNow ? " & deploy" : ""}
          </Button>
        </div>
        <label className="flex items-center gap-2 text-[12.5px] text-muted-foreground">
          <Checkbox checked={deployNow} onCheckedChange={(c) => setDeployNow(c === true)} />
          Start a deployment immediately after the upload
        </label>
        <p className="text-[12px] text-muted-foreground">
          Max 512 MB. Symbolic links and path traversal entries are rejected. From a terminal you can also run <code className="rounded bg-muted px-1 py-0.5 font-mono text-[11px]">lowkey deploy . --app {appId.slice(0, 8)}…</code>
        </p>
      </CardContent>
    </Card>
  );
}

export function OverviewTab({ detail, can, onEditConfig, refresh }: TabProps) {
  const { application: app, node, replicas, current_deployment: dep } = detail;
  const qc = useQueryClient();
  const isUpload = app.source_type === "upload" || app.source_type === "cli";
  const neverDeployed = !app.current_image && app.status !== "deploying";

  const { data: catalog } = useQuery({
    queryKey: ["templates"],
    queryFn: () => apiGet<{ extensions: ExtensionInfo[] }>("/templates"),
    staleTime: 10 * 60_000,
  });
  const extensionCatalog = React.useMemo(() => {
    const map: Record<string, ExtensionInfo> = {};
    for (const e of catalog?.extensions ?? []) map[e.key] = e;
    return map;
  }, [catalog?.extensions]);

  const deployMut = useMutation({
    mutationFn: () => apiPost<{ deployment: { id: string } }>(`/applications/${app.id}/deploy`),
    onSuccess: () => {
      toast.success("Deployment queued");
      void qc.invalidateQueries({ queryKey: ["applications", app.id] });
      void qc.invalidateQueries({ queryKey: ["deployments"] });
    },
    onError: (e) => toast.error(errorMessage(e)),
  });

  const ports = replicas.map((r) => `${r.container_name} → 127.0.0.1:${r.host_port}`);
  const copyURL = async (url: string) => {
    if (await copyText(url)) {
      toast.success("URL copied", { description: url });
    } else {
      toast.error("Could not copy to clipboard");
    }
  };

  return (
    <div className="space-y-5">
      {app.status_message && ["failed", "degraded"].includes(app.status) ? (
        <Alert variant="destructive">
          <div>
            <AlertTitle>{app.status === "degraded" ? "The latest deployment failed — the previous version is still serving traffic" : "The application is not running"}</AlertTitle>
            <AlertDescription>{app.status_message}</AlertDescription>
          </div>
        </Alert>
      ) : null}

      {neverDeployed ? (
        <Card className="border-primary/30 bg-primary/[0.04]">
          <CardContent className="flex flex-col gap-4 p-5 sm:flex-row sm:items-center sm:justify-between">
            <div className="flex items-start gap-3">
              <span className="flex size-9 shrink-0 items-center justify-center rounded-lg bg-primary/15 text-primary">
                <Rocket className="size-4" />
              </span>
              <div>
                <div className="text-[14px] font-semibold">This application has not been deployed yet</div>
                <div className="mt-0.5 text-[13px] text-muted-foreground">
                  {isUpload
                    ? "Upload a ZIP archive below or run `lowkey deploy` to build and start it."
                    : "Start the first deployment. The scheduler picks the best node unless you pinned one in settings."}
                </div>
              </div>
            </div>
            {!isUpload ? (
              <Button onClick={() => deployMut.mutate()} loading={deployMut.isPending || app.status === "deploying"} disabled={!can("deploy")} className="shrink-0">
                <Rocket /> Deploy now
              </Button>
            ) : null}
          </CardContent>
        </Card>
      ) : null}

      {app.default_url ? (
        <Card className="border-success/30 bg-success/[0.04]">
          <CardContent className="flex flex-col gap-4 p-5 sm:flex-row sm:items-center sm:justify-between">
            <div className="flex min-w-0 items-start gap-3">
              <span className="flex size-9 shrink-0 items-center justify-center rounded-lg bg-success/15 text-success">
                <Globe className="size-4" />
              </span>
              <div className="min-w-0">
                <div className="flex flex-wrap items-center gap-2 text-[14px] font-semibold">
                  Default domain <Badge variant={app.status === "running" ? "success" : "secondary"}>{app.status === "running" ? "ready" : app.status}</Badge>
                </div>
                <a href={app.default_url} target="_blank" rel="noreferrer noopener" className="mt-1 inline-flex max-w-full items-center gap-1.5 truncate font-mono text-[13px] font-medium text-primary hover:underline">
                  {app.default_url} <ExternalLink className="size-3.5 shrink-0" />
                </a>
                <div className="mt-1 text-[12px] text-muted-foreground">
                  Default domain URL with node IP{" "}
                  <span className="font-mono text-foreground/80">{app.default_url.replace(/^https?:\/\//, "").replace(/:\d+$/, "")}</span>
                  {app.public_port ? (
                    <>
                      {" "}on port <span className="font-mono text-foreground/80">{app.public_port}</span>
                    </>
                  ) : null}{" "}
                  — stable across redeploys, restarts and rollbacks. Add a custom domain for HTTPS.
                </div>
              </div>
            </div>
            <div className="flex shrink-0 gap-2">
              <Button size="sm" variant="outline" onClick={() => void copyURL(app.default_url!)}>
                <Copy /> Copy
              </Button>
              <Button size="sm" variant="outline" asChild>
                <a href={app.default_url} target="_blank" rel="noreferrer noopener">
                  <ExternalLink /> Open
                </a>
              </Button>
            </div>
          </CardContent>
        </Card>
      ) : null}

      <LavalinkConnectCard detail={detail} can={can} />

      <div className="grid gap-5 lg:grid-cols-3">
        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2">
              <Rocket className="size-4 text-primary" /> Deployment
            </CardTitle>
            <CardDescription>What is running right now</CardDescription>
          </CardHeader>
          <CardContent className="divide-y divide-border/60 pt-0">
            <InfoRow label="Status">
              {app.status === "running" ? (
                <span className="inline-flex items-center gap-1.5 text-success">
                  <CheckCircle2 className="size-3.5" /> Running
                </span>
              ) : (
                <span className="capitalize">{app.status}</span>
              )}
            </InfoRow>
            <InfoRow label="Current image">
              <span className="break-all font-mono text-[11.5px]">{app.current_image ?? "—"}</span>
            </InfoRow>
            <InfoRow label="Deployed commit">
              <span className="font-mono text-[11.5px]">{app.deployed_commit ? app.deployed_commit.slice(0, 10) : "—"}</span>
            </InfoRow>
            <InfoRow label="Last deployed">{app.last_deployed_at ? timeAgo(app.last_deployed_at) : "Never"}</InfoRow>
            {dep ? (
              <InfoRow label="Last build">
                <span className="inline-flex min-w-0 items-center gap-1.5">
                  <RuntimeIcon runtime={app.runtime} text={dep.runtime_detected} size={12} />
                  <span className="capitalize">{(dep.build_method_used ?? app.build_method).replace("_", " ")}</span>
                  {dep.runtime_detected ? <span className="truncate text-muted-foreground"> · {dep.runtime_detected}</span> : null}
                </span>
              </InfoRow>
            ) : null}
            <div className="flex flex-wrap gap-2 pt-3">
              <Button size="sm" onClick={() => deployMut.mutate()} loading={deployMut.isPending || app.status === "deploying"} disabled={!can("deploy")}>
                <Rocket /> Deploy
              </Button>
              <Button size="sm" variant="outline" onClick={onEditConfig} disabled={!can("manage")}>
                Edit settings
              </Button>
            </div>
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2">
              <Cpu className="size-4 text-primary" /> Runtime
            </CardTitle>
            <CardDescription>Replicas, resources and placement</CardDescription>
          </CardHeader>
          <CardContent className="divide-y divide-border/60 pt-0">
            <InfoRow label="Node">
              {node ? (
                <Link href={`/nodes/${node.id}`} className="inline-flex items-center gap-1 text-primary hover:underline">
                  <Server className="size-3.5" /> {node.name} <ArrowUpRight className="size-3" />
                </Link>
              ) : (
                <span className="text-muted-foreground">Assigned on first deploy</span>
              )}
            </InfoRow>
            <InfoRow label="Replicas">
              {replicas.length} running / {app.replicas} configured
            </InfoRow>
            <InfoRow label="Port & health">
              <span className="font-mono text-[11.5px]">:{app.port}</span> · <span className="font-mono text-[11.5px]">{app.health_check_path}</span>
            </InfoRow>
            <InfoRow label="Default access">
              {app.default_url ? (
                <span className="break-all font-mono text-[11.5px] text-success">{app.default_url.replace(/^http:\/\//, "")}</span>
              ) : app.current_image ? (
                <span className="text-muted-foreground">Redeploy to assign an IP:port URL</span>
              ) : (
                <span className="text-muted-foreground">Assigned when deployment completes</span>
              )}
            </InfoRow>
            <InfoRow label="Limits">
              {app.cpu_limit} CPU · {formatMB(app.memory_limit_mb)}
            </InfoRow>
            <InfoRow label="Restart policy">{app.restart_policy}</InfoRow>
            {ports.length > 0 ? (
              <div className="pt-3">
                <div className="mb-1.5 text-[11px] font-semibold uppercase tracking-wider text-muted-foreground">Loopback upstreams</div>
                <div className="space-y-1">
                  {ports.map((p) => (
                    <div key={p} className="truncate rounded-md bg-muted/60 px-2 py-1 font-mono text-[11.5px] text-muted-foreground">
                      {p}
                    </div>
                  ))}
                </div>
              </div>
            ) : null}
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2">
              <GitBranch className="size-4 text-primary" /> Source
            </CardTitle>
            <CardDescription>Where this application is built from</CardDescription>
          </CardHeader>
          <CardContent className="divide-y divide-border/60 pt-0">
            <InfoRow label="Type">
              <span className="capitalize">
                {app.source_type === "git" ? "Git repository" : app.source_type === "image" ? "Prebuilt image" : app.source_type === "compose" ? "Docker Compose" : "Uploaded archive"}
              </span>
            </InfoRow>
            {app.source_type === "image" ? (
              <InfoRow label="Image">
                <span className="break-all font-mono text-[11.5px]">
                  {app.docker_image}:{app.docker_tag}
                </span>
              </InfoRow>
            ) : app.repo_url ? (
              <>
                <InfoRow label="Repository">
                  <span className="break-all font-mono text-[11.5px]">{app.repo_url.replace(/^https:\/\//, "")}</span>
                </InfoRow>
                <InfoRow label="Branch">
                  <span className="font-mono text-[11.5px]">{app.repo_branch}</span>
                </InfoRow>
              </>
            ) : null}
            <InfoRow label="Build method">
              <span className="capitalize">{app.build_method.replace("_", " ")}</span>
            </InfoRow>
            {detail.environment ? <InfoRow label="Environment">{detail.project?.name} / {detail.environment.name}</InfoRow> : null}
            {app.auto_deploy ? (
              <div className="pt-3">
                <Badge variant="success">Auto-deploy on push enabled</Badge>
              </div>
            ) : null}
            {(app.extensions ?? []).length > 0 ? (
              <div className="space-y-1.5 pt-3">
                <div className="text-[11px] font-semibold uppercase tracking-wider text-muted-foreground">Extensions</div>
                {app.extensions.map((e) => {
                  const info = extensionCatalog[e];
                  return (
                    <div key={e} className="rounded-md border border-border/60 bg-background/40 px-2 py-1.5">
                      <div className="flex flex-wrap items-center gap-1.5">
                        <Badge variant="outline">{e}</Badge>
                        {info ? <span className="text-[12px] font-medium">{info.name}</span> : null}
                      </div>
                      {info ? <ExtensionPaths ext={info} className="mt-1" /> : null}
                    </div>
                  );
                })}
              </div>
            ) : null}
          </CardContent>
        </Card>
      </div>

      {isUpload ? <SourceUploadCard appId={app.id} canDeploy={can("deploy")} onUploaded={refresh} /> : null}

      {app.source_type === "git" && !app.current_image ? (
        <Card>
          <CardHeader>
            <CardTitle className="text-[14px]">Deploy from the command line</CardTitle>
            <CardDescription>Use the lowkey CLI to trigger and follow deployments locally.</CardDescription>
          </CardHeader>
          <CardContent>
            <CodeBlock code={`lowkey deploy . --app ${app.id}`} maxHeight={80} />
          </CardContent>
        </Card>
      ) : null}

      <div>
        <div className="mb-3 flex items-center justify-between">
          <h2 className="text-[15px] font-semibold tracking-tight">Recent deployments</h2>
        </div>
        <DeploymentsTable applicationId={app.id} limit={5} showRefresh={false} />
      </div>
    </div>
  );
}

export { AlertTriangle, Boxes, Globe, HardDrive };

"use client";

import * as React from "react";
import Link from "next/link";
import { useParams, useRouter, useSearchParams } from "next/navigation";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  Activity,
  ArrowLeft,
  ChevronDown,
  Copy,
  FolderOpen,
  Globe,
  HardDrive,
  KeyRound,
  LayoutDashboard,
  MoreHorizontal,
  Play,
  RefreshCw,
  Rocket,
  RotateCcw,
  ScrollText,
  Settings,
  Square,
  SquareTerminal,
  Users,
  Wrench,
} from "lucide-react";
import { toast } from "sonner";
import {
  Button,
  cn,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
  formatDate,
  formatDuration,
  timeAgo,
} from "@lowkey/ui";
import type { Deployment } from "@lowkey/types";
import { ApplicationForm, applicationToPayload, type ApplicationPayload } from "@/components/application-form";
import { DomainsTable } from "@/components/application/domains-tab";
import { EnvTab } from "@/components/application/env-tab";
import { FilesTab } from "@/components/application/files-tab";
import { OverviewTab } from "@/components/application/overview-tab";
import { BuildTab, LogsTab, MetricsTab, SettingsTab, StorageTab, TerminalTab, WorkersTab } from "@/components/application/runtime-tabs";
import { DeploymentsTable } from "@/components/deployments-table";
import { ConfirmDialog, ErrorState, LoadingState, StatusBadge } from "@/components/shared";
import { apiGet, apiPatch, apiPost, errorMessage } from "@/lib/api";
import { copyText } from "@/lib/clipboard";
import { useAppDetail, type AppDetail } from "@/lib/app-detail";
import { useMe } from "@/lib/queries";

const TABS = [
  { value: "overview", label: "Overview", icon: LayoutDashboard },
  { value: "deployments", label: "Deployments", icon: Rocket },
  { value: "logs", label: "Logs", icon: ScrollText },
  { value: "metrics", label: "Metrics", icon: Activity },
  { value: "domains", label: "Domains", icon: Globe },
  { value: "env", label: "Environment Variables", icon: KeyRound },
  { value: "files", label: "Files", icon: FolderOpen },
  { value: "build", label: "Build & Runtime", icon: Wrench },
  { value: "workers", label: "Workers", icon: Users },
  { value: "storage", label: "Storage", icon: HardDrive },
  { value: "terminal", label: "Terminal", icon: SquareTerminal },
  { value: "settings", label: "Settings", icon: Settings },
];

function RollbackDialog({ appId, open, onOpenChange, currentDeploymentId, onDone }: { appId: string; open: boolean; onOpenChange: (o: boolean) => void; currentDeploymentId: string | null; onDone: () => void }) {
  const [selected, setSelected] = React.useState("");
  const { data, isLoading } = useQuery({
    queryKey: ["deployments", { applicationId: appId, status: "running", forRollback: true }],
    queryFn: () => apiGet<{ items: Deployment[] }>(`/deployments?application_id=${appId}&status=running&limit=20`),
    enabled: open,
  });
  React.useEffect(() => {
    if (open) setSelected("");
  }, [open]);
  const candidates = (data?.items ?? []).filter((d) => d.id !== currentDeploymentId && d.image_ref);
  const mut = useMutation({
    mutationFn: () => apiPost(`/applications/${appId}/rollback`, { deployment_id: selected }),
    onSuccess: () => {
      toast.success("Rollback deployment queued", { description: "The previous image is being rolled out now." });
      onOpenChange(false);
      onDone();
    },
    onError: (e) => toast.error(errorMessage(e)),
  });
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Roll back to a previous deployment</DialogTitle>
          <DialogDescription>A new deployment reuses the selected image. The current containers stay online until the rollback passes health checks.</DialogDescription>
        </DialogHeader>
        {isLoading ? (
          <div className="py-6 text-center text-sm text-muted-foreground">Loading successful deployments…</div>
        ) : candidates.length === 0 ? (
          <div className="rounded-lg border border-dashed border-border px-4 py-6 text-center text-[13px] text-muted-foreground">No previous successful deployment with a stored image is available.</div>
        ) : (
          <div className="max-h-72 space-y-2 overflow-y-auto">
            {candidates.map((d) => (
              <button
                key={d.id}
                type="button"
                onClick={() => setSelected(d.id)}
                className={cn(
                  "flex w-full items-start gap-3 rounded-lg border px-3 py-2.5 text-left transition-colors",
                  selected === d.id ? "border-primary/60 bg-primary/8" : "border-border hover:bg-accent/50",
                )}
              >
                <span className={cn("mt-1 size-3.5 shrink-0 rounded-full border-2", selected === d.id ? "border-primary bg-primary" : "border-input")} />
                <span className="min-w-0 flex-1">
                  <span className="block text-[13px] font-medium">{formatDate(d.created_at)}</span>
                  <span className="mt-0.5 block truncate font-mono text-[11.5px] text-muted-foreground">{d.image_ref}</span>
                  <span className="mt-0.5 block text-[11.5px] text-muted-foreground">
                    {d.trigger} · {formatDuration(d.duration_ms)} · {d.commit_sha ? d.commit_sha.slice(0, 8) : "no commit"}
                  </span>
                </span>
              </button>
            ))}
          </div>
        )}
        <div className="flex justify-end gap-2">
          <Button variant="outline" onClick={() => onOpenChange(false)}>
            Cancel
          </Button>
          <Button onClick={() => mut.mutate()} disabled={!selected} loading={mut.isPending}>
            <RotateCcw /> Roll back
          </Button>
        </div>
      </DialogContent>
    </Dialog>
  );
}

function ApplicationDetail({ id }: { id: string }) {
  const router = useRouter();
  const search = useSearchParams();
  const qc = useQueryClient();
  const { data: me } = useMe();
  const { data: detail, isLoading, error, refetch } = useAppDetail(id);
  const tabParam = search.get("tab");
  const tab = tabParam && TABS.some((t) => t.value === tabParam) ? tabParam : "overview";
  const [editOpen, setEditOpen] = React.useState(false);
  const [rollbackOpen, setRollbackOpen] = React.useState(false);

  const perms = React.useMemo(() => new Set(me?.permissions ?? []), [me]);
  const can = React.useCallback((p: "read" | "deploy" | "operate" | "manage" | "admin") => perms.has(p), [perms]);

  const invalidate = () => {
    void qc.invalidateQueries({ queryKey: ["applications", id] });
    void qc.invalidateQueries({ queryKey: ["applications"] });
    void qc.invalidateQueries({ queryKey: ["deployments"] });
    void qc.invalidateQueries({ queryKey: ["dashboard"] });
  };

  const setTab = (next: string) => {
    router.replace(`/applications/${id}${next === "overview" ? "" : `?tab=${next}`}`, { scroll: false });
  };

  const deployMut = useMutation({
    mutationFn: () => apiPost<{ deployment: { id: string } }>(`/applications/${id}/deploy`),
    onSuccess: () => {
      toast.success("Deployment queued", { description: "Build and rollout progress is shown in the Deployments tab." });
      invalidate();
    },
    onError: (e) => toast.error(errorMessage(e)),
  });
  const actionMut = useMutation({
    mutationFn: (action: string) => apiPost(`/applications/${id}/actions/${action}`),
    onSuccess: (_res, action) => {
      toast.success(action === "stop" ? "Application stopped" : action === "restart" ? "Application restarted" : "Application started");
      invalidate();
    },
    onError: (e) => toast.error(errorMessage(e)),
  });
  const editMut = useMutation({
    mutationFn: (payload: ApplicationPayload) => apiPatch(`/applications/${id}`, payload),
    onSuccess: () => {
      toast.success("Application updated", { description: "Changes take effect on the next deployment." });
      setEditOpen(false);
      invalidate();
    },
  });

  if (isLoading) return <LoadingState label="Loading application…" />;
  if (error || !detail) {
    return (
      <div className="space-y-4">
        <ErrorState error={error ?? new Error("Application not found")} onRetry={() => void refetch()} />
        <Button variant="outline" asChild>
          <Link href="/applications">
            <ArrowLeft /> Back to applications
          </Link>
        </Button>
      </div>
    );
  }

  const app = detail.application;
  const isDeploying = app.status === "deploying" || app.status === "building";
  const primaryDomain = detail.domains[0]?.domain;
  const tabProps = { detail, can, onEditConfig: () => setEditOpen(true), refresh: () => void refetch() };

  return (
    <div className="lk-enter">
      <div className="mb-5">
        <Link href="/applications" className="inline-flex items-center gap-1.5 text-[12.5px] text-muted-foreground transition-colors hover:text-foreground">
          <ArrowLeft className="size-3.5" /> Applications
        </Link>
        <div className="mt-2 flex flex-col gap-4 lg:flex-row lg:items-start lg:justify-between">
          <div className="min-w-0">
            <div className="flex flex-wrap items-center gap-2.5">
              <h1 className="text-[22px] font-semibold leading-tight tracking-[-0.02em]">{app.name}</h1>
              <StatusBadge status={app.status} pulse={isDeploying} />
              {isDeploying ? <span className="text-[12px] text-info">deployment in progress…</span> : null}
            </div>
            <div className="mt-2 flex flex-wrap items-center gap-x-3 gap-y-1.5 text-[12.5px] text-muted-foreground">
              {detail.project ? (
                <Link href={`/projects/${detail.project.id}`} className="hover:text-foreground hover:underline">
                  {detail.project.name}
                </Link>
              ) : null}
              {detail.environment ? <span>/ {detail.environment.name}</span> : null}
              {app.current_image ? <span className="font-mono text-[11.5px]">· {app.current_image}</span> : null}
              {app.last_deployed_at ? <span>· last deployed {timeAgo(app.last_deployed_at)}</span> : null}
            </div>
          </div>
          <div className="flex shrink-0 flex-wrap items-center gap-2">
            {detail.node && app.current_image ? (
              <Button variant="outline" size="sm" asChild>
                <Link href={`/applications/${id}?tab=terminal`}>
                  <SquareTerminal /> Terminal
                </Link>
              </Button>
            ) : null}
            <Button size="sm" onClick={() => deployMut.mutate()} loading={deployMut.isPending || isDeploying} disabled={!can("deploy")}>
              <Rocket /> Deploy
            </Button>
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <Button variant="outline" size="icon-sm" aria-label="More actions">
                  <MoreHorizontal />
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end" className="w-52">
                <DropdownMenuLabel>Lifecycle</DropdownMenuLabel>
                <DropdownMenuItem disabled={!can("operate") || !app.current_image} onSelect={() => actionMut.mutate("start")}>
                  <Play /> Start
                </DropdownMenuItem>
                <DropdownMenuItem disabled={!can("operate") || !app.current_image} onSelect={() => actionMut.mutate("restart")}>
                  <RefreshCw /> Restart
                </DropdownMenuItem>
                <DropdownMenuItem disabled={!can("operate") || !app.current_image} onSelect={() => actionMut.mutate("stop")}>
                  <Square /> Stop
                </DropdownMenuItem>
                <DropdownMenuSeparator />
                <DropdownMenuItem disabled={!can("deploy") || isDeploying} onSelect={() => setRollbackOpen(true)}>
                  <RotateCcw /> Roll back…
                </DropdownMenuItem>
                <DropdownMenuItem
                  onSelect={() => {
                    void copyText(id).then((ok) => (ok ? toast.success("Application ID copied") : toast.error("Could not access the clipboard")));
                  }}
                >
                  <Copy /> Copy ID
                </DropdownMenuItem>
                {primaryDomain ? (
                  <DropdownMenuItem asChild>
                    <a href={`${detail.domains[0]?.ssl_mode === "none" ? "http" : "https"}://${primaryDomain}`} target="_blank" rel="noreferrer noopener">
                      <Globe /> Open {primaryDomain}
                    </a>
                  </DropdownMenuItem>
                ) : null}
                <DropdownMenuSeparator />
                <DropdownMenuItem onSelect={() => setTab("settings")}>
                  <Settings /> Settings & danger zone
                </DropdownMenuItem>
              </DropdownMenuContent>
            </DropdownMenu>
          </div>
        </div>
      </div>

      <Tabs value={tab} onValueChange={setTab}>
        <div className="-mx-4 overflow-x-auto px-4 pb-1 sm:mx-0 sm:px-0">
          <TabsList className="w-max">
            {TABS.map((t) => (
              <TabsTrigger key={t.value} value={t.value}>
                <t.icon className="hidden sm:block" /> {t.label}
              </TabsTrigger>
            ))}
          </TabsList>
        </div>
        <TabsContent value="overview">
          <OverviewTab {...tabProps} />
        </TabsContent>
        <TabsContent value="deployments">
          <DeploymentsTable applicationId={id} />
        </TabsContent>
        <TabsContent value="logs">
          <LogsTab {...tabProps} />
        </TabsContent>
        <TabsContent value="metrics">
          <MetricsTab {...tabProps} />
        </TabsContent>
        <TabsContent value="domains">
          <DomainsTable domains={detail.domains} nodeIp={detail.node?.public_ip} appId={id} can={can} onChanged={() => void refetch()} />
        </TabsContent>
        <TabsContent value="env">
          <EnvTab appId={id} can={can} />
        </TabsContent>
        <TabsContent value="files">
          <FilesTab {...tabProps} />
        </TabsContent>
        <TabsContent value="build">
          <BuildTab {...tabProps} />
        </TabsContent>
        <TabsContent value="workers">
          <WorkersTab {...tabProps} />
        </TabsContent>
        <TabsContent value="storage">
          <StorageTab {...tabProps} />
        </TabsContent>
        <TabsContent value="terminal">
          <TerminalTab {...tabProps} />
        </TabsContent>
        <TabsContent value="settings">
          <SettingsTab {...tabProps} />
        </TabsContent>
      </Tabs>

      <Dialog open={editOpen} onOpenChange={(o) => { if (!o) editMut.reset(); setEditOpen(o); }}>
        <DialogContent size="xl" className="max-h-[92vh]">
          <DialogHeader>
            <DialogTitle>Edit {app.name}</DialogTitle>
            <DialogDescription>Update source, build, runtime, resources and scheduling. Changes apply on the next deployment.</DialogDescription>
          </DialogHeader>
          <ApplicationForm
            mode="edit"
            initial={applicationToPayload(app)}
            onCancel={() => setEditOpen(false)}
            submitting={editMut.isPending}
            serverError={editMut.error}
            onSubmit={async (payload) => {
              await editMut.mutateAsync(payload);
            }}
          />
        </DialogContent>
      </Dialog>

      <RollbackDialog appId={id} open={rollbackOpen} onOpenChange={setRollbackOpen} currentDeploymentId={app.current_deployment_id} onDone={invalidate} />
    </div>
  );
}

export default function ApplicationDetailPage() {
  const params = useParams<{ id: string }>();
  return (
    <React.Suspense fallback={<LoadingState label="Loading application…" />}>
      <ApplicationDetail id={params.id} />
    </React.Suspense>
  );
}

export type { AppDetail };
export { ChevronDown, Select, SelectContent, SelectItem, SelectTrigger, SelectValue, ConfirmDialog };

"use client";

import * as React from "react";
import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowRight, CheckCircle2, Clock, Copy, Plus, Server, ShieldCheck, Terminal } from "lucide-react";
import { toast } from "sonner";
import {
  Alert,
  AlertDescription,
  AlertTitle,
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
  Textarea,
  cn,
  formatMB,
  timeAgo,
} from "@lowkey/ui";
import type { NodeListItem } from "@lowkey/types";
import { UsageBar } from "@/components/charts";
import { CodeBlock } from "@/components/code-block";
import { EmptyState, ErrorState, FormError, LoadingState, PageHeader, StatusBadge } from "@/components/shared";
import { apiGet, apiPost, errorMessage } from "@/lib/api";

interface EnrollmentResult {
  token: string;
  expires_at: string;
  ttl_seconds: number;
  install_command: string;
  note: string;
}

function AddNodeDialog({ open, onOpenChange }: { open: boolean; onOpenChange: (o: boolean) => void }) {
  const qc = useQueryClient();
  const [step, setStep] = React.useState<1 | 2>(1);
  const [form, setForm] = React.useState({ name: "", public_ip: "", private_ip: "", ssh_port: "22", agent_port: "9443", location: "", description: "", tags: "", labels: "" });
  const [error, setError] = React.useState<unknown>(null);
  const [created, setCreated] = React.useState<{ id: string; name: string } | null>(null);
  const [enrollment, setEnrollment] = React.useState<EnrollmentResult | null>(null);

  React.useEffect(() => {
    if (open) {
      setStep(1);
      setForm({ name: "", public_ip: "", private_ip: "", ssh_port: "22", agent_port: "9443", location: "", description: "", tags: "", labels: "" });
      setError(null);
      setCreated(null);
      setEnrollment(null);
    }
  }, [open]);

  const createMut = useMutation({
    mutationFn: async () => {
      const labels: Record<string, string> = {};
      for (const line of form.labels.split("\n")) {
        const t = line.trim();
        if (!t) continue;
        const i = t.indexOf("=");
        if (i > 0) labels[t.slice(0, i).trim()] = t.slice(i + 1).trim();
      }
      const node = await apiPost<{ node: { id: string; name: string } }>("/nodes", {
        name: form.name.trim(),
        public_ip: form.public_ip.trim(),
        private_ip: form.private_ip.trim(),
        ssh_port: Number(form.ssh_port) || 22,
        agent_port: Number(form.agent_port) || 9443,
        location: form.location.trim(),
        description: form.description.trim(),
        tags: form.tags.split(",").map((t) => t.trim()).filter(Boolean),
        labels,
      });
      const enr = await apiPost<EnrollmentResult>(`/nodes/${node.node.id}/enrollment-token`);
      return { node: node.node, enr };
    },
    onSuccess: (res) => {
      setCreated(res.node);
      setEnrollment(res.enr);
      setStep(2);
      void qc.invalidateQueries({ queryKey: ["nodes"] });
    },
    onError: (e) => setError(e),
  });

  const regenerateMut = useMutation({
    mutationFn: () => apiPost<EnrollmentResult>(`/nodes/${created!.id}/enrollment-token`),
    onSuccess: (enr) => {
      setEnrollment(enr);
      toast.success("New enrollment code generated", { description: "The previous code is no longer valid." });
    },
    onError: (e) => toast.error(errorMessage(e)),
  });

  const set = (k: keyof typeof form, v: string) => setForm((f) => ({ ...f, [k]: v }));
  const serverFields = error instanceof Error && "fields" in error ? ((error as { fields?: Record<string, string> }).fields ?? {}) : {};

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent size="lg" className="max-h-[92vh]">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <span className={cn("flex size-6 items-center justify-center rounded-full text-[12px] font-semibold", step === 1 ? "bg-primary text-primary-foreground" : "bg-success/15 text-success")}>{step === 1 ? "1" : <CheckCircle2 className="size-4" />}</span>
            {step === 1 ? "Add worker node" : "Install the agent on your server"}
            <span className="ml-auto text-[12px] font-normal text-muted-foreground">Step {step} of 2</span>
          </DialogTitle>
          <DialogDescription>
            {step === 1 ? "Describe the VPS. The platform never connects to it over SSH and never touches your data automatically." : "Run this command on the server as root. It verifies the host, installs Docker and the agent, and enrolls the node over mutual TLS."}
          </DialogDescription>
        </DialogHeader>

        {step === 1 ? (
          <form
            className="space-y-4"
            onSubmit={(e) => {
              e.preventDefault();
              setError(null);
              createMut.mutate();
            }}
          >
            {error ? <FormError error={error} /> : null}
            <div className="grid gap-4 sm:grid-cols-2">
              <Field label="Node name" htmlFor="node-name" error={serverFields.name} required hint="2–63 characters: letters, digits, dots, dashes, underscores.">
                <Input id="node-name" value={form.name} onChange={(e) => set("name", e.target.value)} placeholder="eu-frankfurt-1" className="font-mono text-[12.5px]" />
              </Field>
              <Field label="Public IPv4 address" htmlFor="node-ip" error={serverFields.public_ip} required>
                <Input id="node-ip" value={form.public_ip} onChange={(e) => set("public_ip", e.target.value)} placeholder="203.0.113.10" className="font-mono text-[12.5px]" />
              </Field>
              <Field label="Private / WireGuard IP (optional)" htmlFor="node-private-ip" error={serverFields.private_ip} hint="Private address used for node-to-node traffic.">
                <Input id="node-private-ip" value={form.private_ip} onChange={(e) => set("private_ip", e.target.value)} placeholder="10.8.0.2" className="font-mono text-[12.5px]" />
              </Field>
              <Field label="Location" htmlFor="node-location" hint="Used by the scheduler for location preferences.">
                <Input id="node-location" value={form.location} onChange={(e) => set("location", e.target.value)} placeholder="e.g. eu-central" />
              </Field>
              <Field label="SSH port" htmlFor="node-ssh" error={serverFields.ssh_port}>
                <Input id="node-ssh" type="number" value={form.ssh_port} onChange={(e) => set("ssh_port", e.target.value)} />
              </Field>
              <Field label="Agent status port" htmlFor="node-agent-port" error={serverFields.agent_port} hint="Loopback-only mTLS status listener on the node (no inbound exposure needed).">
                <Input id="node-agent-port" type="number" value={form.agent_port} onChange={(e) => set("agent_port", e.target.value)} />
              </Field>
              <Field label="Tags" htmlFor="node-tags" hint="Comma separated, e.g. nvme, high-memory, production." className="sm:col-span-2">
                <Input id="node-tags" value={form.tags} onChange={(e) => set("tags", e.target.value)} placeholder="nvme, production" />
              </Field>
              <Field label="Labels" htmlFor="node-labels" hint="One key=value per line. Applications can target labels via node_selector." className="sm:col-span-2">
                <Textarea id="node-labels" rows={2} value={form.labels} onChange={(e) => set("labels", e.target.value)} placeholder="tier=general" className="font-mono text-[12.5px]" />
              </Field>
              <Field label="Description" htmlFor="node-desc" className="sm:col-span-2">
                <Input id="node-desc" value={form.description} onChange={(e) => set("description", e.target.value)} placeholder="Provider, plan, purpose…" />
              </Field>
            </div>
            <DialogFooter>
              <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
                Cancel
              </Button>
              <Button type="submit" loading={createMut.isPending}>
                Create node & generate install command
              </Button>
            </DialogFooter>
          </form>
        ) : (
          <div className="space-y-4">
            <div className="flex items-center gap-2.5 rounded-lg border border-border bg-background/40 px-3.5 py-3">
              <Server className="size-4 text-primary" />
              <div className="min-w-0 flex-1">
                <div className="text-[13px] font-medium">{created?.name}</div>
                <div className="text-[11.5px] text-muted-foreground">Waiting for the agent to enroll and connect…</div>
              </div>
              <Badge variant="warning">Pending enrollment</Badge>
            </div>

            <div>
              <div className="mb-1.5 flex items-center justify-between">
                <span className="text-[12.5px] font-medium">Enrollment command</span>
                <span className="inline-flex items-center gap-1 text-[11.5px] text-muted-foreground">
                  <Clock className="size-3" /> single-use code · expires {enrollment ? timeAgo(enrollment.expires_at) : "soon"}
                </span>
              </div>
              <CodeBlock code={enrollment?.install_command ?? ""} wrap maxHeight={150} />
            </div>

            <div className="grid gap-3 sm:grid-cols-3">
              {[
                { icon: ShieldCheck, title: "Short-lived, single-use", text: "The code is exchanged once for a node certificate; the private key is generated on the node." },
                { icon: Terminal, title: "Ubuntu 22.04 / 24.04", text: "The installer verifies the OS, architecture, resources, ports and installs Docker + the Go agent." },
                { icon: Server, title: "No inbound agent port", text: "The agent dials the control plane gateway over outbound mTLS (port 8443)." },
              ].map((f) => (
                <div key={f.title} className="rounded-lg border border-border/70 bg-background/40 p-3">
                  <f.icon className="size-4 text-primary" />
                  <div className="mt-2 text-[12.5px] font-medium">{f.title}</div>
                  <div className="mt-0.5 text-[11.5px] leading-relaxed text-muted-foreground">{f.text}</div>
                </div>
              ))}
            </div>

            <Alert>
              <div>
                <AlertTitle>Keep the code out of logs and shell history</AlertTitle>
                <AlertDescription>
                  Prefer piping the installer to bash as shown. You can also download the script and pass the code via <code className="font-mono">--enroll-file</code> to keep it out of process arguments.
                </AlertDescription>
              </div>
            </Alert>

            <DialogFooter className="sm:justify-between">
              <Button type="button" variant="outline" onClick={() => regenerateMut.mutate()} loading={regenerateMut.isPending}>
                <Copy /> Generate a new code
              </Button>
              <div className="flex gap-2">
                <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
                  Close
                </Button>
                {created ? (
                  <Button asChild onClick={() => onOpenChange(false)}>
                    <Link href={`/nodes/${created.id}`}>
                      Open node <ArrowRight />
                    </Link>
                  </Button>
                ) : null}
              </div>
            </DialogFooter>
          </div>
        )}
      </DialogContent>
    </Dialog>
  );
}

function NodeCard({ node }: { node: NodeListItem }) {
  const u = node.usage;
  return (
    <Card className="group flex flex-col p-5 transition-colors hover:border-primary/40">
      <div className="flex items-start justify-between gap-3">
        <Link href={`/nodes/${node.id}`} className="flex min-w-0 items-center gap-3">
          <span className={cn("flex size-10 shrink-0 items-center justify-center rounded-xl border", node.status === "online" ? "border-success/25 bg-success/10 text-success" : node.status === "offline" ? "border-destructive/25 bg-destructive/10 text-destructive" : "border-border bg-background/60 text-muted-foreground")}>
            <Server className="size-5" />
          </span>
          <span className="min-w-0">
            <span className="flex flex-wrap items-center gap-2">
              <span className="truncate text-[15px] font-semibold tracking-tight group-hover:text-primary">{node.name}</span>
              <StatusBadge status={node.status} pulse={node.status === "online"} />
            </span>
            <span className="mt-0.5 block truncate text-[12px] text-muted-foreground">
              {node.public_ip}
              {node.private_ip ? ` · ${node.private_ip}` : ""}
              {node.location ? ` · ${node.location}` : ""}
            </span>
          </span>
        </Link>
        <Badge variant="outline" className="shrink-0">
          {node.agent_version ?? "not enrolled"}
        </Badge>
      </div>

      {node.maintenance_mode || node.drain || !node.schedulable || node.status === "disabled" ? (
        <div className="mt-3 flex flex-wrap gap-1.5">
          {node.maintenance_mode ? <Badge variant="warning">Maintenance mode</Badge> : null}
          {node.drain ? <Badge variant="warning">Draining</Badge> : null}
          {!node.schedulable ? <Badge variant="outline">Not schedulable</Badge> : null}
          {node.status === "disabled" ? <Badge variant="destructive">Disabled</Badge> : null}
        </div>
      ) : null}

      <div className="mt-4 grid grid-cols-2 gap-x-5 gap-y-3">
        <UsageBar label="CPU" used={u?.cpu_percent ?? 0} total={100} />
        <UsageBar label="Memory" used={u?.mem_used_mb} total={u?.mem_total_mb} format="mb" />
        <UsageBar label="Disk" used={u?.disk_used_mb} total={u?.disk_total_mb} format="mb" className="col-span-2" />
      </div>

      <div className="mt-4 grid grid-cols-3 gap-2 border-t border-border/60 pt-4 text-[12px]">
        <div>
          <div className="text-muted-foreground">Applications</div>
          <div className="mt-0.5 font-mono text-[13px] font-medium">{node.app_count}</div>
        </div>
        <div>
          <div className="text-muted-foreground">Databases</div>
          <div className="mt-0.5 font-mono text-[13px] font-medium">{node.database_count}</div>
        </div>
        <div>
          <div className="text-muted-foreground">Containers</div>
          <div className="mt-0.5 font-mono text-[13px] font-medium">{u?.running_containers !== null && u?.running_containers !== undefined ? `${u.running_containers}/${u.container_count ?? 0}` : "—"}</div>
        </div>
      </div>
      <div className="mt-3 flex items-center justify-between text-[11.5px] text-muted-foreground">
        <span>
          {u?.cpu_percent !== null && u?.cpu_percent !== undefined ? `${u.cpu_percent.toFixed(0)}% CPU · ${formatMB(u.mem_used_mb ?? 0)} RAM · ${node.cpu_cores ?? "?"} vCPU` : "Waiting for metrics"}
        </span>
        <span>{node.last_heartbeat_at ? `heartbeat ${timeAgo(node.last_heartbeat_at)}` : "never connected"}</span>
      </div>
    </Card>
  );
}

function NodesContent() {
  const router = useRouter();
  const params = useSearchParams();
  const [addOpen, setAddOpen] = React.useState(params.get("new") === "1");
  React.useEffect(() => {
    if (params.get("new") === "1") setAddOpen(true);
  }, [params]);
  const closeAdd = (o: boolean) => {
    setAddOpen(o);
    if (!o && params.get("new")) router.replace("/nodes");
  };

  const { data, isLoading, error, refetch } = useQuery({ queryKey: ["nodes"], queryFn: () => apiGet<{ nodes: NodeListItem[] }>("/nodes"), refetchInterval: 10_000 });
  const nodes = data?.nodes ?? [];
  const online = nodes.filter((n) => n.status === "online").length;

  return (
    <div className="lk-enter">
      <PageHeader
        title="Servers / Nodes"
        description="Worker nodes are independent VPS servers running the L0wkey agent. Deployments, databases and workers are scheduled onto them based on real capacity and health."
        actions={
          <Button onClick={() => setAddOpen(true)}>
            <Plus /> Add node
          </Button>
        }
      />

      {error ? (
        <ErrorState error={error} onRetry={() => void refetch()} />
      ) : isLoading ? (
        <LoadingState label="Loading nodes…" />
      ) : nodes.length === 0 ? (
        <EmptyState
          icon={Server}
          title="No worker nodes yet"
          description="Add your first VPS: describe the server, copy the one-time install command onto it, and it will enroll itself over mutual TLS in under two minutes."
          action={
            <Button onClick={() => setAddOpen(true)}>
              <Plus /> Add your first node
            </Button>
          }
        />
      ) : (
        <>
          <div className="mb-4 flex items-center gap-2 text-[13px] text-muted-foreground">
            <span className="inline-flex items-center gap-1.5 rounded-md border border-border bg-card px-2.5 py-1">
              <span className="size-1.5 rounded-full bg-success" /> {online} online
            </span>
            <span className="inline-flex items-center gap-1.5 rounded-md border border-border bg-card px-2.5 py-1">
              <span className={cn("size-1.5 rounded-full", nodes.length - online > 0 ? "bg-warning" : "bg-muted-foreground/40")} /> {nodes.length - online} not online
            </span>
            <span className="ml-auto">Metrics refresh automatically every 10 seconds</span>
          </div>
          <div className="lk-stagger grid gap-4 lg:grid-cols-2">
            {nodes.map((n) => (
              <NodeCard key={n.id} node={n} />
            ))}
          </div>
        </>
      )}

      <AddNodeDialog open={addOpen} onOpenChange={closeAdd} />
    </div>
  );
}

export default function NodesPage() {
  return (
    <React.Suspense fallback={null}>
      <NodesContent />
    </React.Suspense>
  );
}

export { Copy };

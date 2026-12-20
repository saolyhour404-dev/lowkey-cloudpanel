"use client";

import * as React from "react";
import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Flame, Plus, RefreshCw, ShieldAlert, Trash2, Zap } from "lucide-react";
import { toast } from "sonner";
import {
  Alert,
  AlertDescription,
  AlertTitle,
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
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@lowkey/ui";
import type { FirewallRule, NodeListItem } from "@lowkey/types";
import { CodeBlock } from "@/components/code-block";
import { ConfirmDialog, EmptyState, ErrorState, FormError, PageHeader, RelativeTime, StatusBadge, TableSkeleton } from "@/components/shared";
import { apiDelete, apiGet, apiPost, errorMessage, qs } from "@/lib/api";

interface FirewallResponse {
  rules: FirewallRule[];
  node?: { id: string; name: string; ssh_port: number; connected: boolean };
  status?: { ufw_installed: boolean; active: boolean; raw: string };
}

function FirewallContent() {
  const router = useRouter();
  const params = useSearchParams();
  const qc = useQueryClient();
  const [nodeId, setNodeId] = React.useState(params.get("node") ?? "");
  const [addOpen, setAddOpen] = React.useState(false);
  const [applyOpen, setApplyOpen] = React.useState(false);
  const [deleting, setDeleting] = React.useState<FirewallRule | null>(null);
  const [form, setForm] = React.useState({ name: "", action: "allow", protocol: "tcp", port_start: "", port_end: "", source: "any" });
  const [formError, setFormError] = React.useState<unknown>(null);

  const { data: me } = useQuery({ queryKey: ["me"], queryFn: () => apiGet<{ permissions: string[] }>("/auth/me"), staleTime: 30_000 });
  const can = (p: string) => (me?.permissions ?? []).includes(p);
  const { data: nodesData } = useQuery({ queryKey: ["nodes"], queryFn: () => apiGet<{ nodes: NodeListItem[] }>("/nodes") });
  const nodes = nodesData?.nodes ?? [];

  React.useEffect(() => {
    const list = nodesData?.nodes ?? [];
    if (!nodeId && list.length > 0) setNodeId(list[0].id);
  }, [nodesData, nodeId]);

  const { data, isLoading, error, refetch, isFetching } = useQuery({
    queryKey: ["firewall", nodeId],
    queryFn: () => apiGet<FirewallResponse>(`/firewall${qs({ node_id: nodeId })}`),
    enabled: !!nodeId,
    refetchInterval: 20_000,
  });

  const invalidate = () => void qc.invalidateQueries({ queryKey: ["firewall", nodeId] });
  const addMut = useMutation({
    mutationFn: () =>
      apiPost("/firewall/rules", {
        node_id: nodeId,
        name: form.name.trim(),
        action: form.action,
        protocol: form.protocol,
        port_start: Number(form.port_start),
        port_end: Number(form.port_end || form.port_start),
        source: form.source.trim() || "any",
        enabled: true,
      }),
    onSuccess: () => {
      toast.success("Rule added", { description: "Apply the ruleset to activate it on the node." });
      setAddOpen(false);
      invalidate();
    },
    onError: (e) => setFormError(e),
  });
  const deleteMut = useMutation({
    mutationFn: (id: string) => apiDelete(`/firewall/rules/${id}`),
    onSuccess: () => {
      toast.success("Rule deleted", { description: "Apply the ruleset to update the node firewall." });
      setDeleting(null);
      invalidate();
    },
    onError: (e) => {
      toast.error(errorMessage(e));
      setDeleting(null);
    },
  });
  const applyMut = useMutation({
    mutationFn: () => apiPost<{ applied_rules: number }>(`/firewall/nodes/${nodeId}/apply`),
    onSuccess: (res) => {
      toast.success("Firewall applied", { description: `${res.applied_rules} rules active. SSH, HTTP and HTTPS stay reachable.` });
      setApplyOpen(false);
      invalidate();
    },
    onError: (e) => {
      toast.error(errorMessage(e));
      setApplyOpen(false);
    },
  });

  const rules = data?.rules ?? [];
  const node = data?.node;
  const status = data?.status;
  const fields = formError instanceof Error && "fields" in formError ? ((formError as { fields?: Record<string, string> }).fields ?? {}) : {};

  return (
    <div className="lk-enter">
      <PageHeader
        title="Firewall"
        description="Manage host firewall rules on worker nodes through the agent. Rules are validated twice (control plane + agent) and applied with direct ufw arguments — never shell strings."
        actions={
          <>
            <Select value={nodeId || undefined} onValueChange={(v) => { setNodeId(v); router.replace(`/firewall?node=${v}`); }}>
              <SelectTrigger className="w-52">
                <SelectValue placeholder="Select a node" />
              </SelectTrigger>
              <SelectContent>
                {nodes.map((n) => (
                  <SelectItem key={n.id} value={n.id}>
                    {n.name} · {n.status}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
            <Button variant="outline" size="sm" onClick={() => void refetch()} loading={isFetching} disabled={!nodeId}>
              <RefreshCw /> Refresh
            </Button>
          </>
        }
      />

      {nodes.length === 0 ? (
        <EmptyState icon={Flame} title="No nodes to protect" description="Add a worker node first, then configure its firewall here." action={<Button asChild><Link href="/nodes?new=1">Add node</Link></Button>} />
      ) : error ? (
        <ErrorState error={error} onRetry={() => void refetch()} />
      ) : isLoading || !nodeId ? (
        <TableSkeleton rows={4} cols={4} />
      ) : (
        <div className="space-y-5">
          <div className="grid gap-5 lg:grid-cols-3">
            <Card className="lg:col-span-2">
              <CardHeader className="flex-row items-start justify-between gap-3">
                <div>
                  <CardTitle className="flex items-center gap-2 text-[14px]">
                    <Flame className="size-4 text-primary" /> Firewall status · {node?.name}
                  </CardTitle>
                  <CardDescription>
                    SSH port {node?.ssh_port} and ports 22, 80, 443 are always allowed. Applying resets UFW and installs the platform-managed ruleset, replacing any manual rules.
                  </CardDescription>
                </div>
                <div className="flex shrink-0 gap-2">
                  <Button
                    variant="outline"
                    size="sm"
                    onClick={() => {
                      setFormError(null);
                      setForm({ name: "", action: "allow", protocol: "tcp", port_start: "", port_end: "", source: "any" });
                      setAddOpen(true);
                    }}
                    disabled={!can("manage")}
                  >
                    <Plus /> Add rule
                  </Button>
                  <Button size="sm" onClick={() => setApplyOpen(true)} disabled={!can("operate") || !node?.connected || !status?.ufw_installed}>
                    <Zap /> Apply rules
                  </Button>
                </div>
              </CardHeader>
              <CardHeader className="pt-0">
                {status ? (
                  status.ufw_installed ? (
                    <div className="flex flex-wrap items-center gap-2">
                      <Badge variant={status.active ? "success" : "warning"}>{status.active ? "UFW active" : "UFW inactive — apply rules to enable"}</Badge>
                      <Badge variant="outline">{node?.connected ? "agent connected" : "agent offline"}</Badge>
                    </div>
                  ) : (
                    <Alert variant="warning">
                      <div>
                        <AlertTitle>UFW is not installed on this node</AlertTitle>
                        <AlertDescription>Install ufw on the server (apt-get install ufw) and reconnect the agent to manage firewall rules from the panel.</AlertDescription>
                      </div>
                    </Alert>
                  )
                ) : null}
              </CardHeader>
            </Card>
            <Card>
              <CardHeader>
                <CardTitle className="text-[14px]">How applying works</CardTitle>
              </CardHeader>
              <CardContent className="space-y-2 text-[12.5px] leading-relaxed text-muted-foreground">
                <p>1. The agent validates every rule (action, protocol, ports, CIDR source) and rejects anything that could block SSH.</p>
                <p>2. It resets UFW, sets default deny incoming / allow outgoing, allows SSH, 80 and 443, then adds your rules.</p>
                <p>3. UFW is enabled with the complete ruleset already in place, so there is no lockout window.</p>
                <p className="text-warning">Non-platform rules you added manually on the server are replaced.</p>
              </CardContent>
            </Card>
          </div>

          <Card>
            <CardHeader>
              <CardTitle className="text-[14px]">Rules</CardTitle>
              <CardDescription>{rules.length} rule{rules.length === 1 ? "" : "s"} defined for this node</CardDescription>
            </CardHeader>
            <div className="px-0 pb-0">
              {rules.length === 0 ? (
                <EmptyState
                  icon={Flame}
                  title="No custom rules"
                  description="Only SSH, HTTP and HTTPS are open. Add rules to allow databases, game servers or restrict management ports to specific IP ranges."
                  action={<Button onClick={() => { setForm({ name: "", action: "allow", protocol: "tcp", port_start: "", port_end: "", source: "any" }); setAddOpen(true); }}><Plus /> Add rule</Button>}
                  className="m-4 mt-0 border-0"
                />
              ) : (
                <div className="overflow-x-auto">
                  <table className="w-full text-left text-[13px]">
                    <thead>
                      <tr className="border-y border-border/70 text-[11px] uppercase tracking-wider text-muted-foreground">
                        <th className="px-5 py-2.5 font-medium">Rule</th>
                        <th className="px-3 py-2.5 font-medium">Action</th>
                        <th className="px-3 py-2.5 font-medium">Ports</th>
                        <th className="px-3 py-2.5 font-medium">Protocol</th>
                        <th className="px-3 py-2.5 font-medium">Source</th>
                        <th className="hidden px-3 py-2.5 font-medium lg:table-cell">Created</th>
                        <th className="px-5 py-2.5 text-right font-medium">Actions</th>
                      </tr>
                    </thead>
                    <tbody>
                      {rules.map((r) => (
                        <tr key={r.id} className="border-b border-border/50 last:border-0 hover:bg-muted/30">
                          <td className="px-5 py-2.5 font-medium">{r.name || "—"}</td>
                          <td className="px-3 py-2.5">
                            <Badge variant={r.action === "allow" ? "success" : r.action === "limit" ? "info" : "destructive"}>{r.action}</Badge>
                          </td>
                          <td className="px-3 py-2.5 font-mono text-[12px]">{r.port_start === r.port_end ? r.port_start : `${r.port_start}:${r.port_end}`}</td>
                          <td className="px-3 py-2.5 font-mono text-[12px] uppercase">{r.protocol}</td>
                          <td className="px-3 py-2.5 font-mono text-[12px]">{r.source}</td>
                          <td className="hidden px-3 py-2.5 text-muted-foreground lg:table-cell">
                            <RelativeTime value={r.created_at} />
                          </td>
                          <td className="px-5 py-2.5 text-right">
                            <Button variant="ghost" size="icon-sm" className="hover:text-destructive" onClick={() => setDeleting(r)} disabled={!can("manage")} aria-label="Delete rule">
                              <Trash2 />
                            </Button>
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
            </div>
          </Card>

          {status?.ufw_installed ? (
            <Card>
              <CardHeader className="flex-row items-center justify-between">
                <div>
                  <CardTitle className="text-[14px]">Live UFW status</CardTitle>
                  <CardDescription>Output of <code className="font-mono">ufw status verbose</code> on the node</CardDescription>
                </div>
                <StatusBadge status={status.active ? "active" : "inactive"} label={status.active ? "active" : "inactive"} />
              </CardHeader>
              <div className="px-5 pb-5">
                <CodeBlock code={status.raw || "(no output)"} maxHeight={240} />
              </div>
            </Card>
          ) : null}
        </div>
      )}

      <Dialog open={addOpen} onOpenChange={setAddOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Add firewall rule</DialogTitle>
            <DialogDescription>Rules are stored in the platform and pushed to the node when you click Apply rules.</DialogDescription>
          </DialogHeader>
          <form
            className="space-y-4"
            onSubmit={(e) => {
              e.preventDefault();
              setFormError(null);
              addMut.mutate();
            }}
          >
            {formError ? <FormError error={formError} /> : null}
            <Field label="Name (optional)" htmlFor="fw-name" error={fields.name}>
              <Input id="fw-name" value={form.name} onChange={(e) => setForm((s) => ({ ...s, name: e.target.value }))} placeholder="e.g. PostgreSQL from office" />
            </Field>
            <div className="grid gap-4 sm:grid-cols-2">
              <Field label="Action" error={fields.action}>
                <Select value={form.action} onValueChange={(v) => setForm((s) => ({ ...s, action: v }))}>
                  <SelectTrigger>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="allow">Allow</SelectItem>
                    <SelectItem value="limit">Limit (rate-limited allow)</SelectItem>
                    <SelectItem value="deny">Deny</SelectItem>
                  </SelectContent>
                </Select>
              </Field>
              <Field label="Protocol" error={fields.protocol}>
                <Select value={form.protocol} onValueChange={(v) => setForm((s) => ({ ...s, protocol: v }))}>
                  <SelectTrigger>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="tcp">TCP</SelectItem>
                    <SelectItem value="udp">UDP</SelectItem>
                  </SelectContent>
                </Select>
              </Field>
              <Field label="Port (or start of range)" htmlFor="fw-port" error={fields.port_start} required>
                <Input id="fw-port" type="number" min={1} max={65535} value={form.port_start} onChange={(e) => setForm((s) => ({ ...s, port_start: e.target.value }))} placeholder="5432" />
              </Field>
              <Field label="End port (optional)" htmlFor="fw-port-end" error={fields.port_end}>
                <Input id="fw-port-end" type="number" min={1} max={65535} value={form.port_end} onChange={(e) => setForm((s) => ({ ...s, port_end: e.target.value }))} placeholder="5432" />
              </Field>
              <Field label="Source" htmlFor="fw-source" error={fields.source} hint="'any', a single IP or a CIDR range such as 203.0.113.0/24" className="sm:col-span-2">
                <Input id="fw-source" value={form.source} onChange={(e) => setForm((s) => ({ ...s, source: e.target.value }))} placeholder="any" className="font-mono text-[12.5px]" />
              </Field>
            </div>
            <Alert>
              <div>
                <AlertDescription>Rules that would block SSH (port 22 or the node&apos;s SSH port) are rejected on both the control plane and the agent.</AlertDescription>
              </div>
            </Alert>
            <DialogFooter>
              <Button type="button" variant="outline" onClick={() => setAddOpen(false)}>
                Cancel
              </Button>
              <Button type="submit" loading={addMut.isPending} disabled={!form.port_start}>
                Add rule
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      <ConfirmDialog
        open={applyOpen}
        onOpenChange={setApplyOpen}
        title={`Apply firewall to ${node?.name}?`}
        description="UFW on the node is reset and replaced with the platform-managed ruleset: default deny incoming, allow outgoing plus SSH, 80, 443 and the rules listed above. Existing manual UFW rules are removed."
        confirmLabel="Apply firewall"
        loading={applyMut.isPending}
        onConfirm={() => applyMut.mutate()}
      >
        <Alert variant="warning">
          <div>
            <AlertTitle className="flex items-center gap-1.5">
              <ShieldAlert className="size-4" /> Make sure you have console access
            </AlertTitle>
            <AlertDescription>SSH stays allowed, but keep your provider&apos;s web console available as a safety net when changing firewall rules.</AlertDescription>
          </div>
        </Alert>
      </ConfirmDialog>

      <ConfirmDialog
        open={!!deleting}
        onOpenChange={(o) => !o && setDeleting(null)}
        title={`Delete rule ${deleting?.name || `${deleting?.port_start}${deleting?.port_end !== deleting?.port_start ? `:${deleting?.port_end}` : ""}/${deleting?.protocol}`}?`}
        description="The rule is removed from the platform. The node firewall is updated the next time you apply rules."
        confirmLabel="Delete rule"
        destructive
        loading={deleteMut.isPending}
        onConfirm={() => deleting && deleteMut.mutate(deleting.id)}
      />
    </div>
  );
}

export default function FirewallPage() {
  return (
    <React.Suspense fallback={null}>
      <FirewallContent />
    </React.Suspense>
  );
}

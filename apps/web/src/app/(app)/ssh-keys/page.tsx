"use client";

import * as React from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { KeyRound, Plus, RefreshCw, Server, Trash2 } from "lucide-react";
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
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  Textarea,
  timeAgo,
} from "@lowkey/ui";
import type { NodeListItem, SSHKey } from "@lowkey/types";
import { ConfirmDialog, EmptyState, ErrorState, FormError, PageHeader, TableSkeleton } from "@/components/shared";
import { apiDelete, apiGet, apiPost, errorMessage } from "@/lib/api";

export default function SSHKeysPage() {
  const qc = useQueryClient();
  const [addOpen, setAddOpen] = React.useState(false);
  const [syncKey, setSyncKey] = React.useState<SSHKey | null>(null);
  const [syncNode, setSyncNode] = React.useState("");
  const [deleting, setDeleting] = React.useState<SSHKey | null>(null);
  const [form, setForm] = React.useState({ name: "", public_key: "", private_key: "" });
  const [formError, setFormError] = React.useState<unknown>(null);

  const { data: me } = useQuery({ queryKey: ["me"], queryFn: () => apiGet<{ permissions: string[] }>("/auth/me"), staleTime: 30_000 });
  const can = (p: string) => (me?.permissions ?? []).includes(p);

  const { data, isLoading, error, refetch, isFetching } = useQuery({ queryKey: ["ssh-keys"], queryFn: () => apiGet<{ ssh_keys: SSHKey[] }>("/ssh-keys") });
  const { data: nodesData } = useQuery({ queryKey: ["nodes"], queryFn: () => apiGet<{ nodes: NodeListItem[] }>("/nodes") });
  const keys = data?.ssh_keys ?? [];
  const nodes = (nodesData?.nodes ?? []).filter((n) => n.connected);

  const addMut = useMutation({
    mutationFn: () => apiPost<{ ssh_key: SSHKey }>("/ssh-keys", { name: form.name.trim(), public_key: form.public_key.trim(), private_key: form.private_key.trim() }),
    onSuccess: (res) => {
      toast.success("SSH key added", { description: `Fingerprint ${res.ssh_key.fingerprint}` });
      setAddOpen(false);
      void qc.invalidateQueries({ queryKey: ["ssh-keys"] });
    },
    onError: (e) => setFormError(e),
  });
  const deleteMut = useMutation({
    mutationFn: (id: string) => apiDelete(`/ssh-keys/${id}`),
    onSuccess: () => {
      toast.success("SSH key deleted");
      setDeleting(null);
      void qc.invalidateQueries({ queryKey: ["ssh-keys"] });
    },
    onError: (e) => {
      toast.error(errorMessage(e));
      setDeleting(null);
    },
  });
  const syncMut = useMutation({
    mutationFn: () => apiPost<{ synced_keys: number; target_user: string }>("/ssh-keys/sync", { node_id: syncNode }),
    onSuccess: (res) => {
      toast.success("SSH keys synced", { description: `${res.synced_keys} key(s) written to /home/${res.target_user}/.ssh/authorized_keys.` });
      setSyncKey(null);
      setSyncNode("");
    },
    onError: (e) => toast.error(errorMessage(e)),
  });

  const fields = formError instanceof Error && "fields" in formError ? ((formError as { fields?: Record<string, string> }).fields ?? {}) : {};

  return (
    <div className="lk-enter">
      <PageHeader
        title="SSH Keys"
        description="Central registry of administrator SSH public keys. Keys can be synced to the managed deploy user on worker nodes; private keys are encrypted at rest and never returned by the API."
        actions={
          <>
            <Button variant="outline" size="sm" onClick={() => void refetch()} loading={isFetching}>
              <RefreshCw /> Refresh
            </Button>
            <Button size="sm" onClick={() => { setForm({ name: "", public_key: "", private_key: "" }); setFormError(null); setAddOpen(true); }} disabled={!can("manage")}>
              <Plus /> Add SSH key
            </Button>
          </>
        }
      />

      {error ? (
        <ErrorState error={error} onRetry={() => void refetch()} />
      ) : isLoading ? (
        <TableSkeleton rows={3} cols={4} />
      ) : keys.length === 0 ? (
        <EmptyState
          icon={KeyRound}
          title="No SSH keys stored"
          description="Add OpenSSH public keys (ssh-ed25519, ssh-rsa, ecdsa-sha2-…) to keep an inventory of who can access your servers and sync them to nodes."
          action={<Button onClick={() => { setForm({ name: "", public_key: "", private_key: "" }); setAddOpen(true); }}><Plus /> Add SSH key</Button>}
        />
      ) : (
        <Card>
          <div className="overflow-x-auto">
            <table className="w-full text-left text-[13px]">
              <thead>
                <tr className="border-b border-border/70 text-[11px] uppercase tracking-wider text-muted-foreground">
                  <th className="px-4 py-2.5 font-medium">Key</th>
                  <th className="px-3 py-2.5 font-medium">Fingerprint (SHA-256)</th>
                  <th className="hidden px-3 py-2.5 font-medium xl:table-cell">Public key</th>
                  <th className="px-3 py-2.5 font-medium">Type</th>
                  <th className="hidden px-3 py-2.5 font-medium lg:table-cell">Added</th>
                  <th className="px-4 py-2.5 text-right font-medium">Actions</th>
                </tr>
              </thead>
              <tbody>
                {keys.map((k) => (
                  <tr key={k.id} className="border-b border-border/50 last:border-0 hover:bg-muted/30">
                    <td className="px-4 py-3 font-medium">{k.name}</td>
                    <td className="px-3 py-3">
                      <span className="font-mono text-[11.5px]">{k.fingerprint}</span>
                    </td>
                    <td className="hidden max-w-[260px] px-3 py-3 xl:table-cell">
                      <span className="block truncate font-mono text-[11px] text-muted-foreground">{k.public_key}</span>
                    </td>
                    <td className="px-3 py-3">
                      {k.has_private_key ? <Badge variant="secondary">public + private</Badge> : <Badge variant="outline">public only</Badge>}
                    </td>
                    <td className="hidden px-3 py-3 text-muted-foreground lg:table-cell">{timeAgo(k.created_at)}</td>
                    <td className="px-4 py-3">
                      <div className="flex justify-end gap-1.5">
                        <Button variant="outline" size="sm" disabled={!can("operate") || nodes.length === 0} onClick={() => { setSyncNode(""); setSyncKey(k); }}>
                          <Server /> Sync to node
                        </Button>
                        <Button variant="ghost" size="icon-sm" className="hover:text-destructive" onClick={() => setDeleting(k)} disabled={!can("manage")} aria-label="Delete key">
                          <Trash2 />
                        </Button>
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </Card>
      )}

      <Alert className="mt-5">
        <div>
          <AlertTitle>How syncing works</AlertTitle>
          <AlertDescription>
            Syncing writes every stored public key to <code className="rounded bg-muted px-1 font-mono text-[11.5px]">/home/lowkey/.ssh/authorized_keys</code> for the managed deploy user on the selected node (mode 0600, owned by that user). Keys are re-parsed by the agent and options/comments are stripped, so only the raw key material is authorized. The control plane never connects over SSH itself.
          </AlertDescription>
        </div>
      </Alert>

      <Dialog open={addOpen} onOpenChange={setAddOpen}>
        <DialogContent size="lg" className="max-h-[92vh]">
          <DialogHeader>
            <DialogTitle>Add SSH key</DialogTitle>
            <DialogDescription>Paste an OpenSSH public key. A matching private key is optional and only stored encrypted for reference.</DialogDescription>
          </DialogHeader>
          <form className="space-y-4" onSubmit={(e) => { e.preventDefault(); setFormError(null); addMut.mutate(); }}>
            {formError ? <FormError error={formError} /> : null}
            <Field label="Name" htmlFor="ssh-name" error={fields.name} required>
              <Input id="ssh-name" value={form.name} onChange={(e) => setForm((s) => ({ ...s, name: e.target.value }))} placeholder="e.g. Alex — MacBook Pro" />
            </Field>
            <Field label="Public key" htmlFor="ssh-pub" error={fields.public_key} required hint="Contents of ~/.ssh/id_ed25519.pub (single line).">
              <Textarea id="ssh-pub" rows={3} value={form.public_key} onChange={(e) => setForm((s) => ({ ...s, public_key: e.target.value }))} placeholder="ssh-ed25519 AAAA… alex@laptop" className="font-mono text-[12px]" />
            </Field>
            <Field label="Private key (optional)" htmlFor="ssh-priv" error={fields.private_key} hint="Unencrypted PEM/OpenSSH private key. Encrypted at rest; never returned by the API.">
              <Textarea id="ssh-priv" rows={3} value={form.private_key} onChange={(e) => setForm((s) => ({ ...s, private_key: e.target.value }))} placeholder="-----BEGIN OPENSSH PRIVATE KEY-----" className="font-mono text-[12px]" />
            </Field>
            <DialogFooter>
              <Button type="button" variant="outline" onClick={() => setAddOpen(false)}>
                Cancel
              </Button>
              <Button type="submit" loading={addMut.isPending}>
                Add key
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      <Dialog open={!!syncKey} onOpenChange={(o) => !o && setSyncKey(null)}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Sync SSH keys to a node</DialogTitle>
            <DialogDescription>
              All {keys.length} stored public key{keys.length === 1 ? "" : "s"} are written to the deploy user&apos;s authorized_keys file on the selected node. Existing entries from this platform are replaced.
            </DialogDescription>
          </DialogHeader>
          <Field label="Node" hint={nodes.length === 0 ? "No connected nodes available." : "Only nodes with a connected agent can be synced."}>
            <Select value={syncNode || undefined} onValueChange={setSyncNode}>
              <SelectTrigger>
                <SelectValue placeholder="Select a node" />
              </SelectTrigger>
              <SelectContent>
                {nodes.map((n) => (
                  <SelectItem key={n.id} value={n.id}>
                    {n.name} · {n.public_ip}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </Field>
          <DialogFooter>
            <Button variant="outline" onClick={() => setSyncKey(null)}>
              Cancel
            </Button>
            <Button onClick={() => syncMut.mutate()} loading={syncMut.isPending} disabled={!syncNode}>
              <Server /> Sync keys
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <ConfirmDialog
        open={!!deleting}
        onOpenChange={(o) => !o && setDeleting(null)}
        title={`Delete SSH key ${deleting?.name ?? ""}?`}
        description="The key is removed from the registry. Run sync again on nodes to revoke it from their authorized_keys files."
        confirmLabel="Delete key"
        destructive
        loading={deleteMut.isPending}
        onConfirm={() => deleting && deleteMut.mutate(deleting.id)}
      />
    </div>
  );
}

"use client";

import * as React from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Activity, KeyRound, Package, Pencil, Plus, RefreshCw, Trash2 } from "lucide-react";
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
  timeAgo,
} from "@lowkey/ui";
import type { Registry } from "@lowkey/types";
import { ConfirmDialog, EmptyState, ErrorState, FormError, PageHeader, TableSkeleton } from "@/components/shared";
import { apiDelete, apiGet, apiPatch, apiPost, errorMessage } from "@/lib/api";

interface RegistryForm {
  name: string;
  url: string;
  username: string;
  password: string;
}

function RegistryDialog({ open, onOpenChange, editing }: { open: boolean; onOpenChange: (o: boolean) => void; editing: Registry | null }) {
  const qc = useQueryClient();
  const [form, setForm] = React.useState<RegistryForm>({ name: "", url: "", username: "", password: "" });
  const [error, setError] = React.useState<unknown>(null);

  React.useEffect(() => {
    if (open) {
      setForm(editing ? { name: editing.name, url: editing.url, username: editing.username, password: "" } : { name: "", url: "", username: "", password: "" });
      setError(null);
    }
  }, [open, editing]);

  const mut = useMutation({
    mutationFn: () => {
      const body = { name: form.name.trim(), url: form.url.trim(), username: form.username.trim(), password: form.password };
      return editing ? apiPatch(`/registries/${editing.id}`, body) : apiPost("/registries", body);
    },
    onSuccess: () => {
      toast.success(editing ? "Registry updated" : "Registry added", { description: "Credentials are encrypted at rest and sent to nodes only when pulling images." });
      void qc.invalidateQueries({ queryKey: ["registries"] });
      onOpenChange(false);
    },
    onError: (e) => setError(e),
  });

  const fields = error instanceof Error && "fields" in error ? ((error as { fields?: Record<string, string> }).fields ?? {}) : {};
  const set = (k: keyof RegistryForm, v: string) => setForm((s) => ({ ...s, [k]: v }));

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{editing ? `Edit registry ${editing.name}` : "Add container registry"}</DialogTitle>
          <DialogDescription>
            Store credentials for private container registries. When an application uses an image from this registry, the node logs in before pulling.
          </DialogDescription>
        </DialogHeader>
        <form
          className="space-y-4"
          onSubmit={(e) => {
            e.preventDefault();
            setError(null);
            mut.mutate();
          }}
        >
          {error ? <FormError error={error} /> : null}
          <Field label="Display name" htmlFor="reg-name" error={fields.name} required>
            <Input id="reg-name" value={form.name} onChange={(e) => set("name", e.target.value)} placeholder="e.g. GitHub Container Registry" />
          </Field>
          <Field label="Registry host" htmlFor="reg-url" error={fields.url} required hint="Host only, no scheme or path. Examples: ghcr.io, docker.io, registry.example.com:5000">
            <Input id="reg-url" value={form.url} onChange={(e) => set("url", e.target.value)} placeholder="ghcr.io" className="font-mono text-[12.5px]" />
          </Field>
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label="Username" htmlFor="reg-user" error={fields.username} required>
              <Input id="reg-user" value={form.username} onChange={(e) => set("username", e.target.value)} autoComplete="off" />
            </Field>
            <Field label={editing ? "Password / token (leave blank to keep)" : "Password / access token"} htmlFor="reg-pass" error={fields.password} required={!editing}>
              <Input id="reg-pass" type="password" value={form.password} onChange={(e) => set("password", e.target.value)} autoComplete="new-password" />
            </Field>
          </div>
          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
              Cancel
            </Button>
            <Button type="submit" loading={mut.isPending}>
              {editing ? "Save changes" : "Add registry"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

export default function RegistriesPage() {
  const qc = useQueryClient();
  const [dialogOpen, setDialogOpen] = React.useState(false);
  const [editing, setEditing] = React.useState<Registry | null>(null);
  const [deleting, setDeleting] = React.useState<Registry | null>(null);
  const [testing, setTesting] = React.useState<string | null>(null);

  const { data: me } = useQuery({ queryKey: ["me"], queryFn: () => apiGet<{ permissions: string[] }>("/auth/me"), staleTime: 30_000 });
  const can = (p: string) => (me?.permissions ?? []).includes(p);

  const { data, isLoading, error, refetch, isFetching } = useQuery({ queryKey: ["registries"], queryFn: () => apiGet<{ registries: Registry[] }>("/registries") });
  const registries = data?.registries ?? [];

  const deleteMut = useMutation({
    mutationFn: (r: Registry) => apiDelete(`/registries/${r.id}`),
    onSuccess: () => {
      toast.success("Registry deleted");
      setDeleting(null);
      void qc.invalidateQueries({ queryKey: ["registries"] });
    },
    onError: (e) => {
      toast.error(errorMessage(e));
      setDeleting(null);
    },
  });

  const testRegistry = async (r: Registry) => {
    setTesting(r.id);
    try {
      const res = await apiPost<{ reachable: boolean; message: string }>(`/registries/${r.id}/test`);
      if (res.reachable) toast.success(`Registry ${r.url}`, { description: res.message });
      else toast.warning(`Registry ${r.url}`, { description: res.message });
    } catch (e) {
      toast.error(errorMessage(e));
    } finally {
      setTesting(null);
    }
  };

  return (
    <div className="lk-enter">
      <PageHeader
        title="Registries"
        description="Credentials for private container registries. Passwords are encrypted with AES-256-GCM at rest, never returned by the API, and are only decrypted when a node needs to pull a private image."
        actions={
          <>
            <Button variant="outline" size="sm" onClick={() => void refetch()} loading={isFetching}>
              <RefreshCw /> Refresh
            </Button>
            <Button
              size="sm"
              disabled={!can("manage")}
              onClick={() => {
                setEditing(null);
                setDialogOpen(true);
              }}
            >
              <Plus /> Add registry
            </Button>
          </>
        }
      />

      {error ? (
        <ErrorState error={error} onRetry={() => void refetch()} />
      ) : isLoading ? (
        <TableSkeleton rows={3} cols={5} />
      ) : registries.length === 0 ? (
        <EmptyState
          icon={Package}
          title="No private registries configured"
          description="Public images work without any configuration. Add a registry to deploy images from ghcr.io, Docker Hub private repositories or your own registry."
          action={
            <Button
              onClick={() => {
                setEditing(null);
                setDialogOpen(true);
              }}
              disabled={!can("manage")}
            >
              <Plus /> Add registry
            </Button>
          }
        />
      ) : (
        <Card>
          <div className="overflow-x-auto">
            <table className="w-full text-left text-[13px]">
              <thead>
                <tr className="border-b border-border/70 text-[11px] uppercase tracking-wider text-muted-foreground">
                  <th className="px-4 py-2.5 font-medium">Registry</th>
                  <th className="px-3 py-2.5 font-medium">Host</th>
                  <th className="px-3 py-2.5 font-medium">Username</th>
                  <th className="px-3 py-2.5 font-medium">Credentials</th>
                  <th className="hidden px-3 py-2.5 font-medium lg:table-cell">Added</th>
                  <th className="px-4 py-2.5 text-right font-medium">Actions</th>
                </tr>
              </thead>
              <tbody>
                {registries.map((r) => (
                  <tr key={r.id} className="border-b border-border/50 last:border-0 hover:bg-muted/30">
                    <td className="px-4 py-3 font-medium">{r.name}</td>
                    <td className="px-3 py-3 font-mono text-[12px]">{r.url}</td>
                    <td className="px-3 py-3 font-mono text-[12px] text-muted-foreground">{r.username}</td>
                    <td className="px-3 py-3">
                      {r.has_password ? (
                        <Badge variant="success">
                          <KeyRound /> stored
                        </Badge>
                      ) : (
                        <Badge variant="outline">missing</Badge>
                      )}
                    </td>
                    <td className="hidden px-3 py-3 text-muted-foreground lg:table-cell">{timeAgo(r.created_at)}</td>
                    <td className="px-4 py-3">
                      <div className="flex justify-end gap-1">
                        <Button variant="ghost" size="icon-sm" title="Test reachability" onClick={() => void testRegistry(r)} loading={testing === r.id} aria-label="Test registry">
                          <Activity />
                        </Button>
                        <Button
                          variant="ghost"
                          size="icon-sm"
                          title="Edit"
                          disabled={!can("manage")}
                          onClick={() => {
                            setEditing(r);
                            setDialogOpen(true);
                          }}
                          aria-label="Edit registry"
                        >
                          <Pencil />
                        </Button>
                        <Button variant="ghost" size="icon-sm" className="hover:text-destructive" title="Delete" disabled={!can("manage")} onClick={() => setDeleting(r)} aria-label="Delete registry">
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
          <AlertTitle>Using a registry</AlertTitle>
          <AlertDescription>
            In an application&apos;s Build tab choose source type <code className="rounded bg-muted px-1 font-mono text-[11.5px]">Container image</code> and enter{" "}
            <code className="rounded bg-muted px-1 font-mono text-[11.5px]">{"<host>/<namespace>/<image>:<tag>"}</code>. The host must match a registry above for the node to authenticate the pull.
          </AlertDescription>
        </div>
      </Alert>

      <RegistryDialog open={dialogOpen} onOpenChange={setDialogOpen} editing={editing} />
      <ConfirmDialog
        open={!!deleting}
        onOpenChange={(o) => !o && setDeleting(null)}
        title={`Delete registry ${deleting?.name ?? ""}?`}
        description="Stored credentials are removed. Applications already running keep working; redeployments that need this registry will fail to pull until it is added again."
        confirmLabel="Delete registry"
        destructive
        loading={deleteMut.isPending}
        onConfirm={() => deleting && deleteMut.mutate(deleting)}
      />
    </div>
  );
}

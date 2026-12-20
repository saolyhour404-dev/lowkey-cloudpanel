"use client";

import * as React from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Controller, useForm } from "react-hook-form";
import { zodResolver } from "@hookform/resolvers/zod";
import { z } from "zod";
import { Eye, EyeOff, KeyRound, Lock, Pencil, Plus, Trash2 } from "lucide-react";
import { toast } from "sonner";
import {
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
  Field,
  Input,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  Switch,
  Textarea,
} from "@lowkey/ui";
import type { EnvVar } from "@lowkey/types";
import { ConfirmDialog, EmptyState, ErrorState, FormError, TableSkeleton } from "@/components/shared";
import { apiDelete, apiGet, apiPatch, apiPost, errorMessage } from "@/lib/api";

const schema = z.object({
  key: z.string().trim().regex(/^[A-Za-z_][A-Za-z0-9_]{0,127}$/, "Use letters, digits and underscores; start with a letter or underscore."),
  value: z.string().max(65536, "Value is too large (max 64 KB)."),
  is_secret: z.boolean(),
  scope: z.enum(["runtime", "build", "both"]),
});
type FormInput = z.input<typeof schema>;
type FormOutput = z.output<typeof schema>;

function EnvDialog({ appId, open, onOpenChange, editing }: { appId: string; open: boolean; onOpenChange: (o: boolean) => void; editing: EnvVar | null }) {
  const qc = useQueryClient();
  const [formError, setFormError] = React.useState<unknown>(null);
  const {
    register,
    handleSubmit,
    control,
    reset,
    formState: { errors, isSubmitting },
  } = useForm<FormInput, unknown, FormOutput>({
    resolver: zodResolver(schema),
    defaultValues: { key: "", value: "", is_secret: true, scope: "runtime" },
  });

  React.useEffect(() => {
    if (open) {
      setFormError(null);
      reset({ key: editing?.key ?? "", value: editing && !editing.is_secret ? (editing.value ?? "") : "", is_secret: editing?.is_secret ?? true, scope: (editing?.scope as FormInput["scope"]) ?? "runtime" });
    }
  }, [open, editing, reset]);

  const submit = async (v: FormOutput) => {
    setFormError(null);
    try {
      if (editing) {
        const body: Record<string, unknown> = { is_secret: v.is_secret, scope: v.scope };
        // Only send a new value when the user typed one (secrets stay unchanged otherwise).
        if (!editing.is_secret || v.value !== "") body.value = v.value;
        await apiPatch(`/env/${editing.id}`, body);
        toast.success("Environment variable updated");
      } else {
        await apiPost(`/applications/${appId}/env`, v);
        toast.success("Environment variable added", { description: "Redeploy the application to apply it to running containers." });
      }
      void qc.invalidateQueries({ queryKey: ["applications", appId] });
      void qc.invalidateQueries({ queryKey: ["applications", appId, "env"] });
      onOpenChange(false);
    } catch (err) {
      setFormError(err);
    }
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{editing ? `Edit ${editing.key}` : "Add environment variable"}</DialogTitle>
          <DialogDescription>Values are encrypted at rest with AES-256-GCM. Mark credentials and tokens as secrets to mask them in the UI and API responses.</DialogDescription>
        </DialogHeader>
        <form onSubmit={handleSubmit(submit)} className="space-y-4" noValidate>
          {formError ? <FormError error={formError} /> : null}
          <Field label="Key" htmlFor="env-key" error={errors.key?.message} required>
            <Input id="env-key" placeholder="DATABASE_URL" disabled={!!editing} {...register("key")} className="font-mono text-[12.5px]" />
          </Field>
          <Field
            label="Value"
            htmlFor="env-value"
            error={errors.value?.message}
            required={!editing}
            hint={editing?.is_secret ? "Leave blank to keep the current secret value. Type a new value to replace it." : undefined}
          >
            <Textarea id="env-value" rows={3} placeholder={editing?.is_secret ? "•••••••• (unchanged)" : "postgres://user:pass@host:5432/db"} {...register("value")} className="font-mono text-[12.5px]" />
          </Field>
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label="Available at" hint="Build-scope variables are passed as build arguments. Most variables should stay runtime-only.">
              <Controller
                control={control}
                name="scope"
                render={({ field }) => (
                  <Select value={field.value} onValueChange={field.onChange}>
                    <SelectTrigger>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="runtime">Runtime only</SelectItem>
                      <SelectItem value="build">Build only</SelectItem>
                      <SelectItem value="both">Build & runtime</SelectItem>
                    </SelectContent>
                  </Select>
                )}
              />
            </Field>
            <Field label="Secret">
              <Controller
                control={control}
                name="is_secret"
                render={({ field }) => (
                  <label className="flex h-9 items-center gap-2.5 rounded-lg border border-input bg-background/60 px-3 text-[13px]">
                    <Switch checked={field.value} onCheckedChange={field.onChange} />
                    <span className="text-muted-foreground">Mask value & require reveal</span>
                  </label>
                )}
              />
            </Field>
          </div>
          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)} disabled={isSubmitting}>
              Cancel
            </Button>
            <Button type="submit" loading={isSubmitting}>
              {editing ? "Save variable" : "Add variable"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

export function EnvTab({ appId, can }: { appId: string; can: (p: "read" | "deploy" | "operate" | "manage" | "admin") => boolean }) {
  const qc = useQueryClient();
  const [dialogOpen, setDialogOpen] = React.useState(false);
  const [editing, setEditing] = React.useState<EnvVar | null>(null);
  const [deleting, setDeleting] = React.useState<EnvVar | null>(null);
  const [revealed, setRevealed] = React.useState<Record<string, string>>({});
  const [busyKey, setBusyKey] = React.useState<string | null>(null);

  const { data, isLoading, error, refetch } = useQuery({
    queryKey: ["applications", appId, "env"],
    queryFn: () => apiGet<{ env: EnvVar[] }>(`/applications/${appId}/env`),
  });

  const deleteMut = useMutation({
    mutationFn: (id: string) => apiDelete(`/env/${id}`),
    onSuccess: () => {
      toast.success("Environment variable deleted");
      setDeleting(null);
      void qc.invalidateQueries({ queryKey: ["applications", appId, "env"] });
      void qc.invalidateQueries({ queryKey: ["applications", appId] });
    },
    onError: (e) => toast.error(errorMessage(e)),
  });

  const reveal = async (v: EnvVar) => {
    if (revealed[v.id] !== undefined) {
      setRevealed((r) => {
        const next = { ...r };
        delete next[v.id];
        return next;
      });
      return;
    }
    setBusyKey(v.id);
    try {
      const res = await apiPost<{ value: string }>(`/env/${v.id}/reveal`);
      setRevealed((r) => ({ ...r, [v.id]: res.value }));
    } catch (e) {
      toast.error(errorMessage(e));
    } finally {
      setBusyKey(null);
    }
  };

  const items = data?.env ?? [];

  return (
    <div className="space-y-4">
      <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
        <div>
          <h2 className="text-[15px] font-semibold tracking-tight">Environment variables</h2>
          <p className="mt-0.5 text-[13px] text-muted-foreground">Secrets are encrypted at rest. Values are injected on the next deployment. <code className="rounded bg-muted px-1 font-mono text-[11.5px]">PORT</code> is set automatically from the container port.</p>
        </div>
        <Button
          onClick={() => {
            setEditing(null);
            setDialogOpen(true);
          }}
          disabled={!can("manage")}
        >
          <Plus /> Add variable
        </Button>
      </div>

      <Card>
        {error ? (
          <div className="p-4">
            <ErrorState error={error} onRetry={() => void refetch()} />
          </div>
        ) : isLoading ? (
          <div className="p-4">
            <TableSkeleton rows={4} cols={3} />
          </div>
        ) : items.length === 0 ? (
          <EmptyState
            icon={KeyRound}
            title="No environment variables"
            description="Add configuration values and secrets for this application. They are passed to containers at runtime."
            action={
              <Button
                onClick={() => {
                  setEditing(null);
                  setDialogOpen(true);
                }}
                disabled={!can("manage")}
              >
                <Plus /> Add variable
              </Button>
            }
            className="m-4 border-0"
          />
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full text-left text-[13px]">
              <thead>
                <tr className="border-b border-border/70 text-[11px] uppercase tracking-wider text-muted-foreground">
                  <th className="px-4 py-2.5 font-medium">Key</th>
                  <th className="px-3 py-2.5 font-medium">Value</th>
                  <th className="px-3 py-2.5 font-medium">Scope</th>
                  <th className="px-3 py-2.5 font-medium">Type</th>
                  <th className="px-4 py-2.5 text-right font-medium">Actions</th>
                </tr>
              </thead>
              <tbody>
                {items.map((v) => {
                  const shown = revealed[v.id] !== undefined ? revealed[v.id] : v.is_secret ? null : v.value;
                  return (
                    <tr key={v.id} className="border-b border-border/50 last:border-0 hover:bg-muted/30">
                      <td className="px-4 py-2.5 font-mono text-[12.5px] font-medium">{v.key}</td>
                      <td className="max-w-[320px] px-3 py-2.5">
                        {shown !== null ? (
                          <span className="block break-all font-mono text-[12px] text-muted-foreground">{shown === "" ? <em className="opacity-60">(empty)</em> : shown}</span>
                        ) : (
                          <span className="font-mono text-[12px] tracking-widest text-muted-foreground">{v.masked ?? "••••••••••••"}</span>
                        )}
                      </td>
                      <td className="px-3 py-2.5">
                        <Badge variant={v.scope === "runtime" ? "outline" : "info"}>{v.scope}</Badge>
                      </td>
                      <td className="px-3 py-2.5">
                        {v.is_secret ? (
                          <Badge variant="secondary">
                            <Lock /> Secret
                          </Badge>
                        ) : (
                          <span className="text-[12px] text-muted-foreground">Plain</span>
                        )}
                      </td>
                      <td className="px-4 py-2.5">
                        <div className="flex justify-end gap-1">
                          {v.is_secret ? (
                            <Button variant="ghost" size="icon-sm" onClick={() => void reveal(v)} disabled={busyKey === v.id || !can("manage")} aria-label={revealed[v.id] !== undefined ? "Hide value" : "Reveal value"} title="Reveal value (audited)">
                              {revealed[v.id] !== undefined ? <EyeOff /> : <Eye />}
                            </Button>
                          ) : null}
                          <Button
                            variant="ghost"
                            size="icon-sm"
                            onClick={() => {
                              setEditing(v);
                              setDialogOpen(true);
                            }}
                            disabled={!can("manage")}
                            aria-label="Edit variable"
                          >
                            <Pencil />
                          </Button>
                          <Button variant="ghost" size="icon-sm" className="hover:text-destructive" onClick={() => setDeleting(v)} disabled={!can("manage")} aria-label="Delete variable">
                            <Trash2 />
                          </Button>
                        </div>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
      </Card>

      <EnvDialog appId={appId} open={dialogOpen} onOpenChange={setDialogOpen} editing={editing} />
      <ConfirmDialog
        open={!!deleting}
        onOpenChange={(o) => !o && setDeleting(null)}
        title={`Delete ${deleting?.key ?? "variable"}?`}
        description="The variable is removed from the platform immediately. Running containers keep the old value until they are redeployed or restarted."
        confirmLabel="Delete variable"
        destructive
        loading={deleteMut.isPending}
        onConfirm={() => deleting && deleteMut.mutate(deleting.id)}
      />
    </div>
  );
}

export { Checkbox, Controller };

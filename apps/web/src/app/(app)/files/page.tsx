"use client";

import * as React from "react";
import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowUp, Check, ChevronRight, File, FileCode2, FilePlus2, Folder, FolderOpen, FolderPlus, HardDrive, Home, Info, Pencil, RefreshCw, Save, Search, ShieldAlert, Trash2, X } from "lucide-react";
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
  base64ToText,
  cn,
  formatBytes,
  textToBase64,
  timeAgo,
} from "@lowkey/ui";
import type { FileEntry, StorageVolume } from "@lowkey/types";
import { ConfirmDialog, EmptyState, ErrorState, FormError, PageHeader, TableSkeleton } from "@/components/shared";
import { apiDelete, apiGet, apiPost, apiPut, errorMessage, qs } from "@/lib/api";

interface FileListResponse {
  entries: FileEntry[] | null;
  usage?: { total_bytes: number; file_count: number } | null;
}

interface FileReadResponse {
  path: string;
  content: string;
  is_binary: boolean;
  size: number;
  mode: string;
  truncated?: boolean;
}

const TEXT_EXT = /\.(txt|md|markdown|json|ya?ml|toml|ini|conf|cfg|env|log|xml|csv|tsv|js|mjs|cjs|ts|tsx|jsx|css|scss|html|htm|sh|bash|zsh|py|rb|go|rs|java|kt|php|sql|graphql|gitignore|dockerignore|lock|properties|service|nginx|htaccess)$/i;

function baseName(p: string): string {
  return p.split("/").filter(Boolean).pop() ?? "";
}
function parentPath(p: string): string {
  const parts = p.split("/").filter(Boolean);
  parts.pop();
  return parts.join("/");
}
function joinPath(dir: string, name: string): string {
  return dir ? `${dir.replace(/\/+$/, "")}/${name}` : name;
}

function sortEntries(entries: FileEntry[]): FileEntry[] {
  return [...entries].sort((a, b) => {
    if (a.is_dir !== b.is_dir) return a.is_dir ? -1 : 1;
    return a.name.localeCompare(b.name, undefined, { numeric: true, sensitivity: "base" });
  });
}

function FileEditorDialog({ volumeId, path, canWrite, onClose, onSaved }: { volumeId: string; path: string; canWrite: boolean; onClose: () => void; onSaved: () => void }) {
  const [content, setContent] = React.useState("");
  const [original, setOriginal] = React.useState("");
  const [meta, setMeta] = React.useState<FileReadResponse | null>(null);
  const [error, setError] = React.useState<unknown>(null);
  const [editing, setEditing] = React.useState(false);

  const { data, isLoading, error: loadError, refetch } = useQuery({
    queryKey: ["files", "read", volumeId, path],
    queryFn: () => apiGet<FileReadResponse>(`/files/read${qs({ volume_id: volumeId, path })}`),
    retry: false,
  });

  React.useEffect(() => {
    if (!data) return;
    setMeta(data);
    if (!data.is_binary) {
      const text = data.content;
      setContent(text);
      setOriginal(text);
    }
  }, [data]);

  const saveMut = useMutation({
    mutationFn: () => apiPut("/files/write", { volume_id: volumeId, path, content: textToBase64(content), append: false }),
    onSuccess: () => {
      toast.success("File saved", { description: `${baseName(path)} was written on the node.` });
      setOriginal(content);
      setEditing(false);
      onSaved();
      void refetch();
    },
    onError: (e) => setError(e),
  });

  const dirty = content !== original;
  const looksBinary = meta?.is_binary ?? false;
  const lineCount = content ? content.split("\n").length : 0;

  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent size="xl" className="max-h-[94vh]">
        <DialogHeader>
          <DialogTitle className="flex min-w-0 items-center gap-2">
            <FileCode2 className="size-4 shrink-0 text-primary" />
            <span className="truncate font-mono text-[14px]">{path}</span>
            {dirty ? <Badge variant="warning">unsaved</Badge> : null}
          </DialogTitle>
          <DialogDescription>
            {meta ? (
              <>
                {formatBytes(meta.size)} · mode <span className="font-mono">{meta.mode}</span> · read and written through the node agent inside the volume root
              </>
            ) : (
              "Loading file…"
            )}
          </DialogDescription>
        </DialogHeader>

        {loadError ? (
          <ErrorState error={loadError} onRetry={() => void refetch()} />
        ) : isLoading ? (
          <div className="h-72 animate-pulse rounded-lg bg-muted/40" />
        ) : looksBinary ? (
          <div className="rounded-lg border border-border bg-background/40 p-6 text-center">
            <ShieldAlert className="mx-auto size-6 text-warning" />
            <div className="mt-2 text-[13.5px] font-medium">Binary file</div>
            <p className="mx-auto mt-1 max-w-md text-[12.5px] leading-relaxed text-muted-foreground">
              This file ({meta ? formatBytes(meta.size) : ""}) is binary and cannot be edited as text. It is still included in volume backups.
            </p>
          </div>
        ) : (
          <>
            {meta?.truncated ? (
              <Alert variant="warning">
                <div>
                  <AlertTitle>Large file truncated for preview</AlertTitle>
                  <AlertDescription>The editor shows the first part of the file. Saving would overwrite the full file with this preview, so saving is disabled for truncated content.</AlertDescription>
                </div>
              </Alert>
            ) : null}
            {error ? <FormError error={error} /> : null}
            {editing ? (
              <Textarea
                value={content}
                onChange={(e) => setContent(e.target.value)}
                spellCheck={false}
                className="min-h-[46vh] resize-y font-mono text-[12.5px] leading-relaxed"
                autoFocus
              />
            ) : (
              <pre className="max-h-[46vh] overflow-auto rounded-lg border border-border bg-[#0a0b0e] p-4 font-mono text-[12.5px] leading-relaxed text-zinc-200">
                {content || "(empty file)"}
              </pre>
            )}
            <div className="flex flex-wrap items-center justify-between gap-2 text-[11.5px] text-muted-foreground">
              <span>
                {lineCount} line{lineCount === 1 ? "" : "s"} · {formatBytes(new Blob([content]).size)}
              </span>
              {canWrite ? (
                <span className="inline-flex items-center gap-1.5">
                  <Info className="size-3.5" /> Every write is recorded in the activity log.
                </span>
              ) : (
                <span>Read-only: your role cannot write files.</span>
              )}
            </div>
          </>
        )}

        <DialogFooter className="sm:justify-between">
          <Button variant="outline" onClick={onClose}>
            Close
          </Button>
          {!looksBinary && !meta?.truncated ? (
            <div className="flex gap-2">
              {editing ? (
                <>
                  <Button
                    variant="outline"
                    onClick={() => {
                      setContent(original);
                      setEditing(false);
                      setError(null);
                    }}
                  >
                    <X /> Cancel editing
                  </Button>
                  <Button onClick={() => saveMut.mutate()} loading={saveMut.isPending} disabled={!canWrite || !dirty}>
                    <Save /> Save changes
                  </Button>
                </>
              ) : (
                <Button onClick={() => setEditing(true)} disabled={!canWrite || !meta}>
                  <Pencil /> Edit file
                </Button>
              )}
            </div>
          ) : null}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function FilesContent() {
  const router = useRouter();
  const params = useSearchParams();
  const qc = useQueryClient();
  const qVolume = params.get("volume") ?? "";
  const qPath = params.get("path") ?? "";

  const [search, setSearch] = React.useState("");
  const [openFile, setOpenFile] = React.useState<string | null>(null);
  const [prompt, setPrompt] = React.useState<{ kind: "mkdir" | "newfile" | "rename"; value: string; entry?: FileEntry } | null>(null);
  const [promptError, setPromptError] = React.useState<unknown>(null);
  const [deleting, setDeleting] = React.useState<FileEntry | null>(null);
  const [chmodTarget, setChmodTarget] = React.useState<FileEntry | null>(null);
  const [chmodMode, setChmodMode] = React.useState("0644");

  const { data: me } = useQuery({ queryKey: ["me"], queryFn: () => apiGet<{ permissions: string[] }>("/auth/me"), staleTime: 30_000 });
  const can = (p: string) => (me?.permissions ?? []).includes(p);
  const canWrite = can("operate");

  const { data: volumesData, isLoading: volumesLoading, error: volumesError, refetch: refetchVolumes } = useQuery({
    queryKey: ["files", "volumes"],
    queryFn: () => apiGet<{ volumes: StorageVolume[] }>("/files/volumes"),
  });
  const volumes = volumesData?.volumes ?? [];
  const volume = volumes.find((v) => v.id === qVolume) ?? null;

  React.useEffect(() => {
    const list = volumesData?.volumes ?? [];
    if (!qVolume && list.length > 0) {
      router.replace(`/files?volume=${list[0].id}`, { scroll: false });
    }
  }, [qVolume, volumesData, router]);

  const go = (volumeId: string, path: string) => {
    setSearch("");
    const q = qs({ volume: volumeId, path: path || undefined });
    router.replace(`/files${q}`, { scroll: false });
  };

  const { data, isLoading, error, refetch, isFetching } = useQuery({
    queryKey: ["files", "list", qVolume, qPath],
    queryFn: () => apiGet<FileListResponse>(`/files/list${qs({ volume_id: qVolume, path: qPath || undefined })}`),
    enabled: !!qVolume,
    retry: false,
  });

  const invalidate = () => {
    void qc.invalidateQueries({ queryKey: ["files", "list", qVolume] });
  };

  const promptMut = useMutation({
    mutationFn: async () => {
      if (!prompt) throw new Error("Nothing to do");
      const value = prompt.value.trim();
      if (prompt.kind === "mkdir") {
        return apiPost("/files/mkdir", { volume_id: qVolume, path: joinPath(qPath, value) });
      }
      if (prompt.kind === "newfile") {
        return apiPut("/files/write", { volume_id: qVolume, path: joinPath(qPath, value), content: "", append: false });
      }
      if (!prompt.entry) throw new Error("Nothing to rename");
      return apiPost("/files/rename", { volume_id: qVolume, from: prompt.entry.path, to: joinPath(parentPath(prompt.entry.path), value) });
    },
    onSuccess: (_r, _v) => {
      const p = prompt;
      setPrompt(null);
      setPromptError(null);
      if (p?.kind === "mkdir") toast.success("Folder created");
      if (p?.kind === "newfile") toast.success("File created", { description: "Open it to start editing." });
      if (p?.kind === "rename") toast.success("Renamed");
      invalidate();
    },
    onError: (e) => setPromptError(e),
  });

  const deleteMut = useMutation({
    mutationFn: (entry: FileEntry) => apiDelete(`/files${qs({ volume_id: qVolume, path: entry.path, recursive: entry.is_dir ? "true" : undefined })}`),
    onSuccess: () => {
      toast.success("Deleted");
      setDeleting(null);
      invalidate();
    },
    onError: (e) => {
      toast.error(errorMessage(e));
      setDeleting(null);
    },
  });

  const chmodMut = useMutation({
    mutationFn: () => {
      if (!chmodTarget) throw new Error("No target");
      return apiPost("/files/chmod", { volume_id: qVolume, path: chmodTarget.path, mode: chmodMode.trim() });
    },
    onSuccess: () => {
      toast.success("Permissions updated");
      setChmodTarget(null);
      invalidate();
    },
    onError: (e) => toast.error(errorMessage(e)),
  });

  const allEntries = data?.entries ?? [];
  const q = search.trim().toLowerCase();
  const entries = sortEntries(allEntries.filter((e) => !q || e.name.toLowerCase().includes(q)));
  const segments = qPath.split("/").filter(Boolean);
  const usage = data?.usage;
  const emptyVolume = !qPath && allEntries.length === 0;
  const promptFields = promptError instanceof Error && "fields" in promptError ? ((promptError as { fields?: Record<string, string> }).fields ?? {}) : {};
  const chmodError = chmodMut.error ? errorMessage(chmodMut.error) : null;

  return (
    <div className="lk-enter">
      <PageHeader
        title="File Manager"
        description="Browse and edit files inside persistent application volumes. Operations run on the node through the agent and are confined to the volume root — path traversal and symlink escapes are rejected."
        actions={
          <>
            <Button variant="outline" size="sm" disabled={!qVolume} onClick={() => void refetch()} loading={isFetching}>
              <RefreshCw /> Refresh
            </Button>
            <Button variant="outline" size="sm" disabled={!qVolume || !canWrite} onClick={() => { setPromptError(null); setPrompt({ kind: "mkdir", value: "" }); }}>
              <FolderPlus /> New folder
            </Button>
            <Button size="sm" disabled={!qVolume || !canWrite} onClick={() => { setPromptError(null); setPrompt({ kind: "newfile", value: "" }); }}>
              <FilePlus2 /> New file
            </Button>
          </>
        }
      />

      {volumesError ? (
        <ErrorState error={volumesError} onRetry={() => void refetchVolumes()} />
      ) : volumesLoading ? (
        <div className="h-24 animate-pulse rounded-xl bg-muted/40" />
      ) : volumes.length === 0 ? (
        <EmptyState
          icon={HardDrive}
          title="No volumes to browse yet"
          description="Volumes are persistent host directories mounted into applications. Add one from an application's Storage tab and it becomes browsable here."
          action={
            <Button asChild>
              <Link href="/applications">Open applications</Link>
            </Button>
          }
        />
      ) : (
        <div className="space-y-4">
          <Card className="p-4">
            <div className="flex flex-col gap-3 lg:flex-row lg:items-center">
              <div className="flex min-w-0 flex-1 flex-col gap-3 sm:flex-row sm:items-center">
                <Select value={qVolume} onValueChange={(v) => go(v, "")}>
                  <SelectTrigger className="w-full sm:w-72">
                    <SelectValue placeholder="Select a volume" />
                  </SelectTrigger>
                  <SelectContent>
                    {volumes.map((v) => (
                      <SelectItem key={v.id} value={v.id}>
                        {v.name}
                        {v.application_name ? ` · ${v.application_name}` : ""}
                        {v.node_name ? ` · ${v.node_name}` : ""}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
                {volume ? (
                  <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1 text-[12px] text-muted-foreground">
                    <span className="inline-flex items-center gap-1">
                      <HardDrive className="size-3.5" />
                      /opt/lowkey/data/{volume.relative_path}
                    </span>
                    {volume.application_id ? (
                      <Link href={`/applications/${volume.application_id}`} className="hover:text-foreground hover:underline">
                        {volume.application_name ?? "Application"}
                      </Link>
                    ) : null}
                    {volume.node_id ? (
                      <Link href={`/nodes/${volume.node_id}`} className="hover:text-foreground hover:underline">
                        {volume.node_name ?? "Node"}
                      </Link>
                    ) : null}
                    {volume.mount_path ? <span className="font-mono">mounted at {volume.mount_path}</span> : null}
                  </div>
                ) : null}
              </div>
              <div className="relative w-full lg:w-64">
                <Search className="pointer-events-none absolute left-2.5 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" />
                <Input value={search} onChange={(e) => setSearch(e.target.value)} placeholder="Filter this folder…" className="pl-8" />
              </div>
            </div>

            {qVolume ? (
              <div className="mt-3 flex flex-wrap items-center gap-1 border-t border-border/60 pt-3 font-mono text-[12px]">
                <button
                  type="button"
                  onClick={() => go(qVolume, "")}
                  className={cn("inline-flex items-center gap-1 rounded-md px-2 py-1 hover:bg-accent", !qPath && "bg-accent/60 font-medium")}
                >
                  <Home className="size-3.5" /> {volume?.name ?? "volume"}
                </button>
                {segments.map((seg, i) => {
                  const p = segments.slice(0, i + 1).join("/");
                  const last = i === segments.length - 1;
                  return (
                    <React.Fragment key={p}>
                      <ChevronRight className="size-3.5 text-muted-foreground" />
                      <button type="button" onClick={() => go(qVolume, p)} className={cn("rounded-md px-2 py-1 hover:bg-accent", last && "bg-accent/60 font-medium")}>
                        {seg}
                      </button>
                    </React.Fragment>
                  );
                })}
                {usage ? (
                  <span className="ml-auto text-[11.5px] text-muted-foreground">
                    {usage.file_count} file{usage.file_count === 1 ? "" : "s"} · {formatBytes(usage.total_bytes)} in this folder
                  </span>
                ) : null}
              </div>
            ) : null}
          </Card>

          {error ? (
            <ErrorState error={error} title="Could not list this folder" onRetry={() => void refetch()} />
          ) : isLoading ? (
            <TableSkeleton rows={6} cols={4} />
          ) : emptyVolume ? (
            <EmptyState
              icon={FolderOpen}
              title="This volume is empty"
              description={canWrite ? "Create a folder or a file to get started. Applications can also populate it after they start." : "Nothing has been written to this volume yet."}
              action={
                canWrite ? (
                  <Button onClick={() => { setPromptError(null); setPrompt({ kind: "mkdir", value: "" }); }}>
                    <FolderPlus /> New folder
                  </Button>
                ) : undefined
              }
            />
          ) : entries.length === 0 ? (
            <EmptyState icon={Search} title="No entries match your filter" description="Clear the filter to see the folder contents again." />
          ) : (
            <Card>
              <div className="overflow-x-auto">
                <table className="w-full text-left text-[13px]">
                  <thead>
                    <tr className="border-b border-border/70 text-[11px] uppercase tracking-wider text-muted-foreground">
                      <th className="px-4 py-2.5 font-medium">Name</th>
                      <th className="hidden px-3 py-2.5 text-right font-medium sm:table-cell">Size</th>
                      <th className="hidden px-3 py-2.5 font-medium md:table-cell">Permissions</th>
                      <th className="hidden px-3 py-2.5 font-medium lg:table-cell">Modified</th>
                      <th className="px-4 py-2.5 text-right font-medium">Actions</th>
                    </tr>
                  </thead>
                  <tbody>
                    {qPath ? (
                      <tr className="border-b border-border/50 hover:bg-muted/30">
                        <td className="px-4 py-2.5" colSpan={5}>
                          <button type="button" onClick={() => go(qVolume, parentPath(qPath))} className="inline-flex items-center gap-2 text-[12.5px] text-muted-foreground hover:text-foreground">
                            <ArrowUp className="size-3.5" /> Parent folder
                          </button>
                        </td>
                      </tr>
                    ) : null}
                    {entries.map((e) => (
                      <tr key={e.path} className="border-b border-border/50 last:border-0 hover:bg-muted/30">
                        <td className="px-4 py-2.5">
                          <button
                            type="button"
                            onClick={() => (e.is_dir ? go(qVolume, e.path) : setOpenFile(e.path))}
                            className="flex min-w-0 max-w-full items-center gap-2.5 text-left"
                          >
                            {e.is_dir ? <Folder className="size-4 shrink-0 text-primary" /> : TEXT_EXT.test(e.name) ? <FileCode2 className="size-4 shrink-0 text-info" /> : <File className="size-4 shrink-0 text-muted-foreground" />}
                            <span className={cn("truncate font-medium hover:text-primary", !e.is_dir && "font-mono text-[12.5px]")}>{e.name}</span>
                            {e.is_symlink ? <Badge variant="warning">symlink</Badge> : null}
                            {e.is_dir ? <Badge variant="outline">dir</Badge> : null}
                          </button>
                        </td>
                        <td className="hidden px-3 py-2.5 text-right font-mono text-[12px] text-muted-foreground sm:table-cell">{e.is_dir ? "—" : formatBytes(e.size)}</td>
                        <td className="hidden px-3 py-2.5 md:table-cell">
                          <button
                            type="button"
                            disabled={!canWrite}
                            onClick={() => {
                              setChmodMode(e.mode || "0644");
                              chmodMut.reset();
                              setChmodTarget(e);
                            }}
                            className="font-mono text-[11.5px] text-muted-foreground hover:text-primary hover:underline disabled:hover:no-underline"
                          >
                            {e.mode}
                          </button>
                        </td>
                        <td className="hidden px-3 py-2.5 text-[12px] text-muted-foreground lg:table-cell">{timeAgo(e.mod_time)}</td>
                        <td className="px-4 py-2.5">
                          <div className="flex justify-end gap-0.5">
                            {e.is_dir ? (
                              <Button variant="ghost" size="icon-sm" title="Open folder" onClick={() => go(qVolume, e.path)} aria-label="Open folder">
                                <FolderOpen />
                              </Button>
                            ) : (
                              <Button variant="ghost" size="icon-sm" title="Open file" onClick={() => setOpenFile(e.path)} aria-label="Open file">
                                <FileCode2 />
                              </Button>
                            )}
                            <Button variant="ghost" size="icon-sm" title="Rename" disabled={!canWrite} onClick={() => { setPromptError(null); setPrompt({ kind: "rename", value: e.name, entry: e }); }} aria-label="Rename">
                              <Pencil />
                            </Button>
                            <Button variant="ghost" size="icon-sm" className="hover:text-destructive" title="Delete" disabled={!canWrite} onClick={() => setDeleting(e)} aria-label="Delete">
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

          <div className="flex items-start gap-2 text-[12px] leading-relaxed text-muted-foreground">
            <ShieldAlert className="mt-0.5 size-3.5 shrink-0" />
            <span>
              All file operations are validated on the control plane and again on the node: paths are cleaned, symlinks resolved, and anything that escapes the volume directory is rejected. Text edits are written atomically via a temporary file. Binary files are read-only here.
            </span>
          </div>
        </div>
      )}

      {openFile && qVolume ? (
        <FileEditorDialog volumeId={qVolume} path={openFile} canWrite={canWrite} onClose={() => setOpenFile(null)} onSaved={invalidate} />
      ) : null}

      <Dialog open={!!prompt} onOpenChange={(o) => { if (!o) { setPrompt(null); setPromptError(null); } }}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{prompt?.kind === "mkdir" ? "New folder" : prompt?.kind === "newfile" ? "New file" : `Rename ${prompt?.entry?.name ?? ""}`}</DialogTitle>
            <DialogDescription>
              {prompt?.kind === "rename" ? "The new name must stay in the same folder. To move a file, rename it and recreate or use backups." : `Created inside ${qPath ? `/${qPath}` : "the volume root"} on ${volume?.node_name ?? "the node"}.`}
            </DialogDescription>
          </DialogHeader>
          <form
            className="space-y-4"
            onSubmit={(e) => {
              e.preventDefault();
              setPromptError(null);
              promptMut.mutate();
            }}
          >
            {promptError ? <FormError error={promptError} /> : null}
            <Field
              label={prompt?.kind === "rename" ? "New name" : "Name"}
              htmlFor="file-prompt"
              error={promptFields.path ?? promptFields.to ?? promptFields.name}
              hint="Single path segment. Use letters, digits, dots, dashes and underscores; slashes are rejected."
              required
            >
              <Input id="file-prompt" value={prompt?.value ?? ""} onChange={(e) => setPrompt((p) => (p ? { ...p, value: e.target.value } : p))} className="font-mono text-[12.5px]" autoFocus />
            </Field>
            <DialogFooter>
              <Button type="button" variant="outline" onClick={() => setPrompt(null)}>
                Cancel
              </Button>
              <Button type="submit" loading={promptMut.isPending} disabled={!prompt?.value.trim()}>
                <Check /> {prompt?.kind === "rename" ? "Rename" : "Create"}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      <Dialog open={!!chmodTarget} onOpenChange={(o) => { if (!o) setChmodTarget(null); }}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Change permissions</DialogTitle>
            <DialogDescription>
              Set the Unix mode of <span className="font-mono text-foreground">{chmodTarget?.path}</span> on the node. Common values: 0644 files, 0755 folders and executables, 0600 secrets.
            </DialogDescription>
          </DialogHeader>
          <div className="space-y-3">
            <Field label="Mode (octal)" htmlFor="chmod-mode" error={chmodError ?? undefined} required>
              <Input id="chmod-mode" value={chmodMode} onChange={(e) => setChmodMode(e.target.value)} placeholder="0644" className="w-32 font-mono" maxLength={4} />
            </Field>
            <div className="flex gap-1.5">
              {["0644", "0755", "0600", "0700"].map((m) => (
                <Button key={m} type="button" variant={chmodMode === m ? "default" : "outline"} size="sm" className="font-mono" onClick={() => setChmodMode(m)}>
                  {m}
                </Button>
              ))}
            </div>
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setChmodTarget(null)}>
              Cancel
            </Button>
            <Button onClick={() => chmodMut.mutate()} loading={chmodMut.isPending}>
              Apply mode
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <ConfirmDialog
        open={!!deleting}
        onOpenChange={(o) => !o && setDeleting(null)}
        title={deleting?.is_dir ? `Delete folder ${deleting.name} and all its contents?` : `Delete ${deleting?.name ?? "file"}?`}
        description={
          deleting?.is_dir
            ? "The folder is removed recursively from the volume on the node. This cannot be undone. Create a volume backup first if the data matters."
            : "The file is removed from the volume on the node. This cannot be undone."
        }
        confirmLabel={deleting?.is_dir ? "Delete folder" : "Delete file"}
        destructive
        loading={deleteMut.isPending}
        onConfirm={() => deleting && deleteMut.mutate(deleting)}
      />
    </div>
  );
}

export default function FilesPage() {
  return (
    <React.Suspense fallback={null}>
      <FilesContent />
    </React.Suspense>
  );
}

export { Check, base64ToText };

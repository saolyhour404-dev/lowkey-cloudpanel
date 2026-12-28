"use client";

import * as React from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  AlertTriangle,
  ArrowUp,
  Check,
  ChevronRight,
  File,
  FileCode2,
  FilePlus2,
  Folder,
  FolderOpen,
  FolderPlus,
  Home,
  Info,
  Pencil,
  RefreshCw,
  Save,
  Search,
  Trash2,
  X,
} from "lucide-react";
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
  formatBytes,
  textToBase64,
  timeAgo,
} from "@lowkey/ui";
import type { FileEntry } from "@lowkey/types";
import { ConfirmDialog, EmptyState, ErrorState, FormError, TableSkeleton } from "@/components/shared";
import { apiDelete, apiGet, apiPost, apiPut, errorMessage, qs } from "@/lib/api";
import type { TabProps } from "@/lib/app-detail";

interface AppFileListResponse {
  root: string;
  entries: FileEntry[] | null;
}

interface FileReadResponse {
  path: string;
  content: string;
  is_binary: boolean;
  size: number;
  mode: string;
  truncated?: boolean;
}

const TEXT_EXT = /\.(txt|md|markdown|json|ya?ml|toml|ini|conf|cfg|env|example|log|xml|csv|tsv|js|mjs|cjs|ts|tsx|jsx|css|scss|sass|less|html|htm|twig|blade|php|py|rb|go|rs|java|kt|gradle|vue|svelte|astro|sql|graphql|gql|sh|bash|zsh|lock|gitignore|dockerignore|htaccess|editorconfig|properties|service|nginx)$/i;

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

function AppFileEditorDialog({ appId, path, canWrite, onClose, onSaved }: { appId: string; path: string; canWrite: boolean; onClose: () => void; onSaved: () => void }) {
  const [content, setContent] = React.useState("");
  const [original, setOriginal] = React.useState("");
  const [meta, setMeta] = React.useState<FileReadResponse | null>(null);
  const [error, setError] = React.useState<unknown>(null);

  const { data, isLoading, error: loadError, refetch } = useQuery({
    queryKey: ["app-files", "read", appId, path],
    queryFn: () => apiGet<FileReadResponse>(`/applications/${appId}/files/read${qs({ path })}`),
    retry: false,
  });

  React.useEffect(() => {
    if (!data) return;
    setMeta(data);
    if (!data.is_binary) {
      setContent(data.content);
      setOriginal(data.content);
    }
  }, [data]);

  const saveMut = useMutation({
    mutationFn: () => apiPut(`/applications/${appId}/files/write`, { path, content: textToBase64(content) }),
    onSuccess: () => {
      toast.success("File saved", { description: `${baseName(path)} was written inside the running container.` });
      setOriginal(content);
      setError(null);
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
                {formatBytes(meta.size)} · mode <span className="font-mono">{meta.mode}</span> · live file inside the application container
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
            <AlertTriangle className="mx-auto size-6 text-warning" />
            <div className="mt-2 text-[13.5px] font-medium">Binary file</div>
            <p className="mx-auto mt-1 max-w-md text-[12.5px] leading-relaxed text-muted-foreground">
              This file ({meta ? formatBytes(meta.size) : ""}) is binary and cannot be edited as text.
            </p>
          </div>
        ) : (
          <>
            {error ? <FormError error={error} /> : null}
            {canWrite ? (
              <Textarea
                value={content}
                onChange={(e) => setContent(e.target.value)}
                spellCheck={false}
                className="min-h-[46vh] resize-y font-mono text-[12.5px] leading-relaxed"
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
                  <Info className="size-3.5" /> Saves apply immediately; every write is recorded in the activity log.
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
          {!looksBinary ? (
            <div className="flex gap-2">
              {dirty ? (
                <Button
                  variant="outline"
                  onClick={() => {
                    setContent(original);
                    setError(null);
                  }}
                >
                  <X /> Discard changes
                </Button>
              ) : null}
              <Button onClick={() => saveMut.mutate()} loading={saveMut.isPending} disabled={!canWrite || !dirty || !meta}>
                <Save /> Save changes
              </Button>
            </div>
          ) : null}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

export function FilesTab({ detail, can }: TabProps) {
  const appId = detail.application.id;
  const qc = useQueryClient();
  const [path, setPath] = React.useState("");
  const [search, setSearch] = React.useState("");
  const [openFile, setOpenFile] = React.useState<string | null>(null);
  const [prompt, setPrompt] = React.useState<{ kind: "mkdir" | "newfile" | "rename"; value: string; entry?: FileEntry } | null>(null);
  const [promptError, setPromptError] = React.useState<unknown>(null);
  const [deleting, setDeleting] = React.useState<FileEntry | null>(null);

  const canWrite = can("operate");
  const hasReplicas = detail.replicas.length > 0;

  const { data, isLoading, error, refetch, isFetching } = useQuery({
    queryKey: ["app-files", appId, path],
    queryFn: () => apiGet<AppFileListResponse>(`/applications/${appId}/files${qs({ path: path || undefined })}`),
    enabled: hasReplicas,
    retry: false,
  });

  const invalidate = () => {
    void qc.invalidateQueries({ queryKey: ["app-files", appId] });
  };

  const go = (next: string) => {
    setSearch("");
    setPath(next);
  };

  const promptMut = useMutation({
    mutationFn: async () => {
      if (!prompt) throw new Error("Nothing to do");
      const value = prompt.value.trim();
      if (!value) throw new Error("A name is required");
      if (prompt.kind === "mkdir") {
        return apiPost(`/applications/${appId}/files/mkdir`, { path: joinPath(path, value) });
      }
      if (prompt.kind === "newfile") {
        return apiPut(`/applications/${appId}/files/write`, { path: joinPath(path, value), content: "" });
      }
      if (!prompt.entry) throw new Error("Nothing to rename");
      return apiPost(`/applications/${appId}/files/rename`, { from: prompt.entry.path, to: joinPath(parentPath(prompt.entry.path), value) });
    },
    onSuccess: (_r, _v) => {
      const p = prompt;
      setPrompt(null);
      setPromptError(null);
      if (p?.kind === "mkdir") toast.success("Folder created");
      if (p?.kind === "newfile") {
        toast.success("File created", { description: "Open it to start editing." });
        if (p.value.trim()) setOpenFile(joinPath(path, p.value.trim()));
      }
      if (p?.kind === "rename") toast.success("Renamed");
      invalidate();
    },
    onError: (e) => setPromptError(e),
  });

  const deleteMut = useMutation({
    mutationFn: (entry: FileEntry) => apiDelete(`/applications/${appId}/files${qs({ path: entry.path, recursive: entry.is_dir ? "true" : undefined })}`),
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

  const allEntries = data?.entries ?? [];
  const q = search.trim().toLowerCase();
  const entries = sortEntries(allEntries.filter((e) => !q || e.name.toLowerCase().includes(q)));
  const segments = path.split("/").filter(Boolean);
  const root = data?.root ?? "";
  const promptFields = promptError instanceof Error && "fields" in promptError ? ((promptError as { fields?: Record<string, string> }).fields ?? {}) : {};

  return (
    <div className="space-y-4">
      <Alert>
        <div>
          <AlertTitle>Live project files</AlertTitle>
          <AlertDescription>
            These are the files inside the running container{detail.replicas[0]?.container_name ? <> (<span className="font-mono">{detail.replicas[0].container_name}</span>)</> : null}
            {root ? <> with the project root at <span className="font-mono">{root}</span></> : null}. Edits take effect immediately for interpreted apps (PHP, Python, Ruby, Node
            templates, <span className="font-mono">.env</span>) and are replaced the next time you deploy — keep permanent changes in your source repository or ZIP as well
            {detail.replicas.length > 1 ? "; with multiple replicas only the first container is edited." : "."}
          </AlertDescription>
        </div>
      </Alert>

      {!hasReplicas ? (
        <EmptyState
          icon={FolderOpen}
          title="No container to browse yet"
          description="Deploy the application once. The Files tab then shows the project files inside the running container and lets you edit them without a redeploy."
        />
      ) : (
        <>
          <Card className="p-4">
            <div className="flex flex-col gap-3 lg:flex-row lg:items-center">
              <div className="flex min-w-0 flex-1 flex-wrap items-center gap-1 font-mono text-[12px]">
                <button
                  type="button"
                  onClick={() => go("")}
                  className={cn("inline-flex items-center gap-1 rounded-md px-2 py-1 hover:bg-accent", !path && "bg-accent/60 font-medium")}
                  title={root || "project root"}
                >
                  <Home className="size-3.5" /> {root || "/"}
                </button>
                {segments.map((seg, i) => {
                  const p = segments.slice(0, i + 1).join("/");
                  const last = i === segments.length - 1;
                  return (
                    <React.Fragment key={p}>
                      <ChevronRight className="size-3.5 text-muted-foreground" />
                      <button type="button" onClick={() => go(p)} className={cn("rounded-md px-2 py-1 hover:bg-accent", last && "bg-accent/60 font-medium")}>
                        {seg}
                      </button>
                    </React.Fragment>
                  );
                })}
              </div>
              <div className="flex flex-wrap items-center gap-2">
                <div className="relative w-full sm:w-48 lg:w-56">
                  <Search className="pointer-events-none absolute left-2.5 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" />
                  <Input value={search} onChange={(e) => setSearch(e.target.value)} placeholder="Filter this folder…" className="pl-8" />
                </div>
                <Button variant="outline" size="sm" onClick={() => void refetch()} loading={isFetching}>
                  <RefreshCw /> Refresh
                </Button>
                <Button variant="outline" size="sm" disabled={!canWrite} onClick={() => { setPromptError(null); setPrompt({ kind: "mkdir", value: "" }); }}>
                  <FolderPlus /> New folder
                </Button>
                <Button size="sm" disabled={!canWrite} onClick={() => { setPromptError(null); setPrompt({ kind: "newfile", value: "" }); }}>
                  <FilePlus2 /> New file
                </Button>
              </div>
            </div>
          </Card>

          {error ? (
            <ErrorState error={error} title="Could not list these project files" onRetry={() => void refetch()} />
          ) : isLoading ? (
            <TableSkeleton rows={6} cols={5} />
          ) : allEntries.length === 0 ? (
            <EmptyState
              icon={FolderOpen}
              title="This folder is empty"
              description={canWrite ? "Create a folder or a file, or deploy again to refresh the container contents." : "Nothing has been written to this folder."}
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
                      <th className="hidden px-3 py-2.5 font-medium md:table-cell">Mode</th>
                      <th className="hidden px-3 py-2.5 font-medium lg:table-cell">Modified</th>
                      <th className="px-4 py-2.5 text-right font-medium">Actions</th>
                    </tr>
                  </thead>
                  <tbody>
                    {path ? (
                      <tr className="border-b border-border/50 hover:bg-muted/30">
                        <td className="px-4 py-2.5" colSpan={5}>
                          <button type="button" onClick={() => go(parentPath(path))} className="inline-flex items-center gap-2 text-[12.5px] text-muted-foreground hover:text-foreground">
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
                            onClick={() => (e.is_dir ? go(e.path) : setOpenFile(e.path))}
                            className="flex min-w-0 max-w-full items-center gap-2.5 text-left"
                          >
                            {e.is_dir ? <Folder className="size-4 shrink-0 text-primary" /> : TEXT_EXT.test(e.name) ? <FileCode2 className="size-4 shrink-0 text-info" /> : <File className="size-4 shrink-0 text-muted-foreground" />}
                            <span className={cn("truncate font-medium hover:text-primary", !e.is_dir && "font-mono text-[12.5px]")}>{e.name}</span>
                            {e.is_symlink ? <Badge variant="warning">symlink</Badge> : null}
                            {e.is_dir ? <Badge variant="outline">dir</Badge> : null}
                          </button>
                        </td>
                        <td className="hidden px-3 py-2.5 text-right font-mono text-[12px] text-muted-foreground sm:table-cell">{e.is_dir ? "—" : formatBytes(e.size)}</td>
                        <td className="hidden px-3 py-2.5 font-mono text-[11.5px] text-muted-foreground md:table-cell">{e.mode}</td>
                        <td className="hidden px-3 py-2.5 text-[12px] text-muted-foreground lg:table-cell">{e.mod_time ? timeAgo(e.mod_time) : "—"}</td>
                        <td className="px-4 py-2.5">
                          <div className="flex justify-end gap-0.5">
                            {e.is_dir ? (
                              <Button variant="ghost" size="icon-sm" title="Open folder" onClick={() => go(e.path)} aria-label="Open folder">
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
        </>
      )}

      {openFile ? (
        <AppFileEditorDialog appId={appId} path={openFile} canWrite={canWrite} onClose={() => setOpenFile(null)} onSaved={invalidate} />
      ) : null}

      <Dialog open={!!prompt} onOpenChange={(o) => { if (!o) { setPrompt(null); setPromptError(null); } }}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{prompt?.kind === "mkdir" ? "New folder" : prompt?.kind === "newfile" ? "New file" : `Rename ${prompt?.entry?.name ?? ""}`}</DialogTitle>
            <DialogDescription>
              {prompt?.kind === "rename"
                ? "The new name must stay in the same folder."
                : `Created inside ${path ? `${root || ""}/${path}` : root || "the project root"} in the running container.`}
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
              htmlFor="app-file-prompt"
              error={promptFields.path ?? promptFields.to ?? promptFields.name}
              hint="Single path segment, for example app.py, .env or views."
              required
            >
              <Input id="app-file-prompt" value={prompt?.value ?? ""} onChange={(e) => setPrompt((p) => (p ? { ...p, value: e.target.value } : p))} className="font-mono text-[12.5px]" autoFocus />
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

      <ConfirmDialog
        open={!!deleting}
        onOpenChange={(o) => !o && setDeleting(null)}
        title={deleting?.is_dir ? "Delete folder" : "Delete file"}
        description={
          deleting ? (
            <>
              Remove <span className="font-mono text-foreground">{deleting.path}</span> from the running container? This cannot be undone (redeploying the application restores the built files).
            </>
          ) : undefined
        }
        confirmLabel="Delete"
        destructive
        loading={deleteMut.isPending}
        onConfirm={() => deleting && deleteMut.mutate(deleting)}
      />
    </div>
  );
}

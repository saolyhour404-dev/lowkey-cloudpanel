"use client";

import * as React from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { CheckCircle2, ExternalLink, GitBranch, GitFork, KeyRound, RefreshCw, Settings2, Trash2, Webhook } from "lucide-react";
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
  DialogHeader,
  DialogTitle,
  Field,
  Input,
  Textarea,
  timeAgo,
} from "@lowkey/ui";
import type { GitHubIntegration, GitHubRepo } from "@lowkey/types";
import { CodeBlock } from "@/components/code-block";
import { ConfirmDialog, ErrorState, FormError, LoadingState, PageHeader } from "@/components/shared";
import { apiDelete, apiGet, apiPut, errorMessage } from "@/lib/api";

function GitHubForm({ existing, onDone, onCancel }: { existing?: GitHubIntegration; onDone: () => void; onCancel?: () => void }) {
  const qc = useQueryClient();
  const [form, setForm] = React.useState({ app_id: "", slug: "", client_id: "", client_secret: "", private_key: "", webhook_secret: "" });
  const [error, setError] = React.useState<unknown>(null);

  React.useEffect(() => {
    if (existing?.config) {
      setForm((f) => ({ ...f, app_id: String(existing.config?.app_id ?? ""), slug: existing.config?.slug ?? "", client_id: existing.config?.client_id ?? "" }));
    }
  }, [existing]);

  const mut = useMutation({
    mutationFn: () =>
      apiPut("/integrations/github", {
        app_id: Number(form.app_id) || 0,
        slug: form.slug.trim(),
        client_id: form.client_id.trim(),
        client_secret: form.client_secret.trim(),
        private_key: form.private_key.trim(),
        webhook_secret: form.webhook_secret.trim(),
      }),
    onSuccess: () => {
      toast.success("GitHub App saved", { description: "Now install the app on your GitHub account to grant repository access." });
      void qc.invalidateQueries({ queryKey: ["integrations", "github"] });
      onDone();
    },
    onError: (e) => setError(e),
  });
  const fields = error instanceof Error && "fields" in error ? ((error as { fields?: Record<string, string> }).fields ?? {}) : {};
  const updating = !!existing?.configured;
  const set = (k: keyof typeof form, v: string) => setForm((s) => ({ ...s, [k]: v }));

  return (
    <form
      className="space-y-4"
      onSubmit={(e) => {
        e.preventDefault();
        setError(null);
        mut.mutate();
      }}
    >
      {error ? <FormError error={error} /> : null}
      <div className="grid gap-4 sm:grid-cols-3">
        <Field label="GitHub App ID" htmlFor="gh-app-id" error={fields.app_id} required>
          <Input id="gh-app-id" value={form.app_id} onChange={(e) => set("app_id", e.target.value)} placeholder="123456" className="font-mono text-[12.5px]" />
        </Field>
        <Field label="App slug" htmlFor="gh-slug" error={fields.slug} required hint="From github.com/apps/<slug>">
          <Input id="gh-slug" value={form.slug} onChange={(e) => set("slug", e.target.value)} placeholder="lowkey-deploy" className="font-mono text-[12.5px]" />
        </Field>
        <Field label="Client ID" htmlFor="gh-client-id" error={fields.client_id} hint="Optional, shown on the app settings page.">
          <Input id="gh-client-id" value={form.client_id} onChange={(e) => set("client_id", e.target.value)} placeholder="Iv1.abc123" className="font-mono text-[12.5px]" />
        </Field>
      </div>
      <div className="grid gap-4 sm:grid-cols-2">
        <Field label="Webhook secret" htmlFor="gh-webhook-secret" error={fields.webhook_secret} required={!updating} hint={updating ? "Leave blank to keep the stored secret." : "Generate a long random value and paste the same value in the GitHub App webhook settings."}>
          <Input id="gh-webhook-secret" type="password" value={form.webhook_secret} onChange={(e) => set("webhook_secret", e.target.value)} autoComplete="new-password" />
        </Field>
        <Field label="Client secret" htmlFor="gh-client-secret" hint="Optional; stored encrypted for completeness.">
          <Input id="gh-client-secret" type="password" value={form.client_secret} onChange={(e) => set("client_secret", e.target.value)} autoComplete="new-password" />
        </Field>
      </div>
      <Field label="Private key (PEM)" htmlFor="gh-private-key" error={fields.private_key} required={!updating} hint={updating ? "Leave blank to keep the stored key. Generate a key in the GitHub App settings and download the .pem file." : "Paste the entire PEM block (BEGIN RSA PRIVATE KEY)."}>
        <Textarea id="gh-private-key" rows={4} value={form.private_key} onChange={(e) => set("private_key", e.target.value)} placeholder="-----BEGIN RSA PRIVATE KEY-----" className="font-mono text-[11.5px]" />
      </Field>
      <div className="flex justify-end gap-2">
        {onCancel ? (
          <Button type="button" variant="outline" onClick={onCancel}>
            Cancel
          </Button>
        ) : null}
        <Button type="submit" loading={mut.isPending}>
          {updating ? "Save changes" : "Save GitHub App"}
        </Button>
      </div>
    </form>
  );
}

export default function GitHubPage() {
  const qc = useQueryClient();
  const [editing, setEditing] = React.useState(false);
  const [disconnectOpen, setDisconnectOpen] = React.useState(false);
  const [branchesFor, setBranchesFor] = React.useState<GitHubRepo | null>(null);

  const { data: me } = useQuery({ queryKey: ["me"], queryFn: () => apiGet<{ permissions: string[] }>("/auth/me"), staleTime: 30_000 });
  const can = (p: string) => (me?.permissions ?? []).includes(p);

  const { data, isLoading, error, refetch } = useQuery({ queryKey: ["integrations", "github"], queryFn: () => apiGet<GitHubIntegration>("/integrations/github") });
  const installed = !!data?.configured && !!data?.installed;
  const { data: reposData, isLoading: reposLoading, error: reposError, refetch: refetchRepos, isFetching: reposFetching } = useQuery({
    queryKey: ["github", "repos"],
    queryFn: () => apiGet<{ repos: GitHubRepo[] }>("/integrations/github/repos"),
    enabled: installed,
    retry: false,
  });
  const { data: branchesData, isLoading: branchesLoading } = useQuery({
    queryKey: ["github", "branches", branchesFor?.full_name],
    queryFn: () => apiGet<{ branches: { name: string; commit: { sha: string } }[] }>(`/integrations/github/repos/${branchesFor?.full_name}/branches`),
    enabled: !!branchesFor,
  });

  const installMut = useMutation({
    mutationFn: () => apiGet<{ url: string }>("/integrations/github/install-url"),
    onSuccess: (res) => {
      window.location.href = res.url;
    },
    onError: (e) => toast.error(errorMessage(e)),
  });
  const disconnectMut = useMutation({
    mutationFn: () => apiDelete("/integrations/github"),
    onSuccess: () => {
      toast.success("GitHub integration removed");
      setDisconnectOpen(false);
      setEditing(false);
      void qc.invalidateQueries({ queryKey: ["integrations", "github"] });
    },
    onError: (e) => toast.error(errorMessage(e)),
  });

  const webhookUrl = data?.webhook_url ?? (typeof window !== "undefined" ? `${window.location.origin}/api/v1/webhooks/github` : "");
  const callbackUrl = data?.callback_url ?? (typeof window !== "undefined" ? `${window.location.origin}/api/v1/integrations/github/callback` : "");

  return (
    <div className="lk-enter">
      <PageHeader
        title="GitHub Integration"
        description="Connect a GitHub App to deploy repositories, read branches and trigger automatic deployments on push. Permissions stay minimal: repository contents (read) and metadata (read)."
        actions={
          installed ? (
            <Button variant="outline" size="sm" onClick={() => void refetchRepos()} loading={reposFetching}>
              <RefreshCw /> Refresh repositories
            </Button>
          ) : null
        }
      />

      {isLoading ? (
        <LoadingState />
      ) : error ? (
        <ErrorState error={error} onRetry={() => void refetch()} />
      ) : !data?.configured || editing ? (
        <div className="grid gap-5 lg:grid-cols-5">
          <Card className="lg:col-span-3">
            <CardHeader>
              <CardTitle className="flex items-center gap-2">
                <GitBranch className="size-4 text-primary" /> {editing ? "Edit GitHub App" : "Configure GitHub App"}
              </CardTitle>
              <CardDescription>All secrets are encrypted at rest with AES-256-GCM and never returned by the API.</CardDescription>
            </CardHeader>
            <CardContent>
              <GitHubForm existing={data} onDone={() => setEditing(false)} onCancel={editing ? () => setEditing(false) : undefined} />
            </CardContent>
          </Card>
          <Card className="h-fit lg:col-span-2">
            <CardHeader>
              <CardTitle className="text-[14px]">Setup checklist</CardTitle>
            </CardHeader>
            <CardContent className="space-y-3 text-[12.5px] leading-relaxed text-muted-foreground">
              <p>
                <span className="font-medium text-foreground">1.</span> In GitHub go to <span className="font-medium text-foreground">Settings → Developer settings → GitHub Apps → New GitHub App</span>.
              </p>
              <p>
                <span className="font-medium text-foreground">2.</span> Set the <span className="font-medium text-foreground">Webhook URL</span> to the value below and choose a strong webhook secret (paste the same secret into this form).
              </p>
              <div className="rounded-lg border border-border bg-background/40 p-3">
                <div className="text-[10.5px] uppercase tracking-wider text-muted-foreground">Webhook URL</div>
                <div className="mt-1 break-all font-mono text-[11.5px] text-foreground">{webhookUrl}</div>
                <div className="mt-3 text-[10.5px] uppercase tracking-wider text-muted-foreground">Callback URL (optional)</div>
                <div className="mt-1 break-all font-mono text-[11.5px] text-foreground">{callbackUrl}</div>
              </div>
              <p>
                <span className="font-medium text-foreground">3.</span> Repository permissions: <span className="font-medium text-foreground">Contents: Read-only</span>, <span className="font-medium text-foreground">Metadata: Read-only</span>. Subscribe to the <span className="font-mono text-[11.5px]">Push</span> event only.
              </p>
              <p>
                <span className="font-medium text-foreground">4.</span> Generate a private key, download the PEM file, and paste it with the App ID and slug above.
              </p>
            </CardContent>
          </Card>
        </div>
      ) : (
        <div className="space-y-5">
          <div className="grid gap-5 lg:grid-cols-2">
            <Card>
              <CardHeader className="flex-row items-start justify-between gap-3">
                <div>
                  <CardTitle className="flex items-center gap-2 text-[15px]">
                    <CheckCircle2 className="size-4 text-success" /> {data.config?.slug}
                  </CardTitle>
                  <CardDescription>
                    App ID <span className="font-mono">{data.config?.app_id}</span>
                    {data.config?.client_id ? (
                      <>
                        {" "}
                        · Client ID <span className="font-mono">{data.config?.client_id}</span>
                      </>
                    ) : null}
                  </CardDescription>
                </div>
                <div className="flex gap-2">
                  <Button variant="outline" size="sm" onClick={() => setEditing(true)} disabled={!can("admin")}>
                    <Settings2 /> Edit
                  </Button>
                  <Button variant="ghost" size="sm" className="text-destructive hover:bg-destructive/10 hover:text-destructive" onClick={() => setDisconnectOpen(true)} disabled={!can("admin")}>
                    <Trash2 /> Remove
                  </Button>
                </div>
              </CardHeader>
              <CardContent className="space-y-4">
                <div className="flex flex-wrap gap-2">
                  <Badge variant={data.secrets_configured?.private_key ? "success" : "outline"}>private key {data.secrets_configured?.private_key ? "stored" : "missing"}</Badge>
                  <Badge variant={data.secrets_configured?.webhook_secret ? "success" : "outline"}>webhook secret {data.secrets_configured?.webhook_secret ? "stored" : "missing"}</Badge>
                  {data.secrets_configured?.client_secret ? <Badge variant="success">client secret stored</Badge> : null}
                </div>
                <div className="rounded-lg border border-border bg-background/40 p-3">
                  <div className="text-[10.5px] uppercase tracking-wider text-muted-foreground">Webhook URL</div>
                  <div className="mt-1 break-all font-mono text-[11.5px]">{webhookUrl}</div>
                </div>
                {data.installed ? (
                  <div className="flex items-center gap-3 rounded-lg border border-success/25 bg-success/8 px-3.5 py-3">
                    <GitFork className="size-4 text-success" />
                    <div className="min-w-0 flex-1">
                      <div className="text-[13px] font-medium">Installed on {data.config?.account || "GitHub"}</div>
                      <div className="text-[11.5px] text-muted-foreground">Installation ID {data.config?.installation_id}</div>
                    </div>
                    <Badge variant="success">Connected</Badge>
                  </div>
                ) : (
                  <div className="space-y-2.5 rounded-lg border border-warning/30 bg-warning/8 px-3.5 py-3">
                    <div className="text-[13px] font-medium">The app is saved but not installed on any GitHub account yet</div>
                    <Button size="sm" onClick={() => installMut.mutate()} loading={installMut.isPending}>
                      <ExternalLink /> Install GitHub App
                    </Button>
                  </div>
                )}
              </CardContent>
            </Card>
            <Card>
              <CardHeader>
                <CardTitle className="flex items-center gap-2 text-[14px]">
                  <Webhook className="size-4 text-primary" /> Push-to-deploy
                </CardTitle>
                <CardDescription>How automatic deployments work</CardDescription>
              </CardHeader>
              <CardContent className="space-y-2.5 text-[12.5px] leading-relaxed text-muted-foreground">
                <p>
                  When you create or edit an application with source type <span className="font-medium text-foreground">Git repository</span>, select a repository from this installation and enable <span className="font-medium text-foreground">Deploy automatically on push</span>.
                </p>
                <p>GitHub then calls the webhook URL above on every push. The control plane verifies the HMAC-SHA256 signature (X-Hub-Signature-256) with your webhook secret before doing anything.</p>
                <p>Matching applications on the pushed branch start a new deployment for the pushed commit. Build logs stream live from the Deployments page.</p>
              </CardContent>
            </Card>
          </div>

          <Card>
            <CardHeader className="flex-row items-center justify-between">
              <div>
                <CardTitle className="flex items-center gap-2 text-[14px]">
                  <KeyRound className="size-4 text-primary" /> Accessible repositories
                </CardTitle>
                <CardDescription>Repositories granted to this GitHub App installation (least-privilege access)</CardDescription>
              </div>
              {installed ? (
                <Button variant="outline" size="sm" onClick={() => void refetchRepos()} loading={reposFetching}>
                  <RefreshCw /> Refresh
                </Button>
              ) : null}
            </CardHeader>
            <CardContent>
              {!installed ? (
                <p className="text-[13px] text-muted-foreground">Install the GitHub App to list repositories.</p>
              ) : reposLoading ? (
                <LoadingState label="Loading repositories from GitHub…" />
              ) : reposError ? (
                <ErrorState error={reposError} title="Could not load repositories from GitHub" onRetry={() => void refetchRepos()} />
              ) : (reposData?.repos ?? []).length === 0 ? (
                <p className="text-[13px] text-muted-foreground">The installation has no repositories yet. Grant access to repositories in the GitHub App installation settings.</p>
              ) : (
                <div className="overflow-x-auto rounded-lg border border-border">
                  <table className="w-full text-left text-[13px]">
                    <thead>
                      <tr className="border-b border-border/70 text-[11px] uppercase tracking-wider text-muted-foreground">
                        <th className="px-3 py-2 font-medium">Repository</th>
                        <th className="px-3 py-2 font-medium">Default branch</th>
                        <th className="hidden px-3 py-2 font-medium md:table-cell">Language</th>
                        <th className="hidden px-3 py-2 font-medium lg:table-cell">Updated</th>
                        <th className="px-3 py-2 text-right font-medium">Branches</th>
                      </tr>
                    </thead>
                    <tbody>
                      {(reposData?.repos ?? []).map((r) => (
                        <tr key={r.full_name} className="border-b border-border/50 last:border-0 hover:bg-muted/30">
                          <td className="px-3 py-2.5">
                            <div className="flex items-center gap-2">
                              <GitBranch className="size-3.5 text-muted-foreground" />
                              <span className="font-medium">{r.full_name}</span>
                              {r.private ? <Badge variant="outline">private</Badge> : null}
                            </div>
                            {r.description ? <div className="mt-0.5 line-clamp-1 pl-5 text-[11.5px] text-muted-foreground">{r.description}</div> : null}
                          </td>
                          <td className="px-3 py-2.5 font-mono text-[12px]">{r.default_branch}</td>
                          <td className="hidden px-3 py-2.5 text-muted-foreground md:table-cell">{r.language || "—"}</td>
                          <td className="hidden px-3 py-2.5 text-[12px] text-muted-foreground lg:table-cell">{timeAgo(r.updated_at)}</td>
                          <td className="px-3 py-2.5 text-right">
                            <Button variant="outline" size="sm" onClick={() => setBranchesFor(r)}>
                              View branches
                            </Button>
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
            </CardContent>
          </Card>
        </div>
      )}

      <Alert className="mt-5">
        <div>
          <AlertTitle>Webhook security</AlertTitle>
          <AlertDescription>
            Deploy webhook requests are rejected unless the HMAC-SHA256 signature matches your stored webhook secret (constant-time comparison). Webhook deliveries only start deployments for applications with auto-deploy enabled on the exact pushed branch.
          </AlertDescription>
        </div>
      </Alert>

      <Dialog open={!!branchesFor} onOpenChange={(o) => !o && setBranchesFor(null)}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle className="font-mono text-[15px]">{branchesFor?.full_name}</DialogTitle>
            <DialogDescription>Branches available for deployments. Choose one in the application&apos;s Git source settings.</DialogDescription>
          </DialogHeader>
          {branchesLoading ? (
            <LoadingState label="Loading branches…" />
          ) : (branchesData?.branches ?? []).length === 0 ? (
            <p className="text-[13px] text-muted-foreground">No branches returned.</p>
          ) : (
            <div className="max-h-72 space-y-1.5 overflow-y-auto">
              {branchesData!.branches.map((b) => (
                <div key={b.name} className="flex items-center justify-between rounded-lg border border-border/70 px-3 py-2">
                  <span className="font-mono text-[12.5px]">{b.name}</span>
                  <span className="font-mono text-[11px] text-muted-foreground">{b.commit.sha.slice(0, 8)}</span>
                </div>
              ))}
            </div>
          )}
        </DialogContent>
      </Dialog>

      <ConfirmDialog
        open={disconnectOpen}
        onOpenChange={setDisconnectOpen}
        title="Remove GitHub integration?"
        description="Stored secrets and the installation link are deleted. Existing applications keep their repository URLs but lose automatic deployments and private repository access until you configure GitHub again."
        confirmLabel="Remove integration"
        destructive
        loading={disconnectMut.isPending}
        onConfirm={() => disconnectMut.mutate()}
      />

      <CodeBlock className="hidden" code="" />
    </div>
  );
}

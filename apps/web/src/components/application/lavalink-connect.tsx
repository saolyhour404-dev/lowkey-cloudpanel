"use client";

import * as React from "react";
import { useQuery } from "@tanstack/react-query";
import { Eye, EyeOff, Music } from "lucide-react";
import { toast } from "sonner";
import { Badge, Button, Card, CardContent, CardDescription, CardHeader, CardTitle } from "@lowkey/ui";
import type { EnvVar } from "@lowkey/types";
import { apiGet, apiPost, errorMessage } from "@/lib/api";
import { CodeBlock } from "@/components/code-block";
import { CopyButton, InfoRow } from "@/components/shared";
import type { TabProps } from "@/lib/app-detail";

export function LavalinkConnectCard({ detail, can }: Pick<TabProps, "detail" | "can">) {
  const { application: app, node } = detail;
  const isLavalink = [app.docker_image, app.current_image, app.name]
    .map((v) => (v ?? "").toLowerCase())
    .some((v) => v.includes("lavalink"));

  const envQuery = useQuery({
    queryKey: ["applications", app.id, "env"],
    queryFn: () => apiGet<{ env: EnvVar[] }>(`/applications/${app.id}/env`),
    enabled: isLavalink,
  });
  const [password, setPassword] = React.useState<string | null>(null);
  const [revealing, setRevealing] = React.useState(false);

  const env = envQuery.data?.env ?? [];
  const pwVar = env.find((e) => e.key === "LAVALINK_SERVER_PASSWORD");
  const pwUpdatedAt = pwVar?.updated_at;
  React.useEffect(() => {
    setPassword(null);
  }, [pwUpdatedAt]);

  if (!isLavalink) return null;

  let host = node?.public_ip ?? "";
  if (app.default_url) {
    try {
      host = new URL(app.default_url).hostname;
    } catch {
      /* keep node IP */
    }
  }
  const port = app.public_port ?? app.port ?? 2333;
  const deployed = Boolean(app.public_port);
  const httpUrl = deployed && host ? `http://${host}:${port}` : "";
  const wsUrl = deployed && host ? `ws://${host}:${port}/v4/websocket` : "";
  const pwValue = password ?? "<LAVALINK_SERVER_PASSWORD>";

  const reveal = async () => {
    if (!pwVar) return;
    if (password) {
      setPassword(null);
      return;
    }
    setRevealing(true);
    try {
      const res = await apiPost<{ value: string }>(`/env/${pwVar.id}/reveal`);
      setPassword(res.value);
    } catch (e) {
      toast.error(errorMessage(e));
    } finally {
      setRevealing(false);
    }
  };

  const nodeSnippet = `// Node.js — lavalink-client / Shoukaku / Riffy
const nodes = [{
  host: "${host || "<node-ip>"}",
  port: ${port},
  password: "${pwValue}",
  secure: false,
}];`;

  const pythonSnippet = `# Python — wavelink 3
import wavelink

node = wavelink.Node(
    uri="${httpUrl || "http://<node-ip>:<public-port>"}",
    password="${pwValue}",
)`;

  return (
    <Card className="border-primary/25">
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          <Music className="size-4 text-primary" /> Connect your bot to Lavalink
        </CardTitle>
        <CardDescription>
          Lavalink v4 is ready as a Discord audio node. Copy these settings into your bot; the password is generated automatically on deploy.
        </CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        {!deployed ? (
          <div className="rounded-lg border border-border/70 bg-background/40 px-3 py-2 text-[12.5px] text-muted-foreground">
            Deploy this application first — the public host and port are assigned automatically and stay stable across redeploys.
          </div>
        ) : null}
        <div className="grid gap-x-8 gap-y-1 md:grid-cols-2">
          <div className="divide-y divide-border/60">
            <InfoRow label="Host">
              <span className="inline-flex items-center gap-1.5">
                <code className="rounded bg-muted px-1.5 py-0.5 font-mono text-[11.5px]">{host || "pending"}</code>
                {host ? <CopyButton value={host} label="Copy host" variant="outline" size="sm" /> : null}
              </span>
            </InfoRow>
            <InfoRow label="Port">
              <span className="inline-flex items-center gap-1.5">
                <code className="rounded bg-muted px-1.5 py-0.5 font-mono text-[11.5px]">{deployed ? port : "pending deploy"}</code>
                {deployed ? <CopyButton value={String(port)} label="Copy port" variant="outline" size="sm" /> : null}
              </span>
            </InfoRow>
            <InfoRow label="Secure (TLS)">
              <Badge variant="outline">false</Badge>
            </InfoRow>
          </div>
          <div className="divide-y divide-border/60">
            <InfoRow label="HTTP / WS base">
              {httpUrl ? (
                <span className="inline-flex flex-wrap items-center gap-1.5">
                  <code className="break-all rounded bg-muted px-1.5 py-0.5 font-mono text-[11.5px]">{httpUrl}</code>
                  <CopyButton value={httpUrl} label="Copy URL" variant="outline" size="sm" />
                </span>
              ) : (
                <span className="text-[12px] text-muted-foreground">Assigned on deploy</span>
              )}
            </InfoRow>
            <InfoRow label="WebSocket">
              {wsUrl ? <code className="break-all font-mono text-[11.5px]">{wsUrl}</code> : <span className="text-[12px] text-muted-foreground">Assigned on deploy</span>}
            </InfoRow>
            <InfoRow label="Password">
              <div className="flex flex-wrap items-center gap-1.5">
                {password ? (
                  <>
                    <code className="break-all rounded bg-muted px-1.5 py-0.5 font-mono text-[11.5px]">{password}</code>
                    <CopyButton value={password} label="Copy password" variant="outline" size="sm" />
                  </>
                ) : (
                  <span className="font-mono text-[11.5px] text-muted-foreground">{pwVar ? "••••••••••••••••••••" : "not configured"}</span>
                )}
                {pwVar && can("manage") ? (
                  <Button type="button" variant="outline" size="sm" onClick={() => void reveal()} loading={revealing}>
                    {password ? <EyeOff /> : <Eye />} {password ? "Hide" : "Reveal"}
                  </Button>
                ) : null}
              </div>
            </InfoRow>
          </div>
        </div>
        <p className="text-[12px] text-muted-foreground">
          {pwVar
            ? "Reveal the password to fill the snippets below with the real value. It is stored as the secret env var "
            : "The server password is controlled by the "}
          <code className="rounded bg-muted px-1 font-mono text-[11px]">LAVALINK_SERVER_PASSWORD</code>
          {pwVar ? " and can be changed in Environment variables (redeploy afterwards)." : " environment variable."}
        </p>
        <div className="grid gap-4 lg:grid-cols-2">
          <div>
            <div className="mb-1.5 text-[11px] font-semibold uppercase tracking-wider text-muted-foreground">Node.js client</div>
            <CodeBlock code={nodeSnippet} maxHeight={170} />
          </div>
          <div>
            <div className="mb-1.5 text-[11px] font-semibold uppercase tracking-wider text-muted-foreground">Python (wavelink)</div>
            <CodeBlock code={pythonSnippet} maxHeight={170} />
          </div>
        </div>
        <p className="text-[12px] text-muted-foreground">
          REST calls use the header <code className="rounded bg-muted px-1 font-mono text-[11px]">Authorization: {password ?? "&lt;password&gt;"}</code>; WebSocket clients authenticate with the same password and the host/port above.
        </p>
      </CardContent>
    </Card>
  );
}

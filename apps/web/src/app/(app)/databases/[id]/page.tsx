"use client";

import * as React from "react";
import Link from "next/link";
import { useParams, useRouter } from "next/navigation";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Activity, ArrowLeft, Archive, Database, Eye, EyeOff, Play, RefreshCw, Server, ShieldAlert, Square, Terminal, Trash2 } from "lucide-react";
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
  Checkbox,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  Input,
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
  cn,
  formatDate,
  formatMB,
  formatUptime,
  timeAgo,
} from "@lowkey/ui";
import type { Backup, ContainerStat, DatabaseInstance, Environment, Node, Project } from "@lowkey/types";
import { LogViewer } from "@/components/logs";
import { CodeBlock } from "@/components/code-block";
import { ConfirmDialog, EmptyState, ErrorState, InfoRow, LoadingState, RelativeTime, StatusBadge } from "@/components/shared";
import { apiDelete, apiGet, apiPost, errorMessage } from "@/lib/api";
import { dbTypeLabel } from "@/lib/format";

interface DatabaseDetail {
  database: DatabaseInstance;
  project?: Project;
  environment?: Environment;
  node?: Node;
  connection: Record<string, unknown>;
  backups?: Backup[] | null;
}

const DB_COLORS: Record<string, string> = {
  postgres: "bg-info/12 text-info",
  mysql: "bg-warning/12 text-warning",
  mariadb: "bg-warning/12 text-warning",
  mongo: "bg-success/12 text-success",
  redis: "bg-destructive/12 text-destructive",
};

interface ConnectionSnippet {
  id: string;
  label: string;
  code: string;
}

// Connection snippets for the most common frameworks. The connection values
// are the ones the panel generated; passwords are only included after the
// audited reveal, otherwise a placeholder is shown.
function buildConnectionSnippets(dbType: string, host: string, port: number, database: string, username: string, password: string): ConnectionSnippet[] {
  const pw = password ? encodeURIComponent(password) : "<password>";
  const raw = password || "<password>";
  const mysqlish = dbType === "mysql" || dbType === "mariadb";
  const laravel: string[] = [];
  if (dbType === "postgres") {
    laravel.push("DB_CONNECTION=pgsql");
  } else if (dbType === "mysql") {
    laravel.push("DB_CONNECTION=mysql");
  } else if (dbType === "mariadb") {
    laravel.push("DB_CONNECTION=mariadb");
  } else if (dbType === "mongo") {
    laravel.push("# needs mongodb/laravel-mongodb and the PHP mongodb extension", "DB_CONNECTION=mongodb");
  }
  if (dbType === "redis") {
    laravel.push("# composer require predis/predis (or enable the phpredis extension)", `REDIS_HOST=${host}`, `REDIS_PORT=${port}`, `REDIS_PASSWORD=${raw}`, "REDIS_CLIENT=predis");
  } else {
    laravel.push(`DB_HOST=${host}`, `DB_PORT=${port}`, `DB_DATABASE=${database}`, `DB_USERNAME=${username}`, `DB_PASSWORD=${raw}`);
  }

  let flask: string[] = [];
  let node: string[] = [];
  let uri = "";
  if (dbType === "postgres") {
    uri = `postgresql://${username}:${pw}@${host}:${port}/${database}?sslmode=disable`;
    flask = [
      "# pip install flask sqlalchemy psycopg2-binary",
      `# env: DATABASE_URL=postgresql+psycopg2://${username}:${pw}@${host}:${port}/${database}`,
      "import os",
      "from flask import Flask",
      "from sqlalchemy import create_engine",
      "",
      "app = Flask(__name__)",
      'engine = create_engine(os.environ["DATABASE_URL"])',
    ];
    node = ["# npm install pg", `DATABASE_URL=${uri}`];
  } else if (mysqlish) {
    uri = `mysql://${username}:${pw}@${host}:${port}/${database}`;
    flask = [
      "# pip install flask sqlalchemy pymysql cryptography",
      `# env: DATABASE_URL=mysql+pymysql://${username}:${pw}@${host}:${port}/${database}`,
      "import os",
      "from flask import Flask",
      "from sqlalchemy import create_engine",
      "",
      "app = Flask(__name__)",
      'engine = create_engine(os.environ["DATABASE_URL"])',
    ];
    node = ["# npm install mysql2", `DATABASE_URL=${uri}`];
  } else if (dbType === "mongo") {
    uri = `mongodb://${username}:${pw}@${host}:${port}/${database}?authSource=admin`;
    flask = [
      "# pip install flask pymongo",
      `# env: MONGO_URI=${uri}`,
      "import os",
      "from flask import Flask",
      "from pymongo import MongoClient",
      "",
      "app = Flask(__name__)",
      'client = MongoClient(os.environ["MONGO_URI"])',
      `db = client["${database}"]`,
    ];
    node = ["# npm install mongodb", `MONGODB_URI=${uri}`];
  } else {
    uri = `redis://:${pw}@${host}:${port}/0`;
    flask = [
      "# pip install flask redis",
      `# env: REDIS_URL=${uri}`,
      "import os",
      "from flask import Flask",
      "import redis",
      "",
      "app = Flask(__name__)",
      'r = redis.from_url(os.environ["REDIS_URL"])',
    ];
    node = ["# npm install redis", `REDIS_URL=${uri}`];
  }
  return [
    { id: "laravel", label: "Laravel (.env)", code: laravel.join("\n") },
    { id: "flask", label: "Python (Flask)", code: flask.join("\n") },
    { id: "node", label: "Node.js", code: node.join("\n") },
    { id: "url", label: "Connection URL", code: uri },
  ];
}

function ConnectionTab({ detail, can }: { detail: DatabaseDetail; can: (p: string) => boolean }) {
  const [creds, setCreds] = React.useState<{ password: string; uri: string; username: string; host: string; port: number; database: string } | null>(null);
  const [externalCreds, setExternalCreds] = React.useState<string | null>(null);
  const [snippet, setSnippet] = React.useState("laravel");
  const [busy, setBusy] = React.useState(false);
  const db = detail.database;
  const conn = detail.connection as { host: string; port: number; database: string; username: string; uri: string; external_host?: string; external_port?: number; external_uri?: string };
  const snippets = buildConnectionSnippets(db.type, conn.host, conn.port, conn.database, conn.username, creds?.password ?? "");
  const activeSnippet = snippets.find((s) => s.id === snippet) ?? snippets[0];

  const reveal = async (external: boolean) => {
    setBusy(true);
    try {
      const res = await apiPost<{ password: string; uri: string; username: string; host: string; port: number; database: string }>(`/databases/${db.id}/credentials/reveal${external ? "?external=true" : ""}`);
      if (external) setExternalCreds(res.uri);
      else setCreds(res);
    } catch (e) {
      toast.error(errorMessage(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="space-y-5">
      {db.status !== "running" ? (
        <Alert variant={db.status === "failed" ? "destructive" : "info"}>
          <div>
            <AlertTitle>{db.status === "failed" ? "Provisioning failed" : db.status === "creating" ? "Provisioning in progress…" : `Database is ${db.status}`}</AlertTitle>
            <AlertDescription>{db.status_message ?? (db.status === "creating" ? "The node is pulling the engine image and initializing storage. Connection details appear once it is ready." : "Start the database to accept connections.")}</AlertDescription>
          </div>
        </Alert>
      ) : null}

      <div className="grid gap-5 lg:grid-cols-2">
        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2 text-[14px]">
              <Terminal className="size-4 text-primary" /> Internal connection
            </CardTitle>
            <CardDescription>Reachable only from containers attached to the lowkey-net bridge network on {detail.node?.name ?? "the node"} (for example your applications).</CardDescription>
          </CardHeader>
          <CardContent className="space-y-4">
            <div className="divide-y divide-border/60">
              <InfoRow label="Host">
                <span className="font-mono text-[12px]">{conn.host}</span>
              </InfoRow>
              <InfoRow label="Port">
                <span className="font-mono text-[12px]">{conn.port}</span>
              </InfoRow>
              <InfoRow label="Database">
                <span className="font-mono text-[12px]">{conn.database}</span>
              </InfoRow>
              <InfoRow label="Username">
                <span className="font-mono text-[12px]">{conn.username}</span>
              </InfoRow>
              <InfoRow label="Password">
                {creds ? <span className="break-all font-mono text-[12px]">{creds.password}</span> : <span className="font-mono tracking-widest text-muted-foreground">••••••••••••••••</span>}
              </InfoRow>
            </div>
            <div>
              <div className="mb-1.5 text-[11px] font-semibold uppercase tracking-wider text-muted-foreground">Connection URI</div>
              <CodeBlock code={creds ? creds.uri : conn.uri.replace(/@/, ":<password>@")} wrap maxHeight={110} />
            </div>
            <Button variant="outline" size="sm" onClick={() => (creds ? setCreds(null) : void reveal(false))} loading={busy} disabled={!can("manage") || db.status !== "running"}>
              {creds ? <EyeOff /> : <Eye />} {creds ? "Hide credentials" : "Reveal credentials (audited)"}
            </Button>
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2 text-[14px]">
              <ShieldAlert className="size-4 text-warning" /> External access
            </CardTitle>
            <CardDescription>Public exposure is disabled by default. Enable it only when you understand the firewall implications.</CardDescription>
          </CardHeader>
          <CardContent className="space-y-4">
            {db.external_access && conn.external_host && conn.external_port ? (
              <>
                <Alert variant="warning">
                  <div>
                    <AlertTitle>Published on the node&apos;s public interface</AlertTitle>
                    <AlertDescription>
                      {conn.external_host}:{conn.external_port} forwards to this database. Restrict access with <Link href={`/firewall?node=${db.node_id}`} className="text-primary hover:underline">firewall rules</Link> and use strong credentials.
                    </AlertDescription>
                  </div>
                </Alert>
                <div className="divide-y divide-border/60">
                  <InfoRow label="External host">
                    <span className="font-mono text-[12px]">{conn.external_host}</span>
                  </InfoRow>
                  <InfoRow label="External port">
                    <span className="font-mono text-[12px]">{conn.external_port}</span>
                  </InfoRow>
                </div>
                <div>
                  <div className="mb-1.5 text-[11px] font-semibold uppercase tracking-wider text-muted-foreground">External URI</div>
                  <CodeBlock code={externalCreds ?? String(conn.external_uri).replace(/@/, ":<password>@")} wrap maxHeight={110} />
                </div>
                <Button variant="outline" size="sm" onClick={() => (externalCreds ? setExternalCreds(null) : void reveal(true))} loading={busy} disabled={!can("manage")}>
                  {externalCreds ? <EyeOff /> : <Eye />} {externalCreds ? "Hide external URI" : "Reveal external URI (audited)"}
                </Button>
              </>
            ) : (
              <div className="rounded-lg border border-dashed border-border px-4 py-6 text-[13px] text-muted-foreground">
                This database is not reachable from the internet. Applications on the same node connect using the internal hostname above. External access can only be chosen when the database is created.
              </div>
            )}
          </CardContent>
        </Card>
      </div>

      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2 text-[14px]">
            <Terminal className="size-4 text-primary" /> Connect from Laravel, Python (Flask), Node.js and more
          </CardTitle>
          <CardDescription>
            Copy a snippet into your application. Use the <span className="font-mono">Internal connection</span> values as environment variables (Environment Variables tab) or
            directly in your code, then redeploy the application on the same node — containers share the <span className="font-mono">lowkey-net</span> network and resolve the
            database by its hostname above. Reveal the credentials first to fill in the real password instead of <span className="font-mono">&lt;password&gt;</span>.
          </CardDescription>
        </CardHeader>
        <CardContent className="space-y-3">
          <div className="flex flex-wrap gap-1.5">
            {snippets.map((s) => (
              <Button key={s.id} variant={snippet === s.id ? "default" : "outline"} size="sm" onClick={() => setSnippet(s.id)}>
                {s.label}
              </Button>
            ))}
          </div>
          {activeSnippet ? <CodeBlock code={activeSnippet.code} wrap maxHeight={260} /> : null}
          <div className="flex flex-wrap items-center gap-2">
            <Button variant="outline" size="sm" onClick={() => (creds ? setCreds(null) : void reveal(false))} loading={busy} disabled={!can("manage") || db.status !== "running"}>
              {creds ? <EyeOff /> : <Eye />} {creds ? "Hide password in snippets" : "Fill in the real password (audited reveal)"}
            </Button>
            {!creds ? <span className="text-[12px] text-muted-foreground">Snippets currently show a password placeholder.</span> : null}
          </div>
          {db.type === "mongo" ? (
            <p className="text-[12px] leading-relaxed text-muted-foreground">
              MongoDB authenticates against the <span className="font-mono">admin</span> database (<span className="font-mono">authSource=admin</span>). The generated user is a root user, so
              any database in this instance is reachable.
            </p>
          ) : null}
          {db.type === "redis" ? (
            <p className="text-[12px] leading-relaxed text-muted-foreground">
              Redis has no database names: the database name field is unused and every key lives in the default DB 0. Laravel needs <span className="font-mono">predis/predis</span> (or the
              phpredis extension) to use <span className="font-mono">REDIS_CLIENT=predis</span>.
            </p>
          ) : null}
        </CardContent>
      </Card>
    </div>
  );
}

function MetricsPanel({ dbId, running }: { dbId: string; running: boolean }) {
  const { data } = useQuery({ queryKey: ["databases", dbId, "metrics"], queryFn: () => apiGet<{ stats: ContainerStat[]; offline: boolean }>(`/databases/${dbId}/metrics`), refetchInterval: 8000, enabled: running });
  const stat = data?.stats?.[0];
  if (!running) return <p className="text-[13px] text-muted-foreground">Start the database to collect metrics.</p>;
  if (!stat) return <p className="text-[13px] text-muted-foreground">Collecting sample…</p>;
  return (
    <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
      {[
        { label: "CPU", value: `${stat.cpu_percent.toFixed(1)}%` },
        { label: "Memory", value: `${formatMB(stat.mem_used_mb)} / ${formatMB(stat.mem_limit_mb)}` },
        { label: "Network RX / TX", value: `${formatMB((stat.net_rx_bytes ?? 0) / 1048576)} / ${formatMB((stat.net_tx_bytes ?? 0) / 1048576)}` },
        { label: "Restarts / Uptime", value: `${stat.restarts} / ${formatUptime(stat.uptime_seconds)}` },
      ].map((i) => (
        <div key={i.label} className="rounded-xl border border-border bg-card p-4">
          <div className="text-[11px] uppercase tracking-wider text-muted-foreground">{i.label}</div>
          <div className="mt-1.5 font-mono text-[16px] font-semibold">{i.value}</div>
        </div>
      ))}
    </div>
  );
}

export default function DatabaseDetailPage() {
  const params = useParams<{ id: string }>();
  const router = useRouter();
  const qc = useQueryClient();
  const id = params.id;
  const { data: me } = useQuery({ queryKey: ["me"], queryFn: () => apiGet<{ permissions: string[] }>("/auth/me"), staleTime: 30_000 });
  const can = (p: string) => (me?.permissions ?? []).includes(p);

  const { data: detail, isLoading, error, refetch } = useQuery({
    queryKey: ["databases", id],
    queryFn: () => apiGet<DatabaseDetail>(`/databases/${id}`),
    refetchInterval: (query) => {
      const s = (query.state.data as DatabaseDetail | undefined)?.database.status;
      return s === "creating" ? 2500 : 20_000;
    },
  });

  const [deleteOpen, setDeleteOpen] = React.useState(false);
  const [deleteData, setDeleteData] = React.useState(false);
  const [confirmName, setConfirmName] = React.useState("");

  const invalidate = () => {
    void qc.invalidateQueries({ queryKey: ["databases"] });
    void qc.invalidateQueries({ queryKey: ["databases", id] });
    void qc.invalidateQueries({ queryKey: ["dashboard"] });
  };
  const actionMut = useMutation({
    mutationFn: (action: string) => apiPost(`/databases/${id}/actions/${action}`),
    onSuccess: (_r, action) => {
      toast.success(`Database ${action === "stop" ? "stopped" : action === "start" ? "started" : "restarted"}`);
      invalidate();
    },
    onError: (e) => toast.error(errorMessage(e)),
  });
  const backupMut = useMutation({
    mutationFn: () => apiPost("/backups", { type: "database", target_id: id, storage: "local" }),
    onSuccess: () => {
      toast.success("Backup started", { description: "Progress and verification are shown on the Backups page." });
      void qc.invalidateQueries({ queryKey: ["backups"] });
      void qc.invalidateQueries({ queryKey: ["databases", id] });
    },
    onError: (e) => toast.error(errorMessage(e)),
  });
  const deleteMut = useMutation({
    mutationFn: () => apiDelete(`/databases/${id}${deleteData ? `?delete_volume=true&confirm=${encodeURIComponent(confirmName)}` : ""}`),
    onSuccess: () => {
      toast.success("Database removed");
      void qc.invalidateQueries({ queryKey: ["databases"] });
      router.push("/databases");
    },
    onError: (e) => toast.error(errorMessage(e)),
  });

  if (isLoading) return <LoadingState label="Loading database…" />;
  if (error || !detail) {
    return (
      <div className="space-y-4">
        <ErrorState error={error ?? new Error("Database not found")} onRetry={() => void refetch()} />
        <Button asChild variant="outline">
          <Link href="/databases">
            <ArrowLeft /> Back to databases
          </Link>
        </Button>
      </div>
    );
  }
  const db = detail.database;
  const backups = detail.backups ?? [];
  const running = db.status === "running";

  return (
    <div className="lk-enter">
      <Link href="/databases" className="inline-flex items-center gap-1.5 text-[12.5px] text-muted-foreground hover:text-foreground">
        <ArrowLeft className="size-3.5" /> Databases
      </Link>
      <div className="mb-6 mt-2 flex flex-col gap-4 lg:flex-row lg:items-start lg:justify-between">
        <div className="flex items-start gap-3.5">
          <span className={cn("mt-0.5 flex size-10 shrink-0 items-center justify-center rounded-xl", DB_COLORS[db.type] ?? "bg-muted")}>
            <Database className="size-5" />
          </span>
          <div>
            <div className="flex flex-wrap items-center gap-2.5">
              <h1 className="text-[22px] font-semibold leading-tight tracking-[-0.02em]">{db.name}</h1>
              <StatusBadge status={db.status} pulse={db.status === "creating"} />
              <Badge variant="outline">
                {dbTypeLabel(db.type)} {db.version}
              </Badge>
            </div>
            <div className="mt-1.5 flex flex-wrap items-center gap-x-3 gap-y-1 text-[12.5px] text-muted-foreground">
              {detail.project ? (
                <Link href={`/projects/${detail.project.id}`} className="hover:text-foreground hover:underline">
                  {detail.project.name}
                </Link>
              ) : null}
              {detail.node ? (
                <Link href={`/nodes/${detail.node.id}`} className="inline-flex items-center gap-1 hover:text-foreground hover:underline">
                  <Server className="size-3.5" /> {detail.node.name}
                </Link>
              ) : null}
              <span>· created {timeAgo(db.created_at)}</span>
              {db.external_access ? <Badge variant="warning">External access enabled</Badge> : <Badge variant="success">Internal only</Badge>}
            </div>
          </div>
        </div>
        <div className="flex flex-wrap gap-2">
          <Button variant="outline" size="sm" onClick={() => backupMut.mutate()} loading={backupMut.isPending} disabled={!can("operate") || !running}>
            <Archive /> Back up now
          </Button>
          <Button variant="outline" size="sm" onClick={() => actionMut.mutate("restart")} loading={actionMut.isPending && actionMut.variables === "restart"} disabled={!can("operate") || !running}>
            <RefreshCw /> Restart
          </Button>
          {running ? (
            <Button variant="outline" size="sm" onClick={() => actionMut.mutate("stop")} loading={actionMut.isPending && actionMut.variables === "stop"} disabled={!can("operate")}>
              <Square /> Stop
            </Button>
          ) : (
            <Button variant="outline" size="sm" onClick={() => actionMut.mutate("start")} loading={actionMut.isPending && actionMut.variables === "start"} disabled={!can("operate") || db.status === "creating" || db.status === "failed"}>
              <Play /> Start
            </Button>
          )}
          <Button
            variant="outline"
            size="sm"
            className="text-destructive hover:bg-destructive/10 hover:text-destructive"
            onClick={() => {
              setDeleteData(false);
              setConfirmName("");
              setDeleteOpen(true);
            }}
            disabled={!can("manage") || db.status === "creating"}
          >
            <Trash2 /> Delete
          </Button>
        </div>
      </div>

      <Tabs defaultValue="connection">
        <div className="-mx-4 overflow-x-auto px-4 pb-1 sm:mx-0 sm:px-0">
          <TabsList>
            <TabsTrigger value="connection">
              <Terminal className="hidden sm:block" /> Connection
            </TabsTrigger>
            <TabsTrigger value="backups">
              <Archive className="hidden sm:block" /> Backups
            </TabsTrigger>
            <TabsTrigger value="logs">
              <Activity className="hidden sm:block" /> Logs
            </TabsTrigger>
            <TabsTrigger value="metrics">
              <Activity className="hidden sm:block" /> Metrics
            </TabsTrigger>
          </TabsList>
        </div>
        <TabsContent value="connection" className="space-y-5">
          <div className="grid gap-5 lg:grid-cols-3">
            <div className="space-y-5 lg:col-span-2">
              <ConnectionTab detail={detail} can={can} />
            </div>
            <Card className="h-fit">
              <CardHeader>
                <CardTitle className="text-[14px]">Instance</CardTitle>
                <CardDescription>Placement and resource limits</CardDescription>
              </CardHeader>
              <CardContent className="divide-y divide-border/60 pt-0">
                <InfoRow label="Engine">
                  {dbTypeLabel(db.type)} {db.version}
                </InfoRow>
                <InfoRow label="Container">
                  <span className="font-mono text-[11.5px]">{db.container_name}</span>
                </InfoRow>
                <InfoRow label="CPU / memory">
                  {db.cpu_limit} CPU · {formatMB(db.memory_limit_mb)}
                </InfoRow>
                <InfoRow label="Storage reservation">{formatMB(db.storage_mb)}</InfoRow>
                <InfoRow label="Node">{detail.node?.name ?? "—"}</InfoRow>
                <InfoRow label="Data directory">
                  <span className="font-mono text-[11px]">/opt/lowkey/data/databases/{db.id}</span>
                </InfoRow>
                <InfoRow label="Created">{formatDate(db.created_at)}</InfoRow>
              </CardContent>
            </Card>
          </div>
        </TabsContent>
        <TabsContent value="backups">
          <Card>
            <CardHeader className="flex-row items-center justify-between">
              <div>
                <CardTitle className="text-[14px]">Backups of {db.name}</CardTitle>
                <CardDescription>Dumps are taken on the node, uploaded to the backup destination, checksum-verified, and can be restored from the Backups page.</CardDescription>
              </div>
              <Button size="sm" onClick={() => backupMut.mutate()} loading={backupMut.isPending} disabled={!can("operate") || !running}>
                <Archive /> Back up now
              </Button>
            </CardHeader>
            <CardContent>
              {backups.length === 0 ? (
                <EmptyState icon={Archive} title="No backups yet" description="Create a backup now or configure a schedule on the Backups page." className="border-0 py-8" />
              ) : (
                <div className="overflow-x-auto rounded-lg border border-border">
                  <table className="w-full text-left text-[13px]">
                    <thead>
                      <tr className="border-b border-border/70 text-[11px] uppercase tracking-wider text-muted-foreground">
                        <th className="px-3 py-2 font-medium">Backup</th>
                        <th className="px-3 py-2 font-medium">Status</th>
                        <th className="px-3 py-2 font-medium">Verified</th>
                        <th className="px-3 py-2 text-right font-medium">Size</th>
                        <th className="px-3 py-2 text-right font-medium">Created</th>
                      </tr>
                    </thead>
                    <tbody>
                      {backups.map((b) => (
                        <tr key={b.id} className="border-b border-border/50 last:border-0">
                          <td className="px-3 py-2.5">
                            <div className="font-medium">{b.name}</div>
                            <div className="font-mono text-[11px] text-muted-foreground">{b.file_name || "—"}</div>
                          </td>
                          <td className="px-3 py-2.5">
                            <StatusBadge status={b.status} />
                          </td>
                          <td className="px-3 py-2.5">{b.verified ? <Badge variant="success">verified</Badge> : <Badge variant="outline">no</Badge>}</td>
                          <td className="px-3 py-2.5 text-right font-mono text-[11.5px] text-muted-foreground">{b.size_bytes ? formatMB(b.size_bytes / 1048576) : "—"}</td>
                          <td className="px-3 py-2.5 text-right text-muted-foreground">
                            <RelativeTime value={b.created_at} />
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
              <div className="mt-3 text-right">
                <Button variant="ghost" size="sm" asChild>
                  <Link href="/backups">Open Backups & restore</Link>
                </Button>
              </div>
            </CardContent>
          </Card>
        </TabsContent>
        <TabsContent value="logs">
          {running ? <LogViewer wsPath={`/ws/logs?database_id=${db.id}&tail=200`} height="h-[460px]" /> : <EmptyState icon={Terminal} title="Database is not running" description="Start the database to stream its container logs." />}
        </TabsContent>
        <TabsContent value="metrics">
          <MetricsPanel dbId={db.id} running={running} />
        </TabsContent>
      </Tabs>

      <Dialog open={deleteOpen} onOpenChange={setDeleteOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Delete database {db.name}?</DialogTitle>
            <DialogDescription>The container is stopped and removed. Without the option below, the data directory stays on the node under /opt/lowkey/data/databases/{db.id.slice(0, 8)}…</DialogDescription>
          </DialogHeader>
          <label className="flex items-start gap-2.5 rounded-lg border border-destructive/30 bg-destructive/5 px-3 py-2.5 text-[13px]">
            <Checkbox checked={deleteData} onCheckedChange={(c) => setDeleteData(c === true)} className="mt-0.5" />
            <span>
              <span className="font-medium">Permanently delete the data directory</span>
              <span className="mt-0.5 block text-[12px] text-muted-foreground">This cannot be undone. The node must be online.</span>
            </span>
          </label>
          {deleteData ? (
            <div className="space-y-1.5">
              <div className="text-[12.5px] text-muted-foreground">
                Type <span className="font-mono font-medium text-foreground">{db.name}</span> to confirm data deletion.
              </div>
              <Input value={confirmName} onChange={(e) => setConfirmName(e.target.value)} placeholder={db.name} />
            </div>
          ) : null}
          {deleteMut.error ? <p className="text-[12.5px] text-destructive">{errorMessage(deleteMut.error)}</p> : null}
          <DialogFooter>
            <Button variant="outline" onClick={() => setDeleteOpen(false)}>
              Cancel
            </Button>
            <Button variant="destructive" loading={deleteMut.isPending} disabled={deleteData && confirmName !== db.name} onClick={() => deleteMut.mutate()}>
              {deleteData ? "Delete database & data" : "Delete database"}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}

export { ConfirmDialog };

"use client";

import * as React from "react";
import { useQuery } from "@tanstack/react-query";
import { Braces, ChevronLeft, ChevronRight, KeyRound, Lock, RefreshCw, Search, ShieldAlert, ShieldCheck, Users } from "lucide-react";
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
  DialogHeader,
  DialogTitle,
  Input,
  formatDate,
} from "@lowkey/ui";
import type { AuditLog } from "@lowkey/types";
import { CodeBlock } from "@/components/code-block";
import { EmptyState, ErrorState, PageHeader, StatCard, StatusBadge, TableSkeleton } from "@/components/shared";
import { apiGet, qs } from "@/lib/api";
import { actionTone, humanAction } from "@/lib/format";

interface SecurityResponse {
  items: AuditLog[];
  total: number;
  limit: number;
  offset: number;
  summary: {
    failed_logins_24h: number;
    active_sessions: number;
    admins_with_2fa: number;
    revoked_node_credentials: number;
    active_node_credentials: number;
    secure_transport: boolean;
  };
}

const PAGE_SIZE = 50;

export default function SecurityPage() {
  const [search, setSearch] = React.useState("");
  const [debounced, setDebounced] = React.useState("");
  const [offset, setOffset] = React.useState(0);
  const [selected, setSelected] = React.useState<AuditLog | null>(null);

  React.useEffect(() => {
    const t = setTimeout(() => {
      setDebounced(search.trim());
      setOffset(0);
    }, 250);
    return () => clearTimeout(t);
  }, [search]);

  const { data, isLoading, error, refetch, isFetching } = useQuery({
    queryKey: ["security", "events", { debounced, offset }],
    queryFn: () => apiGet<SecurityResponse>(`/security/events${qs({ limit: PAGE_SIZE, offset, q: debounced })}`),
    refetchInterval: 30_000,
  });

  const items = data?.items ?? [];
  const total = data?.total ?? 0;
  const s = data?.summary;

  return (
    <div className="lk-enter">
      <PageHeader
        title="Security Events"
        description="Authentication attempts, credential lifecycle events, firewall/SSH key changes and integration security activity — sourced from the immutable audit log."
        actions={
          <Button variant="outline" size="sm" onClick={() => void refetch()} loading={isFetching}>
            <RefreshCw /> Refresh
          </Button>
        }
      />

      {s && !s.secure_transport ? (
        <Alert variant="warning" className="mb-5">
          <div>
            <AlertTitle>Dashboard is served over HTTP</AlertTitle>
            <AlertDescription>Administrator credentials and session cookies are not protected in transit. Use a domain with HTTPS (Caddy issues certificates automatically) before exposing this panel.</AlertDescription>
          </div>
        </Alert>
      ) : null}

      <div className="mb-5 grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
        <StatCard label="Failed logins (24h)" value={s?.failed_logins_24h ?? "—"} hint={s && s.failed_logins_24h > 10 ? "Unusual amount — review the events below" : "Brute-force protection is active"} icon={ShieldAlert} tone={s && s.failed_logins_24h > 10 ? "destructive" : s && s.failed_logins_24h > 0 ? "warning" : "success"} />
        <StatCard label="Active sessions" value={s?.active_sessions ?? "—"} hint="Revoke sessions in System Settings" icon={Users} tone="info" />
        <StatCard label="Administrators with 2FA" value={s?.admins_with_2fa ?? "—"} hint="Enable TOTP in your profile settings" icon={Lock} tone={s && s.admins_with_2fa > 0 ? "success" : "warning"} />
        <StatCard label="Active node certificates" value={s?.active_node_credentials ?? "—"} hint={`${s?.revoked_node_credentials ?? 0} revoked`} icon={KeyRound} tone="default" />
      </div>

      <Card>
        <div className="flex flex-col gap-3 border-b border-border/70 p-4 sm:flex-row sm:items-center">
          <div className="relative max-w-sm flex-1">
            <Search className="pointer-events-none absolute left-2.5 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" />
            <Input value={search} onChange={(e) => setSearch(e.target.value)} placeholder="Search action, actor or IP…" className="pl-8" />
          </div>
          <span className="text-[12px] text-muted-foreground sm:ml-auto">{total} security event{total === 1 ? "" : "s"}</span>
        </div>

        {error ? (
          <div className="p-4">
            <ErrorState error={error} onRetry={() => void refetch()} />
          </div>
        ) : isLoading ? (
          <div className="p-4">
            <TableSkeleton rows={8} cols={4} />
          </div>
        ) : items.length === 0 ? (
          <EmptyState icon={ShieldCheck} title="No security events found" description={debounced ? "No events match your search." : "Failed logins, role changes, certificate revocations and similar events will appear here."} className="m-4 border-0" />
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full text-left text-[13px]">
              <thead>
                <tr className="border-b border-border/70 text-[11px] uppercase tracking-wider text-muted-foreground">
                  <th className="px-4 py-2.5 font-medium">Time</th>
                  <th className="px-3 py-2.5 font-medium">Event</th>
                  <th className="px-3 py-2.5 font-medium">Actor</th>
                  <th className="hidden px-3 py-2.5 font-medium md:table-cell">IP address</th>
                  <th className="px-4 py-2.5 text-right font-medium">Details</th>
                </tr>
              </thead>
              <tbody>
                {items.map((e) => (
                  <tr key={e.id} className="border-b border-border/50 last:border-0 hover:bg-muted/30">
                    <td className="whitespace-nowrap px-4 py-2.5 text-[12.5px] text-muted-foreground">{formatDate(e.ts)}</td>
                    <td className="px-3 py-2.5">
                      <div className="flex flex-wrap items-center gap-2">
                        <StatusBadge status={actionTone(e.action)} label={humanAction(e.action)} />
                        {e.action === "auth.login_failed" ? <Badge variant="destructive">failed login</Badge> : null}
                      </div>
                      <div className="mt-1 font-mono text-[11px] text-muted-foreground">{e.action}</div>
                    </td>
                    <td className="px-3 py-2.5">
                      <div className="max-w-[190px] truncate">{e.actor_label}</div>
                      <div className="mt-0.5 text-[11px] capitalize text-muted-foreground">{e.actor_type.replace("_", " ")}</div>
                    </td>
                    <td className="hidden px-3 py-2.5 font-mono text-[11.5px] text-muted-foreground md:table-cell">{e.ip || "—"}</td>
                    <td className="px-4 py-2.5 text-right">
                      <Button variant="ghost" size="icon-sm" onClick={() => setSelected(e)} aria-label="Event details">
                        <Braces />
                      </Button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}

        {total > PAGE_SIZE ? (
          <div className="flex items-center justify-between border-t border-border/70 px-4 py-3 text-[12.5px] text-muted-foreground">
            <span>
              Showing {offset + 1}–{Math.min(offset + PAGE_SIZE, total)} of {total}
            </span>
            <div className="flex gap-2">
              <Button variant="outline" size="sm" disabled={offset === 0} onClick={() => setOffset(Math.max(0, offset - PAGE_SIZE))}>
                <ChevronLeft /> Previous
              </Button>
              <Button variant="outline" size="sm" disabled={offset + PAGE_SIZE >= total} onClick={() => setOffset(offset + PAGE_SIZE)}>
                Next <ChevronRight />
              </Button>
            </div>
          </div>
        ) : null}
      </Card>

      <Dialog open={!!selected} onOpenChange={(o) => !o && setSelected(null)}>
        <DialogContent size="lg">
          {selected ? (
            <>
              <DialogHeader>
                <DialogTitle>{humanAction(selected.action)}</DialogTitle>
                <DialogDescription>
                  {formatDate(selected.ts)} · {selected.actor_label} ({selected.actor_type}){selected.ip ? ` · ${selected.ip}` : ""}
                </DialogDescription>
              </DialogHeader>
              <div className="grid grid-cols-2 gap-3 text-[13px]">
                <div className="rounded-lg border border-border p-3">
                  <div className="text-[11px] uppercase tracking-wider text-muted-foreground">Resource</div>
                  <div className="mt-1 truncate font-mono text-[12px]">
                    {selected.resource_type || "—"} {selected.resource_id ? `· ${selected.resource_id}` : ""}
                  </div>
                </div>
                <div className="rounded-lg border border-border p-3">
                  <div className="text-[11px] uppercase tracking-wider text-muted-foreground">User agent</div>
                  <div className="mt-1 truncate text-[12px] text-muted-foreground">{selected.user_agent || "—"}</div>
                </div>
              </div>
              <CodeBlock code={JSON.stringify(selected.metadata ?? {}, null, 2)} maxHeight={220} />
            </>
          ) : null}
        </DialogContent>
      </Dialog>
    </div>
  );
}

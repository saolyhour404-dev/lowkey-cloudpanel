"use client";

import * as React from "react";
import { useQuery } from "@tanstack/react-query";
import { Braces, ChevronLeft, ChevronRight, RefreshCw, ScrollText, Search } from "lucide-react";
import {
  Badge,
  Button,
  Card,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
  Input,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  formatDate,
} from "@lowkey/ui";
import type { AuditLog } from "@lowkey/types";
import { CodeBlock } from "@/components/code-block";
import { EmptyState, ErrorState, PageHeader, RelativeTime, StatusBadge, TableSkeleton, statusTone } from "@/components/shared";
import { apiGet, qs } from "@/lib/api";
import { actionTone, humanAction } from "@/lib/format";

const PREFIXES = [
  { value: "all", label: "All actions" },
  { value: "auth.", label: "Authentication" },
  { value: "application.", label: "Applications" },
  { value: "deployment.", label: "Deployments" },
  { value: "node.", label: "Nodes" },
  { value: "agent.", label: "Agents" },
  { value: "database.", label: "Databases" },
  { value: "backup", label: "Backups" },
  { value: "domain.", label: "Domains" },
  { value: "ssl.", label: "SSL" },
  { value: "settings.", label: "Settings" },
  { value: "admin.", label: "Administrators" },
];

const PAGE_SIZE = 50;

export default function ActivityPage() {
  const [search, setSearch] = React.useState("");
  const [debounced, setDebounced] = React.useState("");
  const [prefix, setPrefix] = React.useState("all");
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
    queryKey: ["activity", { offset, debounced, prefix }],
    queryFn: () => apiGet<{ items: AuditLog[]; total: number; limit: number; offset: number }>(`/activity${qs({ limit: PAGE_SIZE, offset, search: debounced, action_prefix: prefix === "all" ? "" : prefix })}`),
  });

  const items = data?.items ?? [];
  const total = data?.total ?? 0;

  return (
    <div className="lk-enter">
      <PageHeader
        title="Activity"
        description="Every administrator, API token and system action is recorded in this immutable audit trail."
        actions={
          <Button variant="outline" size="sm" onClick={() => void refetch()} loading={isFetching}>
            <RefreshCw /> Refresh
          </Button>
        }
      />

      <Card>
        <div className="flex flex-col gap-3 border-b border-border/70 p-4 sm:flex-row sm:items-center">
          <div className="relative max-w-sm flex-1">
            <Search className="pointer-events-none absolute left-2.5 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" />
            <Input value={search} onChange={(e) => setSearch(e.target.value)} placeholder="Search action, actor or resource…" className="pl-8" />
          </div>
          <Select value={prefix} onValueChange={(v) => { setPrefix(v); setOffset(0); }}>
            <SelectTrigger className="w-full sm:w-48">
              <SelectValue placeholder="Category" />
            </SelectTrigger>
            <SelectContent>
              {PREFIXES.map((p) => (
                <SelectItem key={p.value} value={p.value}>
                  {p.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          <span className="text-[12px] text-muted-foreground sm:ml-auto">{total} event{total === 1 ? "" : "s"}</span>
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
          <EmptyState icon={ScrollText} title="No activity found" description="Try changing your filters or clearing the search." className="m-4 border-0" />
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full text-left text-[13px]">
              <thead>
                <tr className="border-b border-border/70 text-[11px] uppercase tracking-wider text-muted-foreground">
                  <th className="px-4 py-2.5 font-medium">Time</th>
                  <th className="px-3 py-2.5 font-medium">Action</th>
                  <th className="px-3 py-2.5 font-medium">Actor</th>
                  <th className="hidden px-3 py-2.5 font-medium lg:table-cell">Resource</th>
                  <th className="hidden px-3 py-2.5 font-medium xl:table-cell">IP</th>
                  <th className="px-4 py-2.5 text-right font-medium">Details</th>
                </tr>
              </thead>
              <tbody>
                {items.map((a) => (
                  <tr key={a.id} className="border-b border-border/50 transition-colors last:border-0 hover:bg-muted/30">
                    <td className="whitespace-nowrap px-4 py-2.5">
                      <RelativeTime value={a.ts} />
                    </td>
                    <td className="px-3 py-2.5">
                      <div className="flex items-center gap-2">
                        <span className={`inline-block size-1.5 rounded-full ${statusTone(actionTone(a.action)) === "destructive" ? "bg-destructive" : statusTone(actionTone(a.action)) === "success" ? "bg-success" : statusTone(actionTone(a.action)) === "info" ? "bg-info" : "bg-primary"}`} />
                        <span className="font-medium">{humanAction(a.action)}</span>
                      </div>
                      <div className="mt-0.5 pl-3.5 font-mono text-[11px] text-muted-foreground">{a.action}</div>
                    </td>
                    <td className="px-3 py-2.5">
                      <div className="max-w-[200px] truncate">{a.actor_label}</div>
                      <div className="mt-0.5 text-[11px] text-muted-foreground capitalize">{a.actor_type.replace("_", " ")}</div>
                    </td>
                    <td className="hidden px-3 py-2.5 lg:table-cell">
                      {a.resource_type ? (
                        <span className="inline-flex items-center gap-1.5">
                          <Badge variant="outline">{a.resource_type}</Badge>
                          <span className="max-w-[120px] truncate font-mono text-[11px] text-muted-foreground">{a.resource_id}</span>
                        </span>
                      ) : (
                        <span className="text-muted-foreground">—</span>
                      )}
                    </td>
                    <td className="hidden px-3 py-2.5 font-mono text-[11.5px] text-muted-foreground xl:table-cell">{a.ip || "—"}</td>
                    <td className="px-4 py-2.5 text-right">
                      <Button variant="ghost" size="icon-sm" onClick={() => setSelected(a)} aria-label="View event details">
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
                <DialogTitle className="flex items-center gap-2">
                  {humanAction(selected.action)} <StatusBadge status={actionTone(selected.action)} label={selected.resource_type || "event"} />
                </DialogTitle>
                <DialogDescription>
                  {formatDate(selected.ts)} · by {selected.actor_label} ({selected.actor_type}){selected.ip ? ` from ${selected.ip}` : ""}
                </DialogDescription>
              </DialogHeader>
              <div className="space-y-3">
                <div className="grid grid-cols-2 gap-3 text-[13px]">
                  <div className="rounded-lg border border-border bg-background/40 p-3">
                    <div className="text-[11px] uppercase tracking-wider text-muted-foreground">Action</div>
                    <div className="mt-1 font-mono text-[12px]">{selected.action}</div>
                  </div>
                  <div className="rounded-lg border border-border bg-background/40 p-3">
                    <div className="text-[11px] uppercase tracking-wider text-muted-foreground">Resource</div>
                    <div className="mt-1 truncate font-mono text-[12px]">
                      {selected.resource_type || "—"} {selected.resource_id ? `· ${selected.resource_id}` : ""}
                    </div>
                  </div>
                </div>
                <div>
                  <div className="mb-1.5 text-[11px] uppercase tracking-wider text-muted-foreground">Metadata</div>
                  <CodeBlock code={JSON.stringify(selected.metadata ?? {}, null, 2)} maxHeight={240} />
                </div>
                {selected.user_agent ? (
                  <div className="text-[12px] text-muted-foreground">
                    <span className="font-medium text-foreground">User agent:</span> {selected.user_agent}
                  </div>
                ) : null}
              </div>
            </>
          ) : null}
        </DialogContent>
      </Dialog>
    </div>
  );
}

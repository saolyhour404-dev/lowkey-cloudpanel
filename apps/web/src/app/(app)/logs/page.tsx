"use client";

import * as React from "react";
import Link from "next/link";
import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { ArrowDownToLine, ChevronLeft, ChevronRight, Pause, Play, RefreshCw, ScrollText, Search, X } from "lucide-react";
import { Badge, Button, Card, Input, Select, SelectContent, SelectItem, SelectTrigger, SelectValue, cn, formatDate } from "@lowkey/ui";
import type { ApplicationListItem, LogEntry, NodeListItem } from "@lowkey/types";
import { EmptyState, ErrorState, PageHeader, TableSkeleton } from "@/components/shared";
import { apiDownloadUrl, apiGet, qs } from "@/lib/api";

const PAGE_SIZE = 100;

const LEVELS = ["debug", "info", "warn", "error"];

function levelClass(level: string): string {
  switch (level) {
    case "error":
      return "text-destructive";
    case "warn":
    case "warning":
      return "text-warning";
    case "info":
      return "text-info";
    case "debug":
      return "text-muted-foreground";
    default:
      return "";
  }
}

function sourceBadge(source: string): "info" | "warning" | "destructive" | "secondary" | "outline" {
  switch (source) {
    case "agent":
      return "info";
    case "security":
      return "warning";
    case "system":
      return "secondary";
    case "deploy":
      return "info";
    default:
      return "outline";
  }
}

export default function LogsPage() {
  const [search, setSearch] = React.useState("");
  const [debounced, setDebounced] = React.useState("");
  const [source, setSource] = React.useState("all");
  const [level, setLevel] = React.useState("all");
  const [nodeId, setNodeId] = React.useState("all");
  const [appId, setAppId] = React.useState("all");
  const [from, setFrom] = React.useState("");
  const [to, setTo] = React.useState("");
  const [offset, setOffset] = React.useState(0);
  const [live, setLive] = React.useState(true);

  React.useEffect(() => {
    const t = setTimeout(() => {
      setDebounced(search.trim());
      setOffset(0);
    }, 300);
    return () => clearTimeout(t);
  }, [search]);

  React.useEffect(() => {
    setOffset(0);
  }, [source, level, nodeId, appId, from, to]);

  const { data: nodesData } = useQuery({ queryKey: ["nodes"], queryFn: () => apiGet<{ nodes: NodeListItem[] }>("/nodes"), staleTime: 60_000 });
  const { data: appsData } = useQuery({ queryKey: ["applications"], queryFn: () => apiGet<{ applications: ApplicationListItem[] }>("/applications"), staleTime: 60_000 });
  const nodes = nodesData?.nodes ?? [];
  const apps = appsData?.applications ?? [];

  const filterParams = {
    source: source === "all" ? undefined : source,
    level: level === "all" ? undefined : level,
    node_id: nodeId === "all" ? undefined : nodeId,
    application_id: appId === "all" ? undefined : appId,
    q: debounced || undefined,
    from: from ? new Date(from).toISOString() : undefined,
    to: to ? new Date(to).toISOString() : undefined,
  };

  const { data, isLoading, error, refetch, isFetching, dataUpdatedAt } = useQuery({
    queryKey: ["logs", { ...filterParams, offset }],
    queryFn: () => apiGet<{ items: LogEntry[]; total: number; limit: number; offset: number }>(`/logs${qs({ ...filterParams, limit: PAGE_SIZE, offset })}`),
    placeholderData: keepPreviousData,
    refetchInterval: live ? 10_000 : false,
  });

  const items = data?.items ?? [];
  const total = data?.total ?? 0;
  const exportQs = qs(filterParams);
  const hasFilters = source !== "all" || level !== "all" || nodeId !== "all" || appId !== "all" || !!debounced || !!from || !!to;

  const clearFilters = () => {
    setSearch("");
    setDebounced("");
    setSource("all");
    setLevel("all");
    setNodeId("all");
    setAppId("all");
    setFrom("");
    setTo("");
  };

  return (
    <div className="lk-enter">
      <PageHeader
        title="System Logs"
        description="Platform-level events from agents, deployments, backups, alerts, security and the scheduler. Application container stdout/stderr is streamed live from each application's Logs tab."
        actions={
          <>
            <Button variant="outline" size="sm" onClick={() => setLive((v) => !v)}>
              {live ? <Pause /> : <Play />} {live ? "Pause auto-refresh" : "Resume auto-refresh"}
            </Button>
            <Button variant="outline" size="sm" onClick={() => void refetch()} loading={isFetching}>
              <RefreshCw /> Refresh
            </Button>
            <Button variant="outline" size="sm" asChild>
              <a href={apiDownloadUrl(`/logs/export${exportQs}`)} download>
                <ArrowDownToLine /> Export
              </a>
            </Button>
          </>
        }
      />

      <Card className="mb-4 p-4">
        <div className="grid gap-3 md:grid-cols-2 xl:grid-cols-6">
          <div className="relative xl:col-span-2">
            <Search className="pointer-events-none absolute left-2.5 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" />
            <Input
              value={search}
              onChange={(e) => setSearch(e.target.value)}
              placeholder="Search messages…"
              className="pl-8"
              aria-label="Search log messages"
            />
          </div>
          <Select value={source} onValueChange={setSource}>
            <SelectTrigger aria-label="Source">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="all">All sources</SelectItem>
              <SelectItem value="agent">agent</SelectItem>
              <SelectItem value="system">system</SelectItem>
              <SelectItem value="security">security</SelectItem>
            </SelectContent>
          </Select>
          <Select value={level} onValueChange={setLevel}>
            <SelectTrigger aria-label="Level">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="all">All levels</SelectItem>
              {LEVELS.map((l) => (
                <SelectItem key={l} value={l}>
                  {l}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          <Select value={nodeId} onValueChange={setNodeId}>
            <SelectTrigger aria-label="Node">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="all">All nodes</SelectItem>
              {nodes.map((n) => (
                <SelectItem key={n.id} value={n.id}>
                  {n.name}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          <Select value={appId} onValueChange={setAppId}>
            <SelectTrigger aria-label="Application">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="all">All applications</SelectItem>
              {apps.map((a) => (
                <SelectItem key={a.id} value={a.id}>
                  {a.name}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          <div className="flex items-center gap-2 md:col-span-2 xl:col-span-3">
            <label className="flex items-center gap-1.5 text-[12px] text-muted-foreground">
              From
              <Input type="datetime-local" value={from} onChange={(e) => setFrom(e.target.value)} className="h-8 w-[190px] text-[12px]" />
            </label>
            <label className="flex items-center gap-1.5 text-[12px] text-muted-foreground">
              To
              <Input type="datetime-local" value={to} onChange={(e) => setTo(e.target.value)} className="h-8 w-[190px] text-[12px]" />
            </label>
            {hasFilters ? (
              <Button variant="ghost" size="sm" onClick={clearFilters}>
                <X /> Clear filters
              </Button>
            ) : null}
          </div>
          <div className="flex items-center justify-end gap-2 text-[12px] text-muted-foreground xl:col-span-3">
            <span className="inline-flex items-center gap-1.5">
              <span className={cn("size-1.5 rounded-full", live ? "bg-success lk-dot-pulse" : "bg-muted-foreground/40")} />
              {live ? "Refreshing every 10 seconds" : "Auto-refresh paused"}
            </span>
            {dataUpdatedAt ? <span>· updated {new Date(dataUpdatedAt).toLocaleTimeString()}</span> : null}
          </div>
        </div>
      </Card>

      <Card>
        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border/70 px-4 py-3">
          <div className="text-[13px] text-muted-foreground">
            {total > 0 ? (
              <>
                Showing <span className="font-medium text-foreground">{offset + 1}–{Math.min(offset + PAGE_SIZE, total)}</span> of <span className="font-medium text-foreground">{total}</span> log{total === 1 ? "" : "s"}
              </>
            ) : (
              "No log entries"
            )}
          </div>
          <div className="flex items-center gap-2 text-[12px] text-muted-foreground">
            <ScrollText className="size-3.5" /> Export includes up to 5,000 matching entries as plain text
          </div>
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
          <EmptyState
            icon={ScrollText}
            title={hasFilters ? "No logs match these filters" : "No system logs yet"}
            description={hasFilters ? "Try widening the time range or clearing filters." : "Agent connections, node lifecycle events, certificate rotations and security events will be recorded here."}
            action={hasFilters ? <Button variant="outline" onClick={clearFilters}>Clear filters</Button> : undefined}
            className="m-4 border-0"
          />
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full text-left text-[12.5px]">
              <thead>
                <tr className="border-b border-border/70 text-[11px] uppercase tracking-wider text-muted-foreground">
                  <th className="whitespace-nowrap px-4 py-2.5 font-medium">Time</th>
                  <th className="px-3 py-2.5 font-medium">Level</th>
                  <th className="px-3 py-2.5 font-medium">Source</th>
                  <th className="hidden px-3 py-2.5 font-medium lg:table-cell">Node</th>
                  <th className="hidden px-3 py-2.5 font-medium lg:table-cell">Application</th>
                  <th className="px-4 py-2.5 font-medium">Message</th>
                </tr>
              </thead>
              <tbody>
                {items.map((l) => (
                  <tr key={l.id} className="border-b border-border/50 align-top last:border-0 hover:bg-muted/30">
                    <td className="whitespace-nowrap px-4 py-2.5 font-mono text-[11.5px] text-muted-foreground">{formatDate(l.ts)}</td>
                    <td className="px-3 py-2.5">
                      <span className={cn("font-mono text-[11.5px] font-semibold uppercase", levelClass(l.level))}>{l.level}</span>
                    </td>
                    <td className="px-3 py-2.5">
                      <Badge variant={sourceBadge(l.source)} className="font-mono text-[10.5px]">
                        {l.source}
                      </Badge>
                    </td>
                    <td className="hidden px-3 py-2.5 lg:table-cell">
                      {l.node_id && l.node_name ? (
                        <Link href={`/nodes/${l.node_id}`} className="text-[12px] hover:text-primary hover:underline">
                          {l.node_name}
                        </Link>
                      ) : (
                        <span className="text-muted-foreground">—</span>
                      )}
                    </td>
                    <td className="hidden px-3 py-2.5 lg:table-cell">
                      {l.application_id && l.app_name ? (
                        <Link href={`/applications/${l.application_id}`} className="text-[12px] hover:text-primary hover:underline">
                          {l.app_name}
                        </Link>
                      ) : (
                        <span className="text-muted-foreground">—</span>
                      )}
                    </td>
                    <td className="max-w-0 px-4 py-2.5">
                      <span className="block break-words font-mono text-[12px] leading-relaxed">{l.message}</span>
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
              Page {Math.floor(offset / PAGE_SIZE) + 1} of {Math.ceil(total / PAGE_SIZE)}
            </span>
            <div className="flex gap-2">
              <Button variant="outline" size="sm" disabled={offset === 0} onClick={() => setOffset(Math.max(0, offset - PAGE_SIZE))}>
                <ChevronLeft /> Newer
              </Button>
              <Button variant="outline" size="sm" disabled={offset + PAGE_SIZE >= total} onClick={() => setOffset(offset + PAGE_SIZE)}>
                Older <ChevronRight />
              </Button>
            </div>
          </div>
        ) : null}
      </Card>
    </div>
  );
}

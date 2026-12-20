"use client";

import * as React from "react";
import { Area, AreaChart, CartesianGrid, Line, LineChart, ResponsiveContainer, Tooltip, XAxis, YAxis } from "recharts";
import { cn, formatMB, pct } from "@lowkey/ui";
import type { ClusterMetricPoint, NodeMetric } from "@lowkey/types";

function fmtTime(ts: string, range?: string) {
  const d = new Date(ts);
  if (Number.isNaN(d.getTime())) return ts;
  if (range === "7d") return d.toLocaleDateString(undefined, { month: "short", day: "numeric" });
  return d.toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit" });
}

interface TooltipEntry {
  name?: string;
  value?: number | string;
  color?: string;
  dataKey?: string | number;
  payload?: Record<string, number | string>;
}

function ChartTooltip({
  active,
  payload,
  label,
  unit = "%",
  extra,
}: {
  active?: boolean;
  payload?: readonly TooltipEntry[];
  label?: string | number;
  unit?: string;
  extra?: (row: Record<string, number | string>) => React.ReactNode;
}) {
  if (!active || !payload || payload.length === 0) return null;
  const row = payload[0]?.payload ?? {};
  return (
    <div className="min-w-[150px] rounded-lg border border-border bg-popover px-3 py-2 text-xs shadow-xl">
      <div className="mb-1.5 font-medium text-foreground">{typeof label === "string" || typeof label === "number" ? fmtTime(String(label)) : ""}</div>
      {payload.map((entry, idx) => (
        <div key={idx} className="flex items-center justify-between gap-4 py-0.5">
          <span className="flex items-center gap-1.5 text-muted-foreground">
            <span className="size-2 rounded-full" style={{ background: entry.color }} />
            {entry.name}
          </span>
          <span className="font-mono font-medium tabular-nums text-foreground">
            {typeof entry.value === "number" ? entry.value.toFixed(1) : entry.value}
            {unit}
          </span>
        </div>
      ))}
      {extra ? <div className="mt-1.5 border-t border-border pt-1.5 text-muted-foreground">{extra(row)}</div> : null}
    </div>
  );
}

/** Cluster-wide CPU and memory utilization over time (both as % of total). */
export function ClusterResourceChart({ series, range, height = 260 }: { series: ClusterMetricPoint[]; range?: string; height?: number }) {
  const data = React.useMemo(
    () =>
      series.map((p) => ({
        ts: p.ts,
        cpu: Number(p.cpu_percent ?? 0),
        memory: pct(p.mem_used_mb, p.mem_total_mb),
        memUsed: p.mem_used_mb,
        memTotal: p.mem_total_mb,
        disk: pct(p.disk_used_mb, p.disk_total_mb),
      })),
    [series],
  );
  if (data.length === 0) {
    return (
      <div className="flex h-[220px] items-center justify-center rounded-lg border border-dashed border-border text-[13px] text-muted-foreground">
        No resource samples yet. Metrics appear after a node reports in.
      </div>
    );
  }
  return (
    <div style={{ height }} className="w-full">
      <ResponsiveContainer width="100%" height="100%">
        <AreaChart data={data} margin={{ top: 8, right: 8, left: -18, bottom: 0 }}>
          <defs>
            <linearGradient id="lk-cpu" x1="0" y1="0" x2="0" y2="1">
              <stop offset="0%" stopColor="var(--chart-1)" stopOpacity={0.32} />
              <stop offset="100%" stopColor="var(--chart-1)" stopOpacity={0.02} />
            </linearGradient>
            <linearGradient id="lk-mem" x1="0" y1="0" x2="0" y2="1">
              <stop offset="0%" stopColor="var(--chart-2)" stopOpacity={0.28} />
              <stop offset="100%" stopColor="var(--chart-2)" stopOpacity={0.02} />
            </linearGradient>
          </defs>
          <CartesianGrid strokeDasharray="3 3" stroke="var(--border)" vertical={false} />
          <XAxis dataKey="ts" tickFormatter={(v: string) => fmtTime(v, range)} tickLine={false} axisLine={false} tick={{ fontSize: 11, fill: "var(--muted-foreground)" }} minTickGap={36} />
          <YAxis domain={[0, 100]} tickLine={false} axisLine={false} tick={{ fontSize: 11, fill: "var(--muted-foreground)" }} tickFormatter={(v: number) => `${v}%`} width={52} />
          <Tooltip
            cursor={{ stroke: "var(--border)", strokeWidth: 1 }}
            content={({ active, payload, label }) => (
              <ChartTooltip
                active={active}
                payload={payload as readonly TooltipEntry[] | undefined}
                label={label as string}
                extra={(row) => (
                  <span>
                    RAM {formatMB(Number(row.memUsed ?? 0))} / {formatMB(Number(row.memTotal ?? 0))} · Disk {Number(row.disk ?? 0).toFixed(0)}%
                  </span>
                )}
              />
            )}
          />
          <Area type="monotone" dataKey="memory" name="Memory" stroke="var(--chart-2)" strokeWidth={2} fill="url(#lk-mem)" isAnimationActive={false} />
          <Area type="monotone" dataKey="cpu" name="CPU" stroke="var(--chart-1)" strokeWidth={2} fill="url(#lk-cpu)" isAnimationActive={false} />
        </AreaChart>
      </ResponsiveContainer>
    </div>
  );
}

/** Single-node CPU / memory / disk chart from node_metrics. */
export function NodeMetricChart({ metrics, height = 240 }: { metrics: NodeMetric[]; height?: number }) {
  const data = React.useMemo(
    () =>
      metrics.map((m) => ({
        ts: m.ts,
        cpu: Number(m.cpu_percent ?? 0),
        memory: pct(m.mem_used_mb, m.mem_total_mb),
        disk: pct(m.disk_used_mb, m.disk_total_mb),
        memUsed: m.mem_used_mb,
        memTotal: m.mem_total_mb,
        load1: m.load1,
      })),
    [metrics],
  );
  if (data.length === 0) {
    return <div className="flex h-[200px] items-center justify-center rounded-lg border border-dashed border-border text-[13px] text-muted-foreground">No metrics samples in this range yet.</div>;
  }
  return (
    <div style={{ height }} className="w-full">
      <ResponsiveContainer width="100%" height="100%">
        <LineChart data={data} margin={{ top: 8, right: 8, left: -18, bottom: 0 }}>
          <CartesianGrid strokeDasharray="3 3" stroke="var(--border)" vertical={false} />
          <XAxis dataKey="ts" tickFormatter={(v: string) => fmtTime(v)} tickLine={false} axisLine={false} tick={{ fontSize: 11, fill: "var(--muted-foreground)" }} minTickGap={36} />
          <YAxis domain={[0, 100]} tickLine={false} axisLine={false} tick={{ fontSize: 11, fill: "var(--muted-foreground)" }} tickFormatter={(v: number) => `${v}%`} width={52} />
          <Tooltip
            cursor={{ stroke: "var(--border)", strokeWidth: 1 }}
            content={({ active, payload, label }) => (
              <ChartTooltip
                active={active}
                payload={payload as readonly TooltipEntry[] | undefined}
                label={label as string}
                extra={(row) => (
                  <span>
                    RAM {formatMB(Number(row.memUsed ?? 0))} / {formatMB(Number(row.memTotal ?? 0))} · Load {Number(row.load1 ?? 0).toFixed(2)}
                  </span>
                )}
              />
            )}
          />
          <Line type="monotone" dataKey="cpu" name="CPU" stroke="var(--chart-1)" strokeWidth={2} dot={false} isAnimationActive={false} />
          <Line type="monotone" dataKey="memory" name="Memory" stroke="var(--chart-2)" strokeWidth={2} dot={false} isAnimationActive={false} />
          <Line type="monotone" dataKey="disk" name="Disk" stroke="var(--chart-3)" strokeWidth={1.75} strokeDasharray="4 3" dot={false} isAnimationActive={false} />
        </LineChart>
      </ResponsiveContainer>
    </div>
  );
}

export function ChartLegend({ items }: { items: { label: string; color: string; dashed?: boolean }[] }) {
  return (
    <div className="flex flex-wrap items-center gap-4 text-[11.5px] text-muted-foreground">
      {items.map((i) => (
        <span key={i.label} className="inline-flex items-center gap-1.5">
          <span className={cn("h-0.5 w-4 rounded-full", i.dashed && "opacity-70")} style={{ background: i.color }} />
          {i.label}
        </span>
      ))}
    </div>
  );
}

/** Compact usage bar with automatic color thresholds. */
export function UsageBar({
  used,
  total,
  label,
  format = "percent",
  className,
  showValues = true,
}: {
  used: number | null | undefined;
  total: number | null | undefined;
  label?: string;
  format?: "percent" | "mb";
  className?: string;
  showValues?: boolean;
}) {
  const percent = pct(used, total);
  const barColor = percent >= 90 ? "bg-destructive" : percent >= 75 ? "bg-warning" : "bg-primary";
  return (
    <div className={cn("min-w-0", className)}>
      {label || showValues ? (
        <div className="mb-1.5 flex items-baseline justify-between gap-2 text-[12px]">
          {label ? <span className="text-muted-foreground">{label}</span> : <span />}
          {showValues ? (
            <span className="font-mono text-[11.5px] tabular-nums text-foreground/90">
              {format === "mb" ? `${formatMB(used ?? 0)} / ${formatMB(total ?? 0)}` : `${percent.toFixed(0)}%`}
            </span>
          ) : null}
        </div>
      ) : null}
      <div className="h-1.5 w-full overflow-hidden rounded-full bg-muted">
        <div className={cn("h-full rounded-full transition-[width] duration-700", barColor)} style={{ width: `${Math.max(percent, used && used > 0 ? 2 : 0)}%` }} />
      </div>
    </div>
  );
}

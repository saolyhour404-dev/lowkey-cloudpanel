"use client";

import * as React from "react";
import { AlertCircle, Check, Copy, Inbox, Loader2, RefreshCw, type LucideIcon } from "lucide-react";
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
  SimpleTooltip,
  Skeleton,
  cn,
  formatDate,
  timeAgo,
  type BadgeProps,
} from "@lowkey/ui";
import { errorMessage } from "@/lib/api";
import { copyText } from "@/lib/clipboard";

// ------------------------------------------------------------------ Page header
export function PageHeader({
  title,
  description,
  actions,
  className,
}: {
  title: React.ReactNode;
  description?: React.ReactNode;
  actions?: React.ReactNode;
  className?: string;
}) {
  return (
    <div className={cn("mb-6 flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between", className)}>
      <div className="min-w-0">
        <h1 className="text-[22px] font-semibold leading-tight tracking-[-0.02em]">{title}</h1>
        {description ? <p className="mt-1.5 max-w-2xl text-[13.5px] leading-relaxed text-muted-foreground">{description}</p> : null}
      </div>
      {actions ? <div className="flex shrink-0 flex-wrap items-center gap-2">{actions}</div> : null}
    </div>
  );
}

// ------------------------------------------------------------------ Empty / error / loading states
export function EmptyState({
  icon: Icon = Inbox,
  title,
  description,
  action,
  className,
}: {
  icon?: LucideIcon;
  title: string;
  description?: React.ReactNode;
  action?: React.ReactNode;
  className?: string;
}) {
  return (
    <div className={cn("flex flex-col items-center justify-center rounded-xl border border-dashed border-border bg-card/40 px-6 py-14 text-center", className)}>
      <div className="mb-4 flex size-11 items-center justify-center rounded-xl border border-border bg-card text-muted-foreground shadow-xs">
        <Icon className="size-5" />
      </div>
      <h3 className="text-[15px] font-semibold">{title}</h3>
      {description ? <p className="mt-1.5 max-w-md text-[13px] leading-relaxed text-muted-foreground">{description}</p> : null}
      {action ? <div className="mt-5 flex flex-wrap items-center justify-center gap-2">{action}</div> : null}
    </div>
  );
}

export function ErrorState({ error, onRetry, title = "Something went wrong" }: { error: unknown; onRetry?: () => void; title?: string }) {
  return (
    <Alert variant="destructive">
      <div className="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
        <div>
          <AlertTitle>{title}</AlertTitle>
          <AlertDescription>{errorMessage(error)}</AlertDescription>
        </div>
        {onRetry ? (
          <Button variant="outline" size="sm" onClick={onRetry}>
            <RefreshCw className="size-3.5" /> Retry
          </Button>
        ) : null}
      </div>
    </Alert>
  );
}

export function LoadingState({ label = "Loading…" }: { label?: string }) {
  return (
    <div className="flex items-center justify-center gap-2.5 py-16 text-[13px] text-muted-foreground">
      <Loader2 className="size-4 animate-spin" /> {label}
    </div>
  );
}

export function TableSkeleton({ rows = 5, cols = 4 }: { rows?: number; cols?: number }) {
  return (
    <div className="space-y-2.5 rounded-xl border border-border bg-card p-4">
      {Array.from({ length: rows }).map((_, r) => (
        <div key={r} className="grid gap-3" style={{ gridTemplateColumns: `repeat(${cols}, minmax(0, 1fr))` }}>
          {Array.from({ length: cols }).map((__, c) => (
            <Skeleton key={c} className={cn("h-6", c === 0 ? "w-3/4" : "w-1/2")} />
          ))}
        </div>
      ))}
    </div>
  );
}

export function CardsSkeleton({ count = 4 }: { count?: number }) {
  return (
    <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
      {Array.from({ length: count }).map((_, i) => (
        <Skeleton key={i} className="h-[104px] rounded-xl" />
      ))}
    </div>
  );
}

// ------------------------------------------------------------------ Status helpers
export type StatusTone = "success" | "warning" | "destructive" | "info" | "muted" | "default";

export function statusTone(status: string | null | undefined): StatusTone {
  const s = (status ?? "").toLowerCase();
  if (["online", "running", "active", "verified", "completed", "success", "issued", "installed", "connected", "ok", "enabled", "healthy", "deployed", "resolved"].includes(s)) return "success";
  if (["queued", "building", "deploying", "creating", "starting", "restarting", "provisioning", "in_progress"].includes(s)) return "info";
  if (["pending", "expiring", "warning", "acknowledged", "maintenance", "degraded", "mismatch", "unverified"].includes(s)) return "warning";
  if (["offline", "failed", "error", "expired", "revoked", "disabled", "cancelled", "down", "unhealthy"].includes(s)) return "destructive";
  if (["stopped", "created", "paused", "exited", "none"].includes(s)) return "muted";
  return "default";
}

const toneVariant: Record<StatusTone, BadgeProps["variant"]> = {
  success: "success",
  warning: "warning",
  destructive: "destructive",
  info: "info",
  muted: "muted",
  default: "default",
};

const toneDot: Record<StatusTone, string> = {
  success: "bg-success",
  warning: "bg-warning",
  destructive: "bg-destructive",
  info: "bg-info",
  muted: "bg-muted-foreground/60",
  default: "bg-primary",
};

export function StatusBadge({ status, label, pulse, className }: { status: string | null | undefined; label?: string; pulse?: boolean; className?: string }) {
  const tone = statusTone(status);
  const text = label ?? (status ? status.replace(/_/g, " ") : "unknown");
  return (
    <Badge variant={toneVariant[tone]} className={cn("capitalize", className)}>
      <span className={cn("size-1.5 rounded-full", toneDot[tone], pulse && "lk-dot-pulse")} />
      {text}
    </Badge>
  );
}

export function RelativeTime({ value, className }: { value: string | null | undefined; className?: string }) {
  if (!value) return <span className={cn("text-muted-foreground", className)}>—</span>;
  return (
    <SimpleTooltip label={formatDate(value)}>
      <span className={cn("cursor-default whitespace-nowrap", className)}>{timeAgo(value)}</span>
    </SimpleTooltip>
  );
}

// ------------------------------------------------------------------ Copy button
export function CopyButton({ value, label = "Copy", className, variant = "ghost", size = "icon-sm" }: { value: string; label?: string; className?: string; variant?: "ghost" | "outline" | "secondary"; size?: "icon-sm" | "sm" | "default" }) {
  const [copied, setCopied] = React.useState(false);
  const copy = async () => {
    const ok = await copyText(value);
    if (ok) {
      setCopied(true);
      toast.success("Copied to clipboard");
      setTimeout(() => setCopied(false), 1600);
    } else {
      toast.error("Could not access the clipboard");
    }
  };
  return (
    <Button type="button" variant={variant} size={size} onClick={() => void copy()} className={className} aria-label={label}>
      {copied ? <Check className="text-success" /> : <Copy />}
      {size !== "icon-sm" ? <span>{copied ? "Copied" : label}</span> : null}
    </Button>
  );
}

// ------------------------------------------------------------------ Code block
export function CodeBlock({ code, className, maxHeight = 420, wrap = false }: { code: string; className?: string; maxHeight?: number; wrap?: boolean }) {
  return (
    <div className={cn("group relative overflow-hidden rounded-lg border border-border bg-[#0b0c10] text-[12.5px] text-zinc-200 dark:bg-[#0a0b0e]", className)}>
      <div className="absolute right-2 top-2 z-10 opacity-70 transition-opacity group-hover:opacity-100">
        <CopyButton value={code} className="text-zinc-300 hover:bg-white/10 hover:text-white" />
      </div>
      <pre className={cn("overflow-auto p-4 pr-12 font-mono leading-relaxed", wrap ? "whitespace-pre-wrap break-all" : "whitespace-pre")} style={{ maxHeight }}>
        <code>{code}</code>
      </pre>
    </div>
  );
}

// ------------------------------------------------------------------ Info rows
export function InfoRow({ label, children, className }: { label: React.ReactNode; children: React.ReactNode; className?: string }) {
  return (
    <div className={cn("flex items-start justify-between gap-4 py-2 text-[13px]", className)}>
      <span className="shrink-0 text-muted-foreground">{label}</span>
      <span className="min-w-0 text-right font-medium">{children}</span>
    </div>
  );
}

// ------------------------------------------------------------------ Stat card
export function StatCard({
  label,
  value,
  hint,
  icon: Icon,
  tone = "default",
  loading,
}: {
  label: string;
  value: React.ReactNode;
  hint?: React.ReactNode;
  icon?: LucideIcon;
  tone?: "default" | "success" | "warning" | "destructive" | "info";
  loading?: boolean;
}) {
  const toneClass = {
    default: "bg-primary/12 text-primary",
    success: "bg-success/12 text-success",
    warning: "bg-warning/12 text-warning",
    destructive: "bg-destructive/12 text-destructive",
    info: "bg-info/12 text-info",
  }[tone];
  return (
    <Card className="p-5">
      <div className="flex items-start justify-between gap-3">
        <div className="min-w-0">
          <div className="text-[12.5px] font-medium text-muted-foreground">{label}</div>
          {loading ? (
            <Skeleton className="mt-2 h-8 w-20" />
          ) : (
            <div className="mt-1.5 text-[26px] font-semibold leading-none tracking-[-0.02em] tabular-nums">{value}</div>
          )}
          {hint ? <div className="mt-2 text-[12px] text-muted-foreground">{hint}</div> : null}
        </div>
        {Icon ? (
          <span className={cn("flex size-9 shrink-0 items-center justify-center rounded-lg", toneClass)}>
            <Icon className="size-[18px]" />
          </span>
        ) : null}
      </div>
    </Card>
  );
}

// ------------------------------------------------------------------ Confirm dialog
export function ConfirmDialog({
  open,
  onOpenChange,
  title,
  description,
  confirmLabel = "Confirm",
  cancelLabel = "Cancel",
  onConfirm,
  loading,
  destructive,
  confirmDisabled,
  children,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title: string;
  description?: React.ReactNode;
  confirmLabel?: string;
  cancelLabel?: string;
  onConfirm: () => void;
  loading?: boolean;
  destructive?: boolean;
  confirmDisabled?: boolean;
  children?: React.ReactNode;
}) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent size="sm">
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
          {description ? <DialogDescription>{description}</DialogDescription> : null}
        </DialogHeader>
        {children}
        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)} disabled={loading}>
            {cancelLabel}
          </Button>
          <Button variant={destructive ? "destructive" : "default"} onClick={onConfirm} loading={loading} disabled={confirmDisabled}>
            {confirmLabel}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

// ------------------------------------------------------------------ form error alert
export function FormError({ error }: { error: unknown }) {
  if (!error) return null;
  return (
    <Alert variant="destructive">
      <AlertTitle>Request failed</AlertTitle>
      <AlertDescription>{errorMessage(error)}</AlertDescription>
    </Alert>
  );
}

export { AlertCircle };

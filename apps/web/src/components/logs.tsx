"use client";

import * as React from "react";
import { ArrowDownToLine, Eraser, Pause, Play, PlugZap, Search, TerminalSquare } from "lucide-react";
import { base64ToText } from "@lowkey/ui";
import { Button, Input, cn } from "@lowkey/ui";
import { wsUrl } from "@/lib/api";

export interface SnapshotLog {
  container: string;
  lines: string;
}

interface LiveLogOptions {
  wsPath: string | null;
  enabled?: boolean;
}

/** Connects to a /ws/logs stream and accumulates decoded text. */
export function useLiveLogs({ wsPath, enabled = true }: LiveLogOptions) {
  const [status, setStatus] = React.useState<"idle" | "connecting" | "live" | "ended" | "error">("idle");
  const [text, setText] = React.useState("");
  const [error, setError] = React.useState<string | null>(null);
  const [generation, setGeneration] = React.useState(0);
  const wsRef = React.useRef<WebSocket | null>(null);

  React.useEffect(() => {
    if (!wsPath || !enabled) {
      setStatus("idle");
      return;
    }
    let closed = false;
    setStatus("connecting");
    setError(null);
    const ws = new WebSocket(wsUrl(wsPath));
    wsRef.current = ws;
    ws.onopen = () => {
      if (!closed) setStatus("live");
    };
    ws.onmessage = (msg) => {
      try {
        const frame = JSON.parse(msg.data as string) as { type?: string; data?: string; text?: boolean; error?: string; started?: boolean };
        if (frame.type === "data" && frame.data) {
          const chunk = frame.text ? frame.data : base64ToText(frame.data);
          setText((prev) => {
            const next = prev + chunk;
            return next.length > 600_000 ? next.slice(next.length - 600_000) : next;
          });
        } else if (frame.type === "started") {
          setStatus("live");
        } else if (frame.type === "error") {
          setError(frame.error ?? "Log stream error");
          setStatus("error");
        } else if (frame.type === "end") {
          setStatus("ended");
          if (frame.error) setError(frame.error);
        }
      } catch {
        // ignore malformed frames
      }
    };
    ws.onerror = () => {
      if (!closed) {
        setStatus("error");
        setError("Log stream connection failed");
      }
    };
    ws.onclose = () => {
      if (!closed) setStatus((s) => (s === "ended" || s === "error" ? s : "ended"));
    };
    return () => {
      closed = true;
      ws.close();
      wsRef.current = null;
    };
  }, [wsPath, enabled, generation]);

  const reconnect = React.useCallback(() => {
    setText("");
    setGeneration((g) => g + 1);
  }, []);

  const clear = React.useCallback(() => setText(""), []);

  return { status, text, error, reconnect, clear };
}

/** Format plain snapshot lines (docker logs use \r\n and repeated newlines). */
export function normalizeLogText(snapshots: SnapshotLog[]): string {
  return snapshots
    .map((s) => s.lines.trim())
    .filter(Boolean)
    .join("\n");
}

/** Terminal-style log viewer with snapshot + live stream, search and download. */
export function LogViewer({
  wsPath,
  snapshots = [],
  live = true,
  className,
  bodyClassName,
  emptyText = "No logs yet. Output will stream here as it is produced.",
  height = "h-[420px]",
  toolbarExtra,
}: {
  wsPath: string | null;
  snapshots?: SnapshotLog[];
  live?: boolean;
  className?: string;
  bodyClassName?: string;
  emptyText?: string;
  height?: string;
  toolbarExtra?: React.ReactNode;
}) {
  const [liveEnabled, setLiveEnabled] = React.useState(true);
  const { status, text, error, reconnect, clear } = useLiveLogs({ wsPath, enabled: live && liveEnabled });
  const [filter, setFilter] = React.useState("");
  const [wrap, setWrap] = React.useState(false);
  const [paused, setPaused] = React.useState(false);
  const [frozen, setFrozen] = React.useState("");
  const scrollRef = React.useRef<HTMLDivElement>(null);
  const [autoScroll, setAutoScroll] = React.useState(true);
  const [clearedAt, setClearedAt] = React.useState(0);

  // Pausing freezes the visible text while the stream keeps buffering in the background.
  React.useEffect(() => {
    if (!paused) setFrozen("");
  }, [paused]);

  const snapshotText = React.useMemo(() => normalizeLogText(snapshots), [snapshots]);
  const fullText = React.useMemo(() => {
    const liveText = clearedAt > 0 ? text.slice(clearedAt) : text;
    if (snapshotText && liveText) return `${snapshotText}\n${liveText}`;
    return snapshotText || liveText || "";
  }, [snapshotText, text, clearedAt]);

  const shownText = paused && frozen ? frozen : fullText;

  const lines = React.useMemo(() => {
    const all = shownText.split(/\r?\n/);
    if (!filter.trim()) return all.slice(-4000);
    const needle = filter.trim().toLowerCase();
    return all.filter((l) => l.toLowerCase().includes(needle)).slice(-4000);
  }, [shownText, filter]);

  React.useEffect(() => {
    if (autoScroll && !paused && scrollRef.current) {
      scrollRef.current.scrollTop = scrollRef.current.scrollHeight;
    }
  }, [lines, autoScroll, paused]);

  const togglePause = () => {
    if (!paused) setFrozen(fullText);
    setPaused((p) => !p);
  };

  const download = () => {
    const blob = new Blob([fullText], { type: "text/plain;charset=utf-8" });
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = `lowkey-logs-${new Date().toISOString().replace(/[:.]/g, "-")}.log`;
    a.click();
    URL.revokeObjectURL(url);
  };

  const statusMeta = {
    idle: { label: live ? "Snapshot" : "Static", dot: "bg-muted-foreground" },
    connecting: { label: "Connecting…", dot: "bg-warning animate-pulse" },
    live: { label: "Live", dot: "bg-success lk-dot-pulse text-success" },
    ended: { label: "Stream ended", dot: "bg-muted-foreground" },
    error: { label: "Disconnected", dot: "bg-destructive" },
  }[status];

  return (
    <div className={cn("overflow-hidden rounded-xl border border-border bg-[#0a0b0e] text-zinc-200", className)}>
      <div className="flex flex-wrap items-center gap-2 border-b border-white/8 bg-white/[0.03] px-3 py-2">
        <span className="inline-flex items-center gap-1.5 rounded-md bg-white/[0.05] px-2 py-1 text-[11px] font-medium text-zinc-300">
          <span className={cn("size-1.5 rounded-full", statusMeta.dot)} />
          {statusMeta.label}
        </span>
        <div className="relative">
          <Search className="pointer-events-none absolute left-2 top-1/2 size-3.5 -translate-y-1/2 text-zinc-500" />
          <Input
            value={filter}
            onChange={(e) => setFilter(e.target.value)}
            placeholder="Filter lines…"
            className="h-7 w-44 border-white/10 bg-white/[0.04] pl-7 text-[12px] text-zinc-200 placeholder:text-zinc-500 focus-visible:border-primary/50 focus-visible:ring-0 sm:w-56"
          />
        </div>
        <div className="ml-auto flex items-center gap-1">
          {toolbarExtra}
          {live ? (
            <>
              <Button variant="ghost" size="icon-sm" className="text-zinc-400 hover:bg-white/10 hover:text-zinc-100" onClick={togglePause} aria-label={paused ? "Resume scrolling" : "Pause output"}>
                {paused ? <Play /> : <Pause />}
              </Button>
              <Button
                variant="ghost"
                size="icon-sm"
                className={cn("text-zinc-400 hover:bg-white/10 hover:text-zinc-100", liveEnabled && "text-success")}
                onClick={() => setLiveEnabled((v) => !v)}
                aria-label={liveEnabled ? "Disconnect live stream" : "Connect live stream"}
                title={liveEnabled ? "Live streaming on" : "Live streaming off"}
              >
                <PlugZap />
              </Button>
              <Button variant="ghost" size="icon-sm" className="text-zinc-400 hover:bg-white/10 hover:text-zinc-100" onClick={reconnect} aria-label="Reconnect stream">
                <TerminalSquare />
              </Button>
            </>
          ) : null}
          <Button variant="ghost" size="icon-sm" className="text-zinc-400 hover:bg-white/10 hover:text-zinc-100" onClick={() => { clear(); setClearedAt(text.length); }} aria-label="Clear view">
            <Eraser />
          </Button>
          <Button variant="ghost" size="icon-sm" className="text-zinc-400 hover:bg-white/10 hover:text-zinc-100" onClick={download} aria-label="Download logs">
            <ArrowDownToLine />
          </Button>
        </div>
      </div>
      <div
        ref={scrollRef}
        onScroll={(e) => {
          const el = e.currentTarget;
          setAutoScroll(el.scrollHeight - el.scrollTop - el.clientHeight < 40);
        }}
        className={cn("overflow-auto px-4 py-3 font-mono text-[12px] leading-[1.65]", height, bodyClassName)}
      >
        {error ? <div className="mb-2 rounded-md border border-destructive/30 bg-destructive/10 px-2.5 py-1.5 text-[12px] text-red-300">{error}</div> : null}
        {lines.length === 0 || (lines.length === 1 && lines[0] === "") ? (
          <div className="flex h-full min-h-[120px] items-center justify-center text-center text-[12.5px] text-zinc-500">{emptyText}</div>
        ) : (
          lines.map((line, i) => (
            <div key={i} className={cn("text-zinc-300", wrap ? "whitespace-pre-wrap break-all" : "whitespace-pre", logLineClass(line))}>
              {line || "\u00A0"}
            </div>
          ))
        )}
      </div>
      <div className="flex items-center justify-between border-t border-white/8 bg-white/[0.02] px-3 py-1.5 text-[10.5px] text-zinc-500">
        <span>{shownText ? `${shownText.split(/\r?\n/).length} lines` : "0 lines"}</span>
        <button type="button" className="hover:text-zinc-300" onClick={() => setWrap((w) => !w)}>
          {wrap ? "Disable line wrap" : "Wrap long lines"}
        </button>
      </div>
    </div>
  );
}

function logLineClass(line: string): string {
  const l = line.toLowerCase();
  if (/\b(error|fatal|panic|exception|failed|failure|err!)\b/.test(l)) return "text-red-300";
  if (/\b(warn|warning)\b/.test(l)) return "text-amber-300";
  if (/^\[(build|deploy|health|source|detect|prepare|cleanup)\]/.test(line) || line.startsWith("==>")) return "text-violet-300";
  return "";
}

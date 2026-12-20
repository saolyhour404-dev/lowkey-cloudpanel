"use client";

import * as React from "react";
import { Terminal } from "@xterm/xterm";
import { FitAddon } from "@xterm/addon-fit";
import "@xterm/xterm/css/xterm.css";
import { RefreshCw, TerminalSquare } from "lucide-react";
import { Button, cn, textToBase64, base64ToBytes } from "@lowkey/ui";
import { wsUrl } from "@/lib/api";

type TermStatus = "idle" | "connecting" | "connected" | "ended" | "error";

/** Interactive container terminal over the control-plane WebSocket bridge. */
export function TerminalSession({ nodeId, container, className, height = 440 }: { nodeId: string; container: string; className?: string; height?: number }) {
  const hostRef = React.useRef<HTMLDivElement>(null);
  const [status, setStatus] = React.useState<TermStatus>("idle");
  const [message, setMessage] = React.useState<string>("");
  const [generation, setGeneration] = React.useState(0);

  React.useEffect(() => {
    if (!nodeId || !container || !hostRef.current) return;
    let disposed = false;
    const term = new Terminal({
      cursorBlink: true,
      fontSize: 13,
      fontFamily: "var(--font-jetbrains-mono), ui-monospace, monospace",
      lineHeight: 1.25,
      scrollback: 5000,
      convertEol: true,
      theme: {
        background: "#0a0b0e",
        foreground: "#d4d4d8",
        cursor: "#a78bfa",
        cursorAccent: "#0a0b0e",
        selectionBackground: "rgba(124, 108, 246, 0.35)",
        black: "#18181b",
        red: "#f87171",
        green: "#4ade80",
        yellow: "#fbbf24",
        blue: "#60a5fa",
        magenta: "#c084fc",
        cyan: "#22d3ee",
        white: "#e4e4e7",
        brightBlack: "#71717a",
      },
    });
    const fit = new FitAddon();
    term.loadAddon(fit);
    term.open(hostRef.current);
    try {
      fit.fit();
    } catch {
      // layout not ready
    }

    setStatus("connecting");
    setMessage("");
    term.writeln("\x1b[38;5;141m● L0wkey Cloudpanel terminal\x1b[0m — connecting to container…");

    const ws = new WebSocket(wsUrl(`/ws/terminal?node_id=${encodeURIComponent(nodeId)}&container=${encodeURIComponent(container)}`));
    ws.onopen = () => {
      if (!disposed) setStatus("connected");
    };
    ws.onmessage = (msg) => {
      try {
        const frame = JSON.parse(msg.data as string) as { type?: string; data?: string; error?: string };
        if (frame.type === "started") {
          setStatus("connected");
          try {
            fit.fit();
            ws.send(JSON.stringify({ type: "resize", cols: term.cols, rows: term.rows }));
          } catch {
            // ignore
          }
          term.focus();
        } else if (frame.type === "data" && frame.data) {
          term.write(base64ToBytes(frame.data));
        } else if (frame.type === "end") {
          setStatus("ended");
          setMessage(frame.error ?? "");
          term.writeln(`\r\n\x1b[38;5;244m[session ended${frame.error ? `: ${frame.error}` : ""}]\x1b[0m`);
        } else if (frame.type === "error") {
          setStatus("error");
          setMessage(frame.error ?? "Terminal error");
          term.writeln(`\r\n\x1b[31m[error] ${frame.error ?? "terminal error"}\x1b[0m`);
        }
      } catch {
        // ignore malformed frames
      }
    };
    ws.onerror = () => {
      if (!disposed) {
        setStatus("error");
        setMessage("Connection failed");
      }
    };
    ws.onclose = () => {
      if (!disposed) setStatus((s) => (s === "error" ? s : "ended"));
    };

    const dataSub = term.onData((data) => {
      if (ws.readyState === WebSocket.OPEN) ws.send(JSON.stringify({ type: "input", data: textToBase64(data) }));
    });
    const resizeSub = term.onResize(({ cols, rows }) => {
      if (ws.readyState === WebSocket.OPEN) ws.send(JSON.stringify({ type: "resize", cols, rows }));
    });

    const observer = new ResizeObserver(() => {
      try {
        fit.fit();
      } catch {
        // ignore
      }
    });
    observer.observe(hostRef.current);

    return () => {
      disposed = true;
      observer.disconnect();
      dataSub.dispose();
      resizeSub.dispose();
      ws.close();
      term.dispose();
    };
  }, [nodeId, container, generation]);

  return (
    <div className={cn("overflow-hidden rounded-xl border border-border bg-[#0a0b0e]", className)}>
      <div className="flex items-center gap-2 border-b border-white/8 bg-white/[0.03] px-3 py-2 text-zinc-300">
        <TerminalSquare className="size-4 text-primary" />
        <span className="font-mono text-[12px]">{container}</span>
        <span className="ml-auto inline-flex items-center gap-1.5 rounded-md bg-white/[0.05] px-2 py-0.5 text-[11px]">
          <span
            className={cn(
              "size-1.5 rounded-full",
              status === "connected" ? "bg-success lk-dot-pulse" : status === "connecting" ? "bg-warning animate-pulse" : status === "error" ? "bg-destructive" : "bg-zinc-500",
            )}
          />
          {status === "connected" ? "Connected" : status === "connecting" ? "Connecting…" : status === "error" ? "Error" : status === "ended" ? "Session ended" : "Idle"}
        </span>
        <Button variant="ghost" size="icon-sm" className="text-zinc-400 hover:bg-white/10 hover:text-zinc-100" onClick={() => setGeneration((g) => g + 1)} aria-label="Reconnect terminal">
          <RefreshCw />
        </Button>
      </div>
      <div className="relative lk-terminal bg-[#0a0b0e]" style={{ height }}>
        <div ref={hostRef} className="absolute inset-0" />
        {status === "error" && message ? (
          <div className="pointer-events-none absolute inset-x-0 bottom-3 flex justify-center">
            <span className="rounded-md border border-destructive/30 bg-destructive/15 px-3 py-1.5 text-[12px] text-red-300">{message}</span>
          </div>
        ) : null}
      </div>
      <div className="border-t border-white/8 bg-white/[0.02] px-3 py-1.5 text-[10.5px] text-zinc-500">Interactive sessions run inside the container and are recorded in the audit log.</div>
    </div>
  );
}

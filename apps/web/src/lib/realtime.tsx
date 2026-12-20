"use client";

import * as React from "react";
import { wsUrl } from "./api";

type Handler = (event: string, data: unknown) => void;

interface RealtimeContextValue {
  status: "connecting" | "connected" | "disconnected";
  subscribe: (topic: string, handler: Handler) => () => void;
}

const RealtimeContext = React.createContext<RealtimeContextValue>({
  status: "disconnected",
  subscribe: () => () => {},
});

export function RealtimeProvider({ children }: { children: React.ReactNode }) {
  const [status, setStatus] = React.useState<"connecting" | "connected" | "disconnected">("connecting");
  const wsRef = React.useRef<WebSocket | null>(null);
  const handlersRef = React.useRef<Map<string, Set<Handler>>>(new Map());

  const sendSubscribe = React.useCallback((ws: WebSocket, action: "subscribe" | "unsubscribe", topic: string) => {
    if (ws.readyState === WebSocket.OPEN) ws.send(JSON.stringify({ action, topics: [topic] }));
  }, []);

  React.useEffect(() => {
    let disposed = false;
    let retry = 1000;
    let pingTimer: ReturnType<typeof setInterval> | undefined;
    let reconnectTimer: ReturnType<typeof setTimeout> | undefined;

    const connect = () => {
      if (disposed) return;
      const ws = new WebSocket(wsUrl("/ws/events"));
      wsRef.current = ws;
      setStatus("connecting");
      ws.onopen = () => {
        if (disposed) return;
        retry = 1000;
        setStatus("connected");
        for (const topic of handlersRef.current.keys()) sendSubscribe(ws, "subscribe", topic);
        pingTimer = setInterval(() => {
          if (ws.readyState === WebSocket.OPEN) ws.send(JSON.stringify({ action: "ping" }));
        }, 25000);
      };
      ws.onmessage = (msg) => {
        try {
          const frame = JSON.parse(msg.data as string) as { topic?: string; event?: string; data?: unknown };
          if (!frame.topic || !frame.event) return;
          const handlers = handlersRef.current.get(frame.topic);
          if (handlers) for (const h of handlers) h(frame.event, frame.data);
        } catch {
          // ignore malformed frames
        }
      };
      ws.onclose = () => {
        if (pingTimer) clearInterval(pingTimer);
        if (disposed) return;
        setStatus("disconnected");
        reconnectTimer = setTimeout(connect, retry);
        retry = Math.min(retry * 2, 20000);
      };
      ws.onerror = () => ws.close();
    };

    connect();
    return () => {
      disposed = true;
      if (pingTimer) clearInterval(pingTimer);
      if (reconnectTimer) clearTimeout(reconnectTimer);
      wsRef.current?.close();
    };
  }, [sendSubscribe]);

  const subscribe = React.useCallback(
    (topic: string, handler: Handler) => {
      let set = handlersRef.current.get(topic);
      const isNewTopic = !set;
      if (!set) {
        set = new Set();
        handlersRef.current.set(topic, set);
      }
      set.add(handler);
      if (isNewTopic && wsRef.current) sendSubscribe(wsRef.current, "subscribe", topic);
      return () => {
        const cur = handlersRef.current.get(topic);
        if (!cur) return;
        cur.delete(handler);
        if (cur.size === 0) {
          handlersRef.current.delete(topic);
          if (wsRef.current) sendSubscribe(wsRef.current, "unsubscribe", topic);
        }
      };
    },
    [sendSubscribe],
  );

  const value = React.useMemo(() => ({ status, subscribe }), [status, subscribe]);
  return <RealtimeContext.Provider value={value}>{children}</RealtimeContext.Provider>;
}

export function useRealtime() {
  return React.useContext(RealtimeContext);
}

/** Subscribe to a realtime topic for the lifetime of the component (or until topic changes). */
export function useTopic(topic: string | null | undefined, handler: Handler) {
  const { subscribe } = useRealtime();
  const handlerRef = React.useRef(handler);
  React.useEffect(() => {
    handlerRef.current = handler;
  }, [handler]);
  React.useEffect(() => {
    if (!topic) return;
    return subscribe(topic, (event, data) => handlerRef.current(event, data));
  }, [topic, subscribe]);
}

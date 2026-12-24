"use client";

import * as React from "react";
import { useQuery, useQueryClient, type QueryKey } from "@tanstack/react-query";
import { toast } from "sonner";
import type {
  Administrator,
  ApiToken,
  Application,
  DashboardSummary,
  MeResponse,
  Notification,
  PlatformSettings,
  ProjectWithStats,
  SessionInfo,
  SystemInfo,
} from "@lowkey/types";
import { apiGet } from "./api";
import { useTopic } from "./realtime";

export const useMe = () =>
  useQuery({
    queryKey: ["me"],
    queryFn: () => apiGet<MeResponse>("/auth/me"),
    retry: false,
    staleTime: 30_000,
  });

export const useProjects = () => useQuery({ queryKey: ["projects"], queryFn: () => apiGet<{ projects: ProjectWithStats[] }>("/projects") });

export const useSystemInfo = () => useQuery({ queryKey: ["system", "info"], queryFn: () => apiGet<SystemInfo>("/system/info"), refetchInterval: 60_000 });

export const useSettings = () => useQuery({ queryKey: ["settings"], queryFn: () => apiGet<{ settings: PlatformSettings }>("/settings") });

export const useDashboard = () =>
  useQuery({ queryKey: ["dashboard"], queryFn: () => apiGet<DashboardSummary>("/dashboard/summary"), refetchInterval: 60_000 });

export const useNotifications = (limit = 15) =>
  useQuery({
    queryKey: ["notifications", limit],
    queryFn: () => apiGet<{ items: Notification[]; total: number; unread_count: number }>(`/notifications?limit=${limit}`),
    refetchInterval: 60_000,
  });

export const useHealth = () =>
  useQuery({
    queryKey: ["healthz"],
    queryFn: async () => {
      try {
        return await apiGet<{ status: string; version: string; checks: Record<string, string> }>("/healthz");
      } catch {
        return { status: "down", version: "", checks: {} };
      }
    },
    refetchInterval: 30_000,
    retry: false,
  });

export const useAdministrators = () => useQuery({ queryKey: ["administrators"], queryFn: () => apiGet<{ administrators: Administrator[] }>("/administrators") });
export const useSessions = () => useQuery({ queryKey: ["auth", "sessions"], queryFn: () => apiGet<{ sessions: SessionInfo[]; current_session_id: string }>("/auth/sessions") });
export const useApiTokens = () => useQuery({ queryKey: ["auth", "api-tokens"], queryFn: () => apiGet<{ api_tokens: ApiToken[] }>("/auth/api-tokens") });

/** Invalidate a list of query key prefixes. */
export function useInvalidate() {
  const qc = useQueryClient();
  return React.useCallback((...keys: QueryKey[]) => keys.forEach((k) => void qc.invalidateQueries({ queryKey: k })), [qc]);
}

/** Subscribes to realtime topics and keeps the TanStack Query cache fresh. Mount once in the app shell. */
export function RealtimeBridge() {
  const qc = useQueryClient();
  // Batch invalidations coming from bursts of realtime events (for example
  // node metrics from several nodes at once) into one refetch per query prefix.
  const pending = React.useRef<Map<string, QueryKey>>(new Map());
  const timer = React.useRef<ReturnType<typeof setTimeout> | null>(null);
  const invalidate = React.useCallback(
    (...keys: QueryKey[]) => {
      for (const k of keys) pending.current.set(JSON.stringify(k), k);
      if (timer.current) return;
      timer.current = setTimeout(() => {
        timer.current = null;
        const batch = Array.from(pending.current.values());
        pending.current.clear();
        for (const k of batch) void qc.invalidateQueries({ queryKey: k });
      }, 150);
    },
    [qc],
  );
  React.useEffect(
    () => () => {
      if (timer.current) clearTimeout(timer.current);
    },
    [],
  );

  useTopic("deployments", (_event, data) => {
    const d = data as { application_id?: string; deployment_id?: string } | undefined;
    invalidate(["deployments"], ["applications"], ["dashboard"], ["activity"]);
    if (d?.deployment_id) invalidate(["deployments", d.deployment_id]);
    if (d?.application_id) invalidate(["applications", d.application_id]);
  });
  useTopic("applications", (_event, data) => {
    const d = data as { application_id?: string } | undefined;
    invalidate(["applications"], ["dashboard"]);
    if (d?.application_id) invalidate(["applications", d.application_id]);
  });
  useTopic("nodes", (_event, data) => {
    const d = data as { node_id?: string } | undefined;
    // Node metrics arrive every few seconds, so dashboards, node lists and
    // monitoring charts stay live without polling.
    invalidate(["nodes"], ["dashboard"], ["monitoring"], ["containers"], ["docker"], ["networking"], ["storage"], ["activity"], ["applications"], ["databases"], ["workers"]);
    if (d?.node_id) {
      invalidate(["nodes", d.node_id]);
      invalidate(["nodes", d.node_id, "metrics"], ["containers", d.node_id], ["containers", d.node_id, "stats"]);
    }
  });
  useTopic("containers", (_event, data) => {
    const d = data as { node_id?: string } | undefined;
    invalidate(["containers"], ["docker"], ["nodes"], ["dashboard"]);
    if (d?.node_id) invalidate(["containers", d.node_id], ["nodes", d.node_id]);
  });
  useTopic("notifications", (event, data) => {
    invalidate(["notifications"], ["dashboard"]);
    if (event === "notification.new" && data) {
      const n = data as Notification;
      if (n.type === "success") toast.success(n.title, { description: n.message });
      else if (n.type === "error") toast.error(n.title, { description: n.message });
      else if (n.type === "warning") toast.warning(n.title, { description: n.message });
      else toast(n.title, { description: n.message });
    }
  });
  useTopic("alerts", () => invalidate(["alerts"], ["monitoring"], ["dashboard"]));
  useTopic("databases", () => invalidate(["databases"], ["dashboard"], ["monitoring"]));
  useTopic("workers", () => invalidate(["workers"], ["dashboard"], ["applications"]));
  useTopic("backups", () => invalidate(["backups"], ["notifications"], ["storage"], ["databases"]));
  useTopic("cron", (_event, data) => {
    invalidate(["cron-runs"], ["cron-jobs"], ["dashboard"]);
    const d = data as { cron_job_id?: string } | undefined;
    if (d?.cron_job_id) invalidate(["cron-jobs", d.cron_job_id]);
  });
  useTopic("activity", () => invalidate(["activity"], ["dashboard"]));
  useTopic("logs:system", () => invalidate(["logs"], ["activity"]));
  useTopic("proxy", () => invalidate(["domains"], ["proxy"], ["networking"], ["virtual-hosts"], ["ssl"]));
  useTopic("domains", (_event, data) => {
    const d = data as { application_id?: string } | undefined;
    invalidate(["domains"], ["ssl"], ["proxy"], ["networking"], ["virtual-hosts"], ["dashboard"], ["applications"]);
    if (d?.application_id) invalidate(["applications", d.application_id]);
  });
  useTopic("ssl", () => invalidate(["ssl"], ["domains"], ["dashboard"], ["virtual-hosts"]));
  useTopic("firewall", () => invalidate(["firewall"], ["nodes"]));
  useTopic("extensions", () => invalidate(["extensions"], ["nodes"]));
  useTopic("registries", () => invalidate(["registries"]));
  useTopic("projects", () => invalidate(["projects"], ["dashboard"]));
  useTopic("settings", () => invalidate(["settings"], ["system"], ["dashboard"], ["monitoring"]));
  useTopic("security", () => invalidate(["security"], ["ssh-keys"]));
  return null;
}

export type ApplicationRef = Pick<Application, "id" | "name" | "status">;

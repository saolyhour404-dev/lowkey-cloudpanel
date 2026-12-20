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
  const invalidate = React.useCallback(
    (...keys: QueryKey[]) => {
      for (const k of keys) void qc.invalidateQueries({ queryKey: k });
    },
    [qc],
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
    invalidate(["nodes"], ["dashboard"], ["monitoring", "overview"], ["activity"]);
    if (d?.node_id) {
      invalidate(["nodes", d.node_id]);
      invalidate(["nodes", d.node_id, "metrics"]);
    }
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
  useTopic("alerts", () => invalidate(["alerts"], ["monitoring", "overview"], ["dashboard"]));
  useTopic("databases", () => invalidate(["databases"], ["dashboard"]));
  useTopic("workers", () => invalidate(["workers"]));
  useTopic("backups", () => invalidate(["backups"], ["notifications"]));
  useTopic("cron", (_event, data) => {
    invalidate(["cron-runs"], ["cron-jobs"]);
    const d = data as { cron_job_id?: string } | undefined;
    if (d?.cron_job_id) invalidate(["cron-jobs", d.cron_job_id]);
  });
  useTopic("activity", () => invalidate(["activity"], ["dashboard"]));
  useTopic("proxy", () => invalidate(["domains"], ["proxy"], ["networking"]));
  return null;
}

export type ApplicationRef = Pick<Application, "id" | "name" | "status">;

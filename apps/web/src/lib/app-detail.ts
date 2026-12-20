"use client";

import { useQuery } from "@tanstack/react-query";
import type { Application, CronJob, Deployment, DomainWithMeta, Environment, Node, Project, Replica, StorageVolume, Worker } from "@lowkey/types";
import { apiGet } from "@/lib/api";

export interface AppDetail {
  application: Application;
  project?: Project;
  environment?: Environment;
  node?: Node;
  replicas: Replica[];
  domains: DomainWithMeta[];
  current_deployment?: Deployment;
  env_count: number;
  volumes: StorageVolume[];
  workers: Worker[];
  cron_jobs: CronJob[];
}

export function useAppDetail(id: string | undefined) {
  return useQuery({
    queryKey: ["applications", id],
    queryFn: () => apiGet<AppDetail>(`/applications/${id}`),
    enabled: !!id,
    refetchInterval: (query) => {
      const d = query.state.data as AppDetail | undefined;
      return d && ["deploying", "building"].includes(d.application.status) ? 2500 : false;
    },
  });
}

export interface TabProps {
  detail: AppDetail;
  can: (perm: "read" | "deploy" | "operate" | "manage" | "admin") => boolean;
  onEditConfig: () => void;
  refresh: () => void;
}

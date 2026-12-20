"use client";

import * as React from "react";
import { useSearchParams } from "next/navigation";
import { useQuery } from "@tanstack/react-query";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@lowkey/ui";
import type { ProjectWithStats } from "@lowkey/types";
import { DeploymentsTable } from "@/components/deployments-table";
import { PageHeader } from "@/components/shared";
import { apiGet } from "@/lib/api";
import { useUIStore } from "@/stores/ui-store";

function DeploymentsContent() {
  const params = useSearchParams();
  const openId = params.get("open");
  const { activeProjectId, setActiveProject } = useUIStore();
  const { data: projectsData } = useQuery({ queryKey: ["projects"], queryFn: () => apiGet<{ projects: ProjectWithStats[] }>("/projects") });

  return (
    <div className="lk-enter">
      <PageHeader
        title="Deployments"
        description="Build and rollout history across all applications. Open a deployment to follow its build output live and roll back when needed."
        actions={
          <Select value={activeProjectId ?? "__all__"} onValueChange={(v) => setActiveProject(v === "__all__" ? null : v)}>
            <SelectTrigger className="w-48">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="__all__">All projects</SelectItem>
              {(projectsData?.projects ?? []).map((p) => (
                <SelectItem key={p.id} value={p.id}>
                  {p.name}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        }
      />
      <DeploymentsTable projectId={activeProjectId ?? undefined} initialOpenId={openId} limit={20} />
    </div>
  );
}

export default function DeploymentsPage() {
  return (
    <React.Suspense fallback={null}>
      <DeploymentsContent />
    </React.Suspense>
  );
}

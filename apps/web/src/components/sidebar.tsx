"use client";

import * as React from "react";
import Link from "next/link";
import { usePathname, useRouter } from "next/navigation";
import { useQueryClient } from "@tanstack/react-query";
import {
  Check,
  ChevronsUpDown,
  FolderKanban,
  LogOut,
  PanelLeftClose,
  PanelLeftOpen,
  Plus,
  Settings,
  ShieldCheck,
  SquareCode,
} from "lucide-react";
import {
  Avatar,
  AvatarFallback,
  Badge,
  Button,
  cn,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
  ScrollArea,
  SimpleTooltip,
  getInitials,
} from "@lowkey/ui";
import { NAV_GROUPS } from "@/components/nav";
import { Logo } from "@/components/logo";
import { apiPost } from "@/lib/api";
import { useMe, useProjects, useSettings } from "@/lib/queries";
import { useUIStore } from "@/stores/ui-store";

function WorkspaceSwitcher({ collapsed }: { collapsed: boolean }) {
  const router = useRouter();
  const qc = useQueryClient();
  const { activeProjectId, setActiveProject } = useUIStore();
  const { data: projectsData } = useProjects();
  const { data: settingsData } = useSettings();
  const projects = projectsData?.projects ?? [];
  const workspaceName = settingsData?.settings?.workspace_name ?? "L0wkey Workspace";
  const active = projects.find((p) => p.id === activeProjectId) ?? null;

  const select = (id: string | null) => {
    setActiveProject(id);
    void qc.invalidateQueries({ queryKey: ["applications"] });
    void qc.invalidateQueries({ queryKey: ["deployments"] });
  };

  const trigger = (
    <button
      type="button"
      className={cn(
        "group flex w-full items-center gap-2.5 rounded-lg border border-border/80 bg-card/60 px-2.5 py-2 text-left transition-colors hover:bg-accent",
        collapsed && "justify-center px-0 py-2",
      )}
      aria-label="Switch workspace or project"
    >
      <span className="flex size-6 shrink-0 items-center justify-center rounded-md bg-primary/15 text-primary">
        {active ? <FolderKanban className="size-3.5" /> : <SquareCode className="size-3.5" />}
      </span>
      {!collapsed ? (
        <>
          <span className="min-w-0 flex-1">
            <span className="block truncate text-[12.5px] font-medium leading-4">{active ? active.name : workspaceName}</span>
            <span className="block truncate text-[11px] leading-4 text-muted-foreground">{active ? "Project filter active" : "All projects"}</span>
          </span>
          <ChevronsUpDown className="size-3.5 shrink-0 text-muted-foreground" />
        </>
      ) : null}
    </button>
  );

  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>{trigger}</DropdownMenuTrigger>
      <DropdownMenuContent align="start" className="w-64">
        <DropdownMenuLabel>Workspace</DropdownMenuLabel>
        <DropdownMenuItem onSelect={() => select(null)}>
          <SquareCode />
          <span className="flex-1 truncate">{workspaceName}</span>
          {!active ? <Check className="!text-primary" /> : null}
        </DropdownMenuItem>
        <DropdownMenuSeparator />
        <DropdownMenuLabel>Projects</DropdownMenuLabel>
        {projects.length === 0 ? (
          <div className="px-2 py-1.5 text-xs text-muted-foreground">No projects yet.</div>
        ) : (
          projects.slice(0, 8).map((p) => (
            <DropdownMenuItem key={p.id} onSelect={() => select(p.id)}>
              <FolderKanban />
              <span className="flex-1 truncate">{p.name}</span>
              <span className="text-[11px] text-muted-foreground">{p.app_count}</span>
              {activeProjectId === p.id ? <Check className="!text-primary" /> : null}
            </DropdownMenuItem>
          ))
        )}
        <DropdownMenuSeparator />
        <DropdownMenuItem onSelect={() => router.push("/projects?new=1")}>
          <Plus />
          New project
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

function UserMenu({ collapsed }: { collapsed: boolean }) {
  const router = useRouter();
  const qc = useQueryClient();
  const { data: me } = useMe();
  const admin = me?.admin;

  const signOut = async () => {
    try {
      await apiPost("/auth/logout");
    } catch {
      // ignore
    }
    qc.clear();
    router.replace("/login");
  };

  const trigger = (
    <button
      type="button"
      className={cn(
        "flex w-full items-center gap-2.5 rounded-lg px-2 py-2 text-left transition-colors hover:bg-accent",
        collapsed && "justify-center px-0",
      )}
    >
      <Avatar className="size-8">
        <AvatarFallback>{getInitials(admin?.name ?? "Admin")}</AvatarFallback>
      </Avatar>
      {!collapsed && admin ? (
        <span className="min-w-0 flex-1">
          <span className="block truncate text-[13px] font-medium leading-4">{admin.name}</span>
          <span className="block truncate text-[11px] leading-4 text-muted-foreground">{admin.email}</span>
        </span>
      ) : null}
    </button>
  );

  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>{trigger}</DropdownMenuTrigger>
      <DropdownMenuContent align="start" side="top" className="w-60">
        {admin ? (
          <>
            <div className="px-2 py-1.5">
              <div className="truncate text-[13px] font-medium">{admin.name}</div>
              <div className="truncate text-xs text-muted-foreground">{admin.email}</div>
              <Badge variant="outline" className="mt-1.5 capitalize">
                {admin.role}
              </Badge>
            </div>
            <DropdownMenuSeparator />
          </>
        ) : null}
        <DropdownMenuItem onSelect={() => router.push("/settings?tab=profile")}>
          <Settings />
          Profile & security
        </DropdownMenuItem>
        <DropdownMenuItem onSelect={() => router.push("/developer")}>
          <ShieldCheck />
          API tokens
        </DropdownMenuItem>
        <DropdownMenuSeparator />
        <DropdownMenuItem destructive onSelect={() => void signOut()}>
          <LogOut />
          Sign out
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

function NavLinks({ collapsed, onNavigate }: { collapsed: boolean; onNavigate?: () => void }) {
  const pathname = usePathname();
  return (
    <nav className="flex flex-col gap-5 px-3 pb-4" aria-label="Main navigation">
      {NAV_GROUPS.map((group) => (
        <div key={group.label} className="flex flex-col gap-0.5">
          {collapsed ? (
            <div className="mx-auto mb-1.5 h-px w-6 bg-border" />
          ) : (
            <div className="px-2.5 pb-1.5 text-[10.5px] font-semibold uppercase tracking-[0.12em] text-muted-foreground/70">{group.label}</div>
          )}
          {group.items.map((item) => {
            const active = pathname === item.href || pathname.startsWith(item.href + "/");
            const Icon = item.icon;
            const link = (
              <Link
                key={item.href}
                href={item.href}
                onClick={onNavigate}
                aria-current={active ? "page" : undefined}
                className={cn(
                  "group relative flex items-center gap-2.5 rounded-md px-2.5 py-[7px] text-[13px] font-medium transition-colors duration-150",
                  active ? "bg-primary/12 text-foreground" : "text-muted-foreground hover:bg-accent/70 hover:text-foreground",
                  collapsed && "justify-center px-0",
                )}
              >
                {active ? <span className="absolute inset-y-1.5 left-0 w-[2.5px] rounded-full bg-primary" /> : null}
                <Icon className={cn("size-4 shrink-0", active ? "text-primary" : "text-muted-foreground group-hover:text-foreground")} />
                {!collapsed ? <span className="truncate">{item.label}</span> : null}
              </Link>
            );
            return collapsed ? (
              <SimpleTooltip key={item.href} label={item.label} side="right">
                {link}
              </SimpleTooltip>
            ) : (
              link
            );
          })}
        </div>
      ))}
    </nav>
  );
}

/** Shared sidebar content used by the desktop sidebar and the mobile sheet. */
export function SidebarContent({ collapsed = false, mobile = false, onNavigate }: { collapsed?: boolean; mobile?: boolean; onNavigate?: () => void }) {
  const { toggleSidebar } = useUIStore();
  return (
    <div className="flex h-full flex-col">
      <div className={cn("flex h-14 items-center border-b border-border/70 px-4", collapsed && "justify-center px-0")}>
        <Link href="/dashboard" className="min-w-0" onClick={onNavigate}>
          <Logo collapsed={collapsed} />
        </Link>
        {!collapsed && !mobile ? (
          <Button variant="ghost" size="icon-sm" className="ml-auto hidden lg:inline-flex" onClick={toggleSidebar} aria-label="Collapse sidebar">
            <PanelLeftClose className="size-4" />
          </Button>
        ) : null}
      </div>
      <div className={cn("px-3 pt-3", collapsed && "px-2")}>
        <WorkspaceSwitcher collapsed={collapsed} />
      </div>
      <ScrollArea className="mt-3 min-h-0 flex-1">
        <NavLinks collapsed={collapsed} onNavigate={onNavigate} />
      </ScrollArea>
      <div className={cn("border-t border-border/70 p-2.5", collapsed && "px-1.5")}>
        <UserMenu collapsed={collapsed} />
      </div>
    </div>
  );
}

export function DesktopSidebar() {
  const { sidebarCollapsed, toggleSidebar } = useUIStore();
  return (
    <aside
      className={cn(
        "sticky top-0 hidden h-dvh shrink-0 border-r border-border/70 bg-sidebar transition-[width] duration-200 lg:block",
        sidebarCollapsed ? "w-[68px]" : "w-[262px]",
      )}
    >
      <SidebarContent collapsed={sidebarCollapsed} />
      {sidebarCollapsed ? (
        <button
          type="button"
          onClick={toggleSidebar}
          aria-label="Expand sidebar"
          className="absolute -right-3 top-[22px] z-10 hidden size-6 items-center justify-center rounded-full border border-border bg-card text-muted-foreground shadow-sm transition-colors hover:text-foreground lg:flex"
        >
          <PanelLeftOpen className="size-3.5" />
        </button>
      ) : null}
    </aside>
  );
}

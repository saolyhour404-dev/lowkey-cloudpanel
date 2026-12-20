"use client";

import * as React from "react";
import Link from "next/link";
import { usePathname, useRouter } from "next/navigation";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useTheme } from "next-themes";
import {
  Bell,
  Check,
  CheckCheck,
  ChevronRight,
  CircleAlert,
  CircleCheck,
  Info,
  LogOut,
  Menu,
  Monitor,
  Moon,
  Search,
  Settings,
  ShieldCheck,
  Sun,
  TriangleAlert,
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
  Popover,
  PopoverContent,
  PopoverTrigger,
  SimpleTooltip,
  getInitials,
  timeAgo,
} from "@lowkey/ui";
import type { Notification } from "@lowkey/types";
import { navItemForPath } from "@/components/nav";
import { apiPost } from "@/lib/api";
import { useHealth, useMe, useNotifications } from "@/lib/queries";
import { useUIStore } from "@/stores/ui-store";

export function notificationVisual(type: Notification["type"]) {
  switch (type) {
    case "success":
      return { icon: CircleCheck, className: "text-success bg-success/12" };
    case "error":
      return { icon: CircleAlert, className: "text-destructive bg-destructive/12" };
    case "warning":
      return { icon: TriangleAlert, className: "text-warning bg-warning/12" };
    default:
      return { icon: Info, className: "text-info bg-info/12" };
  }
}

function NotificationsBell() {
  const router = useRouter();
  const qc = useQueryClient();
  const [open, setOpen] = React.useState(false);
  const { data } = useNotifications(12);
  const items = data?.items ?? [];
  const unread = data?.unread_count ?? 0;

  const invalidate = () => {
    void qc.invalidateQueries({ queryKey: ["notifications"] });
    void qc.invalidateQueries({ queryKey: ["dashboard"] });
  };
  const markRead = useMutation({ mutationFn: (id: string) => apiPost(`/notifications/${id}/read`), onSuccess: invalidate });
  const markAll = useMutation({ mutationFn: () => apiPost("/notifications/read-all"), onSuccess: invalidate });

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
        <Button variant="ghost" size="icon" className="relative" aria-label={`Notifications (${unread} unread)`}>
          <Bell className="size-[17px]" />
          {unread > 0 ? (
            <span className="absolute right-1 top-1 flex min-w-[16px] items-center justify-center rounded-full bg-primary px-1 text-[9.5px] font-semibold leading-4 text-primary-foreground">
              {unread > 99 ? "99+" : unread}
            </span>
          ) : null}
        </Button>
      </PopoverTrigger>
      <PopoverContent align="end" className="w-[380px] p-0">
        <div className="flex items-center justify-between border-b border-border px-4 py-3">
          <div className="text-sm font-semibold">Notifications</div>
          <Button variant="ghost" size="sm" className="h-7 px-2 text-xs" disabled={unread === 0 || markAll.isPending} onClick={() => markAll.mutate()}>
            <CheckCheck className="size-3.5" />
            Mark all read
          </Button>
        </div>
        <div className="max-h-[380px] overflow-y-auto">
          {items.length === 0 ? (
            <div className="px-4 py-10 text-center text-[13px] text-muted-foreground">You&apos;re all caught up. Nothing new.</div>
          ) : (
            items.map((n) => {
              const v = notificationVisual(n.type);
              const Icon = v.icon;
              return (
                <button
                  key={n.id}
                  type="button"
                  className={cn("flex w-full items-start gap-3 border-b border-border/60 px-4 py-3 text-left transition-colors last:border-0 hover:bg-accent/60", !n.read_at && "bg-primary/[0.04]")}
                  onClick={() => {
                    if (!n.read_at) markRead.mutate(n.id);
                    setOpen(false);
                    if (n.link) router.push(n.link);
                  }}
                >
                  <span className={cn("mt-0.5 flex size-7 shrink-0 items-center justify-center rounded-lg", v.className)}>
                    <Icon className="size-3.5" />
                  </span>
                  <span className="min-w-0 flex-1">
                    <span className="flex items-start justify-between gap-2">
                      <span className="text-[13px] font-medium leading-5">{n.title}</span>
                      {!n.read_at ? <span className="mt-1.5 size-1.5 shrink-0 rounded-full bg-primary" /> : null}
                    </span>
                    <span className="mt-0.5 line-clamp-2 block text-xs leading-relaxed text-muted-foreground">{n.message}</span>
                    <span className="mt-1 block text-[11px] text-muted-foreground/80">{timeAgo(n.created_at)}</span>
                  </span>
                </button>
              );
            })
          )}
        </div>
        <div className="flex items-center justify-between border-t border-border px-3 py-2">
          <span className="px-1 text-[11px] text-muted-foreground">{data?.total ?? 0} total</span>
          <Button variant="ghost" size="sm" className="h-7 text-xs" onClick={() => { setOpen(false); router.push("/notifications"); }}>
            Notification settings
          </Button>
        </div>
      </PopoverContent>
    </Popover>
  );
}

function HealthIndicator() {
  const { data } = useHealth();
  const status = data?.status ?? "down";
  const map = {
    ok: { label: "All systems operational", dot: "bg-success text-success", badge: "success" as const },
    degraded: { label: "Degraded performance", dot: "bg-warning text-warning", badge: "warning" as const },
    down: { label: "Control plane unreachable", dot: "bg-destructive text-destructive", badge: "destructive" as const },
  }[status] ?? { label: "Unknown", dot: "bg-muted-foreground text-muted-foreground", badge: "outline" as const };

  return (
    <SimpleTooltip
      label={
        <span>
          {map.label}
          {data?.checks ? ` · database ${data.checks.database ?? "?"} · redis ${data.checks.redis ?? "?"}` : ""}
        </span>
      }
    >
      <Link href="/monitoring" className="hidden items-center gap-2 rounded-full border border-border/80 bg-card/60 px-2.5 py-1 transition-colors hover:bg-accent sm:flex">
        <span className={cn("size-2 rounded-full lk-dot-pulse", map.dot)} />
        <span className="text-[12px] font-medium text-muted-foreground">{status === "ok" ? "Operational" : status === "degraded" ? "Degraded" : "Offline"}</span>
      </Link>
    </SimpleTooltip>
  );
}

function ThemeSwitcher() {
  const { theme, setTheme } = useTheme();
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button variant="ghost" size="icon" aria-label="Toggle theme">
          <Sun className="size-[17px] scale-100 rotate-0 transition-all dark:scale-0 dark:-rotate-90" />
          <Moon className="absolute size-[17px] scale-0 rotate-90 transition-all dark:scale-100 dark:rotate-0" />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-40">
        <DropdownMenuLabel>Theme</DropdownMenuLabel>
        <DropdownMenuItem onSelect={() => setTheme("light")}>
          <Sun /> Light {theme === "light" ? <Check className="ml-auto !text-primary" /> : null}
        </DropdownMenuItem>
        <DropdownMenuItem onSelect={() => setTheme("dark")}>
          <Moon /> Dark {theme === "dark" ? <Check className="ml-auto !text-primary" /> : null}
        </DropdownMenuItem>
        <DropdownMenuItem onSelect={() => setTheme("system")}>
          <Monitor /> System {theme === "system" ? <Check className="ml-auto !text-primary" /> : null}
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

function AdminMenu() {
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
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <button type="button" className="flex items-center gap-2 rounded-lg p-0.5 pr-1.5 transition-colors hover:bg-accent" aria-label="Account menu">
          <Avatar className="size-7">
            <AvatarFallback className="text-[11px]">{getInitials(admin?.name ?? "Admin")}</AvatarFallback>
          </Avatar>
          <span className="hidden max-w-[110px] truncate text-[12.5px] font-medium md:block">{admin?.name ?? "Administrator"}</span>
        </button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-60">
        {admin ? (
          <>
            <div className="px-2 py-1.5">
              <div className="truncate text-[13px] font-medium">{admin.name}</div>
              <div className="truncate text-xs text-muted-foreground">{admin.email}</div>
              <div className="mt-1.5 flex items-center gap-1.5">
                <Badge variant="outline" className="capitalize">{admin.role}</Badge>
                {admin.totp_enabled ? <Badge variant="success">2FA on</Badge> : <Badge variant="outline">2FA off</Badge>}
              </div>
            </div>
            <DropdownMenuSeparator />
          </>
        ) : null}
        <DropdownMenuItem onSelect={() => router.push("/settings?tab=profile")}>
          <Settings /> Profile & security
        </DropdownMenuItem>
        <DropdownMenuItem onSelect={() => router.push("/developer")}>
          <ShieldCheck /> API tokens & webhooks
        </DropdownMenuItem>
        <DropdownMenuSeparator />
        <DropdownMenuItem destructive onSelect={() => void signOut()}>
          <LogOut /> Sign out
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

export function Topbar() {
  const pathname = usePathname();
  const setMobileNav = useUIStore((s) => s.setMobileNav);
  const setCommandOpen = useUIStore((s) => s.setCommandOpen);
  const match = navItemForPath(pathname);

  return (
    <header className="sticky top-0 z-30 flex h-14 items-center gap-3 border-b border-border/70 bg-background/80 px-4 backdrop-blur-xl sm:px-6">
      <Button variant="ghost" size="icon" className="lg:hidden" onClick={() => setMobileNav(true)} aria-label="Open navigation">
        <Menu className="size-[18px]" />
      </Button>
      <nav aria-label="Breadcrumb" className="flex min-w-0 items-center gap-1.5 text-[13px]">
        {match ? (
          <>
            <span className="hidden text-muted-foreground sm:inline">{match.group.label}</span>
            <ChevronRight className="hidden size-3.5 text-muted-foreground/60 sm:inline" />
            <span className="truncate font-medium text-foreground">{match.item.label}</span>
          </>
        ) : (
          <span className="font-medium text-foreground">L0wkey Cloudpanel</span>
        )}
      </nav>
      <div className="ml-auto flex items-center gap-1 sm:gap-1.5">
        <button
          type="button"
          onClick={() => setCommandOpen(true)}
          className="mr-1 hidden h-8 w-52 items-center gap-2 rounded-lg border border-border/80 bg-card/60 px-2.5 text-[12.5px] text-muted-foreground transition-colors hover:bg-accent hover:text-foreground md:flex xl:w-64"
        >
          <Search className="size-3.5" />
          <span className="flex-1 text-left">Search or jump to…</span>
          <kbd className="rounded border border-border bg-muted px-1.5 py-0.5 font-mono text-[10px] text-muted-foreground">⌘K</kbd>
        </button>
        <Button variant="ghost" size="icon" className="md:hidden" onClick={() => setCommandOpen(true)} aria-label="Search">
          <Search className="size-[17px]" />
        </Button>
        <HealthIndicator />
        <NotificationsBell />
        <ThemeSwitcher />
        <div className="mx-1 hidden h-5 w-px bg-border sm:block" />
        <AdminMenu />
      </div>
    </header>
  );
}

"use client";

import * as React from "react";
import { usePathname, useRouter } from "next/navigation";
import { Loader2 } from "lucide-react";
import { Sheet, SheetContent, SheetTitle } from "@lowkey/ui";
import { ApiError } from "@/lib/api";
import { RealtimeBridge, useMe } from "@/lib/queries";
import { useUIStore } from "@/stores/ui-store";
import { CommandMenu } from "@/components/command-menu";
import { LogoMark } from "@/components/logo";
import { DesktopSidebar, SidebarContent } from "@/components/sidebar";
import { Topbar } from "@/components/topbar";

function Splash({ label }: { label: string }) {
  return (
    <div className="flex min-h-dvh flex-col items-center justify-center gap-4 bg-background">
      <LogoMark className="size-11" />
      <div className="flex items-center gap-2 text-[13px] text-muted-foreground">
        <Loader2 className="size-3.5 animate-spin" />
        {label}
      </div>
    </div>
  );
}

export function AppShell({ children }: { children: React.ReactNode }) {
  const router = useRouter();
  const pathname = usePathname();
  const { data: me, isLoading, error, refetch } = useMe();
  const mobileNavOpen = useUIStore((s) => s.mobileNavOpen);
  const setMobileNav = useUIStore((s) => s.setMobileNav);

  React.useEffect(() => {
    const onUnauthorized = () => {
      const target = pathname && pathname !== "/login" ? `?next=${encodeURIComponent(pathname)}` : "";
      router.replace(`/login${target}`);
    };
    window.addEventListener("lk:unauthorized", onUnauthorized);
    return () => window.removeEventListener("lk:unauthorized", onUnauthorized);
  }, [router, pathname]);

  React.useEffect(() => {
    if (error instanceof ApiError && (error.status === 401 || error.status === 403)) {
      const target = pathname ? `?next=${encodeURIComponent(pathname)}` : "";
      router.replace(`/login${target}`);
    }
  }, [error, router, pathname]);

  // Refresh session/permissions when the tab regains focus.
  React.useEffect(() => {
    const onFocus = () => void refetch();
    window.addEventListener("focus", onFocus);
    return () => window.removeEventListener("focus", onFocus);
  }, [refetch]);

  if (isLoading) return <Splash label="Verifying administrator session…" />;
  if (error || !me) return <Splash label="Redirecting to sign in…" />;

  return (
    <div className="flex min-h-dvh bg-background">
      <DesktopSidebar />
      <Sheet open={mobileNavOpen} onOpenChange={setMobileNav}>
        <SheetContent side="left" className="w-[282px] gap-0 p-0">
          <SheetTitle className="sr-only">Navigation</SheetTitle>
          <SidebarContent mobile onNavigate={() => setMobileNav(false)} />
        </SheetContent>
      </Sheet>
      <div className="flex min-w-0 flex-1 flex-col">
        <Topbar />
        <main className="mx-auto w-full max-w-[1480px] flex-1 px-4 py-6 sm:px-6 lg:px-8">{children}</main>
      </div>
      <CommandMenu />
      <RealtimeBridge />
    </div>
  );
}

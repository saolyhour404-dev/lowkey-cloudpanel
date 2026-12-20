import { cn } from "@lowkey/ui";

export function LogoMark({ className }: { className?: string }) {
  return (
    <span className={cn("relative inline-flex size-8 shrink-0 items-center justify-center overflow-hidden rounded-[9px] shadow-sm shadow-primary/30", className)}>
      <svg viewBox="0 0 32 32" className="size-full" aria-hidden="true">
        <defs>
          <linearGradient id="lk-logo-g" x1="0" y1="0" x2="1" y2="1">
            <stop offset="0" stopColor="#9483ff" />
            <stop offset="1" stopColor="#5b46e8" />
          </linearGradient>
        </defs>
        <rect width="32" height="32" rx="9" fill="url(#lk-logo-g)" />
        <circle cx="16" cy="12.5" r="4.6" fill="white" />
        <rect x="13.9" y="14.5" width="4.2" height="9.5" rx="2.1" fill="white" />
      </svg>
    </span>
  );
}

export function Logo({ collapsed = false }: { collapsed?: boolean }) {
  return (
    <div className="flex items-center gap-2.5">
      <LogoMark />
      {!collapsed ? (
        <div className="flex min-w-0 flex-col leading-none">
          <span className="text-[15px] font-semibold tracking-tight">
            L0wkey<span className="text-primary"> Cloudpanel</span>
          </span>
          <span className="mt-1 text-[10.5px] font-medium uppercase tracking-[0.14em] text-muted-foreground">Infrastructure OS</span>
        </div>
      ) : null}
    </div>
  );
}

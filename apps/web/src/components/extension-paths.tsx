"use client";

import * as React from "react";
import type { ExtensionInfo } from "@lowkey/types";
import { cn } from "@lowkey/ui";

// ExtensionPaths renders where an extension's executables live inside the
// application container (and on the node for host installs), plus any
// environment variables baked into the runtime image.
export function ExtensionPaths({ ext, className }: { ext?: ExtensionInfo; className?: string }) {
  if (!ext) return null;
  const paths = ext.paths ?? [];
  const env = Object.entries(ext.env ?? {});
  if (paths.length === 0 && env.length === 0) return null;
  return (
    <div className={cn("space-y-1 text-[11px] leading-snug", className)}>
      {paths.length > 0 ? (
        <div className="flex flex-wrap items-center gap-1">
          <span className="font-medium uppercase tracking-wider text-muted-foreground/80">Path</span>
          {paths.map((p) => (
            <code key={p} className="rounded border border-border/70 bg-background/60 px-1 py-0.5 font-mono text-[10.5px] text-foreground/90">
              {p}
            </code>
          ))}
        </div>
      ) : null}
      {env.length > 0 ? (
        <div className="flex flex-wrap items-center gap-1">
          <span className="font-medium uppercase tracking-wider text-muted-foreground/80">Env</span>
          {env.map(([k, v]) => (
            <code key={k} className="rounded border border-border/70 bg-background/60 px-1 py-0.5 font-mono text-[10.5px] text-muted-foreground">
              {k}={v}
            </code>
          ))}
        </div>
      ) : null}
    </div>
  );
}

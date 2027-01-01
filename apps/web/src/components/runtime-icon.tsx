"use client";

import * as React from "react";
import { Code2 } from "lucide-react";
import { cn } from "@lowkey/ui";
import { RUNTIME_ICON_PATHS } from "@/components/runtime-icon-paths";

// Brand colours used on the white icon tile. Dark brand marks stay visible on
// the tile in both light and dark dashboard themes.
const BRAND_COLORS: Record<string, string> = {
  nodedotjs: "#5FA04E",
  bun: "#111111",
  python: "#3776AB",
  php: "#777BB4",
  laravel: "#FF2D20",
  go: "#00ADD8",
  rust: "#B7410E",
  openjdk: "#E76F00",
  ruby: "#CC342D",
  dotnet: "#512BD4",
  html5: "#E34F26",
  docker: "#2496ED",
  fastapi: "#009688",
  flask: "#111111",
  django: "#092E20",
  nextdotjs: "#111111",
  nuxtdotjs: "#00B884",
  nestjs: "#E0234E",
};

export interface RuntimeIconProps {
  /** Runtime key, e.g. node, python, php, go, static. */
  runtime?: string | null;
  /** Detected framework, e.g. Laravel, FastAPI, Next.js. */
  framework?: string | null;
  /** Free-form runtime text, e.g. deployment runtime_detected "python (FastAPI)". */
  text?: string | null;
  size?: number;
  className?: string;
  title?: string;
}

export function runtimeIconSlug(runtime?: string | null, framework?: string | null, text?: string | null): string | null {
  const hay = `${runtime ?? ""} ${framework ?? ""} ${text ?? ""}`.toLowerCase();

  // Frameworks first — a PHP/Laravel app should show Laravel, not generic PHP.
  if (hay.includes("laravel")) return "laravel";
  if (hay.includes("fastapi")) return "fastapi";
  if (hay.includes("flask")) return "flask";
  if (hay.includes("django")) return "django";
  if (hay.includes("next.js") || hay.includes("nextjs") || hay.includes("next ")) return "nextdotjs";
  if (hay.includes("nuxt")) return "nuxtdotjs";
  if (hay.includes("nestjs") || hay.includes("nest.js") || hay.includes("nest ")) return "nestjs";

  if (hay.includes("bun")) return "bun";
  // Node must be checked before Java so "javascript" doesn't match "java".
  if (hay.includes("node") || hay.includes("npm") || hay.includes("pnpm") || hay.includes("yarn") || hay.includes("javascript") || hay.includes("typescript") || hay.includes("express")) return "nodedotjs";
  if (hay.includes("golang") || /\bgo\b/.test(hay) || hay.includes("go ")) return "go";
  if (hay.includes("rust") || hay.includes("cargo")) return "rust";
  if (hay.includes("java") || hay.includes("jdk") || hay.includes("openjdk") || hay.includes("maven") || hay.includes("gradle")) return "openjdk";
  if (hay.includes("ruby") || hay.includes("gemfile") || hay.includes("rails")) return "ruby";
  if (hay.includes("dotnet") || hay.includes(".net") || hay.includes("c#") || hay.includes("f#") || hay.includes("asp.net")) return "dotnet";
  if (hay.includes("php") || hay.includes("composer")) return "php";
  if (hay.includes("python") || hay.includes("pip") || hay.includes("uvicorn") || hay.includes("gunicorn")) return "python";
  if (hay.includes("static") || hay.includes("html") || hay.includes("vite") || hay.includes("react") || hay.includes("vue") || hay.includes("angular") || hay.includes("astro") || hay.includes("svelte")) return "html5";
  if (hay.includes("docker") || hay.includes("compose") || hay.includes("container image") || hay.includes("prebuilt")) return "docker";
  return null;
}

function RuntimeLogo({ slug, paths, size }: { slug: string | null; paths: readonly string[]; size: number }) {
  return (
    <svg width={size} height={size} viewBox="0 0 24 24" fill="none" xmlns="http://www.w3.org/2000/svg" aria-hidden="true">
      {paths.map((d, i) => (
        <path key={i} d={d} fill={(slug ? BRAND_COLORS[slug] : undefined) ?? "currentColor"} />
      ))}
    </svg>
  );
}

export function RuntimeIcon({ runtime, framework, text, size = 14, className, title }: RuntimeIconProps) {
  const slug = runtimeIconSlug(runtime, framework, text);
  const paths = slug ? RUNTIME_ICON_PATHS[slug] : undefined;
  const label = title ?? framework ?? runtime ?? text ?? "Runtime";
  const tile = size + 6;

  if (!paths || paths.length === 0) {
    return (
      <span
        className={cn("inline-flex shrink-0 items-center justify-center rounded-[5px] border border-border bg-background/70 text-muted-foreground", className)}
        style={{ width: tile, height: tile }}
        title={label}
        aria-label={label}
      >
        <Code2 style={{ width: size, height: size }} />
      </span>
    );
  }

  return (
    <span
      className={cn("inline-flex shrink-0 items-center justify-center rounded-[5px] bg-white shadow-[0_0_0_1px_rgba(0,0,0,0.10)] dark:shadow-[0_0_0_1px_rgba(255,255,255,0.18)]", className)}
      style={{ width: tile, height: tile }}
      title={label}
      aria-label={label}
      role="img"
    >
      <RuntimeLogo slug={slug} paths={paths} size={size} />
    </span>
  );
}

export interface RuntimeAvatarProps {
  /** Application name, used for initials when no runtime logo is known. */
  name: string;
  runtime?: string | null;
  framework?: string | null;
  text?: string | null;
  /** Tile edge length in pixels. */
  size?: number;
  className?: string;
  title?: string;
}

/**
 * Application avatar tile: shows the runtime/framework brand logo when known
 * and falls back to the app initials for unknown runtimes.
 */
export function RuntimeAvatar({ name, runtime, framework, text, size = 32, className, title }: RuntimeAvatarProps) {
  const slug = runtimeIconSlug(runtime, framework, text);
  const paths = slug ? RUNTIME_ICON_PATHS[slug] : undefined;
  const label = title ?? `${name}${runtime ? ` (${runtime})` : ""}`;

  if (!paths || paths.length === 0) {
    return (
      <span
        className={cn(
          "flex shrink-0 items-center justify-center rounded-lg border border-border bg-background/60 font-mono text-[11px] font-semibold text-primary",
          className,
        )}
        style={{ width: size, height: size }}
        title={label}
        aria-label={label}
      >
        {name.slice(0, 2).toUpperCase()}
      </span>
    );
  }

  return (
    <span
      className={cn(
        "flex shrink-0 items-center justify-center rounded-lg border border-border bg-white shadow-sm dark:border-white/15",
        className,
      )}
      style={{ width: size, height: size }}
      title={label}
      aria-label={label}
      role="img"
    >
      <RuntimeLogo slug={slug} paths={paths} size={Math.round(size * 0.58)} />
    </span>
  );
}

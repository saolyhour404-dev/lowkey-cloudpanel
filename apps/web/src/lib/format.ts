import type { StatusTone } from "@/components/shared";

/** Turn "application.deploy_started" into "Application deploy started". */
export function humanAction(action: string): string {
  const parts = action.split(".");
  const verb = parts.slice(1).join(" ").replace(/_/g, " ");
  const subject = (parts[0] ?? "").replace(/_/g, " ");
  if (!verb) return subject.charAt(0).toUpperCase() + subject.slice(1);
  return `${subject.charAt(0).toUpperCase() + subject.slice(1)} ${verb}`;
}

export function actionTone(action: string): StatusTone {
  if (action.includes("failed") || action.includes("revoked") || action.includes("deleted") || action.includes("removed")) return "destructive";
  if (action.includes("created") || action.includes("deployed") || action.includes("succeeded") || action.includes("enrolled") || action.includes("setup") || action.includes("2fa_enabled")) return "success";
  if (action.includes("updated") || action.includes("rotated") || action.includes("scaled") || action.includes("restarted") || action.includes("revealed")) return "info";
  return "default";
}

export function triggerLabel(trigger: string): string {
  const map: Record<string, string> = {
    manual: "Manual",
    webhook: "GitHub push",
    rollback: "Rollback",
    scale: "Scale",
    upload: "Upload",
    template: "Template",
    cli: "CLI",
    api: "API",
  };
  return map[trigger] ?? trigger;
}

export function dbTypeLabel(type: string): string {
  return { postgres: "PostgreSQL", mysql: "MySQL", mariadb: "MariaDB", mongo: "MongoDB", redis: "Redis" }[type] ?? type;
}

export function extensionCategoryLabel(cat: string): string {
  return { browser: "Browser automation", media: "Media processing", devtools: "Developer utilities" }[cat] ?? cat;
}

export function cronToHuman(expr: string): string {
  const presets: Record<string, string> = {
    "* * * * *": "Every minute",
    "*/5 * * * *": "Every 5 minutes",
    "*/15 * * * *": "Every 15 minutes",
    "*/30 * * * *": "Every 30 minutes",
    "0 * * * *": "Every hour",
    "0 */6 * * *": "Every 6 hours",
    "0 0 * * *": "Daily at midnight",
    "0 3 * * *": "Daily at 03:00",
    "0 0 * * 0": "Weekly on Sunday",
    "0 0 1 * *": "Monthly on the 1st",
  };
  return presets[expr.trim()] ?? expr;
}

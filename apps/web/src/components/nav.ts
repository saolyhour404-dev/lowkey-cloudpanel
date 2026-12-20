import {
  Activity,
  Archive,
  Bell,
  Boxes,
  Clock,
  Container,
  Cpu,
  Database,
  FileCode2,
  Flame,
  FolderKanban,
  FolderOpen,
  Gauge,
  GitBranch,
  Globe,
  HardDrive,
  KeyRound,
  LayoutDashboard,
  LayoutTemplate,
  Network,
  Package,
  Puzzle,
  Rocket,
  ScrollText,
  Server,
  Settings,
  ShieldAlert,
  ShieldCheck,
  SquareTerminal,
  Waypoints,
  Webhook,
  type LucideIcon,
} from "lucide-react";

export interface NavItem {
  label: string;
  href: string;
  icon: LucideIcon;
  keywords?: string;
}

export interface NavGroup {
  label: string;
  items: NavItem[];
}

export const NAV_GROUPS: NavGroup[] = [
  {
    label: "Overview",
    items: [
      { label: "Dashboard", href: "/dashboard", icon: LayoutDashboard, keywords: "home overview stats" },
      { label: "Activity", href: "/activity", icon: Activity, keywords: "audit trail events" },
    ],
  },
  {
    label: "Deployments",
    items: [
      { label: "Projects", href: "/projects", icon: FolderKanban, keywords: "workspaces environments" },
      { label: "Applications", href: "/applications", icon: Boxes, keywords: "apps services deploy" },
      { label: "Workers", href: "/workers", icon: Cpu, keywords: "queue background jobs" },
      { label: "Cron Jobs", href: "/cron", icon: Clock, keywords: "scheduled tasks" },
      { label: "Deployments", href: "/deployments", icon: Rocket, keywords: "builds releases history" },
      { label: "Templates", href: "/templates", icon: LayoutTemplate, keywords: "one-click apps catalog" },
    ],
  },
  {
    label: "Infrastructure",
    items: [
      { label: "Servers / Nodes", href: "/nodes", icon: Server, keywords: "vps worker agent clusters" },
      { label: "Databases", href: "/databases", icon: Database, keywords: "postgres mysql mongo redis mariadb" },
      { label: "Storage", href: "/storage", icon: HardDrive, keywords: "volumes disks" },
      { label: "Docker", href: "/docker", icon: Container, keywords: "containers images" },
      { label: "Networking", href: "/networking", icon: Network, keywords: "internal bridge ports" },
    ],
  },
  {
    label: "Domains & Security",
    items: [
      { label: "Domains", href: "/domains", icon: Globe, keywords: "dns records" },
      { label: "SSL Certificates", href: "/ssl", icon: ShieldCheck, keywords: "tls https letsencrypt" },
      { label: "Virtual Hosts", href: "/virtual-hosts", icon: Waypoints, keywords: "reverse proxy caddy" },
      { label: "Firewall", href: "/firewall", icon: Flame, keywords: "ufw rules ports" },
      { label: "SSH Keys", href: "/ssh-keys", icon: KeyRound, keywords: "authorized keys access" },
      { label: "Security Events", href: "/security", icon: ShieldAlert, keywords: "logins audit threats" },
    ],
  },
  {
    label: "Developer Tools",
    items: [
      { label: "GitHub Integration", href: "/integrations/github", icon: GitBranch, keywords: "git repos webhooks auto deploy" },
      { label: "Registries", href: "/registries", icon: Package, keywords: "docker registry private images" },
      { label: "Extensions", href: "/extensions", icon: Puzzle, keywords: "ffmpeg chromium playwright tools" },
      { label: "File Manager", href: "/files", icon: FolderOpen, keywords: "volumes files upload" },
      { label: "Terminal", href: "/terminal", icon: SquareTerminal, keywords: "shell exec console" },
      { label: "API & Webhooks", href: "/developer", icon: Webhook, keywords: "tokens openapi outgoing hooks" },
    ],
  },
  {
    label: "Operations",
    items: [
      { label: "Monitoring", href: "/monitoring", icon: Gauge, keywords: "alerts metrics thresholds" },
      { label: "Logs", href: "/logs", icon: ScrollText, keywords: "system logs export" },
      { label: "Backups", href: "/backups", icon: Archive, keywords: "restore schedules s3" },
      { label: "Notifications", href: "/notifications", icon: Bell, keywords: "channels slack discord email" },
      { label: "System Settings", href: "/settings", icon: Settings, keywords: "configuration admins profile" },
    ],
  },
];

export const ALL_NAV_ITEMS: (NavItem & { group: string })[] = NAV_GROUPS.flatMap((g) => g.items.map((i) => ({ ...i, group: g.label })));

export function navItemForPath(pathname: string): { item: NavItem; group: NavGroup } | null {
  let best: { item: NavItem; group: NavGroup } | null = null;
  for (const group of NAV_GROUPS) {
    for (const item of group.items) {
      if (pathname === item.href || pathname.startsWith(item.href + "/")) {
        if (!best || item.href.length > best.item.href.length) best = { item, group };
      }
    }
  }
  return best;
}

export const EXTRA_BREADCRUMBS: Record<string, { label: string; group: string; icon: LucideIcon }> = {
  "/virtual-hosts": { label: "Virtual Hosts", group: "Domains & Security", icon: Waypoints },
  "/developer": { label: "API & Webhooks", group: "Developer Tools", icon: FileCode2 },
};

export type { LucideIcon };

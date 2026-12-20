"use client";

import * as React from "react";
import { useRouter } from "next/navigation";
import { useQuery } from "@tanstack/react-query";
import { Command } from "cmdk";
import { Boxes, Cpu, Database, FolderKanban, Globe, Loader2, Plus, Search, Server } from "lucide-react";
import { Dialog, DialogContent, DialogTitle, cn } from "@lowkey/ui";
import { ALL_NAV_ITEMS } from "@/components/nav";
import { apiGet } from "@/lib/api";
import { useUIStore } from "@/stores/ui-store";

interface SearchHit {
  id: string;
  name: string;
  status: string;
  subtitle?: string;
}

interface SearchResults {
  applications: SearchHit[];
  nodes: SearchHit[];
  databases: SearchHit[];
  domains: SearchHit[];
  projects: SearchHit[];
  workers: SearchHit[];
}

const QUICK_ACTIONS = [
  { label: "Deploy a new application", href: "/applications?new=1", icon: Plus },
  { label: "Add a worker node", href: "/nodes?new=1", icon: Server },
  { label: "Create a database", href: "/databases?new=1", icon: Database },
  { label: "Create a project", href: "/projects?new=1", icon: FolderKanban },
  { label: "Browse templates", href: "/templates", icon: Boxes },
];

export function CommandMenu() {
  const router = useRouter();
  const open = useUIStore((s) => s.commandOpen);
  const setOpen = useUIStore((s) => s.setCommandOpen);
  const [query, setQuery] = React.useState("");
  const [debounced, setDebounced] = React.useState("");

  React.useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") {
        e.preventDefault();
        setOpen(!useUIStore.getState().commandOpen);
      }
      if (e.key === "Escape") setOpen(false);
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [setOpen]);

  React.useEffect(() => {
    const t = setTimeout(() => setDebounced(query.trim()), 220);
    return () => clearTimeout(t);
  }, [query]);

  const searching = debounced.length > 0;
  const { data: results, isFetching } = useQuery({
    queryKey: ["search", debounced],
    queryFn: () => apiGet<SearchResults>(`/search?q=${encodeURIComponent(debounced)}`),
    enabled: open && searching,
    staleTime: 5_000,
  });

  const go = React.useCallback(
    (href: string) => {
      setOpen(false);
      setQuery("");
      router.push(href);
    },
    [router, setOpen],
  );

  const q = query.trim().toLowerCase();
  const navMatches = q
    ? ALL_NAV_ITEMS.filter((i) => `${i.label} ${i.group} ${i.keywords ?? ""}`.toLowerCase().includes(q)).slice(0, 6)
    : [];

  const entityGroups: { key: keyof SearchResults; label: string; icon: typeof Server; href: (hit: SearchHit) => string }[] = [
    { key: "applications", label: "Applications", icon: Boxes, href: (h) => `/applications/${h.id}` },
    { key: "nodes", label: "Nodes", icon: Server, href: (h) => `/nodes/${h.id}` },
    { key: "databases", label: "Databases", icon: Database, href: (h) => `/databases/${h.id}` },
    { key: "domains", label: "Domains", icon: Globe, href: () => `/domains` },
    { key: "projects", label: "Projects", icon: FolderKanban, href: (h) => `/projects/${h.id}` },
    { key: "workers", label: "Workers", icon: Cpu, href: () => `/workers` },
  ];
  const hasEntityResults = results && entityGroups.some((g) => (results[g.key]?.length ?? 0) > 0);

  return (
    <Dialog
      open={open}
      onOpenChange={(v) => {
        setOpen(v);
        if (!v) setQuery("");
      }}
    >
      <DialogContent className="top-[18%] max-w-[620px] translate-y-0 gap-0 overflow-hidden p-0" size="lg">
        <DialogTitle className="sr-only">Command menu</DialogTitle>
        <Command shouldFilter={false} className="flex flex-col">
          <div className="flex items-center gap-2.5 border-b border-border px-4">
            <Search className="size-4 shrink-0 text-muted-foreground" />
            <Command.Input
              autoFocus
              value={query}
              onValueChange={setQuery}
              placeholder="Search applications, nodes, domains… or jump to a page"
              className="h-12 flex-1 bg-transparent text-sm outline-none placeholder:text-muted-foreground/70"
            />
            {isFetching ? <Loader2 className="size-4 animate-spin text-muted-foreground" /> : <kbd className="rounded border border-border bg-muted px-1.5 py-0.5 font-mono text-[10px] text-muted-foreground">ESC</kbd>}
          </div>
          <Command.List className="max-h-[420px] overflow-y-auto p-2">
            <Command.Empty className="py-10 text-center text-[13px] text-muted-foreground">{isFetching ? "Searching…" : "No matching results."}</Command.Empty>

            {!searching ? (
              <>
                <Command.Group heading="Quick actions">
                  {QUICK_ACTIONS.map((a) => (
                    <Command.Item key={a.href} value={`action-${a.label}`} onSelect={() => go(a.href)} className={itemClass}>
                      <a.icon className="size-4 text-primary" />
                      <span>{a.label}</span>
                    </Command.Item>
                  ))}
                </Command.Group>
                {ALL_NAV_ITEMS.map((section) => (
                  <Command.Group key={section.group} heading={section.group}>
                    {ALL_NAV_ITEMS.filter((i) => i.group === section.group).map((item) => (
                      <Command.Item key={item.href} value={`nav-${item.label}`} onSelect={() => go(item.href)} className={itemClass}>
                        <item.icon className="size-4 text-muted-foreground" />
                        <span>{item.label}</span>
                      </Command.Item>
                    ))}
                  </Command.Group>
                ))}
              </>
            ) : (
              <>
                {navMatches.length > 0 ? (
                  <Command.Group heading="Jump to">
                    {navMatches.map((item) => (
                      <Command.Item key={item.href} value={`jump-${item.href}`} onSelect={() => go(item.href)} className={itemClass}>
                        <item.icon className="size-4 text-muted-foreground" />
                        <span>{item.label}</span>
                        <span className="ml-auto text-[11px] text-muted-foreground">{item.group}</span>
                      </Command.Item>
                    ))}
                  </Command.Group>
                ) : null}
                {results && hasEntityResults
                  ? entityGroups.map((g) => {
                      const hits = results[g.key] ?? [];
                      if (hits.length === 0) return null;
                      return (
                        <Command.Group key={g.key} heading={g.label}>
                          {hits.map((hit) => (
                            <Command.Item key={`${g.key}-${hit.id}`} value={`${g.key}-${hit.id}`} onSelect={() => go(g.href(hit))} className={itemClass}>
                              <g.icon className="size-4 text-muted-foreground" />
                              <span className="truncate">{hit.name}</span>
                              {hit.subtitle ? <span className="ml-auto truncate text-[11px] text-muted-foreground">{hit.subtitle}</span> : null}
                              {hit.status ? <span className="text-[11px] capitalize text-muted-foreground">{hit.status}</span> : null}
                            </Command.Item>
                          ))}
                        </Command.Group>
                      );
                    })
                  : null}
              </>
            )}
          </Command.List>
          <div className="flex items-center justify-between border-t border-border bg-muted/30 px-4 py-2 text-[11px] text-muted-foreground">
            <span>Navigate with ↑ ↓ · select with ↵</span>
            <span>L0wkey Command</span>
          </div>
        </Command>
      </DialogContent>
    </Dialog>
  );
}

const itemClass = cn(
  "flex cursor-pointer items-center gap-2.5 rounded-lg px-2.5 py-2 text-[13px] outline-none transition-colors",
  "data-[selected=true]:bg-accent data-[selected=true]:text-accent-foreground",
  "[&_[cmdk-group-heading]]:px-2",
);

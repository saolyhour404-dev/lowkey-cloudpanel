import { Boxes, Database, LockKeyhole, Network } from "lucide-react";
import { Logo } from "@/components/logo";

const FEATURES = [
  { icon: Network, title: "Multi-node infrastructure", text: "Enroll VPS workers over mTLS and schedule workloads across your fleet." },
  { icon: Boxes, title: "Deploy anything", text: "Git, Dockerfiles, Compose, buildpacks, prebuilt images and local uploads." },
  { icon: LockKeyhole, title: "Secure by default", text: "Automatic HTTPS, encrypted secrets, non-root containers and audit trails." },
  { icon: Database, title: "Managed data services", text: "Databases, volumes, verified backups and one-click restores." },
];

export default function AuthLayout({ children }: { children: React.ReactNode }) {
  return (
    <div className="flex min-h-dvh bg-background">
      <aside className="relative hidden w-[44%] max-w-[600px] shrink-0 flex-col justify-between overflow-hidden border-r border-border/70 bg-sidebar p-10 lg:flex xl:p-12">
        <div className="lk-grid-bg pointer-events-none absolute inset-0 opacity-70" aria-hidden="true" />
        <div className="lk-glow pointer-events-none absolute inset-x-0 top-0 h-[420px]" aria-hidden="true" />
        <div className="relative z-10">
          <Logo />
        </div>
        <div className="relative z-10 max-w-md">
          <h2 className="text-[30px] font-semibold leading-[1.15] tracking-[-0.03em]">
            Private cloud control,
            <br />
            <span className="text-primary">without the noise.</span>
          </h2>
          <p className="mt-4 text-[14px] leading-relaxed text-muted-foreground">
            One control plane for every server, application, database and domain you run. Built for administrators who want full ownership of their infrastructure.
          </p>
          <div className="mt-9 grid gap-5">
            {FEATURES.map((f) => (
              <div key={f.title} className="flex gap-3.5">
                <span className="mt-0.5 flex size-8 shrink-0 items-center justify-center rounded-lg border border-border bg-card text-primary shadow-xs">
                  <f.icon className="size-4" />
                </span>
                <div>
                  <div className="text-[13.5px] font-medium">{f.title}</div>
                  <div className="mt-0.5 text-[12.5px] leading-relaxed text-muted-foreground">{f.text}</div>
                </div>
              </div>
            ))}
          </div>
        </div>
        <div className="relative z-10 flex items-center gap-3 text-[11.5px] text-muted-foreground">
          <span className="inline-flex items-center gap-1.5 rounded-md border border-border bg-card/70 px-2 py-1 font-mono">
            <span className="size-1.5 rounded-full bg-success" /> control plane
          </span>
          <span className="inline-flex items-center gap-1.5 rounded-md border border-border bg-card/70 px-2 py-1 font-mono">
            <span className="size-1.5 rounded-full bg-primary" /> mTLS worker agents
          </span>
        </div>
      </aside>
      <main className="flex flex-1 flex-col items-center justify-center px-5 py-10 sm:px-8">
        <div className="w-full max-w-[400px] lk-enter">{children}</div>
        <p className="mt-10 text-center text-[11.5px] text-muted-foreground">
          Authorized administrators only · All actions are recorded in the audit log
        </p>
      </main>
    </div>
  );
}

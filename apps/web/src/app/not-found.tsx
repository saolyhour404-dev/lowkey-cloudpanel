import Link from "next/link";
import { Button } from "@lowkey/ui";
import { LogoMark } from "@/components/logo";

export default function NotFound() {
  return (
    <div className="flex min-h-dvh flex-col items-center justify-center gap-5 bg-background px-6 text-center">
      <LogoMark className="size-11" />
      <div>
        <p className="font-mono text-xs uppercase tracking-[0.2em] text-muted-foreground">Error 404</p>
        <h1 className="mt-2 text-2xl font-semibold tracking-tight">This page could not be found</h1>
        <p className="mt-2 max-w-sm text-sm text-muted-foreground">The resource may have been removed, or the address might be incorrect.</p>
      </div>
      <Button asChild>
        <Link href="/dashboard">Back to dashboard</Link>
      </Button>
    </div>
  );
}

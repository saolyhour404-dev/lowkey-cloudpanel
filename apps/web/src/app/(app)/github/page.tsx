"use client";

import * as React from "react";
import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";
import { CheckCircle2, XCircle } from "lucide-react";
import { Button, Card } from "@lowkey/ui";
import { LoadingState } from "@/components/shared";

function GitHubCallbackContent() {
  const params = useSearchParams();
  const router = useRouter();
  const installed = params.get("installed") === "1";
  const account = params.get("account");
  const error = params.get("error");

  React.useEffect(() => {
    if (installed && !error) {
      const t = setTimeout(() => router.replace("/integrations/github"), 1800);
      return () => clearTimeout(t);
    }
  }, [installed, error, router]);

  if (!installed && !error) {
    return (
      <div className="mx-auto max-w-lg py-16">
        <Card className="p-6 text-center">
          <p className="text-[14px] font-medium">Nothing to show here</p>
          <p className="mt-1 text-[12.5px] text-muted-foreground">This page completes the GitHub App installation flow.</p>
          <Button className="mt-4" asChild>
            <Link href="/integrations/github">Open GitHub integration</Link>
          </Button>
        </Card>
      </div>
    );
  }

  if (!installed && !error) return <LoadingState />;

  return (
    <div className="mx-auto max-w-lg py-16">
      <Card className="p-6 text-center">
        {error ? (
          <>
            <span className="mx-auto flex size-11 items-center justify-center rounded-full bg-destructive/12 text-destructive">
              <XCircle className="size-5" />
            </span>
            <h1 className="mt-3 text-[17px] font-semibold">GitHub installation failed</h1>
            <p className="mt-1.5 break-words text-[13px] text-muted-foreground">{error}</p>
          </>
        ) : (
          <>
            <span className="mx-auto flex size-11 items-center justify-center rounded-full bg-success/12 text-success">
              <CheckCircle2 className="size-5" />
            </span>
            <h1 className="mt-3 text-[17px] font-semibold">GitHub App installed{account ? ` on ${account}` : ""}</h1>
            <p className="mt-1.5 text-[13px] text-muted-foreground">Redirecting you to the integration page…</p>
          </>
        )}
        <Button className="mt-5" asChild>
          <Link href="/integrations/github">Open GitHub integration</Link>
        </Button>
      </Card>
    </div>
  );
}

export default function GitHubCallbackPage() {
  return (
    <React.Suspense fallback={<LoadingState />}>
      <GitHubCallbackContent />
    </React.Suspense>
  );
}

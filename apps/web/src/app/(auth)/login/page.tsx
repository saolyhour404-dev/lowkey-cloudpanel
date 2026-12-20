"use client";

import * as React from "react";
import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useForm } from "react-hook-form";
import { zodResolver } from "@hookform/resolvers/zod";
import { z } from "zod";
import { ArrowRight, KeyRound, ShieldAlert } from "lucide-react";
import { Alert, AlertDescription, AlertTitle, Button, Field, Input, Separator } from "@lowkey/ui";
import { LogoMark } from "@/components/logo";
import { FormError } from "@/components/shared";
import { apiGet, apiPost } from "@/lib/api";
import type { MeResponse } from "@lowkey/types";

const schema = z.object({
  email: z.string().regex(/^[^@\s]+@[^@\s]+\.[^@\s]+$/, "Enter a valid email address."),
  password: z.string().min(1, "Password is required."),
  code: z.string().optional(),
});
type FormValues = z.infer<typeof schema>;

interface LoginResponse {
  requires_2fa: boolean;
  challenge_token?: string;
  admin?: { email: string; name: string };
  csrf_token?: string;
}

function LoginForm() {
  const router = useRouter();
  const params = useSearchParams();
  const qc = useQueryClient();
  const nextPath = params.get("next");
  const safeNext = nextPath && nextPath.startsWith("/") && !nextPath.startsWith("//") ? nextPath : "/dashboard";
  const [challenge, setChallenge] = React.useState<string | null>(null);
  const [formError, setFormError] = React.useState<unknown>(null);

  const setup = useQuery({
    queryKey: ["setup-status"],
    queryFn: () => apiGet<{ needs_setup: boolean; secure_transport: boolean }>("/auth/setup-status", undefined),
    retry: false,
  });

  React.useEffect(() => {
    if (setup.data?.needs_setup) router.replace("/setup");
  }, [setup.data, router]);

  const {
    register,
    handleSubmit,
    setError,
    resetField,
    formState: { errors, isSubmitting },
  } = useForm<FormValues>({ resolver: zodResolver(schema), defaultValues: { email: "", password: "", code: "" } });

  // The API sets the HttpOnly session cookie and the readable lk_csrf cookie
  // through Set-Cookie on the login response, so no client-side cookie writes
  // are needed before navigating to the dashboard.
  const finish = async () => {
    await qc.prefetchQuery({ queryKey: ["me"], queryFn: () => apiGet<MeResponse>("/auth/me"), staleTime: 30_000 });
    router.replace(safeNext);
    router.refresh();
  };

  const onSubmit = async (values: FormValues) => {
    setFormError(null);
    try {
      if (challenge) {
        const code = (values.code ?? "").trim();
        if (!/^\d{6}$/.test(code)) {
          setError("code", { message: "Enter the 6-digit code from your authenticator app." });
          return;
        }
        await apiPost<LoginResponse>("/auth/login/2fa", { challenge_token: challenge, code });
        await finish();
        return;
      }
      const res = await apiPost<LoginResponse>("/auth/login", { email: values.email.trim(), password: values.password });
      if (res.requires_2fa) {
        setChallenge(res.challenge_token ?? "");
        resetField("code");
        resetField("password");
        return;
      }
      await finish();
    } catch (err) {
      setFormError(err);
    }
  };

  const insecure =
    setup.data && !setup.data.secure_transport && typeof window !== "undefined" && !["localhost", "127.0.0.1"].includes(window.location.hostname);

  return (
    <div>
      <div className="mb-8 lg:hidden">
        <LogoMark className="size-10" />
      </div>
      <div className="mb-7">
        <h1 className="text-[24px] font-semibold tracking-[-0.025em]">{challenge ? "Two-factor verification" : "Sign in to your panel"}</h1>
        <p className="mt-1.5 text-[13.5px] text-muted-foreground">
          {challenge ? "Enter the 6-digit code from your authenticator app to finish signing in." : "Use your administrator account to access the control plane."}
        </p>
      </div>

      {insecure ? (
        <Alert variant="warning" className="mb-5">
          <div>
            <AlertTitle>Unencrypted connection</AlertTitle>
            <AlertDescription>
              This panel is being accessed over HTTP. Credentials are not encrypted in transit — use a domain with HTTPS for production access.
            </AlertDescription>
          </div>
        </Alert>
      ) : null}

      {formError ? (
        <div className="mb-5">
          <FormError error={formError} />
        </div>
      ) : null}

      <form onSubmit={handleSubmit(onSubmit)} className="space-y-4" noValidate>
        {!challenge ? (
          <>
            <Field label="Email address" htmlFor="email" error={errors.email?.message}>
              <Input id="email" type="email" autoComplete="username" placeholder="admin@example.com" autoFocus {...register("email")} aria-invalid={!!errors.email} />
            </Field>
            <Field label="Password" htmlFor="password" error={errors.password?.message}>
              <Input id="password" type="password" autoComplete="current-password" placeholder="••••••••••••" {...register("password")} aria-invalid={!!errors.password} />
            </Field>
          </>
        ) : (
          <>
            <div className="flex items-center gap-2.5 rounded-lg border border-border bg-card px-3 py-2.5 text-[13px]">
              <KeyRound className="size-4 text-primary" />
              <span className="truncate text-muted-foreground">{/* keep the email visible for context */}Authenticator code required for your account</span>
            </div>
            <Field label="Authentication code" htmlFor="code" error={errors.code?.message}>
              <Input
                id="code"
                inputMode="numeric"
                autoComplete="one-time-code"
                maxLength={6}
                placeholder="000000"
                autoFocus
                className="text-center font-mono text-lg tracking-[0.5em]"
                {...register("code")}
                aria-invalid={!!errors.code}
              />
            </Field>
          </>
        )}
        <Button type="submit" className="w-full" size="lg" loading={isSubmitting}>
          {challenge ? "Verify & sign in" : "Sign in"}
          {!isSubmitting ? <ArrowRight className="size-4" /> : null}
        </Button>
      </form>

      {challenge ? (
        <button
          type="button"
          className="mt-4 w-full text-center text-[12.5px] text-muted-foreground underline-offset-4 hover:text-foreground hover:underline"
          onClick={() => {
            setChallenge(null);
            setFormError(null);
          }}
        >
          Use a different account
        </button>
      ) : null}

      <Separator className="my-7" />
      <div className="flex items-center gap-2 text-[12px] text-muted-foreground">
        <ShieldAlert className="size-3.5 shrink-0" />
        <span>
          No public sign-up. New administrators are invited from <Link href="/settings" className="underline-offset-2 hover:text-foreground hover:underline">System Settings</Link>.
        </span>
      </div>
    </div>
  );
}

export default function LoginPage() {
  return (
    <React.Suspense fallback={<div className="text-sm text-muted-foreground">Loading…</div>}>
      <LoginForm />
    </React.Suspense>
  );
}

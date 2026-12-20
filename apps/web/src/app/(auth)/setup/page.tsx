"use client";

import * as React from "react";
import { useRouter } from "next/navigation";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useForm } from "react-hook-form";
import { zodResolver } from "@hookform/resolvers/zod";
import { z } from "zod";
import { ArrowRight, CheckCircle2, ShieldCheck } from "lucide-react";
import { Button, Field, Input } from "@lowkey/ui";
import { LogoMark } from "@/components/logo";
import { FormError } from "@/components/shared";
import { apiGet, apiPost } from "@/lib/api";
import type { MeResponse } from "@lowkey/types";

const schema = z
  .object({
    name: z.string().trim().min(1, "Your name is required.").max(100, "Name is too long."),
    email: z.string().regex(/^[^@\s]+@[^@\s]+\.[^@\s]+$/, "Enter a valid email address."),
    password: z.string().min(12, "Use at least 12 characters."),
    confirm: z.string(),
  })
  .refine((v) => v.password === v.confirm, { path: ["confirm"], message: "Passwords do not match." });
type FormValues = z.infer<typeof schema>;

function passwordScore(pw: string): { score: number; label: string } {
  let score = 0;
  if (pw.length >= 12) score++;
  if (pw.length >= 16) score++;
  if (/[A-Z]/.test(pw) && /[a-z]/.test(pw)) score++;
  if (/\d/.test(pw)) score++;
  if (/[^A-Za-z0-9]/.test(pw)) score++;
  const labels = ["Too short", "Weak", "Fair", "Good", "Strong", "Excellent"];
  return { score: Math.min(score, 5), label: labels[Math.min(score, 5)] };
}

export default function SetupPage() {
  const router = useRouter();
  const qc = useQueryClient();
  const [formError, setFormError] = React.useState<unknown>(null);

  const setup = useQuery({
    queryKey: ["setup-status"],
    queryFn: () => apiGet<{ needs_setup: boolean; secure_transport: boolean }>("/auth/setup-status"),
    retry: false,
  });

  React.useEffect(() => {
    if (setup.data && !setup.data.needs_setup) router.replace("/login");
  }, [setup.data, router]);

  const {
    register,
    handleSubmit,
    watch,
    formState: { errors, isSubmitting },
  } = useForm<FormValues>({ resolver: zodResolver(schema), defaultValues: { name: "", email: "", password: "", confirm: "" } });
  const pw = watch("password");
  const strength = passwordScore(pw ?? "");

  const onSubmit = async (values: FormValues) => {
    setFormError(null);
    try {
      const res = await apiPost<{ admin: { email: string }; csrf_token: string }>("/auth/setup", {
        name: values.name.trim(),
        email: values.email.trim().toLowerCase(),
        password: values.password,
      });
      if (res.csrf_token) document.cookie = `lk_csrf=${encodeURIComponent(res.csrf_token)}; path=/; SameSite=Lax`;
      await qc.prefetchQuery({ queryKey: ["me"], queryFn: () => apiGet<MeResponse>("/auth/me"), staleTime: 30_000 });
      router.replace("/dashboard");
      router.refresh();
    } catch (err) {
      setFormError(err);
    }
  };

  return (
    <div>
      <div className="mb-8 lg:hidden">
        <LogoMark className="size-10" />
      </div>
      <div className="mb-7">
        <div className="mb-3 inline-flex items-center gap-1.5 rounded-md border border-primary/25 bg-primary/10 px-2 py-1 text-[11px] font-medium text-primary">
          <ShieldCheck className="size-3.5" /> First-time setup
        </div>
        <h1 className="text-[24px] font-semibold tracking-[-0.025em]">Create your owner account</h1>
        <p className="mt-1.5 text-[13.5px] leading-relaxed text-muted-foreground">
          This one-time step creates the platform owner. It is permanently disabled once an administrator exists.
        </p>
      </div>

      {formError ? (
        <div className="mb-5">
          <FormError error={formError} />
        </div>
      ) : null}

      <form onSubmit={handleSubmit(onSubmit)} className="space-y-4" noValidate>
        <Field label="Full name" htmlFor="name" error={errors.name?.message}>
          <Input id="name" autoComplete="name" placeholder="Alex Administrator" autoFocus {...register("name")} aria-invalid={!!errors.name} />
        </Field>
        <Field label="Email address" htmlFor="email" error={errors.email?.message}>
          <Input id="email" type="email" autoComplete="username" placeholder="admin@example.com" {...register("email")} aria-invalid={!!errors.email} />
        </Field>
        <Field
          label="Password"
          htmlFor="password"
          error={errors.password?.message}
          hint={
            <span className="flex items-center justify-between gap-2">
              <span>At least 12 characters. Use a unique passphrase.</span>
              {pw ? (
                <span className="flex items-center gap-1.5">
                  <span className="flex gap-0.5">
                    {[1, 2, 3, 4, 5].map((i) => (
                      <span key={i} className={`h-1 w-4 rounded-full ${i <= strength.score ? (strength.score >= 4 ? "bg-success" : strength.score >= 3 ? "bg-warning" : "bg-destructive") : "bg-muted"}`} />
                    ))}
                  </span>
                  {strength.label}
                </span>
              ) : null}
            </span>
          }
        >
          <Input id="password" type="password" autoComplete="new-password" placeholder="••••••••••••••" {...register("password")} aria-invalid={!!errors.password} />
        </Field>
        <Field label="Confirm password" htmlFor="confirm" error={errors.confirm?.message}>
          <Input id="confirm" type="password" autoComplete="new-password" placeholder="••••••••••••••" {...register("confirm")} aria-invalid={!!errors.confirm} />
        </Field>
        <Button type="submit" className="w-full" size="lg" loading={isSubmitting}>
          Create owner account {!isSubmitting ? <ArrowRight className="size-4" /> : null}
        </Button>
      </form>

      <div className="mt-7 flex items-start gap-2.5 rounded-lg border border-border bg-card/60 p-3 text-[12px] leading-relaxed text-muted-foreground">
        <CheckCircle2 className="mt-0.5 size-3.5 shrink-0 text-success" />
        <span>You can enable two-factor authentication and create additional administrators with limited roles after signing in.</span>
      </div>
    </div>
  );
}

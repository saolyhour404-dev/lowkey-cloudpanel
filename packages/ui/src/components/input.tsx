import * as React from "react";
import { cn } from "../lib/utils";

export const Input = React.forwardRef<HTMLInputElement, React.InputHTMLAttributes<HTMLInputElement>>(({ className, type, ...props }, ref) => (
  <input
    type={type}
    ref={ref}
    className={cn(
      "flex h-9 w-full rounded-lg border border-input bg-background/60 px-3 py-1.5 text-sm shadow-xs transition-colors duration-150",
      "placeholder:text-muted-foreground/70 file:border-0 file:bg-transparent file:text-sm file:font-medium file:text-foreground",
      "focus-visible:border-primary/60 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/25",
      "disabled:cursor-not-allowed disabled:opacity-50 aria-[invalid=true]:border-destructive/70",
      className,
    )}
    {...props}
  />
));
Input.displayName = "Input";

export const Textarea = React.forwardRef<HTMLTextAreaElement, React.TextareaHTMLAttributes<HTMLTextAreaElement>>(({ className, ...props }, ref) => (
  <textarea
    ref={ref}
    className={cn(
      "flex min-h-[84px] w-full rounded-lg border border-input bg-background/60 px-3 py-2 text-sm shadow-xs transition-colors duration-150",
      "placeholder:text-muted-foreground/70 focus-visible:border-primary/60 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/25",
      "disabled:cursor-not-allowed disabled:opacity-50 aria-[invalid=true]:border-destructive/70",
      className,
    )}
    {...props}
  />
));
Textarea.displayName = "Textarea";

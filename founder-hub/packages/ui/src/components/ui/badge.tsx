import { cva, type VariantProps } from "class-variance-authority";
import * as React from "react";

import { cn } from "@anlg/utils";

const badgeVariants = cva(
  "focus:outline-ring inline-flex items-center rounded-full border px-2 py-0.5 text-[length:var(--text-label,0.6875rem)] leading-[var(--text-label--line-height,0.75rem)] font-medium transition-colors focus:outline-2 focus:outline-offset-2",
  {
    variants: {
      variant: {
        default: "bg-foreground/6 text-foreground border-transparent",
        secondary: "bg-foreground/6 text-foreground border-transparent",
        destructive: "bg-destructive/8 text-destructive border-transparent",
        outline: "border-border text-foreground",
        success: "bg-success/8 text-success border-transparent",
      },
      size: {
        default: "px-2 py-0.5 text-[length:var(--text-label,0.6875rem)]",
        sm: "px-1.5 py-0.5 text-[length:var(--text-label,0.6875rem)]",
        lg: "px-2.5 py-1 text-xs",
      },
      disabled: {
        true: "pointer-events-none cursor-not-allowed opacity-50",
        false: "",
      },
    },
    defaultVariants: {
      variant: "default",
      size: "default",
      disabled: false,
    },
  },
);

export interface BadgeProps
  extends
    React.HTMLAttributes<HTMLDivElement>,
    React.RefAttributes<HTMLDivElement>,
    VariantProps<typeof badgeVariants> {
  label?: string;
}

function Badge({
  className,
  variant,
  size,
  disabled,
  label,
  children,
  ref,
  ...props
}: BadgeProps) {
  return (
    <div
      data-slot="badge"
      data-variant={variant ?? "default"}
      className={cn([badgeVariants({ variant, size, disabled }), className])}
      aria-label={label}
      role="status"
      {...props}
      ref={ref}
    >
      {children}
    </div>
  );
}

export { Badge, badgeVariants };

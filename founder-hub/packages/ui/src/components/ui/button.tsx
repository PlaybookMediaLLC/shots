import { Slot } from "@radix-ui/react-slot";
import { cva, type VariantProps } from "class-variance-authority";
import * as React from "react";

import { cn } from "@anlg/utils";

const buttonVariants = cva(
  "focus-visible:outline-ring inline-flex cursor-pointer items-center justify-center gap-2 rounded-[var(--platform-control-radius,6px)] border text-[length:var(--text-ui,0.8125rem)] leading-[var(--text-ui--line-height,1rem)] font-medium whitespace-nowrap shadow-none transition-[background-color,border-color,color,box-shadow] duration-[var(--platform-duration,160ms)] ease-[var(--platform-ease,cubic-bezier(0.2,0,0,1))] focus-visible:outline-2 focus-visible:outline-offset-2 disabled:pointer-events-none disabled:cursor-not-allowed disabled:opacity-50 [&_svg]:pointer-events-none [&_svg]:shrink-0",
  {
    variants: {
      variant: {
        default:
          "bg-foreground text-background hover:bg-foreground/85 border-transparent",
        destructive:
          "text-destructive hover:bg-destructive/8 border-transparent bg-transparent",
        outline:
          "border-border text-foreground hover:border-foreground/30 hover:bg-foreground/4 bg-transparent",
        secondary:
          "border-border text-foreground hover:border-foreground/30 hover:bg-foreground/4 bg-transparent",
        ghost:
          "hover:bg-accent hover:text-accent-foreground border-transparent",
        link: "text-primary border-transparent underline-offset-4 hover:underline",
      },
      size: {
        default: "h-8 px-3",
        sm: "h-7 px-2.5 text-xs",
        lg: "h-9 px-4",
        icon: "size-8",
      },
    },
    defaultVariants: {
      variant: "default",
      size: "default",
    },
  },
);

export interface ButtonProps
  extends
    React.ButtonHTMLAttributes<HTMLButtonElement>,
    VariantProps<typeof buttonVariants> {
  asChild?: boolean;
  smoothCorners?: boolean;
}

const Button = React.forwardRef<HTMLButtonElement, ButtonProps>(
  (
    {
      className,
      variant,
      size,
      asChild = false,
      smoothCorners: _smoothCorners,
      ...props
    },
    ref,
  ) => {
    const Comp = asChild ? Slot : "button";
    return (
      <Comp
        data-slot="button"
        data-variant={variant ?? "default"}
        data-size={size ?? "default"}
        className={cn([buttonVariants({ variant, size, className })])}
        {...props}
        ref={ref}
      />
    );
  },
);
Button.displayName = "Button";

export { Button, buttonVariants };

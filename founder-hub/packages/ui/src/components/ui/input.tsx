import * as React from "react";

import { cn } from "@anlg/utils";

const Input = React.forwardRef<HTMLInputElement, React.ComponentProps<"input">>(
  ({ className, type, ...props }, ref) => {
    return (
      <input
        data-slot="input"
        type={type}
        className={cn(
          "border-input bg-card file:text-foreground placeholder:text-muted-foreground enabled:hover:border-foreground/25 focus-visible:border-ring focus-visible:ring-ring/20 disabled:bg-muted aria-[invalid=true]:border-destructive aria-[invalid=true]:focus-visible:ring-destructive/20 flex h-8 w-full rounded-[var(--platform-control-radius,6px)] border px-3 py-1 text-[length:var(--text-ui,0.8125rem)] leading-[var(--text-ui--line-height,1rem)] shadow-none transition-[border-color,box-shadow,background-color] duration-[var(--platform-duration,160ms)] ease-[var(--platform-ease,cubic-bezier(0.2,0,0,1))] file:border-0 file:bg-transparent file:text-sm file:font-medium focus-visible:ring-[3px] focus-visible:outline-none disabled:cursor-not-allowed disabled:opacity-50",
          className,
        )}
        ref={ref}
        {...props}
      />
    );
  },
);
Input.displayName = "Input";

export { Input };

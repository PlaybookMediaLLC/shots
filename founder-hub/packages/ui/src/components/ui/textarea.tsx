import * as React from "react";

import { cn } from "@anlg/utils";

const Textarea = React.forwardRef<
  HTMLTextAreaElement,
  React.ComponentProps<"textarea">
>(({ className, ...props }, ref) => {
  return (
    <textarea
      data-slot="textarea"
      className={cn([
        "border-input bg-card placeholder:text-muted-foreground enabled:hover:border-foreground/25 focus-visible:border-foreground/50 focus-visible:ring-foreground/20 disabled:bg-muted aria-[invalid=true]:border-destructive aria-[invalid=true]:focus-visible:ring-destructive/20 flex min-h-[60px] w-full rounded-[var(--platform-control-radius,6px)] border px-3 py-2 text-[length:var(--text-ui,0.8125rem)] leading-[var(--text-ui--line-height,1rem)] shadow-none transition-[border-color,box-shadow,background-color] duration-[var(--platform-duration,160ms)] ease-[var(--platform-ease,cubic-bezier(0.2,0,0,1))] focus-visible:ring-[3px] focus-visible:outline-none disabled:cursor-not-allowed disabled:opacity-50",
        className,
      ])}
      ref={ref}
      {...props}
    />
  );
});
Textarea.displayName = "Textarea";

export { Textarea };

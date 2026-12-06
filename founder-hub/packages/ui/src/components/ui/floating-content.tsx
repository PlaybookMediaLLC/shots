import type { ComponentProps } from "react";

import { cn } from "@anlg/utils";

// Nested radii stay concentric: outer = inner + padding, aligned to Shots' 12px popover and 6px menu items.
export const APP_FLOATING_CHROME_RADIUS_PX = 12;
export const APP_FLOATING_CHROME_PADDING_PX = 4;
export const APP_FLOATING_PANEL_RADIUS_PX =
  APP_FLOATING_CHROME_RADIUS_PX - APP_FLOATING_CHROME_PADDING_PX;
export const APP_FLOATING_PANEL_PADDING_PX = 4;
export const APP_FLOATING_ITEM_RADIUS_PX = 6;
export const FLOATING_MENU_RADIUS_PX = 12;
export const FLOATING_MENU_PADDING_PX = 4;
export const FLOATING_MENU_ITEM_RADIUS_PX = 6;

export const appFloatingContentClassName =
  "bg-popover text-popover-foreground border-border shadow-popover overflow-hidden rounded-[12px] border p-1";

export const appFloatingMenuPanelClassName = "overflow-hidden p-1";
export const appFloatingItemClassName = "rounded-[6px]";

export type FloatingContentVariant = "default" | "app";

export function AppFloatingPanel({
  className,
  ref,
  ...props
}: ComponentProps<"div">) {
  return (
    <div
      className={cn([
        "bg-popover text-popover-foreground border-border rounded-[8px] border",
        className,
      ])}
      {...props}
      ref={ref}
    />
  );
}

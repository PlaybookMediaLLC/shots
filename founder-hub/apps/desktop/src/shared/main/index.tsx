import { cn } from "@anlg/utils";

export { MainShellBodyFrame } from "./body-frame";
export { MainChatPanels } from "./chat-panels";
export { MainShellScaffold } from "./shell-scaffold";

export function StandardContentWrapper({
  children,
  floatingButton,
  noBorder = false,
}: {
  children: React.ReactNode;
  floatingButton?: React.ReactNode;
  noBorder?: boolean;
}) {
  return (
    <div
      data-chat-floating-anchor
      data-workspace-surface
      className={cn([
        "bg-card @container relative flex h-full min-h-0 w-full min-w-0 flex-1 flex-col overflow-hidden",
        !noBorder && "border-border rounded-2xl border shadow-2xs",
      ])}
    >
      {children}
      {floatingButton}
    </div>
  );
}

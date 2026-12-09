import { cn } from "@anlg/utils";

export function BrandLoadingView({ detail }: { detail?: string }) {
  return (
    <div
      role="status"
      aria-label="Loading"
      data-tauri-drag-region
      className={cn([
        "bg-background flex h-screen w-screen items-center justify-center",
      ])}
    >
      <div className="flex flex-col items-center">
        <div
          className={cn([
            "relative size-16 overflow-hidden rounded-2xl",
            "drop-shadow-[0_10px_24px_rgba(0,0,0,0.10)]",
            "dark:drop-shadow-[0_12px_28px_rgba(0,0,0,0.45)]",
          ])}
        >
          <img
            src="/assets/shots-icon.png"
            alt=""
            className="size-full animate-pulse object-contain opacity-90 motion-reduce:animate-none"
          />
        </div>
        {detail ? (
          <p className="text-muted-foreground mt-5 max-w-64 text-center text-xs">
            {detail}
          </p>
        ) : null}
      </div>
    </div>
  );
}

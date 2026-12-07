import { SyncProvider } from "~/calendar/components/context";

export function MainShellScaffold({ children }: { children: React.ReactNode }) {
  return (
    <SyncProvider>
      <div
        data-platform-shell
        className="bg-background text-foreground flex h-full min-h-0 flex-col overflow-hidden"
        data-testid="main-app-shell"
      >
        {children}
      </div>
    </SyncProvider>
  );
}

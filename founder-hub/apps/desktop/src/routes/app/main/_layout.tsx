import { createFileRoute, Outlet } from "@tanstack/react-router";

import { ShotsAuthGate } from "~/auth";
import { ClassicMainLayout } from "~/main/layout";
import { useClassicMainLifecycle } from "~/main/lifecycle";

export const Route = createFileRoute("/app/main/_layout")({
  component: MainLayoutRouteComponent,
});

export function MainLayoutRouteComponent() {
  return (
    <ShotsAuthGate>
      <AuthenticatedMainLayout />
    </ShotsAuthGate>
  );
}

function AuthenticatedMainLayout() {
  useClassicMainLifecycle();

  return (
    <ClassicMainLayout>
      <Outlet />
    </ClassicMainLayout>
  );
}

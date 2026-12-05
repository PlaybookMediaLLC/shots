import { createFileRoute } from "@tanstack/react-router";

import { ShotsAuthGate } from "~/auth";
import { ComposerScreen, dismissComposer } from "~/composer";
import { ClassicMainLayout } from "~/main/layout";

export const Route = createFileRoute("/app/composer")({
  component: ComposerRouteComponent,
});

export function ComposerRouteComponent() {
  return (
    <ShotsAuthGate compact onDismiss={() => void dismissComposer()}>
      <ClassicMainLayout includeServices={false}>
        <ComposerScreen />
      </ClassicMainLayout>
    </ShotsAuthGate>
  );
}

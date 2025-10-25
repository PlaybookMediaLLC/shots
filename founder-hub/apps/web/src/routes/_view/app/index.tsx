import { createFileRoute } from "@tanstack/react-router";

export const Route = createFileRoute("/_view/app/")({
  component: Component,
});

function Component() {
  return <div>Hello "/_view/app/"!</div>;
}

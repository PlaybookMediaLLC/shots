import { createFileRoute, redirect } from "@tanstack/react-router";
import { z } from "zod";

import { signOutFn } from "@/functions/auth";
import { sanitizeInternalReturnPath } from "@/lib/auth-redirect";
import { resetPrivateRouteAnalyticsIdentity } from "@/lib/private-route-analytics";

const validateSearch = z.object({
  redirect: z.string().optional(),
});

export const Route = createFileRoute("/_view/callback/signout")({
  validateSearch,
  head: () => ({
    meta: [{ name: "robots", content: "noindex, nofollow" }],
  }),
  beforeLoad: async ({ search }) => {
    await signOutFn();
    resetPrivateRouteAnalyticsIdentity();
    const safeRedirect = search.redirect
      ? sanitizeInternalReturnPath(search.redirect)
      : "/";
    throw redirect({ to: safeRedirect });
  },
});

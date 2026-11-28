import { useQuery } from "@tanstack/react-query";

import type { AvailableShareWorkspace } from "./source";

import { useAuth } from "~/auth";
import {
  getWorkspacePolicy,
  intersectAllowedShareScopes,
  requireTeamContext,
  type WorkspacePolicy,
} from "~/settings/team/client";

const DEFAULT_SCOPES: WorkspacePolicy["allowedShareScopes"] = [
  "restricted",
  "workspace",
  "link",
  "public",
];

export function useWorkspaceShareScopes(
  workspaces: AvailableShareWorkspace[],
): WorkspacePolicy["allowedShareScopes"] {
  const auth = useAuth();
  const userId = auth.session?.user.id ?? null;
  const workspaceIds = workspaces.map((workspace) => workspace.id).join(",");
  // eslint-disable-next-line @tanstack/query/exhaustive-deps -- userId and workspaceIds identify the policy scope; auth supplies credentials.
  const { data = DEFAULT_SCOPES } = useQuery({
    queryKey: ["workspace-share-scopes", userId, workspaceIds],
    enabled: Boolean(userId && auth.cloudClient && workspaces.length > 0),
    retry: false,
    queryFn: async () => {
      const context = requireTeamContext(auth);
      const policies = await Promise.all(
        workspaces.map((workspace) =>
          getWorkspacePolicy(context, workspace.id).catch(() => ({
            allowedShareScopes: DEFAULT_SCOPES,
          })),
        ),
      );
      return intersectAllowedShareScopes(policies);
    },
  });
  return data;
}

import type { ReactNode } from "react";

export type PluginStateValue = string | number | boolean | null;

export type PluginCleanup = () => void | Promise<void>;
export type PluginEventUnlisten = () => void | Promise<void>;
export type PluginEventRef = PluginEventUnlisten | Promise<PluginEventUnlisten>;

export type PluginPermission =
  | "views:register"
  | "templates:register"
  | "exports:register"
  | "sessions:read";

export type PluginManifest = {
  id: string;
  name: string;
  version: string;
  description?: string;
  permissions?: PluginPermission[];
};

export type CaptureSessionSummary = {
  sessionId: string;
  title: string;
  workspaceId?: string | null;
  startedAt?: string | null;
  endedAt?: string | null;
  markdown: string;
};

export type PluginTemplateSection = {
  title: string;
  description?: string;
};

export type PluginTemplateDefinition = {
  id: string;
  title: string;
  description?: string;
  category?: string;
  sections: PluginTemplateSection[];
};

export type PluginExportTarget = {
  id: string;
  label: string;
  description?: string;
  exportSession: (session: CaptureSessionSummary) => void | Promise<void>;
};

export type PluginContext<TEvents = unknown> = {
  registerView: (viewId: string, factory: () => ReactNode) => void;
  registerTemplate?: (template: PluginTemplateDefinition) => void;
  registerExportTarget?: (target: PluginExportTarget) => void;
  openTab: (
    extensionId?: string,
    state?: Partial<Record<string, PluginStateValue>>,
  ) => void;
  events: TEvents;
  registerEvent: (eventRef: PluginEventRef) => void;
  registerCleanup: (cleanup: PluginCleanup) => void;
};

export type PluginModule<TEvents = unknown> = {
  id: string;
  manifest?: PluginManifest;
  onload: (ctx: PluginContext<TEvents>) => void | Promise<void>;
  onSessionCaptured?: (session: CaptureSessionSummary) => void | Promise<void>;
  onunload?: () => void | Promise<void>;
};

/** Helper that validates plugin metadata at definition time and preserves full type inference. */
export function definePlugin<TEvents = unknown>(
  plugin: PluginModule<TEvents>,
): PluginModule<TEvents> {
  if (!plugin.id || !plugin.id.trim()) {
    throw new Error("Shots Founder Hub plugin id must be non-empty");
  }
  return plugin;
}

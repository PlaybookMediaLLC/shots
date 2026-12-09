import type {
  CaptureSessionSummary,
  PluginCleanup,
  PluginContext,
  PluginEventRef,
  PluginExportTarget,
  PluginModule,
  PluginStateValue,
  PluginTemplateDefinition,
} from "@shots/plugin-sdk";
import type { ReactNode } from "react";

export type PluginHostOptions<TEvents = unknown> = {
  events: TEvents;
  openTab: (
    extensionId?: string,
    state?: Partial<Record<string, PluginStateValue>>,
  ) => void;
  /** Per-plugin timeout for `onSessionCaptured` hooks (defaults to 5000 ms). */
  hookTimeoutMs?: number;
};

type LoadedPlugin<TEvents> = {
  module: PluginModule<TEvents>;
  views: Set<string>;
  templates: Set<string>;
  exports: Set<string>;
  cleanups: PluginCleanup[];
  eventRefs: PluginEventRef[];
  disposed: boolean;
};

const DEFAULT_HOOK_TIMEOUT_MS = 5_000;

/**
 * Runtime plugin host for Shots Founder Hub Desktop.
 * Loads `@shots/plugin-sdk` modules, scopes views/templates/export targets per
 * plugin ID, isolates hook exceptions and stalls, and runs registered cleanups on unload.
 */
export class DesktopPluginHost<TEvents = unknown> {
  private readonly loaded = new Map<string, LoadedPlugin<TEvents>>();
  private readonly views = new Map<string, () => ReactNode>();
  private readonly templates = new Map<string, PluginTemplateDefinition>();
  private readonly exportTargets = new Map<string, PluginExportTarget>();
  private readonly options: PluginHostOptions<TEvents>;

  constructor(options: PluginHostOptions<TEvents>) {
    this.options = options;
  }

  async register(module: PluginModule<TEvents>): Promise<void> {
    if (!module.id || !module.id.trim()) {
      throw new Error("Plugin id must be non-empty");
    }
    if (this.loaded.has(module.id)) {
      await this.unregister(module.id);
    }

    const record: LoadedPlugin<TEvents> = {
      module,
      views: new Set(),
      templates: new Set(),
      exports: new Set(),
      cleanups: [],
      eventRefs: [],
      disposed: false,
    };

    const ctx: PluginContext<TEvents> = {
      events: this.options.events,
      openTab: this.options.openTab,
      registerView: (viewId, factory) => {
        if (record.disposed) return;
        const key = `${module.id}:${viewId}`;
        record.views.add(key);
        this.views.set(key, factory);
      },
      registerTemplate: (template) => {
        if (record.disposed) return;
        const key = `${module.id}:${template.id}`;
        record.templates.add(key);
        this.templates.set(key, template);
      },
      registerExportTarget: (target) => {
        if (record.disposed) return;
        const key = `${module.id}:${target.id}`;
        record.exports.add(key);
        this.exportTargets.set(key, target);
      },
      registerEvent: (eventRef) => {
        if (record.disposed) {
          void Promise.resolve(eventRef)
            .then((unlisten) => unlisten())
            .catch(() => {});
          return;
        }
        record.eventRefs.push(eventRef);
      },
      registerCleanup: (cleanup) => {
        if (record.disposed) {
          void Promise.resolve()
            .then(() => cleanup())
            .catch(() => {});
          return;
        }
        record.cleanups.push(cleanup);
      },
    };

    this.loaded.set(module.id, record);
    try {
      await module.onload(ctx);
    } catch (error) {
      if (this.loaded.get(module.id) === record) {
        await this.unregister(module.id);
      } else {
        await this.disposeRecord(record);
      }
      throw error;
    }
  }

  async unregister(pluginId: string): Promise<void> {
    const record = this.loaded.get(pluginId);
    if (!record) return;
    this.loaded.delete(pluginId);
    await this.disposeRecord(record);
  }

  private async disposeRecord(record: LoadedPlugin<TEvents>): Promise<void> {
    if (record.disposed) return;
    record.disposed = true;

    for (const key of record.views) this.views.delete(key);
    for (const key of record.templates) this.templates.delete(key);
    for (const key of record.exports) this.exportTargets.delete(key);

    for (const ref of record.eventRefs) {
      try {
        const unlisten = await ref;
        await unlisten();
      } catch {
        // Isolate plugin teardown errors.
      }
    }
    for (const cleanup of record.cleanups) {
      try {
        await cleanup();
      } catch {
        // Isolate plugin teardown errors.
      }
    }
    try {
      await record.module.onunload?.();
    } catch {
      // Isolate plugin teardown errors.
    }
  }

  async notifySessionCaptured(
    session: CaptureSessionSummary,
  ): Promise<Array<{ pluginId: string; error: unknown }>> {
    const timeoutMs = this.options.hookTimeoutMs ?? DEFAULT_HOOK_TIMEOUT_MS;
    const targets = [...this.loaded.entries()].filter(
      ([, record]) =>
        !record.disposed &&
        typeof record.module.onSessionCaptured === "function",
    );
    const settled = await Promise.allSettled(
      targets.map(async ([pluginId, record]) => {
        let timer: ReturnType<typeof setTimeout> | undefined;
        try {
          await Promise.race([
            Promise.resolve().then(() =>
              record.module.onSessionCaptured?.(session),
            ),
            new Promise<never>((_, reject) => {
              timer = setTimeout(
                () =>
                  reject(
                    new Error(
                      `Plugin "${pluginId}" onSessionCaptured timed out after ${timeoutMs}ms`,
                    ),
                  ),
                timeoutMs,
              );
            }),
          ]);
        } finally {
          if (timer !== undefined) clearTimeout(timer);
        }
      }),
    );

    const failures: Array<{ pluginId: string; error: unknown }> = [];
    settled.forEach((result, index) => {
      if (result.status === "rejected") {
        const entry = targets[index];
        if (entry) {
          failures.push({ pluginId: entry[0], error: result.reason });
        }
      }
    });
    return failures;
  }

  listTemplates(): PluginTemplateDefinition[] {
    return [...this.templates.values()];
  }

  listExportTargets(): PluginExportTarget[] {
    return [...this.exportTargets.values()];
  }

  getView(pluginId: string, viewId: string): (() => ReactNode) | undefined {
    return this.views.get(`${pluginId}:${viewId}`);
  }
}

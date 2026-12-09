import { definePlugin, type PluginContext } from "@shots/plugin-sdk";
import { describe, expect, it, vi } from "vitest";

import { DesktopPluginHost } from "./host";

describe("DesktopPluginHost (@shots/plugin-sdk)", () => {
  it("registers views, templates, export targets and cleans them up on unregister", async () => {
    const cleanup = vi.fn();
    const unlisten = vi.fn();
    const onunload = vi.fn();
    const captured: string[] = [];

    const host = new DesktopPluginHost({
      events: {},
      openTab: vi.fn(),
    });

    await host.register(
      definePlugin({
        id: "acme.release",
        onload(ctx) {
          ctx.registerView("panel", () => null);
          ctx.registerTemplate?.({
            id: "launch-brief",
            title: "Launch Brief",
            sections: [{ title: "Highlights" }],
          });
          ctx.registerExportTarget?.({
            id: "webhook",
            label: "Send to Webhook",
            exportSession: () => {},
          });
          ctx.registerEvent(Promise.resolve(unlisten));
          ctx.registerCleanup(cleanup);
        },
        onSessionCaptured(session) {
          captured.push(session.sessionId);
        },
        onunload,
      }),
    );

    expect(host.getView("acme.release", "panel")).toBeTypeOf("function");
    expect(host.listTemplates()).toHaveLength(1);
    expect(host.listExportTargets()).toHaveLength(1);

    const failures = await host.notifySessionCaptured({
      sessionId: "sess-1",
      title: "Release Sync",
      markdown: "# Notes",
    });
    expect(failures).toHaveLength(0);
    expect(captured).toEqual(["sess-1"]);

    await host.unregister("acme.release");
    expect(host.getView("acme.release", "panel")).toBeUndefined();
    expect(host.listTemplates()).toHaveLength(0);
    expect(host.listExportTargets()).toHaveLength(0);
    expect(unlisten).toHaveBeenCalledOnce();
    expect(cleanup).toHaveBeenCalledOnce();
    expect(onunload).toHaveBeenCalledOnce();
  });

  it("isolates failing onSessionCaptured hooks across loaded plugins", async () => {
    const seen: string[] = [];
    const host = new DesktopPluginHost({ events: {}, openTab: vi.fn() });

    await host.register(
      definePlugin({
        id: "broken",
        onload() {},
        onSessionCaptured() {
          throw new Error("boom");
        },
      }),
    );
    await host.register(
      definePlugin({
        id: "healthy",
        onload() {},
        onSessionCaptured(session) {
          seen.push(session.title);
        },
      }),
    );

    const failures = await host.notifySessionCaptured({
      sessionId: "sess-2",
      title: "Weekly Standup",
      markdown: "hello",
    });
    expect(failures).toHaveLength(1);
    expect(failures[0]?.pluginId).toBe("broken");
    expect(seen).toEqual(["Weekly Standup"]);
  });

  it("ignores late registrations after unregister and bounds stalling hooks", async () => {
    const ctxRef: { current: PluginContext | null } = { current: null };
    const lateCleanup = vi.fn();
    const seen: string[] = [];

    const host = new DesktopPluginHost({
      events: {},
      openTab: vi.fn(),
      hookTimeoutMs: 40,
    });

    await host.register(
      definePlugin({
        id: "late",
        onload(ctx) {
          ctxRef.current = ctx;
        },
      }),
    );
    await host.unregister("late");

    ctxRef.current?.registerView("ghost", () => null);
    ctxRef.current?.registerTemplate?.({
      id: "ghost-tpl",
      title: "Ghost",
      sections: [],
    });
    ctxRef.current?.registerCleanup(lateCleanup);
    expect(host.getView("late", "ghost")).toBeUndefined();
    expect(host.listTemplates()).toHaveLength(0);
    await Promise.resolve();
    expect(lateCleanup).toHaveBeenCalledOnce();

    await host.register(
      definePlugin({
        id: "stalled",
        onload() {},
        onSessionCaptured: () => new Promise(() => {}),
      }),
    );
    await host.register(
      definePlugin({
        id: "fast",
        onload() {},
        onSessionCaptured(session) {
          seen.push(session.sessionId);
        },
      }),
    );

    const failures = await host.notifySessionCaptured({
      sessionId: "sess-3",
      title: "Demo",
      markdown: "notes",
    });
    expect(failures).toHaveLength(1);
    expect(failures[0]?.pluginId).toBe("stalled");
    expect(seen).toEqual(["sess-3"]);
  });
});

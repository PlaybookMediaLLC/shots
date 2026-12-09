import type { PluginEventRef, PluginModule } from "@shots/plugin-sdk";
import type * as React from "react";

type SessionLifecyclePayload = {
  type: string;
  session_id: string | null;
};

type PluginEvents = {
  tauri: {
    listener: {
      captureLifecycleEvent: {
        listen: (
          handler: (event: { payload: SessionLifecyclePayload }) => void,
        ) => PluginEventRef;
      };
    };
  };
};

declare global {
  interface Window {
    __char_react?: typeof React;
    __char_plugins?: {
      register: (plugin: PluginModule<PluginEvents>) => void;
    };
  }
}

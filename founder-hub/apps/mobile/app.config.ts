import type { ConfigContext, ExpoConfig } from "expo/config";

import releaseVersion from "./release-version.json" with { type: "json" };

type AppVariant = "dev" | "staging" | "stable";

const APPLE_DEVELOPMENT_TEAM = "T44K9669GA";

const variants = {
  dev: {
    name: "Shots Founder Hub Dev",
    icon: "./assets/images/icon-dev.png",
    iconBackgroundColor: "#0A0A0A",
    scheme: "anarlog-dev",
    bundleIdentifier: "com.playbookinteractivemediallc.app.dev",
  },
  staging: {
    name: "Shots Founder Hub Staging",
    icon: "./assets/images/icon-staging.png",
    iconBackgroundColor: "#0A0A0A",
    scheme: "anarlog-staging",
    bundleIdentifier: "com.playbookinteractivemediallc.app.staging",
  },
  stable: {
    name: "Shots Founder Hub",
    icon: "./assets/images/icon.png",
    iconBackgroundColor: "#0A0A0A",
    scheme: "anarlog",
    bundleIdentifier: "com.playbookinteractivemediallc.app",
  },
} as const satisfies Record<
  AppVariant,
  {
    name: string;
    icon: string;
    iconBackgroundColor: string;
    scheme: string;
    bundleIdentifier: string;
  }
>;

export function resolveAppVariant(value = process.env.APP_VARIANT): AppVariant {
  if (value === undefined) return "dev";
  if (value === "dev" || value === "staging" || value === "stable") {
    return value;
  }
  throw new Error(`Invalid APP_VARIANT: ${value}`);
}

export default ({ config }: ConfigContext): ExpoConfig => {
  const appVariant = resolveAppVariant();
  const variant = variants[appVariant];
  const isDev = appVariant === "dev";
  const expoOwner = process.env.EXPO_OWNER?.trim() || config.owner;
  const easProjectId =
    process.env.EXPO_EAS_PROJECT_ID?.trim() || config.extra?.eas?.projectId;

  return {
    ...config,
    ...(expoOwner ? { owner: expoOwner } : {}),
    version: releaseVersion.version,
    name: variant.name,
    slug: config.slug ?? "shots-founder-hub",
    icon: variant.icon,
    scheme: variant.scheme,
    ios: {
      ...config.ios,
      appleTeamId: APPLE_DEVELOPMENT_TEAM,
      version: releaseVersion.version,
      icon: variant.icon,
      bundleIdentifier: variant.bundleIdentifier,
      infoPlist: {
        ...config.ios?.infoPlist,
        ITSAppUsesNonExemptEncryption: false,
        NSSpeechRecognitionUsageDescription:
          "Shots Founder Hub uses speech recognition on this device to transcribe your recordings. Audio is not sent to Apple.",
      },
    },
    android: {
      ...config.android,
      version: releaseVersion.version,
      icon: variant.icon,
      package: variant.bundleIdentifier,
      adaptiveIcon: {
        foregroundImage: isDev
          ? "./assets/images/android-icon-foreground-dev.png"
          : "./assets/images/android-icon-foreground.png",
        backgroundColor: variant.iconBackgroundColor,
        monochromeImage: "./assets/images/android-icon-foreground.png",
      },
    },
    plugins: (config.plugins ?? []).map((plugin) => {
      const name = Array.isArray(plugin) ? plugin[0] : plugin;
      if (name === "expo-dev-client") {
        return [
          "expo-dev-client",
          { addGeneratedScheme: appVariant === "dev" },
        ];
      }
      if (name !== "expo-widgets") return plugin;

      return [
        "expo-widgets",
        {
          bundleIdentifier: `${variant.bundleIdentifier}.widgets`,
          groupIdentifier: `group.${variant.bundleIdentifier}`,
        },
      ];
    }),
    extra: {
      ...config.extra,
      ...(easProjectId
        ? { eas: { ...config.extra?.eas, projectId: easProjectId } }
        : {}),
      appVariant,
      appScheme: variant.scheme,
      shotsUrl: process.env.EXPO_PUBLIC_SHOTS_URL ?? "",
      r2DownloadBaseUrl: process.env.EXPO_PUBLIC_R2_DOWNLOAD_BASE_URL ?? "",
      apiUrl:
        process.env.EXPO_PUBLIC_API_URL ??
        (isDev
          ? "http://localhost:3001"
          : "https://founder-hub-api.shots.playbookmedia.io"),
      appUrl:
        process.env.EXPO_PUBLIC_APP_URL ??
        (isDev ? "http://localhost:3000" : "https://shots.playbookmedia.io"),
      posthogApiKey:
        process.env.EXPO_PUBLIC_POSTHOG_API_KEY ??
        process.env.POSTHOG_API_KEY ??
        "",
      posthogHost:
        process.env.EXPO_PUBLIC_POSTHOG_HOST ?? "https://us.i.posthog.com",
      sentryDsn:
        process.env.EXPO_PUBLIC_SENTRY_DSN ?? process.env.SENTRY_DSN ?? "",
    },
  };
};

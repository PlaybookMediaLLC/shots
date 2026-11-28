const {
  withGradleProperties,
  withXcodeProject,
} = require("expo/config-plugins");

const APPLE_DEVELOPMENT_TEAM = "T44K9669GA";

module.exports = function withAnarlogBuildSettings(config) {
  config = withGradleProperties(config, (config) => {
    config.modResults = config.modResults.filter(
      (item) =>
        item.type !== "property" || item.key !== "reactNativeArchitectures",
    );
    // The bundled CloudSync library does not support 32-bit x86.
    config.modResults.push({
      type: "property",
      key: "reactNativeArchitectures",
      value: "arm64-v8a,armeabi-v7a,x86_64",
    });
    return config;
  });

  return withXcodeProject(config, (config) => {
    const configurations = config.modResults.pbxXCBuildConfigurationSection();
    for (const [key, entry] of Object.entries(configurations)) {
      if (key.endsWith("_comment") || !entry || typeof entry !== "object") {
        continue;
      }
      if (!entry.buildSettings) {
        continue;
      }
      entry.buildSettings.DEVELOPMENT_TEAM = APPLE_DEVELOPMENT_TEAM;
      entry.buildSettings.XCODE_DEVELOPMENT_TEAM = APPLE_DEVELOPMENT_TEAM;
    }
    return config;
  });
};

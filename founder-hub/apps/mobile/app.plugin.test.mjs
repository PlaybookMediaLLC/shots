import assert from "node:assert/strict";
import { existsSync, readdirSync } from "node:fs";
import test from "node:test";

import withAnarlogAndroidArchitectures from "./app.plugin.js";

test("packages only Android architectures with a bundled CloudSync library", async () => {
  const vendor = new URL(
    "../../crates/cloudsync/vendor/cloudsync/android/",
    import.meta.url,
  );
  const supported = readdirSync(vendor).filter((abi) =>
    existsSync(new URL(`${abi}/cloudsync.so`, vendor)),
  );
  const preserved = [
    { type: "comment", value: "Keep project settings" },
    { type: "property", key: "newArchEnabled", value: "true" },
  ];
  const config = withAnarlogAndroidArchitectures({
    name: "Shots Founder Hub",
    slug: "shots-founder-hub",
  });
  let result = {
    ...config,
    modRequest: {
      platform: "android",
      modName: "gradleProperties",
      projectRoot: process.cwd(),
    },
    modResults: [
      ...preserved,
      {
        type: "property",
        key: "reactNativeArchitectures",
        value: "x86,arm64-v8a",
      },
      { type: "property", key: "reactNativeArchitectures", value: "x86" },
    ],
  };
  for (let pass = 0; pass < 2; pass++) {
    result = await config.mods.android.gradleProperties(result);
    const architectures = result.modResults.filter(
      (item) => item.key === "reactNativeArchitectures",
    );
    assert.equal(architectures.length, 1);
    assert.deepEqual(
      architectures[0].value.split(",").sort(),
      supported.sort(),
    );
    assert.deepEqual(
      result.modResults.filter(
        (item) => item.key !== "reactNativeArchitectures",
      ),
      preserved,
    );
  }
});

test("sets Playbook Media Apple development team on iOS Xcode build configurations", async () => {
  const config = withAnarlogAndroidArchitectures({
    name: "Shots Founder Hub",
    slug: "shots-founder-hub",
  });
  const configurations = {
    DEBUG_CFG: { buildSettings: { PRODUCT_NAME: "ShotsFounderHub" } },
    DEBUG_CFG_comment: "Debug",
    RELEASE_CFG: { buildSettings: { DEVELOPMENT_TEAM: "OLDTEAM" } },
    RELEASE_CFG_comment: "Release",
  };
  const result = await config.mods.ios.xcodeproj({
    ...config,
    modRequest: {
      platform: "ios",
      modName: "xcodeproj",
      projectRoot: process.cwd(),
    },
    modResults: {
      pbxXCBuildConfigurationSection: () => configurations,
    },
  });

  assert.equal(
    result.modResults.pbxXCBuildConfigurationSection().DEBUG_CFG.buildSettings
      .DEVELOPMENT_TEAM,
    "T44K9669GA",
  );
  assert.equal(
    result.modResults.pbxXCBuildConfigurationSection().DEBUG_CFG.buildSettings
      .XCODE_DEVELOPMENT_TEAM,
    "T44K9669GA",
  );
  assert.equal(
    result.modResults.pbxXCBuildConfigurationSection().RELEASE_CFG.buildSettings
      .DEVELOPMENT_TEAM,
    "T44K9669GA",
  );
  assert.equal(
    result.modResults.pbxXCBuildConfigurationSection().RELEASE_CFG.buildSettings
      .XCODE_DEVELOPMENT_TEAM,
    "T44K9669GA",
  );
});

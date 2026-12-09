import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import path from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";

import { bumpWingetManifests } from "./update-winget-manifest.mjs";

const here = path.dirname(fileURLToPath(import.meta.url));
const manifestDir = path.join(
  here,
  "..",
  "packaging",
  "winget",
  "PlaybookMediaLLC.ShotsFounderHub",
);

test("bumpWingetManifests updates version, URL, uppercase SHA256, and release notes URL", async () => {
  const [versionManifest, installerManifest, localeManifest] =
    await Promise.all([
      readFile(
        path.join(manifestDir, "PlaybookMediaLLC.ShotsFounderHub.yaml"),
        "utf8",
      ),
      readFile(
        path.join(
          manifestDir,
          "PlaybookMediaLLC.ShotsFounderHub.installer.yaml",
        ),
        "utf8",
      ),
      readFile(
        path.join(
          manifestDir,
          "PlaybookMediaLLC.ShotsFounderHub.locale.en-US.yaml",
        ),
        "utf8",
      ),
    ]);

  const sha = "a".repeat(64);
  const updated = bumpWingetManifests(
    { versionManifest, installerManifest, localeManifest },
    { version: "1.8.0", sha256: sha },
  );

  assert.match(updated.versionManifest, /^PackageVersion: 1\.8\.0$/m);
  assert.match(
    updated.installerManifest,
    /founder-hub-v1\.8\.0\/shots-founder-hub-windows-x86_64-setup\.exe/,
  );
  assert.match(
    updated.installerManifest,
    new RegExp(`InstallerSha256: ${"A".repeat(64)}`),
  );
  assert.match(updated.localeManifest, /releases\/tag\/founder-hub-v1\.8\.0/);
});

test("bumpWingetManifests rejects bad sha256 or non-semver version", async () => {
  const base = {
    versionManifest: "PackageVersion: 1.7.0\n",
    installerManifest:
      "PackageVersion: 1.7.0\n    InstallerUrl: x\n    InstallerSha256: " +
      "0".repeat(64) +
      "\n",
    localeManifest: "PackageVersion: 1.7.0\nReleaseNotesUrl: x\n",
  };
  assert.throws(() =>
    bumpWingetManifests(base, { version: "1.8.0", sha256: "bad" }),
  );
  assert.throws(() =>
    bumpWingetManifests(base, { version: "v1.8.0", sha256: "a".repeat(64) }),
  );
});

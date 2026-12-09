import { readFile, writeFile } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { parseArgs } from "node:util";

import { parseChecksums } from "./update-homebrew.mjs";

const VERSION_PATTERN = /^\d+\.\d+\.\d+$/;
const SHA256_PATTERN = /^[0-9a-f]{64}$/i;
const PACKAGE_ID = "PlaybookMediaLLC.ShotsFounderHub";

function replaceOnce(contents, pattern, replacement, label) {
  const matches = contents.match(new RegExp(pattern.source, "gm"));
  if (matches?.length !== 1) {
    throw new Error(
      `Expected exactly one ${label}, found ${matches?.length ?? 0}`,
    );
  }
  return contents.replace(pattern, replacement);
}

export function bumpWingetManifests(
  { versionManifest, installerManifest, localeManifest },
  { version, sha256 },
) {
  if (!VERSION_PATTERN.test(version)) {
    throw new Error(`Invalid stable version: ${version}`);
  }
  if (!sha256 || !SHA256_PATTERN.test(sha256)) {
    throw new Error(`Invalid InstallerSha256: ${sha256 ?? "<missing>"}`);
  }
  const upperSha = sha256.toUpperCase();
  const installerUrl = `https://github.com/PlaybookMediaLLC/shots/releases/download/founder-hub-v${version}/shots-founder-hub-windows-x86_64-setup.exe`;
  const releaseNotesUrl = `https://github.com/PlaybookMediaLLC/shots/releases/tag/founder-hub-v${version}`;

  const nextVersion = replaceOnce(
    versionManifest,
    /^PackageVersion: .+$/m,
    `PackageVersion: ${version}`,
    "version PackageVersion",
  );
  let nextInstaller = replaceOnce(
    installerManifest,
    /^PackageVersion: .+$/m,
    `PackageVersion: ${version}`,
    "installer PackageVersion",
  );
  nextInstaller = replaceOnce(
    nextInstaller,
    /^    InstallerUrl: .+$/m,
    `    InstallerUrl: ${installerUrl}`,
    "InstallerUrl",
  );
  nextInstaller = replaceOnce(
    nextInstaller,
    /^    InstallerSha256: [0-9A-Fa-f]{64}$/m,
    `    InstallerSha256: ${upperSha}`,
    "InstallerSha256",
  );

  let nextLocale = replaceOnce(
    localeManifest,
    /^PackageVersion: .+$/m,
    `PackageVersion: ${version}`,
    "locale PackageVersion",
  );
  nextLocale = replaceOnce(
    nextLocale,
    /^ReleaseNotesUrl: .+$/m,
    `ReleaseNotesUrl: ${releaseNotesUrl}`,
    "ReleaseNotesUrl",
  );

  return {
    versionManifest: nextVersion,
    installerManifest: nextInstaller,
    localeManifest: nextLocale,
  };
}

async function main() {
  const { values } = parseArgs({
    options: {
      version: { type: "string" },
      checksums: { type: "string" },
      dir: { type: "string" },
    },
  });
  if (!values.version || !VERSION_PATTERN.test(values.version)) {
    throw new Error("--version must be a stable semver such as 1.8.0");
  }
  if (!values.checksums) {
    throw new Error("--checksums path to SHA256SUMS is required");
  }

  const here = path.dirname(fileURLToPath(import.meta.url));
  const manifestDir =
    values.dir ?? path.join(here, "..", "packaging", "winget", PACKAGE_ID);
  const versionPath = path.join(manifestDir, `${PACKAGE_ID}.yaml`);
  const installerPath = path.join(manifestDir, `${PACKAGE_ID}.installer.yaml`);
  const localePath = path.join(manifestDir, `${PACKAGE_ID}.locale.en-US.yaml`);

  const sums = parseChecksums(await readFile(values.checksums, "utf8"));
  const sha256 = sums.get("shots-founder-hub-windows-x86_64-setup.exe");
  const [versionManifest, installerManifest, localeManifest] =
    await Promise.all([
      readFile(versionPath, "utf8"),
      readFile(installerPath, "utf8"),
      readFile(localePath, "utf8"),
    ]);

  const updated = bumpWingetManifests(
    { versionManifest, installerManifest, localeManifest },
    { version: values.version, sha256 },
  );

  await Promise.all([
    writeFile(versionPath, updated.versionManifest, "utf8"),
    writeFile(installerPath, updated.installerManifest, "utf8"),
    writeFile(localePath, updated.localeManifest, "utf8"),
  ]);
  console.log(`Winget manifest now tracks ${values.version}`);
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  await main();
}

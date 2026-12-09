import { readFile, writeFile } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { parseArgs } from "node:util";

const VERSION_PATTERN = /^\d+\.\d+\.\d+$/;
const SHA256_PATTERN = /^[0-9a-f]{64}$/;

export function parseChecksums(contents) {
  const checksums = new Map();
  for (const line of contents.split(/\r?\n/)) {
    const trimmed = line.trim();
    if (!trimmed) continue;
    const match = trimmed.match(/^([0-9a-f]{64})\s+\*?(.+)$/i);
    if (!match) continue;
    checksums.set(path.basename(match[2].trim()), match[1].toLowerCase());
  }
  return checksums;
}

function assertSha256(value, label) {
  if (!value || !SHA256_PATTERN.test(value)) {
    throw new Error(
      `Invalid or missing sha256 for ${label}: ${value ?? "<missing>"}`,
    );
  }
  return value;
}

function replaceOnce(contents, pattern, replacement, label) {
  const matches = contents.match(new RegExp(pattern.source, "gm"));
  if (matches?.length !== 1) {
    throw new Error(
      `Expected exactly one ${label}, found ${matches?.length ?? 0}`,
    );
  }
  return contents.replace(pattern, replacement);
}

export function bumpCask(cask, { version, armSha256, intelSha256 }) {
  if (!VERSION_PATTERN.test(version)) {
    throw new Error(`Invalid stable version: ${version}`);
  }
  const arm = assertSha256(armSha256, "shots-founder-hub-macos-aarch64.dmg");
  const intel = assertSha256(intelSha256, "shots-founder-hub-macos-x86_64.dmg");

  let next = replaceOnce(
    cask,
    /^  version "[^"]+"$/m,
    `  version "${version}"`,
    "cask version",
  );
  next = replaceOnce(
    next,
    /^  sha256 arm:\s+"[0-9a-f]{64}",\n\s+intel:\s+"[0-9a-f]{64}"$/m,
    `  sha256 arm:   "${arm}",\n         intel: "${intel}"`,
    "cask sha256",
  );
  return next;
}

export function bumpFormula(formula, { version, checksums }) {
  if (!VERSION_PATTERN.test(version)) {
    throw new Error(`Invalid stable version: ${version}`);
  }
  const required = {
    "sfh-macos-aarch64.tar.gz": assertSha256(
      checksums["sfh-macos-aarch64.tar.gz"],
      "sfh-macos-aarch64.tar.gz",
    ),
    "sfh-macos-x86_64.tar.gz": assertSha256(
      checksums["sfh-macos-x86_64.tar.gz"],
      "sfh-macos-x86_64.tar.gz",
    ),
    "sfh-linux-aarch64.tar.gz": assertSha256(
      checksums["sfh-linux-aarch64.tar.gz"],
      "sfh-linux-aarch64.tar.gz",
    ),
    "sfh-linux-x86_64.tar.gz": assertSha256(
      checksums["sfh-linux-x86_64.tar.gz"],
      "sfh-linux-x86_64.tar.gz",
    ),
  };

  let next = replaceOnce(
    formula,
    /^  version "[^"]+"$/m,
    `  version "${version}"`,
    "formula version",
  );
  for (const [asset, sha] of Object.entries(required)) {
    const escaped = asset.replaceAll(".", "\\.");
    next = replaceOnce(
      next,
      new RegExp(
        `(url "https://github\\.com/PlaybookMediaLLC/shots/releases/download/founder-hub-v#\\{version\\}/${escaped}"\\n\\s+sha256 )"[0-9a-f]{64}"`,
        "m",
      ),
      `$1"${sha}"`,
      asset,
    );
  }
  return next;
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
  const homebrewDir =
    values.dir ?? path.join(here, "..", "packaging", "homebrew");
  const caskPath = path.join(homebrewDir, "Casks", "shots-founder-hub.rb");
  const formulaPath = path.join(homebrewDir, "Formula", "sfh.rb");

  const sums = parseChecksums(await readFile(values.checksums, "utf8"));
  const [cask, formula] = await Promise.all([
    readFile(caskPath, "utf8"),
    readFile(formulaPath, "utf8"),
  ]);

  const nextCask = bumpCask(cask, {
    version: values.version,
    armSha256: sums.get("shots-founder-hub-macos-aarch64.dmg"),
    intelSha256: sums.get("shots-founder-hub-macos-x86_64.dmg"),
  });
  const nextFormula = bumpFormula(formula, {
    version: values.version,
    checksums: Object.fromEntries(sums),
  });

  await Promise.all([
    writeFile(caskPath, nextCask, "utf8"),
    writeFile(formulaPath, nextFormula, "utf8"),
  ]);
  console.log(`Homebrew Cask and Formula now track ${values.version}`);
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  await main();
}

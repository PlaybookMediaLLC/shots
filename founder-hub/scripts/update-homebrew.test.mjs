import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import path from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";

import { bumpCask, bumpFormula, parseChecksums } from "./update-homebrew.mjs";

const here = path.dirname(fileURLToPath(import.meta.url));
const homebrewDir = path.join(here, "..", "packaging", "homebrew");

const sha = (ch) => ch.repeat(64);

test("parseChecksums extracts basenames and lowercase SHA-256 digests", () => {
  const parsed = parseChecksums(
    [
      `${sha("A")}  shots-founder-hub-macos-aarch64.dmg`,
      `${sha("b")} *release/sfh-macos-aarch64.tar.gz`,
      "",
    ].join("\n"),
  );
  assert.equal(parsed.get("shots-founder-hub-macos-aarch64.dmg"), sha("a"));
  assert.equal(parsed.get("sfh-macos-aarch64.tar.gz"), sha("b"));
});

test("bumpCask and bumpFormula update versions and checksums cleanly", async () => {
  const cask = await readFile(
    path.join(homebrewDir, "Casks", "shots-founder-hub.rb"),
    "utf8",
  );
  const formula = await readFile(
    path.join(homebrewDir, "Formula", "sfh.rb"),
    "utf8",
  );

  const nextCask = bumpCask(cask, {
    version: "1.8.0",
    armSha256: sha("1"),
    intelSha256: sha("2"),
  });
  assert.match(nextCask, /version "1\.8\.0"/);
  assert.match(nextCask, new RegExp(`arm:\\s+"${sha("1")}"`));
  assert.match(nextCask, new RegExp(`intel:\\s+"${sha("2")}"`));

  const nextFormula = bumpFormula(formula, {
    version: "1.8.0",
    checksums: {
      "sfh-macos-aarch64.tar.gz": sha("3"),
      "sfh-macos-x86_64.tar.gz": sha("4"),
      "sfh-linux-aarch64.tar.gz": sha("5"),
      "sfh-linux-x86_64.tar.gz": sha("6"),
    },
  });
  assert.match(nextFormula, /version "1\.8\.0"/);
  assert.ok(nextFormula.includes(sha("3")));
  assert.ok(nextFormula.includes(sha("4")));
  assert.ok(nextFormula.includes(sha("5")));
  assert.ok(nextFormula.includes(sha("6")));
});

test("bumpCask rejects invalid checksums and prerelease versions", async () => {
  const cask = await readFile(
    path.join(homebrewDir, "Casks", "shots-founder-hub.rb"),
    "utf8",
  );
  assert.throws(() =>
    bumpCask(cask, {
      version: "1.8.0-beta.1",
      armSha256: sha("1"),
      intelSha256: sha("2"),
    }),
  );
  assert.throws(() =>
    bumpCask(cask, {
      version: "1.8.0",
      armSha256: "short",
      intelSha256: sha("2"),
    }),
  );
});

import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

test("workflows never use invalid $/.github/ local action references", async () => {
  const { readdir } = await import("node:fs/promises");
  // Founder Hub's workflows live in the Shots repository's root .github/workflows.
  const dirUrl = new URL("../../.github/workflows/", import.meta.url);
  const files = (await readdir(dirUrl)).filter(
    (name) =>
      name.startsWith("founder-hub-") &&
      (name.endsWith(".yml") || name.endsWith(".yaml")),
  );
  assert.ok(files.length > 0, "no founder-hub-* workflows found");
  for (const name of files) {
    const source = await readFile(new URL(name, dirUrl), "utf8");
    assert.doesNotMatch(
      source,
      /uses:\s*\$\//,
      `${name} contains invalid local action reference 'uses: $/'`,
    );
  }
});

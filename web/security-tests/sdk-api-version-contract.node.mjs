import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync, mkdtempSync, writeFileSync, rmSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { spawnSync } from "node:child_process";
import { validateManifestObject } from "../../plugins/sdk/validate-manifest.mjs";

const corpus = JSON.parse(readFileSync(new URL("../../plugins/sdk/fixtures/api-version.json", import.meta.url), "utf8"));
const schema = JSON.parse(readFileSync(new URL("../../plugins/sdk/manifest.schema.json", import.meta.url), "utf8"));
const pattern = new RegExp(schema.properties.api_version.pattern);

function manifestFor(c) {
  return {...corpus.manifest, ...(Object.hasOwn(c, "api_version") ? {api_version: c.api_version} : {})};
}

for (const c of corpus.cases) {
  test("SDK and canonical API grammar: " + c.name, () => {
    const m = manifestFor(c);
    assert.equal(typeof m.api_version === "string" && pattern.test(m.api_version), c.accepted, "schema pattern");
    assert.equal(validateManifestObject(m).length === 0, c.accepted, "SDK validator");
  });
}

test("SDK executable enforces the shared API version corpus", () => {
  const dir = mkdtempSync(join(tmpdir(), "hc-api-contract-"));
  const cli = fileURLToPath(new URL("../../plugins/sdk/validate-manifest.mjs", import.meta.url));
  try {
    for (const c of corpus.cases) {
      const file = join(dir, c.name + ".json");
      writeFileSync(file, JSON.stringify(manifestFor(c)));
      const r = spawnSync(process.execPath, [cli, file], {encoding: "utf8", timeout: 5000});
      assert.ifError(r.error);
      assert.equal(r.status, c.accepted ? 0 : 1, c.name + ": " + r.stderr);
    }
  } finally { rmSync(dir, {recursive: true, force: true}); }
});

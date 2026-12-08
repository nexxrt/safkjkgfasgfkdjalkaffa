import test from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, writeFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { spawnSync } from "node:child_process";
import { validateManifestObject } from "../../plugins/sdk/validate-manifest.mjs";

function manifest() {
  return {
    id: "community.fixture",
    name: "Synthetic fixture",
    version: "1.0.0",
    kind: "client",
    api_version: "2.0",
    permissions: ["ui:rail"],
    entrypoints: {
      client: {
        view_type: "declarative",
        actions: [{id: "open", label: "Open", event_topic: "mod.community.fixture.open"}],
      },
    },
    dependencies: [{id: "community.dependency", optional: true}],
    settings_schema: [{key: "enabled", type: "boolean", label: "Enabled", default: true}],
  };
}

const cases = [
  ["entrypoints must be an object", m => { m.entrypoints = []; }, /entrypoints|client plugin must declare/i],
  ["client entrypoint must be an object", m => { m.entrypoints.client = "declarative"; }, /client.*object/i],
  ["server entrypoint must be an object", m => { m.kind = "server"; m.permissions = []; m.entrypoints = {server: []}; }, /server.*object/i],
  ["client actions must be an array", m => { m.entrypoints.client.actions = {}; }, /client.*actions.*array/i],
  ["server actions must be an array", m => { m.kind = "server"; m.permissions = []; m.entrypoints = {server: {actions: "open"}}; }, /server.*actions.*array/i],
  ["numeric client action ID", m => { m.entrypoints.client.actions[0].id = 42; }, /client action id/i],
  ["array client action ID", m => { m.entrypoints.client.actions[0].id = ["open"]; }, /client action id/i],
  ["dependencies must be an array", m => { m.dependencies = {}; }, /dependencies.*array/i],
  ["array dependency ID", m => { m.dependencies[0].id = ["community.dependency"]; }, /invalid dependency/i],
  ["settings schema must be an array", m => { m.settings_schema = {}; }, /settings_schema.*array/i],
  ["array setting key", m => { m.settings_schema[0].key = ["enabled"]; }, /setting key/i],
];

for (const [name, mutate, diagnostic] of cases) {
  test("SDK rejects " + name, () => {
    const m = manifest();
    mutate(m);
    assert.ok(validateManifestObject(m).some(err => diagnostic.test(err)), name);
  });
}

test("SDK accepts the valid fixture and absent optional collections", () => {
  const m = manifest();
  assert.deepEqual(validateManifestObject(m), []);
  delete m.entrypoints.client.actions;
  delete m.dependencies;
  delete m.settings_schema;
  assert.deepEqual(validateManifestObject(m), []);
});

test("SDK executable rejects malformed JSON shapes and accepts valid manifests", () => {
  const dir = mkdtempSync(join(tmpdir(), "hc-sdk-shape-"));
  const cli = fileURLToPath(new URL("../../plugins/sdk/validate-manifest.mjs", import.meta.url));
  try {
    const valid = join(dir, "valid.json");
    const invalid = join(dir, "invalid.json");
    writeFileSync(valid, JSON.stringify(manifest()));
    const m = manifest();
    m.entrypoints.client.actions[0].id = 42;
    writeFileSync(invalid, JSON.stringify(m));
    const ok = spawnSync(process.execPath, [cli, valid], {encoding: "utf8", timeout: 5000});
    assert.ifError(ok.error);
    assert.equal(ok.status, 0, ok.stderr);
    const denied = spawnSync(process.execPath, [cli, invalid], {encoding: "utf8", timeout: 5000});
    assert.ifError(denied.error);
    assert.equal(denied.status, 1, denied.stdout + denied.stderr);
    assert.match(denied.stderr, /invalid or duplicate client action id/);
  } finally { rmSync(dir, {recursive: true, force: true}); }
});

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ModuleRuntimeController } from "./registry";
import type { ModuleManifest } from "./contracts";
import { MAX_CLIENT_MANIFEST_BYTES, validateClientPluginManifest } from "./validate-manifest";

function manifest(id = "community.admission"): ModuleManifest {
  return {
    id, name: "Synthetic fixture", version: "1.0.0", kind: "client", api_version: "2.0",
    entrypoints: {client: {slot: "modal", view_type: "declarative"}},
    settings_schema: [{key: "note", type: "string", label: "Note", default: ""}],
  };
}
const bytes = (value: unknown) => new TextEncoder().encode(JSON.stringify(value)).length;

function sizedManifest(size: number) {
  const m = validateClientPluginManifest(manifest("community.boundary"));
  const field = m.settings_schema![0];
  const remaining = size - bytes(m);
  field.default = "界".repeat(Math.floor(remaining / 3)) + "a".repeat(remaining % 3);
  expect(bytes(m)).toBe(size);
  return m;
}

describe("Client manifest admission", () => {
  it.each(["2.0", "v2.0", "2.12.3"])("accepts supported full API syntax %s", api_version => {
    expect(validateClientPluginManifest({...manifest(), api_version}).api_version).toBe(api_version);
  });
  it.each(["2.0suffix", "2.0.0.1", "2.01", "2.0.01", "v02.0", "2.0-rc.1", "2.0+build", " 2.0 ", "2.0\n", undefined, null, 2])(
    "rejects malformed or missing API version %j", api_version => {
      expect(() => validateClientPluginManifest({...manifest(), api_version})).toThrow();
    },
  );
  it("uses UTF-8 bytes at the exact limit, including normalized output", () => {
    const at = sizedManifest(MAX_CLIENT_MANIFEST_BYTES);
    const over = sizedManifest(MAX_CLIENT_MANIFEST_BYTES + 1);
    expect(JSON.stringify(over).length).toBeLessThan(MAX_CLIENT_MANIFEST_BYTES);
    expect(bytes(validateClientPluginManifest(at))).toBe(MAX_CLIENT_MANIFEST_BYTES);
    expect(() => validateClientPluginManifest(over)).toThrow();
    const compact = manifest("community.compact");
    compact.settings_schema![0].default = "a".repeat(MAX_CLIENT_MANIFEST_BYTES - bytes(compact));
    expect(bytes(compact)).toBe(MAX_CLIENT_MANIFEST_BYTES);
    expect(() => validateClientPluginManifest(compact)).toThrow();
  });
});

const account = "synthetic-admission-account";
const key = "hc_local_client_plugins_v1:" + account;
const data = new Map<string, string>();
const storage = {
  getItem: (k: string) => data.get(k) ?? null,
  setItem: (k: string, value: string) => data.set(k, value),
  removeItem: (k: string) => data.delete(k),
};
const controllers: ModuleRuntimeController[] = [];
function row(m: ModuleManifest) {
  return {module_id: m.id, manifest: m, enabled: true, settings: {note: "Saved"},
    installed_by: account, installed_at: 1, updated_at: 1};
}
async function open() {
  const ctrl = new ModuleRuntimeController(async () => ({modules: []}));
  controllers.push(ctrl);
  ctrl.setUserId(account);
  await ctrl.setToken("synthetic-session");
  return ctrl;
}
beforeEach(() => {
  data.clear();
  vi.stubGlobal("window", {localStorage: storage});
  vi.stubGlobal("localStorage", storage);
});
afterEach(async () => {
  for (const ctrl of controllers.splice(0).reverse()) await ctrl.dispose();
  vi.unstubAllGlobals();
});

describe("Existing local plugin preservation", () => {
  it("keeps previously accepted incompatible records, hides their contributions and permits read-only recheck", async () => {
    const good = row(manifest("community.good"));
    const badVersion = row({...manifest("community.bad-version"), api_version: "2.0suffix"});
    const tooBig = row(sizedManifest(MAX_CLIENT_MANIFEST_BYTES + 1));
    const original = JSON.stringify([good, badVersion, tooBig]);
    data.set(key, original);
    const ctrl = await open();
    expect(ctrl.getSnapshot().modules.map(m => m.module_id)).toEqual([good.module_id]);
    expect(ctrl.getSnapshot().localRegistryIssue).toBeTruthy();
    expect(ctrl.getSnapshot().registryState).toBe("ready");
    expect(ctrl.isModuleEnabled(badVersion.module_id)).toBe(false);
    expect(ctrl.isModuleEnabled(tooBig.module_id)).toBe(false);
    await expect(ctrl.installLocalClientModule(manifest("community.new"))).rejects.toThrow();
    await ctrl.reloadLocalPlugins();
    expect(data.get(key)).toBe(original);
    expect(ctrl.getSnapshot().localRegistryIssue).toBeTruthy();
    // Explicit synthetic external repair; the recheck itself must not write.
    const repaired = JSON.stringify([good]);
    data.set(key, repaired);
    await ctrl.reloadLocalPlugins();
    expect(data.get(key)).toBe(repaired);
    expect(ctrl.getSnapshot().localRegistryIssue).toBeNull();
    await ctrl.installLocalClientModule(manifest("community.new"));
    expect(ctrl.getSnapshot().modules).toHaveLength(2);
  });

  it("rejects incompatible new installs and updates without modifying healthy saved state", async () => {
    const ctrl = await open();
    const m = manifest();
    await ctrl.installLocalClientModule(m);
    const original = data.get(key);
    await expect(ctrl.installLocalClientModule({...manifest("community.new"), api_version: "2.0suffix"})).rejects.toThrow();
    await expect(ctrl.updateModule(m.id, {...m, api_version: "2.0suffix"})).rejects.toThrow();
    await expect(ctrl.installLocalClientModule(sizedManifest(MAX_CLIENT_MANIFEST_BYTES + 1))).rejects.toThrow();
    expect(data.get(key)).toBe(original);
    expect(ctrl.getSnapshot().modules[0].manifest.api_version).toBe("2.0");
  });
});

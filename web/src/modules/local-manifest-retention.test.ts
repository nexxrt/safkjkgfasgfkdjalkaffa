import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ModuleRuntimeController } from "./registry";
import type { ModuleManifest } from "./contracts";

const account = "synthetic-retention-account";
const key = "hc_local_client_plugins_v1:" + account;
function manifest(id: string): ModuleManifest {
  return {
    id, name: "Synthetic fixture", version: "1.0.0", kind: "client", api_version: "2.0",
    entrypoints: {client: {slot: "modal", view_type: "declarative"}},
    settings_schema: [{key: "enabled", type: "boolean", label: "Enabled", default: true}],
  };
}
function row(id: string) {
  return {module_id: id, manifest: manifest(id), enabled: true, settings: {enabled: true},
    installed_by: account, installed_at: 1, updated_at: 1};
}
const data = new Map<string, string>();
let failWrite = false;
const storage = {
  getItem: (k: string) => data.get(k) ?? null,
  setItem: (k: string, value: string) => {
    if (failWrite) throw new Error("Synthetic storage quota failure");
    data.set(k, value);
  },
  removeItem: (k: string) => data.delete(k),
  get length() { return data.size; },
  key: (i: number) => [...data.keys()][i] ?? null,
};
const controllers: ModuleRuntimeController[] = [];

async function open() {
  const ctrl = new ModuleRuntimeController(async () => ({modules: []}));
  controllers.push(ctrl);
  ctrl.setUserId(account);
  await ctrl.setToken("synthetic-session");
  return ctrl;
}
beforeEach(() => {
  data.clear(); failWrite = false;
  vi.stubGlobal("window", {localStorage: storage});
  vi.stubGlobal("localStorage", storage);
});
afterEach(async () => {
  for (const ctrl of controllers.splice(0).reverse()) await ctrl.dispose();
  vi.unstubAllGlobals();
});

describe("Local plugin registry lossless write barrier", () => {
  it("preserves skipped records and rejects all local mutations without changing the visible valid row", async () => {
    const good = row("community.good");
    const broken = row("community.broken");
    broken.manifest.version = "invalid";
    const original = JSON.stringify([good, broken]);
    data.set(key, original);
    const ctrl = await open();
    expect(ctrl.getSnapshot().modules.map(m => m.module_id)).toEqual([good.module_id]);
    const before = ctrl.getSnapshot().modules;
    const mutations = [
      () => ctrl.installLocalClientModule(manifest("community.new")),
      () => ctrl.updateModule(good.module_id, {...good.manifest, version: "2.0.0"}),
      () => ctrl.setModuleEnabled(good.module_id, false),
      () => ctrl.updateModuleSettings(good.module_id, {enabled: false}),
      () => ctrl.uninstallModule(good.module_id),
    ];
    for (const mutate of mutations) {
      await expect(mutate()).rejects.toThrow();
      expect(data.get(key)).toBe(original);
      expect(ctrl.getSnapshot().modules).toEqual(before);
    }
    const restored = await open();
    expect(restored.getSnapshot().modules.map(m => m.module_id)).toEqual([good.module_id]);
    expect(data.get(key)).toBe(original);
  });

  it.each(["{invalid", "", "{}", "null"])("does not overwrite unreadable registry %j", async original => {
    data.set(key, original);
    const ctrl = await open();
    expect(ctrl.getSnapshot().modules).toEqual([]);
    await expect(ctrl.installLocalClientModule(manifest("community.new"))).rejects.toThrow();
    expect(data.get(key)).toBe(original);
    expect(ctrl.getSnapshot().modules).toEqual([]);
  });

  it.each([
    {rows: [row("community.duplicate"), row("community.duplicate")]},
    {rows: Array.from({length: 33}, (_, i) => row("community.limit-" + i))},
    {rows: [row("community.good"), null]},
  ])("does not rewrite a duplicate, truncated or non-record snapshot", async ({rows}) => {
    const original = JSON.stringify(rows);
    data.set(key, original);
    const ctrl = await open();
    const first = ctrl.getSnapshot().modules[0];
    expect(first).toBeDefined();
    await expect(ctrl.uninstallModule(first.module_id)).rejects.toThrow();
    expect(data.get(key)).toBe(original);
    expect(ctrl.getSnapshot().modules[0].module_id).toBe(first.module_id);
  });

  it("does not publish unpersisted mutations after a storage write error", async () => {
    const ctrl = await open();
    const first = await ctrl.installLocalClientModule(manifest("community.good"));
    const original = data.get(key);
    failWrite = true;
    await expect(ctrl.setModuleEnabled(first.module_id, false)).rejects.toThrow();
    expect(data.get(key)).toBe(original);
    expect(ctrl.getSnapshot().modules[0].enabled).toBe(true);
    await expect(ctrl.installLocalClientModule(manifest("community.new"))).rejects.toThrow();
    expect(ctrl.getSnapshot().modules).toHaveLength(1);
    failWrite = false;
    await ctrl.setModuleEnabled(first.module_id, false);
    expect(ctrl.getSnapshot().modules[0].enabled).toBe(false);
  });

  it("rejects a stale controller instead of overwriting a completed newer write", async () => {
    const a = await open();
    const b = await open();
    await a.installLocalClientModule(manifest("community.first"));
    const original = data.get(key);
    await expect(b.installLocalClientModule(manifest("community.second"))).rejects.toThrow();
    expect(data.get(key)).toBe(original);
    expect(b.getSnapshot().modules).toEqual([]);
  });

  it("keeps normal install, update, settings, disable, logout/reload and uninstall working", async () => {
    const ctrl = await open();
    const m = manifest("community.good");
    await ctrl.installLocalClientModule(m);
    await ctrl.updateModule(m.id, {...m, version: "2.0.0"});
    await ctrl.updateModuleSettings(m.id, {enabled: false});
    await ctrl.setModuleEnabled(m.id, false);
    await ctrl.setToken(null);
    await ctrl.setToken("synthetic-session");
    expect(ctrl.getSnapshot().modules[0]).toMatchObject({
      module_id: m.id, version: "2.0.0", enabled: false, settings: {enabled: false},
    });
    const reopened = await open();
    expect(reopened.getSnapshot().modules[0]).toMatchObject({module_id: m.id, enabled: false});
    await reopened.uninstallModule(m.id);
    expect(JSON.parse(data.get(key)!)).toEqual([]);
  });
});

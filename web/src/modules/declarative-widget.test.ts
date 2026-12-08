import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ModuleRuntimeController } from "./registry";
import type { ModuleManifest, ModuleState } from "./contracts";

function manifest(id = "community.widget-dto"): ModuleManifest {
  return {
    id, name: "Synthetic widget", kind: "client", version: "1.0.0", api_version: "2.0",
    icon: "activity", permissions: ["ui:rail"],
    entrypoints: {client: {slot: "widget", view_type: "declarative"}},
  };
}

// Per-test memory backing implements the same storage interface used by the
// existing local admission regression suite; no real browser/profile is read.
const account = "synthetic-widget-projection-account";
beforeEach(() => {
  const data = new Map<string, string>();
  const storage = {
    get length() { return data.size; },
    key: (i: number) => Array.from(data.keys())[i] ?? null,
    getItem: (key: string) => data.get(key) ?? null,
    setItem: (key: string, value: string) => { data.set(key, value); },
    removeItem: (key: string) => { data.delete(key); },
  };
  vi.stubGlobal("window", {localStorage: storage});
  vi.stubGlobal("localStorage", storage);
});
afterEach(() => vi.unstubAllGlobals());

describe("Declarative widget projection", () => {
  it("installs an unknown declarative widget without an adapter and binds only its own view", async () => {
    const ctrl = new ModuleRuntimeController(async () => ({modules: []}), []);
    const open = vi.fn<(mod: ModuleState) => void>();
    const ctx = {isAdmin: false, openCustomModule: open};
    try {
      ctrl.setUserId(account);
      await ctrl.setToken("fixture");
      const m = manifest();
      expect(ctrl.resolveContributions(ctx)).toEqual([]);
      await ctrl.installLocalClientModule(m);
      const contribution = ctrl.resolveContributions(ctx)[0];
      const widget = contribution.declarativeWidget!;
      expect(widget.descriptor).toEqual({
        version: 1, kind: "button", slot: "rail-footer", moduleId: m.id,
        label: m.name, icon: "activity", action: "open-own-module",
      });
      expect(JSON.parse(JSON.stringify(widget.descriptor))).toEqual(widget.descriptor);
      expect(Object.isFrozen(widget.descriptor)).toBe(true);
      expect(contribution.rail).toBeDefined();
      expect(contribution.spotlight).toHaveLength(1);
      widget.onOpen();
      expect(open).toHaveBeenCalledTimes(1);
      expect(open.mock.calls[0][0].module_id).toBe(m.id);
      await ctrl.setModuleEnabled(m.id, false);
      expect(ctrl.resolveContributions(ctx)).toEqual([]);
      widget.onOpen();
      expect(open).toHaveBeenCalledTimes(1);
      await ctrl.setModuleEnabled(m.id, true);
      widget.onOpen();
      const fresh = ctrl.resolveContributions(ctx)[0].declarativeWidget!;
      fresh.onOpen();
      expect(open).toHaveBeenCalledTimes(2);
      await ctrl.uninstallModule(m.id);
      fresh.onOpen();
      expect(ctrl.resolveContributions(ctx)).toEqual([]);
      expect(open).toHaveBeenCalledTimes(2);
    } finally { await ctrl.dispose(); }
  });

  it("invalidates retained widget handles when an update removes the declared rail permission", async () => {
    const ctrl = new ModuleRuntimeController(async () => ({modules: []}), []);
    const open = vi.fn<(mod: ModuleState) => void>();
    const ctx = {isAdmin: false, openCustomModule: open};
    try {
      ctrl.setUserId(account);
      await ctrl.setToken("fixture");
      const m = manifest();
      await ctrl.installLocalClientModule(m);
      const old = ctrl.resolveContributions(ctx)[0].declarativeWidget!;
      old.onOpen();
      await ctrl.updateModule(m.id, {...m, version: "1.1.0", permissions: []});
      expect(ctrl.resolveContributions(ctx)[0].declarativeWidget).toBeUndefined();
      old.onOpen();
      expect(open).toHaveBeenCalledTimes(1);
      await ctrl.updateModule(m.id, {...m, version: "1.2.0"});
      const fresh = ctrl.resolveContributions(ctx)[0].declarativeWidget!;
      old.onOpen();
      fresh.onOpen();
      expect(open).toHaveBeenCalledTimes(2);
      await ctrl.setToken(null);
      fresh.onOpen();
      expect(open).toHaveBeenCalledTimes(2);
    } finally { await ctrl.dispose(); }
  });

  it("does not grant a widget without ui:rail or an explicit declarative widget slot", async () => {
    const ctrl = new ModuleRuntimeController(async () => ({modules: []}), []);
    try {
      ctrl.setUserId(account);
      await ctrl.setToken("fixture");
      const noRail = {...manifest("community.widget-no-rail"), permissions: []};
      const modal = {...manifest("community.widget-modal"), entrypoints: {client: {slot: "modal" as const, view_type: "declarative" as const}}};
      await ctrl.installLocalClientModule(noRail);
      await ctrl.installLocalClientModule(modal);
      expect(ctrl.resolveContributions({isAdmin: false}).map(c => c.declarativeWidget)).toEqual([undefined, undefined]);
    } finally { await ctrl.dispose(); }
  });

  it("does not project server-installed or registered adapter widgets through the local path", async () => {
    const m = manifest();
    const row: ModuleState = {module_id: m.id, kind: "client", builtin: false, enabled: true,
      status: "active", version: m.version, manifest: m, settings: {}};
    const server = new ModuleRuntimeController(async () => ({modules: [row]}), []);
    const registered = new ModuleRuntimeController(async () => ({modules: []}), [{
      id: m.id, onActivate: () => { throw new Error("fixture activation failure"); },
    }]);
    try {
      await server.setToken("fixture");
      expect(server.resolveContributions({isAdmin: false})[0].declarativeWidget).toBeUndefined();
      registered.setUserId(account);
      await registered.setToken("fixture");
      await registered.installLocalClientModule(m);
      expect(registered.getSnapshot().adapterStates[m.id]).toBe("failed");
      expect(registered.resolveContributions({isAdmin: false})).toEqual([]);
    } finally { await server.dispose(); await registered.dispose(); }
  });

  it("derives bounded display fields instead of accepting an arbitrary handler or icon", async () => {
    const ctrl = new ModuleRuntimeController(async () => ({modules: []}), []);
    const open = vi.fn<(mod: ModuleState) => void>();
    try {
      ctrl.setUserId(account);
      await ctrl.setToken("fixture");
      const m = {
        ...manifest(), icon: "unknown-icon",
        entrypoints: {client: {slot: "widget", view_type: "declarative", action: "unrelated", target: "another-module"}},
      } as unknown as ModuleManifest;
      await ctrl.installLocalClientModule(m);
      const widget = ctrl.resolveContributions({isAdmin: false, openCustomModule: open})[0].declarativeWidget!;
      expect(widget.descriptor.icon).toBe("puzzle");
      expect(widget.descriptor.action).toBe("open-own-module");
      expect(widget.descriptor.moduleId).toBe(m.id);
      expect(Object.keys(widget.descriptor).sort()).toEqual(["action", "icon", "kind", "label", "moduleId", "slot", "version"]);
      widget.onOpen();
      expect(open.mock.calls[0][0].module_id).toBe(m.id);
    } finally { await ctrl.dispose(); }
  });
});

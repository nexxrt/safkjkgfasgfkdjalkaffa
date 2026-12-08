import React from "react";
import { createRoot } from "react-dom/client";
import { PluginsDialog } from "../../src/components/template/TemplateDialogs";
import { ModuleRuntimeController } from "../../src/modules/registry";
import type { ModuleManifest } from "../../src/modules/contracts";

export async function runLocalManifestRetentionFlow(): Promise<string[]> {
  const account = "synthetic-retention-browser";
  const key = "hc_local_client_plugins_v1:" + account;
  const good: ModuleManifest = {
    id: "community.retention-good", name: "Synthetic fixture", version: "1.0.0",
    kind: "client", api_version: "2.0",
    entrypoints: {client: {slot: "modal", view_type: "declarative"}},
    settings_schema: [{key: "note", type: "string", label: "Retention note", default: "Original"}],
  };
  const broken = {...good, id: "community.retention-broken", version: "invalid"};
  const row = (m: ModuleManifest) => ({
    module_id: m.id, manifest: m, enabled: true, settings: {},
    installed_by: account, installed_at: 1, updated_at: 1,
  });
  const controllers: ModuleRuntimeController[] = [];
  function require(condition: unknown, detail: string) {
    if (!condition) throw new Error(detail);
  }
  async function open() {
    const ctrl = new ModuleRuntimeController(async () => ({modules: []}));
    controllers.push(ctrl);
    ctrl.setUserId(account);
    await ctrl.setToken("synthetic-session");
    return ctrl;
  }
  async function denied(operation: () => Promise<unknown>) {
    let rejected = false;
    try { await operation(); } catch { rejected = true; }
    require(rejected, "Incomplete or stale local registry accepted a write");
  }
  try {
    const original = JSON.stringify([row(good), row(broken)]);
    localStorage.setItem(key, original);
    const partial = await open();
    require(partial.getSnapshot().modules.length === 1 &&
      partial.getSnapshot().modules[0].module_id === good.id, "Invalid manifest was activated");
    await denied(() => partial.installLocalClientModule({...good, id: "community.retention-new"}));
    await denied(() => partial.uninstallModule(good.id));
    require(localStorage.getItem(key) === original, "Incomplete registry bytes changed");
    require(partial.getSnapshot().modules[0]?.module_id === good.id, "Valid visible package changed");
    // Exercise the real plugin catalog's settings error path.
    const host = document.createElement("section");
    document.body.appendChild(host);
    const root = createRoot(host);
    const noop = () => {};
    const unused = async () => { throw new Error("Unexpected fixture operation"); };
    const waitFor = async (check: () => boolean, label: string) => {
      const end = performance.now() + 5000;
      while (performance.now() < end) {
        if (check()) return;
        await new Promise<void>((resolve) => requestAnimationFrame(() => resolve()));
      }
      throw new Error("Local plugin catalog fixture timed out: " + label);
    };
    try {
      root.render(React.createElement(PluginsDialog, {
        open: true, onClose: noop, isAdmin: false, modules: partial.getSnapshot().modules,
        pinnedIds: [], onTogglePin: noop, onOpenModule: noop,
        onSetModuleEnabled: unused, onInstallModule: unused, onUninstallModule: unused,
        onUpdateModuleSettings: (id, settings) => partial.updateModuleSettings(id, settings),
      }));
      const settings = () => host.querySelector<HTMLButtonElement>('button[aria-label="Настройки Synthetic fixture"]');
      await waitFor(() => Boolean(settings()), "settings button");
      settings()!.click();
      const note = () => [...host.querySelectorAll("label.field")].find(label =>
        label.textContent?.includes("Retention note"))?.querySelector("input");
      await waitFor(() => Boolean(note()), "settings input");
      const input = note()!;
      input.focus();
      input.value = "Unsaved";
      input.blur();
      await waitFor(() => Boolean(host.querySelector("#plugin-feedback")?.textContent?.includes("Исходные данные сохранены")), "rejected settings feedback");
      require(input.value === "Original", "Rejected settings value remained visible");
      require(localStorage.getItem(key) === original, "Settings rejection changed registry");
    } finally { root.unmount(); host.remove(); }
    // A separate synthetic clean-state phase, not a recovery procedure.
    localStorage.setItem(key, JSON.stringify([row(good)]));
    const a = await open();
    const b = await open();
    await a.updateModule(good.id, {...good, version: "2.0.0"});
    const updated = localStorage.getItem(key);
    await denied(() => b.setModuleEnabled(good.id, false));
    require(localStorage.getItem(key) === updated, "Stale controller overwrote newer state");
    await a.setToken(null);
    await a.setToken("synthetic-session");
    require(a.getSnapshot().modules[0]?.version === "2.0.0", "Same-account relogin failed to restore module");
    await a.setModuleEnabled(good.id, false);
    const reopened = await open();
    require(reopened.getSnapshot().modules[0]?.enabled === false, "Healthy mutation was not persisted");
    return ["local-manifest-incomplete-preserved", "local-manifest-settings-rejection-feedback", "local-manifest-stale-write-rejected", "local-manifest-healthy-relogin"];
  } finally {
    for (const ctrl of controllers.reverse()) await ctrl.dispose();
    localStorage.removeItem(key);
  }
}

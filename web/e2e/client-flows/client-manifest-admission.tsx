import React, { useEffect } from "react";
import { createRoot } from "react-dom/client";
import { PluginsDialog } from "../../src/components/template/TemplateDialogs";
import { useModules } from "../../src/modules/registry";
import type { ClientModuleAdapter, ModuleManifest } from "../../src/modules/contracts";

export async function runClientManifestAdmissionFlow(): Promise<string[]> {
  const account = "synthetic-admission-browser";
  const key = "hc_local_client_plugins_v1:" + account;
  const good: ModuleManifest = {
    id: "community.admission-good", name: "Compatible fixture", version: "1.0.0",
    kind: "client", api_version: "2.0",
    entrypoints: {client: {slot: "modal", view_type: "declarative"}},
  };
  const bad = {...good, id: "community.admission-bad", name: "Invalid version fixture", api_version: "2.0suffix"};
  const big: ModuleManifest = {
    ...good, id: "community.admission-big", name: "Oversized fixture",
    settings_schema: [{key: "note", label: "Note", type: "string", default: "界".repeat(50000)}],
  };
  const invalidShape = {
    ...good, id: "community.admission-shape", name: "Invalid shape fixture",
    permissions: { "ui:rail": true },
  } as unknown as ModuleManifest;
  const row = (m: ModuleManifest) => ({
    module_id: m.id, manifest: m, enabled: true, settings: {},
    installed_by: account, installed_at: 1, updated_at: 1,
  });
  const original = JSON.stringify([row(good), row(bad), row(big), row(invalidShape)]);
  const host = document.createElement("section");
  document.body.appendChild(host);
  const root = createRoot(host);
  const apiFetch = async () => ({modules: []});
  const adapters: ClientModuleAdapter[] = [];
  let runtime: ReturnType<typeof useModules> | undefined;
  const noop = () => {};
  const waitFor = async (check: () => boolean, label: string) => {
    const end = performance.now() + 5000;
    while (performance.now() < end) {
      if (check()) return;
      await new Promise<void>((resolve) => requestAnimationFrame(() => resolve()));
    }
    throw new Error("Client manifest fixture timed out: " + label);
  };
  function Fixture() {
    const m = useModules({token: "synthetic-session", userId: account, apiFetch, adapters});
    useEffect(() => { runtime = m; }, [m]);
    return <PluginsDialog open={true} onClose={noop} isAdmin={false}
      modules={m.modules} registryState={m.registryState} registryError={m.registryError}
      localRegistryIssue={m.localRegistryIssue} onReloadLocalPlugins={m.reloadLocalPlugins}
      pinnedIds={[]} onTogglePin={noop} onOpenModule={noop}
      onSetModuleEnabled={m.setModuleEnabled} onInstallModule={m.installModule}
      onInstallLocalModule={m.installLocalClientModule}
      onUninstallModule={m.uninstallModule} onUpdateModuleSettings={m.updateModuleSettings} />;
  }
  function require(condition: unknown, detail: string) {
    if (!condition) throw new Error(detail);
  }
  const alert = () => host.querySelector("#plugins-local-registry-issue");
  try {
    localStorage.setItem(key, original);
    root.render(<Fixture />);
    await waitFor(() => runtime?.registryState === "ready", "ready");
    require(runtime?.modules.length === 1 && runtime.modules[0].module_id === good.id,
      "Incompatible manifest remains active");
    await waitFor(() => Boolean(alert()), "retained registry warning");
    require(alert()?.textContent?.includes("исходные данные сохранены"), "Missing preservation warning");
    const retry = () => alert()?.querySelector<HTMLButtonElement>("button");
    require(retry(), "Missing read-only recheck control");
    retry()!.click();
    await waitFor(() => runtime?.localRegistryIssue != null, "still incomplete");
    require(localStorage.getItem(key) === original, "Recheck changed incompatible registry bytes");
    // Simulated external repair only in the temporary browser profile.
    const repaired = JSON.stringify([row(good)]);
    localStorage.setItem(key, repaired);
    retry()!.click();
    await waitFor(() => !alert() && runtime?.localRegistryIssue === null, "compatible registry rechecked");
    require(localStorage.getItem(key) === repaired, "Recheck rewrote repaired registry");
    const newId = "community.admission-new";
    await runtime!.installLocalClientModule({...good, id: newId});
    await waitFor(() => Boolean(runtime?.modules.some(m => m.module_id === newId)), "healthy install");
    require(JSON.parse(localStorage.getItem(key) || "[]").length === 2, "Healthy install not persisted");
    const before = localStorage.getItem(key);
    for (const invalid of [bad, big, invalidShape]) {
      let rejected = false;
      try { await runtime!.installLocalClientModule(invalid); } catch { rejected = true; }
      require(rejected && localStorage.getItem(key) === before, "Invalid manifest changed healthy state");
    }
    let invalidUpdateRejected = false;
    try {
      await runtime!.updateModule(newId, {...invalidShape, id: newId});
    } catch { invalidUpdateRejected = true; }
    require(invalidUpdateRejected && localStorage.getItem(key) === before, "Invalid update changed healthy state");
    return ["client-manifest-incompatible-hidden", "client-manifest-readonly-recheck", "client-manifest-admission-rejection", "client-manifest-json-shape-retention"];
  } finally {
    root.unmount();
    host.remove();
    localStorage.removeItem(key);
  }
}

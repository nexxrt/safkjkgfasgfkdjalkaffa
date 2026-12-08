import React from "react";
import { createRoot } from "react-dom/client";
import { TemplateWorkspace } from "../../src/components/template/TemplateWorkspace";
import { makeWorkspaceProps } from "../../src/components/template/__tests__/workspace-fixture";
import { useModules } from "../../src/modules/registry";
import type { ClientModuleAdapter, ModuleState } from "../../src/modules/contracts";

export async function runModuleCatalogRoutingFlow(): Promise<string[]> {
  const host = document.createElement("section");
  document.body.appendChild(host);
  const root = createRoot(host);
  const state = (id: string, kind: "client" | "server"): ModuleState => ({
    module_id: id, kind, version: "1.0.0", builtin: false,
    enabled: true, status: "active", settings: {},
    manifest: {
      id, name: id, kind, version: "1.0.0", api_version: "2.0",
      permissions: kind === "client" ? ["ui:rail"] : [],
      entrypoints: kind === "client" ? {client: {slot: "modal", view_type: "declarative"}} : {server: {actions: ["status"]}},
    },
  });
  const failed = state("community.catalog-failed", "client");
  const unknown = state("community.catalog-unknown", "client");
  const server = state("community.catalog-server", "server");
  const apiFetch = async (path: string) => path === "/api/modules" ? {modules: [failed, unknown, server]} : {};
  const adapter: ClientModuleAdapter = {
    id: failed.module_id,
    onActivate() { throw new Error("Synthetic activation failure"); },
  };
  const adapters = [adapter];
  let runtime: ReturnType<typeof useModules> | undefined;
  const props = makeWorkspaceProps();
  function Fixture() {
    const m = useModules({token: "synthetic-catalog-session", apiFetch, adapters});
    runtime = m;
    return <TemplateWorkspace {...props} modules={m.modules}
      registryState={m.registryState} registryError={m.registryError}
      isModuleEnabled={m.isModuleEnabled} resolveModuleContributions={m.resolveContributions}
      localDisabledIds={m.localDisabledIds} onSetModuleLocallyDisabled={m.setModuleLocallyDisabled} />;
  }
  const waitFor = async (test: () => boolean, label: string) => {
    const end = performance.now() + 5000;
    while (performance.now() < end) {
      if (test()) return;
      await new Promise<void>(resolve => requestAnimationFrame(() => resolve()));
    }
    throw new Error("Module catalog fixture timed out: " + label);
  };
  const catalog = () => host.querySelector<HTMLDialogElement>("#plugin-catalog")?.closest("dialog");
  const custom = () => host.querySelector<HTMLDialogElement>("#custom-module-dialog");
  const click = (selector: string) => {
    const el = host.querySelector<HTMLButtonElement>(selector);
    if (!el) throw new Error("Missing module catalog control: " + selector);
    el.click();
  };
  async function openCatalog() {
    click('button[aria-label="Плагины и модули"]');
    await waitFor(() => Boolean(catalog()?.open), "catalog open");
  }
  const clickModule = (id: string) => click('[data-catalog-plugin="' + id + '"] button.item');
  try {
    root.render(<Fixture />);
    await waitFor(() => runtime?.adapterStates[failed.module_id] === "failed", "failed adapter");
    await openCatalog();
    clickModule(failed.module_id);
    // Wait for React to commit the click outcome, not a fixed arbitrary delay.
    await new Promise<void>(resolve => requestAnimationFrame(() => requestAnimationFrame(() => resolve())));
    if (custom()?.open || !catalog()?.open) throw new Error("Catalog bypassed absent runtime contribution");
    clickModule(unknown.module_id);
    await waitFor(() => Boolean(custom()?.open && custom()?.textContent?.includes(unknown.module_id)), "declarative module open");
    click('#custom-module-dialog button[aria-label="Закрыть модуль"]');
    await waitFor(() => !custom()?.open, "custom close");
    await openCatalog();
    clickModule(server.module_id);
    await waitFor(() => Boolean(custom()?.open && custom()?.textContent?.includes(server.module_id)), "server module open");
    if (host.querySelector('[data-plugin="' + server.module_id + '"]')) throw new Error("Server-only module contributed a rail");
    return ["module-catalog-failed-adapter-denied", "module-catalog-unknown-open", "module-catalog-server-open"];
  } finally { root.unmount(); host.remove(); }
}

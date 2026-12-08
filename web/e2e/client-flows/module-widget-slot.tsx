import React, { useState } from "react";
import { createRoot } from "react-dom/client";
import { TemplateWorkspace } from "../../src/components/template/TemplateWorkspace";
import { makeWorkspaceProps } from "../../src/components/template/__tests__/workspace-fixture";
import { useModules } from "../../src/modules/registry";
import { createTamagotchiAdapter } from "../../src/composition/official-widgets";
import { BUILTIN_MODULE_IDS, type ModuleState } from "../../src/modules/contracts";

export async function runModuleWidgetSlotFlow(): Promise<string[]> {
  const host = document.createElement("section");
  document.body.appendChild(host);
  const root = createRoot(host);
  const pet: ModuleState = {
    module_id: BUILTIN_MODULE_IDS.TAMAGOTCHI, builtin: true, kind: "hybrid", version: "2.0.0",
    enabled: true, status: "active", settings: {},
    manifest: {
      id: BUILTIN_MODULE_IDS.TAMAGOTCHI, builtin: true, name: "Synthetic pet",
      kind: "hybrid", version: "2.0.0", api_version: "2.0", permissions: ["ui:rail", "telemetry:read"],
      entrypoints: {client: {slot: "widget", view_type: "builtin", builtin_view: "tamagotchi"}},
    },
  };
  let opens = 0;
  let fail = true;
  const open = () => { opens++; };
  const petAdapter = createTamagotchiAdapter(open);
  petAdapter.onActivate = () => { if (fail) throw new Error("Synthetic widget activation failure"); };
  const generic: ModuleState = {
    ...pet, module_id: "community.widget-example", builtin: false, kind: "client",
    manifest: {
      id: "community.widget-example", name: "Synthetic widget", kind: "client",
      version: "1.0.0", api_version: "2.0", permissions: [],
      entrypoints: {client: {slot: "widget", view_type: "declarative"}},
    },
  };
  let genericOpens = 0;
  const adapters = [petAdapter, {
    id: generic.module_id,
    getContributions: () => ({moduleId: generic.module_id, widgets: [{
      id: "example", moduleId: generic.module_id, slot: "rail-footer" as const,
      onOpen: () => { genericOpens++; },
      render: (onOpen: () => void) => <button data-testid="generic-widget" onClick={onOpen}>Synthetic widget</button>,
    }]}),
  }];
  let runtime: ReturnType<typeof useModules> | undefined;
  let updateConnection: (connected: boolean) => void = () => {};
  const apiFetch = async (path: string) => path === "/api/modules" ? {modules: [generic, pet]} : {};
  const props = makeWorkspaceProps();
  function Fixture() {
    const [connected, setConnected] = useState(true);
    updateConnection = setConnected;
    const m = useModules({token: "synthetic-widget-session", userId: "synthetic-widget-projection-user", apiFetch, adapters});
    runtime = m;
    return <TemplateWorkspace {...props} wsConnected={connected}
      modules={m.modules} registryState={m.registryState} registryError={m.registryError}
      isModuleEnabled={m.isModuleEnabled} resolveModuleContributions={m.resolveContributions}
      localDisabledIds={m.localDisabledIds} onSetModuleLocallyDisabled={m.setModuleLocallyDisabled} />;
  }
  const waitFor = async (test: () => boolean, label: string) => {
    const end = performance.now() + 5000;
    while (performance.now() < end) {
      if (test()) return;
      await new Promise<void>(resolve => requestAnimationFrame(() => resolve()));
    }
    throw new Error("Widget fixture timed out: " + label);
  };
  const widget = () => host.querySelector<HTMLButtonElement>('.rail-footer [data-testid="tamagotchi-pet"]');
  const mobile = () => host.querySelector<HTMLButtonElement>('.mobile-account [data-module-widget="builtin.tamagotchi:monitor"]');
  try {
    root.render(<Fixture />);
    await waitFor(() => runtime?.adapterStates[pet.module_id] === "failed", "failed adapter");
    if (widget()) throw new Error("Failed pet adapter still renders widget");
    await waitFor(() => Boolean(host.querySelector('.rail-footer [data-testid="generic-widget"]')), "generic widget");
    host.querySelector<HTMLButtonElement>('.rail-footer [data-testid="generic-widget"]')!.click();
    if (genericOpens !== 1) throw new Error("Generic widget did not dispatch once");
    fail = false;
    await runtime!.refreshModules();
    await waitFor(() => Boolean(widget() && mobile()), "registered widget surfaces");
    if (widget()!.nextElementSibling?.getAttribute("aria-label") !== "Настройки") throw new Error("Pet moved from original footer position");
    widget()!.click();
    mobile()!.click();
    if (opens !== 2) throw new Error("Widget actions did not dispatch");
    updateConnection(false);
    await waitFor(() => widget()?.dataset.health === "dead", "live disconnected state");
    updateConnection(true);
    await waitFor(() => widget()?.dataset.health === "ok", "live reconnect state");
    runtime!.setModuleLocallyDisabled(pet.module_id, true);
    await waitFor(() => !widget() && !mobile(), "disabled widget");
    runtime!.setModuleLocallyDisabled(pet.module_id, false);
    await runtime!.refreshModules();
    await waitFor(() => Boolean(widget() && mobile()), "restored widget");
    widget()!.click();
    if (Number(opens) !== 3) throw new Error("Restored widget did not dispatch");
    // Install via the normal registry API in the isolated synthetic test profile.
    const id = "community.widget-declarative";
    await runtime!.installLocalClientModule({
      id, name: "Synthetic declarative widget", kind: "client", version: "1.0.0",
      api_version: "2.0", icon: "activity", permissions: ["ui:rail"],
      entrypoints: {client: {slot: "widget", view_type: "declarative", title: "Synthetic own view"}},
    });
    const dataWidget = () => host.querySelector<HTMLButtonElement>('.rail-footer [data-declarative-widget="' + id + '"]');
    const dataMobile = () => host.querySelector<HTMLButtonElement>('.mobile-account [data-declarative-widget="' + id + '"]');
    const ownView = () => host.querySelector<HTMLDialogElement>("#custom-module-dialog");
    await waitFor(() => Boolean(dataWidget() && dataMobile()), "declarative install");
    if (adapters.some(a => a.id === id)) throw new Error("Declarative widget required a compiled adapter");
    if (host.querySelector('[data-plugin="' + id + '"]')) throw new Error("Default widget duplicated pinned rail");
    dataWidget()!.click();
    await waitFor(() => Boolean(ownView()?.open && ownView()?.textContent?.includes(id)), "declarative own view");
    host.querySelector<HTMLButtonElement>('#custom-module-dialog button[aria-label="Закрыть модуль"]')!.click();
    await waitFor(() => !ownView()?.open, "view closed");
    dataMobile()!.click();
    await waitFor(() => Boolean(ownView()?.open && ownView()?.textContent?.includes(id)), "declarative mobile own view");
    host.querySelector<HTMLButtonElement>('#custom-module-dialog button[aria-label="Закрыть модуль"]')!.click();
    await waitFor(() => !ownView()?.open, "mobile view closed");
    host.querySelector<HTMLButtonElement>('button[aria-label="Плагины и модули"]')!.click();
    await waitFor(() => Boolean(host.querySelector("#plugin-catalog")?.closest("dialog")?.open), "declarative catalog");
    host.querySelector<HTMLButtonElement>('[data-plugin-tab="personal"]')!.click();
    const pin = () => host.querySelector<HTMLButtonElement>('[data-catalog-plugin="' + id + '"] button[aria-label="Закрепить Synthetic declarative widget"]');
    await waitFor(() => Boolean(pin()), "declarative pin control");
    pin()!.click();
    await waitFor(() => !dataWidget() && !!host.querySelector('[data-plugin="' + id + '"]'), "pin without duplicate");
    host.querySelector<HTMLButtonElement>('button[aria-label="Закрыть плагины"]')!.click();
    host.querySelector<HTMLButtonElement>('[data-plugin="' + id + '"] button.pinned-icon')!.click();
    await waitFor(() => Boolean(ownView()?.open && ownView()?.textContent?.includes(id)), "pinned own view");
    host.querySelector<HTMLButtonElement>('#custom-module-dialog button[aria-label="Закрыть модуль"]')!.click();
    await waitFor(() => !ownView()?.open, "pinned view closed");
    host.querySelector<HTMLButtonElement>('[data-plugin="' + id + '"] button.unpin')!.click();
    await waitFor(() => !!dataWidget() && !host.querySelector('[data-plugin="' + id + '"]'), "unpin returns footer");
    await runtime!.setModuleEnabled(id, false);
    await waitFor(() => !dataWidget() && !dataMobile(), "declarative disabled");
    await runtime!.setModuleEnabled(id, true);
    await waitFor(() => Boolean(dataWidget() && dataMobile()), "declarative enabled");
    await runtime!.uninstallModule(id);
    await waitFor(() => !dataWidget() && !dataMobile(), "declarative removed");
    return ["module-widget-failed-hidden", "module-widget-desktop-mobile", "module-widget-live-state", "module-widget-disable-reenable", "module-generic-widget",
      "declarative-widget-install", "declarative-widget-own-view", "declarative-widget-mobile-view", "declarative-widget-pin", "declarative-widget-disable-reenable", "declarative-widget-remove"];
  } finally { root.unmount(); host.remove(); }
}

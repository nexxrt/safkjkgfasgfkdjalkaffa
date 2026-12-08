import React, { useState } from "react";
import { createRoot } from "react-dom/client";
import { TemplateWorkspace } from "../../src/components/template/TemplateWorkspace";
import { makeWorkspaceProps, ADMIN_SESSION, MEMBER_SESSION } from "../../src/components/template/__tests__/workspace-fixture";
import { useModules } from "../../src/modules/registry";
import { createBuiltinClientAdapters } from "../../src/modules/builtin-adapters";
import { BUILTIN_MODULE_IDS, SOUNDPAD_PLUGIN_MANIFEST, type ModuleState } from "../../src/modules/contracts";

export async function runModuleCallContributionsFlow(): Promise<string[]> {
  const host = document.createElement("section");
  document.body.appendChild(host);
  const root = createRoot(host);
  const state = (manifest: ModuleState["manifest"]): ModuleState => ({
    module_id: manifest.id, kind: manifest.kind, version: manifest.version, builtin: Boolean(manifest.builtin),
    enabled: true, status: "active", settings: {}, manifest,
  });
  const soundpad = state(SOUNDPAD_PLUGIN_MANIFEST);
  const mcp = state({
    id: BUILTIN_MODULE_IDS.MCP, name: "Synthetic MCP", version: "2.0.0", kind: "hybrid", builtin: true,
    api_version: "2.0", permissions: ["ui:settings_tab", "ui:command_palette"],
    entrypoints: {client: {slot: "settings_tab", view_type: "builtin", builtin_view: "mcp"}},
  });
  const generic = state({
    id: "community.call-control", name: "Synthetic call extension", version: "1.0.0", kind: "client",
    api_version: "2.0", permissions: [], entrypoints: {client: {slot: "modal", view_type: "declarative"}},
  });
  let genericOpens = 0;
  let opens = 0;
  let fail = true;
  const openSoundpad = () => { opens++; };
  const bindings = {openWhiteboard: () => {}, openSoundpad};
  const adapters = createBuiltinClientAdapters(bindings);
  adapters.push({
    id: generic.module_id,
    getContributions: () => ({moduleId: generic.module_id, callActions: [{
      id: "example", moduleId: generic.module_id, label: "Synthetic", title: "Synthetic call extension",
      icon: "puzzle", onRun: () => { genericOpens++; },
    }]}),
  });
  const soundpadAdapter = adapters.find(a => a.id === soundpad.module_id)!;
  soundpadAdapter.onActivate = () => { if (fail) throw new Error("Synthetic Soundpad activation failure"); };
  const apiFetch = async (path: string) => path === "/api/modules" ? {modules: [soundpad, mcp, generic]} : {};
  const props = makeWorkspaceProps({activeChannelId: "voice-1", activeVoiceChannelId: "voice-1", callStatus: "connected"});
  let runtime: ReturnType<typeof useModules> | undefined;
  let changeRole: (admin: boolean) => void = () => {};
  function Fixture() {
    const [admin, setAdmin] = useState(true);
    changeRole = setAdmin;
    const m = useModules({token: "synthetic-call-session", apiFetch, adapters});
    runtime = m;
    return <TemplateWorkspace {...props} session={admin ? ADMIN_SESSION : MEMBER_SESSION}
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
    throw new Error("Call contribution fixture timed out: " + label);
  };
  const button = () => host.querySelector<HTMLButtonElement>('button.call-action[aria-label="Soundpad"]');
  const settings = () => host.querySelector<HTMLDialogElement>("#settings-dialog");
  const click = (selector: string) => {
    const el = host.querySelector<HTMLButtonElement>(selector);
    if (!el) throw new Error("Missing call fixture control: " + selector);
    el.click();
  };
  async function openMcp() {
    click('button[aria-label="Плагины и модули"]');
    await waitFor(() => Boolean(host.querySelector("#plugin-catalog")?.closest("dialog")?.open), "catalog open");
    click('[data-catalog-plugin="' + mcp.module_id + '"] button.item');
  }
  try {
    root.render(<Fixture />);
    await waitFor(() => runtime?.adapterStates[soundpad.module_id] === "failed", "failed adapter");
    if (button()) throw new Error("Failed Soundpad adapter still has call control");
    await waitFor(() => Boolean(host.querySelector('button.call-action[aria-label="Synthetic call extension"]')), "generic call action");
    click('button.call-action[aria-label="Synthetic call extension"]');
    if (genericOpens !== 1) throw new Error("Generic call contribution did not dispatch once");
    fail = false;
    await runtime!.refreshModules();
    await waitFor(() => Boolean(button()), "active soundpad");
    button()!.click();
    if (opens !== 1) throw new Error("Soundpad call action did not dispatch once");
    runtime!.setModuleLocallyDisabled(soundpad.module_id, true);
    await waitFor(() => !button(), "disabled soundpad");
    runtime!.setModuleLocallyDisabled(soundpad.module_id, false);
    await runtime!.refreshModules();
    await waitFor(() => Boolean(button()), "reenabled soundpad");
    button()!.click();
    if (Number(opens) !== 2) throw new Error("Fresh call action did not dispatch");
    await openMcp();
    await waitFor(() => Boolean(settings()?.open && host.querySelector("#settings-panel-mcp:not([hidden])")), "admin MCP tab");
    click('#settings-dialog button[aria-label="Закрыть настройки"]');
    await waitFor(() => !settings()?.open, "settings closed");
    changeRole(false);
    await waitFor(() => !host.querySelector("#settings-panel-mcp"), "member role");
    await openMcp();
    await waitFor(() => Boolean(host.querySelector("#notice")?.textContent?.includes("только администраторам")), "member denied");
    if (settings()?.open) throw new Error("Member opened admin settings");
    return ["module-call-failed-hidden", "module-call-active-dispatch", "module-call-disable-reenable", "module-mcp-admin-member-navigation", "module-generic-call-action"];
  } finally { root.unmount(); host.remove(); }
}

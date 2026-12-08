import React from "react";
import { createRoot } from "react-dom/client";
import { flushSync } from "react-dom";
import { ModuleRuntimeController } from "../../src/modules/registry";
import type { ModuleManifest } from "../../src/modules/contracts";
import type { WidgetPresentationBinding, WidgetPresentationPolicy } from "../../src/modules/widget-presentation-capability";
import type { PresentationFacts } from "../../src/modules/widget-presentation";
import { WidgetFrameDrawing } from "../../src/modules/WidgetDrawing";

export async function runWidgetPresentationCapabilityFlow(): Promise<string[]> {
  const account = "synthetic-presentation-capability-browser";
  const id = "community.presentation-capability-browser";
  const manifest: ModuleManifest = {id, name:"Synthetic data drawing", kind:"client", version:"1.0.0",
    api_version:"2.0", permissions:["ui:rail","telemetry:read"],
    entrypoints:{client:{slot:"widget",view_type:"declarative"}}};
  const ctrl = new ModuleRuntimeController(async()=>({modules:[]}));
  const host = document.createElement("section");
  document.body.appendChild(host);
  const root = createRoot(host);
  let installed = false;
  let opens = 0;
  let approvedBinding: string | undefined;
  let allowSelection = false;
  let allowOpen = false;
  const facts: PresentationFacts = {connected:true,latencyMs:20,idleSeconds:0,loadHigh:false,
    hasServerVersion:true,updateAvailable:false};
  const response = await fetch("/widget-presentation-fixture.json");
  if (!response.ok) throw new Error("Missing presentation resource");
  const raw = await response.text();
  // This is a fixed fixture digest, not a production publisher signature.
  const approvedDigest = "22f47ee4915a6b391c6a26af47e4c616c6c1784cdbede1f0a80a14d184ee7473";
  const policy: WidgetPresentationPolicy = request =>
    request.accountId === account && request.moduleId === id && request.moduleVersion === "1.0.0" &&
    request.artifactSha256 === approvedDigest && request.bindingId === approvedBinding &&
    (request.operation === "select-frame" ?
      allowSelection && request.facts.join(",") === "connected,hasServerVersion,idleSeconds,latencyMs,loadHigh,updateAvailable" :
      allowOpen && request.facts.length === 0);
  const bind = () => ctrl.bindWidgetPresentation(id, raw, policy, mod => {
    if (mod.module_id !== id) throw new Error("Cross-module action target");
    opens++;
  });
  const button = () => host.querySelector<HTMLButtonElement>("[data-capability-widget]");
  function render(binding: WidgetPresentationBinding, snapshot: PresentationFacts = facts) {
    const selection = binding.select(snapshot);
    flushSync(()=>root.render(selection ? <button data-capability-widget="" onClick={()=>binding.open()}>
      <WidgetFrameDrawing selection={selection}/></button> : null));
  }
  try {
    ctrl.setUserId(account);
    await ctrl.setToken("synthetic-capability-session");
    await ctrl.installLocalClientModule(manifest);
    installed = true;
    const original = await bind();
    render(original);
    if (button() || original.open()) throw new Error("Manifest alone granted widget capability");
    approvedBinding = original.identity.bindingId;
    allowSelection = true;
    render(original);
    if (!button()?.querySelector("svg")) throw new Error("Approved frame missing");
    button()!.click();
    if (opens !== 0) throw new Error("Selection grant also allowed opening");
    allowOpen = true;
    button()!.click();
    if (Number(opens) !== 1) throw new Error("Approved own-module opening missing");
    render(original,{...facts,connected:false});
    if (button()?.querySelector("svg rect")?.getAttribute("fill") !== "#18181b") throw new Error("Live frame selection failed");
    ctrl.setModuleLocallyDisabled(id,true);
    // Click the retained DOM before the next projection; its stale handler is denied.
    button()!.click();
    if (Number(opens) !== 1) throw new Error("Retained DOM action survived disable");
    render(original);
    if (button()) throw new Error("Retired widget still projected");
    ctrl.setModuleLocallyDisabled(id,false);
    const fresh = await bind();
    render(fresh);
    if (button() || fresh.open()) throw new Error("Old grant was inherited by new binding");
    approvedBinding = fresh.identity.bindingId;
    render(fresh);
    if (!button()) throw new Error("Fresh binding not rendered");
    allowOpen = false;
    button()!.click();
    if (Number(opens) !== 1) throw new Error("Owner action revocation ignored");
    allowSelection = false;
    render(fresh);
    if (button()) throw new Error("Owner read revocation ignored");
    allowSelection = true;
    allowOpen = true;
    fresh.revoke();
    render(fresh);
    if (button() || fresh.open()) throw new Error("Explicit handle revocation ignored");
    return ["widget-capability-explicit-approval", "widget-capability-own-action-and-facts",
      "widget-capability-retired-dom", "widget-capability-fresh-approval-and-revoke"];
  } finally {
    root.unmount();
    host.remove();
    if (installed) await ctrl.uninstallModule(id);
    await ctrl.dispose();
  }
}

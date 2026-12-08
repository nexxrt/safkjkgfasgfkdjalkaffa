import React from "react";
import { createRoot } from "react-dom/client";
import { flushSync } from "react-dom";
import { ModuleRuntimeController } from "../../src/modules/registry";
import type { ModuleManifest } from "../../src/modules/contracts";
import type { WidgetPresentationOwner, WidgetPresentationSession } from "../../src/modules/widget-presentation-session";
import type { PresentationFacts, PresentationFactName } from "../../src/modules/widget-presentation";
import { ManagedWidgetPresentation } from "../../src/modules/ManagedWidgetPresentation";

export async function runWidgetPresentationSessionFlow(): Promise<string[]> {
  const account = "synthetic-presentation-session-browser";
  const id = "community.presentation-session-browser";
  const manifest: ModuleManifest = {id,name:"Synthetic managed widget",kind:"client",version:"1.0.0",
    api_version:"2.0",permissions:["ui:rail","telemetry:read"],
    entrypoints:{client:{slot:"widget",view_type:"declarative"}}};
  const ctrl = new ModuleRuntimeController(async()=>({modules:[]}));
  const host = document.createElement("section");
  document.body.appendChild(host);
  const root = createRoot(host);
  const facts: PresentationFacts = {connected:true,latencyMs:20,idleSeconds:0,loadHigh:false,
    hasServerVersion:true,updateAvailable:false};
  const required: PresentationFactName[] = ["connected","hasServerVersion","idleSeconds","latencyMs","loadHigh","updateAvailable"];
  const subscribers = new Set<()=>void>();
  const label = "Managed synthetic widget";
  let allowed = true;
  let opens = 0;
  let installed = false;
  const owner: WidgetPresentationOwner = {
    authorize: request => allowed && request.accountId === account && request.moduleId === id &&
      request.moduleVersion === "1.0.0" &&
      request.artifactSha256 === "22f47ee4915a6b391c6a26af47e4c616c6c1784cdbede1f0a80a14d184ee7473" &&
      (request.operation === "select-frame" ? request.facts.join(",") === required.join(",") : request.facts.length === 0),
    subscribe: fn=>{subscribers.add(fn);return ()=>{subscribers.delete(fn);};},
  };
  const changeOwner = (next:boolean) => {allowed=next;for(const fn of [...subscribers]) fn();};
  const button = () => host.querySelector<HTMLButtonElement>("button[aria-label='Managed synthetic widget']");
  const waitFor = async (condition:()=>boolean,description:string) => {
    const end = performance.now()+10000;
    while (!condition()) {
      if (performance.now() >= end) throw new Error("Managed widget: "+description);
      await new Promise<void>(resolve=>requestAnimationFrame(()=>resolve()));
    }
  };
  try {
    const response = await fetch("/widget-presentation-fixture.json");
    if (!response.ok) throw new Error("Missing presentation resource");
    const raw = await response.text();
    ctrl.setUserId(account);
    await ctrl.setToken("synthetic-session-token");
    await ctrl.installLocalClientModule(manifest);
    installed = true;
    const create = () => ctrl.createManagedWidgetPresentation(id,raw,owner,mod=>{
      if(mod.module_id!==id) throw new Error("Cross-module target");
      opens++;
    });
    const mount = (session:WidgetPresentationSession) => {
      flushSync(()=>root.render(<ManagedWidgetPresentation session={session} facts={facts} label={label}/>));
    };
    const first = await create();
    mount(first);
    if(button()) throw new Error("Default approval leaked into view");
    if(!first.approve("select-frame",required,60000)) throw new Error("Selection approval failed");
    await waitFor(()=>!!button()?.querySelector("svg"),"approved drawing did not appear");
    if(!button()!.disabled) throw new Error("Read approval also enabled action");
    if(!first.approve("open-own-module",[],60000)) throw new Error("Action approval failed");
    await waitFor(()=>button()?.disabled===false,"action approval did not update button");
    button()!.click();
    if(opens!==1) throw new Error("Approved click did not dispatch");
    first.revoke("open-own-module");
    await waitFor(()=>button()?.disabled===true,"action revocation did not disable button");
    if(!button()?.querySelector("svg")) throw new Error("Action revoke removed permitted drawing");
    first.approve("open-own-module",[],60000);
    await waitFor(()=>button()?.disabled===false,"action reapproval missing");
    const retained=button()!;
    changeOwner(false);
    retained.click();
    if(opens!==1) throw new Error("Stale button dispatched after owner revoke");
    await waitFor(()=>!button(),"owner revoke did not remove drawing");
    changeOwner(true);
    await new Promise<void>(resolve=>requestAnimationFrame(()=>resolve()));
    if(button() || first.open()) throw new Error("Restored owner policy resurrected grants");
    first.approve("select-frame",required,60000);
    first.approve("open-own-module",[],1500);
    await waitFor(()=>button()?.disabled===false,"temporary action approval missing");
    await waitFor(()=>button()?.disabled===true,"action expiry did not update view");
    if(!button()) throw new Error("Independent drawing grant was lost");
    first.approve("select-frame",required,1500);
    await waitFor(()=>!button(),"selection expiry did not remove view");
    first.approve("select-frame",required,60000);
    first.approve("open-own-module",[],60000);
    await waitFor(()=>button()?.disabled===false,"reapproved drawing missing");
    const stale=button()!;
    ctrl.setModuleLocallyDisabled(id,true);
    stale.click();
    if(opens!==1) throw new Error("Stale button dispatched after module disable");
    await waitFor(()=>!button(),"disabled module remained visible");
    if(subscribers.size!==0) throw new Error("Disabled module retained owner subscription");
    ctrl.setModuleLocallyDisabled(id,false);
    const second=await create();
    mount(second);
    if(button()||second.open()) throw new Error("New session inherited grant");
    second.approve("select-frame",required,60000);
    await waitFor(()=>!!button(),"fresh approval did not project");
    await ctrl.uninstallModule(id);
    installed=false;
    await waitFor(()=>!button(),"uninstalled module remained visible");
    if(subscribers.size!==0) throw new Error("Uninstalled module retained subscription");
    return ["widget-session-reactive-grants","widget-session-owner-revocation",
      "widget-session-automatic-expiry","widget-session-lifecycle-cleanup"];
  } finally {
    root.unmount();
    host.remove();
    try {if(installed) await ctrl.uninstallModule(id);} finally {await ctrl.dispose();}
  }
}

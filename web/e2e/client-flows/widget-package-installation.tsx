import React from "react";
import { createRoot } from "react-dom/client";
import { flushSync } from "react-dom";
import { ModuleRuntimeController } from "../../src/modules/registry";
import type { ModuleManifest } from "../../src/modules/contracts";
import { verifyWidgetPackage, type VerifiedWidgetPackageIdentity } from "../../src/modules/widget-package-verification";
import type { WidgetPackageInstallPolicy } from "../../src/modules/widget-package-installation";
import { ManagedWidgetPresentation } from "../../src/modules/ManagedWidgetPresentation";
import type { WidgetPresentationRequest } from "../../src/modules/widget-presentation-capability";
import type { WidgetPresentationSession } from "../../src/modules/widget-presentation-session";
import type { PresentationFacts, PresentationFactName } from "../../src/modules/widget-presentation";

export async function runSignedWidgetInstallationFlow(): Promise<string[]> {
  const account="synthetic-signed-installation-browser";
  const id="community.signed-widget-browser";
  const host=document.createElement("section");
  document.body.appendChild(host);
  const root=createRoot(host);
  const facts:PresentationFacts={connected:true,latencyMs:20,idleSeconds:0,loadHigh:false,hasServerVersion:true,updateAvailable:false};
  const required:PresentationFactName[]=["connected","hasServerVersion","idleSeconds","latencyMs","loadHigh","updateAvailable"];
  let ctrl=new ModuleRuntimeController(async()=>({modules:[]}));
  let installed=false, opens=0;
  let approvedGeneration:string|undefined;
  const button=()=>host.querySelector<HTMLButtonElement>("button[aria-label='Installed signed widget']");
  const waitFor=async(condition:()=>boolean,label:string)=>{
    const end=performance.now()+5000;
    while(!condition()){
      if(performance.now()>=end) throw new Error("Signed install: "+label);
      await new Promise<void>(r=>requestAnimationFrame(()=>r()));
    }
  };
  const denied=async(fn:()=>Promise<unknown>,label:string)=>{
    try {await fn();}catch{return;}
    throw new Error("Signed install accepted "+label);
  };
  const start=async()=>{ctrl.setUserId(account);await ctrl.setToken("synthetic-signed-installation-session");};
  const mount=(session:WidgetPresentationSession)=>flushSync(()=>root.render(
    <ManagedWidgetPresentation session={session} facts={facts} label="Installed signed widget"/>));
  try{
    const responses=await Promise.all([
      fetch("/signed-widget-fixture.json"),fetch("/signed-widget-update-fixture.json"),fetch("/signed-widget-test-trust.json"),
    ]);
    if(responses.some(r=>!r.ok)) throw new Error("Signed installation fixtures unavailable");
    const [raw,nextRaw,trust]=await Promise.all([responses[0].text(),responses[1].text(),responses[2].json()]);
    const pin=trust.pinnedPublicKey as string;
    const verified=verifyWidgetPackage(raw,pin), next=verifyWidgetPackage(nextRaw,pin);
    const installPolicy:WidgetPackageInstallPolicy=r=>r.accountId===account && r.identity.moduleId===id &&
      r.identity.publisherKeySha256===verified.identity.publisherKeySha256 &&
      [verified.identity.packageSha256,next.identity.packageSha256].includes(r.identity.packageSha256);
    await start();
    await denied(()=>ctrl.installSignedWidgetPackage(raw,pin,()=>false),"unapproved package");
    if(ctrl.getSnapshot().modules.length) throw new Error("Denied package wrote registry");
    const first=await ctrl.installSignedWidgetPackage(raw,pin,installPolicy);
    installed=true;
    if(first.enabled||!first.widget_package) throw new Error("Installation was not staged disabled");
    const gen=first.widget_package.generation;
    await ctrl.dispose();
    ctrl=new ModuleRuntimeController(async()=>({modules:[]}));
    await start();
    const restored=ctrl.getSnapshot().modules.find(m=>m.module_id===id);
    if(restored?.widget_package?.generation!==gen||restored.widget_package.envelope!==raw||restored.enabled)
      throw new Error("Restored package or generation differs");
    const owner={
      authorize:(request:WidgetPresentationRequest,identity:VerifiedWidgetPackageIdentity,generation:string|null)=>
        request.accountId===account && request.moduleId===id && generation===approvedGeneration &&
        identity.publisherKeySha256===verified.identity.publisherKeySha256,
      subscribe:()=>()=>{},
    };
    const create=(pkg:string)=>ctrl.createVerifiedWidgetPresentation(id,pkg,pin,owner,mod=>{
      if(mod.module_id!==id) throw new Error("Wrong target");
      opens++;
    });
    await denied(()=>create(raw),"disabled install");
    await ctrl.setModuleEnabled(id,true);
    if(ctrl.resolveContributions({isAdmin:false}).length) throw new Error("Signed package leaked ordinary contributions");
    await denied(()=>ctrl.updateModule(id,{...JSON.parse(verified.manifest),version:"2.0.0"} as ModuleManifest),"unsigned update");
    const session=await create(raw);
    mount(session);
    if(session.approve("select-frame",required,60000)||button()) throw new Error("Installation approval became a resource grant");
    approvedGeneration=gen;
    if(!session.approve("select-frame",required,60000)||!session.approve("open-own-module",[],60000))
      throw new Error("Signed install approval missing");
    await waitFor(()=>!!button()&&!button()!.disabled,"first widget missing");
    button()!.click();
    if(opens!==1) throw new Error("First action failed");
    await denied(()=>ctrl.installSignedWidgetPackage(raw,pin,installPolicy),"equal version");
    const updated=await ctrl.installSignedWidgetPackage(nextRaw,pin,installPolicy);
    if(updated.enabled||updated.widget_package?.generation===gen||session.open()) throw new Error("Update inherited generation or authority");
    await waitFor(()=>!button(),"old widget remained");
    await denied(()=>ctrl.installSignedWidgetPackage(raw,pin,installPolicy),"rollback");
    await ctrl.setModuleEnabled(id,true);
    await denied(()=>create(raw),"old package binding");
    const fresh=await create(nextRaw);
    mount(fresh);
    if(fresh.approve("open-own-module",[],60000)||button()) throw new Error("Old generation approved replacement");
    approvedGeneration=updated.widget_package!.generation;
    if(!fresh.approve("select-frame",required,60000)||!fresh.approve("open-own-module",[],60000))
      throw new Error("Replacement approval missing");
    await waitFor(()=>!!button()&&!button()!.disabled,"updated widget missing");
    await ctrl.uninstallModule(id);
    installed=false;
    await waitFor(()=>!button(),"uninstalled widget remained");
    if(fresh.open()||ctrl.getSnapshot().modules.length) throw new Error("Uninstall retained authority");
    return ["signed-install-registry-restore","signed-install-no-ambient-grant",
      "signed-install-update-generation-and-rollback","signed-install-uninstall"];
  }finally{
    root.unmount();host.remove();
    try{if(installed)await ctrl.uninstallModule(id);}finally{await ctrl.dispose();}
  }
}

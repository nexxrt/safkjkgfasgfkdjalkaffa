import React from "react";
import { createRoot } from "react-dom/client";
import { flushSync } from "react-dom";
import { ModuleRuntimeController } from "../../src/modules/registry";
import type { ModuleManifest } from "../../src/modules/contracts";
import type { WidgetPresentationRequest } from "../../src/modules/widget-presentation-capability";
import { verifyWidgetPackage } from "../../src/modules/widget-package-verification";
import { ManagedWidgetPresentation } from "../../src/modules/ManagedWidgetPresentation";
import type { PresentationFacts, PresentationFactName } from "../../src/modules/widget-presentation";

export async function runSignedWidgetPackageFlow(): Promise<string[]> {
  const account="synthetic-signed-widget-browser";
  const id="community.signed-widget-browser";
  const manifest:ModuleManifest={id,name:"Signed synthetic widget",kind:"client",version:"1.0.0",
    api_version:"2.0",permissions:["ui:rail","telemetry:read"],entrypoints:{client:{slot:"widget",view_type:"declarative"}}};
  const ctrl=new ModuleRuntimeController(async()=>({modules:[]}));
  const host=document.createElement("section");
  document.body.appendChild(host);
  const root=createRoot(host);
  const listeners=new Set<()=>void>();
  const facts:PresentationFacts={connected:true,latencyMs:20,idleSeconds:0,loadHigh:false,hasServerVersion:true,updateAvailable:false};
  const required:PresentationFactName[]=["connected","hasServerVersion","idleSeconds","latencyMs","loadHigh","updateAvailable"];
  let installed=false, opens=0, trusted=true;
  const waitFor=async(condition:()=>boolean,label:string)=>{
    const end=performance.now()+5000;
    while(!condition()){
      if(performance.now()>=end) throw new Error("Signed widget: "+label);
      await new Promise<void>(r=>requestAnimationFrame(()=>r()));
    }
  };
  const button=()=>host.querySelector<HTMLButtonElement>("button[aria-label='Signed synthetic widget']");
  try{
    const [pkgResponse,pinResponse]=await Promise.all([fetch("/signed-widget-fixture.json"),fetch("/signed-widget-test-trust.json")]);
    if(!pkgResponse.ok||!pinResponse.ok) throw new Error("Signed fixture unavailable");
    const raw=await pkgResponse.text();
    // Separate test trust source, deliberately not a key declared by the package.
    const {pinnedPublicKey:pin}=await pinResponse.json();
    const verified=verifyWidgetPackage(raw,pin);
    if(verified.identity.moduleId!==id||verified.identity.artifactSha256!=="22f47ee4915a6b391c6a26af47e4c616c6c1784cdbede1f0a80a14d184ee7473")
      throw new Error("Unexpected signed fixture identity");
    ctrl.setUserId(account);
    await ctrl.setToken("synthetic-signed-session");
    await ctrl.installLocalClientModule(manifest);
    installed=true;
    const owner={
      authorize: (request: WidgetPresentationRequest,
        identity: typeof verified.identity)=>trusted && request.accountId===account && request.moduleId===id &&
        identity.publisherKeySha256===verified.identity.publisherKeySha256 &&
        identity.packageSha256===verified.identity.packageSha256,
      subscribe:(fn:()=>void)=>{listeners.add(fn);return()=>{listeners.delete(fn);};},
    };
    const create=(pkg=raw,key=pin)=>ctrl.createVerifiedWidgetPresentation(id,pkg,key,owner,mod=>{
      if(mod.module_id!==id) throw new Error("Unexpected action target");
      opens++;
    });
    const tampered=JSON.stringify({...JSON.parse(raw),presentation:verified.presentation.replace("#18181b","#18181c")});
    for(const [pkg,key] of [[tampered,pin],[raw,"00".repeat(32)]]){
      let denied=false;
      try {const invalid=await create(pkg,key);invalid.dispose();} catch {denied=true;}
      if(!denied||listeners.size) throw new Error("Invalid signed package acquired session");
    }
    const session=await create();
    flushSync(()=>root.render(<ManagedWidgetPresentation session={session} facts={facts} label="Signed synthetic widget"/>));
    if(button()||session.open()) throw new Error("Signature alone granted permission");
    if(!session.approve("select-frame",required,60000)||!session.approve("open-own-module",[],60000))
      throw new Error("Valid signed package approval failed");
    await waitFor(()=>!!button()?.querySelector("svg")&&!button()!.disabled,"signed frame missing");
    button()!.click();
    if(opens!==1) throw new Error("Signed own-module action missing");
    const stale=button()!;
    trusted=false;
    for(const listener of [...listeners]) listener();
    stale.click();
    if(opens!==1) throw new Error("Revoked publisher approval dispatched");
    await waitFor(()=>!button(),"revoked package remained visible");
    trusted=true;
    await ctrl.updateModule(id,{...manifest,version:"1.0.1"});
    let rejected=false;
    try{const invalid=await create();invalid.dispose();}catch{rejected=true;}
    if(!rejected||session.open()) throw new Error("Old signed package matched changed manifest");
    return ["signed-widget-independent-signature","signed-widget-tamper-denial","signed-widget-authority-and-manifest-binding"];
  }finally{
    root.unmount();host.remove();
    try{if(installed)await ctrl.uninstallModule(id);}finally{await ctrl.dispose();}
  }
}

import { generateKeyPairSync, sign, createHash, webcrypto } from "node:crypto";
import { execFileSync } from "node:child_process";
import { fileURLToPath } from "node:url";
import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { ModuleRuntimeController } from "./registry";
import type { ModuleManifest, ModuleState } from "./contracts";
import { validateClientPluginManifest } from "./validate-manifest";
import { verifyWidgetPackage } from "./widget-package-verification";
import type { PresentationFacts, PresentationFactName } from "./widget-presentation";
import type { VerifiedWidgetPackageIdentity } from "./widget-package-verification";
import { isNewerWidgetVersion, type WidgetPackageInstallPolicy, type WidgetPackageInstallRequest } from "./widget-package-installation";
import type { WidgetPresentationRequest } from "./widget-presentation-capability";

const format = "hypercord.widget-package.prototype/1";
const id = "community.signed-installation";
const account = "synthetic-signed-installation-account";
const source: ModuleManifest = {id, name:"Signed widget",version:"1.0.0",kind:"client",api_version:"2.0",
  permissions:["ui:rail","telemetry:read"],entrypoints:{client:{slot:"widget",view_type:"declarative"}}};
const manifest = JSON.stringify(validateClientPluginManifest(source));
const artifact = execFileSync(process.execPath,[fileURLToPath(new URL("../../../plugins/packages/tamagotchi/build.mjs",import.meta.url)),"--renderable"],{encoding:"utf8"});
const keys = generateKeyPairSync("ed25519");
const other = generateKeyPairSync("ed25519");
const publicHex = (key: typeof keys.publicKey) => {
  const jwk=key.export({format:"jwk"});
  return Buffer.from(jwk.x!,"base64url").toString("hex");
};
const pin=publicHex(keys.publicKey);
const sha=(raw:string|Buffer)=>createHash("sha256").update(raw).digest("hex");
// Independent Node/OpenSSL signing reference, not the browser verifier.
function signed(m=manifest,p=artifact,key=keys.privateKey,domain=format) {
  return JSON.stringify({format,manifest:m,presentation:p,
    signature:sign(null,Buffer.from(JSON.stringify([domain,m,p])),key).toString("hex")});
}
const raw=signed();
const facts:PresentationFacts={connected:true,latencyMs:20,idleSeconds:0,loadHigh:false,hasServerVersion:true,updateAvailable:false};
const required:PresentationFactName[]=["connected","hasServerVersion","idleSeconds","latencyMs","loadHigh","updateAvailable"];

const key = "hc_local_client_plugins_v1:" + account;
let values: Map<string,string>;
let failWrite: boolean;
beforeEach(()=>{
  values=new Map(); failWrite=false;
  const storage={get length(){return values.size;},key:(i:number)=>Array.from(values.keys())[i]??null,
    getItem:(k:string)=>values.get(k)??null,setItem:(k:string,v:string)=>{
      if(failWrite) throw new Error("Synthetic quota failure"); values.set(k,v);
    },removeItem:(k:string)=>{values.delete(k);}};
  vi.stubGlobal("window",{localStorage:storage});
  vi.stubGlobal("localStorage",storage);
  vi.stubGlobal("crypto",webcrypto);
});
afterEach(()=>vi.unstubAllGlobals());
async function controller(user=account, server:ModuleState[]=[]){
  const ctrl=new ModuleRuntimeController(async()=>({modules:server}));
  ctrl.setUserId(user); await ctrl.setToken("fixture-session"); return ctrl;
}
const revised=(version:string,fields:Partial<ModuleManifest>={})=>
  signed(JSON.stringify(validateClientPluginManifest({...source,version,...fields})));
const row=(ctrl:ModuleRuntimeController)=>ctrl.getSnapshot().modules.find(m=>m.module_id===id);
const install=(ctrl:ModuleRuntimeController,pkg=raw,publicKey=pin,policy:WidgetPackageInstallPolicy=()=>true)=>
  ctrl.installSignedWidgetPackage(pkg,publicKey,policy);
function owner(generation:string, expectedRaw=raw){
  const identity=verifyWidgetPackage(expectedRaw,pin).identity;
  return {authorize:(request:WidgetPresentationRequest, verified:VerifiedWidgetPackageIdentity, gen:string|null)=>
    gen===generation && request.accountId===account && verified.packageSha256===identity.packageSha256 &&
    verified.publisherKeySha256===identity.publisherKeySha256, subscribe:()=>()=>{}};
}
describe("Signed widget local installation",()=>{
  it("writes exact signed content and generation atomically, disabled by default; restores via normal registry",async()=>{
    let ctrl=await controller();
    const policy=vi.fn((request:WidgetPackageInstallRequest)=>request.accountId===account &&
      request.identity.publisherKeySha256===sha(Buffer.from(pin,"hex")));
    try{
      const m=await install(ctrl,raw,pin,policy);
      expect(m.enabled).toBe(false); expect(m.status).toBe("disabled");
      expect(m.widget_package?.envelope).toBe(raw);
      expect(Object.isFrozen(m.widget_package)).toBe(true);
      expect(JSON.parse(values.get(key)!)[0].widget_package).toEqual(m.widget_package);
      const gen=m.widget_package!.generation;
      expect(policy.mock.calls[0][0]).toMatchObject({operation:"install",generation:gen,previousVersion:null});
      await ctrl.dispose(); ctrl=await controller();
      expect(row(ctrl)?.widget_package).toEqual(m.widget_package);
      expect(row(ctrl)?.enabled).toBe(false);
      await expect(ctrl.createVerifiedWidgetPresentation(id,raw,pin,owner(gen),()=>{})).rejects.toThrow("unavailable");
      await ctrl.setModuleEnabled(id,true);
      const s=await ctrl.createVerifiedWidgetPresentation(id,raw,pin,owner(gen),()=>{});
      expect(s.select(facts)).toBeNull();
      expect(s.approve("select-frame",required,1000)).toBe(true);
      expect(s.select(facts)?.frame.id).toBe("normal:white");
    }finally{await ctrl.dispose();}
  });
  it("rejects unapproved, invalid, foreign-key and unsupported packages without creating a row",async()=>{
    const ctrl=await controller();
    try{
      await expect(install(ctrl,raw,pin,()=>false)).rejects.toThrow("denied");
      await expect(install(ctrl,raw,pin,()=>{throw new Error("Policy unavailable");})).rejects.toThrow("Policy unavailable");
      await expect(install(ctrl,raw,publicHex(other.publicKey))).rejects.toThrow("Invalid signed widget package");
      await expect(install(ctrl,revised("1.0.0",{permissions:["ui:rail","storage:module"]}))).rejects.toThrow("Unsupported");
      await expect(install(ctrl,revised("1.0.0-rc.1"))).rejects.toThrow("Unsupported");
      await expect(install(ctrl,revised("v1.0.0"))).rejects.toThrow("Unsupported");
      await expect(install(ctrl,revised("1.0"))).rejects.toThrow("Unsupported");
      expect(row(ctrl)).toBeUndefined();expect(values.has(key)).toBe(false);
    }finally{await ctrl.dispose();}
  });
  it("denies unsigned replacement, raw bindings, alternate envelope and adapter activation",async()=>{
    const ctrl=await controller();
    try{
      const m=await install(ctrl);
      await ctrl.setModuleEnabled(id,true);
      await expect(ctrl.installLocalClientModule(source)).rejects.toThrow("уже установлен");
      await expect(ctrl.updateModule(id,{...source,version:"2.0.0"})).rejects.toThrow("signed update");
      await expect(ctrl.bindWidgetPresentation(id,artifact,()=>true,()=>{})).rejects.toThrow("unavailable");
      await expect(ctrl.createManagedWidgetPresentation(id,artifact,{authorize:()=>true,subscribe:()=>()=>{}},()=>{})).rejects.toThrow("unavailable");
      const alternate=signed(manifest,artifact.replace("#18181b","#18181c"));
      await expect(ctrl.createVerifiedWidgetPresentation(id,alternate,pin,owner(m.widget_package!.generation),()=>{})).rejects.toThrow("installation mismatch");
      expect(ctrl.resolveContributions({isAdmin:false})).toEqual([]);
      expect(ctrl.getScopedAPI(id).hasPermission("telemetry:read")).toBe(false);
      const activate=vi.fn();ctrl.setAdapters([{id,onActivate:activate}]);
      await ctrl.syncAdapters();expect(activate).not.toHaveBeenCalled();
      await expect(ctrl.createVerifiedWidgetPresentation(id,raw,pin,owner(m.widget_package!.generation),()=>{})).rejects.toThrow("unavailable");
    }finally{await ctrl.dispose();}
  });
  it("requires a strictly newer same-publisher signed update and a fresh generation",async()=>{
    const ctrl=await controller();
    try{
      const first=await install(ctrl);
      await ctrl.setModuleEnabled(id,true);
      const s=await ctrl.createVerifiedWidgetPresentation(id,raw,pin,owner(first.widget_package!.generation),()=>{});
      expect(s.approve("open-own-module",[],1000)).toBe(true);
      for(const pkg of [raw,revised("0.9.9")]) await expect(install(ctrl,pkg)).rejects.toThrow("conflict");
      const foreign=signed(JSON.stringify(validateClientPluginManifest({...source,version:"2.0.0"})),artifact,other.privateKey);
      await expect(install(ctrl,foreign,publicHex(other.publicKey))).rejects.toThrow("conflict");
      const nextRaw=revised("1.0.1");
      const before=values.get(key);
      await expect(install(ctrl,nextRaw,pin,()=>false)).rejects.toThrow("denied");
      expect(values.get(key)).toBe(before);expect(s.canOpen()).toBe(true);
      const next=await install(ctrl,nextRaw);
      expect(next.widget_package!.generation).not.toBe(first.widget_package!.generation);
      expect(next.enabled).toBe(false);expect(s.open()).toBe(false);
      await ctrl.setModuleEnabled(id,true);
      await expect(ctrl.createVerifiedWidgetPresentation(id,raw,pin,owner(first.widget_package!.generation),()=>{})).rejects.toThrow("manifest mismatch");
      const updated=await ctrl.createVerifiedWidgetPresentation(id,nextRaw,pin,owner(next.widget_package!.generation,nextRaw),()=>{});
      expect(updated.open()).toBe(false);expect(updated.select(facts)).toBeNull();
      expect(updated.approve("open-own-module",[],1000)).toBe(true);
    }finally{await ctrl.dispose();}
  });
  it("preserves existing bytes and active session on failed quota writes",async()=>{
    const ctrl=await controller();
    try{
      const first=await install(ctrl);
      await ctrl.setModuleEnabled(id,true);
      const s=await ctrl.createVerifiedWidgetPresentation(id,raw,pin,owner(first.widget_package!.generation),()=>{});
      s.approve("open-own-module",[],1000);
      const before=values.get(key);
      failWrite=true;
      await expect(install(ctrl,revised("1.0.1"))).rejects.toThrow("Synthetic quota failure");
      expect(values.get(key)).toBe(before);expect(row(ctrl)?.version).toBe("1.0.0");expect(s.canOpen()).toBe(true);
    }finally{await ctrl.dispose();}
  });
  it("refuses a stale second controller update and preserves the newer signed record",async()=>{
    const first=await controller();
    try{
      const initial=await install(first);
      await first.setModuleEnabled(id,true);
      const second=await controller();
      try{
        const session=await second.createVerifiedWidgetPresentation(id,raw,pin,owner(initial.widget_package!.generation),()=>{});
        expect(session.approve("open-own-module",[],1000)).toBe(true);
        expect(session.approve("select-frame",required,1000)).toBe(true);
        expect(session.canOpen()).toBe(true);
        await install(first,revised("1.0.1"));
        const latest=values.get(key);
        expect(session.open()).toBe(false);
        expect(session.select(facts)).toBeNull();
        await expect(install(second,revised("1.0.2"))).rejects.toThrow("изменился");
        expect(values.get(key)).toBe(latest);
        expect(row(second)?.version).toBe("1.0.0");
      }finally{await second.dispose();}
    }finally{await first.dispose();}
  });
  it("denies account switch or competing registry mutation inside install policy",async()=>{
    const ctrl=await controller();
    try{
      await expect(install(ctrl,raw,pin,()=>{ctrl.setUserId("other-synthetic-account");return true;})).rejects.toThrow("denied");
      expect(values.size).toBe(0);
      ctrl.setUserId(account);
      await expect(install(ctrl,raw,pin,()=>{ctrl.setModuleLocallyDisabled(id,true);return true;})).rejects.toThrow("denied");
      expect(values.has(key)).toBe(false);
    }finally{await ctrl.dispose();}
  });
  it("preserves malformed signed rows and blocks writes rather than silently demoting to unsigned",async()=>{
    let ctrl=await controller();
    try{
      await install(ctrl);
      const rows=JSON.parse(values.get(key)!);
      rows[0].widget_package.envelope=raw+" ";
      const corrupted=JSON.stringify(rows);
      await ctrl.dispose();
      values.set(key,corrupted);
      ctrl=await controller();
      expect(row(ctrl)).toBeUndefined();
      expect(ctrl.getSnapshot().localRegistryIssue).not.toBeNull();
      await expect(install(ctrl)).rejects.toThrow("unavailable");
      expect(values.get(key)).toBe(corrupted);
    }finally{await ctrl.dispose();}
  });
  it("does not replace legacy unsigned or server installed modules",async()=>{
    const ctrl=await controller();
    try{
      await ctrl.installLocalClientModule(source);
      await expect(install(ctrl)).rejects.toThrow("conflict");
      expect(row(ctrl)?.widget_package).toBeUndefined();
    }finally{await ctrl.dispose();}
    const server=await controller("other-synthetic-account",[{module_id:id,kind:"client",version:"1.0.0",
      builtin:false,enabled:true,status:"active",manifest:source,settings:{}}]);
    try{await expect(install(server)).rejects.toThrow("conflict");}finally{await server.dispose();}
  });
  it("orders large stable decimal components without numeric overflow or prerelease ambiguity",()=>{
    expect(isNewerWidgetVersion("1.10.0","1.9.99")).toBe(true);
    expect(isNewerWidgetVersion("999999999999999999999.0.0","999999999999999999998.9.9")).toBe(true);
    expect(isNewerWidgetVersion("1.0.0","1.0.0")).toBe(false);
    expect(isNewerWidgetVersion("1.0.0+build","1.0.0")).toBe(false);
    expect(isNewerWidgetVersion("01.0.0","0.0.0")).toBe(false);
  });
});

import { generateKeyPairSync, sign, createHash, webcrypto } from "node:crypto";
import { execFileSync } from "node:child_process";
import { fileURLToPath } from "node:url";
import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { ModuleRuntimeController } from "./registry";
import type { ModuleManifest, ModuleState } from "./contracts";
import { validateClientPluginManifest } from "./validate-manifest";
import { MAX_WIDGET_PACKAGE_BYTES, verifyWidgetPackage } from "./widget-package-verification";
import type { PresentationFacts, PresentationFactName } from "./widget-presentation";
import type { VerifiedWidgetPackageIdentity } from "./widget-package-verification";
import type { WidgetPresentationRequest } from "./widget-presentation-capability";

const format = "hypercord.widget-package.prototype/1";
const id = "community.signed-widget";
const account = "synthetic-signed-widget-account";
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

describe("Experimental signed widget package",()=>{
  it("verifies independent Ed25519 signature and identifies exact content and pinned key",()=>{
    const result=verifyWidgetPackage(raw,pin);
    expect(result.identity).toEqual({moduleId:id,moduleVersion:"1.0.0",
      publisherKeySha256:sha(Buffer.from(pin,"hex")),manifestSha256:sha(manifest),
      artifactSha256:sha(artifact),packageSha256:sha(raw)});
    expect(Object.isFrozen(result)).toBe(true);
    expect(Object.isFrozen(result.identity)).toBe(true);
    expect(result.manifest).toBe(manifest);
    expect(result.presentation).toBe(artifact);
  });
  const denied: Array<[string,()=>string,()=>string]>=[
    ["other publisher key",()=>raw,()=>publicHex(other.publicKey)],
    ["other signer",()=>signed(manifest,artifact,other.privateKey),()=>pin],
    ["wrong domain",()=>signed(manifest,artifact,keys.privateKey,"different.protocol"),()=>pin],
    ["changed manifest",()=>JSON.stringify({...JSON.parse(raw),manifest:manifest.replace("Signed widget","Altered widget")}),()=>pin],
    ["changed artwork",()=>JSON.stringify({...JSON.parse(raw),presentation:artifact.replace("#18181b","#18181c")}),()=>pin],
    ["changed signature",()=>JSON.stringify({...JSON.parse(raw),signature:"00".repeat(64)}),()=>pin],
    ["supplied publisher field",()=>JSON.stringify({...JSON.parse(raw),publisher:pin}),()=>pin],
    ["duplicate envelope key",()=>raw.replace('"format":','"format":"wrong","format":'),()=>pin],
    ["outer whitespace",()=>raw+" ",()=>pin],
    ["non-normalized manifest",()=>signed(JSON.stringify(source)),()=>pin],
    ["signed ignored manifest field",()=>signed(JSON.stringify({...JSON.parse(manifest),extra:true})),()=>pin],
    ["signed duplicate manifest field",()=>signed(manifest.replace('"id":','"id":"wrong","id":')),()=>pin],
    ["signed wrong slot",()=>signed(JSON.stringify(validateClientPluginManifest({...source,entrypoints:{client:{slot:"modal",view_type:"declarative"}}}))),()=>pin],
    ["signed duplicate drawing field",()=>signed(artifact.replace('"format":','"format":"wrong","format":')),()=>pin],
    ["signed noncanonical drawing",()=>signed(JSON.stringify(JSON.parse(artifact))),()=>pin],
    ["signed unsupported paint",()=>signed(artifact.replace("#18181b","url(#other)")),()=>pin],
    ["invalid public key",()=>raw,()=>"00".repeat(32)],
    ["noncanonical key",()=>raw,()=>pin.toUpperCase()],
    ["oversize input",()=> " ".repeat(MAX_WIDGET_PACKAGE_BYTES+1),()=>pin],
    ["oversize UTF-8 input",()=> "é".repeat(MAX_WIDGET_PACKAGE_BYTES/2+1),()=>pin],
  ];
  for(const [name,getRaw,getKey] of denied) it("rejects "+name,()=>{
    expect(()=>verifyWidgetPackage(getRaw(),getKey())).toThrow("Invalid signed widget package");
  });
});

describe("Verified package managed binding",()=>{
  beforeEach(()=>{
    const values=new Map<string,string>();
    const storage={get length(){return values.size;},key:(i:number)=>Array.from(values.keys())[i]??null,
      getItem:(k:string)=>values.get(k)??null,setItem:(k:string,v:string)=>{values.set(k,v);},removeItem:(k:string)=>{values.delete(k);}};
    vi.stubGlobal("window",{localStorage:storage});
    vi.stubGlobal("localStorage",storage);
    vi.stubGlobal("crypto",webcrypto);
  });
  afterEach(()=>vi.unstubAllGlobals());
  async function fixture(){
    const ctrl=new ModuleRuntimeController(async()=>({modules:[]}));
    ctrl.setUserId(account);
    await ctrl.setToken("fixture-session");
    await ctrl.installLocalClientModule(source);
    const open=vi.fn<(m:ModuleState)=>void>();
    const subscribers=new Set<()=>void>();
    let trusted=true;
    const authorize=vi.fn((request:WidgetPresentationRequest,identity:VerifiedWidgetPackageIdentity)=>trusted &&
      identity.publisherKeySha256===sha(Buffer.from(pin,"hex")) && identity.packageSha256===sha(raw) &&
      request.artifactSha256===identity.artifactSha256 && request.moduleId===id && request.accountId===account);
    const owner={authorize,subscribe:(fn:()=>void)=>{subscribers.add(fn);return()=>{subscribers.delete(fn);};}};
    return {ctrl,open,owner,authorize,subscribers,changeTrust:(next:boolean)=>{trusted=next;for(const fn of [...subscribers]) fn();},
      create:(pkg=raw,key=pin)=>ctrl.createVerifiedWidgetPresentation(id,pkg,key,owner,open)};
  }
  it("requires matching installed manifest and independent approval of the authenticated package identity",async()=>{
    const f=await fixture();
    try{
      const s=await f.create();
      expect(s.select(facts)).toBeNull();
      expect(s.open()).toBe(false);
      expect(s.approve("select-frame",required,1000)).toBe(true);
      expect(s.select(facts)?.frame.id).toBe("normal:white");
      expect(s.approve("open-own-module",[],1000)).toBe(true);
      expect(s.open()).toBe(true);
      expect(f.open.mock.calls[0][0].module_id).toBe(id);
      expect(f.authorize.mock.calls[0][1].publisherKeySha256).toBe(sha(Buffer.from(pin,"hex")));
      f.changeTrust(false);
      expect(s.select(facts)).toBeNull();
      expect(s.open()).toBe(false);
      f.changeTrust(true);
      expect(s.open()).toBe(false);
      expect(f.open).toHaveBeenCalledTimes(1);
    }finally{await f.ctrl.dispose();}
  });
  it("denies in-place manifest changes during fact acquisition",async()=>{
    const f=await fixture();
    try{
      const s=await f.create();
      const mod=f.ctrl.getSnapshot().modules.find(m=>m.module_id===id)!;
      expect(s.approve("select-frame",required,1000)).toBe(true);
      expect(s.approve("open-own-module",[],1000)).toBe(true);
      expect(s.select({...facts,get connected(){mod.manifest.name="Changed";return true;}})).toBeNull();
      expect(s.open()).toBe(false);
      expect(f.open).not.toHaveBeenCalled();
    }finally{await f.ctrl.dispose();}
  });
  it("denies authenticated but mismatching manifest/version/ID and keeps reservation available",async()=>{
    const f=await fixture();
    try{
      const changed=(fields:Partial<ModuleManifest>)=>JSON.stringify(validateClientPluginManifest({...source,...fields}));
      for(const m of [changed({name:"Different"}),changed({version:"1.0.1"}),changed({id:"community.other"}),
        changed({permissions:["ui:rail"]})]){
        await expect(f.create(signed(m))).rejects.toThrow("Verified widget manifest mismatch");
      }
      await expect(f.create(raw,publicHex(other.publicKey))).rejects.toThrow("Invalid signed widget package");
      expect(f.authorize).not.toHaveBeenCalled();
      expect(f.subscribers.size).toBe(0);
      const s=await f.create();
      expect(s.approve("open-own-module",[],1000)).toBe(true);
      await f.ctrl.updateModule(id,{...source,version:"1.0.1"});
      expect(s.open()).toBe(false);
      await expect(f.create()).rejects.toThrow("Verified widget manifest mismatch");
    }finally{await f.ctrl.dispose();}
  });
});

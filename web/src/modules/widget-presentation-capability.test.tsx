import React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { createHash, webcrypto } from "node:crypto";
import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { ModuleRuntimeController } from "./registry";
import type { ModuleManifest, ModuleState } from "./contracts";
import type { WidgetPresentationBinding, WidgetPresentationPolicy, WidgetPresentationRequest } from "./widget-presentation-capability";
import { WidgetFrameDrawing } from "./WidgetDrawing";
import { parseWidgetPresentation, type PresentationFacts } from "./widget-presentation";

const account = "synthetic-presentation-capability-account";
const id = "community.presentation-capability";
const facts: PresentationFacts = {connected: true, latencyMs: 42, idleSeconds: 0,
  loadHigh: false, hasServerVersion: true, updateAvailable: false};
function manifest(moduleId = id, telemetry = true): ModuleManifest {
  return {id: moduleId, name: "Synthetic presentation", version: "1.0.0", kind: "client",
    api_version: "2.0", permissions: telemetry ? ["ui:rail", "telemetry:read"] : ["ui:rail"],
    entrypoints: {client: {slot: "widget", view_type: "declarative"}}};
}
function rawPresentation(constant = false) {
  return JSON.stringify({
    format: "hypercord.widget-presentation.prototype/2", name: "synthetic-presentation",
    size: {width: 16, height: 16, viewBox: "0 0 16 16"},
    axes: [{id:"status", rules: [
      ...constant ? [] : [{select:"off", any: [[{fact:"connected",op:"eq",value:false}]]}],
      {select:"on", any:[[]]},
    ]}],
    frames: (constant ? ["on"] : ["off","on"]).map(id => ({
      id, motion:"none", badge:false, nodes:[{tag:"circle",attrs:{
        cx:"8",cy:"8",r:"4",fill:id === "on" ? "#00ff00" : "#ff0000",
      }}],
    })),
  });
}
beforeEach(() => {
  const values = new Map<string,string>();
  const storage = {
    get length() { return values.size; },
    key: (i: number) => Array.from(values.keys())[i] ?? null,
    getItem: (key:string) => values.get(key) ?? null,
    setItem: (key:string,value:string) => {values.set(key,value);},
    removeItem: (key:string) => {values.delete(key);},
  };
  vi.stubGlobal("window", {localStorage:storage});
  vi.stubGlobal("localStorage", storage);
  vi.stubGlobal("crypto", webcrypto);
});
afterEach(() => vi.unstubAllGlobals());

async function fixture(telemetry = true) {
  let modules: ModuleState[] = [];
  let offline = false;
  const ctrl = new ModuleRuntimeController(async () => {
    if (offline) throw new Error("Synthetic registry failure");
    return {modules};
  });
  ctrl.setUserId(account);
  await ctrl.setToken("fixture-session");
  await ctrl.installLocalClientModule(manifest(id, telemetry));
  const open = vi.fn<(m: ModuleState) => void>();
  return {ctrl, open, setModules: (next:ModuleState[]) => {modules=next;},
    setOffline: (next:boolean) => {offline=next;},
    bind: (policy:WidgetPresentationPolicy, raw=rawPresentation(), moduleId=id) =>
      ctrl.bindWidgetPresentation(moduleId, raw, policy, open)};
}

describe("Host-bound presentation capability", () => {
  it("binds exact bytes, identity and only required facts; separates selection from own-module opening", async () => {
    const f = await fixture();
    const raw = rawPresentation();
    const digest = createHash("sha256").update(raw).digest("hex");
    const policy = vi.fn((request: WidgetPresentationRequest) =>
      request.accountId === account && request.moduleId === id && request.moduleVersion === "1.0.0" &&
      request.artifactSha256 === digest &&
      (request.operation === "select-frame" ? request.facts.join(",") === "connected" : request.facts.length === 0));
    try {
      const bound = await f.bind(policy, raw);
      expect(bound.identity).toEqual({accountId:account,moduleId:id,moduleVersion:"1.0.0",artifactSha256:digest,bindingId:expect.any(String)});
      expect(Object.isFrozen(bound.identity)).toBe(true);
      expect(Object.isFrozen(bound)).toBe(true);
      expect(policy).not.toHaveBeenCalled();
      const unused = vi.fn(() => {throw new Error("Unused fact read");});
      const selection = bound.select({...facts, get idleSeconds() {return unused();}});
      expect(selection?.frame.id).toBe("on");
      expect(unused).not.toHaveBeenCalled();
      expect(Object.keys(selection!).sort()).toEqual(["frame","presentation"]);
      expect(renderToStaticMarkup(<WidgetFrameDrawing selection={selection!}/>)).toContain('fill="#00ff00"');
      expect(bound.open()).toBe(true);
      expect(f.open.mock.calls[0][0].module_id).toBe(id);
      expect(policy.mock.calls.map(([r])=>r.operation)).toEqual(["select-frame","open-own-module"]);
      for (const [r] of policy.mock.calls) {
        expect(Object.isFrozen(r)).toBe(true);
        expect(Object.isFrozen(r.facts)).toBe(true);
      }
    } finally {await f.ctrl.dispose();}
  });

  it("does not treat manifest declaration as approval; rejects a partial decision and policy errors", async () => {
    const f = await fixture();
    try {
      const denied = await f.bind(() => false);
      const read = vi.fn(() => true);
      expect(denied.select({...facts, get connected() {return read();}})).toBeNull();
      expect(read).not.toHaveBeenCalled();
      expect(denied.open()).toBe(false);
      const error = await f.bind(() => {throw new Error("Owner unavailable");});
      expect(error.select(facts)).toBeNull();
      expect(error.open()).toBe(false);
      const openOnly = await f.bind(r=>r.operation==="open-own-module");
      expect(openOnly.select(facts)).toBeNull();
      expect(openOnly.open()).toBe(true);
      const readOnly = await f.bind(r=>r.operation==="select-frame");
      expect(readOnly.select(facts)?.frame.id).toBe("on");
      expect(readOnly.open()).toBe(false);
      expect(f.open).toHaveBeenCalledTimes(1);
      await expect(f.bind(undefined as unknown as WidgetPresentationPolicy)).rejects.toThrow("unavailable");
    } finally {await f.ctrl.dispose();}
  });

  it("requires a declared telemetry permission for dependent frames but not constant drawings", async () => {
    const f = await fixture(false);
    const policy = vi.fn(()=>true);
    try {
      await expect(f.bind(policy)).rejects.toThrow("unavailable");
      expect(policy).not.toHaveBeenCalled();
      const bound = await f.bind(policy, rawPresentation(true));
      const read = vi.fn(()=>true);
      expect(bound.select({...facts,get connected(){return read();}})?.frame.id).toBe("on");
      expect(read).not.toHaveBeenCalled();
      expect(policy.mock.calls).toHaveLength(1);
    } finally {await f.ctrl.dispose();}
  });

  it("rechecks digest and owner policy on every operation; no authority across a different artifact or module", async () => {
    const f = await fixture();
    const approvedDigest = createHash("sha256").update(rawPresentation()).digest("hex");
    let approved = true;
    const policy: WidgetPresentationPolicy = r => approved && r.accountId === account &&
      r.moduleId === id && r.artifactSha256 === approvedDigest;
    try {
      const first = await f.bind(policy);
      const changed = await f.bind(policy, rawPresentation()+" ");
      expect(changed.identity.artifactSha256).not.toBe(approvedDigest);
      expect(changed.select(facts)).toBeNull();
      expect(changed.open()).toBe(false);
      await f.ctrl.installLocalClientModule(manifest("community.other-presentation"));
      // The registry refresh invalidated the old binding.
      expect(first.select(facts)).toBeNull();
      const other = await f.bind(policy,rawPresentation(),"community.other-presentation");
      expect(other.select(facts)).toBeNull();
      expect(other.open()).toBe(false);
      const current = await f.bind(policy);
      expect(current.select(facts)).not.toBeNull();
      approved = false;
      expect(current.select(facts)).toBeNull();
      expect(current.open()).toBe(false);
      approved = true;
      expect(current.open()).toBe(true);
      current.revoke();
      expect(current.open()).toBe(false);
      expect(current.select(facts)).toBeNull();
      expect(f.open).toHaveBeenCalledTimes(1);
    } finally {await f.ctrl.dispose();}
  });

  it("lets a host owner approve only the issued binding, not another installation or generation", async () => {
    const f = await fixture();
    let approved: string | undefined;
    const policy: WidgetPresentationPolicy = r => r.bindingId === approved;
    try {
      const first = await f.bind(policy);
      expect(first.select(facts)).toBeNull();
      approved = first.identity.bindingId;
      expect(first.select(facts)?.frame.id).toBe("on");
      const second = await f.bind(policy);
      expect(second.identity.bindingId).not.toBe(approved);
      expect(second.select(facts)).toBeNull();
      expect(second.open()).toBe(false);
      await f.ctrl.uninstallModule(id);
      await f.ctrl.installLocalClientModule(manifest());
      const reinstalled = await f.bind(policy);
      expect(reinstalled.identity.bindingId).not.toBe(approved);
      expect(reinstalled.select(facts)).toBeNull();
      expect(first.open()).toBe(false);
      approved = reinstalled.identity.bindingId;
      expect(reinstalled.open()).toBe(true);
      expect(f.open).toHaveBeenCalledTimes(1);
    } finally {await f.ctrl.dispose();}
  });

  it("denies missing profile, unknown module and a registered adapter", async () => {
    const f = await fixture();
    try {
      await expect(f.bind(()=>true,rawPresentation(),"community.absent")).rejects.toThrow("unavailable");
      const prior = await f.bind(()=>true);
      f.ctrl.setAdapters([{id}]);
      expect(prior.select(facts)).toBeNull();
      await expect(f.bind(()=>true)).rejects.toThrow("unavailable");
      f.ctrl.setAdapters([]);
      f.ctrl.setUserId(null);
      await expect(f.bind(()=>true)).rejects.toThrow("unavailable");
    } finally {await f.ctrl.dispose();}
  });

  it("invalidates old handles on disable/re-enable, update, uninstall/reinstall, profile and token transitions", async () => {
    const f = await fixture();
    try {
      const retained: WidgetPresentationBinding[] = [];
      const verifyRetired = () => {
        for (const b of retained) {
          expect(b.select(facts)).toBeNull();
          expect(b.open()).toBe(false);
        }
      };
      retained.push(await f.bind(()=>true));
      f.ctrl.setModuleLocallyDisabled(id,true);
      verifyRetired();
      await expect(f.bind(()=>true)).rejects.toThrow("unavailable");
      f.ctrl.setModuleLocallyDisabled(id,false);
      verifyRetired();
      retained.push(await f.bind(()=>true));
      await f.ctrl.updateModule(id,{...manifest(),version:"1.1.0",permissions:["ui:rail"]});
      verifyRetired();
      await expect(f.bind(()=>true)).rejects.toThrow("unavailable");
      await f.ctrl.updateModule(id,{...manifest(),version:"1.2.0"});
      retained.push(await f.bind(()=>true));
      await f.ctrl.uninstallModule(id);
      verifyRetired();
      await f.ctrl.installLocalClientModule(manifest());
      verifyRetired();
      retained.push(await f.bind(()=>true));
      f.ctrl.setUserId("synthetic-other-account");
      verifyRetired();
      f.ctrl.setUserId(account);
      verifyRetired();
      retained.push(await f.bind(()=>true));
      await f.ctrl.setToken("different-session");
      verifyRetired();
      const fresh = await f.bind(()=>true);
      expect(fresh.select(facts)?.frame.id).toBe("on");
      await f.ctrl.setToken(null);
      expect(fresh.select(facts)).toBeNull();
      expect(fresh.open()).toBe(false);
      expect(f.open).not.toHaveBeenCalled();
    } finally {await f.ctrl.dispose();}
  });

  it("denies a server-installed collision, registry failure and disposal", async () => {
    const f = await fixture();
    try {
      const initial = await f.bind(()=>true);
      f.setModules([{module_id:id,kind:"client",builtin:false,enabled:true,status:"active",
        version:"1.0.0",manifest:manifest(),settings:{},installed_by:account}]);
      await f.ctrl.refreshModules();
      expect(initial.select(facts)).toBeNull();
      await expect(f.bind(()=>true)).rejects.toThrow("unavailable");
      f.setModules([]);
      await f.ctrl.refreshModules();
      const restored = await f.bind(()=>true);
      f.setOffline(true);
      await f.ctrl.refreshModules();
      expect(restored.open()).toBe(false);
      expect(restored.select(facts)).toBeNull();
      await expect(f.bind(()=>true)).rejects.toThrow("unavailable");
      f.setOffline(false);
      await f.ctrl.refreshModules();
      const fresh = await f.bind(()=>true);
      await f.ctrl.dispose();
      expect(fresh.open()).toBe(false);
      expect(fresh.select(facts)).toBeNull();
    } finally {await f.ctrl.dispose();}
  });

  it("rechecks lifecycle after a reentrant policy decision and after asynchronous hashing", async () => {
    const f = await fixture();
    try {
      const reentrant = await f.bind(()=>{
        f.ctrl.setModuleLocallyDisabled(id,true);
        return true;
      });
      expect(reentrant.open()).toBe(false);
      expect(f.open).not.toHaveBeenCalled();
      f.ctrl.setModuleLocallyDisabled(id,false);
      let finish!: (value:ArrayBuffer)=>void;
      let started!: ()=>void;
      const entered = new Promise<void>(r=>{started=r;});
      const hash = new Promise<ArrayBuffer>(r=>{finish=r;});
      vi.stubGlobal("crypto",{subtle:{digest:()=>{started();return hash;}}});
      const pending = f.bind(()=>true);
      // Attach rejection handler before invalidating.
      const rejection = expect(pending).rejects.toThrow("unavailable");
      await entered;
      f.ctrl.setModuleLocallyDisabled(id,true);
      finish(new ArrayBuffer(32));
      await rejection;
    } finally {await f.ctrl.dispose();}
  });

  it("rejects malformed artifact, bad facts and forged or mismatched selected frames", async () => {
    const f = await fixture();
    try {
      await expect(f.bind(()=>true,"{}")).rejects.toThrow("Invalid widget presentation");
      const bound = await f.bind(()=>true);
      expect(bound.select({...facts,connected:"yes"} as unknown as PresentationFacts)).toBeNull();
      const selection = bound.select(facts)!;
      expect(()=>renderToStaticMarkup(<WidgetFrameDrawing selection={{...selection,frame:{...selection.frame}}}/>))
        .toThrow("Invalid widget frame");
      expect(()=>renderToStaticMarkup(<WidgetFrameDrawing selection={{
        ...selection,presentation:parseWidgetPresentation(rawPresentation()),
      }}/>)).toThrow("Invalid widget frame");
    } finally {await f.ctrl.dispose();}
  });
});

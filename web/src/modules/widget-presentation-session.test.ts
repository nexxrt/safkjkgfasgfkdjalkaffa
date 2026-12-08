import { webcrypto } from "node:crypto";
import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { ModuleRuntimeController } from "./registry";
import type { ModuleManifest, ModuleState } from "./contracts";
import type { WidgetPresentationRequest } from "./widget-presentation-capability";
import { MAX_WIDGET_APPROVAL_MS, type WidgetPresentationOwner } from "./widget-presentation-session";
import type { PresentationFacts } from "./widget-presentation";

const account = "synthetic-presentation-session-account";
const id = "community.presentation-session";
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
afterEach(() => {vi.useRealTimers();vi.unstubAllGlobals();});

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
  const subscribers = new Set<() => void>();
  let allow = true;
  const authorize = vi.fn((_r: WidgetPresentationRequest) => allow);
  const owner: WidgetPresentationOwner = {
    authorize, subscribe(listener) {subscribers.add(listener);return ()=>{subscribers.delete(listener);};},
  };
  return {ctrl,open,owner,authorize,subscribers,
    ownerChange(next: boolean) {allow=next;for (const fn of [...subscribers]) fn();},
    ownerSilently(next: boolean) {allow=next;},
    setModules(next: ModuleState[]) {modules=next;},
    setOffline(next: boolean) {offline=next;},
    create: (override=owner) => ctrl.createManagedWidgetPresentation(id, rawPresentation(), override, open),
  };
}
describe("Host-managed widget approval session", () => {
  it("denies by default and grants exact independent operations with finite expiry", async () => {
    const f = await fixture();
    try {
      const session = await f.create();
      const listener = vi.fn();
      const unsub = session.subscribe(listener);
      expect(session.select(facts)).toBeNull();
      expect(session.canOpen()).toBe(false);
      expect(session.open()).toBe(false);
      expect(session.requests.map(r=>[r.operation,r.facts])).toEqual([
        ["select-frame",["connected"]],["open-own-module",[]],
      ]);
      for (const r of session.requests) expect(Object.isFrozen(r)).toBe(true);
      expect(session.approve("select-frame",[],1000)).toBe(false);
      expect(session.approve("select-frame",["connected","loadHigh"],1000)).toBe(false);
      expect(session.approve("open-own-module",["connected"],1000)).toBe(false);
      for (const bad of [0,-1,1.5,NaN,Infinity,MAX_WIDGET_APPROVAL_MS+1]) {
        expect(session.approve("select-frame",["connected"],bad)).toBe(false);
      }
      expect(listener).not.toHaveBeenCalled();
      expect(session.approve("select-frame",["connected"],MAX_WIDGET_APPROVAL_MS)).toBe(true);
      expect(session.select(facts)?.frame.id).toBe("on");
      expect(session.canOpen()).toBe(false);
      expect(session.open()).toBe(false);
      expect(session.approve("open-own-module",[],1000)).toBe(true);
      expect(session.canOpen()).toBe(true);
      expect(session.open()).toBe(true);
      session.revoke("open-own-module");
      expect(session.canOpen()).toBe(false);
      expect(session.open()).toBe(false);
      expect(session.select(facts)).not.toBeNull();
      expect(listener).toHaveBeenCalledTimes(3);
      unsub();
      session.revoke("select-frame");
      expect(session.select(facts)).toBeNull();
      expect(listener).toHaveBeenCalledTimes(3);
      expect(f.open).toHaveBeenCalledTimes(1);
    } finally {await f.ctrl.dispose();}
  });

  it("expires each approval at the exact monotonic deadline and publishes without manual rendering", async () => {
    const f = await fixture();
    try {
      const session = await f.create();
      vi.useFakeTimers({toFake:["setTimeout","clearTimeout","performance"]});
      const listener = vi.fn();
      session.subscribe(listener);
      expect(session.approve("select-frame",["connected"],100)).toBe(true);
      expect(session.approve("open-own-module",[],50)).toBe(true);
      vi.advanceTimersByTime(49);
      expect(session.canOpen()).toBe(true);
      expect(session.select(facts)).not.toBeNull();
      const before = session.getSnapshot();
      vi.advanceTimersByTime(1);
      expect(session.canOpen()).toBe(false);
      expect(session.open()).toBe(false);
      expect(session.getSnapshot()).toBe(before+1);
      expect(session.select(facts)).not.toBeNull();
      vi.advanceTimersByTime(50);
      expect(session.select(facts)).toBeNull();
      expect(session.getSnapshot()).toBe(before+2);
      expect(listener).toHaveBeenCalledTimes(4);
      expect(vi.getTimerCount()).toBe(0);
    } finally {await f.ctrl.dispose();}
  });

  it("checks expiry even if the notification timer has not run", async () => {
    const f = await fixture();
    try {
      const session = await f.create();
      let now = 100;
      const clock = vi.spyOn(performance,"now").mockImplementation(()=>now);
      try {
        expect(session.approve("select-frame",["connected"],1000)).toBe(true);
        expect(session.approve("open-own-module",[],1000)).toBe(true);
        now = 1099;
        expect(session.select(facts)).not.toBeNull();
        expect(session.canOpen()).toBe(true);
        now = 1100;
        expect(session.select(facts)).toBeNull();
        expect(session.open()).toBe(false);
        expect(f.open).not.toHaveBeenCalled();
      } finally {session.dispose();clock.mockRestore();}
    } finally {await f.ctrl.dispose();}
  });

  it("intersects current owner decisions and clears all prior approvals on owner revision", async () => {
    const f = await fixture();
    try {
      const session = await f.create();
      const notify = vi.fn();
      session.subscribe(notify);
      f.ownerChange(false);
      expect(session.approve("select-frame",["connected"],1000)).toBe(false);
      f.ownerChange(true);
      expect(session.approve("select-frame",["connected"],1000)).toBe(true);
      expect(session.approve("open-own-module",[],1000)).toBe(true);
      f.ownerSilently(false);
      expect(session.select(facts)).toBeNull();
      expect(session.open()).toBe(false);
      f.ownerChange(false);
      const prior = session.getSnapshot();
      f.ownerChange(true);
      expect(session.getSnapshot()).toBe(prior+1);
      expect(session.select(facts)).toBeNull();
      expect(session.open()).toBe(false);
      expect(session.approve("select-frame",["connected"],1000)).toBe(true);
      expect(session.select(facts)).not.toBeNull();
      expect(session.open()).toBe(false);
      expect(notify).toHaveBeenCalled();
    } finally {await f.ctrl.dispose();}
  });

  it("retires the session on disable, re-enable, profile changes and disposal without retaining grants", async () => {
    const f = await fixture();
    try {
      const first = await f.create();
      const notify = vi.fn();
      first.subscribe(notify);
      first.approve("select-frame",["connected"],1000);
      first.approve("open-own-module",[],1000);
      f.ctrl.setModuleLocallyDisabled(id,true);
      expect(first.select(facts)).toBeNull();
      expect(first.open()).toBe(false);
      expect(first.approve("open-own-module",[],1000)).toBe(false);
      expect(f.subscribers.size).toBe(0);
      expect(notify).toHaveBeenCalledTimes(3);
      f.ctrl.setModuleLocallyDisabled(id,false);
      const second = await f.create();
      expect(second.identity.bindingId).not.toBe(first.identity.bindingId);
      expect(second.select(facts)).toBeNull();
      expect(second.open()).toBe(false);
      second.approve("open-own-module",[],1000);
      f.ctrl.setUserId("synthetic-second-account");
      expect(second.open()).toBe(false);
      expect(f.subscribers.size).toBe(0);
      f.ctrl.setUserId(account);
      const third = await f.create();
      third.approve("select-frame",["connected"],1000);
      const disposed = vi.fn();
      third.subscribe(disposed);
      await f.ctrl.dispose();
      expect(disposed).toHaveBeenCalledTimes(1);
      expect(third.select(facts)).toBeNull();
      expect(third.open()).toBe(false);
      expect(f.subscribers.size).toBe(0);
    } finally {await f.ctrl.dispose();}
  });

  it("reserves one session per module and releases the slot after failure or disposal", async () => {
    const f = await fixture();
    try {
      const pending = f.create();
      await expect(f.create()).rejects.toThrow("unavailable");
      const first = await pending;
      await expect(f.create()).rejects.toThrow("unavailable");
      first.dispose();
      await expect(f.create({...f.owner,subscribe:()=>{throw new Error("subscription unavailable");}}))
        .rejects.toThrow("subscription unavailable");
      await expect(f.create({...f.owner,subscribe:()=>undefined as unknown as ()=>void}))
        .rejects.toThrow("owner unavailable");
      const next = await f.create();
      expect(next.identity.bindingId).not.toBe(first.identity.bindingId);
      expect(f.subscribers.size).toBe(1);
      next.dispose();
      expect(f.subscribers.size).toBe(0);
    } finally {await f.ctrl.dispose();}
  });

  it("denies reentrant owner revocation during approval and while reading facts", async () => {
    const f = await fixture();
    let callback: ()=>void = ()=>{};
    const owner: WidgetPresentationOwner = {
      subscribe: listener=>{callback=listener;return ()=>{};},
      authorize: ()=>{callback();return true;},
    };
    try {
      const denied = await f.create(owner);
      expect(denied.approve("select-frame",["connected"],1000)).toBe(false);
      expect(denied.select(facts)).toBeNull();
      denied.dispose();
      const session = await f.create();
      expect(session.approve("select-frame",["connected"],1000)).toBe(true);
      expect(session.select({...facts,get connected(){session.revoke("select-frame");return true;}})).toBeNull();
      expect(session.select(facts)).toBeNull();
    } finally {await f.ctrl.dispose();}
  });

  it("finishes revocation and notifies other listeners despite faulty host callbacks", async () => {
    const f = await fixture();
    const log = vi.spyOn(console,"error").mockImplementation(()=>{});
    try {
      const session = await f.create({
        authorize:()=>true,
        subscribe:()=>()=>{throw new Error("Broken owner cleanup");},
      });
      const listener = vi.fn();
      session.subscribe(()=>{throw new Error("Broken observer");});
      session.subscribe(listener);
      expect(session.approve("open-own-module",[],1000)).toBe(true);
      session.dispose();
      expect(session.open()).toBe(false);
      expect(listener).toHaveBeenCalledTimes(2);
      expect(log).toHaveBeenCalledWith("Widget presentation subscription cleanup failed");
      expect(log).toHaveBeenCalledWith("Widget presentation notification failed");
      const next = await f.create();
      next.dispose();
      await f.ctrl.dispose();
    } finally {log.mockRestore();await f.ctrl.dispose();}
  });

  it("does not leak subscriptions when owner setup disposes the runtime synchronously", async () => {
    const f = await fixture();
    const unsubscribe = vi.fn();
    try {
      await expect(f.create({
        authorize:()=>true,
        subscribe:()=>{void f.ctrl.dispose();return unsubscribe;},
      })).rejects.toThrow("unavailable");
      expect(unsubscribe).toHaveBeenCalledTimes(1);
      await expect(f.create()).rejects.toThrow("unavailable");
    } finally {await f.ctrl.dispose();}
  });
});

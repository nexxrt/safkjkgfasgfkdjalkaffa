import { describe, expect, it, vi } from "vitest";
import { ModuleRuntimeController } from "./registry";
import { createBuiltinClientAdapters } from "./builtin-adapters";
import { BUILTIN_MODULE_IDS } from "./contracts";
import type { ClientModuleAdapter, ModuleContributions, ModuleState } from "./contracts";

function state(id = "community.lifecycle"): ModuleState {
  return {
    module_id: id, kind: "client", version: "1.0.0", builtin: false,
    enabled: true, status: "active", settings: {},
    manifest: {
      id, name: "Synthetic module", kind: "client", version: "1.0.0",
      api_version: "2.0", permissions: ["ui:rail", "ui:command_palette", "ui:message_action"],
      entrypoints: {client: {slot: "modal", view_type: "declarative"}},
    },
  };
}

function invoke(contribution: ModuleContributions) {
  contribution.open?.();
  contribution.rail?.onOpen();
  contribution.spotlight?.forEach((item) => item.onRun());
  contribution.messageActions?.forEach((item) => item.onRun({
    messageId: "m", previewText: "Synthetic", authorName: "User", channelTitle: "Channel",
  }));
}

function adapterFor(id: string, run: () => void): ClientModuleAdapter {
  return {
    id,
    getContributions: () => ({
      moduleId: id, open: run,
      rail: {moduleId: id, icon: "puzzle", label: "Synthetic", viewTitle: "Synthetic", onOpen: run},
      spotlight: [{id: "open", moduleId: id, title: "Synthetic", detail: "", icon: "puzzle", keys: "", onRun: run}],
      messageActions: [{id: "action", moduleId: id, label: "Synthetic", icon: "puzzle", onRun: run}],
    }),
  };
}

const ctx = {isAdmin: false};

describe("Module contribution lifecycle", () => {
  it("only projects a registered adapter after successful activation; failure cannot fall back", async () => {
    const m = state();
    const run = vi.fn();
    let fail = true;
    let entered!: () => void;
    let release!: () => void;
    const started = new Promise<void>((resolve) => { entered = resolve; });
    const pending = new Promise<void>((resolve) => { release = resolve; });
    const adapter = adapterFor(m.module_id, run);
    adapter.onActivate = async () => {
      entered();
      await pending;
      if (fail) throw new Error("Synthetic activation failure");
    };
    const ctrl = new ModuleRuntimeController(async () => ({modules: [m]}), [adapter]);
    try {
      expect(ctrl.resolveContributions(ctx)).toEqual([]);
      const activation = ctrl.setToken("session");
      await started;
      expect(ctrl.getSnapshot().adapterStates[m.module_id]).toBe("activating");
      expect(ctrl.resolveContributions(ctx)).toEqual([]);
      release();
      await activation;
      expect(ctrl.getSnapshot().adapterStates[m.module_id]).toBe("failed");
      expect(ctrl.resolveContributions(ctx)).toEqual([]);
      fail = false;
      await ctrl.refreshModules();
      expect(ctrl.getSnapshot().adapterStates[m.module_id]).toBe("active");
      const [fresh] = ctrl.resolveContributions(ctx);
      invoke(fresh);
      expect(run).toHaveBeenCalledTimes(4);
    } finally { release(); await ctrl.dispose(); }
  });

  it("invalidates all existing action surfaces across local disable, re-enable, refresh, logout and disposal", async () => {
    const m = state();
    let modules = [m];
    const run = vi.fn();
    const ctrl = new ModuleRuntimeController(async () => ({modules}), [adapterFor(m.module_id, run)]);
    try {
      await ctrl.setToken("session");
      const [initial] = ctrl.resolveContributions(ctx);
      invoke(initial);
      expect(run).toHaveBeenCalledTimes(4);
      ctrl.setModuleLocallyDisabled(m.module_id, false); // no state change
      invoke(initial);
      expect(run).toHaveBeenCalledTimes(8);
      ctrl.setModuleLocallyDisabled(m.module_id, true);
      expect(ctrl.resolveContributions(ctx)).toEqual([]);
      invoke(initial);
      expect(run).toHaveBeenCalledTimes(8);
      await ctrl.syncAdapters();
      ctrl.setModuleLocallyDisabled(m.module_id, false);
      await ctrl.syncAdapters();
      // Wait for the serialized activation scheduled by the preceding call.
      await ctrl.refreshModules();
      expect(ctrl.getSnapshot().adapterStates[m.module_id]).toBe("active");
      invoke(initial);
      expect(run).toHaveBeenCalledTimes(8);
      const [fresh] = ctrl.resolveContributions(ctx);
      invoke(fresh);
      expect(run).toHaveBeenCalledTimes(12);
      modules = [{...m, version: "2.0.0", manifest: {...m.manifest, version: "2.0.0"}}];
      await ctrl.refreshModules();
      invoke(fresh);
      expect(run).toHaveBeenCalledTimes(12);
      const [updated] = ctrl.resolveContributions(ctx);
      invoke(updated);
      expect(run).toHaveBeenCalledTimes(16);
      await ctrl.setToken(null);
      invoke(updated);
      expect(run).toHaveBeenCalledTimes(16);
      await ctrl.setToken("session");
      invoke(updated);
      expect(run).toHaveBeenCalledTimes(16);
      const [relogged] = ctrl.resolveContributions(ctx);
      invoke(relogged);
      expect(run).toHaveBeenCalledTimes(20);
      await ctrl.dispose();
      invoke(relogged);
      expect(ctrl.resolveContributions(ctx)).toEqual([]);
      expect(run).toHaveBeenCalledTimes(20);
    } finally { await ctrl.dispose(); }
  });

  it("unknown declarative modules keep fresh actions but cannot reuse a disabled or removed snapshot", async () => {
    const m = state("community.unknown");
    let modules = [m];
    const open = vi.fn();
    const ctrl = new ModuleRuntimeController(async () => ({modules}));
    const context = {...ctx, openCustomModule: open};
    try {
      await ctrl.setToken("session");
      const [initial] = ctrl.resolveContributions(context);
      invoke(initial);
      expect(open).toHaveBeenCalledTimes(3);
      ctrl.setModuleLocallyDisabled(m.module_id, true);
      invoke(initial);
      expect(open).toHaveBeenCalledTimes(3);
      ctrl.setModuleLocallyDisabled(m.module_id, false);
      invoke(initial);
      expect(open).toHaveBeenCalledTimes(3);
      const [fresh] = ctrl.resolveContributions(context);
      invoke(fresh);
      expect(open).toHaveBeenCalledTimes(6);
      modules = [{...m, enabled: false, status: "disabled"}];
      await ctrl.refreshModules();
      expect(ctrl.resolveContributions(context)).toEqual([]);
      invoke(fresh);
      expect(open).toHaveBeenCalledTimes(6);
      modules = [m];
      await ctrl.refreshModules();
      const [again] = ctrl.resolveContributions(context);
      invoke(again);
      expect(open).toHaveBeenCalledTimes(9);
      modules = [];
      await ctrl.refreshModules();
      invoke(again);
      expect(open).toHaveBeenCalledTimes(9);
      expect(ctrl.resolveContributions(context)).toEqual([]);
    } finally { await ctrl.dispose(); }
  });

  it("reactivates after a rapid local disable and re-enable while teardown is pending", async () => {
    const m = state("community.rapid");
    const run = vi.fn();
    const adapter = adapterFor(m.module_id, run);
    let entered!: () => void;
    let release!: () => void;
    const started = new Promise<void>((r) => { entered = r; });
    const pending = new Promise<void>((r) => { release = r; });
    adapter.onDeactivate = async () => { entered(); await pending; };
    const activate = vi.fn();
    adapter.onActivate = activate;
    const ctrl = new ModuleRuntimeController(async () => ({modules: [m]}), [adapter]);
    try {
      await ctrl.setToken("session");
      const [initial] = ctrl.resolveContributions(ctx);
      ctrl.setModuleLocallyDisabled(m.module_id, true);
      await started;
      expect(ctrl.resolveContributions(ctx)).toEqual([]);
      ctrl.setModuleLocallyDisabled(m.module_id, false);
      expect(ctrl.resolveContributions(ctx)).toEqual([]);
      const settled = ctrl.syncAdapters();
      release();
      await settled;
      expect(ctrl.getSnapshot().adapterStates[m.module_id]).toBe("active");
      expect(activate).toHaveBeenCalledTimes(2);
      invoke(initial);
      expect(run).not.toHaveBeenCalled();
      const [fresh] = ctrl.resolveContributions(ctx);
      invoke(fresh);
      expect(run).toHaveBeenCalledTimes(4);
    } finally { release(); await ctrl.dispose(); }
  });

  it("does not inherit active lifecycle from a different registered adapter with the same ID", async () => {
    const m = state("community.replacement");
    const oldRun = vi.fn();
    const newRun = vi.fn();
    const oldAdapter = adapterFor(m.module_id, oldRun);
    const newAdapter = adapterFor(m.module_id, newRun);
    const deactivate = vi.fn();
    const activate = vi.fn();
    oldAdapter.onDeactivate = deactivate;
    newAdapter.onActivate = activate;
    const ctrl = new ModuleRuntimeController(async () => ({modules: [m]}), [oldAdapter]);
    try {
      await ctrl.setToken("session");
      const [old] = ctrl.resolveContributions(ctx);
      ctrl.setAdapters([newAdapter]);
      expect(ctrl.resolveContributions(ctx)).toEqual([]);
      invoke(old);
      expect(oldRun).not.toHaveBeenCalled();
      await ctrl.syncAdapters();
      expect(deactivate).toHaveBeenCalledTimes(1);
      expect(activate).toHaveBeenCalledTimes(1);
      const [fresh] = ctrl.resolveContributions(ctx);
      invoke(fresh);
      expect(newRun).toHaveBeenCalledTimes(4);
      invoke(old);
      expect(oldRun).not.toHaveBeenCalled();
    } finally { await ctrl.dispose(); }
  });

  it("does not expose old contributions during a session switch or after registry failure", async () => {
    const m = state("community.switch");
    let resolve!: (value: {modules: ModuleState[]}) => void;
    let fail = false;
    const wait = new Promise<{modules: ModuleState[]}>((r) => { resolve = r; });
    const open = vi.fn();
    const ctrl = new ModuleRuntimeController(async (_path, _opts, token) => {
      if (fail) throw new Error("Synthetic registry failure");
      return token === "new" ? wait : {modules: [m]};
    });
    const context = {...ctx, openCustomModule: open};
    try {
      await ctrl.setToken("old");
      const [old] = ctrl.resolveContributions(context);
      const switching = ctrl.setToken("new");
      expect(ctrl.resolveContributions(context)).toEqual([]);
      invoke(old);
      expect(open).not.toHaveBeenCalled();
      resolve({modules: [m]});
      await switching;
      const [fresh] = ctrl.resolveContributions(context);
      invoke(fresh);
      expect(open).toHaveBeenCalledTimes(3);
      fail = true;
      await ctrl.refreshModules();
      invoke(fresh);
      expect(ctrl.resolveContributions(context)).toEqual([]);
      expect(open).toHaveBeenCalledTimes(3);
    } finally { resolve({modules: []}); await ctrl.dispose(); }
  });
});

describe("Composition-bound module routing", () => {
  it("uses the registered Whiteboard and Kanban bindings and denies retired actions", async () => {
    const whiteboard = state(BUILTIN_MODULE_IDS.WHITEBOARD);
    const kanban = state(BUILTIN_MODULE_IDS.KANBAN);
    const openWhiteboard = vi.fn();
    const openKanban = vi.fn();
    const createKanbanFromMessage = vi.fn();
    const ctrl = new ModuleRuntimeController(async () => ({modules: [whiteboard, kanban]}),
      createBuiltinClientAdapters({openWhiteboard, openKanban, createKanbanFromMessage}));
    try {
      await ctrl.setToken("bound-session");
      const [wb, kb] = ctrl.resolveContributions(ctx);
      wb.open?.();
      wb.rail?.onOpen();
      kb.spotlight?.[0]?.onRun();
      kb.messageActions?.[0]?.onRun({messageId: "m", previewText: "Task", authorName: "User", channelTitle: "Room"});
      expect(openWhiteboard).toHaveBeenCalledTimes(2);
      expect(openKanban).toHaveBeenCalledTimes(1);
      expect(createKanbanFromMessage).toHaveBeenCalledWith({
        title: "Task", description: "Из сообщения User (#Room):\n\nTask",
      });
      ctrl.setModuleLocallyDisabled(kanban.module_id, true);
      invoke(kb);
      expect(openKanban).toHaveBeenCalledTimes(1);
      expect(createKanbanFromMessage).toHaveBeenCalledTimes(1);
      ctrl.setModuleLocallyDisabled(kanban.module_id, false);
      await ctrl.refreshModules();
      invoke(kb);
      expect(openKanban).toHaveBeenCalledTimes(1);
      const current = ctrl.resolveContributions(ctx).find(c => c.moduleId === kanban.module_id);
      current?.open?.();
      expect(openKanban).toHaveBeenCalledTimes(2);
    } finally { await ctrl.dispose(); }
  });

  it("projects a guarded catalog-only opening for a server module", async () => {
    const client = state("community.server-catalog");
    const server: ModuleState = {...client, kind: "server", manifest: {
      ...client.manifest, kind: "server", permissions: [], entrypoints: {server: {actions: ["status"]}},
    }};
    const open = vi.fn();
    const ctrl = new ModuleRuntimeController(async () => ({modules: [server]}));
    try {
      await ctrl.setToken("server-catalog-session");
      const [contribution] = ctrl.resolveContributions({...ctx, openCustomModule: open});
      expect(contribution).toBeDefined();
      expect(contribution.rail).toBeUndefined();
      expect(contribution.spotlight).toBeUndefined();
      contribution.open?.();
      expect(open).toHaveBeenCalledTimes(1);
      await ctrl.setToken(null);
      contribution.open?.();
      expect(open).toHaveBeenCalledTimes(1);
    } finally { await ctrl.dispose(); }
  });
});

describe("Trusted call action contribution lifecycle", () => {
  it("guards all call action handles across disable, replacement and logout", async () => {
    const m = state("community.call-action");
    const run = vi.fn();
    const make = (): ClientModuleAdapter => ({
      id: m.module_id,
      getContributions: () => ({moduleId: m.module_id, callActions: [{
        id: "action", moduleId: m.module_id, label: "Action", title: "Synthetic action", icon: "puzzle", onRun: run,
      }]}),
    });
    const ctrl = new ModuleRuntimeController(async () => ({modules: [m]}), [make()]);
    const currentAction = () => ctrl.resolveContributions(ctx)[0]?.callActions?.[0];
    try {
      await ctrl.setToken("call-action-session");
      const initial = currentAction()!;
      initial.onRun();
      expect(run).toHaveBeenCalledTimes(1);
      ctrl.setModuleLocallyDisabled(m.module_id, true);
      initial.onRun();
      expect(currentAction()).toBeUndefined();
      expect(run).toHaveBeenCalledTimes(1);
      ctrl.setModuleLocallyDisabled(m.module_id, false);
      await ctrl.refreshModules();
      initial.onRun();
      expect(run).toHaveBeenCalledTimes(1);
      const restored = currentAction()!;
      restored.onRun();
      expect(run).toHaveBeenCalledTimes(2);
      ctrl.setAdapters([make()]);
      await ctrl.refreshModules();
      restored.onRun();
      expect(run).toHaveBeenCalledTimes(2);
      const replaced = currentAction()!;
      replaced.onRun();
      expect(run).toHaveBeenCalledTimes(3);
      await ctrl.setToken(null);
      replaced.onRun();
      expect(currentAction()).toBeUndefined();
      expect(run).toHaveBeenCalledTimes(3);
    } finally { await ctrl.dispose(); }
  });
});

describe("Trusted widget lifecycle", () => {
  it("only renders current widgets and injects the guarded opening handle", async () => {
    const m = state("community.widget-lifecycle");
    const open = vi.fn();
    const forged = vi.fn();
    let renderedOpen: (() => void) | undefined;
    const render = vi.fn((onOpen: () => void) => {
      renderedOpen = onOpen;
      return "synthetic widget";
    });
    const make = (): ClientModuleAdapter => ({
      id: m.module_id,
      getContributions: () => ({moduleId: m.module_id, widgets: [{
        id: "widget", moduleId: m.module_id, slot: "rail-footer", render, onOpen: open,
        mobile: {label: "Synthetic", icon: "puzzle"},
      }]}),
    });
    const ctrl = new ModuleRuntimeController(async () => ({modules: [m]}), [make()]);
    const currentWidget = () => ctrl.resolveContributions(ctx)[0]?.widgets?.[0];
    try {
      await ctrl.setToken("widget-session");
      const initial = currentWidget()!;
      expect(initial.render(forged)).toBe("synthetic widget");
      renderedOpen!();
      initial.onOpen();
      expect(open).toHaveBeenCalledTimes(2);
      expect(forged).not.toHaveBeenCalled();
      const staleOpen = renderedOpen!;
      ctrl.setModuleLocallyDisabled(m.module_id, true);
      expect(currentWidget()).toBeUndefined();
      expect(initial.render(forged)).toBeNull();
      staleOpen();
      initial.onOpen();
      expect(open).toHaveBeenCalledTimes(2);
      expect(render).toHaveBeenCalledTimes(1);
      ctrl.setModuleLocallyDisabled(m.module_id, false);
      await ctrl.refreshModules();
      expect(initial.render(forged)).toBeNull();
      const restored = currentWidget()!;
      expect(restored.render(forged)).toBe("synthetic widget");
      restored.onOpen();
      expect(open).toHaveBeenCalledTimes(3);
      ctrl.setAdapters([make()]);
      await ctrl.refreshModules();
      expect(restored.render(forged)).toBeNull();
      restored.onOpen();
      expect(open).toHaveBeenCalledTimes(3);
      const replacement = currentWidget()!;
      replacement.onOpen();
      expect(open).toHaveBeenCalledTimes(4);
      await ctrl.setToken(null);
      expect(replacement.render(forged)).toBeNull();
      replacement.onOpen();
      expect(currentWidget()).toBeUndefined();
      expect(open).toHaveBeenCalledTimes(4);
      expect(forged).not.toHaveBeenCalled();
    } finally { await ctrl.dispose(); }
  });
});

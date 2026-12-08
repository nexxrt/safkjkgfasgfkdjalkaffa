import fs from "node:fs";
import path from "node:path";
import React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it, vi } from "vitest";
import {
  BUILTIN_MODULE_IDS,
  CORE_API_VERSION,
  type ClientModuleAdapter,
  type ModuleState,
} from "./contracts";
import { ModuleEventBus } from "./event-bus";
import {
  BoundedEventDeduper,
  ModuleRuntimeController,
  createIsolatedStorage,
  createScopedCoreAPI,
  safeModuleStorageKey,
  type CoreAPITransport,
} from "./registry";
import { createBuiltinClientAdapters } from "./builtin-adapters";
import { CustomModuleDialog, PluginsDialog } from "@/components/template/TemplateDialogs";

function makeMemoryStorage() {
  const map = new Map<string, string>();
  return {
    get length() {
      return map.size;
    },
    key(index: number) {
      return Array.from(map.keys())[index] ?? null;
    },
    getItem(k: string) {
      return map.has(k) ? map.get(k)! : null;
    },
    setItem(k: string, v: string) {
      map.set(k, v);
    },
    removeItem(k: string) {
      map.delete(k);
    },
  };
}

function makeModule(id: string, overrides: Partial<ModuleState> = {}): ModuleState {
  return {
    module_id: id,
    kind: "hybrid",
    version: "2.0.0",
    builtin: id.startsWith("builtin."),
    enabled: true,
    status: "active",
    settings: { flag: true },
    manifest: {
      id,
      name: id,
      version: "2.0.0",
      kind: "hybrid",
      builtin: id.startsWith("builtin."),
      api_version: CORE_API_VERSION,
      permissions: ["events:subscribe", "events:emit", "storage:module", "ui:rail", "ui:command_palette"],
      entrypoints: {
        client: { slot: "modal", view_type: "declarative", title: id },
        server: { actions: ["ping"] },
      },
    },
    ...overrides,
  };
}

describe("PR 4 Modular Runtime, Lifecycle, Storage, EventBus, and Architecture Boundaries", () => {
  it("HC-32: length-prefixed storage prevents collisions across overlapping module IDs and keys", () => {
    const backing = makeMemoryStorage();
    const allowAll = () => true;

    const storeFoo = createIsolatedStorage("community.foo", allowAll, backing);
    const storeFooBar = createIsolatedStorage("community.foo__bar", allowAll, backing);

    expect(safeModuleStorageKey("community.foo", "bar__x")).not.toBe(
      safeModuleStorageKey("community.foo__bar", "x"),
    );

    storeFoo.set("bar__x", "from-foo");
    storeFooBar.set("x", "from-foo-bar");

    expect(storeFoo.get("bar__x")).toBe("from-foo");
    expect(storeFooBar.get("x")).toBe("from-foo-bar");

    // Clearing community.foo must NOT delete community.foo__bar's data!
    storeFoo.clear();
    expect(storeFoo.get("bar__x")).toBeNull();
    expect(storeFooBar.get("x")).toBe("from-foo-bar");

    // Colon delimiter edge case
    const storeA = createIsolatedStorage("mod.a", allowAll, backing);
    const storeAB = createIsolatedStorage("mod.a:b", allowAll, backing);
    storeA.set("b:k", 1);
    storeAB.set("k", 2);
    expect(storeA.get("b:k")).toBe(1);
    expect(storeAB.get("k")).toBe(2);
  });

  it("ARCH-08: server-ack-first EventBus never publishes on POST failure and deduplicates WS echoes", async () => {
    const bus = new ModuleEventBus();
    const deduper = new BoundedEventDeduper();
    const received: Array<{ topic: string; eventId?: string }> = [];
    const modState = makeModule("community.echo");

    bus.subscribe("community.listener", "mod.community.echo.*", (ev) => {
      received.push({ topic: ev.topic, eventId: ev.eventId });
    });

    // 1. Rejected POST -> 0 local deliveries!
    const failingTransport: CoreAPITransport = {
      invokeAction: vi.fn(async () => ({})),
      emitEvent: vi.fn(async () => {
        throw new Error("403 forbidden");
      }),
      kvGet: vi.fn(async () => null),
      kvSet: vi.fn(async () => ({ module_id: "x", scope: "me", key: "k", value: 1 })),
      kvDelete: vi.fn(async () => {}),
    };
    const apiFail = createScopedCoreAPI(() => modState, bus, failingTransport, makeMemoryStorage(), deduper);
    await expect(apiFail.emit("mod.community.echo.denied", { x: 1 })).rejects.toThrow("403 forbidden");
    expect(received).toHaveLength(0);

    // 2. Accepted POST -> 1 delivery, and subsequent WS echo with same eventId is deduplicated!
    const okTransport: CoreAPITransport = {
      ...failingTransport,
      emitEvent: vi.fn(async (_id, _topic, _payload, opts) => ({
        eventId: opts?.eventId || "evt-1",
        timestamp: 123456,
      })),
    };
    const apiOk = createScopedCoreAPI(() => modState, bus, okTransport, makeMemoryStorage(), deduper);
    const ack = await apiOk.emit("mod.community.echo.ok", { ok: true }, { eventId: "evt-dedupe-1" });
    expect(ack.eventId).toBe("evt-dedupe-1");
    expect(received).toHaveLength(1);

    // Simulate WS echo arriving after HTTP ack -> deduper blocks duplicate!
    if (deduper.mark("evt-dedupe-1")) {
      bus.publish({
        eventId: "evt-dedupe-1",
        topic: "mod.community.echo.ok",
        sourceModule: "community.echo",
        timestamp: 123456,
        payload: { ok: true },
      });
    }
    expect(received).toHaveLength(1);

    // 3. WS echo arriving BEFORE HTTP ack resolves -> still exactly 1 delivery!
    let resolveEmit!: (v: { eventId: string }) => void;
    const delayedTransport: CoreAPITransport = {
      ...failingTransport,
      emitEvent: vi.fn(
        () =>
          new Promise<{ eventId: string }>((resolve) => {
            resolveEmit = resolve;
          }),
      ),
    };
    const apiDelayed = createScopedCoreAPI(() => modState, bus, delayedTransport, makeMemoryStorage(), deduper);
    const emitPromise = apiDelayed.emit("mod.community.echo.race", { r: 1 }, { eventId: "evt-race-2" });
    expect(received).toHaveLength(1); // Not published before ack/WS!

    if (deduper.mark("evt-race-2")) {
      bus.publish({
        eventId: "evt-race-2",
        topic: "mod.community.echo.race",
        sourceModule: "community.echo",
        timestamp: 123457,
        payload: { r: 1 },
      });
    }
    expect(received).toHaveLength(2);
    resolveEmit({ eventId: "evt-race-2" });
    await emitPromise;
    expect(received).toHaveLength(2);
  });

  it("HC-37 & HC-38: tri-state fail-closed registry and explicit adapter lifecycle with rollback, disable-while-activating, and cleanup", async () => {
    let failFetch = true;
    let activateMode: "throw" | "hang" | "ok" = "throw";
    let releaseHang!: () => void;
    let currentModules: ModuleState[] = [makeModule("community.life")];
    const deactivated = vi.fn();
    let deactivateFail = false;

    const testAdapter: ClientModuleAdapter = {
      id: "community.life",
      async onActivate(api) {
        api.subscribe("mod.community.life.*", () => {});
        if (activateMode === "throw") {
          throw new Error("activation boom");
        }
        if (activateMode === "hang") {
          await new Promise<void>((r) => {
            releaseHang = r;
          });
        }
      },
      async onDeactivate() {
        deactivated();
        if (deactivateFail) throw new Error("cleanup failed");
      },
    };

    const apiFetch = vi.fn(async (reqPath: string) => {
      if (reqPath === "/api/modules") {
        if (failFetch) throw new Error("503 service unavailable");
        return { modules: currentModules };
      }
      return { ok: true };
    });

    const ctrl = new ModuleRuntimeController(apiFetch, [testAdapter]);

    // 0. Before login (idle) -> strictly fail-closed even for built-ins!
    expect(ctrl.getSnapshot().registryState).toBe("idle");
    expect(ctrl.isModuleEnabled(BUILTIN_MODULE_IDS.WHITEBOARD)).toBe(false);
    expect(ctrl.getModuleAvailability(BUILTIN_MODULE_IDS.WHITEBOARD)).toBe("unknown");

    // 1. Failed fetch -> registryState === "error", fail-closed!
    await ctrl.setToken("tok-1");
    expect(ctrl.getSnapshot().registryState).toBe("error");
    expect(ctrl.getSnapshot().registryError).toContain("503");
    expect(ctrl.isModuleEnabled(BUILTIN_MODULE_IDS.WHITEBOARD)).toBe(false);
    expect(ctrl.isModuleEnabled("community.life")).toBe(false);
    expect(ctrl.getModuleAvailability("community.life")).toBe("unknown");

    // 2. Refresh succeeds, but onActivate throws -> rollback bus subscriptions, state === "failed", visible error!
    failFetch = false;
    await ctrl.refreshModules("tok-1");
    expect(ctrl.getSnapshot().registryState).toBe("ready");
    expect(ctrl.isModuleEnabled("community.life")).toBe(true);
    expect(ctrl.getModuleAvailability("community.life")).toBe("enabled");
    expect(ctrl.getSnapshot().adapterStates["community.life"]).toBe("failed");
    expect(ctrl.getSnapshot().moduleErrors["community.life"]).toContain("activation boom");
    expect(ctrl.bus.subscriberCount()).toBe(0);

    // 3. Disable-while-activating race: start pending activation, then logout before it finishes!
    activateMode = "hang";
    const refreshPending = ctrl.refreshModules("tok-1");
    await Promise.resolve();
    await Promise.resolve();
    expect(ctrl.getSnapshot().adapterStates["community.life"]).toBe("activating");

    const logoutPending = ctrl.setToken(null);
    releaseHang();
    await Promise.all([refreshPending, logoutPending]);
    expect(ctrl.getSnapshot().adapterStates["community.life"]).toBe("idle");
    expect(ctrl.bus.subscriberCount()).toBe(0);
    expect(deactivated).toHaveBeenCalledTimes(1);

    // 4. Clean re-login + successful activation + WS echo deduplication end-to-end through controller
    activateMode = "ok";
    await ctrl.setToken("tok-2");
    expect(ctrl.getSnapshot().adapterStates["community.life"]).toBe("active");
    expect(ctrl.getSnapshot().moduleErrors["community.life"]).toBeUndefined();
    expect(ctrl.bus.subscriberCount()).toBe(1);

    const receivedViaCtrl: string[] = [];
    ctrl.bus.subscribe("community.observer", "mod.community.life.*", (ev) => receivedViaCtrl.push(ev.eventId || ""));
    const scoped = ctrl.getScopedAPI("community.life");
    const ack = await scoped.emit("mod.community.life.ping", { n: 1 }, { eventId: "evt-ctrl-99" });
    ctrl.handleModuleWsEvent("module.event", {
      event_id: ack.eventId,
      module_id: "community.life",
      topic: "mod.community.life.ping",
      payload: { n: 1 },
    });
    expect(receivedViaCtrl).toEqual(["evt-ctrl-99"]); // Exactly 1 delivery!

    // 5. Cleanup error on deactivate is recorded visibly in moduleErrors (not swallowed!)
    deactivateFail = true;
    currentModules = [makeModule("community.life", { enabled: false, status: "disabled" })];
    await ctrl.refreshModules("tok-2");
    expect(ctrl.getSnapshot().adapterStates["community.life"]).toBe("idle");
    expect(ctrl.getSnapshot().moduleErrors["community.life"]).toContain("cleanup failed");
    expect(ctrl.bus.subscriberCount()).toBe(1); // Only community.observer remains; community.life unsubscribed!

    await ctrl.dispose();
  });

  it("HC-15 & ARCH-01: built-in adapters supply UI contributions without feature-specific Shell callbacks", () => {
    const openWb = vi.fn();
    const openKb = vi.fn();
    const createKb = vi.fn();
    const openSp = vi.fn();
    const adapters = createBuiltinClientAdapters({
      openWhiteboard: openWb,
      openKanban: openKb,
      openSoundpad: openSp,
      createKanbanFromMessage: createKb,
    });
    expect(adapters.map((a) => a.id)).toEqual([
      BUILTIN_MODULE_IDS.WHITEBOARD,
      BUILTIN_MODULE_IDS.KANBAN,
      BUILTIN_MODULE_IDS.SOUNDPAD,
      BUILTIN_MODULE_IDS.MCP,
    ]);

    const openMcp = vi.fn();

    const wbState = makeModule(BUILTIN_MODULE_IDS.WHITEBOARD);
    const kbState = makeModule(BUILTIN_MODULE_IDS.KANBAN);
    const spState = makeModule(BUILTIN_MODULE_IDS.SOUNDPAD);
    const mcpState = makeModule(BUILTIN_MODULE_IDS.MCP);

    const wbContrib = adapters[0].getContributions!(wbState, { isAdmin: true });
    const kbContrib = adapters[1].getContributions!(kbState, { isAdmin: true });
    const spContrib = adapters[2].getContributions!(spState, { isAdmin: true });
    const mcpAdminContrib = adapters[3].getContributions!(mcpState, { isAdmin: true, openSettingsTab: openMcp });
    const mcpMemberContrib = adapters[3].getContributions!(mcpState, { isAdmin: false, openSettingsTab: openMcp });

    expect(wbContrib.rail?.moduleId).toBe(BUILTIN_MODULE_IDS.WHITEBOARD);
    wbContrib.rail?.onOpen();
    expect(openWb).toHaveBeenCalledTimes(1);
    expect(spContrib.rail?.moduleId).toBe(BUILTIN_MODULE_IDS.SOUNDPAD);
    spContrib.rail?.onOpen();
    expect(openSp).toHaveBeenCalledTimes(1);
    expect(spContrib.callActions).toHaveLength(1);
    spContrib.callActions![0].onRun();
    expect(openSp).toHaveBeenCalledTimes(2);

    kbContrib.open?.();
    expect(openKb).toHaveBeenCalledTimes(1);
    expect(kbContrib.messageActions).toHaveLength(1);
    kbContrib.messageActions![0].onRun({
      messageId: "m-1",
      previewText: "Fix race condition",
      authorName: "Alice",
      channelTitle: "общий",
    });
    expect(createKb).toHaveBeenCalledWith({
      title: "Fix race condition",
      description: expect.stringContaining("Alice"),
    });

    expect(mcpAdminContrib.spotlight).toHaveLength(1);
    expect(mcpMemberContrib.spotlight).toHaveLength(0);
    mcpAdminContrib.open?.();
    expect(openMcp).toHaveBeenCalledWith("mcp");
    mcpMemberContrib.open?.();
    expect(openMcp).toHaveBeenCalledTimes(1);

    // ARCH-01 static import-boundary assertion: TemplateWorkspace must remain decoupled from feature modals/IDs!
    const workspaceSrc = fs.readFileSync(
      path.resolve(__dirname, "../components/template/TemplateWorkspace.tsx"),
      "utf8",
    );
    expect(workspaceSrc).not.toContain("WhiteboardModal");
    expect(workspaceSrc).not.toContain("KanbanBoardModal");
    expect(workspaceSrc).not.toContain("AdminMcpKeysTab");
    expect(workspaceSrc).not.toContain("BUILTIN_MODULE_IDS");
    expect(workspaceSrc).not.toContain("onOpenWhiteboard");
    expect(workspaceSrc).not.toMatch(/\bonOpenKanban\b/);
    expect(workspaceSrc).not.toContain("onCreateKanbanFromMessage");
    expect(workspaceSrc).not.toContain("onOpenSoundpad");
    expect(workspaceSrc).not.toContain("openSettingsMcp");
  });

  it("ARCH-04 & ARCH-05: declarative ClientAction inputs, unsupported view_type notice, package update, and registry error banner", () => {
    const customMod = makeModule("community.standup", {
      builtin: false,
      manifest: {
        id: "community.standup",
        name: "Standup Helper",
        version: "1.0.0",
        kind: "hybrid",
        api_version: CORE_API_VERSION,
        permissions: ["events:emit", "ui:rail"],
        entrypoints: {
          client: {
            slot: "modal",
            view_type: "declarative",
            title: "Standup Helper",
            declarative_markdown: "Ежедневный отчёт команды",
            actions: [
              { id: "act-ping", label: "Отправить статус", server_action: "ping", input_label: "Что сделано?" },
              { id: "act-ev", label: "Событие", event_topic: "mod.community.standup.posted" },
            ],
          },
          server: { actions: ["ping"] },
        },
      },
    });

    const customHtml = renderToStaticMarkup(
      <CustomModuleDialog
        mod={customMod}
        onClose={() => {}}
        onInvokeAction={async () => ({ ok: true })}
        onEmitEvent={async () => ({ eventId: "evt-1" })}
      />,
    );
    expect(customHtml).toContain("Что сделано?");
    expect(customHtml).toContain("Отправить статус");
    expect(customHtml).toContain("mod.community.standup.posted");

    const pluginsErrorHtml = renderToStaticMarkup(
      <PluginsDialog
        open={true}
        onClose={() => {}}
        isAdmin={true}
        modules={[makeModule(BUILTIN_MODULE_IDS.WHITEBOARD), customMod]}
        registryState="error"
        registryError="Сервер недоступен (503)"
        onRefreshModules={async () => {}}
        pinnedIds={[]}
        onTogglePin={() => {}}
        onOpenModule={() => {}}
        onSetModuleEnabled={async () => {}}
        onInstallModule={async () => {}}
        onUpdateModule={async () => {}}
        onUninstallModule={async () => {}}
        onUpdateModuleSettings={async () => {}}
      />,
    );
    expect(pluginsErrorHtml).toContain("Реестр модулей недоступен");
    expect(pluginsErrorHtml).toContain("Сервер недоступен (503)");
    expect(pluginsErrorHtml).toContain("Повторить");
    // Update button appears ONLY for third-party module (Standup Helper), never for built-in Whiteboard
    expect(pluginsErrorHtml).toContain("Обновить Standup Helper");
    expect(pluginsErrorHtml).not.toContain("Обновить builtin.whiteboard");
  });
});

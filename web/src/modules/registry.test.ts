import { describe, expect, it, vi } from "vitest";
import { ModuleEventBus } from "./event-bus";
import { createScopedCoreAPI, type CoreAPITransport } from "./registry";
import { CORE_API_VERSION, ModulePermissionError, type ModuleState } from "./contracts";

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

function makeTransport(): CoreAPITransport {
  return {
    invokeAction: vi.fn(async () => ({ ok: true })),
    emitEvent: vi.fn(async () => {}),
    kvGet: vi.fn(async () => null),
    kvSet: vi.fn(async (moduleId, key, value, scope = "global") => ({
      module_id: moduleId,
      scope,
      key,
      value,
    })),
    kvDelete: vi.fn(async () => {}),
  };
}

describe("Client Modular Runtime (EventBus, Permissions, Isolation)", () => {
  it("routes wildcard events and isolates throwing handlers", () => {
    const errors: string[] = [];
    const bus = new ModuleEventBus((modId, topic) => errors.push(`${modId}:${topic}`));
    const received: string[] = [];

    bus.subscribe("mod.buggy", "core.voice.*", () => {
      throw new Error("boom");
    });
    bus.subscribe("mod.healthy", "core.voice.*", (ev) => {
      received.push(ev.topic);
    });

    bus.publish({
      topic: "core.voice.joined",
      sourceModule: "core",
      timestamp: 1,
      payload: { channel_id: "voice-general" },
    });

    expect(received).toEqual(["core.voice.joined"]);
    expect(errors).toEqual(["mod.buggy:core.voice.joined"]);
  });

  it("enforces permissions, topic prefixes, disabled state, and isolated storage", async () => {
    const bus = new ModuleEventBus();
    const storage = makeMemoryStorage();
    const transport = makeTransport();

    let stateA: ModuleState = {
      module_id: "community.alpha",
      kind: "hybrid",
      version: "1.0.0",
      builtin: false,
      enabled: true,
      status: "active",
      manifest: {
        id: "community.alpha",
        name: "Alpha",
        version: "1.0.0",
        kind: "hybrid",
        api_version: CORE_API_VERSION,
        permissions: ["storage:module", "events:emit", "server:kv"],
        entrypoints: {
          client: { slot: "modal", view_type: "declarative", title: "Alpha" },
          server: { actions: ["ping"] },
        },
      },
      settings: { flag: true },
    };

    const stateB: ModuleState = {
      ...stateA,
      module_id: "community.beta",
      kind: "client",
      manifest: {
        ...stateA.manifest,
        id: "community.beta",
        kind: "client",
        permissions: ["storage:module"],
      },
    };

    const apiA = createScopedCoreAPI(() => stateA, bus, transport, storage);
    const apiB = createScopedCoreAPI(() => stateB, bus, transport, storage);

    // Storage isolation between modules
    apiA.storage.set("token", "secret-alpha");
    expect(apiA.storage.get("token")).toBe("secret-alpha");
    expect(apiB.storage.get("token")).toBeNull();

    // Missing permission fails closed
    expect(() => apiB.subscribe("core.*", () => {})).toThrow(ModulePermissionError);
    await expect(apiB.kvSet("k", 1)).rejects.toThrow(ModulePermissionError);
    await expect(apiB.invokeServerAction("ping")).rejects.toThrow(/Client-only/);

    // Topic prefix isolation
    await expect(apiA.emit("core.spoof", {})).rejects.toThrow(ModulePermissionError);
    await apiA.emit("mod.community.alpha.ready", { ok: true });
    expect(transport.emitEvent).toHaveBeenCalledWith(
      "community.alpha",
      "mod.community.alpha.ready",
      { ok: true },
      expect.objectContaining({ eventId: expect.any(String) }),
    );

    // Disabling module immediately blocks API calls
    stateA = { ...stateA, enabled: false, status: "disabled" };
    await expect(apiA.invokeServerAction("ping")).rejects.toThrow(/not active/);
  });
});

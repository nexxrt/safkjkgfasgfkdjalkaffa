"use client";

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  BUILTIN_MODULE_IDS,
  CORE_API_VERSION,
  ModulePermissionError,
  type ClientModuleAdapter,
  type ModuleEvent,
  type ModuleKVEntry,
  type ModuleManifest,
  type ModulePermission,
  type ModuleState,
  type ScopedCoreAPI,
  type ScopedModuleStorage,
} from "./contracts";
import { ModuleEventBus } from "./event-bus";

const STORAGE_PREFIX = "hc_mod_";

function safeStorageKey(moduleId: string, key: string): string {
  return `${STORAGE_PREFIX}${moduleId}__${key}`;
}

export function createIsolatedStorage(
  moduleId: string,
  hasPermission: (p: ModulePermission) => boolean,
  backing?: Pick<Storage, "getItem" | "setItem" | "removeItem" | "length" | "key">,
): ScopedModuleStorage {
  const store = backing ?? (typeof window !== "undefined" ? window.localStorage : undefined);
  const ensure = () => {
    if (!hasPermission("storage:module")) {
      throw new ModulePermissionError(moduleId, "storage:module");
    }
  };
  return {
    get<T = unknown>(key: string): T | null {
      ensure();
      if (!store) return null;
      try {
        const raw = store.getItem(safeStorageKey(moduleId, key));
        return raw == null ? null : (JSON.parse(raw) as T);
      } catch {
        return null;
      }
    },
    set(key: string, value: unknown): void {
      ensure();
      if (!store) return;
      store.setItem(safeStorageKey(moduleId, key), JSON.stringify(value));
    },
    remove(key: string): void {
      ensure();
      if (!store) return;
      store.removeItem(safeStorageKey(moduleId, key));
    },
    clear(): void {
      ensure();
      if (!store) return;
      const prefix = `${STORAGE_PREFIX}${moduleId}__`;
      const keysToRemove: string[] = [];
      for (let i = 0; i < store.length; i++) {
        const k = store.key(i);
        if (k && k.startsWith(prefix)) keysToRemove.push(k);
      }
      for (const k of keysToRemove) store.removeItem(k);
    },
  };
}

export interface CoreAPITransport {
  invokeAction(moduleId: string, action: string, payload?: Record<string, unknown>): Promise<Record<string, unknown>>;
  emitEvent(moduleId: string, topic: string, payload: Record<string, unknown>): Promise<void>;
  kvGet(moduleId: string, key: string, scope?: "global" | "me"): Promise<ModuleKVEntry | null>;
  kvSet(moduleId: string, key: string, value: unknown, scope?: "global" | "me"): Promise<ModuleKVEntry>;
  kvDelete(moduleId: string, key: string, scope?: "global" | "me"): Promise<void>;
}

export function createScopedCoreAPI(
  getState: () => ModuleState | undefined,
  bus: ModuleEventBus,
  transport: CoreAPITransport,
  storageBacking?: Pick<Storage, "getItem" | "setItem" | "removeItem" | "length" | "key">,
): ScopedCoreAPI {
  const initial = getState();
  const moduleId = initial?.module_id ?? "unknown";

  const ensureActive = (): ModuleState => {
    const cur = getState();
    if (!cur || !cur.enabled || cur.status !== "active") {
      throw new Error(`Module "${moduleId}" is not active`);
    }
    return cur;
  };

  const hasPermission = (permission: ModulePermission): boolean => {
    const cur = getState();
    if (!cur || !cur.enabled || cur.status !== "active") return false;
    return Boolean(cur.manifest.permissions?.includes(permission));
  };

  const requirePerm = (permission: ModulePermission): ModuleState => {
    const cur = ensureActive();
    if (!cur.manifest.permissions?.includes(permission)) {
      throw new ModulePermissionError(moduleId, permission);
    }
    return cur;
  };

  return {
    moduleId,
    version: initial?.version ?? "0.0.0",
    apiVersion: CORE_API_VERSION,
    hasPermission,
    getSettings: () => ({ ...(getState()?.settings ?? {}) }),
    subscribe(pattern, handler) {
      requirePerm("events:subscribe");
      return bus.subscribe(moduleId, pattern, handler);
    },
    async emit(topic, payload) {
      requirePerm("events:emit");
      const prefix = `mod.${moduleId}.`;
      if (!topic.startsWith(prefix)) {
        throw new ModulePermissionError(
          moduleId,
          "events:emit",
          `Module "${moduleId}" may only emit topics starting with "${prefix}"`,
        );
      }
      bus.publish({
        topic,
        sourceModule: moduleId,
        timestamp: Math.floor(Date.now() / 1000),
        payload,
      });
      await transport.emitEvent(moduleId, topic, payload);
    },
    storage: createIsolatedStorage(moduleId, hasPermission, storageBacking),
    async invokeServerAction(action, payload = {}) {
      const cur = ensureActive();
      if (cur.kind === "client") {
        throw new Error(`Client-only module "${moduleId}" cannot invoke server actions`);
      }
      return transport.invokeAction(moduleId, action, payload);
    },
    async kvGet(key, scope = "global") {
      requirePerm("server:kv");
      return transport.kvGet(moduleId, key, scope);
    },
    async kvSet(key, value, scope = "global") {
      requirePerm("server:kv");
      return transport.kvSet(moduleId, key, value, scope);
    },
    async kvDelete(key, scope = "global") {
      requirePerm("server:kv");
      return transport.kvDelete(moduleId, key, scope);
    },
  };
}

export interface UseModulesParams {
  token: string | null;
  apiFetch: (path: string, opts?: RequestInit, tok?: string) => Promise<Record<string, unknown>>;
  adapters?: ClientModuleAdapter[];
}

export function useModules({ token, apiFetch, adapters = [] }: UseModulesParams) {
  const [modules, setModules] = useState<ModuleState[]>([]);
  const [loading, setLoading] = useState(false);
  const [moduleErrors, setModuleErrors] = useState<Record<string, string>>({});

  const modulesRef = useRef<ModuleState[]>(modules);
  modulesRef.current = modules;
  const activeAdaptersRef = useRef<Set<string>>(new Set());

  const bus = useMemo(
    () =>
      new ModuleEventBus((modId, topic, err) => {
        const msg = err instanceof Error ? err.message : String(err);
        setModuleErrors((prev) => ({ ...prev, [modId]: `${topic}: ${msg}` }));
      }),
    [],
  );

  const transport = useMemo<CoreAPITransport>(
    () => ({
      async invokeAction(moduleId, action, payload = {}) {
        const res = await apiFetch(
          `/api/modules/${encodeURIComponent(moduleId)}/actions/${encodeURIComponent(action)}`,
          { method: "POST", body: JSON.stringify({ payload }) },
        );
        return (res.result as Record<string, unknown>) ?? res;
      },
      async emitEvent(moduleId, topic, payload) {
        await apiFetch(`/api/modules/${encodeURIComponent(moduleId)}/events`, {
          method: "POST",
          body: JSON.stringify({ topic, payload }),
        });
      },
      async kvGet(moduleId, key, scope = "global") {
        try {
          const res = await apiFetch(
            `/api/modules/${encodeURIComponent(moduleId)}/kv/${encodeURIComponent(key)}?scope=${encodeURIComponent(scope)}`,
          );
          return (res.entry as ModuleKVEntry) ?? null;
        } catch {
          return null;
        }
      },
      async kvSet(moduleId, key, value, scope = "global") {
        const res = await apiFetch(
          `/api/modules/${encodeURIComponent(moduleId)}/kv/${encodeURIComponent(key)}?scope=${encodeURIComponent(scope)}`,
          { method: "PUT", body: JSON.stringify({ value }) },
        );
        return res.entry as ModuleKVEntry;
      },
      async kvDelete(moduleId, key, scope = "global") {
        await apiFetch(
          `/api/modules/${encodeURIComponent(moduleId)}/kv/${encodeURIComponent(key)}?scope=${encodeURIComponent(scope)}`,
          { method: "DELETE" },
        );
      },
    }),
    [apiFetch],
  );

  const refreshModules = useCallback(
    async (tok?: string) => {
      const authTok = tok ?? token;
      if (!authTok) return;
      setLoading(true);
      try {
        const res = await apiFetch("/api/modules", undefined, authTok);
        const list = Array.isArray(res.modules) ? (res.modules as ModuleState[]) : [];
        setModules(list);
      } catch {
        // Keep last known list if offline
      } finally {
        setLoading(false);
      }
    },
    [apiFetch, token],
  );

  useEffect(() => {
    if (!token) {
      setModules([]);
      activeAdaptersRef.current.clear();
      return;
    }
    void refreshModules(token);
  }, [token, refreshModules]);

  // Synchronize client module adapters whenever module states change.
  useEffect(() => {
    const byId = new Map(modules.map((m) => [m.module_id, m]));
    for (const adapter of adapters) {
      const state = byId.get(adapter.id);
      const shouldBeActive = Boolean(state && state.enabled && state.status === "active");
      const isActive = activeAdaptersRef.current.has(adapter.id);
      if (shouldBeActive && !isActive) {
        activeAdaptersRef.current.add(adapter.id);
        const api = createScopedCoreAPI(
          () => modulesRef.current.find((m) => m.module_id === adapter.id),
          bus,
          transport,
        );
        Promise.resolve(adapter.onActivate?.(api)).catch((err) => {
          setModuleErrors((prev) => ({
            ...prev,
            [adapter.id]: err instanceof Error ? err.message : String(err),
          }));
        });
      } else if (!shouldBeActive && isActive) {
        activeAdaptersRef.current.delete(adapter.id);
        bus.unsubscribeModule(adapter.id);
        Promise.resolve(adapter.onDeactivate?.()).catch(() => {});
      } else if (shouldBeActive && state) {
        try {
          adapter.onSettingsChange?.(state.settings || {});
        } catch {}
      }
    }
  }, [modules, adapters, bus, transport]);

  const isModuleEnabled = useCallback(
    (moduleId: string): boolean => {
      const m = modules.find((item) => item.module_id === moduleId);
      if (!m) {
        // Built-ins default to enabled before the initial /api/modules fetch resolves.
        return Object.values(BUILTIN_MODULE_IDS).includes(moduleId as (typeof BUILTIN_MODULE_IDS)[keyof typeof BUILTIN_MODULE_IDS]);
      }
      return m.enabled && m.status === "active";
    },
    [modules],
  );

  const installModule = useCallback(
    async (manifest: ModuleManifest) => {
      const res = await apiFetch("/api/modules", {
        method: "POST",
        body: JSON.stringify({ manifest }),
      });
      await refreshModules();
      return res.module as ModuleState;
    },
    [apiFetch, refreshModules],
  );

  const updateModule = useCallback(
    async (moduleId: string, manifest: ModuleManifest) => {
      const res = await apiFetch(`/api/modules/${encodeURIComponent(moduleId)}`, {
        method: "PUT",
        body: JSON.stringify({ manifest }),
      });
      await refreshModules();
      return res.module as ModuleState;
    },
    [apiFetch, refreshModules],
  );

  const setModuleEnabled = useCallback(
    async (moduleId: string, enabled: boolean) => {
      const res = await apiFetch(`/api/modules/${encodeURIComponent(moduleId)}/state`, {
        method: "PATCH",
        body: JSON.stringify({ enabled }),
      });
      await refreshModules();
      return res.module as ModuleState;
    },
    [apiFetch, refreshModules],
  );

  const updateModuleSettings = useCallback(
    async (moduleId: string, settings: Record<string, unknown>) => {
      const res = await apiFetch(`/api/modules/${encodeURIComponent(moduleId)}/settings`, {
        method: "PUT",
        body: JSON.stringify({ settings }),
      });
      await refreshModules();
      return res.module as ModuleState;
    },
    [apiFetch, refreshModules],
  );

  const uninstallModule = useCallback(
    async (moduleId: string) => {
      const existing = modulesRef.current.find((m) => m.module_id === moduleId);
      if (existing?.builtin) {
        throw new Error("Встроенные модули нельзя удалить — их можно только отключить");
      }
      await apiFetch(`/api/modules/${encodeURIComponent(moduleId)}`, { method: "DELETE" });
      bus.unsubscribeModule(moduleId);
      try {
        const prefix = `${STORAGE_PREFIX}${moduleId}__`;
        const toDel: string[] = [];
        for (let i = 0; i < localStorage.length; i++) {
          const k = localStorage.key(i);
          if (k && k.startsWith(prefix)) toDel.push(k);
        }
        for (const k of toDel) localStorage.removeItem(k);
      } catch {}
      await refreshModules();
    },
    [apiFetch, bus, refreshModules],
  );

  const handleModuleWsEvent = useCallback(
    (eventType: string, payload: Record<string, unknown>) => {
      if (eventType === "module.updated") {
        void refreshModules();
        bus.publish({
          topic: "core.module.updated",
          sourceModule: "core",
          timestamp: Math.floor(Date.now() / 1000),
          payload,
        });
      } else if (eventType === "module.event") {
        bus.publish({
          topic: String(payload.topic || "mod.unknown"),
          sourceModule: String(payload.module_id || "unknown"),
          actorUserId: typeof payload.actor_user_id === "string" ? payload.actor_user_id : undefined,
          timestamp: Number(payload.timestamp || Math.floor(Date.now() / 1000)),
          payload: (payload.payload as Record<string, unknown>) || {},
        });
      }
    },
    [bus, refreshModules],
  );

  const getScopedAPI = useCallback(
    (moduleId: string) =>
      createScopedCoreAPI(
        () => modulesRef.current.find((m) => m.module_id === moduleId),
        bus,
        transport,
      ),
    [bus, transport],
  );

  return {
    modules,
    loading,
    moduleErrors,
    bus,
    refreshModules,
    isModuleEnabled,
    installModule,
    updateModule,
    setModuleEnabled,
    updateModuleSettings,
    uninstallModule,
    handleModuleWsEvent,
    invokeModuleAction: transport.invokeAction,
    getScopedAPI,
  };
}

export { BUILTIN_MODULE_IDS };
export type { ModuleManifest, ModuleState, ModuleEvent, ModuleKVEntry, ScopedCoreAPI };

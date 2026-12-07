"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import {
  BUILTIN_MODULE_IDS,
  CORE_API_VERSION,
  ModulePermissionError,
  type AdapterLifecycleState,
  type ClientModuleAdapter,
  type EmitEventAck,
  type EmitEventOptions,
  type ModuleAvailability,
  type ModuleContributionContext,
  type ModuleContributions,
  type ModuleEvent,
  type ModuleKVEntry,
  type ModuleManifest,
  type ModulePermission,
  type ModuleRegistryState,
  type ModuleState,
  type ScopedCoreAPI,
  type ScopedModuleStorage,
} from "./contracts";
import { ModuleEventBus } from "./event-bus";
import {
  buildLocalDefaultSettings,
  MAX_LOCAL_CLIENT_PLUGINS,
  validateClientPluginManifest,
} from "./validate-manifest";

/**
 * Length-prefixed storage namespace format (HC-32).
 * Prevents any key-collision between modules (e.g. "community.foo" + "bar__x" vs "community.foo__bar" + "x").
 * Note: This provides collision-free namespace hygiene within the shared browser origin localStorage;
 * it is NOT a cryptographic or OS/iframe security sandbox against arbitrary same-origin JS.
 */
const STORAGE_PREFIX_V2 = "hc_mod_v2:";
const LEGACY_STORAGE_PREFIX = "hc_mod_";
const CLIENT_DISABLED_MODULES_PREF = "hc_client_disabled_modules_v1";
const LOCAL_CLIENT_PLUGINS_PREFIX = "hc_local_client_plugins_v1:";
const MAX_DEDUPED_EVENT_IDS = 512;

function localPluginsKey(userId: string): string {
  return `${LOCAL_CLIENT_PLUGINS_PREFIX}${userId || "anon"}`;
}

function readLocalClientPlugins(userId: string | null): ModuleState[] {
  if (typeof window === "undefined" || !userId) return [];
  try {
    const raw = window.localStorage.getItem(localPluginsKey(userId));
    if (!raw) return [];
    const parsed = JSON.parse(raw);
    if (!Array.isArray(parsed)) return [];
    const out: ModuleState[] = [];
    const seen = new Set<string>();
    for (const item of parsed) {
      if (!item || typeof item !== "object") continue;
      try {
        const cleanManifest = validateClientPluginManifest((item as ModuleState).manifest);
        if (seen.has(cleanManifest.id)) continue;
        seen.add(cleanManifest.id);
        const rec = item as ModuleState;
        out.push({
          module_id: cleanManifest.id,
          kind: "client",
          version: cleanManifest.version,
          builtin: false,
          enabled: rec.enabled !== false,
          status: rec.enabled === false ? "disabled" : "active",
          install_scope: "local",
          manifest: cleanManifest,
          settings: buildLocalDefaultSettings(cleanManifest.settings_schema, rec.settings),
          installed_by: rec.installed_by || userId,
          installed_at: Number(rec.installed_at || Math.floor(Date.now() / 1000)),
          updated_at: Number(rec.updated_at || Math.floor(Date.now() / 1000)),
        });
      } catch {
        // Ignore malformed local plugin entries rather than breaking Core
      }
      if (out.length >= MAX_LOCAL_CLIENT_PLUGINS) break;
    }
    return out;
  } catch {
    return [];
  }
}

function writeLocalClientPlugins(userId: string | null, list: ModuleState[]): void {
  if (typeof window === "undefined" || !userId) return;
  try {
    window.localStorage.setItem(localPluginsKey(userId), JSON.stringify(list));
  } catch {}
}

function readClientDisabledModules(): Set<string> {
  if (typeof window === "undefined") return new Set();
  try {
    const raw = window.localStorage.getItem(CLIENT_DISABLED_MODULES_PREF);
    if (!raw) return new Set();
    const parsed = JSON.parse(raw);
    if (Array.isArray(parsed)) {
      return new Set(parsed.filter((v): v is string => typeof v === "string" && v.length > 0));
    }
  } catch {}
  return new Set();
}

function writeClientDisabledModules(ids: Set<string>): void {
  if (typeof window === "undefined") return;
  try {
    window.localStorage.setItem(CLIENT_DISABLED_MODULES_PREF, JSON.stringify(Array.from(ids)));
  } catch {}
}

export function moduleStoragePrefix(moduleId: string): string {
  return `${STORAGE_PREFIX_V2}${moduleId.length}:${moduleId}:`;
}

export function safeModuleStorageKey(moduleId: string, key: string): string {
  return `${moduleStoragePrefix(moduleId)}${key}`;
}

export function generateModuleEventId(): string {
  try {
    if (typeof crypto !== "undefined" && typeof crypto.randomUUID === "function") {
      return crypto.randomUUID();
    }
  } catch {
    // fallback below
  }
  return `evt-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 10)}`;
}

/**
 * Bounded FIFO set used to deduplicate acknowledged module events against WS echoes (ARCH-08).
 */
export class BoundedEventDeduper {
  private readonly maxSize: number;
  private readonly seen = new Set<string>();

  constructor(maxSize = MAX_DEDUPED_EVENT_IDS) {
    this.maxSize = maxSize;
  }

  has(eventId: string): boolean {
    return this.seen.has(eventId);
  }

  mark(eventId: string): boolean {
    if (!eventId) return false;
    if (this.seen.has(eventId)) return false;
    this.seen.add(eventId);
    if (this.seen.size > this.maxSize) {
      const oldest = this.seen.values().next().value;
      if (oldest !== undefined) this.seen.delete(oldest);
    }
    return true;
  }

  clear(): void {
    this.seen.clear();
  }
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
        const raw = store.getItem(safeModuleStorageKey(moduleId, key));
        return raw == null ? null : (JSON.parse(raw) as T);
      } catch {
        return null;
      }
    },
    set(key: string, value: unknown): void {
      ensure();
      if (!store) return;
      store.setItem(safeModuleStorageKey(moduleId, key), JSON.stringify(value));
    },
    remove(key: string): void {
      ensure();
      if (!store) return;
      store.removeItem(safeModuleStorageKey(moduleId, key));
    },
    clear(): void {
      ensure();
      if (!store) return;
      const prefix = moduleStoragePrefix(moduleId);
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
  emitEvent(
    moduleId: string,
    topic: string,
    payload: Record<string, unknown>,
    opts?: EmitEventOptions,
  ): Promise<EmitEventAck | void>;
  kvGet(moduleId: string, key: string, scope?: "global" | "me"): Promise<ModuleKVEntry | null>;
  kvSet(moduleId: string, key: string, value: unknown, scope?: "global" | "me"): Promise<ModuleKVEntry>;
  kvDelete(moduleId: string, key: string, scope?: "global" | "me"): Promise<void>;
}

export function createScopedCoreAPI(
  getState: () => ModuleState | undefined,
  bus: ModuleEventBus,
  transport: CoreAPITransport,
  storageBacking?: Pick<Storage, "getItem" | "setItem" | "removeItem" | "length" | "key">,
  deduper: BoundedEventDeduper = new BoundedEventDeduper(),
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
    async emit(topic, payload, opts) {
      requirePerm("events:emit");
      const prefix = `mod.${moduleId}.`;
      if (!topic.startsWith(prefix)) {
        throw new ModulePermissionError(
          moduleId,
          "events:emit",
          `Module "${moduleId}" may only emit topics starting with "${prefix}"`,
        );
      }
      // ARCH-08: Server-ack-first! Never publish locally before server authorizes & accepts the event.
      const correlationId = opts?.eventId || generateModuleEventId();
      const ack = await transport.emitEvent(moduleId, topic, payload, {
        ...opts,
        eventId: correlationId,
      });
      const finalEventId = (ack && typeof ack.eventId === "string" && ack.eventId) || correlationId;
      const timestamp = (ack && typeof ack.timestamp === "number" && ack.timestamp) || Math.floor(Date.now() / 1000);
      // Deliver locally once ONLY if WS echo has not already delivered finalEventId.
      if (deduper.mark(finalEventId)) {
        bus.publish({
          eventId: finalEventId,
          topic,
          sourceModule: moduleId,
          audience: opts?.audience?.scope || "self",
          channelId: opts?.audience?.channel_id,
          timestamp,
          payload,
        });
      }
      return { eventId: finalEventId, timestamp };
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

export interface ModuleRuntimeSnapshot {
  modules: ModuleState[];
  localDisabledIds: string[];
  registryState: ModuleRegistryState;
  registryError: string | null;
  loading: boolean;
  moduleErrors: Record<string, string>;
  adapterStates: Record<string, AdapterLifecycleState>;
}

type ApiFetchFn = (path: string, opts?: RequestInit, tok?: string) => Promise<Record<string, unknown>>;

/**
 * Pure, framework-independent client module runtime controller owning:
 * - HC-37 tri-state fail-closed registry state ("idle" | "loading" | "ready" | "error")
 * - HC-38 explicit per-adapter lifecycle state machine with serialized transition queues, rollback, and cleanup
 * - ARCH-08 server-ack-first EventBus + bounded WS echo deduplication
 */
export class ModuleRuntimeController {
  readonly bus: ModuleEventBus;
  readonly transport: CoreAPITransport;
  readonly deduper = new BoundedEventDeduper();

  private apiFetch: ApiFetchFn;
  private adapters: ClientModuleAdapter[];
  private token: string | null = null;
  private userId: string | null = null;
  private disposed = false;

  private serverModules: ModuleState[] = [];
  private localModules: ModuleState[] = [];
  private modules: ModuleState[] = [];
  private localDisabledIds: Set<string> = readClientDisabledModules();
  private registryState: ModuleRegistryState = "idle";
  private registryError: string | null = null;
  private loading = false;
  private moduleErrors: Record<string, string> = {};
  private lifecycle = new Map<string, AdapterLifecycleState>();
  private desiredActive = new Map<string, boolean>();
  private queues = new Map<string, Promise<void>>();
  private listeners = new Set<() => void>();

  constructor(apiFetch: ApiFetchFn, adapters: ClientModuleAdapter[] = []) {
    this.apiFetch = apiFetch;
    this.adapters = adapters;
    this.bus = new ModuleEventBus((modId, topic, err) => {
      const msg = err instanceof Error ? err.message : String(err);
      this.setModuleError(modId, `${topic}: ${msg}`);
    });
    this.transport = {
      invokeAction: async (moduleId, action, payload = {}) => {
        const res = await this.apiFetch(
          `/api/modules/${encodeURIComponent(moduleId)}/actions/${encodeURIComponent(action)}`,
          { method: "POST", body: JSON.stringify({ payload }) },
        );
        return (res.result as Record<string, unknown>) ?? res;
      },
      emitEvent: async (moduleId, topic, payload, opts) => {
        const res = await this.apiFetch(`/api/modules/${encodeURIComponent(moduleId)}/events`, {
          method: "POST",
          body: JSON.stringify({
            event_id: opts?.eventId,
            topic,
            payload,
            audience: opts?.audience,
          }),
        });
        const eventId =
          typeof res.event_id === "string"
            ? res.event_id
            : typeof (res.event as { event_id?: unknown } | undefined)?.event_id === "string"
              ? String((res.event as { event_id: string }).event_id)
              : opts?.eventId || generateModuleEventId();
        const ts = (res.event as { timestamp?: unknown } | undefined)?.timestamp;
        return {
          eventId,
          timestamp: typeof ts === "number" ? ts : Math.floor(Date.now() / 1000),
        };
      },
      kvGet: async (moduleId, key, scope = "global") => {
        try {
          const res = await this.apiFetch(
            `/api/modules/${encodeURIComponent(moduleId)}/kv/${encodeURIComponent(key)}?scope=${encodeURIComponent(scope)}`,
          );
          return (res.entry as ModuleKVEntry) ?? null;
        } catch {
          return null;
        }
      },
      kvSet: async (moduleId, key, value, scope = "global") => {
        const res = await this.apiFetch(
          `/api/modules/${encodeURIComponent(moduleId)}/kv/${encodeURIComponent(key)}?scope=${encodeURIComponent(scope)}`,
          { method: "PUT", body: JSON.stringify({ value }) },
        );
        return res.entry as ModuleKVEntry;
      },
      kvDelete: async (moduleId, key, scope = "global") => {
        await this.apiFetch(
          `/api/modules/${encodeURIComponent(moduleId)}/kv/${encodeURIComponent(key)}?scope=${encodeURIComponent(scope)}`,
          { method: "DELETE" },
        );
      },
    };
  }

  setApiFetch(apiFetch: ApiFetchFn): void {
    this.apiFetch = apiFetch;
  }

  private recomputeModules(): void {
    const serverTagged = this.serverModules.map((m) => ({
      ...m,
      install_scope: "server" as const,
    }));
    const serverIds = new Set(serverTagged.map((m) => m.module_id));
    const localFiltered = this.localModules
      .filter((m) => !serverIds.has(m.module_id))
      .map((m) => ({ ...m, install_scope: "local" as const }));
    this.modules = [...serverTagged, ...localFiltered];
  }

  setUserId(nextUserId: string | null): void {
    if (this.userId === nextUserId) return;
    this.userId = nextUserId;
    this.localModules = readLocalClientPlugins(nextUserId);
    this.recomputeModules();
    this.notify();
    void this.syncAdapters();
  }

  setAdapters(adapters: ClientModuleAdapter[]): void {
    this.adapters = adapters;
    void this.syncAdapters();
  }

  subscribe(listener: () => void): () => void {
    this.listeners.add(listener);
    return () => this.listeners.delete(listener);
  }

  private notify(): void {
    if (this.disposed) return;
    for (const fn of this.listeners) fn();
  }

  getSnapshot(): ModuleRuntimeSnapshot {
    const adapterStates: Record<string, AdapterLifecycleState> = {};
    for (const [k, v] of this.lifecycle.entries()) adapterStates[k] = v;
    return {
      modules: this.modules,
      localDisabledIds: Array.from(this.localDisabledIds),
      registryState: this.registryState,
      registryError: this.registryError,
      loading: this.loading,
      moduleErrors: { ...this.moduleErrors },
      adapterStates,
    };
  }

  isModuleLocallyDisabled(moduleId: string): boolean {
    return this.localDisabledIds.has(moduleId);
  }

  setModuleLocallyDisabled(moduleId: string, disabled: boolean): void {
    const next = new Set(this.localDisabledIds);
    if (disabled) next.add(moduleId);
    else next.delete(moduleId);
    this.localDisabledIds = next;
    writeClientDisabledModules(next);
    this.notify();
    void this.syncAdapters();
  }

  private setAdapterState(id: string, next: AdapterLifecycleState): void {
    if (this.lifecycle.get(id) === next) return;
    this.lifecycle.set(id, next);
    this.notify();
  }

  private setModuleError(id: string, msg: string | null): void {
    if (msg == null) {
      if (!(id in this.moduleErrors)) return;
      const copy = { ...this.moduleErrors };
      delete copy[id];
      this.moduleErrors = copy;
    } else {
      this.moduleErrors = { ...this.moduleErrors, [id]: msg };
    }
    this.notify();
  }

  private enqueue(id: string, op: () => Promise<void>): Promise<void> {
    const prev = this.queues.get(id) ?? Promise.resolve();
    const next = prev.then(op, op).finally(() => {
      if (this.queues.get(id) === next) this.queues.delete(id);
    });
    this.queues.set(id, next);
    return next;
  }

  private deactivateAdapter(adapter: ClientModuleAdapter): Promise<void> {
    this.desiredActive.set(adapter.id, false);
    return this.enqueue(adapter.id, async () => {
      const cur = this.lifecycle.get(adapter.id) ?? "idle";
      if (cur === "idle" || cur === "deactivating") {
        this.bus.unsubscribeModule(adapter.id);
        return;
      }
      this.setAdapterState(adapter.id, "deactivating");
      this.bus.unsubscribeModule(adapter.id);
      try {
        await Promise.resolve(adapter.onDeactivate?.());
      } catch (err) {
        this.setModuleError(adapter.id, `onDeactivate: ${err instanceof Error ? err.message : String(err)}`);
      } finally {
        this.setAdapterState(adapter.id, "idle");
      }
    });
  }

  async syncAdapters(): Promise<void> {
    const byId = new Map(this.modules.map((m) => [m.module_id, m]));
    const ops: Promise<void>[] = [];

    for (const adapter of this.adapters) {
      const state = byId.get(adapter.id);
      const shouldBeActive = Boolean(
        !this.disposed &&
          this.token &&
          this.registryState === "ready" &&
          state &&
          state.enabled &&
          state.status === "active" &&
          !this.localDisabledIds.has(adapter.id),
      );
      this.desiredActive.set(adapter.id, shouldBeActive);
      const cur = this.lifecycle.get(adapter.id) ?? "idle";

      if (shouldBeActive && (cur === "idle" || cur === "failed")) {
        ops.push(
          this.enqueue(adapter.id, async () => {
            if (this.disposed || !this.desiredActive.get(adapter.id)) return;
            const live = this.lifecycle.get(adapter.id) ?? "idle";
            if (live === "active" || live === "activating") return;
            this.setAdapterState(adapter.id, "activating");
            const api = this.getScopedAPI(adapter.id);
            try {
              await Promise.resolve(adapter.onActivate?.(api));
              if (this.disposed || !this.desiredActive.get(adapter.id)) {
                this.bus.unsubscribeModule(adapter.id);
                try {
                  await Promise.resolve(adapter.onDeactivate?.());
                } catch (deactErr) {
                  this.setModuleError(
                    adapter.id,
                    `onDeactivate: ${deactErr instanceof Error ? deactErr.message : String(deactErr)}`,
                  );
                }
                this.setAdapterState(adapter.id, "idle");
                return;
              }
              this.setModuleError(adapter.id, null);
              this.setAdapterState(adapter.id, "active");
            } catch (err) {
              this.bus.unsubscribeModule(adapter.id);
              this.setAdapterState(adapter.id, "failed");
              this.setModuleError(adapter.id, err instanceof Error ? err.message : String(err));
            }
          }),
        );
      } else if (!shouldBeActive && (cur === "active" || cur === "activating")) {
        ops.push(this.deactivateAdapter(adapter));
      } else if (shouldBeActive && cur === "active" && state) {
        try {
          adapter.onSettingsChange?.(state.settings || {});
        } catch (err) {
          this.setModuleError(adapter.id, `onSettingsChange: ${err instanceof Error ? err.message : String(err)}`);
        }
      }
    }
    await Promise.all(ops);
  }

  async setToken(nextToken: string | null): Promise<void> {
    if (this.token === nextToken) return;
    this.token = nextToken;
    if (!nextToken) {
      this.serverModules = [];
      this.localModules = [];
      this.modules = [];
      this.registryState = "idle";
      this.registryError = null;
      this.deduper.clear();
      this.notify();
      await Promise.all(this.adapters.map((a) => this.deactivateAdapter(a)));
      return;
    }
    await this.refreshModules(nextToken);
  }

  async refreshModules(tok?: string): Promise<void> {
    const authTok = tok ?? this.token;
    if (!authTok || this.disposed) return;
    this.loading = true;
    if (this.registryState !== "ready") {
      this.registryState = "loading";
    }
    this.notify();
    try {
      const res = await this.apiFetch("/api/modules", undefined, authTok);
      if (this.disposed || this.token !== authTok) return;
      const list = Array.isArray(res.modules) ? (res.modules as ModuleState[]) : [];
      this.serverModules = list;
      this.recomputeModules();
      this.registryState = "ready";
      this.registryError = null;
    } catch (err) {
      if (this.disposed || this.token !== authTok) return;
      // HC-37: Fail closed on unavailable/errored registry — never default built-ins to enabled.
      this.serverModules = [];
      this.modules = [];
      this.registryState = "error";
      this.registryError = err instanceof Error ? err.message : "Не удалось загрузить реестр модулей";
    } finally {
      if (!this.disposed) {
        this.loading = false;
        this.notify();
        await this.syncAdapters();
      }
    }
  }

  async dispose(): Promise<void> {
    this.disposed = true;
    await Promise.all(this.adapters.map((a) => this.deactivateAdapter(a)));
    this.listeners.clear();
  }

  // HC-37: Tri-state availability and strictly fail-closed isModuleEnabled
  // Combines authoritative server-side enabled state with per-client local disable preference.
  getModuleAvailability(moduleId: string): ModuleAvailability {
    if (this.registryState === "loading") return "loading";
    if (this.registryState !== "ready") return "unknown";
    const m = this.modules.find((item) => item.module_id === moduleId);
    return m && m.enabled && m.status === "active" && !this.localDisabledIds.has(moduleId) ? "enabled" : "disabled";
  }

  isModuleEnabled(moduleId: string): boolean {
    if (this.registryState !== "ready") return false;
    const m = this.modules.find((item) => item.module_id === moduleId);
    return Boolean(m && m.enabled && m.status === "active" && !this.localDisabledIds.has(moduleId));
  }

  resolveContributions(ctx: ModuleContributionContext): ModuleContributions[] {
    if (this.registryState !== "ready") return [];
    const adapterMap = new Map(this.adapters.map((a) => [a.id, a]));
    const out: ModuleContributions[] = [];
    for (const mod of this.modules) {
      if (!mod.enabled || mod.status !== "active" || this.localDisabledIds.has(mod.module_id)) continue;
      const adapter = adapterMap.get(mod.module_id);
      if (adapter?.getContributions) {
        out.push({ moduleId: mod.module_id, ...adapter.getContributions(mod, ctx) });
      } else if (mod.kind !== "server" && !mod.builtin) {
        const openFn = () => ctx.openCustomModule?.(mod);
        const contrib: ModuleContributions = { moduleId: mod.module_id, open: openFn };
        if (mod.manifest.permissions?.includes("ui:rail")) {
          contrib.rail = {
            moduleId: mod.module_id,
            icon: mod.manifest.icon || "puzzle",
            label: mod.manifest.name,
            viewTitle: mod.manifest.entrypoints.client?.title || mod.manifest.name,
            onOpen: openFn,
          };
        }
        if (mod.manifest.permissions?.includes("ui:command_palette") || mod.manifest.permissions?.includes("ui:rail")) {
          contrib.spotlight = [
            {
              id: `mod:${mod.module_id}`,
              moduleId: mod.module_id,
              title: mod.manifest.name,
              detail: mod.manifest.description || `Модуль (${mod.kind})`,
              icon: mod.manifest.icon || "puzzle",
              keys: `модуль плагин ${mod.module_id} ${mod.manifest.name}`,
              onRun: openFn,
            },
          ];
        }
        out.push(contrib);
      }
    }
    return out;
  }

  getScopedAPI(moduleId: string): ScopedCoreAPI {
    return createScopedCoreAPI(
      () => this.modules.find((m) => m.module_id === moduleId),
      this.bus,
      this.transport,
      undefined,
      this.deduper,
    );
  }

  handleModuleWsEvent(eventType: string, payload: Record<string, unknown>): void {
    if (eventType === "module.updated") {
      void this.refreshModules();
      this.bus.publish({
        topic: "core.module.updated",
        sourceModule: "core",
        timestamp: Math.floor(Date.now() / 1000),
        payload,
      });
    } else if (eventType === "module.event") {
      const eventId = typeof payload.event_id === "string" && payload.event_id ? payload.event_id : undefined;
      if (eventId && !this.deduper.mark(eventId)) {
        return;
      }
      this.bus.publish({
        eventId,
        topic: String(payload.topic || "mod.unknown"),
        sourceModule: String(payload.module_id || "unknown"),
        actorUserId: typeof payload.actor_user_id === "string" ? payload.actor_user_id : undefined,
        audience: typeof payload.audience === "string" ? payload.audience : undefined,
        channelId: typeof payload.channel_id === "string" ? payload.channel_id : undefined,
        timestamp: Number(payload.timestamp || Math.floor(Date.now() / 1000)),
        payload: (payload.payload as Record<string, unknown>) || {},
      });
    }
  }

  async installLocalClientModule(manifest: ModuleManifest): Promise<ModuleState> {
    const clean = validateClientPluginManifest(manifest);
    if (this.localModules.length >= MAX_LOCAL_CLIENT_PLUGINS) {
      throw new Error(`Достигнут лимит локальных плагинов (${MAX_LOCAL_CLIENT_PLUGINS})`);
    }
    if (this.modules.some((m) => m.module_id === clean.id)) {
      throw new Error(`Плагин с ID "${clean.id}" уже установлен`);
    }
    const now = Math.floor(Date.now() / 1000);
    const created: ModuleState = {
      module_id: clean.id,
      kind: "client",
      version: clean.version,
      builtin: false,
      enabled: true,
      status: "active",
      install_scope: "local",
      manifest: clean,
      settings: buildLocalDefaultSettings(clean.settings_schema),
      installed_by: this.userId || "local",
      installed_at: now,
      updated_at: now,
    };
    this.localModules = [...this.localModules, created];
    writeLocalClientPlugins(this.userId, this.localModules);
    this.recomputeModules();
    this.notify();
    await this.syncAdapters();
    return created;
  }

  async installModule(manifest: ModuleManifest): Promise<ModuleState> {
    const res = await this.apiFetch("/api/modules", {
      method: "POST",
      body: JSON.stringify({ manifest }),
    });
    await this.refreshModules();
    return res.module as ModuleState;
  }

  async updateModule(moduleId: string, manifest: ModuleManifest): Promise<ModuleState> {
    const existingLocal = this.localModules.find((m) => m.module_id === moduleId);
    if (existingLocal) {
      const clean = validateClientPluginManifest({ ...manifest, id: manifest.id || moduleId });
      if (clean.id !== moduleId) {
        throw new Error(`ID манифеста "${clean.id}" не совпадает с обновляемым "${moduleId}"`);
      }
      const updated: ModuleState = {
        ...existingLocal,
        version: clean.version,
        manifest: clean,
        settings: buildLocalDefaultSettings(clean.settings_schema, existingLocal.settings),
        updated_at: Math.floor(Date.now() / 1000),
      };
      this.localModules = this.localModules.map((m) => (m.module_id === moduleId ? updated : m));
      writeLocalClientPlugins(this.userId, this.localModules);
      this.recomputeModules();
      this.notify();
      await this.syncAdapters();
      return updated;
    }
    const res = await this.apiFetch(`/api/modules/${encodeURIComponent(moduleId)}`, {
      method: "PUT",
      body: JSON.stringify({ manifest }),
    });
    await this.refreshModules();
    return res.module as ModuleState;
  }

  async setModuleEnabled(moduleId: string, enabled: boolean): Promise<ModuleState> {
    const existingLocal = this.localModules.find((m) => m.module_id === moduleId);
    if (existingLocal) {
      const updated: ModuleState = {
        ...existingLocal,
        enabled,
        status: enabled ? "active" : "disabled",
        updated_at: Math.floor(Date.now() / 1000),
      };
      this.localModules = this.localModules.map((m) => (m.module_id === moduleId ? updated : m));
      writeLocalClientPlugins(this.userId, this.localModules);
      this.recomputeModules();
      this.notify();
      await this.syncAdapters();
      return updated;
    }
    const res = await this.apiFetch(`/api/modules/${encodeURIComponent(moduleId)}/state`, {
      method: "PATCH",
      body: JSON.stringify({ enabled }),
    });
    await this.refreshModules();
    return res.module as ModuleState;
  }

  async updateModuleSettings(moduleId: string, settings: Record<string, unknown>): Promise<ModuleState> {
    const existingLocal = this.localModules.find((m) => m.module_id === moduleId);
    if (existingLocal) {
      const merged = buildLocalDefaultSettings(existingLocal.manifest.settings_schema, {
        ...existingLocal.settings,
        ...settings,
      });
      const updated: ModuleState = {
        ...existingLocal,
        settings: merged,
        updated_at: Math.floor(Date.now() / 1000),
      };
      this.localModules = this.localModules.map((m) => (m.module_id === moduleId ? updated : m));
      writeLocalClientPlugins(this.userId, this.localModules);
      this.recomputeModules();
      this.notify();
      await this.syncAdapters();
      return updated;
    }
    const res = await this.apiFetch(`/api/modules/${encodeURIComponent(moduleId)}/settings`, {
      method: "PUT",
      body: JSON.stringify({ settings }),
    });
    await this.refreshModules();
    return res.module as ModuleState;
  }

  async uninstallModule(moduleId: string): Promise<void> {
    const existingLocal = this.localModules.find((m) => m.module_id === moduleId);
    if (existingLocal) {
      this.localModules = this.localModules.filter((m) => m.module_id !== moduleId);
      writeLocalClientPlugins(this.userId, this.localModules);
      this.bus.unsubscribeModule(moduleId);
      this.clearScopedModuleStorage(moduleId);
      this.recomputeModules();
      this.notify();
      await this.syncAdapters();
      return;
    }
    const existing = this.modules.find((m) => m.module_id === moduleId);
    if (existing?.builtin) {
      throw new Error("Встроенные модули нельзя удалить — их можно только отключить");
    }
    await this.apiFetch(`/api/modules/${encodeURIComponent(moduleId)}`, { method: "DELETE" });
    this.bus.unsubscribeModule(moduleId);
    this.clearScopedModuleStorage(moduleId);
    await this.refreshModules();
  }

  private clearScopedModuleStorage(moduleId: string): void {
    try {
      const prefixV2 = moduleStoragePrefix(moduleId);
      const legacyPrefix = `${LEGACY_STORAGE_PREFIX}${moduleId}__`;
      const toDel: string[] = [];
      for (let i = 0; i < localStorage.length; i++) {
        const k = localStorage.key(i);
        if (k && (k.startsWith(prefixV2) || k.startsWith(legacyPrefix))) toDel.push(k);
      }
      for (const k of toDel) localStorage.removeItem(k);
    } catch {}
  }
}

export interface UseModulesParams {
  token: string | null;
  userId?: string | null;
  apiFetch: ApiFetchFn;
  adapters?: ClientModuleAdapter[];
}

export function useModules({ token, userId = null, apiFetch, adapters = [] }: UseModulesParams) {
  const controllerRef = useRef<ModuleRuntimeController | null>(null);
  if (!controllerRef.current) {
    controllerRef.current = new ModuleRuntimeController(apiFetch, adapters);
  }
  const ctrl = controllerRef.current;
  ctrl.setApiFetch(apiFetch);

  const [snapshot, setSnapshot] = useState<ModuleRuntimeSnapshot>(() => ctrl.getSnapshot());

  useEffect(() => {
    const unsub = ctrl.subscribe(() => setSnapshot(ctrl.getSnapshot()));
    setSnapshot(ctrl.getSnapshot());
    return () => {
      unsub();
    };
  }, [ctrl]);

  useEffect(() => {
    ctrl.setAdapters(adapters);
  }, [ctrl, adapters]);

  useEffect(() => {
    ctrl.setUserId(userId);
  }, [ctrl, userId]);

  useEffect(() => {
    void ctrl.setToken(token);
  }, [ctrl, token]);

  useEffect(() => {
    return () => {
      void ctrl.dispose();
    };
  }, [ctrl]);

  const refreshModules = useCallback((tok?: string) => ctrl.refreshModules(tok), [ctrl]);
  const getModuleAvailability = useCallback(
    (moduleId: string) => ctrl.getModuleAvailability(moduleId),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [ctrl, snapshot.modules, snapshot.registryState, snapshot.localDisabledIds],
  );
  const isModuleEnabled = useCallback(
    (moduleId: string) => ctrl.isModuleEnabled(moduleId),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [ctrl, snapshot.modules, snapshot.registryState, snapshot.localDisabledIds],
  );
  const isModuleLocallyDisabled = useCallback(
    (moduleId: string) => ctrl.isModuleLocallyDisabled(moduleId),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [ctrl, snapshot.localDisabledIds],
  );
  const setModuleLocallyDisabled = useCallback(
    (moduleId: string, disabled: boolean) => ctrl.setModuleLocallyDisabled(moduleId, disabled),
    [ctrl],
  );
  const resolveContributions = useCallback(
    (ctx: ModuleContributionContext) => ctrl.resolveContributions(ctx),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [ctrl, snapshot.modules, snapshot.registryState, snapshot.localDisabledIds],
  );
  const installModule = useCallback((manifest: ModuleManifest) => ctrl.installModule(manifest), [ctrl]);
  const installLocalClientModule = useCallback(
    (manifest: ModuleManifest) => ctrl.installLocalClientModule(manifest),
    [ctrl],
  );
  const updateModule = useCallback(
    (moduleId: string, manifest: ModuleManifest) => ctrl.updateModule(moduleId, manifest),
    [ctrl],
  );
  const setModuleEnabled = useCallback(
    (moduleId: string, enabled: boolean) => ctrl.setModuleEnabled(moduleId, enabled),
    [ctrl],
  );
  const updateModuleSettings = useCallback(
    (moduleId: string, settings: Record<string, unknown>) => ctrl.updateModuleSettings(moduleId, settings),
    [ctrl],
  );
  const uninstallModule = useCallback((moduleId: string) => ctrl.uninstallModule(moduleId), [ctrl]);
  const handleModuleWsEvent = useCallback(
    (eventType: string, payload: Record<string, unknown>) => ctrl.handleModuleWsEvent(eventType, payload),
    [ctrl],
  );
  const getScopedAPI = useCallback((moduleId: string) => ctrl.getScopedAPI(moduleId), [ctrl]);

  return {
    modules: snapshot.modules,
    localDisabledIds: snapshot.localDisabledIds,
    registryState: snapshot.registryState,
    registryError: snapshot.registryError,
    loading: snapshot.loading,
    moduleErrors: snapshot.moduleErrors,
    adapterStates: snapshot.adapterStates,
    bus: ctrl.bus,
    refreshModules,
    getModuleAvailability,
    isModuleEnabled,
    isModuleLocallyDisabled,
    setModuleLocallyDisabled,
    resolveContributions,
    installModule,
    installLocalClientModule,
    updateModule,
    setModuleEnabled,
    updateModuleSettings,
    uninstallModule,
    handleModuleWsEvent,
    invokeModuleAction: ctrl.transport.invokeAction,
    emitModuleEvent: ctrl.transport.emitEvent,
    getScopedAPI,
  };
}

export { BUILTIN_MODULE_IDS };
export type {
  AdapterLifecycleState,
  ClientModuleAdapter,
  ModuleAvailability,
  ModuleContributionContext,
  ModuleContributions,
  ModuleEvent,
  ModuleKVEntry,
  ModuleManifest,
  ModuleRegistryState,
  ModuleState,
  ScopedCoreAPI,
};

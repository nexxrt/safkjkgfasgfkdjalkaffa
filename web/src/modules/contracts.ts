import type { ReactNode } from "react";
import type { WidgetPackageInstallation } from "./widget-package-installation";
import type { UnifiedSettingsTab } from "@/lib/app-types";

export const CORE_API_VERSION = "2.0";

export const BUILTIN_MODULE_IDS = {
  WHITEBOARD: "builtin.whiteboard",
  KANBAN: "builtin.kanban",
  MCP: "builtin.mcp",
  /** Official removable Soundpad plugin ID (migrated from legacy builtin.soundpad in v2.3.0). */
  SOUNDPAD: "plugin.soundpad",
  TAMAGOTCHI: "builtin.tamagotchi",
} as const;

export const PLUGIN_MODULE_IDS = {
  SOUNDPAD: "plugin.soundpad",
} as const;

export const SOUNDPAD_PLUGIN_MANIFEST: ModuleManifest = {
  id: PLUGIN_MODULE_IDS.SOUNDPAD,
  name: "Soundpad (Звуки)",
  version: "2.0.0",
  description: "Общие звуковые эффекты и загружаемые аудио-сэмплы для комнаты и звонков.",
  kind: "hybrid",
  builtin: false,
  api_version: CORE_API_VERSION,
  min_core_version: "2.0.0",
  author: "HyperCord",
  icon: "music",
  category: "collaboration",
  permissions: [
    "events:subscribe",
    "events:emit",
    "files:read",
    "files:write",
    "ui:rail",
    "ui:command_palette",
    "server:routes",
    "server:ws",
    "storage:module",
  ],
  entrypoints: {
    client: {
      slot: "modal",
      view_type: "builtin",
      builtin_view: "soundpad",
      title: "Soundpad",
    },
    server: {
      routes: ["/api/soundpad", "/api/soundpad/{id}"],
      ws_events: ["soundpad.trigger"],
      actions: ["status", "sounds.list"],
    },
  },
  settings_schema: [
    {
      key: "allow_custom_uploads",
      type: "boolean",
      label: "Разрешить загрузку пользовательских звуков",
      default: true,
    },
  ],
};

export type BuiltinModuleID = (typeof BUILTIN_MODULE_IDS)[keyof typeof BUILTIN_MODULE_IDS];

export type ModuleKind = "client" | "server" | "hybrid";

export type ModuleRegistryState = "idle" | "loading" | "ready" | "error";

export type ModuleAvailability = "unknown" | "loading" | "enabled" | "disabled";

export type AdapterLifecycleState = "idle" | "activating" | "active" | "failed" | "deactivating";

export type ModulePermission =
  | "events:subscribe"
  | "events:emit"
  | "channels:read"
  | "channels:write"
  | "messages:read"
  | "messages:write"
  | "voice:read"
  | "files:read"
  | "files:write"
  | "ui:rail"
  | "ui:command_palette"
  | "ui:message_action"
  | "ui:settings_tab"
  | "storage:module"
  | "server:kv"
  | "server:routes"
  | "server:ws"
  | "server:webhook"
  | "mcp:tools"
  | "telemetry:read";

export interface ModuleDependency {
  id: string;
  version_range?: string;
  optional?: boolean;
}

export interface ModuleSettingField {
  key: string;
  type: "string" | "boolean" | "number" | "select";
  label: string;
  description?: string;
  default?: unknown;
  options?: string[];
  min?: number;
  max?: number;
  secret?: boolean;
}

export interface ClientAction {
  id: string;
  label: string;
  server_action?: string;
  event_topic?: string;
  input_label?: string;
}

export interface ClientEntrypoint {
  slot?: "rail" | "modal" | "panel" | "widget" | "settings_tab" | "background";
  view_type?: "builtin" | "declarative";
  builtin_view?: string;
  title?: string;
  subtitle?: string;
  declarative_markdown?: string;
  actions?: ClientAction[];
}

export interface ServerEntrypoint {
  routes?: string[];
  ws_events?: string[];
  actions?: string[];
  webhook_url?: string;
  kv_namespaces?: string[];
  allow_member_emit?: boolean;
}

export interface ModuleEntrypoints {
  client?: ClientEntrypoint;
  server?: ServerEntrypoint;
}

export interface ModuleManifest {
  id: string;
  name: string;
  version: string;
  description?: string;
  kind: ModuleKind;
  builtin?: boolean;
  api_version: string;
  min_core_version?: string;
  author?: string;
  icon?: string;
  category?: string;
  permissions?: ModulePermission[];
  dependencies?: ModuleDependency[];
  entrypoints: ModuleEntrypoints;
  settings_schema?: ModuleSettingField[];
}

export interface ModuleState {
  module_id: string;
  kind: ModuleKind;
  version: string;
  builtin: boolean;
  enabled: boolean;
  status: "active" | "disabled" | "error";
  /** "server" for backend-installed modules (default), "local" for per-user browser/desktop client plugins. */
  install_scope?: "server" | "local";
  last_error?: string;
  manifest: ModuleManifest;
  settings: Record<string, unknown>;
  secret_keys?: string[];
  /** Experimental signed local data-only widget installation. */
  widget_package?: WidgetPackageInstallation;
  installed_by?: string;
  installed_at?: number;
  updated_at?: number;
}

export interface ModuleKVEntry {
  module_id: string;
  scope: string;
  key: string;
  value: unknown;
  updated_by?: string;
  updated_at?: number;
}

export interface ModuleEventAudience {
  scope: "self" | "admins" | "channel" | "room" | "server_only";
  channel_id?: string;
}

export interface ModuleEvent {
  eventId?: string;
  topic: string;
  sourceModule: string;
  actorUserId?: string;
  audience?: string;
  channelId?: string;
  timestamp: number;
  payload: Record<string, unknown>;
}

export interface EmitEventOptions {
  eventId?: string;
  audience?: ModuleEventAudience;
}

export interface EmitEventAck {
  eventId: string;
  timestamp?: number;
}

export class ModulePermissionError extends Error {
  readonly moduleId: string;
  readonly permission: ModulePermission;

  constructor(moduleId: string, permission: ModulePermission, reason?: string) {
    super(reason || `Module "${moduleId}" lacks required permission "${permission}"`);
    this.name = "ModulePermissionError";
    this.moduleId = moduleId;
    this.permission = permission;
  }
}

export interface ScopedModuleStorage {
  get<T = unknown>(key: string): T | null;
  set(key: string, value: unknown): void;
  remove(key: string): void;
  clear(): void;
}

export interface ScopedCoreAPI {
  readonly moduleId: string;
  readonly version: string;
  readonly apiVersion: string;
  hasPermission(permission: ModulePermission): boolean;
  getSettings(): Record<string, unknown>;
  subscribe(pattern: string, handler: (event: ModuleEvent) => void): () => void;
  emit(topic: string, payload: Record<string, unknown>, opts?: EmitEventOptions): Promise<EmitEventAck>;
  storage: ScopedModuleStorage;
  invokeServerAction(action: string, payload?: Record<string, unknown>): Promise<Record<string, unknown>>;
  kvGet(key: string, scope?: "global" | "me"): Promise<ModuleKVEntry | null>;
  kvSet(key: string, value: unknown, scope?: "global" | "me"): Promise<ModuleKVEntry>;
  kvDelete(key: string, scope?: "global" | "me"): Promise<void>;
}

export interface ModuleRailContribution {
  moduleId: string;
  icon: string;
  label: string;
  viewTitle: string;
  onOpen: () => void;
}

export interface ModuleSpotlightContribution {
  id: string;
  moduleId: string;
  title: string;
  detail: string;
  icon: string;
  keys: string;
  onRun: () => void;
}

export interface ModuleMessageActionPayload {
  messageId: string;
  previewText: string;
  authorName: string;
  channelTitle: string;
}

export interface ModuleMessageActionContribution {
  id: string;
  moduleId: string;
  label: string;
  icon: string;
  onRun: (payload: ModuleMessageActionPayload) => void;
}

// Trusted compiled adapter contributions. Not a public manifest or IPC contract.
export interface ModuleCallActionContribution {
  id: string;
  moduleId: string;
  label: string;
  title: string;
  icon: string;
  onRun: () => void;
}

// Transitional trusted composition only. No executable widget in a manifest.
export interface ModuleWidgetSnapshot {
  lastMessageAt: number;
  connected: boolean;
  latencyMs: number;
  loadHigh: boolean;
  clientVersion: string;
  serverVersion: string;
  ramPercent?: number;
}

export interface ModuleWidgetContribution {
  id: string;
  moduleId: string;
  slot: "rail-footer";
  render: (onOpen: () => void) => ReactNode;
  onOpen: () => void;
  mobile?: { label: string; icon: string };
}

// Host-derived data, not a new public manifest field or executable IPC contract.
export interface DeclarativeWidgetDescriptor {
  readonly version: 1;
  readonly kind: "button";
  readonly slot: "rail-footer";
  readonly moduleId: string;
  readonly label: string;
  readonly icon: string;
  readonly action: "open-own-module";
}

export interface ModuleDeclarativeWidgetContribution {
  descriptor: DeclarativeWidgetDescriptor;
  // Only the Core binds this handle; no callback is read from the package.
  onOpen: () => void;
}

export interface ModuleContributions {
  moduleId?: string;
  rail?: ModuleRailContribution;
  spotlight?: ModuleSpotlightContribution[];
  messageActions?: ModuleMessageActionContribution[];
  callActions?: ModuleCallActionContribution[];
  widgets?: ModuleWidgetContribution[];
  declarativeWidget?: ModuleDeclarativeWidgetContribution;
  open?: () => void;
}

export interface ModuleContributionContext {
  isAdmin: boolean;
  widgetSnapshot?: ModuleWidgetSnapshot;
  openSettingsTab?: (tab: UnifiedSettingsTab) => void;
  openCustomModule?: (mod: ModuleState) => void;
  notify?: (msg: string) => void;
}

/**
 * Returns true only when a module actually contributes a rail surface and may be pinned
 * to the left rail (excludes server-only modules and settings-tab/background modules like builtin.mcp).
 */
export function canPinModuleToRail(mod: ModuleState): boolean {
  if (mod.kind === "server") return false;
  const slot = mod.manifest.entrypoints?.client?.slot;
  if (slot === "settings_tab" || slot === "background") return false;
  return Boolean(mod.manifest.permissions?.includes("ui:rail"));
}

export interface ClientModuleAdapter {
  id: string;
  onActivate?(api: ScopedCoreAPI): void | Promise<void>;
  onDeactivate?(): void | Promise<void>;
  onSettingsChange?(settings: Record<string, unknown>): void;
  getContributions?(state: ModuleState, ctx: ModuleContributionContext): ModuleContributions;
}

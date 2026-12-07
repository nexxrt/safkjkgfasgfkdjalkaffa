export const CORE_API_VERSION = "2.0";

export const BUILTIN_MODULE_IDS = {
  WHITEBOARD: "builtin.whiteboard",
  KANBAN: "builtin.kanban",
  MCP: "builtin.mcp",
  TAMAGOTCHI: "builtin.tamagotchi",
} as const;

export type BuiltinModuleID = (typeof BUILTIN_MODULE_IDS)[keyof typeof BUILTIN_MODULE_IDS];

export type ModuleKind = "client" | "server" | "hybrid";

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
  last_error?: string;
  manifest: ModuleManifest;
  settings: Record<string, unknown>;
  secret_keys?: string[];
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

export interface ModuleEvent {
  topic: string;
  sourceModule: string;
  actorUserId?: string;
  timestamp: number;
  payload: Record<string, unknown>;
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
  emit(topic: string, payload: Record<string, unknown>): Promise<void>;
  storage: ScopedModuleStorage;
  invokeServerAction(action: string, payload?: Record<string, unknown>): Promise<Record<string, unknown>>;
  kvGet(key: string, scope?: "global" | "me"): Promise<ModuleKVEntry | null>;
  kvSet(key: string, value: unknown, scope?: "global" | "me"): Promise<ModuleKVEntry>;
  kvDelete(key: string, scope?: "global" | "me"): Promise<void>;
}

export interface ClientModuleAdapter {
  id: string;
  onActivate?(api: ScopedCoreAPI): void | Promise<void>;
  onDeactivate?(): void | Promise<void>;
  onSettingsChange?(settings: Record<string, unknown>): void;
}

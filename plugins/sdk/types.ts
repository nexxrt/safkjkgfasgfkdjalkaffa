/**
 * HyperCord Plugin SDK — Canonical TypeScript Types (API v2.0)
 * Mirrors server/internal/modules/manifest.go & web/src/modules/contracts.ts
 */

export const HYPERCORD_API_VERSION = "2.0" as const;

export type PluginKind = "client" | "server" | "hybrid";

export type PluginPermission =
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

export interface PluginDependency {
  id: string;
  version_range?: string;
  optional?: boolean;
}

export interface PluginSettingField {
  key: string;
  type: "boolean" | "string" | "number" | "select";
  label: string;
  description?: string;
  default?: boolean | string | number;
  min?: number;
  max?: number;
  options?: string[];
  /** Secret settings MUST be type="string" and MUST NOT embed a default value. */
  secret?: boolean;
}

export interface PluginClientAction {
  id: string;
  label: string;
  server_action?: string;
  /** Must start with "mod.<plugin_id>." */
  event_topic?: string;
  input_label?: string;
}

export interface PluginClientEntrypoint {
  slot?: "rail" | "modal" | "panel" | "widget" | "settings_tab" | "background";
  view_type: "declarative" | "builtin";
  builtin_view?: string;
  title?: string;
  subtitle?: string;
  declarative_markdown?: string;
  actions?: PluginClientAction[];
}

export interface PluginServerEntrypoint {
  routes?: string[];
  ws_events?: string[];
  actions?: string[];
  /** Must be a public HTTPS URL (SSRF-checked by HyperCord Core). */
  webhook_url?: string;
  kv_namespaces?: string[];
  allow_member_emit?: boolean;
}

export interface PluginManifest {
  id: string;
  name: string;
  version: string;
  description?: string;
  kind: PluginKind;
  builtin?: false;
  api_version: string;
  min_core_version?: string;
  author?: string;
  icon?: string;
  category?: "core_ext" | "collaboration" | "integration" | "monitoring" | "custom";
  dependencies?: PluginDependency[];
  permissions?: PluginPermission[];
  entrypoints: {
    client?: PluginClientEntrypoint;
    server?: PluginServerEntrypoint;
  };
  settings_schema?: PluginSettingField[];
}

/** Incoming webhook request body delivered by HyperCord Core to webhook_url. */
export interface WebhookActionRequest {
  module_id: string;
  action: string;
  actor: {
    user_id: string;
    username: string;
    role: "admin" | "member";
  };
  settings: Record<string, unknown>;
  payload: Record<string, unknown>;
  timestamp: number;
}

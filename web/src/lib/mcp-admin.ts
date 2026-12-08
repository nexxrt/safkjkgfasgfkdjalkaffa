import { x25519 } from "@noble/curves/ed25519.js";
import { b64uEncode, randomBytes } from "./crypto";
import type { UserPermissions } from "./chat-types";

export const ALL_MCP_SCOPES = [
  "kanban:read",
  "kanban:write",
  "channels:read",
  "channels:write",
  "chat:read",
  "chat:write",
  "users:read",
  "users:write",
  "bots:read",
  "bots:write",
  "fx:trigger",
  "whiteboard:read",
  "whiteboard:write",
  "files:read",
  "files:write",
  "soundpad:read",
  "soundpad:write",
  "platform:read",
  "keys:admin",
] as const;

export type MCPScope = (typeof ALL_MCP_SCOPES)[number];

export type MCPScopePreset = "readonly" | "kanban" | "bot" | "operator" | "admin";

export const ADMIN_ONLY_SCOPES: readonly MCPScope[] = [
  "users:write",
  "bots:write",
  "channels:write",
  "keys:admin",
];

const ALL_SCOPE_SET = new Set<string>(ALL_MCP_SCOPES);
const ADMIN_ONLY_SCOPE_SET = new Set<string>(ADMIN_ONLY_SCOPES);

export const MCP_PRESET_SCOPES: Record<MCPScopePreset, readonly MCPScope[]> = {
  readonly: [
    "kanban:read",
    "channels:read",
    "chat:read",
    "users:read",
    "bots:read",
    "whiteboard:read",
    "files:read",
    "soundpad:read",
    "platform:read",
  ],
  kanban: ["kanban:read", "kanban:write", "users:read", "platform:read"],
  bot: [
    "kanban:read",
    "kanban:write",
    "channels:read",
    "chat:read",
    "chat:write",
    "users:read",
    "bots:read",
    "fx:trigger",
    "whiteboard:read",
    "platform:read",
  ],
  operator: [
    "kanban:read",
    "kanban:write",
    "channels:read",
    "channels:write",
    "chat:read",
    "chat:write",
    "users:read",
    "bots:read",
    "bots:write",
    "fx:trigger",
    "whiteboard:read",
    "whiteboard:write",
    "files:read",
    "files:write",
    "soundpad:read",
    "soundpad:write",
    "platform:read",
  ],
  admin: [...ALL_MCP_SCOPES],
};

export const MCP_PRESET_META: Record<MCPScopePreset, { label: string; description: string }> = {
  readonly: { label: "Чтение (readonly)", description: "Только просмотр доски, чата, каналов, файлов и метрик" },
  kanban: { label: "Kanban", description: "Чтение и управление задачами на Kanban-доске" },
  bot: { label: "Чат-бот (bot)", description: "Чат, Kanban, FX, чтение доски, ботов и пользователей" },
  operator: { label: "Оператор (admin)", description: "Управление каналами, ботами, чатом, файлами и soundpad" },
  admin: { label: "Полный доступ (admin)", description: "Все права платформы, включая пользователей и ключи" },
};

export const MCP_SCOPE_GROUPS: {
  id: string;
  label: string;
  scopes: { scope: MCPScope; label: string }[];
}[] = [
  {
    id: "kanban",
    label: "Kanban-доска",
    scopes: [
      { scope: "kanban:read", label: "Просмотр задач" },
      { scope: "kanban:write", label: "Создание и изменение задач" },
    ],
  },
  {
    id: "chat_channels",
    label: "Каналы и чат",
    scopes: [
      { scope: "channels:read", label: "Список каналов" },
      { scope: "channels:write", label: "Создание, правка и удаление каналов" },
      { scope: "chat:read", label: "Чтение сообщений" },
      { scope: "chat:write", label: "Отправка, правка и удаление сообщений" },
      { scope: "fx:trigger", label: "Запуск эффектов (FX)" },
    ],
  },
  {
    id: "users_bots",
    label: "Пользователи и боты",
    scopes: [
      { scope: "users:read", label: "Просмотр участников и устройств" },
      { scope: "users:write", label: "Управление пользователями и ролями" },
      { scope: "bots:read", label: "Просмотр чат-ботов" },
      { scope: "bots:write", label: "Создание, правка и удаление ботов" },
    ],
  },
  {
    id: "platform_media",
    label: "Платформа и медиа",
    scopes: [
      { scope: "whiteboard:read", label: "Просмотр Whiteboard" },
      { scope: "whiteboard:write", label: "Изменение Whiteboard" },
      { scope: "files:read", label: "Просмотр и скачивание файлов" },
      { scope: "files:write", label: "Удаление файлов" },
      { scope: "soundpad:read", label: "Просмотр Soundpad" },
      { scope: "soundpad:write", label: "Удаление звуков Soundpad" },
      { scope: "platform:read", label: "Статус и метрики сервера" },
    ],
  },
  {
    id: "admin",
    label: "Ключи доступа",
    scopes: [{ scope: "keys:admin", label: "Управление MCP-ключами" }],
  },
];

export interface MCPAPIKeyRecord {
  key_id: string;
  name: string;
  key_prefix: string;
  owner_user_id: string;
  bot_id?: string;
  scopes: string[];
  allowed_channels: string[];
  e2ee_pubkey?: string;
  created_by: string;
  created_at: number;
  expires_at?: number;
  last_used_at?: number;
  revoked_at?: number;
}

export interface BotRecord {
  bot_id: string;
  user_id: string;
  owner_user_id: string;
  username: string;
  display_name: string;
  description: string;
  avatar_color: string;
  identity_pubkey: string;
  has_client_e2ee_key?: boolean;
  enabled: boolean;
  allowed_channels: string[];
  scopes: string[];
  created_at: number;
  updated_at: number;
}

export interface AdminMemberOption {
  user_id: string;
  username: string;
  display_name?: string;
  bio?: string;
  role: string;
  is_bot?: boolean;
  avatar_color?: string;
  avatar_url?: string;
  status_text?: string;
  status_color?: string;
  identity_pubkey?: string;
  permissions?: UserPermissions;
}

export interface AdminChannelOption {
  channel_id: string;
  name: string;
}

export function isAdminOnlyScope(scope: string): boolean {
  return ADMIN_ONLY_SCOPE_SET.has(scope);
}

export function getPresetsForRole(role: string): MCPScopePreset[] {
  if (role === "admin") {
    return ["readonly", "kanban", "bot", "operator", "admin"];
  }
  return ["readonly", "kanban", "bot"];
}

export function filterAssignableScopes(role: string, scopes: readonly string[]): MCPScope[] {
  const seen = new Set<MCPScope>();
  const out: MCPScope[] = [];
  for (const raw of scopes) {
    const s = raw.trim();
    if (!ALL_SCOPE_SET.has(s)) continue;
    if (role !== "admin" && ADMIN_ONLY_SCOPE_SET.has(s)) continue;
    const typed = s as MCPScope;
    if (!seen.has(typed)) {
      seen.add(typed);
      out.push(typed);
    }
  }
  return out;
}

export function resolveKeyStatus(key: MCPAPIKeyRecord, nowSec = Math.floor(Date.now() / 1000)): "active" | "revoked" | "expired" {
  if (key.revoked_at && key.revoked_at > 0) return "revoked";
  if (key.expires_at && key.expires_at > 0 && nowSec >= key.expires_at) return "expired";
  return "active";
}

export interface CreateMCPKeyInput {
  name: string;
  ownerUserId: string;
  ownerRole: string;
  scopes: readonly string[];
  allowedChannels?: readonly string[];
  expiresInHours?: number | null;
  e2eePubkey?: string;
}

export interface CreateMCPKeyPayload {
  name: string;
  owner_user_id: string;
  scopes: MCPScope[];
  allowed_channels: string[];
  expires_in_hours?: number;
  e2ee_pubkey?: string;
}

export function buildCreateMCPKeyPayload(
  input: CreateMCPKeyInput,
): { ok: true; payload: CreateMCPKeyPayload } | { ok: false; error: string } {
  const name = input.name.trim();
  if (!name) {
    return { ok: false, error: "Укажите название MCP-ключа." };
  }
  if (name.length > 80) {
    return { ok: false, error: "Название ключа не должно превышать 80 символов." };
  }
  const ownerUserId = input.ownerUserId.trim();
  if (!ownerUserId) {
    return { ok: false, error: "Выберите владельца ключа." };
  }

  const normalizedScopes: MCPScope[] = [];
  const seenScopes = new Set<MCPScope>();
  for (const raw of input.scopes) {
    const s = raw.trim();
    if (!s) continue;
    if (!ALL_SCOPE_SET.has(s)) {
      return { ok: false, error: `Неизвестное право доступа: ${s}` };
    }
    if (input.ownerRole !== "admin" && ADMIN_ONLY_SCOPE_SET.has(s)) {
      return { ok: false, error: `Право "${s}" доступно только администратору.` };
    }
    const typed = s as MCPScope;
    if (!seenScopes.has(typed)) {
      seenScopes.add(typed);
      normalizedScopes.push(typed);
    }
  }
  if (normalizedScopes.length === 0) {
    return { ok: false, error: "Выберите хотя бы одно право доступа (scope)." };
  }

  const allowedChannels = Array.from(
    new Set((input.allowedChannels ?? []).map((c) => c.trim()).filter(Boolean)),
  );

  const payload: CreateMCPKeyPayload = {
    name,
    owner_user_id: ownerUserId,
    scopes: normalizedScopes,
    allowed_channels: allowedChannels,
  };

  if (input.expiresInHours !== undefined && input.expiresInHours !== null) {
    const hrs = Number(input.expiresInHours);
    if (!Number.isInteger(hrs) || hrs <= 0 || hrs > 87600) {
      return { ok: false, error: "Срок действия должен быть целым числом от 1 до 87600 часов." };
    }
    payload.expires_in_hours = hrs;
  }
  const e2eePub = (input.e2eePubkey ?? "").trim();
  if (e2eePub) {
    payload.e2ee_pubkey = e2eePub;
  }

  return { ok: true, payload };
}

export interface CreateBotInput {
  username: string;
  displayName?: string;
  description?: string;
  avatarColor?: string;
  allowedChannels?: readonly string[];
  scopes: readonly string[];
  identityPubkey?: string;
}

export interface CreateBotPayload {
  username: string;
  display_name?: string;
  description?: string;
  avatar_color: string;
  allowed_channels: string[];
  scopes: MCPScope[];
  identity_pubkey?: string;
}

const HEX_COLOR_RE = /^#[0-9a-fA-F]{6}$/;

export function normalizeHexColor(color: string | undefined, fallback = "#22c55e"): string {
  const c = (color ?? "").trim();
  return HEX_COLOR_RE.test(c) ? c : fallback;
}

export function buildCreateBotPayload(
  input: CreateBotInput,
): { ok: true; payload: CreateBotPayload } | { ok: false; error: string } {
  const username = input.username.trim();
  if (username.length < 2 || username.length > 32) {
    return { ok: false, error: "Логин бота должен содержать от 2 до 32 символов." };
  }
  if (/\s/.test(username)) {
    return { ok: false, error: "Логин бота не должен содержать пробелы." };
  }

  for (const raw of input.scopes) {
    const s = raw.trim();
    if (!s) continue;
    if (!ALL_SCOPE_SET.has(s)) {
      return { ok: false, error: `Неизвестное право доступа: ${s}` };
    }
    if (ADMIN_ONLY_SCOPE_SET.has(s)) {
      return { ok: false, error: `Боту нельзя назначить административное право "${s}".` };
    }
  }
  const scopes = filterAssignableScopes("bot", input.scopes);
  if (scopes.length === 0) {
    return { ok: false, error: "Выберите хотя бы одно право доступа (scope) для бота." };
  }

  const allowedChannels = Array.from(
    new Set((input.allowedChannels ?? []).map((c) => c.trim()).filter(Boolean)),
  );

  const displayName = (input.displayName ?? "").trim();
  const description = (input.description ?? "").trim();
  const identityPubkey = (input.identityPubkey ?? "").trim();

  const payload: CreateBotPayload = {
    username,
    avatar_color: normalizeHexColor(input.avatarColor, "#22c55e"),
    allowed_channels: allowedChannels,
    scopes,
  };
  if (displayName) payload.display_name = displayName.slice(0, 32);
  if (description) payload.description = description.slice(0, 200);
  if (identityPubkey) payload.identity_pubkey = identityPubkey;

  return { ok: true, payload };
}

export interface UpdateBotInput {
  displayName?: string;
  description?: string;
  avatarColor?: string;
  enabled?: boolean;
  allowedChannels?: readonly string[];
  scopes?: readonly string[];
  identityPubkey?: string;
}

export interface UpdateBotPayload {
  display_name?: string;
  description?: string;
  avatar_color?: string;
  enabled?: boolean;
  allowed_channels?: string[];
  scopes?: MCPScope[];
  identity_pubkey?: string;
}

export function buildUpdateBotPayload(
  input: UpdateBotInput,
): { ok: true; payload: UpdateBotPayload } | { ok: false; error: string } {
  const payload: UpdateBotPayload = {};
  if (input.displayName !== undefined) {
    payload.display_name = input.displayName.trim().slice(0, 32);
  }
  if (input.description !== undefined) {
    payload.description = input.description.trim().slice(0, 200);
  }
  if (input.avatarColor !== undefined) {
    payload.avatar_color = normalizeHexColor(input.avatarColor, "#22c55e");
  }
  if (input.enabled !== undefined) {
    payload.enabled = Boolean(input.enabled);
  }
  if (input.allowedChannels !== undefined) {
    payload.allowed_channels = Array.from(
      new Set(input.allowedChannels.map((c) => c.trim()).filter(Boolean)),
    );
  }
  if (input.identityPubkey !== undefined) {
    const pub = input.identityPubkey.trim();
    if (pub) {
      payload.identity_pubkey = pub;
    }
  }
  if (input.scopes !== undefined) {
    for (const raw of input.scopes) {
      const s = raw.trim();
      if (!s) continue;
      if (!ALL_SCOPE_SET.has(s)) {
        return { ok: false, error: `Неизвестное право доступа: ${s}` };
      }
      if (ADMIN_ONLY_SCOPE_SET.has(s)) {
        return { ok: false, error: `Боту нельзя назначить административное право "${s}".` };
      }
    }
    const scopes = filterAssignableScopes("bot", input.scopes);
    if (scopes.length === 0) {
      return { ok: false, error: "Выберите хотя бы одно право доступа (scope) для бота." };
    }
    payload.scopes = scopes;
  }
  return { ok: true, payload };
}

export function formatKeyFingerprint(b64PubKey: string): string {
  const trimmed = b64PubKey.trim();
  if (trimmed.length <= 16) return trimmed;
  return `${trimmed.slice(0, 8)}...${trimmed.slice(-6)}`;
}

export function formatUnixTimestamp(ts?: number): string {
  if (!ts || ts <= 0) return "—";
  try {
    return new Date(ts * 1000).toLocaleString("ru-RU", {
      year: "2-digit",
      month: "2-digit",
      day: "2-digit",
      hour: "2-digit",
      minute: "2-digit",
    });
  } catch {
    return String(ts);
  }
}

/** Generate a fresh client-side X25519 keypair purely in browser memory (private seed never leaves the client). */
export function generateLocalMcpE2EEKeypair(): { seedB64: string; pubkeyB64: string } {
  const seed = randomBytes(32);
  const pub = x25519.getPublicKey(seed);
  return {
    seedB64: b64uEncode(seed),
    pubkeyB64: b64uEncode(pub),
  };
}

/** Combine a standard server API key (`hcmcp_<id>_<secret>`) with a local-only X25519 seed into a 1-token Zero-Knowledge bundle (`hcmcp2_...`). */
export function buildCompositeMcpKey(authApiKey: string, seedB64: string): string {
  const cleanAuth = authApiKey.trim();
  const cleanSeed = seedB64.trim();
  if (!cleanAuth || !cleanSeed) return cleanAuth;
  if (cleanAuth.startsWith("hcmcp_")) {
    return `hcmcp2_${cleanAuth.slice("hcmcp_".length)}.${cleanSeed}`;
  }
  return `${cleanAuth}.${cleanSeed}`;
}

export function scopesIncludeChat(scopes: readonly string[]): boolean {
  return scopes.includes("chat:read") || scopes.includes("chat:write");
}

export function buildMcpConnectionSnippets(
  origin: string,
  apiKey: string,
  compositeE2EEKey?: string,
): {
  httpConfigJson: string;
  stdioConfigJson: string;
  kanbanBotEnv: string;
  curlCmd: string;
  powershellCmd: string;
} {
  const cleanOrigin = origin.replace(/\/+$/, "") || "http://127.0.0.1:8080";
  const endpoint = `${cleanOrigin}/mcp`;
  const localKey = compositeE2EEKey?.trim() || apiKey;

  const httpConfigJson = JSON.stringify(
    {
      mcpServers: {
        hypercord: {
          url: endpoint,
          headers: {
            Authorization: `Bearer ${apiKey}`,
          },
        },
      },
    },
    null,
    2,
  );

  const stdioConfigJson = JSON.stringify(
    {
      mcpServers: {
        hypercord: {
          command: "hypercord-mcp",
          env: {
            HYPERCORD_URL: cleanOrigin,
            HYPERCORD_MCP_API_KEY: localKey,
          },
        },
      },
    },
    null,
    2,
  );

  const kanbanBotEnv = [
    `HYPERCORD_URL=${cleanOrigin}`,
    `HYPERCORD_MCP_API_KEY=${localKey}`,
  ].join("\n");

  const curlCmd = [
    `curl -X POST "${endpoint}" \\`,
    `  -H "Authorization: Bearer ${apiKey}" \\`,
    `  -H "Content-Type: application/json" \\`,
    `  -d '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"mcp_whoami","arguments":{}}}'`,
  ].join("\n");

  const powershellCmd = [
    `$headers = @{ Authorization = "Bearer ${apiKey}"; "Content-Type" = "application/json" }`,
    `Invoke-RestMethod -Method Post -Uri "${endpoint}" -Headers $headers -Body '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"mcp_whoami","arguments":{}}}'`,
  ].join("\n");

  return { httpConfigJson, stdioConfigJson, kanbanBotEnv, curlCmd, powershellCmd };
}

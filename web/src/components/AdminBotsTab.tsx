"use client";

import React, { useCallback, useEffect, useMemo, useState } from "react";
import {
  Bot,
  Check,
  ChevronDown,
  ChevronUp,
  Copy,
  Edit2,
  Key,
  Lock,
  Plus,
  RefreshCw,
  Shield,
  Trash2,
} from "lucide-react";
import { copyToClipboard } from "@/lib/sound";
import {
  MCP_PRESET_META,
  MCP_PRESET_SCOPES,
  MCP_SCOPE_GROUPS,
  buildCompositeMcpKey,
  buildCreateBotPayload,
  buildUpdateBotPayload,
  filterAssignableScopes,
  formatKeyFingerprint,
  formatUnixTimestamp,
  generateLocalMcpE2EEKeypair,
  getPresetsForRole,
  isAdminOnlyScope,
  scopesIncludeChat,
  type AdminChannelOption,
  type BotRecord,
  type MCPScope,
  type MCPScopePreset,
} from "@/lib/mcp-admin";

const BOT_AVATAR_COLORS = ["#22c55e", "#5865F2", "#06b6d4", "#eab308", "#ec4899", "#a855f7", "#ef4444"];

interface RevealedBotSecret {
  bot: BotRecord;
  apiKey: string;
  compositeE2EEKey?: string;
  e2eeEpochsGranted?: number;
  actionLabel: string;
}

export function AdminBotsTab({
  token,
  channels,
  isOpen,
  onGrantBotRoomKeys,
  onMembersChanged,
}: {
  token?: string;
  channels: AdminChannelOption[];
  isOpen: boolean;
  onGrantBotRoomKeys?: (botUserId: string, identityPubkeyB64: string) => Promise<number>;
  onMembersChanged?: () => Promise<void> | void;
}) {
  const [bots, setBots] = useState<BotRecord[]>([]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [showCreateForm, setShowCreateForm] = useState(false);

  // Create bot state
  const [username, setUsername] = useState("");
  const [displayName, setDisplayName] = useState("");
  const [description, setDescription] = useState("");
  const [avatarColor, setAvatarColor] = useState(BOT_AVATAR_COLORS[0]);
  const [preset, setPreset] = useState<MCPScopePreset | "custom">("bot");
  const [scopes, setScopes] = useState<MCPScope[]>([...MCP_PRESET_SCOPES.bot]);
  const [showCreateScopes, setShowCreateScopes] = useState(false);
  const [allowedChannels, setAllowedChannels] = useState<string[]>([]);
  const [showAdvancedE2EE, setShowAdvancedE2EE] = useState(false);
  const [customIdentityPubkey, setCustomIdentityPubkey] = useState("");
  const [creating, setCreating] = useState(false);

  // Edit bot state
  const [editingBotId, setEditingBotId] = useState<string | null>(null);
  const [editDisplayName, setEditDisplayName] = useState("");
  const [editDescription, setEditDescription] = useState("");
  const [editAvatarColor, setEditAvatarColor] = useState(BOT_AVATAR_COLORS[0]);
  const [editAllowedChannels, setEditAllowedChannels] = useState<string[]>([]);
  const [editScopes, setEditScopes] = useState<MCPScope[]>([]);
  const [editIdentityPubkey, setEditIdentityPubkey] = useState("");
  const [editOrigIdentityPubkey, setEditOrigIdentityPubkey] = useState("");
  const [savingBotId, setSavingBotId] = useState<string | null>(null);

  // Secrets stay in component memory only
  const [revealedSecret, setRevealedSecret] = useState<RevealedBotSecret | null>(null);
  const [copiedSecret, setCopiedSecret] = useState(false);

  // Confirmations & per-bot E2EE grant status
  const [confirmRotateId, setConfirmRotateId] = useState<string | null>(null);
  const [confirmDeleteId, setConfirmDeleteId] = useState<string | null>(null);
  const [busyBotId, setBusyBotId] = useState<string | null>(null);
  const [grantStatus, setGrantStatus] = useState<Record<string, { ok: boolean; text: string }>>({});

  const botPresets = useMemo(() => getPresetsForRole("bot"), []);
  const channelMap = useMemo(() => {
    const map = new Map<string, AdminChannelOption>();
    for (const c of channels) map.set(c.channel_id, c);
    return map;
  }, [channels]);

  useEffect(() => {
    if (!isOpen) {
      setRevealedSecret(null);
      setConfirmRotateId(null);
      setConfirmDeleteId(null);
      setEditingBotId(null);
    }
  }, [isOpen]);

  const fetchBots = useCallback(async () => {
    if (!token) return;
    setLoading(true);
    setError(null);
    try {
      const res = await fetch("/api/bots", {
        headers: { Authorization: `Bearer ${token}` },
      });
      const data = await res.json().catch(() => null);
      if (!res.ok) {
        throw new Error(data?.error || data?.message || `Ошибка загрузки ботов (${res.status})`);
      }
      const list: BotRecord[] = Array.isArray(data?.bots) ? data.bots : [];
      setBots(list);
      if (list.length === 0) setShowCreateForm(true);
    } catch (e: unknown) {
      setError(e instanceof Error ? e.message : "Не удалось загрузить список ботов");
    } finally {
      setLoading(false);
    }
  }, [token]);

  useEffect(() => {
    if (isOpen && token) {
      fetchBots();
    }
  }, [isOpen, token, fetchBots]);

  const handleCopySecret = (val: string) => {
    copyToClipboard(val);
    setCopiedSecret(true);
    setTimeout(() => setCopiedSecret(false), 1800);
  };

  const applyPreset = (p: MCPScopePreset) => {
    setPreset(p);
    setScopes(filterAssignableScopes("bot", MCP_PRESET_SCOPES[p]));
  };

  const toggleCreateScope = (s: MCPScope) => {
    if (isAdminOnlyScope(s)) return;
    setPreset("custom");
    setScopes((prev) => (prev.includes(s) ? prev.filter((x) => x !== s) : [...prev, s]));
  };

  const toggleCreateChannel = (chId: string) => {
    setAllowedChannels((prev) =>
      prev.includes(chId) ? prev.filter((c) => c !== chId) : [...prev, chId],
    );
  };

  const handleCreateBot = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!token || creating) return;
    setError(null);

    const wantsAutoE2EE = !customIdentityPubkey.trim() && Boolean(onGrantBotRoomKeys) && scopesIncludeChat(scopes);
    const localPair = wantsAutoE2EE ? generateLocalMcpE2EEKeypair() : null;

    const built = buildCreateBotPayload({
      username,
      displayName,
      description,
      avatarColor,
      allowedChannels,
      scopes,
      identityPubkey: customIdentityPubkey.trim() || localPair?.pubkeyB64,
    });
    if (!built.ok) {
      setError(built.error);
      return;
    }

    setCreating(true);
    try {
      const res = await fetch("/api/bots", {
        method: "POST",
        headers: {
          "Content-Type": "application/json",
          Authorization: `Bearer ${token}`,
        },
        body: JSON.stringify(built.payload),
      });
      const data = await res.json().catch(() => null);
      if (!res.ok) {
        throw new Error(data?.error || data?.message || `Ошибка создания бота (${res.status})`);
      }
      if (data?.bot && typeof data?.api_key === "string") {
        let compositeE2EEKey: string | undefined;
        let e2eeEpochsGranted: number | undefined;
        if (onGrantBotRoomKeys && data.bot.identity_pubkey && (localPair || customIdentityPubkey.trim())) {
          try {
            e2eeEpochsGranted = await onGrantBotRoomKeys(data.bot.user_id, data.bot.identity_pubkey);
            if (localPair) {
              compositeE2EEKey = buildCompositeMcpKey(data.api_key, localPair.seedB64);
            }
          } catch (grantErr: unknown) {
            setError(
              `Бот создан, но не удалось автоматически выдать E2EE-ключи комнаты: ${
                grantErr instanceof Error ? grantErr.message : String(grantErr)
              }`,
            );
          }
        }
        setRevealedSecret({
          bot: data.bot,
          apiKey: data.api_key,
          compositeE2EEKey,
          e2eeEpochsGranted,
          actionLabel: `Бот @${data.bot.username} создан`,
        });
      }
      setUsername("");
      setDisplayName("");
      setDescription("");
      setAllowedChannels([]);
      setCustomIdentityPubkey("");
      setShowCreateForm(false);
      await fetchBots();
      await onMembersChanged?.();
    } catch (e: unknown) {
      setError(e instanceof Error ? e.message : "Не удалось создать чат-бота");
    } finally {
      setCreating(false);
    }
  };

  const startEditBot = (b: BotRecord) => {
    setEditingBotId(b.bot_id);
    setEditDisplayName(b.display_name || "");
    setEditDescription(b.description || "");
    setEditAvatarColor(b.avatar_color || BOT_AVATAR_COLORS[0]);
    setEditAllowedChannels([...(b.allowed_channels || [])]);
    setEditScopes(filterAssignableScopes("bot", b.scopes || []));
    setEditIdentityPubkey(b.identity_pubkey || "");
    setEditOrigIdentityPubkey(b.identity_pubkey || "");
  };

  const handleSaveEdit = async (botId: string) => {
    if (!token || savingBotId) return;
    setError(null);
    const trimmedPub = editIdentityPubkey.trim();
    const built = buildUpdateBotPayload({
      displayName: editDisplayName,
      description: editDescription,
      avatarColor: editAvatarColor,
      allowedChannels: editAllowedChannels,
      scopes: editScopes,
      identityPubkey: trimmedPub && trimmedPub !== editOrigIdentityPubkey ? trimmedPub : undefined,
    });
    if (!built.ok) {
      setError(built.error);
      return;
    }

    setSavingBotId(botId);
    try {
      const res = await fetch(`/api/bots/${encodeURIComponent(botId)}`, {
        method: "PATCH",
        headers: {
          "Content-Type": "application/json",
          Authorization: `Bearer ${token}`,
        },
        body: JSON.stringify(built.payload),
      });
      const data = await res.json().catch(() => null);
      if (!res.ok) {
        throw new Error(data?.error || data?.message || `Ошибка обновления бота (${res.status})`);
      }
      setEditingBotId(null);
      await fetchBots();
      await onMembersChanged?.();
    } catch (e: unknown) {
      setError(e instanceof Error ? e.message : "Не удалось обновить параметры бота");
    } finally {
      setSavingBotId(null);
    }
  };

  const handleToggleEnabled = async (b: BotRecord) => {
    if (!token || busyBotId) return;
    setBusyBotId(b.bot_id);
    setError(null);
    try {
      const res = await fetch(`/api/bots/${encodeURIComponent(b.bot_id)}`, {
        method: "PATCH",
        headers: {
          "Content-Type": "application/json",
          Authorization: `Bearer ${token}`,
        },
        body: JSON.stringify({ enabled: !b.enabled }),
      });
      const data = await res.json().catch(() => null);
      if (!res.ok) {
        throw new Error(data?.error || data?.message || `Ошибка изменения статуса (${res.status})`);
      }
      await fetchBots();
      await onMembersChanged?.();
    } catch (e: unknown) {
      setError(e instanceof Error ? e.message : "Не удалось переключить состояние бота");
    } finally {
      setBusyBotId(null);
    }
  };

  const handleRotateKey = async (b: BotRecord) => {
    if (!token || busyBotId) return;
    setBusyBotId(b.bot_id);
    setError(null);
    try {
      const res = await fetch(`/api/bots/${encodeURIComponent(b.bot_id)}/rotate-key`, {
        method: "POST",
        headers: { Authorization: `Bearer ${token}` },
      });
      const data = await res.json().catch(() => null);
      if (!res.ok) {
        throw new Error(data?.error || data?.message || `Ошибка перевыпуска ключа (${res.status})`);
      }
      if (typeof data?.api_key === "string") {
        setRevealedSecret({
          bot: b,
          apiKey: data.api_key,
          actionLabel: `Новый ключ для @${b.username} выпущен (старые отозваны)`,
        });
      }
      setConfirmRotateId(null);
    } catch (e: unknown) {
      setError(e instanceof Error ? e.message : "Не удалось перевыпустить ключ бота");
    } finally {
      setBusyBotId(null);
    }
  };

  const handleDeleteBot = async (b: BotRecord) => {
    if (!token || busyBotId) return;
    setBusyBotId(b.bot_id);
    setError(null);
    try {
      const res = await fetch(`/api/bots/${encodeURIComponent(b.bot_id)}`, {
        method: "DELETE",
        headers: { Authorization: `Bearer ${token}` },
      });
      const data = await res.json().catch(() => null);
      if (!res.ok) {
        throw new Error(data?.error || data?.message || `Ошибка удаления бота (${res.status})`);
      }
      setConfirmDeleteId(null);
      if (revealedSecret?.bot.bot_id === b.bot_id) {
        setRevealedSecret(null);
      }
      await fetchBots();
      await onMembersChanged?.();
    } catch (e: unknown) {
      setError(e instanceof Error ? e.message : "Не удалось удалить бота");
    } finally {
      setBusyBotId(null);
    }
  };

  const handleGrantRoomKeys = async (bot: BotRecord) => {
    if (!onGrantBotRoomKeys || busyBotId) return;
    setBusyBotId(bot.bot_id);
    try {
      const count = await onGrantBotRoomKeys(bot.user_id, bot.identity_pubkey);
      setGrantStatus((prev) => ({
        ...prev,
        [bot.bot_id]: { ok: true, text: `E2EE-ключей выдано: ${count}` },
      }));
    } catch (e: unknown) {
      setGrantStatus((prev) => ({
        ...prev,
        [bot.bot_id]: {
          ok: false,
          text: e instanceof Error ? e.message : "Не удалось выдать E2EE-ключ",
        },
      }));
    } finally {
      setBusyBotId(null);
    }
  };

  return (
    <div className="space-y-5" data-testid="admin-bots-panel">
      {/* Header toolbar */}
      <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-zinc-700/80 bg-[#1e1f22] px-4 py-3">
        <div className="text-xs text-zinc-300">
          Всего ботов: <span className="font-bold text-white">{bots.length}</span>{" "}
          <span className="text-zinc-500">• Квота ботов не уменьшает лимит людей</span>
        </div>
        <div className="flex items-center gap-2">
          <button
            type="button"
            onClick={fetchBots}
            disabled={loading}
            className="flex items-center gap-1.5 rounded-lg bg-zinc-800 px-3 py-1.5 text-xs font-medium text-zinc-200 hover:bg-zinc-700 disabled:opacity-50"
          >
            <RefreshCw className={`h-3.5 w-3.5 ${loading ? "animate-spin" : ""}`} />
            Обновить
          </button>
          <button
            data-testid="toggle-create-bot-btn"
            type="button"
            onClick={() => setShowCreateForm((v) => !v)}
            className="flex items-center gap-1.5 rounded-lg bg-indigo-600 px-3 py-1.5 text-xs font-semibold text-white hover:bg-indigo-500"
          >
            <Plus className="h-3.5 w-3.5" />
            {showCreateForm ? "Скрыть форму" : "Создать чат-бота"}
          </button>
        </div>
      </div>

      {error && (
        <div
          data-testid="bots-error"
          className="rounded-lg border border-rose-500/40 bg-rose-500/10 px-3.5 py-2.5 text-xs text-rose-300"
        >
          {error}
        </div>
      )}

      {/* One-time bot API key banner */}
      {revealedSecret && (
        <div
          data-testid="bot-secret-banner"
          className="rounded-xl border border-emerald-500/50 bg-emerald-950/30 p-4 space-y-3"
        >
          <div className="flex items-start justify-between gap-3">
            <div>
              <div className="flex items-center gap-2 text-sm font-bold text-emerald-300">
                <Key className="h-4 w-4" />
                {revealedSecret.actionLabel}
              </div>
              <p className="mt-1 text-xs text-zinc-300">
                Сохраните MCP API-ключ бота сейчас — повторный просмотр недоступен.
              </p>
            </div>
            <button
              type="button"
              onClick={() => setRevealedSecret(null)}
              className="rounded-lg bg-zinc-800/80 px-2.5 py-1 text-xs text-zinc-300 hover:bg-zinc-700 hover:text-white"
            >
              Скрыть ключ
            </button>
          </div>

          {revealedSecret.compositeE2EEKey && (
            <div className="space-y-1">
              <div className="text-[11px] font-semibold text-emerald-300">
                Единый Zero-Knowledge E2EE ключ (URL + этот ключ; эпох выдано автоматически: {revealedSecret.e2eeEpochsGranted ?? 0})
              </div>
              <div className="flex flex-wrap items-center gap-2 rounded-lg border border-emerald-500/40 bg-[#1e1f22] px-3 py-2">
                <code
                  data-testid="bot-e2ee-secret-value"
                  className="flex-1 break-all font-mono text-xs text-emerald-300 select-all"
                >
                  {revealedSecret.compositeE2EEKey}
                </code>
                <button
                  type="button"
                  onClick={() => handleCopySecret(revealedSecret.compositeE2EEKey!)}
                  className="flex shrink-0 items-center gap-1 rounded-md bg-emerald-600 px-3 py-1.5 text-xs font-semibold text-white hover:bg-emerald-500"
                >
                  {copiedSecret ? <Check className="h-3.5 w-3.5" /> : <Copy className="h-3.5 w-3.5" />}
                  {copiedSecret ? "Скопировано" : "Копировать E2EE"}
                </button>
              </div>
            </div>
          )}

          <div className="flex flex-wrap items-center gap-2 rounded-lg border border-emerald-500/30 bg-[#1e1f22] px-3 py-2">
            <code
              data-testid="bot-secret-value"
              className="flex-1 break-all font-mono text-xs text-emerald-300 select-all"
            >
              {revealedSecret.apiKey}
            </code>
            <button
              type="button"
              onClick={() => handleCopySecret(revealedSecret.apiKey)}
              className="flex shrink-0 items-center gap-1 rounded-md bg-emerald-600 px-3 py-1.5 text-xs font-semibold text-white hover:bg-emerald-500"
            >
              {copiedSecret ? <Check className="h-3.5 w-3.5" /> : <Copy className="h-3.5 w-3.5" />}
              {copiedSecret ? "Скопировано" : "Копировать"}
            </button>
          </div>

          {onGrantBotRoomKeys && revealedSecret.bot.identity_pubkey && !revealedSecret.e2eeEpochsGranted && (
            <div className="flex flex-wrap items-center justify-between gap-2 text-xs text-zinc-300">
              <span>Чтобы бот расшифровывал E2EE-чат, выдайте ему запечатанный ключ комнаты:</span>
              <button
                type="button"
                disabled={busyBotId === revealedSecret.bot.bot_id}
                onClick={() => handleGrantRoomKeys(revealedSecret.bot)}
                className="rounded-lg bg-indigo-600 px-3 py-1.5 text-xs font-semibold text-white hover:bg-indigo-500 disabled:opacity-50"
              >
                Выдать E2EE-ключ комнаты
              </button>
            </div>
          )}
        </div>
      )}

      {/* Create bot form */}
      {showCreateForm && (
        <form
          onSubmit={handleCreateBot}
          className="rounded-xl border border-zinc-700/80 bg-[#1e1f22] p-4 space-y-4"
        >
          <h3 className="flex items-center gap-2 text-sm font-bold text-white">
            <Bot className="h-4 w-4 text-emerald-400" />
            Новый чат-бот
          </h3>

          <div className="grid gap-3 md:grid-cols-2">
            <div>
              <label className="mb-1 block text-[11px] font-semibold uppercase text-zinc-400">Логин (username)</label>
              <input
                data-testid="bot-username-input"
                type="text"
                value={username}
                onChange={(e) => setUsername(e.target.value)}
                placeholder="kanban_assistant"
                maxLength={32}
                className="w-full rounded-lg border border-zinc-700 bg-[#2b2d31] px-3 py-2 text-sm text-white placeholder-zinc-500 focus:border-indigo-500 focus:outline-none"
              />
            </div>
            <div>
              <label className="mb-1 block text-[11px] font-semibold uppercase text-zinc-400">Отображаемое имя</label>
              <input
                data-testid="bot-display-name-input"
                type="text"
                value={displayName}
                onChange={(e) => setDisplayName(e.target.value)}
                placeholder="Kanban Assistant"
                maxLength={32}
                className="w-full rounded-lg border border-zinc-700 bg-[#2b2d31] px-3 py-2 text-sm text-white placeholder-zinc-500 focus:border-indigo-500 focus:outline-none"
              />
            </div>
          </div>

          <div className="grid gap-3 md:grid-cols-[1fr_auto]">
            <div>
              <label className="mb-1 block text-[11px] font-semibold uppercase text-zinc-400">Описание</label>
              <input
                type="text"
                value={description}
                onChange={(e) => setDescription(e.target.value)}
                placeholder="Автоматизация задач и уведомлений в чате"
                maxLength={200}
                className="w-full rounded-lg border border-zinc-700 bg-[#2b2d31] px-3 py-2 text-sm text-white placeholder-zinc-500 focus:border-indigo-500 focus:outline-none"
              />
            </div>
            <div>
              <label className="mb-1 block text-[11px] font-semibold uppercase text-zinc-400">Цвет</label>
              <div className="flex items-center gap-1.5 pt-1.5">
                {BOT_AVATAR_COLORS.map((col) => (
                  <button
                    key={col}
                    type="button"
                    onClick={() => setAvatarColor(col)}
                    style={{ backgroundColor: col }}
                    className={`h-6 w-6 rounded-full transition ${
                      avatarColor === col ? "ring-2 ring-white scale-110" : "opacity-75 hover:opacity-100"
                    }`}
                  />
                ))}
              </div>
            </div>
          </div>

          {/* Presets & bot-safe scopes */}
          <div className="space-y-2">
            <div className="flex items-center justify-between">
              <span className="text-[11px] font-semibold uppercase text-zinc-400">Права чат-бота</span>
              <span className="flex items-center gap-1 text-[11px] text-zinc-400">
                <Lock className="h-3 w-3" /> Без admin-прав
              </span>
            </div>
            <div className="flex flex-wrap gap-1.5">
              {botPresets.map((p) => (
                <button
                  key={p}
                  type="button"
                  onClick={() => applyPreset(p)}
                  className={`rounded-lg border px-2.5 py-1.5 text-xs font-medium transition ${
                    preset === p
                      ? "border-emerald-500 bg-emerald-600/20 text-emerald-200"
                      : "border-zinc-700 bg-[#2b2d31] text-zinc-300 hover:border-zinc-500"
                  }`}
                >
                  {MCP_PRESET_META[p].label}
                </button>
              ))}
              <button
                type="button"
                onClick={() => setShowCreateScopes((v) => !v)}
                className="flex items-center gap-1 rounded-lg border border-zinc-700 bg-[#2b2d31] px-2.5 py-1.5 text-xs text-zinc-300 hover:border-zinc-500"
              >
                Выбрать scopes ({scopes.length})
                {showCreateScopes ? <ChevronUp className="h-3.5 w-3.5" /> : <ChevronDown className="h-3.5 w-3.5" />}
              </button>
            </div>

            {showCreateScopes && (
              <div className="grid gap-3 rounded-lg border border-zinc-700/70 bg-[#2b2d31]/70 p-3 md:grid-cols-2">
                {MCP_SCOPE_GROUPS.map((g) => (
                  <div key={g.id} className="space-y-1">
                    <div className="text-[11px] font-bold uppercase text-zinc-400">{g.label}</div>
                    {g.scopes.map(({ scope, label }) => {
                      const disabled = isAdminOnlyScope(scope);
                      return (
                        <label
                          key={scope}
                          className={`flex items-center justify-between gap-2 rounded px-2 py-1 text-xs ${
                            disabled ? "cursor-not-allowed opacity-40" : "cursor-pointer hover:bg-zinc-700/40"
                          }`}
                        >
                          <span className="flex items-center gap-2 min-w-0">
                            <input
                              type="checkbox"
                              disabled={disabled}
                              checked={scopes.includes(scope)}
                              onChange={() => toggleCreateScope(scope)}
                              className="rounded border-zinc-600 bg-zinc-800 accent-emerald-500"
                            />
                            <span className="truncate text-zinc-200">{label}</span>
                          </span>
                          <code className="shrink-0 font-mono text-[10px] text-zinc-400">{scope}</code>
                        </label>
                      );
                    })}
                  </div>
                ))}
              </div>
            )}
          </div>

          {/* Channels */}
          {channels.length > 0 && (
            <div className="space-y-1.5">
              <div className="flex items-center justify-between text-[11px]">
                <span className="font-semibold uppercase text-zinc-400">Разрешённые каналы</span>
                <span className="text-zinc-400">
                  {allowedChannels.length === 0 ? "Все каналы" : `Выбрано: ${allowedChannels.length}`}
                </span>
              </div>
              <div className="flex flex-wrap gap-1.5">
                {channels.map((ch) => {
                  const selected = allowedChannels.includes(ch.channel_id);
                  return (
                    <button
                      key={ch.channel_id}
                      type="button"
                      onClick={() => toggleCreateChannel(ch.channel_id)}
                      className={`rounded-md border px-2 py-1 text-xs transition ${
                        selected
                          ? "border-emerald-500 bg-emerald-600/20 text-emerald-200"
                          : "border-zinc-700 bg-[#2b2d31] text-zinc-300 hover:border-zinc-500"
                      }`}
                    >
                      #{ch.name}
                    </button>
                  );
                })}
              </div>
            </div>
          )}

          {/* Optional custom X25519 pubkey */}
          <div>
            <button
              type="button"
              onClick={() => setShowAdvancedE2EE((v) => !v)}
              className="flex items-center gap-1 text-xs text-zinc-400 hover:text-zinc-200"
            >
              Продвинутые E2EE-настройки (identity_pubkey)
              {showAdvancedE2EE ? <ChevronUp className="h-3.5 w-3.5" /> : <ChevronDown className="h-3.5 w-3.5" />}
            </button>
            {showAdvancedE2EE && (
              <div className="mt-2">
                <input
                  type="text"
                  value={customIdentityPubkey}
                  onChange={(e) => setCustomIdentityPubkey(e.target.value)}
                  placeholder="Base64url X25519 (32 байта) — оставьте пустым для автогенерации"
                  className="w-full rounded-lg border border-zinc-700 bg-[#2b2d31] px-3 py-2 font-mono text-xs text-white placeholder-zinc-500 focus:border-indigo-500 focus:outline-none"
                />
              </div>
            )}
          </div>

          <div className="flex justify-end">
            <button
              data-testid="bot-create-submit-btn"
              type="submit"
              disabled={creating}
              className="flex items-center gap-1.5 rounded-lg bg-emerald-600 px-4 py-2 text-xs font-semibold text-white hover:bg-emerald-500 disabled:opacity-50"
            >
              <Bot className="h-3.5 w-3.5" />
              {creating ? "Создание..." : "Создать чат-бота"}
            </button>
          </div>
        </form>
      )}

      {/* Bots list */}
      <div className="space-y-2.5">
        <h3 className="text-xs font-bold uppercase tracking-wider text-zinc-400">
          Чат-боты ({bots.length})
        </h3>

        {loading && bots.length === 0 ? (
          <div className="rounded-xl border border-zinc-700/80 bg-[#1e1f22] p-6 text-center text-xs text-zinc-400">
            Загрузка чат-ботов...
          </div>
        ) : bots.length === 0 ? (
          <div className="rounded-xl border border-zinc-700/80 bg-[#1e1f22] p-6 text-center text-xs text-zinc-400">
            Чат-боты пока не созданы.
          </div>
        ) : (
          <div className="space-y-3">
            {bots.map((b) => {
              const isEditing = editingBotId === b.bot_id;
              const grantInfo = grantStatus[b.bot_id];
              return (
                <div
                  key={b.bot_id}
                  data-testid={`bot-card-${b.username}`}
                  className="rounded-xl border border-zinc-700/80 bg-[#1e1f22] p-4 space-y-3"
                >
                  <div className="flex flex-wrap items-start justify-between gap-3">
                    <div className="flex items-start gap-3 min-w-0">
                      <div
                        style={{ backgroundColor: b.avatar_color || "#22c55e" }}
                        className="flex h-10 w-10 shrink-0 items-center justify-center rounded-full text-sm font-bold text-white"
                      >
                        {(b.display_name || b.username)[0]?.toUpperCase() || "B"}
                      </div>
                      <div className="min-w-0 space-y-1">
                        <div className="flex flex-wrap items-center gap-2">
                          <span className="font-bold text-sm text-white">{b.display_name || b.username}</span>
                          <span className="text-xs text-zinc-400">@{b.username}</span>
                          <span className="rounded bg-emerald-600/25 px-1.5 py-0.5 text-[10px] font-bold text-emerald-300">
                            BOT
                          </span>
                          <span
                            className={`rounded-full px-2 py-0.5 text-[10px] font-bold uppercase ${
                              b.enabled ? "bg-emerald-500/20 text-emerald-300" : "bg-zinc-700 text-zinc-400"
                            }`}
                          >
                            {b.enabled ? "Активен" : "Отключён"}
                          </span>
                        </div>
                        {b.description && <p className="text-xs text-zinc-300">{b.description}</p>}
                        <div className="flex flex-wrap gap-x-4 gap-y-1 text-[11px] text-zinc-400">
                          <span>PubKey: <code className="font-mono text-zinc-300">{formatKeyFingerprint(b.identity_pubkey)}</code></span>
                          <span>Создан: {formatUnixTimestamp(b.created_at)}</span>
                        </div>
                      </div>
                    </div>

                    {/* Bot action buttons */}
                    <div className="flex flex-wrap items-center gap-1.5">
                      <button
                        type="button"
                        disabled={busyBotId === b.bot_id}
                        onClick={() => handleToggleEnabled(b)}
                        className={`rounded-lg px-2.5 py-1 text-xs font-medium transition ${
                          b.enabled
                            ? "bg-zinc-800 text-amber-300 hover:bg-zinc-700"
                            : "bg-emerald-600/20 text-emerald-300 hover:bg-emerald-600/30"
                        }`}
                      >
                        {b.enabled ? "Отключить" : "Включить"}
                      </button>

                      <button
                        type="button"
                        onClick={() => (isEditing ? setEditingBotId(null) : startEditBot(b))}
                        className="flex items-center gap-1 rounded-lg bg-zinc-800 px-2.5 py-1 text-xs text-zinc-200 hover:bg-zinc-700"
                      >
                        <Edit2 className="h-3 w-3" />
                        {isEditing ? "Закрыть" : "Изменить"}
                      </button>

                      {onGrantBotRoomKeys && b.identity_pubkey && (
                        <button
                          type="button"
                          disabled={busyBotId === b.bot_id}
                          onClick={() => handleGrantRoomKeys(b)}
                          className="rounded-lg border border-indigo-500/40 bg-indigo-600/15 px-2.5 py-1 text-xs font-medium text-indigo-300 hover:bg-indigo-600/25 disabled:opacity-50"
                        >
                          Выдать E2EE-ключ
                        </button>
                      )}

                      {confirmRotateId === b.bot_id ? (
                        <>
                          <button
                            type="button"
                            disabled={busyBotId === b.bot_id}
                            onClick={() => handleRotateKey(b)}
                            className="rounded-lg bg-amber-600 px-2.5 py-1 text-xs font-semibold text-white hover:bg-amber-500"
                          >
                            Подтвердить ротацию
                          </button>
                          <button
                            type="button"
                            onClick={() => setConfirmRotateId(null)}
                            className="rounded-lg bg-zinc-700 px-2 py-1 text-xs text-zinc-200"
                          >
                            Отмена
                          </button>
                        </>
                      ) : (
                        <button
                          type="button"
                          onClick={() => setConfirmRotateId(b.bot_id)}
                          className="flex items-center gap-1 rounded-lg bg-zinc-800 px-2.5 py-1 text-xs text-zinc-200 hover:bg-zinc-700"
                        >
                          <Key className="h-3 w-3" />
                          Перевыпустить ключ
                        </button>
                      )}

                      {confirmDeleteId === b.bot_id ? (
                        <>
                          <button
                            type="button"
                            disabled={busyBotId === b.bot_id}
                            onClick={() => handleDeleteBot(b)}
                            className="rounded-lg bg-rose-600 px-2.5 py-1 text-xs font-semibold text-white hover:bg-rose-500"
                          >
                            Удалить
                          </button>
                          <button
                            type="button"
                            onClick={() => setConfirmDeleteId(null)}
                            className="rounded-lg bg-zinc-700 px-2 py-1 text-xs text-zinc-200"
                          >
                            Отмена
                          </button>
                        </>
                      ) : (
                        <button
                          type="button"
                          onClick={() => setConfirmDeleteId(b.bot_id)}
                          className="flex items-center gap-1 rounded-lg border border-rose-500/30 bg-rose-500/10 px-2.5 py-1 text-xs text-rose-300 hover:bg-rose-500/20"
                        >
                          <Trash2 className="h-3 w-3" />
                        </button>
                      )}
                    </div>
                  </div>

                  {grantInfo && (
                    <div
                      className={`rounded-lg px-3 py-1.5 text-xs ${
                        grantInfo.ok ? "bg-emerald-500/15 text-emerald-300" : "bg-rose-500/15 text-rose-300"
                      }`}
                    >
                      {grantInfo.text}
                    </div>
                  )}

                  {/* Scopes & Channels summary */}
                  {!isEditing && (
                    <div className="space-y-1.5 text-[11px]">
                      <div className="flex flex-wrap items-center gap-1.5">
                        <span className="inline-flex items-center gap-1 text-zinc-400">
                          <Shield className="h-3 w-3" /> Права:
                        </span>
                        {b.scopes.map((s) => (
                          <code
                            key={s}
                            className="rounded bg-[#2b2d31] px-1.5 py-0.5 font-mono text-[10px] text-indigo-300"
                          >
                            {s}
                          </code>
                        ))}
                      </div>
                      <div className="flex flex-wrap items-center gap-1.5 text-zinc-400">
                        <span>Каналы:</span>
                        {b.allowed_channels.length === 0 ? (
                          <span className="text-zinc-300">Все доступные</span>
                        ) : (
                          b.allowed_channels.map((chId) => (
                            <span
                              key={chId}
                              className="rounded bg-[#2b2d31] px-1.5 py-0.5 text-[10px] text-emerald-300"
                            >
                              #{channelMap.get(chId)?.name || chId}
                            </span>
                          ))
                        )}
                      </div>
                    </div>
                  )}

                  {/* Inline edit form */}
                  {isEditing && (
                    <div className="rounded-lg border border-zinc-700 bg-[#2b2d31] p-3.5 space-y-3">
                      <div className="grid gap-3 md:grid-cols-2">
                        <div>
                          <label className="mb-1 block text-[11px] font-semibold uppercase text-zinc-400">Отображаемое имя</label>
                          <input
                            type="text"
                            value={editDisplayName}
                            onChange={(e) => setEditDisplayName(e.target.value)}
                            maxLength={32}
                            className="w-full rounded-lg border border-zinc-600 bg-[#1e1f22] px-3 py-1.5 text-sm text-white"
                          />
                        </div>
                        <div>
                          <label className="mb-1 block text-[11px] font-semibold uppercase text-zinc-400">Цвет</label>
                          <div className="flex items-center gap-1.5 pt-1">
                            {BOT_AVATAR_COLORS.map((col) => (
                              <button
                                key={col}
                                type="button"
                                onClick={() => setEditAvatarColor(col)}
                                style={{ backgroundColor: col }}
                                className={`h-5 w-5 rounded-full ${
                                  editAvatarColor === col ? "ring-2 ring-white scale-110" : "opacity-75"
                                }`}
                              />
                            ))}
                          </div>
                        </div>
                      </div>

                      <div>
                        <label className="mb-1 block text-[11px] font-semibold uppercase text-zinc-400">Описание</label>
                        <input
                          type="text"
                          value={editDescription}
                          onChange={(e) => setEditDescription(e.target.value)}
                          maxLength={200}
                          className="w-full rounded-lg border border-zinc-600 bg-[#1e1f22] px-3 py-1.5 text-sm text-white"
                        />
                      </div>

                      <div>
                        <label className="mb-1 block text-[11px] font-semibold uppercase text-zinc-400">
                          X25519 identity_pubkey (base64url, 32 байта)
                        </label>
                        <input
                          type="text"
                          value={editIdentityPubkey}
                          onChange={(e) => setEditIdentityPubkey(e.target.value)}
                          className="w-full rounded-lg border border-zinc-600 bg-[#1e1f22] px-3 py-1.5 font-mono text-xs text-white"
                        />
                      </div>

                      {channels.length > 0 && (
                        <div className="space-y-1">
                          <div className="text-[11px] font-semibold uppercase text-zinc-400">
                            Каналы (пусто = все доступные)
                          </div>
                          <div className="flex flex-wrap gap-1.5">
                            {channels.map((ch) => {
                              const selected = editAllowedChannels.includes(ch.channel_id);
                              return (
                                <button
                                  key={ch.channel_id}
                                  type="button"
                                  onClick={() =>
                                    setEditAllowedChannels((prev) =>
                                      prev.includes(ch.channel_id)
                                        ? prev.filter((x) => x !== ch.channel_id)
                                        : [...prev, ch.channel_id],
                                    )
                                  }
                                  className={`rounded border px-2 py-1 text-xs ${
                                    selected
                                      ? "border-emerald-500 bg-emerald-600/20 text-emerald-200"
                                      : "border-zinc-600 bg-[#1e1f22] text-zinc-300"
                                  }`}
                                >
                                  #{ch.name}
                                </button>
                              );
                            })}
                          </div>
                        </div>
                      )}

                      <div className="space-y-1.5">
                        <div className="text-[11px] font-semibold uppercase text-zinc-400">Права доступа (scopes)</div>
                        <div className="grid gap-2 md:grid-cols-2">
                          {MCP_SCOPE_GROUPS.flatMap((g) => g.scopes).map(({ scope, label }) => {
                            const disabled = isAdminOnlyScope(scope);
                            return (
                              <label
                                key={scope}
                                className={`flex items-center justify-between gap-2 rounded px-2 py-1 text-xs ${
                                  disabled ? "opacity-40 cursor-not-allowed" : "cursor-pointer hover:bg-zinc-700/40"
                                }`}
                              >
                                <span className="flex items-center gap-2 min-w-0">
                                  <input
                                    type="checkbox"
                                    disabled={disabled}
                                    checked={editScopes.includes(scope)}
                                    onChange={() =>
                                      setEditScopes((prev) =>
                                        prev.includes(scope)
                                          ? prev.filter((x) => x !== scope)
                                          : [...prev, scope],
                                      )
                                    }
                                    className="rounded border-zinc-600 bg-zinc-800 accent-emerald-500"
                                  />
                                  <span className="truncate text-zinc-200">{label}</span>
                                </span>
                                <code className="font-mono text-[10px] text-zinc-400">{scope}</code>
                              </label>
                            );
                          })}
                        </div>
                      </div>

                      <div className="flex justify-end gap-2">
                        <button
                          type="button"
                          onClick={() => setEditingBotId(null)}
                          className="rounded-lg bg-zinc-700 px-3 py-1.5 text-xs text-zinc-200 hover:bg-zinc-600"
                        >
                          Отмена
                        </button>
                        <button
                          type="button"
                          disabled={savingBotId === b.bot_id}
                          onClick={() => handleSaveEdit(b.bot_id)}
                          className="rounded-lg bg-indigo-600 px-3 py-1.5 text-xs font-semibold text-white hover:bg-indigo-500 disabled:opacity-50"
                        >
                          {savingBotId === b.bot_id ? "Сохранение..." : "Сохранить"}
                        </button>
                      </div>
                    </div>
                  )}
                </div>
              );
            })}
          </div>
        )}
      </div>
    </div>
  );
}

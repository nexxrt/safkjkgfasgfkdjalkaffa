"use client";

import React, { useEffect, useMemo, useRef, useState } from "react";
import type { ChatMessage, Member } from "@/lib/chat-types";
import { formatMessagePreview } from "@/lib/chat-message-content";
import type { Channel, SessionData, VoiceParticipant } from "@/lib/app-types";
import type { ClientSettings } from "@/components/SettingsModal";
import {
  BUILTIN_MODULE_IDS,
  CORE_API_VERSION,
  PLUGIN_MODULE_IDS,
  SOUNDPAD_PLUGIN_MANIFEST,
  canPinModuleToRail,
  type EmitEventAck,
  type EmitEventOptions,
  type ModuleManifest,
  type ModuleRegistryState,
  type ModuleState,
} from "@/modules/contracts";
import { TemplateAvatar, memberDisplayName } from "./TemplateAvatar";
import { TIcon } from "./TemplateIcons";

export interface TemplateUIPrefs {
  layout: "team" | "focus" | "tabs";
  compact: boolean;
  seasonal: boolean;
  smoothScroll: boolean;
  enterToSend: boolean;
  quietByDefault: boolean;
  sounds: boolean;
}

export function StudioDialog({
  id,
  open,
  onClose,
  compact = false,
  labelledBy,
  children,
}: {
  id: string;
  open: boolean;
  onClose: () => void;
  compact?: boolean;
  labelledBy: string;
  children: React.ReactNode;
}) {
  const ref = useRef<HTMLDialogElement | null>(null);
  const triggerRef = useRef<HTMLElement | null>(null);

  useEffect(() => {
    const dlg = ref.current;
    if (!dlg) return;
    if (open) {
      if (document.activeElement instanceof HTMLElement && !dlg.contains(document.activeElement)) {
        triggerRef.current = document.activeElement;
      }
      if (!dlg.open) {
        try {
          dlg.showModal();
        } catch {}
      }
    } else {
      if (dlg.open) dlg.close();
      const prev = triggerRef.current;
      triggerRef.current = null;
      if (prev && prev.isConnected && typeof prev.focus === "function") {
        requestAnimationFrame(() => prev.focus({ preventScroll: true }));
      }
    }
  }, [open]);

  return (
    <dialog
      ref={ref}
      id={id}
      className={`studio-window example-dialog${compact ? " studio-compact" : ""}`}
      data-theme="graphite"
      aria-labelledby={labelledBy}
      onClose={onClose}
      onClick={(e) => {
        if (e.target === ref.current) onClose();
      }}
    >
      {open ? children : null}
    </dialog>
  );
}

/* ---------------- 1. PROFILE DIALOG ---------------- */
export function ProfileDialog({
  open,
  onClose,
  session,
  selfMember,
  presenceStatus,
  onSaveProfile,
  onLogout,
  onOpenSecurity,
}: {
  open: boolean;
  onClose: () => void;
  session: SessionData;
  selfMember?: Member | null;
  presenceStatus: string;
  onSaveProfile: (patch: {
    display_name: string;
    bio: string;
    avatar_color: string;
    avatar_url: string;
    status_text: string;
    status_color: string;
  }) => Promise<void>;
  onLogout: () => void;
  onOpenSecurity: () => void;
}) {
  const [displayName, setDisplayName] = useState("");
  const [bio, setBio] = useState("");
  const [statusText, setStatusText] = useState("");
  const [avatarColor, setAvatarColor] = useState("#6986a8");
  const [avatarUrl, setAvatarUrl] = useState("");
  const [saving, setSaving] = useState(false);

  useEffect(() => {
    if (!open) return;
    setDisplayName(selfMember?.display_name || session.username);
    setBio(selfMember?.bio || "");
    setStatusText(selfMember?.status_text || "");
    setAvatarColor(selfMember?.avatar_color || "#6986a8");
    setAvatarUrl(selfMember?.avatar_url || "");
  }, [open, selfMember, session.username]);

  const statusLabels: Record<string, string> = {
    online: "В сети",
    dnd: "Не беспокоить",
    idle: "Отошёл",
  };

  return (
    <StudioDialog id="profile-dialog" open={open} onClose={onClose} labelledBy="profile-title">
      <section className="modal">
        <header className="modal-head">
          <div className="modal-heading">
            <span className="item-icon"><TIcon id="hash" /></span>
            <div>
              <h3 id="profile-title">Мой профиль</h3>
              <p>Аватар, имя и информация о себе.</p>
            </div>
          </div>
          <button type="button" className="x" aria-label="Закрыть профиль" onClick={onClose}>
            <TIcon id="studio-x" />
          </button>
        </header>
        <form
          id="profile-form"
          onSubmit={async (e) => {
            e.preventDefault();
            setSaving(true);
            try {
              await onSaveProfile({
                display_name: displayName.trim() || session.username,
                bio: bio.trim(),
                avatar_color: avatarColor,
                avatar_url: avatarUrl,
                status_text: statusText.trim(),
                status_color: selfMember?.status_color || "#6986a8",
              });
              onClose();
            } finally {
              setSaving(false);
            }
          }}
        >
          <div className="modal-body">
            <div className="profile-identity">
              <TemplateAvatar
                member={{
                  display_name: displayName || session.username,
                  username: session.username,
                  avatar_color: avatarColor,
                  avatar_url: avatarUrl,
                }}
                className="identity-icon"
              />
              <div>
                <b id="profile-name">{displayName || session.username}</b>
                <small>@{session.username} · {session.role === "admin" ? "Администратор" : "Участник"}</small>
              </div>
              <span className="soft-badge" id="profile-badge">
                {statusLabels[presenceStatus] || "В сети"}
              </span>
            </div>
            <div className="account-profile-fields">
              <p className="group-caption">ПРОФИЛЬ</p>
              <label className="field">
                Отображаемое имя
                <input
                  id="display-name"
                  maxLength={32}
                  autoComplete="off"
                  value={displayName}
                  onChange={(e) => setDisplayName(e.target.value)}
                />
              </label>
              <label className="field">
                О себе
                <textarea
                  id="profile-bio"
                  maxLength={200}
                  rows={3}
                  placeholder="Коротко о себе"
                  value={bio}
                  onChange={(e) => setBio(e.target.value)}
                />
              </label>
              <label className="field">
                Статус
                <input
                  maxLength={40}
                  placeholder="Над чем работаете..."
                  value={statusText}
                  onChange={(e) => setStatusText(e.target.value)}
                />
              </label>
            </div>
          </div>
          <footer className="modal-foot">
            <div className="actions">
              <button
                type="button"
                className="secondary"
                onClick={() => {
                  onClose();
                  onOpenSecurity();
                }}
              >
                Безопасность
              </button>
              <button type="button" className="secondary" onClick={onLogout}>
                Выйти
              </button>
            </div>
            <div className="actions">
              <button type="button" className="secondary" id="profile-cancel" onClick={onClose}>
                Отмена
              </button>
              <button type="submit" className="primary" disabled={saving}>
                {saving ? "Сохранение…" : "Сохранить"}
              </button>
            </div>
          </footer>
        </form>
      </section>
    </StudioDialog>
  );
}

/* ---------------- 2. SETTINGS DIALOG ---------------- */
export function SettingsDialog({
  open,
  onClose,
  uiPrefs,
  onSaveUiPrefs,
  clientSettings,
  onUpdateClientSettings,
  onOpenFullSettings,
}: {
  open: boolean;
  onClose: () => void;
  uiPrefs: TemplateUIPrefs;
  onSaveUiPrefs: (next: TemplateUIPrefs) => void;
  clientSettings: ClientSettings;
  onUpdateClientSettings: (next: ClientSettings) => void;
  onOpenFullSettings: () => void;
}) {
  const [tab, setTab] = useState<"appearance" | "messages" | "notifications" | "media">("appearance");
  const [draft, setDraft] = useState<TemplateUIPrefs>(uiPrefs);
  const [mediaE2EE, setMediaE2EE] = useState(clientSettings.mediaE2EE);
  const [sfuEnabled, setSfuEnabled] = useState(clientSettings.sfuEnabled !== false);
  const [pushToTalk, setPushToTalk] = useState(clientSettings.pushToTalk);

  useEffect(() => {
    if (!open) return;
    setDraft(uiPrefs);
    setMediaE2EE(clientSettings.mediaE2EE);
    setSfuEnabled(clientSettings.sfuEnabled !== false);
    setPushToTalk(clientSettings.pushToTalk);
  }, [open, uiPrefs, clientSettings]);

  return (
    <StudioDialog id="settings-dialog" open={open} onClose={onClose} labelledBy="settings-title">
      <section className="modal">
        <header className="modal-head">
          <div className="modal-heading">
            <span className="item-icon"><TIcon id="tune" /></span>
            <div>
              <h3 id="settings-title">Настройки</h3>
              <p>Интерфейс, сообщения, уведомления и WebRTC.</p>
            </div>
          </div>
          <button type="button" className="x" aria-label="Закрыть настройки" onClick={onClose}>
            <TIcon id="studio-x" />
          </button>
        </header>
        <form
          id="settings-form"
          onSubmit={(e) => {
            e.preventDefault();
            onSaveUiPrefs(draft);
            onUpdateClientSettings({
              ...clientSettings,
              messageSounds: draft.sounds,
              callSounds: draft.sounds,
              chatMode: draft.compact ? "compact" : "cozy",
              mediaE2EE,
              sfuEnabled,
              pushToTalk,
            });
            onClose();
          }}
        >
          <div className="modal-body settings-layout">
            <div className="settings-nav" role="tablist" aria-label="Категории настроек">
              <button
                type="button"
                className="settings-tab"
                role="tab"
                aria-selected={tab === "appearance"}
                onClick={() => setTab("appearance")}
              >
                <TIcon id="tiles" />Интерфейс
              </button>
              <button
                type="button"
                className="settings-tab"
                role="tab"
                aria-selected={tab === "messages"}
                onClick={() => setTab("messages")}
              >
                <TIcon id="hash" />Сообщения
              </button>
              <button
                type="button"
                className="settings-tab"
                role="tab"
                aria-selected={tab === "notifications"}
                onClick={() => setTab("notifications")}
              >
                <TIcon id="bell" />Уведомления
              </button>
              <button
                type="button"
                className="settings-tab"
                role="tab"
                aria-selected={tab === "media"}
                onClick={() => setTab("media")}
              >
                <TIcon id="mic" />Звонки и E2EE
              </button>
            </div>
            <div>
              <section className="settings-panel" hidden={tab !== "appearance"}>
                <h4>Интерфейс</h4>
                <p>Плотность ленты, раскладка и оформление переписки.</p>
                <label className="pref">
                  <span>
                    <strong>Режим раскладки</strong>
                    <small>Команда (с панелью участников), Фокус или Вкладки.</small>
                  </span>
                  <select
                    className="control-select"
                    value={draft.layout}
                    onChange={(e) => setDraft({ ...draft, layout: e.target.value as TemplateUIPrefs["layout"] })}
                  >
                    <option value="team">Команда</option>
                    <option value="focus">Фокус</option>
                    <option value="tabs">Вкладки</option>
                  </select>
                </label>
                <label className="pref">
                  <span>
                    <strong>Компактная лента</strong>
                    <small>Уменьшает расстояние между строками.</small>
                  </span>
                  <input
                    id="profile-compact"
                    type="checkbox"
                    checked={draft.compact}
                    onChange={(e) => setDraft({ ...draft, compact: e.target.checked })}
                  />
                </label>
                <label className="pref">
                  <span>
                    <strong>Сезонные эффекты</strong>
                    <small>Лёгкий снег и иней вокруг поля ввода.</small>
                  </span>
                  <input
                    id="profile-seasonal"
                    type="checkbox"
                    checked={draft.seasonal}
                    onChange={(e) => setDraft({ ...draft, seasonal: e.target.checked })}
                  />
                </label>
                <label className="pref">
                  <span>
                    <strong>Плавная прокрутка</strong>
                    <small>Прокрутка колёсиком и переходы без рывков.</small>
                  </span>
                  <input
                    id="profile-smooth"
                    type="checkbox"
                    checked={draft.smoothScroll}
                    onChange={(e) => setDraft({ ...draft, smoothScroll: e.target.checked })}
                  />
                </label>
              </section>

              <section className="settings-panel" hidden={tab !== "messages"}>
                <h4>Сообщения</h4>
                <p>Управление отправкой в зашифрованных чатах.</p>
                <label className="pref">
                  <span>
                    <strong>Отправлять по Enter</strong>
                    <small>Shift + Enter оставляет перенос строки.</small>
                  </span>
                  <input
                    id="profile-enter"
                    type="checkbox"
                    checked={draft.enterToSend}
                    onChange={(e) => setDraft({ ...draft, enterToSend: e.target.checked })}
                  />
                </label>
                <label className="pref">
                  <span>
                    <strong>Отправлять без уведомления по умолчанию</strong>
                    <small>Колокольчик в поле ввода меняет режим для открытого чата.</small>
                  </span>
                  <input
                    id="profile-quiet"
                    type="checkbox"
                    checked={draft.quietByDefault}
                    onChange={(e) => setDraft({ ...draft, quietByDefault: e.target.checked })}
                  />
                </label>
              </section>

              <section className="settings-panel" hidden={tab !== "notifications"}>
                <h4>Уведомления</h4>
                <p>Предпочтения для звуков сообщений и звонков.</p>
                <label className="pref">
                  <span>
                    <strong>Звуки уведомлений и звонков</strong>
                    <small>Воспроизводить системные звуки HyperCord.</small>
                  </span>
                  <input
                    id="profile-sounds"
                    type="checkbox"
                    checked={draft.sounds}
                    onChange={(e) => setDraft({ ...draft, sounds: e.target.checked })}
                  />
                </label>
              </section>

              <section className="settings-panel" hidden={tab !== "media"}>
                <h4>Голос, SFU и Media E2EE</h4>
                <p>Параметры многопользовательских комнат и P2P-звонков.</p>
                <label className="pref">
                  <span>
                    <strong>Дополнительное Media E2EE v4</strong>
                    <small>Сквозное шифрование RTP-кадров с динамической ротацией ключей.</small>
                  </span>
                  <input
                    type="checkbox"
                    checked={mediaE2EE}
                    onChange={(e) => setMediaE2EE(e.target.checked)}
                  />
                </label>
                <label className="pref">
                  <span>
                    <strong>Встроенный Go-SFU</strong>
                    <small>Голосовые каналы до 10 участников без нагрузки на клиентов.</small>
                  </span>
                  <input
                    type="checkbox"
                    checked={sfuEnabled}
                    onChange={(e) => setSfuEnabled(e.target.checked)}
                  />
                </label>
                <label className="pref">
                  <span>
                    <strong>Push-to-Talk (рация)</strong>
                    <small>Удерживайте клавишу V для передачи голоса.</small>
                  </span>
                  <input
                    type="checkbox"
                    checked={pushToTalk}
                    onChange={(e) => setPushToTalk(e.target.checked)}
                  />
                </label>
              </section>
            </div>
          </div>
          <footer className="modal-foot">
            <button
              type="button"
              className="secondary"
              onClick={() => {
                onClose();
                onOpenFullSettings();
              }}
            >
              Расширенные настройки / Админ…
            </button>
            <div className="actions">
              <button type="button" className="secondary" onClick={onClose}>
                Отмена
              </button>
              <button type="submit" className="primary">
                Сохранить
              </button>
            </div>
          </footer>
        </form>
      </section>
    </StudioDialog>
  );
}

/* ---------------- 3. MODULES / PLUGINS DIALOG (v14 TWO-COLUMN CATALOG + REAL MODULAR ARCH) ---------------- */
export function PluginsDialog({
  open,
  onClose,
  isAdmin,
  canInstallClientPlugins = true,
  modules,
  localDisabledIds = [],
  onSetModuleLocallyDisabled,
  registryState = "ready",
  registryError = null,
  localRegistryIssue = null,
  onReloadLocalPlugins,
  onRefreshModules,
  pinnedIds,
  onTogglePin,
  onOpenModule,
  onSetModuleEnabled,
  onInstallModule,
  onInstallLocalModule,
  onUpdateModule,
  onUninstallModule,
  onUpdateModuleSettings,
}: {
  open: boolean;
  onClose: () => void;
  isAdmin: boolean;
  canInstallClientPlugins?: boolean;
  modules: ModuleState[];
  localDisabledIds?: string[];
  onSetModuleLocallyDisabled?: (moduleId: string, disabled: boolean) => void;
  registryState?: ModuleRegistryState;
  registryError?: string | null;
  localRegistryIssue?: string | null;
  onReloadLocalPlugins?: () => Promise<void>;
  onRefreshModules?: () => Promise<unknown>;
  pinnedIds: string[];
  onTogglePin: (moduleId: string) => void;
  onOpenModule: (mod: ModuleState) => void;
  onSetModuleEnabled: (moduleId: string, enabled: boolean) => Promise<unknown>;
  onInstallModule: (manifest: ModuleManifest) => Promise<unknown>;
  onInstallLocalModule?: (manifest: ModuleManifest) => Promise<unknown>;
  onUpdateModule?: (moduleId: string, manifest: ModuleManifest) => Promise<unknown>;
  onUninstallModule: (moduleId: string) => Promise<unknown>;
  onUpdateModuleSettings: (moduleId: string, settings: Record<string, unknown>) => Promise<unknown>;
}) {
  // HC-16: Exact v14 Public / Personal tabs + inline Add & Update forms
  const [tab, setTab] = useState<"public" | "personal">("public");
  const [showInstallForm, setShowInstallForm] = useState(false);
  const [installScope, setInstallScope] = useState<"server" | "local">(isAdmin ? "server" : "local");
  const [updatingMod, setUpdatingMod] = useState<ModuleState | null>(null);
  const [updateRawJson, setUpdateRawJson] = useState("");
  const [search, setSearch] = useState("");
  const [onlyPinned, setOnlyPinned] = useState(false);
  const [feedback, setFeedback] = useState("");
  const [busyId, setBusyId] = useState<string | null>(null);
  const [selectedSettingsId, setSelectedSettingsId] = useState<string | null>(null);
  const selectedSettingsMod = modules.find((mod) => mod.module_id === selectedSettingsId);

  // Install third-party module form state
  const [newId, setNewId] = useState("");
  const [newName, setNewName] = useState("");
  const [newDesc, setNewDesc] = useState("");
  const [newKind, setNewKind] = useState<"client" | "server" | "hybrid">(isAdmin ? "hybrid" : "client");
  const [newVersion, setNewVersion] = useState("1.0.0");
  const [rawJsonMode, setRawJsonMode] = useState(false);
  const [rawJson, setRawJson] = useState("");
  const searchInputRef = useRef<HTMLInputElement | null>(null);

  const canInstallAny = isAdmin || (canInstallClientPlugins && Boolean(onInstallLocalModule));
  const effectiveInstallScope: "server" | "local" = isAdmin ? installScope : "local";
  const hasSoundpadInstalled = modules.some((m) => m.module_id === PLUGIN_MODULE_IDS.SOUNDPAD);

  useEffect(() => {
    if (!open) return;
    setFeedback("");
    setShowInstallForm(false);
    setUpdatingMod(null);
    setTimeout(() => searchInputRef.current?.focus({ preventScroll: true }), 25);
  }, [open]);

  // A3: Hide Tamagotchi from Plugin Catalog UI while preserving DB data/tables
  const visibleModules = useMemo(
    () => modules.filter((m) => m.module_id !== BUILTIN_MODULE_IDS.TAMAGOTCHI),
    [modules],
  );

  const filtered = useMemo(() => {
    const q = search.trim().toLocaleLowerCase("ru");
    return visibleModules.filter((m) => {
      if (tab === "personal" && onlyPinned && !pinnedIds.includes(m.module_id)) return false;
      if (tab === "personal" && !m.enabled && !isAdmin) return false;
      if (!q) return true;
      return (
        m.manifest.name.toLocaleLowerCase("ru").includes(q) ||
        (m.manifest.description || "").toLocaleLowerCase("ru").includes(q) ||
        m.module_id.toLocaleLowerCase("ru").includes(q)
      );
    });
  }, [visibleModules, tab, onlyPinned, pinnedIds, isAdmin, search]);

  const popularBuiltins = filtered.filter((m) => m.builtin);
  const newThirdParty = filtered.filter((m) => !m.builtin);
  const personalPinned = filtered.filter((m) => pinnedIds.includes(m.module_id));
  const personalOther = filtered.filter((m) => !pinnedIds.includes(m.module_id));

  const iconForModule = (m: ModuleState): string => {
    if (m.module_id === BUILTIN_MODULE_IDS.WHITEBOARD) return "board";
    if (m.module_id === BUILTIN_MODULE_IDS.KANBAN) return "check";
    if (m.module_id === BUILTIN_MODULE_IDS.SOUNDPAD) return "music";
    if (m.module_id === BUILTIN_MODULE_IDS.MCP) return "tiles";
    return m.manifest.icon || "puzzle";
  };

  const handleInstallSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setFeedback("");
    try {
      const targetKind: "client" | "server" | "hybrid" =
        effectiveInstallScope === "local" ? "client" : newKind;
      let manifest: ModuleManifest;
      if (rawJsonMode) {
        manifest = JSON.parse(rawJson) as ModuleManifest;
      } else {
        const cleanId = newId.trim() || `community.${newName.trim().toLowerCase().replace(/[^a-z0-9]+/g, "-")}`;
        manifest = {
          id: cleanId,
          name: newName.trim(),
          version: newVersion.trim() || "1.0.0",
          description: newDesc.trim() || "Сторонний модуль HyperCord",
          kind: targetKind,
          api_version: CORE_API_VERSION,
          icon: "puzzle",
          permissions:
            targetKind === "client"
              ? ["ui:rail", "storage:module", "events:subscribe"]
              : targetKind === "server"
                ? ["server:kv", "events:emit"]
                : ["ui:rail", "storage:module", "server:kv", "events:emit", "events:subscribe"],
          entrypoints: {
            ...(targetKind !== "server"
              ? {
                  client: {
                    slot: "modal",
                    view_type: "declarative",
                    title: newName.trim(),
                    declarative_markdown: newDesc.trim() || "Установленный модуль работает через Core API v2.0.",
                    actions: targetKind === "hybrid" ? [{ id: "ping", label: "Проверить сервер (ping)", server_action: "ping" }] : [],
                  },
                }
              : {}),
            ...(targetKind !== "client"
              ? {
                  server: {
                    actions: ["ping", "kv.set", "kv.get", "kv.list", "event.emit"],
                  },
                }
              : {}),
          },
        };
      }
      setBusyId("install");
      if (effectiveInstallScope === "local") {
        if (!onInstallLocalModule) {
          throw new Error("Локальная установка клиентских плагинов недоступна");
        }
        await onInstallLocalModule(manifest);
        setFeedback(`Личный client-плагин «${manifest.name}» установлен на это устройство`);
      } else {
        await onInstallModule(manifest);
        setFeedback(`Модуль «${manifest.name}» (${manifest.kind}) установлен на сервере`);
      }
      setNewId("");
      setNewName("");
      setNewDesc("");
      setRawJson("");
      setShowInstallForm(false);
      setTab("personal");
    } catch (err) {
      setFeedback(err instanceof Error ? err.message : "Ошибка установки модуля");
    } finally {
      setBusyId(null);
    }
  };

  const renderCard = (m: ModuleState) => {
    const isLocalPlugin = m.install_scope === "local";
    const canManageModule = isLocalPlugin || isAdmin;
    const serverEnabled = m.enabled && m.status === "active";
    const locallyDisabled = localDisabledIds.includes(m.module_id);
    const effectiveEnabled = serverEnabled && !locallyDisabled;
    const isPinned = pinnedIds.includes(m.module_id);
    const canPin = canPinModuleToRail(m) && effectiveEnabled;
    const canLocalToggle = Boolean(onSetModuleLocallyDisabled && serverEnabled && m.kind !== "server");
    const statusNote = !serverEnabled
      ? isLocalPlugin
        ? "Отключён локально"
        : "Отключён администратором"
      : locallyDisabled
        ? "Скрыт на этом устройстве"
        : m.last_error || m.manifest.description || m.module_id;
    return (
      <div
        key={m.module_id}
        className={`catalog-pair${!effectiveEnabled ? " is-module-disabled" : ""}`}
        data-catalog-plugin={m.module_id}
        data-plugin-scope={isLocalPlugin ? "local" : "server"}
      >
        <button
          type="button"
          className="item"
          aria-pressed={isPinned}
          onClick={() => {
            if (effectiveEnabled) onOpenModule(m);
            else if (!serverEnabled) setFeedback(`Модуль «${m.manifest.name}» отключён`);
            else setFeedback(`Модуль «${m.manifest.name}» скрыт на этом устройстве`);
          }}
          title={
            effectiveEnabled
              ? `Открыть ${m.manifest.name}`
              : !serverEnabled
                ? isLocalPlugin
                  ? "Отключён"
                  : "Отключён администратором"
                : "Скрыт на этом устройстве"
          }
        >
          <span className="item-icon">
            <TIcon id={iconForModule(m)} />
          </span>
          <span className="item-text">
            <strong>
              {m.manifest.name}{" "}
              <span style={{ opacity: 0.58, fontWeight: 400, fontSize: "10.5px" }}>
                v{m.version} · {m.kind}
                {isLocalPlugin ? " · личный" : ""}
              </span>
            </strong>
            <small>{statusNote}</small>
          </span>
        </button>

        <div className="catalog-actions">
          <div className="catalog-toggles">
            {canLocalToggle && (
              <button
                type="button"
                className={`catalog-toggle-chip${!locallyDisabled ? " is-on" : ""}`}
                data-testid={`module-local-toggle-${m.module_id}`}
                aria-pressed={!locallyDisabled}
                aria-label={
                  locallyDisabled
                    ? `Включить ${m.manifest.name} на этом устройстве`
                    : `Скрыть ${m.manifest.name} на этом устройстве`
                }
                title={
                  locallyDisabled
                    ? "Скрыто у вас — нажмите, чтобы включить на этом устройстве"
                    : "Включено у вас — нажмите, чтобы скрыть на этом устройстве"
                }
                onClick={() => {
                  onSetModuleLocallyDisabled?.(m.module_id, !locallyDisabled);
                  setFeedback(
                    locallyDisabled
                      ? `«${m.manifest.name}» снова показан на этом устройстве`
                      : `«${m.manifest.name}» скрыт на этом устройстве`,
                  );
                }}
              >
                <span className="catalog-toggle-dot" aria-hidden="true" />
                <span>Я</span>
              </button>
            )}
            {isAdmin && !isLocalPlugin && (
              <button
                type="button"
                className={`catalog-toggle-chip is-server${m.enabled ? " is-on" : ""}`}
                data-testid={`module-server-toggle-${m.module_id}`}
                disabled={busyId === m.module_id}
                aria-pressed={m.enabled}
                aria-label={m.enabled ? `Отключить ${m.manifest.name} на сервере` : `Включить ${m.manifest.name} на сервере`}
                title={
                  m.enabled
                    ? "Включён на сервере для всех — нажмите, чтобы отключить"
                    : "Отключён на сервере для всех — нажмите, чтобы включить"
                }
                onClick={async () => {
                  setBusyId(m.module_id);
                  try {
                    await onSetModuleEnabled(m.module_id, !m.enabled);
                    setFeedback(`${m.manifest.name} (сервер): ${!m.enabled ? "включён" : "отключён"}`);
                  } catch (err) {
                    setFeedback(err instanceof Error ? err.message : "Ошибка");
                  } finally {
                    setBusyId(null);
                  }
                }}
              >
                <span className="catalog-toggle-dot" aria-hidden="true" />
                <span>Сервер</span>
              </button>
            )}
          </div>
          <div className="catalog-icons">
            {canPin && (
              <button
                type="button"
                className="catalog-icon-btn"
                aria-pressed={isPinned}
                aria-label={isPinned ? `Открепить ${m.manifest.name}` : `Закрепить ${m.manifest.name}`}
                title={isPinned ? "Открепить с панели" : "Закрепить на панели"}
                onClick={() => {
                  onTogglePin(m.module_id);
                  setFeedback(isPinned ? `«${m.manifest.name}» откреплён` : `«${m.manifest.name}» закреплён на панели`);
                }}
              >
                <TIcon id="pin" />
              </button>
            )}
            {canManageModule && (m.manifest.settings_schema?.length || 0) > 0 && (
              <button
                type="button"
                className="catalog-icon-btn"
                aria-label={`Настройки ${m.manifest.name}`}
                title="Настройки модуля"
                onClick={() => setSelectedSettingsId((prev) => (prev === m.module_id ? null : m.module_id))}
              >
                <TIcon id="tune" />
              </button>
            )}
            {canManageModule && !m.builtin && onUpdateModule && (
              <button
                type="button"
                className="catalog-icon-btn"
                disabled={busyId === m.module_id}
                aria-label={`Обновить ${m.manifest.name}`}
                title="Обновить пакет модуля"
                onClick={() => {
                  setShowInstallForm(false);
                  setUpdatingMod(m);
                  setUpdateRawJson(JSON.stringify(m.manifest, null, 2));
                  setFeedback("");
                }}
              >
                <TIcon id="up" />
              </button>
            )}
            {canManageModule && !m.builtin && (
              <button
                type="button"
                className="catalog-icon-btn is-danger"
                disabled={busyId === m.module_id}
                aria-label={`Удалить ${m.manifest.name}`}
                title="Удалить модуль"
                onClick={async () => {
                  setBusyId(m.module_id);
                  try {
                    await onUninstallModule(m.module_id);
                    setFeedback(`Модуль «${m.manifest.name}» удалён`);
                  } catch (err) {
                    setFeedback(err instanceof Error ? err.message : "Ошибка удаления");
                  } finally {
                    setBusyId(null);
                  }
                }}
              >
                <TIcon id="studio-x" />
              </button>
            )}
          </div>
        </div>
      </div>
    );
  };

  return (
    <StudioDialog id="plugins-dialog" open={open} onClose={onClose} labelledBy="plugins-title">
      <section className="modal">
        <header className="modal-head">
          <div className="modal-heading">
            <span className="item-icon">
              <TIcon id="tiles" />
            </span>
            <div>
              <h3 id="plugins-title">Плагины</h3>
              <p>Добавляйте и закрепляйте инструменты для HyperCord (API v{CORE_API_VERSION}).</p>
            </div>
          </div>
          <div className="modal-head-actions">
            {canInstallAny && (
              <button
                type="button"
                className={`x plugin-add-btn${showInstallForm ? " is-active" : ""}`}
                id="plugin-new"
                aria-label={showInstallForm ? "Скрыть форму добавления модуля" : "Добавить плагин"}
                title={showInstallForm ? "Скрыть форму" : isAdmin ? "Добавить плагин" : "Установить клиентский плагин"}
                aria-expanded={showInstallForm}
                onClick={() => {
                  setUpdatingMod(null);
                  setShowInstallForm((v) => !v);
                }}
              >
                <TIcon id="plus" />
              </button>
            )}
            <button type="button" className="x" aria-label="Закрыть плагины" onClick={onClose}>
              <TIcon id="studio-x" />
            </button>
          </div>
        </header>

        <div className="modal-body">
          <label className="pattern">
            <TIcon id="search" />
            <input
              ref={searchInputRef}
              id="plugin-search"
              type="search"
              aria-label="Поиск плагинов"
              placeholder="Найти плагин…"
              value={search}
              onChange={(e) => setSearch(e.target.value)}
            />
          </label>
          <div className="filter-row" aria-label="Фильтр">
            <button
              type="button"
              className="filter-pill"
              data-plugin-tab="public"
              aria-pressed={tab === "public"}
              onClick={() => setTab("public")}
            >
              Публичные
            </button>
            <button
              type="button"
              className="filter-pill"
              data-plugin-tab="personal"
              aria-pressed={tab === "personal"}
              onClick={() => setTab("personal")}
            >
              Личные
            </button>
          </div>

          {showInstallForm && canInstallAny && (
            <form id="new-plugin-form" className="new-plugin" onSubmit={handleInstallSubmit}>
              {isAdmin && onInstallLocalModule ? (
                <div className="filter-row" style={{ marginBottom: "8px" }} role="radiogroup" aria-label="Область установки плагина">
                  <button
                    type="button"
                    className="filter-pill"
                    aria-pressed={effectiveInstallScope === "server"}
                    onClick={() => setInstallScope("server")}
                  >
                    На сервере (для всех)
                  </button>
                  <button
                    type="button"
                    className="filter-pill"
                    aria-pressed={effectiveInstallScope === "local"}
                    onClick={() => {
                      setInstallScope("local");
                      setNewKind("client");
                    }}
                  >
                    Локально (client)
                  </button>
                </div>
              ) : (
                <p style={{ fontSize: "11.5px", color: "var(--muted)", margin: "0 0 8px" }}>
                  Установка личного клиентского плагина (kind: <code>client</code>) только на ваше устройство.
                </p>
              )}
              {isAdmin && effectiveInstallScope === "server" && !hasSoundpadInstalled && (
                <div style={{ marginBottom: "8px" }}>
                  <button
                    type="button"
                    className="secondary"
                    disabled={busyId === "install"}
                    onClick={async () => {
                      setBusyId("install");
                      setFeedback("");
                      try {
                        await onInstallModule(SOUNDPAD_PLUGIN_MANIFEST);
                        setFeedback("Официальный плагин «Soundpad (Звуки)» установлен на сервере");
                        setShowInstallForm(false);
                      } catch (err) {
                        setFeedback(err instanceof Error ? err.message : "Ошибка установки Soundpad");
                      } finally {
                        setBusyId(null);
                      }
                    }}
                  >
                    + Установить официальный Soundpad
                  </button>
                </div>
              )}
              <label className="choice" style={{ marginBottom: "8px" }}>
                <input
                  type="checkbox"
                  checked={rawJsonMode}
                  onChange={(e) => setRawJsonMode(e.target.checked)}
                />
                Вставить полный JSON-манифест вручную
              </label>
              {rawJsonMode ? (
                <label className="field">
                  Манифест модуля (JSON)
                  <textarea
                    rows={6}
                    required
                    value={rawJson}
                    onChange={(e) => setRawJson(e.target.value)}
                    placeholder={
                      effectiveInstallScope === "local"
                        ? '{"id":"community.my-notes","name":"Заметки","version":"1.0.0","kind":"client","api_version":"2.0",...}'
                        : '{"id":"community.demo","name":"Demo","version":"1.0.0","kind":"hybrid","api_version":"2.0",...}'
                    }
                  />
                </label>
              ) : (
                <>
                  <label className="field">
                    Идентификатор (например community.notes)
                    <input
                      value={newId}
                      onChange={(e) => setNewId(e.target.value)}
                      placeholder="community.standup"
                      maxLength={64}
                    />
                  </label>
                  <label className="field">
                    Название
                    <input
                      id="new-plugin-name"
                      required
                      maxLength={64}
                      value={newName}
                      onChange={(e) => setNewName(e.target.value)}
                      placeholder="Стендап-помощник"
                    />
                  </label>
                  <label className="field">
                    Описание
                    <input
                      id="new-plugin-description"
                      maxLength={200}
                      value={newDesc}
                      onChange={(e) => setNewDesc(e.target.value)}
                      placeholder="Что делает плагин"
                    />
                  </label>
                  <div style={{ display: "grid", gridTemplateColumns: "1fr 1fr", gap: "8px" }}>
                    <label className="field">
                      Тип архитектуры
                      <select
                        className="control-select"
                        value={effectiveInstallScope === "local" ? "client" : newKind}
                        disabled={effectiveInstallScope === "local"}
                        onChange={(e) => setNewKind(e.target.value as "client" | "server" | "hybrid")}
                      >
                        {effectiveInstallScope === "server" && (
                          <option value="hybrid">Hybrid (клиент + сервер)</option>
                        )}
                        <option value="client">Client-side</option>
                        {effectiveInstallScope === "server" && (
                          <option value="server">Server-side</option>
                        )}
                      </select>
                    </label>
                    <label className="field">
                      Версия (SemVer)
                      <input value={newVersion} onChange={(e) => setNewVersion(e.target.value)} />
                    </label>
                  </div>
                </>
              )}
              <div className="actions" style={{ justifyContent: "flex-end", marginTop: "6px" }}>
                <button
                  type="button"
                  className="secondary"
                  id="new-plugin-cancel"
                  onClick={() => setShowInstallForm(false)}
                >
                  Отмена
                </button>
                <button type="submit" className="primary" disabled={busyId === "install"}>
                  {busyId === "install" ? "Установка…" : effectiveInstallScope === "local" ? "Установить себе" : "Создать"}
                </button>
              </div>
            </form>
          )}

          {updatingMod && (updatingMod.install_scope === "local" || isAdmin) && onUpdateModule && (
            <form
              id="update-plugin-form"
              className="new-plugin"
              onSubmit={async (e) => {
                e.preventDefault();
                setFeedback("");
                setBusyId(updatingMod.module_id);
                try {
                  const parsed = JSON.parse(updateRawJson) as ModuleManifest;
                  await onUpdateModule(updatingMod.module_id, parsed);
                  setFeedback(`Пакет «${updatingMod.module_id}» обновлён до v${parsed.version} (совместимые настройки сохранены)`);
                  setUpdatingMod(null);
                } catch (err) {
                  setFeedback(err instanceof Error ? err.message : "Ошибка обновления пакета");
                } finally {
                  setBusyId(null);
                }
              }}
            >
              <p className="group-caption" style={{ marginTop: 0 }}>
                ОБНОВЛЕНИЕ ПАКЕТА: {updatingMod.module_id} (v{updatingMod.version})
              </p>
              <label className="field">
                Новый манифест пакета (JSON)
                <textarea
                  id="update-plugin-manifest"
                  rows={8}
                  required
                  value={updateRawJson}
                  onChange={(e) => setUpdateRawJson(e.target.value)}
                />
              </label>
              <div className="actions" style={{ justifyContent: "flex-end", marginTop: "6px" }}>
                <button type="button" className="secondary" onClick={() => setUpdatingMod(null)}>
                  Отмена
                </button>
                <button type="submit" className="primary" disabled={busyId === updatingMod.module_id}>
                  {busyId === updatingMod.module_id ? "Обновление…" : "Применить обновление"}
                </button>
              </div>
            </form>
          )}

          <details className="studio-options" id="plugin-settings">
            <summary>Настройки каталога</summary>
            <label className="choice">
              <input
                id="plugins-only-pinned"
                type="checkbox"
                checked={onlyPinned}
                onChange={(e) => setOnlyPinned(e.target.checked)}
              />
              В «Личных» только закреплённые
            </label>
          </details>

          <div id="plugin-catalog">
            {localRegistryIssue && (
              <div role="alert" id="plugins-local-registry-issue" className="studio-options">
                <p>{localRegistryIssue}</p>
                {onReloadLocalPlugins && registryState === "ready" && (
                  <button type="button" className="secondary" onClick={() => {
                    void onReloadLocalPlugins().catch(() => setFeedback("Не удалось повторно прочитать локальный реестр"));
                  }}>
                    Проверить снова
                  </button>
                )}
              </div>
            )}
            {registryState === "error" && (
              <div
                id="plugins-registry-error"
                role="alert"
                style={{
                  marginBottom: "10px",
                  padding: "10px 12px",
                  borderRadius: "10px",
                  background: "rgba(225, 67, 77, 0.14)",
                  border: "1px solid rgba(225, 67, 77, 0.34)",
                  display: "flex",
                  alignItems: "center",
                  justifyContent: "space-between",
                  gap: "10px",
                }}
              >
                <div style={{ fontSize: "12.5px", color: "#ffd1d4" }}>
                  <strong>Реестр модулей недоступен</strong>
                  <div style={{ opacity: 0.85, marginTop: "2px" }}>
                    {registryError || "Модули временно скрыты (fail-closed) до восстановления ответа сервера."}
                  </div>
                </div>
                {onRefreshModules && (
                  <button
                    type="button"
                    className="secondary"
                    id="plugins-retry-btn"
                    onClick={() => void onRefreshModules()}
                  >
                    Повторить
                  </button>
                )}
              </div>
            )}

            {registryState === "loading" && visibleModules.length === 0 && (
              <p className="empty">Загрузка реестра модулей…</p>
            )}

            {tab === "public" ? (
              <>
                {popularBuiltins.length > 0 && (
                  <section className="plugin-group">
                    <span className="group-caption">ПОПУЛЯРНЫЕ</span>
                    <div className="catalog-grid">{popularBuiltins.map(renderCard)}</div>
                  </section>
                )}
                {newThirdParty.length > 0 && (
                  <section className="plugin-group">
                    <span className="group-caption">НОВОЕ</span>
                    <div className="catalog-grid">{newThirdParty.map(renderCard)}</div>
                  </section>
                )}
              </>
            ) : (
              <>
                {personalPinned.length > 0 && (
                  <section className="plugin-group">
                    <span className="group-caption">ЗАКРЕПЛЁННЫЕ</span>
                    <div className="catalog-grid">{personalPinned.map(renderCard)}</div>
                  </section>
                )}
                {personalOther.length > 0 && (
                  <section className="plugin-group">
                    <span className="group-caption">УСТАНОВЛЕННЫЕ</span>
                    <div className="catalog-grid">{personalOther.map(renderCard)}</div>
                  </section>
                )}
              </>
            )}

            {selectedSettingsMod && (selectedSettingsMod.install_scope === "local" || isAdmin) && (
              <div style={{ marginTop: "10px" }}>
                <p className="group-caption">НАСТРОЙКИ: {selectedSettingsMod.manifest.name}</p>
                {(selectedSettingsMod.manifest.settings_schema || []).map((field) => (
                  <label key={field.key} className="field">
                    {field.label}
                    <input
                      defaultValue={String(selectedSettingsMod.settings?.[field.key] ?? field.default ?? "")}
                      onBlur={async (e) => {
                        const input = e.currentTarget;
                        const attempted = input.value;
                        const val = field.type === "number" ? Number(attempted) : attempted;
                        setFeedback("");
                        try {
                          await onUpdateModuleSettings(selectedSettingsMod.module_id, { [field.key]: val });
                        } catch (err) {
                          if (input.isConnected && input.value === attempted) input.value = input.defaultValue;
                          setFeedback(err instanceof Error ? err.message : "Ошибка сохранения настройки");
                        }
                      }}
                    />
                  </label>
                ))}
              </div>
            )}

            {filtered.length === 0 && registryState === "ready" && <p className="empty">Плагины не найдены.</p>}
          </div>
        </div>

        <footer className="modal-foot">
          <p id="plugin-feedback" role="status" aria-live="polite">
            {feedback ||
              `Активно плагинов: ${visibleModules.filter((m) => m.enabled && !localDisabledIds.includes(m.module_id)).length} из ${visibleModules.length}`}
          </p>
          <div className="actions">
            <button type="button" className="secondary modal-close-mobile" onClick={onClose}>
              Закрыть
            </button>
          </div>
        </footer>
      </section>
    </StudioDialog>
  );
}

/* ---------------- 4. THIRD-PARTY MODULE RUNTIME MODAL (ARCH-04 DECLARATIVE ACTIONS) ---------------- */
export function CustomModuleDialog({
  mod,
  onClose,
  onInvokeAction,
  onEmitEvent,
}: {
  mod: ModuleState | null;
  onClose: () => void;
  onInvokeAction: (moduleId: string, action: string, payload?: Record<string, unknown>) => Promise<Record<string, unknown>>;
  onEmitEvent?: (
    moduleId: string,
    topic: string,
    payload: Record<string, unknown>,
    opts?: EmitEventOptions,
  ) => Promise<EmitEventAck | void>;
}) {
  const [actionOutput, setActionOutput] = useState<string>("");
  const [actionInputs, setActionInputs] = useState<Record<string, string>>({});
  const [running, setRunning] = useState(false);

  useEffect(() => {
    setActionOutput("");
    setActionInputs({});
  }, [mod?.module_id]);

  const clientEntry = mod?.manifest.entrypoints.client;
  const viewType = clientEntry?.view_type;
  const unsupportedViewType = Boolean(viewType && viewType !== "declarative" && viewType !== "builtin");
  const declarativeActions = clientEntry?.actions || [];
  const declaredClientServerActions = new Set(
    declarativeActions.map((a) => a.server_action).filter((x): x is string => Boolean(x)),
  );
  const extraServerActions = (mod?.manifest.entrypoints.server?.actions || []).filter(
    (act) => !declaredClientServerActions.has(act),
  );

  return (
    <StudioDialog id="custom-module-dialog" open={Boolean(mod)} onClose={onClose} labelledBy="custom-module-title">
      {mod && (
        <section className="modal">
          <header className="modal-head">
            <div className="modal-heading">
              <span className="item-icon"><TIcon id={mod.manifest.icon || "puzzle"} /></span>
              <div>
                <h3 id="custom-module-title">{clientEntry?.title || mod.manifest.name}</h3>
                <p>
                  {mod.module_id} · v{mod.version} · {mod.kind}
                  {clientEntry?.subtitle ? ` · ${clientEntry.subtitle}` : ""}
                </p>
              </div>
            </div>
            <button type="button" className="x" aria-label="Закрыть модуль" onClick={onClose}>
              <TIcon id="studio-x" />
            </button>
          </header>
          <div className="modal-body">
            {unsupportedViewType && (
              <p
                role="alert"
                style={{
                  fontSize: "12.5px",
                  color: "#ffd1d4",
                  background: "rgba(225,67,77,0.14)",
                  border: "1px solid rgba(225,67,77,0.3)",
                  padding: "8px 10px",
                  borderRadius: "8px",
                  margin: "0 0 10px",
                }}
              >
                Неподдерживаемый клиентский тип отображения: «{viewType}». Поддерживаются только declarative и builtin.
              </p>
            )}
            <p style={{ fontSize: "13px", color: "var(--ink)", margin: "0 0 10px", whiteSpace: "pre-wrap" }}>
              {clientEntry?.declarative_markdown || mod.manifest.description || "Модуль активен."}
            </p>

            {declarativeActions.length > 0 && (
              <div style={{ display: "grid", gap: "8px", marginBottom: "10px" }}>
                {declarativeActions.map((act) => {
                  const val = actionInputs[act.id] ?? "";
                  const hasTarget = Boolean(act.server_action || act.event_topic);
                  return (
                    <form
                      key={act.id}
                      style={{
                        display: "grid",
                        gap: "6px",
                        padding: "8px 10px",
                        borderRadius: "9px",
                        background: "rgba(255,255,255,0.03)",
                        border: "1px solid rgba(255,255,255,0.08)",
                      }}
                      onSubmit={async (e) => {
                        e.preventDefault();
                        if (!hasTarget) {
                          setActionOutput(`Действие «${act.label}» не привязано ни к server_action, ни к event_topic.`);
                          return;
                        }
                        setRunning(true);
                        try {
                          const payload: Record<string, unknown> = act.input_label ? { input: val } : {};
                          if (act.server_action) {
                            const res = await onInvokeAction(mod.module_id, act.server_action, payload);
                            setActionOutput(JSON.stringify(res, null, 2));
                          } else if (act.event_topic) {
                            if (!onEmitEvent) {
                              throw new Error("Отправка событий модуля недоступна");
                            }
                            const ack = await onEmitEvent(mod.module_id, act.event_topic, payload);
                            setActionOutput(JSON.stringify({ ok: true, topic: act.event_topic, ack }, null, 2));
                          }
                        } catch (err) {
                          setActionOutput(err instanceof Error ? err.message : "Ошибка выполнения");
                        } finally {
                          setRunning(false);
                        }
                      }}
                    >
                      {act.input_label && (
                        <label className="field" style={{ margin: 0 }}>
                          {act.input_label}
                          <input
                            type="text"
                            value={val}
                            onChange={(e) => setActionInputs((prev) => ({ ...prev, [act.id]: e.target.value }))}
                            placeholder={act.input_label}
                          />
                        </label>
                      )}
                      <div style={{ display: "flex", alignItems: "center", justifyContent: "space-between", gap: "8px" }}>
                        <small style={{ color: "var(--sub)", fontSize: "11px" }}>
                          {act.server_action
                            ? `server_action: ${act.server_action}`
                            : act.event_topic
                              ? `event_topic: ${act.event_topic}`
                              : "нет обработчика"}
                        </small>
                        <button type="submit" className="secondary" disabled={running || !hasTarget}>
                          {act.label}
                        </button>
                      </div>
                    </form>
                  );
                })}
              </div>
            )}

            {extraServerActions.length > 0 && (
              <div style={{ display: "flex", flexWrap: "wrap", gap: "6px", marginBottom: "10px" }}>
                {extraServerActions.map((act) => (
                  <button
                    key={act}
                    type="button"
                    className="secondary"
                    disabled={running}
                    onClick={async () => {
                      setRunning(true);
                      try {
                        const res = await onInvokeAction(mod.module_id, act, {});
                        setActionOutput(JSON.stringify(res, null, 2));
                      } catch (err) {
                        setActionOutput(err instanceof Error ? err.message : "Ошибка выполнения");
                      } finally {
                        setRunning(false);
                      }
                    }}
                  >
                    Выполнить: {act}
                  </button>
                ))}
              </div>
            )}

            {declarativeActions.length === 0 && extraServerActions.length === 0 && !unsupportedViewType && (
              <p className="empty" style={{ margin: "0 0 8px" }}>
                Модуль не объявляет интерактивных действий.
              </p>
            )}

            {actionOutput && (
              <pre
                id="custom-module-output"
                style={{
                  background: "var(--fill-side)",
                  padding: "8px",
                  borderRadius: "6px",
                  fontSize: "11px",
                  maxHeight: "180px",
                  overflow: "auto",
                  margin: 0,
                }}
              >
                {actionOutput}
              </pre>
            )}
          </div>
          <footer className="modal-foot">
            <p>Core API v{CORE_API_VERSION}</p>
            <div className="actions">
              <button type="button" className="secondary modal-close-mobile" onClick={onClose}>
                Закрыть
              </button>
            </div>
          </footer>
        </section>
      )}
    </StudioDialog>
  );
}

/* ---------------- 5. MESSAGE SEARCH DIALOG ---------------- */
export function MessageSearchDialog({
  open,
  onClose,
  scopeLabel,
  messages,
  members,
  onJumpToMessage,
}: {
  open: boolean;
  onClose: () => void;
  scopeLabel: string;
  messages: ChatMessage[];
  members: Member[];
  onJumpToMessage: (msg: ChatMessage) => void;
}) {
  const [query, setQuery] = useState("");
  const [kind, setKind] = useState<"all" | "text" | "attachment">("all");
  const inputRef = useRef<HTMLInputElement | null>(null);

  useEffect(() => {
    if (open) {
      setQuery("");
      setKind("all");
      setTimeout(() => inputRef.current?.focus(), 20);
    }
  }, [open]);

  const results = useMemo(() => {
    const q = query.trim().toLocaleLowerCase("ru");
    if (!q) return [];
    return [...messages]
      .reverse()
      .filter((m) => {
        const hasAtt = Boolean(m.file_blob_id || m.file_name);
        if (kind === "attachment" && !hasAtt) return false;
        if (kind === "text" && hasAtt) return false;
        const author = memberDisplayName(members.find((u) => u.user_id === m.sender_user_id), m.sender_user_id);
        const preview = formatMessagePreview(m, members);
        return (
          preview.toLocaleLowerCase("ru").includes(q) ||
          m.text.toLocaleLowerCase("ru").includes(q) ||
          (m.file_name || "").toLocaleLowerCase("ru").includes(q) ||
          author.toLocaleLowerCase("ru").includes(q)
        );
      })
      .slice(0, 40);
  }, [kind, members, messages, query]);

  return (
    <StudioDialog id="message-search-dialog" open={open} onClose={onClose} labelledBy="message-search-title">
      <section className="modal">
        <header className="modal-head">
          <div className="modal-heading">
            <span className="item-icon"><TIcon id="search" /></span>
            <div>
              <h3 id="message-search-title">Поиск по сообщениям</h3>
              <p id="search-scope">{scopeLabel}</p>
            </div>
          </div>
          <button type="button" className="x" aria-label="Закрыть поиск" onClick={onClose}>
            <TIcon id="studio-x" />
          </button>
        </header>
        <div className="modal-body">
          <form
            id="message-search-form"
            onSubmit={(e) => {
              e.preventDefault();
              if (results[0]) {
                onClose();
                onJumpToMessage(results[0]);
              }
            }}
          >
            <label className="pattern">
              <TIcon id="search" />
              <input
                ref={inputRef}
                id="message-search-input"
                type="search"
                aria-label="Запрос поиска"
                placeholder="Слово, имя автора или файл…"
                value={query}
                onChange={(e) => setQuery(e.target.value)}
              />
              <kbd>Enter</kbd>
            </label>
          </form>
          <div className="filter-row" aria-label="Фильтр">
            {(["all", "text", "attachment"] as const).map((k) => (
              <button
                key={k}
                type="button"
                className="filter-pill"
                aria-pressed={kind === k}
                onClick={() => setKind(k)}
              >
                {k === "all" ? "Все" : k === "text" ? "Сообщения" : "Вложения"}
              </button>
            ))}
          </div>
          <div className="items dense-rows" id="message-search-results" aria-label="Результаты поиска">
            {results.map((m) => {
              const author = memberDisplayName(members.find((u) => u.user_id === m.sender_user_id), "Участник");
              const t = new Date(m.created_at * 1000).toLocaleTimeString("ru-RU", { hour: "2-digit", minute: "2-digit" });
              const preview = formatMessagePreview(m, members);
              return (
                <button
                  key={m.message_id}
                  type="button"
                  className="item"
                  onClick={() => {
                    onClose();
                    onJumpToMessage(m);
                  }}
                >
                  <span className="item-icon"><TIcon id={m.file_blob_id ? "file" : "hash"} /></span>
                  <span className="item-text">
                    <strong>{author}</strong>
                    <small>{m.file_name ? `📎 ${m.file_name}${preview && preview !== `Файл: ${m.file_name}` ? ` — ${preview}` : ""}` : preview}</small>
                  </span>
                  <span className="metadata">{t}</span>
                </button>
              );
            })}
          </div>
        </div>
        <footer className="modal-foot">
          <p id="message-search-summary" role="status" aria-live="polite">
            {!query.trim()
              ? "Локальный E2EE поиск по открытой переписке"
              : results.length
                ? `Найдено: ${results.length}`
                : "Ничего не найдено"}
          </p>
          <div className="actions">
            <button type="button" className="secondary" onClick={onClose}>
              Отмена
            </button>
            <button
              type="button"
              className="primary"
              id="search-go"
              disabled={results.length === 0}
              onClick={() => {
                if (results[0]) {
                  onClose();
                  onJumpToMessage(results[0]);
                }
              }}
            >
              Перейти
            </button>
          </div>
        </footer>
      </section>
    </StudioDialog>
  );
}

/* ---------------- 6. COMMAND PALETTE DIALOG (Ctrl+K) ---------------- */
export interface PaletteCommand {
  id: string;
  group: string;
  title: string;
  detail: string;
  icon: string;
  keys: string;
  run: () => void;
}

export function PaletteDialog({
  open,
  onClose,
  commands,
}: {
  open: boolean;
  onClose: () => void;
  commands: PaletteCommand[];
}) {
  const [query, setQuery] = useState("");
  const [selectedIdx, setSelectedIdx] = useState(0);
  const inputRef = useRef<HTMLInputElement | null>(null);

  useEffect(() => {
    if (open) {
      setQuery("");
      setSelectedIdx(0);
      setTimeout(() => inputRef.current?.focus(), 20);
    }
  }, [open]);

  const filtered = useMemo(() => {
    const parts = query.trim().toLocaleLowerCase("ru").replace(/ё/g, "е").split(/\s+/).filter(Boolean);
    if (parts.length === 0) return commands.slice(0, 18);
    return commands.filter((c) => {
      const hay = `${c.title} ${c.detail} ${c.keys}`.toLocaleLowerCase("ru").replace(/ё/g, "е");
      return parts.every((p) => hay.includes(p));
    });
  }, [commands, query]);

  useEffect(() => {
    setSelectedIdx(0);
  }, [query]);

  const grouped = useMemo(() => {
    const map = new Map<string, Array<{ cmd: PaletteCommand; flatIdx: number }>>();
    filtered.forEach((cmd, flatIdx) => {
      const list = map.get(cmd.group) || [];
      list.push({ cmd, flatIdx });
      map.set(cmd.group, list);
    });
    return Array.from(map.entries());
  }, [filtered]);

  return (
    <StudioDialog id="palette-dialog" open={open} onClose={onClose} labelledBy="palette-title">
      <section className="modal">
        <h3 id="palette-title" className="palette-sr">Командная палитра</h3>
        <div className="palette-search">
          <TIcon id="search" />
          <input
            ref={inputRef}
            id="palette-query"
            type="text"
            role="combobox"
            aria-controls="palette-rows"
            aria-expanded={filtered.length > 0}
            aria-autocomplete="list"
            aria-label="Поиск действий, каналов и модулей"
            placeholder="Действие, канал, голос или модуль…"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "ArrowDown") {
                e.preventDefault();
                setSelectedIdx((i) => (filtered.length ? (i + 1) % filtered.length : 0));
              } else if (e.key === "ArrowUp") {
                e.preventDefault();
                setSelectedIdx((i) => (filtered.length ? (i - 1 + filtered.length) % filtered.length : 0));
              } else if (e.key === "Enter" && filtered[selectedIdx]) {
                e.preventDefault();
                const cmd = filtered[selectedIdx];
                onClose();
                cmd.run();
              }
            }}
          />
          <button type="button" className="x" aria-label="Закрыть команды" onClick={onClose}>
            <TIcon id="studio-x" />
          </button>
        </div>
        <div className="palette-rows" id="palette-rows" role="listbox" aria-label="Подходящие команды">
          {grouped.map(([label, entries]) => (
            <div key={label} className="palette-group" role="group" aria-label={label}>
              <span className="group-caption">{label}</span>
              {entries.map(({ cmd, flatIdx }) => (
                <div
                  key={cmd.id}
                  className="palette-row"
                  role="option"
                  aria-selected={flatIdx === selectedIdx}
                  onMouseEnter={() => setSelectedIdx(flatIdx)}
                  onClick={() => {
                    onClose();
                    cmd.run();
                  }}
                >
                  <span className="item-icon"><TIcon id={cmd.icon} /></span>
                  <span className="palette-copy">
                    <span className="palette-title">{cmd.title}</span>
                    <span className="palette-detail">{cmd.detail}</span>
                  </span>
                  <span className="palette-key" aria-hidden="true">↵</span>
                </div>
              ))}
            </div>
          ))}
          {filtered.length === 0 && (
            <p className="palette-empty">Ничего не найдено. Попробуйте другой запрос.</p>
          )}
        </div>
        <footer className="modal-foot palette-foot">
          <p id="palette-count" role="status" aria-live="polite">
            {filtered.length ? `Найдено: ${filtered.length}` : "Нет результатов"}
          </p>
          <div className="actions" aria-hidden="true">
            <span><kbd className="palette-key">↑↓</kbd> выбор</span>
            <span><kbd className="palette-key">↵</kbd> открыть</span>
            <span><kbd className="palette-key">Esc</kbd> закрыть</span>
          </div>
        </footer>
      </section>
    </StudioDialog>
  );
}

/* ---------------- 7. GIF DIALOG (HC-19 COMPACT 480x485 + REAL /api/giphy) ---------------- */
export function GifDialog({
  open,
  onClose,
  apiFetch,
  onSelectGifUrl,
  onUploadLocalGif,
}: {
  open: boolean;
  onClose: () => void;
  apiFetch: (path: string, opts?: RequestInit, tok?: string) => Promise<Record<string, unknown>>;
  onSelectGifUrl: (url: string) => void;
  onUploadLocalGif: (file: File) => void;
}) {
  const [q, setQ] = useState("");
  const [items, setItems] = useState<Array<{ id: string; title: string; url: string; preview?: string }>>([]);
  const [loading, setLoading] = useState(false);
  const [errMsg, setErrMsg] = useState<string | null>(null);
  const localRef = useRef<HTMLInputElement | null>(null);
  const inputRef = useRef<HTMLInputElement | null>(null);

  useEffect(() => {
    if (!open) return;
    setTimeout(() => inputRef.current?.focus({ preventScroll: true }), 25);
    let alive = true;
    const timer = setTimeout(async () => {
      setLoading(true);
      setErrMsg(null);
      try {
        const res = await apiFetch(`/api/giphy?q=${encodeURIComponent(q.trim())}`);
        if (!alive) return;
        const arr = Array.isArray(res.items) ? (res.items as Array<{ id: string; title: string; url: string; preview?: string }>) : [];
        setItems(arr);
      } catch (err) {
        if (alive) {
          setItems([]);
          setErrMsg(err instanceof Error ? err.message : "Не удалось загрузить каталог GIF");
        }
      } finally {
        if (alive) setLoading(false);
      }
    }, 180);
    return () => {
      alive = false;
      clearTimeout(timer);
    };
  }, [open, q, apiFetch]);

  return (
    <StudioDialog id="gif-dialog" open={open} onClose={onClose} compact labelledBy="gif-dialog-heading">
      <section className="modal">
        <header className="modal-head">
          <div className="modal-heading">
            <span className="item-icon"><TIcon id="studio-photo" /></span>
            <div>
              <h3 id="gif-dialog-heading">GIF</h3>
              <p>Выберите GIF для открытой переписки.</p>
            </div>
          </div>
          <button type="button" className="x" aria-label="Закрыть окно" onClick={onClose}>
            <TIcon id="studio-x" />
          </button>
        </header>
        <div className="modal-body">
          <label className="pattern">
            <TIcon id="search" />
            <input
              ref={inputRef}
              type="search"
              aria-label="Поиск GIF"
              placeholder="Найти GIF…"
              value={q}
              onChange={(e) => setQ(e.target.value)}
            />
          </label>
          <div id="gif-grid" role="list" aria-label="Список GIF">
            {items.map((g, idx) => {
              const title = (g.title || "").trim() || `GIF ${idx + 1}`;
              return (
                <button
                  key={g.id || g.url}
                  type="button"
                  role="listitem"
                  className="gif-choice"
                  aria-label={`Отправить GIF: ${title}`}
                  onClick={() => {
                    onSelectGifUrl(g.url);
                    onClose();
                  }}
                >
                  <span className="gif-choice-thumb">
                    <img src={g.preview || g.url} alt={title} loading="lazy" draggable={false} />
                  </span>
                  <strong>{title}</strong>
                </button>
              );
            })}
          </div>
          {errMsg && (
            <p id="gif-error" className="empty" role="status">
              {errMsg}
            </p>
          )}
          {!loading && !errMsg && items.length === 0 && <p className="empty">GIF не найдены.</p>}
          <input
            ref={localRef}
            id="gif-local"
            type="file"
            accept="image/gif,.gif"
            hidden
            onChange={(e) => {
              const f = e.target.files?.[0];
              if (f) {
                onUploadLocalGif(f);
                onClose();
              }
              e.target.value = "";
            }}
          />
        </div>
        <footer className="modal-foot">
          <p>{loading ? "Загрузка…" : "Giphy и локальный файл"}</p>
          <div className="actions">
            <button type="button" className="secondary modal-close-mobile" onClick={onClose}>
              Закрыть
            </button>
            <button type="button" className="primary" id="gif-local-button" onClick={() => localRef.current?.click()}>
              Выбрать GIF с устройства
            </button>
          </div>
        </footer>
      </section>
    </StudioDialog>
  );
}

/* ---------------- 8. MEDIA VIEWER DIALOG ---------------- */
export function MediaViewerDialog({
  media,
  onClose,
}: {
  media: { url: string; name: string } | null;
  onClose: () => void;
}) {
  return (
    <StudioDialog id="media-viewer" open={Boolean(media)} onClose={onClose} compact labelledBy="media-viewer-heading">
      {media && (
        <section className="modal">
          <header className="modal-head">
            <div className="modal-heading">
              <span className="item-icon"><TIcon id="studio-photo" /></span>
              <div>
                <h3 id="media-viewer-heading">Просмотр вложения</h3>
                <p>Расшифрованное E2EE изображение.</p>
              </div>
            </div>
            <button type="button" className="x" aria-label="Закрыть окно" onClick={onClose}>
              <TIcon id="studio-x" />
            </button>
          </header>
          <div className="modal-body studio-media">
            <img id="media-full" src={media.url} alt={media.name} draggable={false} />
          </div>
          <footer className="modal-foot">
            <p id="studio-media-caption">{media.name}</p>
            <div className="actions">
              <a className="secondary" href={media.url} download={media.name} style={{ textDecoration: "none" }}>
                Скачать
              </a>
              <button type="button" className="secondary modal-close-mobile" onClick={onClose}>
                Закрыть
              </button>
            </div>
          </footer>
        </section>
      )}
    </StudioDialog>
  );
}

/* ---------------- 9. VOICE ROOM PARTICIPANTS DIALOG ---------------- */
export function VoiceRoomDialog({
  room,
  participants,
  members,
  selfUserId,
  onJoin,
  onClose,
}: {
  room: Channel | null;
  participants: VoiceParticipant[];
  members: Member[];
  selfUserId: string;
  onJoin: (channelId: string) => void;
  onClose: () => void;
}) {
  return (
    <StudioDialog id="voice-dialog" open={Boolean(room)} onClose={onClose} compact labelledBy="voice-dialog-heading">
      {room && (
        <section className="modal">
          <header className="modal-head">
            <div className="modal-heading">
              <span className="item-icon"><TIcon id="mic" /></span>
              <div>
                <h3 id="voice-dialog-heading">
                  <span id="voice-dialog-title">
                    {room.name} · {participants.length}
                  </span>
                </h3>
                <p>Участники голосового канала (макс. {room.max_participants || 10}).</p>
              </div>
            </div>
            <button type="button" className="x" aria-label="Закрыть окно" onClick={onClose}>
              <TIcon id="studio-x" />
            </button>
          </header>
          <div className="modal-body">
            <ul id="voice-dialog-list">
              {participants.length === 0 && <li>Сейчас никого нет</li>}
              {participants.map((p) => {
                const mem = members.find((m) => m.user_id === p.user_id);
                return (
                  <li key={p.device_id}>
                    <TemplateAvatar member={mem} className="voice-avatar" speaking={p.speaking} />
                    <span>
                      {memberDisplayName(mem, p.user_id.slice(0, 8))}
                      {p.user_id === selfUserId ? " (Вы)" : ""}
                    </span>
                  </li>
                );
              })}
            </ul>
          </div>
          <footer className="modal-foot">
            <p>Go-SFU голосовой канал</p>
            <div className="actions">
              <button type="button" className="secondary modal-close-mobile" onClick={onClose}>
                Закрыть
              </button>
              <button
                type="button"
                className="primary"
                onClick={() => {
                  onJoin(room.channel_id);
                  onClose();
                }}
              >
                Войти в комнату
              </button>
            </div>
          </footer>
        </section>
      )}
    </StudioDialog>
  );
}

/* ---------------- 10. CREATE CHANNEL (TEXT OR VOICE) DIALOG ---------------- */
export function CreateChannelDialog({
  open,
  defaultKind,
  onClose,
  onCreate,
}: {
  open: boolean;
  defaultKind: "text" | "voice";
  onClose: () => void;
  onCreate: (name: string, kind: "text" | "voice", maxParticipants: number) => Promise<void>;
}) {
  const [name, setName] = useState("");
  const [kind, setKind] = useState<"text" | "voice">(defaultKind);
  const [maxP, setMaxP] = useState(10);
  const [saving, setSaving] = useState(false);

  useEffect(() => {
    if (open) {
      setName("");
      setKind(defaultKind);
      setMaxP(10);
    }
  }, [open, defaultKind]);

  return (
    <StudioDialog id="create-channel-dialog" open={open} onClose={onClose} compact labelledBy="create-channel-heading">
      <section className="modal">
        <header className="modal-head">
          <div className="modal-heading">
            <span className="item-icon"><TIcon id={kind === "voice" ? "phone" : "hash"} /></span>
            <div>
              <h3 id="create-channel-heading">
                {kind === "voice" ? "Новый голосовой канал" : "Новый текстовый канал"}
              </h3>
              <p>Будет доступен участникам рабочего пространства.</p>
            </div>
          </div>
          <button type="button" className="x" aria-label="Закрыть окно" onClick={onClose}>
            <TIcon id="studio-x" />
          </button>
        </header>
        <form
          onSubmit={async (e) => {
            e.preventDefault();
            if (!name.trim()) return;
            setSaving(true);
            try {
              await onCreate(name.trim(), kind, maxP);
              onClose();
            } finally {
              setSaving(false);
            }
          }}
        >
          <div className="modal-body">
            <label className="field">
              Тип канала
              <select
                className="control-select"
                value={kind}
                onChange={(e) => setKind(e.target.value as "text" | "voice")}
              >
                <option value="text">Текстовый канал (#)</option>
                <option value="voice">Голосовой канал (SFU)</option>
              </select>
            </label>
            <label className="field">
              Название
              <input
                required
                maxLength={32}
                placeholder={kind === "voice" ? "Переговорная" : "обсуждение"}
                value={name}
                onChange={(e) => setName(e.target.value)}
              />
            </label>
            {kind === "voice" && (
              <label className="field">
                Максимум участников (2–10)
                <input
                  type="number"
                  min={2}
                  max={10}
                  value={maxP}
                  onChange={(e) => setMaxP(Math.max(2, Math.min(10, Number(e.target.value) || 10)))}
                />
              </label>
            )}
          </div>
          <footer className="modal-foot">
            <p>{kind === "voice" ? "Многопользовательский SFU" : "E2EE текстовый канал"}</p>
            <div className="actions">
              <button type="button" className="secondary" onClick={onClose}>
                Отмена
              </button>
              <button type="submit" className="primary" disabled={saving || !name.trim()}>
                {saving ? "Создание…" : "Создать"}
              </button>
            </div>
          </footer>
        </form>
      </section>
    </StudioDialog>
  );
}

/* ---------------- 11. GRAPHITE THREAD DIALOG (HC-09) ---------------- */
export function ThreadDialog({
  rootMessage,
  replies,
  members,
  onSendReply,
  onClose,
}: {
  rootMessage: ChatMessage | null;
  replies: ChatMessage[];
  members: Member[];
  onSendReply: (rootMessageId: string, text: string) => Promise<void>;
  onClose: () => void;
}) {
  const [text, setText] = useState("");
  const [sending, setSending] = useState(false);

  useEffect(() => {
    setText("");
  }, [rootMessage?.message_id]);

  return (
    <StudioDialog id="thread-dialog" open={Boolean(rootMessage)} onClose={onClose} compact labelledBy="thread-dialog-heading">
      {rootMessage && (
        <section className="modal">
          <header className="modal-head">
            <div className="modal-heading">
              <span className="item-icon"><TIcon id="hash" /></span>
              <div>
                <h3 id="thread-dialog-heading">Тред ({replies.length})</h3>
                <p>Ответы связаны с выбранным сообщением (E2EE).</p>
              </div>
            </div>
            <button type="button" className="x" aria-label="Закрыть тред" onClick={onClose}>
              <TIcon id="studio-x" />
            </button>
          </header>
          <div className="modal-body">
            <div className="ctx-sheet-intro">
              <strong>
                {memberDisplayName(
                  members.find((m) => m.user_id === rootMessage.sender_user_id),
                  "Участник",
                )}
              </strong>
              <div>{formatMessagePreview(rootMessage, members)}</div>
            </div>
            <div className="ctx-sheet-list" style={{ marginBottom: "10px" }}>
              {replies.length === 0 ? (
                <p className="empty">Пока нет ответов в треде.</p>
              ) : (
                replies.map((r) => (
                  <div key={r.message_id} className="ctx-sheet-item">
                    <div>{formatMessagePreview(r, members)}</div>
                    <small>
                      {memberDisplayName(
                        members.find((m) => m.user_id === r.sender_user_id),
                        "Участник",
                      )}{" "}
                      ·{" "}
                      {new Date(r.created_at * 1000).toLocaleTimeString("ru-RU", {
                        hour: "2-digit",
                        minute: "2-digit",
                      })}
                    </small>
                  </div>
                ))
              )}
            </div>
            <form
              className="ctx-sheet-form"
              onSubmit={async (e) => {
                e.preventDefault();
                const clean = text.trim();
                if (!clean || sending) return;
                setSending(true);
                try {
                  await onSendReply(rootMessage.message_id, clean);
                  setText("");
                } finally {
                  setSending(false);
                }
              }}
            >
              <label>
                Ответ в тред
                <textarea
                  rows={2}
                  required
                  maxLength={2000}
                  placeholder="Напишите ответ…"
                  value={text}
                  onChange={(e) => setText(e.target.value)}
                />
              </label>
              <button type="submit" className="primary ctx-sheet-action" disabled={sending || !text.trim()}>
                {sending ? "Отправка…" : "Ответить"}
              </button>
            </form>
          </div>
          <footer className="modal-foot">
            <p>Сквозное шифрование E2EE</p>
            <div className="actions">
              <button type="button" className="secondary modal-close-mobile" onClick={onClose}>
                Закрыть
              </button>
            </div>
          </footer>
        </section>
      )}
    </StudioDialog>
  );
}

/* ---------------- 12. INVITE MEMBER DIALOG (HC-14) ---------------- */
export function InviteDialog({
  open,
  isAdmin,
  apiFetch,
  onCopyText,
  onClose,
}: {
  open: boolean;
  isAdmin: boolean;
  apiFetch: (path: string, opts?: RequestInit, tok?: string) => Promise<Record<string, unknown>>;
  onCopyText: (text: string) => Promise<void> | void;
  onClose: () => void;
}) {
  const [inviteCode, setInviteCode] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (!open) return;
    setInviteCode(null);
    setError(null);
  }, [open]);

  const generateInvite = async () => {
    setBusy(true);
    setError(null);
    try {
      const res = await apiFetch("/api/invites", { method: "POST" });
      const code = String(res.invite_code || res.code || "");
      if (!code) throw new Error("Сервер не вернул код приглашения");
      setInviteCode(code);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Не удалось создать приглашение");
    } finally {
      setBusy(false);
    }
  };

  return (
    <StudioDialog id="invite-dialog" open={open} onClose={onClose} compact labelledBy="invite-dialog-heading">
      <section className="modal">
        <header className="modal-head">
          <div className="modal-heading">
            <span className="item-icon"><TIcon id="people" /></span>
            <div>
              <h3 id="invite-dialog-heading">Пригласить участника</h3>
              <p>Одноразовый код приглашения для защищённой регистрации.</p>
            </div>
          </div>
          <button type="button" className="x" aria-label="Закрыть приглашение" onClick={onClose}>
            <TIcon id="studio-x" />
          </button>
        </header>
        <div className="modal-body">
          {!isAdmin ? (
            <p className="ctx-sheet-intro">
              Создавать одноразовые коды приглашения могут только администраторы рабочего пространства.
            </p>
          ) : (
            <>
              <p className="ctx-sheet-intro">
                Сгенерируйте одноразовый код и передайте его новому участнику. После активации участник привяжет TOTP и получит E2EE-ключи.
              </p>
              {inviteCode && (
                <div
                  style={{
                    display: "flex",
                    alignItems: "center",
                    gap: "8px",
                    padding: "10px 12px",
                    borderRadius: "8px",
                    background: "rgba(255,255,255,.07)",
                    marginBottom: "8px",
                  }}
                >
                  <code style={{ flex: 1, fontFamily: '"Geist Mono Local", monospace', fontSize: "14px", color: "#9dc4ef" }}>
                    {inviteCode}
                  </code>
                  <button type="button" className="secondary" onClick={() => void onCopyText(inviteCode)}>
                    Копировать
                  </button>
                </div>
              )}
              {error && (
                <p className="empty" style={{ color: "#f3a8aa" }} role="status">
                  {error}
                </p>
              )}
            </>
          )}
        </div>
        <footer className="modal-foot">
          <p>HyperCord Invite</p>
          <div className="actions">
            <button type="button" className="secondary modal-close-mobile" onClick={onClose}>
              Закрыть
            </button>
            {isAdmin && (
              <button type="button" className="primary" disabled={busy} onClick={() => void generateInvite()}>
                {busy ? "Создание…" : inviteCode ? "Новый код" : "Создать код"}
              </button>
            )}
          </div>
        </footer>
      </section>
    </StudioDialog>
  );
}

/* ---------------- 13. KEYBOARD SHORTCUTS DIALOG (HC-14) ---------------- */
export function ShortcutsDialog({ open, onClose }: { open: boolean; onClose: () => void }) {
  const rows: Array<[string, string]> = [
    ["Ctrl + K / ⌘ + K", "Открыть командную палитру и быстрый переход"],
    ["Enter / Shift + Enter", "Отправить сообщение / перенос строки"],
    ["Shift + F10", "Открыть контекстное меню выбранного элемента"],
    ["Escape", "Закрыть окно, меню или отменить перетаскивание границы"],
    ["Стрелки на разделителе", "Изменить ширину/высоту панели (Shift — крупный шаг, Home — сброс)"],
    ["Стрелки на окне звонка PiP", "Сдвинуть PiP-окно (Shift + стрелка — примагнитить к краю, Home — сброс)"],
    ["V (в звонке)", "Push-to-Talk (при включённой рации в настройках)"],
  ];
  return (
    <StudioDialog id="shortcuts-dialog" open={open} onClose={onClose} compact labelledBy="shortcuts-dialog-heading">
      <section className="modal">
        <header className="modal-head">
          <div className="modal-heading">
            <span className="item-icon"><TIcon id="tune" /></span>
            <div>
              <h3 id="shortcuts-dialog-heading">Горячие клавиши</h3>
              <p>Быстрая навигация и управление с клавиатуры.</p>
            </div>
          </div>
          <button type="button" className="x" aria-label="Закрыть горячие клавиши" onClick={onClose}>
            <TIcon id="studio-x" />
          </button>
        </header>
        <div className="modal-body">
          <div className="ctx-sheet-list">
            {rows.map(([keys, desc]) => (
              <div
                key={keys}
                className="ctx-sheet-item"
                style={{ display: "flex", alignItems: "center", justifyContent: "space-between", gap: "10px" }}
              >
                <span style={{ fontSize: "12.5px" }}>{desc}</span>
                <kbd className="palette-key" style={{ flex: "none" }}>
                  {keys}
                </kbd>
              </div>
            ))}
          </div>
        </div>
        <footer className="modal-foot">
          <p>Доступно на десктопе</p>
          <div className="actions">
            <button type="button" className="secondary modal-close-mobile" onClick={onClose}>
              Закрыть
            </button>
          </div>
        </footer>
      </section>
    </StudioDialog>
  );
}

"use client";

import React, { useCallback, useEffect, useRef, useState } from "react";
import dynamic from "next/dynamic";
import type { ClientSettings } from "@/components/SettingsModal";
import type { TelemetryPoint } from "@/components/ServerMonitorModal";
import type { ServerMetricsState } from "@/hooks/useWebSocketConnection";
import type { AdminChannelOption, AdminMemberOption } from "@/lib/mcp-admin";
import type { UserPermissions } from "@/lib/chat-types";
import { fetchActiveDevices, type ActiveDevice } from "@/lib/device-sessions";
import { logger, type LogLevel } from "@/lib/logger";
import { formatPttKeyLabel } from "@/lib/push-to-talk";
import { formatBytes } from "@/lib/app-types";
import { StudioDialog, type TemplateUIPrefs } from "./TemplateDialogs";
import { TIcon } from "./TemplateIcons";

const SecurityV2Panel = dynamic(
  () => import("@/components/SecurityV2Panel").then((m) => m.SecurityV2Panel),
  { ssr: false },
);
const AdminMcpKeysTab = dynamic(
  () => import("@/components/AdminMcpKeysTab").then((m) => m.AdminMcpKeysTab),
  { ssr: false },
);
const AdminBotsTab = dynamic(
  () => import("@/components/AdminBotsTab").then((m) => m.AdminBotsTab),
  { ssr: false },
);

export type UnifiedSettingsTab =
  | "appearance"
  | "messages"
  | "notifications"
  | "media"
  | "security"
  | "monitor"
  | "mcp";

export interface TemplateSettingsDialogProps {
  open: boolean;
  initialTab?: UnifiedSettingsTab;
  onClose: () => void;
  uiPrefs: TemplateUIPrefs;
  onSaveUiPrefs: (next: TemplateUIPrefs) => void;
  clientSettings: ClientSettings;
  onUpdateClientSettings: (next: ClientSettings) => void;
  onResetLayoutSizes: () => void;
  layoutResetStatus: string;
  // Security / Devices / Admin context
  token?: string;
  userId: string;
  username: string;
  role: string;
  safetyCodeStr?: string;
  currentEpoch?: number;
  members?: AdminMemberOption[];
  channels?: AdminChannelOption[];
  blobNamesMap?: Record<string, string>;
  onGrantMcpKeyRoomKeys?: (keyId: string, e2eePubkeyB64: string) => Promise<number>;
  onGrantBotRoomKeys?: (botUserId: string, identityPubkeyB64: string) => Promise<number>;
  onMembersChanged?: () => Promise<void> | void;
  onReissueRoomKey?: () => Promise<void>;
  onSavePqcSeed?: (seed64: Uint8Array) => Promise<void>;
  onLogout?: () => void;
  // Admin Monitor context
  wsConnected?: boolean;
  pingMs?: number | null;
  packetLossPct?: number;
  serverMetrics?: ServerMetricsState | null;
  clientVersion?: string;
  telemetryHistory?: TelemetryPoint[];
}

function formatUptime(sec: number): string {
  const s = Math.max(0, Math.floor(sec));
  const d = Math.floor(s / 86400);
  const h = Math.floor((s % 86400) / 3600);
  const m = Math.floor((s % 3600) / 60);
  if (d > 0) return `${d}д ${h}ч`;
  if (h > 0) return `${h}ч ${m}м`;
  return `${m}м ${s % 60}с`;
}

function MiniSparkline({ title, unit, values, stroke }: { title: string; unit: string; values: number[]; stroke: string }) {
  const safe = values.length > 0 ? values : [0];
  const latest = safe[safe.length - 1];
  const avg = safe.reduce((a, b) => a + b, 0) / safe.length;
  const maxVal = Math.max(1, ...safe);
  const w = 220;
  const h = 40;
  const stepX = safe.length > 1 ? w / (safe.length - 1) : w;
  const pts = safe.map((v, i) => {
    const x = safe.length > 1 ? i * stepX : w;
    const y = h - 4 - (Math.max(0, Math.min(maxVal, v)) / maxVal) * (h - 8);
    return `${x.toFixed(1)},${y.toFixed(1)}`;
  });
  const d = safe.length > 1 ? `M ${pts.join(" L ")}` : `M 0,${pts[0].split(",")[1]} L ${w},${pts[0].split(",")[1]}`;
  return (
    <div className="settings-card">
      <div className="settings-row" style={{ fontSize: "11.5px", marginBottom: "6px" }}>
        <strong style={{ color: "var(--ink)" }}>{title}</strong>
        <span style={{ color: "var(--sub)", fontFamily: '"Geist Mono Local", monospace' }}>
          {latest.toFixed(unit === "мс" ? 0 : 1)} {unit} · ср {avg.toFixed(unit === "мс" ? 0 : 1)}
        </span>
      </div>
      <svg viewBox={`0 0 ${w} ${h}`} style={{ width: "100%", height: "40px", overflow: "visible" }}>
        <path d={d} fill="none" stroke={stroke} strokeWidth={2} strokeLinecap="round" strokeLinejoin="round" />
      </svg>
    </div>
  );
}

/**
 * Unified Graphite Settings Dialog (`HC-07`, `HC-08`, `HC-14`, `HC-17`, `A3`).
 * Replaces both legacy `SettingsModal` and standalone `ServerMonitorModal`.
 * Top 3 v14 categories (`Интерфейс`, `Сообщения`, `Уведомления`) appear first,
 * followed by role-gated Graphite tabs (`Звонки и E2EE`, `Безопасность и устройства`,
 * admin-only `Монитор сервера` and `MCP и боты`).
 */
export function TemplateSettingsDialog({
  open,
  initialTab = "appearance",
  onClose,
  uiPrefs,
  onSaveUiPrefs,
  clientSettings,
  onUpdateClientSettings,
  onResetLayoutSizes,
  layoutResetStatus,
  token,
  userId,
  username,
  role,
  safetyCodeStr = "",
  currentEpoch = 1,
  members = [],
  channels = [],
  blobNamesMap = {},
  onGrantMcpKeyRoomKeys,
  onGrantBotRoomKeys,
  onMembersChanged,
  onReissueRoomKey,
  onSavePqcSeed,
  onLogout,
  wsConnected = true,
  pingMs = null,
  packetLossPct = 0,
  serverMetrics = null,
  clientVersion = "2.0.0",
  telemetryHistory = [],
}: TemplateSettingsDialogProps) {
  const isAdmin = role === "admin";

  const visibleTabs = [
    { id: "appearance" as const, label: "Интерфейс", icon: "tiles", group: "core" },
    { id: "messages" as const, label: "Сообщения", icon: "hash", group: "core" },
    { id: "notifications" as const, label: "Уведомления", icon: "bell", group: "core" },
    { id: "media" as const, label: "Звонки и E2EE", icon: "mic", group: "app" },
    { id: "security" as const, label: "Безопасность", icon: "pin", group: "app" },
    ...(isAdmin
      ? [
          { id: "monitor" as const, label: "Монитор сервера", icon: "tune", group: "admin" },
          { id: "mcp" as const, label: "MCP и боты", icon: "puzzle", group: "admin" },
        ]
      : []),
  ];

  const [tab, setTab] = useState<UnifiedSettingsTab>("appearance");
  const [capturingPtt, setCapturingPtt] = useState(false);
  const [savedNotice, setSavedNotice] = useState(false);
  const savedTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  const markSaved = useCallback(() => {
    setSavedNotice(true);
    if (savedTimerRef.current) clearTimeout(savedTimerRef.current);
    savedTimerRef.current = setTimeout(() => setSavedNotice(false), 1800);
  }, []);

  const commitUi = useCallback(
    (patch: Partial<TemplateUIPrefs>) => {
      const nextUi: TemplateUIPrefs = { ...uiPrefs, ...patch };
      onSaveUiPrefs(nextUi);
      if ("sounds" in patch || "compact" in patch) {
        onUpdateClientSettings({
          ...clientSettings,
          messageSounds: nextUi.sounds,
          chatMode: nextUi.compact ? "compact" : "cozy",
        });
      }
      markSaved();
    },
    [uiPrefs, clientSettings, onSaveUiPrefs, onUpdateClientSettings, markSaved],
  );

  const commitClient = useCallback(
    (patch: Partial<ClientSettings>) => {
      onUpdateClientSettings({ ...clientSettings, ...patch });
      markSaved();
    },
    [clientSettings, onUpdateClientSettings, markSaved],
  );

  useEffect(() => {
    return () => {
      if (savedTimerRef.current) clearTimeout(savedTimerRef.current);
    };
  }, []);

  // Media devices
  const [audioInputs, setAudioInputs] = useState<MediaDeviceInfo[]>([]);
  const [audioOutputs, setAudioOutputs] = useState<MediaDeviceInfo[]>([]);
  const [videoInputs, setVideoInputs] = useState<MediaDeviceInfo[]>([]);

  // Notifications permission
  const [notifyPerm, setNotifyPerm] = useState<string>("default");

  // Devices & Security
  const [activeDevices, setActiveDevices] = useState<ActiveDevice[]>([]);
  const [devicesLoading, setDevicesLoading] = useState(false);
  const [devicesError, setDevicesError] = useState<string | null>(null);
  const [revokingId, setRevokingId] = useState("");
  const [reissuing, setReissuing] = useState(false);

  // Admin MCP sub-tab (keys / bots / server files / user permissions)
  const [mcpSubTab, setMcpSubTab] = useState<"keys" | "bots" | "files" | "users">("keys");
  const [selectedPermUserId, setSelectedPermUserId] = useState<string>("");
  const [permSaving, setPermSaving] = useState(false);
  const [permStatusMsg, setPermStatusMsg] = useState<string | null>(null);
  const [serverFiles, setServerFiles] = useState<
    Array<{ blob_id: string; uploader_user_id: string; size: number; created_at: number }>
  >([]);
  const [serverFilesLoading, setServerFilesLoading] = useState(false);

  // Client logs (in Monitor tab)
  const [logEntries, setLogEntries] = useState(() => logger.getEntries());
  const tabBtnRefs = useRef<Record<string, HTMLButtonElement | null>>({});

  useEffect(() => {
    if (!open) return;
    const allowedIds = new Set<UnifiedSettingsTab>(visibleTabs.map((t) => t.id));
    setTab(allowedIds.has(initialTab) ? initialTab : "appearance");
    setCapturingPtt(false);
    setSavedNotice(false);
    if (typeof window !== "undefined" && "Notification" in window) {
      setNotifyPerm(Notification.permission);
    }
    setLogEntries([...logger.getEntries()]);
    return logger.subscribe(() => setLogEntries([...logger.getEntries()]));
  }, [open, initialTab, isAdmin]);

  // Enumerate media devices when opening Media tab
  useEffect(() => {
    if (!open || tab !== "media") return;
    const load = async () => {
      try {
        const list = await navigator.mediaDevices?.enumerateDevices();
        if (!list) return;
        setAudioInputs(list.filter((d) => d.kind === "audioinput"));
        setAudioOutputs(list.filter((d) => d.kind === "audiooutput"));
        setVideoInputs(list.filter((d) => d.kind === "videoinput"));
      } catch {}
    };
    void load();
  }, [open, tab]);

  // Load active devices when opening Security tab
  const loadDevices = useCallback(async () => {
    if (!token) return;
    setDevicesLoading(true);
    setDevicesError(null);
    try {
      setActiveDevices(await fetchActiveDevices(token));
    } catch (err) {
      setDevicesError(err instanceof Error ? err.message : "Не удалось загрузить устройства");
    } finally {
      setDevicesLoading(false);
    }
  }, [token]);

  useEffect(() => {
    if (open && tab === "security") void loadDevices();
  }, [open, tab, loadDevices]);

  // Load server files list when admin opens MCP -> files sub-tab
  const loadServerFiles = useCallback(async () => {
    if (!token || !isAdmin) return;
    setServerFilesLoading(true);
    try {
      const r = await fetch("/api/files", { headers: { Authorization: `Bearer ${token}` } });
      if (r.ok) {
        const d = await r.json();
        setServerFiles(Array.isArray(d.files) ? d.files : []);
      }
    } finally {
      setServerFilesLoading(false);
    }
  }, [token, isAdmin]);

  useEffect(() => {
    if (open && tab === "mcp" && mcpSubTab === "files" && isAdmin) {
      void loadServerFiles();
    }
  }, [open, tab, mcpSubTab, isAdmin, loadServerFiles]);

  // Push-to-Talk key capture (auto-saves immediately)
  useEffect(() => {
    if (!capturingPtt) return;
    const onKey = (e: KeyboardEvent) => {
      e.preventDefault();
      e.stopPropagation();
      if (e.key === "Escape") {
        setCapturingPtt(false);
        return;
      }
      commitClient({ pttKey: e.code });
      setCapturingPtt(false);
    };
    window.addEventListener("keydown", onKey, true);
    return () => window.removeEventListener("keydown", onKey, true);
  }, [capturingPtt, commitClient]);

  const handleTabKeyDown = (e: React.KeyboardEvent, idx: number) => {
    if (!["ArrowDown", "ArrowUp", "Home", "End"].includes(e.key)) return;
    e.preventDefault();
    const len = visibleTabs.length;
    const nextIdx =
      e.key === "Home"
        ? 0
        : e.key === "End"
          ? len - 1
          : e.key === "ArrowDown"
            ? (idx + 1) % len
            : (idx - 1 + len) % len;
    const nextTab = visibleTabs[nextIdx].id;
    setTab(nextTab);
    tabBtnRefs.current[nextTab]?.focus();
  };

  return (
    <StudioDialog id="settings-dialog" open={open} onClose={onClose} labelledBy="settings-title">
      <section className="modal">
        <header className="modal-head">
          <div className="modal-heading">
            <span className="item-icon">
              <TIcon id="tune" />
            </span>
            <div>
              <h3 id="settings-title">Настройки</h3>
              <p>Интерфейс, сообщения, уведомления и параметры HyperCord. Сохраняются в этом браузере автоматически.</p>
            </div>
          </div>
          <div className="modal-head-actions">
            <span
              className={`soft-badge settings-autosave-badge${savedNotice ? " is-saved" : ""}`}
              data-testid="settings-autosave-status"
              role="status"
              aria-live="polite"
            >
              {savedNotice ? "Сохранено" : "Автосохранение"}
            </span>
            <button type="button" className="x" aria-label="Закрыть настройки" onClick={onClose}>
              <TIcon id="studio-x" />
            </button>
          </div>
        </header>

        <div id="settings-form">
          <div className="modal-body settings-layout">
            <div className="settings-nav" role="tablist" aria-label="Категории настроек">
              {visibleTabs.map((item, idx) => {
                const prevGroup = idx > 0 ? visibleTabs[idx - 1].group : item.group;
                return (
                  <React.Fragment key={item.id}>
                    {prevGroup !== item.group && <hr className="settings-divider" />}
                    <button
                      ref={(el) => {
                        tabBtnRefs.current[item.id] = el;
                      }}
                      type="button"
                      className="settings-tab"
                      id={`settings-tab-${item.id}`}
                      role="tab"
                      aria-controls={`settings-panel-${item.id}`}
                      aria-selected={tab === item.id}
                      tabIndex={tab === item.id ? 0 : -1}
                      onClick={() => setTab(item.id)}
                      onKeyDown={(e) => handleTabKeyDown(e, idx)}
                    >
                      <TIcon id={item.icon} />
                      {item.label}
                    </button>
                  </React.Fragment>
                );
              })}
            </div>

            <div className="settings-content">
              {/* 1. ИНТЕРФЕЙС (v14 exact + Размеры панелей / Сбросить все) */}
              <section
                className="settings-panel"
                id="settings-panel-appearance"
                role="tabpanel"
                aria-labelledby="settings-tab-appearance"
                hidden={tab !== "appearance"}
              >
                <h4>Интерфейс</h4>
                <p>Плотность ленты и оформление переписки.</p>
                <label className="pref">
                  <span>
                    <strong>Компактная лента</strong>
                    <small>Уменьшает расстояние между строками.</small>
                  </span>
                  <input
                    id="profile-compact"
                    type="checkbox"
                    checked={uiPrefs.compact}
                    onChange={(e) => commitUi({ compact: e.target.checked })}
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
                    checked={uiPrefs.seasonal}
                    onChange={(e) => commitUi({ seasonal: e.target.checked })}
                  />
                </label>
                <label className="pref">
                  <span>
                    <strong>Плавная прокрутка</strong>
                    <small>Прокрутка колёсиком и переходы без рывков. Системное уменьшение движения имеет приоритет.</small>
                  </span>
                  <input
                    id="profile-smooth"
                    type="checkbox"
                    checked={uiPrefs.smoothScroll}
                    onChange={(e) => commitUi({ smoothScroll: e.target.checked })}
                  />
                </label>
                <div className="settings-layout-reset">
                  <span>
                    <strong>Размеры панелей</strong>
                    <small id="layout-reset-status" aria-live="polite">
                      {layoutResetStatus}
                    </small>
                  </span>
                  <button type="button" className="secondary" id="layout-reset" onClick={onResetLayoutSizes}>
                    Сбросить все
                  </button>
                </div>
              </section>

              {/* 2. СООБЩЕНИЯ (v14 exact) */}
              <section
                className="settings-panel"
                id="settings-panel-messages"
                role="tabpanel"
                aria-labelledby="settings-tab-messages"
                hidden={tab !== "messages"}
              >
                <h4>Сообщения</h4>
                <p>Управление отправкой в чатах.</p>
                <label className="pref">
                  <span>
                    <strong>Отправлять по Enter</strong>
                    <small>Shift + Enter оставляет перенос строки.</small>
                  </span>
                  <input
                    id="profile-enter"
                    type="checkbox"
                    checked={uiPrefs.enterToSend}
                    onChange={(e) => commitUi({ enterToSend: e.target.checked })}
                  />
                </label>
                <label className="pref">
                  <span>
                    <strong>Отправлять без уведомления по умолчанию</strong>
                    <small>Колокольчик в поле ввода меняет режим только для открытого чата.</small>
                  </span>
                  <input
                    id="profile-quiet"
                    type="checkbox"
                    checked={uiPrefs.quietByDefault}
                    onChange={(e) => commitUi({ quietByDefault: e.target.checked })}
                  />
                </label>
              </section>

              {/* 3. УВЕДОМЛЕНИЯ (v14 exact + real browser notification permission) */}
              <section
                className="settings-panel"
                id="settings-panel-notifications"
                role="tabpanel"
                aria-labelledby="settings-tab-notifications"
                hidden={tab !== "notifications"}
              >
                <h4>Уведомления</h4>
                <p>Предпочтения для входящих уведомлений и звуков.</p>
                <label className="pref">
                  <span>
                    <strong>Звуки уведомлений</strong>
                    <small>Воспроизводить звук при новых сообщениях.</small>
                  </span>
                  <input
                    id="profile-sounds"
                    type="checkbox"
                    checked={uiPrefs.sounds}
                    onChange={(e) => commitUi({ sounds: e.target.checked })}
                  />
                </label>
                <label className="pref">
                  <span>
                    <strong>Рингтон входящих звонков</strong>
                    <small>Звуковое оповещение при входящем P2P-вызове.</small>
                  </span>
                  <input
                    type="checkbox"
                    checked={clientSettings.callSounds}
                    onChange={(e) => commitClient({ callSounds: e.target.checked })}
                  />
                </label>
                <label className="pref">
                  <span>
                    <strong>Режим уведомлений о звонках</strong>
                    <small>Когда показывать системное оповещение о звонке.</small>
                  </span>
                  <select
                    className="settings-select"
                    value={clientSettings.callNotifyMode}
                    onChange={(e) =>
                      commitClient({
                        callNotifyMode: e.target.value as ClientSettings["callNotifyMode"],
                      })
                    }
                  >
                    <option value="always">Всегда</option>
                    <option value="foreground_only">Только в открытой вкладке</option>
                    <option value="never">Отключено</option>
                  </select>
                </label>
                <div className="settings-card">
                  <div className="settings-row">
                    <div>
                      <strong style={{ display: "block", fontSize: "12.5px" }}>Системные push-уведомления</strong>
                      <small style={{ color: "var(--sub)", fontSize: "11.5px" }}>
                        Статус браузера:{" "}
                        {notifyPerm === "granted"
                          ? "разрешены"
                          : notifyPerm === "denied"
                            ? "заблокированы в браузере"
                            : "не запрошены"}
                      </small>
                    </div>
                    {notifyPerm !== "granted" && (
                      <button
                        type="button"
                        className="secondary"
                        onClick={async () => {
                          if (typeof Notification !== "undefined") {
                            const res = await Notification.requestPermission();
                            setNotifyPerm(res);
                          }
                        }}
                      >
                        Разрешить
                      </button>
                    )}
                  </div>
                </div>
              </section>

              {/* 4. ЗВОНКИ И E2EE (Consolidated Graphite tab per A3) */}
              <section
                className="settings-panel"
                id="settings-panel-media"
                role="tabpanel"
                aria-labelledby="settings-tab-media"
                hidden={tab !== "media"}
              >
                <h4>Звонки и Media E2EE</h4>
                <p>Параметры голосовых комнат (Go-SFU), P2P-звонков и устройств.</p>
                <label className="pref">
                  <span>
                    <strong>Дополнительное Media E2EE v4</strong>
                    <small>Сквозное шифрование RTP-кадров с динамической ротацией ключей.</small>
                  </span>
                  <input
                    type="checkbox"
                    checked={clientSettings.mediaE2EE}
                    onChange={(e) => commitClient({ mediaE2EE: e.target.checked })}
                  />
                </label>
                <label className="pref">
                  <span>
                    <strong>Встроенный Go-SFU</strong>
                    <small>Многопользовательские голосовые каналы до 10 участников.</small>
                  </span>
                  <input
                    type="checkbox"
                    checked={clientSettings.sfuEnabled !== false}
                    onChange={(e) => commitClient({ sfuEnabled: e.target.checked })}
                  />
                </label>
                <label className="pref">
                  <span>
                    <strong>Push-to-Talk (рация)</strong>
                    <small>Передача голоса только при удержании клавиши.</small>
                  </span>
                  <div style={{ display: "flex", alignItems: "center", gap: "8px" }}>
                    <button
                      type="button"
                      className="secondary"
                      onClick={() => setCapturingPtt(true)}
                      title="Нажмите для смены клавиши"
                    >
                      {capturingPtt ? "Нажмите клавишу…" : formatPttKeyLabel(clientSettings.pttKey || "KeyV")}
                    </button>
                    <input
                      type="checkbox"
                      checked={Boolean(clientSettings.pushToTalk)}
                      onChange={(e) => commitClient({ pushToTalk: e.target.checked })}
                    />
                  </div>
                </label>
                <label className="pref">
                  <span>
                    <strong>Микрофон</strong>
                    <small>Источник аудио для звонков.</small>
                  </span>
                  <select
                    className="settings-select"
                    value={clientSettings.audioInputId}
                    onChange={(e) => commitClient({ audioInputId: e.target.value })}
                  >
                    <option value="">По умолчанию</option>
                    {audioInputs.map((d, i) => (
                      <option key={d.deviceId || i} value={d.deviceId}>
                        {d.label || `Микрофон ${i + 1}`}
                      </option>
                    ))}
                  </select>
                </label>
                <label className="pref">
                  <span>
                    <strong>Устройство вывода</strong>
                    <small>Динамики или наушники.</small>
                  </span>
                  <select
                    className="settings-select"
                    value={clientSettings.audioOutputId}
                    onChange={(e) => commitClient({ audioOutputId: e.target.value })}
                  >
                    <option value="">По умолчанию</option>
                    {audioOutputs.map((d, i) => (
                      <option key={d.deviceId || i} value={d.deviceId}>
                        {d.label || `Выход ${i + 1}`}
                      </option>
                    ))}
                  </select>
                </label>
                <label className="pref">
                  <span>
                    <strong>Камера</strong>
                    <small>Источник видео для видеозвонков.</small>
                  </span>
                  <select
                    className="settings-select"
                    value={clientSettings.videoInputId}
                    onChange={(e) => commitClient({ videoInputId: e.target.value })}
                  >
                    <option value="">По умолчанию</option>
                    {videoInputs.map((d, i) => (
                      <option key={d.deviceId || i} value={d.deviceId}>
                        {d.label || `Камера ${i + 1}`}
                      </option>
                    ))}
                  </select>
                </label>
                <label className="pref">
                  <span>
                    <strong>Эхоподавление и шумоподавление</strong>
                    <small>Автоматическая фильтрация микрофона (AEC / NS / AGC).</small>
                  </span>
                  <input
                    type="checkbox"
                    checked={clientSettings.echoCancellation && clientSettings.noiseSuppression}
                    onChange={(e) =>
                      commitClient({
                        echoCancellation: e.target.checked,
                        noiseSuppression: e.target.checked,
                        autoGainControl: e.target.checked,
                      })
                    }
                  />
                </label>
                <label className="pref">
                  <span>
                    <strong>Видеокодек</strong>
                    <small>Приоритетный кодек WebRTC.</small>
                  </span>
                  <select
                    className="settings-select"
                    value={clientSettings.videoCodec}
                    onChange={(e) =>
                      commitClient({
                        videoCodec: e.target.value as ClientSettings["videoCodec"],
                      })
                    }
                  >
                    <option value="auto">Авто</option>
                    <option value="AV1">AV1</option>
                    <option value="H264">H.264</option>
                    <option value="VP9">VP9</option>
                    <option value="VP8">VP8</option>
                  </select>
                </label>
                <label className="pref">
                  <span>
                    <strong>Звук при демонстрации экрана</strong>
                    <small>Захватывать системный звук при шаринге вкладки или экрана.</small>
                  </span>
                  <input
                    type="checkbox"
                    checked={clientSettings.screenAudio}
                    onChange={(e) => commitClient({ screenAudio: e.target.checked })}
                  />
                </label>
              </section>

              {/* 5. БЕЗОПАСНОСТЬ И УСТРОЙСТВА (Consolidated Graphite tab per A3) */}
              <section
                className="settings-panel"
                id="settings-panel-security"
                role="tabpanel"
                aria-labelledby="settings-tab-security"
                hidden={tab !== "security"}
              >
                <h4>Безопасность и устройства</h4>
                <p>Ключи E2EE, активные сессии, Passkey и коды восстановления.</p>

                <div className="settings-card">
                  <div className="settings-row">
                    <div>
                      <strong style={{ display: "block", fontSize: "12.5px" }}>
                        Ключ комнаты (Epoch #{currentEpoch})
                      </strong>
                      <small style={{ color: "var(--sub)", fontFamily: '"Geist Mono Local", monospace', fontSize: "11px" }}>
                        {safetyCodeStr || "Локальный E2EE ключ активен"}
                      </small>
                    </div>
                    {isAdmin && onReissueRoomKey && (
                      <button
                        type="button"
                        className="secondary"
                        disabled={reissuing}
                        onClick={async () => {
                          setReissuing(true);
                          try {
                            await onReissueRoomKey();
                          } finally {
                            setReissuing(false);
                          }
                        }}
                      >
                        {reissuing ? "Ротация…" : "Перевыпустить ключ"}
                      </button>
                    )}
                  </div>
                </div>

                <div className="settings-card">
                  <div className="settings-row" style={{ marginBottom: "6px" }}>
                    <strong style={{ fontSize: "12.5px" }}>Активные устройства ({activeDevices.length})</strong>
                    <button type="button" className="secondary" disabled={devicesLoading} onClick={() => void loadDevices()}>
                      Обновить
                    </button>
                  </div>
                  {devicesError && <p className="empty" style={{ color: "#f3a8aa" }}>{devicesError}</p>}
                  {activeDevices.map((dev) => (
                    <div
                      key={dev.device_id}
                      className="settings-row"
                      style={{ padding: "5px 0", borderTop: "1px solid rgba(255,255,255,.06)", fontSize: "12px" }}
                    >
                      <div style={{ minWidth: 0 }}>
                        <strong style={{ display: "block" }}>
                          {dev.device_name || "Устройство"}
                          {dev.is_current ? " (текущее)" : ""}
                        </strong>
                        <small style={{ color: "var(--sub)" }}>
                          Сессий: {dev.active_sessions} · {dev.device_id.slice(0, 12)}
                        </small>
                      </div>
                      {!dev.is_current && token && (
                        <button
                          type="button"
                          className="secondary"
                          disabled={revokingId === dev.device_id}
                          onClick={async () => {
                            setRevokingId(dev.device_id);
                            try {
                              await fetch(`/api/devices/${encodeURIComponent(dev.device_id)}`, {
                                method: "DELETE",
                                headers: { Authorization: `Bearer ${token}` },
                              });
                              await loadDevices();
                            } finally {
                              setRevokingId("");
                            }
                          }}
                        >
                          Отозвать
                        </button>
                      )}
                    </div>
                  ))}
                </div>

                {token && (
                  <div className="settings-card">
                    <SecurityV2Panel token={token} role={role} onSavePqcSeed={onSavePqcSeed} />
                  </div>
                )}

                {onLogout && (
                  <div className="settings-card">
                    <div className="settings-row">
                      <div>
                        <strong style={{ display: "block", fontSize: "12.5px" }}>Текущий аккаунт: @{username}</strong>
                        <small style={{ color: "var(--sub)", fontSize: "11.5px" }}>Завершить сессию в этом браузере.</small>
                      </div>
                      <button
                        type="button"
                        className="secondary"
                        style={{ color: "#f18a8e" }}
                        onClick={() => {
                          onClose();
                          onLogout();
                        }}
                      >
                        Выйти
                      </button>
                    </div>
                  </div>
                )}
              </section>

              {/* 6. МОНИТОР СЕРВЕРА (Admin-only consolidated Graphite tab per A3) */}
              {isAdmin && (
                <section
                  className="settings-panel"
                  id="settings-panel-monitor"
                  role="tabpanel"
                  aria-labelledby="settings-tab-monitor"
                  hidden={tab !== "monitor"}
                >
                  <h4>Монитор сервера и диагностика</h4>
                  <p>Телеметрия соединения, нагрузка сервера и локальные клиентские логи.</p>

                  <div style={{ display: "grid", gridTemplateColumns: "repeat(auto-fit, minmax(150px, 1fr))", gap: "8px", marginBottom: "8px" }}>
                    <div className="settings-card" style={{ marginBottom: 0 }}>
                      <small style={{ color: "var(--sub)", display: "block" }}>WebSocket</small>
                      <strong style={{ fontSize: "13px", color: wsConnected ? "#78cdb3" : "#f18a8e" }}>
                        {wsConnected ? `Онлайн (${pingMs ?? 0} мс)` : "Переподключение…"}
                      </strong>
                    </div>
                    <div className="settings-card" style={{ marginBottom: 0 }}>
                      <small style={{ color: "var(--sub)", display: "block" }}>Версия</small>
                      <strong style={{ fontSize: "13px" }}>
                        v{serverMetrics?.version || clientVersion} (клиент v{clientVersion})
                      </strong>
                    </div>
                    <div className="settings-card" style={{ marginBottom: 0 }}>
                      <small style={{ color: "var(--sub)", display: "block" }}>Потери WebRTC</small>
                      <strong style={{ fontSize: "13px" }}>{packetLossPct.toFixed(1)}%</strong>
                    </div>
                    {serverMetrics && (
                      <div className="settings-card" style={{ marginBottom: 0 }}>
                        <small style={{ color: "var(--sub)", display: "block" }}>Аптайм / Горутины</small>
                        <strong style={{ fontSize: "13px" }}>
                          {formatUptime(serverMetrics.uptime_sec || 0)} · {serverMetrics.goroutines || 0}
                        </strong>
                      </div>
                    )}
                  </div>

                  <MiniSparkline
                    title="Задержка WebSocket (RTT)"
                    unit="мс"
                    values={telemetryHistory.map((p) => p.pingMs)}
                    stroke="#89acd7"
                  />
                  <MiniSparkline
                    title="Доступность канала"
                    unit="%"
                    values={telemetryHistory.map((p) => p.available)}
                    stroke="#78cdb3"
                  />

                  <div className="settings-card">
                    <div className="settings-row" style={{ marginBottom: "8px" }}>
                      <strong style={{ fontSize: "12.5px" }}>Клиентский журнал ({logEntries.length})</strong>
                      <div style={{ display: "flex", gap: "6px", flexWrap: "wrap" }}>
                        {(["production", "debug", "verbose"] as LogLevel[]).map((lvl) => (
                          <button
                            key={lvl}
                            type="button"
                            className="filter-pill"
                            aria-pressed={clientSettings.logLevel === lvl}
                            onClick={() => {
                              logger.setMode(lvl);
                              commitClient({ logLevel: lvl });
                            }}
                          >
                            {lvl}
                          </button>
                        ))}
                        <button
                          type="button"
                          className="secondary"
                          onClick={() => {
                            const blob = new Blob([logger.exportText()], { type: "text/plain" });
                            const url = URL.createObjectURL(blob);
                            const a = document.createElement("a");
                            a.href = url;
                            a.download = `hypercord-logs-${Date.now()}.txt`;
                            a.click();
                            URL.revokeObjectURL(url);
                          }}
                        >
                          Экспорт
                        </button>
                      </div>
                    </div>
                    <pre
                      data-testid="logs-viewer"
                      style={{
                        margin: 0,
                        padding: "8px",
                        borderRadius: "6px",
                        background: "rgba(12,12,15,.65)",
                        fontSize: "10.5px",
                        fontFamily: '"Geist Mono Local", monospace',
                        maxHeight: "145px",
                        overflow: "auto",
                        whiteSpace: "pre-wrap",
                      }}
                    >
                      {logEntries.length === 0
                        ? "Записей пока нет…"
                        : logEntries
                            .slice(-60)
                            .map((e) => `${e.ts.slice(11, 23)} [${e.level.toUpperCase()}] [${e.category}] ${e.message}`)
                            .join("\n")}
                    </pre>
                  </div>
                </section>
              )}

              {/* 7. MCP И БОТЫ (Admin-only consolidated Graphite tab per A3) */}
              {isAdmin && (
                <section
                  className="settings-panel"
                  id="settings-panel-mcp"
                  role="tabpanel"
                  aria-labelledby="settings-tab-mcp"
                  hidden={tab !== "mcp"}
                >
                  <h4>MCP, боты и хранилище</h4>
                  <p>Управление API-ключами MCP, ботами и зашифрованными файлами сервера.</p>

                  <div className="filter-row" style={{ marginBottom: "10px" }}>
                    <button
                      type="button"
                      className="filter-pill"
                      aria-pressed={mcpSubTab === "keys"}
                      onClick={() => setMcpSubTab("keys")}
                    >
                      MCP-ключи
                    </button>
                    <button
                      type="button"
                      className="filter-pill"
                      aria-pressed={mcpSubTab === "bots"}
                      onClick={() => setMcpSubTab("bots")}
                    >
                      Боты
                    </button>
                    <button
                      type="button"
                      className="filter-pill"
                      aria-pressed={mcpSubTab === "files"}
                      onClick={() => setMcpSubTab("files")}
                    >
                      Файлы сервера
                    </button>
                    <button
                      type="button"
                      className="filter-pill"
                      data-testid="admin-subtab-permissions"
                      aria-pressed={mcpSubTab === "users"}
                      onClick={() => setMcpSubTab("users")}
                    >
                      Права пользователей
                    </button>
                  </div>

                  {mcpSubTab === "keys" && token && (
                    <AdminMcpKeysTab
                      token={token}
                      currentUserId={userId}
                      members={members}
                      channels={channels}
                      isOpen={open && tab === "mcp"}
                      onGrantMcpKeyRoomKeys={onGrantMcpKeyRoomKeys}
                    />
                  )}
                  {mcpSubTab === "bots" && token && (
                    <AdminBotsTab
                      token={token}
                      channels={channels}
                      isOpen={open && tab === "mcp"}
                      onGrantBotRoomKeys={onGrantBotRoomKeys}
                      onMembersChanged={onMembersChanged}
                    />
                  )}
                  {mcpSubTab === "files" && (
                    <div className="settings-card">
                      <div className="settings-row" style={{ marginBottom: "8px" }}>
                        <strong style={{ fontSize: "12.5px" }}>
                          Зашифрованные объекты ({serverFiles.length})
                        </strong>
                        <button
                          type="button"
                          className="secondary"
                          disabled={serverFilesLoading}
                          onClick={() => void loadServerFiles()}
                        >
                          Обновить
                        </button>
                      </div>
                      {serverFiles.length === 0 ? (
                        <p className="empty">Файлов на сервере нет.</p>
                      ) : (
                        serverFiles.slice(0, 40).map((f) => (
                          <div
                            key={f.blob_id}
                            className="settings-row"
                            style={{ padding: "5px 0", borderTop: "1px solid rgba(255,255,255,.06)", fontSize: "12px" }}
                          >
                            <span style={{ overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }}>
                              {blobNamesMap[f.blob_id] || f.blob_id.slice(0, 16)} · {formatBytes(f.size)}
                            </span>
                            {token && (
                              <button
                                type="button"
                                className="secondary"
                                style={{ color: "#f18a8e" }}
                                onClick={async () => {
                                  await fetch(`/api/files/${encodeURIComponent(f.blob_id)}`, {
                                    method: "DELETE",
                                    headers: { Authorization: `Bearer ${token}` },
                                  });
                                  await loadServerFiles();
                                }}
                              >
                                Удалить
                              </button>
                            )}
                          </div>
                        ))
                      )}
                    </div>
                  )}

                  {mcpSubTab === "users" && token && (
                    <div className="settings-card" data-testid="admin-user-permissions-panel">
                      <strong style={{ fontSize: "13px", display: "block", marginBottom: "8px" }}>
                        Настройка прав пользователей
                      </strong>
                      {(() => {
                        const humanMembers = members.filter((m) => !m.is_bot);
                        const activeTarget =
                          humanMembers.find((m) => m.user_id === selectedPermUserId) ||
                          humanMembers.find((m) => m.user_id !== userId) ||
                          humanMembers[0];
                        if (!activeTarget) {
                          return <p style={{ fontSize: "12px", opacity: 0.7 }}>Нет пользователей для настройки.</p>;
                        }
                        const isTargetAdmin = activeTarget.role === "admin";
                        const perms: UserPermissions = activeTarget.permissions || {
                          can_create_channels: isTargetAdmin,
                          can_delete_any_messages: isTargetAdmin,
                          can_edit_own_messages: true,
                          can_delete_own_messages: true,
                          can_pin_messages: true,
                          can_upload_files: true,
                          can_manage_kanban: true,
                          can_use_whiteboard: true,
                          can_use_voice: true,
                          can_use_p2p_calls: true,
                          can_trigger_fx: true,
                          can_use_shared_media: true,
                          can_install_client_plugins: true,
                        };
                        const PERM_ITEMS: Array<{ key: keyof UserPermissions; label: string; desc: string }> = [
                          { key: "can_create_channels", label: "Создание каналов", desc: "Может создавать текстовые и голосовые каналы" },
                          { key: "can_delete_any_messages", label: "Удаление чужих сообщений", desc: "Права модератора в доступных каналах" },
                          { key: "can_edit_own_messages", label: "Редактирование своих сообщений", desc: "Изменение отправленных сообщений" },
                          { key: "can_delete_own_messages", label: "Удаление своих сообщений", desc: "Удаление собственных сообщений" },
                          { key: "can_pin_messages", label: "Закрепление сообщений", desc: "Закрепление и открепление в каналах" },
                          { key: "can_upload_files", label: "Загрузка файлов", desc: "Отправка зашифрованных вложений на сервер" },
                          { key: "can_manage_kanban", label: "Управление Kanban", desc: "Создание, редактирование и удаление задач" },
                          { key: "can_use_whiteboard", label: "Интерактивная доска", desc: "Рисование и правка элементов доски" },
                          { key: "can_use_voice", label: "Голосовые каналы (SFU)", desc: "Вход в голосовые комнаты (отзыв сразу отключает)" },
                          { key: "can_use_p2p_calls", label: "Личные звонки P2P", desc: "Исходящие и входящие звонки 1-на-1" },
                          { key: "can_trigger_fx", label: "Эффекты и Soundpad", desc: "Слэш-эффекты и воспроизведение/загрузка звуков" },
                          { key: "can_use_shared_media", label: "Общий медиа-плеер", desc: "Загрузка и синхронизация видео/аудио" },
                          { key: "can_install_client_plugins", label: "Локальные клиентские плагины", desc: "Установка личных client-плагинов на свой клиент" },
                        ];
                        const patchUserPerms = async (body: Record<string, unknown>) => {
                          setPermSaving(true);
                          setPermStatusMsg(null);
                          try {
                            const res = await fetch(
                              `/api/admin/users/${encodeURIComponent(activeTarget.user_id)}/permissions`,
                              {
                                method: "PATCH",
                                headers: {
                                  Authorization: `Bearer ${token}`,
                                  "Content-Type": "application/json",
                                },
                                body: JSON.stringify(body),
                              },
                            );
                            if (!res.ok) {
                              const errData = await res.json().catch(() => ({}));
                              setPermStatusMsg(String(errData.error || `Ошибка ${res.status}`));
                            } else {
                              setPermStatusMsg("Права сохранены");
                              markSaved();
                              await onMembersChanged?.();
                            }
                          } catch {
                            setPermStatusMsg("Ошибка сети при сохранении прав");
                          } finally {
                            setPermSaving(false);
                          }
                        };
                        return (
                          <div style={{ display: "grid", gap: "10px" }}>
                            <div style={{ display: "flex", gap: "8px", flexWrap: "wrap", alignItems: "center" }}>
                              <select
                                className="control-select"
                                aria-label="Выбор пользователя для настройки прав"
                                value={activeTarget.user_id}
                                onChange={(e) => {
                                  setSelectedPermUserId(e.target.value);
                                  setPermStatusMsg(null);
                                }}
                                style={{ flex: "1 1 180px" }}
                              >
                                {humanMembers.map((m) => (
                                  <option key={m.user_id} value={m.user_id}>
                                    {m.display_name || m.username} (@{m.username}) · {m.role === "admin" ? "Админ" : "Участник"}
                                  </option>
                                ))}
                              </select>
                              <select
                                className="control-select"
                                aria-label="Роль пользователя"
                                value={activeTarget.role}
                                disabled={permSaving || activeTarget.user_id === userId}
                                onChange={(e) => void patchUserPerms({ role: e.target.value })}
                                style={{ width: "145px" }}
                              >
                                <option value="member">Участник</option>
                                <option value="admin">Администратор</option>
                              </select>
                            </div>
                            {isTargetAdmin && (
                              <p style={{ fontSize: "11.5px", color: "var(--sub)", margin: 0 }}>
                                Администратор автоматически обладает всеми правами. Чтобы настроить права точечно, выберите роль «Участник».
                              </p>
                            )}
                            <div style={{ display: "grid", gap: "6px" }}>
                              {PERM_ITEMS.map((item) => (
                                <label
                                  key={item.key}
                                  className="settings-row"
                                  style={{ cursor: isTargetAdmin ? "default" : "pointer", opacity: isTargetAdmin ? 0.65 : 1 }}
                                >
                                  <div>
                                    <strong style={{ fontSize: "12.5px", display: "block" }}>{item.label}</strong>
                                    <span style={{ fontSize: "11px", color: "var(--sub)" }}>{item.desc}</span>
                                  </div>
                                  <input
                                    type="checkbox"
                                    checked={Boolean(perms[item.key])}
                                    disabled={permSaving || isTargetAdmin}
                                    onChange={(e) =>
                                      void patchUserPerms({ permissions: { [item.key]: e.target.checked } })
                                    }
                                  />
                                </label>
                              ))}
                            </div>
                            {permStatusMsg && (
                              <p style={{ fontSize: "11.5px", color: "#78cdb3", margin: 0 }}>{permStatusMsg}</p>
                            )}
                          </div>
                        );
                      })()}
                    </div>
                  )}
                </section>
              )}
            </div>
          </div>
        </div>
      </section>
    </StudioDialog>
  );
}

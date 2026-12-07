import React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { DEFAULT_CLIENT_SETTINGS, type Channel, type SessionData } from "@/lib/app-types";
import type { ChatMessage, Member } from "@/lib/chat-types";
import { BUILTIN_MODULE_IDS, type ModuleState } from "@/modules/contracts";
import { clampLayoutSize, computeSideBounds, sanitizeLayoutSizes } from "@/hooks/useResizableLayout";
import { classifyFileCategory, TemplateFilesDialog } from "./TemplateFilesDialog";
import { TemplateSettingsDialog } from "./TemplateSettingsDialog";
import { GifDialog, PluginsDialog } from "./TemplateDialogs";
import { TemplateWorkspace } from "./TemplateWorkspace";
import { OnboardingView } from "@/components/OnboardingView";

const ADMIN_SESSION: SessionData = {
  token: "tok-admin",
  userId: "u-admin",
  username: "admin",
  role: "admin",
  deviceId: "dev-1",
  kekB64: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
  bundleVersion: 1,
  bundle: {
    v: 1,
    auth_seed: "seed1",
    identity_seed: "seed2",
    room_keys: { "1": "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA" },
  },
};

const MEMBER_SESSION: SessionData = {
  ...ADMIN_SESSION,
  userId: "u-bob",
  username: "bob",
  role: "member",
  deviceId: "dev-2",
};

const CHANNELS: Channel[] = [
  { channel_id: "general", name: "общий", kind: "text" },
  { channel_id: "voice-1", name: "Гостиная", kind: "voice", max_participants: 10 },
  { channel_id: "dm-bob", name: "Боб", kind: "dm", allowed_users: ["u-admin", "u-bob"], dm_peer_key: "u-admin:u-bob" },
];

const MEMBERS: Member[] = [
  {
    user_id: "u-admin",
    username: "admin",
    display_name: "Алиса",
    role: "admin",
    identity_pubkey: "pk-a",
    online: true,
    status_text: "",
    status_color: "#22c55e",
    online_device_ids: ["dev-1"],
  },
  {
    user_id: "u-bob",
    username: "bob",
    display_name: "Боб",
    bio: "Тестирование и релизы HyperCord.",
    role: "member",
    identity_pubkey: "pk-b",
    online: true,
    status_text: "В работе",
    status_color: "#22c55e",
    online_device_ids: ["dev-2"],
  },
];

const MODULES: ModuleState[] = [
  {
    module_id: BUILTIN_MODULE_IDS.WHITEBOARD,
    builtin: true,
    enabled: true,
    status: "active",
    kind: "hybrid",
    version: "2.0.0",
    manifest: {
      id: BUILTIN_MODULE_IDS.WHITEBOARD,
      name: "Whiteboard",
      version: "2.0.0",
      api_version: "2.0",
      kind: "hybrid",
      description: "Интерактивная доска",
      permissions: ["ui:rail", "server:ws"],
      entrypoints: { client: { slot: "modal", view_type: "builtin", builtin_view: "whiteboard" }, server: { ws_events: ["wb.upsert"] } },
    },
    settings: {},
    installed_at: 1,
    updated_at: 1,
  },
  {
    module_id: BUILTIN_MODULE_IDS.KANBAN,
    builtin: true,
    enabled: true,
    status: "active",
    kind: "hybrid",
    version: "2.0.0",
    manifest: {
      id: BUILTIN_MODULE_IDS.KANBAN,
      name: "Kanban",
      version: "2.0.0",
      api_version: "2.0",
      kind: "hybrid",
      description: "Доска задач",
      permissions: ["ui:rail", "server:kv"],
      entrypoints: { client: { slot: "modal", view_type: "builtin", builtin_view: "kanban" }, server: { actions: ["tasks.list"] } },
    },
    settings: {},
    installed_at: 1,
    updated_at: 1,
  },
  {
    module_id: BUILTIN_MODULE_IDS.TAMAGOTCHI,
    builtin: true,
    enabled: true,
    status: "active",
    kind: "hybrid",
    version: "2.0.0",
    manifest: {
      id: BUILTIN_MODULE_IDS.TAMAGOTCHI,
      name: "Тамагочи",
      version: "2.0.0",
      api_version: "2.0",
      kind: "hybrid",
      description: "Питомец",
      permissions: ["ui:rail"],
      entrypoints: { client: { slot: "widget", view_type: "builtin", builtin_view: "tamagotchi" }, server: { actions: ["status"] } },
    },
    settings: {},
    installed_at: 1,
    updated_at: 1,
  },
];

const DM_MESSAGES: ChatMessage[] = [
  {
    seq: 1,
    message_id: "m-file",
    channel_id: "dm-bob",
    sender_user_id: "u-bob",
    sender_device_id: "dev-2",
    key_epoch: 1,
    text: "Файл: report.pdf",
    file_blob_id: "blob-1",
    file_name: "report.pdf",
    file_size: 4096,
    created_at: 1700000000,
  },
  {
    seq: 2,
    message_id: "m-pin",
    channel_id: "dm-bob",
    sender_user_id: "u-admin",
    sender_device_id: "dev-1",
    key_epoch: 1,
    text: "Сначала проверим звонки, затем сверим файлы.",
    pinned: true,
    created_at: 1700000060,
  },
];

function makeBaseWorkspaceProps(overrides: Partial<React.ComponentProps<typeof TemplateWorkspace>> = {}) {
  return {
    session: ADMIN_SESSION,
    wsConnected: true,
    showReconnectingBanner: false,
    pingMs: 14,
    myPresenceStatus: "online" as const,
    onChangePresenceStatus: () => {},
    apiFetch: async () => ({}),
    channels: CHANNELS,
    activeChannelId: "dm-bob",
    onSelectChannel: () => {},
    onCreateChannel: async () => {},
    onOpenOrCreateDM: async () => {},
    members: MEMBERS,
    unreadByChannel: {},
    messages: DM_MESSAGES,
    feedRef: { current: null },
    hasMore: false,
    loadingOlder: false,
    onLoadOlder: () => {},
    replyingTo: null,
    setReplyingTo: () => {},
    editingMsg: null,
    setEditingMsg: () => {},
    silentSend: false,
    setSilentSend: () => {},
    onSendMessage: async () => {},
    onSaveEditMessage: async () => {},
    onDeleteMessage: () => {},
    onPinMessage: () => {},
    onToggleReaction: () => {},
    onToggleTodoItem: () => {},
    onVotePoll: () => {},
    onRetryMessage: () => {},
    onDeleteFailedMessage: () => {},
    onUploadFile: async () => {},
    uploadingFile: false,
    onDownloadFile: async () => {},
    inlineImageUrls: {},
    onEnsureInlineImage: () => {},
    typingUserIds: [],
    onComposerTyping: () => {},
    readUpToByPeer: {},
    voiceRooms: {},
    activeVoiceChannelId: null,
    callStatus: "idle" as const,
    callTopology: "p2p-mesh" as const,
    callConnectedAt: null,
    iceState: "new",
    mediaE2eeActive: false,
    callError: null,
    voiceNotice: null,
    micOn: true,
    deafened: false,
    camOn: false,
    screenOn: false,
    localStream: null,
    screenStream: null,
    remoteStreams: [],
    remoteStreamMeta: {},
    streamAudioPrefs: {},
    streamStats: {
      outFps: 0,
      inFps: 0,
      rttMs: null,
      outRes: "",
      inRes: "",
      outBitrateMbps: "",
      inBitrateMbps: "",
      outCodec: "",
      inCodec: "",
      encoder: "",
    },
    packetLossPct: 0,
    peerUserId: null,
    incomingCall: null,
    onJoinVoiceChannel: () => {},
    onLeaveVoiceChannel: () => {},
    onStartP2PCall: () => {},
    onAcceptIncomingP2P: () => {},
    onRejectIncomingP2P: () => {},
    onHangupCall: () => {},
    onToggleMic: () => {},
    onToggleDeafen: () => {},
    onToggleCam: () => {},
    onToggleScreen: () => {},
    onFullscreenStream: () => {},
    onOpenStreamSettings: () => {},
    p2pSendProgress: null,
    p2pRecvProgress: null,
    onSendP2PFile: () => {},
    onCancelP2P: () => {},
    modules: MODULES,
    isModuleEnabled: () => true,
    onSetModuleEnabled: async () => ({}),
    onInstallModule: async () => ({}),
    onUninstallModule: async () => ({}),
    onUpdateModuleSettings: async () => ({}),
    onInvokeModuleAction: async () => ({}),
    clientSettings: DEFAULT_CLIENT_SETTINGS,
    onUpdateClientSettings: () => {},
    onSaveProfile: async () => {},
    onLogout: () => {},
    onOpenFullSettings: () => {},
    onOpenFilesDrawer: () => {},
    onOpenWhiteboard: () => {},
    onOpenKanban: () => {},
    onOpenSoundpad: () => {},
    ...overrides,
  };
}

describe("PR 3 v14 Resizable UI, Unified Graphite Dialogs & Parity Regressions", () => {
  it("HC-08: layout size sanitization and side-panel central chat floor clamping", () => {
    expect(clampLayoutSize(900, 181, 390)).toBe(390);
    expect(clampLayoutSize(100, 181, 390)).toBe(181);
    expect(sanitizeLayoutSizes({ nav: 260, "nav-mobile": 300, bad: -5, huge: 9999, str: "x" })).toEqual({
      nav: 260,
      "nav-mobile": 300,
    });
    // Narrow desktop (1120px): rail=52, nav=238, chatFloor=380 -> max right pane = 450, capped at 390/436
    expect(computeSideBounds({ isDM: false, viewportWidth: 1120, railWidth: 52, navWidth: 238, navClosed: false })).toEqual([181, 390]);
    expect(computeSideBounds({ isDM: true, viewportWidth: 1120, railWidth: 52, navWidth: 238, navClosed: false })).toEqual([245, 436]);
    // Tight width (900px) with nav open clamps right pane strictly to protect 380px chat floor
    expect(computeSideBounds({ isDM: false, viewportWidth: 900, railWidth: 52, navWidth: 238, navClosed: false })).toEqual([181, 230]);
  });

  it("HC-05 / HC-14 / HC-17: renders exact v14 DM card, removes duplicate DM phone icon, sets aria-expanded, and restores 4 Functions entries without Tamagotchi/MediaPlayer", () => {
    const html = renderToStaticMarkup(<TemplateWorkspace {...makeBaseWorkspaceProps()} />);

    // Exact v14 DM card classes & sections
    expect(html).toContain('class="dm-card-head"');
    expect(html).toContain('class="dm-call-actions"');
    expect(html).toContain("Позвонить");
    expect(html).toContain("Видео");
    expect(html).toContain("Общие файлы · 1");
    expect(html).toContain("report.pdf");
    expect(html).toContain("Все файлы");
    expect(html).toContain("Закреплённое");
    expect(html).toContain("Выключить уведомления");
    // No duplicate DM phone button in header and no internal dm-panel-hide button
    expect(html).not.toContain('aria-label="Прямой P2P звонок"');
    expect(html).not.toContain("dm-panel-hide");
    // Canonical design.md header order люди -> закрепы -> поиск + dynamic aria-expanded on #members-toggle
    const idxPeople = html.indexOf('id="members-toggle"');
    const idxPins = html.indexOf('id="ctx-pins-button"');
    const idxSearch = html.indexOf('id="chat-search"');
    expect(idxPeople).toBeGreaterThan(-1);
    expect(idxPins).toBeGreaterThan(idxPeople);
    expect(idxSearch).toBeGreaterThan(idxPins);
    expect(html).toContain('id="members-toggle" type="button" class="icon" aria-expanded="true"');

    // HC-14 / A3: Functions popup has exact 4 v14 items and zero Tamagotchi / Shared Media Player / Soundpad
    const fnStart = html.indexOf('id="functions-popup"');
    const fnEnd = html.indexOf("<hr/>", fnStart);
    const fnSlice = html.slice(fnStart, fnEnd);
    expect(fnSlice).toContain("Команды");
    expect(fnSlice).toContain("Быстрый переход");
    expect(fnSlice).toContain("Пригласить участника");
    expect(fnSlice).toContain("Горячие клавиши");
    expect(fnSlice).not.toContain("Тамагочи");
    expect(fnSlice).not.toContain("Общий плеер");
    expect(fnSlice).not.toContain("Soundpad");
  });

  it("HC-06: unified Graphite File Manager classifies files and renders split list + preview", () => {
    expect(classifyFileCategory("photo.png")).toBe("image");
    expect(classifyFileCategory("bundle.tar.gz")).toBe("archive");
    expect(classifyFileCategory("notes.md")).toBe("document");

    const html = renderToStaticMarkup(
      <TemplateFilesDialog
        open={true}
        onClose={() => {}}
        messages={DM_MESSAGES}
        channels={CHANNELS}
        members={MEMBERS}
        activeChannelId="dm-bob"
        initialChannelFilter="dm-bob"
        onSaveFileAs={() => {}}
        onJumpToMessage={() => {}}
        onUploadFile={async () => {}}
      />,
    );
    expect(html).toContain('id="files-dialog"');
    expect(html).toContain('class="files-split"');
    expect(html).toContain('id="file-list"');
    expect(html).toContain('id="file-detail"');
    expect(html).toContain("report.pdf");
    expect(html).toContain("К сообщению");
    expect(html).toContain("Скачать");
  });

  it("HC-07 / HC-08: unified Graphite Settings renders v14 top 3 tabs + layout reset and gates admin tabs by role", () => {
    const commonProps = {
      open: true,
      onClose: () => {},
      uiPrefs: {
        layout: "team" as const,
        compact: false,
        seasonal: false,
        smoothScroll: true,
        enterToSend: true,
        quietByDefault: false,
        sounds: true,
      },
      onSaveUiPrefs: () => {},
      clientSettings: DEFAULT_CLIENT_SETTINGS,
      onUpdateClientSettings: () => {},
      onResetLayoutSizes: () => {},
      layoutResetStatus: "Потяните границу.",
      userId: "u-1",
      username: "alice",
    };

    const memberHtml = renderToStaticMarkup(<TemplateSettingsDialog {...commonProps} role="member" />);
    expect(memberHtml).toContain("Интерфейс");
    expect(memberHtml).toContain("Сообщения");
    expect(memberHtml).toContain("Уведомления");
    expect(memberHtml).toContain("Размеры панелей");
    expect(memberHtml).toContain('id="layout-reset"');
    expect(memberHtml).toContain("Сбросить все");
    expect(memberHtml).toContain("Сохраняются в этом браузере");
    expect(memberHtml).not.toContain("Расширенные настройки / Админ");
    expect(memberHtml).not.toContain('id="settings-tab-monitor"');
    expect(memberHtml).not.toContain('id="settings-tab-mcp"');

    const adminHtml = renderToStaticMarkup(<TemplateSettingsDialog {...commonProps} role="admin" />);
    expect(adminHtml).toContain('id="settings-tab-monitor"');
    expect(adminHtml).toContain('id="settings-tab-mcp"');
  });

  it("HC-16 / HC-19 / HC-20: two-column Plugins catalog hides Tamagotchi, compact GIF keeps footer, and Auth uses Graphite tokens", () => {
    const pluginsHtml = renderToStaticMarkup(
      <PluginsDialog
        open={true}
        onClose={() => {}}
        isAdmin={true}
        modules={MODULES}
        pinnedIds={[BUILTIN_MODULE_IDS.WHITEBOARD]}
        onTogglePin={() => {}}
        onOpenModule={() => {}}
        onSetModuleEnabled={async () => ({})}
        onInstallModule={async () => ({})}
        onUninstallModule={async () => ({})}
        onUpdateModuleSettings={async () => ({})}
      />,
    );
    expect(pluginsHtml).toContain('data-plugin-tab="public"');
    expect(pluginsHtml).toContain('data-plugin-tab="personal"');
    expect(pluginsHtml).toContain("ПОПУЛЯРНЫЕ");
    expect(pluginsHtml).toContain('class="catalog-grid"');
    expect(pluginsHtml).toContain("Whiteboard");
    expect(pluginsHtml).toContain("Kanban");
    expect(pluginsHtml).not.toContain("Тамагочи");

    const gifHtml = renderToStaticMarkup(
      <GifDialog
        open={true}
        onClose={() => {}}
        apiFetch={async () => ({ items: [] })}
        onSelectGifUrl={() => {}}
        onUploadLocalGif={() => {}}
      />,
    );
    expect(gifHtml).toContain('id="gif-dialog"');
    expect(gifHtml).toContain('id="gif-local-button"');
    expect(gifHtml).toContain("Выбрать GIF с устройства");

    const authHtml = renderToStaticMarkup(
      <OnboardingView
        error={null}
        pendingTotp={null}
        onLogin={async () => {}}
        onPasskeyLogin={async () => {}}
        onStartRegister={async () => {}}
        onStartSetup={async () => {}}
        onVerifyTotp={async () => {}}
        onCompleteCaptcha={async () => ""}
        onCancelTotp={() => {}}
      />,
    );
    expect(authHtml).toContain('class="hc-auth-page"');
    expect(authHtml).toContain('class="hc-auth-card"');
    expect(authHtml).toContain('data-theme="graphite"');
    expect(authHtml).toContain("Войти через Passkey / Биометрию");
  });

  it("HC-11: DM call auto-collapses DM card by default", () => {
    const html = renderToStaticMarkup(
      <TemplateWorkspace
        {...makeBaseWorkspaceProps({
          callStatus: "connected",
          peerUserId: "u-bob",
        })}
      />,
    );
    expect(html).toContain("dm-panel-collapsed");
    expect(html).toContain('id="members-toggle" type="button" class="icon" aria-expanded="false"');
  });
});

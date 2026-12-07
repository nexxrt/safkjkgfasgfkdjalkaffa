import React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { DEFAULT_CLIENT_SETTINGS, type Channel, type SessionData } from "@/lib/app-types";
import type { ChatMessage, Member, UserPermissions } from "@/lib/chat-types";
import { TemplateWorkspace, type TemplateWorkspaceProps } from "./TemplateWorkspace";
import { TemplateSettingsDialog } from "./TemplateSettingsDialog";
import type { TemplateUIPrefs } from "./TemplateDialogs";

const SAMPLE_UI_PREFS: TemplateUIPrefs = {
  layout: "team",
  compact: false,
  seasonal: false,
  smoothScroll: true,
  enterToSend: true,
  quietByDefault: false,
  sounds: true,
};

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

const DEFAULT_MEMBER_PERMS: UserPermissions = {
  can_create_channels: false,
  can_delete_any_messages: false,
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

const BASE_CHANNELS: Channel[] = [
  { channel_id: "general", name: "общий", kind: "text" },
  { channel_id: "voice-1", name: "Гостиная", kind: "voice", max_participants: 10 },
  { channel_id: "dm-bob", name: "dm", kind: "dm", allowed_users: ["u-admin", "u-bob"], dm_peer_key: "u-admin:u-bob" },
];

const BASE_MEMBERS: Member[] = [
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
    role: "member",
    identity_pubkey: "pk-b",
    online: true,
    status_text: "",
    status_color: "#22c55e",
    online_device_ids: ["dev-2"],
    permissions: DEFAULT_MEMBER_PERMS,
  },
];

function makeWorkspaceProps(overrides: Partial<TemplateWorkspaceProps> = {}): TemplateWorkspaceProps {
  return {
    session: ADMIN_SESSION,
    wsConnected: true,
    showReconnectingBanner: false,
    pingMs: 14,
    myPresenceStatus: "online",
    onChangePresenceStatus: () => {},
    apiFetch: async () => ({}),
    channels: BASE_CHANNELS,
    activeChannelId: "dm-bob",
    onSelectChannel: () => {},
    onCreateChannel: async () => {},
    onOpenOrCreateDM: async () => {},
    members: BASE_MEMBERS,
    unreadByChannel: {},
    messages: [],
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
    callStatus: "idle",
    callTopology: "p2p-mesh",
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
    modules: [],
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
    onOpenTamagotchi: () => {},
    onOpenMediaPlayer: () => {},
    onOpenSoundpad: () => {},
    ...overrides,
  };
}

describe("v2.3.0 Track A regressions (permissions & immutable system call-ended messages)", () => {
  it("renders system call_ended message centered without sender avatar/head/receipt and breaks message grouping", () => {
    const messages: ChatMessage[] = [
      {
        message_id: "m-before",
        channel_id: "dm-bob",
        seq: 1,
        sender_user_id: "u-admin",
        sender_device_id: "dev-1",
        key_epoch: 1,
        created_at: 1700000000,
        text: "Перед звонком",
      },
      {
        message_id: "m-call-sys",
        channel_id: "dm-bob",
        seq: 2,
        sender_user_id: "",
        sender_device_id: "",
        key_epoch: 1,
        created_at: 1700000060,
        is_system: true,
        system_type: "call_ended",
        text: "__hc_call__:video:125",
      },
      {
        message_id: "m-after",
        channel_id: "dm-bob",
        seq: 3,
        sender_user_id: "u-admin",
        sender_device_id: "dev-1",
        key_epoch: 1,
        created_at: 1700000090,
        text: "После звонка",
      },
    ];

    const html = renderToStaticMarkup(<TemplateWorkspace {...makeWorkspaceProps({ messages })} />);
    expect(html).toContain('data-system-message="call_ended"');
    expect(html).toContain('class="entry system-entry"');
    expect(html).toContain('class="system-message-pill"');

    // Isolate the system-entry slice and verify no sender avatar/header/receipt leaks into it
    const sysStart = html.indexOf('data-message-id="m-call-sys"');
    const afterStart = html.indexOf('data-message-id="m-after"');
    expect(sysStart).toBeGreaterThan(-1);
    expect(afterStart).toBeGreaterThan(sysStart);
    const sysSlice = html.slice(sysStart, afterStart);
    expect(sysSlice).not.toContain("entry-avatar");
    expect(sysSlice).not.toContain("entry-head");
    expect(sysSlice).not.toContain("receipt");

    // Message right after system call_ended must NOT be marked continuation
    const afterSlice = html.slice(afterStart, afterStart + 180);
    expect(afterSlice).not.toContain("continuation");
  });

  it("shows channel-creation buttons to non-admin members only when can_create_channels is granted", () => {
    const htmlDenied = renderToStaticMarkup(
      <TemplateWorkspace
        {...makeWorkspaceProps({
          session: MEMBER_SESSION,
          activeChannelId: "general",
          members: BASE_MEMBERS,
        })}
      />,
    );
    expect(htmlDenied).not.toContain('aria-label="Создать текстовый канал"');
    expect(htmlDenied).not.toContain('aria-label="Создать голосовой канал"');

    const membersWithPerm = BASE_MEMBERS.map((m) =>
      m.user_id === "u-bob"
        ? { ...m, permissions: { ...DEFAULT_MEMBER_PERMS, can_create_channels: true } }
        : m,
    );
    const htmlAllowed = renderToStaticMarkup(
      <TemplateWorkspace
        {...makeWorkspaceProps({
          session: MEMBER_SESSION,
          activeChannelId: "general",
          members: membersWithPerm,
        })}
      />,
    );
    expect(htmlAllowed).toContain('aria-label="Создать текстовый канал"');
    expect(htmlAllowed).toContain('aria-label="Создать голосовой канал"');
  });

  it("exposes admin user permissions subtab inside Settings dialog", () => {
    const html = renderToStaticMarkup(
      <TemplateSettingsDialog
        open={true}
        initialTab="mcp"
        onClose={() => {}}
        uiPrefs={SAMPLE_UI_PREFS}
        onSaveUiPrefs={() => {}}
        clientSettings={DEFAULT_CLIENT_SETTINGS}
        onUpdateClientSettings={() => {}}
        onResetLayoutSizes={() => {}}
        layoutResetStatus=""
        token="tok-admin"
        userId="u-admin"
        username="admin"
        role="admin"
        members={BASE_MEMBERS}
        channels={BASE_CHANNELS.map((c) => ({ channel_id: c.channel_id, name: c.name }))}
      />,
    );
    expect(html).toContain('data-testid="admin-subtab-permissions"');
    expect(html).toContain("Права пользователей");
  });
});

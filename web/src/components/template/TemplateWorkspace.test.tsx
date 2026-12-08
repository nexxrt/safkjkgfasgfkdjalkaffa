import React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { DEFAULT_CLIENT_SETTINGS, type Channel, type SessionData, type VoiceRoomsMap } from "@/lib/app-types";
import type { ChatMessage, Member } from "@/lib/chat-types";
import { BUILTIN_MODULE_IDS, type ModuleState } from "@/modules/contracts";
import { TemplateWorkspace } from "./TemplateWorkspace";
import { PluginsDialog } from "./TemplateDialogs";
import { TemplateCallSurface } from "./TemplateCallSurface";

const SAMPLE_SESSION: SessionData = {
  token: "tok",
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

const SAMPLE_CHANNELS: Channel[] = [
  { channel_id: "general", name: "общий", kind: "text" },
  { channel_id: "voice-general", name: "Гостиная", kind: "voice", max_participants: 10 },
  { channel_id: "dm-1", name: "DM", kind: "dm", allowed_users: ["u-admin", "u-bob"], dm_peer_key: "u-admin:u-bob" },
];

const SAMPLE_MEMBERS: Member[] = [
  {
    user_id: "u-admin",
    username: "admin",
    display_name: "Алиса",
    role: "admin",
    identity_pubkey: "p1",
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
    identity_pubkey: "p2",
    online: true,
    status_text: "",
    status_color: "#22c55e",
    online_device_ids: ["dev-2"],
  },
];

const SAMPLE_MODULES: ModuleState[] = [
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
      entrypoints: {
        client: { slot: "modal", view_type: "builtin", builtin_view: "whiteboard", title: "Whiteboard" },
        server: { ws_events: ["wb.upsert"] },
      },
    },
    settings: {},
    installed_at: 1,
    updated_at: 1,
  },
  {
    module_id: "community.standup",
    builtin: false,
    enabled: true,
    status: "active",
    kind: "hybrid",
    version: "1.0.0",
    manifest: {
      id: "community.standup",
      name: "Standup Helper",
      version: "1.0.0",
      api_version: "2.0",
      kind: "hybrid",
      description: "Ежедневные стендапы",
      permissions: ["ui:rail", "server:kv"],
      entrypoints: {
        client: { slot: "modal", view_type: "declarative", title: "Standup Helper" },
        server: { actions: ["ping"] },
      },
    },
    settings: {},
    installed_at: 2,
    updated_at: 2,
  },
];

describe("v2.0 Template UI, Voice Channels & Modular Plugins", () => {
  it("renders faithful template shell with text channels, voice channels, live participants, and composer", () => {
    const voiceRooms: VoiceRoomsMap = {
      "voice-general": [
        {
          user_id: "u-bob",
          device_id: "dev-2",
          muted: false,
          deafened: false,
          cam_on: false,
          screen_on: true,
          speaking: true,
          joined_at: 100,
        },
      ],
    };
    const messages: ChatMessage[] = [
      {
        seq: 1,
        message_id: "m-1",
        channel_id: "general",
        sender_user_id: "u-bob",
        sender_device_id: "dev-2",
        key_epoch: 1,
        text: "Привет из HyperCord v2!",
        created_at: 1700000000,
      },
    ];

    const html = renderToStaticMarkup(
      <TemplateWorkspace
        session={SAMPLE_SESSION}
        wsConnected={true}
        showReconnectingBanner={false}
        pingMs={18}
        myPresenceStatus="online"
        onChangePresenceStatus={() => {}}
        apiFetch={async () => ({})}
        channels={SAMPLE_CHANNELS}
        activeChannelId="general"
        onSelectChannel={() => {}}
        onCreateChannel={async () => {}}
        onOpenOrCreateDM={async () => {}}
        members={SAMPLE_MEMBERS}
        unreadByChannel={{}}
        messages={messages}
        feedRef={{ current: null }}
        hasMore={false}
        loadingOlder={false}
        onLoadOlder={() => {}}
        replyingTo={null}
        setReplyingTo={() => {}}
        editingMsg={null}
        setEditingMsg={() => {}}
        silentSend={false}
        setSilentSend={() => {}}
        onSendMessage={async () => {}}
        onSaveEditMessage={async () => {}}
        onDeleteMessage={() => {}}
        onPinMessage={() => {}}
        onToggleReaction={() => {}}
        onToggleTodoItem={() => {}}
        onVotePoll={() => {}}
        onRetryMessage={() => {}}
        onDeleteFailedMessage={() => {}}
        onUploadFile={async () => {}}
        uploadingFile={false}
        onDownloadFile={async () => {}}
        inlineImageUrls={{}}
        onEnsureInlineImage={() => {}}
        typingUserIds={[]}
        onComposerTyping={() => {}}
        readUpToByPeer={{}}
        voiceRooms={voiceRooms}
        activeVoiceChannelId={null}
        callStatus="idle"
        callTopology="p2p-mesh"
        callConnectedAt={null}
        iceState="new"
        mediaE2eeActive={false}
        callError={null}
        voiceNotice={null}
        micOn={true}
        deafened={false}
        camOn={false}
        screenOn={false}
        localStream={null}
        screenStream={null}
        remoteStreams={[]}
        remoteStreamMeta={{}}
        streamAudioPrefs={{}}
        streamStats={{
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
        }}
        packetLossPct={0}
        peerUserId={null}
        incomingCall={null}
        onJoinVoiceChannel={() => {}}
        onLeaveVoiceChannel={() => {}}
        onStartP2PCall={() => {}}
        onAcceptIncomingP2P={() => {}}
        onRejectIncomingP2P={() => {}}
        onHangupCall={() => {}}
        onToggleMic={() => {}}
        onToggleDeafen={() => {}}
        onToggleCam={() => {}}
        onToggleScreen={() => {}}
        onFullscreenStream={() => {}}
        onOpenStreamSettings={() => {}}
        p2pSendProgress={null}
        p2pRecvProgress={null}
        onSendP2PFile={() => {}}
        onCancelP2P={() => {}}
        modules={SAMPLE_MODULES}
        isModuleEnabled={() => true}
        onSetModuleEnabled={async () => ({})}
        onInstallModule={async () => ({})}
        onUninstallModule={async () => ({})}
        onUpdateModuleSettings={async () => ({})}
        onInvokeModuleAction={async () => ({})}
        clientSettings={DEFAULT_CLIENT_SETTINGS}
        onUpdateClientSettings={() => {}}
        onSaveProfile={async () => {}}
        onLogout={() => {}}
        onOpenFullSettings={() => {}}
        onOpenFilesDrawer={() => {}}
        onOpenMediaPlayer={() => {}}
        soundpadEnabled
      />,
    );

    expect(html).toContain('class="shell"');
    expect(html).toContain('class="rail"');
    expect(html).toContain('class="sidebar"');
    expect(html).toContain('id="composer"');
    expect(html).toContain('id="team-pane"');
    expect(html).toContain("Гостиная");
    expect(html).toContain("Привет из HyperCord v2!");
    expect(html).toContain('id="silent-send"');
    expect(html).toContain("Whiteboard");
  });

  it("protects built-in modules from deletion while allowing third-party hybrid module uninstall", () => {
    const html = renderToStaticMarkup(
      <PluginsDialog
        open={true}
        onClose={() => {}}
        isAdmin={true}
        modules={SAMPLE_MODULES}
        pinnedIds={[BUILTIN_MODULE_IDS.WHITEBOARD]}
        onTogglePin={() => {}}
        onOpenModule={() => {}}
        onSetModuleEnabled={async () => ({})}
        onInstallModule={async () => ({})}
        onUninstallModule={async () => ({})}
        onUpdateModuleSettings={async () => ({})}
      />,
    );

    expect(html).toContain("Whiteboard");
    expect(html).toContain("Standup Helper");
    expect(html).toContain("ПОПУЛЯРНЫЕ");
    expect(html).toContain("НОВОЕ");
    // Only the third-party module gets an uninstall action button; built-in modules cannot be deleted.
    expect(html).toContain('aria-label="Удалить Standup Helper"');
    expect(html).not.toContain('aria-label="Удалить Whiteboard"');
    const deleteMatches = html.match(/title="Удалить модуль"/g) || [];
    expect(deleteMatches.length).toBe(1);
  });

  it("renders SFU voice room inline call surface alongside incoming P2P call notification", () => {
    const html = renderToStaticMarkup(
      <TemplateCallSurface
        callStatus="connected"
        callTopology="sfu"
        activeVoiceChannelId="voice-general"
        voiceChannel={SAMPLE_CHANNELS[1]}
        voiceParticipants={[
          {
            user_id: "u-admin",
            device_id: "dev-1",
            muted: false,
            deafened: false,
            cam_on: false,
            screen_on: false,
            speaking: true,
            joined_at: 100,
          },
        ]}
        peerMember={null}
        selfMember={SAMPLE_MEMBERS[0]}
        members={SAMPLE_MEMBERS}
        callConnectedAt={Date.now() - 5000}
        iceState="connected"
        mediaE2eeActive={true}
        micOn={true}
        deafened={false}
        camOn={false}
        screenOn={false}
        localStream={null}
        screenStream={null}
        remoteStreams={[]}
        remoteStreamMeta={{}}
        streamAudioPrefs={{}}
        streamStats={{
          outFps: 0,
          inFps: 0,
          rttMs: 12,
          outRes: "",
          inRes: "",
          outBitrateMbps: "",
          inBitrateMbps: "",
          outCodec: "",
          inCodec: "",
          encoder: "",
        }}
        packetLossPct={0}
        inlineDock={true}
        detached={false}
        onToggleDetached={() => {}}
        onReturnToChat={() => {}}
        onToggleMic={() => {}}
        onToggleDeafen={() => {}}
        onToggleCam={() => {}}
        onToggleScreen={() => {}}
        moduleCallActions={[{id: "soundpad-open", moduleId: "plugin.soundpad", label: "Звуки", title: "Soundpad", icon: "music", onRun: () => {}}]}
        onOpenStreamSettings={() => {}}
        onFinish={() => {}}
        onFullscreenStream={() => {}}
        p2pSendProgress={null}
        p2pRecvProgress={null}
        onSendP2PFile={() => {}}
        onCancelP2P={() => {}}
        incomingCall={{
          callId: "c-1",
          fromUserId: "u-bob",
          fromDeviceId: "dev-2",
          sdp: "v=0",
          sdpType: "offer",
          video: false,
          mediaE2EE: true,
          mediaE2EEVersion: 4,
        }}
        onAcceptIncoming={() => {}}
        onRejectIncoming={() => {}}
      />,
    );

    expect(html).toContain('id="call-inline"');
    expect(html).toContain("Гостиная");
    expect(html).toContain("SFU");
    expect(html).toContain("Media E2EE v4 активно");
    expect(html).toContain("Входящий P2P-звонок");
    expect(html).toContain("вы сейчас в голосовой комнате");
    expect(html).toContain("Боб");
  });
});

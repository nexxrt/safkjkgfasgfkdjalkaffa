import React from "react";
import fs from "node:fs";
import path from "node:path";
import { describe, expect, it, vi } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import { TemplateWorkspace } from "@/components/template/TemplateWorkspace";
import { PluginsDialog } from "@/components/template/TemplateDialogs";
import { TemplateCallSurface } from "@/components/template/TemplateCallSurface";
import { ServerMonitorModal } from "@/components/ServerMonitorModal";
import { DEFAULT_CLIENT_SETTINGS, type Channel, type SessionData } from "@/lib/app-types";
import type { ChatMessage, Member } from "@/lib/chat-types";
import { EMPTY_AUDIO_DIAGNOSTICS } from "@/hooks/useCallManager";
import { BUILTIN_MODULE_IDS, type ModuleState } from "@/modules/contracts";
import { createTamagotchiAdapter } from "@/composition/official-widgets";

const cssPath = path.resolve(__dirname, "../styles/hypercord-template.css");
const templateCss = fs.readFileSync(cssPath, "utf8").replace(/\r\n/g, "\n");

function makeSession(role: "admin" | "member" = "member"): SessionData {
  return {
    token: "tok-test",
    userId: "u1",
    username: role === "admin" ? "admin" : "alice",
    role,
    deviceId: "dev-1",
    kekB64: "",
    bundleVersion: 1,
    bundle: {
      v: 1,
      auth_seed: "",
      identity_seed: "",
      room_keys: {},
    },
  };
}

const MEMBERS: Member[] = [
  {
    user_id: "u1",
    username: "alice",
    display_name: "Alice",
    role: "member",
    identity_pubkey: "",
    online: true,
    presence_status: "online",
    status_text: "",
    status_color: "",
    online_device_ids: ["dev-1"],
  },
  {
    user_id: "u2",
    username: "bob",
    display_name: "Bob",
    role: "member",
    identity_pubkey: "",
    online: true,
    presence_status: "online",
    status_text: "",
    status_color: "",
    online_device_ids: ["dev-2"],
  },
];

const CHANNELS: Channel[] = [
  { channel_id: "general", name: "general", kind: "text", max_participants: 10 },
  { channel_id: "voice-1", name: "Голосовой", kind: "voice", max_participants: 10 },
];

function renderWorkspace(messages: ChatMessage[], readUpToByPeer: Record<string, number>, role: "admin" | "member" = "member") {
  const pet: ModuleState = {
    module_id: BUILTIN_MODULE_IDS.TAMAGOTCHI, builtin: true, kind: "hybrid", version: "2.0.0",
    enabled: true, status: "active", settings: {},
    manifest: {
      id: BUILTIN_MODULE_IDS.TAMAGOTCHI, builtin: true, name: "Synthetic pet",
      kind: "hybrid", version: "2.0.0", api_version: "2.0", permissions: ["ui:rail", "telemetry:read"],
      entrypoints: {client: {slot: "widget", view_type: "builtin", builtin_view: "tamagotchi"}},
    },
  };
  const petAdapter = createTamagotchiAdapter(vi.fn());
  return renderToStaticMarkup(
    <TemplateWorkspace
      session={makeSession(role)}
      wsConnected={true}
      showReconnectingBanner={false}
      pingMs={24}
      myPresenceStatus="online"
      onChangePresenceStatus={vi.fn()}
      apiFetch={vi.fn(async () => ({}))}
      channels={CHANNELS}
      activeChannelId="general"
      onSelectChannel={vi.fn()}
      onCreateChannel={vi.fn(async () => {})}
      onOpenOrCreateDM={vi.fn(async () => {})}
      members={MEMBERS}
      unreadByChannel={{}}
      messages={messages}
      feedRef={{ current: null }}
      feedContentRef={{ current: null }}
      msgRefs={{ current: {} }}
      onFeedScroll={vi.fn()}
      hasMore={false}
      loadingOlder={false}
      onLoadOlder={vi.fn()}
      replyingTo={null}
      setReplyingTo={vi.fn()}
      editingMsg={null}
      setEditingMsg={vi.fn()}
      silentSend={false}
      setSilentSend={vi.fn()}
      onSendMessage={vi.fn(async () => {})}
      onSaveEditMessage={vi.fn(async () => {})}
      onDeleteMessage={vi.fn(async () => {})}
      onPinMessage={vi.fn()}
      onToggleReaction={vi.fn()}
      onToggleTodoItem={vi.fn()}
      onVotePoll={vi.fn()}
      onRetryMessage={vi.fn()}
      onDeleteFailedMessage={vi.fn()}
      onUploadFile={vi.fn(async () => {})}
      uploadingFile={false}
      onDownloadFile={vi.fn()}
      inlineImageUrls={{ "blob-img-1": "blob:img-1" }}
      onEnsureInlineImage={vi.fn()}
      typingUserIds={[]}
      onComposerTyping={vi.fn()}
      readUpToByPeer={readUpToByPeer}
      voiceRooms={{}}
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
        outBitrateMbps: "0",
        inBitrateMbps: "0",
        outCodec: "",
        inCodec: "",
        encoder: "",
      }}
      packetLossPct={0}
      audioDiagnostics={EMPTY_AUDIO_DIAGNOSTICS}
      peerUserId={null}
      incomingCall={null}
      onJoinVoiceChannel={vi.fn()}
      onLeaveVoiceChannel={vi.fn()}
      onStartP2PCall={vi.fn()}
      onAcceptIncomingP2P={vi.fn()}
      onRejectIncomingP2P={vi.fn()}
      onHangupCall={vi.fn()}
      onToggleMic={vi.fn()}
      onToggleDeafen={vi.fn()}
      onToggleCam={vi.fn()}
      onToggleScreen={vi.fn()}
      onFullscreenStream={vi.fn()}
      onOpenStreamSettings={vi.fn()}
      p2pSendProgress={null}
      p2pRecvProgress={null}
      onSendP2PFile={vi.fn()}
      onCancelP2P={vi.fn()}
      modules={[pet]}
      resolveModuleContributions={(ctx) => [petAdapter.getContributions!(pet, ctx)]}
      isModuleEnabled={() => true}
      onSetModuleEnabled={vi.fn()}
      onInstallModule={vi.fn()}
      onUninstallModule={vi.fn()}
      onUpdateModuleSettings={vi.fn()}
      onInvokeModuleAction={vi.fn()}
      clientSettings={DEFAULT_CLIENT_SETTINGS}
      onUpdateClientSettings={vi.fn()}
      onSaveProfile={vi.fn()}
      onLogout={vi.fn()}
      onOpenFullSettings={vi.fn()}
      onOpenFilesDrawer={vi.fn()}
      soundpadEnabled
      serverMetrics={{
        version: "2.2.1",
        uptime_sec: 3600,
        goroutines: 34,
        num_cpu: 4,
        alloc_mb: 24.5,
        sys_mb: 68.0,
        ram_available: true,
        ram_used_mb: 2560,
        ram_total_mb: 4096,
        ram_percent: 62.5,
        ws_clients: 3,
        db_messages: 420,
        load_high: false,
        sfu_rooms: 1,
        sfu_peers: 3,
      }}
      clientVersion="2.2.1"
    />,
  );
}

describe("v2.2.1 Kanban UI regressions", () => {
  it("Kanban #1: renders a single compact read receipt per consecutive own burst (including photo + caption pair)", () => {
    const burst: ChatMessage[] = [
      {
        message_id: "m-photo",
        channel_id: "general",
        seq: 20,
        key_epoch: 1,
        sender_user_id: "u1",
        sender_device_id: "dev-1",
        created_at: 1700000000,
        text: "Файл: shot.png",
        file_blob_id: "blob-img-1",
        file_name: "shot.png",
        file_size: 4096,
        delivery_status: "sent",
      },
      {
        message_id: "m-caption",
        channel_id: "general",
        seq: 21,
        key_epoch: 1,
        sender_user_id: "u1",
        sender_device_id: "dev-1",
        created_at: 1700000005,
        text: "Подпись к фото",
        delivery_status: "sent",
      },
      {
        message_id: "m-follow",
        channel_id: "general",
        seq: 22,
        key_epoch: 1,
        sender_user_id: "u1",
        sender_device_id: "dev-1",
        created_at: 1700000010,
        text: "И ещё одно сообщение подряд",
        delivery_status: "sent",
      },
    ];

    // Peer only read up to seq 21 (seq 22 unread) -> single header receipt is single check (✓), data-read="false"
    const partialHtml = renderWorkspace(burst, { u2: 21 });
    expect((partialHtml.match(/class="receipt"/g) || []).length).toBe(1);
    expect(partialHtml).not.toContain("cont-receipt");
    expect(partialHtml).toContain('data-read="false"');
    expect(partialHtml).toContain('class="entry own continuation"');

    // Peer read up to seq 22 -> single header receipt turns ✓✓ (data-read="true")
    const fullHtml = renderWorkspace(burst, { u2: 22 });
    expect((fullHtml.match(/class="receipt"/g) || []).length).toBe(1);
    expect(fullHtml).toContain('data-read="true"');
    expect(fullHtml).toContain("✓✓");
  });

  it("Kanban #2: admin PluginsDialog uses compact grouped toggle chips + icon buttons and modal CSS supports fluid flex/container resize", () => {
    const sampleMod: ModuleState = {
      module_id: BUILTIN_MODULE_IDS.SOUNDPAD,
      kind: "hybrid",
      builtin: true,
      enabled: true,
      status: "active",
      version: "1.0.0",
      installed_at: 1,
      updated_at: 1,
      settings: {},
      manifest: {
        id: BUILTIN_MODULE_IDS.SOUNDPAD,
        name: "Soundpad (Звуки)",
        version: "1.0.0",
        api_version: "2.0",
        kind: "hybrid",
        description: "Общий Soundpad",
        permissions: ["server:ws"],
        entrypoints: {},
        settings_schema: [{ key: "volume", label: "Громкость", type: "number", default: 1 }],
      },
    };
    const html = renderToStaticMarkup(
      <PluginsDialog
        open={true}
        onClose={() => {}}
        isAdmin={true}
        modules={[sampleMod]}
        localDisabledIds={[]}
        onSetModuleLocallyDisabled={() => {}}
        pinnedIds={[]}
        onTogglePin={() => {}}
        onOpenModule={() => {}}
        onSetModuleEnabled={async () => ({})}
        onInstallModule={async () => ({})}
        onUninstallModule={async () => ({})}
        onUpdateModuleSettings={async () => ({})}
      />,
    );
    expect(html).toContain('class="catalog-toggles"');
    expect(html).toContain('class="catalog-icons"');
    expect(html).toContain("catalog-toggle-chip");
    expect(html).not.toContain("У меня: Вкл");
    expect(html).not.toContain("Сервер: Вкл");
    expect(html).toContain(`data-testid="module-local-toggle-${BUILTIN_MODULE_IDS.SOUNDPAD}"`);
    expect(html).toContain(`data-testid="module-server-toggle-${BUILTIN_MODULE_IDS.SOUNDPAD}"`);

    // Modal resizing CSS contracts
    expect(templateCss).toContain("container-type:inline-size");
    expect(templateCss).toContain("dialog.studio-window[data-layout-height]>.modal{\n height:100%;display:flex;flex-direction:column;overflow:hidden");
    expect(templateCss).toContain("html[data-resizing] dialog.studio-window");
    expect(templateCss).not.toContain("html[data-layout-resizing]");
  });

  it("Kanban #3: call window fixes screen-share centering, PiP header overflow, minimized bar placement and SFU/E2EE HUD", () => {
    // Minimized bar CSS must be outside @scope (.studio-window) and positioned below channel header
    expect(templateCss).not.toContain(":scope .call-hidden-bar");
    expect(templateCss).toContain(".call-hidden-bar{\n position:absolute;top:54px;");
    expect(templateCss).toContain(":scope .call-group-member.has-video{grid-column:1 / -1;order:-1;");
    expect(templateCss).toContain(":scope#demo-call-dialog .modal-heading{min-width:0;flex:1 1 0;");

    const baseCallProps = {
      callStatus: "connected" as const,
      callTopology: "sfu" as const,
      activeVoiceChannelId: "voice-1",
      voiceChannel: CHANNELS[1],
      voiceParticipants: [
        { user_id: "u1", device_id: "dev-1", muted: false, deafened: false, speaking: false, cam_on: false, screen_on: false, media_e2ee: true, joined_at: 1 },
        { user_id: "u2", device_id: "dev-2", muted: false, deafened: false, speaking: true, cam_on: false, screen_on: true, media_e2ee: true, joined_at: 2 },
      ],
      selfMember: MEMBERS[0],
      members: MEMBERS,
      callConnectedAt: Date.now() - 15000,
      iceState: "connected",
      mediaE2eeActive: true,
      micOn: true,
      deafened: false,
      camOn: false,
      screenOn: true,
      localStream: null,
      screenStream: null,
      remoteStreams: [],
      remoteStreamMeta: {},
      streamAudioPrefs: {},
      streamStats: {
        outFps: 30,
        inFps: 0,
        rttMs: 18,
        outRes: "1920x1080",
        inRes: "",
        outBitrateMbps: "4.2",
        inBitrateMbps: "0.06",
        outCodec: "VP8",
        inCodec: "opus",
        encoder: "libvpx",
      },
      packetLossPct: 0,
      audioDiagnostics: {
        ...EMPTY_AUDIO_DIAGNOSTICS,
        sfuSelectedPair: "host/udp <-> srflx/udp",
        sfuDirectMux: true,
        e2eeEncodeOK: 120,
        e2eeDecodeOK: 118,
      },
      onShowPip: () => {},
      onToggleDetached: () => {},
      onReturnToChat: () => {},
      onToggleMic: () => {},
      onToggleDeafen: () => {},
      onToggleCam: () => {},
      onToggleScreen: () => {},
      onOpenStreamSettings: () => {},
      onFinish: () => {},
      onFullscreenStream: () => {},
      p2pSendProgress: null,
      p2pRecvProgress: null,
      onSendP2PFile: () => {},
      onCancelP2P: () => {},
      incomingCall: null,
      onAcceptIncoming: () => {},
      onRejectIncoming: () => {},
    };

    const hiddenBarHtml = renderToStaticMarkup(
      <TemplateCallSurface {...baseCallProps} inlineDock={false} detached={true} pipHidden={true} />,
    );
    expect(hiddenBarHtml).toContain('id="call-hidden-bar"');
    expect(hiddenBarHtml).toContain('id="call-hidden-bar-expand"');

    const inlineHtml = renderToStaticMarkup(
      <TemplateCallSurface {...baseCallProps} inlineDock={true} detached={false} pipHidden={false} />,
    );
    expect(inlineHtml).toContain('data-testid="telemetry-sfu-pair"');
    expect(inlineHtml).toContain("host/udp &lt;-&gt; srflx/udp");
    expect(inlineHtml).toContain("Mux");
    expect(inlineHtml).toContain('data-testid="telemetry-e2ee-counts"');
    expect(inlineHtml).toContain("↑120 / ↓118");
  });

  it("Kanban #4: restores compact Tamagotchi directly above Settings button in rail-footer for regular members and shows RAM in ServerMonitorModal", () => {
    const html = renderWorkspace([], {}, "member");
    const railFooterStart = html.indexOf('class="rail-footer"');
    expect(railFooterStart).toBeGreaterThan(-1);
    const railFooterSlice = html.slice(railFooterStart, railFooterStart + 2500);
    const petIdx = railFooterSlice.indexOf('data-testid="tamagotchi-pet"');
    const settingsIdx = railFooterSlice.indexOf('data-open-settings=""');
    const avatarIdx = railFooterSlice.indexOf('class="account-avatar"');
    expect(petIdx).toBeGreaterThan(-1);
    expect(settingsIdx).toBeGreaterThan(petIdx);
    expect(avatarIdx).toBeGreaterThan(settingsIdx);
    expect(railFooterSlice).toContain('data-compact="true"');

    const modalHtml = renderToStaticMarkup(
      <ServerMonitorModal
        isOpen={true}
        onClose={() => {}}
        wsConnected={true}
        pingMs={22}
        packetLossPct={0}
        serverMetrics={{
          version: "2.2.1",
          uptime_sec: 7200,
          goroutines: 40,
          num_cpu: 4,
          alloc_mb: 32.1,
          sys_mb: 80.4,
          ram_available: true,
          ram_used_mb: 2560,
          ram_total_mb: 4096,
          ram_percent: 62.5,
          ws_clients: 4,
          db_messages: 512,
          load_high: false,
          sfu_rooms: 1,
          sfu_peers: 3,
        }}
        clientVersion="2.2.1"
        telemetryHistory={[{ ts: 1, pingMs: 22, available: 100, packetLossPct: 0 }]}
        formatDuration={(s) => `${Math.floor(s / 3600)}ч`}
      />,
    );
    expect(modalHtml).toContain('data-testid="monitor-ram-usage"');
    expect(modalHtml).toContain("2.50 ГБ / 4.00 ГБ (62.5%)");
    expect(modalHtml).toContain("SFU 3 уч.");
  });
});

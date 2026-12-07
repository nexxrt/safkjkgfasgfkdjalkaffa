import React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import {
  DEFAULT_CLIENT_SETTINGS,
  type Channel,
  type SessionData,
  type VoiceParticipant,
  type VoiceRoomsMap,
} from "@/lib/app-types";
import type { ChatMessage, Member } from "@/lib/chat-types";
import {
  MEDIA_E2EE_PROTOCOL_VERSION,
  describeMediaE2EERejection,
  negotiateMediaE2EE,
} from "@/lib/call-media-capabilities";
import { formatMessagePreview, resolveCallPeerDisplayName } from "@/lib/chat-message-content";
import {
  EMPTY_CHANNEL_COMPOSER_STATE,
  getChannelDraft,
  resolveChannelQuiet,
  setChannelDraft,
  setChannelQuiet,
  shouldSendComposerOnEnter,
} from "@/lib/composer-channel-state";
import { TemplateCallSurface } from "@/components/template/TemplateCallSurface";
import { TemplateWorkspace } from "@/components/template/TemplateWorkspace";

const MEMBERS: Member[] = [
  {
    user_id: "11111111-1111-1111-1111-111111111111",
    username: "alice",
    display_name: "Алиса",
    role: "admin",
    identity_pubkey: "p1",
    online: true,
    status_text: "",
    status_color: "#22c55e",
    online_device_ids: ["dev-a"],
  },
  {
    user_id: "22222222-2222-2222-2222-222222222222",
    username: "bob",
    display_name: "Боб",
    role: "member",
    identity_pubkey: "p2",
    online: true,
    status_text: "",
    status_color: "#22c55e",
    online_device_ids: ["dev-b"],
  },
];

const SESSION: SessionData = {
  token: "tok",
  userId: MEMBERS[0].user_id,
  username: "alice",
  role: "admin",
  deviceId: "dev-a",
  kekB64: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
  bundleVersion: 1,
  bundle: {
    v: 1,
    auth_seed: "s1",
    identity_seed: "s2",
    room_keys: { "1": "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA" },
  },
};

const CHANNELS: Channel[] = [
  { channel_id: "general", name: "общий", kind: "text" },
  { channel_id: "voice-general", name: "Гостиная", kind: "voice", max_participants: 10 },
];

describe("PR 2 Voice Audio, E2EE Consistency & Chat UX Regressions", () => {
  it("HC-02: fails closed when peer requires Media E2EE v4 on an unsupported browser or disabled setting", () => {
    const unsupported = negotiateMediaE2EE(true, true, MEDIA_E2EE_PROTOCOL_VERSION, false);
    expect(unsupported.accepted).toBe(false);
    expect(unsupported.reason).toBe("local_browser_unsupported");
    expect(describeMediaE2EERejection(unsupported.reason)).toContain("Encoded Transform");

    const disabled = negotiateMediaE2EE(false, true, MEDIA_E2EE_PROTOCOL_VERSION, true);
    expect(disabled.accepted).toBe(false);
    expect(disabled.reason).toBe("peer_requires_disabled_feature");

    const compatible = negotiateMediaE2EE(true, true, MEDIA_E2EE_PROTOCOL_VERSION, true);
    expect(compatible).toEqual({ accepted: true, enabled: true });

    const standardCall = negotiateMediaE2EE(false, false, 0, false);
    expect(standardCall).toEqual({ accepted: true, enabled: false });
  });

  it("HC-03: formats legacy CALL::: records without raw UUIDs across preview and timeline", () => {
    const knownCallMsg: ChatMessage = {
      seq: 10,
      message_id: "m-call-1",
      channel_id: "general",
      sender_user_id: MEMBERS[0].user_id,
      sender_device_id: "dev-a",
      key_epoch: 1,
      text: `📞CALL:::${MEMBERS[1].user_id}:::04:12`,
      created_at: 1700000100,
    };
    const previewKnown = formatMessagePreview(knownCallMsg, MEMBERS);
    expect(previewKnown).toBe("Звонок с Боб · 04:12");
    expect(previewKnown).not.toContain("CALL:::");
    expect(previewKnown).not.toContain(MEMBERS[1].user_id);

    const unknownUuid = "99999999-9999-4999-8999-999999999999";
    expect(resolveCallPeerDisplayName(unknownUuid, MEMBERS)).toBe("участником");

    const html = renderToStaticMarkup(
      <TemplateWorkspace
        session={SESSION}
        wsConnected={true}
        showReconnectingBanner={false}
        pingMs={12}
        myPresenceStatus="online"
        onChangePresenceStatus={() => {}}
        apiFetch={async () => ({})}
        channels={CHANNELS}
        activeChannelId="general"
        onSelectChannel={() => {}}
        onCreateChannel={async () => {}}
        onOpenOrCreateDM={async () => {}}
        members={MEMBERS}
        unreadByChannel={{}}
        messages={[knownCallMsg]}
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
        modules={[]}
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
        onOpenWhiteboard={() => {}}
        onOpenKanban={() => {}}
        onOpenTamagotchi={() => {}}
        onOpenMediaPlayer={() => {}}
        onOpenSoundpad={() => {}}
      />,
    );
    expect(html).toContain('data-testid="call-history-card"');
    expect(html).toContain("Боб");
    expect(html).toContain("04:12");
    expect(html).not.toContain("📞CALL:::");
  });

  it("HC-10: isolates drafts & quiet overrides per channel and guards coarse-pointer/IME Enter", () => {
    let st = EMPTY_CHANNEL_COMPOSER_STATE;
    st = setChannelDraft(st, "chan-a", "черновик для A");
    expect(getChannelDraft(st, "chan-a")).toBe("черновик для A");
    expect(getChannelDraft(st, "chan-b")).toBe("");

    st = setChannelQuiet(st, "chan-a", true);
    expect(resolveChannelQuiet(st, "chan-a", false)).toBe(true);
    expect(resolveChannelQuiet(st, "chan-b", false)).toBe(false);
    expect(resolveChannelQuiet(st, "chan-b", true)).toBe(true);
    expect(resolveChannelQuiet(st, "chan-a", false)).toBe(true);

    expect(shouldSendComposerOnEnter({ key: "Enter", shiftKey: false, isComposing: false }, true, false)).toBe(true);
    expect(shouldSendComposerOnEnter({ key: "Enter", shiftKey: true, isComposing: false }, true, false)).toBe(false);
    expect(shouldSendComposerOnEnter({ key: "Enter", shiftKey: false, isComposing: true }, true, false)).toBe(false);
    expect(shouldSendComposerOnEnter({ key: "Enter", shiftKey: false, isComposing: false }, true, true)).toBe(false);
    expect(shouldSendComposerOnEnter({ key: "Enter", shiftKey: false, isComposing: false }, false, false)).toBe(false);
  });

  it("HC-01 & HC-12: renders honest audio diagnostics and group voice P2P recipient picker", () => {
    const participants: VoiceParticipant[] = [
      {
        user_id: MEMBERS[0].user_id,
        device_id: "dev-a",
        muted: false,
        deafened: false,
        cam_on: false,
        screen_on: false,
        speaking: false,
        joined_at: 100,
      },
      {
        user_id: MEMBERS[1].user_id,
        device_id: "dev-b",
        muted: false,
        deafened: false,
        cam_on: false,
        screen_on: false,
        speaking: true,
        joined_at: 101,
      },
    ];
    const html = renderToStaticMarkup(
      <TemplateCallSurface
        callStatus="connected"
        callTopology="sfu"
        activeVoiceChannelId="voice-general"
        voiceChannel={CHANNELS[1]}
        voiceParticipants={participants}
        peerMember={null}
        selfMember={MEMBERS[0]}
        members={MEMBERS}
        callConnectedAt={Date.now() - 8000}
        iceState="failed"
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
        audioDiagnostics={{
          localAudioTrack: "live",
          outboundAudioPackets: 42,
          inboundAudioPackets: 0,
          inboundAudioBytes: 0,
          remoteAudioLevel: 0,
          remoteTrackCount: 0,
          e2eeDecryptFailures: 0,
        }}
        inlineDock={true}
        detached={false}
        onToggleDetached={() => {}}
        onReturnToChat={() => {}}
        onToggleMic={() => {}}
        onToggleDeafen={() => {}}
        onToggleCam={() => {}}
        onToggleScreen={() => {}}
        onOpenSoundpad={() => {}}
        onOpenStreamSettings={() => {}}
        onFinish={() => {}}
        onFullscreenStream={() => {}}
        p2pSendProgress={null}
        p2pRecvProgress={null}
        onSendP2PFile={() => {}}
        onSendGroupP2PFile={async () => {}}
        onCancelP2P={() => {}}
        incomingCall={null}
        onAcceptIncoming={() => {}}
        onRejectIncoming={() => {}}
      />,
    );
    expect(html).toContain('id="call-transfer"');
    expect(html).toContain('id="transfer-recipient"');
    expect(html).toContain("Нет связи (ICE)");
    expect(html).toContain('id="call-audio-diagnostic"');
    expect(html).toContain("Сетевое соединение ICE не установлено");
  });

  it("HC-13: decouples voice room chevron expansion from joined state and shows +X overflow above 5 peers", () => {
    const sixParticipants: VoiceParticipant[] = Array.from({ length: 6 }, (_, i) => ({
      user_id: `u-${i}`,
      device_id: `dev-${i}`,
      muted: false,
      deafened: false,
      cam_on: false,
      screen_on: false,
      speaking: i === 0,
      joined_at: 100 + i,
    }));
    const voiceRooms: VoiceRoomsMap = { "voice-general": sixParticipants };

    const html = renderToStaticMarkup(
      <TemplateWorkspace
        session={SESSION}
        wsConnected={true}
        showReconnectingBanner={false}
        pingMs={10}
        myPresenceStatus="online"
        onChangePresenceStatus={() => {}}
        apiFetch={async () => ({})}
        channels={CHANNELS}
        activeChannelId="voice-general"
        onSelectChannel={() => {}}
        onCreateChannel={async () => {}}
        onOpenOrCreateDM={async () => {}}
        members={MEMBERS}
        unreadByChannel={{}}
        messages={[]}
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
        activeVoiceChannelId="voice-general"
        callStatus="connected"
        callTopology="sfu"
        callConnectedAt={Date.now() - 1000}
        iceState="connected"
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
        modules={[]}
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
        onOpenWhiteboard={() => {}}
        onOpenKanban={() => {}}
        onOpenTamagotchi={() => {}}
        onOpenMediaPlayer={() => {}}
        onOpenSoundpad={() => {}}
      />,
    );
    // Joined room starts collapsed until expanded -> chevron aria-expanded="false" and +1 overflow shown!
    expect(html).toContain('data-joined="true"');
    expect(html).toContain('class="icon voice-expand" aria-expanded="false"');
    expect(html).toContain('class="voice-more">+1</button>');
  });
});

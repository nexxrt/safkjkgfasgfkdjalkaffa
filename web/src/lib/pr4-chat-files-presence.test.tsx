import React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it, vi } from "vitest";
import { TemplateWorkspace } from "@/components/template/TemplateWorkspace";
import { TemplateFilesDialog } from "@/components/template/TemplateFilesDialog";
import { TemplateAvatar } from "@/components/template/TemplateAvatar";
import { DEFAULT_CLIENT_SETTINGS, type Channel, type SessionData } from "@/lib/app-types";
import type { ChatMessage, Member } from "@/lib/chat-types";
import { EMPTY_AUDIO_DIAGNOSTICS } from "@/hooks/useCallManager";

const SESSION: SessionData = {
  token: "tok",
  userId: "u1",
  username: "alice",
  role: "admin",
  deviceId: "d1",
  kekB64: "",
  bundleVersion: 1,
  bundle: {
    v: 1,
    auth_seed: "seed1",
    identity_seed: "seed2",
    room_keys: {},
  },
};

const MEMBERS: Member[] = [
  {
    user_id: "u1",
    username: "alice",
    display_name: "Alice",
    role: "admin",
    online: true,
    presence_status: "online",
    status_text: "",
    status_color: "",
    avatar_color: "",
    avatar_url: "",
    bio: "",
    identity_pubkey: "",
    online_device_ids: ["d1"],
  },
  {
    user_id: "u2",
    username: "bob",
    display_name: "Bob",
    role: "member",
    online: true,
    presence_status: "idle",
    status_text: "",
    status_color: "",
    avatar_color: "",
    avatar_url: "",
    bio: "",
    identity_pubkey: "",
    online_device_ids: ["d2"],
  },
  {
    user_id: "u3",
    username: "carol",
    display_name: "Carol",
    role: "member",
    online: true,
    presence_status: "dnd",
    status_text: "",
    status_color: "",
    avatar_color: "",
    avatar_url: "",
    bio: "",
    identity_pubkey: "",
    online_device_ids: ["d3"],
  },
  {
    user_id: "u4",
    username: "dave",
    display_name: "Dave",
    role: "member",
    online: false,
    presence_status: "online",
    status_text: "",
    status_color: "",
    avatar_color: "",
    avatar_url: "",
    bio: "",
    identity_pubkey: "",
    online_device_ids: [],
  },
];

const CHANNELS: Channel[] = [
  { channel_id: "general", name: "общий", kind: "text" },
  { channel_id: "voice-1", name: "Гостиная", kind: "voice", max_participants: 10 },
  { channel_id: "dm-bob", name: "Bob", kind: "dm", allowed_users: ["u1", "u2"], dm_peer_key: "u1:u2" },
];

const MSGS: ChatMessage[] = [
  {
    seq: 10,
    message_id: "m-10",
    channel_id: "general",
    sender_user_id: "u1",
    sender_device_id: "d1",
    key_epoch: 1,
    text: "Первое сообщение",
    created_at: 1700000100,
    delivery_status: "sent",
  },
  {
    seq: 11,
    message_id: "m-11",
    channel_id: "general",
    sender_user_id: "u1",
    sender_device_id: "d1",
    key_epoch: 1,
    text: "Второе сгруппированное",
    created_at: 1700000120,
    delivery_status: "sent",
  },
  {
    seq: 12,
    message_id: "m-12",
    channel_id: "general",
    sender_user_id: "u2",
    sender_device_id: "d2",
    key_epoch: 1,
    text: "Файл: spec.pdf",
    file_blob_id: "blob-12",
    file_name: "spec.pdf",
    file_size: 2048,
    created_at: 1700000150,
    delivery_status: "sent",
  },
];

describe("PR 4 Chat UX, sidebar order, read receipts, progress bars, cross-channel files & presence dots", () => {
  it("renders sidebar sections in exact order: Text -> Voice -> Direct Messages", () => {
    const html = renderToStaticMarkup(
      <TemplateWorkspace
        session={SESSION}
        wsConnected={true}
        showReconnectingBanner={false}
        pingMs={12}
        myPresenceStatus="online"
        onChangePresenceStatus={vi.fn()}
        apiFetch={vi.fn().mockResolvedValue({})}
        channels={CHANNELS}
        activeChannelId="general"
        onSelectChannel={vi.fn()}
        onCreateChannel={vi.fn()}
        onOpenOrCreateDM={vi.fn()}
        members={MEMBERS}
        unreadByChannel={{}}
        messages={MSGS}
        feedRef={{ current: null }}
        hasMore={false}
        loadingOlder={false}
        onLoadOlder={vi.fn()}
        replyingTo={null}
        setReplyingTo={vi.fn()}
        editingMsg={null}
        setEditingMsg={vi.fn()}
        silentSend={false}
        setSilentSend={vi.fn()}
        onSendMessage={vi.fn()}
        onSaveEditMessage={vi.fn()}
        onDeleteMessage={vi.fn()}
        onPinMessage={vi.fn()}
        onToggleReaction={vi.fn()}
        onToggleTodoItem={vi.fn()}
        onVotePoll={vi.fn()}
        onRetryMessage={vi.fn()}
        onDeleteFailedMessage={vi.fn()}
        onUploadFile={vi.fn()}
        uploadingFile={true}
        activeUploadProgress={{
          id: "up-1",
          direction: "upload",
          fileName: "archive.zip",
          phase: "uploading",
          loadedBytes: 512000,
          totalBytes: 1024000,
          percent: 50,
        }}
        fileTransfers={{
          "m-12": {
            id: "dl-12",
            direction: "download",
            fileName: "spec.pdf",
            phase: "decrypting",
            loadedBytes: 1024,
            totalBytes: 2048,
            percent: 75,
          },
        }}
        onDownloadFile={vi.fn()}
        inlineImageUrls={{}}
        onEnsureInlineImage={vi.fn()}
        typingUserIds={[]}
        onComposerTyping={vi.fn()}
        readUpToByPeer={{ u2: 11 }}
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
        modules={[]}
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
        onOpenWhiteboard={vi.fn()}
        onOpenKanban={vi.fn()}
        onOpenSoundpad={vi.fn()}
      />,
    );

    // 1. Sidebar order: Text -> Voice -> Direct Messages
    const idxText = html.indexOf('id="channels"');
    const idxVoice = html.indexOf('id="voice-channels"');
    const idxDm = html.indexOf('id="direct-chats"');
    expect(idxText).toBeGreaterThan(-1);
    expect(idxVoice).toBeGreaterThan(idxText);
    expect(idxDm).toBeGreaterThan(idxVoice);

    // 2. Viewport read receipt attributes + single grouped receipt on consecutive own burst (Kanban #1)
    expect(html).toContain('data-message-seq="10"');
    expect(html).toContain('data-message-seq="11"');
    expect(html).toContain('data-message-id="m-11"');
    expect(html).toContain('class="entry own continuation"');
    expect((html.match(/class="receipt"/g) || []).length).toBe(1);
    expect(html).toContain('data-read="true"');
    expect(html).toContain("✓✓");

    // 3. Upload & download progress bars in chat
    expect(html).toContain('data-testid="chat-upload-progress"');
    expect(html).toContain("archive.zip");
    expect(html).toContain("50%");
    expect(html).toContain('data-testid="chat-download-progress"');
    expect(html).toContain("Расшифровка E2EE…");
    expect(html).toContain("75%");

    // 4. Avatar presence badges across DM menu, roster, and chat messages
    expect(html).toContain('data-presence-dot="online"');
    expect(html).toContain('data-presence-dot="idle"');
    expect(html).toContain('data-presence-dot="dnd"');
    expect(html).toContain('data-presence-dot="offline"');
  });

  it("renders cross-channel File Manager channel/DM selector with files from both channels and DMs", () => {
    const crossMsgs: ChatMessage[] = [
      ...MSGS,
      {
        seq: 25,
        message_id: "m-dm-file",
        channel_id: "dm-bob",
        sender_user_id: "u2",
        sender_device_id: "d2",
        key_epoch: 1,
        text: "Файл: contract.docx",
        file_blob_id: "blob-dm",
        file_name: "contract.docx",
        file_size: 4096,
        created_at: 1700000250,
      },
    ];
    const html = renderToStaticMarkup(
      <TemplateFilesDialog
        open={true}
        onClose={vi.fn()}
        messages={crossMsgs}
        channels={CHANNELS}
        members={MEMBERS}
        activeChannelId="general"
        onSaveFileAs={vi.fn()}
        onJumpToMessage={vi.fn()}
        onUploadFile={vi.fn()}
      />,
    );
    expect(html).toContain('data-testid="file-channel-filter"');
    expect(html).toContain("Все каналы и ЛС");
    expect(html).toContain("# общий");
    expect(html).toContain("ЛС · Bob");
    expect(html).toContain("spec.pdf");
    expect(html).toContain("contract.docx");
  });

  it("maps member online & presence_status to exact TemplateAvatar presence dot states", () => {
    for (const [idx, expected] of [
      [0, "online"],
      [1, "idle"],
      [2, "dnd"],
      [3, "offline"],
    ] as const) {
      const html = renderToStaticMarkup(<TemplateAvatar member={MEMBERS[idx]} showStatus />);
      expect(html).toContain(`data-presence-dot="${expected}"`);
    }
  });
});

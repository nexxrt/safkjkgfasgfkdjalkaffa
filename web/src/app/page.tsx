"use client";

import React, { useCallback, useEffect, useRef, useState } from "react";
import dynamic from "next/dynamic";
import packageJson from "../../package.json";
import { Minimize2, ZoomIn, ZoomOut } from "lucide-react";
import {
  b64uDecode,
  b64uEncode,
  encryptBundle,
  encryptMessage,
  randomBytes,
  safetyCode,
  sealRoomKey,
  type UserKeyBundle,
} from "@/lib/crypto";
import { getAndroidBridge } from "@/lib/sound";
import { stripProfileSettings } from "@/lib/profile-settings";
import { normalizeSharedMediaURL, type SharedMediaQueueItem, type SharedMediaState } from "@/lib/shared-media-types";
import { sendWsEvent } from "@/lib/ws-send";
import {
  DEFAULT_CLIENT_SETTINGS,
  formatDuration,
  isImageName,
  type Channel,
} from "@/lib/app-types";
import type { ChatMessage } from "@/lib/chat-types";
import { FxOverlay } from "@/components/FxOverlay";
import { OnboardingView } from "@/components/OnboardingView";
import type { ClientSettings, SettingsTab } from "@/components/SettingsModal";
import type { BoardStroke } from "@/components/WhiteboardModal";
import { VideoTile } from "@/components/call/MediaTiles";
import { TotpResetSetupModal } from "@/components/auth/TotpResetSetupModal";
import { ServerMonitorModal, type TelemetryPoint } from "@/components/ServerMonitorModal";
import { FilesPanel } from "@/components/chat/FilesPanel";
import { TamagotchiPet } from "@/components/TamagotchiPet";
import { TemplateWorkspace } from "@/components/template/TemplateWorkspace";
import { StudioDialog } from "@/components/template/TemplateDialogs";
import { TIcon } from "@/components/template/TemplateIcons";
import { BUILTIN_MODULE_IDS, useModules } from "@/modules/registry";
import { useTypingIndicator } from "@/hooks/useTypingIndicator";
import { useOutboxAndSync } from "@/hooks/useOutboxAndSync";
import { useAuthSession } from "@/hooks/useAuthSession";
import { useP2PFileTransfer } from "@/hooks/useP2PFileTransfer";
import { useCallManager } from "@/hooks/useCallManager";
import { useChatMessages } from "@/hooks/useChatMessages";
import {
  useWebSocketConnection,
  type WbRemoteCursorsState,
  type WbRemoteEventState,
} from "@/hooks/useWebSocketConnection";

const SettingsModal = dynamic(() => import("@/components/SettingsModal").then((m) => m.SettingsModal), { ssr: false });
const SharedMediaPlayer = dynamic(
  () => import("@/components/SharedMediaPlayer").then((m) => m.SharedMediaPlayer),
  { ssr: false },
);
const SoundpadModal = dynamic(() => import("@/components/SoundpadModal").then((m) => m.SoundpadModal), { ssr: false });
const WhiteboardModal = dynamic(
  () => import("@/components/WhiteboardModal").then((m) => m.WhiteboardModal),
  { ssr: false },
);
const KanbanBoardModal = dynamic(
  () => import("@/components/KanbanBoardModal").then((m) => m.KanbanBoardModal),
  { ssr: false },
);

export default function HyperCordPage() {
  const wsRef = useRef<WebSocket | null>(null);
  const [wsConnected, setWsConnected] = useState(false);
  const forceReconnectRef = useRef<(() => void) | null>(null);
  const [activeChannelId, setActiveChannelId] = useState("general");
  const activeChannelRef = useRef(activeChannelId);
  activeChannelRef.current = activeChannelId;
  const [callError, setCallError] = useState<string | null>(null);

  // Feature modal & overlay state
  const [showSettings, setShowSettings] = useState(false);
  const [settingsInitialTab, setSettingsInitialTab] = useState<SettingsTab>("profile");
  const [showMonitor, setShowMonitor] = useState(false);
  const [showTamagotchi, setShowTamagotchi] = useState(false);
  const [telemetryHistory, setTelemetryHistory] = useState<TelemetryPoint[]>([]);
  const [cipherEmojis, setCipherEmojis] = useState<string[] | null>(null);
  const [showSoundpad, setShowSoundpad] = useState(false);
  const [showBoard, setShowBoard] = useState(false);
  const [showKanban, setShowKanban] = useState(false);
  const [kanbanFocusTaskId, setKanbanFocusTaskId] = useState<string | null>(null);
  const [kanbanInitialDraft, setKanbanInitialDraft] = useState<{ title?: string; description?: string } | null>(null);
  const [kanbanSyncNonce, setKanbanSyncNonce] = useState(0);
  const [wbRemoteEvent, setWbRemoteEvent] = useState<WbRemoteEventState | null>(null);
  const [wbRemoteCursors, setWbRemoteCursors] = useState<WbRemoteCursorsState>({});
  const [incomingStroke, setIncomingStroke] = useState<BoardStroke | null>(null);
  const [boardClearSignal, setBoardClearSignal] = useState(0);
  const [showFilesDrawer, setShowFilesDrawer] = useState(false);
  const [filesSearch, setFilesSearch] = useState("");
  const [filesFilter, setFilesFilter] = useState<"all" | "image" | "doc" | "media">("all");
  const [filesViewMode, setFilesViewMode] = useState<"list" | "grid">("list");
  const [showMediaPlayer, setShowMediaPlayer] = useState(false);
  const [sharedMedia, setSharedMedia] = useState<SharedMediaState | null>(null);
  const [peeActive, setPeeActive] = useState(false);
  const [doodooActive, setDoodooActive] = useState(false);
  const [megadoodooActive, setMegadoodooActive] = useState(false);
  const [goydaActive, setGoydaActive] = useState(false);
  const [silentSend, setSilentSend] = useState(false);

  // Inline decrypted image object URLs keyed by file_blob_id
  const [inlineImageUrls, setInlineImageUrls] = useState<Record<string, string>>({});
  const inlineImageUrlsRef = useRef<Record<string, string>>(inlineImageUrls);
  inlineImageUrlsRef.current = inlineImageUrls;
  const inlineImageLoadingRef = useRef<Set<string>>(new Set());

  // Fullscreen stream gesture state
  const [fsZoom, setFsZoom] = useState(1);
  const [fsPan, setFsPan] = useState({ x: 0, y: 0 });
  const fsGestureRef = useRef<{
    mode: "none" | "pan" | "pinch";
    startX: number;
    startY: number;
    origPanX: number;
    origPanY: number;
    startDist: number;
    origZoom: number;
    lastTap: number;
  }>({ mode: "none", startX: 0, startY: 0, origPanX: 0, origPanY: 0, startDist: 0, origZoom: 1, lastTap: 0 });

  const [clientSettings, setClientSettings] = useState<ClientSettings>(() => {
    if (typeof window === "undefined") return DEFAULT_CLIENT_SETTINGS;
    try {
      const raw = localStorage.getItem("hc_client_settings");
      if (raw) {
        return {
          ...DEFAULT_CLIENT_SETTINGS,
          ...stripProfileSettings(JSON.parse(raw) as Partial<ClientSettings>),
        };
      }
    } catch {}
    return DEFAULT_CLIENT_SETTINGS;
  });
  const clientSettingsRef = useRef(clientSettings);
  useEffect(() => {
    clientSettingsRef.current = clientSettings;
    getAndroidBridge()?.setCallNotifyMode?.(clientSettings.callNotifyMode || "always");
  }, [clientSettings]);

  const logoutCleanupRef = useRef<() => void>(() => {});
  const auth = useAuthSession({
    onChannelFromBroadcast: (channelId) => setActiveChannelId(channelId),
    onInitialChannelRestored: (channelId) => setActiveChannelId(channelId),
    onLogoutCleanup: () => logoutCleanupRef.current(),
  });

  const modulesMgr = useModules({
    token: auth.session?.token ?? null,
    apiFetch: auth.apiFetch,
  });

  const typing = useTypingIndicator();
  const p2p = useP2PFileTransfer({
    currentRoomKey: auth.currentRoomKey,
    currentRoomKeyRef: auth.currentRoomKeyRef,
    setCallError,
  });

  const reconcileRef = useRef<((persisted: Array<{ message_id: string; seq?: number }>) => void) | null>(null);
  const chat = useChatMessages({
    session: auth.session,
    sessionRef: auth.sessionRef,
    wsRef,
    forceReconnectRef,
    wsConnected,
    activeChannelId,
    setActiveChannelId,
    activeChannelRef,
    currentRoomKey: auth.currentRoomKey,
    currentRoomKeyRef: auth.currentRoomKeyRef,
    apiFetch: auth.apiFetch,
    setCallError,
    silentSend,
    setShowMediaPlayer,
    setShowSoundpad,
    setShowBoard,
    setShowKanban,
    setShowFilesDrawer,
    setCipherEmojis,
    onClearComposer: () => {},
    onMessagesLoaded: (decoded) => reconcileRef.current?.(decoded),
  });

  const outbox = useOutboxAndSync({
    wsRef,
    forceReconnectRef,
    setMessages: chat.setMessages,
  });
  reconcileRef.current = outbox.reconcileDeliveredMessages;

  const call = useCallManager({
    sessionRef: auth.sessionRef,
    wsRef,
    currentRoomKey: auth.currentRoomKey,
    clientSettingsRef,
    setClientSettings,
    setCallError,
    apiFetch: auth.apiFetch,
    fileDcRef: p2p.fileDcRef,
    setupFileDataChannel: p2p.setupFileDataChannel,
    resetP2POnCallCleanup: p2p.resetP2POnCallCleanup,
    membersRef: chat.membersRef,
  });

  const revokeInlineImages = useCallback(() => {
    for (const url of Object.values(inlineImageUrlsRef.current)) {
      try {
        URL.revokeObjectURL(url);
      } catch {}
    }
    inlineImageLoadingRef.current.clear();
    setInlineImageUrls({});
  }, []);

  useEffect(() => () => revokeInlineImages(), [revokeInlineImages]);

  logoutCleanupRef.current = () => {
    typing.resetTyping();
    outbox.clearOutbox();
    chat.setMessages([]);
    chat.setChannels([]);
    chat.setMembers([]);
    call.cleanupCall(false);
    revokeInlineImages();
    void chat.clearLocalSearchIndex().catch(() => {});
  };

  const wsConn = useWebSocketConnection({
    session: auth.session,
    sessionRef: auth.sessionRef,
    wsRef,
    wsConnected,
    setWsConnected,
    forceReconnectRef,
    activeChannelRef,
    messagesRef: chat.messagesRef,
    membersRef: chat.membersRef,
    isAtBottomRef: chat.isAtBottomRef,
    feedRef: chat.feedRef,
    clientSettingsRef,
    persistSession: auth.persistSession,
    apiFetch: auth.apiFetch,
    syncRoomKeys: auth.syncRoomKeys,
    refreshMembers: chat.refreshMembers,
    refreshChannels: chat.refreshChannels,
    decodeWireMessage: chat.decodeWireMessage,
    loadChannelMessages: chat.loadChannelMessages,
    sendChannelRead: chat.sendChannelRead,
    syncVisibleReadReceipts: chat.syncVisibleReadReceipts,
    restoreOutboxForUser: outbox.restoreOutboxForUser,
    flushOutbox: outbox.flushOutbox,
    markMessageDelivered: outbox.markMessageDelivered,
    reconcileDeliveredMessages: outbox.reconcileDeliveredMessages,
    markMessageFailed: outbox.markMessageFailed,
    handleIncomingTyping: typing.handleIncomingTyping,
    clearPeerTyping: typing.clearPeerTyping,
    handleIncomingCallSignal: call.handleIncomingCallSignal,
    handleIncomingSfuEvent: call.handleIncomingSfuEvent,
    handleIncomingVoiceEvent: call.handleIncomingVoiceEvent,
    handleModuleWsEvent: modulesMgr.handleModuleWsEvent,
    setMessages: chat.setMessages,
    setMembers: chat.setMembers,
    setHasMoreByChannel: chat.setHasMoreByChannel,
    setHasNewerByChannel: chat.setHasNewerByChannel,
    setUnreadBelow: chat.setUnreadBelow,
    setUnreadByChannel: chat.setUnreadByChannel,
    setReadUpToByChannelPeer: chat.setReadUpToByChannelPeer,
    setAllFilesDeleted: chat.setAllFilesDeleted,
    setDeletedBlobIds: chat.setDeletedBlobIds,
    setSharedMedia,
    setShowMediaPlayer,
    setIncomingStroke,
    setBoardClearSignal,
    setWbRemoteEvent,
    setWbRemoteCursors,
    setKanbanSyncNonce,
    setPeeActive,
    setDoodooActive,
    setMegadoodooActive,
    setGoydaActive,
  });

  // Fetch active shared media state on channel switch for late joiners
  useEffect(() => {
    const tok = auth.sessionRef.current?.token;
    if (tok && activeChannelId) {
      fetch(`/api/media/state?channel_id=${encodeURIComponent(activeChannelId)}`, {
        headers: { Authorization: `Bearer ${tok}` },
      })
        .then((r) => (r.ok ? r.json() : null))
        .then((d) => {
          if (!d || !d.state || activeChannelRef.current !== activeChannelId) return;
          const st = d.state as Record<string, unknown>;
          const mediaURL = normalizeSharedMediaURL(String(st.url || ""));
          if (!mediaURL) return;
          const action = String(st.action || "");
          if (action === "close") return;
          setSharedMedia({
            url: mediaURL,
            title: String(st.title || mediaURL).slice(0, 512),
            playing: action === "load" || action === "play" || action === "seek",
            time: Number(st.time ?? 0),
            updatedAt: Date.now(),
            fromUser: String(st.from_user_id || ""),
            queue: Array.isArray(st.queue) ? (st.queue as SharedMediaQueueItem[]) : [],
          });
        })
        .catch(() => {});
    }
  }, [activeChannelId, auth.sessionRef]);

  // Register static-only PWA Service Worker + Android Share Sheet text handoff
  useEffect(() => {
    if (typeof window === "undefined") return;
    if ("serviceWorker" in navigator && window.isSecureContext) {
      navigator.serviceWorker.register("/sw.js").catch(() => {});
    }
    const w = window as unknown as { __hcNativeShareText?: (text: string) => void };
    w.__hcNativeShareText = (sharedText: string) => {
      if (typeof sharedText === "string" && sharedText.trim()) {
        window.dispatchEvent(new CustomEvent("hc-native-share-text", { detail: sharedText }));
      }
    };
    return () => {
      delete w.__hcNativeShareText;
    };
  }, []);

  // Telemetry history sampling for ServerMonitorModal
  const telemetryLatestRef = useRef({ pingMs: 0, wsConnected: false, packetLossPct: 0 });
  const telemetryHasConnectedRef = useRef(false);
  if (wsConnected) telemetryHasConnectedRef.current = true;
  telemetryLatestRef.current = {
    pingMs: wsConn.pingMs,
    wsConnected,
    packetLossPct: call.packetLossPct,
  };
  const sessionUserId = auth.session?.userId ?? null;
  useEffect(() => {
    if (!sessionUserId) {
      telemetryHasConnectedRef.current = false;
      setTelemetryHistory([]);
      return;
    }
    const sample = () => {
      const cur = telemetryLatestRef.current;
      if (!cur.wsConnected && !telemetryHasConnectedRef.current) return;
      const point: TelemetryPoint = {
        ts: Date.now(),
        pingMs: cur.wsConnected ? cur.pingMs : 0,
        available: cur.wsConnected ? 100 : 0,
        packetLossPct: cur.packetLossPct,
      };
      setTelemetryHistory((prev) => [...prev.slice(-59), point]);
    };
    sample();
    const timer = setInterval(sample, 5000);
    return () => clearInterval(timer);
  }, [sessionUserId]);

  const handleEnsureInlineImage = useCallback(
    (msg: ChatMessage) => {
      const blobId = msg.file_blob_id;
      if (!blobId || !isImageName(msg.file_name)) return;
      if (inlineImageUrlsRef.current[blobId] || inlineImageLoadingRef.current.has(blobId)) return;
      if (chat.allFilesDeleted || chat.deletedBlobIds.has(blobId)) return;
      inlineImageLoadingRef.current.add(blobId);
      void chat
        .fetchDecryptedFile(msg, 24 * 1024 * 1024, false)
        .then((bytes) => {
          if (!bytes) return;
          const lower = (msg.file_name || "").toLowerCase();
          const mime = lower.endsWith(".png")
            ? "image/png"
            : lower.endsWith(".webp")
            ? "image/webp"
            : lower.endsWith(".gif")
            ? "image/gif"
            : "image/jpeg";
          const url = URL.createObjectURL(new Blob([bytes as unknown as BlobPart], { type: mime }));
          bytes.fill(0);
          setInlineImageUrls((prev) => (prev[blobId] ? prev : { ...prev, [blobId]: url }));
        })
        .catch(() => {})
        .finally(() => {
          inlineImageLoadingRef.current.delete(blobId);
        });
    },
    [chat],
  );

  const handleSelectChannel = useCallback(
    (channelId: string) => {
      setActiveChannelId(channelId);
      chat.setUnreadBelow(0);
      chat.setUnreadByChannel((prev) => ({ ...prev, [channelId]: 0 }));
      chat.isAtBottomRef.current = true;
      chat.setIsAtBottom(true);
      auth.bcRef.current?.postMessage({ type: "channel", channelId });
      chat.loadChannelMessages(channelId, 0).catch(() => {});
    },
    [auth.bcRef, chat],
  );

  const handleCreateChannel = useCallback(
    async (name: string, kind: "text" | "voice", maxParticipants: number) => {
      const res = await auth.apiFetch("/api/channels", {
        method: "POST",
        body: JSON.stringify({
          name: name.trim(),
          kind,
          ...(kind === "voice" ? { max_participants: maxParticipants } : {}),
        }),
      });
      await chat.refreshChannels();
      const createdId = typeof res.channel_id === "string" ? res.channel_id : null;
      if (createdId && kind === "text") {
        handleSelectChannel(createdId);
      }
    },
    [auth, chat, handleSelectChannel],
  );

  const handleOpenOrCreateDM = useCallback(
    async (peerUserId: string) => {
      const res = await auth.apiFetch("/api/channels/dm", {
        method: "POST",
        body: JSON.stringify({ user_id: peerUserId }),
      });
      const channel = (res.channel as Channel | undefined) || (res as unknown as Channel);
      const cid = channel?.channel_id;
      await chat.refreshChannels();
      if (cid) handleSelectChannel(cid);
    },
    [auth, chat, handleSelectChannel],
  );

  const handleSaveEditMessage = useCallback(
    async (msg: ChatMessage, newText: string) => {
      const sess = auth.sessionRef.current;
      if (!sess) return;
      const epochKeyB64 = sess.bundle.room_keys[String(msg.key_epoch)];
      if (!epochKeyB64) {
        setCallError("Нет ключа комнаты для эпохи этого сообщения.");
        return;
      }
      const editBody: Record<string, unknown> = {
        text: newText,
        ...(msg.reply_to ? { reply_to: msg.reply_to } : {}),
        ...(msg.thread_root_id ? { thread_root_id: msg.thread_root_id } : {}),
        ...(msg.poll ? { poll: msg.poll } : {}),
        ...(msg.file_blob_id
          ? {
              file_blob_id: msg.file_blob_id,
              file_name: msg.file_name,
              file_size: msg.file_size,
              ...(msg.file_width && msg.file_height
                ? { file_width: msg.file_width, file_height: msg.file_height }
                : {}),
              file_key: msg.file_key,
              file_encryption_version: msg.file_encryption_version,
              file_id: msg.file_id,
              file_chunk_size: msg.file_chunk_size,
              file_chunk_count: msg.file_chunk_count,
            }
          : {}),
      };
      const { ciphertext, nonce } = encryptMessage(
        b64uDecode(epochKeyB64),
        msg.message_id,
        msg.sender_device_id || sess.deviceId,
        msg.key_epoch,
        editBody,
      );
      if (!sendWsEvent(wsRef.current, "msg.edit", { message_id: msg.message_id, ciphertext, nonce })) {
        forceReconnectRef.current?.();
        setCallError("Нет соединения с сервером. Попробуйте сохранить чуть позже.");
        return;
      }
      chat.setMessages((prev) =>
        prev.map((m) =>
          m.message_id === msg.message_id ? { ...m, text: newText, edited_at: Math.floor(Date.now() / 1000) } : m,
        ),
      );
      chat.setEditingMsg(null);
    },
    [auth.sessionRef, chat],
  );

  const handleSaveProfile = useCallback(
    async (patch: {
      display_name: string;
      bio: string;
      avatar_color: string;
      avatar_url: string;
      status_text: string;
      status_color: string;
    }) => {
      await auth.apiFetch("/api/users/me/profile", {
        method: "PUT",
        body: JSON.stringify(patch),
      });
      await chat.refreshMembers(auth.sessionRef.current?.token);
    },
    [auth, chat],
  );

  const handleLogout = useCallback(async () => {
    setShowSettings(false);
    try {
      await auth.apiFetch("/api/auth/logout", { method: "POST" });
    } catch {}
    auth.persistSession(null);
  }, [auth]);

  const handleUpdateClientSettings = useCallback(
    (next: ClientSettings) => {
      const prev = clientSettingsRef.current;
      setClientSettings(next);
      try {
        localStorage.setItem("hc_client_settings", JSON.stringify(next));
      } catch {}
      call.applyLiveCallSettings(prev, next);
    },
    [call],
  );

  const typingTimerRef = useRef<number>(0);
  const handleComposerTyping = useCallback(() => {
    const now = Date.now();
    if (now - typingTimerRef.current < 2500) return;
    typingTimerRef.current = now;
    sendWsEvent(wsRef.current, "typing", { channel_id: activeChannelRef.current, active: true });
  }, []);

  if (!auth.session) {
    return (
      <OnboardingView
        error={auth.authError}
        pendingTotp={auth.pendingTotp}
        onLogin={auth.handleLogin}
        onPasskeyLogin={auth.handlePasskeyLogin}
        onStartRegister={auth.handleStartRegister}
        onStartSetup={auth.handleStartSetup}
        onVerifyTotp={auth.handleVerifyTotp}
        onCompleteCaptcha={auth.waitForCaptcha}
        onCancelTotp={() => {
          auth.setPendingTotp(null);
          auth.setAuthError(null);
        }}
      />
    );
  }

  const session = auth.session;
  const lastMessageAt = chat.messages.length > 0 ? chat.messages[chat.messages.length - 1].created_at : 0;
  const typingUserIds = typing.getActiveTypingUserIds(activeChannelId, session.userId);
  const whiteboardEnabled = modulesMgr.isModuleEnabled(BUILTIN_MODULE_IDS.WHITEBOARD);
  const kanbanEnabled = modulesMgr.isModuleEnabled(BUILTIN_MODULE_IDS.KANBAN);
  const tamagotchiEnabled = modulesMgr.isModuleEnabled(BUILTIN_MODULE_IDS.TAMAGOTCHI);

  return (
    <>
      <FxOverlay pee={peeActive} doodoo={doodooActive} megadoodoo={megadoodooActive} goyda={goydaActive} />

      <TemplateWorkspace
        session={session}
        wsConnected={wsConnected}
        showReconnectingBanner={wsConn.showReconnectingBanner}
        pingMs={wsConn.pingMs}
        myPresenceStatus={wsConn.myPresenceStatus}
        onChangePresenceStatus={wsConn.changePresenceStatus}
        apiFetch={auth.apiFetch}
        channels={chat.channels}
        activeChannelId={activeChannelId}
        onSelectChannel={handleSelectChannel}
        onCreateChannel={handleCreateChannel}
        onOpenOrCreateDM={handleOpenOrCreateDM}
        members={chat.members}
        unreadByChannel={chat.unreadByChannel}
        messages={chat.channelMsgs}
        feedRef={chat.feedRef}
        hasMore={Boolean(chat.hasMoreByChannel[activeChannelId])}
        loadingOlder={chat.loadingOlder}
        onLoadOlder={() => {
          const oldestSeq = chat.channelMsgs[0]?.seq;
          if (oldestSeq && oldestSeq > 0) {
            chat.loadChannelMessages(activeChannelId, oldestSeq).catch(() => {});
          }
        }}
        replyingTo={chat.replyingTo}
        setReplyingTo={chat.setReplyingTo}
        editingMsg={chat.editingMsg}
        setEditingMsg={chat.setEditingMsg}
        silentSend={silentSend}
        setSilentSend={setSilentSend}
        onSendMessage={async (text) => {
          await chat.sendTextMessage(text, outbox);
        }}
        onSaveEditMessage={handleSaveEditMessage}
        onDeleteMessage={(msgId) => {
          sendWsEvent(wsRef.current, "msg.delete", { message_id: msgId });
        }}
        onPinMessage={(msgId, pinned) => {
          sendWsEvent(wsRef.current, "msg.pin", { message_id: msgId, pinned });
        }}
        onToggleReaction={chat.toggleReaction}
        onToggleTodoItem={chat.toggleTodoItem}
        onVotePoll={(msgId, idx) => void chat.votePoll(msgId, idx)}
        onRetryMessage={outbox.retryOutboxMessage}
        onDeleteFailedMessage={outbox.deleteOutboxMessage}
        onUploadFile={async (file) => {
          await chat.uploadEncryptedFile(file);
        }}
        uploadingFile={chat.uploadingFile}
        onDownloadFile={chat.saveFileAs}
        inlineImageUrls={inlineImageUrls}
        onEnsureInlineImage={handleEnsureInlineImage}
        typingUserIds={typingUserIds}
        onComposerTyping={handleComposerTyping}
        readUpToByPeer={chat.readUpToByChannelPeer[activeChannelId] || {}}
        voiceRooms={call.voiceRooms}
        activeVoiceChannelId={call.activeVoiceChannelId}
        callStatus={call.callStatus}
        callTopology={call.callTopology}
        callConnectedAt={call.callConnectedAt}
        iceState={call.iceState}
        mediaE2eeActive={call.mediaE2eeActive}
        callError={callError}
        voiceNotice={call.voiceNotice}
        micOn={call.micOn}
        deafened={call.deafened}
        camOn={call.camOn}
        screenOn={call.screenOn}
        localStream={call.localStream}
        screenStream={call.screenStream}
        remoteStreams={call.remoteStreams}
        remoteStreamMeta={call.remoteStreamMeta}
        streamAudioPrefs={call.streamAudioPrefs}
        streamStats={call.streamStats}
        packetLossPct={call.packetLossPct}
        audioDiagnostics={call.audioDiagnostics}
        peerUserId={call.peerUserIdRef.current}
        incomingCall={call.incomingCall}
        onJoinVoiceChannel={(cid) => void call.joinVoiceChannel(cid)}
        onLeaveVoiceChannel={call.leaveVoiceChannel}
        onStartP2PCall={(uid, video) => void call.startCall(uid, video)}
        onAcceptIncomingP2P={(video) => void call.acceptCall(video)}
        onRejectIncomingP2P={call.rejectCall}
        onHangupCall={() => {
          if (call.activeVoiceChannelId) call.leaveVoiceChannel();
          else call.cleanupCall(true);
        }}
        onToggleMic={call.toggleMic}
        onToggleDeafen={call.toggleDeafen}
        onToggleCam={() => void call.toggleCam()}
        onToggleScreen={() => void call.toggleScreenShare()}
        onFullscreenStream={(s) => call.setFullscreenStream(s)}
        onOpenStreamSettings={() => {
          setSettingsInitialTab("voice");
          setShowSettings(true);
        }}
        p2pStatus={p2p.p2pStatus}
        p2pSendProgress={p2p.p2pSendProgress}
        p2pRecvProgress={p2p.p2pRecvProgress}
        p2pPendingOffer={p2p.p2pPendingOffer}
        p2pReceivedFiles={p2p.p2pReceivedFiles}
        onP2PDecision={(accept) => p2p.p2pReceiverDecisionRef.current?.(accept)}
        onRemoveP2PFile={(fileId) =>
          p2p.setP2pReceivedFiles((existing) => existing.filter((file) => file.id !== fileId))
        }
        onSendP2PFile={(file) => void p2p.sendP2PFile(file)}
        onSendGroupP2PFile={async (targetUserId, targetDeviceId, file) => {
          const ok = await call.ensureGroupP2PFileChannel(targetUserId, targetDeviceId);
          if (ok) {
            await p2p.sendP2PFile(file);
          }
        }}
        onCancelP2P={p2p.cancelP2PTransfer}
        modules={modulesMgr.modules}
        isModuleEnabled={modulesMgr.isModuleEnabled}
        onSetModuleEnabled={modulesMgr.setModuleEnabled}
        onInstallModule={modulesMgr.installModule}
        onUninstallModule={modulesMgr.uninstallModule}
        onUpdateModuleSettings={modulesMgr.updateModuleSettings}
        onInvokeModuleAction={modulesMgr.invokeModuleAction}
        clientSettings={clientSettings}
        onUpdateClientSettings={handleUpdateClientSettings}
        onSaveProfile={handleSaveProfile}
        onLogout={() => void handleLogout()}
        onOpenFullSettings={() => {
          setSettingsInitialTab("security");
          setShowSettings(true);
        }}
        onOpenFilesDrawer={() => setShowFilesDrawer(true)}
        onOpenWhiteboard={() => {
          if (whiteboardEnabled) setShowBoard(true);
        }}
        onOpenKanban={() => {
          if (kanbanEnabled) setShowKanban(true);
        }}
        onOpenKanbanTask={(taskId) => {
          if (!kanbanEnabled) return;
          setKanbanFocusTaskId(taskId);
          setShowKanban(true);
        }}
        onOpenTamagotchi={() => {
          if (tamagotchiEnabled) setShowTamagotchi(true);
        }}
        onOpenMediaPlayer={() => setShowMediaPlayer((v) => !v)}
        onOpenSoundpad={() => setShowSoundpad(true)}
      />

      {/* Fullscreen video / screen share overlay */}
      {call.fullscreenStream && (
        <div
          data-testid="fullscreen-overlay"
          style={{ touchAction: "none" }}
          onTouchStart={(e) => {
            if (e.touches.length === 2) {
              const dx = e.touches[0].clientX - e.touches[1].clientX;
              const dy = e.touches[0].clientY - e.touches[1].clientY;
              fsGestureRef.current = {
                ...fsGestureRef.current,
                mode: "pinch",
                startDist: Math.hypot(dx, dy) || 1,
                origZoom: fsZoom,
              };
            } else if (e.touches.length === 1) {
              const now = Date.now();
              if (now - fsGestureRef.current.lastTap < 280) {
                const nextZ = fsZoom > 1.1 ? 1 : 2.2;
                setFsZoom(nextZ);
                if (nextZ === 1) setFsPan({ x: 0, y: 0 });
                fsGestureRef.current.lastTap = 0;
                return;
              }
              fsGestureRef.current = {
                ...fsGestureRef.current,
                mode: fsZoom > 1 ? "pan" : "none",
                startX: e.touches[0].clientX,
                startY: e.touches[0].clientY,
                origPanX: fsPan.x,
                origPanY: fsPan.y,
                lastTap: now,
              };
            }
          }}
          onTouchMove={(e) => {
            const g = fsGestureRef.current;
            if (g.mode === "pinch" && e.touches.length === 2) {
              const dx = e.touches[0].clientX - e.touches[1].clientX;
              const dy = e.touches[0].clientY - e.touches[1].clientY;
              const nextZoom = Math.max(1, Math.min(4, +(g.origZoom * (Math.hypot(dx, dy) / g.startDist)).toFixed(2)));
              setFsZoom(nextZoom);
              if (nextZoom <= 1.01) setFsPan({ x: 0, y: 0 });
            } else if (g.mode === "pan" && e.touches.length === 1 && fsZoom > 1) {
              setFsPan({
                x: g.origPanX + (e.touches[0].clientX - g.startX),
                y: g.origPanY + (e.touches[0].clientY - g.startY),
              });
            }
          }}
          onTouchEnd={() => {
            fsGestureRef.current.mode = "none";
          }}
          onWheel={(e) => {
            const nextZoom = Math.max(1, Math.min(4, +(fsZoom + (e.deltaY < 0 ? 0.2 : -0.2)).toFixed(2)));
            setFsZoom(nextZoom);
            if (nextZoom <= 1.01) setFsPan({ x: 0, y: 0 });
          }}
          className="fixed inset-0 z-50 flex items-center justify-center overflow-hidden bg-black"
        >
          <div
            style={{
              transform: `translate(${fsPan.x}px, ${fsPan.y}px) scale(${fsZoom})`,
              transformOrigin: "center center",
              transition: fsGestureRef.current.mode === "none" ? "transform 120ms ease-out" : "none",
            }}
            className="h-full w-full flex items-center justify-center"
          >
            <VideoTile stream={call.fullscreenStream} mirror={false} muted={true} label="Полноэкранный режим" />
          </div>
          <div className="absolute right-4 top-4 z-10 flex items-center gap-1.5">
            <button
              onClick={() => {
                const nextZ = Math.max(1, +(fsZoom - 0.5).toFixed(2));
                setFsZoom(nextZ);
                if (nextZ <= 1.01) setFsPan({ x: 0, y: 0 });
              }}
              title="Уменьшить"
              className="rounded-lg bg-zinc-800/90 p-2 text-white hover:bg-zinc-700"
            >
              <ZoomOut className="h-4 w-4" />
            </button>
            <button
              onClick={() => {
                setFsZoom(1);
                setFsPan({ x: 0, y: 0 });
              }}
              title="Сбросить масштаб"
              className="rounded-lg bg-zinc-800/90 px-2.5 py-2 text-xs font-semibold text-white hover:bg-zinc-700"
            >
              {Math.round(fsZoom * 100)}%
            </button>
            <button
              onClick={() => setFsZoom((z) => Math.min(4, +(z + 0.5).toFixed(2)))}
              title="Приблизить"
              className="rounded-lg bg-zinc-800/90 p-2 text-white hover:bg-zinc-700"
            >
              <ZoomIn className="h-4 w-4" />
            </button>
            <button
              onClick={() => {
                setFsZoom(1);
                setFsPan({ x: 0, y: 0 });
                call.setFullscreenStream(null);
              }}
              className="flex items-center gap-1.5 rounded-lg bg-zinc-800/90 px-3 py-2 text-sm text-white hover:bg-zinc-700"
            >
              <Minimize2 className="h-4 w-4" /> Свернуть
            </button>
          </div>
        </div>
      )}

      {/* Shared Media Player overlay */}
      {showMediaPlayer && (
        <div className="fixed inset-x-4 top-16 z-40 mx-auto max-w-3xl shadow-2xl">
          <SharedMediaPlayer
            media={sharedMedia}
            token={session.token}
            channelId={call.callStatus === "connected" ? "global" : activeChannelId}
            pingMs={wsConn.pingMs}
            onSync={(action, url, title, time, queue) => {
              sendWsEvent(wsRef.current, "media.sync", {
                action,
                url,
                title,
                time: time || 0,
                channel_id: call.callStatus === "connected" ? "global" : activeChannelId,
                ...(queue !== undefined ? { queue } : {}),
              });
            }}
            onClose={() => setShowMediaPlayer(false)}
          />
        </div>
      )}

      {/* E2EE Files Drawer modal */}
      {showFilesDrawer && (
        <div
          className="fixed inset-0 z-40 flex items-center justify-center bg-black/65 p-4 backdrop-blur-xs"
          onClick={() => setShowFilesDrawer(false)}
        >
          <div
            className="w-full max-w-3xl overflow-hidden rounded-2xl border border-zinc-700/80 bg-[#1a1c20] shadow-2xl"
            onClick={(e) => e.stopPropagation()}
          >
            <FilesPanel
              messages={chat.messages}
              fileTransfers={chat.fileTransfers}
              filesViewMode={filesViewMode}
              filesSearch={filesSearch}
              filesFilter={filesFilter}
              allFilesDeleted={chat.allFilesDeleted}
              deletedBlobIds={chat.deletedBlobIds}
              onChangeViewMode={setFilesViewMode}
              onChangeSearch={setFilesSearch}
              onChangeFilter={setFilesFilter}
              onJumpToMessage={(id) => {
                setShowFilesDrawer(false);
                chat.jumpToMessage(id);
              }}
              onFetchDecryptedFile={chat.fetchDecryptedFile}
              onSaveFileAs={chat.saveFileAs}
              onClose={() => setShowFilesDrawer(false)}
            />
          </div>
        </div>
      )}

      {/* Built-in Tamagotchi Module Studio Dialog */}
      <StudioDialog
        id="tamagotchi-dialog"
        open={showTamagotchi && tamagotchiEnabled}
        onClose={() => setShowTamagotchi(false)}
        compact
        labelledBy="tamagotchi-dialog-heading"
      >
        <section className="modal">
          <header className="modal-head">
            <div className="modal-heading">
              <span className="item-icon">
                <TIcon id="tune" />
              </span>
              <div>
                <h3 id="tamagotchi-dialog-heading">Тамагочи</h3>
                <p>Интерактивный питомец и индикатор состояния сервера HyperCord</p>
              </div>
            </div>
            <button type="button" className="x" aria-label="Закрыть окно" onClick={() => setShowTamagotchi(false)}>
              <TIcon id="studio-x" />
            </button>
          </header>
          <div className="modal-body" style={{ display: "grid", gap: "12px", justifyItems: "center", padding: "18px" }}>
            <TamagotchiPet
              lastMessageAt={lastMessageAt}
              scared={peeActive || doodooActive || megadoodooActive}
              wsConnected={wsConnected}
              pingMs={wsConn.pingMs}
              serverLoadHigh={Boolean(wsConn.serverMetrics?.load_high)}
              clientVersion={packageJson.version}
              serverVersion={wsConn.serverMetrics?.version}
              onClick={() => {
                setShowTamagotchi(false);
                setShowMonitor(true);
              }}
            />
            <p className="hint" style={{ textAlign: "center" }}>
              WS: {wsConnected ? `подключено (${wsConn.pingMs} мс)` : "офлайн"} · Версия: v
              {wsConn.serverMetrics?.version || packageJson.version}
            </p>
          </div>
          <footer className="modal-foot">
            <p>Встроенный модуль builtin.tamagotchi</p>
            <div className="actions">
              <button
                type="button"
                className="secondary"
                onClick={() => {
                  setShowTamagotchi(false);
                  setShowMonitor(true);
                }}
              >
                Монитор сервера
              </button>
              <button type="button" className="primary" onClick={() => setShowTamagotchi(false)}>
                Готово
              </button>
            </div>
          </footer>
        </section>
      </StudioDialog>

      {/* Full Security, E2EE Keys, Admin MCP/Bots & Devices Settings Modal */}
      <SettingsModal
        isOpen={showSettings}
        onClose={() => setShowSettings(false)}
        token={session.token}
        blobNamesMap={Object.fromEntries(
          chat.messages.filter((m) => m.file_blob_id && m.file_name).map((m) => [m.file_blob_id!, m.file_name!]),
        )}
        username={session.username}
        userId={session.userId}
        role={session.role}
        safetyCodeStr={auth.currentRoomKey ? safetyCode(auth.currentRoomKey.key) : ""}
        currentEpoch={auth.currentRoomKey?.epoch || 1}
        initialTab={settingsInitialTab}
        members={chat.members}
        channels={chat.channels}
        onMembersChanged={async () => {
          await chat.refreshMembers(session.token);
        }}
        onGrantMcpKeyRoomKeys={async (keyId, e2eePubkeyB64) => {
          const pubBytes = b64uDecode(e2eePubkeyB64);
          if (pubBytes.length !== 32) {
            throw new Error("Некорректный X25519 e2ee_pubkey MCP-ключа");
          }
          const entries = Object.entries(session.bundle.room_keys)
            .map(([epochStr, rkB64]) => ({ epoch: Number(epochStr), rkB64 }))
            .filter((item) => Number.isInteger(item.epoch) && item.epoch > 0 && Boolean(item.rkB64));
          if (entries.length === 0) {
            throw new Error("Локальные ключи комнаты отсутствуют");
          }
          const keysPayload = entries.map(({ epoch, rkB64 }) => ({
            epoch,
            encrypted_room_key: sealRoomKey(b64uDecode(rkB64), pubBytes),
          }));
          await auth.apiFetch(`/api/admin/mcp-keys/${encodeURIComponent(keyId)}/room-keys`, {
            method: "POST",
            body: JSON.stringify({ keys: keysPayload }),
          });
          return keysPayload.length;
        }}
        onGrantBotRoomKeys={async (botUserId, identityPubkeyB64) => {
          const pubBytes = b64uDecode(identityPubkeyB64);
          if (pubBytes.length !== 32) {
            throw new Error("Некорректный X25519 identity_pubkey бота");
          }
          const entries = Object.entries(session.bundle.room_keys)
            .map(([epochStr, rkB64]) => ({ epoch: Number(epochStr), rkB64 }))
            .filter((item) => Number.isInteger(item.epoch) && item.epoch > 0 && Boolean(item.rkB64));
          if (entries.length === 0) {
            throw new Error("Локальные ключи комнаты отсутствуют");
          }
          const keysPayload = entries.map(({ epoch, rkB64 }) => ({
            epoch,
            user_id: botUserId,
            encrypted_room_key: sealRoomKey(b64uDecode(rkB64), pubBytes),
          }));
          await auth.apiFetch("/api/room/keys", {
            method: "POST",
            body: JSON.stringify({ keys: keysPayload }),
          });
          return keysPayload.length;
        }}
        onReissueRoomKey={async () => {
          const nextEpoch = (auth.currentRoomKey?.epoch || 0) + 1;
          const newKey = randomBytes(32);
          const nextBundle: UserKeyBundle = {
            ...session.bundle,
            room_keys: { ...session.bundle.room_keys, [String(nextEpoch)]: b64uEncode(newKey) },
          };
          const keysPayload = chat.members.map((m) => ({
            epoch: nextEpoch,
            user_id: m.user_id,
            encrypted_room_key: sealRoomKey(newKey, b64uDecode(m.identity_pubkey)),
          }));
          await auth.apiFetch("/api/room/keys", { method: "POST", body: JSON.stringify({ keys: keysPayload }) });
          try {
            const membersRes = await auth.apiFetch("/api/room/members");
            const activeE2EEKeys: Array<{ key_id: string; e2ee_pubkey: string }> = Array.isArray(
              membersRes?.e2ee_mcp_keys,
            )
              ? membersRes.e2ee_mcp_keys
              : [];
            for (const mk of activeE2EEKeys) {
              if (!mk?.key_id || !mk?.e2ee_pubkey) continue;
              const pub = b64uDecode(mk.e2ee_pubkey);
              if (pub.length !== 32) continue;
              await auth.apiFetch(`/api/admin/mcp-keys/${encodeURIComponent(mk.key_id)}/room-keys`, {
                method: "POST",
                body: JSON.stringify({
                  keys: [{ epoch: nextEpoch, encrypted_room_key: sealRoomKey(newKey, pub) }],
                }),
              });
            }
          } catch {}
          const encB = encryptBundle(nextBundle, b64uDecode(session.kekB64));
          await auth.apiFetch("/api/users/me/bundle", {
            method: "PUT",
            body: JSON.stringify({ enc_key_bundle: encB, bundle_version: session.bundleVersion || 1 }),
          });
          auth.persistSession({ ...session, bundle: nextBundle });
        }}
        onSavePqcSeed={auth.handleSavePqcSeed}
        onLogout={handleLogout}
        onSaveProfile={async (statusText, statusColor, displayName, bio, avatarColor, avatarUrl) => {
          await handleSaveProfile({
            display_name: displayName,
            bio,
            avatar_color: avatarColor,
            avatar_url: avatarUrl,
            status_text: statusText,
            status_color: statusColor,
          });
        }}
        onSettingsChange={handleUpdateClientSettings}
      />

      {auth.totpResetPrompt && (
        <TotpResetSetupModal
          apiBase=""
          token={session.token}
          initialSecret={auth.totpResetPrompt.secret}
          initialUri={auth.totpResetPrompt.uri}
          onDone={() => auth.setTotpResetPrompt(null)}
        />
      )}

      <ServerMonitorModal
        isOpen={showMonitor}
        onClose={() => setShowMonitor(false)}
        wsConnected={wsConnected}
        pingMs={wsConn.pingMs}
        packetLossPct={call.packetLossPct}
        serverMetrics={wsConn.serverMetrics}
        clientVersion={packageJson.version}
        telemetryHistory={telemetryHistory}
        formatDuration={formatDuration}
      />

      {cipherEmojis && (
        <div
          data-testid="cipher-modal"
          className="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-4"
          onClick={() => setCipherEmojis(null)}
        >
          <div
            className="w-full max-w-md rounded-2xl border border-zinc-700 bg-[#2b2d31] p-6 text-center shadow-2xl"
            onClick={(e) => e.stopPropagation()}
          >
            <h3 className="text-lg font-bold text-white">Отпечаток ключа шифрования (E2EE)</h3>
            <p className="mt-1 text-xs text-zinc-400">
              Сравните этот набор эмодзи с собеседником. Если он совпадает, MITM-атака исключена:
            </p>
            <div
              data-testid="cipher-emoji-hash"
              className="my-5 flex flex-wrap items-center justify-center gap-2 rounded-xl border border-zinc-700 bg-[#1e1f22] p-4 text-3xl"
            >
              {cipherEmojis.map((em, idx) => (
                <span key={idx}>{em}</span>
              ))}
            </div>
            <div className="mb-4 text-[11px] font-mono text-emerald-400">
              {auth.currentRoomKey ? safetyCode(auth.currentRoomKey.key) : ""}
            </div>
            <button
              onClick={() => setCipherEmojis(null)}
              className="rounded-lg bg-indigo-600 px-5 py-2 text-xs font-semibold text-white hover:bg-indigo-500"
            >
              Закрыть
            </button>
          </div>
        </div>
      )}

      <SoundpadModal
        isOpen={showSoundpad}
        token={session.token}
        onPlay={(soundId, soundName) => {
          sendWsEvent(wsRef.current, "fx.trigger", {
            effect: "soundpad",
            channel_id: activeChannelId,
            sound_id: soundId,
            sound_name: soundName,
          });
        }}
        onClose={() => setShowSoundpad(false)}
      />

      {whiteboardEnabled && (
        <WhiteboardModal
          isOpen={showBoard}
          token={session.token}
          wsConnected={wsConnected}
          remoteEvent={wbRemoteEvent}
          remoteCursors={wbRemoteCursors}
          incomingStroke={incomingStroke}
          clearSignal={boardClearSignal}
          onUpsertElement={(el, boardId) => {
            sendWsEvent(wsRef.current, "wb.upsert", {
              id: el.id,
              kind: el.kind,
              board_id: boardId || "default",
              data: el,
            });
          }}
          onDeleteElement={(id, boardId) => {
            sendWsEvent(wsRef.current, "wb.delete", { id, board_id: boardId || "default" });
          }}
          onClearBoard={(boardId) => {
            sendWsEvent(wsRef.current, "wb.clear", { board_id: boardId || "default" });
          }}
          onCursorMove={(x, y, boardId) => {
            sendWsEvent(wsRef.current, "wb.cursor", {
              x,
              y,
              board_id: boardId || "default",
              username: session.username,
            });
          }}
          onSendImageToChat={async (file) => {
            await chat.uploadEncryptedFile(file);
          }}
          onClose={() => setShowBoard(false)}
        />
      )}

      {kanbanEnabled && (
        <KanbanBoardModal
          isOpen={showKanban}
          token={session.token}
          selfUserId={session.userId}
          selfRole={session.role}
          currentRoomKey={auth.currentRoomKey}
          roomKeysByEpoch={session.bundle.room_keys}
          members={chat.members}
          syncNonce={kanbanSyncNonce}
          focusTaskId={kanbanFocusTaskId}
          initialDraft={kanbanInitialDraft}
          onClearFocus={() => {
            setKanbanFocusTaskId(null);
            setKanbanInitialDraft(null);
          }}
          onClose={() => {
            setShowKanban(false);
            setKanbanFocusTaskId(null);
            setKanbanInitialDraft(null);
          }}
        />
      )}
    </>
  );
}

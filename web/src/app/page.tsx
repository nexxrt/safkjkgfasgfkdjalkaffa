"use client";

import React, { useDeferredValue, useEffect, useMemo, useRef, useState } from "react";
import dynamic from "next/dynamic";
import packageJson from "../../package.json";
import { Check, Copy, Download, Hash, Minimize2, Phone, PhoneOff, Pin, Search, Video, X, ZoomIn, ZoomOut } from "lucide-react";
import { b64uDecode, b64uEncode, encryptBundle, randomBytes, safetyCode, sealRoomKey, type UserKeyBundle } from "@/lib/crypto";
import { copyToClipboard, getAndroidBridge } from "@/lib/sound";
import { stripProfileSettings } from "@/lib/profile-settings";
import { getRecentEmojis, pushRecentEmoji } from "@/lib/emoji-recents";
import { normalizeSharedMediaURL, type SharedMediaQueueItem, type SharedMediaState } from "@/lib/shared-media-types";
import { sendWsEvent } from "@/lib/ws-send";
import {
  dayKeyFromUnix,
  DEFAULT_CLIENT_SETTINGS,
  formatDuration,
  type Channel,
} from "@/lib/app-types";
import type { ChatMessage, Member } from "@/lib/chat-types";
import { VirtualizedMessageList } from "@/components/VirtualizedMessageList";
import { FxOverlay } from "@/components/FxOverlay";
import { OnboardingView } from "@/components/OnboardingView";
import type { ClientSettings, SettingsTab } from "@/components/SettingsModal";
import type { BoardStroke } from "@/components/WhiteboardModal";
import { VideoTile } from "@/components/call/MediaTiles";
import { TotpResetSetupModal } from "@/components/auth/TotpResetSetupModal";
import { UserProfileModal } from "@/components/modals/UserProfileModal";
import { ChannelSettingsModal } from "@/components/modals/ChannelSettingsModal";
import { MobileMessageSheet } from "@/components/chat/MobileMessageSheet";
import { MessageContextMenu } from "@/components/chat/MessageContextMenu";
import { ChatComposer, type ChatComposerHandle } from "@/components/chat/ChatComposer";
import { TypingIndicatorBar } from "@/components/chat/TypingIndicatorBar";
import { AppSidebar } from "@/components/sidebar/AppSidebar";
import { ServerMonitorModal, type TelemetryPoint } from "@/components/ServerMonitorModal";
import { ChatHeader } from "@/components/chat/ChatHeader";
import { FilesPanel } from "@/components/chat/FilesPanel";
import { EncryptedSearchDrawer } from "@/components/chat/EncryptedSearchDrawer";
import { ThreadDrawer } from "@/components/chat/ThreadDrawer";
import { CallStage } from "@/components/call/CallStage";
import { MessageRow } from "@/components/chat/MessageRow";
import { loadChannelNotifyModes, saveChannelNotifyMode, type ChannelNotifyMode } from "@/lib/channel-notifications";
import { useDragResize } from "@/hooks/useDragResize";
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

const DateCalendarModal = dynamic(
  () => import("@/components/DateCalendarModal").then((m) => m.DateCalendarModal),
  { ssr: false },
);
const EmojiPicker = dynamic(() => import("@/components/EmojiPicker").then((m) => m.EmojiPicker), { ssr: false });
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
  const isStagingHost =
    typeof window !== "undefined" && window.location.hostname === "gazenwagen.nexxrt.com";

  // Layout & UI state
  const [searchQuery, setSearchQuery] = useState("");
  const [searchMatchIdx, setSearchMatchIdx] = useState(0);
  const [emojiPickerMsgId, setEmojiPickerMsgId] = useState<string | null>(null);
  const [recentEmojis, setRecentEmojis] = useState<string[]>(() => getRecentEmojis().slice(0, 5));
  const [sidebarSide, setSidebarSide] = useState<"left" | "right">(() => {
    if (typeof window === "undefined") return "left";
    return localStorage.getItem("hc_sidebar_side") === "right" ? "right" : "left";
  });
  const [sidebarOrder, setSidebarOrder] = useState<("channels" | "members" | "tamagotchi")[]>(() => {
    if (typeof window === "undefined") return ["channels", "members", "tamagotchi"];
    try {
      const raw = localStorage.getItem("hc_sidebar_order");
      if (raw) {
        const arr = JSON.parse(raw);
        if (Array.isArray(arr) && arr.length === 3) return arr;
      }
    } catch {}
    return ["channels", "members", "tamagotchi"];
  });
  const [dragSection, setDragSection] = useState<"channels" | "members" | "tamagotchi" | null>(null);
  const [sidebarWidth, setSidebarWidth] = useState<number>(() => {
    if (typeof window === "undefined") return 256;
    const v = Number(localStorage.getItem("hc_sidebar_width"));
    return v >= 200 && v <= 480 ? v : 256;
  });
  const [callStageHeight, setCallStageHeight] = useState<number>(() => {
    if (typeof window === "undefined") return 240;
    const v = Number(localStorage.getItem("hc_call_stage_height"));
    return v >= 140 && v <= 520 ? v : 240;
  });
  const [mobileMenuOpen, setMobileMenuOpen] = useState(false);
  const [showCalendar, setShowCalendar] = useState(false);
  const [showSettings, setShowSettings] = useState(false);
  const [settingsInitialTab, setSettingsInitialTab] = useState<SettingsTab>("profile");
  const [showPinnedModal, setShowPinnedModal] = useState(false);
  const [inviteModalCode, setInviteModalCode] = useState<string | null>(null);
  const [inviteCopied, setInviteCopied] = useState(false);
  const [lightboxUrl, setLightboxUrl] = useState<string | null>(null);
  const [showMonitor, setShowMonitor] = useState(false);
  const [telemetryHistory, setTelemetryHistory] = useState<TelemetryPoint[]>([]);
  const [cipherEmojis, setCipherEmojis] = useState<string[] | null>(null);
  const [showSoundpad, setShowSoundpad] = useState(false);
  const [showBoard, setShowBoard] = useState(false);
  const [showKanban, setShowKanban] = useState(false);
  const [kanbanFocusTaskId, setKanbanFocusTaskId] = useState<string | null>(null);
  const [kanbanInitialDraft, setKanbanInitialDraft] = useState<{ title?: string; description?: string } | null>(null);
  const [kanbanSyncNonce, setKanbanSyncNonce] = useState(0);
  const [showEncryptedSearch, setShowEncryptedSearch] = useState(false);
  const [activeThreadRootId, setActiveThreadRootId] = useState<string | null>(null);
  const [channelNotifyModes, setChannelNotifyModes] = useState<Record<string, ChannelNotifyMode>>(() =>
    loadChannelNotifyModes(),
  );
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
  const [showQuickSwitcher, setShowQuickSwitcher] = useState(false);
  const [quickSwitcherQuery, setQuickSwitcherQuery] = useState("");
  const [peeActive, setPeeActive] = useState(false);
  const [doodooActive, setDoodooActive] = useState(false);
  const [megadoodooActive, setMegadoodooActive] = useState(false);
  const [goydaActive, setGoydaActive] = useState(false);
  const [dragging, setDragging] = useState(false);
  const [silentSend, setSilentSend] = useState(false);
  const [editingChannel, setEditingChannel] = useState<Channel | null>(null);
  const [editChannelName, setEditChannelName] = useState("");
  const [editChannelAllowed, setEditChannelAllowed] = useState<string[]>([]);
  const [profileModalUser, setProfileModalUser] = useState<Member | null>(null);
  const [mobileMsgSheet, setMobileMsgSheet] = useState<ChatMessage | null>(null);
  const [mobileSheetLinkUrl, setMobileSheetLinkUrl] = useState<string | null>(null);
  const [audioContextMenu, setAudioContextMenu] = useState<{
    x: number;
    y: number;
    targetId: string;
    label: string;
  } | null>(null);
  const [contextMenu, setContextMenu] = useState<
    | { x: number; y: number; kind: "message"; msg: ChatMessage; linkUrl?: string }
    | { x: number; y: number; kind: "member"; member: Member }
    | { x: number; y: number; kind: "channel"; channel: Channel }
    | null
  >(null);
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
  const dragCounterRef = useRef(0);
  const mobileSheetOpenedAtRef = useRef(0);
  const longPressTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const touchStartRef = useRef<{ x: number; y: number; msgId: string } | null>(null);
  const composerRef = useRef<ChatComposerHandle | null>(null);
  const startDragResize = useDragResize();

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
  const typing = useTypingIndicator();
  const p2p = useP2PFileTransfer({
    currentRoomKey: auth.currentRoomKey,
    currentRoomKeyRef: auth.currentRoomKeyRef,
    setCallError,
  });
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
  });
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
    onClearComposer: () => composerRef.current?.clear(),
  });
  const outbox = useOutboxAndSync({
    wsRef,
    forceReconnectRef,
    setMessages: chat.setMessages,
  });

  logoutCleanupRef.current = () => {
    typing.resetTyping();
    outbox.clearOutbox();
    chat.setMessages([]);
    chat.setChannels([]);
    chat.setMembers([]);
    call.cleanupCall(false);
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
    markMessageFailed: outbox.markMessageFailed,
    handleIncomingTyping: typing.handleIncomingTyping,
    clearPeerTyping: typing.clearPeerTyping,
    handleIncomingCallSignal: call.handleIncomingCallSignal,
    handleIncomingSfuEvent: call.handleIncomingSfuEvent,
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
        composerRef.current?.appendText(sharedText);
        composerRef.current?.focus();
      }
    };
    return () => {
      delete w.__hcNativeShareText;
    };
  }, []);

  // Global keyboard shortcuts: Ctrl+K quick switcher, Esc closes lightbox/quick switcher
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "k") {
        e.preventDefault();
        setShowQuickSwitcher((v) => !v);
        setQuickSwitcherQuery("");
        return;
      }
      if (e.key === "Escape") {
        if (lightboxUrl) setLightboxUrl(null);
        if (showQuickSwitcher) setShowQuickSwitcher(false);
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [lightboxUrl, showQuickSwitcher]);

  useEffect(() => {
    if (!audioContextMenu && !contextMenu) return;
    const close = () => {
      setAudioContextMenu(null);
      setContextMenu(null);
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") close();
    };
    window.addEventListener("click", close);
    window.addEventListener("keydown", onKey);
    return () => {
      window.removeEventListener("click", close);
      window.removeEventListener("keydown", onKey);
    };
  }, [audioContextMenu, contextMenu]);

  const deferredSearchQuery = useDeferredValue(searchQuery);
  const normalizedSearchQuery = deferredSearchQuery.trim().toLowerCase();
  const searchMatches = useMemo(
    () =>
      normalizedSearchQuery ? chat.channelMsgs.filter((m) => m.text.toLowerCase().includes(normalizedSearchQuery)) : [],
    [chat.channelMsgs, normalizedSearchQuery],
  );
  const pendingSearchJumpRef = useRef(false);
  const jumpToMessageRef = useRef(chat.jumpToMessage);
  jumpToMessageRef.current = chat.jumpToMessage;
  useEffect(() => {
    if (!pendingSearchJumpRef.current || deferredSearchQuery !== searchQuery) return;
    pendingSearchJumpRef.current = false;
    const latestMatch = searchMatches[searchMatches.length - 1];
    if (latestMatch) jumpToMessageRef.current(latestMatch.message_id);
  }, [deferredSearchQuery, searchMatches, searchQuery]);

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
      // Do not log a false outage sample before the initial WebSocket connection completes.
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
  const typingNames = typing.getActiveTypingNames(activeChannelId, session.userId, chat.memberMap);

  return (
    <div
      onContextMenu={(e) => {
        const tag = (e.target as HTMLElement)?.tagName;
        if (tag !== "INPUT" && tag !== "TEXTAREA") e.preventDefault();
      }}
      className={`flex h-screen w-screen overflow-hidden bg-[#313338] text-zinc-100 ${
        sidebarSide === "right" ? "flex-row-reverse" : "flex-row"
      }`}
      onDragEnter={(e) => {
        if (e.dataTransfer?.types?.includes("Files")) {
          e.preventDefault();
          dragCounterRef.current += 1;
          setDragging(true);
        }
      }}
      onDragOver={(e) => {
        if (e.dataTransfer?.types?.includes("Files")) e.preventDefault();
      }}
      onDragLeave={() => {
        dragCounterRef.current = Math.max(0, dragCounterRef.current - 1);
        if (dragCounterRef.current === 0) setDragging(false);
      }}
      onDrop={async (e) => {
        dragCounterRef.current = 0;
        if (!e.dataTransfer?.types?.includes("Files") || e.dataTransfer.files.length === 0) {
          setDragging(false);
          return;
        }
        e.preventDefault();
        setDragging(false);
        for (const f of Array.from(e.dataTransfer.files)) {
          await chat.uploadEncryptedFile(f);
        }
      }}
    >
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

      <FxOverlay pee={peeActive} doodoo={doodooActive} megadoodoo={megadoodooActive} goyda={goydaActive} />

      <AppSidebar
        username={session.username}
        userId={session.userId}
        userRole={session.role}
        isStagingHost={isStagingHost}
        wsConnected={wsConnected}
        showReconnectingBanner={wsConn.showReconnectingBanner}
        mobileMenuOpen={mobileMenuOpen}
        sidebarSide={sidebarSide}
        sidebarWidth={sidebarWidth}
        sidebarOrder={sidebarOrder}
        dragSection={dragSection}
        myPresenceStatus={wsConn.myPresenceStatus}
        channels={chat.channels}
        activeChannelId={activeChannelId}
        unreadByChannel={chat.unreadByChannel}
        members={chat.members}
        callStatus={call.callStatus}
        lastMessageAt={lastMessageAt}
        petScared={peeActive || doodooActive || megadoodooActive}
        pingMs={wsConn.pingMs}
        serverLoadHigh={Boolean(wsConn.serverMetrics?.load_high)}
        clientVersion={packageJson.version}
        serverVersion={wsConn.serverMetrics?.version}
        onCloseMobileMenu={() => setMobileMenuOpen(false)}
        onSwapSidebarSide={() => {
          const next = sidebarSide === "left" ? "right" : "left";
          setSidebarSide(next);
          try {
            localStorage.setItem("hc_sidebar_side", next);
          } catch {}
        }}
        onOpenSettings={(tab) => {
          setSettingsInitialTab(tab);
          setShowSettings(true);
        }}
        onPresenceChange={wsConn.changePresenceStatus}
        onDragSectionStart={(sec) => setDragSection(sec)}
        onDropSection={(sec) => {
          if (!dragSection || dragSection === sec) return;
          setSidebarOrder((prev) => {
            const next = [...prev];
            const fromIdx = next.indexOf(dragSection);
            const toIdx = next.indexOf(sec);
            if (fromIdx === -1 || toIdx === -1) return prev;
            next.splice(fromIdx, 1);
            next.splice(toIdx, 0, dragSection);
            try {
              localStorage.setItem("hc_sidebar_order", JSON.stringify(next));
            } catch {}
            return next;
          });
          setDragSection(null);
        }}
        onCreateChannel={async () => {
          const name = prompt("Название канала:");
          if (name?.trim()) {
            await auth.apiFetch("/api/channels", { method: "POST", body: JSON.stringify({ name: name.trim() }) });
            await chat.refreshChannels();
          }
        }}
        onSelectChannel={(channelId) => {
          setActiveChannelId(channelId);
          chat.setUnreadBelow(0);
          chat.setUnreadByChannel((prev) => ({ ...prev, [channelId]: 0 }));
          chat.isAtBottomRef.current = true;
          chat.setIsAtBottom(true);
          auth.bcRef.current?.postMessage({ type: "channel", channelId });
          chat.loadChannelMessages(channelId, 0).catch(() => {});
          setTimeout(() => {
            if (chat.feedRef.current) chat.feedRef.current.scrollTop = chat.feedRef.current.scrollHeight;
          }, 40);
        }}
        onEditChannel={(c) => {
          setEditingChannel(c);
          setEditChannelName(c.name);
          setEditChannelAllowed(c.allowed_users || []);
        }}
        onOpenBoard={() => setShowBoard(true)}
        onOpenKanban={() => setShowKanban(true)}
        onCreateInvite={async () => {
          const res = (await auth.apiFetch("/api/invites", { method: "POST" })) as { invite_code: string };
          setInviteModalCode(res.invite_code);
        }}
        onOpenProfile={(m) => setProfileModalUser(m)}
        onStartCall={(uid, video) => void call.startCall(uid, video)}
        onContextMenu={(menu) => setContextMenu(menu)}
        onOpenMonitor={() => setShowMonitor(true)}
        onStartWidthResize={(e) => {
          e.preventDefault();
          const startX = e.clientX;
          const startW = sidebarWidth;
          startDragResize(
            (ev) => {
              const dx = sidebarSide === "right" ? startX - ev.clientX : ev.clientX - startX;
              setSidebarWidth(Math.max(200, Math.min(480, startW + dx)));
            },
            () => {
              setSidebarWidth((w) => {
                try {
                  localStorage.setItem("hc_sidebar_width", String(w));
                } catch {}
                return w;
              });
            },
          );
        }}
      />

      <main className="relative flex flex-1 flex-col min-w-0">
        {wsConn.showReconnectingBanner && (
          <div
            data-testid="ws-reconnecting-banner"
            className="flex items-center justify-between bg-amber-600/90 px-4 py-1 text-xs text-white"
          >
            <span>Соединение с сервером потеряно. Переподключение…</span>
            <button
              type="button"
              onClick={() => forceReconnectRef.current?.()}
              className="rounded bg-black/25 px-2 py-0.5 font-semibold hover:bg-black/40"
            >
              Переподключить
            </button>
          </div>
        )}
        {callError && (
          <div
            data-testid="call-error-banner"
            className="flex items-center justify-between bg-amber-600/90 px-4 py-1.5 text-xs text-white"
          >
            <span>{callError}</span>
            <button onClick={() => setCallError(null)} className="ml-2 rounded p-0.5 hover:bg-black/20">
              <X className="h-3.5 w-3.5" />
            </button>
          </div>
        )}

        {call.incomingCall && (
          <div
            data-testid="incoming-call-banner"
            className="fixed inset-0 z-50 flex items-center justify-center bg-black/65 backdrop-blur-xs p-4"
          >
            <div className="w-80 rounded-2xl border border-zinc-700 bg-[#2b2d31] p-6 text-center shadow-2xl">
              <div
                style={{ backgroundColor: chat.memberMap[call.incomingCall.fromUserId]?.avatar_color || "#5865F2" }}
                className="mx-auto mb-3 flex h-20 w-20 items-center justify-center overflow-hidden rounded-full text-3xl font-bold text-white ring-4 ring-indigo-500 animate-pulse"
              >
                {chat.memberMap[call.incomingCall.fromUserId]?.avatar_url ? (
                  <img
                    src={chat.memberMap[call.incomingCall.fromUserId]?.avatar_url}
                    alt=""
                    className="h-full w-full object-cover"
                  />
                ) : (
                  (
                    chat.memberMap[call.incomingCall.fromUserId]?.display_name ||
                    chat.memberMap[call.incomingCall.fromUserId]?.username ||
                    "?"
                  )[0]?.toUpperCase()
                )}
              </div>
              <div className="text-base font-bold text-white">
                {chat.memberMap[call.incomingCall.fromUserId]?.display_name ||
                  chat.memberMap[call.incomingCall.fromUserId]?.username ||
                  "Участник"}
              </div>
              <div className="mt-1 text-xs text-zinc-400">
                {call.incomingCall.video ? "Входящий видеозвонок..." : "Входящий аудиозвонок..."}
              </div>
              <div className="mt-5 flex items-center justify-center gap-3">
                <button
                  data-testid="accept-audio-call"
                  onClick={() => call.acceptCall(false)}
                  title="Принять (Аудио)"
                  className="flex h-12 w-12 items-center justify-center rounded-full bg-emerald-500 text-white shadow-lg hover:bg-emerald-400"
                >
                  <Phone className="h-5 w-5" />
                </button>
                <button
                  data-testid="accept-video-call"
                  onClick={() => call.acceptCall(true)}
                  title="Принять (Видео)"
                  className="flex h-12 w-12 items-center justify-center rounded-full bg-sky-500 text-white shadow-lg hover:bg-sky-400"
                >
                  <Video className="h-5 w-5" />
                </button>
                <button
                  data-testid="reject-call"
                  onClick={call.rejectCall}
                  title="Отклонить"
                  className="flex h-12 w-12 items-center justify-center rounded-full bg-rose-600 text-white shadow-lg hover:bg-rose-500"
                >
                  <PhoneOff className="h-5 w-5" />
                </button>
              </div>
            </div>
          </div>
        )}

        <ChatHeader
          channelName={chat.channels.find((c) => c.channel_id === activeChannelId)?.name || "общий"}
          channelNotifyMode={channelNotifyModes[activeChannelId] || "all"}
          showMediaPlayer={showMediaPlayer}
          showFilesDrawer={showFilesDrawer}
          showEncryptedSearch={showEncryptedSearch}
          pinnedCount={chat.pinnedMsgs.length}
          searchQuery={searchQuery}
          searchMatchCount={searchMatches.length}
          searchMatchIdx={searchMatchIdx}
          onOpenMobileMenu={() => setMobileMenuOpen((v) => !v)}
          onCycleChannelNotify={() => {
            const cur = channelNotifyModes[activeChannelId] || "all";
            const next: ChannelNotifyMode = cur === "all" ? "mentions" : cur === "mentions" ? "muted" : "all";
            setChannelNotifyModes(saveChannelNotifyMode(activeChannelId, next));
          }}
          onToggleMediaPlayer={() => setShowMediaPlayer((v) => !v)}
          onToggleFilesDrawer={() => setShowFilesDrawer((v) => !v)}
          onToggleEncryptedSearch={() => setShowEncryptedSearch((v) => !v)}
          onJoinSfuCall={() => void call.joinSfuRoom(activeChannelId, false)}
          callActive={call.callStatus !== "idle"}
          onOpenPinnedModal={() => setShowPinnedModal(true)}
          onSearchChange={(val) => {
            setSearchQuery(val);
            setSearchMatchIdx(0);
            pendingSearchJumpRef.current = Boolean(val.trim());
          }}
          onSearchPrev={() => {
            if (searchMatches.length === 0) return;
            const nextIdx = (searchMatchIdx + 1) % searchMatches.length;
            setSearchMatchIdx(nextIdx);
            chat.jumpToMessage(searchMatches[searchMatches.length - 1 - nextIdx].message_id);
          }}
          onSearchNext={() => {
            if (searchMatches.length === 0) return;
            const nextIdx = (searchMatchIdx - 1 + searchMatches.length) % searchMatches.length;
            setSearchMatchIdx(nextIdx);
            chat.jumpToMessage(searchMatches[searchMatches.length - 1 - nextIdx].message_id);
          }}
          onSearchClear={() => {
            setSearchQuery("");
            setSearchMatchIdx(0);
          }}
        />

        {showMediaPlayer && (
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
        )}

        {showFilesDrawer && (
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
            onJumpToMessage={chat.jumpToMessage}
            onFetchDecryptedFile={chat.fetchDecryptedFile}
            onSaveFileAs={chat.saveFileAs}
            onClose={() => setShowFilesDrawer(false)}
          />
        )}

        <EncryptedSearchDrawer
          isOpen={showEncryptedSearch}
          kekB64={session.kekB64}
          channels={chat.channels}
          members={chat.members}
          activeChannelId={activeChannelId}
          onJumpToMessage={chat.jumpToMessage}
          onClose={() => setShowEncryptedSearch(false)}
        />

        {activeThreadRootId && (
          <ThreadDrawer
            rootMessage={chat.msgMap[activeThreadRootId] || null}
            replies={chat.messages.filter((m) => m.thread_root_id === activeThreadRootId)}
            memberMap={chat.memberMap}
            sessionToken={session.token}
            onSendReply={(rootId, text) => chat.sendThreadReply(rootId, text, outbox)}
            onOpenKanbanTask={(taskId) => {
              setKanbanFocusTaskId(taskId);
              setShowKanban(true);
            }}
            onClose={() => setActiveThreadRootId(null)}
          />
        )}

        {chat.pinnedMsgs.length > 0 && call.callStatus === "idle" && (
          <div
            data-testid="pinned-banner"
            onClick={() => chat.jumpToMessage(chat.pinnedMsgs[chat.pinnedMsgs.length - 1].message_id)}
            className="flex cursor-pointer items-center justify-between border-b border-zinc-800 bg-[#2b2d31] px-4 py-1.5 hover:bg-[#32353b]"
          >
            <div className="min-w-0 flex items-center gap-2">
              <Pin className="h-3.5 w-3.5 shrink-0 text-indigo-400" />
              <div className="min-w-0">
                <div className="text-[11px] font-semibold text-indigo-400">
                  Закреплённое сообщение ({chat.pinnedMsgs.length})
                </div>
                <div className="truncate text-xs text-zinc-300">
                  {chat.pinnedMsgs[chat.pinnedMsgs.length - 1].text}
                </div>
              </div>
            </div>
          </div>
        )}

        <CallStage
          callStatus={call.callStatus}
          callConnectedAt={call.callConnectedAt}
          iceState={call.iceState}
          mediaE2eeActive={call.mediaE2eeActive}
          mediaE2eePending={call.mediaE2EEForCallRef.current}
          callConnectionInfo={call.callConnectionInfo}
          floatingCall={call.floatingCall}
          floatingPos={call.floatingPos}
          callStageHeight={callStageHeight}
          remoteStreams={call.remoteStreams}
          peerUserId={call.peerUserIdRef.current}
          memberMap={chat.memberMap}
          streamAudioPrefs={call.streamAudioPrefs}
          streamStats={call.streamStats}
          pingMs={wsConn.pingMs}
          screenOn={call.screenOn}
          screenStream={call.screenStream}
          camOn={call.camOn}
          micOn={call.micOn}
          pttActive={call.pttActive}
          localStream={call.localStream}
          clientSettings={clientSettings}
          showStreamSettings={call.showStreamSettings}
          callInputDevices={call.callInputDevices}
          callDeviceError={call.callDeviceError}
          p2pPendingOffer={p2p.p2pPendingOffer}
          p2pStatus={p2p.p2pStatus}
          p2pReceivedFiles={p2p.p2pReceivedFiles}
          onSetFloatingCall={call.setFloatingCall}
          onSetFloatingPos={call.setFloatingPos}
          onSetCallStageHeight={setCallStageHeight}
          onRestartIce={call.restartIce}
          onOpenFullscreen={(s) => call.setFullscreenStream(s)}
          onOpenAudioContextMenu={(x, y, targetId, label) => setAudioContextMenu({ x, y, targetId, label })}
          onToggleMic={call.toggleMic}
          onToggleCam={call.toggleCam}
          onToggleScreenShare={call.toggleScreenShare}
          onToggleStreamSettings={() => call.setShowStreamSettings((v) => !v)}
          onCloseStreamSettings={() => call.setShowStreamSettings(false)}
          onChangeCallInputDevice={call.changeCallInputDevice}
          onUpdateStreamSettings={(next) => {
            setClientSettings(next);
            try {
              localStorage.setItem("hc_client_settings", JSON.stringify(next));
            } catch {}
            call.applyLiveCallSettings(clientSettings, next);
          }}
          onSendP2PFile={p2p.sendP2PFile}
          onOpenSoundpad={() => setShowSoundpad(true)}
          onHangup={() => call.cleanupCall(true)}
          onP2PDecision={(accept) => p2p.p2pReceiverDecisionRef.current?.(accept)}
          onRemoveP2PFile={(fileId) =>
            p2p.setP2pReceivedFiles((existing) => existing.filter((file) => file.id !== fileId))
          }
        />

        <div
          ref={chat.feedRef}
          data-testid="messages-feed"
          onScroll={(e) => {
            const el = e.currentTarget;
            const atBottom = el.scrollHeight - el.scrollTop - el.clientHeight < 80;
            chat.isAtBottomRef.current = atBottom;
            chat.setIsAtBottom(atBottom);
            try {
              localStorage.setItem(
                `hc_scroll_${activeChannelId}`,
                JSON.stringify({ atBottom, scrollTop: el.scrollTop }),
              );
            } catch {}
            if (atBottom && chat.unreadBelow > 0) chat.setUnreadBelow(0);
            chat.syncVisibleReadReceipts();
            if (
              el.scrollTop < 120 &&
              chat.hasMoreByChannel[activeChannelId] &&
              !chat.loadingOlder &&
              chat.channelMsgs.length > 0
            ) {
              const oldestSeq = chat.channelMsgs[0].seq;
              if (oldestSeq > 0) chat.loadChannelMessages(activeChannelId, oldestSeq).catch(() => {});
            }
            if (
              atBottom &&
              chat.hasNewerByChannel[activeChannelId] &&
              !chat.loadingNewer &&
              chat.channelMsgs.length > 0
            ) {
              const newestSeq = chat.channelMsgs[chat.channelMsgs.length - 1].seq;
              if (newestSeq > 0) {
                chat.loadChannelMessages(activeChannelId, newestSeq, undefined, "newer").catch(() => {});
              }
            }
          }}
          className={`flex-1 overflow-y-auto px-4 py-3 ${
            clientSettings.fontSize === "sm" ? "text-xs" : clientSettings.fontSize === "lg" ? "text-base" : "text-sm"
          }`}
          style={{ overflowAnchor: "none" }}
        >
          <div
            ref={chat.feedContentRef}
            className={clientSettings.chatMode === "compact" ? "space-y-0.5" : "space-y-1.5"}
          >
            {chat.loadingOlder && (
              <div data-testid="lazyload-spinner" className="py-2 text-center text-xs text-zinc-400">
                Загрузка истории сообщений...
              </div>
            )}
            {chat.initialLoading && chat.channelMsgs.length === 0 && (
              <div data-testid="initial-loading" className="flex h-full items-center justify-center text-xs text-zinc-400">
                <div className="flex items-center gap-2 rounded-lg border border-zinc-700/70 bg-[#2b2d31] px-4 py-2.5 shadow">
                  <span className="h-3.5 w-3.5 animate-spin rounded-full border-2 border-indigo-400 border-t-transparent" />
                  Загрузка и расшифровка сообщений...
                </div>
              </div>
            )}
            <VirtualizedMessageList
              ref={chat.virtualizedMessageListRef}
              messages={chat.channelMsgs}
              scrollElementRef={chat.feedRef}
              isAtBottomRef={chat.isAtBottomRef}
              rowGap={clientSettings.chatMode === "compact" ? 2 : 6}
              renderMessage={(m, idx, visibleMessages) => (
                <MessageRow
                  message={m}
                  index={idx}
                  visibleMessages={visibleMessages}
                  selfUserId={session.userId}
                  selfUsername={session.username}
                  selfRole={session.role}
                  sessionToken={session.token}
                  chatMode={clientSettings.chatMode}
                  highlighted={chat.highlightedId === m.message_id}
                  memberMap={chat.memberMap}
                  msgMap={chat.msgMap}
                  channelReads={chat.readUpToByChannelPeer[m.channel_id] || {}}
                  allFilesDeleted={chat.allFilesDeleted}
                  deletedBlobIds={chat.deletedBlobIds}
                  fileTransfer={chat.fileTransfers[m.message_id]}
                  threadReplyCount={chat.messages.filter((x) => x.thread_root_id === m.message_id).length}
                  recentEmojis={recentEmojis}
                  msgRefs={chat.msgRefs}
                  longPressTimerRef={longPressTimerRef}
                  touchStartRef={touchStartRef}
                  mobileSheetOpenedAtRef={mobileSheetOpenedAtRef}
                  onOpenCalendar={() => setShowCalendar(true)}
                  onOpenMobileSheet={(msg, url) => {
                    setMobileSheetLinkUrl(url);
                    setMobileMsgSheet(msg);
                  }}
                  onReply={(msg) => {
                    chat.setReplyingTo(msg);
                    composerRef.current?.focus();
                  }}
                  onEdit={(msg) => {
                    chat.setEditingMsg(msg);
                    composerRef.current?.setDraft(msg.text);
                    composerRef.current?.focus();
                  }}
                  onPin={(messageId, pinned) => {
                    sendWsEvent(wsRef.current, "msg.pin", { message_id: messageId, pinned });
                  }}
                  onDelete={(messageId) => {
                    sendWsEvent(wsRef.current, "msg.delete", { message_id: messageId });
                  }}
                  onContextMenu={setContextMenu}
                  onOpenProfile={setProfileModalUser}
                  onJumpToMessage={(id) => chat.jumpToMessage(id)}
                  onRetryOutbox={outbox.retryOutboxMessage}
                  onDeleteOutbox={outbox.deleteOutboxMessage}
                  onTodoToggle={chat.toggleTodoItem}
                  onVotePoll={chat.votePoll}
                  onOpenThread={(msg) => setActiveThreadRootId(msg.thread_root_id || msg.message_id)}
                  onOpenKanbanTask={(taskId) => {
                    setKanbanFocusTaskId(taskId);
                    setShowKanban(true);
                  }}
                  onToggleReaction={chat.toggleReaction}
                  onQuickReact={(messageId, em) => {
                    setRecentEmojis(pushRecentEmoji(em).slice(0, 5));
                    chat.toggleReaction(messageId, em);
                  }}
                  onToggleEmojiPicker={(messageId) =>
                    setEmojiPickerMsgId((cur) => (cur === messageId ? null : messageId))
                  }
                  onFetchDecryptedFile={chat.fetchDecryptedFile}
                  onZoomImage={setLightboxUrl}
                  onSaveFileAs={chat.saveFileAs}
                />
              )}
            />
            <div ref={chat.messagesEndRef} />
          </div>
        </div>

        <div className="relative shrink-0">
          {(chat.unreadBelow > 0 || !chat.isAtBottom) && (
            <div className="pointer-events-none absolute -top-11 right-6 z-30 flex justify-end">
              <button
                data-testid="jump-to-new-pill"
                onClick={() => {
                  if (chat.feedRef.current) {
                    chat.feedRef.current.scrollTo({ top: chat.feedRef.current.scrollHeight, behavior: "smooth" });
                  }
                  chat.isAtBottomRef.current = true;
                  chat.setIsAtBottom(true);
                  chat.setUnreadBelow(0);
                }}
                className="pointer-events-auto flex items-center gap-1.5 rounded-full bg-indigo-600 px-3.5 py-1.5 text-xs font-semibold text-white shadow-xl hover:bg-indigo-500 transition"
              >
                {chat.unreadBelow > 0 ? `К новым сообщениям ↓ (${chat.unreadBelow})` : "Вниз ↓"}
              </button>
            </div>
          )}

          <TypingIndicatorBar typingNames={typingNames} />

          <ChatComposer
            ref={composerRef}
            sessionUserId={session.userId}
            token={session.token}
            activeChannelId={activeChannelId}
            members={chat.members}
            memberMap={chat.memberMap}
            replyingTo={chat.replyingTo}
            editingMsg={chat.editingMsg}
            uploadingFile={chat.uploadingFile}
            uploadProgress={chat.activeUploadProgress}
            onDismissUploadProgress={chat.dismissUploadProgress}
            silentSend={silentSend}
            onToggleSilentSend={() => setSilentSend((v) => !v)}
            onCancelReplyEdit={() => {
              chat.setReplyingTo(null);
              chat.setEditingMsg(null);
            }}
            onSendText={(textToSend) => chat.sendTextMessage(textToSend, outbox)}
            onUploadFile={chat.uploadEncryptedFile}
            onSendTyping={(ch, active) => sendWsEvent(wsRef.current, "typing", { channel_id: ch, active })}
            onOpenSoundpad={() => setShowSoundpad(true)}
          />
        </div>

        {mobileMsgSheet && (
          <MobileMessageSheet
            message={mobileMsgSheet}
            linkUrl={mobileSheetLinkUrl}
            selfUserId={session.userId}
            recentEmojis={recentEmojis}
            openedAtRef={mobileSheetOpenedAtRef}
            onReact={(messageId, em) => {
              setRecentEmojis(pushRecentEmoji(em).slice(0, 5));
              sendWsEvent(wsRef.current, "msg.react", { message_id: messageId, emoji: em });
            }}
            onMoreEmoji={(id) => setEmojiPickerMsgId(id)}
            onReply={(m) => {
              chat.setReplyingTo(m);
              composerRef.current?.focus();
            }}
            onPin={(messageId, pinned) => {
              sendWsEvent(wsRef.current, "msg.pin", { message_id: messageId, pinned });
            }}
            onEdit={(m) => {
              chat.setEditingMsg(m);
              composerRef.current?.setDraft(m.text);
              composerRef.current?.focus();
            }}
            onDelete={(messageId) => {
              sendWsEvent(wsRef.current, "msg.delete", { message_id: messageId });
            }}
            onClose={() => setMobileMsgSheet(null)}
          />
        )}

        {profileModalUser && (
          <UserProfileModal
            user={profileModalUser}
            selfUserId={session.userId}
            selfRole={session.role}
            token={session.token}
            callIdle={call.callStatus === "idle"}
            adminResetTempCode={auth.adminResetTempCode}
            onAdminResetTempCode={auth.setAdminResetTempCode}
            onMentionUser={(username) => {
              composerRef.current?.appendText(`@${username} `);
              composerRef.current?.focus();
            }}
            onStartCall={(uid, video) => call.startCall(uid, video)}
            onClose={() => setProfileModalUser(null)}
          />
        )}

        {editingChannel && (
          <ChannelSettingsModal
            channel={editingChannel}
            channelName={editChannelName}
            allowedUsers={editChannelAllowed}
            members={chat.members}
            onNameChange={setEditChannelName}
            onToggleAllowedUser={(userId, checked) =>
              setEditChannelAllowed((prev) => (checked ? prev.filter((id) => id !== userId) : [...prev, userId]))
            }
            onDelete={async () => {
              if (!editingChannel) return;
              if (!confirm(`Удалить канал #${editingChannel.name} и всю его историю?`)) return;
              const res = await fetch(`/api/channels/${editingChannel.channel_id}`, {
                method: "DELETE",
                headers: { Authorization: `Bearer ${session.token}` },
              });
              if (res.ok) {
                const removedId = editingChannel.channel_id;
                chat.setChannels((prev) => prev.filter((c) => c.channel_id !== removedId));
                if (activeChannelId === removedId) setActiveChannelId("general");
                setEditingChannel(null);
              }
            }}
            onSave={async () => {
              if (!editingChannel) return;
              const res = await fetch(`/api/channels/${editingChannel.channel_id}`, {
                method: "PATCH",
                headers: {
                  "Content-Type": "application/json",
                  Authorization: `Bearer ${session.token}`,
                },
                body: JSON.stringify({
                  name: editChannelName.trim() || editingChannel.name,
                  allowed_users: editChannelAllowed,
                }),
              });
              if (res.ok) {
                const updated = await res.json();
                chat.setChannels((prev) =>
                  prev.map((c) => (c.channel_id === editingChannel.channel_id ? { ...c, ...updated } : c)),
                );
                setEditingChannel(null);
              }
            }}
            onClose={() => setEditingChannel(null)}
          />
        )}

        {auth.totpResetPrompt && (
          <TotpResetSetupModal
            apiBase=""
            token={session.token}
            initialSecret={auth.totpResetPrompt.secret}
            initialUri={auth.totpResetPrompt.uri}
            onDone={() => auth.setTotpResetPrompt(null)}
          />
        )}

        {dragging && (
          <div className="pointer-events-none absolute inset-0 z-40 flex items-center justify-center bg-black/70">
            <div className="rounded-2xl border-2 border-dashed border-indigo-400 bg-[#2b2d31] px-8 py-6 text-lg font-semibold">
              Отпустите файлы для зашифрованной отправки
            </div>
          </div>
        )}
      </main>

      {emojiPickerMsgId && (
        <EmojiPicker
          onSelect={(em) => {
            setRecentEmojis(pushRecentEmoji(em).slice(0, 5));
            sendWsEvent(wsRef.current, "msg.react", { message_id: emojiPickerMsgId, emoji: em });
            setEmojiPickerMsgId(null);
          }}
          onClose={() => setEmojiPickerMsgId(null)}
        />
      )}

      {showCalendar && (
        <DateCalendarModal
          availableDays={chat.availableDays}
          onSelectDay={(dayKey) => {
            const first = chat.channelMsgs.find((m) => dayKeyFromUnix(m.created_at) === dayKey);
            if (first) chat.jumpToMessage(first.message_id);
          }}
          onClose={() => setShowCalendar(false)}
        />
      )}

      {inviteModalCode && (
        <div
          className="fixed inset-0 z-50 flex items-center justify-center bg-black/70"
          onClick={() => setInviteModalCode(null)}
        >
          <div
            className="w-96 rounded-xl border border-zinc-700 bg-[#2b2d31] p-5 shadow-2xl"
            onClick={(e) => e.stopPropagation()}
          >
            <h3 className="text-lg font-bold mb-2">Пригласить участника</h3>
            <p className="text-xs text-zinc-400 mb-3">Одноразовый код (действует 24 часа):</p>
            <div className="flex items-center gap-2 rounded-lg border border-zinc-700 bg-[#1e1f22] px-3 py-2">
              <code className="flex-1 font-mono text-sm text-indigo-300">{inviteModalCode}</code>
              <button
                onClick={async () => {
                  if (await copyToClipboard(inviteModalCode)) {
                    setInviteCopied(true);
                    setTimeout(() => setInviteCopied(false), 1500);
                  }
                }}
                className="text-zinc-400 hover:text-white"
              >
                {inviteCopied ? <Check className="h-4 w-4 text-emerald-400" /> : <Copy className="h-4 w-4" />}
              </button>
            </div>
          </div>
        </div>
      )}

      {showPinnedModal && (
        <div
          className="fixed inset-0 z-50 flex items-center justify-center bg-black/70"
          onClick={() => setShowPinnedModal(false)}
        >
          <div
            className="w-[480px] rounded-xl border border-zinc-700 bg-[#2b2d31] p-4 shadow-2xl"
            onClick={(e) => e.stopPropagation()}
          >
            <div className="flex items-center justify-between mb-3">
              <h3 className="font-bold">Закреплённые сообщения ({chat.pinnedMsgs.length})</h3>
              <button onClick={() => setShowPinnedModal(false)}>
                <X className="h-4 w-4" />
              </button>
            </div>
            <div className="max-h-80 space-y-2 overflow-y-auto">
              {chat.pinnedMsgs.length === 0 ? (
                <div className="py-8 text-center text-sm text-zinc-400">Нет закреплённых сообщений</div>
              ) : (
                chat.pinnedMsgs.map((m) => (
                  <div
                    key={m.message_id}
                    onClick={() => {
                      setShowPinnedModal(false);
                      chat.jumpToMessage(m.message_id);
                    }}
                    className="cursor-pointer rounded-lg border border-zinc-700 bg-[#1e1f22] p-2.5 hover:border-indigo-500"
                  >
                    <div className="text-xs font-semibold text-indigo-300">{chat.memberMap[m.sender_user_id]?.username}</div>
                    <div className="text-sm text-zinc-200 line-clamp-2">{m.text}</div>
                  </div>
                ))
              )}
            </div>
          </div>
        </div>
      )}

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
          // Automatically rotate new room-key epoch to active non-revoked E2EE MCP keys as well (forward secrecy).
          try {
            const membersRes = await auth.apiFetch("/api/room/members");
            const activeE2EEKeys: Array<{ key_id: string; e2ee_pubkey: string }> = Array.isArray(membersRes?.e2ee_mcp_keys)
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
        onLogout={async () => {
          setShowSettings(false);
          try {
            await auth.apiFetch("/api/auth/logout", { method: "POST" });
          } catch {}
          auth.persistSession(null);
        }}
        onSaveProfile={async (statusText, statusColor, displayName, bio, avatarColor, avatarUrl) => {
          await auth.apiFetch("/api/users/me/profile", {
            method: "PUT",
            body: JSON.stringify({
              display_name: displayName,
              bio,
              avatar_color: avatarColor,
              avatar_url: avatarUrl,
              status_text: statusText,
              status_color: statusColor,
            }),
          });
        }}
        onSettingsChange={(next) => {
          const prev = clientSettingsRef.current;
          setClientSettings(next);
          call.applyLiveCallSettings(prev, next);
        }}
      />

      {contextMenu && (
        <MessageContextMenu
          contextMenu={contextMenu}
          selfUserId={session.userId}
          selfRole={session.role}
          callIdle={call.callStatus === "idle"}
          onReact={(messageId, em) => {
            sendWsEvent(wsRef.current, "msg.react", { message_id: messageId, emoji: em });
          }}
          onReply={(cm) => {
            chat.setReplyingTo(cm);
            composerRef.current?.focus();
          }}
          onOpenThread={(cm) => setActiveThreadRootId(cm.thread_root_id || cm.message_id)}
          onCreateKanbanFromMessage={(cm) => {
            const firstLine = (cm.text || "").split("\n")[0].slice(0, 120);
            const author = chat.memberMap[cm.sender_user_id]?.username || cm.sender_user_id;
            setKanbanInitialDraft({
              title: firstLine || "Задача из чата",
              description: `Создано из сообщения @${author}:\n\n${cm.text || ""}`,
            });
            setShowKanban(true);
          }}
          onPin={(messageId, pinned) => {
            sendWsEvent(wsRef.current, "msg.pin", { message_id: messageId, pinned });
          }}
          onEdit={(cm) => {
            chat.setEditingMsg(cm);
            composerRef.current?.setDraft(cm.text);
            composerRef.current?.focus();
          }}
          onDelete={(messageId) => {
            sendWsEvent(wsRef.current, "msg.delete", { message_id: messageId });
          }}
          onOpenProfile={(m) => setProfileModalUser(m)}
          onMentionUser={(username) => {
            composerRef.current?.appendText(`@${username} `);
            composerRef.current?.focus();
          }}
          onStartCall={(uid, video) => call.startCall(uid, video)}
          onOpenAudioMenu={(x, y, targetId, label) => setAudioContextMenu({ x, y, targetId, label })}
          onSelectChannel={(channelId) => {
            setActiveChannelId(channelId);
            chat.setUnreadByChannel((prev) => ({ ...prev, [channelId]: 0 }));
            chat.loadChannelMessages(channelId, 0).catch(() => {});
          }}
          onMarkChannelRead={(channelId) => {
            chat.setUnreadByChannel((prev) => ({ ...prev, [channelId]: 0 }));
          }}
          onOpenChannelSettings={(c) => {
            setEditingChannel(c);
            setEditChannelName(c.name);
            setEditChannelAllowed(c.allowed_users || []);
          }}
          onClose={() => setContextMenu(null)}
        />
      )}

      {audioContextMenu && (
        <div
          data-testid="audio-context-menu"
          onClick={(e) => e.stopPropagation()}
          style={{
            left: Math.min(audioContextMenu.x, window.innerWidth - 230),
            top: Math.min(audioContextMenu.y, window.innerHeight - 130),
          }}
          className="fixed z-50 w-56 rounded-xl border border-zinc-700 bg-[#2b2d31] p-3 shadow-2xl space-y-2.5 text-xs"
        >
          <div className="font-bold text-zinc-200 truncate">Звук: {audioContextMenu.label}</div>
          <label className="flex items-center justify-between cursor-pointer">
            <span className="text-zinc-300">Выключить звук</span>
            <input
              type="checkbox"
              checked={Boolean(call.streamAudioPrefs[audioContextMenu.targetId]?.muted)}
              onChange={(e) =>
                call.setStreamAudioPrefs((prev) => ({
                  ...prev,
                  [audioContextMenu.targetId]: {
                    volume: prev[audioContextMenu.targetId]?.volume ?? 1,
                    muted: e.target.checked,
                  },
                }))
              }
              className="h-4 w-4 rounded border-zinc-700 bg-zinc-800 text-indigo-600"
            />
          </label>
          <div>
            <div className="flex justify-between text-[11px] text-zinc-400 mb-1">
              <span>Громкость</span>
              <span>{Math.round((call.streamAudioPrefs[audioContextMenu.targetId]?.volume ?? 1) * 100)}%</span>
            </div>
            <input
              type="range"
              min={0}
              max={1}
              step={0.05}
              value={call.streamAudioPrefs[audioContextMenu.targetId]?.volume ?? 1}
              onChange={(e) =>
                call.setStreamAudioPrefs((prev) => ({
                  ...prev,
                  [audioContextMenu.targetId]: {
                    muted: prev[audioContextMenu.targetId]?.muted ?? false,
                    volume: Number(e.target.value),
                  },
                }))
              }
              className="w-full accent-indigo-500"
            />
          </div>
        </div>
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

      {showQuickSwitcher && (
        <div
          className="animate-backdrop-in fixed inset-0 z-50 flex items-start justify-center bg-black/75 pt-24 p-4"
          onClick={() => setShowQuickSwitcher(false)}
        >
          <div
            onClick={(e) => e.stopPropagation()}
            className="animate-modal-in w-full max-w-md rounded-2xl border border-zinc-700 bg-[#2b2d31] p-4 shadow-2xl"
          >
            <div className="mb-2 flex items-center gap-2 rounded-lg border border-zinc-700 bg-[#1e1f22] px-3 py-2">
              <Search className="h-4 w-4 text-zinc-400" />
              <input
                autoFocus
                value={quickSwitcherQuery}
                onChange={(e) => setQuickSwitcherQuery(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === "Enter") {
                    const q = quickSwitcherQuery.trim().toLowerCase();
                    const first = chat.channels.find((c) => !q || c.name.toLowerCase().includes(q));
                    if (first) {
                      setActiveChannelId(first.channel_id);
                      chat.loadChannelMessages(first.channel_id, 0).catch(() => {});
                      setShowQuickSwitcher(false);
                    }
                  }
                }}
                placeholder="Быстрый переход к каналу (Ctrl+K)..."
                className="flex-1 bg-transparent text-sm text-white outline-none"
              />
            </div>
            <div className="max-h-64 space-y-1 overflow-y-auto">
              {chat.channels
                .filter(
                  (c) => !quickSwitcherQuery.trim() || c.name.toLowerCase().includes(quickSwitcherQuery.trim().toLowerCase()),
                )
                .map((c) => (
                  <button
                    key={c.channel_id}
                    onClick={() => {
                      setActiveChannelId(c.channel_id);
                      chat.setUnreadBelow(0);
                      chat.setUnreadByChannel((prev) => ({ ...prev, [c.channel_id]: 0 }));
                      chat.loadChannelMessages(c.channel_id, 0).catch(() => {});
                      setShowQuickSwitcher(false);
                    }}
                    className={`flex w-full items-center gap-2 rounded-lg px-3 py-2 text-left text-sm transition ${
                      c.channel_id === activeChannelId ? "bg-indigo-600/30 text-white" : "text-zinc-300 hover:bg-zinc-700/60"
                    }`}
                  >
                    <Hash className="h-4 w-4 text-zinc-400" />
                    <span className="truncate">{c.name}</span>
                  </button>
                ))}
            </div>
          </div>
        </div>
      )}

      {lightboxUrl && (
        <div
          className="animate-backdrop-in fixed inset-0 z-50 flex items-center justify-center bg-black/90 p-4"
          onClick={() => setLightboxUrl(null)}
        >
          <div
            className="animate-modal-in relative flex max-h-[92vh] max-w-[92vw] flex-col items-center"
            onClick={(e) => e.stopPropagation()}
          >
            <div className="mb-2 flex w-full items-center justify-end gap-2">
              <a
                href={lightboxUrl}
                download="hypercord-image.png"
                className="flex items-center gap-1.5 rounded-lg bg-zinc-800/90 px-3 py-1.5 text-xs font-medium text-white hover:bg-indigo-600"
              >
                <Download className="h-4 w-4" />
                Скачать
              </a>
              <button
                onClick={() => setLightboxUrl(null)}
                className="rounded-lg bg-zinc-800/90 p-1.5 text-zinc-300 hover:bg-zinc-700 hover:text-white"
                title="Закрыть (Esc)"
              >
                <X className="h-4 w-4" />
              </button>
            </div>
            <img src={lightboxUrl} alt="Preview" className="max-h-[85vh] max-w-[90vw] rounded-lg object-contain shadow-2xl" />
          </div>
        </div>
      )}
    </div>
  );
}

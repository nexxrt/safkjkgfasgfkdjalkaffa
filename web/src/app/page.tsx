"use client";

import React, { useCallback, useDeferredValue, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import dynamic from "next/dynamic";
import packageJson from "../../package.json";
import {
  AlertCircle,
  ArrowLeftRight,
  Bell,
  BellOff,
  Calendar,
  Check,
  CheckCheck,
  ChevronDown,
  ChevronUp,
  Clock,
  Copy,
  Download,
  Edit2,
  FolderOpen,
  GripVertical,
  Hash,
  Image as ImageIcon,
  KanbanSquare,
  LayoutGrid,
  List,
  LogOut,
  Maximize2,
  Menu,
  Mic,
  MicOff,
  Minimize2,
  Monitor,
  Music,
  Paperclip,
  PenTool,
  Phone,
  PhoneOff,
  PictureInPicture2,
  Pin,
  Plus,
  Reply,
  Search,
  Send,
  Settings,
  Shield,
  Sliders,
  Smartphone,
  Smile,
  SmilePlus,
  Trash2,
  UserPlus,
  Video,
  VideoOff,
  Volume2,
  X,
  ZoomIn,
  ZoomOut,
} from "lucide-react";
import {
  authPublicKey,
  b64uDecode,
  b64uEncode,
  decryptBundle,
  decryptLegacyLoginBundle,
  deriveKekFromPassword,
  decryptFileBytes,
  decryptMessage,
  decryptSignal,
  deriveSubkey,
  encryptBundle,
  encryptMessage,
  encryptSignal,
  generateBundle,
  identityPublicKey,
  randomBytes,
  safeUUID,
  safetyCode,
  sealRoomKey,
  unsealRoomKey,
  type UserKeyBundle,
} from "@/lib/crypto";
import {
  copyToClipboard,
  getAndroidBridge,
  requestNotifyPermission,
  showBrowserNotification,
  soundManager,
} from "@/lib/sound";
import { logger } from "@/lib/logger";
import {
  buildVideoCaptureConstraints,
  getAudioMaxBitrateBps,
  getCameraMaxBitrate,
  getScreenMaxBitrateBps,
  getVideoCaptureFallbackProfiles,
  MAX_SCREEN_BITRATE_KBPS,
  normalizeVideoFrameRate,
  setSdpMaxBitrate,
} from "@/lib/media-quality";
import { SerialTaskQueue } from "@/lib/serial_task_queue";
import { attemptIceRestart } from "@/lib/ice-restart";
import { getCallConnectionInfo } from "@/lib/call-diagnostics";
import {
  MediaTrackReplacementError,
  replaceMediaTrackAcrossPeerConnections,
} from "@/lib/media-track-replacement";
import {
  MEDIA_E2EE_PROTOCOL_VERSION,
  getMediaE2EEVideoCodecPreferences,
  mediaE2EEAgreementMatches,
  negotiateMediaE2EE,
} from "@/lib/call-media-capabilities";
import {
  decodeP2PChunk,
  encodeP2PChunk,
  isP2PTransferComplete,
  hasP2PRoomKeyChanged,
  parseP2PFileMetadata,
  MAX_P2P_CHUNK_BYTES,
  MAX_P2P_QUEUED_MESSAGES,
  P2P_ENCRYPTED_CHUNK_OVERHEAD,
  isP2PControlMessageWithinLimits,
  MAX_P2P_CONTROL_MESSAGE_BYTES,
  P2PTransferReplayGuard,
  P2PIncomingOfferRateLimiter,
  P2PTransferSlot,
  isKnownP2PControlType,
  isValidP2PCompletionAck,
  isValidP2PTransferId,
  retainP2PReceivedFiles,
  type P2PReceivedFile,
} from "@/lib/p2p-file-transfer";
import { sanitizeP2PFilename } from "@/lib/p2p-file-transfer";
import {
  decryptFileV2Stream,
  decryptFileV2ToBytes,
  fileV2ChunkCount,
  fileV2EncryptedSize,
  isValidFileTransferBlobId,
  FILE_V2_PLAIN_CHUNK_BYTES,
  FILE_V2_MAX_PREVIEW_BYTES,
  readReadableStreamBounded,
  uploadFileV2Chunks,
  type FileTransferV2Metadata,
} from "@/lib/file-transfer-v2";
import {
  sendWebSocketMessageWithAck,
  WebSocketDeliveryUncertainError,
} from "@/lib/ws-message-ack";
import {
  upsertOrderedChatMessage,
} from "@/lib/chat-message-order";
import {
  mergeChatHistoryWindow,
  MAX_CHAT_MESSAGES_PER_CHANNEL,
} from "@/lib/chat-message-window";
import {
  captureChatScrollAnchor,
  restoreChatScrollAnchor,
} from "@/lib/chat-scroll-anchor";
import type { ChatMessage, Member, Reaction, TodoCheck } from "@/lib/chat-types";
import { useBoundedChatMessages } from "@/lib/use-bounded-chat-messages";
import { getWebSocketReconnectDelay } from "@/lib/reconnect-backoff";
import {
  formatFileMessageText,
  normalizeAttachmentFileName,
  resolveComposerSubmitPlan,
} from "@/lib/composer-send";
import { computeGroupReceiptSeq } from "@/lib/message-receipts";
import {
  WS_DISCONNECT_BANNER_GRACE_MS,
  WS_IDLE_TIMEOUT_MS,
  WS_KEEPALIVE_INTERVAL_MS,
  WS_PROBE_TIMEOUT_MS,
  shouldProbeConnection,
} from "@/lib/ws-stability";
import {
  TYPING_IDLE_STOP_MS,
  TYPING_REMOTE_TTL_MS,
  applyRemoteTypingEvent,
  clearUserTyping,
  formatTypingLabel,
  getActiveTypingUserIds,
  hasAnyTypingEntries,
  pruneExpiredTyping,
  shouldSendTypingHeartbeat,
  type TypingStateByChannel,
} from "@/lib/typing-indicator";
import { sendWsEvent } from "@/lib/ws-send";
import {
  clearDecryptedImageCache,
  getCachedImageUrl,
  setCachedImageUrl,
} from "@/lib/decrypted-image-cache";
import {
  clearSessionClientStorage,
  filterOutboxForUser,
} from "@/lib/session-cleanup";
import { stripProfileSettings } from "@/lib/profile-settings";
import { getRecentEmojis, pushRecentEmoji } from "@/lib/emoji-recents";
import { playSoundpadEffect } from "@/lib/soundpad-effects";
import {
  normalizeSharedMediaURL,
  type SharedMediaQueueItem,
  type SharedMediaState,
} from "@/lib/shared-media-types";
import {
  computeEmojiFingerprint,
  dayKeyFromUnix,
  DEFAULT_CLIENT_SETTINGS,
  formatBytes,
  formatDayLabel,
  formatDuration,
  isImageName,
  QUICK_REACTIONS,
  SLASH_COMMANDS,
  STATUS_COLORS,
  type Channel,
  type OutboxItem,
  type SessionData,
} from "@/lib/app-types";
import { ChatMessageBody } from "@/components/ChatMessageBody";
import { ChatMessageReactions } from "@/components/ChatMessageReactions";
import {
  VirtualizedMessageList,
  type VirtualizedMessageListHandle,
} from "@/components/VirtualizedMessageList";
import { FxOverlay } from "@/components/FxOverlay";
import { OnboardingView } from "@/components/OnboardingView";
import type { ClientSettings, SettingsTab } from "@/components/SettingsModal";
import { TamagotchiPet } from "@/components/TamagotchiPet";
import type { BoardStroke, WbElement } from "@/components/WhiteboardModal";
import { FileGridThumb, ImageAttachment, MediaAttachment } from "@/components/chat/MediaAttachments";
import { VideoTile, AudioStreamTile } from "@/components/call/MediaTiles";
import { TotpResetSetupModal } from "@/components/auth/TotpResetSetupModal";
import { UserProfileModal } from "@/components/modals/UserProfileModal";
import { ChannelSettingsModal } from "@/components/modals/ChannelSettingsModal";
import { MobileMessageSheet } from "@/components/chat/MobileMessageSheet";
import { MessageContextMenu } from "@/components/chat/MessageContextMenu";
import { ChatComposer, type ChatComposerHandle } from "@/components/chat/ChatComposer";
import { TypingIndicatorBar } from "@/components/chat/TypingIndicatorBar";
import { AppSidebar } from "@/components/sidebar/AppSidebar";
import { ChatHeader } from "@/components/chat/ChatHeader";
import { FilesPanel } from "@/components/chat/FilesPanel";
import { CallStage } from "@/components/call/CallStage";
import { MessageRow } from "@/components/chat/MessageRow";
import { useDragResize } from "@/hooks/useDragResize";

const DateCalendarModal = dynamic(
  () => import("@/components/DateCalendarModal").then((m) => m.DateCalendarModal),
  { ssr: false },
);
const EmojiPicker = dynamic(
  () => import("@/components/EmojiPicker").then((m) => m.EmojiPicker),
  { ssr: false },
);
const GiphyPicker = dynamic(
  () => import("@/components/GiphyPicker").then((m) => m.GiphyPicker),
  { ssr: false },
);
const SettingsModal = dynamic(
  () => import("@/components/SettingsModal").then((m) => m.SettingsModal),
  { ssr: false },
);
const SharedMediaPlayer = dynamic(
  () => import("@/components/SharedMediaPlayer").then((m) => m.SharedMediaPlayer),
  { ssr: false },
);
const SoundpadModal = dynamic(
  () => import("@/components/SoundpadModal").then((m) => m.SoundpadModal),
  { ssr: false },
);
const WhiteboardModal = dynamic(
  () => import("@/components/WhiteboardModal").then((m) => m.WhiteboardModal),
  { ssr: false },
);
const KanbanBoardModal = dynamic(
  () => import("@/components/KanbanBoardModal").then((m) => m.KanbanBoardModal),
  { ssr: false },
);

const ANDROID_NATIVE_SAVE_MAX_BYTES = 16 * 1024 * 1024;

async function cancelResponseBody(body: ReadableStream<Uint8Array> | null | undefined): Promise<void> {
  if (!body) return;
  try { await body.cancel(); } catch {}
}

async function readResponseTextBounded(response: Response, maxBytes = 512): Promise<string> {
  const reader = response.body?.getReader();
  if (!reader) return "";
  const chunks: Uint8Array[] = [];
  let total = 0;
  let done = false;
  try {
    while (total < maxBytes) {
      const next = await reader.read();
      if (next.done) { done = true; break; }
      const take = next.value.subarray(0, maxBytes - total);
      if (take.length) { chunks.push(take.slice()); total += take.length; }
      if (take.length !== next.value.length) break;
    }
    const bytes = new Uint8Array(total);
    let offset = 0;
    for (const chunk of chunks) { bytes.set(chunk, offset); offset += chunk.length; }
    const text = new TextDecoder().decode(bytes);
    bytes.fill(0);
    return text;
  } catch {
    return "";
  } finally {
    if (!done) { try { await reader.cancel(); } catch {} }
    reader.releaseLock();
    for (const chunk of chunks) chunk.fill(0);
  }
}

export default function HyperCordPage() {
  const [session, setSession] = useState<SessionData | null>(null);
  const [authError, setAuthError] = useState<string | null>(null);
  const [pendingTotp, setPendingTotp] = useState<{
    username: string;
    secret: string;
    uri: string;
    deviceId: string;
    kekB64: string;
    bundle: UserKeyBundle;
  } | null>(null);

  const [wsConnected, setWsConnected] = useState(false);
  const [showReconnectingBanner, setShowReconnectingBanner] = useState(false);
  const lastWsProbeRef = useRef<number>(0);
  const isStagingHost =
    typeof window !== "undefined" && window.location.hostname === "gazenwagen.nexxrt.com";
  useEffect(() => {
    if (wsConnected) {
      setShowReconnectingBanner(false);
      return;
    }
    if (typeof navigator !== "undefined" && navigator.onLine === false) {
      setShowReconnectingBanner(true);
      return;
    }
    const timer = setTimeout(() => setShowReconnectingBanner(true), WS_DISCONNECT_BANNER_GRACE_MS);
    return () => clearTimeout(timer);
  }, [wsConnected]);
  const [channels, setChannels] = useState<Channel[]>([]);
  const [activeChannelId, setActiveChannelId] = useState("general");
  const activeChannelRef = useRef(activeChannelId);
  activeChannelRef.current = activeChannelId;
  const [members, setMembers] = useState<Member[]>([]);
  const {
    messages,
    messagesRef,
    setMessages,
    setRawMessages,
  } = useBoundedChatMessages<ChatMessage>(activeChannelRef);
  const [typingState, setTypingState] = useState<TypingStateByChannel>({});
  const [typingNowMs, setTypingNowMs] = useState<number>(() => Date.now());
  const [searchQuery, setSearchQuery] = useState("");

  // Composer & UI state
  const [replyingTo, setReplyingTo] = useState<ChatMessage | null>(null);
  const [editingMsg, setEditingMsg] = useState<ChatMessage | null>(null);
  const [highlightedId, setHighlightedId] = useState<string | null>(null);
  const [emojiPickerMsgId, setEmojiPickerMsgId] = useState<string | null>(null);
  const [recentEmojis, setRecentEmojis] = useState<string[]>(() => getRecentEmojis().slice(0, 5));

  // Draggable layout state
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
  const [peeActive, setPeeActive] = useState(false);
  const [doodooActive, setDoodooActive] = useState(false);
  const [megadoodooActive, setMegadoodooActive] = useState(false);
  const [goydaActive, setGoydaActive] = useState(false);
  const [dragging, setDragging] = useState(false);

  // LazyLoad & Scroll & Loading state
  const [hasMoreByChannel, setHasMoreByChannel] = useState<Record<string, boolean>>({});
  const [hasNewerByChannel, setHasNewerByChannel] = useState<Record<string, boolean>>({});
  const [loadingOlder, setLoadingOlder] = useState(false);
  const [loadingNewer, setLoadingNewer] = useState(false);
  const [initialLoading, setInitialLoading] = useState(true);
  const [uploadingFile, setUploadingFile] = useState(false);
  const [unreadBelow, setUnreadBelow] = useState(0);
  const [isAtBottom, setIsAtBottom] = useState(true);
  const [unreadByChannel, setUnreadByChannel] = useState<Record<string, number>>({});
  const [deletedBlobIds, setDeletedBlobIds] = useState<Set<string>>(() => new Set());
  const [allFilesDeleted, setAllFilesDeleted] = useState(false);
  const [showSoundpad, setShowSoundpad] = useState(false);
  const [showBoard, setShowBoard] = useState(false);
  const [showKanban, setShowKanban] = useState(false);
  const [kanbanSyncNonce, setKanbanSyncNonce] = useState(0);
  const [wbRemoteEvent, setWbRemoteEvent] = useState<{ seq: number; type: "upsert" | "delete" | "clear"; boardId?: string; element?: WbElement; id?: string } | null>(null);
  const [wbRemoteCursors, setWbRemoteCursors] = useState<Record<string, { name: string; color: string; boardId: string; x: number; y: number; ts: number }>>({});
  const wbSeqRef = useRef(0);
  const [searchMatchIdx, setSearchMatchIdx] = useState(0);
  const [unreadStartSeq, setUnreadStartSeq] = useState<number | null>(null);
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
  const [showQuickSwitcher, setShowQuickSwitcher] = useState(false);
  const [quickSwitcherQuery, setQuickSwitcherQuery] = useState("");
  const [incomingStroke, setIncomingStroke] = useState<BoardStroke | null>(null);
  const [boardClearSignal, setBoardClearSignal] = useState(0);
  const [showFilesDrawer, setShowFilesDrawer] = useState(false);
  const [filesSearch, setFilesSearch] = useState("");
  const [filesFilter, setFilesFilter] = useState<"all" | "image" | "doc" | "media">("all");
  const [filesViewMode, setFilesViewMode] = useState<"list" | "grid">("list");
  const [showMediaPlayer, setShowMediaPlayer] = useState(false);
  const [sharedMedia, setSharedMedia] = useState<SharedMediaState | null>(null);
  const [profileModalUser, setProfileModalUser] = useState<Member | null>(null);
  const [mobileMsgSheet, setMobileMsgSheet] = useState<ChatMessage | null>(null);
  const [mobileSheetLinkUrl, setMobileSheetLinkUrl] = useState<string | null>(null);
  const mobileSheetOpenedAtRef = useRef(0);
  const [myPresenceStatus, setMyPresenceStatus] = useState<"online" | "idle" | "dnd">("online");
  const myPresenceStatusRef = useRef<"online" | "idle" | "dnd">("online");
  const [readUpToByChannelPeer, setReadUpToByChannelPeer] = useState<Record<string, Record<string, number>>>({});
  const lastSentReadSeqRef = useRef<Record<string, number>>({});
  const outboxRef = useRef<OutboxItem[]>([]);
  const ackTimersRef = useRef<Record<string, ReturnType<typeof setTimeout>>>({});
  const lastWsPongRef = useRef<number>(Date.now());
  const forceReconnectRef = useRef<(() => void) | null>(null);
  const [silentSend, setSilentSend] = useState(false);
  const [editingChannel, setEditingChannel] = useState<Channel | null>(null);
  const [editChannelName, setEditChannelName] = useState("");
  const [editChannelAllowed, setEditChannelAllowed] = useState<string[]>([]);
  const [totpResetPrompt, setTotpResetPrompt] = useState<{ secret: string; uri: string; code: string; error?: string } | null>(null);
  const [adminResetTempCode, setAdminResetTempCode] = useState<{ username: string; code: string } | null>(null);
  const longPressTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const touchStartRef = useRef<{ x: number; y: number; msgId: string } | null>(null);

  // Client settings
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

  // WebRTC call state
  const [callStatus, setCallStatus] = useState<"idle" | "calling" | "ringing" | "connected">("idle");
  const [callConnectedAt, setCallConnectedAt] = useState<number | null>(null);
  const [iceState, setIceState] = useState<string>("new");
  const [callError, setCallError] = useState<string | null>(null);
  const [showStreamSettings, setShowStreamSettings] = useState(false);
  const [callInputDevices, setCallInputDevices] = useState<MediaDeviceInfo[]>([]);
  const [callDeviceError, setCallDeviceError] = useState<string | null>(null);
  const [streamAudioPrefs, setStreamAudioPrefs] = useState<Record<string, { volume: number; muted: boolean }>>(() => {
    if (typeof window === "undefined") return {};
    try {
      const raw = localStorage.getItem("hc_stream_audio_prefs");
      if (raw) return JSON.parse(raw);
    } catch {}
    return {};
  });
  useEffect(() => {
    try {
      localStorage.setItem("hc_stream_audio_prefs", JSON.stringify(streamAudioPrefs));
    } catch {}
  }, [streamAudioPrefs]);
  const [audioContextMenu, setAudioContextMenu] = useState<{ x: number; y: number; targetId: string; label: string } | null>(null);
  const [contextMenu, setContextMenu] = useState<
    | { x: number; y: number; kind: "message"; msg: ChatMessage; linkUrl?: string }
    | { x: number; y: number; kind: "member"; member: Member }
    | { x: number; y: number; kind: "channel"; channel: Channel }
    | null
  >(null);
  const [p2pStatus, setP2pStatus] = useState<string | null>(null);
  const [p2pReceivedFiles, setP2pReceivedFiles] = useState<P2PReceivedFile[]>([]);
  const p2pReceivedUrlsRef = useRef<Set<string>>(new Set());
  useEffect(() => {
    const currentUrls = new Set(p2pReceivedFiles.map((file) => file.url));
    for (const previousUrl of p2pReceivedUrlsRef.current) {
      if (!currentUrls.has(previousUrl)) URL.revokeObjectURL(previousUrl);
    }
    p2pReceivedUrlsRef.current = currentUrls;
  }, [p2pReceivedFiles]);
  useEffect(() => {
    const revokeRetainedDownloads = (event: PageTransitionEvent) => {
      if (event.persisted) return;
      for (const url of p2pReceivedUrlsRef.current) URL.revokeObjectURL(url);
      p2pReceivedUrlsRef.current.clear();
    };
    window.addEventListener("pagehide", revokeRetainedDownloads);
    return () => window.removeEventListener("pagehide", revokeRetainedDownloads);
  }, []);
  const [p2pPendingOffer, setP2pPendingOffer] = useState<{ id: string; name: string; size: number; mime: string; version: 2; keyEpoch: number } | null>(null);
  const p2pAcceptResolverRef = useRef<{ id: string; resolve: (accepted: boolean) => void } | null>(null);
  const p2pCompleteResolverRef = useRef<{ id: string; size: number; resolve: (completed: boolean) => void } | null>(null);
  const p2pActiveSendIdRef = useRef<string | null>(null);
  const p2pCancelledSendIdRef = useRef<string | null>(null);
  const p2pReceiveAbortRef = useRef<(() => void) | null>(null);
  const p2pRoomKeySnapshotRef = useRef<{ epoch: number; key: Uint8Array } | null>(null);
  const p2pTransferSlotRef = useRef(new P2PTransferSlot());
  const p2pIncomingOfferRateLimiterRef = useRef(new P2PIncomingOfferRateLimiter());
  const p2pReceiverDecisionRef = useRef<((accepted: boolean) => void) | null>(null);
  const [streamStats, setStreamStats] = useState<{
    outFps: number;
    inFps: number;
    rttMs: number | null;
    outRes: string;
    inRes: string;
    outBitrateMbps: string;
    inBitrateMbps: string;
    outCodec: string;
    inCodec: string;
    encoder: string;
  }>({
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
  });
  const callConnectedAtRef = useRef<number | null>(null);
  const screenAudioSenderRef = useRef<RTCRtpSender | null>(null);
  const prevRtpRef = useRef<{ ts: number; outFrames: number; inFrames: number; outBytes: number; inBytes: number } | null>(null);
  const [pingMs, setPingMs] = useState<number>(0);
  const [serverMetrics, setServerMetrics] = useState<{
    uptime_sec: number;
    goroutines: number;
    num_cpu: number;
    alloc_mb: number;
    sys_mb: number;
    ws_clients: number;
    db_messages: number;
    load_high: boolean;
  } | null>(null);
  const [showMonitor, setShowMonitor] = useState(false);
  const [cipherEmojis, setCipherEmojis] = useState<string[] | null>(null);
  const [packetLossPct, setPacketLossPct] = useState<number>(0);
  const [floatingCall, setFloatingCall] = useState(false);
  const [floatingPos, setFloatingPos] = useState<{ x: number; y: number }>({ x: 24, y: 24 });
  const [mediaE2eeActive, setMediaE2eeActive] = useState(false);
  const callStatusRef = useRef(callStatus);
  const e2eeWorkerRef = useRef<Worker | null>(null);
  const mediaE2eeKeyReadyRef = useRef(false);
  const mediaE2eeKeyRequestIdRef = useRef<string | null>(null);
  const mediaE2eeEncodeFrameReadyRef = useRef(false);
  const mediaE2eeDecodeFrameReadyRef = useRef(false);
  const mediaE2EEForCallRef = useRef(false);
  const e2eeAttachedTargetsRef = useRef(new WeakSet<object>());
  const extraPeersRef = useRef<Map<string, { pc: RTCPeerConnection; callId: string; userId: string }>>(new Map());
  const signalQueueRef = useRef<Promise<void>>(Promise.resolve());
  const callBusyRef = useRef(false);
  const callGenRef = useRef(0);
  const dragCounterRef = useRef(0);
  const [incomingCall, setIncomingCall] = useState<{
    callId: string;
    fromUserId: string;
    fromDeviceId: string;
    sdp: string;
    sdpType: RTCSdpType;
    video: boolean;
    mediaE2EE: boolean;
    mediaE2EEVersion: number;
  } | null>(null);
  const [micOn, setMicOnState] = useState(true);
  const [camOn, setCamOnState] = useState(false);
  const micOnRef = useRef(true);
  const camOnRef = useRef(false);
  const setMicOn = useCallback((enabled: boolean) => {
    micOnRef.current = enabled;
    setMicOnState(enabled);
  }, []);
  const setCamOn = useCallback((enabled: boolean) => {
    camOnRef.current = enabled;
    setCamOnState(enabled);
  }, []);
  const [screenOn, setScreenOn] = useState(false);
  const [localStream, setLocalStream] = useState<MediaStream | null>(null);
  const [screenStream, setScreenStream] = useState<MediaStream | null>(null);
  const [remoteStreams, setRemoteStreams] = useState<{ id: string; stream: MediaStream }[]>([]);
  const [fullscreenStream, setFullscreenStream] = useState<MediaStream | null>(null);
  const callConnectionInfo = getCallConnectionInfo(iceState);

  const wsRef = useRef<WebSocket | null>(null);
  const pcRef = useRef<RTCPeerConnection | null>(null);
  const callInputSwitchRef = useRef<Record<"audioinput" | "videoinput", boolean>>({
    audioinput: false,
    videoinput: false,
  });
  const fileDcRef = useRef<RTCDataChannel | null>(null);
  const p2pReplayGuardRef = useRef(new P2PTransferReplayGuard());
  const callIdRef = useRef<string | null>(null);
  const peerUserIdRef = useRef<string | null>(null);
  const sigSeqRef = useRef(0);
  const lastRemoteSeqRef = useRef<Record<string, number>>({});
  const screenSenderRef = useRef<RTCRtpSender | null>(null);
  const screenStreamRef = useRef<MediaStream | null>(null);
  const screenOnRef = useRef(false);
  const iceRestartTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const camSenderRef = useRef<RTCRtpSender | null>(null);
  const sessionRef = useRef<SessionData | null>(null);
  const historyLoadsRef = useRef(new Set<string>());
  const incomingCallRef = useRef(incomingCall);
  const pendingIceRef = useRef<Record<string, RTCIceCandidateInit[]>>({});
  const clientSettingsRef = useRef(clientSettings);
  const feedRef = useRef<HTMLDivElement | null>(null);
  const feedContentRef = useRef<HTMLDivElement | null>(null);
  const virtualizedMessageListRef =
    useRef<VirtualizedMessageListHandle | null>(null);
  const composerRef = useRef<ChatComposerHandle | null>(null);
  const isAtBottomRef = useRef(true);
  const messagesEndRef = useRef<HTMLDivElement | null>(null);
  const msgRefs = useRef<Record<string, HTMLDivElement | null>>({});
  const bcRef = useRef<BroadcastChannel | null>(null);
  const startDragResize = useDragResize();

  useEffect(() => {
    if (!hasAnyTypingEntries(typingState)) return;
    const id = setInterval(() => {
      const now = Date.now();
      setTypingNowMs(now);
      setTypingState((prev) => pruneExpiredTyping(prev, now));
    }, 1000);
    return () => clearInterval(id);
  }, [typingState]);

  useEffect(() => {
    sessionRef.current = session;
    const android = getAndroidBridge();
    if (session?.token) {
      android?.setSession?.(session.token, session.userId, window.location.origin);
    } else {
      android?.clearSession?.();
    }
  }, [session]);

  const needInitialScrollRef = useRef(true);

  useEffect(() => {
    activeChannelRef.current = activeChannelId;
    needInitialScrollRef.current = true;
    // Fetch active shared media state for late joiners
    const tok = sessionRef.current?.token;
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
  }, [activeChannelId]);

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

  // Keep feed pinned to bottom when images/GIFs finish loading & resizing while user is at bottom
  useEffect(() => {
    const content = feedContentRef.current;
    if (!content || typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(() => {
      if (isAtBottomRef.current && feedRef.current) {
        feedRef.current.scrollTop = feedRef.current.scrollHeight;
      }
    });
    ro.observe(content);
    return () => {
      ro.disconnect();
    };
  }, [session, activeChannelId]);

  useEffect(() => {
    if (!session) {
      needInitialScrollRef.current = true;
      return;
    }
    if (needInitialScrollRef.current && !initialLoading && feedRef.current) {
      const scrollDown = () => {
        if (!feedRef.current) return;
        feedRef.current.scrollTop = feedRef.current.scrollHeight;
        isAtBottomRef.current = true;
        setIsAtBottom(true);
        setUnreadBelow(0);
      };
      scrollDown();
      requestAnimationFrame(scrollDown);
      setTimeout(scrollDown, 80);
      needInitialScrollRef.current = false;
    }
  }, [session, activeChannelId, initialLoading, messages.length]);

  useEffect(() => {
    incomingCallRef.current = incomingCall;
  }, [incomingCall]);

  useEffect(() => {
    callStatusRef.current = callStatus;
    const android = getAndroidBridge() as (ReturnType<typeof getAndroidBridge> & { setCallActive?: (active: boolean) => void }) | null;
    android?.setCallActive?.(callStatus === "connected");
  }, [callStatus]);

  useEffect(() => {
    callConnectedAtRef.current = callConnectedAt;
  }, [callConnectedAt]);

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

  // ESC closes fullscreen stream
  useEffect(() => {
    if (!fullscreenStream) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") setFullscreenStream(null);
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [fullscreenStream]);

  useEffect(() => {
    clientSettingsRef.current = clientSettings;
    getAndroidBridge()?.setCallNotifyMode?.(clientSettings.callNotifyMode || "always");
  }, [clientSettings]);

  useEffect(() => {
    if (!showStreamSettings) return;
    const mediaDevices = navigator.mediaDevices;
    if (!mediaDevices?.enumerateDevices) {
      setCallDeviceError("Браузер не поддерживает список медиоустройств.");
      setCallInputDevices([]);
      return;
    }

    let active = true;
    const refreshDevices = async () => {
      try {
        const devices = await mediaDevices.enumerateDevices();
        if (active) {
          setCallInputDevices(devices.filter((device) =>
            device.kind === "audioinput" || device.kind === "videoinput",
          ));
          setCallDeviceError(null);
        }
      } catch {
        if (active) setCallDeviceError("Не удалось прочитать список устройств. Проверьте разрешения браузера.");
      }
    };

    void refreshDevices();
    mediaDevices.addEventListener("devicechange", refreshDevices);
    return () => {
      active = false;
      mediaDevices.removeEventListener("devicechange", refreshDevices);
    };
  }, [showStreamSettings]);

  useEffect(() => {
    screenStreamRef.current = screenStream;
  }, [screenStream]);

  useEffect(() => {
    screenOnRef.current = screenOn;
  }, [screenOn]);

  // Android background call signal delivery bridge
  const acceptCallRef = useRef<(video: boolean) => Promise<void>>(async () => {});
  const rejectCallRef = useRef<() => void>(() => {});
  // Android FCM token registration & clean background/foreground WS lifecycle
  useEffect(() => {
    const w = window as unknown as {
      __hcOnAppBackground?: () => void;
      __hcOnAppForeground?: () => void;
    };
    w.__hcOnAppBackground = () => {
      soundManager.stopRingtone();
      if (incomingCallRef.current && callStatusRef.current === "ringing") {
        setIncomingCall(null);
        setCallStatus("idle");
      }
      // Close WS when app is backgrounded (unless in an active connected call) so server sends FCM pushes
      if (callStatusRef.current !== "connected" && wsRef.current) {
        try {
          wsRef.current.close();
        } catch {}
      }
    };
    w.__hcOnAppForeground = () => {
      // WS auto-reconnect loop will reconnect if closed
    };
  }, []);

  useEffect(() => {
    if (!wsConnected || !session) return;
    const registerFcm = async () => {
      const tok = getAndroidBridge()?.getFcmToken?.();
      if (!tok) return false;
      try {
        const res = await fetch("/api/push/register", {
          method: "POST",
          headers: {
            "Content-Type": "application/json",
            Authorization: `Bearer ${session.token}`,
          },
          body: JSON.stringify({ fcm_token: tok, platform: "android" }),
        });
        return res.ok;
      } catch {
        return false;
      }
    };
    registerFcm().then((ok) => {
      if (!ok) {
        setTimeout(() => {
          registerFcm().catch(() => {});
        }, 2500);
      }
    });
  }, [wsConnected, session]);

  // Auto-stop ringtone if incoming call is not answered within 35s
  useEffect(() => {
    if (!incomingCall) return;
    const timer = setTimeout(() => {
      soundManager.stopRingtone();
    }, 35000);
    return () => clearTimeout(timer);
  }, [incomingCall]);

  // Dynamic document.title & +N favicon badge
  useEffect(() => {
    const totalUnread = unreadBelow + Object.values(unreadByChannel).reduce((a, b) => a + b, 0);
    document.title = totalUnread > 0 ? `(${totalUnread}) HyperCord` : "HyperCord";
    try {
      const link = (document.querySelector("link[rel~='icon']") as HTMLLinkElement) || document.createElement("link");
      link.rel = "icon";
      if (totalUnread <= 0) {
        link.href = "/favicon.svg";
      } else {
        const c = document.createElement("canvas");
        c.width = 64;
        c.height = 64;
        const ctx = c.getContext("2d");
        if (ctx) {
          ctx.fillStyle = "#5865F2";
          ctx.beginPath();
          ctx.roundRect(0, 0, 64, 64, 16);
          ctx.fill();
          ctx.fillStyle = "#ffffff";
          ctx.font = "bold 36px sans-serif";
          ctx.textAlign = "center";
          ctx.textBaseline = "middle";
          ctx.fillText("H", 28, 34);
          ctx.fillStyle = "#ef4444";
          ctx.beginPath();
          ctx.arc(48, 16, 15, 0, Math.PI * 2);
          ctx.fill();
          ctx.fillStyle = "#ffffff";
          ctx.font = "bold 18px sans-serif";
          ctx.fillText(totalUnread > 9 ? "9+" : `+${totalUnread}`, 48, 17);
          link.href = c.toDataURL("image/png");
        }
      }
      if (!link.parentElement) document.head.appendChild(link);
    } catch {}
  }, [unreadBelow, unreadByChannel]);

  // Client focus & 5-minute auto-idle presence
  useEffect(() => {
    myPresenceStatusRef.current = myPresenceStatus;
  }, [myPresenceStatus]);

  const sendChannelRead = useCallback((channelId: string, upToSeq: number) => {
    if (!channelId || upToSeq <= 0) return;
    if ((lastSentReadSeqRef.current[channelId] || 0) >= upToSeq) return;
    const ws = wsRef.current;
    if (!ws || ws.readyState !== WebSocket.OPEN) return;
    lastSentReadSeqRef.current[channelId] = upToSeq;
    try {
      ws.send(
        JSON.stringify({
          t: "msg.read",
          ts: Math.floor(Date.now() / 1000),
          payload: { channel_id: channelId, up_to_seq: upToSeq },
        })
      );
    } catch {}
  }, []);

  useEffect(() => {
    if (!wsConnected || document.hidden) return;
    const chId = activeChannelId;
    let maxSeq = 0;
    for (const m of messages) {
      if (m.channel_id === chId && m.seq > maxSeq) maxSeq = m.seq;
    }
    if (maxSeq > 0) sendChannelRead(chId, maxSeq);
  }, [messages, activeChannelId, wsConnected, sendChannelRead]);

  useEffect(() => {
    if (!wsConnected) return;
    const sendFocus = () => {
      const visible = !document.hidden;
      const active = visible && document.hasFocus();
      sendWsEvent(wsRef.current, "client.focus", { active: visible });
      if ((visible || active) && activeChannelRef.current) {
        const chId = activeChannelRef.current;
        let maxSeq = 0;
        for (const m of messagesRef.current) {
          if (m.channel_id === chId && m.seq > maxSeq) maxSeq = m.seq;
        }
        if (maxSeq > 0) sendChannelRead(chId, maxSeq);
      }
    };
    sendFocus();
    window.addEventListener("focus", sendFocus);
    window.addEventListener("blur", sendFocus);
    document.addEventListener("visibilitychange", sendFocus);

    let idleTimer: ReturnType<typeof setTimeout> | null = null;
    const resetIdle = () => {
      if (myPresenceStatusRef.current === "idle") {
        setMyPresenceStatus("online");
        sendWsEvent(wsRef.current, "presence.status", { status: "online" });
      }
      if (idleTimer) clearTimeout(idleTimer);
      idleTimer = setTimeout(() => {
        if (myPresenceStatusRef.current === "online") {
          setMyPresenceStatus("idle");
          sendWsEvent(wsRef.current, "presence.status", { status: "idle" });
        }
      }, 5 * 60 * 1000);
    };
    resetIdle();
    window.addEventListener("mousemove", resetIdle);
    window.addEventListener("keydown", resetIdle);
    window.addEventListener("touchstart", resetIdle);

    return () => {
      window.removeEventListener("focus", sendFocus);
      window.removeEventListener("blur", sendFocus);
      document.removeEventListener("visibilitychange", sendFocus);
      window.removeEventListener("mousemove", resetIdle);
      window.removeEventListener("keydown", resetIdle);
      window.removeEventListener("touchstart", resetIdle);
      if (idleTimer) clearTimeout(idleTimer);
    };
  }, [wsConnected]);

  // Keep chat scrolled to bottom when mobile virtual keyboard opens
  useEffect(() => {
    const vv = typeof window !== "undefined" ? window.visualViewport : null;
    if (!vv) return;
    const onResize = () => {
      if (isAtBottomRef.current && feedRef.current) {
        feedRef.current.scrollTop = feedRef.current.scrollHeight;
      }
    };
    vv.addEventListener("resize", onResize);
    return () => vv.removeEventListener("resize", onResize);
  }, []);

  // Expose live WebRTC RTP stats for diagnostics & E2E verification
  useEffect(() => {
    const w = window as unknown as { __hcGetCallStats?: () => Promise<Record<string, unknown> | null> };
    w.__hcGetCallStats = async () => {
      const pc = pcRef.current;
      if (!pc) return null;
      const stats = await pc.getStats();
      const outAudio: Record<string, unknown>[] = [];
      const inAudio: Record<string, unknown>[] = [];
      const outVideo: Record<string, unknown>[] = [];
      const inVideo: Record<string, unknown>[] = [];
      stats.forEach((rep) => {
        if (rep.type === "outbound-rtp" && rep.kind === "audio") {
          outAudio.push({ packetsSent: rep.packetsSent, bytesSent: rep.bytesSent });
        } else if (rep.type === "inbound-rtp" && rep.kind === "audio") {
          inAudio.push({ packetsReceived: rep.packetsReceived, bytesReceived: rep.bytesReceived, audioLevel: rep.audioLevel });
        } else if (rep.type === "outbound-rtp" && rep.kind === "video") {
          outVideo.push({ packetsSent: rep.packetsSent, bytesSent: rep.bytesSent });
        } else if (rep.type === "inbound-rtp" && rep.kind === "video") {
          inVideo.push({ packetsReceived: rep.packetsReceived, bytesReceived: rep.bytesReceived });
        }
      });
      return {
        iceConnectionState: pc.iceConnectionState,
        connectionState: pc.connectionState,
        signalingState: pc.signalingState,
        outAudio,
        inAudio,
        outVideo,
        inVideo,
      };
    };
    return () => {
      delete w.__hcGetCallStats;
    };
  }, []);

  // Poll status only while visible, with at most one request in flight.
  useEffect(() => {
    if (!session) return;
    let alive = true;
    let timer: ReturnType<typeof setTimeout> | null = null;
    let request: AbortController | null = null;
    let visibilityGeneration = 0;
    const pollHealth = async (signal: AbortSignal) => {
      try {
        const t0 = performance.now();
        const response = await fetch("/healthz", { signal });
        const rtt = Math.max(1, Math.round(performance.now() - t0));
        if (alive && !signal.aborted && response.ok) setPingMs(rtt);
      } catch {
        // The visibility/unmount abort is expected; network failures stay non-fatal.
      }
    };
    const poll = async () => {
      if (!alive || document.hidden || request) return;
      const generation = visibilityGeneration;
      const controller = new AbortController();
      request = controller;
      const t0 = performance.now();
      try {
        try {
          const res = await fetch("/api/status", {
            headers: { Authorization: `Bearer ${session.token}` },
            signal: controller.signal,
          });
          const rtt = Math.max(1, Math.round(performance.now() - t0));
          if (alive && !controller.signal.aborted && res.ok) {
            setPingMs(rtt);
            const metrics = await res.json();
            if (alive && !controller.signal.aborted) setServerMetrics(metrics);
            return;
          }
        } catch {}
        if (!controller.signal.aborted) await pollHealth(controller.signal);
      } finally {
        if (request === controller) request = null;
        if (
          alive &&
          !document.hidden &&
          generation === visibilityGeneration
        ) {
          timer = setTimeout(() => {
            timer = null;
            void poll();
          }, 5000);
        }
      }
    };
    const onVisibilityChange = () => {
      visibilityGeneration += 1;
      if (document.hidden) {
        if (timer) clearTimeout(timer);
        timer = null;
        request?.abort();
        request = null;
      } else {
        if (timer) clearTimeout(timer);
        timer = null;
        void poll();
      }
    };
    if (!document.hidden) void poll();
    document.addEventListener("visibilitychange", onVisibilityChange);
    return () => {
      alive = false;
      if (timer) clearTimeout(timer);
      request?.abort();
      document.removeEventListener("visibilitychange", onVisibilityChange);
    };
  }, [session?.token]);

  // Poll WebRTC stream FPS, bitrate, codec, resolution & RTT every 1s during active call
  useEffect(() => {
    if (callStatus !== "connected") {
      prevRtpRef.current = null;
      setStreamStats({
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
      });
      return;
    }
    const id = setInterval(async () => {
      const pc = pcRef.current;
      if (!pc) return;
      try {
        const stats = await pc.getStats();
        let outFrames = 0;
        let inFrames = 0;
        let outBytes = 0;
        let inBytes = 0;
        let outFpsFallback = 0;
        let inFpsFallback = 0;
        let outRes = "";
        let inRes = "";
        let outCodec = "";
        let inCodec = "";
        let encoder = "";
        let lostTotal = 0;
        let rxTotal = 0;
        let rttMs: number | null = null;
        const scrTrackId = screenStreamRef.current?.getVideoTracks()[0]?.id;

        stats.forEach((rep) => {
          if (rep.type === "inbound-rtp") {
            lostTotal += Math.max(0, Number(rep.packetsLost || 0));
            rxTotal += Math.max(0, Number(rep.packetsReceived || 0));
          }
          if (rep.type === "outbound-rtp" && rep.kind === "video") {
            const mediaSrc = rep.mediaSourceId ? stats.get(rep.mediaSourceId) : null;
            const isScr = !scrTrackId || !mediaSrc || mediaSrc.trackIdentifier === scrTrackId;
            if (isScr) {
              outFrames += Number(rep.framesEncoded || 0);
              outBytes += Number(rep.bytesSent || 0);
              if (typeof rep.framesPerSecond === "number") outFpsFallback = Math.round(rep.framesPerSecond);
              if (rep.frameWidth && rep.frameHeight) outRes = `${rep.frameWidth}x${rep.frameHeight}`;
              if (rep.encoderImplementation) encoder = String(rep.encoderImplementation);
              if (rep.codecId) {
                const c = stats.get(rep.codecId);
                if (c?.mimeType) outCodec = String(c.mimeType).replace("video/", "");
              }
            }
          } else if (rep.type === "inbound-rtp" && rep.kind === "video") {
            inFrames += Number(rep.framesDecoded || 0);
            inBytes += Number(rep.bytesReceived || 0);
            if (typeof rep.framesPerSecond === "number") inFpsFallback = Math.round(rep.framesPerSecond);
            if (rep.frameWidth && rep.frameHeight) inRes = `${rep.frameWidth}x${rep.frameHeight}`;
            if (rep.codecId) {
              const c = stats.get(rep.codecId);
              if (c?.mimeType) inCodec = String(c.mimeType).replace("video/", "");
            }
          } else if (rep.type === "candidate-pair" && rep.state === "succeeded" && typeof rep.currentRoundTripTime === "number") {
            rttMs = Math.round(rep.currentRoundTripTime * 1000);
          }
        });

        const now = performance.now();
        let outFps = outFpsFallback;
        let inFps = inFpsFallback;
        let outBitrateMbps = "0";
        let inBitrateMbps = "0";
        if (prevRtpRef.current) {
          const dt = (now - prevRtpRef.current.ts) / 1000;
          if (dt > 0.2) {
            const dOutF = outFrames - prevRtpRef.current.outFrames;
            const dInF = inFrames - prevRtpRef.current.inFrames;
            const dOutB = outBytes - prevRtpRef.current.outBytes;
            const dInB = inBytes - prevRtpRef.current.inBytes;
            if (dOutF >= 0) outFps = Math.round(dOutF / dt);
            if (dInF >= 0) inFps = Math.round(dInF / dt);
            if (dOutB >= 0) outBitrateMbps = ((dOutB * 8) / dt / 1_000_000).toFixed(1);
            if (dInB >= 0) inBitrateMbps = ((dInB * 8) / dt / 1_000_000).toFixed(1);
          }
        }
        prevRtpRef.current = { ts: now, outFrames, inFrames, outBytes, inBytes };
        const totalPkts = rxTotal + lostTotal;
        setPacketLossPct(totalPkts > 0 ? Math.round((lostTotal / totalPkts) * 1000) / 10 : 0);
        setStreamStats({ outFps, inFps, rttMs, outRes, inRes, outBitrateMbps, inBitrateMbps, outCodec, inCodec, encoder });
      } catch {}
    }, 1000);
    return () => clearInterval(id);
  }, [callStatus]);

  const getTabDeviceId = useCallback(() => {
    let id = sessionStorage.getItem("hc_tab_device_id");
    if (!id) {
      id = safeUUID();
      sessionStorage.setItem("hc_tab_device_id", id);
    }
    return id;
  }, []);

  useEffect(() => {
    try {
      const savedCh = localStorage.getItem("hc_last_channel_id");
      if (savedCh) setActiveChannelId(savedCh);
    } catch {}

    try {
      const raw = localStorage.getItem("hc_web_session");
      if (raw) {
        const parsed = JSON.parse(raw) as SessionData;
        if (parsed?.token && parsed?.userId && parsed?.bundle) {
          if (parsed.deviceId) {
            try { sessionStorage.setItem("hc_tab_device_id", parsed.deviceId); } catch {}
          }
          setSession(parsed);
        }
      }
    } catch {}

    const bc = new BroadcastChannel("hypercord_sync");
    bcRef.current = bc;
    bc.onmessage = (ev) => {
      if (ev.data?.type === "logout") {
        const current = sessionRef.current;
        if (current?.token) {
          void fetch("/api/auth/logout", {
            method: "POST",
            headers: { Authorization: `Bearer ${current.token}` },
          }).catch(() => {});
        }
        clearDecryptedImageCache();
        clearSessionClientStorage(localStorage);
        setTypingState({});
        setMessages([]);
        outboxRef.current = [];
        setSession(null);
      } else if (ev.data?.type === "channel") {
        setActiveChannelId(ev.data.channelId);
      }
    };
    return () => bc.close();
  }, []);

  const persistSession = useCallback((s: SessionData | null) => {
    setSession(s);
    if (s) {
      try {
        localStorage.setItem("hc_web_session", JSON.stringify(s));
        if (s.deviceId) sessionStorage.setItem("hc_tab_device_id", s.deviceId);
      } catch {}
    } else {
      clearDecryptedImageCache();
      clearSessionClientStorage(localStorage);
      setTypingState({});
      setMessages([]);
      outboxRef.current = [];
      bcRef.current?.postMessage({ type: "logout" });
    }
  }, [setMessages]);

  useEffect(() => {
    try {
      if (activeChannelId) localStorage.setItem("hc_last_channel_id", activeChannelId);
    } catch {}
  }, [activeChannelId]);

  const currentRoomKey = useMemo(() => {
    if (!session) return null;
    const epochs = Object.keys(session.bundle.room_keys)
      .map(Number)
      .sort((a, b) => b - a);
    if (epochs.length === 0) return null;
    return { epoch: epochs[0], key: b64uDecode(session.bundle.room_keys[String(epochs[0])]) };
  }, [session]);
  const currentRoomKeyRef = useRef(currentRoomKey);
  const p2pReplayGuardEpochRef = useRef<number | null>(currentRoomKey?.epoch ?? null);
  useLayoutEffect(() => {
    currentRoomKeyRef.current = currentRoomKey;
    const previous = p2pRoomKeySnapshotRef.current;
    const next = currentRoomKey
      ? { epoch: currentRoomKey.epoch, key: currentRoomKey.key }
      : null;
    const roomKeyChanged = hasP2PRoomKeyChanged(previous, next);
    const replayEpochChanged =
      next !== null &&
      p2pReplayGuardEpochRef.current !== null &&
      p2pReplayGuardEpochRef.current !== next.epoch;
    if (next !== null && (roomKeyChanged || replayEpochChanged)) {
      p2pReplayGuardRef.current.resetForNewRoomKey();
    }
    if (next !== null) p2pReplayGuardEpochRef.current = next.epoch;
    if (roomKeyChanged) {
      const activeSendId = p2pActiveSendIdRef.current;
      if (activeSendId) {
        p2pCancelledSendIdRef.current = activeSendId;
        const pendingAccept = p2pAcceptResolverRef.current;
        if (pendingAccept?.id === activeSendId) {
          pendingAccept.resolve(false);
          p2pAcceptResolverRef.current = null;
        }
        const pendingComplete = p2pCompleteResolverRef.current;
        if (pendingComplete?.id === activeSendId) {
          pendingComplete.resolve(false);
          p2pCompleteResolverRef.current = null;
        }
        try {
          fileDcRef.current?.send(JSON.stringify({ type: "file.cancel", id: activeSendId }));
        } catch {}
      }
      p2pReceiveAbortRef.current?.();
    }
    previous?.key.fill(0);
    p2pRoomKeySnapshotRef.current = next
      ? { epoch: next.epoch, key: new Uint8Array(next.key) }
      : null;
  }, [currentRoomKey]);
  useEffect(() => () => {
    p2pRoomKeySnapshotRef.current?.key.fill(0);
    p2pRoomKeySnapshotRef.current = null;
  }, []);

  const apiFetch = useCallback(async (path: string, opts: RequestInit = {}, tok?: string) => {
    const token = tok ?? sessionRef.current?.token;
    const headers: Record<string, string> = {
      "Content-Type": "application/json",
      ...(opts.headers as Record<string, string>),
    };
    if (token) headers["Authorization"] = `Bearer ${token}`;
    const res = await fetch(path, { ...opts, headers });
    const data = await res.json().catch(() => ({}));
    if (res.status === 401 && sessionRef.current) {
      persistSession(null);
    }
    if (!res.ok) {
      const error = new Error(data.error || `HTTP ${res.status}`) as Error & { status: number; data: Record<string, unknown> };
      error.status = res.status;
      error.data = data;
      throw error;
    }
    return data;
  }, [persistSession]);

  const syncRoomKeys = useCallback(
    async (sess: SessionData) => {
      const res = await apiFetch("/api/room/keys", {}, sess.token);
      const keys = (res.keys || []) as { epoch: number; encrypted_room_key: string }[];
      let changed = false;
      const nextBundle: UserKeyBundle = {
        ...sess.bundle,
        room_keys: { ...sess.bundle.room_keys },
      };
      for (const k of keys) {
        const ep = String(k.epoch);
        if (!nextBundle.room_keys[ep]) {
          try {
            const rk = unsealRoomKey(k.encrypted_room_key, nextBundle);
            nextBundle.room_keys[ep] = b64uEncode(rk);
            changed = true;
          } catch {}
        }
      }
      if (changed) {
        const updated = { ...sess, bundle: nextBundle };
        persistSession(updated);
        const encB = encryptBundle(nextBundle, b64uDecode(sess.kekB64));
        await apiFetch("/api/users/me/bundle", { method: "PUT", body: JSON.stringify({ enc_key_bundle: encB, bundle_version: sess.bundleVersion || 1 }) }, sess.token);
      }
    },
    [apiFetch, persistSession]
  );

  const refreshMembers = useCallback(async (tok?: string) => {
    const res = await apiFetch("/api/room/members", {}, tok);
    const list = (res.members || []) as Member[];
    setMembers(list);
  }, [apiFetch]);

  const refreshChannels = useCallback(async (tok?: string) => {
    const res = await apiFetch("/api/channels", {}, tok);
    setChannels((res.channels || []) as Channel[]);
  }, [apiFetch]);

  const decodeWireMessage = useCallback(
    (
      raw: Record<string, unknown>,
      bundle: UserKeyBundle,
    ): ChatMessage | null => {
      if (raw.deleted) return null;
      const epoch = Number(raw.key_epoch || 1);
      const rkB64 = bundle.room_keys[String(epoch)];
      let text = `[Зашифровано: эпоха ${epoch}]`;
      let reply_to: string | undefined;
      let file_blob_id: string | undefined;
      let file_name: string | undefined;
      let file_size: number | undefined;
      let file_key: string | undefined;
      let file_encryption_version: number | undefined;
      let file_id: string | undefined;
      let file_chunk_size: number | undefined;
      let file_chunk_count: number | undefined;

      if (rkB64) {
        try {
          const body = decryptMessage(
            b64uDecode(rkB64),
            String(raw.message_id),
            String(raw.sender_device_id),
            epoch,
            String(raw.ciphertext),
            String(raw.nonce),
          );
          text = String(body.text || "");
          if (body.reply_to) reply_to = String(body.reply_to);
          if (body.file_blob_id) file_blob_id = String(body.file_blob_id);
          if (body.file_name) file_name = String(body.file_name);
          if (body.file_size !== undefined && body.file_size !== null) {
            const parsedSize = body.file_size;
            file_size =
              typeof parsedSize === "number" &&
              Number.isSafeInteger(parsedSize) &&
              parsedSize >= 0
                ? parsedSize
                : -1;
          }
          if (body.file_key) file_key = String(body.file_key);
          if (
            body.file_encryption_version !== undefined &&
            body.file_encryption_version !== null
          ) {
            const parsedVersion = body.file_encryption_version;
            file_encryption_version =
              typeof parsedVersion === "number" &&
              Number.isSafeInteger(parsedVersion)
                ? parsedVersion
                : -1;
          }
          if (body.file_id !== undefined && body.file_id !== null) {
            file_id = typeof body.file_id === "string" ? body.file_id : "";
          }
          if (
            body.file_chunk_size !== undefined &&
            body.file_chunk_size !== null
          ) {
            const parsedChunkSize = body.file_chunk_size;
            file_chunk_size =
              typeof parsedChunkSize === "number" &&
              Number.isSafeInteger(parsedChunkSize)
                ? parsedChunkSize
                : -1;
          }
          if (
            body.file_chunk_count !== undefined &&
            body.file_chunk_count !== null
          ) {
            const parsedChunkCount = body.file_chunk_count;
            file_chunk_count =
              typeof parsedChunkCount === "number" &&
              Number.isSafeInteger(parsedChunkCount)
                ? parsedChunkCount
                : -1;
          }
        } catch {
          text = "[Ошибка расшифровки]";
        }
      }

      return {
        seq: Number(raw.seq || 0),
        message_id: String(raw.message_id),
        channel_id: String(raw.channel_id || "general"),
        sender_user_id: String(raw.sender_user_id),
        sender_device_id: String(raw.sender_device_id),
        key_epoch: epoch,
        text,
        reply_to,
        file_blob_id,
        file_name,
        file_size,
        file_key,
        file_encryption_version,
        file_id,
        file_chunk_size,
        file_chunk_count,
        created_at: Number(raw.created_at || 0),
        edited_at: raw.edited_at ? Number(raw.edited_at) : undefined,
        pinned: Boolean(raw.pinned),
        reactions: Array.isArray(raw.reactions)
          ? (raw.reactions as Reaction[])
          : undefined,
        todo_checks: Array.isArray(raw.todo_checks)
          ? (raw.todo_checks as TodoCheck[])
          : undefined,
      };
    },
    [],
  );

  const toggleTodoItem = useCallback(
    (messageId: string, itemIndex: number, done: boolean) => {
      sendWsEvent(wsRef.current, "msg.todo.toggle", {
        message_id: messageId,
        item_idx: itemIndex,
        done,
      });
    },
    [],
  );

  const toggleReaction = useCallback((messageId: string, emoji: string) => {
    sendWsEvent(wsRef.current, "msg.react", { message_id: messageId, emoji });
  }, []);

  const loadChannelMessages = useCallback(
    async (
      channelId: string,
      cursorSeq = 0,
      tok?: string,
      direction: "older" | "newer" = "older",
    ) => {
      const sess = sessionRef.current;
      if (!sess) return;
      const requestDirection = direction === "newer" && cursorSeq > 0 ? "newer" : "older";
      const isPagination = cursorSeq > 0;
      const loadKey = `${channelId}:${requestDirection}`;
      if (historyLoadsRef.current.has(loadKey)) return;
      historyLoadsRef.current.add(loadKey);
      if (isPagination) {
        if (requestDirection === "older") setLoadingOlder(true);
        else setLoadingNewer(true);
      }
      const feed = feedRef.current;
      const scrollAnchor =
        requestDirection === "older" ? captureChatScrollAnchor(feed) : null;
      try {
        const cursorParam = requestDirection === "newer" ? "after_seq" : "before_seq";
        const res = await apiFetch(
          `/api/messages?channel_id=${encodeURIComponent(channelId)}&${cursorParam}=${cursorSeq}&limit=50`,
          {},
          tok
        );
        const arr = (res.messages || []) as Record<string, unknown>[];
        const decoded = arr.map((r) => decodeWireMessage(r, sess.bundle)).filter(Boolean) as ChatMessage[];
        const mode = isPagination ? requestDirection : "latest";
        const existingChannelMessages = messagesRef.current.filter(
          (message) => message.channel_id === channelId,
        );
        const initialCacheDisjoint =
          !isPagination &&
          existingChannelMessages.length > 0 &&
          decoded.length > 0 &&
          !decoded.some((message) =>
            existingChannelMessages.some((existing) => existing.message_id === message.message_id),
          );
        const projectedWindow = mergeChatHistoryWindow(
          messagesRef.current,
          decoded.map((message) => ({ ...message, delivery_status: "sent" as const })),
          channelId,
          mode,
        );
        if (res.read_states && typeof res.read_states === "object") {
          setReadUpToByChannelPeer((prev) => {
            const cur = { ...(prev[channelId] || {}) };
            for (const [uid, seqVal] of Object.entries(res.read_states as Record<string, unknown>)) {
              const sNum = Number(seqVal || 0);
              if (sNum > (cur[uid] || 0)) cur[uid] = sNum;
            }
            return { ...prev, [channelId]: cur };
          });
        }
        setRawMessages((prev) =>
          mergeChatHistoryWindow(
            prev,
            decoded.map((message) => ({ ...message, delivery_status: "sent" as const })),
            channelId,
            mode,
          ).messages,
        );
        if (requestDirection === "older" && isPagination) {
          setHasMoreByChannel((prev) => ({ ...prev, [channelId]: Boolean(res.has_more) }));
          if (projectedWindow.trimmedNewer) {
            setHasNewerByChannel((prev) => ({ ...prev, [channelId]: true }));
          }
          requestAnimationFrame(() => {
            restoreChatScrollAnchor(
              feedRef.current,
              scrollAnchor,
              (messageId) => msgRefs.current[messageId],
            );
          });
        } else if (requestDirection === "newer" && isPagination) {
          setHasNewerByChannel((prev) => ({ ...prev, [channelId]: Boolean(res.has_more) }));
          if (projectedWindow.trimmedOlder) {
            setHasMoreByChannel((prev) => ({ ...prev, [channelId]: true }));
          }
          requestAnimationFrame(() => {
            if (feedRef.current) {
              feedRef.current.scrollTop = feedRef.current.scrollHeight;
              isAtBottomRef.current = true;
              setIsAtBottom(true);
            }
          });
        } else {
          setHasMoreByChannel((prev) => ({
            ...prev,
            [channelId]: Boolean(res.has_more) || projectedWindow.trimmedOlder,
          }));
          setHasNewerByChannel((prev) => ({
            ...prev,
            [channelId]: initialCacheDisjoint,
          }));
          requestAnimationFrame(() => {
            if (feedRef.current) {
              let restored = false;
              try {
                const raw = localStorage.getItem(`hc_scroll_${channelId}`);
                if (raw) {
                  const saved = JSON.parse(raw) as { atBottom?: boolean; scrollTop?: number };
                  if (saved && saved.atBottom === false && typeof saved.scrollTop === "number") {
                    feedRef.current.scrollTop = saved.scrollTop;
                    isAtBottomRef.current = false;
                    setIsAtBottom(false);
                    restored = true;
                  }
                }
              } catch {}
              if (!restored) {
                feedRef.current.scrollTop = feedRef.current.scrollHeight;
                isAtBottomRef.current = true;
                setIsAtBottom(true);
              }
            }
          });
        }
      } finally {
        historyLoadsRef.current.delete(loadKey);
        if (isPagination && requestDirection === "older") setLoadingOlder(false);
        if (isPagination && requestDirection === "newer") setLoadingNewer(false);
        setInitialLoading(false);
      }
    },
    [apiFetch, decodeWireMessage]
  );

  // WebRTC helpers
  const sendEncryptedSignal = useCallback((payload: Record<string, unknown>, explicitCallId?: string, explicitToUserId?: string) => {
    const sess = sessionRef.current;
    const ws = wsRef.current;
    const cid = explicitCallId || callIdRef.current;
    if (!sess || !ws || ws.readyState !== WebSocket.OPEN || !cid) return false;
    const epochs = Object.keys(sess.bundle.room_keys).map(Number).sort((a, b) => b - a);
    if (epochs.length === 0) return false;
    const rk = b64uDecode(sess.bundle.room_keys[String(epochs[0])]);
    sigSeqRef.current += 1;
    const signalPayload = payload.kind === "call.offer" || payload.kind === "call.answer"
      ? {
          ...payload,
          mediaE2EE: mediaE2EEForCallRef.current,
          mediaE2EEVersion: mediaE2EEForCallRef.current ? MEDIA_E2EE_PROTOCOL_VERSION : undefined,
        }
      : payload;
    const { blob, nonce } = encryptSignal(rk, cid, sess.deviceId, sigSeqRef.current, signalPayload);
    const targetUid = explicitToUserId || peerUserIdRef.current;
    ws.send(
      JSON.stringify({
        t: "signal",
        ts: Math.floor(Date.now() / 1000),
        payload: {
          ...(targetUid ? { to_user_id: targetUid } : {}),
          call_id: cid,
          seq: sigSeqRef.current,
          blob,
          nonce,
          ...(payload.kind === "call.hangup" ? { cancel: true } : {}),
        },
      })
    );
    return true;
  }, []);

  const cleanupCall = useCallback((notify: boolean) => {
    callGenRef.current += 1;
    callBusyRef.current = false;
    soundManager.stopRingtone();
    if (notify && callIdRef.current) {
      sendEncryptedSignal({ kind: "call.hangup" });
      if (clientSettingsRef.current.callSounds) soundManager.playCallEnd();
      if (callConnectedAtRef.current && peerUserIdRef.current) {
        const dur = Math.max(1, Math.floor((Date.now() - callConnectedAtRef.current) / 1000));
        const sess = sessionRef.current;
        const ws = wsRef.current;
        if (sess && ws && ws.readyState === WebSocket.OPEN) {
          const epochs = Object.keys(sess.bundle.room_keys).map(Number).sort((a, b) => b - a);
          if (epochs.length > 0) {
            const rk = b64uDecode(sess.bundle.room_keys[String(epochs[0])]);
            const msgId = safeUUID();
            const { ciphertext, nonce } = encryptMessage(rk, msgId, sess.deviceId, epochs[0], {
              text: `📞CALL:::${peerUserIdRef.current}:::${formatDuration(dur)}`,
            });
            ws.send(
              JSON.stringify({
                t: "msg.send",
                ts: Math.floor(Date.now() / 1000),
                payload: { message_id: msgId, channel_id: "general", key_epoch: epochs[0], ciphertext, nonce },
              })
            );
          }
        }
      }
    }
    if (callIdRef.current) {
      delete pendingIceRef.current[callIdRef.current];
    }
    if (iceRestartTimerRef.current) {
      clearTimeout(iceRestartTimerRef.current);
      iceRestartTimerRef.current = null;
    }
    if (p2pAcceptResolverRef.current) {
      p2pAcceptResolverRef.current.resolve(false);
      p2pAcceptResolverRef.current = null;
    }
    if (p2pCompleteResolverRef.current) {
      p2pCompleteResolverRef.current.resolve(false);
      p2pCompleteResolverRef.current = null;
    }
    p2pReceiverDecisionRef.current = null;
    if (p2pActiveSendIdRef.current) p2pCancelledSendIdRef.current = p2pActiveSendIdRef.current;
    try { fileDcRef.current?.close(); } catch {}
    fileDcRef.current = null;
    setP2pPendingOffer(null);
    pcRef.current?.close();
    pcRef.current = null;
    extraPeersRef.current.forEach((p) => {
      try { p.pc.close(); } catch {}
    });
    extraPeersRef.current.clear();
    fileDcRef.current = null;
    setLocalStream((prev) => {
      prev?.getTracks().forEach((t) => t.stop());
      return null;
    });
    screenStreamRef.current?.getTracks().forEach((t) => t.stop());
    screenStreamRef.current = null;
    screenAudioSenderRef.current = null;
    screenOnRef.current = false;
    setScreenStream((prev) => {
      prev?.getTracks().forEach((t) => t.stop());
      return null;
    });
    setRemoteStreams([]);
    setFullscreenStream(null);
    setIncomingCall(null);
    setCamOn(false);
    setScreenOn(false);
    setCallConnectedAt(null);
    setShowStreamSettings(false);
    setFloatingCall(false);
    setMediaE2eeActive(false);
    mediaE2eeKeyReadyRef.current = false;
    mediaE2eeKeyRequestIdRef.current = null;
    mediaE2eeEncodeFrameReadyRef.current = false;
    mediaE2eeDecodeFrameReadyRef.current = false;
    mediaE2EEForCallRef.current = false;
    if (e2eeWorkerRef.current) {
      e2eeWorkerRef.current.onmessage = null;
      e2eeWorkerRef.current.onerror = null;
      e2eeWorkerRef.current.terminate();
      e2eeWorkerRef.current = null;
    }
    e2eeAttachedTargetsRef.current = new WeakSet<object>();
    setP2pStatus(null);
    setIceState("new");
    callIdRef.current = null;
    peerUserIdRef.current = null;
    screenSenderRef.current = null;
    camSenderRef.current = null;
    setCallStatus("idle");
  }, [sendEncryptedSignal]);

  const setupFileDataChannel = useCallback((dc: RTCDataChannel) => {
    dc.binaryType = "arraybuffer";
    let rxMeta: { id: string; name: string; size: number; mime: string; version: 2; keyEpoch: number } | null = null;
    let rxFileKey: Uint8Array | null = null;
    let pendingOfferId: string | null = null;
    let receiveSlotId: string | null = null;
    let receiveAbortCallback: (() => void) | null = null;
    let rxChunks: ArrayBuffer[] = [];
    let rxBytes = 0;
    let rxStartMs = 0;
    let closed = false;
    let pendingOfferTimer: number | null = null;
    let receiveIdleTimer: number | null = null;
    const receiveQueue = new SerialTaskQueue(MAX_P2P_QUEUED_MESSAGES);

    const clearTimers = () => {
      if (pendingOfferTimer !== null) window.clearTimeout(pendingOfferTimer);
      if (receiveIdleTimer !== null) window.clearTimeout(receiveIdleTimer);
      pendingOfferTimer = null;
      receiveIdleTimer = null;
    };

    const resetReceive = () => {
      clearTimers();
      rxMeta = null;
      rxFileKey?.fill(0);
      rxFileKey = null;
      for (const chunk of rxChunks) new Uint8Array(chunk).fill(0);
      rxChunks = [];
      rxBytes = 0;
      pendingOfferId = null;
      if (receiveSlotId !== null) p2pTransferSlotRef.current.release(receiveSlotId);
      receiveSlotId = null;
      p2pReceiverDecisionRef.current = null;
      if (p2pReceiveAbortRef.current === receiveAbortCallback) {
        p2pReceiveAbortRef.current = null;
      }
    };

    const abortReceiveForKeyChange = () => {
      const transferId = rxMeta?.id ?? pendingOfferId;
      if (!transferId) return;
      try { dc.send(JSON.stringify({ type: "file.cancel", id: transferId })); } catch {}
      setP2pPendingOffer(null);
      setP2pStatus("P2P передача отменена: ключ комнаты изменился");
      resetReceive();
    };
    receiveAbortCallback = abortReceiveForKeyChange;

    const armReceiveIdleTimeout = (transferId: string) => {
      if (receiveIdleTimer !== null) window.clearTimeout(receiveIdleTimer);
      receiveIdleTimer = window.setTimeout(() => {
        if (rxMeta?.id !== transferId) return;
        setP2pStatus(`P2P отменён: нет данных от отправителя (${rxMeta.name})`);
        try { dc.send(JSON.stringify({ type: "file.cancel", id: transferId })); } catch {}
        resetReceive();
      }, 120_000);
    };

    dc.onclose = () => {
      closed = true;
      if (p2pActiveSendIdRef.current) p2pCancelledSendIdRef.current = p2pActiveSendIdRef.current;
      if (p2pAcceptResolverRef.current) {
        p2pAcceptResolverRef.current.resolve(false);
        p2pAcceptResolverRef.current = null;
      }
      if (p2pCompleteResolverRef.current) {
        p2pCompleteResolverRef.current.resolve(false);
        p2pCompleteResolverRef.current = null;
      }
      resetReceive();
      setP2pPendingOffer(null);
    };

    dc.onmessage = (ev) => {
      void receiveQueue.enqueue(async () => {
        if (closed) return;
        try {
          if (typeof ev.data === "string") {
            if (ev.data.length > MAX_P2P_CONTROL_MESSAGE_BYTES ||
                !isP2PControlMessageWithinLimits(new TextEncoder().encode(ev.data).byteLength)) {
              throw new Error("P2P control message exceeds the 4 KiB UTF-8 protocol limit.");
            }
            const parsed: unknown = JSON.parse(ev.data);
            if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) {
              throw new Error("P2P control message must be a JSON object.");
            }
            const msg = parsed as Record<string, unknown>;
            const kind = msg.type;
            if (!isKnownP2PControlType(kind)) {
              throw new Error("Unknown P2P control message type.");
            }
            if (kind === "file.meta") {
              const rejectedId = isValidP2PTransferId(msg.id) ? msg.id : "invalid";
              if (!p2pIncomingOfferRateLimiterRef.current.allow(performance.now())) {
                dc.send(JSON.stringify({ type: "file.reject", id: rejectedId }));
                logger.warn("RTC", "P2P incoming-offer rate limit exceeded");
                return;
              }
              const meta = parseP2PFileMetadata(msg);
              const roomKeySnapshot = currentRoomKeyRef.current;
              if (!meta || !roomKeySnapshot?.key || meta.keyEpoch !== roomKeySnapshot.epoch) {
                dc.send(JSON.stringify({ type: "file.reject", id: rejectedId }));
                return;
              }
              if (!p2pTransferSlotRef.current.reserve(meta.id)) {
                dc.send(JSON.stringify({ type: "file.reject", id: meta.id }));
                return;
              }
              if (!p2pReplayGuardRef.current.remember(meta.id)) {
                p2pTransferSlotRef.current.release(meta.id);
                dc.send(JSON.stringify({ type: "file.reject", id: meta.id }));
                if (p2pReplayGuardRef.current.isFull && !p2pReplayGuardRef.current.has(meta.id)) {
                  setP2pStatus("P2P приём заблокирован: исчерпан лимит уникальных transfer ID для текущего ключа комнаты. Обновите ключ комнаты.");
                }
                return;
              }
              pendingOfferId = meta.id;
              receiveSlotId = meta.id;
              p2pReceiveAbortRef.current = receiveAbortCallback;
              setP2pPendingOffer(meta);
              pendingOfferTimer = window.setTimeout(() => {
                if (pendingOfferId !== meta.id) return;
                pendingOfferId = null;
                p2pReceiverDecisionRef.current = null;
                setP2pPendingOffer(null);
                resetReceive();
                try { dc.send(JSON.stringify({ type: "file.reject", id: meta.id })); } catch {}
              }, 30_000);
              p2pReceiverDecisionRef.current = (accepted: boolean) => {
                if (pendingOfferId !== meta.id || closed) return;
                p2pReceiverDecisionRef.current = null;
                if (pendingOfferTimer !== null) window.clearTimeout(pendingOfferTimer);
                pendingOfferTimer = null;
                pendingOfferId = null;
                setP2pPendingOffer(null);
                if (!accepted) {
                  dc.send(JSON.stringify({ type: "file.reject", id: meta.id }));
                  resetReceive();
                  return;
                }
                const acceptedRoomKey = currentRoomKeyRef.current;
                if (!acceptedRoomKey?.key || acceptedRoomKey.epoch !== meta.keyEpoch) {
                  try { dc.send(JSON.stringify({ type: "file.reject", id: meta.id })); } catch {}
                  resetReceive();
                  return;
                }
                try {
                  rxMeta = meta;
                  rxFileKey = deriveSubkey(acceptedRoomKey.key, "hc_p2p01", 4, new TextEncoder().encode(meta.id));
                  rxChunks = [];
                  rxBytes = 0;
                  rxStartMs = performance.now();
                  armReceiveIdleTimeout(meta.id);
                  setP2pStatus(`P2P приём: ${meta.name} (0%)`);
                  dc.send(JSON.stringify({ type: "file.accept", id: meta.id, version: 2 }));
                } catch (error) {
                  setP2pStatus(`P2P ошибка: не удалось начать приём (${(error as Error).message})`);
                  try { dc.send(JSON.stringify({ type: "file.cancel", id: meta.id })); } catch {}
                  resetReceive();
                }
              };
            } else if (kind === "file.accept" || kind === "file.reject") {
              const pending = p2pAcceptResolverRef.current;
              if (pending && msg.id === pending.id) {
                pending.resolve(kind === "file.accept" && msg.version === 2);
                p2pAcceptResolverRef.current = null;
              }
            } else if (kind === "file.complete") {
              const pending = p2pCompleteResolverRef.current;
              if (pending && msg.id === pending.id) {
                pending.resolve(isValidP2PCompletionAck(msg, pending.id, pending.size));
                p2pCompleteResolverRef.current = null;
              }
            } else if (kind === "file.done") {
              if (!rxMeta || msg.id !== rxMeta.id) return;
              if (currentRoomKeyRef.current?.epoch !== rxMeta.keyEpoch) {
                try { dc.send(JSON.stringify({ type: "file.cancel", id: rxMeta.id })); } catch {}
                resetReceive();
                return;
              }
              const completedMeta = rxMeta;
              if (!isP2PTransferComplete(completedMeta.size, rxBytes)) {
                setP2pStatus(`P2P отклонён: размер файла ${completedMeta.name} не совпал с объявленным`);
                try { dc.send(JSON.stringify({ type: "file.cancel", id: completedMeta.id })); } catch {}
                resetReceive();
                return;
              }
              const blob = new Blob(rxChunks, { type: "application/octet-stream" });
              const url = URL.createObjectURL(blob);
              p2pReceivedUrlsRef.current.add(url);
              const elapsed = Math.max(0.05, (performance.now() - rxStartMs) / 1000);
              const speedStr = `${formatBytes(Math.round(completedMeta.size / elapsed))}/с`;
              setP2pReceivedFiles((existing) => retainP2PReceivedFiles(existing, {
                id: completedMeta.id,
                name: completedMeta.name,
                size: completedMeta.size,
                url,
              }));
              setP2pStatus(`P2P получен: ${completedMeta.name} (${formatBytes(completedMeta.size)} • ${speedStr})`);
              try {
                dc.send(JSON.stringify({ type: "file.complete", id: completedMeta.id, ok: true, size: completedMeta.size }));
              } catch {
                setP2pStatus(`Файл ${completedMeta.name} получен, но подтверждение отправителю не доставлено`);
              }
              resetReceive();
            } else if (kind === "file.cancel") {
              if (p2pActiveSendIdRef.current === msg.id) {
                p2pCancelledSendIdRef.current = p2pActiveSendIdRef.current;
                const pendingAccept = p2pAcceptResolverRef.current;
                if (pendingAccept && pendingAccept.id === msg.id) {
                  pendingAccept.resolve(false);
                  p2pAcceptResolverRef.current = null;
                }
              }
              const pending = p2pCompleteResolverRef.current;
              if (pending && msg.id === pending.id) {
                pending.resolve(false);
                p2pCompleteResolverRef.current = null;
              }
              if ((rxMeta && msg.id === rxMeta.id) || pendingOfferId === msg.id) {
                setP2pStatus("P2P передача отменена");
                setP2pPendingOffer(null);
                resetReceive();
              }
            } else {
              throw new Error("Unsupported P2P control message type.");
            }
          } else if (ev.data instanceof ArrayBuffer) {
            const packet = new Uint8Array(ev.data);
            if (packet.byteLength < P2P_ENCRYPTED_CHUNK_OVERHEAD + 1 ||
                packet.byteLength > P2P_ENCRYPTED_CHUNK_OVERHEAD + MAX_P2P_CHUNK_BYTES ||
                !rxMeta || !rxFileKey || currentRoomKeyRef.current?.epoch !== rxMeta.keyEpoch) {
              throw new Error("Unexpected or oversized P2P binary message.");
            }
            let plain: Uint8Array;
            try {
              plain = decodeP2PChunk(rxFileKey, rxMeta.id, packet, rxBytes, rxMeta.size);
            } catch {
              setP2pStatus("P2P отклонён: нарушен порядок блоков или проверка целостности");
              try { dc.send(JSON.stringify({ type: "file.cancel", id: rxMeta.id })); } catch {}
              resetReceive();
              try { dc.close(); } catch {}
              return;
            }
            if (closed) {
              plain.fill(0);
              return;
            }
            const storedChunk = new Uint8Array(plain.byteLength);
            storedChunk.set(plain);
            plain.fill(0);
            rxChunks.push(storedChunk.buffer);
            rxBytes += storedChunk.byteLength;
            armReceiveIdleTimeout(rxMeta.id);
            const elapsed = Math.max(0.05, (performance.now() - rxStartMs) / 1000);
            const speedStr = `${formatBytes(Math.round(rxBytes / elapsed))}/с`;
            const pct = rxMeta.size > 0 ? Math.min(100, Math.round((rxBytes / rxMeta.size) * 100)) : 100;
            setP2pStatus(`P2P приём: ${rxMeta.name} (${pct}% • ${speedStr})`);
          } else {
            throw new Error("Unsupported P2P DataChannel message payload.");
          }
        } catch (error) {
          logger.warn("RTC", "Rejected malformed P2P data-channel message", (error as Error).message);
          setP2pStatus("P2P отклонён: некорректное сообщение");
          const failedTransferId = rxMeta?.id ?? pendingOfferId;
          if (failedTransferId) {
            try { dc.send(JSON.stringify({ type: "file.cancel", id: failedTransferId })); } catch {}
          }
          setP2pPendingOffer(null);
          resetReceive();
          try { dc.close(); } catch {}
        }
      }).catch((error) => {
        logger.warn("RTC", "P2P receive queue rejected a message", (error as Error).message);
        resetReceive();
        try { dc.close(); } catch {}
      });
    };
  }, []);

  const sendP2PFile = useCallback(async (file: File) => {
    const dc = fileDcRef.current;
    if (!dc || dc.readyState !== "open") {
      setCallError("P2P канал данных ещё не открыт. Дождитесь соединения звонка.");
      return;
    }
    const roomKeySnapshot = currentRoomKeyRef.current;
    if (!roomKeySnapshot?.key) {
      setCallError("Нет действующего ключа комнаты для шифрования файла.");
      return;
    }
    const transferKeyEpoch = roomKeySnapshot.epoch;
    if (!Number.isSafeInteger(file.size) || file.size < 0 || file.size > 256 * 1024 * 1024) {
      setCallError("P2P передача ограничена 256 МиБ на файл.");
      return;
    }
    const transferId = safeUUID();
    if (!p2pTransferSlotRef.current.reserve(transferId)) {
      setCallError("Другая P2P передача уже выполняется или ожидает подтверждения.");
      return;
    }
    p2pActiveSendIdRef.current = transferId;
    p2pCancelledSendIdRef.current = null;
    let fileKey: Uint8Array | null = null;
    const throwIfCancelled = () => {
      if (p2pCancelledSendIdRef.current === transferId) {
        throw new Error("The receiver cancelled the P2P transfer.");
      }
      if (currentRoomKeyRef.current?.epoch !== transferKeyEpoch) {
        throw new Error("The room key epoch changed during the P2P transfer.");
      }
    };

    try {
      fileKey = deriveSubkey(roomKeySnapshot.key, "hc_p2p01", 4, new TextEncoder().encode(transferId));
      setP2pStatus(`Ожидание подтверждения от собеседника: ${file.name}...`);
      const acceptPromise = new Promise<boolean>((resolve) => {
        p2pAcceptResolverRef.current = { id: transferId, resolve };
        window.setTimeout(() => {
          if (p2pAcceptResolverRef.current?.id === transferId) {
            p2pAcceptResolverRef.current = null;
            resolve(false);
          }
        }, 30_000);
      });
      dc.send(JSON.stringify({ type: "file.meta", version: 2, key_epoch: transferKeyEpoch, id: transferId, name: file.name, size: file.size, mime: file.type || "application/octet-stream" }));
      const accepted = await acceptPromise;
      if (!accepted) {
        try { dc.send(JSON.stringify({ type: "file.cancel", id: transferId })); } catch {}
        setP2pStatus(`Передача не подтверждена: ${file.name}`);
        return;
      }

      const txStartMs = performance.now();
      let lastBufferedAmount = dc.bufferedAmount;
      let lastDrainProgressAt = performance.now();
      setP2pStatus(`P2P отправка: ${file.name} (0%)`);
      const chunkSize = 48 * 1024;
      for (let offset = 0; offset < file.size; offset += chunkSize) {
        throwIfCancelled();
        if (dc.readyState !== "open") throw new Error("P2P data channel closed during transfer");
        while (dc.bufferedAmount > 256 * 1024) {
          await new Promise((resolve) => window.setTimeout(resolve, 50));
          throwIfCancelled();
          if (dc.readyState !== "open") throw new Error("P2P data channel closed during transfer");
          const currentBufferedAmount = dc.bufferedAmount;
          if (currentBufferedAmount < lastBufferedAmount) {
            lastBufferedAmount = currentBufferedAmount;
            lastDrainProgressAt = performance.now();
          } else if (performance.now() - lastDrainProgressAt > 120_000) {
            throw new Error("P2P transfer stalled: data channel buffer did not drain for 120 seconds");
          }
        }
        const end = Math.min(file.size, offset + chunkSize);
        const plain = new Uint8Array(await file.slice(offset, end).arrayBuffer());
        let packet: Uint8Array;
        try {
          throwIfCancelled();
          packet = encodeP2PChunk(fileKey!, transferId, offset, plain);
        } finally {
          plain.fill(0);
        }
        try {
          dc.send(packet.buffer as ArrayBuffer);
        } finally {
          packet.fill(0);
        }
        const sentBytes = end;
        const elapsed = Math.max(0.05, (performance.now() - txStartMs) / 1000);
        const speedStr = `${formatBytes(Math.round(sentBytes / elapsed))}/с`;
        const pct = Math.min(100, Math.round((sentBytes / Math.max(1, file.size)) * 100));
        setP2pStatus(`P2P отправка: ${file.name} (${pct}% • ${speedStr})`);
      }

      throwIfCancelled();
      const completePromise = new Promise<boolean>((resolve) => {
        p2pCompleteResolverRef.current = { id: transferId, size: file.size, resolve };
        window.setTimeout(() => {
          if (p2pCompleteResolverRef.current?.id === transferId) {
            p2pCompleteResolverRef.current = null;
            resolve(false);
          }
        }, 120_000);
      });
      dc.send(JSON.stringify({ type: "file.done", id: transferId }));
      const completed = await completePromise;
      if (!completed) throw new Error("Получатель не подтвердил завершение передачи за 120 секунд.");
      const totalElapsed = Math.max(0.05, (performance.now() - txStartMs) / 1000);
      setP2pStatus(`P2P доставлен: ${file.name} (${formatBytes(file.size)} • ${formatBytes(Math.round(file.size / totalElapsed))}/с)`);
      window.setTimeout(() => setP2pStatus(null), 4000);
    } catch (error) {
      if (p2pCompleteResolverRef.current?.id === transferId) {
        p2pCompleteResolverRef.current.resolve(false);
        p2pCompleteResolverRef.current = null;
      }
      try { dc.send(JSON.stringify({ type: "file.cancel", id: transferId })); } catch {}
      setP2pStatus(`Ошибка P2P передачи: ${(error as Error).message}`);
    } finally {
      fileKey?.fill(0);
      if (p2pAcceptResolverRef.current?.id === transferId) {
        p2pAcceptResolverRef.current.resolve(false);
        p2pAcceptResolverRef.current = null;
      }
      if (p2pCompleteResolverRef.current?.id === transferId) {
        p2pCompleteResolverRef.current.resolve(false);
        p2pCompleteResolverRef.current = null;
      }
      if (p2pActiveSendIdRef.current === transferId) p2pActiveSendIdRef.current = null;
      p2pTransferSlotRef.current.release(transferId);
      if (p2pCancelledSendIdRef.current === transferId) p2pCancelledSendIdRef.current = null;
    }
  }, []);

  const flushPendingIce = useCallback(async (pc: RTCPeerConnection, cid: string) => {
    const list = pendingIceRef.current[cid];
    if (!list || list.length === 0) return;
    delete pendingIceRef.current[cid];
    for (const cand of list) {
      try {
        await pc.addIceCandidate(cand);
      } catch {}
    }
  }, []);

  const getE2eeWorker = useCallback(() => {
    if (!mediaE2EEForCallRef.current) return null;
    if (typeof window === "undefined") {
      throw new Error("Дополнительное шифрование медиапотока недоступно вне браузера.");
    }
    const rk = currentRoomKey?.key;
    if (!rk || rk.byteLength !== 32) {
      throw new Error("Нет действующего ключа комнаты для шифрования медиапотока.");
    }

    if (!e2eeWorkerRef.current) {
      const worker = new Worker("/e2ee-worker.js");
      worker.onmessage = (event: MessageEvent) => {
        const message = event.data as {
          kind?: string;
          operation?: string;
          code?: string;
          requestId?: string;
          fatal?: boolean;
        };
        if (message.requestId && message.requestId !== mediaE2eeKeyRequestIdRef.current) return;
        if (message.kind === "keyReady") {
          if (message.requestId !== mediaE2eeKeyRequestIdRef.current) return;
          mediaE2eeKeyReadyRef.current = true;
          setMediaE2eeActive(mediaE2eeEncodeFrameReadyRef.current && mediaE2eeDecodeFrameReadyRef.current);
          return;
        }
        if (message.kind === "firstFrameTransformed") {
          if (message.operation === "encode") mediaE2eeEncodeFrameReadyRef.current = true;
          if (message.operation === "decode") mediaE2eeDecodeFrameReadyRef.current = true;
          if (mediaE2eeKeyReadyRef.current && mediaE2eeEncodeFrameReadyRef.current && mediaE2eeDecodeFrameReadyRef.current) {
            setMediaE2eeActive(true);
          }
          return;
        }
        if (message.kind !== "transformError") return;

        logger.warn("RTC", "Media E2EE transform rejected a frame", {
          operation: message.operation,
          code: message.code,
          fatal: message.fatal === true,
        });
        if (!message.fatal && (
          message.code === "media_key_not_ready" ||
          message.code === "media_decrypt_failed" ||
          message.code === "invalid_media_frame"
        )) {
          return;
        }

        mediaE2eeKeyReadyRef.current = false;
        mediaE2eeEncodeFrameReadyRef.current = false;
        mediaE2eeDecodeFrameReadyRef.current = false;
        setMediaE2eeActive(false);
        setCallError("Дополнительное шифрование медиапотока остановлено. Звонок завершён, чтобы не передавать кадры без защиты.");
        cleanupCall(true);
      };
      worker.onerror = () => {
        mediaE2eeKeyReadyRef.current = false;
        mediaE2eeEncodeFrameReadyRef.current = false;
        mediaE2eeDecodeFrameReadyRef.current = false;
        setMediaE2eeActive(false);
        setCallError("Ошибка рабочего процесса шифрования медиапотока. Звонок завершён.");
        cleanupCall(true);
      };
      e2eeWorkerRef.current = worker;
    }

    const worker = e2eeWorkerRef.current;
    const requestId = safeUUID();
    mediaE2eeKeyRequestIdRef.current = requestId;
    mediaE2eeKeyReadyRef.current = false;
    setMediaE2eeActive(false);
    const mediaKey = deriveSubkey(rk, "hc_media_e2ee", MEDIA_E2EE_PROTOCOL_VERSION);
    const keyBytes = Array.from(mediaKey);
    mediaKey.fill(0);
    worker.postMessage({ kind: "setKey", keyBytes, requestId });
    keyBytes.fill(0);
    return worker;
  }, [cleanupCall, currentRoomKey]);

  const attachMediaE2EE = useCallback(
    (target: RTCRtpSender | RTCRtpReceiver, operation: "encode" | "decode") => {
      if (!mediaE2EEForCallRef.current) return;
      if (e2eeAttachedTargetsRef.current.has(target)) return;

      try {
        const w = getE2eeWorker();
        if (!w) throw new Error("Не удалось создать рабочий процесс шифрования медиапотока.");
        const anyTarget = target as unknown as {
          transform?: unknown;
          createEncodedStreams?: () => { readable: ReadableStream; writable: WritableStream };
        };
        if (typeof (window as unknown as { RTCRtpScriptTransform?: unknown }).RTCRtpScriptTransform === "function") {
          const Tr = (window as unknown as { RTCRtpScriptTransform: new (w: Worker, opts: unknown) => unknown }).RTCRtpScriptTransform;
          anyTarget.transform = new Tr(w, { operation });
        } else if (typeof anyTarget.createEncodedStreams === "function") {
          const { readable, writable } = anyTarget.createEncodedStreams();
          w.postMessage({ operation, readable, writable }, [readable, writable] as unknown as Transferable[]);
        } else {
          throw new Error("Браузер не поддерживает обязательный WebRTC Encoded Transform API. Обновите браузер.");
        }

        e2eeAttachedTargetsRef.current.add(target);
      } catch (error) {
        const message = (error as Error).message || "Не удалось включить шифрование медиапотока.";
        logger.warn("RTC", "Media E2EE attachment failed closed", message);
        setMediaE2eeActive(false);
        setCallError(message);
        cleanupCall(true);
        throw error;
      }
    },
    [cleanupCall, getE2eeWorker]
  );

  // Keep active transforms synchronized with room-key rotation. The worker
  // preserves its nonce counter for the same key and creates a fresh sender
  // nonce prefix when the key epoch changes.
  useEffect(() => {
    const worker = e2eeWorkerRef.current;
    if (!worker || !mediaE2EEForCallRef.current || !currentRoomKey?.key) return;
    mediaE2eeKeyReadyRef.current = false;
    mediaE2eeEncodeFrameReadyRef.current = false;
    mediaE2eeDecodeFrameReadyRef.current = false;
    setMediaE2eeActive(false);
    const requestId = safeUUID();
    mediaE2eeKeyRequestIdRef.current = requestId;
    const mediaKey = deriveSubkey(currentRoomKey.key, "hc_media_e2ee", MEDIA_E2EE_PROTOCOL_VERSION);
    const keyBytes = Array.from(mediaKey);
    mediaKey.fill(0);
    worker.postMessage({ kind: "setKey", keyBytes, requestId });
    keyBytes.fill(0);
  }, [currentRoomKey]);

  // Do not claim that custom media E2EE is active merely because a key was
  // installed or a transform object was assigned. Both directions must
  // successfully process at least one authenticated frame within 30 seconds.
  useEffect(() => {
    if (callStatus !== "connected" || !mediaE2EEForCallRef.current) return;
    const timer = window.setTimeout(() => {
      if (!mediaE2eeKeyReadyRef.current ||
          !mediaE2eeEncodeFrameReadyRef.current ||
          !mediaE2eeDecodeFrameReadyRef.current) {
        setMediaE2eeActive(false);
        setCallError("Не удалось подтвердить шифрование медиапотока в обоих направлениях за 30 секунд. Звонок завершён без перехода на незашифрованные кадры.");
        cleanupCall(true);
      }
    }, 30_000);
    return () => window.clearTimeout(timer);
  }, [callStatus, currentRoomKey, cleanupCall]);

  const applyMediaE2EEVideoCodecPreferences = useCallback((transceiver: RTCRtpTransceiver) => {
    if (!mediaE2EEForCallRef.current) return;
    if (typeof transceiver.setCodecPreferences !== "function" ||
        typeof RTCRtpSender.getCapabilities !== "function") {
      throw new Error("Дополнительное E2EE требует поддержки setCodecPreferences и кодека VP8.");
    }
    const codecs = RTCRtpSender.getCapabilities("video")?.codecs;
    const preferences = getMediaE2EEVideoCodecPreferences(codecs);
    if (!preferences.some((codec) => codec.mimeType.toLowerCase() === "video/vp8")) {
      throw new Error("Браузер не поддерживает VP8, необходимый для дополнительного E2EE. Отключите дополнительное шифрование или обновите браузер.");
    }
    transceiver.setCodecPreferences(preferences);
  }, []);

  const applyE2EEPreferencesToVideoTransceivers = useCallback((pc: RTCPeerConnection) => {
    if (!mediaE2EEForCallRef.current) return;
    for (const transceiver of pc.getTransceivers()) {
      if (transceiver.receiver.track.kind === "video") {
        applyMediaE2EEVideoCodecPreferences(transceiver);
      }
    }
  }, [applyMediaE2EEVideoCodecPreferences]);

  const applySenderPreferences = useCallback(
    async (pc: RTCPeerConnection, sender: RTCRtpSender, kind: "audio" | "video", isScreen: boolean) => {
      const cs = clientSettingsRef.current;
      const maxBitrate = kind === "video"
        ? (isScreen
            ? getScreenMaxBitrateBps(cs.screenBitrateKbps)
            : getCameraMaxBitrate(cs.cameraResolution, Number(cs.cameraFps) || 60))
        : (isScreen ? 192_000 : getAudioMaxBitrateBps(cs.audioBitrateKbps));
      const maxFramerate = kind === "video"
        ? normalizeVideoFrameRate(Number(isScreen ? cs.screenFps : cs.cameraFps))
        : undefined;

      if (kind === "video") {
        try {
          const transceiver = pc.getTransceivers().find((item) => item.sender === sender);
          const canSetCodecPreferences = !!transceiver && typeof transceiver.setCodecPreferences === "function" &&
            typeof RTCRtpSender.getCapabilities === "function";
          if (mediaE2EEForCallRef.current) {
            if (!transceiver) throw new Error("Не найден видеотрансивер для дополнительного E2EE.");
            applyMediaE2EEVideoCodecPreferences(transceiver);
            logger.info("RTC", "Media E2EE v4 locked video codec to VP8 with repair codecs");
          } else if (canSetCodecPreferences) {
            const capabilities = RTCRtpSender.getCapabilities("video");
            if (capabilities?.codecs?.length) {
              const preference = cs.videoCodec === "auto"
                ? ["AV1", "H264", "VP9", "VP8"]
                : [cs.videoCodec, "AV1", "H264", "VP9", "VP8"];
              const sorted = [...capabilities.codecs].sort((a, b) => {
                const aIndex = preference.findIndex((codec) => a.mimeType.toLowerCase().includes(codec.toLowerCase()));
                const bIndex = preference.findIndex((codec) => b.mimeType.toLowerCase().includes(codec.toLowerCase()));
                return (aIndex === -1 ? 99 : aIndex) - (bIndex === -1 ? 99 : bIndex);
              });
              transceiver!.setCodecPreferences(sorted);
              logger.debug("RTC", `Video codec preferences applied (${cs.videoCodec})`, { top: sorted[0]?.mimeType });
            }
          }
        } catch (error) {
          logger.debug("RTC", "Video codec preference was not applied", (error as Error).message);
          if (mediaE2EEForCallRef.current) {
            setCallError((error as Error).message || "Не удалось согласовать VP8 для дополнительного E2EE.");
            cleanupCall(true);
            return;
          }
        }
        try {
          if (sender.track && "contentHint" in sender.track) {
            sender.track.contentHint = cs.hardwareAcceleration
              ? (cs.degradationPreference === "maintain-resolution" ? "detail" : "motion")
              : "";
          }
        } catch (error) {
          logger.debug("MEDIA", "Video contentHint was not applied", (error as Error).message);
        }
      }

      const params = sender.getParameters();
      if (!params.encodings || params.encodings.length === 0) params.encodings = [{}];
      params.encodings[0].maxBitrate = maxBitrate;
      if (maxFramerate !== undefined) {
        params.encodings[0].maxFramerate = maxFramerate;
        params.encodings[0].scaleResolutionDownBy = 1.0;
        params.encodings[0].priority = cs.experimentalStreamBoost ? "high" : "medium";
        params.encodings[0].networkPriority = cs.experimentalStreamBoost ? "high" : "medium";
        params.degradationPreference = cs.degradationPreference;
      }

      try {
        await sender.setParameters(params);
        logger.verbose("RTC", `${kind} sender parameters updated`, params.encodings[0]);
      } catch (primaryError) {
        // Some engines reject optional priority/degradation fields as a group.
        // Retry with the interoperable bitrate-only subset instead of silently
        // losing the bitrate ceiling as well.
        try {
          const fallback = sender.getParameters();
          if (!fallback.encodings || fallback.encodings.length === 0) fallback.encodings = [{}];
          fallback.encodings[0].maxBitrate = maxBitrate;
          await sender.setParameters(fallback);
          logger.warn("RTC", `${kind} sender used bitrate-only fallback`, (primaryError as Error).message);
        } catch (fallbackError) {
          logger.warn("RTC", `${kind} sender bitrate could not be applied`, {
            primary: (primaryError as Error).message,
            fallback: (fallbackError as Error).message,
          });
        }
      }
    },
    [applyMediaE2EEVideoCodecPreferences, cleanupCall]
  );

  const applyLiveCallSettings = useCallback(
    async (prev: ClientSettings, next: ClientSettings) => {
      // Keep imperative RTC callbacks in sync before applying sender parameters.
      clientSettingsRef.current = next;
      const pc = pcRef.current;
      if (!pc) return;
      const needsRestart: string[] = [];
      if (prev.videoCodec !== next.videoCodec) needsRestart.push("видеокодек");
      if (prev.audioInputId !== next.audioInputId) needsRestart.push("микрофон");
      if (prev.videoInputId !== next.videoInputId) needsRestart.push("камера");
      if (prev.stereoAudio !== next.stereoAudio) needsRestart.push("стерео-режим");
      if (prev.mediaE2EE !== next.mediaE2EE) needsRestart.push("дополнительное шифрование медиапотока");

      for (const s of pc.getSenders()) {
        if (!s.track) continue;
        if (s.track.kind === "audio") {
          await applySenderPreferences(pc, s, "audio", false);
          try {
            await s.track.applyConstraints({
              echoCancellation: next.echoCancellation,
              noiseSuppression: next.noiseSuppression,
              autoGainControl: next.autoGainControl,
            });
          } catch {}
        } else if (s.track.kind === "video") {
          const isScr = s === screenSenderRef.current;
          await applySenderPreferences(pc, s, "video", isScr);
          if (isScr) {
            try {
              await s.track.applyConstraints(
                buildVideoCaptureConstraints(next.screenResolution, Number(next.screenFps) || 60),
              );
            } catch (error) {
              logger.debug("MEDIA", "Screen capture constraints were not fully applied", (error as Error).message);
            }
          } else if (s === camSenderRef.current) {
            try {
              await s.track.applyConstraints(
                buildVideoCaptureConstraints(next.cameraResolution, Number(next.cameraFps) || 60),
              );
            } catch (error) {
              logger.debug("MEDIA", "Camera capture constraints were not fully applied", (error as Error).message);
            }
          }
        }
      }
      if (needsRestart.length > 0) {
        setCallError(`Настройка (${needsRestart.join(", ")}) применится после переподключения звонка или перезапуска устройства.`);
      }
    },
    [applySenderPreferences]
  );

  const acquireLocalMedia = useCallback(async (wantAudio: boolean, wantVideo: boolean): Promise<MediaStream | null> => {
    if (!navigator.mediaDevices?.getUserMedia) {
      setCallError("Браузер не поддерживает getUserMedia (нужен HTTPS или localhost). Режим только прослушивания.");
      logger.warn("MEDIA", "getUserMedia unsupported in current context");
      return null;
    }
    const cs = clientSettingsRef.current;
    const audioConstraint: MediaTrackConstraints | boolean = wantAudio
      ? {
          ...(cs.audioInputId ? { deviceId: { ideal: cs.audioInputId } } : {}),
          echoCancellation: cs.echoCancellation,
          noiseSuppression: cs.noiseSuppression,
          autoGainControl: cs.autoGainControl,
          channelCount: cs.stereoAudio ? 2 : 1,
          sampleRate: 48000,
        }
      : false;
    const requestedFps = normalizeVideoFrameRate(Number(cs.cameraFps));
    const isMobileMedia = /Android|iPhone|iPad|iPod/i.test(navigator.userAgent);
    const makeVideoConstraint = (resolution: ClientSettings["cameraResolution"], fps: number): MediaTrackConstraints => ({
      ...(cs.videoInputId
        ? { deviceId: { ideal: cs.videoInputId } }
        : isMobileMedia
          ? { facingMode: { ideal: "user" } }
          : {}),
      ...buildVideoCaptureConstraints(resolution, fps),
    });
    const logAcquiredMedia = (stream: MediaStream, fallback?: { resolution: ClientSettings["cameraResolution"]; fps: number }) => {
      const videoTrack = stream.getVideoTracks()[0];
      const actual = videoTrack?.getSettings();
      logger.info("MEDIA", "Local media acquired", {
        requested: { audio: wantAudio, video: wantVideo, resolution: cs.cameraResolution, frameRate: requestedFps },
        fallback: fallback ?? null,
        actual: actual ? {
          width: actual.width ?? null,
          height: actual.height ?? null,
          frameRate: actual.frameRate ?? null,
        } : null,
      });
    };

    try {
      const stream = await navigator.mediaDevices.getUserMedia({
        audio: audioConstraint,
        video: wantVideo ? makeVideoConstraint(cs.cameraResolution, requestedFps) : false,
      });
      logAcquiredMedia(stream);
      return stream;
    } catch (primaryError) {
      logger.warn("MEDIA", "Primary getUserMedia profile failed", (primaryError as Error).message);
      const errorName = (primaryError as DOMException)?.name;
      const mayRetryVideo = wantVideo && !["NotAllowedError", "SecurityError", "NotFoundError"].includes(errorName);
      if (mayRetryVideo) {
        const fallbackProfiles = getVideoCaptureFallbackProfiles(cs.cameraResolution, requestedFps);

        for (const profile of fallbackProfiles) {
          try {
            const stream = await navigator.mediaDevices.getUserMedia({
              audio: audioConstraint,
              video: makeVideoConstraint(profile.resolution, profile.fps),
            });
            logger.warn("MEDIA", "Camera started with a lower fallback profile", {
              requested: { resolution: cs.cameraResolution, frameRate: requestedFps },
              fallback: profile,
            });
            logAcquiredMedia(stream, profile);
            return stream;
          } catch (fallbackError) {
            logger.debug("MEDIA", `Camera fallback ${profile.resolution}@${profile.fps} failed`, (fallbackError as Error).message);
          }
        }
      }

      if (wantVideo && wantAudio) {
        try {
          const audioOnly = await navigator.mediaDevices.getUserMedia({ audio: audioConstraint, video: false });
          setCallError("Камера недоступна — подключено только аудио.");
          setCamOn(false);
          logAcquiredMedia(audioOnly);
          return audioOnly;
        } catch (audioError) {
          logger.warn("MEDIA", "Audio-only fallback failed", (audioError as Error).message);
        }
      }
      setCallError("Микрофон/камера недоступны — звонок в режиме прослушивания.");
      setMicOn(false);
      setCamOn(false);
      return null;
    }
  }, []);

  const pruneInactiveRemoteStreams = useCallback((pc: RTCPeerConnection) => {
    const activeTrackIds = new Set<string>();
    for (const tr of pc.getTransceivers()) {
      const dir = tr.currentDirection || tr.direction;
      if (dir !== "inactive" && dir !== "stopped" && tr.receiver.track && tr.receiver.track.readyState === "live") {
        activeTrackIds.add(tr.receiver.track.id);
      }
    }
    setRemoteStreams((prev) =>
      prev
        .map((s) => ({
          id: s.id,
          stream: new MediaStream(s.stream.getTracks().filter((t) => activeTrackIds.has(t.id))),
        }))
        .filter((s) => s.stream.getTracks().length > 0)
    );
  }, []);

  const initPeerConnection = useCallback(async () => {
    let iceServers: RTCIceServer[] = [
      { urls: "stun:stun.l.google.com:19302" },
      { urls: "stun:stun1.l.google.com:19302" },
      { urls: "stun:stun.cloudflare.com:3478" },
    ];
    try {
      const turn = await apiFetch("/api/turn");
      if (turn.uris?.length) {
        iceServers = [
          turn.username
            ? { urls: turn.uris, username: turn.username, credential: turn.credential }
            : { urls: turn.uris },
          { urls: "stun:stun.l.google.com:19302" },
          { urls: "stun:stun.cloudflare.com:3478" },
        ];
      }
    } catch {}
    const pc = new RTCPeerConnection({
      iceServers,
      bundlePolicy: "max-bundle",
      rtcpMuxPolicy: "require",
      iceCandidatePoolSize: 4,
      ...(mediaE2EEForCallRef.current ? { encodedInsertableStreams: true } : {}),
    } as RTCConfiguration);
    setIceState(pc.iceConnectionState);
    const scheduleIceRestart = (delayMs: number) => {
      if (iceRestartTimerRef.current) return;
      iceRestartTimerRef.current = setTimeout(() => {
        iceRestartTimerRef.current = null;
        if (
          pcRef.current !== pc ||
          (pc.iceConnectionState !== "disconnected" &&
            pc.iceConnectionState !== "failed")
        ) {
          return;
        }
        void attemptIceRestart(pc, (offer) =>
          sendEncryptedSignal({
            kind: "call.offer",
            sdp: offer.sdp,
            sdpType: offer.type,
            video: camOn || screenOnRef.current,
          }),
        )
          .then((result) => {
            if (result === "retry") scheduleIceRestart(1000);
          })
          .catch((error: unknown) => {
            logger.warn(
              "RTC",
              "ICE restart attempt failed; retrying",
              error instanceof Error ? error.message : String(error),
            );
            scheduleIceRestart(1000);
          });
      }, delayMs);
    };
    pc.oniceconnectionstatechange = () => {
      const st = pc.iceConnectionState;
      setIceState(st);
      logger.debug("RTC", `ICE state changed: ${st}`);
      if (st === "connected" || st === "completed") {
        if (iceRestartTimerRef.current) {
          clearTimeout(iceRestartTimerRef.current);
          iceRestartTimerRef.current = null;
        }
      } else if (st === "disconnected" || st === "failed") {
        logger.warn("RTC", `ICE ${st}, scheduling restart`);
        scheduleIceRestart(st === "failed" ? 300 : 2500);
      }
    };
    pc.onicecandidate = (ev) => {
      if (ev.candidate) {
        logger.verbose("RTC", "Sending local ICE candidate", { type: ev.candidate.type, protocol: ev.candidate.protocol });
        sendEncryptedSignal({
          kind: "ice.candidate",
          candidate: ev.candidate.candidate,
          sdpMid: ev.candidate.sdpMid,
          sdpMLineIndex: ev.candidate.sdpMLineIndex,
        });
      }
    };
    pc.ontrack = (ev) => {
      try {
        attachMediaE2EE(ev.receiver, "decode");
      } catch {
        return;
      }
      if (clientSettingsRef.current.experimentalStreamBoost && ev.track.kind === "video") {
        try {
          const rx = ev.receiver as RTCRtpReceiver & { playoutDelayHint?: number; jitterBufferTarget?: number };
          if ("playoutDelayHint" in rx) rx.playoutDelayHint = 0;
          if ("jitterBufferTarget" in rx) rx.jitterBufferTarget = 0;
        } catch {}
      }
      const rawStream = ev.streams[0] || new MediaStream([ev.track]);
      const syncStream = () => {
        const liveTracks = rawStream.getTracks().filter((t) => t.readyState === "live");
        if (liveTracks.length === 0) {
          setRemoteStreams((prev) => prev.filter((s) => s.id !== rawStream.id));
        } else {
          const fresh = new MediaStream(liveTracks);
          setRemoteStreams((prev) =>
            prev.some((s) => s.id === rawStream.id)
              ? prev.map((s) => (s.id === rawStream.id ? { id: rawStream.id, stream: fresh } : s))
              : [...prev, { id: rawStream.id, stream: fresh }]
          );
        }
      };
      syncStream();
      rawStream.onaddtrack = syncStream;
      rawStream.onremovetrack = syncStream;
      ev.track.onunmute = syncStream;
      ev.track.onended = syncStream;
    };
    pc.ondatachannel = (ev) => {
      if (ev.channel.label === "files") {
        fileDcRef.current = ev.channel;
        setupFileDataChannel(ev.channel);
      }
    };
    pcRef.current = pc;
    return pc;
  }, [apiFetch, attachMediaE2EE, sendEncryptedSignal, setupFileDataChannel]);

  const startCall = async (targetUserId: string, video: boolean) => {
    setCallError(null);
    if (callBusyRef.current) return;
    // If we already have an incoming call from this exact user, just connect!
    if (incomingCallRef.current && incomingCallRef.current.fromUserId === targetUserId) {
      await acceptCall(video);
      return;
    }
    if (!wsRef.current || wsRef.current.readyState !== WebSocket.OPEN) {
      setCallError("Нет соединения с сервером (WebSocket отключён).");
      return;
    }
    if (!currentRoomKey) {
      setCallError("Нет ключа комнаты E2EE для шифрования звонка.");
      return;
    }
    callBusyRef.current = true;
    mediaE2EEForCallRef.current = clientSettingsRef.current.mediaE2EE;
    const gen = ++callGenRef.current;
    const cid = safeUUID();
    callIdRef.current = cid;
    peerUserIdRef.current = targetUserId;
    setCallStatus("calling");
    setMicOn(true);
    setCamOn(video);

    try {
      const pc = await initPeerConnection();
      if (gen !== callGenRef.current) { pc.close(); return; }
      const stream = await acquireLocalMedia(true, video);
      if (gen !== callGenRef.current || callIdRef.current !== cid) {
        stream?.getTracks().forEach((t) => t.stop());
        pc.close();
        return;
      }
      if (stream && stream.getTracks().length > 0) {
        setLocalStream(stream);
        for (const t of stream.getTracks()) {
          const s = pc.addTrack(t, stream);
          attachMediaE2EE(s, "encode");
          if (t.kind === "video") camSenderRef.current = s;
          await applySenderPreferences(pc, s, t.kind as "audio" | "video", false);
        }
      } else {
        pc.addTransceiver("audio", { direction: "recvonly" });
        if (video) {
          const videoTransceiver = pc.addTransceiver("video", { direction: "recvonly" });
          applyMediaE2EEVideoCodecPreferences(videoTransceiver);
        }
      }
      if (video && stream?.getVideoTracks().length === 0 && stream?.getAudioTracks().length) {
        const videoTransceiver = pc.addTransceiver("video", { direction: "recvonly" });
        applyMediaE2EEVideoCodecPreferences(videoTransceiver);
      }
      fileDcRef.current = pc.createDataChannel("files", { ordered: true });
      setupFileDataChannel(fileDcRef.current);

      const offer = await pc.createOffer();
      if (gen !== callGenRef.current) return;
      await pc.setLocalDescription(offer);
      const sent = sendEncryptedSignal({ kind: "call.offer", sdp: offer.sdp, sdpType: offer.type, video });
      if (!sent) {
        throw new Error("Не удалось отправить сигнал вызова");
      }
      if (clientSettingsRef.current.callSounds) {
        soundManager.startOutgoingRingtone();
      }
    } catch (e) {
      cleanupCall(false);
      setCallError((e as Error).message || "Ошибка запуска звонка");
    } finally {
      callBusyRef.current = false;
    }
  };

  const acceptCall = async (video: boolean) => {
    const call = incomingCallRef.current;
    if (!call || callBusyRef.current) return;
    const incomingMediaNegotiation = negotiateMediaE2EE(
      clientSettingsRef.current.mediaE2EE,
      call.mediaE2EE,
      call.mediaE2EEVersion,
    );
    if (!incomingMediaNegotiation.accepted) {
      sendEncryptedSignal({ kind: "call.reject", reason: "media_e2ee_unsupported" }, call.callId, call.fromUserId);
      setIncomingCall(null);
      setCallStatus("idle");
      setCallError("Собеседник запросил дополнительное E2EE v4, но этот клиент не включил или не поддерживает совместимый режим.");
      return;
    }
    mediaE2EEForCallRef.current = incomingMediaNegotiation.enabled;
    callBusyRef.current = true;
    const gen = ++callGenRef.current;
    setCallError(null);
    soundManager.stopRingtone();
    callIdRef.current = call.callId;
    peerUserIdRef.current = call.fromUserId;
    setIncomingCall(null);
    setCallStatus("connected");
    setCallConnectedAt(Date.now());
    setMicOn(true);
    setCamOn(video);

    try {
      const pc = await initPeerConnection();
      if (gen !== callGenRef.current) { pc.close(); return; }
      const stream = await acquireLocalMedia(true, video);
      if (gen !== callGenRef.current || callIdRef.current !== call.callId) {
        stream?.getTracks().forEach((t) => t.stop());
        pc.close();
        return;
      }
      await pc.setRemoteDescription({ type: call.sdpType, sdp: call.sdp });
      applyE2EEPreferencesToVideoTransceivers(pc);
      await flushPendingIce(pc, call.callId);

      if (stream && stream.getTracks().length > 0) {
        setLocalStream(stream);
        for (const t of stream.getTracks()) {
          const s = pc.addTrack(t, stream);
          attachMediaE2EE(s, "encode");
          if (t.kind === "video") camSenderRef.current = s;
          await applySenderPreferences(pc, s, t.kind as "audio" | "video", false);
        }
      }
      const answer = await pc.createAnswer();
      if (gen !== callGenRef.current) return;
      await pc.setLocalDescription(answer);
      sendEncryptedSignal({ kind: "call.answer", sdp: answer.sdp, sdpType: answer.type });
      if (clientSettingsRef.current.callSounds) {
        soundManager.playCallConnected();
      }
    } catch (e) {
      cleanupCall(true);
      setCallError((e as Error).message || "Ошибка принятия звонка");
    } finally {
      callBusyRef.current = false;
    }
  };

  const rejectCall = () => {
    const call = incomingCall;
    if (!call) return;
    soundManager.stopRingtone();
    sendEncryptedSignal({ kind: "call.reject" }, call.callId, call.fromUserId);
    delete pendingIceRef.current[call.callId];
    setIncomingCall(null);
    setCallStatus("idle");
  };
  acceptCallRef.current = acceptCall;
  rejectCallRef.current = rejectCall;

  const toggleMic = () => {
    const next = !micOn;
    setMicOn(next);
    localStream?.getAudioTracks().forEach((t) => (t.enabled = next));
    if (clientSettingsRef.current.callSounds) {
      if (next) soundManager.playMicUnmute();
      else soundManager.playMicMute();
    }
    if (callStatusRef.current === "connected") {
      sendEncryptedSignal({ kind: "media.state", mic: next });
    }
  };

  const saveCallDeviceSetting = (next: ClientSettings) => {
    clientSettingsRef.current = next;
    setClientSettings(next);
    try {
      localStorage.setItem("hc_client_settings", JSON.stringify(next));
    } catch {
      setCallError("Устройство выбрано только до закрытия страницы: не удалось сохранить настройку локально.");
    }
  };

  const changeCallInputDevice = async (kind: "audioinput" | "videoinput", deviceId: string) => {
    const settingKey = kind === "audioinput" ? "audioInputId" : "videoInputId";
    const currentSettings = clientSettingsRef.current;
    if (currentSettings[settingKey] === deviceId) return;

    if (callInputSwitchRef.current[kind]) {
      setCallError("Подождите завершения текущего переключения устройства.");
      return;
    }

    const pc = pcRef.current;
    const stream = localStream;
    const mediaKind = kind === "audioinput" ? "audio" : "video";
    const previousTracks = (stream?.getTracks() ?? []).filter(
      (track) => track.kind === mediaKind && track.readyState === "live",
    );
    const activePeerConnections = [
      ...(pc ? [pc] : []),
      ...Array.from(extraPeersRef.current.values(), (peer) => peer.pc),
    ];
    const hasActiveSender = previousTracks.some((track) =>
      activePeerConnections.some((peer) =>
        peer.connectionState !== "closed" && peer.getSenders().some((sender) => sender.track === track),
      ),
    );

    if (!pc || !stream || previousTracks.length === 0 || !hasActiveSender) {
      saveCallDeviceSetting({ ...clientSettingsRef.current, [settingKey]: deviceId });
      return;
    }

    callInputSwitchRef.current[kind] = true;
    let replacement: MediaStreamTrack | undefined;
    try {
      const captureSettings = { ...currentSettings, [settingKey]: deviceId };
      const media = kind === "audioinput"
        ? await navigator.mediaDevices.getUserMedia({
            audio: {
              ...(deviceId ? { deviceId: { exact: deviceId } } : {}),
              echoCancellation: captureSettings.echoCancellation,
              noiseSuppression: captureSettings.noiseSuppression,
              autoGainControl: captureSettings.autoGainControl,
              channelCount: captureSettings.stereoAudio ? 2 : 1,
              sampleRate: 48000,
            },
            video: false,
          })
        : await navigator.mediaDevices.getUserMedia({
            audio: false,
            video: {
              ...(deviceId
                ? { deviceId: { exact: deviceId } }
                : /Android|iPhone|iPad|iPod/i.test(navigator.userAgent)
                  ? { facingMode: { ideal: "user" } }
                  : {}),
              ...buildVideoCaptureConstraints(
                captureSettings.cameraResolution,
                Number(captureSettings.cameraFps),
              ),
            },
          });
      replacement = media.getTracks()[0];
      if (!replacement || replacement.kind !== mediaKind) {
        throw new Error("Устройство не предоставило медиапоток нужного типа.");
      }

      const referenceTrack = kind === "audioinput"
        ? pc.getSenders().find((sender) => sender.track?.kind === "audio" && previousTracks.includes(sender.track))?.track ?? previousTracks[0]
        : camSenderRef.current?.track && previousTracks.includes(camSenderRef.current.track)
          ? camSenderRef.current.track
          : previousTracks[0];
      replacement.enabled = kind === "audioinput" ? micOnRef.current : camOnRef.current;
      if (kind === "videoinput" && "contentHint" in referenceTrack && "contentHint" in replacement) {
        (replacement as MediaStreamTrack & { contentHint: string }).contentHint =
          (referenceTrack as MediaStreamTrack & { contentHint: string }).contentHint;
      }

      const stillActiveTracks = previousTracks.filter(
        (track) => track.readyState === "live" && stream.getTracks().includes(track),
      );
      if (pcRef.current !== pc || stillActiveTracks.length === 0) {
        replacement.stop();
        return;
      }

      const currentPeerConnections = [
        pc,
        ...Array.from(extraPeersRef.current.values(), (peer) => peer.pc),
      ];
      let replacedSenders = await replaceMediaTrackAcrossPeerConnections(
        currentPeerConnections,
        stillActiveTracks,
        replacement,
      );
      if (pcRef.current !== pc) {
        replacement.stop();
        return;
      }

      // A mesh peer can join while getUserMedia/replaceTrack is awaiting. Make
      // one final pass over the current peer set before stopping the old track.
      const latestPeerConnections = [
        pc,
        ...Array.from(extraPeersRef.current.values(), (peer) => peer.pc),
      ];
      const tracksStillSent = stillActiveTracks.filter((track) =>
        latestPeerConnections.some((peer) =>
          peer.connectionState !== "closed" && peer.getSenders().some((sender) => sender.track === track),
        ),
      );
      if (tracksStillSent.length > 0) {
        replacedSenders += await replaceMediaTrackAcrossPeerConnections(
          latestPeerConnections,
          tracksStillSent,
          replacement,
        );
      }
      if (pcRef.current !== pc) {
        replacement.stop();
        return;
      }

      const unresolvedTracks = stillActiveTracks.filter((track) =>
        latestPeerConnections.some((peer) =>
          peer.connectionState !== "closed" && peer.getSenders().some((sender) => sender.track === track),
        ),
      );
      if (unresolvedTracks.length > 0) {
        throw new MediaTrackReplacementError(
          new Error("A mesh peer retained the previous media track during device switching."),
          [],
        );
      }
      if (replacedSenders === 0) {
        replacement.stop();
        return;
      }

      // A mute/unmute action may happen while replaceTrack is awaiting. Reapply
      // the latest state immediately before committing the new local stream.
      replacement.enabled = kind === "audioinput" ? micOnRef.current : camOnRef.current;

      for (const previousTrack of stillActiveTracks) {
        if (stream.getTracks().includes(previousTrack)) stream.removeTrack(previousTrack);
        previousTrack.stop();
      }
      stream.addTrack(replacement);
      setLocalStream(new MediaStream(stream.getTracks()));
      saveCallDeviceSetting({ ...clientSettingsRef.current, [settingKey]: deviceId });
    } catch (error) {
      if (error instanceof MediaTrackReplacementError && replacement) {
        logger.warn("MEDIA", "Call input switch only partially rolled back; ending call", {
          kind,
          rollbackErrors: error.rollbackErrors.length,
        });
        // Fail closed: do not leave different participants receiving different
        // microphone/camera tracks after a failed rollback.
        cleanupCall(true);
        replacement.stop();
        setCallError("Не удалось безопасно переключить устройство для всех участников. Звонок завершён; переподключитесь и повторите попытку.");
        return;
      }

      replacement?.stop();
      const deviceName = kind === "audioinput" ? "микрофон" : "камеру";
      logger.warn("MEDIA", `Could not switch call ${deviceName}`, error instanceof Error ? error.message : String(error));
      setCallError(`Не удалось переключить ${deviceName}; текущий медиапоток оставлен без изменений. Проверьте разрешение браузера и доступность устройства.`);
    } finally {
      callInputSwitchRef.current[kind] = false;
    }
  };

  const toggleCam = async () => {
    if (callInputSwitchRef.current.videoinput) {
      setCallError("Подождите завершения текущего переключения камеры.");
      return;
    }
    const next = !camOn;
    setCamOn(next);
    if (!localStream || !pcRef.current) return;
    if (!next) {
      // Stop hardware camera and remove video tracks
      for (const t of localStream.getVideoTracks()) {
        t.stop();
        localStream.removeTrack(t);
      }
      if (camSenderRef.current) {
        try {
          pcRef.current.removeTrack(camSenderRef.current);
        } catch {}
        camSenderRef.current = null;
      }
      setLocalStream(new MediaStream(localStream.getTracks()));
      sendEncryptedSignal({ kind: "media.state", cam: false });
      const offer = await pcRef.current.createOffer();
      await pcRef.current.setLocalDescription(offer);
      sendEncryptedSignal({ kind: "call.offer", sdp: offer.sdp, sdpType: offer.type, video: screenOn });
    } else {
      try {
        const vidId = clientSettingsRef.current.videoInputId;
        const isMobileMedia = typeof navigator !== "undefined" && /Android|iPhone|iPad|iPod/i.test(navigator.userAgent);
        const cam = await navigator.mediaDevices.getUserMedia({
          video: isMobileMedia
            ? { facingMode: "user", width: { ideal: 640 }, height: { ideal: 480 }, frameRate: { ideal: 24, max: 30 } }
            : vidId
              ? { deviceId: { ideal: vidId } }
              : true,
          audio: false,
        });
        const vt = cam.getVideoTracks()[0];
        localStream.addTrack(vt);
        camSenderRef.current = pcRef.current.addTrack(vt, localStream);
        attachMediaE2EE(camSenderRef.current, "encode");
        await applySenderPreferences(pcRef.current, camSenderRef.current, "video", false);
        setLocalStream(new MediaStream(localStream.getTracks()));
        sendEncryptedSignal({ kind: "media.state", cam: true });
        const offer = await pcRef.current.createOffer();
        await pcRef.current.setLocalDescription(offer);
        sendEncryptedSignal({ kind: "call.offer", sdp: offer.sdp, sdpType: offer.type, video: true });
      } catch {
        setCamOn(false);
        setCallError("Не удалось включить камеру.");
      }
    }
  };

  const stopScreenShare = useCallback(async () => {
    const pc = pcRef.current;
    const oldStream = screenStreamRef.current;
    const oldId = oldStream?.id;
    if (screenSenderRef.current && pc) {
      try {
        pc.removeTrack(screenSenderRef.current);
      } catch {}
      screenSenderRef.current = null;
    }
    if (screenAudioSenderRef.current && pc) {
      try {
        pc.removeTrack(screenAudioSenderRef.current);
      } catch {}
      screenAudioSenderRef.current = null;
    }
    oldStream?.getTracks().forEach((t) => {
      t.onended = null;
      t.stop();
    });
    screenStreamRef.current = null;
    screenAudioSenderRef.current = null;
    screenOnRef.current = false;
    setScreenStream(null);
    setScreenOn(false);
    if (!sendEncryptedSignal({ kind: "media.state", screen: false, stream_id: oldId })) {
      setCallError("Состояние трансляции не удалось синхронизировать: сигнализация временно недоступна.");
    }
    if (pc && pc.signalingState === "stable") {
      try {
        const offer = await pc.createOffer();
        await pc.setLocalDescription(offer);
        if (!sendEncryptedSignal({ kind: "call.offer", sdp: offer.sdp, sdpType: offer.type, video: camOn })) {
          try { await pc.setLocalDescription({ type: "rollback" }); } catch {}
          setCallError("Не удалось согласовать остановку трансляции: сигнализация временно недоступна.");
        }
      } catch (error) {
        logger.warn("RTC", "Screen-share stop renegotiation failed", (error as Error).message);
      }
    }
  }, [camOn, sendEncryptedSignal]);

  const toggleScreenShare = async () => {
    const pc = pcRef.current;
    if (!pc) return;
    if (screenOnRef.current || screenStreamRef.current) {
      await stopScreenShare();
      return;
    }
    try {
      const cs = clientSettingsRef.current;
      const fps = Number(cs.screenFps) || 60;
      const videoConstraints = buildVideoCaptureConstraints(cs.screenResolution, fps);
      const scr = await navigator.mediaDevices.getDisplayMedia({
        video: videoConstraints,
        audio: cs.screenAudio,
      });
      screenStreamRef.current = scr;
      screenOnRef.current = true;
      setScreenStream(scr);
      setScreenOn(true);
      const track = scr.getVideoTracks()[0];
      if (!track) throw new Error("Браузер не вернул видеодорожку захвата экрана.");
      if ("contentHint" in track) {
        track.contentHint = cs.degradationPreference === "maintain-resolution" ? "detail" : "motion";
      }
      const sender = pc.addTrack(track, scr);
      attachMediaE2EE(sender, "encode");
      screenSenderRef.current = sender;
      await applySenderPreferences(pc, sender, "video", true);
      const scrAudio = scr.getAudioTracks()[0];
      if (scrAudio) {
        try {
          await scrAudio.applyConstraints({
            echoCancellation: false,
            noiseSuppression: false,
            autoGainControl: false,
            channelCount: 2,
          });
        } catch {}
        screenAudioSenderRef.current = pc.addTrack(scrAudio, scr);
        attachMediaE2EE(screenAudioSenderRef.current, "encode");
        await applySenderPreferences(pc, screenAudioSenderRef.current, "audio", true);
      }
      track.onended = () => {
        stopScreenShare().catch(() => {});
      };
      const offer = await pc.createOffer();
      const maxBitrateKbps = Number(cs.screenBitrateKbps) || 15000;
      // Keep the negotiated SDP ceiling at the supported maximum; the live
      // sender maxBitrate remains the user-selected, adjustable ceiling.
      const cappedSdp = setSdpMaxBitrate(offer.sdp || "", MAX_SCREEN_BITRATE_KBPS);
      await pc.setLocalDescription({ type: offer.type, sdp: cappedSdp });
      if (!sendEncryptedSignal({ kind: "call.offer", sdp: cappedSdp, sdpType: offer.type, video: true })) {
        throw new Error("Не удалось отправить обновлённое SDP для трансляции экрана.");
      }
      const actual = track.getSettings();
      logger.info("MEDIA", "Screen share started", {
        requested: { resolution: cs.screenResolution, frameRate: fps, maxBitrateKbps },
        actual: { width: actual.width ?? null, height: actual.height ?? null, frameRate: actual.frameRate ?? null },
        codecPreference: cs.videoCodec,
        degradationPreference: cs.degradationPreference,
      });
    } catch (error) {
      const currentPc = pcRef.current;
      if (currentPc?.signalingState === "have-local-offer") {
        try { await currentPc.setLocalDescription({ type: "rollback" }); } catch {}
      }
      try {
        if (screenStreamRef.current) await stopScreenShare();
      } catch {}
      const errorName = (error as DOMException)?.name;
      if (errorName !== "NotAllowedError" && errorName !== "AbortError") {
        setCallError(`Не удалось запустить трансляцию экрана: ${(error as Error).message || "неизвестная ошибка"}`);
      }
    }
  };

  const persistOutbox = useCallback((items: OutboxItem[]) => {
    outboxRef.current = items;
    try {
      localStorage.setItem("hc_outbox_v1", JSON.stringify(items));
    } catch {}
  }, []);

  const markMessageDelivered = useCallback(
    (msgId: string, seq?: number) => {
      if (ackTimersRef.current[msgId]) {
        clearTimeout(ackTimersRef.current[msgId]);
        delete ackTimersRef.current[msgId];
      }
      const nextOutbox = outboxRef.current.filter((it) => it.message_id !== msgId);
      if (nextOutbox.length !== outboxRef.current.length) {
        persistOutbox(nextOutbox);
      }
      if (seq && seq > 0) {
        setMessages((prev) => {
          const message = prev.find((item) => item.message_id === msgId);
          if (!message) return prev;
          return upsertOrderedChatMessage(prev, {
            ...message,
            seq,
            delivery_status: "sent",
          });
        });
      }
    },
    [persistOutbox]
  );

  const sendOutboxItemOverWs = useCallback((ws: WebSocket | null, item: OutboxItem) => {
    if (ackTimersRef.current[item.message_id]) {
      clearTimeout(ackTimersRef.current[item.message_id]);
    }
    setMessages((prev) =>
      prev.map((m) => (m.message_id === item.message_id ? { ...m, delivery_status: "sending" } : m))
    );
    ackTimersRef.current[item.message_id] = setTimeout(() => {
      delete ackTimersRef.current[item.message_id];
      if (outboxRef.current.some((x) => x.message_id === item.message_id)) {
        setMessages((prev) =>
          prev.map((m) =>
            m.message_id === item.message_id && m.delivery_status === "sending"
              ? { ...m, delivery_status: "failed" }
              : m
          )
        );
      }
    }, 6000);
    if (ws && ws.readyState === WebSocket.OPEN) {
      try {
        ws.send(
          JSON.stringify({
            t: "msg.send",
            id: item.message_id,
            ts: Math.floor(Date.now() / 1000),
            payload: {
              message_id: item.message_id,
              channel_id: item.channel_id,
              key_epoch: item.key_epoch,
              ciphertext: item.ciphertext,
              nonce: item.nonce,
              silent: item.silent,
            },
          })
        );
      } catch {
        // Leave in outbox; timer or reconnect will handle retry
      }
    }
  }, []);

  const flushOutbox = useCallback(
    (ws: WebSocket | null) => {
      if (!ws || ws.readyState !== WebSocket.OPEN) return;
      for (const item of outboxRef.current) {
        sendOutboxItemOverWs(ws, item);
      }
    },
    [sendOutboxItemOverWs]
  );

  const retryOutboxMessage = useCallback(
    (msgId: string) => {
      const item = outboxRef.current.find((x) => x.message_id === msgId);
      if (!item) return;
      const ws = wsRef.current;
      if (!ws || ws.readyState !== WebSocket.OPEN) {
        forceReconnectRef.current?.();
      }
      sendOutboxItemOverWs(ws, item);
    },
    [sendOutboxItemOverWs]
  );

  const deleteOutboxMessage = useCallback(
    (msgId: string) => {
      if (ackTimersRef.current[msgId]) {
        clearTimeout(ackTimersRef.current[msgId]);
        delete ackTimersRef.current[msgId];
      }
      persistOutbox(outboxRef.current.filter((x) => x.message_id !== msgId));
      setMessages((prev) => prev.filter((m) => m.message_id !== msgId));
    },
    [persistOutbox]
  );

  const wsHandlersRef = useRef({
    apiFetch,
    applyE2EEPreferencesToVideoTransceivers,
    cleanupCall,
    decodeWireMessage,
    flushOutbox,
    flushPendingIce,
    loadChannelMessages,
    markMessageDelivered,
    refreshChannels,
    refreshMembers,
    sendEncryptedSignal,
    syncRoomKeys,
  });
  wsHandlersRef.current = {
    apiFetch,
    applyE2EEPreferencesToVideoTransceivers,
    cleanupCall,
    decodeWireMessage,
    flushOutbox,
    flushPendingIce,
    loadChannelMessages,
    markMessageDelivered,
    refreshChannels,
    refreshMembers,
    sendEncryptedSignal,
    syncRoomKeys,
  };

  // Connect WebSocket when authenticated
  useEffect(() => {
    if (!session) return;
    const syncRoomKeys = (s: SessionData) => wsHandlersRef.current.syncRoomKeys(s);
    const refreshMembers = (t?: string) => wsHandlersRef.current.refreshMembers(t);
    const refreshChannels = (t?: string) => wsHandlersRef.current.refreshChannels(t);
    const flushOutbox = (w: WebSocket | null) => wsHandlersRef.current.flushOutbox(w);
    const loadChannelMessages = (...a: Parameters<typeof wsHandlersRef.current.loadChannelMessages>) =>
      wsHandlersRef.current.loadChannelMessages(...a);
    const markMessageDelivered = (id: string, seq?: number) => wsHandlersRef.current.markMessageDelivered(id, seq);
    const decodeWireMessage = (r: Record<string, unknown>, b: UserKeyBundle) =>
      wsHandlersRef.current.decodeWireMessage(r, b);
    const apiFetch = (...a: Parameters<typeof wsHandlersRef.current.apiFetch>) =>
      wsHandlersRef.current.apiFetch(...a);
    const sendEncryptedSignal = (...a: Parameters<typeof wsHandlersRef.current.sendEncryptedSignal>) =>
      wsHandlersRef.current.sendEncryptedSignal(...a);
    const cleanupCall = (n: boolean) => wsHandlersRef.current.cleanupCall(n);
    const applyE2EEPreferencesToVideoTransceivers = (pc: RTCPeerConnection) =>
      wsHandlersRef.current.applyE2EEPreferencesToVideoTransceivers(pc);
    const flushPendingIce = (pc: RTCPeerConnection, cid: string) =>
      wsHandlersRef.current.flushPendingIce(pc, cid);

    requestNotifyPermission();
    syncRoomKeys(session).catch(() => {});
    refreshMembers(session.token).catch(() => {});
    refreshChannels(session.token).catch(() => {});

    // Restore pending outbox items from localStorage
    try {
      const rawOutbox = localStorage.getItem("hc_outbox_v1");
      if (rawOutbox) {
        const parsed = JSON.parse(rawOutbox) as OutboxItem[];
        const mine = Array.isArray(parsed) ? filterOutboxForUser(parsed.filter(Boolean), session.userId) : [];
        if (mine.length > 0) {
          outboxRef.current = mine;
          setMessages((prev) => {
            const byId = new Map(prev.map((m) => [m.message_id, m]));
            for (const item of mine) {
              if (!byId.has(item.message_id)) {
                byId.set(item.message_id, {
                  seq: 0,
                  message_id: item.message_id,
                  channel_id: item.channel_id,
                  sender_user_id: item.sender_user_id,
                  sender_device_id: item.sender_device_id,
                  key_epoch: item.key_epoch,
                  text: item.text,
                  reply_to: item.reply_to,
                  created_at: item.created_at,
                  silent: item.silent,
                  delivery_status: "sending",
                });
              }
            }
            return Array.from(byId.values()).sort(
              (a, b) => (a.seq || Number.MAX_SAFE_INTEGER) - (b.seq || Number.MAX_SAFE_INTEGER) || a.created_at - b.created_at
            );
          });
        }
      }
    } catch {}

    let closed = false;
    let reconnectTimer: ReturnType<typeof setTimeout> | null = null;
    let keepaliveTimer: ReturnType<typeof setInterval> | null = null;
    let probeTimer: ReturnType<typeof setTimeout> | null = null;
    let reconnectAttempts = 0;

    const scheduleReconnect = () => {
      if (closed || reconnectTimer) return;
      const delay = getWebSocketReconnectDelay(reconnectAttempts);
      reconnectAttempts += 1;
      reconnectTimer = setTimeout(() => {
        reconnectTimer = null;
        void connect();
      }, delay);
    };

    const connect = async () => {
      if (closed) return;
      if (reconnectTimer) {
        clearTimeout(reconnectTimer);
        reconnectTimer = null;
      }
      try {
        const ticketResponse = await fetch("/api/ws-ticket", {
          method: "POST",
          headers: { Authorization: `Bearer ${session.token}` },
        });
        if (!ticketResponse.ok) throw new Error(`WebSocket ticket request failed (${ticketResponse.status})`);
        const ticketPayload = await ticketResponse.json();
        const ticket = typeof ticketPayload.ticket === "string" ? ticketPayload.ticket : "";
        if (!ticket) throw new Error("WebSocket ticket missing");
        if (closed) return;
        const proto = window.location.protocol === "https:" ? "wss:" : "ws:";
        const ws = new WebSocket(`${proto}//${window.location.host}/ws?ticket=${encodeURIComponent(ticket)}`);
        wsRef.current = ws;

        ws.onopen = () => {
          lastWsPongRef.current = Date.now();
          reconnectAttempts = 0;
          setWsConnected(true);
          flushOutbox(ws);
          loadChannelMessages(activeChannelRef.current, 0, session.token).catch(() => {});
        };

        ws.onclose = () => {
          if (wsRef.current === ws) {
            setWsConnected(false);
          }
          scheduleReconnect();
        };

        ws.onmessage = async (ev) => {
          lastWsPongRef.current = Date.now();
          const env = JSON.parse(ev.data);
          const sess = sessionRef.current;
          if (!sess) return;
          const p = env.payload || {};

          switch (env.t) {
            case "ping":
              try {
                ws.send(JSON.stringify({ t: "pong", ts: Math.floor(Date.now() / 1000) }));
              } catch {}
              break;
            case "pong":
              lastWsPongRef.current = Date.now();
              reconnectAttempts = 0;
              break;
            case "msg.accepted": {
              const mid = String(p.message_id || env.id || "");
              if (mid) markMessageDelivered(mid, Number(p.seq || 0));
              break;
            }
            case "msg.rejected":
            case "msg.uncertain": {
              const mid = String(env.id || p.message_id || "");
              if (mid) {
                if (ackTimersRef.current[mid]) {
                  clearTimeout(ackTimersRef.current[mid]);
                  delete ackTimersRef.current[mid];
                }
                setMessages((prev) =>
                  prev.map((m) => (m.message_id === mid ? { ...m, delivery_status: "failed" } : m))
                );
              }
              break;
            }
            case "msg.sync.res": {
              const arr = (p.messages || []) as Record<string, unknown>[];
              const decoded = arr.map((r) => decodeWireMessage(r, sess.bundle)).filter(Boolean) as ChatMessage[];
              setMessages(decoded);
              break;
            }
            case "msg.new": {
              const m = decodeWireMessage(p, sess.bundle);
              if (m) {
                markMessageDelivered(m.message_id, m.seq);
                if (m.sender_user_id !== sess.userId) {
                  setTypingState((prev) => clearUserTyping(prev, m.channel_id, m.sender_user_id));
                }
                const cachedChannelMessages = messagesRef.current.filter(
                  (message) => message.channel_id === m.channel_id,
                );
                const deferOffscreenMessage =
                  m.channel_id === activeChannelRef.current &&
                  !isAtBottomRef.current &&
                  m.sender_user_id !== sess.userId &&
                  cachedChannelMessages.length >= MAX_CHAT_MESSAGES_PER_CHANNEL &&
                  m.seq > (cachedChannelMessages[cachedChannelMessages.length - 1]?.seq || 0);
                if (deferOffscreenMessage) {
                  setHasNewerByChannel((prev) => ({ ...prev, [m.channel_id]: true }));
                } else {
                  if (
                    cachedChannelMessages.length >= MAX_CHAT_MESSAGES_PER_CHANNEL &&
                    !cachedChannelMessages.some((message) => message.message_id === m.message_id)
                  ) {
                    setHasMoreByChannel((prev) => ({ ...prev, [m.channel_id]: true }));
                  }
                  setMessages((prev) =>
                    upsertOrderedChatMessage(prev, {
                      ...m,
                      delivery_status: "sent",
                    }),
                  );
                }
                const isMentioned =
                  m.sender_user_id !== sess.userId &&
                  (m.text.includes(`@${sess.username}`) || m.text.includes("@all"));
                if (m.channel_id === activeChannelRef.current) {
                  if (m.sender_user_id === sess.userId || isAtBottomRef.current) {
                    setTimeout(() => {
                      if (feedRef.current) {
                        feedRef.current.scrollTop = feedRef.current.scrollHeight;
                      }
                    }, 40);
                  } else {
                    setUnreadBelow((n) => n + 1);
                  }
                } else if (m.sender_user_id !== sess.userId) {
                  setUnreadByChannel((prev) => ({ ...prev, [m.channel_id]: (prev[m.channel_id] || 0) + 1 }));
                }
                if (m.sender_user_id !== sess.userId) {
                  const isSilent = Boolean(p.silent);
                  const isDnd = myPresenceStatusRef.current === "dnd";
                  if (!isSilent && !isDnd) {
                    if (clientSettingsRef.current.messageSounds || isMentioned) soundManager.playMessage();
                    if (document.hidden || !document.hasFocus()) {
                      if (isMentioned) {
                        showBrowserNotification(`Упоминание от ${m.sender_user_id}`, m.text);
                      } else {
                        showBrowserNotification("Новое сообщение в HyperCord", m.text);
                      }
                    }
                  }
                  if (!document.hidden && m.channel_id === activeChannelRef.current && m.seq > 0) {
                    sendChannelRead(m.channel_id, m.seq);
                  }
                }
              }
              break;
            }
            case "msg.read":
              if (p.user_id && p.user_id !== sess.userId && p.up_to_seq) {
                const uid = String(p.user_id);
                const chId = String(p.channel_id || "general");
                const seqNum = Number(p.up_to_seq);
                setReadUpToByChannelPeer((prev) => {
                  const cur = prev[chId] || {};
                  return {
                    ...prev,
                    [chId]: { ...cur, [uid]: Math.max(cur[uid] || 0, seqNum) },
                  };
                });
              }
              break;
            case "presence.status":
              if (p.user_id && p.status) {
                const st = p.status as "online" | "idle" | "dnd";
                if (p.user_id === sess.userId) {
                  setMyPresenceStatus(st);
                }
                setMembers((prev) =>
                  prev.map((m) => (m.user_id === p.user_id ? { ...m, presence_status: st } : m))
                );
              }
              break;
          case "file.deleted":
            if (p.all) {
              setAllFilesDeleted(true);
            } else if (p.blob_id) {
              setDeletedBlobIds((prev) => new Set(prev).add(String(p.blob_id)));
            }
            break;
          case "board.draw":
            if (p.stroke) setIncomingStroke(p.stroke as BoardStroke);
            break;
          case "board.clear":
            setBoardClearSignal((n) => n + 1);
            break;
          case "wb.upsert": {
            const rawEl = (p.data || p.element) as WbElement | undefined;
            if (rawEl && rawEl.id) {
              wbSeqRef.current += 1;
              setWbRemoteEvent({
                seq: wbSeqRef.current,
                type: "upsert",
                boardId: String(p.board_id || "default"),
                element: rawEl,
              });
            }
            break;
          }
          case "wb.delete":
            if (p.id) {
              wbSeqRef.current += 1;
              setWbRemoteEvent({
                seq: wbSeqRef.current,
                type: "delete",
                boardId: String(p.board_id || "default"),
                id: String(p.id),
              });
            }
            break;
          case "wb.clear":
            wbSeqRef.current += 1;
            setWbRemoteEvent({
              seq: wbSeqRef.current,
              type: "clear",
              boardId: String(p.board_id || "default"),
            });
            break;
          case "wb.cursor": {
            const uid = String(p.user_id || "");
            if (uid && uid !== sess.userId) {
              setWbRemoteCursors((prev) => ({
                ...prev,
                [uid]: {
                  name: String(p.username || uid.slice(0, 8)),
                  color: "#6366f1",
                  boardId: String(p.board_id || "default"),
                  x: Number(p.x || 0),
                  y: Number(p.y || 0),
                  ts: Date.now(),
                },
              }));
            }
            break;
          }
          case "kanban.updated":
            setKanbanSyncNonce((n) => n + 1);
            break;
          case "msg.edit": {
            const id = String(p.message_id || "");
            setMessages((prev) =>
              prev.map((m) => {
                if (m.message_id !== id) return m;
                const rkB64 = sess.bundle.room_keys[String(m.key_epoch)];
                if (!rkB64) return m;
                try {
                  const body = decryptMessage(b64uDecode(rkB64), m.message_id, m.sender_device_id, m.key_epoch, String(p.ciphertext), String(p.nonce));
                  return { ...m, text: String(body.text || m.text), edited_at: Number(p.edited_at || 0) };
                } catch {
                  return m;
                }
              })
            );
            break;
          }
          case "msg.delete":
            setMessages((prev) => prev.filter((m) => m.message_id !== p.message_id));
            break;
          case "msg.pin":
            setMessages((prev) => prev.map((m) => (m.message_id === p.message_id ? { ...m, pinned: Boolean(p.pinned) } : m)));
            break;
          case "msg.react": {
            const mid = String(p.message_id || "");
            const uid = String(p.user_id || "");
            const emoji = String(p.emoji || "");
            const active = Boolean(p.active);
            setMessages((prev) =>
              prev.map((m) => {
                if (m.message_id !== mid) return m;
                const cur = (m.reactions || []).filter((r) => !(r.user_id === uid && r.emoji === emoji));
                if (active) cur.push({ user_id: uid, emoji });
                return { ...m, reactions: cur };
              })
            );
            break;
          }
          case "msg.todo.toggle": {
            const mid = String(p.message_id || "");
            const itemIdx = Number(p.item_idx ?? -1);
            const done = Boolean(p.done);
            setMessages((prev) =>
              prev.map((m) => {
                if (m.message_id !== mid) return m;
                const cur = (m.todo_checks || []).filter((t) => t.item_idx !== itemIdx);
                cur.push({ item_idx: itemIdx, done });
                return { ...m, todo_checks: cur };
              })
            );
            break;
          }
          case "typing": {
            const now = Date.now();
            setTypingNowMs(now);
            setTypingState((prev) =>
              applyRemoteTypingEvent(prev, {
                channelId: String(p.channel_id || ""),
                userId: String(p.user_id || ""),
                active: Boolean(p.active),
                nowMs: now,
                ttlMs: TYPING_REMOTE_TTL_MS,
              }),
            );
            break;
          }
          case "presence":
          case "presence.snapshot":
            refreshMembers(sess.token).catch(() => {});
            break;
          case "channel.updated":
            refreshChannels(sess.token).catch(() => {});
            break;
          case "user.status":
            setMembers((prev) =>
              prev.map((m) => (m.user_id === p.user_id ? { ...m, status_text: String(p.status_text || ""), status_color: String(p.status_color || "#5865F2") } : m))
            );
            break;
          case "user.profile":
            setMembers((prev) =>
              prev.map((m) =>
                m.user_id === p.user_id
                  ? {
                      ...m,
                      display_name: String(p.display_name || ""),
                      bio: String(p.bio || ""),
                      avatar_color: String(p.avatar_color || "#5865F2"),
                      avatar_url: String(p.avatar_url || ""),
                      status_text: String(p.status_text || ""),
                      status_color: String(p.status_color || "#5865F2"),
                    }
                  : m
              )
            );
            break;
          case "fx.trigger":
            if (p.effect === "soundpad" && p.sound_id) {
              playSoundpadEffect(String(p.sound_id), sess.token);
              break;
            }
            if (!clientSettingsRef.current.enableFx) break;
            if (p.effect === "pee") {
              setPeeActive(true);
              setTimeout(() => setPeeActive(false), 3000);
            } else if (p.effect === "doodoo") {
              setDoodooActive(true);
              setTimeout(() => setDoodooActive(false), 4000);
            } else if (p.effect === "megadoodoo") {
              setMegadoodooActive(true);
              setTimeout(() => setMegadoodooActive(false), 3800);
            } else if (p.effect === "goyda") {
              setGoydaActive(true);
              setTimeout(() => setGoydaActive(false), 3000);
            }
            break;
          case "media.sync": {
            const chId = String(p.channel_id || "");
            if (chId !== "global" && chId !== activeChannelRef.current) break;
            const action = String(p.action || "");
            const fromUser = String(p.from_user_id || "");
            if (action === "close") {
              setSharedMedia(null);
              setShowMediaPlayer(false);
            } else if (["load", "play", "pause", "seek", "queue"].includes(action)) {
              const mediaURL = normalizeSharedMediaURL(String(p.url || ""));
              const mediaTime = Number(p.time ?? 0);
              if (
                !mediaURL ||
                !Number.isFinite(mediaTime) ||
                mediaTime < 0 ||
                mediaTime > 86400
              ) {
                break;
              }
              const nextQueue = Array.isArray(p.queue) ? (p.queue as SharedMediaQueueItem[]) : undefined;
              setSharedMedia((prev) => ({
                url: mediaURL,
                title: String(p.title || mediaURL).slice(0, 512),
                playing: action === "queue" ? Boolean(prev?.playing) : (action === "load" || action === "play" || action === "seek"),
                time: mediaTime,
                updatedAt: Date.now(),
                fromUser,
                queue: nextQueue !== undefined ? nextQueue : (prev?.queue || []),
              }));
              setShowMediaPlayer(true);
            }
            break;
          }
          case "room.member_joined":
            if (sess.role === "admin" && p.user_id && p.identity_pubkey) {
              const pub = b64uDecode(String(p.identity_pubkey));
              const existingEpochs = Object.keys(sess.bundle.room_keys).map(Number);
              const maxEpoch = existingEpochs.length > 0 ? Math.max(...existingEpochs) : 0;
              const nextEpoch = maxEpoch + 1;
              const newKey = randomBytes(32);
              const newKeyB64 = b64uEncode(newKey);
              const updatedBundle: UserKeyBundle = {
                ...sess.bundle,
                room_keys: { ...sess.bundle.room_keys, [String(nextEpoch)]: newKeyB64 },
              };
              persistSession({ ...sess, bundle: updatedBundle });

              const keys: Array<{ epoch: number; user_id: unknown; encrypted_room_key: string }> = Object.entries(sess.bundle.room_keys).map(([ep, rkB64]) => ({
                epoch: Number(ep),
                user_id: p.user_id,
                encrypted_room_key: sealRoomKey(b64uDecode(rkB64), pub),
              }));
              // Seal new rotated epoch for the newly joined user and all existing members
              keys.push({ epoch: nextEpoch, user_id: p.user_id, encrypted_room_key: sealRoomKey(newKey, pub) });
              for (const m of members) {
                if (m.user_id !== p.user_id && m.identity_pubkey) {
                  keys.push({
                    epoch: nextEpoch,
                    user_id: m.user_id,
                    encrypted_room_key: sealRoomKey(newKey, b64uDecode(m.identity_pubkey)),
                  });
                }
              }
              apiFetch("/api/room/keys", { method: "POST", body: JSON.stringify({ keys }) }, sess.token).catch(() => {});
            }
            refreshMembers(sess.token).catch(() => {});
            break;
          case "room.key_updated":
            syncRoomKeys(sess).catch(() => {});
            break;
          case "signal": {
            const epochs = Object.keys(sess.bundle.room_keys).map(Number).sort((a, b) => b - a);
            if (epochs.length === 0) break;
            const callId = String(p.call_id || "");
            const fromDev = String(p.from_device_id || "");
            const fromUser = String(p.from_user_id || "");
            const seq = Number(p.seq || 0);
            if (fromDev === sess.deviceId) break;
            const key = `${callId}:${fromDev}`;
            if (seq <= (lastRemoteSeqRef.current[key] || 0)) break;
            lastRemoteSeqRef.current[key] = seq;

            let msg: Record<string, unknown> | null = null;
            for (const ep of epochs) {
              try {
                const rk = b64uDecode(sess.bundle.room_keys[String(ep)]);
                msg = decryptSignal(rk, callId, fromDev, seq, String(p.blob), String(p.nonce));
                break;
              } catch {}
            }
            if (!msg) break;
            const decMsg = msg;

            signalQueueRef.current = signalQueueRef.current.then(async () => {
              try {
                if (decMsg.kind === "call.offer") {
                  const offeredMediaE2EE = decMsg.mediaE2EE === true;
                  const offeredMediaE2EEVersion = Number(decMsg.mediaE2EEVersion ?? 0);
                  const mediaNegotiation = negotiateMediaE2EE(
                    clientSettingsRef.current.mediaE2EE,
                    offeredMediaE2EE,
                    offeredMediaE2EEVersion,
                  );
                  if (!mediaNegotiation.accepted) {
                    sendEncryptedSignal({ kind: "call.reject", reason: "media_e2ee_unsupported" }, callId, fromUser);
                    if (!pcRef.current) {
                      setCallError("Входящий звонок требует дополнительное E2EE v4, которое этот клиент не включил или не поддерживает.");
                    }
                    return;
                  }
                  const isExistingCall = callId === callIdRef.current || extraPeersRef.current.has(callId) || callStatusRef.current === "connected";
                  if (isExistingCall && mediaNegotiation.enabled !== mediaE2EEForCallRef.current) {
                    sendEncryptedSignal({ kind: "call.reject", reason: "media_e2ee_mismatch" }, callId, fromUser);
                    const extraPeer = extraPeersRef.current.get(callId);
                    if (extraPeer) {
                      try { extraPeer.pc.close(); } catch {}
                      extraPeersRef.current.delete(callId);
                    } else {
                      setCallError("Дополнительное E2EE собеседника не совпадает с режимом текущего звонка.");
                      cleanupCall(true);
                    }
                    return;
                  }
                  if (clientSettingsRef.current.callNotifyMode === "never" && !pcRef.current) {
                    sendEncryptedSignal({ kind: "call.reject" }, callId, fromUser);
                    return;
                  }
                  if (!pcRef.current) {
                    setCallStatus("ringing");
                    setIncomingCall({
                      callId,
                      fromUserId: fromUser,
                      fromDeviceId: fromDev,
                      sdp: String(decMsg.sdp),
                      sdpType: (decMsg.sdpType as RTCSdpType) || "offer",
                      video: Boolean(decMsg.video),
                      mediaE2EE: mediaNegotiation.enabled,
                      mediaE2EEVersion: mediaNegotiation.enabled ? MEDIA_E2EE_PROTOCOL_VERSION : 0,
                    });
                    if (clientSettingsRef.current.callSounds) soundManager.startRingtone();
                    if (document.hidden || !document.hasFocus()) {
                      showBrowserNotification("Входящий звонок HyperCord", "Ответьте во вкладке HyperCord", "call");
                    }
                  } else if (callStatusRef.current === "calling" && peerUserIdRef.current === fromUser && callId !== callIdRef.current) {
                    if (sess.userId > fromUser) {
                      logger.info("RTC", "Glare detected: yielding to incoming offer and auto-connecting", { callId });
                      soundManager.stopRingtone();
                      callIdRef.current = callId;
                      mediaE2EEForCallRef.current = mediaNegotiation.enabled;
                      setIncomingCall(null);
                      setCallStatus("connected");
                      setCallConnectedAt(Date.now());
                      await pcRef.current.setRemoteDescription({ type: decMsg.sdpType as RTCSdpType, sdp: String(decMsg.sdp) });
                      applyE2EEPreferencesToVideoTransceivers(pcRef.current);
                      await flushPendingIce(pcRef.current, callId);
                      const ans = await pcRef.current.createAnswer();
                      await pcRef.current.setLocalDescription(ans);
                      sendEncryptedSignal({ kind: "call.answer", sdp: ans.sdp, sdpType: ans.type });
                      if (clientSettingsRef.current.callSounds) soundManager.playCallConnected();
                    }
                  } else if (callId !== callIdRef.current && callStatusRef.current === "connected") {
                    logger.info("RTC", "Already in call — adding incoming caller to active call", { fromUser, callId });
                    const epc = await initPeerConnection();
                    extraPeersRef.current.set(callId, { pc: epc, callId, userId: fromUser });
                    epc.onicecandidate = (ev) => {
                      if (ev.candidate) {
                        sendEncryptedSignal(
                          { kind: "ice.candidate", candidate: ev.candidate.candidate, sdpMid: ev.candidate.sdpMid, sdpMLineIndex: ev.candidate.sdpMLineIndex },
                          callId,
                          fromUser
                        );
                      }
                    };
                    if (localStream) {
                      for (const t of localStream.getTracks()) {
                        const s = epc.addTrack(t, localStream);
                        attachMediaE2EE(s, "encode");
                      }
                    }
                    if (screenStreamRef.current) {
                      for (const t of screenStreamRef.current.getTracks()) {
                        const s = epc.addTrack(t, screenStreamRef.current);
                        attachMediaE2EE(s, "encode");
                      }
                    }
                    await epc.setRemoteDescription({ type: decMsg.sdpType as RTCSdpType, sdp: String(decMsg.sdp) });
                    applyE2EEPreferencesToVideoTransceivers(epc);
                    await flushPendingIce(epc, callId);
                    const ans = await epc.createAnswer();
                    await epc.setLocalDescription(ans);
                    sendEncryptedSignal({ kind: "call.answer", sdp: ans.sdp, sdpType: ans.type }, callId, fromUser);
                  } else if (callId === callIdRef.current) {
                    if (pcRef.current.signalingState !== "stable") {
                      await pcRef.current.setLocalDescription({ type: "rollback" });
                    }
                    await pcRef.current.setRemoteDescription({ type: decMsg.sdpType as RTCSdpType, sdp: String(decMsg.sdp) });
                    applyE2EEPreferencesToVideoTransceivers(pcRef.current);
                    await flushPendingIce(pcRef.current, callId);
                    const ans = await pcRef.current.createAnswer();
                    await pcRef.current.setLocalDescription(ans);
                    sendEncryptedSignal({ kind: "call.answer", sdp: ans.sdp, sdpType: ans.type });
                    pruneInactiveRemoteStreams(pcRef.current);
                  }
                } else if (decMsg.kind === "call.answer" && callId === callIdRef.current && pcRef.current) {
                  const answerMediaE2EE = mediaE2EEAgreementMatches(
                    mediaE2EEForCallRef.current,
                    decMsg.mediaE2EE === true,
                    Number(decMsg.mediaE2EEVersion ?? 0),
                  );
                  if (!answerMediaE2EE) {
                    setCallError("Собеседник подтвердил несовместимый режим дополнительного шифрования медиапотока.");
                    cleanupCall(true);
                    return;
                  }
                  soundManager.stopRingtone();
                  await pcRef.current.setRemoteDescription({ type: decMsg.sdpType as RTCSdpType, sdp: String(decMsg.sdp) });
                  await flushPendingIce(pcRef.current, callId);
                  if (clientSettingsRef.current.callSounds) soundManager.playCallConnected();
                  setCallStatus("connected");
                  setCallConnectedAt((prev) => prev || Date.now());
                } else if (decMsg.kind === "ice.candidate") {
                  const cand: RTCIceCandidateInit = {
                    candidate: String(decMsg.candidate),
                    sdpMid: decMsg.sdpMid as string | null,
                    sdpMLineIndex: decMsg.sdpMLineIndex as number | null,
                  };
                  const extra = extraPeersRef.current.get(callId);
                  if (extra && extra.pc.remoteDescription) {
                    await extra.pc.addIceCandidate(cand);
                  } else if (callId === callIdRef.current && pcRef.current && pcRef.current.remoteDescription) {
                    await pcRef.current.addIceCandidate(cand);
                  } else {
                    if (!pendingIceRef.current[callId]) pendingIceRef.current[callId] = [];
                    pendingIceRef.current[callId].push(cand);
                  }
                } else if (decMsg.kind === "media.state" && typeof decMsg.mic === "boolean") {
                  if (clientSettingsRef.current.callSounds) {
                    if (decMsg.mic) soundManager.playMicUnmute();
                    else soundManager.playMicMute();
                  }
                } else if (decMsg.kind === "media.state" && decMsg.screen === false) {
                  if (decMsg.stream_id) {
                    setRemoteStreams((prev) => prev.filter((s) => s.id !== decMsg.stream_id));
                  }
                  if (pcRef.current) {
                    pruneInactiveRemoteStreams(pcRef.current);
                  }
                } else if (decMsg.kind === "media.state" && decMsg.cam === false) {
                  setRemoteStreams((prev) =>
                    prev.map((s) => ({
                      id: s.id,
                      stream: new MediaStream(s.stream.getAudioTracks()),
                    }))
                  );
                } else if (
                  (decMsg.kind === "call.hangup" || decMsg.kind === "call.reject") &&
                  (callId === callIdRef.current || callId === incomingCallRef.current?.callId || extraPeersRef.current.has(callId))
                ) {
                  if (decMsg.kind === "call.reject" && decMsg.reason === "media_e2ee_unsupported") {
                    setCallError("Собеседник не поддерживает дополнительное E2EE v4. Обычный звонок остаётся защищён DTLS-SRTP; отключите дополнительное E2EE, чтобы позвонить.");
                  }
                  const extra = extraPeersRef.current.get(callId);
                  if (extra) {
                    try { extra.pc.close(); } catch {}
                    extraPeersRef.current.delete(callId);
                  } else {
                    cleanupCall(false);
                  }
                }
              } catch {}
            });
            break;
          }
        }
        };
      } catch {
        setWsConnected(false);
        scheduleReconnect();
      }
    };

    const forceReconnect = () => {
      if (closed) return;
      const cur = wsRef.current;
      if (cur && (cur.readyState === WebSocket.OPEN || cur.readyState === WebSocket.CONNECTING)) {
        try { cur.close(); } catch {}
      }
      scheduleReconnect();
    };
    forceReconnectRef.current = forceReconnect;

    const probeConnection = (forceImmediate = false) => {
      if (closed) return;
      const cur = wsRef.current;
      if (!cur || cur.readyState !== WebSocket.OPEN) {
        if (!cur || cur.readyState === WebSocket.CLOSED) {
          forceReconnect();
        }
        return;
      }
      const now = Date.now();
      if (!forceImmediate && !shouldProbeConnection(now, lastWsPongRef.current, lastWsProbeRef.current)) {
        return;
      }
      lastWsProbeRef.current = now;
      const before = lastWsPongRef.current;
      try {
        cur.send(JSON.stringify({ t: "ping", ts: Math.floor(now / 1000) }));
      } catch {
        forceReconnect();
        return;
      }
      if (probeTimer) clearTimeout(probeTimer);
      probeTimer = setTimeout(() => {
        if (!closed && lastWsPongRef.current <= before && wsRef.current === cur) {
          forceReconnect();
        }
      }, WS_PROBE_TIMEOUT_MS);
    };

    keepaliveTimer = setInterval(() => {
      if (closed) return;
      const cur = wsRef.current;
      if (!cur || cur.readyState !== WebSocket.OPEN) return;
      const now = Date.now();
      if (now - lastWsPongRef.current > WS_IDLE_TIMEOUT_MS) {
        forceReconnect();
        return;
      }
      lastWsProbeRef.current = now;
      try {
        cur.send(JSON.stringify({ t: "ping", ts: Math.floor(now / 1000) }));
      } catch {
        forceReconnect();
      }
    }, WS_KEEPALIVE_INTERVAL_MS);

    const onWake = () => {
      if (!document.hidden) probeConnection(false);
    };
    const onOnline = () => {
      probeConnection(true);
    };
    window.addEventListener("online", onOnline);
    window.addEventListener("focus", onWake);
    document.addEventListener("visibilitychange", onWake);
    const wAny = window as unknown as { __hcOnAppForeground?: () => void };
    const prevFg = wAny.__hcOnAppForeground;
    wAny.__hcOnAppForeground = () => {
      prevFg?.();
      probeConnection(true);
    };

    void connect();
    return () => {
      closed = true;
      forceReconnectRef.current = null;
      if (reconnectTimer) clearTimeout(reconnectTimer);
      if (keepaliveTimer) clearInterval(keepaliveTimer);
      if (probeTimer) clearTimeout(probeTimer);
      window.removeEventListener("online", onOnline);
      window.removeEventListener("focus", onWake);
      document.removeEventListener("visibilitychange", onWake);
      wAny.__hcOnAppForeground = prevFg;
      wsRef.current?.close();
    };
  }, [session?.token, session?.deviceId]);

  const waitForCaptcha = useCallback(async (challengeId: string): Promise<string> => {
    const deadline = Date.now() + 4 * 60 * 1000;
    while (Date.now() < deadline) {
      const status = await apiFetch("/api/auth/captcha/status", {
        method: "POST",
        body: JSON.stringify({ challenge_id: challengeId }),
      }, "");
      if (status.completed === true && typeof status.captcha_grant === "string") {
        return status.captcha_grant;
      }
      await new Promise((resolve) => setTimeout(resolve, 2000));
    }
    throw new Error("Время проверки истекло. Повторите вход.");
  }, [apiFetch]);

  const rethrowCaptchaRequired = (error: unknown): boolean => {
    if (typeof error === "object" && error !== null && "data" in error) {
      const data = (error as { data?: Record<string, unknown> }).data;
      if (data?.captcha_required === true) throw error;
    }
    return false;
  };

  // Auth handlers
  const handleStartSetup = async (setupToken: string, username: string, captchaGrant?: string) => {
    setAuthError(null);
    try {
      const deviceId = getTabDeviceId();
      const roomKey = randomBytes(32);
      const kek = randomBytes(32);
      const kekB64 = b64uEncode(kek);
      const bundle = generateBundle(roomKey);
      const encB = encryptBundle(bundle, kek);
      const idPub = identityPublicKey(bundle);
      const sealedRoomKey = sealRoomKey(roomKey, idPub);
      const res = await apiFetch("/api/setup", {
        method: "POST",
        body: JSON.stringify({
          setup_token: setupToken, username, device_id: deviceId,
          device_name: "Web Browser", bundle_version: 1, sync_key: kekB64,
          auth_pubkey: b64uEncode(authPublicKey(bundle)), identity_pubkey: b64uEncode(idPub),
          enc_key_bundle: encB, encrypted_room_key: sealedRoomKey, captcha_grant: captchaGrant,
        }),
      });
      setPendingTotp({ username, secret: res.totp_secret, uri: res.otpauth_uri, deviceId, kekB64, bundle });
    } catch (e) {
      rethrowCaptchaRequired(e);
      setAuthError((e as Error).message);
    }
  };

  const handleStartRegister = async (inviteCode: string, username: string, captchaGrant?: string) => {
    setAuthError(null);
    try {
      const deviceId = getTabDeviceId();
      const kek = randomBytes(32);
      const kekB64 = b64uEncode(kek);
      const bundle = generateBundle();
      const encB = encryptBundle(bundle, kek);
      const res = await apiFetch("/api/register", {
        method: "POST",
        body: JSON.stringify({
          invite_code: inviteCode, username, device_id: deviceId,
          device_name: "Web Browser", bundle_version: 1, sync_key: kekB64,
          auth_pubkey: b64uEncode(authPublicKey(bundle)),
          identity_pubkey: b64uEncode(identityPublicKey(bundle)), enc_key_bundle: encB, captcha_grant: captchaGrant,
        }),
      });
      setPendingTotp({ username, secret: res.totp_secret, uri: res.otpauth_uri, deviceId, kekB64, bundle });
    } catch (e) {
      rethrowCaptchaRequired(e);
      setAuthError((e as Error).message);
    }
  };

  const handleVerifyTotp = async (code: string, captchaGrant?: string) => {
    if (!pendingTotp) return;
    setAuthError(null);
    try {
      const res = await apiFetch("/api/auth/verify-totp", {
        method: "POST",
        body: JSON.stringify({ username: pendingTotp.username, device_id: pendingTotp.deviceId, device_name: "Web Browser", code, captcha_grant: captchaGrant }),
      });
      const sess: SessionData = {
        token: res.session_token, userId: res.user_id, username: res.username,
        role: res.role, deviceId: res.device_id, kekB64: pendingTotp.kekB64,
        bundleVersion: Number(res.bundle_version || 1), bundle: pendingTotp.bundle,
      };
      setPendingTotp(null);
      persistSession(sess);
    } catch (e) {
      rethrowCaptchaRequired(e);
      setAuthError((e as Error).message);
    }
  };

  const handleLogin = async (username: string, code: string, captchaGrant?: string) => {
    setAuthError(null);
    try {
      let deviceId = getTabDeviceId();
      // eslint-disable-next-line @typescript-eslint/no-explicit-any
      let res: Record<string, any>;
      try {
        res = await apiFetch("/api/auth/login-totp", {
          method: "POST",
          body: JSON.stringify({ username, device_id: deviceId, device_name: "Web Browser", code, captcha_grant: captchaGrant }),
        });
      } catch (err) {
        if ((err as { status?: number })?.status === 403 && /device is not available/i.test((err as Error).message || "")) {
          deviceId = safeUUID();
          try { sessionStorage.setItem("hc_tab_device_id", deviceId); } catch {}
          res = await apiFetch("/api/auth/login-totp", {
            method: "POST",
            body: JSON.stringify({ username, device_id: deviceId, device_name: "Web Browser", code, captcha_grant: captchaGrant }),
          });
        } else {
          throw err;
        }
      }
      const bundle = decryptLegacyLoginBundle(res.enc_key_bundle, res.sync_key as string | undefined);

      persistSession({
        token: res.session_token, userId: res.user_id, username: res.username,
        role: res.role, deviceId: res.device_id, kekB64: String(res.sync_key || ""),
        bundleVersion: Number(res.bundle_version || 1), bundle,
      });
      if (res.totp_reset_required) {
        try {
          const setupRes = await apiFetch("/api/users/me/totp/setup", { method: "POST" }, res.session_token);
          setTotpResetPrompt({ secret: setupRes.totp_secret, uri: setupRes.otpauth_uri, code: "" });
        } catch {}
      }
    } catch (e) {
      rethrowCaptchaRequired(e);
      setAuthError((e as Error).message);
    }
  };

  // Messaging & Files
  const sendTextMessage = async (textToSend: string) => {
    const trimmed = textToSend.trim();
    if (!trimmed || !session) return;

    if (trimmed === "/pee" || trimmed === "/doodoo" || trimmed === "/megadoodoo" || trimmed === "/goyda") {
      const effect = trimmed.slice(1);
      sendWsEvent(wsRef.current, "fx.trigger", { effect, channel_id: activeChannelId });
      return;
    }
    if (trimmed === "/music" || trimmed === "/player") {
      setShowMediaPlayer((v) => !v);
      return;
    }
    if (trimmed === "/clear") {
      composerRef.current?.clear();
      return;
    }
    if (trimmed === "/cipher") {
      if (!currentRoomKey) {
        setCallError("Нет ключа комнаты для расчёта отпечатка.");
        return;
      }
      const emojis = await computeEmojiFingerprint(currentRoomKey.key);
      setCipherEmojis(emojis);
      return;
    }
    if (trimmed === "/soundpad") {
      setShowSoundpad(true);
      return;
    }
    if (trimmed === "/board") {
      setShowBoard(true);
      return;
    }
    if (trimmed === "/kanban" || trimmed === "/tasks") {
      setShowKanban(true);
      return;
    }
    let isSilentMsg = silentSend;
    let finalText = trimmed === "/shrug" ? "¯\\_(ツ)_/¯" : trimmed;
    if (trimmed.startsWith("/silent ")) {
      isSilentMsg = true;
      finalText = trimmed.slice(8).trim();
      if (!finalText) return;
    }
    if (trimmed.startsWith("/todo ")) {
      const rawBody = trimmed.slice(6).trim();
      const parts = rawBody.split(/\s*\|\s*|\n/).map((s) => s.trim()).filter(Boolean);
      if (parts.length > 0) {
        const title = parts.length > 1 ? parts[0] : "Список задач";
        const items = parts.length > 1 ? parts.slice(1) : parts;
        finalText = `📋TODO:::${title}:::${items.join("|||")}`;
      }
    }

    if (!currentRoomKey) {
      alert("Нет ключа комнаты. Если вы админ, нажмите «Перевыпустить ключ комнаты» в Настройках.");
      return;
    }
    if (editingMsg) {
      const epochKeyB64 = session.bundle.room_keys[String(editingMsg.key_epoch)];
      if (!epochKeyB64) {
        alert("Нет ключа комнаты для эпохи этого сообщения.");
        return;
      }
      const { ciphertext, nonce } = encryptMessage(
        b64uDecode(epochKeyB64),
        editingMsg.message_id,
        editingMsg.sender_device_id || session.deviceId,
        editingMsg.key_epoch,
        { text: finalText, ...(editingMsg.reply_to ? { reply_to: editingMsg.reply_to } : {}) }
      );
      if (!sendWsEvent(wsRef.current, "msg.edit", { message_id: editingMsg.message_id, ciphertext, nonce })) {
        forceReconnectRef.current?.();
        alert("Нет соединения с сервером. Попробуйте сохранить чуть позже.");
        return;
      }
      setMessages((prev) =>
        prev.map((m) => (m.message_id === editingMsg.message_id ? { ...m, text: finalText, edited_at: Math.floor(Date.now() / 1000) } : m))
      );
      setEditingMsg(null);
      return;
    }

    const msgId = safeUUID();
    const nowSec = Math.floor(Date.now() / 1000);
    const { ciphertext, nonce } = encryptMessage(currentRoomKey.key, msgId, session.deviceId, currentRoomKey.epoch, {
      text: finalText,
      ...(replyingTo ? { reply_to: replyingTo.message_id } : {}),
    });
    const outboxItem: OutboxItem = {
      message_id: msgId,
      channel_id: activeChannelId,
      key_epoch: currentRoomKey.epoch,
      ciphertext,
      nonce,
      silent: isSilentMsg,
      text: finalText,
      reply_to: replyingTo?.message_id,
      created_at: nowSec,
      sender_user_id: session.userId,
      sender_device_id: session.deviceId,
    };
    persistOutbox([...outboxRef.current, outboxItem]);
    if (
      messagesRef.current.filter((message) => message.channel_id === activeChannelId).length >=
      MAX_CHAT_MESSAGES_PER_CHANNEL
    ) {
      setHasMoreByChannel((prev) => ({ ...prev, [activeChannelId]: true }));
    }
    setMessages((prev) => [
      ...prev,
      {
        seq: 0,
        message_id: msgId,
        channel_id: activeChannelId,
        sender_user_id: session.userId,
        sender_device_id: session.deviceId,
        key_epoch: currentRoomKey.epoch,
        text: finalText,
        reply_to: replyingTo?.message_id,
        created_at: nowSec,
        silent: isSilentMsg,
        delivery_status: "sending",
      },
    ]);
    const ws = wsRef.current;
    if (!ws || ws.readyState !== WebSocket.OPEN) {
      forceReconnectRef.current?.();
    }
    sendOutboxItemOverWs(ws, outboxItem);
    setReplyingTo(null);
    setTimeout(() => messagesEndRef.current?.scrollIntoView({ behavior: "smooth" }), 50);
  };

  const uploadEncryptedFile = async (file: File, caption = ""): Promise<boolean> => {
    if (!session || !currentRoomKey) {
      setCallError("Нет активного ключа комнаты для отправки файла.");
      return false;
    }
    const uploadSession = session;
    const roomKey = currentRoomKey;
    const channelId = activeChannelId;
    const normalizedName = normalizeAttachmentFileName(file.name, file.type);
    const messageText = formatFileMessageText(normalizedName, caption);
    const replyTargetId = replyingTo?.message_id;
    const isSilentMsg = silentSend;
    setUploadingFile(true);
    let fileKey: Uint8Array | undefined;
    let cleanupBlobId: string | undefined;
    try {
      fileKey = randomBytes(32);
      const fileId = safeUUID();
      const chunkCount = fileV2ChunkCount(file.size);
      const encryptedSize = fileV2EncryptedSize(file.size);
      const created = await apiFetch(
        "/api/files",
        {
          method: "POST",
          body: JSON.stringify({
            size: encryptedSize,
            chunk_count: chunkCount,
          }),
        },
        uploadSession.token,
      );
      const uploadId = created.upload_id;
      if (!isValidFileTransferBlobId(uploadId)) {
        throw new Error("Server returned an invalid upload id.");
      }
      cleanupBlobId = uploadId;

      await uploadFileV2Chunks(
        file,
        fileKey,
        fileId,
        async (chunkIndex, packet) => {
          const response = await fetch(
            `/api/files/${uploadId}/chunks/${chunkIndex}`,
            {
              method: "PUT",
              headers: {
                Authorization: `Bearer ${uploadSession.token}`,
                "Content-Type": "application/octet-stream",
              },
              body: packet as unknown as BodyInit,
            },
          );
          if (!response.ok) {
            const detail = await readResponseTextBounded(response, 512);
            throw new Error(
              `File chunk upload failed (${response.status}): ${detail}`,
            );
          }
        },
      );

      const completed = await apiFetch(
        `/api/files/${uploadId}/complete`,
        { method: "POST" },
        uploadSession.token,
      );
      const blobId = completed.blob_id;
      if (!isValidFileTransferBlobId(blobId) || blobId !== uploadId) {
        throw new Error("Server returned an invalid completed blob id.");
      }
      cleanupBlobId = blobId;

      const latestRoomKey = currentRoomKeyRef.current;
      if (!latestRoomKey?.key || hasP2PRoomKeyChanged(roomKey, latestRoomKey)) {
        throw new Error("Room key changed while the file was uploading.");
      }
      const msgId = safeUUID();
      const { ciphertext, nonce } = encryptMessage(
        roomKey.key,
        msgId,
        uploadSession.deviceId,
        roomKey.epoch,
        {
          text: messageText,
          ...(replyTargetId ? { reply_to: replyTargetId } : {}),
          file_blob_id: blobId,
          file_name: normalizedName,
          file_size: file.size,
          file_key: b64uEncode(fileKey),
          file_encryption_version: 2,
          file_id: fileId,
          file_chunk_size: FILE_V2_PLAIN_CHUNK_BYTES,
          file_chunk_count: chunkCount,
        },
      );
      let ws = wsRef.current;
      if (!ws || ws.readyState !== WebSocket.OPEN) {
        forceReconnectRef.current?.();
        const deadline = Date.now() + 4_000;
        while (Date.now() < deadline) {
          await new Promise((r) => setTimeout(r, 150));
          ws = wsRef.current;
          if (ws && ws.readyState === WebSocket.OPEN) break;
        }
      }
      if (!ws || ws.readyState !== WebSocket.OPEN) {
        throw new Error("Соединение с сервером потеряно — повторите отправку.");
      }
      try {
        await sendWebSocketMessageWithAck(
          ws,
          "msg.send",
          {
            message_id: msgId,
            channel_id: channelId,
            key_epoch: roomKey.epoch,
            ciphertext,
            nonce,
            ...(isSilentMsg ? { silent: true } : {}),
          },
          msgId,
          15_000,
          uploadSession.deviceId,
          channelId,
        );
      } catch (error) {
        if (error instanceof WebSocketDeliveryUncertainError) {
          // The server may have committed msg.send. Keep the blob to avoid a
          // persisted message pointing at a file deleted after a lost ACK.
          cleanupBlobId = undefined;
        }
        throw error;
      }
      cleanupBlobId = undefined;
      if (replyTargetId) setReplyingTo(null);
      return true;
    } catch (error) {
      if (cleanupBlobId) {
        try {
          await apiFetch(
            `/api/files/${cleanupBlobId}`,
            { method: "DELETE" },
            uploadSession.token,
          );
        } catch {}
      }
      setCallError(error instanceof Error ? error.message : "Не удалось отправить файл.");
      return false;
    } finally {
      fileKey?.fill(0);
      setUploadingFile(false);
    }
  };

  const fetchDecryptedFile = useCallback(
    async (
      m: ChatMessage,
      maxBytes = 256 * 1024 * 1024,
    ): Promise<Uint8Array | null> => {
      if (!session || !m.file_blob_id || !m.file_key) return null;
      if (!isValidFileTransferBlobId(m.file_blob_id)) {
        throw new Error("Invalid file blob identifier.");
      }
      const fileKey = b64uDecode(m.file_key);
      try {
        const res = await fetch(`/api/files/${m.file_blob_id}`, {
          headers: { Authorization: `Bearer ${session.token}` },
        });
        if (res.status === 404) {
          await cancelResponseBody(res.body);
          setDeletedBlobIds((prev) => new Set(prev).add(m.file_blob_id!));
          return null;
        }
        if (!res.ok || !res.body) {
          await cancelResponseBody(res.body);
          return null;
        }

        if (m.file_encryption_version === 2) {
          const metadata: FileTransferV2Metadata = {
            fileId: m.file_id || "",
            fileSize: m.file_size ?? -1,
            chunkCount: m.file_chunk_count ?? -1,
            chunkSize: m.file_chunk_size ?? -1,
          };
          if (metadata.fileSize > maxBytes) {
            await cancelResponseBody(res.body);
            return null;
          }
          return await decryptFileV2ToBytes(
            res.body,
            fileKey,
            metadata,
            maxBytes,
          );
        }
        if (
          m.file_encryption_version !== undefined &&
          m.file_encryption_version !== 1
        ) {
          await cancelResponseBody(res.body);
          throw new Error("Unsupported file encryption version.");
        }
        if (m.file_size !== undefined && m.file_size > maxBytes) {
          await cancelResponseBody(res.body);
          return null;
        }
        const expectedEncryptedSize =
          m.file_size === undefined ? undefined : m.file_size + 40;
        const encrypted = await readReadableStreamBounded(
          res.body,
          maxBytes + 40,
          expectedEncryptedSize,
        );
        try {
          const plain = decryptFileBytes(fileKey, encrypted);
          if (m.file_size !== undefined && plain.length !== m.file_size) {
            plain.fill(0);
            throw new Error("Decrypted file size does not match metadata.");
          }
          return plain;
        } finally {
          encrypted.fill(0);
        }
      } finally {
        fileKey.fill(0);
      }
    },
    [session],
  );

  const saveFileAs = async (m: ChatMessage) => {
    if (!session || !m.file_blob_id || !m.file_key) return;
    if (!isValidFileTransferBlobId(m.file_blob_id)) {
      throw new Error("Invalid file blob identifier.");
    }
    const filename = sanitizeP2PFilename(m.file_name || "file.bin");
    type SaveWritable = {
      write: (data: Blob | BufferSource) => Promise<void>;
      close: () => Promise<void>;
      abort?: () => Promise<void>;
    };
    type SaveHandle = { createWritable: () => Promise<SaveWritable> };
    const pickerWindow = window as unknown as {
      showSaveFilePicker?: (opts?: { suggestedName?: string }) => Promise<SaveHandle>;
    };
    const androidBridge = getAndroidBridge() as
      | (ReturnType<typeof getAndroidBridge> & {
          saveBase64File?: (
            capabilityToken: string,
            name: string,
            mime: string,
            b64: string,
          ) => boolean | void;
        })
      | null;
    const nativeDownloadToken = (
      window as unknown as { __hcNativeDownloadToken?: string }
    ).__hcNativeDownloadToken;

    if (
      m.file_encryption_version === 2 &&
      typeof pickerWindow.showSaveFilePicker === "function"
    ) {
      const fileKey = b64uDecode(m.file_key);
      let writable: SaveWritable | undefined;
      try {
        // Request the destination while the click's user activation is still valid.
        const handle = await pickerWindow.showSaveFilePicker({
          suggestedName: filename,
        });
        writable = await handle.createWritable();
        const response = await fetch(`/api/files/${m.file_blob_id}`, {
          headers: { Authorization: `Bearer ${session.token}` },
        });
        if (response.status === 404) {
          await cancelResponseBody(response.body);
          setDeletedBlobIds((prev) => new Set(prev).add(m.file_blob_id!));
          await writable.abort?.();
          return;
        }
        if (!response.ok || !response.body) {
          await cancelResponseBody(response.body);
          throw new Error(`File download failed (${response.status}).`);
        }
        const metadata: FileTransferV2Metadata = {
          fileId: m.file_id || "",
          fileSize: m.file_size ?? -1,
          chunkCount: m.file_chunk_count ?? -1,
          chunkSize: m.file_chunk_size ?? -1,
        };
        for await (const plain of decryptFileV2Stream(
          response.body,
          fileKey,
          metadata,
        )) {
          try {
            await writable.write(plain as unknown as BufferSource);
          } finally {
            plain.fill(0);
          }
        }
        await writable.close();
        writable = undefined;
        return;
      } catch (error) {
        try {
          await writable?.abort?.();
        } catch {}
        if ((error as Error)?.name === "AbortError") return;
        throw error;
      } finally {
        fileKey.fill(0);
      }
    }

    let handle: SaveHandle | undefined;
    if (typeof pickerWindow.showSaveFilePicker === "function") {
      try {
        handle = await pickerWindow.showSaveFilePicker({
          suggestedName: filename,
        });
      } catch (error) {
        if ((error as Error)?.name === "AbortError") return;
        throw error;
      }
    }

    // The legacy Android bridge copies base64 into native memory; cap that path.
    // Prefer the Web Share API for larger mobile files instead of risking a WebView OOM.
    const mobileBridge = typeof androidBridge?.saveBase64File === "function";
    let canShareFiles = false;
    try {
      canShareFiles =
        typeof navigator.share === "function" &&
        typeof File === "function" &&
        (!navigator.canShare || navigator.canShare({ files: [new File([], "probe.bin")] }));
    } catch {
      canShareFiles = false;
    }
    const maxBytes = mobileBridge
      ? canShareFiles
        ? 64 * 1024 * 1024
        : ANDROID_NATIVE_SAVE_MAX_BYTES
      : 256 * 1024 * 1024;
    const bytes = await fetchDecryptedFile(m, maxBytes);
    if (!bytes) {
      if (m.file_size !== undefined && m.file_size > maxBytes) {
        alert(
          `Для скачивания файлов больше ${Math.floor(maxBytes / (1024 * 1024))} МиБ используйте браузер с потоковой записью или нативный клиент.`,
        );
      }
      return;
    }
    try {
      if (
        androidBridge?.saveBase64File &&
        nativeDownloadToken &&
        bytes.length <= ANDROID_NATIVE_SAVE_MAX_BYTES
      ) {
        let binary = "";
        let encoded: string | null = null;
        try {
          const parts: string[] = [];
          const chunk = 0x8000;
          for (let i = 0; i < bytes.length; i += chunk) {
            parts.push(String.fromCharCode(...bytes.subarray(i, i + chunk)));
          }
          binary = parts.join("");
          encoded = btoa(binary);
          binary = "";
          // Older Android builds returned void after a successful save. Treat only
          // an explicit false from the bounded bridge as a request to use fallback.
          if (
            androidBridge.saveBase64File(
              nativeDownloadToken,
              filename,
              "application/octet-stream",
              encoded,
            ) !== false
          ) {
            return;
          }
        } catch {
          // Fall through to the browser download/share path if the bridge is unavailable.
        } finally {
          binary = "";
          encoded = null;
        }
      }

      const blob = new Blob([bytes as unknown as BlobPart]);
      if (handle) {
        const writable = await handle.createWritable();
        try {
          await writable.write(blob);
          await writable.close();
        } catch (error) {
          try {
            await writable.abort?.();
          } catch {}
          throw error;
        }
        return;
      }

      if (
        typeof navigator !== "undefined" &&
        typeof navigator.share === "function" &&
        typeof File === "function"
      ) {
        try {
          const file = new File([blob], filename, {
            type: "application/octet-stream",
          });
          if (!navigator.canShare || navigator.canShare({ files: [file] })) {
            await navigator.share({ files: [file], title: filename });
            return;
          }
        } catch (error) {
          if ((error as Error)?.name === "AbortError") return;
        }
      }

      const url = URL.createObjectURL(blob);
      const anchor = document.createElement("a");
      anchor.href = url;
      anchor.download = filename;
      anchor.style.display = "none";
      document.body.appendChild(anchor);
      anchor.click();
      document.body.removeChild(anchor);
      setTimeout(() => URL.revokeObjectURL(url), 60_000);
    } finally {
      bytes.fill(0);
    }
  };

  const jumpToMessage = (id: string, targetChannelId?: string) => {
    const scrollAndHighlight = async () => {
      const scrolled =
        await virtualizedMessageListRef.current?.scrollToMessage(id);
      if (!scrolled) return false;
      setHighlightedId(id);
      setTimeout(
        () => setHighlightedId((current) => (current === id ? null : current)),
        2000,
      );
      return true;
    };
    if (targetChannelId && targetChannelId !== activeChannelRef.current) {
      setActiveChannelId(targetChannelId);
      setShowFilesDrawer(false);
      loadChannelMessages(targetChannelId, 0)
        .then(() => {
          setTimeout(async () => {
            if (!(await scrollAndHighlight())) {
              setTimeout(() => void scrollAndHighlight(), 250);
            }
          }, 120);
        })
        .catch(() => {});
      return;
    }
    void scrollAndHighlight();
  };

  const memberMap = useMemo(
    () => Object.fromEntries(members.map((m) => [m.user_id, m])),
    [members],
  );
  const msgMap = useMemo(
    () => Object.fromEntries(messages.map((m) => [m.message_id, m])),
    [messages],
  );
  const channelMsgs = useMemo(
    () => messages.filter((m) => m.channel_id === activeChannelId),
    [messages, activeChannelId],
  );
  const pinnedMsgs = useMemo(
    () => channelMsgs.filter((m) => m.pinned),
    [channelMsgs],
  );
  const deferredSearchQuery = useDeferredValue(searchQuery);
  const normalizedSearchQuery = deferredSearchQuery.trim().toLowerCase();
  const searchMatches = useMemo(
    () =>
      normalizedSearchQuery
        ? channelMsgs.filter((m) =>
            m.text.toLowerCase().includes(normalizedSearchQuery),
          )
        : [],
    [channelMsgs, normalizedSearchQuery],
  );
  const pendingSearchJumpRef = useRef(false);
  const jumpToMessageRef = useRef(jumpToMessage);
  jumpToMessageRef.current = jumpToMessage;
  useEffect(() => {
    if (
      !pendingSearchJumpRef.current ||
      deferredSearchQuery !== searchQuery
    ) {
      return;
    }
    pendingSearchJumpRef.current = false;
    const latestMatch = searchMatches[searchMatches.length - 1];
    if (latestMatch) jumpToMessageRef.current(latestMatch.message_id);
  }, [deferredSearchQuery, searchMatches, searchQuery]);
  const filteredMsgs = channelMsgs;
  const availableDays = useMemo(
    () => new Set(channelMsgs.map((m) => dayKeyFromUnix(m.created_at))),
    [channelMsgs],
  );

  if (!session) {
    return (
      <OnboardingView
        error={authError}
        pendingTotp={pendingTotp}
        onLogin={handleLogin}
        onStartRegister={handleStartRegister}
        onStartSetup={handleStartSetup}
        onVerifyTotp={handleVerifyTotp}
        onCompleteCaptcha={waitForCaptcha}
        onCancelTotp={() => {
          setPendingTotp(null);
          setAuthError(null);
        }}
      />
    );
  }

  const lastMessageAt = messages.length > 0 ? messages[messages.length - 1].created_at : 0;
  const typingNames = getActiveTypingUserIds(typingState, activeChannelId, session.userId, typingNowMs).map(
    (uid) => memberMap[uid]?.username || uid,
  );

  return (
    <div
      onContextMenu={(e) => {
        const tag = (e.target as HTMLElement)?.tagName;
        if (tag !== "INPUT" && tag !== "TEXTAREA") {
          e.preventDefault();
        }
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
        if (e.dataTransfer?.types?.includes("Files")) {
          e.preventDefault();
        }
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
          await uploadEncryptedFile(f);
        }
      }}
    >
      {fullscreenStream && (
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
              const dist = Math.hypot(dx, dy);
              const nextZoom = Math.max(1, Math.min(4, +(g.origZoom * (dist / g.startDist)).toFixed(2)));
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
            <VideoTile stream={fullscreenStream} mirror={false} muted={true} label="Полноэкранный режим" />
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
              onClick={() => { setFsZoom(1); setFsPan({ x: 0, y: 0 }); }}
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
              onClick={() => { setFsZoom(1); setFsPan({ x: 0, y: 0 }); setFullscreenStream(null); }}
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
        showReconnectingBanner={showReconnectingBanner}
        mobileMenuOpen={mobileMenuOpen}
        sidebarSide={sidebarSide}
        sidebarWidth={sidebarWidth}
        sidebarOrder={sidebarOrder}
        dragSection={dragSection}
        myPresenceStatus={myPresenceStatus}
        channels={channels}
        activeChannelId={activeChannelId}
        unreadByChannel={unreadByChannel}
        members={members}
        callStatus={callStatus}
        lastMessageAt={lastMessageAt}
        petScared={peeActive || doodooActive || megadoodooActive}
        pingMs={pingMs}
        serverLoadHigh={Boolean(serverMetrics?.load_high)}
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
        onPresenceChange={(st) => {
          setMyPresenceStatus(st);
          sendWsEvent(wsRef.current, "presence.status", { status: st });
        }}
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
            await apiFetch("/api/channels", { method: "POST", body: JSON.stringify({ name: name.trim() }) });
            await refreshChannels();
          }
        }}
        onSelectChannel={(channelId) => {
          setActiveChannelId(channelId);
          setUnreadBelow(0);
          setUnreadByChannel((prev) => ({ ...prev, [channelId]: 0 }));
          isAtBottomRef.current = true;
          setIsAtBottom(true);
          bcRef.current?.postMessage({ type: "channel", channelId });
          loadChannelMessages(channelId, 0).catch(() => {});
          setTimeout(() => {
            if (feedRef.current) feedRef.current.scrollTop = feedRef.current.scrollHeight;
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
          const res = await apiFetch("/api/invites", { method: "POST" });
          setInviteModalCode(res.invite_code);
        }}
        onOpenProfile={(m) => setProfileModalUser(m)}
        onStartCall={(uid, video) => void startCall(uid, video)}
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

      {/* Main Column */}
      <main className="relative flex flex-1 flex-col min-w-0">
        {showReconnectingBanner && (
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
        {/* Call Error / Warning Banner */}
        {callError && (
          <div data-testid="call-error-banner" className="flex items-center justify-between bg-amber-600/90 px-4 py-1.5 text-xs text-white">
            <span>{callError}</span>
            <button onClick={() => setCallError(null)} className="ml-2 rounded p-0.5 hover:bg-black/20">
              <X className="h-3.5 w-3.5" />
            </button>
          </div>
        )}

        {/* Centered Incoming Call Modal */}
        {incomingCall && (
          <div data-testid="incoming-call-banner" className="fixed inset-0 z-50 flex items-center justify-center bg-black/65 backdrop-blur-xs p-4">
            <div className="w-80 rounded-2xl border border-zinc-700 bg-[#2b2d31] p-6 text-center shadow-2xl">
              <div
                style={{ backgroundColor: memberMap[incomingCall.fromUserId]?.avatar_color || "#5865F2" }}
                className="mx-auto mb-3 flex h-20 w-20 items-center justify-center overflow-hidden rounded-full text-3xl font-bold text-white ring-4 ring-indigo-500 animate-pulse"
              >
                {memberMap[incomingCall.fromUserId]?.avatar_url ? (
                  <img src={memberMap[incomingCall.fromUserId]?.avatar_url} alt="" className="h-full w-full object-cover" />
                ) : (
                  (memberMap[incomingCall.fromUserId]?.display_name || memberMap[incomingCall.fromUserId]?.username || "?")[0]?.toUpperCase()
                )}
              </div>
              <div className="text-base font-bold text-white">
                {memberMap[incomingCall.fromUserId]?.display_name || memberMap[incomingCall.fromUserId]?.username || "Участник"}
              </div>
              <div className="mt-1 text-xs text-zinc-400">
                {incomingCall.video ? "Входящий видеозвонок..." : "Входящий аудиозвонок..."}
              </div>
              <div className="mt-5 flex items-center justify-center gap-3">
                <button
                  data-testid="accept-audio-call"
                  onClick={() => acceptCall(false)}
                  title="Принять (Аудио)"
                  className="flex h-12 w-12 items-center justify-center rounded-full bg-emerald-500 text-white shadow-lg hover:bg-emerald-400"
                >
                  <Phone className="h-5 w-5" />
                </button>
                <button
                  data-testid="accept-video-call"
                  onClick={() => acceptCall(true)}
                  title="Принять (Видео)"
                  className="flex h-12 w-12 items-center justify-center rounded-full bg-sky-500 text-white shadow-lg hover:bg-sky-400"
                >
                  <Video className="h-5 w-5" />
                </button>
                <button
                  data-testid="reject-call"
                  onClick={rejectCall}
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
          channelName={channels.find((c) => c.channel_id === activeChannelId)?.name || "общий"}
          showMediaPlayer={showMediaPlayer}
          showFilesDrawer={showFilesDrawer}
          pinnedCount={pinnedMsgs.length}
          searchQuery={searchQuery}
          searchMatchCount={searchMatches.length}
          searchMatchIdx={searchMatchIdx}
          onOpenMobileMenu={() => setMobileMenuOpen((v) => !v)}
          onToggleMediaPlayer={() => setShowMediaPlayer((v) => !v)}
          onToggleFilesDrawer={() => setShowFilesDrawer((v) => !v)}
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
            jumpToMessage(searchMatches[searchMatches.length - 1 - nextIdx].message_id);
          }}
          onSearchNext={() => {
            if (searchMatches.length === 0) return;
            const nextIdx = (searchMatchIdx - 1 + searchMatches.length) % searchMatches.length;
            setSearchMatchIdx(nextIdx);
            jumpToMessage(searchMatches[searchMatches.length - 1 - nextIdx].message_id);
          }}
          onSearchClear={() => {
            setSearchQuery("");
            setSearchMatchIdx(0);
          }}
        />

        {/* Shared Media Player (Audio / Video / YouTube) */}
        {showMediaPlayer && (
          <SharedMediaPlayer
            media={sharedMedia}
            token={session.token}
            channelId={callStatus === "connected" ? "global" : activeChannelId}
            pingMs={pingMs}
            onSync={(action, url, title, time, queue) => {
              sendWsEvent(wsRef.current, "media.sync", {
                action,
                url,
                title,
                time: time || 0,
                channel_id: callStatus === "connected" ? "global" : activeChannelId,
                ...(queue !== undefined ? { queue } : {}),
              });
            }}
            onClose={() => setShowMediaPlayer(false)}
          />
        )}

        {showFilesDrawer && (
          <FilesPanel
            messages={messages}
            filesViewMode={filesViewMode}
            filesSearch={filesSearch}
            filesFilter={filesFilter}
            allFilesDeleted={allFilesDeleted}
            deletedBlobIds={deletedBlobIds}
            onChangeViewMode={setFilesViewMode}
            onChangeSearch={setFilesSearch}
            onChangeFilter={setFilesFilter}
            onJumpToMessage={jumpToMessage}
            onFetchDecryptedFile={fetchDecryptedFile}
            onSaveFileAs={saveFileAs}
            onClose={() => setShowFilesDrawer(false)}
          />
        )}

        {/* Pinned Message Banner (hidden during active call!) */}
        {pinnedMsgs.length > 0 && callStatus === "idle" && (
          <div
            data-testid="pinned-banner"
            onClick={() => jumpToMessage(pinnedMsgs[pinnedMsgs.length - 1].message_id)}
            className="flex cursor-pointer items-center justify-between border-b border-zinc-800 bg-[#2b2d31] px-4 py-1.5 hover:bg-[#32353b]"
          >
            <div className="min-w-0 flex items-center gap-2">
              <Pin className="h-3.5 w-3.5 shrink-0 text-indigo-400" />
              <div className="min-w-0">
                <div className="text-[11px] font-semibold text-indigo-400">
                  Закреплённое сообщение ({pinnedMsgs.length})
                </div>
                <div className="truncate text-xs text-zinc-300">{pinnedMsgs[pinnedMsgs.length - 1].text}</div>
              </div>
            </div>
          </div>
        )}

        <CallStage
          callStatus={callStatus}
          callConnectedAt={callConnectedAt}
          iceState={iceState}
          mediaE2eeActive={mediaE2eeActive}
          mediaE2eePending={mediaE2EEForCallRef.current}
          callConnectionInfo={callConnectionInfo}
          floatingCall={floatingCall}
          floatingPos={floatingPos}
          callStageHeight={callStageHeight}
          remoteStreams={remoteStreams}
          peerUserId={peerUserIdRef.current}
          memberMap={memberMap}
          streamAudioPrefs={streamAudioPrefs}
          streamStats={streamStats}
          pingMs={pingMs}
          screenOn={screenOn}
          screenStream={screenStream}
          camOn={camOn}
          micOn={micOn}
          localStream={localStream}
          clientSettings={clientSettings}
          showStreamSettings={showStreamSettings}
          callInputDevices={callInputDevices}
          callDeviceError={callDeviceError}
          p2pPendingOffer={p2pPendingOffer}
          p2pStatus={p2pStatus}
          p2pReceivedFiles={p2pReceivedFiles}
          onSetFloatingCall={setFloatingCall}
          onSetFloatingPos={setFloatingPos}
          onSetCallStageHeight={setCallStageHeight}
          onRestartIce={async () => {
            const pc = pcRef.current;
            if (!pc) return;
            try {
              pc.restartIce();
              const offer = await pc.createOffer({ iceRestart: true });
              await pc.setLocalDescription(offer);
              sendEncryptedSignal({ kind: "call.offer", sdp: offer.sdp, sdpType: offer.type, video: camOn || screenOnRef.current });
            } catch {}
          }}
          onOpenFullscreen={(s) => setFullscreenStream(s)}
          onOpenAudioContextMenu={(x, y, targetId, label) => setAudioContextMenu({ x, y, targetId, label })}
          onToggleMic={toggleMic}
          onToggleCam={toggleCam}
          onToggleScreenShare={toggleScreenShare}
          onToggleStreamSettings={() => setShowStreamSettings((v) => !v)}
          onCloseStreamSettings={() => setShowStreamSettings(false)}
          onChangeCallInputDevice={changeCallInputDevice}
          onUpdateStreamSettings={(next) => {
            setClientSettings(next);
            try {
              localStorage.setItem("hc_client_settings", JSON.stringify(next));
            } catch {}
            applyLiveCallSettings(clientSettings, next);
          }}
          onSendP2PFile={sendP2PFile}
          onOpenSoundpad={() => setShowSoundpad(true)}
          onHangup={() => cleanupCall(true)}
          onP2PDecision={(accept) => p2pReceiverDecisionRef.current?.(accept)}
          onRemoveP2PFile={(fileId) =>
            setP2pReceivedFiles((existing) => existing.filter((file) => file.id !== fileId))
          }
        />

        {/* Messages Feed */}
        <div
          ref={feedRef}
          data-testid="messages-feed"
          onScroll={(e) => {
            const el = e.currentTarget;
            const atBottom = el.scrollHeight - el.scrollTop - el.clientHeight < 80;
            isAtBottomRef.current = atBottom;
            setIsAtBottom(atBottom);
            try {
              localStorage.setItem(
                `hc_scroll_${activeChannelId}`,
                JSON.stringify({ atBottom, scrollTop: el.scrollTop })
              );
            } catch {}
            if (atBottom && unreadBelow > 0) setUnreadBelow(0);
            if (el.scrollTop < 120 && hasMoreByChannel[activeChannelId] && !loadingOlder && channelMsgs.length > 0) {
              const oldestSeq = channelMsgs[0].seq;
              if (oldestSeq > 0) loadChannelMessages(activeChannelId, oldestSeq).catch(() => {});
            }
            if (
              atBottom &&
              hasNewerByChannel[activeChannelId] &&
              !loadingNewer &&
              channelMsgs.length > 0
            ) {
              const newestSeq = channelMsgs[channelMsgs.length - 1].seq;
              if (newestSeq > 0) {
                loadChannelMessages(activeChannelId, newestSeq, undefined, "newer").catch(() => {});
              }
            }
          }}
          className={`flex-1 overflow-y-auto px-4 py-3 ${
            clientSettings.fontSize === "sm" ? "text-xs" : clientSettings.fontSize === "lg" ? "text-base" : "text-sm"
          }`}
          style={{ overflowAnchor: "none" }}
        >
          <div
            ref={feedContentRef}
            className={clientSettings.chatMode === "compact" ? "space-y-0.5" : "space-y-1.5"}
          >
          {loadingOlder && (
            <div data-testid="lazyload-spinner" className="py-2 text-center text-xs text-zinc-400">
              Загрузка истории сообщений...
            </div>
          )}
          {initialLoading && filteredMsgs.length === 0 && (
            <div data-testid="initial-loading" className="flex h-full items-center justify-center text-xs text-zinc-400">
              <div className="flex items-center gap-2 rounded-lg border border-zinc-700/70 bg-[#2b2d31] px-4 py-2.5 shadow">
                <span className="h-3.5 w-3.5 animate-spin rounded-full border-2 border-indigo-400 border-t-transparent" />
                Загрузка и расшифровка сообщений...
              </div>
            </div>
          )}
          <VirtualizedMessageList
            ref={virtualizedMessageListRef}
            messages={filteredMsgs}
            scrollElementRef={feedRef}
            isAtBottomRef={isAtBottomRef}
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
                highlighted={highlightedId === m.message_id}
                memberMap={memberMap}
                msgMap={msgMap}
                channelReads={readUpToByChannelPeer[m.channel_id] || {}}
                allFilesDeleted={allFilesDeleted}
                deletedBlobIds={deletedBlobIds}
                recentEmojis={recentEmojis}
                msgRefs={msgRefs}
                longPressTimerRef={longPressTimerRef}
                touchStartRef={touchStartRef}
                mobileSheetOpenedAtRef={mobileSheetOpenedAtRef}
                onOpenCalendar={() => setShowCalendar(true)}
                onOpenMobileSheet={(msg, url) => {
                  setMobileSheetLinkUrl(url);
                  setMobileMsgSheet(msg);
                }}
                onReply={(msg) => {
                  setReplyingTo(msg);
                  composerRef.current?.focus();
                }}
                onEdit={(msg) => {
                  setEditingMsg(msg);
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
                onJumpToMessage={(id) => jumpToMessage(id)}
                onRetryOutbox={retryOutboxMessage}
                onDeleteOutbox={deleteOutboxMessage}
                onTodoToggle={toggleTodoItem}
                onToggleReaction={toggleReaction}
                onQuickReact={(messageId, em) => {
                  setRecentEmojis(pushRecentEmoji(em).slice(0, 5));
                  toggleReaction(messageId, em);
                }}
                onToggleEmojiPicker={(messageId) =>
                  setEmojiPickerMsgId((cur) => (cur === messageId ? null : messageId))
                }
                onFetchDecryptedFile={fetchDecryptedFile}
                onZoomImage={setLightboxUrl}
                onSaveFileAs={saveFileAs}
              />
            )}
          />
          <div ref={messagesEndRef} />
          </div>
        </div>

        {/* Bottom Dock Wrapper (non-shifting) */}
        <div className="relative shrink-0">
          {/* Floating "Jump to Latest Messages" Button (Above Composer, Outside Feed) */}
          {(unreadBelow > 0 || !isAtBottom) && (
            <div className="pointer-events-none absolute -top-11 right-6 z-30 flex justify-end">
              <button
                data-testid="jump-to-new-pill"
                onClick={() => {
                  if (feedRef.current) {
                    feedRef.current.scrollTo({ top: feedRef.current.scrollHeight, behavior: "smooth" });
                  }
                  isAtBottomRef.current = true;
                  setIsAtBottom(true);
                  setUnreadBelow(0);
                }}
                className="pointer-events-auto flex items-center gap-1.5 rounded-full bg-indigo-600 px-3.5 py-1.5 text-xs font-semibold text-white shadow-xl hover:bg-indigo-500 transition"
              >
                {unreadBelow > 0 ? `К новым сообщениям ↓ (${unreadBelow})` : "Вниз ↓"}
              </button>
            </div>
          )}

          <TypingIndicatorBar typingNames={typingNames} />

          <ChatComposer
            ref={composerRef}
            sessionUserId={session.userId}
            token={session.token}
            activeChannelId={activeChannelId}
            members={members}
            memberMap={memberMap}
            replyingTo={replyingTo}
            editingMsg={editingMsg}
            uploadingFile={uploadingFile}
            silentSend={silentSend}
            onToggleSilentSend={() => setSilentSend((v) => !v)}
            onCancelReplyEdit={() => {
              setReplyingTo(null);
              setEditingMsg(null);
            }}
            onSendText={sendTextMessage}
            onUploadFile={uploadEncryptedFile}
            onSendTyping={(ch, active) =>
              sendWsEvent(wsRef.current, "typing", { channel_id: ch, active })
            }
            onOpenSoundpad={() => setShowSoundpad(true)}
          />
        </div>

        {/* Mobile Long-Press Message Bottom Sheet */}
      {mobileMsgSheet && (
        <MobileMessageSheet
          message={mobileMsgSheet}
          linkUrl={mobileSheetLinkUrl}
          selfUserId={session?.userId || ""}
          recentEmojis={recentEmojis}
          openedAtRef={mobileSheetOpenedAtRef}
          onReact={(messageId, em) => {
            setRecentEmojis(pushRecentEmoji(em).slice(0, 5));
            sendWsEvent(wsRef.current, "msg.react", { message_id: messageId, emoji: em });
          }}
          onMoreEmoji={(id) => setEmojiPickerMsgId(id)}
          onReply={(m) => {
            setReplyingTo(m);
            composerRef.current?.focus();
          }}
          onPin={(messageId, pinned) => {
            sendWsEvent(wsRef.current, "msg.pin", { message_id: messageId, pinned });
          }}
          onEdit={(m) => {
            setEditingMsg(m);
            composerRef.current?.setDraft(m.text);
            composerRef.current?.focus();
          }}
          onDelete={(messageId) => {
            sendWsEvent(wsRef.current, "msg.delete", { message_id: messageId });
          }}
          onClose={() => setMobileMsgSheet(null)}
        />
      )}

      {/* User Profile Modal */}
      {profileModalUser && (
        <UserProfileModal
          user={profileModalUser}
          selfUserId={session?.userId || ""}
          selfRole={session?.role || "member"}
          token={session?.token || ""}
          callIdle={callStatus === "idle"}
          adminResetTempCode={adminResetTempCode}
          onAdminResetTempCode={setAdminResetTempCode}
          onMentionUser={(username) => {
            composerRef.current?.appendText(`@${username} `);
            composerRef.current?.focus();
          }}
          onStartCall={(uid, video) => startCall(uid, video)}
          onClose={() => setProfileModalUser(null)}
        />
      )}

      {/* Channel Settings Modal */}
      {editingChannel && (
        <ChannelSettingsModal
          channel={editingChannel}
          channelName={editChannelName}
          allowedUsers={editChannelAllowed}
          members={members}
          onNameChange={setEditChannelName}
          onToggleAllowedUser={(userId, checked) =>
            setEditChannelAllowed((prev) =>
              checked ? prev.filter((id) => id !== userId) : [...prev, userId],
            )
          }
          onDelete={async () => {
            if (!session || !editingChannel) return;
            if (!confirm(`Удалить канал #${editingChannel.name} и всю его историю?`)) return;
            const res = await fetch(`/api/channels/${editingChannel.channel_id}`, {
              method: "DELETE",
              headers: { Authorization: `Bearer ${session.token}` },
            });
            if (res.ok) {
              const removedId = editingChannel.channel_id;
              setChannels((prev) => prev.filter((c) => c.channel_id !== removedId));
              if (activeChannelId === removedId) setActiveChannelId("general");
              setEditingChannel(null);
            }
          }}
          onSave={async () => {
            if (!session || !editingChannel) return;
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
              setChannels((prev) =>
                prev.map((c) => (c.channel_id === editingChannel.channel_id ? { ...c, ...updated } : c)),
              );
              setEditingChannel(null);
            }
          }}
          onClose={() => setEditingChannel(null)}
        />
      )}

      {/* Forced TOTP Re-setup Modal after Admin Reset */}
      {totpResetPrompt && (
        <TotpResetSetupModal
          apiBase=""
          token={session?.token || ""}
          initialSecret={totpResetPrompt.secret}
          initialUri={totpResetPrompt.uri}
          onDone={() => setTotpResetPrompt(null)}
        />
      )}

      {/* Drag & Drop Overlay */}
        {dragging && (
          <div className="pointer-events-none absolute inset-0 z-40 flex items-center justify-center bg-black/70">
            <div className="rounded-2xl border-2 border-dashed border-indigo-400 bg-[#2b2d31] px-8 py-6 text-lg font-semibold">
              Отпустите файлы для зашифрованной отправки
            </div>
          </div>
        )}
      </main>

      {/* Modals */}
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
          availableDays={availableDays}
          onSelectDay={(dayKey) => {
            const first = channelMsgs.find((m) => dayKeyFromUnix(m.created_at) === dayKey);
            if (first) jumpToMessage(first.message_id);
          }}
          onClose={() => setShowCalendar(false)}
        />
      )}

      {inviteModalCode && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/70" onClick={() => setInviteModalCode(null)}>
          <div className="w-96 rounded-xl border border-zinc-700 bg-[#2b2d31] p-5 shadow-2xl" onClick={(e) => e.stopPropagation()}>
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
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/70" onClick={() => setShowPinnedModal(false)}>
          <div className="w-[480px] rounded-xl border border-zinc-700 bg-[#2b2d31] p-4 shadow-2xl" onClick={(e) => e.stopPropagation()}>
            <div className="flex items-center justify-between mb-3">
              <h3 className="font-bold">Закреплённые сообщения ({pinnedMsgs.length})</h3>
              <button onClick={() => setShowPinnedModal(false)}><X className="h-4 w-4" /></button>
            </div>
            <div className="max-h-80 space-y-2 overflow-y-auto">
              {pinnedMsgs.length === 0 ? (
                <div className="py-8 text-center text-sm text-zinc-400">Нет закреплённых сообщений</div>
              ) : (
                pinnedMsgs.map((m) => (
                  <div
                    key={m.message_id}
                    onClick={() => {
                      setShowPinnedModal(false);
                      jumpToMessage(m.message_id);
                    }}
                    className="cursor-pointer rounded-lg border border-zinc-700 bg-[#1e1f22] p-2.5 hover:border-indigo-500"
                  >
                    <div className="text-xs font-semibold text-indigo-300">{memberMap[m.sender_user_id]?.username}</div>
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
        blobNamesMap={Object.fromEntries(messages.filter((m) => m.file_blob_id && m.file_name).map((m) => [m.file_blob_id!, m.file_name!]))}
        username={session.username}
        userId={session.userId}
        role={session.role}
        safetyCodeStr={currentRoomKey ? safetyCode(currentRoomKey.key) : ""}
        currentEpoch={currentRoomKey?.epoch || 1}
        initialTab={settingsInitialTab}
        members={members}
        channels={channels}
        onMembersChanged={async () => {
          await refreshMembers(session.token);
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
          await apiFetch("/api/room/keys", {
            method: "POST",
            body: JSON.stringify({ keys: keysPayload }),
          });
          return keysPayload.length;
        }}
        onReissueRoomKey={async () => {
          const nextEpoch = (currentRoomKey?.epoch || 0) + 1;
          const newKey = randomBytes(32);
          const nextBundle: UserKeyBundle = {
            ...session.bundle,
            room_keys: { ...session.bundle.room_keys, [String(nextEpoch)]: b64uEncode(newKey) },
          };
          const keysPayload = members.map((m) => ({
            epoch: nextEpoch,
            user_id: m.user_id,
            encrypted_room_key: sealRoomKey(newKey, b64uDecode(m.identity_pubkey)),
          }));
          await apiFetch("/api/room/keys", { method: "POST", body: JSON.stringify({ keys: keysPayload }) });
          const encB = encryptBundle(nextBundle, b64uDecode(session.kekB64));
          await apiFetch("/api/users/me/bundle", { method: "PUT", body: JSON.stringify({ enc_key_bundle: encB, bundle_version: session.bundleVersion || 1 }) });
          persistSession({ ...session, bundle: nextBundle });
        }}
        onLogout={async () => {
          setShowSettings(false);
          try {
            await apiFetch("/api/auth/logout", { method: "POST" });
          } catch {}
          persistSession(null);
        }}
        onSaveProfile={async (statusText, statusColor, displayName, bio, avatarColor, avatarUrl) => {
          await apiFetch("/api/users/me/profile", {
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
          applyLiveCallSettings(prev, next);
        }}
      />

      {contextMenu && (
        <MessageContextMenu
          contextMenu={contextMenu}
          selfUserId={session?.userId || ""}
          selfRole={session?.role || "member"}
          callIdle={callStatus === "idle"}
          onReact={(messageId, em) => {
            sendWsEvent(wsRef.current, "msg.react", { message_id: messageId, emoji: em });
          }}
          onReply={(cm) => {
            setReplyingTo(cm);
            composerRef.current?.focus();
          }}
          onPin={(messageId, pinned) => {
            sendWsEvent(wsRef.current, "msg.pin", { message_id: messageId, pinned });
          }}
          onEdit={(cm) => {
            setEditingMsg(cm);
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
          onStartCall={(uid, video) => startCall(uid, video)}
          onOpenAudioMenu={(x, y, targetId, label) => setAudioContextMenu({ x, y, targetId, label })}
          onSelectChannel={(channelId) => {
            setActiveChannelId(channelId);
            setUnreadByChannel((prev) => ({ ...prev, [channelId]: 0 }));
            loadChannelMessages(channelId, 0).catch(() => {});
          }}
          onMarkChannelRead={(channelId) => {
            setUnreadByChannel((prev) => ({ ...prev, [channelId]: 0 }));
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
          style={{ left: Math.min(audioContextMenu.x, window.innerWidth - 230), top: Math.min(audioContextMenu.y, window.innerHeight - 130) }}
          className="fixed z-50 w-56 rounded-xl border border-zinc-700 bg-[#2b2d31] p-3 shadow-2xl space-y-2.5 text-xs"
        >
          <div className="font-bold text-zinc-200 truncate">Звук: {audioContextMenu.label}</div>
          <label className="flex items-center justify-between cursor-pointer">
            <span className="text-zinc-300">Выключить звук</span>
            <input
              type="checkbox"
              checked={Boolean(streamAudioPrefs[audioContextMenu.targetId]?.muted)}
              onChange={(e) =>
                setStreamAudioPrefs((prev) => ({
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
              <span>{Math.round((streamAudioPrefs[audioContextMenu.targetId]?.volume ?? 1) * 100)}%</span>
            </div>
            <input
              type="range"
              min={0}
              max={1}
              step={0.05}
              value={streamAudioPrefs[audioContextMenu.targetId]?.volume ?? 1}
              onChange={(e) =>
                setStreamAudioPrefs((prev) => ({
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

      {showMonitor && (
        <div data-testid="server-monitor-modal" className="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-4" onClick={() => setShowMonitor(false)}>
          <div className="w-full max-w-md rounded-2xl border border-zinc-700 bg-[#2b2d31] p-5 shadow-2xl" onClick={(e) => e.stopPropagation()}>
            <div className="mb-4 flex items-center justify-between">
              <h3 className="text-base font-bold text-white">Мониторинг сервера и связи</h3>
              <button onClick={() => setShowMonitor(false)} className="text-zinc-400 hover:text-white"><X className="h-4 w-4" /></button>
            </div>
            <div className="grid grid-cols-2 gap-3 text-xs">
              <div className="rounded-xl border border-zinc-700/70 bg-[#1e1f22] p-3">
                <div className="text-zinc-400">Пинг (RTT)</div>
                <div className={`mt-1 text-lg font-bold ${pingMs > 300 ? "text-rose-400" : "text-emerald-400"}`}>{pingMs} ms</div>
              </div>
              <div className="rounded-xl border border-zinc-700/70 bg-[#1e1f22] p-3">
                <div className="text-zinc-400">Статус WS</div>
                <div className={`mt-1 text-lg font-bold ${wsConnected ? "text-emerald-400" : "text-rose-400"}`}>
                  {wsConnected ? "Подключено" : "Обрыв"}
                </div>
              </div>
              <div className="rounded-xl border border-zinc-700/70 bg-[#1e1f22] p-3">
                <div className="text-zinc-400">Память Go (Alloc / Sys)</div>
                <div className="mt-1 text-sm font-bold text-white">
                  {serverMetrics ? `${serverMetrics.alloc_mb} / ${serverMetrics.sys_mb} МБ` : "—"}
                </div>
              </div>
              <div className="rounded-xl border border-zinc-700/70 bg-[#1e1f22] p-3">
                <div className="text-zinc-400">Горутины / CPU</div>
                <div className="mt-1 text-sm font-bold text-white">
                  {serverMetrics ? `${serverMetrics.goroutines} / ${serverMetrics.num_cpu} ядер` : "—"}
                </div>
              </div>
              <div className="rounded-xl border border-zinc-700/70 bg-[#1e1f22] p-3">
                <div className="text-zinc-400">Онлайн-устройств / Сообщений</div>
                <div className="mt-1 text-sm font-bold text-white">
                  {serverMetrics ? `${serverMetrics.ws_clients} / ${serverMetrics.db_messages}` : "—"}
                </div>
              </div>
              <div className="rounded-xl border border-zinc-700/70 bg-[#1e1f22] p-3">
                <div className="text-zinc-400">Аптайм</div>
                <div className="mt-1 text-sm font-bold text-white">
                  {serverMetrics ? formatDuration(serverMetrics.uptime_sec) : "—"}
                </div>
              </div>
              <div className="rounded-xl border border-zinc-700/70 bg-[#1e1f22] p-3">
                <div className="text-zinc-400">Установленная версия</div>
                <div data-testid="monitor-app-version" className="mt-1 text-sm font-bold font-mono text-white">
                  v{packageJson.version}
                </div>
              </div>
              <div className="col-span-2 rounded-xl border border-zinc-700/70 bg-[#1e1f22] p-3">
                <div className="text-zinc-400">Потеря пакетов (WebRTC)</div>
                <div data-testid="monitor-packet-loss" className={`mt-1 text-sm font-bold ${packetLossPct > 2 ? "text-rose-400" : "text-emerald-400"}`}>
                  {packetLossPct.toFixed(1)}%
                </div>
              </div>
            </div>
          </div>
        </div>
      )}

      {cipherEmojis && (
        <div data-testid="cipher-modal" className="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-4" onClick={() => setCipherEmojis(null)}>
          <div className="w-full max-w-md rounded-2xl border border-zinc-700 bg-[#2b2d31] p-6 text-center shadow-2xl" onClick={(e) => e.stopPropagation()}>
            <h3 className="text-lg font-bold text-white">Отпечаток ключа шифрования (E2EE)</h3>
            <p className="mt-1 text-xs text-zinc-400">
              Сравните этот набор эмодзи с собеседником. Если он совпадает, MITM-атака исключена:
            </p>
            <div data-testid="cipher-emoji-hash" className="my-5 flex flex-wrap items-center justify-center gap-2 rounded-xl border border-zinc-700 bg-[#1e1f22] p-4 text-3xl">
              {cipherEmojis.map((em, idx) => (
                <span key={idx}>{em}</span>
              ))}
            </div>
            <div className="mb-4 text-[11px] font-mono text-emerald-400">
              {currentRoomKey ? safetyCode(currentRoomKey.key) : ""}
            </div>
            <button onClick={() => setCipherEmojis(null)} className="rounded-lg bg-indigo-600 px-5 py-2 text-xs font-semibold text-white hover:bg-indigo-500">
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
          await uploadEncryptedFile(file);
        }}
        onClose={() => setShowBoard(false)}
      />

      <KanbanBoardModal
        isOpen={showKanban}
        token={session.token}
        members={members}
        syncNonce={kanbanSyncNonce}
        onClose={() => setShowKanban(false)}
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
                    const first = channels.find((c) => !q || c.name.toLowerCase().includes(q));
                    if (first) {
                      setActiveChannelId(first.channel_id);
                      loadChannelMessages(first.channel_id, 0).catch(() => {});
                      setShowQuickSwitcher(false);
                    }
                  }
                }}
                placeholder="Быстрый переход к каналу (Ctrl+K)..."
                className="flex-1 bg-transparent text-sm text-white outline-none"
              />
            </div>
            <div className="max-h-64 space-y-1 overflow-y-auto">
              {channels
                .filter((c) => !quickSwitcherQuery.trim() || c.name.toLowerCase().includes(quickSwitcherQuery.trim().toLowerCase()))
                .map((c) => (
                  <button
                    key={c.channel_id}
                    onClick={() => {
                      setActiveChannelId(c.channel_id);
                      setUnreadBelow(0);
                      setUnreadByChannel((prev) => ({ ...prev, [c.channel_id]: 0 }));
                      loadChannelMessages(c.channel_id, 0).catch(() => {});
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
          <div className="animate-modal-in relative flex max-h-[92vh] max-w-[92vw] flex-col items-center" onClick={(e) => e.stopPropagation()}>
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

"use client";

import React, { useCallback, useDeferredValue, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import packageJson from "../../package.json";
import QRCode from "qrcode";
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
import { ChatMessageBody } from "@/components/ChatMessageBody";
import { ChatMessageReactions } from "@/components/ChatMessageReactions";
import {
  VirtualizedMessageList,
  type VirtualizedMessageListHandle,
} from "@/components/VirtualizedMessageList";
import { DateCalendarModal } from "@/components/DateCalendarModal";
import { EmojiPicker, getRecentEmojis, pushRecentEmoji } from "@/components/EmojiPicker";
import { FxOverlay } from "@/components/FxOverlay";
import { GiphyPicker } from "@/components/GiphyPicker";
import { OnboardingView } from "@/components/OnboardingView";
import { SettingsModal, type ClientSettings, type SettingsTab } from "@/components/SettingsModal";
import {
  SharedMediaPlayer,
  normalizeSharedMediaURL,
  type SharedMediaQueueItem,
  type SharedMediaState,
} from "@/components/SharedMediaPlayer";
import { SoundpadModal, playSoundpadEffect } from "@/components/SoundpadModal";
import { TamagotchiPet } from "@/components/TamagotchiPet";
import { WhiteboardModal, type BoardStroke, type WbElement } from "@/components/WhiteboardModal";
import { KanbanBoardModal } from "@/components/KanbanBoardModal";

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

interface Channel {
  channel_id: string;
  name: string;
  allowed_users?: string[];
}

interface OutboxItem {
  message_id: string;
  channel_id: string;
  key_epoch: number;
  ciphertext: string;
  nonce: string;
  silent: boolean;
  text: string;
  reply_to?: string;
  created_at: number;
  sender_user_id: string;
  sender_device_id: string;
}

interface SessionData {
  token: string;
  userId: string;
  username: string;
  role: string;
  deviceId: string;
  kekB64: string;
  bundleVersion: number;
  bundle: UserKeyBundle;
}

const QUICK_REACTIONS = ["👍", "❤️", "😂", "🔥", "💩"];

const SLASH_COMMANDS = [
  { cmd: "/pee", desc: "Запустить жёлтый дождь на 3 секунды для всех участников" },
  { cmd: "/doodoo", desc: "Запустить дождь из какашек 💩 на 4 секунды для всех" },
  { cmd: "/megadoodoo", desc: "Бросить гигантскую какашку 💩 в экран всех участников" },
  { cmd: "/goyda", desc: "Запустить развивающийся триколор на весь экран на 3 секунды" },
  { cmd: "/music", desc: "Открыть общий медиа-плеер (YouTube / mp3)" },
  { cmd: "/todo", desc: "Создать общий список задач (/todo Заголовок | Задача 1 | Задача 2)" },
  { cmd: "/cipher", desc: "Показать эмодзи-хеш ключей шифрования (проверка MITM)" },
  { cmd: "/soundpad", desc: "Открыть общий Soundpad (только в звонке)" },
  { cmd: "/board", desc: "Открыть совместную доску для схем и рисования" },
  { cmd: "/kanban", desc: "Открыть доску задач (Kanban)" },
  { cmd: "/silent", desc: "Отправить тихое сообщение без уведомления (/silent текст)" },
  { cmd: "/shrug", desc: "Отправить ¯\\_(ツ)_/¯ в чат" },
  { cmd: "/clear", desc: "Очистить поле ввода" },
];

const CIPHER_EMOJIS = [
  "🐶","🐱","🐭","🐹","🐰","🦊","🐻","🐼","🐨","🐯","🦁","🐮","🐷","🐸","🐵","🐔",
  "🐧","🐦","🦆","🦅","🦉","🦇","🐺","🐗","🐴","🦄","🐝","🦋","🐌","🐞","🐢","🐍",
  "🍎","🍐","🍊","🍋","🍌","🍉","🍇","🍓","🍒","🍑","🍍","🥝","🍅","🥑","🌶️","🌽",
  "⚽","🏀","🏈","⚾","🎾","🏐","🎱","🏓","🎯","🎮","🎲","🎸","🎺","🥁","🚀","💎",
];

async function computeEmojiFingerprint(keyBytes: Uint8Array): Promise<string[]> {
  const buf = new Uint8Array(keyBytes).buffer;
  const hash = new Uint8Array(await crypto.subtle.digest("SHA-256", buf));
  const out: string[] = [];
  for (let i = 0; i < 8; i++) {
    out.push(CIPHER_EMOJIS[hash[i] % CIPHER_EMOJIS.length]);
  }
  return out;
}

const DEFAULT_CLIENT_SETTINGS: ClientSettings = {
  audioInputId: "",
  audioOutputId: "",
  videoInputId: "",
  echoCancellation: true,
  noiseSuppression: true,
  autoGainControl: true,
  stereoAudio: false,
  audioBitrateKbps: "64",
  hardwareAcceleration: true,
  videoCodec: "AV1",
  cameraResolution: "720p",
  cameraFps: "60",
  screenResolution: "1080p",
  screenFps: "60",
  screenBitrateKbps: "15000",
  degradationPreference: "maintain-framerate",
  experimentalStreamBoost: false,
  mediaE2EE: false,
  screenAudio: true,
  messageSounds: true,
  callSounds: true,
  callNotifyMode: "always",
  enableFx: true,
  chatMode: "cozy",
  fontSize: "base",
  displayName: "",
  bio: "Пользователь HyperCord",
  avatarColor: "#5865F2",
  statusText: "",
  statusColor: "#5865F2",
  callBgColor: "#000000",
  callBgImage: "",
  callBorderColor: "#5865F2",
  logLevel: "debug",
};

const STATUS_COLORS = ["#5865F2", "#22c55e", "#eab308", "#ef4444", "#ec4899", "#06b6d4", "#a855f7"];

function dayKeyFromUnix(unix: number): string {
  const d = new Date(unix * 1000);
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
}

function formatDayLabel(unix: number): string {
  return new Date(unix * 1000).toLocaleDateString("ru-RU", {
    day: "numeric",
    month: "long",
    year: "numeric",
  });
}

function isImageName(name?: string): boolean {
  if (!name) return false;
  return /\.(png|jpe?g|gif|webp)$/i.test(name);
}

function formatBytes(bytes?: number): string {
  if (!bytes || bytes <= 0) return "0 Б";
  if (bytes < 1024) return `${bytes} Б`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} КБ`;
  if (bytes < 1024 * 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(2)} МБ`;
  return `${(bytes / (1024 * 1024 * 1024)).toFixed(2)} ГБ`;
}

function formatDuration(sec: number): string {
  const h = Math.floor(sec / 3600);
  const m = Math.floor((sec % 3600) / 60);
  const s = sec % 60;
  if (h > 0) return `${String(h).padStart(2, "0")}:${String(m).padStart(2, "0")}:${String(s).padStart(2, "0")}`;
  return `${String(m).padStart(2, "0")}:${String(s).padStart(2, "0")}`;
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
  const [input, setInput] = useState("");
  const [replyingTo, setReplyingTo] = useState<ChatMessage | null>(null);
  const [editingMsg, setEditingMsg] = useState<ChatMessage | null>(null);
  const [highlightedId, setHighlightedId] = useState<string | null>(null);
  const [showGiphy, setShowGiphy] = useState(false);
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
  const [pastedImage, setPastedImage] = useState<{ file: File; previewUrl: string } | null>(null);
  useEffect(() => {
    if (!pastedImage) return;
    return () => URL.revokeObjectURL(pastedImage.previewUrl);
  }, [pastedImage]);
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
  const [showMobileExtras, setShowMobileExtras] = useState(false);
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
  const [callElapsedSec, setCallElapsedSec] = useState(0);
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
  const p2pInputRef = useRef<HTMLInputElement | null>(null);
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
  const [micLevel, setMicLevel] = useState(0);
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
  const composerRef = useRef<HTMLTextAreaElement | null>(null);
  const sentHistoryRef = useRef<string[]>(
    typeof window !== "undefined"
      ? (() => {
          try {
            const raw = localStorage.getItem("hc_sent_history");
            return raw ? (JSON.parse(raw) as string[]) : [];
          } catch {
            return [];
          }
        })()
      : []
  );
  const historyIdxRef = useRef<number>(-1);
  const draftBeforeHistoryRef = useRef<string>("");
  const isAtBottomRef = useRef(true);
  const messagesEndRef = useRef<HTMLDivElement | null>(null);
  const msgRefs = useRef<Record<string, HTMLDivElement | null>>({});
  const fileInputRef = useRef<HTMLInputElement | null>(null);
  const bcRef = useRef<BroadcastChannel | null>(null);
  const typingTimeoutRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const lastTypingSentAtRef = useRef<number>(0);
  const typingActiveChannelRef = useRef<string | null>(null);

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
    if (typingTimeoutRef.current) {
      clearTimeout(typingTimeoutRef.current);
      typingTimeoutRef.current = null;
    }
    if (typingActiveChannelRef.current && typingActiveChannelRef.current !== activeChannelId) {
      sendWsEvent(wsRef.current, "typing", {
        channel_id: typingActiveChannelRef.current,
        active: false,
      });
      typingActiveChannelRef.current = null;
      lastTypingSentAtRef.current = 0;
    }
    activeChannelRef.current = activeChannelId;
    needInitialScrollRef.current = true;
    // Restore per-channel draft
    try {
      const savedDraft = localStorage.getItem(`hc_draft_${activeChannelId}`) || "";
      setInput(savedDraft);
    } catch {}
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

  // Save per-channel draft
  useEffect(() => {
    if (editingMsg) return;
    try {
      if (input) {
        localStorage.setItem(`hc_draft_${activeChannelId}`, input);
      } else {
        localStorage.removeItem(`hc_draft_${activeChannelId}`);
      }
    } catch {}
  }, [input, activeChannelId, editingMsg]);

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
    if (callStatus !== "connected" || !callConnectedAt) {
      setCallElapsedSec(0);
      return;
    }
    const tick = () => setCallElapsedSec(Math.max(0, Math.floor((Date.now() - callConnectedAt) / 1000)));
    tick();
    const id = setInterval(tick, 1000);
    return () => clearInterval(id);
  }, [callStatus, callConnectedAt]);

  // Own microphone voice level indicator (0..100) for mic button fill
  useEffect(() => {
    if (!localStream || !micOn || callStatus === "idle") {
      setMicLevel(0);
      return;
    }
    const audioTracks = localStream.getAudioTracks();
    if (audioTracks.length === 0) return;
    let raf = 0;
    let ctx: AudioContext | null = null;
    try {
      const AC = window.AudioContext || (window as unknown as { webkitAudioContext: typeof AudioContext }).webkitAudioContext;
      ctx = new AC({ latencyHint: "interactive" });
      const src = ctx.createMediaStreamSource(new MediaStream([audioTracks[0]]));
      const analyser = ctx.createAnalyser();
      analyser.fftSize = 256;
      src.connect(analyser);
      const buf = new Uint8Array(analyser.frequencyBinCount);
      const sample = () => {
        analyser.getByteTimeDomainData(buf);
        let sum = 0;
        for (let i = 0; i < buf.length; i++) {
          const v = (buf[i] - 128) / 128;
          sum += v * v;
        }
        const rms = Math.sqrt(sum / buf.length);
        setMicLevel(Math.min(100, Math.round(rms * 350)));
        raf = requestAnimationFrame(sample);
      };
      sample();
    } catch {}
    return () => {
      if (raf) cancelAnimationFrame(raf);
      ctx?.close().catch(() => {});
    };
  }, [localStream, micOn, callStatus]);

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

  // Auto-expand multiline composer
  useEffect(() => {
    const el = composerRef.current;
    if (!el) return;
    el.style.height = "auto";
    el.style.height = `${Math.min(el.scrollHeight, 160)}px`;
  }, [input]);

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
        sentHistoryRef.current = [];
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
      sentHistoryRef.current = [];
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

    if (typingTimeoutRef.current) {
      clearTimeout(typingTimeoutRef.current);
      typingTimeoutRef.current = null;
    }
    if (typingActiveChannelRef.current) {
      sendWsEvent(wsRef.current, "typing", {
        channel_id: typingActiveChannelRef.current,
        active: false,
      });
      typingActiveChannelRef.current = null;
      lastTypingSentAtRef.current = 0;
    }

    // Record in Up-arrow history
    sentHistoryRef.current = [...sentHistoryRef.current.slice(-49), trimmed];
    historyIdxRef.current = -1;
    draftBeforeHistoryRef.current = "";
    try {
      localStorage.setItem("hc_sent_history", JSON.stringify(sentHistoryRef.current));
    } catch {}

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
      setInput("");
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

  const handleComposerSubmit = async () => {
    const plan = resolveComposerSubmitPlan(input, Boolean(pastedImage), uploadingFile);
    if (plan.kind === "none") return;
    if (plan.kind === "file-with-caption") {
      if (!pastedImage) return;
      const ok = await uploadEncryptedFile(pastedImage.file, plan.caption);
      if (ok) {
        setPastedImage(null);
        setInput("");
      }
      return;
    }
    const txt = plan.text;
    setInput("");
    await sendTextMessage(txt);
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

  // Global Ctrl+V clipboard image paste
  useEffect(() => {
    const onPaste = (e: ClipboardEvent) => {
      if (!sessionRef.current) return;
      const items = e.clipboardData?.items;
      if (!items) return;
      for (const item of Array.from(items)) {
        if (item.type.startsWith("image/")) {
          const file = item.getAsFile();
          if (file) {
            e.preventDefault();
            setPastedImage({ file, previewUrl: URL.createObjectURL(file) });
            break;
          }
        }
      }
    };
    window.addEventListener("paste", onPaste);
    return () => window.removeEventListener("paste", onPaste);
  }, []);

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

  const slashSuggestions = input.startsWith("/") && !input.includes(" ")
    ? SLASH_COMMANDS.filter((c) => c.cmd.startsWith(input.toLowerCase()))
    : [];
  const mentionMatch = input.match(/@([a-zA-Z0-9_-]*)$/);
  const mentionSuggestions = mentionMatch
    ? members.filter((m) => m.username.toLowerCase().startsWith(mentionMatch[1].toLowerCase()))
    : [];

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

      {/* Mobile backdrop */}
      {mobileMenuOpen && (
        <div
          onClick={() => setMobileMenuOpen(false)}
          className="fixed inset-0 z-30 bg-black/60 md:hidden"
        />
      )}

      {/* Sidebar */}
      <aside
        data-testid="sidebar-panel"
        style={{ width: typeof window !== "undefined" && window.innerWidth >= 768 ? sidebarWidth : undefined }}
        className={`${
          mobileMenuOpen ? "fixed inset-y-0 left-0 z-40 flex w-72" : "hidden md:flex"
        } shrink-0 flex-col bg-[#2b2d31] ${
          sidebarSide === "right" ? "border-l border-zinc-800" : "border-r border-zinc-800"
        }`}
      >
        <div className="flex items-center justify-between border-b border-zinc-800 px-3 py-3">
          <div className="flex items-center gap-2 min-w-0" title={wsConnected ? "Подключено (WebSocket)" : "Подключение к серверу..."}>
            <span className={`h-2.5 w-2.5 shrink-0 rounded-full ${wsConnected ? "bg-emerald-500" : "bg-amber-500 animate-pulse"}`} />
            <span className="truncate font-semibold text-sm">{session.username}</span>
            {isStagingHost && (
              <span
                data-testid="staging-env-badge"
                title="Тестовый контур (общая база с hc.nexxrt.com)"
                className="shrink-0 rounded bg-amber-500/20 border border-amber-500/40 px-1.5 py-0.5 text-[9px] font-bold uppercase tracking-wide text-amber-300"
              >
                STAGING
              </span>
            )}
            {!wsConnected && showReconnectingBanner && <span className="text-[10px] text-amber-400">Подключение...</span>}
          </div>
          <div className="flex items-center gap-1">
            <button
              data-testid="swap-sidebar-btn"
              onClick={() => {
                const next = sidebarSide === "left" ? "right" : "left";
                setSidebarSide(next);
                try { localStorage.setItem("hc_sidebar_side", next); } catch {}
              }}
              title="Переместить панель влево/вправо"
              className="rounded p-1.5 text-zinc-400 hover:bg-zinc-700 hover:text-white"
            >
              <ArrowLeftRight className="h-3.5 w-3.5" />
            </button>
            {session.role === "admin" && (
              <button
                data-testid="open-admin-panel-btn"
                onClick={() => {
                  setSettingsInitialTab("mcp_keys");
                  setShowSettings(true);
                }}
                title="Администрирование (MCP-ключи и чат-боты)"
                className="rounded p-1.5 text-indigo-400 hover:bg-zinc-700 hover:text-indigo-200"
              >
                <Shield className="h-4 w-4" />
              </button>
            )}
            <button
              onClick={() => {
                setSettingsInitialTab("profile");
                setShowSettings(true);
              }}
              title="Настройки"
              className="rounded p-1.5 text-zinc-400 hover:bg-zinc-700 hover:text-white"
            >
              <Settings className="h-4 w-4" />
            </button>
          </div>
        </div>

        {/* Presence Status Selector */}
        <div className="flex items-center gap-1 border-b border-zinc-800 px-3 py-1.5 text-[11px]">
          {(
            [
              { id: "online", label: "В сети", dot: "bg-emerald-500" },
              { id: "dnd", label: "Не беспокоить", dot: "bg-rose-500" },
            ] as const
          ).map((st) => (
            <button
              key={st.id}
              data-testid={`presence-btn-${st.id}`}
              onClick={() => {
                setMyPresenceStatus(st.id);
                sendWsEvent(wsRef.current, "presence.status", { status: st.id });
              }}
              className={`flex flex-1 items-center justify-center gap-1 rounded px-1.5 py-1 font-medium transition ${
                myPresenceStatus === st.id
                  ? "bg-zinc-700/80 text-white"
                  : "text-zinc-400 hover:bg-zinc-800 hover:text-zinc-200"
              }`}
              title={`Статус: ${st.label}`}
            >
              <span className={`h-2 w-2 shrink-0 rounded-full ${st.dot}`} />
              <span className="truncate">{st.label}</span>
            </button>
          ))}
        </div>

        <div className="flex flex-1 flex-col overflow-hidden">
          {sidebarOrder.map((sec) => {
            const onDragStart = () => setDragSection(sec);
            const onDropSection = () => {
              if (!dragSection || dragSection === sec) return;
              setSidebarOrder((prev) => {
                const next = [...prev];
                const fromIdx = next.indexOf(dragSection);
                const toIdx = next.indexOf(sec);
                if (fromIdx === -1 || toIdx === -1) return prev;
                next.splice(fromIdx, 1);
                next.splice(toIdx, 0, dragSection);
                try { localStorage.setItem("hc_sidebar_order", JSON.stringify(next)); } catch {}
                return next;
              });
              setDragSection(null);
            };

            if (sec === "channels") {
              return (
                <div
                  key="channels"
                  data-testid="section-channels"
                  draggable
                  onDragStart={onDragStart}
                  onDragOver={(e) => e.preventDefault()}
                  onDrop={onDropSection}
                  className="shrink-0"
                >
                  <div className="px-3 pt-3 pb-1 flex items-center justify-between text-[11px] font-semibold uppercase text-zinc-400 cursor-grab active:cursor-grabbing">
                    <span className="flex items-center gap-1">
                      <GripVertical className="h-3 w-3 text-zinc-500" />
                      Текстовые каналы
                    </span>
                    {session.role === "admin" && (
                      <button
                        onClick={async () => {
                          const name = prompt("Название канала:");
                          if (name?.trim()) {
                            await apiFetch("/api/channels", { method: "POST", body: JSON.stringify({ name: name.trim() }) });
                            await refreshChannels();
                          }
                        }}
                        className="hover:text-white"
                        title="Создать канал"
                      >
                        <Plus className="h-4 w-4" />
                      </button>
                    )}
                  </div>
                  <div className="space-y-0.5 px-2">
                    {channels.map((c) => (
                      <div
                        key={c.channel_id}
                        onContextMenu={(e) => {
                          e.preventDefault();
                          e.stopPropagation();
                          setContextMenu({ x: e.clientX, y: e.clientY, kind: "channel", channel: c });
                        }}
                        className={`group/ch flex items-center rounded-md pr-1 transition ${
                          activeChannelId === c.channel_id ? "bg-zinc-700/80 text-white font-medium" : "text-zinc-400 hover:bg-zinc-800 hover:text-zinc-200"
                        }`}
                      >
                        <button
                          onClick={() => {
                            setActiveChannelId(c.channel_id);
                            setUnreadBelow(0);
                            setUnreadByChannel((prev) => ({ ...prev, [c.channel_id]: 0 }));
                            isAtBottomRef.current = true;
                            setIsAtBottom(true);
                            bcRef.current?.postMessage({ type: "channel", channelId: c.channel_id });
                            loadChannelMessages(c.channel_id, 0).catch(() => {});
                            setTimeout(() => {
                              if (feedRef.current) feedRef.current.scrollTop = feedRef.current.scrollHeight;
                            }, 40);
                          }}
                          className="flex flex-1 min-w-0 items-center justify-between gap-2 px-2 py-1.5 text-sm"
                        >
                          <span className="flex min-w-0 items-center gap-2">
                            <Hash className="h-4 w-4 shrink-0 text-zinc-400" />
                            <span className="truncate">{c.name}</span>
                            {c.allowed_users && c.allowed_users.length > 0 && (
                              <span title="Ограниченный доступ" className="text-amber-400 text-[10px]">🔒</span>
                            )}
                          </span>
                          {(unreadByChannel[c.channel_id] || 0) > 0 && activeChannelId !== c.channel_id && (
                            <span
                              data-testid={`unread-badge-${c.channel_id}`}
                              className="rounded-full bg-rose-600 px-1.5 py-0.5 text-[10px] font-bold text-white"
                            >
                              {unreadByChannel[c.channel_id]}
                            </span>
                          )}
                        </button>
                        {session?.role === "admin" && (
                          <button
                            data-testid={`channel-settings-btn-${c.channel_id}`}
                            onClick={(e) => {
                              e.stopPropagation();
                              setEditingChannel(c);
                              setEditChannelName(c.name);
                              setEditChannelAllowed(c.allowed_users || []);
                            }}
                            title="Настройки канала"
                            className="hidden shrink-0 rounded p-1 text-zinc-400 hover:bg-zinc-600 hover:text-white group-hover/ch:block"
                          >
                            <Settings className="h-3.5 w-3.5" />
                          </button>
                        )}
                      </div>
                    ))}
                  </div>
                  {/* Collaborative tools placed directly under Text Channels */}
                  <div className="mt-2 space-y-0.5 border-t border-zinc-800/80 px-2 pt-2">
                    <button
                      data-testid="sidebar-whiteboard-btn"
                      onClick={() => {
                        setShowBoard(true);
                        setMobileMenuOpen(false);
                      }}
                      className="flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-sm text-zinc-300 transition hover:bg-zinc-800 hover:text-white"
                    >
                      <PenTool className="h-4 w-4 shrink-0 text-indigo-400" />
                      <span className="truncate">Доска (Whiteboard)</span>
                    </button>
                    <button
                      data-testid="sidebar-kanban-btn"
                      onClick={() => {
                        setShowKanban(true);
                        setMobileMenuOpen(false);
                      }}
                      className="flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-sm text-zinc-300 transition hover:bg-zinc-800 hover:text-white"
                    >
                      <KanbanSquare className="h-4 w-4 shrink-0 text-emerald-400" />
                      <span className="truncate">Задачи (Kanban)</span>
                    </button>
                  </div>
                </div>
              );
            }

            if (sec === "members") {
              return (
                <div
                  key="members"
                  data-testid="section-members"
                  draggable
                  onDragStart={onDragStart}
                  onDragOver={(e) => e.preventDefault()}
                  onDrop={onDropSection}
                  className="flex min-h-0 flex-1 flex-col"
                >
                  <div className="mt-3 px-3 pb-1 flex items-center justify-between text-[11px] font-semibold uppercase text-zinc-400 cursor-grab active:cursor-grabbing">
                    <span className="flex items-center gap-1">
                      <GripVertical className="h-3 w-3 text-zinc-500" />
                      Участники ({members.length})
                    </span>
                    {session.role === "admin" && (
                      <button
                        onClick={async () => {
                          const res = await apiFetch("/api/invites", { method: "POST" });
                          setInviteModalCode(res.invite_code);
                        }}
                        className="flex items-center gap-1 text-indigo-400 hover:text-indigo-300"
                      >
                        <UserPlus className="h-3.5 w-3.5" /> Инвайт
                      </button>
                    )}
                  </div>
                  <div className="flex-1 overflow-y-auto px-2 space-y-1">
                    {members.map((m) => {
                      const isSelf = m.user_id === session.userId;
                      return (
                        <div
                          key={m.user_id}
                          data-testid={`member-item-${m.username}`}
                          onClick={() => setProfileModalUser(m)}
                          onContextMenu={(e) => {
                            e.preventDefault();
                            e.stopPropagation();
                            setContextMenu({ x: e.clientX, y: e.clientY, kind: "member", member: m });
                          }}
                          className="flex cursor-pointer items-center justify-between rounded-md px-2 py-1.5 hover:bg-zinc-800/60"
                        >
                          <div className="min-w-0 flex-1">
                            <div className="flex items-center gap-1.5 min-w-0">
                              <div className="relative h-6 w-6 shrink-0">
                                <div
                                  style={{ backgroundColor: m.avatar_color || "#5865F2" }}
                                  className="flex h-full w-full items-center justify-center overflow-hidden rounded-full text-[10px] font-bold text-white"
                                >
                                  {m.avatar_url ? (
                                    <img src={m.avatar_url} alt="" className="h-full w-full object-cover" />
                                  ) : (
                                    (m.display_name || m.username)[0]?.toUpperCase()
                                  )}
                                </div>
                                <span
                                  className={`absolute -bottom-0.5 -right-0.5 z-10 h-2.5 w-2.5 rounded-full ring-2 ring-[#2b2d31] ${
                                    !m.online
                                      ? "bg-zinc-600"
                                      : m.presence_status === "dnd"
                                        ? "bg-rose-500"
                                        : m.presence_status === "idle"
                                          ? "bg-amber-400"
                                          : "bg-emerald-500"
                                  }`}
                                />
                              </div>
                              <span className="truncate text-sm font-medium">{isSelf ? `${m.display_name || m.username} (Вы)` : (m.display_name || m.username)}</span>
                              {m.is_bot && (
                                <span
                                  data-testid={`bot-badge-${m.username}`}
                                  className="shrink-0 rounded bg-emerald-600/25 px-1.5 py-0.5 text-[9px] font-bold uppercase tracking-wide text-emerald-300"
                                >
                                  BOT
                                </span>
                              )}
                              {m.online && m.platforms?.includes("desktop") && (
                                <span title="Компьютер / Браузер" className="shrink-0 text-zinc-400">
                                  <Monitor className="h-3 w-3" />
                                </span>
                              )}
                              {m.online && m.platforms?.includes("mobile") && (
                                <span title="Мобильное устройство" className="shrink-0 text-zinc-400">
                                  <Smartphone className="h-3 w-3" />
                                </span>
                              )}
                              {m.status_text && (
                                <span
                                  style={{ backgroundColor: m.status_color || "#5865F2" }}
                                  className="shrink-0 max-w-[110px] truncate rounded-full px-2 py-0.5 text-[10px] font-semibold text-white"
                                >
                                  {m.status_text}
                                </span>
                              )}
                            </div>
                          </div>
                          {!isSelf && !m.is_bot && callStatus === "idle" && (
                            <div className="flex items-center gap-1 ml-1" onClick={(e) => e.stopPropagation()}>
                              <button
                                data-testid={`call-audio-${m.username}`}
                                onClick={() => startCall(m.user_id, false)}
                                title={m.online ? "Аудиозвонок" : "Позвонить (офлайн — отправит push)"}
                                className={`rounded p-1 hover:bg-zinc-700 hover:text-emerald-400 ${m.online ? "text-zinc-400" : "text-zinc-500"}`}
                              >
                                <Phone className="h-3.5 w-3.5" />
                              </button>
                              <button
                                data-testid={`call-video-${m.username}`}
                                onClick={() => startCall(m.user_id, true)}
                                title={m.online ? "Видеозвонок" : "Видеозвонок (офлайн — отправит push)"}
                                className={`rounded p-1 hover:bg-zinc-700 hover:text-indigo-400 ${m.online ? "text-zinc-400" : "text-zinc-500"}`}
                              >
                                <Video className="h-3.5 w-3.5" />
                              </button>
                            </div>
                          )}
                        </div>
                      );
                    })}
                  </div>
                </div>
              );
            }

            return (
              <div
                key="tamagotchi"
                data-testid="section-tamagotchi"
                draggable
                onDragStart={onDragStart}
                onDragOver={(e) => e.preventDefault()}
                onDrop={onDropSection}
                className="shrink-0 border-t border-zinc-800 p-2 cursor-grab active:cursor-grabbing"
              >
                <TamagotchiPet
                  lastMessageAt={lastMessageAt}
                  scared={peeActive || doodooActive || megadoodooActive}
                  wsConnected={wsConnected}
                  pingMs={pingMs}
                  serverLoadHigh={Boolean(serverMetrics?.load_high)}
                  onClick={() => setShowMonitor(true)}
                />
              </div>
            );
          })}
        </div>
      </aside>

      {/* Resizable Sidebar Border */}
      <div
        data-testid="sidebar-resizer"
        title="Потяните, чтобы изменить ширину панели"
        onMouseDown={(e) => {
          e.preventDefault();
          const startX = e.clientX;
          const startW = sidebarWidth;
          const onMove = (ev: MouseEvent) => {
            const dx = sidebarSide === "right" ? startX - ev.clientX : ev.clientX - startX;
            const next = Math.max(200, Math.min(480, startW + dx));
            setSidebarWidth(next);
          };
          const onUp = () => {
            window.removeEventListener("mousemove", onMove);
            window.removeEventListener("mouseup", onUp);
            setSidebarWidth((w) => {
              try { localStorage.setItem("hc_sidebar_width", String(w)); } catch {}
              return w;
            });
          };
          window.addEventListener("mousemove", onMove);
          window.addEventListener("mouseup", onUp);
        }}
        className="hidden md:block w-1.5 shrink-0 cursor-col-resize bg-transparent hover:bg-indigo-500/60 transition-colors"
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

        {/* Top Header */}
        <header className="sticky top-0 z-30 flex h-12 shrink-0 items-center justify-between border-b border-zinc-800 bg-[#313338]/95 px-3 md:px-4 gap-2 backdrop-blur-sm">
          <div className="flex items-center gap-2 font-semibold min-w-0">
            <button
              data-testid="mobile-menu-btn"
              onClick={() => setMobileMenuOpen((v) => !v)}
              className="rounded p-1.5 text-zinc-300 hover:bg-zinc-700 md:hidden"
              title="Меню"
            >
              <Menu className="h-5 w-5" />
            </button>
            <Hash className="h-4 w-4 shrink-0 text-zinc-400" />
            <span className="truncate">{channels.find((c) => c.channel_id === activeChannelId)?.name || "общий"}</span>
          </div>
          <div className="flex items-center gap-2 shrink-0 relative">
            <button
              data-testid="media-player-btn"
              onClick={() => setShowMediaPlayer((v) => !v)}
              title="Общий плеер (YouTube / mp3)"
              className={`flex items-center gap-1 rounded px-2 py-1 text-xs font-medium transition ${
                showMediaPlayer ? "bg-indigo-600 text-white" : "text-zinc-300 hover:bg-zinc-700 hover:text-white"
              }`}
            >
              <Music className="h-3.5 w-3.5" />
              <span className="hidden sm:inline">Плеер</span>
            </button>
            <button
              data-testid="files-drawer-btn"
              onClick={() => setShowFilesDrawer((v) => !v)}
              title="Файлы"
              className={`flex items-center gap-1 rounded px-2 py-1 text-xs font-medium transition ${
                showFilesDrawer ? "bg-indigo-600 text-white" : "text-zinc-300 hover:bg-zinc-700 hover:text-white"
              }`}
            >
              <FolderOpen className="h-3.5 w-3.5" />
              <span className="hidden sm:inline">Файлы</span>
            </button>
            <button
              onClick={() => setShowPinnedModal(true)}
              title="Закреплённые сообщения"
              className="relative rounded p-1.5 text-zinc-400 hover:bg-zinc-700 hover:text-white"
            >
              <Pin className="h-4 w-4" />
              {pinnedMsgs.length > 0 && (
                <span className="absolute -right-1 -top-1 rounded-full bg-indigo-600 px-1 text-[10px] text-white">
                  {pinnedMsgs.length}
                </span>
              )}
            </button>
            <div className="relative flex items-center gap-1">
              <div className="relative">
                <Search className="absolute left-2.5 top-2 h-3.5 w-3.5 text-zinc-400" />
                <input
                  value={searchQuery}
                  onChange={(e) => {
                    const val = e.target.value;
                    setSearchQuery(val);
                    setSearchMatchIdx(0);
                    pendingSearchJumpRef.current = Boolean(val.trim());
                  }}
                  onKeyDown={(e) => {
                    if (e.key === "Enter" && searchMatches.length > 0) {
                      e.preventDefault();
                      const nextIdx = (searchMatchIdx + 1) % searchMatches.length;
                      setSearchMatchIdx(nextIdx);
                      jumpToMessage(searchMatches[searchMatches.length - 1 - nextIdx].message_id);
                    }
                  }}
                  placeholder="Поиск..."
                  className="w-28 sm:w-44 rounded-md border border-zinc-700 bg-[#1e1f22] py-1 pl-8 pr-2 text-xs text-zinc-100 outline-none focus:border-indigo-500"
                />
              </div>
              {searchQuery.trim() && (
                <div className="flex items-center gap-0.5 rounded-md border border-zinc-700 bg-[#1e1f22] px-1.5 py-0.5 text-[11px] text-zinc-300">
                  <span>{searchMatches.length > 0 ? `${searchMatchIdx + 1}/${searchMatches.length}` : "0/0"}</span>
                  {searchMatches.length > 0 && (
                    <>
                      <button
                        onClick={() => {
                          const nextIdx = (searchMatchIdx + 1) % searchMatches.length;
                          setSearchMatchIdx(nextIdx);
                          jumpToMessage(searchMatches[searchMatches.length - 1 - nextIdx].message_id);
                        }}
                        title="Предыдущее совпадение"
                        className="rounded p-0.5 hover:bg-zinc-700"
                      >
                        <ChevronUp className="h-3 w-3" />
                      </button>
                      <button
                        onClick={() => {
                          const nextIdx = (searchMatchIdx - 1 + searchMatches.length) % searchMatches.length;
                          setSearchMatchIdx(nextIdx);
                          jumpToMessage(searchMatches[searchMatches.length - 1 - nextIdx].message_id);
                        }}
                        title="Следующее совпадение"
                        className="rounded p-0.5 hover:bg-zinc-700"
                      >
                        <ChevronDown className="h-3 w-3" />
                      </button>
                    </>
                  )}
                  <button
                    onClick={() => { setSearchQuery(""); setSearchMatchIdx(0); }}
                    title="Сбросить поиск"
                    className="rounded p-0.5 text-zinc-400 hover:bg-zinc-700 hover:text-white"
                  >
                    <X className="h-3 w-3" />
                  </button>
                </div>
              )}
            </div>
          </div>
        </header>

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

        {/* Files Right-Side Panel with Search, Filters & List/Tile Toggle */}
        {showFilesDrawer && (
          <div
            data-testid="files-drawer"
            className="animate-drawer-right fixed right-0 top-12 bottom-0 z-40 flex w-80 sm:w-96 flex-col border-l border-zinc-800 bg-[#2b2d31] p-4 shadow-2xl"
          >
            <div className="mb-3 flex items-center justify-between">
              <span className="text-xs font-bold uppercase text-zinc-300">Файлы в чате</span>
              <div className="flex items-center gap-1">
                <button
                  data-testid="files-view-list"
                  onClick={() => setFilesViewMode("list")}
                  title="Список"
                  className={`rounded p-1 ${filesViewMode === "list" ? "bg-indigo-600 text-white" : "bg-[#1e1f22] text-zinc-400 hover:text-white"}`}
                >
                  <List className="h-3.5 w-3.5" />
                </button>
                <button
                  data-testid="files-view-grid"
                  onClick={() => setFilesViewMode("grid")}
                  title="Плитка"
                  className={`rounded p-1 ${filesViewMode === "grid" ? "bg-indigo-600 text-white" : "bg-[#1e1f22] text-zinc-400 hover:text-white"}`}
                >
                  <LayoutGrid className="h-3.5 w-3.5" />
                </button>
                <button onClick={() => setShowFilesDrawer(false)} className="ml-1 rounded p-1 text-zinc-400 hover:bg-zinc-700 hover:text-white">
                  <X className="h-4 w-4" />
                </button>
              </div>
            </div>
            <input
              data-testid="files-search-input"
              value={filesSearch}
              onChange={(e) => setFilesSearch(e.target.value)}
              placeholder="Поиск по файлам..."
              className="mb-2 w-full rounded-md border border-zinc-700 bg-[#1e1f22] px-2.5 py-1.5 text-xs text-white outline-none focus:border-indigo-500"
            />
            <div className="mb-3 flex flex-wrap items-center gap-1.5">
              {(["all", "image", "doc", "media"] as const).map((flt) => (
                <button
                  key={flt}
                  onClick={() => setFilesFilter(flt)}
                  className={`rounded-md px-2 py-0.5 text-[11px] font-medium ${
                    filesFilter === flt ? "bg-indigo-600 text-white" : "bg-[#1e1f22] text-zinc-400 hover:text-white"
                  }`}
                >
                  {flt === "all" ? "Все" : flt === "image" ? "Картинки" : flt === "doc" ? "Документы" : "Аудио/Видео"}
                </button>
              ))}
            </div>
            <div className={`flex-1 overflow-y-auto ${filesViewMode === "grid" ? "grid grid-cols-2 gap-2 content-start" : "space-y-1.5"}`}>
              {(() => {
                const fileMsgs = messages.filter((m) => {
                  if (!m.file_blob_id) return false;
                  const name = (m.file_name || "").toLowerCase();
                  if (filesSearch && !name.includes(filesSearch.toLowerCase())) return false;
                  if (filesFilter === "image") return isImageName(m.file_name);
                  if (filesFilter === "media") return /\.(mp3|wav|ogg|mp4|webm|mov)$/i.test(name);
                  if (filesFilter === "doc") return !isImageName(m.file_name) && !/\.(mp3|wav|ogg|mp4|webm|mov)$/i.test(name);
                  return true;
                });
                if (fileMsgs.length === 0) {
                  return <div className="col-span-2 py-6 text-center text-xs text-zinc-500">Файлы не найдены</div>;
                }
                return fileMsgs.map((fm) => {
                  const isDel = allFilesDeleted || deletedBlobIds.has(fm.file_blob_id!);
                  if (filesViewMode === "grid") {
                    return (
                      <div key={fm.message_id} data-testid="files-grid-item" className="flex flex-col justify-between rounded-lg border border-zinc-700/70 bg-[#1e1f22] p-2 text-xs">
                        <div className="mb-1.5 flex h-20 items-center justify-center overflow-hidden rounded bg-zinc-900">
                          {isImageName(fm.file_name) && !isDel ? (
                            <FileGridThumb msg={fm} loader={() => fetchDecryptedFile(fm)} />
                          ) : (
                            <FolderOpen className="h-6 w-6 text-zinc-500" />
                          )}
                        </div>
                        <div className="min-w-0">
                          <div className="truncate font-medium text-zinc-200" title={fm.file_name}>{fm.file_name}</div>
                          <div className="text-[10px] text-zinc-500">{formatBytes(fm.file_size)}</div>
                          {isDel && <div className="text-[10px] text-rose-400">Файл удалён</div>}
                        </div>
                        <div className="mt-1.5 flex items-center gap-1">
                          <button onClick={() => jumpToMessage(fm.message_id, fm.channel_id)} className="flex-1 rounded bg-zinc-700 px-1.5 py-0.5 text-[10px] text-zinc-200 hover:bg-zinc-600">
                            Чат
                          </button>
                          {!isDel && (
                            <button onClick={() => saveFileAs(fm)} className="flex-1 rounded bg-indigo-600 px-1.5 py-0.5 text-[10px] text-white hover:bg-indigo-500">
                              Скачать
                            </button>
                          )}
                        </div>
                      </div>
                    );
                  }
                  return (
                    <div key={fm.message_id} data-testid="files-list-item" className="flex items-center justify-between gap-2 rounded-lg border border-zinc-700/70 bg-[#1e1f22] px-3 py-2 text-xs">
                      <div className="min-w-0 flex-1">
                        <div className="font-medium text-zinc-200 truncate" title={fm.file_name}>{fm.file_name}</div>
                        <div className="text-[10px] text-zinc-500">
                          {formatBytes(fm.file_size)}
                          {isDel && <span className="ml-2 text-rose-400">(Файл удалён)</span>}
                        </div>
                      </div>
                      <div className="flex items-center gap-1 shrink-0">
                        <button onClick={() => jumpToMessage(fm.message_id, fm.channel_id)} className="rounded bg-zinc-700 px-2 py-0.5 text-[11px] text-zinc-200 hover:bg-zinc-600">
                          К сообщению
                        </button>
                        {!isDel && (
                          <button onClick={() => saveFileAs(fm)} className="rounded bg-indigo-600 px-2 py-0.5 text-[11px] text-white hover:bg-indigo-500">
                            Скачать
                          </button>
                        )}
                      </div>
                    </div>
                  );
                });
              })()}
            </div>
          </div>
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

        {/* Active Call Stage (Docked or Floating PiP Window) */}
        {callStatus !== "idle" && (
          <div
            data-testid="active-call-stage"
            data-floating={floatingCall ? "true" : "false"}
            style={floatingCall ? { right: floatingPos.x, bottom: floatingPos.y } : undefined}
            className={
              floatingCall
                ? "fixed z-40 w-80 sm:w-96 rounded-2xl border border-zinc-700 bg-[#111214]/95 p-3 shadow-2xl backdrop-blur"
                : "relative border-b border-zinc-800 bg-[#111214] p-3"
            }
          >
            <div
              onMouseDown={
                floatingCall
                  ? (e) => {
                      const sx = e.clientX;
                      const sy = e.clientY;
                      const start = { ...floatingPos };
                      const onMove = (ev: MouseEvent) => {
                        setFloatingPos({
                          x: Math.max(8, start.x - (ev.clientX - sx)),
                          y: Math.max(8, start.y - (ev.clientY - sy)),
                        });
                      };
                      const onUp = () => {
                        window.removeEventListener("mousemove", onMove);
                        window.removeEventListener("mouseup", onUp);
                      };
                      window.addEventListener("mousemove", onMove);
                      window.addEventListener("mouseup", onUp);
                    }
                  : undefined
              }
              className={`mb-2 flex items-center justify-between text-xs text-zinc-400 ${floatingCall ? "cursor-move" : ""}`}
            >
              <span className="flex items-center gap-1.5 font-medium text-emerald-400">
                <span className={`h-2 w-2 rounded-full ${callStatus === "connected" ? "bg-emerald-500" : "bg-amber-400 animate-pulse"}`} />
                {callStatus === "calling"
                  ? "Вызов..."
                  : callStatus === "ringing"
                  ? "Входящий..."
                  : mediaE2eeActive
                  ? "Звонок (E2EE Media v4 + DTLS-SRTP)"
                  : mediaE2EEForCallRef.current
                    ? "Звонок (проверка E2EE + DTLS-SRTP)"
                    : "Звонок (DTLS-SRTP)"}
              </span>
              <div className="flex items-center gap-2 text-[11px] text-zinc-400">
                <span>ICE: {iceState}</span>
                {(iceState === "checking" || iceState === "disconnected" || iceState === "failed") && (
                  <button
                    onClick={async () => {
                      const pc = pcRef.current;
                      if (!pc) return;
                      try {
                        pc.restartIce();
                        const offer = await pc.createOffer({ iceRestart: true });
                        await pc.setLocalDescription(offer);
                        sendEncryptedSignal({ kind: "call.offer", sdp: offer.sdp, sdpType: offer.type, video: camOn || screenOnRef.current });
                      } catch {}
                    }}
                    className="rounded bg-zinc-800 px-2 py-0.5 text-[10px] text-amber-300 hover:bg-zinc-700"
                  >
                    Переподключить ICE
                  </button>
                )}
                {callStatus === "connected" && (
                  <span data-testid="call-timer" className="rounded bg-zinc-800/90 px-2 py-0.5 font-mono text-xs font-semibold text-emerald-300">
                    {formatDuration(callElapsedSec)}
                  </span>
                )}
                <button
                  data-testid="floating-call-btn"
                  onClick={async () => {
                    // 1) Native Android Picture-in-Picture
                    const android = getAndroidBridge() as (ReturnType<typeof getAndroidBridge> & { enterPip?: () => void }) | null;
                    if (android?.enterPip) {
                      android.enterPip();
                      setFloatingCall(true);
                      return;
                    }
                    // 2) Native Windows WebView2 Always-on-Top Mini Window
                    const wv = (window as unknown as { chrome?: { webview?: { postMessage?: (m: unknown) => void } } }).chrome?.webview;
                    if (wv?.postMessage) {
                      const next = !floatingCall;
                      wv.postMessage({ type: "pip.toggle", active: next });
                      setFloatingCall(next);
                      return;
                    }
                    // 3) Desktop Browser OS-level Picture-in-Picture for active video
                    if (typeof document !== "undefined" && document.pictureInPictureEnabled) {
                      try {
                        if (document.pictureInPictureElement) {
                          await document.exitPictureInPicture();
                          setFloatingCall(false);
                          return;
                        }
                        const vid = document.querySelector('[data-testid="call-stage"] video') as HTMLVideoElement | null;
                        if (vid && vid.readyState >= 1 && vid.videoWidth > 0) {
                          await vid.requestPictureInPicture();
                          return;
                        }
                      } catch {}
                    }
                    // 4) Fallback compact in-app floating call window
                    setFloatingCall((v) => !v);
                  }}
                  title={floatingCall ? "Закрепить обратно" : "Картинка в картинке (PiP)"}
                  className="rounded p-1 text-zinc-300 hover:bg-zinc-800 hover:text-white"
                >
                  <PictureInPicture2 className="h-3.5 w-3.5" />
                </button>
              </div>
            </div>
            <div
              data-testid="call-connection-status"
              role="status"
              className={`mb-2 rounded-md border px-2.5 py-1.5 text-[11px] ${
                callConnectionInfo.tone === "good"
                  ? "border-emerald-800/70 bg-emerald-950/30 text-emerald-200"
                  : callConnectionInfo.tone === "error"
                    ? "border-rose-800/70 bg-rose-950/30 text-rose-200"
                    : callConnectionInfo.tone === "warning"
                      ? "border-amber-800/70 bg-amber-950/30 text-amber-200"
                      : "border-zinc-700 bg-zinc-900/70 text-zinc-300"
              }`}
            >
              <span className="font-semibold">{callConnectionInfo.label}</span>
              <span className="ml-1.5">{callConnectionInfo.hint}</span>
            </div>
            <div style={{ height: floatingCall ? 150 : callStageHeight }} className="flex gap-2">
              {remoteStreams.map((rs, idx) => {
                const hasVideo = rs.stream.getVideoTracks().some((t) => t.readyState === "live");
                const peerMember = peerUserIdRef.current ? memberMap[peerUserIdRef.current] : undefined;
                const peerName = peerMember?.display_name || peerMember?.username || "Собеседник";
                const lbl = idx === 0 ? peerName : `Экран (${peerName})`;
                const peerPref = peerUserIdRef.current ? streamAudioPrefs[peerUserIdRef.current] : undefined;
                const streamPref = streamAudioPrefs[rs.id];
                const effMuted = Boolean(streamPref?.muted || (idx === 0 && peerPref?.muted));
                const effVol = streamPref?.volume ?? (idx === 0 ? peerPref?.volume : undefined) ?? 1;
                const rxDebug = [
                  streamStats.inRes || "",
                  `${streamStats.inFps} FPS`,
                  `${streamStats.inBitrateMbps} Mbps`,
                  streamStats.inCodec || "",
                  `${streamStats.rttMs ?? pingMs} ms`,
                ].filter(Boolean).join(" • ");
                return hasVideo ? (
                  <div
                    key={rs.id}
                    onContextMenu={(e) => {
                      e.preventDefault();
                      setAudioContextMenu({ x: e.clientX, y: e.clientY, targetId: rs.id, label: lbl });
                    }}
                    className="relative flex-1 overflow-hidden rounded-lg bg-black"
                  >
                    <VideoTile
                      stream={rs.stream}
                      mirror={false}
                      muted={effMuted}
                      volume={effVol}
                      audioOutputId={clientSettings.audioOutputId}
                      label={lbl}
                      statsText={rxDebug}
                      onFullscreen={() => setFullscreenStream(rs.stream)}
                    />
                  </div>
                ) : (
                  <AudioStreamTile
                    key={rs.id}
                    stream={rs.stream}
                    muted={effMuted}
                    volume={effVol}
                    avatarUrl={peerMember?.avatar_url}
                    audioOutputId={clientSettings.audioOutputId}
                    label={lbl}
                    onContextMenu={(e) => {
                      e.preventDefault();
                      setAudioContextMenu({ x: e.clientX, y: e.clientY, targetId: rs.id, label: lbl });
                    }}
                  />
                );
              })}
              {screenOn && screenStream && screenStream.getVideoTracks().some((t) => t.readyState === "live") && (
                <div className="relative flex-1 overflow-hidden rounded-lg bg-black">
                  <VideoTile
                    stream={screenStream}
                    mirror={false}
                    muted={true}
                    label="Ваш экран"
                    statsText={[
                      streamStats.outRes || "",
                      `${streamStats.outFps} FPS`,
                      `${streamStats.outBitrateMbps} Mbps`,
                      streamStats.outCodec || clientSettings.videoCodec,
                      streamStats.encoder || "",
                      `${streamStats.rttMs ?? pingMs} ms`,
                    ].filter(Boolean).join(" • ")}
                    onFullscreen={() => setFullscreenStream(screenStream)}
                  />
                </div>
              )}
              {camOn && localStream && localStream.getVideoTracks().some((t) => t.readyState === "live") && (
                <div
                  style={{
                    backgroundColor: clientSettings.callBgColor || "#000000",
                    backgroundImage: clientSettings.callBgImage ? `url(${clientSettings.callBgImage})` : undefined,
                    backgroundSize: "cover",
                    backgroundPosition: "center",
                    borderColor: clientSettings.callBorderColor || "#5865F2",
                  }}
                  className={`relative w-52 overflow-hidden rounded-lg border-2 transition-shadow ${
                    micLevel > 12 ? "ring-2 ring-emerald-400 shadow-[0_0_12px_rgba(52,211,153,0.45)]" : ""
                  }`}
                >
                  <VideoTile
                    stream={localStream}
                    mirror={true}
                    label="Вы"
                    onFullscreen={() => setFullscreenStream(localStream)}
                  />
                </div>
              )}
              {remoteStreams.length === 0 && !screenStream && !(camOn && localStream) && (
                <div className="flex flex-1 items-center justify-center rounded-lg bg-zinc-900/80 text-xs text-zinc-400">
                  Ожидание медиапотока...
                </div>
              )}
            </div>
            <div className="mt-2 flex items-center justify-center gap-2">
              <button
                data-testid="toggle-mic-btn"
                onClick={toggleMic}
                className={`relative overflow-hidden rounded-full p-2.5 ${micOn ? "bg-zinc-700" : "bg-rose-600"}`}
              >
                {micOn && (
                  <div
                    data-testid="mic-level-fill"
                    style={{ height: `${Math.max(8, micLevel)}%` }}
                    className="pointer-events-none absolute inset-x-0 bottom-0 overflow-hidden transition-all duration-100"
                  >
                    <svg viewBox="0 0 120 20" preserveAspectRatio="none" className="h-2 w-[200%] animate-water-wave fill-emerald-400/70">
                      <path d="M0 10 Q 15 0 30 10 T 60 10 T 90 10 T 120 10 L 120 20 L 0 20 Z" />
                    </svg>
                    <div className="h-full w-full bg-emerald-400/60" />
                  </div>
                )}
                <span className="relative z-10">{micOn ? <Mic className="h-4 w-4" /> : <MicOff className="h-4 w-4" />}</span>
              </button>
              <button data-testid="toggle-cam-btn" onClick={toggleCam} className={`rounded-full p-2.5 ${camOn ? "bg-indigo-600" : "bg-zinc-700"}`}>
                {camOn ? <Video className="h-4 w-4" /> : <VideoOff className="h-4 w-4" />}
              </button>
              <div className="relative flex items-center">
                <button data-testid="toggle-screen-btn" onClick={toggleScreenShare} className={`rounded-l-full p-2.5 ${screenOn ? "bg-emerald-600" : "bg-zinc-700"}`}>
                  <Monitor className="h-4 w-4" />
                </button>
                <button
                  data-testid="stream-settings-btn"
                  onClick={() => setShowStreamSettings((v) => !v)}
                  title="Устройства и настройки трансляции"
                  aria-expanded={showStreamSettings}
                  className="rounded-r-full border-l border-zinc-800 bg-zinc-700 p-2.5 hover:bg-zinc-600"
                >
                  <Sliders className="h-4 w-4" />
                </button>
                {showStreamSettings && (
                  <div
                    data-testid="stream-settings-popover"
                    className="absolute bottom-12 left-1/2 z-50 max-h-[75vh] w-80 -translate-x-1/2 space-y-2.5 overflow-y-auto rounded-xl border border-zinc-700 bg-[#2b2d31] p-3 text-xs shadow-2xl"
                  >
                    <div className="flex items-center justify-between">
                      <span className="font-bold uppercase text-zinc-400 text-[11px]">Устройства и трансляция</span>
                      <button onClick={() => setShowStreamSettings(false)}><X className="h-3.5 w-3.5 text-zinc-400" /></button>
                    </div>
                    <div className="space-y-2 border-b border-zinc-700 pb-2.5">
                      <div>
                        <label htmlFor="call-audio-input" className="mb-0.5 block text-[10px] text-zinc-400">Микрофон</label>
                        <select
                          id="call-audio-input"
                          data-testid="call-audio-input"
                          value={clientSettings.audioInputId}
                          onChange={(event) => void changeCallInputDevice("audioinput", event.target.value)}
                          className="w-full rounded border border-zinc-700 bg-[#1e1f22] px-2 py-1 text-white"
                        >
                          {clientSettings.audioInputId && !callInputDevices.some((device) =>
                            device.kind === "audioinput" && device.deviceId === clientSettings.audioInputId,
                          ) && <option value={clientSettings.audioInputId}>Ранее выбранный микрофон недоступен</option>}
                          <option value="">Микрофон по умолчанию</option>
                          {callInputDevices.filter((device) => device.kind === "audioinput").map((device, index) => (
                            <option key={`${device.deviceId}:${index}`} value={device.deviceId}>
                              {device.label || `Микрофон ${index + 1}`}
                            </option>
                          ))}
                        </select>
                      </div>
                      <div>
                        <label htmlFor="call-video-input" className="mb-0.5 block text-[10px] text-zinc-400">Камера</label>
                        <select
                          id="call-video-input"
                          data-testid="call-video-input"
                          value={clientSettings.videoInputId}
                          onChange={(event) => void changeCallInputDevice("videoinput", event.target.value)}
                          className="w-full rounded border border-zinc-700 bg-[#1e1f22] px-2 py-1 text-white"
                        >
                          {clientSettings.videoInputId && !callInputDevices.some((device) =>
                            device.kind === "videoinput" && device.deviceId === clientSettings.videoInputId,
                          ) && <option value={clientSettings.videoInputId}>Ранее выбранная камера недоступна</option>}
                          <option value="">Камера по умолчанию</option>
                          {callInputDevices.filter((device) => device.kind === "videoinput").map((device, index) => (
                            <option key={`${device.deviceId}:${index}`} value={device.deviceId}>
                              {device.label || `Камера ${index + 1}`}
                            </option>
                          ))}
                        </select>
                      </div>
                      {callDeviceError ? (
                        <p role="status" className="text-[10px] text-amber-300">{callDeviceError}</p>
                      ) : (
                        <p className="text-[10px] text-zinc-500">
                          Если разрешение ещё не выдано, названия устройств могут быть скрыты браузером. Выбор сохраняется только на этом устройстве.
                        </p>
                      )}
                    </div>
                    <div className="grid grid-cols-2 gap-2">
                      <div>
                        <label className="block text-[10px] text-zinc-400 mb-0.5">Разрешение</label>
                        <select
                          value={clientSettings.screenResolution}
                          onChange={(e) => {
                            const next = { ...clientSettings, screenResolution: e.target.value as ClientSettings["screenResolution"] };
                            setClientSettings(next);
                            localStorage.setItem("hc_client_settings", JSON.stringify(next));
                            applyLiveCallSettings(clientSettings, next);
                          }}
                          className="w-full rounded border border-zinc-700 bg-[#1e1f22] px-2 py-1 text-white"
                        >
                          <option value="720p">720p</option>
                          <option value="1080p">1080p</option>
                          <option value="1440p">1440p</option>
                          <option value="4k">4K</option>
                        </select>
                      </div>
                      <div>
                        <label className="block text-[10px] text-zinc-400 mb-0.5">FPS</label>
                        <select
                          value={clientSettings.screenFps}
                          onChange={(e) => {
                            const next = { ...clientSettings, screenFps: e.target.value as ClientSettings["screenFps"] };
                            setClientSettings(next);
                            localStorage.setItem("hc_client_settings", JSON.stringify(next));
                            applyLiveCallSettings(clientSettings, next);
                          }}
                          className="w-full rounded border border-zinc-700 bg-[#1e1f22] px-2 py-1 text-white"
                        >
                          <option value="15">15</option>
                          <option value="30">30</option>
                          <option value="60">60</option>
                          <option value="120">120</option>
                          <option value="144">144</option>
                          <option value="240">240</option>
                        </select>
                      </div>
                      <div>
                        <label className="block text-[10px] text-zinc-400 mb-0.5">Кодек</label>
                        <select
                          value={clientSettings.mediaE2EE ? "VP8" : clientSettings.videoCodec}
                          disabled={clientSettings.mediaE2EE}
                          onChange={(e) => {
                            const next = { ...clientSettings, videoCodec: e.target.value as ClientSettings["videoCodec"] };
                            setClientSettings(next);
                            localStorage.setItem("hc_client_settings", JSON.stringify(next));
                            applyLiveCallSettings(clientSettings, next);
                          }}
                          className="w-full rounded border border-zinc-700 bg-[#1e1f22] px-2 py-1 text-white"
                        >
                          <option value="AV1">AV1</option>
                          <option value="auto">Авто</option>
                          <option value="H264">H.264</option>
                          <option value="VP9">VP9</option>
                          <option value="VP8">VP8</option>
                        </select>
                        {clientSettings.mediaE2EE && <p className="mt-1 text-[10px] text-amber-300">Дополнительное E2EE использует VP8; выбор кодека заблокирован до отключения E2EE.</p>}
                      </div>
                      <div>
                        <label className="block text-[10px] text-zinc-400 mb-0.5">Битрейт</label>
                        <select
                          value={clientSettings.screenBitrateKbps}
                          onChange={(e) => {
                            const next = { ...clientSettings, screenBitrateKbps: e.target.value as ClientSettings["screenBitrateKbps"] };
                            setClientSettings(next);
                            localStorage.setItem("hc_client_settings", JSON.stringify(next));
                            applyLiveCallSettings(clientSettings, next);
                          }}
                          className="w-full rounded border border-zinc-700 bg-[#1e1f22] px-2 py-1 text-white"
                        >
                          <option value="2500">2.5M</option>
                          <option value="6000">6M</option>
                          <option value="15000">15M</option>
                          <option value="30000">30M</option>
                          <option value="50000">50M</option>
                          <option value="100000">100M</option>
                        </select>
                      </div>
                    </div>
                  </div>
                )}
              </div>
              {callStatus === "connected" && (
                <>
                  <input
                    ref={p2pInputRef}
                    type="file"
                    className="hidden"
                    onChange={(e) => {
                      const f = e.target.files?.[0];
                      if (f) sendP2PFile(f);
                      e.target.value = "";
                    }}
                  />
                  <button
                    data-testid="p2p-file-btn"
                    onClick={() => p2pInputRef.current?.click()}
                    title="Передать файл напрямую (P2P DataChannel)"
                    className="rounded-full bg-zinc-700 p-2.5 hover:bg-indigo-600"
                  >
                    <Paperclip className="h-4 w-4" />
                  </button>
                  <button
                    data-testid="call-soundpad-btn"
                    onClick={() => setShowSoundpad(true)}
                    title="Soundpad"
                    className="rounded-full bg-zinc-700 p-2.5 hover:bg-indigo-600"
                  >
                    <Volume2 className="h-4 w-4" />
                  </button>
                </>
              )}
              <button data-testid="hangup-call" onClick={() => cleanupCall(true)} className="rounded-full bg-rose-600 p-2.5 hover:bg-rose-500">
                <PhoneOff className="h-4 w-4" />
              </button>
            </div>
            {p2pPendingOffer && (
              <div data-testid="p2p-confirm-modal" className="mt-2 flex flex-wrap items-center justify-center gap-3 rounded-lg border border-indigo-500/50 bg-[#1e1f22] px-3 py-2 text-xs">
                <span className="text-zinc-200">
                  Входящий P2P-файл: <strong>{p2pPendingOffer.name}</strong> ({formatBytes(p2pPendingOffer.size)}). Принять?
                </span>
                <div className="flex gap-2">
                  <button
                    data-testid="p2p-accept-btn"
                    onClick={() => p2pReceiverDecisionRef.current?.(true)}
                    className="rounded bg-emerald-600 px-3 py-1 font-semibold text-white hover:bg-emerald-500"
                  >
                    Принять
                  </button>
                  <button
                    data-testid="p2p-reject-btn"
                    onClick={() => p2pReceiverDecisionRef.current?.(false)}
                    className="rounded bg-rose-600 px-3 py-1 font-semibold text-white hover:bg-rose-500"
                  >
                    Отклонить
                  </button>
                </div>
              </div>
            )}
            {(p2pStatus || p2pReceivedFiles.length > 0) && (
              <div data-testid="p2p-transfer-banner" className="mt-2 flex flex-wrap items-center justify-center gap-2 text-xs text-indigo-300">
                {p2pStatus && <span>{p2pStatus}</span>}
                {p2pReceivedFiles.map((receivedFile) => (
                  <span key={receivedFile.id} className="inline-flex items-center gap-1 rounded bg-emerald-950/70 px-2 py-1 text-emerald-100">
                    <a
                      href={receivedFile.url}
                      download={receivedFile.name}
                      className="font-semibold hover:underline"
                    >
                      Скачать {receivedFile.name} ({formatBytes(receivedFile.size)})
                    </a>
                    <button
                      type="button"
                      aria-label={`Убрать ${receivedFile.name}`}
                      title="Убрать из списка загрузок"
                      onClick={() => setP2pReceivedFiles((existing) => existing.filter((file) => file.id !== receivedFile.id))}
                      className="rounded px-1 text-emerald-200 hover:bg-emerald-800"
                    >
                      ×
                    </button>
                  </span>
                ))}
              </div>
            )}
            {/* Resizable Call Stage Bottom Border */}
            <div
              data-testid="call-stage-resizer"
              title="Потяните, чтобы изменить высоту области звонка"
              onMouseDown={(e) => {
                e.preventDefault();
                const startY = e.clientY;
                const startH = callStageHeight;
                const onMove = (ev: MouseEvent) => {
                  const next = Math.max(140, Math.min(520, startH + (ev.clientY - startY)));
                  setCallStageHeight(next);
                };
                const onUp = () => {
                  window.removeEventListener("mousemove", onMove);
                  window.removeEventListener("mouseup", onUp);
                  setCallStageHeight((h) => {
                    try { localStorage.setItem("hc_call_stage_height", String(h)); } catch {}
                    return h;
                  });
                };
                window.addEventListener("mousemove", onMove);
                window.addEventListener("mouseup", onUp);
              }}
              className="mt-2 h-1.5 w-full cursor-row-resize rounded bg-transparent hover:bg-indigo-500/60 transition-colors"
            />
          </div>
        )}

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
            renderMessage={(m, idx, visibleMessages) => {
            const prev = idx > 0 ? visibleMessages[idx - 1] : null;
            const curDay = dayKeyFromUnix(m.created_at);
            const showDateSep = !prev || dayKeyFromUnix(prev.created_at) !== curDay;
            const isGrouped = Boolean(
              prev &&
                !showDateSep &&
                prev.sender_user_id === m.sender_user_id &&
                !m.reply_to &&
                m.created_at - prev.created_at < 300
            );
            const sender = memberMap[m.sender_user_id];
            const replyMsg = m.reply_to ? msgMap[m.reply_to] : undefined;
            const isMe = m.sender_user_id === session.userId;
            const callPeerId = m.text.startsWith("📞CALL:::")
              ? m.text.split(":::")[1]
              : undefined;
            const callPeer = callPeerId ? memberMap[callPeerId] : undefined;
            const callPeerName =
              callPeer?.display_name || callPeer?.username || callPeerId;

            return (
              <React.Fragment>
                {showDateSep && (
                  <div className="my-3 flex items-center justify-center">
                    <button
                      data-testid={`date-sep-${curDay}`}
                      onClick={() => setShowCalendar(true)}
                      className="flex items-center gap-1.5 rounded-full border border-zinc-700/80 bg-[#2b2d31] px-3 py-1 text-xs font-medium text-zinc-300 hover:bg-zinc-700"
                    >
                      <Calendar className="h-3 w-3 text-indigo-400" />
                      {formatDayLabel(m.created_at)}
                    </button>
                  </div>
                )}

                <div
                  ref={(el) => {
                    if (el) {
                      msgRefs.current[m.message_id] = el;
                    } else {
                      delete msgRefs.current[m.message_id];
                    }
                  }}
                  data-message-id={m.message_id}
                  data-grouped={isGrouped ? "true" : "false"}
                  onTouchStart={(e) => {
                    const t = e.touches[0];
                    if (!t) return;
                    const target = e.target instanceof Element ? e.target : null;
                    const linkEl = target?.closest("a");
                    const touchedUrl = linkEl instanceof HTMLAnchorElement ? linkEl.href : null;
                    touchStartRef.current = { x: t.clientX, y: t.clientY, msgId: m.message_id };
                    if (longPressTimerRef.current) clearTimeout(longPressTimerRef.current);
                    longPressTimerRef.current = setTimeout(() => {
                      try { navigator.vibrate?.(12); } catch {}
                      mobileSheetOpenedAtRef.current = Date.now();
                      setMobileSheetLinkUrl(touchedUrl);
                      setMobileMsgSheet(m);
                    }, 380);
                  }}
                  onTouchMove={(e) => {
                    const st = touchStartRef.current;
                    const t = e.touches[0];
                    if (!st || !t) return;
                    if (Math.abs(t.clientX - st.x) > 10 || Math.abs(t.clientY - st.y) > 10) {
                      if (longPressTimerRef.current) {
                        clearTimeout(longPressTimerRef.current);
                        longPressTimerRef.current = null;
                      }
                    }
                  }}
                  onTouchEnd={(e) => {
                    if (longPressTimerRef.current) {
                      clearTimeout(longPressTimerRef.current);
                      longPressTimerRef.current = null;
                    }
                    const st = touchStartRef.current;
                    const t = e.changedTouches[0];
                    touchStartRef.current = null;
                    if (!st || !t || st.msgId !== m.message_id) return;
                    const dx = t.clientX - st.x;
                    const dy = Math.abs(t.clientY - st.y);
                    if (dx < -55 && dy < 35) {
                      try { navigator.vibrate?.(10); } catch {}
                      setReplyingTo(m);
                      composerRef.current?.focus();
                    }
                  }}
                  onContextMenu={(e) => {
                    e.preventDefault();
                    e.stopPropagation();
                    const linkEl = (e.target as HTMLElement)?.closest("a");
                    const linkUrl = linkEl?.getAttribute("href") || (linkEl as HTMLAnchorElement | null)?.href || undefined;
                    setContextMenu({ x: e.clientX, y: e.clientY, kind: "message", msg: m, linkUrl });
                  }}
                  className={`animate-msg-in group relative flex gap-3 rounded-lg px-2 transition hover:bg-[#2e3035] ${
                    isGrouped ? "py-0.5" : "py-1.5 mt-1"
                  } ${
                    m.text.includes(`@${session.username}`) || m.text.includes("@all")
                      ? "border-l-2 border-amber-400 bg-amber-500/10"
                      : ""
                  } ${highlightedId === m.message_id ? "bg-indigo-500/20 ring-1 ring-indigo-500" : ""}`}
                >
                  {isGrouped ? (
                    <div className={`shrink-0 flex flex-col items-end justify-start pt-0.5 text-right text-[10px] text-zinc-500 select-none ${
                      clientSettings.chatMode === "compact" ? "w-7" : "w-9"
                    }`}>
                      <span className="opacity-0 group-hover:opacity-100 leading-tight">
                        {new Date(m.created_at * 1000).toLocaleTimeString("ru-RU", { hour: "2-digit", minute: "2-digit" })}
                      </span>
                      {m.sender_user_id === session?.userId && (() => {
                        if (m.delivery_status === "sending") {
                          return <Clock className="h-3 w-3 text-zinc-400 animate-pulse" />;
                        }
                        if (m.delivery_status === "failed") {
                          return (
                            <button
                              type="button"
                              onClick={() => retryOutboxMessage(m.message_id)}
                              title="Ошибка отправки — нажмите, чтобы повторить"
                              className="text-rose-400 hover:text-rose-200"
                            >
                              <AlertCircle className="h-3 w-3" />
                            </button>
                          );
                        }
                        return null;
                      })()}
                    </div>
                  ) : (
                    <button
                      type="button"
                      onClick={() => sender && setProfileModalUser(sender)}
                      title={
                        !sender?.online
                          ? "Не в сети"
                          : sender.presence_status === "dnd"
                            ? "Не беспокоить"
                            : sender.presence_status === "idle"
                              ? "Не на месте"
                              : "В сети"
                      }
                      className={`relative shrink-0 cursor-pointer ${
                        clientSettings.chatMode === "compact" ? "h-7 w-7" : "h-9 w-9"
                      }`}
                    >
                      <div
                        style={{ backgroundColor: sender?.avatar_color || "#5865F2" }}
                        className={`flex h-full w-full items-center justify-center overflow-hidden rounded-full font-bold text-sm ${
                          clientSettings.chatMode === "compact" ? "text-xs" : ""
                        }`}
                      >
                        {sender?.avatar_url ? (
                          <img src={sender.avatar_url} alt="" className="h-full w-full object-cover" />
                        ) : (
                          ((sender?.display_name || sender?.username || "?")[0] || "?").toUpperCase()
                        )}
                      </div>
                      <span
                        data-testid={`msg-avatar-status-${sender?.username || m.sender_user_id}`}
                        className={`absolute -bottom-0.5 -right-0.5 z-10 h-2.5 w-2.5 rounded-full ring-2 ring-[#313338] ${
                          !sender?.online
                            ? "bg-zinc-600"
                            : sender.presence_status === "dnd"
                              ? "bg-rose-500"
                              : sender.presence_status === "idle"
                                ? "bg-amber-400"
                                : "bg-emerald-500"
                        }`}
                      />
                    </button>
                  )}
                  <div className="min-w-0 flex-1">
                    {replyMsg && (
                      <div
                        onClick={() => jumpToMessage(replyMsg.message_id)}
                        className="mb-1 cursor-pointer border-l-2 border-indigo-400 pl-2 text-xs text-zinc-400 truncate hover:text-zinc-200"
                      >
                        {memberMap[replyMsg.sender_user_id]?.display_name || memberMap[replyMsg.sender_user_id]?.username}: {replyMsg.text}
                      </div>
                    )}
                    {!isGrouped && (
                      <div className="flex flex-wrap items-center gap-2">
                        <button
                          type="button"
                          onClick={() => sender && setProfileModalUser(sender)}
                          className="font-semibold text-sm text-white hover:underline text-left"
                        >
                          {sender?.display_name || sender?.username || m.sender_user_id}
                        </button>
                        {sender?.status_text && (
                          <span
                            style={{ backgroundColor: sender.status_color || "#5865F2" }}
                            className="rounded-full px-2 py-0.5 text-[10px] font-semibold text-white"
                          >
                            {sender.status_text}
                          </span>
                        )}
                        <span className="text-[11px] text-zinc-500">
                          {new Date(m.created_at * 1000).toLocaleTimeString("ru-RU", { hour: "2-digit", minute: "2-digit" })}
                        </span>
                        {m.silent && (
                          <span title="Без уведомления" className="text-zinc-500">
                            <BellOff className="h-3 w-3" />
                          </span>
                        )}
                        {m.sender_user_id === session?.userId && (() => {
                          if (m.delivery_status === "sending") {
                            return (
                              <span
                                data-testid={`msg-sending-${m.message_id}`}
                                title="Отправляется..."
                                className="inline-flex items-center text-[11px] text-zinc-400"
                              >
                                <Clock className="h-3 w-3 animate-pulse" />
                              </span>
                            );
                          }
                          if (m.delivery_status === "failed") {
                            return (
                              <span
                                data-testid={`msg-failed-${m.message_id}`}
                                className="inline-flex items-center gap-1.5 text-[11px] text-rose-400"
                              >
                                <AlertCircle className="h-3.5 w-3.5" />
                                <button
                                  type="button"
                                  onClick={() => retryOutboxMessage(m.message_id)}
                                  className="underline hover:text-rose-200"
                                >
                                  Повторить
                                </button>
                                <button
                                  type="button"
                                  onClick={() => deleteOutboxMessage(m.message_id)}
                                  className="text-zinc-400 hover:text-zinc-200"
                                >
                                  Удалить
                                </button>
                              </span>
                            );
                          }
                          const chReads = readUpToByChannelPeer[m.channel_id] || {};
                          const groupSeq = computeGroupReceiptSeq(visibleMessages, idx);
                          const isReadByPeer = Object.entries(chReads).some(
                            ([uid, seq]) => uid !== session?.userId && groupSeq > 0 && seq >= groupSeq
                          );
                          return (
                            <span
                              data-testid={`msg-receipt-${m.message_id}`}
                              title={isReadByPeer ? "Прочитано" : "Отправлено"}
                              className={`inline-flex items-center text-[11px] ${
                                isReadByPeer ? "text-sky-400" : "text-zinc-500"
                              }`}
                            >
                              {isReadByPeer ? <CheckCheck className="h-3.5 w-3.5" /> : <Check className="h-3 w-3" />}
                            </span>
                          );
                        })()}
                        {m.edited_at && <span className="text-[10px] text-zinc-500">(изм.)</span>}
                        {m.pinned && <Pin className="h-3 w-3 text-indigo-400" />}
                      </div>
                    )}

                    <ChatMessageBody
                      message={m}
                      sessionToken={session.token}
                      callPeerName={callPeerName}
                      onTodoToggle={toggleTodoItem}
                    />

                    {m.file_blob_id && (allFilesDeleted || deletedBlobIds.has(m.file_blob_id)) ? (
                      <div data-testid="file-deleted-badge" className="mt-1 inline-flex items-center gap-1.5 rounded-md border border-zinc-700/60 bg-zinc-800/60 px-2.5 py-1 text-xs italic text-zinc-400">
                        🗑 Файл удалён {m.file_name ? `(${m.file_name})` : ""}
                      </div>
                    ) : (
                      <>
                        {m.file_blob_id && isImageName(m.file_name) && (
                          <ImageAttachment
                            msg={m}
                            loader={() => fetchDecryptedFile(m, FILE_V2_MAX_PREVIEW_BYTES)}
                            onZoom={(url) => setLightboxUrl(url)}
                            onSaveAs={() => saveFileAs(m)}
                          />
                        )}

                        {m.file_blob_id && !isImageName(m.file_name) && /\.(mp4|webm|mov|mkv|mp3|wav|ogg|m4a|flac)$/i.test(m.file_name || "") && (
                          <MediaAttachment
                            msg={m}
                            loader={() => fetchDecryptedFile(m)}
                            onSaveAs={() => saveFileAs(m)}
                          />
                        )}

                        {m.file_blob_id && !isImageName(m.file_name) && !/\.(mp4|webm|mov|mkv|mp3|wav|ogg|m4a|flac)$/i.test(m.file_name || "") && (
                          <button
                            data-testid="save-file-btn"
                            onClick={() => saveFileAs(m)}
                            className="mt-1 inline-flex items-center gap-1.5 rounded-md border border-zinc-700 bg-[#2b2d31] px-2.5 py-1 text-xs text-zinc-200 hover:bg-zinc-700"
                          >
                            <Download className="h-3.5 w-3.5" /> Сохранить как... ({m.file_name} • {formatBytes(m.file_size)})
                          </button>
                        )}
                      </>
                    )}

                    <ChatMessageReactions
                      messageId={m.message_id}
                      reactions={m.reactions}
                      currentUserId={session.userId}
                      onToggle={toggleReaction}
                    />
                  </div>

                  {/* Hover-only message actions */}
                  <div className="absolute right-2 -top-3 hidden items-center gap-0.5 rounded-md border border-zinc-700 bg-[#2b2d31] p-0.5 shadow-md group-hover:flex">
                    {recentEmojis.map((em) => (
                      <button
                        key={em}
                        data-testid={`react-${em}`}
                        onClick={() => {
                          setRecentEmojis(pushRecentEmoji(em).slice(0, 5));
                          toggleReaction(m.message_id, em);
                        }}
                        title={`Реакция ${em}`}
                        className="rounded px-1 py-0.5 text-xs hover:bg-zinc-700"
                      >
                        {em}
                      </button>
                    ))}
                    <button
                      data-testid="emoji-picker-btn"
                      onClick={(e) => {
                        e.stopPropagation();
                        setEmojiPickerMsgId((cur) => (cur === m.message_id ? null : m.message_id));
                      }}
                      title="Все эмодзи"
                      className="rounded p-1 text-zinc-400 hover:bg-zinc-700 hover:text-white"
                    >
                      <SmilePlus className="h-3.5 w-3.5" />
                    </button>
                    <div className="mx-0.5 h-3.5 w-px bg-zinc-700" />
                    <button onClick={() => setReplyingTo(m)} title="Ответить" className="rounded p-1 text-zinc-400 hover:bg-zinc-700 hover:text-white">
                      <Reply className="h-3.5 w-3.5" />
                    </button>
                    <button
                      onClick={() =>
                        sendWsEvent(wsRef.current, "msg.pin", { message_id: m.message_id, pinned: !m.pinned })
                      }
                      title={m.pinned ? "Открепить" : "Закрепить"}
                      className="rounded p-1 text-zinc-400 hover:bg-zinc-700 hover:text-white"
                    >
                      <Pin className="h-3.5 w-3.5" />
                    </button>
                    {isMe && (
                      <button
                        onClick={() => {
                          setEditingMsg(m);
                          setInput(m.text);
                        }}
                        title="Редактировать"
                        className="rounded p-1 text-zinc-400 hover:bg-zinc-700 hover:text-white"
                      >
                        <Edit2 className="h-3.5 w-3.5" />
                      </button>
                    )}
                    {(isMe || session.role === "admin") && (
                      <button
                        onClick={() =>
                          sendWsEvent(wsRef.current, "msg.delete", { message_id: m.message_id })
                        }
                        title="Удалить"
                        className="rounded p-1 text-zinc-400 hover:bg-zinc-700 hover:text-rose-400"
                      >
                        <Trash2 className="h-3.5 w-3.5" />
                      </button>
                    )}
                  </div>
                </div>
              </React.Fragment>
            );
            }}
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

          {/* Fixed-height Typing Status (prevents layout shift) */}
          <div
            data-testid="typing-indicator"
            className="flex h-5 items-center gap-1.5 overflow-hidden px-4 text-xs italic text-zinc-400"
          >
            {typingNames.length > 0 && (
              <>
                <span className="inline-flex items-center gap-0.5">
                  <span className="typing-dot inline-block h-1.5 w-1.5 rounded-full bg-indigo-400" />
                  <span className="typing-dot inline-block h-1.5 w-1.5 rounded-full bg-indigo-400" />
                  <span className="typing-dot inline-block h-1.5 w-1.5 rounded-full bg-indigo-400" />
                </span>
                <span>{formatTypingLabel(typingNames)}</span>
              </>
            )}
          </div>

        {/* Reply / Edit Bar */}
        {(replyingTo || editingMsg) && (
          <div data-testid="reply-edit-bar" className="flex items-center justify-between border-t border-zinc-800 bg-[#2b2d31] px-4 py-1.5 text-xs">
            <span className="truncate text-zinc-300">
              {editingMsg ? "Редактирование сообщения" : `Ответ для ${memberMap[replyingTo!.sender_user_id]?.username}: ${replyingTo!.text}`}
            </span>
            <button
              data-testid="cancel-edit-btn"
              onClick={() => {
                setReplyingTo(null);
                setEditingMsg(null);
                setInput("");
              }}
              className="flex items-center gap-1 rounded px-2 py-0.5 text-zinc-300 hover:bg-zinc-700 hover:text-white"
            >
              <span>Отмена (Esc)</span>
              <X className="h-3.5 w-3.5" />
            </button>
          </div>
        )}

        {pastedImage && (
          <div className="animate-menu-in flex items-center justify-between gap-3 border-t border-zinc-800 bg-[#2b2d31] px-4 py-2 text-xs">
            <div className="flex items-center gap-2.5 min-w-0">
              <img src={pastedImage.previewUrl} alt="Pasted" className="h-12 w-12 shrink-0 rounded-lg border border-zinc-700 object-cover bg-black" />
              <div className="min-w-0">
                <div className="truncate font-semibold text-zinc-200">{pastedImage.file.name || "Скриншот из буфера"}</div>
                <div className="text-[11px] text-zinc-400">Можно добавить подпись в поле ниже и отправить</div>
              </div>
            </div>
            <div className="flex items-center gap-1.5 shrink-0">
              <button
                data-testid="pasted-image-send-btn"
                type="button"
                disabled={uploadingFile}
                onClick={() => { void handleComposerSubmit(); }}
                className="rounded-lg bg-indigo-600 px-3 py-1.5 font-semibold text-white hover:bg-indigo-500 disabled:opacity-50"
              >
                {uploadingFile ? "Отправка..." : "Отправить"}
              </button>
              <button
                type="button"
                disabled={uploadingFile}
                onClick={() => setPastedImage(null)}
                className="rounded-lg p-1.5 text-zinc-400 hover:bg-zinc-700 hover:text-white disabled:opacity-50"
                title="Убрать вложение"
              >
                <X className="h-4 w-4" />
              </button>
            </div>
          </div>
        )}

        {uploadingFile && (
          <div data-testid="uploading-indicator" className="border-t border-zinc-800 bg-[#2b2d31] px-4 py-1 text-xs text-indigo-300 flex items-center gap-2">
            <span className="h-3 w-3 animate-spin rounded-full border-2 border-indigo-400 border-t-transparent" />
            Шифрование и загрузка файла...
          </div>
        )}

        {/* Composer */}
        <div className="relative border-t border-zinc-800 bg-[#313338] px-4 py-3">
          {showGiphy && (
            <GiphyPicker
              token={session.token}
              onSelect={async (url) => {
                setShowGiphy(false);
                await sendTextMessage(url);
              }}
              onClose={() => setShowGiphy(false)}
            />
          )}

          {slashSuggestions.length > 0 && (
            <div className="animate-menu-in absolute bottom-16 left-4 z-40 w-80 rounded-xl border border-zinc-700 bg-[#2b2d31] p-1.5 shadow-xl">
              {slashSuggestions.map((s) => (
                <button
                  key={s.cmd}
                  onClick={() => setInput(`${s.cmd} `)}
                  className="flex w-full flex-col rounded-lg px-3 py-1.5 text-left hover:bg-indigo-600/30"
                >
                  <span className="font-mono text-xs font-bold text-indigo-300">{s.cmd}</span>
                  <span className="text-[11px] text-zinc-400">{s.desc}</span>
                </button>
              ))}
            </div>
          )}

          {mentionSuggestions.length > 0 && (
            <div data-testid="mention-suggestions" className="animate-menu-in absolute bottom-16 left-4 z-40 w-64 rounded-xl border border-zinc-700 bg-[#2b2d31] p-1.5 shadow-xl">
              {mentionSuggestions.map((u) => (
                <button
                  key={u.user_id}
                  onClick={() => setInput((cur) => cur.replace(/@[a-zA-Z0-9_-]*$/, `@${u.username} `))}
                  className="flex w-full items-center gap-2 rounded-lg px-3 py-1.5 text-left text-xs hover:bg-indigo-600/30"
                >
                  <span className="font-semibold text-indigo-300">@{u.username}</span>
                  {u.display_name && <span className="text-zinc-400 truncate">({u.display_name})</span>}
                </button>
              ))}
            </div>
          )}

          <div className="relative flex items-center gap-2 rounded-xl border border-zinc-700/50 bg-[#383a40] px-2.5 sm:px-3 py-2">
            <input
              ref={fileInputRef}
              type="file"
              className="hidden"
              onChange={async (e) => {
                const f = e.target.files?.[0];
                if (f) await uploadEncryptedFile(f);
                e.target.value = "";
              }}
            />
            <button
              type="button"
              data-testid="mobile-composer-plus"
              onClick={() => setShowMobileExtras((v) => !v)}
              title="Вложения и команды"
              className="flex sm:hidden h-9 w-9 shrink-0 items-center justify-center rounded-lg bg-zinc-700/60 text-zinc-200 active:scale-95 transition-transform"
            >
              <Plus className={`h-5 w-5 transition-transform ${showMobileExtras ? "rotate-45" : ""}`} />
            </button>
            {showMobileExtras && (
              <div className="animate-sheet-up absolute bottom-14 left-0 z-40 flex sm:hidden items-center gap-2 rounded-xl border border-zinc-700 bg-[#2b2d31] p-2 shadow-2xl">
                <button
                  onClick={() => { setShowMobileExtras(false); fileInputRef.current?.click(); }}
                  className="flex flex-col items-center gap-1 rounded-lg px-3 py-2 text-[11px] text-zinc-200 hover:bg-zinc-700"
                >
                  <Paperclip className="h-4 w-4 text-indigo-400" />
                  Файл
                </button>
                <button
                  onClick={() => { setShowMobileExtras(false); setShowGiphy((v) => !v); }}
                  className="flex flex-col items-center gap-1 rounded-lg px-3 py-2 text-[11px] text-zinc-200 hover:bg-zinc-700"
                >
                  <Smile className="h-4 w-4 text-amber-400" />
                  GIF
                </button>
                <button
                  onClick={() => { setShowMobileExtras(false); setShowSoundpad(true); }}
                  className="flex flex-col items-center gap-1 rounded-lg px-3 py-2 text-[11px] text-zinc-200 hover:bg-zinc-700"
                >
                  <Music className="h-4 w-4 text-emerald-400" />
                  Звуки
                </button>
              </div>
            )}
            <button onClick={() => fileInputRef.current?.click()} title="Прикрепить файл" className="hidden sm:flex h-8 w-8 shrink-0 items-center justify-center rounded-lg text-zinc-400 hover:bg-zinc-700/60 hover:text-white">
              <Paperclip className="h-5 w-5" />
            </button>
            <button onClick={() => setShowGiphy((v) => !v)} title="GIF (Giphy)" className="hidden sm:flex h-8 w-8 shrink-0 items-center justify-center rounded-lg text-zinc-400 hover:bg-zinc-700/60 hover:text-white">
              <Smile className="h-5 w-5" />
            </button>
            <textarea
              ref={composerRef}
              rows={1}
              value={input}
              onChange={(e) => {
                const nextVal = e.target.value;
                setInput(nextVal);
                const ch = activeChannelId;
                if (!nextVal.trim()) {
                  if (typingTimeoutRef.current) {
                    clearTimeout(typingTimeoutRef.current);
                    typingTimeoutRef.current = null;
                  }
                  if (typingActiveChannelRef.current) {
                    sendWsEvent(wsRef.current, "typing", { channel_id: typingActiveChannelRef.current, active: false });
                    typingActiveChannelRef.current = null;
                    lastTypingSentAtRef.current = 0;
                  }
                  return;
                }
                const now = Date.now();
                if (shouldSendTypingHeartbeat(lastTypingSentAtRef.current, now) || typingActiveChannelRef.current !== ch) {
                  if (sendWsEvent(wsRef.current, "typing", { channel_id: ch, active: true })) {
                    lastTypingSentAtRef.current = now;
                    typingActiveChannelRef.current = ch;
                  }
                }
                if (typingTimeoutRef.current) clearTimeout(typingTimeoutRef.current);
                typingTimeoutRef.current = setTimeout(() => {
                  typingTimeoutRef.current = null;
                  sendWsEvent(wsRef.current, "typing", { channel_id: ch, active: false });
                  if (typingActiveChannelRef.current === ch) {
                    typingActiveChannelRef.current = null;
                  }
                  lastTypingSentAtRef.current = 0;
                }, TYPING_IDLE_STOP_MS);
              }}
              onKeyDown={(e) => {
                if (e.key === "Tab") {
                  if (slashSuggestions.length > 0) {
                    e.preventDefault();
                    setInput(`${slashSuggestions[0].cmd} `);
                    return;
                  }
                  if (mentionSuggestions.length > 0) {
                    e.preventDefault();
                    setInput((cur) => cur.replace(/@[a-zA-Z0-9_-]*$/, `@${mentionSuggestions[0].username} `));
                    return;
                  }
                }
                if (e.key === "Escape" && (editingMsg || replyingTo)) {
                  e.preventDefault();
                  setEditingMsg(null);
                  setReplyingTo(null);
                  setInput("");
                  return;
                }
                if (e.key === "ArrowUp") {
                  const el = e.currentTarget;
                  const beforeCursor = el.value.slice(0, el.selectionStart || 0);
                  if (!beforeCursor.includes("\n") && sentHistoryRef.current.length > 0) {
                    e.preventDefault();
                    if (historyIdxRef.current === -1) {
                      draftBeforeHistoryRef.current = input;
                    }
                    const nextIdx = Math.min(historyIdxRef.current + 1, sentHistoryRef.current.length - 1);
                    historyIdxRef.current = nextIdx;
                    setInput(sentHistoryRef.current[sentHistoryRef.current.length - 1 - nextIdx]);
                    return;
                  }
                }
                if (e.key === "ArrowDown" && historyIdxRef.current >= 0) {
                  const el = e.currentTarget;
                  const afterCursor = el.value.slice(el.selectionStart || 0);
                  if (!afterCursor.includes("\n")) {
                    e.preventDefault();
                    const nextIdx = historyIdxRef.current - 1;
                    historyIdxRef.current = nextIdx;
                    if (nextIdx < 0) {
                      setInput(draftBeforeHistoryRef.current);
                    } else {
                      setInput(sentHistoryRef.current[sentHistoryRef.current.length - 1 - nextIdx]);
                    }
                    return;
                  }
                }
                if (e.key === "Enter" && !e.shiftKey) {
                  const isMobileTouch =
                    typeof window !== "undefined" &&
                    (window.matchMedia?.("(pointer: coarse)")?.matches || /Android|iPhone|iPad|iPod/i.test(navigator.userAgent));
                  if (isMobileTouch) {
                    return;
                  }
                  e.preventDefault();
                  void handleComposerSubmit();
                }
              }}
              placeholder="Написать сообщение... (Enter — отправить, Shift+Enter — перенос, ↑ — история, / — команды)"
              className="max-h-40 flex-1 resize-none overflow-y-auto bg-transparent py-1.5 text-sm leading-5 text-zinc-100 outline-none placeholder:text-zinc-500"
            />
            <button
              data-testid="silent-send-toggle"
              type="button"
              onClick={() => setSilentSend((v) => !v)}
              title={silentSend ? "Отправка без уведомления (включено)" : "Отправить без уведомления"}
              className={`flex h-8 w-8 shrink-0 items-center justify-center rounded-lg transition ${
                silentSend
                  ? "bg-amber-600/30 text-amber-300 ring-1 ring-amber-500/50"
                  : "text-zinc-400 hover:bg-zinc-700 hover:text-zinc-200"
              }`}
            >
              {silentSend ? <BellOff className="h-4 w-4" /> : <Bell className="h-4 w-4" />}
            </button>
            <button
              data-testid="composer-send-btn"
              type="button"
              disabled={uploadingFile || (!input.trim() && !pastedImage)}
              onClick={() => { void handleComposerSubmit(); }}
              className="flex h-8 w-8 shrink-0 items-center justify-center rounded-lg bg-indigo-600 text-white hover:bg-indigo-500 disabled:opacity-50"
            >
              <Send className="h-4 w-4" />
            </button>
          </div>
        </div>
        </div>

        {/* Mobile Long-Press Message Bottom Sheet */}
      {mobileMsgSheet && (
        <div
          data-testid="mobile-msg-sheet"
          onClick={() => {
            if (Date.now() - mobileSheetOpenedAtRef.current < 450) return;
            setMobileMsgSheet(null);
          }}
          className="animate-fade-in fixed inset-0 z-50 flex items-end justify-center bg-black/65"
        >
          <div
            onClick={(e) => e.stopPropagation()}
            className="animate-sheet-up w-full max-w-lg rounded-t-2xl border-t border-zinc-700 bg-[#2b2d31] p-4 pb-6 shadow-2xl"
          >
            <div className="mx-auto mb-3 h-1 w-10 rounded-full bg-zinc-600" />
            <div className="mb-3 flex items-center justify-between gap-1 rounded-xl bg-[#1e1f22] p-2">
              {recentEmojis.map((em) => (
                <button
                  key={em}
                  onClick={() => {
                    setRecentEmojis(pushRecentEmoji(em).slice(0, 5));
                    sendWsEvent(wsRef.current, "msg.react", {
                      message_id: mobileMsgSheet.message_id,
                      emoji: em,
                    });
                    setMobileMsgSheet(null);
                  }}
                  className="flex h-10 w-10 items-center justify-center rounded-full text-xl active:scale-90 transition-transform hover:bg-zinc-700"
                >
                  {em}
                </button>
              ))}
              <button
                data-testid="mobile-sheet-more-emoji"
                onClick={() => {
                  const id = mobileMsgSheet.message_id;
                  setMobileMsgSheet(null);
                  setEmojiPickerMsgId(id);
                }}
                className="flex h-10 w-10 items-center justify-center rounded-full bg-zinc-700/70 text-zinc-200 active:scale-90 transition-transform"
                title="Все эмодзи"
              >
                <SmilePlus className="h-5 w-5" />
              </button>
            </div>
            <div className="space-y-1.5 text-sm">
              <button
                onClick={() => {
                  setReplyingTo(mobileMsgSheet);
                  setMobileMsgSheet(null);
                  composerRef.current?.focus();
                }}
                className="flex min-h-[44px] w-full items-center gap-3 rounded-xl bg-[#1e1f22] px-4 py-2.5 text-left text-zinc-100 active:scale-[0.99]"
              >
                <Reply className="h-4 w-4 text-indigo-400" /> Ответить
              </button>
              <button
                onClick={() => {
                  copyToClipboard(mobileMsgSheet.text || "");
                  setMobileMsgSheet(null);
                }}
                className="flex min-h-[44px] w-full items-center gap-3 rounded-xl bg-[#1e1f22] px-4 py-2.5 text-left text-zinc-100 active:scale-[0.99]"
              >
                <Copy className="h-4 w-4 text-zinc-400" /> Копировать текст
              </button>
              {mobileSheetLinkUrl && (
                <button
                  onClick={() => {
                    copyToClipboard(mobileSheetLinkUrl);
                    setMobileMsgSheet(null);
                  }}
                  className="flex min-h-[44px] w-full items-center gap-3 rounded-xl bg-[#1e1f22] px-4 py-2.5 text-left text-zinc-100 active:scale-[0.99]"
                >
                  <Copy className="h-4 w-4 text-indigo-400" /> Копировать URL
                </button>
              )}
              <button
                onClick={() => {
                  sendWsEvent(wsRef.current, "msg.pin", {
                    message_id: mobileMsgSheet.message_id,
                    pinned: !mobileMsgSheet.pinned,
                  });
                  setMobileMsgSheet(null);
                }}
                className="flex min-h-[44px] w-full items-center gap-3 rounded-xl bg-[#1e1f22] px-4 py-2.5 text-left text-zinc-100 active:scale-[0.99]"
              >
                <Pin className="h-4 w-4 text-amber-400" /> {mobileMsgSheet.pinned ? "Открепить" : "Закрепить"}
              </button>
              {mobileMsgSheet.sender_user_id === session?.userId && (
                <>
                  <button
                    onClick={() => {
                      setEditingMsg(mobileMsgSheet);
                      setInput(mobileMsgSheet.text);
                      setMobileMsgSheet(null);
                      composerRef.current?.focus();
                    }}
                    className="flex min-h-[44px] w-full items-center gap-3 rounded-xl bg-[#1e1f22] px-4 py-2.5 text-left text-zinc-100 active:scale-[0.99]"
                  >
                    <Edit2 className="h-4 w-4 text-emerald-400" /> Редактировать
                  </button>
                  <button
                    onClick={() => {
                      sendWsEvent(wsRef.current, "msg.delete", {
                        message_id: mobileMsgSheet.message_id,
                      });
                      setMobileMsgSheet(null);
                    }}
                    className="flex min-h-[44px] w-full items-center gap-3 rounded-xl bg-[#1e1f22] px-4 py-2.5 text-left text-rose-400 active:scale-[0.99]"
                  >
                    <Trash2 className="h-4 w-4" /> Удалить
                  </button>
                </>
              )}
            </div>
          </div>
        </div>
      )}

      {/* User Profile Modal */}
      {profileModalUser && (
        <div
          data-testid="user-profile-modal"
          onClick={() => setProfileModalUser(null)}
          className="fixed inset-0 z-50 flex items-center justify-center bg-black/75 p-4"
        >
          <div
            onClick={(e) => e.stopPropagation()}
            className="w-full max-w-sm overflow-hidden rounded-2xl border border-zinc-700 bg-[#2b2d31] shadow-2xl"
          >
            <div style={{ backgroundColor: profileModalUser.avatar_color || "#5865F2" }} className="relative h-20">
              <button
                onClick={() => setProfileModalUser(null)}
                className="absolute right-3 top-3 rounded-full bg-black/40 p-1 text-white hover:bg-black/60"
              >
                <X className="h-4 w-4" />
              </button>
            </div>
            <div className="px-5 pb-5">
              <div className="-mt-10 mb-3 flex items-end justify-between">
                <div
                  style={{ backgroundColor: profileModalUser.avatar_color || "#5865F2" }}
                  className="relative flex h-20 w-20 items-center justify-center overflow-hidden rounded-full border-4 border-[#2b2d31] text-2xl font-bold text-white"
                >
                  {profileModalUser.avatar_url ? (
                    <img src={profileModalUser.avatar_url} alt="" className="h-full w-full object-cover" />
                  ) : (
                    (profileModalUser.display_name || profileModalUser.username)[0]?.toUpperCase()
                  )}
                  <span
                    className={`absolute bottom-1 right-1 h-4 w-4 rounded-full border-2 border-[#2b2d31] ${
                      profileModalUser.online ? "bg-emerald-500" : "bg-zinc-500"
                    }`}
                  />
                </div>
                <span className="rounded-full bg-[#1e1f22] px-2.5 py-0.5 text-[11px] font-semibold text-zinc-300">
                  {profileModalUser.is_bot ? "Чат-бот" : profileModalUser.role === "admin" ? "Администратор" : "Участник"}
                </span>
              </div>
              <div className="text-lg font-bold text-white">
                {profileModalUser.display_name || profileModalUser.username}
              </div>
              <div className="text-xs text-zinc-400">@{profileModalUser.username}</div>
              {profileModalUser.status_text && (
                <div className="mt-2">
                  <span
                    style={{ backgroundColor: profileModalUser.status_color || "#5865F2" }}
                    className="inline-block rounded-full px-2.5 py-0.5 text-xs font-semibold text-white"
                  >
                    {profileModalUser.status_text}
                  </span>
                </div>
              )}
              <div className="mt-3 rounded-xl bg-[#1e1f22] p-3 text-xs text-zinc-300">
                <div className="mb-1 text-[10px] font-bold uppercase text-zinc-500">О себе</div>
                <div className="whitespace-pre-wrap">{profileModalUser.bio || "Пользователь HyperCord"}</div>
              </div>
              {profileModalUser.user_id !== session?.userId && (
                <div className="mt-4 flex items-center gap-2">
                  <button
                    onClick={() => {
                      const u = profileModalUser;
                      setProfileModalUser(null);
                      setInput((cur) => `${cur}@${u.username} `);
                      composerRef.current?.focus();
                    }}
                    className="flex-1 rounded-lg bg-zinc-700 px-3 py-2 text-xs font-semibold text-white hover:bg-zinc-600"
                  >
                    @{profileModalUser.username}
                  </button>
                  {!profileModalUser.is_bot && profileModalUser.online && callStatus === "idle" && (
                    <>
                      <button
                        onClick={() => {
                          const uid = profileModalUser.user_id;
                          setProfileModalUser(null);
                          startCall(uid, false);
                        }}
                        className="flex items-center gap-1 rounded-lg bg-emerald-600 px-3 py-2 text-xs font-semibold text-white hover:bg-emerald-500"
                      >
                        <Phone className="h-3.5 w-3.5" /> Звонок
                      </button>
                      <button
                        onClick={() => {
                          const uid = profileModalUser.user_id;
                          setProfileModalUser(null);
                          startCall(uid, true);
                        }}
                        className="flex items-center gap-1 rounded-lg bg-indigo-600 px-3 py-2 text-xs font-semibold text-white hover:bg-indigo-500"
                      >
                        <Video className="h-3.5 w-3.5" /> Видео
                      </button>
                    </>
                  )}
                </div>
              )}
              {session?.role === "admin" && !profileModalUser.is_bot && profileModalUser.user_id !== session?.userId && (
                <div className="mt-3 border-t border-zinc-700/70 pt-3">
                  <button
                    data-testid="admin-reset-totp-btn"
                    onClick={async () => {
                      if (!session) return;
                      try {
                        const res = await fetch(`/api/admin/users/${profileModalUser.user_id}/reset-totp`, {
                          method: "POST",
                          headers: { Authorization: `Bearer ${session.token}` },
                        });
                        const data = await res.json();
                        if (res.ok && data.temp_code) {
                          setAdminResetTempCode({ username: profileModalUser.username, code: data.temp_code });
                        }
                      } catch {}
                    }}
                    className="w-full rounded-lg border border-amber-500/40 bg-amber-500/10 px-3 py-2 text-xs font-semibold text-amber-300 hover:bg-amber-500/20"
                  >
                    Сбросить TOTP (выдать временный 6-значный код)
                  </button>
                  {adminResetTempCode && adminResetTempCode.username === profileModalUser.username && (
                    <div data-testid="admin-temp-totp-code" className="mt-2 rounded-lg bg-[#1e1f22] p-2.5 text-center text-xs text-zinc-200">
                      Временный код для @{adminResetTempCode.username}:{" "}
                      <span className="font-mono text-base font-bold tracking-widest text-amber-300">
                        {adminResetTempCode.code}
                      </span>
                    </div>
                  )}
                </div>
              )}
            </div>
          </div>
        </div>
      )}

      {/* Channel Settings Modal */}
      {editingChannel && (
        <div
          data-testid="channel-settings-modal"
          onClick={() => setEditingChannel(null)}
          className="animate-backdrop-in fixed inset-0 z-50 flex items-center justify-center bg-black/75 p-4"
        >
          <div
            onClick={(e) => e.stopPropagation()}
            className="animate-modal-in w-full max-w-md rounded-2xl border border-zinc-700 bg-[#2b2d31] p-5 shadow-2xl"
          >
            <div className="mb-4 flex items-center justify-between">
              <h3 className="text-base font-bold text-white flex items-center gap-2">
                <Hash className="h-4 w-4 text-zinc-400" />
                Настройки канала
              </h3>
              <button
                onClick={() => setEditingChannel(null)}
                className="rounded p-1 text-zinc-400 hover:bg-zinc-700 hover:text-white"
              >
                <X className="h-4 w-4" />
              </button>
            </div>
            <div className="space-y-4">
              <div>
                <label className="mb-1 block text-xs font-semibold uppercase text-zinc-400">Название канала</label>
                <input
                  data-testid="channel-name-input"
                  value={editChannelName}
                  onChange={(e) => setEditChannelName(e.target.value)}
                  className="w-full rounded-lg border border-zinc-700 bg-[#1e1f22] px-3 py-2 text-sm text-white outline-none focus:border-indigo-500"
                />
              </div>
              <div>
                <label className="mb-1 block text-xs font-semibold uppercase text-zinc-400">
                  Доступ к каналу (пусто = открыт всем, иначе только выбранные и админы)
                </label>
                <div className="max-h-48 space-y-1 overflow-y-auto rounded-lg border border-zinc-700 bg-[#1e1f22] p-2">
                  {members.map((m) => {
                    const checked = editChannelAllowed.includes(m.user_id);
                    return (
                      <label key={m.user_id} className="flex cursor-pointer items-center gap-2 rounded px-2 py-1 text-xs text-zinc-200 hover:bg-zinc-800">
                        <input
                          type="checkbox"
                          checked={checked}
                          onChange={() =>
                            setEditChannelAllowed((prev) =>
                              checked ? prev.filter((id) => id !== m.user_id) : [...prev, m.user_id]
                            )
                          }
                          className="accent-indigo-500"
                        />
                        <span>{m.display_name || m.username}</span>
                        <span className="text-zinc-500">@{m.username}</span>
                      </label>
                    );
                  })}
                </div>
              </div>
              <div className="flex items-center justify-between gap-2 pt-2">
                {editingChannel.channel_id !== "general" ? (
                  <button
                    type="button"
                    onClick={async () => {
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
                    className="flex items-center gap-1 rounded-lg bg-rose-600/20 px-3 py-2 text-xs font-semibold text-rose-400 hover:bg-rose-600/30"
                  >
                    <Trash2 className="h-3.5 w-3.5" />
                    Удалить
                  </button>
                ) : (
                  <span />
                )}
                <div className="flex items-center gap-2">
                  <button
                    onClick={() => setEditingChannel(null)}
                    className="rounded-lg px-3 py-2 text-xs font-semibold text-zinc-300 hover:bg-zinc-700"
                  >
                    Отмена
                  </button>
                  <button
                    data-testid="channel-settings-save"
                    onClick={async () => {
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
                          prev.map((c) => (c.channel_id === editingChannel.channel_id ? { ...c, ...updated } : c))
                        );
                        setEditingChannel(null);
                      }
                    }}
                    className="rounded-lg bg-indigo-600 px-4 py-2 text-xs font-semibold text-white hover:bg-indigo-500"
                  >
                    Сохранить
                  </button>
                </div>
              </div>
            </div>
          </div>
        </div>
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
        <div
          data-testid="custom-context-menu"
          onClick={(e) => e.stopPropagation()}
          style={{
            left: Math.min(contextMenu.x, typeof window !== "undefined" ? window.innerWidth - 220 : contextMenu.x),
            top: Math.min(contextMenu.y, typeof window !== "undefined" ? window.innerHeight - 280 : contextMenu.y),
          }}
          className="fixed z-50 w-52 rounded-xl border border-zinc-700 bg-[#1e1f22] p-1.5 shadow-2xl text-xs text-zinc-200"
        >
          {contextMenu.kind === "message" && (() => {
            const cm = contextMenu.msg;
            const isOwn = cm.sender_user_id === session?.userId;
            return (
              <div className="space-y-0.5">
                <div className="flex items-center justify-between px-1.5 py-1 border-b border-zinc-800 mb-1">
                  {["👍", "❤️", "😂", "🔥", "😮"].map((em) => (
                    <button
                      key={em}
                      onClick={() => {
                        sendWsEvent(wsRef.current, "msg.react", { message_id: cm.message_id, emoji: em });
                        setContextMenu(null);
                      }}
                      className="rounded p-1 text-sm hover:bg-zinc-700"
                    >
                      {em}
                    </button>
                  ))}
                </div>
                <button
                  onClick={() => {
                    setReplyingTo(cm);
                    setContextMenu(null);
                    composerRef.current?.focus();
                  }}
                  className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 hover:bg-indigo-600 hover:text-white"
                >
                  <Reply className="h-3.5 w-3.5" /> Ответить
                </button>
                <button
                  onClick={() => {
                    copyToClipboard(cm.text || "");
                    setContextMenu(null);
                  }}
                  className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 hover:bg-indigo-600 hover:text-white"
                >
                  <Copy className="h-3.5 w-3.5" /> Копировать текст
                </button>
                {contextMenu.linkUrl && (
                  <button
                    data-testid="ctx-copy-url"
                    onClick={() => {
                      copyToClipboard(contextMenu.linkUrl!);
                      setContextMenu(null);
                    }}
                    className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 hover:bg-indigo-600 hover:text-white"
                  >
                    <Copy className="h-3.5 w-3.5" /> Копировать URL
                  </button>
                )}
                <button
                  onClick={() => {
                    sendWsEvent(wsRef.current, "msg.pin", { message_id: cm.message_id, pinned: !cm.pinned });
                    setContextMenu(null);
                  }}
                  className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 hover:bg-indigo-600 hover:text-white"
                >
                  <Pin className="h-3.5 w-3.5" /> {cm.pinned ? "Открепить" : "Закрепить"}
                </button>
                {isOwn && (
                  <button
                    onClick={() => {
                      setEditingMsg(cm);
                      setInput(cm.text);
                      setContextMenu(null);
                      composerRef.current?.focus();
                    }}
                    className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 hover:bg-indigo-600 hover:text-white"
                  >
                    <Edit2 className="h-3.5 w-3.5" /> Редактировать
                  </button>
                )}
                {(isOwn || session?.role === "admin") && (
                  <button
                    onClick={() => {
                      sendWsEvent(wsRef.current, "msg.delete", { message_id: cm.message_id });
                      setContextMenu(null);
                    }}
                    className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 text-rose-400 hover:bg-rose-600 hover:text-white"
                  >
                    <Trash2 className="h-3.5 w-3.5" /> Удалить
                  </button>
                )}
              </div>
            );
          })()}
          {contextMenu.kind === "member" && (() => {
            const m = contextMenu.member;
            const isSelf = m.user_id === session?.userId;
            return (
              <div className="space-y-0.5">
                <button
                  onClick={() => {
                    setProfileModalUser(m);
                    setContextMenu(null);
                  }}
                  className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 hover:bg-indigo-600 hover:text-white"
                >
                  Профиль @{m.username}
                </button>
                <button
                  onClick={() => {
                    setInput((cur) => `${cur}@${m.username} `);
                    setContextMenu(null);
                    composerRef.current?.focus();
                  }}
                  className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 hover:bg-indigo-600 hover:text-white"
                >
                  Упомянуть @{m.username}
                </button>
                {!isSelf && callStatus === "idle" && (
                  <>
                    <button
                      onClick={() => {
                        setContextMenu(null);
                        startCall(m.user_id, false);
                      }}
                      className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 hover:bg-emerald-600 hover:text-white"
                    >
                      <Phone className="h-3.5 w-3.5" /> Аудиозвонок
                    </button>
                    <button
                      onClick={() => {
                        setContextMenu(null);
                        startCall(m.user_id, true);
                      }}
                      className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 hover:bg-indigo-600 hover:text-white"
                    >
                      <Video className="h-3.5 w-3.5" /> Видеозвонок
                    </button>
                  </>
                )}
                {!isSelf && (
                  <button
                    onClick={() => {
                      const { x, y } = contextMenu;
                      setContextMenu(null);
                      setAudioContextMenu({ x, y, targetId: m.user_id, label: m.display_name || m.username });
                    }}
                    className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 hover:bg-zinc-700"
                  >
                    <Sliders className="h-3.5 w-3.5" /> Громкость участника
                  </button>
                )}
              </div>
            );
          })()}
          {contextMenu.kind === "channel" && (() => {
            const c = contextMenu.channel;
            return (
              <div className="space-y-0.5">
                <button
                  onClick={() => {
                    setActiveChannelId(c.channel_id);
                    setUnreadByChannel((prev) => ({ ...prev, [c.channel_id]: 0 }));
                    loadChannelMessages(c.channel_id, 0).catch(() => {});
                    setContextMenu(null);
                  }}
                  className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 hover:bg-indigo-600 hover:text-white"
                >
                  <Hash className="h-3.5 w-3.5" /> Открыть #{c.name}
                </button>
                <button
                  onClick={() => {
                    setUnreadByChannel((prev) => ({ ...prev, [c.channel_id]: 0 }));
                    setContextMenu(null);
                  }}
                  className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 hover:bg-indigo-600 hover:text-white"
                >
                  <Check className="h-3.5 w-3.5" /> Отметить прочитанным
                </button>
                {session?.role === "admin" && (
                  <button
                    onClick={() => {
                      setEditingChannel(c);
                      setEditChannelName(c.name);
                      setEditChannelAllowed(c.allowed_users || []);
                      setContextMenu(null);
                    }}
                    className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 hover:bg-indigo-600 hover:text-white"
                  >
                    <Settings className="h-3.5 w-3.5" /> Настройки канала
                  </button>
                )}
              </div>
            );
          })()}
        </div>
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

function FileGridThumb({
  msg,
  loader,
}: {
  msg: ChatMessage;
  loader: () => Promise<Uint8Array | null>;
}) {
  const cacheKey = `${msg.message_id}:${msg.file_blob_id || ""}`;
  const [url, setUrl] = useState<string | null>(() => getCachedImageUrl(cacheKey));
  const loaderRef = useRef(loader);
  loaderRef.current = loader;

  useEffect(() => {
    const cached = getCachedImageUrl(cacheKey);
    if (cached) {
      setUrl(cached);
      return;
    }
    let alive = true;
    loaderRef.current().then((bytes) => {
      if (alive && bytes) {
        const objUrl = URL.createObjectURL(new Blob([bytes as BlobPart]));
        setCachedImageUrl(cacheKey, objUrl);
        setUrl(objUrl);
      }
    });
    return () => {
      alive = false;
    };
  }, [cacheKey]);

  if (!url) return <ImageIcon className="h-6 w-6 animate-pulse text-indigo-400/70" />;
  return <img src={url} alt={msg.file_name || "preview"} className="h-full w-full object-cover" />;
}

function ImageAttachment({
  msg,
  loader,
  onZoom,
  onSaveAs,
  onImageLoaded,
}: {
  msg: ChatMessage;
  loader: () => Promise<Uint8Array | null>;
  onZoom: (url: string) => void;
  onSaveAs: () => void;
  onImageLoaded?: () => void;
}) {
  const cacheKey = `${msg.message_id}:${msg.file_blob_id || ""}`;
  const [url, setUrl] = useState<string | null>(() => getCachedImageUrl(cacheKey));
  const [imgLoaded, setImgLoaded] = useState(() => Boolean(getCachedImageUrl(cacheKey)));
  const loaderRef = useRef(loader);
  loaderRef.current = loader;

  useEffect(() => {
    const cached = getCachedImageUrl(cacheKey);
    if (cached) {
      setUrl(cached);
      return;
    }
    let alive = true;
    loaderRef.current().then((bytes) => {
      if (alive && bytes) {
        const objUrl = URL.createObjectURL(new Blob([bytes as BlobPart]));
        setCachedImageUrl(cacheKey, objUrl);
        setUrl(objUrl);
      }
    });
    return () => {
      alive = false;
    };
  }, [cacheKey]);

  if (!url) {
    return (
      <div
        className="mt-1.5 flex h-48 w-64 animate-pulse items-center justify-center rounded-lg border border-zinc-700/60 bg-zinc-800/70 text-xs text-zinc-500"
        aria-label="Расшифровка изображения"
      >
        Расшифровка изображения...
      </div>
    );
  }
  return (
    <div className="group/img relative mt-1.5 inline-block max-w-sm">
      {!imgLoaded && (
        <div className="h-48 w-64 animate-pulse rounded-lg border border-zinc-700/60 bg-zinc-800/70" />
      )}
      <img
        src={url}
        alt={msg.file_name || "image"}
        onLoad={() => {
          setImgLoaded(true);
          onImageLoaded?.();
        }}
        onClick={() => onZoom(url)}
        className={`max-h-64 max-w-sm cursor-pointer rounded-lg border border-zinc-700/70 object-contain transition-opacity duration-200 ${
          imgLoaded ? "opacity-100" : "absolute inset-0 h-0 w-0 opacity-0"
        }`}
      />
      <button
        data-testid="image-save-as-btn"
        onClick={(e) => {
          e.stopPropagation();
          onSaveAs();
        }}
        title={`Сохранить как... (${msg.file_name || "image"})`}
        className="absolute right-2 top-2 hidden items-center justify-center rounded-md bg-black/75 p-1.5 text-white shadow hover:bg-indigo-600 group-hover/img:flex"
      >
        <Download className="h-4 w-4" />
      </button>
    </div>
  );
}

function MediaAttachment({
  msg,
  isVideo,
  loader,
  onSaveAs,
}: {
  msg: ChatMessage;
  isVideo?: boolean;
  loader: () => Promise<Uint8Array | null>;
  onSaveAs: () => void;
}) {
  const video = isVideo ?? /\.(mp4|webm|mov|mkv)$/i.test(msg.file_name || "");
  const [url, setUrl] = useState<string | null>(null);
  const loaderRef = useRef(loader);
  loaderRef.current = loader;

  useEffect(() => {
    let alive = true;
    let objUrl: string | null = null;
    loaderRef.current().then((bytes) => {
      if (alive && bytes) {
        const ext = (msg.file_name || "").split(".").pop()?.toLowerCase() || "";
        const mimeMap: Record<string, string> = {
          mp4: "video/mp4",
          webm: "video/webm",
          mov: "video/quicktime",
          mkv: "video/x-matroska",
          mp3: "audio/mpeg",
          wav: "audio/wav",
          ogg: "audio/ogg",
          m4a: "audio/mp4",
          flac: "audio/flac",
        };
        const mime = mimeMap[ext] || (video ? "video/mp4" : "audio/mpeg");
        objUrl = URL.createObjectURL(new Blob([bytes as BlobPart], { type: mime }));
        setUrl(objUrl);
      }
    });
    return () => {
      alive = false;
      if (objUrl) URL.revokeObjectURL(objUrl);
    };
  }, [msg.message_id, msg.file_blob_id, msg.file_name, video]);

  if (!url) {
    return (
      <div className="mt-1 text-xs text-zinc-500">
        {video ? "Расшифровка видео..." : "Расшифровка аудио..."}
      </div>
    );
  }
  return (
    <div data-testid="inline-media-player" className="mt-1.5 flex max-w-md flex-col gap-1.5 rounded-lg border border-zinc-700/70 bg-[#2b2d31] p-2">
      {video ? (
        <video src={url} controls playsInline className="max-h-72 w-full rounded bg-black" />
      ) : (
        <audio src={url} controls className="w-full" />
      )}
      <div className="flex items-center justify-between text-[11px] text-zinc-400">
        <span className="truncate">{msg.file_name || (video ? "video" : "audio")}</span>
        <button
          onClick={onSaveAs}
          title="Скачать"
          className="flex items-center gap-1 rounded bg-zinc-700 px-2 py-0.5 text-zinc-200 hover:bg-indigo-600 hover:text-white"
        >
          <Download className="h-3 w-3" /> Скачать
        </button>
      </div>
    </div>
  );
}

function TotpResetSetupModal({
  apiBase,
  token,
  initialSecret,
  initialUri,
  onDone,
}: {
  apiBase: string;
  token: string;
  initialSecret?: string;
  initialUri?: string;
  onDone: () => void;
}) {
  const [secret, setSecret] = useState(initialSecret || "");
  const [otpauthUri, setOtpauthUri] = useState(initialUri || "");
  const [qrDataUrl, setQrDataUrl] = useState("");
  const [copied, setCopied] = useState(false);
  const [code, setCode] = useState("");
  const [err, setErr] = useState("");

  useEffect(() => {
    if (initialSecret && initialUri) return;
    fetch(`${apiBase}/api/users/me/totp/setup`, {
      method: "POST",
      headers: { Authorization: `Bearer ${token}` },
    })
      .then((r) => r.json())
      .then((d) => {
        if (d.totp_secret) setSecret(d.totp_secret);
        if (d.otpauth_uri) setOtpauthUri(d.otpauth_uri);
      })
      .catch(() => {});
  }, [apiBase, token, initialSecret, initialUri]);

  useEffect(() => {
    if (!otpauthUri) return;
    QRCode.toDataURL(otpauthUri, { width: 200, margin: 1 })
      .then(setQrDataUrl)
      .catch(() => {});
  }, [otpauthUri]);

  return (
    <div data-testid="totp-reset-modal" className="fixed inset-0 z-50 flex items-center justify-center bg-black/80 p-4">
      <div className="w-full max-w-sm rounded-2xl border border-zinc-700 bg-[#2b2d31] p-5 shadow-2xl">
        <h3 className="text-base font-bold text-white">Привязка нового TOTP</h3>
        <p className="mt-1 text-xs text-zinc-400">
          Ваш TOTP был сброшен администратором. Отсканируйте QR-код в Google Authenticator (или введите ключ вручную) и введите 6-значный код.
        </p>
        {qrDataUrl && (
          <div className="mt-3 flex justify-center">
            <img src={qrDataUrl} alt="TOTP QR" className="rounded-lg bg-white p-2" />
          </div>
        )}
        {secret && (
          <div className="mt-3 flex items-center justify-between gap-2 rounded-lg bg-[#1e1f22] px-3 py-2">
            <div className="min-w-0">
              <div className="text-[10px] uppercase text-zinc-500">Секретный ключ</div>
              <div className="truncate select-all font-mono text-xs font-bold text-indigo-300">{secret}</div>
            </div>
            <button
              type="button"
              onClick={async () => {
                if (await copyToClipboard(secret)) {
                  setCopied(true);
                  setTimeout(() => setCopied(false), 1500);
                }
              }}
              className="shrink-0 rounded bg-zinc-700 p-1.5 text-zinc-200 hover:bg-zinc-600"
              title="Копировать ключ"
            >
              {copied ? <Check className="h-3.5 w-3.5 text-emerald-400" /> : <Copy className="h-3.5 w-3.5" />}
            </button>
          </div>
        )}
        <input
          data-testid="totp-reset-confirm-input"
          value={code}
          onChange={(e) => setCode(e.target.value.replace(/\D/g, "").slice(0, 6))}
          placeholder="Код из приложения (6 цифр)"
          className="mt-3 w-full rounded-lg border border-zinc-700 bg-[#1e1f22] px-3 py-2 text-center font-mono text-lg tracking-widest text-white outline-none focus:border-indigo-500"
        />
        {err && <div className="mt-2 text-xs text-rose-400">{err}</div>}
        <div className="mt-4 flex justify-end gap-2">
          <button
            data-testid="totp-reset-confirm-btn"
            onClick={async () => {
              setErr("");
              const res = await fetch(`${apiBase}/api/users/me/totp/confirm`, {
                method: "POST",
                headers: {
                  "Content-Type": "application/json",
                  Authorization: `Bearer ${token}`,
                },
                body: JSON.stringify({ totp_secret: secret, code }),
              });
              if (res.ok) {
                onDone();
              } else {
                setErr("Неверный код");
              }
            }}
            className="w-full rounded-lg bg-indigo-600 px-4 py-2 text-xs font-semibold text-white hover:bg-indigo-500"
          >
            Подтвердить и привязать TOTP
          </button>
        </div>
      </div>
    </div>
  );
}

function VideoTile({
  stream,
  mirror,
  muted,
  volume = 1,
  label,
  statsText,
  audioOutputId,
  onFullscreen,
}: {
  stream: MediaStream;
  mirror: boolean;
  muted?: boolean;
  volume?: number;
  label: string;
  statsText?: string;
  audioOutputId?: string;
  onFullscreen?: () => void;
}) {
  const ref = useRef<HTMLVideoElement | null>(null);
  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    el.srcObject = stream;
    el.volume = Math.max(0, Math.min(1, volume));
    el.muted = Boolean(mirror || muted);
    const tryPlay = () => {
      el.play().catch(() => {});
    };
    tryPlay();
    el.addEventListener("loadedmetadata", tryPlay);
    const tracks = stream.getTracks();
    tracks.forEach((t) => t.addEventListener("unmute", tryPlay));
    return () => {
      el.removeEventListener("loadedmetadata", tryPlay);
      tracks.forEach((t) => t.removeEventListener("unmute", tryPlay));
    };
  }, [stream]);

  useEffect(() => {
    if (ref.current) {
      ref.current.volume = Math.max(0, Math.min(1, volume));
      ref.current.muted = Boolean(mirror || muted);
    }
  }, [volume, muted, mirror]);

  useEffect(() => {
    const el = ref.current as (HTMLVideoElement & { setSinkId?: (id: string) => Promise<void> }) | null;
    if (!el || !audioOutputId || mirror || typeof el.setSinkId !== "function") return;
    el.setSinkId(audioOutputId).catch(() => {});
  }, [audioOutputId, mirror]);

  return (
    <div className="relative h-full w-full">
      <video
        ref={ref}
        autoPlay
        playsInline
        muted={Boolean(mirror || muted)}
        className={`h-full w-full object-contain ${mirror ? "-scale-x-100" : ""}`}
      />
      <div className="pointer-events-none absolute bottom-2 left-2 flex flex-col gap-0.5">
        <span className="rounded bg-black/55 px-2 py-0.5 text-xs text-white/90">{label}</span>
        {statsText && (
          <span data-testid="stream-fps-ping" className="rounded bg-black/40 px-2 py-0.5 font-mono text-[11px] text-white/65">
            {statsText}
          </span>
        )}
      </div>
      {onFullscreen && (
        <button
          onClick={onFullscreen}
          title="На весь экран"
          className="absolute right-2 top-2 rounded bg-black/60 p-1.5 text-white hover:bg-black/80"
        >
          <Maximize2 className="h-4 w-4" />
        </button>
      )}
    </div>
  );
}

function AudioStreamTile({
  stream,
  muted,
  volume = 1,
  avatarUrl,
  audioOutputId,
  label,
  onContextMenu,
}: {
  stream: MediaStream;
  muted?: boolean;
  volume?: number;
  avatarUrl?: string;
  audioOutputId?: string;
  label: string;
  onContextMenu?: (e: React.MouseEvent) => void;
}) {
  const ref = useRef<HTMLAudioElement | null>(null);
  const [blocked, setBlocked] = useState(false);
  const [speaking, setSpeaking] = useState(false);

  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    el.srcObject = stream;
    el.volume = Math.max(0, Math.min(1, volume));
    el.muted = Boolean(muted);
    const tryPlay = () => {
      el.play()
        .then(() => setBlocked(false))
        .catch(() => setBlocked(true));
    };
    tryPlay();
    const tracks = stream.getAudioTracks();
    tracks.forEach((t) => t.addEventListener("unmute", tryPlay));

    // Voice-reactive speaking ring via AnalyserNode
    let raf = 0;
    let ctx: AudioContext | null = null;
    if (tracks.length > 0 && !muted) {
      try {
        const AC = window.AudioContext || (window as unknown as { webkitAudioContext: typeof AudioContext }).webkitAudioContext;
        ctx = new AC({ latencyHint: "interactive" });
        const src = ctx.createMediaStreamSource(new MediaStream([tracks[0]]));
        const analyser = ctx.createAnalyser();
        analyser.fftSize = 256;
        src.connect(analyser);
        const buf = new Uint8Array(analyser.frequencyBinCount);
        const tick = () => {
          analyser.getByteTimeDomainData(buf);
          let sum = 0;
          for (let i = 0; i < buf.length; i++) {
            const v = (buf[i] - 128) / 128;
            sum += v * v;
          }
          const rms = Math.sqrt(sum / buf.length);
          setSpeaking(rms > 0.025);
          raf = requestAnimationFrame(tick);
        };
        tick();
      } catch {}
    } else {
      setSpeaking(false);
    }

    return () => {
      tracks.forEach((t) => t.removeEventListener("unmute", tryPlay));
      if (raf) cancelAnimationFrame(raf);
      ctx?.close().catch(() => {});
    };
  }, [stream, muted]);

  useEffect(() => {
    if (ref.current) {
      ref.current.volume = Math.max(0, Math.min(1, volume));
      ref.current.muted = Boolean(muted);
    }
  }, [volume, muted]);

  useEffect(() => {
    const el = ref.current as (HTMLAudioElement & { setSinkId?: (id: string) => Promise<void> }) | null;
    if (!el || !audioOutputId || typeof el.setSinkId !== "function") return;
    el.setSinkId(audioOutputId).catch(() => {});
  }, [audioOutputId]);

  return (
    <div
      data-testid="audio-stream-tile"
      onContextMenu={onContextMenu}
      className="relative flex flex-1 flex-col items-center justify-center rounded-lg border border-zinc-800 bg-zinc-900/90 p-4"
    >
      <audio ref={ref} autoPlay playsInline />
      <div
        data-speaking={speaking ? "true" : "false"}
        className={`flex h-16 w-16 items-center justify-center overflow-hidden rounded-full bg-indigo-600 text-2xl font-bold text-white shadow-lg transition-all duration-100 ${
          speaking ? "ring-4 ring-emerald-400 shadow-[0_0_20px_rgba(52,211,153,0.75)] scale-105" : "ring-2 ring-zinc-700"
        }`}
      >
        {avatarUrl ? <img src={avatarUrl} alt="" className="h-full w-full object-cover" /> : (label[0]?.toUpperCase() || "С")}
      </div>
      <div className="mt-2 text-sm font-semibold text-white">{label}</div>
      <div className="text-[11px] text-emerald-400">{muted ? "Звук выключен" : "Голос подключён"}</div>
      {blocked && (
        <button
          onClick={() => {
            ref.current?.play().then(() => setBlocked(false)).catch(() => {});
          }}
          className="mt-2 rounded bg-indigo-600 px-2.5 py-1 text-xs font-semibold text-white hover:bg-indigo-500"
        >
          🔊 Включить звук
        </button>
      )}
    </div>
  );
}

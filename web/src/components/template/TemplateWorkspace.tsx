"use client";

import React, { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import type { ChatMessage, Member } from "@/lib/chat-types";
import {
  dayKeyFromUnix,
  filterSlashCommands,
  formatBytes,
  formatDayLabel,
  isImageName,
  QUICK_REACTIONS,
  SLASH_COMMANDS_WITH_ARGS,
  type Channel,
  type SessionData,
  type VoiceRoomsMap,
} from "@/lib/app-types";
import { attachSmoothWheelScroll } from "@/lib/smooth-wheel";
import type { ClientSettings } from "@/components/SettingsModal";
import type { TelemetryPoint } from "@/components/ServerMonitorModal";
import type { ServerMetricsState } from "@/hooks/useWebSocketConnection";
import type { FileTransferProgress } from "@/lib/file-transfer-v3";
import { ChatMessageBody } from "@/components/ChatMessageBody";
import type {
  CallAudioDiagnostics,
  DisconnectedCallPeer,
  IncomingCallState,
  StreamStatsState,
} from "@/hooks/useCallManager";
import type { P2PTransferState } from "@/hooks/useP2PFileTransfer";
import type { IncomingFileP2PConsent } from "@/lib/p2p-signal-guard";
import { useResizableLayout } from "@/hooks/useResizableLayout";
import {
  type EmitEventAck,
  type EmitEventOptions,
  type ModuleContributionContext,
  type ModuleContributions,
  type ModuleManifest,
  type ModuleRegistryState,
  type ModuleState,
} from "@/modules/contracts";
import { isExternalFileDrag } from "@/lib/drag-drop-guard";
import { computeGroupReceiptSeq, isMessageGroupedWithPrev } from "@/lib/message-receipts";
import { formatMessagePreview, getChatMessageContent, resolveCallPeerDisplayName } from "@/lib/chat-message-content";
import {
  EMPTY_CHANNEL_COMPOSER_STATE,
  getChannelDraft,
  resolveChannelQuiet,
  setChannelDraft,
  setChannelQuiet,
  shouldSendComposerOnEnter,
  type ChannelComposerState,
} from "@/lib/composer-channel-state";
import { copyToClipboard } from "@/lib/sound";
import { saveChannelNotifyMode } from "@/lib/channel-notifications";
import {
  TemplateAvatar,
  describeMemberPresenceStatus,
  memberDisplayName,
  resolveMemberPresenceStatus,
} from "./TemplateAvatar";
import { TIcon, TemplateSvgDefs, WINTER_CAP_PATH, WINTER_FLAKES } from "./TemplateIcons";
import { TemplateCallSurface } from "./TemplateCallSurface";
import { TemplateFilesDialog } from "./TemplateFilesDialog";
import { TemplateSettingsDialog, type UnifiedSettingsTab } from "./TemplateSettingsDialog";
import {
  CreateChannelDialog,
  CustomModuleDialog,
  GifDialog,
  InviteDialog,
  MediaViewerDialog,
  MessageSearchDialog,
  PaletteDialog,
  PluginsDialog,
  ProfileDialog,
  ShortcutsDialog,
  StudioDialog,
  ThreadDialog,
  VoiceRoomDialog,
  type PaletteCommand,
  type TemplateUIPrefs,
} from "./TemplateDialogs";

const UI_PREFS_STORAGE_KEY = "hc_template_ui_prefs_v2";
const PINNED_MODULES_STORAGE_KEY = "hc_pinned_modules_v2";
const ROSTER_COLLAPSED_PREF = "hc_roster_collapsed";
const MUTED_CHANNELS_PREF = "hc_muted_channels";
const DEFAULT_UI_PREFS: TemplateUIPrefs = {
  layout: "team",
  compact: false,
  seasonal: false,
  smoothScroll: true,
  enterToSend: true,
  quietByDefault: false,
  sounds: true,
};
const QUICK_EMOJIS = ["👍", "❤️", "😂", "🔥", "🎉", "👀", "🙏", "🚀", "💯", "🤔", "😎", "💩"];

const IMAGE_URL_EXTS = [".gif", ".webp", ".png", ".jpg", ".jpeg"];
function isSafeExternalImageURL(raw: string): boolean {
  const trimmed = raw.trim();
  if (!trimmed.startsWith("https://") || trimmed.length > 2048 || /\s/.test(trimmed)) return false;
  try {
    const u = new URL(trimmed);
    if (u.protocol !== "https:") return false;
    const p = u.pathname.toLowerCase();
    return IMAGE_URL_EXTS.some((ext) => p.endsWith(ext));
  } catch {
    return false;
  }
}

function loadUiPrefs(): TemplateUIPrefs {
  if (typeof window === "undefined") return DEFAULT_UI_PREFS;
  try {
    const raw = localStorage.getItem(UI_PREFS_STORAGE_KEY);
    if (!raw) return DEFAULT_UI_PREFS;
    return { ...DEFAULT_UI_PREFS, ...(JSON.parse(raw) as Partial<TemplateUIPrefs>) };
  } catch {
    return DEFAULT_UI_PREFS;
  }
}

function loadPinnedModules(): string[] | null {
  if (typeof window === "undefined") {
    return null;
  }
  try {
    const raw = localStorage.getItem(PINNED_MODULES_STORAGE_KEY);
    if (!raw) return null;
    const parsed = JSON.parse(raw);
    return Array.isArray(parsed) ? parsed.filter((x): x is string => typeof x === "string") : [];
  } catch {
    return null;
  }
}

export interface TemplateWorkspaceProps {
  session: SessionData;
  wsConnected: boolean;
  showReconnectingBanner: boolean;
  pingMs: number | null;
  myPresenceStatus: "online" | "idle" | "dnd";
  onChangePresenceStatus: (st: "online" | "idle" | "dnd") => void;
  apiFetch: (path: string, opts?: RequestInit, tok?: string) => Promise<Record<string, unknown>>;
  // Channels & Members
  channels: Channel[];
  activeChannelId: string;
  onSelectChannel: (channelId: string) => void;
  onCreateChannel: (name: string, kind: "text" | "voice", maxParticipants: number) => Promise<void>;
  onOpenOrCreateDM: (peerUserId: string) => Promise<void>;
  members: Member[];
  unreadByChannel: Record<string, number>;
  // Messages & Files
  messages: ChatMessage[];
  feedRef: React.MutableRefObject<HTMLDivElement | null>;
  feedContentRef?: React.MutableRefObject<HTMLDivElement | null>;
  msgRefs?: React.MutableRefObject<Record<string, HTMLDivElement | null>>;
  onFeedScroll?: () => void;
  hasMore: boolean;
  loadingOlder: boolean;
  onLoadOlder: () => void;
  replyingTo: ChatMessage | null;
  setReplyingTo: (m: ChatMessage | null) => void;
  editingMsg: ChatMessage | null;
  setEditingMsg: (m: ChatMessage | null) => void;
  silentSend: boolean;
  setSilentSend: (v: boolean) => void;
  onSendMessage: (text: string) => Promise<void>;
  onSaveEditMessage: (msg: ChatMessage, newText: string) => Promise<void>;
  onDeleteMessage: (msgId: string) => void;
  onPinMessage: (msgId: string, pinned: boolean) => void;
  onToggleReaction: (msgId: string, emoji: string) => void;
  onToggleTodoItem: (msgId: string, idx: number, done: boolean) => void;
  onVotePoll: (msgId: string, optionIdx: number) => void;
  onRetryMessage: (msgId: string) => void;
  onDeleteFailedMessage: (msgId: string) => void;
  onUploadFile: (file: File, caption?: string) => Promise<boolean | void>;
  uploadingFile: boolean;
  onDownloadFile: (msg: ChatMessage) => Promise<void>;
  inlineImageUrls: Record<string, string>;
  onEnsureInlineImage: (msg: ChatMessage) => void;
  typingUserIds: string[];
  onComposerTyping: () => void;
  readUpToByPeer: Record<string, number>;
  // Voice & Direct P2P Calls
  voiceRooms: VoiceRoomsMap;
  activeVoiceChannelId: string | null;
  callStatus: "idle" | "calling" | "ringing" | "connected";
  callTopology: "p2p-mesh" | "sfu";
  callConnectedAt: number | null;
  iceState: string;
  mediaE2eeActive: boolean;
  callError: string | null;
  voiceNotice: string | null;
  micOn: boolean;
  deafened: boolean;
  localSpeaking?: boolean;
  remoteSpeaking?: boolean;
  camOn: boolean;
  screenOn: boolean;
  localStream: MediaStream | null;
  screenStream: MediaStream | null;
  remoteStreams: { id: string; stream: MediaStream }[];
  remoteStreamMeta: Record<string, { userId: string; deviceId: string; kind?: string }>;
  streamAudioPrefs: Record<string, { volume: number; muted: boolean }>;
  setStreamAudioPrefs?: React.Dispatch<React.SetStateAction<Record<string, { volume: number; muted: boolean }>>>;
  streamStats: StreamStatsState;
  packetLossPct: number;
  audioDiagnostics?: CallAudioDiagnostics;
  showStreamSettings?: boolean;
  setShowStreamSettings?: React.Dispatch<React.SetStateAction<boolean>>;
  callInputDevices?: MediaDeviceInfo[];
  callDeviceError?: string | null;
  onChangeCallInputDevice?: (kind: "audioinput" | "videoinput", deviceId: string) => void;
  onApplyLiveCallSettings?: (next?: ClientSettings) => void;
  peerUserId: string | null;
  incomingCall: IncomingCallState | null;
  disconnectedCallPeer?: DisconnectedCallPeer | null;
  onJoinVoiceChannel: (channelId: string) => void;
  onLeaveVoiceChannel: () => void;
  onStartP2PCall: (userId: string, video: boolean) => void;
  onAcceptIncomingP2P: (video: boolean, autoEnableE2EE?: boolean) => void;
  onRejectIncomingP2P: () => void;
  onReconnectCall?: () => void;
  onDismissReconnect?: () => void;
  onHangupCall: () => void;
  onToggleMic: () => void;
  onToggleDeafen: () => void;
  onToggleCam: () => void;
  onToggleScreen: () => void;
  onFullscreenStream: (stream: MediaStream) => void;
  onOpenStreamSettings: () => void;
  // Direct P2P File Transfer
  p2pStatus?: string | null;
  p2pSendProgress: P2PTransferState | null;
  p2pRecvProgress: P2PTransferState | null;
  p2pPendingOffer?: { id: string; name: string; size: number } | null;
  pendingFileP2PConnect?: IncomingFileP2PConsent | null;
  onAcceptFileP2PConnect?: () => void;
  onRejectFileP2PConnect?: () => void;
  p2pReceivedFiles?: { id: string; name: string; size: number; url: string }[];
  onP2PDecision?: (accept: boolean) => void;
  onRemoveP2PFile?: (fileId: string) => void;
  onSendP2PFile: (file: File) => void;
  onSendGroupP2PFile?: (targetUserId: string, targetDeviceId: string, file: File) => Promise<void>;
  onCancelP2P: () => void;
  // Modular Architecture
  modules: ModuleState[];
  localDisabledIds?: string[];
  onSetModuleLocallyDisabled?: (moduleId: string, disabled: boolean) => void;
  registryState?: ModuleRegistryState;
  registryError?: string | null;
  localRegistryIssue?: string | null;
  onReloadLocalPlugins?: () => Promise<void>;
  onRefreshModules?: () => Promise<unknown>;
  isModuleEnabled: (moduleId: string) => boolean;
  resolveModuleContributions?: (ctx: ModuleContributionContext) => ModuleContributions[];
  onSetModuleEnabled: (moduleId: string, enabled: boolean) => Promise<unknown>;
  onInstallModule: (manifest: ModuleManifest) => Promise<unknown>;
  onInstallLocalModule?: (manifest: ModuleManifest) => Promise<unknown>;
  onUpdateModule?: (moduleId: string, manifest: ModuleManifest) => Promise<unknown>;
  onUninstallModule: (moduleId: string) => Promise<unknown>;
  onUpdateModuleSettings: (moduleId: string, settings: Record<string, unknown>) => Promise<unknown>;
  onInvokeModuleAction: (moduleId: string, action: string, payload?: Record<string, unknown>) => Promise<Record<string, unknown>>;
  onEmitModuleEvent?: (
    moduleId: string,
    topic: string,
    payload: Record<string, unknown>,
    opts?: EmitEventOptions,
  ) => Promise<EmitEventAck | void>;
  // Built-in Feature Modals & Profile / Settings
  clientSettings: ClientSettings;
  onUpdateClientSettings: (next: ClientSettings) => void;
  onSaveProfile: (patch: {
    display_name: string;
    bio: string;
    avatar_color: string;
    avatar_url: string;
    status_text: string;
    status_color: string;
  }) => Promise<void>;
  onLogout: () => void;
  onOpenFullSettings: () => void;
  onOpenFilesDrawer: () => void;
  onOpenKanbanTask?: (taskId: string) => void;
  onSendThreadReply?: (rootMessageId: string, text: string) => Promise<void>;
  onOpenMediaPlayer?: () => void;
  // Legacy slash-command suggestion visibility; call actions come from the runtime.
  soundpadEnabled?: boolean;
  // Unified Graphite Files & Settings props (HC-06, HC-07, HC-14)
  activeUploadProgress?: FileTransferProgress | null;
  onDismissUploadProgress?: () => void;
  fileTransfers?: Record<string, FileTransferProgress>;
  allFilesDeleted?: boolean;
  deletedBlobIds?: Set<string>;
  onFetchDecryptedFile?: (msg: ChatMessage, maxBytes?: number, trackProgress?: boolean) => Promise<Uint8Array | null>;
  onLoadAllFiles?: (channelFilter?: string | null) => Promise<ChatMessage[]>;
  safetyCodeStr?: string;
  currentEpoch?: number;
  onGrantMcpKeyRoomKeys?: (keyId: string, e2eePubkeyB64: string) => Promise<number>;
  onGrantBotRoomKeys?: (botUserId: string, identityPubkeyB64: string) => Promise<number>;
  onMembersChanged?: () => Promise<void> | void;
  onReissueRoomKey?: () => Promise<void>;
  onSavePqcSeed?: (seed64: Uint8Array) => Promise<void>;
  serverMetrics?: ServerMetricsState | null;
  clientVersion?: string;
  telemetryHistory?: TelemetryPoint[];
}

export function TemplateWorkspace(props: TemplateWorkspaceProps) {
  const {
    session,
    wsConnected,
    showReconnectingBanner,
    myPresenceStatus,
    onChangePresenceStatus,
    apiFetch,
    channels,
    activeChannelId,
    onSelectChannel,
    onCreateChannel,
    onOpenOrCreateDM,
    members,
    unreadByChannel,
    messages,
    feedRef,
    feedContentRef,
    msgRefs,
    onFeedScroll,
    hasMore,
    loadingOlder,
    onLoadOlder,
    replyingTo,
    setReplyingTo,
    editingMsg,
    setEditingMsg,
    silentSend,
    setSilentSend,
    onSendMessage,
    onSaveEditMessage,
    onDeleteMessage,
    onPinMessage,
    onToggleReaction,
    onToggleTodoItem,
    onVotePoll,
    onRetryMessage,
    onDeleteFailedMessage,
    onUploadFile,
    uploadingFile,
    onDownloadFile,
    inlineImageUrls,
    onEnsureInlineImage,
    typingUserIds,
    onComposerTyping,
    readUpToByPeer,
    voiceRooms,
    activeVoiceChannelId,
    callStatus,
    callTopology,
    callConnectedAt,
    iceState,
    mediaE2eeActive,
    callError,
    voiceNotice,
    micOn,
    deafened,
    localSpeaking = false,
    remoteSpeaking = false,
    camOn,
    screenOn,
    localStream,
    screenStream,
    remoteStreams,
    remoteStreamMeta,
    streamAudioPrefs,
    setStreamAudioPrefs,
    streamStats,
    packetLossPct,
    audioDiagnostics,
    showStreamSettings = false,
    setShowStreamSettings,
    callInputDevices = [],
    callDeviceError = null,
    onChangeCallInputDevice,
    onApplyLiveCallSettings,
    peerUserId,
    incomingCall,
    disconnectedCallPeer = null,
    onJoinVoiceChannel,
    onLeaveVoiceChannel,
    onStartP2PCall,
    onAcceptIncomingP2P,
    onRejectIncomingP2P,
    onReconnectCall,
    onDismissReconnect,
    onHangupCall,
    onToggleMic,
    onToggleDeafen,
    onToggleCam,
    onToggleScreen,
    onFullscreenStream,
    onOpenStreamSettings,
    p2pStatus,
    p2pSendProgress,
    p2pRecvProgress,
    p2pPendingOffer,
    pendingFileP2PConnect,
    onAcceptFileP2PConnect,
    onRejectFileP2PConnect,
    p2pReceivedFiles,
    onP2PDecision,
    onRemoveP2PFile,
    onSendP2PFile,
    onSendGroupP2PFile,
    onCancelP2P,
    modules,
    localDisabledIds = [],
    onSetModuleLocallyDisabled,
    registryState = "ready",
    registryError = null,
    localRegistryIssue = null,
    onReloadLocalPlugins,
    onRefreshModules,
    isModuleEnabled,
    resolveModuleContributions,
    onSetModuleEnabled,
    onInstallModule,
    onInstallLocalModule,
    onUpdateModule,
    onUninstallModule,
    onUpdateModuleSettings,
    onInvokeModuleAction,
    onEmitModuleEvent,
    clientSettings,
    onUpdateClientSettings,
    onSaveProfile,
    onLogout,
    onOpenFullSettings,
    onOpenFilesDrawer,
    onOpenKanbanTask,
    onSendThreadReply,
    soundpadEnabled = false,
    activeUploadProgress = null,
    onDismissUploadProgress,
    fileTransfers,
    allFilesDeleted = false,
    deletedBlobIds,
    onFetchDecryptedFile,
    onLoadAllFiles,
    safetyCodeStr,
    currentEpoch,
    onGrantMcpKeyRoomKeys,
    onGrantBotRoomKeys,
    onMembersChanged,
    onReissueRoomKey,
    onSavePqcSeed,
    serverMetrics,
    clientVersion,
    telemetryHistory,
    pingMs,
  } = props;

  type CtxMenuTarget =
    | { kind: "message"; msg: ChatMessage; x: number; y: number; trigger?: HTMLElement | null }
    | { kind: "channel"; channel: Channel; x: number; y: number; trigger?: HTMLElement | null }
    | { kind: "dm"; peer: Member; channel?: Channel; x: number; y: number; trigger?: HTMLElement | null }
    | { kind: "voice"; room: Channel; x: number; y: number; trigger?: HTMLElement | null };

  const [uiPrefs, setUiPrefs] = useState<TemplateUIPrefs>(loadUiPrefs);
  const [pinnedModules, setPinnedModules] = useState<string[] | null>(loadPinnedModules);
  const [navClosed, setNavClosed] = useState(false);
  const [navOpenMobile, setNavOpenMobile] = useState(false);
  // HC-11: Independent persisted rosterCollapsed vs DM card collapsed + auto-hide during DM calls
  const [rosterCollapsed, setRosterCollapsed] = useState<boolean>(() => {
    if (typeof window === "undefined") return false;
    try {
      return localStorage.getItem(ROSTER_COLLAPSED_PREF) === "true";
    } catch {
      return false;
    }
  });
  const [dmCardCollapsed, setDmCardCollapsed] = useState(false);
  const [callDmInfoExpanded, setCallDmInfoExpanded] = useState(false);
  const [isWideDesktop, setIsWideDesktop] = useState<boolean>(() =>
    typeof window !== "undefined" ? window.matchMedia("(min-width:1120px)").matches : true,
  );
  const [mutedChannels, setMutedChannels] = useState<Set<string>>(() => {
    if (typeof window === "undefined") return new Set();
    try {
      const raw = JSON.parse(localStorage.getItem(MUTED_CHANNELS_PREF) || "[]");
      return new Set(Array.isArray(raw) ? raw.filter((s): s is string => typeof s === "string") : []);
    } catch {
      return new Set();
    }
  });
  const [showSidebarFilter, setShowSidebarFilter] = useState(false);
  const [sidebarQuery, setSidebarQuery] = useState("");
  const [rosterQuery, setRosterQuery] = useState("");
  const [expandedVoiceIds, setExpandedVoiceIds] = useState<Record<string, boolean>>({});
  const [statusPopupOpen, setStatusPopupOpen] = useState(false);
  const [functionsPopupOpen, setFunctionsPopupOpen] = useState(false);
  const [emojiPopupOpen, setEmojiPopupOpen] = useState(false);
  const [callDetached, setCallDetached] = useState(false);
  const [callPipHidden, setCallPipHidden] = useState(false);
  const [noticeText, setNoticeText] = useState<string | null>(null);
  const [composerState, setComposerState] = useState<ChannelComposerState>(EMPTY_CHANNEL_COMPOSER_STATE);
  const [dragOverExternal, setDragOverExternal] = useState(false);
  const [highlightedMsgId, setHighlightedMsgId] = useState<string | null>(null);
  const [ctxMenuState, setCtxMenuState] = useState<CtxMenuTarget | null>(null);
  const [ctxMenuCoords, setCtxMenuCoords] = useState<{ left: number; top: number } | null>(null);
  const [pendingDeleteMsg, setPendingDeleteMsg] = useState<ChatMessage | null>(null);
  const [copyFallbackText, setCopyFallbackText] = useState<string | null>(null);

  // Studio Dialog open states (ALL unified Graphite)
  const [profileOpen, setProfileOpen] = useState(false);
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [settingsTab, setSettingsTab] = useState<UnifiedSettingsTab>("appearance");
  const [filesOpen, setFilesOpen] = useState(false);
  const [filesChannelFilter, setFilesChannelFilter] = useState<string | null>(null);
  const [filesSelectedMsgId, setFilesSelectedMsgId] = useState<string | null>(null);
  const [pluginsOpen, setPluginsOpen] = useState(false);
  const [searchOpen, setSearchOpen] = useState(false);
  const [paletteOpen, setPaletteOpen] = useState(false);
  const [gifOpen, setGifOpen] = useState(false);
  const [pinsOpen, setPinsOpen] = useState(false);
  const [inviteOpen, setInviteOpen] = useState(false);
  const [shortcutsOpen, setShortcutsOpen] = useState(false);
  const [activeThreadRootId, setActiveThreadRootId] = useState<string | null>(null);
  const [membersDrawerOpen, setMembersDrawerOpen] = useState(false);
  const [dmDrawerOpen, setDmDrawerOpen] = useState(false);
  const [mediaViewer, setMediaViewer] = useState<{ url: string; name: string } | null>(null);
  const [voiceDialogRoom, setVoiceDialogRoom] = useState<Channel | null>(null);
  const [createChannelMode, setCreateChannelMode] = useState<"text" | "voice" | null>(null);
  const [activeCustomModule, setActiveCustomModule] = useState<ModuleState | null>(null);

  const shellRef = useRef<HTMLDivElement | null>(null);
  const ctxMenuRef = useRef<HTMLDivElement | null>(null);
  const ctxLongPressRef = useRef<{ id: number; x: number; y: number; timer: ReturnType<typeof setTimeout> } | null>(null);
  const ctxIgnoreClickUntilRef = useRef<number>(0);
  const draftRef = useRef<HTMLTextAreaElement | null>(null);
  const copyFallbackRef = useRef<HTMLTextAreaElement | null>(null);
  const preEditDraftRef = useRef<{ channelId: string; text: string } | null>(null);
  const prevChannelIdRef = useRef<string>(activeChannelId);
  const fileInputRef = useRef<HTMLInputElement | null>(null);
  const noticeTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const internalDragRef = useRef(false);
  const msgDomMapRef = useRef<Map<string, HTMLDivElement>>(new Map());

  const openUnifiedSettings = useCallback((initial: UnifiedSettingsTab = "appearance") => {
    setSettingsTab(initial);
    setSettingsOpen(true);
  }, []);

  const openUnifiedFiles = useCallback((channelId: string | null = null, selectedMsgId: string | null = null) => {
    setFilesChannelFilter(channelId);
    setFilesSelectedMsgId(selectedMsgId);
    setFilesOpen(true);
  }, []);

  const toggleMuteChannel = useCallback((channelKey: string) => {
    setMutedChannels((prev) => {
      const next = new Set(prev);
      const willMute = !next.has(channelKey);
      if (willMute) next.add(channelKey);
      else next.delete(channelKey);
      try {
        localStorage.setItem(MUTED_CHANNELS_PREF, JSON.stringify(Array.from(next)));
      } catch {}
      saveChannelNotifyMode(channelKey, willMute ? "muted" : "all");
      return next;
    });
  }, []);

  // HC-08: Exact v14 resizable layout controller
  const { resetAllLayoutSizes, resetNotice } = useResizableLayout(shellRef, `${uiPrefs.layout}`);

  // Persist rosterCollapsed independently from DM card (HC-11)
  useEffect(() => {
    try {
      localStorage.setItem(ROSTER_COLLAPSED_PREF, String(rosterCollapsed));
    } catch {}
  }, [rosterCollapsed]);

  // Track wide desktop breakpoint (1120px) for accurate aria-expanded / aria-controls (HC-17)
  useEffect(() => {
    if (typeof window === "undefined") return;
    const mq = window.matchMedia("(min-width:1120px)");
    const update = () => {
      setIsWideDesktop(mq.matches);
      if (mq.matches) {
        setMembersDrawerOpen(false);
        setDmDrawerOpen(false);
      }
    };
    update();
    mq.addEventListener("change", update);
    return () => mq.removeEventListener("change", update);
  }, []);

  const closeCtxMenu = useCallback((restoreFocus = false) => {
    setCtxMenuState((prev) => {
      if (restoreFocus && prev?.trigger && prev.trigger.isConnected) {
        requestAnimationFrame(() => prev.trigger?.focus({ preventScroll: true }));
      }
      return null;
    });
    setCtxMenuCoords(null);
  }, []);

  // HC-09: Measure actual context menu bounding box and clamp to visualViewport
  useLayoutEffect(() => {
    if (!ctxMenuState || !ctxMenuRef.current) return;
    const rect = ctxMenuRef.current.getBoundingClientRect();
    const vv = window.visualViewport;
    const vx = vv?.offsetLeft ?? 0;
    const vy = vv?.offsetTop ?? 0;
    const vw = vv?.width ?? window.innerWidth;
    const vh = vv?.height ?? window.innerHeight;
    const left = Math.max(vx + 8, Math.min(ctxMenuState.x, vx + vw - rect.width - 8));
    const top = Math.max(vy + 8, Math.min(ctxMenuState.y, vy + vh - rect.height - 8));
    setCtxMenuCoords({ left, top });
    ctxMenuRef.current.querySelector<HTMLButtonElement>("button")?.focus({ preventScroll: true });
  }, [ctxMenuState]);

  const draft = getChannelDraft(composerState, activeChannelId);
  const resolvedQuiet = resolveChannelQuiet(composerState, activeChannelId, uiPrefs.quietByDefault);

  // Staged file attachments (Kanban 519bb8a8: send attachment + caption in a single E2EE message)
  type PendingAttachment = { id: string; file: File; previewUrl?: string };
  const [pendingFiles, setPendingFiles] = useState<PendingAttachment[]>([]);
  const pendingFilesRef = useRef<PendingAttachment[]>([]);
  pendingFilesRef.current = pendingFiles;

  const stagePendingFiles = useCallback((files: File[]) => {
    if (!files.length) return;
    setPendingFiles((prev) => {
      const next = [...prev];
      for (const file of files) {
        if (next.length >= 10) break;
        const previewUrl =
          typeof URL !== "undefined" && (file.type.startsWith("image/") || isImageName(file.name))
            ? URL.createObjectURL(file)
            : undefined;
        next.push({
          id: `${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 8)}`,
          file,
          previewUrl,
        });
      }
      return next;
    });
    setTimeout(() => draftRef.current?.focus(), 0);
  }, []);

  const removePendingFile = useCallback((id: string) => {
    setPendingFiles((prev) => {
      const target = prev.find((item) => item.id === id);
      if (target?.previewUrl) {
        try {
          URL.revokeObjectURL(target.previewUrl);
        } catch {}
      }
      return prev.filter((item) => item.id !== id);
    });
  }, []);

  useEffect(() => {
    return () => {
      for (const item of pendingFilesRef.current) {
        if (item.previewUrl) {
          try {
            URL.revokeObjectURL(item.previewUrl);
          } catch {}
        }
      }
    };
  }, []);

  // Slash command autocomplete state (Kanban ae925464)
  const [slashDismissed, setSlashDismissed] = useState(false);
  const [slashActiveIdx, setSlashActiveIdx] = useState(0);
  const slashMenuRef = useRef<HTMLDivElement | null>(null);
  const slashMatches = useMemo(
    () =>
      slashDismissed
        ? []
        : filterSlashCommands(draft, {
            soundpadEnabled,
            editing: Boolean(editingMsg),
          }),
    [draft, editingMsg, soundpadEnabled, slashDismissed],
  );
  const slashMenuOpen = slashMatches.length > 0;

  useEffect(() => {
    setSlashActiveIdx(0);
  }, [draft]);

  useEffect(() => {
    if (!slashMenuOpen) return;
    const onPointerDown = (e: PointerEvent) => {
      const target = e.target as Node | null;
      if (
        target &&
        !slashMenuRef.current?.contains(target) &&
        !draftRef.current?.contains(target)
      ) {
        setSlashDismissed(true);
      }
    };
    document.addEventListener("pointerdown", onPointerDown);
    return () => document.removeEventListener("pointerdown", onPointerDown);
  }, [slashMenuOpen]);

  // Real interruptible rAF smooth mouse-wheel scroll on chat feed (Kanban 6540f85e)
  useEffect(() => {
    if (!uiPrefs.smoothScroll) return;
    return attachSmoothWheelScroll(feedRef.current);
  }, [uiPrefs.smoothScroll, activeChannelId, feedRef]);

  const setDraft = useCallback(
    (next: string | ((prev: string) => string)) => {
      setComposerState((prev) => {
        const cur = getChannelDraft(prev, activeChannelId);
        const val = typeof next === "function" ? next(cur) : next;
        return setChannelDraft(prev, activeChannelId, val);
      });
    },
    [activeChannelId],
  );

  const showNotice = useCallback((msg: string) => {
    setNoticeText(msg);
    if (noticeTimerRef.current) clearTimeout(noticeTimerRef.current);
    noticeTimerRef.current = setTimeout(() => setNoticeText(null), 3200);
  }, []);

  const handleCopyText = useCallback(
    async (text: string) => {
      const ok = await copyToClipboard(text);
      if (ok) {
        showNotice("Скопировано");
      } else {
        setCopyFallbackText(text);
      }
    },
    [showNotice],
  );

  useEffect(() => {
    if (!copyFallbackText) return;
    const t = setTimeout(() => {
      copyFallbackRef.current?.focus();
      copyFallbackRef.current?.select();
    }, 30);
    return () => clearTimeout(t);
  }, [copyFallbackText]);

  // Sync template document dataset attributes (exact match with hypercord-template.html)
  useEffect(() => {
    const root = document.documentElement;
    root.dataset.layout = uiPrefs.layout;
    root.dataset.compact = String(uiPrefs.compact);
    root.dataset.smoothScroll = String(uiPrefs.smoothScroll);
    root.dataset.season = uiPrefs.seasonal ? "winter" : "off";
    try {
      localStorage.setItem(UI_PREFS_STORAGE_KEY, JSON.stringify(uiPrefs));
    } catch {}
  }, [uiPrefs]);

  useEffect(() => {
    if (pinnedModules == null) return;
    try {
      localStorage.setItem(PINNED_MODULES_STORAGE_KEY, JSON.stringify(pinnedModules));
    } catch {}
  }, [pinnedModules]);

  // HC-10: keep per-channel quiet mode synchronized with parent send pipeline without clobbering overrides
  useEffect(() => {
    setSilentSend(resolvedQuiet);
  }, [resolvedQuiet, setSilentSend]);

  // HC-10: switching channels cancels active reply/edit cleanly and restores any stashed pre-edit draft
  useEffect(() => {
    const prevChan = prevChannelIdRef.current;
    if (prevChan !== activeChannelId) {
      prevChannelIdRef.current = activeChannelId;
      if (preEditDraftRef.current && preEditDraftRef.current.channelId === prevChan) {
        const restore = preEditDraftRef.current;
        preEditDraftRef.current = null;
        setComposerState((prev) => setChannelDraft(prev, restore.channelId, restore.text));
      }
      setReplyingTo(null);
      setEditingMsg(null);
      if (draftRef.current) draftRef.current.style.height = "auto";
    }
  }, [activeChannelId, setEditingMsg, setReplyingTo]);

  // Populate draft when editing a message, remembering prior channel draft for cancel restore
  useEffect(() => {
    if (editingMsg) {
      setComposerState((prev) => {
        if (!preEditDraftRef.current) {
          preEditDraftRef.current = {
            channelId: activeChannelId,
            text: getChannelDraft(prev, activeChannelId),
          };
        }
        return setChannelDraft(prev, activeChannelId, editingMsg.text);
      });
      setTimeout(() => draftRef.current?.focus(), 20);
    }
  }, [editingMsg, activeChannelId]);

  // Track internal drags (Kanban 0d28d0fc fix: dragging an in-app <img> must NEVER upload it!)
  useEffect(() => {
    const onDragStart = () => {
      internalDragRef.current = true;
    };
    const onDragEnd = () => {
      internalDragRef.current = false;
      setDragOverExternal(false);
    };
    document.addEventListener("dragstart", onDragStart, true);
    document.addEventListener("dragend", onDragEnd, true);
    window.addEventListener("blur", onDragEnd);
    return () => {
      document.removeEventListener("dragstart", onDragStart, true);
      document.removeEventListener("dragend", onDragEnd, true);
      window.removeEventListener("blur", onDragEnd);
    };
  }, []);

  // Fade-in scrollbar `.is-scrolling` + Ctrl+K Command Palette shortcut + Escape closes popups
  useEffect(() => {
    const idleTimers = new WeakMap<Element, ReturnType<typeof setTimeout>>();
    const onScroll = (ev: Event) => {
      const el = ev.target;
      if (!(el instanceof Element)) return;
      el.classList.add("is-scrolling");
      const prev = idleTimers.get(el);
      if (prev) clearTimeout(prev);
      idleTimers.set(
        el,
        setTimeout(() => {
          el.classList.remove("is-scrolling");
          idleTimers.delete(el);
        }, 610),
      );
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && !e.altKey && !e.shiftKey && !e.repeat && (e.code === "KeyK" || e.key.toLowerCase() === "k")) {
        e.preventDefault();
        setPaletteOpen((v) => !v);
        return;
      }
      if (e.key === "Escape") {
        setStatusPopupOpen(false);
        setFunctionsPopupOpen(false);
        setEmojiPopupOpen(false);
        closeCtxMenu(true);
        setNavOpenMobile(false);
      }
    };
    const onDocClick = (e: MouseEvent) => {
      if (performance.now() < ctxIgnoreClickUntilRef.current) {
        e.preventDefault();
        e.stopImmediatePropagation();
        return;
      }
      const target = e.target as HTMLElement | null;
      if (!target?.closest(".account-status")) setStatusPopupOpen(false);
      if (!target?.closest(".rail-functions")) setFunctionsPopupOpen(false);
      if (!target?.closest(".emoji-anchor")) setEmojiPopupOpen(false);
      if (!target?.closest("#ctx-menu") && !target?.closest(".ctx-row-control")) closeCtxMenu(false);
    };
    const onResize = () => closeCtxMenu(false);
    document.addEventListener("scroll", onScroll, true);
    document.addEventListener("keydown", onKeyDown);
    document.addEventListener("click", onDocClick, true);
    window.addEventListener("resize", onResize);
    const onNativeShare = (ev: Event) => {
      const detail = (ev as CustomEvent<string>).detail;
      if (typeof detail === "string" && detail.trim()) {
        setDraft((prev) => (prev ? `${prev}\n${detail}` : detail));
        draftRef.current?.focus();
      }
    };
    window.addEventListener("hc-native-share-text", onNativeShare);
    return () => {
      document.removeEventListener("scroll", onScroll, true);
      document.removeEventListener("keydown", onKeyDown);
      document.removeEventListener("click", onDocClick, true);
      window.removeEventListener("resize", onResize);
      window.removeEventListener("hc-native-share-text", onNativeShare);
    };
  }, [closeCtxMenu, setDraft]);

  // Derived collections
  const selfMember = useMemo(
    () => members.find((m) => m.user_id === session.userId) || null,
    [members, session.userId],
  );
  const textChannels = useMemo(
    () => channels.filter((c) => !c.kind || c.kind === "text"),
    [channels],
  );
  const voiceChannels = useMemo(
    () => channels.filter((c) => c.kind === "voice"),
    [channels],
  );
  const dmChannels = useMemo(
    () => channels.filter((c) => c.kind === "dm"),
    [channels],
  );
  const activeChannel = useMemo(
    () => channels.find((c) => c.channel_id === activeChannelId) || textChannels[0] || null,
    [channels, activeChannelId, textChannels],
  );
  const isDMChannel = activeChannel?.kind === "dm";
  const dmPeerMember = useMemo(() => {
    if (!isDMChannel || !activeChannel) return null;
    const peerId = (activeChannel.allowed_users || []).find((uid) => uid !== session.userId);
    if (peerId) return members.find((m) => m.user_id === peerId) || null;
    if (activeChannel.dm_peer_key) {
      const other = activeChannel.dm_peer_key.split(":").find((uid) => uid !== session.userId);
      if (other) return members.find((m) => m.user_id === other) || null;
    }
    return null;
  }, [activeChannel, isDMChannel, members, session.userId]);

  const humanPeers = useMemo(
    () => members.filter((m) => m.user_id !== session.userId && !m.is_bot),
    [members, session.userId],
  );

  // Trigger inline image decryption for visible image messages
  useEffect(() => {
    for (const m of messages) {
      if (m.file_blob_id && isImageName(m.file_name) && !inlineImageUrls[m.file_blob_id]) {
        onEnsureInlineImage(m);
      }
    }
  }, [messages, inlineImageUrls, onEnsureInlineImage]);

  const pinnedMessages = useMemo(() => messages.filter((m) => m.pinned), [messages]);
  const activeVoiceChannel = useMemo(
    () => (activeVoiceChannelId ? voiceChannels.find((c) => c.channel_id === activeVoiceChannelId) || null : null),
    [activeVoiceChannelId, voiceChannels],
  );
  const activeVoiceParticipants = activeVoiceChannelId ? voiceRooms[activeVoiceChannelId] || [] : [];
  const callPeerMember = useMemo(
    () => (peerUserId ? members.find((m) => m.user_id === peerUserId) || null : null),
    [members, peerUserId],
  );

  const isCallActive = callStatus === "calling" || callStatus === "connected";
  const isDmCallOnActivePeer =
    isCallActive && !activeVoiceChannelId && isDMChannel && Boolean(dmPeerMember && dmPeerMember.user_id === peerUserId);
  const callMatchesActiveView =
    isCallActive &&
    ((activeVoiceChannelId && activeChannelId === activeVoiceChannelId) || isDmCallOnActivePeer);
  const callInlineActive = isCallActive && callMatchesActiveView && !callDetached;

  // Reset PiP detach/hidden flags ONLY when the call actually ends — never when switching chats!
  useEffect(() => {
    if (!isCallActive) {
      setCallDetached(false);
      setCallPipHidden(false);
    }
  }, [isCallActive]);

  // HC-11: Auto-collapse DM card whenever a DM call starts; restore previous dmCardCollapsed when call ends
  const prevDmCallActiveRef = useRef(false);
  useEffect(() => {
    if (isDmCallOnActivePeer && !prevDmCallActiveRef.current) {
      setCallDmInfoExpanded(false);
    }
    prevDmCallActiveRef.current = isDmCallOnActivePeer;
  }, [isDmCallOnActivePeer]);

  const effectiveDmCollapsed = isDmCallOnActivePeer ? !callDmInfoExpanded : dmCardCollapsed;
  const rightPaneVisibleDesktop = isWideDesktop && uiPrefs.layout === "team" && (isDMChannel ? !effectiveDmCollapsed : !rosterCollapsed);
  const membersToggleExpanded = isWideDesktop && uiPrefs.layout === "team"
    ? rightPaneVisibleDesktop
    : isDMChannel
      ? dmDrawerOpen
      : membersDrawerOpen;

  // Only bounded, existing presentation data; trusted composition, not a public capability.
  const widgetSnapshot = useMemo(() => ({
    lastMessageAt: messages.length > 0 ? messages[messages.length - 1].created_at : 0,
    connected: wsConnected,
    latencyMs: pingMs ?? 0,
    loadHigh: Boolean(serverMetrics?.load_high),
    clientVersion: clientVersion || "",
    serverVersion: serverMetrics?.version || "",
    ramPercent: serverMetrics?.ram_available ? serverMetrics.ram_percent : undefined,
  }), [messages, wsConnected, pingMs, serverMetrics, clientVersion]);

  // HC-15 / ARCH-01: Resolve all module UI contributions purely through registered ClientModuleAdapters
  const moduleContributions = useMemo<ModuleContributions[]>(() => {
    const ctx: ModuleContributionContext = {
      isAdmin: session.role === "admin",
      widgetSnapshot,
      openSettingsTab: openUnifiedSettings,
      openCustomModule: (mod) => setActiveCustomModule(mod),
      notify: showNotice,
    };
    if (resolveModuleContributions) {
      return resolveModuleContributions(ctx);
    }
    // Generic manifest-only fallback for standalone unit tests that mount TemplateWorkspace without useModules
    return modules
      .filter((m) => m.enabled && m.status === "active" && m.manifest.entrypoints.client?.slot !== "widget")
      .map((mod) => {
        const open = () => setActiveCustomModule(mod);
        const icon = mod.manifest.icon || "puzzle";
        const contrib: ModuleContributions = { moduleId: mod.module_id, open };
        if (mod.kind === "server") return contrib;
        if (mod.manifest.permissions?.includes("ui:rail")) {
          contrib.rail = {
            moduleId: mod.module_id,
            icon,
            label: mod.manifest.name,
            viewTitle: mod.manifest.entrypoints.client?.title || mod.manifest.name,
            onOpen: open,
          };
        }
        if (mod.manifest.permissions?.includes("ui:command_palette") || mod.manifest.permissions?.includes("ui:rail")) {
          contrib.spotlight = [
            {
              id: `mod-${mod.module_id}`,
              moduleId: mod.module_id,
              title: mod.manifest.name,
              detail: mod.manifest.description || mod.module_id,
              icon,
              keys: `module plugin ${mod.module_id} ${mod.manifest.name}`,
              onRun: open,
            },
          ];
        }
        return contrib;
      });
  }, [
    modules,
    openUnifiedSettings,
    resolveModuleContributions,
    session.role,
    showNotice,
    widgetSnapshot,
  ]);

  const railContributions = useMemo(
    () => moduleContributions.map((c) => c.rail).filter((r): r is NonNullable<typeof r> => Boolean(r)),
    [moduleContributions],
  );
  const spotlightContributions = useMemo(
    () => moduleContributions.flatMap((c) => c.spotlight || []),
    [moduleContributions],
  );
  const messageActionContributions = useMemo(
    () => moduleContributions.flatMap((c) => c.messageActions || []),
    [moduleContributions],
  );
  const callActionContributions = useMemo(
    () => moduleContributions.flatMap((c) => c.callActions || []),
    [moduleContributions],
  );
  const railFooterWidgets = useMemo(
    () => moduleContributions.flatMap((c) => c.widgets || []).filter(w => w.slot === "rail-footer"),
    [moduleContributions],
  );
  const declarativeWidgets = useMemo(
    () => moduleContributions.flatMap(c => c.declarativeWidget ? [c.declarativeWidget] : []),
    [moduleContributions],
  );
  const contribByModuleId = useMemo(() => {
    const map = new Map<string, ModuleContributions>();
    for (const c of moduleContributions) {
      const id = c.moduleId || c.rail?.moduleId;
      if (id) map.set(id, c);
    }
    return map;
  }, [moduleContributions]);

  // An explicit widget slot defaults to the footer; existing explicit pins
  // still use the existing rail path without duplicating a desktop button.
  const defaultPinnedIds = useMemo(() =>
    railContributions.filter(r => !declarativeWidgets.some(w => w.descriptor.moduleId === r.moduleId))
      .map(r => r.moduleId),
    [railContributions, declarativeWidgets],
  );
  const effectivePinnedIds = pinnedModules ?? defaultPinnedIds;

  const openModuleByState = useCallback(
    (mod: ModuleState) => {
      if (!mod.enabled || !isModuleEnabled(mod.module_id)) {
        showNotice(`Модуль «${mod.manifest.name}» отключён`);
        return;
      }
      const contrib = contribByModuleId.get(mod.module_id);
      if (!contrib?.open) {
        showNotice(`Интерфейс модуля «${mod.manifest.name}» недоступен`);
        return;
      }
      setPluginsOpen(false);
      contrib.open();
    },
    [contribByModuleId, isModuleEnabled, showNotice],
  );

  const togglePinModule = useCallback(
    (moduleId: string) => {
      setPinnedModules((prev) => {
        const base = prev ?? defaultPinnedIds;
        return base.includes(moduleId) ? base.filter((id) => id !== moduleId) : [...base, moduleId];
      });
    },
    [defaultPinnedIds],
  );

  // Sidebar search filter
  const qLower = sidebarQuery.trim().toLocaleLowerCase("ru");
  const filteredTextChannels = textChannels.filter((c) => !qLower || c.name.toLocaleLowerCase("ru").includes(qLower));
  const filteredVoiceChannels = voiceChannels.filter((c) => !qLower || c.name.toLocaleLowerCase("ru").includes(qLower));
  const filteredHumanPeers = humanPeers.filter(
    (m) => !qLower || memberDisplayName(m).toLocaleLowerCase("ru").includes(qLower),
  );

  // Command Palette entries (HC-14 / A3: excludes Tamagotchi, Shared Media Player, and standalone Soundpad)
  const paletteCommands = useMemo<PaletteCommand[]>(() => {
    const list: PaletteCommand[] = [
      {
        id: "act-search",
        group: "Быстрые действия",
        title: "Поиск по переписке",
        detail: "Найти сообщение в открытом канале",
        icon: "search",
        keys: "поиск сообщения search find",
        run: () => setSearchOpen(true),
      },
      {
        id: "act-settings",
        group: "Быстрые действия",
        title: "Открыть настройки",
        detail: "Интерфейс, сообщения, уведомления и E2EE",
        icon: "tune",
        keys: "settings настройки",
        run: () => openUnifiedSettings("appearance"),
      },
      {
        id: "act-profile",
        group: "Быстрые действия",
        title: "Мой профиль",
        detail: "Аватар, имя, статус и безопасность",
        icon: "people",
        keys: "profile account профиль",
        run: () => setProfileOpen(true),
      },
      {
        id: "act-files",
        group: "Быстрые действия",
        title: "Менеджер файлов",
        detail: "Просмотреть и скачать вложения E2EE",
        icon: "folder",
        keys: "files файлы вложения загрузки",
        run: () => openUnifiedFiles(null, null),
      },
      {
        id: "act-plugins",
        group: "Быстрые действия",
        title: "Каталог плагинов",
        detail: "Встроенные и сторонние модули",
        icon: "puzzle",
        keys: "plugins modules плагины модули каталог",
        run: () => setPluginsOpen(true),
      },
      {
        id: "act-gif",
        group: "Быстрые действия",
        title: "Выбрать GIF",
        detail: "Отправить GIF в текущую переписку",
        icon: "studio-photo",
        keys: "gif гиф",
        run: () => setGifOpen(true),
      },
      {
        id: "act-quiet",
        group: "Быстрые действия",
        title: resolvedQuiet ? "Выключить тихую отправку" : "Включить тихую отправку",
        detail: "Отправка без уведомления в открытом чате",
        icon: "bell",
        keys: "silent mute тихо бесшумно",
        run: () => {
          const nextQ = !resolvedQuiet;
          setComposerState((prev) => setChannelQuiet(prev, activeChannelId, nextQ));
          setSilentSend(nextQ);
        },
      },
      {
        id: "act-invite",
        group: "Быстрые действия",
        title: "Пригласить участника",
        detail: "Создать одноразовый код приглашения",
        icon: "people",
        keys: "invite пригласить код",
        run: () => setInviteOpen(true),
      },
      {
        id: "act-shortcuts",
        group: "Быстрые действия",
        title: "Горячие клавиши",
        detail: "Список клавиатурных сочетаний",
        icon: "tune",
        keys: "shortcuts keys горячие клавиши",
        run: () => setShortcutsOpen(true),
      },
    ];
    for (const sc of spotlightContributions) {
      list.push({
        id: sc.id,
        group: "Плагины",
        title: sc.title,
        detail: sc.detail,
        icon: sc.icon,
        keys: sc.keys,
        run: sc.onRun,
      });
    }
    for (const ch of textChannels) {
      list.push({
        id: `ch-${ch.channel_id}`,
        group: "Текстовые каналы",
        title: `# ${ch.name}`,
        detail: "Перейти в текстовый канал",
        icon: "hash",
        keys: `channel канал ${ch.name}`,
        run: () => onSelectChannel(ch.channel_id),
      });
    }
    for (const vc of voiceChannels) {
      const cnt = (voiceRooms[vc.channel_id] || []).length;
      list.push({
        id: `vc-${vc.channel_id}`,
        group: "Голосовые каналы",
        title: vc.name,
        detail: cnt > 0 ? `В комнате сейчас: ${cnt}` : "Войти в голосовой канал (SFU)",
        icon: "phone",
        keys: `voice голос звонок ${vc.name}`,
        run: () => {
          onJoinVoiceChannel(vc.channel_id);
          onSelectChannel(vc.channel_id);
          setCallDetached(false);
        },
      });
    }
    for (const peer of humanPeers) {
      list.push({
        id: `dm-${peer.user_id}`,
        group: "Личные сообщения",
        title: memberDisplayName(peer),
        detail: "Открыть защищённую личную переписку",
        icon: "people",
        keys: `dm лс ${peer.username} ${peer.display_name || ""}`,
        run: () => void onOpenOrCreateDM(peer.user_id),
      });
    }
    return list;
  }, [
    activeChannelId,
    humanPeers,
    onJoinVoiceChannel,
    onOpenOrCreateDM,
    onSelectChannel,
    openUnifiedFiles,
    openUnifiedSettings,
    resolvedQuiet,
    setSilentSend,
    spotlightContributions,
    textChannels,
    voiceChannels,
    voiceRooms,
  ]);

  // HC-18: Short-message send-flight animation (respecting prefers-reduced-motion)
  const triggerSendFlight = useCallback(
    (text: string) => {
      if (typeof window === "undefined") return;
      if (!uiPrefs.smoothScroll || window.matchMedia("(prefers-reduced-motion: reduce)").matches) return;
      if (text.length > 140 || text.includes("\n") && text.split("\n").length > 2) return;
      const inputEl = draftRef.current;
      const feedEl = feedRef.current;
      if (!inputEl || !feedEl) return;
      const from = inputEl.getBoundingClientRect();
      const feedRect = feedEl.getBoundingClientRect();
      if (from.width < 10 || feedRect.height < 40) return;

      const ghost = document.createElement("div");
      ghost.className = "send-flight-text";
      ghost.textContent = text;
      const cs = getComputedStyle(inputEl);
      ghost.style.font = cs.font;
      ghost.style.color = "#f0f0f0";
      ghost.style.left = `${from.left}px`;
      ghost.style.top = `${from.top + 6}px`;
      ghost.style.maxWidth = `${Math.min(from.width, 520)}px`;
      document.body.appendChild(ghost);

      const targetX = Math.max(feedRect.left + 54, feedRect.left + 20);
      const targetY = Math.max(feedRect.top + 48, feedRect.bottom - 38);
      const dx = targetX - from.left;
      const dy = targetY - (from.top + 6);
      if (typeof ghost.animate === "function") {
        const anim = ghost.animate(
          [
            { transform: "translate(0px, 0px) scale(1)", opacity: 0.96 },
            { transform: `translate(${dx}px, ${dy}px) scale(0.98)`, opacity: 0 },
          ],
          { duration: 195, easing: "cubic-bezier(.22,.74,.28,1)" },
        );
        anim.onfinish = () => ghost.remove();
        anim.oncancel = () => ghost.remove();
      } else {
        ghost.remove();
      }
    },
    [feedRef, uiPrefs.smoothScroll],
  );

  const applySlashCommand = useCallback(
    (cmd: string) => {
      setSlashDismissed(false);
      if (SLASH_COMMANDS_WITH_ARGS.has(cmd)) {
        setDraft(`${cmd} `);
        setTimeout(() => draftRef.current?.focus(), 0);
      } else {
        setDraft(cmd);
        setTimeout(() => draftRef.current?.focus(), 0);
      }
    },
    [setDraft],
  );

  const handleSubmitComposer = async (e?: React.FormEvent) => {
    e?.preventDefault();
    const text = draft.trim();
    const queued = pendingFilesRef.current;
    if (!text && queued.length === 0) return;
    setSlashDismissed(false);
    if (draftRef.current) draftRef.current.style.height = "auto";
    if (editingMsg) {
      if (!text) return;
      const target = editingMsg;
      const restore = preEditDraftRef.current;
      preEditDraftRef.current = null;
      setEditingMsg(null);
      setDraft(restore && restore.channelId === activeChannelId ? restore.text : "");
      await onSaveEditMessage(target, text);
      return;
    }
    if (queued.length > 0) {
      let captionUsed = false;
      for (const item of queued) {
        const caption = !captionUsed ? text : "";
        const res = await onUploadFile(item.file, caption);
        if (res === false) {
          // Stop on first failed upload so user keeps remaining files and unsent caption.
          return;
        }
        removePendingFile(item.id);
        if (!captionUsed) {
          captionUsed = true;
          if (text) setDraft("");
        }
      }
      return;
    }
    triggerSendFlight(text);
    setDraft("");
    await onSendMessage(text);
  };

  const pendingJumpMsgRef = useRef<string | null>(null);

  const jumpToMessage = useCallback(
    (msg: ChatMessage) => {
      if (msg.channel_id && msg.channel_id !== activeChannelId) {
        pendingJumpMsgRef.current = msg.message_id;
        onSelectChannel(msg.channel_id);
        return;
      }
      const el = msgDomMapRef.current.get(msg.message_id);
      if (el) {
        const reducedMotion =
          typeof window !== "undefined" && Boolean(window.matchMedia?.("(prefers-reduced-motion: reduce)")?.matches);
        el.scrollIntoView({
          block: "center",
          behavior: uiPrefs.smoothScroll && !reducedMotion ? "smooth" : ("instant" as ScrollBehavior),
        });
        setHighlightedMsgId(msg.message_id);
        setTimeout(() => setHighlightedMsgId((cur) => (cur === msg.message_id ? null : cur)), 2000);
      } else {
        pendingJumpMsgRef.current = msg.message_id;
      }
    },
    [activeChannelId, onSelectChannel, uiPrefs.smoothScroll],
  );

  useEffect(() => {
    const targetId = pendingJumpMsgRef.current;
    if (!targetId) return;
    const el = msgDomMapRef.current.get(targetId);
    if (!el) return;
    pendingJumpMsgRef.current = null;
    requestAnimationFrame(() => {
      el.scrollIntoView({ block: "center", behavior: "instant" as ScrollBehavior });
      setHighlightedMsgId(targetId);
      setTimeout(() => setHighlightedMsgId((cur) => (cur === targetId ? null : cur)), 2000);
    });
  }, [activeChannelId, messages]);

  const handleSideToggle = () => {
    if (typeof window !== "undefined" && window.matchMedia("(max-width:760px)").matches) {
      setNavOpenMobile((v) => !v);
    } else {
      setNavClosed((v) => !v);
    }
  };

  const handleMembersToggle = () => {
    if (isDMChannel) {
      if (uiPrefs.layout === "team" && isWideDesktop) {
        if (isDmCallOnActivePeer) setCallDmInfoExpanded((v) => !v);
        else setDmCardCollapsed((v) => !v);
      } else {
        setDmDrawerOpen((v) => !v);
      }
    } else {
      if (uiPrefs.layout === "team" && isWideDesktop) setRosterCollapsed((v) => !v);
      else setMembersDrawerOpen((v) => !v);
    }
  };

  const maxPeerReadSeq = useMemo(() => {
    const vals = Object.entries(readUpToByPeer)
      .filter(([uid]) => uid !== session.userId)
      .map(([, seq]) => seq);
    return vals.length ? Math.max(...vals) : 0;
  }, [readUpToByPeer, session.userId]);

  const rosterFiltered = useMemo(() => {
    const q = rosterQuery.trim().toLocaleLowerCase("ru");
    return members.filter(
      (m) =>
        !q ||
        memberDisplayName(m).toLocaleLowerCase("ru").includes(q) ||
        m.username.toLocaleLowerCase("ru").includes(q),
    );
  }, [members, rosterQuery]);

  const dmSharedFiles = useMemo(
    () => messages.filter((m) => Boolean(m.file_blob_id && m.file_name)).slice(-12).reverse(),
    [messages],
  );

  const openCtxForTarget = useCallback((target: CtxMenuTarget) => {
    setCtxMenuCoords(null);
    setCtxMenuState(target);
  }, []);

  // Touch long-press helper for messages, channels, DMs, and voice rooms (HC-09)
  const makeTouchLongPressHandlers = useCallback(
    (buildTarget: (x: number, y: number, el: HTMLElement) => CtxMenuTarget) => ({
      onPointerDown: (e: React.PointerEvent<HTMLElement>) => {
        if (e.pointerType !== "touch") return;
        const t = e.target as HTMLElement;
        if (t.closest(".ctx-row-control")) return;
        const host = e.currentTarget;
        const x = e.clientX;
        const y = e.clientY;
        if (ctxLongPressRef.current) clearTimeout(ctxLongPressRef.current.timer);
        ctxLongPressRef.current = {
          id: e.pointerId,
          x,
          y,
          timer: setTimeout(() => {
            ctxIgnoreClickUntilRef.current = performance.now() + 850;
            ctxLongPressRef.current = null;
            openCtxForTarget(buildTarget(x, y, host));
          }, 520),
        };
      },
      onPointerMove: (e: React.PointerEvent<HTMLElement>) => {
        const cur = ctxLongPressRef.current;
        if (cur && cur.id === e.pointerId && Math.hypot(e.clientX - cur.x, e.clientY - cur.y) > 10) {
          clearTimeout(cur.timer);
          ctxLongPressRef.current = null;
        }
      },
      onPointerUp: () => {
        if (ctxLongPressRef.current) {
          clearTimeout(ctxLongPressRef.current.timer);
          ctxLongPressRef.current = null;
        }
      },
      onPointerCancel: () => {
        if (ctxLongPressRef.current) {
          clearTimeout(ctxLongPressRef.current.timer);
          ctxLongPressRef.current = null;
        }
      },
    }),
    [openCtxForTarget],
  );

  const renderRosterContent = () => (
    <section className="nav-group" id="members">
      <div className="roster-head">
        <div className="roster-title-row">
          <h2 id="roster-title">УЧАСТНИКИ ({members.length})</h2>
          <button
            type="button"
            className="icon roster-hide"
            title="Скрыть панель участников"
            aria-label="Скрыть панель участников"
            onClick={() => setRosterCollapsed(true)}
          >
            <TIcon id="pane" />
          </button>
        </div>
        <input
          type="search"
          placeholder="Найти участника"
          aria-label="Найти участника"
          value={rosterQuery}
          onChange={(e) => setRosterQuery(e.target.value)}
        />
      </div>
      <div className="roster-list">
        {[true, false].map((isOnline) => {
          const group = rosterFiltered.filter((m) => Boolean(m.online) === isOnline);
          if (group.length === 0) return null;
          return (
            <React.Fragment key={String(isOnline)}>
              <h3>{isOnline ? "В сети" : "Не в сети"} · {group.length}</h3>
              {group.map((m) => {
                const isSelf = m.user_id === session.userId;
                return (
                  <div key={m.user_id} style={{ display: "flex", alignItems: "center", gap: "2px" }}>
                    <button
                      type="button"
                      className={`nav-item roster-member${isOnline ? "" : " offline"}`}
                      onClick={() => {
                        setMembersDrawerOpen(false);
                        if (isSelf) setProfileOpen(true);
                        else if (!m.is_bot) void onOpenOrCreateDM(m.user_id);
                      }}
                    >
                      <TemplateAvatar member={m} className="member-avatar" showStatus />
                      <span>
                        {memberDisplayName(m)}
                        {isSelf ? " (Вы)" : ""}
                      </span>
                      {m.is_bot && <b className="bot-label">BOT</b>}
                    </button>
                    {!isSelf && !m.is_bot && (
                      <button
                        type="button"
                        className="icon"
                        style={{ width: "26px", height: "26px", flex: "none" }}
                        title={`Позвонить P2P: ${memberDisplayName(m)}`}
                        aria-label={`Позвонить P2P: ${memberDisplayName(m)}`}
                        onClick={() => {
                          setMembersDrawerOpen(false);
                          onStartP2PCall(m.user_id, false);
                        }}
                      >
                        <TIcon id="phone" />
                      </button>
                    )}
                  </div>
                );
              })}
            </React.Fragment>
          );
        })}
        {rosterFiltered.length === 0 && <span className="nav-item">Никого не найдено</span>}
      </div>
    </section>
  );

  // HC-05: Exact v14 DM card structure (.dm-card-head, .dm-call-actions, sections, files, pins, mute)
  const renderDmCardContent = () => {
    if (!dmPeerMember) return null;
    const dmKey = activeChannel?.channel_id || `dm:${dmPeerMember.user_id}`;
    const dmIsMuted = mutedChannels.has(dmKey);
    const peerName = memberDisplayName(dmPeerMember);
    const peerPresence = resolveMemberPresenceStatus(dmPeerMember);
    return (
      <section className="dm-card" aria-label="О собеседнике">
        <div className="dm-card-head">
          <TemplateAvatar member={dmPeerMember} className="dm-avatar" showStatus />
          <div>
            <strong title={peerName}>{peerName}</strong>
            <small>
              <i className={`dm-dot ${peerPresence}`} aria-hidden="true" />
              {describeMemberPresenceStatus(peerPresence)}
            </small>
          </div>
        </div>

        <div className="dm-call-actions">
          <button
            type="button"
            onClick={() => {
              setDmDrawerOpen(false);
              setCallDetached(false);
              onStartP2PCall(dmPeerMember.user_id, false);
            }}
          >
            <TIcon id="phone" />
            <span>Позвонить</span>
          </button>
          <button
            type="button"
            onClick={() => {
              setDmDrawerOpen(false);
              setCallDetached(false);
              onStartP2PCall(dmPeerMember.user_id, true);
            }}
          >
            <TIcon id="video" />
            <span>Видео</span>
          </button>
        </div>

        <section className="dm-section">
          <h3>О пользователе</h3>
          <span className="dm-about">@{dmPeerMember.username}</span>
          {dmPeerMember.status_text && <span className="dm-about">{dmPeerMember.status_text}</span>}
          <span className="dm-about">
            {dmPeerMember.bio || "Участник приватного рабочего пространства HyperCord."}
          </span>
        </section>

        <section className="dm-section">
          <h3>Общие файлы · {dmSharedFiles.length}</h3>
          {dmSharedFiles.length === 0 ? (
            <span className="dm-empty">Пока нет вложений</span>
          ) : (
            <>
              {dmSharedFiles.slice(0, 3).map((f) => (
                <button
                  key={f.message_id}
                  type="button"
                  className="dm-item"
                  onClick={() => {
                    setDmDrawerOpen(false);
                    openUnifiedFiles(activeChannelId, f.message_id);
                  }}
                >
                  <TIcon id={isImageName(f.file_name) ? "studio-photo" : "file"} />
                  <span>{f.file_name}</span>
                  <small>{formatBytes(f.file_size)}</small>
                </button>
              ))}
              <button
                type="button"
                className="dm-item"
                onClick={() => {
                  setDmDrawerOpen(false);
                  openUnifiedFiles(activeChannelId, null);
                }}
              >
                <TIcon id="folder" />
                <span>Все файлы</span>
              </button>
            </>
          )}
        </section>

        {pinnedMessages.length > 0 && (
          <section className="dm-section">
            <h3>Закреплённое</h3>
            {pinnedMessages.slice(0, 2).map((pm) => {
              const preview = formatMessagePreview(pm, members);
              return (
                <button
                  key={pm.message_id}
                  type="button"
                  className="dm-item"
                  title={preview}
                  onClick={() => {
                    setDmDrawerOpen(false);
                    jumpToMessage(pm);
                  }}
                >
                  <TIcon id="pin" />
                  <span>{preview}</span>
                </button>
              );
            })}
          </section>
        )}

        <div className="dm-utilities">
          <button
            type="button"
            className="dm-utility"
            onClick={() => {
              toggleMuteChannel(dmKey);
              showNotice(dmIsMuted ? "Уведомления чата включены" : "Уведомления чата отключены");
            }}
          >
            <TIcon id="bell" />
            <span>{dmIsMuted ? "Включить уведомления" : "Выключить уведомления"}</span>
          </button>
        </div>

        <p className="dm-foot">Личный зашифрованный чат E2EE</p>
      </section>
    );
  };

  const activeBanner =
    noticeText ||
    voiceNotice ||
    callError ||
    (showReconnectingBanner ? "Переподключение к серверу HyperCord…" : null);

  const peerTitle = isDMChannel
    ? memberDisplayName(dmPeerMember, "Личные сообщения")
    : activeChannel?.name || "общий";

  const shellClass = [
    "shell",
    navClosed ? "nav-closed" : "",
    navOpenMobile ? "nav-open" : "",
    !isDMChannel && rosterCollapsed ? "roster-collapsed" : "",
    isDMChannel && effectiveDmCollapsed ? "dm-panel-collapsed" : "",
  ]
    .filter(Boolean)
    .join(" ");

  return (
    <>
      <TemplateSvgDefs />
      <div
        ref={shellRef}
        className={shellClass}
        data-call-inline={String(callInlineActive)}
        data-direct={String(Boolean(isDMChannel))}
        onDragOver={(e) => {
          if (isExternalFileDrag(e, internalDragRef.current)) {
            e.preventDefault();
            setDragOverExternal(true);
          }
        }}
        onDragLeave={(e) => {
          if (e.currentTarget === e.target) setDragOverExternal(false);
        }}
        onDrop={(e) => {
          setDragOverExternal(false);
          if (!isExternalFileDrag(e, internalDragRef.current)) return;
          e.preventDefault();
          const files = e.dataTransfer?.files ? Array.from(e.dataTransfer.files) : [];
          if (files.length > 0) {
            stagePendingFiles(files);
          }
        }}
      >
        {/* LEFT ICON RAIL */}
        <nav className="rail" aria-label="Разделы HyperCord">
          <button
            type="button"
            className={`icon${activeChannelId === "general" ? " active" : ""}`}
            aria-label="Главная"
            title="Главная (#общий)"
            onClick={() => onSelectChannel("general")}
          >
            <TIcon id="home" />
            {Object.values(unreadByChannel).some((n) => n > 0) && <i className="dot" />}
          </button>

          <button
            type="button"
            className="icon"
            aria-label="Файлы"
            title="Менеджер файлов (E2EE)"
            onClick={() => openUnifiedFiles(null, null)}
          >
            <TIcon id="folder" />
          </button>

          <div className="rail-functions">
            <button
              id="functions-toggle"
              type="button"
              className="icon"
              aria-label="Функции"
              aria-controls="functions-popup"
              aria-expanded={functionsPopupOpen}
              onClick={() => setFunctionsPopupOpen((v) => !v)}
            >
              <TIcon id="dots" />
            </button>
            {/* HC-14 / A3: Exact 4 v14 Functions entries */}
            <div id="functions-popup" className="mock-popup" aria-label="Функции" hidden={!functionsPopupOpen}>
              <button
                type="button"
                className="nav-item"
                data-open-palette=""
                onClick={() => {
                  setFunctionsPopupOpen(false);
                  setPaletteOpen(true);
                }}
              >
                <TIcon id="search" />
                <span>Команды</span>
                <kbd className="palette-menu-hint">Ctrl K</kbd>
              </button>
              <button
                type="button"
                className="nav-item"
                onClick={() => {
                  setFunctionsPopupOpen(false);
                  setPaletteOpen(true);
                }}
              >
                <TIcon id="hash" />
                <span>Быстрый переход</span>
              </button>
              <button
                type="button"
                className="nav-item"
                onClick={() => {
                  setFunctionsPopupOpen(false);
                  setInviteOpen(true);
                }}
              >
                <TIcon id="people" />
                <span>Пригласить участника</span>
              </button>
              <button
                type="button"
                className="nav-item"
                onClick={() => {
                  setFunctionsPopupOpen(false);
                  setShortcutsOpen(true);
                }}
              >
                <TIcon id="tune" />
                <span>Горячие клавиши</span>
              </button>
            </div>
          </div>

          <hr />

          <button
            type="button"
            className="icon"
            aria-label="Плагины и модули"
            title="Каталог плагинов"
            onClick={() => setPluginsOpen(true)}
          >
            <TIcon id="puzzle" />
          </button>

          <div id="pinned-plugins" aria-label="Закреплённые модули" hidden={effectivePinnedIds.length === 0}>
            {effectivePinnedIds.map((modId) => {
              const rail = railContributions.find((r) => r.moduleId === modId);
              if (!rail) return null;
              return (
                <div key={modId} className="pinned-row" data-plugin={modId}>
                  <button
                    type="button"
                    className="icon pinned-icon"
                    title={rail.label}
                    aria-label={`Открыть модуль: ${rail.label}`}
                    onClick={rail.onOpen}
                  >
                    <TIcon id={rail.icon} />
                  </button>
                  <button
                    type="button"
                    className="icon unpin"
                    title="Открепить"
                    aria-label={`Открепить ${rail.label}`}
                    onClick={() => togglePinModule(modId)}
                  >
                    <TIcon id="pin" />
                  </button>
                </div>
              );
            })}
          </div>

          <div className="rail-footer">
            {declarativeWidgets.filter(w => !effectivePinnedIds.includes(w.descriptor.moduleId)).map(w => (
              <button
                key={w.descriptor.moduleId}
                type="button"
                className="icon"
                data-declarative-widget={w.descriptor.moduleId}
                aria-label={`Открыть модуль: ${w.descriptor.label}`}
                title={`Модуль: ${w.descriptor.label}`}
                onClick={w.onOpen}
              >
                <TIcon id={w.descriptor.icon} />
              </button>
            ))}
            {railFooterWidgets.map((widget) => (
              <React.Fragment key={`${widget.moduleId}:${widget.id}`}>
                {widget.render(widget.onOpen)}
              </React.Fragment>
            ))}
            <button
              type="button"
              className="icon"
              data-open-settings=""
              aria-label="Настройки"
              title="Настройки"
              onClick={() => openUnifiedSettings("appearance")}
            >
              <TIcon id="tune" />
            </button>
            <button
              type="button"
              className="account-avatar"
              aria-label="Мой профиль"
              title="Мой профиль"
              onClick={() => setProfileOpen(true)}
            >
              <TemplateAvatar member={selfMember} name={session.username} className="member-avatar" />
            </button>
          </div>
        </nav>

        {/* NAVIGATION SIDEBAR */}
        <aside id="sidebar" className="sidebar" aria-label="Навигация">
          <div className="brand">
            <div className="account-status">
              <button
                type="button"
                className="status-button"
                id="status-toggle"
                data-value={wsConnected ? myPresenceStatus : "invisible"}
                aria-label="Изменить статус"
                aria-controls="status-popup"
                aria-expanded={statusPopupOpen}
                onClick={() => setStatusPopupOpen((v) => !v)}
              >
                <i className="account-dot" aria-hidden="true" />
              </button>
              <div id="status-popup" className="mock-popup" aria-label="Статус" hidden={!statusPopupOpen}>
                {(
                  [
                    ["online", "В сети"],
                    ["dnd", "Не беспокоить"],
                    ["idle", "Отошёл"],
                  ] as const
                ).map(([st, label]) => (
                  <button
                    key={st}
                    type="button"
                    className="nav-item"
                    data-status={st === "idle" ? "away" : st}
                    aria-pressed={myPresenceStatus === st}
                    onClick={() => {
                      onChangePresenceStatus(st);
                      setStatusPopupOpen(false);
                    }}
                  >
                    <i className={`status-dot ${st === "idle" ? "away" : st}`} />
                    <span>{label}</span>
                  </button>
                ))}
              </div>
            </div>

            <button
              className="brand-name"
              type="button"
              id="brand-name"
              onClick={() => setProfileOpen(true)}
            >
              {memberDisplayName(selfMember, session.username)}
            </button>

            <button
              className="icon mobile-plugins"
              type="button"
              aria-label="Файлы"
              onClick={() => {
                setNavOpenMobile(false);
                openUnifiedFiles(null, null);
              }}
            >
              <TIcon id="folder" />
            </button>
            <button
              className="icon mobile-plugins"
              type="button"
              aria-label="Плагины"
              onClick={() => {
                setNavOpenMobile(false);
                setPluginsOpen(true);
              }}
            >
              <TIcon id="puzzle" />
            </button>
            <button
              type="button"
              className="icon"
              id="search-toggle"
              aria-label="Поиск по списку"
              aria-expanded={showSidebarFilter}
              onClick={() => {
                setShowSidebarFilter((v) => {
                  if (v) setSidebarQuery("");
                  return !v;
                });
              }}
            >
              <TIcon id="search" />
            </button>
            <button type="button" className="icon" aria-label="Свернуть меню" onClick={handleSideToggle}>
              <TIcon id="pane" />
            </button>
          </div>

          <div className="sidebar-actions">
            <input
              className="search"
              id="filter"
              type="search"
              placeholder="Поиск…"
              aria-label="Найти чат"
              hidden={!showSidebarFilter}
              value={sidebarQuery}
              onChange={(e) => setSidebarQuery(e.target.value)}
            />
          </div>

          <nav className="nav-scroll" aria-label="Каналы и участники">
            {/* TEXT CHANNELS */}
            <section className="nav-group" id="channels">
              <h2 style={{ display: "flex", alignItems: "center", justifyContent: "space-between" }}>
                <span>ТЕКСТОВЫЕ КАНАЛЫ</span>
                {(session.role === "admin" || selfMember?.permissions?.can_create_channels) && (
                  <button
                    type="button"
                    className="icon"
                    style={{ width: "20px", height: "20px" }}
                    title="Создать текстовый канал"
                    aria-label="Создать текстовый канал"
                    onClick={() => setCreateChannelMode("text")}
                  >
                    <TIcon id="plus" />
                  </button>
                )}
              </h2>
              {filteredTextChannels.map((ch) => {
                const unread = unreadByChannel[ch.channel_id] || 0;
                const touchHandlers = makeTouchLongPressHandlers((x, y, el) => ({
                  kind: "channel",
                  channel: ch,
                  x,
                  y,
                  trigger: el,
                }));
                return (
                  <button
                    key={ch.channel_id}
                    type="button"
                    data-view={ch.channel_id}
                    className={`nav-item${unread > 0 ? " marked" : ""}`}
                    aria-current={activeChannelId === ch.channel_id ? "true" : undefined}
                    onClick={() => {
                      onSelectChannel(ch.channel_id);
                      setNavOpenMobile(false);
                    }}
                    onContextMenu={(e) => {
                      e.preventDefault();
                      openCtxForTarget({ kind: "channel", channel: ch, x: e.clientX, y: e.clientY, trigger: e.currentTarget });
                    }}
                    onKeyDown={(e) => {
                      if (e.key === "ContextMenu" || (e.key === "F10" && e.shiftKey)) {
                        e.preventDefault();
                        const r = e.currentTarget.getBoundingClientRect();
                        openCtxForTarget({ kind: "channel", channel: ch, x: r.left + 16, y: r.top + 18, trigger: e.currentTarget });
                      }
                    }}
                    {...touchHandlers}
                  >
                    <TIcon id="hash" />
                    <span>{ch.name}</span>
                  </button>
                );
              })}
            </section>

            {/* VOICE CHANNELS (DISCORD-STYLE MULTI-USER GO-SFU DIRECTLY UNDER TEXT CHANNELS) */}
            <section className="nav-group voice-channels" id="voice-channels" aria-labelledby="voice-heading">
              <h2 id="voice-heading" style={{ display: "flex", alignItems: "center", justifyContent: "space-between" }}>
                <span>ГОЛОСОВЫЕ КАНАЛЫ</span>
                {(session.role === "admin" || selfMember?.permissions?.can_create_channels) && (
                  <button
                    type="button"
                    className="icon"
                    style={{ width: "20px", height: "20px" }}
                    title="Создать голосовой канал"
                    aria-label="Создать голосовой канал"
                    onClick={() => setCreateChannelMode("voice")}
                  >
                    <TIcon id="plus" />
                  </button>
                )}
              </h2>
              <div id="voice-rooms">
                {filteredVoiceChannels.map((room) => {
                  const participants = voiceRooms[room.channel_id] || [];
                  const isJoined = activeVoiceChannelId === room.channel_id;
                  const isExpanded = Boolean(expandedVoiceIds[room.channel_id]);
                  const touchHandlers = makeTouchLongPressHandlers((x, y, el) => ({
                    kind: "voice",
                    room,
                    x,
                    y,
                    trigger: el,
                  }));
                  return (
                    <div key={room.channel_id} className="voice-room" data-voice-room={room.name}>
                      <div className="voice-room-head">
                        <button
                          type="button"
                          className="nav-item"
                          data-voice-join={room.channel_id}
                          data-joined={String(isJoined)}
                          aria-current={isJoined ? "true" : undefined}
                          title={isJoined ? "Открыть голосовую комнату" : `Войти в ${room.name}`}
                          onClick={() => {
                            setNavOpenMobile(false);
                            setCallDetached(false);
                            onSelectChannel(room.channel_id);
                            if (!isJoined) {
                              setExpandedVoiceIds((prev) => ({ ...prev, [room.channel_id]: true }));
                              onJoinVoiceChannel(room.channel_id);
                            }
                          }}
                          onContextMenu={(e) => {
                            e.preventDefault();
                            openCtxForTarget({ kind: "voice", room, x: e.clientX, y: e.clientY, trigger: e.currentTarget });
                          }}
                          onKeyDown={(e) => {
                            if (e.key === "ContextMenu" || (e.key === "F10" && e.shiftKey)) {
                              e.preventDefault();
                              const r = e.currentTarget.getBoundingClientRect();
                              openCtxForTarget({ kind: "voice", room, x: r.left + 16, y: r.top + 18, trigger: e.currentTarget });
                            }
                          }}
                          {...touchHandlers}
                        >
                          <TIcon id="phone" />
                          <span>{room.name}</span>
                          {isJoined && <span className="voice-joined-dot" />}
                        </button>
                        <button
                          type="button"
                          className="icon voice-expand"
                          aria-expanded={isExpanded}
                          aria-label={`${isExpanded ? "Свернуть" : "Раскрыть"} список: ${room.name}`}
                          onClick={(e) => {
                            e.stopPropagation();
                            setExpandedVoiceIds((prev) => ({
                              ...prev,
                              [room.channel_id]: !prev[room.channel_id],
                            }));
                          }}
                        >
                          <svg aria-hidden="true" viewBox="0 0 24 24">
                            <path d="m6 9 6 6 6-6" />
                          </svg>
                        </button>
                      </div>

                      {!isExpanded && participants.length > 0 && (
                        <div className="voice-stack" role="group" aria-label={`В комнате: ${participants.length}`}>
                          {participants.slice(0, 5).map((p) => {
                            const mem = members.find((m) => m.user_id === p.user_id);
                            return (
                              <TemplateAvatar
                                key={p.device_id}
                                member={mem}
                                className="voice-avatar"
                                title={memberDisplayName(mem, p.user_id.slice(0, 8))}
                                speaking={p.speaking}
                              />
                            );
                          })}
                          {participants.length > 5 && (
                            <button
                              type="button"
                              className="voice-more"
                              onClick={() => setVoiceDialogRoom(room)}
                            >
                              +{participants.length - 5}
                            </button>
                          )}
                        </div>
                      )}

                      <div className="voice-detail-list" hidden={!isExpanded} role="list">
                        {participants.length === 0 ? (
                          <div className="voice-detail-empty" role="listitem">
                            Сейчас никого нет
                          </div>
                        ) : (
                          participants.map((p) => {
                            const mem = members.find((m) => m.user_id === p.user_id);
                            return (
                              <div key={p.device_id} className="voice-detail-item" role="listitem">
                                <TemplateAvatar member={mem} className="voice-avatar" speaking={p.speaking} />
                                <span>
                                  {memberDisplayName(mem, p.user_id.slice(0, 8))}
                                  {p.user_id === session.userId ? " (Вы)" : ""}
                                </span>
                                <span style={{ marginLeft: "auto", fontSize: "10px", opacity: 0.72, display: "flex", gap: "3px" }}>
                                  {p.muted && <span title="Микрофон выключен">🔇</span>}
                                  {p.deafened && <span title="Звук выключен">🔕</span>}
                                  {p.screen_on && <span title="Демонстрация экрана">🖥️</span>}
                                </span>
                              </div>
                            );
                          })
                        )}
                      </div>
                    </div>
                  );
                })}
              </div>
            </section>

            {/* DIRECT MESSAGES (UNDER VOICE CHANNELS) */}
            <section className="nav-group" id="direct-chats" aria-labelledby="direct-heading">
              <h2 id="direct-heading">ЛИЧНЫЕ СООБЩЕНИЯ</h2>
              <div id="direct-list">
                {filteredHumanPeers.map((peer) => {
                  const existingDm = dmChannels.find(
                    (c) =>
                      (c.allowed_users || []).includes(peer.user_id) ||
                      (c.dm_peer_key || "").includes(peer.user_id),
                  );
                  const isCurrent = Boolean(existingDm && activeChannelId === existingDm.channel_id);
                  const unread = existingDm ? unreadByChannel[existingDm.channel_id] || 0 : 0;
                  const touchHandlers = makeTouchLongPressHandlers((x, y, el) => ({
                    kind: "dm",
                    peer,
                    channel: existingDm,
                    x,
                    y,
                    trigger: el,
                  }));
                  return (
                    <button
                      key={peer.user_id}
                      type="button"
                      data-view={`dm:${peer.user_id}`}
                      className={`nav-item${unread > 0 ? " marked" : ""}`}
                      aria-current={isCurrent ? "true" : undefined}
                      onClick={() => {
                        setNavOpenMobile(false);
                        if (existingDm) {
                          onSelectChannel(existingDm.channel_id);
                        } else {
                          void onOpenOrCreateDM(peer.user_id);
                        }
                      }}
                      onContextMenu={(e) => {
                        e.preventDefault();
                        openCtxForTarget({ kind: "dm", peer, channel: existingDm, x: e.clientX, y: e.clientY, trigger: e.currentTarget });
                      }}
                      onKeyDown={(e) => {
                        if (e.key === "ContextMenu" || (e.key === "F10" && e.shiftKey)) {
                          e.preventDefault();
                          const r = e.currentTarget.getBoundingClientRect();
                          openCtxForTarget({ kind: "dm", peer, channel: existingDm, x: r.left + 16, y: r.top + 18, trigger: e.currentTarget });
                        }
                      }}
                      {...touchHandlers}
                    >
                      <TemplateAvatar member={peer} className="member-avatar" showStatus />
                      <span>{memberDisplayName(peer)}</span>
                    </button>
                  );
                })}
              </div>
            </section>
          </nav>

          <div className="mobile-account">
            <button
              type="button"
              data-open-palette=""
              onClick={() => {
                setNavOpenMobile(false);
                setPaletteOpen(true);
              }}
            >
              <TIcon id="search" />
              <span>Команды</span>
            </button>
            {declarativeWidgets.map(w => (
              <button
                key={w.descriptor.moduleId}
                type="button"
                data-declarative-widget={w.descriptor.moduleId}
                onClick={() => {
                  setNavOpenMobile(false);
                  w.onOpen();
                }}
              >
                <TIcon id={w.descriptor.icon} />
                <span>Модуль: {w.descriptor.label}</span>
              </button>
            ))}
            {railFooterWidgets.map((widget) => widget.mobile && (
              <button
                key={`${widget.moduleId}:${widget.id}`}
                type="button"
                data-module-widget={`${widget.moduleId}:${widget.id}`}
                onClick={() => {
                  setNavOpenMobile(false);
                  widget.onOpen();
                }}
              >
                <TIcon id={widget.mobile.icon} />
                <span>{widget.mobile.label}</span>
              </button>
            ))}
            <button
              type="button"
              data-open-settings=""
              onClick={() => {
                setNavOpenMobile(false);
                openUnifiedSettings("appearance");
              }}
            >
              <TIcon id="tune" />
              <span>Настройки</span>
            </button>
            <button
              type="button"
              onClick={() => {
                setNavOpenMobile(false);
                setProfileOpen(true);
              }}
            >
              <span className="account-avatar">
                <TemplateAvatar member={selfMember} name={session.username} className="member-avatar" />
              </span>
              <span>Мой профиль</span>
            </button>
          </div>
        </aside>

        <button
          type="button"
          className="overlay"
          aria-label="Закрыть меню"
          onClick={() => setNavOpenMobile(false)}
        />

        {/* MAIN CONVERSATION STAGE */}
        <main className="stage">
          <header className="top">
            <button
              type="button"
              className="icon open-nav"
              aria-label="Открыть меню"
              onClick={handleSideToggle}
            >
              <TIcon id="pane" />
            </button>
            <div className="peer">
              <span className="peer-name" id="peer">
                {peerTitle}
              </span>
            </div>
            {/* A2 / HC-05 / HC-17: Canonical order люди -> закрепы -> поиск, zero duplicate DM phone button, dynamic aria-expanded */}
            <div className="tools">
              <button
                id="members-toggle"
                type="button"
                className="icon"
                aria-expanded={membersToggleExpanded}
                aria-controls={
                  isWideDesktop && uiPrefs.layout === "team"
                    ? "team-pane"
                    : isDMChannel
                      ? "dm-panel-dialog"
                      : "members-dialog"
                }
                aria-label={
                  isDMChannel
                    ? membersToggleExpanded
                      ? "Скрыть сведения о собеседнике"
                      : "Показать сведения о собеседнике"
                    : membersToggleExpanded
                      ? "Скрыть участников"
                      : "Показать участников"
                }
                title={
                  isDMChannel
                    ? membersToggleExpanded
                      ? "Скрыть сведения о собеседнике"
                      : "Показать сведения о собеседнике"
                    : membersToggleExpanded
                      ? "Скрыть участников"
                      : "Показать участников"
                }
                onClick={handleMembersToggle}
              >
                <TIcon id="people" />
              </button>
              <button
                type="button"
                className="icon"
                aria-label="Закреплённые сообщения"
                title="Закреплённые сообщения"
                id="ctx-pins-button"
                onClick={() => setPinsOpen(true)}
              >
                <TIcon id="pin" />
              </button>
              <button
                className="icon"
                type="button"
                id="chat-search"
                title="Поиск по сообщениям"
                aria-label="Поиск по сообщениям"
                onClick={() => setSearchOpen(true)}
              >
                <TIcon id="search" />
              </button>
            </div>
          </header>

          {/* Top channel strip for "tabs" layout mode */}
          <nav id="channel-strip" aria-label="Вкладки каналов" hidden={uiPrefs.layout !== "tabs"}>
            {textChannels.map((ch) => (
              <button
                key={ch.channel_id}
                type="button"
                className="nav-item"
                aria-current={activeChannelId === ch.channel_id ? "true" : undefined}
                onClick={() => onSelectChannel(ch.channel_id)}
              >
                <TIcon id="hash" />
                <span>{ch.name}</span>
              </button>
            ))}
            {voiceChannels.map((vc) => (
              <button
                key={vc.channel_id}
                type="button"
                className="nav-item"
                aria-current={activeVoiceChannelId === vc.channel_id ? "true" : undefined}
                onClick={() => {
                  onSelectChannel(vc.channel_id);
                  onJoinVoiceChannel(vc.channel_id);
                }}
              >
                <TIcon id="phone" />
                <span>{vc.name}</span>
              </button>
            ))}
          </nav>

          {/* Transient status / notice bar */}
          <div className="backend-note" id="notice" role="status" hidden={!activeBanner}>
            {activeBanner}
          </div>

          {/* Drag-and-drop overlay (only for genuine external OS files!) */}
          {dragOverExternal && (
            <div
              style={{
                position: "absolute",
                inset: "12px",
                zIndex: 25,
                borderRadius: "14px",
                border: "2px dashed #7a9ec9",
                background: "rgba(18, 22, 28, 0.82)",
                display: "grid",
                placeItems: "center",
                pointerEvents: "none",
                color: "#eff4fb",
                fontWeight: 600,
              }}
            >
              Отпустите файл для сквозного E2EE шифрования и отправки
            </div>
          )}

          {/* Call Surface (inline when docked inside active room/DM, or magnetic draggable PiP) */}
          <TemplateCallSurface
            callStatus={callStatus}
            callTopology={callTopology}
            activeVoiceChannelId={activeVoiceChannelId}
            voiceChannel={activeVoiceChannel}
            voiceParticipants={activeVoiceParticipants}
            peerMember={callPeerMember}
            selfMember={selfMember}
            members={members}
            callConnectedAt={callConnectedAt}
            iceState={iceState}
            mediaE2eeActive={mediaE2eeActive}
            micOn={micOn}
            deafened={deafened}
            localSpeaking={localSpeaking}
            remoteSpeaking={remoteSpeaking}
            camOn={camOn}
            screenOn={screenOn}
            localStream={localStream}
            screenStream={screenStream}
            remoteStreams={remoteStreams}
            remoteStreamMeta={remoteStreamMeta}
            streamAudioPrefs={streamAudioPrefs}
            setStreamAudioPrefs={setStreamAudioPrefs}
            streamStats={streamStats}
            packetLossPct={packetLossPct}
            audioDiagnostics={audioDiagnostics}
            audioOutputId={clientSettings.audioOutputId}
            inlineDock={Boolean(callMatchesActiveView)}
            detached={callDetached}
            pipHidden={callPipHidden}
            onHidePip={() => setCallPipHidden(true)}
            onShowPip={() => setCallPipHidden(false)}
            onReturnFromHiddenBar={() => {
              setCallDetached(false);
              setCallPipHidden(false);
              if (activeVoiceChannelId) onSelectChannel(activeVoiceChannelId);
              else if (peerUserId) void onOpenOrCreateDM(peerUserId);
            }}
            showStreamSettings={showStreamSettings}
            setShowStreamSettings={setShowStreamSettings}
            callInputDevices={callInputDevices}
            callDeviceError={callDeviceError}
            clientSettings={clientSettings}
            onUpdateClientSettings={onUpdateClientSettings}
            onChangeCallInputDevice={onChangeCallInputDevice}
            onApplyLiveCallSettings={onApplyLiveCallSettings}
            onToggleDetached={() => {
              setCallPipHidden(false);
              setCallDetached(true);
            }}
            onReturnToChat={() => {
              setCallDetached(false);
              setCallPipHidden(false);
              if (activeVoiceChannelId) onSelectChannel(activeVoiceChannelId);
              else if (peerUserId) void onOpenOrCreateDM(peerUserId);
            }}
            onToggleMic={onToggleMic}
            onToggleDeafen={onToggleDeafen}
            onToggleCam={onToggleCam}
            onToggleScreen={onToggleScreen}
            moduleCallActions={callActionContributions}
            onOpenStreamSettings={() => openUnifiedSettings("media")}
            onFinish={activeVoiceChannelId ? onLeaveVoiceChannel : onHangupCall}
            onFullscreenStream={onFullscreenStream}
            p2pStatus={p2pStatus}
            p2pSendProgress={p2pSendProgress}
            p2pRecvProgress={p2pRecvProgress}
            p2pPendingOffer={p2pPendingOffer}
            pendingFileP2PConnect={pendingFileP2PConnect}
            onAcceptFileP2PConnect={onAcceptFileP2PConnect}
            onRejectFileP2PConnect={onRejectFileP2PConnect}
            p2pReceivedFiles={p2pReceivedFiles}
            onP2PDecision={onP2PDecision}
            onRemoveP2PFile={onRemoveP2PFile}
            onSendP2PFile={onSendP2PFile}
            onSendGroupP2PFile={onSendGroupP2PFile}
            onCancelP2P={onCancelP2P}
            incomingCall={incomingCall}
            onAcceptIncoming={onAcceptIncomingP2P}
            onRejectIncoming={onRejectIncomingP2P}
            disconnectedCallPeer={disconnectedCallPeer}
            onReconnectCall={onReconnectCall}
            onDismissReconnect={onDismissReconnect}
          />

          {/* MESSAGE FEED */}
          <div className="scroll" ref={feedRef} onScroll={onFeedScroll} tabIndex={0} aria-label="Прокрутить историю">
            <div className="messages" id="messages" ref={feedContentRef} role="log" aria-label="Сообщения">
              {hasMore && (
                <button
                  type="button"
                  className="date"
                  style={{ cursor: "pointer", padding: "4px 12px" }}
                  disabled={loadingOlder}
                  onClick={onLoadOlder}
                >
                  {loadingOlder ? "Загрузка истории…" : "Загрузить предыдущие сообщения"}
                </button>
              )}

              {messages.map((m, idx) => {
                const prev = idx > 0 ? messages[idx - 1] : null;
                const parsedContent = getChatMessageContent(m);
                const isSystemMsg = Boolean(
                  m.is_system || !m.sender_user_id || m.sender_user_id === "system" || parsedContent.kind === "call",
                );
                const prevIsSystem = Boolean(
                  prev &&
                    (prev.is_system ||
                      !prev.sender_user_id ||
                      prev.sender_user_id === "system" ||
                      getChatMessageContent(prev).kind === "call"),
                );
                const showDate = !prev || dayKeyFromUnix(prev.created_at) !== dayKeyFromUnix(m.created_at);
                const sameAuthor = !showDate && !isSystemMsg && !prevIsSystem && isMessageGroupedWithPrev(prev, m);
                const sender = isSystemMsg ? undefined : members.find((u) => u.user_id === m.sender_user_id);
                const authorName = isSystemMsg ? "" : memberDisplayName(sender, m.sender_user_id.slice(0, 8));
                const isOwn = !isSystemMsg && m.sender_user_id === session.userId;
                const timeStr = new Date(m.created_at * 1000).toLocaleTimeString("ru-RU", {
                  hour: "2-digit",
                  minute: "2-digit",
                });
                const replyMsg = m.reply_to ? messages.find((x) => x.message_id === m.reply_to) : null;
                const isImg = Boolean(m.file_blob_id && isImageName(m.file_name));
                const imgUrl = m.file_blob_id ? inlineImageUrls[m.file_blob_id] : undefined;
                const groupReceiptSeq = isOwn && !sameAuthor ? computeGroupReceiptSeq(messages, idx) : 0;
                const isRead = isOwn && groupReceiptSeq > 0 && maxPeerReadSeq >= groupReceiptSeq;

                // Aggregate reactions by emoji
                const reactionCounts = new Map<string, { count: number; mine: boolean }>();
                for (const r of m.reactions || []) {
                  const cur = reactionCounts.get(r.emoji) || { count: 0, mine: false };
                  cur.count += 1;
                  if (r.user_id === session.userId) cur.mine = true;
                  reactionCounts.set(r.emoji, cur);
                }

                // Unified typed message parsing (HC-03 / ARCH-09)
                const callPeerName =
                  parsedContent.kind === "call"
                    ? resolveCallPeerDisplayName(parsedContent.peerId, members)
                    : undefined;
                const showFileCaption =
                  Boolean(m.file_blob_id && m.file_name) &&
                  Boolean(m.text.trim()) &&
                  m.text.trim() !== `Файл: ${m.file_name}`;

                const msgTouchHandlers = makeTouchLongPressHandlers((x, y, el) => ({
                  kind: "message",
                  msg: m,
                  x,
                  y,
                  trigger: el.querySelector<HTMLElement>(".ctx-row-control") || el,
                }));

                if (isSystemMsg) {
                  return (
                    <React.Fragment key={m.message_id}>
                      {showDate && <div className="date">{formatDayLabel(m.created_at)}</div>}
                      <div
                        ref={(el) => {
                          if (el) {
                            msgDomMapRef.current.set(m.message_id, el);
                            if (msgRefs) msgRefs.current[m.message_id] = el;
                          } else {
                            msgDomMapRef.current.delete(m.message_id);
                            if (msgRefs) delete msgRefs.current[m.message_id];
                          }
                        }}
                        data-message-id={m.message_id}
                        data-message-seq={m.seq > 0 ? m.seq : undefined}
                        data-system-message={m.system_type || "call_ended"}
                        className={`entry system-entry${highlightedMsgId === m.message_id ? " match" : ""}`}
                        style={{
                          gridTemplateColumns: "minmax(0, 1fr)",
                          justifyItems: "center",
                          paddingBlock: "4px",
                        }}
                      >
                        <div
                          className="system-message-pill"
                          style={{
                            display: "inline-flex",
                            alignItems: "center",
                            gap: "8px",
                            padding: "4px 12px",
                            borderRadius: "999px",
                            background: "rgba(255,255,255,0.04)",
                            border: "1px solid rgba(255,255,255,0.08)",
                            fontSize: "12px",
                            color: "var(--muted)",
                          }}
                        >
                          <ChatMessageBody
                            message={m}
                            sessionToken={session.token}
                            selfUserId={session.userId}
                            callPeerName={callPeerName}
                            onTodoToggle={onToggleTodoItem}
                            onVotePoll={onVotePoll}
                            onOpenKanbanTask={onOpenKanbanTask}
                          />
                          <time style={{ fontSize: "10.5px", opacity: 0.65 }}>{timeStr}</time>
                        </div>
                      </div>
                    </React.Fragment>
                  );
                }

                return (
                  <React.Fragment key={m.message_id}>
                    {showDate && <div className="date">{formatDayLabel(m.created_at)}</div>}
                    <div
                      ref={(el) => {
                        if (el) {
                          msgDomMapRef.current.set(m.message_id, el);
                          if (msgRefs) msgRefs.current[m.message_id] = el;
                        } else {
                          msgDomMapRef.current.delete(m.message_id);
                          if (msgRefs) delete msgRefs.current[m.message_id];
                        }
                      }}
                      data-message-id={m.message_id}
                      data-message-seq={m.seq > 0 ? m.seq : undefined}
                      className={`entry${isOwn ? " own" : ""}${sameAuthor ? " continuation" : ""}${highlightedMsgId === m.message_id ? " match" : ""}`}
                      onContextMenu={(e) => {
                        e.preventDefault();
                        openCtxForTarget({
                          kind: "message",
                          msg: m,
                          x: e.clientX,
                          y: e.clientY,
                          trigger: e.currentTarget.querySelector<HTMLElement>(".ctx-row-control"),
                        });
                      }}
                      onKeyDown={(e) => {
                        if (e.key === "ContextMenu" || (e.key === "F10" && e.shiftKey)) {
                          e.preventDefault();
                          const r = e.currentTarget.getBoundingClientRect();
                          openCtxForTarget({
                            kind: "message",
                            msg: m,
                            x: r.left + 16,
                            y: r.top + 18,
                            trigger: e.target instanceof HTMLElement ? e.target : null,
                          });
                        }
                      }}
                      {...msgTouchHandlers}
                    >
                      {!sameAuthor ? (
                        <TemplateAvatar member={sender} className="entry-avatar" showStatus />
                      ) : (
                        <span className="entry-gutter" aria-hidden="true" />
                      )}
                      <div className="entry-inner">
                        {!sameAuthor && (
                          <div className="entry-head">
                            <strong>{authorName}</strong>
                            {sender?.is_bot && <b className="bot-label">BOT</b>}
                            <time>{timeStr}</time>
                            {m.edited_at && <span style={{ fontSize: "10px", opacity: 0.6 }}>(ред.)</span>}
                            {m.pinned && <span style={{ fontSize: "10px", opacity: 0.7 }} title="Закреплено">📌</span>}
                            {isOwn && (
                              <span
                                className="receipt"
                                data-read={isRead ? "true" : "false"}
                                title={
                                  m.delivery_status === "sending"
                                    ? "Отправка…"
                                    : m.delivery_status === "failed"
                                      ? "Не доставлено"
                                      : isRead
                                        ? "Прочитано"
                                        : "Отправлено"
                                }
                                aria-label={isRead ? "Прочитано" : "Отправлено"}
                              >
                                {m.delivery_status === "sending"
                                  ? "…"
                                  : m.delivery_status === "failed"
                                    ? "!"
                                    : isRead
                                      ? "✓✓"
                                      : "✓"}
                              </span>
                            )}
                          </div>
                        )}

                        <div className="entry-body">
                          {replyMsg && (
                            <div
                              className="reply-line"
                              style={{ cursor: "pointer" }}
                              onClick={() => jumpToMessage(replyMsg)}
                            >
                              {memberDisplayName(
                                members.find((u) => u.user_id === replyMsg.sender_user_id),
                                "Ответ",
                              )}
                              : {formatMessagePreview(replyMsg, members).slice(0, 90)}
                            </div>
                          )}

                          {/* Inline E2EE image attachment (draggable=false prevents Kanban 0d28d0fc!) */}
                          {isImg && imgUrl ? (
                            <>
                              <button
                                type="button"
                                className="media-open"
                                aria-label={`Открыть изображение: ${m.file_name}`}
                                onClick={() => setMediaViewer({ url: imgUrl, name: m.file_name || "Изображение" })}
                              >
                                <img src={imgUrl} alt={m.file_name || "Изображение"} draggable={false} />
                              </button>
                              {showFileCaption && (
                                <ChatMessageBody
                                  message={m}
                                  sessionToken={session.token}
                                  selfUserId={session.userId}
                                  callPeerName={callPeerName}
                                  onTodoToggle={onToggleTodoItem}
                                  onVotePoll={onVotePoll}
                                  onOpenKanbanTask={onOpenKanbanTask}
                                />
                              )}
                            </>
                          ) : m.file_blob_id && m.file_name ? (
                            <>
                              <button
                                type="button"
                                className="file-line"
                                onClick={() => void onDownloadFile(m)}
                              >
                                <TIcon id="file" />
                                <span>
                                  {m.file_name}
                                  {m.file_size ? ` · ${formatBytes(m.file_size)}` : ""}
                                </span>
                              </button>
                              {fileTransfers?.[m.message_id] && (
                                <div
                                  className="chat-transfer-progress inline"
                                  data-testid="chat-download-progress"
                                  role="progressbar"
                                  aria-valuenow={Math.round(fileTransfers[m.message_id].percent)}
                                  aria-valuemin={0}
                                  aria-valuemax={100}
                                >
                                  <div className="chat-transfer-progress-head">
                                    <span className="chat-transfer-progress-name">
                                      {fileTransfers[m.message_id].phase === "decrypting"
                                        ? "Расшифровка E2EE…"
                                        : fileTransfers[m.message_id].phase === "done"
                                          ? "Сохранено"
                                          : fileTransfers[m.message_id].phase === "error"
                                            ? fileTransfers[m.message_id].error || "Ошибка скачивания"
                                            : "Скачивание…"}
                                    </span>
                                    <span className="chat-transfer-progress-meta">
                                      {Math.round(fileTransfers[m.message_id].percent)}%
                                    </span>
                                  </div>
                                  <div className="chat-transfer-progress-track">
                                    <div
                                      className={`chat-transfer-progress-fill${
                                        fileTransfers[m.message_id].phase === "done"
                                          ? " done"
                                          : fileTransfers[m.message_id].phase === "error"
                                            ? " error"
                                            : ""
                                      }`}
                                      style={{ width: `${Math.min(100, Math.max(0, fileTransfers[m.message_id].percent))}%` }}
                                    />
                                  </div>
                                </div>
                              )}
                              {showFileCaption && (
                                <ChatMessageBody
                                  message={m}
                                  sessionToken={session.token}
                                  selfUserId={session.userId}
                                  callPeerName={callPeerName}
                                  onTodoToggle={onToggleTodoItem}
                                  onVotePoll={onVotePoll}
                                  onOpenKanbanTask={onOpenKanbanTask}
                                />
                              )}
                            </>
                          ) : isSafeExternalImageURL(m.text) ? (
                            <button
                              type="button"
                              className="media-open"
                              onClick={() => setMediaViewer({ url: m.text.trim(), name: "GIF" })}
                            >
                              <img src={m.text.trim()} alt="GIF" draggable={false} />
                            </button>
                          ) : (
                            <ChatMessageBody
                              message={m}
                              sessionToken={session.token}
                              selfUserId={session.userId}
                              callPeerName={callPeerName}
                              onTodoToggle={onToggleTodoItem}
                              onVotePoll={onVotePoll}
                              onOpenKanbanTask={onOpenKanbanTask}
                            />
                          )}

                          {sameAuthor && isOwn && m.delivery_status === "sending" && (
                            <span className="entry-cont-meta">
                              <span className="receipt" aria-label="Отправка">
                                …
                              </span>
                            </span>
                          )}

                          {/* Failed delivery inline retry (Kanban 198899c6 safe fallback) */}
                          {m.delivery_status === "failed" && (
                            <div style={{ marginTop: "4px", display: "flex", gap: "8px", fontSize: "11px", color: "#ef8c8c" }}>
                              <span>Не доставлено</span>
                              <button type="button" style={{ textDecoration: "underline" }} onClick={() => onRetryMessage(m.message_id)}>
                                Повторить
                              </button>
                              <button type="button" style={{ textDecoration: "underline" }} onClick={() => onDeleteFailedMessage(m.message_id)}>
                                Удалить
                              </button>
                            </div>
                          )}

                          {/* Reactions */}
                          {reactionCounts.size > 0 && (
                            <div style={{ display: "flex", flexWrap: "wrap", gap: "4px", marginTop: "4px" }}>
                              {Array.from(reactionCounts.entries()).map(([emoji, info]) => (
                                <button
                                  key={emoji}
                                  type="button"
                                  className="react"
                                  style={info.mine ? { borderColor: "#89acd7" } : undefined}
                                  onClick={() => onToggleReaction(m.message_id, emoji)}
                                >
                                  {emoji} {info.count}
                                </button>
                              ))}
                            </div>
                          )}
                        </div>
                      </div>

                      {/* Subtle context action button on hover */}
                      <button
                        type="button"
                        className="ctx-row-control"
                        aria-label="Действия с сообщением"
                        aria-haspopup="menu"
                        aria-expanded={ctxMenuState?.kind === "message" && ctxMenuState.msg.message_id === m.message_id}
                        onClick={(e) => {
                          e.stopPropagation();
                          const r = e.currentTarget.getBoundingClientRect();
                          openCtxForTarget({
                            kind: "message",
                            msg: m,
                            x: Math.max(12, r.left - 160),
                            y: r.bottom + 4,
                            trigger: e.currentTarget,
                          });
                        }}
                      >
                        <TIcon id="dots" />
                      </button>
                    </div>
                  </React.Fragment>
                );
              })}

              {messages.length === 0 && (
                <div className="date" style={{ marginTop: "auto", marginBottom: "auto" }}>
                  Сквозное шифрование E2EE активно · Напишите первое сообщение
                </div>
              )}

              {typingUserIds.length > 0 && (
                <div className="date" style={{ margin: "4px 0 0" }}>
                  {typingUserIds
                    .map((uid) => memberDisplayName(members.find((m) => m.user_id === uid), "Участник"))
                    .join(", ")}{" "}
                  печатает…
                </div>
              )}
            </div>
          </div>

          {/* COMPOSER FOOTER */}
          <footer className="foot">
            {activeUploadProgress && (
              <div
                id="chat-upload-progress"
                className="chat-transfer-progress"
                data-testid="chat-upload-progress"
                role="progressbar"
                aria-valuenow={Math.round(activeUploadProgress.percent)}
                aria-valuemin={0}
                aria-valuemax={100}
              >
                <div className="chat-transfer-progress-head">
                  <span className="chat-transfer-progress-name">
                    {activeUploadProgress.phase === "encrypting"
                      ? `Шифрование: ${activeUploadProgress.fileName}`
                      : activeUploadProgress.phase === "done"
                        ? `Загружено: ${activeUploadProgress.fileName}`
                        : activeUploadProgress.phase === "error"
                          ? activeUploadProgress.error || `Ошибка загрузки: ${activeUploadProgress.fileName}`
                          : `Загрузка: ${activeUploadProgress.fileName}`}
                  </span>
                  <span className="chat-transfer-progress-meta">
                    {activeUploadProgress.totalBytes > 0
                      ? `${formatBytes(activeUploadProgress.loadedBytes)} / ${formatBytes(activeUploadProgress.totalBytes)} · `
                      : ""}
                    {Math.round(activeUploadProgress.percent)}%
                    {onDismissUploadProgress && (activeUploadProgress.phase === "done" || activeUploadProgress.phase === "error") && (
                      <button
                        type="button"
                        style={{ marginLeft: "6px", background: "none", border: 0, color: "inherit", cursor: "pointer" }}
                        aria-label="Скрыть статус загрузки"
                        onClick={onDismissUploadProgress}
                      >
                        ×
                      </button>
                    )}
                  </span>
                </div>
                <div className="chat-transfer-progress-track">
                  <div
                    className={`chat-transfer-progress-fill${
                      activeUploadProgress.phase === "done"
                        ? " done"
                        : activeUploadProgress.phase === "error"
                          ? " error"
                          : ""
                    }`}
                    style={{ width: `${Math.min(100, Math.max(0, activeUploadProgress.percent))}%` }}
                  />
                </div>
              </div>
            )}
            <div className="winter-flakes" aria-hidden="true">
              {WINTER_FLAKES.map((vars, idx) => (
                <i key={idx} style={vars as React.CSSProperties} />
              ))}
            </div>

            {slashMenuOpen && (
              <div
                ref={slashMenuRef}
                id="slash-cmd-menu"
                data-testid="slash-command-menu"
                role="listbox"
                aria-label="Команды чата"
                className="slash-cmd-menu"
              >
                {slashMatches.map((item, idx) => (
                  <button
                    key={item.cmd}
                    type="button"
                    role="option"
                    aria-selected={idx === slashActiveIdx}
                    className={`slash-cmd-item${idx === slashActiveIdx ? " is-active" : ""}`}
                    onMouseEnter={() => setSlashActiveIdx(idx)}
                    onMouseDown={(e) => {
                      e.preventDefault();
                      applySlashCommand(item.cmd);
                    }}
                  >
                    <code className="slash-cmd-name">{item.cmd}</code>
                    <span className="slash-cmd-desc">{item.desc}</span>
                  </button>
                ))}
              </div>
            )}

            {pendingFiles.length > 0 && !editingMsg && (
              <div className="composer-attachments" data-testid="composer-attachments" aria-label="Прикреплённые файлы">
                {pendingFiles.map((item) => (
                  <div key={item.id} className="composer-attachment-chip">
                    {item.previewUrl ? (
                      <img src={item.previewUrl} alt={item.file.name} className="composer-attachment-thumb" />
                    ) : (
                      <span className="composer-attachment-icon" aria-hidden="true">
                        <TIcon id="file" />
                      </span>
                    )}
                    <div className="composer-attachment-meta">
                      <strong title={item.file.name}>{item.file.name}</strong>
                      <small>{formatBytes(item.file.size)}</small>
                    </div>
                    <button
                      type="button"
                      className="composer-attachment-remove"
                      aria-label={`Убрать файл ${item.file.name}`}
                      title="Убрать вложение"
                      disabled={uploadingFile}
                      onClick={() => removePendingFile(item.id)}
                    >
                      ×
                    </button>
                  </div>
                ))}
              </div>
            )}

            <form className="composer" id="composer" onSubmit={(e) => void handleSubmitComposer(e)}>
              {(replyingTo || editingMsg) && (
                <div className="ctx-reply" id="ctx-reply-banner" aria-live="polite">
                  <span className="ctx-reply-text">
                    {editingMsg
                      ? `Редактирование: ${formatMessagePreview(editingMsg, members).slice(0, 70)}`
                      : `Ответ для ${memberDisplayName(
                          members.find((u) => u.user_id === replyingTo?.sender_user_id),
                          "участника",
                        )}: ${replyingTo ? formatMessagePreview(replyingTo, members).slice(0, 70) : ""}`}
                  </span>
                  <button
                    type="button"
                    aria-label="Отменить"
                    onClick={() => {
                      setReplyingTo(null);
                      if (editingMsg) {
                        const restore = preEditDraftRef.current;
                        preEditDraftRef.current = null;
                        setEditingMsg(null);
                        setDraft(restore && restore.channelId === activeChannelId ? restore.text : "");
                      }
                    }}
                  >
                    ×
                  </button>
                </div>
              )}

              <div className="winter-layer" aria-hidden="true">
                <svg className="winter-cap" viewBox="0 0 920 8" preserveAspectRatio="none">
                  <path d={WINTER_CAP_PATH} />
                </svg>
              </div>

              <input
                ref={fileInputRef}
                type="file"
                multiple
                hidden
                onChange={(e) => {
                  const files = e.target.files ? Array.from(e.target.files) : [];
                  if (files.length > 0) stagePendingFiles(files);
                  e.target.value = "";
                }}
              />

              <button
                className="icon"
                type="button"
                aria-label="Добавить файл"
                title="Прикрепить E2EE файл"
                disabled={uploadingFile}
                onClick={() => fileInputRef.current?.click()}
              >
                <TIcon id="clip" />
              </button>

              <button
                className="icon"
                id="gif-button"
                type="button"
                aria-label="GIF"
                title="GIF"
                onClick={() => setGifOpen(true)}
              >
                <span className="gif-mark" aria-hidden="true">GIF</span>
              </button>

              <div className="emoji-anchor" style={{ position: "relative" }}>
                <button
                  className="icon"
                  type="button"
                  aria-label="Эмодзи"
                  title="Эмодзи"
                  onClick={() => setEmojiPopupOpen((v) => !v)}
                >
                  <TIcon id="smile" />
                </button>
                {emojiPopupOpen && (
                  <div
                    className="mock-popup"
                    style={{
                      bottom: "46px",
                      left: 0,
                      top: "auto",
                      display: "grid",
                      gridTemplateColumns: "repeat(6, 1fr)",
                      gap: "4px",
                      padding: "8px",
                      minWidth: "204px",
                    }}
                  >
                    {QUICK_EMOJIS.map((em) => (
                      <button
                        key={em}
                        type="button"
                        className="icon"
                        style={{ width: "28px", height: "28px", fontSize: "16px" }}
                        onClick={() => {
                          setDraft((d) => d + em);
                          setEmojiPopupOpen(false);
                          draftRef.current?.focus();
                        }}
                      >
                        {em}
                      </button>
                    ))}
                  </div>
                )}
              </div>

              <textarea
                ref={draftRef}
                id="draft"
                rows={1}
                placeholder={
                  uploadingFile
                    ? "Шифрование и отправка файла…"
                    : pendingFiles.length > 0
                      ? "Добавить подпись к вложению…"
                      : "Написать сообщение…"
                }
                aria-label="Сообщение"
                aria-expanded={slashMenuOpen ? true : undefined}
                aria-controls={slashMenuOpen ? "slash-cmd-menu" : undefined}
                value={draft}
                onChange={(e) => {
                  setSlashDismissed(false);
                  setDraft(e.target.value);
                  onComposerTyping();
                  const el = e.currentTarget;
                  el.style.height = "auto";
                  el.style.height = `${Math.min(140, el.scrollHeight)}px`;
                }}
                onKeyDown={(e) => {
                  if (slashMenuOpen) {
                    if (e.key === "ArrowDown") {
                      e.preventDefault();
                      setSlashActiveIdx((i) => (i + 1) % slashMatches.length);
                      return;
                    }
                    if (e.key === "ArrowUp") {
                      e.preventDefault();
                      setSlashActiveIdx((i) => (i - 1 + slashMatches.length) % slashMatches.length);
                      return;
                    }
                    if (e.key === "Tab") {
                      e.preventDefault();
                      const chosen = slashMatches[slashActiveIdx] || slashMatches[0];
                      if (chosen) applySlashCommand(chosen.cmd);
                      return;
                    }
                    if (e.key === "Escape") {
                      e.preventDefault();
                      setSlashDismissed(true);
                      return;
                    }
                    if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing) {
                      const chosen = slashMatches[slashActiveIdx] || slashMatches[0];
                      if (chosen && (draft.trim().toLowerCase() !== chosen.cmd || SLASH_COMMANDS_WITH_ARGS.has(chosen.cmd))) {
                        e.preventDefault();
                        applySlashCommand(chosen.cmd);
                        return;
                      }
                    }
                  }
                  if (e.key === "Escape" && (editingMsg || replyingTo)) {
                    e.preventDefault();
                    setReplyingTo(null);
                    if (editingMsg) {
                      const restore = preEditDraftRef.current;
                      preEditDraftRef.current = null;
                      setEditingMsg(null);
                      setDraft(restore && restore.channelId === activeChannelId ? restore.text : "");
                    }
                    return;
                  }
                  const isCoarsePointer =
                    typeof window !== "undefined" && Boolean(window.matchMedia?.("(pointer: coarse)")?.matches);
                  if (
                    shouldSendComposerOnEnter(
                      { key: e.key, shiftKey: e.shiftKey, isComposing: e.nativeEvent.isComposing },
                      uiPrefs.enterToSend,
                      isCoarsePointer,
                    )
                  ) {
                    e.preventDefault();
                    void handleSubmitComposer();
                  }
                }}
                onPaste={(e) => {
                  const files = e.clipboardData?.files ? Array.from(e.clipboardData.files) : [];
                  if (files.length > 0) {
                    e.preventDefault();
                    stagePendingFiles(files);
                  }
                }}
              />

              <button
                className="icon"
                id="silent-send"
                type="button"
                aria-label="Отправка без уведомления"
                aria-pressed={silentSend}
                title={silentSend ? "Выключить отправку без уведомления" : "Включить отправку без уведомления"}
                onClick={(e) => {
                  const nextQuiet = !resolvedQuiet;
                  setComposerState((prev) => setChannelQuiet(prev, activeChannelId, nextQuiet));
                  setSilentSend(nextQuiet);
                  e.currentTarget.blur();
                }}
              >
                <svg viewBox="0 0 24 24" aria-hidden="true">
                  <defs>
                    <mask id="silent-send-clearance" maskUnits="userSpaceOnUse" x="0" y="0" width="24" height="24">
                      <rect width="24" height="24" fill="white" stroke="none" />
                      <path
                        className="silent-trace"
                        pathLength={1}
                        d="M4.3 4.3 19.7 19.7"
                        stroke="black"
                        strokeWidth={4.3}
                      />
                    </mask>
                  </defs>
                  <use href="#bell" mask="url(#silent-send-clearance)" />
                  <path className="silent-trace" pathLength={1} d="M4.3 4.3 19.7 19.7" strokeWidth={1.75} />
                </svg>
              </button>

              <button
                className="icon send"
                type="submit"
                aria-label={silentSend ? "Отправить без уведомления" : "Отправить"}
                title={silentSend ? "Отправить без уведомления" : "Отправить"}
                disabled={uploadingFile || (!draft.trim() && pendingFiles.length === 0)}
              >
                <TIcon id="up" />
              </button>
            </form>
          </footer>
        </main>

        {/* RIGHT TEAM / DM PANE */}
        <aside id="team-pane" aria-label="Правая панель" hidden={!rightPaneVisibleDesktop}>
          {isDMChannel ? renderDmCardContent() : renderRosterContent()}
        </aside>
      </div>

      {/* UNIFIED CONTEXT MENU (HC-09: messages, text channels, DMs, voice rooms) */}
      {ctxMenuState && (
        <div
          ref={ctxMenuRef}
          id="ctx-menu"
          className="ctx-menu"
          role="menu"
          aria-label="Действия"
          style={{
            position: "fixed",
            left: `${ctxMenuCoords?.left ?? Math.max(8, ctxMenuState.x)}px`,
            top: `${ctxMenuCoords?.top ?? Math.max(8, ctxMenuState.y)}px`,
            zIndex: 80,
          }}
          onKeyDown={(e) => {
            const buttons = Array.from(e.currentTarget.querySelectorAll<HTMLButtonElement>("button"));
            const idx = buttons.indexOf(document.activeElement as HTMLButtonElement);
            if (e.key === "Escape") {
              e.preventDefault();
              e.stopPropagation();
              closeCtxMenu(true);
              return;
            }
            if (e.key === "Tab") {
              closeCtxMenu(false);
              return;
            }
            const next =
              e.key === "Home"
                ? 0
                : e.key === "End"
                  ? buttons.length - 1
                  : e.key === "ArrowDown" || e.key === "ArrowRight"
                    ? (idx + 1) % buttons.length
                    : e.key === "ArrowUp" || e.key === "ArrowLeft"
                      ? (idx + buttons.length - 1) % buttons.length
                      : -1;
            if (next >= 0 && buttons[next]) {
              e.preventDefault();
              buttons[next].focus();
            }
          }}
        >
          {ctxMenuState.kind === "message" && (
            <>
              <div className="ctx-emoji-row" role="group" aria-label="Реакции">
                {QUICK_REACTIONS.map((em) => (
                  <button
                    key={em}
                    type="button"
                    role="menuitem"
                    aria-label={`Реакция ${em}`}
                    onClick={() => {
                      onToggleReaction(ctxMenuState.msg.message_id, em);
                      closeCtxMenu(false);
                    }}
                  >
                    {em}
                  </button>
                ))}
              </div>
              <button
                type="button"
                role="menuitem"
                onClick={() => {
                  setReplyingTo(ctxMenuState.msg);
                  closeCtxMenu(false);
                  draftRef.current?.focus();
                }}
              >
                <TIcon id="up" />
                Ответить
              </button>
              {onSendThreadReply && (
                <button
                  type="button"
                  role="menuitem"
                  onClick={() => {
                    const targetId = ctxMenuState.msg.thread_root_id || ctxMenuState.msg.message_id;
                    closeCtxMenu(false);
                    setActiveThreadRootId(targetId);
                  }}
                >
                  <TIcon id="hash" />
                  Ответить в тред
                </button>
              )}
              {messageActionContributions.map((act) => (
                <button
                  key={act.id}
                  type="button"
                  role="menuitem"
                  onClick={() => {
                    const preview = formatMessagePreview(ctxMenuState.msg, members);
                    const author = memberDisplayName(
                      members.find((u) => u.user_id === ctxMenuState.msg.sender_user_id),
                      "Участник",
                    );
                    const msgId = ctxMenuState.msg.message_id;
                    closeCtxMenu(false);
                    act.onRun({
                      messageId: msgId,
                      previewText: preview,
                      authorName: author,
                      channelTitle: peerTitle,
                    });
                  }}
                >
                  <TIcon id={act.icon} />
                  {act.label}
                </button>
              ))}
              <button
                type="button"
                role="menuitem"
                onClick={() => {
                  const copyTarget = ctxMenuState.msg;
                  const copyStr =
                    getChatMessageContent(copyTarget).kind === "markdown"
                      ? copyTarget.text
                      : formatMessagePreview(copyTarget, members);
                  closeCtxMenu(false);
                  void handleCopyText(copyStr);
                }}
              >
                <TIcon id="file" />
                Копировать текст
              </button>
              {!(
                ctxMenuState.msg.is_system ||
                !ctxMenuState.msg.sender_user_id ||
                ctxMenuState.msg.sender_user_id === "system" ||
                getChatMessageContent(ctxMenuState.msg).kind === "call"
              ) && (
                <>
                  <button
                    type="button"
                    role="menuitem"
                    onClick={() => {
                      onPinMessage(ctxMenuState.msg.message_id, !ctxMenuState.msg.pinned);
                      closeCtxMenu(false);
                    }}
                  >
                    <TIcon id="pin" />
                    {ctxMenuState.msg.pinned ? "Открепить" : "Закрепить"}
                  </button>
                  {ctxMenuState.msg.sender_user_id === session.userId && (
                    <button
                      type="button"
                      role="menuitem"
                      onClick={() => {
                        setEditingMsg(ctxMenuState.msg);
                        closeCtxMenu(false);
                      }}
                    >
                      <TIcon id="tune" />
                      Редактировать
                    </button>
                  )}
                  {(ctxMenuState.msg.sender_user_id === session.userId ||
                    session.role === "admin" ||
                    selfMember?.permissions?.can_delete_any_messages) && (
                    <button
                      type="button"
                      role="menuitem"
                      className="ctx-danger"
                      onClick={() => {
                        setPendingDeleteMsg(ctxMenuState.msg);
                        closeCtxMenu(false);
                      }}
                    >
                      <TIcon id="studio-x" />
                      Удалить
                    </button>
                  )}
                </>
              )}
            </>
          )}

          {ctxMenuState.kind === "channel" && (
            <>
              <div className="ctx-menu-heading"># {ctxMenuState.channel.name}</div>
              <button
                type="button"
                role="menuitem"
                onClick={() => {
                  onSelectChannel(ctxMenuState.channel.channel_id);
                  closeCtxMenu(false);
                }}
              >
                <TIcon id="up" />
                Открыть
              </button>
              <button
                type="button"
                role="menuitem"
                onClick={() => {
                  onSelectChannel(ctxMenuState.channel.channel_id);
                  closeCtxMenu(false);
                  setSearchOpen(true);
                }}
              >
                <TIcon id="search" />
                Поиск в переписке
              </button>
              <button
                type="button"
                role="menuitem"
                onClick={() => {
                  onSelectChannel(ctxMenuState.channel.channel_id);
                  closeCtxMenu(false);
                  setPinsOpen(true);
                }}
              >
                <TIcon id="pin" />
                Закреплённые сообщения
              </button>
              <button
                type="button"
                role="menuitem"
                onClick={() => {
                  const wasMuted = mutedChannels.has(ctxMenuState.channel.channel_id);
                  toggleMuteChannel(ctxMenuState.channel.channel_id);
                  showNotice(wasMuted ? "Уведомления канала включены" : "Уведомления канала отключены");
                  closeCtxMenu(false);
                }}
              >
                <TIcon id="bell" />
                {mutedChannels.has(ctxMenuState.channel.channel_id) ? "Включить уведомления" : "Отключить уведомления"}
              </button>
              <button
                type="button"
                role="menuitem"
                onClick={() => {
                  const name = `# ${ctxMenuState.channel.name}`;
                  closeCtxMenu(false);
                  void handleCopyText(name);
                }}
              >
                <TIcon id="file" />
                Копировать название
              </button>
            </>
          )}

          {ctxMenuState.kind === "dm" && (
            <>
              <div className="ctx-menu-heading">{memberDisplayName(ctxMenuState.peer)}</div>
              <button
                type="button"
                role="menuitem"
                onClick={() => {
                  closeCtxMenu(false);
                  void onOpenOrCreateDM(ctxMenuState.peer.user_id);
                }}
              >
                <TIcon id="up" />
                Открыть
              </button>
              <button
                type="button"
                role="menuitem"
                onClick={() => {
                  closeCtxMenu(false);
                  void onOpenOrCreateDM(ctxMenuState.peer.user_id).then(() => setSearchOpen(true));
                }}
              >
                <TIcon id="search" />
                Поиск в переписке
              </button>
              <button
                type="button"
                role="menuitem"
                onClick={() => {
                  closeCtxMenu(false);
                  void onOpenOrCreateDM(ctxMenuState.peer.user_id).then(() => setPinsOpen(true));
                }}
              >
                <TIcon id="pin" />
                Закреплённые сообщения
              </button>
              <button
                type="button"
                role="menuitem"
                onClick={() => {
                  const key = ctxMenuState.channel?.channel_id || `dm:${ctxMenuState.peer.user_id}`;
                  const wasMuted = mutedChannels.has(key);
                  toggleMuteChannel(key);
                  showNotice(wasMuted ? "Уведомления чата включены" : "Уведомления чата отключены");
                  closeCtxMenu(false);
                }}
              >
                <TIcon id="bell" />
                {mutedChannels.has(ctxMenuState.channel?.channel_id || `dm:${ctxMenuState.peer.user_id}`)
                  ? "Включить уведомления"
                  : "Отключить уведомления"}
              </button>
              <button
                type="button"
                role="menuitem"
                onClick={() => {
                  const name = memberDisplayName(ctxMenuState.peer);
                  closeCtxMenu(false);
                  void handleCopyText(name);
                }}
              >
                <TIcon id="file" />
                Копировать имя
              </button>
            </>
          )}

          {ctxMenuState.kind === "voice" && (
            <>
              <div className="ctx-menu-heading">{ctxMenuState.room.name}</div>
              <button
                type="button"
                role="menuitem"
                onClick={() => {
                  const joined = activeVoiceChannelId === ctxMenuState.room.channel_id;
                  closeCtxMenu(false);
                  if (joined) {
                    onLeaveVoiceChannel();
                  } else {
                    setCallDetached(false);
                    onSelectChannel(ctxMenuState.room.channel_id);
                    setExpandedVoiceIds((prev) => ({ ...prev, [ctxMenuState.room.channel_id]: true }));
                    onJoinVoiceChannel(ctxMenuState.room.channel_id);
                  }
                }}
              >
                <TIcon id="phone" />
                {activeVoiceChannelId === ctxMenuState.room.channel_id
                  ? "Покинуть голосовой канал"
                  : "Присоединиться к звонку"}
              </button>
              <button
                type="button"
                role="menuitem"
                onClick={() => {
                  const room = ctxMenuState.room;
                  closeCtxMenu(false);
                  setVoiceDialogRoom(room);
                }}
              >
                <TIcon id="people" />
                Список участников
              </button>
              <button
                type="button"
                role="menuitem"
                onClick={() => {
                  const name = ctxMenuState.room.name;
                  closeCtxMenu(false);
                  void handleCopyText(name);
                }}
              >
                <TIcon id="file" />
                Копировать название
              </button>
            </>
          )}
        </div>
      )}

      {/* ALL UNIFIED GRAPHITE STUDIO DIALOGS */}
      <ProfileDialog
        open={profileOpen}
        onClose={() => setProfileOpen(false)}
        session={session}
        selfMember={selfMember}
        presenceStatus={myPresenceStatus}
        onSaveProfile={onSaveProfile}
        onLogout={onLogout}
        onOpenSecurity={() => openUnifiedSettings("security")}
      />

      <TemplateSettingsDialog
        open={settingsOpen}
        initialTab={settingsTab}
        onClose={() => setSettingsOpen(false)}
        uiPrefs={uiPrefs}
        onSaveUiPrefs={(next) => {
          setUiPrefs(next);
          showNotice("Настройки сохранены");
        }}
        clientSettings={clientSettings}
        onUpdateClientSettings={onUpdateClientSettings}
        onResetLayoutSizes={resetAllLayoutSizes}
        layoutResetStatus={resetNotice}
        token={session.token}
        userId={session.userId}
        username={session.username}
        role={session.role}
        safetyCodeStr={safetyCodeStr}
        currentEpoch={currentEpoch}
        members={members}
        channels={channels}
        blobNamesMap={Object.fromEntries(
          messages.filter((m) => m.file_blob_id && m.file_name).map((m) => [m.file_blob_id!, m.file_name!]),
        )}
        onGrantMcpKeyRoomKeys={onGrantMcpKeyRoomKeys}
        onGrantBotRoomKeys={onGrantBotRoomKeys}
        onMembersChanged={onMembersChanged}
        onReissueRoomKey={onReissueRoomKey}
        onSavePqcSeed={onSavePqcSeed}
        onLogout={onLogout}
        wsConnected={wsConnected}
        pingMs={pingMs}
        packetLossPct={packetLossPct}
        serverMetrics={serverMetrics}
        clientVersion={clientVersion}
        telemetryHistory={telemetryHistory}
      />

      <TemplateFilesDialog
        open={filesOpen}
        onClose={() => setFilesOpen(false)}
        messages={messages}
        channels={channels}
        members={members}
        selfUserId={session.userId}
        activeChannelId={activeChannelId}
        initialChannelFilter={filesChannelFilter}
        initialSelectedMessageId={filesSelectedMsgId}
        fileTransfers={fileTransfers}
        allFilesDeleted={allFilesDeleted}
        deletedBlobIds={deletedBlobIds}
        onFetchDecryptedFile={onFetchDecryptedFile}
        onLoadAllFiles={onLoadAllFiles}
        onSaveFileAs={onDownloadFile}
        onJumpToMessage={jumpToMessage}
        onUploadFile={onUploadFile}
        onOpenMediaViewer={(media) => setMediaViewer(media)}
      />

      <ThreadDialog
        rootMessage={activeThreadRootId ? messages.find((m) => m.message_id === activeThreadRootId) || null : null}
        replies={
          activeThreadRootId
            ? messages.filter((m) => m.thread_root_id === activeThreadRootId && m.message_id !== activeThreadRootId)
            : []
        }
        members={members}
        onSendReply={async (rootId, text) => {
          if (onSendThreadReply) await onSendThreadReply(rootId, text);
        }}
        onClose={() => setActiveThreadRootId(null)}
      />

      <InviteDialog
        open={inviteOpen}
        isAdmin={session.role === "admin"}
        apiFetch={apiFetch}
        onCopyText={handleCopyText}
        onClose={() => setInviteOpen(false)}
      />

      <ShortcutsDialog open={shortcutsOpen} onClose={() => setShortcutsOpen(false)} />

      <PluginsDialog
        open={pluginsOpen}
        onClose={() => setPluginsOpen(false)}
        isAdmin={session.role === "admin"}
        canInstallClientPlugins={
          session.role === "admin" || (selfMember?.permissions?.can_install_client_plugins ?? true)
        }
        modules={modules}
        localDisabledIds={localDisabledIds}
        onSetModuleLocallyDisabled={onSetModuleLocallyDisabled}
        registryState={registryState}
        registryError={registryError}
        localRegistryIssue={localRegistryIssue}
        onReloadLocalPlugins={onReloadLocalPlugins}
        onRefreshModules={onRefreshModules}
        pinnedIds={effectivePinnedIds}
        onTogglePin={togglePinModule}
        onOpenModule={openModuleByState}
        onSetModuleEnabled={onSetModuleEnabled}
        onInstallModule={onInstallModule}
        onInstallLocalModule={onInstallLocalModule}
        onUpdateModule={onUpdateModule}
        onUninstallModule={onUninstallModule}
        onUpdateModuleSettings={onUpdateModuleSettings}
      />

      <CustomModuleDialog
        mod={activeCustomModule}
        onClose={() => setActiveCustomModule(null)}
        onInvokeAction={onInvokeModuleAction}
        onEmitEvent={onEmitModuleEvent}
      />

      <MessageSearchDialog
        open={searchOpen}
        onClose={() => setSearchOpen(false)}
        scopeLabel={isDMChannel ? `Личные сообщения: ${peerTitle}` : `Текущий канал: #${peerTitle}`}
        messages={messages}
        members={members}
        onJumpToMessage={jumpToMessage}
      />

      <PaletteDialog
        open={paletteOpen}
        onClose={() => setPaletteOpen(false)}
        commands={paletteCommands}
      />

      <GifDialog
        open={gifOpen}
        onClose={() => setGifOpen(false)}
        apiFetch={apiFetch}
        onSelectGifUrl={(url) => void onSendMessage(url)}
        onUploadLocalGif={(file) => void onUploadFile(file)}
      />

      <MediaViewerDialog media={mediaViewer} onClose={() => setMediaViewer(null)} />

      <VoiceRoomDialog
        room={voiceDialogRoom}
        participants={voiceDialogRoom ? voiceRooms[voiceDialogRoom.channel_id] || [] : []}
        members={members}
        selfUserId={session.userId}
        onJoin={(cid) => {
          setCallDetached(false);
          onSelectChannel(cid);
          onJoinVoiceChannel(cid);
        }}
        onClose={() => setVoiceDialogRoom(null)}
      />

      <CreateChannelDialog
        open={createChannelMode !== null}
        defaultKind={createChannelMode || "text"}
        onClose={() => setCreateChannelMode(null)}
        onCreate={async (name, kind, maxP) => {
          await onCreateChannel(name, kind, maxP);
          showNotice(kind === "voice" ? `Голосовой канал «${name}» создан` : `Канал #${name} создан`);
        }}
      />

      {/* Pinned messages Studio dialog */}
      <StudioDialog id="ctx-sheet" open={pinsOpen} onClose={() => setPinsOpen(false)} compact labelledBy="ctx-sheet-title">
        <section className="modal">
          <header className="modal-head">
            <div className="modal-heading">
              <span className="item-icon"><TIcon id="pin" /></span>
              <div>
                <h3 id="ctx-sheet-title">Закреплённые сообщения</h3>
                <p>{pinnedMessages.length} в текущей переписке</p>
              </div>
            </div>
            <button type="button" className="x" aria-label="Закрыть окно" onClick={() => setPinsOpen(false)}>
              <TIcon id="studio-x" />
            </button>
          </header>
          <div className="modal-body">
            <div className="ctx-sheet-list">
              {pinnedMessages.length === 0 && <p className="empty">Закреплённых сообщений нет.</p>}
              {pinnedMessages.map((pm) => (
                <button
                  key={pm.message_id}
                  type="button"
                  className="ctx-sheet-item"
                  onClick={() => {
                    setPinsOpen(false);
                    jumpToMessage(pm);
                  }}
                >
                  <div>{formatMessagePreview(pm, members)}</div>
                  <small>
                    {memberDisplayName(members.find((u) => u.user_id === pm.sender_user_id), "Участник")}
                  </small>
                </button>
              ))}
            </div>
          </div>
          <footer className="modal-foot">
            <p>Закреплённые</p>
            <div className="actions">
              <button type="button" className="secondary" onClick={() => setPinsOpen(false)}>
                Закрыть
              </button>
            </div>
          </footer>
        </section>
      </StudioDialog>

      {/* Mobile / narrow Members Drawer Dialog */}
      <StudioDialog
        id="members-dialog"
        open={membersDrawerOpen}
        onClose={() => setMembersDrawerOpen(false)}
        compact
        labelledBy="members-dialog-heading"
      >
        <section className="modal">
          <header className="modal-head">
            <div className="modal-heading">
              <span className="item-icon"><TIcon id="people" /></span>
              <div>
                <h3 id="members-dialog-heading">Участники</h3>
                <p>Список участников рабочего пространства.</p>
              </div>
            </div>
            <button type="button" className="x" aria-label="Закрыть окно" onClick={() => setMembersDrawerOpen(false)}>
              <TIcon id="studio-x" />
            </button>
          </header>
          <div className="modal-body">
            <div id="members-drawer">{renderRosterContent()}</div>
          </div>
          <footer className="modal-foot">
            <p id="members-dialog-count">Всего: {members.length}</p>
            <div className="actions">
              <button type="button" className="secondary modal-close-mobile" onClick={() => setMembersDrawerOpen(false)}>
                Закрыть
              </button>
            </div>
          </footer>
        </section>
      </StudioDialog>

      {/* Mobile / narrow DM Info Dialog */}
      <StudioDialog
        id="dm-panel-dialog"
        open={dmDrawerOpen}
        onClose={() => setDmDrawerOpen(false)}
        compact
        labelledBy="dm-panel-dialog-heading"
      >
        <section className="modal">
          <header className="modal-head">
            <div className="modal-heading">
              <span className="item-icon"><TIcon id="people" /></span>
              <div>
                <h3 id="dm-panel-dialog-heading">О собеседнике</h3>
                <p>Профиль, общие файлы и звонки.</p>
              </div>
            </div>
            <button type="button" className="x" aria-label="Закрыть окно" onClick={() => setDmDrawerOpen(false)}>
              <TIcon id="studio-x" />
            </button>
          </header>
          <div className="modal-body">
            <div id="dm-mobile">{renderDmCardContent()}</div>
          </div>
          <footer className="modal-foot">
            <p>Личные сообщения</p>
            <div className="actions">
              <button type="button" className="secondary modal-close-mobile" onClick={() => setDmDrawerOpen(false)}>
                Закрыть
              </button>
            </div>
          </footer>
        </section>
      </StudioDialog>

      {/* HC-04: Graphite Delete Confirmation Dialog */}
      <StudioDialog
        id="delete-confirm-dialog"
        open={Boolean(pendingDeleteMsg)}
        onClose={() => setPendingDeleteMsg(null)}
        compact
        labelledBy="delete-confirm-heading"
      >
        {pendingDeleteMsg && (
          <section className="modal">
            <header className="modal-head">
              <div className="modal-heading">
                <span className="item-icon"><TIcon id="hash" /></span>
                <div>
                  <h3 id="delete-confirm-heading">Удалить сообщение?</h3>
                  <p>Действие нельзя отменить.</p>
                </div>
              </div>
              <button
                type="button"
                className="x"
                aria-label="Отменить удаление"
                onClick={() => setPendingDeleteMsg(null)}
              >
                <TIcon id="studio-x" />
              </button>
            </header>
            <div className="modal-body">
              <p
                style={{
                  margin: 0,
                  padding: "10px 12px",
                  borderRadius: "8px",
                  background: "rgba(255,255,255,0.05)",
                  fontSize: "13px",
                  color: "var(--ink)",
                  wordBreak: "break-word",
                }}
              >
                {formatMessagePreview(pendingDeleteMsg, members)}
              </p>
            </div>
            <footer className="modal-foot">
              <p>Права проверяются на сервере</p>
              <div className="actions">
                <button type="button" className="secondary" onClick={() => setPendingDeleteMsg(null)}>
                  Отмена
                </button>
                <button
                  type="button"
                  id="delete-confirm-submit"
                  className="primary"
                  style={{ background: "#c94c4c", color: "#fff" }}
                  onClick={() => {
                    const id = pendingDeleteMsg.message_id;
                    setPendingDeleteMsg(null);
                    onDeleteMessage(id);
                  }}
                >
                  Удалить
                </button>
              </div>
            </footer>
          </section>
        )}
      </StudioDialog>

      {/* HC-04: Honest Clipboard Selectable Fallback Dialog */}
      <StudioDialog
        id="copy-fallback-dialog"
        open={copyFallbackText !== null}
        onClose={() => setCopyFallbackText(null)}
        compact
        labelledBy="copy-fallback-heading"
      >
        {copyFallbackText !== null && (
          <section className="modal">
            <header className="modal-head">
              <div className="modal-heading">
                <span className="item-icon"><TIcon id="hash" /></span>
                <div>
                  <h3 id="copy-fallback-heading">Скопируйте текст вручную</h3>
                  <p>Системный буфер обмена недоступен в этом контексте.</p>
                </div>
              </div>
              <button
                type="button"
                className="x"
                aria-label="Закрыть окно копирования"
                onClick={() => setCopyFallbackText(null)}
              >
                <TIcon id="studio-x" />
              </button>
            </header>
            <div className="modal-body">
              <textarea
                ref={copyFallbackRef}
                readOnly
                rows={4}
                aria-label="Текст для копирования"
                value={copyFallbackText}
                style={{
                  width: "100%",
                  resize: "vertical",
                  borderRadius: "8px",
                  padding: "8px 10px",
                  background: "rgba(255,255,255,0.06)",
                  color: "var(--ink)",
                  border: "1px solid rgba(255,255,255,0.12)",
                  fontSize: "13px",
                }}
              />
            </div>
            <footer className="modal-foot">
              <p>Нажмите Ctrl+C / Cmd+C</p>
              <div className="actions">
                <button type="button" className="primary modal-close-mobile" onClick={() => setCopyFallbackText(null)}>
                  Закрыть
                </button>
              </div>
            </footer>
          </section>
        )}
      </StudioDialog>
    </>
  );
}

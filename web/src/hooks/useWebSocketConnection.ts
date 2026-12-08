"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import { b64uDecode, b64uEncode, decryptMessage, encryptBundle, randomBytes, sealRoomKey, type UserKeyBundle } from "@/lib/crypto";
import { getAndroidBridge, requestNotifyPermission, showBrowserNotification, soundManager } from "@/lib/sound";
import { upsertOrderedChatMessage } from "@/lib/chat-message-order";
import { MAX_CHAT_MESSAGES_PER_CHANNEL } from "@/lib/chat-message-window";
import type { ChatMessage, Member, PollVote } from "@/lib/chat-types";
import { loadChannelNotifyModes, shouldNotifyForChannelMessage, textMentionsUser } from "@/lib/channel-notifications";
import { deleteEncryptedSearchEntry, upsertEncryptedSearchEntries } from "@/lib/encrypted-search-index";
import { getWebSocketReconnectDelay } from "@/lib/reconnect-backoff";
import {
  WS_DISCONNECT_BANNER_GRACE_MS,
  WS_IDLE_TIMEOUT_MS,
  WS_KEEPALIVE_INTERVAL_MS,
  WS_PROBE_TIMEOUT_MS,
  shouldProbeConnection,
} from "@/lib/ws-stability";
import { sendWsEvent } from "@/lib/ws-send";
import { playSoundpadEffect } from "@/lib/soundpad-effects";
import { normalizeSharedMediaURL, type SharedMediaQueueItem, type SharedMediaState } from "@/lib/shared-media-types";
import type { SessionData } from "@/lib/app-types";
import type { ClientSettings } from "@/components/SettingsModal";
import type { BoardStroke, WbElement } from "@/components/WhiteboardModal";

export interface ServerMetricsState {
  version?: string;
  uptime_sec: number;
  goroutines: number;
  num_cpu: number;
  alloc_mb: number;
  sys_mb: number;
  ram_available?: boolean;
  ram_used_mb?: number;
  ram_total_mb?: number;
  ram_percent?: number;
  ws_clients: number;
  db_messages: number;
  load_high: boolean;
  ssh_failed_since_boot?: number;
  ssh_failed_total?: number;
  ssh_log_available?: boolean;
  storage_used_bytes?: number;
  storage_quota_bytes?: number;
  active_bots?: number;
  active_mcp_keys?: number;
  fips140_enabled?: boolean;
  sfu_rooms?: number;
  sfu_peers?: number;
  tamagotchi_enabled?: boolean;
}

export interface WbRemoteEventState {
  seq: number;
  type: "upsert" | "delete" | "clear";
  boardId?: string;
  element?: WbElement;
  id?: string;
}

export type WbRemoteCursorsState = Record<
  string,
  { name: string; color: string; boardId: string; x: number; y: number; ts: number }
>;

export interface UseWebSocketConnectionParams {
  session: SessionData | null;
  sessionRef: React.MutableRefObject<SessionData | null>;
  wsRef: React.MutableRefObject<WebSocket | null>;
  wsConnected: boolean;
  setWsConnected: React.Dispatch<React.SetStateAction<boolean>>;
  forceReconnectRef: React.MutableRefObject<(() => void) | null>;
  activeChannelRef: React.MutableRefObject<string>;
  messagesRef: React.MutableRefObject<ChatMessage[]>;
  membersRef: React.MutableRefObject<Member[]>;
  isAtBottomRef: React.MutableRefObject<boolean>;
  feedRef: React.MutableRefObject<HTMLDivElement | null>;
  clientSettingsRef: React.MutableRefObject<ClientSettings>;
  persistSession: (s: SessionData | null) => void;
  apiFetch: (path: string, opts?: RequestInit, tok?: string) => Promise<Record<string, unknown>>;
  syncRoomKeys: (sess: SessionData) => Promise<void>;
  refreshMembers: (tok?: string) => Promise<void>;
  refreshChannels: (tok?: string) => Promise<void>;
  decodeWireMessage: (raw: Record<string, unknown>, bundle: UserKeyBundle) => ChatMessage | null;
  loadChannelMessages: (
    channelId: string,
    cursorSeq?: number,
    tok?: string,
    direction?: "older" | "newer",
  ) => Promise<void>;
  sendChannelRead: (channelId: string, upToSeq: number) => void;
  syncVisibleReadReceipts: () => void;
  restoreOutboxForUser: (userId: string) => void;
  flushOutbox: (ws: WebSocket | null) => void;
  markMessageDelivered: (msgId: string, seq?: number) => void;
  reconcileDeliveredMessages?: (persisted: Array<{ message_id: string; seq?: number }>) => void;
  markMessageFailed: (msgId: string) => void;
  handleIncomingTyping: (channelId: string, userId: string, active: boolean) => void;
  clearPeerTyping: (channelId: string, userId: string) => void;
  handleIncomingCallSignal: (payload: Record<string, unknown>, sess: SessionData) => void;
  handleIncomingCallClaimed?: (payload: Record<string, unknown>) => void;
  handleIncomingSfuEvent?: (eventType: string, payload: Record<string, unknown>) => void;
  handleIncomingVoiceEvent?: (eventType: string, payload: Record<string, unknown>) => void;
  onWsReconnected?: () => void;
  handleModuleWsEvent?: (eventType: string, payload: Record<string, unknown>) => void;
  isSoundpadEnabledRef?: React.MutableRefObject<boolean>;
  setMessages: React.Dispatch<React.SetStateAction<ChatMessage[]>>;
  setMembers: React.Dispatch<React.SetStateAction<Member[]>>;
  setHasMoreByChannel: React.Dispatch<React.SetStateAction<Record<string, boolean>>>;
  setHasNewerByChannel: React.Dispatch<React.SetStateAction<Record<string, boolean>>>;
  setUnreadBelow: React.Dispatch<React.SetStateAction<number>>;
  setUnreadByChannel: React.Dispatch<React.SetStateAction<Record<string, number>>>;
  setReadUpToByChannelPeer: React.Dispatch<React.SetStateAction<Record<string, Record<string, number>>>>;
  setAllFilesDeleted: React.Dispatch<React.SetStateAction<boolean>>;
  setDeletedBlobIds: React.Dispatch<React.SetStateAction<Set<string>>>;
  setSharedMedia: React.Dispatch<React.SetStateAction<SharedMediaState | null>>;
  setShowMediaPlayer: React.Dispatch<React.SetStateAction<boolean>>;
  setIncomingStroke: React.Dispatch<React.SetStateAction<BoardStroke | null>>;
  setBoardClearSignal: React.Dispatch<React.SetStateAction<number>>;
  setWbRemoteEvent: React.Dispatch<React.SetStateAction<WbRemoteEventState | null>>;
  setWbRemoteCursors: React.Dispatch<React.SetStateAction<WbRemoteCursorsState>>;
  setKanbanSyncNonce: React.Dispatch<React.SetStateAction<number>>;
  setPeeActive: React.Dispatch<React.SetStateAction<boolean>>;
  setDoodooActive: React.Dispatch<React.SetStateAction<boolean>>;
  setMegadoodooActive: React.Dispatch<React.SetStateAction<boolean>>;
  setGoydaActive: React.Dispatch<React.SetStateAction<boolean>>;
}

/**
 * Maintains the WebSocket lifecycle, reconnect backoff, keepalive probing, presence/idle tracking, and dispatch.
 */
export function useWebSocketConnection(params: UseWebSocketConnectionParams) {
  const {
    session,
    sessionRef,
    wsRef,
    wsConnected,
    setWsConnected,
    forceReconnectRef,
    activeChannelRef,
    messagesRef,
    membersRef,
    isAtBottomRef,
    feedRef,
    clientSettingsRef,
    persistSession,
    apiFetch,
    syncRoomKeys,
    refreshMembers,
    refreshChannels,
    decodeWireMessage,
    loadChannelMessages,
    sendChannelRead,
    syncVisibleReadReceipts,
    restoreOutboxForUser,
    flushOutbox,
    markMessageDelivered,
    reconcileDeliveredMessages,
    markMessageFailed,
    handleIncomingTyping,
    clearPeerTyping,
    handleIncomingCallSignal,
    handleIncomingCallClaimed,
    handleIncomingSfuEvent,
    handleIncomingVoiceEvent,
    onWsReconnected,
    handleModuleWsEvent,
    isSoundpadEnabledRef,
    setMessages,
    setMembers,
    setHasMoreByChannel,
    setHasNewerByChannel,
    setUnreadBelow,
    setUnreadByChannel,
    setReadUpToByChannelPeer,
    setAllFilesDeleted,
    setDeletedBlobIds,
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
  } = params;

  const [showReconnectingBanner, setShowReconnectingBanner] = useState(false);
  const [pingMs, setPingMs] = useState<number>(0);
  const [serverMetrics, setServerMetrics] = useState<ServerMetricsState | null>(null);
  const [myPresenceStatus, setMyPresenceStatus] = useState<"online" | "idle" | "dnd">("online");

  const myPresenceStatusRef = useRef<"online" | "idle" | "dnd">("online");
  const hydratedPresenceRef = useRef(false);
  const lastWsPongRef = useRef<number>(Date.now());
  const lastWsProbeRef = useRef<number>(0);
  const wbSeqRef = useRef(0);

  useEffect(() => {
    myPresenceStatusRef.current = myPresenceStatus;
  }, [myPresenceStatus]);

  useEffect(() => {
    if (!session) {
      hydratedPresenceRef.current = false;
    }
  }, [session]);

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

  useEffect(() => {
    if (!wsConnected || !session) return;
    const registerFcm = async () => {
      const bridge = getAndroidBridge();
      const tok = bridge?.getFcmToken?.();
      if (!tok) return false;
      const installationId = bridge?.getInstallationId?.() || "";
      try {
        const res = await fetch("/api/push/register", {
          method: "POST",
          headers: {
            "Content-Type": "application/json",
            Authorization: `Bearer ${session.token}`,
          },
          body: JSON.stringify({
            fcm_token: tok,
            platform: "android",
            ...(installationId ? { installation_id: installationId } : {}),
          }),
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

  useEffect(() => {
    if (!wsConnected) return;
    const sendFocus = () => {
      const visible = !document.hidden;
      sendWsEvent(wsRef.current, "client.focus", { active: visible });
      if (visible && activeChannelRef.current) {
        requestAnimationFrame(() => {
          syncVisibleReadReceipts();
        });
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
  }, [activeChannelRef, syncVisibleReadReceipts, wsConnected, wsRef]);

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
      } catch {}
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
            const metrics = (await res.json()) as ServerMetricsState;
            if (alive && !controller.signal.aborted) setServerMetrics(metrics);
            return;
          }
        } catch {}
        if (!controller.signal.aborted) await pollHealth(controller.signal);
      } finally {
        if (request === controller) request = null;
        if (alive && !document.hidden && generation === visibilityGeneration) {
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

  const wsHandlersRef = useRef({
    apiFetch,
    clearPeerTyping,
    decodeWireMessage,
    flushOutbox,
    handleIncomingCallSignal,
    handleIncomingCallClaimed,
    handleIncomingSfuEvent,
    handleIncomingTyping,
    handleIncomingVoiceEvent,
    onWsReconnected,
    handleModuleWsEvent,
    loadChannelMessages,
    markMessageDelivered,
    markMessageFailed,
    persistSession,
    reconcileDeliveredMessages,
    refreshChannels,
    refreshMembers,
    restoreOutboxForUser,
    sendChannelRead,
    syncVisibleReadReceipts,
    syncRoomKeys,
  });
  wsHandlersRef.current = {
    apiFetch,
    clearPeerTyping,
    decodeWireMessage,
    flushOutbox,
    handleIncomingCallSignal,
    handleIncomingCallClaimed,
    handleIncomingSfuEvent,
    handleIncomingTyping,
    handleIncomingVoiceEvent,
    onWsReconnected,
    handleModuleWsEvent,
    loadChannelMessages,
    markMessageDelivered,
    markMessageFailed,
    persistSession,
    reconcileDeliveredMessages,
    refreshChannels,
    refreshMembers,
    restoreOutboxForUser,
    sendChannelRead,
    syncVisibleReadReceipts,
    syncRoomKeys,
  };

  useEffect(() => {
    if (!session) return;
    requestNotifyPermission();
    wsHandlersRef.current.syncRoomKeys(session).catch(() => {});
    wsHandlersRef.current.refreshMembers(session.token).catch(() => {});
    wsHandlersRef.current.refreshChannels(session.token).catch(() => {});
    wsHandlersRef.current.restoreOutboxForUser(session.userId);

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
          wsHandlersRef.current.flushOutbox(ws);
          wsHandlersRef.current.onWsReconnected?.();
          wsHandlersRef.current.loadChannelMessages(activeChannelRef.current, 0, session.token).catch(() => {});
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
              if (mid) wsHandlersRef.current.markMessageDelivered(mid, Number(p.seq || 0));
              break;
            }
            case "msg.rejected":
            case "msg.uncertain": {
              const mid = String(env.id || p.message_id || "");
              if (mid) wsHandlersRef.current.markMessageFailed(mid);
              break;
            }
            case "msg.sync.res": {
              const arr = (p.messages || []) as Record<string, unknown>[];
              const decoded = arr
                .map((r) => wsHandlersRef.current.decodeWireMessage(r, sess.bundle))
                .filter(Boolean) as ChatMessage[];
              setMessages(decoded);
              wsHandlersRef.current.reconcileDeliveredMessages?.(decoded);
              break;
            }
            case "msg.new": {
              const m = wsHandlersRef.current.decodeWireMessage(p, sess.bundle);
              if (m) {
                wsHandlersRef.current.markMessageDelivered(m.message_id, m.seq);
                if (m.sender_user_id !== sess.userId) {
                  wsHandlersRef.current.clearPeerTyping(m.channel_id, m.sender_user_id);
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
                if (sess.kekB64) {
                  void upsertEncryptedSearchEntries(b64uDecode(sess.kekB64), [
                    {
                      message_id: m.message_id,
                      channel_id: m.channel_id,
                      sender_user_id: m.sender_user_id,
                      created_at: m.created_at,
                      text: m.text,
                      file_name: m.file_name,
                    },
                  ]).catch(() => {});
                }
                const isMentioned =
                  m.sender_user_id !== sess.userId && textMentionsUser(m.text, sess.username);
                if (m.channel_id === activeChannelRef.current) {
                  if (m.sender_user_id === sess.userId || isAtBottomRef.current) {
                    setTimeout(() => {
                      const feed = feedRef.current;
                      if (feed) {
                        const useSmooth =
                          typeof document !== "undefined" &&
                          document.documentElement.dataset.smoothScroll === "true" &&
                          !window.matchMedia?.("(prefers-reduced-motion: reduce)")?.matches;
                        if (typeof feed.scrollTo === "function") {
                          try {
                            feed.scrollTo({
                              top: feed.scrollHeight,
                              behavior: useSmooth ? "smooth" : ("instant" as ScrollBehavior),
                            });
                          } catch {
                            feed.scrollTop = feed.scrollHeight;
                          }
                        } else {
                          feed.scrollTop = feed.scrollHeight;
                        }
                        wsHandlersRef.current.syncVisibleReadReceipts();
                      }
                    }, 20);
                  } else {
                    setUnreadBelow((n) => n + 1);
                  }
                } else if (m.sender_user_id !== sess.userId) {
                  setUnreadByChannel((prev) => ({ ...prev, [m.channel_id]: (prev[m.channel_id] || 0) + 1 }));
                }
                if (m.sender_user_id !== sess.userId) {
                  const isSilent = Boolean(p.silent);
                  const isDnd = myPresenceStatusRef.current === "dnd";
                  const notifyMode = loadChannelNotifyModes()[m.channel_id] || "all";
                  const allowNotify =
                    !isDnd && shouldNotifyForChannelMessage(notifyMode, m.text, sess.username, isSilent);
                  if (allowNotify) {
                    if (clientSettingsRef.current.messageSounds || isMentioned) soundManager.playMessage();
                    if (document.hidden || !document.hasFocus()) {
                      if (isMentioned) {
                        const senderObj = membersRef.current.find((u) => u.user_id === m.sender_user_id);
                        const senderLabel = senderObj?.display_name || senderObj?.username || m.sender_user_id;
                        showBrowserNotification(`Упоминание от ${senderLabel}`, m.text);
                      } else {
                        showBrowserNotification("Новое сообщение в HyperCord", m.text);
                      }
                    }
                  }
                  if (!document.hidden && m.channel_id === activeChannelRef.current && isAtBottomRef.current) {
                    requestAnimationFrame(() => wsHandlersRef.current.syncVisibleReadReceipts());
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
                setMembers((prev) => prev.map((m) => (m.user_id === p.user_id ? { ...m, presence_status: st } : m)));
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
            case "sfu.answer":
            case "sfu.offer":
            case "sfu.ice":
            case "sfu.peer_left":
            case "sfu.error":
              wsHandlersRef.current.handleIncomingSfuEvent?.(env.t, p);
              break;
            case "msg.edit": {
              const id = String(p.message_id || "");
              setMessages((prev) =>
                prev.map((m) => {
                  if (m.message_id !== id) return m;
                  const rkB64 = sess.bundle.room_keys[String(m.key_epoch)];
                  if (!rkB64) return m;
                  try {
                    const body = decryptMessage(
                      b64uDecode(rkB64),
                      m.message_id,
                      m.sender_device_id,
                      m.key_epoch,
                      String(p.ciphertext),
                      String(p.nonce),
                    );
                    const nextText = String(body.text || m.text);
                    if (sess.kekB64) {
                      void upsertEncryptedSearchEntries(b64uDecode(sess.kekB64), [
                        {
                          message_id: m.message_id,
                          channel_id: m.channel_id,
                          sender_user_id: m.sender_user_id,
                          created_at: m.created_at,
                          text: nextText,
                          file_name: m.file_name,
                        },
                      ]).catch(() => {});
                    }
                    return { ...m, text: nextText, edited_at: Number(p.edited_at || 0) };
                  } catch {
                    return m;
                  }
                }),
              );
              break;
            }
            case "msg.delete":
              if (p.message_id) {
                void deleteEncryptedSearchEntry(String(p.message_id)).catch(() => {});
              }
              setMessages((prev) => prev.filter((m) => m.message_id !== p.message_id));
              break;
            case "msg.pin":
              setMessages((prev) =>
                prev.map((m) => (m.message_id === p.message_id ? { ...m, pinned: Boolean(p.pinned) } : m)),
              );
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
                }),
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
                }),
              );
              break;
            }
            case "msg.poll.vote": {
              const mid = String(p.message_id || "");
              if (mid && Array.isArray(p.votes)) {
                setMessages((prev) =>
                  prev.map((m) => (m.message_id === mid ? { ...m, poll_votes: p.votes as PollVote[] } : m)),
                );
              }
              break;
            }
            case "typing": {
              wsHandlersRef.current.handleIncomingTyping(
                String(p.channel_id || ""),
                String(p.user_id || ""),
                Boolean(p.active),
              );
              break;
            }
            case "presence":
              wsHandlersRef.current.refreshMembers(sess.token).catch(() => {});
              break;
            case "presence.snapshot": {
              const selfSt = p.self_status;
              if (selfSt === "online" || selfSt === "idle" || selfSt === "dnd") {
                hydratedPresenceRef.current = true;
                myPresenceStatusRef.current = selfSt;
                setMyPresenceStatus(selfSt);
              }
              wsHandlersRef.current.refreshMembers(sess.token).catch(() => {});
              break;
            }
            case "channel.updated":
              wsHandlersRef.current.refreshChannels(sess.token).catch(() => {});
              break;
            case "user.status":
              setMembers((prev) =>
                prev.map((m) =>
                  m.user_id === p.user_id
                    ? {
                        ...m,
                        status_text: String(p.status_text || ""),
                        status_color: String(p.status_color || "#5865F2"),
                      }
                    : m,
                ),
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
                    : m,
                ),
              );
              break;
            case "fx.trigger":
              // Strict DND: silence Soundpad audio and visual FX notifications completely while in DND.
              if (myPresenceStatusRef.current === "dnd") break;
              if (p.effect === "soundpad" && p.sound_id) {
                if (isSoundpadEnabledRef && !isSoundpadEnabledRef.current) break;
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
                if (!mediaURL || !Number.isFinite(mediaTime) || mediaTime < 0 || mediaTime > 86400) {
                  break;
                }
                const nextQueue = Array.isArray(p.queue) ? (p.queue as SharedMediaQueueItem[]) : undefined;
                setSharedMedia((prev) => ({
                  url: mediaURL,
                  title: String(p.title || mediaURL).slice(0, 512),
                  playing:
                    action === "queue"
                      ? Boolean(prev?.playing)
                      : action === "load" || action === "play" || action === "seek",
                  time: mediaTime,
                  updatedAt: Date.now(),
                  fromUser,
                  queue: nextQueue !== undefined ? nextQueue : prev?.queue || [],
                }));
                setShowMediaPlayer(true);
              }
              break;
            }
            case "room.member_joined":
              if (sess.role === "admin" && p.user_id && p.identity_pubkey) {
                void (async () => {
                  try {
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

                    const keys: Array<{ epoch: number; user_id: unknown; encrypted_room_key: string }> = Object.entries(
                      sess.bundle.room_keys,
                    ).map(([ep, rkB64]) => ({
                      epoch: Number(ep),
                      user_id: p.user_id,
                      encrypted_room_key: sealRoomKey(b64uDecode(rkB64), pub),
                    }));
                    keys.push({ epoch: nextEpoch, user_id: p.user_id, encrypted_room_key: sealRoomKey(newKey, pub) });
                    for (const m of membersRef.current) {
                      if (m.user_id !== p.user_id && m.identity_pubkey) {
                        keys.push({
                          epoch: nextEpoch,
                          user_id: m.user_id,
                          encrypted_room_key: sealRoomKey(newKey, b64uDecode(m.identity_pubkey)),
                        });
                      }
                    }
                    await wsHandlersRef.current.apiFetch(
                      "/api/room/keys",
                      { method: "POST", body: JSON.stringify({ keys }) },
                      sess.token,
                    );
                    // Persist updated admin bundle only AFTER server accepts POST /api/room/keys.
                    wsHandlersRef.current.persistSession({ ...sess, bundle: updatedBundle });
                    const encB = encryptBundle(updatedBundle, b64uDecode(sess.kekB64));
                    await wsHandlersRef.current.apiFetch(
                      "/api/users/me/bundle",
                      {
                        method: "PUT",
                        body: JSON.stringify({ enc_key_bundle: encB, bundle_version: sess.bundleVersion || 1 }),
                      },
                      sess.token,
                    );
                  } catch {}
                })();
              }
              wsHandlersRef.current.refreshMembers(sess.token).catch(() => {});
              break;
            case "room.members_changed":
            case "user.permissions_updated":
              wsHandlersRef.current.refreshMembers(sess.token).catch(() => {});
              break;
            case "room.key_updated":
              wsHandlersRef.current.syncRoomKeys(sess).catch(() => {});
              break;
            case "signal": {
              wsHandlersRef.current.handleIncomingCallSignal(p, sess);
              break;
            }
            case "call.claimed": {
              wsHandlersRef.current.handleIncomingCallClaimed?.(p);
              break;
            }
            case "voice.snapshot":
            case "voice.room_update":
            case "voice.speaking":
            case "voice.key_dist":
            case "voice.key_request":
            case "voice.evicted":
            case "voice.error": {
              wsHandlersRef.current.handleIncomingVoiceEvent?.(env.t, p);
              break;
            }
            case "sfu.track_meta":
            case "sfu.telemetry":
            case "sfu.evicted":
            case "sfu.rejoin_required": {
              wsHandlersRef.current.handleIncomingSfuEvent?.(env.t, p);
              break;
            }
            case "module.updated":
            case "module.event": {
              wsHandlersRef.current.handleModuleWsEvent?.(env.t, p);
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
        try {
          cur.close();
        } catch {}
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

  const changePresenceStatus = useCallback(
    (st: "online" | "idle" | "dnd") => {
      hydratedPresenceRef.current = true;
      myPresenceStatusRef.current = st;
      setMyPresenceStatus(st);
      sendWsEvent(wsRef.current, "presence.status", { status: st });
    },
    [wsRef],
  );

  return {
    wsConnected,
    showReconnectingBanner,
    pingMs,
    serverMetrics,
    myPresenceStatus,
    myPresenceStatusRef,
    changePresenceStatus,
  };
}

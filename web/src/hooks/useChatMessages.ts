"use client";

import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import {
  b64uDecode,
  b64uEncode,
  decryptFileBytes,
  decryptMessage,
  encryptMessage,
  randomBytes,
  safeUUID,
  type UserKeyBundle,
} from "@/lib/crypto";
import { getAndroidBridge } from "@/lib/sound";
import type { ChatMessage, Member, PollData, PollVote, Reaction, TodoCheck } from "@/lib/chat-types";
import { useBoundedChatMessages } from "@/lib/use-bounded-chat-messages";
import { mergeChatHistoryWindow, MAX_CHAT_MESSAGES_PER_CHANNEL } from "@/lib/chat-message-window";
import { captureChatScrollAnchor, restoreChatScrollAnchor } from "@/lib/chat-scroll-anchor";
import {
  FILE_V2_PLAIN_CHUNK_BYTES,
  decryptFileV2Stream,
  decryptFileV2ToBytes,
  fileV2ChunkCount,
  fileV2EncryptedSize,
  isValidFileTransferBlobId,
  readReadableStreamBounded,
  type FileTransferV2Metadata,
} from "@/lib/file-transfer-v2";
import {
  computeTransferPercent,
  prepareImageAttachment,
  uploadFileV3Resumable,
  wrapStreamWithDownloadProgress,
  type FileTransferProgress,
  type ResumableUploadStatus,
} from "@/lib/file-transfer-v3";
import { computeFeedVisibleReadSeq } from "@/lib/viewport-read-receipts";
import { clearEncryptedSearchIndex, upsertEncryptedSearchEntries } from "@/lib/encrypted-search-index";
import { sendWebSocketMessageWithAck, WebSocketDeliveryUncertainError } from "@/lib/ws-message-ack";
import { formatFileMessageText, normalizeAttachmentFileName } from "@/lib/composer-send";
import { hasP2PRoomKeyChanged, sanitizeP2PFilename } from "@/lib/p2p-file-transfer";
import { sendWsEvent } from "@/lib/ws-send";
import type { VirtualizedMessageListHandle } from "@/components/VirtualizedMessageList";
import {
  computeEmojiFingerprint,
  dayKeyFromUnix,
  type Channel,
  type OutboxItem,
  type SessionData,
} from "@/lib/app-types";

const ANDROID_NATIVE_SAVE_MAX_BYTES = 16 * 1024 * 1024;

async function cancelResponseBody(body: ReadableStream<Uint8Array> | null | undefined): Promise<void> {
  if (!body) return;
  try {
    await body.cancel();
  } catch {}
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
      if (next.done) {
        done = true;
        break;
      }
      const take = next.value.subarray(0, maxBytes - total);
      if (take.length) {
        chunks.push(take.slice());
        total += take.length;
      }
      if (take.length !== next.value.length) break;
    }
    const bytes = new Uint8Array(total);
    let offset = 0;
    for (const chunk of chunks) {
      bytes.set(chunk, offset);
      offset += chunk.length;
    }
    const text = new TextDecoder().decode(bytes);
    bytes.fill(0);
    return text;
  } catch {
    return "";
  } finally {
    if (!done) {
      try {
        await reader.cancel();
      } catch {}
    }
    reader.releaseLock();
    for (const chunk of chunks) chunk.fill(0);
  }
}

const useIsomorphicLayoutEffect = typeof window !== "undefined" ? useLayoutEffect : useEffect;

function scrollElementInstant(el: HTMLElement | null, top: number) {
  if (!el) return;
  if (typeof el.scrollTo === "function") {
    try {
      el.scrollTo({ top, behavior: "instant" as ScrollBehavior });
      return;
    } catch {}
  }
  el.scrollTop = top;
}

function shouldUseSmoothScroll(): boolean {
  if (typeof document === "undefined" || typeof window === "undefined") return false;
  if (document.documentElement.dataset.smoothScroll !== "true") return false;
  return !window.matchMedia?.("(prefers-reduced-motion: reduce)")?.matches;
}

function scrollElementToBottomLive(el: HTMLElement | null) {
  if (!el) return;
  const behavior: ScrollBehavior = shouldUseSmoothScroll() ? "smooth" : ("instant" as ScrollBehavior);
  if (typeof el.scrollTo === "function") {
    try {
      el.scrollTo({ top: el.scrollHeight, behavior });
      return;
    } catch {}
  }
  el.scrollTop = el.scrollHeight;
}

interface SavedChannelScroll {
  atBottom?: boolean;
  scrollTop?: number;
  anchorMessageId?: string;
  anchorOffset?: number;
}

function readSavedChannelScroll(channelId: string): SavedChannelScroll | null {
  if (typeof window === "undefined" || !channelId) return null;
  try {
    const raw = localStorage.getItem(`hc_scroll_${channelId}`);
    if (!raw) return null;
    const parsed = JSON.parse(raw) as SavedChannelScroll;
    return parsed && typeof parsed === "object" ? parsed : null;
  } catch {
    return null;
  }
}

export interface UseChatMessagesParams {
  session: SessionData | null;
  sessionRef: React.MutableRefObject<SessionData | null>;
  wsRef: React.MutableRefObject<WebSocket | null>;
  forceReconnectRef: React.MutableRefObject<(() => void) | null>;
  wsConnected: boolean;
  activeChannelId: string;
  setActiveChannelId: React.Dispatch<React.SetStateAction<string>>;
  activeChannelRef: React.MutableRefObject<string>;
  currentRoomKey: { epoch: number; key: Uint8Array } | null;
  currentRoomKeyRef: React.MutableRefObject<{ epoch: number; key: Uint8Array } | null>;
  apiFetch: (path: string, opts?: RequestInit, tok?: string) => Promise<Record<string, unknown>>;
  setCallError: React.Dispatch<React.SetStateAction<string | null>>;
  silentSend: boolean;
  setShowMediaPlayer: React.Dispatch<React.SetStateAction<boolean>>;
  setShowSoundpad: React.Dispatch<React.SetStateAction<boolean>>;
  setShowBoard: React.Dispatch<React.SetStateAction<boolean>>;
  setShowKanban: React.Dispatch<React.SetStateAction<boolean>>;
  setShowFilesDrawer: React.Dispatch<React.SetStateAction<boolean>>;
  setCipherEmojis: React.Dispatch<React.SetStateAction<string[] | null>>;
  onClearComposer: () => void;
  onMessagesLoaded?: (decoded: ChatMessage[]) => void;
  setTypingStateForPeerClear?: never;
}

/**
 * Owns encrypted channel history, bounded message state, file upload/download, receipts, and scrolling.
 */
export function useChatMessages({
  session,
  sessionRef,
  wsRef,
  forceReconnectRef,
  wsConnected,
  activeChannelId,
  setActiveChannelId,
  activeChannelRef,
  currentRoomKey,
  currentRoomKeyRef,
  apiFetch,
  setCallError,
  silentSend,
  setShowMediaPlayer,
  setShowSoundpad,
  setShowBoard,
  setShowKanban,
  setShowFilesDrawer,
  setCipherEmojis,
  onClearComposer,
  onMessagesLoaded,
}: Omit<UseChatMessagesParams, "setTypingStateForPeerClear">) {
  const [channels, setChannels] = useState<Channel[]>([]);
  const [members, setMembers] = useState<Member[]>([]);
  const membersRef = useRef<Member[]>(members);
  membersRef.current = members;

  const { messages, messagesRef, setMessages, setRawMessages } = useBoundedChatMessages<ChatMessage>(activeChannelRef);

  const [replyingTo, setReplyingTo] = useState<ChatMessage | null>(null);
  const [editingMsg, setEditingMsg] = useState<ChatMessage | null>(null);
  const [highlightedId, setHighlightedId] = useState<string | null>(null);
  const [hasMoreByChannel, setHasMoreByChannel] = useState<Record<string, boolean>>({});
  const [hasNewerByChannel, setHasNewerByChannel] = useState<Record<string, boolean>>({});
  const [loadingOlder, setLoadingOlder] = useState(false);
  const [loadingNewer, setLoadingNewer] = useState(false);
  const [initialLoading, setInitialLoading] = useState(true);
  const [uploadingFile, setUploadingFile] = useState(false);
  const [activeUploadProgress, setActiveUploadProgress] = useState<FileTransferProgress | null>(null);
  const [fileTransfers, setFileTransfers] = useState<Record<string, FileTransferProgress>>({});
  const [unreadBelow, setUnreadBelow] = useState(0);
  const [isAtBottom, setIsAtBottom] = useState(true);
  const [unreadByChannel, setUnreadByChannel] = useState<Record<string, number>>({});
  const [deletedBlobIds, setDeletedBlobIds] = useState<Set<string>>(() => new Set());
  const [allFilesDeleted, setAllFilesDeleted] = useState(false);
  const [readUpToByChannelPeer, setReadUpToByChannelPeer] = useState<Record<string, Record<string, number>>>({});

  const lastSentReadSeqRef = useRef<Record<string, number>>({});
  const historyLoadsRef = useRef(new Set<string>());
  const needInitialScrollRef = useRef(true);
  const prevChannelIdRef = useRef<string>(activeChannelId);
  const restoringScrollRef = useRef(false);
  const suppressScrollSaveUntilRef = useRef(0);
  const isAtBottomRef = useRef(true);
  const feedRef = useRef<HTMLDivElement | null>(null);
  const feedContentRef = useRef<HTMLDivElement | null>(null);
  const virtualizedMessageListRef = useRef<VirtualizedMessageListHandle | null>(null);
  const messagesEndRef = useRef<HTMLDivElement | null>(null);
  const msgRefs = useRef<Record<string, HTMLDivElement | null>>({});

  useEffect(() => {
    try {
      if (activeChannelId) localStorage.setItem("hc_last_channel_id", activeChannelId);
    } catch {}
  }, [activeChannelId]);

  useEffect(() => {
    const content = feedContentRef.current;
    if (!content || typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(() => {
      if (isAtBottomRef.current && feedRef.current) {
        scrollElementInstant(feedRef.current, feedRef.current.scrollHeight);
      }
    });
    ro.observe(content);
    return () => {
      ro.disconnect();
    };
  }, [session, activeChannelId]);

  const restoreChannelScrollInstant = useCallback(
    (channelId: string) => {
      const feed = feedRef.current;
      if (!feed) return;
      restoringScrollRef.current = true;
      // Suppress synthetic scroll events fired by layout/DM CSS grid-template-columns transition (~165ms)
      suppressScrollSaveUntilRef.current = (typeof performance !== "undefined" ? performance.now() : Date.now()) + 260;
      const releaseRestore = () => {
        if (typeof requestAnimationFrame === "function") {
          requestAnimationFrame(() => {
            restoringScrollRef.current = false;
          });
        } else {
          restoringScrollRef.current = false;
        }
      };

      const saved = readSavedChannelScroll(channelId);
      if (saved && saved.atBottom === false) {
        let targetTop: number | null = null;
        if (saved.anchorMessageId && msgRefs.current[saved.anchorMessageId]) {
          const node = msgRefs.current[saved.anchorMessageId]!;
          const feedRect = feed.getBoundingClientRect();
          const nodeRect = node.getBoundingClientRect();
          targetTop = Math.max(0, feed.scrollTop + (nodeRect.top - feedRect.top) - (saved.anchorOffset || 0));
        } else if (typeof saved.scrollTop === "number") {
          targetTop = Math.max(0, saved.scrollTop);
        }
        if (targetTop !== null) {
          const maxScroll = Math.max(0, feed.scrollHeight - feed.clientHeight);
          const clampedTop = Math.min(targetTop, maxScroll);
          scrollElementInstant(feed, clampedTop);
          const nowAtBottom = maxScroll - clampedTop <= 48;
          isAtBottomRef.current = nowAtBottom;
          setIsAtBottom(nowAtBottom);
          if (nowAtBottom) setUnreadBelow(0);
          releaseRestore();
          return;
        }
      }
      scrollElementInstant(feed, feed.scrollHeight);
      isAtBottomRef.current = true;
      setIsAtBottom(true);
      setUnreadBelow(0);
      releaseRestore();
    },
    [],
  );

  const activeChannelMsgCount = useMemo(
    () => messages.reduce((acc, m) => (m.channel_id === activeChannelId ? acc + 1 : acc), 0),
    [messages, activeChannelId],
  );

  // Use layout effect so channel/DM switch detection & scroll positioning run synchronously BEFORE browser paint!
  useIsomorphicLayoutEffect(() => {
    if (!session) {
      needInitialScrollRef.current = true;
      prevChannelIdRef.current = activeChannelId;
      lastSentReadSeqRef.current = {};
      return;
    }
    if (prevChannelIdRef.current !== activeChannelId) {
      prevChannelIdRef.current = activeChannelId;
      activeChannelRef.current = activeChannelId;
      needInitialScrollRef.current = true;
      suppressScrollSaveUntilRef.current = (typeof performance !== "undefined" ? performance.now() : Date.now()) + 260;
    }
    if (needInitialScrollRef.current && !initialLoading && feedRef.current) {
      restoreChannelScrollInstant(activeChannelId);
      needInitialScrollRef.current = false;
    }
  }, [session, activeChannelId, activeChannelRef, initialLoading, activeChannelMsgCount, restoreChannelScrollInstant]);

  useEffect(() => {
    const vv = typeof window !== "undefined" ? window.visualViewport : null;
    if (!vv) return;
    const onResize = () => {
      if (isAtBottomRef.current && feedRef.current) {
        scrollElementInstant(feedRef.current, feedRef.current.scrollHeight);
      }
    };
    vv.addEventListener("resize", onResize);
    return () => vv.removeEventListener("resize", onResize);
  }, []);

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

  const sendChannelRead = useCallback(
    (channelId: string, upToSeq: number) => {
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
          }),
        );
      } catch {}
    },
    [wsRef],
  );

  const syncVisibleReadReceipts = useCallback(() => {
    if (!wsConnected || typeof document === "undefined" || document.hidden) return;
    const chId = activeChannelRef.current;
    if (!chId) return;
    const visibleSeq = computeFeedVisibleReadSeq(feedRef.current);
    if (visibleSeq > 0) {
      sendChannelRead(chId, visibleSeq);
    }
  }, [activeChannelRef, sendChannelRead, wsConnected]);

  useEffect(() => {
    if (!wsConnected || typeof document === "undefined" || document.hidden) return;
    const raf = requestAnimationFrame(() => {
      syncVisibleReadReceipts();
    });
    return () => cancelAnimationFrame(raf);
  }, [messages, activeChannelId, wsConnected, syncVisibleReadReceipts]);

  const refreshMembers = useCallback(
    async (tok?: string) => {
      const res = await apiFetch("/api/room/members", {}, tok);
      const list = (res.members || []) as Member[];
      setMembers(list);
    },
    [apiFetch],
  );

  const refreshChannels = useCallback(
    async (tok?: string) => {
      const res = await apiFetch("/api/channels", {}, tok);
      setChannels((res.channels || []) as Channel[]);
    },
    [apiFetch],
  );

  const decodeWireMessage = useCallback((raw: Record<string, unknown>, bundle: UserKeyBundle): ChatMessage | null => {
    if (raw.deleted) return null;
    const epoch = Number(raw.key_epoch || 1);
    const rkB64 = bundle.room_keys[String(epoch)];
    let text = `[Зашифровано: эпоха ${epoch}]`;
    let reply_to: string | undefined;
    let thread_root_id: string | undefined;
    let poll: PollData | undefined;
    let file_blob_id: string | undefined;
    let file_name: string | undefined;
    let file_size: number | undefined;
    let file_width: number | undefined;
    let file_height: number | undefined;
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
        if (body.thread_root_id) thread_root_id = String(body.thread_root_id);
        if (body.poll && typeof body.poll === "object") {
          const pObj = body.poll as Record<string, unknown>;
          if (typeof pObj.question === "string" && Array.isArray(pObj.options)) {
            poll = {
              question: pObj.question,
              options: pObj.options.map((o) => String(o)),
              multi: Boolean(pObj.multi),
            };
          }
        }
        if (body.file_blob_id) file_blob_id = String(body.file_blob_id);
        if (body.file_name) file_name = String(body.file_name);
        if (body.file_size !== undefined && body.file_size !== null) {
          const parsedSize = body.file_size;
          file_size =
            typeof parsedSize === "number" && Number.isSafeInteger(parsedSize) && parsedSize >= 0 ? parsedSize : -1;
        }
        if (typeof body.file_width === "number" && Number.isFinite(body.file_width) && body.file_width > 0) {
          file_width = Math.round(body.file_width);
        }
        if (typeof body.file_height === "number" && Number.isFinite(body.file_height) && body.file_height > 0) {
          file_height = Math.round(body.file_height);
        }
        if (body.file_key) file_key = String(body.file_key);
        if (body.file_encryption_version !== undefined && body.file_encryption_version !== null) {
          const parsedVersion = body.file_encryption_version;
          file_encryption_version =
            typeof parsedVersion === "number" && Number.isSafeInteger(parsedVersion) ? parsedVersion : -1;
        }
        if (body.file_id !== undefined && body.file_id !== null) {
          file_id = typeof body.file_id === "string" ? body.file_id : "";
        }
        if (body.file_chunk_size !== undefined && body.file_chunk_size !== null) {
          const parsedChunkSize = body.file_chunk_size;
          file_chunk_size =
            typeof parsedChunkSize === "number" && Number.isSafeInteger(parsedChunkSize) ? parsedChunkSize : -1;
        }
        if (body.file_chunk_count !== undefined && body.file_chunk_count !== null) {
          const parsedChunkCount = body.file_chunk_count;
          file_chunk_count =
            typeof parsedChunkCount === "number" && Number.isSafeInteger(parsedChunkCount) ? parsedChunkCount : -1;
        }
      } catch {
        text = "[Ошибка расшифровки]";
      }
    }

    return {
      seq: Number(raw.seq || 0),
      message_id: String(raw.message_id),
      channel_id: String(raw.channel_id || "general"),
      sender_user_id: raw.sender_user_id ? String(raw.sender_user_id) : "",
      sender_device_id: String(raw.sender_device_id || ""),
      key_epoch: epoch,
      is_system: Boolean(raw.is_system),
      system_type: typeof raw.system_type === "string" && raw.system_type ? raw.system_type : undefined,
      text,
      reply_to,
      thread_root_id,
      poll,
      poll_votes: Array.isArray(raw.poll_votes) ? (raw.poll_votes as PollVote[]) : undefined,
      file_blob_id,
      file_name,
      file_size,
      file_width,
      file_height,
      file_key,
      file_encryption_version,
      file_id,
      file_chunk_size,
      file_chunk_count,
      created_at: Number(raw.created_at || 0),
      edited_at: raw.edited_at ? Number(raw.edited_at) : undefined,
      pinned: Boolean(raw.pinned),
      reactions: Array.isArray(raw.reactions) ? (raw.reactions as Reaction[]) : undefined,
      todo_checks: Array.isArray(raw.todo_checks) ? (raw.todo_checks as TodoCheck[]) : undefined,
    };
  }, []);

  const toggleTodoItem = useCallback(
    (messageId: string, itemIndex: number, done: boolean) => {
      sendWsEvent(wsRef.current, "msg.todo.toggle", {
        message_id: messageId,
        item_idx: itemIndex,
        done,
      });
    },
    [wsRef],
  );

  const toggleReaction = useCallback(
    (messageId: string, emoji: string) => {
      sendWsEvent(wsRef.current, "msg.react", { message_id: messageId, emoji });
    },
    [wsRef],
  );

  const loadChannelMessages = useCallback(
    async (channelId: string, cursorSeq = 0, tok?: string, direction: "older" | "newer" = "older") => {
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
      const scrollAnchor = requestDirection === "older" ? captureChatScrollAnchor(feed) : null;
      try {
        const cursorParam = requestDirection === "newer" ? "after_seq" : "before_seq";
        const res = await apiFetch(
          `/api/messages?channel_id=${encodeURIComponent(channelId)}&${cursorParam}=${cursorSeq}&limit=50`,
          {},
          tok,
        );
        const arr = (res.messages || []) as Record<string, unknown>[];
        const decoded = arr.map((r) => decodeWireMessage(r, sess.bundle)).filter(Boolean) as ChatMessage[];
        if (decoded.length > 0) {
          onMessagesLoaded?.(decoded);
        }
        if (decoded.length > 0 && sess.kekB64) {
          void upsertEncryptedSearchEntries(
            b64uDecode(sess.kekB64),
            decoded.map((m) => ({
              message_id: m.message_id,
              channel_id: m.channel_id,
              sender_user_id: m.sender_user_id,
              created_at: m.created_at,
              text: m.text,
              file_name: m.file_name,
            })),
          ).catch(() => {});
        }
        const pollMsgs = decoded.filter((m) => Boolean(m.poll) || m.text.startsWith("📊POLL:::"));
        if (pollMsgs.length > 0) {
          void Promise.all(
            pollMsgs.map(async (pm) => {
              try {
                const vRes = await apiFetch(`/api/messages/${encodeURIComponent(pm.message_id)}/poll-votes`, {}, tok);
                if (Array.isArray(vRes.votes)) {
                  setRawMessages((prev) =>
                    prev.map((x) =>
                      x.message_id === pm.message_id ? { ...x, poll_votes: vRes.votes as PollVote[] } : x,
                    ),
                  );
                }
              } catch {}
            }),
          );
        }
        const mode = isPagination ? requestDirection : "latest";
        const existingChannelMessages = messagesRef.current.filter((message) => message.channel_id === channelId);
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
            restoreChatScrollAnchor(feedRef.current, scrollAnchor, (messageId) => msgRefs.current[messageId]);
          });
        } else if (requestDirection === "newer" && isPagination) {
          setHasNewerByChannel((prev) => ({ ...prev, [channelId]: Boolean(res.has_more) }));
          if (projectedWindow.trimmedOlder) {
            setHasMoreByChannel((prev) => ({ ...prev, [channelId]: true }));
          }
          requestAnimationFrame(() => {
            if (feedRef.current) {
              scrollElementInstant(feedRef.current, feedRef.current.scrollHeight);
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
            if (activeChannelRef.current === channelId) {
              restoreChannelScrollInstant(channelId);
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
    [apiFetch, decodeWireMessage, messagesRef, sessionRef, setRawMessages],
  );

  const sendTextMessage = useCallback(
    async (
      textToSend: string,
      outboxDeps: {
        outboxRef: React.MutableRefObject<OutboxItem[]>;
        persistOutbox: (items: OutboxItem[]) => void;
        sendOutboxItemOverWs: (ws: WebSocket | null, item: OutboxItem) => void;
      },
    ) => {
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
        onClearComposer();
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
      let pollPayload: PollData | undefined;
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
      if (trimmed.startsWith("/poll ")) {
        const rawBody = trimmed.slice(6).trim();
        const parts = rawBody.split(/\s*\|\s*|\n/).map((s) => s.trim()).filter(Boolean);
        if (parts.length >= 3) {
          const question = parts[0];
          const options = parts.slice(1, 11);
          pollPayload = { question, options, multi: false };
          finalText = `📊POLL:::${question}:::${options.join("|||")}`;
        } else {
          setCallError("Формат опроса: /poll Вопрос | Вариант 1 | Вариант 2");
          return;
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
        const editBody: Record<string, unknown> = {
          text: finalText,
          ...(editingMsg.reply_to ? { reply_to: editingMsg.reply_to } : {}),
          ...(editingMsg.thread_root_id ? { thread_root_id: editingMsg.thread_root_id } : {}),
          ...(editingMsg.poll ? { poll: editingMsg.poll } : {}),
          ...(editingMsg.file_blob_id
            ? {
                file_blob_id: editingMsg.file_blob_id,
                file_name: editingMsg.file_name,
                file_size: editingMsg.file_size,
                ...(editingMsg.file_width && editingMsg.file_height
                  ? { file_width: editingMsg.file_width, file_height: editingMsg.file_height }
                  : {}),
                file_key: editingMsg.file_key,
                file_encryption_version: editingMsg.file_encryption_version,
                file_id: editingMsg.file_id,
                file_chunk_size: editingMsg.file_chunk_size,
                file_chunk_count: editingMsg.file_chunk_count,
              }
            : {}),
        };
        const { ciphertext, nonce } = encryptMessage(
          b64uDecode(epochKeyB64),
          editingMsg.message_id,
          editingMsg.sender_device_id || session.deviceId,
          editingMsg.key_epoch,
          editBody,
        );
        if (!sendWsEvent(wsRef.current, "msg.edit", { message_id: editingMsg.message_id, ciphertext, nonce })) {
          forceReconnectRef.current?.();
          alert("Нет соединения с сервером. Попробуйте сохранить чуть позже.");
          return;
        }
        setMessages((prev) =>
          prev.map((m) =>
            m.message_id === editingMsg.message_id
              ? { ...m, text: finalText, edited_at: Math.floor(Date.now() / 1000) }
              : m,
          ),
        );
        setEditingMsg(null);
        return;
      }

      const msgId = safeUUID();
      const nowSec = Math.floor(Date.now() / 1000);
      const { ciphertext, nonce } = encryptMessage(currentRoomKey.key, msgId, session.deviceId, currentRoomKey.epoch, {
        text: finalText,
        ...(replyingTo ? { reply_to: replyingTo.message_id } : {}),
        ...(pollPayload ? { poll: pollPayload } : {}),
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
      outboxDeps.persistOutbox([...outboxDeps.outboxRef.current, outboxItem]);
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
          poll: pollPayload,
          poll_votes: pollPayload ? [] : undefined,
          created_at: nowSec,
          silent: isSilentMsg,
          delivery_status: "sending",
        },
      ]);
      const ws = wsRef.current;
      if (!ws || ws.readyState !== WebSocket.OPEN) {
        forceReconnectRef.current?.();
      }
      outboxDeps.sendOutboxItemOverWs(ws, outboxItem);
      setReplyingTo(null);
      setTimeout(() => scrollElementToBottomLive(feedRef.current), 40);
    },
    [
      activeChannelId,
      currentRoomKey,
      editingMsg,
      forceReconnectRef,
      messagesRef,
      onClearComposer,
      replyingTo,
      session,
      setCallError,
      setCipherEmojis,
      setMessages,
      setShowBoard,
      setShowKanban,
      setShowMediaPlayer,
      setShowSoundpad,
      silentSend,
      wsRef,
    ],
  );

  const votePoll = useCallback(
    async (messageId: string, optionIdx: number) => {
      if (!session) return;
      const target = messagesRef.current.find((m) => m.message_id === messageId);
      const multi = Boolean(target?.poll?.multi);
      try {
        const res = await apiFetch(
          `/api/messages/${encodeURIComponent(messageId)}/poll-votes`,
          {
            method: "POST",
            body: JSON.stringify({ option_idx: optionIdx, multi }),
          },
          session.token,
        );
        if (Array.isArray(res.votes)) {
          setMessages((prev) =>
            prev.map((m) => (m.message_id === messageId ? { ...m, poll_votes: res.votes as PollVote[] } : m)),
          );
        }
      } catch {}
    },
    [apiFetch, messagesRef, session, setMessages],
  );

  const sendThreadReply = useCallback(
    async (
      rootMessageId: string,
      textToSend: string,
      outboxDeps: {
        outboxRef: React.MutableRefObject<OutboxItem[]>;
        persistOutbox: (items: OutboxItem[]) => void;
        sendOutboxItemOverWs: (ws: WebSocket | null, item: OutboxItem) => void;
      },
    ) => {
      const trimmed = textToSend.trim();
      if (!trimmed || !session || !currentRoomKey) return;
      const rootMsg = messagesRef.current.find((m) => m.message_id === rootMessageId);
      const targetCh = rootMsg?.channel_id || activeChannelId;
      const msgId = safeUUID();
      const nowSec = Math.floor(Date.now() / 1000);
      const { ciphertext, nonce } = encryptMessage(currentRoomKey.key, msgId, session.deviceId, currentRoomKey.epoch, {
        text: trimmed,
        reply_to: rootMessageId,
        thread_root_id: rootMessageId,
      });
      const outboxItem: OutboxItem = {
        message_id: msgId,
        channel_id: targetCh,
        key_epoch: currentRoomKey.epoch,
        ciphertext,
        nonce,
        silent: silentSend,
        text: trimmed,
        reply_to: rootMessageId,
        created_at: nowSec,
        sender_user_id: session.userId,
        sender_device_id: session.deviceId,
      };
      outboxDeps.persistOutbox([...outboxDeps.outboxRef.current, outboxItem]);
      setMessages((prev) => [
        ...prev,
        {
          seq: 0,
          message_id: msgId,
          channel_id: targetCh,
          sender_user_id: session.userId,
          sender_device_id: session.deviceId,
          key_epoch: currentRoomKey.epoch,
          text: trimmed,
          reply_to: rootMessageId,
          thread_root_id: rootMessageId,
          created_at: nowSec,
          silent: silentSend,
          delivery_status: "sending",
        },
      ]);
      const ws = wsRef.current;
      if (!ws || ws.readyState !== WebSocket.OPEN) {
        forceReconnectRef.current?.();
      }
      outboxDeps.sendOutboxItemOverWs(ws, outboxItem);
    },
    [activeChannelId, currentRoomKey, forceReconnectRef, messagesRef, session, setMessages, silentSend, wsRef],
  );

  const uploadEncryptedFile = useCallback(
    async (rawFile: File, caption = ""): Promise<boolean> => {
      if (!session || !currentRoomKey) {
        setCallError("Нет активного ключа комнаты для отправки файла.");
        return false;
      }
      const uploadSession = session;
      const roomKey = currentRoomKey;
      const channelId = activeChannelId;
      const replyTargetId = replyingTo?.message_id;
      const isSilentMsg = silentSend;
      const transferId = safeUUID();
      setUploadingFile(true);
      setActiveUploadProgress({
        id: transferId,
        direction: "upload",
        fileName: rawFile.name,
        phase: "compressing",
        loadedBytes: 0,
        totalBytes: rawFile.size,
        percent: 0,
      });
      let fileKey: Uint8Array | undefined;
      let cleanupBlobId: string | undefined;
      try {
        const prepared = await prepareImageAttachment(rawFile);
        const file = prepared.file;
        const normalizedName = normalizeAttachmentFileName(file.name, file.type);
        const messageText = formatFileMessageText(normalizedName, caption);
        setActiveUploadProgress({
          id: transferId,
          direction: "upload",
          fileName: normalizedName,
          phase: "encrypting",
          loadedBytes: 0,
          totalBytes: file.size,
          percent: 0,
        });

        fileKey = randomBytes(32);
        const fileId = safeUUID();
        const chunkCount = fileV2ChunkCount(file.size);
        const encryptedSize = fileV2EncryptedSize(file.size);
        const created = (await apiFetch(
          "/api/files",
          {
            method: "POST",
            body: JSON.stringify({ size: encryptedSize, chunk_count: chunkCount }),
          },
          uploadSession.token,
        )) as { upload_id?: string };
        const uploadId = created.upload_id;
        if (!isValidFileTransferBlobId(uploadId)) {
          throw new Error("Server returned an invalid upload id.");
        }
        cleanupBlobId = uploadId;

        const sendOneChunk = async (chunkIndex: number, packet: Uint8Array) => {
          const response = await fetch(`/api/files/${uploadId}/chunks/${chunkIndex}`, {
            method: "PUT",
            headers: {
              Authorization: `Bearer ${uploadSession.token}`,
              "Content-Type": "application/octet-stream",
            },
            body: packet as unknown as BodyInit,
          });
          if (!response.ok) {
            const detail = await readResponseTextBounded(response, 512);
            throw new Error(`File chunk upload failed (${response.status}): ${detail}`);
          }
        };

        const onChunkProgress = (loadedBytes: number, totalBytes: number) => {
          setActiveUploadProgress({
            id: transferId,
            direction: "upload",
            fileName: normalizedName,
            phase: "uploading",
            loadedBytes,
            totalBytes,
            percent: computeTransferPercent(loadedBytes, totalBytes),
          });
        };

        try {
          await uploadFileV3Resumable(file, fileKey, fileId, new Set(), sendOneChunk, onChunkProgress);
        } catch (firstErr) {
          // Resumable v3 retry with backoff: query received_chunks from server and resume only remaining chunks
          let resumed = false;
          for (const backoffMs of [500, 1500]) {
            await new Promise((r) => setTimeout(r, backoffMs));
            try {
              const statusRes = (await apiFetch(
                `/api/files/${uploadId}/status`,
                { method: "GET" },
                uploadSession.token,
              )) as unknown as ResumableUploadStatus;
              const received = new Set<number>(
                Array.isArray(statusRes?.received_chunks) ? statusRes.received_chunks : [],
              );
              await uploadFileV3Resumable(file, fileKey, fileId, received, sendOneChunk, onChunkProgress);
              resumed = true;
              break;
            } catch {}
          }
          if (!resumed) {
            throw firstErr;
          }
        }

        const completed = (await apiFetch(
          `/api/files/${uploadId}/complete`,
          { method: "POST" },
          uploadSession.token,
        )) as { blob_id?: string };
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
        const { ciphertext, nonce } = encryptMessage(roomKey.key, msgId, uploadSession.deviceId, roomKey.epoch, {
          text: messageText,
          ...(replyTargetId ? { reply_to: replyTargetId } : {}),
          file_blob_id: blobId,
          file_name: normalizedName,
          file_size: file.size,
          ...(prepared.width && prepared.height ? { file_width: prepared.width, file_height: prepared.height } : {}),
          file_key: b64uEncode(fileKey),
          file_encryption_version: 2,
          file_id: fileId,
          file_chunk_size: FILE_V2_PLAIN_CHUNK_BYTES,
          file_chunk_count: chunkCount,
        });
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
              has_file: true,
              ...(isSilentMsg ? { silent: true } : {}),
            },
            msgId,
            15_000,
            uploadSession.deviceId,
            channelId,
          );
        } catch (error) {
          if (error instanceof WebSocketDeliveryUncertainError) {
            cleanupBlobId = undefined;
          }
          throw error;
        }
        cleanupBlobId = undefined;
        setActiveUploadProgress({
          id: transferId,
          direction: "upload",
          fileName: normalizedName,
          phase: "done",
          loadedBytes: file.size,
          totalBytes: file.size,
          percent: 100,
        });
        setTimeout(() => {
          setActiveUploadProgress((cur) => (cur?.id === transferId ? null : cur));
        }, 1800);
        if (replyTargetId) setReplyingTo(null);
        return true;
      } catch (error) {
        if (cleanupBlobId) {
          try {
            await apiFetch(`/api/files/${cleanupBlobId}`, { method: "DELETE" }, uploadSession.token);
          } catch {}
        }
        const msg = error instanceof Error ? error.message : "Не удалось отправить файл.";
        setActiveUploadProgress({
          id: transferId,
          direction: "upload",
          fileName: rawFile.name,
          phase: "error",
          loadedBytes: 0,
          totalBytes: rawFile.size,
          percent: 0,
          error: msg,
        });
        setCallError(msg);
        return false;
      } finally {
        fileKey?.fill(0);
        setUploadingFile(false);
      }
    },
    [
      activeChannelId,
      apiFetch,
      currentRoomKey,
      currentRoomKeyRef,
      forceReconnectRef,
      replyingTo,
      session,
      setCallError,
      silentSend,
      wsRef,
    ],
  );

  const updateFileTransfer = useCallback((msgId: string, progress: FileTransferProgress | null) => {
    setFileTransfers((prev) => {
      if (!progress) {
        if (!(msgId in prev)) return prev;
        const copy = { ...prev };
        delete copy[msgId];
        return copy;
      }
      return { ...prev, [msgId]: progress };
    });
  }, []);

  const fetchDecryptedFile = useCallback(
    async (m: ChatMessage, maxBytes = 256 * 1024 * 1024, trackProgress = false): Promise<Uint8Array | null> => {
      if (!session || !m.file_blob_id || !m.file_key) return null;
      if (!isValidFileTransferBlobId(m.file_blob_id)) {
        throw new Error("Invalid file blob identifier.");
      }
      const fileKey = b64uDecode(m.file_key);
      const fname = m.file_name || "file.bin";
      const totalExpected = m.file_size && m.file_size > 0 ? m.file_size : 0;
      if (trackProgress) {
        updateFileTransfer(m.message_id, {
          id: m.message_id,
          direction: "download",
          fileName: fname,
          phase: "downloading",
          loadedBytes: 0,
          totalBytes: totalExpected,
          percent: 0,
        });
      }
      try {
        const res = await fetch(`/api/files/${m.file_blob_id}`, {
          headers: { Authorization: `Bearer ${session.token}` },
        });
        if (res.status === 404) {
          await cancelResponseBody(res.body);
          setDeletedBlobIds((prev) => new Set(prev).add(m.file_blob_id!));
          if (trackProgress) updateFileTransfer(m.message_id, null);
          return null;
        }
        if (!res.ok || !res.body) {
          await cancelResponseBody(res.body);
          if (trackProgress) {
            updateFileTransfer(m.message_id, {
              id: m.message_id,
              direction: "download",
              fileName: fname,
              phase: "error",
              loadedBytes: 0,
              totalBytes: totalExpected,
              percent: 0,
              error: `HTTP ${res.status}`,
            });
          }
          return null;
        }

        const contentLen = Number(res.headers.get("Content-Length") || 0);
        const progressTotal = contentLen > 0 ? contentLen : totalExpected;
        const bodyStream = trackProgress
          ? wrapStreamWithDownloadProgress(res.body, progressTotal, (loaded, total, pct) => {
              updateFileTransfer(m.message_id, {
                id: m.message_id,
                direction: "download",
                fileName: fname,
                phase: pct >= 100 ? "decrypting" : "downloading",
                loadedBytes: loaded,
                totalBytes: total,
                percent: pct,
              });
            })
          : res.body;

        if (m.file_encryption_version === 2) {
          const metadata: FileTransferV2Metadata = {
            fileId: m.file_id || "",
            fileSize: m.file_size ?? -1,
            chunkCount: m.file_chunk_count ?? -1,
            chunkSize: m.file_chunk_size ?? -1,
          };
          if (metadata.fileSize > maxBytes) {
            await cancelResponseBody(bodyStream);
            if (trackProgress) updateFileTransfer(m.message_id, null);
            return null;
          }
          const plain = await decryptFileV2ToBytes(bodyStream, fileKey, metadata, maxBytes);
          if (trackProgress) {
            updateFileTransfer(m.message_id, {
              id: m.message_id,
              direction: "download",
              fileName: fname,
              phase: "done",
              loadedBytes: plain.byteLength,
              totalBytes: plain.byteLength,
              percent: 100,
            });
            setTimeout(() => updateFileTransfer(m.message_id, null), 2500);
          }
          return plain;
        }
        if (m.file_encryption_version !== undefined && m.file_encryption_version !== 1) {
          await cancelResponseBody(bodyStream);
          throw new Error("Unsupported file encryption version.");
        }
        if (m.file_size !== undefined && m.file_size > maxBytes) {
          await cancelResponseBody(bodyStream);
          if (trackProgress) updateFileTransfer(m.message_id, null);
          return null;
        }
        const expectedEncryptedSize = m.file_size === undefined ? undefined : m.file_size + 40;
        const encrypted = await readReadableStreamBounded(bodyStream, maxBytes + 40, expectedEncryptedSize);
        try {
          const plain = decryptFileBytes(fileKey, encrypted);
          if (m.file_size !== undefined && plain.length !== m.file_size) {
            plain.fill(0);
            throw new Error("Decrypted file size does not match metadata.");
          }
          if (trackProgress) {
            updateFileTransfer(m.message_id, {
              id: m.message_id,
              direction: "download",
              fileName: fname,
              phase: "done",
              loadedBytes: plain.byteLength,
              totalBytes: plain.byteLength,
              percent: 100,
            });
            setTimeout(() => updateFileTransfer(m.message_id, null), 2500);
          }
          return plain;
        } finally {
          encrypted.fill(0);
        }
      } catch (err) {
        if (trackProgress) {
          updateFileTransfer(m.message_id, {
            id: m.message_id,
            direction: "download",
            fileName: fname,
            phase: "error",
            loadedBytes: 0,
            totalBytes: totalExpected,
            percent: 0,
            error: err instanceof Error ? err.message : "Ошибка скачивания",
          });
        }
        throw err;
      } finally {
        fileKey.fill(0);
      }
    },
    [session, updateFileTransfer],
  );

  const saveFileAs = useCallback(
    async (m: ChatMessage) => {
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
            saveBase64File?: (capabilityToken: string, name: string, mime: string, b64: string) => boolean | void;
          })
        | null;
      const nativeDownloadToken = (window as unknown as { __hcNativeDownloadToken?: string }).__hcNativeDownloadToken;

      if (m.file_encryption_version === 2 && typeof pickerWindow.showSaveFilePicker === "function") {
        const fileKey = b64uDecode(m.file_key);
        let writable: SaveWritable | undefined;
        try {
          const handle = await pickerWindow.showSaveFilePicker({ suggestedName: filename });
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
          const totalBytes = Number(response.headers.get("Content-Length") || 0) || (m.file_size ?? 0);
          const trackedStream = wrapStreamWithDownloadProgress(response.body, totalBytes, (loaded, total, pct) => {
            updateFileTransfer(m.message_id, {
              id: m.message_id,
              direction: "download",
              fileName: filename,
              phase: pct >= 100 ? "decrypting" : "downloading",
              loadedBytes: loaded,
              totalBytes: total,
              percent: pct,
            });
          });
          for await (const plain of decryptFileV2Stream(trackedStream, fileKey, metadata)) {
            try {
              await writable.write(plain as unknown as BufferSource);
            } finally {
              plain.fill(0);
            }
          }
          await writable.close();
          writable = undefined;
          updateFileTransfer(m.message_id, {
            id: m.message_id,
            direction: "download",
            fileName: filename,
            phase: "done",
            loadedBytes: m.file_size ?? totalBytes,
            totalBytes: m.file_size ?? totalBytes,
            percent: 100,
          });
          setTimeout(() => updateFileTransfer(m.message_id, null), 2500);
          return;
        } catch (error) {
          try {
            await writable?.abort?.();
          } catch {}
          if ((error as Error)?.name === "AbortError") {
            updateFileTransfer(m.message_id, null);
            return;
          }
          updateFileTransfer(m.message_id, {
            id: m.message_id,
            direction: "download",
            fileName: filename,
            phase: "error",
            loadedBytes: 0,
            totalBytes: m.file_size ?? 0,
            percent: 0,
            error: error instanceof Error ? error.message : "Ошибка скачивания",
          });
          setTimeout(() => updateFileTransfer(m.message_id, null), 4000);
          throw error;
        } finally {
          fileKey.fill(0);
        }
      }

      let handle: SaveHandle | undefined;
      if (typeof pickerWindow.showSaveFilePicker === "function") {
        try {
          handle = await pickerWindow.showSaveFilePicker({ suggestedName: filename });
        } catch (error) {
          if ((error as Error)?.name === "AbortError") return;
          throw error;
        }
      }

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
      const bytes = await fetchDecryptedFile(m, maxBytes, true);
      if (!bytes) {
        if (m.file_size !== undefined && m.file_size > maxBytes) {
          alert(
            `Для скачивания файлов больше ${Math.floor(maxBytes / (1024 * 1024))} МиБ используйте браузер с потоковой записью или нативный клиент.`,
          );
        }
        return;
      }
      try {
        if (androidBridge?.saveBase64File && nativeDownloadToken && bytes.length <= ANDROID_NATIVE_SAVE_MAX_BYTES) {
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
            if (androidBridge.saveBase64File(nativeDownloadToken, filename, "application/octet-stream", encoded) !== false) {
              return;
            }
          } catch {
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

        if (typeof navigator !== "undefined" && typeof navigator.share === "function" && typeof File === "function") {
          try {
            const file = new File([blob], filename, { type: "application/octet-stream" });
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
    },
    [fetchDecryptedFile, session, updateFileTransfer],
  );

  const jumpToMessage = useCallback(
    (id: string, targetChannelId?: string) => {
      const scrollAndHighlight = async () => {
        const scrolled = await virtualizedMessageListRef.current?.scrollToMessage(id);
        if (!scrolled) return false;
        setHighlightedId(id);
        setTimeout(() => setHighlightedId((current) => (current === id ? null : current)), 2000);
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
    },
    [activeChannelRef, loadChannelMessages, setActiveChannelId, setShowFilesDrawer],
  );

  const memberMap = useMemo(() => Object.fromEntries(members.map((m) => [m.user_id, m])), [members]);
  const msgMap = useMemo(() => Object.fromEntries(messages.map((m) => [m.message_id, m])), [messages]);
  const channelMsgs = useMemo(
    () => messages.filter((m) => m.channel_id === activeChannelId),
    [messages, activeChannelId],
  );
  const pinnedMsgs = useMemo(() => channelMsgs.filter((m) => m.pinned), [channelMsgs]);
  const availableDays = useMemo(() => new Set(channelMsgs.map((m) => dayKeyFromUnix(m.created_at))), [channelMsgs]);

  const loadAllFileMessages = useCallback(
    async (channelFilter?: string | null): Promise<ChatMessage[]> => {
      const sess = sessionRef.current;
      if (!sess) return [];
      const params = new URLSearchParams({ limit: "300" });
      if (channelFilter) params.set("channel_id", channelFilter);
      try {
        const res = (await apiFetch(`/api/messages/files?${params.toString()}`, {}, sess.token)) as {
          messages?: Record<string, unknown>[];
        };
        const rawList = Array.isArray(res?.messages) ? res.messages : [];
        const byId = new Map<string, ChatMessage>();
        // Include any locally cached file messages first
        for (const m of messagesRef.current) {
          if (m.file_blob_id && m.file_name && (!channelFilter || m.channel_id === channelFilter)) {
            byId.set(m.message_id, m);
          }
        }
        // Merge & decrypt server file messages across all accessible channels/DMs
        for (const raw of rawList) {
          const decoded = decodeWireMessage(raw, sess.bundle);
          if (decoded && decoded.file_blob_id && decoded.file_name) {
            byId.set(decoded.message_id, { ...decoded, delivery_status: "sent" });
          }
        }
        return Array.from(byId.values()).sort((a, b) => b.created_at - a.created_at);
      } catch {
        return messagesRef.current.filter(
          (m) => m.file_blob_id && m.file_name && (!channelFilter || m.channel_id === channelFilter),
        );
      }
    },
    [apiFetch, decodeWireMessage, messagesRef, sessionRef],
  );

  const readSyncTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const handleFeedScroll = useCallback(() => {
    const feed = feedRef.current;
    const chId = activeChannelRef.current;
    if (!feed || !chId) return;
    const now = typeof performance !== "undefined" ? performance.now() : Date.now();
    if (restoringScrollRef.current || now < suppressScrollSaveUntilRef.current) {
      return;
    }
    const distFromBottom = feed.scrollHeight - feed.scrollTop - feed.clientHeight;
    const atBottom = distFromBottom <= 48;
    isAtBottomRef.current = atBottom;
    setIsAtBottom(atBottom);
    if (atBottom) setUnreadBelow(0);
    // Persist exact scroll position + first visible message anchor for instant channel switch restore
    try {
      let anchorMessageId: string | undefined;
      let anchorOffset = 0;
      if (!atBottom) {
        const containerRect = feed.getBoundingClientRect();
        const nodes = feed.querySelectorAll<HTMLElement>("[data-message-id]");
        for (const node of nodes) {
          const rect = node.getBoundingClientRect();
          if (rect.bottom > containerRect.top + 8) {
            anchorMessageId = node.dataset.messageId || undefined;
            anchorOffset = Math.round(rect.top - containerRect.top);
            break;
          }
        }
      }
      localStorage.setItem(
        `hc_scroll_${chId}`,
        JSON.stringify({ atBottom, scrollTop: Math.round(feed.scrollTop), anchorMessageId, anchorOffset }),
      );
    } catch {}
    // Throttled viewport read receipt sync as user scrolls through unread messages
    if (!readSyncTimerRef.current) {
      readSyncTimerRef.current = setTimeout(() => {
        readSyncTimerRef.current = null;
        syncVisibleReadReceipts();
      }, 150);
    }
  }, [activeChannelRef, syncVisibleReadReceipts]);

  useEffect(() => {
    if (!session || initialLoading || !activeChannelId) return;
    const raf = requestAnimationFrame(() => {
      syncVisibleReadReceipts();
    });
    return () => cancelAnimationFrame(raf);
  }, [activeChannelId, channelMsgs.length, initialLoading, session, syncVisibleReadReceipts]);

  useEffect(() => {
    return () => {
      if (readSyncTimerRef.current) {
        clearTimeout(readSyncTimerRef.current);
        readSyncTimerRef.current = null;
      }
    };
  }, []);

  return {
    channels,
    setChannels,
    members,
    setMembers,
    membersRef,
    messages,
    messagesRef,
    setMessages,
    replyingTo,
    setReplyingTo,
    editingMsg,
    setEditingMsg,
    highlightedId,
    hasMoreByChannel,
    setHasMoreByChannel,
    hasNewerByChannel,
    setHasNewerByChannel,
    loadingOlder,
    loadingNewer,
    initialLoading,
    setInitialLoading,
    uploadingFile,
    activeUploadProgress,
    dismissUploadProgress: useCallback(() => setActiveUploadProgress(null), []),
    fileTransfers,
    unreadBelow,
    setUnreadBelow,
    isAtBottom,
    setIsAtBottom,
    isAtBottomRef,
    unreadByChannel,
    setUnreadByChannel,
    deletedBlobIds,
    setDeletedBlobIds,
    allFilesDeleted,
    setAllFilesDeleted,
    readUpToByChannelPeer,
    setReadUpToByChannelPeer,
    feedRef,
    feedContentRef,
    virtualizedMessageListRef,
    messagesEndRef,
    msgRefs,
    memberMap,
    msgMap,
    channelMsgs,
    pinnedMsgs,
    availableDays,
    refreshMembers,
    refreshChannels,
    decodeWireMessage,
    toggleTodoItem,
    toggleReaction,
    loadChannelMessages,
    loadAllFileMessages,
    handleFeedScroll,
    sendChannelRead,
    syncVisibleReadReceipts,
    sendTextMessage,
    sendThreadReply,
    votePoll,
    clearLocalSearchIndex: clearEncryptedSearchIndex,
    uploadEncryptedFile,
    fetchDecryptedFile,
    saveFileAs,
    jumpToMessage,
  };
}

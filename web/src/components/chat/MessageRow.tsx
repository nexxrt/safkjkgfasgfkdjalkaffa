"use client";

import React, { memo } from "react";
import {
  AlertCircle,
  BellOff,
  Calendar,
  Check,
  CheckCheck,
  Clock,
  Download,
  Edit2,
  MessageSquare,
  Pin,
  Reply,
  SmilePlus,
  Trash2,
} from "lucide-react";
import type { ChatMessage, Member } from "@/lib/chat-types";
import type { FileTransferProgress } from "@/lib/file-transfer-v3";
import { textMentionsUser } from "@/lib/channel-notifications";
import { dayKeyFromUnix, formatBytes, formatDayLabel, isImageName } from "@/lib/app-types";
import { FILE_V2_MAX_PREVIEW_BYTES } from "@/lib/file-transfer-v2";
import { computeGroupReceiptSeq } from "@/lib/message-receipts";
import { ChatMessageBody } from "@/components/ChatMessageBody";
import { ChatMessageReactions } from "@/components/ChatMessageReactions";
import { FileTransferBar, ImageAttachment, MediaAttachment } from "@/components/chat/MediaAttachments";
import type { ContextMenuState } from "@/components/chat/MessageContextMenu";

export interface MessageRowProps {
  message: ChatMessage;
  index: number;
  visibleMessages: readonly ChatMessage[];
  selfUserId: string;
  selfUsername: string;
  selfRole: string;
  sessionToken: string;
  chatMode: "cozy" | "compact";
  highlighted: boolean;
  memberMap: Record<string, Member>;
  msgMap: Record<string, ChatMessage>;
  channelReads: Record<string, number>;
  allFilesDeleted: boolean;
  deletedBlobIds: Set<string>;
  fileTransfer?: FileTransferProgress;
  threadReplyCount?: number;
  recentEmojis: string[];
  msgRefs: React.MutableRefObject<Record<string, HTMLDivElement | null>>;
  longPressTimerRef: React.MutableRefObject<ReturnType<typeof setTimeout> | null>;
  touchStartRef: React.MutableRefObject<{ x: number; y: number; msgId: string } | null>;
  mobileSheetOpenedAtRef: React.MutableRefObject<number>;
  onOpenCalendar: () => void;
  onOpenMobileSheet: (msg: ChatMessage, linkUrl: string | null) => void;
  onReply: (msg: ChatMessage) => void;
  onEdit: (msg: ChatMessage) => void;
  onPin: (messageId: string, pinned: boolean) => void;
  onDelete: (messageId: string) => void;
  onContextMenu: (menu: ContextMenuState) => void;
  onOpenProfile: (member: Member) => void;
  onJumpToMessage: (messageId: string) => void;
  onRetryOutbox: (messageId: string) => void;
  onDeleteOutbox: (messageId: string) => void;
  onTodoToggle: (messageId: string, itemIdx: number, done: boolean) => void;
  onVotePoll?: (messageId: string, optionIdx: number) => void;
  onOpenThread?: (msg: ChatMessage) => void;
  onOpenKanbanTask?: (taskId: string) => void;
  onToggleReaction: (messageId: string, emoji: string) => void;
  onQuickReact: (messageId: string, emoji: string) => void;
  onToggleEmojiPicker: (messageId: string) => void;
  onFetchDecryptedFile: (msg: ChatMessage, maxBytes?: number, trackProgress?: boolean) => Promise<Uint8Array | null>;
  onZoomImage: (url: string) => void;
  onSaveFileAs: (msg: ChatMessage) => void;
}

export const MessageRow = memo(function MessageRow({
  message: m,
  index: idx,
  visibleMessages,
  selfUserId,
  selfUsername,
  selfRole,
  sessionToken,
  chatMode,
  highlighted,
  memberMap,
  msgMap,
  channelReads,
  allFilesDeleted,
  deletedBlobIds,
  fileTransfer,
  threadReplyCount = 0,
  recentEmojis,
  msgRefs,
  longPressTimerRef,
  touchStartRef,
  mobileSheetOpenedAtRef,
  onOpenCalendar,
  onOpenMobileSheet,
  onReply,
  onEdit,
  onPin,
  onDelete,
  onContextMenu,
  onOpenProfile,
  onJumpToMessage,
  onRetryOutbox,
  onDeleteOutbox,
  onTodoToggle,
  onVotePoll,
  onOpenThread,
  onOpenKanbanTask,
  onToggleReaction,
  onQuickReact,
  onToggleEmojiPicker,
  onFetchDecryptedFile,
  onZoomImage,
  onSaveFileAs,
}: MessageRowProps) {
  const prev = idx > 0 ? visibleMessages[idx - 1] : null;
  const curDay = dayKeyFromUnix(m.created_at);
  const showDateSep = !prev || dayKeyFromUnix(prev.created_at) !== curDay;
  const isGrouped = Boolean(
    prev &&
      !showDateSep &&
      prev.sender_user_id === m.sender_user_id &&
      !m.reply_to &&
      m.created_at - prev.created_at < 300,
  );
  const sender = memberMap[m.sender_user_id];
  const replyMsg = m.reply_to ? msgMap[m.reply_to] : undefined;
  const isMe = m.sender_user_id === selfUserId;
  const callPeerId = m.text.startsWith("📞CALL:::") ? m.text.split(":::")[1] : undefined;
  const callPeer = callPeerId ? memberMap[callPeerId] : undefined;
  const callPeerName = callPeer?.display_name || callPeer?.username || callPeerId;

  return (
    <React.Fragment>
      {showDateSep && (
        <div className="my-3 flex items-center justify-center">
          <button
            data-testid={`date-sep-${curDay}`}
            onClick={onOpenCalendar}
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
        data-message-seq={m.seq > 0 ? m.seq : undefined}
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
            try {
              navigator.vibrate?.(12);
            } catch {}
            mobileSheetOpenedAtRef.current = Date.now();
            onOpenMobileSheet(m, touchedUrl);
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
            try {
              navigator.vibrate?.(10);
            } catch {}
            onReply(m);
          }
        }}
        onContextMenu={(e) => {
          e.preventDefault();
          e.stopPropagation();
          const linkEl = (e.target as HTMLElement)?.closest("a");
          const linkUrl = linkEl?.getAttribute("href") || (linkEl as HTMLAnchorElement | null)?.href || undefined;
          onContextMenu({ x: e.clientX, y: e.clientY, kind: "message", msg: m, linkUrl });
        }}
        className={`animate-msg-in group relative flex gap-3 rounded-lg px-2 transition hover:bg-[#2e3035] ${
          isGrouped ? "py-0.5" : "mt-1 py-1.5"
        } ${
          textMentionsUser(m.text, selfUsername)
            ? "border-l-2 border-amber-400 bg-amber-500/10"
            : ""
        } ${highlighted ? "bg-indigo-500/20 ring-1 ring-indigo-500" : ""}`}
      >
        {isGrouped ? (
          <div
            className={`flex shrink-0 select-none flex-col items-end justify-start pt-0.5 text-right text-[10px] text-zinc-500 ${
              chatMode === "compact" ? "w-7" : "w-9"
            }`}
          >
            <span className="leading-tight opacity-0 group-hover:opacity-100">
              {new Date(m.created_at * 1000).toLocaleTimeString("ru-RU", { hour: "2-digit", minute: "2-digit" })}
            </span>
            {isMe && (() => {
              if (m.delivery_status === "sending") {
                return <Clock className="h-3 w-3 animate-pulse text-zinc-400" />;
              }
              if (m.delivery_status === "failed") {
                return (
                  <button
                    type="button"
                    onClick={() => onRetryOutbox(m.message_id)}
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
            onClick={() => sender && onOpenProfile(sender)}
            title={
              !sender?.online
                ? "Не в сети"
                : sender.presence_status === "dnd"
                  ? "Не беспокоить"
                  : sender.presence_status === "idle"
                    ? "Не на месте"
                    : "В сети"
            }
            className={`relative shrink-0 cursor-pointer ${chatMode === "compact" ? "h-7 w-7" : "h-9 w-9"}`}
          >
            <div
              style={{ backgroundColor: sender?.avatar_color || "#5865F2" }}
              className={`flex h-full w-full items-center justify-center overflow-hidden rounded-full text-sm font-bold ${
                chatMode === "compact" ? "text-xs" : ""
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
              onClick={() => onJumpToMessage(replyMsg.message_id)}
              className="mb-1 cursor-pointer truncate border-l-2 border-indigo-400 pl-2 text-xs text-zinc-400 hover:text-zinc-200"
            >
              {memberMap[replyMsg.sender_user_id]?.display_name || memberMap[replyMsg.sender_user_id]?.username}:{" "}
              {replyMsg.text}
            </div>
          )}

          {!isGrouped && (
            <div className="flex flex-wrap items-center gap-2">
              <button
                type="button"
                onClick={() => sender && onOpenProfile(sender)}
                className="text-left text-sm font-semibold text-white hover:underline"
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
              {isMe && (() => {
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
                      <button type="button" onClick={() => onRetryOutbox(m.message_id)} className="underline hover:text-rose-200">
                        Повторить
                      </button>
                      <button type="button" onClick={() => onDeleteOutbox(m.message_id)} className="text-zinc-400 hover:text-zinc-200">
                        Удалить
                      </button>
                    </span>
                  );
                }
                const groupSeq = computeGroupReceiptSeq(visibleMessages, idx);
                const isReadByPeer = Object.entries(channelReads).some(
                  ([uid, seq]) => uid !== selfUserId && groupSeq > 0 && seq >= groupSeq,
                );
                return (
                  <span
                    data-testid={`msg-receipt-${m.message_id}`}
                    title={isReadByPeer ? "Прочитано" : "Отправлено"}
                    className={`inline-flex items-center text-[11px] ${isReadByPeer ? "text-sky-400" : "text-zinc-500"}`}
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
            sessionToken={sessionToken}
            selfUserId={selfUserId}
            callPeerName={callPeerName}
            onTodoToggle={onTodoToggle}
            onVotePoll={onVotePoll}
            onOpenKanbanTask={onOpenKanbanTask}
          />

          {m.file_blob_id && (allFilesDeleted || deletedBlobIds.has(m.file_blob_id)) ? (
            <div
              data-testid="file-deleted-badge"
              className="mt-1 inline-flex items-center gap-1.5 rounded-md border border-zinc-700/60 bg-zinc-800/60 px-2.5 py-1 text-xs italic text-zinc-400"
            >
              🗑 Файл удалён {m.file_name ? `(${m.file_name})` : ""}
            </div>
          ) : (
            <>
              {m.file_blob_id && isImageName(m.file_name) && (
                <ImageAttachment
                  msg={m}
                  loader={() => onFetchDecryptedFile(m, FILE_V2_MAX_PREVIEW_BYTES, true)}
                  transfer={fileTransfer}
                  onZoom={onZoomImage}
                  onSaveAs={() => onSaveFileAs(m)}
                />
              )}

              {m.file_blob_id &&
                !isImageName(m.file_name) &&
                /\.(mp4|webm|mov|mkv|mp3|wav|ogg|m4a|flac)$/i.test(m.file_name || "") && (
                  <>
                    <MediaAttachment
                      msg={m}
                      loader={() => onFetchDecryptedFile(m, undefined, true)}
                      onSaveAs={() => onSaveFileAs(m)}
                    />
                    <FileTransferBar transfer={fileTransfer} />
                  </>
                )}

              {m.file_blob_id &&
                !isImageName(m.file_name) &&
                !/\.(mp4|webm|mov|mkv|mp3|wav|ogg|m4a|flac)$/i.test(m.file_name || "") && (
                  <div>
                    <button
                      data-testid="save-file-btn"
                      onClick={() => onSaveFileAs(m)}
                      className="mt-1 inline-flex items-center gap-1.5 rounded-md border border-zinc-700 bg-[#2b2d31] px-2.5 py-1 text-xs text-zinc-200 hover:bg-zinc-700"
                    >
                      <Download className="h-3.5 w-3.5" />
                      {fileTransfer && fileTransfer.phase !== "done" && fileTransfer.phase !== "error"
                        ? `Скачивание ${fileTransfer.percent}% (${m.file_name})`
                        : `Сохранить как... (${m.file_name} • ${formatBytes(m.file_size)})`}
                    </button>
                    <FileTransferBar transfer={fileTransfer} />
                  </div>
                )}
            </>
          )}

          {threadReplyCount > 0 && onOpenThread && (
            <button
              type="button"
              data-testid={`thread-badge-${m.message_id}`}
              onClick={() => onOpenThread(m)}
              className="mt-1 inline-flex items-center gap-1.5 rounded-md border border-indigo-500/30 bg-indigo-500/10 px-2 py-0.5 text-[11px] font-medium text-indigo-300 hover:bg-indigo-500/20"
            >
              <MessageSquare className="h-3 w-3" />
              Тред: {threadReplyCount}
            </button>
          )}

          <ChatMessageReactions
            messageId={m.message_id}
            reactions={m.reactions}
            currentUserId={selfUserId}
            onToggle={onToggleReaction}
          />
        </div>

        <div className="absolute -top-3 right-2 hidden items-center gap-0.5 rounded-md border border-zinc-700 bg-[#2b2d31] p-0.5 shadow-md group-hover:flex">
          {recentEmojis.map((em) => (
            <button
              key={em}
              data-testid={`react-${em}`}
              onClick={() => onQuickReact(m.message_id, em)}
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
              onToggleEmojiPicker(m.message_id);
            }}
            title="Все эмодзи"
            className="rounded p-1 text-zinc-400 hover:bg-zinc-700 hover:text-white"
          >
            <SmilePlus className="h-3.5 w-3.5" />
          </button>
          <div className="mx-0.5 h-3.5 w-px bg-zinc-700" />
          <button onClick={() => onReply(m)} title="Ответить" className="rounded p-1 text-zinc-400 hover:bg-zinc-700 hover:text-white">
            <Reply className="h-3.5 w-3.5" />
          </button>
          {onOpenThread && (
            <button onClick={() => onOpenThread(m)} title="Открыть тред" className="rounded p-1 text-zinc-400 hover:bg-zinc-700 hover:text-white">
              <MessageSquare className="h-3.5 w-3.5" />
            </button>
          )}
          <button
            onClick={() => onPin(m.message_id, !m.pinned)}
            title={m.pinned ? "Открепить" : "Закрепить"}
            className="rounded p-1 text-zinc-400 hover:bg-zinc-700 hover:text-white"
          >
            <Pin className="h-3.5 w-3.5" />
          </button>
          {isMe && (
            <button onClick={() => onEdit(m)} title="Редактировать" className="rounded p-1 text-zinc-400 hover:bg-zinc-700 hover:text-white">
              <Edit2 className="h-3.5 w-3.5" />
            </button>
          )}
          {(isMe || selfRole === "admin") && (
            <button
              onClick={() => onDelete(m.message_id)}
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
});

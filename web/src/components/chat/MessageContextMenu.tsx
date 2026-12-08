"use client";

import React from "react";
import { Check, Copy, Edit2, Hash, KanbanSquare, MessageSquare, Phone, Pin, Reply, Settings, Sliders, Trash2, Video } from "lucide-react";
import type { ChatMessage, Member } from "@/lib/chat-types";
import type { Channel } from "@/lib/app-types";
import { copyToClipboard } from "@/lib/sound";

export type ContextMenuState =
  | { x: number; y: number; kind: "message"; msg: ChatMessage; linkUrl?: string }
  | { x: number; y: number; kind: "member"; member: Member }
  | { x: number; y: number; kind: "channel"; channel: Channel };

export interface MessageContextMenuProps {
  contextMenu: ContextMenuState;
  selfUserId: string;
  selfRole: string;
  callIdle: boolean;
  onReact: (messageId: string, emoji: string) => void;
  onReply: (msg: ChatMessage) => void;
  onOpenThread?: (msg: ChatMessage) => void;
  onCreateKanbanFromMessage?: (msg: ChatMessage) => void;
  onPin: (messageId: string, pinned: boolean) => void;
  onEdit: (msg: ChatMessage) => void;
  onDelete: (messageId: string) => void;
  onOpenProfile: (member: Member) => void;
  onMentionUser: (username: string) => void;
  onStartCall: (userId: string, video: boolean) => void;
  onOpenAudioMenu: (x: number, y: number, targetId: string, label: string) => void;
  onSelectChannel: (channelId: string) => void;
  onMarkChannelRead: (channelId: string) => void;
  onOpenChannelSettings: (channel: Channel) => void;
  onClose: () => void;
}

export function MessageContextMenu({
  contextMenu,
  selfUserId,
  selfRole,
  callIdle,
  onReact,
  onReply,
  onOpenThread,
  onCreateKanbanFromMessage,
  onPin,
  onEdit,
  onDelete,
  onOpenProfile,
  onMentionUser,
  onStartCall,
  onOpenAudioMenu,
  onSelectChannel,
  onMarkChannelRead,
  onOpenChannelSettings,
  onClose,
}: MessageContextMenuProps) {
  return (
    <div
      data-testid="custom-context-menu"
      onClick={(e) => e.stopPropagation()}
      style={{
        left: Math.min(contextMenu.x, typeof window !== "undefined" ? window.innerWidth - 220 : contextMenu.x),
        top: Math.min(contextMenu.y, typeof window !== "undefined" ? window.innerHeight - 280 : contextMenu.y),
      }}
      className="fixed z-50 w-52 rounded-xl border border-zinc-700 bg-[#1e1f22] p-1.5 text-xs text-zinc-200 shadow-2xl"
    >
      {contextMenu.kind === "message" && (() => {
        const cm = contextMenu.msg;
        const isOwn = cm.sender_user_id === selfUserId;
        return (
          <div className="space-y-0.5">
            <div className="mb-1 flex items-center justify-between border-b border-zinc-800 px-1.5 py-1">
              {["👍", "❤️", "😂", "🔥", "😮"].map((em) => (
                <button
                  key={em}
                  onClick={() => {
                    onReact(cm.message_id, em);
                    onClose();
                  }}
                  className="rounded p-1 text-sm hover:bg-zinc-700"
                >
                  {em}
                </button>
              ))}
            </div>
            <button
              onClick={() => {
                onReply(cm);
                onClose();
              }}
              className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 hover:bg-indigo-600 hover:text-white"
            >
              <Reply className="h-3.5 w-3.5" /> Ответить
            </button>
            {onOpenThread && (
              <button
                data-testid="ctx-open-thread"
                onClick={() => {
                  onOpenThread(cm);
                  onClose();
                }}
                className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 hover:bg-indigo-600 hover:text-white"
              >
                <MessageSquare className="h-3.5 w-3.5" /> Ответить в тред
              </button>
            )}
            {onCreateKanbanFromMessage && (
              <button
                data-testid="ctx-create-kanban"
                onClick={() => {
                  onCreateKanbanFromMessage(cm);
                  onClose();
                }}
                className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 hover:bg-indigo-600 hover:text-white"
              >
                <KanbanSquare className="h-3.5 w-3.5" /> Создать задачу в Kanban
              </button>
            )}
            <button
              onClick={() => {
                copyToClipboard(cm.text || "");
                onClose();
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
                  onClose();
                }}
                className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 hover:bg-indigo-600 hover:text-white"
              >
                <Copy className="h-3.5 w-3.5" /> Копировать URL
              </button>
            )}
            <button
              onClick={() => {
                onPin(cm.message_id, !cm.pinned);
                onClose();
              }}
              className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 hover:bg-indigo-600 hover:text-white"
            >
              <Pin className="h-3.5 w-3.5" /> {cm.pinned ? "Открепить" : "Закрепить"}
            </button>
            {isOwn && (
              <button
                onClick={() => {
                  onEdit(cm);
                  onClose();
                }}
                className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 hover:bg-indigo-600 hover:text-white"
              >
                <Edit2 className="h-3.5 w-3.5" /> Редактировать
              </button>
            )}
            {(isOwn || selfRole === "admin") && (
              <button
                onClick={() => {
                  onDelete(cm.message_id);
                  onClose();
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
        const isSelf = m.user_id === selfUserId;
        return (
          <div className="space-y-0.5">
            <button
              onClick={() => {
                onOpenProfile(m);
                onClose();
              }}
              className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 hover:bg-indigo-600 hover:text-white"
            >
              Профиль @{m.username}
            </button>
            <button
              onClick={() => {
                onMentionUser(m.username);
                onClose();
              }}
              className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 hover:bg-indigo-600 hover:text-white"
            >
              Упомянуть @{m.username}
            </button>
            {!isSelf && callIdle && (
              <>
                <button
                  onClick={() => {
                    onClose();
                    onStartCall(m.user_id, false);
                  }}
                  className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 hover:bg-emerald-600 hover:text-white"
                >
                  <Phone className="h-3.5 w-3.5" /> Аудиозвонок
                </button>
                <button
                  onClick={() => {
                    onClose();
                    onStartCall(m.user_id, true);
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
                  onClose();
                  onOpenAudioMenu(x, y, m.user_id, m.display_name || m.username);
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
                onSelectChannel(c.channel_id);
                onClose();
              }}
              className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 hover:bg-indigo-600 hover:text-white"
            >
              <Hash className="h-3.5 w-3.5" /> Открыть #{c.name}
            </button>
            <button
              onClick={() => {
                onMarkChannelRead(c.channel_id);
                onClose();
              }}
              className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 hover:bg-indigo-600 hover:text-white"
            >
              <Check className="h-3.5 w-3.5" /> Отметить прочитанным
            </button>
            {selfRole === "admin" && (
              <button
                onClick={() => {
                  onOpenChannelSettings(c);
                  onClose();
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
  );
}

"use client";

import React from "react";
import { Copy, Edit2, Pin, Reply, SmilePlus, Trash2 } from "lucide-react";
import type { ChatMessage } from "@/lib/chat-types";
import { copyToClipboard } from "@/lib/sound";

export interface MobileMessageSheetProps {
  message: ChatMessage;
  linkUrl: string | null;
  selfUserId: string;
  recentEmojis: string[];
  openedAtRef: React.MutableRefObject<number>;
  onReact: (messageId: string, emoji: string) => void;
  onMoreEmoji: (messageId: string) => void;
  onReply: (msg: ChatMessage) => void;
  onPin: (messageId: string, pinned: boolean) => void;
  onEdit: (msg: ChatMessage) => void;
  onDelete: (messageId: string) => void;
  onClose: () => void;
}

export function MobileMessageSheet({
  message,
  linkUrl,
  selfUserId,
  recentEmojis,
  openedAtRef,
  onReact,
  onMoreEmoji,
  onReply,
  onPin,
  onEdit,
  onDelete,
  onClose,
}: MobileMessageSheetProps) {
  return (
    <div
      data-testid="mobile-msg-sheet"
      onClick={() => {
        if (Date.now() - openedAtRef.current < 450) return;
        onClose();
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
                onReact(message.message_id, em);
                onClose();
              }}
              className="flex h-10 w-10 items-center justify-center rounded-full text-xl transition-transform hover:bg-zinc-700 active:scale-90"
            >
              {em}
            </button>
          ))}
          <button
            data-testid="mobile-sheet-more-emoji"
            onClick={() => {
              const id = message.message_id;
              onClose();
              onMoreEmoji(id);
            }}
            className="flex h-10 w-10 items-center justify-center rounded-full bg-zinc-700/70 text-zinc-200 transition-transform active:scale-90"
            title="Все эмодзи"
          >
            <SmilePlus className="h-5 w-5" />
          </button>
        </div>
        <div className="space-y-1.5 text-sm">
          <button
            onClick={() => {
              onReply(message);
              onClose();
            }}
            className="flex min-h-[44px] w-full items-center gap-3 rounded-xl bg-[#1e1f22] px-4 py-2.5 text-left text-zinc-100 active:scale-[0.99]"
          >
            <Reply className="h-4 w-4 text-indigo-400" /> Ответить
          </button>
          <button
            onClick={() => {
              copyToClipboard(message.text || "");
              onClose();
            }}
            className="flex min-h-[44px] w-full items-center gap-3 rounded-xl bg-[#1e1f22] px-4 py-2.5 text-left text-zinc-100 active:scale-[0.99]"
          >
            <Copy className="h-4 w-4 text-zinc-400" /> Копировать текст
          </button>
          {linkUrl && (
            <button
              onClick={() => {
                copyToClipboard(linkUrl);
                onClose();
              }}
              className="flex min-h-[44px] w-full items-center gap-3 rounded-xl bg-[#1e1f22] px-4 py-2.5 text-left text-zinc-100 active:scale-[0.99]"
            >
              <Copy className="h-4 w-4 text-indigo-400" /> Копировать URL
            </button>
          )}
          <button
            onClick={() => {
              onPin(message.message_id, !message.pinned);
              onClose();
            }}
            className="flex min-h-[44px] w-full items-center gap-3 rounded-xl bg-[#1e1f22] px-4 py-2.5 text-left text-zinc-100 active:scale-[0.99]"
          >
            <Pin className="h-4 w-4 text-amber-400" /> {message.pinned ? "Открепить" : "Закрепить"}
          </button>
          {message.sender_user_id === selfUserId && (
            <>
              <button
                onClick={() => {
                  onEdit(message);
                  onClose();
                }}
                className="flex min-h-[44px] w-full items-center gap-3 rounded-xl bg-[#1e1f22] px-4 py-2.5 text-left text-zinc-100 active:scale-[0.99]"
              >
                <Edit2 className="h-4 w-4 text-emerald-400" /> Редактировать
              </button>
              <button
                onClick={() => {
                  onDelete(message.message_id);
                  onClose();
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
  );
}

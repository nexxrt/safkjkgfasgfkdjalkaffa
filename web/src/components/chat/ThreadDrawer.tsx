"use client";

import React, { useState } from "react";
import { MessageSquare, Send, X } from "lucide-react";
import type { ChatMessage, Member } from "@/lib/chat-types";
import { MarkdownMessage } from "@/components/MarkdownMessage";

export interface ThreadDrawerProps {
  rootMessage: ChatMessage | null;
  replies: ChatMessage[];
  memberMap: Record<string, Member>;
  sessionToken: string;
  onSendReply: (rootMessageId: string, text: string) => Promise<void>;
  onOpenKanbanTask?: (taskId: string) => void;
  onClose: () => void;
}

export function ThreadDrawer({
  rootMessage,
  replies,
  memberMap,
  sessionToken,
  onSendReply,
  onOpenKanbanTask,
  onClose,
}: ThreadDrawerProps) {
  const [draft, setDraft] = useState("");
  const [sending, setSending] = useState(false);

  if (!rootMessage) return null;

  const rootAuthor = memberMap[rootMessage.sender_user_id];

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    const txt = draft.trim();
    if (!txt || sending) return;
    setSending(true);
    try {
      await onSendReply(rootMessage.message_id, txt);
      setDraft("");
    } finally {
      setSending(false);
    }
  };

  return (
    <div
      data-testid="thread-drawer"
      className="animate-drawer-right fixed bottom-0 right-0 top-12 z-40 flex w-80 flex-col border-l border-zinc-800 bg-[#2b2d31] shadow-2xl sm:w-96"
    >
      <div className="flex items-center justify-between border-b border-zinc-800 px-4 py-3">
        <div className="flex items-center gap-2 text-xs font-bold uppercase text-zinc-200">
          <MessageSquare className="h-4 w-4 text-indigo-400" />
          Тред ({replies.length})
        </div>
        <button onClick={onClose} className="rounded p-1 text-zinc-400 hover:bg-zinc-700 hover:text-white">
          <X className="h-4 w-4" />
        </button>
      </div>

      <div className="border-b border-zinc-800 bg-[#232428] p-3">
        <div className="mb-1 flex items-center justify-between text-[11px]">
          <span className="font-semibold text-indigo-300">
            {rootAuthor?.display_name || rootAuthor?.username || rootMessage.sender_user_id}
          </span>
          <span className="text-zinc-500">
            {new Date(rootMessage.created_at * 1000).toLocaleTimeString("ru-RU", {
              hour: "2-digit",
              minute: "2-digit",
            })}
          </span>
        </div>
        <MarkdownMessage text={rootMessage.text} token={sessionToken} onOpenKanbanTask={onOpenKanbanTask} />
      </div>

      <div className="flex-1 space-y-2.5 overflow-y-auto p-3">
        {replies.length === 0 ? (
          <div className="py-8 text-center text-xs text-zinc-500">
            Пока нет ответов в треде. Напишите первый ответ ниже.
          </div>
        ) : (
          replies.map((rep) => {
            const author = memberMap[rep.sender_user_id];
            return (
              <div key={rep.message_id} className="rounded-lg border border-zinc-800 bg-[#1e1f22] p-2.5">
                <div className="mb-1 flex items-center justify-between text-[11px]">
                  <span className="font-semibold text-zinc-200">
                    {author?.display_name || author?.username || rep.sender_user_id}
                  </span>
                  <span className="text-zinc-500">
                    {new Date(rep.created_at * 1000).toLocaleTimeString("ru-RU", {
                      hour: "2-digit",
                      minute: "2-digit",
                    })}
                  </span>
                </div>
                <MarkdownMessage text={rep.text} token={sessionToken} onOpenKanbanTask={onOpenKanbanTask} />
              </div>
            );
          })
        )}
      </div>

      <form onSubmit={handleSubmit} className="border-t border-zinc-800 bg-[#232428] p-3">
        <div className="flex items-center gap-2 rounded-lg border border-zinc-700 bg-[#1e1f22] px-2.5 py-1.5">
          <input
            data-testid="thread-reply-input"
            value={draft}
            onChange={(e) => setDraft(e.target.value)}
            placeholder="Ответить в тред (E2EE)..."
            className="flex-1 bg-transparent text-xs text-white outline-none"
          />
          <button
            type="submit"
            disabled={!draft.trim() || sending}
            className="rounded-md bg-indigo-600 p-1.5 text-white hover:bg-indigo-500 disabled:opacity-40"
          >
            <Send className="h-3.5 w-3.5" />
          </button>
        </div>
      </form>
    </div>
  );
}

"use client";

import { memo } from "react";
import { BarChart3, Check, Phone } from "lucide-react";

import { MarkdownMessage } from "@/components/MarkdownMessage";
import { getChatMessageContent } from "@/lib/chat-message-content";
import type { ChatMessage } from "@/lib/chat-types";

interface ChatMessageBodyProps {
  message: Pick<ChatMessage, "message_id" | "text" | "todo_checks" | "poll" | "poll_votes">;
  sessionToken: string;
  selfUserId?: string;
  callPeerName?: string;
  onTodoToggle: (messageId: string, itemIndex: number, done: boolean) => void;
  onVotePoll?: (messageId: string, optionIdx: number) => void;
  onOpenKanbanTask?: (taskId: string) => void;
}

export const ChatMessageBody = memo(function ChatMessageBody({
  message,
  sessionToken,
  selfUserId,
  callPeerName,
  onTodoToggle,
  onVotePoll,
  onOpenKanbanTask,
}: ChatMessageBodyProps) {
  const content = getChatMessageContent(message);

  if (content.kind === "call") {
    return (
      <div data-testid="call-history-card" className="mt-1 inline-flex items-center gap-2 rounded-lg border border-emerald-500/30 bg-emerald-950/20 px-3 py-1.5 text-xs text-emerald-300">
        <Phone className="h-3.5 w-3.5" />
        <span>Звонок с <strong>{callPeerName || content.peerId}</strong> • длительность <strong>{content.duration}</strong></span>
      </div>
    );
  }

  if (content.kind === "todo") {
    return (
      <div data-testid="todo-card" className="mt-1 max-w-md rounded-xl border border-zinc-700 bg-[#2b2d31] p-3">
        <div className="mb-2 flex items-center justify-between text-xs font-bold text-indigo-300">
          <span>📋 {content.title}</span>
          <span className="text-zinc-400">{content.doneItemIndexes.size}/{content.items.length}</span>
        </div>
        <div className="space-y-1.5">
          {content.items.map((item, index) => {
            const checked = content.doneItemIndexes.has(index);
            return (
              <label key={index} className="flex cursor-pointer items-center gap-2 text-sm">
                <input
                  data-testid={`todo-item-${index}`}
                  type="checkbox"
                  checked={checked}
                  onChange={(event) =>
                    onTodoToggle(message.message_id, index, event.target.checked)
                  }
                  className="h-4 w-4 rounded border-zinc-600 bg-zinc-800 text-indigo-500"
                />
                <span className={checked ? "line-through text-zinc-500" : "text-zinc-200"}>{item}</span>
              </label>
            );
          })}
        </div>
      </div>
    );
  }

  if (content.kind === "poll") {
    const totalVotes = content.votes.length;
    return (
      <div data-testid="poll-card" className="mt-1 max-w-md rounded-xl border border-indigo-500/40 bg-[#2b2d31] p-3">
        <div className="mb-2 flex items-center justify-between gap-2 text-xs font-bold text-indigo-300">
          <span className="flex items-center gap-1.5">
            <BarChart3 className="h-3.5 w-3.5" />
            {content.question}
          </span>
          <span className="text-[11px] font-normal text-zinc-400">E2EE опрос • {totalVotes}</span>
        </div>
        <div className="space-y-1.5">
          {content.options.map((opt, idx) => {
            const optVotes = content.votes.filter((v) => v.option_idx === idx);
            const pct = totalVotes > 0 ? Math.round((optVotes.length / totalVotes) * 100) : 0;
            const votedByMe = Boolean(selfUserId && optVotes.some((v) => v.user_id === selfUserId));
            return (
              <button
                key={idx}
                type="button"
                data-testid={`poll-option-${idx}`}
                onClick={() => onVotePoll?.(message.message_id, idx)}
                className={`relative flex w-full items-center justify-between overflow-hidden rounded-lg border px-3 py-1.5 text-left text-xs transition ${
                  votedByMe
                    ? "border-indigo-400 bg-indigo-500/15 text-white"
                    : "border-zinc-700 bg-[#1e1f22] text-zinc-200 hover:border-indigo-500/60"
                }`}
              >
                <div
                  className="pointer-events-none absolute inset-y-0 left-0 bg-indigo-500/20 transition-all"
                  style={{ width: `${pct}%` }}
                />
                <span className="relative z-10 flex items-center gap-1.5 font-medium">
                  {votedByMe && <Check className="h-3.5 w-3.5 text-indigo-300" />}
                  {opt}
                </span>
                <span className="relative z-10 text-[11px] text-zinc-400">
                  {optVotes.length} ({pct}%)
                </span>
              </button>
            );
          })}
        </div>
      </div>
    );
  }

  return <MarkdownMessage text={content.text} token={sessionToken} onOpenKanbanTask={onOpenKanbanTask} />;
});

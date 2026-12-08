import type { ChatMessage, Member, PollVote } from "./chat-types";

type MessageContentInput = Pick<ChatMessage, "text" | "todo_checks" | "poll" | "poll_votes"> & {
  file_name?: string;
};

const UUID_LIKE_RE = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

export function resolveCallPeerDisplayName(
  peerId: string,
  members?: readonly Pick<Member, "user_id" | "username" | "display_name">[],
): string {
  const clean = (peerId || "").trim();
  if (!clean) return "собеседником";
  const matched = members?.find((m) => m.user_id === clean || m.username === clean);
  if (matched) {
    return (matched.display_name || matched.username || "").trim() || "собеседником";
  }
  if (UUID_LIKE_RE.test(clean)) {
    return "участником";
  }
  return clean;
}

/**
 * Unified single-line human-readable preview used by pinned messages, search results,
 * reply quotes, composer reply banners, and delete confirmations (HC-03 / ARCH-09).
 */
export function formatMessagePreview(
  message: MessageContentInput,
  members?: readonly Pick<Member, "user_id" | "username" | "display_name">[],
): string {
  const content = getChatMessageContent(message);
  if (content.kind === "call") {
    const peerLabel = resolveCallPeerDisplayName(content.peerId, members);
    return `Звонок с ${peerLabel} · ${content.duration}`;
  }
  if (content.kind === "todo") {
    return `Список задач: ${content.title} (${content.doneItemIndexes.size}/${content.items.length})`;
  }
  if (content.kind === "poll") {
    return `Опрос: ${content.question}`;
  }
  const plain = content.text.trim();
  if (!plain && message.file_name) {
    return `Файл: ${message.file_name}`;
  }
  return plain;
}

export type ChatMessageContent =
  | { kind: "call"; peerId: string; duration: string }
  | { kind: "todo"; title: string; items: string[]; doneItemIndexes: Set<number> }
  | { kind: "poll"; question: string; options: string[]; multi: boolean; votes: PollVote[] }
  | { kind: "markdown"; text: string };

export function getChatMessageContent(message: MessageContentInput): ChatMessageContent {
  if (message.text.startsWith("📞CALL:::")) {
    const [, peerId = "", duration = "00:00"] = message.text.split(":::");
    return { kind: "call", peerId, duration };
  }

  if (message.text.startsWith("📋TODO:::")) {
    const [, title = "Список задач", rawItems = ""] = message.text.split(":::");
    return {
      kind: "todo",
      title,
      items: rawItems.split("|||").filter(Boolean),
      doneItemIndexes: new Set(
        (message.todo_checks || []).filter((check) => check.done).map((check) => check.item_idx),
      ),
    };
  }

  if (message.poll && message.poll.question && Array.isArray(message.poll.options) && message.poll.options.length > 0) {
    return {
      kind: "poll",
      question: message.poll.question,
      options: message.poll.options,
      multi: Boolean(message.poll.multi),
      votes: message.poll_votes || [],
    };
  }

  if (message.text.startsWith("📊POLL:::")) {
    const [, question = "Опрос", rawOptions = ""] = message.text.split(":::");
    const options = rawOptions.split("|||").filter(Boolean);
    if (options.length > 0) {
      return {
        kind: "poll",
        question,
        options,
        multi: false,
        votes: message.poll_votes || [],
      };
    }
  }

  return { kind: "markdown", text: message.text };
}

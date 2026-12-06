import type { ChatMessage, PollVote } from "./chat-types";

type MessageContentInput = Pick<ChatMessage, "text" | "todo_checks" | "poll" | "poll_votes">;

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

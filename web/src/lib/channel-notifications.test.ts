import { describe, expect, it } from "vitest";
import { shouldNotifyForChannelMessage, textMentionsUser } from "./channel-notifications";

describe("channel notifications and mentions", () => {
  it("detects @username, @all, @everyone, and Markdown-wrapped mentions without partial-word false positives", () => {
    expect(textMentionsUser("Привет @alice, посмотри задачу", "alice")).toBe(true);
    expect(textMentionsUser("Смотри **@alice** срочно!", "alice")).toBe(true);
    expect(textMentionsUser("Упоминание _@alice_ и `@alice`", "alice")).toBe(true);
    expect(textMentionsUser("@ALL срочный созвон!", "alice")).toBe(true);
    expect(textMentionsUser("(@everyone) релиз готов", "alice")).toBe(true);
    expect(textMentionsUser("Напиши @alice2 или test@alice.com", "alice")).toBe(false);
    expect(textMentionsUser("", "alice")).toBe(false);
  });

  it("enforces all / mentions / muted and silent flags", () => {
    expect(shouldNotifyForChannelMessage("all", "обычный текст", "alice", false)).toBe(true);
    expect(shouldNotifyForChannelMessage("all", "тихое", "alice", true)).toBe(false);
    expect(shouldNotifyForChannelMessage("muted", "@alice срочно!", "alice", false)).toBe(false);
    expect(shouldNotifyForChannelMessage("mentions", "без тега", "alice", false)).toBe(false);
    expect(shouldNotifyForChannelMessage("mentions", "эй **@alice** проверь PR", "alice", false)).toBe(true);
  });
});

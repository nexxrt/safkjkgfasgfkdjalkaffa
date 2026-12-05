import { describe, expect, it } from "vitest";
import {
  TYPING_THROTTLE_MS,
  applyRemoteTypingEvent,
  clearUserTyping,
  formatTypingLabel,
  getActiveTypingUserIds,
  hasAnyTypingEntries,
  pruneExpiredTyping,
  shouldSendTypingHeartbeat,
} from "./typing-indicator";

describe("typing-indicator", () => {
  it("isolates typing state by channel and filters self", () => {
    let state = applyRemoteTypingEvent({}, {
      channelId: "general",
      userId: "u2",
      active: true,
      nowMs: 1000,
      ttlMs: 5000,
    });
    state = applyRemoteTypingEvent(state, {
      channelId: "general",
      userId: "u1",
      active: true,
      nowMs: 1000,
      ttlMs: 5000,
    });
    state = applyRemoteTypingEvent(state, {
      channelId: "dev",
      userId: "u3",
      active: true,
      nowMs: 1000,
      ttlMs: 5000,
    });

    expect(getActiveTypingUserIds(state, "general", "u1", 2000)).toEqual(["u2"]);
    expect(getActiveTypingUserIds(state, "dev", "u1", 2000)).toEqual(["u3"]);
    expect(getActiveTypingUserIds(state, "random", "u1", 2000)).toEqual([]);
  });

  it("ignores malformed events with missing channelId or userId", () => {
    const initial = {};
    expect(
      applyRemoteTypingEvent(initial, { channelId: "", userId: "u2", active: true, nowMs: 1000 }),
    ).toBe(initial);
    expect(
      applyRemoteTypingEvent(initial, { channelId: "general", userId: "", active: true, nowMs: 1000 }),
    ).toBe(initial);
  });

  it("clears typing state on stop event or incoming message and expires via TTL", () => {
    let state = applyRemoteTypingEvent({}, {
      channelId: "general",
      userId: "u2",
      active: true,
      nowMs: 1000,
      ttlMs: 5000,
    });
    expect(hasAnyTypingEntries(state)).toBe(true);

    const same = pruneExpiredTyping(state, 5999);
    expect(same).toBe(state);

    const expired = pruneExpiredTyping(state, 6000);
    expect(hasAnyTypingEntries(expired)).toBe(false);

    state = applyRemoteTypingEvent(state, {
      channelId: "general",
      userId: "u3",
      active: true,
      nowMs: 1500,
      ttlMs: 5000,
    });
    state = clearUserTyping(state, "general", "u2");
    expect(getActiveTypingUserIds(state, "general", "u1", 2000)).toEqual(["u3"]);
  });

  it("formats singular and plural typing labels and enforces send throttle", () => {
    expect(formatTypingLabel([])).toBe("");
    expect(formatTypingLabel(["Alice"])).toBe("Alice печатает...");
    expect(formatTypingLabel(["Alice", "Bob"])).toBe("Alice, Bob печатают...");

    expect(shouldSendTypingHeartbeat(0, 1000)).toBe(true);
    expect(shouldSendTypingHeartbeat(1000, 1000 + TYPING_THROTTLE_MS - 1)).toBe(false);
    expect(shouldSendTypingHeartbeat(1000, 1000 + TYPING_THROTTLE_MS)).toBe(true);
  });
});

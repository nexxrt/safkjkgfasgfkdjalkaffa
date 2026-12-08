import { describe, expect, it, vi } from "vitest";
import {
  TYPING_REMOTE_TTL_MS,
  applyRemoteTypingEvent,
  clearUserTyping,
  formatTypingLabel,
  getActiveTypingUserIds,
  hasAnyTypingEntries,
  pruneExpiredTyping,
  shouldSendTypingHeartbeat,
  type TypingStateByChannel,
} from "./typing-indicator";
import { sendWsEvent } from "./ws-send";
import { clearSessionClientStorage, filterOutboxForUser } from "./session-cleanup";
import {
  clearDecryptedImageCache,
  getCachedImageUrl,
  getDecryptedImageCacheSize,
  setCachedImageUrl,
} from "./decrypted-image-cache";
import { stripProfileSettings } from "./profile-settings";
import { pushRecentEmoji } from "./emoji-recents";

describe("client-e2e-flows: kanban bug fixes & session lifecycle", () => {
  it("tracks per-channel typing indicator lifecycle, throttling, TTL expiry, and msg.new cleanup", () => {
    let state: TypingStateByChannel = {};
    const t0 = 1_000_000;

    // 1. Throttle guard blocks redundant typing frames inside interval
    expect(shouldSendTypingHeartbeat(0, t0)).toBe(true);
    expect(shouldSendTypingHeartbeat(t0, t0 + 1_000)).toBe(false);
    expect(shouldSendTypingHeartbeat(t0, t0 + 5_000)).toBe(true);

    // 2. Typing events are scoped cleanly per channel
    state = applyRemoteTypingEvent(state, {
      channelId: "ch-1",
      userId: "u-alice",
      active: true,
      nowMs: t0,
      ttlMs: TYPING_REMOTE_TTL_MS,
    });
    state = applyRemoteTypingEvent(state, {
      channelId: "ch-2",
      userId: "u-bob",
      active: true,
      nowMs: t0,
      ttlMs: TYPING_REMOTE_TTL_MS,
    });

    expect(getActiveTypingUserIds(state, "ch-1", "u-self", t0 + 500)).toEqual(["u-alice"]);
    expect(getActiveTypingUserIds(state, "ch-2", "u-self", t0 + 500)).toEqual(["u-bob"]);
    expect(formatTypingLabel(["alice"])).toBe("alice печатает...");

    // 3. Incoming message clears only the sender in that channel
    state = clearUserTyping(state, "ch-1", "u-alice");
    expect(getActiveTypingUserIds(state, "ch-1", "u-self", t0 + 600)).toEqual([]);
    expect(getActiveTypingUserIds(state, "ch-2", "u-self", t0 + 600)).toEqual(["u-bob"]);

    // 4. TTL expiration prunes stale entries completely
    state = pruneExpiredTyping(state, t0 + TYPING_REMOTE_TTL_MS + 10);
    expect(hasAnyTypingEntries(state)).toBe(false);
  });

  it("fails closed on offline WebSocket sendWsEvent and filters outbox per user", () => {
    const mockClosed = { readyState: 3, send: vi.fn() } as unknown as WebSocket;
    expect(sendWsEvent(null, "typing", { channel_id: "general", active: true })).toBe(false);
    expect(sendWsEvent(mockClosed, "msg.send", { message_id: "m1" })).toBe(false);

    const sentFrames: string[] = [];
    const mockOpen = {
      readyState: 1,
      send: (data: string) => sentFrames.push(data),
    } as unknown as WebSocket;
    expect(sendWsEvent(mockOpen, "typing", { channel_id: "general", active: true })).toBe(true);
    expect(JSON.parse(sentFrames[0])).toMatchObject({
      t: "typing",
      payload: { channel_id: "general", active: true },
    });

    const filtered = filterOutboxForUser(
      [
        { message_id: "1", sender_user_id: "user-a" },
        { message_id: "2", sender_user_id: "user-b" },
        { message_id: "3", sender_user_id: "user-a" },
      ],
      "user-a",
    );
    expect(filtered.map((item) => item.message_id)).toEqual(["1", "3"]);
  });

  it("wipes decrypted image cache and account-specific localStorage on logout while preserving unrelated keys", () => {
    const origUrl = globalThis.URL;
    const revoked: string[] = [];
    globalThis.URL = {
      ...origUrl,
      revokeObjectURL: (u: string) => {
        revoked.push(u);
      },
    } as unknown as typeof URL;

    try {
      setCachedImageUrl("blob-1", "blob:https://example.test/1");
      setCachedImageUrl("blob-2", "blob:https://example.test/2");
      expect(getCachedImageUrl("blob-1")).toBe("blob:https://example.test/1");
      expect(getDecryptedImageCacheSize()).toBe(2);

      clearDecryptedImageCache();
      expect(getDecryptedImageCacheSize()).toBe(0);
      expect(getCachedImageUrl("blob-1")).toBeNull();
      expect(revoked).toHaveLength(2);
      expect(new Set(revoked)).toEqual(
        new Set(["blob:https://example.test/1", "blob:https://example.test/2"]),
      );
    } finally {
      globalThis.URL = origUrl;
    }

    const store = new Map<string, string>([
      ["hc_web_session", "{\"token\":\"secret\"}"],
      ["hc_outbox_v1", "[]"],
      ["hc_last_channel_id", "general"],
      ["hc_scroll_general", "{\"atBottom\":true}"],
      ["hc_draft_general", "unsent"],
      ["hc_client_settings", "{\"fontSize\":\"md\"}"],
    ]);
    const mockStorage = {
      get length() {
        return store.size;
      },
      key: (idx: number) => Array.from(store.keys())[idx] ?? null,
      getItem: (k: string) => store.get(k) ?? null,
      setItem: (k: string, v: string) => {
        store.set(k, v);
      },
      removeItem: (k: string) => {
        store.delete(k);
      },
      clear: () => {
        store.clear();
      },
    } as unknown as Storage;

    clearSessionClientStorage(mockStorage);
    expect(store.has("hc_web_session")).toBe(false);
    expect(store.has("hc_outbox_v1")).toBe(false);
    expect(store.has("hc_last_channel_id")).toBe(false);
    expect(store.has("hc_scroll_general")).toBe(false);
    expect(store.has("hc_draft_general")).toBe(false);
    expect(store.has("hc_client_settings")).toBe(true);
  });

  it("strips user profile fields from client settings and manages recent emojis cleanly", () => {
    const sanitized = stripProfileSettings({
      fontSize: "lg",
      displayName: "Other User",
      bio: "Private bio",
      avatarColor: "#112233",
      avatarUrl: "https://example.test/a.png",
      statusText: "Secret Status",
      statusColor: "#445566",
    } as Record<string, unknown>);
    expect(sanitized).toEqual({ fontSize: "lg" });
    expect("displayName" in sanitized).toBe(false);
    expect("statusText" in sanitized).toBe(false);

    const origLS = (globalThis as { localStorage?: Storage }).localStorage;
    const mem = new Map<string, string>();
    Object.defineProperty(globalThis, "localStorage", {
      configurable: true,
      value: {
        getItem: (k: string) => mem.get(k) ?? null,
        setItem: (k: string, v: string) => {
          mem.set(k, v);
        },
        removeItem: (k: string) => mem.delete(k),
      },
    });
    try {
      pushRecentEmoji("🔥");
      pushRecentEmoji("🚀");
      const list = pushRecentEmoji("🔥");
      expect(list[0]).toBe("🔥");
      expect(list.filter((e) => e === "🔥")).toHaveLength(1);
    } finally {
      Object.defineProperty(globalThis, "localStorage", { configurable: true, value: origLS });
    }
  });
});

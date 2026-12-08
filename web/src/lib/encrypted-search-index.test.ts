import { describe, expect, it } from "vitest";
import { randomBytes } from "./crypto";
import {
  decryptIndexRecord,
  deriveLocalIndexKey,
  encryptIndexRecord,
  filterIndexedEntries,
  type IndexedChatEntry,
} from "./encrypted-search-index";

describe("encrypted client-side search index", () => {
  it("encrypts records with zero plaintext leakage and fails closed under wrong KEK", () => {
    const kek = randomBytes(32);
    const otherKek = randomBytes(32);
    const idxKey = deriveLocalIndexKey(kek);
    const otherKey = deriveLocalIndexKey(otherKek);

    const entry: IndexedChatEntry = {
      message_id: "m-1",
      channel_id: "general",
      sender_user_id: "u-alice",
      created_at: 1700000100,
      text: "Секретный релизный план HyperCord",
      file_name: "architecture.png",
    };

    const rec = encryptIndexRecord(idxKey, entry);
    expect(rec.c).not.toContain("HyperCord");
    expect(rec.c).not.toContain("architecture");
    expect(decryptIndexRecord(idxKey, rec)).toEqual(entry);
    expect(decryptIndexRecord(otherKey, rec)).toBeNull();
  });

  it("filters entries by query, author, channel, date range, and attachment type", () => {
    const entries: IndexedChatEntry[] = [
      { message_id: "1", channel_id: "general", sender_user_id: "u1", created_at: 1000, text: "Check https://hc.nexxrt.com" },
      { message_id: "2", channel_id: "ops", sender_user_id: "u2", created_at: 2000, text: "Screenshot attached", file_name: "bug.png" },
      { message_id: "3", channel_id: "ops", sender_user_id: "u1", created_at: 3000, text: "Archive", file_name: "logs.zip" },
    ];

    expect(filterIndexedEntries(entries, { attachmentType: "links" }).map((e) => e.message_id)).toEqual(["1"]);
    expect(filterIndexedEntries(entries, { attachmentType: "images" }).map((e) => e.message_id)).toEqual(["2"]);
    expect(filterIndexedEntries(entries, { attachmentType: "files", channelId: "ops" }).map((e) => e.message_id)).toEqual(["3", "2"]);
    expect(filterIndexedEntries(entries, { authorUserId: "u1", fromUnix: 2500 }).map((e) => e.message_id)).toEqual(["3"]);
    expect(filterIndexedEntries(entries, { query: "bug" }).map((e) => e.message_id)).toEqual(["2"]);
  });
});

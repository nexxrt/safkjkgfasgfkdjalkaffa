import { describe, expect, it } from "vitest";
import { computeGroupReceiptSeq, isMessageGroupedWithPrev } from "./message-receipts";

describe("grouped message read receipts", () => {
  it("computes highest seq across a consecutive sender group", () => {
    const base = 1796000000;
    const msgs = [
      { seq: 10, sender_user_id: "u1", created_at: base },
      { seq: 11, sender_user_id: "u1", created_at: base + 20 },
      { seq: 12, sender_user_id: "u1", created_at: base + 40 },
      { seq: 13, sender_user_id: "u2", created_at: base + 50 },
      { seq: 14, sender_user_id: "u1", created_at: base + 60, reply_to: "m1" },
      { seq: 15, sender_user_id: "u1", created_at: base + 500 },
    ];

    expect(isMessageGroupedWithPrev(msgs[0], msgs[1])).toBe(true);
    expect(isMessageGroupedWithPrev(msgs[1], msgs[2])).toBe(true);
    expect(isMessageGroupedWithPrev(msgs[2], msgs[3])).toBe(false);
    expect(isMessageGroupedWithPrev(msgs[3], msgs[4])).toBe(false);

    expect(computeGroupReceiptSeq(msgs, 0)).toBe(12);
    expect(computeGroupReceiptSeq(msgs, 4)).toBe(14);
    expect(computeGroupReceiptSeq(msgs, 5)).toBe(15);
  });

  it("stops grouping across replies and >= 300s gaps", () => {
    const base = 1796000000;
    const msgs = [
      { seq: 20, sender_user_id: "u1", created_at: base },
      { seq: 21, sender_user_id: "u1", created_at: base + 10, reply_to: "prev" },
      { seq: 22, sender_user_id: "u1", created_at: base + 20 },
    ];
    expect(computeGroupReceiptSeq(msgs, 0)).toBe(20);
    expect(computeGroupReceiptSeq(msgs, 1)).toBe(22);
  });
});

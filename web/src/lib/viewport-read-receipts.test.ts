import { describe, expect, it } from "vitest";
import { computeVisibleReadSeq } from "./viewport-read-receipts";

describe("viewport-read-receipts (Kanban bug 001664f7)", () => {
  it("marks only messages physically visible in the scroll viewport as read", () => {
    const msgs = [
      { seq: 10, top: -120, bottom: -40 }, // scrolled above viewport
      { seq: 11, top: 20, bottom: 80 },    // visible
      { seq: 12, top: 90, bottom: 160 },   // visible
      { seq: 13, top: 520, bottom: 580 },  // below fold (user scrolled up reading old messages!)
      { seq: 14, top: 600, bottom: 660 },  // brand-new unread message below fold
    ];
    expect(computeVisibleReadSeq(msgs, 0, 500, true)).toBe(12);
  });

  it("never marks messages read when the browser tab is hidden", () => {
    const msgs = [{ seq: 20, top: 10, bottom: 90 }];
    expect(computeVisibleReadSeq(msgs, 0, 500, false)).toBe(0);
  });

  it("ignores slivers smaller than minVisiblePx", () => {
    const msgs = [
      { seq: 1, top: 10, bottom: 80 },
      { seq: 2, top: 497, bottom: 560 }, // only 3px peeking at bottom edge
    ];
    expect(computeVisibleReadSeq(msgs, 0, 500, true, 8)).toBe(1);
  });
});

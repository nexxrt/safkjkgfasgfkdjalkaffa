import { describe, expect, it, vi } from "vitest";
import { sendWsEvent } from "./ws-send";

describe("sendWsEvent", () => {
  it("sends serialized envelope only when readyState is OPEN (1)", () => {
    const send = vi.fn();
    const ok = sendWsEvent({ readyState: 1, send }, "typing", { channel_id: "general", active: true }, 12345);
    expect(ok).toBe(true);
    expect(send).toHaveBeenCalledTimes(1);
    expect(JSON.parse(send.mock.calls[0][0] as string)).toEqual({
      t: "typing",
      ts: 12345,
      payload: { channel_id: "general", active: true },
    });
  });

  it("drops silently and returns false when ws is null or not OPEN", () => {
    expect(sendWsEvent(null, "typing", { active: true })).toBe(false);
    expect(sendWsEvent(undefined, "typing", { active: true })).toBe(false);
    for (const state of [0, 2, 3] as const) {
      const send = vi.fn(() => {
        throw new Error("should not be called");
      });
      expect(sendWsEvent({ readyState: state, send }, "msg.pin", { message_id: "m1" })).toBe(false);
      expect(send).not.toHaveBeenCalled();
    }
  });
});

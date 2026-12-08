import { describe, expect, it } from "vitest";
import { WS_PROBE_COOLDOWN_MS, shouldProbeConnection } from "./ws-stability";

describe("ws connection stability helpers", () => {
  it("skips probing when recent traffic or probe occurred within cooldown", () => {
    const now = 100_000;
    expect(shouldProbeConnection(now, now - 2_000, now - 20_000)).toBe(false);
    expect(shouldProbeConnection(now, now - 20_000, now - 3_000)).toBe(false);
    expect(shouldProbeConnection(now, now - WS_PROBE_COOLDOWN_MS, now - WS_PROBE_COOLDOWN_MS)).toBe(true);
    expect(shouldProbeConnection(now, now - 30_000, now - 30_000)).toBe(true);
  });
});

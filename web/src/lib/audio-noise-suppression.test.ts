import { describe, expect, it } from "vitest";
import { computeSpectralGateGain } from "./audio-noise-suppression";

describe("audio-noise-suppression", () => {
  it("passes clear speech at unity gain and attenuates low background hum", () => {
    expect(computeSpectralGateGain(0.08, 0.002)).toBe(1.0);
    const attenuated = computeSpectralGateGain(0.001, 0.002);
    expect(attenuated).toBeGreaterThanOrEqual(0.04);
    expect(attenuated).toBeLessThan(0.2);
  });
});

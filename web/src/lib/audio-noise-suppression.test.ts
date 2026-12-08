import { readFileSync } from "node:fs";
import path from "node:path";
import vm from "node:vm";
import { describe, expect, it } from "vitest";
import { computeSpectralGateGain } from "./audio-noise-suppression";

type ProcessorCtor = new () => {
  port: { onmessage?: (ev: { data: unknown }) => void };
  process: (inputs: Float32Array[][], outputs: Float32Array[][]) => boolean;
};

function loadWorkletProcessor(): ProcessorCtor {
  const src = readFileSync(path.resolve(process.cwd(), "public/rnnoise-worklet.js"), "utf8");
  let registered: ProcessorCtor | null = null;

  class BaseAudioWorkletProcessor {
    port: { onmessage?: (ev: { data: unknown }) => void } = {};
  }

  vm.runInNewContext(src, {
    AudioWorkletProcessor: BaseAudioWorkletProcessor,
    registerProcessor: (name: string, ctor: ProcessorCtor) => {
      if (name === "hypercord-noise-suppressor") registered = ctor;
    },
  });

  if (!registered) throw new Error("hypercord-noise-suppressor was not registered");
  return registered;
}

describe("audio-noise-suppression & RNNoise AudioWorkletProcessor", () => {
  it("passes clear speech at unity gain and attenuates low background hum", () => {
    expect(computeSpectralGateGain(0.08, 0.002)).toBe(1.0);
    const attenuated = computeSpectralGateGain(0.001, 0.002);
    expect(attenuated).toBeGreaterThanOrEqual(0.04);
    expect(attenuated).toBeLessThan(0.2);
  });

  it("maintains exact stereo L/R channel parity and never produces NaN/Infinity", () => {
    const Proc = loadWorkletProcessor();
    const proc = new Proc();

    // Feed 30 quiet noise frames so adaptive gain ramps down
    for (let f = 0; f < 30; f++) {
      const left = new Float32Array(128).fill(0.001);
      const right = new Float32Array(128).fill(0.001);
      const outL = new Float32Array(128);
      const outR = new Float32Array(128);
      expect(proc.process([[left, right]], [[outL, outR]])).toBe(true);

      for (let i = 0; i < 128; i++) {
        expect(Number.isFinite(outL[i])).toBe(true);
        expect(Number.isFinite(outR[i])).toBe(true);
        // Critical regression check: L and R MUST receive identical gain ramp!
        expect(outR[i]).toBeCloseTo(outL[i], 6);
      }
    }

    // After stationary quiet frames, output must be significantly attenuated compared to 0.001 input
    const qL = new Float32Array(128).fill(0.001);
    const qR = new Float32Array(128).fill(0.001);
    const outQL = new Float32Array(128);
    const outQR = new Float32Array(128);
    proc.process([[qL, qR]], [[outQL, outQR]]);
    expect(Math.abs(outQL[127])).toBeLessThan(0.0005);
    expect(outQR[127]).toBeCloseTo(outQL[127], 6);

    // Speech burst restores gain quickly to ~1.0 with stereo parity
    for (let f = 0; f < 5; f++) {
      const spL = new Float32Array(128).fill(0.25);
      const spR = new Float32Array(128).fill(0.25);
      const outSL = new Float32Array(128);
      const outSR = new Float32Array(128);
      proc.process([[spL, spR]], [[outSL, outSR]]);
      if (f === 4) {
        expect(outSL[127]).toBeCloseTo(0.25, 2);
        expect(outSR[127]).toBeCloseTo(outSL[127], 6);
      }
    }

    // Disabling via MessagePort switches to bit-exact bypass
    proc.port.onmessage?.({ data: { enabled: false } });
    const rawL = new Float32Array(128).fill(0.0007);
    const rawR = new Float32Array(128).fill(-0.0009);
    const bypL = new Float32Array(128);
    const bypR = new Float32Array(128);
    proc.process([[rawL, rawR]], [[bypL, bypR]]);
    expect(bypL[0]).toBeCloseTo(0.0007, 6);
    expect(bypR[0]).toBeCloseTo(-0.0009, 6);
  });
});

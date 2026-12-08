import { describe, expect, it, vi, afterEach } from "vitest";
import { isExternalFileDrag } from "./drag-drop-guard";
import { playSoundpadEffect, resetSoundpadAudioForTest } from "./soundpad-effects";
import { normalizeSharedMediaURL } from "./shared-media-types";

describe("HyperCord v2.0 Web Bug Regressions", () => {
  afterEach(() => {
    resetSoundpadAudioForTest();
    vi.restoreAllMocks();
  });

  it("Kanban 0d28d0fc: rejects in-app image drags while accepting external OS file drops", () => {
    const fakeFile = new File(["hello"], "photo.png", { type: "image/png" });
    const osDrop = { dataTransfer: { types: ["Files"], files: [fakeFile] } };
    expect(isExternalFileDrag(osDrop, false)).toBe(true);
    // Same dataTransfer when internal drag started inside the app MUST be rejected!
    expect(isExternalFileDrag(osDrop, true)).toBe(false);
    // Explicit internal marker is always rejected
    expect(
      isExternalFileDrag({ dataTransfer: { types: ["Files", "text/x-hypercord-internal"], files: [fakeFile] } }, false),
    ).toBe(false);
    // Plain text drag with no files is rejected
    expect(isExternalFileDrag({ dataTransfer: { types: ["text/plain"], files: [] } }, false)).toBe(false);
  });

  it("Kanban 24826b50: Soundpad resumes suspended AudioContext and decodes custom audio", async () => {
    const resumeMock = vi.fn(async () => {});
    const startMock = vi.fn();
    const stopMock = vi.fn();
    const connectMock = vi.fn();
    const decodeAudioDataMock = vi.fn(async () => ({ duration: 1.2 }) as unknown as AudioBuffer);

    class FakeAudioContext {
      state: AudioContextState = "suspended";
      currentTime = 0;
      destination = {};
      resume = resumeMock;
      decodeAudioData = decodeAudioDataMock;
      createOscillator() {
        return {
          type: "sine",
          frequency: { setValueAtTime: vi.fn(), exponentialRampToValueAtTime: vi.fn() },
          connect: connectMock,
          start: startMock,
          stop: stopMock,
        };
      }
      createGain() {
        return {
          gain: { setValueAtTime: vi.fn(), exponentialRampToValueAtTime: vi.fn() },
          connect: connectMock,
        };
      }
      createBufferSource() {
        return {
          buffer: null as AudioBuffer | null,
          connect: connectMock,
          start: startMock,
        };
      }
    }

    vi.stubGlobal("window", {
      AudioContext: FakeAudioContext,
      addEventListener: vi.fn(),
    });
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => ({
        ok: true,
        arrayBuffer: async () => new Uint8Array([1, 2, 3, 4]).buffer,
      })),
    );

    const okBuiltin = await playSoundpadEffect("builtin:airhorn", "tok");
    expect(okBuiltin).toBe(true);
    expect(resumeMock).toHaveBeenCalled();

    const okCustom = await playSoundpadEffect("custom-sound-1", "tok");
    expect(okCustom).toBe(true);
    expect(decodeAudioDataMock).toHaveBeenCalledTimes(1);
    expect(startMock).toHaveBeenCalled();
  });

  it("Kanban 01ac3235: Shared Media Player URL normalization accepts valid media URLs and blocks unsafe schemes", () => {
    expect(normalizeSharedMediaURL("/api/media/abc.mp3")).toBe("/api/media/abc.mp3");
    expect(normalizeSharedMediaURL("https://www.youtube.com/watch?v=dQw4w9WgXcQ")).toContain("youtube.com");
    expect(normalizeSharedMediaURL("javascript:alert(1)")).toBeNull();
    expect(normalizeSharedMediaURL("data:text/html,<script>alert(1)</script>")).toBeNull();
  });
});

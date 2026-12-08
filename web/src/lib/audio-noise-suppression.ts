export interface NoiseSuppressionPipeline {
  stream: MediaStream;
  setEnabled: (enabled: boolean) => void;
  dispose: () => void;
}

/**
 * Wraps a microphone MediaStream through the off-thread AudioWorklet noise suppressor
 * (`/rnnoise-worklet.js`) when supported, falling back cleanly to the raw stream otherwise.
 */
export async function attachAudioWorkletNoiseSuppression(
  rawStream: MediaStream,
  enabled: boolean,
): Promise<NoiseSuppressionPipeline> {
  const audioTracks = rawStream.getAudioTracks();
  if (
    !enabled ||
    audioTracks.length === 0 ||
    typeof window === "undefined" ||
    typeof AudioContext === "undefined"
  ) {
    return {
      stream: rawStream,
      setEnabled: () => {},
      dispose: () => {},
    };
  }

  const ctx = new AudioContext({ sampleRate: 48000, latencyHint: "interactive" });
  try {
    if (!ctx.audioWorklet || typeof ctx.audioWorklet.addModule !== "function") {
      await ctx.close().catch(() => {});
      return { stream: rawStream, setEnabled: () => {}, dispose: () => {} };
    }
    if (ctx.state === "suspended" && typeof ctx.resume === "function") {
      await ctx.resume().catch(() => {});
    }
    await ctx.audioWorklet.addModule("/rnnoise-worklet.js");
    const source = ctx.createMediaStreamSource(new MediaStream([audioTracks[0]]));
    const highpass = ctx.createBiquadFilter();
    highpass.type = "highpass";
    highpass.frequency.value = 85;

    const worklet = new AudioWorkletNode(ctx, "hypercord-noise-suppressor");
    worklet.port.postMessage({ enabled: true });

    const dest = ctx.createMediaStreamDestination();
    source.connect(highpass);
    highpass.connect(worklet);
    worklet.connect(dest);

    const outStream = new MediaStream([
      ...dest.stream.getAudioTracks(),
      ...rawStream.getVideoTracks(),
    ]);

    return {
      stream: outStream,
      setEnabled: (nextEnabled: boolean) => {
        try {
          worklet.port.postMessage({ enabled: nextEnabled });
        } catch {}
      },
      dispose: () => {
        try {
          source.disconnect();
          highpass.disconnect();
          worklet.disconnect();
          dest.stream.getTracks().forEach((t) => t.stop());
          rawStream.getAudioTracks().forEach((t) => t.stop());
          void ctx.close().catch(() => {});
        } catch {}
      },
    };
  } catch {
    await ctx.close().catch(() => {});
    return { stream: rawStream, setEnabled: () => {}, dispose: () => {} };
  }
}

/** Pure helper computing RMS-based attenuation factor for deterministic unit testing. */
export function computeSpectralGateGain(rms: number, noiseFloor: number): number {
  const safeFloor = Math.max(0.0005, Math.min(0.04, noiseFloor));
  const speechThreshold = Math.max(0.006, safeFloor * 2.6);
  if (rms >= speechThreshold) return 1.0;
  const ratio = rms / Math.max(speechThreshold, 1e-6);
  return Math.max(0.04, Math.min(0.6, ratio * ratio));
}

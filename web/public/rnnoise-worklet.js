/**
 * HyperCord Spectral Noise Suppressor AudioWorkletProcessor (RNNoise-inspired adaptive VAD + noise gate).
 * Runs off the main thread in Web Audio API for low-latency voice cleanup in calls.
 */
class HyperCordNoiseSuppressorProcessor extends AudioWorkletProcessor {
  constructor() {
    super();
    this.noiseFloor = 0.0025;
    this.gain = 1.0;
    this.enabled = true;
    this.holdFrames = 0;
    this.port.onmessage = (event) => {
      const msg = event.data;
      if (msg && typeof msg.enabled === "boolean") {
        this.enabled = msg.enabled;
      }
    };
  }

  process(inputs, outputs) {
    const input = inputs[0];
    const output = outputs[0];
    if (!input || !output || input.length === 0) return true;

    const chCount = Math.min(input.length, output.length);
    const frameLen = input[0]?.length || 0;
    if (frameLen === 0) return true;

    if (!this.enabled) {
      for (let ch = 0; ch < chCount; ch++) {
        output[ch].set(input[ch]);
      }
      return true;
    }

    // Compute frame RMS energy across primary channel + high-pass DC removal
    const ch0 = input[0];
    let energy = 0;
    for (let i = 0; i < frameLen; i++) {
      const s = ch0[i];
      energy += s * s;
    }
    const rms = Math.sqrt(energy / frameLen);

    // Track stationary background noise floor smoothly during non-speech frames
    if (rms < this.noiseFloor * 1.8) {
      this.noiseFloor = this.noiseFloor * 0.97 + rms * 0.03;
      if (this.noiseFloor < 0.0005) this.noiseFloor = 0.0005;
      if (this.noiseFloor > 0.04) this.noiseFloor = 0.04;
    }

    const speechThreshold = Math.max(0.006, this.noiseFloor * 2.6);
    let targetGain = 1.0;
    if (rms >= speechThreshold) {
      this.holdFrames = 18; // ~48ms smooth voice hold at 48kHz / 128 samples
      targetGain = 1.0;
    } else if (this.holdFrames > 0) {
      this.holdFrames -= 1;
      targetGain = 0.85;
    } else {
      // Soft Wiener-like attenuation (keeps natural room tone instead of harsh dead silence)
      const ratio = rms / Math.max(speechThreshold, 1e-6);
      targetGain = Math.max(0.04, Math.min(0.6, ratio * ratio));
    }

    const alpha = targetGain > this.gain ? 0.25 : 0.06;
    const startGain = this.gain;
    let endGain = startGain;
    for (let ch = 0; ch < chCount; ch++) {
      const src = input[ch];
      const dst = output[ch];
      let g = startGain;
      for (let i = 0; i < frameLen; i++) {
        g += (targetGain - g) * alpha;
        dst[i] = src[i] * g;
      }
      if (ch === 0) endGain = g;
    }
    this.gain = endGain;
    return true;
  }
}

registerProcessor("hypercord-noise-suppressor", HyperCordNoiseSuppressorProcessor);

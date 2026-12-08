// Gesture-unlocked shared AudioContext & WebAudio playback for Soundpad (fixes Kanban 24826b50).
let sharedAudioCtx: AudioContext | null = null;
let gestureListenerInstalled = false;
const decodedCache = new Map<string, AudioBuffer>();

function getAudioContextCtor(): typeof AudioContext | null {
  if (typeof window === "undefined") return null;
  return (
    window.AudioContext ||
    (window as unknown as { webkitAudioContext?: typeof AudioContext }).webkitAudioContext ||
    null
  );
}

export function getUnlockedAudioContext(): AudioContext | null {
  const AC = getAudioContextCtor();
  if (!AC) return null;
  if (!sharedAudioCtx || sharedAudioCtx.state === "closed") {
    sharedAudioCtx = new AC({ latencyHint: "interactive" });
  }
  if (sharedAudioCtx.state === "suspended") {
    sharedAudioCtx.resume().catch(() => {});
  }
  return sharedAudioCtx;
}

export function installSoundpadAudioUnlock(): void {
  if (gestureListenerInstalled || typeof window === "undefined") return;
  gestureListenerInstalled = true;
  const unlock = () => {
    const ctx = getUnlockedAudioContext();
    if (ctx && ctx.state === "suspended") {
      ctx.resume().catch(() => {});
    }
  };
  window.addEventListener("pointerdown", unlock, { passive: true });
  window.addEventListener("keydown", unlock, { passive: true });
}

function playBuiltinSynth(ctx: AudioContext, key: string): void {
  const now = ctx.currentTime;
  const tone = (
    freq: number,
    t0: number,
    dur: number,
    type: OscillatorType = "sawtooth",
    vol = 0.14,
  ) => {
    const osc = ctx.createOscillator();
    const g = ctx.createGain();
    osc.type = type;
    osc.frequency.setValueAtTime(freq, now + t0);
    g.gain.setValueAtTime(vol, now + t0);
    g.gain.exponentialRampToValueAtTime(0.001, now + t0 + dur);
    osc.connect(g);
    g.connect(ctx.destination);
    osc.start(now + t0);
    osc.stop(now + t0 + dur + 0.02);
  };
  if (key === "airhorn") {
    tone(440, 0, 0.25);
    tone(554, 0, 0.25);
    tone(440, 0.28, 0.45);
  } else if (key === "rimshot") {
    tone(180, 0, 0.08, "triangle");
    tone(140, 0.12, 0.08, "triangle");
    tone(620, 0.24, 0.25, "square", 0.08);
  } else if (key === "trombone") {
    tone(392, 0, 0.25);
    tone(370, 0.27, 0.25);
    tone(349, 0.54, 0.25);
    tone(330, 0.81, 0.6);
  } else if (key === "boing") {
    const osc = ctx.createOscillator();
    const g = ctx.createGain();
    osc.type = "sine";
    osc.frequency.setValueAtTime(180, now);
    osc.frequency.exponentialRampToValueAtTime(680, now + 0.35);
    g.gain.setValueAtTime(0.2, now);
    g.gain.exponentialRampToValueAtTime(0.001, now + 0.4);
    osc.connect(g);
    g.connect(ctx.destination);
    osc.start(now);
    osc.stop(now + 0.42);
  } else {
    tone(523.25, 0, 0.1, "sine");
    tone(659.25, 0.1, 0.1, "sine");
    tone(783.99, 0.2, 0.2, "sine");
  }
}

export async function playSoundpadEffect(soundId: string, token: string): Promise<boolean> {
  if (!soundId) return false;
  installSoundpadAudioUnlock();

  if (soundId.startsWith("builtin:")) {
    const key = soundId.slice(8);
    try {
      const ctx = getUnlockedAudioContext();
      if (!ctx) return false;
      if (ctx.state === "suspended") {
        await ctx.resume().catch(() => {});
      }
      playBuiltinSynth(ctx, key);
      return true;
    } catch {
      return false;
    }
  }

  try {
    const ctx = getUnlockedAudioContext();
    if (ctx) {
      if (ctx.state === "suspended") {
        await ctx.resume().catch(() => {});
      }
      let buffer = decodedCache.get(soundId);
      if (!buffer) {
        const res = await fetch(`/api/soundpad/${encodeURIComponent(soundId)}`, {
          headers: { Authorization: `Bearer ${token}` },
        });
        if (!res.ok) return false;
        const arrBuf = await res.arrayBuffer();
        buffer = await ctx.decodeAudioData(arrBuf.slice(0));
        if (decodedCache.size > 32) {
          const oldest = decodedCache.keys().next().value;
          if (oldest) decodedCache.delete(oldest);
        }
        decodedCache.set(soundId, buffer);
      }
      const source = ctx.createBufferSource();
      source.buffer = buffer;
      source.connect(ctx.destination);
      source.start(0);
      return true;
    }
  } catch {
    // Fall through to HTMLAudioElement fallback below
  }

  try {
    const res = await fetch(`/api/soundpad/${encodeURIComponent(soundId)}`, {
      headers: { Authorization: `Bearer ${token}` },
    });
    if (!res.ok) return false;
    const blob = await res.blob();
    const url = URL.createObjectURL(blob);
    const audio = new Audio(url);
    audio.onended = () => URL.revokeObjectURL(url);
    audio.onerror = () => URL.revokeObjectURL(url);
    await audio.play();
    return true;
  } catch {
    return false;
  }
}

export function resetSoundpadAudioForTest(): void {
  decodedCache.clear();
  sharedAudioCtx = null;
  gestureListenerInstalled = false;
}

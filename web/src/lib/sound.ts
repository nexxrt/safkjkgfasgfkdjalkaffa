class WebSoundManager {
  private ctx: AudioContext | null = null;
  private ringTimer: ReturnType<typeof setInterval> | null = null;
  private customRingAudio: HTMLAudioElement | null = null;

  getCustomMessageSound(): string {
    if (typeof window === "undefined") return "";
    return localStorage.getItem("hc_custom_msg_sound") || "";
  }

  setCustomMessageSound(dataUrl: string) {
    if (typeof window === "undefined") return;
    if (dataUrl) localStorage.setItem("hc_custom_msg_sound", dataUrl);
    else localStorage.removeItem("hc_custom_msg_sound");
  }

  getCustomCallSound(): string {
    if (typeof window === "undefined") return "";
    return localStorage.getItem("hc_custom_call_sound") || "";
  }

  setCustomCallSound(dataUrl: string) {
    if (typeof window === "undefined") return;
    if (dataUrl) localStorage.setItem("hc_custom_call_sound", dataUrl);
    else localStorage.removeItem("hc_custom_call_sound");
  }

  private getCtx(): AudioContext | null {
    if (typeof window === "undefined") return null;
    if (!this.ctx) {
      const AC = window.AudioContext || (window as unknown as { webkitAudioContext: typeof AudioContext }).webkitAudioContext;
      if (AC) this.ctx = new AC({ latencyHint: "interactive" });
    }
    if (this.ctx?.state === "suspended") {
      this.ctx.resume().catch(() => {});
    }
    return this.ctx;
  }

  /**
   * Explicitly primes/resumes the shared AudioContext during a user click/tap gesture
   * so voice calls and notification audio are never silently blocked by autoplay policy.
   */
  async unlockAudioContext(): Promise<boolean> {
    const ctx = this.getCtx();
    if (!ctx) return false;
    if (ctx.state === "running") return true;
    try {
      await ctx.resume();
      return (ctx.state as AudioContextState) === "running";
    } catch {
      return false;
    }
  }

  private tone(freq: number, startOffset: number, duration: number, vol = 0.12) {
    const ctx = this.getCtx();
    if (!ctx) return;
    const osc = ctx.createOscillator();
    const gain = ctx.createGain();
    osc.type = "sine";
    osc.frequency.value = freq;
    const t = ctx.currentTime + startOffset;
    gain.gain.setValueAtTime(0.001, t);
    gain.gain.exponentialRampToValueAtTime(vol, t + 0.02);
    gain.gain.exponentialRampToValueAtTime(0.001, t + duration);
    osc.connect(gain);
    gain.connect(ctx.destination);
    osc.start(t);
    osc.stop(t + duration + 0.02);
  }

  playMessage() {
    const custom = this.getCustomMessageSound();
    if (custom) {
      try {
        const a = new Audio(custom);
        a.volume = 0.7;
        a.play().catch(() => {});
        return;
      } catch {}
    }
    this.tone(880, 0, 0.08, 0.09);
    this.tone(1174.66, 0.08, 0.12, 0.09);
  }

  playMicMute() {
    this.tone(420, 0, 0.06, 0.08);
    this.tone(300, 0.05, 0.08, 0.08);
  }

  playMicUnmute() {
    this.tone(420, 0, 0.06, 0.08);
    this.tone(620, 0.05, 0.08, 0.08);
  }

  playCallConnected() {
    this.tone(523.25, 0, 0.08, 0.1);
    this.tone(659.25, 0.08, 0.08, 0.1);
    this.tone(783.99, 0.16, 0.12, 0.12);
  }

  playCallEnd() {
    this.tone(523.25, 0, 0.09, 0.12);
    this.tone(392.0, 0.09, 0.15, 0.12);
  }

  startRingtone() {
    this.stopRingtone();
    const custom = this.getCustomCallSound();
    if (custom) {
      try {
        const a = new Audio(custom);
        a.loop = true;
        a.volume = 0.75;
        this.customRingAudio = a;
        a.play().catch(() => {});
        return;
      } catch {}
    }
    const playPattern = () => {
      this.tone(659.25, 0, 0.18, 0.15);
      this.tone(783.99, 0.19, 0.18, 0.15);
      this.tone(659.25, 0.45, 0.18, 0.15);
      this.tone(783.99, 0.64, 0.18, 0.15);
    };
    playPattern();
    this.ringTimer = setInterval(playPattern, 1800);
  }

  startOutgoingRingtone() {
    this.stopRingtone();
    const playPattern = () => {
      this.tone(440, 0, 0.4, 0.08);
      this.tone(480, 0, 0.4, 0.08);
    };
    playPattern();
    this.ringTimer = setInterval(playPattern, 2200);
  }

  stopRingtone() {
    if (this.customRingAudio) {
      try {
        this.customRingAudio.pause();
        this.customRingAudio.currentTime = 0;
      } catch {}
      this.customRingAudio = null;
    }
    if (this.ringTimer) {
      clearInterval(this.ringTimer);
      this.ringTimer = null;
    }
  }
}

export const soundManager = new WebSoundManager();

export interface HyperCordAndroidBridge {
  showNotification?: (title: string, body: string, kind?: string) => void;
  setSession?: (token: string, userId: string, baseUrl: string) => void;
  clearSession?: () => void;
  setCallNotifyMode?: (mode: string) => void;
  getFcmToken?: () => string | null;
  getInstallationId?: () => string | null;
  getServerUrl?: () => string | null;
  setServerUrl?: (capabilityToken: string, url: string) => boolean;
  saveKek?: (capabilityToken: string, kekB64: string) => boolean;
  loadKek?: (capabilityToken: string) => string | null;
  clearKek?: (capabilityToken: string) => void;
}

export function getAndroidBridge(): HyperCordAndroidBridge | null {
  if (typeof window === "undefined") return null;
  return (window as unknown as { HyperCordAndroid?: HyperCordAndroidBridge }).HyperCordAndroid || null;
}

export async function requestNotifyPermission(): Promise<NotificationPermission | "unsupported"> {
  if (typeof window === "undefined" || !("Notification" in window)) return "unsupported";
  try {
    const res = await Notification.requestPermission();
    return res;
  } catch {
    return Notification.permission;
  }
}

export function showBrowserNotification(title: string, body: string, kind = "message") {
  const android = getAndroidBridge();
  if (android?.showNotification) {
    try {
      android.showNotification(title, body, kind);
      return;
    } catch {}
  }
  const w = typeof window !== "undefined" ? (window as unknown as { chrome?: { webview?: { postMessage?: (msg: unknown) => void } } }) : null;
  if (w?.chrome?.webview?.postMessage) {
    try {
      w.chrome.webview.postMessage({ type: "notify", title, body, kind });
      return;
    } catch {}
  }
  if (typeof window === "undefined" || !("Notification" in window)) return;
  if (Notification.permission !== "granted") return;
  try {
    new Notification(title, { body });
  } catch {}
}

export async function copyToClipboard(text: string): Promise<boolean> {
  try {
    if (navigator.clipboard && window.isSecureContext) {
      await navigator.clipboard.writeText(text);
      return true;
    }
  } catch {}
  try {
    const ta = document.createElement("textarea");
    ta.value = text;
    ta.style.position = "fixed";
    ta.style.left = "-9999px";
    document.body.appendChild(ta);
    ta.select();
    const ok = document.execCommand("copy");
    document.body.removeChild(ta);
    return ok;
  } catch {
    return false;
  }
}

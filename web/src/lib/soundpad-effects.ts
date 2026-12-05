export function playSoundpadEffect(soundId: string, token: string): void {
  if (soundId.startsWith("builtin:")) {
    const key = soundId.slice(8);
    try {
      const AC =
        window.AudioContext ||
        (window as unknown as { webkitAudioContext: typeof AudioContext }).webkitAudioContext;
      const ctx = new AC({ latencyHint: "interactive" });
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
        osc.frequency.setValueAtTime(freq, ctx.currentTime + t0);
        g.gain.setValueAtTime(vol, ctx.currentTime + t0);
        g.gain.exponentialRampToValueAtTime(0.001, ctx.currentTime + t0 + dur);
        osc.connect(g);
        g.connect(ctx.destination);
        osc.start(ctx.currentTime + t0);
        osc.stop(ctx.currentTime + t0 + dur + 0.02);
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
        osc.frequency.setValueAtTime(180, ctx.currentTime);
        osc.frequency.exponentialRampToValueAtTime(680, ctx.currentTime + 0.35);
        g.gain.setValueAtTime(0.2, ctx.currentTime);
        g.gain.exponentialRampToValueAtTime(0.001, ctx.currentTime + 0.4);
        osc.connect(g);
        g.connect(ctx.destination);
        osc.start();
        osc.stop(ctx.currentTime + 0.42);
      } else {
        tone(523.25, 0, 0.1, "sine");
        tone(659.25, 0.1, 0.1, "sine");
        tone(783.99, 0.2, 0.2, "sine");
      }
      setTimeout(() => ctx.close().catch(() => {}), 1800);
    } catch {}
    return;
  }

  fetch(`/api/soundpad/${encodeURIComponent(soundId)}`, {
    headers: { Authorization: `Bearer ${token}` },
  })
    .then((r) => (r.ok ? r.blob() : null))
    .then((b) => {
      if (!b) return;
      const url = URL.createObjectURL(b);
      const audio = new Audio(url);
      audio.onended = () => URL.revokeObjectURL(url);
      audio.play().catch(() => {});
    })
    .catch(() => {});
}

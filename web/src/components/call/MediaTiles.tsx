"use client";

import React, { useEffect, useRef, useState } from "react";
import { Maximize2 } from "lucide-react";

export function VideoTile({
  stream,
  mirror,
  muted,
  volume = 1,
  label,
  statsText,
  audioOutputId,
  onFullscreen,
}: {
  stream: MediaStream;
  mirror: boolean;
  muted?: boolean;
  volume?: number;
  label: string;
  statsText?: string;
  audioOutputId?: string;
  onFullscreen?: () => void;
}) {
  const ref = useRef<HTMLVideoElement | null>(null);
  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    el.srcObject = stream;
    el.volume = Math.max(0, Math.min(1, volume));
    el.muted = Boolean(mirror || muted);
    const tryPlay = () => {
      el.play().catch(() => {});
    };
    tryPlay();
    el.addEventListener("loadedmetadata", tryPlay);
    const tracks = stream.getTracks();
    tracks.forEach((t) => t.addEventListener("unmute", tryPlay));
    return () => {
      el.removeEventListener("loadedmetadata", tryPlay);
      tracks.forEach((t) => t.removeEventListener("unmute", tryPlay));
    };
  }, [stream]);

  useEffect(() => {
    if (ref.current) {
      ref.current.volume = Math.max(0, Math.min(1, volume));
      ref.current.muted = Boolean(mirror || muted);
    }
  }, [volume, muted, mirror]);

  useEffect(() => {
    const el = ref.current as (HTMLVideoElement & { setSinkId?: (id: string) => Promise<void> }) | null;
    if (!el || !audioOutputId || mirror || typeof el.setSinkId !== "function") return;
    el.setSinkId(audioOutputId).catch(() => {});
  }, [audioOutputId, mirror]);

  return (
    <div className="relative h-full w-full">
      <video
        ref={ref}
        autoPlay
        playsInline
        muted={Boolean(mirror || muted)}
        className={`h-full w-full object-contain ${mirror ? "-scale-x-100" : ""}`}
      />
      <div className="pointer-events-none absolute bottom-2 left-2 flex flex-col gap-0.5">
        <span className="rounded bg-black/55 px-2 py-0.5 text-xs text-white/90">{label}</span>
        {statsText && (
          <span data-testid="stream-fps-ping" className="rounded bg-black/40 px-2 py-0.5 font-mono text-[11px] text-white/65">
            {statsText}
          </span>
        )}
      </div>
      {onFullscreen && (
        <button
          onClick={onFullscreen}
          title="На весь экран"
          className="absolute right-2 top-2 rounded bg-black/60 p-1.5 text-white hover:bg-black/80"
        >
          <Maximize2 className="h-4 w-4" />
        </button>
      )}
    </div>
  );
}

export function AudioStreamTile({
  stream,
  muted,
  volume = 1,
  avatarUrl,
  audioOutputId,
  label,
  onContextMenu,
}: {
  stream: MediaStream;
  muted?: boolean;
  volume?: number;
  avatarUrl?: string;
  audioOutputId?: string;
  label: string;
  onContextMenu?: (e: React.MouseEvent) => void;
}) {
  const ref = useRef<HTMLAudioElement | null>(null);
  const [blocked, setBlocked] = useState(false);
  const [speaking, setSpeaking] = useState(false);

  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    el.srcObject = stream;
    el.volume = Math.max(0, Math.min(1, volume));
    el.muted = Boolean(muted);
    const tryPlay = () => {
      el.play()
        .then(() => setBlocked(false))
        .catch(() => setBlocked(true));
    };
    tryPlay();
    const tracks = stream.getAudioTracks();
    tracks.forEach((t) => t.addEventListener("unmute", tryPlay));

    let raf = 0;
    let ctx: AudioContext | null = null;
    if (tracks.length > 0 && !muted) {
      try {
        const AC =
          window.AudioContext ||
          (window as unknown as { webkitAudioContext: typeof AudioContext }).webkitAudioContext;
        ctx = new AC({ latencyHint: "interactive" });
        const src = ctx.createMediaStreamSource(new MediaStream([tracks[0]]));
        const analyser = ctx.createAnalyser();
        analyser.fftSize = 256;
        src.connect(analyser);
        const buf = new Uint8Array(analyser.frequencyBinCount);
        const tick = () => {
          analyser.getByteTimeDomainData(buf);
          let sum = 0;
          for (let i = 0; i < buf.length; i++) {
            const v = (buf[i] - 128) / 128;
            sum += v * v;
          }
          const rms = Math.sqrt(sum / buf.length);
          setSpeaking(rms > 0.025);
          raf = requestAnimationFrame(tick);
        };
        tick();
      } catch {}
    } else {
      setSpeaking(false);
    }

    return () => {
      tracks.forEach((t) => t.removeEventListener("unmute", tryPlay));
      if (raf) cancelAnimationFrame(raf);
      ctx?.close().catch(() => {});
    };
  }, [stream, muted]);

  useEffect(() => {
    if (ref.current) {
      ref.current.volume = Math.max(0, Math.min(1, volume));
      ref.current.muted = Boolean(muted);
    }
  }, [volume, muted]);

  useEffect(() => {
    const el = ref.current as (HTMLAudioElement & { setSinkId?: (id: string) => Promise<void> }) | null;
    if (!el || !audioOutputId || typeof el.setSinkId !== "function") return;
    el.setSinkId(audioOutputId).catch(() => {});
  }, [audioOutputId]);

  return (
    <div
      data-testid="audio-stream-tile"
      onContextMenu={onContextMenu}
      className="relative flex flex-1 flex-col items-center justify-center rounded-lg border border-zinc-800 bg-zinc-900/90 p-4"
    >
      <audio ref={ref} autoPlay playsInline />
      <div
        data-speaking={speaking ? "true" : "false"}
        className={`flex h-16 w-16 items-center justify-center overflow-hidden rounded-full bg-indigo-600 text-2xl font-bold text-white shadow-lg transition-all duration-100 ${
          speaking ? "ring-4 ring-emerald-400 shadow-[0_0_20px_rgba(52,211,153,0.75)] scale-105" : "ring-2 ring-zinc-700"
        }`}
      >
        {avatarUrl ? <img src={avatarUrl} alt="" className="h-full w-full object-cover" /> : (label[0]?.toUpperCase() || "С")}
      </div>
      <div className="mt-2 text-sm font-semibold text-white">{label}</div>
      <div className="text-[11px] text-emerald-400">{muted ? "Звук выключен" : "Голос подключён"}</div>
      {blocked && (
        <button
          onClick={() => {
            ref.current?.play().then(() => setBlocked(false)).catch(() => {});
          }}
          className="mt-2 rounded bg-indigo-600 px-2.5 py-1 text-xs font-semibold text-white hover:bg-indigo-500"
        >
          🔊 Включить звук
        </button>
      )}
    </div>
  );
}

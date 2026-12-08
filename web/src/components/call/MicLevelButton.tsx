"use client";

import React, { memo, useEffect, useRef, useState } from "react";
import { Mic, MicOff } from "lucide-react";

export interface MicLevelButtonProps {
  localStream: MediaStream | null;
  micOn: boolean;
  callStatus: "idle" | "calling" | "ringing" | "connected";
  onToggleMic: () => void;
  onSpeakingChange?: (speaking: boolean) => void;
}

/**
 * Isolates the 60 FPS WebAudio AnalyserNode mic-level animation loop so
 * the root page component never re-renders on audio frames.
 */
export const MicLevelButton = memo(function MicLevelButton({
  localStream,
  micOn,
  callStatus,
  onToggleMic,
  onSpeakingChange,
}: MicLevelButtonProps) {
  const [micLevel, setMicLevel] = useState(0);
  const speakingRef = useRef(false);
  const onSpeakingChangeRef = useRef(onSpeakingChange);
  onSpeakingChangeRef.current = onSpeakingChange;

  useEffect(() => {
    if (!localStream || !micOn || callStatus === "idle") {
      setMicLevel(0);
      if (speakingRef.current) {
        speakingRef.current = false;
        onSpeakingChangeRef.current?.(false);
      }
      return;
    }
    const audioTracks = localStream.getAudioTracks();
    if (audioTracks.length === 0) return;

    let raf = 0;
    let ctx: AudioContext | null = null;
    try {
      const AC =
        window.AudioContext ||
        (window as unknown as { webkitAudioContext: typeof AudioContext }).webkitAudioContext;
      ctx = new AC({ latencyHint: "interactive" });
      const src = ctx.createMediaStreamSource(new MediaStream([audioTracks[0]]));
      const analyser = ctx.createAnalyser();
      analyser.fftSize = 256;
      src.connect(analyser);
      const buf = new Uint8Array(analyser.frequencyBinCount);
      const sample = () => {
        analyser.getByteTimeDomainData(buf);
        let sum = 0;
        for (let i = 0; i < buf.length; i++) {
          const v = (buf[i] - 128) / 128;
          sum += v * v;
        }
        const rms = Math.sqrt(sum / buf.length);
        const level = Math.min(100, Math.round(rms * 350));
        setMicLevel(level);
        const isSpeaking = level > 12;
        if (isSpeaking !== speakingRef.current) {
          speakingRef.current = isSpeaking;
          onSpeakingChangeRef.current?.(isSpeaking);
        }
        raf = requestAnimationFrame(sample);
      };
      sample();
    } catch {}
    return () => {
      if (raf) cancelAnimationFrame(raf);
      ctx?.close().catch(() => {});
    };
  }, [localStream, micOn, callStatus]);

  return (
    <button
      data-testid="toggle-mic-btn"
      onClick={onToggleMic}
      className={`relative overflow-hidden rounded-full p-2.5 ${micOn ? "bg-zinc-700" : "bg-rose-600"}`}
    >
      {micOn && (
        <div
          data-testid="mic-level-fill"
          style={{ height: `${Math.max(8, micLevel)}%` }}
          className="pointer-events-none absolute inset-x-0 bottom-0 overflow-hidden transition-all duration-100"
        >
          <svg
            viewBox="0 0 120 20"
            preserveAspectRatio="none"
            className="h-2 w-[200%] animate-water-wave fill-emerald-400/70"
          >
            <path d="M0 10 Q 15 0 30 10 T 60 10 T 90 10 T 120 10 L 120 20 L 0 20 Z" />
          </svg>
          <div className="h-full w-full bg-emerald-400/60" />
        </div>
      )}
      <span className="relative z-10">
        {micOn ? <Mic className="h-4 w-4" /> : <MicOff className="h-4 w-4" />}
      </span>
    </button>
  );
});

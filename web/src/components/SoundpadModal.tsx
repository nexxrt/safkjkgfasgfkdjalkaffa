"use client";

import React, { useEffect, useState } from "react";
import { Trash2, Upload, Volume2, X } from "lucide-react";

export interface CustomSound {
  sound_id: string;
  name: string;
  mime: string;
  size: number;
}

const BUILTIN_SOUNDS = [
  { id: "airhorn", name: "📢 Airhorn" },
  { id: "rimshot", name: "🥁 Ba-Dum-Tss" },
  { id: "trombone", name: "🎺 Sad Trombone" },
  { id: "applause", name: "👏 Аплодисменты" },
  { id: "boing", name: "🌀 Boing" },
];

export { playSoundpadEffect } from "@/lib/soundpad-effects";

export function SoundpadModal({
  isOpen,
  token,
  onPlay,
  onClose,
}: {
  isOpen: boolean;
  token: string;
  onPlay: (soundId: string, name: string) => void;
  onClose: () => void;
}) {
  const [custom, setCustom] = useState<CustomSound[]>([]);
  const [uploading, setUploading] = useState(false);

  const load = async () => {
    try {
      const r = await fetch("/api/soundpad", { headers: { Authorization: `Bearer ${token}` } });
      if (r.ok) {
        const d = await r.json();
        setCustom(Array.isArray(d.items) ? d.items : []);
      }
    } catch {}
  };

  useEffect(() => {
    if (isOpen) load();
  }, [isOpen]);

  if (!isOpen) return null;

  return (
    <div data-testid="soundpad-modal" className="animate-backdrop-in fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-4" onClick={onClose}>
      <div className="animate-modal-in w-full max-w-lg rounded-2xl border border-white/10 bg-[#242429] p-5 shadow-2xl" onClick={(e) => e.stopPropagation()}>
        <div className="mb-4 flex items-center justify-between">
          <h3 className="flex items-center gap-2 text-base font-bold text-[#f3f3f6]">
            <Volume2 className="h-4 w-4 text-[#89acd7]" /> Soundpad (общий для комнаты)
          </h3>
          <button type="button" onClick={onClose} aria-label="Закрыть Soundpad" className="text-[#9e9eaa] hover:text-white"><X className="h-4 w-4" /></button>
        </div>

        <div className="mb-3 text-[11px] font-bold uppercase text-[#9e9eaa]">Встроенные звуки</div>
        <div className="grid grid-cols-2 sm:grid-cols-3 gap-2 mb-4">
          {BUILTIN_SOUNDS.map((s) => (
            <button
              key={s.id}
              type="button"
              data-testid={`soundpad-builtin-${s.id}`}
              onClick={() => onPlay(`builtin:${s.id}`, s.name)}
              className="rounded-lg border border-white/10 bg-[#1a1a1f] px-3 py-2 text-xs font-semibold text-[#e2e2e8] hover:border-[#6986a8] hover:bg-[#6986a8]/20"
            >
              {s.name}
            </button>
          ))}
        </div>

        <div className="mb-2 flex items-center justify-between">
          <span className="text-[11px] font-bold uppercase text-[#9e9eaa]">Пользовательские звуки на сервере</span>
          <label className="flex cursor-pointer items-center gap-1.5 rounded-lg bg-[#6986a8] px-3 py-1 text-xs font-semibold text-white hover:bg-[#7b97b8]">
            <Upload className="h-3.5 w-3.5" /> {uploading ? "Загрузка..." : "Загрузить (MP3/WAV ≤2МБ)"}
            <input
              type="file"
              accept="audio/*"
              className="hidden"
              onChange={async (e) => {
                const f = e.target.files?.[0];
                e.target.value = "";
                if (!f) return;
                setUploading(true);
                try {
                  const arr = new Uint8Array(await f.arrayBuffer());
                  let bin = "";
                  for (let i = 0; i < arr.length; i++) bin += String.fromCharCode(arr[i]);
                  const b64 = btoa(bin);
                  await fetch("/api/soundpad", {
                    method: "POST",
                    headers: { "Content-Type": "application/json", Authorization: `Bearer ${token}` },
                    body: JSON.stringify({ name: f.name.replace(/\.[^.]+$/, ""), mime: f.type || "audio/mpeg", data_b64: b64 }),
                  });
                  await load();
                } finally {
                  setUploading(false);
                }
              }}
            />
          </label>
        </div>

        <div className="max-h-48 space-y-1.5 overflow-y-auto">
          {custom.length === 0 ? (
            <div className="py-4 text-center text-xs text-[#8a8a98]">Пока нет загруженных звуков</div>
          ) : (
            custom.map((c) => (
              <div key={c.sound_id} className="flex items-center justify-between rounded-lg border border-white/10 bg-[#1a1a1f] px-3 py-1.5 text-xs">
                <button
                  type="button"
                  onClick={() => onPlay(c.sound_id, c.name)}
                  className="flex flex-1 items-center gap-2 text-left font-semibold text-[#e2e2e8] hover:text-[#9dc4ef]"
                >
                  <Volume2 className="h-3.5 w-3.5 text-[#78cdb3]" /> {c.name}
                </button>
                <button
                  type="button"
                  onClick={async () => {
                    await fetch(`/api/soundpad/${c.sound_id}`, { method: "DELETE", headers: { Authorization: `Bearer ${token}` } });
                    setCustom((prev) => prev.filter((x) => x.sound_id !== c.sound_id));
                  }}
                  className="ml-2 text-[#8a8a98] hover:text-[#f18a8e]"
                >
                  <Trash2 className="h-3.5 w-3.5" />
                </button>
              </div>
            ))
          )}
        </div>
      </div>
    </div>
  );
}

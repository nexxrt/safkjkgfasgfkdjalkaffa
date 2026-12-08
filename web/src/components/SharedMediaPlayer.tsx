"use client";

import React, { useEffect, useRef, useState } from "react";
import { Maximize2, Minimize2, Music, Pause, Play, Plus, RefreshCw, SkipForward, Upload, Volume2, X } from "lucide-react";
import {
  normalizeSharedMediaURL,
  parseYouTubeId,
  type SharedMediaQueueItem,
  type SharedMediaState,
} from "../lib/shared-media-types";

export {
  normalizeSharedMediaURL,
  parseYouTubeId,
  type SharedMediaQueueItem,
  type SharedMediaState,
};

export function SharedMediaPlayer({
  media,
  token,
  channelId,
  pingMs = 0,
  onSync,
  onClose,
}: {
  media: SharedMediaState | null;
  token?: string;
  channelId: string;
  pingMs?: number;
  onSync: (action: "load" | "play" | "pause" | "seek" | "close" | "queue", url?: string, title?: string, time?: number, queue?: SharedMediaQueueItem[]) => void;
  onClose: () => void;
}) {
  const [urlInput, setUrlInput] = useState(media?.url || "");
  const [uploading, setUploading] = useState(false);
  const [resolvedBlobUrl, setResolvedBlobUrl] = useState<string | null>(null);
  const [resolvedIsVideo, setResolvedIsVideo] = useState(false);
  const [autoplayBlocked, setAutoplayBlocked] = useState(false);
  const [volume, setVolume] = useState(0.6);
  const [urlError, setUrlError] = useState<string | null>(null);
  const [playerSize, setPlayerSize] = useState<{ w: number; h: number }>({ w: 480, h: 270 });
  const audioRef = useRef<HTMLAudioElement | null>(null);
  const videoRef = useRef<HTMLVideoElement | null>(null);
  const fileInputRef = useRef<HTMLInputElement | null>(null);
  const iframeRef = useRef<HTMLIFrameElement | null>(null);
  const ytTimeRef = useRef<number>(0);
  const lastYtIdRef = useRef<string | null>(null);

  const safeMediaURL = media?.url ? normalizeSharedMediaURL(media.url) : null;
  const ytId = safeMediaURL ? parseYouTubeId(safeMediaURL) : null;
  const isInternalMedia = Boolean(safeMediaURL && safeMediaURL.startsWith("/api/media/"));
  const isVideo = Boolean(
    !ytId &&
      (resolvedIsVideo ||
        (safeMediaURL && /\.(mp4|webm)(\?|$)/i.test(safeMediaURL)) ||
        (media?.title && /\.(mp4|webm)$/i.test(media.title)))
  );
  const effectiveMediaSrc = isInternalMedia ? resolvedBlobUrl : safeMediaURL;
  const queue = media?.queue || [];

  useEffect(() => {
    if (safeMediaURL) setUrlInput(safeMediaURL);
  }, [safeMediaURL]);

  // Fetch authenticated /api/media/... into a local blob URL
  useEffect(() => {
    if (!isInternalMedia || !safeMediaURL) {
      setResolvedBlobUrl(null);
      setResolvedIsVideo(false);
      return;
    }
    let alive = true;
    let objectUrl: string | null = null;
    fetch(safeMediaURL, {
      headers: token ? { Authorization: `Bearer ${token}` } : undefined,
    })
      .then((res) => {
        if (!res.ok) throw new Error(`HTTP ${res.status}`);
        return res.blob();
      })
      .then((blob) => {
        if (!alive) return;
        setResolvedIsVideo(blob.type.startsWith("video/"));
        objectUrl = URL.createObjectURL(blob);
        setResolvedBlobUrl(objectUrl);
      })
      .catch(() => {
        if (alive) {
          setResolvedBlobUrl(null);
          setUrlError("Не удалось загрузить медиафайл с сервера.");
        }
      });
    return () => {
      alive = false;
      if (objectUrl) URL.revokeObjectURL(objectUrl);
    };
  }, [isInternalMedia, safeMediaURL, token]);

  // Reset tracked YouTube timestamp only when video ID changes
  useEffect(() => {
    if (ytId !== lastYtIdRef.current) {
      lastYtIdRef.current = ytId;
      ytTimeRef.current = media?.time || 0;
    }
  }, [ytId, media?.time]);

  // Listen for YouTube IFrame postMessage time updates
  useEffect(() => {
    if (!ytId) return;
    const onMessage = (e: MessageEvent) => {
      if (typeof e.data !== "string") return;
      if (e.origin !== "https://www.youtube.com" && e.origin !== "https://www.youtube-nocookie.com") return;
      try {
        const msg = JSON.parse(e.data);
        if (msg?.event === "infoDelivery" && typeof msg?.info?.currentTime === "number") {
          ytTimeRef.current = msg.info.currentTime;
        }
      } catch {
        // ignore non-JSON
      }
    };
    window.addEventListener("message", onMessage);
    return () => window.removeEventListener("message", onMessage);
  }, [ytId]);

  const getExpectedTime = (m: SharedMediaState) => {
    if (!m.playing) return m.time;
    const elapsedSec = Math.max(0, (Date.now() - m.updatedAt) / 1000);
    const halfRttSec = Math.min(0.5, Math.max(0, pingMs) / 2000);
    return m.time + elapsedSec + halfRttSec;
  };

  // Sync HTML5 audio/video playback for direct or uploaded media
  const syncHtml5Element = () => {
    const el = isVideo ? videoRef.current : audioRef.current;
    if (!el || !media || !effectiveMediaSrc || ytId) return;
    el.volume = volume;
    const expectedTime = getExpectedTime(media);
    if (Number.isFinite(expectedTime) && Math.abs(el.currentTime - expectedTime) > 0.35) {
      try {
        el.currentTime = expectedTime;
        el.playbackRate = 1.0;
      } catch {}
    }
    if (media.playing) {
      el.play()
        .then(() => setAutoplayBlocked(false))
        .catch(() => setAutoplayBlocked(true));
    } else {
      el.pause();
      el.playbackRate = 1.0;
      setAutoplayBlocked(false);
    }
  };

  useEffect(() => {
    syncHtml5Element();
  }, [media, effectiveMediaSrc, isVideo, ytId, volume]); // eslint-disable-line react-hooks/exhaustive-deps

  // Sync YouTube iframe via postMessage without reloading src
  useEffect(() => {
    const frame = iframeRef.current;
    if (!frame || !media || !ytId) return;
    const sendCmd = (func: string, args: unknown[] = []) => {
      frame.contentWindow?.postMessage(
        JSON.stringify({ event: "command", func, args }),
        "https://www.youtube.com"
      );
    };
    sendCmd("setVolume", [Math.round(volume * 100)]);
    const expectedTime = getExpectedTime(media);
    if (Number.isFinite(expectedTime) && Math.abs(ytTimeRef.current - expectedTime) > 0.8) {
      sendCmd("seekTo", [expectedTime, true]);
      ytTimeRef.current = expectedTime;
    }
    if (media.playing) {
      sendCmd("playVideo");
    } else {
      sendCmd("pauseVideo");
    }
  }, [media, ytId, volume]);

  // High-precision drift correction (1.5s interval, smooth playbackRate convergence for HTML5, 0.8s threshold for YouTube)
  useEffect(() => {
    if (!media || !media.playing || !safeMediaURL) return;
    const id = setInterval(() => {
      const expectedTime = getExpectedTime(media);
      if (!Number.isFinite(expectedTime)) return;
      if (ytId && iframeRef.current) {
        if (Math.abs(ytTimeRef.current - expectedTime) > 0.8) {
          iframeRef.current.contentWindow?.postMessage(
            JSON.stringify({ event: "command", func: "seekTo", args: [expectedTime, true] }),
            "https://www.youtube.com"
          );
          ytTimeRef.current = expectedTime;
        }
      } else {
        const el = isVideo ? videoRef.current : audioRef.current;
        if (el && !el.paused) {
          const drift = expectedTime - el.currentTime;
          if (Math.abs(drift) > 0.6) {
            try {
              el.currentTime = expectedTime;
              el.playbackRate = 1.0;
            } catch {}
          } else if (Math.abs(drift) > 0.15) {
            el.playbackRate = drift > 0 ? 1.04 : 0.96;
          } else if (el.playbackRate !== 1.0) {
            el.playbackRate = 1.0;
          }
        }
      }
    }, 1500);
    return () => clearInterval(id);
  }, [media, safeMediaURL, ytId, isVideo, pingMs]);

  const deriveTitle = (normalized: string) => {
    const parsedYt = parseYouTubeId(normalized);
    if (parsedYt) return `YouTube (${parsedYt})`;
    if (normalized.startsWith("/api/media/")) return "Медиафайл";
    try {
      return decodeURIComponent(new URL(normalized).pathname.split("/").pop() || "Audio Track");
    } catch {
      return "Audio Track";
    }
  };

  const handleLoad = (e: React.FormEvent) => {
    e.preventDefault();
    const normalized = normalizeSharedMediaURL(urlInput);
    if (!normalized) {
      setUrlError("Нужна HTTPS-ссылка на YouTube/аудио/видео или загрузите файл кнопкой «Файл».");
      return;
    }
    setUrlError(null);
    const title = deriveTitle(normalized);
    ytTimeRef.current = 0;
    onSync("load", normalized, title, 0, queue);
  };

  const handleAddToQueue = () => {
    const normalized = normalizeSharedMediaURL(urlInput);
    if (!normalized) {
      setUrlError("Укажите корректную HTTPS-ссылку для добавления в очередь.");
      return;
    }
    setUrlError(null);
    const nextQueue = [...queue, { url: normalized, title: deriveTitle(normalized) }];
    if (!media?.url) {
      onSync("load", normalized, deriveTitle(normalized), 0, []);
    } else {
      onSync("queue", media.url, media.title, media.time, nextQueue);
    }
    setUrlInput("");
  };

  const handleSkipNext = () => {
    if (queue.length === 0) return;
    const [next, ...rest] = queue;
    ytTimeRef.current = 0;
    onSync("load", next.url, next.title, 0, rest);
  };

  const handleRemoveFromQueue = (idx: number) => {
    const rest = queue.filter((_, i) => i !== idx);
    if (media?.url) {
      onSync("queue", media.url, media.title, media.time, rest);
    }
  };

  const handleUploadFile = async (e: React.ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    e.target.value = "";
    if (!file) return;
    if (file.size > 25 * 1024 * 1024) {
      setUrlError("Максимальный размер медиафайла — 25 МБ.");
      return;
    }
    setUploading(true);
    setUrlError(null);
    try {
      const fd = new FormData();
      fd.append("file", file);
      const uploadChannelId = channelId.trim() || "general";
      const res = await fetch("/api/media/upload?channel_id=" + encodeURIComponent(uploadChannelId), {
        method: "POST",
        headers: token ? { Authorization: `Bearer ${token}` } : undefined,
        body: fd,
      });
      if (!res.ok) {
        const msg = await res.text().catch(() => "");
        throw new Error(msg || `HTTP ${res.status}`);
      }
      const data = await res.json();
      const uploadedUrl = data.url as string;
      const uploadedTitle = (data.title as string) || file.name;
      if (media?.url && media.playing) {
        onSync("queue", media.url, media.title, media.time, [...queue, { url: uploadedUrl, title: uploadedTitle }]);
      } else {
        onSync("load", uploadedUrl, uploadedTitle, 0, queue);
      }
    } catch {
      setUrlError("Не удалось загрузить файл. Поддерживаются MP3, OGG, WAV, M4A, AAC, OPUS, FLAC, MP4 и WebM до 25 МБ.");
    } finally {
      setUploading(false);
    }
  };

  const startResize = (e: React.PointerEvent) => {
    e.preventDefault();
    const startX = e.clientX;
    const startY = e.clientY;
    const startW = playerSize.w;
    const startH = playerSize.h;
    const onMove = (ev: PointerEvent) => {
      const nextW = Math.max(280, Math.min(window.innerWidth - 48, startW + (ev.clientX - startX)));
      const nextH = Math.max(140, Math.min(window.innerHeight - 180, startH + (ev.clientY - startY)));
      setPlayerSize({ w: Math.round(nextW), h: Math.round(nextH) });
    };
    const onUp = () => {
      window.removeEventListener("pointermove", onMove);
      window.removeEventListener("pointerup", onUp);
    };
    window.addEventListener("pointermove", onMove);
    window.addEventListener("pointerup", onUp);
  };

  return (
    <div
      data-testid="shared-media-player"
      className="animate-menu-in border-b border-zinc-800 bg-[#232428] px-4 py-2.5 text-xs text-zinc-200"
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-2 min-w-0">
          <Music className="h-4 w-4 shrink-0 text-indigo-400" />
          <span className="font-semibold text-white">Общий плеер</span>
          {media?.url && (
            <span className="truncate max-w-[220px] text-zinc-400" title={media.title || media.url}>
              {media.title} {media.fromUser ? `· ${media.fromUser}` : ""}
            </span>
          )}
        </div>

        <form onSubmit={handleLoad} className="flex flex-1 min-w-[220px] max-w-lg items-center gap-1.5">
          <input
            data-testid="media-url-input"
            value={urlInput}
            onChange={(e) => {
              setUrlInput(e.target.value);
              setUrlError(null);
            }}
            placeholder="Ссылка на MP3/MP4/YouTube или загрузите файл..."
            className="flex-1 rounded-md border border-zinc-700 bg-[#1e1f22] px-2.5 py-1 text-xs text-white outline-none focus:border-indigo-500"
          />
          <button
            data-testid="media-load-btn"
            type="submit"
            className="rounded-md bg-indigo-600 px-2.5 py-1 font-medium text-white hover:bg-indigo-500"
          >
            Включить
          </button>
          <button
            type="button"
            onClick={handleAddToQueue}
            title="Добавить ссылку в очередь"
            className="rounded-md bg-zinc-700 px-2 py-1 text-zinc-200 hover:bg-zinc-600"
          >
            <Plus className="h-3.5 w-3.5" />
          </button>
          <input
            ref={fileInputRef}
            type="file"
            accept="audio/*,video/mp4,video/webm"
            onChange={handleUploadFile}
            className="hidden"
          />
          <button
            type="button"
            disabled={uploading}
            onClick={() => fileInputRef.current?.click()}
            title="Загрузить аудио или видео (до 25 МБ)"
            className="flex items-center gap-1 rounded-md bg-zinc-700 px-2 py-1 font-medium text-zinc-200 hover:bg-zinc-600 disabled:opacity-50"
          >
            <Upload className="h-3.5 w-3.5" />
            <span className="hidden sm:inline">{uploading ? "..." : "Файл"}</span>
          </button>
        </form>

        {urlError && (
          <p role="alert" className="w-full text-[11px] text-red-300">
            {urlError}
          </p>
        )}

        <div className="flex items-center gap-2">
          {media?.url && safeMediaURL && (
            <>
              <button
                data-testid="media-play-toggle"
                onClick={() => {
                  const activeEl = isVideo ? videoRef.current : audioRef.current;
                  const curTime = !ytId
                    ? (activeEl ? activeEl.currentTime : media.time)
                    : ytTimeRef.current;
                  onSync(media.playing ? "pause" : "play", media.url, media.title, curTime, queue);
                }}
                className="flex items-center gap-1 rounded-md bg-zinc-700 px-2.5 py-1 text-white hover:bg-zinc-600"
                title={media.playing ? "Пауза" : "Играть"}
              >
                {media.playing ? <Pause className="h-3.5 w-3.5" /> : <Play className="h-3.5 w-3.5" />}
                <span>{media.playing ? "Пауза" : "Старт"}</span>
              </button>
              <button
                type="button"
                onClick={() => {
                  const activeEl = isVideo ? videoRef.current : audioRef.current;
                  const curTime = !ytId
                    ? (activeEl ? activeEl.currentTime : media.time)
                    : ytTimeRef.current;
                  onSync("seek", media.url, media.title, curTime, queue);
                }}
                title="Синхронизировать таймкод со всеми"
                className="rounded-md bg-zinc-700 p-1 text-zinc-200 hover:bg-zinc-600"
              >
                <RefreshCw className="h-3.5 w-3.5" />
              </button>
            </>
          )}
          {queue.length > 0 && (
            <button
              type="button"
              onClick={handleSkipNext}
              title={`Следующий трек (${queue[0].title})`}
              className="flex items-center gap-1 rounded-md bg-zinc-700 px-2 py-1 text-zinc-200 hover:bg-zinc-600"
            >
              <SkipForward className="h-3.5 w-3.5" />
              <span className="text-[10px]">{queue.length}</span>
            </button>
          )}
          {(ytId || isVideo) && (
            <div className="flex items-center gap-1">
              <button
                data-testid="media-size-compact"
                onClick={() => setPlayerSize({ w: 320, h: 180 })}
                className="rounded bg-[#1e1f22] px-1.5 py-0.5 text-[10px] text-zinc-300 hover:bg-zinc-700"
                title="Маленький размер"
              >
                <Minimize2 className="h-3 w-3" />
              </button>
              <button
                data-testid="media-size-large"
                onClick={() => setPlayerSize({ w: 760, h: 428 })}
                className="rounded bg-[#1e1f22] px-1.5 py-0.5 text-[10px] text-zinc-300 hover:bg-zinc-700"
                title="Большой размер"
              >
                <Maximize2 className="h-3 w-3" />
              </button>
            </div>
          )}
          <div className="flex items-center gap-1">
            <Volume2 className="h-3.5 w-3.5 text-zinc-400" />
            <input
              type="range"
              min={0}
              max={1}
              step={0.05}
              value={volume}
              onChange={(e) => setVolume(Number(e.target.value))}
              className="w-16 accent-indigo-500"
              title="Громкость"
            />
          </div>
          <button
            onClick={onClose}
            className="rounded p-1 text-zinc-400 hover:bg-zinc-700 hover:text-white"
            title="Скрыть плеер"
          >
            <X className="h-4 w-4" />
          </button>
        </div>
      </div>

      {autoplayBlocked && media?.playing && (
        <div className="mt-2 flex items-center justify-between rounded-md bg-amber-500/20 px-3 py-1.5 text-[11px] text-amber-200">
          <span>Браузер заблокировал автозапуск звука. Нажмите, чтобы синхронизировать воспроизведение:</span>
          <button
            type="button"
            onClick={syncHtml5Element}
            className="ml-2 rounded bg-amber-500 px-2.5 py-0.5 font-semibold text-black hover:bg-amber-400"
          >
            ▶ Включить
          </button>
        </div>
      )}

      {media?.url && safeMediaURL && (
        <div className="mt-2">
          {ytId ? (
            <div
              data-testid="media-player-box"
              className="relative inline-block max-w-full rounded-lg border border-zinc-700 bg-black overflow-hidden"
              style={{ width: `${playerSize.w}px`, height: `${playerSize.h}px` }}
            >
              <iframe
                ref={iframeRef}
                key={ytId}
                src={`https://www.youtube.com/embed/${ytId}?enablejsapi=1&autoplay=1&playsinline=1&rel=0${
                  typeof window !== "undefined" && window.location.origin.startsWith("http")
                    ? `&origin=${encodeURIComponent(window.location.origin)}`
                    : ""
                }`}
                title={media.title}
                referrerPolicy="strict-origin-when-cross-origin"
                allow="accelerometer; autoplay; clipboard-write; encrypted-media; gyroscope; picture-in-picture; web-share"
                allowFullScreen
                onLoad={() => {
                  const frame = iframeRef.current;
                  if (!frame) return;
                  frame.contentWindow?.postMessage(JSON.stringify({ event: "listening", id: 1 }), "https://www.youtube.com");
                  const expectedTime = media.playing
                    ? media.time + Math.max(0, (Date.now() - media.updatedAt) / 1000)
                    : media.time;
                  if (expectedTime > 1) {
                    setTimeout(() => {
                      frame.contentWindow?.postMessage(JSON.stringify({ event: "command", func: "seekTo", args: [expectedTime, true] }), "https://www.youtube.com");
                    }, 300);
                  }
                  if (!media.playing) {
                    setTimeout(() => {
                      frame.contentWindow?.postMessage(JSON.stringify({ event: "command", func: "pauseVideo", args: [] }), "https://www.youtube.com");
                    }, 350);
                  }
                }}
                className="h-full w-full"
              />
              <div
                data-testid="media-resize-handle"
                onPointerDown={startResize}
                title="Потяните, чтобы изменить размер плеера"
                className="absolute bottom-0 right-0 h-4 w-4 cursor-nwse-resize bg-indigo-600/80 hover:bg-indigo-500 rounded-tl"
              />
            </div>
          ) : isVideo ? (
            <div
              data-testid="media-player-box"
              className="relative inline-block max-w-full rounded-lg border border-zinc-700 bg-black overflow-hidden"
              style={{ width: `${playerSize.w}px`, height: `${playerSize.h}px` }}
            >
              {effectiveMediaSrc ? (
                <video
                  ref={videoRef}
                  key={effectiveMediaSrc}
                  src={effectiveMediaSrc}
                  controls
                  autoPlay={media.playing}
                  onCanPlay={syncHtml5Element}
                  onEnded={handleSkipNext}
                  className="h-full w-full bg-black"
                />
              ) : (
                <div className="flex h-full w-full items-center justify-center text-zinc-400">
                  Загрузка видео...
                </div>
              )}
              <div
                data-testid="media-resize-handle"
                onPointerDown={startResize}
                title="Потяните, чтобы изменить размер плеера"
                className="absolute bottom-0 right-0 h-4 w-4 cursor-nwse-resize bg-indigo-600/80 hover:bg-indigo-500 rounded-tl"
              />
            </div>
          ) : effectiveMediaSrc ? (
            <audio
              ref={audioRef}
              key={effectiveMediaSrc}
              src={effectiveMediaSrc}
              controls
              autoPlay={media.playing}
              onCanPlay={syncHtml5Element}
              onEnded={handleSkipNext}
              className="h-8 w-full max-w-xl"
            />
          ) : (
            <div className="text-[11px] text-zinc-400">Загрузка аудио...</div>
          )}
        </div>
      )}

      {queue.length > 0 && (
        <div className="mt-2 flex flex-wrap items-center gap-1.5 border-t border-zinc-800 pt-1.5">
          <span className="text-[10px] font-semibold uppercase tracking-wider text-zinc-500">Очередь:</span>
          {queue.slice(0, 6).map((item, idx) => (
            <span
              key={`${item.url}-${idx}`}
              className="inline-flex items-center gap-1 rounded bg-[#1e1f22] px-2 py-0.5 text-[11px] text-zinc-300"
            >
              <span className="max-w-[140px] truncate">{item.title}</span>
              <button
                type="button"
                onClick={() => handleRemoveFromQueue(idx)}
                className="text-zinc-500 hover:text-red-400"
                title="Удалить из очереди"
              >
                <X className="h-3 w-3" />
              </button>
            </span>
          ))}
          {queue.length > 6 && (
            <span className="text-[10px] text-zinc-500">+{queue.length - 6}</span>
          )}
        </div>
      )}
    </div>
  );
}

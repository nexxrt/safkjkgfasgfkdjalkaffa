"use client";

import React, { useEffect, useRef, useState } from "react";
import { Download, Image as ImageIcon } from "lucide-react";
import type { ChatMessage } from "@/lib/chat-types";
import type { FileTransferProgress } from "@/lib/file-transfer-v3";
import { formatBytes } from "@/lib/app-types";
import { getCachedImageUrl, setCachedImageUrl } from "@/lib/decrypted-image-cache";

export function FileTransferBar({ transfer }: { transfer?: FileTransferProgress | null }) {
  if (!transfer) return null;
  const phaseLabel =
    transfer.phase === "compressing"
      ? "Сжатие фото"
      : transfer.phase === "encrypting"
        ? "Шифрование"
        : transfer.phase === "uploading"
          ? "Загрузка"
          : transfer.phase === "downloading"
            ? "Скачивание"
            : transfer.phase === "decrypting"
              ? "Расшифровка"
              : transfer.phase === "done"
                ? "Готово"
                : "Ошибка";
  return (
    <div
      data-testid={transfer.direction === "upload" ? "file-upload-progress" : "file-download-progress"}
      className="mt-1.5 w-full max-w-sm rounded-lg border border-zinc-700/80 bg-[#1e1f22] px-2.5 py-1.5 text-[11px]"
    >
      <div className="mb-1 flex items-center justify-between gap-2 text-zinc-300">
        <span className="truncate font-medium">
          {phaseLabel}: {transfer.fileName}
        </span>
        <span className="shrink-0 font-mono text-[10px] text-indigo-300">
          {transfer.percent}%
          {transfer.totalBytes > 0
            ? ` (${formatBytes(transfer.loadedBytes)} / ${formatBytes(transfer.totalBytes)})`
            : ""}
        </span>
      </div>
      <div className="h-1.5 w-full overflow-hidden rounded-full bg-zinc-800">
        <div
          className={`h-full transition-all duration-150 ${
            transfer.phase === "error"
              ? "bg-rose-500"
              : transfer.phase === "done"
                ? "bg-emerald-500"
                : "bg-indigo-500"
          }`}
          style={{ width: `${Math.max(4, transfer.percent)}%` }}
        />
      </div>
      {transfer.error && <div className="mt-1 text-[10px] text-rose-400">{transfer.error}</div>}
    </div>
  );
}

export function FileGridThumb({
  msg,
  loader,
}: {
  msg: ChatMessage;
  loader: () => Promise<Uint8Array | null>;
}) {
  const cacheKey = `${msg.message_id}:${msg.file_blob_id || ""}`;
  const [url, setUrl] = useState<string | null>(() => getCachedImageUrl(cacheKey));
  const loaderRef = useRef(loader);
  loaderRef.current = loader;

  useEffect(() => {
    const cached = getCachedImageUrl(cacheKey);
    if (cached) {
      setUrl(cached);
      return;
    }
    let alive = true;
    loaderRef.current().then((bytes) => {
      if (alive && bytes) {
        const objUrl = URL.createObjectURL(new Blob([bytes as BlobPart]));
        setCachedImageUrl(cacheKey, objUrl);
        setUrl(objUrl);
      }
    });
    return () => {
      alive = false;
    };
  }, [cacheKey]);

  if (!url) return <ImageIcon className="h-6 w-6 animate-pulse text-indigo-400/70" />;
  return <img src={url} alt={msg.file_name || "preview"} className="h-full w-full object-cover" />;
}

export function ImageAttachment({
  msg,
  loader,
  transfer,
  onZoom,
  onSaveAs,
  onImageLoaded,
}: {
  msg: ChatMessage;
  loader: () => Promise<Uint8Array | null>;
  transfer?: FileTransferProgress | null;
  onZoom: (url: string) => void;
  onSaveAs: () => void;
  onImageLoaded?: () => void;
}) {
  const cacheKey = `${msg.message_id}:${msg.file_blob_id || ""}`;
  const [url, setUrl] = useState<string | null>(() => getCachedImageUrl(cacheKey));
  const [imgLoaded, setImgLoaded] = useState(() => Boolean(getCachedImageUrl(cacheKey)));
  const loaderRef = useRef(loader);
  loaderRef.current = loader;
  const reservedStyle =
    msg.file_width && msg.file_height
      ? {
          aspectRatio: `${msg.file_width} / ${msg.file_height}`,
          maxHeight: "16rem",
          width: `${Math.min(384, Math.max(160, Math.round((msg.file_width / msg.file_height) * 256)))}px`,
        }
      : undefined;

  useEffect(() => {
    const cached = getCachedImageUrl(cacheKey);
    if (cached) {
      setUrl(cached);
      return;
    }
    let alive = true;
    loaderRef.current().then((bytes) => {
      if (alive && bytes) {
        const objUrl = URL.createObjectURL(new Blob([bytes as BlobPart]));
        setCachedImageUrl(cacheKey, objUrl);
        setUrl(objUrl);
      }
    });
    return () => {
      alive = false;
    };
  }, [cacheKey]);

  if (!url) {
    return (
      <div>
        <div
          style={reservedStyle}
          className="mt-1.5 flex h-48 w-64 max-w-full animate-pulse items-center justify-center rounded-lg border border-zinc-700/60 bg-zinc-800/70 text-xs text-zinc-500"
          aria-label="Расшифровка изображения"
        >
          Расшифровка изображения...
        </div>
        <FileTransferBar transfer={transfer} />
      </div>
    );
  }
  return (
    <div>
      <div className="group/img relative mt-1.5 inline-block max-w-sm">
        {!imgLoaded && (
          <div
            style={reservedStyle}
            className="h-48 w-64 max-w-full animate-pulse rounded-lg border border-zinc-700/60 bg-zinc-800/70"
          />
        )}
        <img
          src={url}
          alt={msg.file_name || "image"}
          width={msg.file_width}
          height={msg.file_height}
          onLoad={() => {
            setImgLoaded(true);
            onImageLoaded?.();
          }}
          onClick={() => onZoom(url)}
          className={`max-h-64 max-w-sm cursor-pointer rounded-lg border border-zinc-700/70 object-contain transition-opacity duration-200 ${
            imgLoaded ? "opacity-100" : "absolute inset-0 h-0 w-0 opacity-0"
          }`}
        />
        <button
          data-testid="image-save-as-btn"
          onClick={(e) => {
            e.stopPropagation();
            onSaveAs();
          }}
          title={`Сохранить как... (${msg.file_name || "image"})`}
          className="absolute right-2 top-2 hidden items-center justify-center rounded-md bg-black/75 p-1.5 text-white shadow hover:bg-indigo-600 group-hover/img:flex"
        >
          <Download className="h-4 w-4" />
        </button>
      </div>
      <FileTransferBar transfer={transfer} />
    </div>
  );
}

export function MediaAttachment({
  msg,
  isVideo,
  loader,
  onSaveAs,
}: {
  msg: ChatMessage;
  isVideo?: boolean;
  loader: () => Promise<Uint8Array | null>;
  onSaveAs: () => void;
}) {
  const video = isVideo ?? /\.(mp4|webm|mov|mkv)$/i.test(msg.file_name || "");
  const [url, setUrl] = useState<string | null>(null);
  const loaderRef = useRef(loader);
  loaderRef.current = loader;

  useEffect(() => {
    let alive = true;
    let objUrl: string | null = null;
    loaderRef.current().then((bytes) => {
      if (alive && bytes) {
        const ext = (msg.file_name || "").split(".").pop()?.toLowerCase() || "";
        const mimeMap: Record<string, string> = {
          mp4: "video/mp4",
          webm: "video/webm",
          mov: "video/quicktime",
          mkv: "video/x-matroska",
          mp3: "audio/mpeg",
          wav: "audio/wav",
          ogg: "audio/ogg",
          m4a: "audio/mp4",
          flac: "audio/flac",
        };
        const mime = mimeMap[ext] || (video ? "video/mp4" : "audio/mpeg");
        objUrl = URL.createObjectURL(new Blob([bytes as BlobPart], { type: mime }));
        setUrl(objUrl);
      }
    });
    return () => {
      alive = false;
      if (objUrl) URL.revokeObjectURL(objUrl);
    };
  }, [msg.message_id, msg.file_blob_id, msg.file_name, video]);

  if (!url) {
    return (
      <div className="mt-1 text-xs text-zinc-500">
        {video ? "Расшифровка видео..." : "Расшифровка аудио..."}
      </div>
    );
  }
  return (
    <div data-testid="inline-media-player" className="mt-1.5 flex max-w-md flex-col gap-1.5 rounded-lg border border-zinc-700/70 bg-[#2b2d31] p-2">
      {video ? (
        <video src={url} controls playsInline className="max-h-72 w-full rounded bg-black" />
      ) : (
        <audio src={url} controls className="w-full" />
      )}
      <div className="flex items-center justify-between text-[11px] text-zinc-400">
        <span className="truncate">{msg.file_name || (video ? "video" : "audio")}</span>
        <button
          onClick={onSaveAs}
          title="Скачать"
          className="flex items-center gap-1 rounded bg-zinc-700 px-2 py-0.5 text-zinc-200 hover:bg-indigo-600 hover:text-white"
        >
          <Download className="h-3 w-3" /> Скачать
        </button>
      </div>
    </div>
  );
}

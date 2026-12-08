"use client";

import React, { useEffect, useState } from "react";
import { Check, Copy, ExternalLink, Play } from "lucide-react";
import { copyToClipboard } from "@/lib/sound";

interface LinkPreviewData {
  url: string;
  title?: string;
  description?: string;
  image?: string;
}

const previewCache = new Map<string, LinkPreviewData | null>();

function extractYoutubeId(url: string): string | null {
  const m = url.match(/(?:youtube\.com\/(?:watch\?v=|shorts\/)|youtu\.be\/)([a-zA-Z0-9_-]{11})/);
  return m ? m[1] : null;
}

function isGifUrl(url: string): boolean {
  return (
    /\.(gif)(\?|$)/i.test(url) ||
    /media\d*\.giphy\.com\/media\//i.test(url) ||
    /media\.tenor\.com\//i.test(url)
  );
}

function GifBubble({ url }: { url: string }) {
  const [loaded, setLoaded] = useState(false);
  const [failed, setFailed] = useState(false);

  if (failed) {
    return (
      <a
        href={url}
        target="_blank"
        rel="noreferrer"
        className="mt-1 inline-block rounded-lg border border-zinc-700/60 bg-zinc-800/60 px-3 py-2 text-xs text-indigo-400 hover:underline"
      >
        GIF (открыть)
      </a>
    );
  }

  return (
    <div className="relative mt-1 inline-block max-w-full overflow-hidden rounded-lg border border-zinc-700/60 bg-zinc-800/60">
      {!loaded && (
        <div className="h-44 w-56 animate-pulse bg-zinc-800/90" aria-label="Загрузка GIF" />
      )}
      <img
        src={url}
        alt="GIF"
        referrerPolicy="no-referrer"
        onLoad={() => setLoaded(true)}
        onError={() => setFailed(true)}
        className={`max-h-60 rounded-lg object-contain transition-opacity duration-200 ${
          loaded ? "opacity-100" : "absolute inset-0 h-0 w-0 opacity-0"
        }`}
      />
    </div>
  );
}

export const MarkdownMessage = React.memo(function MarkdownMessage({
  text,
  token,
  onOpenKanbanTask,
}: {
  text: string;
  token: string;
  onOpenKanbanTask?: (taskId: string) => void;
}) {
  const blocks = splitCodeBlocks(text);
  const urls = Array.from(new Set(text.match(/https?:\/\/[^\s]+/g) || []));

  return (
    <div className="space-y-1.5 text-sm leading-relaxed text-zinc-200 break-words">
      {blocks.map((b, idx) =>
        b.isCode ? (
          <CodeBlock key={idx} code={b.content} lang={b.lang} />
        ) : (
          <div key={idx} className="whitespace-pre-wrap">
            {renderInline(b.content, onOpenKanbanTask)}
          </div>
        )
      )}
      {urls.slice(0, 2).map((u) => {
        if (isGifUrl(u)) {
          return <GifBubble key={u} url={u} />;
        }
        const ytId = extractYoutubeId(u);
        if (ytId) {
          return <YouTubePreview key={u} videoId={ytId} url={u} token={token} />;
        }
        return <SiteLinkPreview key={u} url={u} token={token} />;
      })}
    </div>
  );
});

function CodeBlock({ code, lang }: { code: string; lang: string }) {
  const [copied, setCopied] = useState(false);

  const onCopy = async () => {
    const ok = await copyToClipboard(code);
    if (ok) {
      setCopied(true);
      setTimeout(() => setCopied(false), 1500);
    }
  };

  return (
    <div className="relative my-1 rounded-md border border-zinc-700 bg-[#111214] p-3 font-mono text-xs text-zinc-100">
      {lang && <div className="mb-1 text-[10px] uppercase text-zinc-500">{lang}</div>}
      <pre className="overflow-x-auto pr-8 whitespace-pre-wrap">{code}</pre>
      <button
        onClick={onCopy}
        title="Копировать код"
        className="absolute right-2 top-2 rounded bg-zinc-800 p-1.5 text-zinc-300 hover:bg-zinc-700 hover:text-white"
      >
        {copied ? <Check className="h-3.5 w-3.5 text-emerald-400" /> : <Copy className="h-3.5 w-3.5" />}
      </button>
    </div>
  );
}

function YouTubePreview({ videoId, url, token }: { videoId: string; url: string; token: string }) {
  const [playing, setPlaying] = useState(false);
  const [title, setTitle] = useState<string>("");

  useEffect(() => {
    if (!token) return;
    let alive = true;
    fetch(`/api/link-preview?url=${encodeURIComponent(url)}`, {
      headers: { Authorization: `Bearer ${token}` },
    })
      .then((r) => (r.ok ? r.json() : null))
      .then((d: LinkPreviewData | null) => {
        if (alive && d?.title) setTitle(d.title);
      })
      .catch(() => {});
    return () => {
      alive = false;
    };
  }, [url, token]);

  return (
    <div className="mt-1.5 max-w-md overflow-hidden rounded-lg border border-zinc-700 bg-[#2b2d31]">
      <div className="flex items-center justify-between border-b border-zinc-800 bg-[#232428] px-3 py-1.5 text-xs">
        <span data-testid="yt-title" className="truncate font-semibold text-zinc-100">
          {title || "YouTube"}
        </span>
        <a href={url} target="_blank" rel="noreferrer" className="ml-2 flex shrink-0 items-center gap-1 text-indigo-400 hover:underline">
          Открыть <ExternalLink className="h-3 w-3" />
        </a>
      </div>
      {playing ? (
        <iframe
          className="aspect-video w-full"
          src={`https://www.youtube.com/embed/${videoId}?autoplay=1&playsinline=1&rel=0${
            typeof window !== "undefined" && window.location.origin.startsWith("http")
              ? `&origin=${encodeURIComponent(window.location.origin)}`
              : ""
          }`}
          title={title || "YouTube"}
          referrerPolicy="strict-origin-when-cross-origin"
          allow="accelerometer; autoplay; clipboard-write; encrypted-media; gyroscope; picture-in-picture; web-share"
          allowFullScreen
        />
      ) : (
        <div className="relative cursor-pointer group" onClick={() => setPlaying(true)}>
          <img
            src={`https://img.youtube.com/vi/${videoId}/hqdefault.jpg`}
            alt={title || "YouTube"}
            className="aspect-video w-full object-cover"
          />
          <div className="absolute inset-0 flex items-center justify-center bg-black/30 group-hover:bg-black/45">
            <div className="flex h-12 w-12 items-center justify-center rounded-full bg-red-600 text-white shadow-lg">
              <Play className="h-6 w-6 fill-current ml-0.5" />
            </div>
          </div>
        </div>
      )}
    </div>
  );
}

function SiteLinkPreview({ url, token }: { url: string; token: string }) {
  const [data, setData] = useState<LinkPreviewData | null | undefined>(
    previewCache.has(url) ? previewCache.get(url) : undefined
  );

  useEffect(() => {
    if (previewCache.has(url) || !token) return;
    let alive = true;
    fetch(`/api/link-preview?url=${encodeURIComponent(url)}`, {
      headers: { Authorization: `Bearer ${token}` },
    })
      .then((r) => (r.ok ? r.json() : null))
      .then((d: LinkPreviewData | null) => {
        const valid = d && (d.title || d.description || d.image) ? d : null;
        previewCache.set(url, valid);
        if (alive) setData(valid);
      })
      .catch(() => {
        previewCache.set(url, null);
      });
    return () => {
      alive = false;
    };
  }, [url, token]);

  if (!data) return null;
  return (
    <a
      href={url}
      target="_blank"
      rel="noreferrer"
      className="mt-1.5 flex max-w-md overflow-hidden rounded-lg border-l-4 border-indigo-500 bg-[#2b2d31] p-3 hover:bg-[#313338]"
    >
      <div className="min-w-0 flex-1">
        {data.title && <div className="truncate font-semibold text-indigo-300 text-xs">{data.title}</div>}
        {data.description && <div className="mt-0.5 line-clamp-2 text-xs text-zinc-400">{data.description}</div>}
      </div>
      {data.image && (
        <img src={data.image} alt="" className="ml-3 h-14 w-14 shrink-0 rounded object-cover" />
      )}
    </a>
  );
}

function splitCodeBlocks(input: string) {
  const res: { isCode: boolean; content: string; lang: string }[] = [];
  const reg = /```([a-zA-Z0-9_-]*)\n?([\s\S]*?)```/g;
  let last = 0;
  let m: RegExpExecArray | null;
  while ((m = reg.exec(input)) !== null) {
    if (m.index > last) res.push({ isCode: false, content: input.slice(last, m.index), lang: "" });
    res.push({ isCode: true, content: m[2].replace(/\s+$/, ""), lang: m[1] || "" });
    last = reg.lastIndex;
  }
  if (last < input.length) res.push({ isCode: false, content: input.slice(last), lang: "" });
  return res;
}

function renderInline(input: string, onOpenKanbanTask?: (taskId: string) => void): React.ReactNode[] {
  const parts: React.ReactNode[] = [];
  const reg = /(`[^`\n]+`|\*\*[^*\n]+\*\*|\*[^*\n]+\*|~~[^~\n]+~~|#kanban:[a-zA-Z0-9_-]+|@[a-zA-Z0-9_-]+|https?:\/\/[^\s]+)/g;
  let last = 0;
  let m: RegExpExecArray | null;
  let key = 0;
  while ((m = reg.exec(input)) !== null) {
    if (m.index > last) parts.push(input.slice(last, m.index));
    const tok = m[0];
    if (tok.startsWith("`") && tok.endsWith("`")) {
      const inner = tok.slice(1, -1);
      if (inner.startsWith("#kanban:") && onOpenKanbanTask) {
        const taskId = inner.slice("#kanban:".length);
        parts.push(
          <button
            key={key++}
            type="button"
            data-testid={`kanban-deeplink-${taskId}`}
            onClick={() => onOpenKanbanTask(taskId)}
            className="inline-flex items-center rounded bg-indigo-500/20 px-1.5 py-0.5 font-mono text-xs text-indigo-300 underline decoration-indigo-400/50 hover:bg-indigo-500/35"
          >
            #{taskId.slice(0, 8)}
          </button>,
        );
      } else {
        parts.push(
          <code key={key++} className="rounded bg-[#111214] px-1.5 py-0.5 font-mono text-xs text-amber-300">
            {inner}
          </code>,
        );
      }
    } else if (tok.startsWith("#kanban:")) {
      const taskId = tok.slice("#kanban:".length);
      if (onOpenKanbanTask) {
        parts.push(
          <button
            key={key++}
            type="button"
            data-testid={`kanban-deeplink-${taskId}`}
            onClick={() => onOpenKanbanTask(taskId)}
            className="inline-flex items-center rounded bg-indigo-500/20 px-1.5 py-0.5 font-mono text-xs text-indigo-300 underline decoration-indigo-400/50 hover:bg-indigo-500/35"
          >
            #kanban:{taskId.slice(0, 8)}
          </button>,
        );
      } else {
        parts.push(<span key={key++} className="font-mono text-xs text-indigo-300">{tok}</span>);
      }
    } else if (tok.startsWith("@")) {
      const isBroadcast = tok.toLowerCase() === "@all" || tok.toLowerCase() === "@everyone";
      parts.push(
        <span
          key={key++}
          className={`rounded px-1 py-0.5 font-semibold ${
            isBroadcast ? "bg-amber-500/25 text-amber-300" : "bg-indigo-500/20 text-indigo-300"
          }`}
        >
          {tok}
        </span>,
      );
    } else if (tok.startsWith("**") && tok.endsWith("**")) {
      parts.push(<strong key={key++}>{tok.slice(2, -2)}</strong>);
    } else if (tok.startsWith("*") && tok.endsWith("*")) {
      parts.push(<em key={key++}>{tok.slice(1, -1)}</em>);
    } else if (tok.startsWith("~~") && tok.endsWith("~~")) {
      parts.push(<del key={key++}>{tok.slice(2, -2)}</del>);
    } else {
      if (isGifUrl(tok)) {
        // Hide raw GIF URL text since the GIF image is rendered below
        last = reg.lastIndex;
        continue;
      }
      parts.push(
        <a key={key++} href={tok} target="_blank" rel="noreferrer" className="text-indigo-400 hover:underline">
          {tok}
        </a>,
      );
    }
    last = reg.lastIndex;
  }
  if (last < input.length) parts.push(input.slice(last));
  return parts;
}

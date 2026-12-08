export interface SharedMediaQueueItem {
  url: string;
  title: string;
}

export interface SharedMediaState {
  url: string;
  title: string;
  playing: boolean;
  time: number;
  updatedAt: number;
  fromUser?: string;
  queue?: SharedMediaQueueItem[];
}

const YOUTUBE_HOSTS = new Set([
  "youtube.com",
  "www.youtube.com",
  "m.youtube.com",
  "music.youtube.com",
  "youtube-nocookie.com",
  "www.youtube-nocookie.com",
]);
const AUDIO_EXTENSIONS = new Set([".mp3", ".m4a", ".aac", ".ogg", ".opus", ".wav", ".flac", ".webm", ".mp4"]);
const YOUTUBE_VIDEO_ID = /^[A-Za-z0-9_-]{11}$/;

export function parseYouTubeId(raw: string): string | null {
  try {
    const url = new URL(raw.trim());
    if (url.protocol !== "https:" || url.username || url.password) return null;

    const host = url.hostname.toLowerCase().replace(/\.$/, "");
    if (
      host === "localhost" ||
      host.endsWith(".localhost") ||
      host.endsWith(".local") ||
      host.endsWith(".lan") ||
      host.endsWith(".internal") ||
      host.endsWith(".home") ||
      host === "home.arpa" ||
      host.endsWith(".home.arpa") ||
      host.startsWith("[") ||
      /^[0-9.]+$/.test(host)
    ) {
      return null;
    }
    let candidate: string | null = null;
    if (host === "youtu.be") {
      candidate = url.pathname.split("/").filter(Boolean)[0] ?? null;
    } else if (YOUTUBE_HOSTS.has(host)) {
      candidate = url.searchParams.get("v");
      if (!candidate) {
        const match = url.pathname.match(/\/(shorts|embed|live)\/([^/?]+)/);
        candidate = match?.[2] ?? null;
      }
    }
    return candidate && YOUTUBE_VIDEO_ID.test(candidate) ? candidate : null;
  } catch {
    return null;
  }
}

export function normalizeSharedMediaURL(raw: string): string | null {
  const trimmed = raw.trim();
  if (trimmed.startsWith("/api/media/") && !trimmed.includes("..")) {
    return trimmed;
  }
  try {
    const url = new URL(trimmed);
    if (url.protocol !== "https:" || !url.hostname || url.username || url.password) {
      return null;
    }
    const host = url.hostname.toLowerCase().replace(/\.$/, "");
    if (
      host === "localhost" ||
      host.endsWith(".localhost") ||
      host.endsWith(".local") ||
      host.endsWith(".lan") ||
      host.endsWith(".internal") ||
      host.endsWith(".home") ||
      host === "home.arpa" ||
      host.endsWith(".home.arpa") ||
      host.startsWith("[") ||
      /^[0-9.]+$/.test(host)
    ) {
      return null;
    }
    if (parseYouTubeId(url.toString())) return url.toString();
    const extension = url.pathname.slice(url.pathname.lastIndexOf(".")).toLowerCase();
    return AUDIO_EXTENSIONS.has(extension) ? url.toString() : null;
  } catch {
    return null;
  }
}

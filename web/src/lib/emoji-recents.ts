const DEFAULT_RECENT = ["👍", "❤️", "😂", "🔥", "💩", "🎉", "😮", "😢"];

export function getRecentEmojis(): string[] {
  if (typeof window === "undefined") return DEFAULT_RECENT;
  try {
    const raw = localStorage.getItem("hc_recent_emojis");
    if (raw) {
      const parsed = JSON.parse(raw);
      if (Array.isArray(parsed) && parsed.length > 0) return parsed;
    }
  } catch {}
  return DEFAULT_RECENT;
}

export function pushRecentEmoji(emoji: string): string[] {
  const cur = getRecentEmojis().filter((e) => e !== emoji);
  const next = [emoji, ...cur].slice(0, 12);
  if (typeof window !== "undefined") {
    try {
      localStorage.setItem("hc_recent_emojis", JSON.stringify(next));
    } catch {}
  }
  return next;
}

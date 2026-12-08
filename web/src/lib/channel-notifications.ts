export type ChannelNotifyMode = "all" | "mentions" | "muted";

const NOTIFY_STORAGE_KEY = "hc_channel_notify_v1";
const DRAFTS_STORAGE_KEY = "hc_channel_drafts_v1";

/** Detects whether message text mentions `@username` (case-insensitive) or `@all` / `@everyone` (including Markdown wrappers). */
export function textMentionsUser(text: string, username: string): boolean {
  if (!text) return false;
  const lower = text.toLowerCase();
  if (/(^|[\s(*_~`>])@(all|everyone)(?=$|[\s.,!?:;)*_~`<])/i.test(lower)) {
    return true;
  }
  const cleanUser = username.trim().toLowerCase();
  if (!cleanUser) return false;
  const escaped = cleanUser.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  return new RegExp(`(^|[\\s(*_~` + "`" + `>])@${escaped}(?=$|[\\s.,!?:;)*_~` + "`" + `<])`, "i").test(lower);
}

/** Evaluates whether a notification sound/alert should fire under the channel's mute rule. */
export function shouldNotifyForChannelMessage(
  mode: ChannelNotifyMode,
  text: string,
  myUsername: string,
  isSilent: boolean,
): boolean {
  if (isSilent || mode === "muted") return false;
  if (mode === "mentions") return textMentionsUser(text, myUsername);
  return true;
}

export function loadChannelNotifyModes(): Record<string, ChannelNotifyMode> {
  if (typeof window === "undefined") return {};
  try {
    const raw = localStorage.getItem(NOTIFY_STORAGE_KEY);
    if (!raw) return {};
    const parsed = JSON.parse(raw) as Record<string, unknown>;
    const out: Record<string, ChannelNotifyMode> = {};
    for (const [k, v] of Object.entries(parsed)) {
      if (v === "all" || v === "mentions" || v === "muted") out[k] = v;
    }
    return out;
  } catch {
    return {};
  }
}

export function saveChannelNotifyMode(channelId: string, mode: ChannelNotifyMode): Record<string, ChannelNotifyMode> {
  const cur = loadChannelNotifyModes();
  const next = { ...cur, [channelId]: mode };
  try {
    if (typeof window !== "undefined") {
      localStorage.setItem(NOTIFY_STORAGE_KEY, JSON.stringify(next));
    }
  } catch {}
  return next;
}

export function loadChannelDraft(channelId: string): string {
  if (typeof window === "undefined" || !channelId) return "";
  try {
    const raw = localStorage.getItem(DRAFTS_STORAGE_KEY);
    if (!raw) return "";
    const parsed = JSON.parse(raw) as Record<string, unknown>;
    return typeof parsed[channelId] === "string" ? (parsed[channelId] as string) : "";
  } catch {
    return "";
  }
}

export function saveChannelDraft(channelId: string, text: string): void {
  if (typeof window === "undefined" || !channelId) return;
  try {
    const raw = localStorage.getItem(DRAFTS_STORAGE_KEY);
    const parsed = raw ? (JSON.parse(raw) as Record<string, string>) : {};
    if (text.trim()) {
      parsed[channelId] = text;
    } else {
      delete parsed[channelId];
    }
    localStorage.setItem(DRAFTS_STORAGE_KEY, JSON.stringify(parsed));
  } catch {}
}

import type { UserKeyBundle } from "@/lib/crypto";
import type { ClientSettings } from "@/components/SettingsModal";

export interface Channel {
  channel_id: string;
  name: string;
  kind?: "text" | "voice" | "dm";
  max_participants?: number;
  dm_peer_key?: string;
  allowed_users?: string[];
}

export interface VoiceParticipant {
  user_id: string;
  device_id: string;
  muted: boolean;
  deafened: boolean;
  speaking: boolean;
  cam_on: boolean;
  screen_on: boolean;
  media_e2ee?: boolean;
  joined_at: number;
}

export type VoiceRoomsMap = Record<string, VoiceParticipant[]>;

export interface OutboxItem {
  message_id: string;
  channel_id: string;
  key_epoch: number;
  ciphertext: string;
  nonce: string;
  silent: boolean;
  text: string;
  reply_to?: string;
  created_at: number;
  sender_user_id: string;
  sender_device_id: string;
}

export interface SessionData {
  token: string;
  userId: string;
  username: string;
  role: string;
  deviceId: string;
  kekB64: string;
  bundleVersion: number;
  bundle: UserKeyBundle;
}

export interface PendingTotpState {
  username: string;
  secret: string;
  uri: string;
  bundle: UserKeyBundle;
  kekB64: string;
}

export type UnifiedSettingsTab =
  | "appearance"
  | "messages"
  | "notifications"
  | "media"
  | "security"
  | "monitor"
  | "mcp";

export const QUICK_REACTIONS = ["👍", "❤️", "😂", "🔥", "💩"];

export const SLASH_COMMANDS = [
  { cmd: "/pee", desc: "Запустить жёлтый дождь на 3 секунды для всех участников" },
  { cmd: "/doodoo", desc: "Запустить дождь из какашек 💩 на 4 секунды для всех" },
  { cmd: "/megadoodoo", desc: "Бросить гигантскую какашку 💩 в экран всех участников" },
  { cmd: "/goyda", desc: "Запустить развивающийся триколор на весь экран на 3 секунды" },
  { cmd: "/music", desc: "Открыть общий медиа-плеер (YouTube / mp3)" },
  { cmd: "/todo", desc: "Создать общий список задач (/todo Заголовок | Задача 1 | Задача 2)" },
  { cmd: "/poll", desc: "Создать E2EE опрос (/poll Вопрос | Вариант 1 | Вариант 2)" },
  { cmd: "/cipher", desc: "Показать эмодзи-хеш ключей шифрования (проверка MITM)" },
  { cmd: "/soundpad", desc: "Открыть общий Soundpad (только в звонке)" },
  { cmd: "/board", desc: "Открыть совместную доску для схем и рисования" },
  { cmd: "/kanban", desc: "Открыть доску задач (Kanban) или запросить сводку у бота" },
  { cmd: "/task", desc: "Создать задачу в Kanban через бота (/task Название [high|medium|low])" },
  { cmd: "/remind", desc: "Зафиксировать напоминание через бота (/remind текст)" },
  { cmd: "/help", desc: "Показать список доступных slash-команд бота" },
  { cmd: "/silent", desc: "Отправить тихое сообщение без уведомления (/silent текст)" },
  { cmd: "/shrug", desc: "Отправить ¯\\_(ツ)_/¯ в чат" },
  { cmd: "/clear", desc: "Очистить поле ввода" },
];

export const SLASH_COMMANDS_WITH_ARGS = new Set(["/todo", "/poll", "/task", "/remind", "/silent"]);

export function filterSlashCommands(
  draft: string,
  opts: { soundpadEnabled?: boolean; editing?: boolean } = {},
): Array<{ cmd: string; desc: string }> {
  if (opts.editing) return [];
  if (!draft.startsWith("/") || /\s/.test(draft)) return [];
  const q = draft.toLowerCase();
  return SLASH_COMMANDS.filter((item) => {
    if (item.cmd === "/soundpad" && opts.soundpadEnabled === false) return false;
    return item.cmd.toLowerCase().startsWith(q) || item.cmd.toLowerCase().includes(q.slice(1));
  });
}

export const CIPHER_EMOJIS = [
  "🐶","🐱","🐭","🐹","🐰","🦊","🐻","🐼","🐨","🐯","🦁","🐮","🐷","🐸","🐵","🐔",
  "🐧","🐦","🦆","🦅","🦉","🦇","🐺","🐗","🐴","🦄","🐝","🦋","🐌","🐞","🐢","🐍",
  "🍎","🍐","🍊","🍋","🍌","🍉","🍇","🍓","🍒","🍑","🍍","🥝","🍅","🥑","🌶️","🌽",
  "⚽","🏀","🏈","⚾","🎾","🏐","🎱","🏓","🎯","🎮","🎲","🎸","🎺","🥁","🚀","💎",
];

export async function computeEmojiFingerprint(keyBytes: Uint8Array): Promise<string[]> {
  const buf = new Uint8Array(keyBytes).buffer;
  const hash = new Uint8Array(await crypto.subtle.digest("SHA-256", buf));
  const out: string[] = [];
  for (let i = 0; i < 8; i++) {
    out.push(CIPHER_EMOJIS[hash[i] % CIPHER_EMOJIS.length]);
  }
  return out;
}

export const DEFAULT_CLIENT_SETTINGS: ClientSettings = {
  audioInputId: "",
  audioOutputId: "",
  videoInputId: "",
  echoCancellation: true,
  noiseSuppression: true,
  rnnoiseEnabled: false,
  autoGainControl: true,
  stereoAudio: false,
  pushToTalk: false,
  pttKey: "KeyV",
  sfuEnabled: true,
  audioBitrateKbps: "64",
  hardwareAcceleration: true,
  videoCodec: "AV1",
  cameraResolution: "720p",
  cameraFps: "60",
  screenResolution: "1080p",
  screenFps: "60",
  screenBitrateKbps: "15000",
  degradationPreference: "maintain-framerate",
  experimentalStreamBoost: false,
  mediaE2EE: false,
  screenAudio: true,
  messageSounds: true,
  callSounds: true,
  callNotifyMode: "always",
  enableFx: true,
  chatMode: "cozy",
  fontSize: "base",
  displayName: "",
  bio: "Пользователь HyperCord",
  avatarColor: "#5865F2",
  statusText: "",
  statusColor: "#5865F2",
  callBgColor: "#000000",
  callBgImage: "",
  callBorderColor: "#5865F2",
  logLevel: "debug",
};

export const STATUS_COLORS = ["#5865F2", "#22c55e", "#eab308", "#ef4444", "#ec4899", "#06b6d4", "#a855f7"];

export function dayKeyFromUnix(unix: number): string {
  const d = new Date(unix * 1000);
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
}

export function formatDayLabel(unix: number): string {
  return new Date(unix * 1000).toLocaleDateString("ru-RU", {
    day: "numeric",
    month: "long",
    year: "numeric",
  });
}

export function isImageName(name?: string): boolean {
  if (!name) return false;
  return /\.(png|jpe?g|gif|webp)$/i.test(name);
}

export function formatBytes(bytes?: number): string {
  if (!bytes || bytes <= 0) return "0 Б";
  if (bytes < 1024) return `${bytes} Б`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} КБ`;
  if (bytes < 1024 * 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(2)} МБ`;
  return `${(bytes / (1024 * 1024 * 1024)).toFixed(2)} ГБ`;
}

export function formatDuration(sec: number): string {
  const h = Math.floor(sec / 3600);
  const m = Math.floor((sec % 3600) / 60);
  const s = sec % 60;
  if (h > 0) return `${String(h).padStart(2, "0")}:${String(m).padStart(2, "0")}:${String(s).padStart(2, "0")}`;
  return `${String(m).padStart(2, "0")}:${String(s).padStart(2, "0")}`;
}

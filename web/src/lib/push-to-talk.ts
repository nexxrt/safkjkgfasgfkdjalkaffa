export const DEFAULT_PTT_KEY = "KeyV";
export const PTT_RELEASE_DELAY_MS = 160;

/** Returns true when keyboard focus is inside an editable field where PTT must not capture typing. */
export function isEditableEventTarget(target: EventTarget | null): boolean {
  if (!target || typeof target !== "object") return false;
  const el = target as { tagName?: string; isContentEditable?: boolean };
  if (el.isContentEditable) return true;
  const tag = (el.tagName || "").toUpperCase();
  return tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT";
}

export function normalizePttKeyCode(code: string | undefined): string {
  const trimmed = (code || "").trim();
  return trimmed || DEFAULT_PTT_KEY;
}

export function formatPttKeyLabel(code: string | undefined): string {
  const norm = normalizePttKeyCode(code);
  if (norm === "Space") return "Пробел";
  if (norm.startsWith("Key")) return norm.slice(3);
  if (norm.startsWith("Digit")) return norm.slice(5);
  return norm;
}

/** Matches either KeyboardEvent.code or KeyboardEvent.key case-insensitively. */
export function matchesPttKey(event: { code?: string; key?: string }, configuredCode: string): boolean {
  const target = normalizePttKeyCode(configuredCode).toLowerCase();
  if ((event.code || "").toLowerCase() === target) return true;
  if ((event.key || "").toLowerCase() === target) return true;
  return false;
}

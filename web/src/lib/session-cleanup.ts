const SESSION_STORAGE_KEYS = [
  "hc_web_session",
  "hc_sent_history",
  "hc_outbox_v1",
  "hc_last_channel_id",
];

const SESSION_STORAGE_PREFIXES = ["hc_draft_", "hc_scroll_"];

/**
 * Clears session-scoped secrets, drafts, sent history, and outbox items from Web Storage on logout.
 */
export function clearSessionClientStorage(storage: Storage | null | undefined): void {
  if (!storage) return;
  for (const key of SESSION_STORAGE_KEYS) {
    try {
      storage.removeItem(key);
    } catch {}
  }
  try {
    const toDelete: string[] = [];
    for (let i = 0; i < storage.length; i += 1) {
      const key = storage.key(i);
      if (key && SESSION_STORAGE_PREFIXES.some((prefix) => key.startsWith(prefix))) {
        toDelete.push(key);
      }
    }
    for (const key of toDelete) {
      storage.removeItem(key);
    }
  } catch {}
}

/**
 * Retains only outbox entries authored by the active user.
 */
export function filterOutboxForUser<T extends { sender_user_id?: string }>(
  items: T[],
  userId: string,
): T[] {
  if (!userId) return [];
  return items.filter((item) => item.sender_user_id === userId);
}

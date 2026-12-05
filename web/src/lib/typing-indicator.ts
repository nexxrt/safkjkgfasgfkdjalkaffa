export const TYPING_THROTTLE_MS = 1500;
export const TYPING_IDLE_STOP_MS = 2500;
export const TYPING_REMOTE_TTL_MS = 5000;

/** Map of channelId -> (userId -> expiresAtMs). */
export type TypingStateByChannel = Record<string, Record<string, number>>;

export interface RemoteTypingEvent {
  channelId: string;
  userId: string;
  active: boolean;
  nowMs?: number;
  ttlMs?: number;
}

/**
 * Updates per-channel typing expiration state from a server typing broadcast.
 */
export function applyRemoteTypingEvent(
  state: TypingStateByChannel,
  event: RemoteTypingEvent,
): TypingStateByChannel {
  const channelId = event.channelId.trim();
  const userId = event.userId.trim();
  if (!channelId || !userId) return state;

  const existingChannel = state[channelId];
  if (!event.active) {
    if (!existingChannel || !(userId in existingChannel)) return state;
    const nextChannel = { ...existingChannel };
    delete nextChannel[userId];
    const next = { ...state };
    if (Object.keys(nextChannel).length === 0) {
      delete next[channelId];
    } else {
      next[channelId] = nextChannel;
    }
    return next;
  }

  const nowMs = event.nowMs ?? Date.now();
  const ttlMs = event.ttlMs ?? TYPING_REMOTE_TTL_MS;
  return {
    ...state,
    [channelId]: {
      ...(existingChannel ?? {}),
      [userId]: nowMs + ttlMs,
    },
  };
}

/**
 * Clears typing indicator for a user in a channel when their message arrives.
 */
export function clearUserTyping(
  state: TypingStateByChannel,
  channelId: string,
  userId: string,
): TypingStateByChannel {
  return applyRemoteTypingEvent(state, {
    channelId,
    userId,
    active: false,
  });
}

/**
 * Removes expired typing entries and returns the original reference if unchanged.
 */
export function pruneExpiredTyping(
  state: TypingStateByChannel,
  nowMs = Date.now(),
): TypingStateByChannel {
  let changed = false;
  const next: TypingStateByChannel = {};

  for (const [channelId, users] of Object.entries(state)) {
    const surviving: Record<string, number> = {};
    let channelChanged = false;
    for (const [userId, expiresAt] of Object.entries(users)) {
      if (expiresAt > nowMs) {
        surviving[userId] = expiresAt;
      } else {
        channelChanged = true;
        changed = true;
      }
    }
    if (!channelChanged) {
      next[channelId] = users;
    } else if (Object.keys(surviving).length > 0) {
      next[channelId] = surviving;
    }
  }

  return changed ? next : state;
}

/**
 * Returns non-expired peer user IDs currently typing in the specified channel.
 */
export function getActiveTypingUserIds(
  state: TypingStateByChannel,
  channelId: string,
  selfUserId: string,
  nowMs = Date.now(),
): string[] {
  const channelUsers = state[channelId];
  if (!channelUsers) return [];
  return Object.entries(channelUsers)
    .filter(([uid, expiresAt]) => uid !== selfUserId && expiresAt > nowMs)
    .map(([uid]) => uid);
}

export function hasAnyTypingEntries(state: TypingStateByChannel): boolean {
  for (const users of Object.values(state)) {
    if (Object.keys(users).length > 0) return true;
  }
  return false;
}

/**
 * Formats localized Russian typing indicator status text.
 */
export function formatTypingLabel(names: string[]): string {
  if (names.length === 0) return "";
  if (names.length === 1) return `${names[0]} печатает...`;
  return `${names.join(", ")} печатают...`;
}

/**
 * Returns true if enough time has elapsed since the previous typing heartbeat.
 */
export function shouldSendTypingHeartbeat(
  lastSentAtMs: number,
  nowMs = Date.now(),
  throttleMs = TYPING_THROTTLE_MS,
): boolean {
  if (lastSentAtMs <= 0) return true;
  return nowMs - lastSentAtMs >= throttleMs;
}

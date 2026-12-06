"use client";

import { useCallback, useEffect, useState } from "react";
import type { Member } from "@/lib/chat-types";
import {
  TYPING_REMOTE_TTL_MS,
  applyRemoteTypingEvent,
  clearUserTyping,
  getActiveTypingUserIds,
  hasAnyTypingEntries,
  pruneExpiredTyping,
  type TypingStateByChannel,
} from "@/lib/typing-indicator";

/**
 * Manages per-channel peer typing status with automatic TTL expiry.
 */
export function useTypingIndicator() {
  const [typingState, setTypingState] = useState<TypingStateByChannel>({});
  const [typingNowMs, setTypingNowMs] = useState<number>(() => Date.now());

  useEffect(() => {
    if (!hasAnyTypingEntries(typingState)) return;
    const id = setInterval(() => {
      const now = Date.now();
      setTypingNowMs(now);
      setTypingState((prev) => pruneExpiredTyping(prev, now));
    }, 1000);
    return () => clearInterval(id);
  }, [typingState]);

  const handleIncomingTyping = useCallback((channelId: string, userId: string, active: boolean) => {
    const now = Date.now();
    setTypingNowMs(now);
    setTypingState((prev) =>
      applyRemoteTypingEvent(prev, {
        channelId,
        userId,
        active,
        nowMs: now,
        ttlMs: TYPING_REMOTE_TTL_MS,
      }),
    );
  }, []);

  const clearPeerTyping = useCallback((channelId: string, userId: string) => {
    setTypingState((prev) => clearUserTyping(prev, channelId, userId));
  }, []);

  const resetTyping = useCallback(() => {
    setTypingState({});
  }, []);

  const getActiveTypingNames = useCallback(
    (channelId: string, selfUserId: string, memberMap: Record<string, Member>) =>
      getActiveTypingUserIds(typingState, channelId, selfUserId, typingNowMs).map(
        (uid) => memberMap[uid]?.username || uid,
      ),
    [typingState, typingNowMs],
  );

  const getActiveTypingUserIdsForChannel = useCallback(
    (channelId: string, selfUserId: string) => getActiveTypingUserIds(typingState, channelId, selfUserId, typingNowMs),
    [typingState, typingNowMs],
  );

  return {
    handleIncomingTyping,
    clearPeerTyping,
    resetTyping,
    getActiveTypingNames,
    getActiveTypingUserIds: getActiveTypingUserIdsForChannel,
  };
}

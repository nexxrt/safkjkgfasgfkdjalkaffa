"use client";

import { useCallback, useRef } from "react";
import type { ChatMessage } from "@/lib/chat-types";
import type { OutboxItem } from "@/lib/app-types";
import { upsertOrderedChatMessage } from "@/lib/chat-message-order";
import { filterOutboxForUser } from "@/lib/session-cleanup";

export interface UseOutboxAndSyncParams {
  wsRef: React.MutableRefObject<WebSocket | null>;
  forceReconnectRef: React.MutableRefObject<(() => void) | null>;
  setMessages: React.Dispatch<React.SetStateAction<ChatMessage[]>>;
}

/**
 * Manages persisted encrypted outbox queue, ACK delivery timers, and retries.
 */
export function useOutboxAndSync({
  wsRef,
  forceReconnectRef,
  setMessages,
}: UseOutboxAndSyncParams) {
  const outboxRef = useRef<OutboxItem[]>([]);
  const ackTimersRef = useRef<Record<string, ReturnType<typeof setTimeout>>>({});

  const persistOutbox = useCallback((items: OutboxItem[]) => {
    outboxRef.current = items;
    try {
      localStorage.setItem("hc_outbox_v1", JSON.stringify(items));
    } catch {}
  }, []);

  const clearOutbox = useCallback(() => {
    for (const timer of Object.values(ackTimersRef.current)) {
      clearTimeout(timer);
    }
    ackTimersRef.current = {};
    outboxRef.current = [];
  }, []);

  const markMessageDelivered = useCallback(
    (msgId: string, seq?: number) => {
      if (ackTimersRef.current[msgId]) {
        clearTimeout(ackTimersRef.current[msgId]);
        delete ackTimersRef.current[msgId];
      }
      const nextOutbox = outboxRef.current.filter((it) => it.message_id !== msgId);
      if (nextOutbox.length !== outboxRef.current.length) {
        persistOutbox(nextOutbox);
      }
      if (seq && seq > 0) {
        setMessages((prev) => {
          const message = prev.find((item) => item.message_id === msgId);
          if (!message) return prev;
          return upsertOrderedChatMessage(prev, {
            ...message,
            seq,
            delivery_status: "sent",
          });
        });
      }
    },
    [persistOutbox, setMessages],
  );

  const markMessageFailed = useCallback(
    (msgId: string) => {
      if (ackTimersRef.current[msgId]) {
        clearTimeout(ackTimersRef.current[msgId]);
        delete ackTimersRef.current[msgId];
      }
      setMessages((prev) =>
        prev.map((m) => (m.message_id === msgId ? { ...m, delivery_status: "failed" } : m)),
      );
    },
    [setMessages],
  );

  const sendOutboxItemOverWs = useCallback(
    (ws: WebSocket | null, item: OutboxItem) => {
      if (ackTimersRef.current[item.message_id]) {
        clearTimeout(ackTimersRef.current[item.message_id]);
      }
      setMessages((prev) =>
        prev.map((m) => (m.message_id === item.message_id ? { ...m, delivery_status: "sending" } : m)),
      );
      ackTimersRef.current[item.message_id] = setTimeout(() => {
        delete ackTimersRef.current[item.message_id];
        if (outboxRef.current.some((x) => x.message_id === item.message_id)) {
          setMessages((prev) =>
            prev.map((m) =>
              m.message_id === item.message_id && m.delivery_status === "sending"
                ? { ...m, delivery_status: "failed" }
                : m,
            ),
          );
        }
      }, 6000);
      if (ws && ws.readyState === WebSocket.OPEN) {
        try {
          ws.send(
            JSON.stringify({
              t: "msg.send",
              id: item.message_id,
              ts: Math.floor(Date.now() / 1000),
              payload: {
                message_id: item.message_id,
                channel_id: item.channel_id,
                key_epoch: item.key_epoch,
                ciphertext: item.ciphertext,
                nonce: item.nonce,
                silent: item.silent,
              },
            }),
          );
        } catch {
          // Leave in outbox; timer or reconnect will handle retry
        }
      }
    },
    [setMessages],
  );

  const flushOutbox = useCallback(
    (ws: WebSocket | null) => {
      if (!ws || ws.readyState !== WebSocket.OPEN) return;
      for (const item of outboxRef.current) {
        sendOutboxItemOverWs(ws, item);
      }
    },
    [sendOutboxItemOverWs],
  );

  const retryOutboxMessage = useCallback(
    (msgId: string) => {
      const item = outboxRef.current.find((x) => x.message_id === msgId);
      if (!item) return;
      const ws = wsRef.current;
      if (!ws || ws.readyState !== WebSocket.OPEN) {
        forceReconnectRef.current?.();
      }
      sendOutboxItemOverWs(ws, item);
    },
    [forceReconnectRef, sendOutboxItemOverWs, wsRef],
  );

  const deleteOutboxMessage = useCallback(
    (msgId: string) => {
      if (ackTimersRef.current[msgId]) {
        clearTimeout(ackTimersRef.current[msgId]);
        delete ackTimersRef.current[msgId];
      }
      persistOutbox(outboxRef.current.filter((x) => x.message_id !== msgId));
      setMessages((prev) => prev.filter((m) => m.message_id !== msgId));
    },
    [persistOutbox, setMessages],
  );

  const restoreOutboxForUser = useCallback(
    (userId: string) => {
      try {
        const rawOutbox = localStorage.getItem("hc_outbox_v1");
        if (!rawOutbox) return;
        const parsed = JSON.parse(rawOutbox) as OutboxItem[];
        const mine = Array.isArray(parsed) ? filterOutboxForUser(parsed.filter(Boolean), userId) : [];
        if (mine.length > 0) {
          outboxRef.current = mine;
          setMessages((prev) => {
            const byId = new Map(prev.map((m) => [m.message_id, m]));
            for (const item of mine) {
              if (!byId.has(item.message_id)) {
                byId.set(item.message_id, {
                  seq: 0,
                  message_id: item.message_id,
                  channel_id: item.channel_id,
                  sender_user_id: item.sender_user_id,
                  sender_device_id: item.sender_device_id,
                  key_epoch: item.key_epoch,
                  text: item.text,
                  reply_to: item.reply_to,
                  created_at: item.created_at,
                  silent: item.silent,
                  delivery_status: "sending",
                });
              }
            }
            return Array.from(byId.values()).sort(
              (a, b) =>
                (a.seq || Number.MAX_SAFE_INTEGER) - (b.seq || Number.MAX_SAFE_INTEGER) ||
                a.created_at - b.created_at,
            );
          });
        }
      } catch {}
    },
    [setMessages],
  );

  return {
    outboxRef,
    persistOutbox,
    clearOutbox,
    markMessageDelivered,
    markMessageFailed,
    sendOutboxItemOverWs,
    flushOutbox,
    retryOutboxMessage,
    deleteOutboxMessage,
    restoreOutboxForUser,
  };
}

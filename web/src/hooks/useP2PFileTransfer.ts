"use client";

import { useCallback, useEffect, useLayoutEffect, useRef, useState } from "react";
import { deriveSubkey, safeUUID } from "@/lib/crypto";
import { logger } from "@/lib/logger";
import { SerialTaskQueue } from "@/lib/serial_task_queue";
import {
  MAX_P2P_CHUNK_BYTES,
  MAX_P2P_CONTROL_MESSAGE_BYTES,
  MAX_P2P_QUEUED_MESSAGES,
  P2PTransferReplayGuard,
  P2PIncomingOfferRateLimiter,
  P2PTransferSlot,
  P2P_ENCRYPTED_CHUNK_OVERHEAD,
  decodeP2PChunk,
  encodeP2PChunk,
  hasP2PRoomKeyChanged,
  isKnownP2PControlType,
  isP2PControlMessageWithinLimits,
  isP2PTransferComplete,
  isValidP2PCompletionAck,
  isValidP2PTransferId,
  parseP2PFileMetadata,
  retainP2PReceivedFiles,
  type P2PReceivedFile,
} from "@/lib/p2p-file-transfer";
import { formatBytes } from "@/lib/app-types";

export interface P2PTransferState {
  id: string;
  name: string;
  pct: number;
  bytes: number;
  total: number;
}

export interface UseP2PFileTransferParams {
  currentRoomKey: { epoch: number; key: Uint8Array } | null;
  currentRoomKeyRef: React.MutableRefObject<{ epoch: number; key: Uint8Array } | null>;
  setCallError: (err: string | null) => void;
}

/**
 * Handles encrypted P2P WebRTC DataChannel file transfers with key-epoch guards and replay protection.
 */
export function useP2PFileTransfer({
  currentRoomKey,
  currentRoomKeyRef,
  setCallError,
}: UseP2PFileTransferParams) {
  const [p2pStatus, setP2pStatus] = useState<string | null>(null);
  const [p2pSendProgress, setP2pSendProgress] = useState<P2PTransferState | null>(null);
  const [p2pRecvProgress, setP2pRecvProgress] = useState<P2PTransferState | null>(null);
  const [p2pReceivedFiles, setP2pReceivedFiles] = useState<P2PReceivedFile[]>([]);
  const [p2pPendingOffer, setP2pPendingOffer] = useState<{
    id: string;
    name: string;
    size: number;
    mime: string;
    version: 2;
    keyEpoch: number;
  } | null>(null);

  const fileDcRef = useRef<RTCDataChannel | null>(null);
  const p2pReceivedUrlsRef = useRef<Set<string>>(new Set());
  const p2pAcceptResolverRef = useRef<{ id: string; resolve: (accepted: boolean) => void } | null>(null);
  const p2pCompleteResolverRef = useRef<{ id: string; size: number; resolve: (completed: boolean) => void } | null>(null);
  const p2pActiveSendIdRef = useRef<string | null>(null);
  const p2pCancelledSendIdRef = useRef<string | null>(null);
  const p2pReceiveAbortRef = useRef<(() => void) | null>(null);
  const p2pRoomKeySnapshotRef = useRef<{ epoch: number; key: Uint8Array } | null>(null);
  const p2pReplayGuardEpochRef = useRef<number | null>(currentRoomKey?.epoch ?? null);
  const p2pReplayGuardRef = useRef(new P2PTransferReplayGuard());
  const p2pTransferSlotRef = useRef(new P2PTransferSlot());
  const p2pIncomingOfferRateLimiterRef = useRef(new P2PIncomingOfferRateLimiter());
  const p2pReceiverDecisionRef = useRef<((accepted: boolean) => void) | null>(null);

  useEffect(() => {
    const currentUrls = new Set(p2pReceivedFiles.map((file) => file.url));
    for (const previousUrl of p2pReceivedUrlsRef.current) {
      if (!currentUrls.has(previousUrl)) URL.revokeObjectURL(previousUrl);
    }
    p2pReceivedUrlsRef.current = currentUrls;
  }, [p2pReceivedFiles]);

  useEffect(() => {
    const revokeRetainedDownloads = (event: PageTransitionEvent) => {
      if (event.persisted) return;
      for (const url of p2pReceivedUrlsRef.current) URL.revokeObjectURL(url);
      p2pReceivedUrlsRef.current.clear();
    };
    window.addEventListener("pagehide", revokeRetainedDownloads);
    return () => window.removeEventListener("pagehide", revokeRetainedDownloads);
  }, []);

  useLayoutEffect(() => {
    const previous = p2pRoomKeySnapshotRef.current;
    const next = currentRoomKey ? { epoch: currentRoomKey.epoch, key: currentRoomKey.key } : null;
    const roomKeyChanged = hasP2PRoomKeyChanged(previous, next);
    const replayEpochChanged =
      next !== null &&
      p2pReplayGuardEpochRef.current !== null &&
      p2pReplayGuardEpochRef.current !== next.epoch;
    if (next !== null && (roomKeyChanged || replayEpochChanged)) {
      p2pReplayGuardRef.current.resetForNewRoomKey();
    }
    if (next !== null) p2pReplayGuardEpochRef.current = next.epoch;
    if (roomKeyChanged) {
      const activeSendId = p2pActiveSendIdRef.current;
      if (activeSendId) {
        p2pCancelledSendIdRef.current = activeSendId;
        const pendingAccept = p2pAcceptResolverRef.current;
        if (pendingAccept?.id === activeSendId) {
          pendingAccept.resolve(false);
          p2pAcceptResolverRef.current = null;
        }
        const pendingComplete = p2pCompleteResolverRef.current;
        if (pendingComplete?.id === activeSendId) {
          pendingComplete.resolve(false);
          p2pCompleteResolverRef.current = null;
        }
        try {
          fileDcRef.current?.send(JSON.stringify({ type: "file.cancel", id: activeSendId }));
        } catch {}
      }
      p2pReceiveAbortRef.current?.();
    }
    previous?.key.fill(0);
    p2pRoomKeySnapshotRef.current = next ? { epoch: next.epoch, key: new Uint8Array(next.key) } : null;
  }, [currentRoomKey]);

  useEffect(
    () => () => {
      p2pRoomKeySnapshotRef.current?.key.fill(0);
      p2pRoomKeySnapshotRef.current = null;
    },
    [],
  );

  const resetP2POnCallCleanup = useCallback(() => {
    if (p2pAcceptResolverRef.current) {
      p2pAcceptResolverRef.current.resolve(false);
      p2pAcceptResolverRef.current = null;
    }
    if (p2pCompleteResolverRef.current) {
      p2pCompleteResolverRef.current.resolve(false);
      p2pCompleteResolverRef.current = null;
    }
    p2pReceiverDecisionRef.current = null;
    if (p2pActiveSendIdRef.current) p2pCancelledSendIdRef.current = p2pActiveSendIdRef.current;
    try {
      fileDcRef.current?.close();
    } catch {}
    fileDcRef.current = null;
    setP2pPendingOffer(null);
    setP2pStatus(null);
    setP2pSendProgress(null);
    setP2pRecvProgress(null);
  }, []);

  const cancelP2PTransfer = useCallback(() => {
    const activeSend = p2pActiveSendIdRef.current;
    if (activeSend) {
      p2pCancelledSendIdRef.current = activeSend;
      if (p2pAcceptResolverRef.current?.id === activeSend) {
        p2pAcceptResolverRef.current.resolve(false);
        p2pAcceptResolverRef.current = null;
      }
      if (p2pCompleteResolverRef.current?.id === activeSend) {
        p2pCompleteResolverRef.current.resolve(false);
        p2pCompleteResolverRef.current = null;
      }
      try {
        fileDcRef.current?.send(JSON.stringify({ type: "file.cancel", id: activeSend }));
      } catch {}
    }
    p2pReceiveAbortRef.current?.();
    setP2pSendProgress(null);
    setP2pRecvProgress(null);
  }, []);

  const setupFileDataChannel = useCallback(
    (dc: RTCDataChannel) => {
      dc.binaryType = "arraybuffer";
      let rxMeta: { id: string; name: string; size: number; mime: string; version: 2; keyEpoch: number } | null = null;
      let rxFileKey: Uint8Array | null = null;
      let pendingOfferId: string | null = null;
      let receiveSlotId: string | null = null;
      let receiveAbortCallback: (() => void) | null = null;
      let rxChunks: ArrayBuffer[] = [];
      let rxBytes = 0;
      let rxStartMs = 0;
      let closed = false;
      let pendingOfferTimer: number | null = null;
      let receiveIdleTimer: number | null = null;
      const receiveQueue = new SerialTaskQueue(MAX_P2P_QUEUED_MESSAGES);

      const clearTimers = () => {
        if (pendingOfferTimer !== null) window.clearTimeout(pendingOfferTimer);
        if (receiveIdleTimer !== null) window.clearTimeout(receiveIdleTimer);
        pendingOfferTimer = null;
        receiveIdleTimer = null;
      };

      const resetReceive = () => {
        clearTimers();
        rxMeta = null;
        rxFileKey?.fill(0);
        rxFileKey = null;
        for (const chunk of rxChunks) new Uint8Array(chunk).fill(0);
        rxChunks = [];
        rxBytes = 0;
        pendingOfferId = null;
        if (receiveSlotId !== null) p2pTransferSlotRef.current.release(receiveSlotId);
        receiveSlotId = null;
        p2pReceiverDecisionRef.current = null;
        if (p2pReceiveAbortRef.current === receiveAbortCallback) {
          p2pReceiveAbortRef.current = null;
        }
        setP2pRecvProgress(null);
      };

      const abortReceiveForKeyChange = () => {
        const transferId = rxMeta?.id ?? pendingOfferId;
        if (!transferId) return;
        try {
          dc.send(JSON.stringify({ type: "file.cancel", id: transferId }));
        } catch {}
        setP2pPendingOffer(null);
        setP2pStatus("P2P передача отменена: ключ комнаты изменился");
        resetReceive();
      };
      receiveAbortCallback = abortReceiveForKeyChange;

      const armReceiveIdleTimeout = (transferId: string) => {
        if (receiveIdleTimer !== null) window.clearTimeout(receiveIdleTimer);
        receiveIdleTimer = window.setTimeout(() => {
          if (rxMeta?.id !== transferId) return;
          setP2pStatus(`P2P отменён: нет данных от отправителя (${rxMeta.name})`);
          try {
            dc.send(JSON.stringify({ type: "file.cancel", id: transferId }));
          } catch {}
          resetReceive();
        }, 120_000);
      };

      dc.onclose = () => {
        closed = true;
        if (p2pActiveSendIdRef.current) p2pCancelledSendIdRef.current = p2pActiveSendIdRef.current;
        if (p2pAcceptResolverRef.current) {
          p2pAcceptResolverRef.current.resolve(false);
          p2pAcceptResolverRef.current = null;
        }
        if (p2pCompleteResolverRef.current) {
          p2pCompleteResolverRef.current.resolve(false);
          p2pCompleteResolverRef.current = null;
        }
        resetReceive();
        setP2pPendingOffer(null);
      };

      dc.onmessage = (ev) => {
        void receiveQueue
          .enqueue(async () => {
            if (closed) return;
            try {
              if (typeof ev.data === "string") {
                if (
                  ev.data.length > MAX_P2P_CONTROL_MESSAGE_BYTES ||
                  !isP2PControlMessageWithinLimits(new TextEncoder().encode(ev.data).byteLength)
                ) {
                  throw new Error("P2P control message exceeds the 4 KiB UTF-8 protocol limit.");
                }
                const parsed: unknown = JSON.parse(ev.data);
                if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) {
                  throw new Error("P2P control message must be a JSON object.");
                }
                const msg = parsed as Record<string, unknown>;
                const kind = msg.type;
                if (!isKnownP2PControlType(kind)) {
                  throw new Error("Unknown P2P control message type.");
                }
                if (kind === "file.meta") {
                  const rejectedId = isValidP2PTransferId(msg.id) ? msg.id : "invalid";
                  if (!p2pIncomingOfferRateLimiterRef.current.allow(performance.now())) {
                    dc.send(JSON.stringify({ type: "file.reject", id: rejectedId }));
                    logger.warn("RTC", "P2P incoming-offer rate limit exceeded");
                    return;
                  }
                  const meta = parseP2PFileMetadata(msg);
                  const roomKeySnapshot = currentRoomKeyRef.current;
                  if (!meta || !roomKeySnapshot?.key || meta.keyEpoch !== roomKeySnapshot.epoch) {
                    dc.send(JSON.stringify({ type: "file.reject", id: rejectedId }));
                    return;
                  }
                  if (!p2pTransferSlotRef.current.reserve(meta.id)) {
                    dc.send(JSON.stringify({ type: "file.reject", id: meta.id }));
                    return;
                  }
                  if (!p2pReplayGuardRef.current.remember(meta.id)) {
                    p2pTransferSlotRef.current.release(meta.id);
                    dc.send(JSON.stringify({ type: "file.reject", id: meta.id }));
                    if (p2pReplayGuardRef.current.isFull && !p2pReplayGuardRef.current.has(meta.id)) {
                      setP2pStatus(
                        "P2P приём заблокирован: исчерпан лимит уникальных transfer ID для текущего ключа комнаты. Обновите ключ комнаты.",
                      );
                    }
                    return;
                  }
                  pendingOfferId = meta.id;
                  receiveSlotId = meta.id;
                  p2pReceiveAbortRef.current = receiveAbortCallback;
                  setP2pPendingOffer(meta);
                  pendingOfferTimer = window.setTimeout(() => {
                    if (pendingOfferId !== meta.id) return;
                    pendingOfferId = null;
                    p2pReceiverDecisionRef.current = null;
                    setP2pPendingOffer(null);
                    resetReceive();
                    try {
                      dc.send(JSON.stringify({ type: "file.reject", id: meta.id }));
                    } catch {}
                  }, 30_000);
                  p2pReceiverDecisionRef.current = (accepted: boolean) => {
                    if (pendingOfferId !== meta.id || closed) return;
                    p2pReceiverDecisionRef.current = null;
                    if (pendingOfferTimer !== null) window.clearTimeout(pendingOfferTimer);
                    pendingOfferTimer = null;
                    pendingOfferId = null;
                    setP2pPendingOffer(null);
                    if (!accepted) {
                      dc.send(JSON.stringify({ type: "file.reject", id: meta.id }));
                      resetReceive();
                      return;
                    }
                    const acceptedRoomKey = currentRoomKeyRef.current;
                    if (!acceptedRoomKey?.key || acceptedRoomKey.epoch !== meta.keyEpoch) {
                      try {
                        dc.send(JSON.stringify({ type: "file.reject", id: meta.id }));
                      } catch {}
                      resetReceive();
                      return;
                    }
                    try {
                      rxMeta = meta;
                      rxFileKey = deriveSubkey(acceptedRoomKey.key, "hc_p2p01", 4, new TextEncoder().encode(meta.id));
                      rxChunks = [];
                      rxBytes = 0;
                      rxStartMs = performance.now();
                      armReceiveIdleTimeout(meta.id);
                      setP2pStatus(`P2P приём: ${meta.name} (0%)`);
                      setP2pRecvProgress({ id: meta.id, name: meta.name, pct: 0, bytes: 0, total: meta.size });
                      dc.send(JSON.stringify({ type: "file.accept", id: meta.id, version: 2 }));
                    } catch (error) {
                      setP2pStatus(`P2P ошибка: не удалось начать приём (${(error as Error).message})`);
                      try {
                        dc.send(JSON.stringify({ type: "file.cancel", id: meta.id }));
                      } catch {}
                      resetReceive();
                    }
                  };
                } else if (kind === "file.accept" || kind === "file.reject") {
                  const pending = p2pAcceptResolverRef.current;
                  if (pending && msg.id === pending.id) {
                    pending.resolve(kind === "file.accept" && msg.version === 2);
                    p2pAcceptResolverRef.current = null;
                  }
                } else if (kind === "file.complete") {
                  const pending = p2pCompleteResolverRef.current;
                  if (pending && msg.id === pending.id) {
                    pending.resolve(isValidP2PCompletionAck(msg, pending.id, pending.size));
                    p2pCompleteResolverRef.current = null;
                  }
                } else if (kind === "file.done") {
                  if (!rxMeta || msg.id !== rxMeta.id) return;
                  if (currentRoomKeyRef.current?.epoch !== rxMeta.keyEpoch) {
                    try {
                      dc.send(JSON.stringify({ type: "file.cancel", id: rxMeta.id }));
                    } catch {}
                    resetReceive();
                    return;
                  }
                  const completedMeta = rxMeta;
                  if (!isP2PTransferComplete(completedMeta.size, rxBytes)) {
                    setP2pStatus(`P2P отклонён: размер файла ${completedMeta.name} не совпал с объявленным`);
                    try {
                      dc.send(JSON.stringify({ type: "file.cancel", id: completedMeta.id }));
                    } catch {}
                    resetReceive();
                    return;
                  }
                  const blob = new Blob(rxChunks, { type: "application/octet-stream" });
                  const url = URL.createObjectURL(blob);
                  p2pReceivedUrlsRef.current.add(url);
                  const elapsed = Math.max(0.05, (performance.now() - rxStartMs) / 1000);
                  const speedStr = `${formatBytes(Math.round(completedMeta.size / elapsed))}/с`;
                  setP2pReceivedFiles((existing) =>
                    retainP2PReceivedFiles(existing, {
                      id: completedMeta.id,
                      name: completedMeta.name,
                      size: completedMeta.size,
                      url,
                    }),
                  );
                  setP2pStatus(`P2P получен: ${completedMeta.name} (${formatBytes(completedMeta.size)} • ${speedStr})`);
                  try {
                    dc.send(JSON.stringify({ type: "file.complete", id: completedMeta.id, ok: true, size: completedMeta.size }));
                  } catch {
                    setP2pStatus(`Файл ${completedMeta.name} получен, но подтверждение отправителю не доставлено`);
                  }
                  resetReceive();
                } else if (kind === "file.cancel") {
                  if (p2pActiveSendIdRef.current === msg.id) {
                    p2pCancelledSendIdRef.current = p2pActiveSendIdRef.current;
                    const pendingAccept = p2pAcceptResolverRef.current;
                    if (pendingAccept && pendingAccept.id === msg.id) {
                      pendingAccept.resolve(false);
                      p2pAcceptResolverRef.current = null;
                    }
                  }
                  const pending = p2pCompleteResolverRef.current;
                  if (pending && msg.id === pending.id) {
                    pending.resolve(false);
                    p2pCompleteResolverRef.current = null;
                  }
                  if ((rxMeta && msg.id === rxMeta.id) || pendingOfferId === msg.id) {
                    setP2pStatus("P2P передача отменена");
                    setP2pPendingOffer(null);
                    resetReceive();
                  }
                } else {
                  throw new Error("Unsupported P2P control message type.");
                }
              } else if (ev.data instanceof ArrayBuffer) {
                const packet = new Uint8Array(ev.data);
                if (
                  packet.byteLength < P2P_ENCRYPTED_CHUNK_OVERHEAD + 1 ||
                  packet.byteLength > P2P_ENCRYPTED_CHUNK_OVERHEAD + MAX_P2P_CHUNK_BYTES ||
                  !rxMeta ||
                  !rxFileKey ||
                  currentRoomKeyRef.current?.epoch !== rxMeta.keyEpoch
                ) {
                  throw new Error("Unexpected or oversized P2P binary message.");
                }
                let plain: Uint8Array;
                try {
                  plain = decodeP2PChunk(rxFileKey, rxMeta.id, packet, rxBytes, rxMeta.size);
                } catch {
                  setP2pStatus("P2P отклонён: нарушен порядок блоков или проверка целостности");
                  try {
                    dc.send(JSON.stringify({ type: "file.cancel", id: rxMeta.id }));
                  } catch {}
                  resetReceive();
                  try {
                    dc.close();
                  } catch {}
                  return;
                }
                if (closed) {
                  plain.fill(0);
                  return;
                }
                const storedChunk = new Uint8Array(plain.byteLength);
                storedChunk.set(plain);
                plain.fill(0);
                rxChunks.push(storedChunk.buffer);
                rxBytes += storedChunk.byteLength;
                armReceiveIdleTimeout(rxMeta.id);
                const elapsed = Math.max(0.05, (performance.now() - rxStartMs) / 1000);
                const speedStr = `${formatBytes(Math.round(rxBytes / elapsed))}/с`;
                const pct = rxMeta.size > 0 ? Math.min(100, Math.round((rxBytes / rxMeta.size) * 100)) : 100;
                setP2pStatus(`P2P приём: ${rxMeta.name} (${pct}% • ${speedStr})`);
                setP2pRecvProgress({ id: rxMeta.id, name: rxMeta.name, pct, bytes: rxBytes, total: rxMeta.size });
              } else {
                throw new Error("Unsupported P2P DataChannel message payload.");
              }
            } catch (error) {
              logger.warn("RTC", "Rejected malformed P2P data-channel message", (error as Error).message);
              setP2pStatus("P2P отклонён: некорректное сообщение");
              const failedTransferId = rxMeta?.id ?? pendingOfferId;
              if (failedTransferId) {
                try {
                  dc.send(JSON.stringify({ type: "file.cancel", id: failedTransferId }));
                } catch {}
              }
              setP2pPendingOffer(null);
              resetReceive();
              try {
                dc.close();
              } catch {}
            }
          })
          .catch((error) => {
            logger.warn("RTC", "P2P receive queue rejected a message", (error as Error).message);
            resetReceive();
            try {
              dc.close();
            } catch {}
          });
      };
    },
    [currentRoomKeyRef],
  );

  const sendP2PFile = useCallback(
    async (file: File) => {
      const dc = fileDcRef.current;
      if (!dc || dc.readyState !== "open") {
        setCallError("P2P канал данных ещё не открыт. Дождитесь соединения звонка.");
        return;
      }
      const roomKeySnapshot = currentRoomKeyRef.current;
      if (!roomKeySnapshot?.key) {
        setCallError("Нет действующего ключа комнаты для шифрования файла.");
        return;
      }
      const transferKeyEpoch = roomKeySnapshot.epoch;
      if (!Number.isSafeInteger(file.size) || file.size < 0 || file.size > 256 * 1024 * 1024) {
        setCallError("P2P передача ограничена 256 МиБ на файл.");
        return;
      }
      const transferId = safeUUID();
      if (!p2pTransferSlotRef.current.reserve(transferId)) {
        setCallError("Другая P2P передача уже выполняется или ожидает подтверждения.");
        return;
      }
      p2pActiveSendIdRef.current = transferId;
      p2pCancelledSendIdRef.current = null;
      let fileKey: Uint8Array | null = null;
      const throwIfCancelled = () => {
        if (p2pCancelledSendIdRef.current === transferId) {
          throw new Error("The receiver cancelled the P2P transfer.");
        }
        if (currentRoomKeyRef.current?.epoch !== transferKeyEpoch) {
          throw new Error("The room key epoch changed during the P2P transfer.");
        }
      };

      try {
        fileKey = deriveSubkey(roomKeySnapshot.key, "hc_p2p01", 4, new TextEncoder().encode(transferId));
        setP2pStatus(`Ожидание подтверждения от собеседника: ${file.name}...`);
        const acceptPromise = new Promise<boolean>((resolve) => {
          p2pAcceptResolverRef.current = { id: transferId, resolve };
          window.setTimeout(() => {
            if (p2pAcceptResolverRef.current?.id === transferId) {
              p2pAcceptResolverRef.current = null;
              resolve(false);
            }
          }, 30_000);
        });
        dc.send(
          JSON.stringify({
            type: "file.meta",
            version: 2,
            key_epoch: transferKeyEpoch,
            id: transferId,
            name: file.name,
            size: file.size,
            mime: file.type || "application/octet-stream",
          }),
        );
        const accepted = await acceptPromise;
        if (!accepted) {
          try {
            dc.send(JSON.stringify({ type: "file.cancel", id: transferId }));
          } catch {}
          setP2pStatus(`Передача не подтверждена: ${file.name}`);
          return;
        }

        const txStartMs = performance.now();
        let lastBufferedAmount = dc.bufferedAmount;
        let lastDrainProgressAt = performance.now();
        setP2pStatus(`P2P отправка: ${file.name} (0%)`);
        setP2pSendProgress({ id: transferId, name: file.name, pct: 0, bytes: 0, total: file.size });
        const chunkSize = 48 * 1024;
        for (let offset = 0; offset < file.size; offset += chunkSize) {
          throwIfCancelled();
          if (dc.readyState !== "open") throw new Error("P2P data channel closed during transfer");
          while (dc.bufferedAmount > 256 * 1024) {
            await new Promise((resolve) => window.setTimeout(resolve, 50));
            throwIfCancelled();
            if (dc.readyState !== "open") throw new Error("P2P data channel closed during transfer");
            const currentBufferedAmount = dc.bufferedAmount;
            if (currentBufferedAmount < lastBufferedAmount) {
              lastBufferedAmount = currentBufferedAmount;
              lastDrainProgressAt = performance.now();
            } else if (performance.now() - lastDrainProgressAt > 120_000) {
              throw new Error("P2P transfer stalled: data channel buffer did not drain for 120 seconds");
            }
          }
          const end = Math.min(file.size, offset + chunkSize);
          const plain = new Uint8Array(await file.slice(offset, end).arrayBuffer());
          let packet: Uint8Array;
          try {
            throwIfCancelled();
            packet = encodeP2PChunk(fileKey!, transferId, offset, plain);
          } finally {
            plain.fill(0);
          }
          try {
            dc.send(packet.buffer as ArrayBuffer);
          } finally {
            packet.fill(0);
          }
          const sentBytes = end;
          const elapsed = Math.max(0.05, (performance.now() - txStartMs) / 1000);
          const speedStr = `${formatBytes(Math.round(sentBytes / elapsed))}/с`;
          const pct = Math.min(100, Math.round((sentBytes / Math.max(1, file.size)) * 100));
          setP2pStatus(`P2P отправка: ${file.name} (${pct}% • ${speedStr})`);
          setP2pSendProgress({ id: transferId, name: file.name, pct, bytes: sentBytes, total: file.size });
        }

        throwIfCancelled();
        const completePromise = new Promise<boolean>((resolve) => {
          p2pCompleteResolverRef.current = { id: transferId, size: file.size, resolve };
          window.setTimeout(() => {
            if (p2pCompleteResolverRef.current?.id === transferId) {
              p2pCompleteResolverRef.current = null;
              resolve(false);
            }
          }, 120_000);
        });
        dc.send(JSON.stringify({ type: "file.done", id: transferId }));
        const completed = await completePromise;
        if (!completed) throw new Error("Получатель не подтвердил завершение передачи за 120 секунд.");
        const totalElapsed = Math.max(0.05, (performance.now() - txStartMs) / 1000);
        setP2pStatus(
          `P2P доставлен: ${file.name} (${formatBytes(file.size)} • ${formatBytes(Math.round(file.size / totalElapsed))}/с)`,
        );
        window.setTimeout(() => setP2pStatus(null), 4000);
      } catch (error) {
        if (p2pCompleteResolverRef.current?.id === transferId) {
          p2pCompleteResolverRef.current.resolve(false);
          p2pCompleteResolverRef.current = null;
        }
        try {
          dc.send(JSON.stringify({ type: "file.cancel", id: transferId }));
        } catch {}
        setP2pStatus(`Ошибка P2P передачи: ${(error as Error).message}`);
      } finally {
        fileKey?.fill(0);
        if (p2pAcceptResolverRef.current?.id === transferId) {
          p2pAcceptResolverRef.current.resolve(false);
          p2pAcceptResolverRef.current = null;
        }
        if (p2pCompleteResolverRef.current?.id === transferId) {
          p2pCompleteResolverRef.current.resolve(false);
          p2pCompleteResolverRef.current = null;
        }
        if (p2pActiveSendIdRef.current === transferId) p2pActiveSendIdRef.current = null;
        p2pTransferSlotRef.current.release(transferId);
        if (p2pCancelledSendIdRef.current === transferId) p2pCancelledSendIdRef.current = null;
        setP2pSendProgress(null);
      }
    },
    [currentRoomKeyRef, setCallError],
  );

  return {
    fileDcRef,
    p2pStatus,
    setP2pStatus,
    p2pSendProgress,
    p2pRecvProgress,
    p2pReceivedFiles,
    setP2pReceivedFiles,
    p2pPendingOffer,
    p2pReceiverDecisionRef,
    setupFileDataChannel,
    sendP2PFile,
    cancelP2PTransfer,
    resetP2POnCallCleanup,
  };
}

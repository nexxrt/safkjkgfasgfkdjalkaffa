"use client";

import React, { useEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import type { Member } from "@/lib/chat-types";
import type { Channel, VoiceParticipant } from "@/lib/app-types";
import type { IncomingCallState, StreamStatsState } from "@/hooks/useCallManager";
import type { P2PTransferState } from "@/hooks/useP2PFileTransfer";
import { TemplateAvatar, memberDisplayName } from "./TemplateAvatar";
import { TIcon } from "./TemplateIcons";

function StreamVideo({
  stream,
  muted = false,
  mirror = false,
  onClick,
}: {
  stream: MediaStream;
  muted?: boolean;
  mirror?: boolean;
  onClick?: () => void;
}) {
  const ref = useRef<HTMLVideoElement | null>(null);
  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    if (el.srcObject !== stream) el.srcObject = stream;
    el.play().catch(() => {});
  }, [stream]);
  return (
    <video
      ref={ref}
      autoPlay
      playsInline
      muted={muted}
      onClick={onClick}
      style={{
        width: "100%",
        height: "100%",
        objectFit: "cover",
        borderRadius: "8px",
        transform: mirror ? "scaleX(-1)" : undefined,
        cursor: onClick ? "zoom-in" : undefined,
      }}
    />
  );
}

function RemoteAudioElement({
  stream,
  muted,
  volume,
}: {
  stream: MediaStream;
  muted: boolean;
  volume: number;
}) {
  const ref = useRef<HTMLAudioElement | null>(null);
  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    if (el.srcObject !== stream) el.srcObject = stream;
    el.muted = muted;
    el.volume = Math.max(0, Math.min(1, volume));
    el.play().catch(() => {});
  }, [stream, muted, volume]);
  return <audio ref={ref} autoPlay playsInline hidden />;
}

export interface TemplateCallSurfaceProps {
  callStatus: "idle" | "calling" | "ringing" | "connected";
  callTopology: "p2p-mesh" | "sfu";
  activeVoiceChannelId: string | null;
  voiceChannel?: Channel | null;
  voiceParticipants: VoiceParticipant[];
  peerMember?: Member | null;
  selfMember?: Member | null;
  members: Member[];
  callConnectedAt: number | null;
  iceState: string;
  mediaE2eeActive: boolean;
  micOn: boolean;
  deafened: boolean;
  camOn: boolean;
  screenOn: boolean;
  localStream: MediaStream | null;
  screenStream: MediaStream | null;
  remoteStreams: { id: string; stream: MediaStream }[];
  remoteStreamMeta: Record<string, { userId: string; deviceId: string; kind?: string }>;
  streamAudioPrefs: Record<string, { volume: number; muted: boolean }>;
  streamStats: StreamStatsState;
  packetLossPct: number;
  inlineDock: boolean;
  detached: boolean;
  onToggleDetached: () => void;
  onReturnToChat: () => void;
  onToggleMic: () => void;
  onToggleDeafen: () => void;
  onToggleCam: () => void;
  onToggleScreen: () => void;
  onOpenSoundpad: () => void;
  onOpenStreamSettings: () => void;
  onFinish: () => void;
  onFullscreenStream: (stream: MediaStream) => void;
  // Direct P2P file transfer
  p2pSendProgress: P2PTransferState | null;
  p2pRecvProgress: P2PTransferState | null;
  p2pPendingOffer?: { id: string; name: string; size: number } | null;
  p2pReceivedFiles?: { id: string; name: string; size: number; url: string }[];
  onP2PDecision?: (accept: boolean) => void;
  onRemoveP2PFile?: (fileId: string) => void;
  onSendP2PFile: (file: File) => void;
  onCancelP2P: () => void;
  // Incoming P2P call
  incomingCall: IncomingCallState | null;
  onAcceptIncoming: (video: boolean) => void;
  onRejectIncoming: () => void;
}

export function TemplateCallSurface({
  callStatus,
  callTopology,
  activeVoiceChannelId,
  voiceChannel,
  voiceParticipants,
  peerMember,
  selfMember,
  members,
  callConnectedAt,
  iceState,
  mediaE2eeActive,
  micOn,
  deafened,
  camOn,
  screenOn,
  localStream,
  screenStream,
  remoteStreams,
  remoteStreamMeta,
  streamAudioPrefs,
  streamStats,
  packetLossPct,
  inlineDock,
  detached,
  onToggleDetached,
  onReturnToChat,
  onToggleMic,
  onToggleDeafen,
  onToggleCam,
  onToggleScreen,
  onOpenSoundpad,
  onOpenStreamSettings,
  onFinish,
  onFullscreenStream,
  p2pSendProgress,
  p2pRecvProgress,
  p2pPendingOffer,
  p2pReceivedFiles = [],
  onP2PDecision,
  onRemoveP2PFile,
  onSendP2PFile,
  onCancelP2P,
  incomingCall,
  onAcceptIncoming,
  onRejectIncoming,
}: TemplateCallSurfaceProps) {
  const [elapsedSec, setElapsedSec] = useState(0);
  const [transferOpen, setTransferOpen] = useState(false);
  const [selectedFiles, setSelectedFiles] = useState<File[]>([]);
  const [portalReady, setPortalReady] = useState(false);
  useEffect(() => {
    setPortalReady(true);
  }, []);
  const pipDialogRef = useRef<HTMLDialogElement | null>(null);
  const transferDialogRef = useRef<HTMLDialogElement | null>(null);
  const transferInputRef = useRef<HTMLInputElement | null>(null);
  const pipPosRef = useRef<{ x: number; y: number; edgeX: "left" | "right" | null; edgeY: "top" | "bottom" | null } | null>(null);
  const pipDragRef = useRef<{ id: number; x: number; y: number; left: number; top: number; moved: boolean; leftNow: number; topNow: number } | null>(null);

  const isActive = callStatus === "calling" || callStatus === "connected";
  const isVoiceRoom = Boolean(activeVoiceChannelId);
  const showInline = isActive && inlineDock && !detached;
  const showFloating = isActive && (!inlineDock || detached);

  useEffect(() => {
    if (!callConnectedAt || callStatus !== "connected") {
      setElapsedSec(0);
      return;
    }
    const tick = () => setElapsedSec(Math.max(0, Math.floor((Date.now() - callConnectedAt) / 1000)));
    tick();
    const id = window.setInterval(tick, 500);
    return () => window.clearInterval(id);
  }, [callConnectedAt, callStatus]);

  // Manage non-modal PiP <dialog> open/close cleanly
  useEffect(() => {
    const dlg = pipDialogRef.current;
    if (!dlg) return;
    if (showFloating) {
      if (!dlg.open) {
        try {
          dlg.show();
        } catch {}
      }
    } else if (dlg.open) {
      dlg.close();
    }
  }, [showFloating]);

  useEffect(() => {
    if (p2pPendingOffer) setTransferOpen(true);
  }, [p2pPendingOffer]);

  useEffect(() => {
    const dlg = transferDialogRef.current;
    if (!dlg) return;
    if (transferOpen) {
      if (!dlg.open) dlg.showModal();
    } else if (dlg.open) {
      dlg.close();
    }
  }, [transferOpen]);

  const pipBounds = () => {
    const dlg = pipDialogRef.current;
    const gap = 12;
    const vw = window.visualViewport?.width ?? window.innerWidth;
    const vh = window.visualViewport?.height ?? window.innerHeight;
    const vx = window.visualViewport?.offsetLeft ?? 0;
    const vy = window.visualViewport?.offsetTop ?? 0;
    const w = dlg?.offsetWidth || 340;
    const h = dlg?.offsetHeight || 260;
    const left = vx + Math.min(gap, Math.max(0, (vw - w) / 2));
    const top = vy + Math.min(gap, Math.max(0, (vh - h) / 2));
    return { left, top, right: Math.max(left, vx + vw - w - gap), bottom: Math.max(top, vy + vh - h - gap) };
  };

  const placePip = (x: number, y: number) => {
    const dlg = pipDialogRef.current;
    if (!dlg) return;
    dlg.style.setProperty("--pip-x", `${x}px`);
    dlg.style.setProperty("--pip-y", `${y}px`);
    dlg.dataset.pipPlaced = "true";
  };

  const handlePipPointerDown = (e: React.PointerEvent<HTMLElement>) => {
    const dlg = pipDialogRef.current;
    if (!showFloating || !dlg || !dlg.open || pipDragRef.current || !e.isPrimary || e.button !== 0) return;
    const target = e.target as HTMLElement;
    if (target.closest("button,a,input,select,textarea") && !target.closest("#pip-grip")) return;
    const r = dlg.getBoundingClientRect();
    pipDragRef.current = { id: e.pointerId, x: e.clientX, y: e.clientY, left: r.left, top: r.top, moved: false, leftNow: r.left, topNow: r.top };
    e.currentTarget.setPointerCapture(e.pointerId);
  };

  const handlePipPointerMove = (e: React.PointerEvent<HTMLElement>) => {
    const drag = pipDragRef.current;
    const dlg = pipDialogRef.current;
    if (!drag || !dlg || e.pointerId !== drag.id) return;
    const dx = e.clientX - drag.x;
    const dy = e.clientY - drag.y;
    if (!drag.moved && Math.hypot(dx, dy) < 3) return;
    drag.moved = true;
    dlg.dataset.pipDragging = "true";
    const b = pipBounds();
    drag.leftNow = Math.max(b.left, Math.min(b.right, drag.left + dx));
    drag.topNow = Math.max(b.top, Math.min(b.bottom, drag.top + dy));
    placePip(drag.leftNow, drag.topNow);
  };

  const handlePipPointerUp = (e: React.PointerEvent<HTMLElement>) => {
    const drag = pipDragRef.current;
    const dlg = pipDialogRef.current;
    if (!drag || !dlg || e.pointerId !== drag.id) return;
    pipDragRef.current = null;
    delete dlg.dataset.pipDragging;
    if (e.currentTarget.hasPointerCapture(drag.id)) e.currentTarget.releasePointerCapture(drag.id);
    if (!drag.moved) return;
    const b = pipBounds();
    const magnet = 34;
    const h = drag.leftNow - b.left <= b.right - drag.leftNow ? "left" : "right";
    const v = drag.topNow - b.top <= b.bottom - drag.topNow ? "top" : "bottom";
    const edgeX = Math.abs(drag.leftNow - b[h]) <= magnet ? h : null;
    const edgeY = Math.abs(drag.topNow - b[v]) <= magnet ? v : null;
    const endX = edgeX ? b[edgeX] : drag.leftNow;
    const endY = edgeY ? b[edgeY] : drag.topNow;
    pipPosRef.current = { x: endX, y: endY, edgeX, edgeY };
    placePip(endX, endY);
  };

  const formatClock = (s: number) => `${String(Math.floor(s / 60)).padStart(2, "0")}:${String(s % 60).padStart(2, "0")}`;
  const hasRemoteVideo = remoteStreams.some((r) => r.stream.getVideoTracks().some((t) => t.readyState === "live"));
  const hasAnyVideo = camOn || hasRemoteVideo;

  const callTitle = isVoiceRoom
    ? voiceChannel?.name || "Голосовой канал"
    : hasAnyVideo
      ? "Видеозвонок P2P"
      : "Голосовой звонок P2P";

  const scopeCaption = isVoiceRoom
    ? `Go-SFU · ${voiceParticipants.length || 1} уч.${mediaE2eeActive ? " · E2EE v4" : ""}${streamStats.rttMs !== null ? ` · ${streamStats.rttMs} мс` : ""}`
    : `Прямой P2P · ${peerMember ? memberDisplayName(peerMember) : "собеседник"}${mediaE2eeActive ? " · E2EE v4" : ""}${streamStats.rttMs !== null ? ` · ${streamStats.rttMs} мс` : ""}`;

  const stageLabel =
    callStatus === "calling"
      ? "Вызов…"
      : iceState === "connected" || iceState === "completed"
        ? "На связи"
        : iceState === "checking"
          ? "Подключение…"
          : "На связи";

  const surfaceContent = (
    <section id="call-surface" className="modal">
      <header
        className="modal-head"
        onPointerDown={handlePipPointerDown}
        onPointerMove={handlePipPointerMove}
        onPointerUp={handlePipPointerUp}
      >
        <div className="modal-heading">
          <span className="item-icon" id="call-heading-icon">
            <TIcon id={hasAnyVideo ? "video" : "phone"} />
          </span>
          <div>
            <h3 id="demo-call-dialog-heading">
              <span id="demo-call-title">{callTitle}</span>
            </h3>
            <p>
              <span className="call-full-description" id="call-scope-caption">{scopeCaption}</span>
              <span className="call-compact-description">
                {isVoiceRoom ? `SFU · ${voiceParticipants.length || 1}` : "P2P"}
              </span>
            </p>
          </div>
        </div>
        <div className="call-topline">
          <div className="call-session">
            <span className="call-stage-label" id="call-stage-label" role="status">
              {stageLabel}
            </span>
            {callStatus === "connected" && (
              <time className="call-clock" id="call-clock" role="timer" aria-label="Длительность разговора">
                {formatClock(elapsedSec)}
              </time>
            )}
          </div>
          <button
            type="button"
            className="x call-dock-toggle"
            id="call-dock-toggle"
            aria-label={showInline ? "Открепить звонок" : "Вернуть звонок в чат"}
            title={showInline ? "Открепить звонок" : "Вернуть звонок в чат"}
            onClick={showInline ? onToggleDetached : onReturnToChat}
          >
            <TIcon id="call-pip-icon" />
          </button>
          <button
            type="button"
            className="pip-grip"
            id="pip-grip"
            aria-label="Переместить окно звонка"
            title="Перетащить окно"
          >
            <TIcon id="call-pip-grip-icon" />
          </button>
        </div>
      </header>

      <div className="modal-body call-layout">
        <div
          className="call-media"
          id="call-media"
          data-video={String(hasAnyVideo)}
          data-screen={String(screenOn || hasRemoteVideo)}
          data-group={String(isVoiceRoom)}
        >
          {/* Direct 1-on-1 P2P tile */}
          {!isVoiceRoom && (
            <div className="call-tile" id="call-person-tile">
              {remoteStreams.find((r) => r.stream.getVideoTracks().length > 0) ? (
                <StreamVideo
                  stream={remoteStreams.find((r) => r.stream.getVideoTracks().length > 0)!.stream}
                  onClick={() =>
                    onFullscreenStream(remoteStreams.find((r) => r.stream.getVideoTracks().length > 0)!.stream)
                  }
                />
              ) : (
                <>
                  <div className="call-portrait" id="demo-call-avatar">
                    <TemplateAvatar member={peerMember} className="dm-avatar" />
                  </div>
                  <strong className="call-label" id="demo-call-person">
                    {memberDisplayName(peerMember, "Собеседник")}
                  </strong>
                  <small id="call-peer-caption">
                    {callTopology === "sfu" ? "SFU" : "Прямое P2P соединение"}
                  </small>
                </>
              )}
            </div>
          )}

          {/* Group SFU Voice Room tiles */}
          {isVoiceRoom && (
            <div className="call-group-tiles" id="call-group-tiles">
              {voiceParticipants.map((p) => {
                const mem = members.find((m) => m.user_id === p.user_id);
                const isSelf = selfMember && p.user_id === selfMember.user_id;
                const matchingVideo = !isSelf
                  ? remoteStreams.find((r) => {
                      const meta = remoteStreamMeta[r.id];
                      const matchesUser = meta?.userId === p.user_id || r.id === p.user_id;
                      return matchesUser && r.stream.getVideoTracks().some((t) => t.readyState === "live");
                    })
                  : null;
                return (
                  <div
                    key={p.device_id}
                    className="call-group-member"
                    style={
                      p.speaking
                        ? { boxShadow: "inset 0 0 0 1.5px #4cc38a" }
                        : undefined
                    }
                  >
                    {matchingVideo ? (
                      <div style={{ width: "100%", height: "86px", overflow: "hidden", borderRadius: "6px" }}>
                        <StreamVideo
                          stream={matchingVideo.stream}
                          onClick={() => onFullscreenStream(matchingVideo.stream)}
                        />
                      </div>
                    ) : (
                      <TemplateAvatar member={mem} className="voice-avatar" speaking={p.speaking} />
                    )}
                    <span>
                      {memberDisplayName(mem, p.user_id.slice(0, 8))}
                      {isSelf ? " (Вы)" : ""}
                    </span>
                    <span style={{ marginLeft: "auto", fontSize: "10px", opacity: 0.72, display: "flex", gap: "4px" }}>
                      {p.muted && <span title="Микрофон выключен">🔇</span>}
                      {p.deafened && <span title="Звук выключен">🔕</span>}
                      {p.screen_on && <span title="Демонстрация экрана">🖥️</span>}
                    </span>
                  </div>
                );
              })}
              {voiceParticipants.length === 0 && (
                <div className="call-group-member">
                  <TemplateAvatar member={selfMember} className="voice-avatar" />
                  <span>{memberDisplayName(selfMember, "Вы")} (Вы)</span>
                </div>
              )}
            </div>
          )}

          {/* Local Camera Tile */}
          {camOn && localStream && localStream.getVideoTracks().length > 0 && (
            <div className="call-tile" id="call-local">
              <StreamVideo stream={localStream} muted mirror onClick={() => onFullscreenStream(localStream)} />
              <strong className="call-label">Вы</strong>
            </div>
          )}

          {/* Screen Share Tile (local or remote video screen) */}
          {screenOn && screenStream && (
            <div className="call-tile call-screen-tile" id="call-screen">
              <StreamVideo stream={screenStream} muted onClick={() => onFullscreenStream(screenStream)} />
              <strong className="call-label">Ваш экран</strong>
              <small>Нажмите для полноэкранного режима</small>
            </div>
          )}
        </div>

        <div className="call-controls" aria-label="Управление звонком">
          <button
            type="button"
            className="call-action"
            id="call-mute"
            data-muted={String(!micOn)}
            aria-label={micOn ? "Выключить микрофон" : "Включить микрофон"}
            aria-pressed={!micOn}
            title={micOn ? "Выключить микрофон" : "Включить микрофон"}
            onClick={onToggleMic}
          >
            <span className="call-key">
              <svg aria-hidden="true" viewBox="0 0 24 24">
                <use href="#mic" />
                <path className="call-mute-mark" d="M4.5 4.5l15 15" />
              </svg>
            </span>
            <span>Микрофон</span>
          </button>

          {isVoiceRoom && (
            <button
              type="button"
              className="call-action"
              aria-label={deafened ? "Включить звук комнаты" : "Отключить звук комнаты"}
              aria-pressed={deafened}
              title={deafened ? "Включить звук" : "Отключить звук"}
              onClick={onToggleDeafen}
            >
              <span className="call-key">
                <TIcon id="bell" />
              </span>
              <span>{deafened ? "Без звука" : "Звук"}</span>
            </button>
          )}

          <button
            type="button"
            className="call-action"
            id="call-camera"
            aria-label="Камера"
            aria-pressed={camOn}
            title={camOn ? "Выключить камеру" : "Включить камеру"}
            onClick={onToggleCam}
          >
            <span className="call-key">
              <TIcon id="video" />
            </span>
            <span>Камера</span>
          </button>

          <button
            type="button"
            className="call-action"
            id="call-share"
            aria-label="Показ экрана"
            aria-pressed={screenOn}
            title={screenOn ? "Остановить показ экрана" : "Показать экран"}
            onClick={onToggleScreen}
          >
            <span className="call-key">
              <TIcon id="call-screen-icon" />
            </span>
            <span>Экран</span>
          </button>

          {!isVoiceRoom && (
            <button
              type="button"
              className="call-action"
              id="call-transfer"
              aria-label="Передача файлов P2P"
              title="Передача файлов P2P"
              onClick={() => setTransferOpen(true)}
            >
              <span className="call-key">
                <TIcon id="clip" />
              </span>
              <span>Файлы</span>
            </button>
          )}

          <button
            type="button"
            className="call-action"
            aria-label="Soundpad"
            title="Soundpad"
            onClick={onOpenSoundpad}
          >
            <span className="call-key">
              <TIcon id="music" />
            </span>
            <span>Звуки</span>
          </button>

          <button
            type="button"
            className="call-action"
            aria-label="Параметры звонка"
            title="Устройства и качество"
            onClick={onOpenStreamSettings}
          >
            <span className="call-key">
              <TIcon id="tune" />
            </span>
            <span>Качество</span>
          </button>

          <button
            type="button"
            className="call-action call-finish"
            id="call-finish"
            onClick={onFinish}
          >
            <span className="call-key">
              <TIcon id="phone" />
            </span>
            <span>{isVoiceRoom ? "Выйти" : "Завершить"}</span>
          </button>
        </div>
      </div>

      <footer className="modal-foot">
        <p>
          {mediaE2eeActive
            ? "Media E2EE v4 активно"
            : "DTLS-SRTP шифрование"}
          {packetLossPct > 0 ? ` · потери ${packetLossPct}%` : ""}
        </p>
        <div className="actions">
          {!showInline && (
            <button type="button" className="secondary" id="call-chat" onClick={onReturnToChat}>
              Вернуть в чат
            </button>
          )}
        </div>
      </footer>
    </section>
  );

  const floatingOverlays = (
    <>
      {/* Detached magnetic draggable PiP dialog */}
      <dialog
        ref={pipDialogRef}
        id="demo-call-dialog"
        className="studio-window example-dialog studio-compact"
        data-theme="graphite"
        data-call-state={callStatus === "connected" ? "connected" : "calling"}
        aria-labelledby="demo-call-dialog-heading"
      >
        {showFloating ? surfaceContent : null}
      </dialog>

      {/* Incoming Direct P2P Call notification (rings WITHOUT dropping an active voice room!) */}
      {incomingCall && (
        <div
          className="studio-window studio-compact"
          data-theme="graphite"
          style={{
            position: "fixed",
            right: "18px",
            bottom: "18px",
            zIndex: 90,
            width: "min(390px, calc(100vw - 24px))",
            maxWidth: "calc(100vw - 24px)",
          }}
        >
          <section className="modal" style={{ width: "100%", maxWidth: "100%", minWidth: 0 }}>
            <header className="modal-head">
              <div className="modal-heading">
                <span className="item-icon">
                  <TIcon id={incomingCall.video ? "video" : "phone"} />
                </span>
                <div>
                  <h3>Входящий P2P-звонок</h3>
                  <p>
                    {memberDisplayName(
                      members.find((m) => m.user_id === incomingCall.fromUserId),
                      "Участник",
                    )}
                    {isVoiceRoom ? " · вы сейчас в голосовой комнате" : ""}
                  </p>
                </div>
              </div>
            </header>
            <div className="modal-body" style={{ fontSize: "12px", color: "var(--sub)" }}>
              {isVoiceRoom
                ? "Принятие переведёт вас из текущей голосовой комнаты в прямой P2P-звонок."
                : incomingCall.mediaE2EE
                  ? "Защищено Media E2EE v4 + DTLS-SRTP."
                  : "Прямое зашифрованное P2P соединение."}
            </div>
            <footer className="modal-foot">
              <p>{incomingCall.video ? "Видеовызов" : "Аудиовызов"}</p>
              <div className="actions">
                <button type="button" className="secondary" onClick={onRejectIncoming}>
                  Отклонить
                </button>
                <button type="button" className="primary" onClick={() => onAcceptIncoming(false)}>
                  Ответить
                </button>
                {incomingCall.video && (
                  <button type="button" className="primary" onClick={() => onAcceptIncoming(true)}>
                    С видео
                  </button>
                )}
              </div>
            </footer>
          </section>
        </div>
      )}

      {/* Real P2P File Transfer Dialog */}
      <dialog
        ref={transferDialogRef}
        id="transfer-dialog"
        className="studio-window example-dialog"
        data-theme="graphite"
        aria-labelledby="transfer-dialog-heading"
        onClose={() => setTransferOpen(false)}
      >
        <section className="modal">
          <header className="modal-head">
            <div className="modal-heading">
              <span className="item-icon">
                <TIcon id="clip" />
              </span>
              <div>
                <h3 id="transfer-dialog-heading">Передача файлов P2P</h3>
                <p>Прямой зашифрованный RTCDataChannel без сохранения на сервере</p>
              </div>
            </div>
            <button type="button" className="x" aria-label="Закрыть передачу" onClick={() => setTransferOpen(false)}>
              <TIcon id="studio-x" />
            </button>
          </header>
          <div className="modal-body transfer-body">
            <input
              ref={transferInputRef}
              id="transfer-input"
              type="file"
              multiple
              hidden
              onChange={(e) => {
                const picked = e.target.files ? Array.from(e.target.files) : [];
                if (picked.length > 0) setSelectedFiles(picked);
                e.target.value = "";
              }}
            />
            <div id="transfer-list" aria-label="Выбранные файлы">
              {p2pPendingOffer && (
                <div className="transfer-row" style={{ flexWrap: "wrap", gap: "8px", borderColor: "rgba(126,184,231,.4)" }}>
                  <span>
                    Входящий P2P файл: <strong>{p2pPendingOffer.name}</strong> ({(p2pPendingOffer.size / 1024).toFixed(1)} КБ)
                  </span>
                  <div style={{ display: "flex", gap: "6px" }}>
                    <button type="button" className="primary" onClick={() => onP2PDecision?.(true)}>
                      Принять
                    </button>
                    <button type="button" className="secondary" onClick={() => onP2PDecision?.(false)}>
                      Отклонить
                    </button>
                  </div>
                </div>
              )}
              {p2pReceivedFiles.map((rf) => (
                <div key={rf.id} className="transfer-row">
                  <a href={rf.url} download={rf.name} style={{ color: "#9dc4ef", textDecoration: "underline" }}>
                    {rf.name} ({(rf.size / 1024).toFixed(1)} КБ)
                  </a>
                  <button type="button" className="secondary" onClick={() => onRemoveP2PFile?.(rf.id)}>
                    Скрыть
                  </button>
                </div>
              ))}
              {selectedFiles.map((f, idx) => (
                <div key={`${f.name}-${idx}`} className="transfer-row">
                  <span>{f.name}</span>
                  <small>{(f.size / 1024).toFixed(1)} КБ</small>
                </div>
              ))}
              {selectedFiles.length === 0 && !p2pSendProgress && !p2pRecvProgress && !p2pPendingOffer && p2pReceivedFiles.length === 0 && (
                <p className="empty">Выберите файлы для прямой отправки собеседнику.</p>
              )}
            </div>
            {(p2pSendProgress || p2pRecvProgress) && (
              <>
                <progress
                  id="transfer-progress"
                  max={100}
                  value={p2pSendProgress?.pct ?? p2pRecvProgress?.pct ?? 0}
                />
                <p id="transfer-status" role="status">
                  {p2pSendProgress
                    ? `Отправка ${p2pSendProgress.name}: ${p2pSendProgress.pct}%`
                    : `Приём ${p2pRecvProgress?.name}: ${p2pRecvProgress?.pct}%`}
                </p>
              </>
            )}
          </div>
          <footer className="modal-foot">
            <p>End-to-End P2P DataChannel</p>
            <div className="actions">
              <button
                type="button"
                className="secondary"
                id="transfer-pick"
                onClick={() => transferInputRef.current?.click()}
              >
                Выбрать файлы
              </button>
              {(p2pSendProgress || p2pRecvProgress) && (
                <button type="button" className="secondary" id="transfer-cancel" onClick={onCancelP2P}>
                  Остановить
                </button>
              )}
              <button
                type="button"
                className="primary"
                id="transfer-send"
                disabled={selectedFiles.length === 0}
                onClick={() => {
                  for (const f of selectedFiles) onSendP2PFile(f);
                  setSelectedFiles([]);
                }}
              >
                Отправить
              </button>
            </div>
          </footer>
        </section>
      </dialog>
    </>
  );

  return (
    <>
      {/* Hidden audio playback elements for all remote streams respecting per-peer volume & deafen */}
      {isActive &&
        remoteStreams.map((rs) => {
          const pref = streamAudioPrefs[rs.id];
          return (
            <RemoteAudioElement
              key={`audio-${rs.id}`}
              stream={rs.stream}
              muted={deafened || Boolean(pref?.muted)}
              volume={pref?.volume ?? 1}
            />
          );
        })}

      {/* Inline docked call surface (rendered inside stage when showInline) */}
      <section
        id="call-inline"
        className="studio-window call-inline"
        data-theme="graphite"
        data-call-state={callStatus === "connected" ? "connected" : "calling"}
        aria-labelledby="demo-call-dialog-heading"
        hidden={!showInline}
      >
        {showInline ? surfaceContent : null}
      </section>

      {portalReady && typeof document !== "undefined" ? createPortal(floatingOverlays, document.body) : floatingOverlays}
    </>
  );
}

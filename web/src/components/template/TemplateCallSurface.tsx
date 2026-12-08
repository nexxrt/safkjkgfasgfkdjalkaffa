"use client";

import React, { useEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import type { Member } from "@/lib/chat-types";
import type { Channel, VoiceParticipant } from "@/lib/app-types";
import type {
  CallAudioDiagnostics,
  DisconnectedCallPeer,
  IncomingCallState,
  StreamStatsState,
} from "@/hooks/useCallManager";
import type { ClientSettings } from "@/components/SettingsModal";
import type { P2PTransferState } from "@/hooks/useP2PFileTransfer";
import type { IncomingFileP2PConsent } from "@/lib/p2p-signal-guard";
import { soundManager } from "@/lib/sound";
import type { ModuleCallActionContribution } from "@/modules/contracts";
import { TemplateAvatar, memberDisplayName } from "./TemplateAvatar";
import { TIcon } from "./TemplateIcons";

function StreamVideo({
  stream,
  muted = true,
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
    el.muted = muted;
    el.play().catch(() => {});
  }, [stream, muted]);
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
        objectFit: "contain",
        background: "#121216",
        borderRadius: "8px",
        transform: mirror ? "scaleX(-1)" : undefined,
        cursor: onClick ? "zoom-in" : undefined,
      }}
    />
  );
}

function RemoteAudioElement({
  streamId,
  stream,
  muted,
  volume,
  audioOutputId,
  registerElement,
  onPlaybackState,
}: {
  streamId: string;
  stream: MediaStream;
  muted: boolean;
  volume: number;
  audioOutputId?: string;
  registerElement: (id: string, el: HTMLAudioElement | null) => void;
  onPlaybackState: (id: string, state: "playing" | "blocked" | "paused") => void;
}) {
  const ref = useRef<HTMLAudioElement | null>(null);
  useEffect(() => {
    const el = ref.current;
    registerElement(streamId, el);
    return () => registerElement(streamId, null);
  }, [registerElement, streamId]);

  useEffect(() => {
    const el = ref.current as (HTMLAudioElement & { setSinkId?: (id: string) => Promise<void> }) | null;
    if (!el || typeof el.setSinkId !== "function") return;
    const sinkId = audioOutputId?.trim() ? audioOutputId : "default";
    el.setSinkId(sinkId).catch(() => {});
  }, [audioOutputId]);

  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    if (el.srcObject !== stream) el.srcObject = stream;
    el.muted = muted;
    el.volume = Math.max(0, Math.min(1, volume));
    const onPlaying = () => onPlaybackState(streamId, "playing");
    const onPause = () => {
      if (!muted) onPlaybackState(streamId, "paused");
    };
    el.addEventListener("playing", onPlaying);
    el.addEventListener("pause", onPause);

    const attemptPlay = () => {
      const p = el.play();
      if (p && typeof p.then === "function") {
        p.then(() => {
          onPlaybackState(streamId, "playing");
        }).catch(() => {
          onPlaybackState(streamId, "blocked");
        });
      }
    };

    const boundTracks = new Set<MediaStreamTrack>();
    const bindTrack = (track: MediaStreamTrack) => {
      if (track.kind !== "audio" || boundTracks.has(track)) return;
      boundTracks.add(track);
      track.addEventListener("unmute", attemptPlay);
    };
    const onAddTrack = (ev: MediaStreamTrackEvent) => {
      if (ev.track) bindTrack(ev.track);
      attemptPlay();
    };

    for (const track of stream.getAudioTracks()) {
      bindTrack(track);
    }
    attemptPlay();
    stream.addEventListener("addtrack", onAddTrack);
    return () => {
      el.removeEventListener("playing", onPlaying);
      el.removeEventListener("pause", onPause);
      stream.removeEventListener("addtrack", onAddTrack);
      for (const track of boundTracks) {
        track.removeEventListener("unmute", attemptPlay);
      }
      boundTracks.clear();
    };
  }, [streamId, stream, muted, volume, onPlaybackState]);

  return (
    <audio
      ref={ref}
      autoPlay
      playsInline
      aria-hidden="true"
      data-remote-audio={streamId}
      style={{ position: "fixed", width: 0, height: 0, opacity: 0, pointerEvents: "none" }}
    />
  );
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
  localSpeaking?: boolean;
  remoteSpeaking?: boolean;
  camOn: boolean;
  screenOn: boolean;
  localStream: MediaStream | null;
  screenStream: MediaStream | null;
  remoteStreams: { id: string; stream: MediaStream }[];
  remoteStreamMeta: Record<string, { userId: string; deviceId: string; kind?: string }>;
  streamAudioPrefs: Record<string, { volume: number; muted: boolean }>;
  setStreamAudioPrefs?: React.Dispatch<React.SetStateAction<Record<string, { volume: number; muted: boolean }>>>;
  streamStats: StreamStatsState;
  packetLossPct: number;
  audioDiagnostics?: CallAudioDiagnostics;
  audioOutputId?: string;
  inlineDock: boolean;
  detached: boolean;
  pipHidden?: boolean;
  onHidePip?: () => void;
  onShowPip?: () => void;
  onReturnFromHiddenBar?: () => void;
  showStreamSettings?: boolean;
  setShowStreamSettings?: React.Dispatch<React.SetStateAction<boolean>>;
  callInputDevices?: MediaDeviceInfo[];
  callDeviceError?: string | null;
  clientSettings?: ClientSettings;
  onUpdateClientSettings?: (next: ClientSettings) => void;
  onChangeCallInputDevice?: (kind: "audioinput" | "videoinput", deviceId: string) => void;
  onApplyLiveCallSettings?: (next?: ClientSettings) => void;
  onToggleDetached: () => void;
  onReturnToChat: () => void;
  onToggleMic: () => void;
  onToggleDeafen: () => void;
  onToggleCam: () => void;
  onToggleScreen: () => void;
  moduleCallActions?: readonly ModuleCallActionContribution[];
  onOpenStreamSettings: () => void;
  onFinish: () => void;
  onFullscreenStream: (stream: MediaStream) => void;
  // Direct P2P file transfer (DM + explicit participant in group voice room)
  p2pStatus?: string | null;
  p2pSendProgress: P2PTransferState | null;
  p2pRecvProgress: P2PTransferState | null;
  p2pPendingOffer?: { id: string; name: string; size: number } | null;
  pendingFileP2PConnect?: IncomingFileP2PConsent | null;
  onAcceptFileP2PConnect?: () => void;
  onRejectFileP2PConnect?: () => void;
  p2pReceivedFiles?: { id: string; name: string; size: number; url: string }[];
  onP2PDecision?: (accept: boolean) => void;
  onRemoveP2PFile?: (fileId: string) => void;
  onSendP2PFile: (file: File) => void;
  onSendGroupP2PFile?: (targetUserId: string, targetDeviceId: string, file: File) => Promise<void>;
  onCancelP2P: () => void;
  // Incoming P2P call & reconnect recovery
  incomingCall: IncomingCallState | null;
  onAcceptIncoming: (video: boolean, autoEnableE2EE?: boolean) => void;
  onRejectIncoming: () => void;
  disconnectedCallPeer?: DisconnectedCallPeer | null;
  onReconnectCall?: () => void;
  onDismissReconnect?: () => void;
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
  localSpeaking = false,
  remoteSpeaking = false,
  camOn,
  screenOn,
  localStream,
  screenStream,
  remoteStreams,
  remoteStreamMeta,
  streamAudioPrefs,
  setStreamAudioPrefs,
  streamStats,
  packetLossPct,
  audioDiagnostics,
  audioOutputId,
  inlineDock,
  detached,
  pipHidden = false,
  onHidePip,
  onShowPip,
  onReturnFromHiddenBar,
  showStreamSettings = false,
  setShowStreamSettings,
  callInputDevices = [],
  callDeviceError = null,
  clientSettings,
  onUpdateClientSettings,
  onChangeCallInputDevice,
  onApplyLiveCallSettings,
  onToggleDetached,
  onReturnToChat,
  onToggleMic,
  onToggleDeafen,
  onToggleCam,
  onToggleScreen,
  moduleCallActions = [],
  onOpenStreamSettings,
  onFinish,
  onFullscreenStream,
  p2pStatus = null,
  p2pSendProgress,
  p2pRecvProgress,
  p2pPendingOffer,
  pendingFileP2PConnect = null,
  onAcceptFileP2PConnect,
  onRejectFileP2PConnect,
  p2pReceivedFiles = [],
  onP2PDecision,
  onRemoveP2PFile,
  onSendP2PFile,
  onSendGroupP2PFile,
  onCancelP2P,
  incomingCall,
  onAcceptIncoming,
  onRejectIncoming,
  disconnectedCallPeer = null,
  onReconnectCall,
  onDismissReconnect,
}: TemplateCallSurfaceProps) {
  const [elapsedSec, setElapsedSec] = useState(0);
  const [transferOpen, setTransferOpen] = useState(false);
  const [telemetryOpen, setTelemetryOpen] = useState(false);
  const [localSettingsOpen, setLocalSettingsOpen] = useState(false);
  const [selectedFiles, setSelectedFiles] = useState<File[]>([]);
  const [selectedRecipientDeviceId, setSelectedRecipientDeviceId] = useState<string>("");
  const [sendingGroupFiles, setSendingGroupFiles] = useState(false);
  const [playbackByStream, setPlaybackByStream] = useState<Record<string, "playing" | "blocked" | "paused">>({});
  const audioElementsRef = useRef<Map<string, HTMLAudioElement>>(new Map());
  const [portalReady, setPortalReady] = useState(false);
  useEffect(() => {
    setPortalReady(true);
  }, []);

  const registerAudioElement = React.useCallback((id: string, el: HTMLAudioElement | null) => {
    if (el) audioElementsRef.current.set(id, el);
    else audioElementsRef.current.delete(id);
  }, []);

  const handleAudioPlaybackState = React.useCallback(
    (id: string, state: "playing" | "blocked" | "paused") => {
      setPlaybackByStream((prev) => (prev[id] === state ? prev : { ...prev, [id]: state }));
    },
    [],
  );

  // Prune playback state for removed streams
  useEffect(() => {
    const activeIds = new Set(remoteStreams.map((r) => r.id));
    setPlaybackByStream((prev) => {
      let changed = false;
      const next: Record<string, "playing" | "blocked" | "paused"> = {};
      for (const [k, v] of Object.entries(prev)) {
        if (activeIds.has(k)) next[k] = v;
        else changed = true;
      }
      return changed ? next : prev;
    });
  }, [remoteStreams]);

  const handleUnlockAudio = () => {
    void soundManager.unlockAudioContext();
    audioElementsRef.current.forEach((el, id) => {
      el.muted = deafened || Boolean(streamAudioPrefs[id]?.muted);
      el.play()
        .then(() => handleAudioPlaybackState(id, "playing"))
        .catch(() => handleAudioPlaybackState(id, "blocked"));
    });
  };
  const pipDialogRef = useRef<HTMLDialogElement | null>(null);
  const transferDialogRef = useRef<HTMLDialogElement | null>(null);
  const transferInputRef = useRef<HTMLInputElement | null>(null);
  const pipPosRef = useRef<{ x: number; y: number; edgeX: "left" | "right" | null; edgeY: "top" | "bottom" | null } | null>(null);
  const pipDragRef = useRef<{ id: number; x: number; y: number; left: number; top: number; moved: boolean; leftNow: number; topNow: number } | null>(null);

  const isActive = callStatus === "calling" || callStatus === "connected";
  const isVoiceRoom = Boolean(activeVoiceChannelId);
  const showInline = isActive && inlineDock && !detached;
  const wouldFloat = isActive && (!inlineDock || detached);
  const showFloating = wouldFloat && !pipHidden;
  const showHiddenBar = wouldFloat && pipHidden;
  const settingsPopoverOpen = setShowStreamSettings ? showStreamSettings : localSettingsOpen;
  const toggleSettingsPopover = () => {
    if (setShowStreamSettings) setShowStreamSettings((prev) => !prev);
    else setLocalSettingsOpen((prev) => !prev);
  };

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

  const settlePip = React.useCallback(
    (
      rawX: number,
      rawY: number,
      edgeX: "left" | "right" | null = null,
      edgeY: "top" | "bottom" | null = null,
      magnet = false,
    ) => {
      const dlg = pipDialogRef.current;
      if (!dlg) return;
      const b = pipBounds();
      const x = Math.max(b.left, Math.min(b.right, rawX));
      const y = Math.max(b.top, Math.min(b.bottom, rawY));
      let nextEdgeX = edgeX;
      let nextEdgeY = edgeY;
      if (magnet) {
        const h: "left" | "right" = x - b.left <= b.right - x ? "left" : "right";
        const v: "top" | "bottom" = y - b.top <= b.bottom - y ? "top" : "bottom";
        nextEdgeX = Math.abs(x - b[h]) <= 34 ? h : null;
        nextEdgeY = Math.abs(y - b[v]) <= 34 ? v : null;
      }
      const endX = nextEdgeX ? b[nextEdgeX] : x;
      const endY = nextEdgeY ? b[nextEdgeY] : y;
      pipPosRef.current = { x: endX, y: endY, edgeX: nextEdgeX, edgeY: nextEdgeY };
      placePip(endX, endY);
    },
    [],
  );

  // HC-11: keep floating PiP clamped inside visualViewport on resize/scroll/orientation change
  useEffect(() => {
    if (!showFloating) return;
    const restore = () => {
      const dlg = pipDialogRef.current;
      const p = pipPosRef.current;
      if (!dlg?.open || !p || pipDragRef.current || dlg.hasAttribute("data-layout-resizing")) return;
      const b = pipBounds();
      placePip(
        p.edgeX ? b[p.edgeX] : Math.max(b.left, Math.min(b.right, p.x)),
        p.edgeY ? b[p.edgeY] : Math.max(b.top, Math.min(b.bottom, p.y)),
      );
    };
    restore();
    window.addEventListener("resize", restore, { passive: true });
    window.visualViewport?.addEventListener("resize", restore, { passive: true });
    window.visualViewport?.addEventListener("scroll", restore, { passive: true });
    return () => {
      window.removeEventListener("resize", restore);
      window.visualViewport?.removeEventListener("resize", restore);
      window.visualViewport?.removeEventListener("scroll", restore);
    };
  }, [showFloating]);

  const handlePipPointerUp = (e: React.PointerEvent<HTMLElement>) => {
    const drag = pipDragRef.current;
    const dlg = pipDialogRef.current;
    if (!drag || !dlg || e.pointerId !== drag.id) return;
    pipDragRef.current = null;
    delete dlg.dataset.pipDragging;
    if (e.currentTarget.hasPointerCapture(drag.id)) e.currentTarget.releasePointerCapture(drag.id);
    if (!drag.moved) return;
    settlePip(drag.leftNow, drag.topNow, null, null, true);
  };

  // HC-11: v14 keyboard movement (Arrow keys nudge 16px, Shift+Arrow snaps to edge, Home resets corner)
  const handlePipGripKeyDown = (e: React.KeyboardEvent<HTMLButtonElement>) => {
    const dlg = pipDialogRef.current;
    if (!dlg?.open) return;
    const moveMap: Record<string, [number, number, "left" | "right" | "top" | "bottom"]> = {
      ArrowLeft: [-16, 0, "left"],
      ArrowRight: [16, 0, "right"],
      ArrowUp: [0, -16, "top"],
      ArrowDown: [0, 16, "bottom"],
    };
    if (e.key === "Home") {
      e.preventDefault();
      pipPosRef.current = null;
      delete dlg.dataset.pipPlaced;
      dlg.style.removeProperty("--pip-x");
      dlg.style.removeProperty("--pip-y");
      return;
    }
    const move = moveMap[e.key];
    if (!move) return;
    e.preventDefault();
    const [dx, dy, edge] = move;
    const box = dlg.getBoundingClientRect();
    const curEdgeX = dx ? (e.shiftKey ? (edge as "left" | "right") : null) : (pipPosRef.current?.edgeX ?? null);
    const curEdgeY = dy ? (e.shiftKey ? (edge as "top" | "bottom") : null) : (pipPosRef.current?.edgeY ?? null);
    settlePip(box.left + dx, box.top + dy, curEdgeX, curEdgeY, false);
  };

  const formatClock = (s: number) => `${String(Math.floor(s / 60)).padStart(2, "0")}:${String(s % 60).padStart(2, "0")}`;
  const remoteVideoStreams = remoteStreams.filter((r) => r.stream.getVideoTracks().some((t) => t.readyState === "live"));
  const hasRemoteVideo = remoteVideoStreams.length > 0;
  const hasAnyVideo = camOn || screenOn || hasRemoteVideo;
  const showTelemetryHud = callStatus === "connected" && (telemetryOpen || hasAnyVideo);
  const anySpeaking = isVoiceRoom
    ? localSpeaking || voiceParticipants.some((p) => p.speaking)
    : localSpeaking || remoteSpeaking;

  const formatRate = (mbpsStr: string) => {
    const val = Number(mbpsStr);
    if (!Number.isFinite(val) || val <= 0) return "0 кбит/с";
    if (val < 1) return `${Math.round(val * 1000)} кбит/с`;
    return `${val.toFixed(1)} Мбит/с`;
  };

  const applyCallQualityChange = (patch: Partial<ClientSettings>) => {
    if (!clientSettings || !onUpdateClientSettings) return;
    const next: ClientSettings = { ...clientSettings, ...patch };
    onUpdateClientSettings(next);
    onApplyLiveCallSettings?.(next);
  };

  const audioInputDevices = callInputDevices.filter((d) => d.kind === "audioinput");
  const videoInputDevices = callInputDevices.filter((d) => d.kind === "videoinput");
  const audioOutputDevices = callInputDevices.filter((d) => d.kind === "audiooutput");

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
        : iceState === "disconnected"
          ? "Переподключение…"
          : iceState === "failed"
            ? "Нет связи (ICE)"
            : "Подключение…";

  const otherVoiceParticipants = isVoiceRoom
    ? voiceParticipants.filter((p) => !selfMember || p.user_id !== selfMember.user_id)
    : [];

  useEffect(() => {
    if (!isVoiceRoom) return;
    if (otherVoiceParticipants.length === 0) {
      if (selectedRecipientDeviceId) setSelectedRecipientDeviceId("");
      return;
    }
    if (!otherVoiceParticipants.some((p) => p.device_id === selectedRecipientDeviceId)) {
      setSelectedRecipientDeviceId(otherVoiceParticipants[0].device_id);
    }
  }, [isVoiceRoom, otherVoiceParticipants, selectedRecipientDeviceId]);

  const anyAudioBlocked =
    !deafened &&
    remoteStreams.length > 0 &&
    Object.values(playbackByStream).some((st) => st === "blocked");

  const remotePeersPresent = isVoiceRoom ? otherVoiceParticipants.length > 0 : callStatus === "connected";
  const audioDiagnosticNotice: { kind: "blocked" | "warn" | "info"; text: string } | null = (() => {
    if (callStatus !== "connected") return null;
    if (anyAudioBlocked) {
      return {
        kind: "blocked",
        text: "Браузер заблокировал воспроизведение звука собеседников.",
      };
    }
    if (deafened) {
      return { kind: "info", text: "Звук отключён вами (режим «Без звука»)." };
    }
    if (audioDiagnostics && audioDiagnostics.e2eeDecryptFailures > 0) {
      return {
        kind: "warn",
        text: `Ошибки расшифровки Media E2EE (${audioDiagnostics.e2eeDecryptFailures}) — ожидание синхронизации ключа.`,
      };
    }
    if (iceState === "disconnected" || iceState === "failed") {
      return {
        kind: "warn",
        text:
          iceState === "failed"
            ? "Сетевое соединение ICE не установлено — звук недоступен."
            : "Связь временно прервана — переподключение ICE…",
      };
    }
    if (
      remotePeersPresent &&
      elapsedSec >= 4 &&
      audioDiagnostics &&
      audioDiagnostics.inboundAudioPackets === 0 &&
      (iceState === "connected" || iceState === "completed")
    ) {
      return {
        kind: "warn",
        text: "Нет входящих аудиопакетов от собеседника (возможно, микрофон отключён или заблокирован RTP).",
      };
    }
    return null;
  })();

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
            id="call-stats-toggle"
            aria-label="Служебная статистика звонка"
            aria-pressed={showTelemetryHud}
            title={showTelemetryHud ? "Скрыть статистику" : "Показать статистику (пинг, потери, битрейт, FPS)"}
            onClick={() => setTelemetryOpen((prev) => !prev)}
            style={showTelemetryHud ? { background: "rgba(255,255,255,0.14)", color: "var(--ink)" } : undefined}
          >
            <TIcon id="activity" />
          </button>
          {showFloating && onHidePip && (
            <button
              type="button"
              className="x call-dock-toggle"
              id="call-pip-hide"
              aria-label="Скрыть PIP в верхнюю панель"
              title="Скрыть PIP в верхнюю панель"
              onClick={onHidePip}
            >
              <TIcon id="minus" />
            </button>
          )}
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
            title="Перетащить окно. Стрелки перемещают, Shift + стрелка прикрепляет к краю, Home сбрасывает"
            onKeyDown={handlePipGripKeyDown}
          >
            <TIcon id="call-pip-grip-icon" />
          </button>
        </div>
      </header>

      <div className="modal-body call-layout">
        {pendingFileP2PConnect && (
          <div
            data-testid="p2p-connect-consent"
            role="alertdialog"
            aria-label="Запрос прямого P2P-соединения для передачи файла"
            style={{
              display: "flex",
              alignItems: "center",
              justifyContent: "space-between",
              gap: "10px",
              flexWrap: "wrap",
              padding: "9px 12px",
              marginBottom: "8px",
              borderRadius: "10px",
              background: "rgba(96, 165, 250, 0.14)",
              border: "1px solid rgba(96, 165, 250, 0.38)",
              fontSize: "12.5px",
            }}
          >
            <span style={{ flex: "1 1 200px", minWidth: 0 }}>
              <strong>
                {memberDisplayName(members.find((m) => m.user_id === pendingFileP2PConnect.fromUserId))}
              </strong>{" "}
              запрашивает прямое P2P-соединение для передачи файла (раскроет ваш IP-адрес этому участнику).
            </span>
            <div style={{ display: "flex", gap: "6px", flexShrink: 0 }}>
              <button
                type="button"
                id="p2p-connect-accept"
                className="primary"
                style={{ padding: "5px 10px", fontSize: "12px" }}
                onClick={onAcceptFileP2PConnect}
              >
                Принять P2P
              </button>
              <button
                type="button"
                id="p2p-connect-reject"
                className="secondary"
                style={{ padding: "5px 10px", fontSize: "12px" }}
                onClick={onRejectFileP2PConnect}
              >
                Отклонить
              </button>
            </div>
          </div>
        )}
        <div
          className="call-media"
          id="call-media"
          data-video={String(hasAnyVideo)}
          data-screen={String(screenOn || hasRemoteVideo)}
          data-group={String(isVoiceRoom)}
        >
          {/* Direct 1-on-1 P2P tiles (supports multiple simultaneous remote video streams + speaking rings) */}
          {!isVoiceRoom && remoteVideoStreams.length > 0 &&
            remoteVideoStreams.map((rs, idx) => (
              <div
                key={`p2p-vid-${rs.id}`}
                className={`call-tile${idx === 0 ? " call-screen-tile" : ""}${remoteSpeaking ? " is-speaking" : ""}`}
                id={idx === 0 ? "call-person-tile" : undefined}
              >
                <div className="call-video-frame">
                  <StreamVideo stream={rs.stream} onClick={() => onFullscreenStream(rs.stream)} />
                </div>
                <strong className="call-label" id={idx === 0 ? "demo-call-person" : undefined}>
                  {memberDisplayName(peerMember, "Собеседник")}
                  {remoteVideoStreams.length > 1 ? ` · Поток ${idx + 1}` : ""}
                  {remoteSpeaking ? " · говорит" : ""}
                </strong>
              </div>
            ))}
          {!isVoiceRoom && remoteVideoStreams.length === 0 && (
            <div className={`call-tile${remoteSpeaking ? " is-speaking" : ""}`} id="call-person-tile">
              <div className="call-portrait" id="demo-call-avatar">
                <TemplateAvatar member={peerMember} className="dm-avatar" speaking={remoteSpeaking} />
              </div>
              <strong className="call-label" id="demo-call-person">
                {memberDisplayName(peerMember, "Собеседник")}
              </strong>
              <small id="call-peer-caption">
                {remoteSpeaking
                  ? "Говорит…"
                  : callTopology === "sfu"
                    ? "SFU"
                    : "Прямое P2P соединение"}
              </small>
              <div
                id="call-p2p-self-indicator"
                className={`call-self-chip${localSpeaking ? " is-speaking" : ""}`}
                data-speaking={String(localSpeaking)}
              >
                <TemplateAvatar member={selfMember} className="voice-avatar" speaking={localSpeaking} />
                <span>
                  {!micOn ? "Вы · микр. выкл" : localSpeaking ? "Вы · говорите" : "Вы · микрофон вкл"}
                </span>
              </div>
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
                const participantSpeaking = isSelf ? localSpeaking || p.speaking : p.speaking;
                return (
                  <div
                    key={p.device_id}
                    className={`call-group-member${matchingVideo ? " has-video" : ""}`}
                    style={
                      participantSpeaking
                        ? { boxShadow: "inset 0 0 0 1.5px #4cc38a" }
                        : undefined
                    }
                  >
                    {matchingVideo ? (
                      <div className="call-group-video">
                        <StreamVideo
                          stream={matchingVideo.stream}
                          onClick={() => onFullscreenStream(matchingVideo.stream)}
                        />
                      </div>
                    ) : (
                      <TemplateAvatar member={mem} className="voice-avatar" speaking={participantSpeaking} />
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
                <div
                  className="call-group-member"
                  style={localSpeaking ? { boxShadow: "inset 0 0 0 1.5px #4cc38a" } : undefined}
                >
                  <TemplateAvatar member={selfMember} className="voice-avatar" speaking={localSpeaking} />
                  <span>{memberDisplayName(selfMember, "Вы")} (Вы)</span>
                </div>
              )}
            </div>
          )}

          {/* Local Camera Tile (kept visible alongside remote video / screenshare) */}
          {camOn && localStream && localStream.getVideoTracks().length > 0 && (
            <div className={`call-tile${localSpeaking ? " is-speaking" : ""}`} id="call-local">
              <div className="call-video-frame">
                <StreamVideo stream={localStream} muted mirror onClick={() => onFullscreenStream(localStream)} />
              </div>
              <strong className="call-label">{localSpeaking ? "Вы · говорите" : "Вы"}</strong>
            </div>
          )}

          {/* Screen Share Tile */}
          {screenOn && screenStream && (
            <div className="call-tile call-screen-tile" id="call-screen">
              <div className="call-video-frame">
                <StreamVideo stream={screenStream} muted onClick={() => onFullscreenStream(screenStream)} />
              </div>
              <strong className="call-label">Ваш экран</strong>
              <small>Нажмите для полноэкранного режима</small>
            </div>
          )}
        </div>

        {/* Live Telemetry HUD (visible to both broadcasters and viewers in inline & floating modes) */}
        {showTelemetryHud && (
          <div className="call-telemetry-hud" id="call-telemetry-hud" data-testid="call-telemetry-hud">
            <span className="call-telemetry-item">
              Пинг: <strong>{streamStats.rttMs !== null ? `${streamStats.rttMs} мс` : "—"}</strong>
            </span>
            <span className="call-telemetry-item">
              Потери: <strong>{packetLossPct}%</strong>
            </span>
            <span className="call-telemetry-item">
              Битрейт:{" "}
              <strong>
                ↑{formatRate(streamStats.outBitrateMbps)} / ↓{formatRate(streamStats.inBitrateMbps)}
              </strong>
            </span>
            {(streamStats.outFps > 0 || streamStats.inFps > 0 || hasAnyVideo) && (
              <span className="call-telemetry-item">
                FPS: <strong>↑{streamStats.outFps} / ↓{streamStats.inFps}</strong>
              </span>
            )}
            {(streamStats.outRes || streamStats.inRes) && (
              <span className="call-telemetry-item">
                Разрешение:{" "}
                <strong>
                  {streamStats.outRes ? `↑${streamStats.outRes}` : ""}
                  {streamStats.outRes && streamStats.inRes ? " · " : ""}
                  {streamStats.inRes ? `↓${streamStats.inRes}` : ""}
                </strong>
              </span>
            )}
            {(streamStats.outCodec || streamStats.inCodec) && (
              <span className="call-telemetry-item">
                Кодек:{" "}
                <strong>
                  {streamStats.outCodec && streamStats.inCodec && streamStats.outCodec !== streamStats.inCodec
                    ? `${streamStats.outCodec}/${streamStats.inCodec}`
                    : streamStats.outCodec || streamStats.inCodec}
                </strong>
              </span>
            )}
            {isVoiceRoom && audioDiagnostics?.sfuSelectedPair && (
              <span className="call-telemetry-item" data-testid="telemetry-sfu-pair">
                SFU:{" "}
                <strong>
                  {audioDiagnostics.sfuSelectedPair}
                  {audioDiagnostics.sfuDirectMux ? " · Mux" : ""}
                </strong>
              </span>
            )}
            {mediaE2eeActive && audioDiagnostics && (
              <span className="call-telemetry-item" data-testid="telemetry-e2ee-counts">
                E2EE:{" "}
                <strong>
                  ↑{audioDiagnostics.e2eeEncodeOK ?? 0} / ↓{audioDiagnostics.e2eeDecodeOK ?? 0}
                </strong>
              </span>
            )}
          </div>
        )}

        {/* Inline In-Call Settings Popover (devices, quality, per-stream volume) */}
        {settingsPopoverOpen && (
          <div className="call-settings-popover" id="call-settings-popover" data-testid="call-settings-popover">
            <div className="call-settings-popover-head">
              <span>Настройки звонка</span>
              <div style={{ display: "flex", gap: "6px" }}>
                <button
                  type="button"
                  className="call-hidden-btn"
                  onClick={() => {
                    toggleSettingsPopover();
                    onOpenStreamSettings();
                  }}
                >
                  Все настройки…
                </button>
                <button
                  type="button"
                  className="call-hidden-btn"
                  aria-label="Скрыть настройки звонка"
                  onClick={toggleSettingsPopover}
                >
                  ×
                </button>
              </div>
            </div>
            {callDeviceError && <div style={{ color: "#f69da1", fontSize: "11px" }}>{callDeviceError}</div>}
            <div className="call-settings-grid">
              <div className="call-settings-field">
                <label htmlFor="call-set-mic">Микрофон</label>
                <select
                  id="call-set-mic"
                  value={clientSettings?.audioInputId || ""}
                  onChange={(e) => {
                    const id = e.target.value;
                    if (onChangeCallInputDevice) onChangeCallInputDevice("audioinput", id);
                    else applyCallQualityChange({ audioInputId: id });
                  }}
                >
                  <option value="">По умолчанию</option>
                  {audioInputDevices.map((d, idx) => (
                    <option key={d.deviceId || idx} value={d.deviceId}>
                      {d.label || `Микрофон ${idx + 1}`}
                    </option>
                  ))}
                </select>
              </div>
              <div className="call-settings-field">
                <label htmlFor="call-set-cam">Камера</label>
                <select
                  id="call-set-cam"
                  value={clientSettings?.videoInputId || ""}
                  onChange={(e) => {
                    const id = e.target.value;
                    if (onChangeCallInputDevice) onChangeCallInputDevice("videoinput", id);
                    else applyCallQualityChange({ videoInputId: id });
                  }}
                >
                  <option value="">По умолчанию</option>
                  {videoInputDevices.map((d, idx) => (
                    <option key={d.deviceId || idx} value={d.deviceId}>
                      {d.label || `Камера ${idx + 1}`}
                    </option>
                  ))}
                </select>
              </div>
              {audioOutputDevices.length > 0 && (
                <div className="call-settings-field">
                  <label htmlFor="call-set-out">Вывод звука</label>
                  <select
                    id="call-set-out"
                    value={clientSettings?.audioOutputId || ""}
                    onChange={(e) => applyCallQualityChange({ audioOutputId: e.target.value })}
                  >
                    <option value="">По умолчанию</option>
                    {audioOutputDevices.map((d, idx) => (
                      <option key={d.deviceId || idx} value={d.deviceId}>
                        {d.label || `Динамик ${idx + 1}`}
                      </option>
                    ))}
                  </select>
                </div>
              )}
              {clientSettings && (
                <>
                  <div className="call-settings-field">
                    <label htmlFor="call-set-scr-res">Экран: разрешение</label>
                    <select
                      id="call-set-scr-res"
                      value={clientSettings.screenResolution}
                      onChange={(e) =>
                        applyCallQualityChange({
                          screenResolution: e.target.value as ClientSettings["screenResolution"],
                        })
                      }
                    >
                      <option value="720p">720p</option>
                      <option value="1080p">1080p</option>
                      <option value="1440p">1440p</option>
                      <option value="4k">4K</option>
                    </select>
                  </div>
                  <div className="call-settings-field">
                    <label htmlFor="call-set-scr-fps">Экран: FPS</label>
                    <select
                      id="call-set-scr-fps"
                      value={clientSettings.screenFps}
                      onChange={(e) =>
                        applyCallQualityChange({
                          screenFps: e.target.value as ClientSettings["screenFps"],
                        })
                      }
                    >
                      <option value="15">15 fps</option>
                      <option value="30">30 fps</option>
                      <option value="60">60 fps</option>
                      <option value="120">120 fps</option>
                    </select>
                  </div>
                  <div className="call-settings-field">
                    <label htmlFor="call-set-scr-br">Битрейт видео</label>
                    <select
                      id="call-set-scr-br"
                      value={clientSettings.screenBitrateKbps}
                      onChange={(e) =>
                        applyCallQualityChange({
                          screenBitrateKbps: e.target.value as ClientSettings["screenBitrateKbps"],
                        })
                      }
                    >
                      <option value="2500">2.5 Мбит/с</option>
                      <option value="6000">6 Мбит/с</option>
                      <option value="15000">15 Мбит/с</option>
                      <option value="30000">30 Мбит/с</option>
                    </select>
                  </div>
                  <div className="call-settings-field">
                    <label htmlFor="call-set-cam-res">Камера: разрешение</label>
                    <select
                      id="call-set-cam-res"
                      value={clientSettings.cameraResolution}
                      onChange={(e) =>
                        applyCallQualityChange({
                          cameraResolution: e.target.value as ClientSettings["cameraResolution"],
                        })
                      }
                    >
                      <option value="480p">480p</option>
                      <option value="720p">720p</option>
                      <option value="1080p">1080p</option>
                      <option value="1440p">1440p</option>
                    </select>
                  </div>
                  <div className="call-settings-field">
                    <label htmlFor="call-set-audio-br">Битрейт аудио</label>
                    <select
                      id="call-set-audio-br"
                      value={clientSettings.audioBitrateKbps}
                      onChange={(e) =>
                        applyCallQualityChange({
                          audioBitrateKbps: e.target.value as ClientSettings["audioBitrateKbps"],
                        })
                      }
                    >
                      <option value="32">32 кбит/с</option>
                      <option value="64">64 кбит/с</option>
                      <option value="128">128 кбит/с</option>
                      <option value="256">256 кбит/с</option>
                    </select>
                  </div>
                </>
              )}
            </div>
            {remoteStreams.length > 0 && setStreamAudioPrefs && (
              <div style={{ display: "grid", gap: "5px", borderTop: "1px solid rgba(255,255,255,0.08)", paddingTop: "7px" }}>
                <span style={{ fontSize: "11px", color: "var(--sub)" }}>Громкость собеседников</span>
                {remoteStreams.map((rs, idx) => {
                  const meta = remoteStreamMeta[rs.id];
                  const m = meta?.userId ? members.find((mem) => mem.user_id === meta.userId) : peerMember;
                  const label = memberDisplayName(m, `Поток ${idx + 1}`);
                  const pref = streamAudioPrefs[rs.id] || { volume: 1, muted: false };
                  return (
                    <div key={`vol-${rs.id}`} className="call-volume-row">
                      <span style={{ minWidth: "78px", overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }}>
                        {label}
                      </span>
                      <input
                        type="range"
                        min={0}
                        max={100}
                        value={Math.round((pref.muted ? 0 : pref.volume) * 100)}
                        onChange={(e) => {
                          const v = Number(e.target.value) / 100;
                          setStreamAudioPrefs((prev) => ({
                            ...prev,
                            [rs.id]: { volume: v, muted: v === 0 },
                          }));
                        }}
                      />
                      <span style={{ width: "32px", textAlign: "right" }}>
                        {Math.round((pref.muted ? 0 : pref.volume) * 100)}%
                      </span>
                    </div>
                  );
                })}
              </div>
            )}
          </div>
        )}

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

          {moduleCallActions.map((action) => (
            <button
              key={`${action.moduleId}:${action.id}`}
              type="button"
              className="call-action"
              aria-label={action.title}
              title={action.title}
              onClick={action.onRun}
            >
              <span className="call-key">
                <TIcon id={action.icon} />
              </span>
              <span>{action.label}</span>
            </button>
          ))}

          <button
            type="button"
            className="call-action"
            id="call-settings-toggle"
            aria-label="Параметры звонка"
            aria-pressed={settingsPopoverOpen}
            title="Устройства и качество звонка"
            onClick={toggleSettingsPopover}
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
        {audioDiagnosticNotice && (
          <div
            id="call-audio-diagnostic"
            role="status"
            aria-live="polite"
            style={{
              display: "flex",
              alignItems: "center",
              justifyContent: "space-between",
              gap: "8px",
              padding: "6px 10px",
              borderRadius: "8px",
              fontSize: "12px",
              background:
                audioDiagnosticNotice.kind === "blocked" || audioDiagnosticNotice.kind === "warn"
                  ? "rgba(220, 120, 60, 0.16)"
                  : "rgba(255, 255, 255, 0.06)",
              border:
                audioDiagnosticNotice.kind === "blocked" || audioDiagnosticNotice.kind === "warn"
                  ? "1px solid rgba(235, 160, 95, 0.35)"
                  : "1px solid rgba(255, 255, 255, 0.08)",
              color: "#f0f0f0",
            }}
          >
            <span>{audioDiagnosticNotice.text}</span>
            {audioDiagnosticNotice.kind === "blocked" && (
              <button
                type="button"
                id="call-unlock-audio"
                className="primary"
                style={{ flexShrink: 0, padding: "4px 10px", fontSize: "12px" }}
                onClick={handleUnlockAudio}
              >
                Включить звук
              </button>
            )}
          </div>
        )}
      </div>

      <footer className="modal-foot">
        <p>
          {mediaE2eeActive
            ? "Media E2EE v4 активно"
            : "DTLS-SRTP шифрование"}
          {audioDiagnostics && audioDiagnostics.inboundAudioPackets > 0
            ? ` · RTP ↑${audioDiagnostics.outboundAudioPackets}/↓${audioDiagnostics.inboundAudioPackets}`
            : ""}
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

      {/* Incoming Direct P2P Call notification (rings WITHOUT dropping an active voice room or P2P call!) */}
      {incomingCall && (
        <div
          className="studio-window studio-compact"
          data-theme="graphite"
          style={{
            position: "fixed",
            right: "18px",
            bottom: "18px",
            zIndex: 90,
            width: "min(410px, calc(100vw - 24px))",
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
                  <h3>{incomingCall.replacesActiveCall ? "Второй входящий P2P-звонок" : "Входящий P2P-звонок"}</h3>
                  <p>
                    {memberDisplayName(
                      members.find((m) => m.user_id === incomingCall.fromUserId),
                      "Участник",
                    )}
                    {isVoiceRoom
                      ? " · вы сейчас в голосовой комнате"
                      : incomingCall.replacesActiveCall
                        ? " · вы уже в звонке"
                        : ""}
                  </p>
                </div>
              </div>
            </header>
            <div className="modal-body" style={{ fontSize: "12px", color: "var(--sub)", display: "grid", gap: "6px" }}>
              {incomingCall.requiresE2EEEnable && (
                <div style={{ color: "var(--ink)" }}>
                  Собеседник звонит с дополнительным Media E2EE v4. Вы можете принять звонок — шифрование включится автоматически.
                </div>
              )}
              <div>
                {isVoiceRoom
                  ? "Принятие переведёт вас из текущей голосовой комнаты в прямой P2P-звонок. Отклонение не прервёт комнату."
                  : incomingCall.replacesActiveCall
                    ? "Принятие завершит текущий звонок и переключит вас на новый. Отклонение сохранит текущий звонок."
                    : incomingCall.mediaE2EE
                      ? "Защищено Media E2EE v4 + DTLS-SRTP."
                      : "Прямое зашифрованное P2P соединение."}
              </div>
            </div>
            <footer className="modal-foot">
              <p>{incomingCall.video ? "Видеовызов" : "Аудиовызов"}</p>
              <div className="actions">
                <button type="button" className="secondary" onClick={onRejectIncoming}>
                  Отклонить
                </button>
                <button
                  type="button"
                  className="primary"
                  onClick={() => onAcceptIncoming(false, Boolean(incomingCall.requiresE2EEEnable))}
                >
                  {incomingCall.requiresE2EEEnable ? "Принять (включить E2EE)" : "Ответить"}
                </button>
                {incomingCall.video && (
                  <button
                    type="button"
                    className="primary"
                    onClick={() => onAcceptIncoming(true, Boolean(incomingCall.requiresE2EEEnable))}
                  >
                    {incomingCall.requiresE2EEEnable ? "С видео (E2EE)" : "С видео"}
                  </button>
                )}
              </div>
            </footer>
          </section>
        </div>
      )}

      {/* Unexpected P2P disconnect recovery banner with one-click reconnect */}
      {!isActive && !incomingCall && disconnectedCallPeer && onReconnectCall && (
        <div
          className="studio-window studio-compact"
          data-theme="graphite"
          data-testid="p2p-reconnect-banner"
          style={{
            position: "fixed",
            right: "18px",
            bottom: "18px",
            zIndex: 88,
            width: "min(390px, calc(100vw - 24px))",
            maxWidth: "calc(100vw - 24px)",
          }}
        >
          <section className="modal" style={{ width: "100%", maxWidth: "100%", minWidth: 0 }}>
            <header className="modal-head">
              <div className="modal-heading">
                <span className="item-icon">
                  <TIcon id="phone" />
                </span>
                <div>
                  <h3>Звонок прервался</h3>
                  <p>
                    {memberDisplayName(
                      members.find((m) => m.user_id === disconnectedCallPeer.userId),
                      "Собеседник",
                    )}
                  </p>
                </div>
              </div>
            </header>
            <div className="modal-body" style={{ fontSize: "12px", color: "var(--sub)" }}>
              Сетевое соединение P2P потеряно. Вы можете переподключиться в один клик.
            </div>
            <footer className="modal-foot">
              <p>{disconnectedCallPeer.mediaE2EE ? "Media E2EE v4" : "P2P звонок"}</p>
              <div className="actions">
                {onDismissReconnect && (
                  <button type="button" className="secondary" onClick={onDismissReconnect}>
                    Скрыть
                  </button>
                )}
                <button type="button" className="primary" onClick={onReconnectCall}>
                  Переподключиться
                </button>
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
            {isVoiceRoom ? (
              <div style={{ marginBottom: "8px" }}>
                <label className="field" style={{ gap: "4px" }}>
                  <span>Получатель (прямой P2P одному участнику)</span>
                  {otherVoiceParticipants.length === 0 ? (
                    <p className="empty" style={{ margin: "2px 0 0" }}>
                      В голосовой комнате пока нет других участников для отправки файла.
                    </p>
                  ) : (
                    <select
                      id="transfer-recipient"
                      className="control-select"
                      aria-label="Получатель P2P файла"
                      value={selectedRecipientDeviceId}
                      onChange={(e) => setSelectedRecipientDeviceId(e.target.value)}
                    >
                      {otherVoiceParticipants.map((p) => {
                        const mem = members.find((m) => m.user_id === p.user_id);
                        return (
                          <option key={p.device_id} value={p.device_id}>
                            {memberDisplayName(mem, p.user_id.slice(0, 8))}
                          </option>
                        );
                      })}
                    </select>
                  )}
                </label>
              </div>
            ) : (
              <p style={{ margin: "0 0 8px", fontSize: "12px", color: "var(--sub)" }}>
                Получатель: <strong>{memberDisplayName(peerMember, "Собеседник")}</strong>
              </p>
            )}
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
                <p className="empty">Выберите файлы для прямой отправки выбранному участнику.</p>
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
            {p2pStatus && !p2pSendProgress && !p2pRecvProgress && (
              <p id="transfer-status" role="status" style={{ fontSize: "12px", color: "var(--sub)", margin: "6px 0 0" }}>
                {p2pStatus}
              </p>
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
                disabled={
                  sendingGroupFiles ||
                  selectedFiles.length === 0 ||
                  (isVoiceRoom && !otherVoiceParticipants.some((p) => p.device_id === selectedRecipientDeviceId))
                }
                onClick={async () => {
                  const filesToSend = [...selectedFiles];
                  setSelectedFiles([]);
                  if (isVoiceRoom) {
                    const target = otherVoiceParticipants.find((p) => p.device_id === selectedRecipientDeviceId);
                    if (!target || !onSendGroupP2PFile) return;
                    setSendingGroupFiles(true);
                    try {
                      for (const f of filesToSend) {
                        await onSendGroupP2PFile(target.user_id, target.device_id, f);
                      }
                    } finally {
                      setSendingGroupFiles(false);
                    }
                  } else {
                    for (const f of filesToSend) onSendP2PFile(f);
                  }
                }}
              >
                {sendingGroupFiles ? "Подключение…" : "Отправить"}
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
              streamId={rs.id}
              stream={rs.stream}
              muted={deafened || Boolean(pref?.muted)}
              volume={pref?.volume ?? 1}
              audioOutputId={audioOutputId}
              registerElement={registerAudioElement}
              onPlaybackState={handleAudioPlaybackState}
            />
          );
        })}

      {/* Compact persistent top status bar when active call PiP is hidden */}
      {showHiddenBar && (
        <div className="call-hidden-bar" id="call-hidden-bar" data-testid="call-hidden-bar" role="region" aria-label="Активный звонок (свёрнут)">
          <button
            type="button"
            className="call-hidden-bar-main"
            id="call-hidden-bar-jump"
            title="Перейти в чат звонка"
            onClick={onReturnFromHiddenBar || onReturnToChat}
          >
            <span className={`call-hidden-dot${anySpeaking ? " is-speaking" : ""}`} />
            <span className="call-hidden-title">
              {isVoiceRoom ? voiceChannel?.name || "Голосовой канал" : memberDisplayName(peerMember, callTitle)}
            </span>
            <span className="call-hidden-meta">
              {callStatus === "connected" ? formatClock(elapsedSec) : stageLabel}
              {mediaE2eeActive ? " · E2EE v4" : ""}
              {streamStats.rttMs !== null ? ` · ${streamStats.rttMs} мс` : ""}
            </span>
          </button>
          <div className="call-hidden-actions">
            <button
              type="button"
              className={`call-hidden-btn${!micOn ? " is-muted" : ""}`}
              aria-label={micOn ? "Выключить микрофон" : "Включить микрофон"}
              onClick={onToggleMic}
            >
              {micOn ? "Микр." : "Выкл."}
            </button>
            {onShowPip && (
              <button
                type="button"
                className="call-hidden-btn"
                id="call-hidden-bar-expand"
                aria-label="Показать окно PIP"
                title="Показать окно PIP"
                onClick={onShowPip}
              >
                PIP
              </button>
            )}
            <button
              type="button"
              className="call-hidden-btn is-danger"
              aria-label={isVoiceRoom ? "Выйти из канала" : "Завершить звонок"}
              onClick={onFinish}
            >
              {isVoiceRoom ? "Выйти" : "Завершить"}
            </button>
          </div>
        </div>
      )}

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

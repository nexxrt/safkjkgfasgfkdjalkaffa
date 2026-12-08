"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import {
  b64uDecode,
  b64uEncode,
  decryptSignal,
  deriveSubkey,
  encryptMessage,
  encryptSignal,
  randomBytes,
  safeUUID,
  sealRoomKey,
  unsealRoomKey,
} from "@/lib/crypto";
import { getAndroidBridge, showBrowserNotification, soundManager } from "@/lib/sound";
import { logger } from "@/lib/logger";
import {
  MAX_SCREEN_BITRATE_KBPS,
  buildVideoCaptureConstraints,
  getAudioMaxBitrateBps,
  getCameraMaxBitrate,
  getScreenMaxBitrateBps,
  getVideoCaptureFallbackProfiles,
  normalizeVideoFrameRate,
  setSdpMaxBitrate,
} from "@/lib/media-quality";
import { attemptIceRestart } from "@/lib/ice-restart";
import { getCallConnectionInfo } from "@/lib/call-diagnostics";
import { MediaTrackReplacementError, replaceMediaTrackAcrossPeerConnections } from "@/lib/media-track-replacement";
import {
  MEDIA_E2EE_PROTOCOL_VERSION,
  describeMediaE2EERejection,
  evaluateIncomingMediaE2EE,
  getMediaE2EEVideoCodecPreferences,
  mediaE2EEAgreementMatches,
  supportsWebRTCEncodedTransform,
} from "@/lib/call-media-capabilities";
import {
  attachAudioWorkletNoiseSuppression,
  type NoiseSuppressionPipeline,
} from "@/lib/audio-noise-suppression";
import {
  PTT_RELEASE_DELAY_MS,
  isEditableEventTarget,
  matchesPttKey,
  normalizePttKeyCode,
} from "@/lib/push-to-talk";
import {
  IncomingFileP2PRateLimiter,
  appendBoundedIceCandidate,
  trackBoundedRemoteSeq,
  validateIncomingFileP2POffer,
  type IncomingFileP2PConsent,
} from "@/lib/p2p-signal-guard";
import {
  buildSfuRoomId,
  selectCallTopology,
  shouldArmMediaE2EEWatchdog,
  shouldFailClosedMediaE2EEWatchdog,
  type CallTopology,
} from "@/lib/sfu-client";
import { sendWsEvent } from "@/lib/ws-send";
import { formatDuration, type SessionData, type VoiceParticipant, type VoiceRoomsMap } from "@/lib/app-types";
import type { Member } from "@/lib/chat-types";
import type { ClientSettings } from "@/components/SettingsModal";

export interface IncomingCallState {
  callId: string;
  fromUserId: string;
  fromDeviceId: string;
  sdp: string;
  sdpType: RTCSdpType;
  video: boolean;
  mediaE2EE: boolean;
  mediaE2EEVersion: number;
  mediaKeyEpoch?: number;
  requiresE2EEEnable?: boolean;
  replacesActiveCall?: boolean;
}

export interface DisconnectedCallPeer {
  userId: string;
  video: boolean;
  mediaE2EE: boolean;
  reason: string;
}

export interface StreamStatsState {
  outFps: number;
  inFps: number;
  rttMs: number | null;
  outRes: string;
  inRes: string;
  outBitrateMbps: string;
  inBitrateMbps: string;
  outCodec: string;
  inCodec: string;
  encoder: string;
}

export interface CallAudioDiagnostics {
  localAudioTrack: "none" | "muted" | "live";
  outboundAudioPackets: number;
  inboundAudioPackets: number;
  inboundAudioBytes: number;
  remoteAudioLevel: number;
  remoteTrackCount: number;
  e2eeDecryptFailures: number;
  e2eeEncodeOK?: number;
  e2eeDecodeOK?: number;
  e2eeRingSize?: number;
  e2eeLastError?: string;
  sfuIceState?: string;
  sfuSelectedPair?: string;
  sfuDirectMux?: boolean;
  sfuRxPackets?: number;
  sfuForwardedPackets?: number;
}

export const EMPTY_AUDIO_DIAGNOSTICS: CallAudioDiagnostics = {
  localAudioTrack: "none",
  outboundAudioPackets: 0,
  inboundAudioPackets: 0,
  inboundAudioBytes: 0,
  remoteAudioLevel: 0,
  remoteTrackCount: 0,
  e2eeDecryptFailures: 0,
};

export interface UseCallManagerParams {
  sessionRef: React.MutableRefObject<SessionData | null>;
  wsRef: React.MutableRefObject<WebSocket | null>;
  currentRoomKey: { epoch: number; key: Uint8Array } | null;
  clientSettingsRef: React.MutableRefObject<ClientSettings>;
  setClientSettings: React.Dispatch<React.SetStateAction<ClientSettings>>;
  setCallError: React.Dispatch<React.SetStateAction<string | null>>;
  apiFetch: (path: string, opts?: RequestInit, tok?: string) => Promise<Record<string, unknown>>;
  fileDcRef: React.MutableRefObject<RTCDataChannel | null>;
  setupFileDataChannel: (dc: RTCDataChannel) => void;
  resetP2POnCallCleanup: () => void;
  membersRef?: React.MutableRefObject<Member[]>;
  myPresenceStatusRef?: React.MutableRefObject<"online" | "idle" | "dnd">;
}

/**
 * Orchestrates WebRTC peer connections, multi-user Go-SFU voice channels, direct P2P calls,
 * media E2EE v4 transforms with dynamic key rotation, screen share, device switching, and call stats.
 */
export function useCallManager({
  sessionRef,
  wsRef,
  currentRoomKey,
  clientSettingsRef,
  setClientSettings,
  setCallError,
  apiFetch,
  fileDcRef,
  setupFileDataChannel,
  resetP2POnCallCleanup,
  membersRef,
  myPresenceStatusRef,
}: UseCallManagerParams) {
  const [callStatus, setCallStatus] = useState<"idle" | "calling" | "ringing" | "connected">("idle");
  const [callConnectedAt, setCallConnectedAt] = useState<number | null>(null);
  const [iceState, setIceState] = useState<string>("new");
  const [showStreamSettings, setShowStreamSettings] = useState(false);
  const [callInputDevices, setCallInputDevices] = useState<MediaDeviceInfo[]>([]);
  const [callDeviceError, setCallDeviceError] = useState<string | null>(null);
  const [streamAudioPrefs, setStreamAudioPrefs] = useState<Record<string, { volume: number; muted: boolean }>>(() => {
    if (typeof window === "undefined") return {};
    try {
      const raw = localStorage.getItem("hc_stream_audio_prefs");
      if (raw) return JSON.parse(raw);
    } catch {}
    return {};
  });
  useEffect(() => {
    try {
      localStorage.setItem("hc_stream_audio_prefs", JSON.stringify(streamAudioPrefs));
    } catch {}
  }, [streamAudioPrefs]);

  const [streamStats, setStreamStats] = useState<StreamStatsState>({
    outFps: 0,
    inFps: 0,
    rttMs: null,
    outRes: "",
    inRes: "",
    outBitrateMbps: "0",
    inBitrateMbps: "0",
    outCodec: "",
    inCodec: "",
    encoder: "",
  });
  const [packetLossPct, setPacketLossPct] = useState<number>(0);
  const [audioDiagnostics, setAudioDiagnostics] = useState<CallAudioDiagnostics>(EMPTY_AUDIO_DIAGNOSTICS);
  const [floatingCall, setFloatingCall] = useState(false);
  const [floatingPos, setFloatingPos] = useState<{ x: number; y: number }>({ x: 24, y: 24 });
  const [mediaE2eeActive, setMediaE2eeActive] = useState(false);
  const [incomingCall, setIncomingCall] = useState<IncomingCallState | null>(null);
  const [disconnectedCallPeer, setDisconnectedCallPeer] = useState<DisconnectedCallPeer | null>(null);
  const [micOn, setMicOnState] = useState(true);
  const [camOn, setCamOnState] = useState(false);
  const [screenOn, setScreenOn] = useState(false);
  const [localStream, setLocalStream] = useState<MediaStream | null>(null);
  const [screenStream, setScreenStream] = useState<MediaStream | null>(null);
  const [remoteStreams, setRemoteStreams] = useState<{ id: string; stream: MediaStream }[]>([]);
  const [fullscreenStream, setFullscreenStream] = useState<MediaStream | null>(null);

  const pcRef = useRef<RTCPeerConnection | null>(null);
  const callInputSwitchRef = useRef<Record<"audioinput" | "videoinput", boolean>>({
    audioinput: false,
    videoinput: false,
  });
  const callIdRef = useRef<string | null>(null);
  const peerUserIdRef = useRef<string | null>(null);
  const peerDeviceIdRef = useRef<string | null>(null);
  const sigSeqRef = useRef(0);
  const lastRemoteSeqRef = useRef<Record<string, number>>({});
  const screenSenderRef = useRef<RTCRtpSender | null>(null);
  const screenStreamRef = useRef<MediaStream | null>(null);
  const screenAudioSenderRef = useRef<RTCRtpSender | null>(null);
  const screenOnRef = useRef(false);
  const iceRestartTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const iceRestartAttemptsRef = useRef(0);
  const camSenderRef = useRef<RTCRtpSender | null>(null);
  const incomingCallRef = useRef(incomingCall);
  const pendingIceRef = useRef<Record<string, RTCIceCandidateInit[]>>({});
  const callConnectedAtRef = useRef<number | null>(null);
  const prevRtpRef = useRef<{ ts: number; outFrames: number; inFrames: number; outBytes: number; inBytes: number } | null>(
    null,
  );
  const callStatusRef = useRef(callStatus);
  const localStreamRef = useRef(localStream);
  const micOnRef = useRef(true);
  const camOnRef = useRef(false);
  const e2eeWorkerRef = useRef<Worker | null>(null);
  const mediaE2eeKeyReadyRef = useRef(false);
  const mediaE2eeKeyRequestIdRef = useRef<string | null>(null);
  const mediaE2eeEncodeFrameReadyRef = useRef(false);
  const mediaE2eeDecodeFrameReadyRef = useRef(false);
  const mediaE2EEForCallRef = useRef(false);
  const e2eeAttachedTargetsRef = useRef(new WeakSet<object>());
  const extraPeersRef = useRef<Map<string, { pc: RTCPeerConnection; callId: string; userId: string }>>(new Map());
  const noisePipelineRef = useRef<NoiseSuppressionPipeline | null>(null);
  const sfuRoomIdRef = useRef<string | null>(null);
  const sfuPendingIceRef = useRef<RTCIceCandidateInit[]>([]);
  const sfuJoinedRef = useRef(false);
  const sfuOutboundIceRef = useRef<RTCIceCandidateInit[]>([]);
  const sfuRejoinAttemptsRef = useRef(0);
  const sfuRejoinTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const audioDiagnosticsRef = useRef<CallAudioDiagnostics>(audioDiagnostics);
  audioDiagnosticsRef.current = audioDiagnostics;
  const remoteStreamsRef = useRef<{ id: string; stream: MediaStream }[]>([]);
  remoteStreamsRef.current = remoteStreams;
  const [callTopology, setCallTopology] = useState<CallTopology>("p2p-mesh");
  const [voiceRooms, setVoiceRooms] = useState<VoiceRoomsMap>({});
  const [activeVoiceChannelId, setActiveVoiceChannelId] = useState<string | null>(null);
  const [deafened, setDeafenedState] = useState(false);
  const [localSpeaking, setLocalSpeaking] = useState(false);
  const [remoteSpeaking, setRemoteSpeaking] = useState(false);
  const [voiceNotice, setVoiceNotice] = useState<string | null>(null);
  const [remoteStreamMeta, setRemoteStreamMeta] = useState<
    Record<string, { userId: string; deviceId: string; kind?: string }>
  >({});
  const activeVoiceChannelIdRef = useRef<string | null>(null);
  const voiceRoomsRef = useRef<VoiceRoomsMap>({});
  voiceRoomsRef.current = voiceRooms;
  const deafenedRef = useRef(false);
  const localSpeakingRef = useRef(false);
  const voiceKeyEpochRef = useRef(0);
  const activeVoiceMediaKeyRef = useRef<{ epoch: number; key: Uint8Array } | null>(null);
  const activeP2PMediaKeyEpochRef = useRef<number | null>(null);
  const workerKeyInitializedRef = useRef(false);
  const e2eeDecryptFailuresRef = useRef(0);
  const e2eeWorkerStatsRef = useRef<{ encodeOK: number; decodeOK: number; ringSize: number; lastError: string }>({
    encodeOK: 0,
    decodeOK: 0,
    ringSize: 0,
    lastError: "",
  });
  const sfuTelemetryRef = useRef<{
    iceState: string;
    selectedPair: string;
    directMux: boolean;
    rxPackets: number;
    forwardedPackets: number;
  } | null>(null);
  const lastVoiceKeyReqAtRef = useRef<number>(0);
  const rejectedCallIdsRef = useRef<Set<string>>(new Set());
  const fileP2PPcRef = useRef<RTCPeerConnection | null>(null);
  const fileP2PTargetRef = useRef<{ callId: string; userId: string; deviceId: string } | null>(null);
  const fileP2PPendingIceRef = useRef<Record<string, RTCIceCandidateInit[]>>({});
  const [pendingFileP2PConnect, setPendingFileP2PConnect] = useState<IncomingFileP2PConsent | null>(null);
  const pendingFileP2PConnectRef = useRef<IncomingFileP2PConsent | null>(null);
  const pendingFileP2PTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const fileP2PRateLimiterRef = useRef<IncomingFileP2PRateLimiter>(new IncomingFileP2PRateLimiter(4, 60_000));
  const voiceMemberDevicesRef = useRef<Set<string>>(new Set());
  const voiceNoticeTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const [pttActive, setPttActive] = useState(false);

  const showVoiceNotice = useCallback((msg: string) => {
    setVoiceNotice(msg);
    if (voiceNoticeTimerRef.current) clearTimeout(voiceNoticeTimerRef.current);
    voiceNoticeTimerRef.current = setTimeout(() => setVoiceNotice(null), 5000);
  }, []);

  const syncVoiceState = useCallback(
    (overrides?: Partial<{ muted: boolean; deafened: boolean; speaking: boolean; camOn: boolean; screenOn: boolean }>) => {
      if (!activeVoiceChannelIdRef.current) return;
      const muted = overrides?.muted ?? !micOnRef.current;
      const deaf = overrides?.deafened ?? deafenedRef.current;
      const speaking = overrides?.speaking ?? localSpeakingRef.current;
      const cam = overrides?.camOn ?? camOnRef.current;
      const scr = overrides?.screenOn ?? screenOnRef.current;
      sendWsEvent(wsRef.current, "voice.state", {
        muted,
        deafened: deaf,
        speaking: muted ? false : speaking,
        cam_on: cam,
        screen_on: scr,
      });
    },
    [wsRef],
  );
  const pttReleaseTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const signalQueueRef = useRef<Promise<void>>(Promise.resolve());
  const callBusyRef = useRef(false);
  const callGenRef = useRef(0);

  const setMicOn = useCallback((enabled: boolean) => {
    micOnRef.current = enabled;
    setMicOnState(enabled);
  }, []);
  const setCamOn = useCallback((enabled: boolean) => {
    camOnRef.current = enabled;
    setCamOnState(enabled);
  }, []);

  useEffect(() => {
    localStreamRef.current = localStream;
  }, [localStream]);

  useEffect(() => {
    incomingCallRef.current = incomingCall;
  }, [incomingCall]);

  useEffect(() => {
    callStatusRef.current = callStatus;
    const android = getAndroidBridge() as
      | (ReturnType<typeof getAndroidBridge> & { setCallActive?: (active: boolean) => void })
      | null;
    android?.setCallActive?.(callStatus === "connected");
  }, [callStatus]);

  useEffect(() => {
    callConnectedAtRef.current = callConnectedAt;
  }, [callConnectedAt]);

  useEffect(() => {
    screenStreamRef.current = screenStream;
  }, [screenStream]);

  useEffect(() => {
    screenOnRef.current = screenOn;
  }, [screenOn]);

  useEffect(() => {
    if (!fullscreenStream) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") setFullscreenStream(null);
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [fullscreenStream]);

  useEffect(() => {
    if (!showStreamSettings) return;
    const mediaDevices = navigator.mediaDevices;
    if (!mediaDevices?.enumerateDevices) {
      setCallDeviceError("Браузер не поддерживает список медиоустройств.");
      setCallInputDevices([]);
      return;
    }

    let active = true;
    const refreshDevices = async () => {
      try {
        const devices = await mediaDevices.enumerateDevices();
        if (active) {
          setCallInputDevices(
            devices.filter(
              (device) =>
                device.kind === "audioinput" || device.kind === "videoinput" || device.kind === "audiooutput",
            ),
          );
          setCallDeviceError(null);
        }
      } catch {
        if (active) setCallDeviceError("Не удалось прочитать список устройств. Проверьте разрешения браузера.");
      }
    };

    void refreshDevices();
    mediaDevices.addEventListener("devicechange", refreshDevices);
    return () => {
      active = false;
      mediaDevices.removeEventListener("devicechange", refreshDevices);
    };
  }, [showStreamSettings]);

  useEffect(() => {
    const w = window as unknown as {
      __hcOnAppBackground?: () => void;
      __hcOnAppForeground?: () => void;
    };
    w.__hcOnAppBackground = () => {
      soundManager.stopRingtone();
      if (incomingCallRef.current && callStatusRef.current === "ringing") {
        setIncomingCall(null);
        setCallStatus("idle");
      }
      if (callStatusRef.current !== "connected" && wsRef.current) {
        try {
          wsRef.current.close();
        } catch {}
      }
    };
    w.__hcOnAppForeground = () => {};
  }, [wsRef]);

  useEffect(() => {
    if (!incomingCall) return;
    const timer = setTimeout(() => {
      soundManager.stopRingtone();
    }, 35000);
    return () => clearTimeout(timer);
  }, [incomingCall]);

  useEffect(() => {
    const w = window as unknown as { __hcGetCallStats?: () => Promise<Record<string, unknown> | null> };
    w.__hcGetCallStats = async () => {
      const pc = pcRef.current;
      if (!pc) return null;
      const stats = await pc.getStats();
      const outAudio: Record<string, unknown>[] = [];
      const inAudio: Record<string, unknown>[] = [];
      const outVideo: Record<string, unknown>[] = [];
      const inVideo: Record<string, unknown>[] = [];
      stats.forEach((rep) => {
        if (rep.type === "outbound-rtp" && rep.kind === "audio") {
          outAudio.push({ packetsSent: rep.packetsSent, bytesSent: rep.bytesSent });
        } else if (rep.type === "inbound-rtp" && rep.kind === "audio") {
          inAudio.push({ packetsReceived: rep.packetsReceived, bytesReceived: rep.bytesReceived, audioLevel: rep.audioLevel });
        } else if (rep.type === "outbound-rtp" && rep.kind === "video") {
          outVideo.push({ packetsSent: rep.packetsSent, bytesSent: rep.bytesSent });
        } else if (rep.type === "inbound-rtp" && rep.kind === "video") {
          inVideo.push({ packetsReceived: rep.packetsReceived, bytesReceived: rep.bytesReceived });
        }
      });
      return {
        iceConnectionState: pc.iceConnectionState,
        connectionState: pc.connectionState,
        signalingState: pc.signalingState,
        outAudio,
        inAudio,
        outVideo,
        inVideo,
      };
    };
    return () => {
      delete w.__hcGetCallStats;
    };
  }, []);

  useEffect(() => {
    if (callStatus !== "connected") {
      prevRtpRef.current = null;
      setAudioDiagnostics(EMPTY_AUDIO_DIAGNOSTICS);
      setStreamStats({
        outFps: 0,
        inFps: 0,
        rttMs: null,
        outRes: "",
        inRes: "",
        outBitrateMbps: "0",
        inBitrateMbps: "0",
        outCodec: "",
        inCodec: "",
        encoder: "",
      });
      return;
    }
    const id = setInterval(async () => {
      const pc = pcRef.current;
      if (!pc) return;
      try {
        const stats = await pc.getStats();
        let outFrames = 0;
        let inFrames = 0;
        let outBytes = 0;
        let inBytes = 0;
        let outAudioPkts = 0;
        let inAudioPkts = 0;
        let inAudioBytes = 0;
        let maxRemoteAudioLevel = 0;
        let outFpsFallback = 0;
        let inFpsFallback = 0;
        let outRes = "";
        let inRes = "";
        let outCodec = "";
        let inCodec = "";
        let encoder = "";
        let outAudioCodec = "";
        let inAudioCodec = "";
        let lostTotal = 0;
        let rxTotal = 0;
        let rttMs: number | null = null;
        const scrTrackId = screenStreamRef.current?.getVideoTracks()[0]?.id;

        stats.forEach((rep) => {
          if (rep.type === "inbound-rtp") {
            lostTotal += Math.max(0, Number(rep.packetsLost || 0));
            rxTotal += Math.max(0, Number(rep.packetsReceived || 0));
          }
          if (rep.type === "outbound-rtp" && rep.kind === "audio") {
            outAudioPkts += Math.max(0, Number(rep.packetsSent || 0));
            outBytes += Math.max(0, Number(rep.bytesSent || 0));
            if (rep.codecId && !outAudioCodec) {
              const c = stats.get(rep.codecId);
              if (c?.mimeType) outAudioCodec = String(c.mimeType).replace("audio/", "");
            }
          } else if (rep.type === "inbound-rtp" && rep.kind === "audio") {
            inAudioPkts += Math.max(0, Number(rep.packetsReceived || 0));
            inAudioBytes += Math.max(0, Number(rep.bytesReceived || 0));
            inBytes += Math.max(0, Number(rep.bytesReceived || 0));
            if (typeof rep.audioLevel === "number" && rep.audioLevel > maxRemoteAudioLevel) {
              maxRemoteAudioLevel = rep.audioLevel;
            }
            if (rep.codecId && !inAudioCodec) {
              const c = stats.get(rep.codecId);
              if (c?.mimeType) inAudioCodec = String(c.mimeType).replace("audio/", "");
            }
          } else if (rep.type === "outbound-rtp" && rep.kind === "video") {
            outBytes += Math.max(0, Number(rep.bytesSent || 0));
            const mediaSrc = rep.mediaSourceId ? stats.get(rep.mediaSourceId) : null;
            const isScr = !scrTrackId || !mediaSrc || mediaSrc.trackIdentifier === scrTrackId;
            if (isScr) {
              outFrames += Number(rep.framesEncoded || 0);
              if (typeof rep.framesPerSecond === "number") outFpsFallback = Math.round(rep.framesPerSecond);
              if (rep.frameWidth && rep.frameHeight) outRes = `${rep.frameWidth}x${rep.frameHeight}`;
              if (rep.encoderImplementation) encoder = String(rep.encoderImplementation);
              if (rep.codecId) {
                const c = stats.get(rep.codecId);
                if (c?.mimeType) outCodec = String(c.mimeType).replace("video/", "");
              }
            }
          } else if (rep.type === "inbound-rtp" && rep.kind === "video") {
            inFrames += Number(rep.framesDecoded || 0);
            inBytes += Math.max(0, Number(rep.bytesReceived || 0));
            if (typeof rep.framesPerSecond === "number") inFpsFallback = Math.round(rep.framesPerSecond);
            if (rep.frameWidth && rep.frameHeight) inRes = `${rep.frameWidth}x${rep.frameHeight}`;
            if (rep.codecId) {
              const c = stats.get(rep.codecId);
              if (c?.mimeType) inCodec = String(c.mimeType).replace("video/", "");
            }
          } else if (
            rep.type === "candidate-pair" &&
            rep.state === "succeeded" &&
            typeof rep.currentRoundTripTime === "number"
          ) {
            rttMs = Math.round(rep.currentRoundTripTime * 1000);
          }
        });
        if (!outCodec && outAudioCodec) outCodec = outAudioCodec;
        if (!inCodec && inAudioCodec) inCodec = inAudioCodec;

        const localAudioTracks = localStreamRef.current?.getAudioTracks() || [];
        const liveLocalAudio = localAudioTracks.find((t) => t.readyState === "live");
        const localAudioState: CallAudioDiagnostics["localAudioTrack"] = !liveLocalAudio
          ? "none"
          : liveLocalAudio.enabled && !liveLocalAudio.muted
            ? "live"
            : "muted";
        const remoteAudioTracks = remoteStreamsRef.current.reduce(
          (acc, rs) => acc + rs.stream.getAudioTracks().filter((t) => t.readyState === "live").length,
          0,
        );
        const e2eeSt = e2eeWorkerStatsRef.current;
        const sfuTel = sfuTelemetryRef.current;
        setAudioDiagnostics({
          localAudioTrack: localAudioState,
          outboundAudioPackets: outAudioPkts,
          inboundAudioPackets: inAudioPkts,
          inboundAudioBytes: inAudioBytes,
          remoteAudioLevel: maxRemoteAudioLevel,
          remoteTrackCount: remoteAudioTracks,
          e2eeDecryptFailures: e2eeDecryptFailuresRef.current,
          e2eeEncodeOK: e2eeSt.encodeOK,
          e2eeDecodeOK: e2eeSt.decodeOK,
          e2eeRingSize: e2eeSt.ringSize,
          e2eeLastError: e2eeSt.lastError,
          sfuIceState: sfuTel?.iceState,
          sfuSelectedPair: sfuTel?.selectedPair,
          sfuDirectMux: sfuTel?.directMux,
          sfuRxPackets: sfuTel?.rxPackets,
          sfuForwardedPackets: sfuTel?.forwardedPackets,
        });

        const now = performance.now();
        let outFps = outFpsFallback;
        let inFps = inFpsFallback;
        let outBitrateMbps = "0";
        let inBitrateMbps = "0";
        if (prevRtpRef.current) {
          const dt = (now - prevRtpRef.current.ts) / 1000;
          if (dt > 0.2) {
            const dOutF = outFrames - prevRtpRef.current.outFrames;
            const dInF = inFrames - prevRtpRef.current.inFrames;
            const dOutB = outBytes - prevRtpRef.current.outBytes;
            const dInB = inBytes - prevRtpRef.current.inBytes;
            if (dOutF >= 0) outFps = Math.round(dOutF / dt);
            if (dInF >= 0) inFps = Math.round(dInF / dt);
            if (dOutB >= 0) {
              const mbps = (dOutB * 8) / dt / 1_000_000;
              outBitrateMbps = mbps >= 1 ? mbps.toFixed(1) : mbps.toFixed(2);
            }
            if (dInB >= 0) {
              const mbps = (dInB * 8) / dt / 1_000_000;
              inBitrateMbps = mbps >= 1 ? mbps.toFixed(1) : mbps.toFixed(2);
            }
          }
        }
        prevRtpRef.current = { ts: now, outFrames, inFrames, outBytes, inBytes };
        const totalPkts = rxTotal + lostTotal;
        setPacketLossPct(totalPkts > 0 ? Math.round((lostTotal / totalPkts) * 1000) / 10 : 0);
        setStreamStats({ outFps, inFps, rttMs, outRes, inRes, outBitrateMbps, inBitrateMbps, outCodec, inCodec, encoder });
      } catch {}
    }, 1000);
    return () => clearInterval(id);
  }, [callStatus]);

  const sendEncryptedSignal = useCallback(
    (
      payload: Record<string, unknown>,
      explicitCallId?: string,
      explicitToUserId?: string,
      explicitToDeviceId?: string,
    ) => {
      const sess = sessionRef.current;
      const ws = wsRef.current;
      const cid = explicitCallId || callIdRef.current;
      if (!sess || !ws || ws.readyState !== WebSocket.OPEN || !cid) return false;
      const epochs = Object.keys(sess.bundle.room_keys).map(Number).sort((a, b) => b - a);
      if (epochs.length === 0) return false;
      const rk = b64uDecode(sess.bundle.room_keys[String(epochs[0])]);
      sigSeqRef.current += 1;
      const signalPayload =
        payload.kind === "call.offer" || payload.kind === "call.answer"
          ? {
              ...payload,
              mediaE2EE: mediaE2EEForCallRef.current,
              mediaE2EEVersion: mediaE2EEForCallRef.current ? MEDIA_E2EE_PROTOCOL_VERSION : undefined,
              mediaKeyEpoch: mediaE2EEForCallRef.current
                ? activeP2PMediaKeyEpochRef.current ?? epochs[0]
                : undefined,
            }
          : payload;
      const { blob, nonce } = encryptSignal(rk, cid, sess.deviceId, sigSeqRef.current, signalPayload);
      const targetDev =
        explicitToDeviceId || (!explicitToUserId && peerDeviceIdRef.current ? peerDeviceIdRef.current : "");
      const targetUid = explicitToUserId || peerUserIdRef.current;
      ws.send(
        JSON.stringify({
          t: "signal",
          ts: Math.floor(Date.now() / 1000),
          payload: {
            ...(targetDev ? { to_device_id: targetDev } : targetUid ? { to_user_id: targetUid } : {}),
            call_id: cid,
            seq: sigSeqRef.current,
            blob,
            nonce,
            ...(payload.kind === "call.hangup" ? { cancel: true } : {}),
          },
        }),
      );
      return true;
    },
    [sessionRef, wsRef],
  );

  const sendSdpRenegotiationOffer = useCallback(
    (offer: RTCSessionDescriptionInit, video: boolean): boolean => {
      if (sfuRoomIdRef.current) {
        return sendWsEvent(wsRef.current, "sfu.offer", {
          room_id: sfuRoomIdRef.current,
          sdp: offer.sdp,
        });
      }
      return sendEncryptedSignal({
        kind: "call.offer",
        sdp: offer.sdp,
        sdpType: offer.type,
        video,
      });
    },
    [sendEncryptedSignal, wsRef],
  );

  const cleanupCall = useCallback(
    (notify: boolean, opts?: { preserveIncoming?: boolean; preserveReconnect?: boolean }) => {
      callGenRef.current += 1;
      callBusyRef.current = false;
      soundManager.stopRingtone();
      if (notify && activeVoiceChannelIdRef.current) {
        sendWsEvent(wsRef.current, "voice.leave", { channel_id: activeVoiceChannelIdRef.current });
      }
      activeVoiceChannelIdRef.current = null;
      setActiveVoiceChannelId(null);
      voiceMemberDevicesRef.current = new Set();
      voiceKeyEpochRef.current = 0;
      if (activeVoiceMediaKeyRef.current) {
        activeVoiceMediaKeyRef.current.key.fill(0);
        activeVoiceMediaKeyRef.current = null;
      }
      activeP2PMediaKeyEpochRef.current = null;
      workerKeyInitializedRef.current = false;
      e2eeDecryptFailuresRef.current = 0;
      e2eeWorkerStatsRef.current = { encodeOK: 0, decodeOK: 0, ringSize: 0, lastError: "" };
      sfuTelemetryRef.current = null;
      lastVoiceKeyReqAtRef.current = 0;
      setAudioDiagnostics(EMPTY_AUDIO_DIAGNOSTICS);
      if (fileP2PPcRef.current) {
        try {
          if (notify && fileP2PTargetRef.current) {
            sendEncryptedSignal(
              { kind: "file.p2p.close" },
              fileP2PTargetRef.current.callId,
              fileP2PTargetRef.current.userId,
              fileP2PTargetRef.current.deviceId,
            );
          }
          fileP2PPcRef.current.close();
        } catch {}
        fileP2PPcRef.current = null;
      }
      fileP2PTargetRef.current = null;
      fileP2PPendingIceRef.current = {};
      if (pendingFileP2PTimerRef.current) {
        clearTimeout(pendingFileP2PTimerRef.current);
        pendingFileP2PTimerRef.current = null;
      }
      if (pendingFileP2PConnectRef.current) {
        const pending = pendingFileP2PConnectRef.current;
        pendingFileP2PConnectRef.current = null;
        setPendingFileP2PConnect(null);
        if (notify) {
          sendEncryptedSignal({ kind: "file.p2p.close", reason: "call_ended" }, pending.callId, pending.fromUserId, pending.fromDeviceId);
        }
      }
      localSpeakingRef.current = false;
      setLocalSpeaking(false);
      setRemoteSpeaking(false);
      deafenedRef.current = false;
      setDeafenedState(false);
      setRemoteStreamMeta({});
      if (notify && sfuRoomIdRef.current) {
        sendWsEvent(wsRef.current, "sfu.leave", { room_id: sfuRoomIdRef.current });
      }
      sfuRoomIdRef.current = null;
      sfuPendingIceRef.current = [];
      setCallTopology("p2p-mesh");
      noisePipelineRef.current?.dispose();
      noisePipelineRef.current = null;
      if (pttReleaseTimerRef.current) {
        clearTimeout(pttReleaseTimerRef.current);
        pttReleaseTimerRef.current = null;
      }
      setPttActive(false);
      if (notify && callIdRef.current) {
        sendEncryptedSignal({ kind: "call.hangup" });
        if (clientSettingsRef.current.callSounds) soundManager.playCallEnd();
        if (callConnectedAtRef.current && peerUserIdRef.current) {
          const targetPeerId = peerUserIdRef.current;
          const dur = Math.max(1, Math.floor((Date.now() - callConnectedAtRef.current) / 1000));
          const sess = sessionRef.current;
          if (sess && wsRef.current && wsRef.current.readyState === WebSocket.OPEN) {
            const epochs = Object.keys(sess.bundle.room_keys).map(Number).sort((a, b) => b - a);
            if (epochs.length > 0) {
              const latestEpoch = epochs[0];
              const rk = b64uDecode(sess.bundle.room_keys[String(latestEpoch)]);
              const msgId = safeUUID();
              const { ciphertext, nonce } = encryptMessage(rk, msgId, sess.deviceId, latestEpoch, {
                text: `📞CALL:::${targetPeerId}:::${formatDuration(dur)}`,
              });
              // Route P2P call-ended notification strictly to the DM channel with the peer (never #general).
              void apiFetch("/api/channels/dm", {
                method: "POST",
                body: JSON.stringify({ user_id: targetPeerId }),
              })
                .then((res) => {
                  const dmChannelId = String(res?.channel_id || "").trim();
                  const liveWs = wsRef.current;
                  if (!dmChannelId || !liveWs || liveWs.readyState !== WebSocket.OPEN) return;
                  liveWs.send(
                    JSON.stringify({
                      t: "msg.send",
                      ts: Math.floor(Date.now() / 1000),
                      payload: {
                        message_id: msgId,
                        channel_id: dmChannelId,
                        key_epoch: latestEpoch,
                        ciphertext,
                        nonce,
                        is_system: true,
                        system_type: "call_ended",
                      },
                    }),
                  );
                })
                .catch(() => {});
            }
          }
        }
      }
      if (callIdRef.current) {
        delete pendingIceRef.current[callIdRef.current];
      }
      if (iceRestartTimerRef.current) {
        clearTimeout(iceRestartTimerRef.current);
        iceRestartTimerRef.current = null;
      }
      iceRestartAttemptsRef.current = 0;
      if (sfuRejoinTimerRef.current) {
        clearTimeout(sfuRejoinTimerRef.current);
        sfuRejoinTimerRef.current = null;
      }
      sfuJoinedRef.current = false;
      sfuOutboundIceRef.current = [];
      sfuRejoinAttemptsRef.current = 0;
      resetP2POnCallCleanup();
      pcRef.current?.close();
      pcRef.current = null;
      extraPeersRef.current.forEach((p) => {
        try {
          p.pc.close();
        } catch {}
      });
      extraPeersRef.current.clear();
      setLocalStream((prev) => {
        prev?.getTracks().forEach((t) => t.stop());
        return null;
      });
      screenStreamRef.current?.getTracks().forEach((t) => t.stop());
      screenStreamRef.current = null;
      screenAudioSenderRef.current = null;
      screenOnRef.current = false;
      setScreenStream((prev) => {
        prev?.getTracks().forEach((t) => t.stop());
        return null;
      });
      setRemoteStreams([]);
      setFullscreenStream(null);
      if (!opts?.preserveIncoming) {
        setIncomingCall(null);
      }
      if (!opts?.preserveReconnect) {
        setDisconnectedCallPeer(null);
      }
      setCamOn(false);
      setScreenOn(false);
      setCallConnectedAt(null);
      setShowStreamSettings(false);
      setFloatingCall(false);
      setMediaE2eeActive(false);
      mediaE2eeKeyReadyRef.current = false;
      mediaE2eeKeyRequestIdRef.current = null;
      mediaE2eeEncodeFrameReadyRef.current = false;
      mediaE2eeDecodeFrameReadyRef.current = false;
      mediaE2EEForCallRef.current = false;
      if (e2eeWorkerRef.current) {
        e2eeWorkerRef.current.onmessage = null;
        e2eeWorkerRef.current.onerror = null;
        e2eeWorkerRef.current.terminate();
        e2eeWorkerRef.current = null;
      }
      e2eeAttachedTargetsRef.current = new WeakSet<object>();
      setIceState("new");
      callIdRef.current = null;
      peerUserIdRef.current = null;
      peerDeviceIdRef.current = null;
      screenSenderRef.current = null;
      camSenderRef.current = null;
      setCallStatus("idle");
    },
    [apiFetch, clientSettingsRef, resetP2POnCallCleanup, sendEncryptedSignal, sessionRef, setCamOn, wsRef],
  );

  const flushPendingIce = useCallback(async (pc: RTCPeerConnection, cid: string) => {
    const list = pendingIceRef.current[cid];
    if (!list || list.length === 0) return;
    delete pendingIceRef.current[cid];
    for (const cand of list) {
      try {
        await pc.addIceCandidate(cand);
      } catch {}
    }
  }, []);

  const resolveStaticMediaKeyBytes = useCallback((): Uint8Array | null => {
    const agreedEpoch = activeP2PMediaKeyEpochRef.current;
    const bundleKeys = sessionRef.current?.bundle?.room_keys;
    if (agreedEpoch && bundleKeys && bundleKeys[String(agreedEpoch)]) {
      try {
        const decoded = b64uDecode(bundleKeys[String(agreedEpoch)]);
        if (decoded.byteLength === 32) return decoded;
      } catch {}
    }
    if (currentRoomKey?.key && currentRoomKey.key.byteLength === 32) {
      return currentRoomKey.key;
    }
    if (bundleKeys) {
      const epochs = Object.keys(bundleKeys)
        .map(Number)
        .filter((n) => Number.isFinite(n))
        .sort((a, b) => b - a);
      for (const ep of epochs) {
        try {
          const decoded = b64uDecode(bundleKeys[String(ep)]);
          if (decoded.byteLength === 32) return decoded;
        } catch {}
      }
    }
    return null;
  }, [currentRoomKey, sessionRef]);

  const requestVoiceKeySync = useCallback(
    (reason: string) => {
      const cid = activeVoiceChannelIdRef.current;
      const sess = sessionRef.current;
      if (!cid || !sess || !mediaE2EEForCallRef.current) return;
      const now = Date.now();
      if (now - lastVoiceKeyReqAtRef.current < 2000) return;
      lastVoiceKeyReqAtRef.current = now;
      const parts = voiceRoomsRef.current[cid] || [];
      const e2eeSorted = parts
        .filter((p) => p.media_e2ee !== false)
        .map((p) => p.device_id)
        .sort();
      const leaderDevId = e2eeSorted[0] && e2eeSorted[0] !== sess.deviceId ? e2eeSorted[0] : "";
      sendWsEvent(wsRef.current, "voice.key_request", {
        channel_id: cid,
        to_device_id: leaderDevId,
        reason,
      });
    },
    [sessionRef, wsRef],
  );

  const getE2eeWorker = useCallback(() => {
    if (!mediaE2EEForCallRef.current) return null;
    if (typeof window === "undefined") {
      throw new Error("Дополнительное шифрование медиапотока недоступно вне браузера.");
    }
    const rk = resolveStaticMediaKeyBytes();
    if (!rk || rk.byteLength !== 32) {
      throw new Error("Нет действующего ключа комнаты для шифрования медиапотока.");
    }

    if (!e2eeWorkerRef.current) {
      const worker = new Worker("/e2ee-worker.js");
      worker.onmessage = (event: MessageEvent) => {
        const message = event.data as {
          kind?: string;
          operation?: string;
          code?: string;
          requestId?: string;
          fatal?: boolean;
          encodeOK?: number;
          decodeOK?: number;
          ringSize?: number;
          lastErrorCode?: string;
        };
        if (message.kind === "stats") {
          e2eeWorkerStatsRef.current = {
            encodeOK: Number(message.encodeOK || 0),
            decodeOK: Number(message.decodeOK || 0),
            ringSize: Number(message.ringSize || 0),
            lastError: String(message.lastErrorCode || ""),
          };
          return;
        }
        if (message.kind === "keySyncNeeded") {
          requestVoiceKeySync("decrypt_mismatch");
          return;
        }
        if (message.requestId && message.requestId !== mediaE2eeKeyRequestIdRef.current) return;
        if (message.kind === "keyReady") {
          if (message.requestId !== mediaE2eeKeyRequestIdRef.current) return;
          mediaE2eeKeyReadyRef.current = true;
          setMediaE2eeActive(mediaE2eeEncodeFrameReadyRef.current && mediaE2eeDecodeFrameReadyRef.current);
          return;
        }
        if (message.kind === "firstFrameTransformed") {
          if (message.operation === "encode") mediaE2eeEncodeFrameReadyRef.current = true;
          if (message.operation === "decode") {
            mediaE2eeDecodeFrameReadyRef.current = true;
            e2eeDecryptFailuresRef.current = 0;
          }
          if (
            mediaE2eeKeyReadyRef.current &&
            mediaE2eeEncodeFrameReadyRef.current &&
            mediaE2eeDecodeFrameReadyRef.current
          ) {
            setMediaE2eeActive(true);
          }
          return;
        }
        if (message.kind !== "transformError") return;

        logger.warn("RTC", "Media E2EE transform rejected a frame", {
          operation: message.operation,
          code: message.code,
          fatal: message.fatal === true,
        });
        if (message.operation === "decode") {
          e2eeDecryptFailuresRef.current += 1;
        }
        if (
          !message.fatal &&
          (message.code === "media_key_not_ready" ||
            message.code === "media_decrypt_failed" ||
            message.code === "invalid_media_frame")
        ) {
          return;
        }

        mediaE2eeKeyReadyRef.current = false;
        mediaE2eeEncodeFrameReadyRef.current = false;
        mediaE2eeDecodeFrameReadyRef.current = false;
        setMediaE2eeActive(false);
        setCallError(
          "Дополнительное шифрование медиапотока остановлено. Звонок завершён, чтобы не передавать кадры без защиты.",
        );
        cleanupCall(true);
      };
      worker.onerror = () => {
        mediaE2eeKeyReadyRef.current = false;
        mediaE2eeEncodeFrameReadyRef.current = false;
        mediaE2eeDecodeFrameReadyRef.current = false;
        setMediaE2eeActive(false);
        setCallError("Ошибка рабочего процесса шифрования медиапотока. Звонок завершён.");
        cleanupCall(true);
      };
      e2eeWorkerRef.current = worker;
      workerKeyInitializedRef.current = false;
    }

    const worker = e2eeWorkerRef.current;
    // HC-01 fix: never overwrite an already-initialized worker key (especially a dynamic
    // voice-room E2EE key distributed via voice.key_dist) when subsequent tracks attach!
    if (workerKeyInitializedRef.current) {
      return worker;
    }
    const requestId = safeUUID();
    mediaE2eeKeyRequestIdRef.current = requestId;
    mediaE2eeKeyReadyRef.current = false;
    setMediaE2eeActive(false);
    const activeDyn = activeVoiceMediaKeyRef.current;
    const mediaKey = activeDyn
      ? deriveSubkey(activeDyn.key, "hc_voice_media_e2ee", MEDIA_E2EE_PROTOCOL_VERSION)
      : deriveSubkey(rk, "hc_media_e2ee", MEDIA_E2EE_PROTOCOL_VERSION);
    const keyBytes = Array.from(mediaKey);
    mediaKey.fill(0);
    worker.postMessage({ kind: "setKey", keyBytes, requestId });
    keyBytes.fill(0);
    workerKeyInitializedRef.current = true;
    return worker;
  }, [cleanupCall, requestVoiceKeySync, resolveStaticMediaKeyBytes, setCallError]);

  const attachMediaE2EE = useCallback(
    (target: RTCRtpSender | RTCRtpReceiver, operation: "encode" | "decode") => {
      if (!mediaE2EEForCallRef.current) return;
      if (e2eeAttachedTargetsRef.current.has(target)) return;

      try {
        const w = getE2eeWorker();
        if (!w) throw new Error("Не удалось создать рабочий процесс шифрования медиапотока.");
        const anyTarget = target as unknown as {
          transform?: unknown;
          createEncodedStreams?: () => { readable: ReadableStream; writable: WritableStream };
        };
        if (typeof (window as unknown as { RTCRtpScriptTransform?: unknown }).RTCRtpScriptTransform === "function") {
          const Tr = (window as unknown as { RTCRtpScriptTransform: new (w: Worker, opts: unknown) => unknown })
            .RTCRtpScriptTransform;
          anyTarget.transform = new Tr(w, { operation });
        } else if (typeof anyTarget.createEncodedStreams === "function") {
          const { readable, writable } = anyTarget.createEncodedStreams();
          w.postMessage({ operation, readable, writable }, [readable, writable] as unknown as Transferable[]);
        } else {
          throw new Error("Браузер не поддерживает обязательный WebRTC Encoded Transform API. Обновите браузер.");
        }

        e2eeAttachedTargetsRef.current.add(target);
      } catch (error) {
        const message = (error as Error).message || "Не удалось включить шифрование медиапотока.";
        logger.warn("RTC", "Media E2EE attachment failed closed", message);
        setMediaE2eeActive(false);
        setCallError(message);
        cleanupCall(true);
        throw error;
      }
    },
    [cleanupCall, getE2eeWorker, setCallError],
  );

  useEffect(() => {
    const worker = e2eeWorkerRef.current;
    if (!worker || !mediaE2EEForCallRef.current || !currentRoomKey?.key) return;
    // Never overwrite an active dynamic voice room E2EE key OR an explicitly agreed P2P epoch!
    if (sfuRoomIdRef.current && activeVoiceMediaKeyRef.current) return;
    if (!sfuRoomIdRef.current && activeP2PMediaKeyEpochRef.current !== null) return;
    mediaE2eeKeyReadyRef.current = false;
    mediaE2eeEncodeFrameReadyRef.current = false;
    mediaE2eeDecodeFrameReadyRef.current = false;
    setMediaE2eeActive(false);
    const requestId = safeUUID();
    mediaE2eeKeyRequestIdRef.current = requestId;
    const mediaKey = deriveSubkey(currentRoomKey.key, "hc_media_e2ee", MEDIA_E2EE_PROTOCOL_VERSION);
    const keyBytes = Array.from(mediaKey);
    mediaKey.fill(0);
    worker.postMessage({ kind: "setKey", keyBytes, requestId });
    keyBytes.fill(0);
  }, [currentRoomKey]);

  useEffect(() => {
    // Only arm the 30s bidirectional Media E2EE watchdog AFTER ICE is actually connected/completed;
    // never kill muted/solo voice rooms or still-connecting ICE sessions every 30s.
    if (!shouldArmMediaE2EEWatchdog(callStatus, mediaE2EEForCallRef.current, iceState)) {
      return;
    }
    const timer = window.setTimeout(() => {
      const hasEnabledLocalTrack = Boolean(
        localStreamRef.current?.getTracks().some((t) => t.readyState === "live" && t.enabled),
      );
      if (
        shouldFailClosedMediaE2EEWatchdog({
          callStatus,
          mediaE2EEEnabled: mediaE2EEForCallRef.current,
          iceState,
          keyReady: mediaE2eeKeyReadyRef.current,
          encodeFrameReady: mediaE2eeEncodeFrameReadyRef.current,
          decodeFrameReady: mediaE2eeDecodeFrameReadyRef.current,
          hasEnabledLocalTrack,
          remoteStreamCount: remoteStreamsRef.current.length,
          inboundAudioPackets: audioDiagnosticsRef.current.inboundAudioPackets,
        })
      ) {
        setMediaE2eeActive(false);
        setCallError(
          "Не удалось подтвердить шифрование медиапотока за 30 секунд после установки ICE. Звонок завершён без перехода на незашифрованные кадры.",
        );
        cleanupCall(true);
      }
    }, 30_000);
    return () => window.clearTimeout(timer);
  }, [callStatus, iceState, currentRoomKey, cleanupCall, setCallError]);

  const applyMediaE2EEVideoCodecPreferences = useCallback((transceiver: RTCRtpTransceiver) => {
    if (!mediaE2EEForCallRef.current) return;
    if (
      typeof transceiver.setCodecPreferences !== "function" ||
      typeof RTCRtpSender.getCapabilities !== "function"
    ) {
      throw new Error("Дополнительное E2EE требует поддержки setCodecPreferences и кодека VP8.");
    }
    const codecs = RTCRtpSender.getCapabilities("video")?.codecs;
    const preferences = getMediaE2EEVideoCodecPreferences(codecs);
    if (!preferences.some((codec) => codec.mimeType.toLowerCase() === "video/vp8")) {
      throw new Error(
        "Браузер не поддерживает VP8, необходимый для дополнительного E2EE. Отключите дополнительное шифрование или обновите браузер.",
      );
    }
    transceiver.setCodecPreferences(preferences);
  }, []);

  const applyE2EEPreferencesToVideoTransceivers = useCallback(
    (pc: RTCPeerConnection) => {
      if (!mediaE2EEForCallRef.current) return;
      for (const transceiver of pc.getTransceivers()) {
        if (transceiver.receiver.track.kind === "video") {
          applyMediaE2EEVideoCodecPreferences(transceiver);
        }
      }
    },
    [applyMediaE2EEVideoCodecPreferences],
  );

  const applySenderPreferences = useCallback(
    async (pc: RTCPeerConnection, sender: RTCRtpSender, kind: "audio" | "video", isScreen: boolean) => {
      const cs = clientSettingsRef.current;
      const maxBitrate =
        kind === "video"
          ? isScreen
            ? getScreenMaxBitrateBps(cs.screenBitrateKbps)
            : getCameraMaxBitrate(cs.cameraResolution, Number(cs.cameraFps) || 60)
          : isScreen
            ? 192_000
            : getAudioMaxBitrateBps(cs.audioBitrateKbps);
      const maxFramerate =
        kind === "video" ? normalizeVideoFrameRate(Number(isScreen ? cs.screenFps : cs.cameraFps)) : undefined;

      if (kind === "video") {
        try {
          const transceiver = pc.getTransceivers().find((item) => item.sender === sender);
          const canSetCodecPreferences =
            !!transceiver &&
            typeof transceiver.setCodecPreferences === "function" &&
            typeof RTCRtpSender.getCapabilities === "function";
          if (mediaE2EEForCallRef.current) {
            if (!transceiver) throw new Error("Не найден видеотрансивер для дополнительного E2EE.");
            applyMediaE2EEVideoCodecPreferences(transceiver);
            logger.info("RTC", "Media E2EE v4 locked video codec to VP8 with repair codecs");
          } else if (canSetCodecPreferences) {
            const capabilities = RTCRtpSender.getCapabilities("video");
            if (capabilities?.codecs?.length) {
              const preference =
                cs.videoCodec === "auto"
                  ? ["AV1", "H264", "VP9", "VP8"]
                  : [cs.videoCodec, "AV1", "H264", "VP9", "VP8"];
              const sorted = [...capabilities.codecs].sort((a, b) => {
                const aIndex = preference.findIndex((codec) => a.mimeType.toLowerCase().includes(codec.toLowerCase()));
                const bIndex = preference.findIndex((codec) => b.mimeType.toLowerCase().includes(codec.toLowerCase()));
                return (aIndex === -1 ? 99 : aIndex) - (bIndex === -1 ? 99 : bIndex);
              });
              transceiver!.setCodecPreferences(sorted);
              logger.debug("RTC", `Video codec preferences applied (${cs.videoCodec})`, { top: sorted[0]?.mimeType });
            }
          }
        } catch (error) {
          logger.debug("RTC", "Video codec preference was not applied", (error as Error).message);
          if (mediaE2EEForCallRef.current) {
            setCallError((error as Error).message || "Не удалось согласовать VP8 для дополнительного E2EE.");
            cleanupCall(true);
            return;
          }
        }
        try {
          if (sender.track && "contentHint" in sender.track) {
            sender.track.contentHint = cs.hardwareAcceleration
              ? cs.degradationPreference === "maintain-resolution"
                ? "detail"
                : "motion"
              : "";
          }
        } catch (error) {
          logger.debug("MEDIA", "Video contentHint was not applied", (error as Error).message);
        }
      }

      const params = sender.getParameters();
      if (!params.encodings || params.encodings.length === 0) params.encodings = [{}];
      params.encodings[0].maxBitrate = maxBitrate;
      if (maxFramerate !== undefined) {
        params.encodings[0].maxFramerate = maxFramerate;
        params.encodings[0].scaleResolutionDownBy = 1.0;
        params.encodings[0].priority = cs.experimentalStreamBoost ? "high" : "medium";
        params.encodings[0].networkPriority = cs.experimentalStreamBoost ? "high" : "medium";
        params.degradationPreference = cs.degradationPreference;
      }

      try {
        await sender.setParameters(params);
        logger.verbose("RTC", `${kind} sender parameters updated`, params.encodings[0]);
      } catch (primaryError) {
        try {
          const fallback = sender.getParameters();
          if (!fallback.encodings || fallback.encodings.length === 0) fallback.encodings = [{}];
          fallback.encodings[0].maxBitrate = maxBitrate;
          await sender.setParameters(fallback);
          logger.warn("RTC", `${kind} sender used bitrate-only fallback`, (primaryError as Error).message);
        } catch (fallbackError) {
          logger.warn("RTC", `${kind} sender bitrate could not be applied`, {
            primary: (primaryError as Error).message,
            fallback: (fallbackError as Error).message,
          });
        }
      }
    },
    [applyMediaE2EEVideoCodecPreferences, cleanupCall, clientSettingsRef, setCallError],
  );

  const applyLiveCallSettings = useCallback(
    async (prev: ClientSettings, next: ClientSettings) => {
      clientSettingsRef.current = next;
      const pc = pcRef.current;
      if (!pc) return;
      const needsRestart: string[] = [];
      if (prev.videoCodec !== next.videoCodec) needsRestart.push("видеокодек");
      if (prev.audioInputId !== next.audioInputId) needsRestart.push("микрофон");
      if (prev.videoInputId !== next.videoInputId) needsRestart.push("камера");
      if (prev.stereoAudio !== next.stereoAudio) needsRestart.push("стерео-режим");
      if (prev.mediaE2EE !== next.mediaE2EE) needsRestart.push("дополнительное шифрование медиапотока");

      for (const s of pc.getSenders()) {
        if (!s.track) continue;
        if (s.track.kind === "audio") {
          await applySenderPreferences(pc, s, "audio", false);
          try {
            await s.track.applyConstraints({
              echoCancellation: next.echoCancellation,
              noiseSuppression: next.noiseSuppression,
              autoGainControl: next.autoGainControl,
            });
          } catch {}
        } else if (s.track.kind === "video") {
          const isScr = s === screenSenderRef.current;
          await applySenderPreferences(pc, s, "video", isScr);
          if (isScr) {
            try {
              await s.track.applyConstraints(
                buildVideoCaptureConstraints(next.screenResolution, Number(next.screenFps) || 60),
              );
            } catch (error) {
              logger.debug("MEDIA", "Screen capture constraints were not fully applied", (error as Error).message);
            }
          } else if (s === camSenderRef.current) {
            try {
              await s.track.applyConstraints(
                buildVideoCaptureConstraints(next.cameraResolution, Number(next.cameraFps) || 60),
              );
            } catch (error) {
              logger.debug("MEDIA", "Camera capture constraints were not fully applied", (error as Error).message);
            }
          }
        }
      }
      if (needsRestart.length > 0) {
        setCallError(
          `Настройка (${needsRestart.join(", ")}) применится после переподключения звонка или перезапуска устройства.`,
        );
      }
    },
    [applySenderPreferences, clientSettingsRef, setCallError],
  );

  const acquireLocalMedia = useCallback(
    async (wantAudio: boolean, wantVideo: boolean): Promise<MediaStream | null> => {
      if (!navigator.mediaDevices?.getUserMedia) {
        setCallError("Браузер не поддерживает getUserMedia (нужен HTTPS или localhost). Режим только прослушивания.");
        logger.warn("MEDIA", "getUserMedia unsupported in current context");
        return null;
      }
      const cs = clientSettingsRef.current;
      const audioConstraint: MediaTrackConstraints | boolean = wantAudio
        ? {
            ...(cs.audioInputId ? { deviceId: { ideal: cs.audioInputId } } : {}),
            echoCancellation: cs.echoCancellation,
            noiseSuppression: cs.noiseSuppression,
            autoGainControl: cs.autoGainControl,
            channelCount: cs.stereoAudio ? 2 : 1,
            sampleRate: 48000,
          }
        : false;
      const requestedFps = normalizeVideoFrameRate(Number(cs.cameraFps));
      const isMobileMedia = /Android|iPhone|iPad|iPod/i.test(navigator.userAgent);
      const makeVideoConstraint = (resolution: ClientSettings["cameraResolution"], fps: number): MediaTrackConstraints => ({
        ...(cs.videoInputId
          ? { deviceId: { ideal: cs.videoInputId } }
          : isMobileMedia
            ? { facingMode: { ideal: "user" } }
            : {}),
        ...buildVideoCaptureConstraints(resolution, fps),
      });
      const logAcquiredMedia = (
        stream: MediaStream,
        fallback?: { resolution: ClientSettings["cameraResolution"]; fps: number },
      ) => {
        const videoTrack = stream.getVideoTracks()[0];
        const actual = videoTrack?.getSettings();
        logger.info("MEDIA", "Local media acquired", {
          requested: { audio: wantAudio, video: wantVideo, resolution: cs.cameraResolution, frameRate: requestedFps },
          fallback: fallback ?? null,
          actual: actual
            ? {
                width: actual.width ?? null,
                height: actual.height ?? null,
                frameRate: actual.frameRate ?? null,
              }
            : null,
        });
      };

      const finalizeAcquiredStream = async (rawStream: MediaStream) => {
        let stream = rawStream;
        if (wantAudio && cs.rnnoiseEnabled && rawStream.getAudioTracks().length > 0) {
          noisePipelineRef.current?.dispose();
          const pipeline = await attachAudioWorkletNoiseSuppression(rawStream, true);
          noisePipelineRef.current = pipeline;
          stream = pipeline.stream;
        }
        if (cs.pushToTalk) {
          stream.getAudioTracks().forEach((t) => (t.enabled = false));
          setMicOn(false);
        }
        return stream;
      };

      try {
        const rawStream = await navigator.mediaDevices.getUserMedia({
          audio: audioConstraint,
          video: wantVideo ? makeVideoConstraint(cs.cameraResolution, requestedFps) : false,
        });
        const stream = await finalizeAcquiredStream(rawStream);
        logAcquiredMedia(stream);
        return stream;
      } catch (primaryError) {
        logger.warn("MEDIA", "Primary getUserMedia profile failed", (primaryError as Error).message);
        const errorName = (primaryError as DOMException)?.name;
        const mayRetryVideo = wantVideo && !["NotAllowedError", "SecurityError", "NotFoundError"].includes(errorName);
        if (mayRetryVideo) {
          const fallbackProfiles = getVideoCaptureFallbackProfiles(cs.cameraResolution, requestedFps);

          for (const profile of fallbackProfiles) {
            try {
              const rawFallback = await navigator.mediaDevices.getUserMedia({
                audio: audioConstraint,
                video: makeVideoConstraint(profile.resolution, profile.fps),
              });
              const stream = await finalizeAcquiredStream(rawFallback);
              logger.warn("MEDIA", "Camera started with a lower fallback profile", {
                requested: { resolution: cs.cameraResolution, frameRate: requestedFps },
                fallback: profile,
              });
              logAcquiredMedia(stream, profile);
              return stream;
            } catch (fallbackError) {
              logger.debug(
                "MEDIA",
                `Camera fallback ${profile.resolution}@${profile.fps} failed`,
                (fallbackError as Error).message,
              );
            }
          }
        }

        if (wantVideo && wantAudio) {
          try {
            const rawAudioOnly = await navigator.mediaDevices.getUserMedia({ audio: audioConstraint, video: false });
            const audioOnly = await finalizeAcquiredStream(rawAudioOnly);
            setCallError("Камера недоступна — подключено только аудио.");
            setCamOn(false);
            logAcquiredMedia(audioOnly);
            return audioOnly;
          } catch (audioError) {
            logger.warn("MEDIA", "Audio-only fallback failed", (audioError as Error).message);
          }
        }
        setCallError("Микрофон/камера недоступны — звонок в режиме прослушивания.");
        setMicOn(false);
        setCamOn(false);
        return null;
      }
    },
    [clientSettingsRef, setCallError, setCamOn, setMicOn],
  );

  const pruneInactiveRemoteStreams = useCallback((pc: RTCPeerConnection) => {
    const activeTrackIds = new Set<string>();
    for (const tr of pc.getTransceivers()) {
      const dir = tr.currentDirection || tr.direction;
      if (dir !== "inactive" && dir !== "stopped" && tr.receiver.track && tr.receiver.track.readyState === "live") {
        activeTrackIds.add(tr.receiver.track.id);
      }
    }
    setRemoteStreams((prev) =>
      prev
        .map((s) => ({
          id: s.id,
          stream: new MediaStream(s.stream.getTracks().filter((t) => activeTrackIds.has(t.id))),
        }))
        .filter((s) => s.stream.getTracks().length > 0),
    );
  }, []);

  const initPeerConnection = useCallback(async (assignPrimary = true) => {
    let iceServers: RTCIceServer[] = [
      { urls: "stun:stun.l.google.com:19302" },
      { urls: "stun:stun1.l.google.com:19302" },
      { urls: "stun:stun.cloudflare.com:3478" },
    ];
    try {
      const turn = (await apiFetch("/api/turn")) as { uris?: string[]; username?: string; credential?: string };
      if (turn.uris?.length) {
        iceServers = [
          turn.username
            ? { urls: turn.uris, username: turn.username, credential: turn.credential }
            : { urls: turn.uris },
          { urls: "stun:stun.l.google.com:19302" },
          { urls: "stun:stun.cloudflare.com:3478" },
        ];
      }
    } catch {}
    const pc = new RTCPeerConnection({
      iceServers,
      bundlePolicy: "max-bundle",
      rtcpMuxPolicy: "require",
      iceCandidatePoolSize: 4,
      ...(mediaE2EEForCallRef.current ? { encodedInsertableStreams: true } : {}),
    } as RTCConfiguration);
    setIceState(pc.iceConnectionState);
    const scheduleIceRestart = (delayMs: number) => {
      if (iceRestartTimerRef.current) return;
      iceRestartTimerRef.current = setTimeout(() => {
        iceRestartTimerRef.current = null;
        if (
          pcRef.current !== pc ||
          (pc.iceConnectionState !== "disconnected" &&
            pc.iceConnectionState !== "failed" &&
            pc.connectionState !== "failed")
        ) {
          return;
        }
        const attempt = iceRestartAttemptsRef.current + 1;
        if (attempt > 4) {
          if (!sfuRoomIdRef.current && peerUserIdRef.current) {
            const lostPeer: DisconnectedCallPeer = {
              userId: peerUserIdRef.current,
              video: camOnRef.current,
              mediaE2EE: mediaE2EEForCallRef.current,
              reason: "ice_failed",
            };
            setDisconnectedCallPeer(lostPeer);
            cleanupCall(false, { preserveReconnect: true });
            setCallError("Соединение P2P потеряно после обрыва сети. Нажмите «Переподключиться», чтобы возобновить звонок.");
          }
          return;
        }
        iceRestartAttemptsRef.current = attempt;
        void attemptIceRestart(pc, (offer) =>
          sendSdpRenegotiationOffer(offer, camOnRef.current || screenOnRef.current),
        )
          .then((result) => {
            if (result === "retry") {
              scheduleIceRestart(1500);
            } else if (result === "sent") {
              // Follow up in 4s if ICE is still disconnected/failed after sending the restart offer.
              scheduleIceRestart(4000);
            }
          })
          .catch((error: unknown) => {
            logger.warn(
              "RTC",
              "ICE restart attempt failed; retrying",
              error instanceof Error ? error.message : String(error),
            );
            scheduleIceRestart(2000);
          });
      }, delayMs);
    };
    pc.oniceconnectionstatechange = () => {
      const st = pc.iceConnectionState;
      setIceState(st);
      logger.debug("RTC", `ICE state changed: ${st}`);
      if (st === "connected" || st === "completed") {
        sfuRejoinAttemptsRef.current = 0;
        iceRestartAttemptsRef.current = 0;
        if (sfuRejoinTimerRef.current) {
          clearTimeout(sfuRejoinTimerRef.current);
          sfuRejoinTimerRef.current = null;
        }
        if (iceRestartTimerRef.current) {
          clearTimeout(iceRestartTimerRef.current);
          iceRestartTimerRef.current = null;
        }
      } else if (st === "disconnected" || st === "failed") {
        logger.warn("RTC", `ICE ${st}, scheduling restart`);
        scheduleIceRestart(st === "failed" ? 400 : 2500);
      }
    };
    pc.onconnectionstatechange = () => {
      const cs = pc.connectionState;
      if (cs === "connected") {
        iceRestartAttemptsRef.current = 0;
      } else if (cs === "failed") {
        logger.warn("RTC", "PeerConnection state failed, scheduling ICE restart");
        scheduleIceRestart(400);
      }
    };
    pc.onicecandidate = (ev) => {
      if (ev.candidate) {
        logger.verbose("RTC", "Sending local ICE candidate", { type: ev.candidate.type, protocol: ev.candidate.protocol });
        sendEncryptedSignal({
          kind: "ice.candidate",
          candidate: ev.candidate.candidate,
          sdpMid: ev.candidate.sdpMid,
          sdpMLineIndex: ev.candidate.sdpMLineIndex,
        });
      }
    };
    pc.ontrack = (ev) => {
      try {
        attachMediaE2EE(ev.receiver, "decode");
      } catch {
        return;
      }
      if (clientSettingsRef.current.experimentalStreamBoost && ev.track.kind === "video") {
        try {
          const rx = ev.receiver as RTCRtpReceiver & { playoutDelayHint?: number; jitterBufferTarget?: number };
          if ("playoutDelayHint" in rx) rx.playoutDelayHint = 0;
          if ("jitterBufferTarget" in rx) rx.jitterBufferTarget = 0;
        } catch {}
      }
      const rawStream = ev.streams[0] || new MediaStream([ev.track]);
      const syncStream = () => {
        const liveTracks = rawStream.getTracks().filter((t) => t.readyState === "live");
        if (liveTracks.length === 0) {
          setRemoteStreams((prev) => prev.filter((s) => s.id !== rawStream.id));
        } else {
          const nextIdsKey = liveTracks
            .map((t) => t.id)
            .sort()
            .join("|");
          setRemoteStreams((prev) => {
            const existing = prev.find((s) => s.id === rawStream.id);
            if (existing) {
              const prevIdsKey = existing.stream
                .getTracks()
                .filter((t) => t.readyState === "live")
                .map((t) => t.id)
                .sort()
                .join("|");
              // HC-01 fix: preserve stable MediaStream object when track membership is unchanged
              // so onunmute never resets <audio>.srcObject mid-playback.
              if (prevIdsKey === nextIdsKey) return prev;
              const fresh = new MediaStream(liveTracks);
              return prev.map((s) => (s.id === rawStream.id ? { id: rawStream.id, stream: fresh } : s));
            }
            return [...prev, { id: rawStream.id, stream: new MediaStream(liveTracks) }];
          });
        }
      };
      syncStream();
      rawStream.onaddtrack = syncStream;
      rawStream.onremovetrack = syncStream;
      ev.track.onunmute = syncStream;
      ev.track.onended = syncStream;
    };
    pc.ondatachannel = (ev) => {
      if (ev.channel.label === "files") {
        fileDcRef.current = ev.channel;
        setupFileDataChannel(ev.channel);
      }
    };
    if (assignPrimary) {
      pcRef.current = pc;
    }
    return pc;
  }, [
    apiFetch,
    attachMediaE2EE,
    cleanupCall,
    clientSettingsRef,
    fileDcRef,
    sendEncryptedSignal,
    sendSdpRenegotiationOffer,
    setCallError,
    setupFileDataChannel,
  ]);

  const acceptCall = useCallback(
    async (video: boolean, autoEnableE2EE = false) => {
      const call = incomingCallRef.current;
      if (!call || callBusyRef.current) return;
      if (rejectedCallIdsRef.current.has(call.callId)) {
        soundManager.stopRingtone();
        setIncomingCall(null);
        return;
      }
      void soundManager.unlockAudioContext();
      const incomingDecision = evaluateIncomingMediaE2EE(
        clientSettingsRef.current.mediaE2EE,
        call.mediaE2EE,
        call.mediaE2EEVersion,
        supportsWebRTCEncodedTransform(),
      );
      let effectiveMediaE2EE = false;
      if (incomingDecision.status === "accept") {
        effectiveMediaE2EE = incomingDecision.enabled;
      } else if (incomingDecision.status === "prompt_enable") {
        if (!autoEnableE2EE) {
          rejectedCallIdsRef.current.add(call.callId);
          soundManager.stopRingtone();
          sendEncryptedSignal({ kind: "call.reject", reason: "media_e2ee_unsupported" }, call.callId, call.fromUserId);
          setIncomingCall(null);
          if (!pcRef.current && !activeVoiceChannelIdRef.current && !sfuRoomIdRef.current) {
            setCallStatus("idle");
          }
          setCallError(describeMediaE2EERejection("peer_requires_disabled_feature"));
          return;
        }
        // Automatically enable Media E2EE v4 locally when the user accepts an encrypted incoming call.
        effectiveMediaE2EE = true;
        clientSettingsRef.current = { ...clientSettingsRef.current, mediaE2EE: true };
        setClientSettings((prev) => (prev.mediaE2EE ? prev : { ...prev, mediaE2EE: true }));
      } else {
        rejectedCallIdsRef.current.add(call.callId);
        soundManager.stopRingtone();
        sendEncryptedSignal({ kind: "call.reject", reason: "media_e2ee_unsupported" }, call.callId, call.fromUserId);
        setIncomingCall(null);
        if (!pcRef.current && !activeVoiceChannelIdRef.current && !sfuRoomIdRef.current) {
          setCallStatus("idle");
        }
        setCallError(describeMediaE2EERejection(incomingDecision.reason));
        return;
      }

      // Single Active Call/Voice Rule: accepting a new P2P call cleanly disconnects any active voice room
      // OR any prior P2P call first before establishing the new call.
      const wasVoiceRoom = Boolean(activeVoiceChannelIdRef.current || sfuRoomIdRef.current);
      const wasActiveP2P = Boolean(!wasVoiceRoom && (pcRef.current || callIdRef.current));
      if (wasVoiceRoom || wasActiveP2P) {
        cleanupCall(true);
        showVoiceNotice(
          wasVoiceRoom
            ? "Вы вышли из голосовой комнаты для прямого P2P-звонка"
            : "Предыдущий P2P-звонок завершён; переключение на новый вызов",
        );
      }

      mediaE2EEForCallRef.current = effectiveMediaE2EE;
      activeP2PMediaKeyEpochRef.current = effectiveMediaE2EE
        ? call.mediaKeyEpoch ?? currentRoomKey?.epoch ?? null
        : null;
      callBusyRef.current = true;
      const gen = ++callGenRef.current;
      setCallError(null);
      setDisconnectedCallPeer(null);
      soundManager.stopRingtone();
      callIdRef.current = call.callId;
      peerUserIdRef.current = call.fromUserId;
      peerDeviceIdRef.current = call.fromDeviceId || null;
      setIncomingCall(null);
      setCallStatus("connected");
      setCallConnectedAt(Date.now());
      setMicOn(true);
      setCamOn(video);

      // Notify any other devices logged in as the same user so they stop ringing / close duplicate calls.
      sendWsEvent(wsRef.current, "call.claimed", { call_id: call.callId });

      try {
        const pc = await initPeerConnection();
        if (gen !== callGenRef.current) {
          pc.close();
          return;
        }
        const stream = await acquireLocalMedia(true, video);
        if (gen !== callGenRef.current || callIdRef.current !== call.callId) {
          stream?.getTracks().forEach((t) => t.stop());
          pc.close();
          return;
        }
        await pc.setRemoteDescription({ type: call.sdpType, sdp: call.sdp });
        applyE2EEPreferencesToVideoTransceivers(pc);
        await flushPendingIce(pc, call.callId);

        if (stream && stream.getTracks().length > 0) {
          setLocalStream(stream);
          for (const t of stream.getTracks()) {
            const s = pc.addTrack(t, stream);
            attachMediaE2EE(s, "encode");
            if (t.kind === "video") camSenderRef.current = s;
            await applySenderPreferences(pc, s, t.kind as "audio" | "video", false);
          }
        }
        const answer = await pc.createAnswer();
        if (gen !== callGenRef.current) return;
        await pc.setLocalDescription(answer);
        sendEncryptedSignal(
          { kind: "call.answer", sdp: answer.sdp, sdpType: answer.type },
          call.callId,
          call.fromUserId,
          call.fromDeviceId || undefined,
        );
        if (clientSettingsRef.current.callSounds) {
          soundManager.playCallConnected();
        }
      } catch (e) {
        cleanupCall(true);
        setCallError((e as Error).message || "Ошибка принятия звонка");
      } finally {
        callBusyRef.current = false;
      }
    },
    [
      acquireLocalMedia,
      applyE2EEPreferencesToVideoTransceivers,
      applySenderPreferences,
      attachMediaE2EE,
      cleanupCall,
      clientSettingsRef,
      currentRoomKey,
      flushPendingIce,
      initPeerConnection,
      sendEncryptedSignal,
      setCallError,
      setCamOn,
      setClientSettings,
      setMicOn,
      showVoiceNotice,
      wsRef,
    ],
  );

  const rejectCall = useCallback(() => {
    const call = incomingCallRef.current;
    if (!call) return;
    rejectedCallIdsRef.current.add(call.callId);
    soundManager.stopRingtone();
    sendEncryptedSignal({ kind: "call.reject" }, call.callId, call.fromUserId, call.fromDeviceId || undefined);
    delete pendingIceRef.current[call.callId];
    setIncomingCall(null);
    // Never interrupt an active P2P call or voice room when declining a 2nd incoming call!
    if (!pcRef.current && !activeVoiceChannelIdRef.current && !sfuRoomIdRef.current) {
      setCallStatus("idle");
    }
  }, [sendEncryptedSignal]);

  const startCall = useCallback(
    async (targetUserId: string, video: boolean) => {
      setCallError(null);
      setDisconnectedCallPeer(null);
      void soundManager.unlockAudioContext();
      if (callBusyRef.current) return;
      if (clientSettingsRef.current.mediaE2EE && !supportsWebRTCEncodedTransform()) {
        setCallError("Media E2EE v4 включено в настройках, но этот браузер не поддерживает WebRTC Encoded Transform.");
        return;
      }
      if (incomingCallRef.current && incomingCallRef.current.fromUserId === targetUserId) {
        await acceptCall(video, Boolean(incomingCallRef.current.requiresE2EEEnable));
        return;
      }
      if (!wsRef.current || wsRef.current.readyState !== WebSocket.OPEN) {
        setCallError("Нет соединения с сервером (WebSocket отключён).");
        return;
      }
      if (!currentRoomKey) {
        setCallError("Нет ключа комнаты E2EE для шифрования звонка.");
        return;
      }
      // Single Active Call/Voice Rule: placing a new P2P call cleanly exits any active voice room or prior P2P call.
      const wasVoiceRoom = Boolean(activeVoiceChannelIdRef.current || sfuRoomIdRef.current);
      const wasActiveP2P = Boolean(!wasVoiceRoom && (pcRef.current || callIdRef.current));
      if (wasVoiceRoom || wasActiveP2P) {
        cleanupCall(true);
        if (wasVoiceRoom) {
          showVoiceNotice("Вы вышли из голосовой комнаты для прямого P2P-звонка");
        }
      }
      callBusyRef.current = true;
      mediaE2EEForCallRef.current = clientSettingsRef.current.mediaE2EE;
      activeP2PMediaKeyEpochRef.current = clientSettingsRef.current.mediaE2EE
        ? currentRoomKey?.epoch ?? null
        : null;
      const gen = ++callGenRef.current;
      const cid = safeUUID();
      callIdRef.current = cid;
      peerUserIdRef.current = targetUserId;
      peerDeviceIdRef.current = null;
      setCallStatus("calling");
      setMicOn(true);
      setCamOn(video);
      sendWsEvent(wsRef.current, "call.claimed", { call_id: cid });

      try {
        const pc = await initPeerConnection();
        if (gen !== callGenRef.current) {
          pc.close();
          return;
        }
        const stream = await acquireLocalMedia(true, video);
        if (gen !== callGenRef.current || callIdRef.current !== cid) {
          stream?.getTracks().forEach((t) => t.stop());
          pc.close();
          return;
        }
        if (stream && stream.getTracks().length > 0) {
          setLocalStream(stream);
          for (const t of stream.getTracks()) {
            const s = pc.addTrack(t, stream);
            attachMediaE2EE(s, "encode");
            if (t.kind === "video") camSenderRef.current = s;
            await applySenderPreferences(pc, s, t.kind as "audio" | "video", false);
          }
        } else {
          pc.addTransceiver("audio", { direction: "recvonly" });
          if (video) {
            const videoTransceiver = pc.addTransceiver("video", { direction: "recvonly" });
            applyMediaE2EEVideoCodecPreferences(videoTransceiver);
          }
        }
        if (video && stream?.getVideoTracks().length === 0 && stream?.getAudioTracks().length) {
          const videoTransceiver = pc.addTransceiver("video", { direction: "recvonly" });
          applyMediaE2EEVideoCodecPreferences(videoTransceiver);
        }
        fileDcRef.current = pc.createDataChannel("files", { ordered: true });
        setupFileDataChannel(fileDcRef.current);

        const offer = await pc.createOffer();
        if (gen !== callGenRef.current) return;
        await pc.setLocalDescription(offer);
        const sent = sendEncryptedSignal({ kind: "call.offer", sdp: offer.sdp, sdpType: offer.type, video });
        if (!sent) {
          throw new Error("Не удалось отправить сигнал вызова");
        }
        if (clientSettingsRef.current.callSounds) {
          soundManager.startOutgoingRingtone();
        }
      } catch (e) {
        cleanupCall(false);
        setCallError((e as Error).message || "Ошибка запуска звонка");
      } finally {
        callBusyRef.current = false;
      }
    },
    [
      acceptCall,
      acquireLocalMedia,
      applyMediaE2EEVideoCodecPreferences,
      applySenderPreferences,
      attachMediaE2EE,
      cleanupCall,
      clientSettingsRef,
      currentRoomKey,
      fileDcRef,
      initPeerConnection,
      sendEncryptedSignal,
      setCallError,
      setCamOn,
      setMicOn,
      setupFileDataChannel,
      wsRef,
    ],
  );

  const toggleMic = useCallback(() => {
    const next = !micOn;
    setMicOn(next);
    localStream?.getAudioTracks().forEach((t) => (t.enabled = next));
    if (clientSettingsRef.current.callSounds) {
      if (next) soundManager.playMicUnmute();
      else soundManager.playMicMute();
    }
    if (callStatusRef.current === "connected") {
      if (activeVoiceChannelIdRef.current) {
        syncVoiceState({ muted: !next, speaking: next ? localSpeakingRef.current : false });
      } else {
        sendEncryptedSignal({ kind: "media.state", mic: next });
      }
    }
  }, [clientSettingsRef, localStream, micOn, sendEncryptedSignal, setMicOn, syncVoiceState]);

  const toggleDeafen = useCallback(() => {
    const next = !deafenedRef.current;
    deafenedRef.current = next;
    setDeafenedState(next);
    if (next && micOnRef.current) {
      setMicOn(false);
      localStreamRef.current?.getAudioTracks().forEach((t) => (t.enabled = false));
    }
    if (activeVoiceChannelIdRef.current) {
      syncVoiceState({ deafened: next, muted: next ? true : !micOnRef.current });
    }
  }, [setMicOn, syncVoiceState]);

  const saveCallDeviceSetting = useCallback(
    (next: ClientSettings) => {
      clientSettingsRef.current = next;
      setClientSettings(next);
      try {
        localStorage.setItem("hc_client_settings", JSON.stringify(next));
      } catch {
        setCallError("Устройство выбрано только до закрытия страницы: не удалось сохранить настройку локально.");
      }
    },
    [clientSettingsRef, setCallError, setClientSettings],
  );

  const changeCallInputDevice = useCallback(
    async (kind: "audioinput" | "videoinput", deviceId: string) => {
      const settingKey = kind === "audioinput" ? "audioInputId" : "videoInputId";
      const currentSettings = clientSettingsRef.current;
      if (currentSettings[settingKey] === deviceId) return;

      if (callInputSwitchRef.current[kind]) {
        setCallError("Подождите завершения текущего переключения устройства.");
        return;
      }

      const pc = pcRef.current;
      const stream = localStream;
      const mediaKind = kind === "audioinput" ? "audio" : "video";
      const previousTracks = (stream?.getTracks() ?? []).filter(
        (track) => track.kind === mediaKind && track.readyState === "live",
      );
      const activePeerConnections = [
        ...(pc ? [pc] : []),
        ...Array.from(extraPeersRef.current.values(), (peer) => peer.pc),
      ];
      const hasActiveSender = previousTracks.some((track) =>
        activePeerConnections.some(
          (peer) => peer.connectionState !== "closed" && peer.getSenders().some((sender) => sender.track === track),
        ),
      );

      if (!pc || !stream || previousTracks.length === 0 || !hasActiveSender) {
        saveCallDeviceSetting({ ...clientSettingsRef.current, [settingKey]: deviceId });
        return;
      }

      callInputSwitchRef.current[kind] = true;
      let replacement: MediaStreamTrack | undefined;
      try {
        const captureSettings = { ...currentSettings, [settingKey]: deviceId };
        const media =
          kind === "audioinput"
            ? await navigator.mediaDevices.getUserMedia({
                audio: {
                  ...(deviceId ? { deviceId: { exact: deviceId } } : {}),
                  echoCancellation: captureSettings.echoCancellation,
                  noiseSuppression: captureSettings.noiseSuppression,
                  autoGainControl: captureSettings.autoGainControl,
                  channelCount: captureSettings.stereoAudio ? 2 : 1,
                  sampleRate: 48000,
                },
                video: false,
              })
            : await navigator.mediaDevices.getUserMedia({
                audio: false,
                video: {
                  ...(deviceId
                    ? { deviceId: { exact: deviceId } }
                    : /Android|iPhone|iPad|iPod/i.test(navigator.userAgent)
                      ? { facingMode: { ideal: "user" } }
                      : {}),
                  ...buildVideoCaptureConstraints(captureSettings.cameraResolution, Number(captureSettings.cameraFps)),
                },
              });
        replacement = media.getTracks()[0];
        if (!replacement || replacement.kind !== mediaKind) {
          throw new Error("Устройство не предоставило медиапоток нужного типа.");
        }

        const referenceTrack =
          kind === "audioinput"
            ? pc.getSenders().find((sender) => sender.track?.kind === "audio" && previousTracks.includes(sender.track))
                ?.track ?? previousTracks[0]
            : camSenderRef.current?.track && previousTracks.includes(camSenderRef.current.track)
              ? camSenderRef.current.track
              : previousTracks[0];
        replacement.enabled = kind === "audioinput" ? micOnRef.current : camOnRef.current;
        if (kind === "videoinput" && "contentHint" in referenceTrack && "contentHint" in replacement) {
          (replacement as MediaStreamTrack & { contentHint: string }).contentHint = (
            referenceTrack as MediaStreamTrack & { contentHint: string }
          ).contentHint;
        }

        const stillActiveTracks = previousTracks.filter(
          (track) => track.readyState === "live" && stream.getTracks().includes(track),
        );
        if (pcRef.current !== pc || stillActiveTracks.length === 0) {
          replacement.stop();
          return;
        }

        const currentPeerConnections = [pc, ...Array.from(extraPeersRef.current.values(), (peer) => peer.pc)];
        let replacedSenders = await replaceMediaTrackAcrossPeerConnections(
          currentPeerConnections,
          stillActiveTracks,
          replacement,
        );
        if (pcRef.current !== pc) {
          replacement.stop();
          return;
        }

        const latestPeerConnections = [pc, ...Array.from(extraPeersRef.current.values(), (peer) => peer.pc)];
        const tracksStillSent = stillActiveTracks.filter((track) =>
          latestPeerConnections.some(
            (peer) => peer.connectionState !== "closed" && peer.getSenders().some((sender) => sender.track === track),
          ),
        );
        if (tracksStillSent.length > 0) {
          replacedSenders += await replaceMediaTrackAcrossPeerConnections(
            latestPeerConnections,
            tracksStillSent,
            replacement,
          );
        }
        if (pcRef.current !== pc) {
          replacement.stop();
          return;
        }

        const unresolvedTracks = stillActiveTracks.filter((track) =>
          latestPeerConnections.some(
            (peer) => peer.connectionState !== "closed" && peer.getSenders().some((sender) => sender.track === track),
          ),
        );
        if (unresolvedTracks.length > 0) {
          throw new MediaTrackReplacementError(
            new Error("A mesh peer retained the previous media track during device switching."),
            [],
          );
        }
        if (replacedSenders === 0) {
          replacement.stop();
          return;
        }

        replacement.enabled = kind === "audioinput" ? micOnRef.current : camOnRef.current;

        for (const previousTrack of stillActiveTracks) {
          if (stream.getTracks().includes(previousTrack)) stream.removeTrack(previousTrack);
          previousTrack.stop();
        }
        stream.addTrack(replacement);
        setLocalStream(new MediaStream(stream.getTracks()));
        saveCallDeviceSetting({ ...clientSettingsRef.current, [settingKey]: deviceId });
      } catch (error) {
        if (error instanceof MediaTrackReplacementError && replacement) {
          logger.warn("MEDIA", "Call input switch only partially rolled back; ending call", {
            kind,
            rollbackErrors: error.rollbackErrors.length,
          });
          cleanupCall(true);
          replacement.stop();
          setCallError(
            "Не удалось безопасно переключить устройство для всех участников. Звонок завершён; переподключитесь и повторите попытку.",
          );
          return;
        }

        replacement?.stop();
        const deviceName = kind === "audioinput" ? "микрофон" : "камеру";
        logger.warn(
          "MEDIA",
          `Could not switch call ${deviceName}`,
          error instanceof Error ? error.message : String(error),
        );
        setCallError(
          `Не удалось переключить ${deviceName}; текущий медиапоток оставлен без изменений. Проверьте разрешение браузера и доступность устройства.`,
        );
      } finally {
        callInputSwitchRef.current[kind] = false;
      }
    },
    [cleanupCall, clientSettingsRef, localStream, saveCallDeviceSetting, setCallError],
  );

  const toggleCam = useCallback(async () => {
    if (callInputSwitchRef.current.videoinput) {
      setCallError("Подождите завершения текущего переключения камеры.");
      return;
    }
    const next = !camOn;
    setCamOn(next);
    if (!localStream || !pcRef.current) return;
    if (!next) {
      for (const t of localStream.getVideoTracks()) {
        t.stop();
        localStream.removeTrack(t);
      }
      if (camSenderRef.current) {
        try {
          pcRef.current.removeTrack(camSenderRef.current);
        } catch {}
        camSenderRef.current = null;
      }
      setLocalStream(new MediaStream(localStream.getTracks()));
      if (activeVoiceChannelIdRef.current) {
        syncVoiceState({ camOn: false });
      } else {
        sendEncryptedSignal({ kind: "media.state", cam: false });
      }
      const offer = await pcRef.current.createOffer();
      await pcRef.current.setLocalDescription(offer);
      sendSdpRenegotiationOffer(offer, screenOn);
    } else {
      try {
        const vidId = clientSettingsRef.current.videoInputId;
        const isMobileMedia =
          typeof navigator !== "undefined" && /Android|iPhone|iPad|iPod/i.test(navigator.userAgent);
        const cam = await navigator.mediaDevices.getUserMedia({
          video: isMobileMedia
            ? { facingMode: "user", width: { ideal: 640 }, height: { ideal: 480 }, frameRate: { ideal: 24, max: 30 } }
            : vidId
              ? { deviceId: { ideal: vidId } }
              : true,
          audio: false,
        });
        const vt = cam.getVideoTracks()[0];
        localStream.addTrack(vt);
        camSenderRef.current = pcRef.current.addTrack(vt, localStream);
        attachMediaE2EE(camSenderRef.current, "encode");
        await applySenderPreferences(pcRef.current, camSenderRef.current, "video", false);
        setLocalStream(new MediaStream(localStream.getTracks()));
        if (activeVoiceChannelIdRef.current) {
          syncVoiceState({ camOn: true });
        } else {
          sendEncryptedSignal({ kind: "media.state", cam: true });
        }
        const offer = await pcRef.current.createOffer();
        await pcRef.current.setLocalDescription(offer);
        sendSdpRenegotiationOffer(offer, true);
      } catch {
        setCamOn(false);
        setCallError("Не удалось включить камеру.");
      }
    }
  }, [
    applySenderPreferences,
    attachMediaE2EE,
    camOn,
    clientSettingsRef,
    localStream,
    screenOn,
    sendEncryptedSignal,
    sendSdpRenegotiationOffer,
    setCallError,
    setCamOn,
    syncVoiceState,
  ]);

  const stopScreenShare = useCallback(async () => {
    const pc = pcRef.current;
    const oldStream = screenStreamRef.current;
    const oldId = oldStream?.id;
    if (screenSenderRef.current && pc) {
      try {
        pc.removeTrack(screenSenderRef.current);
      } catch {}
      screenSenderRef.current = null;
    }
    if (screenAudioSenderRef.current && pc) {
      try {
        pc.removeTrack(screenAudioSenderRef.current);
      } catch {}
      screenAudioSenderRef.current = null;
    }
    oldStream?.getTracks().forEach((t) => {
      t.onended = null;
      t.stop();
    });
    screenStreamRef.current = null;
    screenAudioSenderRef.current = null;
    screenOnRef.current = false;
    setScreenStream(null);
    setScreenOn(false);
    if (activeVoiceChannelIdRef.current) {
      syncVoiceState({ screenOn: false });
    } else if (!sendEncryptedSignal({ kind: "media.state", screen: false, stream_id: oldId })) {
      setCallError("Состояние трансляции не удалось синхронизировать: сигнализация временно недоступна.");
    }
    if (pc && pc.signalingState === "stable") {
      try {
        const offer = await pc.createOffer();
        await pc.setLocalDescription(offer);
        if (!sendSdpRenegotiationOffer(offer, camOn)) {
          try {
            await pc.setLocalDescription({ type: "rollback" });
          } catch {}
          setCallError("Не удалось согласовать остановку трансляции: сигнализация временно недоступна.");
        }
      } catch (error) {
        logger.warn("RTC", "Screen-share stop renegotiation failed", (error as Error).message);
      }
    }
  }, [camOn, sendEncryptedSignal, sendSdpRenegotiationOffer, setCallError, syncVoiceState]);

  const toggleScreenShare = useCallback(async () => {
    const pc = pcRef.current;
    if (!pc) return;
    if (screenOnRef.current || screenStreamRef.current) {
      await stopScreenShare();
      return;
    }
    try {
      const cs = clientSettingsRef.current;
      const fps = Number(cs.screenFps) || 60;
      const videoConstraints = buildVideoCaptureConstraints(cs.screenResolution, fps);
      const scr = await navigator.mediaDevices.getDisplayMedia({
        video: videoConstraints,
        audio: cs.screenAudio,
      });
      screenStreamRef.current = scr;
      screenOnRef.current = true;
      setScreenStream(scr);
      setScreenOn(true);
      const track = scr.getVideoTracks()[0];
      if (!track) throw new Error("Браузер не вернул видеодорожку захвата экрана.");
      if ("contentHint" in track) {
        track.contentHint = cs.degradationPreference === "maintain-resolution" ? "detail" : "motion";
      }
      const sender = pc.addTrack(track, scr);
      attachMediaE2EE(sender, "encode");
      screenSenderRef.current = sender;
      await applySenderPreferences(pc, sender, "video", true);
      const scrAudio = scr.getAudioTracks()[0];
      if (scrAudio) {
        try {
          await scrAudio.applyConstraints({
            echoCancellation: false,
            noiseSuppression: false,
            autoGainControl: false,
            channelCount: 2,
          });
        } catch {}
        screenAudioSenderRef.current = pc.addTrack(scrAudio, scr);
        attachMediaE2EE(screenAudioSenderRef.current, "encode");
        await applySenderPreferences(pc, screenAudioSenderRef.current, "audio", true);
      }
      track.onended = () => {
        stopScreenShare().catch(() => {});
      };
      const offer = await pc.createOffer();
      const maxBitrateKbps = Number(cs.screenBitrateKbps) || 15000;
      const cappedSdp = setSdpMaxBitrate(offer.sdp || "", MAX_SCREEN_BITRATE_KBPS);
      await pc.setLocalDescription({ type: offer.type, sdp: cappedSdp });
      if (activeVoiceChannelIdRef.current) {
        syncVoiceState({ screenOn: true });
      }
      if (!sendSdpRenegotiationOffer({ type: offer.type, sdp: cappedSdp }, true)) {
        throw new Error("Не удалось отправить обновлённое SDP для трансляции экрана.");
      }
      const actual = track.getSettings();
      logger.info("MEDIA", "Screen share started", {
        requested: { resolution: cs.screenResolution, frameRate: fps, maxBitrateKbps },
        actual: { width: actual.width ?? null, height: actual.height ?? null, frameRate: actual.frameRate ?? null },
        codecPreference: cs.videoCodec,
        degradationPreference: cs.degradationPreference,
      });
    } catch (error) {
      const currentPc = pcRef.current;
      if (currentPc?.signalingState === "have-local-offer") {
        try {
          await currentPc.setLocalDescription({ type: "rollback" });
        } catch {}
      }
      try {
        if (screenStreamRef.current) await stopScreenShare();
      } catch {}
      const errorName = (error as DOMException)?.name;
      if (errorName !== "NotAllowedError" && errorName !== "AbortError") {
        setCallError(`Не удалось запустить трансляцию экрана: ${(error as Error).message || "неизвестная ошибка"}`);
      }
    }
  }, [
    applySenderPreferences,
    attachMediaE2EE,
    clientSettingsRef,
    sendSdpRenegotiationOffer,
    setCallError,
    stopScreenShare,
    syncVoiceState,
  ]);

  const restartIce = useCallback(async () => {
    const pc = pcRef.current;
    if (!pc) return;
    try {
      pc.restartIce();
      const offer = await pc.createOffer({ iceRestart: true });
      await pc.setLocalDescription(offer);
      sendSdpRenegotiationOffer(offer, camOn || screenOnRef.current);
    } catch {}
  }, [camOn, sendSdpRenegotiationOffer]);

  const createDataOnlyPeerConnection = useCallback(async () => {
    let iceServers: RTCIceServer[] = [
      { urls: "stun:stun.l.google.com:19302" },
      { urls: "stun:stun1.l.google.com:19302" },
    ];
    try {
      const turn = (await apiFetch("/api/turn")) as { uris?: string[]; username?: string; credential?: string };
      if (turn.uris?.length) {
        iceServers = [
          turn.username
            ? { urls: turn.uris, username: turn.username, credential: turn.credential }
            : { urls: turn.uris },
          { urls: "stun:stun.l.google.com:19302" },
        ];
      }
    } catch {}
    return new RTCPeerConnection({ iceServers, iceCandidatePoolSize: 2 });
  }, [apiFetch]);

  const closeGroupP2PFileChannel = useCallback(
    (notify: boolean, reason?: string) => {
      const target = fileP2PTargetRef.current;
      if (notify && target) {
        sendEncryptedSignal({ kind: "file.p2p.close" }, target.callId, target.userId, target.deviceId);
      }
      if (fileP2PPcRef.current) {
        try {
          fileP2PPcRef.current.close();
        } catch {}
        fileP2PPcRef.current = null;
      }
      fileP2PTargetRef.current = null;
      fileP2PPendingIceRef.current = {};
      if (pendingFileP2PTimerRef.current) {
        clearTimeout(pendingFileP2PTimerRef.current);
        pendingFileP2PTimerRef.current = null;
      }
      if (pendingFileP2PConnectRef.current) {
        const pending = pendingFileP2PConnectRef.current;
        pendingFileP2PConnectRef.current = null;
        setPendingFileP2PConnect(null);
        if (notify) {
          sendEncryptedSignal({ kind: "file.p2p.close", reason: "call_ended" }, pending.callId, pending.fromUserId, pending.fromDeviceId);
        }
      }
      resetP2POnCallCleanup();
      if (reason) showVoiceNotice(reason);
    },
    [resetP2POnCallCleanup, sendEncryptedSignal, showVoiceNotice],
  );

  /**
   * Establishes a direct peer-to-peer RTCDataChannel("files") with a specific participant
   * in an active group voice room without disturbing the Go-SFU audio/video PeerConnection (HC-12).
   */
  const ensureGroupP2PFileChannel = useCallback(
    async (targetUserId: string, targetDeviceId: string): Promise<boolean> => {
      if (!targetUserId || !targetDeviceId) {
        setCallError("Выберите участника для прямой P2P передачи файла.");
        return false;
      }
      if (
        fileDcRef.current?.readyState === "open" &&
        fileP2PTargetRef.current?.deviceId === targetDeviceId
      ) {
        return true;
      }
      closeGroupP2PFileChannel(true);
      const transferCallId = `filep2p-${safeUUID()}`;
      const pc = await createDataOnlyPeerConnection();
      fileP2PPcRef.current = pc;
      fileP2PTargetRef.current = { callId: transferCallId, userId: targetUserId, deviceId: targetDeviceId };

      pc.onicecandidate = (ev) => {
        if (ev.candidate && fileP2PTargetRef.current?.callId === transferCallId) {
          sendEncryptedSignal(
            {
              kind: "file.p2p.ice",
              candidate: ev.candidate.candidate,
              sdpMid: ev.candidate.sdpMid,
              sdpMLineIndex: ev.candidate.sdpMLineIndex,
            },
            transferCallId,
            targetUserId,
            targetDeviceId,
          );
        }
      };
      pc.onconnectionstatechange = () => {
        if (
          fileP2PPcRef.current === pc &&
          (pc.connectionState === "failed" || pc.connectionState === "closed")
        ) {
          closeGroupP2PFileChannel(false);
        }
      };

      const dc = pc.createDataChannel("files", { ordered: true });
      fileDcRef.current = dc;
      setupFileDataChannel(dc);

      const openPromise = new Promise<boolean>((resolve) => {
        if (dc.readyState === "open") {
          resolve(true);
          return;
        }
        const timer = window.setTimeout(() => resolve(false), 35_000);
        const origOnOpen = dc.onopen;
        dc.onopen = (ev) => {
          window.clearTimeout(timer);
          if (typeof origOnOpen === "function") origOnOpen.call(dc, ev);
          resolve(true);
        };
        const origOnClose = dc.onclose;
        dc.onclose = (ev) => {
          window.clearTimeout(timer);
          if (typeof origOnClose === "function") origOnClose.call(dc, ev);
          resolve(false);
        };
      });

      const offer = await pc.createOffer();
      await pc.setLocalDescription(offer);
      const sent = sendEncryptedSignal(
        {
          kind: "file.p2p.offer",
          sdp: offer.sdp,
          sdpType: offer.type,
          voiceChannelId: activeVoiceChannelIdRef.current || "",
        },
        transferCallId,
        targetUserId,
        targetDeviceId,
      );
      if (!sent) {
        closeGroupP2PFileChannel(false);
        setCallError("Не удалось отправить P2P запрос на передачу файла.");
        return false;
      }

      const opened = await openPromise;
      if (!opened) {
        closeGroupP2PFileChannel(true);
        setCallError("Не удалось открыть прямой P2P канал с выбранным участником.");
        return false;
      }
      return true;
    },
    [
      closeGroupP2PFileChannel,
      createDataOnlyPeerConnection,
      fileDcRef,
      sendEncryptedSignal,
      setCallError,
      setupFileDataChannel,
    ],
  );

  const clearPendingFileP2PConnect = useCallback(
    (notifyPeer: boolean, reason = "rejected") => {
      if (pendingFileP2PTimerRef.current) {
        clearTimeout(pendingFileP2PTimerRef.current);
        pendingFileP2PTimerRef.current = null;
      }
      const pending = pendingFileP2PConnectRef.current;
      pendingFileP2PConnectRef.current = null;
      setPendingFileP2PConnect(null);
      if (pending) {
        delete fileP2PPendingIceRef.current[pending.callId];
        if (notifyPeer) {
          sendEncryptedSignal({ kind: "file.p2p.close", reason }, pending.callId, pending.fromUserId, pending.fromDeviceId);
        }
      }
    },
    [sendEncryptedSignal],
  );

  const acceptIncomingFileP2P = useCallback(async () => {
    const pending = pendingFileP2PConnectRef.current;
    if (!pending) return;
    if (pendingFileP2PTimerRef.current) {
      clearTimeout(pendingFileP2PTimerRef.current);
      pendingFileP2PTimerRef.current = null;
    }
    pendingFileP2PConnectRef.current = null;
    setPendingFileP2PConnect(null);

    // Re-verify all preconditions right before allocating RTCPeerConnection or gathering ICE.
    const inVoiceChan = activeVoiceChannelIdRef.current;
    const roomParticipants = inVoiceChan ? voiceRoomsRef.current[inVoiceChan] || [] : [];
    const check = validateIncomingFileP2POffer({
      activeVoiceChannelId: inVoiceChan,
      offeredVoiceChannelId: pending.voiceChannelId,
      hasActiveP2PCall: Boolean(pcRef.current && !sfuRoomIdRef.current),
      hasActiveFileP2P: Boolean(fileP2PPcRef.current),
      hasPendingFileP2P: false,
      fromUserId: pending.fromUserId,
      fromDeviceId: pending.fromDeviceId,
      voiceRoomParticipants: roomParticipants,
      sdp: pending.sdp,
    });
    if (!check.allowed) {
      delete fileP2PPendingIceRef.current[pending.callId];
      sendEncryptedSignal({ kind: "file.p2p.close", reason: check.reason }, pending.callId, pending.fromUserId, pending.fromDeviceId);
      return;
    }

    try {
      const fpc = await createDataOnlyPeerConnection();
      fileP2PPcRef.current = fpc;
      fileP2PTargetRef.current = {
        callId: pending.callId,
        userId: pending.fromUserId,
        deviceId: pending.fromDeviceId,
      };
      fpc.onicecandidate = (ev) => {
        if (ev.candidate && fileP2PTargetRef.current?.callId === pending.callId) {
          sendEncryptedSignal(
            {
              kind: "file.p2p.ice",
              candidate: ev.candidate.candidate,
              sdpMid: ev.candidate.sdpMid,
              sdpMLineIndex: ev.candidate.sdpMLineIndex,
            },
            pending.callId,
            pending.fromUserId,
            pending.fromDeviceId,
          );
        }
      };
      fpc.onconnectionstatechange = () => {
        if (fileP2PPcRef.current === fpc && (fpc.connectionState === "failed" || fpc.connectionState === "closed")) {
          closeGroupP2PFileChannel(false);
        }
      };
      fpc.ondatachannel = (ev) => {
        if (ev.channel.label === "files") {
          fileDcRef.current = ev.channel;
          setupFileDataChannel(ev.channel);
        }
      };
      await fpc.setRemoteDescription({ type: pending.sdpType, sdp: pending.sdp });
      const queued = fileP2PPendingIceRef.current[pending.callId] || [];
      delete fileP2PPendingIceRef.current[pending.callId];
      for (const c of queued) {
        try {
          await fpc.addIceCandidate(c);
        } catch {}
      }
      const ans = await fpc.createAnswer();
      await fpc.setLocalDescription(ans);
      sendEncryptedSignal(
        { kind: "file.p2p.answer", sdp: ans.sdp, sdpType: ans.type },
        pending.callId,
        pending.fromUserId,
        pending.fromDeviceId,
      );
    } catch {
      closeGroupP2PFileChannel(true);
    }
  }, [closeGroupP2PFileChannel, createDataOnlyPeerConnection, sendEncryptedSignal, setupFileDataChannel]);

  const rejectIncomingFileP2P = useCallback(() => {
    clearPendingFileP2PConnect(true, "rejected");
  }, [clearPendingFileP2PConnect]);

  const handleIncomingCallSignal = useCallback(
    (p: Record<string, unknown>, sess: SessionData) => {
      const epochs = Object.keys(sess.bundle.room_keys).map(Number).sort((a, b) => b - a);
      if (epochs.length === 0) return;
      const callId = String(p.call_id || "");
      const fromDev = String(p.from_device_id || "");
      const fromUser = String(p.from_user_id || "");
      const seq = Number(p.seq || 0);
      if (fromDev === sess.deviceId) return;
      const key = `${callId}:${fromDev}`;
      if (!trackBoundedRemoteSeq(lastRemoteSeqRef.current, key, seq)) return;

      let msg: Record<string, unknown> | null = null;
      for (const ep of epochs) {
        try {
          const rk = b64uDecode(sess.bundle.room_keys[String(ep)]);
          msg = decryptSignal(rk, callId, fromDev, seq, String(p.blob), String(p.nonce));
          break;
        } catch {}
      }
      if (!msg) return;
      const decMsg = msg;

      signalQueueRef.current = signalQueueRef.current.then(async () => {
        try {
          if (decMsg.kind === "file.p2p.offer") {
            // CVE-2.2.0 hardening: strictly fail-closed validation + explicit user consent
            // BEFORE instantiating RTCPeerConnection, fetching /api/turn, or gathering ICE candidates.
            const roomChan = String(decMsg.voiceChannelId || "");
            const activeChan = activeVoiceChannelIdRef.current;
            const roomParticipants = activeChan ? voiceRoomsRef.current[activeChan] || [] : [];
            const offerDecision = validateIncomingFileP2POffer({
              activeVoiceChannelId: activeChan,
              offeredVoiceChannelId: roomChan,
              hasActiveP2PCall: Boolean(pcRef.current && !sfuRoomIdRef.current),
              hasActiveFileP2P: Boolean(fileP2PPcRef.current),
              hasPendingFileP2P: Boolean(pendingFileP2PConnectRef.current),
              fromUserId: fromUser,
              fromDeviceId: fromDev,
              voiceRoomParticipants: roomParticipants,
              sdp: String(decMsg.sdp || ""),
            });
            if (!offerDecision.allowed) {
              logger.warn("RTC", "Blocked unsolicited file.p2p.offer", {
                reason: offerDecision.reason,
                fromUser,
              });
              return;
            }
            if (!fileP2PRateLimiterRef.current.allow(`${fromUser}:${fromDev}`)) {
              logger.warn("RTC", "Rate-limited incoming file.p2p.offer", { fromUser });
              return;
            }
            const now = Date.now();
            const consent: IncomingFileP2PConsent = {
              callId,
              fromUserId: fromUser,
              fromDeviceId: fromDev,
              voiceChannelId: roomChan,
              sdp: String(decMsg.sdp || ""),
              sdpType: (decMsg.sdpType as RTCSdpType) || "offer",
              receivedAt: now,
              expiresAt: now + 30_000,
            };
            pendingFileP2PConnectRef.current = consent;
            setPendingFileP2PConnect(consent);
            if (pendingFileP2PTimerRef.current) clearTimeout(pendingFileP2PTimerRef.current);
            pendingFileP2PTimerRef.current = setTimeout(() => {
              if (pendingFileP2PConnectRef.current?.callId === callId) {
                clearPendingFileP2PConnect(true, "timeout");
              }
            }, 30_000);
            return;
          }
          if (
            decMsg.kind === "file.p2p.answer" &&
            fileP2PTargetRef.current?.callId === callId &&
            fileP2PTargetRef.current.userId === fromUser &&
            fileP2PTargetRef.current.deviceId === fromDev &&
            fileP2PPcRef.current
          ) {
            await fileP2PPcRef.current.setRemoteDescription({
              type: (decMsg.sdpType as RTCSdpType) || "answer",
              sdp: String(decMsg.sdp),
            });
            const queued = fileP2PPendingIceRef.current[callId] || [];
            delete fileP2PPendingIceRef.current[callId];
            for (const c of queued) {
              try {
                await fileP2PPcRef.current.addIceCandidate(c);
              } catch {}
            }
            return;
          }
          if (decMsg.kind === "file.p2p.ice") {
            const matchesActiveTarget =
              fileP2PTargetRef.current?.callId === callId &&
              fileP2PTargetRef.current.userId === fromUser &&
              fileP2PTargetRef.current.deviceId === fromDev;
            const matchesPendingConsent =
              pendingFileP2PConnectRef.current?.callId === callId &&
              pendingFileP2PConnectRef.current.fromUserId === fromUser &&
              pendingFileP2PConnectRef.current.fromDeviceId === fromDev;
            if (!matchesActiveTarget && !matchesPendingConsent) {
              return;
            }
            const cand: RTCIceCandidateInit = {
              candidate: String(decMsg.candidate),
              sdpMid: decMsg.sdpMid as string | null,
              sdpMLineIndex: decMsg.sdpMLineIndex as number | null,
            };
            if (matchesActiveTarget && fileP2PPcRef.current?.remoteDescription) {
              await fileP2PPcRef.current.addIceCandidate(cand);
            } else {
              appendBoundedIceCandidate(fileP2PPendingIceRef.current, callId, cand);
            }
            return;
          }
          if (decMsg.kind === "file.p2p.close") {
            if (
              pendingFileP2PConnectRef.current?.callId === callId &&
              pendingFileP2PConnectRef.current.fromUserId === fromUser &&
              pendingFileP2PConnectRef.current.fromDeviceId === fromDev
            ) {
              clearPendingFileP2PConnect(false);
              return;
            }
            if (
              fileP2PTargetRef.current?.callId === callId &&
              fileP2PTargetRef.current.userId === fromUser &&
              fileP2PTargetRef.current.deviceId === fromDev
            ) {
              closeGroupP2PFileChannel(false);
            }
            return;
          }

          if (decMsg.kind === "call.offer") {
            const offeredMediaE2EE = decMsg.mediaE2EE === true;
            const offeredMediaE2EEVersion = Number(decMsg.mediaE2EEVersion ?? 0);
            const mediaDecision = evaluateIncomingMediaE2EE(
              clientSettingsRef.current.mediaE2EE,
              offeredMediaE2EE,
              offeredMediaE2EEVersion,
              supportsWebRTCEncodedTransform(),
            );
            const inVoiceChannel = Boolean(activeVoiceChannelIdRef.current || sfuRoomIdRef.current);
            const hasActiveP2P = Boolean(!inVoiceChannel && pcRef.current && callIdRef.current);
            const isSameCallRenegotiation =
              hasActiveP2P &&
              callId === callIdRef.current &&
              fromUser === peerUserIdRef.current &&
              (!peerDeviceIdRef.current || fromDev === peerDeviceIdRef.current);

            if (mediaDecision.status === "reject") {
              rejectedCallIdsRef.current.add(callId);
              sendEncryptedSignal(
                { kind: "call.reject", reason: "media_e2ee_unsupported" },
                callId,
                fromUser,
                fromDev || undefined,
              );
              if (incomingCallRef.current?.callId === callId) {
                soundManager.stopRingtone();
                setIncomingCall(null);
                if (!pcRef.current && !activeVoiceChannelIdRef.current && !sfuRoomIdRef.current) {
                  setCallStatus("idle");
                }
              }
              if (!hasActiveP2P || isSameCallRenegotiation) {
                setCallError(describeMediaE2EERejection(mediaDecision.reason));
              }
              return;
            }

            // Only enforce E2EE mode match for mid-call renegotiation of the SAME callId —
            // NEVER drop an active call because a separate 2nd incoming call has a different E2EE mode!
            if (isSameCallRenegotiation && mediaDecision.enabled !== mediaE2EEForCallRef.current) {
              sendEncryptedSignal(
                { kind: "call.reject", reason: "media_e2ee_mismatch" },
                callId,
                fromUser,
                fromDev || undefined,
              );
              setCallError("Дополнительное E2EE собеседника не совпадает с режимом текущего звонка.");
              cleanupCall(true);
              return;
            }

            if (clientSettingsRef.current.callNotifyMode === "never" && !pcRef.current) {
              sendEncryptedSignal({ kind: "call.reject" }, callId, fromUser, fromDev || undefined);
              return;
            }

            if (isSameCallRenegotiation && pcRef.current) {
              if (pcRef.current.signalingState !== "stable") {
                await pcRef.current.setLocalDescription({ type: "rollback" });
              }
              await pcRef.current.setRemoteDescription({ type: decMsg.sdpType as RTCSdpType, sdp: String(decMsg.sdp) });
              applyE2EEPreferencesToVideoTransceivers(pcRef.current);
              await flushPendingIce(pcRef.current, callId);
              const ans = await pcRef.current.createAnswer();
              await pcRef.current.setLocalDescription(ans);
              sendEncryptedSignal(
                { kind: "call.answer", sdp: ans.sdp, sdpType: ans.type },
                callId,
                fromUser,
                fromDev || undefined,
              );
              pruneInactiveRemoteStreams(pcRef.current);
            } else if (
              hasActiveP2P &&
              callStatusRef.current === "calling" &&
              peerUserIdRef.current === fromUser &&
              callId !== callIdRef.current &&
              mediaDecision.status === "accept"
            ) {
              // Simultaneous call glare with the same peer: deterministic tie-breaker.
              if (sess.userId > fromUser && pcRef.current) {
                logger.info("RTC", "Glare detected: yielding to incoming offer and auto-connecting", { callId });
                soundManager.stopRingtone();
                callIdRef.current = callId;
                peerDeviceIdRef.current = fromDev || null;
                mediaE2EEForCallRef.current = mediaDecision.enabled;
                setIncomingCall(null);
                setCallStatus("connected");
                setCallConnectedAt(Date.now());
                sendWsEvent(wsRef.current, "call.claimed", { call_id: callId });
                await pcRef.current.setRemoteDescription({ type: decMsg.sdpType as RTCSdpType, sdp: String(decMsg.sdp) });
                applyE2EEPreferencesToVideoTransceivers(pcRef.current);
                await flushPendingIce(pcRef.current, callId);
                const ans = await pcRef.current.createAnswer();
                await pcRef.current.setLocalDescription(ans);
                sendEncryptedSignal(
                  { kind: "call.answer", sdp: ans.sdp, sdpType: ans.type },
                  callId,
                  fromUser,
                  fromDev || undefined,
                );
                if (clientSettingsRef.current.callSounds) soundManager.playCallConnected();
              }
            } else {
              // Idle, in voice room, OR already in another P2P call: present incoming call banner
              // WITHOUT dropping or mutating the active call. Accepting cleanly switches; rejecting keeps current call alive!
              if (!hasActiveP2P) setCallError(null);
              rejectedCallIdsRef.current.delete(callId);
              if (!inVoiceChannel && !hasActiveP2P) setCallStatus("ringing");
              setIncomingCall({
                callId,
                fromUserId: fromUser,
                fromDeviceId: fromDev,
                sdp: String(decMsg.sdp),
                sdpType: (decMsg.sdpType as RTCSdpType) || "offer",
                video: Boolean(decMsg.video),
                mediaE2EE: mediaDecision.enabled,
                mediaE2EEVersion: mediaDecision.enabled ? MEDIA_E2EE_PROTOCOL_VERSION : 0,
                mediaKeyEpoch:
                  typeof decMsg.mediaKeyEpoch === "number" && decMsg.mediaKeyEpoch > 0
                    ? decMsg.mediaKeyEpoch
                    : undefined,
                requiresE2EEEnable: mediaDecision.status === "prompt_enable",
                replacesActiveCall: hasActiveP2P,
              });
              const isDnd = myPresenceStatusRef?.current === "dnd";
              if (!isDnd && clientSettingsRef.current.callSounds) soundManager.startRingtone();
              if (!isDnd && (document.hidden || !document.hasFocus())) {
                showBrowserNotification(
                  hasActiveP2P ? "Второй входящий звонок HyperCord" : "Входящий звонок HyperCord",
                  hasActiveP2P
                    ? "Принятие завершит текущий звонок и переключит вас на новый"
                    : "Ответьте во вкладке HyperCord",
                  "call",
                );
              }
            }
          } else if (
            decMsg.kind === "call.answer" &&
            callId === callIdRef.current &&
            pcRef.current &&
            (!peerUserIdRef.current || fromUser === peerUserIdRef.current)
          ) {
            // If another device of the same peer already answered this call, hang up the duplicate device cleanly.
            if (peerDeviceIdRef.current && fromDev && peerDeviceIdRef.current !== fromDev) {
              sendEncryptedSignal(
                { kind: "call.hangup", reason: "answered_elsewhere" },
                callId,
                fromUser,
                fromDev,
              );
              return;
            }
            const answerMediaE2EE = mediaE2EEAgreementMatches(
              mediaE2EEForCallRef.current,
              decMsg.mediaE2EE === true,
              Number(decMsg.mediaE2EEVersion ?? 0),
            );
            if (!answerMediaE2EE) {
              setCallError("Собеседник подтвердил несовместимый режим дополнительного шифрования медиапотока.");
              cleanupCall(true);
              return;
            }
            // If peer answered with a different room-key epoch that we also possess, align our worker key immediately.
            if (
              mediaE2EEForCallRef.current &&
              typeof decMsg.mediaKeyEpoch === "number" &&
              decMsg.mediaKeyEpoch > 0 &&
              decMsg.mediaKeyEpoch !== activeP2PMediaKeyEpochRef.current &&
              sess.bundle.room_keys[String(decMsg.mediaKeyEpoch)]
            ) {
              activeP2PMediaKeyEpochRef.current = decMsg.mediaKeyEpoch;
              const worker = e2eeWorkerRef.current;
              if (worker) {
                try {
                  const agreedRk = b64uDecode(sess.bundle.room_keys[String(decMsg.mediaKeyEpoch)]);
                  const mediaKey = deriveSubkey(agreedRk, "hc_media_e2ee", MEDIA_E2EE_PROTOCOL_VERSION);
                  const keyBytes = Array.from(mediaKey);
                  mediaKey.fill(0);
                  const requestId = safeUUID();
                  mediaE2eeKeyRequestIdRef.current = requestId;
                  worker.postMessage({ kind: "setKey", keyBytes, requestId, graceMs: 8000 });
                  keyBytes.fill(0);
                } catch {}
              }
            }
            if (fromDev) {
              peerDeviceIdRef.current = fromDev;
            }
            soundManager.stopRingtone();
            await pcRef.current.setRemoteDescription({ type: decMsg.sdpType as RTCSdpType, sdp: String(decMsg.sdp) });
            await flushPendingIce(pcRef.current, callId);
            if (clientSettingsRef.current.callSounds) soundManager.playCallConnected();
            setCallStatus("connected");
            setCallConnectedAt((prev) => prev || Date.now());
          } else if (decMsg.kind === "ice.candidate") {
            const cand: RTCIceCandidateInit = {
              candidate: String(decMsg.candidate),
              sdpMid: decMsg.sdpMid as string | null,
              sdpMLineIndex: decMsg.sdpMLineIndex as number | null,
            };
            const extra = extraPeersRef.current.get(callId);
            if (extra && extra.pc.remoteDescription) {
              await extra.pc.addIceCandidate(cand);
            } else if (
              callId === callIdRef.current &&
              pcRef.current &&
              pcRef.current.remoteDescription &&
              (!peerUserIdRef.current || fromUser === peerUserIdRef.current)
            ) {
              await pcRef.current.addIceCandidate(cand);
            } else if (
              (callId === callIdRef.current && (!peerUserIdRef.current || fromUser === peerUserIdRef.current)) ||
              (callId === incomingCallRef.current?.callId && fromUser === incomingCallRef.current?.fromUserId)
            ) {
              appendBoundedIceCandidate(pendingIceRef.current, callId, cand);
            }
          } else if (decMsg.kind === "media.state" && typeof decMsg.mic === "boolean") {
            if (clientSettingsRef.current.callSounds) {
              if (decMsg.mic) soundManager.playMicUnmute();
              else soundManager.playMicMute();
            }
          } else if (decMsg.kind === "media.state" && decMsg.screen === false) {
            if (decMsg.stream_id) {
              setRemoteStreams((prev) => prev.filter((s) => s.id !== decMsg.stream_id));
            }
            if (pcRef.current) {
              pruneInactiveRemoteStreams(pcRef.current);
            }
          } else if (decMsg.kind === "media.state" && decMsg.cam === false) {
            setRemoteStreams((prev) =>
              prev.map((s) => ({
                id: s.id,
                stream: new MediaStream(s.stream.getAudioTracks()),
              })),
            );
          } else if (
            (decMsg.kind === "call.hangup" || decMsg.kind === "call.reject") &&
            ((callId === callIdRef.current && (!peerUserIdRef.current || fromUser === peerUserIdRef.current)) ||
              (callId === incomingCallRef.current?.callId && fromUser === incomingCallRef.current?.fromUserId) ||
              extraPeersRef.current.has(callId))
          ) {
            if (decMsg.kind === "call.reject" && decMsg.reason === "media_e2ee_unsupported") {
              setCallError(
                "Собеседник не поддерживает дополнительное E2EE v4. Обычный звонок остаётся защищён DTLS-SRTP; отключите дополнительное E2EE, чтобы позвонить.",
              );
            }
            const extra = extraPeersRef.current.get(callId);
            if (extra) {
              try {
                extra.pc.close();
              } catch {}
              extraPeersRef.current.delete(callId);
            } else if (callId === incomingCallRef.current?.callId && callId !== callIdRef.current) {
              // Cancelling an unanswered incoming P2P call must only dismiss the incoming notification &
              // ringtone — NEVER disconnect an active P2P call or voice room!
              rejectedCallIdsRef.current.add(callId);
              soundManager.stopRingtone();
              setIncomingCall(null);
              delete pendingIceRef.current[callId];
              if (!pcRef.current && !activeVoiceChannelIdRef.current && !sfuRoomIdRef.current) {
                setCallStatus("idle");
              }
            } else {
              if (decMsg.reason === "answered_elsewhere") {
                showVoiceNotice("Звонок принят на другом устройстве.");
              }
              cleanupCall(false);
            }
          }
        } catch {}
      });
    },
    [
      applyE2EEPreferencesToVideoTransceivers,
      attachMediaE2EE,
      cleanupCall,
      clearPendingFileP2PConnect,
      clientSettingsRef,
      closeGroupP2PFileChannel,
      flushPendingIce,
      initPeerConnection,
      pruneInactiveRemoteStreams,
      sendEncryptedSignal,
      setCallError,
      showVoiceNotice,
      wsRef,
    ],
  );

  // Push-to-Talk (keyboard + desktop native global hotkey bridge)
  useEffect(() => {
    const applyPttPressed = (pressed: boolean) => {
      if (pttReleaseTimerRef.current) {
        clearTimeout(pttReleaseTimerRef.current);
        pttReleaseTimerRef.current = null;
      }
      if (pressed) {
        setPttActive(true);
        setMicOn(true);
        localStreamRef.current?.getAudioTracks().forEach((t) => (t.enabled = true));
      } else {
        pttReleaseTimerRef.current = setTimeout(() => {
          setPttActive(false);
          setMicOn(false);
          localStreamRef.current?.getAudioTracks().forEach((t) => (t.enabled = false));
        }, PTT_RELEASE_DELAY_MS);
      }
    };

    const w = window as unknown as {
      __hcNativePttState?: (pressed: boolean) => void;
      __hcNativeToggleMic?: () => void;
    };
    w.__hcNativePttState = (pressed: boolean) => {
      if (callStatusRef.current === "connected" && clientSettingsRef.current.pushToTalk) {
        applyPttPressed(Boolean(pressed));
      }
    };
    w.__hcNativeToggleMic = () => {
      if (callStatusRef.current === "connected") {
        const next = !micOnRef.current;
        setMicOn(next);
        localStreamRef.current?.getAudioTracks().forEach((t) => (t.enabled = next));
      }
    };

    if (callStatus !== "connected") {
      return () => {
        delete w.__hcNativePttState;
        delete w.__hcNativeToggleMic;
      };
    }

    const onKeyDown = (e: KeyboardEvent) => {
      if (!clientSettingsRef.current.pushToTalk || e.repeat) return;
      if (isEditableEventTarget(e.target)) return;
      if (matchesPttKey(e, normalizePttKeyCode(clientSettingsRef.current.pttKey))) {
        e.preventDefault();
        applyPttPressed(true);
      }
    };
    const onKeyUp = (e: KeyboardEvent) => {
      if (!clientSettingsRef.current.pushToTalk) return;
      if (isEditableEventTarget(e.target)) return;
      if (matchesPttKey(e, normalizePttKeyCode(clientSettingsRef.current.pttKey))) {
        applyPttPressed(false);
      }
    };
    const onBlur = () => {
      if (clientSettingsRef.current.pushToTalk) applyPttPressed(false);
    };

    window.addEventListener("keydown", onKeyDown);
    window.addEventListener("keyup", onKeyUp);
    window.addEventListener("blur", onBlur);
    return () => {
      window.removeEventListener("keydown", onKeyDown);
      window.removeEventListener("keyup", onKeyUp);
      window.removeEventListener("blur", onBlur);
      delete w.__hcNativePttState;
      delete w.__hcNativeToggleMic;
    };
  }, [callStatus, clientSettingsRef, setMicOn]);

  // Local speaking activity detector (WebAudio AnalyserNode) for both SFU voice rooms AND direct P2P calls.
  useEffect(() => {
    if ((!activeVoiceChannelId && callStatus !== "connected") || !localStream) {
      localSpeakingRef.current = false;
      setLocalSpeaking(false);
      return;
    }
    const audioTracks = localStream.getAudioTracks();
    if (audioTracks.length === 0) return;
    const AC =
      typeof window !== "undefined"
        ? window.AudioContext || (window as unknown as { webkitAudioContext?: typeof AudioContext }).webkitAudioContext
        : null;
    if (!AC) return;

    let ctx: AudioContext | null = null;
    let timer: ReturnType<typeof setInterval> | null = null;
    try {
      ctx = new AC();
      const src = ctx.createMediaStreamSource(new MediaStream([audioTracks[0]]));
      const analyser = ctx.createAnalyser();
      analyser.fftSize = 256;
      src.connect(analyser);
      const data = new Uint8Array(analyser.frequencyBinCount);
      let holdUntil = 0;

      timer = setInterval(() => {
        if (!micOnRef.current || deafenedRef.current) {
          if (localSpeakingRef.current) {
            localSpeakingRef.current = false;
            setLocalSpeaking(false);
            if (activeVoiceChannelIdRef.current) {
              syncVoiceState({ speaking: false });
            }
          }
          return;
        }
        analyser.getByteTimeDomainData(data);
        let sumSq = 0;
        for (let i = 0; i < data.length; i++) {
          const norm = (data[i] - 128) / 128;
          sumSq += norm * norm;
        }
        const rms = Math.sqrt(sumSq / data.length);
        const now = Date.now();
        if (rms > 0.03) {
          holdUntil = now + 450;
        }
        const nextSpeaking = now < holdUntil;
        if (nextSpeaking !== localSpeakingRef.current) {
          localSpeakingRef.current = nextSpeaking;
          setLocalSpeaking(nextSpeaking);
          if (activeVoiceChannelIdRef.current) {
            syncVoiceState({ speaking: nextSpeaking });
          }
        }
      }, 150);
    } catch {}

    return () => {
      if (timer) clearInterval(timer);
      if (ctx) ctx.close().catch(() => {});
      if (localSpeakingRef.current) {
        localSpeakingRef.current = false;
      }
      setLocalSpeaking(false);
    };
  }, [activeVoiceChannelId, callStatus, localStream, syncVoiceState]);

  // Remote speaking activity detector for direct 1-on-1 P2P calls (WebAudio AnalyserNode + RTP audioLevel fallback).
  useEffect(() => {
    if (callStatus !== "connected" || activeVoiceChannelId || remoteStreams.length === 0) {
      setRemoteSpeaking(false);
      return;
    }
    const audioTrack = remoteStreams
      .flatMap((r) => r.stream.getAudioTracks())
      .find((t) => t.readyState === "live");
    if (!audioTrack) {
      setRemoteSpeaking(false);
      return;
    }
    const AC =
      typeof window !== "undefined"
        ? window.AudioContext || (window as unknown as { webkitAudioContext?: typeof AudioContext }).webkitAudioContext
        : null;
    if (!AC) return;

    let ctx: AudioContext | null = null;
    let timer: ReturnType<typeof setInterval> | null = null;
    let lastState = false;
    try {
      ctx = new AC();
      const src = ctx.createMediaStreamSource(new MediaStream([audioTrack]));
      const analyser = ctx.createAnalyser();
      analyser.fftSize = 256;
      src.connect(analyser);
      const data = new Uint8Array(analyser.frequencyBinCount);
      let holdUntil = 0;

      timer = setInterval(() => {
        if (deafenedRef.current) {
          if (lastState) {
            lastState = false;
            setRemoteSpeaking(false);
          }
          return;
        }
        analyser.getByteTimeDomainData(data);
        let sumSq = 0;
        for (let i = 0; i < data.length; i++) {
          const norm = (data[i] - 128) / 128;
          sumSq += norm * norm;
        }
        const rms = Math.sqrt(sumSq / data.length);
        const now = Date.now();
        if (rms > 0.025 || audioDiagnosticsRef.current.remoteAudioLevel > 0.025) {
          holdUntil = now + 450;
        }
        const nextSpeaking = now < holdUntil;
        if (nextSpeaking !== lastState) {
          lastState = nextSpeaking;
          setRemoteSpeaking(nextSpeaking);
        }
      }, 150);
    } catch {}

    return () => {
      if (timer) clearInterval(timer);
      if (ctx) ctx.close().catch(() => {});
      setRemoteSpeaking(false);
    };
  }, [activeVoiceChannelId, callStatus, remoteStreams]);

  const applyDynamicVoiceMediaKey = useCallback((rawKey: Uint8Array, revokeOldKeys: boolean, epoch = 0) => {
    if (!mediaE2EEForCallRef.current || rawKey.byteLength !== 32) return;
    // HC-01 fix: always persist a copy in activeVoiceMediaKeyRef so late worker init
    // uses the active dynamic key and never reverts to static room key.
    if (activeVoiceMediaKeyRef.current) {
      activeVoiceMediaKeyRef.current.key.fill(0);
    }
    activeVoiceMediaKeyRef.current = {
      epoch: epoch || voiceKeyEpochRef.current || 1,
      key: new Uint8Array(rawKey),
    };
    const worker = e2eeWorkerRef.current;
    if (!worker) return;
    const requestId = safeUUID();
    mediaE2eeKeyRequestIdRef.current = requestId;
    const mediaKey = deriveSubkey(rawKey, "hc_voice_media_e2ee", MEDIA_E2EE_PROTOCOL_VERSION);
    const keyBytes = Array.from(mediaKey);
    mediaKey.fill(0);
    worker.postMessage({
      kind: "setKey",
      keyBytes,
      requestId,
      graceMs: revokeOldKeys ? 0 : 10000,
      revokeOldKeys,
    });
    keyBytes.fill(0);
    workerKeyInitializedRef.current = true;
  }, []);

  const distributeVoiceKeyToPeers = useCallback(
    async (
      cid: string,
      targets: Array<{ user_id: string; device_id: string }>,
      revokeOld: boolean,
      rotateFresh: boolean,
    ) => {
      const sess = sessionRef.current;
      if (!sess || !mediaE2EEForCallRef.current || activeVoiceChannelIdRef.current !== cid) return;

      let keyToSend: Uint8Array;
      let epochToSend: number;
      if (rotateFresh || !activeVoiceMediaKeyRef.current) {
        // Strictly monotonic epoch (unix seconds floor, bumped if already >= now) prevents
        // leader-change epoch rollback (e.g., newcomer starting at epoch 1 being dropped by peers at epoch >= 1).
        const nextEpoch = Math.max(voiceKeyEpochRef.current + 1, Math.floor(Date.now() / 1000));
        voiceKeyEpochRef.current = nextEpoch;
        keyToSend = randomBytes(32);
        epochToSend = nextEpoch;
        applyDynamicVoiceMediaKey(keyToSend, revokeOld, nextEpoch);
      } else {
        keyToSend = new Uint8Array(activeVoiceMediaKeyRef.current.key);
        epochToSend = activeVoiceMediaKeyRef.current.epoch;
      }

      try {
        const recipients = targets.filter((p) => p.device_id !== sess.deviceId);
        if (recipients.length === 0) return;

        let membersList: Member[] = membersRef?.current || [];
        const missingAnyKey = recipients.some(
          (p) => !membersList.find((m) => m.user_id === p.user_id)?.identity_pubkey,
        );
        if (missingAnyKey) {
          try {
            const res = (await apiFetch("/api/room/members")) as { members?: Member[] };
            if (Array.isArray(res?.members) && res.members.length > 0) {
              membersList = res.members;
            }
          } catch {}
        }
        if (activeVoiceChannelIdRef.current !== cid) return;

        for (const p of recipients) {
          const peerMember = membersList.find((m) => m.user_id === p.user_id);
          if (!peerMember?.identity_pubkey) continue;
          try {
            const sealed = sealRoomKey(keyToSend, b64uDecode(peerMember.identity_pubkey));
            sendWsEvent(wsRef.current, "voice.key_dist", {
              channel_id: cid,
              to_device_id: p.device_id,
              epoch: epochToSend,
              sealed_key: sealed,
              nonce: "",
              revoke_old_keys: revokeOld,
            });
          } catch {}
        }
      } finally {
        keyToSend.fill(0);
      }
    },
    [apiFetch, applyDynamicVoiceMediaKey, membersRef, sessionRef, wsRef],
  );

  const joinSfuRoom = useCallback(
    async (channelId: string, video = false, asVoiceChannel = false) => {
      if (callBusyRef.current) return;
      void soundManager.unlockAudioContext();
      setCallError(null);
      if (clientSettingsRef.current.sfuEnabled === false) {
        setCallError("SFU-режим отключён в настройках клиента.");
        return;
      }
      if (clientSettingsRef.current.mediaE2EE && !supportsWebRTCEncodedTransform()) {
        setCallError("Media E2EE v4 включено в настройках, но этот браузер не поддерживает WebRTC Encoded Transform.");
        return;
      }
      if (!wsRef.current || wsRef.current.readyState !== WebSocket.OPEN) {
        setCallError("Нет соединения с сервером (WebSocket отключён).");
        return;
      }
      // Cleanly leave any prior voice room or active P2P call before joining the new room.
      if (pcRef.current || activeVoiceChannelIdRef.current || sfuRoomIdRef.current) {
        cleanupCall(true);
      }
      const roomId = buildSfuRoomId(channelId);
      callBusyRef.current = true;
      mediaE2EEForCallRef.current = clientSettingsRef.current.mediaE2EE;
      activeP2PMediaKeyEpochRef.current = null;
      const gen = ++callGenRef.current;
      sfuRoomIdRef.current = roomId;
      sfuPendingIceRef.current = [];
      sfuJoinedRef.current = false;
      sfuOutboundIceRef.current = [];
      if (asVoiceChannel) {
        activeVoiceChannelIdRef.current = channelId;
        setActiveVoiceChannelId(channelId);
      }
      setCallTopology("sfu");
      setCallStatus("connected");
      setCallConnectedAt(Date.now());
      const initialMic = !clientSettingsRef.current.pushToTalk;
      setMicOn(initialMic);
      setCamOn(video);

      try {
        const pc = await initPeerConnection(true);
        if (gen !== callGenRef.current) {
          pc.close();
          return;
        }
        pc.onicecandidate = (ev) => {
          if (!ev.candidate || !sfuRoomIdRef.current) return;
          const candJson = ev.candidate.toJSON();
          // Buffer outbound ICE candidates until sfu.answer confirms the peer exists on the SFU!
          if (!sfuJoinedRef.current) {
            sfuOutboundIceRef.current.push(candJson);
            return;
          }
          sendWsEvent(wsRef.current, "sfu.ice", {
            room_id: sfuRoomIdRef.current,
            candidate: candJson,
          });
        };
        const stream = await acquireLocalMedia(true, video);
        if (gen !== callGenRef.current || sfuRoomIdRef.current !== roomId) {
          stream?.getTracks().forEach((t) => t.stop());
          pc.close();
          return;
        }
        if (stream && stream.getTracks().length > 0) {
          setLocalStream(stream);
          for (const t of stream.getTracks()) {
            const s = pc.addTrack(t, stream);
            attachMediaE2EE(s, "encode");
            if (t.kind === "video") camSenderRef.current = s;
            await applySenderPreferences(pc, s, t.kind as "audio" | "video", false);
          }
        } else {
          pc.addTransceiver("audio", { direction: "recvonly" });
        }
        applyE2EEPreferencesToVideoTransceivers(pc);
        const offer = await pc.createOffer();
        await pc.setLocalDescription(offer);
        if (asVoiceChannel) {
          sendWsEvent(wsRef.current, "voice.join", {
            channel_id: channelId,
            muted: !initialMic,
            deafened: deafenedRef.current,
            cam_on: video,
            screen_on: false,
            media_e2ee: mediaE2EEForCallRef.current,
          });
        }
        sendWsEvent(wsRef.current, "sfu.join", { room_id: roomId, sdp: offer.sdp });
        if (clientSettingsRef.current.callSounds) {
          soundManager.playCallConnected();
        }
      } catch (e) {
        cleanupCall(true);
        setCallError((e as Error).message || "Не удалось подключиться к голосовой комнате.");
      } finally {
        callBusyRef.current = false;
      }
    },
    [
      acquireLocalMedia,
      applyE2EEPreferencesToVideoTransceivers,
      applySenderPreferences,
      attachMediaE2EE,
      cleanupCall,
      clientSettingsRef,
      initPeerConnection,
      setCallError,
      setCamOn,
      setMicOn,
      wsRef,
    ],
  );

  const joinVoiceChannel = useCallback(
    async (channelId: string) => {
      if (activeVoiceChannelIdRef.current === channelId && sfuRoomIdRef.current === buildSfuRoomId(channelId)) {
        return;
      }
      await joinSfuRoom(channelId, false, true);
    },
    [joinSfuRoom],
  );

  const leaveVoiceChannel = useCallback(() => {
    if (!activeVoiceChannelIdRef.current && !sfuRoomIdRef.current) return;
    cleanupCall(true);
    if (clientSettingsRef.current.callSounds) {
      soundManager.playCallEnd();
    }
  }, [cleanupCall, clientSettingsRef]);

  const switchVoiceChannel = useCallback(
    async (channelId: string) => {
      if (activeVoiceChannelIdRef.current === channelId) return;
      await joinSfuRoom(channelId, camOnRef.current, true);
    },
    [joinSfuRoom],
  );

  const handleIncomingVoiceEvent = useCallback(
    (eventType: string, payload: Record<string, unknown>) => {
      if (eventType === "voice.snapshot") {
        const rooms = Array.isArray(payload.rooms)
          ? (payload.rooms as Array<{ channel_id: string; participants: VoiceParticipant[] }>)
          : [];
        const next: VoiceRoomsMap = {};
        for (const r of rooms) {
          if (r.channel_id && Array.isArray(r.participants) && r.participants.length > 0) {
            next[r.channel_id] = r.participants;
          }
        }
        setVoiceRooms(next);
        return;
      }

      if (eventType === "voice.room_update") {
        const cid = String(payload.channel_id || "");
        const parts = Array.isArray(payload.participants) ? (payload.participants as VoiceParticipant[]) : [];
        if (!cid) return;
        setVoiceRooms((prev) => {
          const next = { ...prev };
          if (parts.length === 0) delete next[cid];
          else next[cid] = parts;
          return next;
        });

        // HC-12: if the target recipient of an active group P2P file transfer left the voice room,
        // abort cleanly and notify the sender/receiver.
        if (
          cid === activeVoiceChannelIdRef.current &&
          fileP2PTargetRef.current &&
          !parts.some((p) => p.device_id === fileP2PTargetRef.current?.deviceId)
        ) {
          closeGroupP2PFileChannel(false, "Участник покинул голосовую комнату — P2P передача файла остановлена.");
        }

        // Warn clearly when another participant in the voice room uses a different Media E2EE setting.
        if (cid === activeVoiceChannelIdRef.current && sessionRef.current) {
          const selfDev = sessionRef.current.deviceId;
          const mismatched = parts.some(
            (p) => p.device_id !== selfDev && typeof p.media_e2ee === "boolean" && p.media_e2ee !== mediaE2EEForCallRef.current,
          );
          if (mismatched) {
            showVoiceNotice(
              mediaE2EEForCallRef.current
                ? "В комнате есть участник без Media E2EE — включите/синхронизируйте Media E2EE v4 в «Звонки и E2EE»."
                : "В комнате есть участник с Media E2EE v4 — включите Media E2EE в «Звонки и E2EE», чтобы слышать друг друга.",
            );
          }
        }

        // Dynamic Media E2EE v4 key rotation whenever membership changes in our active voice room.
        if (cid === activeVoiceChannelIdRef.current && mediaE2EEForCallRef.current) {
          const sess = sessionRef.current;
          const e2eeParts = parts.filter((p) => p.media_e2ee !== false);
          const nextDevs = new Set(e2eeParts.map((p) => p.device_id));
          const prevDevs = voiceMemberDevicesRef.current;
          let removedAny = false;
          let addedAny = false;
          prevDevs.forEach((d) => {
            if (!nextDevs.has(d)) removedAny = true;
          });
          nextDevs.forEach((d) => {
            if (!prevDevs.has(d)) addedAny = true;
          });
          voiceMemberDevicesRef.current = nextDevs;

          if (sess) {
            if (removedAny && e2eeParts.length === 1 && e2eeParts[0].device_id === sess.deviceId) {
              // Immediately revoke the old session key when all other peers have left.
              const nextEpoch = Math.max(voiceKeyEpochRef.current + 1, Math.floor(Date.now() / 1000));
              voiceKeyEpochRef.current = nextEpoch;
              const freshKey = randomBytes(32);
              applyDynamicVoiceMediaKey(freshKey, true, nextEpoch);
              freshKey.fill(0);
            } else if (e2eeParts.length >= 2) {
              const sortedDevs = e2eeParts.map((p) => p.device_id).sort();
              if (sortedDevs[0] === sess.deviceId) {
                if (removedAny || addedAny || !activeVoiceMediaKeyRef.current) {
                  void distributeVoiceKeyToPeers(cid, e2eeParts, removedAny, true);
                }
              } else if (!activeVoiceMediaKeyRef.current) {
                // Non-leader newcomer: actively request the current dynamic key from the E2EE leader
                // so late joiners never get stuck on the static room subkey.
                requestVoiceKeySync("join_sync");
              }
            }
          }
        }
        return;
      }

      if (eventType === "voice.speaking") {
        const cid = String(payload.channel_id || "");
        const devId = String(payload.device_id || "");
        const speaking = Boolean(payload.speaking);
        if (!cid || !devId) return;
        setVoiceRooms((prev) => {
          const list = prev[cid];
          if (!list) return prev;
          return {
            ...prev,
            [cid]: list.map((p) => (p.device_id === devId ? { ...p, speaking } : p)),
          };
        });
        return;
      }

      if (eventType === "voice.key_request") {
        const cid = String(payload.channel_id || "");
        const fromUserId = String(payload.from_user_id || "");
        const fromDevId = String(payload.from_device_id || "");
        const sess = sessionRef.current;
        if (!sess || !mediaE2EEForCallRef.current || cid !== activeVoiceChannelIdRef.current || !fromDevId || fromDevId === sess.deviceId) {
          return;
        }
        const roomParts = (voiceRoomsRef.current[cid] || []).filter((p) => p.media_e2ee !== false);
        const sortedDevs = roomParts.map((p) => p.device_id).sort();
        if (sortedDevs.length === 0 || sortedDevs[0] === sess.deviceId) {
          void distributeVoiceKeyToPeers(
            cid,
            [{ user_id: fromUserId, device_id: fromDevId }],
            false,
            !activeVoiceMediaKeyRef.current,
          );
        }
        return;
      }

      if (eventType === "voice.key_dist") {
        const cid = String(payload.channel_id || "");
        const sealedKey = String(payload.sealed_key || "");
        const epoch = Number(payload.epoch || 0);
        const revokeOld = Boolean(payload.revoke_old_keys);
        const sess = sessionRef.current;
        if (!sess || cid !== activeVoiceChannelIdRef.current || !sealedKey || epoch <= 0) {
          return;
        }
        if (epoch < voiceKeyEpochRef.current) {
          return;
        }
        if (epoch === voiceKeyEpochRef.current && activeVoiceMediaKeyRef.current) {
          return;
        }
        try {
          const unsealed = unsealRoomKey(sealedKey, sess.bundle);
          voiceKeyEpochRef.current = epoch;
          applyDynamicVoiceMediaKey(unsealed, revokeOld, epoch);
          unsealed.fill(0);
        } catch (err) {
          logger.warn("RTC", "Failed to unseal dynamic voice E2EE media key", String(err));
        }
        return;
      }

      if (eventType === "voice.evicted") {
        const cid = String(payload.channel_id || "");
        const reason = String(payload.reason || "");
        if (!cid || cid === activeVoiceChannelIdRef.current) {
          cleanupCall(false);
          showVoiceNotice(
            reason === "connected_elsewhere"
              ? "Голосовая сессия перенесена на другое ваше устройство."
              : "Вы были отключены от голосовой комнаты (изменены права доступа или канал удалён).",
          );
        }
        return;
      }

      if (eventType === "voice.error") {
        const errText = String(payload.error || "Ошибка голосовой комнаты");
        setCallError(`Голосовая комната: ${errText}`);
        if (activeVoiceChannelIdRef.current === String(payload.channel_id || "")) {
          cleanupCall(false);
        }
      }
    },
    [
      applyDynamicVoiceMediaKey,
      cleanupCall,
      closeGroupP2PFileChannel,
      distributeVoiceKeyToPeers,
      requestVoiceKeySync,
      sessionRef,
      setCallError,
      showVoiceNotice,
    ],
  );

  const scheduleSfuAutoRejoin = useCallback(
    (reason: string) => {
      const targetChannel = activeVoiceChannelIdRef.current;
      const targetRoom = sfuRoomIdRef.current;
      if (!targetChannel && !targetRoom) return;
      if (sfuRejoinTimerRef.current) return;
      const attempt = sfuRejoinAttemptsRef.current + 1;
      if (attempt > 3) {
        setCallError("Потеряно соединение с голосовым сервером SFU. Попробуйте перезайти в канал.");
        return;
      }
      sfuRejoinAttemptsRef.current = attempt;
      const delayMs = attempt === 1 ? 800 : attempt === 2 ? 2000 : 4000;
      logger.warn("RTC", `SFU auto-rejoin #${attempt} scheduled (${reason}) in ${delayMs}ms`);
      showVoiceNotice(`Переподключение к голосовой комнате (попытка ${attempt}/3)…`);
      sfuRejoinTimerRef.current = setTimeout(() => {
        sfuRejoinTimerRef.current = null;
        const chId = activeVoiceChannelIdRef.current || (targetRoom ? targetRoom.replace(/^room_/, "") : "");
        if (!chId || !wsRef.current || wsRef.current.readyState !== WebSocket.OPEN) return;
        const wasVoice = Boolean(activeVoiceChannelIdRef.current);
        const wasCam = camOnRef.current;
        const preservedAttempts = sfuRejoinAttemptsRef.current;
        void joinSfuRoom(chId, wasCam, wasVoice).then(() => {
          sfuRejoinAttemptsRef.current = preservedAttempts;
        });
      }, delayMs);
    },
    [joinSfuRoom, setCallError, showVoiceNotice, wsRef],
  );

  const handleWsReconnected = useCallback(() => {
    const chId = activeVoiceChannelIdRef.current;
    if (chId) {
      sendWsEvent(wsRef.current, "voice.join", {
        channel_id: chId,
        muted: !micOnRef.current,
        deafened: deafenedRef.current,
        cam_on: camOnRef.current,
        screen_on: screenOnRef.current,
        media_e2ee: mediaE2EEForCallRef.current,
      });
      const st = pcRef.current?.iceConnectionState;
      if (!pcRef.current || (st !== "connected" && st !== "completed")) {
        scheduleSfuAutoRejoin("ws_reconnected");
      }
      return;
    }
    // Active P2P call: if WebSocket dropped and ICE degraded, trigger immediate ICE restart.
    if (pcRef.current && callIdRef.current && !sfuRoomIdRef.current) {
      const st = pcRef.current.iceConnectionState;
      if (st === "disconnected" || st === "failed") {
        void restartIce();
      }
    }
  }, [restartIce, scheduleSfuAutoRejoin, wsRef]);

  const handleIncomingCallClaimed = useCallback(
    (payload: Record<string, unknown>) => {
      const claimedCallId = String(payload.call_id || "");
      const byDeviceId = String(payload.by_device_id || "");
      const myDevId = sessionRef.current?.deviceId || "";
      if (!claimedCallId || (byDeviceId && byDeviceId === myDevId)) return;

      if (incomingCallRef.current?.callId === claimedCallId) {
        soundManager.stopRingtone();
        setIncomingCall(null);
        delete pendingIceRef.current[claimedCallId];
        if (!pcRef.current && !activeVoiceChannelIdRef.current && !sfuRoomIdRef.current) {
          setCallStatus("idle");
        }
      }
      // Enforce one active P2P session per user across all devices: if this device has a P2P call
      // while another device of the same user started/answered a call, cleanly release this session.
      if (pcRef.current && !sfuRoomIdRef.current && callIdRef.current) {
        cleanupCall(false);
        showVoiceNotice("Звонок перенесён на другое ваше устройство.");
      }
    },
    [cleanupCall, sessionRef, showVoiceNotice],
  );

  const reconnectCall = useCallback(async () => {
    const peer = disconnectedCallPeer;
    if (!peer) return;
    setDisconnectedCallPeer(null);
    await startCall(peer.userId, peer.video);
  }, [disconnectedCallPeer, startCall]);

  const dismissDisconnectedCallPeer = useCallback(() => {
    setDisconnectedCallPeer(null);
  }, []);

  const handleIncomingSfuEvent = useCallback(
    (eventType: string, payload: Record<string, unknown>) => {
      const roomId = String(payload.room_id || "");
      if (!roomId || roomId !== sfuRoomIdRef.current) return;
      if (eventType === "sfu.telemetry") {
        sfuTelemetryRef.current = {
          iceState: String(payload.ice_state || ""),
          selectedPair: String(payload.selected_pair || ""),
          directMux: Boolean(payload.direct_mux),
          rxPackets: Number(payload.rx_packets || 0),
          forwardedPackets: Number(payload.forwarded_packets || 0),
        };
        return;
      }
      if (eventType === "sfu.track_meta") {
        const streamId = String(payload.stream_id || "");
        const userId = String(payload.user_id || "");
        const deviceId = String(payload.device_id || "");
        const kind = String(payload.kind || "");
        if (streamId && userId) {
          setRemoteStreamMeta((prev) => ({
            ...prev,
            [streamId]: { userId, deviceId, kind },
          }));
        }
        return;
      }
      if (eventType === "sfu.evicted") {
        const reason = String(payload.reason || "");
        cleanupCall(false);
        showVoiceNotice(
          reason === "connected_elsewhere"
            ? "Голосовая сессия перенесена на другое ваше устройство."
            : "Соединение с голосовой комнатой завершено сервером.",
        );
        return;
      }
      if (eventType === "sfu.rejoin_required") {
        scheduleSfuAutoRejoin(String(payload.reason || "rejoin_required"));
        return;
      }
      signalQueueRef.current = signalQueueRef.current
        .then(async () => {
          const pc = pcRef.current;
          if (roomId !== sfuRoomIdRef.current) return;
          const flushSfuIce = async (peerConn: RTCPeerConnection) => {
            if (!peerConn.remoteDescription || sfuPendingIceRef.current.length === 0) return;
            const queued = sfuPendingIceRef.current.splice(0, sfuPendingIceRef.current.length);
            for (const cand of queued) {
              try {
                await peerConn.addIceCandidate(cand);
              } catch {}
            }
          };
          const flushOutboundSfuIce = () => {
            if (!sfuRoomIdRef.current || sfuOutboundIceRef.current.length === 0) return;
            const queued = sfuOutboundIceRef.current.splice(0, sfuOutboundIceRef.current.length);
            for (const cand of queued) {
              sendWsEvent(wsRef.current, "sfu.ice", {
                room_id: sfuRoomIdRef.current,
                candidate: cand,
              });
            }
          };
          if (eventType === "sfu.answer" && pc && typeof payload.sdp === "string") {
            await pc.setRemoteDescription({ type: "answer", sdp: payload.sdp });
            sfuJoinedRef.current = true;
            await flushSfuIce(pc);
            flushOutboundSfuIce();
          } else if (eventType === "sfu.offer" && pc && typeof payload.sdp === "string") {
            if (pc.signalingState !== "stable") {
              try {
                await pc.setLocalDescription({ type: "rollback" });
              } catch {}
            }
            await pc.setRemoteDescription({ type: "offer", sdp: payload.sdp });
            applyE2EEPreferencesToVideoTransceivers(pc);
            await flushSfuIce(pc);
            const ans = await pc.createAnswer();
            await pc.setLocalDescription(ans);
            sendWsEvent(wsRef.current, "sfu.answer", { room_id: roomId, sdp: ans.sdp });
          } else if (eventType === "sfu.ice" && pc && payload.candidate && typeof payload.candidate === "object") {
            const cand = payload.candidate as RTCIceCandidateInit;
            if (!pc.remoteDescription) {
              sfuPendingIceRef.current.push(cand);
            } else {
              await pc.addIceCandidate(cand);
            }
          } else if (eventType === "sfu.peer_left" && pc) {
            pruneInactiveRemoteStreams(pc);
          } else if (eventType === "sfu.error") {
            const errText = String(payload.error || "unknown");
            if (errText.toLowerCase().includes("peer not found")) {
              scheduleSfuAutoRejoin("peer_not_found");
              return;
            }
            setCallError(`Ошибка SFU: ${errText}`);
          }
        })
        .catch((err) => {
          logger.warn("RTC", `SFU event ${eventType} handling error`, err instanceof Error ? err.message : String(err));
        });
    },
    [
      applyE2EEPreferencesToVideoTransceivers,
      cleanupCall,
      pruneInactiveRemoteStreams,
      scheduleSfuAutoRejoin,
      setCallError,
      showVoiceNotice,
      wsRef,
    ],
  );

  return {
    callStatus,
    callTopology,
    voiceRooms,
    activeVoiceChannelId,
    deafened,
    localSpeaking,
    remoteSpeaking,
    voiceNotice,
    remoteStreamMeta,
    pttActive,
    shouldUseSfu: (participantCount: number) =>
      selectCallTopology(participantCount, clientSettingsRef.current.sfuEnabled !== false) === "sfu",
    callConnectedAt,
    iceState,
    callConnectionInfo: getCallConnectionInfo(iceState),
    showStreamSettings,
    setShowStreamSettings,
    callInputDevices,
    callDeviceError,
    streamAudioPrefs,
    setStreamAudioPrefs,
    streamStats,
    packetLossPct,
    audioDiagnostics,
    floatingCall,
    setFloatingCall,
    floatingPos,
    setFloatingPos,
    mediaE2eeActive,
    mediaE2EEForCallRef,
    incomingCall,
    disconnectedCallPeer,
    dismissDisconnectedCallPeer,
    reconnectCall,
    micOn,
    camOn,
    screenOn,
    localStream,
    screenStream,
    remoteStreams,
    fullscreenStream,
    setFullscreenStream,
    peerUserIdRef,
    cleanupCall,
    startCall,
    acceptCall,
    rejectCall,
    toggleMic,
    toggleDeafen,
    changeCallInputDevice,
    toggleCam,
    toggleScreenShare,
    applyLiveCallSettings,
    restartIce,
    joinSfuRoom,
    joinVoiceChannel,
    leaveVoiceChannel,
    switchVoiceChannel,
    handleIncomingVoiceEvent,
    handleIncomingSfuEvent,
    handleIncomingCallSignal,
    handleIncomingCallClaimed,
    handleWsReconnected,
    ensureGroupP2PFileChannel,
    closeGroupP2PFileChannel,
    pendingFileP2PConnect,
    acceptIncomingFileP2P,
    rejectIncomingFileP2P,
  };
}

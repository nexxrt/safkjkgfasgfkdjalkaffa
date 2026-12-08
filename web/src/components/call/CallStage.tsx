"use client";

import React, { memo, useRef, useState } from "react";
import {
  Monitor,
  Paperclip,
  PhoneOff,
  PictureInPicture2,
  Sliders,
  Video,
  VideoOff,
  Volume2,
  X,
} from "lucide-react";
import type { Member } from "@/lib/chat-types";
import type { ClientSettings } from "@/components/SettingsModal";
import type { CallConnectionInfo } from "@/lib/call-diagnostics";
import type { P2PReceivedFile } from "@/lib/p2p-file-transfer";
import { formatBytes } from "@/lib/app-types";
import { VideoTile, AudioStreamTile } from "@/components/call/MediaTiles";
import { MicLevelButton } from "@/components/call/MicLevelButton";
import { CallDurationTimer } from "@/components/call/CallDurationTimer";
import { useDragResize } from "@/hooks/useDragResize";

export interface CallStageProps {
  callStatus: "idle" | "calling" | "ringing" | "connected";
  callConnectedAt: number | null;
  iceState: string;
  mediaE2eeActive: boolean;
  mediaE2eePending: boolean;
  callConnectionInfo: CallConnectionInfo;
  floatingCall: boolean;
  floatingPos: { x: number; y: number };
  callStageHeight: number;
  remoteStreams: { id: string; stream: MediaStream }[];
  peerUserId: string | null;
  memberMap: Record<string, Member>;
  streamAudioPrefs: Record<string, { volume: number; muted: boolean }>;
  streamStats: {
    inRes: string;
    inFps: number;
    inBitrateMbps: string;
    inCodec: string;
    outRes: string;
    outFps: number;
    outBitrateMbps: string;
    outCodec: string;
    encoder: string;
    rttMs: number | null;
  };
  pingMs: number;
  screenOn: boolean;
  screenStream: MediaStream | null;
  camOn: boolean;
  micOn: boolean;
  pttActive?: boolean;
  localStream: MediaStream | null;
  clientSettings: ClientSettings;
  showStreamSettings: boolean;
  callInputDevices: MediaDeviceInfo[];
  callDeviceError: string | null;
  p2pPendingOffer: { id: string; name: string; size: number } | null;
  p2pStatus: string | null;
  p2pReceivedFiles: P2PReceivedFile[];
  onSetFloatingCall: (next: boolean | ((prev: boolean) => boolean)) => void;
  onSetFloatingPos: (pos: { x: number; y: number }) => void;
  onSetCallStageHeight: (h: number | ((prev: number) => number)) => void;
  onRestartIce: () => Promise<void>;
  onOpenFullscreen: (stream: MediaStream) => void;
  onOpenAudioContextMenu: (x: number, y: number, targetId: string, label: string) => void;
  onToggleMic: () => void;
  onToggleCam: () => Promise<void>;
  onToggleScreenShare: () => Promise<void>;
  onToggleStreamSettings: () => void;
  onCloseStreamSettings: () => void;
  onChangeCallInputDevice: (kind: "audioinput" | "videoinput", deviceId: string) => Promise<void>;
  onUpdateStreamSettings: (next: ClientSettings) => void;
  onSendP2PFile: (file: File) => void;
  onOpenSoundpad: () => void;
  onHangup: () => void;
  onP2PDecision: (accept: boolean) => void;
  onRemoveP2PFile: (id: string) => void;
}

export const CallStage = memo(function CallStage({
  callStatus,
  callConnectedAt,
  iceState,
  mediaE2eeActive,
  mediaE2eePending,
  callConnectionInfo,
  floatingCall,
  floatingPos,
  callStageHeight,
  remoteStreams,
  peerUserId,
  memberMap,
  streamAudioPrefs,
  streamStats,
  pingMs,
  screenOn,
  screenStream,
  camOn,
  micOn,
  pttActive = false,
  localStream,
  clientSettings,
  showStreamSettings,
  callInputDevices,
  callDeviceError,
  p2pPendingOffer,
  p2pStatus,
  p2pReceivedFiles,
  onSetFloatingCall,
  onSetFloatingPos,
  onSetCallStageHeight,
  onRestartIce,
  onOpenFullscreen,
  onOpenAudioContextMenu,
  onToggleMic,
  onToggleCam,
  onToggleScreenShare,
  onToggleStreamSettings,
  onCloseStreamSettings,
  onChangeCallInputDevice,
  onUpdateStreamSettings,
  onSendP2PFile,
  onOpenSoundpad,
  onHangup,
  onP2PDecision,
  onRemoveP2PFile,
}: CallStageProps) {
  const [selfSpeaking, setSelfSpeaking] = useState(false);
  const p2pInputRef = useRef<HTMLInputElement | null>(null);
  const startDrag = useDragResize();

  if (callStatus === "idle") return null;

  return (
    <div
      data-testid="active-call-stage"
      data-floating={floatingCall ? "true" : "false"}
      style={floatingCall ? { right: floatingPos.x, bottom: floatingPos.y } : undefined}
      className={
        floatingCall
          ? "fixed z-40 w-80 rounded-2xl border border-zinc-700 bg-[#111214]/95 p-3 shadow-2xl backdrop-blur sm:w-96"
          : "relative border-b border-zinc-800 bg-[#111214] p-3"
      }
    >
      <div
        onMouseDown={
          floatingCall
            ? (e) => {
                const sx = e.clientX;
                const sy = e.clientY;
                const start = { ...floatingPos };
                startDrag((ev) => {
                  onSetFloatingPos({
                    x: Math.max(8, start.x - (ev.clientX - sx)),
                    y: Math.max(8, start.y - (ev.clientY - sy)),
                  });
                });
              }
            : undefined
        }
        className={`mb-2 flex items-center justify-between text-xs text-zinc-400 ${floatingCall ? "cursor-move" : ""}`}
      >
        <span className="flex items-center gap-1.5 font-medium text-emerald-400">
          <span
            className={`h-2 w-2 rounded-full ${
              callStatus === "connected" ? "bg-emerald-500" : "bg-amber-400 animate-pulse"
            }`}
          />
          {callStatus === "calling"
            ? "Вызов..."
            : callStatus === "ringing"
              ? "Входящий..."
              : mediaE2eeActive
                ? "Звонок (E2EE Media v4 + DTLS-SRTP)"
                : mediaE2eePending
                  ? "Звонок (проверка E2EE + DTLS-SRTP)"
                  : "Звонок (DTLS-SRTP)"}
          {clientSettings.pushToTalk && callStatus === "connected" && (
            <span
              data-testid="ptt-status-pill"
              className={`ml-1 rounded px-1.5 py-0.5 text-[10px] font-bold ${
                pttActive ? "bg-emerald-500/25 text-emerald-300" : "bg-zinc-800 text-zinc-400"
              }`}
            >
              {pttActive ? "PTT: В ЭФИРЕ" : "PTT"}
            </span>
          )}
        </span>
        <div className="flex items-center gap-2 text-[11px] text-zinc-400">
          <span>ICE: {iceState}</span>
          {(iceState === "checking" || iceState === "disconnected" || iceState === "failed") && (
            <button
              onClick={() => void onRestartIce()}
              className="rounded bg-zinc-800 px-2 py-0.5 text-[10px] text-amber-300 hover:bg-zinc-700"
            >
              Переподключить ICE
            </button>
          )}
          <CallDurationTimer callStatus={callStatus} callConnectedAt={callConnectedAt} />
          <button
            data-testid="floating-call-btn"
            onClick={async () => {
              const android =
                typeof window !== "undefined"
                  ? ((window as unknown as { HyperCordAndroid?: { enterPip?: () => void } }).HyperCordAndroid ?? null)
                  : null;
              if (android?.enterPip) {
                android.enterPip();
                onSetFloatingCall(true);
                return;
              }
              const wv = (
                window as unknown as { chrome?: { webview?: { postMessage?: (m: unknown) => void } } }
              ).chrome?.webview;
              if (wv?.postMessage) {
                const next = !floatingCall;
                wv.postMessage({ type: "pip.toggle", active: next });
                onSetFloatingCall(next);
                return;
              }
              if (typeof document !== "undefined" && document.pictureInPictureEnabled) {
                try {
                  if (document.pictureInPictureElement) {
                    await document.exitPictureInPicture();
                    onSetFloatingCall(false);
                    return;
                  }
                  const vid = document.querySelector('[data-testid="active-call-stage"] video') as HTMLVideoElement | null;
                  if (vid && vid.readyState >= 1 && vid.videoWidth > 0) {
                    await vid.requestPictureInPicture();
                    return;
                  }
                } catch {}
              }
              onSetFloatingCall((v) => !v);
            }}
            title={floatingCall ? "Закрепить обратно" : "Картинка в картинке (PiP)"}
            className="rounded p-1 text-zinc-300 hover:bg-zinc-800 hover:text-white"
          >
            <PictureInPicture2 className="h-3.5 w-3.5" />
          </button>
        </div>
      </div>

      <div
        data-testid="call-connection-status"
        role="status"
        className={`mb-2 rounded-md border px-2.5 py-1.5 text-[11px] ${
          callConnectionInfo.tone === "good"
            ? "border-emerald-800/70 bg-emerald-950/30 text-emerald-200"
            : callConnectionInfo.tone === "error"
              ? "border-rose-800/70 bg-rose-950/30 text-rose-200"
              : callConnectionInfo.tone === "warning"
                ? "border-amber-800/70 bg-amber-950/30 text-amber-200"
                : "border-zinc-700 bg-zinc-900/70 text-zinc-300"
        }`}
      >
        <span className="font-semibold">{callConnectionInfo.label}</span>
        <span className="ml-1.5">{callConnectionInfo.hint}</span>
      </div>

      <div style={{ height: floatingCall ? 150 : callStageHeight }} className="flex gap-2">
        {remoteStreams.map((rs, idx) => {
          const hasVideo = rs.stream.getVideoTracks().some((t) => t.readyState === "live");
          const peerMember = peerUserId ? memberMap[peerUserId] : undefined;
          const peerName = peerMember?.display_name || peerMember?.username || "Собеседник";
          const lbl = idx === 0 ? peerName : `Экран (${peerName})`;
          const peerPref = peerUserId ? streamAudioPrefs[peerUserId] : undefined;
          const streamPref = streamAudioPrefs[rs.id];
          const effMuted = Boolean(streamPref?.muted || (idx === 0 && peerPref?.muted));
          const effVol = streamPref?.volume ?? (idx === 0 ? peerPref?.volume : undefined) ?? 1;
          const rxDebug = [
            streamStats.inRes || "",
            `${streamStats.inFps} FPS`,
            `${streamStats.inBitrateMbps} Mbps`,
            streamStats.inCodec || "",
            `${streamStats.rttMs ?? pingMs} ms`,
          ]
            .filter(Boolean)
            .join(" • ");
          return hasVideo ? (
            <div
              key={rs.id}
              onContextMenu={(e) => {
                e.preventDefault();
                onOpenAudioContextMenu(e.clientX, e.clientY, rs.id, lbl);
              }}
              className="relative flex-1 overflow-hidden rounded-lg bg-black"
            >
              <VideoTile
                stream={rs.stream}
                mirror={false}
                muted={effMuted}
                volume={effVol}
                audioOutputId={clientSettings.audioOutputId}
                label={lbl}
                statsText={rxDebug}
                onFullscreen={() => onOpenFullscreen(rs.stream)}
              />
            </div>
          ) : (
            <AudioStreamTile
              key={rs.id}
              stream={rs.stream}
              muted={effMuted}
              volume={effVol}
              avatarUrl={peerMember?.avatar_url}
              audioOutputId={clientSettings.audioOutputId}
              label={lbl}
              onContextMenu={(e) => {
                e.preventDefault();
                onOpenAudioContextMenu(e.clientX, e.clientY, rs.id, lbl);
              }}
            />
          );
        })}

        {screenOn && screenStream && screenStream.getVideoTracks().some((t) => t.readyState === "live") && (
          <div className="relative flex-1 overflow-hidden rounded-lg bg-black">
            <VideoTile
              stream={screenStream}
              mirror={false}
              muted={true}
              label="Ваш экран"
              statsText={[
                streamStats.outRes || "",
                `${streamStats.outFps} FPS`,
                `${streamStats.outBitrateMbps} Mbps`,
                streamStats.outCodec || clientSettings.videoCodec,
                streamStats.encoder || "",
                `${streamStats.rttMs ?? pingMs} ms`,
              ]
                .filter(Boolean)
                .join(" • ")}
              onFullscreen={() => onOpenFullscreen(screenStream)}
            />
          </div>
        )}

        {camOn && localStream && localStream.getVideoTracks().some((t) => t.readyState === "live") && (
          <div
            style={{
              backgroundColor: clientSettings.callBgColor || "#000000",
              backgroundImage: clientSettings.callBgImage ? `url(${clientSettings.callBgImage})` : undefined,
              backgroundSize: "cover",
              backgroundPosition: "center",
              borderColor: clientSettings.callBorderColor || "#5865F2",
            }}
            className={`relative w-52 overflow-hidden rounded-lg border-2 transition-shadow ${
              selfSpeaking ? "ring-2 ring-emerald-400 shadow-[0_0_12px_rgba(52,211,153,0.45)]" : ""
            }`}
          >
            <VideoTile
              stream={localStream}
              mirror={true}
              label="Вы"
              onFullscreen={() => onOpenFullscreen(localStream)}
            />
          </div>
        )}

        {remoteStreams.length === 0 && !screenStream && !(camOn && localStream) && (
          <div className="flex flex-1 items-center justify-center rounded-lg bg-zinc-900/80 text-xs text-zinc-400">
            Ожидание медиапотока...
          </div>
        )}
      </div>

      <div className="mt-2 flex items-center justify-center gap-2">
        <MicLevelButton
          localStream={localStream}
          micOn={micOn}
          callStatus={callStatus}
          onToggleMic={onToggleMic}
          onSpeakingChange={setSelfSpeaking}
        />
        <button
          data-testid="toggle-cam-btn"
          onClick={() => void onToggleCam()}
          className={`rounded-full p-2.5 ${camOn ? "bg-indigo-600" : "bg-zinc-700"}`}
        >
          {camOn ? <Video className="h-4 w-4" /> : <VideoOff className="h-4 w-4" />}
        </button>
        <div className="relative flex items-center">
          <button
            data-testid="toggle-screen-btn"
            onClick={() => void onToggleScreenShare()}
            className={`rounded-l-full p-2.5 ${screenOn ? "bg-emerald-600" : "bg-zinc-700"}`}
          >
            <Monitor className="h-4 w-4" />
          </button>
          <button
            data-testid="stream-settings-btn"
            onClick={onToggleStreamSettings}
            title="Устройства и настройки трансляции"
            aria-expanded={showStreamSettings}
            className="rounded-r-full border-l border-zinc-800 bg-zinc-700 p-2.5 hover:bg-zinc-600"
          >
            <Sliders className="h-4 w-4" />
          </button>
          {showStreamSettings && (
            <div
              data-testid="stream-settings-popover"
              className="absolute bottom-12 left-1/2 z-50 max-h-[75vh] w-80 -translate-x-1/2 space-y-2.5 overflow-y-auto rounded-xl border border-zinc-700 bg-[#2b2d31] p-3 text-xs shadow-2xl"
            >
              <div className="flex items-center justify-between">
                <span className="text-[11px] font-bold uppercase text-zinc-400">Устройства и трансляция</span>
                <button onClick={onCloseStreamSettings}>
                  <X className="h-3.5 w-3.5 text-zinc-400" />
                </button>
              </div>
              <div className="space-y-2 border-b border-zinc-700 pb-2.5">
                <div>
                  <label htmlFor="call-audio-input" className="mb-0.5 block text-[10px] text-zinc-400">
                    Микрофон
                  </label>
                  <select
                    id="call-audio-input"
                    data-testid="call-audio-input"
                    value={clientSettings.audioInputId}
                    onChange={(event) => void onChangeCallInputDevice("audioinput", event.target.value)}
                    className="w-full rounded border border-zinc-700 bg-[#1e1f22] px-2 py-1 text-white"
                  >
                    {clientSettings.audioInputId &&
                      !callInputDevices.some(
                        (device) => device.kind === "audioinput" && device.deviceId === clientSettings.audioInputId,
                      ) && <option value={clientSettings.audioInputId}>Ранее выбранный микрофон недоступен</option>}
                    <option value="">Микрофон по умолчанию</option>
                    {callInputDevices
                      .filter((device) => device.kind === "audioinput")
                      .map((device, index) => (
                        <option key={`${device.deviceId}:${index}`} value={device.deviceId}>
                          {device.label || `Микрофон ${index + 1}`}
                        </option>
                      ))}
                  </select>
                </div>
                <div>
                  <label htmlFor="call-video-input" className="mb-0.5 block text-[10px] text-zinc-400">
                    Камера
                  </label>
                  <select
                    id="call-video-input"
                    data-testid="call-video-input"
                    value={clientSettings.videoInputId}
                    onChange={(event) => void onChangeCallInputDevice("videoinput", event.target.value)}
                    className="w-full rounded border border-zinc-700 bg-[#1e1f22] px-2 py-1 text-white"
                  >
                    {clientSettings.videoInputId &&
                      !callInputDevices.some(
                        (device) => device.kind === "videoinput" && device.deviceId === clientSettings.videoInputId,
                      ) && <option value={clientSettings.videoInputId}>Ранее выбранная камера недоступна</option>}
                    <option value="">Камера по умолчанию</option>
                    {callInputDevices
                      .filter((device) => device.kind === "videoinput")
                      .map((device, index) => (
                        <option key={`${device.deviceId}:${index}`} value={device.deviceId}>
                          {device.label || `Камера ${index + 1}`}
                        </option>
                      ))}
                  </select>
                </div>
                {callDeviceError ? (
                  <p role="status" className="text-[10px] text-amber-300">
                    {callDeviceError}
                  </p>
                ) : (
                  <p className="text-[10px] text-zinc-500">
                    Если разрешение ещё не выдано, названия устройств могут быть скрыты браузером. Выбор сохраняется только на этом устройстве.
                  </p>
                )}
              </div>
              <div className="grid grid-cols-2 gap-2">
                <div>
                  <label className="mb-0.5 block text-[10px] text-zinc-400">Разрешение</label>
                  <select
                    value={clientSettings.screenResolution}
                    onChange={(e) =>
                      onUpdateStreamSettings({
                        ...clientSettings,
                        screenResolution: e.target.value as ClientSettings["screenResolution"],
                      })
                    }
                    className="w-full rounded border border-zinc-700 bg-[#1e1f22] px-2 py-1 text-white"
                  >
                    <option value="720p">720p</option>
                    <option value="1080p">1080p</option>
                    <option value="1440p">1440p</option>
                    <option value="4k">4K</option>
                  </select>
                </div>
                <div>
                  <label className="mb-0.5 block text-[10px] text-zinc-400">FPS</label>
                  <select
                    value={clientSettings.screenFps}
                    onChange={(e) =>
                      onUpdateStreamSettings({
                        ...clientSettings,
                        screenFps: e.target.value as ClientSettings["screenFps"],
                      })
                    }
                    className="w-full rounded border border-zinc-700 bg-[#1e1f22] px-2 py-1 text-white"
                  >
                    <option value="15">15</option>
                    <option value="30">30</option>
                    <option value="60">60</option>
                    <option value="120">120</option>
                    <option value="144">144</option>
                    <option value="240">240</option>
                  </select>
                </div>
                <div>
                  <label className="mb-0.5 block text-[10px] text-zinc-400">Кодек</label>
                  <select
                    value={clientSettings.mediaE2EE ? "VP8" : clientSettings.videoCodec}
                    disabled={clientSettings.mediaE2EE}
                    onChange={(e) =>
                      onUpdateStreamSettings({
                        ...clientSettings,
                        videoCodec: e.target.value as ClientSettings["videoCodec"],
                      })
                    }
                    className="w-full rounded border border-zinc-700 bg-[#1e1f22] px-2 py-1 text-white"
                  >
                    <option value="AV1">AV1</option>
                    <option value="auto">Авто</option>
                    <option value="H264">H.264</option>
                    <option value="VP9">VP9</option>
                    <option value="VP8">VP8</option>
                  </select>
                  {clientSettings.mediaE2EE && (
                    <p className="mt-1 text-[10px] text-amber-300">
                      Дополнительное E2EE использует VP8; выбор кодека заблокирован до отключения E2EE.
                    </p>
                  )}
                </div>
                <div>
                  <label className="mb-0.5 block text-[10px] text-zinc-400">Битрейт</label>
                  <select
                    value={clientSettings.screenBitrateKbps}
                    onChange={(e) =>
                      onUpdateStreamSettings({
                        ...clientSettings,
                        screenBitrateKbps: e.target.value as ClientSettings["screenBitrateKbps"],
                      })
                    }
                    className="w-full rounded border border-zinc-700 bg-[#1e1f22] px-2 py-1 text-white"
                  >
                    <option value="2500">2.5M</option>
                    <option value="6000">6M</option>
                    <option value="15000">15M</option>
                    <option value="30000">30M</option>
                    <option value="50000">50M</option>
                    <option value="100000">100M</option>
                  </select>
                </div>
              </div>
            </div>
          )}
        </div>
        {callStatus === "connected" && (
          <>
            <input
              ref={p2pInputRef}
              type="file"
              className="hidden"
              onChange={(e) => {
                const f = e.target.files?.[0];
                if (f) onSendP2PFile(f);
                e.target.value = "";
              }}
            />
            <button
              data-testid="p2p-file-btn"
              onClick={() => p2pInputRef.current?.click()}
              title="Передать файл напрямую (P2P DataChannel)"
              className="rounded-full bg-zinc-700 p-2.5 hover:bg-indigo-600"
            >
              <Paperclip className="h-4 w-4" />
            </button>
            <button
              data-testid="call-soundpad-btn"
              onClick={onOpenSoundpad}
              title="Soundpad"
              className="rounded-full bg-zinc-700 p-2.5 hover:bg-indigo-600"
            >
              <Volume2 className="h-4 w-4" />
            </button>
          </>
        )}
        <button data-testid="hangup-call" onClick={onHangup} className="rounded-full bg-rose-600 p-2.5 hover:bg-rose-500">
          <PhoneOff className="h-4 w-4" />
        </button>
      </div>

      {p2pPendingOffer && (
        <div
          data-testid="p2p-confirm-modal"
          className="mt-2 flex flex-wrap items-center justify-center gap-3 rounded-lg border border-indigo-500/50 bg-[#1e1f22] px-3 py-2 text-xs"
        >
          <span className="text-zinc-200">
            Входящий P2P-файл: <strong>{p2pPendingOffer.name}</strong> ({formatBytes(p2pPendingOffer.size)}). Принять?
          </span>
          <div className="flex gap-2">
            <button
              data-testid="p2p-accept-btn"
              onClick={() => onP2PDecision(true)}
              className="rounded bg-emerald-600 px-3 py-1 font-semibold text-white hover:bg-emerald-500"
            >
              Принять
            </button>
            <button
              data-testid="p2p-reject-btn"
              onClick={() => onP2PDecision(false)}
              className="rounded bg-rose-600 px-3 py-1 font-semibold text-white hover:bg-rose-500"
            >
              Отклонить
            </button>
          </div>
        </div>
      )}

      {(p2pStatus || p2pReceivedFiles.length > 0) && (
        <div
          data-testid="p2p-transfer-banner"
          className="mt-2 flex flex-wrap items-center justify-center gap-2 text-xs text-indigo-300"
        >
          {p2pStatus && <span>{p2pStatus}</span>}
          {p2pReceivedFiles.map((receivedFile) => (
            <span
              key={receivedFile.id}
              className="inline-flex items-center gap-1 rounded bg-emerald-950/70 px-2 py-1 text-emerald-100"
            >
              <a href={receivedFile.url} download={receivedFile.name} className="font-semibold hover:underline">
                Скачать {receivedFile.name} ({formatBytes(receivedFile.size)})
              </a>
              <button
                type="button"
                aria-label={`Убрать ${receivedFile.name}`}
                title="Убрать из списка загрузок"
                onClick={() => onRemoveP2PFile(receivedFile.id)}
                className="rounded px-1 text-emerald-200 hover:bg-emerald-800"
              >
                ×
              </button>
            </span>
          ))}
        </div>
      )}

      <div
        data-testid="call-stage-resizer"
        title="Потяните, чтобы изменить высоту области звонка"
        onMouseDown={(e) => {
          e.preventDefault();
          const startY = e.clientY;
          const startH = callStageHeight;
          startDrag(
            (ev) => onSetCallStageHeight(Math.max(140, Math.min(520, startH + (ev.clientY - startY)))),
            () => {
              onSetCallStageHeight((h) => {
                try {
                  localStorage.setItem("hc_call_stage_height", String(h));
                } catch {}
                return h;
              });
            },
          );
        }}
        className="mt-2 h-1.5 w-full cursor-row-resize rounded bg-transparent transition-colors hover:bg-indigo-500/60"
      />
    </div>
  );
});

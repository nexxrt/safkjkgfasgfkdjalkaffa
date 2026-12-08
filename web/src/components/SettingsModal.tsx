"use client";

import React, { useEffect, useRef, useState } from "react";
import dynamic from "next/dynamic";
import {
  Bell,
  Bot,
  Camera,
  Check,
  Cpu,
  Download,
  HardDrive,
  Hash,
  Key,
  LogOut,
  Mic,
  Monitor,
  Palette,
  Play,
  RefreshCw,
  Shield,
  Smile,
  Terminal,
  Trash2,
  Upload,
  User,
  Video,
  Volume2,
  X,
} from "lucide-react";
import { soundManager } from "@/lib/sound";
import { logger, type LogLevel } from "@/lib/logger";
const AdminMcpKeysTab = dynamic(
  () => import("@/components/AdminMcpKeysTab").then((m) => m.AdminMcpKeysTab),
  { ssr: false },
);
const AdminBotsTab = dynamic(
  () => import("@/components/AdminBotsTab").then((m) => m.AdminBotsTab),
  { ssr: false },
);
const SecurityV2Panel = dynamic(
  () => import("@/components/SecurityV2Panel").then((m) => m.SecurityV2Panel),
  { ssr: false },
);
import type { AdminChannelOption, AdminMemberOption } from "@/lib/mcp-admin";
import { fetchActiveDevices, type ActiveDevice } from "@/lib/device-sessions";
import {
  DEFAULT_PROFILE_FIELDS,
  extractProfileFromMember,
  PROFILE_SETTING_KEYS,
  stripProfileSettings,
} from "@/lib/profile-settings";
import { formatPttKeyLabel } from "@/lib/push-to-talk";

export type SettingsTab =
  | "profile"
  | "voice"
  | "appearance"
  | "notifications"
  | "security"
  | "files"
  | "logs"
  | "mcp_keys"
  | "bots";

export interface ClientSettings {
  audioInputId: string;
  audioOutputId: string;
  videoInputId: string;
  echoCancellation: boolean;
  noiseSuppression: boolean;
  rnnoiseEnabled?: boolean;
  autoGainControl: boolean;
  stereoAudio: boolean;
  pushToTalk?: boolean;
  pttKey?: string;
  sfuEnabled?: boolean;
  audioBitrateKbps: "32" | "64" | "128" | "256";
  hardwareAcceleration: boolean;
  videoCodec: "auto" | "AV1" | "H264" | "VP9" | "VP8";
  cameraResolution: "480p" | "720p" | "1080p" | "1440p" | "4k";
  cameraFps: "30" | "60" | "120" | "240";
  screenResolution: "720p" | "1080p" | "1440p" | "4k";
  screenFps: "15" | "30" | "60" | "120" | "144" | "240";
  screenBitrateKbps: "2500" | "6000" | "15000" | "30000" | "50000" | "100000";
  degradationPreference: "balanced" | "maintain-framerate" | "maintain-resolution";
  experimentalStreamBoost: boolean;
  mediaE2EE: boolean;
  screenAudio: boolean;
  messageSounds: boolean;
  callSounds: boolean;
  callNotifyMode: "always" | "foreground_only" | "never";
  enableFx: boolean;
  chatMode: "cozy" | "compact";
  fontSize: "sm" | "base" | "lg";
  displayName: string;
  bio: string;
  avatarColor: string;
  avatarUrl?: string;
  statusText: string;
  statusColor: string;
  callBgColor: string;
  callBgImage: string;
  callBorderColor: string;
  logLevel: LogLevel;
}

const DEFAULT_SETTINGS: ClientSettings = {
  audioInputId: "",
  audioOutputId: "",
  videoInputId: "",
  echoCancellation: true,
  noiseSuppression: true,
  rnnoiseEnabled: false,
  autoGainControl: true,
  stereoAudio: false,
  pushToTalk: false,
  pttKey: "KeyV",
  sfuEnabled: true,
  audioBitrateKbps: "64",
  hardwareAcceleration: true,
  videoCodec: "AV1",
  cameraResolution: "720p",
  cameraFps: "60",
  screenResolution: "1080p",
  screenFps: "60",
  screenBitrateKbps: "15000",
  degradationPreference: "maintain-framerate",
  experimentalStreamBoost: false,
  mediaE2EE: false,
  screenAudio: true,
  messageSounds: true,
  callSounds: true,
  callNotifyMode: "always",
  enableFx: true,
  chatMode: "cozy",
  fontSize: "base",
  displayName: "",
  bio: "Пользователь HyperCord",
  avatarColor: "#5865F2",
  statusText: "",
  statusColor: "#5865F2",
  callBgColor: "#000000",
  callBgImage: "",
  callBorderColor: "#5865F2",
  logLevel: "debug",
};

const STATUS_COLORS = ["#5865F2", "#22c55e", "#eab308", "#ef4444", "#ec4899", "#06b6d4", "#a855f7", "#64748b"];
const AVATAR_COLORS = ["#5865F2", "#3ba55d", "#faa81a", "#ed4245", "#eb459e", "#58355e", "#202225"];

export function SettingsModal({
  isOpen,
  onClose,
  token,
  blobNamesMap,
  username,
  userId,
  role,
  safetyCodeStr,
  currentEpoch,
  initialTab,
  members = [],
  channels = [],
  onGrantBotRoomKeys,
  onGrantMcpKeyRoomKeys,
  onMembersChanged,
  onReissueRoomKey,
  onSavePqcSeed,
  onLogout,
  onSaveProfile,
  onSettingsChange,
}: {
  isOpen: boolean;
  onClose: () => void;
  token?: string;
  blobNamesMap?: Record<string, string>;
  username: string;
  userId: string;
  role: string;
  safetyCodeStr: string;
  currentEpoch: number;
  initialTab?: SettingsTab;
  members?: AdminMemberOption[];
  channels?: AdminChannelOption[];
  onGrantBotRoomKeys?: (botUserId: string, identityPubkeyB64: string) => Promise<number>;
  onGrantMcpKeyRoomKeys?: (keyId: string, e2eePubkeyB64: string) => Promise<number>;
  onMembersChanged?: () => Promise<void> | void;
  onReissueRoomKey: () => Promise<void>;
  onSavePqcSeed?: (seed64: Uint8Array) => Promise<void>;
  onLogout: () => void;
  onSaveProfile: (statusText: string, statusColor: string, displayName: string, bio: string, avatarColor: string, avatarUrl: string) => Promise<void>;
  onSettingsChange: (settings: ClientSettings) => void;
}) {
  const [activeTab, setActiveTab] = useState<SettingsTab>("profile");
  const [logEntries, setLogEntries] = useState(() => logger.getEntries());
  const [uploadedFiles, setUploadedFiles] = useState<{ blob_id: string; uploader_user_id: string; size: number; created_at: number }[]>([]);
  const [filesLoading, setFilesLoading] = useState(false);
  const [activeDevices, setActiveDevices] = useState<ActiveDevice[]>([]);
  const [devicesLoading, setDevicesLoading] = useState(false);
  const [devicesError, setDevicesError] = useState<string | null>(null);
  const [revokingDeviceID, setRevokingDeviceID] = useState("");

  useEffect(() => {
    if (!isOpen) return;
    if (initialTab && ((initialTab !== "mcp_keys" && initialTab !== "bots") || role === "admin")) {
      setActiveTab(initialTab);
    } else if (role !== "admin" && (activeTab === "mcp_keys" || activeTab === "bots")) {
      setActiveTab("profile");
    }
  }, [isOpen, initialTab, role]);

  const loadFiles = async () => {
    if (!token) return;
    setFilesLoading(true);
    try {
      const r = await fetch("/api/files", { headers: { Authorization: `Bearer ${token}` } });
      if (r.ok) {
        const d = await r.json();
        const files: typeof uploadedFiles = Array.isArray(d.files) ? d.files : [];
        setUploadedFiles(role === "admin" ? files : files.filter((file) => file.uploader_user_id === userId));
      }
    } finally {
      setFilesLoading(false);
    }
  };

  useEffect(() => {
    if (isOpen && activeTab === "files") {
      loadFiles();
    }
  }, [isOpen, activeTab]);

  const loadActiveDevices = async () => {
    if (!token) return;
    setDevicesLoading(true);
    setDevicesError(null);
    try {
      setActiveDevices(await fetchActiveDevices(token));
    } catch (error) {
      setDevicesError(error instanceof Error ? error.message : "Не удалось загрузить список устройств.");
    } finally {
      setDevicesLoading(false);
    }
  };

  useEffect(() => {
    if (isOpen && activeTab === "security") {
      void loadActiveDevices();
    }
  }, [isOpen, activeTab]);

  useEffect(() => {
    if (!isOpen) return;
    setLogEntries([...logger.getEntries()]);
    return logger.subscribe(() => {
      setLogEntries([...logger.getEntries()]);
    });
  }, [isOpen]);

  // Load persisted device/app settings (never load profile fields from global storage)
  const [settings, setSettings] = useState<ClientSettings>(() => {
    if (typeof window === "undefined") return DEFAULT_SETTINGS;
    try {
      const raw = localStorage.getItem("hc_client_settings");
      if (raw) return { ...DEFAULT_SETTINGS, ...stripProfileSettings(JSON.parse(raw)) };
    } catch {}
    return DEFAULT_SETTINGS;
  });

  const settingsRef = useRef(settings);
  settingsRef.current = settings;

  const profileDirtyRef = useRef(false);
  const lastProfileUserRef = useRef(userId);
  const wasOpenRef = useRef(isOpen);

  useEffect(() => {
    const userChanged = lastProfileUserRef.current !== userId;
    const justOpened = isOpen && !wasOpenRef.current;
    const justClosed = !isOpen && wasOpenRef.current;
    wasOpenRef.current = isOpen;

    if (userChanged) {
      lastProfileUserRef.current = userId;
      profileDirtyRef.current = false;
    } else if (justOpened || justClosed) {
      profileDirtyRef.current = false;
    }

    if (!userChanged && !justOpened && profileDirtyRef.current) {
      return;
    }

    const currentMember = members.find((m) => m.user_id === userId);
    const nextProfile = extractProfileFromMember(currentMember, DEFAULT_PROFILE_FIELDS);
    const prev = settingsRef.current;
    if (
      prev.displayName === nextProfile.displayName &&
      prev.bio === nextProfile.bio &&
      prev.avatarColor === nextProfile.avatarColor &&
      (prev.avatarUrl || "") === nextProfile.avatarUrl &&
      prev.statusText === nextProfile.statusText &&
      prev.statusColor === nextProfile.statusColor
    ) {
      return;
    }
    const next = { ...prev, ...nextProfile };
    settingsRef.current = next;
    setSettings(next);
    onSettingsChange(next);
  }, [userId, members, isOpen, onSettingsChange]);

  // Media devices
  const [audioInputs, setAudioInputs] = useState<MediaDeviceInfo[]>([]);
  const [audioOutputs, setAudioOutputs] = useState<MediaDeviceInfo[]>([]);
  const [videoInputs, setVideoInputs] = useState<MediaDeviceInfo[]>([]);
  const [micTesting, setMicTesting] = useState(false);
  const [micVolume, setMicVolume] = useState(0);
  const [camTesting, setCamTesting] = useState(false);
  const [reissuing, setReissuing] = useState(false);
  const [saveSuccess, setSaveSuccess] = useState(false);
  const [notifyStatus, setNotifyStatus] = useState<string>("default");

  const micStreamRef = useRef<MediaStream | null>(null);
  const audioCtxRef = useRef<AudioContext | null>(null);
  const animFrameRef = useRef<number | null>(null);
  const camVideoRef = useRef<HTMLVideoElement | null>(null);
  const camStreamRef = useRef<MediaStream | null>(null);

  // Initialize devices and notification status
  useEffect(() => {
    if (!isOpen) return;

    if (typeof window !== "undefined" && "Notification" in window) {
      setNotifyStatus(Notification.permission);
    }

    const loadDevices = async () => {
      try {
        // Request temporary stream to reveal device labels if needed
        const devices = await navigator.mediaDevices.enumerateDevices();
        setAudioInputs(devices.filter((d) => d.kind === "audioinput"));
        setAudioOutputs(devices.filter((d) => d.kind === "audiooutput"));
        setVideoInputs(devices.filter((d) => d.kind === "videoinput"));
      } catch {}
    };

    loadDevices();
    navigator.mediaDevices?.addEventListener("devicechange", loadDevices);
    return () => {
      navigator.mediaDevices?.removeEventListener("devicechange", loadDevices);
    };
  }, [isOpen]);

  // Clean up mic & cam test streams on modal close
  useEffect(() => {
    if (!isOpen) {
      stopMicTest();
      stopCamTest();
    }
  }, [isOpen]);

  const saveSettings = (partial: Partial<ClientSettings>) => {
    for (const k of PROFILE_SETTING_KEYS) {
      if (k in partial) {
        profileDirtyRef.current = true;
        break;
      }
    }
    setSettings((prev) => {
      const next = { ...prev, ...partial };
      if (typeof window !== "undefined") {
        localStorage.setItem("hc_client_settings", JSON.stringify(stripProfileSettings(next)));
      }
      onSettingsChange(next);
      return next;
    });
  };

  const handleProfileSave = async () => {
    try {
      await onSaveProfile(
        settings.statusText,
        settings.statusColor,
        settings.displayName || username,
        settings.bio,
        settings.avatarColor,
        settings.avatarUrl || ""
      );
      profileDirtyRef.current = false;
      await onMembersChanged?.();
      setSaveSuccess(true);
      setTimeout(() => setSaveSuccess(false), 2000);
    } catch {}
  };

  const handleAvatarUpload = (file: File) => {
    const img = new Image();
    const objUrl = URL.createObjectURL(file);
    img.onload = () => {
      const size = 128;
      const canvas = document.createElement("canvas");
      canvas.width = size;
      canvas.height = size;
      const ctx = canvas.getContext("2d");
      if (ctx) {
        const minSide = Math.min(img.width, img.height);
        const sx = (img.width - minSide) / 2;
        const sy = (img.height - minSide) / 2;
        ctx.drawImage(img, sx, sy, minSide, minSide, 0, 0, size, size);
        const dataUrl = canvas.toDataURL("image/webp", 0.85);
        saveSettings({ avatarUrl: dataUrl });
      }
      URL.revokeObjectURL(objUrl);
    };
    img.onerror = () => URL.revokeObjectURL(objUrl);
    img.src = objUrl;
  };

  // Mic Volume Test
  const startMicTest = async () => {
    try {
      stopMicTest();
      const constraints: MediaStreamConstraints = {
        audio: settings.audioInputId ? { deviceId: { exact: settings.audioInputId } } : true,
      };
      const stream = await navigator.mediaDevices.getUserMedia(constraints);
      micStreamRef.current = stream;

      const AC = window.AudioContext || (window as unknown as { webkitAudioContext: typeof AudioContext }).webkitAudioContext;
      const ctx = new AC();
      audioCtxRef.current = ctx;

      const src = ctx.createMediaStreamSource(stream);
      const analyser = ctx.createAnalyser();
      analyser.fftSize = 256;
      src.connect(analyser);

      const buf = new Uint8Array(analyser.frequencyBinCount);
      const tick = () => {
        analyser.getByteFrequencyData(buf);
        let sum = 0;
        for (let i = 0; i < buf.length; i++) sum += buf[i];
        const avg = sum / buf.length;
        setMicVolume(Math.min(100, Math.round((avg / 128) * 100)));
        animFrameRef.current = requestAnimationFrame(tick);
      };
      setMicTesting(true);
      tick();
    } catch {
      alert("Не удалось получить доступ к микрофону");
    }
  };

  const stopMicTest = () => {
    setMicTesting(false);
    setMicVolume(0);
    if (animFrameRef.current) cancelAnimationFrame(animFrameRef.current);
    micStreamRef.current?.getTracks().forEach((t) => t.stop());
    micStreamRef.current = null;
    audioCtxRef.current?.close().catch(() => {});
    audioCtxRef.current = null;
  };

  // Camera test
  const toggleCamTest = async () => {
    if (camTesting) {
      stopCamTest();
    } else {
      try {
        const constraints: MediaStreamConstraints = {
          video: settings.videoInputId ? { deviceId: { exact: settings.videoInputId } } : true,
        };
        const stream = await navigator.mediaDevices.getUserMedia(constraints);
        camStreamRef.current = stream;
        if (camVideoRef.current) {
          camVideoRef.current.srcObject = stream;
        }
        setCamTesting(true);
      } catch {
        alert("Не удалось получить доступ к камере");
      }
    }
  };

  const stopCamTest = () => {
    setCamTesting(false);
    camStreamRef.current?.getTracks().forEach((t) => t.stop());
    camStreamRef.current = null;
    if (camVideoRef.current) camVideoRef.current.srcObject = null;
  };

  if (!isOpen) return null;

  return (
    <div
      data-testid="settings-modal"
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/75 backdrop-blur-xs p-4"
      onClick={onClose}
    >
      <div
        className="flex h-[90vh] md:h-[640px] w-[980px] max-w-full flex-col md:flex-row overflow-hidden rounded-2xl border border-zinc-700/80 bg-[#313338] shadow-2xl text-zinc-100"
        onClick={(e) => e.stopPropagation()}
      >
        {/* Left Navigation Sidebar */}
        <aside className="w-full md:w-56 shrink-0 bg-[#2b2d31] p-3 md:p-4 flex md:flex-col justify-between border-b md:border-b-0 md:border-r border-zinc-800 overflow-x-auto">
          <div className="flex md:block gap-2 md:space-y-4">
            <div className="hidden md:block text-[11px] font-bold uppercase tracking-wider text-zinc-400">Настройки пользователя</div>
            <nav className="flex md:block gap-1 md:space-y-1 shrink-0">
              <button
                onClick={() => setActiveTab("profile")}
                className={`flex items-center gap-2 rounded-lg px-3 py-2 text-xs md:text-sm font-medium transition whitespace-nowrap md:w-full ${
                  activeTab === "profile" ? "bg-zinc-700 text-white font-semibold" : "text-zinc-400 hover:bg-zinc-800 hover:text-zinc-200"
                }`}
              >
                <User className="h-4 w-4 text-indigo-400" /> Профиль
              </button>
            </nav>

            <div className="hidden md:block pt-2 text-[11px] font-bold uppercase tracking-wider text-zinc-400">Настройки приложения</div>
            <nav className="flex md:block gap-1 md:space-y-1 shrink-0">
              <button
                onClick={() => setActiveTab("voice")}
                className={`flex items-center gap-2 rounded-lg px-3 py-2 text-xs md:text-sm font-medium transition whitespace-nowrap md:w-full ${
                  activeTab === "voice" ? "bg-zinc-700 text-white font-semibold" : "text-zinc-400 hover:bg-zinc-800 hover:text-zinc-200"
                }`}
              >
                <Mic className="h-4 w-4 text-emerald-400" /> Голос и видео
              </button>
              <button
                onClick={() => setActiveTab("appearance")}
                className={`flex items-center gap-2 rounded-lg px-3 py-2 text-xs md:text-sm font-medium transition whitespace-nowrap md:w-full ${
                  activeTab === "appearance" ? "bg-zinc-700 text-white font-semibold" : "text-zinc-400 hover:bg-zinc-800 hover:text-zinc-200"
                }`}
              >
                <Palette className="h-4 w-4 text-amber-400" /> Внешний вид
              </button>
              <button
                onClick={() => setActiveTab("notifications")}
                className={`flex items-center gap-2 rounded-lg px-3 py-2 text-xs md:text-sm font-medium transition whitespace-nowrap md:w-full ${
                  activeTab === "notifications" ? "bg-zinc-700 text-white font-semibold" : "text-zinc-400 hover:bg-zinc-800 hover:text-zinc-200"
                }`}
              >
                <Bell className="h-4 w-4 text-sky-400" /> Уведомления
              </button>
            </nav>

            <div className="hidden md:block pt-2 text-[11px] font-bold uppercase tracking-wider text-zinc-400">Система</div>
            <nav className="flex md:block gap-1 md:space-y-1 shrink-0">
              <button
                onClick={() => setActiveTab("security")}
                className={`flex items-center gap-2 rounded-lg px-3 py-2 text-xs md:text-sm font-medium transition whitespace-nowrap md:w-full ${
                  activeTab === "security" ? "bg-zinc-700 text-white font-semibold" : "text-zinc-400 hover:bg-zinc-800 hover:text-zinc-200"
                }`}
              >
                <Shield className="h-4 w-4 text-rose-400" /> Ключи и E2EE
              </button>
              <button
                data-testid="tab-files"
                onClick={() => setActiveTab("files")}
                className={`flex items-center gap-2 rounded-lg px-3 py-2 text-xs md:text-sm font-medium transition whitespace-nowrap md:w-full ${
                  activeTab === "files" ? "bg-zinc-700 text-white font-semibold" : "text-zinc-400 hover:bg-zinc-800 hover:text-zinc-200"
                }`}
              >
                <HardDrive className="h-4 w-4 text-amber-400" /> Файлы
              </button>
              <button
                data-testid="tab-logs"
                onClick={() => setActiveTab("logs")}
                className={`flex items-center gap-2 rounded-lg px-3 py-2 text-xs md:text-sm font-medium transition whitespace-nowrap md:w-full ${
                  activeTab === "logs" ? "bg-zinc-700 text-white font-semibold" : "text-zinc-400 hover:bg-zinc-800 hover:text-zinc-200"
                }`}
              >
                <Terminal className="h-4 w-4 text-cyan-400" /> Логи и отладка
              </button>
            </nav>

            {role === "admin" && (
              <>
                <div className="hidden md:block pt-2 text-[11px] font-bold uppercase tracking-wider text-zinc-400">Администрирование</div>
                <nav className="flex md:block gap-1 md:space-y-1 shrink-0">
                  <button
                    data-testid="tab-admin-mcp-keys"
                    onClick={() => setActiveTab("mcp_keys")}
                    className={`flex items-center gap-2 rounded-lg px-3 py-2 text-xs md:text-sm font-medium transition whitespace-nowrap md:w-full ${
                      activeTab === "mcp_keys" ? "bg-zinc-700 text-white font-semibold" : "text-zinc-400 hover:bg-zinc-800 hover:text-zinc-200"
                    }`}
                  >
                    <Key className="h-4 w-4 text-indigo-400" /> MCP-ключи
                  </button>
                  <button
                    data-testid="tab-admin-bots"
                    onClick={() => setActiveTab("bots")}
                    className={`flex items-center gap-2 rounded-lg px-3 py-2 text-xs md:text-sm font-medium transition whitespace-nowrap md:w-full ${
                      activeTab === "bots" ? "bg-zinc-700 text-white font-semibold" : "text-zinc-400 hover:bg-zinc-800 hover:text-zinc-200"
                    }`}
                  >
                    <Bot className="h-4 w-4 text-emerald-400" /> Чат-боты
                  </button>
                </nav>
              </>
            )}
          </div>

          <button
            onClick={onLogout}
            className="hidden md:flex items-center gap-2 rounded-lg px-3 py-2 text-sm font-medium text-rose-400 hover:bg-rose-500/10 transition"
          >
            <LogOut className="h-4 w-4" /> Выйти
          </button>
        </aside>

        {/* Right Content Area */}
        <div className="flex-1 flex flex-col min-w-0 min-h-0">
          {/* Header */}
          <div className="flex items-center justify-between border-b border-zinc-800 px-6 py-4">
            <h2 className="text-lg font-bold">
              {activeTab === "profile" && "Профиль пользователя"}
              {activeTab === "voice" && "Голос, видео и демонстрация экрана"}
              {activeTab === "appearance" && "Внешний вид и спецэффекты"}
              {activeTab === "notifications" && "Уведомления и звуки"}
              {activeTab === "security" && "Сквозное шифрование (E2EE) и сессии"}
              {activeTab === "files" && "Управление загруженными файлами"}
              {activeTab === "logs" && "Логи и отладка (Verbose / Debug / Production)"}
              {activeTab === "mcp_keys" && role === "admin" && "Управление MCP-ключами доступа"}
              {activeTab === "bots" && role === "admin" && "Управление чат-ботами и E2EE-доступом"}
            </h2>
            <button onClick={onClose} className="rounded-full p-1 text-zinc-400 hover:bg-zinc-700 hover:text-white">
              <X className="h-5 w-5" />
            </button>
          </div>

          {/* Body */}
          <div className="flex-1 min-h-0 overflow-y-auto overscroll-contain p-4 md:p-6 space-y-6">
            {/* TAB 1: PROFILE */}
            {activeTab === "profile" && (
              <div className="space-y-5 max-w-xl">
                {/* Live Card Preview */}
                <div className="rounded-xl border border-zinc-700/80 bg-[#1e1f22] overflow-hidden shadow-lg">
                  <div className="h-20 bg-linear-to-r from-indigo-600 via-purple-600 to-pink-600" />
                  <div className="px-4 pb-4 relative">
                    <div
                      style={{ backgroundColor: settings.avatarColor }}
                      className="group/av relative -mt-9 mb-2 h-18 w-18 overflow-hidden rounded-full border-4 border-[#1e1f22] flex items-center justify-center text-2xl font-bold shadow-md"
                    >
                      {settings.avatarUrl ? (
                        <img src={settings.avatarUrl} alt="Avatar" className="h-full w-full object-cover" />
                      ) : (
                        (settings.displayName || username)[0].toUpperCase()
                      )}
                      <div className="absolute inset-0 hidden items-center justify-center gap-1.5 bg-black/65 group-hover/av:flex">
                        <label
                          data-testid="avatar-hover-upload"
                          title="Загрузить аватарку"
                          className="cursor-pointer rounded-full bg-zinc-800/90 p-1.5 text-white hover:bg-indigo-600"
                        >
                          <Upload className="h-3.5 w-3.5" />
                          <input
                            data-testid="avatar-upload-input"
                            type="file"
                            accept="image/*"
                            className="hidden"
                            onChange={(e) => {
                              const f = e.target.files?.[0];
                              if (f) handleAvatarUpload(f);
                              e.target.value = "";
                            }}
                          />
                        </label>
                        {settings.avatarUrl && (
                          <button
                            data-testid="avatar-hover-delete"
                            type="button"
                            title="Удалить аватарку"
                            onClick={() => saveSettings({ avatarUrl: "" })}
                            className="rounded-full bg-zinc-800/90 p-1.5 text-rose-400 hover:bg-rose-600 hover:text-white"
                          >
                            <Trash2 className="h-3.5 w-3.5" />
                          </button>
                        )}
                      </div>
                    </div>
                    <div className="flex items-start justify-between">
                      <div>
                        <div className="text-lg font-bold text-white">{settings.displayName || username}</div>
                        <div className="text-xs text-zinc-400">@{username}</div>
                      </div>
                      {settings.statusText && (
                        <span
                          style={{ backgroundColor: settings.statusColor }}
                          className="rounded-full px-2.5 py-0.5 text-xs font-semibold text-white shadow-xs"
                        >
                          {settings.statusText}
                        </span>
                      )}
                    </div>
                    <div className="mt-3 text-xs text-zinc-300 border-t border-zinc-800/80 pt-2 whitespace-pre-wrap">
                      {settings.bio || "Нет описания профиля"}
                    </div>
                  </div>
                </div>

                {/* Display Name */}
                <div>
                  <label className="block text-xs font-bold uppercase text-zinc-400 mb-1">Отображаемое имя (Ник)</label>
                  <input
                    value={settings.displayName}
                    onChange={(e) => saveSettings({ displayName: e.target.value })}
                    placeholder={username}
                    maxLength={32}
                    className="w-full rounded-lg border border-zinc-700 bg-[#1e1f22] px-3 py-2 text-sm text-white outline-none focus:border-indigo-500"
                  />
                </div>

                {/* Status Tag */}
                <div>
                  <label className="block text-xs font-bold uppercase text-zinc-400 mb-1">Пользовательский статус (тег-капсула)</label>
                  <div className="flex gap-2">
                    <input
                      value={settings.statusText}
                      onChange={(e) => saveSettings({ statusText: e.target.value })}
                      placeholder="Например: В коде / Занят / Сплю"
                      maxLength={40}
                      className="flex-1 rounded-lg border border-zinc-700 bg-[#1e1f22] px-3 py-2 text-sm text-white outline-none focus:border-indigo-500"
                    />
                    <input
                      type="color"
                      value={settings.statusColor}
                      onChange={(e) => saveSettings({ statusColor: e.target.value })}
                      className="h-10 w-12 cursor-pointer rounded-lg border border-zinc-700 bg-[#1e1f22] p-1"
                      title="Выбрать цвет"
                    />
                  </div>
                  <div className="mt-2 flex gap-1.5">
                    {STATUS_COLORS.map((c) => (
                      <button
                        key={c}
                        onClick={() => saveSettings({ statusColor: c })}
                        style={{ backgroundColor: c }}
                        className={`h-6 w-6 rounded-full transition ${settings.statusColor === c ? "ring-2 ring-white scale-110" : ""}`}
                      />
                    ))}
                  </div>
                </div>

                {/* Avatar Color */}
                <div>
                  <label className="block text-xs font-bold uppercase text-zinc-400 mb-1">Цвет фона аватара (наведите на фото выше для смены)</label>
                  <div className="flex gap-2">
                    {AVATAR_COLORS.map((c) => (
                      <button
                        key={c}
                        onClick={() => saveSettings({ avatarColor: c })}
                        style={{ backgroundColor: c }}
                        className={`h-8 w-8 rounded-full transition ${settings.avatarColor === c ? "ring-2 ring-white scale-110" : ""}`}
                      />
                    ))}
                  </div>
                </div>

                {/* Bio */}
                <div>
                  <label className="block text-xs font-bold uppercase text-zinc-400 mb-1">О себе (Bio)</label>
                  <textarea
                    value={settings.bio}
                    onChange={(e) => saveSettings({ bio: e.target.value })}
                    rows={3}
                    maxLength={200}
                    placeholder="Расскажите о себе..."
                    className="w-full rounded-lg border border-zinc-700 bg-[#1e1f22] px-3 py-2 text-sm text-white outline-none focus:border-indigo-500"
                  />
                </div>

                <div className="flex items-center gap-3 pt-2">
                  <button
                    onClick={handleProfileSave}
                    className="flex items-center gap-1.5 rounded-lg bg-indigo-600 px-4 py-2 text-sm font-semibold text-white hover:bg-indigo-500 transition shadow-md"
                  >
                    <Check className="h-4 w-4" /> Сохранить изменения
                  </button>
                  {saveSuccess && <span className="text-xs text-emerald-400 font-semibold animate-pulse">Сохранено!</span>}
                </div>
              </div>
            )}

            {/* TAB 2: VOICE & VIDEO */}
            {activeTab === "voice" && (
              <div className="space-y-6 max-w-xl">
                {/* Audio Input (Microphone) */}
                <div>
                  <label className="block text-xs font-bold uppercase text-zinc-400 mb-1 flex items-center gap-1.5">
                    <Mic className="h-4 w-4 text-emerald-400" /> Устройство ввода (Микрофон)
                  </label>
                  <select
                    value={settings.audioInputId}
                    onChange={(e) => saveSettings({ audioInputId: e.target.value })}
                    className="w-full rounded-lg border border-zinc-700 bg-[#1e1f22] px-3 py-2 text-sm text-white outline-none focus:border-indigo-500"
                  >
                    <option value="">По умолчанию</option>
                    {audioInputs.map((d, i) => (
                      <option key={d.deviceId || i} value={d.deviceId}>
                        {d.label || `Микрофон ${i + 1}`}
                      </option>
                    ))}
                  </select>

                  {/* Mic Test */}
                  <div className="mt-3 rounded-lg border border-zinc-700/80 bg-[#1e1f22] p-3">
                    <div className="flex items-center justify-between mb-2">
                      <span className="text-xs text-zinc-400 font-medium">Проверка микрофона:</span>
                      <button
                        onClick={micTesting ? stopMicTest : startMicTest}
                        className={`rounded-md px-3 py-1 text-xs font-semibold ${
                          micTesting ? "bg-rose-600 hover:bg-rose-500" : "bg-emerald-600 hover:bg-emerald-500"
                        } text-white transition`}
                      >
                        {micTesting ? "Остановить" : "Проверить"}
                      </button>
                    </div>
                    <div className="h-3 w-full rounded-full bg-zinc-800 overflow-hidden">
                      <div
                        style={{ width: `${micVolume}%` }}
                        className="h-full bg-linear-to-r from-emerald-500 to-green-400 transition-all duration-75"
                      />
                    </div>
                  </div>
                </div>

                {/* Audio Output (Speakers) */}
                <div>
                  <label className="block text-xs font-bold uppercase text-zinc-400 mb-1 flex items-center gap-1.5">
                    <Volume2 className="h-4 w-4 text-indigo-400" /> Устройство вывода (Динамики)
                  </label>
                  <div className="flex gap-2">
                    <select
                      value={settings.audioOutputId}
                      onChange={(e) => saveSettings({ audioOutputId: e.target.value })}
                      className="flex-1 rounded-lg border border-zinc-700 bg-[#1e1f22] px-3 py-2 text-sm text-white outline-none focus:border-indigo-500"
                    >
                      <option value="">По умолчанию</option>
                      {audioOutputs.map((d, i) => (
                        <option key={d.deviceId || i} value={d.deviceId}>
                          {d.label || `Динамики ${i + 1}`}
                        </option>
                      ))}
                    </select>
                    <button
                      onClick={() => soundManager.playCallConnected()}
                      className="flex items-center gap-1.5 rounded-lg bg-zinc-700 px-3 py-2 text-xs font-semibold text-zinc-200 hover:bg-zinc-600"
                      title="Воспроизвести тестовый звук"
                    >
                      <Play className="h-3.5 w-3.5" /> Проверить
                    </button>
                  </div>
                </div>

                {/* Video Input (Camera) */}
                <div>
                  <label className="block text-xs font-bold uppercase text-zinc-400 mb-1 flex items-center gap-1.5">
                    <Camera className="h-4 w-4 text-purple-400" /> Веб-камера
                  </label>
                  <div className="flex gap-2">
                    <select
                      value={settings.videoInputId}
                      onChange={(e) => saveSettings({ videoInputId: e.target.value })}
                      className="flex-1 rounded-lg border border-zinc-700 bg-[#1e1f22] px-3 py-2 text-sm text-white outline-none focus:border-indigo-500"
                    >
                      <option value="">По умолчанию</option>
                      {videoInputs.map((d, i) => (
                        <option key={d.deviceId || i} value={d.deviceId}>
                          {d.label || `Камера ${i + 1}`}
                        </option>
                      ))}
                    </select>
                    <button
                      onClick={toggleCamTest}
                      className={`flex items-center gap-1.5 rounded-lg px-3 py-2 text-xs font-semibold text-white ${
                        camTesting ? "bg-rose-600 hover:bg-rose-500" : "bg-purple-600 hover:bg-purple-500"
                      }`}
                    >
                      <Video className="h-3.5 w-3.5" /> {camTesting ? "Скрыть" : "Тест камеры"}
                    </button>
                  </div>

                  {camTesting && (
                    <div className="mt-2 h-44 w-full rounded-xl bg-black overflow-hidden border border-zinc-700 flex items-center justify-center">
                      <video ref={camVideoRef} autoPlay playsInline muted className="h-full w-full object-cover -scale-x-100" />
                    </div>
                  )}
                </div>

                {/* Audio Processing & Quality */}
                <div className="border-t border-zinc-800 pt-4 space-y-3">
                  <h4 className="text-xs font-bold uppercase text-zinc-400 flex items-center gap-1.5">
                    <Cpu className="h-4 w-4 text-emerald-400" /> Обработка звука и кодек аудио
                  </h4>
                  <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
                    {[
                      ["echoCancellation", "Эхоподавление (AEC)"] as const,
                      ["noiseSuppression", "Шумоподавление (NS)"] as const,
                      ["autoGainControl", "Авто-усиление (AGC)"] as const,
                      ["stereoAudio", "Стерео звук (48 кГц)"] as const,
                    ].map(([key, label]) => (
                      <label key={key} className="flex items-center justify-between rounded-lg border border-zinc-700/70 bg-[#1e1f22] px-3 py-2 cursor-pointer">
                        <span className="text-xs text-zinc-200">{label}</span>
                        <input
                          type="checkbox"
                          checked={settings[key]}
                          onChange={(e) => saveSettings({ [key]: e.target.checked })}
                          className="h-4 w-4 rounded border-zinc-700 bg-zinc-800 text-indigo-600"
                        />
                      </label>
                    ))}
                    <label className="flex items-center justify-between rounded-lg border border-emerald-700/50 bg-[#1e1f22] px-3 py-2 cursor-pointer">
                      <span className="text-xs text-emerald-300">AudioWorklet RNNoise (DSP)</span>
                      <input
                        data-testid="toggle-rnnoise"
                        type="checkbox"
                        checked={Boolean(settings.rnnoiseEnabled)}
                        onChange={(e) => saveSettings({ rnnoiseEnabled: e.target.checked })}
                        className="h-4 w-4 rounded border-zinc-700 bg-zinc-800 text-emerald-600"
                      />
                    </label>
                    <label className="flex items-center justify-between rounded-lg border border-indigo-700/50 bg-[#1e1f22] px-3 py-2 cursor-pointer">
                      <span className="text-xs text-indigo-300">Go-SFU (5–10 участников)</span>
                      <input
                        data-testid="toggle-sfu"
                        type="checkbox"
                        checked={settings.sfuEnabled !== false}
                        onChange={(e) => saveSettings({ sfuEnabled: e.target.checked })}
                        className="h-4 w-4 rounded border-zinc-700 bg-zinc-800 text-indigo-600"
                      />
                    </label>
                  </div>
                  <div className="rounded-lg border border-zinc-700/70 bg-[#1e1f22] p-3 space-y-2">
                    <div className="flex items-center justify-between">
                      <div>
                        <div className="text-xs font-semibold text-zinc-200">Режим рации (Push-to-Talk)</div>
                        <div className="text-[11px] text-zinc-400">
                          Микрофон включается только при удержании клавиши (работает и через глобальный хоткей в десктоп-клиенте)
                        </div>
                      </div>
                      <input
                        data-testid="toggle-ptt"
                        type="checkbox"
                        checked={Boolean(settings.pushToTalk)}
                        onChange={(e) => saveSettings({ pushToTalk: e.target.checked })}
                        className="h-4 w-4 rounded border-zinc-700 bg-zinc-800 text-indigo-600"
                      />
                    </div>
                    {settings.pushToTalk && (
                      <div className="flex items-center justify-between gap-2 border-t border-zinc-800 pt-2">
                        <span className="text-[11px] text-zinc-400">Клавиша активации:</span>
                        <input
                          data-testid="ptt-key-input"
                          readOnly
                          value={formatPttKeyLabel(settings.pttKey)}
                          onKeyDown={(e) => {
                            e.preventDefault();
                            if (e.code && e.code !== "Escape") {
                              saveSettings({ pttKey: e.code });
                            }
                          }}
                          title="Нажмите любую клавишу для переназначения"
                          className="w-28 cursor-pointer rounded border border-indigo-500/60 bg-[#2b2d31] px-2 py-1 text-center font-mono text-xs font-bold text-indigo-300 outline-none focus:ring-2 focus:ring-indigo-500"
                        />
                      </div>
                    )}
                  </div>
                  <div>
                    <label className="block text-[11px] text-zinc-400 mb-1">Битрейт голоса (Opus)</label>
                    <select
                      value={settings.audioBitrateKbps}
                      onChange={(e) => saveSettings({ audioBitrateKbps: e.target.value as ClientSettings["audioBitrateKbps"] })}
                      className="w-full rounded-lg border border-zinc-700 bg-[#1e1f22] px-3 py-2 text-sm text-white outline-none"
                    >
                      <option value="32">32 kbps (Экономия)</option>
                      <option value="64">64 kbps (Стандарт)</option>
                      <option value="128">128 kbps (Высокое качество)</option>
                      <option value="256">256 kbps (Студийный / Музыка)</option>
                    </select>
                  </div>
                  <p className="mt-2 text-[11px] leading-relaxed text-zinc-500">
                    Opus — lossy-кодек: 256 kbps stereo даёт высокое качество, но не lossless. Для музыки отключите AEC/NS/AGC и включите стерео.
                  </p>
                </div>

                {/* Screen Share & Codec Settings (AV1 / high-resolution high-FPS) */}
                <div className="border-t border-zinc-800 pt-4">
                  <h4 className="text-xs font-bold uppercase text-zinc-400 mb-3 flex items-center gap-1.5">
                    <Monitor className="h-4 w-4 text-sky-400" /> Видеокодек, захват и параметры трансляции
                  </h4>

                  <label className="mb-3 flex items-center justify-between rounded-lg border border-zinc-700/70 bg-[#1e1f22] px-3 py-2.5 cursor-pointer">
                    <div>
                      <div className="text-xs font-semibold text-white">Оптимизация видео под движение</div>
                      <div className="text-[11px] text-zinc-400">Переключает contentHint между motion/detail; аппаратный кодировщик выбирает браузер и ОС</div>
                    </div>
                    <input
                      type="checkbox"
                      checked={settings.hardwareAcceleration}
                      onChange={(e) => saveSettings({ hardwareAcceleration: e.target.checked })}
                      className="h-4 w-4 rounded border-zinc-700 bg-zinc-800 text-indigo-600"
                    />
                  </label>

                  <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                    <div>
                      <label className="block text-[11px] text-zinc-400 mb-1">Предпочитаемый видеокодек</label>
                      <select
                        data-testid="select-video-codec"
                        value={settings.mediaE2EE ? "VP8" : settings.videoCodec}
                        disabled={settings.mediaE2EE}
                        onChange={(e) => saveSettings({ videoCodec: e.target.value as ClientSettings["videoCodec"] })}
                        className="w-full rounded-lg border border-zinc-700 bg-[#1e1f22] px-3 py-2 text-sm text-white outline-none disabled:cursor-not-allowed disabled:opacity-60"
                      >
                        <option value="AV1">AV1 (если поддерживается браузером и устройством)</option>
                        <option value="auto">Авто (AV1 → H264 → VP9)</option>
                        <option value="H264">H.264 (совместимость; аппаратное кодирование при наличии)</option>
                        <option value="VP9">VP9 (Высокая чёткость)</option>
                        <option value="VP8">VP8 (Совместимость)</option>
                      </select>
                      {settings.mediaE2EE && <p className="mt-1 text-[10px] leading-relaxed text-amber-300">Для дополнительного E2EE v4 используется только VP8: его заголовок кадра сохраняется для корректной RTP-пакетизации. AV1/H.264/VP9 снова доступны после отключения дополнительного E2EE.</p>}
                    </div>

                    <div>
                      <label className="block text-[11px] text-zinc-400 mb-1">Приоритет деградации</label>
                      <select
                        value={settings.degradationPreference}
                        onChange={(e) => saveSettings({ degradationPreference: e.target.value as ClientSettings["degradationPreference"] })}
                        className="w-full rounded-lg border border-zinc-700 bg-[#1e1f22] px-3 py-2 text-sm text-white outline-none"
                      >
                        <option value="maintain-framerate">Приоритет FPS (разрешение может снижаться)</option>
                        <option value="maintain-resolution">Приоритет разрешения (FPS может снижаться)</option>
                        <option value="balanced">Баланс</option>
                      </select>
                    </div>

                    <div>
                      <label className="block text-[11px] text-zinc-400 mb-1">Разрешение камеры</label>
                      <select
                        value={settings.cameraResolution}
                        onChange={(e) => saveSettings({ cameraResolution: e.target.value as ClientSettings["cameraResolution"] })}
                        className="w-full rounded-lg border border-zinc-700 bg-[#1e1f22] px-3 py-2 text-sm text-white outline-none"
                      >
                        <option value="480p">480p</option>
                        <option value="720p">720p (HD)</option>
                        <option value="1080p">1080p (Full HD)</option>
                        <option value="1440p">1440p (QHD)</option>
                        <option value="4k">4K (3840×2160, best effort)</option>
                      </select>
                    </div>

                    <div>
                      <label className="block text-[11px] text-zinc-400 mb-1">FPS камеры</label>
                      <select
                        value={settings.cameraFps}
                        onChange={(e) => saveSettings({ cameraFps: e.target.value as ClientSettings["cameraFps"] })}
                        className="w-full rounded-lg border border-zinc-700 bg-[#1e1f22] px-3 py-2 text-sm text-white outline-none"
                      >
                        <option value="30">30 FPS</option>
                        <option value="60">60 FPS</option>
                        <option value="120">120 FPS (если поддерживает камера)</option>
                        <option value="240">240 FPS (если поддерживает камера)</option>
                      </select>
                    </div>

                    <div>
                      <label className="block text-[11px] text-zinc-400 mb-1">Разрешение стрима экрана</label>
                      <select
                        data-testid="select-screen-res"
                        value={settings.screenResolution}
                        onChange={(e) => saveSettings({ screenResolution: e.target.value as ClientSettings["screenResolution"] })}
                        className="w-full rounded-lg border border-zinc-700 bg-[#1e1f22] px-3 py-2 text-sm text-white outline-none"
                      >
                        <option value="720p">720p (HD)</option>
                        <option value="1080p">1080p (Full HD)</option>
                        <option value="1440p">1440p (2K QHD)</option>
                        <option value="4k">4K (3840×2160)</option>
                      </select>
                    </div>

                    <div>
                      <label className="block text-[11px] text-zinc-400 mb-1">Частота кадров стрима (FPS)</label>
                      <select
                        data-testid="select-screen-fps"
                        value={settings.screenFps}
                        onChange={(e) => saveSettings({ screenFps: e.target.value as ClientSettings["screenFps"] })}
                        className="w-full rounded-lg border border-zinc-700 bg-[#1e1f22] px-3 py-2 text-sm text-white outline-none"
                      >
                        <option value="15">15 FPS (Экономия)</option>
                        <option value="30">30 FPS (Стандарт)</option>
                        <option value="60">60 FPS (Плавное видео)</option>
                        <option value="120">120 FPS (Киберспорт / 4K)</option>
                        <option value="144">144 FPS</option>
                        <option value="240">240 FPS (если поддерживают источник и браузер)</option>
                      </select>
                    </div>

                    <div className="sm:col-span-2">
                      <label className="block text-[11px] text-zinc-400 mb-1">Битрейт трансляции</label>
                      <select
                        value={settings.screenBitrateKbps}
                        onChange={(e) => saveSettings({ screenBitrateKbps: e.target.value as ClientSettings["screenBitrateKbps"] })}
                        className="w-full rounded-lg border border-zinc-700 bg-[#1e1f22] px-3 py-2 text-sm text-white outline-none"
                      >
                        <option value="2500">2.5 Mbps</option>
                        <option value="6000">6 Mbps</option>
                        <option value="15000">15 Mbps (1080p60 / 1440p)</option>
                        <option value="30000">30 Mbps (4K 60-120 FPS)</option>
                        <option value="50000">50 Mbps (высокий потолок)</option>
                        <option value="100000">100 Mbps (4K/high-FPS ceiling)</option>
                      </select>
                      <p className="mt-1 text-[11px] leading-relaxed text-zinc-500">
                        Это верхний предел, не гарантия скорости. Реальные разрешение и FPS ограничиваются источником, монитором, браузером, кодировщиком и сетью; смотрите фактические показатели в панели звонка.
                      </p>
                    </div>
                  </div>

                  <label className="mt-3 flex items-center gap-2 cursor-pointer">
                    <input
                      type="checkbox"
                      checked={settings.screenAudio}
                      onChange={(e) => saveSettings({ screenAudio: e.target.checked })}
                      className="rounded border-zinc-700 bg-[#1e1f22] text-indigo-600 focus:ring-0"
                    />
                    <span className="text-xs text-zinc-300">Захватывать системный звук вкладки при демонстрации экрана</span>
                  </label>

                  <label className="mt-2.5 flex items-center gap-2 cursor-pointer">
                    <input
                      data-testid="toggle-experimental-boost"
                      type="checkbox"
                      checked={settings.experimentalStreamBoost}
                      onChange={(e) => saveSettings({ experimentalStreamBoost: e.target.checked })}
                      className="rounded border-zinc-700 bg-[#1e1f22] text-indigo-600 focus:ring-0"
                    />
                    <span className="text-xs text-amber-300">Экспериментальный режим минимальной задержки (может усиливать рывки при нестабильной сети)</span>
                  </label>

                  <label className="mt-2.5 flex items-center gap-2 cursor-pointer">
                    <input
                      data-testid="toggle-media-e2ee"
                      type="checkbox"
                      checked={settings.mediaE2EE}
                      onChange={(e) => saveSettings({ mediaE2EE: e.target.checked })}
                      className="rounded border-zinc-700 bg-[#1e1f22] text-indigo-600 focus:ring-0"
                    />
                    <span className="text-xs text-emerald-300">Дополнительное шифрование медиапотока (AES-256-GCM, VP8)</span>
                  </label>
                  <p className="mt-1 text-[10px] leading-relaxed text-zinc-500">Обычные P2P-звонки уже защищены DTLS-SRTP. Этот дополнительный слой использует общий ключ комнаты и пока совместим только с браузерными клиентами HyperCord, поддерживающими протокол v4.</p>
                </div>
              </div>
            )}

            {/* TAB 3: APPEARANCE */}
            {activeTab === "appearance" && (
              <div className="space-y-6 max-w-xl">
                <div>
                  <label className="block text-xs font-bold uppercase text-zinc-400 mb-2">Режим отображения чата</label>
                  <div className="grid grid-cols-2 gap-3">
                    <button
                      onClick={() => saveSettings({ chatMode: "cozy" })}
                      className={`rounded-xl border p-3 text-left transition ${
                        settings.chatMode === "cozy"
                          ? "border-indigo-500 bg-indigo-500/10 text-white"
                          : "border-zinc-700 bg-[#1e1f22] text-zinc-300 hover:border-zinc-600"
                      }`}
                    >
                      <div className="font-semibold text-sm">Уютный</div>
                      <div className="text-xs text-zinc-400 mt-1">Отображение аватарок, просторные отступы</div>
                    </button>

                    <button
                      onClick={() => saveSettings({ chatMode: "compact" })}
                      className={`rounded-xl border p-3 text-left transition ${
                        settings.chatMode === "compact"
                          ? "border-indigo-500 bg-indigo-500/10 text-white"
                          : "border-zinc-700 bg-[#1e1f22] text-zinc-300 hover:border-zinc-600"
                      }`}
                    >
                      <div className="font-semibold text-sm">Компактный</div>
                      <div className="text-xs text-zinc-400 mt-1">Минимальные отступы, больше сообщений на экране</div>
                    </button>
                  </div>
                </div>

                <div className="border-t border-zinc-800 pt-4">
                  <label className="block text-xs font-bold uppercase text-zinc-400 mb-2">Спецэффекты и анимации</label>
                  <label className="flex items-center justify-between rounded-xl border border-zinc-700/80 bg-[#1e1f22] p-3 cursor-pointer">
                    <div>
                      <div className="text-sm font-semibold text-white">Эффекты /pee, /doodoo и /megadoodoo</div>
                      <div className="text-xs text-zinc-400">Проигрывать визуальные анимации при вызове команд</div>
                    </div>
                    <input
                      type="checkbox"
                      checked={settings.enableFx}
                      onChange={(e) => saveSettings({ enableFx: e.target.checked })}
                      className="h-5 w-5 rounded border-zinc-700 bg-zinc-800 text-indigo-600"
                    />
                  </label>
                </div>

                <div className="border-t border-zinc-800 pt-4">
                  <label className="block text-xs font-bold uppercase text-zinc-400 mb-2">Размер шрифта сообщений</label>
                  <div className="flex gap-2">
                    {(["sm", "base", "lg"] as const).map((sz) => (
                      <button
                        key={sz}
                        onClick={() => saveSettings({ fontSize: sz })}
                        className={`flex-1 rounded-lg border py-2 text-center text-xs font-semibold uppercase ${
                          settings.fontSize === sz
                            ? "border-indigo-500 bg-indigo-500/20 text-white"
                            : "border-zinc-700 bg-[#1e1f22] text-zinc-300 hover:bg-zinc-800"
                        }`}
                      >
                        {sz === "sm" && "Мелкий (14px)"}
                        {sz === "base" && "Обычный (16px)"}
                        {sz === "lg" && "Крупный (18px)"}
                      </button>
                    ))}
                  </div>
                </div>

                <div className="border-t border-zinc-800 pt-4 space-y-3">
                  <label className="block text-xs font-bold uppercase text-zinc-400">Кастомизация себя в звонке (фон и рамка)</label>
                  <div className="grid grid-cols-2 gap-3">
                    <div>
                      <label className="block text-[11px] text-zinc-400 mb-1">Цвет фона плитки</label>
                      <input
                        type="color"
                        value={settings.callBgColor}
                        onChange={(e) => saveSettings({ callBgColor: e.target.value })}
                        className="h-9 w-full cursor-pointer rounded border border-zinc-700 bg-[#1e1f22]"
                      />
                    </div>
                    <div>
                      <label className="block text-[11px] text-zinc-400 mb-1">Цвет рамки плитки</label>
                      <input
                        type="color"
                        value={settings.callBorderColor}
                        onChange={(e) => saveSettings({ callBorderColor: e.target.value })}
                        className="h-9 w-full cursor-pointer rounded border border-zinc-700 bg-[#1e1f22]"
                      />
                    </div>
                  </div>
                  <div>
                    <label className="block text-[11px] text-zinc-400 mb-1">Фоновое изображение (URL или выберите файл)</label>
                    <div className="flex gap-2">
                      <input
                        value={settings.callBgImage}
                        onChange={(e) => saveSettings({ callBgImage: e.target.value })}
                        placeholder="https://... или оставьте пустым"
                        className="flex-1 rounded-lg border border-zinc-700 bg-[#1e1f22] px-3 py-1.5 text-xs text-white outline-none"
                      />
                      <label className="cursor-pointer rounded-lg bg-zinc-700 px-3 py-1.5 text-xs font-semibold text-white hover:bg-zinc-600">
                        Файл
                        <input
                          type="file"
                          accept="image/*"
                          className="hidden"
                          onChange={(e) => {
                            const f = e.target.files?.[0];
                            if (!f) return;
                            const rd = new FileReader();
                            rd.onload = () => saveSettings({ callBgImage: String(rd.result || "") });
                            rd.readAsDataURL(f);
                            e.target.value = "";
                          }}
                        />
                      </label>
                    </div>
                  </div>
                </div>
              </div>
            )}

            {/* TAB 4: NOTIFICATIONS */}
            {activeTab === "notifications" && (
              <div className="space-y-4 max-w-xl">
                <label className="flex items-center justify-between rounded-xl border border-zinc-700/80 bg-[#1e1f22] p-3.5 cursor-pointer">
                  <div>
                    <div className="text-sm font-semibold text-white">Звуки новых сообщений</div>
                    <div className="text-xs text-zinc-400">Воспроизводить звуковой сигнал при получении сообщения</div>
                  </div>
                  <input
                    type="checkbox"
                    checked={settings.messageSounds}
                    onChange={(e) => saveSettings({ messageSounds: e.target.checked })}
                    className="h-5 w-5 rounded border-zinc-700 bg-zinc-800 text-indigo-600"
                  />
                </label>

                <label className="flex items-center justify-between rounded-xl border border-zinc-700/80 bg-[#1e1f22] p-3.5 cursor-pointer">
                  <div>
                    <div className="text-sm font-semibold text-white">Звуки входящих звонков (Рингтон)</div>
                    <div className="text-xs text-zinc-400">Звонить при входящем аудио/видеовызове</div>
                  </div>
                  <input
                    type="checkbox"
                    checked={settings.callSounds}
                    onChange={(e) => saveSettings({ callSounds: e.target.checked })}
                    className="h-5 w-5 rounded border-zinc-700 bg-zinc-800 text-indigo-600"
                  />
                </label>

                <div className="rounded-xl border border-zinc-700/80 bg-[#1e1f22] p-3.5 space-y-1.5">
                  <div className="text-sm font-semibold text-white">Приём входящих звонков (в т.ч. на телефоне)</div>
                  <div className="text-xs text-zinc-400">Управляет приходом звонков и push-уведомлений о вызовах</div>
                  <select
                    data-testid="select-call-notify-mode"
                    value={settings.callNotifyMode}
                    onChange={(e) => saveSettings({ callNotifyMode: e.target.value as ClientSettings["callNotifyMode"] })}
                    className="w-full rounded-lg border border-zinc-700 bg-[#2b2d31] px-2.5 py-2 text-xs text-white outline-none focus:border-indigo-500"
                  >
                    <option value="always">Всегда (включая фоновый режим на телефоне)</option>
                    <option value="foreground_only">Только когда приложение открыто</option>
                    <option value="never">Отключены (не принимать входящие звонки)</option>
                  </select>
                </div>

                <div className="rounded-xl border border-zinc-700/80 bg-[#1e1f22] p-3.5 flex items-center justify-between gap-2">
                  <div>
                    <div className="text-sm font-semibold text-white">Браузерные push-уведомления</div>
                    <div className="text-xs text-zinc-400">
                      Статус: {notifyStatus === "granted" ? "Разрешены ✅" : notifyStatus === "denied" ? "Заблокированы ❌ (разрешите в настройках сайта в браузере)" : "Не запрошены"}
                    </div>
                  </div>
                  <button
                    data-testid="request-notify-btn"
                    onClick={async () => {
                      if (typeof window !== "undefined" && "Notification" in window) {
                        try {
                          const res = await Notification.requestPermission();
                          setNotifyStatus(res);
                        } catch {
                          setNotifyStatus(Notification.permission);
                        }
                      }
                    }}
                    className="shrink-0 rounded-lg bg-indigo-600 px-3 py-1.5 text-xs font-semibold text-white hover:bg-indigo-500"
                  >
                    {notifyStatus === "granted" ? "Проверить" : "Запросить"}
                  </button>
                </div>

                {/* Custom Notification & Ringtone Sounds */}
                <div className="rounded-xl border border-zinc-700/80 bg-[#1e1f22] p-3.5 space-y-3">
                  <div className="text-sm font-semibold text-white">Кастомные звуки</div>
                  <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
                    <span className="text-zinc-300">Звук сообщения: {soundManager.getCustomMessageSound() ? "Свой ✅" : "Стандартный"}</span>
                    <div className="flex items-center gap-1.5">
                      <button
                        type="button"
                        onClick={() => soundManager.playMessage()}
                        className="rounded bg-zinc-700 px-2 py-1 text-white hover:bg-zinc-600"
                      >
                        Тест
                      </button>
                      <label className="cursor-pointer rounded bg-indigo-600 px-2 py-1 text-white hover:bg-indigo-500">
                        Загрузить
                        <input
                          type="file"
                          accept="audio/*"
                          className="hidden"
                          onChange={(e) => {
                            const f = e.target.files?.[0];
                            if (!f || f.size > 1500000) return;
                            const rd = new FileReader();
                            rd.onload = () => {
                              if (typeof rd.result === "string") {
                                soundManager.setCustomMessageSound(rd.result);
                                saveSettings({});
                              }
                            };
                            rd.readAsDataURL(f);
                            e.target.value = "";
                          }}
                        />
                      </label>
                      {soundManager.getCustomMessageSound() && (
                        <button
                          type="button"
                          onClick={() => { soundManager.setCustomMessageSound(""); saveSettings({}); }}
                          className="rounded bg-rose-600/80 px-2 py-1 text-white hover:bg-rose-600"
                        >
                          Сброс
                        </button>
                      )}
                    </div>
                  </div>
                  <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
                    <span className="text-zinc-300">Рингтон звонка: {soundManager.getCustomCallSound() ? "Свой ✅" : "Стандартный"}</span>
                    <div className="flex items-center gap-1.5">
                      <button
                        type="button"
                        onClick={() => { soundManager.startRingtone(); setTimeout(() => soundManager.stopRingtone(), 2000); }}
                        className="rounded bg-zinc-700 px-2 py-1 text-white hover:bg-zinc-600"
                      >
                        Тест
                      </button>
                      <label className="cursor-pointer rounded bg-indigo-600 px-2 py-1 text-white hover:bg-indigo-500">
                        Загрузить
                        <input
                          type="file"
                          accept="audio/*"
                          className="hidden"
                          onChange={(e) => {
                            const f = e.target.files?.[0];
                            if (!f || f.size > 1500000) return;
                            const rd = new FileReader();
                            rd.onload = () => {
                              if (typeof rd.result === "string") {
                                soundManager.setCustomCallSound(rd.result);
                                saveSettings({});
                              }
                            };
                            rd.readAsDataURL(f);
                            e.target.value = "";
                          }}
                        />
                      </label>
                      {soundManager.getCustomCallSound() && (
                        <button
                          type="button"
                          onClick={() => { soundManager.setCustomCallSound(""); saveSettings({}); }}
                          className="rounded bg-rose-600/80 px-2 py-1 text-white hover:bg-rose-600"
                        >
                          Сброс
                        </button>
                      )}
                    </div>
                  </div>
                </div>
              </div>
            )}

            {/* TAB 5: SECURITY & E2EE */}
            {activeTab === "security" && (
              <div className="space-y-5 max-w-xl">
                <div className="rounded-xl border border-emerald-500/30 bg-emerald-950/20 p-4">
                  <div className="flex items-center gap-2 text-emerald-400 font-semibold text-sm">
                    <Shield className="h-4 w-4" /> Сквозное шифрование активно
                  </div>
                  <div className="mt-1 text-xs text-zinc-300">
                    Все сообщения, звонки и файлы шифруются на клиенте с помощью XChaCha20-Poly1305 и X25519. Сервер не имеет доступа к открытому тексту.
                  </div>
                </div>

                <div>
                  <div className="text-xs font-bold uppercase text-zinc-400 mb-1">Код безопасности комнаты</div>
                  <code className="block rounded-lg border border-zinc-700 bg-[#1e1f22] p-2.5 font-mono text-xs text-emerald-400">
                    {safetyCodeStr || "Ожидание ключа комнаты..."}
                  </code>
                </div>

                <div>
                  <div className="text-xs font-bold uppercase text-zinc-400 mb-1">Текущая эпоха ключа</div>
                  <div className="text-sm font-semibold text-white">Эпоха #{currentEpoch || 1}</div>
                </div>

                <SecurityV2Panel token={token} role={role} onSavePqcSeed={onSavePqcSeed} />

                <div className="border-t border-zinc-800 pt-4">
                  <div className="mb-3 flex items-center justify-between">
                    <div>
                      <div className="text-xs font-bold uppercase text-zinc-400">Активные устройства</div>
                      <div className="mt-1 text-xs text-zinc-500">Устройства с действующими сессиями для вашего аккаунта</div>
                    </div>
                    <button
                      type="button"
                      data-testid="refresh-devices"
                      onClick={() => void loadActiveDevices()}
                      disabled={devicesLoading}
                      className="rounded-lg bg-zinc-700 px-3 py-1.5 text-xs font-semibold text-zinc-200 hover:bg-zinc-600 disabled:opacity-50"
                    >
                      Обновить
                    </button>
                  </div>

                  {devicesError && (
                    <div role="alert" className="mb-2 rounded-lg border border-rose-500/30 bg-rose-950/20 p-3 text-xs text-rose-300">
                      {devicesError}
                    </div>
                  )}
                  {devicesLoading && activeDevices.length === 0 ? (
                    <div className="text-xs text-zinc-500">Загрузка...</div>
                  ) : activeDevices.length === 0 ? (
                    devicesError ? null : (
                      <div className="rounded-lg border border-zinc-700/70 bg-[#1e1f22] p-3 text-xs text-zinc-400">
                        Активных сессий не найдено
                      </div>
                    )
                  ) : (
                    <div className="space-y-2">
                      {activeDevices.map((device) => (
                        <div
                          key={device.device_id}
                          data-testid={`device-${device.device_id}`}
                          className="flex items-center justify-between gap-3 rounded-lg border border-zinc-700/70 bg-[#1e1f22] p-3"
                        >
                          <div className="min-w-0">
                            <div className="flex items-center gap-2 text-sm font-semibold text-white">
                              <Monitor className="h-4 w-4 shrink-0 text-indigo-400" />
                              <span className="truncate">{device.device_name}</span>
                              {device.is_current && (
                                <span className="rounded-full bg-emerald-600/20 px-2 py-0.5 text-[10px] font-bold text-emerald-400">
                                  Текущее
                                </span>
                              )}
                            </div>
                            <div className="mt-1 text-xs text-zinc-500">
                              Сессий: {device.active_sessions} · Последняя активность: {new Date(device.last_seen_at * 1000).toLocaleString()}
                            </div>
                          </div>
                          <button
                            type="button"
                            data-testid={`revoke-device-${device.device_id}`}
                            disabled={revokingDeviceID === device.device_id}
                            onClick={async () => {
                              if (!confirm(`Отозвать доступ для устройства "${device.device_name}"?`)) return;
                              setRevokingDeviceID(device.device_id);
                              try {
                                const response = await fetch(`/api/devices/${encodeURIComponent(device.device_id)}`, {
                                  method: "DELETE",
                                  headers: { Authorization: `Bearer ${token}` },
                                });
                                if (!response.ok) {
                                  throw new Error(`Не удалось отозвать устройство (${response.status})`);
                                }
                                if (device.is_current) {
                                  onLogout();
                                  return;
                                }
                                setActiveDevices((current) => current.filter((item) => item.device_id !== device.device_id));
                                await loadActiveDevices();
                              } catch (error) {
                                alert((error as Error).message);
                              } finally {
                                setRevokingDeviceID("");
                              }
                            }}
                            className="shrink-0 rounded-lg bg-rose-600/20 px-3 py-1.5 text-xs font-semibold text-rose-300 hover:bg-rose-600 hover:text-white disabled:opacity-50"
                          >
                            Отозвать
                          </button>
                        </div>
                      ))}
                    </div>
                  )}
                </div>

                {role === "admin" && (
                  <div className="border-t border-zinc-800 pt-4">
                    <div className="text-xs font-bold uppercase text-amber-400 mb-1">Управление ключом комнаты (Только Администратор)</div>
                    <div className="text-xs text-zinc-400 mb-3">
                      Создание нового ключа комнаты инициирует новую эпоху шифрования и автоматически распространяет запечатанный ключ всем авторизованным участникам.
                    </div>
                    <button
                      disabled={reissuing}
                      onClick={async () => {
                        if (!confirm("Перевыпустить ключ комнаты для всех участников?")) return;
                        setReissuing(true);
                        try {
                          await onReissueRoomKey();
                          alert("Ключ комнаты успешно перевыпущен!");
                        } catch (e) {
                          alert(`Ошибка: ${(e as Error).message}`);
                        } finally {
                          setReissuing(false);
                        }
                      }}
                      className="flex items-center gap-2 rounded-lg bg-amber-600 px-4 py-2 text-xs font-semibold text-white hover:bg-amber-500 disabled:opacity-50"
                    >
                      <RefreshCw className={`h-3.5 w-3.5 ${reissuing ? "animate-spin" : ""}`} />
                      Перевыпустить ключ комнаты (эпоха {currentEpoch + 1})
                    </button>
                  </div>
                )}
              </div>
            )}
            {/* TAB 5.5: UPLOADED FILES CLEANUP */}
            {activeTab === "files" && (
              <div className="space-y-4 max-w-xl">
                <div className="flex items-center justify-between">
                  <div className="text-xs text-zinc-400">
                    Загружено файлов: <strong className="text-white">{uploadedFiles.length}</strong> (
                    {(uploadedFiles.reduce((a, f) => a + f.size, 0) / (1024 * 1024)).toFixed(2)} МБ)
                  </div>
                  <div className="flex gap-2">
                    <button
                      onClick={loadFiles}
                      className="rounded-lg bg-zinc-700 px-3 py-1.5 text-xs font-semibold text-zinc-200 hover:bg-zinc-600"
                    >
                      Обновить
                    </button>
                    {role === "admin" && uploadedFiles.length > 0 && (
                      <button
                        data-testid="delete-all-files-btn"
                        onClick={async () => {
                          if (!token) return;
                          const response = await fetch("/api/files", { method: "DELETE", headers: { Authorization: `Bearer ${token}` } });
                          if (response.ok) setUploadedFiles([]);
                        }}
                        className="flex items-center gap-1.5 rounded-lg bg-rose-600 px-3 py-1.5 text-xs font-semibold text-white hover:bg-rose-500"
                      >
                        <Trash2 className="h-3.5 w-3.5" /> Удалить все
                      </button>
                    )}
                  </div>
                </div>
                <div className="max-h-80 space-y-2 overflow-y-auto">
                  {filesLoading ? (
                    <div className="py-6 text-center text-xs text-zinc-400">Загрузка...</div>
                  ) : uploadedFiles.length === 0 ? (
                    <div className="py-8 text-center text-xs text-zinc-400">Загруженных файлов нет</div>
                  ) : (
                    uploadedFiles.map((f) => (
                      <div key={f.blob_id} className="flex items-center justify-between rounded-lg border border-zinc-700 bg-[#1e1f22] px-3 py-2 text-xs">
                        <div className="min-w-0">
                          <div className="truncate font-semibold text-zinc-100">
                            {blobNamesMap?.[f.blob_id] || f.blob_id}
                          </div>
                          <div className="truncate text-[10px] font-mono text-zinc-500">{f.blob_id}</div>
                          <div className="text-[11px] text-zinc-400">
                            {(f.size / 1024).toFixed(1)} КБ • {new Date(f.created_at * 1000).toLocaleString("ru-RU")}
                          </div>
                        </div>
                        <button
                          data-testid={`delete-file-${f.blob_id}`}
                          onClick={async () => {
                            if (!token) return;
                            const response = await fetch(`/api/files/${f.blob_id}`, { method: "DELETE", headers: { Authorization: `Bearer ${token}` } });
                            if (response.ok) setUploadedFiles((prev) => prev.filter((x) => x.blob_id !== f.blob_id));
                          }}
                          className="ml-3 rounded bg-rose-600/20 p-1.5 text-rose-400 hover:bg-rose-600 hover:text-white"
                          title="Удалить файл"
                        >
                          <Trash2 className="h-3.5 w-3.5" />
                        </button>
                      </div>
                    ))
                  )}
                </div>
              </div>
            )}

            {/* TAB 6: LOGS & DIAGNOSTICS */}
            {activeTab === "logs" && (
              <div className="space-y-4 max-w-2xl">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div>
                    <label className="block text-xs font-bold uppercase text-zinc-400 mb-1">Режим логирования</label>
                    <div className="flex gap-1.5">
                      {(["production", "debug", "verbose"] as const).map((lvl) => (
                        <button
                          key={lvl}
                          data-testid={`log-level-${lvl}`}
                          onClick={() => {
                            logger.setMode(lvl);
                            saveSettings({ logLevel: lvl });
                          }}
                          className={`rounded-lg border px-3 py-1.5 text-xs font-semibold uppercase transition ${
                            settings.logLevel === lvl
                              ? "border-indigo-500 bg-indigo-500/20 text-white"
                              : "border-zinc-700 bg-[#1e1f22] text-zinc-400 hover:text-zinc-200"
                          }`}
                        >
                          {lvl}
                        </button>
                      ))}
                    </div>
                  </div>
                  <div className="flex items-center gap-2">
                    <button
                      onClick={() => {
                        const blob = new Blob([logger.exportText()], { type: "text/plain" });
                        const url = URL.createObjectURL(blob);
                        const a = document.createElement("a");
                        a.href = url;
                        a.download = `hypercord-logs-${Date.now()}.txt`;
                        a.click();
                        URL.revokeObjectURL(url);
                      }}
                      className="flex items-center gap-1.5 rounded-lg bg-indigo-600 px-3 py-1.5 text-xs font-semibold text-white hover:bg-indigo-500"
                    >
                      <Download className="h-3.5 w-3.5" /> Экспорт (.txt)
                    </button>
                    <button
                      onClick={() => logger.clear()}
                      className="flex items-center gap-1.5 rounded-lg bg-zinc-700 px-3 py-1.5 text-xs font-semibold text-zinc-200 hover:bg-zinc-600"
                    >
                      <Trash2 className="h-3.5 w-3.5" /> Очистить
                    </button>
                  </div>
                </div>

                <div
                  data-testid="logs-viewer"
                  className="h-72 overflow-y-auto rounded-xl border border-zinc-700 bg-[#111214] p-3 font-mono text-[11px] leading-relaxed text-zinc-300 space-y-1"
                >
                  {logEntries.length === 0 ? (
                    <div className="text-zinc-500">Записей пока нет...</div>
                  ) : (
                    logEntries.slice(-150).map((e, i) => (
                      <div key={i} className="break-all">
                        <span className="text-zinc-500">{e.ts.slice(11, 23)}</span>{" "}
                        <span
                          className={
                            e.level === "error"
                              ? "text-rose-400"
                              : e.level === "warn"
                              ? "text-amber-400"
                              : e.level === "verbose"
                              ? "text-cyan-400"
                              : "text-emerald-400"
                          }
                        >
                          [{e.level.toUpperCase()}]
                        </span>{" "}
                        <span className="text-indigo-300">[{e.category}]</span>{" "}
                        <span>{e.message}</span>
                        {e.data !== undefined && (
                          <span className="text-zinc-400"> {JSON.stringify(e.data)}</span>
                        )}
                      </div>
                    ))
                  )}
                </div>
              </div>
            )}

            {activeTab === "mcp_keys" && role === "admin" && (
              <AdminMcpKeysTab
                token={token}
                currentUserId={userId}
                members={members}
                channels={channels}
                isOpen={isOpen}
                onGrantMcpKeyRoomKeys={onGrantMcpKeyRoomKeys}
              />
            )}

            {activeTab === "bots" && role === "admin" && (
              <AdminBotsTab
                token={token}
                channels={channels}
                isOpen={isOpen}
                onGrantBotRoomKeys={onGrantBotRoomKeys}
                onMembersChanged={onMembersChanged}
              />
            )}
          </div>
        </div>
      </div>
    </div>
  );
}

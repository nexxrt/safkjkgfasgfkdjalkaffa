"use client";

import React, { useEffect, useState } from "react";

export function normalizeVersionStr(v?: string): string {
  return (v ?? "").trim().replace(/^v/i, "");
}

/** Compares two SemVer strings ("1.6.1" > "1.6.0" -> 1, equal -> 0, older -> -1). */
export function compareSemver(a: string, b: string): number {
  const pa = normalizeVersionStr(a)
    .split("-")[0]
    .split(".")
    .map((n) => parseInt(n, 10) || 0);
  const pb = normalizeVersionStr(b)
    .split("-")[0]
    .split(".")
    .map((n) => parseInt(n, 10) || 0);
  const len = Math.max(pa.length, pb.length, 3);
  for (let i = 0; i < len; i++) {
    const va = pa[i] ?? 0;
    const vb = pb[i] ?? 0;
    if (va !== vb) return va > vb ? 1 : -1;
  }
  return 0;
}

export function isServerVersionNewer(serverVersion?: string, clientVersion?: string): boolean {
  const normServer = normalizeVersionStr(serverVersion);
  const normClient = normalizeVersionStr(clientVersion);
  if (!normServer || !normClient) return false;
  return compareSemver(normServer, normClient) > 0;
}

export function TamagotchiPet({
  lastMessageAt,
  scared = false,
  wsConnected = true,
  pingMs = 0,
  serverLoadHigh = false,
  clientVersion = "",
  serverVersion = "",
  ramPercent,
  compact = false,
  onClick,
}: {
  lastMessageAt: number;
  scared?: boolean;
  wsConnected?: boolean;
  pingMs?: number;
  serverLoadHigh?: boolean;
  clientVersion?: string;
  serverVersion?: string;
  ramPercent?: number;
  compact?: boolean;
  onClick?: () => void;
}) {
  const [now, setNow] = useState(() => Math.floor(Date.now() / 1000));

  useEffect(() => {
    const t = setInterval(() => setNow(Math.floor(Date.now() / 1000)), 5000);
    return () => clearInterval(t);
  }, []);

  const normClient = normalizeVersionStr(clientVersion);
  const normServer = normalizeVersionStr(serverVersion);
  const hasServerVersion = Boolean(normServer);
  const updateAvailable = isServerVersionNewer(normServer, normClient);
  const helmetState: "yellow" | "white" | "none" = !hasServerVersion
    ? "none"
    : updateAvailable
    ? "yellow"
    : "white";

  const isDeadOrLag = !wsConnected || pingMs > 300;
  const silentSec = lastMessageAt > 0 ? Math.max(0, now - lastMessageAt) : 0;
  const isCrying = !scared && !isDeadOrLag && lastMessageAt > 0 && silentSec > 600; // > 10 minutes

  // Priority: black on disconnect/high ping -> red on high server load -> amber on scared -> slate on crying -> original indigo
  const bodyFill = isDeadOrLag
    ? "#18181b"
    : serverLoadHigh
    ? "#ef4444"
    : scared
    ? "#f59e0b"
    : isCrying
    ? "#64748b"
    : "#818cf8";

  const strokeColor = isDeadOrLag ? "#f4f4f5" : "#0f172a";

  const ramHint = typeof ramPercent === "number" && Number.isFinite(ramPercent) ? ` • RAM ${ramPercent.toFixed(0)}%` : "";
  const tooltipText = updateAvailable
    ? `Сервер обновлён до v${normServer} (у вас v${normClient}). Нажмите, чтобы открыть мониторинг и обновить клиент`
    : wsConnected
      ? `Тамагочи — Мониторинг сервера (Ping: ${pingMs} ms${ramHint})`
      : "Тамагочи — Нет связи с сервером (нажмите для мониторинга)";

  const petSvg = (
    <svg width={compact ? 26 : 38} height={compact ? 28 : 40} viewBox="0 0 40 44" className="drop-shadow" aria-hidden="true">
      {/* Body */}
      <rect x="6" y="12" width="28" height="24" rx="10" fill={bodyFill} stroke={isDeadOrLag ? "#52525b" : "none"} strokeWidth="1.5" />
      <polygon points="9,16 13,7 17,14" fill={bodyFill} />
      <polygon points="31,16 27,7 23,14" fill={bodyFill} />

      {/* Construction Hard-Hat: yellow when client outdated vs server, white once updated */}
      {helmetState !== "none" && (
        <g data-testid="tamagotchi-helmet">
          <path
            d="M10 13 C10 5.5, 30 5.5, 30 13 Z"
            fill={helmetState === "yellow" ? "#facc15" : "#f8fafc"}
            stroke={helmetState === "yellow" ? "#a16207" : "#94a3b8"}
            strokeWidth="1.2"
          />
          <path
            d="M18 6.5 L22 6.5 L21.5 12.5 L18.5 12.5 Z"
            fill={helmetState === "yellow" ? "#fef08a" : "#e2e8f0"}
          />
          <rect
            x="7.5"
            y="12"
            width="25"
            height="3"
            rx="1.5"
            fill={helmetState === "yellow" ? "#eab308" : "#e2e8f0"}
            stroke={helmetState === "yellow" ? "#a16207" : "#64748b"}
            strokeWidth="1"
          />
        </g>
      )}

      {isDeadOrLag ? (
        <>
          <path d="M12 20 L17 25 M17 20 L12 25" stroke={strokeColor} strokeWidth="2.2" strokeLinecap="round" />
          <path d="M23 20 L28 25 M28 20 L23 25" stroke={strokeColor} strokeWidth="2.2" strokeLinecap="round" />
          <path d="M15 31 L25 31" stroke={strokeColor} strokeWidth="2" strokeLinecap="round" />
        </>
      ) : scared ? (
        <>
          <circle cx="14" cy="22" r="3.6" fill="#ffffff" />
          <circle cx="26" cy="22" r="3.6" fill="#ffffff" />
          <circle cx="14" cy="22" r="1.4" fill="#0f172a" />
          <circle cx="26" cy="22" r="1.4" fill="#0f172a" />
          <ellipse cx="20" cy="30.5" rx="3" ry="3.5" fill="#0f172a" />
          <path d="M32 14 Q35 18 32 20 Q29 18 32 14 Z" fill="#38bdf8" />
        </>
      ) : isCrying ? (
        <>
          <path d="M12 22 L16 24 M16 22 L12 24" stroke="#0f172a" strokeWidth="2" strokeLinecap="round" />
          <path d="M24 22 L28 24 M28 22 L24 24" stroke="#0f172a" strokeWidth="2" strokeLinecap="round" />
          <path d="M15 31 Q20 27 25 31" stroke="#0f172a" strokeWidth="2" fill="none" strokeLinecap="round" />
        </>
      ) : (
        <>
          <circle cx="14" cy="23" r="2.2" fill="#0f172a" />
          <circle cx="26" cy="23" r="2.2" fill="#0f172a" />
          <path d="M16 29 Q20 33 24 29" stroke="#0f172a" strokeWidth="2" fill="none" strokeLinecap="round" />
        </>
      )}
    </svg>
  );

  if (compact) {
    return (
      <button
        type="button"
        onClick={onClick}
        data-testid="tamagotchi-pet"
        data-compact="true"
        data-scared={scared ? "true" : "false"}
        data-health={isDeadOrLag ? "dead" : serverLoadHigh ? "hot" : "ok"}
        data-helmet={helmetState}
        data-update-available={updateAvailable ? "true" : "false"}
        aria-label="Мониторинг сервера (Тамагочи)"
        title={tooltipText}
        className={`icon tamagotchi-rail-btn${updateAvailable ? " is-update" : ""}`}
        style={{ position: "relative" }}
      >
        <span className={`relative select-none flex items-center justify-center ${scared ? "animate-screen-shake" : isCrying || isDeadOrLag ? "" : "animate-pet-bounce"}`}>
          {petSvg}
        </span>
        {updateAvailable && (
          <span
            data-testid="tamagotchi-update-badge"
            style={{
              position: "absolute",
              top: 2,
              right: 2,
              width: 8,
              height: 8,
              borderRadius: "999px",
              background: "#facc15",
              border: "1.5px solid #16161a",
            }}
          />
        )}
      </button>
    );
  }

  return (
    <button
      type="button"
      onClick={onClick}
      data-testid="tamagotchi-pet"
      data-scared={scared ? "true" : "false"}
      data-health={isDeadOrLag ? "dead" : serverLoadHigh ? "hot" : "ok"}
      data-helmet={helmetState}
      data-update-available={updateAvailable ? "true" : "false"}
      title={tooltipText}
      className={`flex w-full items-center gap-2.5 rounded-xl border px-3 py-2 text-left shadow-sm transition ${
        updateAvailable
          ? "border-amber-400/80 bg-amber-950/30 hover:border-amber-300"
          : "border-zinc-700/80 bg-[#1e1f22]/90 hover:border-indigo-500/70"
      }`}
    >
      <div className={`relative select-none shrink-0 ${scared ? "animate-screen-shake" : isCrying || isDeadOrLag ? "" : "animate-pet-bounce"}`}>
        {petSvg}
        {isCrying && (
          <>
            <span className="animate-tear absolute left-1.5 top-5 h-2 w-1.5 rounded-full bg-sky-400" />
            <span className="animate-tear absolute right-1.5 top-5 h-2 w-1.5 rounded-full bg-sky-400" style={{ animationDelay: "0.4s" }} />
          </>
        )}
      </div>
      <div className="min-w-0 flex-1">
        <div className="flex items-center gap-1.5 text-xs font-semibold text-zinc-200 truncate">
          <span className="truncate">
            {updateAvailable
              ? `Обновление v${normServer}!`
              : !wsConnected
              ? "Нет связи!"
              : pingMs > 300
              ? `Лагает (${pingMs}ms)`
              : serverLoadHigh
              ? "Сервер нагружен!"
              : scared
              ? "ААА! Страшно!"
              : isCrying
              ? "Скучно..."
              : "Тамагочи"}
          </span>
          {updateAvailable && (
            <span
              data-testid="tamagotchi-update-badge"
              className="shrink-0 rounded bg-amber-400 px-1 py-0.5 text-[9px] font-bold text-zinc-950"
            >
              NEW
            </span>
          )}
        </div>
        <div className="text-[10px] text-zinc-400 truncate">
          {updateAvailable
            ? `Клиент v${normClient} → v${normServer} • Обновите`
            : wsConnected
            ? `Ping: ${pingMs} ms • Монитор`
            : "Переподключение..."}
        </div>
      </div>
    </button>
  );
}

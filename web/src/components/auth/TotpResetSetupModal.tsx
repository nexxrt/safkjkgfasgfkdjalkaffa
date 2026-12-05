"use client";

import React, { useEffect, useState } from "react";
import { Check, Copy } from "lucide-react";
import { copyToClipboard } from "@/lib/sound";

export function TotpResetSetupModal({
  apiBase,
  token,
  initialSecret,
  initialUri,
  onDone,
}: {
  apiBase: string;
  token: string;
  initialSecret?: string;
  initialUri?: string;
  onDone: () => void;
}) {
  const [secret, setSecret] = useState(initialSecret || "");
  const [otpauthUri, setOtpauthUri] = useState(initialUri || "");
  const [qrDataUrl, setQrDataUrl] = useState("");
  const [copied, setCopied] = useState(false);
  const [code, setCode] = useState("");
  const [err, setErr] = useState("");

  useEffect(() => {
    if (initialSecret && initialUri) return;
    fetch(`${apiBase}/api/users/me/totp/setup`, {
      method: "POST",
      headers: { Authorization: `Bearer ${token}` },
    })
      .then((r) => r.json())
      .then((d) => {
        if (d.totp_secret) setSecret(d.totp_secret);
        if (d.otpauth_uri) setOtpauthUri(d.otpauth_uri);
      })
      .catch(() => {});
  }, [apiBase, token, initialSecret, initialUri]);

  useEffect(() => {
    if (!otpauthUri) return;
    let alive = true;
    import("qrcode")
      .then(({ default: QRCode }) => QRCode.toDataURL(otpauthUri, { width: 200, margin: 1 }))
      .then((url) => {
        if (alive) setQrDataUrl(url);
      })
      .catch(() => {});
    return () => {
      alive = false;
    };
  }, [otpauthUri]);

  return (
    <div data-testid="totp-reset-modal" className="fixed inset-0 z-50 flex items-center justify-center bg-black/80 p-4">
      <div className="w-full max-w-sm rounded-2xl border border-zinc-700 bg-[#2b2d31] p-5 shadow-2xl">
        <h3 className="text-base font-bold text-white">Привязка нового TOTP</h3>
        <p className="mt-1 text-xs text-zinc-400">
          Ваш TOTP был сброшен администратором. Отсканируйте QR-код в Google Authenticator (или введите ключ вручную) и введите 6-значный код.
        </p>
        {qrDataUrl && (
          <div className="mt-3 flex justify-center">
            <img src={qrDataUrl} alt="TOTP QR" className="rounded-lg bg-white p-2" />
          </div>
        )}
        {secret && (
          <div className="mt-3 flex items-center justify-between gap-2 rounded-lg bg-[#1e1f22] px-3 py-2">
            <div className="min-w-0">
              <div className="text-[10px] uppercase text-zinc-500">Секретный ключ</div>
              <div className="truncate select-all font-mono text-xs font-bold text-indigo-300">{secret}</div>
            </div>
            <button
              type="button"
              onClick={async () => {
                if (await copyToClipboard(secret)) {
                  setCopied(true);
                  setTimeout(() => setCopied(false), 1500);
                }
              }}
              className="shrink-0 rounded bg-zinc-700 p-1.5 text-zinc-200 hover:bg-zinc-600"
              title="Копировать ключ"
            >
              {copied ? <Check className="h-3.5 w-3.5 text-emerald-400" /> : <Copy className="h-3.5 w-3.5" />}
            </button>
          </div>
        )}
        <input
          data-testid="totp-reset-confirm-input"
          value={code}
          onChange={(e) => setCode(e.target.value.replace(/\D/g, "").slice(0, 6))}
          placeholder="Код из приложения (6 цифр)"
          className="mt-3 w-full rounded-lg border border-zinc-700 bg-[#1e1f22] px-3 py-2 text-center font-mono text-lg tracking-widest text-white outline-none focus:border-indigo-500"
        />
        {err && <div className="mt-2 text-xs text-rose-400">{err}</div>}
        <div className="mt-4 flex justify-end gap-2">
          <button
            data-testid="totp-reset-confirm-btn"
            onClick={async () => {
              setErr("");
              const res = await fetch(`${apiBase}/api/users/me/totp/confirm`, {
                method: "POST",
                headers: {
                  "Content-Type": "application/json",
                  Authorization: `Bearer ${token}`,
                },
                body: JSON.stringify({ totp_secret: secret, code }),
              });
              if (res.ok) {
                onDone();
              } else {
                setErr("Неверный код");
              }
            }}
            className="w-full rounded-lg bg-indigo-600 px-4 py-2 text-xs font-semibold text-white hover:bg-indigo-500"
          >
            Подтвердить и привязать TOTP
          </button>
        </div>
      </div>
    </div>
  );
}

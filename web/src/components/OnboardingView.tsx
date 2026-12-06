"use client";

import React, { useEffect, useState } from "react";
import { Check, Copy, Fingerprint } from "lucide-react";
import { copyToClipboard } from "@/lib/sound";

interface OnboardingProps {
  error: string | null;
  pendingTotp: { username: string; secret: string; uri: string } | null;
  onLogin: (username: string, code: string, captchaGrant?: string) => Promise<void>;
  onPasskeyLogin?: (username: string) => Promise<void>;
  onStartRegister: (inviteCode: string, username: string, captchaGrant?: string) => Promise<void>;
  onStartSetup: (setupToken: string, username: string, captchaGrant?: string) => Promise<void>;
  onVerifyTotp: (code: string, captchaGrant?: string) => Promise<void>;
  onCompleteCaptcha: (challengeId: string) => Promise<string>;
  onCancelTotp: () => void;
}

export function OnboardingView({
  error,
  pendingTotp,
  onLogin,
  onPasskeyLogin,
  onStartRegister,
  onStartSetup,
  onVerifyTotp,
  onCompleteCaptcha,
  onCancelTotp,
}: OnboardingProps) {
  const [tab, setTab] = useState<"login" | "invite" | "setup">("login");
  const [username, setUsername] = useState("");
  const [token, setToken] = useState("");
  const [code, setCode] = useState("");
  const [password, setPassword] = useState("");
  const [confirmPassword, setConfirmPassword] = useState("");
  const [qrDataUrl, setQrDataUrl] = useState("");
  const [copied, setCopied] = useState(false);
  const [busy, setBusy] = useState(false);
  const [localError, setLocalError] = useState<string | null>(null);
  const [captchaChallenge, setCaptchaChallenge] = useState<{ id: string; url: string } | null>(null);
  const [captchaGrant, setCaptchaGrant] = useState<string | null>(null);
  const [captchaBusy, setCaptchaBusy] = useState(false);

  useEffect(() => {
    if (pendingTotp) {
      setPassword("");
      setConfirmPassword("");
    }
    let alive = true;
    if (pendingTotp?.uri) {
      import("qrcode")
        .then(({ default: QRCode }) => QRCode.toDataURL(pendingTotp.uri, { width: 200, margin: 1 }))
        .then((url) => {
          if (alive) setQrDataUrl(url);
        })
        .catch(() => {});
    } else {
      setQrDataUrl("");
    }
    return () => {
      alive = false;
    };
  }, [pendingTotp]);

  const handleCaptcha = async () => {
    if (!captchaChallenge || captchaBusy) return;
    const url = new URL(captchaChallenge.url, window.location.origin).toString();
    window.open(url, "_blank", "noopener,noreferrer");
    setCaptchaBusy(true);
    setLocalError("Ожидаем завершения проверки в открывшейся вкладке…");
    try {
      const grant = await onCompleteCaptcha(captchaChallenge.id);
      setCaptchaGrant(grant);
      setCaptchaChallenge(null);
      setLocalError("Проверка пройдена. Повторите действие.");
    } catch (e) {
      if (!captureCaptchaRequired(e)) setLocalError((e as Error).message);
    } finally {
      setCaptchaBusy(false);
    }
  };

  const captureCaptchaRequired = (error: unknown): boolean => {
    if (typeof error !== "object" || error === null || !("data" in error)) return false;
    const data = (error as { data?: Record<string, unknown> }).data;
    if (data?.captcha_required !== true || typeof data.captcha_challenge_id !== "string" || typeof data.captcha_url !== "string") return false;
    setCaptchaChallenge({ id: data.captcha_challenge_id, url: data.captcha_url });
    setCaptchaGrant(null);
    setLocalError("Обнаружена подозрительная активность. Пройдите дополнительную проверку.");
    return true;
  };

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (busy) return;
    setBusy(true);
    setLocalError(null);
    try {
      if (pendingTotp) {
        await onVerifyTotp(code.trim(), captchaGrant ?? undefined);
      } else {
        if (tab === "login") {
          await onLogin(username.trim(), code.trim(), captchaGrant ?? undefined);
        } else if (tab === "invite") {
          await onStartRegister(token.trim(), username.trim(), captchaGrant ?? undefined);
          setCaptchaGrant(null);
        } else {
          await onStartSetup(token.trim(), username.trim(), captchaGrant ?? undefined);
          setCaptchaGrant(null);
        }
      }
    } catch (e) {
      if (!captureCaptchaRequired(e)) setLocalError((e as Error).message);
    } finally {
      setBusy(false);
    }
  };

  const copySecret = async () => {
    if (!pendingTotp) return;
    if (await copyToClipboard(pendingTotp.secret)) {
      setCopied(true);
      setTimeout(() => setCopied(false), 1500);
    }
  };

  return (
    <div className="flex min-h-screen items-center justify-center bg-[#1e1f22] p-4">
      <form
        onSubmit={handleSubmit}
        className="w-full max-w-md rounded-2xl border border-zinc-700/70 bg-[#2b2d31] p-6 shadow-2xl"
      >
        {pendingTotp ? (
          <>
            <h2 className="text-xl font-bold text-white">Привязка Google Authenticator</h2>
            <p className="mt-1 text-xs text-zinc-400">
              Отсканируйте QR-код в Google Authenticator или введите ключ вручную:
            </p>
            {qrDataUrl && (
              <div className="my-4 flex justify-center">
                <img src={qrDataUrl} alt="TOTP QR" className="rounded-xl bg-white p-2" />
              </div>
            )}
            <div className="mb-3 flex items-center gap-2 rounded-lg border border-zinc-700 bg-[#1e1f22] px-3 py-2">
              <code className="flex-1 truncate font-mono text-xs text-indigo-300">{pendingTotp.secret}</code>
              <button type="button" onClick={copySecret} className="text-zinc-400 hover:text-white">
                {copied ? <Check className="h-4 w-4 text-emerald-400" /> : <Copy className="h-4 w-4" />}
              </button>
            </div>
            <input
              value={code}
              onChange={(e) => setCode(e.target.value)}
              placeholder="6-значный код из приложения"
              className="w-full rounded-lg border border-zinc-700 bg-[#1e1f22] px-3 py-2.5 text-sm text-white outline-none focus:border-indigo-500"
              autoFocus
            />
            {(localError || error) && <p className="mt-2 text-xs text-rose-400">{localError || error}</p>}
            {captchaChallenge && (
              <button type="button" onClick={handleCaptcha} disabled={captchaBusy} className="mt-3 w-full rounded-lg border border-amber-700 bg-amber-950/40 px-4 py-2 text-sm text-amber-200 disabled:opacity-50">
                {captchaBusy ? "Ожидание проверки…" : "Пройти проверку безопасности"}
              </button>
            )}
            <div className="mt-4 flex justify-between">
              <button
                type="button"
                onClick={() => {
                  setCode("");
                  setCaptchaChallenge(null);
                  setCaptchaGrant(null);
                  onCancelTotp();
                }}
                className="rounded-lg px-4 py-2 text-sm text-zinc-300 hover:bg-zinc-700"
              >
                Назад
              </button>
              <button
                type="submit"
                disabled={busy}
                className="rounded-lg bg-indigo-600 px-5 py-2 text-sm font-medium text-white hover:bg-indigo-500 disabled:opacity-50"
              >
                {busy ? "Проверка..." : "Подтвердить и войти"}
              </button>
            </div>
          </>
        ) : (
          <>
            <h1 className="text-2xl font-bold text-white">HyperCord</h1>
            <p className="mt-0.5 text-xs text-zinc-400">Приватный E2EE мессенджер (Next.js + TOTP)</p>

            <div className="my-4 grid grid-cols-3 gap-1 rounded-lg bg-[#1e1f22] p-1">
              {(
                [
                  ["login", "Вход"],
                  ["invite", "Инвайт"],
                  ["setup", "Создать"],
                ] as const
              ).map(([k, label]) => (
                <button
                  key={k}
                  type="button"
                  onClick={() => {
                    setTab(k);
                    setPassword("");
                    setConfirmPassword("");
                    setCode("");
                    setLocalError(null);
                    setCaptchaChallenge(null);
                    setCaptchaGrant(null);
                  }}
                  className={`rounded-md py-1.5 text-xs font-medium transition ${
                    tab === k ? "bg-indigo-600 text-white" : "text-zinc-400 hover:text-white"
                  }`}
                >
                  {label}
                </button>
              ))}
            </div>

            <div className="space-y-3">
              {tab !== "login" && (
                <input
                  value={token}
                  onChange={(e) => setToken(e.target.value)}
                  placeholder={tab === "invite" ? "Код приглашения (HC-XXXX-XXXX)" : "SETUP_TOKEN сервера"}
                  className="w-full rounded-lg border border-zinc-700 bg-[#1e1f22] px-3 py-2.5 text-sm text-white outline-none focus:border-indigo-500"
                />
              )}
              <input
                value={username}
                onChange={(e) => setUsername(e.target.value)}
                placeholder="Имя пользователя"
                className="w-full rounded-lg border border-zinc-700 bg-[#1e1f22] px-3 py-2.5 text-sm text-white outline-none focus:border-indigo-500"
              />
              {tab === "login" && (
                <input
                  value={code}
                  onChange={(e) => setCode(e.target.value)}
                  placeholder="Код Google Authenticator (6 цифр)"
                  className="w-full rounded-lg border border-zinc-700 bg-[#1e1f22] px-3 py-2.5 text-sm text-white outline-none focus:border-indigo-500"
                />
              )}
            </div>

            {(localError || error) && <p className="mt-3 text-xs text-rose-400">{localError || error}</p>}
            {captchaChallenge && (
              <button type="button" onClick={handleCaptcha} disabled={captchaBusy} className="mt-3 w-full rounded-lg border border-amber-700 bg-amber-950/40 px-4 py-2 text-sm text-amber-200 disabled:opacity-50">
                {captchaBusy ? "Ожидание проверки…" : "Пройти проверку безопасности"}
              </button>
            )}

            <button
              type="submit"
              disabled={busy}
              className="mt-5 w-full rounded-lg bg-indigo-600 py-2.5 text-sm font-semibold text-white hover:bg-indigo-500 disabled:opacity-50"
            >
              {busy ? "Загрузка..." : tab === "login" ? "Войти" : "Создать ключ Google Auth"}
            </button>
            {tab === "login" && onPasskeyLogin && (
              <button
                type="button"
                data-testid="passkey-login-btn"
                disabled={busy || !username.trim()}
                onClick={async () => {
                  if (busy) return;
                  setBusy(true);
                  setLocalError(null);
                  try {
                    await onPasskeyLogin(username.trim());
                  } catch (e) {
                    setLocalError((e as Error).message);
                  } finally {
                    setBusy(false);
                  }
                }}
                className="mt-2.5 flex w-full items-center justify-center gap-2 rounded-lg border border-zinc-700 bg-[#1e1f22] py-2 text-xs font-semibold text-zinc-200 hover:border-indigo-500 hover:text-white disabled:opacity-50"
              >
                <Fingerprint className="h-4 w-4 text-indigo-400" />
                Войти через Passkey / Биометрию
              </button>
            )}
          </>
        )}
      </form>
    </div>
  );
}

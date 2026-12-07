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

  const [passkeySupported, setPasskeySupported] = useState<boolean | null>(null);

  useEffect(() => {
    if (typeof window === "undefined") return;
    const supported =
      Boolean(window.isSecureContext) &&
      typeof window.PublicKeyCredential !== "undefined" &&
      typeof navigator.credentials?.get === "function";
    setPasskeySupported(supported);
  }, []);

  const copySecret = async () => {
    if (!pendingTotp) return;
    if (await copyToClipboard(pendingTotp.secret)) {
      setCopied(true);
      setTimeout(() => setCopied(false), 1500);
    } else {
      setLocalError("Не удалось скопировать в буфер — выделите ключ вручную.");
    }
  };

  return (
    <div className="hc-auth-page" data-theme="graphite">
      <form onSubmit={handleSubmit} className="hc-auth-card" aria-labelledby="auth-heading">
        {pendingTotp ? (
          <>
            <header className="hc-auth-head">
              <span className="hc-auth-badge" aria-hidden="true">2FA</span>
              <div>
                <h2 id="auth-heading">Привязка Google Authenticator</h2>
                <p>Отсканируйте QR-код или введите секретный ключ вручную.</p>
              </div>
            </header>
            <div className="hc-auth-body">
              {qrDataUrl && (
                <div style={{ display: "flex", justifyContent: "center" }}>
                  <img
                    src={qrDataUrl}
                    alt="QR-код для TOTP"
                    style={{ borderRadius: "10px", background: "#fff", padding: "8px", width: "184px", height: "184px" }}
                  />
                </div>
              )}
              <div
                style={{
                  display: "flex",
                  alignItems: "center",
                  gap: "8px",
                  borderRadius: "8px",
                  background: "rgba(56,56,61,.85)",
                  padding: "8px 10px",
                }}
              >
                <code
                  style={{
                    flex: 1,
                    overflow: "hidden",
                    textOverflow: "ellipsis",
                    fontFamily: '"Geist Mono Local", monospace',
                    fontSize: "12px",
                    color: "#c8dff7",
                  }}
                >
                  {pendingTotp.secret}
                </code>
                <button
                  type="button"
                  onClick={copySecret}
                  aria-label="Скопировать секрет TOTP"
                  title="Скопировать ключ"
                  style={{ color: "#d0d0d3", padding: "4px", borderRadius: "6px" }}
                >
                  {copied ? <Check className="h-4 w-4 text-emerald-400" /> : <Copy className="h-4 w-4" />}
                </button>
              </div>
              <label className="hc-auth-field">
                Одноразовый код (6 цифр)
                <input
                  value={code}
                  onChange={(e) => setCode(e.target.value)}
                  inputMode="numeric"
                  autoComplete="one-time-code"
                  placeholder="000 000"
                  autoFocus
                  required
                />
              </label>
              {(localError || error) && (
                <p className="hc-auth-error" role="alert">
                  {localError || error}
                </p>
              )}
              {captchaChallenge && (
                <button
                  type="button"
                  onClick={handleCaptcha}
                  disabled={captchaBusy}
                  className="hc-auth-secondary"
                >
                  {captchaBusy ? "Ожидание проверки…" : "Пройти проверку безопасности"}
                </button>
              )}
              <div style={{ display: "grid", gridTemplateColumns: "auto 1fr", gap: "8px", marginTop: "4px" }}>
                <button
                  type="button"
                  onClick={() => {
                    setCode("");
                    setCaptchaChallenge(null);
                    setCaptchaGrant(null);
                    onCancelTotp();
                  }}
                  className="hc-auth-secondary"
                  style={{ paddingInline: "14px" }}
                >
                  Назад
                </button>
                <button type="submit" disabled={busy} className="hc-auth-primary">
                  {busy ? "Проверка…" : "Подтвердить и войти"}
                </button>
              </div>
            </div>
            <footer className="hc-auth-foot">
              <span>@{pendingTotp.username}</span>
              <span>RFC 6238 TOTP · E2EE</span>
            </footer>
          </>
        ) : (
          <>
            <header className="hc-auth-head">
              <span className="hc-auth-badge" aria-hidden="true">HC</span>
              <div>
                <h1 id="auth-heading">HyperCord</h1>
                <p>Приватный E2EE-мессенджер (TOTP / Passkey)</p>
              </div>
            </header>

            <div className="hc-auth-body">
              <div className="hc-auth-tabs" role="tablist" aria-label="Способ входа">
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
                    role="tab"
                    aria-selected={tab === k}
                    onClick={() => {
                      setTab(k);
                      setPassword("");
                      setConfirmPassword("");
                      setCode("");
                      setLocalError(null);
                      setCaptchaChallenge(null);
                      setCaptchaGrant(null);
                    }}
                    className="hc-auth-tab"
                  >
                    {label}
                  </button>
                ))}
              </div>

              {tab !== "login" && (
                <label className="hc-auth-field">
                  {tab === "invite" ? "Код приглашения" : "SETUP_TOKEN сервера"}
                  <input
                    value={token}
                    onChange={(e) => setToken(e.target.value)}
                    placeholder={tab === "invite" ? "HC-XXXX-XXXX" : "Секретный токен первичной настройки"}
                    autoComplete="off"
                    required
                  />
                </label>
              )}

              <label className="hc-auth-field">
                Имя пользователя
                <input
                  value={username}
                  onChange={(e) => setUsername(e.target.value)}
                  placeholder="Логин"
                  autoComplete="username"
                  required
                />
              </label>

              {tab === "login" && (
                <label className="hc-auth-field">
                  Код Google Authenticator или код восстановления
                  <input
                    value={code}
                    onChange={(e) => setCode(e.target.value)}
                    placeholder="6 цифр или recovery-код"
                    autoComplete="one-time-code"
                  />
                </label>
              )}

              {(localError || error) && (
                <p className="hc-auth-error" role="alert">
                  {localError || error}
                </p>
              )}

              {captchaChallenge && (
                <button
                  type="button"
                  onClick={handleCaptcha}
                  disabled={captchaBusy}
                  className="hc-auth-secondary"
                >
                  {captchaBusy ? "Ожидание проверки…" : "Пройти проверку безопасности"}
                </button>
              )}

              <button type="submit" disabled={busy} className="hc-auth-primary">
                {busy ? "Загрузка…" : tab === "login" ? "Войти" : "Создать ключ Google Auth"}
              </button>

              {tab === "login" && onPasskeyLogin && (
                <>
                  <button
                    type="button"
                    data-testid="passkey-login-btn"
                    disabled={busy || !username.trim() || passkeySupported === false}
                    title={
                      passkeySupported === false
                        ? "Passkey требует HTTPS (или localhost) и браузер с поддержкой WebAuthn"
                        : !username.trim()
                          ? "Сначала введите имя пользователя"
                          : "Войти с помощью Passkey / биометрии"
                    }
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
                    className="hc-auth-secondary"
                  >
                    <Fingerprint className="h-4 w-4" />
                    Войти через Passkey / Биометрию
                  </button>
                  {passkeySupported === false && (
                    <p className="hc-auth-info">
                      Passkey недоступен в этом контексте (требуется HTTPS и WebAuthn). Используйте код TOTP или код восстановления.
                    </p>
                  )}
                  {passkeySupported !== false && !username.trim() && (
                    <p className="hc-auth-info" style={{ fontSize: "11.5px", opacity: 0.85 }}>
                      Для входа через Passkey укажите имя пользователя выше.
                    </p>
                  )}
                </>
              )}
            </div>

            <footer className="hc-auth-foot">
              <span>Сквозное шифрование E2EE</span>
              <span>Graphite v14</span>
            </footer>
          </>
        )}
      </form>
    </div>
  );
}

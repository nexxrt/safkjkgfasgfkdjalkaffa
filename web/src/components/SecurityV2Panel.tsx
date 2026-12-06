"use client";

import React, { useCallback, useEffect, useState } from "react";
import { Check, Copy, KeyRound, ShieldCheck, Fingerprint, History, Trash2 } from "lucide-react";
import { copyToClipboard } from "@/lib/sound";
import { b64uDecode, b64uEncode } from "@/lib/crypto";
import { generateMLKEM1024Keypair } from "@/lib/pqc-crypto";

interface PasskeyItem {
  cred_id: string;
  name: string;
  alg: number;
  sign_count: number;
  created_at: number;
  last_used?: number;
}

interface AuditEntry {
  audit_id: number;
  created_at: number;
  actor_user_id: string;
  actor_role: string;
  ip: string;
  action: string;
  target: string;
  outcome: string;
  detail: string;
}

export function SecurityV2Panel({
  token,
  role,
  onSavePqcSeed,
}: {
  token?: string;
  role: string;
  onSavePqcSeed?: (seed64: Uint8Array) => Promise<void>;
}) {
  // TOTP recovery codes
  const [recoveryCount, setRecoveryCount] = useState<{ remaining: number; total: number } | null>(null);
  const [generatedCodes, setGeneratedCodes] = useState<string[] | null>(null);
  const [recoveryErr, setRecoveryErr] = useState<string | null>(null);
  const [copiedCodes, setCopiedCodes] = useState(false);

  // Passkeys (WebAuthn)
  const [passkeys, setPasskeys] = useState<PasskeyItem[]>([]);
  const [passkeyName, setPasskeyName] = useState("");
  const [passkeyMsg, setPasskeyMsg] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  // PQC ML-KEM-1024
  const [pqcStatus, setPqcStatus] = useState<string | null>(null);

  // Admin audit log
  const [auditLogs, setAuditLogs] = useState<AuditEntry[]>([]);
  const [showAudit, setShowAudit] = useState(false);

  const loadStatus = useCallback(async () => {
    if (!token) return;
    try {
      const [recRes, pkRes] = await Promise.all([
        fetch("/api/users/me/totp/recovery-codes", { headers: { Authorization: `Bearer ${token}` } }),
        fetch("/api/auth/passkeys", { headers: { Authorization: `Bearer ${token}` } }),
      ]);
      if (recRes.ok) {
        const d = await recRes.json();
        setRecoveryCount({ remaining: d.remaining ?? 0, total: d.total ?? 0 });
      }
      if (pkRes.ok) {
        const d = await pkRes.json();
        setPasskeys(Array.isArray(d.credentials) ? d.credentials : []);
      }
    } catch {}
  }, [token]);

  useEffect(() => {
    void loadStatus();
  }, [loadStatus]);

  const handleGenerateRecoveryCodes = async () => {
    if (!token || busy) return;
    setBusy(true);
    setRecoveryErr(null);
    try {
      const res = await fetch("/api/users/me/totp/recovery-codes", {
        method: "POST",
        headers: { Authorization: `Bearer ${token}` },
      });
      const data = await res.json().catch(() => null);
      if (!res.ok) {
        setRecoveryErr(data?.error || `HTTP ${res.status}`);
        return;
      }
      if (Array.isArray(data?.codes)) {
        setGeneratedCodes(data.codes);
        setRecoveryCount({ remaining: data.remaining ?? data.codes.length, total: data.total ?? data.codes.length });
      }
    } catch (e: unknown) {
      setRecoveryErr(e instanceof Error ? e.message : "Не удалось сгенерировать коды");
    } finally {
      setBusy(false);
    }
  };

  const handleEnrollPQC = async () => {
    if (!token || busy) return;
    setBusy(true);
    setPqcStatus(null);
    try {
      const pair = generateMLKEM1024Keypair();
      if (onSavePqcSeed) {
        await onSavePqcSeed(pair.seed64);
      }
      const pubB64 = b64uEncode(pair.publicKey);
      const res = await fetch("/api/users/me/pqc-key", {
        method: "PUT",
        headers: { "Content-Type": "application/json", Authorization: `Bearer ${token}` },
        body: JSON.stringify({ pqc_kem_pubkey: pubB64 }),
      });
      if (!res.ok) {
        const d = await res.json().catch(() => null);
        throw new Error(d?.error || `HTTP ${res.status}`);
      }
      setPqcStatus("Гибридный постквантовый ключ FIPS 203 ML-KEM-1024 (1568 Б) зарегистрирован и сохранён в зашифрованном хранилище.");
    } catch (e: unknown) {
      setPqcStatus(`Ошибка: ${e instanceof Error ? e.message : String(e)}`);
    } finally {
      setBusy(false);
    }
  };

  const handleRegisterPasskey = async () => {
    if (!token || busy) return;
    if (typeof window === "undefined" || !window.PublicKeyCredential || !navigator.credentials) {
      setPasskeyMsg("WebAuthn / Passkeys не поддерживаются этим браузером.");
      return;
    }
    setBusy(true);
    setPasskeyMsg(null);
    try {
      const beginRes = await fetch("/api/auth/passkeys/register/begin", {
        method: "POST",
        headers: { Authorization: `Bearer ${token}` },
      });
      const opts = await beginRes.json();
      if (!beginRes.ok) throw new Error(opts?.error || `HTTP ${beginRes.status}`);

      const excludeCredentials = Array.isArray(opts.excludeCredentials)
        ? (opts.excludeCredentials as Array<{ id: string }>).map((c) => ({
            type: "public-key" as const,
            id: b64uDecode(c.id) as unknown as BufferSource,
          }))
        : undefined;

      const cred = (await navigator.credentials.create({
        publicKey: {
          challenge: b64uDecode(opts.challenge) as unknown as BufferSource,
          rp: opts.rp,
          user: {
            id: b64uDecode(opts.user.id) as unknown as BufferSource,
            name: opts.user.name,
            displayName: opts.user.displayName || opts.user.name,
          },
          pubKeyCredParams: opts.pubKeyCredParams,
          excludeCredentials,
          authenticatorSelection: { userVerification: "required" },
          timeout: opts.timeout || 120000,
        },
      })) as PublicKeyCredential | null;
      if (!cred) throw new Error("Регистрация Passkey отменена");

      const att = cred.response as AuthenticatorAttestationResponse;
      const spki = att.getPublicKey?.();
      if (!spki) throw new Error("Браузер не вернул публичный ключ SPKI");
      const alg = att.getPublicKeyAlgorithm?.() ?? -7;
      const authData = att.getAuthenticatorData?.();

      const finishRes = await fetch("/api/auth/passkeys/register/finish", {
        method: "POST",
        headers: { "Content-Type": "application/json", Authorization: `Bearer ${token}` },
        body: JSON.stringify({
          challenge: opts.challenge,
          cred_id: cred.id,
          name: passkeyName.trim() || "Устройство Passkey",
          pubkey_spki: b64uEncode(new Uint8Array(spki)),
          alg,
          client_data_json: b64uEncode(new Uint8Array(att.clientDataJSON)),
          ...(authData ? { authenticator_data: b64uEncode(new Uint8Array(authData)) } : {}),
        }),
      });
      const finData = await finishRes.json().catch(() => null);
      if (!finishRes.ok) throw new Error(finData?.error || `HTTP ${finishRes.status}`);
      setPasskeyName("");
      setPasskeyMsg("Passkey успешно добавлен!");
      await loadStatus();
    } catch (e: unknown) {
      setPasskeyMsg(e instanceof Error ? e.message : "Не удалось добавить Passkey");
    } finally {
      setBusy(false);
    }
  };

  const handleDeletePasskey = async (credId: string) => {
    if (!token) return;
    const res = await fetch(`/api/auth/passkeys/${encodeURIComponent(credId)}`, {
      method: "DELETE",
      headers: { Authorization: `Bearer ${token}` },
    });
    if (!res.ok) {
      const d = await res.json().catch(() => null);
      setPasskeyMsg(`Ошибка удаления Passkey: ${d?.error || `HTTP ${res.status}`}`);
      return;
    }
    setPasskeyMsg(null);
    await loadStatus();
  };

  const handleLoadAuditLogs = async () => {
    if (!token) return;
    const nextOpen = !showAudit;
    setShowAudit(nextOpen);
    if (!nextOpen) return;
    const res = await fetch("/api/admin/audit-logs?limit=50", {
      headers: { Authorization: `Bearer ${token}` },
    });
    if (res.ok) {
      const data = await res.json();
      setAuditLogs(Array.isArray(data.entries) ? data.entries : []);
    }
  };

  return (
    <div className="space-y-5 border-t border-zinc-800 pt-4" data-testid="security-v2-panel">
      {/* 1. TOTP One-Time Recovery Codes */}
      <div className="space-y-2">
        <div className="flex items-center justify-between gap-2">
          <div>
            <div className="flex items-center gap-1.5 text-xs font-bold uppercase text-zinc-400">
              <KeyRound className="h-3.5 w-3.5 text-amber-400" />
              Резервные коды восстановления TOTP
            </div>
            <div className="text-xs text-zinc-500">
              {recoveryCount
                ? `Осталось неиспользованных: ${recoveryCount.remaining} из ${recoveryCount.total}`
                : "Одноразовые коды для входа при потере телефона с аутентификатором"}
            </div>
          </div>
          <button
            type="button"
            data-testid="generate-recovery-codes-btn"
            disabled={busy}
            onClick={() => void handleGenerateRecoveryCodes()}
            className="rounded-lg bg-amber-600 px-3 py-1.5 text-xs font-semibold text-white hover:bg-amber-500 disabled:opacity-50"
          >
            Сгенерировать 8 кодов
          </button>
        </div>

        {recoveryErr && <div className="text-xs text-rose-400">{recoveryErr}</div>}

        {generatedCodes && (
          <div className="rounded-xl border border-amber-500/40 bg-amber-950/20 p-3 space-y-2">
            <div className="flex items-center justify-between text-xs text-amber-300">
              <span>Сохраните эти коды в надёжном месте — повторно показать их невозможно:</span>
              <button
                type="button"
                onClick={() => {
                  copyToClipboard(generatedCodes.join("\n"));
                  setCopiedCodes(true);
                  setTimeout(() => setCopiedCodes(false), 1800);
                }}
                className="flex items-center gap-1 rounded bg-amber-600/80 px-2 py-1 text-[11px] font-semibold text-white"
              >
                {copiedCodes ? <Check className="h-3 w-3" /> : <Copy className="h-3 w-3" />}
                {copiedCodes ? "Скопировано" : "Копировать"}
              </button>
            </div>
            <div className="grid grid-cols-2 gap-1.5 font-mono text-xs text-amber-200">
              {generatedCodes.map((c) => (
                <code key={c} className="rounded bg-[#1e1f22] px-2 py-1 text-center select-all">
                  {c}
                </code>
              ))}
            </div>
          </div>
        )}
      </div>

      {/* 2. WebAuthn / Passkeys */}
      <div className="space-y-2 border-t border-zinc-800 pt-4">
        <div className="flex items-center gap-1.5 text-xs font-bold uppercase text-zinc-400">
          <Fingerprint className="h-3.5 w-3.5 text-indigo-400" />
          Passkeys / WebAuthn (Windows Hello / Биометрия)
        </div>
        <div className="flex gap-2">
          <input
            type="text"
            value={passkeyName}
            onChange={(e) => setPasskeyName(e.target.value)}
            placeholder="Название ключа (напр. Ноутбук Windows Hello)"
            className="flex-1 rounded-lg border border-zinc-700 bg-[#1e1f22] px-3 py-1.5 text-xs text-white placeholder-zinc-500"
          />
          <button
            type="button"
            disabled={busy}
            onClick={() => void handleRegisterPasskey()}
            className="rounded-lg bg-indigo-600 px-3 py-1.5 text-xs font-semibold text-white hover:bg-indigo-500 disabled:opacity-50"
          >
            Добавить Passkey
          </button>
        </div>
        {passkeyMsg && <div className="text-xs text-indigo-300">{passkeyMsg}</div>}
        {passkeys.length > 0 && (
          <div className="space-y-1.5">
            {passkeys.map((pk) => (
              <div
                key={pk.cred_id}
                className="flex items-center justify-between rounded-lg border border-zinc-700/70 bg-[#1e1f22] px-3 py-2 text-xs"
              >
                <div>
                  <div className="font-semibold text-white">{pk.name}</div>
                  <div className="text-[11px] text-zinc-400">
                    Алгоритм: {pk.alg === -8 ? "Ed25519" : "ES256 (P-256)"} • Использований: {pk.sign_count}
                  </div>
                </div>
                <button
                  type="button"
                  onClick={() => void handleDeletePasskey(pk.cred_id)}
                  className="rounded bg-rose-600/20 p-1.5 text-rose-400 hover:bg-rose-600/40"
                >
                  <Trash2 className="h-3.5 w-3.5" />
                </button>
              </div>
            ))}
          </div>
        )}
      </div>

      {/* 3. Post-Quantum Hybrid ML-KEM-1024 + CNSA 2.0 */}
      <div className="space-y-2 border-t border-zinc-800 pt-4">
        <div className="flex items-center justify-between gap-2">
          <div>
            <div className="flex items-center gap-1.5 text-xs font-bold uppercase text-zinc-400">
              <ShieldCheck className="h-3.5 w-3.5 text-emerald-400" />
              Постквантовая защита (FIPS 203 ML-KEM-1024 + AES-256-GCM)
            </div>
            <div className="text-xs text-zinc-500">
              Гибридное запечатывание ключей комнаты X25519 + ML-KEM-1024 (защита от Harvest Now, Decrypt Later)
            </div>
          </div>
          <button
            type="button"
            disabled={busy}
            onClick={() => void handleEnrollPQC()}
            className="shrink-0 rounded-lg bg-emerald-600 px-3 py-1.5 text-xs font-semibold text-white hover:bg-emerald-500 disabled:opacity-50"
          >
            Активировать PQC
          </button>
        </div>
        {pqcStatus && <div className="text-xs text-emerald-300">{pqcStatus}</div>}
      </div>

      {/* 4. Admin Security Audit Log */}
      {role === "admin" && (
        <div className="space-y-2 border-t border-zinc-800 pt-4">
          <button
            type="button"
            data-testid="toggle-audit-logs-btn"
            onClick={() => void handleLoadAuditLogs()}
            className="flex items-center gap-1.5 text-xs font-bold uppercase text-zinc-300 hover:text-white"
          >
            <History className="h-3.5 w-3.5 text-sky-400" />
            Журнал аудита безопасности и ротаций ключей ({showAudit ? "скрыть" : "показать"})
          </button>
          {showAudit && (
            <div className="max-h-56 overflow-y-auto rounded-lg border border-zinc-700/80 bg-[#1e1f22] p-2.5 font-mono text-[11px] space-y-1">
              {auditLogs.length === 0 ? (
                <div className="text-zinc-500">Записей аудита пока нет.</div>
              ) : (
                auditLogs.map((e) => (
                  <div key={e.audit_id} className="flex flex-wrap gap-2 border-b border-zinc-800/70 pb-1 text-zinc-300">
                    <span className="text-zinc-500">{new Date(e.created_at * 1000).toLocaleString("ru-RU")}</span>
                    <span className={e.outcome === "ok" ? "text-emerald-400" : "text-rose-400"}>[{e.outcome}]</span>
                    <span className="font-semibold text-sky-300">{e.action}</span>
                    {e.detail && <span className="text-zinc-400">{e.detail}</span>}
                  </div>
                ))
              )}
            </div>
          )}
        </div>
      )}
    </div>
  );
}

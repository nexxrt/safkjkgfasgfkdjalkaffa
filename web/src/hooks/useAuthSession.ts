"use client";

import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import {
  authPublicKey,
  b64uDecode,
  b64uEncode,
  decryptLegacyLoginBundle,
  encryptBundle,
  generateBundle,
  identityPublicKey,
  randomBytes,
  safeUUID,
  sealRoomKey,
  type UserKeyBundle,
} from "@/lib/crypto";
import { unsealRoomKeyAny } from "@/lib/pqc-crypto";
import { shouldAcceptSyncedRoomKey } from "@/lib/p2p-signal-guard";
import { getAndroidBridge } from "@/lib/sound";
import { clearDecryptedImageCache } from "@/lib/decrypted-image-cache";
import { clearSessionClientStorage } from "@/lib/session-cleanup";
import type { SessionData } from "@/lib/app-types";

export interface PendingTotpState {
  username: string;
  secret: string;
  uri: string;
  deviceId: string;
  kekB64: string;
  bundle: UserKeyBundle;
}

export interface TotpResetPromptState {
  secret: string;
  uri: string;
  code: string;
  error?: string;
}

export interface UseAuthSessionParams {
  onChannelFromBroadcast: (channelId: string) => void;
  onInitialChannelRestored: (channelId: string) => void;
  onLogoutCleanup: () => void;
}

/**
 * Manages authentication state, E2EE room-key bundles, API requests, and cross-tab session sync.
 */
export function useAuthSession({
  onChannelFromBroadcast,
  onInitialChannelRestored,
  onLogoutCleanup,
}: UseAuthSessionParams) {
  const [session, setSession] = useState<SessionData | null>(null);
  const [authError, setAuthError] = useState<string | null>(null);
  const [pendingTotp, setPendingTotp] = useState<PendingTotpState | null>(null);
  const [totpResetPrompt, setTotpResetPrompt] = useState<TotpResetPromptState | null>(null);
  const [adminResetTempCode, setAdminResetTempCode] = useState<{ username: string; code: string } | null>(null);

  const sessionRef = useRef<SessionData | null>(null);
  const bcRef = useRef<BroadcastChannel | null>(null);
  const onLogoutCleanupRef = useRef(onLogoutCleanup);
  onLogoutCleanupRef.current = onLogoutCleanup;
  const onChannelFromBroadcastRef = useRef(onChannelFromBroadcast);
  onChannelFromBroadcastRef.current = onChannelFromBroadcast;
  const onInitialChannelRestoredRef = useRef(onInitialChannelRestored);
  onInitialChannelRestoredRef.current = onInitialChannelRestored;

  useEffect(() => {
    sessionRef.current = session;
    const android = getAndroidBridge();
    if (session?.token) {
      android?.setSession?.(session.token, session.userId, window.location.origin);
    } else {
      android?.clearSession?.();
    }
  }, [session]);

  const getTabDeviceId = useCallback(() => {
    let id = sessionStorage.getItem("hc_tab_device_id");
    if (!id) {
      id = safeUUID();
      sessionStorage.setItem("hc_tab_device_id", id);
    }
    return id;
  }, []);

  useEffect(() => {
    try {
      const savedCh = localStorage.getItem("hc_last_channel_id");
      if (savedCh) onInitialChannelRestoredRef.current(savedCh);
    } catch {}

    try {
      const raw = localStorage.getItem("hc_web_session");
      if (raw) {
        const parsed = JSON.parse(raw) as SessionData;
        if (parsed?.token && parsed?.userId && parsed?.bundle) {
          if (parsed.deviceId) {
            try {
              sessionStorage.setItem("hc_tab_device_id", parsed.deviceId);
            } catch {}
          }
          setSession(parsed);
        }
      }
    } catch {}

    const bc = new BroadcastChannel("hypercord_sync");
    bcRef.current = bc;
    bc.onmessage = (ev) => {
      if (ev.data?.type === "logout") {
        const current = sessionRef.current;
        if (current?.token) {
          void fetch("/api/auth/logout", {
            method: "POST",
            headers: { Authorization: `Bearer ${current.token}` },
          }).catch(() => {});
        }
        clearDecryptedImageCache();
        clearSessionClientStorage(localStorage);
        onLogoutCleanupRef.current();
        setSession(null);
      } else if (ev.data?.type === "channel") {
        onChannelFromBroadcastRef.current(String(ev.data.channelId || "general"));
      }
    };
    return () => bc.close();
  }, []);

  const persistSession = useCallback((s: SessionData | null) => {
    setSession(s);
    if (s) {
      try {
        localStorage.setItem("hc_web_session", JSON.stringify(s));
        if (s.deviceId) sessionStorage.setItem("hc_tab_device_id", s.deviceId);
      } catch {}
    } else {
      clearDecryptedImageCache();
      clearSessionClientStorage(localStorage);
      onLogoutCleanupRef.current();
      bcRef.current?.postMessage({ type: "logout" });
    }
  }, []);

  const currentRoomKey = useMemo(() => {
    if (!session) return null;
    const epochs = Object.keys(session.bundle.room_keys)
      .map(Number)
      .sort((a, b) => b - a);
    if (epochs.length === 0) return null;
    return { epoch: epochs[0], key: b64uDecode(session.bundle.room_keys[String(epochs[0])]) };
  }, [session]);

  const currentRoomKeyRef = useRef(currentRoomKey);
  useLayoutEffect(() => {
    currentRoomKeyRef.current = currentRoomKey;
  }, [currentRoomKey]);

  const apiFetch = useCallback(
    async (path: string, opts: RequestInit = {}, tok?: string) => {
      const token = tok ?? sessionRef.current?.token;
      const headers: Record<string, string> = {
        "Content-Type": "application/json",
        ...(opts.headers as Record<string, string>),
      };
      if (token) headers["Authorization"] = `Bearer ${token}`;
      const res = await fetch(path, { ...opts, headers });
      const data = await res.json().catch(() => ({}));
      if (res.status === 401 && sessionRef.current) {
        persistSession(null);
      }
      if (!res.ok) {
        const error = new Error(data.error || `HTTP ${res.status}`) as Error & {
          status: number;
          data: Record<string, unknown>;
        };
        error.status = res.status;
        error.data = data;
        throw error;
      }
      return data;
    },
    [persistSession],
  );

  const syncRoomKeys = useCallback(
    async (sess: SessionData) => {
      const [res, membersRes] = await Promise.all([
        apiFetch("/api/room/keys", {}, sess.token),
        apiFetch("/api/room/members", {}, sess.token).catch(() => ({ members: [] })),
      ]);
      const keys = (res.keys || []) as { epoch: number; encrypted_room_key: string; granted_by?: string }[];
      const adminUserIds = new Set<string>();
      if (sess.role === "admin") adminUserIds.add(sess.userId);
      const rawMembers = Array.isArray(membersRes?.members) ? membersRes.members : [];
      for (const m of rawMembers as Array<{ user_id?: string; role?: string }>) {
        if (m?.role === "admin" && typeof m.user_id === "string" && m.user_id) {
          adminUserIds.add(m.user_id);
        }
      }
      let changed = false;
      const nextBundle: UserKeyBundle = {
        ...sess.bundle,
        room_keys: { ...sess.bundle.room_keys },
      };
      const sortedKeys = [...keys].sort((a, b) => Number(a.epoch || 0) - Number(b.epoch || 0));
      for (const k of sortedKeys) {
        const epNum = Number(k.epoch || 0);
        const ep = String(epNum);
        const existingEpochs = Object.keys(nextBundle.room_keys)
          .map(Number)
          .filter((n) => Number.isInteger(n) && n >= 1);
        if (
          !shouldAcceptSyncedRoomKey({
            epoch: epNum,
            grantedBy: String(k.granted_by || ""),
            selfUserId: sess.userId,
            adminUserIds,
            existingEpochs,
          })
        ) {
          continue;
        }
        try {
          const rk = await unsealRoomKeyAny(k.encrypted_room_key, nextBundle);
          if (rk.byteLength !== 32) continue;
          nextBundle.room_keys[ep] = b64uEncode(rk);
          changed = true;
        } catch {}
      }
      if (changed) {
        const updated = { ...sess, bundle: nextBundle };
        persistSession(updated);
        const encB = encryptBundle(nextBundle, b64uDecode(sess.kekB64));
        await apiFetch(
          "/api/users/me/bundle",
          {
            method: "PUT",
            body: JSON.stringify({ enc_key_bundle: encB, bundle_version: sess.bundleVersion || 1 }),
          },
          sess.token,
        );
      }
    },
    [apiFetch, persistSession],
  );

  const waitForCaptcha = useCallback(
    async (challengeId: string): Promise<string> => {
      const deadline = Date.now() + 4 * 60 * 1000;
      while (Date.now() < deadline) {
        const status = await apiFetch(
          "/api/auth/captcha/status",
          {
            method: "POST",
            body: JSON.stringify({ challenge_id: challengeId }),
          },
          "",
        );
        if (status.completed === true && typeof status.captcha_grant === "string") {
          return status.captcha_grant;
        }
        await new Promise((resolve) => setTimeout(resolve, 2000));
      }
      throw new Error("Время проверки истекло. Повторите вход.");
    },
    [apiFetch],
  );

  const rethrowCaptchaRequired = (error: unknown): boolean => {
    if (typeof error === "object" && error !== null && "data" in error) {
      const data = (error as { data?: Record<string, unknown> }).data;
      if (data?.captcha_required === true) throw error;
    }
    return false;
  };

  const handleStartSetup = useCallback(
    async (setupToken: string, username: string, captchaGrant?: string) => {
      setAuthError(null);
      try {
        const deviceId = getTabDeviceId();
        const roomKey = randomBytes(32);
        const kek = randomBytes(32);
        const kekB64 = b64uEncode(kek);
        const bundle = generateBundle(roomKey);
        const encB = encryptBundle(bundle, kek);
        const idPub = identityPublicKey(bundle);
        const sealedRoomKey = sealRoomKey(roomKey, idPub);
        const res = await apiFetch("/api/setup", {
          method: "POST",
          body: JSON.stringify({
            setup_token: setupToken,
            username,
            device_id: deviceId,
            device_name: "Web Browser",
            bundle_version: 1,
            sync_key: kekB64,
            auth_pubkey: b64uEncode(authPublicKey(bundle)),
            identity_pubkey: b64uEncode(idPub),
            enc_key_bundle: encB,
            encrypted_room_key: sealedRoomKey,
            captcha_grant: captchaGrant,
          }),
        });
        setPendingTotp({
          username,
          secret: res.totp_secret,
          uri: res.otpauth_uri,
          deviceId,
          kekB64,
          bundle,
        });
      } catch (e) {
        rethrowCaptchaRequired(e);
        setAuthError((e as Error).message);
      }
    },
    [apiFetch, getTabDeviceId],
  );

  const handleStartRegister = useCallback(
    async (inviteCode: string, username: string, captchaGrant?: string) => {
      setAuthError(null);
      try {
        const deviceId = getTabDeviceId();
        const kek = randomBytes(32);
        const kekB64 = b64uEncode(kek);
        const bundle = generateBundle();
        const encB = encryptBundle(bundle, kek);
        const res = await apiFetch("/api/register", {
          method: "POST",
          body: JSON.stringify({
            invite_code: inviteCode,
            username,
            device_id: deviceId,
            device_name: "Web Browser",
            bundle_version: 1,
            sync_key: kekB64,
            auth_pubkey: b64uEncode(authPublicKey(bundle)),
            identity_pubkey: b64uEncode(identityPublicKey(bundle)),
            enc_key_bundle: encB,
            captcha_grant: captchaGrant,
          }),
        });
        setPendingTotp({
          username,
          secret: res.totp_secret,
          uri: res.otpauth_uri,
          deviceId,
          kekB64,
          bundle,
        });
      } catch (e) {
        rethrowCaptchaRequired(e);
        setAuthError((e as Error).message);
      }
    },
    [apiFetch, getTabDeviceId],
  );

  const handleVerifyTotp = useCallback(
    async (code: string, captchaGrant?: string) => {
      if (!pendingTotp) return;
      setAuthError(null);
      try {
        const res = await apiFetch("/api/auth/verify-totp", {
          method: "POST",
          body: JSON.stringify({
            username: pendingTotp.username,
            device_id: pendingTotp.deviceId,
            device_name: "Web Browser",
            code,
            captcha_grant: captchaGrant,
          }),
        });
        const sess: SessionData = {
          token: res.session_token,
          userId: res.user_id,
          username: res.username,
          role: res.role,
          deviceId: res.device_id,
          kekB64: pendingTotp.kekB64,
          bundleVersion: Number(res.bundle_version || 1),
          bundle: pendingTotp.bundle,
        };
        setPendingTotp(null);
        persistSession(sess);
      } catch (e) {
        rethrowCaptchaRequired(e);
        setAuthError((e as Error).message);
      }
    },
    [apiFetch, pendingTotp, persistSession],
  );

  const handleLogin = useCallback(
    async (username: string, code: string, captchaGrant?: string) => {
      setAuthError(null);
      try {
        let deviceId = getTabDeviceId();
        // eslint-disable-next-line @typescript-eslint/no-explicit-any
        let res: Record<string, any>;
        try {
          res = await apiFetch("/api/auth/login-totp", {
            method: "POST",
            body: JSON.stringify({
              username,
              device_id: deviceId,
              device_name: "Web Browser",
              code,
              captcha_grant: captchaGrant,
            }),
          });
        } catch (err) {
          if (
            (err as { status?: number })?.status === 403 &&
            /device is not available/i.test((err as Error).message || "")
          ) {
            deviceId = safeUUID();
            try {
              sessionStorage.setItem("hc_tab_device_id", deviceId);
            } catch {}
            res = await apiFetch("/api/auth/login-totp", {
              method: "POST",
              body: JSON.stringify({
                username,
                device_id: deviceId,
                device_name: "Web Browser",
                code,
                captcha_grant: captchaGrant,
              }),
            });
          } else {
            throw err;
          }
        }
        const bundle = decryptLegacyLoginBundle(res.enc_key_bundle, res.sync_key as string | undefined);
        persistSession({
          token: res.session_token,
          userId: res.user_id,
          username: res.username,
          role: res.role,
          deviceId: res.device_id,
          kekB64: String(res.sync_key || ""),
          bundleVersion: Number(res.bundle_version || 1),
          bundle,
        });
        if (res.totp_reset_required) {
          try {
            const setupRes = await apiFetch("/api/users/me/totp/setup", { method: "POST" }, res.session_token);
            setTotpResetPrompt({ secret: setupRes.totp_secret, uri: setupRes.otpauth_uri, code: "" });
          } catch {}
        }
      } catch (e) {
        rethrowCaptchaRequired(e);
        setAuthError((e as Error).message);
      }
    },
    [apiFetch, getTabDeviceId, persistSession],
  );

  const handleSavePqcSeed = useCallback(
    async (seed64: Uint8Array) => {
      const sess = sessionRef.current;
      if (!sess) throw new Error("Нет активной сессии для сохранения PQC-ключа.");
      const nextBundle: UserKeyBundle = {
        ...sess.bundle,
        mlkem_seed: b64uEncode(seed64),
      };
      const updated: SessionData = { ...sess, bundle: nextBundle };
      if (sess.kekB64) {
        const encB = encryptBundle(nextBundle, b64uDecode(sess.kekB64));
        await apiFetch(
          "/api/users/me/bundle",
          {
            method: "PUT",
            body: JSON.stringify({ enc_key_bundle: encB, bundle_version: sess.bundleVersion || 1 }),
          },
          sess.token,
        );
      }
      persistSession(updated);
    },
    [apiFetch, persistSession],
  );

  const handlePasskeyLogin = useCallback(
    async (username: string) => {
      setAuthError(null);
      if (typeof window === "undefined" || !window.PublicKeyCredential || !navigator.credentials) {
        const msg = "WebAuthn / Passkeys не поддерживаются этим браузером.";
        setAuthError(msg);
        throw new Error(msg);
      }
      try {
        const cleanUser = username.trim();
        if (!cleanUser) throw new Error("Введите имя пользователя для входа по Passkey.");
        const begin = await apiFetch(
          "/api/auth/passkeys/login/begin",
          { method: "POST", body: JSON.stringify({ username: cleanUser }) },
          "",
        );
        const allowCredentials = Array.isArray(begin.allowCredentials)
          ? (begin.allowCredentials as Array<{ id: string; type?: string }>).map((c) => ({
              type: "public-key" as const,
              id: b64uDecode(c.id) as unknown as BufferSource,
            }))
          : undefined;
        const assertion = (await navigator.credentials.get({
          publicKey: {
            challenge: b64uDecode(String(begin.challenge || "")) as unknown as BufferSource,
            rpId: typeof begin.rpId === "string" ? begin.rpId : undefined,
            allowCredentials,
            userVerification: "required",
            timeout: Number(begin.timeout || 120000),
          },
        })) as PublicKeyCredential | null;
        if (!assertion) throw new Error("Вход через Passkey отменён.");
        const resp = assertion.response as AuthenticatorAssertionResponse;
        const deviceId = getTabDeviceId();
        const res = await apiFetch(
          "/api/auth/passkeys/login/finish",
          {
            method: "POST",
            body: JSON.stringify({
              challenge: begin.challenge,
              cred_id: assertion.id,
              device_id: deviceId,
              device_name: "Web Browser (Passkey)",
              client_data_json: b64uEncode(new Uint8Array(resp.clientDataJSON)),
              authenticator_data: b64uEncode(new Uint8Array(resp.authenticatorData)),
              signature: b64uEncode(new Uint8Array(resp.signature)),
            }),
          },
          "",
        );
        const bundle = decryptLegacyLoginBundle(res.enc_key_bundle, res.sync_key as string | undefined);
        persistSession({
          token: res.session_token,
          userId: res.user_id,
          username: res.username,
          role: res.role,
          deviceId: res.device_id,
          kekB64: String(res.sync_key || ""),
          bundleVersion: Number(res.bundle_version || 1),
          bundle,
        });
      } catch (e) {
        const msg = (e as Error).message || "Не удалось войти по Passkey.";
        setAuthError(msg);
        throw e;
      }
    },
    [apiFetch, getTabDeviceId, persistSession],
  );

  return {
    session,
    sessionRef,
    authError,
    setAuthError,
    pendingTotp,
    setPendingTotp,
    totpResetPrompt,
    setTotpResetPrompt,
    adminResetTempCode,
    setAdminResetTempCode,
    bcRef,
    persistSession,
    currentRoomKey,
    currentRoomKeyRef,
    apiFetch,
    syncRoomKeys,
    waitForCaptcha,
    handleStartSetup,
    handleStartRegister,
    handleVerifyTotp,
    handleLogin,
    handlePasskeyLogin,
    handleSavePqcSeed,
  };
}

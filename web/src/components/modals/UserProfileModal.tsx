"use client";

import React from "react";
import { Phone, Video, X } from "lucide-react";
import type { Member } from "@/lib/chat-types";

export interface UserProfileModalProps {
  user: Member;
  selfUserId: string;
  selfRole: string;
  token: string;
  callIdle: boolean;
  adminResetTempCode: { username: string; code: string } | null;
  onAdminResetTempCode: (next: { username: string; code: string }) => void;
  onMentionUser: (username: string) => void;
  onStartCall: (userId: string, video: boolean) => void;
  onClose: () => void;
}

export function UserProfileModal({
  user,
  selfUserId,
  selfRole,
  token,
  callIdle,
  adminResetTempCode,
  onAdminResetTempCode,
  onMentionUser,
  onStartCall,
  onClose,
}: UserProfileModalProps) {
  return (
    <div
      data-testid="user-profile-modal"
      onClick={onClose}
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/75 p-4"
    >
      <div
        onClick={(e) => e.stopPropagation()}
        className="w-full max-w-sm overflow-hidden rounded-2xl border border-zinc-700 bg-[#2b2d31] shadow-2xl"
      >
        <div style={{ backgroundColor: user.avatar_color || "#5865F2" }} className="relative h-20">
          <button
            onClick={onClose}
            className="absolute right-3 top-3 rounded-full bg-black/40 p-1 text-white hover:bg-black/60"
          >
            <X className="h-4 w-4" />
          </button>
        </div>
        <div className="px-5 pb-5">
          <div className="-mt-10 mb-3 flex items-end justify-between">
            <div
              style={{ backgroundColor: user.avatar_color || "#5865F2" }}
              className="relative flex h-20 w-20 items-center justify-center overflow-hidden rounded-full border-4 border-[#2b2d31] text-2xl font-bold text-white"
            >
              {user.avatar_url ? (
                <img src={user.avatar_url} alt="" className="h-full w-full object-cover" />
              ) : (
                (user.display_name || user.username)[0]?.toUpperCase()
              )}
              <span
                className={`absolute bottom-1 right-1 h-4 w-4 rounded-full border-2 border-[#2b2d31] ${
                  user.online ? "bg-emerald-500" : "bg-zinc-500"
                }`}
              />
            </div>
            <span className="rounded-full bg-[#1e1f22] px-2.5 py-0.5 text-[11px] font-semibold text-zinc-300">
              {user.is_bot ? "Чат-бот" : user.role === "admin" ? "Администратор" : "Участник"}
            </span>
          </div>
          <div className="text-lg font-bold text-white">{user.display_name || user.username}</div>
          <div className="text-xs text-zinc-400">@{user.username}</div>
          {user.status_text && (
            <div className="mt-2">
              <span
                style={{ backgroundColor: user.status_color || "#5865F2" }}
                className="inline-block rounded-full px-2.5 py-0.5 text-xs font-semibold text-white"
              >
                {user.status_text}
              </span>
            </div>
          )}
          <div className="mt-3 rounded-xl bg-[#1e1f22] p-3 text-xs text-zinc-300">
            <div className="mb-1 text-[10px] font-bold uppercase text-zinc-500">О себе</div>
            <div className="whitespace-pre-wrap">{user.bio || "Пользователь HyperCord"}</div>
          </div>
          {user.user_id !== selfUserId && (
            <div className="mt-4 flex items-center gap-2">
              <button
                onClick={() => {
                  const username = user.username;
                  onClose();
                  onMentionUser(username);
                }}
                className="flex-1 rounded-lg bg-zinc-700 px-3 py-2 text-xs font-semibold text-white hover:bg-zinc-600"
              >
                @{user.username}
              </button>
              {!user.is_bot && user.online && callIdle && (
                <>
                  <button
                    onClick={() => {
                      const uid = user.user_id;
                      onClose();
                      onStartCall(uid, false);
                    }}
                    className="flex items-center gap-1 rounded-lg bg-emerald-600 px-3 py-2 text-xs font-semibold text-white hover:bg-emerald-500"
                  >
                    <Phone className="h-3.5 w-3.5" /> Звонок
                  </button>
                  <button
                    onClick={() => {
                      const uid = user.user_id;
                      onClose();
                      onStartCall(uid, true);
                    }}
                    className="flex items-center gap-1 rounded-lg bg-indigo-600 px-3 py-2 text-xs font-semibold text-white hover:bg-indigo-500"
                  >
                    <Video className="h-3.5 w-3.5" /> Видео
                  </button>
                </>
              )}
            </div>
          )}
          {selfRole === "admin" && !user.is_bot && user.user_id !== selfUserId && (
            <div className="mt-3 border-t border-zinc-700/70 pt-3">
              <button
                data-testid="admin-reset-totp-btn"
                onClick={async () => {
                  try {
                    const res = await fetch(`/api/admin/users/${user.user_id}/reset-totp`, {
                      method: "POST",
                      headers: { Authorization: `Bearer ${token}` },
                    });
                    const data = await res.json();
                    if (res.ok && data.temp_code) {
                      onAdminResetTempCode({ username: user.username, code: data.temp_code });
                    }
                  } catch {}
                }}
                className="w-full rounded-lg border border-amber-500/40 bg-amber-500/10 px-3 py-2 text-xs font-semibold text-amber-300 hover:bg-amber-500/20"
              >
                Сбросить TOTP (выдать временный 6-значный код)
              </button>
              {adminResetTempCode && adminResetTempCode.username === user.username && (
                <div
                  data-testid="admin-temp-totp-code"
                  className="mt-2 rounded-lg bg-[#1e1f22] p-2.5 text-center text-xs text-zinc-200"
                >
                  Временный код для @{adminResetTempCode.username}:{" "}
                  <span className="font-mono text-base font-bold tracking-widest text-amber-300">
                    {adminResetTempCode.code}
                  </span>
                </div>
              )}
            </div>
          )}
        </div>
      </div>
    </div>
  );
}

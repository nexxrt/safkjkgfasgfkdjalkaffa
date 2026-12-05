"use client";

import React from "react";
import { Hash, Trash2, X } from "lucide-react";
import type { Member } from "@/lib/chat-types";
import type { Channel } from "@/lib/app-types";

export interface ChannelSettingsModalProps {
  channel: Channel;
  channelName: string;
  allowedUsers: string[];
  members: Member[];
  onNameChange: (name: string) => void;
  onToggleAllowedUser: (userId: string, currentlyChecked: boolean) => void;
  onDelete: () => Promise<void>;
  onSave: () => Promise<void>;
  onClose: () => void;
}

export function ChannelSettingsModal({
  channel,
  channelName,
  allowedUsers,
  members,
  onNameChange,
  onToggleAllowedUser,
  onDelete,
  onSave,
  onClose,
}: ChannelSettingsModalProps) {
  return (
    <div
      data-testid="channel-settings-modal"
      onClick={onClose}
      className="animate-backdrop-in fixed inset-0 z-50 flex items-center justify-center bg-black/75 p-4"
    >
      <div
        onClick={(e) => e.stopPropagation()}
        className="animate-modal-in w-full max-w-md rounded-2xl border border-zinc-700 bg-[#2b2d31] p-5 shadow-2xl"
      >
        <div className="mb-4 flex items-center justify-between">
          <h3 className="flex items-center gap-2 text-base font-bold text-white">
            <Hash className="h-4 w-4 text-zinc-400" />
            Настройки канала
          </h3>
          <button onClick={onClose} className="rounded p-1 text-zinc-400 hover:bg-zinc-700 hover:text-white">
            <X className="h-4 w-4" />
          </button>
        </div>
        <div className="space-y-4">
          <div>
            <label className="mb-1 block text-xs font-semibold uppercase text-zinc-400">Название канала</label>
            <input
              data-testid="channel-name-input"
              value={channelName}
              onChange={(e) => onNameChange(e.target.value)}
              className="w-full rounded-lg border border-zinc-700 bg-[#1e1f22] px-3 py-2 text-sm text-white outline-none focus:border-indigo-500"
            />
          </div>
          <div>
            <label className="mb-1 block text-xs font-semibold uppercase text-zinc-400">
              Доступ к каналу (пусто = открыт всем, иначе только выбранные и админы)
            </label>
            <div className="max-h-48 space-y-1 overflow-y-auto rounded-lg border border-zinc-700 bg-[#1e1f22] p-2">
              {members.map((m) => {
                const checked = allowedUsers.includes(m.user_id);
                return (
                  <label
                    key={m.user_id}
                    className="flex cursor-pointer items-center gap-2 rounded px-2 py-1 text-xs text-zinc-200 hover:bg-zinc-800"
                  >
                    <input
                      type="checkbox"
                      checked={checked}
                      onChange={() => onToggleAllowedUser(m.user_id, checked)}
                      className="accent-indigo-500"
                    />
                    <span>{m.display_name || m.username}</span>
                    <span className="text-zinc-500">@{m.username}</span>
                  </label>
                );
              })}
            </div>
          </div>
          <div className="flex items-center justify-between gap-2 pt-2">
            {channel.channel_id !== "general" ? (
              <button
                type="button"
                onClick={() => void onDelete()}
                className="flex items-center gap-1 rounded-lg bg-rose-600/20 px-3 py-2 text-xs font-semibold text-rose-400 hover:bg-rose-600/30"
              >
                <Trash2 className="h-3.5 w-3.5" />
                Удалить
              </button>
            ) : (
              <span />
            )}
            <div className="flex items-center gap-2">
              <button
                onClick={onClose}
                className="rounded-lg px-3 py-2 text-xs font-semibold text-zinc-300 hover:bg-zinc-700"
              >
                Отмена
              </button>
              <button
                data-testid="channel-settings-save"
                onClick={() => void onSave()}
                className="rounded-lg bg-indigo-600 px-4 py-2 text-xs font-semibold text-white hover:bg-indigo-500"
              >
                Сохранить
              </button>
            </div>
          </div>
        </div>
      </div>
    </div>
  );
}

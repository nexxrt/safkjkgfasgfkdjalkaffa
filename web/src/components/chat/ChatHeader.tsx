"use client";

import React, { memo } from "react";
import { AtSign, Bell, BellOff, ChevronDown, ChevronUp, FolderOpen, Hash, Menu, Music, PhoneCall, Pin, Search, ShieldCheck, X } from "lucide-react";
import type { ChannelNotifyMode } from "@/lib/channel-notifications";

export interface ChatHeaderProps {
  channelName: string;
  channelNotifyMode?: ChannelNotifyMode;
  showMediaPlayer: boolean;
  showFilesDrawer: boolean;
  showEncryptedSearch?: boolean;
  pinnedCount: number;
  searchQuery: string;
  searchMatchCount: number;
  searchMatchIdx: number;
  onOpenMobileMenu: () => void;
  onCycleChannelNotify?: () => void;
  onToggleMediaPlayer: () => void;
  onToggleFilesDrawer: () => void;
  onToggleEncryptedSearch?: () => void;
  onJoinSfuCall?: () => void;
  callActive?: boolean;
  onOpenPinnedModal: () => void;
  onSearchChange: (val: string) => void;
  onSearchPrev: () => void;
  onSearchNext: () => void;
  onSearchClear: () => void;
}

export const ChatHeader = memo(function ChatHeader({
  channelName,
  channelNotifyMode = "all",
  showMediaPlayer,
  showFilesDrawer,
  showEncryptedSearch = false,
  pinnedCount,
  searchQuery,
  searchMatchCount,
  searchMatchIdx,
  onOpenMobileMenu,
  onCycleChannelNotify,
  onToggleMediaPlayer,
  onToggleFilesDrawer,
  onToggleEncryptedSearch,
  onJoinSfuCall,
  callActive = false,
  onOpenPinnedModal,
  onSearchChange,
  onSearchPrev,
  onSearchNext,
  onSearchClear,
}: ChatHeaderProps) {
  const notifyTitle =
    channelNotifyMode === "muted"
      ? "Уведомления канала: выключены (нажмите, чтобы сменить)"
      : channelNotifyMode === "mentions"
        ? "Уведомления канала: только @упоминания"
        : "Уведомления канала: все сообщения";
  return (
    <header className="sticky top-0 z-30 flex h-12 shrink-0 items-center justify-between gap-2 border-b border-zinc-800 bg-[#313338]/95 px-3 backdrop-blur-sm md:px-4">
      <div className="flex min-w-0 items-center gap-2 font-semibold">
        <button
          data-testid="mobile-menu-btn"
          onClick={onOpenMobileMenu}
          className="rounded p-1.5 text-zinc-300 hover:bg-zinc-700 md:hidden"
          title="Меню"
        >
          <Menu className="h-5 w-5" />
        </button>
        <Hash className="h-4 w-4 shrink-0 text-zinc-400" />
        <span className="truncate">{channelName}</span>
        {onCycleChannelNotify && (
          <button
            type="button"
            data-testid="channel-notify-btn"
            onClick={onCycleChannelNotify}
            title={notifyTitle}
            className={`rounded p-1 text-xs transition ${
              channelNotifyMode === "muted"
                ? "text-rose-400 hover:bg-zinc-700"
                : channelNotifyMode === "mentions"
                  ? "text-amber-400 hover:bg-zinc-700"
                  : "text-zinc-400 hover:bg-zinc-700 hover:text-white"
            }`}
          >
            {channelNotifyMode === "muted" ? (
              <BellOff className="h-3.5 w-3.5" />
            ) : channelNotifyMode === "mentions" ? (
              <AtSign className="h-3.5 w-3.5" />
            ) : (
              <Bell className="h-3.5 w-3.5" />
            )}
          </button>
        )}
      </div>
      <div className="relative flex shrink-0 items-center gap-2">
        {onJoinSfuCall && !callActive && (
          <button
            type="button"
            data-testid="join-sfu-room-btn"
            onClick={onJoinSfuCall}
            title="Групповой голосовой звонок (Go-SFU, до 10 участников)"
            className="flex items-center gap-1 rounded px-2 py-1 text-xs font-medium text-emerald-300 transition hover:bg-emerald-600/20 hover:text-emerald-200"
          >
            <PhoneCall className="h-3.5 w-3.5" />
            <span className="hidden lg:inline">Голос SFU</span>
          </button>
        )}
        {onToggleEncryptedSearch && (
          <button
            type="button"
            data-testid="encrypted-search-btn"
            onClick={onToggleEncryptedSearch}
            title="Зашифрованный поиск по всей истории (IndexedDB)"
            className={`flex items-center gap-1 rounded px-2 py-1 text-xs font-medium transition ${
              showEncryptedSearch ? "bg-emerald-600 text-white" : "text-zinc-300 hover:bg-zinc-700 hover:text-white"
            }`}
          >
            <ShieldCheck className="h-3.5 w-3.5" />
            <span className="hidden lg:inline">История</span>
          </button>
        )}
        <button
          data-testid="media-player-btn"
          onClick={onToggleMediaPlayer}
          title="Общий плеер (YouTube / mp3)"
          className={`flex items-center gap-1 rounded px-2 py-1 text-xs font-medium transition ${
            showMediaPlayer ? "bg-indigo-600 text-white" : "text-zinc-300 hover:bg-zinc-700 hover:text-white"
          }`}
        >
          <Music className="h-3.5 w-3.5" />
          <span className="hidden sm:inline">Плеер</span>
        </button>
        <button
          data-testid="files-drawer-btn"
          onClick={onToggleFilesDrawer}
          title="Файлы"
          className={`flex items-center gap-1 rounded px-2 py-1 text-xs font-medium transition ${
            showFilesDrawer ? "bg-indigo-600 text-white" : "text-zinc-300 hover:bg-zinc-700 hover:text-white"
          }`}
        >
          <FolderOpen className="h-3.5 w-3.5" />
          <span className="hidden sm:inline">Файлы</span>
        </button>
        <button
          onClick={onOpenPinnedModal}
          title="Закреплённые сообщения"
          className="relative rounded p-1.5 text-zinc-400 hover:bg-zinc-700 hover:text-white"
        >
          <Pin className="h-4 w-4" />
          {pinnedCount > 0 && (
            <span className="absolute -right-1 -top-1 rounded-full bg-indigo-600 px-1 text-[10px] text-white">
              {pinnedCount}
            </span>
          )}
        </button>
        <div className="relative flex items-center gap-1">
          <div className="relative">
            <Search className="absolute left-2.5 top-2 h-3.5 w-3.5 text-zinc-400" />
            <input
              value={searchQuery}
              onChange={(e) => onSearchChange(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === "Enter" && searchMatchCount > 0) {
                  e.preventDefault();
                  onSearchPrev();
                }
              }}
              placeholder="Поиск..."
              className="w-28 rounded-md border border-zinc-700 bg-[#1e1f22] py-1 pl-8 pr-2 text-xs text-zinc-100 outline-none focus:border-indigo-500 sm:w-44"
            />
          </div>
          {searchQuery.trim() && (
            <div className="flex items-center gap-0.5 rounded-md border border-zinc-700 bg-[#1e1f22] px-1.5 py-0.5 text-[11px] text-zinc-300">
              <span>{searchMatchCount > 0 ? `${searchMatchIdx + 1}/${searchMatchCount}` : "0/0"}</span>
              {searchMatchCount > 0 && (
                <>
                  <button
                    onClick={onSearchPrev}
                    title="Предыдущее совпадение"
                    className="rounded p-0.5 hover:bg-zinc-700"
                  >
                    <ChevronUp className="h-3 w-3" />
                  </button>
                  <button
                    onClick={onSearchNext}
                    title="Следующее совпадение"
                    className="rounded p-0.5 hover:bg-zinc-700"
                  >
                    <ChevronDown className="h-3 w-3" />
                  </button>
                </>
              )}
              <button
                onClick={onSearchClear}
                title="Сбросить поиск"
                className="rounded p-0.5 text-zinc-400 hover:bg-zinc-700 hover:text-white"
              >
                <X className="h-3 w-3" />
              </button>
            </div>
          )}
        </div>
      </div>
    </header>
  );
});

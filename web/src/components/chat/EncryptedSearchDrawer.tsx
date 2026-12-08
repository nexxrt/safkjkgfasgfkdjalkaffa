"use client";

import React, { useEffect, useState } from "react";
import { Calendar, FileText, Hash, Image as ImageIcon, Link2, Search, ShieldCheck, User, X } from "lucide-react";
import { b64uDecode } from "@/lib/crypto";
import { searchEncryptedIndex, type IndexedChatEntry, type SearchFilterOptions } from "@/lib/encrypted-search-index";
import type { Channel } from "@/lib/app-types";
import type { Member } from "@/lib/chat-types";

export interface EncryptedSearchDrawerProps {
  isOpen: boolean;
  kekB64: string;
  channels: Channel[];
  members: Member[];
  activeChannelId: string;
  onJumpToMessage: (messageId: string, channelId?: string) => void;
  onClose: () => void;
}

export function EncryptedSearchDrawer({
  isOpen,
  kekB64,
  channels,
  members,
  activeChannelId,
  onJumpToMessage,
  onClose,
}: EncryptedSearchDrawerProps) {
  const [query, setQuery] = useState("");
  const [channelId, setChannelId] = useState<string>("all");
  const [authorUserId, setAuthorUserId] = useState<string>("");
  const [attachmentType, setAttachmentType] = useState<SearchFilterOptions["attachmentType"]>("all");
  const [fromDate, setFromDate] = useState("");
  const [toDate, setToDate] = useState("");
  const [results, setResults] = useState<IndexedChatEntry[]>([]);
  const [loading, setLoading] = useState(false);

  useEffect(() => {
    if (!isOpen || !kekB64) return;
    let alive = true;
    const timer = setTimeout(async () => {
      setLoading(true);
      try {
        const fromUnix = fromDate ? Math.floor(new Date(`${fromDate}T00:00:00`).getTime() / 1000) : undefined;
        const toUnix = toDate ? Math.floor(new Date(`${toDate}T23:59:59`).getTime() / 1000) : undefined;
        const found = await searchEncryptedIndex(b64uDecode(kekB64), {
          query,
          channelId: channelId === "current" ? activeChannelId : channelId,
          authorUserId: authorUserId || undefined,
          fromUnix,
          toUnix,
          attachmentType,
        });
        if (alive) setResults(found.slice(0, 120));
      } catch {
        if (alive) setResults([]);
      } finally {
        if (alive) setLoading(false);
      }
    }, 120);
    return () => {
      alive = false;
      clearTimeout(timer);
    };
  }, [isOpen, kekB64, query, channelId, activeChannelId, authorUserId, attachmentType, fromDate, toDate]);

  if (!isOpen) return null;

  const memberMap = Object.fromEntries(members.map((m) => [m.user_id, m]));
  const channelMap = Object.fromEntries(channels.map((c) => [c.channel_id, c]));

  return (
    <div
      data-testid="encrypted-search-drawer"
      className="animate-drawer-right fixed bottom-0 right-0 top-12 z-40 flex w-80 flex-col border-l border-zinc-800 bg-[#2b2d31] p-4 shadow-2xl sm:w-[420px]"
    >
      <div className="mb-3 flex items-center justify-between">
        <div className="flex items-center gap-2">
          <ShieldCheck className="h-4 w-4 text-emerald-400" />
          <span className="text-xs font-bold uppercase text-zinc-200">Зашифрованный поиск по истории</span>
        </div>
        <button onClick={onClose} className="rounded p-1 text-zinc-400 hover:bg-zinc-700 hover:text-white">
          <X className="h-4 w-4" />
        </button>
      </div>

      <p className="mb-2.5 text-[11px] text-zinc-400">
        Индекс хранится локально в IndexedDB в зашифрованном виде (XChaCha20-Poly1305 от вашего KEK) — сервер ничего не видит.
      </p>

      <div className="relative mb-2">
        <Search className="absolute left-2.5 top-2.5 h-3.5 w-3.5 text-zinc-400" />
        <input
          data-testid="encrypted-search-input"
          autoFocus
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          placeholder="Текст сообщения или имя файла..."
          className="w-full rounded-lg border border-zinc-700 bg-[#1e1f22] py-2 pl-8 pr-3 text-xs text-white outline-none focus:border-indigo-500"
        />
      </div>

      <div className="mb-2 grid grid-cols-2 gap-1.5 text-[11px]">
        <div className="flex items-center gap-1 rounded-lg border border-zinc-700 bg-[#1e1f22] px-2 py-1">
          <Hash className="h-3 w-3 shrink-0 text-zinc-400" />
          <select
            value={channelId}
            onChange={(e) => setChannelId(e.target.value)}
            className="w-full bg-transparent text-zinc-200 outline-none"
          >
            <option value="all" className="bg-[#1e1f22]">Все каналы</option>
            <option value="current" className="bg-[#1e1f22]">Текущий канал</option>
            {channels.map((c) => (
              <option key={c.channel_id} value={c.channel_id} className="bg-[#1e1f22]">
                #{c.name}
              </option>
            ))}
          </select>
        </div>

        <div className="flex items-center gap-1 rounded-lg border border-zinc-700 bg-[#1e1f22] px-2 py-1">
          <User className="h-3 w-3 shrink-0 text-zinc-400" />
          <select
            value={authorUserId}
            onChange={(e) => setAuthorUserId(e.target.value)}
            className="w-full bg-transparent text-zinc-200 outline-none"
          >
            <option value="" className="bg-[#1e1f22]">Все авторы</option>
            {members.map((m) => (
              <option key={m.user_id} value={m.user_id} className="bg-[#1e1f22]">
                {m.display_name || m.username}
              </option>
            ))}
          </select>
        </div>
      </div>

      <div className="mb-2 grid grid-cols-2 gap-1.5 text-[11px]">
        <label className="flex items-center gap-1 rounded-lg border border-zinc-700 bg-[#1e1f22] px-2 py-1 text-zinc-400">
          <Calendar className="h-3 w-3 shrink-0" />
          <input
            type="date"
            value={fromDate}
            onChange={(e) => setFromDate(e.target.value)}
            title="От даты"
            className="w-full bg-transparent text-zinc-200 outline-none"
          />
        </label>
        <label className="flex items-center gap-1 rounded-lg border border-zinc-700 bg-[#1e1f22] px-2 py-1 text-zinc-400">
          <Calendar className="h-3 w-3 shrink-0" />
          <input
            type="date"
            value={toDate}
            onChange={(e) => setToDate(e.target.value)}
            title="До даты"
            className="w-full bg-transparent text-zinc-200 outline-none"
          />
        </label>
      </div>

      <div className="mb-3 flex flex-wrap gap-1">
        {(
          [
            { id: "all", label: "Всё", icon: null },
            { id: "files", label: "Файлы", icon: FileText },
            { id: "images", label: "Фото", icon: ImageIcon },
            { id: "links", label: "Ссылки", icon: Link2 },
          ] as const
        ).map((item) => {
          const Icon = item.icon;
          return (
            <button
              key={item.id}
              type="button"
              onClick={() => setAttachmentType(item.id)}
              className={`flex items-center gap-1 rounded-md px-2 py-1 text-[11px] font-medium ${
                attachmentType === item.id
                  ? "bg-indigo-600 text-white"
                  : "bg-[#1e1f22] text-zinc-400 hover:text-white"
              }`}
            >
              {Icon && <Icon className="h-3 w-3" />}
              {item.label}
            </button>
          );
        })}
      </div>

      <div className="mb-1.5 text-[11px] text-zinc-400">
        {loading ? "Поиск в зашифрованном индексе..." : `Найдено: ${results.length}`}
      </div>

      <div className="flex-1 space-y-1.5 overflow-y-auto pr-0.5">
        {results.length === 0 ? (
          <div className="py-8 text-center text-xs text-zinc-500">
            Совпадений не найдено. Откройте нужные каналы, чтобы проиндексировать историю.
          </div>
        ) : (
          results.map((entry) => {
            const author = memberMap[entry.sender_user_id];
            const ch = channelMap[entry.channel_id];
            return (
              <button
                key={entry.message_id}
                type="button"
                onClick={() => {
                  onJumpToMessage(entry.message_id, entry.channel_id);
                  onClose();
                }}
                className="w-full rounded-lg border border-zinc-700/70 bg-[#1e1f22] p-2.5 text-left transition hover:border-indigo-500"
              >
                <div className="mb-1 flex items-center justify-between gap-2 text-[10px] text-zinc-400">
                  <span className="font-semibold text-indigo-300">
                    {author?.display_name || author?.username || entry.sender_user_id}
                    {ch ? ` • #${ch.name}` : ""}
                  </span>
                  <span>
                    {new Date(entry.created_at * 1000).toLocaleString("ru-RU", {
                      day: "2-digit",
                      month: "2-digit",
                      hour: "2-digit",
                      minute: "2-digit",
                    })}
                  </span>
                </div>
                <div className="line-clamp-2 text-xs text-zinc-200">{entry.text}</div>
                {entry.file_name && (
                  <div className="mt-1 truncate text-[10px] text-emerald-400">📎 {entry.file_name}</div>
                )}
              </button>
            );
          })
        )}
      </div>
    </div>
  );
}

"use client";

import React, { memo } from "react";
import { FolderOpen, LayoutGrid, List, X } from "lucide-react";
import type { ChatMessage } from "@/lib/chat-types";
import type { FileTransferProgress } from "@/lib/file-transfer-v3";
import { formatBytes, isImageName } from "@/lib/app-types";
import { FileGridThumb, FileTransferBar } from "@/components/chat/MediaAttachments";

export interface FilesPanelProps {
  messages: ChatMessage[];
  fileTransfers?: Record<string, FileTransferProgress>;
  filesViewMode: "list" | "grid";
  filesSearch: string;
  filesFilter: "all" | "image" | "doc" | "media";
  allFilesDeleted: boolean;
  deletedBlobIds: Set<string>;
  onChangeViewMode: (mode: "list" | "grid") => void;
  onChangeSearch: (q: string) => void;
  onChangeFilter: (flt: "all" | "image" | "doc" | "media") => void;
  onJumpToMessage: (messageId: string, channelId?: string) => void;
  onFetchDecryptedFile: (msg: ChatMessage, maxBytes?: number, trackProgress?: boolean) => Promise<Uint8Array | null>;
  onSaveFileAs: (msg: ChatMessage) => void;
  onClose: () => void;
}

export const FilesPanel = memo(function FilesPanel({
  messages,
  fileTransfers,
  filesViewMode,
  filesSearch,
  filesFilter,
  allFilesDeleted,
  deletedBlobIds,
  onChangeViewMode,
  onChangeSearch,
  onChangeFilter,
  onJumpToMessage,
  onFetchDecryptedFile,
  onSaveFileAs,
  onClose,
}: FilesPanelProps) {
  const fileMsgs = messages.filter((m) => {
    if (!m.file_blob_id) return false;
    const name = (m.file_name || "").toLowerCase();
    if (filesSearch && !name.includes(filesSearch.toLowerCase())) return false;
    if (filesFilter === "image") return isImageName(m.file_name);
    if (filesFilter === "media") return /\.(mp3|wav|ogg|mp4|webm|mov)$/i.test(name);
    if (filesFilter === "doc") return !isImageName(m.file_name) && !/\.(mp3|wav|ogg|mp4|webm|mov)$/i.test(name);
    return true;
  });

  return (
    <div
      data-testid="files-drawer"
      className="animate-drawer-right fixed bottom-0 right-0 top-12 z-40 flex w-80 flex-col border-l border-zinc-800 bg-[#2b2d31] p-4 shadow-2xl sm:w-96"
    >
      <div className="mb-3 flex items-center justify-between">
        <span className="text-xs font-bold uppercase text-zinc-300">Файлы в чате</span>
        <div className="flex items-center gap-1">
          <button
            data-testid="files-view-list"
            onClick={() => onChangeViewMode("list")}
            title="Список"
            className={`rounded p-1 ${filesViewMode === "list" ? "bg-indigo-600 text-white" : "bg-[#1e1f22] text-zinc-400 hover:text-white"}`}
          >
            <List className="h-3.5 w-3.5" />
          </button>
          <button
            data-testid="files-view-grid"
            onClick={() => onChangeViewMode("grid")}
            title="Плитка"
            className={`rounded p-1 ${filesViewMode === "grid" ? "bg-indigo-600 text-white" : "bg-[#1e1f22] text-zinc-400 hover:text-white"}`}
          >
            <LayoutGrid className="h-3.5 w-3.5" />
          </button>
          <button onClick={onClose} className="ml-1 rounded p-1 text-zinc-400 hover:bg-zinc-700 hover:text-white">
            <X className="h-4 w-4" />
          </button>
        </div>
      </div>
      <input
        data-testid="files-search-input"
        value={filesSearch}
        onChange={(e) => onChangeSearch(e.target.value)}
        placeholder="Поиск по файлам..."
        className="mb-2 w-full rounded-md border border-zinc-700 bg-[#1e1f22] px-2.5 py-1.5 text-xs text-white outline-none focus:border-indigo-500"
      />
      <div className="mb-3 flex flex-wrap items-center gap-1.5">
        {(["all", "image", "doc", "media"] as const).map((flt) => (
          <button
            key={flt}
            onClick={() => onChangeFilter(flt)}
            className={`rounded-md px-2 py-0.5 text-[11px] font-medium ${
              filesFilter === flt ? "bg-indigo-600 text-white" : "bg-[#1e1f22] text-zinc-400 hover:text-white"
            }`}
          >
            {flt === "all" ? "Все" : flt === "image" ? "Картинки" : flt === "doc" ? "Документы" : "Аудио/Видео"}
          </button>
        ))}
      </div>
      <div className={`flex-1 overflow-y-auto ${filesViewMode === "grid" ? "grid grid-cols-2 content-start gap-2" : "space-y-1.5"}`}>
        {fileMsgs.length === 0 ? (
          <div className="col-span-2 py-6 text-center text-xs text-zinc-500">Файлы не найдены</div>
        ) : (
          fileMsgs.map((fm) => {
            const isDel = allFilesDeleted || deletedBlobIds.has(fm.file_blob_id!);
            const transfer = fileTransfers?.[fm.message_id];
            if (filesViewMode === "grid") {
              return (
                <div key={fm.message_id} data-testid="files-grid-item" className="flex flex-col justify-between rounded-lg border border-zinc-700/70 bg-[#1e1f22] p-2 text-xs">
                  <div className="mb-1.5 flex h-20 items-center justify-center overflow-hidden rounded bg-zinc-900">
                    {isImageName(fm.file_name) && !isDel ? (
                      <FileGridThumb msg={fm} loader={() => onFetchDecryptedFile(fm, undefined, true)} />
                    ) : (
                      <FolderOpen className="h-6 w-6 text-zinc-500" />
                    )}
                  </div>
                  <div className="min-w-0">
                    <div className="truncate font-medium text-zinc-200" title={fm.file_name}>{fm.file_name}</div>
                    <div className="text-[10px] text-zinc-500">{formatBytes(fm.file_size)}</div>
                    {isDel && <div className="text-[10px] text-rose-400">Файл удалён</div>}
                    <FileTransferBar transfer={transfer} />
                  </div>
                  <div className="mt-1.5 flex items-center gap-1">
                    <button onClick={() => onJumpToMessage(fm.message_id, fm.channel_id)} className="flex-1 rounded bg-zinc-700 px-1.5 py-0.5 text-[10px] text-zinc-200 hover:bg-zinc-600">
                      Чат
                    </button>
                    {!isDel && (
                      <button onClick={() => onSaveFileAs(fm)} className="flex-1 rounded bg-indigo-600 px-1.5 py-0.5 text-[10px] text-white hover:bg-indigo-500">
                        {transfer && transfer.phase !== "done" && transfer.phase !== "error" ? `${transfer.percent}%` : "Скачать"}
                      </button>
                    )}
                  </div>
                </div>
              );
            }
            return (
              <div key={fm.message_id} data-testid="files-list-item" className="rounded-lg border border-zinc-700/70 bg-[#1e1f22] px-3 py-2 text-xs">
                <div className="flex items-center justify-between gap-2">
                  <div className="min-w-0 flex-1">
                    <div className="truncate font-medium text-zinc-200" title={fm.file_name}>{fm.file_name}</div>
                    <div className="text-[10px] text-zinc-500">
                      {formatBytes(fm.file_size)}
                      {isDel && <span className="ml-2 text-rose-400">(Файл удалён)</span>}
                    </div>
                  </div>
                  <div className="flex shrink-0 items-center gap-1">
                    <button onClick={() => onJumpToMessage(fm.message_id, fm.channel_id)} className="rounded bg-zinc-700 px-2 py-0.5 text-[11px] text-zinc-200 hover:bg-zinc-600">
                      К сообщению
                    </button>
                    {!isDel && (
                      <button onClick={() => onSaveFileAs(fm)} className="rounded bg-indigo-600 px-2 py-0.5 text-[11px] text-white hover:bg-indigo-500">
                        {transfer && transfer.phase !== "done" && transfer.phase !== "error" ? `${transfer.percent}%` : "Скачать"}
                      </button>
                    )}
                  </div>
                </div>
                <FileTransferBar transfer={transfer} />
              </div>
            );
          })
        )}
      </div>
    </div>
  );
});

"use client";

import React, { useEffect, useMemo, useRef, useState } from "react";
import type { ChatMessage, Member } from "@/lib/chat-types";
import type { Channel } from "@/lib/app-types";
import { formatBytes, isImageName } from "@/lib/app-types";
import type { FileTransferProgress } from "@/lib/file-transfer-v3";
import { FileTransferBar } from "@/components/chat/MediaAttachments";
import { memberDisplayName } from "./TemplateAvatar";
import { StudioDialog } from "./TemplateDialogs";
import { TIcon } from "./TemplateIcons";

export type FileCategoryFilter = "all" | "image" | "document" | "archive";
export type FileSortMode = "recent" | "name" | "size";

const ARCHIVE_RE = /\.(zip|tar|gz|tgz|rar|7z|bz2|xz)$/i;
const TEXT_PREVIEW_RE = /\.(txt|md|markdown|json|yaml|yml|toml|ini|log|csv|ts|tsx|js|jsx|go|py|rs|sh|css|html|xml)$/i;

export function classifyFileCategory(fileName?: string): "image" | "document" | "archive" {
  if (isImageName(fileName)) return "image";
  if (fileName && ARCHIVE_RE.test(fileName)) return "archive";
  return "document";
}

export interface TemplateFilesDialogProps {
  open: boolean;
  onClose: () => void;
  messages: ChatMessage[];
  channels: Channel[];
  members: Member[];
  selfUserId?: string;
  activeChannelId: string;
  initialChannelFilter?: string | null;
  initialSelectedMessageId?: string | null;
  fileTransfers?: Record<string, FileTransferProgress>;
  allFilesDeleted?: boolean;
  deletedBlobIds?: Set<string>;
  onFetchDecryptedFile?: (msg: ChatMessage, maxBytes?: number, trackProgress?: boolean) => Promise<Uint8Array | null>;
  onLoadAllFiles?: (channelFilter?: string | null) => Promise<ChatMessage[]>;
  onSaveFileAs: (msg: ChatMessage) => Promise<void> | void;
  onJumpToMessage: (msg: ChatMessage) => void;
  onUploadFile: (file: File, caption?: string) => Promise<unknown>;
  onOpenMediaViewer?: (media: { url: string; name: string }) => void;
}

export function TemplateFilesDialog({
  open,
  onClose,
  messages,
  channels,
  members,
  selfUserId,
  activeChannelId,
  initialChannelFilter,
  initialSelectedMessageId,
  fileTransfers,
  allFilesDeleted = false,
  deletedBlobIds,
  onFetchDecryptedFile,
  onLoadAllFiles,
  onSaveFileAs,
  onJumpToMessage,
  onUploadFile,
  onOpenMediaViewer,
}: TemplateFilesDialogProps) {
  const [search, setSearch] = useState("");
  const [category, setCategory] = useState<FileCategoryFilter>("all");
  const [sortBy, setSortBy] = useState<FileSortMode>("recent");
  const [channelFilter, setChannelFilter] = useState<string | null>(null);
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [uploading, setUploading] = useState(false);
  const [crossChannelFiles, setCrossChannelFiles] = useState<ChatMessage[]>([]);
  const [loadingFiles, setLoadingFiles] = useState(false);

  // Decrypted preview state for selected file
  const [previewState, setPreviewState] = useState<{
    messageId: string;
    status: "idle" | "loading" | "image" | "text" | "binary" | "deleted" | "error";
    imageUrl?: string;
    textSnippet?: string;
    errorText?: string;
  }>({ messageId: "", status: "idle" });

  const previewUrlRef = useRef<string | null>(null);
  const filePickerRef = useRef<HTMLInputElement | null>(null);
  const searchInputRef = useRef<HTMLInputElement | null>(null);

  useEffect(() => {
    if (!open) return;
    setSearch("");
    setCategory("all");
    setSortBy("recent");
    setChannelFilter(initialChannelFilter ?? null);
    setSelectedId(initialSelectedMessageId ?? null);
    setTimeout(() => searchInputRef.current?.focus({ preventScroll: true }), 25);
    if (!onLoadAllFiles) return;
    let alive = true;
    setLoadingFiles(true);
    void onLoadAllFiles(null)
      .then((list) => {
        if (alive) setCrossChannelFiles(list);
      })
      .finally(() => {
        if (alive) setLoadingFiles(false);
      });
    return () => {
      alive = false;
    };
  }, [open, initialChannelFilter, initialSelectedMessageId, onLoadAllFiles]);

  useEffect(() => {
    return () => {
      if (previewUrlRef.current) {
        URL.revokeObjectURL(previewUrlRef.current);
        previewUrlRef.current = null;
      }
    };
  }, []);

  const channelLabel = (channelId: string): string => {
    const ch = channels.find((c) => c.channel_id === channelId);
    if (!ch) return channelId === activeChannelId ? "Текущий чат" : channelId;
    if (ch.kind === "dm") {
      const candidateIds: string[] = [];
      if (Array.isArray(ch.allowed_users)) candidateIds.push(...ch.allowed_users);
      if (ch.dm_peer_key) candidateIds.push(...ch.dm_peer_key.split(":").filter(Boolean));
      const peerId = selfUserId
        ? candidateIds.find((uid) => uid && uid !== selfUserId)
        : undefined;
      const peer = peerId ? members.find((m) => m.user_id === peerId) : undefined;
      if (peer) {
        return `ЛС · ${memberDisplayName(peer, peer.username || ch.name)}`;
      }
      if (ch.name && ch.name.toLowerCase() !== "dm") {
        return `ЛС · ${ch.name}`;
      }
      const fallbackPeerId = candidateIds.find(Boolean);
      const fallbackPeer = fallbackPeerId ? members.find((m) => m.user_id === fallbackPeerId) : undefined;
      if (fallbackPeer) {
        return `ЛС · ${memberDisplayName(fallbackPeer, fallbackPeer.username || ch.name)}`;
      }
      return "ЛС · Личный чат";
    }
    return `# ${ch.name}`;
  };

  const allAvailableFileMessages = useMemo(() => {
    const byId = new Map<string, ChatMessage>();
    for (const m of crossChannelFiles) {
      if (m.file_blob_id && m.file_name) byId.set(m.message_id, m);
    }
    for (const m of messages) {
      if (m.file_blob_id && m.file_name) byId.set(m.message_id, m);
    }
    return Array.from(byId.values());
  }, [crossChannelFiles, messages]);

  const fileMessages = useMemo(() => {
    const q = search.trim().toLocaleLowerCase("ru");
    const list = allAvailableFileMessages.filter((m) => {
      if (!m.file_blob_id || !m.file_name) return false;
      if (channelFilter && m.channel_id !== channelFilter) return false;
      if (category !== "all" && classifyFileCategory(m.file_name) !== category) return false;
      if (q) {
        const author = memberDisplayName(members.find((u) => u.user_id === m.sender_user_id), "");
        const room = channelLabel(m.channel_id);
        const hay = `${m.file_name} ${author} ${room}`.toLocaleLowerCase("ru");
        if (!hay.includes(q)) return false;
      }
      return true;
    });
    const sorted = [...list];
    if (sortBy === "name") {
      sorted.sort((a, b) => (a.file_name || "").localeCompare(b.file_name || "", "ru"));
    } else if (sortBy === "size") {
      sorted.sort((a, b) => (b.file_size || 0) - (a.file_size || 0));
    } else {
      sorted.sort((a, b) => b.created_at - a.created_at);
    }
    return sorted;
  }, [allAvailableFileMessages, channelFilter, category, search, sortBy, members, channels, activeChannelId]);

  const selectedFile = useMemo(() => {
    if (fileMessages.length === 0) return null;
    if (selectedId) {
      const hit = fileMessages.find((m) => m.message_id === selectedId);
      if (hit) return hit;
    }
    return fileMessages[0];
  }, [fileMessages, selectedId]);

  // Decrypt & render preview when selected file changes
  useEffect(() => {
    if (!open || !selectedFile) {
      setPreviewState({ messageId: "", status: "idle" });
      return;
    }
    const isDel = allFilesDeleted || Boolean(selectedFile.file_blob_id && deletedBlobIds?.has(selectedFile.file_blob_id));
    if (isDel) {
      setPreviewState({ messageId: selectedFile.message_id, status: "deleted" });
      return;
    }
    const name = selectedFile.file_name || "";
    const isImg = isImageName(name);
    const isText = TEXT_PREVIEW_RE.test(name);
    if ((!isImg && !isText) || !onFetchDecryptedFile) {
      setPreviewState({ messageId: selectedFile.message_id, status: "binary" });
      return;
    }

    let cancelled = false;
    setPreviewState({ messageId: selectedFile.message_id, status: "loading" });

    void (async () => {
      try {
        const bytes = await onFetchDecryptedFile(selectedFile, isText ? 64 * 1024 : 15 * 1024 * 1024, false);
        if (cancelled) return;
        if (!bytes) {
          setPreviewState({
            messageId: selectedFile.message_id,
            status: "error",
            errorText: "Не удалось расшифровать файл для предпросмотра.",
          });
          return;
        }
        if (isImg) {
          if (previewUrlRef.current) URL.revokeObjectURL(previewUrlRef.current);
          const url = URL.createObjectURL(new Blob([new Uint8Array(bytes)]));
          previewUrlRef.current = url;
          setPreviewState({ messageId: selectedFile.message_id, status: "image", imageUrl: url });
        } else {
          const slice = bytes.slice(0, 16 * 1024);
          const snippet = new TextDecoder("utf-8", { fatal: false }).decode(slice);
          setPreviewState({
            messageId: selectedFile.message_id,
            status: "text",
            textSnippet: bytes.length > 16 * 1024 ? `${snippet}\n…` : snippet,
          });
        }
      } catch (err) {
        if (!cancelled) {
          setPreviewState({
            messageId: selectedFile.message_id,
            status: "error",
            errorText: err instanceof Error ? err.message : "Ошибка предпросмотра",
          });
        }
      }
    })();

    return () => {
      cancelled = true;
    };
  }, [open, selectedFile, allFilesDeleted, deletedBlobIds, onFetchDecryptedFile]);

  const selectedAuthor = selectedFile
    ? memberDisplayName(members.find((u) => u.user_id === selectedFile.sender_user_id), "Участник")
    : "";
  const selectedIsDeleted = selectedFile
    ? allFilesDeleted || Boolean(selectedFile.file_blob_id && deletedBlobIds?.has(selectedFile.file_blob_id))
    : false;
  const selectedTransfer = selectedFile ? fileTransfers?.[selectedFile.message_id] : undefined;

  return (
    <StudioDialog id="files-dialog" open={open} onClose={onClose} labelledBy="files-title">
      <section className="modal" data-testid="files-drawer">
        <header className="modal-head">
          <div className="modal-heading">
            <span className="item-icon">
              <TIcon id="folder" />
            </span>
            <div>
              <h3 id="files-title">Менеджер файлов</h3>
              <p>
                {channelFilter
                  ? `Фильтр: ${channelLabel(channelFilter)} · зашифрованные вложения E2EE`
                  : loadingFiles
                    ? "Загрузка зашифрованных вложений из всех каналов и ЛС…"
                    : "Все зашифрованные вложения по доступным каналам и ЛС (E2EE)."}
              </p>
            </div>
          </div>
          <button type="button" className="x" aria-label="Закрыть менеджер файлов" onClick={onClose}>
            <TIcon id="studio-x" />
          </button>
        </header>

        <div className="modal-body">
          <label className="pattern">
            <TIcon id="search" />
            <input
              ref={searchInputRef}
              id="file-search"
              data-testid="files-search-input"
              type="search"
              aria-label="Поиск по файлам"
              placeholder="Название, канал или автор…"
              value={search}
              onChange={(e) => setSearch(e.target.value)}
            />
          </label>

          <div className="filter-row" aria-label="Фильтр">
            {(
              [
                ["all", "Все"],
                ["image", "Изображения"],
                ["document", "Документы"],
                ["archive", "Архивы"],
              ] as const
            ).map(([k, label]) => (
              <button
                key={k}
                type="button"
                className="filter-pill"
                data-kind={k}
                aria-pressed={category === k}
                onClick={() => setCategory(k)}
              >
                {label}
              </button>
            ))}
            <select
              id="file-channel-filter"
              data-testid="file-channel-filter"
              className="file-channel-select"
              aria-label="Фильтр по каналу или личным сообщениям"
              value={channelFilter || ""}
              onChange={(e) => setChannelFilter(e.target.value || null)}
            >
              <option value="">Все каналы и ЛС</option>
              {channels
                .filter((c) => c.kind !== "voice")
                .map((c) => (
                  <option key={c.channel_id} value={c.channel_id}>
                    {channelLabel(c.channel_id)}
                  </option>
                ))}
            </select>
            {channelFilter && (
              <button
                type="button"
                className="filter-pill"
                aria-pressed={true}
                onClick={() => setChannelFilter(null)}
                title="Сбросить фильтр канала"
              >
                {channelLabel(channelFilter)} ×
              </button>
            )}
          </div>

          <div className="files-split">
            <section aria-label="Загруженные файлы">
              <div className="items dense-rows" id="file-list">
                {fileMessages.length === 0 ? (
                  <p className="empty">Вложений по текущему фильтру не найдено.</p>
                ) : (
                  fileMessages.map((fm) => {
                    const isSelected = selectedFile?.message_id === fm.message_id;
                    const isDel = allFilesDeleted || Boolean(fm.file_blob_id && deletedBlobIds?.has(fm.file_blob_id));
                    const author = memberDisplayName(
                      members.find((u) => u.user_id === fm.sender_user_id),
                      "Участник",
                    );
                    const dateStr = new Date(fm.created_at * 1000).toLocaleDateString("ru-RU", {
                      day: "2-digit",
                      month: "short",
                    });
                    const kind = classifyFileCategory(fm.file_name);
                    return (
                      <button
                        key={fm.message_id}
                        type="button"
                        data-testid="files-list-item"
                        className="item file-row"
                        aria-pressed={isSelected}
                        onClick={() => setSelectedId(fm.message_id)}
                      >
                        <span className="item-icon">
                          <TIcon id={kind === "image" ? "studio-photo" : kind === "archive" ? "folder" : "file"} />
                        </span>
                        <span className="item-text">
                          <strong>{fm.file_name}</strong>
                          <small>
                            {author} · {dateStr}
                            {isDel ? " · удалён" : ""}
                          </small>
                        </span>
                        <span className="metadata">{formatBytes(fm.file_size)}</span>
                      </button>
                    );
                  })
                )}
              </div>
            </section>

            <aside className="sample-file-detail" aria-label="Предпросмотр файла" id="file-detail">
              <p className="group-caption">ПРЕДПРОСМОТР</p>
              {!selectedFile ? (
                <div className="file-preview-box">
                  <p className="empty" style={{ margin: "auto" }}>
                    Выберите файл слева или загрузите новое вложение.
                  </p>
                </div>
              ) : (
                <div className="file-doc">
                  <h4>{selectedFile.file_name}</h4>
                  <div className="file-preview-box">
                    {previewState.status === "deleted" && (
                      <p className="empty" style={{ color: "#f3a8aa", margin: "auto" }}>
                        Файл удалён с сервера и недоступен для скачивания.
                      </p>
                    )}
                    {previewState.status === "loading" && (
                      <p className="empty" style={{ margin: "auto" }}>
                        Расшифровка предпросмотра E2EE…
                      </p>
                    )}
                    {previewState.status === "image" && previewState.imageUrl && (
                      <img
                        src={previewState.imageUrl}
                        alt={selectedFile.file_name || "Изображение"}
                        className="file-preview-img"
                        draggable={false}
                        onClick={() =>
                          onOpenMediaViewer?.({
                            url: previewState.imageUrl!,
                            name: selectedFile.file_name || "Изображение",
                          })
                        }
                      />
                    )}
                    {previewState.status === "text" && (
                      <pre className="file-preview-text">{previewState.textSnippet}</pre>
                    )}
                    {previewState.status === "binary" && (
                      <div className="file-thumb">
                        <TIcon id={classifyFileCategory(selectedFile.file_name) === "archive" ? "folder" : "file"} />
                        <strong>{selectedFile.file_name}</strong>
                        <small style={{ color: "var(--sub)", fontSize: "11px" }}>
                          Предпросмотр недоступен для этого типа файла
                        </small>
                      </div>
                    )}
                    {previewState.status === "error" && (
                      <p className="empty" style={{ color: "#f3a8aa", margin: "auto" }}>
                        {previewState.errorText || "Ошибка загрузки предпросмотра"}
                      </p>
                    )}
                  </div>

                  {selectedTransfer && selectedTransfer.phase !== "done" && (
                    <FileTransferBar transfer={selectedTransfer} />
                  )}

                  <p className="file-meta">
                    {formatBytes(selectedFile.file_size)} · {selectedAuthor} ·{" "}
                    {new Date(selectedFile.created_at * 1000).toLocaleString("ru-RU", {
                      day: "2-digit",
                      month: "short",
                      hour: "2-digit",
                      minute: "2-digit",
                    })}
                  </p>

                  <div className="file-preview-actions">
                    <button
                      type="button"
                      className="secondary"
                      onClick={() => {
                        onClose();
                        onJumpToMessage(selectedFile);
                      }}
                    >
                      К сообщению
                    </button>
                    {!selectedIsDeleted && (
                      <button
                        type="button"
                        className="primary"
                        onClick={() => void onSaveFileAs(selectedFile)}
                      >
                        {selectedTransfer &&
                        selectedTransfer.phase !== "done" &&
                        selectedTransfer.phase !== "error"
                          ? `Скачивание ${selectedTransfer.percent}%`
                          : "Скачать"}
                      </button>
                    )}
                  </div>
                </div>
              )}
            </aside>
          </div>

          <input
            ref={filePickerRef}
            id="file-picker"
            type="file"
            multiple
            hidden
            onChange={async (e) => {
              const picked = e.target.files ? Array.from(e.target.files) : [];
              e.target.value = "";
              if (picked.length === 0) return;
              setUploading(true);
              try {
                for (const f of picked) {
                  await onUploadFile(f);
                }
              } finally {
                setUploading(false);
              }
            }}
          />
        </div>

        <footer className="modal-foot">
          <p id="file-count" role="status">
            Файлов: {fileMessages.length}
          </p>
          <div className="actions">
            <select
              className="control-select"
              id="file-sort"
              aria-label="Сортировка файлов"
              value={sortBy}
              onChange={(e) => setSortBy(e.target.value as FileSortMode)}
            >
              <option value="recent">По дате</option>
              <option value="name">По имени</option>
              <option value="size">По размеру</option>
            </select>
            <button
              type="button"
              className="secondary"
              id="file-add"
              disabled={uploading}
              onClick={() => filePickerRef.current?.click()}
            >
              {uploading ? "Шифрование…" : "Добавить файл"}
            </button>
            <button type="button" className="secondary modal-close-mobile" onClick={onClose}>
              Закрыть
            </button>
            <button
              type="button"
              className="primary"
              id="file-download"
              disabled={!selectedFile || selectedIsDeleted}
              onClick={() => {
                if (selectedFile && !selectedIsDeleted) void onSaveFileAs(selectedFile);
              }}
            >
              Скачать файл
            </button>
          </div>
        </footer>
      </section>
    </StudioDialog>
  );
}

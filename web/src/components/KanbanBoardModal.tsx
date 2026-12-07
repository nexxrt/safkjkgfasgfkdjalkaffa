"use client";

import React, { useCallback, useEffect, useMemo, useState } from "react";
import {
  ArrowLeft,
  ArrowRight,
  Calendar,
  CheckSquare,
  Download,
  KanbanSquare,
  MessageSquare,
  Paperclip,
  Plus,
  Search,
  Send,
  Tag,
  Trash2,
  X,
} from "lucide-react";
import {
  b64uDecode,
  b64uEncode,
  decryptAeadBytes,
  deriveSubkey,
  encryptAeadBytes,
  randomBytes,
  safeUUID,
} from "@/lib/crypto";
import {
  FILE_V2_PLAIN_CHUNK_BYTES,
  decryptFileV2ToBytes,
  fileV2ChunkCount,
  fileV2EncryptedSize,
  uploadFileV2Chunks,
} from "@/lib/file-transfer-v2";
import { formatBytes } from "@/lib/app-types";

const kanbanEnc = new TextEncoder();

export function sealKanbanFileKey(
  roomKey: Uint8Array,
  fileKey: Uint8Array,
  blobId: string,
  fileId: string,
  epoch: number,
): string {
  const wrapKey = deriveSubkey(roomKey, "hc_kan01", 1);
  const aad = kanbanEnc.encode(`hypercord-kanban-att|${blobId}|${fileId}|${epoch}`);
  const packet = encryptAeadBytes(wrapKey, fileKey, aad);
  wrapKey.fill(0);
  return b64uEncode(packet);
}

export function unsealKanbanFileKey(
  roomKey: Uint8Array,
  sealedFileKeyB64: string,
  blobId: string,
  fileId: string,
  epoch: number,
): Uint8Array {
  const wrapKey = deriveSubkey(roomKey, "hc_kan01", 1);
  try {
    const aad = kanbanEnc.encode(`hypercord-kanban-att|${blobId}|${fileId}|${epoch}`);
    return decryptAeadBytes(wrapKey, b64uDecode(sealedFileKeyB64), aad);
  } finally {
    wrapKey.fill(0);
  }
}

export interface KanbanChecklistItem {
  id: string;
  text: string;
  done: boolean;
}

export interface KanbanAttachmentRef {
  blob_id: string;
  file_name: string;
  file_size: number;
  file_id?: string;
  file_encryption_version?: number;
  file_chunk_count?: number;
  file_chunk_size?: number;
  sealed_file_key?: string;
  key_epoch?: number;
}

export interface KanbanComment {
  comment_id: string;
  task_id: string;
  author_user_id: string;
  body: string;
  created_at: number;
}

export interface KanbanTask {
  task_id: string;
  title: string;
  description: string;
  column_id: "todo" | "in_progress" | "review" | "done";
  priority: "low" | "medium" | "high";
  assignee_id: string;
  position: number;
  created_by: string;
  created_at: number;
  updated_at: number;
  due_at?: number | null;
  tags?: string[];
  checklist?: KanbanChecklistItem[];
  attachments?: KanbanAttachmentRef[];
}

interface KanbanMember {
  user_id: string;
  username: string;
  display_name?: string;
  avatar_color?: string;
  avatar_url?: string;
}

const COLUMNS: { id: KanbanTask["column_id"]; label: string; accent: string }[] = [
  { id: "todo", label: "К выполнению", accent: "border-zinc-500" },
  { id: "in_progress", label: "В работе", accent: "border-indigo-500" },
  { id: "review", label: "На проверке", accent: "border-amber-500" },
  { id: "done", label: "Готово", accent: "border-emerald-500" },
];

const PRIORITY_STYLE: Record<KanbanTask["priority"], { label: string; cls: string }> = {
  low: { label: "Низкий", cls: "bg-zinc-700 text-zinc-300" },
  medium: { label: "Средний", cls: "bg-amber-500/20 text-amber-300" },
  high: { label: "Высокий", cls: "bg-rose-500/20 text-rose-300" },
};

function toDateInputValue(unix?: number | null): string {
  if (!unix || unix <= 0) return "";
  const d = new Date(unix * 1000);
  const y = d.getFullYear();
  const m = String(d.getMonth() + 1).padStart(2, "0");
  const day = String(d.getDate()).padStart(2, "0");
  return `${y}-${m}-${day}`;
}

export function KanbanBoardModal({
  isOpen,
  token,
  selfUserId,
  selfRole,
  currentRoomKey,
  roomKeysByEpoch,
  members,
  syncNonce,
  focusTaskId,
  initialDraft,
  onClearFocus,
  onClose,
}: {
  isOpen: boolean;
  token: string;
  selfUserId?: string;
  selfRole?: string;
  currentRoomKey?: { epoch: number; key: Uint8Array } | null;
  roomKeysByEpoch?: Record<string, string>;
  members: KanbanMember[];
  syncNonce: number;
  focusTaskId?: string | null;
  initialDraft?: { title?: string; description?: string } | null;
  onClearFocus?: () => void;
  onClose: () => void;
}) {
  const [tasks, setTasks] = useState<KanbanTask[]>([]);
  const [search, setSearch] = useState("");
  const [filterAssignee, setFilterAssignee] = useState("");
  const [filterTag, setFilterTag] = useState("");
  const [dragTaskId, setDragTaskId] = useState<string | null>(null);
  const [editing, setEditing] = useState<(Partial<KanbanTask> & { isNew?: boolean; clear_due_at?: boolean }) | null>(null);
  const [newTagInput, setNewTagInput] = useState("");
  const [newCheckInput, setNewCheckInput] = useState("");
  const [comments, setComments] = useState<KanbanComment[]>([]);
  const [newComment, setNewComment] = useState("");
  const [uploadingAtt, setUploadingAtt] = useState(false);

  const loadTasks = useCallback(async () => {
    if (!token) return;
    try {
      const res = await fetch("/api/kanban", { headers: { Authorization: `Bearer ${token}` } });
      if (res.ok) {
        const d = await res.json();
        setTasks(Array.isArray(d.tasks) ? d.tasks : []);
      }
    } catch {}
  }, [token]);

  const loadComments = useCallback(
    async (taskId: string) => {
      if (!token || !taskId) {
        setComments([]);
        return;
      }
      try {
        const res = await fetch(`/api/kanban/${encodeURIComponent(taskId)}/comments`, {
          headers: { Authorization: `Bearer ${token}` },
        });
        if (res.ok) {
          const d = await res.json();
          setComments(Array.isArray(d.comments) ? d.comments : []);
        }
      } catch {
        setComments([]);
      }
    },
    [token],
  );

  useEffect(() => {
    if (isOpen) void loadTasks();
  }, [isOpen, syncNonce, loadTasks]);

  useEffect(() => {
    if (!isOpen) return;
    if (initialDraft && (initialDraft.title || initialDraft.description)) {
      setEditing({
        isNew: true,
        title: initialDraft.title || "",
        description: initialDraft.description || "",
        column_id: "todo",
        priority: "medium",
        assignee_id: "",
        tags: [],
        checklist: [],
        attachments: [],
      });
      onClearFocus?.();
    }
  }, [isOpen, initialDraft, onClearFocus]);

  useEffect(() => {
    if (!isOpen || !focusTaskId || tasks.length === 0) return;
    const match = tasks.find((t) => t.task_id === focusTaskId || t.task_id.startsWith(focusTaskId));
    if (match) {
      setEditing(match);
      onClearFocus?.();
    }
  }, [isOpen, focusTaskId, tasks, onClearFocus]);

  useEffect(() => {
    if (editing && !editing.isNew && editing.task_id) {
      void loadComments(editing.task_id);
    } else {
      setComments([]);
    }
  }, [editing?.task_id, editing?.isNew, syncNonce, loadComments]);

  const allTags = useMemo(() => {
    const s = new Set<string>();
    for (const t of tasks) {
      for (const tg of t.tags || []) s.add(tg);
    }
    return Array.from(s).sort();
  }, [tasks]);

  const overdueCount = useMemo(() => {
    const nowSec = Math.floor(Date.now() / 1000);
    return tasks.filter((t) => t.column_id !== "done" && t.due_at && t.due_at < nowSec).length;
  }, [tasks]);

  if (!isOpen) return null;

  const memberMap = Object.fromEntries(members.map((m) => [m.user_id, m]));
  const nowSec = Math.floor(Date.now() / 1000);

  const filtered = tasks.filter((t) => {
    if (filterAssignee && t.assignee_id !== filterAssignee) return false;
    if (filterTag && !(t.tags || []).includes(filterTag)) return false;
    if (search.trim()) {
      const q = search.trim().toLowerCase();
      const tagMatch = (t.tags || []).some((tg) => tg.toLowerCase().includes(q));
      if (!t.title.toLowerCase().includes(q) && !t.description.toLowerCase().includes(q) && !tagMatch) return false;
    }
    return true;
  });

  const moveTask = async (task: KanbanTask, targetCol: KanbanTask["column_id"]) => {
    if (task.column_id === targetCol) return;
    const updated = { ...task, column_id: targetCol };
    setTasks((prev) => prev.map((t) => (t.task_id === task.task_id ? updated : t)));
    await fetch(`/api/kanban/${encodeURIComponent(task.task_id)}`, {
      method: "PATCH",
      headers: { "Content-Type": "application/json", Authorization: `Bearer ${token}` },
      body: JSON.stringify({ column_id: targetCol }),
    }).catch(() => {});
  };

  const saveEditing = async () => {
    if (!editing || !editing.title?.trim()) return;
    const payload = {
      title: editing.title.trim(),
      description: editing.description || "",
      column_id: editing.column_id || "todo",
      priority: editing.priority || "medium",
      assignee_id: editing.assignee_id || "",
      due_at: editing.due_at ?? undefined,
      clear_due_at: Boolean(editing.clear_due_at),
      tags: editing.tags || [],
      checklist: editing.checklist || [],
      attachments: editing.attachments || [],
    };
    if (editing.isNew) {
      const res = await fetch("/api/kanban", {
        method: "POST",
        headers: { "Content-Type": "application/json", Authorization: `Bearer ${token}` },
        body: JSON.stringify(payload),
      });
      if (res.ok) {
        setEditing(null);
        await loadTasks();
      }
    } else if (editing.task_id) {
      const res = await fetch(`/api/kanban/${encodeURIComponent(editing.task_id)}`, {
        method: "PATCH",
        headers: { "Content-Type": "application/json", Authorization: `Bearer ${token}` },
        body: JSON.stringify({ ...payload, position: editing.position || 0 }),
      });
      if (res.ok) {
        setEditing(null);
        await loadTasks();
      }
    }
  };

  const deleteTask = async (taskId: string) => {
    setTasks((prev) => prev.filter((t) => t.task_id !== taskId));
    await fetch(`/api/kanban/${encodeURIComponent(taskId)}`, {
      method: "DELETE",
      headers: { Authorization: `Bearer ${token}` },
    }).catch(() => {});
  };

  const handleAddComment = async () => {
    if (!editing?.task_id || !newComment.trim()) return;
    const res = await fetch(`/api/kanban/${encodeURIComponent(editing.task_id)}/comments`, {
      method: "POST",
      headers: { "Content-Type": "application/json", Authorization: `Bearer ${token}` },
      body: JSON.stringify({ body: newComment.trim() }),
    });
    if (res.ok) {
      setNewComment("");
      await loadComments(editing.task_id);
    }
  };

  const handleDeleteComment = async (commentId: string) => {
    if (!editing?.task_id) return;
    const res = await fetch(
      `/api/kanban/${encodeURIComponent(editing.task_id)}/comments/${encodeURIComponent(commentId)}`,
      {
        method: "DELETE",
        headers: { Authorization: `Bearer ${token}` },
      },
    );
    if (res.ok) {
      setComments((prev) => prev.filter((c) => c.comment_id !== commentId));
    }
  };

  const handleUploadAttachment = async (file: File) => {
    if (!token || !editing) return;
    if (!currentRoomKey?.key) {
      alert("Нет ключа комнаты для шифрования вложения задачи.");
      return;
    }
    setUploadingAtt(true);
    const fileKey = randomBytes(32);
    try {
      const fileId = safeUUID();
      const chunkCount = fileV2ChunkCount(file.size);
      const encryptedSize = fileV2EncryptedSize(file.size);
      const createRes = await fetch("/api/files", {
        method: "POST",
        headers: { "Content-Type": "application/json", Authorization: `Bearer ${token}` },
        body: JSON.stringify({ size: encryptedSize, chunk_count: chunkCount }),
      });
      if (!createRes.ok) throw new Error("Upload init failed");
      const { upload_id: uploadId } = (await createRes.json()) as { upload_id: string };
      await uploadFileV2Chunks(file, fileKey, fileId, async (chunkIndex, packet) => {
        const resp = await fetch(`/api/files/${uploadId}/chunks/${chunkIndex}`, {
          method: "PUT",
          headers: { Authorization: `Bearer ${token}`, "Content-Type": "application/octet-stream" },
          body: packet as unknown as BodyInit,
        });
        if (!resp.ok) throw new Error(`Chunk ${chunkIndex} failed`);
      });
      const completeRes = await fetch(`/api/files/${uploadId}/complete`, {
        method: "POST",
        headers: { Authorization: `Bearer ${token}` },
      });
      if (!completeRes.ok) throw new Error("Upload complete failed");
      const sealedFileKey = sealKanbanFileKey(
        currentRoomKey.key,
        fileKey,
        uploadId,
        fileId,
        currentRoomKey.epoch,
      );
      const att: KanbanAttachmentRef = {
        blob_id: uploadId,
        file_name: file.name,
        file_size: file.size,
        file_id: fileId,
        file_encryption_version: 2,
        file_chunk_count: chunkCount,
        file_chunk_size: FILE_V2_PLAIN_CHUNK_BYTES,
        sealed_file_key: sealedFileKey,
        key_epoch: currentRoomKey.epoch,
      };
      setEditing((cur) => (cur ? { ...cur, attachments: [...(cur.attachments || []), att] } : cur));
    } catch {
      alert("Не удалось зашифровать и прикрепить файл.");
    } finally {
      fileKey.fill(0);
      setUploadingAtt(false);
    }
  };

  const handleDownloadAttachment = async (att: KanbanAttachmentRef) => {
    if (!token || !att.blob_id || !att.sealed_file_key) return;
    const epoch = att.key_epoch || currentRoomKey?.epoch || 1;
    const rkB64 = roomKeysByEpoch?.[String(epoch)];
    const roomKey = rkB64 ? b64uDecode(rkB64) : currentRoomKey?.epoch === epoch ? currentRoomKey.key : null;
    if (!roomKey) {
      alert("Нет ключа комнаты для расшифровки этого вложения.");
      return;
    }
    let key: Uint8Array | null = null;
    try {
      key = unsealKanbanFileKey(roomKey, att.sealed_file_key, att.blob_id, att.file_id || "", epoch);
      const res = await fetch(`/api/files/${encodeURIComponent(att.blob_id)}`, {
        headers: { Authorization: `Bearer ${token}` },
      });
      if (!res.ok || !res.body) throw new Error("Download failed");
      const plain = await decryptFileV2ToBytes(
        res.body,
        key,
        {
          fileId: att.file_id || "",
          fileSize: att.file_size,
          chunkCount: att.file_chunk_count || fileV2ChunkCount(att.file_size),
          chunkSize: att.file_chunk_size || FILE_V2_PLAIN_CHUNK_BYTES,
        },
        128 * 1024 * 1024,
      );
      const url = URL.createObjectURL(new Blob([plain as unknown as BlobPart]));
      const a = document.createElement("a");
      a.href = url;
      a.download = att.file_name || "attachment.bin";
      a.click();
      setTimeout(() => URL.revokeObjectURL(url), 30_000);
      plain.fill(0);
    } catch {
      alert("Не удалось скачать и расшифровать вложение.");
    } finally {
      key?.fill(0);
    }
  };

  return (
    <div
      data-testid="kanban-modal"
      data-theme="graphite"
      role="dialog"
      aria-modal="true"
      aria-label="Доска задач (Kanban)"
      onClick={onClose}
      className="animate-backdrop-in fixed inset-0 z-50 flex items-center justify-center p-2 sm:p-4"
      style={{ background: "#07070875", backdropFilter: "blur(2px)" }}
    >
      <div
        onClick={(e) => e.stopPropagation()}
        className="animate-modal-in flex h-[92vh] w-full max-w-6xl flex-col overflow-hidden rounded-[14px] border border-white/10 bg-[#202021]/95 shadow-2xl"
        style={{ backdropFilter: "blur(21px) saturate(115%)" }}
      >
        {/* Header */}
        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-white/10 bg-[#18181a] px-4 py-3">
          <div className="flex items-center gap-2">
            <KanbanSquare className="h-5 w-5 text-indigo-400" />
            <h2 className="text-base font-bold text-white">Доска задач</h2>
            <span className="rounded-full bg-zinc-700 px-2 py-0.5 text-xs text-zinc-300">{tasks.length}</span>
            {overdueCount > 0 && (
              <span className="rounded-full bg-rose-500/20 px-2 py-0.5 text-[11px] font-semibold text-rose-300">
                Просрочено: {overdueCount}
              </span>
            )}
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <div className="relative">
              <Search className="absolute left-2.5 top-2 h-3.5 w-3.5 text-zinc-400" />
              <input
                value={search}
                onChange={(e) => setSearch(e.target.value)}
                placeholder="Поиск задач и тегов..."
                className="w-36 rounded-lg border border-zinc-700 bg-[#1e1f22] py-1.5 pl-8 pr-2 text-xs text-white outline-none focus:border-indigo-500 sm:w-44"
              />
            </div>
            <select
              value={filterAssignee}
              onChange={(e) => setFilterAssignee(e.target.value)}
              className="rounded-lg border border-zinc-700 bg-[#1e1f22] px-2 py-1.5 text-xs text-zinc-200 outline-none focus:border-indigo-500"
            >
              <option value="">Все исполнители</option>
              {members.map((m) => (
                <option key={m.user_id} value={m.user_id}>
                  {m.display_name || m.username}
                </option>
              ))}
            </select>
            {allTags.length > 0 && (
              <select
                value={filterTag}
                onChange={(e) => setFilterTag(e.target.value)}
                className="rounded-lg border border-zinc-700 bg-[#1e1f22] px-2 py-1.5 text-xs text-zinc-200 outline-none focus:border-indigo-500"
              >
                <option value="">Все теги</option>
                {allTags.map((tg) => (
                  <option key={tg} value={tg}>
                    #{tg}
                  </option>
                ))}
              </select>
            )}
            <button
              data-testid="kanban-add-btn"
              onClick={() =>
                setEditing({
                  isNew: true,
                  title: "",
                  description: "",
                  column_id: "todo",
                  priority: "medium",
                  assignee_id: "",
                  tags: [],
                  checklist: [],
                  attachments: [],
                })
              }
              className="flex items-center gap-1 rounded-lg bg-indigo-600 px-3 py-1.5 text-xs font-semibold text-white transition hover:bg-indigo-500 active:scale-95"
            >
              <Plus className="h-3.5 w-3.5" /> Новая задача
            </button>
            <button onClick={onClose} className="rounded-lg p-1.5 text-zinc-400 hover:bg-zinc-700 hover:text-white">
              <X className="h-4 w-4" />
            </button>
          </div>
        </div>

        {/* Columns */}
        <div className="grid flex-1 grid-cols-1 gap-3 overflow-y-auto p-4 md:grid-cols-4">
          {COLUMNS.map((col, colIdx) => {
            const colTasks = filtered.filter((t) => t.column_id === col.id);
            return (
              <div
                key={col.id}
                onDragOver={(e) => e.preventDefault()}
                onDrop={() => {
                  if (!dragTaskId) return;
                  const found = tasks.find((t) => t.task_id === dragTaskId);
                  if (found) void moveTask(found, col.id);
                  setDragTaskId(null);
                }}
                className={`flex flex-col rounded-xl border-t-2 ${col.accent} bg-[#1e1f22] p-2.5`}
              >
                <div className="mb-2.5 flex items-center justify-between px-1">
                  <span className="text-xs font-bold uppercase tracking-wide text-zinc-300">{col.label}</span>
                  <div className="flex items-center gap-1">
                    <span className="rounded-full bg-zinc-800 px-2 py-0.5 text-[11px] font-semibold text-zinc-400">
                      {colTasks.length}
                    </span>
                    <button
                      onClick={() =>
                        setEditing({
                          isNew: true,
                          title: "",
                          description: "",
                          column_id: col.id,
                          priority: "medium",
                          assignee_id: "",
                          tags: [],
                          checklist: [],
                          attachments: [],
                        })
                      }
                      title="Добавить в колонку"
                      className="rounded p-0.5 text-zinc-400 hover:bg-zinc-700 hover:text-white"
                    >
                      <Plus className="h-3.5 w-3.5" />
                    </button>
                  </div>
                </div>
                <div className="flex-1 space-y-2 overflow-y-auto">
                  {colTasks.map((t) => {
                    const assignee = t.assignee_id ? memberMap[t.assignee_id] : null;
                    const prio = PRIORITY_STYLE[t.priority] || PRIORITY_STYLE.medium;
                    const checkDone = (t.checklist || []).filter((c) => c.done).length;
                    const checkTotal = (t.checklist || []).length;
                    const isOverdue = Boolean(t.column_id !== "done" && t.due_at && t.due_at < nowSec);
                    return (
                      <div
                        key={t.task_id}
                        draggable
                        onDragStart={() => setDragTaskId(t.task_id)}
                        onClick={() => setEditing(t)}
                        className="group cursor-pointer rounded-xl border border-zinc-800 bg-[#2b2d31] p-3 shadow-sm transition hover:border-indigo-500/60"
                      >
                        <div className="flex items-start justify-between gap-2">
                          <span className="text-xs font-semibold leading-snug text-zinc-100">{t.title}</span>
                          <button
                            onClick={(e) => {
                              e.stopPropagation();
                              void deleteTask(t.task_id);
                            }}
                            title="Удалить"
                            className="rounded p-0.5 text-zinc-400 opacity-0 transition hover:bg-rose-600/20 hover:text-rose-400 group-hover:opacity-100"
                          >
                            <Trash2 className="h-3.5 w-3.5" />
                          </button>
                        </div>
                        {t.description && (
                          <p className="mt-1 line-clamp-2 text-[11px] text-zinc-400">{t.description}</p>
                        )}
                        {(t.tags || []).length > 0 && (
                          <div className="mt-1.5 flex flex-wrap gap-1">
                            {(t.tags || []).map((tg) => (
                              <span
                                key={tg}
                                className="rounded bg-indigo-500/15 px-1.5 py-0.5 text-[10px] font-medium text-indigo-300"
                              >
                                #{tg}
                              </span>
                            ))}
                          </div>
                        )}
                        {(t.due_at || checkTotal > 0 || (t.attachments || []).length > 0) && (
                          <div className="mt-1.5 flex flex-wrap items-center gap-2 text-[10px] text-zinc-400">
                            {t.due_at && (
                              <span
                                className={`inline-flex items-center gap-0.5 rounded px-1 py-0.5 ${
                                  isOverdue ? "bg-rose-500/20 font-semibold text-rose-300" : "bg-zinc-800 text-zinc-300"
                                }`}
                              >
                                <Calendar className="h-2.5 w-2.5" />
                                {new Date(t.due_at * 1000).toLocaleDateString("ru-RU")}
                              </span>
                            )}
                            {checkTotal > 0 && (
                              <span className="inline-flex items-center gap-0.5">
                                <CheckSquare className="h-2.5 w-2.5 text-emerald-400" />
                                {checkDone}/{checkTotal}
                              </span>
                            )}
                            {(t.attachments || []).length > 0 && (
                              <span className="inline-flex items-center gap-0.5">
                                <Paperclip className="h-2.5 w-2.5 text-indigo-400" />
                                {(t.attachments || []).length}
                              </span>
                            )}
                          </div>
                        )}
                        <div className="mt-2.5 flex items-center justify-between gap-1">
                          <span className={`rounded px-1.5 py-0.5 text-[10px] font-semibold ${prio.cls}`}>
                            {prio.label}
                          </span>
                          <div className="flex items-center gap-1" onClick={(e) => e.stopPropagation()}>
                            {colIdx > 0 && (
                              <button
                                onClick={() => void moveTask(t, COLUMNS[colIdx - 1].id)}
                                title={`Переместить в «${COLUMNS[colIdx - 1].label}»`}
                                className="rounded p-1 text-zinc-400 hover:bg-zinc-700 hover:text-white"
                              >
                                <ArrowLeft className="h-3 w-3" />
                              </button>
                            )}
                            {colIdx < COLUMNS.length - 1 && (
                              <button
                                onClick={() => void moveTask(t, COLUMNS[colIdx + 1].id)}
                                title={`Переместить в «${COLUMNS[colIdx + 1].label}»`}
                                className="rounded p-1 text-zinc-400 hover:bg-zinc-700 hover:text-white"
                              >
                                <ArrowRight className="h-3 w-3" />
                              </button>
                            )}
                            {assignee && (
                              <div
                                title={assignee.display_name || assignee.username}
                                style={{ backgroundColor: assignee.avatar_color || "#5865F2" }}
                                className="flex h-5 w-5 items-center justify-center overflow-hidden rounded-full text-[9px] font-bold text-white"
                              >
                                {assignee.avatar_url ? (
                                  <img src={assignee.avatar_url} alt="" className="h-full w-full object-cover" />
                                ) : (
                                  (assignee.display_name || assignee.username)[0]?.toUpperCase()
                                )}
                              </div>
                            )}
                          </div>
                        </div>
                      </div>
                    );
                  })}
                </div>
              </div>
            );
          })}
        </div>

        {/* Create / Edit Task Sub-Modal */}
        {editing && (
          <div
            onClick={() => setEditing(null)}
            className="animate-backdrop-in fixed inset-0 z-50 flex items-center justify-center bg-black/60 p-4"
          >
            <div
              onClick={(e) => e.stopPropagation()}
              className="animate-modal-in max-h-[88vh] w-full max-w-2xl space-y-3 overflow-y-auto rounded-2xl border border-zinc-700 bg-[#2b2d31] p-5 shadow-2xl"
            >
              <div className="flex items-center justify-between">
                <h3 className="text-sm font-bold text-white">
                  {editing.isNew ? "Новая задача" : `Задача #${editing.task_id?.slice(0, 8)}`}
                </h3>
                <button onClick={() => setEditing(null)} className="rounded p-1 text-zinc-400 hover:text-white">
                  <X className="h-4 w-4" />
                </button>
              </div>
              <input
                data-testid="kanban-title-input"
                autoFocus
                value={editing.title || ""}
                onChange={(e) => setEditing((cur) => ({ ...cur, title: e.target.value }))}
                placeholder="Название задачи"
                className="w-full rounded-lg border border-zinc-700 bg-[#1e1f22] px-3 py-2 text-sm text-white outline-none focus:border-indigo-500"
              />
              <textarea
                rows={3}
                value={editing.description || ""}
                onChange={(e) => setEditing((cur) => ({ ...cur, description: e.target.value }))}
                placeholder="Описание (необязательно)"
                className="w-full resize-none rounded-lg border border-zinc-700 bg-[#1e1f22] px-3 py-2 text-xs text-white outline-none focus:border-indigo-500"
              />
              <div className="grid grid-cols-2 gap-2 text-xs sm:grid-cols-4">
                <div>
                  <label className="mb-1 block text-[10px] uppercase text-zinc-400">Статус</label>
                  <select
                    value={editing.column_id || "todo"}
                    onChange={(e) =>
                      setEditing((cur) => ({ ...cur, column_id: e.target.value as KanbanTask["column_id"] }))
                    }
                    className="w-full rounded-lg border border-zinc-700 bg-[#1e1f22] px-2 py-1.5 text-zinc-200"
                  >
                    {COLUMNS.map((c) => (
                      <option key={c.id} value={c.id}>
                        {c.label}
                      </option>
                    ))}
                  </select>
                </div>
                <div>
                  <label className="mb-1 block text-[10px] uppercase text-zinc-400">Приоритет</label>
                  <select
                    value={editing.priority || "medium"}
                    onChange={(e) =>
                      setEditing((cur) => ({ ...cur, priority: e.target.value as KanbanTask["priority"] }))
                    }
                    className="w-full rounded-lg border border-zinc-700 bg-[#1e1f22] px-2 py-1.5 text-zinc-200"
                  >
                    <option value="low">Низкий</option>
                    <option value="medium">Средний</option>
                    <option value="high">Высокий</option>
                  </select>
                </div>
                <div>
                  <label className="mb-1 block text-[10px] uppercase text-zinc-400">Исполнитель</label>
                  <select
                    value={editing.assignee_id || ""}
                    onChange={(e) => setEditing((cur) => ({ ...cur, assignee_id: e.target.value }))}
                    className="w-full rounded-lg border border-zinc-700 bg-[#1e1f22] px-2 py-1.5 text-zinc-200"
                  >
                    <option value="">Не назначен</option>
                    {members.map((m) => (
                      <option key={m.user_id} value={m.user_id}>
                        {m.display_name || m.username}
                      </option>
                    ))}
                  </select>
                </div>
                <div>
                  <label className="mb-1 block text-[10px] uppercase text-zinc-400">Дедлайн</label>
                  <input
                    type="date"
                    value={toDateInputValue(editing.due_at)}
                    onChange={(e) => {
                      const val = e.target.value;
                      if (!val) {
                        setEditing((cur) => ({ ...cur, due_at: null, clear_due_at: true }));
                      } else {
                        const ts = Math.floor(new Date(`${val}T23:59:59`).getTime() / 1000);
                        setEditing((cur) => ({ ...cur, due_at: ts, clear_due_at: false }));
                      }
                    }}
                    className="w-full rounded-lg border border-zinc-700 bg-[#1e1f22] px-2 py-1.5 text-zinc-200"
                  />
                </div>
              </div>

              {/* Tags */}
              <div className="rounded-xl border border-zinc-800 bg-[#1e1f22] p-3">
                <div className="mb-1.5 flex items-center gap-1.5 text-[11px] font-semibold text-zinc-300">
                  <Tag className="h-3.5 w-3.5 text-indigo-400" /> Теги
                </div>
                <div className="mb-2 flex flex-wrap gap-1">
                  {(editing.tags || []).map((tg) => (
                    <span
                      key={tg}
                      className="inline-flex items-center gap-1 rounded bg-indigo-500/20 px-2 py-0.5 text-[11px] text-indigo-300"
                    >
                      #{tg}
                      <button
                        type="button"
                        onClick={() =>
                          setEditing((cur) => ({ ...cur, tags: (cur?.tags || []).filter((x) => x !== tg) }))
                        }
                        className="hover:text-white"
                      >
                        <X className="h-3 w-3" />
                      </button>
                    </span>
                  ))}
                </div>
                <div className="flex gap-1.5">
                  <input
                    value={newTagInput}
                    onChange={(e) => setNewTagInput(e.target.value)}
                    onKeyDown={(e) => {
                      if (e.key === "Enter" && newTagInput.trim()) {
                        e.preventDefault();
                        const clean = newTagInput.trim().replace(/^#/, "").slice(0, 32);
                        if (clean && !(editing.tags || []).includes(clean)) {
                          setEditing((cur) => ({ ...cur, tags: [...(cur?.tags || []), clean] }));
                        }
                        setNewTagInput("");
                      }
                    }}
                    placeholder="Добавить тег (Enter)..."
                    className="flex-1 rounded-md border border-zinc-700 bg-[#2b2d31] px-2 py-1 text-xs text-white outline-none"
                  />
                  <button
                    type="button"
                    onClick={() => {
                      const clean = newTagInput.trim().replace(/^#/, "").slice(0, 32);
                      if (clean && !(editing.tags || []).includes(clean)) {
                        setEditing((cur) => ({ ...cur, tags: [...(cur?.tags || []), clean] }));
                      }
                      setNewTagInput("");
                    }}
                    className="rounded-md bg-zinc-700 px-2.5 py-1 text-xs text-zinc-200 hover:bg-zinc-600"
                  >
                    +
                  </button>
                </div>
              </div>

              {/* Subtasks Checklist */}
              <div className="rounded-xl border border-zinc-800 bg-[#1e1f22] p-3">
                <div className="mb-1.5 flex items-center gap-1.5 text-[11px] font-semibold text-zinc-300">
                  <CheckSquare className="h-3.5 w-3.5 text-emerald-400" /> Чек-лист подзадач
                </div>
                <div className="mb-2 space-y-1">
                  {(editing.checklist || []).map((item) => (
                    <div key={item.id} className="flex items-center justify-between gap-2 text-xs">
                      <label className="flex cursor-pointer items-center gap-2">
                        <input
                          type="checkbox"
                          checked={item.done}
                          onChange={(e) =>
                            setEditing((cur) => ({
                              ...cur,
                              checklist: (cur?.checklist || []).map((x) =>
                                x.id === item.id ? { ...x, done: e.target.checked } : x,
                              ),
                            }))
                          }
                          className="h-3.5 w-3.5 rounded border-zinc-600 bg-zinc-800 text-indigo-500"
                        />
                        <span className={item.done ? "text-zinc-500 line-through" : "text-zinc-200"}>{item.text}</span>
                      </label>
                      <button
                        type="button"
                        onClick={() =>
                          setEditing((cur) => ({
                            ...cur,
                            checklist: (cur?.checklist || []).filter((x) => x.id !== item.id),
                          }))
                        }
                        className="text-zinc-500 hover:text-rose-400"
                      >
                        <X className="h-3 w-3" />
                      </button>
                    </div>
                  ))}
                </div>
                <div className="flex gap-1.5">
                  <input
                    value={newCheckInput}
                    onChange={(e) => setNewCheckInput(e.target.value)}
                    onKeyDown={(e) => {
                      if (e.key === "Enter" && newCheckInput.trim()) {
                        e.preventDefault();
                        setEditing((cur) => ({
                          ...cur,
                          checklist: [
                            ...(cur?.checklist || []),
                            { id: safeUUID(), text: newCheckInput.trim(), done: false },
                          ],
                        }));
                        setNewCheckInput("");
                      }
                    }}
                    placeholder="Добавить подзадачу..."
                    className="flex-1 rounded-md border border-zinc-700 bg-[#2b2d31] px-2 py-1 text-xs text-white outline-none"
                  />
                  <button
                    type="button"
                    onClick={() => {
                      if (!newCheckInput.trim()) return;
                      setEditing((cur) => ({
                        ...cur,
                        checklist: [
                          ...(cur?.checklist || []),
                          { id: safeUUID(), text: newCheckInput.trim(), done: false },
                        ],
                      }));
                      setNewCheckInput("");
                    }}
                    className="rounded-md bg-zinc-700 px-2.5 py-1 text-xs text-zinc-200 hover:bg-zinc-600"
                  >
                    +
                  </button>
                </div>
              </div>

              {/* E2EE Attachments */}
              <div className="rounded-xl border border-zinc-800 bg-[#1e1f22] p-3">
                <div className="mb-1.5 flex items-center justify-between">
                  <span className="flex items-center gap-1.5 text-[11px] font-semibold text-zinc-300">
                    <Paperclip className="h-3.5 w-3.5 text-indigo-400" /> E2EE вложения
                  </span>
                  <label className="cursor-pointer rounded bg-zinc-700 px-2 py-0.5 text-[11px] text-zinc-200 hover:bg-indigo-600">
                    {uploadingAtt ? "Шифрование..." : "Прикрепить файл"}
                    <input
                      type="file"
                      disabled={uploadingAtt}
                      className="hidden"
                      onChange={(e) => {
                        const f = e.target.files?.[0];
                        if (f) void handleUploadAttachment(f);
                        e.target.value = "";
                      }}
                    />
                  </label>
                </div>
                {(editing.attachments || []).length > 0 && (
                  <div className="space-y-1">
                    {(editing.attachments || []).map((att) => (
                      <div
                        key={att.blob_id}
                        className="flex items-center justify-between rounded bg-[#2b2d31] px-2 py-1 text-xs"
                      >
                        <span className="truncate text-zinc-200">
                          {att.file_name} ({formatBytes(att.file_size)})
                        </span>
                        <div className="flex items-center gap-1">
                          <button
                            type="button"
                            onClick={() => void handleDownloadAttachment(att)}
                            className="rounded p-1 text-indigo-300 hover:bg-zinc-700"
                            title="Скачать"
                          >
                            <Download className="h-3.5 w-3.5" />
                          </button>
                          <button
                            type="button"
                            onClick={() =>
                              setEditing((cur) => ({
                                ...cur,
                                attachments: (cur?.attachments || []).filter((x) => x.blob_id !== att.blob_id),
                              }))
                            }
                            className="rounded p-1 text-zinc-400 hover:text-rose-400"
                          >
                            <Trash2 className="h-3 w-3" />
                          </button>
                        </div>
                      </div>
                    ))}
                  </div>
                )}
              </div>

              {/* Task Comments (existing tasks only) */}
              {!editing.isNew && editing.task_id && (
                <div className="rounded-xl border border-zinc-800 bg-[#1e1f22] p-3">
                  <div className="mb-2 flex items-center gap-1.5 text-[11px] font-semibold text-zinc-300">
                    <MessageSquare className="h-3.5 w-3.5 text-indigo-400" /> Комментарии ({comments.length})
                  </div>
                  <div className="mb-2 max-h-36 space-y-1.5 overflow-y-auto">
                    {comments.map((c) => {
                      const author = memberMap[c.author_user_id];
                      return (
                        <div key={c.comment_id} className="rounded bg-[#2b2d31] px-2.5 py-1.5 text-xs">
                          <div className="flex items-center justify-between text-[10px] text-zinc-400">
                            <span className="font-semibold text-indigo-300">
                              {author?.display_name || author?.username || c.author_user_id}
                            </span>
                            {(!selfUserId || c.author_user_id === selfUserId || selfRole === "admin") && (
                              <button
                                type="button"
                                onClick={() => void handleDeleteComment(c.comment_id)}
                                className="text-zinc-500 hover:text-rose-400"
                              >
                                <Trash2 className="h-3 w-3" />
                              </button>
                            )}
                          </div>
                          <div className="mt-0.5 whitespace-pre-wrap text-zinc-200">{c.body}</div>
                        </div>
                      );
                    })}
                  </div>
                  <div className="flex gap-1.5">
                    <input
                      value={newComment}
                      onChange={(e) => setNewComment(e.target.value)}
                      onKeyDown={(e) => {
                        if (e.key === "Enter" && !e.shiftKey && newComment.trim()) {
                          e.preventDefault();
                          void handleAddComment();
                        }
                      }}
                      placeholder="Написать комментарий..."
                      className="flex-1 rounded-md border border-zinc-700 bg-[#2b2d31] px-2.5 py-1 text-xs text-white outline-none"
                    />
                    <button
                      type="button"
                      onClick={() => void handleAddComment()}
                      disabled={!newComment.trim()}
                      className="rounded-md bg-indigo-600 px-2.5 py-1 text-xs text-white hover:bg-indigo-500 disabled:opacity-40"
                    >
                      <Send className="h-3.5 w-3.5" />
                    </button>
                  </div>
                </div>
              )}

              <div className="flex justify-end gap-2 pt-2">
                <button
                  onClick={() => setEditing(null)}
                  className="rounded-lg px-3 py-1.5 text-xs text-zinc-300 hover:bg-zinc-700"
                >
                  Отмена
                </button>
                <button
                  data-testid="kanban-save-btn"
                  onClick={() => void saveEditing()}
                  className="rounded-lg bg-indigo-600 px-4 py-1.5 text-xs font-semibold text-white hover:bg-indigo-500"
                >
                  Сохранить
                </button>
              </div>
            </div>
          </div>
        )}
      </div>
    </div>
  );
}

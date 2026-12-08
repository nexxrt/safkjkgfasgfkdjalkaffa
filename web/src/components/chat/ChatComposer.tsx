"use client";

import React, { forwardRef, memo, useEffect, useImperativeHandle, useRef, useState } from "react";
import dynamic from "next/dynamic";
import { Bell, BellOff, Music, Paperclip, Plus, Send, Smile, X } from "lucide-react";
import type { ChatMessage, Member } from "../../lib/chat-types";
import type { FileTransferProgress } from "../../lib/file-transfer-v3";
import { FileTransferBar } from "./MediaAttachments";
import { SLASH_COMMANDS } from "../../lib/app-types";
import { resolveComposerSubmitPlan } from "../../lib/composer-send";
import {
  TYPING_IDLE_STOP_MS,
  shouldSendTypingHeartbeat,
} from "../../lib/typing-indicator";

const GiphyPicker = dynamic(
  () => import("../GiphyPicker").then((m) => m.GiphyPicker),
  { ssr: false },
);

export interface ChatComposerHandle {
  focus: () => void;
  setDraft: (text: string) => void;
  appendText: (text: string) => void;
  clear: () => void;
}

export interface ChatComposerProps {
  sessionUserId: string;
  token: string;
  activeChannelId: string;
  members: Member[];
  memberMap: Record<string, Member>;
  replyingTo: ChatMessage | null;
  editingMsg: ChatMessage | null;
  uploadingFile: boolean;
  uploadProgress?: FileTransferProgress | null;
  onDismissUploadProgress?: () => void;
  silentSend: boolean;
  onToggleSilentSend: () => void;
  onCancelReplyEdit: () => void;
  onSendText: (text: string) => Promise<void>;
  onUploadFile: (file: File, caption?: string) => Promise<boolean>;
  onSendTyping: (channelId: string, active: boolean) => boolean;
  onOpenSoundpad: () => void;
}

/**
 * Isolated message composer that owns draft state, input history, paste image
 * preview, slash/mention autocomplete, and typing heartbeats so typing never
 * re-renders the message list or sidebar.
 */
export const ChatComposer = memo(
  forwardRef<ChatComposerHandle, ChatComposerProps>(function ChatComposer(
    {
      sessionUserId,
      token,
      activeChannelId,
      members,
      memberMap,
      replyingTo,
      editingMsg,
      uploadingFile,
      uploadProgress,
      onDismissUploadProgress,
      silentSend,
      onToggleSilentSend,
      onCancelReplyEdit,
      onSendText,
      onUploadFile,
      onSendTyping,
      onOpenSoundpad,
    },
    ref,
  ) {
    const [input, setInput] = useState("");
    const [pastedImage, setPastedImage] = useState<{ file: File; previewUrl: string } | null>(null);
    const [showGiphy, setShowGiphy] = useState(false);
    const [showMobileExtras, setShowMobileExtras] = useState(false);

    const textareaRef = useRef<HTMLTextAreaElement | null>(null);
    const fileInputRef = useRef<HTMLInputElement | null>(null);
    const sentHistoryRef = useRef<string[]>([]);
    const historyInitializedRef = useRef(false);
    if (!historyInitializedRef.current) {
      historyInitializedRef.current = true;
      if (typeof window !== "undefined") {
        try {
          const raw = localStorage.getItem("hc_sent_history");
          if (raw) sentHistoryRef.current = JSON.parse(raw) as string[];
        } catch {}
      }
    }
    const historyIdxRef = useRef<number>(-1);
    const draftBeforeHistoryRef = useRef<string>("");
    const typingTimeoutRef = useRef<ReturnType<typeof setTimeout> | null>(null);
    const lastTypingSentAtRef = useRef<number>(0);
    const typingActiveChannelRef = useRef<string | null>(null);
    const activeChannelRef = useRef(activeChannelId);
    activeChannelRef.current = activeChannelId;
    const onSendTypingRef = useRef(onSendTyping);
    onSendTypingRef.current = onSendTyping;

    const stopTypingNow = () => {
      if (typingTimeoutRef.current) {
        clearTimeout(typingTimeoutRef.current);
        typingTimeoutRef.current = null;
      }
      if (typingActiveChannelRef.current) {
        onSendTypingRef.current(typingActiveChannelRef.current, false);
        typingActiveChannelRef.current = null;
      }
      lastTypingSentAtRef.current = 0;
    };

    useImperativeHandle(
      ref,
      () => ({
        focus: () => textareaRef.current?.focus(),
        setDraft: (text: string) => setInput(text),
        appendText: (text: string) => setInput((cur) => `${cur}${text}`),
        clear: () => {
          stopTypingNow();
          setInput("");
        },
      }),
      [],
    );

    // Reset transient composer state on account change/logout
    useEffect(() => {
      if (!sessionUserId) {
        stopTypingNow();
        setInput("");
        setPastedImage(null);
        sentHistoryRef.current = [];
        historyIdxRef.current = -1;
        draftBeforeHistoryRef.current = "";
      }
    }, [sessionUserId]);

    // Revoke pasted preview URL on change/unmount
    useEffect(() => {
      if (!pastedImage) return;
      return () => URL.revokeObjectURL(pastedImage.previewUrl);
    }, [pastedImage]);

    // Auto-expand multiline textarea
    useEffect(() => {
      const el = textareaRef.current;
      if (!el) return;
      el.style.height = "auto";
      el.style.height = `${Math.min(el.scrollHeight, 160)}px`;
    }, [input]);

    // Stop typing on channel change and restore channel draft
    useEffect(() => {
      if (typingTimeoutRef.current) {
        clearTimeout(typingTimeoutRef.current);
        typingTimeoutRef.current = null;
      }
      if (typingActiveChannelRef.current && typingActiveChannelRef.current !== activeChannelId) {
        onSendTypingRef.current(typingActiveChannelRef.current, false);
        typingActiveChannelRef.current = null;
        lastTypingSentAtRef.current = 0;
      }
      try {
        const savedDraft = localStorage.getItem(`hc_draft_${activeChannelId}`) || "";
        setInput(savedDraft);
      } catch {}
    }, [activeChannelId]);

    // Persist channel draft (never overwrite channel draft while editing an existing message)
    useEffect(() => {
      if (!activeChannelId || !sessionUserId || editingMsg) return;
      try {
        if (input) {
          localStorage.setItem(`hc_draft_${activeChannelId}`, input);
        } else {
          localStorage.removeItem(`hc_draft_${activeChannelId}`);
        }
      } catch {}
    }, [input, activeChannelId, sessionUserId, editingMsg]);

    // Global clipboard image paste
    useEffect(() => {
      if (!sessionUserId) return;
      const onPaste = (e: ClipboardEvent) => {
        const items = e.clipboardData?.items;
        if (!items) return;
        for (const item of Array.from(items)) {
          if (item.type.startsWith("image/")) {
            const file = item.getAsFile();
            if (file) {
              e.preventDefault();
              setPastedImage({ file, previewUrl: URL.createObjectURL(file) });
              break;
            }
          }
        }
      };
      window.addEventListener("paste", onPaste);
      return () => window.removeEventListener("paste", onPaste);
    }, [sessionUserId]);

    useEffect(() => () => stopTypingNow(), []);

    const recordHistory = (trimmed: string) => {
      if (!trimmed) return;
      const current = Array.isArray(sentHistoryRef.current) ? sentHistoryRef.current : [];
      sentHistoryRef.current = [...current.slice(-49), trimmed];
      historyIdxRef.current = -1;
      draftBeforeHistoryRef.current = "";
      try {
        localStorage.setItem("hc_sent_history", JSON.stringify(sentHistoryRef.current));
      } catch {}
    };

    const handleComposerSubmit = async () => {
      const plan = resolveComposerSubmitPlan(input, Boolean(pastedImage), uploadingFile);
      if (plan.kind === "none") return;
      stopTypingNow();
      if (plan.kind === "file-with-caption") {
        if (!pastedImage) return;
        const ok = await onUploadFile(pastedImage.file, plan.caption);
        if (ok) {
          if (plan.caption.trim()) recordHistory(plan.caption.trim());
          setPastedImage(null);
          setInput("");
        }
        return;
      }
      const txt = plan.text;
      recordHistory(txt.trim());
      setInput("");
      await onSendText(txt);
    };

    const slashSuggestions =
      input.startsWith("/") && !input.includes(" ")
        ? SLASH_COMMANDS.filter((c) => c.cmd.startsWith(input.toLowerCase()))
        : [];
    const mentionMatch = input.match(/(?:^|\s)@([a-zA-Z0-9_-]*)$/);
    const mentionQuery = mentionMatch ? mentionMatch[1].toLowerCase() : "";
    const mentionSuggestions = mentionMatch
      ? [
          ...("all".startsWith(mentionQuery)
            ? [{ user_id: "__all__", username: "all", display_name: "Упомянуть всех в канале" }]
            : []),
          ...members.filter((m) => m.username.toLowerCase().startsWith(mentionQuery)),
        ]
      : [];

    const historyArr = Array.isArray(sentHistoryRef.current) ? sentHistoryRef.current : [];

    return (
      <>
        {(replyingTo || editingMsg) && (
          <div
            data-testid="reply-edit-bar"
            className="flex items-center justify-between border-t border-zinc-800 bg-[#2b2d31] px-4 py-1.5 text-xs"
          >
            <span className="truncate text-zinc-300">
              {editingMsg
                ? "Редактирование сообщения"
                : `Ответ для ${memberMap[replyingTo!.sender_user_id]?.username}: ${replyingTo!.text}`}
            </span>
            <button
              data-testid="cancel-edit-btn"
              onClick={() => {
                stopTypingNow();
                onCancelReplyEdit();
                setInput("");
              }}
              className="flex items-center gap-1 rounded px-2 py-0.5 text-zinc-300 hover:bg-zinc-700 hover:text-white"
            >
              <span>Отмена (Esc)</span>
              <X className="h-3.5 w-3.5" />
            </button>
          </div>
        )}

        {pastedImage && (
          <div className="animate-menu-in flex items-center justify-between gap-3 border-t border-zinc-800 bg-[#2b2d31] px-4 py-2 text-xs">
            <div className="flex min-w-0 items-center gap-2.5">
              <img
                src={pastedImage.previewUrl}
                alt="Pasted"
                className="h-12 w-12 shrink-0 rounded-lg border border-zinc-700 bg-black object-cover"
              />
              <div className="min-w-0">
                <div className="truncate font-semibold text-zinc-200">
                  {pastedImage.file.name || "Скриншот из буфера"}
                </div>
                <div className="text-[11px] text-zinc-400">Можно добавить подпись в поле ниже и отправить</div>
              </div>
            </div>
            <div className="flex shrink-0 items-center gap-1.5">
              <button
                data-testid="pasted-image-send-btn"
                type="button"
                disabled={uploadingFile}
                onClick={() => {
                  void handleComposerSubmit();
                }}
                className="rounded-lg bg-indigo-600 px-3 py-1.5 font-semibold text-white hover:bg-indigo-500 disabled:opacity-50"
              >
                {uploadingFile ? "Отправка..." : "Отправить"}
              </button>
              <button
                type="button"
                disabled={uploadingFile}
                onClick={() => setPastedImage(null)}
                className="rounded-lg p-1.5 text-zinc-400 hover:bg-zinc-700 hover:text-white disabled:opacity-50"
                title="Убрать вложение"
              >
                <X className="h-4 w-4" />
              </button>
            </div>
          </div>
        )}

        {(uploadingFile || uploadProgress) && (
          <div
            data-testid="uploading-indicator"
            className="border-t border-zinc-800 bg-[#2b2d31] px-4 py-1.5 text-xs text-indigo-300"
          >
            {uploadProgress ? (
              <div className="flex items-center gap-2">
                <div className="min-w-0 flex-1">
                  <FileTransferBar transfer={uploadProgress} />
                </div>
                {uploadProgress.phase === "error" && onDismissUploadProgress && (
                  <button
                    type="button"
                    data-testid="dismiss-upload-error-btn"
                    onClick={onDismissUploadProgress}
                    className="rounded p-1 text-zinc-400 hover:bg-zinc-700 hover:text-white"
                    title="Скрыть ошибку"
                  >
                    <X className="h-3.5 w-3.5" />
                  </button>
                )}
              </div>
            ) : (
              <div className="flex items-center gap-2">
                <span className="h-3 w-3 animate-spin rounded-full border-2 border-indigo-400 border-t-transparent" />
                Шифрование и загрузка файла...
              </div>
            )}
          </div>
        )}

        <div className="relative border-t border-zinc-800 bg-[#313338] px-4 py-3">
          {showGiphy && (
            <GiphyPicker
              token={token}
              onSelect={async (url) => {
                setShowGiphy(false);
                await onSendText(url);
              }}
              onClose={() => setShowGiphy(false)}
            />
          )}

          {slashSuggestions.length > 0 && (
            <div className="animate-menu-in absolute bottom-16 left-4 z-40 w-80 rounded-xl border border-zinc-700 bg-[#2b2d31] p-1.5 shadow-xl">
              {slashSuggestions.map((s) => (
                <button
                  key={s.cmd}
                  onClick={() => setInput(`${s.cmd} `)}
                  className="flex w-full flex-col rounded-lg px-3 py-1.5 text-left hover:bg-indigo-600/30"
                >
                  <span className="font-mono text-xs font-bold text-indigo-300">{s.cmd}</span>
                  <span className="text-[11px] text-zinc-400">{s.desc}</span>
                </button>
              ))}
            </div>
          )}

          {mentionSuggestions.length > 0 && (
            <div
              data-testid="mention-suggestions"
              className="animate-menu-in absolute bottom-16 left-4 z-40 w-64 rounded-xl border border-zinc-700 bg-[#2b2d31] p-1.5 shadow-xl"
            >
              {mentionSuggestions.map((u) => (
                <button
                  key={u.user_id}
                  onClick={() => setInput((cur) => cur.replace(/@[a-zA-Z0-9_-]*$/, `@${u.username} `))}
                  className="flex w-full items-center gap-2 rounded-lg px-3 py-1.5 text-left text-xs hover:bg-indigo-600/30"
                >
                  <span className="font-semibold text-indigo-300">@{u.username}</span>
                  {u.display_name && <span className="truncate text-zinc-400">({u.display_name})</span>}
                </button>
              ))}
            </div>
          )}

          <div className="relative flex items-center gap-2 rounded-xl border border-zinc-700/50 bg-[#383a40] px-2.5 py-2 sm:px-3">
            <input
              ref={fileInputRef}
              type="file"
              className="hidden"
              onChange={async (e) => {
                const f = e.target.files?.[0];
                if (f) await onUploadFile(f);
                e.target.value = "";
              }}
            />
            <button
              type="button"
              data-testid="mobile-composer-plus"
              onClick={() => setShowMobileExtras((v) => !v)}
              title="Вложения и команды"
              className="flex h-9 w-9 shrink-0 items-center justify-center rounded-lg bg-zinc-700/60 text-zinc-200 transition-transform active:scale-95 sm:hidden"
            >
              <Plus className={`h-5 w-5 transition-transform ${showMobileExtras ? "rotate-45" : ""}`} />
            </button>
            {showMobileExtras && (
              <div className="animate-sheet-up absolute bottom-14 left-0 z-40 flex items-center gap-2 rounded-xl border border-zinc-700 bg-[#2b2d31] p-2 shadow-2xl sm:hidden">
                <button
                  onClick={() => {
                    setShowMobileExtras(false);
                    fileInputRef.current?.click();
                  }}
                  className="flex flex-col items-center gap-1 rounded-lg px-3 py-2 text-[11px] text-zinc-200 hover:bg-zinc-700"
                >
                  <Paperclip className="h-4 w-4 text-indigo-400" />
                  Файл
                </button>
                <button
                  onClick={() => {
                    setShowMobileExtras(false);
                    setShowGiphy((v) => !v);
                  }}
                  className="flex flex-col items-center gap-1 rounded-lg px-3 py-2 text-[11px] text-zinc-200 hover:bg-zinc-700"
                >
                  <Smile className="h-4 w-4 text-amber-400" />
                  GIF
                </button>
                <button
                  onClick={() => {
                    setShowMobileExtras(false);
                    onOpenSoundpad();
                  }}
                  className="flex flex-col items-center gap-1 rounded-lg px-3 py-2 text-[11px] text-zinc-200 hover:bg-zinc-700"
                >
                  <Music className="h-4 w-4 text-emerald-400" />
                  Звуки
                </button>
              </div>
            )}
            <button
              onClick={() => fileInputRef.current?.click()}
              title="Прикрепить файл"
              className="hidden h-8 w-8 shrink-0 items-center justify-center rounded-lg text-zinc-400 hover:bg-zinc-700/60 hover:text-white sm:flex"
            >
              <Paperclip className="h-5 w-5" />
            </button>
            <button
              onClick={() => setShowGiphy((v) => !v)}
              title="GIF (Giphy)"
              className="hidden h-8 w-8 shrink-0 items-center justify-center rounded-lg text-zinc-400 hover:bg-zinc-700/60 hover:text-white sm:flex"
            >
              <Smile className="h-5 w-5" />
            </button>
            <textarea
              ref={textareaRef}
              data-testid="message-input"
              rows={1}
              value={input}
              onChange={(e) => {
                const nextVal = e.target.value;
                setInput(nextVal);
                const ch = activeChannelRef.current;
                if (!nextVal.trim()) {
                  stopTypingNow();
                  return;
                }
                const now = Date.now();
                if (
                  shouldSendTypingHeartbeat(lastTypingSentAtRef.current, now) ||
                  typingActiveChannelRef.current !== ch
                ) {
                  if (onSendTypingRef.current(ch, true)) {
                    lastTypingSentAtRef.current = now;
                    typingActiveChannelRef.current = ch;
                  }
                }
                if (typingTimeoutRef.current) clearTimeout(typingTimeoutRef.current);
                typingTimeoutRef.current = setTimeout(() => {
                  typingTimeoutRef.current = null;
                  onSendTypingRef.current(ch, false);
                  if (typingActiveChannelRef.current === ch) {
                    typingActiveChannelRef.current = null;
                  }
                  lastTypingSentAtRef.current = 0;
                }, TYPING_IDLE_STOP_MS);
              }}
              onKeyDown={(e) => {
                if (e.key === "Tab") {
                  if (slashSuggestions.length > 0) {
                    e.preventDefault();
                    setInput(`${slashSuggestions[0].cmd} `);
                    return;
                  }
                  if (mentionSuggestions.length > 0) {
                    e.preventDefault();
                    setInput((cur) => cur.replace(/@[a-zA-Z0-9_-]*$/, `@${mentionSuggestions[0].username} `));
                    return;
                  }
                }
                if (e.key === "Escape" && (editingMsg || replyingTo)) {
                  e.preventDefault();
                  stopTypingNow();
                  onCancelReplyEdit();
                  setInput("");
                  return;
                }
                if (e.key === "ArrowUp") {
                  const el = e.currentTarget;
                  const beforeCursor = el.value.slice(0, el.selectionStart || 0);
                  if (!beforeCursor.includes("\n") && historyArr.length > 0) {
                    e.preventDefault();
                    if (historyIdxRef.current === -1) {
                      draftBeforeHistoryRef.current = input;
                    }
                    const nextIdx = Math.min(historyIdxRef.current + 1, historyArr.length - 1);
                    historyIdxRef.current = nextIdx;
                    setInput(historyArr[historyArr.length - 1 - nextIdx]);
                    return;
                  }
                }
                if (e.key === "ArrowDown" && historyIdxRef.current >= 0) {
                  const el = e.currentTarget;
                  const afterCursor = el.value.slice(el.selectionStart || 0);
                  if (!afterCursor.includes("\n")) {
                    e.preventDefault();
                    const nextIdx = historyIdxRef.current - 1;
                    historyIdxRef.current = nextIdx;
                    if (nextIdx < 0) {
                      setInput(draftBeforeHistoryRef.current);
                    } else {
                      setInput(historyArr[historyArr.length - 1 - nextIdx]);
                    }
                    return;
                  }
                }
                if (e.key === "Enter" && !e.shiftKey) {
                  const isMobileTouch =
                    typeof window !== "undefined" &&
                    (window.matchMedia?.("(pointer: coarse)")?.matches ||
                      /Android|iPhone|iPad|iPod/i.test(navigator.userAgent));
                  if (isMobileTouch) {
                    return;
                  }
                  e.preventDefault();
                  void handleComposerSubmit();
                }
              }}
              placeholder="Написать сообщение... (Enter — отправить, Shift+Enter — перенос, ↑ — история, / — команды)"
              className="max-h-40 flex-1 resize-none overflow-y-auto bg-transparent py-1.5 text-sm leading-5 text-zinc-100 outline-none placeholder:text-zinc-500"
            />
            <button
              data-testid="silent-send-toggle"
              type="button"
              onClick={onToggleSilentSend}
              title={silentSend ? "Отправка без уведомления (включено)" : "Отправить без уведомления"}
              className={`flex h-8 w-8 shrink-0 items-center justify-center rounded-lg transition ${
                silentSend
                  ? "bg-amber-600/30 text-amber-300 ring-1 ring-amber-500/50"
                  : "text-zinc-400 hover:bg-zinc-700 hover:text-zinc-200"
              }`}
            >
              {silentSend ? <BellOff className="h-4 w-4" /> : <Bell className="h-4 w-4" />}
            </button>
            <button
              data-testid="composer-send-btn"
              type="button"
              disabled={uploadingFile || (!input.trim() && !pastedImage)}
              onClick={() => {
                void handleComposerSubmit();
              }}
              className="flex h-8 w-8 shrink-0 items-center justify-center rounded-lg bg-indigo-600 text-white hover:bg-indigo-500 disabled:opacity-50"
            >
              <Send className="h-4 w-4" />
            </button>
          </div>
        </div>
      </>
    );
  }),
);

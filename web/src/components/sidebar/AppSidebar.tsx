"use client";

import React, { memo } from "react";
import {
  ArrowLeftRight,
  GripVertical,
  Hash,
  KanbanSquare,
  Monitor,
  PenTool,
  Phone,
  Plus,
  Settings,
  Shield,
  Smartphone,
  UserPlus,
  Video,
} from "lucide-react";
import type { Member } from "@/lib/chat-types";
import type { Channel } from "@/lib/app-types";
import type { SettingsTab } from "@/components/SettingsModal";
import type { ContextMenuState } from "@/components/chat/MessageContextMenu";
import { TamagotchiPet } from "@/components/TamagotchiPet";

export interface AppSidebarProps {
  username: string;
  userId: string;
  userRole: string;
  isStagingHost: boolean;
  wsConnected: boolean;
  showReconnectingBanner: boolean;
  mobileMenuOpen: boolean;
  sidebarSide: "left" | "right";
  sidebarWidth: number;
  sidebarOrder: ("channels" | "members" | "tamagotchi")[];
  dragSection: "channels" | "members" | "tamagotchi" | null;
  myPresenceStatus: "online" | "idle" | "dnd";
  channels: Channel[];
  activeChannelId: string;
  unreadByChannel: Record<string, number>;
  members: Member[];
  callStatus: "idle" | "calling" | "ringing" | "connected";
  lastMessageAt: number;
  petScared: boolean;
  pingMs: number;
  serverLoadHigh: boolean;
  clientVersion?: string;
  serverVersion?: string;
  onCloseMobileMenu: () => void;
  onSwapSidebarSide: () => void;
  onOpenSettings: (tab: SettingsTab) => void;
  onPresenceChange: (status: "online" | "dnd") => void;
  onDragSectionStart: (sec: "channels" | "members" | "tamagotchi") => void;
  onDropSection: (targetSec: "channels" | "members" | "tamagotchi") => void;
  onCreateChannel: () => Promise<void>;
  onSelectChannel: (channelId: string) => void;
  onEditChannel: (channel: Channel) => void;
  onOpenBoard: () => void;
  onOpenKanban: () => void;
  onCreateInvite: () => Promise<void>;
  onOpenProfile: (member: Member) => void;
  onStartCall: (userId: string, video: boolean) => void;
  onContextMenu: (menu: ContextMenuState) => void;
  onOpenMonitor: () => void;
  onStartWidthResize: (e: React.MouseEvent) => void;
}

export const AppSidebar = memo(function AppSidebar({
  username,
  userId,
  userRole,
  isStagingHost,
  wsConnected,
  showReconnectingBanner,
  mobileMenuOpen,
  sidebarSide,
  sidebarWidth,
  sidebarOrder,
  myPresenceStatus,
  channels,
  activeChannelId,
  unreadByChannel,
  members,
  callStatus,
  lastMessageAt,
  petScared,
  pingMs,
  serverLoadHigh,
  clientVersion,
  serverVersion,
  onCloseMobileMenu,
  onSwapSidebarSide,
  onOpenSettings,
  onPresenceChange,
  onDragSectionStart,
  onDropSection,
  onCreateChannel,
  onSelectChannel,
  onEditChannel,
  onOpenBoard,
  onOpenKanban,
  onCreateInvite,
  onOpenProfile,
  onStartCall,
  onContextMenu,
  onOpenMonitor,
  onStartWidthResize,
}: AppSidebarProps) {
  return (
    <>
      {mobileMenuOpen && (
        <div
          onClick={onCloseMobileMenu}
          className="fixed inset-0 z-30 bg-black/60 md:hidden"
        />
      )}

      <aside
        data-testid="sidebar-panel"
        style={{ width: typeof window !== "undefined" && window.innerWidth >= 768 ? sidebarWidth : undefined }}
        className={`${
          mobileMenuOpen ? "fixed inset-y-0 left-0 z-40 flex w-72" : "hidden md:flex"
        } shrink-0 flex-col bg-[#2b2d31] ${
          sidebarSide === "right" ? "border-l border-zinc-800" : "border-r border-zinc-800"
        }`}
      >
        <div className="flex items-center justify-between border-b border-zinc-800 px-3 py-3">
          <div
            className="flex min-w-0 items-center gap-2"
            title={wsConnected ? "Подключено (WebSocket)" : "Подключение к серверу..."}
          >
            <span
              className={`h-2.5 w-2.5 shrink-0 rounded-full ${
                wsConnected ? "bg-emerald-500" : "bg-amber-500 animate-pulse"
              }`}
            />
            <span className="truncate text-sm font-semibold">{username}</span>
            {isStagingHost && (
              <span
                data-testid="staging-env-badge"
                title="Тестовый контур (общая база с hc.nexxrt.com)"
                className="shrink-0 rounded border border-amber-500/40 bg-amber-500/20 px-1.5 py-0.5 text-[9px] font-bold uppercase tracking-wide text-amber-300"
              >
                STAGING
              </span>
            )}
            {!wsConnected && showReconnectingBanner && (
              <span className="text-[10px] text-amber-400">Подключение...</span>
            )}
          </div>
          <div className="flex items-center gap-1">
            <button
              data-testid="swap-sidebar-btn"
              onClick={onSwapSidebarSide}
              title="Переместить панель влево/вправо"
              className="rounded p-1.5 text-zinc-400 hover:bg-zinc-700 hover:text-white"
            >
              <ArrowLeftRight className="h-3.5 w-3.5" />
            </button>
            {userRole === "admin" && (
              <button
                data-testid="open-admin-panel-btn"
                onClick={() => onOpenSettings("mcp_keys")}
                title="Администрирование (MCP-ключи и чат-боты)"
                className="rounded p-1.5 text-indigo-400 hover:bg-zinc-700 hover:text-indigo-200"
              >
                <Shield className="h-4 w-4" />
              </button>
            )}
            <button
              onClick={() => onOpenSettings("profile")}
              title="Настройки"
              className="rounded p-1.5 text-zinc-400 hover:bg-zinc-700 hover:text-white"
            >
              <Settings className="h-4 w-4" />
            </button>
          </div>
        </div>

        {/* Presence Status Selector */}
        <div className="flex items-center gap-1 border-b border-zinc-800 px-3 py-1.5 text-[11px]">
          {(
            [
              { id: "online", label: "В сети", dot: "bg-emerald-500" },
              { id: "dnd", label: "Не беспокоить", dot: "bg-rose-500" },
            ] as const
          ).map((st) => (
            <button
              key={st.id}
              data-testid={`presence-btn-${st.id}`}
              onClick={() => onPresenceChange(st.id)}
              className={`flex flex-1 items-center justify-center gap-1 rounded px-1.5 py-1 font-medium transition ${
                myPresenceStatus === st.id
                  ? "bg-zinc-700/80 text-white"
                  : "text-zinc-400 hover:bg-zinc-800 hover:text-zinc-200"
              }`}
              title={`Статус: ${st.label}`}
            >
              <span className={`h-2 w-2 shrink-0 rounded-full ${st.dot}`} />
              <span className="truncate">{st.label}</span>
            </button>
          ))}
        </div>

        <div className="flex flex-1 flex-col overflow-hidden">
          {sidebarOrder.map((sec) => {
            if (sec === "channels") {
              return (
                <div
                  key="channels"
                  data-testid="section-channels"
                  draggable
                  onDragStart={() => onDragSectionStart("channels")}
                  onDragOver={(e) => e.preventDefault()}
                  onDrop={() => onDropSection("channels")}
                  className="shrink-0"
                >
                  <div className="flex cursor-grab items-center justify-between px-3 pb-1 pt-3 text-[11px] font-semibold uppercase text-zinc-400 active:cursor-grabbing">
                    <span className="flex items-center gap-1">
                      <GripVertical className="h-3 w-3 text-zinc-500" />
                      Текстовые каналы
                    </span>
                    {userRole === "admin" && (
                      <button
                        onClick={() => void onCreateChannel()}
                        className="hover:text-white"
                        title="Создать канал"
                      >
                        <Plus className="h-4 w-4" />
                      </button>
                    )}
                  </div>
                  <div className="space-y-0.5 px-2">
                    {channels.map((c) => (
                      <div
                        key={c.channel_id}
                        onContextMenu={(e) => {
                          e.preventDefault();
                          e.stopPropagation();
                          onContextMenu({ x: e.clientX, y: e.clientY, kind: "channel", channel: c });
                        }}
                        className={`group/ch flex items-center rounded-md pr-1 transition ${
                          activeChannelId === c.channel_id
                            ? "bg-zinc-700/80 font-medium text-white"
                            : "text-zinc-400 hover:bg-zinc-800 hover:text-zinc-200"
                        }`}
                      >
                        <button
                          onClick={() => onSelectChannel(c.channel_id)}
                          className="flex min-w-0 flex-1 items-center justify-between gap-2 px-2 py-1.5 text-sm"
                        >
                          <span className="flex min-w-0 items-center gap-2">
                            <Hash className="h-4 w-4 shrink-0 text-zinc-400" />
                            <span className="truncate">{c.name}</span>
                            {c.allowed_users && c.allowed_users.length > 0 && (
                              <span title="Ограниченный доступ" className="text-[10px] text-amber-400">
                                🔒
                              </span>
                            )}
                          </span>
                          {(unreadByChannel[c.channel_id] || 0) > 0 && activeChannelId !== c.channel_id && (
                            <span
                              data-testid={`unread-badge-${c.channel_id}`}
                              className="rounded-full bg-rose-600 px-1.5 py-0.5 text-[10px] font-bold text-white"
                            >
                              {unreadByChannel[c.channel_id]}
                            </span>
                          )}
                        </button>
                        {userRole === "admin" && (
                          <button
                            data-testid={`channel-settings-btn-${c.channel_id}`}
                            onClick={(e) => {
                              e.stopPropagation();
                              onEditChannel(c);
                            }}
                            title="Настройки канала"
                            className="hidden shrink-0 rounded p-1 text-zinc-400 hover:bg-zinc-600 hover:text-white group-hover/ch:block"
                          >
                            <Settings className="h-3.5 w-3.5" />
                          </button>
                        )}
                      </div>
                    ))}
                  </div>
                  <div className="mt-2 space-y-0.5 border-t border-zinc-800/80 px-2 pt-2">
                    <button
                      data-testid="sidebar-whiteboard-btn"
                      onClick={() => {
                        onOpenBoard();
                        onCloseMobileMenu();
                      }}
                      className="flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-sm text-zinc-300 transition hover:bg-zinc-800 hover:text-white"
                    >
                      <PenTool className="h-4 w-4 shrink-0 text-indigo-400" />
                      <span className="truncate">Доска (Whiteboard)</span>
                    </button>
                    <button
                      data-testid="sidebar-kanban-btn"
                      onClick={() => {
                        onOpenKanban();
                        onCloseMobileMenu();
                      }}
                      className="flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-sm text-zinc-300 transition hover:bg-zinc-800 hover:text-white"
                    >
                      <KanbanSquare className="h-4 w-4 shrink-0 text-emerald-400" />
                      <span className="truncate">Задачи (Kanban)</span>
                    </button>
                  </div>
                </div>
              );
            }

            if (sec === "members") {
              return (
                <div
                  key="members"
                  data-testid="section-members"
                  draggable
                  onDragStart={() => onDragSectionStart("members")}
                  onDragOver={(e) => e.preventDefault()}
                  onDrop={() => onDropSection("members")}
                  className="flex min-h-0 flex-1 flex-col"
                >
                  <div className="mt-3 flex cursor-grab items-center justify-between px-3 pb-1 text-[11px] font-semibold uppercase text-zinc-400 active:cursor-grabbing">
                    <span className="flex items-center gap-1">
                      <GripVertical className="h-3 w-3 text-zinc-500" />
                      Участники ({members.length})
                    </span>
                    {userRole === "admin" && (
                      <button
                        onClick={() => void onCreateInvite()}
                        className="flex items-center gap-1 text-indigo-400 hover:text-indigo-300"
                      >
                        <UserPlus className="h-3.5 w-3.5" /> Инвайт
                      </button>
                    )}
                  </div>
                  <div className="flex-1 space-y-1 overflow-y-auto px-2">
                    {members.map((m) => {
                      const isSelf = m.user_id === userId;
                      return (
                        <div
                          key={m.user_id}
                          data-testid={`member-item-${m.username}`}
                          onClick={() => onOpenProfile(m)}
                          onContextMenu={(e) => {
                            e.preventDefault();
                            e.stopPropagation();
                            onContextMenu({ x: e.clientX, y: e.clientY, kind: "member", member: m });
                          }}
                          className="flex cursor-pointer items-center justify-between rounded-md px-2 py-1.5 hover:bg-zinc-800/60"
                        >
                          <div className="min-w-0 flex-1">
                            <div className="flex min-w-0 items-center gap-1.5">
                              <div className="relative h-6 w-6 shrink-0">
                                <div
                                  style={{ backgroundColor: m.avatar_color || "#5865F2" }}
                                  className="flex h-full w-full items-center justify-center overflow-hidden rounded-full text-[10px] font-bold text-white"
                                >
                                  {m.avatar_url ? (
                                    <img src={m.avatar_url} alt="" className="h-full w-full object-cover" />
                                  ) : (
                                    (m.display_name || m.username)[0]?.toUpperCase()
                                  )}
                                </div>
                                <span
                                  className={`absolute -bottom-0.5 -right-0.5 z-10 h-2.5 w-2.5 rounded-full ring-2 ring-[#2b2d31] ${
                                    !m.online
                                      ? "bg-zinc-600"
                                      : m.presence_status === "dnd"
                                        ? "bg-rose-500"
                                        : m.presence_status === "idle"
                                          ? "bg-amber-400"
                                          : "bg-emerald-500"
                                  }`}
                                />
                              </div>
                              <span className="truncate text-sm font-medium">
                                {isSelf ? `${m.display_name || m.username} (Вы)` : (m.display_name || m.username)}
                              </span>
                              {m.is_bot && (
                                <span
                                  data-testid={`bot-badge-${m.username}`}
                                  className="shrink-0 rounded bg-emerald-600/25 px-1.5 py-0.5 text-[9px] font-bold uppercase tracking-wide text-emerald-300"
                                >
                                  BOT
                                </span>
                              )}
                              {m.online && m.platforms?.includes("desktop") && (
                                <span title="Компьютер / Браузер" className="shrink-0 text-zinc-400">
                                  <Monitor className="h-3 w-3" />
                                </span>
                              )}
                              {m.online && m.platforms?.includes("mobile") && (
                                <span title="Мобильное устройство" className="shrink-0 text-zinc-400">
                                  <Smartphone className="h-3 w-3" />
                                </span>
                              )}
                              {m.status_text && (
                                <span
                                  style={{ backgroundColor: m.status_color || "#5865F2" }}
                                  className="max-w-[110px] shrink-0 truncate rounded-full px-2 py-0.5 text-[10px] font-semibold text-white"
                                >
                                  {m.status_text}
                                </span>
                              )}
                            </div>
                          </div>
                          {!isSelf && !m.is_bot && callStatus === "idle" && (
                            <div className="ml-1 flex items-center gap-1" onClick={(e) => e.stopPropagation()}>
                              <button
                                data-testid={`call-audio-${m.username}`}
                                onClick={() => onStartCall(m.user_id, false)}
                                title={m.online ? "Аудиозвонок" : "Позвонить (офлайн — отправит push)"}
                                className={`rounded p-1 hover:bg-zinc-700 hover:text-emerald-400 ${
                                  m.online ? "text-zinc-400" : "text-zinc-500"
                                }`}
                              >
                                <Phone className="h-3.5 w-3.5" />
                              </button>
                              <button
                                data-testid={`call-video-${m.username}`}
                                onClick={() => onStartCall(m.user_id, true)}
                                title={m.online ? "Видеозвонок" : "Видеозвонок (офлайн — отправит push)"}
                                className={`rounded p-1 hover:bg-zinc-700 hover:text-indigo-400 ${
                                  m.online ? "text-zinc-400" : "text-zinc-500"
                                }`}
                              >
                                <Video className="h-3.5 w-3.5" />
                              </button>
                            </div>
                          )}
                        </div>
                      );
                    })}
                  </div>
                </div>
              );
            }

            return (
              <div
                key="tamagotchi"
                data-testid="section-tamagotchi"
                draggable
                onDragStart={() => onDragSectionStart("tamagotchi")}
                onDragOver={(e) => e.preventDefault()}
                onDrop={() => onDropSection("tamagotchi")}
                className="shrink-0 cursor-grab border-t border-zinc-800 p-2 active:cursor-grabbing"
              >
                <TamagotchiPet
                  lastMessageAt={lastMessageAt}
                  scared={petScared}
                  wsConnected={wsConnected}
                  pingMs={pingMs}
                  serverLoadHigh={serverLoadHigh}
                  clientVersion={clientVersion}
                  serverVersion={serverVersion}
                  onClick={onOpenMonitor}
                />
              </div>
            );
          })}
        </div>
      </aside>

      <div
        data-testid="sidebar-resizer"
        title="Потяните, чтобы изменить ширину панели"
        onMouseDown={onStartWidthResize}
        className="hidden w-1.5 shrink-0 cursor-col-resize bg-transparent transition-colors hover:bg-indigo-500/60 md:block"
      />
    </>
  );
});

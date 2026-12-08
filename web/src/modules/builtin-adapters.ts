import {
  BUILTIN_MODULE_IDS,
  type ClientModuleAdapter,
  type ModuleContributionContext,
  type ModuleContributions,
  type ModuleState,
  type ScopedCoreAPI,
} from "./contracts";

export const DEFAULT_PINNED_MODULE_IDS: readonly string[] = [
  BUILTIN_MODULE_IDS.WHITEBOARD,
  BUILTIN_MODULE_IDS.KANBAN,
];

export interface BuiltinAdapterRuntimeSnapshot {
  active: boolean;
  settings: Record<string, unknown>;
  lastEventTopic?: string;
}

function makeStatefulBuiltinAdapter(
  id: string,
  buildContributions: (state: ModuleState, ctx: ModuleContributionContext) => ModuleContributions,
): ClientModuleAdapter & { getSnapshot: () => BuiltinAdapterRuntimeSnapshot } {
  let unsub: (() => void) | null = null;
  const snapshot: BuiltinAdapterRuntimeSnapshot = {
    active: false,
    settings: {},
  };

  return {
    id,
    getSnapshot: () => ({ ...snapshot, settings: { ...snapshot.settings } }),
    onActivate(api: ScopedCoreAPI) {
      snapshot.active = true;
      snapshot.settings = api.getSettings();
      if (api.hasPermission("events:subscribe")) {
        unsub = api.subscribe(`mod.${id}.*`, (ev) => {
          snapshot.lastEventTopic = ev.topic;
        });
      }
    },
    onDeactivate() {
      if (unsub) {
        unsub();
        unsub = null;
      }
      snapshot.active = false;
    },
    onSettingsChange(settings: Record<string, unknown>) {
      snapshot.settings = { ...settings };
    },
    getContributions: buildContributions,
  };
}

export function createWhiteboardAdapter(openWhiteboard?: () => void) {
  return makeStatefulBuiltinAdapter(BUILTIN_MODULE_IDS.WHITEBOARD, (state) => {
    const open = () => openWhiteboard?.();
    const title = state.manifest.entrypoints.client?.title || state.manifest.name;
    const icon = state.manifest.icon || "board";
    return {
      moduleId: state.module_id,
      rail: {
        moduleId: state.module_id,
        icon,
        label: state.manifest.name,
        viewTitle: title,
        onOpen: open,
      },
      spotlight: [
        {
          id: `mod-${state.module_id}`,
          moduleId: state.module_id,
          title: state.manifest.name,
          detail: state.manifest.description || "Совместная бесконечная доска",
          icon,
          keys: `module plugin whiteboard доска ${state.module_id} ${state.manifest.name}`,
          onRun: open,
        },
      ],
      open,
    };
  });
}

export function createKanbanAdapter(
  openKanban?: () => void,
  createKanbanFromMessage?: (draft: { title: string; description: string }) => void,
) {
  return makeStatefulBuiltinAdapter(BUILTIN_MODULE_IDS.KANBAN, (state) => {
    const open = () => openKanban?.();
    const title = state.manifest.entrypoints.client?.title || state.manifest.name;
    const icon = state.manifest.icon || "check";
    return {
      moduleId: state.module_id,
      rail: {
        moduleId: state.module_id,
        icon,
        label: state.manifest.name,
        viewTitle: title,
        onOpen: open,
      },
      spotlight: [
        {
          id: `mod-${state.module_id}`,
          moduleId: state.module_id,
          title: state.manifest.name,
          detail: state.manifest.description || "Командная Kanban-доска",
          icon,
          keys: `module plugin kanban задачи ${state.module_id} ${state.manifest.name}`,
          onRun: open,
        },
      ],
      messageActions: createKanbanFromMessage
        ? [
            {
              id: `msg-act-${state.module_id}`,
              moduleId: state.module_id,
              label: "Создать задачу в Kanban",
              icon: "check",
              onRun: (payload) => {
                createKanbanFromMessage?.({
                  title: payload.previewText.slice(0, 140),
                  description: `Из сообщения ${payload.authorName} (#${payload.channelTitle}):\n\n${payload.previewText}`,
                });
              },
            },
          ]
        : [],
      open,
    };
  });
}

export function createSoundpadAdapter(openSoundpad?: () => void) {
  return makeStatefulBuiltinAdapter(BUILTIN_MODULE_IDS.SOUNDPAD, (state) => {
    const open = () => openSoundpad?.();
    const title = state.manifest.entrypoints.client?.title || state.manifest.name;
    const icon = state.manifest.icon || "music";
    return {
      moduleId: state.module_id,
      rail: {
        moduleId: state.module_id,
        icon,
        label: state.manifest.name,
        viewTitle: title,
        onOpen: open,
      },
      spotlight: [
        {
          id: `mod-${state.module_id}`,
          moduleId: state.module_id,
          title: state.manifest.name,
          detail: state.manifest.description || "Общие звуковые эффекты и сэмплы комнаты",
          icon,
          keys: `module plugin soundpad звуки саундпад ${state.module_id} ${state.manifest.name}`,
          onRun: open,
        },
      ],
      callActions: openSoundpad ? [{
        id: "soundpad-open", moduleId: state.module_id,
        label: "Звуки", title: "Soundpad", icon: "music", onRun: open,
      }] : [],
      open,
    };
  });
}

export function createMcpAdapter() {
  return makeStatefulBuiltinAdapter(BUILTIN_MODULE_IDS.MCP, (state, ctx) => {
    const open = () => {
      if (ctx.isAdmin) ctx.openSettingsTab?.("mcp");
      else ctx.notify?.("Управление MCP доступно только администраторам");
    };
    const icon = "tiles";
    return {
      moduleId: state.module_id,
      spotlight: ctx.isAdmin
        ? [
            {
              id: `mod-${state.module_id}`,
              moduleId: state.module_id,
              title: state.manifest.name,
              detail: state.manifest.description || "Zero-Knowledge E2EE MCP-сервер и боты",
              icon,
              keys: `module plugin mcp bots боты ${state.module_id} ${state.manifest.name}`,
              onRun: open,
            },
          ]
        : [],
      open,
    };
  });
}

/**
 * Returns HyperCord's built-in client module adapters registered at the composition root.
 * Note: builtin.tamagotchi is intentionally omitted from client UI surfaces per design.md §9 (A3).
 */
export interface BuiltinClientBindings {
  openWhiteboard?: () => void;
  openKanban?: () => void;
  openSoundpad?: () => void;
  createKanbanFromMessage?: (draft: { title: string; description: string }) => void;
}

export function createBuiltinClientAdapters(bindings: BuiltinClientBindings = {}): ClientModuleAdapter[] {
  return [
    createWhiteboardAdapter(bindings.openWhiteboard),
    createKanbanAdapter(bindings.openKanban, bindings.createKanbanFromMessage),
    createSoundpadAdapter(bindings.openSoundpad),
    createMcpAdapter(),
  ];
}

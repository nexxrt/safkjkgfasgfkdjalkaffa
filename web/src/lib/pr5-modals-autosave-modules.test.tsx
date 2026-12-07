import React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it, vi } from "vitest";
import { TemplateSettingsDialog } from "@/components/template/TemplateSettingsDialog";
import { PluginsDialog, type TemplateUIPrefs } from "@/components/template/TemplateDialogs";
import { FileTransferBar } from "@/components/chat/MediaAttachments";
import { SoundpadModal } from "@/components/SoundpadModal";
import { DEFAULT_CLIENT_SETTINGS } from "@/lib/app-types";
import {
  BUILTIN_MODULE_IDS,
  CORE_API_VERSION,
  canPinModuleToRail,
  type ModuleState,
} from "@/modules/contracts";
import { ModuleRuntimeController } from "@/modules/registry";
import { createBuiltinClientAdapters } from "@/modules/builtin-adapters";

const UI_PREFS: TemplateUIPrefs = {
  layout: "team",
  compact: false,
  seasonal: true,
  smoothScroll: true,
  enterToSend: true,
  quietByDefault: false,
  sounds: true,
};

function makeBuiltinModules(overrides: Partial<Record<string, Partial<ModuleState>>> = {}): ModuleState[] {
  const base: ModuleState[] = [
    {
      module_id: BUILTIN_MODULE_IDS.WHITEBOARD,
      kind: "hybrid",
      version: "2.2.0",
      builtin: true,
      enabled: true,
      status: "active",
      settings: {},
      manifest: {
        id: BUILTIN_MODULE_IDS.WHITEBOARD,
        name: "Доска (Whiteboard)",
        version: "2.2.0",
        kind: "hybrid",
        builtin: true,
        api_version: CORE_API_VERSION,
        icon: "board",
        permissions: ["ui:rail", "ui:command_palette", "events:subscribe"],
        entrypoints: { client: { slot: "modal", view_type: "builtin", builtin_view: "whiteboard" } },
      },
    },
    {
      module_id: BUILTIN_MODULE_IDS.KANBAN,
      kind: "hybrid",
      version: "2.2.0",
      builtin: true,
      enabled: true,
      status: "active",
      settings: {},
      manifest: {
        id: BUILTIN_MODULE_IDS.KANBAN,
        name: "Задачи (Kanban)",
        version: "2.2.0",
        kind: "hybrid",
        builtin: true,
        api_version: CORE_API_VERSION,
        icon: "check",
        permissions: ["ui:rail", "ui:command_palette", "ui:message_action"],
        entrypoints: { client: { slot: "modal", view_type: "builtin", builtin_view: "kanban" } },
      },
    },
    {
      module_id: BUILTIN_MODULE_IDS.SOUNDPAD,
      kind: "hybrid",
      version: "2.2.0",
      builtin: true,
      enabled: true,
      status: "active",
      settings: { allow_custom_uploads: true },
      manifest: {
        id: BUILTIN_MODULE_IDS.SOUNDPAD,
        name: "Soundpad (Звуки)",
        version: "2.2.0",
        kind: "hybrid",
        builtin: true,
        api_version: CORE_API_VERSION,
        icon: "music",
        permissions: ["ui:rail", "ui:command_palette", "server:routes", "server:ws"],
        entrypoints: { client: { slot: "modal", view_type: "builtin", builtin_view: "soundpad" } },
      },
    },
    {
      module_id: BUILTIN_MODULE_IDS.MCP,
      kind: "hybrid",
      version: "2.2.0",
      builtin: true,
      enabled: true,
      status: "active",
      settings: {},
      manifest: {
        id: BUILTIN_MODULE_IDS.MCP,
        name: "MCP Server и боты",
        version: "2.2.0",
        kind: "hybrid",
        builtin: true,
        api_version: CORE_API_VERSION,
        icon: "puzzle",
        permissions: ["ui:settings_tab", "ui:command_palette", "mcp:tools"],
        entrypoints: { client: { slot: "settings_tab", view_type: "builtin", builtin_view: "mcp" } },
      },
    },
  ];
  return base.map((m) => ({ ...m, ...(overrides[m.module_id] || {}) }));
}

describe("PR 5: Graphite Modals, Settings Auto-Save & True Module Architecture", () => {
  it("Settings dialog auto-saves without Save/Cancel footer buttons and renders autosave status", () => {
    const html = renderToStaticMarkup(
      <TemplateSettingsDialog
        open={true}
        onClose={() => {}}
        uiPrefs={UI_PREFS}
        onSaveUiPrefs={() => {}}
        clientSettings={DEFAULT_CLIENT_SETTINGS}
        onUpdateClientSettings={() => {}}
        onResetLayoutSizes={() => {}}
        layoutResetStatus="По умолчанию"
        userId="u-1"
        username="alice"
        role="admin"
      />,
    );
    expect(html).toContain('data-testid="settings-autosave-status"');
    expect(html).toContain("Автосохранение");
    expect(html).not.toContain('class="modal-foot"');
    expect(html).not.toContain(">Сохранить<");
    expect(html).not.toContain(">Отмена<");
  });

  it("Plugins dialog renders compact + header add button, hides pin on builtin.mcp, and separates local vs server toggles", () => {
    const mods = makeBuiltinModules();
    expect(canPinModuleToRail(mods.find((m) => m.module_id === BUILTIN_MODULE_IDS.MCP)!)).toBe(false);
    expect(canPinModuleToRail(mods.find((m) => m.module_id === BUILTIN_MODULE_IDS.SOUNDPAD)!)).toBe(true);
    expect(canPinModuleToRail(mods.find((m) => m.module_id === BUILTIN_MODULE_IDS.WHITEBOARD)!)).toBe(true);

    const adminHtml = renderToStaticMarkup(
      <PluginsDialog
        open={true}
        onClose={() => {}}
        isAdmin={true}
        modules={mods}
        localDisabledIds={[]}
        onSetModuleLocallyDisabled={() => {}}
        pinnedIds={[BUILTIN_MODULE_IDS.WHITEBOARD]}
        onTogglePin={() => {}}
        onOpenModule={() => {}}
        onSetModuleEnabled={async () => ({})}
        onInstallModule={async () => ({})}
        onUninstallModule={async () => ({})}
        onUpdateModuleSettings={async () => ({})}
      />,
    );
    // Compact + add button lives in modal-head-actions, not footer
    expect(adminHtml).toContain('class="modal-head-actions"');
    expect(adminHtml).toContain('id="plugin-new"');
    expect(adminHtml).toContain('href="#plus"');
    // Footer close button is mobile-only
    expect(adminHtml).toContain("modal-close-mobile");
    // builtin.mcp MUST NOT have a pin button
    expect(adminHtml).not.toContain('aria-label="Закрепить MCP Server и боты"');
    expect(adminHtml).not.toContain('aria-label="Открепить MCP Server и боты"');
    // builtin.soundpad MUST have pin, local toggle, and admin server toggle
    expect(adminHtml).toContain('aria-label="Закрепить Soundpad (Звуки)"');
    expect(adminHtml).toContain(`data-testid="module-local-toggle-${BUILTIN_MODULE_IDS.SOUNDPAD}"`);
    expect(adminHtml).toContain(`data-testid="module-server-toggle-${BUILTIN_MODULE_IDS.SOUNDPAD}"`);

    // Regular member sees per-client local toggle on server-enabled modules, NEVER admin server toggle,
    // and sees "Отключён администратором" when server disables a module.
    const memberMods = makeBuiltinModules({
      [BUILTIN_MODULE_IDS.SOUNDPAD]: { enabled: false, status: "disabled" },
    });
    const memberHtml = renderToStaticMarkup(
      <PluginsDialog
        open={true}
        onClose={() => {}}
        isAdmin={false}
        modules={memberMods}
        localDisabledIds={[BUILTIN_MODULE_IDS.KANBAN]}
        onSetModuleLocallyDisabled={() => {}}
        pinnedIds={[]}
        onTogglePin={() => {}}
        onOpenModule={() => {}}
        onSetModuleEnabled={async () => ({})}
        onInstallModule={async () => ({})}
        onUninstallModule={async () => ({})}
        onUpdateModuleSettings={async () => ({})}
      />,
    );
    expect(memberHtml).not.toContain('id="plugin-new"');
    expect(memberHtml).not.toContain("module-server-toggle-");
    expect(memberHtml).toContain(`data-testid="module-local-toggle-${BUILTIN_MODULE_IDS.WHITEBOARD}"`);
    expect(memberHtml).toContain("Отключён администратором");
    expect(memberHtml).toContain("Скрыт на этом устройстве");
    expect(memberHtml).not.toContain(`data-testid="module-local-toggle-${BUILTIN_MODULE_IDS.SOUNDPAD}"`);
  });

  it("ModuleRuntimeController enforces per-client local disable independently of server state", async () => {
    const mods = makeBuiltinModules();
    const apiFetch = vi.fn(async () => ({ modules: mods }));
    const ctrl = new ModuleRuntimeController(apiFetch, createBuiltinClientAdapters());
    await ctrl.setToken("tok-pr5");

    expect(ctrl.isModuleEnabled(BUILTIN_MODULE_IDS.SOUNDPAD)).toBe(true);
    expect(
      ctrl.resolveContributions({ isAdmin: false, openSoundpad: vi.fn() }).some((c) => c.moduleId === BUILTIN_MODULE_IDS.SOUNDPAD),
    ).toBe(true);

    // Disable locally on this client only — must NOT hit server PATCH endpoint!
    ctrl.setModuleLocallyDisabled(BUILTIN_MODULE_IDS.SOUNDPAD, true);
    expect(ctrl.isModuleLocallyDisabled(BUILTIN_MODULE_IDS.SOUNDPAD)).toBe(true);
    expect(ctrl.isModuleEnabled(BUILTIN_MODULE_IDS.SOUNDPAD)).toBe(false);
    expect(
      ctrl.resolveContributions({ isAdmin: false, openSoundpad: vi.fn() }).some((c) => c.moduleId === BUILTIN_MODULE_IDS.SOUNDPAD),
    ).toBe(false);
    expect(apiFetch).toHaveBeenCalledTimes(1); // Only initial GET /api/modules!

    // Re-enable locally
    ctrl.setModuleLocallyDisabled(BUILTIN_MODULE_IDS.SOUNDPAD, false);
    expect(ctrl.isModuleEnabled(BUILTIN_MODULE_IDS.SOUNDPAD)).toBe(true);

    await ctrl.dispose();
  });

  it("Graphite unification eliminates legacy Discord hex/indigo tokens in FileTransferBar & SoundpadModal", () => {
    const barHtml = renderToStaticMarkup(
      <FileTransferBar
        transfer={{
          id: "t1",
          fileName: "demo.zip",
          direction: "upload",
          phase: "uploading",
          percent: 42,
          loadedBytes: 420,
          totalBytes: 1000,
        }}
      />,
    );
    const spHtml = renderToStaticMarkup(
      <SoundpadModal isOpen={true} token="tok" onPlay={() => {}} onClose={() => {}} />,
    );
    for (const html of [barHtml, spHtml]) {
      expect(html).not.toContain("#1e1f22");
      expect(html).not.toContain("#2b2d31");
      expect(html).not.toContain("#5865F2");
      expect(html).not.toContain("bg-indigo-600");
    }
    expect(spHtml).toContain("bg-[#242429]");
    expect(barHtml).toContain("bg-[#1a1a1f]");
  });
});

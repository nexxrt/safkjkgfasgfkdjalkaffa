import type { DeclarativeWidgetDescriptor, ModuleState } from "./contracts";

const WIDGET_ICONS = new Set(["puzzle", "activity", "check", "clock", "board", "music", "file", "folder", "tiles"]);

// The existing local client admission path owns manifest validation. This is
// a bounded presentation projection, not permission or package admission.
export function describeDeclarativeWidget(mod: ModuleState): DeclarativeWidgetDescriptor | undefined {
  const manifest = mod.manifest;
  const entry = manifest.entrypoints.client;
  if (mod.install_scope !== "local" || mod.kind !== "client" || mod.builtin ||
      manifest.kind !== "client" || manifest.builtin === true || manifest.id !== mod.module_id ||
      !mod.enabled || mod.status !== "active" ||
      entry?.slot !== "widget" || entry.view_type !== "declarative" ||
      !manifest.permissions?.includes("ui:rail")) return;
  const label = manifest.name.trim();
  if (!label || label.length > 64) return;
  return Object.freeze({
    version: 1, kind: "button", slot: "rail-footer", moduleId: mod.module_id, label,
    icon: manifest.icon && WIDGET_ICONS.has(manifest.icon) ? manifest.icon : "puzzle",
    action: "open-own-module",
  });
}

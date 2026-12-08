/**
 * Guards chat file drag-and-drop against accidental re-upload of in-app images/avatars
 * (fixes Kanban 0d28d0fc: dragging a chat <img> into the chat feed in Chromium/WebView2
 * populates dataTransfer.files with the image's blob).
 */
export interface DragDropEventLike {
  dataTransfer?: {
    types?: ArrayLike<string> | null;
    files?: ArrayLike<File> | null;
  } | null;
}

export function isExternalFileDrag(event: DragDropEventLike, internalDragActive: boolean): boolean {
  if (internalDragActive) return false;
  const dt = event.dataTransfer;
  if (!dt) return false;
  const types = dt.types ? Array.from(dt.types) : [];
  // In-app dragged images/links carry text/uri-list or text/html alongside Files in Chromium.
  const hasFiles = types.includes("Files") || Boolean(dt.files && dt.files.length > 0);
  if (!hasFiles) return false;
  if (types.includes("text/x-hypercord-internal")) return false;
  return true;
}

export function isInternalDragTarget(target: EventTarget | null): boolean {
  if (!target || typeof target !== "object") return false;
  const node = target as { tagName?: string; nodeType?: number; parentElement?: unknown };
  if (node.nodeType === 1 || node.nodeType === 3) {
    return true;
  }
  return false;
}

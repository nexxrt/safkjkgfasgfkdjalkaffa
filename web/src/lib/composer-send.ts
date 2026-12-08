const MIME_TO_EXT: Record<string, string> = {
  "image/png": ".png",
  "image/jpeg": ".jpg",
  "image/jpg": ".jpg",
  "image/gif": ".gif",
  "image/webp": ".webp",
};

/**
 * Ensures clipboard/pasted images always carry a recognizable image filename and extension
 * so inline preview (`isImageName`) works across all browsers.
 */
export function normalizeAttachmentFileName(fileName: string, mimeType: string): string {
  const trimmed = (fileName || "").trim();
  if (trimmed && /\.[a-z0-9]{1,8}$/i.test(trimmed)) {
    return trimmed;
  }
  const ext = MIME_TO_EXT[(mimeType || "").toLowerCase()] || "";
  if (trimmed) {
    return ext ? `${trimmed}${ext}` : trimmed;
  }
  return ext ? `pasted-image${ext}` : "attachment";
}

export function formatFileMessageText(fileName: string, caption?: string): string {
  const trimmedCaption = (caption || "").trim();
  if (trimmedCaption.length > 0) {
    return trimmedCaption;
  }
  return `Файл: ${fileName}`;
}

export type ComposerSubmitPlan =
  | { kind: "none" }
  | { kind: "file-with-caption"; caption: string }
  | { kind: "text"; text: string };

export function resolveComposerSubmitPlan(
  inputText: string,
  hasAttachment: boolean,
  isUploading: boolean,
): ComposerSubmitPlan {
  if (isUploading) {
    return { kind: "none" };
  }
  const caption = inputText.trim();
  if (hasAttachment) {
    return { kind: "file-with-caption", caption };
  }
  if (caption.length > 0) {
    return { kind: "text", text: inputText };
  }
  return { kind: "none" };
}

import { describe, expect, it } from "vitest";
import {
  formatFileMessageText,
  normalizeAttachmentFileName,
  resolveComposerSubmitPlan,
} from "./composer-send";

describe("composer image+caption send helpers", () => {
  it("normalizes extensionless clipboard image filenames using MIME type", () => {
    expect(normalizeAttachmentFileName("", "image/png")).toBe("pasted-image.png");
    expect(normalizeAttachmentFileName("image", "image/webp")).toBe("image.webp");
    expect(normalizeAttachmentFileName("screenshot.jpg", "image/jpeg")).toBe("screenshot.jpg");
    expect(normalizeAttachmentFileName("", "application/octet-stream")).toBe("attachment");
  });

  it("keeps user caption as message text when present, or defaults to file label", () => {
    expect(formatFileMessageText("shot.png", "  Скрин ошибки  ")).toBe("Скрин ошибки");
    expect(formatFileMessageText("shot.png", "   ")).toBe("Файл: shot.png");
    expect(formatFileMessageText("shot.png")).toBe("Файл: shot.png");
  });

  it("plans atomic file+caption submission when an attachment is staged", () => {
    expect(resolveComposerSubmitPlan("Смотри скрин", true, false)).toEqual({
      kind: "file-with-caption",
      caption: "Смотри скрин",
    });
    expect(resolveComposerSubmitPlan("   ", true, false)).toEqual({
      kind: "file-with-caption",
      caption: "",
    });
    expect(resolveComposerSubmitPlan("Привет", false, false)).toEqual({
      kind: "text",
      text: "Привет",
    });
    expect(resolveComposerSubmitPlan("Привет", true, true)).toEqual({ kind: "none" });
    expect(resolveComposerSubmitPlan("   ", false, false)).toEqual({ kind: "none" });
  });
});

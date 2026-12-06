import { describe, expect, it } from "vitest";
import { formatPttKeyLabel, isEditableEventTarget, matchesPttKey } from "./push-to-talk";

describe("push-to-talk helpers", () => {
  it("ignores editable inputs and formats key codes cleanly", () => {
    expect(isEditableEventTarget({ tagName: "TEXTAREA" } as unknown as EventTarget)).toBe(true);
    expect(isEditableEventTarget({ tagName: "INPUT" } as unknown as EventTarget)).toBe(true);
    expect(isEditableEventTarget({ tagName: "DIV", isContentEditable: true } as unknown as EventTarget)).toBe(true);
    expect(isEditableEventTarget({ tagName: "DIV", isContentEditable: false } as unknown as EventTarget)).toBe(false);

    expect(formatPttKeyLabel("KeyV")).toBe("V");
    expect(formatPttKeyLabel("Space")).toBe("Пробел");
    expect(matchesPttKey({ code: "KeyV", key: "v" }, "KeyV")).toBe(true);
    expect(matchesPttKey({ code: "KeyA", key: "a" }, "KeyV")).toBe(false);
  });
});

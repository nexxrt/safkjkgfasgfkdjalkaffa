import { describe, expect, it } from "vitest";
import { getCallConnectionInfo } from "./call-diagnostics";

describe("getCallConnectionInfo", () => {
  it("reports active ICE without presenting it as an end-to-end media quality score", () => {
    const info = getCallConnectionInfo("connected");

    expect(info.label).toBe("Соединение установлено");
    expect(info.hint).toContain("не точная оценка качества медиа");
    expect(info.tone).toBe("good");
  });

  it("offers TURN and network guidance when ICE fails", () => {
    const info = getCallConnectionInfo("failed");

    expect(info.label).toBe("Не удалось установить соединение");
    expect(info.hint).toContain("доступность TURN");
    expect(info.tone).toBe("error");
  });

  it("explains that a disconnected peer is being retried automatically", () => {
    const info = getCallConnectionInfo("disconnected");

    expect(info.hint).toContain("автоматическая попытка переподключения");
    expect(info.tone).toBe("warning");
  });

  it("does not mislabel unknown browser states as connected", () => {
    expect(getCallConnectionInfo("future-state").tone).toBe("warning");
  });
});

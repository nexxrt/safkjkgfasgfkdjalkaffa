import { describe, expect, it, vi } from "vitest";
import { fetchActiveDevices, type ActiveDevice } from "./device-sessions";

const DEVICE: ActiveDevice = {
  device_id: "device-1",
  device_name: "Desktop",
  created_at: 1_700_000_000,
  last_seen_at: 1_700_000_100,
  active_sessions: 2,
  is_current: true,
};

function response(status: number, payload: unknown): Response {
  return {
    ok: status >= 200 && status < 300,
    status,
    json: async () => payload,
  } as Response;
}

describe("fetchActiveDevices", () => {
  it("returns validated active devices and sends the bearer token", async () => {
    const fetcher = vi.fn<typeof fetch>().mockResolvedValue(response(200, { devices: [DEVICE] }));

    await expect(fetchActiveDevices("session-token", fetcher)).resolves.toEqual([DEVICE]);
    expect(fetcher).toHaveBeenCalledWith("/api/devices", {
      headers: { Authorization: "Bearer session-token" },
    });
  });

  it("reports non-success HTTP responses instead of treating them as an empty list", async () => {
    const fetcher = vi.fn<typeof fetch>().mockResolvedValue(response(503, { error: "unavailable" }));

    await expect(fetchActiveDevices("session-token", fetcher)).rejects.toThrow("(503)");
  });

  it("rejects malformed device payloads", async () => {
    const fetcher = vi.fn<typeof fetch>().mockResolvedValue(response(200, { devices: [{ device_id: "device-1" }] }));

    await expect(fetchActiveDevices("session-token", fetcher)).rejects.toThrow("некорректный список устройств");
  });

  it("propagates transport failures so the settings UI can show an error", async () => {
    const fetcher = vi.fn<typeof fetch>().mockRejectedValue(new Error("network unavailable"));

    await expect(fetchActiveDevices("session-token", fetcher)).rejects.toThrow("network unavailable");
  });
});

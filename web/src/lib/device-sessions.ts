export interface ActiveDevice {
  device_id: string;
  device_name: string;
  created_at: number;
  last_seen_at: number;
  active_sessions: number;
  is_current: boolean;
}

function isActiveDevice(value: unknown): value is ActiveDevice {
  if (!value || typeof value !== "object") return false;
  const device = value as Record<string, unknown>;
  return (
    typeof device.device_id === "string" &&
    typeof device.device_name === "string" &&
    typeof device.created_at === "number" && Number.isFinite(device.created_at) &&
    typeof device.last_seen_at === "number" && Number.isFinite(device.last_seen_at) &&
    typeof device.active_sessions === "number" && Number.isSafeInteger(device.active_sessions) && device.active_sessions > 0 &&
    typeof device.is_current === "boolean"
  );
}

export async function fetchActiveDevices(
  token: string,
  fetcher: typeof fetch = fetch,
): Promise<ActiveDevice[]> {
  const response = await fetcher("/api/devices", {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!response.ok) {
    throw new Error(`Не удалось загрузить список устройств (${response.status}).`);
  }

  const payload: unknown = await response.json();
  if (
    !payload ||
    typeof payload !== "object" ||
    !Array.isArray((payload as { devices?: unknown }).devices) ||
    !(payload as { devices: unknown[] }).devices.every(isActiveDevice)
  ) {
    throw new Error("Сервер вернул некорректный список устройств.");
  }

  return (payload as { devices: ActiveDevice[] }).devices;
}

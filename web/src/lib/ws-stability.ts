export const WS_PROBE_COOLDOWN_MS = 10_000;
export const WS_PROBE_TIMEOUT_MS = 8_000;
export const WS_IDLE_TIMEOUT_MS = 45_000;
export const WS_KEEPALIVE_INTERVAL_MS = 15_000;
export const WS_DISCONNECT_BANNER_GRACE_MS = 1_500;

/**
 * Decides whether a wake/focus event should actively probe the WebSocket with a ping.
 * Avoids flooding pings or forcing false disconnects when the socket recently received
 * traffic or was already probed seconds ago.
 */
export function shouldProbeConnection(
  nowMs: number,
  lastActivityAtMs: number,
  lastProbeAtMs: number,
  cooldownMs = WS_PROBE_COOLDOWN_MS,
): boolean {
  if (nowMs - lastProbeAtMs < cooldownMs) {
    return false;
  }
  if (nowMs - lastActivityAtMs < cooldownMs) {
    return false;
  }
  return true;
}

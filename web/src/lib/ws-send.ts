const WS_READY_OPEN = 1;

/**
 * Safely sends a JSON envelope over a WebSocket only when it is in OPEN state.
 */
export function sendWsEvent(
  ws: Pick<WebSocket, "readyState" | "send"> | null | undefined,
  type: string,
  payload: Record<string, unknown>,
  tsSec = Math.floor(Date.now() / 1000),
): boolean {
  if (!ws || ws.readyState !== WS_READY_OPEN) {
    return false;
  }
  try {
    ws.send(JSON.stringify({ t: type, ts: tsSec, payload }));
    return true;
  } catch {
    return false;
  }
}

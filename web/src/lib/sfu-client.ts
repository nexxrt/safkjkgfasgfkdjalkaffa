export const SFU_ESCALATION_THRESHOLD = 5;
export const SFU_MAX_PARTICIPANTS = 10;

export type CallTopology = "p2p-mesh" | "sfu";

/**
 * Decides whether a group call should remain on P2P Mesh (2–4 participants)
 * or escalate automatically to the embedded Go-SFU (5–10 participants).
 */
export function selectCallTopology(participantCount: number, sfuEnabled: boolean): CallTopology {
  if (!sfuEnabled) return "p2p-mesh";
  return participantCount >= SFU_ESCALATION_THRESHOLD ? "sfu" : "p2p-mesh";
}

export function buildSfuRoomId(channelId: string): string {
  const safe = (channelId || "general").replace(/[^a-zA-Z0-9_-]/g, "_").slice(0, 48);
  return `room_${safe || "general"}`;
}

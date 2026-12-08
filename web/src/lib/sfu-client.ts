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

export interface MediaE2EEWatchdogInput {
  callStatus: "idle" | "calling" | "ringing" | "connected";
  mediaE2EEEnabled: boolean;
  iceState: string;
  keyReady: boolean;
  encodeFrameReady: boolean;
  decodeFrameReady: boolean;
  hasEnabledLocalTrack: boolean;
  remoteStreamCount: number;
  inboundAudioPackets: number;
}

/**
 * Watchdog is only armed after ICE has actually converged so TURN/ICE negotiation
 * never triggers spurious 30-second disconnects.
 */
export function shouldArmMediaE2EEWatchdog(
  callStatus: MediaE2EEWatchdogInput["callStatus"],
  mediaE2EEEnabled: boolean,
  iceState: string,
): boolean {
  if (callStatus !== "connected" || !mediaE2EEEnabled) return false;
  return iceState === "connected" || iceState === "completed";
}

/**
 * Evaluates whether the 30-second Media E2EE v4 fail-closed watchdog should terminate
 * the call. Solo/muted voice participants are allowed without encode/decode frames,
 * while missing keys or unverified active media streams always fail closed.
 */
export function shouldFailClosedMediaE2EEWatchdog(input: MediaE2EEWatchdogInput): boolean {
  if (!shouldArmMediaE2EEWatchdog(input.callStatus, input.mediaE2EEEnabled, input.iceState)) {
    return false;
  }
  if (!input.keyReady) return true;
  if (input.hasEnabledLocalTrack && !input.encodeFrameReady) return true;
  const hasInboundRtp = input.remoteStreamCount > 0 && input.inboundAudioPackets > 0;
  if (hasInboundRtp && !input.decodeFrameReady) return true;
  return false;
}

/**
 * Security guards for WebRTC P2P signaling & unsolicited DataChannel protection (CVE-2.2.0).
 * Pure, deterministic helpers so both useCallManager and unit/security tests share one source of truth.
 */

export interface IncomingFileP2PConsent {
  callId: string;
  fromUserId: string;
  fromDeviceId: string;
  voiceChannelId: string;
  sdp: string;
  sdpType: RTCSdpType;
  receivedAt: number;
  expiresAt: number;
}

export interface FileP2POfferCheckContext {
  activeVoiceChannelId: string | null;
  offeredVoiceChannelId: string;
  hasActiveP2PCall: boolean;
  hasActiveFileP2P: boolean;
  hasPendingFileP2P: boolean;
  fromUserId: string;
  fromDeviceId: string;
  voiceRoomParticipants: Array<{ user_id: string; device_id: string }>;
  sdp: string;
}

export type FileP2POfferDecision =
  | { allowed: true }
  | {
      allowed: false;
      reason:
        | "not_in_voice_room"
        | "voice_room_mismatch"
        | "active_p2p_call"
        | "file_p2p_busy"
        | "sender_not_in_room"
        | "sdp_not_data_only";
    };

/**
 * Verifies an SDP offer describes ONLY an SCTP/DataChannel application m-line
 * and contains zero audio/video media sections.
 */
export function isDataOnlySdp(sdp: string): boolean {
  if (typeof sdp !== "string" || sdp.trim().length === 0 || sdp.length > 65_536) {
    return false;
  }
  const lines = sdp.split(/\r?\n/);
  let hasApplication = false;
  for (const raw of lines) {
    const line = raw.trim();
    if (!line.startsWith("m=")) continue;
    const kind = line.slice(2).split(/\s+/)[0]?.toLowerCase() || "";
    if (kind === "application") {
      hasApplication = true;
    } else {
      // Reject m=audio, m=video, or any non-application section.
      return false;
    }
  }
  return hasApplication;
}

/**
 * Fail-closed validator for incoming `file.p2p.offer` signaling frames.
 * Prevents zero-click RTCPeerConnection creation, /api/turn abuse, ICE IP disclosure,
 * active DataChannel clobbering, and media injection via unsolicited P2P offers.
 */
export function validateIncomingFileP2POffer(ctx: FileP2POfferCheckContext): FileP2POfferDecision {
  const activeChan = (ctx.activeVoiceChannelId || "").trim();
  const offeredChan = (ctx.offeredVoiceChannelId || "").trim();
  if (!activeChan) {
    return { allowed: false, reason: "not_in_voice_room" };
  }
  if (!offeredChan || offeredChan !== activeChan) {
    return { allowed: false, reason: "voice_room_mismatch" };
  }
  if (ctx.hasActiveP2PCall) {
    return { allowed: false, reason: "active_p2p_call" };
  }
  if (ctx.hasActiveFileP2P || ctx.hasPendingFileP2P) {
    return { allowed: false, reason: "file_p2p_busy" };
  }
  const senderInRoom = ctx.voiceRoomParticipants.some(
    (p) => p.user_id === ctx.fromUserId && p.device_id === ctx.fromDeviceId,
  );
  if (!senderInRoom) {
    return { allowed: false, reason: "sender_not_in_room" };
  }
  if (!isDataOnlySdp(ctx.sdp)) {
    return { allowed: false, reason: "sdp_not_data_only" };
  }
  return { allowed: true };
}

export const MAX_PENDING_ICE_PER_CALL = 64;
export const MAX_PENDING_ICE_BUCKETS = 8;
export const MAX_TRACKED_REMOTE_SEQS = 256;

export function appendBoundedIceCandidate(
  store: Record<string, RTCIceCandidateInit[]>,
  callId: string,
  cand: RTCIceCandidateInit,
  maxPerCall = MAX_PENDING_ICE_PER_CALL,
  maxBuckets = MAX_PENDING_ICE_BUCKETS,
): boolean {
  if (!callId) return false;
  const existing = store[callId];
  if (!existing) {
    const keys = Object.keys(store);
    if (keys.length >= maxBuckets) {
      delete store[keys[0]];
    }
    store[callId] = [cand];
    return true;
  }
  if (existing.length >= maxPerCall) {
    return false;
  }
  existing.push(cand);
  return true;
}

export function trackBoundedRemoteSeq(
  store: Record<string, number>,
  key: string,
  seq: number,
  maxEntries = MAX_TRACKED_REMOTE_SEQS,
): boolean {
  if (!key || !Number.isFinite(seq)) return false;
  const prev = store[key] || 0;
  if (seq <= prev) return false;
  if (!(key in store)) {
    const keys = Object.keys(store);
    if (keys.length >= maxEntries) {
      delete store[keys[0]];
    }
  }
  store[key] = seq;
  return true;
}

export class IncomingFileP2PRateLimiter {
  private readonly timestampsBySender = new Map<string, number[]>();
  constructor(
    private readonly maxPerWindow = 4,
    private readonly windowMs = 60_000,
    private readonly maxSenders = 64,
  ) {}

  allow(senderKey: string, now = Date.now()): boolean {
    if (!senderKey) return false;
    const cutoff = now - this.windowMs;
    const prev = (this.timestampsBySender.get(senderKey) || []).filter((ts) => ts > cutoff);
    if (prev.length >= this.maxPerWindow) {
      this.timestampsBySender.set(senderKey, prev);
      return false;
    }
    if (!this.timestampsBySender.has(senderKey) && this.timestampsBySender.size >= this.maxSenders) {
      const oldest = this.timestampsBySender.keys().next().value;
      if (oldest !== undefined) this.timestampsBySender.delete(oldest);
    }
    prev.push(now);
    this.timestampsBySender.set(senderKey, prev);
    return true;
  }

  reset(): void {
    this.timestampsBySender.clear();
  }
}

export function shouldAcceptSyncedRoomKey(params: {
  epoch: number;
  grantedBy: string;
  selfUserId: string;
  adminUserIds: ReadonlySet<string>;
  existingEpochs: readonly number[];
}): boolean {
  const { epoch, grantedBy, selfUserId, adminUserIds, existingEpochs } = params;
  if (!Number.isInteger(epoch) || epoch < 1) return false;
  if (existingEpochs.includes(epoch)) return false;
  // Require the granter to be a verified admin (or self bootstrap on epoch 1).
  const isAuthorizedGranter =
    (grantedBy && adminUserIds.has(grantedBy)) ||
    (epoch === 1 && grantedBy === selfUserId);
  if (!isAuthorizedGranter) return false;
  // Prevent absurd epoch-jump DoS when the bundle already has established epochs.
  if (existingEpochs.length > 0) {
    const maxExisting = Math.max(...existingEpochs);
    if (epoch > maxExisting + 50) return false;
  }
  return true;
}

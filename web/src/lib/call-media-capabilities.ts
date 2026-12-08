export const MEDIA_E2EE_PROTOCOL_VERSION = 4;

export type MediaE2EENegotiation = {
  accepted: boolean;
  enabled: boolean;
  reason?:
    | "peer_requires_unsupported_version"
    | "peer_requires_disabled_feature"
    | "local_browser_unsupported";
};

/**
 * Checks whether the current browser runtime supports WebRTC Encoded Transform
 * (standard RTCRtpScriptTransform or Chromium legacy createEncodedStreams).
 */
export function supportsWebRTCEncodedTransform(): boolean {
  if (typeof window === "undefined") return false;
  if (typeof (window as unknown as { RTCRtpScriptTransform?: unknown }).RTCRtpScriptTransform === "function") {
    return true;
  }
  const senderProto = (window as unknown as { RTCRtpSender?: { prototype?: Record<string, unknown> } }).RTCRtpSender
    ?.prototype;
  return Boolean(senderProto && typeof senderProto.createEncodedStreams === "function");
}

/**
 * Negotiate the optional room-key media transform. Ordinary WebRTC DTLS-SRTP
 * remains enabled regardless of this result.
 */
export function negotiateMediaE2EE(
  localEnabled: boolean,
  remoteEnabled: boolean,
  remoteVersion: number,
  localSupported = true,
): MediaE2EENegotiation {
  if (!remoteEnabled) return { accepted: true, enabled: false };
  if (!localEnabled) {
    return { accepted: false, enabled: false, reason: "peer_requires_disabled_feature" };
  }
  if (!localSupported) {
    return { accepted: false, enabled: false, reason: "local_browser_unsupported" };
  }
  if (remoteVersion !== MEDIA_E2EE_PROTOCOL_VERSION) {
    return { accepted: false, enabled: false, reason: "peer_requires_unsupported_version" };
  }
  return { accepted: true, enabled: true };
}

export type IncomingMediaE2EEDecision =
  | { status: "accept"; enabled: boolean }
  | { status: "prompt_enable"; enabled: true }
  | {
      status: "reject";
      enabled: false;
      reason: "peer_requires_unsupported_version" | "local_browser_unsupported";
    };

/**
 * Evaluates an incoming P2P call offer for Media E2EE v4.
 * Unlike strict negotiateMediaE2EE, if the caller requires Media E2EE v4 and this
 * browser supports WebRTC Encoded Transform while the local toggle is off, we offer
 * a one-click accept that automatically enables Media E2EE v4 instead of rejecting.
 */
export function evaluateIncomingMediaE2EE(
  localEnabled: boolean,
  remoteEnabled: boolean,
  remoteVersion: number,
  localSupported = true,
): IncomingMediaE2EEDecision {
  if (!remoteEnabled) return { status: "accept", enabled: false };
  if (!localSupported) {
    return { status: "reject", enabled: false, reason: "local_browser_unsupported" };
  }
  if (remoteVersion !== MEDIA_E2EE_PROTOCOL_VERSION) {
    return { status: "reject", enabled: false, reason: "peer_requires_unsupported_version" };
  }
  if (!localEnabled) {
    return { status: "prompt_enable", enabled: true };
  }
  return { status: "accept", enabled: true };
}

export function describeMediaE2EERejection(reason?: MediaE2EENegotiation["reason"]): string {
  switch (reason) {
    case "local_browser_unsupported":
      return "Входящий звонок требует Media E2EE v4, но этот браузер не поддерживает WebRTC Encoded Transform.";
    case "peer_requires_unsupported_version":
      return "Входящий звонок требует несовместимую версию Media E2EE.";
    case "peer_requires_disabled_feature":
    default:
      return "Входящий звонок требует дополнительное E2EE v4, которое этот клиент не включил или не поддерживает.";
  }
}

export function mediaE2EEAgreementMatches(
  requested: boolean,
  remoteEnabled: boolean,
  remoteVersion: number,
): boolean {
  const negotiated = negotiateMediaE2EE(requested, remoteEnabled, remoteVersion);
  return negotiated.accepted && negotiated.enabled === requested;
}


const MEDIA_E2EE_VIDEO_PRIMARY_CODECS = new Set(["video/vp8"]);
const MEDIA_E2EE_VIDEO_REPAIR_CODECS = new Set([
  "video/rtx",
  "video/red",
  "video/ulpfec",
  "video/flexfec-03",
]);

/**
 * Return only video codecs understood by the v4 frame transform, retaining
 * the matching WebRTC repair-codec families so E2EE does not disable RTX/FEC.
 */
export function getMediaE2EEVideoCodecPreferences(
  codecs: readonly RTCRtpCodec[] | null | undefined,
): RTCRtpCodec[] {
  if (!codecs) return [];
  const primary = codecs.filter((codec) =>
    MEDIA_E2EE_VIDEO_PRIMARY_CODECS.has(codec.mimeType.toLowerCase()),
  );
  if (primary.length === 0) return [];
  const repair = codecs.filter((codec) =>
    MEDIA_E2EE_VIDEO_REPAIR_CODECS.has(codec.mimeType.toLowerCase()),
  );
  return [...primary, ...repair];
}

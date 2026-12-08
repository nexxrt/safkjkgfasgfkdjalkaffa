import { describe, expect, it } from "vitest";
import {
  MEDIA_E2EE_PROTOCOL_VERSION,
  evaluateIncomingMediaE2EE,
  mediaE2EEAgreementMatches,
  negotiateMediaE2EE,
  getMediaE2EEVideoCodecPreferences,
} from "./call-media-capabilities";

describe("optional media E2EE negotiation", () => {
  it("enables v4 only when both peers explicitly support and request it", () => {
    expect(negotiateMediaE2EE(true, true, MEDIA_E2EE_PROTOCOL_VERSION)).toEqual({
      accepted: true,
      enabled: true,
    });
    expect(mediaE2EEAgreementMatches(true, true, MEDIA_E2EE_PROTOCOL_VERSION)).toBe(true);
  });

  it("keeps ordinary DTLS-SRTP calls interoperable when the remote peer does not request the extra transform", () => {
    expect(negotiateMediaE2EE(true, false, 0)).toEqual({ accepted: true, enabled: false });
    expect(negotiateMediaE2EE(false, false, 0)).toEqual({ accepted: true, enabled: false });
    expect(mediaE2EEAgreementMatches(false, false, 0)).toBe(true);
    expect(mediaE2EEAgreementMatches(true, false, 0)).toBe(false);
  });

  it("rejects peers that request the transform when local support is disabled", () => {
    expect(negotiateMediaE2EE(false, true, MEDIA_E2EE_PROTOCOL_VERSION)).toEqual({
      accepted: false,
      enabled: false,
      reason: "peer_requires_disabled_feature",
    });
  });

  it("rejects unknown protocol versions instead of attempting incompatible decryption", () => {
    expect(negotiateMediaE2EE(true, true, MEDIA_E2EE_PROTOCOL_VERSION - 1)).toEqual({
      accepted: false,
      enabled: false,
      reason: "peer_requires_unsupported_version",
    });
    expect(mediaE2EEAgreementMatches(true, true, MEDIA_E2EE_PROTOCOL_VERSION + 1)).toBe(false);
  });
});


describe("media E2EE codec negotiation", () => {
  it("restricts video to the supported VP8 transform while retaining repair codecs", () => {
    const codecs = [
      { mimeType: "video/VP8", clockRate: 90_000 },
      { mimeType: "video/rtx", clockRate: 90_000 },
      { mimeType: "video/H264", clockRate: 90_000 },
      { mimeType: "video/red", clockRate: 90_000 },
      { mimeType: "video/ulpfec", clockRate: 90_000 },
      { mimeType: "audio/opus", clockRate: 48_000, channels: 2 },
    ] as RTCRtpCodec[];

    expect(getMediaE2EEVideoCodecPreferences(codecs).map((codec) => codec.mimeType)).toEqual([
      "video/VP8",
      "video/rtx",
      "video/red",
      "video/ulpfec",
    ]);
  });

  it("rejects E2EE video negotiation when VP8 is unavailable", () => {
    expect(getMediaE2EEVideoCodecPreferences([
      { mimeType: "video/H264", clockRate: 90_000 },
      { mimeType: "video/VP9", clockRate: 90_000 },
    ] as RTCRtpCodec[])).toEqual([]);
  });
});

describe("incoming P2P Media E2EE auto-enable evaluation", () => {
  it("prompts one-click auto-enable when caller requires E2EE v4 and browser supports Encoded Transform", () => {
    expect(evaluateIncomingMediaE2EE(false, true, MEDIA_E2EE_PROTOCOL_VERSION, true)).toEqual({
      status: "prompt_enable",
      enabled: true,
    });
  });

  it("still rejects when browser lacks Encoded Transform or protocol version mismatches", () => {
    expect(evaluateIncomingMediaE2EE(false, true, MEDIA_E2EE_PROTOCOL_VERSION, false)).toEqual({
      status: "reject",
      enabled: false,
      reason: "local_browser_unsupported",
    });
    expect(evaluateIncomingMediaE2EE(false, true, MEDIA_E2EE_PROTOCOL_VERSION + 1, true)).toEqual({
      status: "reject",
      enabled: false,
      reason: "peer_requires_unsupported_version",
    });
  });

  it("accepts immediately when both enable E2EE v4 or caller does not request E2EE", () => {
    expect(evaluateIncomingMediaE2EE(true, true, MEDIA_E2EE_PROTOCOL_VERSION, true)).toEqual({
      status: "accept",
      enabled: true,
    });
    expect(evaluateIncomingMediaE2EE(false, false, 0, false)).toEqual({
      status: "accept",
      enabled: false,
    });
  });
});

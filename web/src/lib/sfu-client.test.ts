import { describe, expect, it } from "vitest";
import {
  buildSfuRoomId,
  selectCallTopology,
  shouldArmMediaE2EEWatchdog,
  shouldFailClosedMediaE2EEWatchdog,
} from "./sfu-client";

describe("sfu-client topology selection", () => {
  it("keeps 2-4 participants in P2P mesh and escalates 5+ to SFU when enabled", () => {
    expect(selectCallTopology(2, true)).toBe("p2p-mesh");
    expect(selectCallTopology(4, true)).toBe("p2p-mesh");
    expect(selectCallTopology(5, true)).toBe("sfu");
    expect(selectCallTopology(10, true)).toBe("sfu");
    expect(selectCallTopology(8, false)).toBe("p2p-mesh");
  });

  it("sanitizes SFU room identifiers safely", () => {
    expect(buildSfuRoomId("general")).toBe("room_general");
    expect(buildSfuRoomId("../bad room!")).toBe("room____bad_room_");
  });
});

describe("Media E2EE v4 30s watchdog gating", () => {
  it("does not arm before ICE reaches connected/completed", () => {
    expect(shouldArmMediaE2EEWatchdog("connected", true, "new")).toBe(false);
    expect(shouldArmMediaE2EEWatchdog("connected", true, "checking")).toBe(false);
    expect(shouldArmMediaE2EEWatchdog("connected", true, "disconnected")).toBe(false);
    expect(shouldArmMediaE2EEWatchdog("connected", false, "connected")).toBe(false);
    expect(shouldArmMediaE2EEWatchdog("connected", true, "connected")).toBe(true);
    expect(shouldArmMediaE2EEWatchdog("connected", true, "completed")).toBe(true);
  });

  it("keeps solo and muted voice rooms alive when key is installed", () => {
    // Solo speaker with mic enabled & encoding verified, no remote streams
    expect(
      shouldFailClosedMediaE2EEWatchdog({
        callStatus: "connected",
        mediaE2EEEnabled: true,
        iceState: "connected",
        keyReady: true,
        encodeFrameReady: true,
        decodeFrameReady: false,
        hasEnabledLocalTrack: true,
        remoteStreamCount: 0,
        inboundAudioPackets: 0,
      }),
    ).toBe(false);

    // Muted listener in solo room (no enabled local track, no remote packets)
    expect(
      shouldFailClosedMediaE2EEWatchdog({
        callStatus: "connected",
        mediaE2EEEnabled: true,
        iceState: "connected",
        keyReady: true,
        encodeFrameReady: false,
        decodeFrameReady: false,
        hasEnabledLocalTrack: false,
        remoteStreamCount: 0,
        inboundAudioPackets: 0,
      }),
    ).toBe(false);
  });

  it("fails closed when key is missing or active media is not verified encrypted/decrypted", () => {
    // Key never confirmed ready
    expect(
      shouldFailClosedMediaE2EEWatchdog({
        callStatus: "connected",
        mediaE2EEEnabled: true,
        iceState: "connected",
        keyReady: false,
        encodeFrameReady: true,
        decodeFrameReady: true,
        hasEnabledLocalTrack: true,
        remoteStreamCount: 1,
        inboundAudioPackets: 50,
      }),
    ).toBe(true);

    // Active local mic never produced an encrypted frame
    expect(
      shouldFailClosedMediaE2EEWatchdog({
        callStatus: "connected",
        mediaE2EEEnabled: true,
        iceState: "connected",
        keyReady: true,
        encodeFrameReady: false,
        decodeFrameReady: true,
        hasEnabledLocalTrack: true,
        remoteStreamCount: 1,
        inboundAudioPackets: 50,
      }),
    ).toBe(true);

    // Inbound RTP packets arriving from peer but never decrypted (e.g., plaintext mismatch or wrong key)
    expect(
      shouldFailClosedMediaE2EEWatchdog({
        callStatus: "connected",
        mediaE2EEEnabled: true,
        iceState: "completed",
        keyReady: true,
        encodeFrameReady: true,
        decodeFrameReady: false,
        hasEnabledLocalTrack: true,
        remoteStreamCount: 1,
        inboundAudioPackets: 120,
      }),
    ).toBe(true);
  });
});

import { describe, expect, it } from "vitest";
import {
  MediaTrackReplacementError,
  replaceMediaTrackAcrossPeerConnections,
  type MediaPeerConnection,
  type MediaTrackSender,
} from "./media-track-replacement";

function makeTrack(id: string): MediaStreamTrack {
  return { id, kind: "audio", readyState: "live" } as MediaStreamTrack;
}

function makeSender(
  initialTrack: MediaStreamTrack,
  options: {
    failOnTrack?: MediaStreamTrack;
    failRollback?: boolean;
  } = {},
): MediaTrackSender {
  let track: MediaStreamTrack | null = initialTrack;

  return {
    get track() {
      return track;
    },
    async replaceTrack(nextTrack) {
      if (nextTrack === options.failOnTrack || (options.failRollback && nextTrack === initialTrack)) {
        throw new Error("replaceTrack rejected");
      }
      track = nextTrack;
    },
  };
}

function makePeer(
  senders: MediaTrackSender[],
  connectionState: RTCPeerConnectionState = "connected",
): MediaPeerConnection {
  return { connectionState, getSenders: () => senders };
}

describe("replaceMediaTrackAcrossPeerConnections", () => {
  it("replaces a shared local track on the main and every mesh peer sender", async () => {
    const previous = makeTrack("old-mic");
    const replacement = makeTrack("new-mic");
    const mainSender = makeSender(previous);
    const peerOneSender = makeSender(previous);
    const peerTwoSender = makeSender(previous);
    const main = makePeer([mainSender]);
    const peerOne = makePeer([peerOneSender]);
    const peerTwo = makePeer([peerTwoSender]);

    const replaced = await replaceMediaTrackAcrossPeerConnections(
      [main, peerOne, peerTwo, peerOne],
      [previous],
      replacement,
    );

    expect(replaced).toBe(3);
    expect(mainSender.track).toBe(replacement);
    expect(peerOneSender.track).toBe(replacement);
    expect(peerTwoSender.track).toBe(replacement);
  });

  it("replaces multiple live tracks left by a partially recovered prior switch", async () => {
    const previousOne = makeTrack("old-mic-one");
    const previousTwo = makeTrack("old-mic-two");
    const replacement = makeTrack("new-mic");
    const firstSender = makeSender(previousOne);
    const secondSender = makeSender(previousTwo);

    const replaced = await replaceMediaTrackAcrossPeerConnections(
      [makePeer([firstSender]), makePeer([secondSender])],
      [previousOne, previousTwo],
      replacement,
    );

    expect(replaced).toBe(2);
    expect(firstSender.track).toBe(replacement);
    expect(secondSender.track).toBe(replacement);
  });

  it("skips closed connections and senders that no longer reference an old track", async () => {
    const previous = makeTrack("old-mic");
    const replacement = makeTrack("new-mic");
    const activeSender = makeSender(previous);
    const closedSender = makeSender(previous);
    const staleSender = makeSender(makeTrack("different-mic"));

    const replaced = await replaceMediaTrackAcrossPeerConnections(
      [makePeer([activeSender]), makePeer([closedSender], "closed"), makePeer([staleSender])],
      [previous],
      replacement,
    );

    expect(replaced).toBe(1);
    expect(activeSender.track).toBe(replacement);
    expect(closedSender.track).toBe(previous);
    expect(staleSender.track?.id).toBe("different-mic");
  });

  it("rolls back already-replaced senders when a later peer rejects", async () => {
    const previous = makeTrack("old-mic");
    const replacement = makeTrack("new-mic");
    const mainSender = makeSender(previous);
    const failingSender = makeSender(previous, { failOnTrack: replacement });

    await expect(
      replaceMediaTrackAcrossPeerConnections(
        [makePeer([mainSender]), makePeer([failingSender])],
        [previous],
        replacement,
      ),
    ).rejects.toThrow("replaceTrack rejected");

    expect(mainSender.track).toBe(previous);
    expect(failingSender.track).toBe(previous);
  });

  it("signals when rollback fails and the replacement track is still in use", async () => {
    const previous = makeTrack("old-mic");
    const replacement = makeTrack("new-mic");
    const partiallyReplacedSender = makeSender(previous, { failRollback: true });
    const failingSender = makeSender(previous, { failOnTrack: replacement });

    await expect(
      replaceMediaTrackAcrossPeerConnections(
        [makePeer([partiallyReplacedSender]), makePeer([failingSender])],
        [previous],
        replacement,
      ),
    ).rejects.toBeInstanceOf(MediaTrackReplacementError);

    expect(partiallyReplacedSender.track).toBe(replacement);
    expect(failingSender.track).toBe(previous);
  });

  it("returns zero when no active sender references a previous track", async () => {
    const previous = makeTrack("old-mic");
    const replacement = makeTrack("new-mic");
    const sender = makeSender(makeTrack("other-mic"));

    await expect(
      replaceMediaTrackAcrossPeerConnections([makePeer([sender])], [previous], replacement),
    ).resolves.toBe(0);
    expect(sender.track?.id).toBe("other-mic");
  });
});

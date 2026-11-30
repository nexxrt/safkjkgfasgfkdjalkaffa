export interface MediaTrackSender {
  readonly track: MediaStreamTrack | null;
  replaceTrack(track: MediaStreamTrack | null): Promise<void>;
}

export interface MediaPeerConnection {
  readonly connectionState: RTCPeerConnectionState;
  getSenders(): readonly MediaTrackSender[];
}

interface ReplacementEntry {
  peerConnection: MediaPeerConnection;
  sender: MediaTrackSender;
  previousTrack: MediaStreamTrack;
}

/**
 * A failure that could not be fully rolled back. The replacement track may
 * still be referenced by one or more live senders and therefore must not be
 * stopped by the caller.
 */
export class MediaTrackReplacementError extends Error {
  constructor(
    readonly originalError: unknown,
    readonly rollbackErrors: readonly unknown[],
  ) {
    super("Media track replacement failed and at least one peer sender could not be restored.");
    this.name = "MediaTrackReplacementError";
  }
}

/**
 * Replaces a local track on every active mesh peer connection. If one sender
 * rejects the replacement, already-updated senders are rolled back before the
 * error is returned. A zero result means no live sender still referenced any
 * of the supplied previous tracks.
 */
export async function replaceMediaTrackAcrossPeerConnections(
  peerConnections: readonly MediaPeerConnection[],
  previousTracks: readonly MediaStreamTrack[],
  replacementTrack: MediaStreamTrack,
): Promise<number> {
  const previousTrackSet = new Set(previousTracks);
  if (previousTrackSet.size === 0) return 0;

  const seenConnections = new Set<MediaPeerConnection>();
  const entries: ReplacementEntry[] = [];

  for (const peerConnection of peerConnections) {
    if (seenConnections.has(peerConnection) || peerConnection.connectionState === "closed") {
      continue;
    }
    seenConnections.add(peerConnection);

    for (const sender of peerConnection.getSenders()) {
      const previousTrack = sender.track;
      if (previousTrack && previousTrackSet.has(previousTrack)) {
        entries.push({ peerConnection, sender, previousTrack });
      }
    }
  }

  if (entries.length === 0) return 0;

  const replaced: ReplacementEntry[] = [];

  try {
    for (const entry of entries) {
      if (entry.peerConnection.connectionState === "closed") continue;

      const previousTrack = entry.sender.track;
      if (!previousTrack || !previousTrackSet.has(previousTrack)) continue;

      try {
        await entry.sender.replaceTrack(replacementTrack);
      } catch (error) {
        // A rejecting implementation should leave sender.track unchanged, but
        // account for implementations that update it before rejecting.
        if (entry.sender.track === replacementTrack) {
          replaced.push({ ...entry, previousTrack });
        }
        throw error;
      }

      if (entry.sender.track !== replacementTrack) {
        throw new Error("RTCRtpSender.replaceTrack resolved without replacing the sender track.");
      }
      replaced.push({ ...entry, previousTrack });
    }
  } catch (error) {
    const rollbackErrors: unknown[] = [];

    for (const entry of replaced.reverse()) {
      if (
        entry.peerConnection.connectionState === "closed" ||
        entry.sender.track !== replacementTrack
      ) {
        continue;
      }

      try {
        await entry.sender.replaceTrack(entry.previousTrack);
      } catch (rollbackError) {
        rollbackErrors.push(rollbackError);
      }
    }

    const replacementStillInUse = entries.some(
      ({ peerConnection, sender }) =>
        peerConnection.connectionState !== "closed" && sender.track === replacementTrack,
    );

    if (replacementStillInUse) {
      throw new MediaTrackReplacementError(error, rollbackErrors);
    }
    throw error;
  }

  return replaced.length;
}

import {
  buildVideoCaptureConstraints,
  getCameraMaxBitrate,
  getVideoDimensions,
} from "@/lib/media-quality";
import { getMediaE2EEVideoCodecPreferences } from "@/lib/call-media-capabilities";
import { replaceMediaTrackAcrossPeerConnections } from "@/lib/media-track-replacement";

const ROOM_KEY = Uint8Array.from({ length: 32 }, (_, index) => index + 1);
const WRONG_ROOM_KEY = Uint8Array.from({ length: 32 }, (_, index) => 255 - index);
const TIMEOUT_MS = 15_000;
const REQUIRED_VIDEO_FRAMES = 30;

type E2EEWorkerMessage = {
  kind?: string;
  requestId?: string;
  operation?: "encode" | "decode";
  frameType?: string | null;
  frameBytes?: number | null;
  mimeType?: string | null;
  code?: string;
  fatal?: boolean;
};

type PeerRun = {
  senderPc: RTCPeerConnection;
  receiverPc: RTCPeerConnection;
  senderWorker: Worker;
  receiverWorker: Worker;
  senderMessages: E2EEWorkerMessage[];
  receiverMessages: E2EEWorkerMessage[];
  remoteStream: MediaStream;
  video: HTMLVideoElement;
  remoteTrackCount: number;
  videoMaxBitrate: number;
  transformApi: string;
  codecPreferences: string[];
};

function assert(condition: unknown, message: string): asserts condition {
  if (!condition) throw new Error(message);
}

function waitForKey(worker: Worker, requestId: string, key: Uint8Array): Promise<void> {
  return new Promise((resolve, reject) => {
    const timeout = window.setTimeout(() => {
      worker.removeEventListener("message", onMessage);
      worker.removeEventListener("error", onError);
      reject(new Error(`Media E2EE worker did not accept ${requestId}`));
    }, 5_000);
    const onError = (event: ErrorEvent) => {
      window.clearTimeout(timeout);
      worker.removeEventListener("message", onMessage);
      worker.removeEventListener("error", onError);
      reject(new Error(`Media E2EE worker failed to load: ${event.message}`));
    };
    const onMessage = (event: MessageEvent<E2EEWorkerMessage>) => {
      const message = event.data;
      if (message.requestId !== requestId) return;
      if (message.kind === "keyReady") {
        window.clearTimeout(timeout);
        worker.removeEventListener("message", onMessage);
        worker.removeEventListener("error", onError);
        resolve();
      } else if (message.kind === "transformError" && message.fatal) {
        window.clearTimeout(timeout);
        worker.removeEventListener("message", onMessage);
        worker.removeEventListener("error", onError);
        reject(new Error(`Media E2EE key setup failed: ${message.code ?? "unknown"}`));
      }
    };
    worker.addEventListener("message", onMessage);
    worker.addEventListener("error", onError);
    worker.postMessage({ kind: "setKey", keyBytes: Array.from(key), requestId });
  });
}

function attachTransform(target: RTCRtpSender | RTCRtpReceiver, worker: Worker, operation: "encode" | "decode") {
  const scriptTransform = (window as unknown as { RTCRtpScriptTransform?: new (worker: Worker, options: unknown) => unknown }).RTCRtpScriptTransform;
  if (typeof scriptTransform === "function") {
    (target as unknown as { transform: unknown }).transform = new scriptTransform(worker, { operation });
    return "RTCRtpScriptTransform";
  }
  const legacy = target as RTCRtpSender & {
    createEncodedStreams?: () => { readable: ReadableStream; writable: WritableStream };
  };
  assert(typeof legacy.createEncodedStreams === "function", "Browser has no supported WebRTC Encoded Transform API");
  const { readable, writable } = legacy.createEncodedStreams();
  worker.postMessage({ operation, readable, writable }, [readable, writable] as unknown as Transferable[]);
  return "createEncodedStreams";
}

async function waitForIceGathering(pc: RTCPeerConnection): Promise<void> {
  if (pc.iceGatheringState === "complete") return;
  await new Promise<void>((resolve, reject) => {
    const timeout = window.setTimeout(() => {
      pc.removeEventListener("icegatheringstatechange", onChange);
      reject(new Error("ICE gathering timed out"));
    }, TIMEOUT_MS);
    const onChange = () => {
      if (pc.iceGatheringState !== "complete") return;
      window.clearTimeout(timeout);
      pc.removeEventListener("icegatheringstatechange", onChange);
      resolve();
    };
    pc.addEventListener("icegatheringstatechange", onChange);
  });
}

async function negotiate(offerer: RTCPeerConnection, answerer: RTCPeerConnection, mediaE2EE: boolean): Promise<void> {
  const offer = await offerer.createOffer();
  await offerer.setLocalDescription(offer);
  await waitForIceGathering(offerer);
  await answerer.setRemoteDescription(offerer.localDescription!);
  if (mediaE2EE) {
    const codecs = getMediaE2EEVideoCodecPreferences(RTCRtpSender.getCapabilities("video")?.codecs);
    assert(codecs.some((codec) => codec.mimeType.toLowerCase() === "video/vp8"), "Answerer has no supported VP8 codec");
    const videoTransceivers = answerer.getTransceivers().filter((transceiver) => transceiver.receiver.track.kind === "video");
    assert(videoTransceivers.length > 0, "Answerer did not create the expected receive-only video transceiver");
    for (const transceiver of videoTransceivers) {
      assert(typeof transceiver.setCodecPreferences === "function", "Answerer cannot set video codec preferences");
      transceiver.setCodecPreferences(codecs);
    }
  }
  const answer = await answerer.createAnswer();
  await answerer.setLocalDescription(answer);
  await waitForIceGathering(answerer);
  await offerer.setRemoteDescription(answerer.localDescription!);
}

function videoFrameCount(stats: RTCStatsReport, direction: "inbound" | "outbound"): number {
  let count = 0;
  for (const report of stats.values()) {
    const mediaKind = report.kind ?? report.mediaType;
    if (report.type === `${direction}-rtp` && mediaKind === "video") {
      count = Math.max(
        count,
        Number(direction === "inbound" ? report.framesDecoded ?? 0 : report.framesEncoded ?? 0),
      );
    }
  }
  return count;
}

async function waitForSuccessfulVideo(
  senderPc: RTCPeerConnection,
  receiverPc: RTCPeerConnection,
  video: HTMLVideoElement,
  senderMessages: E2EEWorkerMessage[],
  receiverMessages: E2EEWorkerMessage[],
  remoteTrackCount: number,
) {
  const deadline = performance.now() + TIMEOUT_MS;
  let framesEncoded = 0;
  let framesDecoded = 0;
  let audioPacketsSent = 0;
  let audioPacketsReceived = 0;
  let negotiatedCodec = "unknown";
  let lastSenderReports: unknown[] = [];
  let lastReceiverReports: unknown[] = [];
  while (performance.now() < deadline) {
    const [senderStats, receiverStats] = await Promise.all([senderPc.getStats(), receiverPc.getStats()]);
    framesEncoded = videoFrameCount(senderStats, "outbound");
    framesDecoded = videoFrameCount(receiverStats, "inbound");
    audioPacketsSent = Math.max(0, ...[...senderStats.values()]
      .filter((report) => report.type === "outbound-rtp" && (report.kind ?? report.mediaType) === "audio")
      .map((report) => Number(report.packetsSent ?? 0)));
    audioPacketsReceived = Math.max(0, ...[...receiverStats.values()]
      .filter((report) => report.type === "inbound-rtp" && (report.kind ?? report.mediaType) === "audio")
      .map((report) => Number(report.packetsReceived ?? 0)));
    const outboundVideoReport = [...senderStats.values()].find((report) => report.type === "outbound-rtp" && (report.kind ?? report.mediaType) === "video");
    negotiatedCodec = outboundVideoReport?.codecId
      ? String(senderStats.get(outboundVideoReport.codecId)?.mimeType ?? "unknown")
      : "unknown";
    lastSenderReports = [...senderStats.values()]
      .filter((report) => report.type === "outbound-rtp" && (report.kind ?? report.mediaType) === "video")
      .map((report) => ({ id: report.id, bytesSent: report.bytesSent, packetsSent: report.packetsSent, framesEncoded: report.framesEncoded, codecId: report.codecId, mid: report.mid }));
    lastReceiverReports = [...receiverStats.values()]
      .filter((report) => report.type === "inbound-rtp" && (report.kind ?? report.mediaType) === "video")
      .map((report) => ({ id: report.id, bytesReceived: report.bytesReceived, packetsReceived: report.packetsReceived, framesReceived: report.framesReceived, framesDecoded: report.framesDecoded, codecId: report.codecId, mid: report.mid, trackIdentifier: report.trackIdentifier }));
    if (video.videoWidth > 0 && video.videoHeight > 0 &&
        framesEncoded >= REQUIRED_VIDEO_FRAMES && framesDecoded >= REQUIRED_VIDEO_FRAMES &&
        audioPacketsSent > 0 && audioPacketsReceived > 0 && negotiatedCodec.toLowerCase() === "video/vp8") {
      return { framesEncoded, framesDecoded, audioPacketsSent, audioPacketsReceived, codec: negotiatedCodec, width: video.videoWidth, height: video.videoHeight };
    }
    await new Promise((resolve) => window.setTimeout(resolve, 100));
  }
  throw new Error(`E2EE media did not pass: codec=${negotiatedCodec}, encoded=${framesEncoded}, decoded=${framesDecoded}, audioPackets=${audioPacketsSent}/${audioPacketsReceived}, dimensions=${video.videoWidth}x${video.videoHeight}, remoteTracks=${remoteTrackCount}, connection=${senderPc.connectionState}/${receiverPc.connectionState}, ice=${senderPc.iceConnectionState}/${receiverPc.iceConnectionState}, outbound=${JSON.stringify(lastSenderReports)}, inbound=${JSON.stringify(lastReceiverReports)}, senderErrors=${JSON.stringify(senderMessages)}, receiverErrors=${JSON.stringify(receiverMessages)}`);
}

async function waitForPersistentDecryptFailure(messages: E2EEWorkerMessage[]): Promise<void> {
  const deadline = performance.now() + TIMEOUT_MS;
  while (performance.now() < deadline) {
    if (messages.some((message) => message.kind === "transformError" &&
        message.code === "media_decrypt_failed_persistent" && message.fatal === true)) return;
    await new Promise((resolve) => window.setTimeout(resolve, 100));
  }
  throw new Error("Wrong-key receiver did not fail closed after repeated authentication failures");
}

async function createE2EEPeerRun(localStream: MediaStream, receiverKey: Uint8Array): Promise<PeerRun> {
  const senderWorker = new Worker("/e2ee-worker.js");
  const receiverWorker = new Worker("/e2ee-worker.js");
  const senderMessages: E2EEWorkerMessage[] = [];
  const receiverMessages: E2EEWorkerMessage[] = [];
  senderWorker.addEventListener("message", (event: MessageEvent<E2EEWorkerMessage>) => senderMessages.push(event.data));
  receiverWorker.addEventListener("message", (event: MessageEvent<E2EEWorkerMessage>) => receiverMessages.push(event.data));
  await Promise.all([
    waitForKey(senderWorker, "media-sender-key", ROOM_KEY),
    waitForKey(receiverWorker, "media-receiver-key", receiverKey),
  ]);

  const rtcConfig = { iceServers: [], encodedInsertableStreams: true } as RTCConfiguration;
  const senderPc = new RTCPeerConnection(rtcConfig);
  const receiverPc = new RTCPeerConnection(rtcConfig);
  const remoteStream = new MediaStream();
  const video = document.createElement("video");
  video.autoplay = true;
  video.muted = true;
  video.playsInline = true;
  video.srcObject = remoteStream;
  document.body.append(video);
  let remoteTrackCount = 0;

  try {
    const audioSender = senderPc.addTrack(localStream.getAudioTracks()[0], localStream);
    const videoSender = senderPc.addTrack(localStream.getVideoTracks()[0], localStream);
    const videoCodecPreferences = getMediaE2EEVideoCodecPreferences(
      RTCRtpSender.getCapabilities("video")?.codecs,
    );
    assert(videoCodecPreferences.some((codec) => codec.mimeType.toLowerCase() === "video/vp8"), "Browser has no VP8 capability for the v4 media E2EE transform");
    const videoTransceiver = senderPc.getTransceivers().find((transceiver) => transceiver.sender === videoSender);
    assert(videoTransceiver && typeof videoTransceiver.setCodecPreferences === "function", "Browser cannot restrict media E2EE to VP8");
    videoTransceiver.setCodecPreferences(videoCodecPreferences);
    const videoSettings = localStream.getVideoTracks()[0].getSettings();
    const actualFrameRate = Number(videoSettings.frameRate ?? 30);
    const videoMaxBitrate = getCameraMaxBitrate("720p", actualFrameRate);
    const senderParams = videoSender.getParameters();
    if (!senderParams.encodings?.length) senderParams.encodings = [{}];
    senderParams.encodings[0].maxBitrate = videoMaxBitrate;
    senderParams.encodings[0].maxFramerate = 60;
    senderParams.degradationPreference = "maintain-framerate";
    try {
      await videoSender.setParameters(senderParams);
    } catch {
      const fallback = videoSender.getParameters();
      if (!fallback.encodings?.length) fallback.encodings = [{}];
      fallback.encodings[0].maxBitrate = videoMaxBitrate;
      await videoSender.setParameters(fallback);
    }
    const senderTransform = attachTransform(audioSender, senderWorker, "encode");
    attachTransform(videoSender, senderWorker, "encode");

    receiverPc.ontrack = (event) => {
      remoteTrackCount++;
      attachTransform(event.receiver, receiverWorker, "decode");
      if (!remoteStream.getTracks().some((track) => track.id === event.track.id)) {
        remoteStream.addTrack(event.track);
      }
    };

    await negotiate(senderPc, receiverPc, true);
    // Playback may remain pending until the first decodable frame arrives. Do not
    // block the test harness here: the RTP stats loop below owns the bounded
    // frame-delivery assertion and reports encoded/decoded counts on failure.
    void video.play().catch(() => undefined);
    return {
      senderPc,
      receiverPc,
      senderWorker,
      receiverWorker,
      senderMessages,
      receiverMessages,
      remoteStream,
      video,
      get remoteTrackCount() { return remoteTrackCount; },
      videoMaxBitrate,
      transformApi: senderTransform,
      codecPreferences: videoCodecPreferences.map((codec) => codec.mimeType),
    };
  } catch (error) {
    senderPc.close();
    receiverPc.close();
    senderWorker.terminate();
    receiverWorker.terminate();
    for (const track of remoteStream.getTracks()) track.stop();
    video.remove();
    throw error;
  }
}

function cleanupPeerRun(run: PeerRun): void {
  run.senderPc.close();
  run.receiverPc.close();
  run.senderWorker.terminate();
  run.receiverWorker.terminate();
  for (const track of run.remoteStream.getTracks()) track.stop();
  run.video.remove();
}

async function verifyMeshTrackReplacement(localStream: MediaStream) {
  const replacementStream = await navigator.mediaDevices.getUserMedia({ audio: true, video: true });
  const previousAudioTrack = localStream.getAudioTracks()[0];
  const previousVideoTrack = localStream.getVideoTracks()[0];
  const replacementAudioTrack = replacementStream.getAudioTracks()[0];
  const replacementVideoTrack = replacementStream.getVideoTracks()[0];
  assert(previousAudioTrack && previousVideoTrack, "Initial fake media stream is incomplete");
  assert(replacementAudioTrack && replacementVideoTrack, "Replacement fake media stream is incomplete");
  assert(previousAudioTrack !== replacementAudioTrack, "Fake microphone capture did not create a new track");
  assert(previousVideoTrack !== replacementVideoTrack, "Fake camera capture did not create a new track");

  const peerConnections = [
    new RTCPeerConnection({ iceServers: [] }),
    new RTCPeerConnection({ iceServers: [] }),
  ];

  try {
    for (const peerConnection of peerConnections) {
      peerConnection.addTrack(previousAudioTrack, localStream);
      peerConnection.addTrack(previousVideoTrack, localStream);
    }

    const audioSendersReplaced = await replaceMediaTrackAcrossPeerConnections(
      peerConnections,
      [previousAudioTrack],
      replacementAudioTrack,
    );
    const videoSendersReplaced = await replaceMediaTrackAcrossPeerConnections(
      peerConnections,
      [previousVideoTrack],
      replacementVideoTrack,
    );

    assert(audioSendersReplaced === 2, `Expected to replace two microphone senders, got ${audioSendersReplaced}`);
    assert(videoSendersReplaced === 2, `Expected to replace two camera senders, got ${videoSendersReplaced}`);
    for (const peerConnection of peerConnections) {
      const senders = peerConnection.getSenders();
      assert(senders.some((sender) => sender.track === replacementAudioTrack), "A mesh peer retained the old microphone track");
      assert(senders.some((sender) => sender.track === replacementVideoTrack), "A mesh peer retained the old camera track");
      assert(peerConnection.signalingState === "stable", "replaceTrack unexpectedly required SDP renegotiation");
    }

    return { peerConnections: peerConnections.length, audioSendersReplaced, videoSendersReplaced, renegotiationRequired: false };
  } finally {
    for (const peerConnection of peerConnections) peerConnection.close();
    for (const track of replacementStream.getTracks()) track.stop();
  }
}

async function runMediaQualityE2E() {
  const requestedDimensions = getVideoDimensions("720p");
  const captureConstraints = buildVideoCaptureConstraints("720p", 60);
  const localStream = await navigator.mediaDevices.getUserMedia({ audio: true, video: captureConstraints });
  const videoTrack = localStream.getVideoTracks()[0];
  const audioTrack = localStream.getAudioTracks()[0];
  assert(videoTrack, "Fake capture did not provide a video track");
  assert(audioTrack, "Fake capture did not provide an audio track");
  const meshTrackReplacement = await verifyMeshTrackReplacement(localStream);
  const actualSettings = videoTrack.getSettings();
  const actualCapture = {
    width: Number(actualSettings.width ?? requestedDimensions.width),
    height: Number(actualSettings.height ?? requestedDimensions.height),
    frameRate: Number(actualSettings.frameRate ?? 30),
  };

  let successfulRun: PeerRun | null = null;
  let wrongKeyRun: PeerRun | null = null;
  try {
    successfulRun = await createE2EEPeerRun(localStream, ROOM_KEY);
    const successfulStats = await waitForSuccessfulVideo(
      successfulRun.senderPc,
      successfulRun.receiverPc,
      successfulRun.video,
      successfulRun.senderMessages,
      successfulRun.receiverMessages,
      successfulRun.remoteTrackCount,
    );
    assert(successfulRun.remoteTrackCount >= 2, `Expected audio and video tracks, got ${successfulRun.remoteTrackCount}`);
    assert(successfulRun.senderMessages.some((message) => message.kind === "firstFrameTransformed" && message.operation === "encode"), "Sender did not encrypt a real media frame");
    assert(successfulRun.receiverMessages.some((message) => message.kind === "firstFrameTransformed" && message.operation === "decode"), "Receiver did not decrypt a real media frame");

    wrongKeyRun = await createE2EEPeerRun(localStream, WRONG_ROOM_KEY);
    await waitForPersistentDecryptFailure(wrongKeyRun.receiverMessages);
    const wrongKeyStats = await wrongKeyRun.receiverPc.getStats();
    const wrongKeyDecodedFrames = videoFrameCount(wrongKeyStats, "inbound");
    assert(wrongKeyDecodedFrames === 0, `Wrong-key receiver decoded ${wrongKeyDecodedFrames} plaintext video frames`);

    return {
      meshTrackReplacement,
      capture: {
        requested: { width: requestedDimensions.width, height: requestedDimensions.height, frameRate: 60 },
        actual: actualCapture,
      },
      sender: {
        maxBitrateBps: successfulRun.videoMaxBitrate,
        framesEncoded: successfulStats.framesEncoded,
        audioPacketsSent: successfulStats.audioPacketsSent,
        codec: successfulStats.codec,
      },
      receiver: {
        framesDecoded: successfulStats.framesDecoded,
        audioPacketsReceived: successfulStats.audioPacketsReceived,
        width: successfulStats.width,
        height: successfulStats.height,
      },
      e2ee: {
        transformApi: successfulRun.transformApi,
        codecPreferences: successfulRun.codecPreferences,
        senderFrameEncrypted: true,
        receiverFrameDecrypted: true,
        wrongKeyFramesDecoded: wrongKeyDecodedFrames,
        wrongKeyFatal: true,
      },
      result: "passed",
    };
  } finally {
    if (successfulRun) cleanupPeerRun(successfulRun);
    if (wrongKeyRun) cleanupPeerRun(wrongKeyRun);
    for (const track of localStream.getTracks()) track.stop();
  }
}

Object.assign(window, { runMediaQualityE2E });

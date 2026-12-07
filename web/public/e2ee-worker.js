// WebRTC Encoded Transform / Insertable Streams E2EE Worker.
// Frame format v4 preserves the VP8 uncompressed data chunk so the RTP
// packetizer/depacketizer can still identify keyframes and partition bounds.
// Audio frames remain fully encrypted. Unsupported video codecs fail closed.
const FRAME_VERSION = 4;
const NONCE_BYTES = 12;
const ENVELOPE_BYTES = 1 + 1 + NONCE_BYTES;
const TAG_BYTES = 16;
const MAX_ENCODED_FRAME_BYTES = 16 * 1024 * 1024;
const MAX_COUNTER = 0xffffffff;
const MAX_CONSECUTIVE_DECRYPT_FAILURES = 30;
const VP8_FRAME_TAG_BYTES = 3;
const VP8_KEY_FRAME_HEADER_BYTES = 10;
const VP8_PARTITION_SIZE_MAX = 0x7ffff;
const VP8_ENVELOPE_OVERHEAD = ENVELOPE_BYTES + TAG_BYTES;

const MAX_KEY_RING_SIZE = 4;
const KEY_SYNC_TRIGGER_FAILURES = 5;

let cryptoKey = null;
let previousKeys = []; // Array<{ key: CryptoKey, expiresAt: number }>
let keyFingerprint = null;
let senderSalt = null;
let frameCounter = 0;
let keyReadyPromise = Promise.resolve(false);
let keyUpdateQueue = Promise.resolve(false);
let activeKeyRequestId = null;
let consecutiveDecryptFailures = 0;
let lastReportedError = '';
let statsEncodeOK = 0;
let statsEncodeErr = 0;
let statsDecodeOK = 0;
let statsDecodeErr = 0;
let statsEmitTick = 0;

function emitStats(force = false) {
  statsEmitTick += 1;
  if (!force && statsEmitTick % 50 !== 0) return;
  try {
    self.postMessage({
      kind: 'stats',
      encodeOK: statsEncodeOK,
      encodeErr: statsEncodeErr,
      decodeOK: statsDecodeOK,
      decodeErr: statsDecodeErr,
      ringSize: (cryptoKey ? 1 : 0) + previousKeys.length,
      lastErrorCode: lastReportedError,
      requestId: activeKeyRequestId,
    });
  } catch {}
}

function reportTransformError(operation, code, fatal = false) {
  const fingerprint = `${operation}:${code}`;
  if (fingerprint === lastReportedError && !fatal) return;
  lastReportedError = fingerprint;
  try {
    self.postMessage({ kind: 'transformError', operation, code, fatal, requestId: activeKeyRequestId });
  } catch {}
  emitStats(true);
}

function reportDecryptFailure(code) {
  statsDecodeErr += 1;
  consecutiveDecryptFailures += 1;
  reportTransformError('decode', code);
  if (consecutiveDecryptFailures === KEY_SYNC_TRIGGER_FAILURES) {
    try {
      self.postMessage({
        kind: 'keySyncNeeded',
        code,
        consecutiveFailures: consecutiveDecryptFailures,
        requestId: activeKeyRequestId,
      });
    } catch {}
  }
  if (consecutiveDecryptFailures >= MAX_CONSECUTIVE_DECRYPT_FAILURES) {
    reportTransformError('decode', 'media_decrypt_failed_persistent', true);
  }
}

async function importMediaKey(rawBytes, requestId, options = {}) {
  if (typeof requestId !== 'string' || !/^[A-Za-z0-9_-]{1,64}$/.test(requestId)) {
    if (Array.isArray(rawBytes) || rawBytes instanceof Uint8Array) rawBytes.fill(0);
    throw new Error('invalid_key_request_id');
  }
  activeKeyRequestId = requestId;

  const raw = rawBytes instanceof Uint8Array
    ? new Uint8Array(rawBytes)
    : new Uint8Array(rawBytes || []);
  let hash;
  try {
    if (raw.byteLength !== 32) throw new Error('invalid_room_key_length');
    hash = new Uint8Array(await crypto.subtle.digest('SHA-256', raw));
  } finally {
    raw.fill(0);
    if (Array.isArray(rawBytes) || rawBytes instanceof Uint8Array) rawBytes.fill(0);
  }

  const fingerprint = Array.from(hash, (value) => value.toString(16).padStart(2, '0')).join('');
  if (cryptoKey && senderSalt && fingerprint === keyFingerprint) {
    hash.fill(0);
    if (options.revokeOldKeys) {
      previousKeys = [];
    }
    self.postMessage({ kind: 'keyReady', requestId });
    emitStats(true);
    return;
  }

  // Optionally preserve up to MAX_KEY_RING_SIZE prior keys for a bounded overlap grace window
  // on member join / key rotation (in-flight frames), or immediately revoke all on member leave.
  const oldKey = cryptoKey;
  const now = Date.now();
  const graceMs = Number.isFinite(options.graceMs) ? Math.max(0, Math.min(15000, Math.floor(options.graceMs))) : 0;
  if (options.revokeOldKeys || graceMs <= 0) {
    previousKeys = [];
  } else {
    previousKeys = previousKeys.filter((entry) => entry.expiresAt > now);
    if (oldKey) {
      previousKeys.unshift({ key: oldKey, expiresAt: now + graceMs });
      if (previousKeys.length > MAX_KEY_RING_SIZE) {
        previousKeys.length = MAX_KEY_RING_SIZE;
      }
    }
  }

  // Invalidate the active key before importing a new epoch. Frames must never
  // fall back to plaintext while a key rotation or import is in progress.
  cryptoKey = null;
  senderSalt?.fill(0);
  senderSalt = null;
  keyFingerprint = null;
  frameCounter = 0;
  consecutiveDecryptFailures = 0;

  try {
    const imported = await crypto.subtle.importKey(
      'raw',
      hash,
      { name: 'AES-GCM' },
      false,
      ['encrypt', 'decrypt']
    );
    const salt = crypto.getRandomValues(new Uint8Array(8));

    cryptoKey = imported;
    senderSalt = salt;
    keyFingerprint = fingerprint;
    lastReportedError = '';
    self.postMessage({ kind: 'keyReady', requestId });
  } finally {
    hash.fill(0);
  }
}

function queueKeyImport(rawBytes, requestId, options = {}) {
  keyReadyPromise = keyUpdateQueue
    .then(() => importMediaKey(rawBytes, requestId, options))
    .then(() => true)
    .catch(() => {
      cryptoKey = null;
      previousKeys = [];
      senderSalt?.fill(0);
      senderSalt = null;
      keyFingerprint = null;
      frameCounter = 0;
      consecutiveDecryptFailures = 0;
      reportTransformError('key', 'key_import_failed', true);
      return false;
    });
  keyUpdateQueue = keyReadyPromise;
  return keyReadyPromise;
}

function getMimeType(frame) {
  try {
    const mimeType = frame.getMetadata?.()?.mimeType;
    return typeof mimeType === 'string' ? mimeType.toLowerCase() : '';
  } catch {
    return '';
  }
}

function readVp8Tag(data) {
  if (data.byteLength < VP8_FRAME_TAG_BYTES) return null;
  return data[0] | (data[1] << 8) | (data[2] << 16);
}

function writeVp8Tag(data, tag) {
  data[0] = tag & 0xff;
  data[1] = (tag >>> 8) & 0xff;
  data[2] = (tag >>> 16) & 0xff;
}

function isLikelyAudioFrame(frame, mimeType) {
  if (mimeType.startsWith('audio/')) return true;
  if (mimeType.startsWith('video/')) return false;
  if (typeof frame?.type === 'string' && frame.type.length > 0) return false;
  const ctorName = frame?.constructor?.name || '';
  if (ctorName === 'RTCEncodedAudioFrame') return true;
  return frame?.type === undefined && mimeType === '';
}

function describeFrame(frame, data, operation) {
  const mimeType = getMimeType(frame);
  if (isLikelyAudioFrame(frame, mimeType)) {
    return { mimeType: mimeType || 'audio/opus', headerLength: 0, typeCode: 0, clearHeader: new Uint8Array(0) };
  }
  if (mimeType !== 'video/vp8') {
    reportTransformError(operation, mimeType.startsWith('video/') ? 'unsupported_media_codec' : 'missing_media_codec_metadata', true);
    return null;
  }

  const tag = readVp8Tag(data);
  if (tag === null) {
    reportTransformError(operation, 'invalid_vp8_frame_header', true);
    return null;
  }
  const isKeyFrame = (tag & 1) === 0;
  const headerLength = isKeyFrame ? VP8_KEY_FRAME_HEADER_BYTES : VP8_FRAME_TAG_BYTES;
  const typeCode = isKeyFrame ? 1 : 2;
  const firstPartitionSize = (tag >>> 5) & VP8_PARTITION_SIZE_MAX;
  if (data.byteLength <= headerLength || firstPartitionSize === 0 ||
      firstPartitionSize > data.byteLength - headerLength ||
      (isKeyFrame && (data[3] !== 0x9d || data[4] !== 0x01 || data[5] !== 0x2a))) {
    reportTransformError(operation, 'invalid_vp8_frame_header', true);
    return null;
  }
  if (operation === 'encode' && frame.type && frame.type !== (isKeyFrame ? 'key' : 'delta')) {
    reportTransformError(operation, 'vp8_frame_type_mismatch', true);
    return null;
  }

  const clearHeader = data.slice(0, headerLength);
  return { mimeType, headerLength, typeCode, clearHeader, firstPartitionSize };
}

function frameAAD(typeCode, clearHeader) {
  const aad = new Uint8Array(2 + clearHeader.byteLength);
  aad[0] = FRAME_VERSION;
  aad[1] = typeCode;
  aad.set(clearHeader, 2);
  return aad;
}

async function encryptFrame(frame) {
  const ready = await keyReadyPromise;
  if (!ready || !cryptoKey || !senderSalt) {
    reportTransformError('encode', 'media_key_not_ready');
    return false;
  }
  if (frameCounter >= MAX_COUNTER) {
    cryptoKey = null;
    senderSalt.fill(0);
    senderSalt = null;
    keyFingerprint = null;
    keyReadyPromise = Promise.resolve(false);
    reportTransformError('encode', 'media_nonce_counter_exhausted', true);
    return false;
  }

  const inputBytes = frame?.data?.byteLength;
  if (!Number.isSafeInteger(inputBytes) || inputBytes > MAX_ENCODED_FRAME_BYTES) {
    statsEncodeErr += 1;
    reportTransformError('encode', 'media_frame_too_large', true);
    return false;
  }
  // Safe passthrough for 0-byte audio DTX/silence frames (zero payload bytes to protect).
  if (inputBytes === 0 && isLikelyAudioFrame(frame, getMimeType(frame))) {
    return 'passthrough';
  }
  const plaintext = new Uint8Array(frame.data);
  const descriptor = describeFrame(frame, plaintext, 'encode');
  if (!descriptor) {
    statsEncodeErr += 1;
    plaintext.fill(0);
    return false;
  }
  if (plaintext.byteLength + VP8_ENVELOPE_OVERHEAD > MAX_ENCODED_FRAME_BYTES) {
    plaintext.fill(0);
    reportTransformError('encode', 'media_frame_too_large', true);
    return false;
  }

  if (descriptor.mimeType === 'video/vp8') {
    const adjustedPartitionSize = descriptor.firstPartitionSize + VP8_ENVELOPE_OVERHEAD;
    if (adjustedPartitionSize > VP8_PARTITION_SIZE_MAX) {
      plaintext.fill(0);
      reportTransformError('encode', 'vp8_partition_size_overflow', true);
      return false;
    }
    const tag = readVp8Tag(descriptor.clearHeader);
    writeVp8Tag(descriptor.clearHeader, (tag & 0x1f) | (adjustedPartitionSize << 5));
  }

  const nonce = new Uint8Array(NONCE_BYTES);
  nonce.set(senderSalt, 0);
  frameCounter += 1;
  new DataView(nonce.buffer).setUint32(8, frameCounter, false);

  let encrypted;
  try {
    encrypted = await crypto.subtle.encrypt(
      {
        name: 'AES-GCM',
        iv: nonce,
        additionalData: frameAAD(descriptor.typeCode, descriptor.clearHeader),
        tagLength: 128,
      },
      cryptoKey,
      plaintext.subarray(descriptor.headerLength)
    );
  } finally {
    plaintext.fill(0);
  }

  const ciphertext = new Uint8Array(encrypted);
  const output = new Uint8Array(descriptor.headerLength + ENVELOPE_BYTES + ciphertext.byteLength);
  output.set(descriptor.clearHeader, 0);
  output[descriptor.headerLength] = FRAME_VERSION;
  output[descriptor.headerLength + 1] = descriptor.typeCode;
  output.set(nonce, descriptor.headerLength + 2);
  output.set(ciphertext, descriptor.headerLength + ENVELOPE_BYTES);
  frame.data = output.buffer;
  statsEncodeOK += 1;
  emitStats(false);
  return true;
}

async function decryptFrame(frame) {
  const ready = await keyReadyPromise;
  if (!ready || !cryptoKey) {
    reportTransformError('decode', 'media_key_not_ready');
    return false;
  }

  const inputBytes = frame?.data?.byteLength;
  const maxPacketBytes = MAX_ENCODED_FRAME_BYTES + VP8_KEY_FRAME_HEADER_BYTES + VP8_ENVELOPE_OVERHEAD;
  if (!Number.isSafeInteger(inputBytes) || inputBytes > maxPacketBytes) {
    reportDecryptFailure('media_frame_too_large');
    return false;
  }
  if (inputBytes === 0 && isLikelyAudioFrame(frame, getMimeType(frame))) {
    return 'passthrough';
  }
  const packet = new Uint8Array(frame.data);
  const descriptor = describeFrame(frame, packet, 'decode');
  if (!descriptor) {
    reportDecryptFailure('invalid_media_frame');
    return false;
  }
  const envelopeOffset = descriptor.headerLength;
  if (packet.byteLength < envelopeOffset + ENVELOPE_BYTES + TAG_BYTES ||
      packet.byteLength > envelopeOffset + ENVELOPE_BYTES + MAX_ENCODED_FRAME_BYTES + TAG_BYTES ||
      packet[envelopeOffset] !== FRAME_VERSION ||
      packet[envelopeOffset + 1] !== descriptor.typeCode) {
    reportDecryptFailure('invalid_media_frame');
    return false;
  }

  const nonce = packet.subarray(envelopeOffset + 2, envelopeOffset + ENVELOPE_BYTES);
  const ciphertext = packet.subarray(envelopeOffset + ENVELOPE_BYTES);
  const aad = frameAAD(descriptor.typeCode, descriptor.clearHeader);
  let plaintext;
  try {
    plaintext = await crypto.subtle.decrypt(
      {
        name: 'AES-GCM',
        iv: nonce,
        additionalData: aad,
        tagLength: 128,
      },
      cryptoKey,
      ciphertext
    );
  } catch {
    const now = Date.now();
    previousKeys = previousKeys.filter((entry) => entry.expiresAt > now);
    let decryptedViaRing = false;
    for (let i = 0; i < previousKeys.length; i += 1) {
      try {
        plaintext = await crypto.subtle.decrypt(
          {
            name: 'AES-GCM',
            iv: nonce,
            additionalData: aad,
            tagLength: 128,
          },
          previousKeys[i].key,
          ciphertext
        );
        decryptedViaRing = true;
        break;
      } catch {}
    }
    if (!decryptedViaRing) {
      reportDecryptFailure('media_decrypt_failed');
      return false;
    }
  }

  const body = new Uint8Array(plaintext);
  if (descriptor.mimeType === 'video/vp8') {
    const restoredPartitionSize = descriptor.firstPartitionSize - VP8_ENVELOPE_OVERHEAD;
    if (descriptor.firstPartitionSize < VP8_ENVELOPE_OVERHEAD ||
        restoredPartitionSize === 0 || restoredPartitionSize > body.byteLength) {
      body.fill(0);
      reportDecryptFailure('invalid_vp8_partition_size');
      return false;
    }
    const restoredHeader = descriptor.clearHeader.slice();
    const tag = readVp8Tag(restoredHeader);
    writeVp8Tag(restoredHeader, (tag & 0x1f) | (restoredPartitionSize << 5));
    const output = new Uint8Array(restoredHeader.byteLength + body.byteLength);
    output.set(restoredHeader, 0);
    output.set(body, restoredHeader.byteLength);
    body.fill(0);
    frame.data = output.buffer;
  } else {
    frame.data = body.buffer;
  }
  consecutiveDecryptFailures = 0;
  lastReportedError = '';
  statsDecodeOK += 1;
  emitStats(false);
  return true;
}

function createTransform(operation, transformer = null) {
  let lastReportedRequestId = null;
  let receivedKeyFrame = false;
  let keyFrameRequested = false;
  return new TransformStream({
    async transform(frame, controller) {
      if (operation === 'decode' && frame.type === 'key') receivedKeyFrame = true;
      if (operation === 'decode' && frame.type === 'delta' && !receivedKeyFrame &&
          !keyFrameRequested && typeof transformer?.sendKeyFrameRequest === 'function') {
        keyFrameRequested = true;
        Promise.resolve(transformer.sendKeyFrameRequest())
          .then(() => self.postMessage({ kind: 'keyFrameRequested', requestId: activeKeyRequestId }))
          .catch(() => {});
      }
      try {
        const ok = operation === 'encode'
          ? await encryptFrame(frame)
          : await decryptFrame(frame);
        if (ok === 'passthrough') {
          controller.enqueue(frame);
        } else if (ok) {
          if (lastReportedRequestId !== activeKeyRequestId) {
            lastReportedRequestId = activeKeyRequestId;
            try {
              self.postMessage({
                kind: 'firstFrameTransformed',
                operation,
                frameType: frame.type ?? null,
                frameBytes: frame.data?.byteLength ?? null,
                mimeType: getMimeType(frame),
                requestId: activeKeyRequestId,
              });
            } catch {}
          }
          controller.enqueue(frame);
        }
      } catch {
        // Fail closed: never enqueue the original frame after an AEAD error.
        if (operation === 'decode') reportDecryptFailure('media_decrypt_failed');
        else reportTransformError(operation, 'media_encrypt_failed', true);
      }
    },
  });
}

function pipeEncodedStreams(readable, writable, operation, transformer = null) {
  try { self.postMessage({ kind: 'transformPipelineStarted', operation, requestId: activeKeyRequestId }); } catch {}
  readable.pipeThrough(createTransform(operation, transformer)).pipeTo(writable).catch(() => {
    reportTransformError(operation, 'media_transform_pipeline_failed', true);
  });
}

self.onmessage = (event) => {
  const data = event.data || {};
  if (data.kind === 'setKey' && data.keyBytes) {
    return queueKeyImport(data.keyBytes, data.requestId, {
      graceMs: data.graceMs,
      revokeOldKeys: Boolean(data.revokeOldKeys),
    });
  }
  if (data.operation === 'encode' || data.operation === 'decode') {
    pipeEncodedStreams(data.readable, data.writable, data.operation);
  }
};

// Standard RTCRtpScriptTransform handler. Register the event listener directly:
// feature-testing the onrtctransform IDL property can be false even when the
// browser dispatches the event, leaving the transform silently unattached.
function handleRTCTransform(event) {
  const transformer = event.transformer;
  const operation = transformer?.options?.operation;
  if (operation !== 'encode' && operation !== 'decode') {
    reportTransformError('transform', 'invalid_transform_operation', true);
    return;
  }
  try {
    self.postMessage({
      kind: 'transformAttached',
      operation,
      keyFrameRequestAvailable: typeof transformer.sendKeyFrameRequest === 'function',
      requestId: activeKeyRequestId,
    });
  } catch {}
  pipeEncodedStreams(transformer.readable, transformer.writable, operation, transformer);
}

if (typeof self.addEventListener === 'function') {
  self.addEventListener('rtctransform', handleRTCTransform);
} else {
  self.onrtctransform = handleRTCTransform;
}

try {
  self.postMessage({
    kind: 'workerReady',
    supportsRTCTransformEvent: 'onrtctransform' in self,
    hasAddEventListener: typeof self.addEventListener === 'function',
  });
} catch {}

import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { webcrypto } from 'node:crypto';
import { runInNewContext } from 'node:vm';
import { ReadableStream, TransformStream, WritableStream } from 'node:stream/web';

const source = readFileSync(new URL('../public/e2ee-worker.js', import.meta.url), 'utf8');
const roomKey = Uint8Array.from({ length: 32 }, (_, i) => i + 1);
const VP8_KEY_HEADER_BYTES = 10;
const VP8_ENVELOPE_OVERHEAD = 30;

function createWorker(subtle = webcrypto.subtle, scriptTransform = false) {
  const messages = [];
  const listeners = new Map();
  const self = {
    postMessage: (message) => messages.push(message),
    addEventListener: (type, listener) => {
      const current = listeners.get(type) ?? [];
      current.push(listener);
      listeners.set(type, current);
    },
  };
  const crypto = {
    subtle: {
      digest: (...args) => webcrypto.subtle.digest(...args),
      importKey: (...args) => webcrypto.subtle.importKey(...args),
      encrypt: (...args) => subtle.encrypt(...args),
      decrypt: (...args) => subtle.decrypt(...args),
    },
    getRandomValues: webcrypto.getRandomValues.bind(webcrypto),
  };
  runInNewContext(source, {
    self,
    crypto,
    TransformStream,
    ReadableStream,
    WritableStream,
    Uint8Array,
    DataView,
    ArrayBuffer,
    console,
  });
  return {
    messages,
    send: (data) => self.onmessage({ data }),
    runScriptTransform: (operation, readable, writable) => {
      const event = { transformer: { options: { operation }, readable, writable } };
      const handlers = listeners.get('rtctransform') ?? [];
      if (handlers.length > 0) {
        for (const handler of handlers) handler(event);
        return;
      }
      if (typeof self.onrtctransform !== 'function') throw new Error('RTCRtpScriptTransform handler unavailable');
      self.onrtctransform(event);
    },
  };
}

async function transform(worker, operation, frames) {
  const output = [];
  let finish;
  let fail;
  const completed = new Promise((resolve, reject) => {
    finish = resolve;
    fail = reject;
  });
  const readable = new ReadableStream({
    start(controller) {
      for (const frame of frames) controller.enqueue(frame);
      controller.close();
    },
  });
  const writable = new WritableStream({
    write(frame) { output.push(frame); },
    close() { finish(); },
    abort(error) { fail(error); },
  });
  await worker.send({ operation, readable, writable });
  await completed;
  return output;
}


async function transformViaScript(worker, operation, frames) {
  const output = [];
  let finish;
  let fail;
  const completed = new Promise((resolve, reject) => {
    finish = resolve;
    fail = reject;
  });
  const readable = new ReadableStream({
    start(controller) {
      for (const frame of frames) controller.enqueue(frame);
      controller.close();
    },
  });
  const writable = new WritableStream({
    write(frame) { output.push(frame); },
    close() { finish(); },
    abort(error) { fail(error); },
  });
  worker.runScriptTransform(operation, readable, writable);
  await completed;
  return output;
}

function frame(type, seed, mimeType = type === 'key' || type === 'delta' ? 'video/VP8' : 'audio/opus') {
  const isVideo = mimeType.startsWith('video/');
  const headerLength = isVideo ? (type === 'key' ? 10 : 3) : 0;
  const bodyLength = 48;
  const data = new Uint8Array(headerLength + bodyLength);
  if (isVideo) {
    const firstPartitionSize = bodyLength;
    const tag = (firstPartitionSize << 5) | (1 << 4) | (type === 'key' ? 0 : 1);
    data[0] = tag & 0xff;
    data[1] = (tag >>> 8) & 0xff;
    data[2] = (tag >>> 16) & 0xff;
    if (type === 'key') data.set([0x9d, 0x01, 0x2a, 0x80, 0x02, 0xe0, 0x01], 3);
  }
  for (let i = headerLength; i < data.length; i++) data[i] = (seed + i) & 0xff;
  return {
    type,
    data: data.buffer,
    getMetadata: () => ({ mimeType }),
  };
}

async function setKey(worker, requestId = 'key-request-1', key = roomKey) {
  const keyBytes = Array.from(key);
  await worker.send({ kind: 'setKey', keyBytes, requestId });
  assert.ok(keyBytes.every((value) => value === 0), 'transferred key byte array is zeroed after import');
}

test('encrypts and decrypts audio plus key and delta video frames', async () => {
  const sender = createWorker();
  const receiver = createWorker();
  await setKey(sender);
  await setKey(receiver);
  const original = [frame(undefined, 1), frame('key', 2), frame('delta', 3)];

  const encrypted = await transform(sender, 'encode', original.map((f) => ({ ...f, data: f.data.slice(0) })));
  assert.equal(encrypted.length, 3);
  for (let i = 0; i < original.length; i++) {
    assert.notDeepEqual(new Uint8Array(encrypted[i].data), new Uint8Array(original[i].data));
  }

  const decrypted = await transform(receiver, 'decode', encrypted.map((f) => ({ ...f, data: f.data.slice(0) })));
  assert.equal(decrypted.length, original.length);
  for (let i = 0; i < original.length; i++) {
    assert.deepEqual(new Uint8Array(decrypted[i].data), new Uint8Array(original[i].data));
  }
});

test('authenticates the frame type in the packet header rather than receiver metadata', async () => {
  const sender = createWorker();
  const receiver = createWorker();
  await setKey(sender);
  await setKey(receiver);

  const original = frame('key', 8);
  const [encrypted] = await transform(sender, 'encode', [{ ...original, data: original.data.slice(0) }]);
  const [decrypted] = await transform(receiver, 'decode', [{ ...original, type: 'delta', data: encrypted.data.slice(0) }]);
  assert.deepEqual(new Uint8Array(decrypted.data), new Uint8Array(original.data));

  const tamperedType = new Uint8Array(encrypted.data.slice(0));
  tamperedType[VP8_KEY_HEADER_BYTES + 1] = 2;
  const rejected = await transform(receiver, 'decode', [{ ...original, type: 'key', data: tamperedType.buffer }]);
  assert.equal(rejected.length, 0);
});

test('preserves VP8 keyframe headers and adjusts/restores first-partition size', async () => {
  const sender = createWorker();
  const receiver = createWorker();
  await setKey(sender);
  await setKey(receiver);

  for (const type of ['key', 'delta']) {
    const original = frame(type, type === 'key' ? 71 : 72);
    const originalBytes = new Uint8Array(original.data);
    const originalTag = originalBytes[0] | (originalBytes[1] << 8) | (originalBytes[2] << 16);
    const originalPartitionSize = originalTag >>> 5;
    const [encrypted] = await transform(sender, 'encode', [{ ...original, data: original.data.slice(0) }]);
    const encryptedBytes = new Uint8Array(encrypted.data);
    const headerLength = type === 'key' ? 10 : 3;
    const encryptedTag = encryptedBytes[0] | (encryptedBytes[1] << 8) | (encryptedBytes[2] << 16);

    assert.equal(encryptedBytes[0] & 1, type === 'key' ? 0 : 1);
    assert.equal(encryptedTag >>> 5, originalPartitionSize + VP8_ENVELOPE_OVERHEAD);
    assert.deepEqual(encryptedBytes.slice(3, headerLength), originalBytes.slice(3, headerLength));

    const [decrypted] = await transform(receiver, 'decode', [{
      ...encrypted,
      type: type === 'key' ? 'delta' : 'key',
      data: encrypted.data.slice(0),
    }]);
    const decryptedBytes = new Uint8Array(decrypted.data);
    const decryptedTag = decryptedBytes[0] | (decryptedBytes[1] << 8) | (decryptedBytes[2] << 16);
    assert.equal(decryptedTag >>> 5, originalPartitionSize);
    assert.deepEqual(decryptedBytes, originalBytes);
  }
});

test('fails closed for unsupported video codecs and malformed VP8 headers', async () => {
  const worker = createWorker();
  await setKey(worker);

  const unsupported = await transform(worker, 'encode', [frame('key', 80, 'video/H264')]);
  assert.equal(unsupported.length, 0);
  assert.ok(worker.messages.some((message) => message.code === 'unsupported_media_codec' && message.fatal === true));

  const malformedWorker = createWorker();
  await setKey(malformedWorker);
  const malformed = frame('key', 81);
  const malformedBytes = new Uint8Array(malformed.data);
  malformedBytes[3] = 0;
  const rejected = await transform(malformedWorker, 'encode', [{ ...malformed, data: malformedBytes.buffer }]);
  assert.equal(rejected.length, 0);
  assert.ok(malformedWorker.messages.some((message) => message.code === 'invalid_vp8_frame_header' && message.fatal === true));
});

test('supports the standard RTCRtpScriptTransform worker entry point', async () => {
  const sender = createWorker(webcrypto.subtle, true);
  const receiver = createWorker(webcrypto.subtle, true);
  await setKey(sender);
  await setKey(receiver);

  const original = frame('key', 7);
  const encrypted = await transformViaScript(sender, 'encode', [{ ...original, data: original.data.slice(0) }]);
  const [decrypted] = await transformViaScript(receiver, 'decode', encrypted);
  assert.deepEqual(new Uint8Array(decrypted.data), new Uint8Array(original.data));
});

test('uses distinct AES-GCM nonces for independent senders sharing one room key', async () => {
  const senderA = createWorker();
  const senderB = createWorker();
  await setKey(senderA);
  await setKey(senderB);

  const [a] = await transform(senderA, 'encode', [frame(undefined, 10)]);
  const [b] = await transform(senderB, 'encode', [frame(undefined, 10)]);
  const nonceA = new Uint8Array(a.data).slice(2, 14);
  const nonceB = new Uint8Array(b.data).slice(2, 14);

  assert.equal(nonceA.length, 12);
  assert.notDeepEqual(nonceA, nonceB);
});

test('rejects oversized encoded media frames before allocating transform buffers', async () => {
  const sender = createWorker();
  const receiver = createWorker();
  await setKey(sender);
  await setKey(receiver);

  const oversizedPlaintext = {
    type: undefined,
    data: new ArrayBuffer(16 * 1024 * 1024 + 1),
    getMetadata: () => ({ mimeType: 'audio/opus' }),
  };
  const encoded = await transform(sender, 'encode', [oversizedPlaintext]);
  assert.equal(encoded.length, 0);
  assert.ok(sender.messages.some((message) => message.code === 'media_frame_too_large' && message.fatal === true));

  const oversizedPacket = {
    type: undefined,
    data: new ArrayBuffer(16 * 1024 * 1024 + VP8_KEY_HEADER_BYTES + VP8_ENVELOPE_OVERHEAD + 16 + 1),
    getMetadata: () => ({ mimeType: 'audio/opus' }),
  };
  const decoded = await transform(receiver, 'decode', [oversizedPacket]);
  assert.equal(decoded.length, 0);
  assert.ok(receiver.messages.some((message) => message.code === 'media_frame_too_large'));
});

test('drops frames when no media key has been installed', async () => {
  const worker = createWorker();
  const output = await transform(worker, 'encode', [frame(undefined, 20)]);
  assert.equal(output.length, 0);
});

test('drops frames instead of forwarding plaintext when encryption fails', async () => {
  const failingSubtle = {
    encrypt: async () => { throw new Error('injected crypto failure'); },
    decrypt: (...args) => webcrypto.subtle.decrypt(...args),
  };
  const worker = createWorker(failingSubtle);
  await setKey(worker);
  const output = await transform(worker, 'encode', [frame(undefined, 30)]);
  assert.equal(output.length, 0);
  assert.ok(worker.messages.some((message) => message.kind === 'transformError'));
});

test('drops frames with an invalid version or modified authentication tag', async () => {
  const sender = createWorker();
  const receiver = createWorker();
  await setKey(sender);
  await setKey(receiver);
  const [encrypted] = await transform(sender, 'encode', [frame('key', 40)]);

  const invalidVersion = new Uint8Array(encrypted.data.slice(0));
  invalidVersion[VP8_KEY_HEADER_BYTES] = 0xff;
  const invalidOutput = await transform(receiver, 'decode', [{ ...frame('key', 41), data: invalidVersion.buffer }]);
  assert.equal(invalidOutput.length, 0);

  const invalidType = new Uint8Array(encrypted.data.slice(0));
  invalidType[VP8_KEY_HEADER_BYTES + 1] = 0xff;
  const invalidTypeOutput = await transform(receiver, 'decode', [{ ...frame('key', 42), data: invalidType.buffer }]);
  assert.equal(invalidTypeOutput.length, 0);

  const tampered = new Uint8Array(encrypted.data.slice(0));
  tampered[tampered.length - 1] ^= 0x80;
  const tamperedOutput = await transform(receiver, 'decode', [{ ...frame('key', 43), data: tampered.buffer }]);
  assert.equal(tamperedOutput.length, 0);
});

test('reapplying the same room key keeps the sender nonce counter and reports readiness', async () => {
  const sender = createWorker();
  await setKey(sender, 'key-request-1');
  const [first] = await transform(sender, 'encode', [frame(undefined, 50)]);
  await setKey(sender, 'key-request-2');
  const [second] = await transform(sender, 'encode', [frame(undefined, 51)]);

  const firstNonce = new Uint8Array(first.data).slice(2, 14);
  const secondNonce = new Uint8Array(second.data).slice(2, 14);
  assert.deepEqual(firstNonce.slice(0, 8), secondNonce.slice(0, 8));
  assert.equal(new DataView(firstNonce.buffer).getUint32(8, false), 1);
  assert.equal(new DataView(secondNonce.buffer).getUint32(8, false), 2);
  assert.deepEqual(
    sender.messages.filter((message) => message.kind === 'keyReady').map((message) => message.requestId),
    ['key-request-1', 'key-request-2'],
  );
});

test('key rotation installs a fresh nonce prefix and resets the counter', async () => {
  const sender = createWorker();
  await setKey(sender, 'epoch-1');
  const [first] = await transform(sender, 'encode', [frame(undefined, 60)]);
  const nextKey = Uint8Array.from({ length: 32 }, (_, i) => 255 - i);
  await setKey(sender, 'epoch-2', nextKey);
  const [second] = await transform(sender, 'encode', [frame(undefined, 61)]);

  const firstNonce = new Uint8Array(first.data).slice(2, 14);
  const secondNonce = new Uint8Array(second.data).slice(2, 14);
  assert.notDeepEqual(firstNonce.slice(0, 8), secondNonce.slice(0, 8));
  assert.equal(new DataView(secondNonce.buffer).getUint32(8, false), 1);
});

test('terminates the media transform after persistent authentication failures', async () => {
  const sender = createWorker();
  const receiver = createWorker();
  await setKey(sender, 'sender-key');
  const wrongKey = Uint8Array.from({ length: 32 }, (_, i) => 200 + i);
  await setKey(receiver, 'receiver-key', wrongKey);
  const frames = Array.from({ length: 30 }, (_, i) => frame('delta', i + 1));
  const encrypted = await transform(sender, 'encode', frames);
  const output = await transform(receiver, 'decode', encrypted);

  assert.equal(output.length, 0);
  assert.ok(receiver.messages.some((message) =>
    message.kind === 'transformError' &&
    message.code === 'media_decrypt_failed_persistent' &&
    message.fatal === true,
  ));
});

test('rejects an invalid key request id and zeroes the rejected key bytes', async () => {
  const worker = createWorker();
  const keyBytes = Array.from(roomKey);
  await worker.send({ kind: 'setKey', keyBytes, requestId: 'invalid request id' });
  assert.ok(keyBytes.every((value) => value === 0));
  assert.ok(worker.messages.some((message) =>
    message.kind === 'transformError' && message.code === 'key_import_failed' && message.fatal === true,
  ));
});

test('supports bounded overlap grace on member-join key rotation and immediate revocation on leave', async () => {
  const senderOld = createWorker();
  const receiver = createWorker();
  const nextKey = Uint8Array.from({ length: 32 }, (_, i) => 100 + i);
  await setKey(senderOld, 'join-epoch-1', roomKey);
  await setKey(receiver, 'join-epoch-1', roomKey);

  // Encrypt an in-flight frame under epoch 1 before receiver rotates with grace window.
  const [inFlightOld] = await transform(senderOld, 'encode', [frame(undefined, 91)]);

  // Rotate receiver with 5000ms overlap grace (member join) -> in-flight epoch 1 frame STILL decrypts!
  const nextKeyCopy1 = Array.from(nextKey);
  await receiver.send({ kind: 'setKey', keyBytes: nextKeyCopy1, requestId: 'join-epoch-2', graceMs: 5000 });
  const decGrace = await transform(receiver, 'decode', [{ ...inFlightOld, data: inFlightOld.data.slice(0) }]);
  assert.equal(decGrace.length, 1);

  // Rotate receiver with revokeOldKeys: true (member leave) -> epoch 1 frame MUST fail closed immediately!
  const keyEpoch3 = Uint8Array.from({ length: 32 }, (_, i) => 200 - i);
  const keyEpoch3Copy = Array.from(keyEpoch3);
  await receiver.send({ kind: 'setKey', keyBytes: keyEpoch3Copy, requestId: 'leave-epoch-3', revokeOldKeys: true });
  const decRevoked = await transform(receiver, 'decode', [{ ...inFlightOld, data: inFlightOld.data.slice(0) }]);
  assert.equal(decRevoked.length, 0);

  // Also verify firstFrameTransformed re-emits for the new requestId after rotation!
  const senderNew = createWorker();
  await setKey(senderNew, 'leave-epoch-3', keyEpoch3);
  const [freshFrame] = await transform(senderNew, 'encode', [frame(undefined, 92)]);
  const decFresh = await transform(receiver, 'decode', [freshFrame]);
  assert.equal(decFresh.length, 1);
  assert.ok(receiver.messages.some((m) => m.kind === 'firstFrameTransformed' && m.requestId === 'leave-epoch-3'));
});

test('multi-key overlap ring decrypts frames across rapid consecutive join rotations and revokes all on leave', async () => {
  const s1 = createWorker();
  const s2 = createWorker();
  const rx = createWorker();
  const k1 = Uint8Array.from({ length: 32 }, (_, i) => i + 10);
  const k2 = Uint8Array.from({ length: 32 }, (_, i) => i + 40);
  const k3 = Uint8Array.from({ length: 32 }, (_, i) => i + 80);
  const k4 = Uint8Array.from({ length: 32 }, (_, i) => i + 120);

  await setKey(s1, 'r-1', k1);
  await setKey(s2, 'r-2', k2);
  await setKey(rx, 'r-1', k1);

  const [f1] = await transform(s1, 'encode', [frame(undefined, 11)]);
  const [f2] = await transform(s2, 'encode', [frame(undefined, 12)]);

  await rx.send({ kind: 'setKey', keyBytes: Array.from(k2), requestId: 'r-2', graceMs: 10000 });
  await rx.send({ kind: 'setKey', keyBytes: Array.from(k3), requestId: 'r-3', graceMs: 10000 });

  // Both k1 and k2 frames still decrypt while inside the overlap ring!
  const dec1 = await transform(rx, 'decode', [{ ...f1, data: f1.data.slice(0) }]);
  const dec2 = await transform(rx, 'decode', [{ ...f2, data: f2.data.slice(0) }]);
  assert.equal(dec1.length, 1);
  assert.equal(dec2.length, 1);

  // Member leave revokes ALL prior keys in the ring immediately.
  await rx.send({ kind: 'setKey', keyBytes: Array.from(k4), requestId: 'r-4', revokeOldKeys: true });
  const dec1After = await transform(rx, 'decode', [{ ...f1, data: f1.data.slice(0) }]);
  const dec2After = await transform(rx, 'decode', [{ ...f2, data: f2.data.slice(0) }]);
  assert.equal(dec1After.length, 0);
  assert.equal(dec2After.length, 0);
});

test('handles audio frames with missing mimeType and 0-byte DTX frames safely while failing closed on video without mimeType', async () => {
  const sender = createWorker();
  const receiver = createWorker();
  await setKey(sender, 'no-mime-1');
  await setKey(receiver, 'no-mime-1');

  // Chromium/WebView2 audio frame omitting getMetadata().mimeType
  const rawAudio = new Uint8Array(32);
  for (let i = 0; i < rawAudio.length; i++) rawAudio[i] = i + 5;
  const audioNoMime = { type: undefined, data: rawAudio.slice().buffer, getMetadata: () => ({}) };
  const [enc] = await transform(sender, 'encode', [audioNoMime]);
  assert.ok(enc && enc.data.byteLength > 32);
  const [dec] = await transform(receiver, 'decode', [{ type: undefined, data: enc.data.slice(0), getMetadata: () => ({}) }]);
  assert.deepEqual(new Uint8Array(dec.data), rawAudio);

  // 0-byte DTX audio frame passes through cleanly without tripping decrypt failures
  const dtx = { type: undefined, data: new ArrayBuffer(0), getMetadata: () => ({ mimeType: 'audio/opus' }) };
  const [dtxEnc] = await transform(sender, 'encode', [dtx]);
  assert.equal(dtxEnc.data.byteLength, 0);
  const [dtxDec] = await transform(receiver, 'decode', [{ type: undefined, data: new ArrayBuffer(0), getMetadata: () => ({ mimeType: 'audio/opus' }) }]);
  assert.equal(dtxDec.data.byteLength, 0);

  // Video frame missing mimeType MUST still fail closed!
  const videoNoMime = { type: 'key', data: new Uint8Array(64).buffer, getMetadata: () => ({}) };
  const vidRes = await transform(sender, 'encode', [videoNoMime]);
  assert.equal(vidRes.length, 0);
  assert.ok(sender.messages.some((m) => m.code === 'missing_media_codec_metadata' && m.fatal === true));
});

test('emits keySyncNeeded at 5 consecutive decrypt failures before fatal 30-frame termination', async () => {
  const sender = createWorker();
  const receiver = createWorker();
  await setKey(sender, 'sync-s', roomKey);
  await setKey(receiver, 'sync-r', Uint8Array.from({ length: 32 }, (_, i) => 199 - i));
  const frames = Array.from({ length: 8 }, (_, i) => frame(undefined, i + 1));
  const enc = await transform(sender, 'encode', frames);
  const out = await transform(receiver, 'decode', enc);
  assert.equal(out.length, 0);
  assert.ok(receiver.messages.some((m) => m.kind === 'keySyncNeeded' && m.consecutiveFailures === 5));
  assert.ok(!receiver.messages.some((m) => m.fatal === true));
});

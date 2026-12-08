import { xchacha20poly1305 } from "@noble/ciphers/chacha.js";
import { ed25519, x25519 } from "@noble/curves/ed25519.js";
import { hkdf } from "@noble/hashes/hkdf.js";
import { sha256 } from "@noble/hashes/sha2.js";
import { argon2id } from "hash-wasm";

export interface UserKeyBundle {
  v: number;
  auth_seed: string;
  identity_seed: string;
  mlkem_seed?: string;
  room_keys: Record<string, string>;
}

const enc = new TextEncoder();
const dec = new TextDecoder();

export const ARGON2ID_PARAMS = Object.freeze({
  memorySize: 64 * 1024,
  iterations: 3,
  parallelism: 1,
  hashLength: 32,
  saltLength: 16,
});

export async function deriveKekFromPassword(password: string, salt: Uint8Array): Promise<Uint8Array> {
  const passwordLength = Array.from(password).length;
  if (passwordLength < 12 || passwordLength > 128) {
    throw new Error("Encryption password must contain 12–128 Unicode characters.");
  }
  if (salt.length !== ARGON2ID_PARAMS.saltLength) {
    throw new Error("Invalid password salt length.");
  }
  const result = await argon2id({
    password: new TextEncoder().encode(password),
    salt,
    iterations: ARGON2ID_PARAMS.iterations,
    parallelism: ARGON2ID_PARAMS.parallelism,
    memorySize: ARGON2ID_PARAMS.memorySize,
    hashLength: ARGON2ID_PARAMS.hashLength,
    outputType: "binary",
  });
  if (!(result instanceof Uint8Array) || result.length !== ARGON2ID_PARAMS.hashLength) {
    throw new Error("Argon2id returned an invalid key.");
  }
  return result;
}

export function randomBytes(len: number): Uint8Array {
  const b = new Uint8Array(len);
  crypto.getRandomValues(b);
  return b;
}

export function safeUUID(): string {
  if (typeof crypto !== "undefined" && typeof crypto.randomUUID === "function") {
    return crypto.randomUUID();
  }
  const b = randomBytes(16);
  b[6] = (b[6] & 0x0f) | 0x40;
  b[8] = (b[8] & 0x3f) | 0x80;
  const h = Array.from(b, (x) => x.toString(16).padStart(2, "0")).join("");
  return `${h.slice(0, 8)}-${h.slice(8, 12)}-${h.slice(12, 16)}-${h.slice(16, 20)}-${h.slice(20)}`;
}

export function b64uEncode(bytes: Uint8Array): string {
  let bin = "";
  for (let i = 0; i < bytes.length; i++) bin += String.fromCharCode(bytes[i]);
  return btoa(bin).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
}

export function b64uDecode(str: string): Uint8Array {
  const pad = str.length % 4 === 0 ? "" : "=".repeat(4 - (str.length % 4));
  const b64 = str.replace(/-/g, "+").replace(/_/g, "/") + pad;
  const bin = atob(b64);
  const out = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
  return out;
}

export function generateBundle(initialRoomKey?: Uint8Array): UserKeyBundle {
  const room_keys: Record<string, string> = {};
  if (initialRoomKey) room_keys["1"] = b64uEncode(initialRoomKey);
  return {
    v: 1,
    auth_seed: b64uEncode(randomBytes(32)),
    identity_seed: b64uEncode(randomBytes(32)),
    room_keys,
  };
}

export function authPublicKey(bundle: UserKeyBundle): Uint8Array {
  return ed25519.getPublicKey(b64uDecode(bundle.auth_seed));
}

export function identityPublicKey(bundle: UserKeyBundle): Uint8Array {
  return x25519.getPublicKey(b64uDecode(bundle.identity_seed));
}

export function encryptBundle(bundle: UserKeyBundle, key: Uint8Array): string {
  const nonce = randomBytes(24);
  const plain = enc.encode(JSON.stringify(bundle));
  const ct = xchacha20poly1305(key, nonce).encrypt(plain);
  return JSON.stringify({ n: b64uEncode(nonce), c: b64uEncode(ct) });
}

export function decryptBundle(encJson: string, key: Uint8Array): UserKeyBundle {
  const { n, c } = JSON.parse(encJson);
  const plain = xchacha20poly1305(key, b64uDecode(n)).decrypt(b64uDecode(c));
  return JSON.parse(dec.decode(plain));
}

export function decryptLegacyLoginBundle(encJson: string, syncKeyB64: string | null | undefined): UserKeyBundle {
  if (!syncKeyB64) {
    throw new Error("Server did not provide the legacy bundle key; refusing to generate replacement identity keys.");
  }
  return decryptBundle(encJson, b64uDecode(syncKeyB64));
}

export function sealRoomKey(roomKey: Uint8Array, recipientIdPub: Uint8Array): string {
  const ephPriv = randomBytes(32);
  const ephPub = x25519.getPublicKey(ephPriv);
  const shared = x25519.getSharedSecret(ephPriv, recipientIdPub);
  const wrapKey = hkdf(sha256, shared, ephPub, enc.encode("hc-seal-v1"), 32);
  const nonce = randomBytes(24);
  const ct = xchacha20poly1305(wrapKey, nonce, ephPub).encrypt(roomKey);
  return JSON.stringify({ epk: b64uEncode(ephPub), n: b64uEncode(nonce), c: b64uEncode(ct) });
}

export function unsealRoomKey(sealedJson: string, bundle: UserKeyBundle): Uint8Array {
  const { epk, n, c } = JSON.parse(sealedJson);
  const epkBytes = b64uDecode(epk);
  const shared = x25519.getSharedSecret(b64uDecode(bundle.identity_seed), epkBytes);
  const wrapKey = hkdf(sha256, shared, epkBytes, enc.encode("hc-seal-v1"), 32);
  return xchacha20poly1305(wrapKey, b64uDecode(n), epkBytes).decrypt(b64uDecode(c));
}

export function deriveSubkey(
  roomKey: Uint8Array,
  context8: string,
  subkeyId: number,
  salt?: Uint8Array,
): Uint8Array {
  return hkdf(sha256, roomKey, salt, enc.encode(`${context8}:${subkeyId}`), 32);
}

/** XChaCha20-Poly1305 packet format shared with the Flutter client: nonce(24) || ciphertext || tag. */
export function encryptAeadBytes(keyBytes: Uint8Array, plain: Uint8Array, aad: Uint8Array = new Uint8Array()): Uint8Array {
  if (keyBytes.length !== 32) throw new Error("AEAD key must be 32 bytes.");
  const nonce = randomBytes(24);
  const ciphertext = xchacha20poly1305(keyBytes, nonce, aad).encrypt(plain);
  const packet = new Uint8Array(24 + ciphertext.length);
  packet.set(nonce, 0);
  packet.set(ciphertext, 24);
  return packet;
}

export function decryptAeadBytes(keyBytes: Uint8Array, packet: Uint8Array, aad: Uint8Array = new Uint8Array()): Uint8Array {
  if (keyBytes.length !== 32) throw new Error("AEAD key must be 32 bytes.");
  if (packet.length < 40) throw new Error("AEAD packet is truncated.");
  const nonce = packet.subarray(0, 24);
  const ciphertext = packet.subarray(24);
  return xchacha20poly1305(keyBytes, nonce, aad).decrypt(ciphertext);
}

function pad256(data: Uint8Array): Uint8Array {
  const total = Math.ceil((data.length + 4) / 256) * 256;
  const out = new Uint8Array(total);
  new DataView(out.buffer).setUint32(0, data.length, false);
  out.set(data, 4);
  return out;
}

function unpad256(padded: Uint8Array): Uint8Array {
  if (padded.length < 4) throw new Error("invalid padded block");
  const len = new DataView(padded.buffer, padded.byteOffset, 4).getUint32(0, false);
  return padded.slice(4, 4 + len);
}

export function encryptMessage(
  roomKey: Uint8Array,
  messageId: string,
  senderDeviceId: string,
  epoch: number,
  body: Record<string, unknown>
): { ciphertext: string; nonce: string } {
  const msgKey = deriveSubkey(roomKey, "hc_msg01", 1);
  const nonce = randomBytes(24);
  const aad = enc.encode(`${messageId}|${senderDeviceId}|${epoch}`);
  const padded = pad256(enc.encode(JSON.stringify(body)));
  const ct = xchacha20poly1305(msgKey, nonce, aad).encrypt(padded);
  return { ciphertext: b64uEncode(ct), nonce: b64uEncode(nonce) };
}

export function decryptMessage(
  roomKey: Uint8Array,
  messageId: string,
  senderDeviceId: string,
  epoch: number,
  ciphertextB64: string,
  nonceB64: string
): Record<string, unknown> {
  const msgKey = deriveSubkey(roomKey, "hc_msg01", 1);
  const aad = enc.encode(`${messageId}|${senderDeviceId}|${epoch}`);
  const padded = xchacha20poly1305(msgKey, b64uDecode(nonceB64), aad).decrypt(b64uDecode(ciphertextB64));
  return JSON.parse(dec.decode(unpad256(padded)));
}

export function encryptSignal(
  roomKey: Uint8Array,
  callId: string,
  senderDeviceId: string,
  seq: number,
  payload: Record<string, unknown>
): { blob: string; nonce: string } {
  const sigKey = deriveSubkey(roomKey, "hc_sig01", 2);
  const nonce = randomBytes(24);
  const aad = enc.encode(`${callId}|${senderDeviceId}|${seq}`);
  const ct = xchacha20poly1305(sigKey, nonce, aad).encrypt(enc.encode(JSON.stringify(payload)));
  return { blob: b64uEncode(ct), nonce: b64uEncode(nonce) };
}

export function decryptSignal(
  roomKey: Uint8Array,
  callId: string,
  senderDeviceId: string,
  seq: number,
  blobB64: string,
  nonceB64: string
): Record<string, unknown> {
  const sigKey = deriveSubkey(roomKey, "hc_sig01", 2);
  const aad = enc.encode(`${callId}|${senderDeviceId}|${seq}`);
  const plain = xchacha20poly1305(sigKey, b64uDecode(nonceB64), aad).decrypt(b64uDecode(blobB64));
  return JSON.parse(dec.decode(plain));
}

export function encryptFileBytes(keyBytes: Uint8Array, plain: Uint8Array): Uint8Array {
  const nonce = randomBytes(24);
  const ct = xchacha20poly1305(keyBytes, nonce).encrypt(plain);
  const out = new Uint8Array(24 + ct.length);
  out.set(nonce, 0);
  out.set(ct, 24);
  return out;
}

export function decryptFileBytes(keyBytes: Uint8Array, packet: Uint8Array): Uint8Array {
  const nonce = packet.slice(0, 24);
  const ct = packet.slice(24);
  return xchacha20poly1305(keyBytes, nonce).decrypt(ct);
}

export function safetyCode(roomKey: Uint8Array): string {
  const sub = deriveSubkey(roomKey, "hc_saf01", 3);
  const groups: string[] = [];
  for (let i = 0; i < 6; i++) {
    const val =
      ((sub[i * 4] << 24) | (sub[i * 4 + 1] << 16) | (sub[i * 4 + 2] << 8) | sub[i * 4 + 3]) & 0x7fffffff;
    groups.push(String(val % 100000).padStart(5, "0"));
  }
  return groups.join(" ");
}

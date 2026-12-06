import { ml_kem1024 } from "@noble/post-quantum/ml-kem.js";
import { x25519 } from "@noble/curves/ed25519.js";
import { hkdf } from "@noble/hashes/hkdf.js";
import { sha384 } from "@noble/hashes/sha2.js";
import {
  b64uDecode,
  b64uEncode,
  decryptMessage,
  randomBytes,
  unsealRoomKey,
  type UserKeyBundle,
} from "./crypto";

export const HYBRID_SEAL_ALG_V2 = "X25519-MLKEM1024-AES256GCM-SHA384";
export const AES_GCM_NONCE_SIZE = 12;

const enc = new TextEncoder();
const dec = new TextDecoder();

function toArrayBuffer(bytes: Uint8Array): ArrayBuffer {
  const copy = new Uint8Array(bytes.byteLength);
  copy.set(bytes);
  return copy.buffer;
}

function pad256(data: Uint8Array): Uint8Array {
  const total = Math.max(256, Math.ceil((data.length + 4) / 256) * 256);
  const out = new Uint8Array(total);
  new DataView(out.buffer).setUint32(0, data.length, false);
  out.set(data, 4);
  return out;
}

function unpad256(padded: Uint8Array): Uint8Array {
  if (padded.length < 256 || padded.length % 256 !== 0) throw new Error("invalid padded block");
  const len = new DataView(padded.buffer, padded.byteOffset, 4).getUint32(0, false);
  if (len < 0 || 4 + len > padded.length) throw new Error("invalid padded block length");
  return padded.slice(4, 4 + len);
}

/**
 * Generate a FIPS 203 ML-KEM-1024 keypair from a 64-byte seed (interop-compatible with Go crypto/mlkem).
 * Returns { seed64: 64B, publicKey: 1568B, secretKey: 3168B }.
 */
export function generateMLKEM1024Keypair(
  seed64?: Uint8Array,
): { seed64: Uint8Array; publicKey: Uint8Array; secretKey: Uint8Array } {
  const seed = seed64 ? new Uint8Array(seed64) : randomBytes(64);
  if (seed.length !== 64) {
    throw new Error("ML-KEM-1024 FIPS 203 seed must be exactly 64 bytes.");
  }
  const { publicKey, secretKey } = ml_kem1024.keygen(seed);
  return { seed64: seed, publicKey, secretKey };
}

/** Hybrid Post-Quantum KEM room-key wrapping: X25519 + ML-KEM-1024 -> HKDF-SHA-384 -> AES-256-GCM. */
export async function sealRoomKeyHybridV2(
  roomKey32: Uint8Array,
  recipientX25519Pub32: Uint8Array,
  recipientMLKEM1024Pub: Uint8Array,
): Promise<string> {
  if (roomKey32.length !== 32 || recipientX25519Pub32.length !== 32 || recipientMLKEM1024Pub.length !== 1568) {
    throw new Error("Invalid key sizes for hybrid ML-KEM-1024 sealing.");
  }
  const ephPriv = randomBytes(32);
  const ephPub = x25519.getPublicKey(ephPriv);
  const x25519SS = x25519.getSharedSecret(ephPriv, recipientX25519Pub32);
  const { cipherText: kemCT, sharedSecret: mlkemSS } = ml_kem1024.encapsulate(recipientMLKEM1024Pub);

  const kemCTHash = sha384(kemCT);
  const salt = new Uint8Array(ephPub.length + kemCTHash.length);
  salt.set(ephPub, 0);
  salt.set(kemCTHash, ephPub.length);

  const ikm = new Uint8Array(x25519SS.length + mlkemSS.length);
  ikm.set(x25519SS, 0);
  ikm.set(mlkemSS, x25519SS.length);

  const wrapKeyBytes = hkdf(sha384, ikm, salt, enc.encode("hc-seal-v2"), 32);
  const aesKey = await crypto.subtle.importKey("raw", toArrayBuffer(wrapKeyBytes), { name: "AES-GCM" }, false, ["encrypt"]);
  const nonce = randomBytes(AES_GCM_NONCE_SIZE);
  const ctBuf = await crypto.subtle.encrypt(
    { name: "AES-GCM", iv: toArrayBuffer(nonce), additionalData: toArrayBuffer(salt) },
    aesKey,
    toArrayBuffer(roomKey32),
  );

  return JSON.stringify({
    v: 2,
    alg: HYBRID_SEAL_ALG_V2,
    epk: b64uEncode(ephPub),
    kem_ct: b64uEncode(kemCT),
    n: b64uEncode(nonce),
    c: b64uEncode(new Uint8Array(ctBuf)),
  });
}

/** Unseal a hybrid X25519 + ML-KEM-1024 room-key envelope. Accepts either a 64-byte FIPS 203 seed or a 3168-byte expanded secret key. */
export async function unsealRoomKeyHybridV2(
  sealedJson: string,
  identityPriv32: Uint8Array,
  mlkemKeyOrSeed: Uint8Array,
): Promise<Uint8Array> {
  if (identityPriv32.length !== 32) {
    throw new Error("Invalid X25519 identity private key length.");
  }
  const parsed = JSON.parse(sealedJson) as {
    v?: number;
    alg?: string;
    epk?: string;
    kem_ct?: string;
    n?: string;
    c?: string;
  };
  if (parsed.v !== 2 || parsed.alg !== HYBRID_SEAL_ALG_V2 || !parsed.epk || !parsed.kem_ct || !parsed.n || !parsed.c) {
    throw new Error("Invalid hybrid v2 sealed room key payload.");
  }
  const epkBytes = b64uDecode(parsed.epk);
  const kemCT = b64uDecode(parsed.kem_ct);
  const nonce = b64uDecode(parsed.n);
  const ct = b64uDecode(parsed.c);
  if (epkBytes.length !== 32 || kemCT.length !== 1568 || nonce.length !== AES_GCM_NONCE_SIZE) {
    throw new Error("Invalid hybrid v2 sealed room key parameters.");
  }

  let expandedSecretKey: Uint8Array;
  if (mlkemKeyOrSeed.length === 64) {
    expandedSecretKey = ml_kem1024.keygen(mlkemKeyOrSeed).secretKey;
  } else if (mlkemKeyOrSeed.length === 3168) {
    expandedSecretKey = mlkemKeyOrSeed;
  } else {
    throw new Error("Invalid ML-KEM-1024 secret key or seed length.");
  }

  const x25519SS = x25519.getSharedSecret(identityPriv32, epkBytes);
  const mlkemSS = ml_kem1024.decapsulate(kemCT, expandedSecretKey);

  const kemCTHash = sha384(kemCT);
  const salt = new Uint8Array(epkBytes.length + kemCTHash.length);
  salt.set(epkBytes, 0);
  salt.set(kemCTHash, epkBytes.length);

  const ikm = new Uint8Array(x25519SS.length + mlkemSS.length);
  ikm.set(x25519SS, 0);
  ikm.set(mlkemSS, x25519SS.length);

  const wrapKeyBytes = hkdf(sha384, ikm, salt, enc.encode("hc-seal-v2"), 32);
  const aesKey = await crypto.subtle.importKey("raw", toArrayBuffer(wrapKeyBytes), { name: "AES-GCM" }, false, ["decrypt"]);
  const plainBuf = await crypto.subtle.decrypt(
    { name: "AES-GCM", iv: toArrayBuffer(nonce), additionalData: toArrayBuffer(salt) },
    aesKey,
    toArrayBuffer(ct),
  );
  const roomKey = new Uint8Array(plainBuf);
  if (roomKey.length !== 32) {
    throw new Error("Invalid unsealed room key length.");
  }
  return roomKey;
}

/** Auto-dispatches v1 X25519 or v2 Hybrid X25519+ML-KEM-1024 room-key envelopes. Fails closed on unknown versions. */
export async function unsealRoomKeyAny(
  sealedJson: string,
  bundle: UserKeyBundle,
  mlkemKeyOrSeed?: Uint8Array,
): Promise<Uint8Array> {
  const probe = JSON.parse(sealedJson) as { v?: number };
  if (probe.v === undefined || probe.v === 1) {
    return unsealRoomKey(sealedJson, bundle);
  }
  if (probe.v === 2) {
    const keyMaterial = mlkemKeyOrSeed ?? (bundle.mlkem_seed ? b64uDecode(bundle.mlkem_seed) : undefined);
    if (!keyMaterial) {
      throw new Error("ML-KEM-1024 private key is required to unseal hybrid v2 room key.");
    }
    return unsealRoomKeyHybridV2(sealedJson, b64uDecode(bundle.identity_seed), keyMaterial);
  }
  throw new Error(`Unsupported sealed room key version: ${String(probe.v)}`);
}

/** CNSA 2.0-aligned AES-256-GCM + HKDF-SHA-384 message encryption (12-byte nonce, hc_msg03:1). */
export async function encryptMessageV3(
  roomKey: Uint8Array,
  messageId: string,
  senderDeviceId: string,
  epoch: number,
  body: Record<string, unknown>,
): Promise<{ ciphertext: string; nonce: string }> {
  const msgKeyBytes = hkdf(sha384, roomKey, undefined, enc.encode("hc_msg03:1"), 32);
  const aesKey = await crypto.subtle.importKey("raw", toArrayBuffer(msgKeyBytes), { name: "AES-GCM" }, false, ["encrypt"]);
  const nonce = randomBytes(AES_GCM_NONCE_SIZE);
  const aad = enc.encode(`${messageId}|${senderDeviceId}|${epoch}`);
  const padded = pad256(enc.encode(JSON.stringify(body)));
  const ctBuf = await crypto.subtle.encrypt(
    { name: "AES-GCM", iv: toArrayBuffer(nonce), additionalData: toArrayBuffer(aad) },
    aesKey,
    toArrayBuffer(padded),
  );
  return { ciphertext: b64uEncode(new Uint8Array(ctBuf)), nonce: b64uEncode(nonce) };
}

/** CNSA 2.0-aligned AES-256-GCM + HKDF-SHA-384 message decryption. */
export async function decryptMessageV3(
  roomKey: Uint8Array,
  messageId: string,
  senderDeviceId: string,
  epoch: number,
  ciphertextB64: string,
  nonceB64: string,
): Promise<Record<string, unknown>> {
  const nonce = b64uDecode(nonceB64);
  if (nonce.length !== AES_GCM_NONCE_SIZE) {
    throw new Error("Invalid AES-GCM nonce size.");
  }
  const msgKeyBytes = hkdf(sha384, roomKey, undefined, enc.encode("hc_msg03:1"), 32);
  const aesKey = await crypto.subtle.importKey("raw", toArrayBuffer(msgKeyBytes), { name: "AES-GCM" }, false, ["decrypt"]);
  const aad = enc.encode(`${messageId}|${senderDeviceId}|${epoch}`);
  const plainBuf = await crypto.subtle.decrypt(
    { name: "AES-GCM", iv: toArrayBuffer(nonce), additionalData: toArrayBuffer(aad) },
    aesKey,
    toArrayBuffer(b64uDecode(ciphertextB64)),
  );
  return JSON.parse(dec.decode(unpad256(new Uint8Array(plainBuf))));
}

/** Auto-detects v3 AES-256-GCM (12B nonce) vs v1 XChaCha20-Poly1305 (24B nonce). */
export async function decryptMessageAny(
  roomKey: Uint8Array,
  messageId: string,
  senderDeviceId: string,
  epoch: number,
  ciphertextB64: string,
  nonceB64: string,
): Promise<Record<string, unknown>> {
  const nonce = b64uDecode(nonceB64);
  if (nonce.length === AES_GCM_NONCE_SIZE) {
    return decryptMessageV3(roomKey, messageId, senderDeviceId, epoch, ciphertextB64, nonceB64);
  }
  return decryptMessage(roomKey, messageId, senderDeviceId, epoch, ciphertextB64, nonceB64);
}

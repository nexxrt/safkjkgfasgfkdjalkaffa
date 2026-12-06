import { describe, expect, it } from "vitest";
import { x25519 } from "@noble/curves/ed25519.js";
import { hkdf } from "@noble/hashes/hkdf.js";
import { sha256, sha384 } from "@noble/hashes/sha2.js";
import { b64uDecode, b64uEncode, encryptMessage, generateBundle, randomBytes, sealRoomKey } from "./crypto";
import {
  decryptMessageAny,
  decryptMessageV3,
  encryptMessageV3,
  generateMLKEM1024Keypair,
  sealRoomKeyHybridV2,
  unsealRoomKeyAny,
  unsealRoomKeyHybridV2,
} from "./pqc-crypto";

function toHex(bytes: Uint8Array): string {
  return Array.from(bytes, (b) => b.toString(16).padStart(2, "0")).join("");
}

describe("Post-Quantum ML-KEM-1024 + CNSA 2.0 AES-256-GCM crypto", () => {
  it("seals and unseals a room key with hybrid X25519 + ML-KEM-1024 (both 64B FIPS 203 seed and 3168B secret key)", async () => {
    const xPriv = randomBytes(32);
    const xPub = x25519.getPublicKey(xPriv);
    const kem = generateMLKEM1024Keypair();
    expect(kem.seed64.length).toBe(64);
    expect(kem.publicKey.length).toBe(1568);
    expect(kem.secretKey.length).toBe(3168);

    const roomKey = randomBytes(32);
    const sealed = await sealRoomKeyHybridV2(roomKey, xPub, kem.publicKey);

    // Unseal with 3168-byte expanded secret key
    const recoveredExpanded = await unsealRoomKeyHybridV2(sealed, xPriv, kem.secretKey);
    expect(b64uEncode(recoveredExpanded)).toBe(b64uEncode(roomKey));

    // Unseal with 64-byte FIPS 203 seed (Go server interop format)
    const recoveredSeed = await unsealRoomKeyHybridV2(sealed, xPriv, kem.seed64);
    expect(b64uEncode(recoveredSeed)).toBe(b64uEncode(roomKey));

    // Wrong ML-KEM key must fail closed
    const wrongKem = generateMLKEM1024Keypair();
    await expect(unsealRoomKeyHybridV2(sealed, xPriv, wrongKem.seed64)).rejects.toThrow();

    // Wrong X25519 key must also fail closed
    const wrongXPriv = randomBytes(32);
    await expect(unsealRoomKeyHybridV2(sealed, wrongXPriv, kem.seed64)).rejects.toThrow();

    // Tampering any envelope field (epk, kem_ct, n, c, alg) must fail closed
    const parsed = JSON.parse(sealed) as Record<string, unknown>;
    for (const field of ["epk", "kem_ct", "n", "c"]) {
      const cloned = { ...parsed };
      const bytes = b64uDecode(String(cloned[field]));
      bytes[0] ^= 0x01;
      cloned[field] = b64uEncode(bytes);
      await expect(unsealRoomKeyHybridV2(JSON.stringify(cloned), xPriv, kem.seed64)).rejects.toThrow();
    }
    await expect(
      unsealRoomKeyHybridV2(JSON.stringify({ ...parsed, alg: "X25519-NONE" }), xPriv, kem.seed64),
    ).rejects.toThrow();
  });

  it("auto-dispatches v1 and v2 via bundle.mlkem_seed and fails closed on unknown versions", async () => {
    const bundle = generateBundle();
    const kem = generateMLKEM1024Keypair();
    bundle.mlkem_seed = b64uEncode(kem.seed64);

    const xPub = x25519.getPublicKey(b64uDecode(bundle.identity_seed));
    const roomKey = randomBytes(32);

    // v1 unseal
    const sealedV1 = sealRoomKey(roomKey, xPub);
    const outV1 = await unsealRoomKeyAny(sealedV1, bundle);
    expect(b64uEncode(outV1)).toBe(b64uEncode(roomKey));

    // v2 unseal automatically reading bundle.mlkem_seed
    const sealedV2 = await sealRoomKeyHybridV2(roomKey, xPub, kem.publicKey);
    const outV2 = await unsealRoomKeyAny(sealedV2, bundle);
    expect(b64uEncode(outV2)).toBe(b64uEncode(roomKey));

    // Missing mlkem_seed must reject for v2
    const bundleNoPqc = { ...bundle, mlkem_seed: undefined };
    await expect(unsealRoomKeyAny(sealedV2, bundleNoPqc)).rejects.toThrow();

    // Unknown future version v=3 must fail closed (never downgrade to v1)
    await expect(unsealRoomKeyAny(JSON.stringify({ v: 3, epk: "aa", n: "bb", c: "cc" }), bundle)).rejects.toThrow();
  });

  it("encrypts/decrypts CNSA 2.0 v3 AES-256-GCM and remains backwards compatible with v1", async () => {
    const roomKey = randomBytes(32);
    const { ciphertext, nonce } = await encryptMessageV3(roomKey, "msg-v3-1", "dev-web", 2, {
      text: "CNSA 2.0 secret",
    });
    const decoded = await decryptMessageAny(roomKey, "msg-v3-1", "dev-web", 2, ciphertext, nonce);
    expect(decoded.text).toBe("CNSA 2.0 secret");

    // Wrong messageId, deviceId, epoch, tampered ciphertext, wrong nonce size all fail closed
    await expect(decryptMessageV3(roomKey, "msg-v3-2", "dev-web", 2, ciphertext, nonce)).rejects.toThrow();
    await expect(decryptMessageV3(roomKey, "msg-v3-1", "dev-other", 2, ciphertext, nonce)).rejects.toThrow();
    await expect(decryptMessageV3(roomKey, "msg-v3-1", "dev-web", 1, ciphertext, nonce)).rejects.toThrow();
    const ctBytes = b64uDecode(ciphertext);
    ctBytes[ctBytes.length - 1] ^= 0xff;
    await expect(decryptMessageV3(roomKey, "msg-v3-1", "dev-web", 2, b64uEncode(ctBytes), nonce)).rejects.toThrow();
    await expect(
      decryptMessageV3(roomKey, "msg-v3-1", "dev-web", 2, ciphertext, b64uEncode(new Uint8Array(24))),
    ).rejects.toThrow();

    // Legacy v1 XChaCha20-Poly1305 decrypts seamlessly via decryptMessageAny
    const v1 = encryptMessage(roomKey, "msg-v1-1", "dev-web", 1, { text: "Legacy v1 secret" });
    const decodedV1 = await decryptMessageAny(roomKey, "msg-v1-1", "dev-web", 1, v1.ciphertext, v1.nonce);
    expect(decodedV1.text).toBe("Legacy v1 secret");
  });

  it("matches Go server byte-for-byte deterministic interop vectors (HKDF-SHA-384, FIPS 203 ML-KEM-1024 seed64, AES-256-GCM v3)", async () => {
    // Exact pinned vectors mirrored in server/internal/e2ee/pqc_comprehensive_test.go::TestPQCDeterministicGoWebInteropVectors
    const fixedRoom = new Uint8Array(32);
    for (let i = 0; i < 32; i++) fixedRoom[i] = i;
    const fixedSeed = new Uint8Array(64);
    for (let i = 0; i < 64; i++) fixedSeed[i] = 0x10 + i;

    const derivedHex = toHex(hkdf(sha384, fixedRoom, undefined, new TextEncoder().encode("hc_msg03:1"), 32));
    expect(derivedHex).toBe("0ecd59e77fa375ec26252e787161846c57c211023d745024fd0b54c11afb041b");

    const kem = generateMLKEM1024Keypair(fixedSeed);
    expect(toHex(sha256(kem.publicKey))).toBe("df68a62439bef9c70130ec60543d44f4aa3f37e6cd043c2f19d9673065fa6a13");

    const goV3Nonce = "AQIDBAUGBwgJCgsM";
    const goV3Cipher =
      "-Q7TW4x0hOX1zh86JBX-pdIDOB8PqHl04xub4bCBjca1UlczSiTO6d1E6REXZBEh3RzBlXVvXHKLE-xd2aM0N4mMI2QVbIJ3IvafKeZgJ6CUJRkt2zuCYKMf8pNZZRBuZUw64Yhq5sjs1Cnwo-AOHWjYf_IYS8AWODoHpkM_mBWHB-fis5rio3mLjH7cwBFk1-sJ2Zyo345AlS9ZNs72bJ2uDZQVwxdgf6lON8U3mMILLXDRm_uZ5n5BJszbWPYjmfbzXQHFwwv_QEzJ9bzMqYwhBAb1sjh4qyyAcxTyVXukIMUtaTQ95HD_4vpExPePI2aojc6hfdKN7MhMe6JQLPGJ58_YOxC3R4Cp81_xUuI";
    const decrypted = await decryptMessageV3(fixedRoom, "vec-msg-1", "vec-dev-1", 7, goV3Cipher, goV3Nonce);
    expect(decrypted).toEqual({ text: "CNSA-2.0-INTEROP" });
  });
});

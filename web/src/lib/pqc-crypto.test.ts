import { describe, expect, it } from "vitest";
import { x25519 } from "@noble/curves/ed25519.js";
import { b64uEncode, encryptMessage, randomBytes } from "./crypto";
import {
  decryptMessageAny,
  encryptMessageV3,
  generateMLKEM1024Keypair,
  sealRoomKeyHybridV2,
  unsealRoomKeyHybridV2,
} from "./pqc-crypto";

describe("Post-Quantum ML-KEM-1024 + CNSA 2.0 AES-256-GCM crypto", () => {
  it("seals and unseals a room key with hybrid X25519 + ML-KEM-1024", async () => {
    const xPriv = randomBytes(32);
    const xPub = x25519.getPublicKey(xPriv);
    const kem = generateMLKEM1024Keypair();
    expect(kem.publicKey.length).toBe(1568);

    const roomKey = randomBytes(32);
    const sealed = await sealRoomKeyHybridV2(roomKey, xPub, kem.publicKey);
    const recovered = await unsealRoomKeyHybridV2(sealed, xPriv, kem.secretKey);
    expect(b64uEncode(recovered)).toBe(b64uEncode(roomKey));

    // Wrong ML-KEM key must fail closed
    const wrongKem = generateMLKEM1024Keypair();
    await expect(unsealRoomKeyHybridV2(sealed, xPriv, wrongKem.secretKey)).rejects.toThrow();

    // Wrong X25519 key must also fail closed
    const wrongXPriv = randomBytes(32);
    await expect(unsealRoomKeyHybridV2(sealed, wrongXPriv, kem.secretKey)).rejects.toThrow();
  });

  it("encrypts/decrypts CNSA 2.0 v3 AES-256-GCM and remains backwards compatible with v1", async () => {
    const roomKey = randomBytes(32);
    const { ciphertext, nonce } = await encryptMessageV3(roomKey, "msg-v3-1", "dev-web", 2, {
      text: "CNSA 2.0 secret",
    });
    const decoded = await decryptMessageAny(roomKey, "msg-v3-1", "dev-web", 2, ciphertext, nonce);
    expect(decoded.text).toBe("CNSA 2.0 secret");

    // Wrong epoch AAD fails closed
    await expect(decryptMessageAny(roomKey, "msg-v3-1", "dev-web", 1, ciphertext, nonce)).rejects.toThrow();

    // Legacy v1 XChaCha20-Poly1305 decrypts seamlessly via decryptMessageAny
    const v1 = encryptMessage(roomKey, "msg-v1-1", "dev-web", 1, { text: "Legacy v1 secret" });
    const decodedV1 = await decryptMessageAny(roomKey, "msg-v1-1", "dev-web", 1, v1.ciphertext, v1.nonce);
    expect(decodedV1.text).toBe("Legacy v1 secret");
  });
});

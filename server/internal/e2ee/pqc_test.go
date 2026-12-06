package e2ee

import (
	"crypto/ecdh"
	"crypto/rand"
	"testing"
)

func TestHybridPQCSealUnsealMLKEM1024(t *testing.T) {
	xPriv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	mlSeed, mlPub, err := GenerateMLKEM1024KeyPair()
	if err != nil {
		t.Fatal(err)
	}
	roomKey := make([]byte, KeySize)
	_, _ = rand.Read(roomKey)

	sealed, err := SealRoomKeyHybridV2(roomKey, xPriv.PublicKey().Bytes(), mlPub)
	if err != nil {
		t.Fatalf("SealRoomKeyHybridV2: %v", err)
	}
	unsealed, err := UnsealRoomKeyAny(sealed, xPriv.Bytes(), mlSeed)
	if err != nil {
		t.Fatalf("UnsealRoomKeyAny: %v", err)
	}
	if string(unsealed) != string(roomKey) {
		t.Fatalf("recovered room key mismatch")
	}

	// Tampered ML-KEM seed must fail closed
	wrongMLSeed, _, _ := GenerateMLKEM1024KeyPair()
	if _, err := UnsealRoomKeyHybridV2(sealed, xPriv.Bytes(), wrongMLSeed); err == nil {
		t.Fatal("expected failure with wrong ML-KEM-1024 private key")
	}
	// Tampered X25519 key must also fail closed (hybrid property!)
	wrongXPriv, _ := ecdh.X25519().GenerateKey(rand.Reader)
	if _, err := UnsealRoomKeyHybridV2(sealed, wrongXPriv.Bytes(), mlSeed); err == nil {
		t.Fatal("expected failure with wrong X25519 private key")
	}
}

func TestCNSA2MessageV3AES256GCMRoundTripAndAAD(t *testing.T) {
	roomKey := make([]byte, KeySize)
	_, _ = rand.Read(roomKey)

	ct, nonce, err := EncryptMessageV3(roomKey, "msg-cnsa-1", "dev-1", 3, map[string]any{"text": "CNSA 2.0 protected"})
	if err != nil {
		t.Fatalf("EncryptMessageV3: %v", err)
	}
	plain, err := DecryptMessageAny(roomKey, "msg-cnsa-1", "dev-1", 3, ct, nonce)
	if err != nil || plain["text"] != "CNSA 2.0 protected" {
		t.Fatalf("DecryptMessageAny v3 failed: err=%v plain=%v", err, plain)
	}
	// Wrong AAD epoch must fail closed
	if _, err := DecryptMessageAny(roomKey, "msg-cnsa-1", "dev-1", 2, ct, nonce); err == nil {
		t.Fatal("expected AAD mismatch failure on wrong epoch")
	}
	// Legacy v1 XChaCha20-Poly1305 still decrypts cleanly via DecryptMessageAny
	ct1, n1, err := EncryptMessage(roomKey, "msg-legacy-1", "dev-1", 1, map[string]any{"text": "Legacy v1"})
	if err != nil {
		t.Fatal(err)
	}
	plain1, err := DecryptMessageAny(roomKey, "msg-legacy-1", "dev-1", 1, ct1, n1)
	if err != nil || plain1["text"] != "Legacy v1" {
		t.Fatalf("DecryptMessageAny v1 fallback failed: err=%v plain=%v", err, plain1)
	}
}

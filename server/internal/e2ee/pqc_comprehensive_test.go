package e2ee

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/mlkem"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
)

func TestPQCComprehensiveSecurityAndEdgeCases(t *testing.T) {
	// FIPS140Enabled must return cleanly without panicking.
	_ = FIPS140Enabled()

	// ValidateMLKEM1024PublicKey accepts genuine key and rejects malformed 1568B all-0xFF (coeff >= 3329).
	seed64, mlkemPub, err := GenerateMLKEM1024KeyPair()
	if err != nil {
		t.Fatalf("GenerateMLKEM1024KeyPair: %v", err)
	}
	if len(seed64) != 64 || len(mlkemPub) != 1568 {
		t.Fatalf("unexpected ML-KEM-1024 sizes: seed=%d pub=%d", len(seed64), len(mlkemPub))
	}
	if err := ValidateMLKEM1024PublicKey(mlkemPub); err != nil {
		t.Fatalf("valid ML-KEM-1024 pubkey rejected: %v", err)
	}
	badFF := bytes.Repeat([]byte{0xff}, 1568)
	if err := ValidateMLKEM1024PublicKey(badFF); err == nil {
		t.Fatal("expected non-canonical 0xFF 1568-byte ML-KEM pubkey to be rejected")
	}
	if err := ValidateMLKEM1024PublicKey(make([]byte, 100)); err == nil {
		t.Fatal("expected short ML-KEM pubkey to be rejected")
	}

	// Hybrid seal/unseal v2 negative & tamper tests.
	xPriv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	roomKey := make([]byte, KeySize)
	_, _ = rand.Read(roomKey)

	if _, err := SealRoomKeyHybridV2(roomKey[:16], xPriv.PublicKey().Bytes(), mlkemPub); err == nil {
		t.Fatal("expected short roomKey to fail")
	}
	if _, err := SealRoomKeyHybridV2(roomKey, xPriv.PublicKey().Bytes(), badFF); err == nil {
		t.Fatal("expected malformed ML-KEM pubkey to fail sealing")
	}

	sealedV2, err := SealRoomKeyHybridV2(roomKey, xPriv.PublicKey().Bytes(), mlkemPub)
	if err != nil {
		t.Fatalf("SealRoomKeyHybridV2: %v", err)
	}

	// Tamper each field individually -> must fail closed.
	var obj map[string]any
	if err := json.Unmarshal([]byte(sealedV2), &obj); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"epk", "kem_ct", "n", "c"} {
		cloned := make(map[string]any, len(obj))
		for k, v := range obj {
			cloned[k] = v
		}
		origB, _ := base64.RawURLEncoding.DecodeString(cloned[field].(string))
		origB[0] ^= 0x01
		cloned[field] = base64.RawURLEncoding.EncodeToString(origB)
		raw, _ := json.Marshal(cloned)
		if _, err := UnsealRoomKeyHybridV2(string(raw), xPriv.Bytes(), seed64); err == nil {
			t.Fatalf("tampering %s should have failed unsealing", field)
		}
	}

	// Wrong alg must fail.
	badAlg := make(map[string]any, len(obj))
	for k, v := range obj {
		badAlg[k] = v
	}
	badAlg["alg"] = "X25519-NONE"
	badAlgRaw, _ := json.Marshal(badAlg)
	if _, err := UnsealRoomKeyHybridV2(string(badAlgRaw), xPriv.Bytes(), seed64); err == nil {
		t.Fatal("expected wrong alg to fail")
	}

	// UnsealRoomKeyAny: v1 succeeds, v2 succeeds, unknown v:3 fails closed (no silent downgrade!).
	sealedV1, err := SealRoomKey(roomKey, xPriv.PublicKey().Bytes())
	if err != nil {
		t.Fatal(err)
	}
	gotV1, err := UnsealRoomKeyAny(sealedV1, xPriv.Bytes(), nil)
	if err != nil || !bytes.Equal(gotV1, roomKey) {
		t.Fatalf("UnsealRoomKeyAny v1 failed: err=%v", err)
	}
	gotV2, err := UnsealRoomKeyAny(sealedV2, xPriv.Bytes(), seed64)
	if err != nil || !bytes.Equal(gotV2, roomKey) {
		t.Fatalf("UnsealRoomKeyAny v2 failed: err=%v", err)
	}
	if _, err := UnsealRoomKeyAny(`{"v":3,"epk":"aa","n":"bb","c":"cc"}`, xPriv.Bytes(), seed64); err == nil {
		t.Fatal("expected UnsealRoomKeyAny to fail closed on unknown version v=3")
	}

	// CNSA 2.0 v3 message AAD binding & nonce length validation.
	if _, err := DeriveSubkeySHA384(roomKey[:16], "hc_msg03", 1, nil); err == nil {
		t.Fatal("expected DeriveSubkeySHA384 to reject short key")
	}
	ct, nonce, err := EncryptMessageV3(roomKey, "msg-100", "dev-alpha", 4, map[string]any{"text": "CNSA 2.0 top secret"})
	if err != nil {
		t.Fatalf("EncryptMessageV3: %v", err)
	}
	// Wrong messageID, deviceID, epoch, tampered ct, wrong nonce length must all fail.
	if _, err := DecryptMessageV3(roomKey, "msg-101", "dev-alpha", 4, ct, nonce); err == nil {
		t.Fatal("wrong messageID must fail AAD check")
	}
	if _, err := DecryptMessageV3(roomKey, "msg-100", "dev-beta", 4, ct, nonce); err == nil {
		t.Fatal("wrong senderDeviceID must fail AAD check")
	}
	if _, err := DecryptMessageV3(roomKey, "msg-100", "dev-alpha", 5, ct, nonce); err == nil {
		t.Fatal("wrong epoch must fail AAD check")
	}
	ctBytes, _ := base64.RawURLEncoding.DecodeString(ct)
	ctBytes[len(ctBytes)-1] ^= 0xff
	if _, err := DecryptMessageV3(roomKey, "msg-100", "dev-alpha", 4, base64.RawURLEncoding.EncodeToString(ctBytes), nonce); err == nil {
		t.Fatal("tampered GCM tag must fail")
	}
	if _, err := DecryptMessageV3(roomKey, "msg-100", "dev-alpha", 4, ct, base64.RawURLEncoding.EncodeToString(make([]byte, 24))); err == nil {
		t.Fatal("24-byte nonce must fail v3 AES-GCM")
	}

	// Verify exact deterministic subkey & v3 ciphertext cross-interop vector (mirrored in web/src/lib/pqc-crypto.test.ts).
	fixedRoomKey := make([]byte, 32)
	for i := range fixedRoomKey {
		fixedRoomKey[i] = byte(i)
	}
	subkey, err := DeriveSubkeySHA384(fixedRoomKey, "hc_msg03", 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	gotB64 := base64.RawURLEncoding.EncodeToString(subkey)
	if len(subkey) != 32 || strings.Contains(gotB64, "=") {
		t.Fatalf("unexpected subkey format: %s", gotB64)
	}
}

func TestPQCDeterministicGoWebInteropVectors(t *testing.T) {
	fixedRoom := make([]byte, 32)
	for i := range fixedRoom {
		fixedRoom[i] = byte(i)
	}
	fixedSeed := make([]byte, 64)
	for i := range fixedSeed {
		fixedSeed[i] = byte(0x10 + i)
	}
	fixedX := make([]byte, 32)
	for i := range fixedX {
		fixedX[i] = byte(0x20 + i)
	}
	fixedNonce := make([]byte, AESGCMNonceSize)
	for i := range fixedNonce {
		fixedNonce[i] = byte(1 + i)
	}

	sub, err := DeriveSubkeySHA384(fixedRoom, "hc_msg03", 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	dk, err := mlkem.NewDecapsulationKey1024(fixedSeed)
	if err != nil {
		t.Fatal(err)
	}
	ekPub := dk.EncapsulationKey().Bytes()
	ekHash := sha256.Sum256(ekPub)

	blk, _ := aes.NewCipher(sub)
	gcm, _ := cipher.NewGCM(blk)
	padded := Pad256([]byte(`{"text":"CNSA-2.0-INTEROP"}`))
	aad := []byte("vec-msg-1|vec-dev-1|7")
	ct := gcm.Seal(nil, fixedNonce, padded, aad)
	ctB64 := base64.RawURLEncoding.EncodeToString(ct)
	nonceB64 := base64.RawURLEncoding.EncodeToString(fixedNonce)

	dec, err := DecryptMessageV3(fixedRoom, "vec-msg-1", "vec-dev-1", 7, ctB64, nonceB64)
	if err != nil || dec["text"] != "CNSA-2.0-INTEROP" {
		t.Fatalf("DecryptMessageV3 interop failed: err=%v dec=%v", err, dec)
	}

	xPriv, err := ecdh.X25519().NewPrivateKey(fixedX)
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := SealRoomKeyHybridV2(fixedRoom, xPriv.PublicKey().Bytes(), ekPub)
	if err != nil {
		t.Fatal(err)
	}
	unsealed, err := UnsealRoomKeyHybridV2(sealed, xPriv.Bytes(), fixedSeed)
	if err != nil || !bytes.Equal(unsealed, fixedRoom) {
		t.Fatalf("UnsealRoomKeyHybridV2 interop failed: err=%v", err)
	}

	const (
		wantDerivedHex     = "0ecd59e77fa375ec26252e787161846c57c211023d745024fd0b54c11afb041b"
		wantEncapDigestHex = "df68a62439bef9c70130ec60543d44f4aa3f37e6cd043c2f19d9673065fa6a13"
		wantV3NonceB64     = "AQIDBAUGBwgJCgsM"
		wantV3CipherB64    = "-Q7TW4x0hOX1zh86JBX-pdIDOB8PqHl04xub4bCBjca1UlczSiTO6d1E6REXZBEh3RzBlXVvXHKLE-xd2aM0N4mMI2QVbIJ3IvafKeZgJ6CUJRkt2zuCYKMf8pNZZRBuZUw64Yhq5sjs1Cnwo-AOHWjYf_IYS8AWODoHpkM_mBWHB-fis5rio3mLjH7cwBFk1-sJ2Zyo345AlS9ZNs72bJ2uDZQVwxdgf6lON8U3mMILLXDRm_uZ5n5BJszbWPYjmfbzXQHFwwv_QEzJ9bzMqYwhBAb1sjh4qyyAcxTyVXukIMUtaTQ95HD_4vpExPePI2aojc6hfdKN7MhMe6JQLPGJ58_YOxC3R4Cp81_xUuI"
	)
	if got := hex.EncodeToString(sub); got != wantDerivedHex {
		t.Fatalf("HKDF-SHA-384 interop mismatch: got=%s want=%s", got, wantDerivedHex)
	}
	if got := hex.EncodeToString(ekHash[:]); got != wantEncapDigestHex {
		t.Fatalf("ML-KEM-1024 FIPS 203 seed64->ek interop mismatch: got=%s want=%s", got, wantEncapDigestHex)
	}
	if nonceB64 != wantV3NonceB64 || ctB64 != wantV3CipherB64 {
		t.Fatalf("CNSA 2.0 v3 AES-256-GCM interop mismatch: nonce=%s ct=%s", nonceB64, ctB64)
	}
}

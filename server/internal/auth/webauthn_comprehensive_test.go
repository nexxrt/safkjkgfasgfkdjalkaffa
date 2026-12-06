package auth

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/binary"
	"encoding/json"
	"testing"
	"time"
)

func buildWebAuthnAuthData(rpID string, flags byte, signCount uint32) []byte {
	authData := make([]byte, 37)
	rpHash := sha256.Sum256([]byte(rpID))
	copy(authData[:32], rpHash[:])
	authData[32] = flags
	binary.BigEndian.PutUint32(authData[33:37], signCount)
	return authData
}

func TestWebAuthnComprehensiveSecurityGuards(t *testing.T) {
	// 1. Ed25519 (COSE alg -8) raw & SPKI verification.
	edPub, edPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	edSPKI, err := x509.MarshalPKIXPublicKey(edPub)
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateWebAuthnPublicKey(edPub, -8); err != nil {
		t.Fatalf("raw Ed25519 pubkey should validate: %v", err)
	}
	if err := ValidateWebAuthnPublicKey(edSPKI, -8); err != nil {
		t.Fatalf("SPKI Ed25519 pubkey should validate: %v", err)
	}
	if err := ValidateWebAuthnPublicKey([]byte("not-a-key"), -7); err == nil {
		t.Fatal("malformed P-256 key must be rejected")
	}
	if err := ValidateWebAuthnPublicKey(edSPKI, -999); err == nil {
		t.Fatal("unsupported algorithm must be rejected")
	}

	// Uncompressed SEC1 P-256 point (65B: 0x04 || X || Y) support.
	ecPriv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sec1 := make([]byte, 65)
	sec1[0] = 0x04
	ecPriv.PublicKey.X.FillBytes(sec1[1:33])
	ecPriv.PublicKey.Y.FillBytes(sec1[33:65])
	if err := ValidateWebAuthnPublicKey(sec1, -7); err != nil {
		t.Fatalf("SEC1 uncompressed P-256 key should validate: %v", err)
	}

	// 2. ClientDataJSON guards: crossOrigin=true, http://evil.com vs http://localhost, wrong type/challenge.
	cdCross, _ := json.Marshal(map[string]any{
		"type":        "webauthn.get",
		"challenge":   "chal-1",
		"origin":      "https://hc.nexxrt.com",
		"crossOrigin": true,
	})
	if err := VerifyWebAuthnClientData(cdCross, "webauthn.get", "chal-1", "https://hc.nexxrt.com"); err == nil {
		t.Fatal("crossOrigin=true must be rejected")
	}
	cdHttpEvil, _ := json.Marshal(map[string]any{
		"type":      "webauthn.get",
		"challenge": "chal-1",
		"origin":    "http://evil.example",
	})
	if err := VerifyWebAuthnClientData(cdHttpEvil, "webauthn.get", "chal-1", "http://evil.example"); err == nil {
		t.Fatal("non-localhost http origin must be rejected")
	}
	cdLocal, _ := json.Marshal(map[string]any{
		"type":      "webauthn.get",
		"challenge": "chal-1",
		"origin":    "http://localhost:8080",
	})
	if err := VerifyWebAuthnClientData(cdLocal, "webauthn.get", "chal-1", "http://localhost:8080"); err != nil {
		t.Fatalf("http://localhost origin should be allowed: %v", err)
	}

	// 3. Ed25519 assertion verification + UV flag enforcement + signCount==0 rollback guard!
	clientData, _ := json.Marshal(map[string]any{
		"type":      "webauthn.get",
		"challenge": "chal-ed",
		"origin":    "https://hc.nexxrt.com",
	})
	cHash := sha256.Sum256(clientData)

	signEd := func(ad []byte) []byte {
		msg := append(append([]byte{}, ad...), cHash[:]...)
		return ed25519.Sign(edPriv, msg)
	}

	// Valid UV+UP assertion with signCount=0 when prev=0 (software authenticator without counter).
	ad0 := buildWebAuthnAuthData("hc.nexxrt.com", webAuthnFlagUserPresent|webAuthnFlagUserVerified, 0)
	if sc, err := VerifyWebAuthnAssertion(edSPKI, -8, ad0, clientData, signEd(ad0), "hc.nexxrt.com", 0); err != nil || sc != 0 {
		t.Fatalf("expected valid Ed25519 signCount=0/prev=0 assertion, got sc=%d err=%v", sc, err)
	}

	// CRITICAL REGRESSION: signCount=0 against prevSignCount=5 MUST FAIL (W3C WebAuthn §7.2 step 21)!
	if _, err := VerifyWebAuthnAssertion(edSPKI, -8, ad0, clientData, signEd(ad0), "hc.nexxrt.com", 5); err == nil {
		t.Fatal("signCount=0 rollback against prevSignCount=5 MUST fail closed")
	}

	// CRITICAL REGRESSION: UV=0 (only UP set) MUST FAIL for passwordless passkey login!
	adNoUV := buildWebAuthnAuthData("hc.nexxrt.com", webAuthnFlagUserPresent, 6)
	if _, err := VerifyWebAuthnAssertion(edSPKI, -8, adNoUV, clientData, signEd(adNoUV), "hc.nexxrt.com", 5); err == nil {
		t.Fatal("assertion without User Verified (UV) flag MUST fail closed")
	}

	// UP=0 MUST FAIL.
	adNoUP := buildWebAuthnAuthData("hc.nexxrt.com", webAuthnFlagUserVerified, 6)
	if _, err := VerifyWebAuthnAssertion(edSPKI, -8, adNoUP, clientData, signEd(adNoUP), "hc.nexxrt.com", 5); err == nil {
		t.Fatal("assertion without User Present (UP) flag MUST fail closed")
	}

	// Registration authData validation.
	if err := VerifyWebAuthnRegistrationAuthData(ad0, "hc.nexxrt.com"); err != nil {
		t.Fatalf("valid registration authData rejected: %v", err)
	}
	if err := VerifyWebAuthnRegistrationAuthData(ad0, "other.example"); err == nil {
		t.Fatal("registration authData rpIdHash mismatch must fail")
	}

	// 4. Challenge purpose mismatch & pruning in pruneLocked.
	am := NewManager()
	ch, err := am.NewWebAuthnChallenge("u-1", "register", "https://hc.nexxrt.com", "hc.nexxrt.com")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := am.ConsumeWebAuthnChallenge(ch.Challenge, "login"); err == nil {
		t.Fatal("challenge purpose mismatch must fail")
	}
	ch2, _ := am.NewWebAuthnChallenge("u-1", "login", "https://hc.nexxrt.com", "hc.nexxrt.com")
	am.mu.Lock()
	expired := am.webAuthnChallenges[ch2.Challenge]
	expired.ExpiresAt = time.Now().Add(-time.Minute)
	am.webAuthnChallenges[ch2.Challenge] = expired
	am.pruneLocked(time.Now())
	_, stillPresent := am.webAuthnChallenges[ch2.Challenge]
	am.mu.Unlock()
	if stillPresent {
		t.Fatal("pruneLocked failed to evict expired WebAuthn challenges")
	}
}

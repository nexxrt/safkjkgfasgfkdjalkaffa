package auth

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/binary"
	"encoding/json"
	"testing"
)

func TestWebAuthnES256AssertionAndSignCountGuard(t *testing.T) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	spki, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		t.Fatal(err)
	}

	am := NewManager()
	ch, err := am.NewWebAuthnChallenge("u-1", "login", "https://hc.nexxrt.com", "hc.nexxrt.com")
	if err != nil {
		t.Fatal(err)
	}
	consumed, err := am.ConsumeWebAuthnChallenge(ch.Challenge, "login")
	if err != nil {
		t.Fatal(err)
	}
	// Replay must fail closed
	if _, err := am.ConsumeWebAuthnChallenge(ch.Challenge, "login"); err == nil {
		t.Fatal("expected single-use challenge replay to fail")
	}

	clientData, _ := json.Marshal(map[string]string{
		"type":      "webauthn.get",
		"challenge": consumed.Challenge,
		"origin":    "https://hc.nexxrt.com",
	})
	if err := VerifyWebAuthnClientData(clientData, "webauthn.get", consumed.Challenge, "https://hc.nexxrt.com"); err != nil {
		t.Fatalf("VerifyWebAuthnClientData: %v", err)
	}
	if err := VerifyWebAuthnClientData(clientData, "webauthn.get", consumed.Challenge, "https://evil.example"); err == nil {
		t.Fatal("expected origin mismatch to fail")
	}

	authData := make([]byte, 37)
	rpHash := sha256.Sum256([]byte("hc.nexxrt.com"))
	copy(authData[:32], rpHash[:])
	authData[32] = webAuthnFlagUserPresent | webAuthnFlagUserVerified
	binary.BigEndian.PutUint32(authData[33:37], 5)

	cHash := sha256.Sum256(clientData)
	signed := append(append([]byte{}, authData...), cHash[:]...)
	digest := sha256.Sum256(signed)
	sig, err := ecdsa.SignASN1(rand.Reader, priv, digest[:])
	if err != nil {
		t.Fatal(err)
	}

	sc, err := VerifyWebAuthnAssertion(spki, -7, authData, clientData, sig, "hc.nexxrt.com", 4)
	if err != nil || sc != 5 {
		t.Fatalf("expected valid assertion with signCount=5, got sc=%d err=%v", sc, err)
	}
	// Cloned authenticator signCount regression must fail closed
	if _, err := VerifyWebAuthnAssertion(spki, -7, authData, clientData, sig, "hc.nexxrt.com", 5); err == nil {
		t.Fatal("expected signCount regression failure")
	}
}

package auth

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"math/big"
	"net/url"
	"strings"
	"time"
)

const (
	WebAuthnChallengeTTL            = 2 * time.Minute
	maxOutstandingWebAuthnChal      = 1024
	webAuthnFlagUserPresent    byte = 0x01
	webAuthnFlagUserVerified   byte = 0x04
)

// WebAuthnChallenge tracks an in-flight registration or authentication ceremony.
type WebAuthnChallenge struct {
	Challenge string
	UserID    string
	Purpose   string // "register" or "login"
	Origin    string
	RPID      string
	ExpiresAt time.Time
}

// NewWebAuthnChallenge issues a single-use random 32-byte base64url WebAuthn challenge.
func (m *Manager) NewWebAuthnChallenge(userID, purpose, origin, rpID string) (WebAuthnChallenge, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return WebAuthnChallenge{}, err
	}
	ch := WebAuthnChallenge{
		Challenge: base64.RawURLEncoding.EncodeToString(b),
		UserID:    userID,
		Purpose:   purpose,
		Origin:    strings.TrimRight(strings.TrimSpace(origin), "/"),
		RPID:      strings.ToLower(strings.TrimSpace(rpID)),
		ExpiresAt: time.Now().Add(WebAuthnChallengeTTL),
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	if m.webAuthnChallenges == nil {
		m.webAuthnChallenges = make(map[string]WebAuthnChallenge)
	}
	for k, v := range m.webAuthnChallenges {
		if !v.ExpiresAt.After(now) {
			delete(m.webAuthnChallenges, k)
		}
	}
	if len(m.webAuthnChallenges) >= maxOutstandingWebAuthnChal {
		return WebAuthnChallenge{}, ErrChallengeCapacity
	}
	m.webAuthnChallenges[ch.Challenge] = ch
	return ch, nil
}

// ConsumeWebAuthnChallenge retrieves and invalidates a WebAuthn challenge atomically.
func (m *Manager) ConsumeWebAuthnChallenge(challenge, expectedPurpose string) (WebAuthnChallenge, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.webAuthnChallenges == nil {
		return WebAuthnChallenge{}, errors.New("unknown webauthn challenge")
	}
	ch, ok := m.webAuthnChallenges[challenge]
	if !ok {
		return WebAuthnChallenge{}, errors.New("unknown webauthn challenge")
	}
	delete(m.webAuthnChallenges, challenge)
	if !ch.ExpiresAt.After(time.Now()) {
		return WebAuthnChallenge{}, errors.New("webauthn challenge expired")
	}
	if ch.Purpose != expectedPurpose {
		return WebAuthnChallenge{}, errors.New("webauthn challenge purpose mismatch")
	}
	return ch, nil
}

type webAuthnClientData struct {
	Type        string `json:"type"`
	Challenge   string `json:"challenge"`
	Origin      string `json:"origin"`
	CrossOrigin bool   `json:"crossOrigin"`
}

// VerifyWebAuthnClientData validates W3C WebAuthn clientDataJSON type, challenge, origin, and rejects crossOrigin ceremonies.
func VerifyWebAuthnClientData(clientDataBytes []byte, expectedType, expectedChallenge, expectedOrigin string) error {
	var cd webAuthnClientData
	if err := json.Unmarshal(clientDataBytes, &cd); err != nil {
		return errors.New("invalid clientDataJSON")
	}
	if cd.CrossOrigin {
		return errors.New("cross-origin webauthn ceremony not allowed")
	}
	if cd.Type != expectedType {
		return errors.New("unexpected webauthn ceremony type")
	}
	if subtle.ConstantTimeCompare([]byte(cd.Challenge), []byte(expectedChallenge)) != 1 {
		return errors.New("webauthn challenge mismatch")
	}
	gotOrigin := strings.TrimRight(strings.TrimSpace(cd.Origin), "/")
	wantOrigin := strings.TrimRight(strings.TrimSpace(expectedOrigin), "/")
	if gotOrigin == "" || !strings.EqualFold(gotOrigin, wantOrigin) {
		return errors.New("webauthn origin mismatch")
	}
	u, err := url.Parse(gotOrigin)
	if err != nil || (u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1"))) {
		return errors.New("webauthn origin scheme not allowed")
	}
	return nil
}

// ValidateWebAuthnPublicKey verifies that pubKeySPKI parses cleanly as an ES256 (P-256) or EdDSA (Ed25519) key.
func ValidateWebAuthnPublicKey(pubKeySPKI []byte, alg int) error {
	switch alg {
	case -7:
		_, err := parseP256PublicKey(pubKeySPKI)
		return err
	case -8:
		_, err := parseEd25519PublicKey(pubKeySPKI)
		return err
	default:
		return errors.New("unsupported COSE algorithm (expected ES256=-7 or EdDSA=-8)")
	}
}

// VerifyWebAuthnRegistrationAuthData validates optional authenticatorData supplied during registration.
func VerifyWebAuthnRegistrationAuthData(authData []byte, expectedRPID string) error {
	if len(authData) < 37 {
		return errors.New("authenticatorData too short")
	}
	rpHash := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(expectedRPID))))
	if subtle.ConstantTimeCompare(authData[:32], rpHash[:]) != 1 {
		return errors.New("rpIdHash mismatch")
	}
	if authData[32]&webAuthnFlagUserPresent == 0 {
		return errors.New("user presence flag not set")
	}
	return nil
}

// VerifyWebAuthnAssertion verifies an ES256 (SPKI/DER P-256) or Ed25519 (raw/SPKI) WebAuthn assertion
// against authenticatorData, clientDataJSON, rpID, previous signCount, and signature.
func VerifyWebAuthnAssertion(
	pubKeySPKI []byte,
	alg int,
	authData []byte,
	clientDataJSON []byte,
	signature []byte,
	expectedRPID string,
	prevSignCount uint32,
) (uint32, error) {
	if len(authData) < 37 {
		return 0, errors.New("authenticatorData too short")
	}
	rpHash := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(expectedRPID))))
	if subtle.ConstantTimeCompare(authData[:32], rpHash[:]) != 1 {
		return 0, errors.New("rpIdHash mismatch")
	}
	flags := authData[32]
	if flags&webAuthnFlagUserPresent == 0 {
		return 0, errors.New("user presence flag not set")
	}
	if flags&webAuthnFlagUserVerified == 0 {
		return 0, errors.New("user verification flag not set")
	}
	signCount := binary.BigEndian.Uint32(authData[33:37])
	// W3C WebAuthn §7.2 step 21: if either counter is non-zero, signCount must strictly increase.
	if (prevSignCount > 0 || signCount > 0) && signCount <= prevSignCount {
		return 0, errors.New("authenticator signCount regression detected")
	}

	clientHash := sha256.Sum256(clientDataJSON)
	signedData := make([]byte, 0, len(authData)+len(clientHash))
	signedData = append(signedData, authData...)
	signedData = append(signedData, clientHash[:]...)

	switch alg {
	case -7: // COSE ES256 (ECDSA P-256 + SHA-256)
		pub, err := parseP256PublicKey(pubKeySPKI)
		if err != nil {
			return 0, err
		}
		digest := sha256.Sum256(signedData)
		if !ecdsa.VerifyASN1(pub, digest[:], signature) {
			return 0, errors.New("invalid ES256 assertion signature")
		}
		return signCount, nil
	case -8: // COSE EdDSA (Ed25519)
		pub, err := parseEd25519PublicKey(pubKeySPKI)
		if err != nil {
			return 0, err
		}
		if !ed25519.Verify(pub, signedData, signature) {
			return 0, errors.New("invalid Ed25519 assertion signature")
		}
		return signCount, nil
	default:
		return 0, errors.New("unsupported COSE algorithm (expected ES256=-7 or EdDSA=-8)")
	}
}

func parseP256PublicKey(raw []byte) (*ecdsa.PublicKey, error) {
	if anyPub, err := x509.ParsePKIXPublicKey(raw); err == nil {
		if ecPub, ok := anyPub.(*ecdsa.PublicKey); ok && ecPub.Curve == elliptic.P256() {
			return ecPub, nil
		}
	}
	// Fallback: uncompressed SEC1 point 0x04 || X(32) || Y(32)
	if len(raw) == 65 && raw[0] == 0x04 {
		x := new(big.Int).SetBytes(raw[1:33])
		y := new(big.Int).SetBytes(raw[33:65])
		if elliptic.P256().IsOnCurve(x, y) {
			return &ecdsa.PublicKey{Curve: elliptic.P256(), X: x, Y: y}, nil
		}
	}
	return nil, errors.New("invalid P-256 public key")
}

func parseEd25519PublicKey(raw []byte) (ed25519.PublicKey, error) {
	if len(raw) == ed25519.PublicKeySize {
		return ed25519.PublicKey(raw), nil
	}
	if anyPub, err := x509.ParsePKIXPublicKey(raw); err == nil {
		if edPub, ok := anyPub.(ed25519.PublicKey); ok {
			return edPub, nil
		}
	}
	return nil, errors.New("invalid Ed25519 public key")
}

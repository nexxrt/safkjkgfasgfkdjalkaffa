package e2ee

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/fips140"
	"crypto/hkdf"
	"crypto/mlkem"
	"crypto/rand"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
)

const (
	// AESGCMNonceSize is the standard 12-byte NIST SP 800-38D AES-256-GCM nonce length.
	AESGCMNonceSize = 12
	// HybridSealAlgV2 identifies the FIPS 203 ML-KEM-1024 + X25519 hybrid seal format.
	HybridSealAlgV2 = "X25519-MLKEM1024-AES256GCM-SHA384"
)

// FIPS140Enabled reports whether the Go cryptographic module is running in FIPS 140-3 mode.
func FIPS140Enabled() bool {
	return fips140.Enabled()
}

type sealedRoomKeyV2JSON struct {
	V     int    `json:"v"`
	Alg   string `json:"alg"`
	EPK   string `json:"epk"`
	KemCT string `json:"kem_ct"`
	N     string `json:"n"`
	C     string `json:"c"`
}

// GenerateMLKEM1024KeyPair generates a FIPS 203 ML-KEM-1024 decapsulation seed (64 bytes)
// and encapsulation public key (1568 bytes).
func GenerateMLKEM1024KeyPair() (seed64, encapPub1568 []byte, err error) {
	dk, err := mlkem.GenerateKey1024()
	if err != nil {
		return nil, nil, err
	}
	return dk.Bytes(), dk.EncapsulationKey().Bytes(), nil
}

// SealRoomKeyHybridV2 wraps a 32-byte room key using a hybrid Post-Quantum KEM:
// X25519 ECDH + FIPS 203 ML-KEM-1024, combined via HKDF-SHA-384 and encrypted with AES-256-GCM.
func SealRoomKeyHybridV2(roomKey32, recipientX25519Pub32, recipientMLKEM1024Pub []byte) (string, error) {
	if len(roomKey32) != KeySize || len(recipientX25519Pub32) != KeySize {
		return "", ErrInvalidKey
	}
	curve := ecdh.X25519()
	recipX25519, err := curve.NewPublicKey(recipientX25519Pub32)
	if err != nil {
		return "", err
	}
	ek, err := mlkem.NewEncapsulationKey1024(recipientMLKEM1024Pub)
	if err != nil {
		return "", fmt.Errorf("%w: invalid ML-KEM-1024 public key", ErrInvalidKey)
	}

	ephPriv, err := curve.GenerateKey(rand.Reader)
	if err != nil {
		return "", err
	}
	ephPub := ephPriv.PublicKey().Bytes()
	x25519SS, err := ephPriv.ECDH(recipX25519)
	if err != nil {
		return "", err
	}
	mlkemSS, kemCT := ek.Encapsulate()

	kemCTHash := sha512.Sum384(kemCT)
	salt := make([]byte, 0, len(ephPub)+len(kemCTHash))
	salt = append(salt, ephPub...)
	salt = append(salt, kemCTHash[:]...)

	ikm := make([]byte, 0, len(x25519SS)+len(mlkemSS))
	ikm = append(ikm, x25519SS...)
	ikm = append(ikm, mlkemSS...)

	wrapKey, err := hkdf.Key(sha512.New384, ikm, salt, "hc-seal-v2", KeySize)
	if err != nil {
		return "", err
	}
	blk, err := aes.NewCipher(wrapKey)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(blk)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, AESGCMNonceSize)
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	ct := gcm.Seal(nil, nonce, roomKey32, salt)

	payload := sealedRoomKeyV2JSON{
		V:     2,
		Alg:   HybridSealAlgV2,
		EPK:   base64.RawURLEncoding.EncodeToString(ephPub),
		KemCT: base64.RawURLEncoding.EncodeToString(kemCT),
		N:     base64.RawURLEncoding.EncodeToString(nonce),
		C:     base64.RawURLEncoding.EncodeToString(ct),
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// UnsealRoomKeyHybridV2 decrypts a hybrid X25519 + ML-KEM-1024 sealed room key payload.
func UnsealRoomKeyHybridV2(sealedJSON string, identityPriv32, mlkemSeed64 []byte) ([]byte, error) {
	if len(identityPriv32) != KeySize {
		return nil, ErrInvalidKey
	}
	var payload sealedRoomKeyV2JSON
	if err := json.Unmarshal([]byte(sealedJSON), &payload); err != nil || payload.V != 2 || payload.Alg != HybridSealAlgV2 {
		return nil, ErrInvalidSealed
	}
	epkBytes, err := decodeB64URL(payload.EPK)
	if err != nil || len(epkBytes) != KeySize {
		return nil, ErrInvalidSealed
	}
	kemCT, err := decodeB64URL(payload.KemCT)
	if err != nil || len(kemCT) != mlkem.CiphertextSize1024 {
		return nil, ErrInvalidSealed
	}
	nonce, err := decodeB64URL(payload.N)
	if err != nil || len(nonce) != AESGCMNonceSize {
		return nil, ErrInvalidSealed
	}
	ct, err := decodeB64URL(payload.C)
	if err != nil {
		return nil, ErrInvalidSealed
	}

	curve := ecdh.X25519()
	priv, err := curve.NewPrivateKey(identityPriv32)
	if err != nil {
		return nil, err
	}
	ephPub, err := curve.NewPublicKey(epkBytes)
	if err != nil {
		return nil, ErrInvalidSealed
	}
	x25519SS, err := priv.ECDH(ephPub)
	if err != nil {
		return nil, err
	}
	dk, err := mlkem.NewDecapsulationKey1024(mlkemSeed64)
	if err != nil {
		return nil, ErrInvalidKey
	}
	mlkemSS, err := dk.Decapsulate(kemCT)
	if err != nil {
		return nil, ErrInvalidSealed
	}

	kemCTHash := sha512.Sum384(kemCT)
	salt := make([]byte, 0, len(epkBytes)+len(kemCTHash))
	salt = append(salt, epkBytes...)
	salt = append(salt, kemCTHash[:]...)

	ikm := make([]byte, 0, len(x25519SS)+len(mlkemSS))
	ikm = append(ikm, x25519SS...)
	ikm = append(ikm, mlkemSS...)

	wrapKey, err := hkdf.Key(sha512.New384, ikm, salt, "hc-seal-v2", KeySize)
	if err != nil {
		return nil, err
	}
	blk, err := aes.NewCipher(wrapKey)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(blk)
	if err != nil {
		return nil, err
	}
	roomKey, err := gcm.Open(nil, nonce, ct, salt)
	if err != nil {
		return nil, err
	}
	if len(roomKey) != KeySize {
		return nil, ErrInvalidKey
	}
	return roomKey, nil
}

// ValidateMLKEM1024PublicKey verifies that pub is a structurally valid FIPS 203 ML-KEM-1024 encapsulation key.
func ValidateMLKEM1024PublicKey(pub []byte) error {
	if _, err := mlkem.NewEncapsulationKey1024(pub); err != nil {
		return fmt.Errorf("%w: invalid ML-KEM-1024 public key", ErrInvalidKey)
	}
	return nil
}

// UnsealRoomKeyAny unseals either a v1 X25519 envelope or a v2 hybrid X25519+ML-KEM-1024 envelope.
// Unknown envelope versions fail closed instead of downgrading to v1.
func UnsealRoomKeyAny(sealedJSON string, identityPriv32, mlkemSeed64 []byte) ([]byte, error) {
	var probe struct {
		V int `json:"v"`
	}
	if err := json.Unmarshal([]byte(sealedJSON), &probe); err != nil {
		return nil, ErrInvalidSealed
	}
	switch probe.V {
	case 0, 1:
		return UnsealRoomKey(sealedJSON, identityPriv32)
	case 2:
		return UnsealRoomKeyHybridV2(sealedJSON, identityPriv32, mlkemSeed64)
	default:
		return nil, ErrInvalidSealed
	}
}

// DeriveSubkeySHA384 derives a 32-byte CNSA 2.0-aligned subkey using HKDF-SHA-384.
func DeriveSubkeySHA384(roomKey []byte, context8 string, subkeyID int, salt []byte) ([]byte, error) {
	if len(roomKey) != KeySize {
		return nil, ErrInvalidKey
	}
	info := fmt.Sprintf("%s:%d", context8, subkeyID)
	return hkdf.Key(sha512.New384, roomKey, salt, info, KeySize)
}

// EncryptMessageV3 encrypts a chat message with CNSA 2.0-aligned AES-256-GCM + HKDF-SHA-384
// using 12-byte random nonces and AAD "<messageID>|<senderDeviceID>|<epoch>".
func EncryptMessageV3(roomKey []byte, messageID, senderDeviceID string, epoch int, body map[string]any) (ciphertextB64, nonceB64 string, err error) {
	msgKey, err := DeriveSubkeySHA384(roomKey, "hc_msg03", 1, nil)
	if err != nil {
		return "", "", err
	}
	blk, err := aes.NewCipher(msgKey)
	if err != nil {
		return "", "", err
	}
	gcm, err := cipher.NewGCM(blk)
	if err != nil {
		return "", "", err
	}
	plainJSON, err := json.Marshal(body)
	if err != nil {
		return "", "", err
	}
	nonce := make([]byte, AESGCMNonceSize)
	if _, err := rand.Read(nonce); err != nil {
		return "", "", err
	}
	aad := []byte(fmt.Sprintf("%s|%s|%d", messageID, senderDeviceID, epoch))
	padded := Pad256(plainJSON)
	ct := gcm.Seal(nil, nonce, padded, aad)
	return base64.RawURLEncoding.EncodeToString(ct), base64.RawURLEncoding.EncodeToString(nonce), nil
}

// DecryptMessageV3 decrypts a v3 AES-256-GCM + HKDF-SHA-384 message envelope.
func DecryptMessageV3(roomKey []byte, messageID, senderDeviceID string, epoch int, ciphertextB64, nonceB64 string) (map[string]any, error) {
	msgKey, err := DeriveSubkeySHA384(roomKey, "hc_msg03", 1, nil)
	if err != nil {
		return nil, err
	}
	blk, err := aes.NewCipher(msgKey)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(blk)
	if err != nil {
		return nil, err
	}
	nonce, err := decodeB64URL(nonceB64)
	if err != nil || len(nonce) != AESGCMNonceSize {
		return nil, errors.New("e2ee: invalid AES-GCM nonce")
	}
	ct, err := decodeB64URL(ciphertextB64)
	if err != nil {
		return nil, errors.New("e2ee: invalid ciphertext")
	}
	aad := []byte(fmt.Sprintf("%s|%s|%d", messageID, senderDeviceID, epoch))
	padded, err := gcm.Open(nil, nonce, ct, aad)
	if err != nil {
		return nil, err
	}
	raw, err := Unpad256(padded)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// DecryptMessageAny auto-detects v1 XChaCha20-Poly1305 (24B nonce) vs v3 AES-256-GCM (12B nonce).
func DecryptMessageAny(roomKey []byte, messageID, senderDeviceID string, epoch int, ciphertextB64, nonceB64 string) (map[string]any, error) {
	nonce, err := decodeB64URL(nonceB64)
	if err != nil {
		return nil, errors.New("e2ee: invalid nonce")
	}
	if len(nonce) == AESGCMNonceSize {
		return DecryptMessageV3(roomKey, messageID, senderDeviceID, epoch, ciphertextB64, nonceB64)
	}
	return DecryptMessage(roomKey, messageID, senderDeviceID, epoch, ciphertextB64, nonceB64)
}

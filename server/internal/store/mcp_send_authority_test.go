package store

import (
	"errors"
	"testing"
)

func TestMCPUserSendSelectedDeviceAuthority(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, id := range []string{"actor", "peer"} {
		if err := st.CreateUserAndDevice(User{UserID: id, Username: id, Role: "member", KdfSalt: "fixture", AuthPubkey: make([]byte, 32), IdentityPubkey: make([]byte, 32), EncKeyBundle: "fixture", CreatedAt: 1}, Device{DeviceID: id + "-device", UserID: id, CreatedAt: 1, LastSeenAt: 1}, nil); err != nil {
			t.Fatal(err)
		}
	}
	k := MCPAPIKey{KeyID: "fixture-key", KeyHash: "fixture-hash", Name: "fixture", OwnerUserID: "actor", CreatedBy: "actor", Scopes: []string{"chat:write"}, CreatedAt: 1}
	if err := st.CreateMCPAPIKey(k); err != nil {
		t.Fatal(err)
	}
	m := Message{MessageID: "control", ChannelID: "general", SenderUserID: "actor", SenderDeviceID: "actor-device", KeyEpoch: 1, Ciphertext: "fixture", Nonce: "nonce", CreatedAt: 1}
	seq, inserted, err := st.InsertMessageForMCPUserKey(m, "member", k.KeyID, k.KeyHash)
	if err != nil || !inserted {
		t.Fatalf("own device: %d %t %v", seq, inserted, err)
	}
	if err := st.RevokeDevice("actor", "actor-device"); err != nil {
		t.Fatal(err)
	}
	deny := func(m Message, id, hash string) {
		t.Helper()
		if got, inserted, err := st.InsertMessageForMCPUserKey(m, "member", id, hash); got != 0 || inserted || !errors.Is(err, ErrMCPAuthorityDenied) {
			t.Fatalf("denied: %d %t %v", got, inserted, err)
		}
	}
	deny(m, k.KeyID, k.KeyHash)
	m.MessageID = "target"
	deny(m, k.KeyID, k.KeyHash)
	m.SenderDeviceID = "peer-device"
	deny(m, k.KeyID, k.KeyHash)
	m.SenderDeviceID = "mcp-" + k.KeyID
	deny(m, "", k.KeyHash)
	deny(m, k.KeyID, "")
	if _, inserted, err := st.InsertMessageForMCPUserKey(m, "member", k.KeyID, k.KeyHash); err != nil || !inserted {
		t.Fatalf("synthetic assigned device: %t %v", inserted, err)
	}
}

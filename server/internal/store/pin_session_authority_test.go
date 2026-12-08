package store

import (
	"errors"
	"testing"
	"time"
)

func TestPinMessageForSessionPreservesOperationPolicy(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, id := range []string{"actor", "owner"} {
		if err := st.CreateUserAndDevice(User{UserID: id, Username: id, Role: "member", KdfSalt: "fixture", AuthPubkey: make([]byte, 32), IdentityPubkey: make([]byte, 32), EncKeyBundle: "fixture", CreatedAt: 1}, Device{DeviceID: id + "-device", UserID: id, CreatedAt: 1, LastSeenAt: 1}, nil); err != nil {
			t.Fatal(err)
		}
		if err := st.CreateSession(id+"-hash", id, id+"-device", time.Now().Add(time.Hour).Unix()); err != nil {
			t.Fatal(err)
		}
	}
	seed := func(id, ch string) {
		t.Helper()
		if _, _, err := st.InsertMessageForUser(Message{MessageID: id, ChannelID: ch, SenderUserID: "owner", SenderDeviceID: "owner-device", KeyEpoch: 1, Ciphertext: "original", Nonce: "original", CreatedAt: 1}, "member"); err != nil {
			t.Fatal(err)
		}
	}
	check := func(id string, pinned bool) {
		t.Helper()
		got, err := st.GetMessageByID(id)
		if err != nil || got.Pinned != pinned || got.Ciphertext != "original" || got.Nonce != "original" {
			t.Fatalf("persisted %s: %v", id, err)
		}
	}
	seed("target", "general")
	if err := st.PinMessageForSession("target", "actor", "member", "actor-device", "actor-hash", true); err != nil {
		t.Fatal(err)
	}
	check("target", true)
	for _, tc := range []struct {
		name, role, device, hash string
		want                     error
	}{
		{"empty session", "member", "actor-device", "", ErrSessionAuthorityDenied},
		{"wrong binding", "member", "owner-device", "actor-hash", ErrSessionAuthorityDenied},
		{"stale role", "admin", "actor-device", "actor-hash", ErrChannelAccessDenied},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := st.PinMessageForSession("target", "actor", tc.role, tc.device, tc.hash, false); !errors.Is(err, tc.want) {
				t.Fatalf("expected %v, got %v", tc.want, err)
			}
			check("target", true)
		})
	}
	if err := st.PinMessageForSession("target", "actor", "member", "actor-device", "actor-hash", false); err != nil {
		t.Fatal(err)
	}
	check("target", false)
	if err := st.CreateChannel(Channel{ChannelID: "private", Name: "private", CreatedBy: "owner", CreatedAt: 1}); err != nil {
		t.Fatal(err)
	}
	seed("private-target", "private")
	if err := st.UpdateChannel("private", "private", []string{"owner"}); err != nil {
		t.Fatal(err)
	}
	if err := st.PinMessageForSession("private-target", "actor", "member", "actor-device", "actor-hash", true); !errors.Is(err, ErrChannelAccessDenied) {
		t.Fatalf("private ACL: %v", err)
	}
	check("private-target", false)
	if _, err := st.UpdateUserPermissions("actor", map[string]bool{"can_pin_messages": false}); err != nil {
		t.Fatal(err)
	}
	if err := st.PinMessageForSession("target", "actor", "member", "actor-device", "actor-hash", true); !errors.Is(err, ErrChannelAccessDenied) {
		t.Fatalf("revoked grant: %v", err)
	}
	check("target", false)
}

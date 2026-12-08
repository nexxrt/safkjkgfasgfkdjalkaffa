package store

import (
	"errors"
	"testing"
	"time"
)

func TestEditMessageForSessionPreservesOperationPolicy(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, id := range []string{"owner", "peer"} {
		if err := st.CreateUserAndDevice(User{UserID: id, Username: id, Role: "member", KdfSalt: "fixture", AuthPubkey: make([]byte, 32), IdentityPubkey: make([]byte, 32), EncKeyBundle: "fixture", CreatedAt: 1}, Device{DeviceID: id + "-device", UserID: id, CreatedAt: 1, LastSeenAt: 1}, nil); err != nil {
			t.Fatal(err)
		}
		if err := st.CreateSession(id+"-hash", id, id+"-device", time.Now().Add(time.Hour).Unix()); err != nil {
			t.Fatal(err)
		}
	}
	msg := Message{MessageID: "edit", ChannelID: "general", SenderUserID: "owner", SenderDeviceID: "historical-device", KeyEpoch: 1, Ciphertext: "original", Nonce: "original", CreatedAt: 1}
	if _, _, err := st.InsertMessageForUser(msg, "member"); err != nil {
		t.Fatal(err)
	}
	// An owner can edit from a different currently authorized device.
	if err := st.EditMessageForSession("edit", "owner", "member", "owner-device", "owner-hash", "updated", "updated", 2); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, user, role, device, hash string
		want                           error
	}{
		{"empty session", "owner", "member", "owner-device", "", ErrSessionAuthorityDenied},
		{"wrong binding", "owner", "member", "peer-device", "owner-hash", ErrSessionAuthorityDenied},
		{"stale role", "owner", "admin", "owner-device", "owner-hash", ErrChannelAccessDenied},
		{"other owner", "peer", "member", "peer-device", "peer-hash", ErrNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := st.EditMessageForSession("edit", tc.user, tc.role, tc.device, tc.hash, "denied", "denied", 3); !errors.Is(err, tc.want) {
				t.Fatalf("expected %v, got %v", tc.want, err)
			}
		})
	}
	if _, err := st.UpdateUserPermissions("owner", map[string]bool{"can_edit_own_messages": false}); err != nil {
		t.Fatal(err)
	}
	if err := st.EditMessageForSession("edit", "owner", "member", "owner-device", "owner-hash", "denied", "denied", 3); !errors.Is(err, ErrChannelAccessDenied) {
		t.Fatalf("revoked grant: %v", err)
	}
	got, err := st.GetMessageByID("edit")
	if err != nil || got.Ciphertext != "updated" || got.Nonce != "updated" || got.EditedAt == nil || *got.EditedAt != 2 {
		t.Fatalf("denied edit changed row: %v", err)
	}
}

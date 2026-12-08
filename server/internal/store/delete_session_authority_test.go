package store

import (
	"errors"
	"testing"
	"time"
)

func TestDeleteMessageForSessionPreservesOperationPolicy(t *testing.T) {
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
	seed := func(id, owner string) {
		t.Helper()
		if _, _, err := st.InsertMessageForUser(Message{MessageID: id, ChannelID: "general", SenderUserID: owner, SenderDeviceID: "historical-device", KeyEpoch: 1, Ciphertext: "original", Nonce: "original", CreatedAt: 1}, "member"); err != nil {
			t.Fatal(err)
		}
	}
	check := func(id string, deleted bool) {
		t.Helper()
		got, err := st.GetMessageByID(id)
		if err != nil || got.Deleted != deleted {
			t.Fatalf("persisted %s: %v", id, err)
		}
		want := "original"
		if deleted {
			want = ""
		}
		if got.Ciphertext != want || got.Nonce != want {
			t.Fatalf("unexpected stored body for %s", id)
		}
	}
	seed("own-control", "owner")
	if err := st.DeleteMessageForSession("own-control", "owner", "member", "owner-device", "owner-hash", true, false); err != nil {
		t.Fatal(err)
	}
	check("own-control", true)
	seed("own", "owner")
	seed("foreign", "peer")
	for _, tc := range []struct {
		name, id, role, device, hash string
		own, other                   bool
		want                         error
	}{
		{"empty session", "own", "member", "owner-device", "", true, false, ErrSessionAuthorityDenied},
		{"wrong binding", "own", "member", "peer-device", "owner-hash", true, false, ErrSessionAuthorityDenied},
		{"stale role", "own", "admin", "owner-device", "owner-hash", true, true, ErrChannelAccessDenied},
		{"no snapshot", "own", "member", "owner-device", "owner-hash", false, false, ErrChannelAccessDenied},
		{"own only denies foreign", "foreign", "member", "owner-device", "owner-hash", true, false, ErrNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := st.DeleteMessageForSession(tc.id, "owner", tc.role, tc.device, tc.hash, tc.own, tc.other); !errors.Is(err, tc.want) {
				t.Fatalf("expected %v, got %v", tc.want, err)
			}
			check(tc.id, false)
		})
	}
	if _, err := st.UpdateUserPermissions("owner", map[string]bool{"can_delete_own_messages": false, "can_delete_any_messages": true}); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteMessageForSession("own", "owner", "member", "owner-device", "owner-hash", true, true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("other grant cannot delete own: %v", err)
	}
	check("own", false)
	if err := st.DeleteMessageForSession("foreign", "owner", "member", "owner-device", "owner-hash", true, false); !errors.Is(err, ErrChannelAccessDenied) {
		t.Fatalf("snapshot expanded: %v", err)
	}
	check("foreign", false)
	if err := st.DeleteMessageForSession("foreign", "owner", "member", "owner-device", "owner-hash", false, true); err != nil {
		t.Fatal(err)
	}
	check("foreign", true)
	// The same moderator's revoked session must not delete another user's message.
	seed("after-logout", "peer")
	revoked, err := st.RevokeDeviceSessionsForSession("owner-hash", "owner", "owner-device", time.Now().Unix())
	if err != nil || len(revoked) != 1 {
		t.Fatalf("logout: %d %v", len(revoked), err)
	}
	if err := st.DeleteMessageForSession("after-logout", "owner", "member", "owner-device", "owner-hash", false, true); !errors.Is(err, ErrSessionAuthorityDenied) {
		t.Fatalf("revoked moderator: %v", err)
	}
	check("after-logout", false)
}

package store

import (
	"errors"
	"testing"
	"time"
)

func TestReactionForSessionPreservesOperationPolicy(t *testing.T) {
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
	check := func(id, user string, want int) {
		t.Helper()
		var n int
		if err := st.DB.QueryRow("SELECT COUNT(*) FROM reactions WHERE message_id = ? AND user_id = ? AND emoji = ?", id, user, "👍").Scan(&n); err != nil || n != want {
			t.Fatalf("persisted %s/%s: %d want %d %v", id, user, n, want, err)
		}
	}
	seed("target", "general")
	if active, err := st.ToggleReactionForUser("target", "owner", "member", "👍"); err != nil || !active {
		t.Fatalf("legacy control: %v %v", active, err)
	}
	if active, err := st.ToggleReactionForSession("target", "actor", "member", "actor-device", "actor-hash", "👍"); err != nil || !active {
		t.Fatalf("positive add: %v %v", active, err)
	}
	check("target", "actor", 1)
	check("target", "owner", 1)
	for _, tc := range []struct {
		name, role, device, hash string
		want                     error
	}{
		{"empty session", "member", "actor-device", "", ErrSessionAuthorityDenied},
		{"wrong binding", "member", "owner-device", "actor-hash", ErrSessionAuthorityDenied},
		{"stale role", "admin", "actor-device", "actor-hash", ErrChannelAccessDenied},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if active, err := st.ToggleReactionForSession("target", "actor", tc.role, tc.device, tc.hash, "👍"); active || !errors.Is(err, tc.want) {
				t.Fatalf("expected %v, got %v %v", tc.want, active, err)
			}
			check("target", "actor", 1)
			check("target", "owner", 1)
		})
	}
	if active, err := st.ToggleReactionForSession("target", "actor", "member", "actor-device", "actor-hash", "👍"); err != nil || active {
		t.Fatalf("positive remove: %v %v", active, err)
	}
	check("target", "actor", 0)
	check("target", "owner", 1)
	if err := st.CreateChannel(Channel{ChannelID: "private", Name: "private", CreatedBy: "owner", CreatedAt: 1}); err != nil {
		t.Fatal(err)
	}
	seed("private-target", "private")
	if err := st.UpdateChannel("private", "private", []string{"owner"}); err != nil {
		t.Fatal(err)
	}
	if active, err := st.ToggleReactionForSession("private-target", "actor", "member", "actor-device", "actor-hash", "👍"); active || !errors.Is(err, ErrChannelAccessDenied) {
		t.Fatalf("private ACL: %v %v", active, err)
	}
	check("private-target", "actor", 0)
	if active, err := st.ToggleReactionForSession("missing", "actor", "member", "actor-device", "actor-hash", "👍"); active || !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing message: %v %v", active, err)
	}
}

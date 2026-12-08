package store

import (
	"errors"
	"testing"
	"time"
)

func TestTodoForSessionPreservesOperationPolicy(t *testing.T) {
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
	check := func(id string, idx, want int) {
		t.Helper()
		var count int
		if err := st.DB.QueryRow("SELECT COUNT(*) FROM todo_checks WHERE message_id = ? AND item_idx = ? AND done = ?", id, idx, want).Scan(&count); err != nil || count != 1 {
			t.Fatalf("persisted %s/%d: count %d want done %d: %v", id, idx, count, want, err)
		}
	}
	absent := func(id string, idx int) {
		t.Helper()
		var n int
		if err := st.DB.QueryRow("SELECT COUNT(*) FROM todo_checks WHERE message_id = ? AND item_idx = ?", id, idx).Scan(&n); err != nil || n != 0 {
			t.Fatalf("unexpected row %s/%d: %d %v", id, idx, n, err)
		}
	}
	seed("target", "general")
	if err := st.SetTodoCheckForUser("target", 0, true, "owner", "member"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetTodoCheckForSession("target", 0, false, "actor", "member", "actor-device", "actor-hash"); err != nil {
		t.Fatal(err)
	}
	check("target", 0, 0)
	if err := st.SetTodoCheckForSession("target", 1000, true, "actor", "member", "actor-device", "actor-hash"); err != nil {
		t.Fatal(err)
	}
	check("target", 1000, 1)
	for _, tc := range []struct {
		name, role, device, hash string
		want                     error
	}{
		{"empty session", "member", "actor-device", "", ErrSessionAuthorityDenied},
		{"wrong binding", "member", "owner-device", "actor-hash", ErrSessionAuthorityDenied},
		{"stale role", "admin", "actor-device", "actor-hash", ErrChannelAccessDenied},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := st.SetTodoCheckForSession("target", 0, true, "actor", tc.role, tc.device, tc.hash); !errors.Is(err, tc.want) {
				t.Fatalf("expected %v, got %v", tc.want, err)
			}
			if err := st.SetTodoCheckForSession("target", 1, true, "actor", tc.role, tc.device, tc.hash); !errors.Is(err, tc.want) {
				t.Fatalf("new item: expected %v, got %v", tc.want, err)
			}
			check("target", 0, 0)
			check("target", 1000, 1)
			absent("target", 1)
		})
	}
	if err := st.CreateChannel(Channel{ChannelID: "private", Name: "private", CreatedBy: "owner", CreatedAt: 1}); err != nil {
		t.Fatal(err)
	}
	seed("private-target", "private")
	if err := st.UpdateChannel("private", "private", []string{"owner"}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetTodoCheckForSession("private-target", 0, true, "actor", "member", "actor-device", "actor-hash"); !errors.Is(err, ErrChannelAccessDenied) {
		t.Fatalf("private ACL: %v", err)
	}
	absent("private-target", 0)
	if err := st.SetTodoCheckForSession("missing", 0, true, "actor", "member", "actor-device", "actor-hash"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing message: %v", err)
	}
	absent("missing", 0)
	if err := st.SetTodoCheckForSession("target", 1000, true, "actor", "member", "actor-device", "actor-hash"); err != nil {
		t.Fatal(err)
	}
	check("target", 1000, 1)
}

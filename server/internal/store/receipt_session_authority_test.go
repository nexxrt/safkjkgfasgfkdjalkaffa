package store

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

func TestReceiptAndCursorSessionPolicy(t *testing.T) {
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
		if _, _, err := st.InsertMessageForUser(Message{MessageID: id, ChannelID: ch, SenderUserID: "owner", SenderDeviceID: "owner-device", KeyEpoch: 1, Ciphertext: "fixture", Nonce: "fixture", CreatedAt: 1}, "member"); err != nil {
			t.Fatal(err)
		}
	}
	seed("target", "general")
	// Cursor requests must refer to the real sequence range of this channel.
	for i := 2; i <= 12; i++ {
		seed(fmt.Sprintf("cursor-%d", i), "general")
	}

	delivered, read := int64(10), int64(20)
	if err := st.UpsertReceiptForUser("target", "owner", "member", &delivered, nil); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertReceiptForSession("target", "actor", "member", "actor-device", "actor-hash", &delivered, nil); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertReceiptForSession("target", "actor", "member", "actor-device", "actor-hash", nil, &read); err != nil {
		t.Fatal(err)
	}
	check := func() {
		t.Helper()
		var d, r int64
		if err := st.DB.QueryRow("SELECT delivered_at, read_at FROM receipts WHERE message_id = 'target' AND user_id = 'actor'").Scan(&d, &r); err != nil || d != 10 || r != 20 {
			t.Fatalf("actor receipt: %d %d %v", d, r, err)
		}
		var n int
		if err := st.DB.QueryRow("SELECT COUNT(*) FROM receipts WHERE message_id = 'target' AND user_id = 'owner' AND delivered_at = 10 AND read_at IS NULL").Scan(&n); err != nil || n != 1 {
			t.Fatalf("owner receipt: %d %v", n, err)
		}
	}
	check()
	if got, err := st.UpsertChannelReadForSession("general", "actor", "member", "actor-device", "actor-hash", 2); err != nil || got != 2 {
		t.Fatalf("cursor: %d %v", got, err)
	}
	for _, tc := range []struct {
		name, role, device, hash string
		want                     error
	}{
		{"empty session", "member", "actor-device", "", ErrSessionAuthorityDenied},
		{"wrong binding", "member", "owner-device", "actor-hash", ErrSessionAuthorityDenied},
		{"stale role", "admin", "actor-device", "actor-hash", ErrChannelAccessDenied},
	} {
		t.Run(tc.name, func(t *testing.T) {
			later := int64(30)
			if err := st.UpsertReceiptForSession("target", "actor", tc.role, tc.device, tc.hash, nil, &later); !errors.Is(err, tc.want) {
				t.Fatalf("receipt: %v", err)
			}
			if got, err := st.UpsertChannelReadForSession("general", "actor", tc.role, tc.device, tc.hash, 3); got != 0 || !errors.Is(err, tc.want) {
				t.Fatalf("cursor: %d %v", got, err)
			}
			check()
			reads, err := st.ListChannelReads("general")
			if err != nil || reads["actor"] != 2 {
				t.Fatalf("cursor changed: %v %v", reads, err)
			}
		})
	}
	if err := st.CreateChannel(Channel{ChannelID: "private", Name: "private", CreatedBy: "owner", CreatedAt: 1}); err != nil {
		t.Fatal(err)
	}
	seed("private-target", "private")
	if err := st.UpdateChannel("private", "private", []string{"owner"}); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertReceiptForSession("private-target", "actor", "member", "actor-device", "actor-hash", &delivered, nil); !errors.Is(err, ErrChannelAccessDenied) {
		t.Fatalf("receipt ACL: %v", err)
	}
	if got, err := st.UpsertChannelReadForSession("private", "actor", "member", "actor-device", "actor-hash", 1); got != 0 || !errors.Is(err, ErrChannelAccessDenied) {
		t.Fatalf("cursor ACL: %d %v", got, err)
	}
	if got, err := st.UpsertChannelReadForUser("private", "actor", "admin", 1); got != 0 || !errors.Is(err, ErrChannelAccessDenied) {
		t.Fatalf("stale non-session role: %d %v", got, err)
	}
	if got, err := st.UpsertChannelReadForSession("missing", "actor", "member", "actor-device", "actor-hash", 1); got != 0 || !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing channel: %d %v", got, err)
	}
	if got, err := st.UpsertChannelReadForSession("general", "actor", "member", "actor-device", "actor-hash", 0); got != 0 || !errors.Is(err, ErrChannelAccessDenied) {
		t.Fatalf("invalid cursor: %d %v", got, err)
	}
	var n int
	if err := st.DB.QueryRow("SELECT COUNT(*) FROM receipts WHERE message_id = 'private-target'").Scan(&n); err != nil || n != 0 {
		t.Fatalf("denied receipt: %d %v", n, err)
	}
	reads, err := st.ListChannelReads("private")
	if err != nil || len(reads) != 0 {
		t.Fatalf("denied cursor: %v %v", reads, err)
	}
	// Concurrent successful requests each return a value no lower than their
	// requested sequence; the final durable cursor is the maximum.
	var wg sync.WaitGroup
	for _, seq := range []int64{8, 4, 12, 1, 7, 5} {
		wg.Add(1)
		go func(seq int64) {
			defer wg.Done()
			got, err := st.UpsertChannelReadForSession("general", "actor", "member", "actor-device", "actor-hash", seq)
			if err != nil || got < seq {
				t.Errorf("concurrent cursor %d: %d %v", seq, got, err)
			}
		}(seq)
	}
	wg.Wait()
	if got, err := st.UpsertChannelReadForUser("general", "actor", "member", 1); err != nil || got != 12 {
		t.Fatalf("non-session monotonic cursor: %d %v", got, err)
	}
	reads, err = st.ListChannelReads("general")
	if err != nil || reads["actor"] != 12 {
		t.Fatalf("final cursor: %v %v", reads, err)
	}
}

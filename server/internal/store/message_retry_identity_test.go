package store

import (
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestMessageRetryPersistedIdentity(t *testing.T) {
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
	if err := st.CreateSession("active", "actor", "actor-device", time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	type insert func(Message) (int64, bool, error)
	for _, tc := range []struct {
		name   string
		insert insert
	}{
		{"session", func(m Message) (int64, bool, error) { return st.InsertMessageForSession(m, "active") }},
		{"non_session", func(m Message) (int64, bool, error) { return st.InsertMessageForUser(m, "member") }},
	} {
		for _, hasFile := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/has_file_%t", tc.name, hasFile), func(t *testing.T) {
				original := Message{MessageID: fmt.Sprintf("%s-%t", tc.name, hasFile), ChannelID: "general", SenderUserID: "actor", SenderDeviceID: "actor-device", KeyEpoch: 1, Ciphertext: "fixture", Nonce: "nonce", CreatedAt: 100, HasFile: hasFile}
				seq, inserted, err := tc.insert(original)
				if err != nil || !inserted || seq <= 0 {
					t.Fatalf("first: %d %t %v", seq, inserted, err)
				}
				for _, change := range []struct {
					name  string
					apply func(*Message)
				}{
					{"has_file", func(m *Message) { m.HasFile = !m.HasFile }},
					{"is_system", func(m *Message) { m.IsSystem = true }},
					{"system_type", func(m *Message) { m.SystemType = "call_ended" }},
					{"nonce", func(m *Message) { m.Nonce = "different" }},
					{"epoch", func(m *Message) { m.KeyEpoch++ }},
					{"expiry", func(m *Message) { v := time.Now().Add(time.Hour).Unix(); m.ExpiresAt = &v }},
				} {
					t.Run(change.name, func(t *testing.T) {
						m := original
						change.apply(&m)
						if got, inserted, err := tc.insert(m); got != 0 || inserted || !errors.Is(err, ErrConflict) {
							t.Errorf("conflicting retry: %d %t %v", got, inserted, err)
						}
					})
				}
				original.CreatedAt = 200
				if got, inserted, err := tc.insert(original); got != seq || inserted || err != nil {
					t.Fatalf("exact retry: %d %t %v", got, inserted, err)
				}
				var count, storedSeq, created int64
				var file, system bool
				var systemType string
				if err := st.DB.QueryRow("SELECT COUNT(*), seq, created_at, has_file, is_system, system_type FROM messages WHERE message_id = ?", original.MessageID).Scan(&count, &storedSeq, &created, &file, &system, &systemType); err != nil || count != 1 || storedSeq != seq || created != 100 || file != hasFile || system || systemType != "" {
					t.Fatalf("persisted identity: count=%d seq=%d created=%d file=%t system=%t type=%q err=%v", count, storedSeq, created, file, system, systemType, err)
				}
			})
		}
	}
	dm, err := st.GetOrCreateDMChannel("actor", "peer")
	if err != nil {
		t.Fatal(err)
	}
	system := Message{MessageID: "system-retry", ChannelID: dm.ChannelID, SenderDeviceID: "actor-device", KeyEpoch: 1, Ciphertext: "fixture", Nonce: "nonce", SystemType: "call_ended", CreatedAt: 100}
	seq, inserted, err := st.InsertSystemMessageForSession("actor", "active", system)
	if err != nil || !inserted {
		t.Fatalf("system insert: %d %t %v", seq, inserted, err)
	}
	system.CreatedAt = 200
	if got, inserted, err := st.InsertSystemMessageForSession("actor", "active", system); got != seq || inserted || err != nil {
		t.Fatalf("system retry: %d %t %v", got, inserted, err)
	}
}

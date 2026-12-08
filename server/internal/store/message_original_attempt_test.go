package store

import (
	"errors"
	"testing"
	"time"
)

func TestMessageOriginalAttemptAfterEdit(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if st != nil {
			_ = st.Close()
		}
	}()
	if err := st.CreateUserAndDevice(User{UserID: "actor", Username: "actor", Role: "member", KdfSalt: "fixture", AuthPubkey: make([]byte, 32), IdentityPubkey: make([]byte, 32), EncKeyBundle: "fixture", CreatedAt: 1}, Device{DeviceID: "device", UserID: "actor", CreatedAt: 1, LastSeenAt: 1}, nil); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateSession("active", "actor", "device", time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	for _, bound := range []bool{true, false} {
		name := "legacy_caller"
		if bound {
			name = "session"
		}
		t.Run(name, func(t *testing.T) {
			write := func(m Message) (int64, bool, error) {
				if bound {
					return st.InsertMessageForSession(m, "active")
				}
				return st.InsertMessageForUser(m, "member")
			}
			original := Message{MessageID: name, ChannelID: "general", SenderUserID: "actor", SenderDeviceID: "device", KeyEpoch: 1, Ciphertext: "original", Nonce: "original-nonce", CreatedAt: 100, Silent: bound}
			seq, inserted, err := write(original)
			if err != nil || !inserted {
				t.Fatalf("insert: %d %t %v", seq, inserted, err)
			}
			if err := st.EditMessageForSession(name, "actor", "member", "device", "active", "edited", "edited-nonce", 200); err != nil {
				t.Fatal(err)
			}
			// Reopen to ensure recovery depends on durable storage, not process state.
			if err := st.Close(); err != nil {
				t.Fatal(err)
			}
			st, err = Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			original.CreatedAt = 300
			if got, inserted, err := write(original); got != seq || inserted || err != nil {
				t.Errorf("original retry after edit: %d %t %v", got, inserted, err)
			}
			changed := original
			changed.Ciphertext = "edited"
			changed.Nonce = "edited-nonce"
			if got, inserted, err := write(changed); got != 0 || inserted || !errors.Is(err, ErrConflict) {
				t.Errorf("edited representation accepted as original: %d %t %v", got, inserted, err)
			}
			stored, err := st.GetMessageByID(name)
			if err != nil || stored.Seq != seq || stored.Ciphertext != "edited" || stored.Nonce != "edited-nonce" || stored.EditedAt == nil || *stored.EditedAt != 200 {
				t.Fatalf("modified record: %+v %v", stored, err)
			}
			changed = original
			changed.Silent = !original.Silent
			if got, inserted, err := write(changed); got != 0 || inserted || !errors.Is(err, ErrConflict) {
				t.Fatalf("changed silent hint: %d %t %v", got, inserted, err)
			}
			if bound {
				if _, err := st.DB.Exec("UPDATE sessions SET expires_at=1 WHERE token_hash='active'"); err != nil {
					t.Fatal(err)
				}
				if got, inserted, err := write(original); got != 0 || inserted || !errors.Is(err, ErrSessionAuthorityDenied) {
					t.Fatalf("expired session recovered ACK: %d %t %v", got, inserted, err)
				}
				if _, err := st.DB.Exec("UPDATE sessions SET expires_at=? WHERE token_hash='active'", time.Now().Add(time.Hour).Unix()); err != nil {
					t.Fatal(err)
				}
			}
			var digest []byte
			if err := st.DB.QueryRow("SELECT send_attempt_digest FROM messages WHERE message_id = ?", name).Scan(&digest); err != nil || len(digest) != 32 {
				t.Fatalf("stored digest: length=%d %v", len(digest), err)
			}
			if err := st.DeleteMessageForUser(name, "actor", "member"); err != nil {
				t.Fatal(err)
			}
			var cleared bool
			if err := st.DB.QueryRow("SELECT send_attempt_digest IS NULL AND ciphertext = '' AND nonce = '' FROM messages WHERE message_id = ?", name).Scan(&cleared); err != nil || !cleared {
				t.Fatalf("logical deletion did not clear digest: %t %v", cleared, err)
			}
			if got, inserted, err := write(original); got != 0 || inserted || !errors.Is(err, ErrConflict) {
				t.Fatalf("deleted retry: %d %t %v", got, inserted, err)
			}
		})
	}
}

// An old database has no original-attempt digest. Existing unedited rows
// remain retryable; edited rows must not be assigned a fabricated identity.
func TestOriginalAttemptMigration(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if st != nil {
			_ = st.Close()
		}
	}()
	m := Message{MessageID: "legacy", ChannelID: "general", SenderUserID: "actor", SenderDeviceID: "device", KeyEpoch: 1, Ciphertext: "legacy", Nonce: "nonce", CreatedAt: 100}
	seq, inserted, err := st.InsertMessageForUser(m, "member")
	if err != nil || !inserted {
		t.Fatalf("insert: %d %t %v", seq, inserted, err)
	}
	edited := m
	edited.MessageID = "legacy-edited"
	if _, _, err := st.InsertMessageForUser(edited, "member"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec("UPDATE messages SET ciphertext='edited', nonce='edited-nonce', edited_at=200 WHERE message_id='legacy-edited'"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec("ALTER TABLE messages DROP COLUMN send_attempt_digest"); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got, inserted, err := st.InsertMessageForUser(m, "member"); got != seq || inserted || err != nil {
		t.Fatalf("legacy exact retry: %d %t %v", got, inserted, err)
	}
	for _, attempt := range []Message{edited, func() Message { v := edited; v.Ciphertext = "edited"; v.Nonce = "edited-nonce"; return v }()} {
		if got, inserted, err := st.InsertMessageForUser(attempt, "member"); got != 0 || inserted || !errors.Is(err, ErrConflict) {
			t.Fatalf("legacy edited retry: %d %t %v", got, inserted, err)
		}
	}
	var n int
	if err := st.DB.QueryRow("SELECT COUNT(*) FROM messages WHERE send_attempt_digest IS NOT NULL").Scan(&n); err != nil || n != 0 {
		t.Fatalf("fabricated digest: %d %v", n, err)
	}
	m.MessageID = "post-migration"
	expiry := time.Now().Add(time.Hour).Unix()
	m.ExpiresAt = &expiry
	if _, inserted, err := st.InsertMessageForUser(m, "member"); err != nil || !inserted {
		t.Fatalf("new send: %t %v", inserted, err)
	}
	if _, err := st.CleanupExpired(expiry + 1); err != nil {
		t.Fatal(err)
	}
	if _, err := st.GetMessageByID(m.MessageID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired row: %v", err)
	}
}

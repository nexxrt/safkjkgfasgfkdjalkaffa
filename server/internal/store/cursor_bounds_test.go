package store

import (
	"errors"
	"math"
	"testing"
	"time"
)

func TestChannelReadCursorBounds(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.CreateUserAndDevice(User{UserID: "actor", Username: "actor", Role: "member", KdfSalt: "fixture", AuthPubkey: make([]byte, 32), IdentityPubkey: make([]byte, 32), EncKeyBundle: "fixture", CreatedAt: 1}, Device{DeviceID: "device", UserID: "actor", CreatedAt: 1, LastSeenAt: 1}, nil); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateSession("active", "actor", "device", time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	for _, ch := range []string{"target", "other", "empty"} {
		if err := st.CreateChannel(Channel{ChannelID: ch, Name: ch, CreatedBy: "actor", CreatedAt: 1}); err != nil {
			t.Fatal(err)
		}
	}
	seed := func(id, ch string, expires *int64) int64 {
		t.Helper()
		seq, _, err := st.InsertMessageForUser(Message{MessageID: id, ChannelID: ch, SenderUserID: "actor", SenderDeviceID: "device", KeyEpoch: 1, Ciphertext: "fixture", Nonce: "fixture", CreatedAt: 1, ExpiresAt: expires}, "member")
		if err != nil {
			t.Fatal(err)
		}
		return seq
	}
	first := seed("first", "target", nil)
	gap := seed("gap", "other", nil)
	expiry := time.Now().Add(time.Minute).Unix()
	last := seed("last", "target", &expiry)
	foreign := seed("foreign", "other", nil)
	type write func(string, int64) (int64, error)
	for _, tc := range []struct {
		name  string
		write write
	}{
		{"session", func(ch string, seq int64) (int64, error) {
			return st.UpsertChannelReadForSession(ch, "actor", "member", "device", "active", seq)
		}},
		{"non_session", func(ch string, seq int64) (int64, error) {
			return st.UpsertChannelReadForUser(ch, "actor", "member", seq)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Independent fixtures for each entry point. Never clear production state.
			if _, err := st.DB.Exec("DELETE FROM channel_reads"); err != nil {
				t.Fatal(err)
			}
			read := func(ch string) (int64, bool) {
				t.Helper()
				reads, err := st.ListChannelReads(ch)
				if err != nil {
					t.Fatal(err)
				}
				v, ok := reads["actor"]
				return v, ok
			}
			reject := func(ch string, seq int64) {
				t.Helper()
				before, exists := read(ch)
				got, err := tc.write(ch, seq)
				if !errors.Is(err, ErrReadCursorOutOfRange) || got != 0 {
					t.Errorf("accepted out-of-range cursor %d: %d %v", seq, got, err)
				}
				after, ok := read(ch)
				if before != after || exists != ok {
					t.Errorf("denied cursor mutated state: %d/%t -> %d/%t", before, exists, after, ok)
				}
			}
			accept := func(ch string, seq, want int64) {
				t.Helper()
				got, err := tc.write(ch, seq)
				if err != nil || got != want {
					t.Fatalf("cursor %d: %d want %d %v", seq, got, want, err)
				}
				if got, ok := read(ch); !ok || got != want {
					t.Fatalf("stored cursor: %d %t", got, ok)
				}
			}
			reject("empty", first)
			reject("target", foreign)
			reject("target", math.MaxInt64)
			// Avoid cascading failures from the old broken implementation.
			if t.Failed() {
				return
			}
			accept("target", first, first)
			reject("target", foreign)
			accept("target", gap, gap)
			accept("target", last, last)
			accept("target", first, last)
		})
	}
	// A previously accepted cursor can outlive the last retained message.
	// A stale request must not regress it; a new future value must not advance it.
	if _, err := st.CleanupExpired(expiry + 1); err != nil {
		t.Fatal(err)
	}
	if _, err := st.GetMessageByID("last"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired message was not removed: %v", err)
	}
	if got, err := st.UpsertChannelReadForUser("target", "actor", "member", first); err != nil || got != last {
		t.Fatalf("historical cursor: %d %v", got, err)
	}
	if got, err := st.UpsertChannelReadForUser("target", "actor", "member", last); err != nil || got != last {
		t.Fatalf("historical retry: %d %v", got, err)
	}
	if got, err := st.UpsertChannelReadForUser("target", "actor", "member", foreign); !errors.Is(err, ErrReadCursorOutOfRange) || got != 0 {
		t.Errorf("advanced past expired history: %d %v", got, err)
	}
	next := seed("next", "target", nil)
	if got, err := st.UpsertChannelReadForUser("target", "actor", "member", next); err != nil || got != next {
		t.Fatalf("new history: %d %v", got, err)
	}
}

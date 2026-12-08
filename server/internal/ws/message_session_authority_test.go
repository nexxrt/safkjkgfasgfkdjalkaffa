package ws

import (
	"encoding/json"
	"errors"
	"log/slog"
	"testing"
	"time"

	"hypercord/server/internal/store"
)

func TestAdmittedMessageRechecksSessionAuthority(t *testing.T) {
	for _, tc := range []struct {
		name, change string
		system       bool
	}{
		{"logout", "logout", false},
		{"expired", "expiry", false},
		{"revoked device", "device", false},
		{"changed binding", "binding", false},
		{"store unavailable", "store_error", false},
		{"system logout", "logout", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, err := store.Open(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			for _, u := range []string{"sender", "peer"} {
				if err := st.CreateUserAndDevice(store.User{UserID: u, Username: u, Role: "member", KdfSalt: "fixture", AuthPubkey: make([]byte, 32), IdentityPubkey: make([]byte, 32), EncKeyBundle: "fixture", CreatedAt: 1}, store.Device{DeviceID: u + "-device", UserID: u, CreatedAt: 1, LastSeenAt: 1}, nil); err != nil {
					t.Fatal(err)
				}
			}
			if err := st.CreateSession("active", "sender", "sender-device", time.Now().Add(time.Hour).Unix()); err != nil {
				t.Fatal(err)
			}
			ch := "general"
			if tc.system {
				dm, err := st.GetOrCreateDMChannel("sender", "peer")
				if err != nil {
					t.Fatal(err)
				}
				ch = dm.ChannelID
			}
			hub := NewHub(st, slog.Default())
			sender := &Client{UserID: "sender", DeviceID: "sender-device", Role: "member", sessionTokenHash: "active", Send: make(chan outboundFrame, 16)}
			peer := &Client{UserID: "peer", DeviceID: "peer-device", Role: "member", Send: make(chan outboundFrame, 16)}
			hub.clients[sender.DeviceID] = sender
			hub.clients[peer.DeviceID] = peer
			envelope := func(id string) Envelope {
				payload := map[string]any{"message_id": id, "channel_id": ch, "key_epoch": 1, "ciphertext": "fixture", "nonce": "fixture"}
				if tc.system {
					payload["is_system"] = true
					payload["system_type"] = "call_ended"
				}
				raw, err := json.Marshal(payload)
				if err != nil {
					t.Fatal(err)
				}
				return Envelope{Type: "msg.send", ID: id, Payload: raw}
			}
			hub.handleMessage(sender, envelope("before"))
			if got := readHubTestEnvelope(t, sender.Send); got.Type != "msg.new" {
				t.Fatalf("positive broadcast: %s", got.Type)
			}
			if got := readHubTestEnvelope(t, sender.Send); got.Type != "msg.accepted" {
				t.Fatalf("positive ack: %s", got.Type)
			}
			if got := readHubTestEnvelope(t, peer.Send); got.Type != "msg.new" {
				t.Fatalf("peer broadcast: %s", got.Type)
			}
			hub.handleMessage(sender, envelope("before"))
			if got := readHubTestEnvelope(t, sender.Send); got.Type != "msg.accepted" || got.ID != "before" {
				t.Fatalf("authorized exact retry: %s %s", got.Type, got.ID)
			}
			select {
			case msg := <-peer.Send:
				t.Fatalf("duplicate peer broadcast: %s", msg.payload)
			default:
			}
			// Reproduce the ordering after the real persisted admission check.
			// Invoke the production dispatcher directly rather than add a test hook.
			if u, d, err := st.ValidateSession("active", time.Now().Unix()); err != nil || u != sender.UserID || d != sender.DeviceID {
				t.Fatalf("admission: %v", err)
			}
			switch tc.change {
			case "logout":
				revoked, e := st.RevokeDeviceSessionsForSession("active", "sender", "sender-device", time.Now().Unix())
				if e != nil || len(revoked) != 1 {
					t.Fatalf("logout: %d %v", len(revoked), e)
				}
			case "expiry":
				_, err = st.DB.Exec("UPDATE sessions SET expires_at = 1 WHERE token_hash = 'active'")
			case "device":
				err = st.RevokeDevice("sender", "sender-device")
			case "binding":
				_, err = st.DB.Exec("UPDATE sessions SET user_id = 'peer', device_id = 'peer-device' WHERE token_hash = 'active'")
			case "store_error":
				_, err = st.DB.Exec("ALTER TABLE sessions RENAME TO sessions_unavailable")
			}
			if err != nil {
				t.Fatal(err)
			}
			hub.handleMessage(sender, envelope("after"))
			got := readHubTestEnvelope(t, sender.Send)
			want := "msg.rejected"
			if tc.change == "store_error" {
				want = "msg.uncertain"
			}
			if got.Type != want || got.ID != "after" {
				t.Errorf("post-admission result: %s %s; want %s after", got.Type, got.ID, want)
			}
			// Drain any erroneous extra event so the retry assertion checks
			// the retry itself even on the pre-fix implementation.
			for len(sender.Send) > 0 {
				<-sender.Send
			}
			if _, err := st.GetMessageByID("after"); !errors.Is(err, store.ErrNotFound) {
				t.Errorf("invalid message persisted: %v", err)
			}
			select {
			case msg := <-peer.Send:
				t.Errorf("unexpected peer event: %s", msg.payload)
			default:
			}
			// A retry must not reopen an existing message's result with revoked authority.
			hub.handleMessage(sender, envelope("before"))
			got = readHubTestEnvelope(t, sender.Send)
			if got.Type != want || got.ID != "before" {
				t.Errorf("unauthorized retry: %s %s", got.Type, got.ID)
			}
		})
	}
}

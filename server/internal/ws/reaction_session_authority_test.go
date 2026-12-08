package ws

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"hypercord/server/internal/store"
)

func TestAdmittedReactionRechecksSessionAuthority(t *testing.T) {
	for _, reacted := range []bool{false, true} {
		for _, change := range []string{"logout", "expiry", "device", "binding", "store_error", "disabled"} {
			t.Run(fmt.Sprintf("initial_%t/%s", reacted, change), func(t *testing.T) {
				st, err := store.Open(t.TempDir())
				if err != nil {
					t.Fatal(err)
				}
				defer st.Close()
				for _, id := range []string{"sender", "peer"} {
					if err := st.CreateUserAndDevice(store.User{UserID: id, Username: id, Role: "member", KdfSalt: "fixture", AuthPubkey: make([]byte, 32), IdentityPubkey: make([]byte, 32), EncKeyBundle: "fixture", CreatedAt: 1}, store.Device{DeviceID: id + "-device", UserID: id, CreatedAt: 1, LastSeenAt: 1}, nil); err != nil {
						t.Fatal(err)
					}
				}
				if err := st.CreateSession("active", "sender", "sender-device", time.Now().Add(time.Hour).Unix()); err != nil {
					t.Fatal(err)
				}
				if _, _, err := st.InsertMessageForSession(store.Message{MessageID: "reaction", ChannelID: "general", SenderUserID: "sender", SenderDeviceID: "sender-device", KeyEpoch: 1, Ciphertext: "original", Nonce: "original", CreatedAt: 1}, "active"); err != nil {
					t.Fatal(err)
				}
				hub := NewHub(st, slog.Default())
				sender := &Client{UserID: "sender", DeviceID: "sender-device", Role: "member", sessionTokenHash: "active", Send: make(chan outboundFrame, 8)}
				peer := &Client{UserID: "peer", DeviceID: "peer-device", Role: "member", Send: make(chan outboundFrame, 8)}
				hub.clients[sender.DeviceID] = sender
				hub.clients[peer.DeviceID] = peer
				toggle := func() {
					raw, err := json.Marshal(map[string]any{"message_id": "reaction", "emoji": "👍"})
					if err != nil {
						t.Fatal(err)
					}
					hub.handleMessage(sender, Envelope{Type: "msg.react", Payload: raw})
				}
				toggle()
				if !reacted {
					for _, c := range []*Client{sender, peer} {
						if ev := readHubTestEnvelope(t, c.Send); ev.Type != "msg.react" {
							t.Fatalf("positive reaction: %s", ev.Type)
						}
					}
					toggle()
				}
				for _, c := range []*Client{sender, peer} {
					if ev := readHubTestEnvelope(t, c.Send); ev.Type != "msg.react" {
						t.Fatalf("positive reaction: %s", ev.Type)
					}
				}
				// A second user's matching reaction must survive every actor toggle.
				if active, err := st.ToggleReactionForUser("reaction", "peer", "member", "👍"); err != nil || !active {
					t.Fatalf("peer fixture: %v", err)
				}
				check := func(want bool) {
					t.Helper()
					for user, expected := range map[string]bool{"sender": want, "peer": true} {
						var n int
						if err := st.DB.QueryRow("SELECT COUNT(*) FROM reactions WHERE message_id = ? AND user_id = ? AND emoji = ?", "reaction", user, "👍").Scan(&n); err != nil || n != map[bool]int{false: 0, true: 1}[expected] {
							t.Errorf("reaction state %s: %d want %t; %v", user, n, expected, err)
						}
					}
				}
				check(reacted)
				if u, d, err := st.ValidateSession("active", time.Now().Unix()); err != nil || u != sender.UserID || d != sender.DeviceID {
					t.Fatalf("admission: %v", err)
				}
				// Reproduce a committed authority change after the real admission check.
				switch change {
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
				case "disabled":
					err = st.DisableUser("sender")
				}
				if err != nil {
					t.Fatal(err)
				}
				toggle()
				check(reacted)
				for _, c := range []*Client{sender, peer} {
					select {
					case ev := <-c.Send:
						t.Errorf("unexpected reaction event: %s", ev.payload)
					default:
					}
				}
			})
		}
	}
}

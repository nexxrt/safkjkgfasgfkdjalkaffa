package ws

import (
	"encoding/json"
	"log/slog"
	"testing"
	"time"

	"hypercord/server/internal/store"
)

func TestAdmittedDeleteRechecksSessionAuthority(t *testing.T) {
	for _, change := range []string{"logout", "expiry", "device", "binding", "store_error", "disabled", "permission"} {
		t.Run(change, func(t *testing.T) {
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
			for _, id := range []string{"control", "target"} {
				if _, _, err := st.InsertMessageForSession(store.Message{MessageID: id, ChannelID: "general", SenderUserID: "sender", SenderDeviceID: "sender-device", KeyEpoch: 1, Ciphertext: "original", Nonce: "original", CreatedAt: 1}, "active"); err != nil {
					t.Fatal(err)
				}
			}
			hub := NewHub(st, slog.Default())
			sender := &Client{UserID: "sender", DeviceID: "sender-device", Role: "member", sessionTokenHash: "active", Send: make(chan outboundFrame, 8)}
			peer := &Client{UserID: "peer", DeviceID: "peer-device", Role: "member", Send: make(chan outboundFrame, 8)}
			hub.clients[sender.DeviceID] = sender
			hub.clients[peer.DeviceID] = peer
			remove := func(id string) {
				raw, err := json.Marshal(map[string]string{"message_id": id})
				if err != nil {
					t.Fatal(err)
				}
				hub.handleMessage(sender, Envelope{Type: "msg.delete", Payload: raw})
			}
			remove("control")
			for _, c := range []*Client{sender, peer} {
				if ev := readHubTestEnvelope(t, c.Send); ev.Type != "msg.delete" {
					t.Fatalf("positive delete: %s", ev.Type)
				}
			}
			control, err := st.GetMessageByID("control")
			if err != nil || !control.Deleted || control.Ciphertext != "" || control.Nonce != "" {
				t.Fatalf("positive persistence: %v", err)
			}
			before, err := st.GetMessageByID("target")
			if err != nil || before.Deleted || before.Ciphertext != "original" {
				t.Fatalf("target fixture: %v", err)
			}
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
			case "permission":
				_, err = st.UpdateUserPermissions("sender", map[string]bool{"can_delete_own_messages": false})
			}
			if err != nil {
				t.Fatal(err)
			}
			remove("target")
			after, err := st.GetMessageByID("target")
			if err != nil || after.Ciphertext != before.Ciphertext || after.Nonce != before.Nonce || after.Deleted != before.Deleted {
				t.Errorf("denied delete changed stored record: %v", err)
			}
			for _, c := range []*Client{sender, peer} {
				select {
				case ev := <-c.Send:
					t.Errorf("unexpected delete event: %s", ev.payload)
				default:
				}
			}
		})
	}
}

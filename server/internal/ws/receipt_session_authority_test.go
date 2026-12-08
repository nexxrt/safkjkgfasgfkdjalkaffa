package ws

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"hypercord/server/internal/store"
)

func TestAdmittedReceiptRechecksSessionAuthority(t *testing.T) {
	for _, operation := range []string{"delivered", "read", "cursor"} {
		for _, change := range []string{"logout", "expiry", "device", "binding", "store_error", "disabled"} {
			t.Run(fmt.Sprintf("%s/%s", operation, change), func(t *testing.T) {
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
					if _, _, err := st.InsertMessageForUser(store.Message{MessageID: id, ChannelID: "general", SenderUserID: "peer", SenderDeviceID: "peer-device", KeyEpoch: 1, Ciphertext: "fixture", Nonce: "fixture", CreatedAt: 1}, "member"); err != nil {
						t.Fatal(err)
					}
				}
				hub := NewHub(st, slog.Default())
				actor := &Client{UserID: "sender", DeviceID: "sender-device", Role: "member", sessionTokenHash: "active", Send: make(chan outboundFrame, 8)}
				peer := &Client{UserID: "peer", DeviceID: "peer-device", Role: "member", Send: make(chan outboundFrame, 8)}
				hub.clients[actor.DeviceID] = actor
				hub.clients[peer.DeviceID] = peer
				send := func(target string, seq int64) {
					t.Helper()
					kind := "msg.ack"
					payload := map[string]any{"message_id": target, "status": operation}
					if operation == "cursor" {
						kind = "msg.read"
						payload = map[string]any{"channel_id": "general", "up_to_seq": seq}
					}
					raw, err := json.Marshal(payload)
					if err != nil {
						t.Fatal(err)
					}
					hub.handleMessage(actor, Envelope{Type: kind, Payload: raw})
				}
				send("control", 1)
				expectedType := "msg.ack"
				if operation == "cursor" {
					expectedType = "msg.read"
				}
				if ev := readHubTestEnvelope(t, peer.Send); ev.Type != expectedType {
					t.Fatalf("positive event: %s", ev.Type)
				}
				if operation == "cursor" {
					reads, err := st.ListChannelReads("general")
					if err != nil || reads["sender"] != 1 {
						t.Fatalf("positive cursor: %v %v", reads, err)
					}
				} else {
					var count int
					if err := st.DB.QueryRow("SELECT COUNT(*) FROM receipts WHERE message_id = 'control' AND user_id = 'sender' AND " + map[string]string{"delivered": "delivered_at", "read": "read_at"}[operation] + " IS NOT NULL").Scan(&count); err != nil || count != 1 {
						t.Fatalf("positive receipt: %d %v", count, err)
					}
				}
				if u, d, err := st.ValidateSession("active", time.Now().Unix()); err != nil || u != actor.UserID || d != actor.DeviceID {
					t.Fatalf("admission: %v", err)
				}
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
				send("target", 2)
				if operation == "cursor" {
					reads, err := st.ListChannelReads("general")
					if err != nil || reads["sender"] != 1 {
						t.Errorf("denied cursor changed: %v %v", reads, err)
					}
				} else {
					var count int
					if err := st.DB.QueryRow("SELECT COUNT(*) FROM receipts WHERE message_id = 'target'").Scan(&count); err != nil || count != 0 {
						t.Errorf("denied receipt inserted: %d %v", count, err)
					}
				}
				for _, c := range []*Client{actor, peer} {
					select {
					case ev := <-c.Send:
						t.Errorf("unexpected event: %s", ev.payload)
					default:
					}
				}
			})
		}
	}
}

func TestChannelReadPublishesCommittedCursor(t *testing.T) {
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
	// The three requested sequence numbers must exist in the target channel.
	for i := 1; i <= 3; i++ {
		seq, _, err := st.InsertMessageForUser(store.Message{MessageID: fmt.Sprintf("cursor-%d", i), ChannelID: "general", SenderUserID: "peer", SenderDeviceID: "peer-device", KeyEpoch: 1, Ciphertext: "fixture", Nonce: "fixture", CreatedAt: 1}, "member")
		if err != nil || seq != int64(i) {
			t.Fatalf("cursor fixture: %d %v", seq, err)
		}
	}
	hub := NewHub(st, slog.Default())
	actor := &Client{UserID: "sender", DeviceID: "sender-device", Role: "member", sessionTokenHash: "active", Send: make(chan outboundFrame, 8)}
	peer := &Client{UserID: "peer", DeviceID: "peer-device", Role: "member", Send: make(chan outboundFrame, 8)}
	hub.clients[actor.DeviceID] = actor
	hub.clients[peer.DeviceID] = peer
	send := func(seq int64) {
		raw, err := json.Marshal(map[string]any{"channel_id": "general", "up_to_seq": seq})
		if err != nil {
			t.Fatal(err)
		}
		hub.handleMessage(actor, Envelope{Type: "msg.read", Payload: raw})
	}
	for _, seq := range []int64{2, 1, 2} {
		send(seq)
		ev := readHubTestEnvelope(t, peer.Send)
		var payload struct {
			UpToSeq int64 `json:"up_to_seq"`
		}
		if err := json.Unmarshal(ev.Payload, &payload); err != nil || ev.Type != "msg.read" || payload.UpToSeq != 2 {
			t.Errorf("event does not reflect committed cursor: %s %s %v", ev.Type, ev.Payload, err)
		}
		reads, err := st.ListChannelReads("general")
		if err != nil || reads["sender"] != 2 {
			t.Fatalf("cursor regressed: %v %v", reads, err)
		}
	}
	if _, err := st.DB.Exec("ALTER TABLE channel_reads RENAME TO channel_reads_unavailable"); err != nil {
		t.Fatal(err)
	}
	send(3)
	select {
	case ev := <-peer.Send:
		t.Errorf("uncommitted cursor broadcast: %s", ev.payload)
	default:
	}
}

package api

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/coder/websocket"
	"hypercord/server/internal/auth"
)

func TestQueuedDirectRecipientAuthority(t *testing.T) {
	for _, mode := range []string{"online", "pending"} {
		for _, change := range []string{"unchanged", "role", "disabled", "expiry", "device", "logout", "binding", "storage_error"} {
			t.Run(mode+"/"+change, func(t *testing.T) {
				srv, router := newTestServer(t, 5)
				recipientToken := createTestSession(t, srv, "direct-recipient", "member")
				senderToken := createTestSession(t, srv, "direct-sender", "admin")
				userID, deviceID, err := srv.store.ValidateSession(auth.HashString(recipientToken), time.Now().Unix())
				if err != nil {
					t.Fatal(err)
				}
				senderUserID, _, err := srv.store.ValidateSession(auth.HashString(senderToken), time.Now().Unix())
				if err != nil {
					t.Fatal(err)
				}
				senderDevice, senderCtx, sender, releaseSender := openPausedRecipientSocket(t, srv, router, "/api/ws-ticket", senderToken)
				releaseSender()
				write := func(ctx context.Context, conn *websocket.Conn, frame any) {
					t.Helper()
					b, err := json.Marshal(frame)
					if err != nil {
						t.Fatal(err)
					}
					if err := conn.Write(ctx, websocket.MessageText, b); err != nil {
						t.Fatal(err)
					}
				}
				type event struct {
					Type    string         `json:"t"`
					ID      string         `json:"id"`
					Payload map[string]any `json:"payload"`
				}
				read := func(ctx context.Context, conn *websocket.Conn) event {
					t.Helper()
					_, b, err := conn.Read(ctx)
					if err != nil {
						t.Fatal(err)
					}
					var ev event
					if err := json.Unmarshal(b, &ev); err != nil {
						t.Fatal(err)
					}
					return ev
				}
				signal := func(ctx context.Context, conn *websocket.Conn, target, id, callID string) {
					t.Helper()
					write(ctx, conn, map[string]any{"t": "signal", "payload": map[string]any{
						target: id, "call_id": callID, "seq": 1, "blob": "fixture-ciphertext", "nonce": "fixture-nonce",
					}})
				}
				flushSender := func() {
					t.Helper()
					write(senderCtx, sender, map[string]string{"t": "ping", "id": "dispatched"})
					for {
						ev := read(senderCtx, sender)
						if ev.Type == "pong" && ev.ID == "dispatched" {
							return
						}
					}
				}

				var recipientCtx context.Context
				var recipient *websocket.Conn
				var release func()
				if mode == "online" {
					_, recipientCtx, recipient, release = openPausedRecipientSocket(t, srv, router, "/api/ws-ticket", recipientToken)
					srv.hub.SendToUser(userID, "channel.updated", map[string]string{"channel_id": "fixture-channel"}, "")
					srv.hub.SendToUser(userID, "call.claimed", map[string]string{"call_id": "excluded"}, deviceID)
					signal(senderCtx, sender, "to_user_id", userID, "user-signal")
					signal(senderCtx, sender, "to_device_id", deviceID, "device-signal")
					flushSender()
				} else {
					signal(senderCtx, sender, "to_user_id", userID, "pending-signal")
					flushSender()
					_, recipientCtx, recipient, release = openPausedRecipientSocketAt(t, srv, router, "/api/ws-ticket", recipientToken, true)
					// The production reader starts only after pending signals have
					// been transferred to the outbound queue. Observe an actual
					// inbound dispatch from this socket on the other live peer.
					signal(recipientCtx, recipient, "to_device_id", senderDevice, "ready-probe")
					for {
						ev := read(senderCtx, sender)
						if ev.Type == "signal" && ev.Payload["call_id"] == "ready-probe" {
							if ev.Payload["from_device_id"] != deviceID {
								t.Fatalf("unexpected probe sender: %+v", ev.Payload)
							}
							break
						}
					}
				}
				// Commit the authority change after enqueue but before release.
				switch change {
				case "role":
					err = srv.store.UpdateUserRole(userID, "admin")
				case "disabled":
					err = srv.store.DisableUser(userID)
				case "expiry":
					_, err = srv.store.DB.Exec("UPDATE sessions SET expires_at=1 WHERE user_id=?", userID)
				case "device":
					err = srv.store.RevokeDevice(userID, deviceID)
				case "logout":
					_, err = srv.store.DB.Exec("DELETE FROM sessions WHERE user_id=?", userID)
				case "binding":
					_, err = srv.store.DB.Exec("UPDATE sessions SET user_id=? WHERE user_id=?", senderUserID, userID)
				case "storage_error":
					_, err = srv.store.DB.Exec("ALTER TABLE sessions RENAME TO unavailable_sessions")
				}
				if err != nil {
					t.Fatal(err)
				}
				srv.hub.SendToDevice(deviceID, "fixture.after", nil)
				release()
				order := []string{}
				for {
					ev := read(recipientCtx, recipient)
					switch ev.Type {
					case "fixture.before", "fixture.after":
						order = append(order, ev.Type)
					case "channel.updated":
						order = append(order, ev.Type)
						if ev.Payload["channel_id"] != "fixture-channel" || len(ev.Payload) != 1 {
							t.Errorf("unexpected channel update: %+v", ev.Payload)
						}
					case "call.claimed":
						t.Errorf("excluded device received event: %+v", ev.Payload)
					case "signal":
						callID, _ := ev.Payload["call_id"].(string)
						order = append(order, callID)
						if ev.Payload["from_device_id"] != senderDevice || ev.Payload["from_user_id"] != senderUserID || ev.Payload["blob"] != "fixture-ciphertext" || ev.Payload["nonce"] != "fixture-nonce" || ev.Payload["seq"] != float64(1) || len(ev.Payload) != 6 {
							t.Errorf("unexpected signal payload: %+v", ev.Payload)
						}
					}
					if ev.Type == "fixture.after" {
						break
					}
				}
				want := []string{}
				if mode == "online" {
					want = append(want, "fixture.before")
				}
				if change == "unchanged" || change == "role" {
					if mode == "online" {
						want = append(want, "channel.updated", "user-signal", "device-signal")
					} else {
						want = append(want, "pending-signal")
					}
				}
				want = append(want, "fixture.after")
				if !slices.Equal(order, want) {
					t.Errorf("queued event order=%v want=%v", order, want)
				}
			})
		}
	}
}

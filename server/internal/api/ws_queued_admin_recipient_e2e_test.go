package api

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/coder/websocket"
	"hypercord/server/internal/mcp"
)

func TestQueuedAdminRecipientAuthority(t *testing.T) {
	for _, mode := range []string{"session", "personal"} {
		for _, change := range []string{"unchanged", "member", "excluded", "demoted", "disabled", "expiry", "device", "logout", "binding", "storage_error", "no_scope", "key_revoked"} {
			if mode == "session" && (change == "no_scope" || change == "key_revoked") {
				continue
			}
			if mode == "personal" && (change == "expiry" || change == "device" || change == "logout" || change == "binding" || change == "storage_error") {
				continue
			}
			t.Run(mode+"/"+change, func(t *testing.T) {
				srv, router := newTestServer(t, 5)
				role := "admin"
				if change == "member" {
					role = "member"
				}
				token := createTestSession(t, srv, "admin-recipient", role)
				_ = createTestSession(t, srv, "admin-peer", "admin")
				user, err := srv.store.GetUserByUsername("admin-recipient")
				if err != nil {
					t.Fatal(err)
				}
				peer, err := srv.store.GetUserByUsername("admin-peer")
				if err != nil {
					t.Fatal(err)
				}
				path, raw := "/api/ws-ticket", token
				var keyID string
				if mode == "personal" {
					scopes := []string{mcp.ScopePlatformRead}
					if change == "no_scope" {
						scopes = []string{mcp.ScopeChatRead}
					}
					key, secret, err := srv.mcp.CreateMCPKeyForUser(user.UserID, user.UserID, "admin-fixture", scopes, "", nil, 0)
					if err != nil {
						t.Fatal(err)
					}
					keyID, raw, path = key.KeyID, secret, "/api/mcp/ws-ticket"
				}
				deviceID, ctx, conn, release := openPausedRecipientSocket(t, srv, router, path, raw)
				exclude := ""
				if change == "excluded" {
					exclude = deviceID
				}
				srv.hub.BroadcastAdminEvent("room.key_needed", map[string]string{"user_id": "fixture-user"}, exclude)
				srv.hub.SendToDevice(deviceID, "fixture.middle", nil)
				srv.hub.BroadcastAdminEvent("room.member_joined", map[string]string{"user_id": "fixture-user"}, exclude)

				// Changes occur after enqueue and before the writer can process
				// either admin event. Bypass management-side disconnect effects.
				switch change {
				case "demoted":
					err = srv.store.UpdateUserRole(user.UserID, "member")
				case "disabled":
					err = srv.store.DisableUser(user.UserID)
				case "expiry":
					_, err = srv.store.DB.Exec("UPDATE sessions SET expires_at=1 WHERE user_id=?", user.UserID)
				case "device":
					err = srv.store.RevokeDevice(user.UserID, deviceID)
				case "logout":
					_, err = srv.store.DB.Exec("DELETE FROM sessions WHERE user_id=?", user.UserID)
				case "binding":
					_, err = srv.store.DB.Exec("UPDATE sessions SET user_id=? WHERE user_id=?", peer.UserID, user.UserID)
				case "storage_error":
					_, err = srv.store.DB.Exec("ALTER TABLE sessions RENAME TO unavailable_sessions")
				case "key_revoked":
					err = srv.store.RevokeMCPAPIKey(keyID, 1)
				}
				if err != nil {
					t.Fatal(err)
				}
				srv.hub.SendToDevice(deviceID, "fixture.after", nil)
				release()
				wantClose := mode == "personal" && (change == "demoted" || change == "disabled" || change == "key_revoked")
				order := []string{}
				for {
					_, b, err := conn.Read(ctx)
					if err != nil {
						if !wantClose || websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
							t.Fatal(err)
						}
						if !slices.Equal(order, []string{"fixture.before"}) {
							t.Errorf("frames before credential close=%v", order)
						}
						return
					}
					var ev struct {
						Type    string         `json:"t"`
						Payload map[string]any `json:"payload"`
					}
					if err := json.Unmarshal(b, &ev); err != nil {
						t.Fatal(err)
					}
					switch ev.Type {
					case "fixture.before", "fixture.middle", "fixture.after":
						order = append(order, ev.Type)
					case "room.key_needed", "room.member_joined":
						order = append(order, ev.Type)
						if ev.Payload["user_id"] != "fixture-user" || len(ev.Payload) != 1 {
							t.Errorf("unexpected payload: %+v", ev.Payload)
						}
						var wire map[string]json.RawMessage
						if err := json.Unmarshal(b, &wire); err != nil {
							t.Fatal(err)
						}
						for key := range wire {
							switch key {
							case "t", "id", "ts", "payload":
							default:
								t.Errorf("unexpected wire field: %s", key)
							}
						}
					}
					if ev.Type == "fixture.after" {
						break
					}
				}
				if wantClose {
					t.Fatal("revoked credential remained connected")
				}
				want := []string{"fixture.before", "fixture.middle", "fixture.after"}
				if change == "unchanged" {
					want = []string{"fixture.before", "room.key_needed", "fixture.middle", "room.member_joined", "fixture.after"}
				}
				if !slices.Equal(order, want) {
					t.Errorf("queued event order=%v want=%v", order, want)
				}
			})
		}
	}
}

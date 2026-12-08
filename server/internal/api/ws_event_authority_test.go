package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/coder/websocket"

	"hypercord/server/internal/auth"
	"hypercord/server/internal/store"
)

func TestWebSocketEventSessionAuthority(t *testing.T) {
	for _, tc := range []struct {
		name, change, event string
	}{
		{"committed logout", "logout", "msg.send"},
		{"expired session", "expiry", "msg.send"},
		{"revoked device", "device", "msg.send"},
		{"disabled account", "user", "msg.send"},
		{"ephemeral typing after logout", "logout", "typing"},
		{"ephemeral cursor after logout", "logout", "wb.cursor"},
		{"changed session binding", "binding", "msg.send"},
		{"session store error", "store_error", "msg.send"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, router := newTestServer(t, 3)
			token := createTestSession(t, srv, "event-authority", "member")
			hash := auth.HashString(token)
			uid, did, err := srv.store.ValidateSession(hash, time.Now().Unix())
			if err != nil {
				t.Fatal(err)
			}
			ts := httptest.NewServer(router)
			defer ts.Close()
			conn := dialTestWS(t, ts.URL, token)
			defer conn.CloseNow()
			var peer *websocket.Conn
			if tc.event == "typing" {
				peerToken := createTestSession(t, srv, "event-authority-peer", "member")
				peer = dialTestWS(t, ts.URL, peerToken)
				defer peer.CloseNow()
				readWSEvent(t, peer, "voice.snapshot", 3*time.Second)
			}
			readWSEvent(t, conn, "voice.snapshot", 3*time.Second)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			write := func(event, id string, payload any) {
				t.Helper()
				raw, err := json.Marshal(map[string]any{"t": event, "id": id, "payload": payload})
				if err != nil {
					t.Fatal(err)
				}
				if err := conn.Write(ctx, websocket.MessageText, raw); err != nil {
					t.Fatal(err)
				}
			}
			message := func(id string) map[string]any {
				return map[string]any{"message_id": id, "channel_id": "general", "key_epoch": 1, "ciphertext": "synthetic-ciphertext", "nonce": "synthetic-nonce"}
			}
			write("msg.send", "before-revoke", message("before-revoke"))
			readWSEvent(t, conn, "msg.accepted", 3*time.Second)
			if _, err := srv.store.GetMessageByID("before-revoke"); err != nil {
				t.Fatal(err)
			}
			if peer != nil {
				write("typing", "before-typing", map[string]any{"channel_id": "general", "active": true})
				event := readWSEvent(t, peer, "typing", 3*time.Second)
				if event["user_id"] != uid || event["active"] != true {
					t.Fatalf("unexpected typing payload: %v", event)
				}
			}
			// The committed revocation precedes the next frame. Intentionally omit the
			// post-commit socket effect so that it cannot hide stale event admission.
			switch tc.change {
			case "logout":
				revoked, err := srv.store.RevokeDeviceSessionsForSession(hash, uid, did, time.Now().Unix())
				if err != nil || len(revoked) != 1 {
					t.Fatalf("revoke: %v %d", err, len(revoked))
				}
			case "expiry":
				_, err = srv.store.DB.Exec("UPDATE sessions SET expires_at = ? WHERE token_hash = ?", time.Now().Unix()-1, hash)
			case "device":
				_, err = srv.store.DB.Exec("UPDATE devices SET revoked = 1 WHERE device_id = ?", did)
			case "user":
				_, err = srv.store.DB.Exec("UPDATE users SET disabled = 1 WHERE user_id = ?", uid)
			case "binding":
				other := createTestSession(t, srv, "other-binding", "member")
				otherUser, otherDevice, e := srv.store.ValidateSession(auth.HashString(other), time.Now().Unix())
				if e != nil {
					t.Fatal(e)
				}
				_, err = srv.store.DB.Exec("UPDATE sessions SET user_id = ?, device_id = ? WHERE token_hash = ?", otherUser, otherDevice, hash)
			case "store_error":
				_, err = srv.store.DB.Exec("ALTER TABLE sessions RENAME TO sessions_unavailable")
			}
			if err != nil {
				t.Fatal(err)
			}
			// Do not call ValidateSession for expiry: it deletes expired rows,
			// and the production admission path must see the expired row itself.
			switch tc.change {
			case "expiry":
				var expires int64
				if err := srv.store.DB.QueryRow("SELECT expires_at FROM sessions WHERE token_hash = ?", hash).Scan(&expires); err != nil || expires >= time.Now().Unix() {
					t.Fatalf("expected expired row: %d %v", expires, err)
				}
			case "binding":
				u, d, err := srv.store.ValidateSession(hash, time.Now().Unix())
				if err != nil || u == uid || d == did {
					t.Fatalf("expected different binding: %v", err)
				}
			case "store_error":
				if _, _, err := srv.store.ValidateSession(hash, time.Now().Unix()); err == nil || errors.Is(err, store.ErrNotFound) {
					t.Fatalf("expected infrastructure error: %v", err)
				}
			default:
				if _, _, err := srv.store.ValidateSession(hash, time.Now().Unix()); !errors.Is(err, store.ErrNotFound) {
					t.Fatalf("expected invalid authority: %v", err)
				}
			}
			if tc.event == "typing" {
				write("typing", "after-revoke", map[string]any{"channel_id": "general", "active": true})
			} else if tc.event == "wb.cursor" {
				write("wb.cursor", "after-revoke", map[string]any{"channel_id": "general", "x": 1, "y": 2})
			} else {
				write("msg.send", "after-revoke", message("after-revoke"))
			}
			for {
				_, data, err := conn.Read(ctx)
				if err != nil {
					if websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
						t.Fatalf("expected policy close: %v", err)
					}
					break
				}
				var env struct {
					Type string `json:"t"`
					ID   string `json:"id"`
				}
				if err := json.Unmarshal(data, &env); err != nil {
					t.Fatal(err)
				}
				if env.ID == "after-revoke" {
					t.Fatalf("revoked frame reached dispatch: %s", env.Type)
				}
			}
			if peer != nil {
				if err := peer.Write(ctx, websocket.MessageText, []byte(`{"t":"ping","id":"peer-barrier"}`)); err != nil {
					t.Fatal(err)
				}
				for {
					_, data, err := peer.Read(ctx)
					if err != nil {
						t.Fatal(err)
					}
					var env struct {
						Type string `json:"t"`
						ID   string `json:"id"`
					}
					if err := json.Unmarshal(data, &env); err != nil {
						t.Fatal(err)
					}
					if env.Type == "typing" {
						t.Fatal("revoked typing was broadcast")
					}
					if env.Type == "pong" && env.ID == "peer-barrier" {
						break
					}
				}
			}
			if _, err := srv.store.GetMessageByID("after-revoke"); !errors.Is(err, store.ErrNotFound) {
				t.Fatalf("revoked message persistence: %v", err)
			}
		})
	}
}

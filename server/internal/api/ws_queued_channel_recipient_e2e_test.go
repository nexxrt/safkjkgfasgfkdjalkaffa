package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"hypercord/server/internal/mcp"
	"hypercord/server/internal/store"
)

func TestQueuedChannelRecipientAuthority(t *testing.T) {
	for _, mode := range []string{"session", "personal", "bot", "personal-admin"} {
		for _, change := range []string{"unchanged", "acl", "public_to_private", "dm", "deleted", "malformed", "storage_error", "session_expiry", "session_device", "session_disabled", "session_role"} {
			if strings.HasPrefix(change, "session_") && mode != "session" {
				continue
			}
			t.Run(mode+"/"+change, func(t *testing.T) {
				srv, router := newTestServer(t, 5)
				role := "member"
				if mode == "personal-admin" || change == "session_role" {
					role = "admin"
				}
				token := createTestSession(t, srv, "queued-recipient", role)
				_ = createTestSession(t, srv, "queued-peer", "admin")
				user, err := srv.store.GetUserByUsername("queued-recipient")
				if err != nil {
					t.Fatal(err)
				}
				peer, err := srv.store.GetUserByUsername("queued-peer")
				if err != nil {
					t.Fatal(err)
				}
				userID := user.UserID
				path, raw := "/api/ws-ticket", token
				if mode != "session" {
					scopes := []string{mcp.ScopeChatRead, mcp.ScopeChatWrite}
					if mode == "bot" {
						_, raw, err = srv.mcp.CreateBot(user.UserID, mcp.CreateBotParams{Username: "queuedbot", Scopes: scopes})
					} else {
						_, raw, err = srv.mcp.CreateMCPKeyForUser(user.UserID, user.UserID, "queued-fixture", scopes, "", nil, 0)
					}
					if err != nil {
						t.Fatal(err)
					}
					actor, err := srv.mcp.AuthenticateKey(raw)
					if err != nil {
						t.Fatal(err)
					}
					userID = actor.UserID
					path = "/api/mcp/ws-ticket"
				}
				kind := "text"
				acl := []string{userID, peer.UserID}
				if change == "public_to_private" {
					acl = nil
				} else if change == "session_role" {
					acl = []string{peer.UserID}
				}
				if change == "dm" {
					kind = "dm"
				}
				if err := srv.store.CreateChannelWithACL(store.Channel{ChannelID: "queued", Name: "queued", Kind: kind, CreatedBy: peer.UserID, CreatedAt: 1, AllowedUsers: acl}); err != nil {
					t.Fatal(err)
				}
				deviceID, ctx, conn, release := openPausedRecipientSocket(t, srv, router, path, raw)
				type event struct {
					Type    string         `json:"t"`
					ID      string         `json:"id"`
					Payload map[string]any `json:"payload"`
				}
				read := func() event {
					t.Helper()
					var ev event
					_, b, err := conn.Read(ctx)
					if err != nil {
						t.Fatal(err)
					}
					if err := json.Unmarshal(b, &ev); err != nil {
						t.Fatal(err)
					}
					if ev.Type == "msg.delete" || ev.Type == "msg.pin" || ev.Type == "msg.read" {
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
					return ev
				}
				// Neither payload contains the channel identity. The Hub must
				// preserve the trusted routing metadata independently of the wire.
				if !srv.hub.BroadcastChannelEvent("queued", "msg.delete", map[string]any{"message_id": "fixture-message"}, "") ||
					!srv.hub.BroadcastChannelEvent("general", "msg.read", map[string]any{"channel_id": "general", "up_to_seq": 1}, "") ||
					!srv.hub.BroadcastChannelEvent("queued", "msg.pin", map[string]any{"message_id": "fixture-message", "pinned": true}, "") {
					t.Fatal("queue broadcast failed")
				}
				allow := change == "unchanged" || (mode == "personal-admin" && (change == "acl" || change == "public_to_private"))
				switch change {
				case "acl", "public_to_private", "dm":
					err = srv.store.UpdateChannel("queued", "queued", []string{peer.UserID})
				case "deleted":
					err = srv.store.DeleteChannel("queued")
				case "malformed":
					_, err = srv.store.DB.Exec("UPDATE channels SET allowed_users='not-json' WHERE channel_id='queued'")
				case "storage_error":
					_, err = srv.store.DB.Exec("ALTER TABLE channels RENAME TO unavailable_channels")
				case "session_expiry":
					_, err = srv.store.DB.Exec("UPDATE sessions SET expires_at=1 WHERE user_id=?", userID)
				case "session_device":
					err = srv.store.RevokeDevice(userID, deviceID)
				case "session_disabled":
					err = srv.store.DisableUser(userID)
				case "session_role":
					err = srv.store.UpdateUserRole(userID, "member")
				}
				if err != nil {
					t.Fatal(err)
				}
				srv.hub.SendToDevice(deviceID, "fixture.after", nil)
				release()
				count := 0
				var order []string
				for {
					ev := read()
					switch ev.Type {
					case "fixture.before", "fixture.after", "msg.delete", "msg.pin", "msg.read":
						order = append(order, ev.Type)
					}
					if ev.Type == "fixture.after" {
						break
					}
					if ev.Type == "msg.read" && (ev.Payload["channel_id"] != "general" || ev.Payload["up_to_seq"] != float64(1)) {
						t.Errorf("wrong other-channel payload: %+v", ev.Payload)
					}
					if ev.Type == "msg.delete" || ev.Type == "msg.pin" {
						count++
						if ev.Payload["message_id"] != "fixture-message" || (ev.Type == "msg.pin" && ev.Payload["pinned"] != true) {
							t.Errorf("unexpected payload: %+v", ev.Payload)
						}
						if _, exists := ev.Payload["channel_id"]; exists {
							t.Error("channel metadata leaked onto wire")
						}
					}
				}
				want := 0
				if allow {
					want = 2
				}
				if count != want {
					t.Errorf("queued channel events=%d want=%d", count, want)
				}
				wantOrder := []string{"fixture.before"}
				if allow {
					wantOrder = append(wantOrder, "msg.delete")
				}
				if change != "storage_error" && change != "session_expiry" && change != "session_device" && change != "session_disabled" {
					wantOrder = append(wantOrder, "msg.read")
				}
				if allow {
					wantOrder = append(wantOrder, "msg.pin")
				}
				wantOrder = append(wantOrder, "fixture.after")
				if !slices.Equal(order, wantOrder) {
					t.Errorf("queued event order=%v want=%v", order, wantOrder)
				}
			})
		}
	}
}

// openPausedRecipientSocket establishes a real ticket-authenticated socket and
// pauses the writer before subsequent queued events can reach the transport.
func openPausedRecipientSocket(t *testing.T, srv *Server, router http.Handler, path, raw string) (string, context.Context, *websocket.Conn, func()) {
	t.Helper()
	return openPausedRecipientSocketAt(t, srv, router, path, raw, false)
}

// When early is true, pause the first outbound write during registration,
// before pending signals can leave the queue. The caller must independently
// observe completion of an inbound operation before changing authority.
func openPausedRecipientSocketAt(t *testing.T, srv *Server, router http.Handler, path, raw string, early bool) (string, context.Context, *websocket.Conn, func()) {
	t.Helper()
	return openPausedRecipientSocketAfter(t, srv, router, path, raw, early, nil)
}

// beforePause runs against the real connected socket after the ready pong
// and before arming the writer barrier.
func openPausedRecipientSocketAfter(t *testing.T, srv *Server, router http.Handler, path, raw string, early bool, beforePause func(context.Context, *websocket.Conn)) (string, context.Context, *websocket.Conn, func()) {
	t.Helper()
	var armed atomic.Bool
	armed.Store(early)
	arrived, released, registered := make(chan struct{}), make(chan struct{}), make(chan string, 1)
	var once sync.Once
	release := func() { once.Do(func() { close(released) }) }
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ws" {
			router.ServeHTTP(w, r)
			return
		}
		u, d, role, opts, ok := srv.authenticateWebSocketRequest(r)
		if !ok {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		original := opts.ValidateMCPLive
		// Test-only barrier in the actual writer, while it processes an
		// earlier unscoped marker. No inbound frame is sent while armed.
		opts.ValidateMCPLive = func() ([]string, []string, error) {
			var scopes, channels []string
			var err error
			if original != nil {
				scopes, channels, err = original()
			}
			if err == nil && armed.CompareAndSwap(true, false) {
				close(arrived)
				select {
				case <-released:
				case <-r.Context().Done():
					return nil, nil, r.Context().Err()
				}
			}
			return scopes, channels, err
		}
		registered <- d
		srv.hub.HandleWSWithOptions(w, r, u, d, role, opts)
	}))
	t.Cleanup(ts.Close)
	t.Cleanup(release)
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	t.Cleanup(cancel)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ts.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+raw)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var ticket struct {
		Ticket string `json:"ticket"`
	}
	err = json.NewDecoder(resp.Body).Decode(&ticket)
	resp.Body.Close()
	if err != nil || resp.StatusCode != http.StatusCreated || ticket.Ticket == "" {
		t.Fatalf("ticket status=%d err=%v", resp.StatusCode, err)
	}
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/ws?ticket="+ticket.Ticket, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.CloseNow() })
	deviceID := <-registered
	if early {
		select {
		case <-arrived:
		case <-ctx.Done():
			t.Fatal("initial writer barrier not reached")
		}
		return deviceID, ctx, conn, release
	}
	if err := conn.Write(ctx, websocket.MessageText, []byte(`{"t":"ping","id":"ready"}`)); err != nil {
		t.Fatal(err)
	}
	for {
		_, raw, err := conn.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var ev struct {
			Type string `json:"t"`
			ID   string `json:"id"`
		}
		if err := json.Unmarshal(raw, &ev); err != nil {
			t.Fatal(err)
		}
		if ev.Type == "pong" && ev.ID == "ready" {
			break
		}
	}
	if beforePause != nil {
		beforePause(ctx, conn)
	}
	armed.Store(true)
	srv.hub.SendToDevice(deviceID, "fixture.before", nil)
	select {
	case <-arrived:
	case <-ctx.Done():
		t.Fatal("writer barrier not reached")
	}
	return deviceID, ctx, conn, release
}

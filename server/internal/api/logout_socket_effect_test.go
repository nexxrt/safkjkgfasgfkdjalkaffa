package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"hypercord/server/internal/auth"
)

func TestLogoutSocketEffects(t *testing.T) {
	for _, tc := range []struct {
		name             string
		delayed, expired bool
	}{
		{name: "current socket revoked"},
		{name: "replacement socket preserved", delayed: true},
		{name: "expired socket with removed session row", expired: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, router := newTestServer(t, 2)
			token := createTestSession(t, srv, "socket-logout", "member")
			userID, deviceID, err := srv.store.ValidateSession(auth.HashString(token), time.Now().Unix())
			if err != nil {
				t.Fatal(err)
			}
			newSession := func() (string, string) {
				t.Helper()
				raw, hash, err := auth.NewToken()
				if err != nil {
					t.Fatal(err)
				}
				if err := srv.store.CreateSession(hash, userID, deviceID, time.Now().Add(time.Hour).Unix()); err != nil {
					t.Fatal(err)
				}
				return raw, hash
			}
			second, _ := newSession()
			ts := httptest.NewServer(router)
			defer ts.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			connect := func(credential string) *websocket.Conn {
				t.Helper()
				ticker := time.NewTicker(25 * time.Millisecond)
				defer ticker.Stop()
				for {
					req, err := http.NewRequestWithContext(ctx, http.MethodPost, ts.URL+"/api/ws-ticket", nil)
					if err != nil {
						t.Fatal(err)
					}
					req.Header.Set("Authorization", "Bearer "+credential)
					res, err := ts.Client().Do(req)
					if err != nil {
						t.Fatal(err)
					}
					if res.StatusCode == http.StatusCreated {
						var ticket struct {
							Ticket string `json:"ticket"`
						}
						err := json.NewDecoder(res.Body).Decode(&ticket)
						res.Body.Close()
						if err != nil || ticket.Ticket == "" {
							t.Fatalf("invalid ticket: %v", err)
						}
						conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/ws?ticket="+url.QueryEscape(ticket.Ticket), &websocket.DialOptions{HTTPHeader: http.Header{"Origin": []string{ts.URL}}})
						if err != nil {
							t.Fatal(err)
						}
						readWSEvent(t, conn, "voice.snapshot", 3*time.Second)
						return conn
					}
					res.Body.Close()
					if res.StatusCode != http.StatusTooManyRequests {
						t.Fatalf("ticket status %d", res.StatusCode)
					}
					select {
					case <-ticker.C:
					case <-ctx.Done():
						t.Fatal("ticket rate limit did not expire")
					}
				}
			}
			old := connect(second)
			defer old.CloseNow()
			if tc.expired {
				now := time.Now().Unix()
				if _, err := srv.store.DB.Exec("UPDATE sessions SET expires_at = ? WHERE token_hash = ?", now-1, auth.HashString(second)); err != nil {
					t.Fatal(err)
				}
				if _, err := srv.store.CleanupExpired(now); err != nil {
					t.Fatal(err)
				}
				var count int
				if err := srv.store.DB.QueryRow("SELECT COUNT(*) FROM sessions WHERE token_hash = ?", auth.HashString(second)).Scan(&count); err != nil || count != 0 {
					t.Fatalf("expired session row remains: %d %v", count, err)
				}
			}
			if !tc.delayed {
				done := make(chan int, 1)
				go func() {
					req, err := http.NewRequestWithContext(ctx, http.MethodPost, ts.URL+"/api/auth/logout", nil)
					if err != nil {
						done <- 0
						return
					}
					req.Header.Set("Authorization", "Bearer "+token)
					res, err := ts.Client().Do(req)
					if err != nil {
						done <- 0
						return
					}
					res.Body.Close()
					done <- res.StatusCode
				}()
				readCtx, stopReading := context.WithTimeout(ctx, 3*time.Second)
				defer stopReading()
				for {
					_, _, err := old.Read(readCtx)
					if err != nil {
						if websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
							t.Fatalf("revoked socket close: %v", err)
						}
						break
					}
				}
				select {
				case status := <-done:
					if status != http.StatusOK {
						t.Fatalf("logout status %d", status)
					}
				case <-ctx.Done():
					t.Fatal("logout did not complete")
				}
				if _, _, err := srv.store.ValidateSession(auth.HashString(second), time.Now().Unix()); err == nil {
					t.Fatal("second session still active")
				}
				return
			}
			revoked, err := srv.store.RevokeDeviceSessionsForSession(auth.HashString(token), userID, deviceID, time.Now().Unix())
			if err != nil || len(revoked) != 2 {
				t.Fatalf("commit: %d %v", len(revoked), err)
			}
			// A real peer must read the old connection's replacement close.
			// Otherwise the Hub waits for the close handshake before publishing
			// the new connection and the test fails before the intended effect.
			oldClosed := make(chan error, 1)
			go func() {
				for {
					_, _, err := old.Read(ctx)
					if err != nil {
						oldClosed <- err
						return
					}
				}
			}()
			replacement, hash := newSession()
			current := connect(replacement)
			defer current.CloseNow()
			select {
			case err := <-oldClosed:
				if websocket.CloseStatus(err) != websocket.StatusNormalClosure {
					t.Fatalf("old socket replacement close: %v", err)
				}
			case <-ctx.Done():
				t.Fatal("old socket was not replaced")
			}
			// Execute the same production post-commit effect used by logout
			// only after the new connection has received its initial snapshot.
			// The separate reader lets the old implementation finish Close.
			probe := make(chan error, 1)
			go func() {
				for {
					_, data, err := current.Read(ctx)
					if err != nil {
						probe <- err
						return
					}
					var event struct {
						Type string `json:"t"`
						ID   string `json:"id"`
					}
					if err := json.Unmarshal(data, &event); err != nil {
						probe <- err
						return
					}
					if event.Type == "pong" && event.ID == "new-session-probe" {
						probe <- nil
						return
					}
				}
			}()
			srv.applyLogoutEffects(userID, deviceID, revoked)
			srv.applyLogoutEffects(userID, deviceID, revoked)
			if err := current.Write(ctx, websocket.MessageText, []byte(`{"t":"ping","id":"new-session-probe"}`)); err != nil {
				t.Fatalf("replacement socket disconnected: %v", err)
			}
			select {
			case err := <-probe:
				if err != nil {
					t.Fatalf("replacement socket disconnected: %v", err)
				}
			case <-ctx.Done():
				t.Fatal("replacement socket did not respond")
			}
			if _, _, err := srv.store.ValidateSession(hash, time.Now().Unix()); err != nil {
				t.Fatal(err)
			}
		})
	}
}

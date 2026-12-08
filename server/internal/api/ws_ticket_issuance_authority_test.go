package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"hypercord/server/internal/auth"
)

func TestWebSocketTicketRechecksAuthorityAfterAdmission(t *testing.T) {
	for _, tc := range []struct {
		name, change string
		want         int
	}{
		{"logout", "logout", http.StatusUnauthorized},
		{"expired", "expiry", http.StatusUnauthorized},
		{"device revoked", "device", http.StatusUnauthorized},
		{"account disabled", "user", http.StatusUnauthorized},
		{"store unavailable", "store_error", http.StatusServiceUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, router := newTestServer(t, 3)
			token := createTestSession(t, srv, "ticket-admission", "member")
			hash := auth.HashString(token)
			uid, did, err := srv.store.ValidateSession(hash, time.Now().Unix())
			if err != nil {
				t.Fatal(err)
			}
			arrived, released := make(chan struct{}), make(chan struct{})
			var once sync.Once
			release := func() { once.Do(func() { close(released) }) }
			held := srv.requireAuth(func(w http.ResponseWriter, r *http.Request) {
				close(arrived)
				select {
				case <-released:
					srv.handleCreateWebSocketTicket(w, r)
				case <-r.Context().Done():
				}
			})
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/ws-ticket" && r.Header.Get("X-Test-Hold") == "1" {
					held(w, r)
					return
				}
				router.ServeHTTP(w, r)
			}))
			defer ts.Close()
			defer release()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			type result struct {
				status int
				ticket string
				err    error
			}
			request := func(path, credential string, hold bool) result {
				req, err := http.NewRequestWithContext(ctx, http.MethodPost, ts.URL+path, nil)
				if err != nil {
					return result{err: err}
				}
				req.Header.Set("Authorization", "Bearer "+credential)
				if hold {
					req.Header.Set("X-Test-Hold", "1")
				}
				res, err := ts.Client().Do(req)
				if err != nil {
					return result{err: err}
				}
				defer res.Body.Close()
				var body struct {
					Ticket string `json:"ticket"`
				}
				err = json.NewDecoder(res.Body).Decode(&body)
				return result{res.StatusCode, body.Ticket, err}
			}
			pending := make(chan result, 1)
			go func() { pending <- request("/api/ws-ticket", token, true) }()
			select {
			case <-arrived:
			case <-ctx.Done():
				t.Fatal("request did not reach admission barrier")
			}
			switch tc.change {
			case "logout":
				got := request("/api/auth/logout", token, false)
				if got.err != nil || got.status != http.StatusOK {
					t.Fatalf("logout: %+v", got)
				}
			case "expiry":
				_, err = srv.store.DB.Exec("UPDATE sessions SET expires_at = ? WHERE token_hash = ?", time.Now().Unix()-1, hash)
			case "device":
				err = srv.store.RevokeDevice(uid, did)
			case "user":
				err = srv.store.DisableUser(uid)
			case "store_error":
				_, err = srv.store.DB.Exec("ALTER TABLE sessions RENAME TO sessions_unavailable")
			}
			if err != nil {
				t.Fatal(err)
			}
			release()
			select {
			case got := <-pending:
				if got.err != nil || got.status != tc.want || got.ticket != "" {
					t.Errorf("stale ticket response: status=%d ticket present=%t err=%v; want %d without ticket", got.status, got.ticket != "", got.err, tc.want)
				}
				if got.ticket != "" {
					if _, ok := srv.auth.ConsumeWebSocketTicket(got.ticket); ok {
						t.Error("stale ticket published")
					}
				}
			case <-ctx.Done():
				t.Fatal("stale ticket request did not complete")
			}
			if tc.change == "logout" || tc.change == "expiry" {
				replacement, replacementHash, err := auth.NewToken()
				if err != nil {
					t.Fatal(err)
				}
				if err := srv.store.CreateSession(replacementHash, uid, did, time.Now().Add(time.Hour).Unix()); err != nil {
					t.Fatal(err)
				}
				conn := dialTestWS(t, ts.URL, replacement)
				defer conn.CloseNow()
				readWSEvent(t, conn, "voice.snapshot", 3*time.Second)
			}
		})
	}
}

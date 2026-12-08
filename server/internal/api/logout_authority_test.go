package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"hypercord/server/internal/auth"
)

// Pause only the test request after the real authentication middleware has
// admitted it. Other requests use the production router unchanged.
func TestLogoutRechecksAuthorityAfterAdmission(t *testing.T) {
	srv, router := newTestServer(t, 2)
	token := createTestSession(t, srv, "logout-authority", "member")
	userID, deviceID, err := srv.store.ValidateSession(auth.HashString(token), time.Now().Unix())
	if err != nil {
		t.Fatal(err)
	}
	arrived := make(chan struct{})
	released := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(released) }) }
	held := srv.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		close(arrived)
		select {
		case <-released:
			srv.handleLogout(w, r)
		case <-r.Context().Done():
		}
	})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/auth/logout" && r.Header.Get("X-Test-Hold") == "1" {
			held(w, r)
			return
		}
		router.ServeHTTP(w, r)
	}))
	defer server.Close()
	defer release()
	client := &http.Client{Timeout: 10 * time.Second}
	type result struct {
		status int
		err    error
	}
	request := func(method, path, credential string, hold bool) (int, error) {
		req, err := http.NewRequest(method, server.URL+path, nil)
		if err != nil {
			return 0, err
		}
		req.Header.Set("Authorization", "Bearer "+credential)
		if hold {
			req.Header.Set("X-Test-Hold", "1")
		}
		resp, err := client.Do(req)
		if err != nil {
			return 0, err
		}
		defer resp.Body.Close()
		return resp.StatusCode, nil
	}
	pending := make(chan result, 1)
	go func() {
		status, err := request(http.MethodPost, "/api/auth/logout", token, true)
		pending <- result{status, err}
	}()
	select {
	case <-arrived:
	case <-time.After(5 * time.Second):
		t.Fatal("logout did not reach post-authentication barrier")
	}
	if status, err := request(http.MethodPost, "/api/auth/logout", token, false); err != nil || status != http.StatusOK {
		t.Fatalf("current logout: status=%d err=%v", status, err)
	}
	replacement, replacementHash, err := auth.NewToken()
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.store.CreateSession(replacementHash, userID, deviceID, time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	ticketResponse := doRaw(t, router, http.MethodPost, "/api/ws-ticket", replacement, nil)
	if ticketResponse.Code != http.StatusCreated {
		t.Fatalf("replacement ticket: %d %s", ticketResponse.Code, ticketResponse.Body.String())
	}
	var ticketBody struct {
		Ticket string `json:"ticket"`
	}
	if err := json.Unmarshal(ticketResponse.Body.Bytes(), &ticketBody); err != nil || ticketBody.Ticket == "" {
		t.Fatalf("replacement ticket missing: %v", err)
	}
	release()
	select {
	case got := <-pending:
		if got.err != nil || got.status != http.StatusUnauthorized {
			t.Errorf("stale admitted logout: status=%d err=%v; want 401", got.status, got.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("stale logout did not complete")
	}
	if status, err := request(http.MethodGet, "/api/users/me/permissions", replacement, false); err != nil || status != http.StatusOK {
		t.Errorf("replacement session: status=%d err=%v; want 200", status, err)
	}
	if _, ok := srv.auth.ConsumeWebSocketTicket(ticketBody.Ticket); !ok {
		t.Error("replacement WebSocket ticket was revoked")
	}
}

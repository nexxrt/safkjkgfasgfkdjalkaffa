package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"hypercord/server/internal/auth"
)

// Pause the real handshake after the ticket is consumed and the session is
// authenticated, but before Hub registration. Use real HTTP/WS and SQLite.
func TestWebSocketRegistrationRechecksRevokedSession(t *testing.T) {
	srv, router := newTestServer(t, 2)
	token := createTestSession(t, srv, "ws-registration-authority", "member")
	userID, deviceID, err := srv.store.ValidateSession(auth.HashString(token), time.Now().Unix())
	if err != nil {
		t.Fatal(err)
	}
	arrived := make(chan struct{})
	released := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(released) }) }
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ws" || r.Header.Get("X-Test-Hold") != "1" {
			router.ServeHTTP(w, r)
			return
		}
		user, device, role, opts, ok := srv.authenticateWebSocketRequest(r)
		if !ok {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		close(arrived)
		select {
		case <-released:
			srv.hub.HandleWSWithOptions(w, r, user, device, role, opts)
		case <-r.Context().Done():
		}
	}))
	defer server.Close()
	defer release()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	createTicket := func(credential string) string {
		t.Helper()
		res := doRaw(t, router, http.MethodPost, "/api/ws-ticket", credential, nil)
		if res.Code != http.StatusCreated {
			t.Fatalf("issue ticket: %d %s", res.Code, res.Body.String())
		}
		var payload struct {
			Ticket string `json:"ticket"`
		}
		if err := json.Unmarshal(res.Body.Bytes(), &payload); err != nil || payload.Ticket == "" {
			t.Fatalf("invalid ticket response: %v", err)
		}
		return payload.Ticket
	}
	dial := func(ticket string, hold bool) (*websocket.Conn, error) {
		headers := http.Header{"Origin": []string{server.URL}}
		if hold {
			headers.Set("X-Test-Hold", "1")
		}
		conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http")+"/ws?ticket="+url.QueryEscape(ticket), &websocket.DialOptions{HTTPHeader: headers})
		return conn, err
	}
	type result struct {
		conn *websocket.Conn
		err  error
	}
	pending := make(chan result, 1)
	oldTicket := createTicket(token)
	go func() {
		conn, err := dial(oldTicket, true)
		pending <- result{conn, err}
	}()
	select {
	case <-arrived:
	case <-ctx.Done():
		t.Fatal("old handshake never reached authenticated barrier")
	}

	if res := doRaw(t, router, http.MethodPost, "/api/auth/logout", token, nil); res.Code != http.StatusOK {
		t.Fatalf("logout: %d %s", res.Code, res.Body.String())
	}
	newToken, newHash, err := auth.NewToken()
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.store.CreateSession(newHash, userID, deviceID, time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	replacement, err := dial(createTicket(newToken), false)
	if err != nil {
		t.Fatal(err)
	}
	defer replacement.CloseNow()
	// Initial snapshot demonstrates that the replacement has been registered.
	readWSEvent(t, replacement, "voice.snapshot", 3*time.Second)
	release()

	var stale *websocket.Conn
	select {
	case got := <-pending:
		if got.err != nil {
			t.Fatalf("expected upgrade followed by policy close: %v", got.err)
		}
		stale = got.conn
	case <-ctx.Done():
		t.Fatal("held handshake did not finish")
	}
	defer stale.CloseNow()
	readCtx, stop := context.WithTimeout(ctx, 3*time.Second)
	_, data, readErr := stale.Read(readCtx)
	stop()
	if websocket.CloseStatus(readErr) != websocket.StatusPolicyViolation {
		t.Errorf("stale connection was not rejected by policy: frame=%s err=%v", data, readErr)
	}
	// The replacement must still handle a new application event.
	if err := replacement.Write(ctx, websocket.MessageText, []byte(`{"t":"ping","id":"replacement-probe"}`)); err != nil {
		t.Fatalf("replacement disconnected: %v", err)
	}
	for {
		_, data, err := replacement.Read(ctx)
		if err != nil {
			t.Fatalf("replacement did not respond: %v", err)
		}
		var event struct {
			Type string `json:"t"`
			ID   string `json:"id"`
		}
		if err := json.Unmarshal(data, &event); err != nil {
			t.Fatal(err)
		}
		if event.Type == "pong" && event.ID == "replacement-probe" {
			break
		}
	}
	if _, _, err := srv.store.ValidateSession(newHash, time.Now().Unix()); err != nil {
		t.Fatal(err)
	}
	// The stale ticket has already been consumed and cannot be replayed.
	if conn, err := dial(oldTicket, false); err == nil {
		conn.CloseNow()
		t.Fatal("consumed ticket was accepted")
	} else if errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("ticket replay check timed out")
	}
}

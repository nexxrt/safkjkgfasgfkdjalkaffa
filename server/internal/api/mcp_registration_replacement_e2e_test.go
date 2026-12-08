package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"hypercord/server/internal/mcp"
)

func TestMCPRegistrationPreservesValidReplacement(t *testing.T) {
	for _, rotate := range []bool{false, true} {
		t.Run(fmt.Sprintf("rotate=%t", rotate), func(t *testing.T) {
			srv, router := newTestServer(t, 3)
			adminToken := createTestSession(t, srv, "registration-owner", "admin")
			owner, err := srv.store.GetUserByUsername("registration-owner")
			if err != nil {
				t.Fatal(err)
			}
			bot, raw, err := srv.mcp.CreateBot(owner.UserID, mcp.CreateBotParams{Username: "registrationbot", Scopes: []string{mcp.ScopeChatRead, mcp.ScopeChatWrite}})
			if err != nil {
				t.Fatal(err)
			}
			arrived, released := make(chan struct{}), make(chan struct{})
			var once sync.Once
			release := func() { once.Do(func() { close(released) }) }
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
			defer ts.Close()
			defer release()
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			issueTicket := func(key string) string {
				t.Helper()
				for {
					req, err := http.NewRequestWithContext(ctx, http.MethodPost, ts.URL+"/api/mcp/ws-ticket", nil)
					if err != nil {
						t.Fatal(err)
					}
					req.Header.Set("Authorization", "Bearer "+key)
					resp, err := http.DefaultClient.Do(req)
					if err != nil {
						t.Fatal(err)
					}
					if resp.StatusCode == http.StatusTooManyRequests {
						resp.Body.Close()
						// Retry the real endpoint only on its explicit issuance rate limit.
						timer := time.NewTimer(100 * time.Millisecond)
						select {
						case <-timer.C:
						case <-ctx.Done():
							timer.Stop()
							t.Fatal(ctx.Err())
						}
						continue
					}
					var out struct {
						Ticket string `json:"ticket"`
					}
					err = json.NewDecoder(resp.Body).Decode(&out)
					resp.Body.Close()
					if err != nil || resp.StatusCode != http.StatusCreated || out.Ticket == "" {
						t.Fatalf("ticket status=%d err=%v", resp.StatusCode, err)
					}
					return out.Ticket
				}
			}
			dial := func(ticket string, hold bool) (*websocket.Conn, error) {
				headers := http.Header{}
				if hold {
					headers.Set("X-Test-Hold", "1")
				}
				conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/ws?ticket="+ticket, &websocket.DialOptions{HTTPHeader: headers})
				return conn, err
			}
			probe := func(c *websocket.Conn, id string) error {
				b, err := json.Marshal(map[string]string{"t": "ping", "id": id})
				if err != nil {
					return err
				}
				if err := c.Write(ctx, websocket.MessageText, b); err != nil {
					return err
				}
				for {
					_, b, err := c.Read(ctx)
					if err != nil {
						return err
					}
					var ev struct {
						Type string `json:"t"`
						ID   string `json:"id"`
					}
					if err := json.Unmarshal(b, &ev); err != nil {
						return err
					}
					if ev.Type == "pong" && ev.ID == id {
						return nil
					}
				}
			}
			type result struct {
				conn *websocket.Conn
				err  error
			}
			pending := make(chan result, 1)
			oldTicket := issueTicket(raw)
			go func() { c, e := dial(oldTicket, true); pending <- result{c, e} }()
			select {
			case <-arrived:
			case got := <-pending:
				if got.conn != nil {
					got.conn.CloseNow()
				}
				t.Fatalf("old ticket did not reach barrier: %v", got.err)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			replacementKey := raw
			if rotate {
				req, err := http.NewRequestWithContext(ctx, http.MethodPost, ts.URL+"/api/bots/"+bot.BotID+"/rotate-key", nil)
				if err != nil {
					t.Fatal(err)
				}
				req.Header.Set("Authorization", "Bearer "+adminToken)
				resp, err := http.DefaultClient.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				var out struct {
					Key string `json:"api_key"`
				}
				err = json.NewDecoder(resp.Body).Decode(&out)
				resp.Body.Close()
				if err != nil || resp.StatusCode != http.StatusOK || out.Key == "" {
					t.Fatalf("rotation status=%d err=%v", resp.StatusCode, err)
				}
				replacementKey = out.Key
			}
			replacement, err := dial(issueTicket(replacementKey), false)
			if err != nil {
				t.Fatal(err)
			}
			defer replacement.CloseNow()
			if err := probe(replacement, "replacement-ready"); err != nil {
				t.Fatal(err)
			}
			// Read the displaced connection so its closing handshake completes while
			// the valid held connection registers.
			displaced := make(chan error, 1)
			if !rotate {
				go func() {
					for {
						_, _, err := replacement.Read(ctx)
						if err != nil {
							displaced <- err
							return
						}
					}
				}()
			}
			release()
			var held *websocket.Conn
			select {
			case got := <-pending:
				if got.err != nil {
					t.Fatal(got.err)
				}
				held = got.conn
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			defer held.CloseNow()
			if rotate {
				_ = held.Write(ctx, websocket.MessageText, []byte(`{"t":"ping","id":"stale-probe"}`))
				_, _, err := held.Read(ctx)
				if websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
					t.Errorf("stale registration not rejected: %v", err)
				}
				if err := probe(replacement, "replacement-survives"); err != nil {
					t.Errorf("valid replacement lost: %v", err)
				}
			} else {
				if err := probe(held, "valid-replacement"); err != nil {
					t.Fatal(err)
				}
				select {
				case err := <-displaced:
					if websocket.CloseStatus(err) != websocket.StatusNormalClosure {
						t.Errorf("wrong close status: %v", err)
					}
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
			}
			ids := srv.hub.OnlineDeviceIDs()
			if len(ids) != 1 || ids[0] != "bot-"+bot.BotID {
				t.Errorf("unexpected published devices: %v", ids)
			}
			if c, err := dial(oldTicket, false); err == nil {
				c.CloseNow()
				t.Error("old ticket replayed")
			}
		})
	}
}

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"hypercord/server/internal/mcp"
	"hypercord/server/internal/modules"
)

func expectNoWSEvent(t *testing.T, conn *websocket.Conn, forbiddenType string, wait time.Duration) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return // timeout reached with no forbidden event
		}
		var env struct {
			Type string `json:"t"`
		}
		if json.Unmarshal(data, &env) == nil && env.Type == forbiddenType {
			t.Fatalf("unexpected forbidden WS event %q received: %s", forbiddenType, string(data))
		}
	}
}

func TestModuleCallerACLKvActionsEventsAndSecrets(t *testing.T) {
	// HC-23, HC-28, HC-30, HC-35, HC-36, HC-50 end-to-end REST + live WS verification.
	srv, handler := newTestServer(t, 10)
	adminToken := createTestSession(t, srv, "sec-admin", "admin")
	memberAToken := createTestSession(t, srv, "sec-alice", "member")
	memberBToken := createTestSession(t, srv, "sec-bob", "member")
	adminUser, _ := srv.store.GetUserByUsername("sec-admin")
	aliceUser, _ := srv.store.GetUserByUsername("sec-alice")

	// Create private channel accessible only to Alice (and admin).
	rrPriv := doJSON(t, handler, http.MethodPost, "/api/channels", adminToken, map[string]any{
		"name": "alice-only", "kind": "text", "allowed_users": []string{aliceUser.UserID},
	})
	if rrPriv.Code != http.StatusCreated {
		t.Fatalf("create private channel: %d %s", rrPriv.Code, rrPriv.Body.String())
	}
	var privCh struct {
		ChannelID string `json:"channel_id"`
	}
	_ = json.Unmarshal(rrPriv.Body.Bytes(), &privCh)

	// Install module with KV, events (default allow_member_emit=false), secret setting, and HTTPS webhook.
	modManifest := modules.Manifest{
		ID:          "community.acl-test",
		Name:        "ACL Test",
		Version:     "1.0.0",
		Kind:        modules.KindHybrid,
		APIVersion:  modules.CoreAPIVersion,
		Permissions: []modules.Permission{modules.PermUIRail, modules.PermServerKV, modules.PermEventsEmit, modules.PermServerWebhook},
		SettingsSchema: []modules.SettingField{
			{Key: "public_note", Type: "string", Label: "Note", Default: "ok"},
			{Key: "api_token", Type: "string", Label: "Secret Token", Secret: true},
		},
		Entrypoints: modules.Entrypoints{
			Client: &modules.ClientEntrypoint{Slot: "modal", ViewType: "declarative", Title: "ACL"},
			Server: &modules.ServerEntrypoint{
				Actions:    []string{"ping", "kv.get", "kv.set", "kv.list", "kv.delete", "event.emit", "notify"},
				WebhookURL: "https://hooks.example.com/acl",
			},
		},
	}
	if rr := doJSON(t, handler, http.MethodPost, "/api/modules", adminToken, modManifest); rr.Code != http.StatusCreated {
		t.Fatalf("install acl-test: %d %s", rr.Code, rr.Body.String())
	}

	// HC-23: Admin writes global KV; member MUST NOT read, list, overwrite, or delete global or arbitrary scopes!
	if rr := doJSON(t, handler, http.MethodPut, "/api/modules/community.acl-test/kv/shared?scope=global", adminToken, map[string]any{"value": "admin-val"}); rr.Code != http.StatusOK {
		t.Fatalf("admin global set failed: %d %s", rr.Code, rr.Body.String())
	}
	for _, tc := range []struct {
		method, path string
		body         any
	}{
		{http.MethodGet, "/api/modules/community.acl-test/kv/shared?scope=global", nil},
		{http.MethodGet, "/api/modules/community.acl-test/kv/shared", nil}, // omitted defaults to global -> 403
		{http.MethodGet, "/api/modules/community.acl-test/kv?scope=global", nil},
		{http.MethodPut, "/api/modules/community.acl-test/kv/shared?scope=global", map[string]any{"value": "pwned"}},
		{http.MethodDelete, "/api/modules/community.acl-test/kv/shared?scope=global", nil},
		{http.MethodPut, "/api/modules/community.acl-test/kv/x?scope=arbitrary", map[string]any{"value": "x"}},
		{http.MethodGet, "/api/modules/community.acl-test/kv/x?scope=user:" + adminUser.UserID, nil},
		{http.MethodPost, "/api/modules/community.acl-test/actions/kv.get", map[string]any{"payload": map[string]any{"scope": "global", "key": "shared"}}},
		{http.MethodPost, "/api/modules/community.acl-test/actions/kv.set", map[string]any{"payload": map[string]any{"scope": "global", "key": "shared", "value": "pwn"}}},
		{http.MethodPost, "/api/modules/community.acl-test/actions/notify", map[string]any{"payload": map[string]any{"msg": "hi"}}},
		{http.MethodPost, "/api/modules/community.acl-test/events", map[string]any{"topic": "mod.community.acl-test.probe", "payload": map[string]any{"secret": "x"}}},
	} {
		rr := doJSON(t, handler, tc.method, tc.path, memberAToken, tc.body)
		if rr.Code != http.StatusForbidden {
			t.Fatalf("HC-23 violation: member %s %s returned %d (want 403): %s", tc.method, tc.path, rr.Code, rr.Body.String())
		}
	}

	// Member CAN read/write/delete their own personal scope (?scope=me and ?scope=user:<self>).
	if rr := doJSON(t, handler, http.MethodPut, "/api/modules/community.acl-test/kv/pref?scope=me", memberAToken, map[string]any{"value": "alice-pref"}); rr.Code != http.StatusOK {
		t.Fatalf("member personal KV set failed: %d %s", rr.Code, rr.Body.String())
	}
	if rr := doJSON(t, handler, http.MethodGet, "/api/modules/community.acl-test/kv/pref?scope=user:"+aliceUser.UserID, memberAToken, nil); rr.Code != http.StatusOK {
		t.Fatalf("member personal KV get failed: %d %s", rr.Code, rr.Body.String())
	}

	// HC-23: Verify KVNamespaces allowlist blocks undeclared namespaces even for admin.
	nsMod := modules.Manifest{
		ID: "community.ns-only", Name: "NSOnly", Version: "1.0.0",
		Kind: modules.KindServer, APIVersion: modules.CoreAPIVersion,
		Permissions: []modules.Permission{modules.PermServerKV},
		Entrypoints: modules.Entrypoints{Server: &modules.ServerEntrypoint{
			Actions:      []string{"ping"},
			KVNamespaces: []string{"audit"},
		}},
	}
	if rr := doJSON(t, handler, http.MethodPost, "/api/modules", adminToken, nsMod); rr.Code != http.StatusCreated {
		t.Fatalf("install ns-only: %d %s", rr.Code, rr.Body.String())
	}
	if rr := doJSON(t, handler, http.MethodPut, "/api/modules/community.ns-only/kv/k1?scope=global", adminToken, map[string]any{"value": 1}); rr.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for global when kv_namespaces only allows [audit], got %d", rr.Code)
	}
	if rr := doJSON(t, handler, http.MethodPut, "/api/modules/community.ns-only/kv/k1?scope=audit", adminToken, map[string]any{"value": 1}); rr.Code != http.StatusOK {
		t.Fatalf("expected 200 for declared custom namespace [audit], got %d %s", rr.Code, rr.Body.String())
	}

	// HC-50: Secrets + WebhookURL redacted from GET /api/modules*, WS module.updated, and admin-only /secrets.
	ts := httptest.NewServer(handler)
	defer ts.Close()
	aliceWS := dialTestWS(t, ts.URL, memberAToken)
	bobWS := dialTestWS(t, ts.URL, memberBToken)

	if rr := doJSON(t, handler, http.MethodPut, "/api/modules/community.acl-test/settings", adminToken, map[string]any{
		"settings": map[string]any{
			"public_note": "visible",
			"api_token":   "synthetic-secret-xyz-789",
		},
	}); rr.Code != http.StatusOK {
		t.Fatalf("update settings with secret: %d %s", rr.Code, rr.Body.String())
	}
	wsUpd := readWSEvent(t, aliceWS, "module.updated", 3*time.Second)
	wsBytes, _ := json.Marshal(wsUpd)
	if strings.Contains(string(wsBytes), "synthetic-secret-xyz-789") || strings.Contains(string(wsBytes), "hooks.example.com") {
		t.Fatalf("HC-50 violation: WS module.updated leaked secret or webhook_url: %s", string(wsBytes))
	}
	for _, ep := range []string{"/api/modules", "/api/modules/community.acl-test"} {
		rr := doJSON(t, handler, http.MethodGet, ep, memberAToken, nil)
		if rr.Code != http.StatusOK {
			t.Fatalf("GET %s failed: %d", ep, rr.Code)
		}
		if strings.Contains(rr.Body.String(), "synthetic-secret-xyz-789") || strings.Contains(rr.Body.String(), "hooks.example.com") {
			t.Fatalf("HC-50 violation: %s leaked secret or webhook_url: %s", ep, rr.Body.String())
		}
	}
	if rr := doJSON(t, handler, http.MethodGet, "/api/modules/community.acl-test/secrets", memberAToken, nil); rr.Code != http.StatusForbidden {
		t.Fatalf("member GET /secrets must be 403, got %d", rr.Code)
	}
	rrAdminSec := doJSON(t, handler, http.MethodGet, "/api/modules/community.acl-test/secrets", adminToken, nil)
	if rrAdminSec.Code != http.StatusOK || !strings.Contains(rrAdminSec.Body.String(), "synthetic-secret-xyz-789") {
		t.Fatalf("admin GET /secrets failed: %d %s", rrAdminSec.Code, rrAdminSec.Body.String())
	}

	// HC-28: Audience-scoped module events & rate limiting (member-enabled module).
	evMod := modules.Manifest{
		ID: "community.events-mod", Name: "EventsMod", Version: "1.0.0",
		Kind: modules.KindServer, APIVersion: modules.CoreAPIVersion,
		Permissions: []modules.Permission{modules.PermEventsEmit},
		Entrypoints: modules.Entrypoints{Server: &modules.ServerEntrypoint{
			Actions:         []string{"event.emit"},
			AllowMemberEmit: true,
		}},
	}
	if rr := doJSON(t, handler, http.MethodPost, "/api/modules", adminToken, evMod); rr.Code != http.StatusCreated {
		t.Fatalf("install events-mod: %d %s", rr.Code, rr.Body.String())
	}
	// Self-scoped event from Alice -> Alice receives, Bob does NOT!
	if rr := doJSON(t, handler, http.MethodPost, "/api/modules/community.events-mod/events", memberAToken, map[string]any{
		"topic":    "mod.community.events-mod.private",
		"audience": map[string]any{"scope": "self"},
		"payload":  map[string]any{"marker": "alice-secret-payload"},
	}); rr.Code != http.StatusOK {
		t.Fatalf("self event emit failed: %d %s", rr.Code, rr.Body.String())
	}
	gotAlice := readWSEvent(t, aliceWS, "module.event", 3*time.Second)
	if gotAlice["topic"] != "mod.community.events-mod.private" {
		t.Fatalf("unexpected alice event: %+v", gotAlice)
	}
	expectNoWSEvent(t, bobWS, "module.event", 250*time.Millisecond)

	// Channel-scoped event to Alice's private channel -> Alice receives, Bob does NOT; Bob cannot emit to Alice's channel!
	if rr := doJSON(t, handler, http.MethodPost, "/api/modules/community.events-mod/events", memberBToken, map[string]any{
		"topic":    "mod.community.events-mod.ch",
		"audience": map[string]any{"scope": "channel", "channel_id": privCh.ChannelID},
		"payload":  map[string]any{"x": 1},
	}); rr.Code != http.StatusForbidden {
		t.Fatalf("Bob emitting into Alice's private channel must be 403, got %d", rr.Code)
	}
	if rr := doJSON(t, handler, http.MethodPost, "/api/modules/community.events-mod/events", memberAToken, map[string]any{
		"topic":    "mod.community.events-mod.ch",
		"audience": map[string]any{"scope": "channel", "channel_id": privCh.ChannelID},
		"payload":  map[string]any{"marker": "private-ch"},
	}); rr.Code != http.StatusOK {
		t.Fatalf("Alice emitting into her private channel failed: %d %s", rr.Code, rr.Body.String())
	}
	_ = readWSEvent(t, aliceWS, "module.event", 3*time.Second)
	expectNoWSEvent(t, bobWS, "module.event", 250*time.Millisecond)

	// Member cannot escalate to room or admins audience.
	if rr := doJSON(t, handler, http.MethodPost, "/api/modules/community.events-mod/events", memberAToken, map[string]any{
		"topic":    "mod.community.events-mod.room",
		"audience": map[string]any{"scope": "room"},
	}); rr.Code != http.StatusForbidden {
		t.Fatalf("member emitting room broadcast must be 403, got %d", rr.Code)
	}

	// Rate limit: 35 bursts from Alice -> must hit 429 Too Many Requests!
	hit429 := false
	for i := 0; i < 35; i++ {
		rr := doJSON(t, handler, http.MethodPost, "/api/modules/community.events-mod/events", memberAToken, map[string]any{
			"topic":    "mod.community.events-mod.burst",
			"audience": map[string]any{"scope": "self"},
		})
		if rr.Code == http.StatusTooManyRequests {
			hit429 = true
			break
		}
	}
	if !hit429 {
		t.Fatal("expected 429 Too Many Requests on rapid module event burst")
	}

	// HC-30 & HC-36: Verify builtin manifest action & route contracts.
	tamaSt, err := srv.modules.Get(modules.BuiltinTamagotchiID)
	if err != nil {
		t.Fatal(err)
	}
	if len(tamaSt.Manifest.Entrypoints.Server.Routes) != 0 {
		t.Fatalf("HC-36: builtin.tamagotchi must not declare Core routes, got %v", tamaSt.Manifest.Entrypoints.Server.Routes)
	}
	if rr := doJSON(t, handler, http.MethodPost, "/api/modules/"+modules.BuiltinTamagotchiID+"/actions/metrics.snapshot", memberAToken, map[string]any{}); rr.Code != http.StatusOK {
		t.Fatalf("declared tamagotchi metrics.snapshot failed: %d %s", rr.Code, rr.Body.String())
	}
	if rr := doJSON(t, handler, http.MethodPost, "/api/modules/"+modules.BuiltinTamagotchiID+"/actions/undeclared_op", adminToken, map[string]any{}); rr.Code != http.StatusForbidden {
		t.Fatalf("undeclared builtin action must be 403, got %d", rr.Code)
	}
}

type stubResolver struct {
	ips []net.IPAddr
}

func (r stubResolver) LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error) {
	return r.ips, nil
}

func TestWebhookHTTPSOnlyAndRedirectDowngradeBlocked(t *testing.T) {
	// HC-35: HTTPS-only URL validator & redirect downgrade protection.
	resolver := stubResolver{ips: []net.IPAddr{{IP: net.ParseIP("93.184.216.34")}}}
	for _, bad := range []string{
		"http://hooks.example.com/v1",
		"https://hooks.example.com/v1?token=abc",
		"https://user:pass@hooks.example.com/v1",
		"https://hooks.example.com:8443/v1",
		"https://hooks.example.com/v1#frag",
	} {
		u, err := url.Parse(bad)
		if err != nil {
			t.Fatal(err)
		}
		if err := validateHTTPSPublicURL(context.Background(), u, resolver); err == nil {
			t.Fatalf("expected validateHTTPSPublicURL(%q) to fail", bad)
		}
	}
	goodURL, _ := url.Parse("https://hooks.example.com/v1/hook")
	if err := validateHTTPSPublicURL(context.Background(), goodURL, resolver); err != nil {
		t.Fatalf("expected valid HTTPS webhook URL to pass, got %v", err)
	}

	// Verify HTTPS-only client rejects HTTPS -> HTTP redirect downgrade.
	client := newSafeHTTPSOnlyHTTPClientWithDial(time.Second, resolver, func(ctx context.Context, network, address string) (net.Conn, error) {
		return nil, net.ErrClosed
	})
	prevReq, _ := http.NewRequest(http.MethodPost, "https://hooks.example.com/v1/hook", nil)
	nextReq, _ := http.NewRequest(http.MethodGet, "http://hooks.example.com/downgraded", nil)
	if err := client.CheckRedirect(nextReq, []*http.Request{prevReq}); err == nil {
		t.Fatal("expected HTTPS->HTTP redirect downgrade to be blocked")
	}
}

func TestMCPModuleDisableClosesWSRevokesTicketsAndGatesTools(t *testing.T) {
	// HC-40 + HC-41: disabling builtin.kanban/whiteboard blocks MCP tools; disabling builtin.mcp closes live MCP WS & revokes pre-issued tickets!
	srv, handler := newTestServer(t, 10)
	adminToken := createTestSession(t, srv, "mcp-admin", "admin")
	adminUser, _ := srv.store.GetUserByUsername("mcp-admin")

	_, mcpRawKey, err := srv.mcp.CreateMCPKeyForUser(adminUser.UserID, adminUser.UserID, "ops", mcp.AllScopes(), "", nil, 0)
	if err != nil {
		t.Fatal(err)
	}

	ts := httptest.NewServer(handler)
	defer ts.Close()

	// Helper to issue an MCP WS ticket.
	issueMCPTicket := func() string {
		req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/mcp/ws-ticket", nil)
		req.Header.Set("Authorization", "Bearer "+mcpRawKey)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("issue MCP WS ticket status=%d", resp.StatusCode)
		}
		var out struct {
			Ticket string `json:"ticket"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return out.Ticket
	}

	// 1. HC-40: Disable builtin.kanban -> kanban_create_task rejected over /mcp and hidden from tools/list.
	if rr := doJSON(t, handler, http.MethodPatch, "/api/modules/"+modules.BuiltinKanbanID+"/state", adminToken, map[string]any{"enabled": false}); rr.Code != http.StatusOK {
		t.Fatalf("disable kanban: %d", rr.Code)
	}
	postMCP := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewBufferString(body))
		req.Header.Set("Authorization", "Bearer "+mcpRawKey)
		req.Header.Set("Content-Type", "application/json")
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, req)
		return rr
	}
	rrList := postMCP(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	if strings.Contains(rrList.Body.String(), "kanban_create_task") {
		t.Fatalf("HC-40: disabled kanban tool still appeared in tools/list: %s", rrList.Body.String())
	}
	rrCall := postMCP(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"kanban_create_task","arguments":{"title":"should fail"}}}`)
	if !strings.Contains(rrCall.Body.String(), `"error"`) || !strings.Contains(rrCall.Body.String(), "disabled") {
		t.Fatalf("HC-40: disabled kanban tool call succeeded: %s", rrCall.Body.String())
	}
	// Disable builtin.whiteboard -> whiteboard_upsert_element rejected too!
	if rr := doJSON(t, handler, http.MethodPatch, "/api/modules/"+modules.BuiltinWhiteboardID+"/state", adminToken, map[string]any{"enabled": false}); rr.Code != http.StatusOK {
		t.Fatalf("disable whiteboard: %d", rr.Code)
	}
	rrWB := postMCP(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"whiteboard_upsert_element","arguments":{"kind":"rect","data":{"x":1}}}}`)
	if !strings.Contains(rrWB.Body.String(), `"error"`) || !strings.Contains(rrWB.Body.String(), "disabled") {
		t.Fatalf("HC-40: disabled whiteboard tool call succeeded: %s", rrWB.Body.String())
	}
	// Re-enable both -> kanban_create_task succeeds again.
	_ = doJSON(t, handler, http.MethodPatch, "/api/modules/"+modules.BuiltinKanbanID+"/state", adminToken, map[string]any{"enabled": true})
	_ = doJSON(t, handler, http.MethodPatch, "/api/modules/"+modules.BuiltinWhiteboardID+"/state", adminToken, map[string]any{"enabled": true})
	rrCallOK := postMCP(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"kanban_create_task","arguments":{"title":"works again"}}}`)
	if strings.Contains(rrCallOK.Body.String(), `"error"`) || strings.Contains(rrCallOK.Body.String(), `"isError":true`) {
		t.Fatalf("re-enabled kanban tool call failed: %s", rrCallOK.Body.String())
	}

	// 2. HC-41: Connect active MCP WS AND pre-issue a second MCP WS ticket, then disable builtin.mcp!
	ticketActive := issueMCPTicket()
	time.Sleep(1100 * time.Millisecond) // respect 1s per-device ticket interval
	ticketPreIssued := issueMCPTicket()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	mcpWS, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/ws?ticket="+ticketActive, nil)
	if err != nil {
		t.Fatalf("dial active MCP WS: %v", err)
	}
	defer func() { _ = mcpWS.Close(websocket.StatusNormalClosure, "done") }()

	// Disable builtin.mcp -> active WS must close AND pre-issued ticket must fail handshake!
	if rr := doJSON(t, handler, http.MethodPatch, "/api/modules/"+modules.BuiltinMCPID+"/state", adminToken, map[string]any{"enabled": false}); rr.Code != http.StatusOK {
		t.Fatalf("disable mcp: %d", rr.Code)
	}
	readCtx, readCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer readCancel()
	for {
		_, _, readErr := mcpWS.Read(readCtx)
		if readErr != nil {
			break // closed as expected!
		}
	}
	if readCtx.Err() != nil {
		t.Fatal("HC-41: active MCP WS stayed open after disabling builtin.mcp")
	}

	// Pre-issued ticket must NOT establish a new WS connection!
	preCtx, preCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer preCancel()
	_, respPre, errPre := websocket.Dial(preCtx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/ws?ticket="+ticketPreIssued, nil)
	if errPre == nil {
		t.Fatal("HC-41: pre-issued MCP WS ticket succeeded after disabling builtin.mcp")
	}
	if respPre != nil && respPre.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on pre-issued MCP WS ticket when disabled, got %d", respPre.StatusCode)
	}

	// Re-enable builtin.mcp -> issuing & dialing a fresh MCP WS ticket succeeds again!
	if rr := doJSON(t, handler, http.MethodPatch, "/api/modules/"+modules.BuiltinMCPID+"/state", adminToken, map[string]any{"enabled": true}); rr.Code != http.StatusOK {
		t.Fatalf("re-enable mcp: %d", rr.Code)
	}
	time.Sleep(1100 * time.Millisecond)
	freshTicket := issueMCPTicket()
	freshCtx, freshCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer freshCancel()
	freshWS, _, errFresh := websocket.Dial(freshCtx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/ws?ticket="+freshTicket, nil)
	if errFresh != nil {
		t.Fatalf("dial MCP WS after re-enable failed: %v", errFresh)
	}
	_ = freshWS.Close(websocket.StatusNormalClosure, "done")
}

func TestRoleDemotionDisconnectsWSAndEnforcesLiveACL(t *testing.T) {
	// HC-42: demoting an admin via MCP users_update_role revokes WS tickets, disconnects active WS,
	// and blocks subsequent private channel/voice operations after reconnect.
	srv, handler := newTestServer(t, 10)
	admin1Token := createTestSession(t, srv, "role-admin1", "admin")
	admin2Token := createTestSession(t, srv, "role-admin2", "admin")
	admin1, _ := srv.store.GetUserByUsername("role-admin1")
	admin2, _ := srv.store.GetUserByUsername("role-admin2")

	// Create private text channel & private voice channel restricted to admin1 only.
	rrPriv := doJSON(t, handler, http.MethodPost, "/api/channels", admin1Token, map[string]any{
		"name": "admin1-vault", "kind": "text", "allowed_users": []string{admin1.UserID},
	})
	var privCh struct {
		ChannelID string `json:"channel_id"`
	}
	_ = json.Unmarshal(rrPriv.Body.Bytes(), &privCh)

	rrVoice := doJSON(t, handler, http.MethodPost, "/api/channels", admin1Token, map[string]any{
		"name": "admin1-voice", "kind": "voice", "allowed_users": []string{admin1.UserID},
	})
	var privVoice struct {
		ChannelID string `json:"channel_id"`
	}
	_ = json.Unmarshal(rrVoice.Body.Bytes(), &privVoice)

	ts := httptest.NewServer(handler)
	defer ts.Close()

	// Admin2 connects via WS while still admin.
	wsAdmin2 := dialTestWS(t, ts.URL, admin2Token)
	_ = readWSEvent(t, wsAdmin2, "voice.snapshot", 3*time.Second)

	// Admin1 demotes Admin2 to member via MCP users_update_role.
	_, mcpKey, err := srv.mcp.CreateMCPKeyForUser(admin1.UserID, admin1.UserID, "adm", mcp.AllScopes(), "", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{
			"name":      "users_update_role",
			"arguments": map[string]any{"user_id": admin2.UserID, "role": "member"},
		},
	})
	req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+mcpKey)
	req.Header.Set("Content-Type", "application/json")
	rrDemote := httptest.NewRecorder()
	handler.ServeHTTP(rrDemote, req)
	if rrDemote.Code != http.StatusOK || strings.Contains(rrDemote.Body.String(), `"isError":true`) {
		t.Fatalf("demote failed: %d %s", rrDemote.Code, rrDemote.Body.String())
	}

	// Active WS of admin2 MUST be forcibly disconnected!
	readCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	for {
		_, _, err := wsAdmin2.Read(readCtx)
		if err != nil {
			break
		}
	}
	if readCtx.Err() != nil {
		t.Fatal("HC-42: demoted admin's active WS was not disconnected")
	}

	// Reconnect as demoted member: private text send AND restricted voice join MUST be rejected!
	time.Sleep(1100 * time.Millisecond)
	wsMember2 := dialTestWS(t, ts.URL, admin2Token)
	_ = readWSEvent(t, wsMember2, "voice.snapshot", 3*time.Second)

	sendWSEvent(t, wsMember2, "msg.send", map[string]any{
		"message_id": "m-denied-1",
		"channel_id": privCh.ChannelID,
		"key_epoch":  1,
		"ciphertext": "ct",
		"nonce":      "nn",
	})
	// Using ID-less send won't emit msg.rejected; verify voice.join fails AND message is NOT stored!
	sendWSEvent(t, wsMember2, "voice.join", map[string]any{"channel_id": privVoice.ChannelID})
	vErr := readWSEvent(t, wsMember2, "voice.error", 3*time.Second)
	if vErr["error"] != "channel access denied" {
		t.Fatalf("expected channel access denied for demoted member voice.join, got %+v", vErr)
	}
	if _, err := srv.store.GetMessageByID("m-denied-1"); err == nil {
		t.Fatal("HC-42: demoted member message was persisted into private channel!")
	}
}

func TestRESTMCPKeyExpiryAndE2EEValidation(t *testing.T) {
	// HC-46 + HC-47 via REST /api/admin/mcp-keys endpoints.
	srv, handler := newTestServer(t, 10)
	adminToken := createTestSession(t, srv, "rest-mcp-admin", "admin")

	// Negative or zero expires_in_hours rejected with 400.
	for _, bad := range []int{-1, 0, mcp.MaxMCPKeyExpiryHours + 1} {
		rr := doJSON(t, handler, http.MethodPost, "/api/admin/mcp-keys", adminToken, map[string]any{
			"name": "bad-rest-exp", "preset": "readonly", "expires_in_hours": bad,
		})
		if rr.Code != http.StatusBadRequest {
			t.Fatalf("REST expires_in_hours=%d returned %d, want 400", bad, rr.Code)
		}
	}

	// Key without e2ee_pubkey created cleanly, then granting room keys MUST return 400.
	rrCreate := doJSON(t, handler, http.MethodPost, "/api/admin/mcp-keys", adminToken, map[string]any{
		"name": "plain-rest-key", "preset": "readonly",
	})
	if rrCreate.Code != http.StatusCreated {
		t.Fatalf("create key: %d %s", rrCreate.Code, rrCreate.Body.String())
	}
	var created struct {
		Key struct {
			KeyID string `json:"key_id"`
		} `json:"key"`
	}
	_ = json.Unmarshal(rrCreate.Body.Bytes(), &created)

	rrGrant := doJSON(t, handler, http.MethodPost, "/api/admin/mcp-keys/"+created.Key.KeyID+"/room-keys", adminToken, map[string]any{
		"keys": []map[string]any{{"epoch": 1, "encrypted_room_key": `{"v":1}`}},
	})
	if rrGrant.Code != http.StatusBadRequest {
		t.Fatalf("REST grant room keys without e2ee_pubkey returned %d, want 400: %s", rrGrant.Code, rrGrant.Body.String())
	}
}

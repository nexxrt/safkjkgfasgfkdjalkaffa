package mcp

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"hypercord/server/internal/auth"
	"hypercord/server/internal/config"
	"hypercord/server/internal/store"
	"hypercord/server/internal/ws"
)

type testEnv struct {
	cfg   config.Config
	store *store.Store
	auth  *auth.Manager
	hub   *ws.Hub
	srv   *Server
	logs  *bytes.Buffer
}

func newTestEnv(t *testing.T, mutCfg func(*config.Config)) *testEnv {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	var logBuf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	cfg := config.Config{
		DataDir:           dir,
		MaxUsers:          10,
		MaxBots:           5,
		MCPEnabled:        true,
		StorageQuotaBytes: 100 * 1024 * 1024,
	}
	if mutCfg != nil {
		mutCfg(&cfg)
	}
	am := auth.NewManager()
	hub := ws.NewHub(st, log)
	originFn := func(r *http.Request, origin string) bool {
		return origin == "https://trusted.hypercord.test"
	}
	srv := NewServer(cfg, st, am, hub, log, originFn)
	return &testEnv{
		cfg:   cfg,
		store: st,
		auth:  am,
		hub:   hub,
		srv:   srv,
		logs:  &logBuf,
	}
}

func createUser(t *testing.T, st *store.Store, userID, username, role string) {
	t.Helper()
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	idPub := make([]byte, 32)
	_, _ = rand.Read(idPub)
	u := store.User{
		UserID: userID, Username: username, Role: role,
		KdfSalt:        base64.RawURLEncoding.EncodeToString([]byte("0123456789abcdef")),
		AuthPubkey:     pub,
		IdentityPubkey: idPub,
		EncKeyBundle:   "enc-bundle",
		BundleVersion:  2,
		CreatedAt:      time.Now().Unix(),
	}
	d := store.Device{
		DeviceID: "dev-" + userID, UserID: userID, DeviceName: "pc",
		CreatedAt: time.Now().Unix(), LastSeenAt: time.Now().Unix(),
	}
	if err := st.CreateUserAndDevice(u, d, nil); err != nil {
		t.Fatalf("CreateUserAndDevice(%s): %v", username, err)
	}
}

func callHTTP(t *testing.T, h http.Handler, method, target, key string, body []byte, origin string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, bytes.NewReader(body))
	req.RemoteAddr = "198.51.100.10:12345"
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func rpcBody(t *testing.T, id any, method string, params any) []byte {
	t.Helper()
	m := map[string]any{"jsonrpc": "2.0", "method": method}
	if id != nil {
		m["id"] = id
	}
	if params != nil {
		m["params"] = params
	}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func toolCallBody(t *testing.T, id any, tool string, args map[string]any) []byte {
	t.Helper()
	return rpcBody(t, id, "tools/call", map[string]any{"name": tool, "arguments": args})
}

func decodeToolResult(t *testing.T, rec *httptest.ResponseRecorder) (map[string]any, bool, *RPCError) {
	t.Helper()
	var resp struct {
		Error  *RPCError `json:"error"`
		Result struct {
			IsError bool `json:"isError"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode RPC response (%s): %v", rec.Body.String(), err)
	}
	if resp.Error != nil {
		return nil, false, resp.Error
	}
	if len(resp.Result.Content) == 0 {
		return nil, resp.Result.IsError, nil
	}
	if resp.Result.IsError {
		return map[string]any{"error_text": resp.Result.Content[0].Text}, true, nil
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(resp.Result.Content[0].Text), &out); err != nil {
		t.Fatalf("decode tool content JSON (%s): %v", resp.Result.Content[0].Text, err)
	}
	return out, false, nil
}

func TestMCPAuthSecurityAndHTTPGuards(t *testing.T) {
	env := newTestEnv(t, func(c *config.Config) {
		// Too short bootstrap key (<32 chars) must be ignored fail-closed.
		c.MCPBootstrapKey = "too-short-bootstrap"
	})
	createUser(t, env.store, "admin-1", "alice", "admin")
	_, rawAdminKey, err := env.srv.CreateMCPKeyForUser("admin-1", "admin-1", "admin-key", nil, "admin", nil, 0)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Missing key -> 401
	if rec := callHTTP(t, env.srv, http.MethodPost, "/mcp", "", rpcBody(t, 1, "ping", nil), ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("missing key status = %d, want 401", rec.Code)
	}

	// 2. Weak bootstrap key rejected
	if rec := callHTTP(t, env.srv, http.MethodPost, "/mcp", "too-short-bootstrap", rpcBody(t, 1, "ping", nil), ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("short bootstrap key status = %d, want 401", rec.Code)
	}

	// 3. Query parameter credentials must always be rejected
	if rec := callHTTP(t, env.srv, http.MethodPost, "/mcp?api_key="+rawAdminKey, "", rpcBody(t, 1, "ping", nil), ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("query-string key status = %d, want 401", rec.Code)
	}

	// 4. Method not allowed on GET/DELETE
	recGet := callHTTP(t, env.srv, http.MethodGet, "/mcp", rawAdminKey, nil, "")
	if recGet.Code != http.StatusMethodNotAllowed || recGet.Header().Get("Allow") != "POST" {
		t.Fatalf("GET /mcp status=%d Allow=%q, want 405/POST", recGet.Code, recGet.Header().Get("Allow"))
	}

	// 5. Cross-origin DNS rebinding blocked
	if rec := callHTTP(t, env.srv, http.MethodPost, "/mcp", rawAdminKey, rpcBody(t, 1, "ping", nil), "https://evil.example"); rec.Code != http.StatusForbidden {
		t.Fatalf("untrusted origin status = %d, want 403", rec.Code)
	}
	if rec := callHTTP(t, env.srv, http.MethodPost, "/mcp", rawAdminKey, rpcBody(t, 1, "ping", nil), "https://trusted.hypercord.test"); rec.Code != http.StatusOK {
		t.Fatalf("trusted origin status = %d, want 200", rec.Code)
	}

	// 6. X-MCP-API-Key header accepted, no-store headers set
	req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(rpcBody(t, 2, "initialize", nil)))
	req.RemoteAddr = "198.51.100.11:12345"
	req.Header.Set("X-MCP-API-Key", rawAdminKey)
	recHdr := httptest.NewRecorder()
	env.srv.ServeHTTP(recHdr, req)
	if recHdr.Code != http.StatusOK || recHdr.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("X-MCP-API-Key status=%d cache-control=%q", recHdr.Code, recHdr.Header().Get("Cache-Control"))
	}

	// 7. Invalid JSON returns -32700, trailing JSON returns -32700
	recParse := callHTTP(t, env.srv, http.MethodPost, "/mcp", rawAdminKey, []byte("{bad"), "")
	_, _, rpcErr := decodeToolResult(t, recParse)
	if rpcErr == nil || rpcErr.Code != codeParseError {
		t.Fatalf("malformed JSON error = %+v, want -32700", rpcErr)
	}
	recTrail := callHTTP(t, env.srv, http.MethodPost, "/mcp", rawAdminKey, append(rpcBody(t, 3, "ping", nil), []byte(`{"extra":1}`)...), "")
	_, _, rpcErr = decodeToolResult(t, recTrail)
	if rpcErr == nil || rpcErr.Code != codeParseError {
		t.Fatalf("trailing JSON error = %+v, want -32700", rpcErr)
	}

	// 8. Oversized request body (>256 KiB) rejected with 413
	big := bytes.Repeat([]byte("a"), int(MaxRequestBytes)+10)
	if rec := callHTTP(t, env.srv, http.MethodPost, "/mcp", rawAdminKey, big, ""); rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized body status = %d, want 413", rec.Code)
	}

	// 9. Notification returns 202 Accepted
	if rec := callHTTP(t, env.srv, http.MethodPost, "/mcp", rawAdminKey, rpcBody(t, nil, "notifications/initialized", nil), ""); rec.Code != http.StatusAccepted {
		t.Fatalf("notification status = %d, want 202", rec.Code)
	}

	// 10. Expired key rejected
	exp := time.Now().Unix() - 10
	rawExp, prefExp, hashExp, _ := auth.NewMCPAPIKey()
	_ = env.store.CreateMCPAPIKey(store.MCPAPIKey{
		KeyID: "expired-k", Name: "exp", KeyPrefix: prefExp, KeyHash: hashExp,
		OwnerUserID: "admin-1", Scopes: []string{ScopePlatformRead}, CreatedBy: "admin-1", CreatedAt: exp - 100, ExpiresAt: &exp,
	})
	if rec := callHTTP(t, env.srv, http.MethodPost, "/mcp", rawExp, rpcBody(t, 4, "ping", nil), ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expired key status = %d, want 401", rec.Code)
	}

	// 11. Brute-force auth failures trigger 429 (use dedicated IP so earlier test failures don't pre-fill bucket)
	for i := 0; i < 12; i++ {
		reqBF := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(rpcBody(t, 5, "ping", nil)))
		reqBF.RemoteAddr = "203.0.113.55:12345"
		reqBF.Header.Set("Content-Type", "application/json")
		reqBF.Header.Set("Authorization", "Bearer wrong-key")
		rec := httptest.NewRecorder()
		env.srv.ServeHTTP(rec, reqBF)
		if i < 10 && rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d status = %d, want 401", i+1, rec.Code)
		}
		if i >= 10 && rec.Code != http.StatusTooManyRequests {
			t.Fatalf("attempt %d status = %d, want 429", i+1, rec.Code)
		}
	}

	// 12. MCP_ENABLED=false disables /mcp cleanly (404)
	validBootstrap := "hc_test_bootstrap_9f8e7d6c5b4a3210_ZyXwVu"
	disabledEnv := newTestEnv(t, func(c *config.Config) {
		c.MCPEnabled = false
		c.MCPBootstrapKey = validBootstrap
	})
	if rec := callHTTP(t, disabledEnv.srv, http.MethodPost, "/mcp", validBootstrap, rpcBody(t, 1, "ping", nil), ""); rec.Code != http.StatusNotFound {
		t.Fatalf("disabled MCP status = %d, want 404", rec.Code)
	}

	// 13. Raw key must never appear in audit/auth logs
	if strings.Contains(env.logs.String(), rawAdminKey) {
		t.Fatal("raw MCP API key leaked into logs!")
	}
}

func TestMCPRBACScopesAndChannelIsolation(t *testing.T) {
	env := newTestEnv(t, nil)
	createUser(t, env.store, "admin-1", "alice", "admin")
	createUser(t, env.store, "member-1", "bob", "member")
	createUser(t, env.store, "outsider-1", "charlie", "member")

	_, adminKey, err := env.srv.CreateMCPKeyForUser("admin-1", "admin-1", "adm", nil, "admin", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	// Non-admin member cannot be granted privileged scopes.
	if _, _, err := env.srv.CreateMCPKeyForUser("admin-1", "member-1", "bad-esc", []string{ScopeUsersWrite}, "", nil, 0); err == nil {
		t.Fatal("expected member key with users:write to be rejected")
	}
	if _, _, err := env.srv.CreateMCPKeyForUser("admin-1", "member-1", "bad-keys", []string{ScopeKeysAdmin}, "", nil, 0); err == nil {
		t.Fatal("expected member key with keys:admin to be rejected")
	}

	_, roKey, err := env.srv.CreateMCPKeyForUser("admin-1", "member-1", "ro", nil, "readonly", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, bobChatKey, err := env.srv.CreateMCPKeyForUser("admin-1", "member-1", "bob-chat", []string{ScopeChatRead, ScopeChatWrite, ScopeFXTrigger, ScopeChannelsRead}, "", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, charlieKey, err := env.srv.CreateMCPKeyForUser("admin-1", "outsider-1", "charlie", []string{ScopeChatRead, ScopeChatWrite, ScopeFXTrigger, ScopeChannelsRead}, "", nil, 0)
	if err != nil {
		t.Fatal(err)
	}

	// Readonly key cannot see or call write tools.
	recList := callHTTP(t, env.srv, http.MethodPost, "/mcp", roKey, rpcBody(t, 1, "tools/list", nil), "")
	if strings.Contains(recList.Body.String(), "kanban_create_task") || strings.Contains(recList.Body.String(), "users_disable") {
		t.Fatalf("readonly tools/list exposed write tools: %s", recList.Body.String())
	}
	recDeny := callHTTP(t, env.srv, http.MethodPost, "/mcp", roKey, toolCallBody(t, 2, "kanban_create_task", map[string]any{"title": "hack"}), "")
	_, _, rpcErr := decodeToolResult(t, recDeny)
	if rpcErr == nil || rpcErr.Code != codeForbidden {
		t.Fatalf("readonly write attempt = %+v, want -32003", rpcErr)
	}

	// Admin creates private channel restricted to bob only.
	recCh := callHTTP(t, env.srv, http.MethodPost, "/mcp", adminKey, toolCallBody(t, 3, "channels_create", map[string]any{
		"name": "vip", "allowed_users": []string{"member-1"},
	}), "")
	chOut, isErr, rpcErr := decodeToolResult(t, recCh)
	if isErr || rpcErr != nil {
		t.Fatalf("channels_create failed: isErr=%v rpcErr=%+v out=%v", isErr, rpcErr, chOut)
	}
	privChID := chOut["channel"].(map[string]any)["channel_id"].(string)

	// Bob sends a message into private channel.
	recSend := callHTTP(t, env.srv, http.MethodPost, "/mcp", bobChatKey, toolCallBody(t, 4, "chat_send_message", map[string]any{
		"message_id": "m-priv-1",
		"channel_id": privChID,
		"key_epoch":  1,
		"ciphertext": "c2VjcmV0",
		"nonce":      "bm9uY2U",
	}), "")
	sendOut, isErr, rpcErr := decodeToolResult(t, recSend)
	if isErr || rpcErr != nil || sendOut["inserted"] != true {
		t.Fatalf("bob private send failed: isErr=%v rpcErr=%+v out=%v", isErr, rpcErr, sendOut)
	}

	// Charlie (outsider) cannot list channels with vip, read, send, react, pin, delete, or trigger fx in vip.
	recChList := callHTTP(t, env.srv, http.MethodPost, "/mcp", charlieKey, toolCallBody(t, 5, "channels_list", nil), "")
	if strings.Contains(recChList.Body.String(), privChID) {
		t.Fatalf("private channel leaked in charlie channels_list: %s", recChList.Body.String())
	}
	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"chat_list_messages", map[string]any{"channel_id": privChID}},
		{"chat_send_message", map[string]any{"channel_id": privChID, "ciphertext": "eA", "nonce": "bg"}},
		{"chat_pin_message", map[string]any{"message_id": "m-priv-1", "pinned": true}},
		{"chat_toggle_reaction", map[string]any{"message_id": "m-priv-1", "emoji": "👍"}},
		{"chat_delete_message", map[string]any{"message_id": "m-priv-1"}},
		{"chat_trigger_fx", map[string]any{"channel_id": privChID, "effect": "pee"}},
	} {
		rec := callHTTP(t, env.srv, http.MethodPost, "/mcp", charlieKey, toolCallBody(t, 6, tc.tool, tc.args), "")
		out, isErr, rpcErr := decodeToolResult(t, rec)
		if !isErr || rpcErr != nil {
			t.Fatalf("charlie %s unexpectedly succeeded: isErr=%v rpcErr=%+v out=%v", tc.tool, isErr, rpcErr, out)
		}
	}
}

func TestMCPKanbanConcurrencyAndRegression(t *testing.T) {
	env := newTestEnv(t, nil)
	createUser(t, env.store, "admin-1", "alice", "admin")
	_, kanbanKey, err := env.srv.CreateMCPKeyForUser("admin-1", "admin-1", "kbn", nil, "kanban", nil, 0)
	if err != nil {
		t.Fatal(err)
	}

	// Regression: missing task_id on update/move/delete returns error, not silent success.
	for _, tool := range []string{"kanban_get_task", "kanban_delete_task"} {
		rec := callHTTP(t, env.srv, http.MethodPost, "/mcp", kanbanKey, toolCallBody(t, 1, tool, map[string]any{"task_id": "does-not-exist"}), "")
		if _, isErr, _ := decodeToolResult(t, rec); !isErr {
			t.Fatalf("%s on missing task should return tool error", tool)
		}
	}

	// Create task with description & assignee, then partial move preserves description & assignee.
	recCreate := callHTTP(t, env.srv, http.MethodPost, "/mcp", kanbanKey, toolCallBody(t, 2, "kanban_create_task", map[string]any{
		"title":       "Build MCP",
		"description": "Important details",
		"priority":    "high",
		"assignee_id": "admin-1",
	}), "")
	createOut, isErr, _ := decodeToolResult(t, recCreate)
	if isErr {
		t.Fatalf("kanban_create_task error: %v", createOut)
	}
	taskID := createOut["task"].(map[string]any)["task_id"].(string)

	recMove := callHTTP(t, env.srv, http.MethodPost, "/mcp", kanbanKey, toolCallBody(t, 3, "kanban_move_task", map[string]any{
		"task_id":   taskID,
		"column_id": "review",
	}), "")
	moveOut, isErr, _ := decodeToolResult(t, recMove)
	if isErr {
		t.Fatalf("kanban_move_task error: %v", moveOut)
	}
	moved := moveOut["task"].(map[string]any)
	if moved["column_id"] != "review" || moved["description"] != "Important details" || moved["assignee_id"] != "admin-1" || moved["priority"] != "high" {
		t.Fatalf("kanban_move_task clobbered existing fields: %+v", moved)
	}

	// Invalid assignee rejected.
	recBadAssign := callHTTP(t, env.srv, http.MethodPost, "/mcp", kanbanKey, toolCallBody(t, 4, "kanban_assign_task", map[string]any{
		"task_id":     taskID,
		"assignee_id": "nonexistent-user",
	}), "")
	if _, isErr, _ := decodeToolResult(t, recBadAssign); !isErr {
		t.Fatal("expected invalid assignee_id to fail")
	}

	// Concurrent creates must all succeed cleanly without DB lock errors.
	var wg sync.WaitGroup
	errs := make(chan string, 10)
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(toolCallBody(t, idx, "kanban_create_task", map[string]any{
				"title": "Concurrent task",
			})))
			req.RemoteAddr = "198.51.100.77:1234"
			req.Header.Set("Authorization", "Bearer "+kanbanKey)
			rec := httptest.NewRecorder()
			env.srv.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				errs <- rec.Body.String()
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Fatalf("concurrent kanban create failed: %s", e)
	}
}

func TestMCPNoSecretLeakageAndBotsLifecycle(t *testing.T) {
	bootstrap := "hc_test_bootstrap_9f8e7d6c5b4a3210_ZyXwVuTs"
	env := newTestEnv(t, func(c *config.Config) {
		c.MCPBootstrapKey = bootstrap
	})
	createUser(t, env.store, "admin-1", "alice", "admin")

	// Bootstrap key works when >= 32 chars and creates a bot.
	recBot := callHTTP(t, env.srv, http.MethodPost, "/mcp", bootstrap, toolCallBody(t, 1, "bots_create", map[string]any{
		"username":         "opsbot",
		"display_name":     "Ops Bot",
		"allowed_channels": []string{"general"},
	}), "")
	botOut, isErr, rpcErr := decodeToolResult(t, recBot)
	if isErr || rpcErr != nil {
		t.Fatalf("bots_create failed: isErr=%v rpcErr=%+v out=%v", isErr, rpcErr, botOut)
	}
	botID := botOut["bot"].(map[string]any)["bot_id"].(string)
	botKey := botOut["api_key"].(string)

	// Bot can trigger FX and send message in "general".
	recFX := callHTTP(t, env.srv, http.MethodPost, "/mcp", botKey, toolCallBody(t, 2, "chat_trigger_fx", map[string]any{
		"effect": "goyda", "channel_id": "general",
	}), "")
	if _, isErr, _ := decodeToolResult(t, recFX); isErr {
		t.Fatal("expected bot to trigger fx in allowed channel")
	}

	// Admin disables bot -> bot's key is immediately rejected (401).
	recDis := callHTTP(t, env.srv, http.MethodPost, "/mcp", bootstrap, toolCallBody(t, 3, "bots_update", map[string]any{
		"bot_id": botID, "enabled": false,
	}), "")
	if _, isErr, _ := decodeToolResult(t, recDis); isErr {
		t.Fatal("bots_update disable failed")
	}
	if rec := callHTTP(t, env.srv, http.MethodPost, "/mcp", botKey, rpcBody(t, 4, "ping", nil), ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("disabled bot key status = %d, want 401", rec.Code)
	}

	// Listing users and keys must never expose totp_secret or key_hash.
	recUsers := callHTTP(t, env.srv, http.MethodPost, "/mcp", bootstrap, toolCallBody(t, 5, "users_list", map[string]any{"include_disabled": true}), "")
	if strings.Contains(recUsers.Body.String(), "totp_secret") || strings.Contains(recUsers.Body.String(), "sync_key") {
		t.Fatalf("users_list leaked sensitive field: %s", recUsers.Body.String())
	}
	recKeys := callHTTP(t, env.srv, http.MethodPost, "/mcp", bootstrap, toolCallBody(t, 6, "mcp_keys_list", nil), "")
	if strings.Contains(recKeys.Body.String(), "key_hash") || strings.Contains(recKeys.Body.String(), botKey) {
		t.Fatalf("mcp_keys_list leaked hash or raw secret: %s", recKeys.Body.String())
	}
}

func TestMCPExtendedToolsCoverage(t *testing.T) {
	env := newTestEnv(t, nil)
	createUser(t, env.store, "admin-1", "alice", "admin")
	createUser(t, env.store, "member-1", "bob", "member")
	_, adminKey, err := env.srv.CreateMCPKeyForUser("admin-1", "admin-1", "adm", nil, "admin", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, bobKey, err := env.srv.CreateMCPKeyForUser("admin-1", "member-1", "bob-op", []string{
		ScopeKanbanRead, ScopeKanbanWrite, ScopeUsersRead,
		ScopeChatRead, ScopeChatWrite, ScopeFilesRead, ScopeFilesWrite,
		ScopeSoundpadRead, ScopeSoundpadWrite, ScopeWhiteboardRead, ScopeWhiteboardWrite,
	}, "", nil, 0)
	if err != nil {
		t.Fatal(err)
	}

	// Users get, profile, devices list/revoke
	for _, tc := range []struct {
		key  string
		tool string
		args map[string]any
	}{
		{adminKey, "users_get", map[string]any{"username": "bob"}},
		{adminKey, "users_update_profile", map[string]any{"user_id": "member-1", "display_name": "Bob Pro", "bio": "tester", "avatar_color": "#22c55e"}},
		{bobKey, "devices_list", map[string]any{}},
	} {
		rec := callHTTP(t, env.srv, http.MethodPost, "/mcp", tc.key, toolCallBody(t, 1, tc.tool, tc.args), "")
		if out, isErr, rpcErr := decodeToolResult(t, rec); isErr || rpcErr != nil {
			t.Fatalf("%s failed: isErr=%v rpcErr=%+v out=%v", tc.tool, isErr, rpcErr, out)
		}
	}

	// Member cannot list another user's devices.
	recDevDeny := callHTTP(t, env.srv, http.MethodPost, "/mcp", bobKey, toolCallBody(t, 2, "devices_list", map[string]any{"user_id": "admin-1"}), "")
	if _, isErr, _ := decodeToolResult(t, recDevDeny); !isErr {
		t.Fatal("member devices_list on admin-1 should fail")
	}

	// Channels update/delete (general delete must fail)
	recGenDel := callHTTP(t, env.srv, http.MethodPost, "/mcp", adminKey, toolCallBody(t, 3, "channels_delete", map[string]any{"channel_id": "general"}), "")
	if _, isErr, _ := decodeToolResult(t, recGenDel); !isErr {
		t.Fatal("deleting general channel should fail")
	}
	recCh := callHTTP(t, env.srv, http.MethodPost, "/mcp", adminKey, toolCallBody(t, 4, "channels_create", map[string]any{"name": "temp-ch"}), "")
	chOut, _, _ := decodeToolResult(t, recCh)
	cid := chOut["channel"].(map[string]any)["channel_id"].(string)
	recChUpd := callHTTP(t, env.srv, http.MethodPost, "/mcp", adminKey, toolCallBody(t, 5, "channels_update", map[string]any{"channel_id": cid, "name": "temp-renamed"}), "")
	if _, isErr, _ := decodeToolResult(t, recChUpd); isErr {
		t.Fatal("channels_update rename failed")
	}
	recChDel := callHTTP(t, env.srv, http.MethodPost, "/mcp", adminKey, toolCallBody(t, 6, "channels_delete", map[string]any{"channel_id": cid}), "")
	if _, isErr, _ := decodeToolResult(t, recChDel); isErr {
		t.Fatal("channels_delete failed")
	}

	// Kanban update_task + edit/delete chat messages
	recK := callHTTP(t, env.srv, http.MethodPost, "/mcp", bobKey, toolCallBody(t, 7, "kanban_create_task", map[string]any{"title": "T1"}), "")
	kOut, _, _ := decodeToolResult(t, recK)
	tid := kOut["task"].(map[string]any)["task_id"].(string)
	recKU := callHTTP(t, env.srv, http.MethodPost, "/mcp", bobKey, toolCallBody(t, 8, "kanban_update_task", map[string]any{
		"task_id": tid, "title": "T1-updated", "description": "D", "priority": "low", "position": 5,
	}), "")
	if _, isErr, _ := decodeToolResult(t, recKU); isErr {
		t.Fatal("kanban_update_task failed")
	}

	recSend := callHTTP(t, env.srv, http.MethodPost, "/mcp", bobKey, toolCallBody(t, 9, "chat_send_message", map[string]any{
		"message_id": "m-ext-1", "channel_id": "general", "key_epoch": 1, "ciphertext": "Y2lwaGVy", "nonce": "bm9uY2U",
	}), "")
	if _, isErr, _ := decodeToolResult(t, recSend); isErr {
		t.Fatal("chat_send_message failed")
	}
	recEdit := callHTTP(t, env.srv, http.MethodPost, "/mcp", bobKey, toolCallBody(t, 10, "chat_edit_message", map[string]any{
		"message_id": "m-ext-1", "ciphertext": "bmV3", "nonce": "bm9uY2Uy",
	}), "")
	if _, isErr, _ := decodeToolResult(t, recEdit); isErr {
		t.Fatal("chat_edit_message failed")
	}
	recList := callHTTP(t, env.srv, http.MethodPost, "/mcp", bobKey, toolCallBody(t, 11, "chat_list_messages", map[string]any{
		"channel_id": "general", "after_seq": 0, "limit": 10,
	}), "")
	if _, isErr, _ := decodeToolResult(t, recList); isErr {
		t.Fatal("chat_list_messages after_seq failed")
	}
	recDelMsg := callHTTP(t, env.srv, http.MethodPost, "/mcp", bobKey, toolCallBody(t, 12, "chat_delete_message", map[string]any{"message_id": "m-ext-1"}), "")
	if _, isErr, _ := decodeToolResult(t, recDelMsg); isErr {
		t.Fatal("chat_delete_message failed")
	}

	// Whiteboard boards/upsert/delete + files_delete + soundpad_delete ownership checks
	_ = callHTTP(t, env.srv, http.MethodPost, "/mcp", bobKey, toolCallBody(t, 13, "whiteboard_upsert_element", map[string]any{
		"id": "wb-ext-1", "board_id": "b2", "kind": "text", "data": map[string]any{"text": "hi"},
	}), "")
	_ = callHTTP(t, env.srv, http.MethodPost, "/mcp", bobKey, toolCallBody(t, 14, "whiteboard_list_boards", nil), "")
	_ = callHTTP(t, env.srv, http.MethodPost, "/mcp", bobKey, toolCallBody(t, 15, "whiteboard_delete_element", map[string]any{"id": "wb-ext-1", "board_id": "b2"}), "")

	blobID := "11111111-1111-4111-8111-111111111111"
	_ = env.store.CreateBlob(store.Blob{BlobID: blobID, UploaderUserID: "admin-1", Size: 10, Status: "complete", ChunkCount: 1, CreatedAt: 1})
	// Bob cannot delete Alice's file, but Alice (admin) can.
	recBobFileDel := callHTTP(t, env.srv, http.MethodPost, "/mcp", bobKey, toolCallBody(t, 16, "files_delete", map[string]any{"blob_id": blobID}), "")
	if _, isErr, _ := decodeToolResult(t, recBobFileDel); !isErr {
		t.Fatal("member deleting another user's blob should fail")
	}
	recAdmFileDel := callHTTP(t, env.srv, http.MethodPost, "/mcp", adminKey, toolCallBody(t, 17, "files_delete", map[string]any{"blob_id": blobID}), "")
	if _, isErr, _ := decodeToolResult(t, recAdmFileDel); isErr {
		t.Fatal("admin deleting blob failed")
	}

	soundID := "22222222-2222-4222-8222-222222222222"
	_ = env.store.InsertSoundpad(store.SoundpadItem{SoundID: soundID, Name: "beep", Mime: "audio/mpeg", Size: 10, CreatedBy: "admin-1", CreatedAt: 1})
	recBobSndDel := callHTTP(t, env.srv, http.MethodPost, "/mcp", bobKey, toolCallBody(t, 18, "soundpad_delete", map[string]any{"sound_id": soundID}), "")
	if _, isErr, _ := decodeToolResult(t, recBobSndDel); !isErr {
		t.Fatal("member deleting another user's sound should fail")
	}
	recAdmSndDel := callHTTP(t, env.srv, http.MethodPost, "/mcp", adminKey, toolCallBody(t, 19, "soundpad_delete", map[string]any{"sound_id": soundID}), "")
	if _, isErr, _ := decodeToolResult(t, recAdmSndDel); isErr {
		t.Fatal("admin deleting sound failed")
	}

	// Verify room_keys_list strict per-user isolation and kanban_list_events audit log.
	_ = env.store.SaveRoomKeys([]store.RoomKey{
		{Epoch: 1, UserID: "admin-1", EncryptedRoomKey: `{"c":"admin-secret"}`, GrantedBy: "admin-1", CreatedAt: 10},
		{Epoch: 1, UserID: "member-1", EncryptedRoomKey: `{"c":"bob-secret"}`, GrantedBy: "admin-1", CreatedAt: 10},
	})
	recBobRK := callHTTP(t, env.srv, http.MethodPost, "/mcp", bobKey, toolCallBody(t, 20, "room_keys_list", nil), "")
	rkOut, isErr, rpcErr := decodeToolResult(t, recBobRK)
	if isErr || rpcErr != nil {
		t.Fatalf("bob room_keys_list failed: isErr=%v rpcErr=%+v out=%v", isErr, rpcErr, rkOut)
	}
	if strings.Contains(recBobRK.Body.String(), "admin-secret") || !strings.Contains(recBobRK.Body.String(), "bob-secret") {
		t.Fatalf("room_keys_list violated user isolation: %s", recBobRK.Body.String())
	}

	recCreateTask := callHTTP(t, env.srv, http.MethodPost, "/mcp", adminKey, toolCallBody(t, 21, "kanban_create_task", map[string]any{
		"title": "Audit task",
	}), "")
	taskRes, isErr, rpcErr := decodeToolResult(t, recCreateTask)
	if isErr || rpcErr != nil {
		t.Fatalf("kanban_create_task failed: %v %+v", isErr, rpcErr)
	}
	createdID := taskRes["task"].(map[string]any)["task_id"].(string)
	_ = callHTTP(t, env.srv, http.MethodPost, "/mcp", bobKey, toolCallBody(t, 22, "kanban_move_task", map[string]any{
		"task_id": createdID, "column_id": "review",
	}), "")
	recEvents := callHTTP(t, env.srv, http.MethodPost, "/mcp", bobKey, toolCallBody(t, 23, "kanban_list_events", map[string]any{
		"after_id": 0,
	}), "")
	evOut, isErr, rpcErr := decodeToolResult(t, recEvents)
	if isErr || rpcErr != nil {
		t.Fatalf("kanban_list_events failed: %v %+v", isErr, rpcErr)
	}
	evs := evOut["events"].([]any)
	if len(evs) < 2 {
		t.Fatalf("expected >= 2 kanban events, got %d", len(evs))
	}
	lastEv := evs[len(evs)-1].(map[string]any)
	if lastEv["action"] != "move" || lastEv["actor_user_id"] != "member-1" {
		t.Fatalf("unexpected last kanban event: %+v", lastEv)
	}
}

func FuzzParseRPCRequest(f *testing.F) {
	f.Add([]byte(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	f.Add([]byte(`{"jsonrpc":"2.0","id":"abc","method":"tools/call","params":{"name":"kanban_list_tasks","arguments":{}}}`))
	f.Add([]byte(`{"jsonrpc":"2.0"}{"extra":true}`))
	f.Add([]byte(`not-json`))
	f.Add([]byte(``))

	f.Fuzz(func(t *testing.T, data []byte) {
		req, rpcErr := ParseRPCRequest(data)
		if rpcErr != nil {
			return
		}
		dir := t.TempDir()
		st, err := store.Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		srv := NewServer(config.Config{MaxUsers: 2, MaxBots: 2, MCPEnabled: true}, st, auth.NewManager(), ws.NewHub(st, slog.New(slog.NewTextHandler(io.Discard, nil))), slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
		actor := &Actor{KeyID: "fuzz", KeyPrefix: "fuzz", UserID: "u1", DeviceID: "d1", Role: "admin", Scopes: newScopeMap(AllScopes())}
		_ = srv.HandleRPC(t.Context(), actor, req, "127.0.0.1")
	})
}

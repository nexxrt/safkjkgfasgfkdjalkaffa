package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"hypercord/server/internal/mcp"
	"hypercord/server/internal/modules"
)

func doPR4JSON(t *testing.T, h http.Handler, method, path, bearer string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatalf("marshal body: %v", err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.RemoteAddr = "127.0.0.1:43210"
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestPR4_KanbanSharedOwnerAcrossRESTAndMCP(t *testing.T) {
	srv, h := newTestServer(t, 10)
	srv.cfg.MCPEnabled = true
	srv.mcp = mcp.NewServer(srv.cfg, srv.store, srv.auth, srv.hub, srv.log, srv.originAllowed)
	srv.mcp.SetKanbanService(srv.kanban)
	srv.mcp.SetModuleEnabledChecker(srv.modules.IsEnabled)
	h = srv.Routes()

	adminTok := createTestSession(t, srv, "pr4-alice", "admin")
	recKey := doPR4JSON(t, h, http.MethodPost, "/api/admin/mcp-keys", adminTok, map[string]any{
		"name":   "pr4-kanban-key",
		"scopes": []string{mcp.ScopeKanbanRead, mcp.ScopeKanbanWrite},
	})
	if recKey.Code != http.StatusCreated {
		t.Fatalf("create mcp key = %d %s", recKey.Code, recKey.Body.String())
	}
	var keyResp struct {
		APIKey string `json:"api_key"`
	}
	if err := json.Unmarshal(recKey.Body.Bytes(), &keyResp); err != nil || keyResp.APIKey == "" {
		t.Fatalf("decode mcp key response: %s", recKey.Body.String())
	}
	mcpKey := keyResp.APIKey

	// 1. Create a task via REST
	recCreate := doPR4JSON(t, h, http.MethodPost, "/api/kanban", adminTok, map[string]any{
		"title":       "REST created task",
		"description": "Visible to MCP",
		"priority":    "high",
	})
	if recCreate.Code != http.StatusCreated {
		t.Fatalf("POST /api/kanban = %d: %s", recCreate.Code, recCreate.Body.String())
	}
	var created struct {
		TaskID string `json:"task_id"`
	}
	if err := json.Unmarshal(recCreate.Body.Bytes(), &created); err != nil || created.TaskID == "" {
		t.Fatalf("invalid create response: %s", recCreate.Body.String())
	}

	// 2. Move the SAME task via MCP kanban_move_task
	recMove := doPR4JSON(t, h, http.MethodPost, "/mcp", mcpKey, map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "kanban_move_task",
			"arguments": map[string]any{
				"task_id":   created.TaskID,
				"column_id": "review",
			},
		},
	})
	if recMove.Code != http.StatusOK || strings.Contains(recMove.Body.String(), `"isError":true`) {
		t.Fatalf("MCP kanban_move_task failed: %d %s", recMove.Code, recMove.Body.String())
	}

	// 3. Verify updated column via REST AND via module action tasks.list
	recGet := doPR4JSON(t, h, http.MethodGet, "/api/kanban/"+created.TaskID, adminTok, nil)
	if recGet.Code != http.StatusOK || !strings.Contains(recGet.Body.String(), `"column_id":"review"`) {
		t.Fatalf("REST GET after MCP move = %d %s", recGet.Code, recGet.Body.String())
	}
	recAct := doPR4JSON(t, h, http.MethodPost, "/api/modules/builtin.kanban/actions/tasks.list", adminTok, map[string]any{})
	if recAct.Code != http.StatusOK || !strings.Contains(recAct.Body.String(), created.TaskID) {
		t.Fatalf("module tasks.list action failed: %d %s", recAct.Code, recAct.Body.String())
	}

	// 4. Disable builtin.kanban -> BOTH REST and MCP fail closed!
	recDisable := doPR4JSON(t, h, http.MethodPatch, "/api/modules/builtin.kanban/state", adminTok, map[string]any{"enabled": false})
	if recDisable.Code != http.StatusOK {
		t.Fatalf("disable kanban = %d %s", recDisable.Code, recDisable.Body.String())
	}

	recRestDisabled := doPR4JSON(t, h, http.MethodGet, "/api/kanban", adminTok, nil)
	if recRestDisabled.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 for disabled REST /api/kanban, got %d", recRestDisabled.Code)
	}
	recMCPDisabled := doPR4JSON(t, h, http.MethodPost, "/mcp", mcpKey, map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "kanban_list_tasks",
			"arguments": map[string]any{},
		},
	})
	if !strings.Contains(recMCPDisabled.Body.String(), "-32004") {
		t.Fatalf("expected MCP codeModuleDisabled (-32004), got %s", recMCPDisabled.Body.String())
	}

	// 5. Re-enable builtin.kanban -> persisted task is still intact in review!
	recEnable := doPR4JSON(t, h, http.MethodPatch, "/api/modules/builtin.kanban/state", adminTok, map[string]any{"enabled": true})
	if recEnable.Code != http.StatusOK {
		t.Fatalf("re-enable kanban = %d %s", recEnable.Code, recEnable.Body.String())
	}
	recAfter := doPR4JSON(t, h, http.MethodGet, "/api/kanban/"+created.TaskID, adminTok, nil)
	if recAfter.Code != http.StatusOK || !strings.Contains(recAfter.Body.String(), `"column_id":"review"`) {
		t.Fatalf("persisted task lost after re-enable: %d %s", recAfter.Code, recAfter.Body.String())
	}
}

func TestPR4_ModuleEventIDAndACLFilteredHistory(t *testing.T) {
	srv, h := newTestServer(t, 10)
	adminTok := createTestSession(t, srv, "pr4-ev-admin", "admin")
	memberTok := createTestSession(t, srv, "pr4-ev-member", "member")
	adminUser, _ := srv.store.GetUserByUsername("pr4-ev-admin")

	// Create public channel and admin-only private channel.
	recPub := doPR4JSON(t, h, http.MethodPost, "/api/channels", adminTok, map[string]any{
		"name": "ev-public", "kind": "text",
	})
	if recPub.Code != http.StatusCreated {
		t.Fatalf("create public channel: %d %s", recPub.Code, recPub.Body.String())
	}
	var pubCh struct {
		ChannelID string `json:"channel_id"`
	}
	_ = json.Unmarshal(recPub.Body.Bytes(), &pubCh)

	recPriv := doPR4JSON(t, h, http.MethodPost, "/api/channels", adminTok, map[string]any{
		"name": "ev-secret", "kind": "text", "allowed_users": []string{adminUser.UserID},
	})
	if recPriv.Code != http.StatusCreated {
		t.Fatalf("create private channel: %d %s", recPriv.Code, recPriv.Body.String())
	}
	var privCh struct {
		ChannelID string `json:"channel_id"`
	}
	_ = json.Unmarshal(recPriv.Body.Bytes(), &privCh)

	// Install a hybrid module with allow_member_emit=true so member can also emit self events.
	manifest := modules.Manifest{
		ID:         "community.evtest",
		Name:       "Event Test",
		Version:    "1.0.0",
		Kind:       modules.KindHybrid,
		APIVersion: modules.CoreAPIVersion,
		Permissions: []modules.Permission{
			modules.PermEventsEmit,
			modules.PermEventsSubscribe,
		},
		Entrypoints: modules.Entrypoints{
			Client: &modules.ClientEntrypoint{Slot: "modal", ViewType: "declarative", Title: "Event Test"},
			Server: &modules.ServerEntrypoint{Actions: []string{"ping"}, AllowMemberEmit: true},
		},
	}
	recInst := doPR4JSON(t, h, http.MethodPost, "/api/modules", adminTok, map[string]any{"manifest": manifest})
	if recInst.Code != http.StatusCreated {
		t.Fatalf("install evtest = %d %s", recInst.Code, recInst.Body.String())
	}

	cases := []struct {
		tok      string
		eventID  string
		topic    string
		audience map[string]any
	}{
		{adminTok, "evt-room-1", "mod.community.evtest.room", map[string]any{"scope": "room"}},
		{adminTok, "evt-admins-1", "mod.community.evtest.admins", map[string]any{"scope": "admins"}},
		{adminTok, "evt-server-1", "mod.community.evtest.server", map[string]any{"scope": "server_only"}},
		{adminTok, "evt-admin-self-1", "mod.community.evtest.adminself", map[string]any{"scope": "self"}},
		{adminTok, "evt-privch-1", "mod.community.evtest.privch", map[string]any{"scope": "channel", "channel_id": privCh.ChannelID}},
		{adminTok, "evt-pubch-1", "mod.community.evtest.pubch", map[string]any{"scope": "channel", "channel_id": pubCh.ChannelID}},
		{memberTok, "evt-member-self-1", "mod.community.evtest.memberself", map[string]any{"scope": "self"}},
	}
	for _, tc := range cases {
		rec := doPR4JSON(t, h, http.MethodPost, "/api/modules/community.evtest/events", tc.tok, map[string]any{
			"event_id": tc.eventID,
			"topic":    tc.topic,
			"payload":  map[string]any{"tag": tc.eventID},
			"audience": tc.audience,
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("emit %s failed: %d %s", tc.eventID, rec.Code, rec.Body.String())
		}
		var out struct {
			OK      bool   `json:"ok"`
			EventID string `json:"event_id"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || !out.OK || out.EventID != tc.eventID {
			t.Fatalf("unexpected emit response for %s: %s", tc.eventID, rec.Body.String())
		}
	}

	// Non-admin GET /api/modules/community.evtest/events sees ONLY room, pubch, and own self!
	recMem := doPR4JSON(t, h, http.MethodGet, "/api/modules/community.evtest/events", memberTok, nil)
	if recMem.Code != http.StatusOK {
		t.Fatalf("member GET events = %d %s", recMem.Code, recMem.Body.String())
	}
	var memResp struct {
		Events []modules.Event `json:"events"`
	}
	if err := json.Unmarshal(recMem.Body.Bytes(), &memResp); err != nil {
		t.Fatalf("decode member events: %v", err)
	}
	seenMember := map[string]bool{}
	for _, ev := range memResp.Events {
		seenMember[ev.EventID] = true
	}
	for _, want := range []string{"evt-room-1", "evt-pubch-1", "evt-member-self-1"} {
		if !seenMember[want] {
			t.Fatalf("member missing authorized event %q; got %#v", want, seenMember)
		}
	}
	for _, forbidden := range []string{"evt-admins-1", "evt-server-1", "evt-admin-self-1", "evt-privch-1"} {
		if seenMember[forbidden] {
			t.Fatalf("member leaked unauthorized event %q!", forbidden)
		}
	}

	// Admin GET /api/modules/events?module_id=community.evtest sees all 7 events.
	recAdm := doPR4JSON(t, h, http.MethodGet, "/api/modules/events?module_id=community.evtest", adminTok, nil)
	if recAdm.Code != http.StatusOK {
		t.Fatalf("admin GET events = %d %s", recAdm.Code, recAdm.Body.String())
	}
	var admResp struct {
		Events []modules.Event `json:"events"`
	}
	if err := json.Unmarshal(recAdm.Body.Bytes(), &admResp); err != nil {
		t.Fatalf("decode admin events: %v", err)
	}
	if len(admResp.Events) != 7 {
		t.Fatalf("expected admin to see all 7 events, got %d", len(admResp.Events))
	}
}

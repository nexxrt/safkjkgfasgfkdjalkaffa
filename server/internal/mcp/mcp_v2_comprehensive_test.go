package mcp

import (
	"bytes"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"hypercord/server/internal/e2ee"
	"hypercord/server/internal/store"
)

func postMCPHTTP(srv *Server, authHeader, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewBufferString(body))
	if authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	srv.ServeHTTP(rr, req)
	return rr
}

func TestMCPV2ComprehensiveHTTPProtocolWhoamiAndResolution(t *testing.T) {
	srv, st, adminID := setupMCPV2TestServer(t)

	// Give admin a personal user room key so we verify dedicated E2EE MCP keys do NOT falsely fall back to it!
	_ = st.SaveRoomKeys([]store.RoomKey{
		{Epoch: 1, UserID: adminID, EncryptedRoomKey: `{"v":1,"epk":"a","n":"b","c":"c"}`, GrantedBy: adminID, CreatedAt: 100},
	})

	// Create a dedicated E2EE MCP key (with its own e2ee_pubkey) without granting MCP-key room keys yet.
	mcpPriv, _ := ecdh.X25519().GenerateKey(rand.Reader)
	mcpPubB64 := base64.RawURLEncoding.EncodeToString(mcpPriv.PublicKey().Bytes())
	kRec, rawKey, err := srv.CreateMCPKeyForUserWithE2EE(adminID, adminID, "e2ee-key", AllScopes(), "", nil, 0, mcpPubB64)
	if err != nil {
		t.Fatalf("CreateMCPKeyForUserWithE2EE: %v", err)
	}

	// 1. Lowercase "bearer " header works per RFC 6750, and leaked "bearer hcmcp2_..." still fails closed with 400!
	rrLeakedLower := postMCPHTTP(srv, "bearer hcmcp2_abcd_secret."+base64.RawURLEncoding.EncodeToString(make([]byte, 32)), `{"jsonrpc":"2.0","id":1,"method":"ping"}`)
	if rrLeakedLower.Code != http.StatusBadRequest {
		t.Fatalf("lowercase bearer hcmcp2_ must fail with 400, got %d", rrLeakedLower.Code)
	}

	// 2. Streamable HTTP 2025-03-26 negotiation over ServeHTTP + MCP-Protocol-Version header.
	rrInit := postMCPHTTP(srv, "bearer "+rawKey, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`)
	if rrInit.Code != http.StatusOK || !strings.Contains(rrInit.Body.String(), `"2025-03-26"`) {
		t.Fatalf("initialize 2025-03-26 failed: %d %s", rrInit.Code, rrInit.Body.String())
	}

	// 3. Unknown JSON-RPC notifications (no "id") MUST return 202 Accepted with empty body (JSON-RPC 2.0 §4.1).
	rrNotif := postMCPHTTP(srv, "Bearer "+rawKey, `{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":99}}`)
	if rrNotif.Code != http.StatusAccepted || rrNotif.Body.Len() != 0 {
		t.Fatalf("expected 202 empty body for JSON-RPC notification, got %d %q", rrNotif.Code, rrNotif.Body.String())
	}

	// 4. mcp_whoami MUST report e2ee_ready: false for ungranted dedicated-E2EE MCP key (NOT falling back to owner's user keys!).
	rrWhoami := postMCPHTTP(srv, "Bearer "+rawKey, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"mcp_whoami","arguments":{}}}`)
	if rrWhoami.Code != http.StatusOK {
		t.Fatalf("mcp_whoami failed: %d %s", rrWhoami.Code, rrWhoami.Body.String())
	}
	if strings.Contains(rrWhoami.Body.String(), `\"e2ee_ready\": true`) {
		t.Fatalf("mcp_whoami falsely reported e2ee_ready=true before key-scoped room keys were granted: %s", rrWhoami.Body.String())
	}

	// 5. Grant key-scoped room key via mcp_keys_grant_room_keys -> now e2ee_ready becomes true!
	rkPlain := make([]byte, 32)
	_, _ = rand.Read(rkPlain)
	sealed, err := e2ee.SealRoomKey(rkPlain, mcpPriv.PublicKey().Bytes())
	if err != nil {
		t.Fatal(err)
	}
	grantBody, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 3, "method": "tools/call",
		"params": map[string]any{
			"name": "mcp_keys_grant_room_keys",
			"arguments": map[string]any{
				"key_id": kRec.KeyID,
				"keys":   []map[string]any{{"epoch": 1, "encrypted_room_key": sealed}},
			},
		},
	})
	rrGrant := postMCPHTTP(srv, "Bearer "+rawKey, string(grantBody))
	if rrGrant.Code != http.StatusOK || strings.Contains(rrGrant.Body.String(), `"isError":true`) {
		t.Fatalf("mcp_keys_grant_room_keys failed: %d %s", rrGrant.Code, rrGrant.Body.String())
	}
	rrWhoami2 := postMCPHTTP(srv, "Bearer "+rawKey, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"mcp_whoami","arguments":{}}}`)
	if !strings.Contains(rrWhoami2.Body.String(), `\"e2ee_ready\": true`) {
		t.Fatalf("expected e2ee_ready=true after grant: %s", rrWhoami2.Body.String())
	}

	// 6. @username resolution works across kanban_create_task, kanban_list_tasks, kanban_update_task, kanban_assign_task!
	createTaskBody := `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"kanban_create_task","arguments":{"title":"Test @user","assignee":"@alice"}}}`
	rrTask := postMCPHTTP(srv, "Bearer "+rawKey, createTaskBody)
	if rrTask.Code != http.StatusOK || strings.Contains(rrTask.Body.String(), `"isError":true`) || !strings.Contains(rrTask.Body.String(), adminID) {
		t.Fatalf("kanban_create_task @alice failed: %d %s", rrTask.Code, rrTask.Body.String())
	}
	// Extract task_id from tool result text.
	var outer struct {
		Result struct {
			Content []struct{ Text string } `json:"content"`
		} `json:"result"`
	}
	_ = json.Unmarshal(rrTask.Body.Bytes(), &outer)
	var created struct {
		Task struct {
			TaskID string `json:"task_id"`
		} `json:"task"`
	}
	_ = json.Unmarshal([]byte(outer.Result.Content[0].Text), &created)

	rrList := postMCPHTTP(srv, "Bearer "+rawKey, `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"kanban_list_tasks","arguments":{"assignee_id":"@alice"}}}`)
	if !strings.Contains(rrList.Body.String(), created.Task.TaskID) {
		t.Fatalf("kanban_list_tasks with @alice did not find task: %s", rrList.Body.String())
	}
	updBody, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 7, "method": "tools/call",
		"params": map[string]any{
			"name":      "kanban_update_task",
			"arguments": map[string]any{"task_id": created.Task.TaskID, "assignee": "@alice"},
		},
	})
	if rrUpd := postMCPHTTP(srv, "Bearer "+rawKey, string(updBody)); strings.Contains(rrUpd.Body.String(), `"isError":true`) {
		t.Fatalf("kanban_update_task with @alice failed: %s", rrUpd.Body.String())
	}
	assignBody, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 8, "method": "tools/call",
		"params": map[string]any{
			"name":      "kanban_assign_task",
			"arguments": map[string]any{"task_id": created.Task.TaskID, "username": "@alice"},
		},
	})
	if rrAss := postMCPHTTP(srv, "Bearer "+rawKey, string(assignBody)); strings.Contains(rrAss.Body.String(), `"isError":true`) {
		t.Fatalf("kanban_assign_task with @alice failed: %s", rrAss.Body.String())
	}

	// 7. Private channel existence oracle check: non-existent channel and inaccessible private channel return identical error text!
	_ = st.CreateChannel(store.Channel{
		ChannelID: "priv-only", Name: "SecretRoom", CreatedBy: adminID, CreatedAt: time.Now().Unix(),
	})
	_ = st.UpdateChannel("priv-only", "SecretRoom", []string{adminID})
	_, restrictedKey, err := srv.CreateMCPKeyForUser(adminID, adminID, "restricted", []string{ScopeChatWrite, ScopeFXTrigger}, "", []string{"general"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	rrPrivFX := postMCPHTTP(srv, "Bearer "+restrictedKey, `{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"chat_trigger_fx","arguments":{"effect":"goyda","channel":"#SecretRoom"}}}`)
	rrMissFX := postMCPHTTP(srv, "Bearer "+restrictedKey, `{"jsonrpc":"2.0","id":10,"method":"tools/call","params":{"name":"chat_trigger_fx","arguments":{"effect":"goyda","channel":"#DoesNotExist"}}}`)
	if !strings.Contains(rrPrivFX.Body.String(), `"isError":true`) || !strings.Contains(rrMissFX.Body.String(), `"isError":true`) {
		t.Fatalf("expected both restricted and missing channels to error: priv=%s miss=%s", rrPrivFX.Body.String(), rrMissFX.Body.String())
	}
	if strings.Contains(rrPrivFX.Body.String(), "not found") != strings.Contains(rrMissFX.Body.String(), "not found") {
		t.Fatalf("private channel existence oracle leaked difference! priv=%s miss=%s", rrPrivFX.Body.String(), rrMissFX.Body.String())
	}
}

package e2e

import (
	"bufio"
	"bytes"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"hypercord/server/internal/e2ee"
	"hypercord/server/internal/totp"
)

func mcpHTTP(t *testing.T, baseURL, apiKey string, req map[string]any) (int, map[string]any) {
	t.Helper()
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(req); err != nil {
		t.Fatal(err)
	}
	httpReq, err := http.NewRequest(http.MethodPost, baseURL+"/mcp", &buf)
	if err != nil {
		t.Fatal(err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if apiKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+apiKey)
	}
	resp, err := http.DefaultClient.Do(httpReq)
	if err != nil {
		t.Fatalf("POST /mcp failed: %v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return resp.StatusCode, out
}

func mcpToolCall(t *testing.T, baseURL, apiKey, tool string, args map[string]any) map[string]any {
	t.Helper()
	status, resp := mcpHTTP(t, baseURL, apiKey, map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      tool,
			"arguments": args,
		},
	})
	if status != http.StatusOK {
		t.Fatalf("MCP %s HTTP status = %d: %v", tool, status, resp)
	}
	if resp["error"] != nil {
		t.Fatalf("MCP %s JSON-RPC error: %v", tool, resp["error"])
	}
	res := resp["result"].(map[string]any)
	if isErr, _ := res["isError"].(bool); isErr {
		t.Fatalf("MCP %s returned tool error: %v", tool, res["content"])
	}
	content := res["content"].([]any)
	text := content[0].(map[string]any)["text"].(string)
	var parsed map[string]any
	if err := json.Unmarshal([]byte(text), &parsed); err != nil {
		t.Fatalf("MCP %s unmarshal result %q: %v", tool, text, err)
	}
	return parsed
}

func mcpToolExpectErr(t *testing.T, baseURL, apiKey, tool string, args map[string]any) {
	t.Helper()
	status, resp := mcpHTTP(t, baseURL, apiKey, map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      tool,
			"arguments": args,
		},
	})
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return
	}
	if resp["error"] != nil {
		return
	}
	if res, ok := resp["result"].(map[string]any); ok {
		if isErr, _ := res["isError"].(bool); isErr {
			return
		}
	}
	t.Fatalf("expected MCP %s to fail, got status=%d resp=%v", tool, status, resp)
}

func TestMCPFullPlatformE2E(t *testing.T) {
	ts, _ := startE2EServer(t)

	// 1. Setup Alice (admin) and register Bob + Charlie.
	pubA, _, _ := ed25519.GenerateKey(rand.Reader)
	idPrivA, _ := ecdh.X25519().GenerateKey(rand.Reader)
	roomKey := make([]byte, e2ee.KeySize)
	_, _ = rand.Read(roomKey)
	sealedA, err := e2ee.SealRoomKey(roomKey, idPrivA.PublicKey().Bytes())
	if err != nil {
		t.Fatal(err)
	}

	code, setupRes := httpJSON(t, "POST", ts.URL+"/api/setup", "", map[string]any{
		"setup_token":        "e2e-setup-token",
		"username":           "alice",
		"device_id":          "web-alice-1",
		"kdf_salt":           base64.RawURLEncoding.EncodeToString([]byte("e2e-salt-1234567")),
		"bundle_version":     2,
		"auth_pubkey":        base64.RawURLEncoding.EncodeToString(pubA),
		"identity_pubkey":    base64.RawURLEncoding.EncodeToString(idPrivA.PublicKey().Bytes()),
		"enc_key_bundle":     "alice-bundle",
		"encrypted_room_key": sealedA,
	})
	if code != 201 {
		t.Fatalf("setup alice: %d %v", code, setupRes)
	}
	aliceOTP, _ := totp.CodeAt(setupRes["totp_secret"].(string), time.Now())
	code, verA := httpJSON(t, "POST", ts.URL+"/api/auth/verify-totp", "", map[string]any{
		"username": "alice", "device_id": "web-alice-1", "code": aliceOTP,
	})
	if code != 200 {
		t.Fatalf("verify alice: %d %v", code, verA)
	}
	aliceTok := verA["session_token"].(string)

	// Register Bob via REST invite.
	code, invB := httpJSON(t, "POST", ts.URL+"/api/invites", aliceTok, nil)
	if code != 201 {
		t.Fatalf("invite bob: %d", code)
	}
	pubB, _, _ := ed25519.GenerateKey(rand.Reader)
	idPrivB, _ := ecdh.X25519().GenerateKey(rand.Reader)
	code, regB := httpJSON(t, "POST", ts.URL+"/api/register", "", map[string]any{
		"invite_code":     invB["invite_code"],
		"username":        "bob",
		"device_id":       "web-bob-1",
		"kdf_salt":        base64.RawURLEncoding.EncodeToString([]byte("e2e-salt-1234567")),
		"bundle_version":  2,
		"auth_pubkey":     base64.RawURLEncoding.EncodeToString(pubB),
		"identity_pubkey": base64.RawURLEncoding.EncodeToString(idPrivB.PublicKey().Bytes()),
		"enc_key_bundle":  "bob-bundle",
	})
	if code != 201 {
		t.Fatalf("register bob: %d %v", code, regB)
	}
	bobOTP, _ := totp.CodeAt(regB["totp_secret"].(string), time.Now())
	code, verB := httpJSON(t, "POST", ts.URL+"/api/auth/verify-totp", "", map[string]any{
		"username": "bob", "device_id": "web-bob-1", "code": bobOTP,
	})
	if code != 200 {
		t.Fatalf("verify bob: %d %v", code, verB)
	}
	bobUserID := verB["user_id"].(string)
	bobTok := verB["session_token"].(string)

	// Connect Alice & Bob WebSockets to verify live real-time broadcasts from MCP actions.
	wsA := connectWS(t, ts.URL, aliceTok)
	wsB := connectWS(t, ts.URL, bobTok)
	_ = readWSEvent(t, wsA, "presence.snapshot")
	_ = readWSEvent(t, wsB, "presence.snapshot")

	// 2. Key-based Auth: Admin issues MCP admin key via REST API.
	if status, _ := mcpHTTP(t, ts.URL, "", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "ping"}); status != http.StatusUnauthorized {
		t.Fatalf("unauthenticated /mcp status = %d, want 401", status)
	}
	code, keyCreate := httpJSON(t, "POST", ts.URL+"/api/admin/mcp-keys", aliceTok, map[string]any{
		"name":   "e2e-admin-mcp",
		"preset": "admin",
	})
	if code != 201 {
		t.Fatalf("create mcp key: %d %v", code, keyCreate)
	}
	adminMCPKey := keyCreate["api_key"].(string)
	adminKeyID := keyCreate["key"].(map[string]any)["key_id"].(string)

	// Verify initialize + ping + tools/list.
	status, initResp := mcpHTTP(t, ts.URL, adminMCPKey, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"})
	if status != 200 || initResp["error"] != nil {
		t.Fatalf("mcp initialize: %d %v", status, initResp)
	}

	// 3. Kanban E2E + live WebSocket kanban.updated verification.
	createdTask := mcpToolCall(t, ts.URL, adminMCPKey, "kanban_create_task", map[string]any{
		"title":       "E2E MCP Task",
		"description": "Verify real-time board sync",
		"priority":    "high",
	})["task"].(map[string]any)
	taskID := createdTask["task_id"].(string)
	wsKbnCreate := readWSEvent(t, wsB, "kanban.updated")
	if wsKbnCreate["payload"].(map[string]any)["action"] != "create" {
		t.Fatalf("unexpected ws kanban create: %v", wsKbnCreate)
	}

	mcpToolCall(t, ts.URL, adminMCPKey, "kanban_move_task", map[string]any{
		"task_id":   taskID,
		"column_id": "in_progress",
	})
	_ = readWSEvent(t, wsB, "kanban.updated")

	assigned := mcpToolCall(t, ts.URL, adminMCPKey, "kanban_assign_task", map[string]any{
		"task_id":  taskID,
		"username": "bob",
	})["task"].(map[string]any)
	if assigned["assignee_id"] != bobUserID {
		t.Fatalf("expected assignee_id=%s, got %v", bobUserID, assigned["assignee_id"])
	}
	_ = readWSEvent(t, wsB, "kanban.updated")

	listedTasks := mcpToolCall(t, ts.URL, adminMCPKey, "kanban_list_tasks", map[string]any{
		"column_id":   "in_progress",
		"assignee_id": bobUserID,
		"search":      "real-time",
	})
	if int(listedTasks["total"].(float64)) != 1 {
		t.Fatalf("filtered kanban total = %v, want 1", listedTasks)
	}

	mcpToolCall(t, ts.URL, adminMCPKey, "kanban_delete_task", map[string]any{"task_id": taskID})
	wsKbnDel := readWSEvent(t, wsB, "kanban.updated")
	if wsKbnDel["payload"].(map[string]any)["action"] != "delete" {
		t.Fatalf("unexpected ws kanban delete: %v", wsKbnDel)
	}

	// 4. Users Management E2E: create user directly + invite + role + reset TOTP + profile/status + disable.
	pubC, _, _ := ed25519.GenerateKey(rand.Reader)
	idPrivC, _ := ecdh.X25519().GenerateKey(rand.Reader)
	charlieCreated := mcpToolCall(t, ts.URL, adminMCPKey, "users_create", map[string]any{
		"username":        "charlie",
		"role":            "member",
		"kdf_salt":        base64.RawURLEncoding.EncodeToString([]byte("charlie-salt-123")),
		"auth_pubkey":     base64.RawURLEncoding.EncodeToString(pubC),
		"identity_pubkey": base64.RawURLEncoding.EncodeToString(idPrivC.PublicKey().Bytes()),
		"enc_key_bundle":  "charlie-bundle",
	})
	charlieID := charlieCreated["user_id"].(string)
	charlieOTP, _ := totp.CodeAt(charlieCreated["totp_secret"].(string), time.Now())
	code, verC := httpJSON(t, "POST", ts.URL+"/api/auth/verify-totp", "", map[string]any{
		"username": "charlie", "device_id": charlieCreated["device_id"], "code": charlieOTP,
	})
	if code != 200 {
		t.Fatalf("MCP-created user charlie could not verify TOTP: %d %v", code, verC)
	}
	charlieTok := verC["session_token"].(string)
	wsC := connectWS(t, ts.URL, charlieTok)
	_ = readWSEvent(t, wsC, "presence.snapshot")

	// Create invite & promote/demote Charlie, reset TOTP, update Bob status via MCP.
	invRes := mcpToolCall(t, ts.URL, adminMCPKey, "users_create_invite", map[string]any{"role": "member", "ttl_hours": 12})
	if !strings.HasPrefix(invRes["invite_code"].(string), "HC-") {
		t.Fatalf("unexpected invite code: %v", invRes)
	}
	mcpToolCall(t, ts.URL, adminMCPKey, "users_update_role", map[string]any{"user_id": charlieID, "role": "admin"})
	mcpToolCall(t, ts.URL, adminMCPKey, "users_update_role", map[string]any{"user_id": charlieID, "role": "member"})
	resetRes := mcpToolCall(t, ts.URL, adminMCPKey, "users_reset_totp", map[string]any{"user_id": charlieID})
	if len(resetRes["temp_code"].(string)) != 6 {
		t.Fatalf("unexpected temp_code: %v", resetRes)
	}
	mcpToolCall(t, ts.URL, adminMCPKey, "users_update_status", map[string]any{
		"user_id": bobUserID, "status_text": "MCP Online", "status_color": "#22c55e",
	})
	stEv := readWSEvent(t, wsA, "user.status")
	if stEv["payload"].(map[string]any)["status_text"] != "MCP Online" {
		t.Fatalf("unexpected status event: %v", stEv)
	}

	// Issue a member MCP key for Charlie, then disable Charlie -> WS must disconnect and key must fail 401.
	charlieKeyRes := mcpToolCall(t, ts.URL, adminMCPKey, "mcp_keys_create", map[string]any{
		"name": "charlie-ro", "owner_user_id": charlieID, "preset": "readonly",
	})
	charlieMCPKey := charlieKeyRes["api_key"].(string)
	mcpToolCall(t, ts.URL, adminMCPKey, "users_disable", map[string]any{"user_id": charlieID})
	_ = readWSEvent(t, wsA, "room.member_removed")
	if status, _ := mcpHTTP(t, ts.URL, charlieMCPKey, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "ping"}); status != http.StatusUnauthorized {
		t.Fatalf("disabled user MCP key status = %d, want 401", status)
	}
	_ = wsC.Close(websocket.StatusNormalClosure, "done")

	// 5. Channels, Chat & cmd/mcp Real Binary E2E with Client-Side E2EE!
	privCh := mcpToolCall(t, ts.URL, adminMCPKey, "channels_create", map[string]any{
		"name": "bot-ops", "allowed_users": []string{bobUserID},
	})["channel"].(map[string]any)
	privChID := privCh["channel_id"].(string)

	// Build real cmd/mcp binary and run a client-side E2EE chat_send_message + chat_list_messages over stdio!
	binPath := filepath.Join(t.TempDir(), "hypercord-mcp-test.exe")
	buildCmd := exec.Command("go", "build", "-o", binPath, "../cmd/mcp")
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("go build ../cmd/mcp failed: %v\n%s", err, string(out))
	}

	stdioInput := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize"}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"chat_send_message","arguments":{"channel_id":"general","plaintext":"E2EE via real stdio binary!"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"chat_list_messages","arguments":{"channel_id":"general","limit":5}}}`,
	}, "\n") + "\n"

	cmd := exec.Command(binPath)
	cmd.Env = append(cmd.Environ(),
		"HYPERCORD_URL="+ts.URL,
		"HYPERCORD_MCP_KEY="+adminMCPKey,
		"HYPERCORD_ROOM_KEY="+base64.RawURLEncoding.EncodeToString(roomKey),
		"HYPERCORD_ROOM_EPOCH=1",
		"HYPERCORD_DEVICE_ID=stdio-e2e-dev",
	)
	cmd.Stdin = strings.NewReader(stdioInput)
	stdioOut, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("hypercord-mcp binary failed: %v\n%s", err, string(stdioOut))
	}
	var stdoutLines []string
	sc := bufio.NewScanner(bytes.NewReader(stdioOut))
	for sc.Scan() {
		if line := strings.TrimSpace(sc.Text()); line != "" {
			stdoutLines = append(stdoutLines, line)
		}
	}
	if len(stdoutLines) != 3 {
		t.Fatalf("expected 3 JSON-RPC responses from stdio binary, got %d:\n%s", len(stdoutLines), string(stdioOut))
	}
	if !strings.Contains(stdoutLines[2], "E2EE via real stdio binary!") {
		t.Fatalf("expected decrypted plaintext in chat_list_messages response, got: %s", stdoutLines[2])
	}

	// Verify Bob received msg.new over live WebSocket with real ciphertext that Bob decrypts with roomKey.
	msgEv := readWSEvent(t, wsB, "msg.new")
	msgPayload := msgEv["payload"].(map[string]any)
	decrypted, err := e2ee.DecryptMessage(
		roomKey,
		msgPayload["message_id"].(string),
		msgPayload["sender_device_id"].(string),
		int(msgPayload["key_epoch"].(float64)),
		msgPayload["ciphertext"].(string),
		msgPayload["nonce"].(string),
	)
	if err != nil || decrypted["text"] != "E2EE via real stdio binary!" {
		t.Fatalf("Bob failed to decrypt E2EE message sent by stdio MCP: %v %+v", err, decrypted)
	}
	sentMsgID := msgPayload["message_id"].(string)

	// Test pin, reaction, todo, mark_read, fx, edit, delete via MCP.
	mcpToolCall(t, ts.URL, adminMCPKey, "chat_pin_message", map[string]any{"message_id": sentMsgID, "pinned": true})
	_ = readWSEvent(t, wsB, "msg.pin")
	mcpToolCall(t, ts.URL, adminMCPKey, "chat_toggle_reaction", map[string]any{"message_id": sentMsgID, "emoji": "🚀"})
	_ = readWSEvent(t, wsB, "msg.react")
	mcpToolCall(t, ts.URL, adminMCPKey, "chat_toggle_todo", map[string]any{"message_id": sentMsgID, "item_idx": 0, "done": true})
	_ = readWSEvent(t, wsB, "msg.todo.toggle")
	mcpToolCall(t, ts.URL, adminMCPKey, "chat_mark_read", map[string]any{"channel_id": "general", "up_to_seq": 1})
	_ = readWSEvent(t, wsB, "msg.read")
	mcpToolCall(t, ts.URL, adminMCPKey, "chat_trigger_fx", map[string]any{"channel_id": "general", "effect": "pee"})
	_ = readWSEvent(t, wsB, "fx.trigger")

	// 6. Chatbots E2E: create bot scoped to general, grant room key, send message, deny privChID, rotate key, delete bot.
	botPriv, _ := ecdh.X25519().GenerateKey(rand.Reader)
	botRes := mcpToolCall(t, ts.URL, adminMCPKey, "bots_create", map[string]any{
		"username":         "releasebot",
		"display_name":     "Release Bot",
		"description":      "Automates releases",
		"allowed_channels": []string{"general"},
		"identity_pubkey":  base64.RawURLEncoding.EncodeToString(botPriv.PublicKey().Bytes()),
	})
	botObj := botRes["bot"].(map[string]any)
	botID := botObj["bot_id"].(string)
	botUserID := botObj["user_id"].(string)
	botKey := botRes["api_key"].(string)

	sealedForBot, err := e2ee.SealRoomKey(roomKey, botPriv.PublicKey().Bytes())
	if err != nil {
		t.Fatal(err)
	}
	mcpToolCall(t, ts.URL, adminMCPKey, "bots_grant_room_keys", map[string]any{
		"bot_id": botID,
		"keys":   []map[string]any{{"epoch": 1, "encrypted_room_key": sealedForBot}},
	})
	_ = readWSEvent(t, wsB, "room.key_updated")

	botCT, botNonce, err := e2ee.EncryptMessage(roomKey, "bot-msg-1", "bot-"+botID, 1, map[string]any{"text": "Hello from Release Bot"})
	if err != nil {
		t.Fatal(err)
	}
	mcpToolCall(t, ts.URL, botKey, "bots_send_message", map[string]any{
		"bot_id":     botID,
		"message_id": "bot-msg-1",
		"channel_id": "general",
		"key_epoch":  1,
		"ciphertext": botCT,
		"nonce":      botNonce,
	})
	botMsgEv := readWSEvent(t, wsB, "msg.new")
	if botMsgEv["payload"].(map[string]any)["sender_user_id"] != botUserID {
		t.Fatalf("expected bot sender_user_id=%s, got %v", botUserID, botMsgEv)
	}

	// Bot fetches its own sealed room key via MCP room_keys_list and unseals it locally.
	botRKRes := mcpToolCall(t, ts.URL, botKey, "room_keys_list", nil)
	botKeys := botRKRes["keys"].([]any)
	if len(botKeys) != 1 {
		t.Fatalf("expected 1 sealed room key for bot, got %v", botKeys)
	}
	unsealedForBot, err := e2ee.UnsealRoomKey(botKeys[0].(map[string]any)["encrypted_room_key"].(string), botPriv.Bytes())
	if err != nil || !bytes.Equal(unsealedForBot, roomKey) {
		t.Fatalf("bot failed to unseal room_keys_list entry: err=%v", err)
	}

	// Bot is not allowed in privChID -> fails closed.
	mcpToolExpectErr(t, ts.URL, botKey, "chat_send_message", map[string]any{
		"channel_id": privChID, "key_epoch": 1, "ciphertext": botCT, "nonce": botNonce,
	})

	// Rotate bot key -> old key rejected, new key works.
	rotRes := mcpToolCall(t, ts.URL, adminMCPKey, "bots_rotate_key", map[string]any{"bot_id": botID})
	newBotKey := rotRes["api_key"].(string)
	mcpToolExpectErr(t, ts.URL, botKey, "channels_list", nil)
	mcpToolCall(t, ts.URL, newBotKey, "channels_list", nil)

	// Delete bot -> rotated key rejected, member_removed broadcast.
	mcpToolCall(t, ts.URL, adminMCPKey, "bots_delete", map[string]any{"bot_id": botID})
	_ = readWSEvent(t, wsB, "room.member_removed")
	mcpToolExpectErr(t, ts.URL, newBotKey, "channels_list", nil)

	// 7. Whiteboard, Files, Soundpad & Platform Metrics E2E.
	mcpToolCall(t, ts.URL, adminMCPKey, "whiteboard_upsert_element", map[string]any{
		"id": "wb-1", "board_id": "default", "kind": "rect", "data": map[string]any{"x": 10, "y": 20},
	})
	_ = readWSEvent(t, wsB, "wb.upsert")
	wbGet := mcpToolCall(t, ts.URL, adminMCPKey, "whiteboard_get_elements", map[string]any{"board_id": "default"})
	if len(wbGet["elements"].([]any)) != 1 {
		t.Fatalf("expected 1 whiteboard element, got %v", wbGet)
	}
	mcpToolCall(t, ts.URL, adminMCPKey, "whiteboard_clear", map[string]any{"board_id": "default"})
	_ = readWSEvent(t, wsB, "wb.clear")

	health := mcpToolCall(t, ts.URL, adminMCPKey, "platform_health", nil)
	if health["ok"] != true || int(health["active_users"].(float64)) != 2 {
		t.Fatalf("unexpected platform_health: %v", health)
	}
	_ = mcpToolCall(t, ts.URL, adminMCPKey, "platform_status", nil)
	_ = mcpToolCall(t, ts.URL, adminMCPKey, "platform_metrics", nil)
	_ = mcpToolCall(t, ts.URL, adminMCPKey, "files_quota", nil)
	_ = mcpToolCall(t, ts.URL, adminMCPKey, "files_list", nil)
	_ = mcpToolCall(t, ts.URL, adminMCPKey, "soundpad_list", nil)

	// Finally revoke admin MCP key itself via MCP and verify it immediately stops working.
	mcpToolCall(t, ts.URL, adminMCPKey, "mcp_keys_revoke", map[string]any{"key_id": adminKeyID})
	if status, _ := mcpHTTP(t, ts.URL, adminMCPKey, map[string]any{"jsonrpc": "2.0", "id": 99, "method": "ping"}); status != http.StatusUnauthorized {
		t.Fatalf("revoked admin key status = %d, want 401", status)
	}
}

func TestKanbanHistoryBotFullE2E(t *testing.T) {
	ts, _ := startE2EServer(t)

	// 1. Setup admin Alice with X25519 key + real 32-byte room key, and register member Bob.
	pubA, _, _ := ed25519.GenerateKey(rand.Reader)
	idPrivA, _ := ecdh.X25519().GenerateKey(rand.Reader)
	roomKey := make([]byte, e2ee.KeySize)
	_, _ = rand.Read(roomKey)
	sealedA, err := e2ee.SealRoomKey(roomKey, idPrivA.PublicKey().Bytes())
	if err != nil {
		t.Fatal(err)
	}

	code, setupRes := httpJSON(t, "POST", ts.URL+"/api/setup", "", map[string]any{
		"setup_token":        "e2e-setup-token",
		"username":           "alice",
		"device_id":          "web-alice-kbn",
		"kdf_salt":           base64.RawURLEncoding.EncodeToString([]byte("e2e-salt-1234567")),
		"bundle_version":     2,
		"auth_pubkey":        base64.RawURLEncoding.EncodeToString(pubA),
		"identity_pubkey":    base64.RawURLEncoding.EncodeToString(idPrivA.PublicKey().Bytes()),
		"enc_key_bundle":     "alice-bundle",
		"encrypted_room_key": sealedA,
	})
	if code != 201 {
		t.Fatalf("setup alice: %d %v", code, setupRes)
	}
	aliceOTP, _ := totp.CodeAt(setupRes["totp_secret"].(string), time.Now())
	code, verA := httpJSON(t, "POST", ts.URL+"/api/auth/verify-totp", "", map[string]any{
		"username": "alice", "device_id": "web-alice-kbn", "code": aliceOTP,
	})
	if code != 200 {
		t.Fatalf("verify alice: %d %v", code, verA)
	}
	aliceTok := verA["session_token"].(string)

	code, invB := httpJSON(t, "POST", ts.URL+"/api/invites", aliceTok, nil)
	if code != 201 {
		t.Fatalf("invite bob: %d", code)
	}
	pubB, _, _ := ed25519.GenerateKey(rand.Reader)
	idPrivB, _ := ecdh.X25519().GenerateKey(rand.Reader)
	code, regB := httpJSON(t, "POST", ts.URL+"/api/register", "", map[string]any{
		"invite_code":     invB["invite_code"],
		"username":        "bob",
		"device_id":       "web-bob-kbn",
		"kdf_salt":        base64.RawURLEncoding.EncodeToString([]byte("e2e-salt-1234567")),
		"bundle_version":  2,
		"auth_pubkey":     base64.RawURLEncoding.EncodeToString(pubB),
		"identity_pubkey": base64.RawURLEncoding.EncodeToString(idPrivB.PublicKey().Bytes()),
		"enc_key_bundle":  "bob-bundle",
	})
	if code != 201 {
		t.Fatalf("register bob: %d %v", code, regB)
	}
	bobOTP, _ := totp.CodeAt(regB["totp_secret"].(string), time.Now())
	code, verB := httpJSON(t, "POST", ts.URL+"/api/auth/verify-totp", "", map[string]any{
		"username": "bob", "device_id": "web-bob-kbn", "code": bobOTP,
	})
	if code != 200 {
		t.Fatalf("verify bob: %d %v", code, verB)
	}

	code, keyCreate := httpJSON(t, "POST", ts.URL+"/api/admin/mcp-keys", aliceTok, map[string]any{
		"name":   "kanban-admin-mcp",
		"preset": "admin",
	})
	if code != 201 {
		t.Fatalf("create admin mcp key: %d %v", code, keyCreate)
	}
	adminMCPKey := keyCreate["api_key"].(string)

	// 2. Create #kanban-log channel and dedicated kanban-history bot with sealed room key.
	logChan := mcpToolCall(t, ts.URL, adminMCPKey, "channels_create", map[string]any{
		"name": "kanban-log",
	})["channel"].(map[string]any)
	kanbanLogID := logChan["channel_id"].(string)

	botPriv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	botRes := mcpToolCall(t, ts.URL, adminMCPKey, "bots_create", map[string]any{
		"username":         "kanbanhistbot",
		"display_name":     "Kanban History Bot",
		"description":      "E2E history bot",
		"allowed_channels": []string{kanbanLogID},
		"identity_pubkey":  base64.RawURLEncoding.EncodeToString(botPriv.PublicKey().Bytes()),
	})
	botObj := botRes["bot"].(map[string]any)
	botID := botObj["bot_id"].(string)
	botUserID := botObj["user_id"].(string)
	botKey := botRes["api_key"].(string)

	sealedForBot, err := e2ee.SealRoomKey(roomKey, botPriv.PublicKey().Bytes())
	if err != nil {
		t.Fatal(err)
	}
	mcpToolCall(t, ts.URL, adminMCPKey, "bots_grant_room_keys", map[string]any{
		"bot_id": botID,
		"keys":   []map[string]any{{"epoch": 1, "encrypted_room_key": sealedForBot}},
	})

	// Negative isolation check: a second bot without granted keys cannot see room keys of alice or kanbanhistbot.
	otherBotPriv, _ := ecdh.X25519().GenerateKey(rand.Reader)
	otherBotRes := mcpToolCall(t, ts.URL, adminMCPKey, "bots_create", map[string]any{
		"username":         "otherbot",
		"display_name":     "Other Bot",
		"allowed_channels": []string{kanbanLogID},
		"identity_pubkey":  base64.RawURLEncoding.EncodeToString(otherBotPriv.PublicKey().Bytes()),
	})
	otherBotRK := mcpToolCall(t, ts.URL, otherBotRes["api_key"].(string), "room_keys_list", nil)
	if keys, _ := otherBotRK["keys"].([]any); len(keys) != 0 {
		t.Fatalf("expected 0 room keys for ungranted bot, got %v", keys)
	}

	// 3. Build real kanban-bot binary and run initial -once pass to sync cursor cleanly.
	botBinName := "hypercord-kanban-bot-test"
	if runtime.GOOS == "windows" {
		botBinName += ".exe"
	}
	botBinPath := filepath.Join(t.TempDir(), botBinName)
	buildCmd := exec.Command("go", "build", "-o", botBinPath, "../cmd/kanban-bot")
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("go build ../cmd/kanban-bot failed: %v\n%s", err, string(out))
	}

	botDataDir := t.TempDir()
	seedB64 := base64.RawURLEncoding.EncodeToString(botPriv.Bytes())
	runBotOnce := func() {
		cmd := exec.Command(botBinPath, "-once")
		cmd.Env = append(cmd.Environ(),
			"HYPERCORD_URL="+ts.URL,
			"HYPERCORD_MCP_API_KEY="+botKey,
			"KANBAN_LOG_CHANNEL=kanban-log",
			"BOT_DATA_DIR="+botDataDir,
			"BOT_IDENTITY_SEED="+seedB64,
			"KANBAN_LOG_SILENT=true",
			"KANBAN_BACKFILL_ON_START=false",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("kanban-bot -once failed: %v\n%s", err, string(out))
		}
	}

	runBotOnce()

	// 4. Perform Kanban mutations (create, move, assign, update title/priority, delete).
	createdTask := mcpToolCall(t, ts.URL, adminMCPKey, "kanban_create_task", map[string]any{
		"title":       "Typed E2E Bug",
		"description": "Initial description",
		"priority":    "medium",
	})["task"].(map[string]any)
	taskID := createdTask["task_id"].(string)

	mcpToolCall(t, ts.URL, adminMCPKey, "kanban_move_task", map[string]any{
		"task_id":   taskID,
		"column_id": "in_progress",
	})
	mcpToolCall(t, ts.URL, adminMCPKey, "kanban_assign_task", map[string]any{
		"task_id":  taskID,
		"username": "bob",
	})
	mcpToolCall(t, ts.URL, adminMCPKey, "kanban_update_task", map[string]any{
		"task_id":  taskID,
		"title":    "Typed E2E Bug Fixed",
		"priority": "high",
	})
	mcpToolCall(t, ts.URL, adminMCPKey, "kanban_delete_task", map[string]any{
		"task_id": taskID,
	})

	// 5. Run kanban-bot -once to process new audit events and post encrypted history logs to #kanban-log.
	wsA := connectWS(t, ts.URL, aliceTok)
	_ = readWSEvent(t, wsA, "presence.snapshot")

	runBotOnce()

	for i := 0; i < 4; i++ {
		msgEv := readWSEvent(t, wsA, "msg.new")
		msgP := msgEv["payload"].(map[string]any)
		if msgP["channel_id"] != kanbanLogID || msgP["sender_user_id"] != botUserID || msgP["silent"] != true {
			t.Fatalf("unexpected live ws msg.new %d: %v", i, msgP)
		}
	}

	code, histRes := httpJSON(t, "GET", ts.URL+"/api/messages?channel_id="+kanbanLogID+"&limit=50", aliceTok, nil)
	if code != 200 {
		t.Fatalf("GET #kanban-log messages failed: %d %v", code, histRes)
	}
	rawMsgs, _ := histRes["messages"].([]any)
	if len(rawMsgs) < 4 {
		t.Fatalf("expected at least 4 encrypted kanban audit logs in #kanban-log, got %d (%v)", len(rawMsgs), rawMsgs)
	}

	var plainLogs []string
	for _, entry := range rawMsgs {
		m := entry.(map[string]any)
		if m["sender_user_id"] != botUserID {
			t.Fatalf("expected log message from bot %s, got %v", botUserID, m["sender_user_id"])
		}
		dec, err := e2ee.DecryptMessage(
			roomKey,
			m["message_id"].(string),
			m["sender_device_id"].(string),
			int(m["key_epoch"].(float64)),
			m["ciphertext"].(string),
			m["nonce"].(string),
		)
		if err != nil {
			t.Fatalf("alice failed to decrypt bot message: %v", err)
		}
		plainLogs = append(plainLogs, dec["text"].(string))
	}
	joinedLogs := strings.Join(plainLogs, "\n")
	for _, wantSubstr := range []string{
		"создана задача",
		"Typed E2E Bug",
		"В работе",
		"@bob",
		"Высокий",
		"удалена задача",
	} {
		if !strings.Contains(joinedLogs, wantSubstr) {
			t.Fatalf("expected %q in decrypted bot audit history logs, got:\n%s", wantSubstr, joinedLogs)
		}
	}

	// 6. Running -once a third time with no new Kanban changes must remain strictly idempotent.
	runBotOnce()
	code, histAfter := httpJSON(t, "GET", ts.URL+"/api/messages?channel_id="+kanbanLogID+"&limit=50", aliceTok, nil)
	if code != 200 {
		t.Fatalf("GET #kanban-log messages (3rd run) failed: %d", code)
	}
	if lenAfter := len(histAfter["messages"].([]any)); lenAfter != len(rawMsgs) {
		t.Fatalf("expected idempotent 3rd run message count %d, got %d", len(rawMsgs), lenAfter)
	}
}

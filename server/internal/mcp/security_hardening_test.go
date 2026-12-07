package mcp

import (
	"bytes"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"hypercord/server/internal/config"
	"hypercord/server/internal/e2ee"
	"hypercord/server/internal/store"
)

func TestMCPDistributedAuthFailuresDoNotLockoutValidKey(t *testing.T) {
	// HC-43: 130 distinct attacker IPs sending invalid keys must NOT block a valid key from another IP.
	env := newTestEnv(t, nil)
	createUser(t, env.store, "admin-1", "alice", "admin")
	_, validKey, err := env.srv.CreateMCPKeyForUser("admin-1", "admin-1", "valid", nil, "admin", nil, 0)
	if err != nil {
		t.Fatal(err)
	}

	for i := 0; i < 130; i++ {
		req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(rpcBody(t, i+1, "ping", nil)))
		req.RemoteAddr = fmt.Sprintf("198.51.100.%d:12345", (i%250)+1)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer bad-key-probe")
		rec := httptest.NewRecorder()
		env.srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("attacker IP #%d status=%d, want 401", i+1, rec.Code)
		}
	}

	// Legitimate client on a separate IP MUST still succeed with 200 OK!
	reqValid := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(rpcBody(t, 999, "ping", nil)))
	reqValid.RemoteAddr = "203.0.113.99:55555"
	reqValid.Header.Set("Content-Type", "application/json")
	reqValid.Header.Set("Authorization", "Bearer "+validKey)
	recValid := httptest.NewRecorder()
	env.srv.ServeHTTP(recValid, reqValid)
	if recValid.Code != http.StatusOK {
		t.Fatalf("valid key blocked after distributed bad attempts: status=%d body=%s", recValid.Code, recValid.Body.String())
	}
}

func TestMCPUsersGetPrivacyAndAdminDTO(t *testing.T) {
	// HC-44: non-admin cannot read disabled accounts or foreign device/TOTP metadata via users_get / users_list.
	env := newTestEnv(t, nil)
	createUser(t, env.store, "admin-1", "alice", "admin")
	createUser(t, env.store, "member-1", "bob", "member")
	createUser(t, env.store, "disabled-1", "charlie", "member")
	_ = env.store.DisableUser("disabled-1")

	_, adminKey, _ := env.srv.CreateMCPKeyForUser("admin-1", "admin-1", "adm", nil, "admin", nil, 0)
	_, memberKey, _ := env.srv.CreateMCPKeyForUser("admin-1", "member-1", "mem", []string{ScopeUsersRead}, "", nil, 0)

	// Member querying disabled user via users_get -> error (not found).
	recDis := callHTTP(t, env.srv, http.MethodPost, "/mcp", memberKey, toolCallBody(t, 1, "users_get", map[string]any{"user_id": "disabled-1"}), "")
	if _, isErr, _ := decodeToolResult(t, recDis); !isErr {
		t.Fatalf("member must not fetch disabled user via users_get: %s", recDis.Body.String())
	}

	// Member querying active admin via users_get -> public DTO ONLY (no devices, no totp_verified).
	recAdm := callHTTP(t, env.srv, http.MethodPost, "/mcp", memberKey, toolCallBody(t, 2, "users_get", map[string]any{"user_id": "admin-1"}), "")
	out, isErr, rpcErr := decodeToolResult(t, recAdm)
	if isErr || rpcErr != nil {
		t.Fatalf("member users_get active admin failed: %v %+v", isErr, rpcErr)
	}
	uMap := out["user"].(map[string]any)
	if _, hasDevices := uMap["devices"]; hasDevices {
		t.Fatalf("member users_get leaked foreign devices: %+v", uMap)
	}
	if _, hasTotp := uMap["totp_verified"]; hasTotp {
		t.Fatalf("member users_get leaked foreign totp_verified: %+v", uMap)
	}

	// Member querying own user OR admin querying any user gets full DTO including devices.
	recSelf := callHTTP(t, env.srv, http.MethodPost, "/mcp", memberKey, toolCallBody(t, 3, "users_get", map[string]any{"user_id": "member-1"}), "")
	selfOut, _, _ := decodeToolResult(t, recSelf)
	if _, hasDevices := selfOut["user"].(map[string]any)["devices"]; !hasDevices {
		t.Fatalf("self users_get should include own devices: %+v", selfOut)
	}
	recAdminGetDis := callHTTP(t, env.srv, http.MethodPost, "/mcp", adminKey, toolCallBody(t, 4, "users_get", map[string]any{"user_id": "disabled-1"}), "")
	if _, isErr, _ := decodeToolResult(t, recAdminGetDis); isErr {
		t.Fatalf("admin should be able to fetch disabled user: %s", recAdminGetDis.Body.String())
	}
}

func TestMCPBootstrapKeyEntropyAndAudit(t *testing.T) {
	// HC-45: low-entropy bootstrap keys rejected; high-entropy key audited & reported in mcp_keys_list.
	lowEntropy := strings.Repeat("a", 40)
	envBad := newTestEnv(t, func(c *config.Config) {
		c.MCPBootstrapKey = lowEntropy
	})
	if rec := callHTTP(t, envBad.srv, http.MethodPost, "/mcp", lowEntropy, rpcBody(t, 1, "ping", nil), ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("low-entropy bootstrap key must return 401, got %d", rec.Code)
	}

	goodBoot := "hc_breakglass_9f8e7d6c5b4a3210_ZyXwVuTs"
	envGood := newTestEnv(t, func(c *config.Config) {
		c.MCPBootstrapKey = goodBoot
	})
	createUser(t, envGood.store, "admin-1", "alice", "admin")
	recList := callHTTP(t, envGood.srv, http.MethodPost, "/mcp", goodBoot, toolCallBody(t, 2, "mcp_keys_list", nil), "")
	out, isErr, rpcErr := decodeToolResult(t, recList)
	if isErr || rpcErr != nil {
		t.Fatalf("high-entropy bootstrap mcp_keys_list failed: %v %+v", isErr, rpcErr)
	}
	if out["bootstrap_key_configured"] != true {
		t.Fatalf("expected bootstrap_key_configured=true, got %+v", out)
	}
	if !strings.Contains(envGood.logs.String(), "mcp.bootstrap_key_used") {
		t.Fatalf("expected audit log mcp.bootstrap_key_used, got logs: %s", envGood.logs.String())
	}
}

func TestMCPKeyExpiryValidation(t *testing.T) {
	// HC-46: reject expires_in_hours <= 0 or > MaxMCPKeyExpiryHours; omitted = non-expiring; positive = expires.
	env := newTestEnv(t, nil)
	createUser(t, env.store, "admin-1", "alice", "admin")
	_, adminKey, _ := env.srv.CreateMCPKeyForUser("admin-1", "admin-1", "adm", nil, "admin", nil, 0)

	for _, bad := range []int{-1, 0, MaxMCPKeyExpiryHours + 1} {
		rec := callHTTP(t, env.srv, http.MethodPost, "/mcp", adminKey, toolCallBody(t, 1, "mcp_keys_create", map[string]any{
			"name": "bad-exp", "preset": "readonly", "expires_in_hours": bad,
		}), "")
		if _, isErr, _ := decodeToolResult(t, rec); !isErr {
			t.Fatalf("expected expires_in_hours=%d to be rejected, got %s", bad, rec.Body.String())
		}
	}

	// Omitted expires_in_hours -> non-expiring (nil).
	recOmit := callHTTP(t, env.srv, http.MethodPost, "/mcp", adminKey, toolCallBody(t, 2, "mcp_keys_create", map[string]any{
		"name": "no-exp", "preset": "readonly",
	}), "")
	omitOut, isErr, _ := decodeToolResult(t, recOmit)
	if isErr || omitOut["key"].(map[string]any)["expires_at"] != nil {
		t.Fatalf("expected omitted expires_in_hours to succeed with nil expires_at, got %+v", omitOut)
	}

	// Valid expires_in_hours=24 -> non-nil expires_at.
	recValid := callHTTP(t, env.srv, http.MethodPost, "/mcp", adminKey, toolCallBody(t, 3, "mcp_keys_create", map[string]any{
		"name": "valid-exp", "preset": "readonly", "expires_in_hours": 24,
	}), "")
	validOut, isErr, _ := decodeToolResult(t, recValid)
	if isErr || validOut["key"].(map[string]any)["expires_at"] == nil {
		t.Fatalf("expected expires_in_hours=24 to set expires_at, got %+v", validOut)
	}
}

func TestMCPE2EERecipientValidationAndReadiness(t *testing.T) {
	// HC-47: reject granting room keys without real client E2EE pubkey; no fake server X25519 keys; accurate e2ee_ready.
	env := newTestEnv(t, nil)
	createUser(t, env.store, "admin-1", "alice", "admin")
	_ = env.store.SaveRoomKeys([]store.RoomKey{
		{Epoch: 1, UserID: "admin-1", EncryptedRoomKey: `{"v":1}`, GrantedBy: "admin-1", CreatedAt: 1},
	})
	_, adminKey, _ := env.srv.CreateMCPKeyForUser("admin-1", "admin-1", "adm", nil, "admin", nil, 0)

	// 1. MCP key without e2ee_pubkey: grant MUST fail, whoami MUST report e2ee_ready=false.
	noE2EEKeyRec, noE2EERaw, err := env.srv.CreateMCPKeyForUser("admin-1", "admin-1", "plain-key", AllScopes(), "", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	recGrantNoKey := callHTTP(t, env.srv, http.MethodPost, "/mcp", adminKey, toolCallBody(t, 1, "mcp_keys_grant_room_keys", map[string]any{
		"key_id": noE2EEKeyRec.KeyID,
		"keys":   []map[string]any{{"epoch": 1, "encrypted_room_key": `{"v":1}`}},
	}), "")
	if _, isErr, _ := decodeToolResult(t, recGrantNoKey); !isErr {
		t.Fatalf("granting room keys to MCP key without e2ee_pubkey must fail: %s", recGrantNoKey.Body.String())
	}
	recWhoNoKey := callHTTP(t, env.srv, http.MethodPost, "/mcp", noE2EERaw, toolCallBody(t, 2, "mcp_whoami", nil), "")
	whoOut, _, _ := decodeToolResult(t, recWhoNoKey)
	if whoOut["e2ee_ready"] != false {
		t.Fatalf("MCP key without e2ee_pubkey must report e2ee_ready=false, got %+v", whoOut)
	}

	// 2. Bot created WITHOUT identity_pubkey: no fake server key, grant rejected, e2ee_ready=false.
	botNoKey, botNoKeyRaw, err := env.srv.CreateBot("admin-1", CreateBotParams{Username: "plainbot"})
	if err != nil {
		t.Fatal(err)
	}
	if botNoKey.HasClientE2EEKey || len(botNoKey.IdentityPubkey) != 0 {
		t.Fatalf("bot without client key must have empty IdentityPubkey and HasClientE2EEKey=false, got len=%d flag=%v", len(botNoKey.IdentityPubkey), botNoKey.HasClientE2EEKey)
	}
	recBotGrantFail := callHTTP(t, env.srv, http.MethodPost, "/mcp", adminKey, toolCallBody(t, 3, "bots_grant_room_keys", map[string]any{
		"bot_id": botNoKey.BotID,
		"keys":   []map[string]any{{"epoch": 1, "encrypted_room_key": `{"v":1}`}},
	}), "")
	if _, isErr, _ := decodeToolResult(t, recBotGrantFail); !isErr {
		t.Fatalf("granting room keys to bot without client key must fail: %s", recBotGrantFail.Body.String())
	}
	recBotWhoFail := callHTTP(t, env.srv, http.MethodPost, "/mcp", botNoKeyRaw, toolCallBody(t, 4, "mcp_whoami", nil), "")
	botWhoOut, _, _ := decodeToolResult(t, recBotWhoFail)
	if botWhoOut["e2ee_ready"] != false {
		t.Fatalf("bot without client key must report e2ee_ready=false, got %+v", botWhoOut)
	}

	// 3. Register real client-generated X25519 key via bots_update -> grant succeeds, e2ee_ready=true, round-trip unseal succeeds!
	botPriv, _ := ecdh.X25519().GenerateKey(rand.Reader)
	botPubB64 := base64.RawURLEncoding.EncodeToString(botPriv.PublicKey().Bytes())
	recUpd := callHTTP(t, env.srv, http.MethodPost, "/mcp", adminKey, toolCallBody(t, 5, "bots_update", map[string]any{
		"bot_id": botNoKey.BotID, "identity_pubkey": botPubB64,
	}), "")
	if _, isErr, _ := decodeToolResult(t, recUpd); isErr {
		t.Fatalf("bots_update identity_pubkey failed: %s", recUpd.Body.String())
	}
	rkPlain := make([]byte, 32)
	_, _ = rand.Read(rkPlain)
	sealed, err := e2ee.SealRoomKey(rkPlain, botPriv.PublicKey().Bytes())
	if err != nil {
		t.Fatal(err)
	}
	recBotGrantOK := callHTTP(t, env.srv, http.MethodPost, "/mcp", adminKey, toolCallBody(t, 6, "bots_grant_room_keys", map[string]any{
		"bot_id": botNoKey.BotID,
		"keys":   []map[string]any{{"epoch": 1, "encrypted_room_key": sealed}},
	}), "")
	if _, isErr, _ := decodeToolResult(t, recBotGrantOK); isErr {
		t.Fatalf("bots_grant_room_keys with client key failed: %s", recBotGrantOK.Body.String())
	}
	recBotWhoOK := callHTTP(t, env.srv, http.MethodPost, "/mcp", botNoKeyRaw, toolCallBody(t, 7, "mcp_whoami", nil), "")
	botWhoOK, _, _ := decodeToolResult(t, recBotWhoOK)
	if botWhoOK["e2ee_ready"] != true {
		t.Fatalf("bot with client key + granted epoch must report e2ee_ready=true, got %+v", botWhoOK)
	}
	// Verify client can actually unseal the returned room key!
	recBotKeys := callHTTP(t, env.srv, http.MethodPost, "/mcp", botNoKeyRaw, toolCallBody(t, 8, "room_keys_list", nil), "")
	rkListOut, _, _ := decodeToolResult(t, recBotKeys)
	encRK := rkListOut["keys"].([]any)[0].(map[string]any)["encrypted_room_key"].(string)
	unsealed, err := e2ee.UnsealRoomKeyAny(encRK, botPriv.Bytes(), nil)
	if err != nil || !bytes.Equal(unsealed, rkPlain) {
		t.Fatalf("bot client failed to unseal granted room key: err=%v", err)
	}
}

func TestMCPChatListMessagesAfterSeqChannelScoped(t *testing.T) {
	// HC-48: busy activity in another channel must never cause chat_list_messages(after_seq) to miss messages.
	env := newTestEnv(t, nil)
	createUser(t, env.store, "admin-1", "alice", "admin")
	_ = env.store.CreateChannelWithACL(store.Channel{ChannelID: "noisy", Name: "noisy", CreatedBy: "admin-1", CreatedAt: 1})
	_ = env.store.CreateChannelWithACL(store.Channel{ChannelID: "target", Name: "target", CreatedBy: "admin-1", CreatedAt: 1})
	_, adminKey, _ := env.srv.CreateMCPKeyForUser("admin-1", "admin-1", "adm", nil, "admin", nil, 0)

	// Insert 4 messages in #noisy, then 3 messages in #target.
	for i := 0; i < 4; i++ {
		_, _, _ = env.store.InsertMessageForUser(store.Message{
			MessageID: fmt.Sprintf("noisy-%d", i), ChannelID: "noisy", SenderUserID: "admin-1", SenderDeviceID: "dev-1",
			KeyEpoch: 1, Ciphertext: "ct", Nonce: "nn", CreatedAt: int64(i + 1),
		}, "admin")
	}
	for i := 0; i < 3; i++ {
		_, _, _ = env.store.InsertMessageForUser(store.Message{
			MessageID: fmt.Sprintf("target-%d", i), ChannelID: "target", SenderUserID: "admin-1", SenderDeviceID: "dev-1",
			KeyEpoch: 1, Ciphertext: "ct", Nonce: "nn", CreatedAt: int64(i + 10),
		}, "admin")
	}

	// Page 1 with limit=2 from after_seq=0: MUST return target-0, target-1 and has_more=true (NOT empty!).
	rec1 := callHTTP(t, env.srv, http.MethodPost, "/mcp", adminKey, toolCallBody(t, 1, "chat_list_messages", map[string]any{
		"channel_id": "target", "after_seq": 0, "limit": 2,
	}), "")
	out1, isErr, _ := decodeToolResult(t, rec1)
	if isErr {
		t.Fatalf("page 1 failed: %+v", out1)
	}
	msgs1 := out1["messages"].([]any)
	if len(msgs1) != 2 || out1["has_more"] != true {
		t.Fatalf("expected 2 target messages and has_more=true, got len=%d has_more=%v", len(msgs1), out1["has_more"])
	}
	lastSeq := int64(msgs1[1].(map[string]any)["seq"].(float64))

	// Page 2 from lastSeq: MUST return target-2 and has_more=false.
	rec2 := callHTTP(t, env.srv, http.MethodPost, "/mcp", adminKey, toolCallBody(t, 2, "chat_list_messages", map[string]any{
		"channel_id": "target", "after_seq": lastSeq, "limit": 2,
	}), "")
	out2, isErr, _ := decodeToolResult(t, rec2)
	if isErr {
		t.Fatalf("page 2 failed: %+v", out2)
	}
	msgs2 := out2["messages"].([]any)
	if len(msgs2) != 1 || msgs2[0].(map[string]any)["message_id"] != "target-2" || out2["has_more"] != false {
		t.Fatalf("expected final message target-2 and has_more=false, got %+v", out2)
	}
}

func TestMCPSenderDeviceAttributionOwnership(t *testing.T) {
	// HC-49: member cannot forge another user's device_id; own active device or default MCP device succeeds.
	env := newTestEnv(t, nil)
	createUser(t, env.store, "admin-1", "alice", "admin")
	createUser(t, env.store, "member-1", "bob", "member")
	_ = env.store.UpsertDevice(store.Device{DeviceID: "dev-alice-1", UserID: "admin-1", DeviceName: "Alice Web", CreatedAt: 1, LastSeenAt: 1})
	_ = env.store.UpsertDevice(store.Device{DeviceID: "dev-bob-1", UserID: "member-1", DeviceName: "Bob Web", CreatedAt: 1, LastSeenAt: 1})
	_, bobKey, _ := env.srv.CreateMCPKeyForUser("admin-1", "member-1", "bob-chat", []string{ScopeChatWrite}, "", nil, 0)

	// Spoofing admin's device_id -> MUST be rejected!
	recSpoof := callHTTP(t, env.srv, http.MethodPost, "/mcp", bobKey, toolCallBody(t, 1, "chat_send_message", map[string]any{
		"channel_id": "general", "sender_device_id": "dev-alice-1", "ciphertext": "ct", "nonce": "nn",
	}), "")
	if _, isErr, _ := decodeToolResult(t, recSpoof); !isErr {
		t.Fatalf("spoofing another user's device_id must fail: %s", recSpoof.Body.String())
	}

	// Own active device_id -> succeeds.
	recOwnDev := callHTTP(t, env.srv, http.MethodPost, "/mcp", bobKey, toolCallBody(t, 2, "chat_send_message", map[string]any{
		"channel_id": "general", "sender_device_id": "dev-bob-1", "ciphertext": "ct", "nonce": "nn",
	}), "")
	if _, isErr, _ := decodeToolResult(t, recOwnDev); isErr {
		t.Fatalf("sending with own active device_id failed: %s", recOwnDev.Body.String())
	}

	// Omitted sender_device_id -> uses assigned mcp-<keyID> device cleanly.
	recDefault := callHTTP(t, env.srv, http.MethodPost, "/mcp", bobKey, toolCallBody(t, 3, "chat_send_message", map[string]any{
		"channel_id": "general", "ciphertext": "ct", "nonce": "nn",
	}), "")
	defOut, isErr, _ := decodeToolResult(t, recDefault)
	if isErr || !strings.HasPrefix(defOut["sender_device_id"].(string), "mcp-") {
		t.Fatalf("expected default mcp- device_id, got %+v (isErr=%v)", defOut, isErr)
	}

	// Bot attempting to override sender_device_id -> rejected!
	bot, botKey, err := env.srv.CreateBot("admin-1", CreateBotParams{Username: "devbot"})
	if err != nil {
		t.Fatal(err)
	}
	recBotSpoof := callHTTP(t, env.srv, http.MethodPost, "/mcp", botKey, toolCallBody(t, 4, "chat_send_message", map[string]any{
		"channel_id": "general", "sender_device_id": "dev-alice-1", "ciphertext": "ct", "nonce": "nn",
	}), "")
	if _, isErr, _ := decodeToolResult(t, recBotSpoof); !isErr {
		t.Fatalf("bot spoofing device_id must fail: %s", recBotSpoof.Body.String())
	}
	// Ensure valid bot send uses bot-<botID> cleanly.
	recBotOK := callHTTP(t, env.srv, http.MethodPost, "/mcp", botKey, toolCallBody(t, 5, "chat_send_message", map[string]any{
		"channel_id": "general", "ciphertext": "ct", "nonce": "nn",
	}), "")
	botOut, isErr, _ := decodeToolResult(t, recBotOK)
	if isErr || botOut["sender_device_id"] != "bot-"+bot.BotID {
		t.Fatalf("expected bot-<botID>, got %+v (isErr=%v)", botOut, isErr)
	}
}

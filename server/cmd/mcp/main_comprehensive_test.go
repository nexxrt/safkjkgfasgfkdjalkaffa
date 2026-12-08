package main

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"hypercord/server/internal/e2ee"
)

func TestMCPStdioBridgeRetryEmptyGrantFailClosedEditAndV3Decrypt(t *testing.T) {
	idPriv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	roomKey := make([]byte, e2ee.KeySize)
	_, _ = rand.Read(roomKey)
	sealedV1, err := e2ee.SealRoomKey(roomKey, idPriv.PublicKey().Bytes())
	if err != nil {
		t.Fatal(err)
	}

	var keysGranted atomic.Bool
	var allowGetMsg atomic.Bool

	// Prepare a CNSA 2.0 v3 AES-256-GCM message for chat_list_messages decryption test.
	v3CT, v3Nonce, err := e2ee.EncryptMessageV3(roomKey, "m-v3-1", "dev-web", 2, map[string]any{"text": "Hello CNSA v3"})
	if err != nil {
		t.Fatal(err)
	}

	mockSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var rpc struct {
			ID     any `json:"id"`
			Method string
			Params struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			} `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&rpc)

		replyTool := func(payload any, isErr bool) {
			txt, _ := json.Marshal(payload)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0", "id": rpc.ID,
				"result": map[string]any{
					"isError": isErr,
					"content": []map[string]any{{"type": "text", "text": string(txt)}},
				},
			})
		}

		switch rpc.Params.Name {
		case "room_keys_list":
			if !keysGranted.Load() {
				replyTool(map[string]any{"device_id": "mcp-1", "keys": []any{}}, false)
				return
			}
			replyTool(map[string]any{
				"device_id": "mcp-1",
				"keys":      []map[string]any{{"epoch": 2, "encrypted_room_key": sealedV1}},
			}, false)
		case "chat_get_message":
			if !allowGetMsg.Load() {
				replyTool(map[string]any{"error": "forbidden: missing chat:read"}, true)
				return
			}
			replyTool(map[string]any{
				"message": map[string]any{
					"message_id":       "m-edit-1",
					"key_epoch":        2,
					"sender_device_id": "dev-orig",
				},
			}, false)
		case "chat_list_messages":
			replyTool(map[string]any{
				"messages": []map[string]any{{
					"message_id":       "m-v3-1",
					"sender_device_id": "dev-web",
					"key_epoch":        2,
					"ciphertext":       v3CT,
					"nonce":            v3Nonce,
				}},
			}, false)
		default:
			replyTool(map[string]any{"ok": true}, false)
		}
	}))
	defer mockSrv.Close()

	b := newBridge(bridgeConfig{
		BaseURL:      mockSrv.URL,
		APIKey:       "hcmcp_test_auth",
		IdentityPriv: idPriv.Bytes(),
	})

	// 1. Before admin grants keys, getLatestRoomKey fails cleanly AND does NOT set keysLoaded=true permanently!
	if _, _, _, err := b.getLatestRoomKey(); err == nil {
		t.Fatal("expected error before room keys are granted")
	}
	// Admin grants keys now -> bridge MUST recover automatically without restart!
	keysGranted.Store(true)
	rk, ep, devID, err := b.getLatestRoomKey()
	if err != nil || ep != 2 || devID != "mcp-1" || len(rk) != e2ee.KeySize {
		t.Fatalf("bridge stayed bricked after keys were granted: ep=%d dev=%q err=%v", ep, devID, err)
	}

	// 2. chat_edit_message MUST fail closed when chat_get_message fails (prevents AAD corruption!).
	allowGetMsg.Store(false)
	editArgs := map[string]any{"message_id": "m-edit-1", "text": "edited text"}
	if err := b.encryptToolArguments("chat_edit_message", editArgs); err == nil {
		t.Fatal("chat_edit_message MUST fail closed when chat_get_message returns error")
	}

	// Once chat_get_message succeeds, edit encrypts with original (epoch=2, sender_device_id="dev-orig").
	allowGetMsg.Store(true)
	editArgs2 := map[string]any{"message_id": "m-edit-1", "text": "edited safely"}
	if err := b.encryptToolArguments("chat_edit_message", editArgs2); err != nil {
		t.Fatalf("chat_edit_message failed: %v", err)
	}
	plain, err := e2ee.DecryptMessageAny(roomKey, "m-edit-1", "dev-orig", 2, editArgs2["ciphertext"].(string), editArgs2["nonce"].(string))
	if err != nil || plain["text"] != "edited safely" {
		t.Fatalf("edited ciphertext did not match original AAD: plain=%v err=%v", plain, err)
	}

	// 3. Decrypting CNSA 2.0 v3 (12B nonce AES-256-GCM) message in chat_list_messages works seamlessly!
	listReq := []byte(`{"jsonrpc":"2.0","id":10,"method":"tools/call","params":{"name":"chat_list_messages","arguments":{"channel":"general"}}}`)
	respBytes, hasResp := b.handleLine(listReq)
	if !hasResp || !strings.Contains(string(respBytes), "Hello CNSA v3") {
		t.Fatalf("expected v3 AES-256-GCM message to decrypt in bridge, got: %s", string(respBytes))
	}

	// 4. parseCompositeKey rejects malformed keys and accepts valid hcmcp2_<id>_<secret>.<seed32>.
	for _, bad := range []string{"hcmcp2_abc.", "hcmcp2_abc.short", "hcmcp_abc.short"} {
		if _, _, err := parseCompositeKey(bad); err == nil {
			t.Fatalf("expected malformed composite key %q to fail", bad)
		}
	}
	validSeed := make([]byte, e2ee.KeySize)
	_, _ = rand.Read(validSeed)
	authPart, seedOut, err := parseCompositeKey("hcmcp2_id1_sec1." + base64.RawURLEncoding.EncodeToString(validSeed))
	if err != nil || authPart != "hcmcp_id1_sec1" || len(seedOut) != e2ee.KeySize {
		t.Fatalf("valid composite key parse failed: auth=%q seedLen=%d err=%v", authPart, len(seedOut), err)
	}
}

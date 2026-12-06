package main

import (
	"bytes"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"hypercord/server/internal/e2ee"
)

func TestBridgeStdioJSONRPCErrorsAndAuthHeader(t *testing.T) {
	var seenAuth string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/mcp" || r.Method != http.MethodPost {
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		seenAuth = r.Header.Get("Authorization")
		body, _ := io.ReadAll(r.Body)
		var req map[string]any
		_ = json.Unmarshal(body, &req)
		if req["method"] == "notifications/initialized" {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"jsonrpc": "2.0",
			"id":      req["id"],
			"result":  map[string]any{"ok": true},
		})
	}))
	defer ts.Close()

	b := newBridge(bridgeConfig{
		BaseURL:   ts.URL,
		APIKey:    "hcmcp_testpref_secretvalue",
		RoomEpoch: 1,
		DeviceID:  "mcp-dev-1",
	})

	input := strings.Join([]string{
		`{invalid-json`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := b.serveStdio(strings.NewReader(input), &out); err != nil {
		t.Fatalf("serveStdio: %v", err)
	}
	if seenAuth != "Bearer hcmcp_testpref_secretvalue" {
		t.Fatalf("Authorization header = %q", seenAuth)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 stdout lines (parse error + tools/list, none for notification), got %d: %q", len(lines), out.String())
	}
	var errResp map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &errResp); err != nil {
		t.Fatal(err)
	}
	if errObj, _ := errResp["error"].(map[string]any); errObj == nil || int(errObj["code"].(float64)) != -32700 {
		t.Fatalf("expected -32700 parse error on line 1, got %s", lines[0])
	}
}

func TestBridgeClientSideE2EEEncryptAndDecrypt(t *testing.T) {
	roomKey := make([]byte, e2ee.KeySize)
	if _, err := rand.Read(roomKey); err != nil {
		t.Fatal(err)
	}

	var storedMsg map[string]any
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct {
			ID     any            `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		_ = json.Unmarshal(body, &req)
		args, _ := req.Params["arguments"].(map[string]any)
		toolName, _ := req.Params["name"].(string)

		w.Header().Set("Content-Type", "application/json")
		switch toolName {
		case "chat_send_message":
			if _, leaked := args["plaintext"]; leaked {
				t.Fatalf("plaintext leaked to server!")
			}
			if _, leaked := args["text"]; leaked {
				t.Fatalf("text leaked to server!")
			}
			storedMsg = map[string]any{
				"seq":              1,
				"message_id":       args["message_id"],
				"channel_id":       "general",
				"sender_user_id":   "u-1",
				"sender_device_id": args["sender_device_id"],
				"key_epoch":        args["key_epoch"],
				"ciphertext":       args["ciphertext"],
				"nonce":            args["nonce"],
			}
			resText, _ := json.Marshal(map[string]any{"message_id": args["message_id"], "seq": 1, "inserted": true})
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0", "id": req.ID,
				"result": map[string]any{"content": []map[string]any{{"type": "text", "text": string(resText)}}},
			})
		case "chat_list_messages":
			resText, _ := json.Marshal(map[string]any{"channel_id": "general", "messages": []any{storedMsg}})
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0", "id": req.ID,
				"result": map[string]any{"content": []map[string]any{{"type": "text", "text": string(resText)}}},
			})
		}
	}))
	defer ts.Close()

	t.Setenv("HYPERCORD_URL", ts.URL)
	t.Setenv("HYPERCORD_MCP_KEY", strings.Repeat("a", 16))
	t.Setenv("HYPERCORD_ROOM_KEY", base64.RawURLEncoding.EncodeToString(roomKey))
	t.Setenv("HYPERCORD_ROOM_EPOCH", "1")
	t.Setenv("HYPERCORD_DEVICE_ID", "mcp-client-1")

	cfg, err := loadConfigFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	b := newBridge(cfg)

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"chat_send_message","arguments":{"channel_id":"general","plaintext":"Zero-knowledge secret message"}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"chat_list_messages","arguments":{"channel_id":"general"}}}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := b.serveStdio(strings.NewReader(input), &out); err != nil {
		t.Fatal(err)
	}
	if storedMsg["ciphertext"] == "" || strings.Contains(storedMsg["ciphertext"].(string), "Zero-knowledge") {
		t.Fatalf("server did not receive valid ciphertext: %+v", storedMsg)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 output lines, got %d", len(lines))
	}
	var listResp struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[1]), &listResp); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(listResp.Result.Content[0].Text, "Zero-knowledge secret message") {
		t.Fatalf("expected locally decrypted message in chat_list_messages output, got: %s", listResp.Result.Content[0].Text)
	}
}

func TestBridgeCompositeKeyMultiEpochEditAndSchemaRewrite(t *testing.T) {
	priv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pubBytes := priv.PublicKey().Bytes()

	rk1 := make([]byte, e2ee.KeySize)
	rk2 := make([]byte, e2ee.KeySize)
	_, _ = rand.Read(rk1)
	_, _ = rand.Read(rk2)

	sealed1, err := e2ee.SealRoomKey(rk1, pubBytes)
	if err != nil {
		t.Fatal(err)
	}
	sealed2, err := e2ee.SealRoomKey(rk2, pubBytes)
	if err != nil {
		t.Fatal(err)
	}

	ctOld, nonceOld, err := e2ee.EncryptMessage(rk1, "msg-epoch1", "mcp-key-123", 1, map[string]any{"text": "Old epoch 1 message"})
	if err != nil {
		t.Fatal(err)
	}
	storedOld := map[string]any{
		"seq":              1,
		"message_id":       "msg-epoch1",
		"channel_id":       "general",
		"sender_user_id":   "u-1",
		"sender_device_id": "mcp-key-123",
		"key_epoch":        1,
		"ciphertext":       ctOld,
		"nonce":            nonceOld,
	}

	seedB64 := base64.RawURLEncoding.EncodeToString(priv.Bytes())
	compositeKey := "hcmcp2_abcd1234_supersecretauth." + seedB64

	var editedCT, editedNonce string
	var sentEpoch int
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authHdr := r.Header.Get("Authorization")
		if strings.Contains(authHdr, seedB64) || strings.Contains(authHdr, "hcmcp2_") {
			t.Fatalf("CRITICAL: E2EE seed leaked in HTTP Authorization header: %q", authHdr)
		}
		if authHdr != "Bearer hcmcp_abcd1234_supersecretauth" {
			t.Fatalf("unexpected Authorization header: %q", authHdr)
		}
		body, _ := io.ReadAll(r.Body)
		var req struct {
			ID     any            `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		_ = json.Unmarshal(body, &req)
		w.Header().Set("Content-Type", "application/json")

		if req.Method == "tools/list" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result": map[string]any{
					"tools": []map[string]any{
						{
							"name":        "chat_send_message",
							"description": "raw",
							"inputSchema": map[string]any{
								"type":       "object",
								"required":   []string{"ciphertext", "nonce"},
								"properties": map[string]any{"ciphertext": map[string]any{"type": "string"}, "nonce": map[string]any{"type": "string"}},
							},
						},
					},
				},
			})
			return
		}

		toolName, _ := req.Params["name"].(string)
		args, _ := req.Params["arguments"].(map[string]any)
		encodeText := func(v any) {
			b, _ := json.Marshal(v)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0", "id": req.ID,
				"result": map[string]any{"content": []map[string]any{{"type": "text", "text": string(b)}}},
			})
		}

		switch toolName {
		case "room_keys_list":
			encodeText(map[string]any{
				"user_id":   "u-1",
				"device_id": "mcp-key-123",
				"keys": []map[string]any{
					{"epoch": 1, "encrypted_room_key": sealed1},
					{"epoch": 2, "encrypted_room_key": sealed2},
				},
			})
		case "chat_send_message":
			sentEpoch = int(args["key_epoch"].(float64))
			plain, decErr := e2ee.DecryptMessage(rk2, args["message_id"].(string), args["sender_device_id"].(string), sentEpoch, args["ciphertext"].(string), args["nonce"].(string))
			if decErr != nil || plain["text"] != "Latest epoch message" {
				t.Fatalf("failed to decrypt epoch 2 message: err=%v plain=%v", decErr, plain)
			}
			encodeText(map[string]any{"message_id": args["message_id"], "seq": 2, "inserted": true})
		case "chat_get_message":
			encodeText(map[string]any{"message": storedOld})
		case "chat_edit_message":
			editedCT = args["ciphertext"].(string)
			editedNonce = args["nonce"].(string)
			encodeText(map[string]any{"ok": true, "message_id": args["message_id"]})
		case "chat_list_messages":
			ct2, n2, _ := e2ee.EncryptMessage(rk2, "msg-epoch2", "mcp-key-123", 2, map[string]any{"text": "New epoch 2 message"})
			encodeText(map[string]any{
				"channel_id": "general",
				"messages": []any{
					storedOld,
					map[string]any{
						"seq": 2, "message_id": "msg-epoch2", "channel_id": "general",
						"sender_user_id": "u-1", "sender_device_id": "mcp-key-123",
						"key_epoch": 2, "ciphertext": ct2, "nonce": n2,
					},
				},
			})
		}
	}))
	defer ts.Close()

	// Verify UI-emitted env var HYPERCORD_MCP_API_KEY and trailing /mcp URL both work!
	t.Setenv("HYPERCORD_URL", ts.URL+"/mcp")
	t.Setenv("HYPERCORD_MCP_KEY", "")
	t.Setenv("HYPERCORD_MCP_API_KEY", compositeKey)
	t.Setenv("HYPERCORD_ROOM_KEY", "")
	t.Setenv("HYPERCORD_ROOM_EPOCH", "")
	t.Setenv("HYPERCORD_DEVICE_ID", "")

	cfg, err := loadConfigFromEnv()
	if err != nil {
		t.Fatalf("loadConfigFromEnv: %v", err)
	}
	b := newBridge(cfg)

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"chat_send_message","arguments":{"channel":"#general","text":"Latest epoch message"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"chat_edit_message","arguments":{"message_id":"msg-epoch1","text":"Edited epoch 1 text"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"chat_list_messages","arguments":{"channel":"general"}}}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := b.serveStdio(strings.NewReader(input), &out); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 4 {
		t.Fatalf("expected 4 responses, got %d: %s", len(lines), out.String())
	}
	if !strings.Contains(lines[0], `"required":["text"]`) {
		t.Fatalf("expected rewritten tools/list requiring text, got: %s", lines[0])
	}
	if sentEpoch != 2 {
		t.Fatalf("expected send to automatically select latest epoch 2, got %d", sentEpoch)
	}
	// Verify edit encrypted with ORIGINAL epoch 1 + original device AAD!
	editedPlain, err := e2ee.DecryptMessage(rk1, "msg-epoch1", "mcp-key-123", 1, editedCT, editedNonce)
	if err != nil || editedPlain["text"] != "Edited epoch 1 text" {
		t.Fatalf("expected edit to preserve epoch 1 AAD, err=%v plain=%v", err, editedPlain)
	}
	// Verify multi-epoch decryption decrypted BOTH epoch 1 and epoch 2 messages!
	if !strings.Contains(lines[3], "Old epoch 1 message") || !strings.Contains(lines[3], "New epoch 2 message") {
		t.Fatalf("expected both epoch 1 and epoch 2 messages decrypted, got: %s", lines[3])
	}
}

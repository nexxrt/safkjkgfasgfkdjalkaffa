package main

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"hypercord/server/internal/e2ee"
	"hypercord/server/internal/mcp"
)

const (
	maxStdioLineBytes   = 1 << 20
	maxHTTPResponseSize = 2 << 20
)

type bridgeConfig struct {
	BaseURL      string
	APIKey       string
	IdentityPriv []byte // Local-only X25519 32-byte private key extracted from hcmcp2_<id>_<secret>.<seed>
	RoomKey      []byte // Optional legacy single static room key
	RoomEpoch    int
	DeviceID     string
}

// parseCompositeKey splits a local Zero-Knowledge composite key
// (`hcmcp2_<id>_<secret>.<x25519_seed_b64u>`) into the HTTP auth token
// (`hcmcp_<id>_<secret>`) and the local-only 32-byte X25519 private seed.
// Plain keys (`hcmcp_...` or bootstrap keys) are returned unchanged with nil seed.
func parseCompositeKey(raw string) (authKey string, identityPriv []byte, err error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil, nil
	}
	if strings.HasPrefix(trimmed, "hcmcp2_") {
		dot := strings.IndexByte(trimmed, '.')
		if dot <= len("hcmcp2_") || dot == len(trimmed)-1 {
			return "", nil, errors.New("invalid hcmcp2 composite key format (expected hcmcp2_<id>_<secret>.<x25519_seed>)")
		}
		authPart := "hcmcp_" + trimmed[len("hcmcp2_"):dot]
		seedB64 := trimmed[dot+1:]
		seed, decErr := decodeB64(seedB64)
		if decErr != nil || len(seed) != e2ee.KeySize {
			return "", nil, errors.New("invalid hcmcp2 composite key: E2EE seed must decode to 32 bytes")
		}
		return authPart, seed, nil
	}
	if strings.HasPrefix(trimmed, "hcmcp_") && strings.Contains(trimmed, ".") {
		dot := strings.IndexByte(trimmed, '.')
		authPart := trimmed[:dot]
		seedB64 := trimmed[dot+1:]
		seed, decErr := decodeB64(seedB64)
		if decErr != nil || len(seed) != e2ee.KeySize {
			return "", nil, errors.New("invalid composite key: E2EE seed must decode to 32 bytes")
		}
		return authPart, seed, nil
	}
	return trimmed, nil, nil
}

func loadConfigFromEnv() (bridgeConfig, error) {
	return loadConfig(os.Getenv("HYPERCORD_URL"), "")
}

func loadConfig(rawURL, rawKeyOverride string) (bridgeConfig, error) {
	base := strings.TrimRight(strings.TrimSpace(rawURL), "/")
	if base == "" {
		base = strings.TrimRight(strings.TrimSpace(os.Getenv("HYPERCORD_URL")), "/")
	}
	if base == "" {
		base = "http://127.0.0.1:8080"
	}
	// Strip trailing /mcp if user pasted full MCP endpoint URL directly.
	base = strings.TrimSuffix(base, "/mcp")
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return bridgeConfig{}, fmt.Errorf("invalid HYPERCORD_URL %q", base)
	}

	rawKey := strings.TrimSpace(rawKeyOverride)
	if rawKey == "" {
		rawKey = strings.TrimSpace(os.Getenv("HYPERCORD_MCP_KEY"))
	}
	if rawKey == "" {
		rawKey = strings.TrimSpace(os.Getenv("HYPERCORD_MCP_API_KEY"))
	}
	if rawKey == "" {
		rawKey = strings.TrimSpace(os.Getenv("HYPERCORD_TOKEN"))
	}

	authKey, identityPriv, err := parseCompositeKey(rawKey)
	if err != nil {
		return bridgeConfig{}, err
	}

	if len(identityPriv) == 0 {
		if rawSeed := strings.TrimSpace(os.Getenv("HYPERCORD_IDENTITY_SEED")); rawSeed != "" {
			seed, decErr := decodeB64(rawSeed)
			if decErr != nil || len(seed) != e2ee.KeySize {
				return bridgeConfig{}, errors.New("HYPERCORD_IDENTITY_SEED must decode to 32 bytes")
			}
			identityPriv = seed
		}
	}

	var roomKey []byte
	if rawRK := strings.TrimSpace(os.Getenv("HYPERCORD_ROOM_KEY")); rawRK != "" {
		rk, err := decodeB64(rawRK)
		if err != nil || len(rk) != e2ee.KeySize {
			return bridgeConfig{}, errors.New("HYPERCORD_ROOM_KEY must decode to 32 bytes")
		}
		roomKey = rk
	}

	epoch := 1
	if rawEp := strings.TrimSpace(os.Getenv("HYPERCORD_ROOM_EPOCH")); rawEp != "" {
		n, err := strconv.Atoi(rawEp)
		if err != nil || n < 1 {
			return bridgeConfig{}, errors.New("HYPERCORD_ROOM_EPOCH must be a positive integer")
		}
		epoch = n
	}

	devID := strings.TrimSpace(os.Getenv("HYPERCORD_DEVICE_ID"))

	return bridgeConfig{
		BaseURL:      base,
		APIKey:       authKey,
		IdentityPriv: identityPriv,
		RoomKey:      roomKey,
		RoomEpoch:    epoch,
		DeviceID:     devID,
	}, nil
}

type bridge struct {
	cfg    bridgeConfig
	client *http.Client

	mu            sync.Mutex
	roomKeys      map[int][]byte
	latestEpoch   int
	actorDeviceID string
	keysLoaded    bool
}

func newBridge(cfg bridgeConfig) *bridge {
	if cfg.RoomEpoch < 1 {
		cfg.RoomEpoch = 1
	}
	b := &bridge{
		cfg: cfg,
		client: &http.Client{
			Timeout: 15 * time.Second,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		roomKeys:      make(map[int][]byte),
		actorDeviceID: cfg.DeviceID,
	}
	if len(cfg.RoomKey) == e2ee.KeySize {
		rk := make([]byte, e2ee.KeySize)
		copy(rk, cfg.RoomKey)
		b.roomKeys[cfg.RoomEpoch] = rk
		b.latestEpoch = cfg.RoomEpoch
		b.keysLoaded = len(cfg.IdentityPriv) != e2ee.KeySize
	}
	return b
}

func (b *bridge) hasLocalE2EE() bool {
	return len(b.cfg.IdentityPriv) == e2ee.KeySize || len(b.cfg.RoomKey) == e2ee.KeySize
}

func (b *bridge) forwardRPC(rawReq []byte) ([]byte, int, error) {
	if b.cfg.APIKey == "" {
		return nil, http.StatusUnauthorized, errors.New("HYPERCORD_MCP_KEY (or HYPERCORD_MCP_API_KEY) is not configured")
	}
	req, err := http.NewRequest(http.MethodPost, b.cfg.BaseURL+"/mcp", bytes.NewReader(rawReq))
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+b.cfg.APIKey)

	resp, err := b.client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxHTTPResponseSize+1))
	if err != nil {
		return nil, resp.StatusCode, fmt.Errorf("read response: %w", err)
	}
	if len(body) > maxHTTPResponseSize {
		return nil, resp.StatusCode, errors.New("mcp server response exceeds 2 MiB limit")
	}
	if resp.StatusCode >= 400 {
		return body, resp.StatusCode, fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return body, resp.StatusCode, nil
}

func (b *bridge) callToolInternal(name string, args map[string]any) (map[string]any, error) {
	if args == nil {
		args = map[string]any{}
	}
	rawReq, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      "internal-" + uuid.NewString()[:8],
		"method":  "tools/call",
		"params": map[string]any{
			"name":      name,
			"arguments": args,
		},
	})
	if err != nil {
		return nil, err
	}
	respBytes, _, err := b.forwardRPC(rawReq)
	if err != nil {
		return nil, err
	}
	var rpcResp struct {
		Result struct {
			IsError bool `json:"isError,omitempty"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
		Error *mcp.RPCError `json:"error,omitempty"`
	}
	if err := json.Unmarshal(respBytes, &rpcResp); err != nil {
		return nil, err
	}
	if rpcResp.Error != nil {
		return nil, fmt.Errorf("mcp rpc error %d: %s", rpcResp.Error.Code, rpcResp.Error.Message)
	}
	if rpcResp.Result.IsError {
		msg := "tool error"
		if len(rpcResp.Result.Content) > 0 {
			msg = rpcResp.Result.Content[0].Text
		}
		return nil, errors.New(msg)
	}
	if len(rpcResp.Result.Content) == 0 {
		return map[string]any{}, nil
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(rpcResp.Result.Content[0].Text), &payload); err != nil {
		return nil, err
	}
	return payload, nil
}

// refreshRoomKeys fetches all sealed room-key epochs via room_keys_list and unseals them locally.
func (b *bridge) refreshRoomKeys() error {
	if len(b.cfg.IdentityPriv) != e2ee.KeySize {
		return nil
	}
	payload, err := b.callToolInternal("room_keys_list", nil)
	if err != nil {
		return err
	}
	devID, _ := payload["device_id"].(string)
	rawKeys, _ := payload["keys"].([]any)

	b.mu.Lock()
	defer b.mu.Unlock()
	if b.actorDeviceID == "" && devID != "" {
		b.actorDeviceID = devID
	}
	unsealed := 0
	for _, item := range rawKeys {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		epF, ok := m["epoch"].(float64)
		if !ok || int(epF) < 1 {
			continue
		}
		ep := int(epF)
		// Defense-in-depth: never overwrite an already-unsealed room-key epoch in memory.
		if _, exists := b.roomKeys[ep]; exists {
			unsealed++
			if ep > b.latestEpoch {
				b.latestEpoch = ep
			}
			continue
		}
		encKey, _ := m["encrypted_room_key"].(string)
		if encKey == "" {
			continue
		}
		rk, unsealErr := e2ee.UnsealRoomKeyAny(encKey, b.cfg.IdentityPriv, nil)
		if unsealErr != nil {
			continue
		}
		b.roomKeys[ep] = rk
		unsealed++
		if ep > b.latestEpoch {
			b.latestEpoch = ep
		}
	}
	if unsealed > 0 {
		b.keysLoaded = true
	}
	return nil
}

func (b *bridge) ensureRoomKeys() error {
	b.mu.Lock()
	loaded := b.keysLoaded
	b.mu.Unlock()
	if loaded {
		return nil
	}
	return b.refreshRoomKeys()
}

func (b *bridge) getRoomKeyForEpoch(epoch int) ([]byte, bool) {
	b.mu.Lock()
	rk, ok := b.roomKeys[epoch]
	b.mu.Unlock()
	if ok {
		return rk, true
	}
	if len(b.cfg.IdentityPriv) == e2ee.KeySize {
		if err := b.refreshRoomKeys(); err == nil {
			b.mu.Lock()
			rk, ok = b.roomKeys[epoch]
			b.mu.Unlock()
			return rk, ok
		}
	}
	return nil, false
}

func (b *bridge) getLatestRoomKey() ([]byte, int, string, error) {
	if err := b.ensureRoomKeys(); err != nil {
		return nil, 0, "", fmt.Errorf("failed to load E2EE room keys: %w", err)
	}
	b.mu.Lock()
	rk, ok := b.roomKeys[b.latestEpoch]
	epoch := b.latestEpoch
	devID := b.actorDeviceID
	b.mu.Unlock()
	if !ok || len(rk) != e2ee.KeySize {
		return nil, 0, "", errors.New("no unsealed E2EE room keys available for this key (grant room keys in HyperCord Admin UI)")
	}
	if devID == "" {
		if whoami, wErr := b.callToolInternal("mcp_whoami", nil); wErr == nil {
			if srvDev, _ := whoami["device_id"].(string); srvDev != "" {
				devID = srvDev
				b.mu.Lock()
				b.actorDeviceID = devID
				b.mu.Unlock()
			}
		}
	}
	if devID == "" {
		devID = "mcp-stdio"
	}
	return rk, epoch, devID, nil
}

func (b *bridge) handleLine(line []byte) ([]byte, bool) {
	req, rpcErr := mcp.ParseRPCRequest(line)
	if rpcErr != nil {
		out, _ := json.Marshal(mcp.Response{
			JSONRPC: "2.0",
			ID:      json.RawMessage("null"),
			Error:   rpcErr,
		})
		return out, true
	}
	if req.JSONRPC != "2.0" || strings.TrimSpace(req.Method) == "" {
		out, _ := json.Marshal(mcp.Response{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &mcp.RPCError{Code: -32600, Message: "invalid jsonrpc request"},
		})
		return out, true
	}

	isToolsCall := req.Method == "tools/call"
	toolName := ""
	forwardPayload := line

	if isToolsCall && b.hasLocalE2EE() {
		var p struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err == nil {
			toolName = p.Name
			if p.Arguments == nil {
				p.Arguments = map[string]any{}
			}
			if err := b.encryptToolArguments(p.Name, p.Arguments); err != nil {
				out, _ := json.Marshal(mcp.Response{
					JSONRPC: "2.0",
					ID:      req.ID,
					Result: map[string]any{
						"isError": true,
						"content": []map[string]any{{"type": "text", "text": err.Error()}},
					},
				})
				return out, true
			}
			newParams, _ := json.Marshal(p)
			req.Params = newParams
			forwardPayload, _ = json.Marshal(req)
		}
	}

	respBytes, status, err := b.forwardRPC(forwardPayload)
	if err != nil {
		if len(req.ID) == 0 || req.Method == "notifications/initialized" {
			return nil, false
		}
		code := -32000
		if status == http.StatusUnauthorized || status == http.StatusForbidden {
			code = -32001
		}
		out, _ := json.Marshal(mcp.Response{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &mcp.RPCError{Code: code, Message: err.Error()},
		})
		return out, true
	}
	if status == http.StatusAccepted || len(bytes.TrimSpace(respBytes)) == 0 {
		return nil, false
	}

	if req.Method == "tools/list" && b.hasLocalE2EE() {
		if rewritten, ok := b.rewriteToolsList(respBytes); ok {
			return rewritten, true
		}
	}

	if isToolsCall && b.hasLocalE2EE() {
		switch toolName {
		case "chat_list_messages":
			if decorated, ok := b.decryptListedMessages(respBytes); ok {
				return decorated, true
			}
		case "chat_get_message":
			if decorated, ok := b.decryptSingleMessage(respBytes); ok {
				return decorated, true
			}
		}
	}
	return bytes.TrimSpace(respBytes), true
}

func (b *bridge) rewriteToolsList(rawResp []byte) ([]byte, bool) {
	var rpcResp map[string]any
	if err := json.Unmarshal(rawResp, &rpcResp); err != nil {
		return nil, false
	}
	res, ok := rpcResp["result"].(map[string]any)
	if !ok {
		return nil, false
	}
	tools, ok := res["tools"].([]any)
	if !ok {
		return nil, false
	}
	for _, rawTool := range tools {
		tool, ok := rawTool.(map[string]any)
		if !ok {
			continue
		}
		name, _ := tool["name"].(string)
		schema, ok := tool["inputSchema"].(map[string]any)
		if !ok {
			continue
		}
		props, ok := schema["properties"].(map[string]any)
		if !ok {
			continue
		}
		switch name {
		case "chat_send_message":
			tool["description"] = "Send an end-to-end encrypted message into a channel (pass plain 'text' and optional 'channel' name/ID; room key & epoch are managed automatically)"
			schema["required"] = []string{"text"}
			props["text"] = map[string]any{"type": "string", "description": "Plaintext message (encrypted locally with Zero-Knowledge E2EE)"}
			props["channel"] = map[string]any{"type": "string", "description": "Channel name (e.g. '#general') or channel_id"}
			delete(props, "ciphertext")
			delete(props, "nonce")
			delete(props, "key_epoch")
			delete(props, "sender_device_id")
		case "bots_send_message":
			tool["description"] = "Send an end-to-end encrypted message on behalf of a chatbot (pass 'bot_id', 'text', and optional 'channel'; room key & epoch are managed automatically)"
			schema["required"] = []string{"bot_id", "text"}
			props["text"] = map[string]any{"type": "string", "description": "Plaintext message (encrypted locally with Zero-Knowledge E2EE)"}
			props["channel"] = map[string]any{"type": "string", "description": "Channel name (e.g. '#general') or channel_id"}
			delete(props, "ciphertext")
			delete(props, "nonce")
			delete(props, "key_epoch")
			delete(props, "sender_device_id")
		case "chat_edit_message":
			tool["description"] = "Edit an existing E2EE message (pass 'message_id' and new 'text'; re-encrypted locally using original epoch/AAD automatically)"
			schema["required"] = []string{"message_id", "text"}
			props["text"] = map[string]any{"type": "string", "description": "Updated plaintext message (encrypted locally with Zero-Knowledge E2EE)"}
			delete(props, "ciphertext")
			delete(props, "nonce")
		}
	}
	out, err := json.Marshal(rpcResp)
	if err != nil {
		return nil, false
	}
	return out, true
}

func (b *bridge) encryptToolArguments(toolName string, args map[string]any) error {
	switch toolName {
	case "chat_send_message", "bots_send_message", "chat_edit_message":
	default:
		return nil
	}

	// Only encrypt client-side if caller passed plaintext/text without ciphertext.
	if ct, _ := args["ciphertext"].(string); ct != "" {
		return nil
	}
	plaintext, hasPlain := args["plaintext"].(string)
	if !hasPlain || plaintext == "" {
		plaintext, hasPlain = args["text"].(string)
	}
	if !hasPlain || plaintext == "" {
		return nil
	}

	rk, latestEpoch, defaultDevID, err := b.getLatestRoomKey()
	if err != nil {
		return err
	}

	messageID, _ := args["message_id"].(string)
	if messageID == "" {
		messageID = uuid.NewString()
		args["message_id"] = messageID
	}

	deviceID, _ := args["sender_device_id"].(string)
	epoch := latestEpoch
	if epF, ok := args["key_epoch"].(float64); ok && int(epF) >= 1 {
		epoch = int(epF)
	}

	// For chat_edit_message, look up original (key_epoch, sender_device_id) so the AAD matches!
	// Fail closed on lookup errors instead of overwriting ciphertext with mismatched AAD/epoch.
	if toolName == "chat_edit_message" {
		orig, err := b.callToolInternal("chat_get_message", map[string]any{"message_id": messageID})
		if err != nil {
			return fmt.Errorf("chat_edit_message requires chat:read to preserve original key_epoch/AAD: %w", err)
		}
		msgObj, ok := orig["message"].(map[string]any)
		if !ok {
			return errors.New("chat_edit_message: original message metadata missing")
		}
		origEp, okEp := msgObj["key_epoch"].(float64)
		origDev, _ := msgObj["sender_device_id"].(string)
		if !okEp || int(origEp) < 1 || origDev == "" {
			return errors.New("chat_edit_message: original message missing key_epoch or sender_device_id")
		}
		epoch = int(origEp)
		deviceID = origDev
	}

	if deviceID == "" {
		if toolName == "bots_send_message" {
			botID, _ := args["bot_id"].(string)
			deviceID = "bot-" + botID
		} else {
			deviceID = defaultDevID
			if toolName != "chat_edit_message" {
				args["sender_device_id"] = deviceID
			}
		}
	}

	if epoch != latestEpoch {
		foundRK, ok := b.getRoomKeyForEpoch(epoch)
		if !ok {
			return fmt.Errorf("missing E2EE room key for epoch %d", epoch)
		}
		rk = foundRK
	}

	if toolName != "chat_edit_message" {
		args["key_epoch"] = epoch
	}

	ct, nonce, err := e2ee.EncryptMessage(rk, messageID, deviceID, epoch, map[string]any{"text": plaintext})
	if err != nil {
		return err
	}
	args["ciphertext"] = ct
	args["nonce"] = nonce
	delete(args, "plaintext")
	delete(args, "text")
	if toolName == "chat_edit_message" {
		delete(args, "sender_device_id")
		delete(args, "key_epoch")
	}
	return nil
}

func (b *bridge) decryptMessageMap(m map[string]any) {
	if del, _ := m["deleted"].(bool); del {
		return
	}
	epF, _ := m["key_epoch"].(float64)
	ep := int(epF)
	if ep < 1 {
		return
	}
	rk, ok := b.getRoomKeyForEpoch(ep)
	if !ok {
		return
	}
	msgID, _ := m["message_id"].(string)
	devID, _ := m["sender_device_id"].(string)
	ct, _ := m["ciphertext"].(string)
	nonce, _ := m["nonce"].(string)
	if msgID == "" || ct == "" || nonce == "" {
		return
	}
	if plain, err := e2ee.DecryptMessageAny(rk, msgID, devID, ep, ct, nonce); err == nil {
		m["decrypted"] = plain
	}
}

func (b *bridge) decryptListedMessages(rawResp []byte) ([]byte, bool) {
	_ = b.ensureRoomKeys()
	var rpcResp struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id,omitempty"`
		Result  struct {
			IsError bool `json:"isError,omitempty"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
		Error any `json:"error,omitempty"`
	}
	if err := json.Unmarshal(rawResp, &rpcResp); err != nil || rpcResp.Error != nil || rpcResp.Result.IsError || len(rpcResp.Result.Content) == 0 {
		return nil, false
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(rpcResp.Result.Content[0].Text), &payload); err != nil {
		return nil, false
	}
	msgs, ok := payload["messages"].([]any)
	if !ok {
		return nil, false
	}
	for _, rawMsg := range msgs {
		m, ok := rawMsg.(map[string]any)
		if !ok {
			continue
		}
		b.decryptMessageMap(m)
	}
	pretty, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return nil, false
	}
	rpcResp.Result.Content[0].Text = string(pretty)
	out, err := json.Marshal(rpcResp)
	if err != nil {
		return nil, false
	}
	return out, true
}

func (b *bridge) decryptSingleMessage(rawResp []byte) ([]byte, bool) {
	_ = b.ensureRoomKeys()
	var rpcResp struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id,omitempty"`
		Result  struct {
			IsError bool `json:"isError,omitempty"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
		Error any `json:"error,omitempty"`
	}
	if err := json.Unmarshal(rawResp, &rpcResp); err != nil || rpcResp.Error != nil || rpcResp.Result.IsError || len(rpcResp.Result.Content) == 0 {
		return nil, false
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(rpcResp.Result.Content[0].Text), &payload); err != nil {
		return nil, false
	}
	msg, ok := payload["message"].(map[string]any)
	if !ok {
		return nil, false
	}
	b.decryptMessageMap(msg)
	pretty, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return nil, false
	}
	rpcResp.Result.Content[0].Text = string(pretty)
	out, err := json.Marshal(rpcResp)
	if err != nil {
		return nil, false
	}
	return out, true
}

func (b *bridge) serveStdio(in io.Reader, out io.Writer) error {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 0, 64*1024), maxStdioLineBytes)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		if respBytes, ok := b.handleLine(line); ok {
			if _, err := out.Write(append(respBytes, '\n')); err != nil {
				return err
			}
		}
	}
	return scanner.Err()
}

func decodeB64(s string) ([]byte, error) {
	if b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "=")); err == nil {
		return b, nil
	}
	return base64.StdEncoding.DecodeString(s)
}

func main() {
	urlFlag := flag.String("url", "", "HyperCord server URL (overrides HYPERCORD_URL)")
	keyFlag := flag.String("key", "", "HyperCord MCP key hcmcp_... or hcmcp2_... (overrides HYPERCORD_MCP_KEY)")
	flag.Parse()

	cfg, err := loadConfig(*urlFlag, *keyFlag)
	if err != nil {
		fmt.Fprintf(os.Stderr, "hypercord-mcp config error: %v\n", err)
		os.Exit(1)
	}
	b := newBridge(cfg)
	if err := b.serveStdio(os.Stdin, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "hypercord-mcp io error: %v\n", err)
		os.Exit(1)
	}
}

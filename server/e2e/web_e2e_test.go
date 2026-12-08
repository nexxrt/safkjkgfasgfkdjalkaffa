package e2e

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"hypercord/server/internal/api"
	"hypercord/server/internal/auth"
	"hypercord/server/internal/config"
	"hypercord/server/internal/store"
	"hypercord/server/internal/totp"
	"hypercord/server/internal/ws"
)

func strconvFormatInt(v int64) string {
	return strconv.FormatInt(v, 10)
}

func startE2EServer(t *testing.T) (*httptest.Server, string) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	webDir := filepath.Join("..", "..", "web", "out")
	cfg := config.Config{
		DataDir:           dir,
		WebDir:            webDir,
		SetupToken:        "e2e-setup-token",
		MaxUsers:          10,
		MaxBots:           10,
		MCPEnabled:        true,
		StorageQuotaBytes: 100 * 1024 * 1024,
		MaxFileBytes:      20 * 1024 * 1024,
		FileTTLDays:       30,
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	am := auth.NewManager()
	hub := ws.NewHub(st, log)
	srv := api.NewServer(cfg, st, am, hub, log)
	ts := httptest.NewServer(srv.Routes())
	t.Cleanup(ts.Close)
	return ts, webDir
}

func httpJSON(t *testing.T, method, url, token string, body any) (int, map[string]any) {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req, _ := http.NewRequest(method, url, &buf)
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s failed: %v", method, url, err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return res.StatusCode, out
}

func connectWS(t *testing.T, baseURL, token string) *websocket.Conn {
	t.Helper()
	code, ticketResponse := httpJSON(t, "POST", baseURL+"/api/ws-ticket", token, nil)
	if code != http.StatusCreated {
		t.Fatalf("create websocket ticket failed: %d %v", code, ticketResponse)
	}
	ticket, _ := ticketResponse["ticket"].(string)
	if ticket == "" {
		t.Fatal("websocket ticket missing")
	}
	wsURL := strings.Replace(baseURL, "http://", "ws://", 1) + "/ws?ticket=" + url.QueryEscape(ticket)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("ws dial failed: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close(websocket.StatusNormalClosure, "done") })
	return conn
}

func readNextWSEvent(t *testing.T, conn *websocket.Conn) map[string]any {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			t.Fatalf("ws read: %v", err)
		}
		var env map[string]any
		if err := json.Unmarshal(data, &env); err == nil {
			return env
		}
	}
}

func readWSEvent(t *testing.T, conn *websocket.Conn, wantType string) map[string]any {
	t.Helper()
	for {
		env := readNextWSEvent(t, conn)
		if env["t"] == wantType {
			return env
		}
	}
}

func sendWS(t *testing.T, conn *websocket.Conn, typ string, payload any) {
	sendWSWithID(t, conn, typ, "", payload)
}

func sendWSWithID(t *testing.T, conn *websocket.Conn, typ, id string, payload any) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	b, _ := json.Marshal(map[string]any{
		"t":       typ,
		"id":      id,
		"ts":      time.Now().Unix(),
		"payload": payload,
	})
	if err := conn.Write(ctx, websocket.MessageText, b); err != nil {
		t.Fatalf("ws write %s: %v", typ, err)
	}
}

func assertNoChannelMessage(t *testing.T, conn *websocket.Conn, channelID string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			t.Fatalf("websocket closed while checking private channel isolation: %v", err)
		}
		var envelope map[string]any
		if err := json.Unmarshal(data, &envelope); err != nil {
			continue
		}
		if envelope["t"] != "msg.new" {
			continue
		}
		payload, _ := envelope["payload"].(map[string]any)
		if payload["channel_id"] == channelID {
			t.Fatalf("private channel message leaked to non-member: %v", payload)
		}
	}
}

func TestWebFullProtocolE2E(t *testing.T) {
	ts, webDir := startE2EServer(t)

	// 1. Verify Web SPA is served at /
	if _, err := os.Stat(filepath.Join(webDir, "index.html")); err == nil {
		res, err := http.Get(ts.URL + "/")
		if err != nil || res.StatusCode != 200 {
			t.Fatalf("GET / failed: %v", err)
		}
		_ = res.Body.Close()
	}

	// 2. Setup Alice (admin) + TOTP verify
	pubA, _, _ := ed25519.GenerateKey(rand.Reader)
	idA := make([]byte, 32)
	_, _ = rand.Read(idA)
	code, setupRes := httpJSON(t, "POST", ts.URL+"/api/setup", "", map[string]any{
		"setup_token":        "e2e-setup-token",
		"username":           "alice",
		"device_id":          "web-alice-1",
		"device_name":        "Edge Alice",
		"kdf_salt":           base64.RawURLEncoding.EncodeToString([]byte("e2e-salt-1234567")),
		"bundle_version":     2,
		"auth_pubkey":        base64.RawURLEncoding.EncodeToString(pubA),
		"identity_pubkey":    base64.RawURLEncoding.EncodeToString(idA),
		"enc_key_bundle":     "alice-bundle",
		"encrypted_room_key": "sealed-room-1",
	})
	if code != 201 {
		t.Fatalf("setup status=%d %v", code, setupRes)
	}
	aliceOTP, _ := totp.CodeAt(setupRes["totp_secret"].(string), time.Now())
	code, verA := httpJSON(t, "POST", ts.URL+"/api/auth/verify-totp", "", map[string]any{
		"username": "alice", "device_id": "web-alice-1", "code": aliceOTP,
	})
	if code != 200 {
		t.Fatalf("verify alice failed: %d %v", code, verA)
	}
	aliceTok := verA["session_token"].(string)

	// 3. Create invite & register Bob + TOTP verify + TOTP login
	code, invRes := httpJSON(t, "POST", ts.URL+"/api/invites", aliceTok, nil)
	if code != 201 {
		t.Fatalf("invite failed: %d", code)
	}
	inviteCode := invRes["invite_code"].(string)

	pubB, _, _ := ed25519.GenerateKey(rand.Reader)
	idB := make([]byte, 32)
	_, _ = rand.Read(idB)
	code, regB := httpJSON(t, "POST", ts.URL+"/api/register", "", map[string]any{
		"invite_code":     inviteCode,
		"username":        "bob",
		"device_id":       "web-bob-1",
		"device_name":     "Edge Bob",
		"kdf_salt":        base64.RawURLEncoding.EncodeToString([]byte("e2e-salt-1234567")),
		"bundle_version":  2,
		"auth_pubkey":     base64.RawURLEncoding.EncodeToString(pubB),
		"identity_pubkey": base64.RawURLEncoding.EncodeToString(idB),
		"enc_key_bundle":  "bob-bundle",
	})
	if code != 201 {
		t.Fatalf("register bob failed: %d %v", code, regB)
	}
	bobOTP, _ := totp.CodeAt(regB["totp_secret"].(string), time.Now())
	code, verB := httpJSON(t, "POST", ts.URL+"/api/auth/verify-totp", "", map[string]any{
		"username": "bob", "device_id": "web-bob-1", "code": bobOTP,
	})
	if code != 200 {
		t.Fatalf("verify bob failed: %d %v", code, verB)
	}
	bobTok := verB["session_token"].(string)

	// Charlie is a third member used to verify private-channel isolation.
	code, invC := httpJSON(t, "POST", ts.URL+"/api/invites", aliceTok, nil)
	if code != 201 {
		t.Fatalf("Charlie invite failed: %d", code)
	}
	pubC, _, _ := ed25519.GenerateKey(rand.Reader)
	idC := make([]byte, 32)
	_, _ = rand.Read(idC)
	code, regC := httpJSON(t, "POST", ts.URL+"/api/register", "", map[string]any{
		"invite_code":     invC["invite_code"],
		"username":        "charlie",
		"device_id":       "web-charlie-1",
		"device_name":     "Edge Charlie",
		"kdf_salt":        base64.RawURLEncoding.EncodeToString([]byte("e2e-salt-1234567")),
		"bundle_version":  2,
		"auth_pubkey":     base64.RawURLEncoding.EncodeToString(pubC),
		"identity_pubkey": base64.RawURLEncoding.EncodeToString(idC),
		"enc_key_bundle":  "charlie-bundle",
	})
	if code != 201 {
		t.Fatalf("register Charlie failed: %d %v", code, regC)
	}
	charlieOTP, _ := totp.CodeAt(regC["totp_secret"].(string), time.Now())
	code, verC := httpJSON(t, "POST", ts.URL+"/api/auth/verify-totp", "", map[string]any{
		"username": "charlie", "device_id": "web-charlie-1", "code": charlieOTP,
	})
	if code != 200 {
		t.Fatalf("verify Charlie failed: %d %v", code, verC)
	}
	charlieTok := verC["session_token"].(string)

	// A rejected combined authority patch must leave the account unchanged.
	bobAuthorityPath := ts.URL + "/api/admin/users/" + verB["user_id"].(string) + "/permissions"
	myAuthorityPath := ts.URL + "/api/users/me/permissions"
	assertBobAuthority := func(wantRole string, wantCreate, wantUpload bool) {
		t.Helper()
		status, response := httpJSON(t, "GET", myAuthorityPath, bobTok, nil)
		if status != http.StatusOK {
			t.Fatalf("get current authority: %d", status)
		}
		permissions, ok := response["permissions"].(map[string]any)
		if !ok || response["role"] != wantRole || permissions["can_create_channels"] != wantCreate || permissions["can_upload_files"] != wantUpload {
			t.Fatalf("unexpected authority after patch: role=%v permissions=%v", response["role"], response["permissions"])
		}
	}
	assertBobAuthority("member", false, true)
	if status, _ := httpJSON(t, "PATCH", bobAuthorityPath, bobTok, map[string]any{"role": "admin"}); status != http.StatusForbidden {
		t.Fatalf("member authority patch: %d", status)
	}
	if status, _ := httpJSON(t, "PATCH", bobAuthorityPath, aliceTok, map[string]any{"role": "admin", "permissions": map[string]bool{"unknown_permission": true}}); status != http.StatusBadRequest {
		t.Fatalf("invalid combined patch: %d", status)
	}
	assertBobAuthority("member", false, true)
	if status, _ := httpJSON(t, "PATCH", ts.URL+"/api/admin/users/"+verA["user_id"].(string)+"/permissions", aliceTok, map[string]any{"role": "member", "permissions": map[string]bool{"can_upload_files": false}}); status != http.StatusConflict {
		t.Fatalf("last admin demotion: %d", status)
	}
	if status, _ := httpJSON(t, "PATCH", bobAuthorityPath, aliceTok, map[string]any{"role": "admin", "permissions": map[string]bool{"can_upload_files": false}}); status != http.StatusOK {
		t.Fatalf("valid combined promotion: %d", status)
	}
	assertBobAuthority("admin", true, true)
	if status, _ := httpJSON(t, "PATCH", bobAuthorityPath, aliceTok, map[string]any{"role": "member", "permissions": map[string]bool{"can_create_channels": true}}); status != http.StatusOK {
		t.Fatalf("valid combined demotion: %d", status)
	}
	assertBobAuthority("member", true, false)
	// Restore legacy permissions before the existing chat/file scenarios.
	if status, _ := httpJSON(t, "PATCH", bobAuthorityPath, aliceTok, map[string]any{"permissions": map[string]bool{"can_create_channels": false, "can_upload_files": true}}); status != http.StatusOK {
		t.Fatalf("restore member permissions: %d", status)
	}
	assertBobAuthority("member", false, true)

	// 4. Channels: create & list
	code, chRes := httpJSON(t, "POST", ts.URL+"/api/channels", aliceTok, map[string]any{"name": "dev-chat"})
	if code != 201 {
		t.Fatalf("create channel failed: %d", code)
	}
	devChanID := chRes["channel_id"].(string)
	code, privateRes := httpJSON(t, "POST", ts.URL+"/api/channels", aliceTok, map[string]any{"name": "private-e2e"})
	if code != 201 {
		t.Fatalf("create private channel failed: %d %v", code, privateRes)
	}
	privateChanID := privateRes["channel_id"].(string)
	code, privateUpdate := httpJSON(t, "PATCH", ts.URL+"/api/channels/"+privateChanID, aliceTok, map[string]any{
		"name": "private-e2e", "allowed_users": []string{verB["user_id"].(string)},
	})
	if code != 200 {
		t.Fatalf("set private channel ACL failed: %d %v", code, privateUpdate)
	}
	if code, _ := httpJSON(t, "GET", ts.URL+"/api/messages?channel_id="+privateChanID, charlieTok, nil); code != http.StatusNotFound {
		t.Fatalf("Charlie could fetch private channel history before connecting: status=%d", code)
	}

	// 5. Connect WebSockets & verify real-time chat + pin + edit + delete + signal
	wsA := connectWS(t, ts.URL, aliceTok)
	wsB := connectWS(t, ts.URL, bobTok)
	_ = readWSEvent(t, wsA, "presence.snapshot")
	_ = readWSEvent(t, wsB, "presence.snapshot")

	// Alice sends message in devChanID
	sendWSWithID(t, wsA, "msg.send", "m-e2e-1", map[string]any{
		"message_id": "m-e2e-1",
		"channel_id": devChanID,
		"key_epoch":  1,
		"ciphertext": "Y2lwaGVy",
		"nonce":      "bm9uY2U",
	})
	evB := readWSEvent(t, wsB, "msg.new")
	p := evB["payload"].(map[string]any)
	if p["message_id"] != "m-e2e-1" || p["channel_id"] != devChanID {
		t.Fatalf("unexpected msg.new payload: %v", p)
	}
	ack := readWSEvent(t, wsA, "msg.accepted")
	if ack["id"] != "m-e2e-1" {
		t.Fatalf("unexpected message acceptance correlation: %v", ack)
	}
	ackPayload := ack["payload"].(map[string]any)
	if ackPayload["message_id"] != "m-e2e-1" || ackPayload["seq"] == nil {
		t.Fatalf("unexpected message acceptance payload: %v", ackPayload)
	}

	// Connect Charlie only after the public message exists; then verify the
	// private channel is absent from history, sync and real-time broadcasts.
	wsC := connectWS(t, ts.URL, charlieTok)
	_ = readWSEvent(t, wsC, "presence.snapshot")
	_ = readWSEvent(t, wsA, "presence")
	_ = readWSEvent(t, wsB, "presence")
	sendWSWithID(t, wsB, "msg.send", "m-private-e2e-1", map[string]any{
		"message_id": "m-private-e2e-1",
		"channel_id": privateChanID,
		"key_epoch":  1,
		"ciphertext": "cHJpdmF0ZQ",
		"nonce":      "cHJpdmF0ZS1ub25jZQ",
	})
	privateForAdmin := readWSEvent(t, wsA, "msg.new")
	privateForBob := readWSEvent(t, wsB, "msg.new")
	privateAck := readWSEvent(t, wsB, "msg.accepted")
	if privateForAdmin["payload"].(map[string]any)["channel_id"] != privateChanID ||
		privateForBob["payload"].(map[string]any)["channel_id"] != privateChanID ||
		privateAck["id"] != "m-private-e2e-1" {
		t.Fatalf("private message was not delivered to authorized recipients: admin=%v bob=%v ack=%v", privateForAdmin, privateForBob, privateAck)
	}
	// A non-member cannot send into the room or mutate a message it cannot read.
	sendWSWithID(t, wsC, "msg.send", "m-private-denied", map[string]any{
		"message_id": "m-private-denied",
		"channel_id": privateChanID,
		"key_epoch":  1,
		"ciphertext": "YXR0YWNr",
		"nonce":      "YXR0YWNrLW5vbmNl",
	})
	denied := readWSEvent(t, wsC, "msg.rejected")
	if denied["id"] != "m-private-denied" || denied["payload"].(map[string]any)["reason"] != "channel_unavailable" {
		t.Fatalf("unauthorized private send response = %v", denied)
	}
	sendWS(t, wsC, "msg.delete", map[string]any{"message_id": "m-private-e2e-1"})
	sendWSWithID(t, wsC, "msg.sync", "sync-private-e2e", map[string]any{"after_seq": 0, "limit": 100})
	privateSync := readWSEvent(t, wsC, "msg.sync.res")
	for _, raw := range privateSync["payload"].(map[string]any)["messages"].([]any) {
		message := raw.(map[string]any)
		if message["channel_id"] == privateChanID {
			t.Fatalf("private message leaked in unauthorized sync: %v", message)
		}
	}
	assertNoChannelMessage(t, wsC, privateChanID)
	if code, history := httpJSON(t, "GET", ts.URL+"/api/messages?channel_id="+privateChanID, bobTok, nil); code != 200 || len(history["messages"].([]any)) != 1 {
		t.Fatalf("authorized Bob history after outsider delete = status %d, body %v", code, history)
	}

	// Retrying the same committed envelope after a lost ACK must be idempotent:
	// return the original sequence without broadcasting a second msg.new.
	sendWSWithID(t, wsA, "msg.send", "m-e2e-1", map[string]any{
		"message_id": "m-e2e-1",
		"channel_id": devChanID,
		"key_epoch":  1,
		"ciphertext": "Y2lwaGVy",
		"nonce":      "bm9uY2U",
	})
	retryAck := readWSEvent(t, wsA, "msg.accepted")
	if retryAck["t"] != "msg.accepted" || retryAck["id"] != "m-e2e-1" {
		t.Fatalf("exact retry produced duplicate or uncorrelated event: %v", retryAck)
	}
	retryPayload := retryAck["payload"].(map[string]any)
	if retryPayload["message_id"] != "m-e2e-1" || retryPayload["seq"] != ackPayload["seq"] {
		t.Fatalf("retry did not return the original commit: %v", retryPayload)
	}

	sendWSWithID(t, wsA, "msg.send", "m-e2e-1", map[string]any{
		"message_id": "m-e2e-1",
		"channel_id": devChanID,
		"key_epoch":  1,
		"ciphertext": "ZGlmZmVyZW50",
		"nonce":      "bm9uY2U",
	})
	conflict := readWSEvent(t, wsA, "msg.rejected")
	if conflict["t"] != "msg.rejected" || conflict["id"] != "m-e2e-1" || conflict["payload"].(map[string]any)["reason"] != "message_id_conflict" {
		t.Fatalf("message ID reuse with different content was not rejected: %v", conflict)
	}

	sendWSWithID(t, wsA, "msg.send", "request-e2e-mismatched-id", map[string]any{
		"message_id": "m-e2e-other-id",
		"channel_id": devChanID,
		"key_epoch":  1,
		"ciphertext": "Y2lwaGVy",
		"nonce":      "bm9uY2U",
	})
	mismatchedID := readWSEvent(t, wsA, "msg.rejected")
	if mismatchedID["t"] != "msg.rejected" || mismatchedID["id"] != "request-e2e-mismatched-id" || mismatchedID["payload"].(map[string]any)["reason"] != "invalid_message" {
		t.Fatalf("envelope/message ID mismatch was not rejected: %v", mismatchedID)
	}

	sendWSWithID(t, wsA, "msg.send", "request-e2e-invalid", map[string]any{
		"message_id": "m-e2e-invalid",
		"channel_id": devChanID,
		"key_epoch":  1,
		"ciphertext": "",
		"nonce":      "bm9uY2U",
	})
	rejected := readWSEvent(t, wsA, "msg.rejected")
	if rejected["id"] != "request-e2e-invalid" || rejected["payload"].(map[string]any)["reason"] != "invalid_message" {
		t.Fatalf("unexpected message rejection: %v", rejected)
	}

	// Alice pins message
	sendWS(t, wsA, "msg.pin", map[string]any{"message_id": "m-e2e-1", "pinned": true})
	pinEv := readWSEvent(t, wsB, "msg.pin")
	if pinEv["payload"].(map[string]any)["pinned"] != true {
		t.Fatalf("expected pinned=true, got %v", pinEv)
	}

	// Alice edits message
	sendWS(t, wsA, "msg.edit", map[string]any{
		"message_id": "m-e2e-1",
		"ciphertext": "ZWRpdGVk",
		"nonce":      "bm9uY2Uy",
	})
	editEv := readWSEvent(t, wsB, "msg.edit")
	if editEv["payload"].(map[string]any)["ciphertext"] != "ZWRpdGVk" {
		t.Fatalf("unexpected edit payload: %v", editEv)
	}

	// Bob sends WebRTC signal to Alice by to_user_id (reaches all online tabs/devices)
	aliceUserID := verA["user_id"].(string)
	sendWS(t, wsB, "signal", map[string]any{
		"to_user_id": aliceUserID,
		"call_id":    "call-1",
		"seq":        1,
		"blob":       "c2RwLW9mZmVy",
		"nonce":      "bm9uY2Uz",
	})
	sigEv := readWSEvent(t, wsA, "signal")
	if sigEv["payload"].(map[string]any)["call_id"] != "call-1" {
		t.Fatalf("unexpected signal payload: %v", sigEv)
	}

	// Custom status tag capsule
	code, stRes := httpJSON(t, "PUT", ts.URL+"/api/users/me/status", aliceTok, map[string]any{
		"status_text":  "В коде",
		"status_color": "#22c55e",
	})
	if code != 200 || stRes["status_text"] != "В коде" {
		t.Fatalf("status update failed: %d %v", code, stRes)
	}
	stEv := readWSEvent(t, wsB, "user.status")
	if stEv["payload"].(map[string]any)["status_text"] != "В коде" {
		t.Fatalf("unexpected user.status event: %v", stEv)
	}

	// Slash command /pee, /doodoo, /megadoodoo fx.trigger broadcast to both participants
	for _, eff := range []string{"pee", "doodoo", "megadoodoo"} {
		sendWS(t, wsA, "fx.trigger", map[string]any{"effect": eff, "channel_id": devChanID})
		fxEvA := readWSEvent(t, wsA, "fx.trigger")
		fxEvB := readWSEvent(t, wsB, "fx.trigger")
		if fxEvA["payload"].(map[string]any)["effect"] != eff || fxEvB["payload"].(map[string]any)["effect"] != eff {
			t.Fatalf("unexpected fx.trigger %s: %v %v", eff, fxEvA, fxEvB)
		}
	}

	// Emoji reaction toggle + persistence
	sendWS(t, wsB, "msg.react", map[string]any{"message_id": "m-e2e-1", "emoji": "🔥"})
	reactEv := readWSEvent(t, wsA, "msg.react")
	if reactEv["payload"].(map[string]any)["emoji"] != "🔥" || reactEv["payload"].(map[string]any)["active"] != true {
		t.Fatalf("unexpected msg.react event: %v", reactEv)
	}

	// User Profile update (Discord-like) + WS broadcast + member list check
	code, profRes := httpJSON(t, "PUT", ts.URL+"/api/users/me/profile", aliceTok, map[string]any{
		"display_name": "Алиса Про",
		"bio":          "E2EE тестировщик",
		"avatar_color": "#ec4899",
		"status_text":  "На созвоне",
		"status_color": "#5865F2",
	})
	if code != 200 || profRes["display_name"] != "Алиса Про" {
		t.Fatalf("profile update failed: %d %v", code, profRes)
	}
	profEv := readWSEvent(t, wsB, "user.profile")
	if profEv["payload"].(map[string]any)["bio"] != "E2EE тестировщик" {
		t.Fatalf("unexpected user.profile event: %v", profEv)
	}

	// Giphy API E2E test uses the curated fallback and never depends on a live API key.
	t.Setenv("GIPHY_API_KEY", "")
	code, gifTrend := httpJSON(t, "GET", ts.URL+"/api/giphy", aliceTok, nil)
	if code != 200 {
		t.Fatalf("GET /api/giphy failed: %d", code)
	}
	if items, ok := gifTrend["items"].([]any); !ok || len(items) == 0 {
		t.Fatalf("expected non-empty trending giphy items, got %v", gifTrend)
	}
	code, gifSearch := httpJSON(t, "GET", ts.URL+"/api/giphy?q=cat", aliceTok, nil)
	if code != 200 {
		t.Fatalf("GET /api/giphy?q=cat failed: %d", code)
	}
	if items, ok := gifSearch["items"].([]any); !ok || len(items) == 0 {
		t.Fatalf("expected non-empty search giphy items, got %v", gifSearch)
	}

	// LazyLoad messages pagination E2E test
	for i := 0; i < 60; i++ {
		id := "m-lazy-" + string(rune('a'+i/26)) + string(rune('a'+i%26))
		sendWS(t, wsA, "msg.send", map[string]any{
			"message_id": id,
			"channel_id": "general",
			"key_epoch":  1,
			"ciphertext": "aGVsbG8",
			"nonce":      "bm9uY2Ux",
		})
		_ = readWSEvent(t, wsA, "msg.new")
	}
	code, page1 := httpJSON(t, "GET", ts.URL+"/api/messages?channel_id=general&limit=50", aliceTok, nil)
	if code != 200 || page1["has_more"] != true {
		t.Fatalf("expected has_more=true on page1, got %d %v", code, page1)
	}
	msgs1 := page1["messages"].([]any)
	if len(msgs1) != 50 {
		t.Fatalf("expected 50 messages on page1, got %d", len(msgs1))
	}
	firstSeq := int64(msgs1[0].(map[string]any)["seq"].(float64))
	code, page2 := httpJSON(t, "GET", ts.URL+"/api/messages?channel_id=general&limit=50&before_seq="+strconvFormatInt(firstSeq), aliceTok, nil)
	if code != 200 || page2["has_more"] != false {
		t.Fatalf("expected has_more=false on page2, got %d %v", code, page2)
	}
	msgs2 := page2["messages"].([]any)
	if len(msgs2) != 10 {
		t.Fatalf("expected 10 messages on page2, got %d", len(msgs2))
	}

	// 6. Encrypted file upload + download
	code, upRes := httpJSON(t, "POST", ts.URL+"/api/files", aliceTok, map[string]any{"size": 12, "chunk_count": 1})
	if code != 201 {
		t.Fatalf("create upload failed: %d", code)
	}
	uploadID := upRes["upload_id"].(string)
	reqPut, _ := http.NewRequest("PUT", ts.URL+"/api/files/"+uploadID+"/chunks/0", bytes.NewReader([]byte("encrypted123")))
	reqPut.Header.Set("Authorization", "Bearer "+aliceTok)
	putResp, err := http.DefaultClient.Do(reqPut)
	if err != nil || putResp.StatusCode != 200 {
		t.Fatalf("upload chunk failed: %v", err)
	}
	_ = putResp.Body.Close()

	code, compRes := httpJSON(t, "POST", ts.URL+"/api/files/"+uploadID+"/complete", aliceTok, nil)
	if code != 200 {
		t.Fatalf("complete upload failed: %d", code)
	}
	blobID := compRes["blob_id"].(string)

	reqGet, _ := http.NewRequest("GET", ts.URL+"/api/files/"+blobID, nil)
	reqGet.Header.Set("Authorization", "Bearer "+bobTok)
	getResp, err := http.DefaultClient.Do(reqGet)
	if err != nil || getResp.StatusCode != 200 {
		t.Fatalf("download failed: %v", err)
	}
	gotBytes, _ := io.ReadAll(getResp.Body)
	_ = getResp.Body.Close()
	if string(gotBytes) != "encrypted123" {
		t.Fatalf("downloaded %q, want encrypted123", string(gotBytes))
	}

	// Delete message
	sendWS(t, wsA, "msg.delete", map[string]any{"message_id": "m-e2e-1"})
	delEv := readWSEvent(t, wsB, "msg.delete")
	if delEv["payload"].(map[string]any)["message_id"] != "m-e2e-1" {
		t.Fatalf("unexpected delete payload: %v", delEv)
	}
}

func TestWebBrowserSmokeEdgeE2E(t *testing.T) {
	ts, webDir := startE2EServer(t)
	if _, err := os.Stat(filepath.Join(webDir, "index.html")); err != nil {
		t.Skip("web/out not built yet")
	}
	edgePath := `C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`
	if _, err := os.Stat(edgePath); err != nil {
		t.Skip("msedge.exe not found")
	}

	userDir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, edgePath,
		"--headless=new",
		"--disable-gpu",
		"--no-first-run",
		"--user-data-dir="+userDir,
		"--dump-dom",
		"--virtual-time-budget=4000",
		ts.URL+"/",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("edge headless failed: %v\n%s", err, string(out))
	}
	dom := string(out)
	if !strings.Contains(dom, "HyperCord") && !strings.Contains(dom, "flutter") {
		t.Fatalf("unexpected DOM from Flutter Web: %s", dom[:min(len(dom), 500)])
	}
}

func startWSEventStream(conn *websocket.Conn) <-chan map[string]any {
	ch := make(chan map[string]any, 64)
	go func() {
		defer close(ch)
		for {
			_, data, err := conn.Read(context.Background())
			if err != nil {
				return
			}
			var env map[string]any
			if json.Unmarshal(data, &env) == nil {
				ch <- env
			}
		}
	}()
	return ch
}

func waitEventType(t *testing.T, ch <-chan map[string]any, wantType string, timeout time.Duration) map[string]any {
	t.Helper()
	deadline := time.After(timeout)
	for {
		select {
		case env, ok := <-ch:
			if !ok {
				t.Fatalf("event stream closed waiting for %s", wantType)
			}
			if env["t"] == wantType {
				return env
			}
		case <-deadline:
			t.Fatalf("timed out waiting for %s event", wantType)
		}
	}
}

func assertNoTypingInStream(t *testing.T, ch <-chan map[string]any, wait time.Duration) {
	t.Helper()
	deadline := time.After(wait)
	for {
		select {
		case env, ok := <-ch:
			if !ok {
				return
			}
			if env["t"] == "typing" {
				t.Fatalf("unexpected typing event leaked/echoed: %v", env)
			}
		case <-deadline:
			return
		}
	}
}

func TestTypingIndicatorChannelScopedE2E(t *testing.T) {
	ts, _ := startE2EServer(t)

	setupUser := func(username, deviceID string, isAdmin bool, inviteCode string) (string, string) {
		pub, _, _ := ed25519.GenerateKey(rand.Reader)
		idPub := make([]byte, 32)
		_, _ = rand.Read(idPub)
		var secret string
		if isAdmin {
			code, res := httpJSON(t, "POST", ts.URL+"/api/setup", "", map[string]any{
				"setup_token":        "e2e-setup-token",
				"username":           username,
				"device_id":          deviceID,
				"kdf_salt":           base64.RawURLEncoding.EncodeToString([]byte("e2e-salt-1234567")),
				"bundle_version":     2,
				"auth_pubkey":        base64.RawURLEncoding.EncodeToString(pub),
				"identity_pubkey":    base64.RawURLEncoding.EncodeToString(idPub),
				"enc_key_bundle":     username + "-bundle",
				"encrypted_room_key": "sealed-room-1",
			})
			if code != 201 {
				t.Fatalf("setup %s failed: %d %v", username, code, res)
			}
			secret = res["totp_secret"].(string)
		} else {
			code, res := httpJSON(t, "POST", ts.URL+"/api/register", "", map[string]any{
				"invite_code":     inviteCode,
				"username":        username,
				"device_id":       deviceID,
				"kdf_salt":        base64.RawURLEncoding.EncodeToString([]byte("e2e-salt-1234567")),
				"bundle_version":  2,
				"auth_pubkey":     base64.RawURLEncoding.EncodeToString(pub),
				"identity_pubkey": base64.RawURLEncoding.EncodeToString(idPub),
				"enc_key_bundle":  username + "-bundle",
			})
			if code != 201 {
				t.Fatalf("register %s failed: %d %v", username, code, res)
			}
			secret = res["totp_secret"].(string)
		}
		otp, _ := totp.CodeAt(secret, time.Now())
		code, ver := httpJSON(t, "POST", ts.URL+"/api/auth/verify-totp", "", map[string]any{
			"username": username, "device_id": deviceID, "code": otp,
		})
		if code != 200 {
			t.Fatalf("verify %s failed: %d %v", username, code, ver)
		}
		return ver["user_id"].(string), ver["session_token"].(string)
	}

	aliceID, aliceTok := setupUser("alice", "web-alice-typing", true, "")
	_, invB := httpJSON(t, "POST", ts.URL+"/api/invites", aliceTok, nil)
	bobID, bobTok := setupUser("bob", "web-bob-typing", false, invB["invite_code"].(string))
	_, invC := httpJSON(t, "POST", ts.URL+"/api/invites", aliceTok, nil)
	_, charlieTok := setupUser("charlie", "web-charlie-typing", false, invC["invite_code"].(string))

	code, privChRes := httpJSON(t, "POST", ts.URL+"/api/channels", aliceTok, map[string]any{"name": "priv-typing"})
	if code != 201 {
		t.Fatalf("create private channel failed: %d %v", code, privChRes)
	}
	privChanID := privChRes["channel_id"].(string)
	code, upd := httpJSON(t, "PATCH", ts.URL+"/api/channels/"+privChanID, aliceTok, map[string]any{
		"name": "priv-typing", "allowed_users": []string{bobID},
	})
	if code != 200 {
		t.Fatalf("restrict channel failed: %d %v", code, upd)
	}

	wsA := connectWS(t, ts.URL, aliceTok)
	wsB := connectWS(t, ts.URL, bobTok)
	wsC := connectWS(t, ts.URL, charlieTok)
	chA := startWSEventStream(wsA)
	chB := startWSEventStream(wsB)
	chC := startWSEventStream(wsC)
	_ = waitEventType(t, chA, "presence.snapshot", 5*time.Second)
	_ = waitEventType(t, chB, "presence.snapshot", 5*time.Second)
	_ = waitEventType(t, chC, "presence.snapshot", 5*time.Second)

	// 1. Typing in general broadcasts to peers (bob & charlie) with channel_id, not echoed to sender.
	sendWS(t, wsA, "typing", map[string]any{"channel_id": "general", "active": true})
	evB := waitEventType(t, chB, "typing", 5*time.Second)
	pB := evB["payload"].(map[string]any)
	if pB["channel_id"] != "general" || pB["user_id"] != aliceID || pB["active"] != true {
		t.Fatalf("unexpected typing broadcast payload: %v", pB)
	}
	evC := waitEventType(t, chC, "typing", 5*time.Second)
	if evC["payload"].(map[string]any)["channel_id"] != "general" {
		t.Fatalf("unexpected typing broadcast payload for charlie: %v", evC)
	}
	assertNoTypingInStream(t, chA, 150*time.Millisecond)

	// 2. Typing stop propagates cleanly to general members.
	sendWS(t, wsA, "typing", map[string]any{"channel_id": "general", "active": false})
	evStop := waitEventType(t, chB, "typing", 5*time.Second)
	if evStop["payload"].(map[string]any)["active"] != false {
		t.Fatalf("expected active=false typing stop event, got %v", evStop)
	}
	evStopC := waitEventType(t, chC, "typing", 5*time.Second)
	if evStopC["payload"].(map[string]any)["active"] != false {
		t.Fatalf("expected active=false typing stop event for charlie, got %v", evStopC)
	}

	// 3. Legacy payload without channel_id must be dropped by server (regression guard).
	sendWS(t, wsA, "typing", map[string]any{"active": true})
	assertNoTypingInStream(t, chB, 200*time.Millisecond)

	// 4. Private channel typing reaches allowed member (bob) and does NOT leak to non-member (charlie).
	sendWS(t, wsA, "typing", map[string]any{"channel_id": privChanID, "active": true})
	privEvB := waitEventType(t, chB, "typing", 5*time.Second)
	if privEvB["payload"].(map[string]any)["channel_id"] != privChanID {
		t.Fatalf("expected private channel typing event for bob, got %v", privEvB)
	}
	assertNoTypingInStream(t, chC, 200*time.Millisecond)
}

func TestWebBuiltBundleServesModularChunksE2E(t *testing.T) {
	ts, webDir := startE2EServer(t)
	if _, err := os.Stat(filepath.Join(webDir, "index.html")); err != nil {
		t.Skip("web/out not built yet")
	}

	res, err := http.Get(ts.URL + "/")
	if err != nil {
		t.Fatalf("GET / failed: %v", err)
	}
	htmlBytes, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("GET / status = %d", res.StatusCode)
	}
	html := string(htmlBytes)
	if !strings.Contains(html, "HyperCord") || !strings.Contains(html, "/_next/static/") {
		t.Fatalf("index.html missing expected app shell or /_next/static/ chunks")
	}

	re := regexp.MustCompile(`/_next/static/[^\s"'<>)+\\]+`)
	assets := re.FindAllString(html, -1)
	if len(assets) == 0 {
		t.Fatal("expected at least one /_next/static asset referenced in index.html")
	}
	seen := make(map[string]struct{}, len(assets))
	for _, asset := range assets {
		if _, ok := seen[asset]; ok {
			continue
		}
		seen[asset] = struct{}{}
		assetResp, err := http.Get(ts.URL + asset)
		if err != nil {
			t.Fatalf("GET %s failed: %v", asset, err)
		}
		body, _ := io.ReadAll(assetResp.Body)
		_ = assetResp.Body.Close()
		if assetResp.StatusCode != 200 || len(body) == 0 {
			t.Fatalf("GET %s status=%d len=%d", asset, assetResp.StatusCode, len(body))
		}
	}

	jsChunks := 0
	chunksDir := filepath.Join(webDir, "_next", "static", "chunks")
	err = filepath.WalkDir(chunksDir, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !d.IsDir() && strings.HasSuffix(d.Name(), ".js") {
			jsChunks++
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk chunks dir failed: %v", err)
	}
	if jsChunks < 5 {
		t.Fatalf("expected modular code-splitting (>=5 JS chunks), found %d", jsChunks)
	}
}

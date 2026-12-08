package api

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/pion/webrtc/v4"

	"hypercord/server/internal/modules"
)

func dialTestWS(t *testing.T, tsURL, token string) *websocket.Conn {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, tsURL+"/api/ws-ticket", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		t.Fatalf("ws-ticket status=%d", resp.StatusCode)
	}
	var body struct {
		Ticket string `json:"ticket"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	wsURL := "ws" + strings.TrimPrefix(tsURL, "http") + "/ws?ticket=" + body.Ticket
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("ws dial: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close(websocket.StatusNormalClosure, "done") })
	return conn
}

func readWSEvent(t *testing.T, conn *websocket.Conn, wantType string, timeout time.Duration) map[string]any {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			t.Fatalf("timeout/error waiting for WS event %q: %v", wantType, err)
		}
		var env struct {
			Type    string         `json:"t"`
			Payload map[string]any `json:"payload"`
		}
		if err := json.Unmarshal(data, &env); err != nil {
			continue
		}
		if env.Type == wantType {
			return env.Payload
		}
	}
}

func sendWSEvent(t *testing.T, conn *websocket.Conn, msgType string, payload any) {
	t.Helper()
	rawPayload, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(map[string]any{
		"t":       msgType,
		"ts":      time.Now().Unix(),
		"payload": json.RawMessage(rawPayload),
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := conn.Write(ctx, websocket.MessageText, raw); err != nil {
		t.Fatalf("ws write %s: %v", msgType, err)
	}
}

func TestModularArchitectureRESTAndBuiltinGating(t *testing.T) {
	srv, handler := newTestServer(t, 10)
	adminToken := createTestSession(t, srv, "mod-admin", "admin")
	memberToken := createTestSession(t, srv, "mod-member", "member")

	// 1. GET /api/modules returns all built-ins + optional preinstalled plugins and API v2.0.
	rr := doJSON(t, handler, http.MethodGet, "/api/modules", memberToken, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /api/modules status=%d body=%s", rr.Code, rr.Body.String())
	}
	var listResp struct {
		APIVersion string                `json:"api_version"`
		Modules    []modules.ModuleState `json:"modules"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	expectedInitial := len(modules.BuiltinManifests()) + len(modules.OptionalPreinstalledManifests())
	if listResp.APIVersion != modules.CoreAPIVersion || len(listResp.Modules) != expectedInitial {
		t.Fatalf("unexpected modules bootstrap: api=%s count=%d want=%d", listResp.APIVersion, len(listResp.Modules), expectedInitial)
	}

	// 2. Non-admin cannot install or toggle modules (403).
	hybridManifest := modules.Manifest{
		ID:          "community.standup",
		Name:        "Standup Helper",
		Version:     "1.0.0",
		Kind:        modules.KindHybrid,
		APIVersion:  modules.CoreAPIVersion,
		Permissions: []modules.Permission{modules.PermUIRail, modules.PermServerKV, modules.PermEventsEmit},
		SettingsSchema: []modules.SettingField{
			{Key: "channel", Type: "string", Label: "Channel", Default: "general"},
		},
		Entrypoints: modules.Entrypoints{
			Client: &modules.ClientEntrypoint{Slot: "modal", ViewType: "declarative", Title: "Standup"},
			Server: &modules.ServerEntrypoint{Actions: []string{"ping", "kv.set", "kv.get", "event.emit"}},
		},
	}
	rr = doJSON(t, handler, http.MethodPost, "/api/modules", memberToken, hybridManifest)
	if rr.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for member module install, got %d", rr.Code)
	}

	// 3. Admin installs hybrid module, updates settings, uses isolated KV, invokes action, updates version, uninstalls.
	rr = doJSON(t, handler, http.MethodPost, "/api/modules", adminToken, hybridManifest)
	if rr.Code != http.StatusCreated {
		t.Fatalf("admin install module status=%d body=%s", rr.Code, rr.Body.String())
	}

	rr = doJSON(t, handler, http.MethodPut, "/api/modules/community.standup/settings", adminToken, map[string]any{
		"settings": map[string]any{"channel": "eng"},
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("update module settings status=%d body=%s", rr.Code, rr.Body.String())
	}

	// Isolated KV: user scope isolation prevents member from reading admin's private scope.
	rr = doJSON(t, handler, http.MethodPut, "/api/modules/community.standup/kv/note?scope=me", adminToken, map[string]any{
		"value": map[string]any{"text": "admin secret"},
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("set user KV status=%d body=%s", rr.Code, rr.Body.String())
	}
	adminUser, _ := srv.store.GetUserByUsername("mod-admin")
	rr = doJSON(t, handler, http.MethodGet, "/api/modules/community.standup/kv/note?scope=user:"+adminUser.UserID, memberToken, nil)
	if rr.Code != http.StatusForbidden {
		t.Fatalf("expected 403 reading another user's private module KV scope, got %d", rr.Code)
	}

	// Invoke server action on hybrid module.
	rr = doJSON(t, handler, http.MethodPost, "/api/modules/community.standup/actions/ping", memberToken, map[string]any{})
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), `"ok":true`) {
		t.Fatalf("invoke ping action status=%d body=%s", rr.Code, rr.Body.String())
	}

	// Update hybrid module preserves settings & KV.
	hybridManifest.Version = "1.1.0"
	rr = doJSON(t, handler, http.MethodPut, "/api/modules/community.standup", adminToken, hybridManifest)
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), `"1.1.0"`) {
		t.Fatalf("update module status=%d body=%s", rr.Code, rr.Body.String())
	}

	// Built-in delete is strictly forbidden (403).
	rr = doJSON(t, handler, http.MethodDelete, "/api/modules/"+modules.BuiltinKanbanID, adminToken, nil)
	if rr.Code != http.StatusForbidden {
		t.Fatalf("expected 403 deleting built-in module, got %d", rr.Code)
	}

	// Disabling built-in Kanban returns 503 on /api/kanban; re-enabling restores 200.
	rr = doJSON(t, handler, http.MethodPatch, "/api/modules/"+modules.BuiltinKanbanID+"/state", adminToken, map[string]any{"enabled": false})
	if rr.Code != http.StatusOK {
		t.Fatalf("disable kanban status=%d", rr.Code)
	}
	rr = doJSON(t, handler, http.MethodGet, "/api/kanban", memberToken, nil)
	if rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 on disabled kanban, got %d", rr.Code)
	}
	rr = doJSON(t, handler, http.MethodPatch, "/api/modules/"+modules.BuiltinKanbanID+"/state", adminToken, map[string]any{"enabled": true})
	if rr.Code != http.StatusOK {
		t.Fatalf("re-enable kanban status=%d", rr.Code)
	}
	rr = doJSON(t, handler, http.MethodGet, "/api/kanban", memberToken, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200 on re-enabled kanban, got %d", rr.Code)
	}

	// Disabling built-in MCP returns 503 on /mcp; re-enabling restores access.
	rr = doJSON(t, handler, http.MethodPatch, "/api/modules/"+modules.BuiltinMCPID+"/state", adminToken, map[string]any{"enabled": false})
	if rr.Code != http.StatusOK {
		t.Fatalf("disable mcp status=%d", rr.Code)
	}
	rr = doJSON(t, handler, http.MethodPost, "/mcp", "", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "ping"})
	if rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 on disabled /mcp, got %d", rr.Code)
	}
	rr = doJSON(t, handler, http.MethodPatch, "/api/modules/"+modules.BuiltinMCPID+"/state", adminToken, map[string]any{"enabled": true})
	if rr.Code != http.StatusOK {
		t.Fatalf("re-enable mcp status=%d", rr.Code)
	}

	// Uninstall third-party module succeeds.
	rr = doJSON(t, handler, http.MethodDelete, "/api/modules/community.standup", adminToken, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("uninstall third-party module status=%d body=%s", rr.Code, rr.Body.String())
	}
}

func TestVoiceChannelsPresenceACLAndPrivateDMs(t *testing.T) {
	srv, handler := newTestServer(t, 10)
	adminToken := createTestSession(t, srv, "v-admin", "admin")
	aliceToken := createTestSession(t, srv, "v-alice", "member")
	bobToken := createTestSession(t, srv, "v-bob", "member")
	aliceUser, _ := srv.store.GetUserByUsername("v-alice")
	bobUser, _ := srv.store.GetUserByUsername("v-bob")

	// 1. Private DM channel between Alice and Bob must NOT be visible/accessible to third-party Admin!
	rr := doJSON(t, handler, http.MethodPost, "/api/channels/dm", aliceToken, map[string]any{"user_id": bobUser.UserID})
	if rr.Code != http.StatusOK {
		t.Fatalf("create DM status=%d body=%s", rr.Code, rr.Body.String())
	}
	var dmCh struct {
		ChannelID string `json:"channel_id"`
		Kind      string `json:"kind"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &dmCh); err != nil || dmCh.Kind != "dm" {
		t.Fatalf("unexpected DM response: %s", rr.Body.String())
	}
	// Idempotent second call from Bob returns identical DM channel ID.
	rr2 := doJSON(t, handler, http.MethodPost, "/api/channels/dm", bobToken, map[string]any{"user_id": aliceUser.UserID})
	if rr2.Code != http.StatusOK || !strings.Contains(rr2.Body.String(), dmCh.ChannelID) {
		t.Fatalf("expected idempotent DM channel %s, got %s", dmCh.ChannelID, rr2.Body.String())
	}
	// Third-party admin cannot read Alice<->Bob DM messages (strict 2-party E2EE privacy).
	rrAdminDM := doJSON(t, handler, http.MethodGet, "/api/messages?channel_id="+dmCh.ChannelID, adminToken, nil)
	if rrAdminDM.Code != http.StatusNotFound {
		t.Fatalf("expected third-party admin blocked from private DM, got %d", rrAdminDM.Code)
	}

	// 2. Admin creates a restricted voice channel for Alice only.
	rrVoice := doJSON(t, handler, http.MethodPost, "/api/channels", adminToken, map[string]any{
		"name":             "Secret Lounge",
		"kind":             "voice",
		"max_participants": 5,
		"allowed_users":    []string{aliceUser.UserID},
	})
	if rrVoice.Code != http.StatusCreated {
		t.Fatalf("create voice channel status=%d body=%s", rrVoice.Code, rrVoice.Body.String())
	}
	var vch struct {
		ChannelID string `json:"channel_id"`
		Kind      string `json:"kind"`
	}
	_ = json.Unmarshal(rrVoice.Body.Bytes(), &vch)
	if vch.Kind != "voice" || !strings.HasPrefix(vch.ChannelID, "voice-") {
		t.Fatalf("unexpected voice channel: %+v", vch)
	}

	ts := httptest.NewServer(handler)
	defer ts.Close()

	aliceWS := dialTestWS(t, ts.URL, aliceToken)
	bobWS := dialTestWS(t, ts.URL, bobToken)

	// Drain initial voice.snapshot
	_ = readWSEvent(t, aliceWS, "voice.snapshot", 3*time.Second)
	_ = readWSEvent(t, bobWS, "voice.snapshot", 3*time.Second)

	// Bob tries to join Alice's restricted voice channel -> MUST get voice.error!
	sendWSEvent(t, bobWS, "voice.join", map[string]any{"channel_id": vch.ChannelID})
	errPayload := readWSEvent(t, bobWS, "voice.error", 3*time.Second)
	if errPayload["error"] != "channel access denied" {
		t.Fatalf("expected channel access denied for bob, got %+v", errPayload)
	}

	// Alice joins restricted voice channel -> gets voice.room_update with 1 participant.
	sendWSEvent(t, aliceWS, "voice.join", map[string]any{"channel_id": vch.ChannelID, "muted": false})
	upd := readWSEvent(t, aliceWS, "voice.room_update", 3*time.Second)
	parts, _ := upd["participants"].([]any)
	if len(parts) != 1 {
		t.Fatalf("expected 1 voice participant, got %+v", upd)
	}

	// GET /api/voice/rooms returns the room to Alice but hides it from Bob!
	rrAliceRooms := doJSON(t, handler, http.MethodGet, "/api/voice/rooms", aliceToken, nil)
	if !strings.Contains(rrAliceRooms.Body.String(), vch.ChannelID) {
		t.Fatalf("expected Alice to see voice room in /api/voice/rooms: %s", rrAliceRooms.Body.String())
	}
	rrBobRooms := doJSON(t, handler, http.MethodGet, "/api/voice/rooms", bobToken, nil)
	if strings.Contains(rrBobRooms.Body.String(), vch.ChannelID) {
		t.Fatalf("Bob must NOT see restricted voice room in /api/voice/rooms: %s", rrBobRooms.Body.String())
	}

	// Admin revokes Alice from the voice channel ACL -> Alice MUST be evicted live via voice.evicted!
	rrRevoke := doJSON(t, handler, http.MethodPatch, "/api/channels/"+vch.ChannelID, adminToken, map[string]any{
		"name":          "Secret Lounge",
		"allowed_users": []string{bobUser.UserID},
	})
	if rrRevoke.Code != http.StatusOK {
		t.Fatalf("revoke ACL status=%d body=%s", rrRevoke.Code, rrRevoke.Body.String())
	}
	evicted := readWSEvent(t, aliceWS, "voice.evicted", 3*time.Second)
	if evicted["channel_id"] != vch.ChannelID {
		t.Fatalf("expected voice.evicted for %s, got %+v", vch.ChannelID, evicted)
	}
}

func TestAdministrativeSFUEvictionHTTPAndWS(t *testing.T) {
	for _, reason := range []string{"channel_closed", "access_revoked", "permission_revoked"} {
		t.Run(reason, func(t *testing.T) {
			srv, handler := newTestServer(t, 5)
			srv.hub.SetSFUICEServersProvider(nil)
			srv.hub.SetSFUICEServers([]webrtc.ICEServer{})
			t.Cleanup(srv.hub.CloseSFU)
			adminToken := createTestSession(t, srv, "eviction-admin", "admin")
			token := createTestSession(t, srv, "eviction-member", "member")
			member, err := srv.store.GetUserByUsername("eviction-member")
			if err != nil {
				t.Fatal(err)
			}
			admin, err := srv.store.GetUserByUsername("eviction-admin")
			if err != nil {
				t.Fatal(err)
			}
			rr := doJSON(t, handler, http.MethodPost, "/api/channels", adminToken, map[string]any{
				"name": "Eviction fixture", "kind": "voice", "max_participants": 4,
				"allowed_users": []string{member.UserID},
			})
			if rr.Code != http.StatusCreated {
				t.Fatalf("create channel: %d %s", rr.Code, rr.Body.String())
			}
			var channel struct {
				ID string `json:"channel_id"`
			}
			if err := json.Unmarshal(rr.Body.Bytes(), &channel); err != nil || channel.ID == "" {
				t.Fatal("missing channel ID")
			}
			room := "room_" + channel.ID
			ts := httptest.NewServer(handler)
			defer ts.Close()
			conn := dialTestWS(t, ts.URL, token)
			readWSEvent(t, conn, "voice.snapshot", 3*time.Second)
			sendWSEvent(t, conn, "voice.join", map[string]any{"channel_id": channel.ID})
			update := readWSEvent(t, conn, "voice.room_update", 3*time.Second)
			if parts, ok := update["participants"].([]any); !ok || len(parts) != 1 {
				t.Fatal("voice roster admission failed")
			}
			pc, err := webrtc.NewPeerConnection(webrtc.Configuration{})
			if err != nil {
				t.Fatal(err)
			}
			defer pc.Close()
			if _, err := pc.AddTransceiverFromKind(webrtc.RTPCodecTypeAudio, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionRecvonly}); err != nil {
				t.Fatal(err)
			}
			offer, err := pc.CreateOffer(nil)
			if err != nil {
				t.Fatal(err)
			}
			if err := pc.SetLocalDescription(offer); err != nil {
				t.Fatal(err)
			}
			sendWSEvent(t, conn, "sfu.join", map[string]any{"room_id": room, "sdp": offer.SDP})
			answer := readWSEvent(t, conn, "sfu.answer", 5*time.Second)
			sdp, ok := answer["sdp"].(string)
			if !ok || answer["room_id"] != room {
				t.Fatal("invalid SFU answer")
			}
			if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: sdp}); err != nil {
				t.Fatal(err)
			}
			if srv.hub.SFUMetrics().ActivePeers != 1 {
				t.Fatal("initial SFU admission missing")
			}
			method, voiceReason := http.MethodDelete, "channel_deleted"
			path := "/api/channels/" + channel.ID
			body := []byte(nil)
			if reason == "access_revoked" {
				method, voiceReason = http.MethodPatch, "access_revoked"
				body, err = json.Marshal(map[string]any{"name": "Eviction fixture", "allowed_users": []string{admin.UserID}})
				if err != nil {
					t.Fatal(err)
				}
			}
			if reason == "permission_revoked" {
				method, voiceReason = http.MethodPatch, "permission_revoked"
				path = "/api/admin/users/" + member.UserID + "/permissions"
				body, err = json.Marshal(map[string]any{"permissions": map[string]bool{"can_use_voice": false}})
				if err != nil {
					t.Fatal(err)
				}
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			req, err := http.NewRequestWithContext(ctx, method, ts.URL+path, bytes.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer "+adminToken)
			req.Header.Set("Content-Type", "application/json")
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("admin mutation returned %d", resp.StatusCode)
			}
			if srv.hub.SFUMetrics().ActivePeers != 0 {
				t.Fatal("administrative SFU cleanup incomplete")
			}
			allowed, err := srv.store.CanUserAccessChannel(channel.ID, member.UserID, "member")
			if reason == "access_revoked" && (err != nil || allowed) {
				t.Fatalf("ACL still grants access: %v %v", allowed, err)
			}
			if reason == "channel_closed" {
				if _, err := srv.store.GetChannel(channel.ID); err == nil {
					t.Fatal("channel still exists")
				}
			}
			if reason == "permission_revoked" {
				current, err := srv.store.GetUserByID(member.UserID)
				if err != nil || current.Permissions.CanUseVoice {
					t.Fatalf("voice permission still granted: %v", err)
				}
			}
			sendWSEvent(t, conn, "ping", nil)
			readCtx, stop := context.WithTimeout(context.Background(), 5*time.Second)
			defer stop()
			sfuCount, voiceCount := 0, 0
			for {
				_, raw, err := conn.Read(readCtx)
				if err != nil {
					t.Fatal(err)
				}
				var event struct {
					Type    string         `json:"t"`
					Payload map[string]any `json:"payload"`
				}
				if err := json.Unmarshal(raw, &event); err != nil {
					t.Fatal(err)
				}
				switch event.Type {
				case "sfu.evicted":
					sfuCount++
					if event.Payload["room_id"] != room || event.Payload["reason"] != reason {
						t.Fatalf("incorrect SFU eviction: %v", event.Payload)
					}
				case "voice.evicted":
					voiceCount++
					if event.Payload["reason"] != voiceReason {
						t.Fatalf("incorrect voice eviction: %v", event.Payload)
					}
					if reason == "permission_revoked" {
						if _, exists := event.Payload["channel_id"]; exists {
							t.Fatalf("permission eviction changed payload: %v", event.Payload)
						}
					} else if event.Payload["channel_id"] != channel.ID {
						t.Fatalf("incorrect voice eviction room: %v", event.Payload)
					}
				case "pong":
					wantSFU := 1
					if reason == "permission_revoked" {
						wantSFU = 0 // This path has always emitted only voice.evicted.
					}
					if sfuCount != wantSFU || voiceCount != 1 {
						t.Fatalf("missing or duplicate administrative controls: SFU=%d voice=%d", sfuCount, voiceCount)
					}
					return
				}
			}
		})
	}
}

func TestSoundpadFXTriggerAndSharedMediaComprehensive(t *testing.T) {
	srv, handler := newTestServer(t, 10)
	aliceToken := createTestSession(t, srv, "sm-alice", "member")
	bobToken := createTestSession(t, srv, "sm-bob", "member")

	ts := httptest.NewServer(handler)
	defer ts.Close()
	aliceWS := dialTestWS(t, ts.URL, aliceToken)
	bobWS := dialTestWS(t, ts.URL, bobToken)

	// Kanban 24826b50 regression: soundpad fx.trigger with valid sound_id MUST broadcast!
	sendWSEvent(t, aliceWS, "fx.trigger", map[string]any{
		"effect":     "soundpad",
		"channel_id": "general",
		"sound_id":   "snd-test-123",
		"sound_name": "Airhorn",
	})
	fx := readWSEvent(t, bobWS, "fx.trigger", 3*time.Second)
	if fx["effect"] != "soundpad" || fx["sound_id"] != "snd-test-123" {
		t.Fatalf("expected soundpad fx.trigger broadcast, got %+v", fx)
	}

	// Kanban 01ac3235 comprehensive Shared Media Player tests:
	// 1) Upload valid MP3 payload to /api/media/upload.
	var mpBuf bytes.Buffer
	mw := multipart.NewWriter(&mpBuf)
	_ = mw.WriteField("channel_id", "general")
	fw, err := mw.CreateFormFile("file", "track.mp3")
	if err != nil {
		t.Fatal(err)
	}
	// Minimal valid MP3 frame sync header + payload
	mp3Bytes := append([]byte{0xFF, 0xFB, 0x90, 0x64}, bytes.Repeat([]byte{0xAA}, 4096)...)
	_, _ = fw.Write(mp3Bytes)
	_ = mw.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/media/upload?channel_id=general", &mpBuf)
	req.Header.Set("Authorization", "Bearer "+aliceToken)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK && rr.Code != http.StatusCreated {
		t.Fatalf("shared media upload status=%d body=%s", rr.Code, rr.Body.String())
	}
	var upResp struct {
		ID  string `json:"id"`
		URL string `json:"url"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &upResp); err != nil || upResp.URL == "" {
		t.Fatalf("unexpected upload resp: %s", rr.Body.String())
	}

	// 2) Reject disallowed extension (.html / .exe)
	var badBuf bytes.Buffer
	badW := multipart.NewWriter(&badBuf)
	_ = badW.WriteField("channel_id", "general")
	badFW, _ := badW.CreateFormFile("file", "evil.html")
	_, _ = badFW.Write([]byte("<script>alert(1)</script>"))
	_ = badW.Close()
	badReq := httptest.NewRequest(http.MethodPost, "/api/media/upload?channel_id=general", &badBuf)
	badReq.Header.Set("Authorization", "Bearer "+aliceToken)
	badReq.Header.Set("Content-Type", badW.FormDataContentType())
	badRR := httptest.NewRecorder()
	handler.ServeHTTP(badRR, badReq)
	if badRR.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for disallowed .html upload, got %d", badRR.Code)
	}

	// 3) Range download returns 206 Partial Content with exact bytes!
	dlReq := httptest.NewRequest(http.MethodGet, upResp.URL, nil)
	dlReq.Header.Set("Authorization", "Bearer "+bobToken)
	dlReq.Header.Set("Range", "bytes=0-15")
	dlRR := httptest.NewRecorder()
	handler.ServeHTTP(dlRR, dlReq)
	if dlRR.Code != http.StatusPartialContent || dlRR.Body.Len() != 16 {
		t.Fatalf("expected 206 Partial Content (16 bytes), got code=%d len=%d", dlRR.Code, dlRR.Body.Len())
	}

	// 4) WS media.sync load/play/pause/seek/queue/close + GET /api/media/state
	sendWSEvent(t, aliceWS, "media.sync", map[string]any{
		"channel_id": "general",
		"action":     "load",
		"url":        upResp.URL,
		"title":      "track.mp3",
		"time":       12.5,
		"queue":      []map[string]string{{"url": upResp.URL, "title": "track.mp3"}},
	})
	syncEv := readWSEvent(t, bobWS, "media.sync", 3*time.Second)
	if syncEv["action"] != "load" || syncEv["url"] != upResp.URL {
		t.Fatalf("unexpected media.sync broadcast: %+v", syncEv)
	}

	stateRR := doJSON(t, handler, http.MethodGet, "/api/media/state?channel_id=general", bobToken, nil)
	if stateRR.Code != http.StatusOK || !strings.Contains(stateRR.Body.String(), upResp.URL) {
		t.Fatalf("GET /api/media/state failed: %d %s", stateRR.Code, stateRR.Body.String())
	}

	// Close clears shared media state cleanly.
	sendWSEvent(t, aliceWS, "media.sync", map[string]any{
		"channel_id": "general",
		"action":     "close",
		"time":       0,
	})
	closeEv := readWSEvent(t, bobWS, "media.sync", 3*time.Second)
	if closeEv["action"] != "close" {
		t.Fatalf("expected close media.sync, got %+v", closeEv)
	}
	stateAfterRR := doJSON(t, handler, http.MethodGet, "/api/media/state?channel_id=general", bobToken, nil)
	if !strings.Contains(stateAfterRR.Body.String(), `"state":null`) {
		t.Fatalf("expected null state after close, got %s", stateAfterRR.Body.String())
	}
}

func TestSSHMetricsJSONCounterFallback(t *testing.T) {
	srv, _ := newTestServer(t, 10)
	jsonPath := filepath.Join(t.TempDir(), "ssh-failed-count.json")
	if err := os.WriteFile(jsonPath, []byte(`{"since_boot": 7, "total": 42}`), 0o600); err != nil {
		t.Fatal(err)
	}
	srv.cfg.SSHAuthLogPath = jsonPath
	m := srv.getSSHFailureMetrics()
	if !m.Available || m.SinceBoot != 7 || m.Total != 42 {
		t.Fatalf("expected Available=true SinceBoot=7 Total=42, got %+v", m)
	}
}

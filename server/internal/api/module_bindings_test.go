package api

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"hypercord/server/internal/modules"
)

func TestDynamicModuleBindingsSoundpadHTTPWSAndSettingsGating(t *testing.T) {
	srv, handler := newTestServer(t, 10)
	adminToken := createTestSession(t, srv, "mod-bind-admin", "admin")
	memberToken := createTestSession(t, srv, "mod-bind-member", "member")

	// 1. Soundpad HTTP route is dynamically mounted and enabled by default.
	rr := doJSON(t, handler, http.MethodGet, "/api/soundpad", memberToken, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected GET /api/soundpad 200 when enabled, got %d: %s", rr.Code, rr.Body.String())
	}

	// 2. Member cannot disable global server/hybrid module state (403).
	rr = doJSON(t, handler, http.MethodPatch, "/api/modules/"+modules.BuiltinSoundpadID+"/state", memberToken, map[string]any{
		"enabled": false,
	})
	if rr.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for member disabling builtin.soundpad, got %d", rr.Code)
	}

	// 3. Admin disables builtin.soundpad -> HTTP routes return 503 Service Unavailable.
	rr = doJSON(t, handler, http.MethodPatch, "/api/modules/"+modules.BuiltinSoundpadID+"/state", adminToken, map[string]any{
		"enabled": false,
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200 for admin disabling builtin.soundpad, got %d: %s", rr.Code, rr.Body.String())
	}
	rr = doJSON(t, handler, http.MethodGet, "/api/soundpad", memberToken, nil)
	if rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 for GET /api/soundpad when disabled, got %d", rr.Code)
	}
	if !strings.Contains(rr.Body.String(), modules.BuiltinSoundpadID) {
		t.Fatalf("expected disabled response to name %s, got %s", modules.BuiltinSoundpadID, rr.Body.String())
	}

	// 4. WS fx.trigger soundpad is gated when builtin.soundpad is disabled, while non-soundpad FX still work.
	ts := httptest.NewServer(handler)
	defer ts.Close()
	wsAdmin := dialTestWS(t, ts.URL, adminToken)
	defer wsAdmin.CloseNow()
	wsMember := dialTestWS(t, ts.URL, memberToken)
	defer wsMember.CloseNow()

	sendWSEvent(t, wsAdmin, "fx.trigger", map[string]any{
		"effect":     "soundpad",
		"channel_id": "general",
		"sound_id":   "builtin:airhorn",
		"sound_name": "Airhorn",
	})
	// Follow immediately with a non-soundpad chat effect; member MUST receive goyda and NOT the blocked soundpad event.
	sendWSEvent(t, wsAdmin, "fx.trigger", map[string]any{
		"effect":     "goyda",
		"channel_id": "general",
	})
	ev := readWSEvent(t, wsMember, "fx.trigger", 3*time.Second)
	if ev["effect"] != "goyda" {
		t.Fatalf("expected blocked soundpad trigger to be dropped and goyda delivered, got %+v", ev)
	}

	// 5. Re-enable builtin.soundpad -> HTTP 200 & WS soundpad.trigger restored.
	rr = doJSON(t, handler, http.MethodPatch, "/api/modules/"+modules.BuiltinSoundpadID+"/state", adminToken, map[string]any{
		"enabled": true,
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("re-enable soundpad failed: %d %s", rr.Code, rr.Body.String())
	}
	sendWSEvent(t, wsAdmin, "fx.trigger", map[string]any{
		"effect":     "soundpad",
		"channel_id": "general",
		"sound_id":   "builtin:airhorn",
		"sound_name": "Airhorn",
	})
	ev2 := readWSEvent(t, wsMember, "fx.trigger", 3*time.Second)
	if ev2["effect"] != "soundpad" || ev2["sound_id"] != "builtin:airhorn" {
		t.Fatalf("expected soundpad fx.trigger after re-enable, got %+v", ev2)
	}

	// 6. Module setting allow_custom_uploads=false blocks uploads (403).
	rr = doJSON(t, handler, http.MethodPut, "/api/modules/"+modules.BuiltinSoundpadID+"/settings", adminToken, map[string]any{
		"settings": map[string]any{"allow_custom_uploads": false},
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("update soundpad settings failed: %d %s", rr.Code, rr.Body.String())
	}
	rr = doJSON(t, handler, http.MethodPost, "/api/soundpad", memberToken, map[string]any{
		"name":     "Blocked Clip",
		"mime":     "audio/mpeg",
		"data_b64": base64.StdEncoding.EncodeToString([]byte("ID3test-audio")),
	})
	if rr.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when allow_custom_uploads=false, got %d: %s", rr.Code, rr.Body.String())
	}

	// 7. Action endpoint works for builtin.soundpad ("sounds.list").
	rr = doJSON(t, handler, http.MethodPost, "/api/modules/"+modules.BuiltinSoundpadID+"/actions/sounds.list", memberToken, map[string]any{
		"payload": map[string]any{},
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("soundpad sounds.list action failed: %d %s", rr.Code, rr.Body.String())
	}
	var actionResp map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &actionResp); err != nil {
		t.Fatal(err)
	}
	if _, ok := actionResp["result"]; !ok {
		t.Fatalf("expected result in soundpad action response: %+v", actionResp)
	}
}

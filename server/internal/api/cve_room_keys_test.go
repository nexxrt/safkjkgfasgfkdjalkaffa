package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"hypercord/server/internal/store"
)

func TestCVERoomKeyPoisoningHardening(t *testing.T) {
	srv, h := newTestServer(t, 10)

	adminTok := createTestSession(t, srv, "cve-admin", "admin")
	memberTok := createTestSession(t, srv, "cve-bob", "member")
	adminUser, err := srv.store.GetUserByUsername("cve-admin")
	if err != nil {
		t.Fatalf("get admin: %v", err)
	}
	memberUser, err := srv.store.GetUserByUsername("cve-bob")
	if err != nil {
		t.Fatalf("get member: %v", err)
	}
	adminID := adminUser.UserID
	memberID := memberUser.UserID

	validSealed1 := `{"epk":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","n":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","c":"ccccccccccccccccccccccccccccccccccccccccccc"}`
	poisonSealed := `{"epk":"zzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzz","n":"yyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyy","c":"xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx"}`

	// 1. Non-admin member attempting to poison admin's or own room keys MUST get 403 Forbidden.
	for _, targetID := range []string{adminID, memberID} {
		body, _ := json.Marshal(map[string]any{
			"keys": []map[string]any{{
				"epoch":              1,
				"user_id":            targetID,
				"encrypted_room_key": poisonSealed,
			}},
		})
		req := httptest.NewRequest(http.MethodPost, "/api/room/keys", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+memberTok)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("member POST /api/room/keys target=%s status=%d, want 403 (body=%s)", targetID, rec.Code, rec.Body.String())
		}
	}

	// Verify zero keys were written by member.
	if keys, err := srv.store.GetRoomKeysForUser(adminID); err != nil || len(keys) != 0 {
		t.Fatalf("expected 0 room keys for admin after blocked member write, got %d (%v)", len(keys), err)
	}

	// 2. Admin legitimate grant of epochs 1 and 2 succeeds.
	validBatch, _ := json.Marshal(map[string]any{
		"keys": []map[string]any{
			{"epoch": 1, "user_id": memberID, "encrypted_room_key": validSealed1},
			{"epoch": 2, "user_id": memberID, "encrypted_room_key": validSealed1},
			{"epoch": 2, "user_id": adminID, "encrypted_room_key": validSealed1},
		},
	})
	req := httptest.NewRequest(http.MethodPost, "/api/room/keys", bytes.NewReader(validBatch))
	req.Header.Set("Authorization", "Bearer "+adminTok)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin valid POST /api/room/keys status=%d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}

	// 3. Append-only immutability: re-submitting epoch 1 with different ciphertext MUST NOT overwrite existing row!
	overwriteBatch, _ := json.Marshal(map[string]any{
		"keys": []map[string]any{
			{"epoch": 1, "user_id": memberID, "encrypted_room_key": poisonSealed},
		},
	})
	req = httptest.NewRequest(http.MethodPost, "/api/room/keys", bytes.NewReader(overwriteBatch))
	req.Header.Set("Authorization", "Bearer "+adminTok)
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("idempotent POST /api/room/keys status=%d, want 200", rec.Code)
	}
	storedKeys, err := srv.store.GetRoomKeysForUser(memberID)
	if err != nil || len(storedKeys) != 2 {
		t.Fatalf("expected 2 stored room keys for member, got %d (%v)", len(storedKeys), err)
	}
	if storedKeys[0].EncryptedRoomKey != validSealed1 {
		t.Fatalf("CVE regression: existing epoch 1 room key was overwritten! got %q", storedKeys[0].EncryptedRoomKey)
	}

	// 4. Epoch-jump DoS (epoch 999999), invalid envelope, oversized envelope, unknown target user MUST get 400.
	badCases := []struct {
		name    string
		payload map[string]any
	}{
		{
			name: "epoch_jump_dos",
			payload: map[string]any{"keys": []map[string]any{
				{"epoch": 999999, "user_id": memberID, "encrypted_room_key": validSealed1},
			}},
		},
		{
			name: "invalid_envelope_json",
			payload: map[string]any{"keys": []map[string]any{
				{"epoch": 3, "user_id": memberID, "encrypted_room_key": "not-json"},
			}},
		},
		{
			name: "oversized_envelope",
			payload: map[string]any{"keys": []map[string]any{
				{"epoch": 3, "user_id": memberID, "encrypted_room_key": `{"epk":"a","n":"b","c":"` + strings.Repeat("x", 5000) + `"}`},
			}},
		},
		{
			name: "unknown_target_user",
			payload: map[string]any{"keys": []map[string]any{
				{"epoch": 3, "user_id": "nonexistent-user-id", "encrypted_room_key": validSealed1},
			}},
		},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			b, _ := json.Marshal(tc.payload)
			r := httptest.NewRequest(http.MethodPost, "/api/room/keys", bytes.NewReader(b))
			r.Header.Set("Authorization", "Bearer "+adminTok)
			r.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("%s: status=%d, want 400 (body=%s)", tc.name, w.Code, w.Body.String())
			}
		})
	}

	// 5. SaveMCPKeyRoomKeys append-only immutability check.
	e2eePub := bytes.Repeat([]byte{0x42}, 32)
	keyRec := store.MCPAPIKey{
		KeyID:       "mcp-cve-key-1",
		OwnerUserID: adminID,
		Name:        "e2ee-key",
		KeyPrefix:   "hcmcp_cve1",
		KeyHash:     strings.Repeat("1", 64),
		Scopes:      []string{"chat:read"},
		E2EEPubkey:  e2eePub,
		CreatedBy:   adminID,
		CreatedAt:   time.Now().Unix(),
	}
	if err := srv.store.CreateMCPAPIKey(keyRec); err != nil {
		t.Fatalf("CreateMCPAPIKey: %v", err)
	}
	if err := srv.store.SaveMCPKeyRoomKeys(keyRec.KeyID, []store.RoomKey{
		{Epoch: 1, UserID: keyRec.KeyID, EncryptedRoomKey: validSealed1, GrantedBy: adminID, CreatedAt: time.Now().Unix()},
	}); err != nil {
		t.Fatalf("SaveMCPKeyRoomKeys initial: %v", err)
	}
	if err := srv.store.SaveMCPKeyRoomKeys(keyRec.KeyID, []store.RoomKey{
		{Epoch: 1, UserID: keyRec.KeyID, EncryptedRoomKey: poisonSealed, GrantedBy: adminID, CreatedAt: time.Now().Unix()},
	}); err != nil {
		t.Fatalf("SaveMCPKeyRoomKeys second: %v", err)
	}
	mcpKeys, err := srv.store.GetMCPKeyRoomKeys(keyRec.KeyID)
	if err != nil || len(mcpKeys) != 1 || mcpKeys[0].EncryptedRoomKey != validSealed1 {
		t.Fatalf("CVE regression: mcp_key_room_keys epoch 1 was overwritten! got %+v (%v)", mcpKeys, err)
	}
}

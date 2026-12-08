package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"hypercord/server/internal/store"
)

func TestAdminPerUserPermissionsAndEnforcement(t *testing.T) {
	srv, h := newTestServer(t, 10)
	adminTok := createTestSession(t, srv, "perm-admin", "admin")
	memberTok := createTestSession(t, srv, "perm-bob", "member")
	memberUser, err := srv.store.GetUserByUsername("perm-bob")
	if err != nil {
		t.Fatalf("get member: %v", err)
	}

	// 1. Non-admin cannot edit permissions.
	rec := doPR4JSON(t, h, http.MethodPatch, "/api/admin/users/"+memberUser.UserID+"/permissions", memberTok, map[string]any{
		"permissions": map[string]bool{"can_create_channels": true},
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("member PATCH permissions = %d, want 403", rec.Code)
	}

	// 2. Unknown permission key rejected fail-closed with 400.
	rec = doPR4JSON(t, h, http.MethodPatch, "/api/admin/users/"+memberUser.UserID+"/permissions", adminTok, map[string]any{
		"permissions": map[string]bool{"can_nuke_server": true},
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown permission key = %d, want 400", rec.Code)
	}

	// 3. Before grant, member cannot create channel.
	rec = doPR4JSON(t, h, http.MethodPost, "/api/channels", memberTok, map[string]any{"name": "member-chan", "kind": "text"})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("member create channel before grant = %d, want 403", rec.Code)
	}

	// 4. Admin grants can_create_channels and revokes can_upload_files & can_manage_kanban.
	rec = doPR4JSON(t, h, http.MethodPatch, "/api/admin/users/"+memberUser.UserID+"/permissions", adminTok, map[string]any{
		"permissions": map[string]bool{
			"can_create_channels": true,
			"can_upload_files":    false,
			"can_manage_kanban":   false,
		},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("admin PATCH permissions = %d (%s), want 200", rec.Code, rec.Body.String())
	}

	// 5. Member can now create channel, but is blocked from file upload and kanban create.
	rec = doPR4JSON(t, h, http.MethodPost, "/api/channels", memberTok, map[string]any{"name": "member-chan", "kind": "text"})
	if rec.Code != http.StatusOK && rec.Code != http.StatusCreated {
		t.Fatalf("member create channel after grant = %d (%s), want 200/201", rec.Code, rec.Body.String())
	}
	rec = doPR4JSON(t, h, http.MethodPost, "/api/files", memberTok, map[string]any{"size": 100, "chunk_count": 1})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("member file upload after revoke = %d, want 403", rec.Code)
	}
	rec = doPR4JSON(t, h, http.MethodPost, "/api/kanban", memberTok, map[string]any{"title": "Blocked task"})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("member kanban create after revoke = %d, want 403", rec.Code)
	}

	// 6. GET /api/users/me/permissions returns live resolved permissions.
	req := httptest.NewRequest(http.MethodGet, "/api/users/me/permissions", nil)
	req.Header.Set("Authorization", "Bearer "+memberTok)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/users/me/permissions = %d, want 200", w.Code)
	}
	var permResp struct {
		Role        string                `json:"role"`
		Permissions store.UserPermissions `json:"permissions"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &permResp); err != nil {
		t.Fatalf("decode permissions: %v", err)
	}
	if !permResp.Permissions.CanCreateChannels || permResp.Permissions.CanUploadFiles || permResp.Permissions.CanManageKanban {
		t.Fatalf("unexpected resolved permissions: %+v", permResp.Permissions)
	}
}

func TestCombinedAuthorityPatchRollsBackOnWriteFailure(t *testing.T) {
	srv, h := newTestServer(t, 10)
	adminToken := createTestSession(t, srv, "atomic-admin", "admin")
	memberToken := createTestSession(t, srv, "atomic-member", "member")
	member, err := srv.store.GetUserByUsername("atomic-member")
	if err != nil {
		t.Fatal(err)
	}
	// Fail the permission write in SQLite after the role update is attempted.
	if _, err := srv.store.DB.Exec(`CREATE TRIGGER reject_test_permission_write BEFORE UPDATE OF permissions_json ON users BEGIN SELECT RAISE(ABORT, 'synthetic write failure'); END`); err != nil {
		t.Fatal(err)
	}
	path := "/api/admin/users/" + member.UserID + "/permissions"
	body := map[string]any{"role": "admin", "permissions": map[string]bool{"can_upload_files": false}}
	if rec := doJSON(t, h, http.MethodPatch, path, adminToken, body); rec.Code != http.StatusInternalServerError {
		t.Fatalf("failed combined update returned %d", rec.Code)
	}
	after, err := srv.store.GetUserByID(member.UserID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Role != member.Role || after.PermissionsJSON != member.PermissionsJSON {
		t.Fatalf("failed update committed partial authority: role=%s", after.Role)
	}
	if rec := doJSON(t, h, http.MethodPost, "/api/channels", memberToken, map[string]any{"name": "blocked", "kind": "text"}); rec.Code != http.StatusForbidden {
		t.Fatalf("member unexpectedly authorized after rollback: %d", rec.Code)
	}
	if _, err := srv.store.DB.Exec("DROP TRIGGER reject_test_permission_write"); err != nil {
		t.Fatal(err)
	}
	if rec := doJSON(t, h, http.MethodPatch, path, adminToken, body); rec.Code != http.StatusOK {
		t.Fatalf("valid combined update returned %d", rec.Code)
	}
	after, err = srv.store.GetUserByID(member.UserID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Role != "admin" || store.ResolveUserPermissions("member", after.PermissionsJSON).CanUploadFiles {
		t.Fatalf("valid combined patch not committed")
	}
}

func TestSystemCallEndedMessageIsImmutableAndSenderless(t *testing.T) {
	srv, h := newTestServer(t, 10)
	adminTok := createTestSession(t, srv, "sys-admin", "admin")
	memberTok := createTestSession(t, srv, "sys-bob", "member")
	adminUser, _ := srv.store.GetUserByUsername("sys-admin")
	memberUser, _ := srv.store.GetUserByUsername("sys-bob")

	// Create a DM channel between admin and bob.
	dmRec := doPR4JSON(t, h, http.MethodPost, "/api/channels/dm", adminTok, map[string]any{"user_id": memberUser.UserID})
	if dmRec.Code != http.StatusOK && dmRec.Code != http.StatusCreated {
		t.Fatalf("create DM = %d (%s)", dmRec.Code, dmRec.Body.String())
	}
	var dmResp struct {
		ChannelID string `json:"channel_id"`
	}
	_ = json.Unmarshal(dmRec.Body.Bytes(), &dmResp)

	// Reject system call_ended in non-DM channel (#general).
	if _, _, err := srv.store.InsertSystemMessageForUser(adminUser.UserID, "admin", store.Message{
		MessageID:      "sys-bad-ch",
		ChannelID:      "general",
		SenderDeviceID: "dev-1",
		KeyEpoch:       1,
		Ciphertext:     "ct",
		Nonce:          "nn",
		CreatedAt:      time.Now().Unix(),
		IsSystem:       true,
		SystemType:     "call_ended",
	}); err == nil {
		t.Fatalf("expected InsertSystemMessageForUser to reject non-DM channel")
	}

	// Insert valid system call_ended in DM channel.
	seq, inserted, err := srv.store.InsertSystemMessageForUser(memberUser.UserID, "member", store.Message{
		MessageID:      "sys-call-1",
		ChannelID:      dmResp.ChannelID,
		SenderDeviceID: "dev-bob",
		KeyEpoch:       1,
		Ciphertext:     "ct-call",
		Nonce:          "nn-call",
		CreatedAt:      time.Now().Unix(),
		IsSystem:       true,
		SystemType:     "call_ended",
	})
	if err != nil || !inserted || seq <= 0 {
		t.Fatalf("InsertSystemMessageForUser failed: seq=%d inserted=%v err=%v", seq, inserted, err)
	}

	stored, err := srv.store.GetMessageByID("sys-call-1")
	if err != nil {
		t.Fatalf("GetMessageByID: %v", err)
	}
	if !stored.IsSystem || stored.SystemType != "call_ended" || stored.SenderUserID != "" {
		t.Fatalf("expected senderless immutable system message, got %+v", stored)
	}

	// Neither member nor admin may edit, delete, or pin a system call_ended message!
	if err := srv.store.EditMessageForUser("sys-call-1", memberUser.UserID, "member", "tampered", "nn2", time.Now().Unix()); err == nil {
		t.Fatalf("expected member edit of system message to fail")
	}
	if err := srv.store.DeleteMessageForUser("sys-call-1", memberUser.UserID, "member"); err == nil {
		t.Fatalf("expected member delete of system message to fail")
	}
	if err := srv.store.DeleteMessageForUser("sys-call-1", adminUser.UserID, "admin"); err == nil {
		t.Fatalf("expected admin delete of system message to fail")
	}
	if err := srv.store.PinMessageForUser("sys-call-1", adminUser.UserID, "admin", true); err == nil {
		t.Fatalf("expected admin pin of system message to fail")
	}

	// Confirm message survived untouched and is returned over GET /api/messages.
	_ = memberTok
	req := httptest.NewRequest(http.MethodGet, "/api/messages?channel_id="+dmResp.ChannelID, nil)
	req.Header.Set("Authorization", "Bearer "+adminTok)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte(`"is_system":true`)) {
		t.Fatalf("expected GET /api/messages to include is_system:true, got %d %s", rec.Code, rec.Body.String())
	}
}

func TestReferrerPolicyAllowsYouTubeEmbedsWhileKeepingAPIStrict(t *testing.T) {
	_, h := newTestServer(t, 10)

	// SPA root sends strict-origin-when-cross-origin so YouTube embeds do not fail with Error 153.
	recSPA := httptest.NewRecorder()
	h.ServeHTTP(recSPA, httptest.NewRequest(http.MethodGet, "/", nil))
	if got := recSPA.Header().Get("Referrer-Policy"); got != "strict-origin-when-cross-origin" {
		t.Fatalf("SPA Referrer-Policy = %q, want strict-origin-when-cross-origin", got)
	}

	// API and captcha endpoints keep strict no-referrer.
	for _, path := range []string{"/api/auth/status", "/captcha"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if got := rec.Header().Get("Referrer-Policy"); got != "no-referrer" {
			t.Fatalf("%s Referrer-Policy = %q, want no-referrer", path, got)
		}
	}
}

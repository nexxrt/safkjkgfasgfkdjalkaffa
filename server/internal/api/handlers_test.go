package api

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"

	"hypercord/server/internal/auth"
	"hypercord/server/internal/config"
	"hypercord/server/internal/store"
	"hypercord/server/internal/totp"
	"hypercord/server/internal/ws"
)

func newTestServer(t *testing.T, maxUsers int) (*Server, http.Handler) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	cfg := config.Config{
		DataDir:           dir,
		SetupToken:        "secret-setup-token",
		MaxUsers:          maxUsers,
		MaxBots:           10,
		MCPEnabled:        true,
		StorageQuotaBytes: 1024 * 1024 * 100,
		MaxFileBytes:      1024 * 1024 * 10,
		FileTTLDays:       30,
	}
	log := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	am := auth.NewManager()
	hub := ws.NewHub(st, log)
	srv := NewServer(cfg, st, am, hub, log)
	return srv, srv.Routes()
}

func doJSON(t *testing.T, h http.Handler, method, path, token string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

func createTestSession(t *testing.T, srv *Server, username, role string) string {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	identityPub := make([]byte, 32)
	if _, err := rand.Read(identityPub); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Unix()
	userID := uuid.NewString()
	deviceID := uuid.NewString()
	if err := srv.store.CreateUserAndDevice(store.User{
		UserID:         userID,
		Username:       username,
		Role:           role,
		KdfSalt:        "test-salt",
		AuthPubkey:     pub,
		IdentityPubkey: identityPub,
		EncKeyBundle:   "test-encrypted-bundle",
		CreatedAt:      now,
	}, store.Device{
		DeviceID:   deviceID,
		UserID:     userID,
		DeviceName: "test device",
		CreatedAt:  now,
		LastSeenAt: now,
	}, nil); err != nil {
		t.Fatalf("create test user %q: %v", username, err)
	}
	raw, hash, err := auth.NewToken()
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.store.CreateSession(hash, userID, deviceID, time.Now().Add(auth.SessionTTL).Unix()); err != nil {
		t.Fatalf("create test session for %q: %v", username, err)
	}
	return raw
}

func doRaw(t *testing.T, h http.Handler, method, path, token string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

func createAndCompleteTestUpload(t *testing.T, h http.Handler, token string, payload []byte) string {
	t.Helper()
	created := doJSON(t, h, http.MethodPost, "/api/files", token, map[string]any{
		"size": int64(len(payload)), "chunk_count": expectedChunkCount(int64(len(payload))),
	})
	if created.Code != http.StatusCreated {
		t.Fatalf("create upload failed: %d %s", created.Code, created.Body.String())
	}
	var result map[string]any
	if err := json.Unmarshal(created.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	uploadID, _ := result["upload_id"].(string)
	chunk := doRaw(t, h, http.MethodPut, "/api/files/"+uploadID+"/chunks/0", token, payload)
	if chunk.Code != http.StatusOK {
		t.Fatalf("upload chunk failed: %d %s", chunk.Code, chunk.Body.String())
	}
	completed := doJSON(t, h, http.MethodPost, "/api/files/"+uploadID+"/complete", token, nil)
	if completed.Code != http.StatusOK {
		t.Fatalf("complete upload failed: %d %s", completed.Code, completed.Body.String())
	}
	return uploadID
}

func TestFileUploadAuthorizationIntegrityAndQuota(t *testing.T) {
	srv, h := newTestServer(t, 2)
	adminToken := createTestSession(t, srv, "files-admin", "admin")
	aliceToken := createTestSession(t, srv, "alice-files", "member")
	bobToken := createTestSession(t, srv, "bob-files", "member")
	srv.cfg.StorageQuotaBytes = 12
	payload := []byte("encrypted123")

	// The uploader can abort an incomplete reservation; other members cannot.
	abortCreated := doJSON(t, h, http.MethodPost, "/api/files", aliceToken, map[string]any{"size": 1, "chunk_count": 1})
	if abortCreated.Code != http.StatusCreated {
		t.Fatalf("create abortable upload failed: %d %s", abortCreated.Code, abortCreated.Body.String())
	}
	var abortResult map[string]any
	if err := json.Unmarshal(abortCreated.Body.Bytes(), &abortResult); err != nil {
		t.Fatal(err)
	}
	abortID := abortResult["upload_id"].(string)
	foreignAbort := doRaw(t, h, http.MethodDelete, "/api/files/"+abortID, bobToken, nil)
	if foreignAbort.Code != http.StatusForbidden {
		t.Fatalf("foreign incomplete-upload abort should be forbidden, got %d", foreignAbort.Code)
	}
	ownerAbort := doRaw(t, h, http.MethodDelete, "/api/files/"+abortID, aliceToken, nil)
	if ownerAbort.Code != http.StatusOK {
		t.Fatalf("owner incomplete-upload abort failed: %d %s", ownerAbort.Code, ownerAbort.Body.String())
	}
	if _, err := os.Stat(filepath.Join(srv.store.DataDir, "uploads", abortID)); !os.IsNotExist(err) {
		t.Fatalf("aborted upload directory remains: %v", err)
	}

	created := doJSON(t, h, http.MethodPost, "/api/files", aliceToken, map[string]any{"size": 12, "chunk_count": 1})
	if created.Code != http.StatusCreated {
		t.Fatalf("create upload failed: %d %s", created.Code, created.Body.String())
	}
	var createdResult map[string]any
	if err := json.Unmarshal(created.Body.Bytes(), &createdResult); err != nil {
		t.Fatal(err)
	}
	uploadID := createdResult["upload_id"].(string)

	// An unfinished upload reserves its declared bytes against the shared quota.
	quota := doJSON(t, h, http.MethodPost, "/api/files", bobToken, map[string]any{"size": 1, "chunk_count": 1})
	if quota.Code != http.StatusInsufficientStorage {
		t.Fatalf("expected incomplete upload reservation to consume quota, got %d: %s", quota.Code, quota.Body.String())
	}

	// Another member cannot write chunks to or complete this upload.
	foreignChunk := doRaw(t, h, http.MethodPut, "/api/files/"+uploadID+"/chunks/0", bobToken, payload)
	if foreignChunk.Code != http.StatusNotFound {
		t.Fatalf("foreign chunk upload should be hidden, got %d", foreignChunk.Code)
	}
	foreignComplete := doJSON(t, h, http.MethodPost, "/api/files/"+uploadID+"/complete", bobToken, nil)
	if foreignComplete.Code != http.StatusNotFound {
		t.Fatalf("foreign completion should be hidden, got %d", foreignComplete.Code)
	}

	// Oversized chunks are rejected rather than silently truncated.
	oversized := doRaw(t, h, http.MethodPut, "/api/files/"+uploadID+"/chunks/0", aliceToken, append(append([]byte(nil), payload...), 'x'))
	if oversized.Code != http.StatusBadRequest {
		t.Fatalf("oversized chunk should be rejected, got %d", oversized.Code)
	}

	// A completion attempt with missing chunks releases the completion claim for a retry.
	missing := doJSON(t, h, http.MethodPost, "/api/files/"+uploadID+"/complete", aliceToken, nil)
	if missing.Code != http.StatusBadRequest {
		t.Fatalf("missing chunk should be rejected, got %d", missing.Code)
	}
	validChunk := doRaw(t, h, http.MethodPut, "/api/files/"+uploadID+"/chunks/0", aliceToken, payload)
	if validChunk.Code != http.StatusOK {
		t.Fatalf("valid chunk retry failed: %d %s", validChunk.Code, validChunk.Body.String())
	}
	complete := doJSON(t, h, http.MethodPost, "/api/files/"+uploadID+"/complete", aliceToken, nil)
	if complete.Code != http.StatusOK {
		t.Fatalf("valid completion failed: %d %s", complete.Code, complete.Body.String())
	}
	stored, err := os.ReadFile(filepath.Join(srv.store.DataDir, "blobs", uploadID[:2], uploadID))
	if err != nil {
		t.Fatalf("read completed blob: %v", err)
	}
	if !bytes.Equal(stored, payload) {
		t.Fatalf("stored payload = %q, want %q", stored, payload)
	}
	download := doRaw(t, h, http.MethodGet, "/api/files/"+uploadID, bobToken, nil)
	if download.Code != http.StatusOK || !bytes.Equal(download.Body.Bytes(), payload) {
		t.Fatalf("encrypted blob download failed: %d %s", download.Code, download.Body.String())
	}
	if got := download.Header().Get("Content-Type"); got != "application/octet-stream" {
		t.Fatalf("download content type = %q, want application/octet-stream", got)
	}
	if got := download.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("download nosniff header = %q", got)
	}
	if got := download.Header().Get("Content-Disposition"); !strings.HasPrefix(got, "attachment;") {
		t.Fatalf("download disposition = %q, want attachment", got)
	}
	bobList := doRaw(t, h, http.MethodGet, "/api/files", bobToken, nil)
	if bobList.Code != http.StatusOK || strings.Contains(bobList.Body.String(), uploadID) {
		t.Fatalf("member file listing exposed another user's blob metadata: %d %s", bobList.Code, bobList.Body.String())
	}
	aliceList := doRaw(t, h, http.MethodGet, "/api/files", aliceToken, nil)
	if aliceList.Code != http.StatusOK || !strings.Contains(aliceList.Body.String(), uploadID) {
		t.Fatalf("uploader file listing omitted their blob: %d %s", aliceList.Code, aliceList.Body.String())
	}

	// Only the uploader or an admin can delete an individual file; only an admin can delete all.
	foreignDelete := doRaw(t, h, http.MethodDelete, "/api/files/"+uploadID, bobToken, nil)
	if foreignDelete.Code != http.StatusForbidden {
		t.Fatalf("foreign file delete should be forbidden, got %d", foreignDelete.Code)
	}
	foreignDeleteAll := doRaw(t, h, http.MethodDelete, "/api/files", bobToken, nil)
	if foreignDeleteAll.Code != http.StatusForbidden {
		t.Fatalf("member delete-all should be forbidden, got %d", foreignDeleteAll.Code)
	}
	ownerDelete := doRaw(t, h, http.MethodDelete, "/api/files/"+uploadID, aliceToken, nil)
	if ownerDelete.Code != http.StatusOK {
		t.Fatalf("owner delete failed: %d %s", ownerDelete.Code, ownerDelete.Body.String())
	}

	// The admin-wide cleanup also removes incomplete upload directories.
	srv.cfg.StorageQuotaBytes = 24
	secondID := createAndCompleteTestUpload(t, h, aliceToken, payload)
	third := doJSON(t, h, http.MethodPost, "/api/files", aliceToken, map[string]any{"size": 1, "chunk_count": 1})
	if third.Code != http.StatusCreated {
		t.Fatalf("create final incomplete upload failed: %d %s", third.Code, third.Body.String())
	}
	var thirdResult map[string]any
	if err := json.Unmarshal(third.Body.Bytes(), &thirdResult); err != nil {
		t.Fatal(err)
	}
	incompleteID := thirdResult["upload_id"].(string)
	adminDeleteAll := doRaw(t, h, http.MethodDelete, "/api/files", adminToken, nil)
	if adminDeleteAll.Code != http.StatusOK {
		t.Fatalf("admin delete-all failed: %d %s", adminDeleteAll.Code, adminDeleteAll.Body.String())
	}
	if _, err := os.Stat(filepath.Join(srv.store.DataDir, "blobs", secondID[:2], secondID)); !os.IsNotExist(err) {
		t.Fatalf("completed blob remains after admin cleanup: %v", err)
	}
	if _, err := os.Stat(filepath.Join(srv.store.DataDir, "uploads", incompleteID)); !os.IsNotExist(err) {
		t.Fatalf("incomplete upload directory remains after admin cleanup: %v", err)
	}
}

func TestRevokedDevicesAndDisabledUsersCannotReceivePush(t *testing.T) {
	srv, h := newTestServer(t, 3)
	adminToken := createTestSession(t, srv, "push-admin", "admin")
	bobToken := createTestSession(t, srv, "push-bob", "member")
	bobID, bobDeviceID, err := srv.store.ValidateSession(auth.HashString(bobToken), time.Now().Unix())
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.store.UpsertPushToken(bobDeviceID, bobID, "bob-device-push-token", "android"); err != nil {
		t.Fatal(err)
	}
	tokens, err := srv.store.ListPushTokens()
	if err != nil || len(tokens) != 1 {
		t.Fatalf("expected one active push token, tokens=%d err=%v", len(tokens), err)
	}

	revoke := doRaw(t, h, http.MethodDelete, "/api/devices/"+bobDeviceID, bobToken, nil)
	if revoke.Code != http.StatusOK {
		t.Fatalf("device revoke failed: %d %s", revoke.Code, revoke.Body.String())
	}
	tokens, err = srv.store.ListPushTokens()
	if err != nil || len(tokens) != 0 {
		t.Fatalf("revoked device remained eligible for push: tokens=%d err=%v", len(tokens), err)
	}
	if _, _, err := srv.store.ValidateSession(auth.HashString(bobToken), time.Now().Unix()); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("revoked device session remains valid: %v", err)
	}

	// Re-register a fresh device for Bob, then disable the account as admin.
	newDeviceID := uuid.NewString()
	if err := srv.store.UpsertDevice(store.Device{DeviceID: newDeviceID, UserID: bobID, DeviceName: "Bob second device", CreatedAt: time.Now().Unix(), LastSeenAt: time.Now().Unix()}); err != nil {
		t.Fatal(err)
	}
	if err := srv.store.UpsertPushToken(newDeviceID, bobID, "bob-second-push-token", "android"); err != nil {
		t.Fatal(err)
	}
	disable := doRaw(t, h, http.MethodDelete, "/api/users/"+bobID, adminToken, nil)
	if disable.Code != http.StatusOK {
		t.Fatalf("disable Bob failed: %d %s", disable.Code, disable.Body.String())
	}
	tokens, err = srv.store.ListPushTokens()
	if err != nil || len(tokens) != 0 {
		t.Fatalf("disabled user remained eligible for push: tokens=%d err=%v", len(tokens), err)
	}
}

func TestActiveDeviceListAndCrossUserRevokeAuthorization(t *testing.T) {
	srv, h := newTestServer(t, 3)
	aliceToken := createTestSession(t, srv, "device-alice", "member")
	bobToken := createTestSession(t, srv, "device-bob", "member")
	aliceID, aliceDeviceID, err := srv.store.ValidateSession(auth.HashString(aliceToken), time.Now().Unix())
	if err != nil {
		t.Fatal(err)
	}
	_, bobDeviceID, err := srv.store.ValidateSession(auth.HashString(bobToken), time.Now().Unix())
	if err != nil {
		t.Fatal(err)
	}

	secondSessionToken, secondSessionHash, err := auth.NewToken()
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.store.CreateSession(secondSessionHash, aliceID, aliceDeviceID, time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}

	secondDeviceID := uuid.NewString()
	now := time.Now().Unix()
	if err := srv.store.UpsertDevice(store.Device{
		DeviceID: secondDeviceID, UserID: aliceID, DeviceName: "Alice laptop",
		CreatedAt: now, LastSeenAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	_, expiredHash, err := auth.NewToken()
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.store.CreateSession(expiredHash, aliceID, secondDeviceID, time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.store.DB.Exec(`UPDATE sessions SET expires_at = ? WHERE token_hash = ?`, time.Now().Add(-time.Hour).Unix(), expiredHash); err != nil {
		t.Fatal(err)
	}

	list := doRaw(t, h, http.MethodGet, "/api/devices", aliceToken, nil)
	if list.Code != http.StatusOK {
		t.Fatalf("active device list failed: %d %s", list.Code, list.Body.String())
	}
	var result struct {
		Devices []store.Device `json:"devices"`
	}
	if err := json.Unmarshal(list.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Devices) != 1 {
		t.Fatalf("active device count = %d, want 1: %s", len(result.Devices), list.Body.String())
	}
	if result.Devices[0].DeviceID != aliceDeviceID || !result.Devices[0].IsCurrent || result.Devices[0].ActiveSessions != 2 {
		t.Fatalf("unexpected active device payload: %+v", result.Devices[0])
	}

	foreign := doRaw(t, h, http.MethodDelete, "/api/devices/"+aliceDeviceID, bobToken, nil)
	if foreign.Code != http.StatusNotFound {
		t.Fatalf("cross-user revoke should be not found, got %d", foreign.Code)
	}
	if _, _, err := srv.store.ValidateSession(auth.HashString(aliceToken), time.Now().Unix()); err != nil {
		t.Fatalf("foreign revoke changed Alice's session: %v", err)
	}

	revokeSecondSession := doRaw(t, h, http.MethodDelete, "/api/devices/"+aliceDeviceID, aliceToken, nil)
	if revokeSecondSession.Code != http.StatusOK {
		t.Fatalf("self device revoke failed: %d %s", revokeSecondSession.Code, revokeSecondSession.Body.String())
	}
	if _, _, err := srv.store.ValidateSession(auth.HashString(aliceToken), time.Now().Unix()); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("original Alice session survived revoke: %v", err)
	}
	if _, _, err := srv.store.ValidateSession(auth.HashString(secondSessionToken), time.Now().Unix()); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("second Alice session survived revoke: %v", err)
	}

	listBob := doRaw(t, h, http.MethodGet, "/api/devices", bobToken, nil)
	if listBob.Code != http.StatusOK {
		t.Fatalf("Bob device list failed: %d %s", listBob.Code, listBob.Body.String())
	}
	var bobResult struct {
		Devices []store.Device `json:"devices"`
	}
	if err := json.Unmarshal(listBob.Body.Bytes(), &bobResult); err != nil {
		t.Fatal(err)
	}
	if len(bobResult.Devices) != 1 || bobResult.Devices[0].DeviceID != bobDeviceID || !bobResult.Devices[0].IsCurrent {
		t.Fatalf("Bob's device list leaked or missed devices: %+v", bobResult.Devices)
	}
}

func TestMemberListNeverExposesPushTokensAndMetricsAreAdminOnly(t *testing.T) {
	srv, h := newTestServer(t, 2)
	aliceToken := createTestSession(t, srv, "push-alice", "admin")
	bobToken := createTestSession(t, srv, "push-bob", "member")
	aliceID, aliceDeviceID, err := srv.store.ValidateSession(auth.HashString(aliceToken), time.Now().Unix())
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.store.UpsertDevice(store.Device{
		DeviceID: aliceDeviceID, UserID: aliceID, DeviceName: "alice phone",
		PushPlatform: "android", PushToken: "fcm-secret-must-never-leak", CreatedAt: time.Now().Unix(), LastSeenAt: time.Now().Unix(),
	}); err != nil {
		t.Fatal(err)
	}

	members := doRaw(t, h, http.MethodGet, "/api/room/members", bobToken, nil)
	if members.Code != http.StatusOK {
		t.Fatalf("list members failed: %d %s", members.Code, members.Body.String())
	}
	if bytes.Contains(members.Body.Bytes(), []byte("fcm-secret-must-never-leak")) || bytes.Contains(members.Body.Bytes(), []byte("push_token")) {
		t.Fatalf("member list exposed server-side push credentials: %s", members.Body.String())
	}

	memberMetrics := doRaw(t, h, http.MethodGet, "/api/metrics", bobToken, nil)
	if memberMetrics.Code != http.StatusForbidden {
		t.Fatalf("member metrics access should be forbidden, got %d", memberMetrics.Code)
	}
	adminMetrics := doRaw(t, h, http.MethodGet, "/api/metrics", aliceToken, nil)
	if adminMetrics.Code != http.StatusOK {
		t.Fatalf("admin metrics access failed: %d %s", adminMetrics.Code, adminMetrics.Body.String())
	}
	var metrics map[string]any
	if err := json.Unmarshal(adminMetrics.Body.Bytes(), &metrics); err != nil {
		t.Fatal(err)
	}
	if metrics["legacy_bundle_accounts"] != float64(2) {
		t.Fatalf("legacy bundle migration metric = %v, want 2", metrics["legacy_bundle_accounts"])
	}
}

func TestSoundpadUploadQuotaOwnershipAndSafeDownload(t *testing.T) {
	srv, h := newTestServer(t, 2)
	aliceToken := createTestSession(t, srv, "sound-alice", "member")
	bobToken := createTestSession(t, srv, "sound-bob", "member")
	adminToken := createTestSession(t, srv, "sound-admin", "admin")
	payload := []byte("test-audio-data")
	encoded := base64.StdEncoding.EncodeToString(payload)
	createSound := func(token, mimeType string) *httptest.ResponseRecorder {
		return doJSON(t, h, http.MethodPost, "/api/soundpad", token, map[string]any{
			"name": "test sound", "mime": mimeType, "data_b64": encoded,
		})
	}

	badMime := createSound(aliceToken, "text/html")
	if badMime.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("non-audio soundpad upload should be rejected, got %d", badMime.Code)
	}

	created := createSound(aliceToken, "audio/mpeg")
	if created.Code != http.StatusCreated {
		t.Fatalf("soundpad upload failed: %d %s", created.Code, created.Body.String())
	}
	var item map[string]any
	if err := json.Unmarshal(created.Body.Bytes(), &item); err != nil {
		t.Fatal(err)
	}
	id := item["sound_id"].(string)

	download := doRaw(t, h, http.MethodGet, "/api/soundpad/"+id, bobToken, nil)
	if download.Code != http.StatusOK || !bytes.Equal(download.Body.Bytes(), payload) {
		t.Fatalf("soundpad download failed: %d %s", download.Code, download.Body.String())
	}
	if got := download.Header().Get("Content-Type"); got != "audio/mpeg" {
		t.Fatalf("soundpad MIME = %q, want audio/mpeg", got)
	}
	if got := download.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("soundpad nosniff header = %q", got)
	}

	foreignDelete := doRaw(t, h, http.MethodDelete, "/api/soundpad/"+id, bobToken, nil)
	if foreignDelete.Code != http.StatusForbidden {
		t.Fatalf("another user must not delete this sound, got %d", foreignDelete.Code)
	}
	ownerDelete := doRaw(t, h, http.MethodDelete, "/api/soundpad/"+id, aliceToken, nil)
	if ownerDelete.Code != http.StatusOK {
		t.Fatalf("sound owner delete failed: %d %s", ownerDelete.Code, ownerDelete.Body.String())
	}

	// Per-user item count prevents unbounded small-file uploads.
	for i := 0; i < maxSoundpadItems; i++ {
		response := createSound(aliceToken, "audio/mpeg")
		if response.Code != http.StatusCreated {
			t.Fatalf("soundpad item %d failed: %d %s", i+1, response.Code, response.Body.String())
		}
	}
	quota := createSound(aliceToken, "audio/mpeg")
	if quota.Code != http.StatusInsufficientStorage {
		t.Fatalf("11th soundpad item should exceed the per-user cap, got %d", quota.Code)
	}

	// Admins may remove another user's sound.
	bobSound := createSound(bobToken, "audio/mpeg")
	if bobSound.Code != http.StatusCreated {
		t.Fatalf("Bob soundpad upload failed: %d %s", bobSound.Code, bobSound.Body.String())
	}
	var bobItem map[string]any
	if err := json.Unmarshal(bobSound.Body.Bytes(), &bobItem); err != nil {
		t.Fatal(err)
	}
	adminDelete := doRaw(t, h, http.MethodDelete, "/api/soundpad/"+bobItem["sound_id"].(string), adminToken, nil)
	if adminDelete.Code != http.StatusOK {
		t.Fatalf("admin soundpad delete failed: %d %s", adminDelete.Code, adminDelete.Body.String())
	}
}

func TestFileUploadMultipleChunksAreReassembledWithoutChangingBytes(t *testing.T) {
	srv, h := newTestServer(t, 1)
	token := createTestSession(t, srv, "multi-chunk-files", "member")
	payload := make([]byte, maxUploadChunkBytes+257)
	for i := range payload {
		payload[i] = byte((i*31 + 17) & 0xff)
	}
	count := expectedChunkCount(int64(len(payload)))
	created := doJSON(t, h, http.MethodPost, "/api/files", token, map[string]any{
		"size": int64(len(payload)), "chunk_count": count,
	})
	if created.Code != http.StatusCreated {
		t.Fatalf("create multi-chunk upload failed: %d %s", created.Code, created.Body.String())
	}
	var result map[string]any
	if err := json.Unmarshal(created.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	uploadID, _ := result["upload_id"].(string)
	if !validBlobID(uploadID) {
		t.Fatalf("server returned invalid upload id %q", uploadID)
	}
	for index := 0; index < count; index++ {
		start := index * int(maxUploadChunkBytes)
		end := start + int(expectedChunkSize(int64(len(payload)), index))
		chunk := doRaw(t, h, http.MethodPut,
			fmt.Sprintf("/api/files/%s/chunks/%d", uploadID, index), token, payload[start:end])
		if chunk.Code != http.StatusOK {
			t.Fatalf("upload chunk %d failed: %d %s", index, chunk.Code, chunk.Body.String())
		}
	}
	completed := doJSON(t, h, http.MethodPost, "/api/files/"+uploadID+"/complete", token, nil)
	if completed.Code != http.StatusOK {
		t.Fatalf("complete multi-chunk upload failed: %d %s", completed.Code, completed.Body.String())
	}
	download := doRaw(t, h, http.MethodGet, "/api/files/"+uploadID, token, nil)
	if download.Code != http.StatusOK {
		t.Fatalf("download multi-chunk blob failed: %d %s", download.Code, download.Body.String())
	}
	if !bytes.Equal(download.Body.Bytes(), payload) {
		t.Fatal("multi-chunk download differs from uploaded ciphertext")
	}
	storedPath := filepath.Join(srv.store.DataDir, "blobs", uploadID[:2], uploadID)
	stored, err := os.ReadFile(storedPath)
	if err != nil {
		t.Fatalf("read stored multi-chunk blob: %v", err)
	}
	if !bytes.Equal(stored, payload) {
		t.Fatal("assembled on-disk blob differs from uploaded ciphertext")
	}
}

func TestCreateUploadRejectsMismatchedChunkCount(t *testing.T) {
	srv, h := newTestServer(t, 1)
	token := createTestSession(t, srv, "chunk-count", "admin")
	response := doJSON(t, h, http.MethodPost, "/api/files", token, map[string]any{
		"size": maxUploadChunkBytes + 1, "chunk_count": 1,
	})
	if response.Code != http.StatusBadRequest {
		t.Fatalf("expected mismatched chunk count to be rejected, got %d: %s", response.Code, response.Body.String())
	}
	used, err := srv.store.TotalBlobBytesAt(time.Now().Unix())
	if err != nil {
		t.Fatal(err)
	}
	if used != 0 {
		t.Fatalf("invalid upload reserved %d bytes, want 0", used)
	}
}

func TestAuthJSONBodiesAreBoundedAndRejectTrailingValues(t *testing.T) {
	srv, h := newTestServer(t, 1)
	_ = srv
	largeBody := append([]byte(`{"username":"`), bytes.Repeat([]byte("a"), 70*1024)...)
	largeBody = append(largeBody, []byte(`","device_id":"device-a"}`)...)
	large := doRaw(t, h, http.MethodPost, "/api/auth/challenge", "", largeBody)
	if large.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized auth JSON should return 413, got %d: %s", large.Code, large.Body.String())
	}
	trailing := doRaw(t, h, http.MethodPost, "/api/auth/challenge", "", []byte(`{"username":"alice","device_id":"device-a"}{}`))
	if trailing.Code != http.StatusBadRequest {
		t.Fatalf("multiple JSON values should be rejected, got %d: %s", trailing.Code, trailing.Body.String())
	}
}

func TestCORSAllowsSameOriginAndExplicitOriginsOnly(t *testing.T) {
	srv, h := newTestServer(t, 1)

	sameOrigin := httptest.NewRequest(http.MethodGet, "http://api.hypercord.test/healthz", nil)
	sameOrigin.Header.Set("Origin", "http://api.hypercord.test")
	sameResponse := httptest.NewRecorder()
	h.ServeHTTP(sameResponse, sameOrigin)
	if sameResponse.Code != http.StatusOK {
		t.Fatalf("same-origin request failed: %d %s", sameResponse.Code, sameResponse.Body.String())
	}
	if got := sameResponse.Header().Get("Access-Control-Allow-Origin"); got != "http://api.hypercord.test" {
		t.Fatalf("same-origin CORS header = %q", got)
	}

	blocked := httptest.NewRequest(http.MethodOptions, "http://api.hypercord.test/healthz", nil)
	blocked.Header.Set("Origin", "https://attacker.example")
	blocked.Header.Set("Access-Control-Request-Method", "POST")
	blockedResponse := httptest.NewRecorder()
	h.ServeHTTP(blockedResponse, blocked)
	if blockedResponse.Code != http.StatusForbidden {
		t.Fatalf("unlisted origin preflight should be forbidden, got %d", blockedResponse.Code)
	}
	if got := blockedResponse.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("unlisted origin received CORS access: %q", got)
	}

	srv.cfg.AllowedOrigins = []string{"https://client.hypercord.test/"}
	allowed := httptest.NewRequest(http.MethodOptions, "http://api.hypercord.test/healthz", nil)
	allowed.Header.Set("Origin", "https://client.hypercord.test")
	allowed.Header.Set("Access-Control-Request-Method", "POST")
	allowedResponse := httptest.NewRecorder()
	h.ServeHTTP(allowedResponse, allowed)
	if allowedResponse.Code != http.StatusNoContent {
		t.Fatalf("explicitly allowed origin preflight failed: %d %s", allowedResponse.Code, allowedResponse.Body.String())
	}
	if got := allowedResponse.Header().Get("Access-Control-Allow-Origin"); got != "https://client.hypercord.test" {
		t.Fatalf("allowed CORS header = %q", got)
	}
}

func TestRESTAuthRejectsQueryStringTokens(t *testing.T) {
	srv, h := newTestServer(t, 1)
	token := createTestSession(t, srv, "query-token", "admin")
	queryAuth := doRaw(t, h, http.MethodGet, "/api/room/members?token="+url.QueryEscape(token), "", nil)
	if queryAuth.Code != http.StatusUnauthorized {
		t.Fatalf("REST API accepted a query-string bearer token: %d %s", queryAuth.Code, queryAuth.Body.String())
	}
	headerAuth := doRaw(t, h, http.MethodGet, "/api/room/members", token, nil)
	if headerAuth.Code != http.StatusOK {
		t.Fatalf("REST API rejected Authorization header: %d %s", headerAuth.Code, headerAuth.Body.String())
	}
	if got := headerAuth.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("API response Cache-Control = %q, want no-store", got)
	}
	if got := headerAuth.Header().Get("Pragma"); got != "no-cache" {
		t.Fatalf("API response Pragma = %q, want no-cache", got)
	}
}

func TestWebSocketRequiresSingleUseTicketAndRejectsCrossOrigin(t *testing.T) {
	srv, h := newTestServer(t, 1)
	token := createTestSession(t, srv, "ws-origin", "admin")
	ts := httptest.NewServer(h)
	defer ts.Close()
	baseWSURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws"
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	createTicket := func(sessionToken string) string {
		response := doJSON(t, h, http.MethodPost, "/api/ws-ticket", sessionToken, nil)
		if response.Code != http.StatusCreated {
			t.Fatalf("create websocket ticket failed: %d %s", response.Code, response.Body.String())
		}
		if response.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("websocket ticket response is cacheable: %q", response.Header().Get("Cache-Control"))
		}
		var payload map[string]any
		if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
			t.Fatal(err)
		}
		ticket, _ := payload["ticket"].(string)
		if ticket == "" {
			t.Fatal("websocket ticket missing")
		}
		return ticket
	}

	// Permit the test origin at the CORS layer so the WebSocket protocol's own
	// same-origin enforcement is exercised.
	srv.cfg.AllowedOrigins = []string{"https://client.example"}
	crossTicket := createTicket(token)
	_, response, err := websocket.Dial(ctx, baseWSURL+"?ticket="+url.QueryEscape(crossTicket), &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{"https://client.example"}},
	})
	if err == nil {
		t.Fatal("cross-origin WebSocket handshake unexpectedly succeeded")
	}
	if response == nil || response.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-origin WebSocket should return 403, response=%v error=%v", response, err)
	}

	// Long-lived session tokens are not accepted in WebSocket query strings.
	_, response, err = websocket.Dial(ctx, baseWSURL+"?token="+url.QueryEscape(token), &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{ts.URL}},
	})
	if err == nil || response == nil || response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("session token in WebSocket URL should be rejected: response=%v error=%v", response, err)
	}

	// The ticket is one-time even when a handshake is rejected by origin checks.
	_, response, err = websocket.Dial(ctx, baseWSURL+"?ticket="+url.QueryEscape(crossTicket), &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{ts.URL}},
	})
	if err == nil || response == nil || response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("consumed websocket ticket was reused: response=%v error=%v", response, err)
	}

	// Same-origin connection with a fresh ticket succeeds.
	freshToken := createTestSession(t, srv, "ws-origin-second", "admin")
	freshTicket := createTicket(freshToken)
	conn, response, err := websocket.Dial(ctx, baseWSURL+"?ticket="+url.QueryEscape(freshTicket), &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{ts.URL}},
	})
	if err != nil {
		t.Fatalf("same-origin WebSocket handshake failed: response=%v error=%v", response, err)
	}
	_ = conn.Close(websocket.StatusNormalClosure, "test complete")
}

func registrationPayload(t *testing.T, inviteCode, username, deviceID string) map[string]any {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	identityPub := make([]byte, 32)
	if _, err := rand.Read(identityPub); err != nil {
		t.Fatal(err)
	}
	return map[string]any{
		"invite_code":     inviteCode,
		"username":        username,
		"device_id":       deviceID,
		"device_name":     "test device",
		"kdf_salt":        base64.RawURLEncoding.EncodeToString([]byte("test-salt-123456")),
		"bundle_version":  2,
		"auth_pubkey":     base64.RawURLEncoding.EncodeToString(pub),
		"identity_pubkey": base64.RawURLEncoding.EncodeToString(identityPub),
		"enc_key_bundle":  "encrypted-bundle",
	}
}

func concurrentJSONRequests(t *testing.T, h http.Handler, path string, payloads ...map[string]any) []*httptest.ResponseRecorder {
	t.Helper()
	start := make(chan struct{})
	results := make(chan *httptest.ResponseRecorder, len(payloads))
	var wg sync.WaitGroup
	for _, payload := range payloads {
		payload := payload
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			body, err := json.Marshal(payload)
			if err != nil {
				results <- httptest.NewRecorder()
				return
			}
			req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			results <- rec
		}()
	}
	close(start)
	wg.Wait()
	close(results)
	out := make([]*httptest.ResponseRecorder, 0, len(payloads))
	for result := range results {
		out = append(out, result)
	}
	return out
}

func createInviteForTest(t *testing.T, h http.Handler, adminToken string) string {
	t.Helper()
	response := doJSON(t, h, http.MethodPost, "/api/invites", adminToken, nil)
	if response.Code != http.StatusCreated {
		t.Fatalf("create invite failed: %d %s", response.Code, response.Body.String())
	}
	var payload map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	code, _ := payload["invite_code"].(string)
	if code == "" {
		t.Fatal("invite code missing")
	}
	return code
}

func TestFailedRegistrationDoesNotConsumeInvite(t *testing.T) {
	srv, h := newTestServer(t, 4)
	adminToken := createTestSession(t, srv, "invite-owner", "admin")
	_ = createTestSession(t, srv, "existing-member", "member")
	invite := createInviteForTest(t, h, adminToken)

	invalid := registrationPayload(t, invite, "x", "invalid-device")
	bad := doJSON(t, h, http.MethodPost, "/api/register", "", invalid)
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("invalid registration should fail validation, got %d: %s", bad.Code, bad.Body.String())
	}

	duplicate := registrationPayload(t, invite, "existing-member", "duplicate-device")
	conflict := doJSON(t, h, http.MethodPost, "/api/register", "", duplicate)
	if conflict.Code != http.StatusConflict {
		t.Fatalf("duplicate username should fail after invite reservation, got %d: %s", conflict.Code, conflict.Body.String())
	}

	valid := registrationPayload(t, invite, "valid-member", "valid-device")
	created := doJSON(t, h, http.MethodPost, "/api/register", "", valid)
	if created.Code != http.StatusCreated {
		t.Fatalf("valid registration should retain the invite after failed transactions, got %d: %s", created.Code, created.Body.String())
	}
}

func TestConcurrentRegistrationCannotReuseInvite(t *testing.T) {
	srv, h := newTestServer(t, 10)
	adminToken := createTestSession(t, srv, "invite-owner", "admin")
	invite := createInviteForTest(t, h, adminToken)
	results := concurrentJSONRequests(t, h, "/api/register",
		registrationPayload(t, invite, "member-one", "device-one"),
		registrationPayload(t, invite, "member-two", "device-two"),
	)
	created, rejected := 0, 0
	for _, result := range results {
		switch result.Code {
		case http.StatusCreated:
			created++
		case http.StatusForbidden:
			rejected++
		default:
			t.Fatalf("unexpected concurrent registration status %d: %s", result.Code, result.Body.String())
		}
	}
	if created != 1 || rejected != 1 {
		t.Fatalf("same invite results: created=%d rejected=%d; want exactly one of each", created, rejected)
	}
	total, err := srv.store.TotalUserCount()
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 {
		t.Fatalf("total users = %d, want admin + one registered member", total)
	}
}

func TestConcurrentRegistrationCannotExceedUserLimit(t *testing.T) {
	srv, h := newTestServer(t, 2)
	adminToken := createTestSession(t, srv, "capacity-owner", "admin")
	inviteOne := createInviteForTest(t, h, adminToken)
	inviteTwo := createInviteForTest(t, h, adminToken)
	results := concurrentJSONRequests(t, h, "/api/register",
		registrationPayload(t, inviteOne, "capacity-one", "capacity-device-one"),
		registrationPayload(t, inviteTwo, "capacity-two", "capacity-device-two"),
	)
	created, limited := 0, 0
	for _, result := range results {
		switch result.Code {
		case http.StatusCreated:
			created++
		case http.StatusForbidden:
			if strings.Contains(result.Body.String(), "user limit reached") {
				limited++
			} else {
				t.Fatalf("registration was rejected for an unexpected reason: %s", result.Body.String())
			}
		default:
			t.Fatalf("unexpected concurrent registration status %d: %s", result.Code, result.Body.String())
		}
	}
	if created != 1 || limited != 1 {
		t.Fatalf("user-cap results: created=%d limited=%d; want exactly one of each", created, limited)
	}
	total, err := srv.store.TotalUserCount()
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 {
		t.Fatalf("total users = %d, want configured maximum 2", total)
	}
}

func TestConcurrentInitialSetupCreatesOnlyOneAdmin(t *testing.T) {
	srv, h := newTestServer(t, 10)
	first := registrationPayload(t, "", "first-admin", "first-admin-device")
	second := registrationPayload(t, "", "second-admin", "second-admin-device")
	first["setup_token"] = srv.cfg.SetupToken
	second["setup_token"] = srv.cfg.SetupToken
	results := concurrentJSONRequests(t, h, "/api/setup", first, second)
	created, rejected := 0, 0
	for _, result := range results {
		switch result.Code {
		case http.StatusCreated:
			created++
		case http.StatusConflict:
			rejected++
		default:
			t.Fatalf("unexpected concurrent setup status %d: %s", result.Code, result.Body.String())
		}
	}
	if created != 1 || rejected != 1 {
		t.Fatalf("initial setup results: created=%d rejected=%d; want exactly one of each", created, rejected)
	}
	total, err := srv.store.TotalUserCount()
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 {
		t.Fatalf("total users = %d, want exactly one initial admin", total)
	}
}

func TestLogoutRevokesSessionAndOutstandingWebSocketTickets(t *testing.T) {
	srv, h := newTestServer(t, 2)
	token := createTestSession(t, srv, "logout-user", "member")
	userID, deviceID, err := srv.store.ValidateSession(auth.HashString(token), time.Now().Unix())
	if err != nil {
		t.Fatal(err)
	}
	secondToken := "second-session-token-for-same-device"
	if err := srv.store.CreateSession(auth.HashString(secondToken), userID, deviceID, time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	ticketResponse := doRaw(t, h, http.MethodPost, "/api/ws-ticket", token, nil)
	if ticketResponse.Code != http.StatusCreated {
		t.Fatalf("create websocket ticket failed: %d %s", ticketResponse.Code, ticketResponse.Body.String())
	}
	var ticketBody map[string]any
	if err := json.Unmarshal(ticketResponse.Body.Bytes(), &ticketBody); err != nil {
		t.Fatal(err)
	}
	ticket, ok := ticketBody["ticket"].(string)
	if !ok || ticket == "" {
		t.Fatalf("websocket ticket missing from response: %v", ticketBody)
	}

	logout := doRaw(t, h, http.MethodPost, "/api/auth/logout", token, nil)
	if logout.Code != http.StatusOK {
		t.Fatalf("logout failed: %d %s", logout.Code, logout.Body.String())
	}
	if _, _, err := srv.store.ValidateSession(auth.HashString(token), time.Now().Unix()); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("session still valid after logout: %v", err)
	}
	if _, _, err := srv.store.ValidateSession(auth.HashString(secondToken), time.Now().Unix()); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("another session for the same device survived logout: %v", err)
	}
	if _, ok := srv.auth.ConsumeWebSocketTicket(ticket); ok {
		t.Fatal("outstanding WebSocket ticket remained usable after logout")
	}
	unauthorized := doRaw(t, h, http.MethodPost, "/api/auth/logout", "", nil)
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated logout should be rejected, got %d", unauthorized.Code)
	}
}

func TestLegacyBundleMigrationClearsServerKeyAndStopsReturningIt(t *testing.T) {
	srv, h := newTestServer(t, 3)
	token := createTestSession(t, srv, "legacy-member", "member")
	userID, _, err := srv.store.ValidateSession(auth.HashString(token), time.Now().Unix())
	if err != nil {
		t.Fatal(err)
	}
	secret, err := totp.GenerateSecret()
	if err != nil {
		t.Fatal(err)
	}
	salt := base64.RawURLEncoding.EncodeToString([]byte("legacy-salt-12345"))
	if _, err := srv.store.DB.Exec(`UPDATE users SET bundle_version = 1, sync_key = ?, kdf_salt = ?, totp_secret = ?, totp_verified = 1 WHERE user_id = ?`, "legacy-server-held-key", salt, secret, userID); err != nil {
		t.Fatal(err)
	}

	legacyCode, err := totp.CodeAt(secret, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	legacyLogin := doJSON(t, h, http.MethodPost, "/api/auth/login-totp", "", map[string]any{
		"username": "legacy-member", "device_id": uuid.NewString(), "code": legacyCode,
	})
	if legacyLogin.Code != http.StatusOK {
		t.Fatalf("legacy login failed: %d %s", legacyLogin.Code, legacyLogin.Body.String())
	}
	var legacyResponse map[string]any
	if err := json.Unmarshal(legacyLogin.Body.Bytes(), &legacyResponse); err != nil {
		t.Fatal(err)
	}
	if legacyResponse["sync_key"] != "legacy-server-held-key" || legacyResponse["bundle_version"] != float64(1) {
		t.Fatalf("legacy login compatibility response = %v", legacyResponse)
	}

	migration := doJSON(t, h, http.MethodPut, "/api/users/me/bundle", token, map[string]any{
		"enc_key_bundle": "argon2id-encrypted-key-bundle",
		"bundle_version": 2,
	})
	if migration.Code != http.StatusOK {
		t.Fatalf("legacy account migration failed: %d %s", migration.Code, migration.Body.String())
	}
	user, err := srv.store.GetUserByUsername("legacy-member")
	if err != nil || user.BundleVersion != 2 || user.SyncKey != "" {
		t.Fatalf("migrated account still has server key: version=%d sync_key=%q err=%v", user.BundleVersion, user.SyncKey, err)
	}
	downgrade := doJSON(t, h, http.MethodPut, "/api/users/me/bundle", token, map[string]any{
		"enc_key_bundle": "legacy-downgrade-attempt",
		"bundle_version": 1,
	})
	if downgrade.Code != http.StatusConflict {
		t.Fatalf("v2 bundle downgrade should be rejected, got %d %s", downgrade.Code, downgrade.Body.String())
	}
	user, err = srv.store.GetUserByUsername("legacy-member")
	if err != nil || user.BundleVersion != 2 || user.SyncKey != "" {
		t.Fatalf("rejected downgrade changed account state: version=%d sync_key=%q err=%v", user.BundleVersion, user.SyncKey, err)
	}

	prelogin := doRaw(t, h, http.MethodGet, "/api/auth/prelogin?username=legacy-member", "", nil)
	if prelogin.Code != http.StatusOK || !strings.Contains(prelogin.Body.String(), `"bundle_version":2`) {
		t.Fatalf("prelogin did not report v2 bundle: %d %s", prelogin.Code, prelogin.Body.String())
	}
	nextStep := time.Unix((time.Now().Unix()/30+1)*30+1, 0)
	nextCode, err := totp.CodeAt(secret, nextStep)
	if err != nil {
		t.Fatal(err)
	}
	v2Login := doJSON(t, h, http.MethodPost, "/api/auth/login-totp", "", map[string]any{
		"username": "legacy-member", "device_id": uuid.NewString(), "code": nextCode,
	})
	if v2Login.Code != http.StatusOK {
		t.Fatalf("v2 login after migration failed: %d %s", v2Login.Code, v2Login.Body.String())
	}
	var v2Response map[string]any
	if err := json.Unmarshal(v2Login.Body.Bytes(), &v2Response); err != nil {
		t.Fatal(err)
	}
	if _, leaked := v2Response["sync_key"]; leaked {
		t.Fatalf("migrated account still receives sync_key: %v", v2Response)
	}
}

func TestSetupInviteRegisterAndAuth(t *testing.T) {
	srv, h := newTestServer(t, 2)

	// 1. Setup admin
	pubAdmin, privAdmin, _ := ed25519.GenerateKey(rand.Reader)
	idPubAdmin := make([]byte, 32)
	_, _ = rand.Read(idPubAdmin)

	rr := doJSON(t, h, "POST", "/api/setup", "", map[string]any{
		"setup_token":        "secret-setup-token",
		"username":           "alice",
		"device_id":          "dev-alice-1",
		"device_name":        "Alice Win",
		"kdf_salt":           base64.RawURLEncoding.EncodeToString([]byte("test-salt-123456")),
		"bundle_version":     2,
		"auth_pubkey":        base64.RawURLEncoding.EncodeToString(pubAdmin),
		"identity_pubkey":    base64.RawURLEncoding.EncodeToString(idPubAdmin),
		"enc_key_bundle":     "encrypted-bundle-alice",
		"encrypted_room_key": "sealed-room-key-1",
	})
	if rr.Code != http.StatusCreated {
		t.Fatalf("setup failed: %d %s", rr.Code, rr.Body.String())
	}
	var setupRes map[string]any
	_ = json.Unmarshal(rr.Body.Bytes(), &setupRes)
	adminSecret := setupRes["totp_secret"].(string)
	adminCode, err := totp.CodeAt(adminSecret, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	rrVerify := doJSON(t, h, "POST", "/api/auth/verify-totp", "", map[string]any{
		"username":  "alice",
		"device_id": "dev-alice-1",
		"code":      adminCode,
	})
	if rrVerify.Code != http.StatusOK {
		t.Fatalf("verify totp failed: %d %s", rrVerify.Code, rrVerify.Body.String())
	}
	var verifyRes map[string]any
	_ = json.Unmarshal(rrVerify.Body.Bytes(), &verifyRes)
	adminTok := verifyRes["session_token"].(string)
	if _, leaked := verifyRes["sync_key"]; leaked {
		t.Fatalf("v2 initial verification exposed a server-held sync key: %v", verifyRes)
	}
	adminUser, err := srv.store.GetUserByUsername("alice")
	if err != nil || adminUser.BundleVersion != 2 || adminUser.SyncKey != "" {
		t.Fatalf("new admin bundle state = version %d, sync_key=%q, err=%v", adminUser.BundleVersion, adminUser.SyncKey, err)
	}
	replayAdminCode := doJSON(t, h, "POST", "/api/auth/verify-totp", "", map[string]any{
		"username": "alice", "device_id": "dev-alice-1", "code": adminCode,
	})
	if replayAdminCode.Code != http.StatusUnauthorized {
		t.Fatalf("a TOTP time-step must not be reusable, got %d: %s", replayAdminCode.Code, replayAdminCode.Body.String())
	}

	// 2. Second setup must fail
	rr2 := doJSON(t, h, "POST", "/api/setup", "", map[string]any{
		"setup_token":     "secret-setup-token",
		"username":        "hacker",
		"kdf_salt":        base64.RawURLEncoding.EncodeToString([]byte("test-salt-123456")),
		"bundle_version":  2,
		"auth_pubkey":     base64.RawURLEncoding.EncodeToString(pubAdmin),
		"identity_pubkey": base64.RawURLEncoding.EncodeToString(idPubAdmin),
		"enc_key_bundle":  "x",
	})
	if rr2.Code != http.StatusConflict {
		t.Fatalf("expected 409 on second setup, got %d", rr2.Code)
	}

	// 3. Create invite
	rrInv := doJSON(t, h, "POST", "/api/invites", adminTok, nil)
	if rrInv.Code != http.StatusCreated {
		t.Fatalf("create invite failed: %d %s", rrInv.Code, rrInv.Body.String())
	}
	var invRes map[string]any
	_ = json.Unmarshal(rrInv.Body.Bytes(), &invRes)
	inviteCode := invRes["invite_code"].(string)

	// 4. Register Bob
	pubBob, _, _ := ed25519.GenerateKey(rand.Reader)
	idPubBob := make([]byte, 32)
	_, _ = rand.Read(idPubBob)
	rrBob := doJSON(t, h, "POST", "/api/register", "", map[string]any{
		"invite_code":     inviteCode,
		"username":        "bob",
		"device_id":       "dev-bob-1",
		"kdf_salt":        base64.RawURLEncoding.EncodeToString([]byte("bob-salt-1234567")),
		"bundle_version":  2,
		"auth_pubkey":     base64.RawURLEncoding.EncodeToString(pubBob),
		"identity_pubkey": base64.RawURLEncoding.EncodeToString(idPubBob),
		"enc_key_bundle":  "encrypted-bundle-bob",
	})
	if rrBob.Code != http.StatusCreated {
		t.Fatalf("bob register failed: %d %s", rrBob.Code, rrBob.Body.String())
	}
	var bobRegistered map[string]any
	_ = json.Unmarshal(rrBob.Body.Bytes(), &bobRegistered)
	if bobRegistered["bundle_version"] != float64(2) {
		t.Fatalf("new member bundle version = %v, want 2", bobRegistered["bundle_version"])
	}
	var bobRes map[string]any
	_ = json.Unmarshal(rrBob.Body.Bytes(), &bobRes)
	bobSecret := bobRes["totp_secret"].(string)
	bobCode, _ := totp.CodeAt(bobSecret, time.Now())
	rrBobVer := doJSON(t, h, "POST", "/api/auth/verify-totp", "", map[string]any{
		"username":  "bob",
		"device_id": "dev-bob-1",
		"code":      bobCode,
	})
	if rrBobVer.Code != http.StatusOK {
		t.Fatalf("bob totp verify failed: %d %s", rrBobVer.Code, rrBobVer.Body.String())
	}
	nextTOTPTime := time.Unix((time.Now().Unix()/30+1)*30+1, 0)
	bobLoginCode, err := totp.CodeAt(bobSecret, nextTOTPTime)
	if err != nil {
		t.Fatal(err)
	}

	// TOTP login for Bob on a new device.
	rrBobLogin := doJSON(t, h, "POST", "/api/auth/login-totp", "", map[string]any{
		"username":  "bob",
		"device_id": "dev-bob-2",
		"code":      bobLoginCode,
	})
	if rrBobLogin.Code != http.StatusOK {
		t.Fatalf("bob totp login failed: %d %s", rrBobLogin.Code, rrBobLogin.Body.String())
	}
	var bobLogin map[string]any
	_ = json.Unmarshal(rrBobLogin.Body.Bytes(), &bobLogin)
	if _, leaked := bobLogin["sync_key"]; leaked {
		t.Fatalf("v2 TOTP login exposed a server-held sync key: %v", bobLogin)
	}

	// A user cannot bind a session to another user's device identifier.
	for _, endpoint := range []string{"/api/auth/verify-totp", "/api/auth/login-totp"} {
		collision := doJSON(t, h, "POST", endpoint, "", map[string]any{
			"username":  "bob",
			"device_id": "dev-alice-1",
			"code":      bobLoginCode,
		})
		if collision.Code != http.StatusForbidden {
			t.Fatalf("%s should reject another user's device id, got %d: %s", endpoint, collision.Code, collision.Body.String())
		}
	}

	// 5. MaxUsers = 2 enforced on next invite
	rrInv2 := doJSON(t, h, "POST", "/api/invites", adminTok, nil)
	if rrInv2.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when max_users reached, got %d", rrInv2.Code)
	}

	// 6. Challenge-response login cannot silently enroll an unknown device.
	rrCh := doJSON(t, h, "POST", "/api/auth/challenge", "", map[string]any{
		"username":  "alice",
		"device_id": "dev-alice-2",
	})
	if rrCh.Code != http.StatusOK {
		t.Fatalf("challenge failed: %d", rrCh.Code)
	}
	var chRes map[string]any
	_ = json.Unmarshal(rrCh.Body.Bytes(), &chRes)
	challenge := chRes["challenge"].(string)
	ts := time.Now().Unix()
	msg := fmt.Sprintf("%s|%s|%d", challenge, "dev-alice-2", ts)
	sig := ed25519.Sign(privAdmin, []byte(msg))

	rrLogin := doJSON(t, h, "POST", "/api/auth/login", "", map[string]any{
		"username":    "alice",
		"device_id":   "dev-alice-2",
		"device_name": "Alice Laptop",
		"challenge":   challenge,
		"timestamp":   ts,
		"signature":   base64.RawURLEncoding.EncodeToString(sig),
	})
	if rrLogin.Code != http.StatusUnauthorized {
		t.Fatalf("challenge login must not enroll an unknown device without TOTP, got %d: %s", rrLogin.Code, rrLogin.Body.String())
	}
	if _, err := srv.store.GetDevice("dev-alice-2"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("unknown device was enrolled by signature-only login: %v", err)
	}

	// The same challenge-response flow remains available to an already enrolled device.
	rrKnownChallenge := doJSON(t, h, "POST", "/api/auth/challenge", "", map[string]any{
		"username":  "alice",
		"device_id": "dev-alice-1",
	})
	if rrKnownChallenge.Code != http.StatusOK {
		t.Fatalf("known-device challenge failed: %d %s", rrKnownChallenge.Code, rrKnownChallenge.Body.String())
	}
	var knownChallengeRes map[string]any
	_ = json.Unmarshal(rrKnownChallenge.Body.Bytes(), &knownChallengeRes)
	knownChallenge := knownChallengeRes["challenge"].(string)
	knownTS := time.Now().Unix()
	knownMsg := fmt.Sprintf("%s|%s|%d", knownChallenge, "dev-alice-1", knownTS)
	knownSig := ed25519.Sign(privAdmin, []byte(knownMsg))
	knownLogin := doJSON(t, h, "POST", "/api/auth/login", "", map[string]any{
		"username":    "alice",
		"device_id":   "dev-alice-1",
		"device_name": "Alice Win",
		"challenge":   knownChallenge,
		"timestamp":   knownTS,
		"signature":   base64.RawURLEncoding.EncodeToString(knownSig),
	})
	if knownLogin.Code != http.StatusOK {
		t.Fatalf("known-device challenge login failed: %d %s", knownLogin.Code, knownLogin.Body.String())
	}

}

func TestExternalPreviewRequestsAreRateLimitedAndConcurrencyBounded(t *testing.T) {
	srv, h := newTestServer(t, 2)
	token := createTestSession(t, srv, "preview-member", "member")
	for i := 0; i < 15; i++ {
		response := doRaw(t, h, http.MethodGet, "/api/link-preview?url=http%3A%2F%2F127.0.0.1%2F", token, nil)
		if response.Code != http.StatusBadRequest {
			t.Fatalf("invalid private preview request %d should be rejected by URL validation, got %d %s", i+1, response.Code, response.Body.String())
		}
	}
	limited := doRaw(t, h, http.MethodGet, "/api/link-preview?url=http%3A%2F%2F127.0.0.1%2F", token, nil)
	if limited.Code != http.StatusTooManyRequests {
		t.Fatalf("external preview request over per-IP limit should be 429, got %d %s", limited.Code, limited.Body.String())
	}

	for i := 0; i < cap(srv.externalFetchSem); i++ {
		if !srv.acquireExternalFetch() {
			t.Fatalf("external fetch slot %d unexpectedly unavailable", i+1)
		}
	}
	if srv.acquireExternalFetch() {
		t.Fatal("external fetch concurrency limit was not enforced")
	}
	srv.releaseExternalFetch()
	if !srv.acquireExternalFetch() {
		t.Fatal("released external fetch slot was not made available")
	}
	for i := 0; i < cap(srv.externalFetchSem); i++ {
		srv.releaseExternalFetch()
	}
}

func TestHandleGiphyFallsBackWithoutConfiguredAPIKey(t *testing.T) {
	t.Setenv("GIPHY_API_KEY", "   ")
	srv, _ := newTestServer(t, 2)
	req := httptest.NewRequest(http.MethodGet, "/api/giphy?q=cat", nil)
	rr := httptest.NewRecorder()

	srv.handleGiphy(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200 with curated fallback, got %d: %s", rr.Code, rr.Body.String())
	}
	var response struct {
		Items []map[string]string `json:"items"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode Giphy fallback response: %v", err)
	}
	if len(response.Items) == 0 {
		t.Fatal("expected curated fallback GIFs when GIPHY_API_KEY is not configured")
	}
}

func TestHandleHealthzReturnsOKWhenDatabaseIsAvailable(t *testing.T) {
	srv, _ := newTestServer(t, 2)
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rr := httptest.NewRecorder()

	srv.handleHealthz(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200 for healthy database, got %d: %s", rr.Code, rr.Body.String())
	}
	var response map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode health response: %v", err)
	}
	if response["ok"] != true {
		t.Fatalf("expected ok=true, got %v", response["ok"])
	}
}

func TestHandleHealthzReturnsServiceUnavailableWhenDatabaseFails(t *testing.T) {
	srv, _ := newTestServer(t, 2)
	if err := srv.store.DB.Close(); err != nil {
		t.Fatalf("close test database: %v", err)
	}
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rr := httptest.NewRecorder()

	srv.handleHealthz(rr, req)

	if rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 for unavailable database, got %d: %s", rr.Code, rr.Body.String())
	}
	var response map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode health response: %v", err)
	}
	if response["ok"] != false {
		t.Fatalf("expected ok=false, got %v", response["ok"])
	}
}

func TestSetupAttemptsAreRateLimitedPerIP(t *testing.T) {
	_, h := newTestServer(t, 10)
	body := map[string]any{
		"setup_token": "wrong-token",
		"username":    "alice",
	}
	for i := 0; i < 3; i++ {
		response := doJSON(t, h, http.MethodPost, "/api/setup", "", body)
		if response.Code != http.StatusForbidden {
			t.Fatalf("setup attempt %d: status=%d body=%s", i+1, response.Code, response.Body.String())
		}
	}
	limited := doJSON(t, h, http.MethodPost, "/api/setup", "", body)
	if limited.Code != http.StatusTooManyRequests {
		t.Fatalf("fourth setup attempt should be rate limited, got %d %s", limited.Code, limited.Body.String())
	}
	if limited.Header().Get("Retry-After") == "" {
		t.Fatal("rate-limit response must include Retry-After")
	}
}

func TestTurnstileStepUpChallengeAndSingleUseGrant(t *testing.T) {
	srv, h := newTestServer(t, 10)
	srv.cfg.TurnstileSiteKey = "public-test-site-key"
	srv.cfg.TurnstileSecretKey = "server-only-test-secret"
	srv.cfg.TurnstileHostnames = []string{"example.com"}

	verify := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Errorf("parse siteverify form: %v", err)
		}
		if r.Form.Get("secret") != "server-only-test-secret" || r.Form.Get("response") != "test-turnstile-token" {
			t.Errorf("unexpected siteverify request fields")
		}
		if r.Form.Get("remoteip") != "192.0.2.1" {
			t.Errorf("remoteip = %q, want 192.0.2.1", r.Form.Get("remoteip"))
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"success":  true,
			"hostname": "example.com",
			"action":   "login",
		})
	}))
	defer verify.Close()
	srv.captchaVerifyURL = verify.URL
	srv.captchaHTTPClient = verify.Client()

	for i := 0; i < 3; i++ {
		srv.auth.RecordFailure("192.0.2.1", "alice")
	}
	loginBody := map[string]any{
		"username":  "alice",
		"device_id": "device-alice",
		"code":      "000000",
	}
	challengeResponse := doJSON(t, h, http.MethodPost, "/api/auth/login-totp", "", loginBody)
	if challengeResponse.Code != http.StatusPreconditionRequired {
		t.Fatalf("login should require step-up CAPTCHA, got %d %s", challengeResponse.Code, challengeResponse.Body.String())
	}
	var challengeBody map[string]any
	if err := json.Unmarshal(challengeResponse.Body.Bytes(), &challengeBody); err != nil {
		t.Fatal(err)
	}
	if challengeBody["captcha_required"] != true || challengeBody["captcha_url"] != "/captcha#"+challengeBody["captcha_challenge_id"].(string) {
		t.Fatalf("unexpected CAPTCHA challenge response: %#v", challengeBody)
	}
	challengeID := challengeBody["captcha_challenge_id"].(string)

	configResponse := doJSON(t, h, http.MethodPost, "/api/auth/captcha/challenge", "", map[string]any{"challenge_id": challengeID})
	if configResponse.Code != http.StatusOK {
		t.Fatalf("CAPTCHA config failed: %d %s", configResponse.Code, configResponse.Body.String())
	}
	var configBody map[string]any
	if err := json.Unmarshal(configResponse.Body.Bytes(), &configBody); err != nil {
		t.Fatal(err)
	}
	if configBody["site_key"] != "public-test-site-key" || configBody["action"] != "login" {
		t.Fatalf("unexpected CAPTCHA config: %#v", configBody)
	}

	complete := doJSON(t, h, http.MethodPost, "/api/auth/captcha/complete", "", map[string]any{
		"challenge_id": challengeID,
		"token":        "test-turnstile-token",
	})
	if complete.Code != http.StatusOK {
		t.Fatalf("CAPTCHA completion failed: %d %s", complete.Code, complete.Body.String())
	}
	status := doJSON(t, h, http.MethodPost, "/api/auth/captcha/status", "", map[string]any{"challenge_id": challengeID})
	if status.Code != http.StatusOK {
		t.Fatalf("CAPTCHA status failed: %d %s", status.Code, status.Body.String())
	}
	var statusBody map[string]any
	if err := json.Unmarshal(status.Body.Bytes(), &statusBody); err != nil {
		t.Fatal(err)
	}
	grant, ok := statusBody["captcha_grant"].(string)
	if !ok || grant == "" || statusBody["completed"] != true {
		t.Fatalf("completed CAPTCHA did not yield a grant: %#v", statusBody)
	}

	loginBody["captcha_grant"] = grant
	loginResponse := doJSON(t, h, http.MethodPost, "/api/auth/login-totp", "", loginBody)
	if loginResponse.Code != http.StatusUnauthorized {
		t.Fatalf("valid grant should pass CAPTCHA then reach credential check, got %d %s", loginResponse.Code, loginResponse.Body.String())
	}
	replay := doJSON(t, h, http.MethodPost, "/api/auth/login-totp", "", loginBody)
	if replay.Code != http.StatusPreconditionRequired {
		t.Fatalf("replayed grant should be rejected and require a new challenge, got %d %s", replay.Code, replay.Body.String())
	}
}

func TestTurnstileRejectsWrongActionAndMisconfiguration(t *testing.T) {
	srv, h := newTestServer(t, 10)
	srv.cfg.TurnstileSiteKey = "public-test-site-key"
	srv.cfg.TurnstileSecretKey = "server-only-test-secret"
	srv.cfg.TurnstileHostnames = []string{"example.com"}
	verify := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "hostname": "example.com", "action": "register"})
	}))
	defer verify.Close()
	srv.captchaVerifyURL = verify.URL
	srv.captchaHTTPClient = verify.Client()
	for i := 0; i < 3; i++ {
		srv.auth.RecordFailure("192.0.2.1", "alice")
	}
	challenge := doJSON(t, h, http.MethodPost, "/api/auth/login-totp", "", map[string]any{
		"username": "alice", "device_id": "device-alice", "code": "000000",
	})
	var body map[string]any
	if err := json.Unmarshal(challenge.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	challengeID := body["captcha_challenge_id"].(string)
	complete := doJSON(t, h, http.MethodPost, "/api/auth/captcha/complete", "", map[string]any{
		"challenge_id": challengeID, "token": "test-turnstile-token",
	})
	if complete.Code != http.StatusForbidden {
		t.Fatalf("wrong action should be rejected, got %d %s", complete.Code, complete.Body.String())
	}

	misconfigured, _ := newTestServer(t, 10)
	misconfigured.cfg.TurnstileSiteKey = "site-key-only"
	for i := 0; i < 3; i++ {
		misconfigured.auth.RecordFailure("192.0.2.1", "alice")
	}
	response := doJSON(t, misconfigured.Routes(), http.MethodPost, "/api/auth/login-totp", "", map[string]any{
		"username": "alice", "device_id": "device-alice", "code": "000000",
	})
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("partial Turnstile configuration should fail closed, got %d %s", response.Code, response.Body.String())
	}
}

func TestTurnstileRejectsUnlistedHostname(t *testing.T) {
	srv, h := newTestServer(t, 10)
	srv.cfg.TurnstileSiteKey = "public-test-site-key"
	srv.cfg.TurnstileSecretKey = "server-only-test-secret"
	srv.cfg.TurnstileHostnames = []string{"example.com"}
	verify := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "hostname": "attacker.example.net", "action": "login"})
	}))
	defer verify.Close()
	srv.captchaVerifyURL = verify.URL
	srv.captchaHTTPClient = verify.Client()
	for i := 0; i < 3; i++ {
		srv.auth.RecordFailure("192.0.2.1", "alice")
	}
	challenge := doJSON(t, h, http.MethodPost, "/api/auth/login-totp", "", map[string]any{
		"username": "alice", "device_id": "device-alice", "code": "000000",
	})
	var body map[string]any
	if err := json.Unmarshal(challenge.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	complete := doJSON(t, h, http.MethodPost, "/api/auth/captcha/complete", "", map[string]any{
		"challenge_id": body["captcha_challenge_id"], "token": "test-turnstile-token",
	})
	if complete.Code != http.StatusForbidden {
		t.Fatalf("unlisted hostname should be rejected, got %d %s", complete.Code, complete.Body.String())
	}
}

func TestCaptchaPageServesStaticExportWithoutCaching(t *testing.T) {
	srv, _ := newTestServer(t, 10)
	webDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(webDir, "captcha.html"), []byte("captcha-export-test"), 0o600); err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/captcha", nil)
	srv.handleCaptchaPage(recorder, request, webDir)
	if recorder.Code != http.StatusOK || recorder.Body.String() != "captcha-export-test" {
		t.Fatalf("captcha page response: status=%d body=%q", recorder.Code, recorder.Body.String())
	}
	if recorder.Header().Get("Cache-Control") != "no-store" || recorder.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("captcha page security headers missing: %#v", recorder.Header())
	}
}

func TestRegistrationRequiresCaptchaAfterRepeatedFailures(t *testing.T) {
	srv, h := newTestServer(t, 10)
	srv.cfg.TurnstileSiteKey = "public-test-site-key"
	srv.cfg.TurnstileSecretKey = "server-only-test-secret"
	srv.cfg.TurnstileHostnames = []string{"example.com"}
	for i := 0; i < 3; i++ {
		srv.auth.RecordFailure("192.0.2.1", "new-member")
	}
	response := doJSON(t, h, http.MethodPost, "/api/register", "", map[string]any{
		"username": "new-member", "invite_code": "HC-ABCD-EFGH", "device_id": "device-new-member",
	})
	if response.Code != http.StatusPreconditionRequired {
		t.Fatalf("registration should require CAPTCHA, got %d %s", response.Code, response.Body.String())
	}
}

func TestInitialSetupRequiresCaptchaAfterRepeatedFailures(t *testing.T) {
	srv, h := newTestServer(t, 10)
	srv.cfg.SetupToken = "setup-test-token"
	srv.cfg.TurnstileSiteKey = "public-test-site-key"
	srv.cfg.TurnstileSecretKey = "server-only-test-secret"
	srv.cfg.TurnstileHostnames = []string{"example.com"}
	for i := 0; i < 3; i++ {
		srv.auth.RecordFailure("192.0.2.1", "first-admin")
	}
	response := doJSON(t, h, http.MethodPost, "/api/setup", "", map[string]any{
		"setup_token": "setup-test-token", "username": "first-admin", "device_id": "device-admin",
	})
	if response.Code != http.StatusPreconditionRequired {
		t.Fatalf("first-admin setup should require CAPTCHA, got %d %s", response.Code, response.Body.String())
	}
}

func TestTotpVerificationRequiresCaptchaAfterRepeatedFailures(t *testing.T) {
	srv, h := newTestServer(t, 10)
	srv.cfg.TurnstileSiteKey = "public-test-site-key"
	srv.cfg.TurnstileSecretKey = "server-only-test-secret"
	srv.cfg.TurnstileHostnames = []string{"example.com"}
	for i := 0; i < 3; i++ {
		srv.auth.RecordFailure("192.0.2.1", "existing-member")
	}
	response := doJSON(t, h, http.MethodPost, "/api/auth/verify-totp", "", map[string]any{
		"username": "existing-member", "device_id": "device-member", "code": "000000",
	})
	if response.Code != http.StatusPreconditionRequired {
		t.Fatalf("TOTP verification should require CAPTCHA, got %d %s", response.Code, response.Body.String())
	}
}

func TestPrivateChannelHistoryAndChannelPatchPreservesACL(t *testing.T) {
	srv, h := newTestServer(t, 10)
	adminToken := createTestSession(t, srv, "acl-admin", "admin")
	aliceToken := createTestSession(t, srv, "acl-alice", "member")
	bobToken := createTestSession(t, srv, "acl-bob", "member")

	alice, err := srv.store.GetUserByUsername("acl-alice")
	if err != nil {
		t.Fatal(err)
	}

	created := doJSON(t, h, http.MethodPost, "/api/channels", adminToken, map[string]any{"name": "private-room"})
	if created.Code != http.StatusCreated {
		t.Fatalf("create channel status=%d body=%s", created.Code, created.Body.String())
	}
	var channel struct {
		ChannelID string `json:"channel_id"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &channel); err != nil {
		t.Fatal(err)
	}
	if channel.ChannelID == "" {
		t.Fatal("created private channel ID is empty")
	}

	updated := doJSON(t, h, http.MethodPatch, "/api/channels/"+channel.ChannelID, adminToken, map[string]any{
		"name":          "private-room",
		"allowed_users": []string{alice.UserID},
	})
	if updated.Code != http.StatusOK {
		t.Fatalf("set private ACL status=%d body=%s", updated.Code, updated.Body.String())
	}
	if _, _, err := srv.store.InsertMessageForUser(store.Message{
		MessageID:      "private-history-message",
		ChannelID:      channel.ChannelID,
		SenderUserID:   alice.UserID,
		SenderDeviceID: "acl-alice-device",
		KeyEpoch:       1,
		Ciphertext:     "private-ciphertext",
		Nonce:          "private-nonce",
		CreatedAt:      time.Now().Unix(),
	}, "member"); err != nil {
		t.Fatal(err)
	}

	bobHistory := doJSON(t, h, http.MethodGet, "/api/messages?channel_id="+channel.ChannelID, bobToken, nil)
	if bobHistory.Code != http.StatusNotFound {
		t.Fatalf("unauthorized history status=%d body=%s; want hidden 404", bobHistory.Code, bobHistory.Body.String())
	}
	aliceHistory := doJSON(t, h, http.MethodGet, "/api/messages?channel_id="+channel.ChannelID, aliceToken, nil)
	if aliceHistory.Code != http.StatusOK {
		t.Fatalf("authorized history status=%d body=%s", aliceHistory.Code, aliceHistory.Body.String())
	}
	var history struct {
		Messages []store.Message `json:"messages"`
	}
	if err := json.Unmarshal(aliceHistory.Body.Bytes(), &history); err != nil {
		t.Fatal(err)
	}
	if len(history.Messages) != 1 || history.Messages[0].MessageID != "private-history-message" {
		t.Fatalf("authorized history = %#v, want private message", history.Messages)
	}
	for _, messageID := range []string{"private-history-message-2", "private-history-message-3"} {
		if _, _, err := srv.store.InsertMessageForUser(store.Message{
			MessageID:      messageID,
			ChannelID:      channel.ChannelID,
			SenderUserID:   alice.UserID,
			SenderDeviceID: "acl-alice-device",
			KeyEpoch:       1,
			Ciphertext:     "private-ciphertext",
			Nonce:          "private-nonce",
			CreatedAt:      time.Now().Unix(),
		}, "member"); err != nil {
			t.Fatal(err)
		}
	}
	forwardHistory := doJSON(
		t,
		h,
		http.MethodGet,
		"/api/messages?channel_id="+channel.ChannelID+"&after_seq="+strconv.FormatInt(history.Messages[0].Seq, 10)+"&limit=1",
		aliceToken,
		nil,
	)
	if forwardHistory.Code != http.StatusOK {
		t.Fatalf("forward history status=%d body=%s", forwardHistory.Code, forwardHistory.Body.String())
	}
	var forwardPage struct {
		Messages []store.Message `json:"messages"`
		HasMore  bool            `json:"has_more"`
	}
	if err := json.Unmarshal(forwardHistory.Body.Bytes(), &forwardPage); err != nil {
		t.Fatal(err)
	}
	if len(forwardPage.Messages) != 1 || forwardPage.Messages[0].MessageID != "private-history-message-2" || !forwardPage.HasMore {
		t.Fatalf("forward history page = %#v, want next private message and has_more", forwardPage)
	}
	bobForwardHistory := doJSON(
		t,
		h,
		http.MethodGet,
		"/api/messages?channel_id="+channel.ChannelID+"&after_seq="+strconv.FormatInt(history.Messages[0].Seq, 10),
		bobToken,
		nil,
	)
	if bobForwardHistory.Code != http.StatusNotFound {
		t.Fatalf("unauthorized forward history status=%d body=%s; want hidden 404", bobForwardHistory.Code, bobForwardHistory.Body.String())
	}
	invalidCursor := doJSON(
		t,
		h,
		http.MethodGet,
		"/api/messages?channel_id="+channel.ChannelID+"&after_seq=bad",
		aliceToken,
		nil,
	)
	if invalidCursor.Code != http.StatusBadRequest {
		t.Fatalf("invalid forward cursor status=%d body=%s; want 400", invalidCursor.Code, invalidCursor.Body.String())
	}
	conflictingCursors := doJSON(
		t,
		h,
		http.MethodGet,
		"/api/messages?channel_id="+channel.ChannelID+"&before_seq=1&after_seq=1",
		aliceToken,
		nil,
	)
	if conflictingCursors.Code != http.StatusBadRequest {
		t.Fatalf("conflicting history cursors status=%d body=%s; want 400", conflictingCursors.Code, conflictingCursors.Body.String())
	}

	bobChannels := doJSON(t, h, http.MethodGet, "/api/channels", bobToken, nil)
	if bobChannels.Code != http.StatusOK {
		t.Fatalf("Bob channel list status=%d", bobChannels.Code)
	}
	if strings.Contains(bobChannels.Body.String(), channel.ChannelID) {
		t.Fatalf("private channel leaked in Bob's channel list: %s", bobChannels.Body.String())
	}

	renamed := doJSON(t, h, http.MethodPatch, "/api/channels/"+channel.ChannelID, adminToken, map[string]any{
		"name": "private-room-renamed",
	})
	if renamed.Code != http.StatusOK {
		t.Fatalf("name-only PATCH status=%d body=%s", renamed.Code, renamed.Body.String())
	}
	bobHistory = doJSON(t, h, http.MethodGet, "/api/messages?channel_id="+channel.ChannelID, bobToken, nil)
	if bobHistory.Code != http.StatusNotFound {
		t.Fatalf("name-only PATCH widened access; Bob history status=%d", bobHistory.Code)
	}

	unknownMember := doJSON(t, h, http.MethodPatch, "/api/channels/"+channel.ChannelID, adminToken, map[string]any{
		"name":          "private-room-renamed",
		"allowed_users": []string{"nonexistent-user"},
	})
	if unknownMember.Code != http.StatusNotFound {
		t.Fatalf("unknown channel member status=%d body=%s; want 404", unknownMember.Code, unknownMember.Body.String())
	}
	invalidMember := doJSON(t, h, http.MethodPatch, "/api/channels/"+channel.ChannelID, adminToken, map[string]any{
		"name":          "private-room-renamed",
		"allowed_users": []string{""},
	})
	if invalidMember.Code != http.StatusBadRequest {
		t.Fatalf("invalid channel member status=%d body=%s; want 400", invalidMember.Code, invalidMember.Body.String())
	}

	publicized := doJSON(t, h, http.MethodPatch, "/api/channels/"+channel.ChannelID, adminToken, map[string]any{
		"name":          "public-room",
		"allowed_users": []string{},
	})
	if publicized.Code != http.StatusOK {
		t.Fatalf("explicit ACL clear status=%d body=%s", publicized.Code, publicized.Body.String())
	}
	bobHistory = doJSON(t, h, http.MethodGet, "/api/messages?channel_id="+channel.ChannelID, bobToken, nil)
	if bobHistory.Code != http.StatusOK {
		t.Fatalf("explicitly public channel should be readable, got %d: %s", bobHistory.Code, bobHistory.Body.String())
	}
}

func createPrivateChannelForTest(t *testing.T, h http.Handler, adminToken string, name string, allowedUserIDs []string) string {
	t.Helper()
	created := doJSON(t, h, http.MethodPost, "/api/channels", adminToken, map[string]any{"name": name})
	if created.Code != http.StatusCreated {
		t.Fatalf("create channel status=%d body=%s", created.Code, created.Body.String())
	}
	var result struct {
		ChannelID string `json:"channel_id"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.ChannelID == "" {
		t.Fatal("created channel ID is empty")
	}
	updated := doJSON(t, h, http.MethodPatch, "/api/channels/"+result.ChannelID, adminToken, map[string]any{
		"name": name, "allowed_users": allowedUserIDs,
	})
	if updated.Code != http.StatusOK {
		t.Fatalf("set channel ACL status=%d body=%s", updated.Code, updated.Body.String())
	}
	return result.ChannelID
}

func uploadSharedMediaForTest(t *testing.T, h http.Handler, token, channelID, filename string, payload []byte) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", filename)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/media/upload?channel_id="+url.QueryEscape(channelID), &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+token)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

func TestSharedMediaStateUploadAndDownloadEnforceChannelACL(t *testing.T) {
	srv, h := newTestServer(t, 4)
	adminToken := createTestSession(t, srv, "media-acl-admin", "admin")
	aliceToken := createTestSession(t, srv, "media-acl-alice", "member")
	bobToken := createTestSession(t, srv, "media-acl-bob", "member")
	alice, err := srv.store.GetUserByUsername("media-acl-alice")
	if err != nil {
		t.Fatal(err)
	}
	channelID := createPrivateChannelForTest(t, h, adminToken, "private-media", []string{alice.UserID})

	if got := doJSON(t, h, http.MethodGet, "/api/media/state?channel_id="+channelID, bobToken, nil); got.Code != http.StatusNotFound {
		t.Fatalf("non-member media state status=%d body=%s; want hidden 404", got.Code, got.Body.String())
	}
	if got := doJSON(t, h, http.MethodGet, "/api/media/state?channel_id="+channelID, aliceToken, nil); got.Code != http.StatusOK {
		t.Fatalf("member media state status=%d body=%s", got.Code, got.Body.String())
	}
	if got := doJSON(t, h, http.MethodGet, "/api/media/state?channel_id="+channelID, adminToken, nil); got.Code != http.StatusOK {
		t.Fatalf("admin media state status=%d body=%s", got.Code, got.Body.String())
	}
	if got := doJSON(t, h, http.MethodGet, "/api/media/state?channel_id=global", bobToken, nil); got.Code != http.StatusOK {
		t.Fatalf("global media state should remain visible to authenticated users: status=%d body=%s", got.Code, got.Body.String())
	}

	multipartTempDir := t.TempDir()
	t.Setenv("TMPDIR", multipartTempDir)
	deniedUpload := uploadSharedMediaForTest(t, h, bobToken, channelID, "forbidden.mp3", make([]byte, 2<<20))
	if deniedUpload.Code != http.StatusNotFound {
		t.Fatalf("non-member media upload status=%d body=%s; want hidden 404", deniedUpload.Code, deniedUpload.Body.String())
	}
	tempEntries, err := os.ReadDir(multipartTempDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(tempEntries) != 0 {
		t.Fatalf("unauthorized multipart upload created %d temporary file(s) before ACL rejection", len(tempEntries))
	}
	uploaded := uploadSharedMediaForTest(t, h, aliceToken, channelID, "private.mp3", []byte("private media bytes"))
	if uploaded.Code != http.StatusCreated {
		t.Fatalf("member media upload status=%d body=%s", uploaded.Code, uploaded.Body.String())
	}
	var media struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(uploaded.Body.Bytes(), &media); err != nil {
		t.Fatal(err)
	}
	if media.URL == "" {
		t.Fatal("media upload returned an empty URL")
	}

	if got := doRaw(t, h, http.MethodGet, media.URL, bobToken, nil); got.Code != http.StatusNotFound {
		t.Fatalf("non-member media download status=%d; want hidden 404", got.Code)
	}
	if got := doRaw(t, h, http.MethodGet, media.URL, aliceToken, nil); got.Code != http.StatusOK || got.Body.String() != "private media bytes" {
		t.Fatalf("member media download status=%d body=%q", got.Code, got.Body.String())
	}
	if got := doRaw(t, h, http.MethodGet, media.URL, adminToken, nil); got.Code != http.StatusOK {
		t.Fatalf("admin media download status=%d body=%s", got.Code, got.Body.String())
	}
	if got := doRaw(t, h, http.MethodGet, "/api/media/not-a-uuid.mp3", aliceToken, nil); got.Code != http.StatusNotFound {
		t.Fatalf("invalid shared media identifier status=%d; want 404", got.Code)
	}

	// Membership changes revoke access to both the state and its stored media.
	updated := doJSON(t, h, http.MethodPatch, "/api/channels/"+channelID, adminToken, map[string]any{
		"name": "private-media", "allowed_users": []string{func() string {
			user, err := srv.store.GetUserByUsername("media-acl-bob")
			if err != nil {
				t.Fatal(err)
			}
			return user.UserID
		}()},
	})
	if updated.Code != http.StatusOK {
		t.Fatalf("revoke/transfer channel membership status=%d body=%s", updated.Code, updated.Body.String())
	}
	if got := doJSON(t, h, http.MethodGet, "/api/media/state?channel_id="+channelID, aliceToken, nil); got.Code != http.StatusNotFound {
		t.Fatalf("removed member media state status=%d; want 404", got.Code)
	}
	if got := doRaw(t, h, http.MethodGet, media.URL, aliceToken, nil); got.Code != http.StatusNotFound {
		t.Fatalf("removed member media download status=%d; want 404", got.Code)
	}
	if got := doRaw(t, h, http.MethodGet, media.URL, bobToken, nil); got.Code != http.StatusOK {
		t.Fatalf("new member media download status=%d body=%s", got.Code, got.Body.String())
	}
}

func TestSharedMediaUploadRejectsOversizeInsteadOfSilentlyTruncating(t *testing.T) {
	srv, h := newTestServer(t, 2)
	adminToken := createTestSession(t, srv, "media-size-admin", "admin")
	aliceToken := createTestSession(t, srv, "media-size-alice", "member")
	alice, err := srv.store.GetUserByUsername("media-size-alice")
	if err != nil {
		t.Fatal(err)
	}
	channelID := createPrivateChannelForTest(t, h, adminToken, "media-size", []string{alice.UserID})

	multipartTempDir := t.TempDir()
	t.Setenv("TMPDIR", multipartTempDir)
	payload := make([]byte, store.MaxSharedMediaBytes+1)
	response := uploadSharedMediaForTest(t, h, aliceToken, channelID, "oversize.mp3", payload)
	if response.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversize media upload status=%d body=%s; want 413", response.Code, response.Body.String())
	}
	mediaDir := filepath.Join(srv.cfg.DataDir, "shared_media")
	entries, err := os.ReadDir(mediaDir)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("oversize media upload left %d stored file(s)", len(entries))
	}
	tempEntries, err := os.ReadDir(multipartTempDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(tempEntries) != 0 {
		t.Fatalf("multipart parser left %d temporary file(s) after rejected upload", len(tempEntries))
	}
}

func TestSharedMediaUploadRejectsExcessConcurrencyBeforeReadingBody(t *testing.T) {
	srv, h := newTestServer(t, 2)
	adminToken := createTestSession(t, srv, "media-concurrency-admin", "admin")
	aliceToken := createTestSession(t, srv, "media-concurrency-alice", "member")
	alice, err := srv.store.GetUserByUsername("media-concurrency-alice")
	if err != nil {
		t.Fatal(err)
	}
	channelID := createPrivateChannelForTest(t, h, adminToken, "media-concurrency", []string{alice.UserID})

	for i := 0; i < maxConcurrentSharedMediaUploads; i++ {
		srv.sharedMediaUploadSem <- struct{}{}
	}
	defer func() {
		for i := 0; i < maxConcurrentSharedMediaUploads; i++ {
			<-srv.sharedMediaUploadSem
		}
	}()

	multipartTempDir := t.TempDir()
	t.Setenv("TMPDIR", multipartTempDir)
	response := uploadSharedMediaForTest(t, h, aliceToken, channelID, "busy.mp3", make([]byte, 2<<20))
	if response.Code != http.StatusTooManyRequests {
		t.Fatalf("concurrent media upload status=%d body=%s; want 429", response.Code, response.Body.String())
	}
	if response.Header().Get("Retry-After") != "2" {
		t.Fatalf("Retry-After = %q; want 2", response.Header().Get("Retry-After"))
	}
	entries, err := os.ReadDir(multipartTempDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("rejected concurrent upload created %d temporary file(s)", len(entries))
	}
}

func TestSharedMediaUploadRequiresSingleChannelScopeBeforeParsing(t *testing.T) {
	srv, h := newTestServer(t, 2)
	aliceToken := createTestSession(t, srv, "media-scope-alice", "member")
	multipartTempDir := t.TempDir()
	t.Setenv("TMPDIR", multipartTempDir)

	for _, path := range []string{
		"/api/media/upload",
		"/api/media/upload?channel_id=",
		"/api/media/upload?channel_id=general&channel_id=global",
	} {
		var body bytes.Buffer
		writer := multipart.NewWriter(&body)
		part, err := writer.CreateFormFile("file", "denied.mp3")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write(make([]byte, 2<<20)); err != nil {
			t.Fatal(err)
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, path, &body)
		req.Header.Set("Content-Type", writer.FormDataContentType())
		req.Header.Set("Authorization", "Bearer "+aliceToken)
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		if rr.Code != http.StatusBadRequest {
			t.Fatalf("upload without one unambiguous channel scope %q returned %d; want 400", path, rr.Code)
		}
	}
	entries, err := os.ReadDir(multipartTempDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("invalid channel-scope requests created %d multipart temp file(s)", len(entries))
	}
}

func TestKanbanRESTHardeningAndCompatibility(t *testing.T) {
	srv, h := newTestServer(t, 3)
	adminToken := createTestSession(t, srv, "kbn-admin", "admin")
	memberToken := createTestSession(t, srv, "kbn-member", "member")
	memberUser, err := srv.store.GetUserByUsername("kbn-member")
	if err != nil {
		t.Fatal(err)
	}

	// Missing task returns 404 on GET, PATCH, DELETE.
	if rr := doRaw(t, h, http.MethodGet, "/api/kanban/missing-id", memberToken, nil); rr.Code != http.StatusNotFound {
		t.Fatalf("GET missing kanban status = %d, want 404", rr.Code)
	}
	if rr := doJSON(t, h, http.MethodPatch, "/api/kanban/missing-id", memberToken, map[string]any{"title": "x"}); rr.Code != http.StatusNotFound {
		t.Fatalf("PATCH missing kanban status = %d, want 404", rr.Code)
	}
	if rr := doRaw(t, h, http.MethodDelete, "/api/kanban/missing-id", memberToken, nil); rr.Code != http.StatusNotFound {
		t.Fatalf("DELETE missing kanban status = %d, want 404", rr.Code)
	}

	// Create task with invalid assignee -> 400.
	if rr := doJSON(t, h, http.MethodPost, "/api/kanban", adminToken, map[string]any{
		"title": "Bad assignee", "assignee_id": "no-such-user",
	}); rr.Code != http.StatusBadRequest {
		t.Fatalf("POST invalid assignee status = %d, want 400", rr.Code)
	}

	// Create valid task.
	createRR := doJSON(t, h, http.MethodPost, "/api/kanban", adminToken, map[string]any{
		"title":       "REST Kanban",
		"description": "Original desc",
		"column_id":   "todo",
		"priority":    "high",
		"assignee_id": memberUser.UserID,
	})
	if createRR.Code != http.StatusCreated {
		t.Fatalf("POST kanban status = %d: %s", createRR.Code, createRR.Body.String())
	}
	var created store.KanbanTask
	_ = json.Unmarshal(createRR.Body.Bytes(), &created)

	// Partial PATCH (column only) must preserve title, description, priority, assignee_id.
	patchRR := doJSON(t, h, http.MethodPatch, "/api/kanban/"+created.TaskID, memberToken, map[string]any{
		"column_id": "in_progress",
	})
	if patchRR.Code != http.StatusOK {
		t.Fatalf("partial PATCH status = %d: %s", patchRR.Code, patchRR.Body.String())
	}
	var updated store.KanbanTask
	_ = json.Unmarshal(patchRR.Body.Bytes(), &updated)
	if updated.ColumnID != "in_progress" || updated.Title != "REST Kanban" || updated.Description != "Original desc" || updated.AssigneeID != memberUser.UserID {
		t.Fatalf("partial PATCH lost fields: %+v", updated)
	}

	// GET single task.
	getRR := doRaw(t, h, http.MethodGet, "/api/kanban/"+created.TaskID, memberToken, nil)
	if getRR.Code != http.StatusOK {
		t.Fatalf("GET kanban task status = %d", getRR.Code)
	}

	// DELETE task -> 200, second DELETE -> 404.
	if delRR := doRaw(t, h, http.MethodDelete, "/api/kanban/"+created.TaskID, memberToken, nil); delRR.Code != http.StatusOK {
		t.Fatalf("DELETE kanban status = %d", delRR.Code)
	}
	if delRR2 := doRaw(t, h, http.MethodDelete, "/api/kanban/"+created.TaskID, memberToken, nil); delRR2.Code != http.StatusNotFound {
		t.Fatalf("second DELETE kanban status = %d, want 404", delRR2.Code)
	}
}

func TestAdminMCPKeysAndBotsRESTAndBotLoginRejection(t *testing.T) {
	srv, h := newTestServer(t, 2)
	adminToken := createTestSession(t, srv, "mcp-rest-admin", "admin")
	memberToken := createTestSession(t, srv, "mcp-rest-member", "member")

	// Member cannot create/list/revoke MCP keys or create bots.
	if rr := doJSON(t, h, http.MethodPost, "/api/admin/mcp-keys", memberToken, map[string]any{"name": "x", "preset": "admin"}); rr.Code != http.StatusForbidden {
		t.Fatalf("member POST /api/admin/mcp-keys status = %d, want 403", rr.Code)
	}
	if rr := doRaw(t, h, http.MethodGet, "/api/admin/mcp-keys", memberToken, nil); rr.Code != http.StatusForbidden {
		t.Fatalf("member GET /api/admin/mcp-keys status = %d, want 403", rr.Code)
	}
	if rr := doJSON(t, h, http.MethodPost, "/api/bots", memberToken, map[string]any{"username": "mybot"}); rr.Code != http.StatusForbidden {
		t.Fatalf("member POST /api/bots status = %d, want 403", rr.Code)
	}

	// Admin creates MCP key -> raw secret returned once; GET list hides secret & hash.
	keyRR := doJSON(t, h, http.MethodPost, "/api/admin/mcp-keys", adminToken, map[string]any{
		"name":   "ci-kanban-key",
		"preset": "kanban",
	})
	if keyRR.Code != http.StatusCreated {
		t.Fatalf("POST /api/admin/mcp-keys status = %d: %s", keyRR.Code, keyRR.Body.String())
	}
	var keyBody map[string]any
	_ = json.Unmarshal(keyRR.Body.Bytes(), &keyBody)
	rawKey := keyBody["api_key"].(string)
	keyID := keyBody["key"].(map[string]any)["key_id"].(string)

	listKeysRR := doRaw(t, h, http.MethodGet, "/api/admin/mcp-keys", adminToken, nil)
	if listKeysRR.Code != http.StatusOK || strings.Contains(listKeysRR.Body.String(), rawKey) || strings.Contains(listKeysRR.Body.String(), "key_hash") {
		t.Fatalf("GET /api/admin/mcp-keys leaked secret or failed: %d %s", listKeysRR.Code, listKeysRR.Body.String())
	}

	// Admin creates a bot via REST.
	botRR := doJSON(t, h, http.MethodPost, "/api/bots", adminToken, map[string]any{
		"username":         "restbot",
		"display_name":     "REST Bot",
		"allowed_channels": []string{"general"},
	})
	if botRR.Code != http.StatusCreated {
		t.Fatalf("POST /api/bots status = %d: %s", botRR.Code, botRR.Body.String())
	}
	var botBody map[string]any
	_ = json.Unmarshal(botRR.Body.Bytes(), &botBody)
	botID := botBody["bot"].(map[string]any)["bot_id"].(string)

	// Bot accounts cannot use human prelogin or TOTP endpoints.
	if rr := doRaw(t, h, http.MethodGet, "/api/auth/prelogin?username=restbot", "", nil); rr.Code != http.StatusNotFound {
		t.Fatalf("bot prelogin status = %d, want 404", rr.Code)
	}
	if rr := doJSON(t, h, http.MethodPost, "/api/auth/verify-totp", "", map[string]any{
		"username": "restbot", "device_id": "d1", "code": "000000",
	}); rr.Code != http.StatusUnauthorized {
		t.Fatalf("bot verify-totp status = %d, want 401", rr.Code)
	}

	// Rotate bot key and revoke admin key.
	rotRR := doRaw(t, h, http.MethodPost, "/api/bots/"+botID+"/rotate-key", adminToken, nil)
	if rotRR.Code != http.StatusOK {
		t.Fatalf("POST /api/bots/%s/rotate-key status = %d: %s", botID, rotRR.Code, rotRR.Body.String())
	}
	if delKeyRR := doRaw(t, h, http.MethodDelete, "/api/admin/mcp-keys/"+keyID, adminToken, nil); delKeyRR.Code != http.StatusOK {
		t.Fatalf("DELETE /api/admin/mcp-keys/%s status = %d", keyID, delKeyRR.Code)
	}
}

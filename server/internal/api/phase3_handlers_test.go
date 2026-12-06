package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"hypercord/server/internal/auth"
	"hypercord/server/internal/config"
	"hypercord/server/internal/store"
	"hypercord/server/internal/ws"
)

func TestPhase3KanbanV2PollVotesAndResumableUploadStatus(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	am := auth.NewManager()
	hub := ws.NewHub(st, nil)
	cfg := config.Config{
		DataDir:           dir,
		MaxUsers:          10,
		MaxBots:           5,
		MaxFileBytes:      16 * 1024 * 1024,
		StorageQuotaBytes: 64 * 1024 * 1024,
		AppVersion:        "2.0.0",
	}
	srv := NewServer(cfg, st, am, hub, nil)
	h := srv.Routes()

	now := time.Now().Unix()
	u1 := store.User{
		UserID: "u-p3-1", Username: "alice", DisplayName: "Alice", Role: "admin",
		KdfSalt: "0123456789abcdef0123456789abcdef", AuthPubkey: make([]byte, 32), IdentityPubkey: make([]byte, 32),
		EncKeyBundle: "{}", BundleVersion: 2, CreatedAt: now, TotpVerified: true, TotpSecret: "JBSWY3DPEHPK3PXP",
	}
	d1 := store.Device{DeviceID: "dev-p3-1", UserID: u1.UserID, DeviceName: "Web", CreatedAt: now, LastSeenAt: now}
	if err := st.CreateUserByAdmin(10, u1, d1, nil); err != nil {
		t.Fatal(err)
	}
	u2 := store.User{
		UserID: "u-p3-2", Username: "bob", DisplayName: "Bob", Role: "member",
		KdfSalt: "abcdef0123456789abcdef0123456789", AuthPubkey: make([]byte, 32), IdentityPubkey: make([]byte, 32),
		EncKeyBundle: "{}", BundleVersion: 2, CreatedAt: now, TotpVerified: true, TotpSecret: "JBSWY3DPEHPK3PXP",
	}
	d2 := store.Device{DeviceID: "dev-p3-2", UserID: u2.UserID, DeviceName: "Web", CreatedAt: now, LastSeenAt: now}
	if err := st.CreateUserByAdmin(10, u2, d2, nil); err != nil {
		t.Fatal(err)
	}
	tok1, hash1, _ := auth.NewToken()
	tok2, hash2, _ := auth.NewToken()
	if err := st.CreateSession(hash1, u1.UserID, d1.DeviceID, now+3600); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateSession(hash2, u2.UserID, d2.DeviceID, now+3600); err != nil {
		t.Fatal(err)
	}

	// 1) Kanban task with due_at, tags, checklist + comments + delete auth boundary
	dueAt := now + 86400
	createBody, _ := json.Marshal(map[string]any{
		"title":     "Ship Phase 3",
		"priority":  "high",
		"due_at":    dueAt,
		"tags":      []string{"backend", "v2"},
		"checklist": []map[string]any{{"id": "c1", "text": "Write tests", "done": true}},
	})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/kanban", bytes.NewReader(createBody))
	req.Header.Set("Authorization", "Bearer "+tok1)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create kanban status=%d body=%s", rec.Code, rec.Body.String())
	}
	var created struct {
		TaskID    string                      `json:"task_id"`
		DueAt     *int64                      `json:"due_at"`
		Tags      []string                    `json:"tags"`
		Checklist []store.KanbanChecklistItem `json:"checklist"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.TaskID == "" || created.DueAt == nil || *created.DueAt != dueAt || len(created.Tags) != 2 || len(created.Checklist) != 1 {
		t.Fatalf("unexpected enriched task: %+v", created)
	}

	// Add comment as alice
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/kanban/"+created.TaskID+"/comments", bytes.NewBufferString(`{"body":"Looks solid"}`))
	req.Header.Set("Authorization", "Bearer "+tok1)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create comment status=%d body=%s", rec.Code, rec.Body.String())
	}
	var commentResp struct {
		Comment store.KanbanComment `json:"comment"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &commentResp)

	// Member bob must NOT delete alice's comment
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodDelete, "/api/kanban/"+created.TaskID+"/comments/"+commentResp.Comment.CommentID, nil)
	req.Header.Set("Authorization", "Bearer "+tok2)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 when non-author deletes comment, got %d", rec.Code)
	}

	// Author alice can delete her own comment
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodDelete, "/api/kanban/"+created.TaskID+"/comments/"+commentResp.Comment.CommentID, nil)
	req.Header.Set("Authorization", "Bearer "+tok1)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("author delete comment status=%d", rec.Code)
	}

	// 2) Poll votes on a channel message
	msg := store.Message{
		MessageID:      "msg-poll-1",
		ChannelID:      "general",
		SenderUserID:   u1.UserID,
		SenderDeviceID: d1.DeviceID,
		KeyEpoch:       1,
		Ciphertext:     "Y3Q",
		Nonce:          "bm9uY2U",
		CreatedAt:      now,
	}
	if _, _, err := st.InsertMessageForUser(msg, "admin"); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/messages/msg-poll-1/poll-votes", bytes.NewBufferString(`{"option_idx":1,"multi":false}`))
	req.Header.Set("Authorization", "Bearer "+tok2)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("poll vote status=%d body=%s", rec.Code, rec.Body.String())
	}
	var voteResp struct {
		Active bool             `json:"active"`
		Votes  []store.PollVote `json:"votes"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &voteResp)
	if !voteResp.Active || len(voteResp.Votes) != 1 || voteResp.Votes[0].OptionIdx != 1 {
		t.Fatalf("unexpected poll vote resp: %+v", voteResp)
	}

	// 3) Resumable File Transfer v3 status endpoint (2-chunk partial upload)
	twoChunkSize := maxUploadChunkBytes + 100
	initBody, _ := json.Marshal(map[string]any{"size": twoChunkSize, "chunk_count": 2})
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/files", bytes.NewReader(initBody))
	req.Header.Set("Authorization", "Bearer "+tok1)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("init upload status=%d body=%s", rec.Code, rec.Body.String())
	}
	var upInit struct {
		UploadID string `json:"upload_id"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &upInit)

	// Upload chunk 0 only
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/files/"+upInit.UploadID+"/chunks/0", bytes.NewReader(bytes.Repeat([]byte{0x42}, int(maxUploadChunkBytes))))
	req.Header.Set("Authorization", "Bearer "+tok1)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("put chunk 0 status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Owner queries status -> received_chunks == [0]
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/files/"+upInit.UploadID+"/status", nil)
	req.Header.Set("Authorization", "Bearer "+tok1)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("upload status code=%d body=%s", rec.Code, rec.Body.String())
	}
	var stResp struct {
		ReceivedChunks []int `json:"received_chunks"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &stResp)
	if len(stResp.ReceivedChunks) != 1 || stResp.ReceivedChunks[0] != 0 {
		t.Fatalf("expected received_chunks=[0], got %+v", stResp.ReceivedChunks)
	}

	// Non-owner querying upload status must get 404 (does not leak upload existence)
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/files/"+upInit.UploadID+"/status", nil)
	req.Header.Set("Authorization", "Bearer "+tok2)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for non-owner upload status, got %d", rec.Code)
	}
}

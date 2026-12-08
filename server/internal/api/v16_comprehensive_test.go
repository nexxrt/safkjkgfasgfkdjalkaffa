package api

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"hypercord/server/internal/auth"
	"hypercord/server/internal/config"
	"hypercord/server/internal/e2ee"
	"hypercord/server/internal/store"
	"hypercord/server/internal/ws"
)

func setupV16APIServer(t *testing.T) (*Server, http.Handler, *store.Store, string, string, string, string) {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	am := auth.NewManager()
	hub := ws.NewHub(st, nil)
	cfg := config.Config{MCPEnabled: true, MaxUsers: 10, MaxBots: 10, AppVersion: "1.6.0", AllowedOrigins: []string{"https://hc.nexxrt.com"}}
	srv := NewServer(cfg, st, am, hub, nil)
	h := srv.Routes()

	adminID := "u-v16-admin"
	memberID := "u-v16-bob"
	now := time.Now().Unix()
	createUser := func(id, uname, role string, verified bool) string {
		u := store.User{
			UserID: id, Username: uname, DisplayName: uname, Role: role,
			KdfSalt: "0123456789abcdef0123456789abcdef", AuthPubkey: make([]byte, 32), IdentityPubkey: make([]byte, 32),
			EncKeyBundle: "{}", BundleVersion: 2, CreatedAt: now, TotpVerified: verified, TotpSecret: "JBSWY3DPEHPK3PXP",
		}
		d := store.Device{DeviceID: "dev-" + uname, UserID: id, DeviceName: "Web", CreatedAt: now, LastSeenAt: now}
		if err := st.CreateUserByAdmin(10, u, d, nil); err != nil {
			t.Fatal(err)
		}
		rawTok, hashTok, _ := auth.NewToken()
		if err := st.CreateSession(hashTok, id, d.DeviceID, time.Now().Add(time.Hour).Unix()); err != nil {
			t.Fatal(err)
		}
		return rawTok
	}
	adminTok := createUser(adminID, "alice", "admin", true)
	memberTok := createUser(memberID, "bob", "member", true)
	return srv, h, st, adminID, adminTok, memberID, memberTok
}

func doJSONReq(h http.Handler, method, path, tok string, body any, headers map[string]string) *httptest.ResponseRecorder {
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

func TestV16PasskeysFullHTTPLifecycleAndSecurityGuards(t *testing.T) {
	_, h, st, _, adminTok, _, memberTok := setupV16APIServer(t)
	originHdr := map[string]string{"Origin": "https://hc.nexxrt.com"}

	// 0. Disallowed Origin MUST be rejected with 403.
	if rrEvil := doJSONReq(h, http.MethodPost, "/api/auth/passkeys/register/begin", adminTok, nil, map[string]string{"Origin": "https://evil.example"}); rrEvil.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for disallowed origin, got %d %s", rrEvil.Code, rrEvil.Body.String())
	}

	// 1. Register ES256 Passkey for alice.
	rrBegin := doJSONReq(h, http.MethodPost, "/api/auth/passkeys/register/begin", adminTok, nil, originHdr)
	if rrBegin.Code != http.StatusOK {
		t.Fatalf("register/begin failed: %d %s", rrBegin.Code, rrBegin.Body.String())
	}
	var beginResp struct {
		Challenge string `json:"challenge"`
	}
	_ = json.Unmarshal(rrBegin.Body.Bytes(), &beginResp)

	ecPriv, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	spki, _ := x509.MarshalPKIXPublicKey(&ecPriv.PublicKey)

	clientDataCreate, _ := json.Marshal(map[string]any{
		"type":      "webauthn.create",
		"challenge": beginResp.Challenge,
		"origin":    "https://hc.nexxrt.com",
	})
	rpHash := sha256.Sum256([]byte("hc.nexxrt.com"))
	regAuthData := make([]byte, 37)
	copy(regAuthData[:32], rpHash[:])
	regAuthData[32] = 0x05 // UP|UV

	// Malformed pubkey_spki must be rejected (400).
	rrBadPub := doJSONReq(h, http.MethodPost, "/api/auth/passkeys/register/finish", adminTok, map[string]any{
		"challenge":          beginResp.Challenge,
		"cred_id":            "cred-bad",
		"pubkey_spki":        base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{0xab}, 64)),
		"alg":                -7,
		"client_data_json":   base64.RawURLEncoding.EncodeToString(clientDataCreate),
		"authenticator_data": base64.RawURLEncoding.EncodeToString(regAuthData),
	}, originHdr)
	if rrBadPub.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid pubkey_spki, got %d: %s", rrBadPub.Code, rrBadPub.Body.String())
	}

	// Re-issue challenge (prior was single-use consumed) and register valid ES256 credential.
	rrBegin = doJSONReq(h, http.MethodPost, "/api/auth/passkeys/register/begin", adminTok, nil, originHdr)
	_ = json.Unmarshal(rrBegin.Body.Bytes(), &beginResp)
	clientDataCreate, _ = json.Marshal(map[string]any{
		"type":      "webauthn.create",
		"challenge": beginResp.Challenge,
		"origin":    "https://hc.nexxrt.com",
	})
	rrReg := doJSONReq(h, http.MethodPost, "/api/auth/passkeys/register/finish", adminTok, map[string]any{
		"challenge":          beginResp.Challenge,
		"cred_id":            "cred-alice-1",
		"name":               "YubiKey 5",
		"pubkey_spki":        base64.RawURLEncoding.EncodeToString(spki),
		"alg":                -7,
		"client_data_json":   base64.RawURLEncoding.EncodeToString(clientDataCreate),
		"authenticator_data": base64.RawURLEncoding.EncodeToString(regAuthData),
	}, originHdr)
	if rrReg.Code != http.StatusCreated {
		t.Fatalf("register/finish failed: %d %s", rrReg.Code, rrReg.Body.String())
	}

	// 2. Cross-user DELETE MUST fail (404).
	if rrDelCross := doJSONReq(h, http.MethodDelete, "/api/auth/passkeys/cred-alice-1", memberTok, nil, nil); rrDelCross.Code != http.StatusNotFound {
		t.Fatalf("bob deleted alice's passkey! status=%d", rrDelCross.Code)
	}

	// 3. Username/passkey enumeration guard: unknown user AND bob (no passkeys) both return 401!
	rrUnknown := doJSONReq(h, http.MethodPost, "/api/auth/passkeys/login/begin", "", map[string]any{"username": "nobody"}, originHdr)
	rrNoKeys := doJSONReq(h, http.MethodPost, "/api/auth/passkeys/login/begin", "", map[string]any{"username": "bob"}, originHdr)
	if rrUnknown.Code != http.StatusUnauthorized || rrNoKeys.Code != http.StatusUnauthorized {
		t.Fatalf("enumeration oracle detected: unknown=%d noKeys=%d", rrUnknown.Code, rrNoKeys.Code)
	}

	// 4. Login with valid ES256 assertion (signCount=5) succeeds and returns working session token.
	rrLoginBegin := doJSONReq(h, http.MethodPost, "/api/auth/passkeys/login/begin", "", map[string]any{"username": "alice"}, originHdr)
	if rrLoginBegin.Code != http.StatusOK {
		t.Fatalf("login/begin failed: %d %s", rrLoginBegin.Code, rrLoginBegin.Body.String())
	}
	var loginBegin struct {
		Challenge string `json:"challenge"`
	}
	_ = json.Unmarshal(rrLoginBegin.Body.Bytes(), &loginBegin)

	signLogin := func(challenge string, flags byte, signCount uint32) (adB64, cdB64, sigB64 string) {
		cd, _ := json.Marshal(map[string]any{
			"type":      "webauthn.get",
			"challenge": challenge,
			"origin":    "https://hc.nexxrt.com",
		})
		ad := make([]byte, 37)
		copy(ad[:32], rpHash[:])
		ad[32] = flags
		binary.BigEndian.PutUint32(ad[33:37], signCount)
		cHash := sha256.Sum256(cd)
		signed := append(append([]byte{}, ad...), cHash[:]...)
		digest := sha256.Sum256(signed)
		sig, _ := ecdsa.SignASN1(rand.Reader, ecPriv, digest[:])
		return base64.RawURLEncoding.EncodeToString(ad), base64.RawURLEncoding.EncodeToString(cd), base64.RawURLEncoding.EncodeToString(sig)
	}

	ad5, cd5, sig5 := signLogin(loginBegin.Challenge, 0x05, 5)
	rrLoginFin := doJSONReq(h, http.MethodPost, "/api/auth/passkeys/login/finish", "", map[string]any{
		"challenge":          loginBegin.Challenge,
		"cred_id":            "cred-alice-1",
		"authenticator_data": ad5,
		"client_data_json":   cd5,
		"signature":          sig5,
		"device_id":          "dev-passkey-1",
		"device_name":        "Passkey Test",
	}, originHdr)
	if rrLoginFin.Code != http.StatusOK || !strings.Contains(rrLoginFin.Body.String(), `"session_token"`) {
		t.Fatalf("passkey login/finish failed: %d %s", rrLoginFin.Code, rrLoginFin.Body.String())
	}

	// 5. signCount=0 rollback attack against stored signCount=5 MUST fail (401) and keep DB sign_count == 5!
	rrLoginBegin2 := doJSONReq(h, http.MethodPost, "/api/auth/passkeys/login/begin", "", map[string]any{"username": "alice"}, originHdr)
	_ = json.Unmarshal(rrLoginBegin2.Body.Bytes(), &loginBegin)
	ad0, cd0, sig0 := signLogin(loginBegin.Challenge, 0x05, 0)
	rrRollback := doJSONReq(h, http.MethodPost, "/api/auth/passkeys/login/finish", "", map[string]any{
		"challenge":          loginBegin.Challenge,
		"cred_id":            "cred-alice-1",
		"authenticator_data": ad0,
		"client_data_json":   cd0,
		"signature":          sig0,
	}, originHdr)
	if rrRollback.Code != http.StatusUnauthorized {
		t.Fatalf("signCount=0 rollback MUST return 401, got %d", rrRollback.Code)
	}
	credAfter, err := st.GetWebAuthnCredentialByID("cred-alice-1")
	if err != nil || credAfter.SignCount != 5 {
		t.Fatalf("expected DB sign_count to remain 5 after blocked rollback, got %+v err=%v", credAfter, err)
	}

	// 6. Register & login with Ed25519 (alg=-8) passkey as well.
	edPub, edPriv, _ := ed25519.GenerateKey(rand.Reader)
	edSPKI, _ := x509.MarshalPKIXPublicKey(edPub)
	rrEdBegin := doJSONReq(h, http.MethodPost, "/api/auth/passkeys/register/begin", memberTok, nil, originHdr)
	_ = json.Unmarshal(rrEdBegin.Body.Bytes(), &beginResp)
	cdEdCreate, _ := json.Marshal(map[string]any{"type": "webauthn.create", "challenge": beginResp.Challenge, "origin": "https://hc.nexxrt.com"})
	rrEdReg := doJSONReq(h, http.MethodPost, "/api/auth/passkeys/register/finish", memberTok, map[string]any{
		"challenge":        beginResp.Challenge,
		"cred_id":          "cred-bob-ed",
		"name":             "Ed25519 Key",
		"pubkey_spki":      base64.RawURLEncoding.EncodeToString(edSPKI),
		"alg":              -8,
		"client_data_json": base64.RawURLEncoding.EncodeToString(cdEdCreate),
	}, originHdr)
	if rrEdReg.Code != http.StatusCreated {
		t.Fatalf("Ed25519 register failed: %d %s", rrEdReg.Code, rrEdReg.Body.String())
	}
	rrEdLoginBegin := doJSONReq(h, http.MethodPost, "/api/auth/passkeys/login/begin", "", map[string]any{"username": "bob"}, originHdr)
	_ = json.Unmarshal(rrEdLoginBegin.Body.Bytes(), &loginBegin)
	cdEdGet, _ := json.Marshal(map[string]any{"type": "webauthn.get", "challenge": loginBegin.Challenge, "origin": "https://hc.nexxrt.com"})
	adEd := make([]byte, 37)
	copy(adEd[:32], rpHash[:])
	adEd[32] = 0x05
	binary.BigEndian.PutUint32(adEd[33:37], 1)
	cHashEd := sha256.Sum256(cdEdGet)
	sigEd := ed25519.Sign(edPriv, append(append([]byte{}, adEd...), cHashEd[:]...))
	rrEdLoginFin := doJSONReq(h, http.MethodPost, "/api/auth/passkeys/login/finish", "", map[string]any{
		"challenge":          loginBegin.Challenge,
		"cred_id":            "cred-bob-ed",
		"authenticator_data": base64.RawURLEncoding.EncodeToString(adEd),
		"client_data_json":   base64.RawURLEncoding.EncodeToString(cdEdGet),
		"signature":          base64.RawURLEncoding.EncodeToString(sigEd),
	}, originHdr)
	if rrEdLoginFin.Code != http.StatusOK {
		t.Fatalf("Ed25519 passkey login failed: %d %s", rrEdLoginFin.Code, rrEdLoginFin.Body.String())
	}
}

func TestV16SecurityControlsPQCValidationCSPAndConcurrency(t *testing.T) {
	_, h, st, adminID, adminTok, _, memberTok := setupV16APIServer(t)

	// 1. Non-admin gets 403 on audit-logs and Prometheus metrics.
	if rr := doJSONReq(h, http.MethodGet, "/api/admin/audit-logs", memberTok, nil, nil); rr.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on audit-logs for member, got %d", rr.Code)
	}
	if rr := doJSONReq(h, http.MethodGet, "/api/admin/metrics/prometheus", memberTok, nil, nil); rr.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on prometheus for member, got %d", rr.Code)
	}
	rrProm := doJSONReq(h, http.MethodGet, "/api/admin/metrics/prometheus", adminTok, nil, nil)
	if rrProm.Code != http.StatusOK || !strings.Contains(rrProm.Body.String(), "hypercord_messages_stored") || !strings.Contains(rrProm.Body.String(), "hypercord_ssh_failed_total") {
		t.Fatalf("unexpected prometheus output: %d %s", rrProm.Code, rrProm.Body.String())
	}

	// 2. PQC ML-KEM-1024 structural pubkey check (reject 1568 bytes of 0xFF, accept real key).
	rrBadPQC := doJSONReq(h, http.MethodPut, "/api/users/me/pqc-key", adminTok, map[string]any{
		"pqc_kem_pubkey": base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{0xff}, 1568)),
	}, nil)
	if rrBadPQC.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for malformed 0xFF ML-KEM pubkey, got %d", rrBadPQC.Code)
	}
	_, validMLKEM, err := e2ee.GenerateMLKEM1024KeyPair()
	if err != nil {
		t.Fatal(err)
	}
	rrGoodPQC := doJSONReq(h, http.MethodPut, "/api/users/me/pqc-key", adminTok, map[string]any{
		"pqc_kem_pubkey": base64.RawURLEncoding.EncodeToString(validMLKEM),
	}, nil)
	if rrGoodPQC.Code != http.StatusOK {
		t.Fatalf("expected 200 for valid ML-KEM pubkey, got %d %s", rrGoodPQC.Code, rrGoodPQC.Body.String())
	}

	// 3. CSP headers on SPA routes allow Cloudflare Turnstile & YouTube & HTTPS media while denying framing/objects; absent on /api/.
	rrHome := httptest.NewRecorder()
	h.ServeHTTP(rrHome, httptest.NewRequest(http.MethodGet, "/captcha", nil))
	csp := rrHome.Header().Get("Content-Security-Policy")
	for _, must := range []string{"https://challenges.cloudflare.com", "https://www.youtube-nocookie.com", "object-src 'none'", "frame-ancestors 'none'"} {
		if !strings.Contains(csp, must) {
			t.Fatalf("CSP missing %q: %s", must, csp)
		}
	}
	if strings.Contains(csp, "http:") {
		t.Fatalf("CSP must not allow plaintext http: in connect-src: %s", csp)
	}
	if apiCSP := rrProm.Header().Get("Content-Security-Policy"); apiCSP != "" {
		t.Fatalf("unexpected CSP header on /api/ route: %s", apiCSP)
	}

	// 4. Concurrent /healthz calls must be race-free (serverVersion sync.Once).
	var wg sync.WaitGroup
	for i := 0; i < 24; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rr := httptest.NewRecorder()
			h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/healthz", nil))
			if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), `"version":"1.6.0"`) {
				t.Errorf("unexpected /healthz: %d %s", rr.Code, rr.Body.String())
			}
		}()
	}
	wg.Wait()

	// 5. Recovery codes rejected for unverified TOTP user.
	unverID := "u-unver"
	_ = st.CreateUserByAdmin(10, store.User{
		UserID: unverID, Username: "carol", DisplayName: "Carol", Role: "member",
		KdfSalt: "0123456789abcdef0123456789abcdef", AuthPubkey: make([]byte, 32), IdentityPubkey: make([]byte, 32),
		EncKeyBundle: "{}", BundleVersion: 2, CreatedAt: time.Now().Unix(), TotpVerified: false, TotpSecret: "JBSWY3DPEHPK3PXP",
	}, store.Device{DeviceID: "dev-carol", UserID: unverID, DeviceName: "Web", CreatedAt: 1, LastSeenAt: 1}, nil)
	carolTok, carolHash, _ := auth.NewToken()
	_ = st.CreateSession(carolHash, unverID, "dev-carol", time.Now().Add(time.Hour).Unix())
	if rr := doJSONReq(h, http.MethodPost, "/api/users/me/totp/recovery-codes", carolTok, nil, nil); rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 generating recovery codes before TOTP verified, got %d", rr.Code)
	}

	// 6. Audit logs pruning works cleanly.
	for i := 0; i < 5; i++ {
		_ = st.RecordAuditLog(store.AuditLogEntry{ActorUserID: adminID, ActorRole: "admin", Action: "test.prune", Outcome: "ok"})
	}
	if err := st.PruneAuditLogs(0, 3); err != nil {
		t.Fatalf("PruneAuditLogs: %v", err)
	}
	entries, err := st.ListAuditLogs(100)
	if err != nil || len(entries) > 3 {
		t.Fatalf("expected <= 3 audit logs after prune, got %d err=%v", len(entries), err)
	}
}

func TestV16KanbanV2AttachmentsPollVotesAndPushInstallationIsolation(t *testing.T) {
	_, h, st, adminID, adminTok, memberID, memberTok := setupV16APIServer(t)

	// 1. Kanban v2: invalid attachment blob_id rejected (400), valid E2EE attachment round-trips cleanly.
	rrBadAtt := doJSONReq(h, http.MethodPost, "/api/kanban", adminTok, map[string]any{
		"title": "Bad Att",
		"attachments": []map[string]any{
			{"blob_id": "not-a-uuid", "file_name": "a.txt", "file_size": 10},
		},
	}, nil)
	if rrBadAtt.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for non-UUID blob_id, got %d", rrBadAtt.Code)
	}

	blobID := uuid.NewString()
	due := time.Now().Add(24 * time.Hour).Unix()
	rrCreate := doJSONReq(h, http.MethodPost, "/api/kanban", adminTok, map[string]any{
		"title":     "Kanban V2 Full",
		"due_at":    due,
		"tags":      []string{"backend", "backend", "pqc"},
		"checklist": []map[string]any{{"text": "Write tests", "done": false}, {"text": "   ", "done": true}},
		"attachments": []map[string]any{
			{
				"blob_id":                 blobID,
				"file_name":               "spec.pdf",
				"file_size":               4096,
				"sealed_file_key":         "sealed-v2-key-cipher",
				"key_epoch":               2,
				"file_id":                 "f-1",
				"file_chunk_size":         262144,
				"file_chunk_count":        1,
				"file_encryption_version": 2,
			},
		},
	}, nil)
	if rrCreate.Code != http.StatusCreated {
		t.Fatalf("kanban create failed: %d %s", rrCreate.Code, rrCreate.Body.String())
	}
	var created struct {
		TaskID      string                      `json:"task_id"`
		DueAt       *int64                      `json:"due_at"`
		Tags        []string                    `json:"tags"`
		Checklist   []store.KanbanChecklistItem `json:"checklist"`
		Attachments []store.KanbanAttachmentRef `json:"attachments"`
	}
	_ = json.Unmarshal(rrCreate.Body.Bytes(), &created)
	if len(created.Tags) != 2 || len(created.Checklist) != 1 || len(created.Attachments) != 1 || created.Attachments[0].FileName != "spec.pdf" || created.Attachments[0].SealedFileKey != "sealed-v2-key-cipher" {
		t.Fatalf("unexpected enriched task: %+v", created)
	}

	// PATCH rejects invalid column_id and priority (400) instead of silently coercing!
	if rr := doJSONReq(h, http.MethodPatch, "/api/kanban/"+created.TaskID, adminTok, map[string]any{"column_id": "bogus"}, nil); rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid column_id, got %d", rr.Code)
	}
	if rr := doJSONReq(h, http.MethodPatch, "/api/kanban/"+created.TaskID, adminTok, map[string]any{"priority": "extreme"}, nil); rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid priority, got %d", rr.Code)
	}
	// Clear due_at via clear_due_at=true.
	rrPatch := doJSONReq(h, http.MethodPatch, "/api/kanban/"+created.TaskID, adminTok, map[string]any{"clear_due_at": true}, nil)
	if rrPatch.Code != http.StatusOK || strings.Contains(rrPatch.Body.String(), `"due_at":`) {
		t.Fatalf("expected due_at cleared, got %d %s", rrPatch.Code, rrPatch.Body.String())
	}

	// 2. Poll votes: private channel oracle masked as 404, deleted message rejected as 404.
	if err := st.CreateChannel(store.Channel{
		ChannelID: "priv-poll", Name: "Secret Poll", CreatedBy: adminID, CreatedAt: time.Now().Unix(),
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.UpdateChannel("priv-poll", "Secret Poll", []string{adminID}); err != nil {
		t.Fatal(err)
	}
	privMsgID := uuid.NewString()
	_, _, _ = st.InsertMessageForUser(store.Message{
		MessageID: privMsgID, ChannelID: "priv-poll", SenderUserID: adminID, SenderDeviceID: "dev-alice",
		KeyEpoch: 1, Ciphertext: "ct", Nonce: "n", CreatedAt: time.Now().Unix(),
	}, "admin")
	// Bob (not in priv-poll) gets 404 (not 403!) on both GET and POST poll-votes.
	if rr := doJSONReq(h, http.MethodGet, "/api/messages/"+privMsgID+"/poll-votes", memberTok, nil, nil); rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404 masking private channel on GET poll-votes, got %d", rr.Code)
	}
	if rr := doJSONReq(h, http.MethodPost, "/api/messages/"+privMsgID+"/poll-votes", memberTok, map[string]any{"option_idx": 0}, nil); rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404 masking private channel on POST poll-votes, got %d", rr.Code)
	}
	// Admin votes, then soft-deletes message -> further votes return 404!
	if rr := doJSONReq(h, http.MethodPost, "/api/messages/"+privMsgID+"/poll-votes", adminTok, map[string]any{"option_idx": 1, "multi": false}, nil); rr.Code != http.StatusOK {
		t.Fatalf("expected admin vote 200, got %d %s", rr.Code, rr.Body.String())
	}
	_ = st.DeleteMessageForUser(privMsgID, adminID, "admin")
	if rr := doJSONReq(h, http.MethodPost, "/api/messages/"+privMsgID+"/poll-votes", adminTok, map[string]any{"option_idx": 2}, nil); rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404 voting on deleted message, got %d", rr.Code)
	}

	// 3. Push Installation ID: cross-user isolation + platform validation!
	if rr := doJSONReq(h, http.MethodPost, "/api/push/register", adminTok, map[string]any{
		"fcm_token": "tok-alice-1", "platform": "invalid-os", "installation_id": "inst-shared",
	}, nil); rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unsupported push platform, got %d", rr.Code)
	}
	if rr := doJSONReq(h, http.MethodPost, "/api/push/register", adminTok, map[string]any{
		"fcm_token": "tok-alice-1", "platform": "android", "installation_id": "inst-alice",
	}, nil); rr.Code != http.StatusOK {
		t.Fatalf("alice push register failed: %d", rr.Code)
	}
	// Bob maliciously registers with Alice's installation_id -> Alice's token MUST survive!
	if rr := doJSONReq(h, http.MethodPost, "/api/push/register", memberTok, map[string]any{
		"fcm_token": "tok-bob-evil", "platform": "android", "installation_id": "inst-alice",
	}, nil); rr.Code != http.StatusOK {
		t.Fatalf("bob push register failed: %d", rr.Code)
	}
	toks, err := st.ListPushTokens()
	if err != nil {
		t.Fatal(err)
	}
	foundAlice, foundBob := false, false
	for _, pt := range toks {
		if pt.UserID == adminID && pt.FCMToken == "tok-alice-1" {
			foundAlice = true
		}
		if pt.UserID == memberID && pt.FCMToken == "tok-bob-evil" {
			foundBob = true
		}
	}
	if !foundAlice || !foundBob {
		t.Fatalf("cross-user installation_id hijack! alice=%v bob=%v toks=%+v", foundAlice, foundBob, toks)
	}
}

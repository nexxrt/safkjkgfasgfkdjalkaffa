package api

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"hypercord/server/internal/auth"
	"hypercord/server/internal/config"
	"hypercord/server/internal/mcp"
	"hypercord/server/internal/store"
	"hypercord/server/internal/totp"
	"hypercord/server/internal/ws"
)

type Server struct {
	cfg                  config.Config
	store                *store.Store
	auth                 *auth.Manager
	hub                  *ws.Hub
	mcp                  *mcp.Server
	log                  *slog.Logger
	externalFetchSem     chan struct{}
	captchaHTTPClient    *http.Client
	captchaVerifyURL     string
	sharedMediaUploadSem chan struct{}
}

func NewServer(cfg config.Config, st *store.Store, am *auth.Manager, hub *ws.Hub, log *slog.Logger) *Server {
	s := &Server{
		cfg: cfg, store: st, auth: am, hub: hub, log: log,
		externalFetchSem:     make(chan struct{}, 16),
		captchaHTTPClient:    turnstileHTTPClient(),
		captchaVerifyURL:     turnstileSiteverifyURL,
		sharedMediaUploadSem: make(chan struct{}, maxConcurrentSharedMediaUploads),
	}
	s.mcp = mcp.NewServer(cfg, st, am, hub, log, s.originAllowed)
	return s
}

func (s *Server) acquireExternalFetch() bool {
	select {
	case s.externalFetchSem <- struct{}{}:
		return true
	default:
		return false
	}
}

func (s *Server) releaseExternalFetch() {
	<-s.externalFetchSem
}

func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.handleHealthz)
	mux.HandleFunc("POST /api/setup", s.handleSetup)
	mux.HandleFunc("POST /api/register", s.handleRegister)
	mux.HandleFunc("GET /api/auth/prelogin", s.handlePrelogin)
	mux.HandleFunc("POST /api/auth/challenge", s.handleChallenge)
	mux.HandleFunc("POST /api/auth/login", s.handleLogin)
	mux.HandleFunc("POST /api/auth/verify-totp", s.handleVerifyTotp)
	mux.HandleFunc("POST /api/auth/login-totp", s.handleLoginTotp)
	mux.HandleFunc("POST /api/auth/captcha/challenge", s.handleCaptchaChallenge)
	mux.HandleFunc("POST /api/auth/captcha/complete", s.handleCaptchaComplete)
	mux.HandleFunc("POST /api/auth/captcha/status", s.handleCaptchaStatus)
	mux.HandleFunc("POST /api/auth/logout", s.requireAuth(s.handleLogout))

	mux.HandleFunc("POST /api/invites", s.requireAuth(s.handleCreateInvite))
	mux.HandleFunc("GET /api/room/members", s.requireAuth(s.handleListMembers))
	mux.HandleFunc("GET /api/room/keys", s.requireAuth(s.handleGetRoomKeys))
	mux.HandleFunc("POST /api/room/keys", s.requireAuth(s.handleSaveRoomKeys))
	mux.HandleFunc("PUT /api/users/me/bundle", s.requireAuth(s.handleUpdateBundle))
	mux.HandleFunc("PUT /api/users/me/status", s.requireAuth(s.handleUpdateStatus))
	mux.HandleFunc("PUT /api/users/me/profile", s.requireAuth(s.handleUpdateProfile))
	mux.HandleFunc("DELETE /api/users/{id}", s.requireAuth(s.handleDeleteUser))

	mux.HandleFunc("GET /api/messages", s.requireAuth(s.handleListMessages))
	mux.HandleFunc("GET /api/link-preview", s.requireAuth(s.handleLinkPreview))
	mux.HandleFunc("GET /api/giphy", s.requireAuth(s.handleGiphy))

	mux.HandleFunc("GET /api/devices", s.requireAuth(s.handleListDevices))
	mux.HandleFunc("DELETE /api/devices/{id}", s.requireAuth(s.handleDeleteDevice))

	mux.HandleFunc("GET /api/channels", s.requireAuth(s.handleListChannels))
	mux.HandleFunc("POST /api/channels", s.requireAuth(s.handleCreateChannel))
	mux.HandleFunc("PATCH /api/channels/{id}", s.requireAuth(s.handleUpdateChannel))
	mux.HandleFunc("DELETE /api/channels/{id}", s.requireAuth(s.handleDeleteChannel))
	mux.HandleFunc("POST /api/admin/users/{id}/reset-totp", s.requireAuth(s.handleAdminResetTotp))
	mux.HandleFunc("POST /api/users/me/totp/setup", s.requireAuth(s.handleSetupMyTotp))
	mux.HandleFunc("POST /api/users/me/totp/confirm", s.requireAuth(s.handleConfirmMyTotp))

	mux.HandleFunc("GET /api/files", s.requireAuth(s.handleListFiles))
	mux.HandleFunc("DELETE /api/files", s.requireAuth(s.handleDeleteAllFiles))
	mux.HandleFunc("POST /api/files", s.requireAuth(s.handleCreateUpload))
	mux.HandleFunc("PUT /api/files/{upload_id}/chunks/{n}", s.requireAuth(s.handleUploadChunk))
	mux.HandleFunc("POST /api/files/{upload_id}/complete", s.requireAuth(s.handleCompleteUpload))
	mux.HandleFunc("GET /api/files/{blob_id}", s.requireAuth(s.handleDownloadFile))
	mux.HandleFunc("DELETE /api/files/{blob_id}", s.requireAuth(s.handleDeleteFile))
	mux.HandleFunc("GET /api/files/quota", s.requireAuth(s.handleQuota))

	mux.HandleFunc("GET /api/turn", s.requireAuth(s.handleTurn))
	mux.HandleFunc("GET /api/metrics", s.requireAuth(s.handleMetrics))
	mux.HandleFunc("GET /api/status", s.requireAuth(s.handleStatus))
	mux.HandleFunc("POST /api/ws-ticket", s.requireAuth(s.handleCreateWebSocketTicket))
	mux.HandleFunc("GET /api/soundpad", s.requireAuth(s.handleListSoundpad))
	mux.HandleFunc("POST /api/soundpad", s.requireAuth(s.handleUploadSoundpad))
	mux.HandleFunc("GET /api/soundpad/{id}", s.requireAuth(s.handleDownloadSoundpad))
	mux.HandleFunc("DELETE /api/soundpad/{id}", s.requireAuth(s.handleDeleteSoundpad))
	mux.HandleFunc("GET /api/whiteboard", s.requireAuth(s.handleGetWhiteboard))
	mux.HandleFunc("GET /api/kanban", s.requireAuth(s.handleListKanban))
	mux.HandleFunc("GET /api/kanban/{id}", s.requireAuth(s.handleGetKanban))
	mux.HandleFunc("POST /api/kanban", s.requireAuth(s.handleCreateKanban))
	mux.HandleFunc("PATCH /api/kanban/{id}", s.requireAuth(s.handleUpdateKanban))
	mux.HandleFunc("DELETE /api/kanban/{id}", s.requireAuth(s.handleDeleteKanban))
	mux.HandleFunc("GET /api/admin/mcp-keys", s.requireAuth(s.handleListMCPKeys))
	mux.HandleFunc("POST /api/admin/mcp-keys", s.requireAuth(s.handleCreateMCPKey))
	mux.HandleFunc("DELETE /api/admin/mcp-keys/{id}", s.requireAuth(s.handleRevokeMCPKey))
	mux.HandleFunc("GET /api/bots", s.requireAuth(s.handleListBots))
	mux.HandleFunc("POST /api/bots", s.requireAuth(s.handleCreateBot))
	mux.HandleFunc("GET /api/bots/{id}", s.requireAuth(s.handleGetBot))
	mux.HandleFunc("PATCH /api/bots/{id}", s.requireAuth(s.handleUpdateBot))
	mux.HandleFunc("POST /api/bots/{id}/rotate-key", s.requireAuth(s.handleRotateBotKey))
	mux.HandleFunc("DELETE /api/bots/{id}", s.requireAuth(s.handleDeleteBot))
	mux.HandleFunc("POST /mcp", s.mcp.ServeHTTP)
	mux.HandleFunc("GET /mcp", s.mcp.ServeHTTP)
	mux.HandleFunc("DELETE /mcp", s.mcp.ServeHTTP)
	mux.HandleFunc("GET /api/media/state", s.requireAuth(s.handleGetMediaState))
	mux.HandleFunc("POST /api/media/upload", s.requireAuth(s.handleUploadSharedMedia))
	mux.HandleFunc("GET /api/media/{id}", s.requireAuth(s.handleDownloadSharedMedia))
	mux.HandleFunc("POST /api/push/register", s.requireAuth(s.handleRegisterPushToken))
	mux.HandleFunc("DELETE /api/push/register", s.requireAuth(s.handleDeletePushToken))
	mux.HandleFunc("GET /ws", s.handleWS)

	webDir := s.cfg.WebDir
	if webDir == "" {
		for _, cand := range []string{"./web/out", "../web/out", "./web", "../client/build/web", "./client/build/web"} {
			if st, err := os.Stat(cand); err == nil && st.IsDir() {
				webDir = cand
				break
			}
		}
	}
	if webDir != "" {
		mux.HandleFunc("GET /captcha", func(w http.ResponseWriter, r *http.Request) {
			s.handleCaptchaPage(w, r, webDir)
		})
		fs := http.FileServer(http.Dir(webDir))
		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/ws" || r.URL.Path == "/mcp" {
				http.NotFound(w, r)
				return
			}
			clean := filepath.Clean(r.URL.Path)
			full := filepath.Join(webDir, clean)
			if st, err := os.Stat(full); err == nil && !st.IsDir() {
				fs.ServeHTTP(w, r)
				return
			}
			http.ServeFile(w, r, filepath.Join(webDir, "index.html"))
		})
	}

	return s.cors(mux)
}

func (s *Server) cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/mcp" {
			// API responses may contain session credentials, encrypted key bundles,
			// push metadata, or private account information.
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Pragma", "no-cache")
		}
		origin := strings.TrimSpace(r.Header.Get("Origin"))
		if origin != "" {
			if !s.originAllowed(r, origin) {
				writeErr(w, http.StatusForbidden, "origin not allowed")
				return
			}
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Add("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-MCP-API-Key")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
			w.Header().Set("Access-Control-Max-Age", "600")
		}
		if r.Method == http.MethodOptions {
			if origin == "" {
				writeErr(w, http.StatusForbidden, "origin required")
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) originAllowed(r *http.Request, origin string) bool {
	u, err := url.Parse(origin)
	if err != nil || u.User != nil || u.Host == "" || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	if !strings.EqualFold(u.Scheme, "http") && !strings.EqualFold(u.Scheme, "https") {
		return false
	}
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0]), "https") {
		scheme = "https"
	}
	if strings.EqualFold(u.Scheme, scheme) && strings.EqualFold(u.Host, r.Host) {
		return true
	}
	for _, allowed := range s.cfg.AllowedOrigins {
		if strings.EqualFold(strings.TrimRight(allowed, "/"), origin) {
			return true
		}
	}
	return false
}

type ctxKey string

const (
	ctxUserID   ctxKey = "user_id"
	ctxDeviceID ctxKey = "device_id"
	ctxRole     ctxKey = "role"
)

func (s *Server) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID, deviceID, role, ok := s.authenticateRequest(r)
		if !ok {
			writeErr(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		ctx := context.WithValue(r.Context(), ctxUserID, userID)
		ctx = context.WithValue(ctx, ctxDeviceID, deviceID)
		ctx = context.WithValue(ctx, ctxRole, role)
		next(w, r.WithContext(ctx))
	}
}

func (s *Server) authenticateRequest(r *http.Request) (string, string, string, bool) {
	h := r.Header.Get("Authorization")
	if !strings.HasPrefix(h, "Bearer ") {
		return "", "", "", false
	}
	return s.authenticateToken(strings.TrimSpace(strings.TrimPrefix(h, "Bearer ")))
}

func (s *Server) authenticateWebSocketRequest(r *http.Request) (string, string, string, bool) {
	// Long-lived session tokens are never accepted in WebSocket URLs. A short-
	// lived, single-use ticket is issued over authenticated HTTPS instead.
	ticket, ok := s.auth.ConsumeWebSocketTicket(strings.TrimSpace(r.URL.Query().Get("ticket")))
	if !ok {
		return "", "", "", false
	}
	userID, deviceID, err := s.store.ValidateSession(ticket.SessionTokenHash, time.Now().Unix())
	if err != nil || userID != ticket.UserID || deviceID != ticket.DeviceID {
		return "", "", "", false
	}
	user, err := s.store.GetUserByID(userID)
	if err != nil || user.Disabled {
		return "", "", "", false
	}
	return userID, deviceID, user.Role, true
}

func (s *Server) authenticateToken(token string) (string, string, string, bool) {
	if token == "" {
		return "", "", "", false
	}
	userID, deviceID, err := s.store.ValidateSession(auth.HashString(token), time.Now().Unix())
	if err != nil {
		return "", "", "", false
	}
	u, err := s.store.GetUserByID(userID)
	if err != nil || u.Disabled {
		return "", "", "", false
	}
	return userID, deviceID, u.Role, true
}

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	n, err := s.store.TotalUserCount()
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"initialized": n > 0,
		"max_users":   s.cfg.MaxUsers,
	})
}

func verifyAndConsumeTOTP(st *store.Store, userID, secret, code string, now time.Time) bool {
	currentStep := now.Unix() / 30
	matchedStep := int64(-1)
	for step := currentStep - 1; step <= currentStep+1; step++ {
		expected, err := totp.CodeAt(secret, time.Unix(step*30, 0))
		if err == nil && auth.ConstantTimeEqual(expected, code) && step > matchedStep {
			matchedStep = step
		}
	}
	if matchedStep < 0 {
		return false
	}
	return st.ConsumeTOTPStep(userID, matchedStep) == nil
}

type registerReq struct {
	SetupToken       string `json:"setup_token"`
	InviteCode       string `json:"invite_code"`
	Username         string `json:"username"`
	DeviceID         string `json:"device_id"`
	DeviceName       string `json:"device_name"`
	KdfSalt          string `json:"kdf_salt"`
	AuthPubkey       string `json:"auth_pubkey"`
	IdentityPubkey   string `json:"identity_pubkey"`
	EncKeyBundle     string `json:"enc_key_bundle"`
	BundleVersion    int    `json:"bundle_version"`
	SyncKey          string `json:"sync_key"`
	EncryptedRoomKey string `json:"encrypted_room_key"`
	CaptchaGrant     string `json:"captcha_grant"`
}

func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	ip := auth.ClientIP(r)
	if !s.auth.CheckRateLimit(ip) {
		writeAuthFailureRateLimit(w)
		return
	}
	var req registerReq
	if err := decodeJSONBody(w, r, &req, 1<<20); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	if !s.allowAuthAttempt(w, ip, "setup") || !s.requireCaptcha(w, r, ip, req.Username, req.DeviceID, "setup", req.CaptchaGrant) {
		return
	}
	if s.cfg.SetupToken == "" || !auth.ConstantTimeEqual(req.SetupToken, s.cfg.SetupToken) {
		s.auth.RecordFailure(ip, req.Username)
		writeErr(w, http.StatusForbidden, "invalid setup token")
		return
	}

	u, d, rk, totpSecret, err := s.prepareNewUser(uuid.NewString(), req, "admin", true)
	if err != nil {
		if errors.Is(err, errInvalidRegistrationFields) {
			s.auth.RecordFailure(ip, req.Username)
			writeErr(w, http.StatusBadRequest, "invalid registration fields")
		} else {
			s.log.Error("prepare initial admin failed", "err", err)
			writeErr(w, http.StatusInternalServerError, "registration preparation failed")
		}
		return
	}
	if err := s.store.CreateFirstAdminAndDevice(u, d, rk); err != nil {
		if errors.Is(err, store.ErrAlreadyInitialized) {
			writeErr(w, http.StatusConflict, "server already initialized")
		} else {
			s.log.Warn("create initial admin failed", "err", err)
			writeErr(w, http.StatusConflict, "server already initialized or registration conflict")
		}
		return
	}
	s.auth.ClearAccountFailures(req.Username)
	writeCreatedUser(w, u, d, totpSecret)
}

func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	ip := auth.ClientIP(r)
	if !s.auth.CheckRateLimit(ip) {
		writeAuthFailureRateLimit(w)
		return
	}
	var req registerReq
	if err := decodeJSONBody(w, r, &req, 1<<20); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	if !s.allowAuthAttempt(w, ip, "register") || !s.requireCaptcha(w, r, ip, req.Username, req.DeviceID, "register", req.CaptchaGrant) {
		return
	}
	code := strings.ToUpper(strings.TrimSpace(req.InviteCode))
	if code == "" {
		s.auth.RecordFailure(ip, req.Username)
		writeErr(w, http.StatusBadRequest, "invite_code required")
		return
	}

	newUserID := uuid.NewString()
	u, d, rk, totpSecret, err := s.prepareNewUser(newUserID, req, "", false)
	if err != nil {
		if errors.Is(err, errInvalidRegistrationFields) {
			s.auth.RecordFailure(ip, req.Username)
			writeErr(w, http.StatusBadRequest, "invalid registration fields")
		} else {
			s.log.Error("prepare registration failed", "err", err)
			writeErr(w, http.StatusInternalServerError, "registration preparation failed")
		}
		return
	}

	role, err := s.store.RegisterUserWithInviteAndDevice(auth.HashString(code), newUserID, time.Now().Unix(), s.cfg.MaxUsers, u, d, rk)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrNotFound):
			s.auth.RecordFailure(ip, req.Username)
			writeErr(w, http.StatusForbidden, "invalid or expired invite")
		case errors.Is(err, store.ErrUserLimitReached):
			writeErr(w, http.StatusForbidden, "user limit reached")
		default:
			s.log.Warn("register user transaction failed", "username", u.Username, "err", err)
			writeErr(w, http.StatusConflict, "username already exists or registration conflict")
		}
		return
	}
	u.Role = role
	s.auth.ClearAccountFailures(u.Username)
	writeCreatedUser(w, u, d, totpSecret)
}

var errInvalidRegistrationFields = errors.New("invalid registration fields")

func (s *Server) prepareNewUser(userID string, req registerReq, role string, withInitialRoomKey bool) (store.User, store.Device, *store.RoomKey, string, error) {
	req.Username = strings.TrimSpace(req.Username)
	if len(req.Username) < 2 || len(req.Username) > 32 || req.EncKeyBundle == "" {
		return store.User{}, store.Device{}, nil, "", errInvalidRegistrationFields
	}
	bundleVersion := req.BundleVersion
	if bundleVersion == 0 {
		bundleVersion = 1
	}
	if bundleVersion == 2 {
		if req.SyncKey != "" {
			return store.User{}, store.Device{}, nil, "", errInvalidRegistrationFields
		}
		salt, err := decodeB64(req.KdfSalt)
		if err != nil || len(salt) != 16 {
			return store.User{}, store.Device{}, nil, "", errInvalidRegistrationFields
		}
	} else if bundleVersion == 1 {
		if req.SyncKey == "" {
			return store.User{}, store.Device{}, nil, "", errInvalidRegistrationFields
		}
	} else {
		return store.User{}, store.Device{}, nil, "", errInvalidRegistrationFields
	}
	authPub, err := decodeB64(req.AuthPubkey)
	if err != nil || len(authPub) != 32 {
		return store.User{}, store.Device{}, nil, "", errInvalidRegistrationFields
	}
	idPub, err := decodeB64(req.IdentityPubkey)
	if err != nil || len(idPub) != 32 {
		return store.User{}, store.Device{}, nil, "", errInvalidRegistrationFields
	}
	if req.DeviceID == "" {
		req.DeviceID = uuid.NewString()
	} else if _, err := s.store.GetDevice(req.DeviceID); err == nil {
		// Avoid device_id collision when multiple users test from the same PC.
		req.DeviceID = uuid.NewString()
	} else if !errors.Is(err, store.ErrNotFound) {
		return store.User{}, store.Device{}, nil, "", err
	}
	if req.DeviceName == "" {
		req.DeviceName = "Windows PC"
	}

	totpSecret, err := totp.GenerateSecret()
	if err != nil {
		return store.User{}, store.Device{}, nil, "", err
	}
	now := time.Now().Unix()
	u := store.User{
		UserID:         userID,
		Username:       req.Username,
		Role:           role,
		KdfSalt:        req.KdfSalt,
		AuthPubkey:     authPub,
		IdentityPubkey: idPub,
		EncKeyBundle:   req.EncKeyBundle,
		BundleVersion:  bundleVersion,
		SyncKey:        req.SyncKey,
		TotpSecret:     totpSecret,
		TotpVerified:   false,
		StatusColor:    "#5865F2",
		CreatedAt:      now,
	}
	d := store.Device{
		DeviceID:     req.DeviceID,
		UserID:       userID,
		DeviceName:   req.DeviceName,
		PushPlatform: "none",
		CreatedAt:    now,
		LastSeenAt:   now,
	}
	var rk *store.RoomKey
	if withInitialRoomKey && req.EncryptedRoomKey != "" {
		rk = &store.RoomKey{
			Epoch:            1,
			UserID:           userID,
			EncryptedRoomKey: req.EncryptedRoomKey,
			GrantedBy:        userID,
			CreatedAt:        now,
		}
	}
	return u, d, rk, totpSecret, nil
}

func writeCreatedUser(w http.ResponseWriter, u store.User, d store.Device, totpSecret string) {
	writeJSON(w, http.StatusCreated, map[string]any{
		"user_id":        u.UserID,
		"username":       u.Username,
		"role":           u.Role,
		"device_id":      d.DeviceID,
		"bundle_version": u.BundleVersion,
		"totp_secret":    totpSecret,
		"otpauth_uri":    totp.OtpauthURI("HyperCord", u.Username, totpSecret),
	})
}

func (s *Server) handleVerifyTotp(w http.ResponseWriter, r *http.Request) {
	ip := auth.ClientIP(r)
	if !s.auth.CheckRateLimit(ip) {
		writeAuthFailureRateLimit(w)
		return
	}
	var req struct {
		Username     string `json:"username"`
		DeviceID     string `json:"device_id"`
		DeviceName   string `json:"device_name"`
		Code         string `json:"code"`
		CaptchaGrant string `json:"captcha_grant"`
	}
	if err := decodeJSONBody(w, r, &req, 64*1024); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	if !s.allowAuthAttempt(w, ip, "verify_totp") || !s.requireCaptcha(w, r, ip, req.Username, req.DeviceID, "verify_totp", req.CaptchaGrant) {
		return
	}
	u, err := s.store.GetUserByUsername(strings.TrimSpace(req.Username))
	if err != nil || u.Disabled || u.IsBot {
		s.auth.RecordFailure(ip, req.Username)
		writeErr(w, http.StatusUnauthorized, "user not found")
		return
	}
	if req.DeviceID == "" {
		req.DeviceID = uuid.NewString()
	}
	if req.DeviceName == "" {
		req.DeviceName = "Web Browser"
	}
	if device, deviceErr := s.store.GetDevice(req.DeviceID); deviceErr == nil {
		if device.UserID != u.UserID || device.Revoked {
			writeErr(w, http.StatusForbidden, "device is not available for this account")
			return
		}
	} else if !errors.Is(deviceErr, store.ErrNotFound) {
		writeErr(w, http.StatusInternalServerError, "device lookup failed")
		return
	}
	usedTemp := false
	if !verifyAndConsumeTOTP(s.store, u.UserID, u.TotpSecret, req.Code, time.Now()) {
		usedTemp = s.store.ConsumeTempTotpCode(u.UserID, strings.TrimSpace(req.Code))
		if !usedTemp {
			s.auth.RecordFailure(ip, req.Username)
			writeErr(w, http.StatusUnauthorized, "invalid or already used totp code")
			return
		}
	}
	wasVerified := u.TotpVerified
	if !wasVerified {
		if err := s.store.MarkTotpVerified(u.UserID); err != nil {
			writeErr(w, http.StatusInternalServerError, "db error")
			return
		}
	}
	now := time.Now().Unix()
	if err := s.store.UpsertDevice(store.Device{
		DeviceID:     req.DeviceID,
		UserID:       u.UserID,
		DeviceName:   req.DeviceName,
		PushPlatform: "none",
		CreatedAt:    now,
		LastSeenAt:   now,
	}); err != nil {
		if errors.Is(err, store.ErrConflict) {
			writeErr(w, http.StatusForbidden, "device is not available for this account")
		} else {
			writeErr(w, http.StatusInternalServerError, "device upsert failed")
		}
		return
	}

	rawTok, tokHash, err := auth.NewToken()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "token error")
		return
	}
	exp := time.Now().Add(auth.SessionTTL).Unix()
	if err := s.store.CreateSession(tokHash, u.UserID, req.DeviceID, exp); err != nil {
		writeErr(w, http.StatusInternalServerError, "session error")
		return
	}

	s.auth.ClearAccountFailures(u.Username)
	if !wasVerified && u.Role != "admin" {
		s.hub.BroadcastEvent("room.member_joined", map[string]any{
			"user_id":         u.UserID,
			"username":        u.Username,
			"identity_pubkey": base64.RawURLEncoding.EncodeToString(u.IdentityPubkey),
		}, "")
	}

	response := map[string]any{
		"user_id":             u.UserID,
		"username":            u.Username,
		"role":                u.Role,
		"device_id":           req.DeviceID,
		"session_token":       rawTok,
		"expires_at":          exp,
		"enc_key_bundle":      u.EncKeyBundle,
		"kdf_salt":            u.KdfSalt,
		"bundle_version":      u.BundleVersion,
		"totp_reset_required": usedTemp || s.store.GetUserTotpResetRequired(u.UserID),
	}
	if u.BundleVersion < 2 {
		response["sync_key"] = u.SyncKey
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) handleLoginTotp(w http.ResponseWriter, r *http.Request) {
	ip := auth.ClientIP(r)
	if !s.auth.CheckRateLimit(ip) {
		writeAuthFailureRateLimit(w)
		return
	}
	var req struct {
		Username     string `json:"username"`
		DeviceID     string `json:"device_id"`
		DeviceName   string `json:"device_name"`
		Code         string `json:"code"`
		CaptchaGrant string `json:"captcha_grant"`
	}
	if err := decodeJSONBody(w, r, &req, 64*1024); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	if !s.allowAuthAttempt(w, ip, "login") || !s.requireCaptcha(w, r, ip, req.Username, req.DeviceID, "login", req.CaptchaGrant) {
		return
	}
	u, err := s.store.GetUserByUsername(strings.TrimSpace(req.Username))
	if err != nil || u.Disabled || u.IsBot || !u.TotpVerified {
		s.auth.RecordFailure(ip, req.Username)
		writeErr(w, http.StatusUnauthorized, "invalid credentials or totp not verified")
		return
	}
	if req.DeviceID == "" {
		req.DeviceID = uuid.NewString()
	}
	if req.DeviceName == "" {
		req.DeviceName = "Web Browser"
	}
	if dev, devErr := s.store.GetDevice(req.DeviceID); devErr == nil {
		if dev.UserID != u.UserID || dev.Revoked {
			writeErr(w, http.StatusForbidden, "device is not available for this account")
			return
		}
	} else if !errors.Is(devErr, store.ErrNotFound) {
		writeErr(w, http.StatusInternalServerError, "device lookup failed")
		return
	}
	usedTemp := false
	if !verifyAndConsumeTOTP(s.store, u.UserID, u.TotpSecret, req.Code, time.Now()) {
		usedTemp = s.store.ConsumeTempTotpCode(u.UserID, strings.TrimSpace(req.Code))
		if !usedTemp {
			s.auth.RecordFailure(ip, req.Username)
			writeErr(w, http.StatusUnauthorized, "invalid or already used totp code")
			return
		}
	}
	now := time.Now().Unix()
	if err := s.store.UpsertDevice(store.Device{
		DeviceID:     req.DeviceID,
		UserID:       u.UserID,
		DeviceName:   req.DeviceName,
		PushPlatform: "none",
		CreatedAt:    now,
		LastSeenAt:   now,
	}); err != nil {
		if errors.Is(err, store.ErrConflict) {
			writeErr(w, http.StatusForbidden, "device is not available for this account")
		} else {
			writeErr(w, http.StatusInternalServerError, "device upsert failed")
		}
		return
	}

	rawTok, tokHash, err := auth.NewToken()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "token error")
		return
	}
	exp := time.Now().Add(auth.SessionTTL).Unix()
	if err := s.store.CreateSession(tokHash, u.UserID, req.DeviceID, exp); err != nil {
		writeErr(w, http.StatusInternalServerError, "session error")
		return
	}

	s.auth.ClearAccountFailures(u.Username)
	response := map[string]any{
		"user_id":             u.UserID,
		"username":            u.Username,
		"role":                u.Role,
		"device_id":           req.DeviceID,
		"session_token":       rawTok,
		"expires_at":          exp,
		"enc_key_bundle":      u.EncKeyBundle,
		"kdf_salt":            u.KdfSalt,
		"bundle_version":      u.BundleVersion,
		"totp_reset_required": usedTemp || s.store.GetUserTotpResetRequired(u.UserID),
	}
	if u.BundleVersion < 2 {
		response["sync_key"] = u.SyncKey
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) handlePrelogin(w http.ResponseWriter, r *http.Request) {
	ip := auth.ClientIP(r)
	if !s.auth.CheckRateLimit(ip) {
		writeAuthFailureRateLimit(w)
		return
	}
	username := strings.TrimSpace(r.URL.Query().Get("username"))
	if !s.allowAuthAttempt(w, ip, "prelogin") {
		return
	}
	u, err := s.store.GetUserByUsername(username)
	if err != nil || u.Disabled || u.IsBot {
		s.auth.RecordFailure(ip, username)
		writeErr(w, http.StatusNotFound, "user not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"user_id":        u.UserID,
		"kdf_salt":       u.KdfSalt,
		"enc_key_bundle": u.EncKeyBundle,
		"bundle_version": u.BundleVersion,
	})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(ctxUserID).(string)
	deviceID, _ := r.Context().Value(ctxDeviceID).(string)
	if userID == "" || deviceID == "" {
		writeErr(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	count, err := s.store.DeleteSessionsForDevice(userID, deviceID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "session revocation failed")
		return
	}
	if count == 0 {
		writeErr(w, http.StatusUnauthorized, "session already revoked")
		return
	}
	s.auth.RevokeWebSocketTicketsForDevice(userID, deviceID)
	s.hub.DisconnectDevice(deviceID)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleChallenge(w http.ResponseWriter, r *http.Request) {
	ip := auth.ClientIP(r)
	if !s.auth.CheckRateLimit(ip) {
		writeAuthFailureRateLimit(w)
		return
	}
	if !s.allowAuthAttempt(w, ip, "login_challenge") {
		return
	}
	if !s.auth.AllowChallenge(ip) {
		writeAuthFailureRateLimit(w)
		return
	}
	var req struct {
		Username string `json:"username"`
		DeviceID string `json:"device_id"`
	}
	if err := decodeJSONBody(w, r, &req, 64*1024); err != nil || req.Username == "" || req.DeviceID == "" {
		if err != nil {
			writeJSONDecodeError(w, err)
		} else {
			writeErr(w, http.StatusBadRequest, "username and device_id required")
		}
		return
	}
	ch, err := s.auth.NewChallenge(strings.TrimSpace(req.Username), req.DeviceID)
	if errors.Is(err, auth.ErrChallengeCapacity) {
		writeErr(w, http.StatusTooManyRequests, "too many outstanding challenges")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "challenge error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"challenge":  ch.Nonce,
		"expires_at": ch.ExpiresAt.Unix(),
	})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	ip := auth.ClientIP(r)
	if !s.auth.CheckRateLimit(ip) {
		writeAuthFailureRateLimit(w)
		return
	}
	var req struct {
		Username     string `json:"username"`
		DeviceID     string `json:"device_id"`
		DeviceName   string `json:"device_name"`
		Challenge    string `json:"challenge"`
		Timestamp    int64  `json:"timestamp"`
		Signature    string `json:"signature"`
		CaptchaGrant string `json:"captcha_grant"`
	}
	if err := decodeJSONBody(w, r, &req, 64*1024); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	if !s.allowAuthAttempt(w, ip, "login") || !s.requireCaptcha(w, r, ip, req.Username, req.DeviceID, "login", req.CaptchaGrant) {
		return
	}
	ch, err := s.auth.ConsumeChallenge(req.Challenge)
	if err != nil || ch.Username != strings.TrimSpace(req.Username) || ch.DeviceID != req.DeviceID {
		s.auth.RecordFailure(ip, req.Username)
		writeErr(w, http.StatusUnauthorized, "invalid challenge")
		return
	}
	if abs64(time.Now().Unix()-req.Timestamp) > 60 {
		s.auth.RecordFailure(ip, req.Username)
		writeErr(w, http.StatusUnauthorized, "timestamp skew")
		return
	}
	u, err := s.store.GetUserByUsername(ch.Username)
	if err != nil || u.Disabled || u.IsBot {
		s.auth.RecordFailure(ip, req.Username)
		writeErr(w, http.StatusUnauthorized, "invalid credentials")
		return
	}
	msg := fmt.Sprintf("%s|%s|%d", req.Challenge, req.DeviceID, req.Timestamp)
	if !auth.VerifyEd25519(u.AuthPubkey, []byte(msg), req.Signature) {
		s.auth.RecordFailure(ip, req.Username)
		writeErr(w, http.StatusUnauthorized, "invalid signature")
		return
	}

	if req.DeviceName == "" {
		req.DeviceName = "Device"
	}
	now := time.Now().Unix()
	dev, devErr := s.store.GetDevice(req.DeviceID)
	if errors.Is(devErr, store.ErrNotFound) {
		s.auth.RecordFailure(ip, req.Username)
		writeErr(w, http.StatusUnauthorized, "device not registered; use TOTP verification")
		return
	}
	if devErr != nil {
		writeErr(w, http.StatusInternalServerError, "device lookup failed")
		return
	}
	if dev.UserID != u.UserID || dev.Revoked {
		writeErr(w, http.StatusForbidden, "device is not available for this account")
		return
	}
	if err := s.store.UpsertDevice(store.Device{
		DeviceID:     req.DeviceID,
		UserID:       u.UserID,
		DeviceName:   req.DeviceName,
		PushPlatform: "none",
		CreatedAt:    now,
		LastSeenAt:   now,
	}); err != nil {
		if errors.Is(err, store.ErrConflict) {
			writeErr(w, http.StatusForbidden, "device is not available for this account")
		} else {
			writeErr(w, http.StatusInternalServerError, "device upsert failed")
		}
		return
	}

	rawTok, tokHash, err := auth.NewToken()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "token error")
		return
	}
	exp := time.Now().Add(auth.SessionTTL).Unix()
	if err := s.store.CreateSession(tokHash, u.UserID, req.DeviceID, exp); err != nil {
		writeErr(w, http.StatusInternalServerError, "session error")
		return
	}

	s.auth.ClearAccountFailures(u.Username)
	writeJSON(w, http.StatusOK, map[string]any{
		"user_id":       u.UserID,
		"username":      u.Username,
		"role":          u.Role,
		"device_id":     req.DeviceID,
		"session_token": rawTok,
		"expires_at":    exp,
	})
}

func (s *Server) handleCreateInvite(w http.ResponseWriter, r *http.Request) {
	role, _ := r.Context().Value(ctxRole).(string)
	userID, _ := r.Context().Value(ctxUserID).(string)
	if role != "admin" {
		writeErr(w, http.StatusForbidden, "admin only")
		return
	}
	active, err := s.store.UserCount()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	if active >= s.cfg.MaxUsers {
		writeErr(w, http.StatusForbidden, "user limit reached")
		return
	}
	code, hash, err := auth.NewInviteCode()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "invite error")
		return
	}
	exp := time.Now().Add(24 * time.Hour).Unix()
	if err := s.store.CreateInvite(hash, userID, "member", exp); err != nil {
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"invite_code": code,
		"expires_at":  exp,
	})
}

func (s *Server) handleListMembers(w http.ResponseWriter, r *http.Request) {
	users, err := s.store.ListActiveUsers()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	onlineSet := make(map[string]bool)
	for _, did := range s.hub.OnlineDeviceIDs() {
		onlineSet[did] = true
	}
	type memberDTO struct {
		UserID          string         `json:"user_id"`
		Username        string         `json:"username"`
		DisplayName     string         `json:"display_name"`
		Bio             string         `json:"bio"`
		AvatarColor     string         `json:"avatar_color"`
		AvatarURL       string         `json:"avatar_url"`
		Role            string         `json:"role"`
		IsBot           bool           `json:"is_bot"`
		IdentityPubkey  string         `json:"identity_pubkey"`
		StatusText      string         `json:"status_text"`
		StatusColor     string         `json:"status_color"`
		Devices         []store.Device `json:"devices"`
		OnlineDeviceIDs []string       `json:"online_device_ids"`
		Online          bool           `json:"online"`
		Platforms       []string       `json:"platforms"`
		PresenceStatus  string         `json:"presence_status"`
	}
	out := make([]memberDTO, 0, len(users))
	for _, u := range users {
		devs, _ := s.store.ListUserDevices(u.UserID)
		var onlineDevs []string
		for _, d := range devs {
			if onlineSet[d.DeviceID] {
				onlineDevs = append(onlineDevs, d.DeviceID)
			}
		}
		out = append(out, memberDTO{
			UserID:          u.UserID,
			Username:        u.Username,
			DisplayName:     u.DisplayName,
			Bio:             u.Bio,
			AvatarColor:     u.AvatarColor,
			AvatarURL:       u.AvatarURL,
			Role:            u.Role,
			IsBot:           u.IsBot,
			IdentityPubkey:  base64.RawURLEncoding.EncodeToString(u.IdentityPubkey),
			StatusText:      u.StatusText,
			StatusColor:     u.StatusColor,
			Devices:         devs,
			OnlineDeviceIDs: onlineDevs,
			Online:          len(onlineDevs) > 0,
			Platforms:       s.hub.UserPlatforms(u.UserID),
			PresenceStatus:  s.store.GetUserPresenceStatus(u.UserID),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"members": out})
}

func (s *Server) handleGetRoomKeys(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(ctxUserID).(string)
	keys, err := s.store.GetRoomKeysForUser(userID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"keys": keys})
}

func (s *Server) handleSaveRoomKeys(w http.ResponseWriter, r *http.Request) {
	granterID, _ := r.Context().Value(ctxUserID).(string)
	var req struct {
		Keys []struct {
			Epoch            int    `json:"epoch"`
			UserID           string `json:"user_id"`
			EncryptedRoomKey string `json:"encrypted_room_key"`
		} `json:"keys"`
	}
	if err := decodeJSONBody(w, r, &req, 256*1024); err != nil || len(req.Keys) == 0 {
		if err != nil {
			writeJSONDecodeError(w, err)
		} else {
			writeErr(w, http.StatusBadRequest, "invalid keys")
		}
		return
	}
	now := time.Now().Unix()
	toSave := make([]store.RoomKey, 0, len(req.Keys))
	for _, k := range req.Keys {
		if k.Epoch <= 0 || k.UserID == "" || k.EncryptedRoomKey == "" {
			continue
		}
		toSave = append(toSave, store.RoomKey{
			Epoch:            k.Epoch,
			UserID:           k.UserID,
			EncryptedRoomKey: k.EncryptedRoomKey,
			GrantedBy:        granterID,
			CreatedAt:        now,
		})
	}
	if err := s.store.SaveRoomKeys(toSave); err != nil {
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	s.hub.BroadcastEvent("room.key_updated", map[string]any{"granted_by": granterID}, "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleUpdateStatus(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(ctxUserID).(string)
	var req struct {
		StatusText  string `json:"status_text"`
		StatusColor string `json:"status_color"`
	}
	if err := decodeJSONBody(w, r, &req, 64*1024); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	txt := strings.TrimSpace(req.StatusText)
	if len([]rune(txt)) > 40 {
		txt = string([]rune(txt)[:40])
	}
	col := strings.TrimSpace(req.StatusColor)
	if col == "" {
		col = "#5865F2"
	}
	if err := s.store.UpdateUserStatus(userID, txt, col); err != nil {
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	s.hub.BroadcastEvent("user.status", map[string]any{
		"user_id":      userID,
		"status_text":  txt,
		"status_color": col,
	}, "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "status_text": txt, "status_color": col})
}

func (s *Server) handleUpdateProfile(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(ctxUserID).(string)
	var req struct {
		DisplayName string `json:"display_name"`
		Bio         string `json:"bio"`
		AvatarColor string `json:"avatar_color"`
		AvatarURL   string `json:"avatar_url"`
		StatusText  string `json:"status_text"`
		StatusColor string `json:"status_color"`
	}
	if err := decodeJSONBody(w, r, &req, 64*1024); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	disp := strings.TrimSpace(req.DisplayName)
	if len([]rune(disp)) > 32 {
		disp = string([]rune(disp)[:32])
	}
	bio := strings.TrimSpace(req.Bio)
	if len([]rune(bio)) > 200 {
		bio = string([]rune(bio)[:200])
	}
	avCol := strings.TrimSpace(req.AvatarColor)
	if avCol == "" {
		avCol = "#5865F2"
	}
	avURL := strings.TrimSpace(req.AvatarURL)
	if len(avURL) > 200*1024 {
		writeErr(w, http.StatusBadRequest, "avatar too large")
		return
	}
	if avURL != "" && !strings.HasPrefix(avURL, "data:image/") && !strings.HasPrefix(avURL, "https://") {
		avURL = ""
	}
	stTxt := strings.TrimSpace(req.StatusText)
	if len([]rune(stTxt)) > 40 {
		stTxt = string([]rune(stTxt)[:40])
	}
	stCol := strings.TrimSpace(req.StatusColor)
	if stCol == "" {
		stCol = "#5865F2"
	}
	if err := s.store.UpdateUserProfile(userID, disp, bio, avCol, avURL, stTxt, stCol); err != nil {
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	s.hub.BroadcastEvent("user.profile", map[string]any{
		"user_id":      userID,
		"display_name": disp,
		"bio":          bio,
		"avatar_color": avCol,
		"avatar_url":   avURL,
		"status_text":  stTxt,
		"status_color": stCol,
	}, "")
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"display_name": disp,
		"bio":          bio,
		"avatar_color": avCol,
		"avatar_url":   avURL,
		"status_text":  stTxt,
		"status_color": stCol,
	})
}

func (s *Server) handleListMessages(w http.ResponseWriter, r *http.Request) {
	channelID := strings.TrimSpace(r.URL.Query().Get("channel_id"))
	if channelID == "" {
		writeErr(w, http.StatusBadRequest, "channel_id is required")
		return
	}
	userID, _ := r.Context().Value(ctxUserID).(string)
	role, _ := r.Context().Value(ctxRole).(string)
	beforeSeq, _ := strconv.ParseInt(r.URL.Query().Get("before_seq"), 10, 64)
	afterSeqRaw := r.URL.Query().Get("after_seq")
	afterSeq, afterSeqErr := strconv.ParseInt(afterSeqRaw, 10, 64)
	if afterSeqRaw != "" && (afterSeqErr != nil || afterSeq <= 0) {
		writeErr(w, http.StatusBadRequest, "after_seq must be a positive sequence")
		return
	}
	if beforeSeq > 0 && afterSeq > 0 {
		writeErr(w, http.StatusBadRequest, "before_seq and after_seq cannot be combined")
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	var msgs []store.Message
	var hasMore bool
	var err error
	if afterSeq > 0 {
		msgs, hasMore, err = s.store.ListMessagesAfterChannelForUser(channelID, userID, role, afterSeq, limit)
	} else {
		msgs, hasMore, err = s.store.ListMessagesBeforeForUser(channelID, userID, role, beforeSeq, limit)
	}
	if errors.Is(err, store.ErrNotFound) || errors.Is(err, store.ErrChannelAccessDenied) {
		writeErr(w, http.StatusNotFound, "channel not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	if msgs == nil {
		msgs = []store.Message{}
	}
	readStates, _ := s.store.ListChannelReads(channelID)
	if readStates == nil {
		readStates = map[string]int64{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"messages":    msgs,
		"has_more":    hasMore,
		"read_states": readStates,
	})
}

var (
	reTitle   = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	reOgTitle = regexp.MustCompile(`(?is)<meta[^>]+property=["']og:title["'][^>]+content=["']([^"']+)["']`)
	reOgDesc  = regexp.MustCompile(`(?is)<meta[^>]+property=["']og:description["'][^>]+content=["']([^"']+)["']`)
	reOgImg   = regexp.MustCompile(`(?is)<meta[^>]+property=["']og:image["'][^>]+content=["']([^"']+)["']`)
)

func (s *Server) handleLinkPreview(w http.ResponseWriter, r *http.Request) {
	rawURL := strings.TrimSpace(r.URL.Query().Get("url"))
	if len(rawURL) == 0 || len(rawURL) > 2048 {
		writeErr(w, http.StatusBadRequest, "invalid or unsafe url")
		return
	}
	if !s.auth.AllowExternalFetch(auth.ClientIP(r), 15) {
		writeErr(w, http.StatusTooManyRequests, "external preview rate limit exceeded")
		return
	}
	if !s.acquireExternalFetch() {
		writeErr(w, http.StatusServiceUnavailable, "external preview capacity is busy")
		return
	}
	defer s.releaseExternalFetch()
	u, err := url.Parse(rawURL)
	if err != nil || validatePublicURL(r.Context(), u, net.DefaultResolver) != nil {
		writeErr(w, http.StatusBadRequest, "invalid or unsafe url")
		return
	}

	client := newSafeHTTPClient(4 * time.Second)
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if isYouTubeHost(host) {
		values := url.Values{}
		values.Set("url", rawURL)
		values.Set("format", "json")
		oembedURL := "https://www.youtube.com/oembed?" + values.Encode()
		if req, reqErr := http.NewRequestWithContext(r.Context(), http.MethodGet, oembedURL, nil); reqErr == nil {
			if resp, fetchErr := client.Do(req); fetchErr == nil {
				defer resp.Body.Close()
				if resp.StatusCode >= http.StatusOK && resp.StatusCode < http.StatusMultipleChoices {
					body, readErr := io.ReadAll(io.LimitReader(resp.Body, 64*1024+1))
					if readErr == nil && len(body) <= 64*1024 {
						var oe struct {
							Title      string `json:"title"`
							AuthorName string `json:"author_name"`
							Thumb      string `json:"thumbnail_url"`
						}
						if json.Unmarshal(body, &oe) == nil && oe.Title != "" {
							writeJSON(w, http.StatusOK, map[string]any{
								"url":         rawURL,
								"title":       oe.Title,
								"description": oe.AuthorName,
								"image":       fetchPreviewImageDataURL(r.Context(), u, oe.Thumb, client, net.DefaultResolver),
							})
							return
						}
					}
				}
			}
		}
	}

	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, u.String(), nil)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid url")
		return
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; HyperCordPreview/1.0)")
	resp, err := client.Do(req)
	if err != nil {
		writeErr(w, http.StatusBadGateway, "fetch failed")
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		writeErr(w, http.StatusBadGateway, "upstream returned an error")
		return
	}
	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024+1))
	if err != nil || len(bodyBytes) > 512*1024 {
		writeErr(w, http.StatusBadGateway, "preview response too large")
		return
	}
	html := string(bodyBytes)

	title := ""
	if m := reOgTitle.FindStringSubmatch(html); len(m) > 1 {
		title = strings.TrimSpace(m[1])
	} else if m := reTitle.FindStringSubmatch(html); len(m) > 1 {
		title = strings.TrimSpace(m[1])
	}
	desc := ""
	if m := reOgDesc.FindStringSubmatch(html); len(m) > 1 {
		desc = strings.TrimSpace(m[1])
	}
	img := ""
	if m := reOgImg.FindStringSubmatch(html); len(m) > 1 {
		img = fetchPreviewImageDataURL(r.Context(), u, m[1], client, net.DefaultResolver)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"url":         rawURL,
		"title":       title,
		"description": desc,
		"image":       img,
	})
}

const maxPreviewImageBytes int64 = 1 << 20

func detectPreviewImageMIME(data []byte) string {
	switch {
	case len(data) >= 8 && string(data[:8]) == "\x89PNG\r\n\x1a\n":
		return "image/png"
	case len(data) >= 3 && data[0] == 0xff && data[1] == 0xd8 && data[2] == 0xff:
		return "image/jpeg"
	case len(data) >= 6 && (string(data[:6]) == "GIF87a" || string(data[:6]) == "GIF89a"):
		return "image/gif"
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return "image/webp"
	case len(data) >= 12 && string(data[4:8]) == "ftyp" && (string(data[8:12]) == "avif" || string(data[8:12]) == "avis"):
		return "image/avif"
	default:
		return ""
	}
}

func fetchPreviewImageDataURL(ctx context.Context, pageURL *url.URL, raw string, client *http.Client, resolver ipResolver) string {
	if pageURL == nil || client == nil || strings.TrimSpace(raw) == "" {
		return ""
	}
	imageURL, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	imageURL = pageURL.ResolveReference(imageURL)
	if !strings.EqualFold(imageURL.Scheme, "https") || validatePublicURL(ctx, imageURL, resolver) != nil {
		return ""
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, imageURL.String(), nil)
	if err != nil {
		return ""
	}
	request.Header.Set("User-Agent", "Mozilla/5.0 (compatible; HyperCordPreview/1.0)")
	resp, err := client.Do(request)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return ""
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxPreviewImageBytes+1))
	if err != nil || len(body) == 0 || int64(len(body)) > maxPreviewImageBytes {
		return ""
	}
	mediaType := detectPreviewImageMIME(body)
	if mediaType == "" {
		return ""
	}
	if declared, _, parseErr := mime.ParseMediaType(resp.Header.Get("Content-Type")); parseErr == nil && declared != "" {
		if declared != mediaType && !(declared == "image/jpg" && mediaType == "image/jpeg") {
			return ""
		}
	}
	return "data:" + mediaType + ";base64," + base64.StdEncoding.EncodeToString(body)
}

func isYouTubeHost(host string) bool {
	switch strings.TrimSuffix(strings.ToLower(host), ".") {
	case "youtube.com", "www.youtube.com", "m.youtube.com", "youtu.be", "www.youtu.be":
		return true
	default:
		return false
	}
}

func (s *Server) handleGiphy(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if len(q) > 128 {
		writeErr(w, http.StatusBadRequest, "search query too long")
		return
	}
	apiKey := strings.TrimSpace(os.Getenv("GIPHY_API_KEY"))
	if !s.auth.AllowExternalFetch(auth.ClientIP(r), 30) {
		writeErr(w, http.StatusTooManyRequests, "Giphy rate limit exceeded")
		return
	}
	if !s.acquireExternalFetch() {
		writeErr(w, http.StatusServiceUnavailable, "Giphy capacity is busy")
		return
	}
	defer s.releaseExternalFetch()
	client := &http.Client{Timeout: 6 * time.Second}
	if apiKey == "" {
		// Fetch live GIFs from Tenor web search/trending (works in Russian & English, no API key required)
		tenorURL := "https://tenor.com/ru/"
		if q != "" {
			slug := strings.ReplaceAll(strings.TrimSpace(q), " ", "-")
			tenorURL = "https://tenor.com/ru/search/" + url.PathEscape(slug) + "-gifs"
		}
		req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, tenorURL, nil)
		if err == nil {
			req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36")
			req.Header.Set("Accept-Language", "ru-RU,ru;q=0.9,en-US;q=0.8,en;q=0.7")
			if resp, err := client.Do(req); err == nil {
				defer resp.Body.Close()
				if resp.StatusCode == http.StatusOK {
					bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
					matches := tenorGifRe.FindAllString(string(bodyBytes), 120)
					seen := make(map[string]bool, 32)
					items := make([]map[string]string, 0, 24)
					for _, rawURL := range matches {
						if seen[rawURL] {
							continue
						}
						seen[rawURL] = true
						parts := strings.Split(rawURL, "/")
						slugName := parts[len(parts)-1]
						title := strings.TrimSuffix(slugName, ".gif")
						title = strings.ReplaceAll(title, "-", " ")
						items = append(items, map[string]string{
							"id":      fmt.Sprintf("tenor_%d", len(items)+1),
							"title":   title,
							"preview": rawURL,
							"url":     rawURL,
						})
						if len(items) >= 24 {
							break
						}
					}
					if len(items) > 0 {
						writeJSON(w, http.StatusOK, map[string]any{"items": items})
						return
					}
				}
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": fallbackGifs(q)})
		return
	}
	endpoint := "https://api.giphy.com/v1/gifs/trending?limit=24&rating=pg-13&api_key=" + url.QueryEscape(apiKey)
	if q != "" {
		endpoint = "https://api.giphy.com/v1/gifs/search?limit=24&rating=pg-13&api_key=" + url.QueryEscape(apiKey) + "&q=" + url.QueryEscape(q)
	}
	request, err := http.NewRequestWithContext(r.Context(), http.MethodGet, endpoint, nil)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"items": fallbackGifs(q)})
		return
	}
	resp, err := client.Do(request)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"items": fallbackGifs(q)})
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		writeJSON(w, http.StatusOK, map[string]any{"items": fallbackGifs(q)})
		return
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024+1))
	if err != nil || len(body) > 2*1024*1024 {
		writeJSON(w, http.StatusOK, map[string]any{"items": fallbackGifs(q)})
		return
	}
	var parsed struct {
		Meta struct {
			Status int `json:"status"`
		} `json:"meta"`
		Data []struct {
			ID     string `json:"id"`
			Title  string `json:"title"`
			Images struct {
				FixedHeight struct {
					URL string `json:"url"`
				} `json:"fixed_height"`
				Original struct {
					URL string `json:"url"`
				} `json:"original"`
			} `json:"images"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil || parsed.Meta.Status != http.StatusOK || len(parsed.Data) == 0 {
		writeJSON(w, http.StatusOK, map[string]any{"items": fallbackGifs(q)})
		return
	}
	items := make([]map[string]string, 0, len(parsed.Data))
	for _, gif := range parsed.Data {
		preview := gif.Images.FixedHeight.URL
		original := gif.Images.Original.URL
		if preview == "" {
			preview = original
		}
		if isAllowedGiphyURL(preview) && isAllowedGiphyURL(original) {
			items = append(items, map[string]string{
				"id":      gif.ID,
				"title":   gif.Title,
				"preview": preview,
				"url":     original,
			})
		}
	}
	if len(items) == 0 {
		items = fallbackGifs(q)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

var tenorGifRe = regexp.MustCompile(`https://media[0-9]*\.tenor\.com/[A-Za-z0-9_-]+AAAAM/[A-Za-z0-9_.-]+\.gif`)

func isAllowedGiphyURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || !strings.EqualFold(u.Scheme, "https") {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	return host == "giphy.com" || strings.HasSuffix(host, ".giphy.com") || host == "tenor.com" || strings.HasSuffix(host, ".tenor.com")
}

func fallbackGifs(q string) []map[string]string {
	curated := []map[string]string{
		{"id": "fb_1", "title": "Cat Dance", "preview": "https://media.tenor.com/aGj-frNYMFEAAAAM/cat-cat-dance.gif", "url": "https://media.tenor.com/aGj-frNYMFEAAAAM/cat-cat-dance.gif"},
		{"id": "fb_2", "title": "Handshake Cat", "preview": "https://media.tenor.com/NkREwRhR13cAAAAM/handshake-cat-meme.gif", "url": "https://media.tenor.com/NkREwRhR13cAAAAM/handshake-cat-meme.gif"},
		{"id": "fb_3", "title": "Yes Happy", "preview": "https://media.tenor.com/AuPZfkloWjkAAAAM/yes-happy.gif", "url": "https://media.tenor.com/AuPZfkloWjkAAAAM/yes-happy.gif"},
		{"id": "fb_4", "title": "Thumbs Up", "preview": "https://media.giphy.com/media/111ebonMs90YLu/200.gif", "url": "https://media.giphy.com/media/111ebonMs90YLu/giphy.gif"},
		{"id": "fb_5", "title": "Dancing Party", "preview": "https://media.giphy.com/media/blSTtZehjAZ8I/200.gif", "url": "https://media.giphy.com/media/blSTtZehjAZ8I/giphy.gif"},
		{"id": "fb_6", "title": "Mind Blown", "preview": "https://media.giphy.com/media/26ufdipQqU2lhNA4g/200.gif", "url": "https://media.giphy.com/media/26ufdipQqU2lhNA4g/giphy.gif"},
	}
	if q == "" {
		return curated
	}
	lq := strings.ToLower(q)
	var filtered []map[string]string
	for _, g := range curated {
		if strings.Contains(strings.ToLower(g["title"]), lq) {
			filtered = append(filtered, g)
		}
	}
	if len(filtered) > 0 {
		return filtered
	}
	return curated
}

func (s *Server) handleUpdateBundle(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(ctxUserID).(string)
	var req struct {
		EncKeyBundle  string `json:"enc_key_bundle"`
		BundleVersion int    `json:"bundle_version"`
	}
	if err := decodeJSONBody(w, r, &req, 1<<20); err != nil || req.EncKeyBundle == "" {
		if err != nil {
			writeJSONDecodeError(w, err)
		} else {
			writeErr(w, http.StatusBadRequest, "enc_key_bundle required")
		}
		return
	}
	if req.BundleVersion == 0 {
		req.BundleVersion = 1 // Legacy clients can update only legacy accounts.
	}
	if req.BundleVersion != 1 && req.BundleVersion != 2 {
		writeErr(w, http.StatusBadRequest, "unsupported bundle version")
		return
	}
	if err := s.store.UpdateUserBundleVersion(userID, req.EncKeyBundle, req.BundleVersion); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusConflict, "bundle version cannot be downgraded or account is missing")
		} else {
			writeErr(w, http.StatusInternalServerError, "db error")
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleDeleteUser(w http.ResponseWriter, r *http.Request) {
	role, _ := r.Context().Value(ctxRole).(string)
	requesterID, _ := r.Context().Value(ctxUserID).(string)
	if role != "admin" {
		writeErr(w, http.StatusForbidden, "admin only")
		return
	}
	targetID := r.PathValue("id")
	if targetID == "" || targetID == requesterID {
		writeErr(w, http.StatusBadRequest, "cannot delete self")
		return
	}
	if err := s.store.DisableUser(targetID); err != nil {
		switch {
		case errors.Is(err, store.ErrNotFound):
			writeErr(w, http.StatusNotFound, "user not found")
		case errors.Is(err, store.ErrLastAdmin):
			writeErr(w, http.StatusConflict, "cannot disable the last active admin")
		default:
			writeErr(w, http.StatusInternalServerError, "db error")
		}
		return
	}
	s.auth.RevokeWebSocketTicketsForUser(targetID)
	s.hub.DisconnectUser(targetID)
	s.hub.BroadcastEvent("room.member_removed", map[string]any{"user_id": targetID}, "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleListDevices(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(ctxUserID).(string)
	currentDeviceID, _ := r.Context().Value(ctxDeviceID).(string)
	devs, err := s.store.ListActiveUserDevices(userID, time.Now().Unix())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	for i := range devs {
		devs[i].IsCurrent = devs[i].DeviceID == currentDeviceID
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": devs})
}

func (s *Server) handleDeleteDevice(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(ctxUserID).(string)
	did := r.PathValue("id")
	if err := s.store.RevokeDevice(userID, did); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "device not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	s.auth.RevokeWebSocketTicketsForDevice(userID, did)
	s.hub.DisconnectDevice(did)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleListChannels(w http.ResponseWriter, r *http.Request) {
	role, _ := r.Context().Value(ctxRole).(string)
	userID, _ := r.Context().Value(ctxUserID).(string)
	chs, err := s.store.ListAccessibleChannels(userID, role)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "channel access check failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"channels": chs})
}

func (s *Server) handleUpdateChannel(w http.ResponseWriter, r *http.Request) {
	role, _ := r.Context().Value(ctxRole).(string)
	if role != "admin" {
		writeErr(w, http.StatusForbidden, "admin only")
		return
	}
	id := r.PathValue("id")
	var req struct {
		Name         string    `json:"name"`
		AllowedUsers *[]string `json:"allowed_users"`
	}
	if err := decodeJSONBody(w, r, &req, 64*1024); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	name := strings.TrimSpace(req.Name)
	if len(name) < 1 || len(name) > 32 {
		writeErr(w, http.StatusBadRequest, "invalid channel name")
		return
	}
	var updateErr error
	if req.AllowedUsers == nil {
		// Name-only updates must not read and rewrite ACL state: doing so can
		// overwrite a concurrent membership change with a stale snapshot.
		updateErr = s.store.UpdateChannelName(id, name)
	} else {
		updateErr = s.store.UpdateChannel(id, name, *req.AllowedUsers)
	}
	if updateErr != nil {
		err := updateErr
		switch {
		case errors.Is(err, store.ErrNotFound):
			writeErr(w, http.StatusNotFound, "channel or member not found")
		case errors.Is(err, store.ErrInvalidChannelAccessList):
			writeErr(w, http.StatusBadRequest, "invalid channel member list")
		default:
			writeErr(w, http.StatusInternalServerError, "db error")
		}
		return
	}
	s.hub.BroadcastEvent("channel.updated", map[string]any{}, "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleCreateChannel(w http.ResponseWriter, r *http.Request) {
	role, _ := r.Context().Value(ctxRole).(string)
	userID, _ := r.Context().Value(ctxUserID).(string)
	if role != "admin" {
		writeErr(w, http.StatusForbidden, "admin only")
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if err := decodeJSONBody(w, r, &req, 64*1024); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	name := strings.TrimSpace(req.Name)
	if len(name) < 1 || len(name) > 32 {
		writeErr(w, http.StatusBadRequest, "invalid channel name")
		return
	}
	ch := store.Channel{
		ChannelID: uuid.NewString()[:8],
		Name:      name,
		CreatedBy: userID,
		CreatedAt: time.Now().Unix(),
	}
	if err := s.store.CreateChannel(ch); err != nil {
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	s.hub.BroadcastEvent("channel.updated", map[string]any{}, "")
	writeJSON(w, http.StatusCreated, ch)
}

func (s *Server) handleDeleteChannel(w http.ResponseWriter, r *http.Request) {
	role, _ := r.Context().Value(ctxRole).(string)
	if role != "admin" {
		writeErr(w, http.StatusForbidden, "admin only")
		return
	}
	cid := r.PathValue("id")
	if err := s.store.DeleteChannel(cid); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.hub.BroadcastEvent("channel.updated", map[string]any{}, "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

const maxUploadChunkBytes int64 = 4 << 20

func expectedChunkCount(size int64) int {
	if size <= 0 {
		return 0
	}
	return int((size + maxUploadChunkBytes - 1) / maxUploadChunkBytes)
}

func expectedChunkSize(size int64, index int) int64 {
	count := expectedChunkCount(size)
	if index < 0 || index >= count {
		return 0
	}
	remaining := size - int64(index)*maxUploadChunkBytes
	if remaining > maxUploadChunkBytes {
		return maxUploadChunkBytes
	}
	return remaining
}

func validBlobID(value string) bool {
	_, err := uuid.Parse(value)
	return err == nil
}

func (s *Server) handleCreateUpload(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(ctxUserID).(string)
	var req struct {
		Size       int64 `json:"size"`
		ChunkCount int   `json:"chunk_count"`
	}
	if err := decodeJSONBody(w, r, &req, 64*1024); err != nil || req.Size <= 0 || req.ChunkCount <= 0 {
		if err != nil {
			writeJSONDecodeError(w, err)
		} else {
			writeErr(w, http.StatusBadRequest, "invalid size or chunk_count")
		}
		return
	}
	if req.Size > s.cfg.MaxFileBytes {
		writeErr(w, http.StatusRequestEntityTooLarge, "file exceeds max size")
		return
	}
	if req.ChunkCount != expectedChunkCount(req.Size) {
		writeErr(w, http.StatusBadRequest, "chunk_count does not match file size")
		return
	}

	uploadID := uuid.NewString()
	now := time.Now().Unix()
	var exp *int64
	if s.cfg.FileTTLDays > 0 {
		v := now + int64(s.cfg.FileTTLDays)*86400
		exp = &v
	}
	blob := store.Blob{
		BlobID:         uploadID,
		UploaderUserID: userID,
		Size:           req.Size,
		Status:         "uploading",
		ChunkCount:     req.ChunkCount,
		CreatedAt:      now,
		ExpiresAt:      exp,
	}
	if err := s.store.CreateBlobWithinQuota(blob, s.cfg.StorageQuotaBytes); err != nil {
		if errors.Is(err, store.ErrUploadLimitReached) {
			writeErr(w, http.StatusTooManyRequests, "file count or active upload limit reached")
		} else if errors.Is(err, store.ErrQuotaExceeded) {
			writeErr(w, http.StatusInsufficientStorage, "storage quota exceeded")
		} else {
			writeErr(w, http.StatusInternalServerError, "db error")
		}
		return
	}
	if err := os.MkdirAll(filepath.Join(s.store.DataDir, "uploads", uploadID), 0o700); err != nil {
		_ = s.store.DeleteBlob(uploadID)
		writeErr(w, http.StatusInternalServerError, "fs error")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"upload_id": uploadID})
}

func (s *Server) handleUploadChunk(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(ctxUserID).(string)
	uploadID := r.PathValue("upload_id")
	if !validBlobID(uploadID) {
		writeErr(w, http.StatusBadRequest, "invalid upload_id")
		return
	}
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil || n < 0 {
		writeErr(w, http.StatusBadRequest, "invalid chunk index")
		return
	}
	b, err := s.store.GetBlob(uploadID)
	if err == nil && b.ExpiresAt != nil && *b.ExpiresAt < time.Now().Unix() {
		writeErr(w, http.StatusNotFound, "blob not found")
		return
	}
	if err != nil || b.Status != "uploading" || b.UploaderUserID != userID || b.ChunkCount != expectedChunkCount(b.Size) {
		writeErr(w, http.StatusNotFound, "upload not found")
		return
	}
	expectedSize := expectedChunkSize(b.Size, n)
	if expectedSize == 0 {
		writeErr(w, http.StatusBadRequest, "invalid chunk index")
		return
	}

	uploadDir := filepath.Join(s.store.DataDir, "uploads", uploadID)
	if err := os.MkdirAll(uploadDir, 0o700); err != nil {
		writeErr(w, http.StatusInternalServerError, "fs error")
		return
	}
	tmp, err := os.CreateTemp(uploadDir, fmt.Sprintf(".%d-*.part", n))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "fs error")
		return
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	written, copyErr := io.Copy(tmp, io.LimitReader(r.Body, expectedSize+1))
	if copyErr != nil {
		_ = tmp.Close()
		writeErr(w, http.StatusInternalServerError, "write error")
		return
	}
	if written != expectedSize {
		_ = tmp.Close()
		writeErr(w, http.StatusBadRequest, "chunk size does not match declared file size")
		return
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		writeErr(w, http.StatusInternalServerError, "write error")
		return
	}
	if err := tmp.Close(); err != nil {
		writeErr(w, http.StatusInternalServerError, "write error")
		return
	}
	chunkPath := filepath.Join(uploadDir, fmt.Sprintf("%d.part", n))
	if err := os.Rename(tmpName, chunkPath); err != nil {
		writeErr(w, http.StatusInternalServerError, "write error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleCompleteUpload(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(ctxUserID).(string)
	uploadID := r.PathValue("upload_id")
	if !validBlobID(uploadID) {
		writeErr(w, http.StatusBadRequest, "invalid upload_id")
		return
	}
	b, err := s.store.GetBlob(uploadID)
	if err == nil && b.ExpiresAt != nil && *b.ExpiresAt < time.Now().Unix() {
		writeErr(w, http.StatusNotFound, "blob not found")
		return
	}
	if err != nil || b.Status != "uploading" || b.UploaderUserID != userID || b.ChunkCount != expectedChunkCount(b.Size) {
		writeErr(w, http.StatusNotFound, "upload not found")
		return
	}
	if err := s.store.ClaimBlobCompletion(uploadID, userID, b.Size, time.Now().Unix()); err != nil {
		writeErr(w, http.StatusConflict, "upload is already being completed or is no longer active")
		return
	}
	completed := false
	defer func() {
		if !completed {
			_ = s.store.ReleaseBlobCompletion(uploadID, userID)
		}
	}()
	if b.Size <= 0 || b.Size > s.cfg.MaxFileBytes {
		writeErr(w, http.StatusRequestEntityTooLarge, "file exceeds max size")
		return
	}

	blobDir := filepath.Join(s.store.DataDir, "blobs", uploadID[:2])
	if err := os.MkdirAll(blobDir, 0o750); err != nil {
		writeErr(w, http.StatusInternalServerError, "fs error")
		return
	}
	out, err := os.CreateTemp(blobDir, "."+uploadID+"-*.tmp")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "fs error")
		return
	}
	tmpPath := out.Name()
	defer func() { _ = os.Remove(tmpPath) }()

	var totalSize int64
	for i := 0; i < b.ChunkCount; i++ {
		chunkPath := filepath.Join(s.store.DataDir, "uploads", uploadID, fmt.Sprintf("%d.part", i))
		chunk, openErr := os.Open(chunkPath)
		if openErr != nil {
			_ = out.Close()
			writeErr(w, http.StatusBadRequest, fmt.Sprintf("missing chunk %d", i))
			return
		}
		expectedSize := expectedChunkSize(b.Size, i)
		info, statErr := chunk.Stat()
		if statErr != nil || info.Size() != expectedSize {
			_ = chunk.Close()
			_ = out.Close()
			writeErr(w, http.StatusBadRequest, fmt.Sprintf("invalid chunk %d size", i))
			return
		}
		written, copyErr := io.CopyN(out, chunk, expectedSize)
		_ = chunk.Close()
		if copyErr != nil || written != expectedSize {
			_ = out.Close()
			writeErr(w, http.StatusBadRequest, fmt.Sprintf("invalid chunk %d", i))
			return
		}
		totalSize += written
	}
	if totalSize != b.Size || totalSize > s.cfg.MaxFileBytes {
		_ = out.Close()
		writeErr(w, http.StatusBadRequest, "assembled file size does not match reservation")
		return
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		writeErr(w, http.StatusInternalServerError, "write error")
		return
	}
	if err := out.Close(); err != nil {
		writeErr(w, http.StatusInternalServerError, "write error")
		return
	}

	finalPath := filepath.Join(blobDir, uploadID)
	if err := os.Rename(tmpPath, finalPath); err != nil {
		writeErr(w, http.StatusInternalServerError, "finalize error")
		return
	}
	if err := s.store.CompleteBlobForUser(uploadID, userID, totalSize, time.Now().Unix()); err != nil {
		_ = os.Remove(finalPath)
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusConflict, "upload is no longer active")
		} else {
			writeErr(w, http.StatusInternalServerError, "db error")
		}
		return
	}
	completed = true
	s.removeUploadArtifacts(uploadID)
	writeJSON(w, http.StatusOK, map[string]any{"blob_id": uploadID, "size": totalSize})
}

func (s *Server) handleDownloadFile(w http.ResponseWriter, r *http.Request) {
	blobID := r.PathValue("blob_id")
	if !validBlobID(blobID) {
		writeErr(w, http.StatusBadRequest, "invalid blob_id")
		return
	}
	b, err := s.store.GetBlob(blobID)
	if err == nil && b.ExpiresAt != nil && *b.ExpiresAt < time.Now().Unix() {
		writeErr(w, http.StatusNotFound, "blob not found")
		return
	}
	if err != nil || b.Status != "complete" {
		writeErr(w, http.StatusNotFound, "file not found")
		return
	}
	finalPath := filepath.Join(s.store.DataDir, "blobs", blobID[:2], blobID)
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", "attachment; filename=\"encrypted-blob.bin\"")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeFile(w, r, finalPath)
}

func (s *Server) handleListFiles(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(ctxUserID).(string)
	role, _ := r.Context().Value(ctxRole).(string)
	var blobs []store.Blob
	var err error
	if role == "admin" {
		blobs, err = s.store.ListCompleteBlobsAt(time.Now().Unix())
	} else {
		blobs, err = s.store.ListCompleteBlobsForUserAt(userID, time.Now().Unix())
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	if blobs == nil {
		blobs = []store.Blob{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"files": blobs})
}

func (s *Server) removeUploadArtifacts(blobID string) {
	if !validBlobID(blobID) {
		s.log.Warn("skip upload cleanup for invalid blob identifier", "blob_id", blobID)
		return
	}
	if err := os.RemoveAll(filepath.Join(s.store.DataDir, "uploads", blobID)); err != nil {
		s.log.Warn("remove upload chunks failed", "blob_id", blobID, "err", err)
	}
}

func (s *Server) removeBlobArtifacts(blobID string) {
	if !validBlobID(blobID) {
		s.log.Warn("skip blob cleanup for invalid identifier", "blob_id", blobID)
		return
	}
	blobPath := filepath.Join(s.store.DataDir, "blobs", blobID[:2], blobID)
	if err := os.Remove(blobPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		s.log.Warn("remove blob file failed", "blob_id", blobID, "err", err)
	}
	s.removeUploadArtifacts(blobID)
	_ = os.Remove(filepath.Dir(blobPath))
}

func (s *Server) handleDeleteAllFiles(w http.ResponseWriter, r *http.Request) {
	role, _ := r.Context().Value(ctxRole).(string)
	if role != "admin" {
		writeErr(w, http.StatusForbidden, "admin only")
		return
	}
	ids, err := s.store.DeleteAllBlobs()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	for _, id := range ids {
		s.removeBlobArtifacts(id)
	}
	s.hub.BroadcastEvent("file.deleted", map[string]any{"all": true}, "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted": len(ids)})
}

func (s *Server) handleDeleteFile(w http.ResponseWriter, r *http.Request) {
	blobID := r.PathValue("blob_id")
	if !validBlobID(blobID) {
		writeErr(w, http.StatusBadRequest, "invalid blob_id")
		return
	}
	b, err := s.store.GetBlob(blobID)
	if err != nil {
		writeErr(w, http.StatusNotFound, "file not found")
		return
	}
	userID, _ := r.Context().Value(ctxUserID).(string)
	role, _ := r.Context().Value(ctxRole).(string)
	if role != "admin" && b.UploaderUserID != userID {
		writeErr(w, http.StatusForbidden, "only the uploader or an admin can delete this file")
		return
	}
	if role == "admin" {
		err = s.store.DeleteBlob(blobID)
	} else {
		err = s.store.DeleteBlobForUser(blobID, userID)
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	s.removeBlobArtifacts(blobID)
	s.hub.BroadcastEvent("file.deleted", map[string]any{"blob_id": blobID}, "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleQuota(w http.ResponseWriter, r *http.Request) {
	used, err := s.store.TotalStoredBytesAt(time.Now().Unix())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"used_bytes":  used,
		"quota_bytes": s.cfg.StorageQuotaBytes,
	})
}

func (s *Server) handleTurn(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(ctxUserID).(string)
	isLocalHost := s.cfg.TurnHost == "" || s.cfg.TurnHost == "localhost" || s.cfg.TurnHost == "127.0.0.1"
	if s.cfg.TurnSecret == "" || isLocalHost {
		writeJSON(w, http.StatusOK, map[string]any{
			"uris": []string{"stun:stun.l.google.com:19302", "stun:stun1.l.google.com:19302"},
		})
		return
	}
	exp := time.Now().Add(time.Duration(s.cfg.TurnTTLHours) * time.Hour).Unix()
	username := fmt.Sprintf("%d:%s", exp, userID)
	mac := hmac.New(sha1.New, []byte(s.cfg.TurnSecret))
	mac.Write([]byte(username))
	credential := base64.StdEncoding.EncodeToString(mac.Sum(nil))
	writeJSON(w, http.StatusOK, map[string]any{
		"username":   username,
		"credential": credential,
		"ttl":        s.cfg.TurnTTLHours * 3600,
		"uris": []string{
			"stun:stun.l.google.com:19302",
			fmt.Sprintf("stun:%s:%d", s.cfg.TurnHost, s.cfg.TurnPort),
			fmt.Sprintf("turn:%s:%d?transport=udp", s.cfg.TurnHost, s.cfg.TurnPort),
			fmt.Sprintf("turn:%s:%d?transport=tcp", s.cfg.TurnHost, s.cfg.TurnPort),
			fmt.Sprintf("turns:%s:%d?transport=tcp", s.cfg.TurnHost, s.cfg.TurnTLSPort),
		},
	})
}

var serverStartedAt = time.Now()

func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	role, _ := r.Context().Value(ctxRole).(string)
	if role != "admin" {
		writeErr(w, http.StatusForbidden, "admin only")
		return
	}
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	allocMB := float64(ms.Alloc) / (1024 * 1024)
	sysMB := float64(ms.Sys) / (1024 * 1024)
	goroutines := runtime.NumGoroutine()
	msgCount, err := s.store.MessageCount()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	legacyBundles, err := s.store.LegacyBundleCount()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	wsClients := len(s.hub.OnlineDeviceIDs())
	loadHigh := goroutines > 500 || allocMB > 512
	writeJSON(w, http.StatusOK, map[string]any{
		"uptime_sec":             int64(time.Since(serverStartedAt).Seconds()),
		"goroutines":             goroutines,
		"num_cpu":                runtime.NumCPU(),
		"alloc_mb":               float64(int(allocMB*10)) / 10,
		"sys_mb":                 float64(int(sysMB*10)) / 10,
		"ws_clients":             wsClients,
		"db_messages":            msgCount,
		"legacy_bundle_accounts": legacyBundles,
		"load_high":              loadHigh,
	})
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	allocMB := float64(ms.Alloc) / (1024 * 1024)
	sysMB := float64(ms.Sys) / (1024 * 1024)
	goroutines := runtime.NumGoroutine()
	msgCount, err := s.store.MessageCount()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	wsClients := len(s.hub.OnlineDeviceIDs())
	loadHigh := goroutines > 500 || allocMB > 512
	writeJSON(w, http.StatusOK, map[string]any{
		"uptime_sec":  int64(time.Since(serverStartedAt).Seconds()),
		"goroutines":  goroutines,
		"num_cpu":     runtime.NumCPU(),
		"alloc_mb":    float64(int(allocMB*10)) / 10,
		"sys_mb":      float64(int(sysMB*10)) / 10,
		"ws_clients":  wsClients,
		"db_messages": msgCount,
		"load_high":   loadHigh,
	})
}

const (
	maxSoundpadFileBytes int64 = 2 * 1024 * 1024
	soundpadQuotaBytes   int64 = 20 * 1024 * 1024
	maxSoundpadItems           = 10
)

func isAllowedSoundpadMIME(value string) bool {
	mediaType, _, err := mime.ParseMediaType(value)
	if err != nil {
		return false
	}
	switch strings.ToLower(mediaType) {
	case "audio/mpeg", "audio/ogg", "audio/wav", "audio/x-wav", "audio/wave", "audio/webm", "audio/mp4", "audio/aac", "audio/flac":
		return true
	default:
		return false
	}
}

func (s *Server) handleListSoundpad(w http.ResponseWriter, r *http.Request) {
	items, err := s.store.ListSoundpad()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	if items == nil {
		items = []store.SoundpadItem{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleUploadSoundpad(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(ctxUserID).(string)
	var req struct {
		Name    string `json:"name"`
		Mime    string `json:"mime"`
		DataB64 string `json:"data_b64"`
	}
	if err := decodeJSONBody(w, r, &req, 4*1024*1024); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	if !isAllowedSoundpadMIME(req.Mime) {
		writeErr(w, http.StatusUnsupportedMediaType, "unsupported audio mime type")
		return
	}
	raw, err := base64.StdEncoding.DecodeString(req.DataB64)
	if err != nil || len(raw) == 0 || int64(len(raw)) > maxSoundpadFileBytes {
		writeErr(w, http.StatusBadRequest, "invalid audio data (max 2 MiB)")
		return
	}
	name := strings.TrimSpace(req.Name)
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, name)
	if name == "" {
		name = "Sound"
	}
	if len([]rune(name)) > 40 {
		name = string([]rune(name)[:40])
	}
	id := uuid.NewString()
	dir := filepath.Join(s.store.DataDir, "soundpad")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		writeErr(w, http.StatusInternalServerError, "fs error")
		return
	}
	path := filepath.Join(dir, id)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		writeErr(w, http.StatusInternalServerError, "fs error")
		return
	}
	item := store.SoundpadItem{
		SoundID:   id,
		Name:      name,
		Mime:      strings.ToLower(strings.TrimSpace(req.Mime)),
		Size:      int64(len(raw)),
		CreatedBy: userID,
		CreatedAt: time.Now().Unix(),
	}
	if err := s.store.InsertSoundpadWithinQuota(item, soundpadQuotaBytes, maxSoundpadItems); err != nil {
		_ = os.Remove(path)
		if errors.Is(err, store.ErrQuotaExceeded) {
			writeErr(w, http.StatusInsufficientStorage, "soundpad quota exceeded")
		} else {
			writeErr(w, http.StatusInternalServerError, "db error")
		}
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) handleDownloadSoundpad(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validBlobID(id) {
		writeErr(w, http.StatusBadRequest, "invalid id")
		return
	}
	item, err := s.store.GetSoundpad(id)
	if err != nil {
		writeErr(w, http.StatusNotFound, "sound not found")
		return
	}
	mediaType := "application/octet-stream"
	disposition := "attachment"
	if isAllowedSoundpadMIME(item.Mime) {
		mediaType, _, _ = mime.ParseMediaType(item.Mime)
		disposition = "inline"
	}
	w.Header().Set("Content-Type", mediaType)
	w.Header().Set("Content-Disposition", disposition)
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeFile(w, r, filepath.Join(s.store.DataDir, "soundpad", id))
}

func (s *Server) handleDeleteSoundpad(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validBlobID(id) {
		writeErr(w, http.StatusBadRequest, "invalid id")
		return
	}
	item, err := s.store.GetSoundpad(id)
	if err != nil {
		writeErr(w, http.StatusNotFound, "sound not found")
		return
	}
	userID, _ := r.Context().Value(ctxUserID).(string)
	role, _ := r.Context().Value(ctxRole).(string)
	if role != "admin" && item.CreatedBy != userID {
		writeErr(w, http.StatusForbidden, "only the uploader or an admin can delete this sound")
		return
	}
	if role == "admin" {
		err = s.store.DeleteSoundpad(id)
	} else {
		err = s.store.DeleteSoundpadForUser(id, userID)
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	_ = os.Remove(filepath.Join(s.store.DataDir, "soundpad", id))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleCreateWebSocketTicket(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(ctxUserID).(string)
	deviceID, _ := r.Context().Value(ctxDeviceID).(string)
	role, _ := r.Context().Value(ctxRole).(string)
	authorization := strings.TrimSpace(r.Header.Get("Authorization"))
	if !strings.HasPrefix(authorization, "Bearer ") {
		writeErr(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	sessionToken := strings.TrimSpace(strings.TrimPrefix(authorization, "Bearer "))
	ticket, expiresAt, err := s.auth.NewWebSocketTicket(userID, deviceID, role, auth.HashString(sessionToken))
	if err != nil {
		if errors.Is(err, auth.ErrWSTicketRateLimited) {
			writeErr(w, http.StatusTooManyRequests, "websocket ticket requested too frequently")
		} else {
			s.log.Warn("create websocket ticket failed", "err", err)
			writeErr(w, http.StatusServiceUnavailable, "websocket ticket capacity unavailable")
		}
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"ticket":     ticket,
		"expires_at": expiresAt.Unix(),
	})
}

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	userID, deviceID, role, ok := s.authenticateWebSocketRequest(r)
	if !ok {
		writeErr(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	s.hub.HandleWS(w, r, userID, deviceID, role)
}

func (s *Server) handleRegisterPushToken(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(ctxUserID).(string)
	deviceID, _ := r.Context().Value(ctxDeviceID).(string)
	var req struct {
		FCMToken string `json:"fcm_token"`
		Platform string `json:"platform"`
	}
	if err := decodeJSONBody(w, r, &req, 16*1024); err != nil || strings.TrimSpace(req.FCMToken) == "" {
		if err != nil {
			writeJSONDecodeError(w, err)
		} else {
			writeErr(w, http.StatusBadRequest, "fcm_token required")
		}
		return
	}
	if err := s.store.UpsertPushToken(deviceID, userID, strings.TrimSpace(req.FCMToken), strings.TrimSpace(req.Platform)); err != nil {
		writeErr(w, http.StatusInternalServerError, "failed to save push token")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleDeletePushToken(w http.ResponseWriter, r *http.Request) {
	deviceID, _ := r.Context().Value(ctxDeviceID).(string)
	_ = s.store.DeletePushToken(deviceID)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminResetTotp(w http.ResponseWriter, r *http.Request) {
	role, _ := r.Context().Value(ctxRole).(string)
	if role != "admin" {
		writeErr(w, http.StatusForbidden, "admin only")
		return
	}
	targetID := r.PathValue("id")
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	num := (uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])) % 1000000
	tempCode := fmt.Sprintf("%06d", num)
	if err := s.store.SetTempTotpCode(targetID, tempCode); err != nil {
		writeErr(w, http.StatusInternalServerError, "failed to reset totp")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"temp_code": tempCode})
}

func (s *Server) handleSetupMyTotp(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(ctxUserID).(string)
	u, err := s.store.GetUserByID(userID)
	if err != nil {
		writeErr(w, http.StatusNotFound, "user not found")
		return
	}
	secret, err := totp.GenerateSecret()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "totp gen failed")
		return
	}
	uri := totp.OtpauthURI("HyperCord", u.Username, secret)
	writeJSON(w, http.StatusOK, map[string]any{
		"totp_secret": secret,
		"otpauth_uri": uri,
	})
}

func (s *Server) handleConfirmMyTotp(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(ctxUserID).(string)
	var req struct {
		Secret string `json:"totp_secret"`
		Code   string `json:"code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Secret == "" || req.Code == "" {
		writeErr(w, http.StatusBadRequest, "totp_secret and code required")
		return
	}
	if !totp.Verify(req.Secret, strings.TrimSpace(req.Code), time.Now()) {
		writeErr(w, http.StatusBadRequest, "invalid totp code")
		return
	}
	if err := s.store.UpdateUserTotpSecret(userID, req.Secret); err != nil {
		writeErr(w, http.StatusInternalServerError, "failed to save totp")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleGetWhiteboard(w http.ResponseWriter, r *http.Request) {
	boardID := strings.TrimSpace(r.URL.Query().Get("board_id"))
	if boardID == "" || len(boardID) > 64 {
		boardID = "default"
	}
	items, err := s.store.ListWhiteboardElements(boardID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	boards, _ := s.store.ListWhiteboardBoards()
	writeJSON(w, http.StatusOK, map[string]any{"elements": items, "boards": boards, "board_id": boardID})
}

func (s *Server) handleListKanban(w http.ResponseWriter, r *http.Request) {
	tasks, err := s.store.ListKanbanTasks()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tasks": tasks})
}

func (s *Server) handleGetKanban(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeErr(w, http.StatusBadRequest, "missing task id")
		return
	}
	task, err := s.store.GetKanbanTask(id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "task not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	writeJSON(w, http.StatusOK, task)
}

func (s *Server) handleCreateKanban(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(ctxUserID).(string)
	var req struct {
		Title       string `json:"title"`
		Description string `json:"description"`
		ColumnID    string `json:"column_id"`
		Priority    string `json:"priority"`
		AssigneeID  string `json:"assignee_id"`
	}
	if err := decodeJSONBody(w, r, &req, 64*1024); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	title := strings.TrimSpace(req.Title)
	if title == "" || len([]rune(title)) > 200 {
		writeErr(w, http.StatusBadRequest, "invalid title")
		return
	}
	desc := strings.TrimSpace(req.Description)
	if len([]rune(desc)) > 8000 {
		writeErr(w, http.StatusBadRequest, "description too long")
		return
	}
	col := req.ColumnID
	if col != "todo" && col != "in_progress" && col != "review" && col != "done" {
		col = "todo"
	}
	prio := req.Priority
	if prio != "low" && prio != "medium" && prio != "high" {
		prio = "medium"
	}
	assigneeID := strings.TrimSpace(req.AssigneeID)
	if ok, err := s.store.ValidateActiveAssignee(assigneeID); err != nil {
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	} else if !ok {
		writeErr(w, http.StatusBadRequest, "invalid assignee_id")
		return
	}
	now := time.Now().Unix()
	t := store.KanbanTask{
		TaskID:      uuid.NewString(),
		Title:       title,
		Description: desc,
		ColumnID:    col,
		Priority:    prio,
		AssigneeID:  assigneeID,
		Position:    int(now % 1000000),
		CreatedBy:   userID,
		UpdatedBy:   userID,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := s.store.CreateKanbanTask(t); err != nil {
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	if afterBytes, err := json.Marshal(t); err == nil {
		_, _ = s.store.RecordKanbanEvent(store.KanbanEvent{
			TaskID:      t.TaskID,
			Action:      "create",
			ActorUserID: userID,
			AfterJSON:   string(afterBytes),
			CreatedAt:   now,
		})
	}
	s.hub.BroadcastEvent("kanban.updated", map[string]any{"action": "create", "task": t}, "")
	writeJSON(w, http.StatusCreated, t)
}

func (s *Server) handleUpdateKanban(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(ctxUserID).(string)
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeErr(w, http.StatusBadRequest, "missing task id")
		return
	}
	before, err := s.store.GetKanbanTask(id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "task not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	cur := before
	var req struct {
		Title       *string `json:"title"`
		Description *string `json:"description"`
		ColumnID    *string `json:"column_id"`
		Priority    *string `json:"priority"`
		AssigneeID  *string `json:"assignee_id"`
		Position    *int    `json:"position"`
	}
	if err := decodeJSONBody(w, r, &req, 64*1024); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	if req.Title != nil {
		title := strings.TrimSpace(*req.Title)
		if title == "" || len([]rune(title)) > 200 {
			writeErr(w, http.StatusBadRequest, "invalid title")
			return
		}
		cur.Title = title
	}
	if req.Description != nil {
		desc := strings.TrimSpace(*req.Description)
		if len([]rune(desc)) > 8000 {
			writeErr(w, http.StatusBadRequest, "description too long")
			return
		}
		cur.Description = desc
	}
	if req.ColumnID != nil {
		col := *req.ColumnID
		if col != "todo" && col != "in_progress" && col != "review" && col != "done" {
			col = "todo"
		}
		cur.ColumnID = col
	}
	if req.Priority != nil {
		prio := *req.Priority
		if prio != "low" && prio != "medium" && prio != "high" {
			prio = "medium"
		}
		cur.Priority = prio
	}
	if req.AssigneeID != nil {
		assigneeID := strings.TrimSpace(*req.AssigneeID)
		if ok, err := s.store.ValidateActiveAssignee(assigneeID); err != nil {
			writeErr(w, http.StatusInternalServerError, "db error")
			return
		} else if !ok {
			writeErr(w, http.StatusBadRequest, "invalid assignee_id")
			return
		}
		cur.AssigneeID = assigneeID
	}
	if req.Position != nil {
		cur.Position = *req.Position
	}
	cur.UpdatedBy = userID
	cur.UpdatedAt = time.Now().Unix()
	if err := s.store.UpdateKanbanTask(cur); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "task not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	if before != cur {
		action := "update"
		if before.ColumnID != cur.ColumnID && before.Title == cur.Title && before.Description == cur.Description && before.Priority == cur.Priority && before.AssigneeID == cur.AssigneeID {
			action = "move"
		} else if before.AssigneeID != cur.AssigneeID && before.Title == cur.Title && before.Description == cur.Description && before.Priority == cur.Priority && before.ColumnID == cur.ColumnID {
			action = "assign"
		}
		beforeBytes, errBefore := json.Marshal(before)
		afterBytes, errAfter := json.Marshal(cur)
		if errBefore == nil && errAfter == nil {
			_, _ = s.store.RecordKanbanEvent(store.KanbanEvent{
				TaskID:      cur.TaskID,
				Action:      action,
				ActorUserID: userID,
				BeforeJSON:  string(beforeBytes),
				AfterJSON:   string(afterBytes),
				CreatedAt:   cur.UpdatedAt,
			})
		}
	}
	s.hub.BroadcastEvent("kanban.updated", map[string]any{"action": "update", "task": cur}, "")
	writeJSON(w, http.StatusOK, cur)
}

func (s *Server) handleDeleteKanban(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(ctxUserID).(string)
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeErr(w, http.StatusBadRequest, "missing task id")
		return
	}
	before, err := s.store.GetKanbanTask(id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "task not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	if err := s.store.DeleteKanbanTask(id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "task not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	if beforeBytes, err := json.Marshal(before); err == nil {
		_, _ = s.store.RecordKanbanEvent(store.KanbanEvent{
			TaskID:      id,
			Action:      "delete",
			ActorUserID: userID,
			BeforeJSON:  string(beforeBytes),
			CreatedAt:   time.Now().Unix(),
		})
	}
	s.hub.BroadcastEvent("kanban.updated", map[string]any{"action": "delete", "task_id": id}, "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleGetMediaState(w http.ResponseWriter, r *http.Request) {
	channelID := strings.TrimSpace(r.URL.Query().Get("channel_id"))
	if channelID == "" {
		channelID = "general"
	}
	if len(channelID) > 128 {
		writeErr(w, http.StatusBadRequest, "invalid channel_id")
		return
	}
	if channelID != "global" {
		userID, _ := r.Context().Value(ctxUserID).(string)
		role, _ := r.Context().Value(ctxRole).(string)
		allowed, err := s.store.CanUserAccessChannel(channelID, userID, role)
		if errors.Is(err, store.ErrNotFound) || (err == nil && !allowed) {
			writeErr(w, http.StatusNotFound, "not found")
			return
		}
		if err != nil {
			s.log.Error("media state channel access check failed", "channel_id", channelID, "err", err)
			writeErr(w, http.StatusInternalServerError, "db error")
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"state": s.hub.GetMediaState(channelID)})
}

const (
	maxSharedMediaBytes             int64 = 25 << 20
	sharedMediaRequestOverhead            = 64 << 10
	maxConcurrentSharedMediaUploads       = 4
)

func (s *Server) handleUploadSharedMedia(w http.ResponseWriter, r *http.Request) {
	channelIDs := r.URL.Query()["channel_id"]
	if len(channelIDs) != 1 {
		writeErr(w, http.StatusBadRequest, "channel_id is required")
		return
	}
	channelID := strings.TrimSpace(channelIDs[0])
	if channelID == "" || len(channelID) > 128 {
		writeErr(w, http.StatusBadRequest, "invalid channel_id")
		return
	}

	userID, _ := r.Context().Value(ctxUserID).(string)
	role, _ := r.Context().Value(ctxRole).(string)
	if channelID != "global" {
		allowed, err := s.store.CanUserAccessChannel(channelID, userID, role)
		if errors.Is(err, store.ErrNotFound) || (err == nil && !allowed) {
			writeErr(w, http.StatusNotFound, "not found")
			return
		}
		if err != nil {
			s.log.Error("shared media upload channel access check failed", "channel_id", channelID, "err", err)
			writeErr(w, http.StatusInternalServerError, "db error")
			return
		}
	}

	select {
	case s.sharedMediaUploadSem <- struct{}{}:
		defer func() { <-s.sharedMediaUploadSem }()
	default:
		w.Header().Set("Retry-After", "2")
		writeErr(w, http.StatusTooManyRequests, "too many concurrent media uploads")
		return
	}

	if r.ContentLength > maxSharedMediaBytes+sharedMediaRequestOverhead {
		writeErr(w, http.StatusRequestEntityTooLarge, "media file too large")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxSharedMediaBytes+sharedMediaRequestOverhead)
	parseErr := r.ParseMultipartForm(1 << 20)
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	if parseErr != nil {
		var maxErr *http.MaxBytesError
		if errors.As(parseErr, &maxErr) {
			writeErr(w, http.StatusRequestEntityTooLarge, "media file too large")
		} else {
			writeErr(w, http.StatusBadRequest, "invalid multipart form")
		}
		return
	}

	file, header, err := r.FormFile("file")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "missing file")
		return
	}
	defer file.Close()

	ext := strings.ToLower(filepath.Ext(header.Filename))
	switch ext {
	case ".mp3", ".ogg", ".wav", ".m4a", ".aac", ".opus", ".flac", ".mp4", ".webm":
	default:
		writeErr(w, http.StatusBadRequest, "unsupported media format")
		return
	}
	if header.Size > maxSharedMediaBytes {
		writeErr(w, http.StatusRequestEntityTooLarge, "media file too large")
		return
	}

	dir := filepath.Join(s.cfg.DataDir, "shared_media")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		s.log.Error("create shared media directory failed", "err", err)
		writeErr(w, http.StatusInternalServerError, "storage error")
		return
	}
	mediaID := uuid.NewString() + ext
	dstPath := filepath.Join(dir, mediaID)
	dst, err := os.OpenFile(dstPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		s.log.Error("create shared media file failed", "err", err)
		writeErr(w, http.StatusInternalServerError, "storage error")
		return
	}
	written, copyErr := io.Copy(dst, io.LimitReader(file, maxSharedMediaBytes+1))
	syncErr := dst.Sync()
	closeErr := dst.Close()
	if copyErr != nil || syncErr != nil || closeErr != nil {
		_ = os.Remove(dstPath)
		s.log.Error("write shared media file failed", "copy_err", copyErr, "sync_err", syncErr, "close_err", closeErr)
		writeErr(w, http.StatusInternalServerError, "storage error")
		return
	}
	if written == 0 {
		_ = os.Remove(dstPath)
		writeErr(w, http.StatusBadRequest, "empty media file")
		return
	}
	if written > maxSharedMediaBytes {
		_ = os.Remove(dstPath)
		writeErr(w, http.StatusRequestEntityTooLarge, "media file too large")
		return
	}

	now := time.Now()
	ttlDays := s.cfg.FileTTLDays
	if ttlDays <= 0 || ttlDays > 3650 {
		ttlDays = 30
	}
	media := store.SharedMedia{
		MediaID: mediaID, ChannelID: channelID, UploaderUserID: userID,
		Size: written, CreatedAt: now.Unix(),
		ExpiresAt: now.Add(time.Duration(ttlDays) * 24 * time.Hour).Unix(),
	}
	if err := s.store.CreateSharedMediaWithinQuota(media, s.cfg.StorageQuotaBytes,
		store.DefaultSharedMediaQuotaPerUser, store.DefaultMaxSharedMediaItemsPerUser); err != nil {
		_ = os.Remove(dstPath)
		if errors.Is(err, store.ErrUploadLimitReached) {
			writeErr(w, http.StatusTooManyRequests, "shared media item limit reached")
			return
		}
		if errors.Is(err, store.ErrQuotaExceeded) {
			writeErr(w, http.StatusInsufficientStorage, "storage quota exceeded")
			return
		}
		s.log.Error("register shared media failed", "media_id", mediaID, "err", err)
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}

	title := strings.ToValidUTF8(strings.TrimSpace(header.Filename), "")
	if title == "" {
		title = mediaID
	}
	if runes := []rune(title); len(runes) > 255 {
		title = string(runes[:255])
	}
	writeJSON(w, http.StatusCreated, map[string]any{"id": mediaID, "url": "/api/media/" + mediaID, "title": title})
}

func validSharedMediaID(mediaID string) bool {
	if len(mediaID) < 40 || len(mediaID) > 48 {
		return false
	}
	ext := strings.ToLower(filepath.Ext(mediaID))
	switch ext {
	case ".mp3", ".ogg", ".wav", ".m4a", ".aac", ".opus", ".flac", ".mp4", ".webm":
	default:
		return false
	}
	if filepath.Ext(mediaID) != ext {
		return false
	}
	base := strings.TrimSuffix(mediaID, ext)
	parsed, err := uuid.Parse(base)
	return err == nil && parsed.String() == base
}

func sharedMediaContentType(mediaID string) string {
	switch strings.ToLower(filepath.Ext(mediaID)) {
	case ".mp3":
		return "audio/mpeg"
	case ".ogg", ".opus":
		return "audio/ogg"
	case ".wav":
		return "audio/wav"
	case ".m4a":
		return "audio/mp4"
	case ".aac":
		return "audio/aac"
	case ".flac":
		return "audio/flac"
	case ".mp4":
		return "video/mp4"
	case ".webm":
		return "video/webm"
	default:
		return "application/octet-stream"
	}
}

func (s *Server) handleDownloadSharedMedia(w http.ResponseWriter, r *http.Request) {
	mediaID := r.PathValue("id")
	if !validSharedMediaID(mediaID) {
		writeErr(w, http.StatusNotFound, "not found")
		return
	}
	media, err := s.store.GetSharedMedia(mediaID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && media.ExpiresAt <= time.Now().Unix()) {
		writeErr(w, http.StatusNotFound, "not found")
		return
	}
	if err != nil {
		s.log.Error("shared media metadata lookup failed", "media_id", mediaID, "err", err)
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}

	if media.ChannelID != "global" {
		userID, _ := r.Context().Value(ctxUserID).(string)
		role, _ := r.Context().Value(ctxRole).(string)
		allowed, err := s.store.CanUserAccessChannel(media.ChannelID, userID, role)
		if errors.Is(err, store.ErrNotFound) || (err == nil && !allowed) {
			writeErr(w, http.StatusNotFound, "not found")
			return
		}
		if err != nil {
			s.log.Error("shared media download channel access check failed", "media_id", mediaID, "channel_id", media.ChannelID, "err", err)
			writeErr(w, http.StatusInternalServerError, "db error")
			return
		}
	}

	filePath := filepath.Join(s.cfg.DataDir, "shared_media", mediaID)
	file, err := os.Open(filePath)
	if err != nil {
		if os.IsNotExist(err) {
			writeErr(w, http.StatusNotFound, "not found")
		} else {
			s.log.Error("open shared media failed", "media_id", mediaID, "err", err)
			writeErr(w, http.StatusInternalServerError, "storage error")
		}
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != media.Size {
		s.log.Error("shared media file integrity check failed", "media_id", mediaID, "expected_size", media.Size, "err", err)
		writeErr(w, http.StatusInternalServerError, "storage integrity error")
		return
	}

	w.Header().Set("Content-Type", sharedMediaContentType(mediaID))
	w.Header().Set("Content-Disposition", "inline")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, mediaID, info.ModTime(), file)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func decodeJSONBody(w http.ResponseWriter, r *http.Request, dst any, maxBytes int64) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	decoder := json.NewDecoder(r.Body)
	if err := decoder.Decode(dst); err != nil {
		return err
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		if err == nil {
			return errors.New("multiple JSON values")
		}
		return err
	}
	return nil
}

func writeJSONDecodeError(w http.ResponseWriter, err error) {
	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) {
		writeErr(w, http.StatusRequestEntityTooLarge, "request body too large")
		return
	}
	writeErr(w, http.StatusBadRequest, "invalid json")
}

func decodeB64(s string) ([]byte, error) {
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err == nil {
		return b, nil
	}
	return base64.StdEncoding.DecodeString(s)
}

func abs64(n int64) int64 {
	if n < 0 {
		return -n
	}
	return n
}

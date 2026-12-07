package api

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"hypercord/server/internal/auth"
	"hypercord/server/internal/config"
	"hypercord/server/internal/kanban"
	"hypercord/server/internal/mcp"
	"hypercord/server/internal/modules"
	"hypercord/server/internal/store"
	"hypercord/server/internal/ws"

	"github.com/pion/webrtc/v4"
)

// BuildVersion is overridden at build time via -ldflags "-X hypercord/server/internal/api.BuildVersion=..."
var BuildVersion = "2.0.0"

type Server struct {
	cfg                  config.Config
	store                *store.Store
	auth                 *auth.Manager
	hub                  *ws.Hub
	kanban               *kanban.Service
	mcp                  *mcp.Server
	modules              *modules.Registry
	log                  *slog.Logger
	externalFetchSem     chan struct{}
	captchaHTTPClient    *http.Client
	captchaVerifyURL     string
	sharedMediaUploadSem chan struct{}
	sshCache             sshMetricsCache
	versionOnce          sync.Once
	resolvedVersion      string
}

func NewServer(cfg config.Config, st *store.Store, am *auth.Manager, hub *ws.Hub, log *slog.Logger) *Server {
	s := &Server{
		cfg: cfg, store: st, auth: am, hub: hub, log: log,
		externalFetchSem:     make(chan struct{}, 16),
		captchaHTTPClient:    turnstileHTTPClient(),
		captchaVerifyURL:     turnstileSiteverifyURL,
		sharedMediaUploadSem: make(chan struct{}, maxConcurrentSharedMediaUploads),
	}
	s.kanban = kanban.NewService(st, func(eventType string, payload map[string]any) {
		if s.hub != nil {
			s.hub.BroadcastEvent(eventType, payload, "")
		}
	}, nil)
	s.mcp = mcp.NewServer(cfg, st, am, hub, log, s.originAllowed)
	s.mcp.SetKanbanService(s.kanban)
	s.initModules()
	s.configureSFUICE()
	return s
}

func (s *Server) buildSFUICEServers() []webrtc.ICEServer {
	turnHost := strings.TrimSpace(s.cfg.SFUTurnHost)
	if turnHost == "" {
		turnHost = strings.TrimSpace(s.cfg.TurnHost)
	}
	isLocalHost := turnHost == "" || turnHost == "localhost" || turnHost == "127.0.0.1"
	if isLocalHost {
		return []webrtc.ICEServer{
			{URLs: []string{"stun:stun.l.google.com:19302"}},
		}
	}
	servers := []webrtc.ICEServer{
		{URLs: []string{"stun:stun.l.google.com:19302", fmt.Sprintf("stun:%s:%d", turnHost, s.cfg.TurnPort)}},
	}
	if s.cfg.TurnSecret != "" {
		ttlHours := s.cfg.TurnTTLHours
		if ttlHours <= 0 {
			ttlHours = 12
		}
		exp := time.Now().Add(time.Duration(ttlHours) * time.Hour).Unix()
		username := fmt.Sprintf("%d:sfu", exp)
		mac := hmac.New(sha1.New, []byte(s.cfg.TurnSecret))
		mac.Write([]byte(username))
		credential := base64.StdEncoding.EncodeToString(mac.Sum(nil))
		// Separate UDP and TCP TURN entries so Pion attempts both transports independently.
		servers = append(servers,
			webrtc.ICEServer{
				URLs:           []string{fmt.Sprintf("turn:%s:%d?transport=udp", turnHost, s.cfg.TurnPort)},
				Username:       username,
				Credential:     credential,
				CredentialType: webrtc.ICECredentialTypePassword,
			},
			webrtc.ICEServer{
				URLs:           []string{fmt.Sprintf("turn:%s:%d?transport=tcp", turnHost, s.cfg.TurnPort)},
				Username:       username,
				Credential:     credential,
				CredentialType: webrtc.ICECredentialTypePassword,
			},
		)
		if s.cfg.TurnTLSPort > 0 {
			servers = append(servers, webrtc.ICEServer{
				URLs:           []string{fmt.Sprintf("turns:%s:%d?transport=tcp", turnHost, s.cfg.TurnTLSPort)},
				Username:       username,
				Credential:     credential,
				CredentialType: webrtc.ICECredentialTypePassword,
			})
		}
	}
	return servers
}

func (s *Server) configureSFUICE() {
	if s.hub == nil {
		return
	}
	s.hub.SetSFUICEServersProvider(s.buildSFUICEServers)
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
	mux.HandleFunc("GET /api/messages/files", s.requireAuth(s.handleListFileMessages))
	mux.HandleFunc("GET /api/link-preview", s.requireAuth(s.handleLinkPreview))
	mux.HandleFunc("GET /api/giphy", s.requireAuth(s.handleGiphy))

	mux.HandleFunc("GET /api/devices", s.requireAuth(s.handleListDevices))
	mux.HandleFunc("DELETE /api/devices/{id}", s.requireAuth(s.handleDeleteDevice))

	mux.HandleFunc("GET /api/channels", s.requireAuth(s.handleListChannels))
	mux.HandleFunc("POST /api/channels", s.requireAuth(s.handleCreateChannel))
	mux.HandleFunc("POST /api/channels/dm", s.requireAuth(s.handleCreateDMChannel))
	mux.HandleFunc("PATCH /api/channels/{id}", s.requireAuth(s.handleUpdateChannel))
	mux.HandleFunc("DELETE /api/channels/{id}", s.requireAuth(s.handleDeleteChannel))
	mux.HandleFunc("GET /api/voice/rooms", s.requireAuth(s.handleListVoiceRooms))

	// Modular Architecture Core <-> Modules API (v2.0)
	mux.HandleFunc("GET /api/modules", s.requireAuth(s.handleListModules))
	mux.HandleFunc("POST /api/modules", s.requireAuth(s.handleInstallModule))
	mux.HandleFunc("GET /api/modules/{id}", s.requireAuth(s.handleGetModule))
	mux.HandleFunc("GET /api/modules/{id}/admin", s.requireAuth(s.handleGetModuleAdmin))
	mux.HandleFunc("GET /api/modules/{id}/secrets", s.requireAuth(s.handleGetModuleSecrets))
	mux.HandleFunc("PUT /api/modules/{id}/secrets/{key}", s.requireAuth(s.handleSetModuleSecret))
	mux.HandleFunc("DELETE /api/modules/{id}/secrets/{key}", s.requireAuth(s.handleDeleteModuleSecret))
	mux.HandleFunc("PUT /api/modules/{id}", s.requireAuth(s.handleUpdateModule))
	mux.HandleFunc("PATCH /api/modules/{id}/state", s.requireAuth(s.handleSetModuleState))
	mux.HandleFunc("PUT /api/modules/{id}/settings", s.requireAuth(s.handleUpdateModuleSettings))
	mux.HandleFunc("DELETE /api/modules/{id}", s.requireAuth(s.handleUninstallModule))
	mux.HandleFunc("GET /api/modules/{id}/kv", s.requireAuth(s.handleListModuleKV))
	mux.HandleFunc("GET /api/modules/{id}/kv/{key}", s.requireAuth(s.handleGetModuleKV))
	mux.HandleFunc("PUT /api/modules/{id}/kv/{key}", s.requireAuth(s.handleSetModuleKV))
	mux.HandleFunc("DELETE /api/modules/{id}/kv/{key}", s.requireAuth(s.handleDeleteModuleKV))
	mux.HandleFunc("POST /api/modules/{id}/actions/{action}", s.requireAuth(s.handleInvokeModuleAction))
	mux.HandleFunc("GET /api/modules/events", s.requireAuth(s.handleListModuleEvents))
	mux.HandleFunc("GET /api/modules/{id}/events", s.requireAuth(s.handleListModuleEvents))
	mux.HandleFunc("POST /api/modules/{id}/events", s.requireAuth(s.handleEmitModuleEvent))
	mux.HandleFunc("POST /api/admin/users/{id}/reset-totp", s.requireAuth(s.handleAdminResetTotp))
	mux.HandleFunc("POST /api/users/me/totp/setup", s.requireAuth(s.handleSetupMyTotp))
	mux.HandleFunc("POST /api/users/me/totp/confirm", s.requireAuth(s.handleConfirmMyTotp))

	mux.HandleFunc("GET /api/files", s.requireAuth(s.handleListFiles))
	mux.HandleFunc("DELETE /api/files", s.requireAuth(s.handleDeleteAllFiles))
	mux.HandleFunc("POST /api/files", s.requireAuth(s.handleCreateUpload))
	mux.HandleFunc("GET /api/files/{upload_id}/status", s.requireAuth(s.handleUploadStatus))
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
	mux.HandleFunc("GET /api/whiteboard", s.requireAuth(s.requireModuleEnabled(modules.BuiltinWhiteboardID, s.handleGetWhiteboard)))
	mux.HandleFunc("GET /api/kanban", s.requireAuth(s.requireModuleEnabled(modules.BuiltinKanbanID, s.handleListKanban)))
	mux.HandleFunc("GET /api/kanban/{id}", s.requireAuth(s.requireModuleEnabled(modules.BuiltinKanbanID, s.handleGetKanban)))
	mux.HandleFunc("POST /api/kanban", s.requireAuth(s.requireModuleEnabled(modules.BuiltinKanbanID, s.handleCreateKanban)))
	mux.HandleFunc("PATCH /api/kanban/{id}", s.requireAuth(s.requireModuleEnabled(modules.BuiltinKanbanID, s.handleUpdateKanban)))
	mux.HandleFunc("DELETE /api/kanban/{id}", s.requireAuth(s.requireModuleEnabled(modules.BuiltinKanbanID, s.handleDeleteKanban)))
	mux.HandleFunc("GET /api/kanban/{id}/comments", s.requireAuth(s.requireModuleEnabled(modules.BuiltinKanbanID, s.handleListKanbanComments)))
	mux.HandleFunc("POST /api/kanban/{id}/comments", s.requireAuth(s.requireModuleEnabled(modules.BuiltinKanbanID, s.handleCreateKanbanComment)))
	mux.HandleFunc("DELETE /api/kanban/{id}/comments/{comment_id}", s.requireAuth(s.requireModuleEnabled(modules.BuiltinKanbanID, s.handleDeleteKanbanComment)))
	mux.HandleFunc("GET /api/messages/{id}/poll-votes", s.requireAuth(s.handleListPollVotes))
	mux.HandleFunc("POST /api/messages/{id}/poll-votes", s.requireAuth(s.handleTogglePollVote))
	mux.HandleFunc("GET /api/admin/mcp-keys", s.requireAuth(s.requireModuleEnabled(modules.BuiltinMCPID, s.handleListMCPKeys)))
	mux.HandleFunc("POST /api/admin/mcp-keys", s.requireAuth(s.requireModuleEnabled(modules.BuiltinMCPID, s.handleCreateMCPKey)))
	mux.HandleFunc("POST /api/admin/mcp-keys/{id}/room-keys", s.requireAuth(s.requireModuleEnabled(modules.BuiltinMCPID, s.handleGrantMCPKeyRoomKeys)))
	mux.HandleFunc("DELETE /api/admin/mcp-keys/{id}", s.requireAuth(s.requireModuleEnabled(modules.BuiltinMCPID, s.handleRevokeMCPKey)))
	mux.HandleFunc("POST /api/mcp/ws-ticket", s.requireModuleEnabled(modules.BuiltinMCPID, s.handleCreateMCPWebSocketTicket))
	mux.HandleFunc("GET /api/admin/audit-logs", s.requireAuth(s.handleListAuditLogs))
	mux.HandleFunc("GET /api/admin/metrics/prometheus", s.requireAuth(s.handlePrometheusMetrics))
	mux.HandleFunc("GET /api/users/me/totp/recovery-codes", s.requireAuth(s.handleGetTOTPRecoveryCodesStatus))
	mux.HandleFunc("POST /api/users/me/totp/recovery-codes", s.requireAuth(s.handleGenerateTOTPRecoveryCodes))
	mux.HandleFunc("PUT /api/users/me/pqc-key", s.requireAuth(s.handleSetMyPQCKey))
	mux.HandleFunc("POST /api/auth/passkeys/register/begin", s.requireAuth(s.handlePasskeyRegisterBegin))
	mux.HandleFunc("POST /api/auth/passkeys/register/finish", s.requireAuth(s.handlePasskeyRegisterFinish))
	mux.HandleFunc("GET /api/auth/passkeys", s.requireAuth(s.handleListPasskeys))
	mux.HandleFunc("DELETE /api/auth/passkeys/{id}", s.requireAuth(s.handleDeletePasskey))
	mux.HandleFunc("POST /api/auth/passkeys/login/begin", s.handlePasskeyLoginBegin)
	mux.HandleFunc("POST /api/auth/passkeys/login/finish", s.handlePasskeyLoginFinish)
	mux.HandleFunc("GET /api/bots", s.requireAuth(s.requireModuleEnabled(modules.BuiltinMCPID, s.handleListBots)))
	mux.HandleFunc("POST /api/bots", s.requireAuth(s.requireModuleEnabled(modules.BuiltinMCPID, s.handleCreateBot)))
	mux.HandleFunc("GET /api/bots/{id}", s.requireAuth(s.requireModuleEnabled(modules.BuiltinMCPID, s.handleGetBot)))
	mux.HandleFunc("PATCH /api/bots/{id}", s.requireAuth(s.requireModuleEnabled(modules.BuiltinMCPID, s.handleUpdateBot)))
	mux.HandleFunc("POST /api/bots/{id}/rotate-key", s.requireAuth(s.requireModuleEnabled(modules.BuiltinMCPID, s.handleRotateBotKey)))
	mux.HandleFunc("DELETE /api/bots/{id}", s.requireAuth(s.requireModuleEnabled(modules.BuiltinMCPID, s.handleDeleteBot)))
	mux.HandleFunc("POST /mcp", s.requireModuleEnabled(modules.BuiltinMCPID, s.mcp.ServeHTTP))
	mux.HandleFunc("GET /mcp", s.requireModuleEnabled(modules.BuiltinMCPID, s.mcp.ServeHTTP))
	mux.HandleFunc("DELETE /mcp", s.requireModuleEnabled(modules.BuiltinMCPID, s.mcp.ServeHTTP))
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
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/mcp" {
			// API responses may contain session credentials, encrypted key bundles,
			// push metadata, or private account information.
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Pragma", "no-cache")
		} else if r.URL.Path != "/ws" {
			w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'wasm-unsafe-eval' 'unsafe-inline' https://challenges.cloudflare.com; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob: https:; media-src 'self' data: blob: https:; connect-src 'self' wss: https:; frame-src 'self' https://challenges.cloudflare.com https://www.youtube-nocookie.com https://www.youtube.com; worker-src 'self' blob:; object-src 'none'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'")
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

func (s *Server) authenticateWebSocketRequest(r *http.Request) (string, string, string, ws.ClientOptions, bool) {
	// Long-lived session tokens are never accepted in WebSocket URLs. A short-
	// lived, single-use ticket is issued over authenticated HTTPS instead.
	ticket, ok := s.auth.ConsumeWebSocketTicket(strings.TrimSpace(r.URL.Query().Get("ticket")))
	if !ok {
		return "", "", "", ws.ClientOptions{}, false
	}
	now := time.Now().Unix()
	if ticket.MCPKeyID != "" {
		if s.modules != nil && !s.modules.IsEnabled(modules.BuiltinMCPID) {
			return "", "", "", ws.ClientOptions{}, false
		}
		if ticket.MCPKeyID != "bootstrap" {
			k, err := s.store.GetMCPAPIKeyByID(ticket.MCPKeyID)
			if err != nil || k.RevokedAt != nil || (k.ExpiresAt != nil && *k.ExpiresAt <= now) {
				return "", "", "", ws.ClientOptions{}, false
			}
			if k.BotID != "" {
				bot, err := s.store.GetBot(k.BotID)
				if err != nil || !bot.Enabled {
					return "", "", "", ws.ClientOptions{}, false
				}
			}
		}
		user, err := s.store.GetUserByID(ticket.UserID)
		if err != nil || user.Disabled {
			return "", "", "", ws.ClientOptions{}, false
		}
		opts := ws.ClientOptions{
			MCPKeyID:        ticket.MCPKeyID,
			AllowedChannels: ticket.AllowedChannels,
			Scopes:          ticket.Scopes,
		}
		return ticket.UserID, ticket.DeviceID, user.Role, opts, true
	}
	userID, deviceID, err := s.store.ValidateSession(ticket.SessionTokenHash, now)
	if err != nil || userID != ticket.UserID || deviceID != ticket.DeviceID {
		return "", "", "", ws.ClientOptions{}, false
	}
	user, err := s.store.GetUserByID(userID)
	if err != nil || user.Disabled {
		return "", "", "", ws.ClientOptions{}, false
	}
	return userID, deviceID, user.Role, ws.ClientOptions{}, true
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

func (s *Server) serverVersion() string {
	s.versionOnce.Do(func() {
		if v := strings.TrimSpace(s.cfg.AppVersion); v != "" {
			s.resolvedVersion = strings.TrimPrefix(v, "v")
			return
		}
		for _, cand := range []string{"/app/VERSION", "./VERSION", "../VERSION"} {
			if b, err := os.ReadFile(cand); err == nil {
				if v := strings.TrimSpace(string(b)); v != "" {
					s.resolvedVersion = strings.TrimPrefix(v, "v")
					return
				}
			}
		}
		s.resolvedVersion = strings.TrimPrefix(strings.TrimSpace(BuildVersion), "v")
	})
	return s.resolvedVersion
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
		"version":     s.serverVersion(),
	})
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

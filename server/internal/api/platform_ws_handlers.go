package api

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/google/uuid"

	"hypercord/server/internal/auth"
	"hypercord/server/internal/e2ee"
	"hypercord/server/internal/modules"
	"hypercord/server/internal/store"
)

func (s *Server) handleTurn(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(ctxUserID).(string)
	isLocalHost := s.cfg.TurnHost == "" || s.cfg.TurnHost == "localhost" || s.cfg.TurnHost == "127.0.0.1"
	if s.cfg.TurnSecret == "" || isLocalHost {
		writeJSON(w, http.StatusOK, map[string]any{
			"uris": []string{"stun:stun.l.google.com:19302", "stun:stun1.l.google.com:19302"},
		})
		return
	}
	ttlHours := s.cfg.TurnTTLHours
	if ttlHours <= 0 {
		ttlHours = 12
	}
	exp := time.Now().Add(time.Duration(ttlHours) * time.Hour).Unix()
	username := fmt.Sprintf("%d:%s", exp, userID)
	mac := hmac.New(sha1.New, []byte(s.cfg.TurnSecret))
	mac.Write([]byte(username))
	credential := base64.StdEncoding.EncodeToString(mac.Sum(nil))
	uris := []string{
		"stun:stun.l.google.com:19302",
		fmt.Sprintf("stun:%s:%d", s.cfg.TurnHost, s.cfg.TurnPort),
		fmt.Sprintf("turn:%s:%d?transport=udp", s.cfg.TurnHost, s.cfg.TurnPort),
		fmt.Sprintf("turn:%s:%d?transport=tcp", s.cfg.TurnHost, s.cfg.TurnPort),
	}
	if s.cfg.TurnTLSPort > 0 {
		uris = append(uris, fmt.Sprintf("turns:%s:%d?transport=tcp", s.cfg.TurnHost, s.cfg.TurnTLSPort))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"username":   username,
		"credential": credential,
		"ttl":        ttlHours * 3600,
		"uris":       uris,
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
	ram := readHostRAMMetrics()
	loadHigh := goroutines > 500 || allocMB > 512 || (ram.Available && ram.Percent >= 90)
	sshStats := s.getSSHFailureMetrics()
	usedBytes, _ := s.store.TotalStoredBytesAt(time.Now().Unix())
	botCount, _ := s.store.BotCount()
	mcpKeys, _ := s.store.ListMCPAPIKeys("", true)
	activeMCPKeys := 0
	nowUnix := time.Now().Unix()
	for _, k := range mcpKeys {
		if k.RevokedAt == nil && (k.ExpiresAt == nil || *k.ExpiresAt > nowUnix) {
			activeMCPKeys++
		}
	}
	sfuStats := s.hub.SFUMetrics()
	tamagotchiEnabled := s.modules == nil || s.modules.IsEnabled("builtin.tamagotchi")
	writeJSON(w, http.StatusOK, map[string]any{
		"version":                s.serverVersion(),
		"uptime_sec":             int64(time.Since(serverStartedAt).Seconds()),
		"goroutines":             goroutines,
		"num_cpu":                runtime.NumCPU(),
		"alloc_mb":               float64(int(allocMB*10)) / 10,
		"sys_mb":                 float64(int(sysMB*10)) / 10,
		"ram_available":          ram.Available,
		"ram_used_mb":            ram.UsedMB,
		"ram_total_mb":           ram.TotalMB,
		"ram_percent":            ram.Percent,
		"ws_clients":             wsClients,
		"db_messages":            msgCount,
		"legacy_bundle_accounts": legacyBundles,
		"load_high":              loadHigh,
		"ssh_failed_since_boot":  sshStats.SinceBoot,
		"ssh_failed_total":       sshStats.Total,
		"ssh_log_available":      sshStats.Available,
		"storage_used_bytes":     usedBytes,
		"storage_quota_bytes":    s.cfg.StorageQuotaBytes,
		"fips140_enabled":        e2ee.FIPS140Enabled(),
		"active_bots":            botCount,
		"active_mcp_keys":        activeMCPKeys,
		"sfu_rooms":              sfuStats.ActiveRooms,
		"sfu_peers":              sfuStats.ActivePeers,
		"sfu_forwarded_packets":  sfuStats.ForwardedPackets,
		"tamagotchi_enabled":     tamagotchiEnabled,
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
	ram := readHostRAMMetrics()
	loadHigh := goroutines > 500 || allocMB > 512 || (ram.Available && ram.Percent >= 90)
	sshStats := s.getSSHFailureMetrics()
	sfuStats := s.hub.SFUMetrics()
	tamagotchiEnabled := s.modules == nil || s.modules.IsEnabled("builtin.tamagotchi")
	writeJSON(w, http.StatusOK, map[string]any{
		"version":               s.serverVersion(),
		"uptime_sec":            int64(time.Since(serverStartedAt).Seconds()),
		"goroutines":            goroutines,
		"num_cpu":               runtime.NumCPU(),
		"alloc_mb":              float64(int(allocMB*10)) / 10,
		"sys_mb":                float64(int(sysMB*10)) / 10,
		"ram_available":         ram.Available,
		"ram_used_mb":           ram.UsedMB,
		"ram_total_mb":          ram.TotalMB,
		"ram_percent":           ram.Percent,
		"ws_clients":            wsClients,
		"db_messages":           msgCount,
		"load_high":             loadHigh,
		"ssh_failed_since_boot": sshStats.SinceBoot,
		"ssh_failed_total":      sshStats.Total,
		"ssh_log_available":     sshStats.Available,
		"fips140_enabled":       e2ee.FIPS140Enabled(),
		"sfu_rooms":             sfuStats.ActiveRooms,
		"sfu_peers":             sfuStats.ActivePeers,
		"tamagotchi_enabled":    tamagotchiEnabled,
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
	if _, perms, ok := s.currentUserPermissions(r); !ok || !perms.CanTriggerFX {
		writeErr(w, http.StatusForbidden, "permission denied: can_trigger_fx")
		return
	}
	if s.modules != nil {
		if st, err := s.modules.Get(modules.PluginSoundpadID); err == nil {
			if allow, ok := st.Settings["allow_custom_uploads"].(bool); ok && !allow {
				writeErr(w, http.StatusForbidden, "soundpad uploads disabled by admin")
				return
			}
		}
	}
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
	sessionHash := auth.HashString(sessionToken)
	ticket, expiresAt, err := s.auth.NewWebSocketTicket(userID, deviceID, role, sessionHash, func() error {
		if sessionToken == "" || userID == "" || deviceID == "" {
			return auth.ErrWSTicketUnauthorized
		}
		actualUser, actualDevice, err := s.store.ValidateSession(sessionHash, time.Now().Unix())
		if errors.Is(err, store.ErrNotFound) {
			return auth.ErrWSTicketUnauthorized
		}
		if err != nil {
			return err
		}
		if actualUser != userID || actualDevice != deviceID {
			return auth.ErrWSTicketUnauthorized
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, auth.ErrWSTicketUnauthorized) {
			writeErr(w, http.StatusUnauthorized, "unauthorized")
		} else if errors.Is(err, auth.ErrWSTicketRateLimited) {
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
	userID, deviceID, role, opts, ok := s.authenticateWebSocketRequest(r)
	if !ok {
		writeErr(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	s.hub.HandleWSWithOptions(w, r, userID, deviceID, role, opts)
}

func (s *Server) handleRegisterPushToken(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(ctxUserID).(string)
	deviceID, _ := r.Context().Value(ctxDeviceID).(string)
	var req struct {
		FCMToken       string `json:"fcm_token"`
		Platform       string `json:"platform"`
		InstallationID string `json:"installation_id"`
	}
	if err := decodeJSONBody(w, r, &req, 16*1024); err != nil || strings.TrimSpace(req.FCMToken) == "" {
		if err != nil {
			writeJSONDecodeError(w, err)
		} else {
			writeErr(w, http.StatusBadRequest, "fcm_token required")
		}
		return
	}
	fcmToken := strings.TrimSpace(req.FCMToken)
	if len(fcmToken) > 4096 {
		writeErr(w, http.StatusBadRequest, "fcm_token too long")
		return
	}
	platform := strings.ToLower(strings.TrimSpace(req.Platform))
	if platform == "" {
		platform = "android"
	}
	switch platform {
	case "android", "web", "ios":
	default:
		writeErr(w, http.StatusBadRequest, "unsupported push platform")
		return
	}
	instID := strings.TrimSpace(req.InstallationID)
	if len(instID) > 128 {
		writeErr(w, http.StatusBadRequest, "invalid installation_id")
		return
	}
	if err := s.store.UpsertPushTokenWithInstallation(deviceID, userID, fcmToken, platform, instID); err != nil {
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

package api

import (
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"time"

	"hypercord/server/internal/auth"
	"hypercord/server/internal/mcp"
	"hypercord/server/internal/store"
)

func (s *Server) handleListMCPKeys(w http.ResponseWriter, r *http.Request) {
	role, _ := r.Context().Value(ctxRole).(string)
	if role != "admin" {
		writeErr(w, http.StatusForbidden, "admin only")
		return
	}
	userID, _ := r.Context().Value(ctxUserID).(string)
	keys, err := s.store.ListMCPAPIKeys(userID, true)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"keys": keys})
}

func (s *Server) handleCreateMCPKey(w http.ResponseWriter, r *http.Request) {
	role, _ := r.Context().Value(ctxRole).(string)
	if role != "admin" {
		writeErr(w, http.StatusForbidden, "admin only")
		return
	}
	adminUserID, _ := r.Context().Value(ctxUserID).(string)
	var req struct {
		Name            string   `json:"name"`
		OwnerUserID     string   `json:"owner_user_id"`
		Scopes          []string `json:"scopes"`
		Preset          string   `json:"preset"`
		AllowedChannels []string `json:"allowed_channels"`
		ExpiresInHours  *int     `json:"expires_in_hours"`
		E2EEPubkey      string   `json:"e2ee_pubkey"`
	}
	if err := decodeJSONBody(w, r, &req, 64*1024); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	expHours := 0
	if req.ExpiresInHours != nil {
		if *req.ExpiresInHours < 1 || *req.ExpiresInHours > mcp.MaxMCPKeyExpiryHours {
			writeErr(w, http.StatusBadRequest, "expires_in_hours must be between 1 and 87600")
			return
		}
		expHours = *req.ExpiresInHours
	}
	ownerID := strings.TrimSpace(req.OwnerUserID)
	if ownerID == "" {
		ownerID = adminUserID
	}
	k, rawKey, err := s.mcp.CreateMCPKeyForUserWithE2EE(adminUserID, ownerID, req.Name, req.Scopes, req.Preset, req.AllowedChannels, expHours, req.E2EEPubkey)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrNotFound):
			writeErr(w, http.StatusNotFound, "owner user not found")
		default:
			writeErr(w, http.StatusBadRequest, err.Error())
		}
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"key":     k,
		"api_key": rawKey,
	})
}

func (s *Server) handleGrantMCPKeyRoomKeys(w http.ResponseWriter, r *http.Request) {
	role, _ := r.Context().Value(ctxRole).(string)
	if role != "admin" {
		writeErr(w, http.StatusForbidden, "admin only")
		return
	}
	adminUserID, _ := r.Context().Value(ctxUserID).(string)
	keyID := strings.TrimSpace(r.PathValue("id"))
	if keyID == "" {
		writeErr(w, http.StatusBadRequest, "missing key id")
		return
	}
	var req struct {
		Keys []struct {
			Epoch            int    `json:"epoch"`
			EncryptedRoomKey string `json:"encrypted_room_key"`
		} `json:"keys"`
	}
	if err := decodeJSONBody(w, r, &req, 256*1024); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	if len(req.Keys) == 0 || len(req.Keys) > 1000 {
		writeErr(w, http.StatusBadRequest, "keys array is required")
		return
	}
	existingKey, err := s.store.GetMCPAPIKeyByID(keyID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "key not found")
		} else {
			writeErr(w, http.StatusInternalServerError, "db error")
		}
		return
	}
	if existingKey.RevokedAt != nil || (existingKey.ExpiresAt != nil && *existingKey.ExpiresAt <= time.Now().Unix()) {
		writeErr(w, http.StatusConflict, "key is revoked or expired")
		return
	}
	if existingKey.BotID != "" {
		writeErr(w, http.StatusBadRequest, "use bot room key grant flow for bot accounts")
		return
	}
	if len(existingKey.E2EEPubkey) != 32 {
		writeErr(w, http.StatusBadRequest, "key has no client-generated 32-byte E2EE public key")
		return
	}
	now := time.Now().Unix()
	toSave := make([]store.RoomKey, 0, len(req.Keys))
	for _, entry := range req.Keys {
		if entry.Epoch < 1 || strings.TrimSpace(entry.EncryptedRoomKey) == "" || len(entry.EncryptedRoomKey) > 4096 {
			writeErr(w, http.StatusBadRequest, "invalid room key entry")
			return
		}
		toSave = append(toSave, store.RoomKey{
			Epoch:            entry.Epoch,
			UserID:           keyID,
			EncryptedRoomKey: entry.EncryptedRoomKey,
			GrantedBy:        adminUserID,
			CreatedAt:        now,
		})
	}
	if err := s.store.SaveMCPKeyRoomKeys(keyID, toSave); err != nil {
		switch {
		case errors.Is(err, store.ErrNotFound):
			writeErr(w, http.StatusNotFound, "key not found")
		case errors.Is(err, store.ErrConflict):
			writeErr(w, http.StatusConflict, "key is revoked")
		default:
			writeErr(w, http.StatusInternalServerError, "db error")
		}
		return
	}
	s.hub.BroadcastEvent("room.key_updated", map[string]any{"granted_by": adminUserID, "key_id": keyID}, "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "key_id": keyID, "count": len(toSave)})
}

func (s *Server) handleCreateMCPWebSocketTicket(w http.ResponseWriter, r *http.Request) {
	if !s.cfg.MCPEnabled {
		writeErr(w, http.StatusNotFound, "mcp endpoint is disabled")
		return
	}
	ip := auth.ClientIP(r)
	if !s.auth.CheckMCPAuthFailureLimit(ip) {
		writeErr(w, http.StatusTooManyRequests, "too many failed mcp authentication attempts")
		return
	}
	if r.URL.Query().Get("api_key") != "" || r.URL.Query().Get("token") != "" || r.URL.Query().Get("key") != "" {
		writeErr(w, http.StatusBadRequest, "credentials must not be passed in URL query parameters")
		return
	}
	rawKey := ""
	if h := strings.TrimSpace(r.Header.Get("Authorization")); len(h) >= 7 && strings.EqualFold(h[:7], "bearer ") {
		rawKey = strings.TrimSpace(h[7:])
	} else {
		rawKey = strings.TrimSpace(r.Header.Get("X-MCP-API-Key"))
	}
	if mcp.IsLeakedCompositeKey(rawKey) {
		s.auth.RecordMCPAuthFailure(ip)
		writeErr(w, http.StatusBadRequest, "composite E2EE key (hcmcp2_...) must not be sent directly over HTTP; strip the local E2EE seed before authenticating")
		return
	}
	actor, err := s.mcp.AuthenticateKey(rawKey)
	if err != nil {
		s.auth.RecordMCPAuthFailure(ip)
		writeErr(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	if actor.UserID == "mcp-bootstrap-admin" {
		writeErr(w, http.StatusPreconditionRequired, "server must be initialized with an admin user before creating WebSocket tickets")
		return
	}
	if !s.auth.AllowMCPRequest(ip, actor.KeyPrefix) {
		writeErr(w, http.StatusTooManyRequests, "mcp rate limit exceeded")
		return
	}
	if !actor.HasScope(mcp.ScopeChatRead) && !actor.HasScope(mcp.ScopeKanbanRead) && !actor.HasScope(mcp.ScopePlatformRead) && !actor.HasScope(mcp.ScopeWhiteboardRead) && !actor.HasScope(mcp.ScopeUsersRead) && !actor.HasScope(mcp.ScopeChannelsRead) {
		writeErr(w, http.StatusForbidden, "at least one read scope is required for WebSocket subscription")
		return
	}
	scopes := make([]string, 0, len(actor.Scopes))
	for sc := range actor.Scopes {
		scopes = append(scopes, sc)
	}
	allowedChans := make([]string, 0, len(actor.AllowedChannels))
	for ch := range actor.AllowedChannels {
		allowedChans = append(allowedChans, ch)
	}
	ticket, expiresAt, err := s.auth.NewMCPWebSocketTicket(actor.UserID, actor.DeviceID, actor.Role, actor.KeyID, scopes, allowedChans)
	if err != nil {
		if errors.Is(err, auth.ErrWSTicketRateLimited) {
			writeErr(w, http.StatusTooManyRequests, "websocket ticket requested too frequently")
		} else {
			writeErr(w, http.StatusServiceUnavailable, "websocket ticket capacity unavailable")
		}
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"ticket":     ticket,
		"expires_at": expiresAt.Unix(),
		"ws_path":    "/ws?ticket=" + ticket,
	})
}

func (s *Server) handleRevokeMCPKey(w http.ResponseWriter, r *http.Request) {
	role, _ := r.Context().Value(ctxRole).(string)
	if role != "admin" {
		writeErr(w, http.StatusForbidden, "admin only")
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeErr(w, http.StatusBadRequest, "missing key id")
		return
	}
	userID, _ := r.Context().Value(ctxUserID).(string)
	existingKey, _ := s.store.GetMCPAPIKeyByID(id)
	if err := s.store.RevokeMCPAPIKey(id, time.Now().Unix()); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "key not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	s.auth.RevokeWebSocketTicketsForMCPKey(id)
	s.hub.DisconnectDevice("mcp-" + id)
	if existingKey.BotID != "" {
		s.auth.RevokeWebSocketTicketsForUser(existingKey.OwnerUserID)
		s.hub.DisconnectDevice("bot-" + existingKey.BotID)
	}
	s.auditLog(r, userID, role, "mcp.key_revoked", id, "ok", "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func botRESTView(b store.Bot) map[string]any {
	return map[string]any{
		"bot_id":              b.BotID,
		"user_id":             b.UserID,
		"owner_user_id":       b.OwnerUserID,
		"username":            b.Username,
		"display_name":        b.DisplayName,
		"description":         b.Description,
		"avatar_color":        b.AvatarColor,
		"identity_pubkey":     base64.RawURLEncoding.EncodeToString(b.IdentityPubkey),
		"has_client_e2ee_key": b.HasClientE2EEKey,
		"enabled":             b.Enabled,
		"allowed_channels":    b.AllowedChannels,
		"scopes":              b.Scopes,
		"created_at":          b.CreatedAt,
		"updated_at":          b.UpdatedAt,
	}
}

func (s *Server) handleListBots(w http.ResponseWriter, r *http.Request) {
	bots, err := s.store.ListBots()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	out := make([]map[string]any, 0, len(bots))
	for _, b := range bots {
		out = append(out, botRESTView(b))
	}
	writeJSON(w, http.StatusOK, map[string]any{"bots": out})
}

func (s *Server) handleGetBot(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeErr(w, http.StatusBadRequest, "missing bot id")
		return
	}
	b, err := s.store.GetBot(id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "bot not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"bot": botRESTView(b)})
}

func (s *Server) handleCreateBot(w http.ResponseWriter, r *http.Request) {
	role, _ := r.Context().Value(ctxRole).(string)
	if role != "admin" {
		writeErr(w, http.StatusForbidden, "admin only")
		return
	}
	userID, _ := r.Context().Value(ctxUserID).(string)
	var req struct {
		Username        string   `json:"username"`
		DisplayName     string   `json:"display_name"`
		Description     string   `json:"description"`
		AvatarColor     string   `json:"avatar_color"`
		AllowedChannels []string `json:"allowed_channels"`
		Scopes          []string `json:"scopes"`
		Preset          string   `json:"preset"`
		IdentityPubkey  string   `json:"identity_pubkey"`
	}
	if err := decodeJSONBody(w, r, &req, 64*1024); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	b, rawKey, err := s.mcp.CreateBot(userID, mcp.CreateBotParams{
		Username:        req.Username,
		DisplayName:     req.DisplayName,
		Description:     req.Description,
		AvatarColor:     req.AvatarColor,
		AllowedChannels: req.AllowedChannels,
		Scopes:          req.Scopes,
		Preset:          req.Preset,
		IdentityPubkey:  req.IdentityPubkey,
	})
	if err != nil {
		switch {
		case errors.Is(err, store.ErrBotLimitReached):
			writeErr(w, http.StatusForbidden, "bot limit reached")
		case errors.Is(err, store.ErrNotFound):
			writeErr(w, http.StatusNotFound, "channel not found")
		default:
			writeErr(w, http.StatusBadRequest, err.Error())
		}
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"bot":     botRESTView(b),
		"api_key": rawKey,
	})
}

func (s *Server) handleUpdateBot(w http.ResponseWriter, r *http.Request) {
	role, _ := r.Context().Value(ctxRole).(string)
	if role != "admin" {
		writeErr(w, http.StatusForbidden, "admin only")
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeErr(w, http.StatusBadRequest, "missing bot id")
		return
	}
	var req struct {
		DisplayName     *string   `json:"display_name"`
		Description     *string   `json:"description"`
		AvatarColor     *string   `json:"avatar_color"`
		Enabled         *bool     `json:"enabled"`
		AllowedChannels *[]string `json:"allowed_channels"`
		Scopes          *[]string `json:"scopes"`
		IdentityPubkey  *string   `json:"identity_pubkey"`
	}
	if err := decodeJSONBody(w, r, &req, 64*1024); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	var patch store.BotPatch
	patch.DisplayName = req.DisplayName
	patch.Description = req.Description
	patch.AvatarColor = req.AvatarColor
	patch.Enabled = req.Enabled
	patch.AllowedChannels = req.AllowedChannels
	if req.IdentityPubkey != nil {
		raw := strings.TrimSpace(*req.IdentityPubkey)
		pub, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(raw, "="))
		if err != nil || len(pub) != 32 {
			pubStd, errStd := base64.StdEncoding.DecodeString(raw)
			if errStd != nil || len(pubStd) != 32 {
				writeErr(w, http.StatusBadRequest, "identity_pubkey must decode to 32 bytes")
				return
			}
			pub = pubStd
		}
		patch.IdentityPubkey = &pub
	}
	if req.Scopes != nil {
		resolved, err := mcp.ResolveScopes(*req.Scopes, "")
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if err := mcp.ValidateMemberAssignableScopes("bot", resolved); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		patch.Scopes = &resolved
	}
	updated, err := s.store.UpdateBot(id, patch, time.Now().Unix())
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "bot or channel not found")
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if !updated.Enabled || patch.AllowedChannels != nil || patch.Scopes != nil {
		s.auth.RevokeWebSocketTicketsForUser(updated.UserID)
		s.hub.DisconnectUser(updated.UserID)
		s.hub.DisconnectDevice("bot-" + updated.BotID)
	}
	s.hub.BroadcastEvent("user.profile", map[string]any{
		"user_id":      updated.UserID,
		"display_name": updated.DisplayName,
		"bio":          updated.Description,
		"avatar_color": updated.AvatarColor,
	}, "")
	writeJSON(w, http.StatusOK, map[string]any{"bot": botRESTView(updated)})
}

func (s *Server) handleRotateBotKey(w http.ResponseWriter, r *http.Request) {
	role, _ := r.Context().Value(ctxRole).(string)
	if role != "admin" {
		writeErr(w, http.StatusForbidden, "admin only")
		return
	}
	userID, _ := r.Context().Value(ctxUserID).(string)
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeErr(w, http.StatusBadRequest, "missing bot id")
		return
	}
	k, rawKey, err := s.mcp.RotateBotKey(id, userID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "bot not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "key rotation failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"key": k, "api_key": rawKey})
}

func (s *Server) handleDeleteBot(w http.ResponseWriter, r *http.Request) {
	role, _ := r.Context().Value(ctxRole).(string)
	if role != "admin" {
		writeErr(w, http.StatusForbidden, "admin only")
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeErr(w, http.StatusBadRequest, "missing bot id")
		return
	}
	botUserID, err := s.store.DeleteBot(id, time.Now().Unix())
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "bot not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	s.auth.RevokeWebSocketTicketsForUser(botUserID)
	s.hub.DisconnectUser(botUserID)
	s.hub.BroadcastEvent("room.member_removed", map[string]any{"user_id": botUserID}, "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

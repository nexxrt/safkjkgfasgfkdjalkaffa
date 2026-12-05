package api

import (
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"time"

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
		ExpiresInHours  int      `json:"expires_in_hours"`
	}
	if err := decodeJSONBody(w, r, &req, 64*1024); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	ownerID := strings.TrimSpace(req.OwnerUserID)
	if ownerID == "" {
		ownerID = adminUserID
	}
	k, rawKey, err := s.mcp.CreateMCPKeyForUser(adminUserID, ownerID, req.Name, req.Scopes, req.Preset, req.AllowedChannels, req.ExpiresInHours)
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
	if err := s.store.RevokeMCPAPIKey(id, time.Now().Unix()); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "key not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func botRESTView(b store.Bot) map[string]any {
	return map[string]any{
		"bot_id":           b.BotID,
		"user_id":          b.UserID,
		"owner_user_id":    b.OwnerUserID,
		"username":         b.Username,
		"display_name":     b.DisplayName,
		"description":      b.Description,
		"avatar_color":     b.AvatarColor,
		"identity_pubkey":  base64.RawURLEncoding.EncodeToString(b.IdentityPubkey),
		"enabled":          b.Enabled,
		"allowed_channels": b.AllowedChannels,
		"scopes":           b.Scopes,
		"created_at":       b.CreatedAt,
		"updated_at":       b.UpdatedAt,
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
	if !updated.Enabled {
		s.auth.RevokeWebSocketTicketsForUser(updated.UserID)
		s.hub.DisconnectUser(updated.UserID)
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

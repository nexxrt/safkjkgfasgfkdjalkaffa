package api

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"hypercord/server/internal/store"
)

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
		UserID          string                `json:"user_id"`
		Username        string                `json:"username"`
		DisplayName     string                `json:"display_name"`
		Bio             string                `json:"bio"`
		AvatarColor     string                `json:"avatar_color"`
		AvatarURL       string                `json:"avatar_url"`
		Role            string                `json:"role"`
		IsBot           bool                  `json:"is_bot"`
		IdentityPubkey  string                `json:"identity_pubkey"`
		PQCKEMPubkey    string                `json:"pqc_kem_pubkey,omitempty"`
		StatusText      string                `json:"status_text"`
		StatusColor     string                `json:"status_color"`
		Devices         []store.Device        `json:"devices"`
		OnlineDeviceIDs []string              `json:"online_device_ids"`
		Online          bool                  `json:"online"`
		Platforms       []string              `json:"platforms"`
		PresenceStatus  string                `json:"presence_status"`
		Permissions     store.UserPermissions `json:"permissions"`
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
		pqcPub, _ := s.store.GetUserPQCKEMPubkey(u.UserID)
		pqcPubB64 := ""
		if len(pqcPub) == 1568 {
			pqcPubB64 = base64.RawURLEncoding.EncodeToString(pqcPub)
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
			PQCKEMPubkey:    pqcPubB64,
			StatusText:      u.StatusText,
			StatusColor:     u.StatusColor,
			Devices:         devs,
			OnlineDeviceIDs: onlineDevs,
			Online:          len(onlineDevs) > 0,
			Platforms:       s.hub.UserPlatforms(u.UserID),
			PresenceStatus:  s.store.GetUserPresenceStatus(u.UserID),
			Permissions:     u.Permissions,
		})
	}
	resp := map[string]any{"members": out}
	role, _ := r.Context().Value(ctxRole).(string)
	if role == "admin" {
		if e2eeKeys, err := s.store.ListActiveE2EEMCPKeys(time.Now().Unix()); err == nil && len(e2eeKeys) > 0 {
			keyDTOs := make([]map[string]any, 0, len(e2eeKeys))
			for _, k := range e2eeKeys {
				keyDTOs = append(keyDTOs, map[string]any{
					"key_id":      k.KeyID,
					"name":        k.Name,
					"e2ee_pubkey": k.E2EEPubkeyB64,
				})
			}
			resp["e2ee_mcp_keys"] = keyDTOs
		}
	}
	writeJSON(w, http.StatusOK, resp)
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

func isValidSealedRoomKeyEnvelope(raw string) bool {
	if len(raw) == 0 || len(raw) > 4096 {
		return false
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(raw), &obj); err != nil {
		return false
	}
	// Accept classic v1 sealed envelope ({epk,n,c}) or hybrid v2 envelope ({v:2,epk,n,c,...}).
	epk, _ := obj["epk"].(string)
	n, _ := obj["n"].(string)
	c, _ := obj["c"].(string)
	return epk != "" && n != "" && c != ""
}

func (s *Server) handleSaveRoomKeys(w http.ResponseWriter, r *http.Request) {
	granterID, _ := r.Context().Value(ctxUserID).(string)
	role, _ := r.Context().Value(ctxRole).(string)
	if role != "admin" {
		writeErr(w, http.StatusForbidden, "admin only")
		return
	}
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
	if len(req.Keys) > 1000 {
		writeErr(w, http.StatusBadRequest, "too many room keys in batch")
		return
	}
	currentMaxEpoch, err := s.store.MaxRoomKeyEpoch()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	// Allow existing epochs 1..currentMaxEpoch plus at most one new rotated epoch
	// (when room_keys is empty right after initial setup, epoch 1 is in admin bundle so 1..2 are valid).
	maxAllowedEpoch := currentMaxEpoch + 1
	if maxAllowedEpoch < 2 {
		maxAllowedEpoch = 2
	}

	activeUsers, err := s.store.ListActiveUsers()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	activeUserIDs := make(map[string]bool, len(activeUsers))
	for _, u := range activeUsers {
		activeUserIDs[u.UserID] = true
	}

	now := time.Now().Unix()
	toSave := make([]store.RoomKey, 0, len(req.Keys))
	for _, k := range req.Keys {
		if k.Epoch <= 0 || k.Epoch > maxAllowedEpoch {
			writeErr(w, http.StatusBadRequest, "invalid room key epoch")
			return
		}
		if k.UserID == "" || !activeUserIDs[k.UserID] {
			writeErr(w, http.StatusBadRequest, "invalid or inactive target user")
			return
		}
		if !isValidSealedRoomKeyEnvelope(k.EncryptedRoomKey) {
			writeErr(w, http.StatusBadRequest, "invalid sealed room key envelope")
			return
		}
		toSave = append(toSave, store.RoomKey{
			Epoch:            k.Epoch,
			UserID:           k.UserID,
			EncryptedRoomKey: k.EncryptedRoomKey,
			GrantedBy:        granterID,
			CreatedAt:        now,
		})
	}
	if len(toSave) == 0 {
		writeErr(w, http.StatusBadRequest, "invalid keys")
		return
	}
	if err := s.store.SaveRoomKeys(toSave); err != nil {
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	s.auditLog(r, granterID, role, "room.keys_saved", "room_keys", "ok", fmt.Sprintf("count=%d", len(toSave)))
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

func (s *Server) handleListFileMessages(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(ctxUserID).(string)
	role, _ := r.Context().Value(ctxRole).(string)
	channelID := strings.TrimSpace(r.URL.Query().Get("channel_id"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 400 {
		limit = 250
	}
	msgs, err := s.store.ListFileMessagesForUser(userID, role, channelID, limit)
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
	writeJSON(w, http.StatusOK, map[string]any{
		"messages": msgs,
	})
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
	if req.AllowedUsers != nil && s.hub != nil {
		s.hub.EvictUnauthorizedVoiceUsers(id)
	}
	s.hub.BroadcastEvent("channel.updated", map[string]any{}, "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) currentUserPermissions(r *http.Request) (string, store.UserPermissions, bool) {
	userID, _ := r.Context().Value(ctxUserID).(string)
	role, _ := r.Context().Value(ctxRole).(string)
	if userID == "" {
		return role, store.DefaultUserPermissions(role), false
	}
	u, err := s.store.GetUserByID(userID)
	if err != nil || u.Disabled {
		return role, store.DefaultUserPermissions(role), false
	}
	return u.Role, u.Permissions, true
}

func (s *Server) handleGetMyPermissions(w http.ResponseWriter, r *http.Request) {
	role, perms, ok := s.currentUserPermissions(r)
	if !ok {
		writeErr(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"role":        role,
		"permissions": perms,
	})
}

func (s *Server) handleAdminUpdateUserPermissions(w http.ResponseWriter, r *http.Request) {
	actorID, _ := r.Context().Value(ctxUserID).(string)
	actorRole, _ := r.Context().Value(ctxRole).(string)
	if actorRole != "admin" {
		writeErr(w, http.StatusForbidden, "admin only")
		return
	}
	targetID := strings.TrimSpace(r.PathValue("id"))
	if targetID == "" {
		writeErr(w, http.StatusBadRequest, "missing user id")
		return
	}
	var req struct {
		Role        *string         `json:"role,omitempty"`
		Permissions map[string]bool `json:"permissions,omitempty"`
	}
	if err := decodeJSONBody(w, r, &req, 32*1024); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	if req.Role == nil && len(req.Permissions) == 0 {
		writeErr(w, http.StatusBadRequest, "role or permissions patch required")
		return
	}
	if req.Role != nil {
		newRole := strings.TrimSpace(*req.Role)
		if newRole != "admin" && newRole != "member" {
			writeErr(w, http.StatusBadRequest, "role must be admin or member")
			return
		}
		if err := s.store.UpdateUserRole(targetID, newRole); err != nil {
			switch {
			case errors.Is(err, store.ErrNotFound):
				writeErr(w, http.StatusNotFound, "user not found")
			case errors.Is(err, store.ErrConflict):
				writeErr(w, http.StatusConflict, "cannot demote last admin or modify bot role")
			default:
				writeErr(w, http.StatusInternalServerError, "db error")
			}
			return
		}
	}
	var updated store.User
	var err error
	if len(req.Permissions) > 0 {
		updated, err = s.store.UpdateUserPermissions(targetID, req.Permissions)
		if err != nil {
			switch {
			case errors.Is(err, store.ErrNotFound):
				writeErr(w, http.StatusNotFound, "user not found")
			case errors.Is(err, store.ErrConflict):
				writeErr(w, http.StatusBadRequest, err.Error())
			default:
				writeErr(w, http.StatusInternalServerError, "db error")
			}
			return
		}
	} else {
		updated, err = s.store.GetUserByID(targetID)
		if err != nil {
			writeErr(w, http.StatusNotFound, "user not found")
			return
		}
	}
	if !updated.Permissions.CanUseVoice && s.hub != nil {
		s.hub.EvictVoiceUser(targetID)
	}
	s.auditLog(r, actorID, actorRole, "user.permissions_updated", targetID, "ok", fmt.Sprintf("role=%s", updated.Role))
	if s.hub != nil {
		s.hub.BroadcastEvent("user.permissions_updated", map[string]any{
			"user_id":     targetID,
			"role":        updated.Role,
			"permissions": updated.Permissions,
		}, "")
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"user_id":     updated.UserID,
		"role":        updated.Role,
		"permissions": updated.Permissions,
	})
}

func (s *Server) handleCreateChannel(w http.ResponseWriter, r *http.Request) {
	role, perms, ok := s.currentUserPermissions(r)
	userID, _ := r.Context().Value(ctxUserID).(string)
	if !ok || (role != "admin" && !perms.CanCreateChannels) {
		writeErr(w, http.StatusForbidden, "permission denied: can_create_channels")
		return
	}
	var req struct {
		Name            string   `json:"name"`
		Kind            string   `json:"kind"`
		MaxParticipants int      `json:"max_participants"`
		AllowedUsers    []string `json:"allowed_users"`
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
	kind := strings.ToLower(strings.TrimSpace(req.Kind))
	if kind == "" {
		kind = "text"
	}
	if kind != "text" && kind != "voice" {
		writeErr(w, http.StatusBadRequest, "kind must be text or voice")
		return
	}
	maxP := req.MaxParticipants
	if maxP <= 0 {
		maxP = 10
	}
	if maxP > 10 {
		maxP = 10
	}
	if kind == "voice" && maxP < 2 {
		maxP = 2
	}
	prefix := ""
	if kind == "voice" {
		prefix = "voice-"
	}
	ch := store.Channel{
		ChannelID:       prefix + uuid.NewString()[:8],
		Name:            name,
		Kind:            kind,
		MaxParticipants: maxP,
		CreatedBy:       userID,
		CreatedAt:       time.Now().Unix(),
		AllowedUsers:    req.AllowedUsers,
	}
	var createErr error
	if len(req.AllowedUsers) > 0 {
		createErr = s.store.CreateChannelWithACL(ch)
	} else {
		createErr = s.store.CreateChannel(ch)
	}
	if createErr != nil {
		switch {
		case errors.Is(createErr, store.ErrNotFound):
			writeErr(w, http.StatusNotFound, "member not found")
		case errors.Is(createErr, store.ErrInvalidChannelAccessList):
			writeErr(w, http.StatusBadRequest, "invalid channel member list")
		default:
			writeErr(w, http.StatusInternalServerError, "db error")
		}
		return
	}
	s.hub.BroadcastEvent("channel.updated", map[string]any{}, "")
	writeJSON(w, http.StatusCreated, ch)
}

func (s *Server) handleCreateDMChannel(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(ctxUserID).(string)
	var req struct {
		UserID     string `json:"user_id"`
		PeerUserID string `json:"peer_user_id"`
	}
	if err := decodeJSONBody(w, r, &req, 16*1024); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	peerID := strings.TrimSpace(req.UserID)
	if peerID == "" {
		peerID = strings.TrimSpace(req.PeerUserID)
	}
	if peerID == "" || peerID == userID {
		writeErr(w, http.StatusBadRequest, "valid peer user_id required")
		return
	}
	ch, err := s.store.GetOrCreateDMChannel(userID, peerID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "peer user not found")
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.hub.SendToUser(userID, "channel.updated", map[string]any{"channel_id": ch.ChannelID}, "")
	s.hub.SendToUser(peerID, "channel.updated", map[string]any{"channel_id": ch.ChannelID}, "")
	writeJSON(w, http.StatusOK, ch)
}

func (s *Server) handleListVoiceRooms(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(ctxUserID).(string)
	role, _ := r.Context().Value(ctxRole).(string)
	rooms := s.hub.VoiceRoomsSnapshotForUser(userID, role)
	writeJSON(w, http.StatusOK, map[string]any{"rooms": rooms})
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
	if s.hub != nil {
		s.hub.EvictVoiceChannel(cid)
	}
	s.hub.BroadcastEvent("channel.updated", map[string]any{}, "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

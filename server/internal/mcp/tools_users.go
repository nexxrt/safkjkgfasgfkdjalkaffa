package mcp

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"hypercord/server/internal/auth"
	"hypercord/server/internal/store"
	"hypercord/server/internal/totp"
)

func publicUserSummary(u store.User, online bool, platforms []string, presence string) map[string]any {
	return map[string]any{
		"user_id":         u.UserID,
		"username":        u.Username,
		"display_name":    u.DisplayName,
		"bio":             u.Bio,
		"avatar_color":    u.AvatarColor,
		"avatar_url":      u.AvatarURL,
		"role":            u.Role,
		"is_bot":          u.IsBot,
		"identity_pubkey": base64.RawURLEncoding.EncodeToString(u.IdentityPubkey),
		"status_text":     u.StatusText,
		"status_color":    u.StatusColor,
		"presence_status": presence,
		"online":          online,
		"platforms":       platforms,
		"created_at":      u.CreatedAt,
	}
}

func adminUserSummary(u store.User, online bool, platforms []string, presence string, devices []store.Device) map[string]any {
	out := publicUserSummary(u, online, platforms, presence)
	out["disabled"] = u.Disabled
	out["totp_verified"] = u.TotpVerified
	out["bundle_version"] = u.BundleVersion
	out["devices"] = devices
	return out
}

func decodeB64Any(s string) ([]byte, error) {
	if b, err := base64.RawURLEncoding.DecodeString(s); err == nil {
		return b, nil
	}
	return base64.StdEncoding.DecodeString(s)
}

func (s *Server) registerUserTools() {
	s.registerTool(ToolDef{
		Name:          "users_list",
		Description:   "List HyperCord room users, their roles, online state, and devices (without secrets)",
		RequiredScope: ScopeUsersRead,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"include_disabled": map[string]any{"type": "boolean"},
				"include_bots":     map[string]any{"type": "boolean"},
			},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			incDisabled, _, err := optBool(args, "include_disabled")
			if err != nil {
				return nil, err
			}
			if incDisabled && !actor.IsAdmin() {
				return nil, fmt.Errorf("%w: include_disabled requires admin", errForbidden)
			}
			incBots, hasBots, err := optBool(args, "include_bots")
			if err != nil {
				return nil, err
			}
			if !hasBots {
				incBots = true
			}
			users, err := s.store.ListUsers(incDisabled)
			if err != nil {
				return nil, err
			}
			onlineSet := make(map[string]bool)
			if s.hub != nil {
				for _, did := range s.hub.OnlineDeviceIDs() {
					onlineSet[did] = true
				}
			}
			out := make([]map[string]any, 0, len(users))
			for _, u := range users {
				if !incBots && u.IsBot {
					continue
				}
				devs, _ := s.store.ListUserDevices(u.UserID)
				online := false
				for _, d := range devs {
					if onlineSet[d.DeviceID] {
						online = true
						break
					}
				}
				var platforms []string
				if s.hub != nil {
					platforms = s.hub.UserPlatforms(u.UserID)
				}
				if actor.IsAdmin() || u.UserID == actor.UserID {
					out = append(out, adminUserSummary(u, online, platforms, s.store.GetUserPresenceStatus(u.UserID), devs))
				} else {
					out = append(out, publicUserSummary(u, online, platforms, s.store.GetUserPresenceStatus(u.UserID)))
				}
			}
			return map[string]any{"users": out}, nil
		},
	})

	s.registerTool(ToolDef{
		Name:          "users_get",
		Description:   "Get a single user by user_id or username",
		RequiredScope: ScopeUsersRead,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"user_id":  map[string]any{"type": "string"},
				"username": map[string]any{"type": "string"},
			},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			uid, _, err := optString(args, "user_id")
			if err != nil {
				return nil, err
			}
			uname, _, err := optString(args, "username")
			if err != nil {
				return nil, err
			}
			var u store.User
			if uid != "" {
				u, err = s.store.GetUserByID(uid)
			} else if uname != "" {
				u, err = s.store.GetUserByUsername(uname)
			} else {
				return nil, fmt.Errorf("%w: user_id or username is required", errInvalidParams)
			}
			if err != nil {
				return nil, err
			}
			if u.Disabled && !actor.IsAdmin() {
				return nil, store.ErrNotFound
			}
			online := s.hub != nil && s.hub.IsUserOnline(u.UserID)
			var platforms []string
			if s.hub != nil {
				platforms = s.hub.UserPlatforms(u.UserID)
			}
			if actor.IsAdmin() || u.UserID == actor.UserID {
				devs, _ := s.store.ListUserDevices(u.UserID)
				return map[string]any{"user": adminUserSummary(u, online, platforms, s.store.GetUserPresenceStatus(u.UserID), devs)}, nil
			}
			return map[string]any{"user": publicUserSummary(u, online, platforms, s.store.GetUserPresenceStatus(u.UserID))}, nil
		},
	})

	s.registerTool(ToolDef{
		Name:          "users_create_invite",
		Description:   "Create a single-use invite code for registering a new user (admin only)",
		RequiredScope: ScopeUsersWrite,
		AdminOnly:     true,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"role":      map[string]any{"type": "string", "enum": []string{"member", "admin"}},
				"ttl_hours": map[string]any{"type": "integer", "minimum": 1, "maximum": 168},
			},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			role, hasRole, err := optString(args, "role")
			if err != nil {
				return nil, err
			}
			if !hasRole || role == "" {
				role = "member"
			} else if role != "member" && role != "admin" {
				return nil, fmt.Errorf("%w: role must be member or admin", errInvalidParams)
			}
			ttlHours, hasTTL, err := optInt(args, "ttl_hours")
			if err != nil {
				return nil, err
			}
			if !hasTTL || ttlHours <= 0 {
				ttlHours = 24
			}
			if ttlHours > 168 {
				ttlHours = 168
			}

			active, err := s.store.UserCount()
			if err != nil {
				return nil, err
			}
			if active >= s.cfg.MaxUsers {
				return nil, store.ErrUserLimitReached
			}
			code, hash, err := auth.NewInviteCode()
			if err != nil {
				return nil, err
			}
			exp := time.Now().Add(time.Duration(ttlHours) * time.Hour).Unix()
			if err := s.store.CreateInvite(hash, actor.UserID, role, exp); err != nil {
				return nil, err
			}
			return map[string]any{
				"invite_code": code,
				"role":        role,
				"expires_at":  exp,
			}, nil
		},
	})

	s.registerTool(ToolDef{
		Name:          "users_create",
		Description:   "Create a Zero-Knowledge v2 user account directly with client-supplied keys and bundle (admin only)",
		RequiredScope: ScopeUsersWrite,
		AdminOnly:     true,
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"username", "kdf_salt", "auth_pubkey", "identity_pubkey", "enc_key_bundle"},
			"properties": map[string]any{
				"username":           map[string]any{"type": "string", "minLength": 2, "maxLength": 32},
				"role":               map[string]any{"type": "string", "enum": []string{"member", "admin"}},
				"kdf_salt":           map[string]any{"type": "string"},
				"auth_pubkey":        map[string]any{"type": "string"},
				"identity_pubkey":    map[string]any{"type": "string"},
				"enc_key_bundle":     map[string]any{"type": "string"},
				"device_id":          map[string]any{"type": "string"},
				"device_name":        map[string]any{"type": "string"},
				"encrypted_room_key": map[string]any{"type": "string"},
			},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			username, err := reqString(args, "username")
			if err != nil {
				return nil, err
			}
			if len(username) < 2 || len(username) > 32 {
				return nil, fmt.Errorf("%w: username must be 2..32 chars", errInvalidParams)
			}
			role, hasRole, err := optString(args, "role")
			if err != nil {
				return nil, err
			}
			if !hasRole || role == "" {
				role = "member"
			} else if role != "member" && role != "admin" {
				return nil, fmt.Errorf("%w: role must be member or admin", errInvalidParams)
			}
			kdfSalt, err := reqString(args, "kdf_salt")
			if err != nil {
				return nil, err
			}
			saltBytes, err := decodeB64Any(kdfSalt)
			if err != nil || len(saltBytes) != 16 {
				return nil, fmt.Errorf("%w: kdf_salt must decode to 16 bytes", errInvalidParams)
			}
			authPubStr, err := reqString(args, "auth_pubkey")
			if err != nil {
				return nil, err
			}
			authPub, err := decodeB64Any(authPubStr)
			if err != nil || len(authPub) != 32 {
				return nil, fmt.Errorf("%w: auth_pubkey must decode to 32 bytes", errInvalidParams)
			}
			idPubStr, err := reqString(args, "identity_pubkey")
			if err != nil {
				return nil, err
			}
			idPub, err := decodeB64Any(idPubStr)
			if err != nil || len(idPub) != 32 {
				return nil, fmt.Errorf("%w: identity_pubkey must decode to 32 bytes", errInvalidParams)
			}
			encBundle, err := reqString(args, "enc_key_bundle")
			if err != nil {
				return nil, err
			}
			devID, _, err := optString(args, "device_id")
			if err != nil {
				return nil, err
			}
			if devID == "" {
				devID = uuid.NewString()
			}
			devName, _, err := optString(args, "device_name")
			if err != nil {
				return nil, err
			}
			if devName == "" {
				devName = "MCP Provisioned Device"
			}
			encRoomKey, _, err := optString(args, "encrypted_room_key")
			if err != nil {
				return nil, err
			}

			totpSecret, err := totp.GenerateSecret()
			if err != nil {
				return nil, err
			}
			now := time.Now().Unix()
			userID := uuid.NewString()
			u := store.User{
				UserID:         userID,
				Username:       username,
				Role:           role,
				KdfSalt:        kdfSalt,
				AuthPubkey:     authPub,
				IdentityPubkey: idPub,
				EncKeyBundle:   encBundle,
				BundleVersion:  2,
				TotpSecret:     totpSecret,
				StatusColor:    "#5865F2",
				CreatedAt:      now,
			}
			d := store.Device{
				DeviceID:     devID,
				UserID:       userID,
				DeviceName:   devName,
				PushPlatform: "none",
				CreatedAt:    now,
				LastSeenAt:   now,
			}
			var rk *store.RoomKey
			if encRoomKey != "" {
				rk = &store.RoomKey{
					Epoch:            1,
					UserID:           userID,
					EncryptedRoomKey: encRoomKey,
					GrantedBy:        actor.UserID,
					CreatedAt:        now,
				}
			}
			if err := s.store.CreateUserByAdmin(s.cfg.MaxUsers, u, d, rk); err != nil {
				return nil, err
			}
			return map[string]any{
				"user_id":        u.UserID,
				"username":       u.Username,
				"role":           u.Role,
				"device_id":      d.DeviceID,
				"bundle_version": 2,
				"totp_secret":    totpSecret,
				"otpauth_uri":    totp.OtpauthURI("HyperCord", u.Username, totpSecret),
			}, nil
		},
	})

	s.registerTool(ToolDef{
		Name:          "users_update_role",
		Description:   "Promote or demote a human user's role (admin only, guards last active admin)",
		RequiredScope: ScopeUsersWrite,
		AdminOnly:     true,
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"user_id", "role"},
			"properties": map[string]any{
				"user_id": map[string]any{"type": "string"},
				"role":    map[string]any{"type": "string", "enum": []string{"admin", "member"}},
			},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			userID, err := reqString(args, "user_id")
			if err != nil {
				return nil, err
			}
			role, err := reqString(args, "role")
			if err != nil {
				return nil, err
			}
			if role != "admin" && role != "member" {
				return nil, fmt.Errorf("%w: role must be admin or member", errInvalidParams)
			}
			if err := s.store.UpdateUserRole(userID, role); err != nil {
				return nil, err
			}
			if s.auth != nil {
				s.auth.RevokeWebSocketTicketsForUser(userID)
			}
			if s.hub != nil {
				s.hub.DisconnectUser(userID)
			}
			return map[string]any{"ok": true, "user_id": userID, "role": role}, nil
		},
	})

	s.registerTool(ToolDef{
		Name:          "users_disable",
		Description:   "Disable a user account, revoke all sessions/devices/MCP keys, and disconnect live sockets (admin only)",
		RequiredScope: ScopeUsersWrite,
		AdminOnly:     true,
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"user_id"},
			"properties": map[string]any{
				"user_id": map[string]any{"type": "string"},
			},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			userID, err := reqString(args, "user_id")
			if err != nil {
				return nil, err
			}
			if userID == actor.UserID {
				return nil, fmt.Errorf("%w: cannot disable acting account", errInvalidParams)
			}
			if err := s.store.DisableUser(userID); err != nil {
				return nil, err
			}
			if s.auth != nil {
				s.auth.RevokeWebSocketTicketsForUser(userID)
			}
			if s.hub != nil {
				s.hub.DisconnectUser(userID)
				s.hub.BroadcastEvent("room.member_removed", map[string]any{"user_id": userID}, "")
			}
			return map[string]any{"ok": true, "user_id": userID, "disabled": true}, nil
		},
	})

	s.registerTool(ToolDef{
		Name:          "users_enable",
		Description:   "Re-enable a previously disabled human user account (admin only)",
		RequiredScope: ScopeUsersWrite,
		AdminOnly:     true,
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"user_id"},
			"properties": map[string]any{
				"user_id": map[string]any{"type": "string"},
			},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			userID, err := reqString(args, "user_id")
			if err != nil {
				return nil, err
			}
			if err := s.store.EnableUser(userID); err != nil {
				return nil, err
			}
			return map[string]any{"ok": true, "user_id": userID, "disabled": false}, nil
		},
	})

	s.registerTool(ToolDef{
		Name:          "users_reset_totp",
		Description:   "Generate a temporary 6-digit recovery TOTP code for a user (admin only)",
		RequiredScope: ScopeUsersWrite,
		AdminOnly:     true,
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"user_id"},
			"properties": map[string]any{
				"user_id": map[string]any{"type": "string"},
			},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			userID, err := reqString(args, "user_id")
			if err != nil {
				return nil, err
			}
			u, err := s.store.GetUserByID(userID)
			if err != nil {
				return nil, err
			}
			if u.IsBot {
				return nil, fmt.Errorf("%w: bots do not use TOTP", errInvalidParams)
			}
			b := make([]byte, 4)
			if _, err := rand.Read(b); err != nil {
				return nil, err
			}
			num := (uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])) % 1000000
			tempCode := fmt.Sprintf("%06d", num)
			if err := s.store.SetTempTotpCode(userID, tempCode); err != nil {
				return nil, err
			}
			return map[string]any{"ok": true, "user_id": userID, "temp_code": tempCode}, nil
		},
	})

	s.registerTool(ToolDef{
		Name:          "users_update_profile",
		Description:   "Update user profile fields (display_name, bio, avatar_color, status) and broadcast user.profile",
		RequiredScope: ScopeUsersWrite,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"user_id":      map[string]any{"type": "string"},
				"display_name": map[string]any{"type": "string"},
				"bio":          map[string]any{"type": "string"},
				"avatar_color": map[string]any{"type": "string"},
				"avatar_url":   map[string]any{"type": "string"},
				"status_text":  map[string]any{"type": "string"},
				"status_color": map[string]any{"type": "string"},
			},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			targetID, hasTarget, err := optString(args, "user_id")
			if err != nil {
				return nil, err
			}
			if !hasTarget || targetID == "" {
				targetID = actor.UserID
			} else if targetID != actor.UserID && !actor.IsAdmin() {
				return nil, fmt.Errorf("%w: updating another user's profile requires admin", errForbidden)
			}
			u, err := s.store.GetUserByID(targetID)
			if err != nil {
				return nil, err
			}
			disp := u.DisplayName
			if v, has, err := optString(args, "display_name"); err != nil {
				return nil, err
			} else if has {
				disp = v
			}
			if len([]rune(disp)) > 32 {
				disp = string([]rune(disp)[:32])
			}
			bio := u.Bio
			if v, has, err := optString(args, "bio"); err != nil {
				return nil, err
			} else if has {
				bio = v
			}
			if len([]rune(bio)) > 200 {
				bio = string([]rune(bio)[:200])
			}
			avCol := u.AvatarColor
			if v, has, err := optString(args, "avatar_color"); err != nil {
				return nil, err
			} else if has && v != "" {
				avCol = v
			}
			if avCol == "" {
				avCol = "#5865F2"
			}
			avURL := u.AvatarURL
			if v, has, err := optString(args, "avatar_url"); err != nil {
				return nil, err
			} else if has {
				if len(v) > 200*1024 {
					return nil, fmt.Errorf("%w: avatar_url too large", errInvalidParams)
				}
				if v != "" && !strings.HasPrefix(v, "data:image/") && !strings.HasPrefix(v, "https://") {
					v = ""
				}
				avURL = v
			}
			stTxt := u.StatusText
			if v, has, err := optString(args, "status_text"); err != nil {
				return nil, err
			} else if has {
				stTxt = v
			}
			if len([]rune(stTxt)) > 40 {
				stTxt = string([]rune(stTxt)[:40])
			}
			stCol := u.StatusColor
			if v, has, err := optString(args, "status_color"); err != nil {
				return nil, err
			} else if has && v != "" {
				stCol = v
			}
			if stCol == "" {
				stCol = "#5865F2"
			}
			if err := s.store.UpdateUserProfile(targetID, disp, bio, avCol, avURL, stTxt, stCol); err != nil {
				return nil, err
			}
			s.broadcastEvent("user.profile", map[string]any{
				"user_id":      targetID,
				"display_name": disp,
				"bio":          bio,
				"avatar_color": avCol,
				"avatar_url":   avURL,
				"status_text":  stTxt,
				"status_color": stCol,
			})
			return map[string]any{
				"ok":           true,
				"user_id":      targetID,
				"display_name": disp,
				"bio":          bio,
				"avatar_color": avCol,
				"avatar_url":   avURL,
				"status_text":  stTxt,
				"status_color": stCol,
			}, nil
		},
	})

	s.registerTool(ToolDef{
		Name:          "users_update_status",
		Description:   "Update a user's status capsule and broadcast user.status",
		RequiredScope: ScopeUsersWrite,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"user_id":      map[string]any{"type": "string"},
				"status_text":  map[string]any{"type": "string"},
				"status_color": map[string]any{"type": "string"},
			},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			targetID, hasTarget, err := optString(args, "user_id")
			if err != nil {
				return nil, err
			}
			if !hasTarget || targetID == "" {
				targetID = actor.UserID
			} else if targetID != actor.UserID && !actor.IsAdmin() {
				return nil, fmt.Errorf("%w: updating another user's status requires admin", errForbidden)
			}
			txt, _, err := optString(args, "status_text")
			if err != nil {
				return nil, err
			}
			if len([]rune(txt)) > 40 {
				txt = string([]rune(txt)[:40])
			}
			col, _, err := optString(args, "status_color")
			if err != nil {
				return nil, err
			}
			if col == "" {
				col = "#5865F2"
			}
			if err := s.store.UpdateUserStatus(targetID, txt, col); err != nil {
				return nil, err
			}
			s.broadcastEvent("user.status", map[string]any{
				"user_id":      targetID,
				"status_text":  txt,
				"status_color": col,
			})
			return map[string]any{"ok": true, "user_id": targetID, "status_text": txt, "status_color": col}, nil
		},
	})

	s.registerTool(ToolDef{
		Name:          "devices_list",
		Description:   "List active devices for the acting user or (for admins) a specified user_id",
		RequiredScope: ScopeUsersRead,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"user_id": map[string]any{"type": "string"},
			},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			targetID, hasTarget, err := optString(args, "user_id")
			if err != nil {
				return nil, err
			}
			if !hasTarget || targetID == "" {
				targetID = actor.UserID
			} else if targetID != actor.UserID && !actor.IsAdmin() {
				return nil, fmt.Errorf("%w: viewing another user's devices requires admin", errForbidden)
			}
			devs, err := s.store.ListUserDevices(targetID)
			if err != nil {
				return nil, err
			}
			return map[string]any{"user_id": targetID, "devices": devs}, nil
		},
	})

	s.registerTool(ToolDef{
		Name:          "devices_revoke",
		Description:   "Revoke a device, delete its sessions/WS tickets, and disconnect its WebSocket",
		RequiredScope: ScopeUsersWrite,
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"device_id"},
			"properties": map[string]any{
				"device_id": map[string]any{"type": "string"},
				"user_id":   map[string]any{"type": "string"},
			},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			deviceID, err := reqString(args, "device_id")
			if err != nil {
				return nil, err
			}
			targetID, hasTarget, err := optString(args, "user_id")
			if err != nil {
				return nil, err
			}
			if !hasTarget || targetID == "" {
				targetID = actor.UserID
			} else if targetID != actor.UserID && !actor.IsAdmin() {
				return nil, fmt.Errorf("%w: revoking another user's device requires admin", errForbidden)
			}
			if err := s.store.RevokeDevice(targetID, deviceID); err != nil {
				return nil, err
			}
			if s.auth != nil {
				s.auth.RevokeWebSocketTicketsForDevice(targetID, deviceID)
			}
			if s.hub != nil {
				s.hub.DisconnectDevice(deviceID)
			}
			return map[string]any{"ok": true, "user_id": targetID, "device_id": deviceID}, nil
		},
	})
}

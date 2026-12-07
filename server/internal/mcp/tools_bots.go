package mcp

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"hypercord/server/internal/auth"
	"hypercord/server/internal/store"
)

func botView(b store.Bot) map[string]any {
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

// CreateBotParams describes inputs to CreateBot.
type CreateBotParams struct {
	Username        string
	DisplayName     string
	Description     string
	AvatarColor     string
	AllowedChannels []string
	Scopes          []string
	Preset          string
	IdentityPubkey  string
}

// CreateBot creates a new chatbot account, its virtual device, and its initial scoped API key.
func (s *Server) CreateBot(ownerUserID string, p CreateBotParams) (store.Bot, string, error) {
	username := strings.TrimSpace(p.Username)
	if len(username) < 2 || len(username) > 32 {
		return store.Bot{}, "", fmt.Errorf("%w: username must be 2..32 chars", errInvalidParams)
	}
	disp := strings.TrimSpace(p.DisplayName)
	if disp == "" {
		disp = username
	}
	if len([]rune(disp)) > 32 {
		disp = string([]rune(disp)[:32])
	}
	desc := strings.TrimSpace(p.Description)
	if len([]rune(desc)) > 200 {
		desc = string([]rune(desc)[:200])
	}
	avCol := strings.TrimSpace(p.AvatarColor)
	if avCol == "" {
		avCol = "#22c55e"
	}

	preset := strings.TrimSpace(p.Preset)
	if preset == "" && len(p.Scopes) == 0 {
		preset = "bot"
	}
	scopes, err := ResolveScopes(p.Scopes, preset)
	if err != nil {
		return store.Bot{}, "", fmt.Errorf("%w: %v", errInvalidParams, err)
	}
	// Bots operate as non-admin platform actors.
	if err := ValidateMemberAssignableScopes("bot", scopes); err != nil {
		return store.Bot{}, "", fmt.Errorf("%w: %v", errInvalidParams, err)
	}

	authPub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return store.Bot{}, "", err
	}
	idPub := []byte{}
	hasClientE2EEKey := false
	if strings.TrimSpace(p.IdentityPubkey) != "" {
		idPub, err = decodeB64Any(strings.TrimSpace(p.IdentityPubkey))
		if err != nil || len(idPub) != 32 {
			return store.Bot{}, "", fmt.Errorf("%w: identity_pubkey must decode to 32 bytes", errInvalidParams)
		}
		hasClientE2EEKey = true
	}

	rawKey, prefix, hash, err := auth.NewMCPAPIKey()
	if err != nil {
		return store.Bot{}, "", err
	}
	now := time.Now().Unix()
	botID := "bot-" + uuid.NewString()[:8]
	userID := uuid.NewString()
	devID := "bot-" + botID

	u := store.User{
		UserID:         userID,
		Username:       username,
		DisplayName:    disp,
		Bio:            desc,
		AvatarColor:    avCol,
		Role:           "bot",
		KdfSalt:        "",
		AuthPubkey:     authPub,
		IdentityPubkey: idPub,
		EncKeyBundle:   "bot-account",
		BundleVersion:  2,
		StatusColor:    avCol,
		CreatedAt:      now,
		IsBot:          true,
	}
	d := store.Device{
		DeviceID:     devID,
		UserID:       userID,
		DeviceName:   "Bot Runtime",
		PushPlatform: "none",
		CreatedAt:    now,
		LastSeenAt:   now,
	}
	allowedChans := p.AllowedChannels
	if allowedChans == nil {
		allowedChans = []string{}
	}
	b := store.Bot{
		BotID:            botID,
		UserID:           userID,
		OwnerUserID:      ownerUserID,
		Username:         username,
		DisplayName:      disp,
		Description:      desc,
		AvatarColor:      avCol,
		IdentityPubkey:   idPub,
		HasClientE2EEKey: hasClientE2EEKey,
		Enabled:          true,
		AllowedChannels:  allowedChans,
		Scopes:           scopes,
		CreatedAt:        now,
		UpdatedAt:        now,
	}
	k := store.MCPAPIKey{
		KeyID:           uuid.NewString(),
		Name:            "bot:" + username,
		KeyPrefix:       prefix,
		KeyHash:         hash,
		OwnerUserID:     userID,
		BotID:           botID,
		Scopes:          scopes,
		AllowedChannels: allowedChans,
		CreatedBy:       ownerUserID,
		CreatedAt:       now,
	}
	if err := s.store.CreateBotAtomic(s.cfg.MaxBots, u, d, b, k); err != nil {
		return store.Bot{}, "", err
	}
	s.broadcastEvent("user.profile", map[string]any{
		"user_id":      u.UserID,
		"display_name": u.DisplayName,
		"bio":          u.Bio,
		"avatar_color": u.AvatarColor,
	})
	return b, rawKey, nil
}

// RotateBotKey revokes previous keys for the bot and issues a new API key.
func (s *Server) RotateBotKey(botID, issuedBy string) (store.MCPAPIKey, string, error) {
	bot, err := s.store.GetBot(botID)
	if err != nil {
		return store.MCPAPIKey{}, "", err
	}
	rawKey, prefix, hash, err := auth.NewMCPAPIKey()
	if err != nil {
		return store.MCPAPIKey{}, "", err
	}
	now := time.Now().Unix()
	k := store.MCPAPIKey{
		KeyID:           uuid.NewString(),
		Name:            "bot:" + bot.Username,
		KeyPrefix:       prefix,
		KeyHash:         hash,
		OwnerUserID:     bot.UserID,
		BotID:           bot.BotID,
		Scopes:          bot.Scopes,
		AllowedChannels: bot.AllowedChannels,
		CreatedBy:       issuedBy,
		CreatedAt:       now,
	}
	if err := s.store.RotateBotAPIKey(botID, k, now); err != nil {
		return store.MCPAPIKey{}, "", err
	}
	if s.auth != nil {
		s.auth.RevokeWebSocketTicketsForUser(bot.UserID)
	}
	if s.hub != nil {
		s.hub.DisconnectUser(bot.UserID)
		s.hub.DisconnectDevice("bot-" + bot.BotID)
	}
	return k, rawKey, nil
}

func (s *Server) registerBotTools() {
	s.registerTool(ToolDef{
		Name:          "bots_list",
		Description:   "List registered platform chatbots without exposing API key secrets",
		RequiredScope: ScopeBotsRead,
		InputSchema: map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			bots, err := s.store.ListBots()
			if err != nil {
				return nil, err
			}
			out := make([]map[string]any, 0, len(bots))
			for _, b := range bots {
				out = append(out, botView(b))
			}
			return map[string]any{"bots": out}, nil
		},
	})

	s.registerTool(ToolDef{
		Name:          "bots_get",
		Description:   "Get chatbot details by bot_id",
		RequiredScope: ScopeBotsRead,
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"bot_id"},
			"properties": map[string]any{
				"bot_id": map[string]any{"type": "string"},
			},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			botID, err := reqString(args, "bot_id")
			if err != nil {
				return nil, err
			}
			b, err := s.store.GetBot(botID)
			if err != nil {
				return nil, err
			}
			return map[string]any{"bot": botView(b)}, nil
		},
	})

	s.registerTool(ToolDef{
		Name:          "bots_create",
		Description:   "Create a new platform chatbot with scoped MCP API key and channel allowlist (admin only)",
		RequiredScope: ScopeBotsWrite,
		AdminOnly:     true,
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"username"},
			"properties": map[string]any{
				"username":         map[string]any{"type": "string", "minLength": 2, "maxLength": 32},
				"display_name":     map[string]any{"type": "string"},
				"description":      map[string]any{"type": "string"},
				"avatar_color":     map[string]any{"type": "string"},
				"allowed_channels": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"scopes":           map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"preset":           map[string]any{"type": "string", "enum": []string{"readonly", "kanban", "bot"}},
				"identity_pubkey":  map[string]any{"type": "string"},
			},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			username, err := reqString(args, "username")
			if err != nil {
				return nil, err
			}
			disp, _, err := optString(args, "display_name")
			if err != nil {
				return nil, err
			}
			desc, _, err := optString(args, "description")
			if err != nil {
				return nil, err
			}
			avCol, _, err := optString(args, "avatar_color")
			if err != nil {
				return nil, err
			}
			allowedChans, _, err := optStringSlice(args, "allowed_channels")
			if err != nil {
				return nil, err
			}
			scopes, _, err := optStringSlice(args, "scopes")
			if err != nil {
				return nil, err
			}
			preset, _, err := optString(args, "preset")
			if err != nil {
				return nil, err
			}
			idPub, _, err := optString(args, "identity_pubkey")
			if err != nil {
				return nil, err
			}
			b, rawKey, err := s.CreateBot(actor.UserID, CreateBotParams{
				Username:        username,
				DisplayName:     disp,
				Description:     desc,
				AvatarColor:     avCol,
				AllowedChannels: allowedChans,
				Scopes:          scopes,
				Preset:          preset,
				IdentityPubkey:  idPub,
			})
			if err != nil {
				return nil, err
			}
			return map[string]any{
				"bot":     botView(b),
				"api_key": rawKey,
			}, nil
		},
	})

	s.registerTool(ToolDef{
		Name:          "bots_update",
		Description:   "Update chatbot profile, enabled state, allowed_channels, or scopes (admin only)",
		RequiredScope: ScopeBotsWrite,
		AdminOnly:     true,
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"bot_id"},
			"properties": map[string]any{
				"bot_id":           map[string]any{"type": "string"},
				"display_name":     map[string]any{"type": "string"},
				"description":      map[string]any{"type": "string"},
				"avatar_color":     map[string]any{"type": "string"},
				"enabled":          map[string]any{"type": "boolean"},
				"allowed_channels": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"scopes":           map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"identity_pubkey":  map[string]any{"type": "string"},
			},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			botID, err := reqString(args, "bot_id")
			if err != nil {
				return nil, err
			}
			var patch store.BotPatch
			if v, has, err := optString(args, "display_name"); err != nil {
				return nil, err
			} else if has {
				if len([]rune(v)) > 32 {
					v = string([]rune(v)[:32])
				}
				patch.DisplayName = &v
			}
			if v, has, err := optString(args, "description"); err != nil {
				return nil, err
			} else if has {
				if len([]rune(v)) > 200 {
					v = string([]rune(v)[:200])
				}
				patch.Description = &v
			}
			if v, has, err := optString(args, "avatar_color"); err != nil {
				return nil, err
			} else if has && v != "" {
				patch.AvatarColor = &v
			}
			if v, has, err := optBool(args, "enabled"); err != nil {
				return nil, err
			} else if has {
				patch.Enabled = &v
			}
			if v, has, err := optStringSlice(args, "allowed_channels"); err != nil {
				return nil, err
			} else if has {
				patch.AllowedChannels = &v
			}
			if v, has, err := optStringSlice(args, "scopes"); err != nil {
				return nil, err
			} else if has {
				resolved, err := ResolveScopes(v, "")
				if err != nil {
					return nil, fmt.Errorf("%w: %v", errInvalidParams, err)
				}
				if err := ValidateMemberAssignableScopes("bot", resolved); err != nil {
					return nil, fmt.Errorf("%w: %v", errInvalidParams, err)
				}
				patch.Scopes = &resolved
			}
			if v, has, err := optString(args, "identity_pubkey"); err != nil {
				return nil, err
			} else if has {
				pub, err := decodeB64Any(strings.TrimSpace(v))
				if err != nil || len(pub) != 32 {
					return nil, fmt.Errorf("%w: identity_pubkey must decode to 32 bytes", errInvalidParams)
				}
				patch.IdentityPubkey = &pub
			}

			updated, err := s.store.UpdateBot(botID, patch, time.Now().Unix())
			if err != nil {
				return nil, err
			}
			if !updated.Enabled || patch.AllowedChannels != nil || patch.Scopes != nil {
				if s.auth != nil {
					s.auth.RevokeWebSocketTicketsForUser(updated.UserID)
				}
				if s.hub != nil {
					s.hub.DisconnectUser(updated.UserID)
					s.hub.DisconnectDevice("bot-" + updated.BotID)
				}
			}
			s.broadcastEvent("user.profile", map[string]any{
				"user_id":      updated.UserID,
				"display_name": updated.DisplayName,
				"bio":          updated.Description,
				"avatar_color": updated.AvatarColor,
			})
			return map[string]any{"bot": botView(updated)}, nil
		},
	})

	s.registerTool(ToolDef{
		Name:          "bots_rotate_key",
		Description:   "Revoke existing API keys for a chatbot and issue a new one-time API key (admin only)",
		RequiredScope: ScopeBotsWrite,
		AdminOnly:     true,
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"bot_id"},
			"properties": map[string]any{
				"bot_id": map[string]any{"type": "string"},
			},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			botID, err := reqString(args, "bot_id")
			if err != nil {
				return nil, err
			}
			k, rawKey, err := s.RotateBotKey(botID, actor.UserID)
			if err != nil {
				return nil, err
			}
			return map[string]any{
				"key":     k,
				"api_key": rawKey,
			}, nil
		},
	})

	s.registerTool(ToolDef{
		Name:          "bots_delete",
		Description:   "Delete a chatbot, revoke all of its API keys, and disable its backing user/device (admin only)",
		RequiredScope: ScopeBotsWrite,
		AdminOnly:     true,
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"bot_id"},
			"properties": map[string]any{
				"bot_id": map[string]any{"type": "string"},
			},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			botID, err := reqString(args, "bot_id")
			if err != nil {
				return nil, err
			}
			botUserID, err := s.store.DeleteBot(botID, time.Now().Unix())
			if err != nil {
				return nil, err
			}
			if s.auth != nil {
				s.auth.RevokeWebSocketTicketsForUser(botUserID)
			}
			if s.hub != nil {
				s.hub.DisconnectUser(botUserID)
				s.hub.BroadcastEvent("room.member_removed", map[string]any{"user_id": botUserID}, "")
			}
			return map[string]any{"ok": true, "bot_id": botID, "user_id": botUserID}, nil
		},
	})

	s.registerTool(ToolDef{
		Name:          "bots_send_message",
		Description:   "Send a client-encrypted E2EE message on behalf of an enabled chatbot into an allowed channel",
		RequiredScope: ScopeChatWrite,
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"bot_id", "ciphertext", "nonce"},
			"properties": map[string]any{
				"bot_id":     map[string]any{"type": "string"},
				"message_id": map[string]any{"type": "string"},
				"channel_id": map[string]any{"type": "string"},
				"channel":    map[string]any{"type": "string"},
				"key_epoch":  map[string]any{"type": "integer", "minimum": 1},
				"ciphertext": map[string]any{"type": "string"},
				"nonce":      map[string]any{"type": "string"},
				"expires_at": map[string]any{"type": "integer"},
				"silent":     map[string]any{"type": "boolean"},
			},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			botID, err := reqString(args, "bot_id")
			if err != nil {
				return nil, err
			}
			if !actor.IsAdmin() && actor.BotID != botID {
				return nil, fmt.Errorf("%w: actor cannot send on behalf of bot %q", errForbidden, botID)
			}
			bot, err := s.store.GetBot(botID)
			if err != nil {
				return nil, err
			}
			if !bot.Enabled {
				return nil, fmt.Errorf("%w: bot %q is disabled", errForbidden, botID)
			}
			botActor := &Actor{
				KeyID:           actor.KeyID,
				KeyPrefix:       actor.KeyPrefix,
				UserID:          bot.UserID,
				DeviceID:        "bot-" + bot.BotID,
				Username:        bot.Username,
				Role:            "bot",
				BotID:           bot.BotID,
				Scopes:          newScopeMap(bot.Scopes),
				AllowedChannels: newChannelMap(intersectStrings(sliceFromSet(actor.AllowedChannels), bot.AllowedChannels)),
			}
			return s.sendMessageAs(botActor, bot.UserID, "bot-"+bot.BotID, "bot", args)
		},
	})

	s.registerTool(ToolDef{
		Name:          "bots_grant_room_keys",
		Description:   "Upload sealed room keys (X25519) for a chatbot so it can decrypt E2EE channel traffic (admin only)",
		RequiredScope: ScopeBotsWrite,
		AdminOnly:     true,
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"bot_id", "keys"},
			"properties": map[string]any{
				"bot_id": map[string]any{"type": "string"},
				"keys": map[string]any{
					"type": "array",
					"items": map[string]any{
						"type":     "object",
						"required": []string{"epoch", "encrypted_room_key"},
						"properties": map[string]any{
							"epoch":              map[string]any{"type": "integer", "minimum": 1},
							"encrypted_room_key": map[string]any{"type": "string"},
						},
					},
				},
			},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			botID, err := reqString(args, "bot_id")
			if err != nil {
				return nil, err
			}
			bot, err := s.store.GetBot(botID)
			if err != nil {
				return nil, err
			}
			if !bot.HasClientE2EEKey || len(bot.IdentityPubkey) != 32 {
				return nil, fmt.Errorf("%w: bot has no client-generated 32-byte E2EE identity_pubkey", errInvalidParams)
			}
			rawKeys, ok := args["keys"].([]any)
			if !ok || len(rawKeys) == 0 {
				return nil, fmt.Errorf("%w: keys array is required", errInvalidParams)
			}
			now := time.Now().Unix()
			toSave := make([]store.RoomKey, 0, len(rawKeys))
			for _, item := range rawKeys {
				m, ok := item.(map[string]any)
				if !ok {
					return nil, fmt.Errorf("%w: invalid key entry", errInvalidParams)
				}
				ep, hasEp, err := optInt(m, "epoch")
				if err != nil || !hasEp || ep < 1 {
					return nil, fmt.Errorf("%w: key epoch must be >= 1", errInvalidParams)
				}
				encKey, err := reqString(m, "encrypted_room_key")
				if err != nil {
					return nil, err
				}
				toSave = append(toSave, store.RoomKey{
					Epoch:            ep,
					UserID:           bot.UserID,
					EncryptedRoomKey: encKey,
					GrantedBy:        actor.UserID,
					CreatedAt:        now,
				})
			}
			if err := s.store.SaveRoomKeys(toSave); err != nil {
				return nil, err
			}
			s.broadcastEvent("room.key_updated", map[string]any{"granted_by": actor.UserID})
			return map[string]any{"ok": true, "bot_id": botID, "count": len(toSave)}, nil
		},
	})
}

func sliceFromSet(m map[string]struct{}) []string {
	if len(m) == 0 {
		return nil
	}
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

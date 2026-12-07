package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/google/uuid"

	"hypercord/server/internal/auth"
	"hypercord/server/internal/store"
)

// MaxMCPKeyExpiryHours caps key expiration to 10 years so hours*3600 can never overflow int64.
const MaxMCPKeyExpiryHours = 24 * 365 * 10

func (s *Server) registerPlatformTools() {
	s.registerTool(ToolDef{
		Name:          "whiteboard_list_boards",
		ModuleID:      "builtin.whiteboard",
		Description:   "List whiteboard board IDs",
		RequiredScope: ScopeWhiteboardRead,
		InputSchema: map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			boards, err := s.store.ListWhiteboardBoards()
			if err != nil {
				return nil, err
			}
			return map[string]any{"boards": boards}, nil
		},
	})

	s.registerTool(ToolDef{
		Name:          "whiteboard_get_elements",
		ModuleID:      "builtin.whiteboard",
		Description:   "List elements on a whiteboard board",
		RequiredScope: ScopeWhiteboardRead,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"board_id": map[string]any{"type": "string"},
			},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			boardID, _, err := optString(args, "board_id")
			if err != nil {
				return nil, err
			}
			if boardID == "" || len(boardID) > 64 {
				boardID = "default"
			}
			items, err := s.store.ListWhiteboardElements(boardID)
			if err != nil {
				return nil, err
			}
			return map[string]any{"board_id": boardID, "elements": items}, nil
		},
	})

	s.registerTool(ToolDef{
		Name:          "whiteboard_upsert_element",
		ModuleID:      "builtin.whiteboard",
		Description:   "Create or update a whiteboard element and broadcast wb.upsert",
		RequiredScope: ScopeWhiteboardWrite,
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"kind", "data"},
			"properties": map[string]any{
				"id":       map[string]any{"type": "string"},
				"board_id": map[string]any{"type": "string"},
				"kind":     map[string]any{"type": "string"},
				"data":     map[string]any{"type": "object"},
			},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			id, hasID, err := optString(args, "id")
			if err != nil {
				return nil, err
			}
			if !hasID || id == "" {
				id = uuid.NewString()
			} else if !validSafeID(id) {
				return nil, fmt.Errorf("%w: invalid element id", errInvalidParams)
			}
			boardID, _, err := optString(args, "board_id")
			if err != nil {
				return nil, err
			}
			if boardID == "" {
				boardID = "default"
			} else if len(boardID) > 64 || !validSafeID(boardID) {
				return nil, fmt.Errorf("%w: invalid board_id", errInvalidParams)
			}
			kind, err := reqString(args, "kind")
			if err != nil || len(kind) > 64 {
				return nil, fmt.Errorf("%w: invalid kind", errInvalidParams)
			}
			rawData, exists := args["data"]
			if !exists || rawData == nil {
				return nil, fmt.Errorf("%w: data object is required", errInvalidParams)
			}
			dataBytes, err := json.Marshal(rawData)
			if err != nil || len(dataBytes) > 128*1024 {
				return nil, fmt.Errorf("%w: invalid or oversized data", errInvalidParams)
			}
			now := time.Now().Unix()
			el := store.WhiteboardElement{
				ID:        id,
				BoardID:   boardID,
				Kind:      kind,
				DataJSON:  string(dataBytes),
				UpdatedBy: actor.UserID,
				UpdatedAt: now,
			}
			if err := s.store.UpsertWhiteboardElement(el); err != nil {
				return nil, err
			}
			s.broadcastEvent("wb.upsert", map[string]any{
				"id":         el.ID,
				"board_id":   el.BoardID,
				"kind":       el.Kind,
				"data":       json.RawMessage(el.DataJSON),
				"element":    json.RawMessage(el.DataJSON),
				"updated_by": el.UpdatedBy,
				"updated_at": el.UpdatedAt,
			})
			return map[string]any{"element": el}, nil
		},
	})

	s.registerTool(ToolDef{
		Name:          "whiteboard_delete_element",
		ModuleID:      "builtin.whiteboard",
		Description:   "Delete a whiteboard element and broadcast wb.delete",
		RequiredScope: ScopeWhiteboardWrite,
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"id"},
			"properties": map[string]any{
				"id":       map[string]any{"type": "string"},
				"board_id": map[string]any{"type": "string"},
			},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			id, err := reqString(args, "id")
			if err != nil || !validSafeID(id) {
				return nil, fmt.Errorf("%w: invalid element id", errInvalidParams)
			}
			boardID, _, err := optString(args, "board_id")
			if err != nil {
				return nil, err
			}
			if boardID == "" {
				boardID = "default"
			}
			if err := s.store.DeleteWhiteboardElement(id); err != nil {
				return nil, err
			}
			s.broadcastEvent("wb.delete", map[string]any{"id": id, "board_id": boardID, "from_user_id": actor.UserID})
			return map[string]any{"ok": true, "id": id, "board_id": boardID}, nil
		},
	})

	s.registerTool(ToolDef{
		Name:          "whiteboard_clear",
		ModuleID:      "builtin.whiteboard",
		Description:   "Clear all elements on a whiteboard board and broadcast wb.clear",
		RequiredScope: ScopeWhiteboardWrite,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"board_id": map[string]any{"type": "string"},
			},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			boardID, _, err := optString(args, "board_id")
			if err != nil {
				return nil, err
			}
			if boardID == "" {
				boardID = "default"
			}
			if err := s.store.ClearWhiteboard(boardID); err != nil {
				return nil, err
			}
			s.broadcastEvent("wb.clear", map[string]any{"board_id": boardID, "from_user_id": actor.UserID})
			return map[string]any{"ok": true, "board_id": boardID}, nil
		},
	})

	s.registerTool(ToolDef{
		Name:          "files_list",
		Description:   "List encrypted file blob metadata (all blobs for admin, own blobs otherwise)",
		RequiredScope: ScopeFilesRead,
		InputSchema: map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			now := time.Now().Unix()
			var blobs []store.Blob
			var err error
			if actor.IsAdmin() {
				blobs, err = s.store.ListCompleteBlobsAt(now)
			} else {
				blobs, err = s.store.ListCompleteBlobsForUserAt(actor.UserID, now)
			}
			if err != nil {
				return nil, err
			}
			if blobs == nil {
				blobs = []store.Blob{}
			}
			return map[string]any{"files": blobs}, nil
		},
	})

	s.registerTool(ToolDef{
		Name:          "files_quota",
		Description:   "Return current storage usage and configured quota",
		RequiredScope: ScopeFilesRead,
		InputSchema: map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			used, err := s.store.TotalStoredBytesAt(time.Now().Unix())
			if err != nil {
				return nil, err
			}
			return map[string]any{
				"used_bytes":  used,
				"quota_bytes": s.cfg.StorageQuotaBytes,
			}, nil
		},
	})

	s.registerTool(ToolDef{
		Name:          "files_delete",
		Description:   "Delete an encrypted file blob (uploader or admin only)",
		RequiredScope: ScopeFilesWrite,
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"blob_id"},
			"properties": map[string]any{
				"blob_id": map[string]any{"type": "string"},
			},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			blobID, err := reqString(args, "blob_id")
			if err != nil {
				return nil, err
			}
			if _, err := uuid.Parse(blobID); err != nil {
				return nil, fmt.Errorf("%w: invalid blob_id", errInvalidParams)
			}
			b, err := s.store.GetBlob(blobID)
			if err != nil {
				return nil, err
			}
			if !actor.IsAdmin() && b.UploaderUserID != actor.UserID {
				return nil, fmt.Errorf("%w: only uploader or admin can delete this file", errForbidden)
			}
			if actor.IsAdmin() {
				err = s.store.DeleteBlob(blobID)
			} else {
				err = s.store.DeleteBlobForUser(blobID, actor.UserID)
			}
			if err != nil {
				return nil, err
			}
			removeBlobFiles(s.store.DataDir, blobID, s.log)
			s.broadcastEvent("file.deleted", map[string]any{"blob_id": blobID})
			return map[string]any{"ok": true, "blob_id": blobID}, nil
		},
	})

	s.registerTool(ToolDef{
		Name:          "soundpad_list",
		Description:   "List soundpad audio clip metadata",
		ModuleID:      "builtin.soundpad",
		RequiredScope: ScopeSoundpadRead,
		InputSchema: map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			items, err := s.store.ListSoundpad()
			if err != nil {
				return nil, err
			}
			if items == nil {
				items = []store.SoundpadItem{}
			}
			return map[string]any{"items": items}, nil
		},
	})

	s.registerTool(ToolDef{
		Name:          "soundpad_delete",
		Description:   "Delete a soundpad audio clip (uploader or admin only)",
		ModuleID:      "builtin.soundpad",
		RequiredScope: ScopeSoundpadWrite,
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"sound_id"},
			"properties": map[string]any{
				"sound_id": map[string]any{"type": "string"},
			},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			soundID, err := reqString(args, "sound_id")
			if err != nil {
				return nil, err
			}
			if _, err := uuid.Parse(soundID); err != nil {
				return nil, fmt.Errorf("%w: invalid sound_id", errInvalidParams)
			}
			item, err := s.store.GetSoundpad(soundID)
			if err != nil {
				return nil, err
			}
			if !actor.IsAdmin() && item.CreatedBy != actor.UserID {
				return nil, fmt.Errorf("%w: only uploader or admin can delete this sound", errForbidden)
			}
			if actor.IsAdmin() {
				err = s.store.DeleteSoundpad(soundID)
			} else {
				err = s.store.DeleteSoundpadForUser(soundID, actor.UserID)
			}
			if err != nil {
				return nil, err
			}
			_ = os.Remove(filepath.Join(s.store.DataDir, "soundpad", soundID))
			return map[string]any{"ok": true, "sound_id": soundID}, nil
		},
	})

	s.registerTool(ToolDef{
		Name:          "platform_health",
		Description:   "Check HyperCord server health, initialization state, and user/bot limits",
		RequiredScope: ScopePlatformRead,
		InputSchema: map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			users, err := s.store.UserCount()
			if err != nil {
				return nil, err
			}
			bots, err := s.store.BotCount()
			if err != nil {
				return nil, err
			}
			return map[string]any{
				"ok":           true,
				"initialized":  users > 0,
				"active_users": users,
				"max_users":    s.cfg.MaxUsers,
				"bot_count":    bots,
				"max_bots":     s.cfg.MaxBots,
				"mcp_enabled":  s.cfg.MCPEnabled,
			}, nil
		},
	})

	s.registerTool(ToolDef{
		Name:          "platform_status",
		Description:   "Read runtime status summary (uptime, active WebSocket clients, message count)",
		RequiredScope: ScopePlatformRead,
		InputSchema: map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			msgCount, err := s.store.MessageCount()
			if err != nil {
				return nil, err
			}
			wsClients := 0
			if s.hub != nil {
				wsClients = len(s.hub.OnlineDeviceIDs())
			}
			return map[string]any{
				"uptime_sec":  int64(time.Since(s.startedAt).Seconds()),
				"ws_clients":  wsClients,
				"db_messages": msgCount,
			}, nil
		},
	})

	s.registerTool(ToolDef{
		Name:          "platform_metrics",
		Description:   "Read detailed server runtime metrics including legacy_bundle_accounts (admin only)",
		RequiredScope: ScopePlatformRead,
		AdminOnly:     true,
		InputSchema: map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			var ms runtime.MemStats
			runtime.ReadMemStats(&ms)
			allocMB := float64(ms.Alloc) / (1024 * 1024)
			sysMB := float64(ms.Sys) / (1024 * 1024)
			goroutines := runtime.NumGoroutine()
			msgCount, err := s.store.MessageCount()
			if err != nil {
				return nil, err
			}
			legacyBundles, err := s.store.LegacyBundleCount()
			if err != nil {
				return nil, err
			}
			wsClients := 0
			if s.hub != nil {
				wsClients = len(s.hub.OnlineDeviceIDs())
			}
			return map[string]any{
				"uptime_sec":             int64(time.Since(s.startedAt).Seconds()),
				"goroutines":             goroutines,
				"num_cpu":                runtime.NumCPU(),
				"alloc_mb":               float64(int(allocMB*10)) / 10,
				"sys_mb":                 float64(int(sysMB*10)) / 10,
				"ws_clients":             wsClients,
				"db_messages":            msgCount,
				"legacy_bundle_accounts": legacyBundles,
				"load_high":              goroutines > 500 || allocMB > 512,
			}, nil
		},
	})

	s.registerTool(ToolDef{
		Name:          "mcp_keys_list",
		Description:   "List MCP API keys metadata without secret material (admin only)",
		RequiredScope: ScopeKeysAdmin,
		AdminOnly:     true,
		InputSchema: map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			keys, err := s.store.ListMCPAPIKeys(actor.UserID, true)
			if err != nil {
				return nil, err
			}
			return map[string]any{
				"keys":                     keys,
				"bootstrap_key_configured": s.cfg.MCPBootstrapKeyValid(),
			}, nil
		},
	})

	s.registerTool(ToolDef{
		Name:          "mcp_keys_create",
		Description:   "Create a new scoped MCP API key for a user (admin only, secret returned once)",
		RequiredScope: ScopeKeysAdmin,
		AdminOnly:     true,
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"name"},
			"properties": map[string]any{
				"name":             map[string]any{"type": "string"},
				"owner_user_id":    map[string]any{"type": "string"},
				"scopes":           map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"preset":           map[string]any{"type": "string", "enum": []string{"readonly", "kanban", "bot", "operator", "admin"}},
				"allowed_channels": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"expires_in_hours": map[string]any{"type": "integer", "minimum": 1, "maximum": MaxMCPKeyExpiryHours},
				"e2ee_pubkey":      map[string]any{"type": "string", "description": "Optional 32-byte X25519 public key (base64url) generated locally for key-scoped Zero-Knowledge E2EE"},
			},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			name, err := reqString(args, "name")
			if err != nil {
				return nil, err
			}
			ownerID, hasOwner, err := optString(args, "owner_user_id")
			if err != nil {
				return nil, err
			}
			if !hasOwner || ownerID == "" {
				ownerID = actor.UserID
			}
			scopes, _, err := optStringSlice(args, "scopes")
			if err != nil {
				return nil, err
			}
			preset, _, err := optString(args, "preset")
			if err != nil {
				return nil, err
			}
			allowedChans, _, err := optStringSlice(args, "allowed_channels")
			if err != nil {
				return nil, err
			}
			expHours, hasExp, err := optInt(args, "expires_in_hours")
			if err != nil {
				return nil, err
			}
			if hasExp && (expHours < 1 || expHours > MaxMCPKeyExpiryHours) {
				return nil, fmt.Errorf("%w: expires_in_hours must be between 1 and %d", errInvalidParams, MaxMCPKeyExpiryHours)
			}
			e2eePub, _, err := optString(args, "e2ee_pubkey")
			if err != nil {
				return nil, err
			}
			k, rawKey, err := s.CreateMCPKeyForUserWithE2EE(actor.UserID, ownerID, name, scopes, preset, allowedChans, expHours, e2eePub)
			if err != nil {
				return nil, err
			}
			return map[string]any{"key": k, "api_key": rawKey}, nil
		},
	})

	s.registerTool(ToolDef{
		Name:          "mcp_keys_grant_room_keys",
		Description:   "Upload sealed E2EE room keys for a specific MCP API key (admin only)",
		RequiredScope: ScopeKeysAdmin,
		AdminOnly:     true,
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"key_id", "keys"},
			"properties": map[string]any{
				"key_id": map[string]any{"type": "string"},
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
			keyID, err := reqString(args, "key_id")
			if err != nil {
				return nil, err
			}
			existingKey, err := s.store.GetMCPAPIKeyByID(keyID)
			if err != nil {
				return nil, err
			}
			if existingKey.RevokedAt != nil || (existingKey.ExpiresAt != nil && *existingKey.ExpiresAt <= time.Now().Unix()) {
				return nil, fmt.Errorf("%w: cannot grant room keys to revoked or expired mcp key", errInvalidParams)
			}
			if existingKey.BotID != "" {
				return nil, fmt.Errorf("%w: use bots_grant_room_keys for bot accounts", errInvalidParams)
			}
			if len(existingKey.E2EEPubkey) != 32 {
				return nil, fmt.Errorf("%w: mcp key has no client-generated 32-byte e2ee_pubkey", errInvalidParams)
			}
			rawKeys, ok := args["keys"].([]any)
			if !ok || len(rawKeys) == 0 || len(rawKeys) > 1000 {
				return nil, fmt.Errorf("%w: keys array must contain 1..1000 items", errInvalidParams)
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
				if err != nil || len(encKey) > 4096 {
					return nil, fmt.Errorf("%w: invalid encrypted_room_key", errInvalidParams)
				}
				toSave = append(toSave, store.RoomKey{
					Epoch:            ep,
					UserID:           keyID,
					EncryptedRoomKey: encKey,
					GrantedBy:        actor.UserID,
					CreatedAt:        now,
				})
			}
			if err := s.store.SaveMCPKeyRoomKeys(keyID, toSave); err != nil {
				return nil, err
			}
			s.broadcastEvent("room.key_updated", map[string]any{"granted_by": actor.UserID, "key_id": keyID})
			return map[string]any{"ok": true, "key_id": keyID, "count": len(toSave)}, nil
		},
	})

	s.registerTool(ToolDef{
		Name:          "mcp_keys_revoke",
		Description:   "Revoke an MCP API key by key_id (admin only)",
		RequiredScope: ScopeKeysAdmin,
		AdminOnly:     true,
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"key_id"},
			"properties": map[string]any{
				"key_id": map[string]any{"type": "string"},
			},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			keyID, err := reqString(args, "key_id")
			if err != nil {
				return nil, err
			}
			existingKey, _ := s.store.GetMCPAPIKeyByID(keyID)
			if err := s.store.RevokeMCPAPIKey(keyID, time.Now().Unix()); err != nil {
				return nil, err
			}
			if s.auth != nil {
				s.auth.RevokeWebSocketTicketsForMCPKey(keyID)
				if existingKey.BotID != "" {
					s.auth.RevokeWebSocketTicketsForUser(existingKey.OwnerUserID)
				}
			}
			if s.hub != nil {
				s.hub.DisconnectDevice("mcp-" + keyID)
				if existingKey.BotID != "" {
					s.hub.DisconnectDevice("bot-" + existingKey.BotID)
				}
			}
			return map[string]any{"ok": true, "key_id": keyID}, nil
		},
	})
}

// CreateMCPKeyForUser creates a scoped MCP key for an active user and returns the record plus one-time raw secret.
func (s *Server) CreateMCPKeyForUser(createdBy, ownerUserID, name string, scopes []string, preset string, allowedChannels []string, expiresInHours int) (store.MCPAPIKey, string, error) {
	return s.CreateMCPKeyForUserWithE2EE(createdBy, ownerUserID, name, scopes, preset, allowedChannels, expiresInHours, "")
}

// CreateMCPKeyForUserWithE2EE creates a scoped MCP key with an optional client-generated 32-byte X25519 public key.
func (s *Server) CreateMCPKeyForUserWithE2EE(createdBy, ownerUserID, name string, scopes []string, preset string, allowedChannels []string, expiresInHours int, e2eePubkeyB64 string) (store.MCPAPIKey, string, error) {
	name = stringsTrimMax(name, 80)
	if name == "" {
		return store.MCPAPIKey{}, "", fmt.Errorf("%w: key name is required", errInvalidParams)
	}
	u, err := s.store.GetUserByID(ownerUserID)
	if err != nil {
		return store.MCPAPIKey{}, "", err
	}
	if u.Disabled {
		return store.MCPAPIKey{}, "", fmt.Errorf("%w: owner user is disabled", errInvalidParams)
	}
	resolved, err := ResolveScopes(scopes, preset)
	if err != nil {
		return store.MCPAPIKey{}, "", fmt.Errorf("%w: %v", errInvalidParams, err)
	}
	if err := ValidateMemberAssignableScopes(u.Role, resolved); err != nil {
		return store.MCPAPIKey{}, "", fmt.Errorf("%w: %v", errForbidden, err)
	}
	var e2eePub []byte
	trimmedPub := stringsTrim(e2eePubkeyB64)
	if trimmedPub != "" {
		e2eePub, err = decodeB64Any(trimmedPub)
		if err != nil || len(e2eePub) != 32 {
			return store.MCPAPIKey{}, "", fmt.Errorf("%w: e2ee_pubkey must decode to 32 bytes", errInvalidParams)
		}
	}

	rawKey, prefix, hash, err := auth.NewMCPAPIKey()
	if err != nil {
		return store.MCPAPIKey{}, "", err
	}
	if expiresInHours < 0 || expiresInHours > MaxMCPKeyExpiryHours {
		return store.MCPAPIKey{}, "", fmt.Errorf("%w: expires_in_hours must be between 1 and %d (or omitted)", errInvalidParams, MaxMCPKeyExpiryHours)
	}
	now := time.Now().Unix()
	var exp *int64
	if expiresInHours > 0 {
		v := now + int64(expiresInHours)*3600
		exp = &v
	}
	if allowedChannels == nil {
		allowedChannels = []string{}
	}
	k := store.MCPAPIKey{
		KeyID:           uuid.NewString(),
		Name:            name,
		KeyPrefix:       prefix,
		KeyHash:         hash,
		OwnerUserID:     u.UserID,
		Scopes:          resolved,
		AllowedChannels: allowedChannels,
		E2EEPubkey:      e2eePub,
		E2EEPubkeyB64:   trimmedPub,
		CreatedBy:       createdBy,
		CreatedAt:       now,
		ExpiresAt:       exp,
	}
	if err := s.store.CreateMCPAPIKey(k); err != nil {
		return store.MCPAPIKey{}, "", err
	}
	return k, rawKey, nil
}

func stringsTrimMax(v string, maxRunes int) string {
	r := []rune(stringsTrim(v))
	if len(r) > maxRunes {
		return string(r[:maxRunes])
	}
	return string(r)
}

func stringsTrim(v string) string {
	for len(v) > 0 && (v[0] == ' ' || v[0] == '\t' || v[0] == '\n' || v[0] == '\r') {
		v = v[1:]
	}
	for len(v) > 0 && (v[len(v)-1] == ' ' || v[len(v)-1] == '\t' || v[len(v)-1] == '\n' || v[len(v)-1] == '\r') {
		v = v[:len(v)-1]
	}
	return v
}

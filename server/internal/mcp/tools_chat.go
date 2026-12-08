package mcp

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"hypercord/server/internal/store"
)

func (s *Server) registerChatTools() {
	s.registerTool(ToolDef{
		Name:          "channels_list",
		Description:   "List HyperCord text channels accessible to the authenticated key",
		RequiredScope: ScopeChannelsRead,
		InputSchema: map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			chs, err := s.store.ListAccessibleChannels(actor.UserID, actor.Role)
			if err != nil {
				return nil, err
			}
			if actor.AllowedChannels != nil {
				filtered := make([]store.Channel, 0, len(chs))
				for _, c := range chs {
					if _, ok := actor.AllowedChannels[c.ChannelID]; ok {
						filtered = append(filtered, c)
					}
				}
				chs = filtered
			}
			return map[string]any{"channels": chs}, nil
		},
	})

	s.registerTool(ToolDef{
		Name:          "channels_create",
		Description:   "Create a new text channel with optional allowed_users ACL (admin only)",
		RequiredScope: ScopeChannelsWrite,
		AdminOnly:     true,
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"name"},
			"properties": map[string]any{
				"name":          map[string]any{"type": "string", "minLength": 1, "maxLength": 32},
				"allowed_users": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			name, err := reqString(args, "name")
			if err != nil {
				return nil, err
			}
			if len([]rune(name)) < 1 || len([]rune(name)) > 32 {
				return nil, fmt.Errorf("%w: channel name must be 1..32 characters", errInvalidParams)
			}
			allowedUsers, _, err := optStringSlice(args, "allowed_users")
			if err != nil {
				return nil, err
			}
			if allowedUsers == nil {
				allowedUsers = []string{}
			}
			ch := store.Channel{
				ChannelID:    uuid.NewString()[:8],
				Name:         name,
				CreatedBy:    actor.UserID,
				CreatedAt:    time.Now().Unix(),
				AllowedUsers: allowedUsers,
			}
			if err := s.store.CreateChannelWithACL(ch); err != nil {
				return nil, err
			}
			s.broadcastEvent("channel.updated", map[string]any{})
			return map[string]any{"channel": ch}, nil
		},
	})

	s.registerTool(ToolDef{
		Name:          "channels_update",
		Description:   "Rename a channel and/or update its allowed_users ACL (admin only)",
		RequiredScope: ScopeChannelsWrite,
		AdminOnly:     true,
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"channel_id"},
			"properties": map[string]any{
				"channel_id":    map[string]any{"type": "string"},
				"name":          map[string]any{"type": "string", "minLength": 1, "maxLength": 32},
				"allowed_users": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			channelID, err := reqString(args, "channel_id")
			if err != nil {
				return nil, err
			}
			cur, err := s.store.GetChannel(channelID)
			if err != nil {
				return nil, err
			}
			name := cur.Name
			if v, has, err := optString(args, "name"); err != nil {
				return nil, err
			} else if has {
				if v == "" || len([]rune(v)) > 32 {
					return nil, fmt.Errorf("%w: channel name must be 1..32 characters", errInvalidParams)
				}
				name = v
			}
			allowedUsers, hasAllowed, err := optStringSlice(args, "allowed_users")
			if err != nil {
				return nil, err
			}
			if !hasAllowed {
				if err := s.store.UpdateChannelName(channelID, name); err != nil {
					return nil, err
				}
			} else {
				if err := s.store.UpdateChannel(channelID, name, allowedUsers); err != nil {
					return nil, err
				}
			}
			s.broadcastEvent("channel.updated", map[string]any{})
			updated, err := s.store.GetChannel(channelID)
			if err != nil {
				return map[string]any{"ok": true}, nil
			}
			return map[string]any{"channel": updated}, nil
		},
	})

	s.registerTool(ToolDef{
		Name:          "channels_delete",
		Description:   "Delete a non-default text channel (admin only)",
		RequiredScope: ScopeChannelsWrite,
		AdminOnly:     true,
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"channel_id"},
			"properties": map[string]any{
				"channel_id": map[string]any{"type": "string"},
			},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			channelID, err := reqString(args, "channel_id")
			if err != nil {
				return nil, err
			}
			if err := s.store.DeleteChannel(channelID); err != nil {
				return nil, err
			}
			s.broadcastEvent("channel.updated", map[string]any{})
			return map[string]any{"ok": true, "channel_id": channelID}, nil
		},
	})

	s.registerTool(ToolDef{
		Name:          "chat_list_messages",
		Description:   "Fetch encrypted message envelopes from an accessible channel (by channel_id or #name) with cursor pagination",
		RequiredScope: ScopeChatRead,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"channel":    map[string]any{"type": "string", "description": "Channel ID or name (e.g. 'general' or '#kanban-log')"},
				"channel_id": map[string]any{"type": "string"},
				"before_seq": map[string]any{"type": "integer", "minimum": 0},
				"after_seq":  map[string]any{"type": "integer", "minimum": 0},
				"limit":      map[string]any{"type": "integer", "minimum": 1, "maximum": 200},
			},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			channelID, err := s.resolveChannelArg(args, "general")
			if err != nil {
				return nil, err
			}
			allowed, err := actor.CanAccessChannel(s.store, channelID)
			if errors.Is(err, store.ErrNotFound) || (err == nil && !allowed) {
				return nil, fmt.Errorf("%w: channel not accessible", errForbidden)
			}
			if err != nil {
				return nil, err
			}
			beforeSeq, _, err := optInt64(args, "before_seq")
			if err != nil {
				return nil, err
			}
			afterSeq, hasAfter, err := optInt64(args, "after_seq")
			if err != nil {
				return nil, err
			}
			limit, hasLimit, err := optInt(args, "limit")
			if err != nil {
				return nil, err
			}
			if !hasLimit || limit <= 0 || limit > 200 {
				limit = 50
			}

			var msgs []store.Message
			var hasMore bool
			var readStates map[string]int64
			forward := hasAfter && afterSeq >= 0 && beforeSeq == 0
			if !actor.IsBootstrap {
				seq := beforeSeq
				if forward {
					seq = afterSeq
				}
				msgs, hasMore, readStates, err = s.store.ListMessageHistoryForMCPKey(channelID, actor.UserID, actor.Role, store.MCPMessageAuthority{
					KeyID: actor.KeyID, KeyHash: actor.keyHash, BotID: actor.BotID,
				}, seq, limit, forward)
				if errors.Is(err, store.ErrMCPAuthorityDenied) || errors.Is(err, store.ErrChannelAccessDenied) {
					return nil, errForbidden
				}
			} else if forward {
				msgs, hasMore, err = s.store.ListMessagesAfterChannelForUser(channelID, actor.UserID, actor.Role, afterSeq, limit)
			} else {
				msgs, hasMore, err = s.store.ListMessagesBeforeForUser(channelID, actor.UserID, actor.Role, beforeSeq, limit)
			}
			if err != nil {
				return nil, err
			}
			if msgs == nil {
				msgs = []store.Message{}
			}
			if actor.IsBootstrap {
				readStates, _ = s.store.ListChannelReads(channelID)
			}
			if readStates == nil {
				readStates = map[string]int64{}
			}
			return map[string]any{
				"channel_id":  channelID,
				"messages":    msgs,
				"has_more":    hasMore,
				"read_states": readStates,
			}, nil
		},
	})

	s.registerTool(ToolDef{
		Name:          "chat_get_message",
		Description:   "Fetch a single encrypted message envelope by message_id (respecting channel ACL)",
		RequiredScope: ScopeChatRead,
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"message_id"},
			"properties": map[string]any{
				"message_id": map[string]any{"type": "string"},
			},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			messageID, err := reqString(args, "message_id")
			if err != nil || !validSafeID(messageID) {
				return nil, fmt.Errorf("%w: invalid message_id", errInvalidParams)
			}
			if !actor.IsBootstrap {
				msg, err := s.store.GetMessageForMCPKey(messageID, actor.UserID, actor.Role, store.MCPMessageAuthority{
					KeyID: actor.KeyID, KeyHash: actor.keyHash, BotID: actor.BotID,
				}, actor.AllowedChannels)
				if errors.Is(err, store.ErrMCPAuthorityDenied) || errors.Is(err, store.ErrChannelAccessDenied) {
					return nil, errForbidden
				}
				if err != nil {
					return nil, err
				}
				return map[string]any{"message": msg}, nil
			}
			msg, err := s.store.GetMessageByID(messageID)
			if err != nil {
				return nil, err
			}
			allowed, err := actor.CanAccessChannel(s.store, msg.ChannelID)
			if err != nil {
				return nil, err
			}
			if !allowed {
				return nil, fmt.Errorf("%w: channel not accessible", errForbidden)
			}
			return map[string]any{"message": msg}, nil
		},
	})

	s.registerTool(ToolDef{
		Name:          "room_keys_list",
		Description:   "Fetch sealed E2EE room keys granted to the authenticated MCP key, bot, or user",
		RequiredScope: ScopeChatRead,
		InputSchema: map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			keys, keyScope, _, err := s.loadActorRoomKeys(actor, true)
			if err != nil {
				return nil, err
			}
			if keys == nil {
				keys = []store.RoomKey{}
			}
			latestEpoch := 0
			for _, rk := range keys {
				if rk.Epoch > latestEpoch {
					latestEpoch = rk.Epoch
				}
			}
			return map[string]any{
				"user_id":      actor.UserID,
				"device_id":    actor.DeviceID,
				"key_scope":    keyScope,
				"latest_epoch": latestEpoch,
				"keys":         keys,
			}, nil
		},
	})

	s.registerTool(ToolDef{
		Name:          "chat_send_message",
		Description:   "Send a client-encrypted E2EE message envelope into an accessible channel (by channel_id or #name; idempotent by message_id)",
		RequiredScope: ScopeChatWrite,
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"ciphertext", "nonce"},
			"properties": map[string]any{
				"message_id":       map[string]any{"type": "string"},
				"channel":          map[string]any{"type": "string", "description": "Channel ID or name (e.g. 'general' or '#kanban-log')"},
				"channel_id":       map[string]any{"type": "string"},
				"sender_device_id": map[string]any{"type": "string"},
				"key_epoch":        map[string]any{"type": "integer", "minimum": 1},
				"ciphertext":       map[string]any{"type": "string"},
				"nonce":            map[string]any{"type": "string"},
				"expires_at":       map[string]any{"type": "integer"},
				"silent":           map[string]any{"type": "boolean"},
			},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			return s.sendMessageAs(actor, actor, actor.UserID, actor.DeviceID, actor.Role, args)
		},
	})

	s.registerTool(ToolDef{
		Name:          "chat_edit_message",
		Description:   "Edit an existing E2EE message owned by the acting user/bot",
		RequiredScope: ScopeChatWrite,
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"message_id", "ciphertext", "nonce"},
			"properties": map[string]any{
				"message_id": map[string]any{"type": "string"},
				"ciphertext": map[string]any{"type": "string"},
				"nonce":      map[string]any{"type": "string"},
			},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			messageID, err := reqString(args, "message_id")
			if err != nil || !validSafeID(messageID) {
				return nil, fmt.Errorf("%w: invalid message_id", errInvalidParams)
			}
			ct, err := reqString(args, "ciphertext")
			if err != nil || len(ct) > 256*1024 {
				return nil, fmt.Errorf("%w: invalid ciphertext", errInvalidParams)
			}
			nonce, err := reqString(args, "nonce")
			if err != nil || len(nonce) > 128 {
				return nil, fmt.Errorf("%w: invalid nonce", errInvalidParams)
			}
			channelID, err := s.store.GetMessageChannelID(messageID)
			if err != nil {
				return nil, err
			}
			if ok, err := actor.CanAccessChannel(s.store, channelID); err != nil {
				return nil, err
			} else if !ok {
				return nil, fmt.Errorf("%w: channel not accessible", errForbidden)
			}
			now := time.Now().Unix()
			if actor.IsBootstrap {
				err = s.store.EditMessageForUser(messageID, actor.UserID, actor.Role, ct, nonce, now)
			} else {
				err = s.store.EditMessageForMCPKey(messageID, actor.UserID, actor.Role, store.MCPMessageAuthority{
					KeyID: actor.KeyID, KeyHash: actor.keyHash, BotID: actor.BotID,
				}, ct, nonce, now)
			}
			if errors.Is(err, store.ErrMCPAuthorityDenied) {
				return nil, errForbidden
			}
			if err != nil {
				return nil, err
			}
			s.broadcastChannelEvent(channelID, "msg.edit", map[string]any{
				"message_id": messageID,
				"ciphertext": ct,
				"nonce":      nonce,
				"edited_at":  now,
			})
			return map[string]any{"ok": true, "message_id": messageID, "edited_at": now}, nil
		},
	})

	s.registerTool(ToolDef{
		Name:          "chat_delete_message",
		Description:   "Delete an accessible own or other-user message according to the acting user's current permissions",
		RequiredScope: ScopeChatWrite,
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"message_id"},
			"properties": map[string]any{
				"message_id": map[string]any{"type": "string"},
			},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			messageID, err := reqString(args, "message_id")
			if err != nil || !validSafeID(messageID) {
				return nil, fmt.Errorf("%w: invalid message_id", errInvalidParams)
			}
			channelID, err := s.store.GetMessageChannelID(messageID)
			if err != nil {
				return nil, err
			}
			if ok, err := actor.CanAccessChannel(s.store, channelID); err != nil {
				return nil, err
			} else if !ok {
				return nil, fmt.Errorf("%w: channel not accessible", errForbidden)
			}
			if actor.IsBootstrap {
				err = s.store.DeleteMessageForUser(messageID, actor.UserID, actor.Role)
			} else {
				err = s.store.DeleteMessageForMCPKey(messageID, actor.UserID, actor.Role, store.MCPMessageAuthority{
					KeyID: actor.KeyID, KeyHash: actor.keyHash, BotID: actor.BotID,
				})
			}
			if errors.Is(err, store.ErrMCPAuthorityDenied) {
				return nil, errForbidden
			}
			if err != nil {
				return nil, err
			}
			s.broadcastChannelEvent(channelID, "msg.delete", map[string]any{"message_id": messageID})
			return map[string]any{"ok": true, "message_id": messageID}, nil
		},
	})

	s.registerTool(ToolDef{
		Name:          "chat_pin_message",
		Description:   "Pin or unpin a message in an accessible channel",
		RequiredScope: ScopeChatWrite,
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"message_id", "pinned"},
			"properties": map[string]any{
				"message_id": map[string]any{"type": "string"},
				"pinned":     map[string]any{"type": "boolean"},
			},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			messageID, err := reqString(args, "message_id")
			if err != nil || !validSafeID(messageID) {
				return nil, fmt.Errorf("%w: invalid message_id", errInvalidParams)
			}
			pinned, hasPinned, err := optBool(args, "pinned")
			if err != nil || !hasPinned {
				return nil, fmt.Errorf("%w: pinned boolean is required", errInvalidParams)
			}
			channelID, err := s.store.GetMessageChannelID(messageID)
			if err != nil {
				return nil, err
			}
			if ok, err := actor.CanAccessChannel(s.store, channelID); err != nil {
				return nil, err
			} else if !ok {
				return nil, fmt.Errorf("%w: channel not accessible", errForbidden)
			}
			if actor.IsBootstrap {
				err = s.store.PinMessageForUser(messageID, actor.UserID, actor.Role, pinned)
			} else {
				err = s.store.PinMessageForMCPKey(messageID, actor.UserID, actor.Role, store.MCPMessageAuthority{
					KeyID: actor.KeyID, KeyHash: actor.keyHash, BotID: actor.BotID,
				}, pinned)
			}
			if errors.Is(err, store.ErrMCPAuthorityDenied) {
				return nil, errForbidden
			}
			if err != nil {
				return nil, err
			}
			s.broadcastChannelEvent(channelID, "msg.pin", map[string]any{"message_id": messageID, "pinned": pinned})
			return map[string]any{"ok": true, "message_id": messageID, "pinned": pinned}, nil
		},
	})

	s.registerTool(ToolDef{
		Name:          "chat_toggle_reaction",
		Description:   "Toggle an emoji reaction on a message in an accessible channel",
		RequiredScope: ScopeChatWrite,
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"message_id", "emoji"},
			"properties": map[string]any{
				"message_id": map[string]any{"type": "string"},
				"emoji":      map[string]any{"type": "string", "minLength": 1, "maxLength": 32},
			},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			messageID, err := reqString(args, "message_id")
			if err != nil || !validSafeID(messageID) {
				return nil, fmt.Errorf("%w: invalid message_id", errInvalidParams)
			}
			emoji, err := reqString(args, "emoji")
			if err != nil || len(emoji) > 32 {
				return nil, fmt.Errorf("%w: invalid emoji", errInvalidParams)
			}
			channelID, err := s.store.GetMessageChannelID(messageID)
			if err != nil {
				return nil, err
			}
			if ok, err := actor.CanAccessChannel(s.store, channelID); err != nil {
				return nil, err
			} else if !ok {
				return nil, fmt.Errorf("%w: channel not accessible", errForbidden)
			}
			var active bool
			if actor.IsBootstrap {
				active, err = s.store.ToggleReactionForUser(messageID, actor.UserID, actor.Role, emoji)
			} else {
				active, err = s.store.ToggleReactionForMCPKey(messageID, actor.UserID, actor.Role, store.MCPMessageAuthority{
					KeyID: actor.KeyID, KeyHash: actor.keyHash, BotID: actor.BotID,
				}, emoji)
			}
			if errors.Is(err, store.ErrMCPAuthorityDenied) {
				return nil, errForbidden
			}
			if err != nil {
				return nil, err
			}
			s.broadcastChannelEvent(channelID, "msg.react", map[string]any{
				"message_id": messageID,
				"user_id":    actor.UserID,
				"emoji":      emoji,
				"active":     active,
			})
			return map[string]any{"ok": true, "message_id": messageID, "emoji": emoji, "active": active}, nil
		},
	})

	s.registerTool(ToolDef{
		Name:          "chat_toggle_todo",
		Description:   "Toggle a todo checklist item on a message",
		RequiredScope: ScopeChatWrite,
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"message_id", "item_idx", "done"},
			"properties": map[string]any{
				"message_id": map[string]any{"type": "string"},
				"item_idx":   map[string]any{"type": "integer", "minimum": 0, "maximum": 1000},
				"done":       map[string]any{"type": "boolean"},
			},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			messageID, err := reqString(args, "message_id")
			if err != nil || !validSafeID(messageID) {
				return nil, fmt.Errorf("%w: invalid message_id", errInvalidParams)
			}
			itemIdx, hasIdx, err := optInt(args, "item_idx")
			if err != nil || !hasIdx || itemIdx < 0 || itemIdx > 1000 {
				return nil, fmt.Errorf("%w: item_idx must be 0..1000", errInvalidParams)
			}
			done, hasDone, err := optBool(args, "done")
			if err != nil || !hasDone {
				return nil, fmt.Errorf("%w: done boolean is required", errInvalidParams)
			}
			channelID, err := s.store.GetMessageChannelID(messageID)
			if err != nil {
				return nil, err
			}
			if ok, err := actor.CanAccessChannel(s.store, channelID); err != nil {
				return nil, err
			} else if !ok {
				return nil, fmt.Errorf("%w: channel not accessible", errForbidden)
			}
			if actor.IsBootstrap {
				err = s.store.SetTodoCheckForUser(messageID, itemIdx, done, actor.UserID, actor.Role)
			} else {
				err = s.store.SetTodoCheckForMCPKey(messageID, itemIdx, done, actor.UserID, actor.Role, store.MCPMessageAuthority{
					KeyID: actor.KeyID, KeyHash: actor.keyHash, BotID: actor.BotID,
				})
			}
			if errors.Is(err, store.ErrMCPAuthorityDenied) {
				return nil, errForbidden
			}
			if err != nil {
				return nil, err
			}
			s.broadcastChannelEvent(channelID, "msg.todo.toggle", map[string]any{
				"message_id": messageID,
				"item_idx":   itemIdx,
				"done":       done,
				"user_id":    actor.UserID,
			})
			return map[string]any{"ok": true, "message_id": messageID, "item_idx": itemIdx, "done": done}, nil
		},
	})

	s.registerTool(ToolDef{
		Name:          "chat_mark_read",
		Description:   "Update read cursor up_to_seq for a channel",
		RequiredScope: ScopeChatWrite,
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"channel_id", "up_to_seq"},
			"properties": map[string]any{
				"channel_id": map[string]any{"type": "string"},
				"channel":    map[string]any{"type": "string"},
				"up_to_seq":  map[string]any{"type": "integer", "minimum": 1},
			},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			channelID, err := s.resolveChannelArg(args, "")
			if err != nil {
				return nil, err
			}
			if channelID == "" {
				return nil, fmt.Errorf("%w: channel_id is required", errInvalidParams)
			}
			upToSeq, hasSeq, err := optInt64(args, "up_to_seq")
			if err != nil || !hasSeq || upToSeq <= 0 {
				return nil, fmt.Errorf("%w: up_to_seq must be positive", errInvalidParams)
			}
			if ok, err := actor.CanAccessChannel(s.store, channelID); err != nil || !ok {
				return nil, fmt.Errorf("%w: channel not found or not accessible", errForbidden)
			}
			var committedSeq int64
			if actor.IsBootstrap {
				committedSeq, err = s.store.UpsertChannelReadForUser(channelID, actor.UserID, actor.Role, upToSeq)
			} else {
				committedSeq, err = s.store.UpsertChannelReadForMCPKey(channelID, actor.UserID, actor.Role, store.MCPMessageAuthority{
					KeyID: actor.KeyID, KeyHash: actor.keyHash, BotID: actor.BotID,
				}, upToSeq)
			}
			if errors.Is(err, store.ErrMCPAuthorityDenied) {
				return nil, errForbidden
			}
			if errors.Is(err, store.ErrReadCursorOutOfRange) {
				return nil, fmt.Errorf("%w: %v", errInvalidParams, err)
			}
			if err != nil {
				return nil, err
			}
			s.broadcastChannelEvent(channelID, "msg.read", map[string]any{
				"channel_id": channelID,
				"up_to_seq":  committedSeq,
				"user_id":    actor.UserID,
			})
			return map[string]any{"ok": true, "channel_id": channelID, "up_to_seq": committedSeq}, nil
		},
	})

	s.registerTool(ToolDef{
		Name:          "chat_trigger_fx",
		Description:   "Trigger a visual effect (pee, doodoo, megadoodoo, goyda) in an accessible channel",
		RequiredScope: ScopeFXTrigger,
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"effect"},
			"properties": map[string]any{
				"effect":     map[string]any{"type": "string", "enum": []string{"pee", "doodoo", "megadoodoo", "goyda"}},
				"channel_id": map[string]any{"type": "string"},
				"channel":    map[string]any{"type": "string"},
			},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			effect, err := reqString(args, "effect")
			if err != nil {
				return nil, err
			}
			effect = strings.TrimPrefix(strings.ToLower(effect), "/")
			switch effect {
			case "pee", "doodoo", "megadoodoo", "goyda":
			default:
				return nil, fmt.Errorf("%w: unsupported effect %q", errInvalidParams, effect)
			}
			channelID, err := s.resolveChannelArg(args, "general")
			if err != nil {
				return nil, err
			}
			if ok, err := actor.CanAccessChannel(s.store, channelID); err != nil || !ok {
				return nil, fmt.Errorf("%w: channel not found or not accessible", errForbidden)
			}
			s.broadcastChannelEvent(channelID, "fx.trigger", map[string]any{
				"from_user_id": actor.UserID,
				"effect":       effect,
				"channel_id":   channelID,
			})
			return map[string]any{"ok": true, "effect": effect, "channel_id": channelID}, nil
		},
	})
}

func (s *Server) resolveChannelArg(args map[string]any, defaultChannel string) (string, error) {
	ref, hasRef, err := optString(args, "channel_id")
	if err != nil {
		return "", err
	}
	if !hasRef || ref == "" {
		ref, hasRef, err = optString(args, "channel")
		if err != nil {
			return "", err
		}
	}
	if !hasRef || ref == "" {
		return defaultChannel, nil
	}
	if len(ref) > 128 {
		return "", fmt.Errorf("%w: channel_id too long", errInvalidParams)
	}
	if ch, err := s.store.GetChannelByNameOrID(ref); err == nil {
		return ch.ChannelID, nil
	}
	return ref, nil
}

func (s *Server) sendMessageAs(initiator, actor *Actor, senderUserID, defaultDeviceID, senderRole string, args map[string]any) (any, error) {
	channelID, err := s.resolveChannelArg(args, "general")
	if err != nil {
		return nil, err
	}
	if ok, err := actor.CanAccessChannel(s.store, channelID); err != nil || !ok {
		return nil, fmt.Errorf("%w: channel not found or not accessible", errForbidden)
	}

	messageID, hasMID, err := optString(args, "message_id")
	if err != nil {
		return nil, err
	}
	if !hasMID || messageID == "" {
		messageID = uuid.NewString()
	} else if !validSafeID(messageID) {
		return nil, fmt.Errorf("%w: invalid message_id", errInvalidParams)
	}

	deviceID, hasDev, err := optString(args, "sender_device_id")
	if err != nil {
		return nil, err
	}
	if !hasDev || deviceID == "" {
		deviceID = defaultDeviceID
	} else {
		if !validSafeID(deviceID) {
			return nil, fmt.Errorf("%w: invalid sender_device_id", errInvalidParams)
		}
		if deviceID != defaultDeviceID {
			if actor.BotID != "" || senderRole == "bot" {
				return nil, fmt.Errorf("%w: bots must use their assigned device_id", errForbidden)
			}
			dev, devErr := s.store.GetDevice(deviceID)
			if devErr != nil || dev.Revoked || dev.UserID != senderUserID {
				return nil, fmt.Errorf("%w: sender_device_id does not belong to an active device of the acting user", errForbidden)
			}
		}
	}

	ct, err := reqString(args, "ciphertext")
	if err != nil || len(ct) > 256*1024 {
		return nil, fmt.Errorf("%w: invalid ciphertext", errInvalidParams)
	}
	nonce, err := reqString(args, "nonce")
	if err != nil || len(nonce) > 128 {
		return nil, fmt.Errorf("%w: invalid nonce", errInvalidParams)
	}
	epoch, hasEpoch, err := optInt(args, "key_epoch")
	if err != nil {
		return nil, err
	}
	if !hasEpoch {
		epoch = 1
	}
	if epoch < 1 {
		return nil, fmt.Errorf("%w: key_epoch must be >= 1", errInvalidParams)
	}

	var expiresAt *int64
	if exp, hasExp, err := optInt64(args, "expires_at"); err != nil {
		return nil, err
	} else if hasExp && exp > 0 {
		expiresAt = &exp
	}
	silent, _, err := optBool(args, "silent")
	if err != nil {
		return nil, err
	}

	now := time.Now().Unix()
	msg := store.Message{
		MessageID:      messageID,
		ChannelID:      channelID,
		SenderUserID:   senderUserID,
		SenderDeviceID: deviceID,
		KeyEpoch:       epoch,
		Ciphertext:     ct,
		Nonce:          nonce,
		CreatedAt:      now,
		ExpiresAt:      expiresAt,
		Silent:         silent,
	}
	var seq int64
	var inserted bool
	if !initiator.IsBootstrap && actor.BotID != "" {
		seq, inserted, err = s.store.InsertMessageForMCPBotKey(msg, store.MCPBotSendAuthority{
			KeyID: initiator.KeyID, KeyHash: initiator.keyHash,
			InitiatorUserID: initiator.UserID, InitiatorRole: initiator.Role,
			InitiatorBotID: initiator.BotID, TargetBotID: actor.BotID,
		})
	} else if !initiator.IsBootstrap {
		seq, inserted, err = s.store.InsertMessageForMCPUserKey(msg, senderRole, initiator.KeyID, initiator.keyHash)
	} else {
		seq, inserted, err = s.store.InsertMessageForUser(msg, senderRole)
	}
	if errors.Is(err, store.ErrMCPAuthorityDenied) {
		return nil, errForbidden
	}
	if err != nil {
		return nil, err
	}
	msg.Seq = seq
	if inserted {
		s.broadcastChannelEvent(msg.ChannelID, "msg.new", map[string]any{
			"seq":              msg.Seq,
			"message_id":       msg.MessageID,
			"channel_id":       msg.ChannelID,
			"sender_user_id":   msg.SenderUserID,
			"sender_device_id": msg.SenderDeviceID,
			"key_epoch":        msg.KeyEpoch,
			"ciphertext":       msg.Ciphertext,
			"nonce":            msg.Nonce,
			"created_at":       msg.CreatedAt,
			"expires_at":       msg.ExpiresAt,
			"silent":           silent,
		})
	}
	return map[string]any{
		"message_id":       msg.MessageID,
		"seq":              msg.Seq,
		"inserted":         inserted,
		"channel_id":       msg.ChannelID,
		"sender_user_id":   msg.SenderUserID,
		"sender_device_id": msg.SenderDeviceID,
		"key_epoch":        msg.KeyEpoch,
	}, nil
}

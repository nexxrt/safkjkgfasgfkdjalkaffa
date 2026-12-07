package ws

import (
	"encoding/json"
	"math"
	"strings"
	"time"

	"hypercord/server/internal/store"
)

const (
	wsModuleWhiteboardID = "builtin.whiteboard"
	wsModuleSoundpadID   = "builtin.soundpad"
)

// RegisterWhiteboardWSModule binds whiteboard WebSocket events dynamically onto the Hub
// so Core ws.Hub stays decoupled from whiteboard persistence and event schemas.
func RegisterWhiteboardWSModule(h *Hub) {
	if h == nil {
		return
	}
	h.RegisterModuleWSHandler(wsModuleWhiteboardID, "board.draw", func(hub *Hub, c *Client, _ string, payload json.RawMessage) {
		if _, perms, active := hub.liveClientAccess(c); !active || !perms.CanUseWhiteboard {
			return
		}
		var p map[string]any
		if err := json.Unmarshal(payload, &p); err != nil {
			return
		}
		channelID, _ := p["channel_id"].(string)
		if !hub.canAccessChannel(c, channelID) {
			return
		}
		p["from_user_id"] = c.UserID
		hub.BroadcastChannelEvent(channelID, "board.draw", p, c.DeviceID)
	})

	h.RegisterModuleWSHandler(wsModuleWhiteboardID, "board.clear", func(hub *Hub, c *Client, _ string, payload json.RawMessage) {
		if _, perms, active := hub.liveClientAccess(c); !active || !perms.CanUseWhiteboard {
			return
		}
		var p map[string]any
		if err := json.Unmarshal(payload, &p); err != nil || p == nil {
			return
		}
		channelID, _ := p["channel_id"].(string)
		if !hub.canAccessChannel(c, channelID) {
			return
		}
		p["from_user_id"] = c.UserID
		hub.BroadcastChannelEvent(channelID, "board.clear", p, "")
	})

	h.RegisterModuleWSHandler(wsModuleWhiteboardID, "wb.upsert", func(hub *Hub, c *Client, _ string, payload json.RawMessage) {
		if _, perms, active := hub.liveClientAccess(c); !active || !perms.CanUseWhiteboard {
			return
		}
		var p struct {
			ID       string          `json:"id"`
			BoardID  string          `json:"board_id"`
			Kind     string          `json:"kind"`
			DataJSON json.RawMessage `json:"data"`
			Element  json.RawMessage `json:"element"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return
		}
		if len(p.DataJSON) == 0 && len(p.Element) > 0 {
			p.DataJSON = p.Element
			var inner struct {
				ID   string `json:"id"`
				Kind string `json:"kind"`
			}
			_ = json.Unmarshal(p.Element, &inner)
			if p.ID == "" {
				p.ID = inner.ID
			}
			if p.Kind == "" {
				p.Kind = inner.Kind
			}
		}
		if p.BoardID == "" {
			p.BoardID = "default"
		}
		if len(p.BoardID) > 64 || !validWSID(p.ID) || p.Kind == "" || len(p.DataJSON) == 0 || len(p.DataJSON) > 128*1024 {
			return
		}
		now := time.Now().Unix()
		el := store.WhiteboardElement{
			ID:        p.ID,
			BoardID:   p.BoardID,
			Kind:      p.Kind,
			DataJSON:  string(p.DataJSON),
			UpdatedBy: c.UserID,
			UpdatedAt: now,
		}
		if hub.store == nil {
			return
		}
		if err := hub.store.UpsertWhiteboardElement(el); err != nil {
			return
		}
		hub.BroadcastEvent("wb.upsert", map[string]any{
			"id":         el.ID,
			"board_id":   el.BoardID,
			"kind":       el.Kind,
			"data":       json.RawMessage(el.DataJSON),
			"element":    json.RawMessage(el.DataJSON),
			"updated_by": el.UpdatedBy,
			"updated_at": el.UpdatedAt,
		}, c.DeviceID)
	})

	h.RegisterModuleWSHandler(wsModuleWhiteboardID, "wb.delete", func(hub *Hub, c *Client, _ string, payload json.RawMessage) {
		if _, perms, active := hub.liveClientAccess(c); !active || !perms.CanUseWhiteboard {
			return
		}
		var p struct {
			ID      string `json:"id"`
			BoardID string `json:"board_id"`
		}
		if err := json.Unmarshal(payload, &p); err != nil || !validWSID(p.ID) {
			return
		}
		if p.BoardID == "" {
			p.BoardID = "default"
		}
		if hub.store != nil {
			_ = hub.store.DeleteWhiteboardElement(p.ID)
		}
		hub.BroadcastEvent("wb.delete", map[string]any{"id": p.ID, "board_id": p.BoardID, "from_user_id": c.UserID}, c.DeviceID)
	})

	h.RegisterModuleWSHandler(wsModuleWhiteboardID, "wb.clear", func(hub *Hub, c *Client, _ string, payload json.RawMessage) {
		if _, perms, active := hub.liveClientAccess(c); !active || !perms.CanUseWhiteboard {
			return
		}
		var p struct {
			BoardID string `json:"board_id"`
		}
		_ = json.Unmarshal(payload, &p)
		if p.BoardID == "" {
			p.BoardID = "default"
		}
		if hub.store != nil {
			_ = hub.store.ClearWhiteboard(p.BoardID)
		}
		hub.BroadcastEvent("wb.clear", map[string]any{"board_id": p.BoardID, "from_user_id": c.UserID}, "")
	})

	h.RegisterModuleWSHandler(wsModuleWhiteboardID, "wb.cursor", func(hub *Hub, c *Client, _ string, payload json.RawMessage) {
		var p struct {
			BoardID string  `json:"board_id"`
			X       float64 `json:"x"`
			Y       float64 `json:"y"`
		}
		if err := json.Unmarshal(payload, &p); err != nil || math.IsNaN(p.X) || math.IsNaN(p.Y) {
			return
		}
		if p.BoardID == "" {
			p.BoardID = "default"
		}
		hub.BroadcastEvent("wb.cursor", map[string]any{
			"board_id": p.BoardID,
			"user_id":  c.UserID,
			"x":        p.X,
			"y":        p.Y,
		}, c.DeviceID)
	})
}

// RegisterSoundpadWSModule binds Soundpad WebSocket playback triggers onto the Hub
// with automatic enabled-state gating under builtin.soundpad.
func RegisterSoundpadWSModule(h *Hub) {
	if h == nil {
		return
	}
	h.RegisterModuleWSHandler(wsModuleSoundpadID, "soundpad.trigger", func(hub *Hub, c *Client, _ string, payload json.RawMessage) {
		if _, perms, active := hub.liveClientAccess(c); !active || !perms.CanTriggerFX {
			return
		}
		var p struct {
			Effect    string `json:"effect"`
			ChannelID string `json:"channel_id"`
			SoundID   string `json:"sound_id,omitempty"`
			SoundName string `json:"sound_name,omitempty"`
		}
		if err := json.Unmarshal(payload, &p); err != nil ||
			len(p.ChannelID) == 0 || len(p.ChannelID) > 128 ||
			strings.TrimSpace(p.SoundID) == "" || len(p.SoundID) > 128 ||
			len(p.SoundName) > 256 ||
			!hub.canAccessChannel(c, p.ChannelID) {
			return
		}
		hub.BroadcastChannelEvent(p.ChannelID, "fx.trigger", map[string]any{
			"from_user_id": c.UserID,
			"effect":       "soundpad",
			"channel_id":   p.ChannelID,
			"sound_id":     p.SoundID,
			"sound_name":   p.SoundName,
		}, "")
	})
}

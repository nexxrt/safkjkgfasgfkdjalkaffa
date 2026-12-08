package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"hypercord/server/internal/auth"
	"hypercord/server/internal/config"
	"hypercord/server/internal/kanban"
	"hypercord/server/internal/store"
	"hypercord/server/internal/ws"
)

const (
	// ProtocolVersion is the default supported MCP specification version.
	ProtocolVersion = "2024-11-05"
	// ProtocolVersionStreamable is the newer Streamable HTTP MCP specification version.
	ProtocolVersionStreamable = "2025-03-26"
	// MaxRequestBytes limits HTTP MCP request payloads to 256 KiB.
	MaxRequestBytes int64 = 256 * 1024

	codeParseError     = -32700
	codeInvalidRequest = -32600
	codeMethodNotFound = -32601
	codeInvalidParams  = -32602
	codeInternalError  = -32603
	codeForbidden      = -32003
	codeModuleDisabled = -32004
)

// Request represents an incoming JSON-RPC 2.0 request or notification.
type Request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// Response represents a JSON-RPC 2.0 response.
type Response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

// RPCError carries a structured JSON-RPC 2.0 error.
type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

type toolHandler func(ctx context.Context, actor *Actor, args map[string]any) (any, error)

// ToolDef describes a single MCP tool and its authorization policy.
type ToolDef struct {
	Name          string
	Description   string
	ModuleID      string // Owning HyperCord module ID (empty = Core)
	RequiredScope string
	AdminOnly     bool
	InputSchema   map[string]any
	Handler       toolHandler
}

var (
	errInvalidParams = errors.New("invalid params")
	errForbidden     = errors.New("forbidden")
)

// Server implements HyperCord's scoped, key-authenticated MCP server.
type Server struct {
	cfg           config.Config
	store         *store.Store
	auth          *auth.Manager
	hub           *ws.Hub
	log           *slog.Logger
	startedAt     time.Time
	originAllowed func(*http.Request, string) bool
	moduleMu      sync.RWMutex
	moduleEnabled func(string) bool
	kanban        *kanban.Service
	tools         map[string]ToolDef
	toolOrder     []string
}

// SetKanbanService injects the shared builtin.kanban domain service so REST and MCP share one owner.
func (s *Server) SetKanbanService(svc *kanban.Service) {
	if svc != nil {
		s.kanban = svc
	}
}

// SetModuleEnabledChecker binds HyperCord's module registry state check so disabled modules
// are atomically hidden from tools/list and rejected by tools/call.
func (s *Server) SetModuleEnabledChecker(fn func(string) bool) {
	s.moduleMu.Lock()
	s.moduleEnabled = fn
	s.moduleMu.Unlock()
}

func (s *Server) isModuleEnabled(moduleID string) bool {
	if moduleID == "" {
		return true
	}
	s.moduleMu.RLock()
	fn := s.moduleEnabled
	s.moduleMu.RUnlock()
	if fn == nil {
		return true
	}
	return fn(moduleID)
}

// NewServer constructs an MCP Server wired to HyperCord's store, auth manager, and WebSocket hub.
func NewServer(
	cfg config.Config,
	st *store.Store,
	am *auth.Manager,
	hub *ws.Hub,
	log *slog.Logger,
	originAllowed func(*http.Request, string) bool,
) *Server {
	if log == nil {
		log = slog.Default()
	}
	s := &Server{
		cfg:           cfg,
		store:         st,
		auth:          am,
		hub:           hub,
		log:           log,
		startedAt:     time.Now(),
		originAllowed: originAllowed,
		tools:         make(map[string]ToolDef),
	}
	s.kanban = kanban.NewService(st, func(eventType string, payload map[string]any) {
		s.broadcastEvent(eventType, payload)
	}, func() bool {
		return s.isModuleEnabled("builtin.kanban")
	})
	s.registerSelfTools()
	s.registerKanbanTools()
	s.registerUserTools()
	s.registerChatTools()
	s.registerBotTools()
	s.registerPlatformTools()
	return s
}

func (s *Server) registerSelfTools() {
	s.registerTool(ToolDef{
		Name:          "mcp_whoami",
		Description:   "Inspect the authenticated MCP actor, scopes, channel allowlist, device_id, and available E2EE room-key epochs",
		RequiredScope: "",
		InputSchema: map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			scopes := make([]string, 0, len(actor.Scopes))
			for sc := range actor.Scopes {
				scopes = append(scopes, sc)
			}
			sortStrings(scopes)
			allowedChans := actor.ChannelGrant()
			channelAccess := "unrestricted"
			if allowedChans != nil {
				channelAccess = "restricted"
				if len(allowedChans) == 0 {
					channelAccess = "none"
				}
			}
			sortStrings(allowedChans)
			if allowedChans == nil {
				allowedChans = []string{}
			}
			keys, keyScope, keyProvisioned, err := s.loadActorRoomKeys(actor, false)
			if err != nil {
				return nil, err
			}
			epochs := make([]int, 0, len(keys))
			latestEpoch := 0
			for _, rk := range keys {
				epochs = append(epochs, rk.Epoch)
				if rk.Epoch > latestEpoch {
					latestEpoch = rk.Epoch
				}
			}
			return map[string]any{
				"key_id":           actor.KeyID,
				"key_prefix":       actor.KeyPrefix,
				"user_id":          actor.UserID,
				"username":         actor.Username,
				"role":             actor.Role,
				"bot_id":           actor.BotID,
				"device_id":        actor.DeviceID,
				"is_bootstrap":     actor.IsBootstrap,
				"scopes":           scopes,
				"allowed_channels": allowedChans,
				"channel_access":   channelAccess,
				"e2ee_ready":       keyProvisioned && len(epochs) > 0,
				"e2ee_key_scope":   keyScope,
				"e2ee_epochs":      epochs,
				"latest_epoch":     latestEpoch,
			}, nil
		},
	})

	s.registerTool(ToolDef{
		Name:          "ws_create_ticket",
		Description:   "Issue a single-use short-lived WebSocket ticket for real-time event-driven bot/MCP subscriptions (/ws?ticket=...)",
		RequiredScope: "",
		InputSchema: map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			if s.auth == nil {
				return nil, fmt.Errorf("websocket auth unavailable")
			}
			if !actor.CanSubscribeWebSocket() {
				return nil, fmt.Errorf("%w: at least one read scope is required for WebSocket subscription", errForbidden)
			}
			ticket, expiresAt, err := actor.NewWebSocketTicket(s.auth)
			if err != nil {
				return nil, err
			}
			return map[string]any{
				"ticket":     ticket,
				"expires_at": expiresAt.Unix(),
				"ws_path":    "/ws?ticket=" + ticket,
			}, nil
		},
	})
}

func (s *Server) loadActorRoomKeys(actor *Actor, requireRead bool) ([]store.RoomKey, string, bool, error) {
	if actor == nil || s.store == nil {
		return nil, "none", false, errForbidden
	}
	if actor.IsBootstrap {
		return nil, "none", false, nil
	}
	keys, scope, provisioned, err := s.store.LoadMCPRoomKeys(actor.UserID, actor.Role, store.MCPMessageAuthority{
		KeyID: actor.KeyID, KeyHash: actor.keyHash, BotID: actor.BotID,
	}, actor.HasScope(ScopeChatRead), requireRead)
	if errors.Is(err, store.ErrMCPAuthorityDenied) {
		return nil, "none", false, errForbidden
	}
	if err != nil {
		return nil, "none", false, err
	}
	return keys, scope, provisioned, nil
}

func sortStrings(items []string) {
	for i := 1; i < len(items); i++ {
		for j := i; j > 0 && items[j] < items[j-1]; j-- {
			items[j], items[j-1] = items[j-1], items[j]
		}
	}
}

func (s *Server) registerTool(def ToolDef) {
	if _, exists := s.tools[def.Name]; !exists {
		s.toolOrder = append(s.toolOrder, def.Name)
	}
	s.tools[def.Name] = def
}

func (s *Server) toolPermitted(actor *Actor, def ToolDef) bool {
	if actor == nil {
		return false
	}
	if def.ModuleID != "" && !s.isModuleEnabled(def.ModuleID) {
		return false
	}
	if def.AdminOnly && !actor.IsAdmin() {
		return false
	}
	return actor.HasScope(def.RequiredScope)
}

func (s *Server) listToolsForActor(actor *Actor) []map[string]any {
	out := make([]map[string]any, 0, len(s.toolOrder))
	for _, name := range s.toolOrder {
		def := s.tools[name]
		if !s.toolPermitted(actor, def) {
			continue
		}
		out = append(out, map[string]any{
			"name":        def.Name,
			"description": def.Description,
			"inputSchema": def.InputSchema,
		})
	}
	return out
}

// HandleRPC processes a single JSON-RPC 2.0 request on behalf of an authenticated Actor.
func (s *Server) HandleRPC(ctx context.Context, actor *Actor, req Request, clientIP string) *Response {
	if req.JSONRPC != "2.0" || strings.TrimSpace(req.Method) == "" {
		return &Response{
			JSONRPC: "2.0",
			ID:      normalizeRPCID(req.ID),
			Error:   &RPCError{Code: codeInvalidRequest, Message: "invalid jsonrpc request"},
		}
	}

	switch req.Method {
	case "initialize":
		negotiated := ProtocolVersion
		if len(req.Params) > 0 {
			var p struct {
				ProtocolVersion string `json:"protocolVersion"`
			}
			if json.Unmarshal(req.Params, &p) == nil && p.ProtocolVersion == ProtocolVersionStreamable {
				negotiated = ProtocolVersionStreamable
			}
		}
		return &Response{
			JSONRPC: "2.0",
			ID:      normalizeRPCID(req.ID),
			Result: map[string]any{
				"protocolVersion": negotiated,
				"capabilities": map[string]any{
					"tools": map[string]any{"listChanged": false},
				},
				"serverInfo": map[string]any{
					"name":    "hypercord-mcp",
					"version": "2.1.0",
				},
			},
		}

	case "notifications/initialized":
		return nil

	case "ping":
		return &Response{
			JSONRPC: "2.0",
			ID:      normalizeRPCID(req.ID),
			Result:  map[string]any{},
		}

	case "tools/list":
		return &Response{
			JSONRPC: "2.0",
			ID:      normalizeRPCID(req.ID),
			Result: map[string]any{
				"tools": s.listToolsForActor(actor),
			},
		}

	case "tools/call":
		var params struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if len(req.Params) == 0 || json.Unmarshal(req.Params, &params) != nil || strings.TrimSpace(params.Name) == "" {
			return &Response{
				JSONRPC: "2.0",
				ID:      normalizeRPCID(req.ID),
				Error:   &RPCError{Code: codeInvalidParams, Message: "tools/call requires tool name"},
			}
		}
		if params.Arguments == nil {
			params.Arguments = map[string]any{}
		}
		def, exists := s.tools[params.Name]
		if !exists {
			s.audit(actor, params.Name, "unknown_tool", clientIP)
			return &Response{
				JSONRPC: "2.0",
				ID:      normalizeRPCID(req.ID),
				Error:   &RPCError{Code: codeMethodNotFound, Message: fmt.Sprintf("unknown tool: %s", params.Name)},
			}
		}
		if def.ModuleID != "" && !s.isModuleEnabled(def.ModuleID) {
			s.audit(actor, params.Name, "module_disabled", clientIP)
			return &Response{
				JSONRPC: "2.0",
				ID:      normalizeRPCID(req.ID),
				Error:   &RPCError{Code: codeModuleDisabled, Message: fmt.Sprintf("module %q is disabled", def.ModuleID)},
			}
		}
		if !s.toolPermitted(actor, def) {
			s.audit(actor, params.Name, "denied_scope", clientIP)
			msg := fmt.Sprintf("insufficient scope or admin role required: tool %q requires scope %q", def.Name, def.RequiredScope)
			if def.AdminOnly {
				msg += " (admin only)"
			}
			return &Response{
				JSONRPC: "2.0",
				ID:      normalizeRPCID(req.ID),
				Error:   &RPCError{Code: codeForbidden, Message: msg},
			}
		}
		res, err := def.Handler(ctx, actor, params.Arguments)
		if err != nil {
			outcome := "error"
			if errors.Is(err, errForbidden) {
				outcome = "forbidden"
			} else if errors.Is(err, errInvalidParams) {
				outcome = "invalid_params"
			}
			s.audit(actor, params.Name, outcome, clientIP)
			return &Response{
				JSONRPC: "2.0",
				ID:      normalizeRPCID(req.ID),
				Result: map[string]any{
					"isError": true,
					"content": []map[string]any{{"type": "text", "text": err.Error()}},
				},
			}
		}
		s.audit(actor, params.Name, "ok", clientIP)
		b, err := json.MarshalIndent(res, "", "  ")
		if err != nil {
			return &Response{
				JSONRPC: "2.0",
				ID:      normalizeRPCID(req.ID),
				Error:   &RPCError{Code: codeInternalError, Message: "failed to encode tool result"},
			}
		}
		return &Response{
			JSONRPC: "2.0",
			ID:      normalizeRPCID(req.ID),
			Result: map[string]any{
				"content": []map[string]any{{"type": "text", "text": string(b)}},
			},
		}

	default:
		// JSON-RPC 2.0 §4.1: notifications (requests without "id") MUST NOT receive an error response.
		if len(req.ID) == 0 {
			return nil
		}
		return &Response{
			JSONRPC: "2.0",
			ID:      normalizeRPCID(req.ID),
			Error:   &RPCError{Code: codeMethodNotFound, Message: "method not found"},
		}
	}
}

func normalizeRPCID(id json.RawMessage) json.RawMessage {
	if len(id) == 0 {
		return json.RawMessage("null")
	}
	return id
}

func (s *Server) audit(actor *Actor, toolName, outcome, ip string) {
	if s.log == nil {
		return
	}
	keyID := ""
	keyPrefix := ""
	actorUserID := ""
	botID := ""
	if actor != nil {
		keyID = actor.KeyID
		keyPrefix = actor.KeyPrefix
		actorUserID = actor.UserID
		botID = actor.BotID
	}
	s.log.Info("mcp.tool_call",
		"key_id", keyID,
		"key_prefix", keyPrefix,
		"actor_user_id", actorUserID,
		"bot_id", botID,
		"tool", toolName,
		"outcome", outcome,
		"ip", ip,
	)
}

func (s *Server) broadcastEvent(eventType string, payload any) {
	if s.hub != nil {
		s.hub.BroadcastEvent(eventType, payload, "")
	}
}

func (s *Server) broadcastChannelEvent(channelID, eventType string, payload any) {
	if s.hub != nil {
		s.hub.BroadcastChannelEvent(channelID, eventType, payload, "")
	}
}

func reqString(args map[string]any, key string) (string, error) {
	raw, exists := args[key]
	if !exists {
		return "", fmt.Errorf("%w: %s is required", errInvalidParams, key)
	}
	s, ok := raw.(string)
	if !ok {
		return "", fmt.Errorf("%w: %s must be a string", errInvalidParams, key)
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return "", fmt.Errorf("%w: %s must not be empty", errInvalidParams, key)
	}
	return s, nil
}

func optString(args map[string]any, key string) (string, bool, error) {
	raw, exists := args[key]
	if !exists || raw == nil {
		return "", false, nil
	}
	s, ok := raw.(string)
	if !ok {
		return "", true, fmt.Errorf("%w: %s must be a string", errInvalidParams, key)
	}
	return strings.TrimSpace(s), true, nil
}

func optInt(args map[string]any, key string) (int, bool, error) {
	raw, exists := args[key]
	if !exists || raw == nil {
		return 0, false, nil
	}
	f, ok := raw.(float64)
	if !ok || f != float64(int(f)) {
		return 0, true, fmt.Errorf("%w: %s must be an integer", errInvalidParams, key)
	}
	return int(f), true, nil
}

func optInt64(args map[string]any, key string) (int64, bool, error) {
	raw, exists := args[key]
	if !exists || raw == nil {
		return 0, false, nil
	}
	f, ok := raw.(float64)
	if !ok || f != float64(int64(f)) {
		return 0, true, fmt.Errorf("%w: %s must be an integer", errInvalidParams, key)
	}
	return int64(f), true, nil
}

func optBool(args map[string]any, key string) (bool, bool, error) {
	raw, exists := args[key]
	if !exists || raw == nil {
		return false, false, nil
	}
	b, ok := raw.(bool)
	if !ok {
		return false, true, fmt.Errorf("%w: %s must be a boolean", errInvalidParams, key)
	}
	return b, true, nil
}

func optStringSlice(args map[string]any, key string) ([]string, bool, error) {
	raw, exists := args[key]
	if !exists || raw == nil {
		return nil, false, nil
	}
	arr, ok := raw.([]any)
	if !ok {
		return nil, true, fmt.Errorf("%w: %s must be an array of strings", errInvalidParams, key)
	}
	out := make([]string, 0, len(arr))
	for _, item := range arr {
		s, ok := item.(string)
		if !ok {
			return nil, true, fmt.Errorf("%w: %s items must be strings", errInvalidParams, key)
		}
		s = strings.TrimSpace(s)
		if s != "" {
			out = append(out, s)
		}
	}
	return out, true, nil
}

func validSafeID(value string) bool {
	if len(value) == 0 || len(value) > 64 {
		return false
	}
	for _, r := range value {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

func removeBlobFiles(dataDir, blobID string, log *slog.Logger) {
	parsed, err := uuid.Parse(blobID)
	if err != nil || parsed.String() != strings.ToLower(blobID) {
		if log != nil {
			log.Warn("skip blob cleanup for invalid identifier", "blob_id", blobID)
		}
		return
	}
	blobPath := filepath.Join(dataDir, "blobs", blobID[:2], blobID)
	if err := os.Remove(blobPath); err != nil && !errors.Is(err, os.ErrNotExist) && log != nil {
		log.Warn("remove blob file failed", "blob_id", blobID, "err", err)
	}
	_ = os.RemoveAll(filepath.Join(dataDir, "uploads", blobID))
	_ = os.Remove(filepath.Dir(blobPath))
}

// CanSubscribeWebSocket is the shared admission policy for both ticket routes
// and redemption. A write-only grant cannot subscribe to events.
func (a *Actor) CanSubscribeWebSocket() bool {
	return a.HasScope(ScopeChatRead) || a.HasScope(ScopeKanbanRead) ||
		a.HasScope(ScopePlatformRead) || a.HasScope(ScopeWhiteboardRead) ||
		a.HasScope(ScopeUsersRead) || a.HasScope(ScopeChannelsRead)
}

// NewWebSocketTicket retains the private credential binding without exposing
// it in an RPC or REST response.
func (a *Actor) NewWebSocketTicket(am *auth.Manager) (string, time.Time, error) {
	if a == nil || am == nil || !a.CanSubscribeWebSocket() {
		return "", time.Time{}, auth.ErrWSTicketUnauthorized
	}
	if !a.IsBootstrap && a.keyHash == "" {
		return "", time.Time{}, auth.ErrWSTicketUnauthorized
	}
	scopes := make([]string, 0, len(a.Scopes))
	for sc := range a.Scopes {
		scopes = append(scopes, sc)
	}
	return am.NewMCPWebSocketTicket(a.UserID, a.DeviceID, a.Role, a.KeyID, a.keyHash, a.BotID, scopes, a.ChannelGrant())
}

// RedeemWebSocketGrant validates stored credentials and narrows the issued
// scopes and channel grant. It cannot broaden any issued grant.
func (s *Server) RedeemWebSocketGrant(t auth.WebSocketTicket) ([]string, []string, error) {
	scopes, channels, err := s.CurrentWebSocketGrant(t)
	if err != nil {
		return nil, nil, err
	}
	if !t.ExpiresAt.After(time.Now()) {
		return nil, nil, errForbidden
	}
	return scopes, channels, nil
}

// CurrentWebSocketGrant rechecks the credential ceiling of an established
// connection. The single-use ticket deadline is not a connection lifetime.
func (s *Server) CurrentWebSocketGrant(t auth.WebSocketTicket) ([]string, []string, error) {
	k, bot, err := s.store.MCPWebSocketGrants(t.MCPKeyID, t.MCPKeyHash, t.MCPBotID, t.UserID, t.DeviceID, t.Role)
	if err != nil {
		return nil, nil, err
	}
	scopes := intersectScopes(t.Scopes, k.Scopes)
	channels := newChannelMap(k.AllowedChannels)
	if bot != nil {
		scopes = intersectScopes(scopes, bot.Scopes)
		channels = intersectChannelGrants(channels, newChannelMap(bot.AllowedChannels))
	}
	// Unlike persisted empty lists, an issued non-nil empty grant denies all.
	var issued map[string]struct{}
	if t.AllowedChannels != nil {
		issued = make(map[string]struct{}, len(t.AllowedChannels))
		for _, ch := range t.AllowedChannels {
			issued[ch] = struct{}{}
		}
	}
	actor := &Actor{Scopes: newScopeMap(scopes), AllowedChannels: intersectChannelGrants(issued, channels)}
	if !actor.CanSubscribeWebSocket() {
		return nil, nil, errForbidden
	}
	return scopes, actor.ChannelGrant(), nil
}

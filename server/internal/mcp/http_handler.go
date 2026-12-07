package mcp

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"hypercord/server/internal/auth"
)

// ServeHTTP handles Streamable HTTP MCP requests on /mcp with strict API-key authentication.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !s.cfg.MCPEnabled {
		writeHTTPJSONError(w, http.StatusNotFound, "mcp endpoint is disabled")
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")

	if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" && s.originAllowed != nil {
		if !s.originAllowed(r, origin) {
			writeHTTPJSONError(w, http.StatusForbidden, "origin not allowed")
			return
		}
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeHTTPJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	// Never accept secret credentials in URL query strings.
	q := r.URL.Query()
	if q.Has("api_key") || q.Has("key") || q.Has("token") {
		writeHTTPJSONError(w, http.StatusUnauthorized, "credentials must be sent in headers, not query parameters")
		return
	}

	ip := auth.ClientIP(r)
	if s.auth != nil && !s.auth.CheckMCPAuthFailureLimit(ip) {
		writeHTTPJSONError(w, http.StatusTooManyRequests, "too many failed mcp authentication attempts")
		return
	}

	rawKey := extractHeaderKey(r)
	if IsLeakedCompositeKey(rawKey) {
		if s.auth != nil {
			s.auth.RecordMCPAuthFailure(ip)
		}
		if s.log != nil {
			s.log.Warn("mcp.leaked_composite_key_rejected", "ip", ip, "key_prefix", safeKeyPrefix(rawKey))
		}
		writeHTTPJSONError(w, http.StatusBadRequest, "composite E2EE key (hcmcp2_...) must not be sent directly over HTTP; use hypercord-mcp local bridge which strips the E2EE seed locally, and revoke/rotate this key")
		return
	}
	actor, err := s.authenticateKey(rawKey)
	if err != nil {
		if s.auth != nil {
			s.auth.RecordMCPAuthFailure(ip)
		}
		if s.log != nil {
			s.log.Warn("mcp.auth_failed", "ip", ip, "err", err.Error())
		}
		writeHTTPJSONError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	if s.auth != nil && !s.auth.AllowMCPRequest(ip, actor.KeyPrefix) {
		writeHTTPJSONError(w, http.StatusTooManyRequests, "mcp rate limit exceeded")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, MaxRequestBytes)
	rawBody, err := io.ReadAll(r.Body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeHTTPJSONError(w, http.StatusRequestEntityTooLarge, "request body too large")
			return
		}
		writeHTTPJSONError(w, http.StatusBadRequest, "failed to read request body")
		return
	}

	req, rpcErr := ParseRPCRequest(rawBody)
	if rpcErr != nil {
		writeRPCJSON(w, http.StatusOK, &Response{
			JSONRPC: "2.0",
			ID:      json.RawMessage("null"),
			Error:   rpcErr,
		})
		return
	}

	resp := s.HandleRPC(r.Context(), actor, req, ip)
	if resp == nil {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	if req.Method == "initialize" {
		if m, ok := resp.Result.(map[string]any); ok {
			if pv, ok := m["protocolVersion"].(string); ok && pv != "" {
				w.Header().Set("MCP-Protocol-Version", pv)
			}
		}
	}
	writeRPCJSON(w, http.StatusOK, resp)
}

// IsLeakedCompositeKey detects a local composite E2EE key (hcmcp2_<id>_<secret>.<seed>)
// mistakenly sent directly over HTTP to the server.
func IsLeakedCompositeKey(rawKey string) bool {
	k := strings.TrimSpace(rawKey)
	if k == "" {
		return false
	}
	if strings.HasPrefix(k, "hcmcp2_") {
		return true
	}
	return strings.HasPrefix(k, "hcmcp_") && strings.Contains(k, ".")
}

func safeKeyPrefix(rawKey string) string {
	k := strings.TrimSpace(rawKey)
	if dot := strings.IndexByte(k, '.'); dot >= 0 {
		k = k[:dot]
	}
	parts := strings.SplitN(k, "_", 3)
	if len(parts) >= 2 {
		return parts[0] + "_" + parts[1]
	}
	if len(k) > 12 {
		return k[:12]
	}
	return k
}

// AuthenticateKey validates an MCP API key header value and returns the resolved Actor.
func (s *Server) AuthenticateKey(rawKey string) (*Actor, error) {
	if IsLeakedCompositeKey(rawKey) {
		return nil, errors.New("composite E2EE key must not be sent directly to the server")
	}
	return s.authenticateKey(rawKey)
}

// ParseRPCRequest strictly decodes a single JSON-RPC 2.0 object and rejects trailing data.
func ParseRPCRequest(rawBody []byte) (Request, *RPCError) {
	var req Request
	dec := json.NewDecoder(bytes.NewReader(rawBody))
	if err := dec.Decode(&req); err != nil {
		return Request{}, &RPCError{Code: codeParseError, Message: "parse error"}
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return Request{}, &RPCError{Code: codeParseError, Message: "trailing data after JSON-RPC payload"}
	}
	return req, nil
}

func extractHeaderKey(r *http.Request) string {
	if h := strings.TrimSpace(r.Header.Get("Authorization")); len(h) >= 7 && strings.EqualFold(h[:7], "bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return strings.TrimSpace(r.Header.Get("X-MCP-API-Key"))
}

func (s *Server) authenticateKey(rawKey string) (*Actor, error) {
	if rawKey == "" {
		return nil, errors.New("missing mcp api key")
	}

	if s.cfg.MCPBootstrapKeyValid() && auth.ConstantTimeEqual(rawKey, s.cfg.MCPBootstrapKey) {
		actor := s.bootstrapActor()
		if s.log != nil {
			s.log.Warn("mcp.bootstrap_key_used",
				"actor_user_id", actor.UserID,
				"initialized", actor.UserID != "mcp-bootstrap-admin",
			)
		}
		return actor, nil
	}

	keyHash := auth.HashString(rawKey)
	k, err := s.store.GetMCPAPIKeyByHash(keyHash)
	if err != nil {
		return nil, errors.New("invalid mcp api key")
	}
	now := time.Now().Unix()
	if k.RevokedAt != nil {
		return nil, errors.New("mcp api key revoked")
	}
	if k.ExpiresAt != nil && *k.ExpiresAt <= now {
		return nil, errors.New("mcp api key expired")
	}

	u, err := s.store.GetUserByID(k.OwnerUserID)
	if err != nil || u.Disabled {
		return nil, errors.New("key owner disabled or missing")
	}

	effectiveScopes := k.Scopes
	allowedChannels := k.AllowedChannels
	deviceID := "mcp-" + k.KeyID

	if k.BotID != "" {
		bot, err := s.store.GetBot(k.BotID)
		if err != nil || !bot.Enabled || bot.UserID != u.UserID {
			return nil, errors.New("bot disabled or missing")
		}
		if len(bot.Scopes) > 0 {
			effectiveScopes = intersectScopes(effectiveScopes, bot.Scopes)
		}
		if len(bot.AllowedChannels) > 0 {
			allowedChannels = intersectStrings(allowedChannels, bot.AllowedChannels)
		}
		deviceID = "bot-" + bot.BotID
	}

	_ = s.store.TouchMCPAPIKey(k.KeyID, now)

	return &Actor{
		KeyID:           k.KeyID,
		KeyPrefix:       k.KeyPrefix,
		UserID:          u.UserID,
		DeviceID:        deviceID,
		Username:        u.Username,
		Role:            u.Role,
		BotID:           k.BotID,
		Scopes:          newScopeMap(effectiveScopes),
		AllowedChannels: newChannelMap(allowedChannels),
	}, nil
}

func (s *Server) bootstrapActor() *Actor {
	actor := &Actor{
		KeyID:       "bootstrap",
		KeyPrefix:   "bootstrap",
		UserID:      "mcp-bootstrap-admin",
		DeviceID:    "mcp-bootstrap",
		Username:    "mcp-bootstrap",
		Role:        "admin",
		Scopes:      newScopeMap(AllScopes()),
		IsBootstrap: true,
	}
	if users, err := s.store.ListActiveUsers(); err == nil {
		for _, u := range users {
			if u.Role == "admin" && !u.IsBot {
				actor.UserID = u.UserID
				actor.Username = u.Username
				break
			}
		}
	}
	return actor
}

func intersectScopes(keyScopes, botScopes []string) []string {
	allowed := newScopeMap(botScopes)
	out := make([]string, 0, len(keyScopes))
	for _, s := range keyScopes {
		if _, ok := allowed[s]; ok {
			out = append(out, s)
		}
	}
	return out
}

func intersectStrings(a, b []string) []string {
	if len(a) == 0 {
		return b
	}
	if len(b) == 0 {
		return a
	}
	setB := newChannelMap(b)
	out := make([]string, 0, len(a))
	for _, v := range a {
		if _, ok := setB[v]; ok {
			out = append(out, v)
		}
	}
	if len(out) == 0 {
		// Empty intersection when both lists were non-empty means no channel is permitted.
		return []string{"__none__"}
	}
	return out
}

func writeHTTPJSONError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

func writeRPCJSON(w http.ResponseWriter, status int, resp *Response) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(resp)
}

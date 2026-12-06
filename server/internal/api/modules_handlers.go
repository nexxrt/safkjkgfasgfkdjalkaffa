package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"hypercord/server/internal/modules"
	"hypercord/server/internal/store"
)

func (s *Server) initModules() {
	reg := modules.NewRegistry(s.store, s.log)
	reg.SetBroadcaster(func(eventType string, payload map[string]any) {
		if s.hub != nil {
			s.hub.BroadcastEvent(eventType, payload, "")
		}
	})
	reg.SetWebhookCaller(s.callModuleWebhook)

	// Register lightweight built-in server handlers for status/diagnostics actions while
	// keeping all existing REST/WS/MCP endpoints 100% backward-compatible.
	reg.RegisterBuiltinHandler(modules.BuiltinWhiteboardID, builtinServerHandler{
		onAction: func(ctx context.Context, action string, payload map[string]any, actor modules.Actor) (map[string]any, error) {
			switch action {
			case "boards.list":
				boards, err := s.store.ListWhiteboardBoards()
				if err != nil {
					return nil, err
				}
				return map[string]any{"boards": boards}, nil
			case "board.get":
				boardID, _ := payload["board_id"].(string)
				if strings.TrimSpace(boardID) == "" {
					boardID = "default"
				}
				items, err := s.store.ListWhiteboardElements(boardID)
				if err != nil {
					return nil, err
				}
				return map[string]any{"board_id": boardID, "elements": items}, nil
			default:
				return nil, fmt.Errorf("%w: unsupported whiteboard action %q", modules.ErrPermissionDenied, action)
			}
		},
	})
	reg.RegisterBuiltinHandler(modules.BuiltinKanbanID, builtinServerHandler{
		onAction: func(ctx context.Context, action string, payload map[string]any, actor modules.Actor) (map[string]any, error) {
			switch action {
			case "tasks.list":
				tasks, err := s.store.ListKanbanTasks()
				if err != nil {
					return nil, err
				}
				return map[string]any{"tasks": tasks, "count": len(tasks)}, nil
			default:
				return nil, fmt.Errorf("%w: unsupported kanban action %q", modules.ErrPermissionDenied, action)
			}
		},
	})
	reg.RegisterBuiltinHandler(modules.BuiltinMCPID, builtinServerHandler{
		onAction: func(ctx context.Context, action string, payload map[string]any, actor modules.Actor) (map[string]any, error) {
			switch action {
			case "status":
				return map[string]any{
					"module_id":          modules.BuiltinMCPID,
					"enabled":            true,
					"e2ee_auto_managed":  true,
					"manual_crypto_free": true,
				}, nil
			default:
				return nil, fmt.Errorf("%w: unsupported mcp action %q", modules.ErrPermissionDenied, action)
			}
		},
	})
	reg.RegisterBuiltinHandler(modules.BuiltinTamagotchiID, builtinServerHandler{
		onAction: func(ctx context.Context, action string, payload map[string]any, actor modules.Actor) (map[string]any, error) {
			switch action {
			case "metrics.snapshot":
				online := 0
				if s.hub != nil {
					online = len(s.hub.OnlineDeviceIDs())
				}
				msgs, _ := s.store.MessageCount()
				users, _ := s.store.UserCount()
				return map[string]any{
					"online_devices": online,
					"users":          users,
					"messages":       msgs,
					"ts":             time.Now().Unix(),
				}, nil
			default:
				return nil, fmt.Errorf("%w: unsupported tamagotchi action %q", modules.ErrPermissionDenied, action)
			}
		},
	})

	if err := reg.Bootstrap(context.Background()); err != nil {
		s.log.Error("module registry bootstrap failed", "err", err)
	}
	s.modules = reg
	if s.hub != nil {
		s.hub.SetModuleEnabledChecker(reg.IsEnabled)
	}
}

type builtinServerHandler struct {
	onAction func(ctx context.Context, action string, payload map[string]any, actor modules.Actor) (map[string]any, error)
}

func (b builtinServerHandler) OnEnable(ctx context.Context, settings map[string]any) error {
	return nil
}

func (b builtinServerHandler) OnDisable(ctx context.Context) error {
	return nil
}

func (b builtinServerHandler) HandleAction(ctx context.Context, action string, payload map[string]any, actor modules.Actor) (map[string]any, error) {
	if b.onAction == nil {
		return map[string]any{"ok": true}, nil
	}
	return b.onAction(ctx, action, payload, actor)
}

func (s *Server) callModuleWebhook(ctx context.Context, rawURL string, body map[string]any) (map[string]any, error) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return nil, errors.New("invalid webhook url")
	}
	if err := validatePublicURL(ctx, parsed, net.DefaultResolver); err != nil {
		return nil, fmt.Errorf("webhook blocked: %w", err)
	}
	if !s.acquireExternalFetch() {
		return nil, errors.New("too many concurrent external requests")
	}
	defer s.releaseExternalFetch()

	rawBody, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, parsed.String(), bytes.NewReader(rawBody))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "HyperCord-Modules/2.0")

	client := newSafeHTTPClient(5 * time.Second)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("webhook returned status %d", resp.StatusCode)
	}
	var out map[string]any
	if len(respBytes) > 0 && json.Unmarshal(respBytes, &out) == nil && out != nil {
		return out, nil
	}
	return map[string]any{"ok": true, "status": resp.StatusCode}, nil
}

func (s *Server) requireModuleEnabled(moduleID string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.modules != nil && !s.modules.IsEnabled(moduleID) {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{
				"error":     "module is disabled",
				"module_id": moduleID,
			})
			return
		}
		next(w, r)
	}
}

func (s *Server) actorFromRequest(r *http.Request) modules.Actor {
	userID, _ := r.Context().Value(ctxUserID).(string)
	role, _ := r.Context().Value(ctxRole).(string)
	username := ""
	if userID != "" && s.store != nil {
		if u, err := s.store.GetUserByID(userID); err == nil {
			username = u.Username
		}
	}
	return modules.Actor{UserID: userID, Username: username, Role: role}
}

func writeModuleError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, modules.ErrModuleNotFound), errors.Is(err, store.ErrNotFound):
		writeErr(w, http.StatusNotFound, err.Error())
	case errors.Is(err, modules.ErrModuleExists):
		writeErr(w, http.StatusConflict, err.Error())
	case errors.Is(err, modules.ErrBuiltinProtected), errors.Is(err, modules.ErrPermissionDenied):
		writeErr(w, http.StatusForbidden, err.Error())
	case errors.Is(err, modules.ErrModuleDisabled):
		writeErr(w, http.StatusServiceUnavailable, err.Error())
	case errors.Is(err, modules.ErrIncompatibleAPI),
		errors.Is(err, modules.ErrMissingDep),
		errors.Is(err, modules.ErrDependentActive),
		errors.Is(err, modules.ErrInvalidManifest),
		errors.Is(err, modules.ErrInvalidSettings),
		errors.Is(err, modules.ErrModuleLimit),
		errors.Is(err, modules.ErrKVQuotaExceeded):
		writeErr(w, http.StatusBadRequest, err.Error())
	default:
		writeErr(w, http.StatusInternalServerError, "module operation failed")
	}
}

func resolveModuleKVScope(rawScope, userID, role string) (string, error) {
	scope := strings.TrimSpace(rawScope)
	if scope == "" || scope == "global" {
		return "global", nil
	}
	if scope == "me" || scope == "user:"+userID {
		return "user:" + userID, nil
	}
	if strings.HasPrefix(scope, "user:") && role != "admin" {
		return "", fmt.Errorf("%w: cannot access another user's private module scope", modules.ErrPermissionDenied)
	}
	return scope, nil
}

func (s *Server) handleListModules(w http.ResponseWriter, r *http.Request) {
	if s.modules == nil {
		writeJSON(w, http.StatusOK, map[string]any{"api_version": modules.CoreAPIVersion, "modules": []any{}})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"api_version": modules.CoreAPIVersion,
		"modules":     s.modules.List(),
	})
}

func (s *Server) handleGetModule(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	st, err := s.modules.Get(id)
	if err != nil {
		writeModuleError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"module": st})
}

func (s *Server) handleInstallModule(w http.ResponseWriter, r *http.Request) {
	role, _ := r.Context().Value(ctxRole).(string)
	if role != "admin" {
		writeErr(w, http.StatusForbidden, "admin only")
		return
	}
	var req struct {
		Manifest *modules.Manifest `json:"manifest"`
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 256*1024))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "failed to read body")
		return
	}
	var manifest modules.Manifest
	if err := json.Unmarshal(raw, &req); err == nil && req.Manifest != nil {
		manifest = *req.Manifest
	} else if err := json.Unmarshal(raw, &manifest); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid module manifest JSON")
		return
	}
	st, err := s.modules.Install(r.Context(), manifest, s.actorFromRequest(r))
	if err != nil {
		writeModuleError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"module": st})
}

func (s *Server) handleUpdateModule(w http.ResponseWriter, r *http.Request) {
	role, _ := r.Context().Value(ctxRole).(string)
	if role != "admin" {
		writeErr(w, http.StatusForbidden, "admin only")
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	raw, err := io.ReadAll(io.LimitReader(r.Body, 256*1024))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "failed to read body")
		return
	}
	var req struct {
		Manifest *modules.Manifest `json:"manifest"`
	}
	var manifest modules.Manifest
	if err := json.Unmarshal(raw, &req); err == nil && req.Manifest != nil {
		manifest = *req.Manifest
	} else if err := json.Unmarshal(raw, &manifest); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid module manifest JSON")
		return
	}
	if manifest.ID == "" {
		manifest.ID = id
	}
	st, err := s.modules.Update(r.Context(), id, manifest, s.actorFromRequest(r))
	if err != nil {
		writeModuleError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"module": st})
}

func (s *Server) handleSetModuleState(w http.ResponseWriter, r *http.Request) {
	role, _ := r.Context().Value(ctxRole).(string)
	if role != "admin" {
		writeErr(w, http.StatusForbidden, "admin only")
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := decodeJSONBody(w, r, &req, 16*1024); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	st, err := s.modules.SetEnabled(r.Context(), id, req.Enabled, s.actorFromRequest(r))
	if err != nil {
		writeModuleError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"module": st})
}

func (s *Server) handleUpdateModuleSettings(w http.ResponseWriter, r *http.Request) {
	role, _ := r.Context().Value(ctxRole).(string)
	if role != "admin" {
		writeErr(w, http.StatusForbidden, "admin only")
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	var req struct {
		Settings map[string]any `json:"settings"`
	}
	if err := decodeJSONBody(w, r, &req, 64*1024); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	if req.Settings == nil {
		writeErr(w, http.StatusBadRequest, "settings object required")
		return
	}
	st, err := s.modules.UpdateSettings(id, req.Settings, s.actorFromRequest(r))
	if err != nil {
		writeModuleError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"module": st})
}

func (s *Server) handleUninstallModule(w http.ResponseWriter, r *http.Request) {
	role, _ := r.Context().Value(ctxRole).(string)
	if role != "admin" {
		writeErr(w, http.StatusForbidden, "admin only")
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if err := s.modules.Uninstall(r.Context(), id, s.actorFromRequest(r)); err != nil {
		writeModuleError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "module_id": id})
}

func (s *Server) handleListModuleKV(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	userID, _ := r.Context().Value(ctxUserID).(string)
	role, _ := r.Context().Value(ctxRole).(string)
	scope, err := resolveModuleKVScope(r.URL.Query().Get("scope"), userID, role)
	if err != nil {
		writeModuleError(w, err)
		return
	}
	entries, err := s.modules.ListKV(id, scope)
	if err != nil {
		writeModuleError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"module_id": id, "scope": scope, "entries": entries})
}

func (s *Server) handleGetModuleKV(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	key := strings.TrimSpace(r.PathValue("key"))
	userID, _ := r.Context().Value(ctxUserID).(string)
	role, _ := r.Context().Value(ctxRole).(string)
	scope, err := resolveModuleKVScope(r.URL.Query().Get("scope"), userID, role)
	if err != nil {
		writeModuleError(w, err)
		return
	}
	entry, err := s.modules.GetKV(id, scope, key)
	if err != nil {
		writeModuleError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entry": entry})
}

func (s *Server) handleSetModuleKV(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	key := strings.TrimSpace(r.PathValue("key"))
	userID, _ := r.Context().Value(ctxUserID).(string)
	role, _ := r.Context().Value(ctxRole).(string)
	scope, err := resolveModuleKVScope(r.URL.Query().Get("scope"), userID, role)
	if err != nil {
		writeModuleError(w, err)
		return
	}
	var req struct {
		Value json.RawMessage `json:"value"`
	}
	if err := decodeJSONBody(w, r, &req, 80*1024); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	entry, err := s.modules.SetKV(id, scope, key, req.Value, s.actorFromRequest(r))
	if err != nil {
		writeModuleError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entry": entry})
}

func (s *Server) handleDeleteModuleKV(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	key := strings.TrimSpace(r.PathValue("key"))
	userID, _ := r.Context().Value(ctxUserID).(string)
	role, _ := r.Context().Value(ctxRole).(string)
	scope, err := resolveModuleKVScope(r.URL.Query().Get("scope"), userID, role)
	if err != nil {
		writeModuleError(w, err)
		return
	}
	if err := s.modules.DeleteKV(id, scope, key); err != nil {
		writeModuleError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleInvokeModuleAction(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	action := strings.TrimSpace(r.PathValue("action"))
	var req struct {
		Payload map[string]any `json:"payload"`
	}
	if r.ContentLength != 0 {
		if err := decodeJSONBody(w, r, &req, 64*1024); err != nil {
			writeJSONDecodeError(w, err)
			return
		}
	}
	if req.Payload == nil {
		req.Payload = map[string]any{}
	}
	result, err := s.modules.InvokeAction(r.Context(), id, action, req.Payload, s.actorFromRequest(r))
	if err != nil {
		writeModuleError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "module_id": id, "action": action, "result": result})
}

func (s *Server) handleEmitModuleEvent(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	var req struct {
		Topic   string         `json:"topic"`
		Payload map[string]any `json:"payload"`
	}
	if err := decodeJSONBody(w, r, &req, 64*1024); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	if req.Payload == nil {
		req.Payload = map[string]any{}
	}
	if err := s.modules.EmitModuleEvent(id, strings.TrimSpace(req.Topic), req.Payload, s.actorFromRequest(r)); err != nil {
		writeModuleError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

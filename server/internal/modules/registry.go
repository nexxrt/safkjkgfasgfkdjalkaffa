package modules

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"
)

// PersistedModule is the storage representation saved in SQLite.
type PersistedModule struct {
	ModuleID     string
	Kind         string
	Version      string
	Builtin      bool
	Enabled      bool
	ManifestJSON string
	SettingsJSON string
	InstalledBy  string
	InstalledAt  int64
	UpdatedAt    int64
}

// KVEntry is one isolated key-value item scoped strictly to a single module.
type KVEntry struct {
	ModuleID  string          `json:"module_id"`
	Scope     string          `json:"scope"`
	Key       string          `json:"key"`
	Value     json.RawMessage `json:"value"`
	UpdatedBy string          `json:"updated_by"`
	UpdatedAt int64           `json:"updated_at"`
}

// Persistence abstracts SQLite storage for modules and isolated module KV.
type Persistence interface {
	ListModules() ([]PersistedModule, error)
	GetModule(moduleID string) (PersistedModule, error)
	UpsertModule(rec PersistedModule) error
	DeleteModule(moduleID string) error
	GetModuleKV(moduleID, scope, key string) (KVEntry, error)
	ListModuleKV(moduleID, scope string) ([]KVEntry, error)
	CountModuleKV(moduleID string) (int, error)
	SetModuleKV(entry KVEntry) error
	DeleteModuleKV(moduleID, scope, key string) error
}

// Actor identifies the authenticated user invoking a module operation.
type Actor struct {
	UserID   string
	Username string
	Role     string
}

// ServerHandler provides optional native Go hooks for built-in or compiled server/hybrid modules.
type ServerHandler interface {
	OnEnable(ctx context.Context, settings map[string]any) error
	OnDisable(ctx context.Context) error
	HandleAction(ctx context.Context, action string, payload map[string]any, actor Actor) (map[string]any, error)
}

// WebhookCaller executes SSRF-validated outbound HTTP webhooks for third-party server/hybrid modules.
type WebhookCaller func(ctx context.Context, rawURL string, body map[string]any) (map[string]any, error)

// BroadcastFunc pushes module lifecycle / custom events to connected WebSocket clients.
type BroadcastFunc func(eventType string, payload map[string]any)

type loadedEntry struct {
	state   ModuleState
	handler ServerHandler
}

// Registry manages HyperCord's Core <-> Modules lifecycle, isolation, dependencies, permissions, and events.
type Registry struct {
	mu            sync.RWMutex
	store         Persistence
	bus           *EventBus
	log           *slog.Logger
	entries       map[string]*loadedEntry
	builtins      map[string]Manifest
	handlers      map[string]ServerHandler
	broadcast     BroadcastFunc
	webhookCaller WebhookCaller
}

func NewRegistry(st Persistence, log *slog.Logger) *Registry {
	if log == nil {
		log = slog.Default()
	}
	r := &Registry{
		store:    st,
		bus:      NewEventBus(log),
		log:      log,
		entries:  make(map[string]*loadedEntry),
		builtins: make(map[string]Manifest),
		handlers: make(map[string]ServerHandler),
	}
	for _, m := range BuiltinManifests() {
		r.builtins[m.ID] = m
	}
	return r
}

func (r *Registry) Bus() *EventBus {
	return r.bus
}

func (r *Registry) SetBroadcaster(fn BroadcastFunc) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.broadcast = fn
}

func (r *Registry) SetWebhookCaller(fn WebhookCaller) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.webhookCaller = fn
}

func (r *Registry) RegisterBuiltinHandler(moduleID string, handler ServerHandler) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.handlers[moduleID] = handler
	if e, ok := r.entries[moduleID]; ok {
		e.handler = handler
	}
}

// Bootstrap seeds built-in modules on first launch, restores persisted state across restarts,
// and activates enabled modules in dependency order.
func (r *Registry) Bootstrap(ctx context.Context) error {
	now := time.Now().Unix()

	existing := make(map[string]PersistedModule)
	if r.store != nil {
		rows, err := r.store.ListModules()
		if err != nil {
			return fmt.Errorf("load modules: %w", err)
		}
		for _, row := range rows {
			existing[row.ModuleID] = row
		}
	}

	r.mu.Lock()
	// Ensure all built-in modules exist and carry the latest Core manifest while preserving user enabled/settings state.
	for id, bm := range r.builtins {
		enabled := true
		settings := defaultSettings(bm.SettingsSchema)
		installedAt := now
		installedBy := "system"
		if prev, ok := existing[id]; ok {
			enabled = prev.Enabled
			installedAt = prev.InstalledAt
			installedBy = prev.InstalledBy
			var parsed map[string]any
			if err := json.Unmarshal([]byte(prev.SettingsJSON), &parsed); err == nil && parsed != nil {
				if norm, err := ValidateAndNormalizeSettings(bm.SettingsSchema, parsed); err == nil {
					settings = norm
				}
			}
		}
		manifestRaw, _ := json.Marshal(bm)
		settingsRaw, _ := json.Marshal(settings)
		rec := PersistedModule{
			ModuleID:     id,
			Kind:         string(bm.Kind),
			Version:      bm.Version,
			Builtin:      true,
			Enabled:      enabled,
			ManifestJSON: string(manifestRaw),
			SettingsJSON: string(settingsRaw),
			InstalledBy:  installedBy,
			InstalledAt:  installedAt,
			UpdatedAt:    now,
		}
		if r.store != nil {
			if err := r.store.UpsertModule(rec); err != nil {
				r.mu.Unlock()
				return fmt.Errorf("seed builtin module %s: %w", id, err)
			}
		}
		status := "disabled"
		if enabled {
			status = "active"
		}
		r.entries[id] = &loadedEntry{
			state: ModuleState{
				ModuleID:    id,
				Kind:        bm.Kind,
				Version:     bm.Version,
				Builtin:     true,
				Enabled:     enabled,
				Status:      status,
				Manifest:    bm,
				Settings:    settings,
				InstalledBy: installedBy,
				InstalledAt: installedAt,
				UpdatedAt:   now,
			},
			handler: r.handlers[id],
		}
	}

	// Restore third-party installed modules safely; broken/incompatible manifests are marked "error" without crashing Core.
	for id, row := range existing {
		if _, isBuiltin := r.builtins[id]; isBuiltin {
			continue
		}
		var m Manifest
		var lastErr string
		status := "disabled"
		if err := json.Unmarshal([]byte(row.ManifestJSON), &m); err != nil {
			lastErr = "corrupted manifest: " + err.Error()
			status = "error"
			m = Manifest{ID: id, Name: id, Version: row.Version, Kind: Kind(row.Kind)}
		} else {
			m.Builtin = false
			if err := ValidateManifest(m); err != nil {
				lastErr = err.Error()
				status = "error"
			} else if row.Enabled {
				status = "active"
			}
		}
		settings := map[string]any{}
		if row.SettingsJSON != "" {
			_ = json.Unmarshal([]byte(row.SettingsJSON), &settings)
		}
		if status != "error" {
			if norm, err := ValidateAndNormalizeSettings(m.SettingsSchema, settings); err == nil {
				settings = norm
			}
		}
		r.entries[id] = &loadedEntry{
			state: ModuleState{
				ModuleID:    id,
				Kind:        m.Kind,
				Version:     m.Version,
				Builtin:     false,
				Enabled:     row.Enabled && status != "error",
				Status:      status,
				LastError:   lastErr,
				Manifest:    m,
				Settings:    settings,
				InstalledBy: row.InstalledBy,
				InstalledAt: row.InstalledAt,
				UpdatedAt:   row.UpdatedAt,
			},
		}
	}

	// Re-verify dependency satisfaction for active third-party modules on boot.
	for _, entry := range r.entries {
		if entry.state.Status != "active" {
			continue
		}
		if err := r.checkDependenciesLocked(entry.state.Manifest, true); err != nil {
			entry.state.Status = "error"
			entry.state.Enabled = false
			entry.state.LastError = err.Error()
		}
	}

	// Run OnEnable hooks for active native handlers.
	toStart := make([]*loadedEntry, 0, len(r.entries))
	for _, e := range r.entries {
		if e.state.Enabled && e.handler != nil {
			toStart = append(toStart, e)
		}
	}
	r.mu.Unlock()

	for _, e := range toStart {
		if err := e.handler.OnEnable(ctx, cloneMap(e.state.Settings)); err != nil {
			r.mu.Lock()
			e.state.Status = "error"
			e.state.Enabled = false
			e.state.LastError = err.Error()
			r.mu.Unlock()
			r.log.Error("module OnEnable failed", "module_id", e.state.ModuleID, "err", err)
		}
	}
	return nil
}

// IsEnabled checks in O(1) whether a module is currently enabled and healthy.
func (r *Registry) IsEnabled(moduleID string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	e, ok := r.entries[moduleID]
	return ok && e.state.Enabled && e.state.Status == "active"
}

// List returns all registered modules sorted deterministically (built-ins first, then third-party by ID).
func (r *Registry) List() []ModuleState {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]ModuleState, 0, len(r.entries))
	for _, e := range r.entries {
		out = append(out, cloneState(e.state))
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Builtin != out[j].Builtin {
			return out[i].Builtin
		}
		return out[i].ModuleID < out[j].ModuleID
	})
	return out
}

func (r *Registry) Get(moduleID string) (ModuleState, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	e, ok := r.entries[moduleID]
	if !ok {
		return ModuleState{}, ErrModuleNotFound
	}
	return cloneState(e.state), nil
}

// Install installs a new third-party client, server, or hybrid module from its manifest.
func (r *Registry) Install(ctx context.Context, m Manifest, actor Actor) (ModuleState, error) {
	m.Builtin = false
	if strings.HasPrefix(m.ID, "builtin.") {
		return ModuleState{}, fmt.Errorf("%w: third-party modules cannot use reserved prefix builtin.*", ErrBuiltinProtected)
	}
	if err := ValidateManifest(m); err != nil {
		return ModuleState{}, err
	}

	r.mu.Lock()
	if _, exists := r.entries[m.ID]; exists {
		r.mu.Unlock()
		return ModuleState{}, ErrModuleExists
	}
	if len(r.entries) >= MaxInstalledModules {
		r.mu.Unlock()
		return ModuleState{}, ErrModuleLimit
	}
	if err := r.checkDependenciesLocked(m, true); err != nil {
		r.mu.Unlock()
		return ModuleState{}, err
	}

	settings := defaultSettings(m.SettingsSchema)
	now := time.Now().Unix()
	manifestRaw, _ := json.Marshal(m)
	settingsRaw, _ := json.Marshal(settings)
	rec := PersistedModule{
		ModuleID:     m.ID,
		Kind:         string(m.Kind),
		Version:      m.Version,
		Builtin:      false,
		Enabled:      true,
		ManifestJSON: string(manifestRaw),
		SettingsJSON: string(settingsRaw),
		InstalledBy:  actor.UserID,
		InstalledAt:  now,
		UpdatedAt:    now,
	}
	if r.store != nil {
		if err := r.store.UpsertModule(rec); err != nil {
			r.mu.Unlock()
			return ModuleState{}, err
		}
	}
	st := ModuleState{
		ModuleID:    m.ID,
		Kind:        m.Kind,
		Version:     m.Version,
		Builtin:     false,
		Enabled:     true,
		Status:      "active",
		Manifest:    m,
		Settings:    settings,
		InstalledBy: actor.UserID,
		InstalledAt: now,
		UpdatedAt:   now,
	}
	r.entries[m.ID] = &loadedEntry{state: st}
	bc := r.broadcast
	r.mu.Unlock()

	r.bus.Publish(Event{
		Topic:        "core.module.installed",
		SourceModule: "core",
		ActorUserID:  actor.UserID,
		Payload:      map[string]any{"module_id": st.ModuleID, "version": st.Version, "kind": st.Kind},
	})
	if bc != nil {
		bc("module.updated", map[string]any{"action": "installed", "module": st})
	}
	return cloneState(st), nil
}

// Update upgrades an installed third-party module in-place while preserving settings & isolated KV data.
func (r *Registry) Update(ctx context.Context, moduleID string, m Manifest, actor Actor) (ModuleState, error) {
	if m.ID == "" {
		m.ID = moduleID
	}
	if m.ID != moduleID {
		return ModuleState{}, fmt.Errorf("%w: manifest id %q does not match path %q", ErrInvalidManifest, m.ID, moduleID)
	}
	m.Builtin = false
	if err := ValidateManifest(m); err != nil {
		return ModuleState{}, err
	}

	r.mu.Lock()
	entry, exists := r.entries[moduleID]
	if !exists {
		r.mu.Unlock()
		return ModuleState{}, ErrModuleNotFound
	}
	if entry.state.Builtin {
		r.mu.Unlock()
		return ModuleState{}, ErrBuiltinProtected
	}
	if err := r.checkDependenciesLocked(m, entry.state.Enabled); err != nil {
		r.mu.Unlock()
		return ModuleState{}, err
	}
	// Verify no dependent module is broken by the new version.
	for otherID, other := range r.entries {
		if otherID == moduleID {
			continue
		}
		for _, dep := range other.state.Manifest.Dependencies {
			if dep.ID == moduleID && !dep.Optional && dep.VersionRange != "" {
				ok, err := SatisfiesVersionRange(m.Version, dep.VersionRange)
				if err != nil || !ok {
					r.mu.Unlock()
					return ModuleState{}, fmt.Errorf("%w: %s requires %s %s", ErrDependentActive, otherID, moduleID, dep.VersionRange)
				}
			}
		}
	}

	// Preserve existing settings keys still present in new schema, apply defaults for new keys.
	merged := make(map[string]any)
	schemaKeys := make(map[string]bool, len(m.SettingsSchema))
	for _, f := range m.SettingsSchema {
		schemaKeys[f.Key] = true
	}
	for k, v := range entry.state.Settings {
		if schemaKeys[k] {
			merged[k] = v
		}
	}
	settings, err := ValidateAndNormalizeSettings(m.SettingsSchema, merged)
	if err != nil {
		settings = defaultSettings(m.SettingsSchema)
	}

	now := time.Now().Unix()
	manifestRaw, _ := json.Marshal(m)
	settingsRaw, _ := json.Marshal(settings)
	rec := PersistedModule{
		ModuleID:     moduleID,
		Kind:         string(m.Kind),
		Version:      m.Version,
		Builtin:      false,
		Enabled:      entry.state.Enabled,
		ManifestJSON: string(manifestRaw),
		SettingsJSON: string(settingsRaw),
		InstalledBy:  entry.state.InstalledBy,
		InstalledAt:  entry.state.InstalledAt,
		UpdatedAt:    now,
	}
	if r.store != nil {
		if err := r.store.UpsertModule(rec); err != nil {
			r.mu.Unlock()
			return ModuleState{}, err
		}
	}

	entry.state.Kind = m.Kind
	entry.state.Version = m.Version
	entry.state.Manifest = m
	entry.state.Settings = settings
	entry.state.UpdatedAt = now
	if entry.state.Enabled {
		entry.state.Status = "active"
		entry.state.LastError = ""
	}
	st := cloneState(entry.state)
	bc := r.broadcast
	r.mu.Unlock()

	r.bus.Publish(Event{
		Topic:        "core.module.updated",
		SourceModule: "core",
		ActorUserID:  actor.UserID,
		Payload:      map[string]any{"module_id": st.ModuleID, "version": st.Version, "kind": st.Kind},
	})
	if bc != nil {
		bc("module.updated", map[string]any{"action": "updated", "module": st})
	}
	return st, nil
}

// SetEnabled enables or disables any module (built-in or third-party) while enforcing dependency invariants.
func (r *Registry) SetEnabled(ctx context.Context, moduleID string, enabled bool, actor Actor) (ModuleState, error) {
	r.mu.Lock()
	entry, ok := r.entries[moduleID]
	if !ok {
		r.mu.Unlock()
		return ModuleState{}, ErrModuleNotFound
	}
	if enabled {
		if err := ValidateManifest(entry.state.Manifest); err != nil {
			r.mu.Unlock()
			return ModuleState{}, err
		}
		if err := r.checkDependenciesLocked(entry.state.Manifest, true); err != nil {
			r.mu.Unlock()
			return ModuleState{}, err
		}
	} else {
		// Prevent disabling a module required by another currently enabled module.
		for otherID, other := range r.entries {
			if otherID == moduleID || !other.state.Enabled {
				continue
			}
			for _, dep := range other.state.Manifest.Dependencies {
				if dep.ID == moduleID && !dep.Optional {
					r.mu.Unlock()
					return ModuleState{}, fmt.Errorf("%w: enabled module %q requires %q", ErrDependentActive, otherID, moduleID)
				}
			}
		}
	}

	handler := entry.handler
	settingsCopy := cloneMap(entry.state.Settings)
	r.mu.Unlock()

	if handler != nil {
		if enabled {
			if err := handler.OnEnable(ctx, settingsCopy); err != nil {
				return ModuleState{}, err
			}
		} else {
			if err := handler.OnDisable(ctx); err != nil {
				return ModuleState{}, err
			}
		}
	}

	r.mu.Lock()
	entry, ok = r.entries[moduleID]
	if !ok {
		r.mu.Unlock()
		return ModuleState{}, ErrModuleNotFound
	}
	now := time.Now().Unix()
	entry.state.Enabled = enabled
	if enabled {
		entry.state.Status = "active"
		entry.state.LastError = ""
	} else {
		entry.state.Status = "disabled"
		r.bus.UnsubscribeModule(moduleID)
	}
	entry.state.UpdatedAt = now
	if r.store != nil {
		manifestRaw, _ := json.Marshal(entry.state.Manifest)
		settingsRaw, _ := json.Marshal(entry.state.Settings)
		if err := r.store.UpsertModule(PersistedModule{
			ModuleID:     entry.state.ModuleID,
			Kind:         string(entry.state.Kind),
			Version:      entry.state.Version,
			Builtin:      entry.state.Builtin,
			Enabled:      entry.state.Enabled,
			ManifestJSON: string(manifestRaw),
			SettingsJSON: string(settingsRaw),
			InstalledBy:  entry.state.InstalledBy,
			InstalledAt:  entry.state.InstalledAt,
			UpdatedAt:    now,
		}); err != nil {
			r.mu.Unlock()
			return ModuleState{}, err
		}
	}
	st := cloneState(entry.state)
	bc := r.broadcast
	r.mu.Unlock()

	r.bus.Publish(Event{
		Topic:        "core.module.state_changed",
		SourceModule: "core",
		ActorUserID:  actor.UserID,
		Payload:      map[string]any{"module_id": moduleID, "enabled": enabled},
	})
	if bc != nil {
		bc("module.updated", map[string]any{"action": "state_changed", "module": st})
	}
	return st, nil
}

// Uninstall removes a third-party module and its isolated KV state. Built-in modules cannot be uninstalled.
func (r *Registry) Uninstall(ctx context.Context, moduleID string, actor Actor) error {
	r.mu.Lock()
	entry, ok := r.entries[moduleID]
	if !ok {
		r.mu.Unlock()
		return ErrModuleNotFound
	}
	if entry.state.Builtin {
		r.mu.Unlock()
		return ErrBuiltinProtected
	}
	for otherID, other := range r.entries {
		if otherID == moduleID {
			continue
		}
		for _, dep := range other.state.Manifest.Dependencies {
			if dep.ID == moduleID && !dep.Optional {
				r.mu.Unlock()
				return fmt.Errorf("%w: installed module %q depends on %q", ErrDependentActive, otherID, moduleID)
			}
		}
	}
	if r.store != nil {
		if err := r.store.DeleteModule(moduleID); err != nil {
			r.mu.Unlock()
			return err
		}
	}
	delete(r.entries, moduleID)
	bc := r.broadcast
	r.mu.Unlock()

	r.bus.UnsubscribeModule(moduleID)
	r.bus.Publish(Event{
		Topic:        "core.module.uninstalled",
		SourceModule: "core",
		ActorUserID:  actor.UserID,
		Payload:      map[string]any{"module_id": moduleID},
	})
	if bc != nil {
		bc("module.updated", map[string]any{"action": "uninstalled", "module_id": moduleID})
	}
	return nil
}

// UpdateSettings validates and persists settings for a module.
func (r *Registry) UpdateSettings(moduleID string, incoming map[string]any, actor Actor) (ModuleState, error) {
	r.mu.Lock()
	entry, ok := r.entries[moduleID]
	if !ok {
		r.mu.Unlock()
		return ModuleState{}, ErrModuleNotFound
	}
	merged := cloneMap(entry.state.Settings)
	for k, v := range incoming {
		merged[k] = v
	}
	normalized, err := ValidateAndNormalizeSettings(entry.state.Manifest.SettingsSchema, merged)
	if err != nil {
		r.mu.Unlock()
		return ModuleState{}, err
	}
	now := time.Now().Unix()
	entry.state.Settings = normalized
	entry.state.UpdatedAt = now
	if r.store != nil {
		manifestRaw, _ := json.Marshal(entry.state.Manifest)
		settingsRaw, _ := json.Marshal(normalized)
		if err := r.store.UpsertModule(PersistedModule{
			ModuleID:     entry.state.ModuleID,
			Kind:         string(entry.state.Kind),
			Version:      entry.state.Version,
			Builtin:      entry.state.Builtin,
			Enabled:      entry.state.Enabled,
			ManifestJSON: string(manifestRaw),
			SettingsJSON: string(settingsRaw),
			InstalledBy:  entry.state.InstalledBy,
			InstalledAt:  entry.state.InstalledAt,
			UpdatedAt:    now,
		}); err != nil {
			r.mu.Unlock()
			return ModuleState{}, err
		}
	}
	st := cloneState(entry.state)
	bc := r.broadcast
	r.mu.Unlock()

	r.bus.Publish(Event{
		Topic:        "core.module.settings_updated",
		SourceModule: "core",
		ActorUserID:  actor.UserID,
		Payload:      map[string]any{"module_id": moduleID, "settings": normalized},
	})
	if bc != nil {
		bc("module.updated", map[string]any{"action": "settings_updated", "module": st})
	}
	return st, nil
}

// RequirePermission enforces enabled state and declared manifest permission for any module resource access.
func (r *Registry) RequirePermission(moduleID string, perm Permission) (ModuleState, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	e, ok := r.entries[moduleID]
	if !ok {
		return ModuleState{}, ErrModuleNotFound
	}
	if !e.state.Enabled || e.state.Status != "active" {
		return ModuleState{}, ErrModuleDisabled
	}
	if !e.state.Manifest.HasPermission(perm) {
		return ModuleState{}, fmt.Errorf("%w: module %q lacks permission %q", ErrPermissionDenied, moduleID, perm)
	}
	return cloneState(e.state), nil
}

// Isolated per-module KV operations (module A can never access module B's keys).
func (r *Registry) GetKV(moduleID, scope, key string) (KVEntry, error) {
	if _, err := r.RequirePermission(moduleID, PermServerKV); err != nil {
		return KVEntry{}, err
	}
	if !validKVToken(scope) || !validKVToken(key) {
		return KVEntry{}, fmt.Errorf("%w: invalid scope or key", ErrInvalidManifest)
	}
	if r.store == nil {
		return KVEntry{}, ErrModuleNotFound
	}
	return r.store.GetModuleKV(moduleID, scope, key)
}

func (r *Registry) ListKV(moduleID, scope string) ([]KVEntry, error) {
	if _, err := r.RequirePermission(moduleID, PermServerKV); err != nil {
		return nil, err
	}
	if !validKVToken(scope) {
		return nil, fmt.Errorf("%w: invalid scope", ErrInvalidManifest)
	}
	if r.store == nil {
		return []KVEntry{}, nil
	}
	return r.store.ListModuleKV(moduleID, scope)
}

func (r *Registry) SetKV(moduleID, scope, key string, raw json.RawMessage, actor Actor) (KVEntry, error) {
	if _, err := r.RequirePermission(moduleID, PermServerKV); err != nil {
		return KVEntry{}, err
	}
	if !validKVToken(scope) || !validKVToken(key) {
		return KVEntry{}, fmt.Errorf("%w: invalid scope or key", ErrInvalidManifest)
	}
	if len(raw) == 0 || len(raw) > MaxModuleKVValue || !json.Valid(raw) {
		return KVEntry{}, fmt.Errorf("%w: invalid or oversized JSON value", ErrInvalidSettings)
	}
	if r.store == nil {
		return KVEntry{}, errors.New("module store unavailable")
	}
	// Check quota only when creating a new key.
	if _, err := r.store.GetModuleKV(moduleID, scope, key); err != nil {
		count, countErr := r.store.CountModuleKV(moduleID)
		if countErr == nil && count >= MaxModuleKVKeys {
			return KVEntry{}, ErrKVQuotaExceeded
		}
	}
	entry := KVEntry{
		ModuleID:  moduleID,
		Scope:     scope,
		Key:       key,
		Value:     raw,
		UpdatedBy: actor.UserID,
		UpdatedAt: time.Now().Unix(),
	}
	if err := r.store.SetModuleKV(entry); err != nil {
		return KVEntry{}, err
	}
	return entry, nil
}

func (r *Registry) DeleteKV(moduleID, scope, key string) error {
	if _, err := r.RequirePermission(moduleID, PermServerKV); err != nil {
		return err
	}
	if !validKVToken(scope) || !validKVToken(key) {
		return fmt.Errorf("%w: invalid scope or key", ErrInvalidManifest)
	}
	if r.store == nil {
		return nil
	}
	return r.store.DeleteModuleKV(moduleID, scope, key)
}

// EmitModuleEvent publishes a permission-checked event from a module onto the centralized EventBus & WS hub.
func (r *Registry) EmitModuleEvent(moduleID, topic string, payload map[string]any, actor Actor) error {
	if _, err := r.RequirePermission(moduleID, PermEventsEmit); err != nil {
		return err
	}
	prefix := "mod." + moduleID + "."
	if !strings.HasPrefix(topic, prefix) {
		return fmt.Errorf("%w: module %q may only emit topics prefixed with %q", ErrPermissionDenied, moduleID, prefix)
	}
	ev := Event{
		Topic:        topic,
		SourceModule: moduleID,
		ActorUserID:  actor.UserID,
		Timestamp:    time.Now().Unix(),
		Payload:      payload,
	}
	r.bus.Publish(ev)
	r.mu.RLock()
	bc := r.broadcast
	r.mu.RUnlock()
	if bc != nil {
		bc("module.event", map[string]any{
			"module_id":     moduleID,
			"topic":         topic,
			"actor_user_id": actor.UserID,
			"timestamp":     ev.Timestamp,
			"payload":       payload,
		})
	}
	return nil
}

// InvokeAction executes a server-side action for a built-in or third-party server/hybrid module.
func (r *Registry) InvokeAction(ctx context.Context, moduleID, action string, payload map[string]any, actor Actor) (map[string]any, error) {
	if !actionNamePattern.MatchString(action) {
		return nil, fmt.Errorf("%w: invalid action name", ErrInvalidManifest)
	}
	r.mu.RLock()
	entry, ok := r.entries[moduleID]
	if !ok {
		r.mu.RUnlock()
		return nil, ErrModuleNotFound
	}
	if !entry.state.Enabled || entry.state.Status != "active" {
		r.mu.RUnlock()
		return nil, ErrModuleDisabled
	}
	if entry.state.Kind == KindClient {
		r.mu.RUnlock()
		return nil, fmt.Errorf("%w: client-only module cannot run server actions", ErrPermissionDenied)
	}
	manifest := entry.state.Manifest
	handler := entry.handler
	webhookCaller := r.webhookCaller
	stCopy := cloneState(entry.state)
	r.mu.RUnlock()

	if handler != nil {
		return handler.HandleAction(ctx, action, payload, actor)
	}

	// Built-in default status action or declared server action.
	if action == "status" {
		return map[string]any{
			"module_id": stCopy.ModuleID,
			"version":   stCopy.Version,
			"kind":      stCopy.Kind,
			"status":    stCopy.Status,
			"enabled":   stCopy.Enabled,
		}, nil
	}

	declared := false
	if manifest.Entrypoints.Server != nil {
		for _, a := range manifest.Entrypoints.Server.Actions {
			if a == action {
				declared = true
				break
			}
		}
	}
	if !declared {
		return nil, fmt.Errorf("%w: action %q not declared by module %q", ErrPermissionDenied, action, moduleID)
	}

	// Declarative server actions for third-party server/hybrid modules:
	// 1) "kv.get", "kv.set", "kv.list", "kv.delete" (requires server:kv)
	// 2) "event.emit" (requires events:emit)
	// 3) Webhook dispatch when server.webhook_url is configured (requires server:webhook)
	// 4) "echo" / "ping" diagnostic action
	switch action {
	case "ping":
		return map[string]any{
			"ok":        true,
			"module_id": moduleID,
			"version":   manifest.Version,
			"actor":     actor.UserID,
			"ts":        time.Now().Unix(),
		}, nil
	case "kv.set":
		key, _ := payload["key"].(string)
		scope, _ := payload["scope"].(string)
		if scope == "" {
			scope = "global"
		}
		rawVal, err := json.Marshal(payload["value"])
		if err != nil {
			return nil, ErrInvalidSettings
		}
		res, err := r.SetKV(moduleID, scope, key, rawVal, actor)
		if err != nil {
			return nil, err
		}
		return map[string]any{"entry": res}, nil
	case "kv.get":
		key, _ := payload["key"].(string)
		scope, _ := payload["scope"].(string)
		if scope == "" {
			scope = "global"
		}
		res, err := r.GetKV(moduleID, scope, key)
		if err != nil {
			return nil, err
		}
		return map[string]any{"entry": res}, nil
	case "kv.list":
		scope, _ := payload["scope"].(string)
		if scope == "" {
			scope = "global"
		}
		items, err := r.ListKV(moduleID, scope)
		if err != nil {
			return nil, err
		}
		return map[string]any{"entries": items}, nil
	case "kv.delete":
		key, _ := payload["key"].(string)
		scope, _ := payload["scope"].(string)
		if scope == "" {
			scope = "global"
		}
		if err := r.DeleteKV(moduleID, scope, key); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true}, nil
	case "event.emit":
		topic, _ := payload["topic"].(string)
		data, _ := payload["payload"].(map[string]any)
		if err := r.EmitModuleEvent(moduleID, topic, data, actor); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true, "topic": topic}, nil
	}

	if manifest.Entrypoints.Server != nil && manifest.Entrypoints.Server.WebhookURL != "" {
		if !manifest.HasPermission(PermServerWebhook) {
			return nil, fmt.Errorf("%w: webhook permission required", ErrPermissionDenied)
		}
		if webhookCaller == nil {
			return nil, errors.New("webhook caller not configured")
		}
		return webhookCaller(ctx, manifest.Entrypoints.Server.WebhookURL, map[string]any{
			"module_id": moduleID,
			"version":   manifest.Version,
			"action":    action,
			"actor_id":  actor.UserID,
			"payload":   payload,
		})
	}

	return map[string]any{
		"ok":        true,
		"module_id": moduleID,
		"action":    action,
		"payload":   payload,
	}, nil
}

func (r *Registry) checkDependenciesLocked(m Manifest, requireEnabled bool) error {
	for _, dep := range m.Dependencies {
		target, ok := r.entries[dep.ID]
		if !ok {
			if dep.Optional {
				continue
			}
			return fmt.Errorf("%w: %s requires missing module %s", ErrMissingDep, m.ID, dep.ID)
		}
		if requireEnabled && !target.state.Enabled {
			if dep.Optional {
				continue
			}
			return fmt.Errorf("%w: %s requires enabled module %s", ErrMissingDep, m.ID, dep.ID)
		}
		if dep.VersionRange != "" {
			sat, err := SatisfiesVersionRange(target.state.Version, dep.VersionRange)
			if err != nil || !sat {
				return fmt.Errorf("%w: %s requires %s %s (found %s)", ErrMissingDep, m.ID, dep.ID, dep.VersionRange, target.state.Version)
			}
		}
	}
	return nil
}

func validKVToken(s string) bool {
	if len(s) == 0 || len(s) > 64 {
		return false
	}
	for _, c := range s {
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' || c == ':') {
			return false
		}
	}
	return true
}

func defaultSettings(schema []SettingField) map[string]any {
	out := make(map[string]any, len(schema))
	for _, f := range schema {
		if f.Default != nil {
			out[f.Key] = f.Default
		}
	}
	return out
}

func cloneMap(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func cloneState(st ModuleState) ModuleState {
	st.Settings = cloneMap(st.Settings)
	return st
}

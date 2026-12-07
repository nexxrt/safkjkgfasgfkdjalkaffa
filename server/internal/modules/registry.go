package modules

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	maxModuleEventsPerMinute = 30
	maxTrackedEventBuckets   = 4096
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

// EventAudience controls who may receive a WebSocket delivery of a module event.
type EventAudience struct {
	Scope     string `json:"scope,omitempty"`      // "self" | "admins" | "channel" | "room" | "server_only"
	ChannelID string `json:"channel_id,omitempty"` // required when Scope == "channel"
}

// Persistence abstracts SQLite storage for modules, secrets, and isolated module KV.
type Persistence interface {
	ListModules() ([]PersistedModule, error)
	GetModule(moduleID string) (PersistedModule, error)
	UpsertModule(rec PersistedModule) error
	DeleteModule(moduleID string) error
	GetModuleKV(moduleID, scope, key string) (KVEntry, error)
	ListModuleKV(moduleID, scope string) ([]KVEntry, error)
	SetModuleKVWithQuota(entry KVEntry, maxKeys int, maxTotalBytes int64) error
	DeleteModuleKV(moduleID, scope, key string) error
	SetModuleSecret(moduleID, key, value, updatedBy string, updatedAt int64) error
	DeleteModuleSecret(moduleID, key string) error
	ListModuleSecretKeys(moduleID string) ([]string, error)
	GetModuleSecrets(moduleID string) (map[string]string, error)
}

// BootstrapFlagStore is an optional Persistence extension for recording one-time optional-plugin seeding.
type BootstrapFlagStore interface {
	HasServerFlag(name string) (bool, error)
	SetServerFlag(name string) error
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

// ModuleRoute describes one HTTP endpoint contributed dynamically by a server or hybrid module.
type ModuleRoute struct {
	Pattern     string
	RequireAuth bool
	Handler     http.HandlerFunc
}

// RouteProvider is an optional interface implemented by server/hybrid module handlers
// that register HTTP endpoints with Core for automatic enabled-state gating.
type RouteProvider interface {
	HTTPRoutes() []ModuleRoute
}

// WebhookCaller executes SSRF- and HTTPS-validated outbound HTTP webhooks for third-party server/hybrid modules.
type WebhookCaller func(ctx context.Context, rawURL string, body map[string]any, secrets map[string]string) (map[string]any, error)

// BroadcastFunc pushes redacted module lifecycle events to connected WebSocket clients.
type BroadcastFunc func(eventType string, payload map[string]any)

// EventDeliverFunc delivers an audience-scoped module event to authorized WebSocket recipients.
type EventDeliverFunc func(audience EventAudience, actorUserID, eventType string, payload map[string]any)

// ChannelAccessChecker verifies whether an actor can access a specific channel.
type ChannelAccessChecker func(channelID, userID, role string) (bool, error)

type loadedEntry struct {
	state   ModuleState
	handler ServerHandler
}

// Registry manages HyperCord's Core <-> Modules lifecycle, isolation, dependencies, permissions, and events.
type Registry struct {
	mu             sync.RWMutex
	store          Persistence
	bus            *EventBus
	log            *slog.Logger
	entries        map[string]*loadedEntry
	builtins       map[string]Manifest
	handlers       map[string]ServerHandler
	seededOptional map[string]bool
	broadcast      BroadcastFunc
	deliverEvent   EventDeliverFunc
	channelAccess  ChannelAccessChecker
	webhookCaller  WebhookCaller

	eventRateMu sync.Mutex
	eventRates  map[string][]time.Time
}

func NewRegistry(st Persistence, log *slog.Logger) *Registry {
	if log == nil {
		log = slog.Default()
	}
	r := &Registry{
		store:          st,
		bus:            NewEventBus(log),
		log:            log,
		entries:        make(map[string]*loadedEntry),
		builtins:       make(map[string]Manifest),
		handlers:       make(map[string]ServerHandler),
		seededOptional: make(map[string]bool),
		eventRates:     make(map[string][]time.Time),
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

func (r *Registry) SetEventDeliverer(fn EventDeliverFunc) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.deliverEvent = fn
}

func (r *Registry) SetChannelAccessChecker(fn ChannelAccessChecker) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.channelAccess = fn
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

// MountRoutes enumerates HTTP routes contributed by registered server/hybrid module handlers
// in deterministic module ID order so Core mounts and gates them without hardcoding feature paths.
func (r *Registry) MountRoutes(mount func(moduleID string, route ModuleRoute)) {
	if mount == nil {
		return
	}
	r.mu.RLock()
	ids := make([]string, 0, len(r.handlers))
	for id := range r.handlers {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	type collected struct {
		moduleID string
		routes   []ModuleRoute
	}
	items := make([]collected, 0, len(ids))
	for _, id := range ids {
		if rp, ok := r.handlers[id].(RouteProvider); ok {
			routes := rp.HTTPRoutes()
			if len(routes) > 0 {
				items = append(items, collected{moduleID: id, routes: routes})
			}
		}
	}
	r.mu.RUnlock()

	for _, item := range items {
		for _, route := range item.routes {
			if route.Pattern == "" || route.Handler == nil {
				continue
			}
			mount(item.moduleID, route)
		}
	}
}

// PublicState strips secret settings and webhook URLs so public API responses and WS broadcasts never disclose credentials.
func PublicState(st ModuleState) ModuleState {
	out := cloneState(st)
	secretSet := secretFieldSet(out.Manifest.SettingsSchema)
	for k := range secretSet {
		delete(out.Settings, k)
	}
	if out.Manifest.Entrypoints.Server != nil {
		srvCopy := *out.Manifest.Entrypoints.Server
		srvCopy.WebhookURL = ""
		out.Manifest.Entrypoints.Server = &srvCopy
	}
	return out
}

// Bootstrap seeds built-in modules on first launch, restores persisted state across restarts,
// quarantines broken/cyclic modules without affecting independent components, and activates
// enabled modules in topological dependency order.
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
				settings = MigrateSettings(bm.SettingsSchema, parsed)
			}
		}
		var secretKeys []string
		if r.store != nil {
			secretKeys, _ = r.store.ListModuleSecretKeys(id)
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
				SecretKeys:  secretKeys,
				InstalledBy: installedBy,
				InstalledAt: installedAt,
				UpdatedAt:   now,
			},
			handler: r.handlers[id],
		}
	}

	// Migrate legacy builtin.soundpad (pre-v2.3.0) to removable plugin.soundpad seamlessly.
	if legacy, hasLegacy := existing[BuiltinSoundpadID]; hasLegacy {
		delete(existing, BuiltinSoundpadID)
		if _, hasNew := existing[PluginSoundpadID]; !hasNew {
			sm := SoundpadManifest()
			settings := defaultSettings(sm.SettingsSchema)
			var parsed map[string]any
			if err := json.Unmarshal([]byte(legacy.SettingsJSON), &parsed); err == nil && parsed != nil {
				settings = MigrateSettings(sm.SettingsSchema, parsed)
			}
			manifestRaw, _ := json.Marshal(sm)
			settingsRaw, _ := json.Marshal(settings)
			migrated := PersistedModule{
				ModuleID:     PluginSoundpadID,
				Kind:         string(sm.Kind),
				Version:      sm.Version,
				Builtin:      false,
				Enabled:      legacy.Enabled,
				ManifestJSON: string(manifestRaw),
				SettingsJSON: string(settingsRaw),
				InstalledBy:  legacy.InstalledBy,
				InstalledAt:  legacy.InstalledAt,
				UpdatedAt:    now,
			}
			if r.store != nil {
				if err := r.store.UpsertModule(migrated); err == nil {
					_ = r.store.DeleteModule(BuiltinSoundpadID)
				}
			}
			existing[PluginSoundpadID] = migrated
		} else if r.store != nil {
			_ = r.store.DeleteModule(BuiltinSoundpadID)
		}
		flagName := "mod_seeded:" + PluginSoundpadID
		r.seededOptional[flagName] = true
		if flagStore, ok := r.store.(BootstrapFlagStore); ok {
			_ = flagStore.SetServerFlag(flagName)
		}
	}

	// Seed optional first-party removable plugins (e.g., Soundpad) ONCE on fresh installations.
	// Once an admin uninstalls an optional plugin, Bootstrap respects that choice across restarts.
	for _, om := range OptionalPreinstalledManifests() {
		flagName := "mod_seeded:" + om.ID
		if _, alreadyPresent := existing[om.ID]; alreadyPresent {
			r.seededOptional[flagName] = true
			if flagStore, ok := r.store.(BootstrapFlagStore); ok {
				_ = flagStore.SetServerFlag(flagName)
			}
			continue
		}
		alreadySeeded := r.seededOptional[flagName]
		if !alreadySeeded {
			if flagStore, ok := r.store.(BootstrapFlagStore); ok {
				if seeded, err := flagStore.HasServerFlag(flagName); err == nil && seeded {
					alreadySeeded = true
				}
			}
		}
		if alreadySeeded {
			continue
		}
		settings := defaultSettings(om.SettingsSchema)
		manifestRaw, _ := json.Marshal(om)
		settingsRaw, _ := json.Marshal(settings)
		rec := PersistedModule{
			ModuleID:     om.ID,
			Kind:         string(om.Kind),
			Version:      om.Version,
			Builtin:      false,
			Enabled:      true,
			ManifestJSON: string(manifestRaw),
			SettingsJSON: string(settingsRaw),
			InstalledBy:  "system",
			InstalledAt:  now,
			UpdatedAt:    now,
		}
		if r.store != nil {
			if err := r.store.UpsertModule(rec); err != nil {
				r.mu.Unlock()
				return fmt.Errorf("seed optional module %s: %w", om.ID, err)
			}
		}
		existing[om.ID] = rec
		r.seededOptional[flagName] = true
		if flagStore, ok := r.store.(BootstrapFlagStore); ok {
			_ = flagStore.SetServerFlag(flagName)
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
			settings = MigrateSettings(m.SettingsSchema, settings)
		}
		var secretKeys []string
		if r.store != nil {
			secretKeys, _ = r.store.ListModuleSecretKeys(id)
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
				SecretKeys:  secretKeys,
				InstalledBy: row.InstalledBy,
				InstalledAt: row.InstalledAt,
				UpdatedAt:   row.UpdatedAt,
			},
			handler: r.handlers[id],
		}
	}

	// Detect cycles in persisted graph: mark ONLY cyclic components as "error" while keeping independent modules healthy.
	cyclicIDs := r.findCyclicModulesLocked()
	for id := range cyclicIDs {
		if entry, ok := r.entries[id]; ok && !entry.state.Builtin {
			entry.state.Status = "error"
			entry.state.Enabled = false
			entry.state.LastError = fmt.Sprintf("%s: module %q participates in a dependency cycle", ErrCyclicDependency.Error(), id)
		}
	}

	// Re-verify dependency satisfaction iteratively to a fixed point (cascading failures from cyclic/errored deps).
	for {
		changed := false
		for _, entry := range r.entries {
			if entry.state.Status != "active" {
				continue
			}
			if err := r.checkDependenciesLocked(entry.state.Manifest, true); err != nil {
				entry.state.Status = "error"
				entry.state.Enabled = false
				entry.state.LastError = err.Error()
				changed = true
			}
		}
		if !changed {
			break
		}
	}

	// Compute deterministic topological activation order (dependencies before dependents).
	orderedIDs := r.topologicalActiveOrderLocked()
	type startTarget struct {
		entry    *loadedEntry
		settings map[string]any
	}
	toStart := make([]startTarget, 0, len(orderedIDs))
	for _, id := range orderedIDs {
		e := r.entries[id]
		if e != nil && e.state.Enabled && e.state.Status == "active" && e.handler != nil {
			toStart = append(toStart, startTarget{
				entry:    e,
				settings: cloneMap(e.state.Settings),
			})
		}
	}
	r.mu.Unlock()

	for _, target := range toStart {
		if err := target.entry.handler.OnEnable(ctx, target.settings); err != nil {
			r.mu.Lock()
			target.entry.state.Status = "error"
			target.entry.state.Enabled = false
			target.entry.state.LastError = err.Error()
			r.mu.Unlock()
			r.log.Error("module OnEnable failed", "module_id", target.entry.state.ModuleID, "err", err)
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

// List returns redacted public states for all registered modules sorted deterministically (built-ins first, then by ID).
func (r *Registry) List() []ModuleState {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]ModuleState, 0, len(r.entries))
	for _, e := range r.entries {
		out = append(out, PublicState(e.state))
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Builtin != out[j].Builtin {
			return out[i].Builtin
		}
		return out[i].ModuleID < out[j].ModuleID
	})
	return out
}

// Get returns the redacted public state for one module.
func (r *Registry) Get(moduleID string) (ModuleState, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	e, ok := r.entries[moduleID]
	if !ok {
		return ModuleState{}, ErrModuleNotFound
	}
	return PublicState(e.state), nil
}

// GetAdmin returns the admin view of a module (preserving WebhookURL and secret key names, never plaintext secret values).
func (r *Registry) GetAdmin(moduleID string) (ModuleState, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	e, ok := r.entries[moduleID]
	if !ok {
		return ModuleState{}, ErrModuleNotFound
	}
	st := cloneState(e.state)
	for k := range secretFieldSet(st.Manifest.SettingsSchema) {
		delete(st.Settings, k)
	}
	return st, nil
}

// GetSecrets returns stored secrets for a module (caller MUST enforce admin authorization).
func (r *Registry) GetSecrets(moduleID string) (map[string]string, error) {
	r.mu.RLock()
	_, ok := r.entries[moduleID]
	st := r.store
	r.mu.RUnlock()
	if !ok {
		return nil, ErrModuleNotFound
	}
	if st == nil {
		return map[string]string{}, nil
	}
	return st.GetModuleSecrets(moduleID)
}

// SetSecret writes or updates one declared secret setting (or "webhook_secret") for a module.
func (r *Registry) SetSecret(moduleID, key, value string, actor Actor) ([]string, error) {
	key = strings.TrimSpace(key)
	if !settingKeyPattern.MatchString(key) {
		return nil, fmt.Errorf("%w: invalid secret key %q", ErrInvalidSettings, key)
	}
	if len(value) == 0 || len([]rune(value)) > 2048 {
		return nil, fmt.Errorf("%w: secret value must be 1..2048 characters", ErrInvalidSettings)
	}

	r.mu.Lock()
	entry, ok := r.entries[moduleID]
	if !ok {
		r.mu.Unlock()
		return nil, ErrModuleNotFound
	}
	if !isAllowedSecretKey(entry.state.Manifest, key) {
		r.mu.Unlock()
		return nil, fmt.Errorf("%w: secret key %q is not declared in settings_schema", ErrInvalidSettings, key)
	}
	now := time.Now().Unix()
	if r.store != nil {
		if err := r.store.SetModuleSecret(moduleID, key, value, actor.UserID, now); err != nil {
			r.mu.Unlock()
			return nil, err
		}
		keys, err := r.store.ListModuleSecretKeys(moduleID)
		if err != nil {
			r.mu.Unlock()
			return nil, err
		}
		entry.state.SecretKeys = keys
	} else {
		entry.state.SecretKeys = addUniqueSorted(entry.state.SecretKeys, key)
	}
	entry.state.UpdatedAt = now
	keysCopy := append([]string(nil), entry.state.SecretKeys...)
	r.mu.Unlock()
	return keysCopy, nil
}

// DeleteSecret deletes one stored secret key for a module.
func (r *Registry) DeleteSecret(moduleID, key string) ([]string, error) {
	key = strings.TrimSpace(key)
	if !settingKeyPattern.MatchString(key) {
		return nil, fmt.Errorf("%w: invalid secret key %q", ErrInvalidSettings, key)
	}
	r.mu.Lock()
	entry, ok := r.entries[moduleID]
	if !ok {
		r.mu.Unlock()
		return nil, ErrModuleNotFound
	}
	if r.store != nil {
		if err := r.store.DeleteModuleSecret(moduleID, key); err != nil {
			r.mu.Unlock()
			return nil, err
		}
		keys, err := r.store.ListModuleSecretKeys(moduleID)
		if err != nil {
			r.mu.Unlock()
			return nil, err
		}
		entry.state.SecretKeys = keys
	} else {
		entry.state.SecretKeys = removeString(entry.state.SecretKeys, key)
	}
	entry.state.UpdatedAt = time.Now().Unix()
	keysCopy := append([]string(nil), entry.state.SecretKeys...)
	r.mu.Unlock()
	return keysCopy, nil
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
	settings, err := ValidateAndNormalizeSettings(m.SettingsSchema, defaultSettings(m.SettingsSchema))
	if err != nil {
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
	if err := r.detectDependencyCycleLocked(m.ID, m.Dependencies); err != nil {
		r.mu.Unlock()
		return ModuleState{}, err
	}
	if err := r.checkDependenciesLocked(m, true); err != nil {
		r.mu.Unlock()
		return ModuleState{}, err
	}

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
	handler := r.handlers[m.ID]
	r.entries[m.ID] = &loadedEntry{state: st, handler: handler}
	pub := PublicState(st)
	bc := r.broadcast
	settingsCopy := cloneMap(settings)
	r.mu.Unlock()

	if handler != nil {
		if err := handler.OnEnable(ctx, settingsCopy); err != nil {
			r.log.Warn("installed module OnEnable returned error", "module_id", m.ID, "err", err)
		}
	}

	r.bus.Publish(Event{
		Topic:        "core.module.installed",
		SourceModule: "core",
		ActorUserID:  actor.UserID,
		Payload:      map[string]any{"module_id": pub.ModuleID, "version": pub.Version, "kind": pub.Kind},
	})
	if bc != nil {
		bc("module.updated", map[string]any{"action": "installed", "module": pub})
	}
	return pub, nil
}

// Update upgrades an installed third-party module in-place while preserving compatible settings & isolated KV data.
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
	if err := r.detectDependencyCycleLocked(moduleID, m.Dependencies); err != nil {
		r.mu.Unlock()
		return ModuleState{}, err
	}
	if err := r.checkDependenciesLocked(m, entry.state.Enabled); err != nil {
		r.mu.Unlock()
		return ModuleState{}, err
	}
	// Verify no installed dependent (required OR optional) is broken by the new version.
	// This keeps runtime invariants consistent with Bootstrap's checkDependenciesLocked.
	for otherID, other := range r.entries {
		if otherID == moduleID {
			continue
		}
		for _, dep := range other.state.Manifest.Dependencies {
			if dep.ID == moduleID && dep.VersionRange != "" {
				ok, err := SatisfiesVersionRange(m.Version, dep.VersionRange)
				if err != nil || !ok {
					r.mu.Unlock()
					return ModuleState{}, fmt.Errorf("%w: %s requires %s %s", ErrDependentActive, otherID, moduleID, dep.VersionRange)
				}
			}
		}
	}

	// Field-level settings migration: keep every compatible setting, reset only individually incompatible fields.
	settings := MigrateSettings(m.SettingsSchema, entry.state.Settings)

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
	pub := PublicState(entry.state)
	bc := r.broadcast
	r.mu.Unlock()

	r.bus.Publish(Event{
		Topic:        "core.module.updated",
		SourceModule: "core",
		ActorUserID:  actor.UserID,
		Payload:      map[string]any{"module_id": pub.ModuleID, "version": pub.Version, "kind": pub.Kind},
	})
	if bc != nil {
		bc("module.updated", map[string]any{"action": "updated", "module": pub})
	}
	return pub, nil
}

// SetEnabled enables or disables any module (built-in or third-party) while enforcing dependency invariants
// and persistence-first atomic rollback so runtime state, EventBus subscriptions, and SQLite never diverge.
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
		if err := r.detectDependencyCycleLocked(moduleID, entry.state.Manifest.Dependencies); err != nil {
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

	if enabled && handler != nil {
		if err := handler.OnEnable(ctx, settingsCopy); err != nil {
			return ModuleState{}, err
		}
	}

	r.mu.Lock()
	entry, ok = r.entries[moduleID]
	if !ok {
		r.mu.Unlock()
		return ModuleState{}, ErrModuleNotFound
	}
	prevEnabled := entry.state.Enabled
	prevStatus := entry.state.Status
	prevLastErr := entry.state.LastError
	prevUpdatedAt := entry.state.UpdatedAt

	now := time.Now().Unix()
	manifestRaw, _ := json.Marshal(entry.state.Manifest)
	settingsRaw, _ := json.Marshal(entry.state.Settings)
	targetRec := PersistedModule{
		ModuleID:     entry.state.ModuleID,
		Kind:         string(entry.state.Kind),
		Version:      entry.state.Version,
		Builtin:      entry.state.Builtin,
		Enabled:      enabled,
		ManifestJSON: string(manifestRaw),
		SettingsJSON: string(settingsRaw),
		InstalledBy:  entry.state.InstalledBy,
		InstalledAt:  entry.state.InstalledAt,
		UpdatedAt:    now,
	}
	// Persistence-first: commit SQLite BEFORE mutating in-memory state or unsubscribing EventBus!
	if r.store != nil {
		if err := r.store.UpsertModule(targetRec); err != nil {
			r.mu.Unlock()
			if enabled && handler != nil {
				_ = handler.OnDisable(ctx)
			}
			return ModuleState{}, err
		}
	}

	entry.state.Enabled = enabled
	if enabled {
		entry.state.Status = "active"
		entry.state.LastError = ""
	} else {
		entry.state.Status = "disabled"
	}
	entry.state.UpdatedAt = now
	pub := PublicState(entry.state)
	bc := r.broadcast
	r.mu.Unlock()

	if !enabled {
		if handler != nil {
			if err := handler.OnDisable(ctx); err != nil {
				// Rollback persistence and in-memory state if disable hook fails.
				r.mu.Lock()
				if cur, stillExists := r.entries[moduleID]; stillExists {
					cur.state.Enabled = prevEnabled
					cur.state.Status = prevStatus
					cur.state.LastError = prevLastErr
					cur.state.UpdatedAt = prevUpdatedAt
					if r.store != nil {
						prevRec := targetRec
						prevRec.Enabled = prevEnabled
						prevRec.UpdatedAt = prevUpdatedAt
						_ = r.store.UpsertModule(prevRec)
					}
				}
				r.mu.Unlock()
				return ModuleState{}, err
			}
		}
		r.bus.UnsubscribeModule(moduleID)
	}

	r.bus.Publish(Event{
		Topic:        "core.module.state_changed",
		SourceModule: "core",
		ActorUserID:  actor.UserID,
		Payload:      map[string]any{"module_id": moduleID, "enabled": enabled},
	})
	if bc != nil {
		bc("module.updated", map[string]any{"action": "state_changed", "module": pub})
	}
	return pub, nil
}

// Uninstall removes a third-party module and its isolated KV/secrets state. Built-in modules cannot be uninstalled.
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
	handler := entry.handler
	delete(r.entries, moduleID)
	bc := r.broadcast
	r.mu.Unlock()

	if handler != nil {
		_ = handler.OnDisable(ctx)
	}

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
// Secret fields (SettingField.Secret == true) are routed to module_secrets and never persisted
// in settings_json, never returned in PublicState, and never broadcast over EventBus/WS.
func (r *Registry) UpdateSettings(moduleID string, incoming map[string]any, actor Actor) (ModuleState, error) {
	r.mu.Lock()
	entry, ok := r.entries[moduleID]
	if !ok {
		r.mu.Unlock()
		return ModuleState{}, ErrModuleNotFound
	}

	secretFields := secretFieldSet(entry.state.Manifest.SettingsSchema)
	mergedPublic := cloneMap(entry.state.Settings)
	for k := range secretFields {
		delete(mergedPublic, k)
	}
	secretUpdates := make(map[string]string)
	for k, v := range incoming {
		if secretFields[k] {
			s, ok := v.(string)
			if !ok || len([]rune(s)) > 2048 {
				r.mu.Unlock()
				return ModuleState{}, fmt.Errorf("%w: secret setting %q must be string <= 2048 chars", ErrInvalidSettings, k)
			}
			secretUpdates[k] = s
			continue
		}
		mergedPublic[k] = v
	}

	normalized, err := ValidateAndNormalizeSettings(entry.state.Manifest.SettingsSchema, mergedPublic)
	if err != nil {
		r.mu.Unlock()
		return ModuleState{}, err
	}

	now := time.Now().Unix()
	manifestRaw, _ := json.Marshal(entry.state.Manifest)
	settingsRaw, _ := json.Marshal(normalized)
	rec := PersistedModule{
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
	}

	// Persistence-first: persist module record and any secret updates BEFORE mutating in-memory state.
	var nextSecretKeys []string
	if r.store != nil {
		if err := r.store.UpsertModule(rec); err != nil {
			r.mu.Unlock()
			return ModuleState{}, err
		}
		for sk, sv := range secretUpdates {
			if sv == "" {
				if err := r.store.DeleteModuleSecret(moduleID, sk); err != nil {
					r.mu.Unlock()
					return ModuleState{}, err
				}
			} else {
				if err := r.store.SetModuleSecret(moduleID, sk, sv, actor.UserID, now); err != nil {
					r.mu.Unlock()
					return ModuleState{}, err
				}
			}
		}
		nextSecretKeys, _ = r.store.ListModuleSecretKeys(moduleID)
	} else {
		nextSecretKeys = append([]string(nil), entry.state.SecretKeys...)
		for sk, sv := range secretUpdates {
			if sv == "" {
				nextSecretKeys = removeString(nextSecretKeys, sk)
			} else {
				nextSecretKeys = addUniqueSorted(nextSecretKeys, sk)
			}
		}
	}

	entry.state.Settings = normalized
	entry.state.SecretKeys = nextSecretKeys
	entry.state.UpdatedAt = now
	pub := PublicState(entry.state)
	bc := r.broadcast
	r.mu.Unlock()

	r.bus.Publish(Event{
		Topic:        "core.module.settings_updated",
		SourceModule: "core",
		ActorUserID:  actor.UserID,
		Payload:      map[string]any{"module_id": moduleID, "settings": pub.Settings},
	})
	if bc != nil {
		bc("module.updated", map[string]any{"action": "settings_updated", "module": pub})
	}
	return pub, nil
}

// RequirePermission enforces enabled state, kind capability matrix, and declared manifest permission.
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
	if !PermissionAllowedForKind(e.state.Kind, perm) {
		return ModuleState{}, fmt.Errorf("%w: module %q (%s) cannot exercise permission %q", ErrPermissionDenied, moduleID, e.state.Kind, perm)
	}
	if !e.state.Manifest.HasPermission(perm) {
		return ModuleState{}, fmt.Errorf("%w: module %q lacks permission %q", ErrPermissionDenied, moduleID, perm)
	}
	return cloneState(e.state), nil
}

// ResolveAndAuthorizeKVScope separates caller ACL from module capability and enforces declared KVNamespaces.
// - Non-admin callers may ONLY access their own "user:<selfID>" scope (via "me" or "user:<selfID>").
// - "global" and any custom declared namespace are strictly admin-only.
// - Arbitrary undeclared scopes are always rejected.
func ResolveAndAuthorizeKVScope(manifest Manifest, rawScope string, actor Actor) (string, error) {
	scope := strings.TrimSpace(rawScope)
	if scope == "" {
		scope = "global"
	}
	isAdmin := actor.Role == "admin"

	var resolved string
	var namespaceKind string // "global" | "user" | custom token
	switch {
	case scope == "global":
		if !isAdmin {
			return "", fmt.Errorf("%w: global module KV scope requires admin", ErrPermissionDenied)
		}
		resolved = "global"
		namespaceKind = "global"
	case scope == "me":
		if strings.TrimSpace(actor.UserID) == "" {
			return "", fmt.Errorf("%w: user identity required for personal module scope", ErrPermissionDenied)
		}
		resolved = "user:" + actor.UserID
		namespaceKind = "user"
	case strings.HasPrefix(scope, "user:"):
		targetUID := strings.TrimPrefix(scope, "user:")
		if targetUID == "" || !validKVToken(targetUID) {
			return "", fmt.Errorf("%w: invalid user scope", ErrInvalidManifest)
		}
		if targetUID != actor.UserID && !isAdmin {
			return "", fmt.Errorf("%w: cannot access another user's private module scope", ErrPermissionDenied)
		}
		resolved = "user:" + targetUID
		namespaceKind = "user"
	default:
		if !validKVToken(scope) {
			return "", fmt.Errorf("%w: invalid scope", ErrInvalidManifest)
		}
		if !isAdmin {
			return "", fmt.Errorf("%w: non-admin callers may only access personal user scope", ErrPermissionDenied)
		}
		// Custom scopes MUST be explicitly declared in ServerEntrypoint.KVNamespaces.
		if manifest.Entrypoints.Server == nil || !containsString(manifest.Entrypoints.Server.KVNamespaces, scope) {
			return "", fmt.Errorf("%w: undeclared module KV scope %q", ErrPermissionDenied, scope)
		}
		resolved = scope
		namespaceKind = scope
	}

	// If the module declared an explicit KVNamespaces allowlist, enforce it for every scope.
	if manifest.Entrypoints.Server != nil && len(manifest.Entrypoints.Server.KVNamespaces) > 0 {
		allowed := false
		for _, ns := range manifest.Entrypoints.Server.KVNamespaces {
			switch namespaceKind {
			case "global":
				if ns == "global" {
					allowed = true
				}
			case "user":
				if ns == "user" || ns == "user:*" || ns == "me" {
					allowed = true
				}
			default:
				if ns == namespaceKind {
					allowed = true
				}
			}
			if allowed {
				break
			}
		}
		if !allowed {
			return "", fmt.Errorf("%w: scope %q not permitted by module kv_namespaces", ErrPermissionDenied, resolved)
		}
	}

	return resolved, nil
}

// Isolated per-module KV operations with caller ACL and atomic SQLite quota enforcement.
func (r *Registry) GetKV(moduleID, rawScope, key string, actor Actor) (KVEntry, error) {
	st, err := r.RequirePermission(moduleID, PermServerKV)
	if err != nil {
		return KVEntry{}, err
	}
	scope, err := ResolveAndAuthorizeKVScope(st.Manifest, rawScope, actor)
	if err != nil {
		return KVEntry{}, err
	}
	if !validKVToken(key) {
		return KVEntry{}, fmt.Errorf("%w: invalid key", ErrInvalidManifest)
	}
	if r.store == nil {
		return KVEntry{}, ErrModuleNotFound
	}
	return r.store.GetModuleKV(moduleID, scope, key)
}

func (r *Registry) ListKV(moduleID, rawScope string, actor Actor) ([]KVEntry, string, error) {
	st, err := r.RequirePermission(moduleID, PermServerKV)
	if err != nil {
		return nil, "", err
	}
	scope, err := ResolveAndAuthorizeKVScope(st.Manifest, rawScope, actor)
	if err != nil {
		return nil, "", err
	}
	if r.store == nil {
		return []KVEntry{}, scope, nil
	}
	entries, err := r.store.ListModuleKV(moduleID, scope)
	return entries, scope, err
}

func (r *Registry) SetKV(moduleID, rawScope, key string, raw json.RawMessage, actor Actor) (KVEntry, error) {
	st, err := r.RequirePermission(moduleID, PermServerKV)
	if err != nil {
		return KVEntry{}, err
	}
	scope, err := ResolveAndAuthorizeKVScope(st.Manifest, rawScope, actor)
	if err != nil {
		return KVEntry{}, err
	}
	if !validKVToken(key) {
		return KVEntry{}, fmt.Errorf("%w: invalid key", ErrInvalidManifest)
	}
	if len(raw) == 0 || len(raw) > MaxModuleKVValue || !json.Valid(raw) {
		return KVEntry{}, fmt.Errorf("%w: invalid or oversized JSON value", ErrInvalidSettings)
	}
	if r.store == nil {
		return KVEntry{}, errors.New("module store unavailable")
	}
	entry := KVEntry{
		ModuleID:  moduleID,
		Scope:     scope,
		Key:       key,
		Value:     raw,
		UpdatedBy: actor.UserID,
		UpdatedAt: time.Now().Unix(),
	}
	if err := r.store.SetModuleKVWithQuota(entry, MaxModuleKVKeys, MaxModuleKVBytes); err != nil {
		return KVEntry{}, err
	}
	return entry, nil
}

func (r *Registry) DeleteKV(moduleID, rawScope, key string, actor Actor) error {
	st, err := r.RequirePermission(moduleID, PermServerKV)
	if err != nil {
		return err
	}
	scope, err := ResolveAndAuthorizeKVScope(st.Manifest, rawScope, actor)
	if err != nil {
		return err
	}
	if !validKVToken(key) {
		return fmt.Errorf("%w: invalid key", ErrInvalidManifest)
	}
	if r.store == nil {
		return nil
	}
	return r.store.DeleteModuleKV(moduleID, scope, key)
}

func (r *Registry) allowModuleEventRate(userID, moduleID string) bool {
	bucket := userID + "\x00" + moduleID
	now := time.Now()
	cutoff := now.Add(-time.Minute)

	r.eventRateMu.Lock()
	defer r.eventRateMu.Unlock()
	for k, times := range r.eventRates {
		kept := times[:0]
		for _, ts := range times {
			if ts.After(cutoff) {
				kept = append(kept, ts)
			}
		}
		if len(kept) == 0 {
			delete(r.eventRates, k)
		} else {
			r.eventRates[k] = kept
		}
	}
	if _, exists := r.eventRates[bucket]; !exists && len(r.eventRates) >= maxTrackedEventBuckets {
		// Evict one arbitrary stale bucket instead of globally failing closed.
		for k := range r.eventRates {
			delete(r.eventRates, k)
			break
		}
	}
	if len(r.eventRates[bucket]) >= maxModuleEventsPerMinute {
		return false
	}
	r.eventRates[bucket] = append(r.eventRates[bucket], now)
	return true
}

// EmitModuleEvent publishes a permission-, ACL-, audience-, and rate-checked event from a module
// with default "self" audience (never blind global broadcast).
func (r *Registry) EmitModuleEvent(moduleID, topic string, payload map[string]any, actor Actor) error {
	_, err := r.EmitModuleEventWithOptions(moduleID, topic, payload, EventAudience{Scope: "self"}, "", actor)
	return err
}

// EmitModuleEventWithAudience publishes an audience-scoped module event onto the EventBus and authorized WS targets.
func (r *Registry) EmitModuleEventWithAudience(moduleID, topic string, payload map[string]any, audience EventAudience, actor Actor) error {
	_, err := r.EmitModuleEventWithOptions(moduleID, topic, payload, audience, "", actor)
	return err
}

// EmitModuleEventWithOptions publishes an audience-scoped module event with an optional client correlation event_id
// and returns the authoritative server-assigned Event envelope.
func (r *Registry) EmitModuleEventWithOptions(moduleID, topic string, payload map[string]any, audience EventAudience, rawEventID string, actor Actor) (Event, error) {
	st, err := r.RequirePermission(moduleID, PermEventsEmit)
	if err != nil {
		return Event{}, err
	}
	prefix := "mod." + moduleID + "."
	if !strings.HasPrefix(topic, prefix) {
		return Event{}, fmt.Errorf("%w: module %q may only emit topics prefixed with %q", ErrPermissionDenied, moduleID, prefix)
	}

	isAdmin := actor.Role == "admin"
	allowMemberEmit := st.Manifest.Entrypoints.Server != nil && st.Manifest.Entrypoints.Server.AllowMemberEmit
	if !isAdmin && !allowMemberEmit {
		return Event{}, fmt.Errorf("%w: emitting module events requires admin or explicit module allow_member_emit", ErrPermissionDenied)
	}

	scope := strings.TrimSpace(audience.Scope)
	if scope == "" {
		scope = "self"
	}
	channelID := strings.TrimSpace(audience.ChannelID)
	switch scope {
	case "self":
		if strings.TrimSpace(actor.UserID) == "" {
			return Event{}, fmt.Errorf("%w: user identity required for self audience", ErrPermissionDenied)
		}
	case "admins", "room", "server_only":
		if !isAdmin {
			return Event{}, fmt.Errorf("%w: audience %q requires admin", ErrPermissionDenied, scope)
		}
	case "channel":
		if channelID == "" || len(channelID) > 128 {
			return Event{}, fmt.Errorf("%w: channel_id is required for channel audience", ErrInvalidManifest)
		}
		r.mu.RLock()
		checker := r.channelAccess
		r.mu.RUnlock()
		if checker == nil {
			return Event{}, fmt.Errorf("%w: channel ACL verification unavailable", ErrPermissionDenied)
		}
		allowed, err := checker(channelID, actor.UserID, actor.Role)
		if err != nil || !allowed {
			return Event{}, fmt.Errorf("%w: actor cannot emit module event to channel %q", ErrPermissionDenied, channelID)
		}
	default:
		return Event{}, fmt.Errorf("%w: unsupported event audience %q", ErrInvalidManifest, scope)
	}

	eventID := strings.TrimSpace(rawEventID)
	if eventID != "" {
		if len(eventID) > 128 {
			return Event{}, fmt.Errorf("%w: event_id exceeds 128 bytes", ErrInvalidManifest)
		}
		for i := 0; i < len(eventID); i++ {
			c := eventID[i]
			if c < 0x21 || c > 0x7e {
				return Event{}, fmt.Errorf("%w: event_id must be printable ASCII without spaces", ErrInvalidManifest)
			}
		}
	} else {
		eventID = fmt.Sprintf("evt-%d-%s", time.Now().UnixNano(), moduleID)
	}

	if !r.allowModuleEventRate(actor.UserID, moduleID) {
		return Event{}, ErrRateLimited
	}

	normalizedAudience := EventAudience{Scope: scope, ChannelID: channelID}
	ev := Event{
		EventID:      eventID,
		Topic:        topic,
		SourceModule: moduleID,
		ActorUserID:  actor.UserID,
		ChannelID:    channelID,
		Audience:     scope,
		Timestamp:    time.Now().Unix(),
		Payload:      payload,
	}
	r.bus.Publish(ev)

	if scope == "server_only" {
		return ev, nil
	}

	r.mu.RLock()
	deliver := r.deliverEvent
	bc := r.broadcast
	r.mu.RUnlock()

	wsPayload := map[string]any{
		"event_id":      ev.EventID,
		"module_id":     moduleID,
		"topic":         topic,
		"actor_user_id": actor.UserID,
		"audience":      scope,
		"channel_id":    channelID,
		"timestamp":     ev.Timestamp,
		"payload":       payload,
	}
	if deliver != nil {
		deliver(normalizedAudience, actor.UserID, "module.event", wsPayload)
	} else if bc != nil && scope == "room" {
		bc("module.event", wsPayload)
	}
	return ev, nil
}

// ListRecentEvents returns recent module EventBus history filtered by moduleIDFilter (optional)
// and strictly enforced against the caller's ACL/audience scope.
func (r *Registry) ListRecentEvents(moduleIDFilter string, limit int, actor Actor) []Event {
	if limit <= 0 || limit > 128 {
		limit = 50
	}
	all := r.bus.Recent(128)
	r.mu.RLock()
	checker := r.channelAccess
	r.mu.RUnlock()

	isAdmin := actor.Role == "admin"
	filterMod := strings.TrimSpace(moduleIDFilter)
	out := make([]Event, 0, len(all))
	for _, ev := range all {
		if filterMod != "" && ev.SourceModule != filterMod {
			continue
		}
		if !isAdmin {
			switch ev.Audience {
			case "room":
				// visible to authenticated room members
			case "self":
				if ev.ActorUserID == "" || ev.ActorUserID != actor.UserID {
					continue
				}
			case "channel":
				if ev.ChannelID == "" || checker == nil {
					continue
				}
				allowed, err := checker(ev.ChannelID, actor.UserID, actor.Role)
				if err != nil || !allowed {
					continue
				}
			default:
				// admins, server_only, or internal core events stay hidden from non-admins
				continue
			}
		}
		out = append(out, ev)
	}
	if len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out
}

// InvokeAction executes a declared server-side action for a built-in or third-party server/hybrid module.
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
	if entry.state.Kind == KindClient || entry.state.Manifest.Entrypoints.Server == nil {
		r.mu.RUnlock()
		return nil, fmt.Errorf("%w: client-only module cannot run server actions", ErrPermissionDenied)
	}
	manifest := entry.state.Manifest
	handler := entry.handler
	webhookCaller := r.webhookCaller
	stCopy := PublicState(entry.state)
	r.mu.RUnlock()

	// Enforce declared Server.Actions allowlist BEFORE dispatching any native or declarative handler.
	declared := false
	for _, a := range manifest.Entrypoints.Server.Actions {
		if a == action {
			declared = true
			break
		}
	}
	if !declared {
		return nil, fmt.Errorf("%w: action %q not declared by module %q", ErrPermissionDenied, action, moduleID)
	}

	if handler != nil {
		return handler.HandleAction(ctx, action, payload, actor)
	}

	switch action {
	case "status":
		return map[string]any{
			"module_id": stCopy.ModuleID,
			"version":   stCopy.Version,
			"kind":      stCopy.Kind,
			"status":    stCopy.Status,
			"enabled":   stCopy.Enabled,
		}, nil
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
		res, err := r.GetKV(moduleID, scope, key, actor)
		if err != nil {
			return nil, err
		}
		return map[string]any{"entry": res}, nil
	case "kv.list":
		scope, _ := payload["scope"].(string)
		items, resolvedScope, err := r.ListKV(moduleID, scope, actor)
		if err != nil {
			return nil, err
		}
		return map[string]any{"scope": resolvedScope, "entries": items}, nil
	case "kv.delete":
		key, _ := payload["key"].(string)
		scope, _ := payload["scope"].(string)
		if err := r.DeleteKV(moduleID, scope, key, actor); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true}, nil
	case "event.emit":
		topic, _ := payload["topic"].(string)
		data, _ := payload["payload"].(map[string]any)
		audScope, _ := payload["audience"].(string)
		audChan, _ := payload["channel_id"].(string)
		if err := r.EmitModuleEventWithAudience(moduleID, topic, data, EventAudience{Scope: audScope, ChannelID: audChan}, actor); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true, "topic": topic}, nil
	}

	if manifest.Entrypoints.Server.WebhookURL != "" {
		if actor.Role != "admin" {
			return nil, fmt.Errorf("%w: invoking webhook actions requires admin", ErrPermissionDenied)
		}
		if _, err := r.RequirePermission(moduleID, PermServerWebhook); err != nil {
			return nil, err
		}
		if webhookCaller == nil {
			return nil, errors.New("webhook caller not configured")
		}
		var secrets map[string]string
		if r.store != nil {
			secrets, _ = r.store.GetModuleSecrets(moduleID)
		}
		return webhookCaller(ctx, manifest.Entrypoints.Server.WebhookURL, map[string]any{
			"module_id": moduleID,
			"version":   manifest.Version,
			"action":    action,
			"actor_id":  actor.UserID,
			"payload":   payload,
		}, secrets)
	}

	return nil, fmt.Errorf("%w: action %q has no server handler or webhook", ErrActionNotImplemented, action)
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
		if requireEnabled && (!target.state.Enabled || target.state.Status != "active") {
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

// detectDependencyCycleLocked checks whether installing/updating candidateID with candidateDeps creates a cycle.
func (r *Registry) detectDependencyCycleLocked(candidateID string, candidateDeps []Dependency) error {
	adj := make(map[string][]string, len(r.entries)+1)
	for id, e := range r.entries {
		if id == candidateID {
			continue
		}
		for _, dep := range e.state.Manifest.Dependencies {
			adj[id] = append(adj[id], dep.ID)
		}
	}
	for _, dep := range candidateDeps {
		adj[candidateID] = append(adj[candidateID], dep.ID)
	}

	// 3-color DFS from candidateID: 0=unvisited, 1=visiting, 2=visited.
	color := make(map[string]int, len(adj))
	var dfs func(node string) bool
	dfs = func(node string) bool {
		color[node] = 1
		for _, next := range adj[node] {
			if color[next] == 1 {
				return true
			}
			if color[next] == 0 {
				if dfs(next) {
					return true
				}
			}
		}
		color[node] = 2
		return false
	}
	if dfs(candidateID) {
		return fmt.Errorf("%w: dependency cycle detected involving %q", ErrCyclicDependency, candidateID)
	}
	return nil
}

// findCyclicModulesLocked identifies every module ID that participates in a directed dependency cycle.
func (r *Registry) findCyclicModulesLocked() map[string]bool {
	cyclic := make(map[string]bool)
	for startID := range r.entries {
		// Check if startID can reach itself via >=1 dependency edges.
		visited := make(map[string]bool)
		stack := make([]string, 0)
		if entry := r.entries[startID]; entry != nil {
			for _, dep := range entry.state.Manifest.Dependencies {
				stack = append(stack, dep.ID)
			}
		}
		for len(stack) > 0 {
			cur := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if cur == startID {
				cyclic[startID] = true
				break
			}
			if visited[cur] {
				continue
			}
			visited[cur] = true
			if entry := r.entries[cur]; entry != nil {
				for _, dep := range entry.state.Manifest.Dependencies {
					stack = append(stack, dep.ID)
				}
			}
		}
	}
	return cyclic
}

// topologicalActiveOrderLocked returns active module IDs sorted so every dependency precedes its dependents.
func (r *Registry) topologicalActiveOrderLocked() []string {
	active := make(map[string]*loadedEntry)
	inDegree := make(map[string]int)
	dependents := make(map[string][]string)

	for id, e := range r.entries {
		if e.state.Enabled && e.state.Status == "active" {
			active[id] = e
			inDegree[id] = 0
		}
	}
	for id, e := range active {
		for _, dep := range e.state.Manifest.Dependencies {
			if _, depActive := active[dep.ID]; depActive {
				inDegree[id]++
				dependents[dep.ID] = append(dependents[dep.ID], id)
			}
		}
	}

	sortReady := func(ids []string) {
		sort.Slice(ids, func(i, j int) bool {
			ei, ej := active[ids[i]], active[ids[j]]
			if ei.state.Builtin != ej.state.Builtin {
				return ei.state.Builtin
			}
			return ids[i] < ids[j]
		})
	}

	ready := make([]string, 0, len(active))
	for id, deg := range inDegree {
		if deg == 0 {
			ready = append(ready, id)
		}
	}
	sortReady(ready)

	ordered := make([]string, 0, len(active))
	for len(ready) > 0 {
		cur := ready[0]
		ready = ready[1:]
		ordered = append(ordered, cur)
		for _, next := range dependents[cur] {
			inDegree[next]--
			if inDegree[next] == 0 {
				ready = append(ready, next)
			}
		}
		sortReady(ready)
	}
	return ordered
}

func secretFieldSet(schema []SettingField) map[string]bool {
	out := make(map[string]bool)
	for _, f := range schema {
		if f.Secret {
			out[f.Key] = true
		}
	}
	return out
}

func isAllowedSecretKey(m Manifest, key string) bool {
	if key == "webhook_secret" && m.HasPermission(PermServerWebhook) {
		return true
	}
	for _, f := range m.SettingsSchema {
		if f.Key == key && f.Secret {
			return true
		}
	}
	return false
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
		if f.Secret {
			continue
		}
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
	if len(st.SecretKeys) > 0 {
		st.SecretKeys = append([]string(nil), st.SecretKeys...)
	}
	if st.Manifest.Entrypoints.Server != nil {
		srv := *st.Manifest.Entrypoints.Server
		st.Manifest.Entrypoints.Server = &srv
	}
	if st.Manifest.Entrypoints.Client != nil {
		cl := *st.Manifest.Entrypoints.Client
		st.Manifest.Entrypoints.Client = &cl
	}
	return st
}

func containsString(items []string, target string) bool {
	for _, item := range items {
		if item == target {
			return true
		}
	}
	return false
}

func addUniqueSorted(items []string, val string) []string {
	if containsString(items, val) {
		return items
	}
	out := append(append([]string(nil), items...), val)
	sort.Strings(out)
	return out
}

func removeString(items []string, val string) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		if item != val {
			out = append(out, item)
		}
	}
	return out
}

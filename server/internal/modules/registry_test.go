package modules

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
)

type memStore struct {
	mu      sync.Mutex
	modules map[string]PersistedModule
	kv      map[string]map[string]map[string]KVEntry // module -> scope -> key
	secrets map[string]map[string]string             // module -> key -> value
	failOps map[string]error
}

func newMemStore() *memStore {
	return &memStore{
		modules: make(map[string]PersistedModule),
		kv:      make(map[string]map[string]map[string]KVEntry),
		secrets: make(map[string]map[string]string),
		failOps: make(map[string]error),
	}
}

func (m *memStore) ListModules() ([]PersistedModule, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]PersistedModule, 0, len(m.modules))
	for _, v := range m.modules {
		out = append(out, v)
	}
	return out, nil
}

func (m *memStore) GetModule(id string) (PersistedModule, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.modules[id]
	if !ok {
		return v, ErrModuleNotFound
	}
	return v, nil
}

func (m *memStore) UpsertModule(rec PersistedModule) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.failOps["UpsertModule"]; err != nil {
		return err
	}
	m.modules[rec.ModuleID] = rec
	return nil
}

func (m *memStore) DeleteModule(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec, ok := m.modules[id]
	if !ok || rec.Builtin {
		return ErrModuleNotFound
	}
	delete(m.modules, id)
	delete(m.kv, id)
	delete(m.secrets, id)
	return nil
}

func (m *memStore) GetModuleKV(moduleID, scope, key string) (KVEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s := m.kv[moduleID]; s != nil {
		if k := s[scope]; k != nil {
			if e, ok := k[key]; ok {
				return e, nil
			}
		}
	}
	return KVEntry{}, ErrModuleNotFound
}

func (m *memStore) ListModuleKV(moduleID, scope string) ([]KVEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []KVEntry
	if s := m.kv[moduleID]; s != nil {
		for _, e := range s[scope] {
			out = append(out, e)
		}
	}
	return out, nil
}

func (m *memStore) SetModuleKVWithQuota(entry KVEntry, maxKeys int, maxTotalBytes int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.failOps["SetModuleKVWithQuota"]; err != nil {
		return err
	}
	totalKeys := 0
	var totalBytes int64
	exists := false
	var existingBytes int64
	for sc, items := range m.kv[entry.ModuleID] {
		totalKeys += len(items)
		for k, e := range items {
			totalBytes += int64(len(e.Value))
			if sc == entry.Scope && k == entry.Key {
				exists = true
				existingBytes = int64(len(e.Value))
			}
		}
	}
	if !exists && maxKeys > 0 && totalKeys >= maxKeys {
		return ErrKVQuotaExceeded
	}
	if maxTotalBytes > 0 && totalBytes-existingBytes+int64(len(entry.Value)) > maxTotalBytes {
		return ErrKVQuotaExceeded
	}
	if m.kv[entry.ModuleID] == nil {
		m.kv[entry.ModuleID] = make(map[string]map[string]KVEntry)
	}
	if m.kv[entry.ModuleID][entry.Scope] == nil {
		m.kv[entry.ModuleID][entry.Scope] = make(map[string]KVEntry)
	}
	m.kv[entry.ModuleID][entry.Scope][entry.Key] = entry
	return nil
}

func (m *memStore) DeleteModuleKV(moduleID, scope, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s := m.kv[moduleID]; s != nil && s[scope] != nil {
		delete(s[scope], key)
	}
	return nil
}

func (m *memStore) SetModuleSecret(moduleID, key, value, updatedBy string, updatedAt int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.failOps["SetModuleSecret"]; err != nil {
		return err
	}
	if m.secrets[moduleID] == nil {
		m.secrets[moduleID] = make(map[string]string)
	}
	m.secrets[moduleID][key] = value
	return nil
}

func (m *memStore) DeleteModuleSecret(moduleID, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s := m.secrets[moduleID]; s != nil {
		delete(s, key)
	}
	return nil
}

func (m *memStore) ListModuleSecretKeys(moduleID string) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, 0)
	for k := range m.secrets[moduleID] {
		out = append(out, k)
	}
	return out, nil
}

func (m *memStore) GetModuleSecrets(moduleID string) (map[string]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[string]string)
	for k, v := range m.secrets[moduleID] {
		out[k] = v
	}
	return out, nil
}

func TestRegistryBuiltinsAndLifecycle(t *testing.T) {
	ctx := context.Background()
	ms := newMemStore()
	reg := NewRegistry(ms, nil)

	var broadcasts []string
	var bcMu sync.Mutex
	reg.SetBroadcaster(func(eventType string, payload map[string]any) {
		bcMu.Lock()
		broadcasts = append(broadcasts, eventType)
		bcMu.Unlock()
	})

	if err := reg.Bootstrap(ctx); err != nil {
		t.Fatalf("Bootstrap failed: %v", err)
	}

	// Verify all 4 core built-ins are installed, enabled, hybrid, and protected from deletion.
	for _, id := range []string{BuiltinWhiteboardID, BuiltinKanbanID, BuiltinMCPID, BuiltinTamagotchiID} {
		if !reg.IsEnabled(id) {
			t.Fatalf("expected builtin %s to be enabled by default", id)
		}
		st, err := reg.Get(id)
		if err != nil || !st.Builtin || st.Kind != KindHybrid {
			t.Fatalf("unexpected builtin state for %s: %+v err=%v", id, st, err)
		}
		// Built-ins must be protected from uninstall.
		if err := reg.Uninstall(ctx, id, Actor{UserID: "admin", Role: "admin"}); !errors.Is(err, ErrBuiltinProtected) {
			t.Fatalf("expected ErrBuiltinProtected uninstalling %s, got %v", id, err)
		}
	}

	// Verify Soundpad is now a removable optional plugin (Builtin == false) that CAN be uninstalled and reinstalled.
	spState, err := reg.Get(PluginSoundpadID)
	if err != nil || spState.Builtin || !spState.Enabled {
		t.Fatalf("expected %s to be preinstalled removable enabled plugin, got %+v err=%v", PluginSoundpadID, spState, err)
	}
	if err := reg.Uninstall(ctx, PluginSoundpadID, Actor{UserID: "admin", Role: "admin"}); err != nil {
		t.Fatalf("expected %s to be uninstallable, got %v", PluginSoundpadID, err)
	}
	if reg.IsEnabled(PluginSoundpadID) {
		t.Fatalf("expected %s disabled after uninstall", PluginSoundpadID)
	}
	if _, err := reg.Install(ctx, SoundpadManifest(), Actor{UserID: "admin", Role: "admin"}); err != nil {
		t.Fatalf("expected %s to be reinstallable, got %v", PluginSoundpadID, err)
	}
	if !reg.IsEnabled(PluginSoundpadID) {
		t.Fatalf("expected %s enabled after reinstall", PluginSoundpadID)
	}

	// Built-in can be disabled and re-enabled cleanly.
	admin := Actor{UserID: "admin-1", Username: "admin", Role: "admin"}
	if _, err := reg.SetEnabled(ctx, BuiltinKanbanID, false, admin); err != nil {
		t.Fatalf("disable kanban failed: %v", err)
	}
	if reg.IsEnabled(BuiltinKanbanID) {
		t.Fatalf("expected kanban disabled")
	}
	if _, err := reg.SetEnabled(ctx, BuiltinKanbanID, true, admin); err != nil {
		t.Fatalf("re-enable kanban failed: %v", err)
	}
	if !reg.IsEnabled(BuiltinKanbanID) {
		t.Fatalf("expected kanban re-enabled")
	}

	// Reject incompatible API version.
	badAPI := Manifest{
		ID:          "community.old-plugin",
		Name:        "Old",
		Version:     "1.0.0",
		Kind:        KindClient,
		APIVersion:  "1.0",
		Permissions: []Permission{PermUIRail},
		Entrypoints: Entrypoints{
			Client: &ClientEntrypoint{Slot: "modal", ViewType: "declarative", Title: "Old"},
		},
	}
	if _, err := reg.Install(ctx, badAPI, admin); !errors.Is(err, ErrIncompatibleAPI) {
		t.Fatalf("expected ErrIncompatibleAPI, got %v", err)
	}

	// Install client-only, server-only, and hybrid modules (hybrid depends on server module).
	clientMod := Manifest{
		ID:          "community.quick-notes",
		Name:        "Quick Notes",
		Version:     "1.0.0",
		Kind:        KindClient,
		APIVersion:  CoreAPIVersion,
		Permissions: []Permission{PermUIRail, PermStorageModule},
		Entrypoints: Entrypoints{
			Client: &ClientEntrypoint{Slot: "modal", ViewType: "declarative", Title: "Notes"},
		},
	}
	if _, err := reg.Install(ctx, clientMod, admin); err != nil {
		t.Fatalf("install client module: %v", err)
	}

	serverMod := Manifest{
		ID:          "community.kv-engine",
		Name:        "KV Engine",
		Version:     "1.2.0",
		Kind:        KindServer,
		APIVersion:  CoreAPIVersion,
		Permissions: []Permission{PermServerKV, PermEventsEmit},
		Entrypoints: Entrypoints{
			Server: &ServerEntrypoint{Actions: []string{"ping", "kv.set", "kv.get", "event.emit"}},
		},
	}
	if _, err := reg.Install(ctx, serverMod, admin); err != nil {
		t.Fatalf("install server module: %v", err)
	}

	hybridMod := Manifest{
		ID:          "community.poll-board",
		Name:        "Poll Board",
		Version:     "2.0.0",
		Kind:        KindHybrid,
		APIVersion:  CoreAPIVersion,
		Permissions: []Permission{PermUIRail, PermServerKV, PermEventsEmit, PermEventsSubscribe},
		Dependencies: []Dependency{
			{ID: "community.kv-engine", VersionRange: ">=1.0.0"},
		},
		SettingsSchema: []SettingField{
			{Key: "max_options", Type: "number", Label: "Max Options", Default: float64(5)},
		},
		Entrypoints: Entrypoints{
			Client: &ClientEntrypoint{Slot: "modal", ViewType: "declarative", Title: "Polls"},
			Server: &ServerEntrypoint{Actions: []string{"ping", "kv.set", "kv.get", "event.emit"}},
		},
	}
	if _, err := reg.Install(ctx, hybridMod, admin); err != nil {
		t.Fatalf("install hybrid module: %v", err)
	}

	// Dependency enforcement: cannot disable or uninstall community.kv-engine while community.poll-board depends on it.
	if _, err := reg.SetEnabled(ctx, "community.kv-engine", false, admin); !errors.Is(err, ErrDependentActive) {
		t.Fatalf("expected ErrDependentActive disabling dependency, got %v", err)
	}
	if err := reg.Uninstall(ctx, "community.kv-engine", admin); !errors.Is(err, ErrDependentActive) {
		t.Fatalf("expected ErrDependentActive uninstalling dependency, got %v", err)
	}

	// State isolation: KV written by community.kv-engine is invisible to community.poll-board.
	if _, err := reg.SetKV("community.kv-engine", "global", "secret", json.RawMessage(`"alpha"`), admin); err != nil {
		t.Fatalf("SetKV kv-engine: %v", err)
	}
	if _, err := reg.GetKV("community.poll-board", "global", "secret", admin); err == nil {
		t.Fatalf("expected isolated KV lookup from poll-board to fail")
	}

	// Client-only module cannot run server actions or access server:kv.
	if _, err := reg.InvokeAction(ctx, "community.quick-notes", "ping", nil, admin); !errors.Is(err, ErrPermissionDenied) {
		t.Fatalf("expected ErrPermissionDenied for client-only server action, got %v", err)
	}
	if _, err := reg.SetKV("community.quick-notes", "global", "k", json.RawMessage(`1`), admin); !errors.Is(err, ErrPermissionDenied) {
		t.Fatalf("expected ErrPermissionDenied for missing server:kv permission, got %v", err)
	}

	// Update hybrid module preserves settings & KV!
	if _, err := reg.UpdateSettings("community.poll-board", map[string]any{"max_options": float64(8)}, admin); err != nil {
		t.Fatalf("UpdateSettings failed: %v", err)
	}
	if _, err := reg.SetKV("community.poll-board", "global", "poll-1", json.RawMessage(`{"q":"test"}`), admin); err != nil {
		t.Fatalf("SetKV poll-board: %v", err)
	}
	hybridMod.Version = "2.1.0"
	updated, err := reg.Update(ctx, "community.poll-board", hybridMod, admin)
	if err != nil {
		t.Fatalf("Update hybrid module: %v", err)
	}
	if updated.Version != "2.1.0" || updated.Settings["max_options"] != float64(8) {
		t.Fatalf("expected version 2.1.0 & preserved settings, got %+v", updated)
	}
	if kv, err := reg.GetKV("community.poll-board", "global", "poll-1", admin); err != nil || string(kv.Value) != `{"q":"test"}` {
		t.Fatalf("expected preserved KV after update, got %+v err=%v", kv, err)
	}

	// EventBus wildcard matching + panic isolation + topic prefix enforcement.
	var received []Event
	reg.Bus().Subscribe("observer-1", "mod.community.poll-board.*", func(ev Event) {
		panic("simulated buggy subscriber panic")
	})
	reg.Bus().Subscribe("observer-2", "mod.community.poll-board.*", func(ev Event) {
		received = append(received, ev)
	})
	if err := reg.EmitModuleEvent("community.poll-board", "core.hijack", nil, admin); !errors.Is(err, ErrPermissionDenied) {
		t.Fatalf("expected topic prefix enforcement error, got %v", err)
	}
	if err := reg.EmitModuleEvent("community.poll-board", "mod.community.poll-board.voted", map[string]any{"choice": 1}, admin); err != nil {
		t.Fatalf("EmitModuleEvent failed: %v", err)
	}
	if len(received) != 1 || received[0].Topic != "mod.community.poll-board.voted" {
		t.Fatalf("expected observer-2 to receive event despite observer-1 panic, got %+v", received)
	}

	// Uninstall dependent first, then dependency succeeds cleanly.
	if err := reg.Uninstall(ctx, "community.poll-board", admin); err != nil {
		t.Fatalf("uninstall poll-board: %v", err)
	}
	if err := reg.Uninstall(ctx, "community.kv-engine", admin); err != nil {
		t.Fatalf("uninstall kv-engine: %v", err)
	}

	// Simulate server restart with a corrupted third-party manifest in SQLite: Core must still boot cleanly!
	_ = ms.UpsertModule(PersistedModule{
		ModuleID:     "community.corrupt",
		Kind:         "client",
		Version:      "1.0.0",
		Builtin:      false,
		Enabled:      true,
		ManifestJSON: `{not valid json`,
	})
	reg2 := NewRegistry(ms, nil)
	if err := reg2.Bootstrap(ctx); err != nil {
		t.Fatalf("restart bootstrap must not crash on corrupted third-party manifest: %v", err)
	}
	corruptState, err := reg2.Get("community.corrupt")
	if err != nil || corruptState.Status != "error" || corruptState.Enabled {
		t.Fatalf("expected corrupt module quarantined in error state, got %+v err=%v", corruptState, err)
	}
	if !reg2.IsEnabled(BuiltinWhiteboardID) {
		t.Fatalf("built-in modules must remain healthy across restart")
	}
}

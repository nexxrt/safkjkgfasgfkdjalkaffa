package modules

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestSemVerPrereleaseAndCaretBounds(t *testing.T) {
	// HC-25: prerelease precedence & exact mismatch.
	cases := []struct {
		ver   string
		expr  string
		want  bool
		label string
	}{
		{"1.2.3-beta.1", "1.2.3", false, "prerelease must not match exact release"},
		{"1.2.3-beta.1", "=1.2.3-beta.1", true, "exact prerelease matches itself"},
		{"1.2.3-beta.2", ">=1.2.3-beta.1", true, "beta.2 > beta.1"},
		{"1.2.3-alpha.9", "<1.2.3-beta.1", true, "alpha < beta"},
		{"1.2.3-1", "<1.2.3-alpha", true, "numeric prerelease < alphanumeric"},
		{"1.2.3-beta.1", ">=1.2.3", false, "prerelease < release"},
		{"1.2.3+build.42", "1.2.3", true, "build metadata ignored in precedence"},
		{"0.3.0", "^0.2.3", false, "^0.2.3 must reject 0.3.0"},
		{"0.2.9", "^0.2.3", true, "^0.2.3 accepts 0.2.9"},
		{"0.2.2", "^0.2.3", false, "^0.2.3 rejects 0.2.2"},
		{"0.0.4", "^0.0.3", false, "^0.0.3 must reject 0.0.4"},
		{"0.0.3", "^0.0.3", true, "^0.0.3 accepts 0.0.3"},
		{"1.9.9", "^1.2.3", true, "^1.2.3 accepts 1.9.9"},
		{"2.0.0", "^1.2.3", false, "^1.2.3 rejects 2.0.0"},
		{"2.0.0-alpha.1", "^1.2.3", false, "^1.2.3 rejects 2.0.0-alpha.1"},
		{"1.3.0-alpha.1", "^1.2.3", false, "stable caret rejects prerelease"},
		{"1.2.9", "~1.2.3", true, "~1.2.3 accepts 1.2.9"},
		{"1.3.0", "~1.2.3", false, "~1.2.3 rejects 1.3.0"},
	}
	for _, tc := range cases {
		got, err := SatisfiesVersionRange(tc.ver, tc.expr)
		if err != nil {
			t.Fatalf("%s (%s vs %s): unexpected err: %v", tc.label, tc.ver, tc.expr, err)
		}
		if got != tc.want {
			t.Fatalf("%s: SatisfiesVersionRange(%q, %q) = %v, want %v", tc.label, tc.ver, tc.expr, got, tc.want)
		}
	}

	// Verify Registry rejects installing dependent with incompatible prerelease / caret 0.x dep.
	ctx := context.Background()
	admin := Actor{UserID: "u-admin", Role: "admin"}
	reg := NewRegistry(newMemStore(), nil)
	_ = reg.Bootstrap(ctx)

	base := Manifest{
		ID:          "community.lib",
		Name:        "Lib",
		Version:     "0.3.0",
		Kind:        KindServer,
		APIVersion:  CoreAPIVersion,
		Permissions: []Permission{PermServerKV},
		Entrypoints: Entrypoints{Server: &ServerEntrypoint{Actions: []string{"ping"}}},
	}
	if _, err := reg.Install(ctx, base, admin); err != nil {
		t.Fatalf("install base: %v", err)
	}
	consumer := Manifest{
		ID:           "community.consumer",
		Name:         "Consumer",
		Version:      "1.0.0",
		Kind:         KindServer,
		APIVersion:   CoreAPIVersion,
		Dependencies: []Dependency{{ID: "community.lib", VersionRange: "^0.2.3"}},
		Entrypoints:  Entrypoints{Server: &ServerEntrypoint{Actions: []string{"ping"}}},
	}
	if _, err := reg.Install(ctx, consumer, admin); !errors.Is(err, ErrMissingDep) {
		t.Fatalf("expected ErrMissingDep for ^0.2.3 against 0.3.0, got %v", err)
	}
}

func TestPermissionKindMatrixAndEntrypoints(t *testing.T) {
	// HC-33: kind-specific entrypoints required.
	noClientEP := Manifest{
		ID: "community.no-client", Name: "No Client", Version: "1.0.0",
		Kind: KindClient, APIVersion: CoreAPIVersion,
	}
	if err := ValidateManifest(noClientEP); !errors.Is(err, ErrInvalidManifest) {
		t.Fatalf("expected ErrInvalidManifest for client without client entrypoint, got %v", err)
	}
	noServerEP := Manifest{
		ID: "community.no-server", Name: "No Server", Version: "1.0.0",
		Kind: KindServer, APIVersion: CoreAPIVersion,
	}
	if err := ValidateManifest(noServerEP); !errors.Is(err, ErrInvalidManifest) {
		t.Fatalf("expected ErrInvalidManifest for server without server entrypoint, got %v", err)
	}

	// HC-39: client cannot hold server:* / mcp:tools / events:emit; server cannot hold ui:* / storage:module.
	for _, forbiddenForClient := range []Permission{PermServerKV, PermServerRoutes, PermServerWS, PermServerWebhook, PermMCPTools, PermEventsEmit} {
		m := Manifest{
			ID: "community.bad-client", Name: "Bad Client", Version: "1.0.0",
			Kind: KindClient, APIVersion: CoreAPIVersion,
			Permissions: []Permission{forbiddenForClient},
			Entrypoints: Entrypoints{Client: &ClientEntrypoint{Slot: "modal", ViewType: "declarative"}},
		}
		if err := ValidateManifest(m); !errors.Is(err, ErrInvalidManifest) {
			t.Fatalf("client module with %s must be rejected, got %v", forbiddenForClient, err)
		}
	}
	for _, forbiddenForServer := range []Permission{PermUIRail, PermUICommandPalette, PermUIMessageAction, PermUISettingsTab, PermStorageModule} {
		m := Manifest{
			ID: "community.bad-server", Name: "Bad Server", Version: "1.0.0",
			Kind: KindServer, APIVersion: CoreAPIVersion,
			Permissions: []Permission{forbiddenForServer},
			Entrypoints: Entrypoints{Server: &ServerEntrypoint{Actions: []string{"ping"}}},
		}
		if err := ValidateManifest(m); !errors.Is(err, ErrInvalidManifest) {
			t.Fatalf("server module with %s must be rejected, got %v", forbiddenForServer, err)
		}
	}

	// Defense-in-depth: even if tampered directly in memory, RequirePermission enforces kind matrix.
	reg := NewRegistry(newMemStore(), nil)
	reg.entries["community.tampered"] = &loadedEntry{
		state: ModuleState{
			ModuleID: "community.tampered",
			Kind:     KindClient,
			Enabled:  true,
			Status:   "active",
			Manifest: Manifest{
				ID:          "community.tampered",
				Kind:        KindClient,
				Permissions: []Permission{PermServerKV, PermEventsEmit},
			},
		},
	}
	if _, err := reg.RequirePermission("community.tampered", PermServerKV); !errors.Is(err, ErrPermissionDenied) {
		t.Fatalf("runtime RequirePermission must block client module from server:kv, got %v", err)
	}
	if _, err := reg.RequirePermission("community.tampered", PermEventsEmit); !errors.Is(err, ErrPermissionDenied) {
		t.Fatalf("runtime RequirePermission must block client module from events:emit, got %v", err)
	}

	// Reject unsupported iframe view_type & undeclared server_action reference.
	iframeMod := Manifest{
		ID: "community.iframe", Name: "Iframe", Version: "1.0.0",
		Kind: KindClient, APIVersion: CoreAPIVersion,
		Entrypoints: Entrypoints{Client: &ClientEntrypoint{Slot: "modal", ViewType: "iframe"}},
	}
	if err := ValidateManifest(iframeMod); !errors.Is(err, ErrInvalidManifest) {
		t.Fatalf("expected iframe view_type rejected, got %v", err)
	}
	badActionRef := Manifest{
		ID: "community.badref", Name: "BadRef", Version: "1.0.0",
		Kind: KindHybrid, APIVersion: CoreAPIVersion,
		Entrypoints: Entrypoints{
			Client: &ClientEntrypoint{
				Slot: "modal", ViewType: "declarative",
				Actions: []ClientAction{{ID: "run", Label: "Run", ServerAction: "nonexistent"}},
			},
			Server: &ServerEntrypoint{Actions: []string{"ping"}},
		},
	}
	if err := ValidateManifest(badActionRef); !errors.Is(err, ErrInvalidManifest) {
		t.Fatalf("expected undeclared server_action reference rejected, got %v", err)
	}
}

func TestSettingDefaultValidationAndFieldLevelMigration(t *testing.T) {
	ctx := context.Background()
	admin := Actor{UserID: "admin-1", Role: "admin"}
	reg := NewRegistry(newMemStore(), nil)
	_ = reg.Bootstrap(ctx)

	// HC-31: invalid defaults must be rejected during ValidateManifest / Install.
	badDefault := Manifest{
		ID: "community.bad-default", Name: "BadDefault", Version: "1.0.0",
		Kind: KindClient, APIVersion: CoreAPIVersion,
		Entrypoints: Entrypoints{Client: &ClientEntrypoint{Slot: "modal", ViewType: "declarative"}},
		SettingsSchema: []SettingField{
			{Key: "enabled_flag", Type: "boolean", Label: "Flag", Default: "false"},
		},
	}
	if _, err := reg.Install(ctx, badDefault, admin); !errors.Is(err, ErrInvalidManifest) {
		t.Fatalf("expected ErrInvalidManifest for string default on boolean field, got %v", err)
	}

	secretWithDefault := Manifest{
		ID: "community.bad-secret", Name: "BadSecret", Version: "1.0.0",
		Kind: KindServer, APIVersion: CoreAPIVersion,
		Entrypoints: Entrypoints{Server: &ServerEntrypoint{Actions: []string{"ping"}}},
		SettingsSchema: []SettingField{
			{Key: "api_key", Type: "string", Label: "API Key", Secret: true, Default: "hardcoded"},
		},
	}
	if err := ValidateManifest(secretWithDefault); !errors.Is(err, ErrInvalidManifest) {
		t.Fatalf("expected secret with embedded default rejected, got %v", err)
	}

	// HC-34: field-level migration preserves compatible fields when another field becomes incompatible.
	max100 := float64(100)
	max10 := float64(10)
	modV1 := Manifest{
		ID: "community.migrate", Name: "Migrate", Version: "1.0.0",
		Kind: KindServer, APIVersion: CoreAPIVersion,
		Entrypoints: Entrypoints{Server: &ServerEntrypoint{Actions: []string{"ping"}}},
		SettingsSchema: []SettingField{
			{Key: "display_name", Type: "string", Label: "Name", Default: "default-name"},
			{Key: "limit", Type: "number", Label: "Limit", Default: float64(5), Max: &max100},
		},
	}
	if _, err := reg.Install(ctx, modV1, admin); err != nil {
		t.Fatalf("install v1: %v", err)
	}
	if _, err := reg.UpdateSettings("community.migrate", map[string]any{
		"display_name": "custom-name",
		"limit":        float64(50),
	}, admin); err != nil {
		t.Fatalf("update settings: %v", err)
	}

	modV2 := modV1
	modV2.Version = "2.0.0"
	modV2.SettingsSchema = []SettingField{
		{Key: "display_name", Type: "string", Label: "Name", Default: "default-name"},
		{Key: "limit", Type: "number", Label: "Limit", Default: float64(5), Max: &max10},
	}
	updated, err := reg.Update(ctx, "community.migrate", modV2, admin)
	if err != nil {
		t.Fatalf("update v2: %v", err)
	}
	if updated.Settings["display_name"] != "custom-name" {
		t.Fatalf("compatible setting display_name was wiped on update: %+v", updated.Settings)
	}
	if updated.Settings["limit"] != float64(5) {
		t.Fatalf("incompatible setting limit should reset to new default 5, got %+v", updated.Settings)
	}
}

func TestOptionalDependencyConsistencyOnUpdate(t *testing.T) {
	// HC-26: updating an optional dependency to an incompatible version must be rejected so runtime matches Bootstrap.
	ctx := context.Background()
	admin := Actor{UserID: "admin-1", Role: "admin"}
	ms := newMemStore()
	reg := NewRegistry(ms, nil)
	_ = reg.Bootstrap(ctx)

	depA := Manifest{
		ID: "community.opt-base", Name: "OptBase", Version: "1.0.0",
		Kind: KindServer, APIVersion: CoreAPIVersion,
		Entrypoints: Entrypoints{Server: &ServerEntrypoint{Actions: []string{"ping"}}},
	}
	if _, err := reg.Install(ctx, depA, admin); err != nil {
		t.Fatal(err)
	}
	consumerB := Manifest{
		ID: "community.opt-consumer", Name: "OptConsumer", Version: "1.0.0",
		Kind: KindServer, APIVersion: CoreAPIVersion,
		Dependencies: []Dependency{{ID: "community.opt-base", VersionRange: "^1.0.0", Optional: true}},
		Entrypoints:  Entrypoints{Server: &ServerEntrypoint{Actions: []string{"ping"}}},
	}
	if _, err := reg.Install(ctx, consumerB, admin); err != nil {
		t.Fatal(err)
	}

	depA.Version = "2.0.0"
	if _, err := reg.Update(ctx, depA.ID, depA, admin); !errors.Is(err, ErrDependentActive) {
		t.Fatalf("expected ErrDependentActive upgrading installed optional dependency beyond range, got %v", err)
	}
	// Compatible 1.5.0 upgrade succeeds and stays active across Bootstrap restart.
	depA.Version = "1.5.0"
	if _, err := reg.Update(ctx, depA.ID, depA, admin); err != nil {
		t.Fatalf("compatible optional dep upgrade failed: %v", err)
	}
	reg2 := NewRegistry(ms, nil)
	if err := reg2.Bootstrap(ctx); err != nil {
		t.Fatal(err)
	}
	if !reg2.IsEnabled("community.opt-consumer") {
		t.Fatal("consumer should remain active after restart")
	}
}

func TestPersistenceFirstRollbackOnFailure(t *testing.T) {
	// HC-27: persistence errors must NOT mutate runtime state or unsubscribe EventBus.
	ctx := context.Background()
	admin := Actor{UserID: "admin-1", Role: "admin"}
	ms := newMemStore()
	reg := NewRegistry(ms, nil)
	_ = reg.Bootstrap(ctx)

	mod := Manifest{
		ID: "community.rollback", Name: "Rollback", Version: "1.0.0",
		Kind: KindServer, APIVersion: CoreAPIVersion,
		Permissions:    []Permission{PermEventsSubscribe},
		Entrypoints:    Entrypoints{Server: &ServerEntrypoint{Actions: []string{"ping"}}},
		SettingsSchema: []SettingField{{Key: "label", Type: "string", Label: "Label", Default: "initial"}},
	}
	if _, err := reg.Install(ctx, mod, admin); err != nil {
		t.Fatal(err)
	}

	gotEvents := 0
	reg.Bus().Subscribe(mod.ID, "core.test.*", func(ev Event) { gotEvents++ })

	// Inject DB failure on UpdateSettings.
	ms.failOps["UpsertModule"] = errors.New("disk full")
	if _, err := reg.UpdateSettings(mod.ID, map[string]any{"label": "corrupted"}, admin); err == nil {
		t.Fatal("expected UpdateSettings error on DB failure")
	}
	st, _ := reg.Get(mod.ID)
	if st.Settings["label"] != "initial" {
		t.Fatalf("runtime settings mutated despite DB failure: %+v", st.Settings)
	}

	// Inject DB failure on SetEnabled(false): module must stay active AND EventBus subscription must survive!
	if _, err := reg.SetEnabled(ctx, mod.ID, false, admin); err == nil {
		t.Fatal("expected SetEnabled(false) error on DB failure")
	}
	if !reg.IsEnabled(mod.ID) {
		t.Fatal("module became disabled in memory despite DB failure")
	}
	reg.Bus().Publish(Event{Topic: "core.test.ping", SourceModule: "core"})
	if gotEvents != 1 {
		t.Fatalf("EventBus subscription was lost despite DB failure (gotEvents=%d)", gotEvents)
	}
	delete(ms.failOps, "UpsertModule")
}

type orderRecordingHandler struct {
	id    string
	order *[]string
}

func (h orderRecordingHandler) OnEnable(ctx context.Context, settings map[string]any) error {
	*h.order = append(*h.order, h.id)
	return nil
}
func (h orderRecordingHandler) OnDisable(ctx context.Context) error { return nil }
func (h orderRecordingHandler) HandleAction(ctx context.Context, action string, payload map[string]any, actor Actor) (map[string]any, error) {
	return map[string]any{"ok": true}, nil
}

func TestDependencyCycleRejectionAndTopologicalBootstrap(t *testing.T) {
	// HC-29: prevent cycles on Update; quarantine persisted cycles while activating independent DAG in topo order.
	ctx := context.Background()
	admin := Actor{UserID: "admin-1", Role: "admin"}
	ms := newMemStore()
	reg := NewRegistry(ms, nil)
	_ = reg.Bootstrap(ctx)

	modA := Manifest{
		ID: "community.node-a", Name: "A", Version: "1.0.0",
		Kind: KindServer, APIVersion: CoreAPIVersion,
		Entrypoints: Entrypoints{Server: &ServerEntrypoint{Actions: []string{"ping"}}},
	}
	modB := Manifest{
		ID: "community.node-b", Name: "B", Version: "1.0.0",
		Kind: KindServer, APIVersion: CoreAPIVersion,
		Dependencies: []Dependency{{ID: "community.node-a", VersionRange: "^1.0.0"}},
		Entrypoints:  Entrypoints{Server: &ServerEntrypoint{Actions: []string{"ping"}}},
	}
	if _, err := reg.Install(ctx, modA, admin); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Install(ctx, modB, admin); err != nil {
		t.Fatal(err)
	}

	// Attempt to update A to depend on B -> creates cycle A <-> B -> MUST fail before persistence!
	modACycle := modA
	modACycle.Version = "1.0.1"
	modACycle.Dependencies = []Dependency{{ID: "community.node-b", VersionRange: "^1.0.0"}}
	if _, err := reg.Update(ctx, modA.ID, modACycle, admin); !errors.Is(err, ErrCyclicDependency) {
		t.Fatalf("expected ErrCyclicDependency on cyclic Update, got %v", err)
	}

	// Inject a persisted corrupt cycle (X <-> Y) directly into storage alongside healthy A <- B.
	rawX, _ := json.Marshal(Manifest{
		ID: "community.cyc-x", Name: "X", Version: "1.0.0",
		Kind: KindServer, APIVersion: CoreAPIVersion,
		Dependencies: []Dependency{{ID: "community.cyc-y"}},
		Entrypoints:  Entrypoints{Server: &ServerEntrypoint{Actions: []string{"ping"}}},
	})
	rawY, _ := json.Marshal(Manifest{
		ID: "community.cyc-y", Name: "Y", Version: "1.0.0",
		Kind: KindServer, APIVersion: CoreAPIVersion,
		Dependencies: []Dependency{{ID: "community.cyc-x"}},
		Entrypoints:  Entrypoints{Server: &ServerEntrypoint{Actions: []string{"ping"}}},
	})
	_ = ms.UpsertModule(PersistedModule{ModuleID: "community.cyc-x", Kind: "server", Version: "1.0.0", Enabled: true, ManifestJSON: string(rawX), SettingsJSON: "{}"})
	_ = ms.UpsertModule(PersistedModule{ModuleID: "community.cyc-y", Kind: "server", Version: "1.0.0", Enabled: true, ManifestJSON: string(rawY), SettingsJSON: "{}"})

	var startOrder []string
	reg2 := NewRegistry(ms, nil)
	reg2.RegisterBuiltinHandler("community.node-a", orderRecordingHandler{id: "community.node-a", order: &startOrder})
	reg2.RegisterBuiltinHandler("community.node-b", orderRecordingHandler{id: "community.node-b", order: &startOrder})
	if err := reg2.Bootstrap(ctx); err != nil {
		t.Fatalf("Bootstrap failed: %v", err)
	}
	// Note: third-party entries get handlers bound after bootstrap if not builtins, so verify cycle quarantine + topo order helper directly!
	stX, _ := reg2.Get("community.cyc-x")
	stY, _ := reg2.Get("community.cyc-y")
	if stX.Status != "error" || stX.Enabled || stY.Status != "error" || stY.Enabled {
		t.Fatalf("cyclic modules must be quarantined in error state: X=%+v Y=%+v", stX, stY)
	}
	if !reg2.IsEnabled("community.node-a") || !reg2.IsEnabled("community.node-b") {
		t.Fatal("independent healthy modules A and B must remain active despite unrelated cycle")
	}
	reg2.mu.RLock()
	topo := reg2.topologicalActiveOrderLocked()
	reg2.mu.RUnlock()
	idxA, idxB := -1, -1
	for i, id := range topo {
		if id == "community.node-a" {
			idxA = i
		}
		if id == "community.node-b" {
			idxB = i
		}
	}
	if idxA < 0 || idxB < 0 || idxA > idxB {
		t.Fatalf("expected dependency node-a before dependent node-b in topological order, got %v", topo)
	}
}

func TestActionAllowlistNoEchoAndSecretsRedaction(t *testing.T) {
	// HC-30 + HC-35 + HC-50
	ctx := context.Background()
	admin := Actor{UserID: "admin-1", Role: "admin"}
	member := Actor{UserID: "member-1", Role: "member"}
	reg := NewRegistry(newMemStore(), nil)
	var lastWS map[string]any
	reg.SetBroadcaster(func(eventType string, payload map[string]any) {
		lastWS = payload
	})
	_ = reg.Bootstrap(ctx)

	// HTTP webhook URL or query-string secret must be rejected by ValidateManifest (HC-35).
	httpHook := Manifest{
		ID: "community.http-hook", Name: "HttpHook", Version: "1.0.0",
		Kind: KindServer, APIVersion: CoreAPIVersion,
		Permissions: []Permission{PermServerWebhook},
		Entrypoints: Entrypoints{Server: &ServerEntrypoint{Actions: []string{"notify"}, WebhookURL: "http://example.com/hook"}},
	}
	if err := ValidateManifest(httpHook); !errors.Is(err, ErrInvalidManifest) {
		t.Fatalf("http:// webhook must be rejected, got %v", err)
	}
	queryHook := httpHook
	queryHook.Entrypoints.Server.WebhookURL = "https://example.com/hook?token=secret123"
	if err := ValidateManifest(queryHook); !errors.Is(err, ErrInvalidManifest) {
		t.Fatalf("webhook with query token must be rejected, got %v", err)
	}

	// Valid HTTPS webhook module with secret setting + unimplemented action test.
	unimpl := Manifest{
		ID: "community.no-echo", Name: "NoEcho", Version: "1.0.0",
		Kind: KindServer, APIVersion: CoreAPIVersion,
		Entrypoints: Entrypoints{Server: &ServerEntrypoint{Actions: []string{"custom_unimplemented"}}},
	}
	if _, err := reg.Install(ctx, unimpl, admin); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.InvokeAction(ctx, unimpl.ID, "custom_unimplemented", map[string]any{"x": 1}, admin); !errors.Is(err, ErrActionNotImplemented) {
		t.Fatalf("expected ErrActionNotImplemented instead of echo ok:true, got %v", err)
	}

	hookMod := Manifest{
		ID: "community.secure-hook", Name: "SecureHook", Version: "1.0.0",
		Kind: KindServer, APIVersion: CoreAPIVersion,
		Permissions: []Permission{PermServerWebhook},
		SettingsSchema: []SettingField{
			{Key: "endpoint_label", Type: "string", Label: "Label", Default: "prod"},
			{Key: "api_token", Type: "string", Label: "API Token", Secret: true},
		},
		Entrypoints: Entrypoints{Server: &ServerEntrypoint{
			Actions:    []string{"notify"},
			WebhookURL: "https://hooks.example.com/v1/notify",
		}},
	}
	if _, err := reg.Install(ctx, hookMod, admin); err != nil {
		t.Fatalf("install hookMod: %v", err)
	}
	if _, err := reg.UpdateSettings(hookMod.ID, map[string]any{
		"endpoint_label": "alerts",
		"api_token":      "synthetic-super-secret-token-999",
	}, admin); err != nil {
		t.Fatalf("update settings with secret: %v", err)
	}

	// Public state & WS broadcast must NEVER expose api_token or WebhookURL!
	pub, _ := reg.Get(hookMod.ID)
	pubRaw, _ := json.Marshal(pub)
	wsRaw, _ := json.Marshal(lastWS)
	if strings.Contains(string(pubRaw), "synthetic-super-secret-token-999") || strings.Contains(string(pubRaw), "hooks.example.com") {
		t.Fatalf("PublicState leaked secret or webhook_url: %s", string(pubRaw))
	}
	if strings.Contains(string(wsRaw), "synthetic-super-secret-token-999") || strings.Contains(string(wsRaw), "hooks.example.com") {
		t.Fatalf("module.updated WS broadcast leaked secret or webhook_url: %s", string(wsRaw))
	}
	// Admin view preserves WebhookURL, and GetSecrets returns stored secret.
	admView, _ := reg.GetAdmin(hookMod.ID)
	if admView.Manifest.Entrypoints.Server.WebhookURL != "https://hooks.example.com/v1/notify" {
		t.Fatalf("GetAdmin missing webhook_url: %+v", admView.Manifest.Entrypoints.Server)
	}
	secrets, err := reg.GetSecrets(hookMod.ID)
	if err != nil || secrets["api_token"] != "synthetic-super-secret-token-999" {
		t.Fatalf("GetSecrets failed: %+v err=%v", secrets, err)
	}

	// Member cannot invoke webhook action (HC-23); admin can and receives server-side secrets map.
	var receivedSecrets map[string]string
	reg.SetWebhookCaller(func(ctx context.Context, rawURL string, body map[string]any, sec map[string]string) (map[string]any, error) {
		receivedSecrets = sec
		return map[string]any{"delivered": true}, nil
	})
	if _, err := reg.InvokeAction(ctx, hookMod.ID, "notify", map[string]any{"msg": "hi"}, member); !errors.Is(err, ErrPermissionDenied) {
		t.Fatalf("member invoking webhook must fail with ErrPermissionDenied, got %v", err)
	}
	if _, err := reg.InvokeAction(ctx, hookMod.ID, "notify", map[string]any{"msg": "hi"}, admin); err != nil {
		t.Fatalf("admin invoking webhook failed: %v", err)
	}
	if receivedSecrets["api_token"] != "synthetic-super-secret-token-999" {
		t.Fatalf("webhook caller did not receive module secrets")
	}
}

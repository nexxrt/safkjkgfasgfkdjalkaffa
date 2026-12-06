package modules

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

const (
	// CoreAPIVersion is the canonical module API contract version supported by HyperCord v2.0.
	CoreAPIVersion      = "2.0"
	CoreAPIMajor        = 2
	CoreProductVersion  = "2.0.0"
	MaxManifestBytes    = 128 * 1024
	MaxModuleKVValue    = 64 * 1024
	MaxModuleKVKeys     = 256
	MaxSettingsFields   = 64
	MaxDependencies     = 32
	MaxInstalledModules = 128
)

var (
	ErrInvalidManifest  = errors.New("invalid module manifest")
	ErrIncompatibleAPI  = errors.New("incompatible module API version")
	ErrMissingDep       = errors.New("missing or disabled module dependency")
	ErrDependentActive  = errors.New("another module depends on this module")
	ErrBuiltinProtected = errors.New("built-in modules cannot be deleted or overwritten as third-party")
	ErrModuleNotFound   = errors.New("module not found")
	ErrModuleExists     = errors.New("module already installed")
	ErrModuleDisabled   = errors.New("module is disabled")
	ErrPermissionDenied = errors.New("module permission denied")
	ErrInvalidSettings  = errors.New("invalid module settings")
	ErrModuleLimit      = errors.New("maximum installed modules reached")
	ErrKVQuotaExceeded  = errors.New("module storage quota exceeded")
)

// Kind defines whether a module executes client-side, server-side, or as a unified hybrid entity.
type Kind string

const (
	KindClient Kind = "client"
	KindServer Kind = "server"
	KindHybrid Kind = "hybrid"
)

// Permission restricts access to Core APIs and resources.
type Permission string

const (
	PermEventsSubscribe  Permission = "events:subscribe"
	PermEventsEmit       Permission = "events:emit"
	PermChannelsRead     Permission = "channels:read"
	PermChannelsWrite    Permission = "channels:write"
	PermMessagesRead     Permission = "messages:read"
	PermMessagesWrite    Permission = "messages:write"
	PermVoiceRead        Permission = "voice:read"
	PermFilesRead        Permission = "files:read"
	PermFilesWrite       Permission = "files:write"
	PermUIRail           Permission = "ui:rail"
	PermUICommandPalette Permission = "ui:command_palette"
	PermUIMessageAction  Permission = "ui:message_action"
	PermUISettingsTab    Permission = "ui:settings_tab"
	PermStorageModule    Permission = "storage:module"
	PermServerKV         Permission = "server:kv"
	PermServerRoutes     Permission = "server:routes"
	PermServerWS         Permission = "server:ws"
	PermServerWebhook    Permission = "server:webhook"
	PermMCPTools         Permission = "mcp:tools"
	PermTelemetryRead    Permission = "telemetry:read"
)

var validPermissions = map[Permission]bool{
	PermEventsSubscribe:  true,
	PermEventsEmit:       true,
	PermChannelsRead:     true,
	PermChannelsWrite:    true,
	PermMessagesRead:     true,
	PermMessagesWrite:    true,
	PermVoiceRead:        true,
	PermFilesRead:        true,
	PermFilesWrite:       true,
	PermUIRail:           true,
	PermUICommandPalette: true,
	PermUIMessageAction:  true,
	PermUISettingsTab:    true,
	PermStorageModule:    true,
	PermServerKV:         true,
	PermServerRoutes:     true,
	PermServerWS:         true,
	PermServerWebhook:    true,
	PermMCPTools:         true,
	PermTelemetryRead:    true,
}

type Dependency struct {
	ID           string `json:"id"`
	VersionRange string `json:"version_range,omitempty"`
	Optional     bool   `json:"optional,omitempty"`
}

type SettingField struct {
	Key         string   `json:"key"`
	Type        string   `json:"type"` // "boolean" | "string" | "number" | "select"
	Label       string   `json:"label"`
	Description string   `json:"description,omitempty"`
	Default     any      `json:"default,omitempty"`
	Min         *float64 `json:"min,omitempty"`
	Max         *float64 `json:"max,omitempty"`
	Options     []string `json:"options,omitempty"`
}

type ClientEntrypoint struct {
	Slot        string         `json:"slot,omitempty"`      // "modal" | "panel" | "widget" | "settings_tab"
	ViewType    string         `json:"view_type,omitempty"` // "builtin" | "declarative"
	BuiltinView string         `json:"builtin_view,omitempty"`
	Title       string         `json:"title,omitempty"`
	Subtitle    string         `json:"subtitle,omitempty"`
	Actions     []ClientAction `json:"actions,omitempty"`
}

type ClientAction struct {
	ID           string `json:"id"`
	Label        string `json:"label"`
	ServerAction string `json:"server_action,omitempty"`
	EventTopic   string `json:"event_topic,omitempty"`
	InputLabel   string `json:"input_label,omitempty"`
}

type ServerEntrypoint struct {
	Routes       []string `json:"routes,omitempty"`
	WSEvents     []string `json:"ws_events,omitempty"`
	Actions      []string `json:"actions,omitempty"`
	WebhookURL   string   `json:"webhook_url,omitempty"`
	KVNamespaces []string `json:"kv_namespaces,omitempty"`
}

type Entrypoints struct {
	Client *ClientEntrypoint `json:"client,omitempty"`
	Server *ServerEntrypoint `json:"server,omitempty"`
}

// Manifest is the canonical contract describing a HyperCord module (client, server, or hybrid).
type Manifest struct {
	ID             string         `json:"id"`
	Name           string         `json:"name"`
	Version        string         `json:"version"`
	Description    string         `json:"description"`
	Kind           Kind           `json:"kind"`
	Builtin        bool           `json:"builtin"`
	APIVersion     string         `json:"api_version"`
	MinCoreVersion string         `json:"min_core_version,omitempty"`
	Author         string         `json:"author,omitempty"`
	Icon           string         `json:"icon,omitempty"`
	Category       string         `json:"category,omitempty"` // "core_ext" | "collaboration" | "integration" | "monitoring" | "custom"
	Dependencies   []Dependency   `json:"dependencies,omitempty"`
	Permissions    []Permission   `json:"permissions,omitempty"`
	Entrypoints    Entrypoints    `json:"entrypoints,omitempty"`
	SettingsSchema []SettingField `json:"settings_schema,omitempty"`
}

type ModuleState struct {
	ModuleID    string         `json:"module_id"`
	Kind        Kind           `json:"kind"`
	Version     string         `json:"version"`
	Builtin     bool           `json:"builtin"`
	Enabled     bool           `json:"enabled"`
	Status      string         `json:"status"` // "active" | "disabled" | "error"
	LastError   string         `json:"last_error,omitempty"`
	Manifest    Manifest       `json:"manifest"`
	Settings    map[string]any `json:"settings"`
	InstalledBy string         `json:"installed_by,omitempty"`
	InstalledAt int64          `json:"installed_at"`
	UpdatedAt   int64          `json:"updated_at"`
}

var (
	moduleIDPattern   = regexp.MustCompile(`^[a-z][a-z0-9._-]{1,63}$`)
	settingKeyPattern = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_.-]{0,47}$`)
	actionNamePattern = regexp.MustCompile(`^[a-zA-Z0-9._-]{1,48}$`)
)

// SemVer represents a parsed MAJOR.MINOR.PATCH version.
type SemVer struct {
	Major int
	Minor int
	Patch int
}

func ParseSemVer(raw string) (SemVer, error) {
	s := strings.TrimPrefix(strings.TrimSpace(raw), "v")
	if idx := strings.IndexAny(s, "-+"); idx >= 0 {
		s = s[:idx]
	}
	parts := strings.Split(s, ".")
	if len(parts) < 2 || len(parts) > 3 {
		return SemVer{}, fmt.Errorf("invalid semver %q", raw)
	}
	maj, err := strconv.Atoi(parts[0])
	if err != nil || maj < 0 {
		return SemVer{}, fmt.Errorf("invalid semver major %q", raw)
	}
	min, err := strconv.Atoi(parts[1])
	if err != nil || min < 0 {
		return SemVer{}, fmt.Errorf("invalid semver minor %q", raw)
	}
	pat := 0
	if len(parts) == 3 {
		pat, err = strconv.Atoi(parts[2])
		if err != nil || pat < 0 {
			return SemVer{}, fmt.Errorf("invalid semver patch %q", raw)
		}
	}
	return SemVer{Major: maj, Minor: min, Patch: pat}, nil
}

func (v SemVer) Compare(other SemVer) int {
	if v.Major != other.Major {
		if v.Major < other.Major {
			return -1
		}
		return 1
	}
	if v.Minor != other.Minor {
		if v.Minor < other.Minor {
			return -1
		}
		return 1
	}
	if v.Patch != other.Patch {
		if v.Patch < other.Patch {
			return -1
		}
		return 1
	}
	return 0
}

// SatisfiesVersionRange checks simple SemVer constraints (exact, >=, <=, >, <, ^, ~, space-separated AND clauses).
func SatisfiesVersionRange(version, expr string) (bool, error) {
	v, err := ParseSemVer(version)
	if err != nil {
		return false, err
	}
	expr = strings.TrimSpace(expr)
	if expr == "" || expr == "*" {
		return true, nil
	}
	clauses := strings.Fields(expr)
	for _, c := range clauses {
		switch {
		case strings.HasPrefix(c, ">="):
			target, err := ParseSemVer(c[2:])
			if err != nil {
				return false, err
			}
			if v.Compare(target) < 0 {
				return false, nil
			}
		case strings.HasPrefix(c, "<="):
			target, err := ParseSemVer(c[2:])
			if err != nil {
				return false, err
			}
			if v.Compare(target) > 0 {
				return false, nil
			}
		case strings.HasPrefix(c, ">"):
			target, err := ParseSemVer(c[1:])
			if err != nil {
				return false, err
			}
			if v.Compare(target) <= 0 {
				return false, nil
			}
		case strings.HasPrefix(c, "<"):
			target, err := ParseSemVer(c[1:])
			if err != nil {
				return false, err
			}
			if v.Compare(target) >= 0 {
				return false, nil
			}
		case strings.HasPrefix(c, "^"):
			target, err := ParseSemVer(c[1:])
			if err != nil {
				return false, err
			}
			if v.Compare(target) < 0 || v.Major != target.Major {
				return false, nil
			}
		case strings.HasPrefix(c, "~"):
			target, err := ParseSemVer(c[1:])
			if err != nil {
				return false, err
			}
			if v.Compare(target) < 0 || v.Major != target.Major || v.Minor != target.Minor {
				return false, nil
			}
		default:
			target, err := ParseSemVer(strings.TrimPrefix(c, "="))
			if err != nil {
				return false, err
			}
			if v.Compare(target) != 0 {
				return false, nil
			}
		}
	}
	return true, nil
}

// CheckAPICompatible enforces major-version API compatibility (`2.x`).
func CheckAPICompatible(apiVersion string) error {
	sv, err := ParseSemVer(apiVersion)
	if err != nil {
		return fmt.Errorf("%w: invalid api_version %q", ErrIncompatibleAPI, apiVersion)
	}
	if sv.Major != CoreAPIMajor {
		return fmt.Errorf("%w: module requires API %s, core provides %s", ErrIncompatibleAPI, apiVersion, CoreAPIVersion)
	}
	return nil
}

// HasPermission reports whether the manifest declares a given permission.
func (m Manifest) HasPermission(perm Permission) bool {
	for _, p := range m.Permissions {
		if p == perm {
			return true
		}
	}
	return false
}

// ValidateManifest strictly validates schema, kind entrypoints, API compatibility, permissions, dependencies, and settings schema.
func ValidateManifest(m Manifest) error {
	if !moduleIDPattern.MatchString(m.ID) {
		return fmt.Errorf("%w: invalid module id %q", ErrInvalidManifest, m.ID)
	}
	name := strings.TrimSpace(m.Name)
	if name == "" || len([]rune(name)) > 64 {
		return fmt.Errorf("%w: name must be 1..64 characters", ErrInvalidManifest)
	}
	if len([]rune(strings.TrimSpace(m.Description))) > 280 {
		return fmt.Errorf("%w: description too long", ErrInvalidManifest)
	}
	if _, err := ParseSemVer(m.Version); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidManifest, err)
	}
	if err := CheckAPICompatible(m.APIVersion); err != nil {
		return err
	}
	if strings.TrimSpace(m.MinCoreVersion) != "" {
		ok, err := SatisfiesVersionRange(CoreProductVersion, ">="+strings.TrimSpace(m.MinCoreVersion))
		if err != nil {
			return fmt.Errorf("%w: invalid min_core_version: %v", ErrInvalidManifest, err)
		}
		if !ok {
			return fmt.Errorf("%w: requires HyperCord >= %s (current %s)", ErrIncompatibleAPI, m.MinCoreVersion, CoreProductVersion)
		}
	}

	switch m.Kind {
	case KindClient:
		if m.Entrypoints.Server != nil {
			return fmt.Errorf("%w: client module cannot declare server entrypoints", ErrInvalidManifest)
		}
	case KindServer:
		if m.Entrypoints.Client != nil {
			return fmt.Errorf("%w: server module cannot declare client entrypoints", ErrInvalidManifest)
		}
	case KindHybrid:
		if m.Entrypoints.Client == nil || m.Entrypoints.Server == nil {
			return fmt.Errorf("%w: hybrid module must declare both client and server entrypoints", ErrInvalidManifest)
		}
	default:
		return fmt.Errorf("%w: unsupported module kind %q (want client, server, or hybrid)", ErrInvalidManifest, m.Kind)
	}

	seenPerm := make(map[Permission]bool, len(m.Permissions))
	for _, p := range m.Permissions {
		if !validPermissions[p] {
			return fmt.Errorf("%w: unknown permission %q", ErrInvalidManifest, p)
		}
		seenPerm[p] = true
	}

	if m.Entrypoints.Server != nil {
		for _, act := range m.Entrypoints.Server.Actions {
			if !actionNamePattern.MatchString(act) {
				return fmt.Errorf("%w: invalid server action name %q", ErrInvalidManifest, act)
			}
		}
		if m.Entrypoints.Server.WebhookURL != "" && !seenPerm[PermServerWebhook] {
			return fmt.Errorf("%w: webhook_url requires permission %q", ErrInvalidManifest, PermServerWebhook)
		}
	}

	if len(m.Dependencies) > MaxDependencies {
		return fmt.Errorf("%w: too many dependencies", ErrInvalidManifest)
	}
	seenDep := make(map[string]bool, len(m.Dependencies))
	for _, dep := range m.Dependencies {
		if !moduleIDPattern.MatchString(dep.ID) || dep.ID == m.ID || seenDep[dep.ID] {
			return fmt.Errorf("%w: invalid dependency %q", ErrInvalidManifest, dep.ID)
		}
		seenDep[dep.ID] = true
		if dep.VersionRange != "" {
			if _, err := SatisfiesVersionRange("1.0.0", dep.VersionRange); err != nil {
				return fmt.Errorf("%w: invalid dependency version range %q: %v", ErrInvalidManifest, dep.VersionRange, err)
			}
		}
	}

	if len(m.SettingsSchema) > MaxSettingsFields {
		return fmt.Errorf("%w: too many settings fields", ErrInvalidManifest)
	}
	seenField := make(map[string]bool, len(m.SettingsSchema))
	for _, f := range m.SettingsSchema {
		if !settingKeyPattern.MatchString(f.Key) || seenField[f.Key] {
			return fmt.Errorf("%w: invalid or duplicate setting key %q", ErrInvalidManifest, f.Key)
		}
		seenField[f.Key] = true
		switch f.Type {
		case "boolean", "string", "number", "select":
		default:
			return fmt.Errorf("%w: invalid setting type %q for %q", ErrInvalidManifest, f.Type, f.Key)
		}
		if f.Type == "select" && len(f.Options) == 0 {
			return fmt.Errorf("%w: select setting %q requires options", ErrInvalidManifest, f.Key)
		}
	}
	return nil
}

// ValidateAndNormalizeSettings validates incoming settings values against a manifest's SettingsSchema.
func ValidateAndNormalizeSettings(schema []SettingField, incoming map[string]any) (map[string]any, error) {
	out := make(map[string]any, len(schema))
	byKey := make(map[string]SettingField, len(schema))
	for _, f := range schema {
		byKey[f.Key] = f
		if f.Default != nil {
			out[f.Key] = f.Default
		}
	}
	for k, v := range incoming {
		field, ok := byKey[k]
		if !ok {
			return nil, fmt.Errorf("%w: unknown setting %q", ErrInvalidSettings, k)
		}
		switch field.Type {
		case "boolean":
			b, ok := v.(bool)
			if !ok {
				return nil, fmt.Errorf("%w: setting %q must be boolean", ErrInvalidSettings, k)
			}
			out[k] = b
		case "string":
			s, ok := v.(string)
			if !ok || len([]rune(s)) > 512 {
				return nil, fmt.Errorf("%w: setting %q must be string <= 512 chars", ErrInvalidSettings, k)
			}
			out[k] = s
		case "number":
			n, ok := toFloat64(v)
			if !ok {
				return nil, fmt.Errorf("%w: setting %q must be number", ErrInvalidSettings, k)
			}
			if field.Min != nil && n < *field.Min {
				return nil, fmt.Errorf("%w: setting %q below min %v", ErrInvalidSettings, k, *field.Min)
			}
			if field.Max != nil && n > *field.Max {
				return nil, fmt.Errorf("%w: setting %q above max %v", ErrInvalidSettings, k, *field.Max)
			}
			out[k] = n
		case "select":
			s, ok := v.(string)
			if !ok {
				return nil, fmt.Errorf("%w: setting %q must be string", ErrInvalidSettings, k)
			}
			allowed := false
			for _, opt := range field.Options {
				if opt == s {
					allowed = true
					break
				}
			}
			if !allowed {
				return nil, fmt.Errorf("%w: setting %q has disallowed value %q", ErrInvalidSettings, k, s)
			}
			out[k] = s
		}
	}
	return out, nil
}

func toFloat64(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case float32:
		return float64(x), true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	default:
		return 0, false
	}
}

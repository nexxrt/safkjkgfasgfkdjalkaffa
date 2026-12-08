package modules

import (
	"errors"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

const (
	// CoreAPIVersion is the canonical module API contract version supported by HyperCord v2.0.
	CoreAPIVersion      = "2.0"
	CoreAPIMajor        = 2
	MaxManifestBytes    = 128 * 1024
	MaxModuleKVValue    = 64 * 1024
	MaxModuleKVKeys     = 256
	MaxModuleKVBytes    = 1024 * 1024
	MaxSettingsFields   = 64
	MaxDependencies     = 32
	MaxInstalledModules = 128
)

var (
	ErrInvalidManifest      = errors.New("invalid module manifest")
	ErrIncompatibleAPI      = errors.New("incompatible module API version")
	ErrMissingDep           = errors.New("missing or disabled module dependency")
	ErrDependentActive      = errors.New("another module depends on this module")
	ErrCyclicDependency     = errors.New("cyclic module dependency")
	ErrBuiltinProtected     = errors.New("built-in modules cannot be deleted or overwritten as third-party")
	ErrModuleNotFound       = errors.New("module not found")
	ErrModuleExists         = errors.New("module already installed")
	ErrModuleDisabled       = errors.New("module is disabled")
	ErrPermissionDenied     = errors.New("module permission denied")
	ErrInvalidSettings      = errors.New("invalid module settings")
	ErrModuleLimit          = errors.New("maximum installed modules reached")
	ErrKVQuotaExceeded      = errors.New("module storage quota exceeded")
	ErrActionNotImplemented = errors.New("module action not implemented")
	ErrRateLimited          = errors.New("module event rate limit exceeded")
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
	Secret      bool     `json:"secret,omitempty"`
}

type ClientEntrypoint struct {
	Slot                string         `json:"slot,omitempty"`      // "rail" | "modal" | "panel" | "widget" | "settings_tab" | "background"
	ViewType            string         `json:"view_type,omitempty"` // "builtin" | "declarative"
	BuiltinView         string         `json:"builtin_view,omitempty"`
	Title               string         `json:"title,omitempty"`
	Subtitle            string         `json:"subtitle,omitempty"`
	DeclarativeMarkdown string         `json:"declarative_markdown,omitempty"`
	Actions             []ClientAction `json:"actions,omitempty"`
}

type ClientAction struct {
	ID           string `json:"id"`
	Label        string `json:"label"`
	ServerAction string `json:"server_action,omitempty"`
	EventTopic   string `json:"event_topic,omitempty"`
	InputLabel   string `json:"input_label,omitempty"`
}

type ServerEntrypoint struct {
	Routes          []string `json:"routes,omitempty"`
	WSEvents        []string `json:"ws_events,omitempty"`
	Actions         []string `json:"actions,omitempty"`
	WebhookURL      string   `json:"webhook_url,omitempty"`
	KVNamespaces    []string `json:"kv_namespaces,omitempty"`
	AllowMemberEmit bool     `json:"allow_member_emit,omitempty"`
}

// PermissionAllowedForKind enforces the client/server capability matrix.
// Client-only modules cannot request server/MCP/emit capabilities; server-only
// modules cannot request client UI or browser-local storage capabilities.
func PermissionAllowedForKind(kind Kind, perm Permission) bool {
	if !validPermissions[perm] {
		return false
	}
	switch perm {
	case PermUIRail, PermUICommandPalette, PermUIMessageAction, PermUISettingsTab, PermStorageModule:
		return kind == KindClient || kind == KindHybrid
	case PermServerKV, PermServerRoutes, PermServerWS, PermServerWebhook, PermMCPTools, PermEventsEmit:
		return kind == KindServer || kind == KindHybrid
	default:
		return kind == KindClient || kind == KindServer || kind == KindHybrid
	}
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
	SecretKeys  []string       `json:"secret_keys,omitempty"`
	InstalledBy string         `json:"installed_by,omitempty"`
	InstalledAt int64          `json:"installed_at"`
	UpdatedAt   int64          `json:"updated_at"`
}

var (
	moduleIDPattern   = regexp.MustCompile(`^[a-z][a-z0-9._-]{1,63}$`)
	settingKeyPattern = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_.-]{0,47}$`)
	actionNamePattern = regexp.MustCompile(`^[a-zA-Z0-9._-]{1,48}$`)
	prereleasePattern = regexp.MustCompile(`^[0-9A-Za-z-]+$`)
	apiVersionPattern = regexp.MustCompile(`^v?(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(\.(0|[1-9][0-9]*))?$`)
)

// SemVer represents a parsed MAJOR.MINOR.PATCH[-PRERELEASE] version per SemVer 2.0.0.
type SemVer struct {
	Major      int
	Minor      int
	Patch      int
	Prerelease []string
}

func ParseSemVer(raw string) (SemVer, error) {
	s := strings.TrimPrefix(strings.TrimSpace(raw), "v")
	if s == "" {
		return SemVer{}, fmt.Errorf("invalid semver %q", raw)
	}
	// Strip ignored build metadata (+build) after verifying it is non-empty if present.
	if plusIdx := strings.IndexByte(s, '+'); plusIdx >= 0 {
		buildMeta := s[plusIdx+1:]
		if buildMeta == "" {
			return SemVer{}, fmt.Errorf("invalid semver build metadata %q", raw)
		}
		for _, part := range strings.Split(buildMeta, ".") {
			if part == "" || !prereleasePattern.MatchString(part) {
				return SemVer{}, fmt.Errorf("invalid semver build metadata %q", raw)
			}
		}
		s = s[:plusIdx]
	}
	var prerelease []string
	if dashIdx := strings.IndexByte(s, '-'); dashIdx >= 0 {
		preStr := s[dashIdx+1:]
		if preStr == "" {
			return SemVer{}, fmt.Errorf("invalid semver prerelease %q", raw)
		}
		parts := strings.Split(preStr, ".")
		for _, part := range parts {
			if part == "" || !prereleasePattern.MatchString(part) {
				return SemVer{}, fmt.Errorf("invalid semver prerelease identifier %q", raw)
			}
		}
		prerelease = parts
		s = s[:dashIdx]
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
	} else if len(prerelease) > 0 {
		return SemVer{}, fmt.Errorf("invalid semver %q: prerelease requires MAJOR.MINOR.PATCH", raw)
	}
	return SemVer{Major: maj, Minor: min, Patch: pat, Prerelease: prerelease}, nil
}

func comparePrereleaseIdent(a, b string) int {
	aNum, aErr := strconv.Atoi(a)
	bNum, bErr := strconv.Atoi(b)
	aIsNum := aErr == nil && aNum >= 0 && strconv.Itoa(aNum) == a
	bIsNum := bErr == nil && bNum >= 0 && strconv.Itoa(bNum) == b
	switch {
	case aIsNum && bIsNum:
		if aNum < bNum {
			return -1
		}
		if aNum > bNum {
			return 1
		}
		return 0
	case aIsNum && !bIsNum:
		return -1 // SemVer 2.0.0 §11.4.3: numeric identifiers always have lower precedence than non-numeric.
	case !aIsNum && bIsNum:
		return 1
	default:
		return strings.Compare(a, b)
	}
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
	// SemVer 2.0.0 §11.3: a normal version has higher precedence than a pre-release version.
	if len(v.Prerelease) == 0 && len(other.Prerelease) == 0 {
		return 0
	}
	if len(v.Prerelease) == 0 {
		return 1
	}
	if len(other.Prerelease) == 0 {
		return -1
	}
	n := len(v.Prerelease)
	if len(other.Prerelease) < n {
		n = len(other.Prerelease)
	}
	for i := 0; i < n; i++ {
		if cmp := comparePrereleaseIdent(v.Prerelease[i], other.Prerelease[i]); cmp != 0 {
			return cmp
		}
	}
	if len(v.Prerelease) < len(other.Prerelease) {
		return -1
	}
	if len(v.Prerelease) > len(other.Prerelease) {
		return 1
	}
	return 0
}

// SatisfiesVersionRange checks SemVer 2.0.0 constraints (exact, >=, <=, >, <, ^, ~, space-separated AND clauses).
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
			if v.Compare(target) < 0 {
				return false, nil
			}
			if len(v.Prerelease) > 0 && len(target.Prerelease) == 0 {
				return false, nil
			}
			switch {
			case target.Major > 0:
				if v.Major != target.Major {
					return false, nil
				}
			case target.Minor > 0:
				if v.Major != 0 || v.Minor != target.Minor {
					return false, nil
				}
			default:
				if v.Major != 0 || v.Minor != 0 || v.Patch != target.Patch {
					return false, nil
				}
			}
		case strings.HasPrefix(c, "~"):
			target, err := ParseSemVer(c[1:])
			if err != nil {
				return false, err
			}
			if v.Compare(target) < 0 {
				return false, nil
			}
			if len(v.Prerelease) > 0 && len(target.Prerelease) == 0 {
				return false, nil
			}
			if v.Major != target.Major || v.Minor != target.Minor {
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
	// API compatibility uses the canonical major-only contract, not package
	// SemVer ordering. Minor and patch are syntax-checked, not machine integers.
	match := apiVersionPattern.FindStringSubmatch(apiVersion)
	if match == nil {
		return fmt.Errorf("%w: invalid api_version %q", ErrIncompatibleAPI, apiVersion)
	}
	if match[1] != strconv.Itoa(CoreAPIMajor) {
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
		minimum, err := ParseSemVer(m.MinCoreVersion)
		if err != nil {
			return fmt.Errorf("%w: invalid min_core_version: %v", ErrInvalidManifest, err)
		}
		current, err := ParseSemVer(CoreProductVersion)
		if err != nil {
			return fmt.Errorf("%w: invalid compiled product version", ErrIncompatibleAPI)
		}
		if current.Compare(minimum) < 0 {
			return fmt.Errorf("%w: requires HyperCord >= %s (current %s)", ErrIncompatibleAPI, m.MinCoreVersion, CoreProductVersion)
		}
	}

	switch m.Kind {
	case KindClient:
		if m.Entrypoints.Client == nil {
			return fmt.Errorf("%w: client module must declare a client entrypoint", ErrInvalidManifest)
		}
		if m.Entrypoints.Server != nil {
			return fmt.Errorf("%w: client module cannot declare server entrypoints", ErrInvalidManifest)
		}
	case KindServer:
		if m.Entrypoints.Server == nil {
			return fmt.Errorf("%w: server module must declare a server entrypoint", ErrInvalidManifest)
		}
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
		if !PermissionAllowedForKind(m.Kind, p) {
			return fmt.Errorf("%w: permission %q is not allowed for %s modules", ErrInvalidManifest, p, m.Kind)
		}
		seenPerm[p] = true
	}

	declaredServerActions := make(map[string]bool)
	if m.Entrypoints.Server != nil {
		for _, act := range m.Entrypoints.Server.Actions {
			if !actionNamePattern.MatchString(act) {
				return fmt.Errorf("%w: invalid server action name %q", ErrInvalidManifest, act)
			}
			declaredServerActions[act] = true
		}
		if len(m.Entrypoints.Server.KVNamespaces) > 32 {
			return fmt.Errorf("%w: too many kv_namespaces", ErrInvalidManifest)
		}
		for _, ns := range m.Entrypoints.Server.KVNamespaces {
			if !validKVToken(ns) {
				return fmt.Errorf("%w: invalid kv namespace %q", ErrInvalidManifest, ns)
			}
		}
		if m.Entrypoints.Server.WebhookURL != "" {
			if !seenPerm[PermServerWebhook] {
				return fmt.Errorf("%w: webhook_url requires permission %q", ErrInvalidManifest, PermServerWebhook)
			}
			if err := ValidateWebhookURLSyntax(m.Entrypoints.Server.WebhookURL); err != nil {
				return fmt.Errorf("%w: %v", ErrInvalidManifest, err)
			}
		}
	}

	if m.Entrypoints.Client != nil {
		ce := m.Entrypoints.Client
		switch ce.Slot {
		case "", "rail", "modal", "panel", "widget", "settings_tab", "background":
		default:
			return fmt.Errorf("%w: unsupported client slot %q", ErrInvalidManifest, ce.Slot)
		}
		switch ce.ViewType {
		case "", "builtin", "declarative":
		default:
			return fmt.Errorf("%w: unsupported client view_type %q", ErrInvalidManifest, ce.ViewType)
		}
		if ce.ViewType == "builtin" && !m.Builtin && !(m.ID == PluginSoundpadID && ce.BuiltinView == "soundpad") {
			return fmt.Errorf("%w: third-party modules cannot use builtin view_type", ErrInvalidManifest)
		}
		if len([]rune(ce.DeclarativeMarkdown)) > 8192 {
			return fmt.Errorf("%w: declarative_markdown too long", ErrInvalidManifest)
		}
		seenClientAction := make(map[string]bool, len(ce.Actions))
		for _, ca := range ce.Actions {
			if !actionNamePattern.MatchString(ca.ID) || seenClientAction[ca.ID] {
				return fmt.Errorf("%w: invalid or duplicate client action id %q", ErrInvalidManifest, ca.ID)
			}
			seenClientAction[ca.ID] = true
			if strings.TrimSpace(ca.Label) == "" || len([]rune(ca.Label)) > 64 {
				return fmt.Errorf("%w: client action %q label must be 1..64 characters", ErrInvalidManifest, ca.ID)
			}
			if ca.ServerAction != "" {
				if m.Entrypoints.Server == nil || !declaredServerActions[ca.ServerAction] {
					return fmt.Errorf("%w: client action %q references undeclared server_action %q", ErrInvalidManifest, ca.ID, ca.ServerAction)
				}
			}
			if ca.EventTopic != "" {
				prefix := "mod." + m.ID + "."
				if !strings.HasPrefix(ca.EventTopic, prefix) {
					return fmt.Errorf("%w: client action %q event_topic must start with %q", ErrInvalidManifest, ca.ID, prefix)
				}
			}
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
		if f.Secret {
			if f.Type != "string" {
				return fmt.Errorf("%w: secret setting %q must have type string", ErrInvalidManifest, f.Key)
			}
			if f.Default != nil && f.Default != "" {
				return fmt.Errorf("%w: secret setting %q must not embed a default value in the manifest", ErrInvalidManifest, f.Key)
			}
		}
		if f.Type == "number" && f.Min != nil && f.Max != nil && *f.Min > *f.Max {
			return fmt.Errorf("%w: setting %q min (%v) exceeds max (%v)", ErrInvalidManifest, f.Key, *f.Min, *f.Max)
		}
		if f.Type == "select" && len(f.Options) == 0 {
			return fmt.Errorf("%w: select setting %q requires options", ErrInvalidManifest, f.Key)
		}
		if f.Default != nil {
			if _, err := validateSettingValue(f, f.Default); err != nil {
				return fmt.Errorf("%w: invalid default for setting %q: %v", ErrInvalidManifest, f.Key, err)
			}
		}
	}
	return nil
}

// ValidateWebhookURLSyntax enforces HTTPS-only webhook URLs without embedded credentials, query parameters, or fragments.
func ValidateWebhookURLSyntax(rawURL string) error {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" || len(trimmed) > 2048 {
		return errors.New("webhook_url must be 1..2048 characters")
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Opaque != "" {
		return errors.New("invalid webhook_url")
	}
	if !strings.EqualFold(parsed.Scheme, "https") {
		return errors.New("webhook_url must use https scheme")
	}
	if parsed.Hostname() == "" {
		return errors.New("webhook_url requires a hostname")
	}
	if parsed.User != nil {
		return errors.New("webhook_url must not contain userinfo credentials")
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		return errors.New("webhook_url must not contain query parameters or fragments; store credentials in module secrets")
	}
	if port := parsed.Port(); port != "" && port != "443" {
		return errors.New("webhook_url must use standard HTTPS port 443")
	}
	return nil
}

func validateSettingValue(field SettingField, v any) (any, error) {
	switch field.Type {
	case "boolean":
		b, ok := v.(bool)
		if !ok {
			return nil, fmt.Errorf("%w: setting %q must be boolean", ErrInvalidSettings, field.Key)
		}
		return b, nil
	case "string":
		s, ok := v.(string)
		if !ok || len([]rune(s)) > 512 {
			return nil, fmt.Errorf("%w: setting %q must be string <= 512 chars", ErrInvalidSettings, field.Key)
		}
		return s, nil
	case "number":
		n, ok := toFloat64(v)
		if !ok || math.IsNaN(n) || math.IsInf(n, 0) {
			return nil, fmt.Errorf("%w: setting %q must be a finite number", ErrInvalidSettings, field.Key)
		}
		if field.Min != nil && n < *field.Min {
			return nil, fmt.Errorf("%w: setting %q below min %v", ErrInvalidSettings, field.Key, *field.Min)
		}
		if field.Max != nil && n > *field.Max {
			return nil, fmt.Errorf("%w: setting %q above max %v", ErrInvalidSettings, field.Key, *field.Max)
		}
		return n, nil
	case "select":
		s, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("%w: setting %q must be string", ErrInvalidSettings, field.Key)
		}
		for _, opt := range field.Options {
			if opt == s {
				return s, nil
			}
		}
		return nil, fmt.Errorf("%w: setting %q has disallowed value %q", ErrInvalidSettings, field.Key, s)
	default:
		return nil, fmt.Errorf("%w: unsupported setting type %q", ErrInvalidSettings, field.Type)
	}
}

// ValidateAndNormalizeSettings validates incoming non-secret settings values against a manifest's SettingsSchema.
func ValidateAndNormalizeSettings(schema []SettingField, incoming map[string]any) (map[string]any, error) {
	out := make(map[string]any, len(schema))
	byKey := make(map[string]SettingField, len(schema))
	for _, f := range schema {
		byKey[f.Key] = f
		if f.Secret {
			continue
		}
		if f.Default != nil {
			normDef, err := validateSettingValue(f, f.Default)
			if err != nil {
				return nil, err
			}
			out[f.Key] = normDef
		}
	}
	for k, v := range incoming {
		field, ok := byKey[k]
		if !ok {
			return nil, fmt.Errorf("%w: unknown setting %q", ErrInvalidSettings, k)
		}
		if field.Secret {
			continue
		}
		norm, err := validateSettingValue(field, v)
		if err != nil {
			return nil, err
		}
		out[k] = norm
	}
	return out, nil
}

// MigrateSettings performs field-level migration across schema updates: every compatible
// non-secret setting is preserved, while only individually incompatible fields revert to
// their new schema default.
func MigrateSettings(schema []SettingField, existing map[string]any) map[string]any {
	out := make(map[string]any, len(schema))
	for _, f := range schema {
		if f.Secret {
			continue
		}
		if existing != nil {
			if raw, ok := existing[f.Key]; ok {
				if norm, err := validateSettingValue(f, raw); err == nil {
					out[f.Key] = norm
					continue
				}
			}
		}
		if f.Default != nil {
			if normDef, err := validateSettingValue(f, f.Default); err == nil {
				out[f.Key] = normDef
			}
		}
	}
	return out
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

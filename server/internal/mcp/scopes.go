package mcp

import (
	"fmt"
	"slices"
	"strings"

	"hypercord/server/internal/store"
)

const (
	ScopeKanbanRead      = "kanban:read"
	ScopeKanbanWrite     = "kanban:write"
	ScopeChannelsRead    = "channels:read"
	ScopeChannelsWrite   = "channels:write"
	ScopeChatRead        = "chat:read"
	ScopeChatWrite       = "chat:write"
	ScopeUsersRead       = "users:read"
	ScopeUsersWrite      = "users:write"
	ScopeBotsRead        = "bots:read"
	ScopeBotsWrite       = "bots:write"
	ScopeFXTrigger       = "fx:trigger"
	ScopeWhiteboardRead  = "whiteboard:read"
	ScopeWhiteboardWrite = "whiteboard:write"
	ScopeFilesRead       = "files:read"
	ScopeFilesWrite      = "files:write"
	ScopeSoundpadRead    = "soundpad:read"
	ScopeSoundpadWrite   = "soundpad:write"
	ScopePlatformRead    = "platform:read"
	ScopeKeysAdmin       = "keys:admin"
)

var allScopes = []string{
	ScopeKanbanRead,
	ScopeKanbanWrite,
	ScopeChannelsRead,
	ScopeChannelsWrite,
	ScopeChatRead,
	ScopeChatWrite,
	ScopeUsersRead,
	ScopeUsersWrite,
	ScopeBotsRead,
	ScopeBotsWrite,
	ScopeFXTrigger,
	ScopeWhiteboardRead,
	ScopeWhiteboardWrite,
	ScopeFilesRead,
	ScopeFilesWrite,
	ScopeSoundpadRead,
	ScopeSoundpadWrite,
	ScopePlatformRead,
	ScopeKeysAdmin,
}

var scopeSet = func() map[string]struct{} {
	m := make(map[string]struct{}, len(allScopes))
	for _, s := range allScopes {
		m[s] = struct{}{}
	}
	return m
}()

var scopePresets = map[string][]string{
	"readonly": {
		ScopeKanbanRead, ScopeChannelsRead, ScopeChatRead, ScopeUsersRead,
		ScopeBotsRead, ScopeWhiteboardRead, ScopeFilesRead, ScopeSoundpadRead, ScopePlatformRead,
	},
	"kanban": {
		ScopeKanbanRead, ScopeKanbanWrite, ScopeUsersRead, ScopePlatformRead,
	},
	"bot": {
		ScopeKanbanRead, ScopeKanbanWrite, ScopeChannelsRead, ScopeChatRead, ScopeChatWrite,
		ScopeUsersRead, ScopeBotsRead, ScopeFXTrigger, ScopeWhiteboardRead, ScopePlatformRead,
	},
	"operator": {
		ScopeKanbanRead, ScopeKanbanWrite, ScopeChannelsRead, ScopeChannelsWrite,
		ScopeChatRead, ScopeChatWrite, ScopeUsersRead, ScopeBotsRead, ScopeBotsWrite,
		ScopeFXTrigger, ScopeWhiteboardRead, ScopeWhiteboardWrite, ScopeFilesRead,
		ScopeFilesWrite, ScopeSoundpadRead, ScopeSoundpadWrite, ScopePlatformRead,
	},
	"admin": slices.Clone(allScopes),
}

// AllScopes returns a copy of all supported MCP scopes.
func AllScopes() []string {
	return slices.Clone(allScopes)
}

// PresetScopes returns a copy of the scopes for a named preset, or false if unknown.
func PresetScopes(preset string) ([]string, bool) {
	p, ok := scopePresets[strings.ToLower(strings.TrimSpace(preset))]
	if !ok {
		return nil, false
	}
	return slices.Clone(p), true
}

// ResolveScopes validates explicit scopes and/or preset names fail-closed.
func ResolveScopes(scopes []string, preset string) ([]string, error) {
	seen := make(map[string]struct{})
	out := make([]string, 0, len(scopes))

	if strings.TrimSpace(preset) != "" {
		pScopes, ok := PresetScopes(preset)
		if !ok {
			return nil, fmt.Errorf("unknown preset %q", preset)
		}
		for _, s := range pScopes {
			if _, dup := seen[s]; !dup {
				seen[s] = struct{}{}
				out = append(out, s)
			}
		}
	}
	for _, raw := range scopes {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		if _, ok := scopeSet[s]; !ok {
			return nil, fmt.Errorf("unknown scope %q", s)
		}
		if _, dup := seen[s]; !dup {
			seen[s] = struct{}{}
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("at least one scope or preset is required")
	}
	return out, nil
}

// ValidateMemberAssignableScopes ensures non-admin keys cannot obtain privileged scopes.
func ValidateMemberAssignableScopes(role string, scopes []string) error {
	if role == "admin" {
		return nil
	}
	for _, s := range scopes {
		switch s {
		case ScopeUsersWrite, ScopeBotsWrite, ScopeChannelsWrite, ScopeKeysAdmin:
			return fmt.Errorf("scope %q requires admin role", s)
		}
	}
	return nil
}

// Actor describes the authenticated caller behind an MCP key.
type Actor struct {
	keyHash         string // Internal credential binding; never exposed in tool responses.
	KeyID           string
	KeyPrefix       string
	UserID          string
	DeviceID        string
	Username        string
	Role            string
	BotID           string
	Scopes          map[string]struct{}
	AllowedChannels map[string]struct{} // nil: unrestricted; non-nil empty: deny all.
	IsBootstrap     bool
}

func newScopeMap(scopes []string) map[string]struct{} {
	m := make(map[string]struct{}, len(scopes))
	for _, s := range scopes {
		m[s] = struct{}{}
	}
	return m
}

func newChannelMap(channels []string) map[string]struct{} {
	if len(channels) == 0 {
		return nil
	}
	m := make(map[string]struct{}, len(channels))
	for _, c := range channels {
		c = strings.TrimSpace(c)
		if c != "" {
			m[c] = struct{}{}
		}
	}
	return m
}

// intersectChannelGrants operates on effective, normalized grants. An empty
// non-nil result is a denial, not an unrestricted persisted allowlist.
func intersectChannelGrants(a, b map[string]struct{}) map[string]struct{} {
	if a == nil {
		return b
	}
	if b == nil {
		return a
	}
	out := make(map[string]struct{})
	for ch := range a {
		if _, ok := b[ch]; ok {
			out[ch] = struct{}{}
		}
	}
	return out
}

// ChannelGrant returns a transport copy of the effective channel grant.
// Nil means unrestricted, while a non-nil empty slice denies all channels.
func (a *Actor) ChannelGrant() []string {
	if a.AllowedChannels == nil {
		return nil
	}
	out := make([]string, 0, len(a.AllowedChannels))
	for ch := range a.AllowedChannels {
		out = append(out, ch)
	}
	return out
}

// IsAdmin returns true if the actor operates with admin privileges.
func (a *Actor) IsAdmin() bool {
	return a != nil && a.Role == "admin"
}

// HasScope returns true if the actor holds the given scope.
func (a *Actor) HasScope(scope string) bool {
	if a == nil {
		return false
	}
	if scope == "" {
		return true
	}
	_, ok := a.Scopes[scope]
	return ok
}

// CanAccessChannel checks both the key/bot channel restriction and the underlying channel ACL.
func (a *Actor) CanAccessChannel(st *store.Store, channelID string) (bool, error) {
	if a == nil || st == nil || channelID == "" {
		return false, nil
	}
	if a.AllowedChannels != nil {
		if _, ok := a.AllowedChannels[channelID]; !ok {
			return false, nil
		}
	}
	return st.CanUserAccessChannel(channelID, a.UserID, a.Role)
}

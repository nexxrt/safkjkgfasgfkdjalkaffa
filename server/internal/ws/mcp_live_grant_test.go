package ws

import (
	"errors"
	"testing"
)

func TestRetainsMCPGrant(t *testing.T) {
	for _, tc := range []struct {
		name                                           string
		oldScopes, oldChannels, newScopes, newChannels []string
		err                                            error
		want                                           bool
	}{
		{"unchanged", []string{"chat:read"}, nil, []string{"chat:read"}, nil, nil, true},
		{"expanded scopes", []string{"chat:read"}, nil, []string{"chat:read", "chat:write"}, nil, nil, true},
		{"narrowed scopes", []string{"chat:read", "chat:write"}, nil, []string{"chat:read"}, nil, nil, false},
		{"unrestricted narrowed", []string{"chat:read"}, nil, []string{"chat:read"}, []string{"general"}, nil, false},
		{"unrestricted to none", []string{"chat:read"}, nil, []string{"chat:read"}, []string{}, nil, false},
		{"none retained", []string{"chat:read"}, []string{}, []string{"chat:read"}, []string{}, nil, true},
		{"none expanded", []string{"chat:read"}, []string{}, []string{"chat:read"}, nil, nil, true},
		{"restricted expanded", []string{"chat:read"}, []string{"general"}, []string{"chat:read"}, nil, nil, true},
		{"restricted narrowed", []string{"chat:read"}, []string{"general", "other"}, []string{"chat:read"}, []string{"general"}, nil, false},
		{"disjoint", []string{"chat:read"}, []string{"general"}, []string{"chat:read"}, []string{"other"}, nil, false},
		{"error", []string{"chat:read"}, nil, []string{"chat:read"}, nil, errors.New("fixture"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &Client{MCPKeyID: "fixture", Scopes: normalizedGrantMap(tc.oldScopes), AllowedChannels: normalizedGrantMap(tc.oldChannels), validateMCPLive: func() ([]string, []string, error) { return tc.newScopes, tc.newChannels, tc.err }}
			if got := c.retainsMCPGrant(); got != tc.want {
				t.Fatalf("retains grant=%t want=%t", got, tc.want)
			}
			if (c.AllowedChannels == nil) != (tc.oldChannels == nil) || len(c.AllowedChannels) != len(tc.oldChannels) || len(c.Scopes) != len(tc.oldScopes) {
				t.Fatal("registered grant mutated")
			}
		})
	}
}

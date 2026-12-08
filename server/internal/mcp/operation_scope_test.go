package mcp

import (
	"testing"
	"time"

	"hypercord/server/internal/store"
)

func TestMCPBotOperationScopeIntersection(t *testing.T) {
	for _, tc := range []struct {
		name      string
		bot, want []string
	}{
		{"empty", []string{}, nil},
		{"disjoint", []string{ScopeFilesRead}, nil},
		{"subset", []string{ScopeChatRead}, []string{ScopeChatRead}},
		{"overlap", []string{ScopeUsersRead, ScopeFilesRead}, []string{ScopeUsersRead}},
		{"unchanged", []string{ScopeChatRead, ScopeUsersRead, ScopeChatWrite}, []string{ScopeChatRead, ScopeUsersRead, ScopeChatWrite}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newTestEnv(t, nil)
			createUser(t, env.store, "owner", "owner", "admin")
			bot, raw, err := env.srv.CreateBot("owner", CreateBotParams{Username: "scopefixture", Scopes: []string{ScopeChatRead, ScopeUsersRead, ScopeChatWrite}})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := env.store.UpdateBot(bot.BotID, store.BotPatch{Scopes: &tc.bot}, time.Now().Unix()); err != nil {
				t.Fatal(err)
			}
			actor, err := env.srv.AuthenticateKey(raw)
			if err != nil {
				t.Fatal(err)
			}
			want := map[string]bool{}
			for _, scope := range tc.want {
				want[scope] = true
			}
			if len(actor.Scopes) != len(want) {
				t.Errorf("effective scopes: %v want %v", actor.Scopes, want)
			}
			for _, scope := range []string{ScopeChatRead, ScopeChatWrite, ScopeUsersRead, ScopeFilesRead} {
				if actor.HasScope(scope) != want[scope] {
					t.Errorf("scope %q permitted=%t want=%t", scope, actor.HasScope(scope), want[scope])
				}
			}
			for _, tool := range []string{"users_list", "chat_list_messages", "chat_send_message"} {
				def, ok := env.srv.tools[tool]
				if !ok {
					t.Fatalf("missing tool %s", tool)
				}
				if env.srv.toolPermitted(actor, def) != want[def.RequiredScope] {
					t.Errorf("tool %s permission differs", tool)
				}
			}
			if !env.srv.toolPermitted(actor, env.srv.tools["mcp_whoami"]) {
				t.Error("scope-free diagnostic denied")
			}
			// Scope expansion cannot mutate the admitted actor; a new request can
			// use the intersection of its original credential with the new bot grant.
			restored := []string{ScopeChatRead, ScopeUsersRead, ScopeFilesRead, ScopeChatWrite}
			if _, err := env.store.UpdateBot(bot.BotID, store.BotPatch{Scopes: &restored}, time.Now().Unix()); err != nil {
				t.Fatal(err)
			}
			for _, scope := range []string{ScopeChatRead, ScopeChatWrite, ScopeUsersRead, ScopeFilesRead} {
				if actor.HasScope(scope) != want[scope] {
					t.Errorf("admitted scope %q changed", scope)
				}
			}
			fresh, err := env.srv.AuthenticateKey(raw)
			if err != nil {
				t.Fatal(err)
			}
			if len(fresh.Scopes) != 3 || !fresh.HasScope(ScopeChatRead) || !fresh.HasScope(ScopeChatWrite) || !fresh.HasScope(ScopeUsersRead) || fresh.HasScope(ScopeFilesRead) {
				t.Errorf("fresh grant: %v", fresh.Scopes)
			}
		})
	}
}

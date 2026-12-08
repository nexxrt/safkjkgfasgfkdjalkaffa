package mcp

import (
	"context"
	"encoding/json"
	"testing"

	"hypercord/server/internal/store"
)

func TestMCPChannelGrantAdmission(t *testing.T) {
	for _, tc := range []struct {
		name     string
		key, bot []string
		want     []string
	}{
		{"unrestricted", nil, nil, []string{"general", "other", "__none__", "voice-general"}},
		{"key_only", []string{"general"}, nil, []string{"general"}},
		{"bot_only", nil, []string{"other"}, []string{"other"}},
		{"overlap", []string{" general ", "other"}, []string{"general"}, []string{"general"}},
		{"disjoint", []string{"general"}, []string{"other"}, nil},
		{"invalid_key", []string{" ", "\t"}, nil, nil},
		{"invalid_bot", nil, []string{" "}, nil},
		{"sentinel_literal", []string{"__none__"}, []string{"__none__"}, []string{"__none__"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newTestEnv(t, nil)
			createUser(t, env.store, "owner", "owner", "admin")
			for _, ch := range []string{"other", "__none__"} {
				if err := env.store.CreateChannelWithACL(store.Channel{ChannelID: ch, Name: ch, CreatedBy: "owner", CreatedAt: 1}); err != nil {
					t.Fatal(err)
				}
			}
			bot, raw, err := env.srv.CreateBot("owner", CreateBotParams{Username: "grantbot", Scopes: []string{ScopeChatRead, ScopeChannelsRead}, AllowedChannels: nil})
			if err != nil {
				t.Fatal(err)
			}
			actor, err := env.srv.AuthenticateKey(raw)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := env.store.DB.Exec("UPDATE mcp_api_keys SET allowed_channels_json=? WHERE key_id=?", channelGrantJSON(t, tc.key), actor.KeyID); err != nil {
				t.Fatal(err)
			}
			// Exercise persisted grant normalization, including malformed legacy values
			// that the bot creation endpoint would reject.
			if _, err := env.store.DB.Exec("UPDATE bots SET allowed_channels_json=? WHERE bot_id=?", channelGrantJSON(t, tc.bot), bot.BotID); err != nil {
				t.Fatal(err)
			}
			actor, err = env.srv.AuthenticateKey(raw)
			if err != nil {
				t.Fatal(err)
			}
			want := map[string]bool{}
			for _, ch := range tc.want {
				want[ch] = true
			}
			for _, ch := range []string{"general", "other", "__none__", "voice-general"} {
				allowed, err := actor.CanAccessChannel(env.store, ch)
				if err != nil || allowed != want[ch] {
					t.Errorf("channel %q allowed=%t want=%t err=%v", ch, allowed, want[ch], err)
				}
			}
			got, err := env.srv.tools["channels_list"].Handler(context.Background(), actor, nil)
			if err != nil {
				t.Fatal(err)
			}
			channels := got.(map[string]any)["channels"].([]store.Channel)
			if len(channels) != len(want) {
				t.Errorf("channel count: %d want %d", len(channels), len(want))
			}
			for _, ch := range channels {
				if !want[ch.ChannelID] {
					t.Errorf("unexpected channel %q", ch.ChannelID)
				}
			}
			if len(want) == 0 {
				// Do not widen an already admitted grant even if both stored lists expand.
				if _, err := env.store.DB.Exec("UPDATE mcp_api_keys SET allowed_channels_json='[]' WHERE key_id=?", actor.KeyID); err != nil {
					t.Fatal(err)
				}
				empty := []string{}
				if _, err := env.store.UpdateBot(bot.BotID, store.BotPatch{AllowedChannels: &empty}, 1); err != nil {
					t.Fatal(err)
				}
				if _, _, err := env.store.InsertMessageForUser(store.Message{MessageID: "grant-target", ChannelID: "general", SenderUserID: "owner", SenderDeviceID: "fixture", KeyEpoch: 1, Ciphertext: "fixture", Nonce: "nonce", CreatedAt: 1}, "admin"); err != nil {
					t.Fatal(err)
				}
				result, err := env.srv.tools["chat_get_message"].Handler(context.Background(), actor, map[string]any{"message_id": "grant-target"})
				if err == nil || result != nil {
					t.Errorf("admitted grant expanded: %v %v", result, err)
				}
				fresh, err := env.srv.AuthenticateKey(raw)
				if err != nil {
					t.Fatal(err)
				}
				if result, err := env.srv.tools["chat_get_message"].Handler(context.Background(), fresh, map[string]any{"message_id": "grant-target"}); err != nil || result == nil {
					t.Fatalf("fresh grant: %v %v", result, err)
				}
			}
		})
	}
}

func channelGrantJSON(t *testing.T, v []string) string {
	t.Helper()
	if v == nil {
		v = []string{}
	}
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A delegated send must retain the initiator's admitted denial even if
// storage grants have since expanded.
func TestMCPDelegatedSendPreservesDeniedChannelGrant(t *testing.T) {
	env := newTestEnv(t, nil)
	createUser(t, env.store, "owner", "owner", "admin")
	bot, raw, err := env.srv.CreateBot("owner", CreateBotParams{Username: "delegatedbot", Scopes: []string{ScopeChatWrite}})
	if err != nil {
		t.Fatal(err)
	}
	actor, err := env.srv.AuthenticateKey(raw)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.store.DB.Exec("UPDATE mcp_api_keys SET allowed_channels_json='[\" \"]' WHERE key_id=?", actor.KeyID); err != nil {
		t.Fatal(err)
	}
	// The invalid legacy key grant normalizes to no resources, even when
	// the bot's own persisted grant is unrestricted.
	actor, err = env.srv.AuthenticateKey(raw)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.store.DB.Exec("UPDATE mcp_api_keys SET allowed_channels_json='[]' WHERE key_id=?", actor.KeyID); err != nil {
		t.Fatal(err)
	}
	allowed := []string{"general"}
	if _, err := env.store.UpdateBot(bot.BotID, store.BotPatch{AllowedChannels: &allowed}, 1); err != nil {
		t.Fatal(err)
	}
	args := map[string]any{"bot_id": bot.BotID, "message_id": "delegated-fixture", "channel_id": "general", "key_epoch": float64(1), "ciphertext": "fixture", "nonce": "nonce"}
	send := env.srv.tools["bots_send_message"].Handler
	if got, err := send(context.Background(), actor, args); err == nil || got != nil {
		t.Errorf("delegated denial expanded: %v %v", got, err)
	}
	if _, err := env.store.GetMessageByID("delegated-fixture"); err != store.ErrNotFound {
		t.Errorf("denied send stored a row: %v", err)
	}
	fresh, err := env.srv.AuthenticateKey(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := send(context.Background(), fresh, args); err != nil || got == nil {
		t.Fatalf("fresh delegated send: %v %v", got, err)
	}
}

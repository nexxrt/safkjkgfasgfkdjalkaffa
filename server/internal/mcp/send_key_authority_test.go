package mcp

import (
	"context"
	"testing"
	"time"

	"hypercord/server/internal/store"
)

func TestAdmittedUserKeySendRechecksAuthority(t *testing.T) {
	for _, change := range []string{"revoked", "expired", "replaced_hash", "changed_owner", "removed_scope", "restricted_channel", "disabled", "demoted", "store_error"} {
		t.Run(change, func(t *testing.T) {
			env := newTestEnv(t, nil)
			createUser(t, env.store, "actor", "actor", "admin")
			createUser(t, env.store, "peer", "peer", "admin")
			if err := env.store.CreateChannelWithACL(store.Channel{ChannelID: "other", Name: "other", CreatedBy: "peer", CreatedAt: 1}); err != nil {
				t.Fatal(err)
			}
			k, raw, err := env.srv.CreateMCPKeyForUser("peer", "actor", "send-fixture", []string{ScopeChatWrite}, "", nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			actor, err := env.srv.AuthenticateKey(raw)
			if err != nil {
				t.Fatal(err)
			}
			handler := env.srv.tools["chat_send_message"].Handler
			send := func(id string) (any, error) {
				return handler(context.Background(), actor, map[string]any{"message_id": id, "channel_id": "general", "ciphertext": "fixture", "nonce": "nonce"})
			}
			if _, err := send("control"); err != nil {
				t.Fatal(err)
			}
			if _, err := send("control"); err != nil {
				t.Fatal(err)
			}
			switch change {
			case "revoked":
				err = env.store.RevokeMCPAPIKey(k.KeyID, time.Now().Unix())
			case "expired":
				_, err = env.store.DB.Exec("UPDATE mcp_api_keys SET expires_at=1 WHERE key_id=?", k.KeyID)
			case "replaced_hash":
				_, err = env.store.DB.Exec("UPDATE mcp_api_keys SET key_hash='replacement-fixture' WHERE key_id=?", k.KeyID)
			case "changed_owner":
				_, err = env.store.DB.Exec("UPDATE mcp_api_keys SET owner_user_id='peer' WHERE key_id=?", k.KeyID)
			case "removed_scope":
				_, err = env.store.DB.Exec("UPDATE mcp_api_keys SET scopes_json='[]' WHERE key_id=?", k.KeyID)
			case "restricted_channel":
				_, err = env.store.DB.Exec("UPDATE mcp_api_keys SET allowed_channels_json='[\"other\"]' WHERE key_id=?", k.KeyID)
			case "disabled":
				err = env.store.DisableUser("actor")
			case "demoted":
				err = env.store.UpdateUserRole("actor", "member")
			case "store_error":
				_, err = env.store.DB.Exec("ALTER TABLE mcp_api_keys RENAME TO mcp_keys_unavailable")
			}
			if err != nil {
				t.Fatal(err)
			}
			if result, err := send("target"); err == nil || result != nil {
				t.Errorf("unauthorized new send: %v %v", result, err)
			}
			if result, err := send("control"); err == nil || result != nil {
				t.Errorf("unauthorized retry: %v %v", result, err)
			}
			var n int
			if err := env.store.DB.QueryRow("SELECT COUNT(*) FROM messages WHERE message_id='target'").Scan(&n); err != nil || n != 0 {
				t.Errorf("denied send persisted: %d %v", n, err)
			}
		})
	}
}

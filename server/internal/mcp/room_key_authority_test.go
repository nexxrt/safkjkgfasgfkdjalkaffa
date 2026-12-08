package mcp

import (
	"context"
	"encoding/base64"
	"fmt"
	"testing"
	"time"

	"hypercord/server/internal/store"
)

func TestAdmittedMCPRoomKeysRecheckAuthority(t *testing.T) {
	for _, mode := range []string{"legacy", "dedicated", "bot"} {
		for _, change := range []string{"revoked", "expired", "hash", "owner", "disabled", "role", "scope", "store_error", "bot_scope", "bot_device", "key_read_error"} {
			if (mode != "bot" && (change == "bot_scope" || change == "bot_device")) || (mode == "bot" && change == "role") {
				continue
			}
			t.Run(fmt.Sprintf("%s/%s", mode, change), func(t *testing.T) {
				env := newTestEnv(t, nil)
				createUser(t, env.store, "actor", "actor", "admin")
				createUser(t, env.store, "peer", "peer", "admin")
				var raw string
				var k store.MCPAPIKey
				var bot store.Bot
				var err error
				pub := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
				switch mode {
				case "bot":
					bot, raw, err = env.srv.CreateBot("actor", CreateBotParams{Username: "roomfixture", IdentityPubkey: pub, Scopes: []string{ScopeChatRead}})
				case "dedicated":
					k, raw, err = env.srv.CreateMCPKeyForUserWithE2EE("actor", "actor", "roomfixture", []string{ScopeChatRead}, "", nil, 0, pub)
				default:
					k, raw, err = env.srv.CreateMCPKeyForUser("actor", "actor", "roomfixture", []string{ScopeChatRead}, "", nil, 0)
				}
				if err != nil {
					t.Fatal(err)
				}
				actor, err := env.srv.AuthenticateKey(raw)
				if err != nil {
					t.Fatal(err)
				}
				if err := env.store.SaveRoomKeys([]store.RoomKey{
					{Epoch: 1, UserID: actor.UserID, EncryptedRoomKey: "owner-envelope", GrantedBy: "actor", CreatedAt: 1},
					{Epoch: 9, UserID: "peer", EncryptedRoomKey: "peer-envelope", GrantedBy: "peer", CreatedAt: 1},
				}); err != nil {
					t.Fatal(err)
				}
				wantScope, wantEnvelope, wantEpoch, wantReady := "user", "owner-envelope", 1, mode == "bot"
				if mode == "dedicated" {
					if err := env.store.SaveMCPKeyRoomKeys(k.KeyID, []store.RoomKey{{Epoch: 2, UserID: k.KeyID, EncryptedRoomKey: "dedicated-envelope", GrantedBy: "actor", CreatedAt: 1}}); err != nil {
						t.Fatal(err)
					}
					wantScope, wantEnvelope, wantEpoch, wantReady = "mcp_key", "dedicated-envelope", 2, true
				}
				call := func(tool string) (any, error) { return env.srv.tools[tool].Handler(context.Background(), actor, nil) }
				got, err := call("room_keys_list")
				if err != nil {
					t.Fatal(err)
				}
				result := got.(map[string]any)
				keys := result["keys"].([]store.RoomKey)
				if len(keys) != 1 || keys[0].EncryptedRoomKey != wantEnvelope || result["key_scope"] != wantScope || result["latest_epoch"] != wantEpoch {
					t.Fatalf("authorized result: %v", result)
				}
				got, err = call("mcp_whoami")
				if err != nil {
					t.Fatal(err)
				}
				who := got.(map[string]any)
				if who["e2ee_ready"] != wantReady || who["latest_epoch"] != wantEpoch {
					t.Fatalf("authorized metadata: %v", who)
				}
				switch change {
				case "revoked":
					err = env.store.RevokeMCPAPIKey(actor.KeyID, time.Now().Unix())
				case "expired":
					_, err = env.store.DB.Exec("UPDATE mcp_api_keys SET expires_at=1 WHERE key_id=?", actor.KeyID)
				case "hash":
					_, err = env.store.DB.Exec("UPDATE mcp_api_keys SET key_hash='replacement-fixture' WHERE key_id=?", actor.KeyID)
				case "owner":
					_, err = env.store.DB.Exec("UPDATE mcp_api_keys SET owner_user_id='peer' WHERE key_id=?", actor.KeyID)
				case "disabled":
					err = env.store.DisableUser(actor.UserID)
				case "role":
					err = env.store.UpdateUserRole(actor.UserID, "member")
				case "scope":
					_, err = env.store.DB.Exec("UPDATE mcp_api_keys SET scopes_json='[\"chat:write\"]' WHERE key_id=?", actor.KeyID)
				case "store_error":
					_, err = env.store.DB.Exec("ALTER TABLE mcp_api_keys RENAME TO unavailable_keys")
				case "bot_scope":
					v := []string{}
					_, err = env.store.UpdateBot(bot.BotID, store.BotPatch{Scopes: &v}, time.Now().Unix())
				case "bot_device":
					err = env.store.RevokeDevice(bot.UserID, "bot-"+bot.BotID)
				case "key_read_error":
					if mode == "dedicated" {
						_, err = env.store.DB.Exec("ALTER TABLE mcp_key_room_keys RENAME TO unavailable_room_keys")
					} else {
						_, err = env.store.DB.Exec("ALTER TABLE room_keys RENAME TO unavailable_room_keys")
					}
				}
				if err != nil {
					t.Fatal(err)
				}
				if got, err := call("room_keys_list"); err == nil || got != nil {
					t.Errorf("unauthorized room result: %v %v", got, err)
				}
				got, err = call("mcp_whoami")
				if change == "scope" || change == "bot_scope" {
					if err != nil {
						t.Errorf("scope-free identity: %v", err)
						return
					}
					who := got.(map[string]any)
					if who["latest_epoch"] != 0 || who["e2ee_ready"] != false || who["e2ee_key_scope"] != "none" || len(who["e2ee_epochs"].([]int)) != 0 {
						t.Errorf("unauthorized epoch metadata: %v", who)
					}
				} else if err == nil || got != nil {
					t.Errorf("unauthorized identity result: %v %v", got, err)
				}
			})
		}
	}
}

// A scope-free diagnostic request cannot acquire key access from a grant
// expanded after authentication; a freshly authenticated read key may.
func TestAdmittedMCPRoomKeysDoNotExpandReadGrant(t *testing.T) {
	env := newTestEnv(t, nil)
	createUser(t, env.store, "actor", "actor", "admin")
	k, raw, err := env.srv.CreateMCPKeyForUser("actor", "actor", "roomfixture", []string{ScopeUsersRead}, "", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := env.store.SaveRoomKeys([]store.RoomKey{{Epoch: 1, UserID: "actor", EncryptedRoomKey: "fixture", GrantedBy: "actor", CreatedAt: 1}}); err != nil {
		t.Fatal(err)
	}
	admitted, err := env.srv.AuthenticateKey(raw)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.store.DB.Exec("UPDATE mcp_api_keys SET scopes_json='[\"chat:read\"]' WHERE key_id=?", k.KeyID); err != nil {
		t.Fatal(err)
	}
	got, err := env.srv.tools["mcp_whoami"].Handler(context.Background(), admitted, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.(map[string]any)["latest_epoch"] != 0 {
		t.Errorf("expanded diagnostic grant: %v", got)
	}
	if got, err := env.srv.tools["room_keys_list"].Handler(context.Background(), admitted, nil); err == nil || got != nil {
		t.Errorf("expanded read grant: %v %v", got, err)
	}
	fresh, err := env.srv.AuthenticateKey(raw)
	if err != nil {
		t.Fatal(err)
	}
	got, err = env.srv.tools["room_keys_list"].Handler(context.Background(), fresh, nil)
	if err != nil || got == nil || got.(map[string]any)["latest_epoch"] != 1 {
		t.Fatalf("fresh read grant: %v %v", got, err)
	}
}

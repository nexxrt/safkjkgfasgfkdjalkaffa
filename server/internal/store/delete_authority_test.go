package store

import (
	"errors"
	"testing"
)

func TestDeleteMessageRechecksPersistedAuthority(t *testing.T) {
	for _, tc := range []struct {
		name, role, captured, channel                                                              string
		own, any, snapshotOwn, snapshotAny, foreign, missing, disabled, useCurrent, want, boundMCP bool
	}{
		{name: "owner permitted", role: "member", captured: "member", channel: "general", own: true, snapshotOwn: true, want: true},
		{name: "owner revoked", role: "member", captured: "member", channel: "general", snapshotOwn: true},
		{name: "moderator permitted", role: "member", captured: "member", channel: "general", any: true, snapshotAny: true, foreign: true, want: true},
		{name: "moderator revoked", role: "member", captured: "member", channel: "general", snapshotAny: true, foreign: true},
		{name: "other only cannot delete own", role: "member", captured: "member", channel: "general", any: true, snapshotAny: true},
		{name: "own only cannot delete other", role: "member", captured: "member", channel: "general", own: true, snapshotOwn: true, foreign: true},
		{name: "no grant expansion", role: "member", captured: "member", channel: "general", own: true, any: true, snapshotOwn: true, foreign: true},
		{name: "admin snapshot limited", role: "admin", captured: "admin", channel: "general", snapshotOwn: true, foreign: true},
		{name: "stale admin", role: "member", captured: "admin", channel: "private-delete", own: true, any: true, snapshotOwn: true, snapshotAny: true, foreign: true},
		{name: "stale member", role: "admin", captured: "member", channel: "general", snapshotOwn: true},
		{name: "missing", role: "member", captured: "member", channel: "general", own: true, snapshotOwn: true, missing: true},
		{name: "disabled", role: "member", captured: "member", channel: "general", own: true, snapshotOwn: true, disabled: true},
		{name: "current admin", role: "admin", captured: "admin", channel: "private-delete", snapshotAny: true, foreign: true, want: true},
		{name: "private ACL", role: "member", captured: "member", channel: "private-delete", any: true, snapshotAny: true, foreign: true},
		{name: "MCP owner revoked", role: "member", captured: "member", channel: "general", useCurrent: true},
		{name: "MCP moderator", role: "member", captured: "member", channel: "general", any: true, foreign: true, useCurrent: true, want: true},
		{name: "MCP other only cannot delete own", role: "member", captured: "member", channel: "general", any: true, useCurrent: true},
		{name: "MCP snapshot owner permitted", role: "member", captured: "member", channel: "general", own: true, snapshotOwn: true, boundMCP: true, want: true},
		{name: "MCP snapshot other permitted", role: "member", captured: "member", channel: "general", any: true, snapshotAny: true, foreign: true, boundMCP: true, want: true},
		{name: "MCP snapshot owner revoked", role: "member", captured: "member", channel: "general", snapshotOwn: true, boundMCP: true},
		{name: "MCP snapshot other revoked", role: "member", captured: "member", channel: "general", snapshotAny: true, foreign: true, boundMCP: true},
		{name: "MCP snapshot cannot gain other", role: "member", captured: "member", channel: "general", own: true, any: true, snapshotOwn: true, foreign: true, boundMCP: true},
		{name: "MCP snapshot cannot gain own", role: "member", captured: "member", channel: "general", own: true, any: true, snapshotAny: true, boundMCP: true},
		{name: "MCP snapshot cannot gain either", role: "member", captured: "member", channel: "general", own: true, any: true, boundMCP: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, err := Open(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			for _, u := range []struct{ id, role string }{{"delete-owner", "admin"}, {"delete-actor", tc.role}} {
				if _, err := st.DB.Exec(`INSERT INTO users (user_id, username, role, kdf_salt, auth_pubkey, identity_pubkey, enc_key_bundle, created_at) VALUES (?, ?, ?, '', ?, ?, '', 1)`, u.id, u.id, u.role, make([]byte, 32), make([]byte, 32)); err != nil {
					t.Fatal(err)
				}
			}
			if err := st.CreateChannel(Channel{ChannelID: "private-delete", Name: "private", CreatedBy: "delete-owner", CreatedAt: 1}); err != nil {
				t.Fatal(err)
			}
			sender := "delete-actor"
			if tc.foreign {
				sender = "delete-owner"
			}
			if _, _, err := st.InsertMessageForUser(Message{MessageID: "fixture-delete", ChannelID: tc.channel, SenderUserID: sender, SenderDeviceID: "fixture-device", KeyEpoch: 1, Ciphertext: "original", Nonce: "original-nonce", CreatedAt: 1}, tc.role); err != nil {
				t.Fatal(err)
			}
			if err := st.UpdateChannel("private-delete", "private", []string{"delete-owner"}); err != nil {
				t.Fatal(err)
			}
			if tc.role != "admin" {
				if _, err := st.UpdateUserPermissions("delete-actor", map[string]bool{"can_delete_own_messages": tc.own, "can_delete_any_messages": tc.any}); err != nil {
					t.Fatal(err)
				}
			}
			if tc.disabled {
				if err := st.DisableUser("delete-actor"); err != nil {
					t.Fatal(err)
				}
			}
			if tc.missing {
				if _, err := st.DB.Exec("DELETE FROM users WHERE user_id = 'delete-actor'"); err != nil {
					t.Fatal(err)
				}
			}
			if tc.boundMCP {
				key := MCPAPIKey{KeyID: "delete-key", KeyHash: "delete-fixture-hash", Name: "delete", OwnerUserID: "delete-actor", CreatedBy: "delete-actor", Scopes: []string{"chat:write"}, CreatedAt: 1}
				if err := st.CreateMCPAPIKey(key); err != nil {
					t.Fatal(err)
				}
				err = st.DeleteMessageForMCPKeyWithPerm("fixture-delete", "delete-actor", tc.captured, MCPMessageAuthority{KeyID: key.KeyID, KeyHash: key.KeyHash}, tc.snapshotOwn, tc.snapshotAny)
			} else if tc.useCurrent {
				err = st.DeleteMessageForUser("fixture-delete", "delete-actor", tc.captured)
			} else {
				err = st.DeleteMessageWithPerm("fixture-delete", "delete-actor", tc.captured, tc.snapshotOwn, tc.snapshotAny)
			}
			got, readErr := st.GetMessageByID("fixture-delete")
			if readErr != nil {
				t.Fatal(readErr)
			}
			if !tc.want {
				if (!errors.Is(err, ErrChannelAccessDenied) && !errors.Is(err, ErrNotFound)) || got.Deleted || got.Ciphertext != "original" || got.Nonce != "original-nonce" {
					t.Fatalf("denied delete changed state or returned wrong error: err=%v deleted=%v", err, got.Deleted)
				}
			} else if err != nil || !got.Deleted || got.Ciphertext != "" || got.Nonce != "" {
				t.Fatalf("allowed delete failed: err=%v deleted=%v", err, got.Deleted)
			}
		})
	}
}

package store

import (
	"errors"
	"testing"
)

func TestEditMessageRechecksPersistedAuthority(t *testing.T) {
	for _, tc := range []struct {
		name, role, captured, channel                string
		revoke, disabled, missing, foreign, wantDeny bool
	}{
		{name: "allowed owner", role: "member", captured: "member", channel: "general"},
		{name: "revoked edit", role: "member", captured: "member", channel: "general", revoke: true, wantDeny: true},
		{name: "stale admin", role: "member", captured: "admin", channel: "private-edit", wantDeny: true},
		{name: "stale member", role: "admin", captured: "member", channel: "general", wantDeny: true},
		{name: "missing", role: "member", captured: "member", channel: "general", missing: true, wantDeny: true},
		{name: "disabled", role: "member", captured: "member", channel: "general", disabled: true, wantDeny: true},
		{name: "current admin owner", role: "admin", captured: "admin", channel: "private-edit"},
		{name: "foreign admin", role: "admin", captured: "admin", channel: "general", foreign: true, wantDeny: true},
		{name: "channel denied", role: "member", captured: "member", channel: "private-edit", wantDeny: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, err := Open(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			for _, u := range []struct{ id, role string }{{"edit-owner", "admin"}, {"edit-actor", tc.role}} {
				if _, err := st.DB.Exec(`INSERT INTO users (user_id, username, role, kdf_salt, auth_pubkey, identity_pubkey, enc_key_bundle, created_at) VALUES (?, ?, ?, '', ?, ?, '', 1)`, u.id, u.id, u.role, make([]byte, 32), make([]byte, 32)); err != nil {
					t.Fatal(err)
				}
			}
			if err := st.CreateChannel(Channel{ChannelID: "private-edit", Name: "private", CreatedBy: "edit-owner", CreatedAt: 1}); err != nil {
				t.Fatal(err)
			}
			sender := "edit-actor"
			if tc.foreign {
				sender = "edit-owner"
			}
			// Seed with a permitted channel ACL, then apply the test policy.
			if _, _, err := st.InsertMessageForUser(Message{MessageID: "fixture-edit", ChannelID: tc.channel, SenderUserID: sender, SenderDeviceID: "fixture-device", KeyEpoch: 1, Ciphertext: "original", Nonce: "original-nonce", CreatedAt: 1}, tc.role); err != nil {
				t.Fatal(err)
			}
			if err := st.UpdateChannel("private-edit", "private", []string{"edit-owner"}); err != nil {
				t.Fatal(err)
			}
			if tc.revoke {
				if _, err := st.UpdateUserPermissions("edit-actor", map[string]bool{"can_edit_own_messages": false}); err != nil {
					t.Fatal(err)
				}
			}
			if tc.disabled {
				if err := st.DisableUser("edit-actor"); err != nil {
					t.Fatal(err)
				}
			}
			if tc.missing {
				if _, err := st.DB.Exec("DELETE FROM users WHERE user_id = 'edit-actor'"); err != nil {
					t.Fatal(err)
				}
			}
			err = st.EditMessageForUser("fixture-edit", "edit-actor", tc.captured, "updated", "updated-nonce", 2)
			got, readErr := st.GetMessageByID("fixture-edit")
			if readErr != nil {
				t.Fatal(readErr)
			}
			if tc.wantDeny {
				if (!errors.Is(err, ErrChannelAccessDenied) && !errors.Is(err, ErrNotFound)) || got.Ciphertext != "original" || got.Nonce != "original-nonce" || got.EditedAt != nil {
					t.Fatalf("denied edit changed state or returned wrong error: err=%v", err)
				}
			} else if err != nil || got.Ciphertext != "updated" || got.Nonce != "updated-nonce" || got.EditedAt == nil || *got.EditedAt != 2 {
				t.Fatalf("allowed edit failed: err=%v", err)
			}
		})
	}
}

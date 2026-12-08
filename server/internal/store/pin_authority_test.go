package store

import (
	"errors"
	"testing"
)

func TestPinMessageRechecksPersistedAuthority(t *testing.T) {
	for _, tc := range []struct {
		name, role, captured, channel               string
		revoke, disabled, missing, pinned, wantDeny bool
	}{
		{name: "allowed pin", role: "member", captured: "member", channel: "general"},
		{name: "allowed unpin", role: "member", captured: "member", channel: "general", pinned: true},
		{name: "revoked pin", role: "member", captured: "member", channel: "general", revoke: true, wantDeny: true},
		{name: "revoked unpin", role: "member", captured: "member", channel: "general", revoke: true, pinned: true, wantDeny: true},
		{name: "stale admin", role: "member", captured: "admin", channel: "private-pin", wantDeny: true},
		{name: "stale member", role: "admin", captured: "member", channel: "general", wantDeny: true},
		{name: "missing", role: "member", captured: "member", channel: "general", missing: true, wantDeny: true},
		{name: "disabled", role: "member", captured: "member", channel: "general", disabled: true, wantDeny: true},
		{name: "current admin", role: "admin", captured: "admin", channel: "private-pin"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, err := Open(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			for _, u := range []struct{ id, role string }{{"pin-owner", "admin"}, {"pin-actor", tc.role}} {
				if u.id == "pin-actor" && tc.missing {
					continue
				}
				if _, err := st.DB.Exec(`INSERT INTO users (user_id, username, role, kdf_salt, auth_pubkey, identity_pubkey, enc_key_bundle, created_at) VALUES (?, ?, ?, '', ?, ?, '', 1)`, u.id, u.id, u.role, make([]byte, 32), make([]byte, 32)); err != nil {
					t.Fatal(err)
				}
			}
			if err := st.CreateChannel(Channel{ChannelID: "private-pin", Name: "private", CreatedBy: "pin-owner", CreatedAt: 1}); err != nil {
				t.Fatal(err)
			}
			if err := st.UpdateChannel("private-pin", "private", []string{"pin-owner"}); err != nil {
				t.Fatal(err)
			}
			if _, _, err := st.InsertMessageForUser(Message{MessageID: "fixture-pin", ChannelID: tc.channel, SenderUserID: "pin-owner", SenderDeviceID: "fixture-device", KeyEpoch: 1, Ciphertext: "fixture", Nonce: "fixture", CreatedAt: 1}, "admin"); err != nil {
				t.Fatal(err)
			}
			if tc.pinned {
				if err := st.PinMessageForUser("fixture-pin", "pin-owner", "admin", true); err != nil {
					t.Fatal(err)
				}
			}
			if tc.revoke {
				if _, err := st.UpdateUserPermissions("pin-actor", map[string]bool{"can_pin_messages": false}); err != nil {
					t.Fatal(err)
				}
			}
			if tc.disabled {
				if err := st.DisableUser("pin-actor"); err != nil {
					t.Fatal(err)
				}
			}
			err = st.PinMessageForUser("fixture-pin", "pin-actor", tc.captured, !tc.pinned)
			got, readErr := st.GetMessageByID("fixture-pin")
			if readErr != nil {
				t.Fatal(readErr)
			}
			if tc.wantDeny {
				if !errors.Is(err, ErrChannelAccessDenied) || got.Pinned != tc.pinned {
					t.Fatalf("denied pin changed state or returned wrong error: err=%v pinned=%v", err, got.Pinned)
				}
			} else if err != nil || got.Pinned == tc.pinned {
				t.Fatalf("allowed pin failed: err=%v pinned=%v", err, got.Pinned)
			}
		})
	}
}

package store

import (
	"errors"
	"testing"
	"time"
)

func TestSessionMessageMutationAuthority(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, id := range []string{"sender", "peer", "outsider"} {
		role := "member"
		if id == "sender" {
			role = "admin"
		}
		if err := st.CreateUserAndDevice(User{UserID: id, Username: id, Role: role, KdfSalt: "fixture", AuthPubkey: make([]byte, 32), IdentityPubkey: make([]byte, 32), EncKeyBundle: "fixture", CreatedAt: 1}, Device{DeviceID: id + "-device", UserID: id, CreatedAt: 1, LastSeenAt: 1}, nil); err != nil {
			t.Fatal(err)
		}
		if err := st.CreateSession(id+"-hash", id, id+"-device", time.Now().Add(time.Hour).Unix()); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.CreateChannel(Channel{ChannelID: "restricted", Name: "restricted", Kind: "text", CreatedBy: "sender", CreatedAt: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec("UPDATE channels SET allowed_users = '[\"peer\"]' WHERE channel_id = 'restricted'"); err != nil {
		t.Fatal(err)
	}
	dm, err := st.GetOrCreateDMChannel("sender", "peer")
	if err != nil {
		t.Fatal(err)
	}
	msg := Message{MessageID: "first", ChannelID: "restricted", SenderUserID: "sender", SenderDeviceID: "sender-device", KeyEpoch: 1, Ciphertext: "ct", Nonce: "nonce", CreatedAt: 1}
	seq, inserted, err := st.InsertMessageForSession(msg, "sender-hash")
	if err != nil || !inserted || seq <= 0 {
		t.Fatalf("admin control: %d %v %v", seq, inserted, err)
	}
	if _, err := st.DB.Exec("UPDATE users SET role = 'member' WHERE user_id = 'sender'"); err != nil {
		t.Fatal(err)
	}
	if _, inserted, err := st.InsertMessageForSession(msg, "sender-hash"); !errors.Is(err, ErrChannelAccessDenied) || inserted {
		t.Fatalf("demoted retry: %v %v", inserted, err)
	}
	msg.MessageID = "demoted"
	if _, inserted, err := st.InsertMessageForSession(msg, "sender-hash"); !errors.Is(err, ErrChannelAccessDenied) || inserted {
		t.Fatalf("demoted write: %v %v", inserted, err)
	}
	msg.ChannelID = "general"
	msg.MessageID = "invalid"
	for _, tc := range []struct{ name, hash, user, device string }{
		{"empty", "", "sender", "sender-device"},
		{"unknown", "missing", "sender", "sender-device"},
		{"wrong user", "peer-hash", "sender", "sender-device"},
		{"wrong device", "sender-hash", "sender", "peer-device"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := msg
			m.SenderUserID = tc.user
			m.SenderDeviceID = tc.device
			if _, inserted, err := st.InsertMessageForSession(m, tc.hash); !errors.Is(err, ErrSessionAuthorityDenied) || inserted {
				t.Fatalf("invalid authority: %v %v", inserted, err)
			}
		})
	}
	system := Message{MessageID: "system", ChannelID: dm.ChannelID, SenderDeviceID: "sender-device", KeyEpoch: 1, Ciphertext: "ct", Nonce: "nonce", SystemType: "call_ended", CreatedAt: 1}
	if _, inserted, err := st.InsertSystemMessageForSession("sender", "sender-hash", system); err != nil || !inserted {
		t.Fatalf("DM system control: %v %v", inserted, err)
	}
	persisted, err := st.GetMessageByID("system")
	if err != nil || !persisted.IsSystem || persisted.SenderUserID != "" {
		t.Fatalf("senderless system: %+v %v", persisted, err)
	}
	system.MessageID = "outsider-system"
	system.SenderDeviceID = "outsider-device"
	if _, inserted, err := st.InsertSystemMessageForSession("outsider", "outsider-hash", system); !errors.Is(err, ErrChannelAccessDenied) || inserted {
		t.Fatalf("outsider DM: %v %v", inserted, err)
	}
	if _, err := st.DB.Exec("UPDATE sessions SET expires_at = 1 WHERE token_hash = 'sender-hash'"); err != nil {
		t.Fatal(err)
	}
	if _, inserted, err := st.InsertMessageForSession(msg, "sender-hash"); !errors.Is(err, ErrSessionAuthorityDenied) || inserted {
		t.Fatalf("expiry: %v %v", inserted, err)
	}
	if _, err := st.DB.Exec("UPDATE sessions SET expires_at = ? WHERE token_hash = 'sender-hash'", time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec("UPDATE users SET disabled = 1 WHERE user_id = 'sender'"); err != nil {
		t.Fatal(err)
	}
	if _, inserted, err := st.InsertMessageForSession(msg, "sender-hash"); !errors.Is(err, ErrSessionAuthorityDenied) || inserted {
		t.Fatalf("disabled: %v %v", inserted, err)
	}
	for _, id := range []string{"demoted", "invalid", "outsider-system"} {
		if _, err := st.GetMessageByID(id); !errors.Is(err, ErrNotFound) {
			t.Fatalf("unexpected durable row %s: %v", id, err)
		}
	}
}

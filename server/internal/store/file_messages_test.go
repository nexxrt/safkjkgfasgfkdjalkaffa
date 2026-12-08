package store

import (
	"errors"
	"testing"
)

func TestListFileMessagesForUserEnforcesACLAndIncludesHasFile(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	for _, uid := range []string{"u1", "u2", "u3"} {
		if err := st.CreateUserAndDevice(User{
			UserID:         uid,
			Username:       uid,
			Role:           "member",
			KdfSalt:        "test-salt",
			AuthPubkey:     make([]byte, 32),
			IdentityPubkey: make([]byte, 32),
			EncKeyBundle:   "test-bundle",
			CreatedAt:      1,
		}, Device{
			DeviceID:   "d-" + uid,
			UserID:     uid,
			DeviceName: "test",
			CreatedAt:  1,
			LastSeenAt: 1,
		}, nil); err != nil {
			t.Fatal(err)
		}
	}

	// Create a DM channel between u1 and u2, and a private channel for u3 only.
	if err := st.CreateChannel(Channel{
		ChannelID: "dm-u1-u2",
		Name:      "DM",
		Kind:      "dm",
		DMPeerKey: "u1:u2",
		CreatedBy: "u1",
		CreatedAt: 1,
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.UpdateChannel("dm-u1-u2", "DM", []string{"u1", "u2"}); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateChannel(Channel{
		ChannelID: "secret-u3",
		Name:      "secret",
		Kind:      "text",
		CreatedBy: "u3",
		CreatedAt: 1,
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.UpdateChannel("secret-u3", "secret", []string{"u3"}); err != nil {
		t.Fatal(err)
	}

	// File message in #general (has_file = true)
	if _, _, err := st.InsertMessageForUser(Message{
		MessageID:      "m-gen-file",
		ChannelID:      "general",
		SenderUserID:   "u1",
		SenderDeviceID: "d1",
		KeyEpoch:       1,
		Ciphertext:     "c1",
		Nonce:          "n1",
		CreatedAt:      10,
		HasFile:        true,
	}, "member"); err != nil {
		t.Fatal(err)
	}
	// File message in DM u1-u2 (has_file = true)
	if _, _, err := st.InsertMessageForUser(Message{
		MessageID:      "m-dm-file",
		ChannelID:      "dm-u1-u2",
		SenderUserID:   "u2",
		SenderDeviceID: "d2",
		KeyEpoch:       1,
		Ciphertext:     "c2",
		Nonce:          "n2",
		CreatedAt:      20,
		HasFile:        true,
	}, "member"); err != nil {
		t.Fatal(err)
	}
	// File message in private secret-u3 (must NEVER leak to u1!)
	if _, _, err := st.InsertMessageForUser(Message{
		MessageID:      "m-secret-file",
		ChannelID:      "secret-u3",
		SenderUserID:   "u3",
		SenderDeviceID: "d3",
		KeyEpoch:       1,
		Ciphertext:     "c3",
		Nonce:          "n3",
		CreatedAt:      30,
		HasFile:        true,
	}, "member"); err != nil {
		t.Fatal(err)
	}

	// u1 sees files from #general and dm-u1-u2, NEVER secret-u3
	msgs, err := st.ListFileMessagesForUser("u1", "member", "", 50)
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, m := range msgs {
		found[m.MessageID] = true
		if m.MessageID == "m-secret-file" {
			t.Fatalf("ACL violation: secret-u3 message leaked to u1")
		}
	}
	if !found["m-gen-file"] || !found["m-dm-file"] {
		t.Fatalf("expected both m-gen-file and m-dm-file for u1, got %+v", found)
	}

	// Single-channel filter returns only that channel
	dmOnly, err := st.ListFileMessagesForUser("u1", "member", "dm-u1-u2", 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(dmOnly) != 1 || dmOnly[0].MessageID != "m-dm-file" || !dmOnly[0].HasFile {
		t.Fatalf("expected only m-dm-file with HasFile=true, got %+v", dmOnly)
	}

	// Unauthorized single-channel filter fails closed
	if _, err := st.ListFileMessagesForUser("u1", "member", "secret-u3", 50); !errors.Is(err, ErrChannelAccessDenied) {
		t.Fatalf("expected ErrChannelAccessDenied for secret-u3, got %v", err)
	}
	// Third-party admin must NEVER see another pair's DM files
	if _, err := st.ListFileMessagesForUser("u3", "admin", "dm-u1-u2", 50); !errors.Is(err, ErrChannelAccessDenied) {
		t.Fatalf("expected ErrChannelAccessDenied for third-party admin on dm-u1-u2, got %v", err)
	}
}

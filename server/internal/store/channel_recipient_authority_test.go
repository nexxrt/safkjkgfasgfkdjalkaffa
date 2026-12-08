package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestChannelRecipientAuthority(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, id := range []string{"actor", "peer"} {
		// Keep a second active admin so the real last-admin policy permits
		// the tested demotion.
		role := "admin"
		if err := st.CreateUserAndDevice(User{UserID: id, Username: id, Role: role, KdfSalt: "fixture", AuthPubkey: make([]byte, 32), IdentityPubkey: make([]byte, 32), EncKeyBundle: "fixture", CreatedAt: 1}, Device{DeviceID: id + "-device", UserID: id, CreatedAt: 1, LastSeenAt: 1}, nil); err != nil {
			t.Fatal(err)
		}
	}
	for _, kind := range []string{"text", "dm"} {
		if err := st.CreateChannelWithACL(Channel{ChannelID: kind, Name: kind, Kind: kind, CreatedBy: "peer", CreatedAt: 1, AllowedUsers: []string{"peer"}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.CreateSession("active", "actor", "actor-device", time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	check := func(name, channelID, userID, deviceID, hash string, want bool) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			got, err := st.CanChannelRecipientReceive(channelID, userID, deviceID, hash)
			if got != want || (want && err != nil) {
				t.Fatalf("allowed=%v err=%v want=%v", got, err, want)
			}
		})
	}
	check("session-admin-private", "text", "actor", "actor-device", "active", true)
	check("stored-admin-private", "text", "actor", "", "", true)
	check("admin-not-dm-participant", "dm", "actor", "actor-device", "active", false)
	check("dm-participant", "dm", "peer", "", "", true)
	check("missing-recipient", "general", "missing", "", "", false)
	check("missing-channel", "missing", "actor", "actor-device", "active", false)
	check("wrong-session", "general", "actor", "actor-device", "wrong", false)
	check("wrong-session-owner", "general", "peer", "peer-device", "active", false)
	check("wrong-session-device", "general", "actor", "peer-device", "active", false)
	if err := st.UpdateUserRole("actor", "member"); err != nil {
		t.Fatal(err)
	}
	check("demoted-session", "text", "actor", "actor-device", "active", false)
	check("demoted-stored-actor", "text", "actor", "", "", false)
	check("demoted-public", "general", "actor", "actor-device", "active", true)
	if err := st.RevokeDevice("actor", "actor-device"); err != nil {
		t.Fatal(err)
	}
	check("revoked-device", "general", "actor", "actor-device", "active", false)
	if err := st.DisableUser("actor"); err != nil {
		t.Fatal(err)
	}
	check("disabled-stored-actor", "general", "actor", "", "", false)
}

func TestAdminRecipientAuthority(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, id := range []string{"actor", "peer"} {
		// Keep a second active admin so the real last-admin policy permits
		// the tested demotion.
		role := "admin"
		if err := st.CreateUserAndDevice(User{UserID: id, Username: id, Role: role, KdfSalt: "fixture", AuthPubkey: make([]byte, 32), IdentityPubkey: make([]byte, 32), EncKeyBundle: "fixture", CreatedAt: 1}, Device{DeviceID: id + "-device", UserID: id, CreatedAt: 1, LastSeenAt: 1}, nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.CreateSession("active", "actor", "actor-device", time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	check := func(name, userID, deviceID, hash string, want bool) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			got, err := st.CanAdminRecipientReceive(userID, deviceID, hash)
			if got != want || (want && err != nil) {
				t.Fatalf("admin allowed=%v err=%v want=%v", got, err, want)
			}
		})
	}
	check("session", "actor", "actor-device", "active", true)
	check("stored", "actor", "", "", true)
	check("missing", "missing", "", "", false)
	check("wrong-hash", "actor", "actor-device", "wrong", false)
	check("wrong-owner", "peer", "peer-device", "active", false)
	check("wrong-device", "actor", "peer-device", "active", false)
	if err := st.UpdateUserRole("actor", "member"); err != nil {
		t.Fatal(err)
	}
	check("demoted-session", "actor", "actor-device", "active", false)
	check("demoted-stored", "actor", "", "", false)
	if err := st.UpdateUserRole("actor", "admin"); err != nil {
		t.Fatal(err)
	}
	check("restored", "actor", "actor-device", "active", true)
	if _, err := st.DB.Exec("UPDATE sessions SET expires_at=1 WHERE token_hash='active'"); err != nil {
		t.Fatal(err)
	}
	check("expired", "actor", "actor-device", "active", false)
	if _, err := st.DB.Exec("UPDATE sessions SET expires_at=? WHERE token_hash='active'", time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	check("fresh", "actor", "actor-device", "active", true)
	if err := st.RevokeDevice("actor", "actor-device"); err != nil {
		t.Fatal(err)
	}
	check("revoked-device", "actor", "actor-device", "active", false)
	if err := st.DisableUser("actor"); err != nil {
		t.Fatal(err)
	}
	check("disabled-stored", "actor", "", "", false)
	if _, err := st.DB.Exec("ALTER TABLE users RENAME TO unavailable_users"); err != nil {
		t.Fatal(err)
	}
	check("store-error", "peer", "", "", false)
}

func TestDirectRecipientAuthority(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, id := range []string{"actor", "peer"} {
		// Keep a second active admin so the real last-admin policy permits
		// the tested demotion.
		role := "admin"
		if err := st.CreateUserAndDevice(User{UserID: id, Username: id, Role: role, KdfSalt: "fixture", AuthPubkey: make([]byte, 32), IdentityPubkey: make([]byte, 32), EncKeyBundle: "fixture", CreatedAt: 1}, Device{DeviceID: id + "-device", UserID: id, CreatedAt: 1, LastSeenAt: 1}, nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.CreateSession("active", "actor", "actor-device", time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	check := func(name, userID, deviceID, hash string, want bool) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			got, err := st.CanDirectRecipientReceive(userID, deviceID, hash)
			if got != want || (want && err != nil) {
				t.Fatalf("direct allowed=%v err=%v want=%v", got, err, want)
			}
		})
	}
	check("session", "actor", "actor-device", "active", true)
	check("stored", "actor", "", "", true)
	check("missing", "missing", "", "", false)
	check("wrong-hash", "actor", "actor-device", "wrong", false)
	check("wrong-owner", "peer", "peer-device", "active", false)
	check("wrong-device", "actor", "peer-device", "active", false)
	if err := st.UpdateUserRole("actor", "member"); err != nil {
		t.Fatal(err)
	}
	check("demoted-session", "actor", "actor-device", "active", true)
	check("demoted-stored", "actor", "", "", true)
	t.Run("unknown-audience", func(t *testing.T) {
		allowed, err := st.canQueuedRecipientReceive("", "actor", "actor-device", "active", 0)
		if allowed {
			t.Fatalf("unknown audience allowed: err=%v", err)
		}
	})
	t.Run("empty-channel-is-not-direct", func(t *testing.T) {
		allowed, err := st.CanChannelRecipientReceive("", "actor", "actor-device", "active")
		if allowed {
			t.Fatalf("empty channel allowed: err=%v", err)
		}
	})
	if _, err := st.DB.Exec("UPDATE sessions SET expires_at=1 WHERE token_hash='active'"); err != nil {
		t.Fatal(err)
	}
	check("expired", "actor", "actor-device", "active", false)
	if _, err := st.DB.Exec("UPDATE sessions SET expires_at=? WHERE token_hash='active'", time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	check("fresh", "actor", "actor-device", "active", true)
	if err := st.RevokeDevice("actor", "actor-device"); err != nil {
		t.Fatal(err)
	}
	check("revoked-device", "actor", "actor-device", "active", false)
	if err := st.DisableUser("actor"); err != nil {
		t.Fatal(err)
	}
	check("disabled-stored", "actor", "", "", false)
	if _, err := st.DB.Exec("ALTER TABLE users RENAME TO unavailable_users"); err != nil {
		t.Fatal(err)
	}
	check("store-error", "peer", "", "", false)
}

func TestVoiceRecipientAuthority(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, id := range []string{"actor", "peer"} {
		if err := st.CreateUserAndDevice(User{UserID: id, Username: id, Role: "member", KdfSalt: "fixture", AuthPubkey: make([]byte, 32), IdentityPubkey: make([]byte, 32), EncKeyBundle: "fixture", CreatedAt: 1}, Device{DeviceID: id + "-device", UserID: id, CreatedAt: 1, LastSeenAt: 1}, nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.CreateChannelWithACL(Channel{ChannelID: "voice", Name: "voice", Kind: "voice", CreatedBy: "peer", CreatedAt: 1, AllowedUsers: []string{"actor", "peer"}}); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateSession("active", "actor", "actor-device", time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	check := func(name, channelID, userID, deviceID, hash string, want bool) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			got, err := st.CanVoiceRecipientReceive(channelID, userID, deviceID, hash)
			if got != want || (want && err != nil) {
				t.Fatalf("voice allowed=%v err=%v want=%v", got, err, want)
			}
		})
	}
	check("active", "voice", "actor", "actor-device", "active", true)
	check("text", "general", "actor", "actor-device", "active", false)
	check("missing-channel", "missing", "actor", "actor-device", "active", false)
	check("wrong-owner", "voice", "peer", "peer-device", "active", false)
	check("wrong-device", "voice", "actor", "peer-device", "active", false)
	check("wrong-hash", "voice", "actor", "actor-device", "wrong", false)
	if _, err := st.UpdateUserPermissions("actor", map[string]bool{"can_use_voice": false}); err != nil {
		t.Fatal(err)
	}
	check("permission-denied", "voice", "actor", "actor-device", "active", false)
	if _, err := st.UpdateUserPermissions("actor", map[string]bool{"can_use_voice": true}); err != nil {
		t.Fatal(err)
	}
	check("permission-restored", "voice", "actor", "actor-device", "active", true)
	if err := st.UpdateChannel("voice", "voice", []string{"peer"}); err != nil {
		t.Fatal(err)
	}
	check("acl-denied", "voice", "actor", "actor-device", "active", false)
	if err := st.UpdateChannel("voice", "voice", []string{"actor", "peer"}); err != nil {
		t.Fatal(err)
	}
	check("acl-restored", "voice", "actor", "actor-device", "active", true)
	if _, err := st.DB.Exec("UPDATE sessions SET expires_at=1 WHERE token_hash='active'"); err != nil {
		t.Fatal(err)
	}
	check("expired", "voice", "actor", "actor-device", "active", false)
	if _, err := st.DB.Exec("UPDATE sessions SET expires_at=? WHERE token_hash='active'", time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	if err := st.RevokeDevice("actor", "actor-device"); err != nil {
		t.Fatal(err)
	}
	check("revoked-device", "voice", "actor", "actor-device", "active", false)
}

func TestSFUTrackMetadataSourceAuthority(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, id := range []string{"actor", "peer"} {
		if err := st.CreateUserAndDevice(User{UserID: id, Username: id, Role: "member", KdfSalt: "fixture", AuthPubkey: make([]byte, 32), IdentityPubkey: make([]byte, 32), EncKeyBundle: "fixture", CreatedAt: 1}, Device{DeviceID: id + "-device", UserID: id, CreatedAt: 1, LastSeenAt: 1}, nil); err != nil {
			t.Fatal(err)
		}
		if err := st.CreateSession(id+"-hash", id, id+"-device", time.Now().Add(time.Hour).Unix()); err != nil {
			t.Fatal(err)
		}
	}
	for _, kind := range []string{"voice", "text", "dm"} {
		if err := st.CreateChannelWithACL(Channel{ChannelID: kind, Name: kind, Kind: kind, CreatedBy: "peer", CreatedAt: 1, AllowedUsers: []string{"actor", "peer"}}); err != nil {
			t.Fatal(err)
		}
	}
	recipient := SFUPrincipal{UserID: "actor", DeviceID: "actor-device", SessionHash: "actor-hash"}
	source := SFUPrincipal{UserID: "peer", DeviceID: "peer-device", SessionHash: "peer-hash"}
	check := func(name, channel string, r, p SFUPrincipal, want bool) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			got, err := st.CanSFUTrackMetadataReceive(channel, r, p)
			if got != want || (want && err != nil) {
				t.Fatalf("allowed=%v err=%v want=%v", got, err, want)
			}
		})
	}
	check("voice", "voice", recipient, source, true)
	check("text", "text", recipient, source, true)
	check("dm", "dm", recipient, source, false)
	check("missing-channel", "missing", recipient, source, false)
	check("wrong-source-device", "voice", recipient, SFUPrincipal{"peer", "actor-device", "peer-hash"}, false)
	check("wrong-source-owner", "voice", recipient, SFUPrincipal{"actor", "peer-device", "peer-hash"}, false)
	check("wrong-recipient-hash", "voice", SFUPrincipal{"actor", "actor-device", "peer-hash"}, source, false)
	check("trusted-source", "voice", recipient, SFUPrincipal{"peer", "peer-device", ""}, true)
	check("missing-trusted-source", "voice", recipient, SFUPrincipal{"missing", "missing", ""}, false)
	if err := st.UpdateChannel("voice", "voice", []string{"actor"}); err != nil {
		t.Fatal(err)
	}
	check("source-acl-denied", "voice", recipient, source, false)
	if err := st.UpdateChannel("voice", "voice", []string{"peer"}); err != nil {
		t.Fatal(err)
	}
	check("recipient-acl-denied", "voice", recipient, source, false)
	if err := st.UpdateChannel("voice", "voice", []string{"actor", "peer"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateUserPermissions("peer", map[string]bool{"can_use_voice": false}); err != nil {
		t.Fatal(err)
	}
	check("source-permission-denied", "voice", recipient, source, false)
	if _, err := st.UpdateUserPermissions("peer", map[string]bool{"can_use_voice": true}); err != nil {
		t.Fatal(err)
	}
	check("restored", "voice", recipient, source, true)
	if _, err := st.DB.Exec("UPDATE sessions SET expires_at=1 WHERE token_hash='peer-hash'"); err != nil {
		t.Fatal(err)
	}
	check("source-expired", "voice", recipient, source, false)
	if err := st.CreateSession("replacement", "peer", "peer-device", time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	check("old-source-not-promoted", "voice", recipient, source, false)
	source.SessionHash = "replacement"
	check("fresh-source", "voice", recipient, source, true)
	if err := st.RevokeDevice("peer", "peer-device"); err != nil {
		t.Fatal(err)
	}
	check("revoked-source", "voice", recipient, source, false)
	if _, err := st.DB.Exec("ALTER TABLE users RENAME TO unavailable_users"); err != nil {
		t.Fatal(err)
	}
	check("storage-error", "voice", recipient, source, false)
}

func TestAuthorizeSFURoomSnapshot(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.CreateUserAndDevice(User{UserID: "actor", Username: "actor", Role: "member", KdfSalt: "fixture", AuthPubkey: make([]byte, 32), IdentityPubkey: make([]byte, 32), EncKeyBundle: "fixture", CreatedAt: 1}, Device{DeviceID: "device", UserID: "actor", CreatedAt: 1, LastSeenAt: 1}, nil); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateSession("active", "actor", "device", time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"voice", "text", "dm"} {
		if err := st.CreateChannelWithACL(Channel{ChannelID: kind, Name: kind, Kind: kind, MaxParticipants: 4, CreatedBy: "actor", CreatedAt: 1, AllowedUsers: []string{"actor"}}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(name, channel, user, device, hash string, want bool, cap int) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			ch, ok, err := st.AuthorizeSFURoom(channel, user, device, hash)
			if ok != want || (want && (err != nil || ch.ChannelID != channel || ch.Kind != channel || ch.MaxParticipants != cap || len(ch.AllowedUsers) != 1 || ch.AllowedUsers[0] != "actor")) || (!want && ch.ChannelID != "") {
				t.Fatalf("unexpected admission result ok=%v channel=%+v err=%v", ok, ch, err)
			}
		})
	}
	check("voice", "voice", "actor", "device", "active", true, 4)
	check("text", "text", "actor", "device", "active", true, 4)
	check("dm", "dm", "actor", "device", "active", false, 0)
	check("unknown-channel", "missing", "actor", "device", "active", false, 0)
	check("wrong-session", "voice", "actor", "device", "wrong", false, 0)
	check("trusted", "voice", "actor", "device", "", true, 4)
	check("unknown-trusted-user", "voice", "unknown", "device", "", false, 0)
	if _, err := st.DB.Exec("UPDATE channels SET max_participants=3 WHERE channel_id='voice'"); err != nil {
		t.Fatal(err)
	}
	check("updated-limit", "voice", "actor", "device", "active", true, 3)
	if _, err := st.UpdateUserPermissions("actor", map[string]bool{"can_use_voice": false}); err != nil {
		t.Fatal(err)
	}
	check("permission", "voice", "actor", "device", "active", false, 0)
	if _, err := st.UpdateUserPermissions("actor", map[string]bool{"can_use_voice": true}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec("UPDATE channels SET allowed_users='not-json' WHERE channel_id='voice'"); err != nil {
		t.Fatal(err)
	}
	check("malformed-acl", "voice", "actor", "device", "active", false, 0)
}

func TestWithSFURoomAuthorityReservesStoreConnection(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	const user, device, hash, channel = "actor", "device", "active", "voice"
	if err := st.CreateUserAndDevice(User{UserID: user, Username: user, Role: "member", KdfSalt: "fixture", AuthPubkey: make([]byte, 32), IdentityPubkey: make([]byte, 32), EncKeyBundle: "fixture", CreatedAt: 1}, Device{DeviceID: device, UserID: user, CreatedAt: 1, LastSeenAt: 1}, nil); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateSession(hash, user, device, time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateChannelWithACL(Channel{ChannelID: channel, Name: channel, Kind: "voice", MaxParticipants: 4, CreatedBy: user, CreatedAt: 1, AllowedUsers: []string{user}}); err != nil {
		t.Fatal(err)
	}
	entered, writerDone := make(chan struct{}), make(chan error, 1)
	go func() {
		<-entered
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		_, err := st.DB.ExecContext(ctx, "DELETE FROM sessions WHERE token_hash=?", hash)
		writerDone <- err
	}()
	calls := 0
	ok, err := st.WithSFURoomAuthority(channel, user, device, hash, func(ch Channel) bool {
		calls++
		if ch.ChannelID != channel || ch.MaxParticipants != 4 {
			t.Error("wrong admission parameters")
		}
		close(entered)
		select {
		case err := <-writerDone:
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("writer interleaved with publication: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Error("writer did not finish")
		}
		return true
	})
	if err != nil || !ok || calls != 1 {
		t.Fatalf("authorized callback count=%d allowed=%v err=%v", calls, ok, err)
	}
	// Connection must be released, including when a callback rejects.
	ok, err = st.WithSFURoomAuthority(channel, user, device, hash, func(Channel) bool { calls++; return false })
	if err != nil || ok || calls != 2 {
		t.Fatalf("callback rejection count=%d allowed=%v err=%v", calls, ok, err)
	}
	if _, err := st.DB.Exec("DELETE FROM sessions WHERE token_hash=?", hash); err != nil {
		t.Fatal(err)
	}
	never := func(Channel) bool { t.Error("unauthorized callback ran"); return true }
	if ok, err := st.WithSFURoomAuthority(channel, user, device, hash, never); ok || err == nil {
		t.Fatalf("revoked session allowed=%v err=%v", ok, err)
	}
	if ok, err := st.WithSFURoomAuthority(channel, user, device, "", nil); ok || err == nil {
		t.Fatalf("nil callback allowed=%v err=%v", ok, err)
	}
	st.DB.SetMaxOpenConns(2)
	if ok, err := st.WithSFURoomAuthority(channel, user, device, "", never); ok || err == nil {
		t.Fatalf("unsupported pool allowed=%v err=%v", ok, err)
	}
	st.DB.SetMaxOpenConns(1)
	if ok, err := st.WithSFURoomAuthority(channel, user, device, "", func(Channel) bool { return true }); !ok || err != nil {
		t.Fatalf("trusted callback allowed=%v err=%v", ok, err)
	}
}

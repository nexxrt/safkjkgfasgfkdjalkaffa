package ws

import (
	"log/slog"
	"testing"
	"time"

	"hypercord/server/internal/store"
)

func TestRegisterRejectsInvalidSessionAuthority(t *testing.T) {
	for _, tc := range []struct {
		name, token, user, device, change string
		noStore, closedStore              bool
	}{
		{name: "unknown token", token: "missing", user: "a", device: "a-1"},
		{name: "wrong user", token: "active", user: "b", device: "a-1"},
		{name: "wrong device", token: "active", user: "a", device: "a-2"},
		{name: "expired", token: "active", user: "a", device: "a-1", change: "UPDATE sessions SET expires_at = 1"},
		{name: "disabled user", token: "active", user: "a", device: "a-1", change: "UPDATE users SET disabled = 1"},
		{name: "revoked device", token: "active", user: "a", device: "a-1", change: "UPDATE devices SET revoked = 1"},
		{name: "missing store", token: "active", user: "a", device: "a-1", noStore: true},
		{name: "closed store", token: "active", user: "a", device: "a-1", closedStore: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var st *store.Store
			if !tc.noStore {
				var err error
				st, err = store.Open(t.TempDir())
				if err != nil {
					t.Fatal(err)
				}
				defer st.Close()
				if err := st.CreateUserAndDevice(store.User{
					UserID: "a", Username: "a", Role: "member", KdfSalt: "test",
					AuthPubkey: make([]byte, 32), IdentityPubkey: make([]byte, 32),
					EncKeyBundle: "fixture", CreatedAt: 1,
				}, store.Device{DeviceID: "a-1", UserID: "a", CreatedAt: 1, LastSeenAt: 1}, nil); err != nil {
					t.Fatal(err)
				}
				if err := st.CreateSession("active", "a", "a-1", time.Now().Add(time.Hour).Unix()); err != nil {
					t.Fatal(err)
				}
				if tc.change != "" {
					if _, err := st.DB.Exec(tc.change); err != nil {
						t.Fatal(err)
					}
				}
				if tc.closedStore {
					if err := st.Close(); err != nil {
						t.Fatal(err)
					}
				}
			}
			hub := NewHub(st, slog.Default())
			client := &Client{UserID: tc.user, DeviceID: tc.device, Role: "member", sessionTokenHash: tc.token, Send: make(chan outboundFrame, 1)}
			if hub.register(client, nil) {
				t.Fatal("invalid authority registered")
			}
			if len(hub.OnlineDeviceIDs()) != 0 {
				t.Fatal("invalid client published")
			}
		})
	}
}

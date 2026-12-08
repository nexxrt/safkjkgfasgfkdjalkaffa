package store

import (
	"testing"
)

func TestRevokeDeviceSessionsForSession(t *testing.T) {
	const now int64 = 100
	for _, tc := range []struct {
		name, token, user, device, change string
		want                              int64
		wantError                         bool
	}{
		{name: "active device wide", token: "first", user: "a", device: "a-1", want: 2},
		{name: "expiry boundary matches ValidateSession", token: "first", user: "a", device: "a-1", change: "UPDATE sessions SET expires_at = 100 WHERE token_hash = 'first'", want: 2},
		{name: "missing token", token: "missing", user: "a", device: "a-1"},
		{name: "expired token", token: "first", user: "a", device: "a-1", change: "UPDATE sessions SET expires_at = 99 WHERE token_hash = 'first'"},
		{name: "wrong user", token: "first", user: "b", device: "a-1"},
		{name: "wrong device", token: "first", user: "a", device: "a-2"},
		{name: "disabled user", token: "first", user: "a", device: "a-1", change: "UPDATE users SET disabled = 1 WHERE user_id = 'a'"},
		{name: "revoked device", token: "first", user: "a", device: "a-1", change: "UPDATE devices SET revoked = 1 WHERE device_id = 'a-1'"},
		{name: "delete failure rolls back", token: "first", user: "a", device: "a-1", change: "CREATE TRIGGER reject_second_delete BEFORE DELETE ON sessions WHEN OLD.token_hash = 'second' BEGIN SELECT RAISE(FAIL, 'test delete failure'); END", wantError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, err := Open(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			for _, id := range []string{"a", "b"} {
				if err := st.CreateUserAndDevice(User{
					UserID: id, Username: id, Role: "member", KdfSalt: "test",
					AuthPubkey: make([]byte, 32), IdentityPubkey: make([]byte, 32),
					EncKeyBundle: "fixture", CreatedAt: 1,
				}, Device{DeviceID: id + "-1", UserID: id, CreatedAt: 1, LastSeenAt: 1}, nil); err != nil {
					t.Fatal(err)
				}
			}
			if err := st.UpsertDevice(Device{DeviceID: "a-2", UserID: "a", CreatedAt: 1, LastSeenAt: 1}); err != nil {
				t.Fatal(err)
			}
			for _, row := range []struct{ token, user, device string }{
				{"first", "a", "a-1"}, {"second", "a", "a-1"}, {"other-device", "a", "a-2"}, {"other-user", "b", "b-1"},
			} {
				if err := st.CreateSession(row.token, row.user, row.device, now+10); err != nil {
					t.Fatal(err)
				}
			}
			if tc.change != "" {
				if _, err := st.DB.Exec(tc.change); err != nil {
					t.Fatal(err)
				}
			}
			got, err := st.RevokeDeviceSessionsForSession(tc.token, tc.user, tc.device, now)
			if int64(len(got)) != tc.want || (err != nil) != tc.wantError {
				t.Fatalf("revoked=%d error=%v; want count=%d error=%v", len(got), err, tc.want, tc.wantError)
			}
			if tc.want == 2 {
				for _, hash := range []string{"first", "second"} {
					if _, ok := got[hash]; !ok {
						t.Errorf("missing committed hash %s", hash)
					}
				}
			} else if got != nil {
				t.Fatal("rejected or rolled-back transaction returned a revocation set")
			}
			// Inspect persisted rows rather than ValidateSession: a disabled
			// user or expired credential must not hide an unintended deletion.
			for _, token := range []string{"first", "second", "other-device", "other-user"} {
				var count int
				if err := st.DB.QueryRow("SELECT COUNT(*) FROM sessions WHERE token_hash = ?", token).Scan(&count); err != nil {
					t.Fatal(err)
				}
				want := 1
				if tc.want == 2 && (token == "first" || token == "second") {
					want = 0
				}
				if count != want {
					t.Errorf("token %s persisted rows=%d; want %d", token, count, want)
				}
			}
		})
	}
}

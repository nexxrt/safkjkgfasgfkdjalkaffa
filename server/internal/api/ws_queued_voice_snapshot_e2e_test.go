package api

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"hypercord/server/internal/store"
)

func TestQueuedVoiceSnapshotAuthority(t *testing.T) {
	for _, change := range []string{"unchanged", "acl", "role", "grant", "deleted", "kind", "malformed_acl", "permission", "disabled", "expiry", "device", "logout", "binding", "storage_error", "empty", "all_revoked", "empty_logout"} {
		t.Run(change, func(t *testing.T) {
			srv, router := newTestServer(t, 5)
			role := "member"
			if change == "role" {
				role = "admin"
			}
			token := createTestSession(t, srv, "snapshot-recipient", role)
			peerToken := createTestSession(t, srv, "snapshot-peer", "admin")
			otherToken := createTestSession(t, srv, "snapshot-other", "member")
			actor, err := srv.store.GetUserByUsername("snapshot-recipient")
			if err != nil {
				t.Fatal(err)
			}
			peer, err := srv.store.GetUserByUsername("snapshot-peer")
			if err != nil {
				t.Fatal(err)
			}
			other, err := srv.store.GetUserByUsername("snapshot-other")
			if err != nil {
				t.Fatal(err)
			}
			const restricted, public = "snapshot-private", "snapshot-public"
			acl := []string{peer.UserID, actor.UserID}
			if change == "role" || change == "grant" {
				acl = []string{peer.UserID}
			}
			if err := srv.store.CreateChannelWithACL(store.Channel{ChannelID: restricted, Name: restricted, Kind: "voice", CreatedBy: peer.UserID, CreatedAt: 1, AllowedUsers: acl}); err != nil {
				t.Fatal(err)
			}
			if err := srv.store.CreateChannelWithACL(store.Channel{ChannelID: public, Name: public, Kind: "voice", CreatedBy: other.UserID, CreatedAt: 1}); err != nil {
				t.Fatal(err)
			}
			peerDevice, peerCtx, peerConn, releasePeer := openPausedRecipientSocket(t, srv, router, "/api/ws-ticket", peerToken)
			releasePeer()
			otherDevice, _, otherConn, releaseOther := openPausedRecipientSocket(t, srv, router, "/api/ws-ticket", otherToken)
			releaseOther()
			if change != "empty" && change != "empty_logout" {
				sendWSEvent(t, peerConn, "voice.join", map[string]any{"channel_id": restricted})
				for {
					p := readWSEvent(t, peerConn, "voice.room_update", 3*time.Second)
					if p["channel_id"] == restricted {
						break
					}
				}
				sendWSEvent(t, otherConn, "voice.join", map[string]any{"channel_id": public})
				for {
					p := readWSEvent(t, otherConn, "voice.room_update", 3*time.Second)
					if p["channel_id"] == public {
						break
					}
				}
			}

			device, ctx, conn, release := openPausedRecipientSocketAt(t, srv, router, "/api/ws-ticket", token, true)
			// The production reader starts only after the initial snapshot has
			// been queued. Observe an actual recipient-to-peer signal before
			// changing authority, while the initial writer is paused.
			sendWSEvent(t, conn, "signal", map[string]any{"to_device_id": peerDevice, "call_id": "snapshot-probe", "seq": 1, "blob": "fixture", "nonce": "fixture"})
			for {
				_, raw, err := peerConn.Read(peerCtx)
				if err != nil {
					t.Fatal(err)
				}
				var env struct {
					Type    string         `json:"t"`
					Payload map[string]any `json:"payload"`
				}
				if err := json.Unmarshal(raw, &env); err != nil {
					t.Fatal(err)
				}
				if env.Type == "signal" && env.Payload["call_id"] == "snapshot-probe" {
					if env.Payload["from_device_id"] != device {
						t.Fatalf("unexpected probe sender: %+v", env.Payload)
					}
					break
				}
			}

			switch change {
			case "acl":
				err = srv.store.UpdateChannel(restricted, restricted, []string{peer.UserID})
			case "all_revoked":
				if err := srv.store.UpdateChannel(restricted, restricted, []string{peer.UserID}); err != nil {
					t.Fatal(err)
				}
				err = srv.store.UpdateChannel(public, public, []string{other.UserID})
			case "role":
				err = srv.store.UpdateUserRole(actor.UserID, "member")
			case "grant":
				err = srv.store.UpdateChannel(restricted, restricted, []string{peer.UserID, actor.UserID})
			case "deleted":
				err = srv.store.DeleteChannel(restricted)
			case "kind":
				_, err = srv.store.DB.Exec("UPDATE channels SET kind='text' WHERE channel_id=?", restricted)
			case "malformed_acl":
				_, err = srv.store.DB.Exec("UPDATE channels SET allowed_users='not-json' WHERE channel_id=?", restricted)
			case "permission":
				_, err = srv.store.UpdateUserPermissions(actor.UserID, map[string]bool{"can_use_voice": false})
			case "disabled":
				err = srv.store.DisableUser(actor.UserID)
			case "expiry":
				_, err = srv.store.DB.Exec("UPDATE sessions SET expires_at=1 WHERE user_id=?", actor.UserID)
			case "device":
				err = srv.store.RevokeDevice(actor.UserID, device)
			case "logout", "empty_logout":
				_, err = srv.store.DB.Exec("DELETE FROM sessions WHERE user_id=?", actor.UserID)
			case "binding":
				_, err = srv.store.DB.Exec("UPDATE sessions SET user_id=? WHERE user_id=?", peer.UserID, actor.UserID)
			case "storage_error":
				_, err = srv.store.DB.Exec("ALTER TABLE channels RENAME TO unavailable_channels")
			}
			if err != nil {
				t.Fatal(err)
			}
			srv.hub.SendToDevice(device, "fixture.after", nil)
			release()
			var got []string
			count := 0
			for {
				_, raw, err := conn.Read(ctx)
				if err != nil {
					t.Fatal(err)
				}
				var env struct {
					Type    string          `json:"t"`
					TS      int64           `json:"ts"`
					Payload json.RawMessage `json:"payload"`
				}
				if err := json.Unmarshal(raw, &env); err != nil {
					t.Fatal(err)
				}
				if env.Type == "fixture.after" {
					break
				}
				if env.Type != "voice.snapshot" {
					continue
				}
				count++
				var payload struct {
					Rooms []struct {
						ChannelID    string `json:"channel_id"`
						Participants []struct {
							UserID   string `json:"user_id"`
							DeviceID string `json:"device_id"`
						} `json:"participants"`
					} `json:"rooms"`
				}
				if err := json.Unmarshal(env.Payload, &payload); err != nil || payload.Rooms == nil || env.TS <= 0 {
					t.Fatalf("invalid snapshot: %s (%v)", raw, err)
				}
				for _, room := range payload.Rooms {
					got = append(got, room.ChannelID)
					wantUser, wantDevice := other.UserID, otherDevice
					if room.ChannelID == restricted {
						wantUser, wantDevice = peer.UserID, peerDevice
					}
					if len(room.Participants) != 1 || room.Participants[0].UserID != wantUser || room.Participants[0].DeviceID != wantDevice {
						t.Errorf("unexpected roster: %+v", room)
					}
				}
			}
			wantCount := 1
			want := []string{public}
			switch change {
			case "unchanged", "permission":
				want = []string{restricted, public}
			case "empty", "all_revoked":
				want = nil
			case "disabled", "expiry", "device", "logout", "binding", "storage_error", "empty_logout":
				wantCount, want = 0, nil
			}
			if count != wantCount || !slices.Equal(got, want) {
				t.Errorf("snapshot count=%d rooms=%v want count=%d rooms=%v", count, got, wantCount, want)
			}
		})
	}
}

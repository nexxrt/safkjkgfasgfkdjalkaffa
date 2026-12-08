package ws

import (
	"encoding/json"
	"runtime"
	"strings"
	"testing"
	"time"

	"hypercord/server/internal/store"
)

// Holding the roster lock lets an administrator commit a change after the
// join is already waiting to publish. Inspect the blocked goroutine only to
// establish the ordering, not as the behavioral assertion.
func TestVoiceJoinAuthorityAtPublication(t *testing.T) {
	for _, change := range []string{"acl", "permission", "deleted"} {
		t.Run(change, func(t *testing.T) {
			h, st, admin, user, _ := setupHubWithUsersAndChannels(t)
			t.Cleanup(h.CloseSFU)
			const room, device, session = "voice-admission-order", "dev-bob", "voice-admission-order-session"
			if err := st.CreateChannelWithACL(store.Channel{ChannelID: room, Name: room, Kind: "voice", CreatedBy: admin, CreatedAt: 1, AllowedUsers: []string{user}}); err != nil {
				t.Fatal(err)
			}
			if err := st.CreateSession(session, user, device, time.Now().Add(time.Hour).Unix()); err != nil {
				t.Fatal(err)
			}
			c := &Client{UserID: user, DeviceID: device, Role: "member", sessionTokenHash: session, Send: make(chan outboundFrame, 32)}
			h.mu.Lock()
			h.clients[device] = c
			locked := true
			done := make(chan struct{})
			defer func() {
				if locked {
					h.mu.Unlock()
				}
				select {
				case <-done:
				case <-time.After(5 * time.Second):
					t.Error("join did not finish")
				}
			}()
			go func() {
				defer close(done)
				h.handleVoiceJoin(c, room, false, false, false, false, true)
			}()
			deadline := time.NewTimer(5 * time.Second)
			defer deadline.Stop()
			tick := time.NewTicker(5 * time.Millisecond)
			defer tick.Stop()
			stack := make([]byte, 65536)
			for {
				n := runtime.Stack(stack, true)
				if n == len(stack) {
					stack = make([]byte, len(stack)*2)
					continue
				}
				waiting := false
				for _, g := range strings.Split(string(stack[:n]), "\n\n") {
					if strings.Contains(g, "\nsync.(*RWMutex).Lock(") &&
						strings.Contains(g, "\nhypercord/server/internal/ws.(*Hub).handleVoiceJoin(") &&
						strings.Contains(g, "TestVoiceJoinAuthorityAtPublication.func") {
						waiting = true
						break
					}
				}
				if waiting {
					break
				}
				select {
				case <-done:
					t.Fatal("join returned before reaching the roster lock")
				case <-deadline.C:
					t.Fatal("join did not reach the roster lock")
				case <-tick.C:
				}
			}
			var wantError string
			switch change {
			case "acl":
				if err := st.UpdateChannel(room, room, []string{admin}); err != nil {
					t.Fatal(err)
				}
				wantError = "channel access denied"
			case "permission":
				if _, err := st.UpdateUserPermissions(user, map[string]bool{"can_use_voice": false}); err != nil {
					t.Fatal(err)
				}
				wantError = "voice permission denied"
			case "deleted":
				if err := st.DeleteChannel(room); err != nil {
					t.Fatal(err)
				}
				wantError = "voice channel not found"
			}
			h.mu.Unlock()
			locked = false
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("join did not finish after revocation")
			}
			h.mu.RLock()
			member := h.voiceRooms[room][device]
			current := h.voiceDeviceRoom[device]
			h.mu.RUnlock()
			if member != nil || current != "" {
				t.Fatal("voice join published after committed revocation")
			}
			count := 0
			for _, ev := range drainClientEvents(c) {
				if ev.Type != "voice.error" {
					continue
				}
				count++
				var payload map[string]any
				if err := json.Unmarshal(ev.Payload, &payload); err != nil || payload["channel_id"] != room || payload["error"] != wantError {
					t.Fatalf("unexpected denial: %s", ev.Payload)
				}
			}
			if count != 1 {
				t.Fatalf("denial count=%d", count)
			}
		})
	}
}

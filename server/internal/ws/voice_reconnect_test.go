package ws

import (
	"encoding/json"
	"log/slog"
	"testing"

	"github.com/pion/webrtc/v4"

	"hypercord/server/internal/store"
)

func drainClientEvents(c *Client) []Envelope {
	var out []Envelope
	for {
		select {
		case raw, ok := <-c.Send:
			if !ok {
				return out
			}
			var env Envelope
			if err := json.Unmarshal(raw.payload, &env); err == nil {
				out = append(out, env)
			}
		default:
			return out
		}
	}
}

func openVoiceTestHub(t *testing.T) (*Hub, *store.Store) {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.CreateChannel(store.Channel{
		ChannelID: "voice-1",
		Name:      "Голосовая",
		Kind:      "voice",
		CreatedBy: "u1",
		CreatedAt: 1,
	}); err != nil {
		t.Fatal(err)
	}
	return NewHub(st, slog.Default()), st
}

func TestUnregisterReplacedClientDoesNotEvictSFUOrVoiceRoom(t *testing.T) {
	hub, _ := openVoiceTestHub(t)
	oldClient := &Client{UserID: "u1", DeviceID: "dev-1", Role: "member", Send: make(chan outboundFrame, 32)}
	newClient := &Client{UserID: "u1", DeviceID: "dev-1", Role: "member", Send: make(chan outboundFrame, 32)}

	hub.mu.Lock()
	hub.clients["dev-1"] = oldClient
	hub.mu.Unlock()

	// Join voice room & SFU on dev-1
	hub.handleVoiceJoin(oldClient, "voice-1", false, false, false, false, true)

	pc, err := webrtc.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	if _, err := pc.AddTransceiverFromKind(webrtc.RTPCodecTypeAudio, webrtc.RTPTransceiverInit{
		Direction: webrtc.RTPTransceiverDirectionSendrecv,
	}); err != nil {
		t.Fatal(err)
	}
	offer, err := pc.CreateOffer(nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := pc.SetLocalDescription(offer); err != nil {
		t.Fatal(err)
	}
	if _, _, err := hub.sfu.Join("room_voice-1", "u1", "dev-1", offer.SDP); err != nil {
		t.Fatalf("sfu join failed: %v", err)
	}
	defer hub.sfu.RemoveDevice("dev-1")

	// Simulate reconnect replacing oldClient with newClient before oldClient.unregister runs
	hub.mu.Lock()
	hub.clients["dev-1"] = newClient
	hub.mu.Unlock()

	// Unregistering the superseded oldClient MUST NOT tear down voice room or SFU session!
	hub.unregister(oldClient)

	if stats := hub.sfu.RoomStats(); stats["room_voice-1"] != 1 {
		t.Fatalf("expected SFU peer to remain intact after superseded client unregister, got %v", stats)
	}
	rooms := hub.VoiceRoomsSnapshotForUser("u1", "member")
	if len(rooms) != 1 || rooms[0].ChannelID != "voice-1" || len(rooms[0].Participants) != 1 || rooms[0].Participants[0].DeviceID != "dev-1" {
		t.Fatalf("expected voice room participant to remain intact after superseded client unregister, got %+v", rooms)
	}
	if !rooms[0].Participants[0].MediaE2EE {
		t.Fatalf("expected MediaE2EE=true to be preserved on voice participant, got %+v", rooms[0].Participants[0])
	}

	// Unregistering the CURRENT client DOES clean up both voice room and SFU.
	hub.unregister(newClient)
	if stats := hub.sfu.RoomStats(); len(stats) != 0 {
		t.Fatalf("expected SFU room to be empty after active client unregister, got %v", stats)
	}
	if rooms := hub.VoiceRoomsSnapshotForUser("u1", "member"); len(rooms) != 0 {
		t.Fatalf("expected voice room to be empty after active client unregister, got %+v", rooms)
	}
}

func TestSFUOfferMissingPeerEmitsRejoinRequired(t *testing.T) {
	hub, _, _, member, _ := setupHubWithUsersAndChannels(t)
	t.Cleanup(hub.CloseSFU)
	client := &Client{UserID: member, DeviceID: "dev-bob", Role: "member", Send: make(chan outboundFrame, 16)}
	hub.mu.Lock()
	hub.clients[client.DeviceID] = client
	hub.mu.Unlock()
	defer hub.unregister(client)

	payload, _ := json.Marshal(map[string]any{
		"room_id": "room_general",
		"sdp":     "v=0",
	})
	hub.handleMessage(client, Envelope{
		Type:    "sfu.offer",
		Payload: payload,
	})

	events := drainClientEvents(client)
	foundRejoin := false
	for _, ev := range events {
		if ev.Type == "sfu.rejoin_required" {
			var p map[string]any
			_ = json.Unmarshal(ev.Payload, &p)
			if p["room_id"] == "room_general" && p["reason"] == "peer_missing" {
				foundRejoin = true
			}
		}
		if ev.Type == "sfu.error" {
			t.Fatalf("expected sfu.rejoin_required instead of dead-end sfu.error: %+v", ev)
		}
	}
	if !foundRejoin {
		t.Fatalf("expected sfu.rejoin_required event for missing SFU peer, got %+v", events)
	}
}

func TestVoiceJoinEvictsPriorDeviceOfSameUser(t *testing.T) {
	hub, _ := openVoiceTestHub(t)
	dev1 := &Client{UserID: "u1", DeviceID: "dev-1", Role: "member", Send: make(chan outboundFrame, 32)}
	dev2 := &Client{UserID: "u1", DeviceID: "dev-2", Role: "member", Send: make(chan outboundFrame, 32)}

	hub.mu.Lock()
	hub.clients["dev-1"] = dev1
	hub.clients["dev-2"] = dev2
	hub.mu.Unlock()
	defer hub.unregister(dev1)
	defer hub.unregister(dev2)

	hub.handleVoiceJoin(dev1, "voice-1", false, false, false, false, false)
	_ = drainClientEvents(dev1)

	// Joining on dev-2 with the same userID MUST evict dev-1 cleanly!
	hub.handleVoiceJoin(dev2, "voice-1", false, false, false, false, true)

	rooms := hub.VoiceRoomsSnapshotForUser("u1", "member")
	if len(rooms) != 1 || len(rooms[0].Participants) != 1 || rooms[0].Participants[0].DeviceID != "dev-2" {
		t.Fatalf("expected only dev-2 in voice-1 after same-user eviction, got %+v", rooms)
	}

	ev1 := drainClientEvents(dev1)
	foundEvicted := false
	for _, ev := range ev1 {
		if ev.Type == "voice.evicted" {
			var p map[string]any
			_ = json.Unmarshal(ev.Payload, &p)
			if p["reason"] == "connected_elsewhere" && p["channel_id"] == "voice-1" {
				foundEvicted = true
			}
		}
	}
	if !foundEvicted {
		t.Fatalf("expected voice.evicted (connected_elsewhere) on dev-1, got %+v", ev1)
	}
}

func TestCallClaimedRelaysOnlyToOtherDevicesOfSameUser(t *testing.T) {
	hub, _ := openVoiceTestHub(t)
	u1Dev1 := &Client{UserID: "u1", DeviceID: "dev-1", Role: "member", Send: make(chan outboundFrame, 16)}
	u1Dev2 := &Client{UserID: "u1", DeviceID: "dev-2", Role: "member", Send: make(chan outboundFrame, 16)}
	u2Dev3 := &Client{UserID: "u2", DeviceID: "dev-3", Role: "member", Send: make(chan outboundFrame, 16)}

	hub.mu.Lock()
	hub.clients["dev-1"] = u1Dev1
	hub.clients["dev-2"] = u1Dev2
	hub.clients["dev-3"] = u2Dev3
	hub.mu.Unlock()
	defer hub.unregister(u1Dev1)
	defer hub.unregister(u1Dev2)
	defer hub.unregister(u2Dev3)

	payload, _ := json.Marshal(map[string]any{"call_id": "call-abc-123"})
	hub.handleMessage(u1Dev1, Envelope{Type: "call.claimed", Payload: payload})

	evDev2 := drainClientEvents(u1Dev2)
	foundClaimed := false
	for _, ev := range evDev2 {
		if ev.Type == "call.claimed" {
			var p map[string]any
			_ = json.Unmarshal(ev.Payload, &p)
			if p["call_id"] == "call-abc-123" && p["by_device_id"] == "dev-1" {
				foundClaimed = true
			}
		}
	}
	if !foundClaimed {
		t.Fatalf("expected call.claimed on u1Dev2, got %+v", evDev2)
	}
	if evDev1 := drainClientEvents(u1Dev1); len(evDev1) != 0 {
		t.Fatalf("sender device should not receive own call.claimed: %+v", evDev1)
	}
	if evDev3 := drainClientEvents(u2Dev3); len(evDev3) != 0 {
		t.Fatalf("other user must not receive call.claimed: %+v", evDev3)
	}
}

func TestVoiceKeyRequestRelaysStrictlyWithinVoiceChannel(t *testing.T) {
	hub, _ := openVoiceTestHub(t)
	leader := &Client{UserID: "u1", DeviceID: "dev-a", Role: "member", Send: make(chan outboundFrame, 32)}
	joiner := &Client{UserID: "u2", DeviceID: "dev-b", Role: "member", Send: make(chan outboundFrame, 32)}
	outsider := &Client{UserID: "u3", DeviceID: "dev-c", Role: "member", Send: make(chan outboundFrame, 32)}

	hub.mu.Lock()
	hub.clients["dev-a"] = leader
	hub.clients["dev-b"] = joiner
	hub.clients["dev-c"] = outsider
	hub.mu.Unlock()
	defer hub.unregister(leader)
	defer hub.unregister(joiner)
	defer hub.unregister(outsider)

	hub.handleVoiceJoin(leader, "voice-1", false, false, false, false, true)
	hub.handleVoiceJoin(joiner, "voice-1", false, false, false, false, true)
	_ = drainClientEvents(leader)
	_ = drainClientEvents(joiner)
	_ = drainClientEvents(outsider)

	// Co-member request reaches leader, never outsider or sender.
	reqPayload, _ := json.Marshal(map[string]any{
		"channel_id":   "voice-1",
		"to_device_id": "dev-a",
		"reason":       "decrypt_mismatch",
	})
	hub.handleMessage(joiner, Envelope{Type: "voice.key_request", Payload: reqPayload})

	evLeader := drainClientEvents(leader)
	found := false
	for _, ev := range evLeader {
		if ev.Type == "voice.key_request" {
			var p map[string]any
			_ = json.Unmarshal(ev.Payload, &p)
			if p["from_device_id"] == "dev-b" && p["reason"] == "decrypt_mismatch" {
				found = true
			}
		}
	}
	if !found {
		t.Fatalf("expected voice.key_request on leader, got %+v", evLeader)
	}
	if evOut := drainClientEvents(outsider); len(evOut) != 0 {
		t.Fatalf("outsider must not receive voice.key_request: %+v", evOut)
	}

	// Outsider cannot request keys for a channel it is not joined to.
	hub.handleMessage(outsider, Envelope{Type: "voice.key_request", Payload: reqPayload})
	if evLeader2 := drainClientEvents(leader); len(evLeader2) != 0 {
		t.Fatalf("outsider voice.key_request must be rejected: %+v", evLeader2)
	}
}

// Isolate the selection/cleanup boundary of the administrative ACL path.
// The production join and leave methods establish the roster incarnations.
func TestVoiceAdministrativeCapturedRosterIncarnation(t *testing.T) {
	for _, change := range []string{"leave-rejoin", "new-session", "unchanged"} {
		t.Run(change, func(t *testing.T) {
			h, st, admin, user, _ := setupHubWithUsersAndChannels(t)
			t.Cleanup(h.CloseSFU)
			const room, device = "voice-admin-incarnation", "dev-bob"
			if err := st.CreateChannelWithACL(store.Channel{ChannelID: room, Name: room, Kind: "voice", CreatedBy: admin, CreatedAt: 1, AllowedUsers: []string{user}}); err != nil {
				t.Fatal(err)
			}
			client := &Client{UserID: user, DeviceID: device, Role: "member", sessionTokenHash: "old-session", Send: make(chan outboundFrame, 32)}
			h.mu.Lock()
			h.clients[device] = client
			h.mu.Unlock()
			h.handleVoiceJoin(client, room, false, false, false, false, true)
			h.mu.RLock()
			old := h.voiceRooms[room][device]
			h.mu.RUnlock()
			if old == nil || old.sessionHash != "old-session" {
				t.Fatal("initial admitting identity missing")
			}
			if change == "leave-rejoin" {
				h.handleVoiceLeave(client, room)
				h.handleVoiceJoin(client, room, true, false, false, false, true)
			}
			if change == "new-session" {
				client = &Client{UserID: user, DeviceID: device, Role: "member", sessionTokenHash: "new-session", Send: make(chan outboundFrame, 32)}
				h.mu.Lock()
				h.clients[device] = client
				h.mu.Unlock()
				h.handleVoiceJoin(client, room, true, false, false, false, true)
			}
			h.mu.Lock()
			current := h.voiceRooms[room][device]
			ev, removed := h.removeCapturedVoiceAdminLocked(room, old)
			remaining := h.voiceRooms[room][device]
			reverse := h.voiceDeviceRoom[device]
			h.mu.Unlock()
			if change == "unchanged" {
				if !removed || ev == nil || ev.client != client || remaining != nil || reverse != "" {
					t.Fatal("current roster removal failed")
				}
				h.queueVoiceAdminEviction(ev, room, "access_revoked")
				events := drainClientEvents(client)
				count := 0
				for _, event := range events {
					if event.Type == "voice.evicted" {
						count++
					}
				}
				if count != 1 {
					t.Fatalf("eviction count=%d", count)
				}
				return
			}
			if removed || ev != nil || current == nil || current == old || remaining != current || reverse != room || !current.Muted {
				t.Fatal("stale roster cleanup changed the successor")
			}
			h.mu.RLock()
			snapshot := h.snapshotVoiceParticipantsLocked(room)
			h.mu.RUnlock()
			if len(snapshot) != 1 || snapshot[0].sessionHash != "" {
				t.Fatal("public roster snapshot retained admitting credential")
			}
		})
	}
}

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
			if err := json.Unmarshal(raw, &env); err == nil {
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
	oldClient := &Client{UserID: "u1", DeviceID: "dev-1", Role: "member", Send: make(chan []byte, 32)}
	newClient := &Client{UserID: "u1", DeviceID: "dev-1", Role: "member", Send: make(chan []byte, 32)}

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
	hub, _ := openVoiceTestHub(t)
	client := &Client{UserID: "u1", DeviceID: "dev-missing", Role: "member", Send: make(chan []byte, 16)}
	hub.mu.Lock()
	hub.clients[client.DeviceID] = client
	hub.mu.Unlock()
	defer hub.unregister(client)

	payload, _ := json.Marshal(map[string]any{
		"room_id": "room_voice-1",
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
			if p["room_id"] == "room_voice-1" && p["reason"] == "peer_missing" {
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

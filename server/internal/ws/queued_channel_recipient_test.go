package ws

import (
	"encoding/json"
	"log/slog"
	"testing"

	"hypercord/server/internal/store"
)

func TestQueuedChannelFrameKeepsTrustedRoutingMetadata(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.CreateUserAndDevice(store.User{UserID: "actor", Username: "actor", Role: "member", KdfSalt: "fixture", AuthPubkey: make([]byte, 32), IdentityPubkey: make([]byte, 32), EncKeyBundle: "fixture", CreatedAt: 1}, store.Device{DeviceID: "device", UserID: "actor", CreatedAt: 1, LastSeenAt: 1}, nil); err != nil {
		t.Fatal(err)
	}
	hub := NewHub(st, slog.Default())
	c := &Client{UserID: "actor", DeviceID: "device", Role: "member", Send: make(chan outboundFrame, 2)}
	hub.clients[c.DeviceID] = c
	hub.SendToDevice(c.DeviceID, "fixture.marker", nil)
	if !hub.BroadcastChannelEvent("general", "msg.delete", map[string]string{"message_id": "target", "channel_id": "untrusted-payload"}, "") {
		t.Fatal("broadcast failed")
	}
	// The single queue retains ordering and capacity for both kinds of frames.
	hub.SendToDevice(c.DeviceID, "fixture.overflow", nil)
	if len(c.Send) != 2 {
		t.Fatalf("queue length=%d", len(c.Send))
	}
	marker, frame := <-c.Send, <-c.Send
	if marker.channelID != "" || frame.channelID != "general" || marker.adminOnly || frame.adminOnly || marker.directRecipient || frame.directRecipient {
		t.Fatalf("unexpected routing metadata: marker=%q channel=%q", marker.channelID, frame.channelID)
	}
	var env Envelope
	if err := json.Unmarshal(marker.payload, &env); err != nil || env.Type != "fixture.marker" {
		t.Fatalf("marker: %s %v", marker.payload, err)
	}
	if err := json.Unmarshal(frame.payload, &env); err != nil || env.Type != "msg.delete" {
		t.Fatalf("event: %s %v", frame.payload, err)
	}
	var payload map[string]string
	if err := json.Unmarshal(env.Payload, &payload); err != nil || payload["channel_id"] != "untrusted-payload" || payload["message_id"] != "target" || len(payload) != 2 {
		t.Fatalf("wire payload changed: %s %v", env.Payload, err)
	}
	if err := st.UpdateUserRole("actor", "admin"); err != nil {
		t.Fatal(err)
	}
	hub.BroadcastAdminEvent("room.key_needed", map[string]string{"user_id": "target"}, "")
	hub.BroadcastEvent("room.key_needed", map[string]string{"user_id": "target"}, "")
	if len(c.Send) != 2 {
		t.Fatalf("admin and explicit unscoped queue length=%d", len(c.Send))
	}
	admin, unscoped := <-c.Send, <-c.Send
	if !admin.adminOnly || admin.channelID != "" || unscoped.adminOnly || unscoped.channelID != "" || admin.directRecipient || unscoped.directRecipient {
		t.Fatal("administrative audience metadata was lost or inferred from event type")
	}
	for _, frame := range []outboundFrame{admin, unscoped} {
		var env Envelope
		if err := json.Unmarshal(frame.payload, &env); err != nil || env.Type != "room.key_needed" {
			t.Fatalf("event: %s %v", frame.payload, err)
		}
		var payload map[string]string
		if err := json.Unmarshal(env.Payload, &payload); err != nil || len(payload) != 1 || payload["user_id"] != "target" {
			t.Fatalf("wire payload changed: %s %v", env.Payload, err)
		}
	}
}

func TestQueuedDirectFrameKeepsTrustedRecipientMetadata(t *testing.T) {
	hub := NewHub(nil, slog.Default())
	c := &Client{UserID: "actor", DeviceID: "device", Send: make(chan outboundFrame, 6)}
	other := &Client{UserID: "other", DeviceID: "other-device", Send: make(chan outboundFrame, 6)}
	mcp := &Client{UserID: c.UserID, DeviceID: "mcp-fixture", MCPKeyID: "fixture", Send: make(chan outboundFrame, 6)}
	hub.clients[c.DeviceID] = c
	hub.clients[other.DeviceID] = other
	hub.clients[mcp.DeviceID] = mcp
	payload := map[string]any{"call_id": "fixture", "blob": "ciphertext", "seq": int64(1)}
	hub.SendToUser(c.UserID, "signal", payload, "")
	hub.sendToDevice(c.DeviceID, "signal", payload, true)
	if !hub.queuePendingSignal(c.UserID, "fixture", payload) {
		t.Fatal("queue pending signal failed")
	}
	hub.deliverPendingSignals(c)
	// Identical event names are not authorization metadata. These unscoped
	// paths are reserved for control delivery and correlated responses.
	hub.SendToDevice(c.DeviceID, "signal", payload)
	hub.sendRaw(c, Envelope{Type: "signal", Payload: json.RawMessage(`{"call_id":"fixture","blob":"ciphertext","seq":1}`)})
	hub.SendToUser(c.UserID, "signal", payload, c.DeviceID)
	if len(c.Send) != 5 || len(other.Send) != 0 || len(mcp.Send) != 0 {
		t.Fatalf("unexpected queue lengths: recipient=%d other=%d mcp=%d", len(c.Send), len(other.Send), len(mcp.Send))
	}
	for i := 0; i < 5; i++ {
		frame := <-c.Send
		if frame.directRecipient != (i < 3) || frame.adminOnly || frame.channelID != "" {
			t.Fatalf("unexpected audience metadata at frame %d", i)
		}
		var env Envelope
		if err := json.Unmarshal(frame.payload, &env); err != nil || env.Type != "signal" {
			t.Fatalf("event %d: %s %v", i, frame.payload, err)
		}
		var got map[string]any
		if err := json.Unmarshal(env.Payload, &got); err != nil || len(got) != 3 || got["call_id"] != "fixture" || got["blob"] != "ciphertext" || got["seq"] != float64(1) {
			t.Fatalf("payload %d: %s %v", i, env.Payload, err)
		}
	}
}

func TestQueuedVoiceFrameMembershipIncarnation(t *testing.T) {
	hub := NewHub(nil, slog.Default())
	source := &Client{UserID: "source", DeviceID: "source-device", Send: make(chan outboundFrame, 4)}
	target := &Client{UserID: "target", DeviceID: "target-device", Send: make(chan outboundFrame, 4)}
	const room = "voice-fixture"
	hub.clients[source.DeviceID], hub.clients[target.DeviceID] = source, target
	hub.voiceDeviceRoom[source.DeviceID], hub.voiceDeviceRoom[target.DeviceID] = room, room
	old := &VoiceParticipant{UserID: target.UserID, DeviceID: target.DeviceID}
	hub.voiceRooms[room] = map[string]*VoiceParticipant{
		source.DeviceID: {UserID: source.UserID, DeviceID: source.DeviceID},
		target.DeviceID: old,
	}
	hub.queueVoiceKey(source, room, target.DeviceID, "voice.key_dist", map[string]string{"channel_id": "untrusted"})
	if len(target.Send) != 1 {
		t.Fatal("authorized key frame not queued")
	}
	frame := <-target.Send
	if frame.channelID != room || frame.voiceKey == nil || frame.voiceKey.targetMember != old || frame.voiceKey.source != source || frame.voiceKey.sourceMember != hub.voiceRooms[room][source.DeviceID] || frame.adminOnly || frame.directRecipient || !hub.currentVoiceKeyAudience(target, room, frame.voiceKey) {
		t.Fatal("trusted membership metadata missing")
	}
	old.Muted = true
	if !hub.currentVoiceKeyAudience(target, room, frame.voiceKey) {
		t.Fatal("in-room state change invalidated membership")
	}
	sourceMember := hub.voiceRooms[room][source.DeviceID]
	sourceMember.Muted = true
	if !hub.currentVoiceKeyAudience(target, room, frame.voiceKey) {
		t.Fatal("in-room source change invalidated key frame")
	}
	delete(hub.voiceRooms[room], source.DeviceID)
	if hub.currentVoiceKeyAudience(target, room, frame.voiceKey) {
		t.Fatal("departed source remains authorized")
	}
	hub.voiceRooms[room][source.DeviceID] = &VoiceParticipant{UserID: source.UserID, DeviceID: source.DeviceID}
	if hub.currentVoiceKeyAudience(target, room, frame.voiceKey) {
		t.Fatal("new source membership authorized old frame")
	}
	hub.voiceRooms[room][source.DeviceID] = sourceMember
	hub.clients[source.DeviceID] = &Client{UserID: source.UserID, DeviceID: source.DeviceID}
	if hub.currentVoiceKeyAudience(target, room, frame.voiceKey) {
		t.Fatal("replaced source connection remains authorized")
	}
	hub.clients[source.DeviceID] = source
	delete(hub.voiceRooms[room], target.DeviceID)
	if hub.currentVoiceKeyAudience(target, room, frame.voiceKey) {
		t.Fatal("departed recipient remains authorized")
	}
	hub.voiceRooms[room][target.DeviceID] = &VoiceParticipant{UserID: target.UserID, DeviceID: target.DeviceID}
	if hub.currentVoiceKeyAudience(target, room, frame.voiceKey) {
		t.Fatal("new membership authorized old frame")
	}
	replacement := &Client{UserID: target.UserID, DeviceID: target.DeviceID, Send: make(chan outboundFrame, 4)}
	hub.clients[target.DeviceID] = replacement
	if hub.currentVoiceKeyAudience(target, room, &queuedVoiceKey{source: source, sourceMember: hub.voiceRooms[room][source.DeviceID], targetMember: hub.voiceRooms[room][target.DeviceID]}) {
		t.Fatal("replaced connection remains authorized")
	}
	delete(hub.clients, source.DeviceID)
	hub.queueVoiceKey(source, room, replacement.DeviceID, "voice.key_dist", nil)
	if len(replacement.Send) != 0 {
		t.Fatal("stale sender enqueued a key packet")
	}
}

func TestQueuedVoiceSnapshotKeepsCapturedAudience(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.CreateUserAndDevice(store.User{UserID: "actor", Username: "actor", Role: "member", KdfSalt: "fixture", AuthPubkey: make([]byte, 32), IdentityPubkey: make([]byte, 32), EncKeyBundle: "fixture", CreatedAt: 1}, store.Device{DeviceID: "device", UserID: "actor", CreatedAt: 1, LastSeenAt: 1}, nil); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateUserAndDevice(store.User{UserID: "other", Username: "other", Role: "member", KdfSalt: "fixture", AuthPubkey: make([]byte, 32), IdentityPubkey: make([]byte, 32), EncKeyBundle: "fixture", CreatedAt: 1}, store.Device{DeviceID: "other-device", UserID: "other", CreatedAt: 1, LastSeenAt: 1}, nil); err != nil {
		t.Fatal(err)
	}
	for _, room := range []string{"captured", "hidden"} {
		var acl []string
		if room == "hidden" {
			acl = []string{"other"}
		}
		if err := st.CreateChannelWithACL(store.Channel{ChannelID: room, Name: room, Kind: "voice", CreatedBy: "actor", CreatedAt: 1, AllowedUsers: acl}); err != nil {
			t.Fatal(err)
		}
	}
	hub := NewHub(st, slog.Default())
	c := &Client{UserID: "actor", DeviceID: "device", Role: "member", Send: make(chan outboundFrame, 2)}
	hub.clients[c.DeviceID] = c
	member := &VoiceParticipant{UserID: "other", DeviceID: "other-device", MediaE2EE: true, JoinedAt: 1}
	hub.voiceRooms["captured"] = map[string]*VoiceParticipant{member.DeviceID: member}
	hub.voiceRooms["hidden"] = map[string]*VoiceParticipant{member.DeviceID: member}
	hub.sendRaw(c, Envelope{Type: "voice.snapshot", Payload: json.RawMessage(`{"rooms":[]}`)})
	hub.sendVoiceSnapshot(c)
	hub.SendToDevice(c.DeviceID, "fixture.overflow", nil)
	if len(c.Send) != 2 {
		t.Fatalf("snapshot did not share bounded FIFO: %d", len(c.Send))
	}
	unscoped, frame := <-c.Send, <-c.Send
	if unscoped.voiceSnapshot != nil || frame.voiceSnapshot == nil || frame.payload != nil || frame.channelID != "" || frame.adminOnly || frame.directRecipient || frame.voiceKey != nil {
		t.Fatal("snapshot metadata missing or inferred from event name")
	}
	member.Muted = true
	delete(hub.voiceRooms, "captured")
	if err := st.UpdateChannel("hidden", "hidden", []string{"actor"}); err != nil {
		t.Fatal(err)
	}
	raw, err := hub.renderVoiceSnapshot(c, frame.voiceSnapshot)
	if err != nil {
		t.Fatal(err)
	}
	var env Envelope
	var payload struct {
		Rooms []VoiceRoomSnapshot `json:"rooms"`
	}
	if err := json.Unmarshal(raw, &env); err != nil || env.Type != "voice.snapshot" || env.TS != frame.voiceSnapshot.ts || env.ID != "" {
		t.Fatalf("snapshot envelope changed: %s (%v)", raw, err)
	}
	if err := json.Unmarshal(env.Payload, &payload); err != nil || len(payload.Rooms) != 1 || payload.Rooms[0].ChannelID != "captured" || len(payload.Rooms[0].Participants) != 1 {
		t.Fatalf("snapshot was refreshed or expanded: %s (%v)", raw, err)
	}
	got := payload.Rooms[0].Participants[0]
	if got.Muted || !got.MediaE2EE || got.DeviceID != member.DeviceID || got.UserID != member.UserID || got.JoinedAt != 1 {
		t.Fatalf("captured participant changed: %+v", got)
	}
	hub.clients[c.DeviceID] = &Client{UserID: c.UserID, DeviceID: c.DeviceID}
	if b, err := hub.renderVoiceSnapshot(c, frame.voiceSnapshot); err == nil || b != nil {
		t.Fatal("replaced connection rendered a snapshot")
	}
	hub.sendVoiceSnapshot(c)
	if len(c.Send) != 0 {
		t.Fatal("replaced connection queued a snapshot")
	}
	hub.clients[c.DeviceID] = c
	c.MCPKeyID = "fixture"
	hub.sendVoiceSnapshot(c)
	if len(c.Send) != 0 {
		t.Fatal("MCP connection queued a snapshot")
	}
	if b, err := hub.renderVoiceSnapshot(c, frame.voiceSnapshot); err == nil || b != nil {
		t.Fatal("MCP connection rendered a snapshot")
	}
}

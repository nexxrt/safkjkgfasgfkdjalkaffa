package ws

import (
	"encoding/json"
	"log/slog"
	"testing"

	"github.com/pion/webrtc/v4"
	"hypercord/server/internal/sfu"
)

func TestQueuedSFUInitialAnswerKeepsPeerAudience(t *testing.T) {
	hub := NewHub(nil, slog.Default())
	hub.sfu = sfu.NewManager(nil, slog.Default(), []webrtc.ICEServer{})
	defer hub.CloseSFU()
	c := &Client{UserID: "actor", DeviceID: "device", Send: make(chan outboundFrame, 2)}
	hub.clients[c.DeviceID] = c
	pc, err := webrtc.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	if _, err := pc.AddTransceiverFromKind(webrtc.RTPCodecTypeAudio, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionRecvonly}); err != nil {
		t.Fatal(err)
	}
	offer, err := pc.CreateOffer(nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := pc.SetLocalDescription(offer); err != nil {
		t.Fatal(err)
	}
	const roomID = "room_fixture"
	answer, count, ref, err := hub.sfu.JoinWithLimitRef(roomID, c.UserID, c.DeviceID, offer.SDP, 2)
	if err != nil {
		t.Fatal(err)
	}
	hub.SendToDevice(c.DeviceID, "fixture.marker", nil)
	if !hub.queueSFUInitialAnswer(c, "fixture", roomID, ref, answer, count) {
		t.Fatal("answer not queued")
	}
	if hub.queueSFUInitialAnswer(c, "fixture", roomID, ref, answer, count) {
		t.Fatal("bounded queue accepted overflow")
	}
	first, frame := <-c.Send, <-c.Send
	if first.sfuPeer != nil || frame.sfuPeer == nil || frame.channelID != "fixture" || frame.adminOnly || frame.directRecipient || frame.voiceKey != nil || frame.voiceSnapshot != nil {
		t.Fatal("incorrect explicit audience metadata")
	}
	if !hub.currentSFUPeerRecipient(c, frame.sfuPeer) {
		t.Fatal("current peer not authorized")
	}
	var env Envelope
	var payload map[string]any
	if err := json.Unmarshal(frame.payload, &env); err != nil || env.Type != "sfu.answer" || env.ID == "" || env.TS <= 0 {
		t.Fatalf("invalid envelope: %v", err)
	}
	if err := json.Unmarshal(env.Payload, &payload); err != nil || len(payload) != 4 || payload["room_id"] != roomID || payload["sdp"] != answer || payload["type"] != "answer" || payload["peer_count"] != float64(count) {
		t.Fatalf("invalid payload: %v", err)
	}
	if !hub.queueSFUAnswer(c, "fixture", roomID, ref, answer, nil) {
		t.Fatal("renegotiation answer not queued")
	}
	repeated := <-c.Send
	var repeatedEnv Envelope
	if err := json.Unmarshal(repeated.payload, &repeatedEnv); err != nil || repeatedEnv.Type != "sfu.answer" || repeated.sfuPeer == nil || repeated.channelID != "fixture" || !hub.currentSFUPeerRecipient(c, repeated.sfuPeer) {
		t.Fatal("renegotiation envelope or audience invalid")
	}
	var repeatedPayload map[string]any
	if err := json.Unmarshal(repeatedEnv.Payload, &repeatedPayload); err != nil || len(repeatedPayload) != 3 || repeatedPayload["room_id"] != roomID || repeatedPayload["sdp"] != answer || repeatedPayload["type"] != "answer" {
		t.Fatalf("renegotiation wire compatibility: %v", err)
	}
	hub.mu.Lock()
	replacement := &Client{UserID: c.UserID, DeviceID: c.DeviceID, Send: make(chan outboundFrame, 2)}
	hub.clients[c.DeviceID] = replacement
	hub.mu.Unlock()
	if hub.currentSFUPeerRecipient(c, frame.sfuPeer) || hub.queueSFUInitialAnswer(c, "fixture", roomID, ref, answer, count) || hub.queueSFUAnswer(c, "fixture", roomID, ref, answer, nil) {
		t.Fatal("replaced socket retained delivery authority")
	}
	if hub.currentSFUPeerRecipient(replacement, &queuedSFUPeer{roomID: roomID, ref: sfu.PeerRef{}}) {
		t.Fatal("invalid peer reference was accepted")
	}
}

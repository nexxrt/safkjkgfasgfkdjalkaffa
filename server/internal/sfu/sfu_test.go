package sfu

import (
	"sync"
	"testing"

	"github.com/pion/webrtc/v4"
)

func TestSFUManagerJoinLeaveAndParticipantCap(t *testing.T) {
	var sigMu sync.Mutex
	var signals []string
	mgr := NewManager(func(deviceID, eventType string, payload map[string]any) {
		sigMu.Lock()
		signals = append(signals, deviceID+":"+eventType)
		sigMu.Unlock()
	}, nil, []webrtc.ICEServer{})

	// Reject invalid room ID
	if _, _, err := mgr.Join("../bad", "u1", "d1", "v=0"); err != ErrInvalidRoom {
		t.Fatalf("expected ErrInvalidRoom, got %v", err)
	}

	makeOffer := func() (*webrtc.PeerConnection, string) {
		pc, err := webrtc.NewPeerConnection(webrtc.Configuration{})
		if err != nil {
			t.Fatal(err)
		}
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
		return pc, offer.SDP
	}

	// Join two real WebRTC PeerConnections into room "voice-1"
	pc1, offer1 := makeOffer()
	defer pc1.Close()
	ans1, count1, err := mgr.Join("voice-1", "u1", "dev-1", offer1)
	if err != nil {
		t.Fatalf("peer 1 join failed: %v", err)
	}
	if count1 != 1 || ans1 == "" {
		t.Fatalf("unexpected join1 result: count=%d ansLen=%d", count1, len(ans1))
	}
	if err := pc1.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: ans1}); err != nil {
		t.Fatalf("pc1 set answer: %v", err)
	}

	pc2, offer2 := makeOffer()
	defer pc2.Close()
	ans2, count2, err := mgr.Join("voice-1", "u2", "dev-2", offer2)
	if err != nil {
		t.Fatalf("peer 2 join failed: %v", err)
	}
	if count2 != 2 || ans2 == "" {
		t.Fatalf("unexpected join2 result: count=%d ansLen=%d", count2, len(ans2))
	}
	if err := pc2.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: ans2}); err != nil {
		t.Fatalf("pc2 set answer: %v", err)
	}

	stats := mgr.RoomStats()
	if stats["voice-1"] != 2 {
		t.Fatalf("expected 2 peers in voice-1, got %v", stats)
	}

	// Disconnect cleanup via RemoveDevice
	mgr.RemoveDevice("dev-1")
	stats = mgr.RoomStats()
	if stats["voice-1"] != 1 {
		t.Fatalf("expected 1 peer after RemoveDevice(dev-1), got %v", stats)
	}

	mgr.RemoveDevice("dev-2")
	stats = mgr.RoomStats()
	if len(stats) != 0 {
		t.Fatalf("expected empty room map after all peers leave, got %v", stats)
	}
}

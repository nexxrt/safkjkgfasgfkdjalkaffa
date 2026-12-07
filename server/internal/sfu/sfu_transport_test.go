package sfu

import (
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/pion/webrtc/v4"
)

func TestSFUJoinUsesMaxBundleAndReturnsErrPeerMissingOnOffer(t *testing.T) {
	mgr := NewManager(func(deviceID, eventType string, payload map[string]any) {}, nil, []webrtc.ICEServer{})

	// HandleOffer for missing peer returns ErrPeerMissing
	if _, err := mgr.HandleOffer("voice-missing", "dev-missing", "v=0"); !errors.Is(err, ErrPeerMissing) {
		t.Fatalf("expected ErrPeerMissing, got %v", err)
	}

	pc, err := webrtc.NewPeerConnection(webrtc.Configuration{
		BundlePolicy: webrtc.BundlePolicyMaxBundle,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	if _, err := pc.AddTransceiverFromKind(webrtc.RTPCodecTypeAudio, webrtc.RTPTransceiverInit{
		Direction: webrtc.RTPTransceiverDirectionSendrecv,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := pc.AddTransceiverFromKind(webrtc.RTPCodecTypeVideo, webrtc.RTPTransceiverInit{
		Direction: webrtc.RTPTransceiverDirectionRecvonly,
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

	answerSDP, count, err := mgr.Join("voice-bundle", "u1", "dev-bundle", offer.SDP)
	if err != nil {
		t.Fatalf("Join failed: %v", err)
	}
	defer mgr.RemoveDevice("dev-bundle")
	if count != 1 {
		t.Fatalf("expected 1 peer, got %d", count)
	}
	if !strings.Contains(answerSDP, "a=group:BUNDLE") {
		t.Fatalf("expected BUNDLE group in SFU answer SDP, got:\n%s", answerSDP)
	}
}

func TestSFUTransportEvictionSignalsRejoinRequiredAndInvokesCallback(t *testing.T) {
	var mu sync.Mutex
	var rejoinSignals []map[string]any
	var removedEvents []string

	mgr := NewManager(func(deviceID, eventType string, payload map[string]any) {
		if eventType == "sfu.rejoin_required" {
			mu.Lock()
			rejoinSignals = append(rejoinSignals, map[string]any{
				"device":  deviceID,
				"room_id": payload["room_id"],
				"reason":  payload["reason"],
			})
			mu.Unlock()
		}
	}, nil, []webrtc.ICEServer{})
	mgr.SetOnPeerRemoved(func(roomID, deviceID, reason string) {
		mu.Lock()
		removedEvents = append(removedEvents, roomID+":"+deviceID+":"+reason)
		mu.Unlock()
	})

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
	if _, _, err := mgr.Join("voice-evict", "u1", "dev-evict", offer.SDP); err != nil {
		t.Fatalf("Join failed: %v", err)
	}

	mgr.mu.Lock()
	peer := mgr.rooms["voice-evict"].peers["dev-evict"]
	mgr.mu.Unlock()
	if peer == nil {
		t.Fatal("expected peer in room")
	}

	// Simulate transport eviction due to ICE failure
	mgr.evictTransportFailure("voice-evict", "dev-evict", peer, "ice_failed")

	if stats := mgr.RoomStats(); len(stats) != 0 {
		t.Fatalf("expected empty room stats after eviction, got %v", stats)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(rejoinSignals) != 1 || rejoinSignals[0]["device"] != "dev-evict" || rejoinSignals[0]["reason"] != "ice_failed" {
		t.Fatalf("expected 1 sfu.rejoin_required signal for dev-evict, got %+v", rejoinSignals)
	}
	if len(removedEvents) != 1 || removedEvents[0] != "voice-evict:dev-evict:ice_failed" {
		t.Fatalf("expected 1 onPeerRemoved callback, got %+v", removedEvents)
	}

	// Duplicate eviction of already-evicted peer must be a no-op
	mgr.evictTransportFailure("voice-evict", "dev-evict", peer, "ice_failed")
	if len(rejoinSignals) != 1 || len(removedEvents) != 1 {
		t.Fatalf("expected idempotent eviction, got signals=%d removed=%d", len(rejoinSignals), len(removedEvents))
	}
}

func TestSFUJoinEvictsPriorDeviceOfSameUser(t *testing.T) {
	var mu sync.Mutex
	var evicted []string
	mgr := NewManager(func(deviceID, eventType string, payload map[string]any) {
		if eventType == "sfu.evicted" {
			mu.Lock()
			evicted = append(evicted, deviceID+":"+payload["reason"].(string))
			mu.Unlock()
		}
	}, nil, []webrtc.ICEServer{})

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

	pc1, offer1 := makeOffer()
	defer pc1.Close()
	if _, _, err := mgr.Join("voice-dup", "u1", "dev-1", offer1); err != nil {
		t.Fatalf("dev-1 join failed: %v", err)
	}

	pc2, offer2 := makeOffer()
	defer pc2.Close()
	if _, count, err := mgr.Join("voice-dup", "u1", "dev-2", offer2); err != nil {
		t.Fatalf("dev-2 join failed: %v", err)
	} else if count != 1 {
		t.Fatalf("expected 1 peer after evicting same user's prior device, got %d", count)
	}
	defer mgr.RemoveDevice("dev-2")

	mu.Lock()
	defer mu.Unlock()
	if len(evicted) != 1 || evicted[0] != "dev-1:connected_elsewhere" {
		t.Fatalf("expected dev-1 connected_elsewhere eviction signal, got %+v", evicted)
	}
}

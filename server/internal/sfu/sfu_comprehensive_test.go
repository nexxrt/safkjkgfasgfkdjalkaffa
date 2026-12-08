package sfu

import (
	"bytes"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"
)

func createOffererPC(t *testing.T, withAudio, withVideo bool) (*webrtc.PeerConnection, *webrtc.TrackLocalStaticRTP, *webrtc.TrackLocalStaticRTP) {
	t.Helper()
	pc, err := webrtc.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatalf("NewPeerConnection: %v", err)
	}
	var audioTrack, videoTrack *webrtc.TrackLocalStaticRTP
	if withAudio {
		audioTrack, err = webrtc.NewTrackLocalStaticRTP(
			webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus, ClockRate: 48000, Channels: 2},
			"audio-1", "stream-1",
		)
		if err != nil {
			t.Fatalf("audio track: %v", err)
		}
		if _, err := pc.AddTrack(audioTrack); err != nil {
			t.Fatalf("add audio track: %v", err)
		}
	}
	if withVideo {
		videoTrack, err = webrtc.NewTrackLocalStaticRTP(
			webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeVP8, ClockRate: 90000},
			"video-1", "stream-1",
		)
		if err != nil {
			t.Fatalf("video track: %v", err)
		}
		if _, err := pc.AddTrack(videoTrack); err != nil {
			t.Fatalf("add video track: %v", err)
		}
	}
	if !withAudio && !withVideo {
		if _, err := pc.AddTransceiverFromKind(webrtc.RTPCodecTypeAudio, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionRecvonly}); err != nil {
			t.Fatalf("add recvonly transceiver: %v", err)
		}
	}
	return pc, audioTrack, videoTrack
}

func makeOfferSDP(t *testing.T, pc *webrtc.PeerConnection) string {
	t.Helper()
	offer, err := pc.CreateOffer(nil)
	if err != nil {
		t.Fatalf("CreateOffer: %v", err)
	}
	gatherDone := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(offer); err != nil {
		t.Fatalf("SetLocalDescription: %v", err)
	}
	select {
	case <-gatherDone:
	case <-time.After(5 * time.Second):
	}
	return pc.LocalDescription().SDP
}

func TestSFURealRTPForwardingAndSignalOrdering(t *testing.T) {
	type sigEvent struct {
		dev     string
		evType  string
		payload map[string]any
	}
	var sigMu sync.Mutex
	var events []sigEvent
	offerCh := make(chan sigEvent, 16)
	iceCh := make(chan sigEvent, 64)

	mgr := NewManager(func(deviceID, eventType string, payload map[string]any) {
		ev := sigEvent{dev: deviceID, evType: eventType, payload: payload}
		sigMu.Lock()
		events = append(events, ev)
		sigMu.Unlock()
		switch eventType {
		case "sfu.offer":
			offerCh <- ev
		case "sfu.ice":
			iceCh <- ev
		}
	}, nil, []webrtc.ICEServer{{URLs: []string{}}})

	// Peer A publishes an audio track with opaque encrypted RTP payload.
	pcA, audioA, _ := createOffererPC(t, true, false)
	defer pcA.Close()
	offerA := makeOfferSDP(t, pcA)

	ansA, countA, err := mgr.Join("room_general", "user-a", "dev-a", offerA)
	if err != nil || countA != 1 {
		t.Fatalf("Join A failed: count=%d err=%v", countA, err)
	}
	// Verify server ICE was buffered strictly BEFORE OnJoinAnswerSent is called.
	sigMu.Lock()
	preFlushEvents := len(events)
	sigMu.Unlock()
	if preFlushEvents != 0 {
		t.Fatalf("expected 0 signals before OnJoinAnswerSent, got %d", preFlushEvents)
	}
	if err := pcA.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: ansA}); err != nil {
		t.Fatalf("pcA SetRemoteDescription: %v", err)
	}
	mgr.OnJoinAnswerSent("room_general", "dev-a")

	// Peer B joins as subscriber.
	pcB, _, _ := createOffererPC(t, false, false)
	defer pcB.Close()
	receivedPayload := make(chan []byte, 4)
	pcB.OnTrack(func(remote *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		buf := make([]byte, 2048)
		for {
			n, _, rErr := remote.Read(buf)
			if rErr != nil {
				return
			}
			// Extract RTP payload (skip 12-byte fixed header).
			if n > 12 {
				cp := append([]byte(nil), buf[12:n]...)
				select {
				case receivedPayload <- cp:
				default:
				}
			}
		}
	})

	offerB := makeOfferSDP(t, pcB)
	ansB, countB, err := mgr.Join("room_general", "user-b", "dev-b", offerB)
	if err != nil || countB != 2 {
		t.Fatalf("Join B failed: count=%d err=%v", countB, err)
	}
	if err := pcB.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: ansB}); err != nil {
		t.Fatalf("pcB SetRemoteDescription: %v", err)
	}
	mgr.OnJoinAnswerSent("room_general", "dev-b")

	// Forward server ICE to respective client PCs in background.
	done := make(chan struct{})
	defer close(done)
	go func() {
		for {
			select {
			case <-done:
				return
			case ev := <-iceCh:
				cand, _ := ev.payload["candidate"].(webrtc.ICECandidateInit)
				if ev.dev == "dev-a" {
					_ = pcA.AddICECandidate(cand)
				} else if ev.dev == "dev-b" {
					_ = pcB.AddICECandidate(cand)
				}
			case ev := <-offerCh:
				if ev.dev != "dev-b" {
					continue
				}
				sdp, _ := ev.payload["sdp"].(string)
				if err := pcB.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: sdp}); err != nil {
					continue
				}
				ans, err := pcB.CreateAnswer(nil)
				if err != nil {
					continue
				}
				if err := pcB.SetLocalDescription(ans); err != nil {
					continue
				}
				_ = mgr.HandleAnswer("room_general", "dev-b", ans.SDP)
			}
		}
	}()

	// Send opaque E2EE-style RTP packets from Peer A until Peer B receives one verbatim.
	opaqueSecret := []byte{0xde, 0xad, 0xbe, 0xef, 0x42, 0x13, 0x37, 0x99, 0xaa, 0xbb, 0xcc, 0xdd}
	deadline := time.After(8 * time.Second)
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()

	var seq uint16 = 1
	for {
		select {
		case got := <-receivedPayload:
			if !bytes.Equal(got, opaqueSecret) {
				t.Fatalf("forwarded RTP payload mutated! got=%x want=%x", got, opaqueSecret)
			}
			// Now leave Peer A and verify sfu.peer_left is delivered to Peer B.
			mgr.Leave("room_general", "dev-a")
			sigMu.Lock()
			foundLeft := false
			for _, ev := range events {
				if ev.dev == "dev-b" && ev.evType == "sfu.peer_left" {
					foundLeft = true
					break
				}
			}
			sigMu.Unlock()
			if !foundLeft {
				t.Fatal("expected sfu.peer_left signal to dev-b when dev-a leaves")
			}
			mgr.Leave("room_general", "dev-b")
			if stats := mgr.RoomStats(); len(stats) != 0 {
				t.Fatalf("expected empty rooms after all leave, got %v", stats)
			}
			return
		case <-ticker.C:
			pkt := make([]byte, 12+len(opaqueSecret))
			pkt[0] = 0x80 // RTP v2
			pkt[1] = 111  // Opus PT
			pkt[2] = byte(seq >> 8)
			pkt[3] = byte(seq)
			pkt[8] = 0x11
			pkt[9] = 0x22
			pkt[10] = 0x33
			pkt[11] = 0x44
			copy(pkt[12:], opaqueSecret)
			seq++
			_, _ = audioA.Write(pkt)
		case <-deadline:
			t.Fatal("timed out waiting for opaque RTP packet to be forwarded from Peer A to Peer B through SFU")
		}
	}
}

func TestSFURenegotiationQueueDoesNotDropSecondTrack(t *testing.T) {
	offerCount := 0
	var mu sync.Mutex
	offerSDPs := make(chan string, 8)
	mgr := NewManager(func(deviceID, eventType string, payload map[string]any) {
		if deviceID == "sub-1" && eventType == "sfu.offer" {
			mu.Lock()
			offerCount++
			mu.Unlock()
			sdp, _ := payload["sdp"].(string)
			offerSDPs <- sdp
		}
	}, nil, nil)

	pcSub, _, _ := createOffererPC(t, false, false)
	defer pcSub.Close()
	ans, _, err := mgr.Join("room_multi", "u-sub", "sub-1", makeOfferSDP(t, pcSub))
	if err != nil {
		t.Fatalf("Join sub: %v", err)
	}
	if err := pcSub.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: ans}); err != nil {
		t.Fatalf("set answer: %v", err)
	}
	mgr.OnJoinAnswerSent("room_multi", "sub-1")

	// Simulate two tracks arriving back-to-back while subscriber is still awaiting answer to offer #1.
	t1, _ := webrtc.NewTrackLocalStaticRTP(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus, ClockRate: 48000, Channels: 2}, "pub-a1", "u-pub")
	t2, _ := webrtc.NewTrackLocalStaticRTP(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeVP8, ClockRate: 90000}, "pub-v1", "u-pub")

	mgr.mu.Lock()
	subPeer := mgr.rooms["room_multi"].peers["sub-1"]
	mgr.mu.Unlock()

	mgr.attachTrackAndRenegotiate("room_multi", subPeer, t1)
	mgr.attachTrackAndRenegotiate("room_multi", subPeer, t2)

	// Offer #1 should arrive for t1; t2 must be queued via needsRenegotiation.
	select {
	case sdp1 := <-offerSDPs:
		if err := pcSub.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: sdp1}); err != nil {
			t.Fatalf("set offer 1: %v", err)
		}
		a1, err := pcSub.CreateAnswer(nil)
		if err != nil {
			t.Fatalf("create answer 1: %v", err)
		}
		_ = pcSub.SetLocalDescription(a1)
		if err := mgr.HandleAnswer("room_multi", "sub-1", a1.SDP); err != nil {
			t.Fatalf("HandleAnswer 1: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("missing first renegotiation offer")
	}

	// Immediately after HandleAnswer 1, queued offer #2 for t2 MUST be dispatched automatically!
	select {
	case sdp2 := <-offerSDPs:
		if err := pcSub.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: sdp2}); err != nil {
			t.Fatalf("set offer 2: %v", err)
		}
		a2, err := pcSub.CreateAnswer(nil)
		if err != nil {
			t.Fatalf("create answer 2: %v", err)
		}
		_ = pcSub.SetLocalDescription(a2)
		if err := mgr.HandleAnswer("room_multi", "sub-1", a2.SDP); err != nil {
			t.Fatalf("HandleAnswer 2: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("queued second track renegotiation offer was dropped!")
	}

	mgr.Leave("room_multi", "sub-1")
}

func TestSFULimitsRejoinSafetyAndConcurrency(t *testing.T) {
	mgr := NewManager(nil, nil, nil)

	// Invalid inputs fail closed.
	if _, _, err := mgr.Join("", "u", "d", "v=0"); err != ErrInvalidRoom {
		t.Fatalf("expected ErrInvalidRoom for empty room, got %v", err)
	}
	if _, _, err := mgr.Join("bad/room", "u", "d", "v=0"); err != ErrInvalidRoom {
		t.Fatalf("expected ErrInvalidRoom for slash room, got %v", err)
	}
	if err := mgr.HandleAnswer("room_x", "missing", "v=0"); err != ErrPeerMissing {
		t.Fatalf("expected ErrPeerMissing on HandleAnswer, got %v", err)
	}
	if err := mgr.AddICECandidate("room_x", "missing", webrtc.ICECandidateInit{Candidate: "x"}); err != ErrPeerMissing {
		t.Fatalf("expected ErrPeerMissing on AddICECandidate, got %v", err)
	}

	// Generate one valid SDP offer to reuse for capacity/rejoin checks.
	pcTemplate, _, _ := createOffererPC(t, false, false)
	defer pcTemplate.Close()
	validOffer := makeOfferSDP(t, pcTemplate)

	// Test MaxParticipantsPerRoom (10 allowed, 11th rejected with ErrRoomFull).
	for i := 0; i < MaxParticipantsPerRoom; i++ {
		_, cnt, err := mgr.Join("room_cap", fmt.Sprintf("u-%d", i), fmt.Sprintf("dev-%d", i), validOffer)
		if err != nil || cnt != i+1 {
			t.Fatalf("peer %d join failed: cnt=%d err=%v", i, cnt, err)
		}
	}
	if _, _, err := mgr.Join("room_cap", "u-overflow", "dev-overflow", validOffer); err != ErrRoomFull {
		t.Fatalf("expected ErrRoomFull on 11th peer, got %v", err)
	}
	for i := 0; i < MaxParticipantsPerRoom; i++ {
		mgr.Leave("room_cap", fmt.Sprintf("dev-%d", i))
	}

	// Test rapid rejoin of the SAME deviceID: old PC's async Closed callback must NOT evict new peer!
	for round := 0; round < 5; round++ {
		if _, cnt, err := mgr.Join("room_rejoin", "u-1", "same-dev", validOffer); err != nil || cnt != 1 {
			t.Fatalf("rejoin round %d failed: cnt=%d err=%v", round, cnt, err)
		}
	}
	time.Sleep(150 * time.Millisecond)
	if stats := mgr.RoomStats(); stats["room_rejoin"] != 1 {
		t.Fatalf("stale OnConnectionStateChange evicted replacement peer! stats=%v", stats)
	}
	mgr.RemoveDevice("same-dev")

	// Test MaxRooms (32 allowed, 33rd rejected with ErrTooManyRoom).
	for i := 0; i < MaxRooms; i++ {
		if _, _, err := mgr.Join(fmt.Sprintf("r_%d", i), "u", fmt.Sprintf("d_%d", i), validOffer); err != nil {
			t.Fatalf("room %d join failed: %v", i, err)
		}
	}
	if _, _, err := mgr.Join("r_overflow", "u", "d_overflow", validOffer); err != ErrTooManyRoom {
		t.Fatalf("expected ErrTooManyRoom on 33rd room, got %v", err)
	}
	for i := 0; i < MaxRooms; i++ {
		mgr.RemoveDevice(fmt.Sprintf("d_%d", i))
	}

	// Concurrent Join/OnJoinAnswerSent/Leave race stress test under -race.
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			dev := fmt.Sprintf("race-dev-%d", id)
			for iter := 0; iter < 3; iter++ {
				if _, _, err := mgr.Join("room_race", "u", dev, validOffer); err == nil {
					mgr.OnJoinAnswerSent("room_race", dev)
					mgr.Leave("room_race", dev)
				}
			}
		}(g)
	}
	wg.Wait()
	if stats := mgr.RoomStats(); len(stats) != 0 {
		t.Fatalf("expected 0 lingering rooms after concurrent test, got %v", stats)
	}
}

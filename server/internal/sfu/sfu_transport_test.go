package sfu

import (
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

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

func TestSFUInitialAnswerPeerRef(t *testing.T) {
	mgr := NewManager(nil, nil, []webrtc.ICEServer{})
	defer mgr.CloseAll()
	const roomID, userID, deviceID = "room-ref", "user-ref", "device-ref"
	join := func() PeerRef {
		t.Helper()
		pc, _, _ := createOffererPC(t, false, false)
		t.Cleanup(func() { _ = pc.Close() })
		answer, count, ref, err := mgr.JoinWithLimitRef(roomID, userID, deviceID, makeOfferSDP(t, pc), 2)
		if err != nil || count != 1 || ref.peer == nil {
			t.Fatalf("join count=%d err=%v", count, err)
		}
		if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer}); err != nil {
			t.Fatal(err)
		}
		return ref
	}
	old := join()
	if !mgr.IsCurrentPeer(old, roomID, userID, deviceID) ||
		mgr.IsCurrentPeer(PeerRef{}, roomID, userID, deviceID) ||
		mgr.IsCurrentPeer(old, "other-room", userID, deviceID) ||
		mgr.IsCurrentPeer(old, roomID, "other-user", deviceID) ||
		mgr.IsCurrentPeer(old, roomID, userID, "other-device") {
		t.Fatal("incorrect peer incarnation scope")
	}
	mgr.Leave(roomID, deviceID)
	if mgr.IsCurrentPeer(old, roomID, userID, deviceID) {
		t.Fatal("departed incarnation still current")
	}
	fresh := join()
	if mgr.IsCurrentPeer(old, roomID, userID, deviceID) || !mgr.IsCurrentPeer(fresh, roomID, userID, deviceID) {
		t.Fatal("same room and device reused old authority")
	}
	checkBuffered := func(want bool) {
		t.Helper()
		fresh.peer.mu.Lock()
		defer fresh.peer.mu.Unlock()
		if fresh.peer.iceBuffered != want {
			t.Fatalf("replacement iceBuffered=%v want=%v", fresh.peer.iceBuffered, want)
		}
	}
	checkBuffered(true)
	mgr.OnJoinAnswerSentForPeer(roomID, deviceID, old)
	mgr.OnJoinAnswerSentForPeer(roomID, deviceID, PeerRef{})
	checkBuffered(true)
	mgr.OnJoinAnswerSentForPeer(roomID, deviceID, fresh)
	checkBuffered(false)
}

func TestSFURenegotiationAnswerPeerRef(t *testing.T) {
	mgr := NewManager(nil, nil, []webrtc.ICEServer{})
	defer mgr.CloseAll()
	const roomID, userID, deviceID = "room-reneg-ref", "user-ref", "device-ref"
	join := func() (*webrtc.PeerConnection, PeerRef) {
		t.Helper()
		pc, _, _ := createOffererPC(t, false, false)
		t.Cleanup(func() { _ = pc.Close() })
		answer, count, ref, err := mgr.JoinWithLimitRef(roomID, userID, deviceID, makeOfferSDP(t, pc), 2)
		if err != nil || count != 1 || ref.peer == nil {
			t.Fatalf("join count=%d err=%v", count, err)
		}
		if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer}); err != nil {
			t.Fatal(err)
		}
		mgr.OnJoinAnswerSentForPeer(roomID, deviceID, ref)
		return pc, ref
	}
	pc, old := join()
	next, err := pc.CreateOffer(&webrtc.OfferOptions{ICERestart: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := pc.SetLocalDescription(next); err != nil {
		t.Fatal(err)
	}
	answer, ref, err := mgr.HandleOfferRef(roomID, deviceID, next.SDP)
	if err != nil || ref != old || !mgr.IsCurrentPeer(ref, roomID, userID, deviceID) {
		t.Fatalf("renegotiation did not retain exact admitted peer: %v", err)
	}
	if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer}); err != nil {
		t.Fatal(err)
	}
	if _, bad, err := mgr.HandleOfferRef(roomID, deviceID, ""); !errors.Is(err, ErrInvalidRoom) || bad != (PeerRef{}) {
		t.Fatalf("invalid offer returned a peer reference: %v", err)
	}
	mgr.Leave(roomID, deviceID)
	if _, missing, err := mgr.HandleOfferRef(roomID, deviceID, next.SDP); !errors.Is(err, ErrPeerMissing) || missing != (PeerRef{}) {
		t.Fatalf("missing peer returned authority: %v", err)
	}
	_, fresh := join()
	fresh.peer.mu.Lock()
	fresh.peer.needsRenegotiation = true
	fresh.peer.mu.Unlock()
	checkPending := func(want bool, signaling webrtc.SignalingState) {
		t.Helper()
		fresh.peer.mu.Lock()
		defer fresh.peer.mu.Unlock()
		if fresh.peer.needsRenegotiation != want || fresh.peer.pc.SignalingState() != signaling {
			t.Fatalf("replacement pending=%v state=%v want=%v/%v", fresh.peer.needsRenegotiation, fresh.peer.pc.SignalingState(), want, signaling)
		}
	}
	mgr.FlushPendingRenegotiationForPeer(roomID, deviceID, ref)
	mgr.FlushPendingRenegotiationForPeer(roomID, deviceID, PeerRef{})
	checkPending(true, webrtc.SignalingStateStable)
	mgr.FlushPendingRenegotiationForPeer(roomID, deviceID, fresh)
	checkPending(false, webrtc.SignalingStateHaveLocalOffer)
}

func TestSFUPeerICECarriesProducerIncarnation(t *testing.T) {
	type event struct {
		roomID, deviceID string
		ref              PeerRef
		candidate        webrtc.ICECandidateInit
	}
	events := make(chan event, 64)
	legacy := make(chan struct{}, 64)
	mgr := NewManagerWithPeerICE(func(deviceID, eventType string, payload map[string]any) {
		if eventType == "sfu.ice" {
			legacy <- struct{}{}
		}
	}, func(roomID, deviceID string, ref PeerRef, candidate webrtc.ICECandidateInit) {
		events <- event{roomID, deviceID, ref, candidate}
	}, nil, []webrtc.ICEServer{})
	defer mgr.CloseAll()
	const roomID, userID, deviceID = "room-ice-ref", "u-ice", "d-ice"
	join := func() PeerRef {
		t.Helper()
		pc, _, _ := createOffererPC(t, false, false)
		t.Cleanup(func() { _ = pc.Close() })
		answer, count, ref, err := mgr.JoinWithLimitRef(roomID, userID, deviceID, makeOfferSDP(t, pc), 2)
		if err != nil || count != 1 || ref == (PeerRef{}) {
			t.Fatalf("join count=%d err=%v", count, err)
		}
		if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer}); err != nil {
			t.Fatal(err)
		}
		ref.peer.mu.Lock()
		gatherDone := webrtc.GatheringCompletePromise(ref.peer.pc)
		ref.peer.mu.Unlock()
		select {
		case <-gatherDone:
		case <-time.After(5 * time.Second):
			t.Fatal("server gathering did not complete")
		}
		return ref
	}
	old := join()
	old.peer.mu.Lock()
	buffered := append([]webrtc.ICECandidateInit(nil), old.peer.pendingICE...)
	old.peer.mu.Unlock()
	if len(buffered) == 0 || len(events) != 0 || len(legacy) != 0 {
		t.Fatal("real initial candidates not buffered exclusively before answer")
	}
	mgr.OnJoinAnswerSentForPeer(roomID, deviceID, old)
	for _, want := range buffered {
		select {
		case got := <-events:
			if got.ref != old || got.roomID != roomID || got.deviceID != deviceID || got.candidate.Candidate != want.Candidate || !mgr.IsCurrentPeer(got.ref, roomID, userID, deviceID) {
				t.Fatal("buffered ICE lost original peer identity or candidate")
			}
		case <-time.After(5 * time.Second):
			t.Fatal("buffered candidate not emitted")
		}
	}
	mgr.Leave(roomID, deviceID)
	fresh := join()
	if old == fresh || mgr.IsCurrentPeer(old, roomID, userID, deviceID) {
		t.Fatal("peer replacement retained old authority")
	}
	// Model an already captured candidate whose producer finishes after
	// replacement. The emitter must never resolve it to the new peer.
	mgr.emitPeerICE(roomID, old.peer, buffered[0])
	select {
	case got := <-events:
		if got.ref != old || mgr.IsCurrentPeer(got.ref, roomID, userID, deviceID) {
			t.Fatal("late old candidate inherited replacement authority")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("late callback not observed")
	}
	if len(legacy) != 0 {
		t.Fatal("scoped ICE also escaped through the legacy callback")
	}
}

func TestSFUPeerOfferCarriesProducerIncarnation(t *testing.T) {
	type event struct {
		roomID, deviceID string
		ref              PeerRef
		offer            webrtc.SessionDescription
	}
	events := make(chan event, 16)
	legacy := make(chan struct{}, 16)
	mgr := NewManagerWithPeerSignaling(func(deviceID, eventType string, payload map[string]any) {
		if eventType == "sfu.offer" {
			legacy <- struct{}{}
		}
	}, nil, func(roomID, deviceID string, ref PeerRef, offer webrtc.SessionDescription) {
		events <- event{roomID, deviceID, ref, offer}
	}, nil, nil, nil, nil, []webrtc.ICEServer{})
	defer mgr.CloseAll()
	const roomID, userID, deviceID = "room-offer-ref", "u-offer", "d-offer"
	join := func() (*webrtc.PeerConnection, PeerRef) {
		t.Helper()
		pc, _, _ := createOffererPC(t, false, false)
		t.Cleanup(func() { _ = pc.Close() })
		answer, count, ref, err := mgr.JoinWithLimitRef(roomID, userID, deviceID, makeOfferSDP(t, pc), 2)
		if err != nil || count != 1 || ref == (PeerRef{}) {
			t.Fatalf("join count=%d err=%v", count, err)
		}
		if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer}); err != nil {
			t.Fatal(err)
		}
		mgr.OnJoinAnswerSentForPeer(roomID, deviceID, ref)
		return pc, ref
	}
	pc, old := join()
	newTrack := func(id string, capability webrtc.RTPCodecCapability) *webrtc.TrackLocalStaticRTP {
		t.Helper()
		track, err := webrtc.NewTrackLocalStaticRTP(capability, id, "fixture-stream")
		if err != nil {
			t.Fatal(err)
		}
		return track
	}
	first := newTrack("first", webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus, ClockRate: 48000, Channels: 2})
	second := newTrack("second", webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeVP8, ClockRate: 90000})
	receive := func(ref PeerRef) event {
		t.Helper()
		select {
		case got := <-events:
			if got.ref != ref || got.roomID != roomID || got.deviceID != deviceID || got.offer.Type != webrtc.SDPTypeOffer || got.offer.SDP == "" {
				t.Fatal("server offer lost peer incarnation or SDP")
			}
			return got
		case <-time.After(5 * time.Second):
			t.Fatal("missing server offer")
			return event{}
		}
	}
	apply := func(got event) {
		t.Helper()
		if !mgr.IsCurrentPeer(got.ref, roomID, userID, deviceID) {
			t.Fatal("current offer not authorized")
		}
		if err := pc.SetRemoteDescription(got.offer); err != nil {
			t.Fatal(err)
		}
		answer, err := pc.CreateAnswer(nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := pc.SetLocalDescription(answer); err != nil {
			t.Fatal(err)
		}
		if err := mgr.HandleAnswer(roomID, deviceID, answer.SDP); err != nil {
			t.Fatal(err)
		}
	}
	// Track attach emits one offer; a second track waits for the real
	// SDP answer and must then emit a follow-up for the same incarnation.
	mgr.attachTrackAndRenegotiate(roomID, old.peer, first)
	initial := receive(old)
	mgr.attachTrackAndRenegotiate(roomID, old.peer, second)
	if len(events) != 0 {
		t.Fatal("second offer emitted before first answer")
	}
	apply(initial)
	apply(receive(old))
	// Actual sender removal generates its own renegotiation offer.
	mgr.removePublishedTrack(roomID, first)
	apply(receive(old))
	// Exercise the pending flush with a real stable peer.
	old.peer.mu.Lock()
	old.peer.needsRenegotiation = true
	old.peer.mu.Unlock()
	mgr.FlushPendingRenegotiationForPeer(roomID, deviceID, old)
	last := receive(old)
	apply(last)
	if len(events) != 0 {
		t.Fatal("unexpected duplicate offers")
	}
	mgr.Leave(roomID, deviceID)
	_, fresh := join()
	if old == fresh || mgr.IsCurrentPeer(old, roomID, userID, deviceID) {
		t.Fatal("departed reference retained authority")
	}
	// The late emission carries captured SDP and the original producer.
	mgr.emitPeerOffer(roomID, old.peer, &last.offer)
	got := receive(old)
	if mgr.IsCurrentPeer(got.ref, roomID, userID, deviceID) || got.offer.SDP != last.offer.SDP {
		t.Fatal("late offer inherited replacement authority or changed SDP")
	}
	mgr.emitPeerOffer(roomID, fresh.peer, nil)
	if len(events) != 0 || len(legacy) != 0 {
		t.Fatal("nil or scoped offer escaped through a second callback")
	}
}

func TestSFUPeerTelemetryCarriesProducerIncarnation(t *testing.T) {
	type event struct {
		roomID, deviceID string
		ref              PeerRef
		payload          map[string]any
	}
	events := make(chan event, 64)
	legacy := make(chan struct{}, 64)
	mgr := NewManagerWithPeerSignaling(func(deviceID, eventType string, payload map[string]any) {
		if eventType == "sfu.telemetry" {
			legacy <- struct{}{}
		}
	}, nil, nil, func(roomID, deviceID string, ref PeerRef, payload map[string]any) {
		events <- event{roomID, deviceID, ref, payload}
	}, nil, nil, nil, []webrtc.ICEServer{})
	defer mgr.CloseAll()
	const roomID, userID, deviceID = "room-telemetry-ref", "u-telemetry", "d-telemetry"
	join := func() PeerRef {
		t.Helper()
		pc, _, _ := createOffererPC(t, false, false)
		t.Cleanup(func() { _ = pc.Close() })
		answer, count, ref, err := mgr.JoinWithLimitRef(roomID, userID, deviceID, makeOfferSDP(t, pc), 2)
		if err != nil || count != 1 || ref == (PeerRef{}) {
			t.Fatalf("join count=%d err=%v", count, err)
		}
		if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer}); err != nil {
			t.Fatal(err)
		}
		return ref
	}
	receive := func(ref PeerRef) event {
		t.Helper()
		deadline := time.After(5 * time.Second)
		for {
			select {
			case got := <-events:
				if got.ref != ref {
					if mgr.IsCurrentPeer(got.ref, roomID, userID, deviceID) {
						t.Fatal("unexpected telemetry producer retained authority")
					}
					continue
				}
				if got.roomID != roomID || got.deviceID != deviceID || len(got.payload) != 11 || got.payload["room_id"] != roomID || got.payload["active_peers"] != 1 || got.payload["active_tracks"] != 0 || got.payload["senders_count"] != 0 {
					t.Fatalf("invalid captured telemetry: %v", got.payload)
				}
				if !mgr.IsCurrentPeer(got.ref, roomID, userID, deviceID) {
					t.Fatal("current telemetry lost producer authority")
				}
				return got
			case <-deadline:
				t.Fatal("missing telemetry from expected producer")
				return event{}
			}
		}
	}
	old := join()
	mgr.sendPeerTelemetry(roomID, old.peer)
	if len(events) != 0 || len(legacy) != 0 {
		t.Fatal("telemetry emitted before initial answer")
	}
	mgr.OnJoinAnswerSentForPeer(roomID, deviceID, old)
	mgr.sendPeerTelemetry(roomID, old.peer)
	captured := receive(old)
	mgr.Leave(roomID, deviceID)
	fresh := join()
	if old == fresh || mgr.IsCurrentPeer(captured.ref, roomID, userID, deviceID) {
		t.Fatal("captured telemetry inherited replacement authority")
	}
	mgr.OnJoinAnswerSentForPeer(roomID, deviceID, fresh)
	mgr.sendPeerTelemetry(roomID, fresh.peer)
	receive(fresh)
	if len(legacy) != 0 {
		t.Fatal("scoped telemetry escaped through legacy callback")
	}
}

func TestSFUPeerTrackMetaCarriesSubscriberIncarnation(t *testing.T) {
	type event struct {
		roomID, deviceID string
		ref              PeerRef
		source           TrackRef
		payload          map[string]any
	}
	events := make(chan event, 16)
	legacy := make(chan struct{}, 16)
	mgr := NewManagerWithPeerSignaling(func(deviceID, eventType string, payload map[string]any) {
		if eventType == "sfu.track_meta" {
			legacy <- struct{}{}
		}
	}, nil, nil, nil, func(roomID, deviceID string, ref PeerRef, source TrackRef, payload map[string]any) {
		events <- event{roomID, deviceID, ref, source, payload}
	}, nil, nil, []webrtc.ICEServer{})
	defer mgr.CloseAll()
	const roomID, userID, deviceID = "room-trackmeta-ref", "u-sub", "d-sub"
	join := func() PeerRef {
		t.Helper()
		pc, _, _ := createOffererPC(t, false, false)
		t.Cleanup(func() { _ = pc.Close() })
		answer, count, ref, err := mgr.JoinWithLimitRef(roomID, userID, deviceID, makeOfferSDP(t, pc), 2)
		if err != nil || count != 1 || ref == (PeerRef{}) {
			t.Fatalf("join count=%d err=%v", count, err)
		}
		if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer}); err != nil {
			t.Fatal(err)
		}
		mgr.OnJoinAnswerSentForPeer(roomID, deviceID, ref)
		return ref
	}
	track, err := webrtc.NewTrackLocalStaticRTP(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus, ClockRate: 48000, Channels: 2}, "d-source-audio", "u-source")
	if err != nil {
		t.Fatal(err)
	}
	pt := &publishedTrack{ownerDeviceID: "d-source", ownerUserID: "u-source", kind: "audio", track: track}
	receive := func(ref PeerRef) event {
		t.Helper()
		select {
		case got := <-events:
			if got.ref != ref || got.source != (TrackRef{track: pt}) || mgr.IsCurrentTrack(got.source, roomID) || got.roomID != roomID || got.deviceID != deviceID || len(got.payload) != 6 || got.payload["room_id"] != roomID || got.payload["track_id"] != track.ID() || got.payload["stream_id"] != track.StreamID() || got.payload["device_id"] != pt.ownerDeviceID || got.payload["user_id"] != pt.ownerUserID || got.payload["kind"] != pt.kind {
				t.Fatalf("invalid track metadata or subscriber: %v", got.payload)
			}
			return got
		case <-time.After(5 * time.Second):
			t.Fatal("missing track metadata")
			return event{}
		}
	}
	old := join()
	mgr.attachSyntheticTrack(roomID, old.peer, pt)
	got := receive(old)
	if !mgr.IsCurrentPeer(got.ref, roomID, userID, deviceID) {
		t.Fatal("current subscriber not authorized")
	}
	mgr.attachSyntheticTrack(roomID, old.peer, pt)
	if len(events) != 0 {
		t.Fatal("duplicate track attach emitted metadata")
	}
	mgr.Leave(roomID, deviceID)
	fresh := join()
	if old == fresh || mgr.IsCurrentPeer(old, roomID, userID, deviceID) {
		t.Fatal("departed subscriber retained authority")
	}
	mgr.emitPeerTrackMeta(roomID, old.peer, pt)
	late := receive(old)
	if mgr.IsCurrentPeer(late.ref, roomID, userID, deviceID) {
		t.Fatal("late metadata inherited replacement authority")
	}
	mgr.attachSyntheticTrack(roomID, fresh.peer, pt)
	got = receive(fresh)
	if !mgr.IsCurrentPeer(got.ref, roomID, userID, deviceID) || len(events) != 0 || len(legacy) != 0 {
		t.Fatal("fresh subscriber metadata missing or duplicate")
	}
}

func TestSFUPeerLeftCapturesRemainingIncarnations(t *testing.T) {
	type event struct {
		roomID, deviceID string
		ref              PeerRef
		payload          map[string]any
	}
	const roomID = "room-left-ref"
	events := make([]event, 0, 4)
	legacy := make(chan string, 16)
	var replaceOther func(string)
	mgr := NewManagerWithPeerSignaling(func(deviceID, eventType string, payload map[string]any) {
		if eventType == "sfu.peer_left" || eventType == "sfu.evicted" || eventType == "sfu.rejoin_required" {
			legacy <- eventType + ":" + deviceID
		}
	}, nil, nil, nil, nil, func(roomID, deviceID string, ref PeerRef, payload map[string]any) {
		// Nested departure caused by the deliberate recipient replacement
		// is not part of the original source's audience.
		if payload["device_id"] != "source" {
			return
		}
		events = append(events, event{roomID, deviceID, ref, payload})
		if len(events) == 1 && replaceOther != nil {
			replaceOther(deviceID)
		}
	}, nil, []webrtc.ICEServer{})
	defer mgr.CloseAll()
	join := func(deviceID string) PeerRef {
		t.Helper()
		pc, _, _ := createOffererPC(t, false, false)
		t.Cleanup(func() { _ = pc.Close() })
		answer, _, ref, err := mgr.JoinWithLimitRef(roomID, "u-"+deviceID, deviceID, makeOfferSDP(t, pc), 4)
		if err != nil || ref == (PeerRef{}) {
			t.Fatalf("join %s: %v", deviceID, err)
		}
		if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer}); err != nil {
			t.Fatal(err)
		}
		mgr.OnJoinAnswerSentForPeer(roomID, deviceID, ref)
		return ref
	}
	source := join("source")
	old := map[string]PeerRef{"a": join("a"), "b": join("b")}
	var replaced string
	var fresh PeerRef
	replaceOther = func(first string) {
		replaced = "a"
		if first == "a" {
			replaced = "b"
		}
		mgr.Leave(roomID, replaced)
		fresh = join(replaced)
	}
	mgr.Leave(roomID, "source")
	if len(events) != 2 || replaced == "" || fresh == old[replaced] || mgr.IsCurrentPeer(source, roomID, "u-source", "source") {
		t.Fatal("departure audience or replacement incorrect")
	}
	seen := map[string]bool{}
	for _, got := range events {
		if seen[got.deviceID] || got.ref != old[got.deviceID] || got.roomID != roomID || len(got.payload) != 4 || got.payload["room_id"] != roomID || got.payload["user_id"] != "u-source" || got.payload["device_id"] != "source" || got.payload["peer_count"] != 2 {
			t.Fatalf("incorrect captured departure audience: %v", got.payload)
		}
		seen[got.deviceID] = true
		if mgr.IsCurrentPeer(got.ref, roomID, "u-"+got.deviceID, got.deviceID) != (got.deviceID != replaced) {
			t.Fatal("stale recipient inherited replacement authority")
		}
	}
	if len(legacy) != 0 || !mgr.IsCurrentPeer(fresh, roomID, "u-"+replaced, replaced) {
		t.Fatal("legacy duplicate or missing replacement")
	}
	// Real eviction remains a device-targeted recovery control even after
	// the peer has been removed. Scoped peer_left must not replace it.
	replaceOther = nil
	mgr.EvictUserFromRoom(roomID, "u-"+replaced)
	select {
	case got := <-legacy:
		if got != "sfu.evicted:"+replaced {
			t.Fatalf("wrong eviction notification: %s", got)
		}
	default:
		t.Fatal("eviction control missing")
	}
	other := "a"
	if replaced == "a" {
		other = "b"
	}
	mgr.evictTransportFailure(roomID, other, old[other].peer, "ice_failed")
	select {
	case got := <-legacy:
		if got != "sfu.rejoin_required:"+other {
			t.Fatalf("wrong recovery notification: %s", got)
		}
	default:
		t.Fatal("recovery control missing")
	}
	if len(legacy) != 0 {
		t.Fatal("duplicate legacy control or departure")
	}
}

func TestSFUTrackRefRequiresCurrentPublicationAndPublisher(t *testing.T) {
	mgr := NewManager(nil, nil, []webrtc.ICEServer{})
	defer mgr.CloseAll()
	const roomID, userID, deviceID = "room-source-ref", "u-source", "d-source"
	join := func(hash string) PeerRef {
		t.Helper()
		pc, _, _ := createOffererPC(t, false, false)
		t.Cleanup(func() { _ = pc.Close() })
		answer, _, ref, err := mgr.JoinWithLimitRefForSession(roomID, userID, deviceID, makeOfferSDP(t, pc), 2, hash)
		if err != nil || ref == (PeerRef{}) {
			t.Fatalf("join: %v", err)
		}
		if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer}); err != nil {
			t.Fatal(err)
		}
		mgr.OnJoinAnswerSentForPeer(roomID, deviceID, ref)
		return ref
	}
	const trackID = "d-source-audio"
	publish := func(publisher PeerRef) TrackRef {
		t.Helper()
		track, err := webrtc.NewTrackLocalStaticRTP(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus, ClockRate: 48000, Channels: 2}, trackID, userID)
		if err != nil {
			t.Fatal(err)
		}
		pt := &publishedTrack{ownerDeviceID: deviceID, ownerUserID: userID, kind: "audio", track: track, publisher: publisher.peer}
		mgr.mu.Lock()
		mgr.rooms[roomID].tracks[trackID] = pt
		mgr.mu.Unlock()
		return TrackRef{track: pt}
	}
	peer := join("old-fixture-hash")
	old := publish(peer)
	if !mgr.IsCurrentTrack(old, roomID) || mgr.IsCurrentTrack(old, "wrong-room") || mgr.IsCurrentTrack(TrackRef{}, roomID) {
		t.Fatal("invalid current, wrong-room or zero-ref result")
	}
	checkSource := func(ref TrackRef, room, hash string, want bool) {
		t.Helper()
		u, d, h, ok := mgr.CurrentTrackSource(ref, room)
		if ok != want || (ok && (u != userID || d != deviceID || h != hash)) || (!ok && (u != "" || d != "" || h != "")) {
			t.Fatal("source credential binding mismatch")
		}
	}
	checkSource(old, roomID, "old-fixture-hash", true)
	checkSource(old, "wrong-room", "", false)
	checkSource(TrackRef{}, roomID, "", false)
	fresh := publish(peer)
	if old == fresh || mgr.IsCurrentTrack(old, roomID) || !mgr.IsCurrentTrack(fresh, roomID) {
		t.Fatal("same-peer track replacement inherited old authority")
	}
	checkSource(old, roomID, "", false)
	checkSource(fresh, roomID, "old-fixture-hash", true)
	mgr.Leave(roomID, deviceID)
	if mgr.IsCurrentTrack(fresh, roomID) {
		t.Fatal("removed publisher retained authority")
	}
	replacement := join("fresh-fixture-hash")
	current := publish(replacement)
	checkSource(fresh, roomID, "", false)
	checkSource(current, roomID, "fresh-fixture-hash", true)
	if mgr.IsCurrentTrack(fresh, roomID) || !mgr.IsCurrentTrack(current, roomID) {
		t.Fatal("replacement peer inherited old track authority")
	}
	// Deliberately model a stale track registry entry from a departed
	// publisher. A matching track ID and map pointer alone are insufficient.
	stale := publish(peer)
	checkSource(stale, roomID, "", false)
	if mgr.IsCurrentTrack(stale, roomID) || mgr.IsCurrentTrack(current, roomID) {
		t.Fatal("stale publisher or displaced track authorized")
	}
}

func TestSFUStaleAttachmentCannotReplaceOrResurrectSender(t *testing.T) {
	mgr := NewManager(nil, nil, []webrtc.ICEServer{})
	defer mgr.CloseAll()
	const roomID = "room-attachment"
	join := func(deviceID string) PeerRef {
		t.Helper()
		pc, _, _ := createOffererPC(t, false, false)
		t.Cleanup(func() { _ = pc.Close() })
		answer, _, ref, err := mgr.JoinWithLimitRef(roomID, "u-"+deviceID, deviceID, makeOfferSDP(t, pc), 4)
		if err != nil || ref == (PeerRef{}) {
			t.Fatalf("join: %v", err)
		}
		if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer}); err != nil {
			t.Fatal(err)
		}
		mgr.OnJoinAnswerSentForPeer(roomID, deviceID, ref)
		return ref
	}
	pub := join("source")
	sub := join("sub")
	const tid = "source-audio"
	publish := func() *publishedTrack {
		t.Helper()
		track, err := webrtc.NewTrackLocalStaticRTP(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus, ClockRate: 48000, Channels: 2}, tid, "u-source")
		if err != nil {
			t.Fatal(err)
		}
		pt := &publishedTrack{ownerDeviceID: "source", ownerUserID: "u-source", publisher: pub.peer, kind: "audio", track: track}
		mgr.mu.Lock()
		mgr.rooms[roomID].tracks[tid] = pt
		mgr.mu.Unlock()
		return pt
	}
	senderTrack := func() webrtc.TrackLocal {
		sub.peer.mu.Lock()
		defer sub.peer.mu.Unlock()
		if sender := sub.peer.senders[tid]; sender != nil {
			return sender.Track()
		}
		return nil
	}
	old := publish()
	mgr.removePublishedTrack(roomID, old.track)
	mgr.attachPublishedTrackAndRenegotiate(roomID, sub.peer, old)
	if senderTrack() != nil {
		t.Error("removed publication resurrected by stale attachment")
	}
	fresh := publish()
	mgr.attachPublishedTrackAndRenegotiate(roomID, sub.peer, fresh)
	if senderTrack() != fresh.track {
		t.Error("current publication not attached")
	}
	mgr.attachPublishedTrackAndRenegotiate(roomID, sub.peer, old)
	if senderTrack() != fresh.track {
		t.Error("stale attachment displaced current sender")
	}
	mgr.removePublishedTrack(roomID, old.track)
	if senderTrack() != fresh.track {
		t.Error("stale cleanup displaced current sender")
	}
	mgr.removePublishedTrack(roomID, fresh.track)
	if senderTrack() != nil {
		t.Error("current sender not removed")
	}
	mgr.Leave(roomID, "source")
	// Model an obsolete registry snapshot left by a departed publisher.
	mgr.mu.Lock()
	mgr.rooms[roomID].tracks[tid] = old
	mgr.mu.Unlock()
	late := join("late")
	late.peer.mu.Lock()
	staleSender := late.peer.senders[tid]
	late.peer.mu.Unlock()
	if staleSender != nil {
		t.Error("initial join attached a departed publisher's stale track")
	}
}

// Synthetic SDP negotiation fixture; deliberately bypasses the production
// publication admission gate. Real publication regressions exercise that gate.
func (m *Manager) attachTrackAndRenegotiate(roomID string, sub *peerSession, track *webrtc.TrackLocalStaticRTP) {
	m.attachSyntheticTrack(roomID, sub, &publishedTrack{track: track, kind: "video"})
}

func (m *Manager) attachSyntheticTrack(roomID string, sub *peerSession, pt *publishedTrack) {
	sub.mu.Lock()
	added := m.attachTrackLocked(sub, pt)
	offer := m.prepareOfferLocked(sub)
	sub.mu.Unlock()
	if added && pt.ownerDeviceID != "" {
		m.emitPeerTrackMeta(roomID, sub, pt)
	}
	m.emitPeerOffer(roomID, sub, offer)
}

func TestSFUOfferRefForSessionPreservesPeerAuthority(t *testing.T) {
	mgr := NewManager(nil, nil, []webrtc.ICEServer{})
	defer mgr.CloseAll()
	const room, user, device, original, replacement = "room-offer-session", "user-ref", "device-ref", "session-old", "session-new"
	join := func(hash string) (*webrtc.PeerConnection, PeerRef) {
		t.Helper()
		pc, _, _ := createOffererPC(t, false, false)
		t.Cleanup(func() { _ = pc.Close() })
		answer, count, ref, err := mgr.JoinWithLimitRefForSession(room, user, device, makeOfferSDP(t, pc), 2, hash)
		if err != nil || count != 1 || ref == (PeerRef{}) {
			t.Fatalf("join count=%d err=%v", count, err)
		}
		if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer}); err != nil {
			t.Fatal(err)
		}
		mgr.OnJoinAnswerSentForPeer(room, device, ref)
		return pc, ref
	}
	restart := func(pc *webrtc.PeerConnection) string {
		t.Helper()
		offer, err := pc.CreateOffer(&webrtc.OfferOptions{ICERestart: true})
		if err != nil {
			t.Fatal(err)
		}
		if err := pc.SetLocalDescription(offer); err != nil {
			t.Fatal(err)
		}
		return offer.SDP
	}
	remoteSDP := func(ref PeerRef) string {
		t.Helper()
		ref.peer.mu.Lock()
		defer ref.peer.mu.Unlock()
		if ref.peer.pc == nil || ref.peer.pc.RemoteDescription() == nil {
			t.Fatal("missing server SDP")
		}
		return ref.peer.pc.RemoteDescription().SDP
	}
	checkDenied := func(ref PeerRef, r, u, d, hash, sdp string) {
		t.Helper()
		before := remoteSDP(ref)
		answer, got, err := mgr.HandleOfferRefForSession(r, u, d, hash, sdp)
		if answer != "" || got != (PeerRef{}) || !errors.Is(err, ErrPeerMissing) {
			t.Fatalf("unexpected authority: ref present=%v err=%v", got != (PeerRef{}), err)
		}
		if remoteSDP(ref) != before {
			t.Fatal("denied offer mutated the current peer")
		}
	}
	checkAllowed := func(pc *webrtc.PeerConnection, ref PeerRef, hash, sdp string) {
		t.Helper()
		answer, got, err := mgr.HandleOfferRefForSession(room, user, device, hash, sdp)
		if err != nil || got != ref || !mgr.IsCurrentPeer(got, room, user, device) {
			t.Fatalf("correct session did not retain peer: %v", err)
		}
		if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer}); err != nil {
			t.Fatal(err)
		}
	}
	pc, old := join(original)
	sdp := restart(pc)
	checkDenied(old, room, user, device, replacement, sdp)
	checkDenied(old, room, user, device, "", sdp)
	checkDenied(old, room, "other-user", device, original, sdp)
	checkDenied(old, "other-room", user, device, original, sdp)
	checkDenied(old, room, user, "other-device", original, sdp)
	checkAllowed(pc, old, original, sdp)
	freshPC, fresh := join(replacement)
	if fresh == old {
		t.Fatal("expected a new incarnation")
	}
	sdp = restart(freshPC)
	checkDenied(fresh, room, user, device, original, sdp)
	checkAllowed(freshPC, fresh, replacement, sdp)
}

func TestSFUCapturePeerForSessionDefersExactTeardown(t *testing.T) {
	mgr := NewManager(nil, nil, []webrtc.ICEServer{})
	defer mgr.CloseAll()
	const room, user, device, hash = "room-leave-capture", "user-ref", "device-ref", "session-ref"
	join := func() PeerRef {
		t.Helper()
		pc, _, _ := createOffererPC(t, false, false)
		t.Cleanup(func() { _ = pc.Close() })
		answer, count, ref, err := mgr.JoinWithLimitRefForSession(room, user, device, makeOfferSDP(t, pc), 2, hash)
		if err != nil || count != 1 || ref == (PeerRef{}) {
			t.Fatalf("join count=%d err=%v", count, err)
		}
		if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer}); err != nil {
			t.Fatal(err)
		}
		mgr.OnJoinAnswerSentForPeer(room, device, ref)
		return ref
	}
	old := join()
	for _, args := range [][4]string{{"other-room", user, device, hash}, {room, "other-user", device, hash}, {room, user, "other-device", hash}, {room, user, device, "wrong-hash"}, {room, user, device, ""}} {
		ref := mgr.CapturePeerForSession(args[0], args[1], args[2], args[3])
		if ref != (PeerRef{}) {
			t.Fatal("mismatched authority captured peer")
		}
		mgr.RemoveCapturedPeer(ref)
		if !mgr.IsCurrentPeer(old, room, user, device) {
			t.Fatal("zero reference removed peer")
		}
	}
	captured := mgr.CapturePeerForSession(room, user, device, hash)
	if captured != old || mgr.CapturePeerForSession("", user, device, hash) != old {
		t.Fatal("valid capture failed")
	}
	voiceCaptured := mgr.CaptureRoomPeer(room, device)
	if voiceCaptured != old || mgr.CaptureRoomPeer("other-room", device) != (PeerRef{}) || mgr.CaptureRoomPeer("", device) != (PeerRef{}) || mgr.CaptureRoomPeer(room, "other-device") != (PeerRef{}) {
		t.Fatal("voice cleanup room capture mismatch")
	}
	fresh := join()
	if fresh == old {
		t.Fatal("replacement did not create new peer")
	}
	mgr.RemoveCapturedPeer(captured)
	mgr.RemoveCapturedPeer(voiceCaptured)
	if !mgr.IsCurrentPeer(fresh, room, user, device) {
		t.Fatal("delayed removal removed replacement")
	}
	mgr.LeaveForSession("", user, device, "wrong-hash")
	if !mgr.IsCurrentPeer(fresh, room, user, device) {
		t.Fatal("wrong session removed replacement")
	}
	mgr.LeaveForSession("", user, device, hash)
	if mgr.IsCurrentPeer(fresh, room, user, device) || mgr.CapturePeerForSession("", user, device, hash) != (PeerRef{}) {
		t.Fatal("valid fallback did not remove peer")
	}
}

func TestSFUCapturedOfferDoesNotRenegotiateReplacement(t *testing.T) {
	mgr := NewManager(nil, nil, []webrtc.ICEServer{})
	defer mgr.CloseAll()
	const room, user, device, hash = "room-captured-offer", "user-ref", "device-ref", "session-ref"
	join := func() (*webrtc.PeerConnection, PeerRef) {
		t.Helper()
		pc, _, _ := createOffererPC(t, false, false)
		t.Cleanup(func() { _ = pc.Close() })
		answer, count, ref, err := mgr.JoinWithLimitRefForSession(room, user, device, makeOfferSDP(t, pc), 2, hash)
		if err != nil || count != 1 || ref == (PeerRef{}) {
			t.Fatalf("join count=%d err=%v", count, err)
		}
		if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer}); err != nil {
			t.Fatal(err)
		}
		mgr.OnJoinAnswerSentForPeer(room, device, ref)
		return pc, ref
	}
	restart := func(pc *webrtc.PeerConnection) string {
		t.Helper()
		offer, err := pc.CreateOffer(&webrtc.OfferOptions{ICERestart: true})
		if err != nil {
			t.Fatal(err)
		}
		if err := pc.SetLocalDescription(offer); err != nil {
			t.Fatal(err)
		}
		return offer.SDP
	}
	oldPC, old := join()
	oldSDP := restart(oldPC)
	captured := mgr.CapturePeerForSession(room, user, device, hash)
	if captured != old {
		t.Fatal("capture did not select old peer")
	}
	freshPC, fresh := join()
	if fresh == old {
		t.Fatal("join did not replace peer")
	}
	remoteSDP := func() string {
		t.Helper()
		fresh.peer.mu.Lock()
		defer fresh.peer.mu.Unlock()
		if fresh.peer.pc == nil || fresh.peer.pc.RemoteDescription() == nil {
			t.Fatal("missing replacement remote SDP")
		}
		return fresh.peer.pc.RemoteDescription().SDP
	}
	before := remoteSDP()
	for _, ref := range []PeerRef{{}, captured, mgr.CapturePeerForSession(room, user, device, "wrong-hash")} {
		answer, got, err := mgr.HandleCapturedOffer(ref, oldSDP)
		if answer != "" || got != (PeerRef{}) || !errors.Is(err, ErrPeerMissing) {
			t.Fatalf("stale or empty reference accepted: %v", err)
		}
		if remoteSDP() != before {
			t.Fatal("stale offer changed replacement remote SDP")
		}
	}
	freshSDP := restart(freshPC)
	answer, got, err := mgr.HandleCapturedOffer(mgr.CapturePeerForSession(room, user, device, hash), freshSDP)
	if err != nil || got != fresh || !mgr.IsCurrentPeer(got, room, user, device) {
		t.Fatalf("valid captured offer failed: %v", err)
	}
	if err := freshPC.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer}); err != nil {
		t.Fatal(err)
	}
	if remoteSDP() == before {
		t.Fatal("valid offer did not change remote SDP")
	}
}

func TestSFUCapturedICEDoesNotSelectReplacement(t *testing.T) {
	mgr := NewManager(nil, nil, []webrtc.ICEServer{})
	defer mgr.CloseAll()
	const room, user, device, hash = "room-captured-ice", "user-ref", "device-ref", "session-ref"
	join := func() PeerRef {
		t.Helper()
		pc, _, _ := createOffererPC(t, false, false)
		t.Cleanup(func() { _ = pc.Close() })
		answer, count, ref, err := mgr.JoinWithLimitRefForSession(room, user, device, makeOfferSDP(t, pc), 2, hash)
		if err != nil || count != 1 || ref == (PeerRef{}) {
			t.Fatalf("join count=%d err=%v", count, err)
		}
		if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer}); err != nil {
			t.Fatal(err)
		}
		mgr.OnJoinAnswerSentForPeer(room, device, ref)
		return ref
	}
	old := join()
	captured := mgr.CapturePeerForSession(room, user, device, hash)
	if captured != old {
		t.Fatal("capture did not select old peer")
	}
	fresh := join()
	if fresh == old {
		t.Fatal("join did not replace peer")
	}
	candidate := webrtc.ICECandidateInit{Candidate: "candidate:1 1 udp 2130706431 127.0.0.1 9 typ host"}
	for _, ref := range []PeerRef{{}, captured, mgr.CapturePeerForSession(room, user, device, "wrong-hash")} {
		if err := mgr.AddCapturedICECandidate(ref, candidate); !errors.Is(err, ErrPeerMissing) {
			t.Fatalf("stale or empty reference accepted: %v", err)
		}
		if !mgr.IsCurrentPeer(fresh, room, user, device) {
			t.Fatal("candidate changed current peer identity")
		}
	}
	if err := mgr.AddCapturedICECandidate(mgr.CapturePeerForSession(room, user, device, hash), candidate); err != nil {
		t.Fatalf("valid candidate failed: %v", err)
	}
}

func TestSFUCapturedAnswerDoesNotSelectReplacement(t *testing.T) {
	mgr := NewManager(nil, nil, []webrtc.ICEServer{})
	defer mgr.CloseAll()
	const room, user, device, hash = "room-captured-answer", "user-ref", "device-ref", "session-ref"
	join := func() (*webrtc.PeerConnection, PeerRef) {
		t.Helper()
		pc, _, _ := createOffererPC(t, false, false)
		t.Cleanup(func() { _ = pc.Close() })
		answer, count, ref, err := mgr.JoinWithLimitRefForSession(room, user, device, makeOfferSDP(t, pc), 2, hash)
		if err != nil || count != 1 || ref == (PeerRef{}) {
			t.Fatalf("join count=%d err=%v", count, err)
		}
		if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer}); err != nil {
			t.Fatal(err)
		}
		mgr.OnJoinAnswerSentForPeer(room, device, ref)
		return pc, ref
	}
	_, old := join()
	captured := mgr.CapturePeerForSession(room, user, device, hash)
	if captured != old {
		t.Fatal("capture did not select old peer")
	}
	client, fresh := join()
	if fresh == old {
		t.Fatal("join did not replace peer")
	}
	// Create a real pending server offer on the replacement peer.
	offer := func() webrtc.SessionDescription {
		fresh.peer.mu.Lock()
		defer fresh.peer.mu.Unlock()
		o, err := fresh.peer.pc.CreateOffer(nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := fresh.peer.pc.SetLocalDescription(o); err != nil {
			t.Fatal(err)
		}
		return o
	}()
	if err := client.SetRemoteDescription(offer); err != nil {
		t.Fatal(err)
	}
	answer, err := client.CreateAnswer(nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := client.SetLocalDescription(answer); err != nil {
		t.Fatal(err)
	}
	state := func() webrtc.SignalingState {
		fresh.peer.mu.Lock()
		defer fresh.peer.mu.Unlock()
		return fresh.peer.pc.SignalingState()
	}
	for _, ref := range []PeerRef{{}, captured, mgr.CapturePeerForSession(room, user, device, "wrong-hash")} {
		if err := mgr.HandleCapturedAnswer(ref, answer.SDP); !errors.Is(err, ErrPeerMissing) {
			t.Fatalf("stale or empty reference accepted: %v", err)
		}
		if state() != webrtc.SignalingStateHaveLocalOffer {
			t.Fatal("stale answer consumed replacement offer")
		}
	}
	if err := mgr.HandleCapturedAnswer(mgr.CapturePeerForSession(room, user, device, hash), answer.SDP); err != nil {
		t.Fatalf("valid answer failed: %v", err)
	}
	if state() != webrtc.SignalingStateStable || !mgr.IsCurrentPeer(fresh, room, user, device) {
		t.Fatal("valid answer did not complete replacement negotiation")
	}
}

func TestSFUConcurrentJoinPreservesPublishedPeer(t *testing.T) {
	for _, tc := range []struct {
		name, room, user, device string
		conflict                 bool
	}{
		{"same-device", "room-first", "user-first", "device-first", true},
		{"cross-room", "room-second", "user-first", "device-first", true},
		{"same-user", "room-first", "user-first", "device-second", true},
		{"independent", "room-first", "user-second", "device-second", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mgr := NewManager(nil, nil, []webrtc.ICEServer{})
			defer mgr.CloseAll()
			pc1, _, _ := createOffererPC(t, false, false)
			defer pc1.Close()
			pc2, _, _ := createOffererPC(t, false, false)
			defer pc2.Close()
			sdp1, sdp2 := makeOfferSDP(t, pc1), makeOfferSDP(t, pc2)
			entered, release := make(chan struct{}), make(chan struct{})
			var armed atomic.Bool
			var once sync.Once
			resume := func() { once.Do(func() { close(release) }) }
			defer resume()
			armed.Store(true)
			mgr.SetICEServersProvider(func() []webrtc.ICEServer {
				if armed.CompareAndSwap(true, false) {
					close(entered)
					<-release
				}
				return nil
			})
			type result struct {
				answer string
				count  int
				ref    PeerRef
				err    error
			}
			done := make(chan result, 1)
			go func() {
				a, n, r, e := mgr.JoinWithLimitRefForSession("room-first", "user-first", "device-first", sdp1, 4, "first")
				done <- result{a, n, r, e}
			}()
			select {
			case <-entered:
			case <-time.After(5 * time.Second):
				t.Fatal("first join did not reach provider")
			}
			answer, count, fresh, err := mgr.JoinWithLimitRefForSession(tc.room, tc.user, tc.device, sdp2, 4, "second")
			if err != nil || count != 1 {
				t.Fatalf("second join count=%d err=%v", count, err)
			}
			if err := pc2.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer}); err != nil {
				t.Fatal(err)
			}
			mgr.OnJoinAnswerSentForPeer(tc.room, tc.device, fresh)
			resume()
			var first result
			select {
			case first = <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("first join did not complete")
			}
			// On the unchanged implementation an overwritten peer can be
			// orphaned. Close any returned PCs even if the registry lost them.
			defer func() {
				for _, ref := range []PeerRef{first.ref, fresh} {
					if ref.peer == nil {
						continue
					}
					ref.peer.mu.Lock()
					pc := ref.peer.pc
					ref.peer.closeDoneLocked()
					ref.peer.mu.Unlock()
					if pc != nil {
						_ = pc.Close()
					}
				}
			}()
			if tc.conflict {
				if first.err == nil || first.ref != (PeerRef{}) || first.answer != "" || first.count != 0 {
					t.Error("conflicting delayed join published a peer")
				}
				if mgr.Metrics().ActivePeers != 1 {
					t.Error("conflicting delayed join left duplicate peers")
				}
			} else {
				if first.err != nil || first.count != 2 || first.ref == (PeerRef{}) {
					t.Fatalf("independent join failed: count=%d err=%v", first.count, first.err)
				}
				if err := pc1.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: first.answer}); err != nil {
					t.Fatal(err)
				}
				if !mgr.IsCurrentPeerForSession(first.ref, "room-first", "user-first", "device-first", "first") || mgr.Metrics().ActivePeers != 2 {
					t.Error("independent peers not retained")
				}
			}
			if !mgr.IsCurrentPeerForSession(fresh, tc.room, tc.user, tc.device, "second") {
				t.Error("delayed join displaced published peer")
			}
		})
	}
}

func TestSFUTransferControlCapturesRemovedPeer(t *testing.T) {
	for _, replace := range []bool{false, true} {
		name := "removed"
		if replace {
			name = "replaced-during-teardown"
		}
		t.Run(name, func(t *testing.T) {
			const room, user, device, hash = "room-transfer-ref", "user-transfer", "device-first", "first-session"
			type event struct {
				room, device string
				ref          PeerRef
				payload      map[string]any
			}
			events := make(chan event, 4)
			legacy := make(chan string, 4)
			var afterRemoval func()
			mgr := NewManagerWithPeerSignaling(func(dev, typ string, payload map[string]any) {
				if typ == "sfu.evicted" {
					legacy <- dev
				}
			}, nil, nil, nil, nil, func(_ string, _ string, _ PeerRef, payload map[string]any) {
				if payload["device_id"] == device && afterRemoval != nil {
					fn := afterRemoval
					afterRemoval = nil
					fn()
				}
			}, nil, []webrtc.ICEServer{})
			defer mgr.CloseAll()
			mgr.SetPeerTransferSignaling(func(r, d string, ref PeerRef, payload map[string]any) {
				events <- event{r, d, ref, payload}
			})
			join := func(u, d, h string) (PeerRef, error) {
				t.Helper()
				pc, _, _ := createOffererPC(t, false, false)
				t.Cleanup(func() { _ = pc.Close() })
				answer, _, ref, err := mgr.JoinWithLimitRefForSession(room, u, d, makeOfferSDP(t, pc), 4, h)
				if err != nil {
					return ref, err
				}
				if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer}); err != nil {
					t.Fatal(err)
				}
				mgr.OnJoinAnswerSentForPeer(room, d, ref)
				return ref, nil
			}
			mustJoin := func(u, d, h string) PeerRef {
				t.Helper()
				ref, err := join(u, d, h)
				if err != nil || ref == (PeerRef{}) {
					t.Fatalf("join %s: %v", d, err)
				}
				return ref
			}
			old := mustJoin(user, device, hash)
			observer := mustJoin("observer-user", "observer-device", "observer-session")
			if mgr.IsRemovedPeerForSession(old, room, user, device, hash) {
				t.Fatal("active peer authorized as removed")
			}
			var fresh PeerRef
			if replace {
				afterRemoval = func() {
					fresh = mustJoin(user, device, hash)
					if fresh == old {
						t.Fatal("missing replacement")
					}
				}
			}
			sibling, err := join(user, "device-sibling", "sibling-session")
			if replace {
				if !errors.Is(err, ErrJoinSuperseded) || sibling != (PeerRef{}) {
					t.Fatalf("conflicting delayed join: %v", err)
				}
			} else if err != nil || sibling == (PeerRef{}) {
				t.Fatalf("genuine transfer failed: %v", err)
			}
			select {
			case ev := <-events:
				if ev.ref != old || ev.room != room || ev.device != device || len(ev.payload) != 2 || ev.payload["room_id"] != room || ev.payload["reason"] != "connected_elsewhere" {
					t.Fatalf("wrong transfer event: %v", ev.payload)
				}
				if mgr.IsRemovedPeerForSession(ev.ref, room, user, device, hash) == replace {
					t.Fatal("replacement eligibility mismatch")
				}
				for _, args := range [][4]string{{"wrong-room", user, device, hash}, {room, "wrong-user", device, hash}, {room, user, "wrong-device", hash}, {room, user, device, "wrong-hash"}, {room, user, device, ""}} {
					if mgr.IsRemovedPeerForSession(ev.ref, args[0], args[1], args[2], args[3]) {
						t.Fatal("mismatched removal authority")
					}
				}
				if mgr.IsRemovedPeerForSession(PeerRef{}, room, user, device, hash) {
					t.Fatal("zero removal reference authorized")
				}
			default:
				t.Fatal("scoped transfer callback missing")
			}
			if len(events) != 0 || len(legacy) != 0 {
				t.Fatal("duplicate or legacy transfer notification")
			}
			if mgr.Metrics().ActivePeers != 2 || !mgr.IsCurrentPeer(observer, room, "observer-user", "observer-device") {
				t.Fatal("observer lost")
			}
			if replace {
				if !mgr.IsCurrentPeerForSession(fresh, room, user, device, hash) {
					t.Fatal("replacement lost")
				}
			} else if !mgr.IsCurrentPeerForSession(sibling, room, user, "device-sibling", "sibling-session") {
				t.Fatal("sibling lost")
			}
		})
	}
}

func TestSFUTransportFailureCapturesRemovedPeer(t *testing.T) {
	for _, reason := range []string{"ice_failed", "connection_closed"} {
		t.Run(reason, func(t *testing.T) {
			const room, user, device, hash = "room-failure-ref", "user-failure", "device-failure", "failure-session"
			legacy := make(chan string, 8)
			type event struct {
				room, device, reason string
				ref                  PeerRef
			}
			events := make(chan event, 4)
			var afterRemoval func()
			mgr := NewManagerWithPeerSignaling(func(dev, typ string, payload map[string]any) {
				if typ == "sfu.rejoin_required" {
					legacy <- typ
				}
			}, nil, nil, nil, nil, func(_ string, _ string, _ PeerRef, payload map[string]any) {
				if payload["device_id"] == device && afterRemoval != nil {
					fn := afterRemoval
					afterRemoval = nil
					fn()
				}
			}, nil, []webrtc.ICEServer{})
			defer mgr.CloseAll()
			mgr.SetOnPeerRemoved(func(string, string, string) { legacy <- "legacy cleanup" })
			mgr.SetPeerFailureSignaling(func(r, d string, ref PeerRef, why string) {
				events <- event{r, d, why, ref}
			})
			join := func(u, d, h string) PeerRef {
				t.Helper()
				pc, _, _ := createOffererPC(t, false, false)
				t.Cleanup(func() { _ = pc.Close() })
				answer, _, ref, err := mgr.JoinWithLimitRefForSession(room, u, d, makeOfferSDP(t, pc), 4, h)
				if err != nil || ref == (PeerRef{}) {
					t.Fatalf("join %s: %v", d, err)
				}
				if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer}); err != nil {
					t.Fatal(err)
				}
				mgr.OnJoinAnswerSentForPeer(room, d, ref)
				return ref
			}
			observer := join("observer", "observer-device", "observer-session")
			old := join(user, device, hash)
			var fresh PeerRef
			afterRemoval = func() { fresh = join(user, device, hash) }
			mgr.evictTransportFailure(room, device, old.peer, reason)
			select {
			case ev := <-events:
				if ev.ref != old || ev.room != room || ev.device != device || ev.reason != reason {
					t.Fatalf("wrong failure callback: %+v", ev)
				}
				if mgr.IsRemovedPeerForSession(ev.ref, room, user, device, hash) {
					t.Fatal("stale failure acquired replacement authority")
				}
			default:
				t.Fatal("failure callback missing")
			}
			mgr.evictTransportFailure(room, device, old.peer, reason)
			mgr.evictTransportFailure(room, device, nil, reason)
			if len(legacy) != 0 || len(events) != 0 {
				t.Fatal("duplicate/legacy failure callback")
			}
			if fresh == old || !mgr.IsCurrentPeerForSession(fresh, room, user, device, hash) || !mgr.IsCurrentPeer(observer, room, "observer", "observer-device") {
				t.Fatal("failure removed successor or observer")
			}
			mgr.evictTransportFailure(room, device, fresh.peer, reason)
			select {
			case ev := <-events:
				if ev.ref != fresh || ev.reason != reason || !mgr.IsRemovedPeerForSession(ev.ref, room, user, device, hash) {
					t.Fatal("genuine failure lacks removed authority")
				}
			default:
				t.Fatal("genuine failure callback missing")
			}
			if len(legacy) != 0 || len(events) != 0 {
				t.Fatal("duplicate genuine failure callback")
			}
		})
	}
}

// A room-wide snapshot must not expand to a later peer incarnation during
// synchronous departure delivery for the first removed participant.
func TestSFUAdministrativeRoomEvictionKeepsReplacement(t *testing.T) {
	const room = "room-admin-eviction"
	type event struct {
		device  string
		ref     PeerRef
		payload map[string]any
	}
	var events []event
	var legacy []string
	var replace func(string)
	mgr := NewManagerWithPeerSignaling(func(device, typ string, _ map[string]any) {
		if typ == "sfu.evicted" {
			legacy = append(legacy, device)
		}
	}, nil, nil, nil, nil, func(_, recipient string, _ PeerRef, _ map[string]any) {
		if replace != nil {
			fn := replace
			replace = nil
			fn(recipient)
		}
	}, nil, []webrtc.ICEServer{})
	defer mgr.CloseAll()
	mgr.SetPeerTransferSignaling(func(_, device string, ref PeerRef, payload map[string]any) {
		events = append(events, event{device, ref, payload})
	})
	join := func(device string) PeerRef {
		t.Helper()
		pc, _, _ := createOffererPC(t, false, false)
		t.Cleanup(func() { _ = pc.Close() })
		answer, _, ref, err := mgr.JoinWithLimitRefForSession(room, "u-"+device, device, makeOfferSDP(t, pc), 4, "session-"+device)
		if err != nil || ref == (PeerRef{}) {
			t.Fatalf("join %s: %v", device, err)
		}
		if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer}); err != nil {
			t.Fatal(err)
		}
		mgr.OnJoinAnswerSentForPeer(room, device, ref)
		return ref
	}
	old := map[string]PeerRef{"a": join("a"), "b": join("b")}
	var replaced string
	var fresh PeerRef
	replace = func(device string) {
		replaced = device
		mgr.Leave(room, device)
		fresh = join(device)
	}
	mgr.EvictRoom(room)
	if replaced == "" || fresh == old[replaced] || !mgr.IsCurrentPeerForSession(fresh, room, "u-"+replaced, replaced, "session-"+replaced) {
		t.Fatal("room eviction removed a peer published after the captured snapshot")
	}
	if len(events) != 1 || len(legacy) != 0 {
		t.Fatalf("expected one scoped eviction of the removed peer: scoped=%d legacy=%d", len(events), len(legacy))
	}
	ev := events[0]
	if ev.device == replaced || ev.ref != old[ev.device] || ev.payload["room_id"] != room || ev.payload["reason"] != "channel_closed" {
		t.Fatal("wrong removed-peer control")
	}
}

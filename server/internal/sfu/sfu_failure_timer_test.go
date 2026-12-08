package sfu

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/ice/v4"
	"github.com/pion/logging"
	"github.com/pion/transport/v5/vnet"
	"github.com/pion/webrtc/v4"
)

func TestSFUFailureTimerGeneration(t *testing.T) {
	for _, scenario := range []string{"restart_cancels_expired_callback", "older_generation_cannot_remove", "current_timer_on_connected_retires"} {
		t.Run(scenario, func(t *testing.T) {
			bus := newSignalBus()
			mgr := NewManager(bus.dispatch, nil, []webrtc.ICEServer{})
			defer mgr.CloseAll()
			events := make(chan PeerRef, 4)
			mgr.SetPeerFailureSignaling(func(_, _ string, ref PeerRef, reason string) {
				if reason == "ice_failed" {
					events <- ref
				}
			})
			c := newSimulatedClient(t, mgr, bus, "timer-room", "timer-user", "timer-device")
			defer c.close(bus)
			if err := c.join(); err != nil {
				t.Fatal(err)
			}
			if err := c.waitConnected(8 * time.Second); err != nil {
				t.Fatal(err)
			}
			ref := mgr.CaptureDevicePeer(c.deviceID)
			if ref.peer == nil {
				t.Fatal("missing admitted peer")
			}
			deadline := time.Now().Add(8 * time.Second)
			for {
				ref.peer.mu.Lock()
				connected := ref.peer.connState == webrtc.PeerConnectionStateConnected.String()
				ref.peer.mu.Unlock()
				if connected {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("server did not reach connected")
				}
				time.Sleep(10 * time.Millisecond)
			}
			arm := func(grace time.Duration) uint64 {
				ref.peer.mu.Lock()
				defer ref.peer.mu.Unlock()
				mgr.armTransportFailureLocked(ref.peer, grace)
				if ref.peer.failTimer == nil {
					t.Fatal("timer not armed")
				}
				return ref.peer.failGeneration
			}
			if scenario == "current_timer_on_connected_retires" {
				// Model an expiry whose recovery callback has not cancelled it.
				// Genuine failed-state expiry remains covered by the VNet suite.
				arm(20 * time.Millisecond)
				deadline := time.Now().Add(5 * time.Second)
				for {
					ref.peer.mu.Lock()
					retired := ref.peer.failTimer == nil
					ref.peer.mu.Unlock()
					if retired {
						break
					}
					if time.Now().After(deadline) {
						t.Fatal("active timer was not retired")
					}
					time.Sleep(10 * time.Millisecond)
				}
				if !mgr.IsCurrentPeer(ref, c.roomID, c.userID, c.deviceID) {
					t.Fatal("current timer removed a live connected peer")
				}
				select {
				case <-events:
					t.Fatal("connected peer received recovery event")
				default:
				}
				return
			}
			old := arm(time.Hour)
			c.mu.Lock()
			offer, err := c.pc.CreateOffer(&webrtc.OfferOptions{ICERestart: true})
			if err == nil {
				err = c.pc.SetLocalDescription(offer)
			}
			c.mu.Unlock()
			if err != nil {
				t.Fatal(err)
			}
			answer, got, err := mgr.HandleCapturedOffer(ref, offer.SDP)
			if err != nil || got != ref {
				t.Fatalf("ICE restart rejected: %v", err)
			}
			c.mu.Lock()
			err = c.pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer})
			c.mu.Unlock()
			if err != nil {
				t.Fatal(err)
			}
			ref.peer.mu.Lock()
			if ref.peer.failTimer != nil {
				ref.peer.mu.Unlock()
				t.Fatal("restart did not cancel pending timer")
			}
			ref.peer.mu.Unlock()
			if scenario == "older_generation_cannot_remove" {
				if newer := arm(time.Hour); newer == old {
					t.Fatal("failure timer generation reused")
				}
			}
			// Execute the already-dispatched callback after cancellation.
			mgr.evictExpiredTransportFailure(ref.peer, old)
			if !mgr.IsCurrentPeer(ref, c.roomID, c.userID, c.deviceID) {
				t.Fatal("obsolete failure timer removed the original peer")
			}
			select {
			case <-events:
				t.Fatal("obsolete timer emitted recovery")
			default:
			}
		})
	}
}

// Exercise actual Pion ICE timeouts and the production failure callback over
// a packet-filtered virtual network. Only ICE detection timeouts are shortened;
// the Manager's eight-second eviction grace remains untouched.
func TestSFUFailureTimerNetworkLifecycle(t *testing.T) {
	for _, scenario := range []string{"recover_same_peer", "unrecovered_peer_expires", "second_failure_ignores_retired_timer", "recovered_before_callback_expires", "invalid_offer_keeps_timer", "nonrestart_offer_keeps_timer", "recurring_failure_without_aggregate_recovery"} {
		t.Run(scenario, func(t *testing.T) {
			router, err := vnet.NewRouter(&vnet.RouterConfig{
				CIDR: "192.0.2.0/24", LoggerFactory: logging.NewDefaultLoggerFactory(),
			})
			if err != nil {
				t.Fatal(err)
			}
			var pass atomic.Bool
			pass.Store(true)
			router.AddChunkFilter(func(vnet.Chunk) bool { return pass.Load() })
			api := func(ip string) *webrtc.API {
				t.Helper()
				net, err := vnet.NewNet(&vnet.NetConfig{StaticIPs: []string{ip}})
				if err != nil {
					t.Fatal(err)
				}
				if err := router.AddNet(net); err != nil {
					t.Fatal(err)
				}
				settings := webrtc.SettingEngine{}
				settings.SetNet(net)
				settings.SetNetworkTypes([]webrtc.NetworkType{webrtc.NetworkTypeUDP4})
				settings.SetICEMulticastDNSMode(ice.MulticastDNSModeDisabled)
				settings.SetICETimeouts(time.Second, time.Second, 200*time.Millisecond)
				return webrtc.NewAPI(webrtc.WithSettingEngine(settings))
			}
			clientAPI, serverAPI := api("192.0.2.2"), api("192.0.2.3")
			if err := router.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := router.Stop(); err != nil {
					t.Error(err)
				}
			}()
			mgr := NewManager(nil, nil, []webrtc.ICEServer{})
			mgr.SetWebRTCAPI(serverAPI)
			defer mgr.CloseAll()
			type failure struct {
				ref    PeerRef
				reason string
			}
			events := make(chan failure, 4)
			mgr.SetPeerFailureSignaling(func(_, _ string, ref PeerRef, reason string) {
				events <- failure{ref, reason}
			})
			pc, err := clientAPI.NewPeerConnection(webrtc.Configuration{
				BundlePolicy: webrtc.BundlePolicyMaxBundle,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer pc.Close()
			if _, err := pc.AddTransceiverFromKind(webrtc.RTPCodecTypeAudio); err != nil {
				t.Fatal(err)
			}
			wait := func(what string, timeout time.Duration, condition func() bool) {
				t.Helper()
				deadline := time.Now().Add(timeout)
				for !condition() {
					if time.Now().After(deadline) {
						t.Fatalf("timed out waiting for %s", what)
					}
					time.Sleep(10 * time.Millisecond)
				}
			}
			gatherOffer := func(restart bool) string {
				t.Helper()
				offer, err := pc.CreateOffer(&webrtc.OfferOptions{ICERestart: restart})
				if err != nil {
					t.Fatal(err)
				}
				done := webrtc.GatheringCompletePromise(pc)
				if err := pc.SetLocalDescription(offer); err != nil {
					t.Fatal(err)
				}
				select {
				case <-done:
				case <-time.After(5 * time.Second):
					t.Fatal("client candidate gathering timeout")
				}
				return pc.LocalDescription().SDP
			}
			const room, user, device, session = "timer-network", "timer-user", "timer-device", "timer-session"
			answer, _, ref, err := mgr.JoinWithLimitRefForSession(room, user, device, gatherOffer(false), 4, session)
			if err != nil || ref.peer == nil || answer == "" {
				t.Fatalf("join failed: %v", err)
			}
			ref.peer.mu.Lock()
			serverPC := ref.peer.pc
			ref.peer.mu.Unlock()
			applyAnswer := func() {
				t.Helper()
				select {
				case <-webrtc.GatheringCompletePromise(serverPC):
				case <-time.After(5 * time.Second):
					t.Fatal("server candidate gathering timeout")
				}
				if err := pc.SetRemoteDescription(*serverPC.LocalDescription()); err != nil {
					t.Fatal(err)
				}
			}
			applyAnswer()
			mgr.OnJoinAnswerSentForPeer(room, device, ref)
			connected := func() bool {
				ref.peer.mu.Lock()
				state := ref.peer.connState
				ref.peer.mu.Unlock()
				return state == webrtc.PeerConnectionStateConnected.String() &&
					pc.ConnectionState() == webrtc.PeerConnectionStateConnected
			}
			wait("established ICE/DTLS", 8*time.Second, connected)
			pass.Store(false)
			waitFailure := func() uint64 {
				t.Helper()
				var generation uint64
				wait("actual ICE failure and armed grace timer", 8*time.Second, func() bool {
					ref.peer.mu.Lock()
					defer ref.peer.mu.Unlock()
					generation = ref.peer.failGeneration
					return ref.peer.connState == webrtc.PeerConnectionStateFailed.String() &&
						ref.peer.failTimer != nil
				})
				return generation
			}
			generation := waitFailure()
			// Pion dispatches connection-state callbacks in separate goroutines.
			// Deliver an older Connected notification while the real PC is Failed.
			if scenario == "unrecovered_peer_expires" {
				mgr.handlePeerConnectionState(ref.peer, serverPC, webrtc.PeerConnectionStateConnected)
				ref.peer.mu.Lock()
				current := ref.peer.connState == webrtc.PeerConnectionStateFailed.String() &&
					ref.peer.failTimer != nil && ref.peer.failGeneration == generation
				ref.peer.mu.Unlock()
				if !current {
					t.Fatal("stale Connected callback cancelled a live failure timer")
				}
			}
			expectExpiry := func() {
				t.Helper()
				select {
				case ev := <-events:
					if ev.ref != ref || ev.reason != "ice_failed" ||
						mgr.IsCurrentPeerForSession(ref, room, user, device, session) {
						t.Fatal("actual failure did not evict the admitted peer exactly")
					}
				case <-time.After(iceFailEvictionGrace + 5*time.Second):
					t.Fatal("actual grace timer did not evict failed peer")
				}
				select {
				case ev := <-events:
					t.Fatalf("duplicate eviction: %s", ev.reason)
				default:
				}
			}
			if scenario == "unrecovered_peer_expires" {
				expectExpiry()
				return
			}
			if scenario == "invalid_offer_keeps_timer" || scenario == "nonrestart_offer_keeps_timer" {
				ref.peer.mu.Lock()
				original := ref.peer.failTimer
				ref.peer.mu.Unlock()
				if scenario == "invalid_offer_keeps_timer" {
					answer, got, err := mgr.HandleCapturedOffer(ref, "invalid SDP")
					if err == nil || answer != "" || got != (PeerRef{}) {
						t.Fatal("invalid offer did not return an error")
					}
				} else {
					// A valid offer with unchanged ICE credentials cannot recover
					// the failed transport while the actual network remains cut.
					answer, got, err := mgr.HandleCapturedOffer(ref, gatherOffer(false))
					if err != nil || answer == "" || got != ref {
						t.Fatalf("non-restart offer rejected: %v", err)
					}
					applyAnswer()
				}
				ref.peer.mu.Lock()
				kept := ref.peer.failTimer == original && original != nil &&
					ref.peer.failGeneration == generation
				ref.peer.mu.Unlock()
				if serverPC.ConnectionState() != webrtc.PeerConnectionStateFailed {
					t.Fatal("fixture no longer has a failed transport")
				}
				if !kept {
					t.Fatal("offer without transport recovery cancelled the original failure timer")
				}
				expectExpiry()
				return
			}
			pass.Store(true)
			if scenario == "recovered_before_callback_expires" || scenario == "recurring_failure_without_aggregate_recovery" {
				// Isolate the expiry decision from BOTH cancellation paths:
				// postpone state notifications and exchange genuine restart SDP
				// directly on the same Pion PC rather than through Manager offer
				// handling (which eagerly cancels the timer).
				serverPC.OnConnectionStateChange(func(webrtc.PeerConnectionState) {})
				offer := gatherOffer(true)
				if err := serverPC.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: offer}); err != nil {
					t.Fatal(err)
				}
				answer, err := serverPC.CreateAnswer(nil)
				if err != nil {
					t.Fatal(err)
				}
				if err := serverPC.SetLocalDescription(answer); err != nil {
					t.Fatal(err)
				}
				applyAnswer()
				wait("actual same-PC recovery before Manager callback", 8*time.Second, func() bool {
					return serverPC.ConnectionState() == webrtc.PeerConnectionStateConnected &&
						pc.ConnectionState() == webrtc.PeerConnectionStateConnected
				})
				ref.peer.mu.Lock()
				stillArmed := ref.peer.connState == webrtc.PeerConnectionStateFailed.String() &&
					ref.peer.failTimer != nil && ref.peer.failGeneration == generation
				ref.peer.mu.Unlock()
				if !stillArmed {
					t.Fatal("fixture did not preserve the pending failed-state timer")
				}
				if scenario == "recurring_failure_without_aggregate_recovery" {
					// ICE events are still delivered by Pion in order; only
					// aggregate PeerConnection notifications are suppressed.
					pass.Store(false)
					wait("second actual failure before aggregate notification", 5*time.Second, func() bool {
						ref.peer.mu.Lock()
						defer ref.peer.mu.Unlock()
						return serverPC.ConnectionState() == webrtc.PeerConnectionStateFailed &&
							ref.peer.iceState == webrtc.ICEConnectionStateFailed.String()
					})
					// Deliver an aggregate Failed notification indistinguishable
					// by enum alone from one belonging to the first failure.
					mgr.handlePeerConnectionState(ref.peer, serverPC, webrtc.PeerConnectionStateFailed)
					ref.peer.mu.Lock()
					next := ref.peer.failGeneration
					armed := ref.peer.failTimer != nil
					ref.peer.mu.Unlock()
					if !armed || next == generation {
						t.Fatal("second actual ICE failure inherited the first failure deadline")
					}
					mgr.evictExpiredTransportFailure(ref.peer, generation)
					if !mgr.IsCurrentPeerForSession(ref, room, user, device, session) {
						t.Fatal("first generation evicted second failed peer")
					}
					select {
					case ev := <-events:
						t.Fatalf("retired generation emitted eviction: %s", ev.reason)
					default:
					}
					expectExpiry()
					return
				}
				// Wait for the real, unmodified eight-second timer to fire.
				wait("current expiry retirement", iceFailEvictionGrace+5*time.Second, func() bool {
					ref.peer.mu.Lock()
					defer ref.peer.mu.Unlock()
					return ref.peer.failTimer == nil
				})
				if !mgr.IsCurrentPeerForSession(ref, room, user, device, session) ||
					serverPC.ConnectionState() != webrtc.PeerConnectionStateConnected {
					t.Fatal("current timer evicted recovered PC before its state callback")
				}
				select {
				case ev := <-events:
					t.Fatalf("recovered PC received eviction: %s", ev.reason)
				default:
				}
				// Release the delayed notification, then ensure a subsequent real
				// failure can allocate a new timer and expire normally.
				serverPC.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
					mgr.handlePeerConnectionState(ref.peer, serverPC, state)
				})
				mgr.handlePeerConnectionState(ref.peer, serverPC, webrtc.PeerConnectionStateConnected)
				pass.Store(false)
				if next := waitFailure(); next == generation {
					t.Fatal("new actual failure reused expired generation")
				}
				expectExpiry()
				return
			}
			answer, got, err := mgr.HandleCapturedOffer(ref, gatherOffer(true))
			if err != nil || got != ref || answer == "" {
				t.Fatalf("restart of same peer failed: %v", err)
			}
			applyAnswer()
			wait("same peer recovered ICE/DTLS", 8*time.Second, connected)
			ref.peer.mu.Lock()
			pending := ref.peer.failTimer != nil
			ref.peer.mu.Unlock()
			if pending {
				t.Fatal("recovered peer retained failed timer")
			}
			if scenario == "recover_same_peer" {
				// Replay older notifications only after the real ICE restart completed.
				for _, stale := range []webrtc.PeerConnectionState{
					webrtc.PeerConnectionStateConnecting,
					webrtc.PeerConnectionStateFailed,
				} {
					mgr.handlePeerConnectionState(ref.peer, serverPC, stale)
					ref.peer.mu.Lock()
					current := ref.peer.connState == webrtc.PeerConnectionStateConnected.String() && ref.peer.failTimer == nil
					ref.peer.mu.Unlock()
					if !current {
						t.Errorf("stale %s callback overwrote connected state or armed a timer", stale)
					}
				}
			}
			if scenario == "second_failure_ignores_retired_timer" {
				pass.Store(false)
				newGeneration := waitFailure()
				if newGeneration == generation {
					t.Fatal("second actual failure did not allocate a new generation")
				}
				mgr.evictExpiredTransportFailure(ref.peer, generation)
				ref.peer.mu.Lock()
				stillArmed := ref.peer.failTimer != nil && ref.peer.failGeneration == newGeneration
				ref.peer.mu.Unlock()
				if !stillArmed || !mgr.IsCurrentPeerForSession(ref, room, user, device, session) {
					t.Fatal("retired generation removed a peer with a newer active timer")
				}
				select {
				case ev := <-events:
					t.Fatalf("retired generation emitted eviction: %s", ev.reason)
				default:
				}
				expectExpiry()
				return
			}
			// A dispatched callback may outlive Stop; force that order after
			// genuine failure and same-connection recovery.
			mgr.evictExpiredTransportFailure(ref.peer, generation)
			if !mgr.IsCurrentPeerForSession(ref, room, user, device, session) || !connected() {
				t.Fatal("retired timer evicted recovered connection")
			}
			select {
			case ev := <-events:
				t.Fatalf("recovered peer received eviction: %s", ev.reason)
			default:
			}
		})
	}
}

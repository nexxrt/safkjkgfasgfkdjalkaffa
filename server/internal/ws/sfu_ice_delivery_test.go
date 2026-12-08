package ws

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/pion/rtp"
	"github.com/pion/stun/v4"
	"github.com/pion/webrtc/v4"
	"hypercord/server/internal/sfu"
	"hypercord/server/internal/store"
)

func TestQueuedSFUICERecipientAuthority(t *testing.T) {
	testQueuedSFUPeerEventAuthority(t, "sfu.ice")
}

func TestQueuedSFUOfferRecipientAuthority(t *testing.T) {
	testQueuedSFUPeerEventAuthority(t, "sfu.offer")
}

func TestQueuedSFUTelemetryRecipientAuthority(t *testing.T) {
	testQueuedSFUPeerEventAuthority(t, "sfu.telemetry")
}

func TestQueuedSFUTrackMetaRecipientAuthority(t *testing.T) {
	testQueuedSFUPeerEventAuthority(t, "sfu.track_meta")
}

func TestQueuedSFUPeerLeftRecipientAuthority(t *testing.T) {
	testQueuedSFUPeerEventAuthority(t, "sfu.peer_left")
}

func TestQueuedSFUTrackMetaSourceGeneration(t *testing.T) {
	testQueuedSFUPeerEventAuthority(t, "sfu.track_meta", "voice", "source_leave", "source_evicted", "source_rejoin")
}

func TestQueuedSFUTrackMetaSourceSessionAuthority(t *testing.T) {
	testQueuedSFUPeerEventAuthority(t, "sfu.track_meta", "source_session_valid", "source_session_acl", "source_session_permission", "source_session_expired", "source_session_deleted", "source_session_replaced", "source_session_device", "source_session_disabled", "source_session_wrong_binding")
}

func testQueuedSFUPeerEventAuthority(t *testing.T, eventType string, changes ...string) {
	t.Helper()
	if len(changes) == 0 {
		changes = []string{"voice", "text", "acl", "permission", "expiry", "logout", "device", "disabled", "deleted", "dm", "malformed_acl", "storage_error", "leave", "rejoin"}
	}
	for _, change := range changes {
		t.Run(change, func(t *testing.T) {
			h, st, admin, user, _ := setupHubWithUsersAndChannels(t)
			t.Cleanup(h.CloseSFU)
			h.SetSFUICEServers([]webrtc.ICEServer{})
			const channel, room, device, session = "ice-fixture", "room_ice-fixture", "dev-bob", "ice-fixture-session"
			kind := "voice"
			if change == "text" {
				kind = "text"
			}
			if err := st.CreateChannelWithACL(store.Channel{ChannelID: channel, Kind: kind, Name: channel, CreatedBy: admin, CreatedAt: 1, AllowedUsers: []string{admin, user}}); err != nil {
				t.Fatal(err)
			}
			if err := st.CreateSession(session, user, device, time.Now().Add(time.Hour).Unix()); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			publishers := 0
			sourceSessionCase := strings.HasPrefix(change, "source_session_")
			const sourceSession = "source-fixture-session"
			if sourceSessionCase {
				// Exercise a member's actual persisted permission and ACL,
				// rather than the administrator's implicit authority.
				if _, err := st.DB.Exec("UPDATE users SET role='member' WHERE user_id=?", admin); err != nil {
					t.Fatal(err)
				}
				if err := st.CreateSession(sourceSession, admin, "dev-admin", time.Now().Add(time.Hour).Unix()); err != nil {
					t.Fatal(err)
				}
			}
			if eventType == "sfu.offer" || eventType == "sfu.track_meta" {
				if sourceSessionCase {
					startSFUOfferPublisher(t, ctx, h, admin, room, sourceSession)
				} else {
					startSFUOfferPublisher(t, ctx, h, admin, room)
				}
				publishers = 1
			}
			var armed atomic.Bool
			arrived, released := make(chan struct{}), make(chan struct{})
			var once sync.Once
			release := func() { once.Do(func() { close(released) }) }
			conn, closeConn := dialTestWS(t, func(w http.ResponseWriter, r *http.Request) {
				h.HandleWSWithOptions(w, r, user, device, "member", ClientOptions{SessionTokenHash: session, ValidateMCPLive: func() ([]string, []string, error) {
					if armed.CompareAndSwap(true, false) {
						close(arrived)
						select {
						case <-released:
						case <-r.Context().Done():
							return nil, nil, r.Context().Err()
						}
					}
					return nil, nil, nil
				}})
			})
			defer closeConn()
			defer release()
			send := func(typ string, payload any) {
				t.Helper()
				raw, err := json.Marshal(payload)
				if err != nil {
					t.Fatal(err)
				}
				wire, err := json.Marshal(Envelope{Type: typ, ID: "fixture-" + typ, Payload: raw})
				if err != nil {
					t.Fatal(err)
				}
				if err := conn.Write(ctx, websocket.MessageText, wire); err != nil {
					t.Fatal(err)
				}
			}
			read := func() Envelope {
				t.Helper()
				_, raw, err := conn.Read(ctx)
				if err != nil {
					t.Fatal(err)
				}
				var env Envelope
				if err := json.Unmarshal(raw, &env); err != nil {
					t.Fatal(err)
				}
				return env
			}
			send("ping", nil)
			for read().Type != "pong" {
			}
			h.mu.RLock()
			c := h.clients[device]
			h.mu.RUnlock()
			if c == nil {
				t.Fatal("recipient not registered")
			}
			armed.Store(true)
			h.SendToDevice(device, "fixture.before", nil)
			select {
			case <-arrived:
			case <-ctx.Done():
				t.Fatal("writer barrier not reached")
			}
			join := func() *webrtc.PeerConnection {
				t.Helper()
				if eventType == "sfu.peer_left" {
					source, err := webrtc.NewPeerConnection(webrtc.Configuration{})
					if err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() { _ = source.Close() })
					if _, err := source.AddTransceiverFromKind(webrtc.RTPCodecTypeAudio, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionRecvonly}); err != nil {
						t.Fatal(err)
					}
					offer, err := source.CreateOffer(nil)
					if err != nil {
						t.Fatal(err)
					}
					if err := source.SetLocalDescription(offer); err != nil {
						t.Fatal(err)
					}
					answer, count, ref, err := h.sfu.JoinWithLimitRef(room, admin, "dev-admin", offer.SDP, 10)
					if err != nil || count != 1 {
						t.Fatalf("source join count=%d err=%v", count, err)
					}
					if err := source.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer}); err != nil {
						t.Fatal(err)
					}
					h.sfu.OnJoinAnswerSentForPeer(room, "dev-admin", ref)
				}
				pc, err := webrtc.NewPeerConnection(webrtc.Configuration{})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = pc.Close() })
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
				send("sfu.join", map[string]any{"room_id": room, "sdp": offer.SDP})
				return pc
			}
			// Observe a real signaling event from the Manager callback, not a fixture
			// payload. The writer is blocked; restore the entire observed prefix
			// to the same FIFO before releasing it. Hold the Hub publication
			// lock while restoring so concurrent producers cannot reorder it.
			var retiredRecipient sfu.PeerRef
			oldEvents := make(map[string]bool)
			observeEvent := func(answerID string) (string, string) {
				t.Helper()
				var answerRef sfu.PeerRef
				if answerID != "" {
					answerRef = h.sfu.CaptureDevicePeer(device)
				}
				var held []outboundFrame
				for {
					select {
					case frame := <-c.Send:
						held = append(held, frame)
						var env Envelope
						if err := json.Unmarshal(frame.payload, &env); err != nil {
							t.Fatal(err)
						}
						if env.Type == "sfu.answer" {
							if env.ID == "" || frame.sfuPeer == nil || frame.sfuPeer.ref == (sfu.PeerRef{}) || frame.sfuPeer.ref == retiredRecipient {
								t.Fatal("invalid observed answer identity")
							}
							answerID = env.ID
							answerRef = frame.sfuPeer.ref
							if eventType == "sfu.peer_left" {
								// Real Manager departure after the recipient was
								// admitted and its initial answer was enqueued.
								if h.SFUMetrics().ActivePeers != 2 {
									t.Fatal("expected two admitted peers")
								}
								h.sfu.Leave(room, "dev-admin")
								if h.SFUMetrics().ActivePeers != 1 {
									t.Fatal("departing peer not removed")
								}
							}
						}
						if env.Type != eventType {
							continue
						}
						if env.ID == "" || frame.sfuPeer == nil || frame.sfuPeer.ref == (sfu.PeerRef{}) {
							t.Fatal("missing signaling event identity")
						}
						// A callback from the removed peer may already have
						// passed its producer check before teardown. Its frame
						// remains in held and must be rejected by the writer.
						if retiredRecipient != (sfu.PeerRef{}) && frame.sfuPeer.ref == retiredRecipient {
							oldEvents[env.ID] = true
							t.Log("observed delayed retired-peer signaling frame")
							continue
						}
						if answerID == "" || frame.sfuPeer.ref != answerRef {
							t.Fatal("fresh signaling event before matching answer")
						}
						h.mu.Lock()
						for len(c.Send) > 0 {
							held = append(held, <-c.Send)
						}
						if len(held) > cap(c.Send) {
							h.mu.Unlock()
							t.Fatal("unexpected fixture queue overflow")
						}
						for _, queued := range held {
							c.Send <- queued
						}
						h.mu.Unlock()
						return answerID, env.ID
					case <-ctx.Done():
						t.Fatal("no real scoped signaling event enqueued")
					}
				}
			}
			pc := join()
			answerID, eventID := observeEvent("")
			want := change == "voice" || change == "text" || change == "source_session_valid"
			oldEvents[eventID] = true
			var err error
			switch change {
			case "acl":
				err = st.UpdateChannel(channel, channel, []string{admin})
			case "permission":
				_, err = st.UpdateUserPermissions(user, map[string]bool{"can_use_voice": false})
			case "expiry":
				_, err = st.DB.Exec("UPDATE sessions SET expires_at=1 WHERE user_id=?", user)
			case "logout":
				_, err = st.DB.Exec("DELETE FROM sessions WHERE user_id=?", user)
			case "device":
				err = st.RevokeDevice(user, device)
			case "disabled":
				err = st.DisableUser(user)
			case "deleted":
				err = st.DeleteChannel(channel)
			case "dm":
				_, err = st.DB.Exec("UPDATE channels SET kind='dm' WHERE channel_id=?", channel)
			case "malformed_acl":
				_, err = st.DB.Exec("UPDATE channels SET allowed_users='not-json' WHERE channel_id=?", channel)
			case "storage_error":
				_, err = st.DB.Exec("ALTER TABLE channels RENAME TO unavailable_channels")
			case "source_session_acl":
				err = st.UpdateChannel(channel, channel, []string{user})
			case "source_session_permission":
				_, err = st.UpdateUserPermissions(admin, map[string]bool{"can_use_voice": false})
			case "source_session_expired":
				_, err = st.DB.Exec("UPDATE sessions SET expires_at=1 WHERE token_hash=?", sourceSession)
			case "source_session_deleted", "source_session_replaced":
				_, err = st.DB.Exec("DELETE FROM sessions WHERE token_hash=?", sourceSession)
				if err == nil && change == "source_session_replaced" {
					err = st.CreateSession("source-fresh-session", admin, "dev-admin", time.Now().Add(time.Hour).Unix())
				}
			case "source_session_device":
				err = st.RevokeDevice(admin, "dev-admin")
			case "source_session_disabled":
				err = st.DisableUser(admin)
			case "source_session_wrong_binding":
				_, err = st.DB.Exec("UPDATE sessions SET user_id=?, device_id=? WHERE token_hash=?", user, device, sourceSession)
			case "source_leave", "source_evicted", "source_rejoin":
				if change == "source_evicted" {
					h.sfu.EvictUserFromRoom(room, admin)
				} else {
					h.sfu.Leave(room, "dev-admin")
				}
				if stats := h.SFUMetrics(); stats.ActivePeers != 1 || stats.ActiveTracks != 0 {
					t.Fatalf("source removal incomplete: %+v", stats)
				}
				if change == "source_rejoin" {
					// Keep the recipient incarnation unchanged, but publish
					// a fresh real track with the same wire track identity.
					h.mu.Lock()
					var old []outboundFrame
					for len(c.Send) > 0 {
						old = append(old, <-c.Send)
					}
					h.mu.Unlock()
					// A second independent ICE publication has its own
					// operation budget; the original peer already left.
					// No pending recipient read or write uses the old context.
					var cancelRejoin context.CancelFunc
					ctx, cancelRejoin = context.WithTimeout(context.Background(), 10*time.Second)
					defer cancelRejoin()
					startSFUOfferPublisher(t, ctx, h, admin, room)
					_, eventID = observeEvent(answerID)
					h.mu.Lock()
					for len(c.Send) > 0 {
						old = append(old, <-c.Send)
					}
					if len(old) > cap(c.Send) {
						h.mu.Unlock()
						t.Fatal("fixture queue overflow")
					}
					for _, queued := range old {
						c.Send <- queued
					}
					h.mu.Unlock()
					want = true
				}
			case "leave", "rejoin":
				retiredRecipient = h.sfu.CaptureDevicePeer(device)
				if retiredRecipient == (sfu.PeerRef{}) {
					t.Fatal("missing peer before retirement")
				}
				h.sfu.Leave(room, device)
				if h.SFUMetrics().ActivePeers != publishers {
					t.Fatal("peer not removed")
				}
				if change == "rejoin" {
					// Temporarily drain the old prefix; classify any late
					// callbacks by exact ref while observing the fresh peer.
					// Restore both prefixes in order with writer still paused.
					h.mu.Lock()
					var old []outboundFrame
					for len(c.Send) > 0 {
						old = append(old, <-c.Send)
					}
					h.mu.Unlock()
					for _, queued := range old {
						var env Envelope
						if err := json.Unmarshal(queued.payload, &env); err != nil {
							t.Fatal(err)
						}
						if env.Type == eventType {
							oldEvents[env.ID] = true
						}
					}
					pc = join()
					answerID, eventID = observeEvent("")
					h.mu.Lock()
					for len(c.Send) > 0 {
						old = append(old, <-c.Send)
					}
					if len(old) > cap(c.Send) {
						h.mu.Unlock()
						t.Fatal("fixture queue overflow")
					}
					for _, queued := range old {
						c.Send <- queued
					}
					h.mu.Unlock()
					want = true
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			if sourceSessionCase {
				// The Manager still has the original publisher and track.
				// This isolates persisted entitlement from eviction.
				if stats := h.SFUMetrics(); stats.ActivePeers != 2 || stats.ActiveTracks != 1 {
					t.Fatalf("source no longer admitted before delivery: %+v", stats)
				}
			}
			if change == "rejoin" {
				// Capture all old-ref event IDs before the ordered end
				// marker under the same queue publication lock. No frame
				// is discarded, including callbacks arriving after rejoin.
				h.mu.Lock()
				var held []outboundFrame
				for len(c.Send) > 0 {
					frame := <-c.Send
					held = append(held, frame)
					if frame.sfuPeer != nil && frame.sfuPeer.ref == retiredRecipient {
						var ev Envelope
						if err := json.Unmarshal(frame.payload, &ev); err != nil {
							h.mu.Unlock()
							t.Fatal(err)
						}
						if ev.Type == eventType {
							oldEvents[ev.ID] = true
						}
					}
				}
				for _, frame := range held {
					c.Send <- frame
				}
				wire, err := json.Marshal(Envelope{Type: "fixture.after"})
				if err != nil {
					h.mu.Unlock()
					t.Fatal(err)
				}
				sent, _ := c.trySend(outboundFrame{payload: wire})
				h.mu.Unlock()
				if !sent {
					t.Fatal("fixture end marker not queued")
				}
			} else {
				h.SendToDevice(device, "fixture.after", nil)
			}
			release()
			answerSeen, eventSeen, staleSeen := false, false, false
			eventCount := 0
			for {
				ev := read()
				if ev.Type == "fixture.after" {
					break
				}
				if ev.Type == eventType {
					eventCount++
					if (change == "rejoin" || change == "source_rejoin") && oldEvents[ev.ID] {
						staleSeen = true
					}
				}
				if ev.ID == answerID {
					answerSeen = true
					var p struct {
						SDP string `json:"sdp"`
					}
					if err := json.Unmarshal(ev.Payload, &p); err != nil {
						t.Fatal(err)
					}
					if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: p.SDP}); err != nil {
						t.Fatal(err)
					}
				}
				if ev.ID == eventID {
					eventSeen = true
					if want {
						if !answerSeen {
							t.Fatal("candidate arrived before surviving answer")
						}
						if eventType == "sfu.offer" {
							var p struct {
								RoomID string `json:"room_id"`
								SDP    string `json:"sdp"`
								Type   string `json:"type"`
							}
							if err := json.Unmarshal(ev.Payload, &p); err != nil || p.RoomID != room || p.Type != "offer" || p.SDP == "" {
								t.Fatalf("invalid server offer: %v", err)
							}
							if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: p.SDP}); err != nil {
								t.Fatal(err)
							}
							answer, err := pc.CreateAnswer(nil)
							if err != nil {
								t.Fatal(err)
							}
							if err := pc.SetLocalDescription(answer); err != nil {
								t.Fatal(err)
							}
							send("sfu.answer", map[string]any{"room_id": room, "sdp": answer.SDP})
							continue
						}
						if eventType == "sfu.peer_left" {
							var p map[string]any
							if err := json.Unmarshal(ev.Payload, &p); err != nil || len(p) != 4 || p["room_id"] != room || p["user_id"] != admin || p["device_id"] != "dev-admin" || p["peer_count"] != float64(1) {
								t.Fatalf("invalid departure notification: %v %v", p, err)
							}
							continue
						}
						if eventType == "sfu.track_meta" {
							var p map[string]any
							if err := json.Unmarshal(ev.Payload, &p); err != nil || len(p) != 6 || p["room_id"] != room || p["track_id"] != "dev-admin-fixture-audio" || p["stream_id"] != admin || p["user_id"] != admin || p["device_id"] != "dev-admin" || p["kind"] != "audio" {
								t.Fatalf("invalid track metadata: %v %v", p, err)
							}
							continue
						}
						if eventType == "sfu.telemetry" {
							var p map[string]any
							if err := json.Unmarshal(ev.Payload, &p); err != nil || len(p) != 11 || p["room_id"] != room || p["active_peers"] != float64(1) || p["active_tracks"] != float64(0) || p["senders_count"] != float64(0) {
								t.Fatalf("invalid telemetry: %v %v", p, err)
							}
							for _, key := range []string{"rx_packets", "rx_bytes", "forwarded_packets"} {
								if n, ok := p[key].(float64); !ok || n < 0 {
									t.Fatalf("invalid telemetry counter: %s=%v", key, p[key])
								}
							}
							for _, key := range []string{"ice_state", "conn_state", "selected_pair"} {
								if _, ok := p[key].(string); !ok {
									t.Fatalf("invalid telemetry state: %s=%v", key, p[key])
								}
							}
							if _, ok := p["direct_mux"].(bool); !ok {
								t.Fatal("invalid telemetry direct_mux")
							}
							continue
						}
						var p struct {
							RoomID    string                  `json:"room_id"`
							Candidate webrtc.ICECandidateInit `json:"candidate"`
						}
						if err := json.Unmarshal(ev.Payload, &p); err != nil || p.RoomID != room || p.Candidate.Candidate == "" {
							t.Fatalf("invalid candidate payload: %v", err)
						}
						if err := pc.AddICECandidate(p.Candidate); err != nil {
							t.Fatal(err)
						}
					}
				}
			}
			wantAnswer := want || sourceSessionCase || change == "source_leave" || change == "source_evicted"
			if answerSeen != wantAnswer {
				t.Errorf("answer delivered=%v want=%v", answerSeen, wantAnswer)
			}
			if eventSeen != want || staleSeen || (!want && eventCount != 0) {
				t.Errorf("%s delivery captured=%v stale=%v total=%d want=%v", eventType, eventSeen, staleSeen, eventCount, want)
			}
		})
	}
}

// Publish a real RTP track before subscriber admission, so the real Manager
// must generate a server-initiated offer when it attaches that track.
func startSFUOfferPublisher(t *testing.T, ctx context.Context, h *Hub, admin, room string, session ...string) {
	t.Helper()
	pc, err := webrtc.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pc.Close() })
	track, err := webrtc.NewTrackLocalStaticRTP(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus, ClockRate: 48000, Channels: 2}, "fixture-audio", "fixture-stream")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pc.AddTrack(track); err != nil {
		t.Fatal(err)
	}
	offer, err := pc.CreateOffer(nil)
	if err != nil {
		t.Fatal(err)
	}
	gathered := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(offer); err != nil {
		t.Fatal(err)
	}
	select {
	case <-gathered:
	case <-ctx.Done():
		t.Fatal("publisher gathering did not complete")
	}
	conn, closeConn := dialTestWS(t, func(w http.ResponseWriter, r *http.Request) {
		if len(session) > 0 {
			h.HandleWSWithOptions(w, r, admin, "dev-admin", "member", ClientOptions{SessionTokenHash: session[0]})
		} else {
			h.HandleWS(w, r, admin, "dev-admin", "admin")
		}
	})
	t.Cleanup(func() { _ = conn.CloseNow(); closeConn() })
	publisherCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	t.Cleanup(func() { cancel(); <-done })
	errors := make(chan error, 1)
	go func() {
		defer close(done)
		for {
			_, raw, err := conn.Read(publisherCtx)
			if err != nil {
				errors <- err
				return
			}
			var env Envelope
			if err := json.Unmarshal(raw, &env); err != nil {
				errors <- err
				return
			}
			switch env.Type {
			case "sfu.answer":
				var p struct {
					SDP string `json:"sdp"`
				}
				if err = json.Unmarshal(env.Payload, &p); err == nil {
					err = pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: p.SDP})
				}
			case "sfu.ice":
				var p struct {
					Candidate webrtc.ICECandidateInit `json:"candidate"`
				}
				if err = json.Unmarshal(env.Payload, &p); err == nil {
					err = pc.AddICECandidate(p.Candidate)
				}
			case "sfu.error":
				err = fmt.Errorf("publisher SFU rejected: %s", env.Payload)
			}
			if err != nil {
				errors <- err
				return
			}
		}
	}()
	payload, err := json.Marshal(map[string]any{"room_id": room, "sdp": pc.LocalDescription().SDP})
	if err != nil {
		t.Fatal(err)
	}
	wire, err := json.Marshal(Envelope{Type: "sfu.join", Payload: payload})
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.Write(ctx, websocket.MessageText, wire); err != nil {
		t.Fatal(err)
	}
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	var seq uint16
	for {
		select {
		case err := <-errors:
			t.Fatal(err)
		case <-ctx.Done():
			t.Fatal("publisher track not admitted")
		case <-ticker.C:
			seq++
			if err := track.WriteRTP(&rtp.Packet{Header: rtp.Header{Version: 2, SequenceNumber: seq, Timestamp: uint32(seq) * 960, SSRC: 1}, Payload: []byte{0xf8, 0xff, 0xfe}}); err != nil {
				t.Fatal(err)
			}
			if h.SFUMetrics().ActiveTracks == 1 {
				return
			}
		}
	}
}

// Inspect the queued response before the outbound gate can hide an admitted
// but unauthorized SDP mutation. The pong orders actual inbound dispatch.
func TestSFUInboundOfferPermissionTransport(t *testing.T) {
	for _, change := range []string{"voice", "text", "permission", "acl"} {
		t.Run(change, func(t *testing.T) {
			h, st, admin, user, _ := setupHubWithUsersAndChannels(t)
			t.Cleanup(h.CloseSFU)
			h.SetSFUICEServers([]webrtc.ICEServer{})
			const channel, room, device, session = "inbound-fixture", "room_inbound-fixture", "dev-bob", "inbound-fixture-session"
			kind := "voice"
			if change == "text" {
				kind = "text"
			}
			if err := st.CreateChannelWithACL(store.Channel{ChannelID: channel, Kind: kind, Name: channel, CreatedBy: admin, CreatedAt: 1, AllowedUsers: []string{admin, user}}); err != nil {
				t.Fatal(err)
			}
			if err := st.CreateSession(session, user, device, time.Now().Add(time.Hour).Unix()); err != nil {
				t.Fatal(err)
			}
			var armed atomic.Bool
			arrived, released := make(chan struct{}), make(chan struct{})
			var once sync.Once
			release := func() { once.Do(func() { close(released) }) }
			conn, closeConn := dialTestWS(t, func(w http.ResponseWriter, r *http.Request) {
				h.HandleWSWithOptions(w, r, user, device, "member", ClientOptions{SessionTokenHash: session, ValidateMCPLive: func() ([]string, []string, error) {
					if armed.CompareAndSwap(true, false) {
						close(arrived)
						select {
						case <-released:
						case <-r.Context().Done():
							return nil, nil, r.Context().Err()
						}
					}
					return nil, nil, nil
				}})
			})
			defer closeConn()
			defer release()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			send := func(typ, id string, payload any) {
				t.Helper()
				raw, err := json.Marshal(payload)
				if err != nil {
					t.Fatal(err)
				}
				wire, err := json.Marshal(Envelope{Type: typ, ID: id, Payload: raw})
				if err != nil {
					t.Fatal(err)
				}
				if err := conn.Write(ctx, websocket.MessageText, wire); err != nil {
					t.Fatal(err)
				}
			}
			read := func() Envelope {
				t.Helper()
				_, raw, err := conn.Read(ctx)
				if err != nil {
					t.Fatal(err)
				}
				var ev Envelope
				if err := json.Unmarshal(raw, &ev); err != nil {
					t.Fatal(err)
				}
				return ev
			}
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
			send("sfu.join", "join", map[string]any{"room_id": room, "sdp": offer.SDP})
			accept := func(ev Envelope) {
				t.Helper()
				var p struct {
					RoomID string `json:"room_id"`
					SDP    string `json:"sdp"`
				}
				if err := json.Unmarshal(ev.Payload, &p); err != nil || p.RoomID != room || p.SDP == "" {
					t.Fatal("invalid SDP answer")
				}
				if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: p.SDP}); err != nil {
					t.Fatal(err)
				}
			}
			for {
				ev := read()
				if ev.Type == "sfu.error" {
					t.Fatalf("join denied: %s", ev.Payload)
				}
				if ev.Type == "sfu.answer" {
					accept(ev)
					break
				}
			}
			send("ping", "ready", nil)
			for ev := read(); ev.Type != "pong" || ev.ID != "ready"; ev = read() {
			}
			h.mu.RLock()
			c := h.clients[device]
			h.mu.RUnlock()
			if c == nil || h.SFUMetrics().ActivePeers != 1 {
				t.Fatal("peer not admitted")
			}
			armed.Store(true)
			h.SendToDevice(device, "fixture.before", nil)
			select {
			case <-arrived:
			case <-ctx.Done():
				t.Fatal("writer barrier missing")
			}
			switch change {
			case "permission":
				_, err = st.UpdateUserPermissions(user, map[string]bool{"can_use_voice": false})
			case "acl":
				err = st.UpdateChannel(channel, channel, []string{admin})
			}
			if err != nil {
				t.Fatal(err)
			}
			next, err := pc.CreateOffer(&webrtc.OfferOptions{ICERestart: true})
			if err != nil {
				t.Fatal(err)
			}
			if err := pc.SetLocalDescription(next); err != nil {
				t.Fatal(err)
			}
			send("sfu.offer", "restart", map[string]any{"room_id": room, "sdp": next.SDP})
			send("ping", "dispatched", nil)
			var answers, denials int
			for {
				select {
				case f := <-c.Send:
					var ev Envelope
					if err := json.Unmarshal(f.payload, &ev); err != nil {
						t.Fatal(err)
					}
					if ev.Type == "sfu.answer" {
						answers++
						accept(ev)
					}
					if ev.Type == "sfu.error" {
						denials++
					}
					if ev.Type == "pong" && ev.ID == "dispatched" {
						goto checked
					}
				case <-ctx.Done():
					t.Fatal("inbound dispatch marker missing")
				}
			}
		checked:
			want := change == "voice" || change == "text"
			if (answers == 1 && denials == 0) != want || (!want && (answers != 0 || denials != 1)) {
				t.Errorf("inbound offer processed=%d denials=%d want=%v", answers, denials, want)
			}
			if h.SFUMetrics().ActivePeers != 1 {
				t.Fatal("unrelated peer eviction")
			}
		})
	}
}

// Dispatch after the read-loop check, modeling a committed revocation in
// that interval. Observe actual admission, not merely the outbound answer.
func TestSFUInboundJoinCommitAuthority(t *testing.T) {
	testSFUInboundJoinAuthority(t, false)
}

func TestSFUJoinPublicationAuthority(t *testing.T) {
	testSFUInboundJoinAuthority(t, true)
}

func testSFUInboundJoinAuthority(t *testing.T, pending bool) {
	t.Helper()
	changes := []string{"valid", "permission", "acl", "expiry", "logout", "device", "disabled", "binding", "dm", "deleted", "malformed_acl", "storage_error"}
	if pending {
		changes = append(changes, "limit")
	}
	for _, change := range changes {
		t.Run(change, func(t *testing.T) {
			h, st, admin, user, _ := setupHubWithUsersAndChannels(t)
			t.Cleanup(h.CloseSFU)
			h.SetSFUICEServers([]webrtc.ICEServer{})
			const channel, room, device, session = "inbound-fixture", "room_inbound-fixture", "dev-bob", "inbound-fixture-session"
			if err := st.CreateChannelWithACL(store.Channel{ChannelID: channel, Kind: "voice", Name: channel, CreatedBy: admin, CreatedAt: 1, AllowedUsers: []string{admin, user}}); err != nil {
				t.Fatal(err)
			}
			if err := st.CreateSession(session, user, device, time.Now().Add(time.Hour).Unix()); err != nil {
				t.Fatal(err)
			}
			c := &Client{UserID: user, DeviceID: device, Role: "member", sessionTokenHash: session, Send: make(chan outboundFrame, 64)}
			if !pending {
				h.mu.Lock()
				h.clients[device] = c
				h.mu.Unlock()
				defer h.unregister(c)
			}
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
			mutate := func() {
				t.Helper()
				var err error
				switch change {
				case "permission":
					_, err = st.UpdateUserPermissions(user, map[string]bool{"can_use_voice": false})
				case "acl":
					err = st.UpdateChannel(channel, channel, []string{admin})
				case "expiry":
					_, err = st.DB.Exec("UPDATE sessions SET expires_at=1 WHERE token_hash=?", session)
				case "logout":
					_, err = st.DB.Exec("DELETE FROM sessions WHERE token_hash=?", session)
				case "device":
					err = st.RevokeDevice(user, device)
				case "disabled":
					err = st.DisableUser(user)
				case "binding":
					_, err = st.DB.Exec("UPDATE sessions SET user_id=?,device_id='dev-admin' WHERE token_hash=?", admin, session)
				case "dm":
					_, err = st.DB.Exec("UPDATE channels SET kind='dm' WHERE channel_id=?", channel)
				case "deleted":
					err = st.DeleteChannel(channel)
				case "malformed_acl":
					_, err = st.DB.Exec("UPDATE channels SET allowed_users='not-json' WHERE channel_id=?", channel)
				case "storage_error":
					_, err = st.DB.Exec("ALTER TABLE channels RENAME TO unavailable_channels")
				case "limit":
					_, err = st.DB.Exec("UPDATE channels SET max_participants=3 WHERE channel_id=?", channel)
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			raw, err := json.Marshal(map[string]any{"room_id": room, "sdp": offer.SDP})
			if err != nil {
				t.Fatal(err)
			}
			if pending {
				ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
				defer cancel()
				entered, release, registered := make(chan struct{}), make(chan struct{}), make(chan bool, 1)
				var once sync.Once
				resume := func() { once.Do(func() { close(release) }) }
				h.sfu.SetICEServersProvider(func() []webrtc.ICEServer {
					close(entered)
					select {
					case <-release:
					case <-ctx.Done():
					}
					return nil
				})
				conn, closeConn := dialTestWS(t, func(w http.ResponseWriter, r *http.Request) {
					socket, err := websocket.Accept(w, r, nil)
					if err != nil {
						registered <- false
						return
					}
					c.Conn = socket
					if !h.register(c, nil) {
						registered <- false
						_ = socket.CloseNow()
						return
					}
					defer h.unregister(c)
					registered <- true
					// Observe the actual read loop and outbound queue.
					// No writer can hide an incorrectly admitted peer.
					h.readLoop(r.Context(), c)
				})
				defer closeConn()
				defer resume()
				select {
				case ok := <-registered:
					if !ok {
						t.Fatal("registration failed")
					}
				case <-ctx.Done():
					t.Fatal("registration timed out")
				}
				wire, err := json.Marshal(Envelope{Type: "sfu.join", Payload: raw})
				if err != nil {
					t.Fatal(err)
				}
				if err := conn.Write(ctx, websocket.MessageText, wire); err != nil {
					t.Fatal(err)
				}
				select {
				case <-entered:
				case <-ctx.Done():
					t.Fatal("join did not reach provider")
				}
				mutate()
				resume()
				for {
					select {
					case frame, ok := <-c.Send:
						if !ok {
							t.Fatal("outbound queue closed")
						}
						var ev Envelope
						if err := json.Unmarshal(frame.payload, &ev); err != nil {
							t.Fatal(err)
						}
						if ev.Type != "sfu.answer" && ev.Type != "sfu.error" {
							continue
						}
						want := change == "valid"
						peers := h.SFUMetrics().ActivePeers
						if want {
							if ev.Type != "sfu.answer" || peers != 1 {
								t.Fatalf("valid publication rejected: peers=%d type=%s", peers, ev.Type)
							}
							var p struct {
								SDP string `json:"sdp"`
							}
							if err := json.Unmarshal(ev.Payload, &p); err != nil {
								t.Fatal(err)
							}
							if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: p.SDP}); err != nil {
								t.Fatal(err)
							}
						} else if ev.Type != "sfu.error" || peers != 0 {
							t.Errorf("revoked publication admitted: peers=%d type=%s", peers, ev.Type)
						}
						return
					case <-ctx.Done():
						t.Fatal("join response timed out")
					}
				}
			}
			mutate()
			h.handleMessage(c, Envelope{Type: "sfu.join", Payload: raw})
			want := change == "valid"
			answers := 0
			for _, ev := range drainClientEvents(c) {
				if ev.Type == "sfu.answer" {
					answers++
				}
			}
			peers := h.SFUMetrics().ActivePeers
			if (peers == 1 && answers == 1) != want || (!want && (peers != 0 || answers != 0)) {
				t.Errorf("inbound join admitted=%d answers=%d want=%v", peers, answers, want)
			}
		})
	}
}

func TestSFUInboundAnswerPermissionTransport(t *testing.T) {
	testSFUInboundAnswer(t, []string{"valid", "permission", "same-session", "different-session", "revoked-original"})
}

func TestSFUAnswerRequiresCurrentSocket(t *testing.T) {
	testSFUInboundAnswer(t, []string{"stale-same-session", "stale-different-session"})
}

func testSFUInboundAnswer(t *testing.T, changes []string) {
	t.Helper()
	for _, change := range changes {
		t.Run(change, func(t *testing.T) {
			h, st, admin, user, _ := setupHubWithUsersAndChannels(t)
			t.Cleanup(h.CloseSFU)
			h.SetSFUICEServers([]webrtc.ICEServer{})
			const channel, room, device, session = "answer-fixture", "room_answer-fixture", "dev-bob", "answer-fixture-session"
			if err := st.CreateChannelWithACL(store.Channel{ChannelID: channel, Kind: "voice", Name: channel, CreatedBy: admin, CreatedAt: 1, AllowedUsers: []string{admin, user}}); err != nil {
				t.Fatal(err)
			}
			if err := st.CreateSession(session, user, device, time.Now().Add(time.Hour).Unix()); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			startSFUOfferPublisher(t, ctx, h, admin, room)
			stale := strings.HasPrefix(change, "stale-")
			entered, release, oldDone := make(chan struct{}), make(chan struct{}), make(chan struct{})
			registered := make(chan *Client, 1)
			var armed atomic.Bool
			var once sync.Once
			resume := func() { once.Do(func() { close(release) }) }
			conn, closeConn := dialTestWS(t, func(w http.ResponseWriter, r *http.Request) {
				if !stale {
					h.HandleWSWithOptions(w, r, user, device, "member", ClientOptions{SessionTokenHash: session})
					return
				}
				// Only the read loop uses this validation barrier. Observe
				// actual queued SDP before dispatch, without a writer racing it.
				defer close(oldDone)
				socket, err := websocket.Accept(w, r, nil)
				if err != nil {
					registered <- nil
					return
				}
				c := &Client{UserID: user, DeviceID: device, Role: "member", sessionTokenHash: session, Conn: socket, Send: make(chan outboundFrame, 64),
					validateMCPLive: func() ([]string, []string, error) {
						if armed.CompareAndSwap(true, false) {
							close(entered)
							select {
							case <-release:
							case <-ctx.Done():
								return nil, nil, ctx.Err()
							}
						}
						return nil, nil, nil
					},
				}
				if !h.register(c, nil) {
					registered <- nil
					_ = socket.CloseNow()
					return
				}
				defer h.unregister(c)
				registered <- c
				h.readLoop(r.Context(), c)
			})
			defer closeConn()
			defer resume()
			var originalClient *Client
			if stale {
				select {
				case originalClient = <-registered:
					if originalClient == nil {
						t.Fatal("old registration failed")
					}
				case <-ctx.Done():
					t.Fatal("registration timed out")
				}
			}
			send := func(typ, id string, payload any) {
				t.Helper()
				p, err := json.Marshal(payload)
				if err != nil {
					t.Fatal(err)
				}
				raw, err := json.Marshal(Envelope{Type: typ, ID: id, Payload: p})
				if err != nil {
					t.Fatal(err)
				}
				if err := conn.Write(ctx, websocket.MessageText, raw); err != nil {
					t.Fatal(err)
				}
			}
			read := func() Envelope {
				t.Helper()
				var raw []byte
				if originalClient != nil {
					select {
					case frame, ok := <-originalClient.Send:
						if !ok {
							t.Fatal("original queue closed")
						}
						raw = frame.payload
					case <-ctx.Done():
						t.Fatal("original queue timed out")
					}
				} else {
					_, data, err := conn.Read(ctx)
					if err != nil {
						t.Fatal(err)
					}
					raw = data
				}
				var ev Envelope
				if err := json.Unmarshal(raw, &ev); err != nil {
					t.Fatal(err)
				}
				return ev
			}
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
			send("sfu.join", "join", map[string]any{"room_id": room, "sdp": offer.SDP})
			gotInitial := false
			var answer webrtc.SessionDescription
			for {
				ev := read()
				if ev.Type == "sfu.error" {
					t.Fatalf("join denied: %s", ev.Payload)
				}
				if ev.Type != "sfu.answer" && ev.Type != "sfu.offer" {
					continue
				}
				var p struct {
					RoomID string `json:"room_id"`
					SDP    string `json:"sdp"`
				}
				if err := json.Unmarshal(ev.Payload, &p); err != nil || p.RoomID != room || p.SDP == "" {
					t.Fatal("invalid handshake")
				}
				typ := webrtc.SDPTypeAnswer
				if ev.Type == "sfu.offer" {
					if !gotInitial {
						t.Fatal("offer before initial answer")
					}
					typ = webrtc.SDPTypeOffer
				}
				if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: typ, SDP: p.SDP}); err != nil {
					t.Fatal(err)
				}
				if typ == webrtc.SDPTypeAnswer {
					gotInitial = true
					continue
				}
				answer, err = pc.CreateAnswer(nil)
				if err != nil {
					t.Fatal(err)
				}
				if err := pc.SetLocalDescription(answer); err != nil {
					t.Fatal(err)
				}
				break
			}
			if stale {
				armed.Store(true)
				send("sfu.answer", "in-flight", map[string]any{"room_id": room, "sdp": answer.SDP})
				select {
				case <-entered:
				case <-ctx.Done():
					t.Fatal("old answer did not enter barrier")
				}
			}
			if stale || change == "same-session" || change == "different-session" || change == "revoked-original" {
				old := conn
				drained := make(chan struct{})
				go func() {
					defer close(drained)
					for {
						if _, _, err := old.Read(ctx); err != nil {
							return
						}
					}
				}()
				hash := session
				if change != "same-session" && change != "stale-same-session" {
					hash = "answer-replacement-session"
					if err := st.CreateSession(hash, user, device, time.Now().Add(time.Hour).Unix()); err != nil {
						t.Fatal(err)
					}
				}
				if change == "revoked-original" {
					if _, err := st.DB.Exec("DELETE FROM sessions WHERE token_hash=?", session); err != nil {
						t.Fatal(err)
					}
				}
				fresh, closeFresh := dialTestWS(t, func(w http.ResponseWriter, r *http.Request) {
					h.HandleWSWithOptions(w, r, user, device, "member", ClientOptions{SessionTokenHash: hash})
				})
				defer closeFresh()
				conn = fresh
				originalClient = nil
				send("ping", "replacement-ready", nil)
				for ev := read(); ev.Type != "pong" || ev.ID != "replacement-ready"; ev = read() {
				}
				select {
				case <-drained:
				case <-ctx.Done():
					t.Fatal("original socket did not close")
				}
				if stale {
					ref := h.sfu.CaptureDevicePeer(device)
					if !h.sfu.IsCurrentPeerForSession(ref, room, user, device, session) {
						t.Fatal("original admitted peer not retained")
					}
					select {
					case <-oldDone:
						t.Fatal("old dispatch did not remain paused")
					default:
					}
					resume()
					select {
					case <-oldDone:
					case <-ctx.Done():
						t.Fatal("old dispatch did not complete")
					}
					if h.SFUMetrics().ActivePeers != 2 || !h.sfu.IsCurrentPeerForSession(ref, room, user, device, session) {
						t.Fatal("unexpected peer replacement or eviction")
					}
					// The pending answer must remain applicable exactly once.
					// The existing current/reconnect controls exercise the
					// authorized WebSocket path using identical negotiation.
					if err := h.sfu.HandleAnswer(room, device, answer.SDP); err != nil {
						t.Errorf("stale socket consumed pending answer: %v", err)
					}
					return
				}
			}
			if change == "permission" {
				if _, err := st.UpdateUserPermissions(user, map[string]bool{"can_use_voice": false}); err != nil {
					t.Fatal(err)
				}
			}
			send("sfu.answer", "answer", map[string]any{"room_id": room, "sdp": answer.SDP})
			send("ping", "dispatched", nil)
			for ev := read(); ev.Type != "pong" || ev.ID != "dispatched"; ev = read() {
			}
			if h.SFUMetrics().ActivePeers != 2 {
				t.Fatal("unexpected peer eviction")
			}
			// Pion accepts this exact pending answer once. If dispatch applied
			// it, repeating the answer in stable state fails. After a denied
			// dispatch, a trusted positive control must still be able to apply it.
			if change == "permission" {
				if _, err := st.UpdateUserPermissions(user, map[string]bool{"can_use_voice": true}); err != nil {
					t.Fatal(err)
				}
			}
			err = h.sfu.HandleAnswer(room, device, answer.SDP)
			wantConsumed := change == "valid" || change == "same-session"
			if (err != nil) != wantConsumed {
				t.Errorf("inbound answer already consumed=%v want=%v err=%v", err != nil, wantConsumed, err)
			}
		})
	}
}

// A replacement WebSocket for the same device may retain the peer only
// when it uses the original admitting session. A different valid session
// must establish its own peer, not mutate the existing peer via an offer.
func TestSFUInboundOfferSessionReconnect(t *testing.T) {
	for _, tc := range []struct{ change, mode string }{
		{"same-session", "room"}, {"different-session", "room"}, {"revoked-original", "room"},
		{"same-session", "fallback"}, {"different-session", "fallback"}, {"revoked-original", "fallback"},
	} {
		change := tc.change
		t.Run(change+"/"+tc.mode, func(t *testing.T) {
			h, st, admin, user, _ := setupHubWithUsersAndChannels(t)
			t.Cleanup(h.CloseSFU)
			h.SetSFUICEServers([]webrtc.ICEServer{})
			const room, device, original, replacement = "room_general", "dev-bob", "offer-original", "offer-replacement"
			if err := st.CreateSession(original, user, device, time.Now().Add(time.Hour).Unix()); err != nil {
				t.Fatal(err)
			}
			if err := st.CreateSession(replacement, user, device, time.Now().Add(time.Hour).Unix()); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			connect := func(hash string) (*websocket.Conn, func()) {
				t.Helper()
				return dialTestWS(t, func(w http.ResponseWriter, r *http.Request) {
					h.HandleWSWithOptions(w, r, user, device, "member", ClientOptions{SessionTokenHash: hash})
				})
			}
			send := func(conn *websocket.Conn, typ, id string, payload any) {
				t.Helper()
				p, err := json.Marshal(payload)
				if err != nil {
					t.Fatal(err)
				}
				raw, err := json.Marshal(Envelope{Type: typ, ID: id, Payload: p})
				if err != nil {
					t.Fatal(err)
				}
				if err := conn.Write(ctx, websocket.MessageText, raw); err != nil {
					t.Fatal(err)
				}
			}
			read := func(conn *websocket.Conn) Envelope {
				t.Helper()
				_, raw, err := conn.Read(ctx)
				if err != nil {
					t.Fatal(err)
				}
				var ev Envelope
				if err := json.Unmarshal(raw, &ev); err != nil {
					t.Fatal(err)
				}
				return ev
			}
			newPC := func() *webrtc.PeerConnection {
				t.Helper()
				pc, err := webrtc.NewPeerConnection(webrtc.Configuration{})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = pc.Close() })
				if _, err := pc.AddTransceiverFromKind(webrtc.RTPCodecTypeAudio, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionRecvonly}); err != nil {
					t.Fatal(err)
				}
				return pc
			}
			makeOffer := func(pc *webrtc.PeerConnection, restart bool) string {
				t.Helper()
				o, err := pc.CreateOffer(&webrtc.OfferOptions{ICERestart: restart})
				if err != nil {
					t.Fatal(err)
				}
				if err := pc.SetLocalDescription(o); err != nil {
					t.Fatal(err)
				}
				return o.SDP
			}
			accept := func(pc *webrtc.PeerConnection, ev Envelope) {
				t.Helper()
				var p struct {
					RoomID string `json:"room_id"`
					SDP    string `json:"sdp"`
				}
				if err := json.Unmarshal(ev.Payload, &p); err != nil || p.RoomID != room || p.SDP == "" {
					t.Fatal("invalid answer")
				}
				if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: p.SDP}); err != nil {
					t.Fatal(err)
				}
			}
			join := func(conn *websocket.Conn, pc *webrtc.PeerConnection) {
				t.Helper()
				send(conn, "sfu.join", "join", map[string]any{"room_id": room, "sdp": makeOffer(pc, false)})
				for {
					ev := read(conn)
					if ev.Type == "sfu.error" {
						t.Fatalf("join denied: %s", ev.Payload)
					}
					if ev.Type == "sfu.answer" {
						accept(pc, ev)
						break
					}
				}
				send(conn, "ping", "join-complete", nil)
				for ev := read(conn); ev.Type != "pong" || ev.ID != "join-complete"; ev = read(conn) {
				}
				if h.SFUMetrics().ActivePeers != 1 {
					t.Fatal("expected one peer")
				}
			}
			old, closeOld := connect(original)
			defer closeOld()
			pc := newPC()
			join(old, pc)
			// Keep reading until the actual server replacement close completes.
			drained := make(chan struct{})
			go func() {
				defer close(drained)
				for {
					if _, _, err := old.Read(ctx); err != nil {
						return
					}
				}
			}()
			hash := original
			if change != "same-session" {
				hash = replacement
			}
			if change == "revoked-original" {
				if _, err := st.DB.Exec("DELETE FROM sessions WHERE token_hash=?", original); err != nil {
					t.Fatal(err)
				}
			}
			conn, closeConn := connect(hash)
			defer closeConn()
			send(conn, "ping", "replacement-ready", nil)
			for ev := read(conn); ev.Type != "pong" || ev.ID != "replacement-ready"; ev = read(conn) {
			}
			select {
			case <-drained:
			case <-ctx.Done():
				t.Fatal("old socket did not close")
			}
			if h.SFUMetrics().ActivePeers != 1 {
				t.Fatal("replacement socket unexpectedly evicted peer")
			}
			// Cause a real Manager departure after the replacement socket
			// is registered. An ordered marker observes the actual writer
			// decision, not a synthetic event or a timer.
			departure := func(want bool) {
				t.Helper()
				source := newPC()
				answer, count, ref, err := h.sfu.JoinWithLimitRef(room, admin, "dev-admin", makeOffer(source, false), 10)
				if err != nil || count != 2 {
					t.Fatalf("source join count=%d err=%v", count, err)
				}
				if err := source.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer}); err != nil {
					t.Fatal(err)
				}
				h.sfu.OnJoinAnswerSentForPeer(room, "dev-admin", ref)
				h.sfu.Leave(room, "dev-admin")
				h.SendToDevice(device, "fixture.departure-complete", nil)
				seen := 0
				for {
					ev := read(conn)
					if ev.Type == "fixture.departure-complete" {
						break
					}
					if ev.Type == "sfu.peer_left" {
						seen++
						var p map[string]any
						if err := json.Unmarshal(ev.Payload, &p); err != nil || len(p) != 4 || p["room_id"] != room || p["user_id"] != admin || p["device_id"] != "dev-admin" || p["peer_count"] != float64(1) {
							t.Fatal("invalid departure event")
						}
					}
				}
				if (seen == 1) != want || (!want && seen != 0) {
					t.Errorf("outbound departure crossed session binding: seen=%d want=%v", seen, want)
				}
				if h.SFUMetrics().ActivePeers != 1 {
					t.Fatal("unexpected recipient eviction")
				}
			}
			departure(change == "same-session")
			restart := func(pc *webrtc.PeerConnection, want bool) {
				t.Helper()
				send(conn, "sfu.offer", "restart", map[string]any{"room_id": room, "sdp": makeOffer(pc, true)})
				send(conn, "ping", "restart-complete", nil)
				answers, rejoins := 0, 0
				for {
					ev := read(conn)
					switch ev.Type {
					case "sfu.answer":
						answers++
						accept(pc, ev)
					case "sfu.rejoin_required":
						var p map[string]any
						if err := json.Unmarshal(ev.Payload, &p); err != nil || p["room_id"] != room || p["reason"] != "peer_missing" {
							t.Fatal("unexpected recovery control")
						}
						rejoins++
					case "sfu.error":
						t.Fatalf("unexpected error: %s", ev.Payload)
					}
					if ev.Type == "pong" && ev.ID == "restart-complete" {
						break
					}
				}
				if (answers == 1 && rejoins == 0) != want || (!want && (answers != 0 || rejoins != 1)) {
					t.Errorf("offer crossed session binding: answers=%d rejoins=%d want=%v", answers, rejoins, want)
				}
			}
			restart(pc, change == "same-session")
			leave := func(wantPeers int) {
				t.Helper()
				payload := map[string]any{}
				if tc.mode == "room" {
					payload["room_id"] = room
				}
				send(conn, "sfu.leave", "leave", payload)
				send(conn, "ping", "leave-complete", nil)
				for ev := read(conn); ev.Type != "pong" || ev.ID != "leave-complete"; ev = read(conn) {
				}
				if got := h.SFUMetrics().ActivePeers; got != wantPeers {
					t.Errorf("leave crossed session binding: peers=%d want=%d", got, wantPeers)
				}
			}
			if change != "same-session" {
				leave(1)
				fresh := newPC()
				join(conn, fresh)
				restart(fresh, true)
				departure(true)
			}
			// A user who lost voice permission must still be able to
			// relinquish their own peer; leave does not grant room access.
			if _, err := st.UpdateUserPermissions(user, map[string]bool{"can_use_voice": false}); err != nil {
				t.Fatal(err)
			}
			leave(0)
			leave(0)
		})
	}
}

func TestSFUInboundICESessionTransport(t *testing.T) {
	for _, change := range []string{"same-session", "different-session", "revoked-original", "permission"} {
		t.Run(change, func(t *testing.T) {
			h, st, _, user, _ := setupHubWithUsersAndChannels(t)
			t.Cleanup(h.CloseSFU)
			h.SetSFUICEServers([]webrtc.ICEServer{})
			// Real UDP on loopback only; do not contact external ICE servers.
			var se webrtc.SettingEngine
			se.SetIncludeLoopbackCandidate(true)
			se.SetIPFilter(func(ip net.IP) bool { return ip.IsLoopback() })
			se.SetNetworkTypes([]webrtc.NetworkType{webrtc.NetworkTypeUDP4})
			h.sfu.SetWebRTCAPI(webrtc.NewAPI(webrtc.WithSettingEngine(se)))
			const room, device, original, replacement = "room_general", "dev-bob", "offer-original", "offer-replacement"
			if err := st.CreateSession(original, user, device, time.Now().Add(time.Hour).Unix()); err != nil {
				t.Fatal(err)
			}
			if err := st.CreateSession(replacement, user, device, time.Now().Add(time.Hour).Unix()); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			connect := func(hash string) (*websocket.Conn, func()) {
				t.Helper()
				return dialTestWS(t, func(w http.ResponseWriter, r *http.Request) {
					h.HandleWSWithOptions(w, r, user, device, "member", ClientOptions{SessionTokenHash: hash})
				})
			}
			send := func(conn *websocket.Conn, typ, id string, payload any) {
				t.Helper()
				p, err := json.Marshal(payload)
				if err != nil {
					t.Fatal(err)
				}
				raw, err := json.Marshal(Envelope{Type: typ, ID: id, Payload: p})
				if err != nil {
					t.Fatal(err)
				}
				if err := conn.Write(ctx, websocket.MessageText, raw); err != nil {
					t.Fatal(err)
				}
			}
			read := func(conn *websocket.Conn) Envelope {
				t.Helper()
				_, raw, err := conn.Read(ctx)
				if err != nil {
					t.Fatal(err)
				}
				var ev Envelope
				if err := json.Unmarshal(raw, &ev); err != nil {
					t.Fatal(err)
				}
				return ev
			}
			newPC := func() *webrtc.PeerConnection {
				t.Helper()
				pc, err := webrtc.NewPeerConnection(webrtc.Configuration{})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = pc.Close() })
				if _, err := pc.AddTransceiverFromKind(webrtc.RTPCodecTypeAudio, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionRecvonly}); err != nil {
					t.Fatal(err)
				}
				return pc
			}
			makeOffer := func(pc *webrtc.PeerConnection, restart bool) string {
				t.Helper()
				o, err := pc.CreateOffer(&webrtc.OfferOptions{ICERestart: restart})
				if err != nil {
					t.Fatal(err)
				}
				if err := pc.SetLocalDescription(o); err != nil {
					t.Fatal(err)
				}
				if strings.Contains(o.SDP, "a=candidate:") {
					t.Fatal("offer unexpectedly embeds a candidate")
				}
				return o.SDP
			}
			accept := func(pc *webrtc.PeerConnection, ev Envelope) {
				t.Helper()
				var p struct {
					RoomID string `json:"room_id"`
					SDP    string `json:"sdp"`
				}
				if err := json.Unmarshal(ev.Payload, &p); err != nil || p.RoomID != room || p.SDP == "" {
					t.Fatal("invalid answer")
				}
				// Do not install the answer on the client: no client-side
				// connectivity checks can independently seed the server agent.
			}
			join := func(conn *websocket.Conn, pc *webrtc.PeerConnection) {
				t.Helper()
				send(conn, "sfu.join", "join", map[string]any{"room_id": room, "sdp": makeOffer(pc, false)})
				for {
					ev := read(conn)
					if ev.Type == "sfu.error" {
						t.Fatalf("join denied: %s", ev.Payload)
					}
					if ev.Type == "sfu.answer" {
						accept(pc, ev)
						break
					}
				}
				send(conn, "ping", "join-complete", nil)
				for ev := read(conn); ev.Type != "pong" || ev.ID != "join-complete"; ev = read(conn) {
				}
				if h.SFUMetrics().ActivePeers != 1 {
					t.Fatal("expected one peer")
				}
			}
			old, closeOld := connect(original)
			defer closeOld()
			pc := newPC()
			join(old, pc)
			// Keep reading until the actual server replacement close completes.
			drained := make(chan struct{})
			go func() {
				defer close(drained)
				for {
					if _, _, err := old.Read(ctx); err != nil {
						return
					}
				}
			}()
			hash := original
			if change == "different-session" || change == "revoked-original" {
				hash = replacement
			}
			if change == "revoked-original" {
				if _, err := st.DB.Exec("DELETE FROM sessions WHERE token_hash=?", original); err != nil {
					t.Fatal(err)
				}
			}
			conn, closeConn := connect(hash)
			defer closeConn()
			send(conn, "ping", "replacement-ready", nil)
			for ev := read(conn); ev.Type != "pong" || ev.ID != "replacement-ready"; ev = read(conn) {
			}
			select {
			case <-drained:
			case <-ctx.Done():
				t.Fatal("old socket did not close")
			}
			if h.SFUMetrics().ActivePeers != 1 {
				t.Fatal("replacement socket unexpectedly evicted peer")
			}
			if change == "permission" {
				if _, err := st.UpdateUserPermissions(user, map[string]bool{"can_use_voice": false}); err != nil {
					t.Fatal(err)
				}
			}
			probe, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
			if err != nil {
				t.Fatal(err)
			}
			defer probe.Close()
			candidate := webrtc.ICECandidateInit{Candidate: fmt.Sprintf("candidate:1 1 udp 2130706431 127.0.0.1 %d typ host", probe.LocalAddr().(*net.UDPAddr).Port)}
			send(conn, "sfu.ice", "candidate", map[string]any{"room_id": room, "candidate": candidate})
			send(conn, "ping", "ice-dispatched", nil)
			for ev := read(conn); ev.Type != "pong" || ev.ID != "ice-dispatched"; ev = read(conn) {
			}
			// Observe actual ICE binding requests on a private UDP socket,
			// rather than trusting absence of an outbound WS response.
			observed := func(window time.Duration) bool {
				t.Helper()
				if err := probe.SetReadDeadline(time.Now().Add(window)); err != nil {
					t.Fatal(err)
				}
				buf := make([]byte, 2048)
				n, _, err := probe.ReadFromUDP(buf)
				if err != nil {
					var ne net.Error
					if errors.As(err, &ne) && ne.Timeout() {
						return false
					}
					t.Fatal(err)
				}
				msg := &stun.Message{Raw: append([]byte(nil), buf[:n]...)}
				if err := msg.Decode(); err != nil || msg.Type != stun.BindingRequest {
					t.Fatalf("unexpected probe packet: %v", err)
				}
				return true
			}
			want := change == "same-session"
			got := observed(time.Second)
			if got != want {
				t.Errorf("inbound ICE emitted binding request=%v want=%v", got, want)
			}
			if !want && !got {
				// Exact same candidate and peer, trusted positive control:
				// failure here invalidates the negative observation.
				if err := h.sfu.AddICECandidate(room, device, candidate); err != nil {
					t.Fatal(err)
				}
				if !observed(3 * time.Second) {
					t.Fatal("positive ICE probe did not receive a binding request")
				}
			}
		})
	}
}

// Hold the old close handshake open on a real WebSocket transport while
// a replacement socket establishes a new peer. The close frame is the
// deterministic barrier, not a sleep or a production test hook.
func TestSFUDisconnectKeepsReplacementPeer(t *testing.T) {
	testDisconnectKeepsReplacement(t, false)
}

func TestVoiceDisconnectKeepsReplacementRoster(t *testing.T) {
	testDisconnectKeepsReplacement(t, true)
}

func testDisconnectKeepsReplacement(t *testing.T, withVoice bool) {
	t.Helper()
	for _, change := range []string{"no-replacement", "same-session", "different-session"} {
		t.Run(change, func(t *testing.T) {
			h, st, admin, user, _ := setupHubWithUsersAndChannels(t)
			t.Cleanup(h.CloseSFU)
			h.SetSFUICEServers([]webrtc.ICEServer{})
			const channel, device, original, replacement = "voice-disconnect", "dev-bob", "disconnect-original", "disconnect-new"
			room := "room_general"
			if withVoice {
				room = "room_" + channel
				if err := st.CreateChannel(store.Channel{ChannelID: channel, Name: "Disconnect fixture", Kind: "voice", CreatedBy: admin, CreatedAt: time.Now().Unix()}); err != nil {
					t.Fatal(err)
				}
			}
			roster := func() []VoiceRoomSnapshot { return h.VoiceRoomsSnapshotForUser(user, "member") }
			checkRoster := func(want int, muted bool) {
				t.Helper()
				if !withVoice {
					return
				}
				rooms := roster()
				if len(rooms) != want {
					t.Errorf("disconnect removed wrong voice roster: rooms=%d want=%d", len(rooms), want)
					return
				}
				if want == 1 && (rooms[0].ChannelID != channel || len(rooms[0].Participants) != 1 || rooms[0].Participants[0].DeviceID != device || rooms[0].Participants[0].UserID != user || rooms[0].Participants[0].Muted != muted || !rooms[0].Participants[0].MediaE2EE) {
					t.Errorf("unexpected voice roster: %+v", rooms)
				}
			}
			for _, hash := range []string{original, replacement} {
				if err := st.CreateSession(hash, user, device, time.Now().Add(time.Hour).Unix()); err != nil {
					t.Fatal(err)
				}
			}
			begin, done := make(chan struct{}), make(chan struct{})
			registered := make(chan bool, 1)
			var startOnce sync.Once
			start := func() { startOnce.Do(func() { close(begin) }) }
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				defer close(done)
				conn, err := websocket.Accept(w, r, nil)
				if err != nil {
					registered <- false
					return
				}
				c := &Client{UserID: user, DeviceID: device, Role: "member", sessionTokenHash: original, Conn: conn, Send: make(chan outboundFrame, 64)}
				ok := h.register(c, nil)
				if !ok {
					registered <- false
					_ = conn.CloseNow()
					return
				}
				if withVoice {
					h.handleVoiceJoin(c, channel, false, false, false, false, true)
				}
				registered <- true
				<-begin
				h.unregister(c)
			}))
			defer srv.Close()
			defer start()
			raw, err := net.DialTimeout("tcp", strings.TrimPrefix(srv.URL, "http://"), 3*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			defer raw.Close()
			if err := raw.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
				t.Fatal(err)
			}
			var nonce [16]byte
			if _, err := rand.Read(nonce[:]); err != nil {
				t.Fatal(err)
			}
			if _, err := fmt.Fprintf(raw, "GET / HTTP/1.1\r\nHost: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: %s\r\n\r\n", strings.TrimPrefix(srv.URL, "http://"), base64.StdEncoding.EncodeToString(nonce[:])); err != nil {
				t.Fatal(err)
			}
			reader := bufio.NewReader(raw)
			response, err := http.ReadResponse(reader, &http.Request{Method: "GET"})
			if err != nil || response.StatusCode != 101 {
				t.Fatalf("WebSocket upgrade failed: %v", err)
			}
			select {
			case ok := <-registered:
				if !ok {
					t.Fatal("old registration failed")
				}
			case <-time.After(3 * time.Second):
				t.Fatal("registration timed out")
			}
			newOffer := func() (*webrtc.PeerConnection, string) {
				t.Helper()
				pc, err := webrtc.NewPeerConnection(webrtc.Configuration{})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = pc.Close() })
				if _, err := pc.AddTransceiverFromKind(webrtc.RTPCodecTypeAudio, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionRecvonly}); err != nil {
					t.Fatal(err)
				}
				o, err := pc.CreateOffer(nil)
				if err != nil {
					t.Fatal(err)
				}
				if err := pc.SetLocalDescription(o); err != nil {
					t.Fatal(err)
				}
				return pc, o.SDP
			}
			checkRoster(1, false)
			pc, sdp := newOffer()
			answer, count, ref, err := h.sfu.JoinWithLimitRefForSession(room, user, device, sdp, 2, original)
			if err != nil || count != 1 {
				t.Fatalf("old join: count=%d err=%v", count, err)
			}
			if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer}); err != nil {
				t.Fatal(err)
			}
			h.sfu.OnJoinAnswerSentForPeer(room, device, ref)
			start()
			// Server close control frame arrives only after unregister has
			// removed the old client. Withhold the close reply until rejoin.
			header := make([]byte, 2)
			if _, err := io.ReadFull(reader, header); err != nil {
				t.Fatal(err)
			}
			if header[0] != 0x88 || header[1]&0x80 != 0 || header[1] < 2 || header[1] > 125 {
				t.Fatalf("expected unmasked close frame: %x", header)
			}
			payload := make([]byte, int(header[1]))
			if _, err := io.ReadFull(reader, payload); err != nil {
				t.Fatal(err)
			}
			if payload[0] != 3 || payload[1] != 232 {
				t.Fatal("unexpected close status")
			}
			h.mu.RLock()
			current := h.clients[device]
			h.mu.RUnlock()
			if current != nil {
				t.Fatal("old socket still registered")
			}
			select {
			case <-done:
				t.Fatal("close handshake did not hold cleanup")
			default:
			}
			want := 0
			var newConn *websocket.Conn
			if change != "no-replacement" {
				hash := original
				if change == "different-session" {
					hash = replacement
				}
				conn, closeConn := dialTestWS(t, func(w http.ResponseWriter, r *http.Request) {
					h.HandleWSWithOptions(w, r, user, device, "member", ClientOptions{SessionTokenHash: hash})
				})
				defer closeConn()
				newConn = conn
				fresh, freshSDP := newOffer()
				ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				defer cancel()
				if withVoice {
					voicePayload, _ := json.Marshal(map[string]any{"channel_id": channel, "muted": true, "media_e2ee": true})
					voiceData, _ := json.Marshal(Envelope{Type: "voice.join", ID: "voice-replacement", Payload: voicePayload})
					if err := conn.Write(ctx, websocket.MessageText, voiceData); err != nil {
						t.Fatal(err)
					}
				}
				p, _ := json.Marshal(map[string]any{"room_id": room, "sdp": freshSDP})
				data, _ := json.Marshal(Envelope{Type: "sfu.join", ID: "replacement", Payload: p})
				if err := conn.Write(ctx, websocket.MessageText, data); err != nil {
					t.Fatal(err)
				}
				for {
					_, data, err := conn.Read(ctx)
					if err != nil {
						t.Fatal(err)
					}
					var ev Envelope
					if err := json.Unmarshal(data, &ev); err != nil {
						t.Fatal(err)
					}
					if ev.Type == "sfu.error" {
						t.Fatalf("replacement join denied: %s", ev.Payload)
					}
					if ev.Type == "sfu.answer" {
						var p struct {
							SDP string `json:"sdp"`
						}
						if err := json.Unmarshal(ev.Payload, &p); err != nil {
							t.Fatal(err)
						}
						if err := fresh.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: p.SDP}); err != nil {
							t.Fatal(err)
						}
						break
					}
				}
				if h.SFUMetrics().ActivePeers != 1 || h.sfu.IsCurrentPeer(ref, room, user, device) {
					t.Fatal("replacement peer not installed")
				}
				select {
				case <-done:
					t.Fatal("old cleanup completed before releasing close handshake")
				default:
				}
				checkRoster(1, true)
				want = 1
			}
			// Terminate the old transport to release its pending close.
			if err := raw.Close(); err != nil {
				t.Fatal(err)
			}
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("old cleanup did not finish")
			}
			if got := h.SFUMetrics().ActivePeers; got != want {
				t.Errorf("disconnect removed wrong peer: peers=%d want=%d", got, want)
			}
			checkRoster(want, true)
			if newConn != nil {
				ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				defer cancel()
				// Ordered ping also verifies the replacement socket remains live.
				data, _ := json.Marshal(Envelope{Type: "ping", ID: "after-cleanup"})
				if err := newConn.Write(ctx, websocket.MessageText, data); err != nil {
					t.Fatal(err)
				}
				var lastRoster *VoiceRoomSnapshot
				for {
					_, data, err := newConn.Read(ctx)
					if err != nil {
						t.Fatal(err)
					}
					var ev Envelope
					if err := json.Unmarshal(data, &ev); err != nil {
						t.Fatal(err)
					}
					if ev.Type == "voice.room_update" && withVoice {
						var snapshot VoiceRoomSnapshot
						if err := json.Unmarshal(ev.Payload, &snapshot); err != nil {
							t.Fatal(err)
						}
						if snapshot.ChannelID == channel {
							lastRoster = &snapshot
						}
					}
					if ev.Type == "pong" && ev.ID == "after-cleanup" {
						break
					}
				}
				if withVoice && (lastRoster == nil || len(lastRoster.Participants) != 1 || lastRoster.Participants[0].DeviceID != device || !lastRoster.Participants[0].Muted || !lastRoster.Participants[0].MediaE2EE) {
					t.Errorf("disconnect emitted wrong voice roster: %+v", lastRoster)
				}
			}
		})
	}
}

// Pause a real inbound frame after Read, before dispatch. The original
// test handler deliberately has no writer so only readLoop uses the barrier.
func TestVoiceStateRequiresCurrentSocket(t *testing.T) {
	testVoiceMutationRequiresCurrentSocket(t, "voice.state", false)
}

func TestVoiceJoinRequiresCurrentSocket(t *testing.T) {
	testVoiceMutationRequiresCurrentSocket(t, "voice.join", false)
}

func TestVoiceLeaveRequiresCurrentSocket(t *testing.T) {
	t.Run("explicit", func(t *testing.T) { testVoiceMutationRequiresCurrentSocket(t, "voice.leave", false) })
	t.Run("fallback", func(t *testing.T) { testVoiceMutationRequiresCurrentSocket(t, "voice.leave", true) })
}

func testVoiceMutationRequiresCurrentSocket(t *testing.T, event string, fallback bool) {
	t.Helper()
	for _, change := range []string{"current", "same-session", "different-session"} {
		t.Run(change, func(t *testing.T) {
			h, st, admin, user, _ := setupHubWithUsersAndChannels(t)
			t.Cleanup(h.CloseSFU)
			const channel, device, original, replacement = "voice-state-fixture", "dev-bob", "state-original", "state-new"
			if err := st.CreateChannel(store.Channel{ChannelID: channel, Name: "Voice state", Kind: "voice", CreatedBy: admin, CreatedAt: time.Now().Unix()}); err != nil {
				t.Fatal(err)
			}
			for _, hash := range []string{original, replacement} {
				if err := st.CreateSession(hash, user, device, time.Now().Add(time.Hour).Unix()); err != nil {
					t.Fatal(err)
				}
			}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			send := func(conn *websocket.Conn, typ, id string, payload any) {
				t.Helper()
				p, err := json.Marshal(payload)
				if err != nil {
					t.Fatal(err)
				}
				raw, err := json.Marshal(Envelope{Type: typ, ID: id, Payload: p})
				if err != nil {
					t.Fatal(err)
				}
				if err := conn.Write(ctx, websocket.MessageText, raw); err != nil {
					t.Fatal(err)
				}
			}
			read := func(conn *websocket.Conn) Envelope {
				t.Helper()
				_, raw, err := conn.Read(ctx)
				if err != nil {
					t.Fatal(err)
				}
				var ev Envelope
				if err := json.Unmarshal(raw, &ev); err != nil {
					t.Fatal(err)
				}
				return ev
			}
			ping := func(conn *websocket.Conn, id string) {
				t.Helper()
				send(conn, "ping", id, nil)
				for ev := read(conn); ev.Type != "pong" || ev.ID != id; ev = read(conn) {
				}
			}
			observer, closeObserver := dialTestWS(t, func(w http.ResponseWriter, r *http.Request) { h.HandleWS(w, r, admin, "dev-admin", "admin") })
			defer closeObserver()
			ping(observer, "observer-ready")
			entered, release, oldDone := make(chan struct{}), make(chan struct{}), make(chan struct{})
			registered := make(chan bool, 1)
			var armed atomic.Bool
			var once sync.Once
			resume := func() { once.Do(func() { close(release) }) }
			old, closeOld := dialTestWS(t, func(w http.ResponseWriter, r *http.Request) {
				defer close(oldDone)
				conn, err := websocket.Accept(w, r, nil)
				if err != nil {
					registered <- false
					return
				}
				c := &Client{UserID: user, DeviceID: device, Role: "member", sessionTokenHash: original, Conn: conn, Send: make(chan outboundFrame, 64),
					validateMCPLive: func() ([]string, []string, error) {
						if armed.CompareAndSwap(true, false) {
							close(entered)
							select {
							case <-release:
							case <-ctx.Done():
								return nil, nil, ctx.Err()
							}
						}
						return nil, nil, nil
					},
				}
				if !h.register(c, nil) {
					registered <- false
					_ = conn.CloseNow()
					return
				}
				defer h.unregister(c)
				h.handleVoiceJoin(c, channel, true, false, false, false, true)
				registered <- true
				h.readLoop(r.Context(), c)
			})
			defer closeOld()
			defer resume()
			select {
			case ok := <-registered:
				if !ok {
					t.Fatal("old registration failed")
				}
			case <-ctx.Done():
				t.Fatal("old registration timed out")
			}
			ping(observer, "initial-roster")
			check := func(wantMuted, wantDeafened, wantCam bool) {
				t.Helper()
				rooms := h.VoiceRoomsSnapshotForUser(user, "member")
				if len(rooms) != 1 || rooms[0].ChannelID != channel || len(rooms[0].Participants) != 1 {
					t.Errorf("missing voice roster: %+v", rooms)
					return
				}
				p := rooms[0].Participants[0]
				if p.UserID != user || p.DeviceID != device || !p.MediaE2EE || p.Muted != wantMuted || p.Deafened != wantDeafened || p.CamOn != wantCam {
					t.Errorf("stale socket changed voice state: got muted=%v deafened=%v cam=%v want %v/%v/%v", p.Muted, p.Deafened, p.CamOn, wantMuted, wantDeafened, wantCam)
				}
			}
			check(true, false, false)
			mutation := map[string]any{"muted": false, "deafened": true, "cam_on": true}
			if event == "voice.join" {
				mutation["channel_id"] = channel
				mutation["media_e2ee"] = true
			}
			if event == "voice.leave" {
				mutation = map[string]any{}
				if !fallback {
					mutation["channel_id"] = channel
				}
			}
			checkMutation := func() {
				t.Helper()
				if event == "voice.leave" {
					if rooms := h.VoiceRoomsSnapshotForUser(user, "member"); len(rooms) != 0 {
						t.Errorf("current leave retained roster: %+v", rooms)
					}
				} else {
					check(false, true, true)
				}
			}
			armed.Store(true)
			send(old, event, "in-flight", mutation)
			select {
			case <-entered:
			case <-ctx.Done():
				t.Fatal("old frame did not enter barrier")
			}
			if change == "current" {
				resume()
				for {
					ev := read(observer)
					if ev.Type == "voice.room_update" {
						var p VoiceRoomSnapshot
						if err := json.Unmarshal(ev.Payload, &p); err != nil {
							t.Fatal(err)
						}
						if p.ChannelID == channel && event == "voice.leave" && len(p.Participants) == 0 {
							break
						}
						if p.ChannelID == channel && event != "voice.leave" && len(p.Participants) == 1 && p.Participants[0].Deafened {
							if p.Participants[0].Muted || !p.Participants[0].CamOn {
								t.Fatal("incorrect current-state event")
							}
							break
						}
					}
				}
				checkMutation()
				return
			}
			drained := make(chan struct{})
			go func() {
				defer close(drained)
				for {
					if _, _, err := old.Read(ctx); err != nil {
						return
					}
				}
			}()
			hash := original
			if change == "different-session" {
				hash = replacement
			}
			fresh, closeFresh := dialTestWS(t, func(w http.ResponseWriter, r *http.Request) {
				h.HandleWSWithOptions(w, r, user, device, "member", ClientOptions{SessionTokenHash: hash})
			})
			defer closeFresh()
			send(fresh, "voice.join", "fresh-join", map[string]any{"channel_id": channel, "muted": true, "media_e2ee": true})
			ping(fresh, "fresh-ready")
			select {
			case <-drained:
			case <-ctx.Done():
				t.Fatal("old close not observed")
			}
			select {
			case <-oldDone:
				t.Fatal("old dispatch did not remain paused")
			default:
			}
			check(true, false, false)
			ping(observer, "replacement-roster")
			resume()
			select {
			case <-oldDone:
			case <-ctx.Done():
				t.Fatal("old dispatch did not finish")
			}
			check(true, false, false)
			// A FIFO marker after completed old dispatch proves whether a
			// stale roster event escaped, independently of server state.
			send(observer, "ping", "after-old-dispatch", nil)
			for {
				ev := read(observer)
				if ev.Type == "voice.room_update" {
					var p VoiceRoomSnapshot
					if err := json.Unmarshal(ev.Payload, &p); err != nil {
						t.Fatal(err)
					}
					if p.ChannelID == channel {
						t.Errorf("stale socket emitted voice state: %+v", p)
					}
				}
				if ev.Type == "pong" && ev.ID == "after-old-dispatch" {
					break
				}
			}
			send(fresh, event, "current-mutation", mutation)
			ping(fresh, "current-mutation-complete")
			checkMutation()
		})
	}
}

// A frame already read by the old socket must not remove the replacement
// peer, even if both sockets authenticate the same persisted session.
func TestSFULeaveRequiresCurrentSocket(t *testing.T) {
	testSFUMutationRequiresCurrentSocket(t, []string{"explicit", "fallback"})
}

func TestSFUOfferRequiresCurrentSocket(t *testing.T) {
	testSFUMutationRequiresCurrentSocket(t, []string{"offer"})
}

// Pion may gather a candidate before CreateOffer returns on ICE restart.
// Advertise only the private test probe, without altering ICE credentials
// or any non-candidate SDP attributes. Do not filter received probe packets.
func sfuProbeOfferSDP(offer string, port int) string {
	lines := strings.Split(strings.TrimSuffix(offer, "\r\n"), "\r\n")
	var kept []string
	for _, line := range lines {
		if strings.HasPrefix(line, "a=candidate:") || line == "a=end-of-candidates" {
			continue
		}
		kept = append(kept, line)
	}
	kept = append(kept, fmt.Sprintf("a=candidate:1 1 udp 2130706431 127.0.0.1 %d typ host", port), "")
	return strings.Join(kept, "\r\n")
}

func TestSFUProbeOfferCandidateIsolation(t *testing.T) {
	base := "v=0\r\nm=audio 9 UDP/TLS/RTP/SAVPF 111\r\na=ice-ufrag:fixture\r\na=ice-pwd:fixture-password\r\na=mid:0\r\n"
	want := base + "a=candidate:1 1 udp 2130706431 127.0.0.1 54321 typ host\r\n"
	for _, input := range []string{
		base,
		base + "a=candidate:2 1 udp 2130706431 127.0.0.1 12345 typ host\r\na=end-of-candidates\r\n",
	} {
		if got := sfuProbeOfferSDP(input, 54321); got != want {
			t.Fatalf("probe fixture SDP changed non-candidate attributes or retained unrelated candidates: %q", got)
		}
	}
}

func TestSFUICERequiresCurrentSocket(t *testing.T) {
	testSFUMutationRequiresCurrentSocket(t, []string{"ice"})
}

func TestSFUJoinRequiresCurrentSocket(t *testing.T) {
	testSFUMutationRequiresCurrentSocket(t, []string{"join", "join-pending"})
}

func testSFUMutationRequiresCurrentSocket(t *testing.T, modes []string) {
	t.Helper()
	for _, mode := range modes {
		joining := mode == "join" || mode == "join-pending"
		for _, change := range []string{"current", "same-session", "different-session"} {
			t.Run(mode+"/"+change, func(t *testing.T) {
				h, st, _, user, _ := setupHubWithUsersAndChannels(t)
				t.Cleanup(h.CloseSFU)
				h.SetSFUICEServers([]webrtc.ICEServer{})
				if mode == "offer" || mode == "ice" {
					var se webrtc.SettingEngine
					se.SetIncludeLoopbackCandidate(true)
					se.SetIPFilter(func(ip net.IP) bool { return ip.IsLoopback() })
					se.SetNetworkTypes([]webrtc.NetworkType{webrtc.NetworkTypeUDP4})
					h.sfu.SetWebRTCAPI(webrtc.NewAPI(webrtc.WithSettingEngine(se)))
				}
				const room, device, original, replacement = "room_general", "dev-bob", "leave-old", "leave-new"
				for _, hash := range []string{original, replacement} {
					if err := st.CreateSession(hash, user, device, time.Now().Add(time.Hour).Unix()); err != nil {
						t.Fatal(err)
					}
				}
				ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
				defer cancel()
				send := func(conn *websocket.Conn, typ, id string, payload any) {
					t.Helper()
					p, err := json.Marshal(payload)
					if err != nil {
						t.Fatal(err)
					}
					raw, err := json.Marshal(Envelope{Type: typ, ID: id, Payload: p})
					if err != nil {
						t.Fatal(err)
					}
					if err := conn.Write(ctx, websocket.MessageText, raw); err != nil {
						t.Fatal(err)
					}
				}
				read := func(conn *websocket.Conn) Envelope {
					t.Helper()
					_, raw, err := conn.Read(ctx)
					if err != nil {
						t.Fatal(err)
					}
					var ev Envelope
					if err := json.Unmarshal(raw, &ev); err != nil {
						t.Fatal(err)
					}
					return ev
				}
				newOffer := func() (*webrtc.PeerConnection, string) {
					t.Helper()
					pc, err := webrtc.NewPeerConnection(webrtc.Configuration{})
					if err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() { _ = pc.Close() })
					if _, err := pc.AddTransceiverFromKind(webrtc.RTPCodecTypeAudio, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionRecvonly}); err != nil {
						t.Fatal(err)
					}
					o, err := pc.CreateOffer(nil)
					if err != nil {
						t.Fatal(err)
					}
					if err := pc.SetLocalDescription(o); err != nil {
						t.Fatal(err)
					}
					return pc, o.SDP
				}
				entered, release, oldDone := make(chan struct{}), make(chan struct{}), make(chan struct{})
				registered := make(chan *Client, 1)
				var armed atomic.Bool
				var once sync.Once
				resume := func() { once.Do(func() { close(release) }) }
				old, closeOld := dialTestWS(t, func(w http.ResponseWriter, r *http.Request) {
					defer close(oldDone)
					conn, err := websocket.Accept(w, r, nil)
					if err != nil {
						registered <- nil
						return
					}
					c := &Client{UserID: user, DeviceID: device, Role: "member", sessionTokenHash: original, Conn: conn, Send: make(chan outboundFrame, 64),
						validateMCPLive: func() ([]string, []string, error) {
							if mode != "join-pending" && armed.CompareAndSwap(true, false) {
								close(entered)
								select {
								case <-release:
								case <-ctx.Done():
									return nil, nil, ctx.Err()
								}
							}
							return nil, nil, nil
						},
					}
					if !h.register(c, nil) {
						registered <- nil
						_ = conn.CloseNow()
						return
					}
					defer h.unregister(c)
					registered <- c
					h.readLoop(r.Context(), c)
				})
				defer closeOld()
				defer resume()
				var c *Client
				select {
				case c = <-registered:
					if c == nil {
						t.Fatal("old registration failed")
					}
				case <-ctx.Done():
					t.Fatal("old registration timed out")
				}
				pc, sdp := newOffer()
				answer, count, oldRef, err := h.sfu.JoinWithLimitRefForSession(room, user, device, sdp, 2, original)
				if err != nil || count != 1 {
					t.Fatalf("old join: count=%d err=%v", count, err)
				}
				if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer}); err != nil {
					t.Fatal(err)
				}
				h.sfu.OnJoinAnswerSentForPeer(room, device, oldRef)
				payload := map[string]any{}
				if mode == "explicit" {
					payload["room_id"] = room
				}
				event := "sfu.leave"
				var probe *net.UDPConn
				restart := func(pc *webrtc.PeerConnection) map[string]any {
					t.Helper()
					o, err := pc.CreateOffer(&webrtc.OfferOptions{ICERestart: true})
					if err != nil {
						t.Fatal(err)
					}
					if err := pc.SetLocalDescription(o); err != nil {
						t.Fatal(err)
					}
					return map[string]any{"room_id": room, "sdp": sfuProbeOfferSDP(o.SDP, probe.LocalAddr().(*net.UDPAddr).Port)}
				}
				observed := func(window time.Duration) bool {
					t.Helper()
					if err := probe.SetReadDeadline(time.Now().Add(window)); err != nil {
						t.Fatal(err)
					}
					buf := make([]byte, 2048)
					n, _, err := probe.ReadFromUDP(buf)
					if err != nil {
						var ne net.Error
						if errors.As(err, &ne) && ne.Timeout() {
							return false
						}
						t.Fatal(err)
					}
					msg := &stun.Message{Raw: append([]byte(nil), buf[:n]...)}
					if err := msg.Decode(); err != nil || msg.Type != stun.BindingRequest {
						t.Fatalf("unexpected probe packet: %v", err)
					}
					return true
				}
				accept := func(pc *webrtc.PeerConnection, ev Envelope) {
					t.Helper()
					var p struct {
						SDP string `json:"sdp"`
					}
					if err := json.Unmarshal(ev.Payload, &p); err != nil {
						t.Fatal(err)
					}
					if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: p.SDP}); err != nil {
						t.Fatal(err)
					}
				}
				if mode == "offer" || mode == "ice" {
					event = "sfu." + mode
					probe, err = net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
					if err != nil {
						t.Fatal(err)
					}
					defer probe.Close()
					if mode == "offer" {
						payload = restart(pc)
					} else {
						payload = map[string]any{"room_id": room, "candidate": webrtc.ICECandidateInit{Candidate: fmt.Sprintf("candidate:1 1 udp 2130706431 127.0.0.1 %d typ host", probe.LocalAddr().(*net.UDPAddr).Port)}}
					}
				}
				if joining {
					event = "sfu.join"
					var joinSDP string
					pc, joinSDP = newOffer()
					payload = map[string]any{"room_id": room, "sdp": joinSDP}
				}
				if mode == "join-pending" {
					// The production provider is called outside the Manager
					// lock, after previous-peer cleanup and capacity checks,
					// but before creating and publishing the new peer.
					h.sfu.SetICEServersProvider(func() []webrtc.ICEServer {
						if armed.CompareAndSwap(true, false) {
							close(entered)
							select {
							case <-release:
							case <-ctx.Done():
							}
						}
						return nil
					})
				}
				armed.Store(true)
				send(old, event, "in-flight", payload)
				select {
				case <-entered:
				case <-ctx.Done():
					t.Fatal("old operation did not enter barrier")
				}
				if change == "current" {
					resume()
					send(old, "ping", "after-leave", nil)
					answered := false
					// The custom original handler has no writer. Observe its
					// actual read-loop completion before checking the registry.
					for {
						select {
						case frame, ok := <-c.Send:
							if !ok {
								t.Fatal("old send queue closed")
							}
							var ev Envelope
							if err := json.Unmarshal(frame.payload, &ev); err != nil {
								t.Fatal(err)
							}
							if (mode == "offer" || joining) && ev.Type == "sfu.answer" {
								accept(pc, ev)
								answered = true
							}
							if ev.Type == "pong" && ev.ID == "after-leave" {
								if mode == "offer" {
									if !answered || !observed(3*time.Second) {
										t.Fatal("current offer did not answer and probe")
									}
								} else if joining {
									ref := h.sfu.CaptureDevicePeer(device)
									if !answered || ref == oldRef || h.SFUMetrics().ActivePeers != 1 || !h.sfu.IsCurrentPeerForSession(ref, room, user, device, original) {
										t.Fatal("current join did not replace peer and return answer")
									}
								} else if mode == "ice" {
									if !observed(3 * time.Second) {
										t.Fatal("current ICE did not trigger binding request")
									}
								} else if h.SFUMetrics().ActivePeers != 0 {
									t.Error("current leave retained peer")
								}
								return
							}
						case <-ctx.Done():
							t.Fatal("current leave did not complete")
						}
					}
				}
				drained := make(chan struct{})
				go func() {
					defer close(drained)
					for {
						if _, _, err := old.Read(ctx); err != nil {
							return
						}
					}
				}()
				hash := original
				if change == "different-session" {
					hash = replacement
				}
				fresh, closeFresh := dialTestWS(t, func(w http.ResponseWriter, r *http.Request) {
					h.HandleWSWithOptions(w, r, user, device, "member", ClientOptions{SessionTokenHash: hash})
				})
				defer closeFresh()
				freshPC, freshSDP := newOffer()
				send(fresh, "sfu.join", "fresh-join", map[string]any{"room_id": room, "sdp": freshSDP})
				for {
					ev := read(fresh)
					if ev.Type == "sfu.error" {
						t.Fatalf("replacement join denied: %s", ev.Payload)
					}
					if ev.Type == "sfu.answer" {
						var p struct {
							SDP string `json:"sdp"`
						}
						if err := json.Unmarshal(ev.Payload, &p); err != nil {
							t.Fatal(err)
						}
						if err := freshPC.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: p.SDP}); err != nil {
							t.Fatal(err)
						}
						break
					}
				}
				select {
				case <-drained:
				case <-ctx.Done():
					t.Fatal("old close not observed")
				}
				select {
				case <-oldDone:
					t.Fatal("old dispatch did not remain paused")
				default:
				}
				ref := h.sfu.CaptureDevicePeer(device)
				if h.sfu.IsCurrentPeer(oldRef, room, user, device) || !h.sfu.IsCurrentPeerForSession(ref, room, user, device, hash) {
					t.Fatal("replacement peer not installed")
				}
				resume()
				select {
				case <-oldDone:
				case <-ctx.Done():
					t.Fatal("old dispatch did not finish")
				}
				if h.SFUMetrics().ActivePeers != 1 || !h.sfu.IsCurrentPeerForSession(ref, room, user, device, hash) {
					t.Error("stale socket removed replacement SFU peer")
				}
				if joining {
					send(fresh, "ping", "after-old-join", nil)
					for {
						ev := read(fresh)
						if ev.Type == "sfu.error" || ev.Type == "sfu.rejoin_required" || ev.Type == "sfu.answer" {
							t.Errorf("stale join emitted response to replacement: %s", ev.Type)
						}
						if ev.Type == "pong" && ev.ID == "after-old-join" {
							break
						}
					}
					// Verify a legitimate rejoin can still replace the peer
					// after the stale operation has finished.
					nextPC, nextSDP := newOffer()
					send(fresh, "sfu.join", "current-join", map[string]any{"room_id": room, "sdp": nextSDP})
					for {
						ev := read(fresh)
						if ev.Type == "sfu.error" {
							t.Fatalf("current join denied: %s", ev.Payload)
						}
						if ev.Type == "sfu.answer" {
							accept(nextPC, ev)
							break
						}
					}
					next := h.sfu.CaptureDevicePeer(device)
					if next == ref || !h.sfu.IsCurrentPeerForSession(next, room, user, device, hash) || h.SFUMetrics().ActivePeers != 1 {
						t.Error("current join did not establish new peer")
					}
					return
				}
				if mode == "offer" {
					send(fresh, "ping", "after-old-offer", nil)
					for {
						ev := read(fresh)
						if ev.Type == "sfu.error" || ev.Type == "sfu.rejoin_required" || ev.Type == "sfu.answer" {
							t.Errorf("stale socket emitted SFU offer response: %s", ev.Type)
						}
						if ev.Type == "pong" && ev.ID == "after-old-offer" {
							break
						}
					}
					if observed(time.Second) {
						t.Error("stale offer triggered ICE binding request")
					}
					// A fresh authorized restart on the exact replacement
					// peer must reach the same private UDP probe.
					send(fresh, event, "current-offer", restart(freshPC))
					for {
						ev := read(fresh)
						if ev.Type == "sfu.error" || ev.Type == "sfu.rejoin_required" {
							t.Fatalf("current offer denied: %s", ev.Payload)
						}
						if ev.Type == "sfu.answer" {
							accept(freshPC, ev)
							break
						}
					}
					if !observed(3 * time.Second) {
						t.Fatal("current offer did not trigger ICE probe")
					}
					return
				}
				if mode == "ice" {
					if observed(time.Second) {
						t.Error("stale ICE triggered binding request")
					}
					// Use a separate probe for the positive control: a delayed
					// packet to the stale probe cannot satisfy this assertion.
					currentProbe, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
					if err != nil {
						t.Fatal(err)
					}
					defer currentProbe.Close()
					probe = currentProbe
					send(fresh, event, "current-ice", map[string]any{"room_id": room, "candidate": webrtc.ICECandidateInit{Candidate: fmt.Sprintf("candidate:2 1 udp 2130706431 127.0.0.1 %d typ host", probe.LocalAddr().(*net.UDPAddr).Port)}})
					send(fresh, "ping", "after-current-ice", nil)
					for ev := read(fresh); ev.Type != "pong" || ev.ID != "after-current-ice"; ev = read(fresh) {
					}
					if !observed(3 * time.Second) {
						t.Fatal("replacement current ICE did not trigger binding request")
					}
					return
				}
				send(fresh, "sfu.leave", "current-leave", payload)
				send(fresh, "ping", "after-current-leave", nil)
				for ev := read(fresh); ev.Type != "pong" || ev.ID != "after-current-leave"; ev = read(fresh) {
				}
				if h.SFUMetrics().ActivePeers != 0 {
					t.Error("replacement current leave retained peer")
				}
			})
		}
	}
}

// A same-user eviction is a control for the removed voice incarnation.
// A paused real writer must not deliver it after an authorized rejoin.
func TestQueuedVoiceEvictionKeepsReplacement(t *testing.T) {
	testQueuedTransferEvictionKeepsReplacement(t, false, "")
}

func TestQueuedSFUTransferEvictionKeepsReplacement(t *testing.T) {
	testQueuedTransferEvictionKeepsReplacement(t, true, "")
}

func TestQueuedSFUAdministrativeEvictionKeepsReplacement(t *testing.T) {
	for _, reason := range []string{"channel_closed", "access_revoked"} {
		t.Run(reason, func(t *testing.T) {
			testQueuedTransferEvictionKeepsReplacement(t, true, reason)
		})
	}
}

func TestQueuedVoiceAdministrativeEvictionKeepsReplacement(t *testing.T) {
	for _, reason := range []string{"channel_deleted", "access_revoked", "permission_revoked"} {
		t.Run(reason, func(t *testing.T) {
			testQueuedTransferEvictionKeepsReplacement(t, false, reason)
		})
	}
}

func testQueuedTransferEvictionKeepsReplacement(t *testing.T, sfuTransfer bool, adminReason string) {
	t.Helper()
	changes := []string{"evicted", "rejoin", "switch", "sfu-only"}
	if sfuTransfer || adminReason != "" {
		changes = append(changes, "different-session")
	}
	adminVoice := !sfuTransfer && adminReason != ""
	if adminVoice {
		changes = append(changes, "voice-only", "voice-rejoin-leave", "sfu-rejoin-leave", "invalid-sfu")
	}
	for _, change := range changes {
		t.Run(change, func(t *testing.T) {
			h, st, admin, user, _ := setupHubWithUsersAndChannels(t)
			t.Cleanup(h.CloseSFU)
			h.SetSFUICEServers([]webrtc.ICEServer{})
			const room, second, device, sibling, hash, siblingHash = "voice-evict", "voice-other", "dev-bob", "dev-bob-other", "evict-original", "evict-sibling"
			now := time.Now().Unix()
			if err := st.UpsertDevice(store.Device{DeviceID: sibling, UserID: user, DeviceName: "fixture", CreatedAt: now, LastSeenAt: now}); err != nil {
				t.Fatal(err)
			}
			for _, id := range []string{room, second} {
				if err := st.CreateChannelWithACL(store.Channel{ChannelID: id, Name: id, Kind: "voice", CreatedBy: admin, CreatedAt: now, AllowedUsers: []string{user, admin}}); err != nil {
					t.Fatal(err)
				}
			}
			for d, s := range map[string]string{device: hash, sibling: siblingHash} {
				if err := st.CreateSession(s, user, d, time.Now().Add(time.Hour).Unix()); err != nil {
					t.Fatal(err)
				}
			}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			var armed atomic.Bool
			var once sync.Once
			entered, released := make(chan struct{}), make(chan struct{})
			release := func() { once.Do(func() { close(released) }) }
			a, closeA := dialTestWS(t, func(w http.ResponseWriter, r *http.Request) {
				h.HandleWSWithOptions(w, r, user, device, "member", ClientOptions{SessionTokenHash: hash, ValidateMCPLive: func() ([]string, []string, error) {
					if armed.CompareAndSwap(true, false) {
						close(entered)
						select {
						case <-released:
						case <-ctx.Done():
							return nil, nil, ctx.Err()
						}
					}
					return nil, nil, nil
				}})
			})
			defer closeA()
			defer release()
			b, closeB := dialTestWS(t, func(w http.ResponseWriter, r *http.Request) {
				h.HandleWSWithOptions(w, r, user, sibling, "member", ClientOptions{SessionTokenHash: siblingHash})
			})
			defer closeB()
			send := func(conn *websocket.Conn, typ, id string, payload any) {
				t.Helper()
				p, err := json.Marshal(payload)
				if err != nil {
					t.Fatal(err)
				}
				wire, err := json.Marshal(Envelope{Type: typ, ID: id, Payload: p})
				if err != nil {
					t.Fatal(err)
				}
				if err := conn.Write(ctx, websocket.MessageText, wire); err != nil {
					t.Fatal(err)
				}
			}
			read := func(conn *websocket.Conn) Envelope {
				t.Helper()
				_, wire, err := conn.Read(ctx)
				if err != nil {
					t.Fatal(err)
				}
				var ev Envelope
				if err := json.Unmarshal(wire, &ev); err != nil {
					t.Fatal(err)
				}
				return ev
			}
			ping := func(conn *websocket.Conn, id string) {
				t.Helper()
				send(conn, "ping", id, nil)
				for ev := read(conn); ev.Type != "pong" || ev.ID != id; ev = read(conn) {
				}
			}
			offer := func(conn *websocket.Conn, channel string) *webrtc.PeerConnection {
				t.Helper()
				pc, err := webrtc.NewPeerConnection(webrtc.Configuration{})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = pc.Close() })
				if _, err := pc.AddTransceiverFromKind(webrtc.RTPCodecTypeAudio, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionRecvonly}); err != nil {
					t.Fatal(err)
				}
				o, err := pc.CreateOffer(nil)
				if err != nil {
					t.Fatal(err)
				}
				if err := pc.SetLocalDescription(o); err != nil {
					t.Fatal(err)
				}
				send(conn, "sfu.join", "join-sfu", map[string]any{"room_id": "room_" + channel, "sdp": o.SDP})
				return pc
			}
			accept := func(pc *webrtc.PeerConnection, ev Envelope) {
				t.Helper()
				var p struct {
					SDP string `json:"sdp"`
				}
				if err := json.Unmarshal(ev.Payload, &p); err != nil {
					t.Fatal(err)
				}
				if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: p.SDP}); err != nil {
					t.Fatal(err)
				}
			}
			ping(a, "a-ready")
			ping(b, "b-ready")
			send(a, "voice.join", "first-voice", map[string]any{"channel_id": room, "media_e2ee": true})
			pc := offer(a, room)
			for {
				ev := read(a)
				if ev.Type == "sfu.error" {
					t.Fatalf("first join denied: %s", ev.Payload)
				}
				if ev.Type == "sfu.answer" {
					accept(pc, ev)
					break
				}
			}
			old := h.sfu.CaptureDevicePeer(device)
			if !h.sfu.IsCurrentPeerForSession(old, "room_"+room, user, device, hash) {
				t.Fatal("missing initial peer")
			}
			if change == "different-session" {
				const newer = "evict-replacement"
				if err := st.CreateSession(newer, user, device, time.Now().Add(time.Hour).Unix()); err != nil {
					t.Fatal(err)
				}
				next, closeNext := dialTestWS(t, func(w http.ResponseWriter, r *http.Request) {
					h.HandleWSWithOptions(w, r, user, device, "member", ClientOptions{SessionTokenHash: newer, ValidateMCPLive: func() ([]string, []string, error) {
						if armed.CompareAndSwap(true, false) {
							close(entered)
							select {
							case <-released:
							case <-ctx.Done():
								return nil, nil, ctx.Err()
							}
						}
						return nil, nil, nil
					}})
				})
				defer closeNext()
				defer release()
				a = next
				ping(a, "replacement-ready")
				if !h.sfu.IsCurrentPeerForSession(old, "room_"+room, user, device, hash) {
					t.Fatal("old peer lost before eviction")
				}
			}
			armed.Store(true)
			h.SendToDevice(device, "fixture.before", nil)
			select {
			case <-entered:
			case <-ctx.Done():
				t.Fatal("writer barrier not reached")
			}
			if adminVoice {
				switch adminReason {
				case "channel_deleted":
					// Isolate eviction authority; a genuinely deleted channel is
					// covered by the HTTP/WS compatibility E2E.
					h.EvictVoiceChannel(room)
				case "access_revoked":
					if err := st.UpdateChannel(room, room, []string{admin}); err != nil {
						t.Fatal(err)
					}
					h.EvictUnauthorizedVoiceUsers(room)
					if change != "evicted" {
						if err := st.UpdateChannel(room, room, []string{admin, user}); err != nil {
							t.Fatal(err)
						}
					}
				case "permission_revoked":
					if _, err := st.UpdateUserPermissions(user, map[string]bool{"can_use_voice": false}); err != nil {
						t.Fatal(err)
					}
					h.EvictVoiceUser(user)
					if change != "evicted" {
						if _, err := st.UpdateUserPermissions(user, map[string]bool{"can_use_voice": true}); err != nil {
							t.Fatal(err)
						}
					}
				}
				h.mu.RLock()
				removed := h.voiceDeviceRoom[device] == ""
				h.mu.RUnlock()
				if !removed || h.sfu.CaptureDevicePeer(device) != (sfu.PeerRef{}) {
					t.Fatal("administrative voice eviction did not complete")
				}
			} else if adminReason != "" {
				if adminReason == "channel_closed" {
					h.sfu.EvictRoom("room_" + room)
				} else {
					h.sfu.EvictUserFromRoom("room_"+room, user)
				}
				if h.sfu.CaptureDevicePeer(device) != (sfu.PeerRef{}) || h.SFUMetrics().ActivePeers != 0 {
					t.Fatal("administrative SFU eviction did not complete")
				}
			} else if sfuTransfer {
				siblingPC := offer(b, room)
				for {
					ev := read(b)
					if ev.Type == "sfu.error" {
						t.Fatalf("sibling SFU join denied: %s", ev.Payload)
					}
					if ev.Type == "sfu.answer" {
						accept(siblingPC, ev)
						break
					}
				}
				ref := h.sfu.CaptureDevicePeer(sibling)
				if h.sfu.CaptureDevicePeer(device) != (sfu.PeerRef{}) || !h.sfu.IsCurrentPeerForSession(ref, "room_"+room, user, sibling, siblingHash) || h.SFUMetrics().ActivePeers != 1 {
					t.Fatal("SFU transfer did not complete")
				}
			} else {
				send(b, "voice.join", "evict-first", map[string]any{"channel_id": room, "media_e2ee": true})
				ping(b, "eviction-complete")
				h.mu.RLock()
				removed, joined := h.voiceDeviceRoom[device], h.voiceDeviceRoom[sibling]
				h.mu.RUnlock()
				if removed != "" || joined != room || h.SFUMetrics().ActivePeers != 0 {
					t.Fatal("initial eviction did not complete")
				}
			}
			var fresh *webrtc.PeerConnection
			target := room
			if change == "invalid-sfu" {
				send(a, "sfu.join", "invalid-sfu-join", map[string]any{"room_id": "room_" + room, "sdp": "invalid SDP"})
			} else if change == "voice-only" || change == "voice-rejoin-leave" {
				waitRoom := func(want string) {
					t.Helper()
					tick := time.NewTicker(5 * time.Millisecond)
					defer tick.Stop()
					for {
						h.mu.RLock()
						got := h.voiceDeviceRoom[device]
						h.mu.RUnlock()
						if got == want {
							return
						}
						select {
						case <-tick.C:
						case <-ctx.Done():
							t.Fatalf("roster room=%q want=%q", got, want)
						}
					}
				}
				send(a, "voice.join", "voice-only-rejoin", map[string]any{"channel_id": room, "media_e2ee": true})
				waitRoom(room)
				if change == "voice-rejoin-leave" {
					send(a, "voice.leave", "voice-only-leave", map[string]any{"channel_id": room})
					waitRoom("")
				}
			} else if change != "evicted" && change != "different-session" {
				if change == "switch" {
					target = second
				}
				if change != "sfu-only" && change != "sfu-rejoin-leave" {
					send(a, "voice.join", "rejoin-voice", map[string]any{"channel_id": target, "media_e2ee": true})
				}
				fresh = offer(a, target)
				// Independently observe publication while the writer remains
				// blocked. An ordered pong on a would require releasing it.
				tick := time.NewTicker(5 * time.Millisecond)
				defer tick.Stop()
				for {
					ref := h.sfu.CaptureDevicePeer(device)
					if ref != old && h.sfu.IsCurrentPeerForSession(ref, "room_"+target, user, device, hash) {
						break
					}
					select {
					case <-tick.C:
					case <-ctx.Done():
						t.Fatal("fresh peer not published")
					}
				}
				if change == "sfu-rejoin-leave" {
					// Observe both publication and removal while the writer is
					// blocked. The retired initial answer must also be dropped.
					send(a, "sfu.leave", "sfu-only-leave", map[string]any{"room_id": "room_" + target})
					for h.sfu.CaptureDevicePeer(device) != (sfu.PeerRef{}) {
						select {
						case <-tick.C:
						case <-ctx.Done():
							t.Fatal("fresh peer not removed")
						}
					}
					fresh = nil
				}
			}
			release()
			send(a, "ping", "after-release", nil)
			evictions, answers, joinErrors := 0, 0, 0
			event, roomKey, roomValue := "voice.evicted", "channel_id", room
			reason := "connected_elsewhere"
			if adminReason != "" {
				reason = adminReason
			}
			if sfuTransfer {
				event, roomKey, roomValue = "sfu.evicted", "room_id", "room_"+room
			}
			for {
				ev := read(a)
				switch ev.Type {
				case event:
					evictions++
					var p map[string]any
					if err := json.Unmarshal(ev.Payload, &p); err != nil || p["reason"] != reason {
						t.Fatalf("wrong eviction: %s", ev.Payload)
					}
					if adminVoice && reason == "permission_revoked" {
						if _, exists := p[roomKey]; exists {
							t.Fatalf("permission eviction changed payload: %s", ev.Payload)
						}
					} else if p[roomKey] != roomValue {
						t.Fatalf("wrong eviction room: %s", ev.Payload)
					}
				case "sfu.error":
					if change != "invalid-sfu" {
						t.Fatalf("fresh join denied: %s", ev.Payload)
					}
					joinErrors++
				case "sfu.answer":
					if fresh == nil {
						t.Fatal("unexpected answer")
					}
					answers++
					accept(fresh, ev)
				}
				if ev.Type == "pong" && ev.ID == "after-release" {
					break
				}
			}
			wantEvictions, wantAnswers := 0, 1
			if fresh == nil {
				wantEvictions, wantAnswers = 1, 0
			}
			if change == "different-session" || change == "voice-only" || change == "voice-rejoin-leave" || change == "sfu-rejoin-leave" {
				wantEvictions = 0
			}
			if evictions != wantEvictions || answers != wantAnswers {
				t.Errorf("stale %s delivered: evictions=%d want=%d answers=%d want=%d", event, evictions, wantEvictions, answers, wantAnswers)
			}
			if change == "invalid-sfu" {
				if joinErrors != 1 || h.sfu.CaptureDevicePeer(device) != (sfu.PeerRef{}) {
					t.Fatalf("failed join did not preserve eviction authority: errors=%d", joinErrors)
				}
			} else if joinErrors != 0 {
				t.Fatalf("unexpected join errors: %d", joinErrors)
			}
			if fresh != nil {
				ref := h.sfu.CaptureDevicePeer(device)
				if ref == old || !h.sfu.IsCurrentPeerForSession(ref, "room_"+target, user, device, hash) {
					t.Fatal("replacement peer lost")
				}
				if sfuTransfer {
					send(a, "sfu.leave", "current-sfu-leave", map[string]any{"room_id": "room_" + target})
					ping(a, "leave-complete")
					want := 0
					if change == "switch" && adminReason == "" {
						want = 1
					}
					if h.sfu.CaptureDevicePeer(device) != (sfu.PeerRef{}) || h.SFUMetrics().ActivePeers != want {
						t.Error("current SFU leave removed wrong peer")
					}
					return
				}
				if change == "rejoin" {
					// A current room switch must actually close the previous peer.
					send(a, "voice.join", "current-switch", map[string]any{"channel_id": second})
					ping(a, "switch-complete")
					h.mu.RLock()
					currentRoom := h.voiceDeviceRoom[device]
					h.mu.RUnlock()
					if currentRoom != second || h.SFUMetrics().ActivePeers != 0 {
						t.Fatal("current switch retained old peer")
					}
					fresh = offer(a, second)
					for {
						ev := read(a)
						if ev.Type == "sfu.error" {
							t.Fatalf("switch join denied: %s", ev.Payload)
						}
						if ev.Type == "sfu.answer" {
							accept(fresh, ev)
							break
						}
					}
					send(a, "voice.leave", "fallback-leave", map[string]any{})
				} else {
					if change == "switch" {
						send(a, "voice.leave", "wrong-room", map[string]any{"channel_id": room})
						ping(a, "wrong-room-complete")
						if !h.sfu.IsCurrentPeerForSession(ref, "room_"+target, user, device, hash) {
							t.Fatal("wrong-room leave removed fresh peer")
						}
					}
					send(a, "voice.leave", "explicit-leave", map[string]any{"channel_id": target})
				}
				ping(a, "leave-complete")
				if h.SFUMetrics().ActivePeers != 0 {
					t.Error("current leave retained peer")
				}
				h.mu.RLock()
				currentRoom := h.voiceDeviceRoom[device]
				h.mu.RUnlock()
				if currentRoom != "" {
					t.Error("current leave retained roster")
				}
			}
		})
	}
}

// Lose an actual established Pion transport without closing its signaling
// WebSocket. The paused writer exposes recovery delivery after re-admission.
func TestSFUTransportFailureRecoveryAuthority(t *testing.T) {
	for _, change := range []string{"genuine", "rejoin", "other-room", "late-callback", "different-session"} {
		t.Run(change, func(t *testing.T) {
			t.Parallel()
			h, st, admin, user, _ := setupHubWithUsersAndChannels(t)
			t.Cleanup(h.CloseSFU)
			h.SetSFUICEServers([]webrtc.ICEServer{})
			const room, other, device, hash = "voice-failed", "voice-unrelated", "dev-bob", "failure-session"
			now := time.Now().Unix()
			for _, id := range []string{room, other} {
				if err := st.CreateChannelWithACL(store.Channel{ChannelID: id, Name: id, Kind: "voice", CreatedBy: admin, CreatedAt: now, AllowedUsers: []string{user, admin}}); err != nil {
					t.Fatal(err)
				}
			}
			if err := st.CreateSession(hash, user, device, time.Now().Add(time.Hour).Unix()); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 65*time.Second)
			defer cancel()
			var armed atomic.Bool
			var once sync.Once
			entered, released := make(chan struct{}), make(chan struct{})
			release := func() { once.Do(func() { close(released) }) }
			conn, closeConn := dialTestWS(t, func(w http.ResponseWriter, r *http.Request) {
				h.HandleWSWithOptions(w, r, user, device, "member", ClientOptions{SessionTokenHash: hash, ValidateMCPLive: func() ([]string, []string, error) {
					if armed.CompareAndSwap(true, false) {
						close(entered)
						select {
						case <-released:
						case <-ctx.Done():
							return nil, nil, ctx.Err()
						}
					}
					return nil, nil, nil
				}})
			})
			defer closeConn()
			defer release()
			send := func(typ, id string, payload any) {
				t.Helper()
				p, err := json.Marshal(payload)
				if err != nil {
					t.Fatal(err)
				}
				wire, err := json.Marshal(Envelope{Type: typ, ID: id, Payload: p})
				if err != nil {
					t.Fatal(err)
				}
				if err := conn.Write(ctx, websocket.MessageText, wire); err != nil {
					t.Fatal(err)
				}
			}
			read := func() Envelope {
				t.Helper()
				_, wire, err := conn.Read(ctx)
				if err != nil {
					t.Fatal(err)
				}
				var ev Envelope
				if err := json.Unmarshal(wire, &ev); err != nil {
					t.Fatal(err)
				}
				return ev
			}
			ping := func(id string) {
				t.Helper()
				send("ping", id, nil)
				for ev := read(); ev.Type != "pong" || ev.ID != id; ev = read() {
				}
			}
			offer := func() *webrtc.PeerConnection {
				t.Helper()
				pc, err := webrtc.NewPeerConnection(webrtc.Configuration{})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = pc.Close() })
				if _, err := pc.AddTransceiverFromKind(webrtc.RTPCodecTypeAudio, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionRecvonly}); err != nil {
					t.Fatal(err)
				}
				o, err := pc.CreateOffer(nil)
				if err != nil {
					t.Fatal(err)
				}
				gathered := webrtc.GatheringCompletePromise(pc)
				if err := pc.SetLocalDescription(o); err != nil {
					t.Fatal(err)
				}
				select {
				case <-gathered:
				case <-ctx.Done():
					t.Fatal("client gathering did not complete")
				}
				send("sfu.join", "join-sfu", map[string]any{"room_id": "room_" + room, "sdp": pc.LocalDescription().SDP})
				return pc
			}
			apply := func(pc *webrtc.PeerConnection, ev Envelope) {
				t.Helper()
				switch ev.Type {
				case "sfu.error":
					t.Fatalf("SFU rejected join: %s", ev.Payload)
				case "sfu.answer":
					var p struct {
						SDP string `json:"sdp"`
					}
					if err := json.Unmarshal(ev.Payload, &p); err != nil {
						t.Fatal(err)
					}
					if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: p.SDP}); err != nil {
						t.Fatal(err)
					}
				case "sfu.ice":
					var p struct {
						Candidate webrtc.ICECandidateInit `json:"candidate"`
					}
					if err := json.Unmarshal(ev.Payload, &p); err != nil {
						t.Fatal(err)
					}
					if err := pc.AddICECandidate(p.Candidate); err != nil {
						t.Fatal(err)
					}
				}
			}
			ping("ready")
			rosterRoom := room
			if change == "other-room" {
				rosterRoom = other
			}
			send("voice.join", "voice-join", map[string]any{"channel_id": rosterRoom, "media_e2ee": true})
			pc := offer()
			for {
				ev := read()
				apply(pc, ev)
				if ev.Type == "sfu.telemetry" {
					var p map[string]any
					if err := json.Unmarshal(ev.Payload, &p); err != nil {
						t.Fatal(err)
					}
					if p["conn_state"] == "connected" {
						break
					}
				}
			}
			old := h.sfu.CaptureDevicePeer(device)
			if !h.sfu.IsCurrentPeerForSession(old, "room_"+room, user, device, hash) {
				t.Fatal("missing connected peer")
			}
			ping("connected")
			if change == "late-callback" || change == "different-session" {
				// Pause the actual Manager callback after removal but before
				// the Hub can inspect its roster or queue a recovery event.
				captured := make(chan sfu.PeerRef, 1)
				done := make(chan struct{})
				resume := make(chan struct{})
				var releaseOnce sync.Once
				resumeCallback := func() { releaseOnce.Do(func() { close(resume) }) }
				defer resumeCallback()
				var first atomic.Bool
				h.sfu.SetPeerFailureSignaling(func(r, d string, ref sfu.PeerRef, reason string) {
					if first.CompareAndSwap(false, true) {
						captured <- ref
						select {
						case <-resume:
						case <-ctx.Done():
						}
						h.handleSFUTransportFailure(r, d, ref, reason)
						close(done)
						return
					}
					h.handleSFUTransportFailure(r, d, ref, reason)
				})
				if err := pc.Close(); err != nil {
					t.Fatal(err)
				}
				select {
				case ref := <-captured:
					if ref != old {
						t.Fatal("failure captured wrong peer")
					}
				case <-ctx.Done():
					t.Fatal("failure callback not reached")
				}
				if h.sfu.CaptureDevicePeer(device) != (sfu.PeerRef{}) {
					t.Fatal("callback before removal")
				}
				if change == "different-session" {
					const newer = "failure-replacement"
					if err := st.CreateSession(newer, user, device, time.Now().Add(time.Hour).Unix()); err != nil {
						t.Fatal(err)
					}
					next, closeNext := dialTestWS(t, func(w http.ResponseWriter, r *http.Request) {
						h.HandleWSWithOptions(w, r, user, device, "member", ClientOptions{SessionTokenHash: newer})
					})
					defer closeNext()
					conn = next
					ping("replacement-socket-ready")
					h.mu.RLock()
					current := h.clients[device]
					h.mu.RUnlock()
					if current == nil || current.sessionTokenHash != newer {
						t.Fatal("replacement credential not registered")
					}
				}
				send("voice.leave", "old-roster-leave", map[string]any{"channel_id": room})
				send("voice.join", "fresh-roster", map[string]any{"channel_id": room, "muted": true, "media_e2ee": true})
				ping("fresh-roster-ready")
				var ref sfu.PeerRef
				if change == "late-callback" {
					fresh := offer()
					for {
						ev := read()
						apply(fresh, ev)
						if ev.Type == "sfu.answer" {
							break
						}
					}
					ref = h.sfu.CaptureDevicePeer(device)
					if ref == old || !h.sfu.IsCurrentPeerForSession(ref, "room_"+room, user, device, hash) {
						t.Fatal("fresh peer missing before callback")
					}
				}
				resumeCallback()
				select {
				case <-done:
				case <-ctx.Done():
					t.Fatal("callback did not complete")
				}
				// Callback completion orders the recovery queue before pong.
				send("ping", "callback-complete", nil)
				for {
					ev := read()
					if ev.Type == "sfu.rejoin_required" {
						t.Error("delayed failure control reached replacement")
					}
					if ev.Type == "pong" && ev.ID == "callback-complete" {
						break
					}
				}
				h.mu.RLock()
				roster := h.voiceDeviceRoom[device]
				p := h.voiceRooms[room][device]
				preserved := p != nil && p.UserID == user && p.Muted && p.MediaE2EE
				h.mu.RUnlock()
				if roster != room || !preserved {
					t.Error("delayed callback removed replacement roster")
				}
				if h.sfu.CaptureDevicePeer(device) != ref {
					t.Fatal("delayed callback changed replacement peer")
				}
				return
			}
			h.mu.RLock()
			c := h.clients[device]
			h.mu.RUnlock()
			if c == nil {
				t.Fatal("socket missing")
			}
			armed.Store(true)
			h.SendToDevice(device, "fixture.before", nil)
			select {
			case <-entered:
			case <-ctx.Done():
				t.Fatal("writer barrier missing")
			}
			// This closes the actual remote ICE/DTLS leg. The server must
			// independently observe the loss and invoke its normal callback.
			if err := pc.Close(); err != nil {
				t.Fatal(err)
			}
			tick := time.NewTicker(10 * time.Millisecond)
			defer tick.Stop()
			var recoveryID string
			for recoveryID == "" {
				h.mu.Lock()
				var held []outboundFrame
				for len(c.Send) > 0 {
					frame := <-c.Send
					held = append(held, frame)
					var ev Envelope
					if err := json.Unmarshal(frame.payload, &ev); err != nil {
						h.mu.Unlock()
						t.Fatal(err)
					}
					if ev.Type == "sfu.rejoin_required" {
						recoveryID = ev.ID
					}
				}
				for _, frame := range held {
					c.Send <- frame
				}
				h.mu.Unlock()
				if recoveryID != "" {
					break
				}
				select {
				case <-tick.C:
				case <-ctx.Done():
					t.Fatal("real transport failure did not queue recovery")
				}
			}
			if h.sfu.CaptureDevicePeer(device) != (sfu.PeerRef{}) {
				t.Fatal("failed peer not removed")
			}
			h.mu.RLock()
			roster := h.voiceDeviceRoom[device]
			h.mu.RUnlock()
			wantRoster := ""
			if change == "other-room" {
				wantRoster = other
			}
			if roster != wantRoster {
				t.Errorf("transport failure removed wrong roster: got=%q want=%q", roster, wantRoster)
			}
			var fresh *webrtc.PeerConnection
			if change == "rejoin" {
				send("voice.join", "voice-rejoin", map[string]any{"channel_id": room, "media_e2ee": true})
				fresh = offer()
				for {
					ref := h.sfu.CaptureDevicePeer(device)
					if ref != old && h.sfu.IsCurrentPeerForSession(ref, "room_"+room, user, device, hash) {
						break
					}
					select {
					case <-tick.C:
					case <-ctx.Done():
						t.Fatal("replacement peer not published")
					}
				}
			}
			release()
			send("ping", "after-recovery", nil)
			recoveries, answers := 0, 0
			for {
				ev := read()
				if ev.Type == "sfu.rejoin_required" {
					recoveries++
					var p map[string]any
					if err := json.Unmarshal(ev.Payload, &p); err != nil || ev.ID != recoveryID || p["room_id"] != "room_"+room || (p["reason"] != "ice_failed" && p["reason"] != "connection_closed") {
						t.Fatalf("wrong recovery control: %s", ev.Payload)
					}
				}
				if ev.Type == "sfu.answer" {
					answers++
					if fresh == nil {
						t.Fatal("unexpected SDP answer")
					}
					apply(fresh, ev)
				}
				if ev.Type == "pong" && ev.ID == "after-recovery" {
					break
				}
			}
			wantRecovery, wantAnswers := 1, 0
			if fresh != nil {
				wantRecovery, wantAnswers = 0, 1
			}
			if recoveries != wantRecovery || answers != wantAnswers {
				t.Errorf("stale recovery delivered: recoveries=%d want=%d answers=%d want=%d", recoveries, wantRecovery, answers, wantAnswers)
			}
			if fresh != nil {
				ref := h.sfu.CaptureDevicePeer(device)
				h.mu.RLock()
				roster = h.voiceDeviceRoom[device]
				h.mu.RUnlock()
				if ref == old || !h.sfu.IsCurrentPeerForSession(ref, "room_"+room, user, device, hash) || roster != room {
					t.Fatal("replacement state lost")
				}
			}
		})
	}
}

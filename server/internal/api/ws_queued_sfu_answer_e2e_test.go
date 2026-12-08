package api

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/coder/websocket"
	"github.com/pion/webrtc/v4"
	"hypercord/server/internal/store"
)

func TestQueuedSFUInitialAnswerAuthority(t *testing.T) {
	testQueuedSFUAnswerAuthority(t, false)
}

func TestQueuedSFURenegotiationAnswerAuthority(t *testing.T) {
	testQueuedSFUAnswerAuthority(t, true)
}

func testQueuedSFUAnswerAuthority(t *testing.T, renegotiate bool) {
	t.Helper()
	for _, change := range []string{"unchanged_voice", "unchanged_text", "acl", "role", "permission", "disabled", "expiry", "device", "logout", "binding", "deleted", "dm", "malformed_acl", "storage_error", "leave", "rejoin", "switch"} {
		t.Run(change, func(t *testing.T) {
			srv, router := newTestServer(t, 5)
			srv.hub.SetSFUICEServersProvider(nil)
			srv.hub.SetSFUICEServers([]webrtc.ICEServer{})
			t.Cleanup(srv.hub.CloseSFU)
			role := "member"
			if change == "role" {
				role = "admin"
			}
			token := createTestSession(t, srv, "sfu-recipient", role)
			peerToken := createTestSession(t, srv, "sfu-observer", "admin")
			actor, err := srv.store.GetUserByUsername("sfu-recipient")
			if err != nil {
				t.Fatal(err)
			}
			observer, err := srv.store.GetUserByUsername("sfu-observer")
			if err != nil {
				t.Fatal(err)
			}
			const channel, second = "sfu-fixture", "sfu-second"
			kind := "voice"
			if change == "unchanged_text" {
				kind = "text"
			}
			acl := []string{actor.UserID, observer.UserID}
			if change == "role" {
				acl = []string{observer.UserID}
			}
			for _, id := range []string{channel, second} {
				if err := srv.store.CreateChannelWithACL(store.Channel{ChannelID: id, Name: id, Kind: kind, CreatedBy: observer.UserID, CreatedAt: 1, AllowedUsers: acl}); err != nil {
					t.Fatal(err)
				}
			}
			peerDevice, peerCtx, peerConn, releasePeer := openPausedRecipientSocket(t, srv, router, "/api/ws-ticket", peerToken)
			releasePeer()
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
				offer, err := pc.CreateOffer(nil)
				if err != nil {
					t.Fatal(err)
				}
				if err := pc.SetLocalDescription(offer); err != nil {
					t.Fatal(err)
				}
				return pc, offer.SDP
			}
			pc, offer := newOffer()
			room := "room_" + channel
			eventType := "sfu.join"
			var beforePause func(context.Context, *websocket.Conn)
			if renegotiate {
				eventType = "sfu.offer"
				beforePause = func(ctx context.Context, conn *websocket.Conn) {
					sendWSEvent(t, conn, "sfu.join", map[string]any{"room_id": room, "sdp": offer})
					for {
						_, raw, err := conn.Read(ctx)
						if err != nil {
							t.Fatal(err)
						}
						var ev struct {
							Type    string         `json:"t"`
							Payload map[string]any `json:"payload"`
						}
						if err := json.Unmarshal(raw, &ev); err != nil {
							t.Fatal(err)
						}
						if ev.Type != "sfu.answer" {
							continue
						}
						sdp, ok := ev.Payload["sdp"].(string)
						if !ok || ev.Payload["room_id"] != room || ev.Payload["type"] != "answer" || ev.Payload["peer_count"] != float64(1) {
							t.Fatal("invalid initial handshake")
						}
						if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: sdp}); err != nil {
							t.Fatal(err)
						}
						break
					}
					next, err := pc.CreateOffer(&webrtc.OfferOptions{ICERestart: true})
					if err != nil {
						t.Fatal(err)
					}
					if err := pc.SetLocalDescription(next); err != nil {
						t.Fatal(err)
					}
					offer = next.SDP
				}
			}
			device, ctx, conn, release := openPausedRecipientSocketAfter(t, srv, router, "/api/ws-ticket", token, false, beforePause)
			probe := func(id string) {
				t.Helper()
				sendWSEvent(t, conn, "signal", map[string]any{"to_device_id": peerDevice, "call_id": id, "seq": 1, "blob": "fixture", "nonce": "fixture"})
				for {
					_, raw, err := peerConn.Read(peerCtx)
					if err != nil {
						t.Fatal(err)
					}
					var ev struct {
						Type    string         `json:"t"`
						Payload map[string]any `json:"payload"`
					}
					if err := json.Unmarshal(raw, &ev); err != nil {
						t.Fatal(err)
					}
					if ev.Type == "signal" && ev.Payload["call_id"] == id {
						if ev.Payload["from_device_id"] != device {
							t.Fatalf("wrong probe sender: %+v", ev.Payload)
						}
						return
					}
				}
			}
			sendWSEvent(t, conn, eventType, map[string]any{"room_id": room, "sdp": offer})
			probe("answer-enqueued")
			if srv.hub.SFUMetrics().ActivePeers != 1 {
				t.Fatal("real initial SFU peer was not admitted")
			}
			want := 0
			wantRoom := room
			wantControl := false
			switch change {
			case "unchanged_voice", "unchanged_text":
				want = 1
			case "acl":
				err = srv.store.UpdateChannel(channel, channel, []string{observer.UserID})
			case "role":
				err = srv.store.UpdateUserRole(actor.UserID, "member")
			case "permission":
				_, err = srv.store.UpdateUserPermissions(actor.UserID, map[string]bool{"can_use_voice": false})
			case "disabled":
				err = srv.store.DisableUser(actor.UserID)
			case "expiry":
				_, err = srv.store.DB.Exec("UPDATE sessions SET expires_at=1 WHERE user_id=?", actor.UserID)
			case "device":
				err = srv.store.RevokeDevice(actor.UserID, device)
			case "logout":
				_, err = srv.store.DB.Exec("DELETE FROM sessions WHERE user_id=?", actor.UserID)
			case "binding":
				_, err = srv.store.DB.Exec("UPDATE sessions SET user_id=? WHERE user_id=?", observer.UserID, actor.UserID)
			case "deleted":
				err = srv.store.DeleteChannel(channel)
			case "dm":
				_, err = srv.store.DB.Exec("UPDATE channels SET kind='dm' WHERE channel_id=?", channel)
			case "malformed_acl":
				_, err = srv.store.DB.Exec("UPDATE channels SET allowed_users='not-json' WHERE channel_id=?", channel)
			case "storage_error":
				_, err = srv.store.DB.Exec("ALTER TABLE channels RENAME TO unavailable_channels")
			case "leave", "rejoin", "switch":
				sendWSEvent(t, conn, "sfu.leave", map[string]any{"room_id": room})
				probe("leave-dispatched")
				if srv.hub.SFUMetrics().ActivePeers != 0 {
					t.Fatal("SFU leave did not complete")
				}
				if change == "leave" {
					sendWSEvent(t, conn, "sfu.offer", map[string]any{"room_id": room, "sdp": offer})
					probe("rejoin-control-enqueued")
					wantControl = true
				} else {
					pc, offer = newOffer()
					if change == "switch" {
						wantRoom = "room_" + second
					}
					sendWSEvent(t, conn, "sfu.join", map[string]any{"room_id": wantRoom, "sdp": offer})
					probe("fresh-answer-enqueued")
					if srv.hub.SFUMetrics().ActivePeers != 1 {
						t.Fatal("fresh SFU peer not admitted")
					}
					want = 1
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			srv.hub.SendToDevice(device, "fixture.after", nil)
			release()
			var answers []string
			var initialAnswers []bool
			controls := 0
			for {
				_, raw, err := conn.Read(ctx)
				if err != nil {
					t.Fatal(err)
				}
				var ev struct {
					Type    string         `json:"t"`
					ID      string         `json:"id"`
					TS      int64          `json:"ts"`
					Payload map[string]any `json:"payload"`
				}
				if err := json.Unmarshal(raw, &ev); err != nil {
					t.Fatal(err)
				}
				if ev.Type == "fixture.after" {
					break
				}
				if ev.Type == "sfu.rejoin_required" && ev.Payload["reason"] == "peer_missing" {
					controls++
				}
				if ev.Type != "sfu.answer" {
					continue
				}
				sdp, ok := ev.Payload["sdp"].(string)
				initial := ev.Payload["peer_count"] == float64(1) && len(ev.Payload) == 4
				_, hasCount := ev.Payload["peer_count"]
				repeated := !hasCount && len(ev.Payload) == 3
				if !ok || sdp == "" || ev.Payload["type"] != "answer" || (!initial && !(renegotiate && repeated)) || ev.ID == "" || ev.TS <= 0 {
					t.Fatalf("invalid answer envelope")
				}
				initialAnswers = append(initialAnswers, initial)
				if want == 1 && ev.Payload["room_id"] != wantRoom {
					t.Errorf("initial answer room=%v want=%s", ev.Payload["room_id"], wantRoom)
				}
				answers = append(answers, sdp)
			}
			if len(answers) != want {
				t.Errorf("answers=%d want=%d", len(answers), want)
			}
			if want == 1 && len(answers) == 1 {
				wantInitial := !renegotiate || change == "rejoin" || change == "switch"
				if initialAnswers[0] != wantInitial {
					t.Errorf("initial answer shape=%v want=%v", initialAnswers[0], wantInitial)
				}
				if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answers[0]}); err != nil {
					t.Errorf("real Pion rejected delivered answer: %v", err)
				}
			}
			if (controls == 1) != wantControl || controls > 1 {
				t.Errorf("missing-peer control count=%d want=%v", controls, wantControl)
			}
		})
	}
}

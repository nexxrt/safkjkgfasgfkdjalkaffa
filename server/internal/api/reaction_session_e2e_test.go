package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/coder/websocket"
	"hypercord/server/internal/store"
)

func TestSessionReactionToggleOverWebSocket(t *testing.T) {
	srv, router := newTestServer(t, 3)
	actorToken := createTestSession(t, srv, "react-actor", "member")
	peerToken := createTestSession(t, srv, "react-peer", "member")
	actor, err := srv.store.GetUserByUsername("react-actor")
	if err != nil {
		t.Fatal(err)
	}
	peer, err := srv.store.GetUserByUsername("react-peer")
	if err != nil {
		t.Fatal(err)
	}
	const ch = "reaction-channel"
	const id = "reaction-message"
	if err := srv.store.CreateChannel(store.Channel{ChannelID: ch, Name: ch, CreatedBy: peer.UserID, CreatedAt: 1}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := srv.store.InsertMessageForUser(store.Message{MessageID: id, ChannelID: ch, SenderUserID: peer.UserID, SenderDeviceID: "fixture-device", KeyEpoch: 1, Ciphertext: "fixture", Nonce: "fixture", CreatedAt: 1}, "member"); err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(router)
	defer ts.Close()
	a := dialTestWS(t, ts.URL, actorToken)
	defer a.CloseNow()
	b := dialTestWS(t, ts.URL, peerToken)
	defer b.CloseNow()
	readWSEvent(t, a, "voice.snapshot", 3*time.Second)
	readWSEvent(t, b, "voice.snapshot", 3*time.Second)
	type event struct {
		Type    string `json:"t"`
		ID      string `json:"id"`
		Payload struct {
			MessageID string `json:"message_id"`
			UserID    string `json:"user_id"`
			Emoji     string `json:"emoji"`
			Active    *bool  `json:"active"`
		} `json:"payload"`
	}
	barrier := func(conn *websocket.Conn, userID string, want *bool) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := conn.Write(ctx, websocket.MessageText, []byte(`{"t":"ping","id":"reaction-barrier"}`)); err != nil {
			t.Fatal(err)
		}
		seen := 0
		for {
			_, raw, err := conn.Read(ctx)
			if err != nil {
				t.Fatal(err)
			}
			var ev event
			if err := json.Unmarshal(raw, &ev); err != nil {
				t.Fatal(err)
			}
			if ev.Type == "msg.react" {
				seen++
				if want == nil || ev.Payload.MessageID != id || ev.Payload.UserID != userID || ev.Payload.Emoji != "👍" || ev.Payload.Active == nil || *ev.Payload.Active != *want {
					t.Fatalf("unexpected reaction: %s", raw)
				}
			}
			if ev.Type == "pong" && ev.ID == "reaction-barrier" {
				break
			}
		}
		expected := 0
		if want != nil {
			expected = 1
		}
		if seen != expected {
			t.Fatalf("reaction events: %d want %d", seen, expected)
		}
	}
	check := func(user string, want int) {
		t.Helper()
		var count int
		if err := srv.store.DB.QueryRow("SELECT COUNT(*) FROM reactions WHERE message_id = ? AND user_id = ? AND emoji = ?", id, user, "👍").Scan(&count); err != nil || count != want {
			t.Fatalf("reaction rows: %d want %d: %v", count, want, err)
		}
	}
	toggle := func(conn, other *websocket.Conn, user string, active bool) {
		t.Helper()
		sendWSEvent(t, conn, "msg.react", map[string]any{"message_id": id, "emoji": "👍"})
		barrier(conn, user, &active)
		// The actor's pong follows dispatch, so the peer's pong follows the queued broadcast.
		barrier(other, user, &active)
	}
	toggle(b, a, peer.UserID, true)
	toggle(a, b, actor.UserID, true)
	check(actor.UserID, 1)
	check(peer.UserID, 1)
	toggle(a, b, actor.UserID, false)
	check(actor.UserID, 0)
	check(peer.UserID, 1)
	if err := srv.store.UpdateChannel(ch, ch, []string{peer.UserID}); err != nil {
		t.Fatal(err)
	}
	sendWSEvent(t, a, "msg.react", map[string]any{"message_id": id, "emoji": "👍"})
	barrier(a, "", nil)
	barrier(b, "", nil)
	check(actor.UserID, 0)
	check(peer.UserID, 1)
	if err := srv.store.UpdateChannel(ch, ch, []string{peer.UserID, actor.UserID}); err != nil {
		t.Fatal(err)
	}
	toggle(a, b, actor.UserID, true)
	check(actor.UserID, 1)
	check(peer.UserID, 1)
}

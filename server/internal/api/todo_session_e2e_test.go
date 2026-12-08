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

func TestSessionTodoToggleOverWebSocket(t *testing.T) {
	srv, router := newTestServer(t, 3)
	actorToken := createTestSession(t, srv, "todo-actor", "member")
	peerToken := createTestSession(t, srv, "todo-peer", "member")
	actor, err := srv.store.GetUserByUsername("todo-actor")
	if err != nil {
		t.Fatal(err)
	}
	peer, err := srv.store.GetUserByUsername("todo-peer")
	if err != nil {
		t.Fatal(err)
	}
	const ch = "todo-channel"
	const id = "todo-message"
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
			ItemIdx   *int   `json:"item_idx"`
			Done      *bool  `json:"done"`
		} `json:"payload"`
	}
	barrier := func(conn *websocket.Conn, userID string, idx int, want *bool) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := conn.Write(ctx, websocket.MessageText, []byte(`{"t":"ping","id":"todo-barrier"}`)); err != nil {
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
			if ev.Type == "msg.todo.toggle" {
				seen++
				if want == nil || ev.Payload.MessageID != id || ev.Payload.UserID != userID || ev.Payload.ItemIdx == nil || *ev.Payload.ItemIdx != idx || ev.Payload.Done == nil || *ev.Payload.Done != *want {
					t.Fatalf("unexpected todo: %s", raw)
				}
			}
			if ev.Type == "pong" && ev.ID == "todo-barrier" {
				break
			}
		}
		expected := 0
		if want != nil {
			expected = 1
		}
		if seen != expected {
			t.Fatalf("todo events: %d want %d", seen, expected)
		}
	}
	check := func(idx, want int) {
		t.Helper()
		var count int
		if err := srv.store.DB.QueryRow("SELECT COUNT(*) FROM todo_checks WHERE message_id = ? AND item_idx = ? AND done = ?", id, idx, want).Scan(&count); err != nil || count != 1 {
			t.Fatalf("todo %d: row count %d want done %d: %v", idx, count, want, err)
		}
	}
	setDone := func(conn, other *websocket.Conn, user string, idx int, done bool) {
		t.Helper()
		sendWSEvent(t, conn, "msg.todo.toggle", map[string]any{"message_id": id, "item_idx": idx, "done": done})
		barrier(conn, user, idx, &done)
		barrier(other, user, idx, &done)
	}
	setDone(b, a, peer.UserID, 0, true)
	check(0, 1)
	setDone(a, b, actor.UserID, 0, false)
	check(0, 0)
	setDone(a, b, actor.UserID, 1000, true)
	setDone(a, b, actor.UserID, 1000, true)
	check(1000, 1)
	check(0, 0)
	for _, idx := range []int{-1, 1001} {
		sendWSEvent(t, a, "msg.todo.toggle", map[string]any{"message_id": id, "item_idx": idx, "done": true})
		barrier(a, "", idx, nil)
		barrier(b, "", idx, nil)
		var count int
		if err := srv.store.DB.QueryRow("SELECT COUNT(*) FROM todo_checks WHERE message_id = ? AND item_idx = ?", id, idx).Scan(&count); err != nil || count != 0 {
			t.Fatalf("out-of-range row: %d %v", count, err)
		}
	}
	if err := srv.store.UpdateChannel(ch, ch, []string{peer.UserID}); err != nil {
		t.Fatal(err)
	}
	sendWSEvent(t, a, "msg.todo.toggle", map[string]any{"message_id": id, "item_idx": 0, "done": true})
	barrier(a, "", 0, nil)
	barrier(b, "", 0, nil)
	check(0, 0)
	check(1000, 1)
	if err := srv.store.UpdateChannel(ch, ch, []string{peer.UserID, actor.UserID}); err != nil {
		t.Fatal(err)
	}
	setDone(a, b, actor.UserID, 0, true)
	check(0, 1)
	check(1000, 1)
}

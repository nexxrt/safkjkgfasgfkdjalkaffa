package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/coder/websocket"
	"hypercord/server/internal/mcp"
	"hypercord/server/internal/store"
)

func TestSessionReceiptAndCursorOverWebSocket(t *testing.T) {
	srv, router := newTestServer(t, 3)
	actorToken := createTestSession(t, srv, "receipt-actor", "member")
	peerToken := createTestSession(t, srv, "receipt-peer", "admin")
	actor, err := srv.store.GetUserByUsername("receipt-actor")
	if err != nil {
		t.Fatal(err)
	}
	peer, err := srv.store.GetUserByUsername("receipt-peer")
	if err != nil {
		t.Fatal(err)
	}
	_, key, err := srv.mcp.CreateMCPKeyForUser(peer.UserID, actor.UserID, "cursor-fixture", []string{mcp.ScopeChatWrite}, "", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	const ch = "receipt-channel"
	if err := srv.store.CreateChannel(store.Channel{ChannelID: ch, Name: ch, CreatedBy: peer.UserID, CreatedAt: 1}); err != nil {
		t.Fatal(err)
	}
	seqs := map[string]int64{}
	for _, id := range []string{"first", "second", "third"} {
		seq, _, err := srv.store.InsertMessageForUser(store.Message{MessageID: id, ChannelID: ch, SenderUserID: peer.UserID, SenderDeviceID: "fixture-device", KeyEpoch: 1, Ciphertext: "fixture", Nonce: "fixture", CreatedAt: 1}, "admin")
		if err != nil {
			t.Fatal(err)
		}
		seqs[id] = seq
	}
	// The global sequence in another channel must not extend this channel.
	foreignSeq, _, err := srv.store.InsertMessageForUser(store.Message{MessageID: "foreign-cursor", ChannelID: "general", SenderUserID: peer.UserID, SenderDeviceID: "fixture-device", KeyEpoch: 1, Ciphertext: "fixture", Nonce: "fixture", CreatedAt: 1}, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if foreignSeq <= seqs["third"] {
		t.Fatal("foreign sequence must exceed the channel maximum")
	}
	ts := httptest.NewServer(router)
	defer ts.Close()
	a := dialTestWS(t, ts.URL, actorToken)
	defer a.CloseNow()
	b := dialTestWS(t, ts.URL, peerToken)
	defer b.CloseNow()
	readWSEvent(t, a, "voice.snapshot", 3*time.Second)
	readWSEvent(t, b, "voice.snapshot", 3*time.Second)
	// The actor is excluded from ack/read broadcasts. A pong on that
	// connection establishes that dispatch finished; then drain the peer.
	barrier := func(conn *websocket.Conn, wantType string, want map[string]any) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := conn.Write(ctx, websocket.MessageText, []byte(`{"t":"ping","id":"receipt-barrier"}`)); err != nil {
			t.Fatal(err)
		}
		seen := 0
		for {
			_, raw, err := conn.Read(ctx)
			if err != nil {
				t.Fatal(err)
			}
			var ev struct {
				Type    string         `json:"t"`
				ID      string         `json:"id"`
				Payload map[string]any `json:"payload"`
			}
			if err := json.Unmarshal(raw, &ev); err != nil {
				t.Fatal(err)
			}
			if ev.Type == "msg.read" || ev.Type == "msg.ack" {
				seen++
				if ev.Type != wantType || want == nil || ev.Payload["user_id"] != actor.UserID {
					t.Fatalf("unexpected event: %s", raw)
				}
				for k, v := range want {
					if ev.Payload[k] != v {
						t.Fatalf("payload %s: %s", k, raw)
					}
				}
				if ev.Type == "msg.ack" {
					if at, ok := ev.Payload["at"].(float64); !ok || at <= 0 {
						t.Fatalf("receipt time: %s", raw)
					}
				}
			}
			if ev.Type == "pong" && ev.ID == "receipt-barrier" {
				break
			}
		}
		expected := 0
		if want != nil {
			expected = 1
		}
		if seen != expected {
			t.Fatalf("event count %d want %d", seen, expected)
		}
	}
	ack := func(id, status string, allowed bool) {
		t.Helper()
		sendWSEvent(t, a, "msg.ack", map[string]any{"message_id": id, "status": status})
		barrier(a, "", nil)
		if allowed {
			barrier(b, "msg.ack", map[string]any{"message_id": id, "status": status})
		} else {
			barrier(b, "", nil)
		}
	}
	mark := func(seq, want int64, allowed bool) {
		t.Helper()
		sendWSEvent(t, a, "msg.read", map[string]any{"channel_id": ch, "up_to_seq": seq})
		barrier(a, "", nil)
		if allowed {
			barrier(b, "msg.read", map[string]any{"channel_id": ch, "up_to_seq": float64(want)})
		} else {
			barrier(b, "", nil)
		}
		reads, err := srv.store.ListChannelReads(ch)
		if err != nil || reads[actor.UserID] != want {
			t.Fatalf("cursor: %v %v", reads, err)
		}
	}
	ack("first", "delivered", true)
	ack("first", "read", true)
	var delivered, read int64
	if err := srv.store.DB.QueryRow("SELECT delivered_at, read_at FROM receipts WHERE message_id = 'first' AND user_id = ?", actor.UserID).Scan(&delivered, &read); err != nil || delivered <= 0 || read < delivered {
		t.Fatalf("receipt: %d %d %v", delivered, read, err)
	}
	mark(seqs["second"], seqs["second"], true)
	mark(seqs["first"], seqs["second"], true)
	mark(0, seqs["second"], false)
	mark(foreignSeq, seqs["second"], false)
	mark(1<<63-1, seqs["second"], false)
	// Check the real MCP HTTP path returns and broadcasts the same effective cursor.
	callMCP := func(seq int64, allowed bool) {
		t.Helper()
		raw, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": "chat_mark_read", "arguments": map[string]any{"channel_id": ch, "up_to_seq": seq}}})
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequest(http.MethodPost, ts.URL+"/mcp", bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("Content-Type", "application/json")
		client := &http.Client{Timeout: 5 * time.Second}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var out struct {
			Error  any `json:"error"`
			Result *struct {
				IsError bool `json:"isError"`
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
			} `json:"result"`
		}
		if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		success := res.StatusCode == http.StatusOK && out.Error == nil && out.Result != nil && !out.Result.IsError
		if success != allowed {
			t.Fatalf("MCP success %t want %t", success, allowed)
		}
		if allowed {
			if len(out.Result.Content) != 1 {
				t.Fatalf("MCP content count: %d", len(out.Result.Content))
			}
			var reply struct {
				UpToSeq int64 `json:"up_to_seq"`
			}
			if err := json.Unmarshal([]byte(out.Result.Content[0].Text), &reply); err != nil || reply.UpToSeq != seqs["second"] {
				t.Fatalf("MCP cursor: %d %v", reply.UpToSeq, err)
			}
			for _, c := range []*websocket.Conn{a, b} {
				barrier(c, "msg.read", map[string]any{"channel_id": ch, "up_to_seq": float64(seqs["second"])})
			}
		} else {
			barrier(a, "", nil)
			barrier(b, "", nil)
		}
	}
	callMCP(seqs["first"], true)
	callMCP(foreignSeq, false)
	callMCP(1<<53-1, false)
	if reads, err := srv.store.ListChannelReads(ch); err != nil || reads[actor.UserID] != seqs["second"] {
		t.Fatalf("denied MCP cursor changed state: %v %v", reads, err)
	}
	if err := srv.store.UpdateChannel(ch, ch, []string{peer.UserID}); err != nil {
		t.Fatal(err)
	}
	ack("third", "read", false)
	mark(seqs["third"], seqs["second"], false)
	callMCP(seqs["third"], false)
	var n int
	if err := srv.store.DB.QueryRow("SELECT COUNT(*) FROM receipts WHERE message_id = 'third'").Scan(&n); err != nil || n != 0 {
		t.Fatalf("denied receipt: %d %v", n, err)
	}
	if err := srv.store.UpdateChannel(ch, ch, []string{peer.UserID, actor.UserID}); err != nil {
		t.Fatal(err)
	}
	ack("third", "read", true)
	mark(seqs["third"], seqs["third"], true)
}

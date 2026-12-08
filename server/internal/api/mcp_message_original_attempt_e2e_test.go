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
)

func TestMCPMessageOriginalAttemptOverHTTP(t *testing.T) {
	srv, router := newTestServer(t, 3)
	createTestSession(t, srv, "attempt-owner", "member")
	token := createTestSession(t, srv, "attempt-observer", "admin")
	owner, err := srv.store.GetUserByUsername("attempt-owner")
	if err != nil {
		t.Fatal(err)
	}
	observer, err := srv.store.GetUserByUsername("attempt-observer")
	if err != nil {
		t.Fatal(err)
	}
	credential, key, err := srv.mcp.CreateMCPKeyForUser(observer.UserID, owner.UserID, "attempt-fixture", []string{mcp.ScopeChatWrite}, "", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(router)
	defer ts.Close()
	conn := dialTestWS(t, ts.URL, token)
	defer conn.CloseNow()
	readWSEvent(t, conn, "voice.snapshot", 3*time.Second)
	id := "mcp-original-attempt"
	type reply struct {
		Seq      int64 `json:"seq"`
		Inserted bool  `json:"inserted"`
	}
	call := func(tool string, args map[string]any, wantSuccess bool) reply {
		t.Helper()
		raw, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": tool, "arguments": args}})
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
		if success != wantSuccess {
			t.Errorf("%s success=%t want=%t", tool, success, wantSuccess)
		}
		var result reply
		if success {
			if len(out.Result.Content) != 1 {
				t.Fatal("MCP content count")
			}
			if err := json.Unmarshal([]byte(out.Result.Content[0].Text), &result); err != nil {
				t.Fatal(err)
			}
		}
		return result
	}
	barrier := func(want string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := conn.Write(ctx, websocket.MessageText, []byte(`{"t":"ping","id":"attempt-barrier"}`)); err != nil {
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
			if ev.Type == "msg.new" || ev.Type == "msg.edit" {
				seen++
				if ev.Type != want || ev.Payload["message_id"] != id {
					t.Errorf("unexpected event: %s", raw)
				}
				if ev.Type == "msg.new" && ev.Payload["silent"] != true {
					t.Errorf("silent hint: %s", raw)
				}
			}
			if ev.Type == "pong" && ev.ID == "attempt-barrier" {
				break
			}
		}
		expected := 0
		if want != "" {
			expected = 1
		}
		if seen != expected {
			t.Errorf("events: %d want %d", seen, expected)
		}
	}
	args := map[string]any{"message_id": id, "channel_id": "general", "key_epoch": 1, "ciphertext": "original", "nonce": "original-nonce", "silent": true}
	first := call("chat_send_message", args, true)
	if !first.Inserted || first.Seq <= 0 {
		t.Fatalf("initial send: %+v", first)
	}
	barrier("msg.new")
	call("chat_edit_message", map[string]any{"message_id": id, "ciphertext": "edited", "nonce": "edited-nonce"}, true)
	barrier("msg.edit")
	exact := call("chat_send_message", args, true)
	if exact.Inserted || exact.Seq != first.Seq {
		t.Errorf("exact retry: %+v", exact)
	}
	barrier("")
	args["silent"] = false
	call("chat_send_message", args, false)
	barrier("")
	args["silent"] = true
	args["ciphertext"] = "edited"
	args["nonce"] = "edited-nonce"
	call("chat_send_message", args, false)
	barrier("")
	// The revoked credential cannot recover the old result or create a new row.
	if err := srv.store.RevokeMCPAPIKey(credential.KeyID, time.Now().Unix()); err != nil {
		t.Fatal(err)
	}
	args["ciphertext"] = "original"
	args["nonce"] = "original-nonce"
	call("chat_send_message", args, false)
	barrier("")
	args["message_id"] = "after-revocation"
	call("chat_send_message", args, false)
	barrier("")
	var count int
	if err := srv.store.DB.QueryRow("SELECT COUNT(*) FROM messages WHERE message_id='after-revocation'").Scan(&count); err != nil || count != 0 {
		t.Fatalf("denied message: %d %v", count, err)
	}
	// A distinct authorized key can still send; revocation is credential-scoped.
	_, key, err = srv.mcp.CreateMCPKeyForUser(observer.UserID, owner.UserID, "replacement-fixture", []string{mcp.ScopeChatWrite}, "", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	args["message_id"] = id
	call("chat_send_message", args, false)
	barrier("")
	stored, err := srv.store.GetMessageByID(id)
	if err != nil || stored.Seq != first.Seq || stored.Ciphertext != "edited" || stored.Nonce != "edited-nonce" || stored.SenderUserID != owner.UserID {
		t.Fatalf("stored record: %+v %v", stored, err)
	}
	id = "replacement-send"
	args["message_id"] = id
	if result := call("chat_send_message", args, true); !result.Inserted || result.Seq <= first.Seq {
		t.Fatalf("replacement send: %+v", result)
	}
	barrier("msg.new")
}

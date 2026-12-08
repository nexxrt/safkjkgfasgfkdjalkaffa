package main

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"hypercord/server/internal/e2ee"
)

func TestKanbanBotSlashCommandsUnicodeV3AndConcurrency(t *testing.T) {
	priv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	roomKey := make([]byte, e2ee.KeySize)
	_, _ = rand.Read(roomKey)

	var mu sync.Mutex
	var createdTitles []string
	var createdPrios []string
	var sentReplies []string

	mockSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var rpc struct {
			ID     any `json:"id"`
			Params struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			} `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&rpc)

		reply := func(payload any) {
			txt, _ := json.Marshal(payload)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0", "id": rpc.ID,
				"result": map[string]any{
					"content": []map[string]any{{"type": "text", "text": string(txt)}},
				},
			})
		}

		switch rpc.Params.Name {
		case "room_keys_list":
			reply(map[string]any{"device_id": "bot-kanban-1", "keys": []any{}})
		case "kanban_create_task":
			title, _ := rpc.Params.Arguments["title"].(string)
			prio, _ := rpc.Params.Arguments["priority"].(string)
			mu.Lock()
			createdTitles = append(createdTitles, title)
			createdPrios = append(createdPrios, prio)
			mu.Unlock()
			reply(map[string]any{"task": map[string]any{"task_id": "t-new-1", "title": title, "priority": prio}})
		case "kanban_list_tasks":
			reply(map[string]any{"total": 4, "columns": map[string]int{"todo": 1, "in_progress": 1, "review": 1, "done": 1}})
		case "chat_send_message":
			msgID, _ := rpc.Params.Arguments["message_id"].(string)
			devID, _ := rpc.Params.Arguments["sender_device_id"].(string)
			epF, _ := rpc.Params.Arguments["key_epoch"].(float64)
			ct, _ := rpc.Params.Arguments["ciphertext"].(string)
			nonce, _ := rpc.Params.Arguments["nonce"].(string)
			plain, err := e2ee.DecryptMessageAny(roomKey, msgID, devID, int(epF), ct, nonce)
			if err == nil {
				if txt, _ := plain["text"].(string); txt != "" {
					mu.Lock()
					sentReplies = append(sentReplies, txt)
					mu.Unlock()
				}
			}
			reply(map[string]any{"ok": true})
		case "kanban_list_events":
			reply(map[string]any{"events": []any{}, "next_after_id": 0, "latest_event_id": 0})
		default:
			reply(map[string]any{"ok": true})
		}
	}))
	defer mockSrv.Close()

	bot, err := newKanbanBot(botConfig{
		BaseURL:         mockSrv.URL,
		APIKey:          "hcmcp_test_key",
		Channel:         "general",
		DataDir:         t.TempDir(),
		ManualRoomKey:   roomKey,
		ManualRoomEpoch: 3,
	}, priv.Bytes(), base64.RawURLEncoding.EncodeToString(priv.PublicKey().Bytes()), nil)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Regression for Unicode case-folding slice-bounds panic (`İ` U+0130 expands 2B -> 3B under strings.ToLower)!
	//    Also encrypted using CNSA 2.0 v3 AES-256-GCM to verify v3 decryption in kanban-bot!
	unicodeCmd := "/task İstanbul Kelvin fix [HIGH]"
	ctV3, nonceV3, err := e2ee.EncryptMessageV3(roomKey, "msg-uni-1", "dev-alice", 3, map[string]any{"text": unicodeCmd})
	if err != nil {
		t.Fatal(err)
	}
	payloadUni, _ := json.Marshal(map[string]any{
		"message_id": "msg-uni-1", "channel_id": "general", "sender_user_id": "u-alice",
		"sender_device_id": "dev-alice", "key_epoch": 3, "ciphertext": ctV3, "nonce": nonceV3,
	})
	bot.handleIncomingSlashCommand(context.Background(), payloadUni)

	mu.Lock()
	if len(createdTitles) != 1 || createdPrios[0] != "high" || !strings.Contains(createdTitles[0], "İstanbul") {
		t.Fatalf("unicode /task failed: titles=%v prios=%v", createdTitles, createdPrios)
	}
	mu.Unlock()

	// 2. /kanban, /remind, /help commands all work and reply encrypted; self-messages are ignored.
	for i, cmdText := range []string{"/kanban", "/remind Deploy Friday", "/help"} {
		mid := "msg-cmd-" + string(rune('a'+i))
		ct, n, _ := e2ee.EncryptMessage(roomKey, mid, "dev-alice", 3, map[string]any{"text": cmdText})
		pl, _ := json.Marshal(map[string]any{
			"message_id": mid, "channel_id": "general", "sender_user_id": "u-alice",
			"sender_device_id": "dev-alice", "key_epoch": 3, "ciphertext": ct, "nonce": n,
		})
		bot.handleIncomingSlashCommand(context.Background(), pl)
	}

	// Self-echo message from bot's own deviceID MUST be ignored!
	bot.mu.Lock()
	botDev := bot.deviceID
	bot.mu.Unlock()
	ctSelf, nSelf, _ := e2ee.EncryptMessage(roomKey, "msg-self", botDev, 3, map[string]any{"text": "/task loop"})
	plSelf, _ := json.Marshal(map[string]any{
		"message_id": "msg-self", "channel_id": "general", "sender_user_id": "u-bot",
		"sender_device_id": botDev, "key_epoch": 3, "ciphertext": ctSelf, "nonce": nSelf,
	})
	bot.handleIncomingSlashCommand(context.Background(), plSelf)

	mu.Lock()
	if len(createdTitles) != 1 {
		t.Fatalf("self-echo created duplicate task! titles=%v", createdTitles)
	}
	if len(sentReplies) < 4 {
		t.Fatalf("expected >=4 encrypted bot replies (/task, /kanban, /remind, /help), got %d: %v", len(sentReplies), sentReplies)
	}
	mu.Unlock()

	// 3. Concurrent pollOnce + slash commands + ensureRoomKey under -race (verifies mutex protection!).
	var wg sync.WaitGroup
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			_ = bot.pollOnce(context.Background())
			_ = bot.ensureRoomKey(context.Background(), true)
			bot.handleIncomingSlashCommand(context.Background(), payloadUni)
		}(g)
	}
	wg.Wait()
}

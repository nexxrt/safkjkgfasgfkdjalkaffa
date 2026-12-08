package main

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"hypercord/server/internal/e2ee"
)

func TestFormatKanbanEventMessage(t *testing.T) {
	users := map[string]string{
		"u1": "@nexxrt",
		"u2": "@forex",
	}
	userFn := func(id string) string {
		if id == "" {
			return "—"
		}
		if label, ok := users[id]; ok {
			return label
		}
		return id
	}

	createdTask, _ := json.Marshal(kanbanTask{
		TaskID:     "t1",
		Title:      "БАГ с профилем",
		ColumnID:   "todo",
		Priority:   "high",
		AssigneeID: "u2",
		CreatedBy:  "u1",
	})
	msg, ok := formatKanbanEventMessage(kanbanEvent{
		EventID:     1,
		TaskID:      "t1",
		Action:      "create",
		ActorUserID: "u1",
		AfterJSON:   string(createdTask),
	}, userFn)
	if !ok {
		t.Fatal("expected formatted create message")
	}
	if !strings.Contains(msg, "создана задача **БАГ с профилем**") ||
		!strings.Contains(msg, "@nexxrt") ||
		!strings.Contains(msg, "@forex") ||
		!strings.Contains(msg, "Высокий") {
		t.Fatalf("unexpected create message:\n%s", msg)
	}

	movedTask, _ := json.Marshal(kanbanTask{
		TaskID:     "t1",
		Title:      "БАГ с профилем",
		ColumnID:   "review",
		Priority:   "high",
		AssigneeID: "u2",
		CreatedBy:  "u1",
		UpdatedBy:  "u2",
	})
	msg, ok = formatKanbanEventMessage(kanbanEvent{
		EventID:     2,
		TaskID:      "t1",
		Action:      "move",
		ActorUserID: "u2",
		BeforeJSON:  string(createdTask),
		AfterJSON:   string(movedTask),
	}, userFn)
	if !ok {
		t.Fatal("expected formatted move message")
	}
	if !strings.Contains(msg, "`К выполнению` → `На проверке`") || !strings.Contains(msg, "Изменил: @forex") {
		t.Fatalf("unexpected move message:\n%s", msg)
	}

	msg, ok = formatKanbanEventMessage(kanbanEvent{
		EventID:     3,
		TaskID:      "t1",
		Action:      "delete",
		ActorUserID: "u1",
		BeforeJSON:  string(movedTask),
	}, userFn)
	if !ok || !strings.Contains(msg, "удалена задача **БАГ с профилем**") || !strings.Contains(msg, "Удалил: @nexxrt") {
		t.Fatalf("unexpected delete message: ok=%v msg=%s", ok, msg)
	}
}

func TestKanbanBotDeterministicMessageID(t *testing.T) {
	a := deterministicEventMessageID(42)
	b := deterministicEventMessageID(42)
	c := deterministicEventMessageID(43)
	if a != b || a == c || a == "" {
		t.Fatalf("unexpected deterministic ids: a=%q b=%q c=%q", a, b, c)
	}
}

func TestKanbanBotE2EPollingAndInitialAntiSpam(t *testing.T) {
	botPriv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	roomKey := make([]byte, e2ee.KeySize)
	for i := range roomKey {
		roomKey[i] = byte(i + 1)
	}
	sealedRK, err := e2ee.SealRoomKey(roomKey, botPriv.PublicKey().Bytes())
	if err != nil {
		t.Fatal(err)
	}

	beforeJSON, _ := json.Marshal(kanbanTask{
		TaskID:     "task-1",
		Title:      "Fix reconnect",
		ColumnID:   "todo",
		Priority:   "medium",
		AssigneeID: "",
		CreatedBy:  "user-1",
	})
	afterJSON, _ := json.Marshal(kanbanTask{
		TaskID:     "task-1",
		Title:      "Fix reconnect",
		ColumnID:   "done",
		Priority:   "high",
		AssigneeID: "user-1",
		CreatedBy:  "user-1",
		UpdatedBy:  "user-1",
	})

	events := []kanbanEvent{
		{
			EventID:     10,
			TaskID:      "task-1",
			Action:      "create",
			ActorUserID: "user-1",
			AfterJSON:   string(beforeJSON),
		},
	}
	var sentMessages []map[string]any
	syntheticAuth := "bot-key-" + strings.Repeat("k", 16)

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/mcp" || r.Header.Get("Authorization") != "Bearer "+syntheticAuth {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var req struct {
			ID     any `json:"id"`
			Params struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			} `json:"params"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var payload any
		switch req.Params.Name {
		case "kanban_list_events":
			afterID := int64(0)
			if v, ok := req.Params.Arguments["after_id"].(float64); ok {
				afterID = int64(v)
			}
			var filtered []kanbanEvent
			var latest int64
			for _, ev := range events {
				if ev.EventID > latest {
					latest = ev.EventID
				}
				if ev.EventID > afterID {
					filtered = append(filtered, ev)
				}
			}
			payload = map[string]any{
				"events":          filtered,
				"next_after_id":   latest,
				"latest_event_id": latest,
			}
		case "users_list":
			payload = map[string]any{
				"users": []userSummary{{UserID: "user-1", Username: "nexxrt", DisplayName: "nexxrt"}},
			}
		case "channels_list":
			payload = map[string]any{
				"channels": []channelSummary{{ChannelID: "ch-log", Name: "kanban-log"}},
			}
		case "room_keys_list":
			payload = map[string]any{
				"device_id": "bot-dev-1",
				"keys":      []roomKeyRecord{{Epoch: 3, EncryptedRoomKey: sealedRK}},
			}
		case "chat_send_message":
			sentMessages = append(sentMessages, req.Params.Arguments)
			payload = map[string]any{"ok": true, "message_id": req.Params.Arguments["message_id"], "seq": 1}
		default:
			t.Fatalf("unexpected tool call: %s", req.Params.Name)
		}
		rawText, _ := json.Marshal(payload)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"jsonrpc": "2.0",
			"id":      req.ID,
			"result": map[string]any{
				"content": []map[string]any{{"type": "text", "text": string(rawText)}},
			},
		})
	}))
	defer ts.Close()

	dataDir := t.TempDir()
	seedB64 := base64.RawURLEncoding.EncodeToString(botPriv.Bytes())
	priv, pubB64, err := loadOrCreateIdentity(seedB64, dataDir)
	if err != nil {
		t.Fatal(err)
	}
	cfg := botConfig{
		BaseURL: ts.URL,
		APIKey:  syntheticAuth,
		Channel: "kanban-log",
		DataDir: dataDir,
		Silent:  true,
	}
	bot, err := newKanbanBot(cfg, priv, pubB64, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}

	// First poll initializes cursor to latest existing event without spamming historical items.
	if err := bot.pollOnce(context.Background()); err != nil {
		t.Fatalf("first pollOnce: %v", err)
	}
	if len(sentMessages) != 0 {
		t.Fatalf("expected 0 messages on initial cursor sync, got %d", len(sentMessages))
	}
	if !bot.state.Initialized || bot.state.LastEventID != 10 {
		t.Fatalf("unexpected initial state: %+v", bot.state)
	}

	// Add a real update event after initialization.
	events = append(events, kanbanEvent{
		EventID:     11,
		TaskID:      "task-1",
		Action:      "update",
		ActorUserID: "user-1",
		BeforeJSON:  string(beforeJSON),
		AfterJSON:   string(afterJSON),
	})

	if err := bot.pollOnce(context.Background()); err != nil {
		t.Fatalf("second pollOnce: %v", err)
	}
	if len(sentMessages) != 1 {
		t.Fatalf("expected 1 sent message, got %d", len(sentMessages))
	}

	sent := sentMessages[0]
	if sent["channel_id"] != "ch-log" || sent["silent"] != true {
		t.Fatalf("unexpected send envelope metadata: %+v", sent)
	}
	msgID, _ := sent["message_id"].(string)
	if msgID != deterministicEventMessageID(11) {
		t.Fatalf("expected deterministic message id, got %q", msgID)
	}
	dec, err := e2ee.DecryptMessage(
		roomKey,
		msgID,
		sent["sender_device_id"].(string),
		int(sent["key_epoch"].(float64)),
		sent["ciphertext"].(string),
		sent["nonce"].(string),
	)
	if err != nil {
		t.Fatalf("failed to decrypt bot message: %v", err)
	}
	text, _ := dec["text"].(string)
	if !strings.Contains(text, "Fix reconnect") || !strings.Contains(text, "@nexxrt") || !strings.Contains(text, "Готово") {
		t.Fatalf("unexpected decrypted message text: %q", text)
	}
}

func TestParseCLIArgs(t *testing.T) {
	def, err := parseCLIArgs(nil)
	if err != nil || def.Once {
		t.Fatalf("expected Once=false by default, got %+v err=%v", def, err)
	}
	onceCfg, err := parseCLIArgs([]string{"-once"})
	if err != nil || !onceCfg.Once {
		t.Fatalf("expected Once=true with -once flag, got %+v err=%v", onceCfg, err)
	}
	if _, err := parseCLIArgs([]string{"--unknown-flag"}); err == nil {
		t.Fatal("expected parse error for unknown flag")
	}
}

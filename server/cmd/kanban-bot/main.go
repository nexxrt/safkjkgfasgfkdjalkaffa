package main

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"

	"hypercord/server/internal/e2ee"
)

const (
	maxRPCResponseBytes = 4 << 20
)

type botConfig struct {
	BaseURL         string
	APIKey          string
	Channel         string
	DataDir         string
	IdentitySeedB64 string
	ManualRoomKey   []byte
	ManualRoomEpoch int
	PollInterval    time.Duration
	Silent          bool
	BackfillOnStart bool
}

type kanbanTask struct {
	TaskID      string `json:"task_id"`
	Title       string `json:"title"`
	Description string `json:"description"`
	ColumnID    string `json:"column_id"`
	Priority    string `json:"priority"`
	AssigneeID  string `json:"assignee_id"`
	CreatedBy   string `json:"created_by"`
	UpdatedBy   string `json:"updated_by,omitempty"`
	CreatedAt   int64  `json:"created_at"`
	UpdatedAt   int64  `json:"updated_at"`
}

type kanbanEvent struct {
	EventID     int64  `json:"event_id"`
	TaskID      string `json:"task_id"`
	Action      string `json:"action"`
	ActorUserID string `json:"actor_user_id"`
	BeforeJSON  string `json:"before_json,omitempty"`
	AfterJSON   string `json:"after_json,omitempty"`
	CreatedAt   int64  `json:"created_at"`
}

type botIdentityFile struct {
	SeedB64 string `json:"seed_b64"`
	PubB64  string `json:"pub_b64"`
}

type botState struct {
	Initialized bool                  `json:"initialized"`
	LastEventID int64                 `json:"last_event_id"`
	Snapshot    map[string]kanbanTask `json:"snapshot,omitempty"`
}

type userSummary struct {
	UserID      string `json:"user_id"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
}

type channelSummary struct {
	ChannelID string `json:"channel_id"`
	Name      string `json:"name"`
}

type roomKeyRecord struct {
	Epoch            int    `json:"epoch"`
	EncryptedRoomKey string `json:"encrypted_room_key"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *rpcError) Error() string {
	return fmt.Sprintf("mcp rpc error %d: %s", e.Code, e.Message)
}

func loadConfigFromEnv() (botConfig, error) {
	base := strings.TrimRight(strings.TrimSpace(os.Getenv("HYPERCORD_URL")), "/")
	if base == "" {
		base = "http://server:8080"
	}
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return botConfig{}, fmt.Errorf("invalid HYPERCORD_URL %q", base)
	}

	apiKey := strings.TrimSpace(os.Getenv("HYPERCORD_MCP_API_KEY"))
	if apiKey == "" {
		apiKey = strings.TrimSpace(os.Getenv("HYPERCORD_MCP_KEY"))
	}
	if apiKey == "" {
		return botConfig{}, errors.New("HYPERCORD_MCP_API_KEY is required")
	}

	identitySeedB64 := strings.TrimSpace(os.Getenv("BOT_IDENTITY_SEED"))
	if strings.HasPrefix(apiKey, "hcmcp2_") {
		dot := strings.IndexByte(apiKey, '.')
		if dot <= len("hcmcp2_") || dot == len(apiKey)-1 {
			return botConfig{}, errors.New("invalid hcmcp2 composite key format")
		}
		if identitySeedB64 == "" {
			identitySeedB64 = apiKey[dot+1:]
		}
		apiKey = "hcmcp_" + apiKey[len("hcmcp2_"):dot]
	} else if strings.HasPrefix(apiKey, "hcmcp_") && strings.Contains(apiKey, ".") {
		dot := strings.IndexByte(apiKey, '.')
		if identitySeedB64 == "" {
			identitySeedB64 = apiKey[dot+1:]
		}
		apiKey = apiKey[:dot]
	}

	ch := strings.TrimPrefix(strings.TrimSpace(os.Getenv("KANBAN_LOG_CHANNEL")), "#")
	if ch == "" {
		ch = "kanban-log"
	}

	dataDir := strings.TrimSpace(os.Getenv("BOT_DATA_DIR"))
	if dataDir == "" {
		dataDir = "/bot-data"
	}

	pollSec := 5
	if raw := strings.TrimSpace(os.Getenv("POLL_INTERVAL_SECONDS")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 2 || n > 300 {
			return botConfig{}, errors.New("POLL_INTERVAL_SECONDS must be between 2 and 300")
		}
		pollSec = n
	}

	silent := true
	if raw := strings.TrimSpace(strings.ToLower(os.Getenv("KANBAN_LOG_SILENT"))); raw != "" {
		silent = raw == "1" || raw == "true" || raw == "yes" || raw == "on"
	}

	backfill := false
	if raw := strings.TrimSpace(strings.ToLower(os.Getenv("KANBAN_BACKFILL_ON_START"))); raw != "" {
		backfill = raw == "1" || raw == "true" || raw == "yes" || raw == "on"
	}

	var manualRK []byte
	if rawRK := strings.TrimSpace(os.Getenv("HYPERCORD_ROOM_KEY")); rawRK != "" {
		rk, err := decodeB64(rawRK)
		if err != nil || len(rk) != e2ee.KeySize {
			return botConfig{}, errors.New("HYPERCORD_ROOM_KEY must decode to 32 bytes")
		}
		manualRK = rk
	}

	epoch := 1
	if rawEp := strings.TrimSpace(os.Getenv("HYPERCORD_ROOM_EPOCH")); rawEp != "" {
		n, err := strconv.Atoi(rawEp)
		if err != nil || n < 1 {
			return botConfig{}, errors.New("HYPERCORD_ROOM_EPOCH must be >= 1")
		}
		epoch = n
	}

	return botConfig{
		BaseURL:         base,
		APIKey:          apiKey,
		Channel:         ch,
		DataDir:         dataDir,
		IdentitySeedB64: identitySeedB64,
		ManualRoomKey:   manualRK,
		ManualRoomEpoch: epoch,
		PollInterval:    time.Duration(pollSec) * time.Second,
		Silent:          silent,
		BackfillOnStart: backfill,
	}, nil
}

func decodeB64(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	if b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "=")); err == nil {
		return b, nil
	}
	return base64.StdEncoding.DecodeString(s)
}

func loadOrCreateIdentity(seedOverrideB64, dataDir string) (privSeed32 []byte, pubB64 string, err error) {
	if seedOverrideB64 != "" {
		seed, err := decodeB64(seedOverrideB64)
		if err != nil || len(seed) != 32 {
			return nil, "", errors.New("BOT_IDENTITY_SEED must decode to 32 bytes")
		}
		key, err := ecdh.X25519().NewPrivateKey(seed)
		if err != nil {
			return nil, "", err
		}
		return key.Bytes(), base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes()), nil
	}

	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, "", err
	}
	idPath := filepath.Join(dataDir, "identity.json")
	if raw, err := os.ReadFile(idPath); err == nil {
		var saved botIdentityFile
		if err := json.Unmarshal(raw, &saved); err == nil {
			if seed, err := decodeB64(saved.SeedB64); err == nil && len(seed) == 32 {
				key, err := ecdh.X25519().NewPrivateKey(seed)
				if err == nil {
					pub := base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes())
					return key.Bytes(), pub, nil
				}
			}
		}
	}

	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, "", err
	}
	pub := base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes())
	fileObj := botIdentityFile{
		SeedB64: base64.RawURLEncoding.EncodeToString(key.Bytes()),
		PubB64:  pub,
	}
	encoded, err := json.MarshalIndent(fileObj, "", "  ")
	if err != nil {
		return nil, "", err
	}
	if err := writeFileAtomic(idPath, encoded, 0o600); err != nil {
		return nil, "", err
	}
	return key.Bytes(), pub, nil
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	cleanup = false
	return os.Rename(tmpName, path)
}

type kanbanBot struct {
	cfg        botConfig
	log        *slog.Logger
	client     *http.Client
	privSeed   []byte
	pubB64     string
	statePath  string
	state      botState
	pollMu     sync.Mutex
	mu         sync.Mutex
	users      map[string]userSummary
	deviceID   string
	roomEpoch  int
	roomKey    []byte
	roomKeys   map[int][]byte
	lastKeyReq time.Time
	seqID      atomic.Int64
}

var taskPrioTagRe = regexp.MustCompile(`(?i)\[(high|medium|low)\]`)

func newKanbanBot(cfg botConfig, privSeed []byte, pubB64 string, log *slog.Logger) (*kanbanBot, error) {
	if log == nil {
		log = slog.New(slog.NewJSONHandler(os.Stderr, nil))
	}
	statePath := filepath.Join(cfg.DataDir, "state.json")
	st := botState{Snapshot: map[string]kanbanTask{}}
	if raw, err := os.ReadFile(statePath); err == nil {
		var loaded botState
		if json.Unmarshal(raw, &loaded) == nil {
			if loaded.Snapshot == nil {
				loaded.Snapshot = map[string]kanbanTask{}
			}
			st = loaded
		}
	}
	bot := &kanbanBot{
		cfg:       cfg,
		log:       log,
		client:    &http.Client{Timeout: 15 * time.Second},
		privSeed:  privSeed,
		pubB64:    pubB64,
		statePath: statePath,
		state:     st,
		users:     map[string]userSummary{},
		roomKeys:  map[int][]byte{},
		deviceID:  "kanban-history-bot",
	}
	if len(cfg.ManualRoomKey) == e2ee.KeySize {
		bot.roomEpoch = cfg.ManualRoomEpoch
		bot.roomKey = append([]byte(nil), cfg.ManualRoomKey...)
		bot.roomKeys[cfg.ManualRoomEpoch] = append([]byte(nil), cfg.ManualRoomKey...)
	}
	return bot, nil
}

func (b *kanbanBot) saveState() error {
	raw, err := json.MarshalIndent(b.state, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(b.statePath, raw, 0o600)
}

func (b *kanbanBot) callTool(ctx context.Context, toolName string, args map[string]any, out any) error {
	reqID := b.seqID.Add(1)
	if args == nil {
		args = map[string]any{}
	}
	reqObj := map[string]any{
		"jsonrpc": "2.0",
		"id":      reqID,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      toolName,
			"arguments": args,
		},
	}
	reqBytes, err := json.Marshal(reqObj)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.cfg.BaseURL+"/mcp", bytes.NewReader(reqBytes))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+b.cfg.APIKey)

	resp, err := b.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxRPCResponseBytes+1))
	if err != nil {
		return err
	}
	if len(body) > maxRPCResponseBytes {
		return errors.New("mcp response exceeds safety limit")
	}
	if resp.StatusCode >= 400 {
		return fmt.Errorf("mcp http %d", resp.StatusCode)
	}

	var rpcResp struct {
		Error  *rpcError `json:"error"`
		Result struct {
			IsError bool `json:"isError"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &rpcResp); err != nil {
		return fmt.Errorf("invalid rpc response: %w", err)
	}
	if rpcResp.Error != nil {
		return rpcResp.Error
	}
	if len(rpcResp.Result.Content) == 0 {
		return errors.New("empty mcp tool result")
	}
	text := rpcResp.Result.Content[0].Text
	if rpcResp.Result.IsError {
		return fmt.Errorf("tool %s error: %s", toolName, text)
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal([]byte(text), out)
}

func (b *kanbanBot) refreshUsers(ctx context.Context) error {
	var res struct {
		Users []userSummary `json:"users"`
	}
	if err := b.callTool(ctx, "users_list", nil, &res); err != nil {
		return err
	}
	next := make(map[string]userSummary, len(res.Users))
	for _, u := range res.Users {
		next[u.UserID] = u
	}
	b.mu.Lock()
	b.users = next
	b.mu.Unlock()
	return nil
}

func (b *kanbanBot) resolveChannelID(ctx context.Context) (string, error) {
	var res struct {
		Channels []channelSummary `json:"channels"`
	}
	if err := b.callTool(ctx, "channels_list", nil, &res); err != nil {
		return "", err
	}
	target := strings.TrimPrefix(strings.TrimSpace(b.cfg.Channel), "#")
	for _, ch := range res.Channels {
		if strings.EqualFold(ch.ChannelID, target) || strings.EqualFold(ch.Name, target) {
			return ch.ChannelID, nil
		}
	}
	return "", fmt.Errorf("channel %q not found or not accessible to bot", b.cfg.Channel)
}

func (b *kanbanBot) ensureRoomKey(ctx context.Context, force bool) error {
	b.mu.Lock()
	hasManual := len(b.cfg.ManualRoomKey) == e2ee.KeySize
	fresh := !force && len(b.roomKey) == e2ee.KeySize && time.Since(b.lastKeyReq) < 60*time.Second
	b.mu.Unlock()

	if hasManual {
		if !force {
			b.mu.Lock()
			gotDev := b.deviceID != "kanban-history-bot"
			b.mu.Unlock()
			if gotDev {
				return nil
			}
		}
		var who struct {
			DeviceID string `json:"device_id"`
		}
		if err := b.callTool(ctx, "room_keys_list", nil, &who); err == nil && strings.TrimSpace(who.DeviceID) != "" {
			b.mu.Lock()
			b.deviceID = strings.TrimSpace(who.DeviceID)
			b.mu.Unlock()
		}
		return nil
	}
	if fresh {
		return nil
	}
	var res struct {
		DeviceID string          `json:"device_id"`
		Keys     []roomKeyRecord `json:"keys"`
	}
	if err := b.callTool(ctx, "room_keys_list", nil, &res); err != nil {
		return err
	}
	var bestEpoch int
	var bestKey []byte
	unsealedMap := make(map[int][]byte, len(res.Keys))
	for _, rk := range res.Keys {
		plain, err := e2ee.UnsealRoomKeyAny(rk.EncryptedRoomKey, b.privSeed, nil)
		if err != nil || len(plain) != e2ee.KeySize {
			continue
		}
		unsealedMap[rk.Epoch] = plain
		if rk.Epoch >= bestEpoch {
			bestEpoch = rk.Epoch
			bestKey = plain
		}
	}
	b.mu.Lock()
	b.lastKeyReq = time.Now()
	if strings.TrimSpace(res.DeviceID) != "" {
		b.deviceID = strings.TrimSpace(res.DeviceID)
	}
	for ep, k := range unsealedMap {
		if _, exists := b.roomKeys[ep]; !exists {
			b.roomKeys[ep] = k
		}
	}
	if len(bestKey) == e2ee.KeySize {
		if existing, exists := b.roomKeys[bestEpoch]; exists {
			b.roomEpoch = bestEpoch
			b.roomKey = existing
		} else {
			b.roomEpoch = bestEpoch
			b.roomKey = bestKey
		}
	}
	b.mu.Unlock()
	if len(bestKey) != e2ee.KeySize {
		return fmt.Errorf("no unsealable E2EE room key granted yet; grant room key to bot identity_pubkey=%s", b.pubB64)
	}
	return nil
}

func (b *kanbanBot) snapshotRoomKeyForEpoch(epoch int) ([]byte, string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if rk, ok := b.roomKeys[epoch]; ok && len(rk) == e2ee.KeySize {
		return append([]byte(nil), rk...), b.deviceID
	}
	if epoch == b.roomEpoch && len(b.roomKey) == e2ee.KeySize {
		return append([]byte(nil), b.roomKey...), b.deviceID
	}
	return nil, b.deviceID
}

func (b *kanbanBot) userLabel(ctx context.Context, userID string) string {
	id := strings.TrimSpace(userID)
	if id == "" {
		return "—"
	}
	b.mu.Lock()
	u, ok := b.users[id]
	b.mu.Unlock()
	if ok {
		return "@" + u.Username
	}
	_ = b.refreshUsers(ctx)
	b.mu.Lock()
	u, ok = b.users[id]
	b.mu.Unlock()
	if ok {
		return "@" + u.Username
	}
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

func columnLabel(col string) string {
	switch col {
	case "todo":
		return "К выполнению"
	case "in_progress":
		return "В работе"
	case "review":
		return "На проверке"
	case "done":
		return "Готово"
	default:
		return col
	}
}

func priorityLabel(prio string) string {
	switch prio {
	case "low":
		return "Низкий"
	case "medium":
		return "Средний"
	case "high":
		return "Высокий"
	default:
		return prio
	}
}

func formatKanbanEventMessage(ev kanbanEvent, userFn func(string) string) (string, bool) {
	var before, after kanbanTask
	hasBefore := ev.BeforeJSON != "" && json.Unmarshal([]byte(ev.BeforeJSON), &before) == nil
	hasAfter := ev.AfterJSON != "" && json.Unmarshal([]byte(ev.AfterJSON), &after) == nil
	actor := userFn(ev.ActorUserID)

	switch ev.Action {
	case "create":
		if !hasAfter {
			return "", false
		}
		assignee := "—"
		if after.AssigneeID != "" {
			assignee = userFn(after.AssigneeID)
		}
		return fmt.Sprintf(
			"🆕 **Kanban:** создана задача **%s** (`#kanban:%s`)\n• Колонка: `%s` · Приоритет: `%s` · Исполнитель: %s\n• Автор: %s",
			after.Title,
			ev.TaskID,
			columnLabel(after.ColumnID),
			priorityLabel(after.Priority),
			assignee,
			actor,
		), true

	case "delete":
		title := ev.TaskID
		colPart := ""
		if hasBefore {
			title = before.Title
			colPart = fmt.Sprintf(" (была в `%s`)", columnLabel(before.ColumnID))
		}
		return fmt.Sprintf("🗑 **Kanban:** удалена задача **%s**%s\n• Удалил: %s", title, colPart, actor), true

	case "update", "move", "assign":
		if !hasBefore || !hasAfter {
			return "", false
		}
		var changes []string
		if before.ColumnID != after.ColumnID {
			changes = append(changes, fmt.Sprintf("• Колонка: `%s` → `%s`", columnLabel(before.ColumnID), columnLabel(after.ColumnID)))
		}
		if before.Priority != after.Priority {
			changes = append(changes, fmt.Sprintf("• Приоритет: `%s` → `%s`", priorityLabel(before.Priority), priorityLabel(after.Priority)))
		}
		if before.AssigneeID != after.AssigneeID {
			fromUser := "—"
			if before.AssigneeID != "" {
				fromUser = userFn(before.AssigneeID)
			}
			toUser := "—"
			if after.AssigneeID != "" {
				toUser = userFn(after.AssigneeID)
			}
			changes = append(changes, fmt.Sprintf("• Исполнитель: %s → %s", fromUser, toUser))
		}
		if before.Title != after.Title {
			changes = append(changes, fmt.Sprintf("• Название: **%s** → **%s**", before.Title, after.Title))
		}
		if before.Description != after.Description {
			changes = append(changes, "• Описание обновлено")
		}
		if len(changes) == 0 {
			return "", false
		}
		return fmt.Sprintf(
			"✏️ **Kanban:** изменена задача **%s** (`#kanban:%s`)\n%s\n• Изменил: %s",
			after.Title,
			ev.TaskID,
			strings.Join(changes, "\n"),
			actor,
		), true

	default:
		return "", false
	}
}

func deterministicEventMessageID(eventID int64) string {
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte(fmt.Sprintf("hypercord-kanban-event-%d", eventID))).String()
}

func (b *kanbanBot) postEncryptedLog(ctx context.Context, channelID, msgID, markdownText string) error {
	if err := b.ensureRoomKey(ctx, false); err != nil {
		return err
	}
	b.mu.Lock()
	rk := append([]byte(nil), b.roomKey...)
	devID := b.deviceID
	epoch := b.roomEpoch
	b.mu.Unlock()
	ct, nonce, err := e2ee.EncryptMessage(rk, msgID, devID, epoch, map[string]any{
		"text": markdownText,
	})
	if err != nil {
		return err
	}
	var res map[string]any
	return b.callTool(ctx, "chat_send_message", map[string]any{
		"message_id":       msgID,
		"channel_id":       channelID,
		"sender_device_id": devID,
		"key_epoch":        epoch,
		"ciphertext":       ct,
		"nonce":            nonce,
		"silent":           b.cfg.Silent,
	}, &res)
}

func (b *kanbanBot) pollOnce(ctx context.Context) error {
	b.pollMu.Lock()
	defer b.pollMu.Unlock()
	var evResp struct {
		Events        []kanbanEvent `json:"events"`
		NextAfterID   int64         `json:"next_after_id"`
		LatestEventID int64         `json:"latest_event_id"`
	}
	err := b.callTool(ctx, "kanban_list_events", map[string]any{
		"after_id": b.state.LastEventID,
		"limit":    100,
	}, &evResp)
	if err != nil {
		var rErr *rpcError
		if errors.As(err, &rErr) && rErr.Code == -32601 {
			return b.pollSnapshotFallback(ctx)
		}
		return err
	}

	if !b.state.Initialized && !b.cfg.BackfillOnStart {
		b.state.Initialized = true
		b.state.LastEventID = evResp.LatestEventID
		return b.saveState()
	}

	if len(evResp.Events) == 0 {
		if !b.state.Initialized {
			b.state.Initialized = true
			return b.saveState()
		}
		return nil
	}

	channelID, err := b.resolveChannelID(ctx)
	if err != nil {
		return err
	}

	userFn := func(id string) string { return b.userLabel(ctx, id) }
	for _, ev := range evResp.Events {
		text, ok := formatKanbanEventMessage(ev, userFn)
		if ok {
			if err := b.postEncryptedLog(ctx, channelID, deterministicEventMessageID(ev.EventID), text); err != nil {
				return err
			}
		}
		b.state.LastEventID = ev.EventID
		b.state.Initialized = true
		if err := b.saveState(); err != nil {
			return err
		}
	}
	return nil
}

func (b *kanbanBot) pollSnapshotFallback(ctx context.Context) error {
	var listResp struct {
		Tasks []kanbanTask `json:"tasks"`
	}
	if err := b.callTool(ctx, "kanban_list_tasks", map[string]any{"limit": 500}, &listResp); err != nil {
		return err
	}
	curMap := make(map[string]kanbanTask, len(listResp.Tasks))
	for _, t := range listResp.Tasks {
		curMap[t.TaskID] = t
	}
	if !b.state.Initialized {
		b.state.Initialized = true
		b.state.Snapshot = curMap
		return b.saveState()
	}

	var synthetic []kanbanEvent
	ts := time.Now().Unix()
	for id, cur := range curMap {
		prev, existed := b.state.Snapshot[id]
		if !existed {
			afterB, _ := json.Marshal(cur)
			synthetic = append(synthetic, kanbanEvent{
				TaskID:      id,
				Action:      "create",
				ActorUserID: cur.CreatedBy,
				AfterJSON:   string(afterB),
				CreatedAt:   cur.CreatedAt,
			})
			continue
		}
		if prev != cur {
			beforeB, _ := json.Marshal(prev)
			afterB, _ := json.Marshal(cur)
			actorID := cur.UpdatedBy
			if actorID == "" {
				actorID = cur.CreatedBy
			}
			synthetic = append(synthetic, kanbanEvent{
				TaskID:      id,
				Action:      "update",
				ActorUserID: actorID,
				BeforeJSON:  string(beforeB),
				AfterJSON:   string(afterB),
				CreatedAt:   ts,
			})
		}
	}
	for id, prev := range b.state.Snapshot {
		if _, exists := curMap[id]; !exists {
			beforeB, _ := json.Marshal(prev)
			synthetic = append(synthetic, kanbanEvent{
				TaskID:     id,
				Action:     "delete",
				BeforeJSON: string(beforeB),
				CreatedAt:  ts,
			})
		}
	}

	if len(synthetic) > 0 {
		channelID, err := b.resolveChannelID(ctx)
		if err != nil {
			return err
		}
		userFn := func(id string) string { return b.userLabel(ctx, id) }
		for _, ev := range synthetic {
			text, ok := formatKanbanEventMessage(ev, userFn)
			if !ok {
				continue
			}
			msgID := uuid.NewString()
			if err := b.postEncryptedLog(ctx, channelID, msgID, text); err != nil {
				return err
			}
		}
	}

	b.state.Snapshot = curMap
	return b.saveState()
}

type cliFlags struct {
	Once bool
}

func parseCLIArgs(args []string) (cliFlags, error) {
	var parsed cliFlags
	fs := flag.NewFlagSet("kanban-bot", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.BoolVar(&parsed.Once, "once", false, "run a single poll iteration and exit")
	if err := fs.Parse(args); err != nil {
		return cliFlags{}, err
	}
	return parsed, nil
}

func (b *kanbanBot) fetchWSTicket(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.cfg.BaseURL+"/api/mcp/ws-ticket", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+b.cfg.APIKey)
	resp, err := b.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if err != nil {
		return "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("ws-ticket HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out struct {
		Ticket string `json:"ticket"`
	}
	if err := json.Unmarshal(body, &out); err != nil || strings.TrimSpace(out.Ticket) == "" {
		return "", errors.New("empty ws ticket in server response")
	}
	return strings.TrimSpace(out.Ticket), nil
}

func (b *kanbanBot) buildWSURL(ticket string) (string, error) {
	u, err := url.Parse(b.cfg.BaseURL)
	if err != nil {
		return "", err
	}
	if u.Scheme == "https" {
		u.Scheme = "wss"
	} else {
		u.Scheme = "ws"
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/ws"
	q := u.Query()
	q.Set("ticket", ticket)
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// handleIncomingSlashCommand decrypts a real-time WS msg.new event locally and processes
// supported bot slash commands (/task <title>, /kanban, /remind <text>, /help) Zero-Knowledge.
func (b *kanbanBot) handleIncomingSlashCommand(ctx context.Context, payload json.RawMessage) {
	var msg struct {
		MessageID      string `json:"message_id"`
		ChannelID      string `json:"channel_id"`
		SenderUserID   string `json:"sender_user_id"`
		SenderDeviceID string `json:"sender_device_id"`
		KeyEpoch       int    `json:"key_epoch"`
		Ciphertext     string `json:"ciphertext"`
		Nonce          string `json:"nonce"`
	}
	if err := json.Unmarshal(payload, &msg); err != nil {
		return
	}
	rk, myDevID := b.snapshotRoomKeyForEpoch(msg.KeyEpoch)
	if msg.SenderDeviceID == myDevID || msg.Ciphertext == "" || msg.Nonce == "" {
		return
	}
	if len(rk) != e2ee.KeySize {
		if err := b.ensureRoomKey(ctx, true); err != nil {
			return
		}
		rk, myDevID = b.snapshotRoomKeyForEpoch(msg.KeyEpoch)
		if msg.SenderDeviceID == myDevID || len(rk) != e2ee.KeySize {
			return
		}
	}
	body, err := e2ee.DecryptMessageAny(rk, msg.MessageID, msg.SenderDeviceID, msg.KeyEpoch, msg.Ciphertext, msg.Nonce)
	if err != nil {
		return
	}
	text, _ := body["text"].(string)
	text = strings.TrimSpace(text)
	if !strings.HasPrefix(text, "/") {
		return
	}
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return
	}
	cmd := strings.ToLower(fields[0])
	argText := strings.TrimSpace(strings.TrimPrefix(text, fields[0]))

	switch cmd {
	case "/task":
		if argText == "" {
			_ = b.postEncryptedLog(ctx, msg.ChannelID, uuid.NewString(), "Использование: `/task <название задачи>` (опционально `[high|medium|low]`)")
			return
		}
		prio := "medium"
		if loc := taskPrioTagRe.FindStringSubmatchIndex(argText); len(loc) >= 4 {
			prio = strings.ToLower(argText[loc[2]:loc[3]])
			argText = strings.TrimSpace(argText[:loc[0]] + " " + argText[loc[1]:])
			argText = strings.Join(strings.Fields(argText), " ")
		}
		if argText == "" {
			return
		}
		var created struct {
			Task kanbanTask `json:"task"`
		}
		if err := b.callTool(ctx, "kanban_create_task", map[string]any{
			"title":    argText,
			"priority": prio,
		}, &created); err != nil {
			b.log.Warn("slash /task failed", "err", err)
			return
		}
		reply := fmt.Sprintf("✅ Задача создана: **%s** (приоритет: `%s`) • `#kanban:%s`", created.Task.Title, created.Task.Priority, created.Task.TaskID)
		_ = b.postEncryptedLog(ctx, msg.ChannelID, uuid.NewString(), reply)

	case "/kanban":
		var list struct {
			Columns map[string]int `json:"columns"`
			Total   int            `json:"total"`
		}
		if err := b.callTool(ctx, "kanban_list_tasks", map[string]any{}, &list); err != nil {
			return
		}
		reply := fmt.Sprintf("📋 **Kanban** (всего: %d) — К выполнению: %d | В работе: %d | На проверке: %d | Готово: %d",
			list.Total, list.Columns["todo"], list.Columns["in_progress"], list.Columns["review"], list.Columns["done"])
		_ = b.postEncryptedLog(ctx, msg.ChannelID, uuid.NewString(), reply)

	case "/help":
		reply := "🤖 **Команды бота:**\n• `/task <название> [high|medium|low]` — создать задачу в Kanban\n• `/kanban` — сводка по доске\n• `/remind <текст>` — быстрая заметка-напоминание"
		_ = b.postEncryptedLog(ctx, msg.ChannelID, uuid.NewString(), reply)

	case "/remind":
		if argText == "" {
			return
		}
		reply := fmt.Sprintf("⏰ Напоминание зафиксировано: **%s**", argText)
		_ = b.postEncryptedLog(ctx, msg.ChannelID, uuid.NewString(), reply)
	}
}

func (b *kanbanBot) subscribeWSOnce(ctx context.Context, trigger chan<- struct{}, onConnected func()) error {
	ticket, err := b.fetchWSTicket(ctx)
	if err != nil {
		return err
	}
	wsURL, err := b.buildWSURL(ticket)
	if err != nil {
		return err
	}
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		return err
	}
	defer conn.Close(websocket.StatusNormalClosure, "shutdown")
	if onConnected != nil {
		onConnected()
	}
	b.log.Info("connected to HyperCord event-driven WebSocket")

	for {
		readCtx, cancelRead := context.WithTimeout(ctx, 90*time.Second)
		_, data, err := conn.Read(readCtx)
		cancelRead()
		if err != nil {
			return err
		}
		var env struct {
			Type    string          `json:"t"`
			Payload json.RawMessage `json:"payload"`
		}
		if json.Unmarshal(data, &env) != nil {
			continue
		}
		switch env.Type {
		case "ping":
			_ = conn.Write(ctx, websocket.MessageText, []byte(`{"t":"pong"}`))
		case "kanban.updated":
			select {
			case trigger <- struct{}{}:
			default:
			}
		case "room.key_updated":
			_ = b.ensureRoomKey(ctx, true)
		case "msg.new":
			b.handleIncomingSlashCommand(ctx, env.Payload)
		}
	}
}

func (b *kanbanBot) runWSLoop(ctx context.Context, trigger chan<- struct{}) {
	backoff := 2 * time.Second
	for {
		if ctx.Err() != nil {
			return
		}
		err := b.subscribeWSOnce(ctx, trigger, func() {
			backoff = 2 * time.Second
		})
		if ctx.Err() != nil {
			return
		}
		b.log.Warn("ws event stream disconnected; falling back to polling until reconnect", "err", err, "retry_in", backoff.String())
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if backoff < 30*time.Second {
			backoff *= 2
		}
	}
}

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	cli, err := parseCLIArgs(os.Args[1:])
	if err != nil {
		log.Error("invalid CLI flags", "err", err)
		os.Exit(2)
	}
	cfg, err := loadConfigFromEnv()
	if err != nil {
		log.Error("configuration error", "err", err)
		os.Exit(1)
	}
	privSeed, pubB64, err := loadOrCreateIdentity(cfg.IdentitySeedB64, cfg.DataDir)
	if err != nil {
		log.Error("identity setup failed", "err", err)
		os.Exit(1)
	}
	bot, err := newKanbanBot(cfg, privSeed, pubB64, log)
	if err != nil {
		log.Error("bot init failed", "err", err)
		os.Exit(1)
	}
	log.Info("hypercord-kanban-bot started", "url", cfg.BaseURL, "channel", cfg.Channel, "identity_pubkey", pubB64, "poll_interval", cfg.PollInterval.String(), "once", cli.Once)

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	if err := bot.pollOnce(ctx); err != nil {
		if cli.Once {
			log.Error("poll failed", "err", err)
			os.Exit(1)
		}
		log.Warn("initial poll failed", "err", err)
	}
	if cli.Once {
		return
	}

	wsTrigger := make(chan struct{}, 1)
	go bot.runWSLoop(ctx, wsTrigger)

	reconcileInterval := cfg.PollInterval
	if reconcileInterval < 30*time.Second {
		reconcileInterval = 30 * time.Second
	}
	ticker := time.NewTicker(reconcileInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			log.Info("shutting down hypercord-kanban-bot")
			return
		case <-wsTrigger:
			if err := bot.pollOnce(ctx); err != nil {
				log.Warn("ws-triggered sync failed", "err", err)
			}
		case <-ticker.C:
			if err := bot.pollOnce(ctx); err != nil {
				log.Warn("reconcile poll failed", "err", err)
			}
		}
	}
}

package ws

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"hypercord/server/internal/store"
)

func TestClientInboundRateLimitUsesBurstAndRefill(t *testing.T) {
	client := &Client{}
	now := time.Now()
	for i := 0; i < wsRateBurst; i++ {
		if !client.allowInbound(now) {
			t.Fatalf("message %d in initial burst was rejected", i+1)
		}
	}
	if client.allowInbound(now) {
		t.Fatal("message beyond initial burst was accepted")
	}
	refilled := now.Add(time.Second)
	for i := 0; i < int(wsRatePerSecond); i++ {
		if !client.allowInbound(refilled) {
			t.Fatalf("refilled message %d was rejected", i+1)
		}
	}
	if client.allowInbound(refilled) {
		t.Fatal("message beyond refill rate was accepted")
	}
}

func TestHubSendPathsDoNotRaceWithChannelClose(t *testing.T) {
	hub := NewHub(nil, slog.Default())
	for i := 0; i < 500; i++ {
		client := &Client{UserID: "user", DeviceID: "device", Send: make(chan outboundFrame, 1)}
		hub.mu.Lock()
		hub.clients[client.DeviceID] = client
		hub.mu.Unlock()

		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(4)
		go func() {
			defer wg.Done()
			<-start
			hub.SendToDevice(client.DeviceID, "test", map[string]any{"ok": true})
		}()
		go func() {
			defer wg.Done()
			<-start
			hub.sendRaw(client, Envelope{Type: "test"})
		}()
		go func() {
			defer wg.Done()
			<-start
			hub.BroadcastEvent("test", map[string]any{"ok": true}, "")
		}()
		go func() {
			defer wg.Done()
			<-start
			hub.mu.Lock()
			if current, ok := hub.clients[client.DeviceID]; ok && current == client {
				delete(hub.clients, client.DeviceID)
				client.closeSend()
			}
			hub.mu.Unlock()
		}()
		close(start)
		wg.Wait()
	}
}

func TestPushQueueBoundsConcurrencyAndDropsOverflow(t *testing.T) {
	hub := NewHub(nil, slog.Default())
	ctx, cancel := context.WithCancel(context.Background())
	hub.StartPushWorkers(ctx)
	defer func() {
		cancel()
		hub.StopPushWorkers()
	}()

	started := make(chan struct{}, pushWorkerCount+pushQueueSize)
	completed := make(chan struct{}, pushWorkerCount+pushQueueSize)
	release := make(chan struct{})
	var active atomic.Int32
	var maxActive atomic.Int32
	job := func(ctx context.Context) {
		current := active.Add(1)
		for previous := maxActive.Load(); current > previous; previous = maxActive.Load() {
			if maxActive.CompareAndSwap(previous, current) {
				break
			}
		}
		started <- struct{}{}
		select {
		case <-release:
		case <-ctx.Done():
		}
		active.Add(-1)
		completed <- struct{}{}
	}

	for i := 0; i < pushWorkerCount; i++ {
		if !hub.enqueuePushJob(job) {
			t.Fatalf("failed to enqueue initial job %d", i)
		}
	}
	for i := 0; i < pushWorkerCount; i++ {
		select {
		case <-started:
		case <-time.After(time.Second):
			t.Fatal("push worker did not start")
		}
	}
	for i := 0; i < pushQueueSize; i++ {
		if !hub.enqueuePushJob(job) {
			t.Fatalf("queue rejected job %d before reaching capacity", i)
		}
	}
	if hub.enqueuePushJob(job) {
		t.Fatal("push queue accepted work beyond its configured capacity")
	}

	close(release)
	for i := 0; i < pushWorkerCount+pushQueueSize; i++ {
		select {
		case <-completed:
		case <-time.After(2 * time.Second):
			t.Fatal("queued push work did not drain")
		}
	}
	if got := maxActive.Load(); got > pushWorkerCount {
		t.Fatalf("concurrent push jobs = %d, want at most %d", got, pushWorkerCount)
	}
}

func TestStopPushWorkersCancelsInFlightWork(t *testing.T) {
	hub := NewHub(nil, slog.Default())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	hub.StartPushWorkers(ctx)

	started := make(chan struct{})
	canceled := make(chan struct{})
	if !hub.enqueuePushJob(func(ctx context.Context) {
		close(started)
		<-ctx.Done()
		close(canceled)
	}) {
		t.Fatal("failed to enqueue cancellation test job")
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("push worker did not start cancellation test job")
	}

	hub.StopPushWorkers()
	select {
	case <-canceled:
	default:
		t.Fatal("in-flight push job did not observe worker cancellation")
	}
	if hub.enqueuePushJob(func(context.Context) {}) {
		t.Fatal("push queue accepted a job after worker shutdown")
	}
}

func TestValidWSIDBoundsAndCharacterSet(t *testing.T) {
	for _, value := range []string{"m-e2e-1", "m-lazy-aa", "550e8400-e29b-41d4-a716-446655440000"} {
		if !validWSID(value) {
			t.Fatalf("valid message identifier %q was rejected", value)
		}
	}
	for _, value := range []string{"", "../secret", "a/b", "white space", strings.Repeat("a", 65)} {
		if validWSID(value) {
			t.Fatalf("invalid message identifier %q was accepted", value)
		}
	}
}

func TestOfflineCallNotificationDedupeIsBoundedAndExpires(t *testing.T) {
	hub := NewHub(nil, slog.Default())
	now := time.Now()
	for i := 0; i < maxNotifiedCallEntries; i++ {
		key := fmt.Sprintf("call-%d:user", i)
		if !hub.claimOfflineCallNotification(key, fmt.Sprintf("user-%d", i), now) {
			t.Fatalf("notification %d unexpectedly rejected before capacity", i)
		}
	}
	if hub.claimOfflineCallNotification("overflow:user", "overflow", now) {
		t.Fatal("notification beyond the hard capacity was accepted")
	}
	if len(hub.notifiedCalls) != maxNotifiedCallEntries {
		t.Fatalf("dedupe map size = %d, want hard cap %d", len(hub.notifiedCalls), maxNotifiedCallEntries)
	}
	if hub.claimOfflineCallNotification("call-1:user", "user-1", now) {
		t.Fatal("duplicate call notification was accepted")
	}
	if !hub.claimOfflineCallNotification("after-expiry:user", "user", now.Add(notifiedCallTTL+time.Second)) {
		t.Fatal("expired entries were not pruned to admit a new call notification")
	}
	if len(hub.notifiedCalls) != 1 {
		t.Fatalf("dedupe map after expiry cleanup = %d, want 1", len(hub.notifiedCalls))
	}
}

func TestConcurrentOfflineCallNotificationIsDeduplicated(t *testing.T) {
	hub := NewHub(nil, slog.Default())
	now := time.Now()
	const attempts = 64
	var accepted atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < attempts; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if hub.claimOfflineCallNotification("same-call:user", "user", now) {
				accepted.Add(1)
			}
		}()
	}
	wg.Wait()
	if got := accepted.Load(); got != 1 {
		t.Fatalf("accepted duplicate call notifications = %d, want 1", got)
	}
}

func TestOfflineCallNotificationIsThrottledPerRecipient(t *testing.T) {
	hub := NewHub(nil, slog.Default())
	now := time.Now()
	if !hub.claimOfflineCallNotification("call-1:user", "user", now) {
		t.Fatal("first notification was rejected")
	}
	if hub.claimOfflineCallNotification("call-2:user", "user", now.Add(time.Second)) {
		t.Fatal("second notification to same user bypassed recipient throttle")
	}
	if !hub.claimOfflineCallNotification("call-3:other-user", "other-user", now.Add(time.Second)) {
		t.Fatal("recipient throttle incorrectly affected a different user")
	}
	if !hub.claimOfflineCallNotification("call-4:user", "user", now.Add(minOfflineCallInterval+time.Second)) {
		t.Fatal("recipient should be eligible after throttle interval")
	}
}

func TestValidWSUUIDRejectsOversizedAndMalformedTargets(t *testing.T) {
	valid := "550e8400-e29b-41d4-a716-446655440000"
	if !validWSUUID(valid) {
		t.Fatal("canonical UUID was rejected")
	}
	for _, value := range []string{"", "call-1", "../device", strings.Repeat("a", 500000)} {
		if validWSUUID(value) {
			t.Fatalf("invalid WebSocket target ID %q was accepted", value[:min(len(value), 40)])
		}
	}
}

func TestMessageRetryAcknowledgesExistingCommitWithoutDuplicateBroadcast(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	hub := NewHub(st, slog.Default())
	client := &Client{UserID: "user-1", DeviceID: "device-1", Send: make(chan outboundFrame, 8)}
	hub.mu.Lock()
	hub.clients[client.DeviceID] = client
	hub.mu.Unlock()

	payload := json.RawMessage(`{"message_id":"retry-message-4","channel_id":"general","key_epoch":1,"ciphertext":"ciphertext","nonce":"nonce"}`)
	envelope := Envelope{Type: "msg.send", ID: "retry-message-4", Payload: payload}
	hub.handleMessage(client, envelope)
	firstBroadcast := readHubTestEnvelope(t, client.Send)
	firstAck := readHubTestEnvelope(t, client.Send)
	if firstBroadcast.Type != "msg.new" || firstAck.Type != "msg.accepted" {
		t.Fatalf("first send events = (%s, %s), want msg.new then msg.accepted", firstBroadcast.Type, firstAck.Type)
	}

	// Replaying the exact request after a lost ACK must return the original
	// sequence without broadcasting a duplicate message or push notification.
	// The stable message UUID is also the acknowledgement correlation ID.
	envelope.ID = "retry-message-4"
	hub.handleMessage(client, envelope)
	retryAck := readHubTestEnvelope(t, client.Send)
	if retryAck.Type != "msg.accepted" || retryAck.ID != envelope.ID {
		t.Fatalf("retry event = (%s, %s), want correlated msg.accepted", retryAck.Type, retryAck.ID)
	}
	var retryPayload map[string]any
	if err := json.Unmarshal(retryAck.Payload, &retryPayload); err != nil {
		t.Fatal(err)
	}
	if retryPayload["message_id"] != "retry-message-4" || retryPayload["seq"] != float64(1) {
		t.Fatalf("retry ACK payload = %#v, want original message and seq", retryPayload)
	}
	select {
	case extra := <-client.Send:
		t.Fatalf("exact retry emitted unexpected duplicate event: %s", extra.payload)
	default:
	}

	// Reusing the same ID for a different ciphertext is a definitive conflict.
	conflictingPayload := json.RawMessage(`{"message_id":"retry-message-4","channel_id":"general","key_epoch":1,"ciphertext":"different","nonce":"nonce"}`)
	hub.handleMessage(client, Envelope{Type: "msg.send", ID: "retry-message-4", Payload: conflictingPayload})
	conflict := readHubTestEnvelope(t, client.Send)
	if conflict.Type != "msg.rejected" || conflict.ID != "retry-message-4" {
		t.Fatalf("conflicting retry event = (%s, %s), want correlated rejection", conflict.Type, conflict.ID)
	}
}

func TestMessageStorageFailureReturnsUncertainNotRejected(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.DB.Exec(`CREATE TRIGGER reject_message_insert BEFORE INSERT ON messages BEGIN SELECT RAISE(ABORT, 'forced storage failure'); END`); err != nil {
		t.Fatal(err)
	}

	hub := NewHub(st, slog.Default())
	client := &Client{UserID: "user-1", DeviceID: "device-1", Send: make(chan outboundFrame, 2)}
	hub.mu.Lock()
	hub.clients[client.DeviceID] = client
	hub.mu.Unlock()
	payload := json.RawMessage(`{"message_id":"storage-failure-1","channel_id":"general","key_epoch":1,"ciphertext":"ciphertext","nonce":"nonce"}`)
	hub.handleMessage(client, Envelope{Type: "msg.send", ID: "storage-failure-1", Payload: payload})
	response := readHubTestEnvelope(t, client.Send)
	if response.Type != "msg.uncertain" || response.ID != "storage-failure-1" {
		t.Fatalf("storage failure response = (%s, %s), want correlated msg.uncertain", response.Type, response.ID)
	}
	var responsePayload map[string]any
	if err := json.Unmarshal(response.Payload, &responsePayload); err != nil {
		t.Fatal(err)
	}
	if responsePayload["reason"] != "storage_error" {
		t.Fatalf("storage failure reason = %#v, want storage_error", responsePayload["reason"])
	}
}

func readHubTestEnvelope(t *testing.T, events <-chan outboundFrame) Envelope {
	t.Helper()
	select {
	case raw := <-events:
		var envelope Envelope
		if err := json.Unmarshal(raw.payload, &envelope); err != nil {
			t.Fatalf("decode Hub event: %v", err)
		}
		return envelope
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for Hub event")
		return Envelope{}
	}
}

func TestPrivateChannelWebSocketAccessAndBroadcastIsolation(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	if err := st.CreateChannel(store.Channel{
		ChannelID: "private-acl",
		Name:      "private",
		CreatedBy: "admin-user",
		CreatedAt: 1,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(`UPDATE channels SET allowed_users = '["allowed-user"]' WHERE channel_id = 'private-acl'`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.InsertMessageForUser(store.Message{
		MessageID:      "private-seed-message",
		ChannelID:      "private-acl",
		SenderUserID:   "allowed-user",
		SenderDeviceID: "allowed-device",
		KeyEpoch:       1,
		Ciphertext:     "private-cipher",
		Nonce:          "private-nonce",
		CreatedAt:      2,
	}, "member"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.InsertMessageForUser(store.Message{
		MessageID:      "public-seed-message",
		ChannelID:      "general",
		SenderUserID:   "allowed-user",
		SenderDeviceID: "allowed-device",
		KeyEpoch:       1,
		Ciphertext:     "public-cipher",
		Nonce:          "public-nonce",
		CreatedAt:      3,
	}, "member"); err != nil {
		t.Fatal(err)
	}

	hub := NewHub(st, slog.Default())
	RegisterWhiteboardWSModule(hub)
	allowed := &Client{UserID: "allowed-user", DeviceID: "allowed-device", Role: "member", Send: make(chan outboundFrame, 16)}
	outsider := &Client{UserID: "outsider-user", DeviceID: "outsider-device", Role: "member", Send: make(chan outboundFrame, 16)}
	admin := &Client{UserID: "admin-user", DeviceID: "admin-device", Role: "admin", Send: make(chan outboundFrame, 16)}
	hub.mu.Lock()
	hub.clients[allowed.DeviceID] = allowed
	hub.clients[outsider.DeviceID] = outsider
	hub.clients[admin.DeviceID] = admin
	hub.mu.Unlock()

	sendPayload := json.RawMessage(`{"message_id":"outsider-private-send","channel_id":"private-acl","key_epoch":1,"ciphertext":"attack-cipher","nonce":"attack-nonce"}`)
	hub.handleMessage(outsider, Envelope{Type: "msg.send", ID: "outsider-private-send", Payload: sendPayload})
	rejected := readHubTestEnvelope(t, outsider.Send)
	if rejected.Type != "msg.rejected" || rejected.ID != "outsider-private-send" {
		t.Fatalf("private send response = (%s,%s), want correlated rejection", rejected.Type, rejected.ID)
	}
	if _, err := st.GetMessageChannelID("outsider-private-send"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("unauthorized private message persisted: err=%v", err)
	}

	allowedPayload := json.RawMessage(`{"message_id":"allowed-private-send","channel_id":"private-acl","key_epoch":1,"ciphertext":"valid-cipher","nonce":"valid-nonce"}`)
	hub.handleMessage(allowed, Envelope{Type: "msg.send", ID: "allowed-private-send", Payload: allowedPayload})
	allowedNew := readHubTestEnvelope(t, allowed.Send)
	allowedAck := readHubTestEnvelope(t, allowed.Send)
	adminNew := readHubTestEnvelope(t, admin.Send)
	if allowedNew.Type != "msg.new" || allowedNew.ID == "" || allowedAck.Type != "msg.accepted" {
		t.Fatalf("authorized sender events = (%s,%s), want msg.new then msg.accepted", allowedNew.Type, allowedAck.Type)
	}
	if adminNew.Type != "msg.new" {
		t.Fatalf("admin did not receive authorized private channel event: %s", adminNew.Type)
	}
	select {
	case leaked := <-outsider.Send:
		t.Fatalf("private channel event leaked to outsider: %s", leaked.payload)
	default:
	}

	hub.handleMessage(outsider, Envelope{Type: "msg.sync", ID: "sync-outsider", Payload: json.RawMessage(`{"after_seq":0,"limit":100}`)})
	syncResponse := readHubTestEnvelope(t, outsider.Send)
	if syncResponse.Type != "msg.sync.res" {
		t.Fatalf("sync response type = %s, want msg.sync.res", syncResponse.Type)
	}
	var syncPayload struct {
		Messages []store.Message `json:"messages"`
	}
	if err := json.Unmarshal(syncResponse.Payload, &syncPayload); err != nil {
		t.Fatal(err)
	}
	for _, msg := range syncPayload.Messages {
		if msg.ChannelID == "private-acl" {
			t.Fatalf("private message leaked in outsider sync: %#v", msg)
		}
	}
	if len(syncPayload.Messages) != 1 || syncPayload.Messages[0].MessageID != "public-seed-message" {
		t.Fatalf("outsider sync messages = %#v, want only public-seed-message", syncPayload.Messages)
	}

	hub.handleMessage(outsider, Envelope{Type: "msg.delete", Payload: json.RawMessage(`{"message_id":"private-seed-message"}`)})
	privateMessages, _, err := st.ListMessagesBeforeForUser("private-acl", "allowed-user", "member", 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(privateMessages) != 2 {
		t.Fatalf("outsider deleted or hid a private message; remaining=%d, want 2", len(privateMessages))
	}

	hub.handleMessage(outsider, Envelope{Type: "typing", Payload: json.RawMessage(`{"channel_id":"private-acl","active":true}`)})
	hub.handleMessage(outsider, Envelope{Type: "board.clear", Payload: json.RawMessage(`{"channel_id":"private-acl"}`)})
	select {
	case leaked := <-allowed.Send:
		t.Fatalf("unauthorized channel event reached member: %s", leaked.payload)
	default:
	}
	hub.handleMessage(allowed, Envelope{Type: "typing", Payload: json.RawMessage(`{"channel_id":"private-acl","active":true}`)})
	typing := readHubTestEnvelope(t, admin.Send)
	if typing.Type != "typing" || typing.Payload == nil {
		t.Fatalf("authorized typing event = %s, want typing", typing.Type)
	}
	hub.handleMessage(allowed, Envelope{Type: "board.clear", Payload: json.RawMessage(`{"channel_id":"private-acl"}`)})
	board := readHubTestEnvelope(t, admin.Send)
	if board.Type != "board.clear" {
		t.Fatalf("authorized board event = %s, want board.clear", board.Type)
	}
	allowedBoard := readHubTestEnvelope(t, allowed.Send)
	if allowedBoard.Type != "board.clear" {
		t.Fatalf("authorized sender board event = %s, want board.clear", allowedBoard.Type)
	}

	// Every channel-scoped event rejects a non-member before it can be fanned
	// out. Unaddressed signaling and P2P requests must never fall back to a
	// global broadcast.
	for _, event := range []struct {
		typ     string
		payload string
	}{
		{"typing", `{"channel_id":"private-acl","active":true}`},
		{"fx.trigger", `{"channel_id":"private-acl","effect":"pee"}`},
		{"board.draw", `{"channel_id":"private-acl","strokes":[]}`},
		{"board.clear", `{"channel_id":"private-acl"}`},
		{"media.sync", `{"channel_id":"private-acl","action":"play","url":"https://example.com/test.mp3","time":0}`},
	} {
		hub.handleMessage(outsider, Envelope{Type: event.typ, Payload: json.RawMessage(event.payload)})
	}
	hub.handleMessage(outsider, Envelope{Type: "signal", Payload: json.RawMessage(`{"call_id":"unaddressed","seq":1,"blob":"cipher","nonce":"nonce"}`)})
	hub.handleMessage(outsider, Envelope{Type: "file.p2p.request", Payload: json.RawMessage(`{"file_id":"unaddressed"}`)})
	for _, recipient := range []*Client{allowed, admin} {
		select {
		case leaked := <-recipient.Send:
			t.Fatalf("unauthorized event reached %s: %s", recipient.UserID, leaked.payload)
		default:
		}
	}

	// Authorized channel members can still use media, effects and whiteboard
	// synchronization; recipients outside the ACL receive none of these.
	// Even authorized members cannot use shared media as a browser navigation
	// primitive or send unknown control values to every room member.
	for _, payload := range []string{
		`{"channel_id":"private-acl","action":"play","url":"javascript:alert(1)","time":0}`,
		`{"channel_id":"private-acl","action":"play","url":"http://example.com/test.mp3","time":0}`,
		`{"channel_id":"private-acl","action":"navigate","url":"https://example.com/test.mp3","time":0}`,
		`{"channel_id":"private-acl","action":"seek","url":"https://example.com/test.mp3","time":-1}`,
		`{"channel_id":"private-acl","action":"play","url":"","time":0}`,
		`{"channel_id":"private-acl","action":"play","url":"https://127.0.0.1/test.mp3","time":0}`,
		`{"channel_id":"private-acl","action":"play","url":"https://192.168.1.1/test.mp3","time":0}`,
		`{"channel_id":"private-acl","action":"play","url":"https://[::1]/test.mp3","time":0}`,
		`{"channel_id":"private-acl","action":"play","url":"https://localhost/test.mp3","time":0}`,
		`{"channel_id":"private-acl","action":"play","url":"https://2130706433/test.mp3","time":0}`,
		`{"channel_id":"private-acl","action":"play","url":"https://0x7f000001/test.mp3","time":0}`,
		`{"channel_id":"private-acl","action":"play","url":"https://example.com/not-a-media-file","time":0}`,
		`{"channel_id":"private-acl","action":"play","url":"https://www.youtube.com/watch?v=short","time":0}`,
	} {
		hub.handleMessage(allowed, Envelope{Type: "media.sync", Payload: json.RawMessage(payload)})
	}
	hub.handleMessage(allowed, Envelope{Type: "fx.trigger", Payload: json.RawMessage(`{"channel_id":"private-acl","effect":"arbitrary"}`)})
	for _, recipient := range []*Client{allowed, admin} {
		select {
		case leaked := <-recipient.Send:
			t.Fatalf("invalid media/effect control reached %s: %s", recipient.UserID, leaked.payload)
		default:
		}
	}
	tooLongChannelID := strings.Repeat("x", 129)
	tooLongTyping, _ := json.Marshal(map[string]any{"channel_id": tooLongChannelID, "active": true})
	tooLongEffect, _ := json.Marshal(map[string]any{"channel_id": "private-acl", "effect": "pee", "sound_name": strings.Repeat("x", 257)})
	hub.handleMessage(allowed, Envelope{Type: "typing", Payload: tooLongTyping})
	hub.handleMessage(allowed, Envelope{Type: "fx.trigger", Payload: tooLongEffect})
	for _, recipient := range []*Client{allowed, admin} {
		select {
		case leaked := <-recipient.Send:
			t.Fatalf("oversized channel/effect metadata reached %s: %s", recipient.UserID, leaked.payload)
		default:
		}
	}

	hub.handleMessage(allowed, Envelope{Type: "media.sync", Payload: json.RawMessage(`{"channel_id":"private-acl","action":"play","url":"https://www.youtube.com/watch?v=dQw4w9WgXcQ","title":"YouTube","time":0}`)})
	if got := readHubTestEnvelope(t, allowed.Send); got.Type != "media.sync" {
		t.Fatalf("valid YouTube media sync sender event = %s", got.Type)
	}
	if got := readHubTestEnvelope(t, admin.Send); got.Type != "media.sync" {
		t.Fatalf("valid YouTube media sync admin event = %s", got.Type)
	}
	hub.handleMessage(allowed, Envelope{Type: "media.sync", Payload: json.RawMessage(`{"channel_id":"private-acl","action":"play","url":"https://example.com/test.mp3","title":"test","time":0}`)})
	if got := readHubTestEnvelope(t, allowed.Send); got.Type != "media.sync" {
		t.Fatalf("authorized media sync sender event = %s", got.Type)
	}
	if got := readHubTestEnvelope(t, admin.Send); got.Type != "media.sync" {
		t.Fatalf("authorized media sync admin event = %s", got.Type)
	}

	now := time.Now().Unix()
	privateMediaID := "11111111-1111-4111-8111-111111111111.mp3"
	foreignMediaID := "22222222-2222-4222-8222-222222222222.mp3"
	for _, media := range []store.SharedMedia{
		{MediaID: privateMediaID, ChannelID: "private-acl", UploaderUserID: "allowed-user", Size: 12, CreatedAt: now, ExpiresAt: now + 3600},
		{MediaID: foreignMediaID, ChannelID: "general", UploaderUserID: "allowed-user", Size: 12, CreatedAt: now, ExpiresAt: now + 3600},
	} {
		if err := st.CreateSharedMediaWithinQuota(media, 1<<20, 1<<20, 8); err != nil {
			t.Fatalf("seed shared media %q: %v", media.MediaID, err)
		}
	}
	privateURL := "/api/media/" + privateMediaID
	internalPayload, _ := json.Marshal(map[string]any{
		"channel_id": "private-acl", "action": "play", "url": privateURL, "title": "private", "time": 0,
	})
	hub.handleMessage(allowed, Envelope{Type: "media.sync", Payload: internalPayload})
	if got := readHubTestEnvelope(t, allowed.Send); got.Type != "media.sync" {
		t.Fatalf("same-channel internal media event = %s", got.Type)
	}
	if got := readHubTestEnvelope(t, admin.Send); got.Type != "media.sync" {
		t.Fatalf("same-channel internal media admin event = %s", got.Type)
	}

	foreignPayload, _ := json.Marshal(map[string]any{
		"channel_id": "private-acl", "action": "play", "url": "/api/media/" + foreignMediaID, "title": "foreign", "time": 0,
	})
	hub.handleMessage(allowed, Envelope{Type: "media.sync", Payload: foreignPayload})
	for _, recipient := range []*Client{allowed, admin} {
		select {
		case leaked := <-recipient.Send:
			t.Fatalf("cross-channel internal media reached %s: %s", recipient.UserID, leaked.payload)
		default:
		}
	}
	if state := hub.GetMediaState("private-acl"); state["url"] != privateURL {
		t.Fatalf("cross-channel media replaced private state: %#v", state)
	}

	foreignQueuePayload, _ := json.Marshal(map[string]any{
		"channel_id": "private-acl", "action": "queue",
		"url": "https://example.com/current.mp3", "title": "current", "time": 0,
		"queue": []map[string]string{{"url": "/api/media/" + foreignMediaID, "title": "foreign"}},
	})
	hub.handleMessage(allowed, Envelope{Type: "media.sync", Payload: foreignQueuePayload})
	for _, recipient := range []*Client{allowed, admin} {
		select {
		case leaked := <-recipient.Send:
			t.Fatalf("cross-channel media queue reached %s: %s", recipient.UserID, leaked.payload)
		default:
		}
	}

	tooManyQueueItems := make([]map[string]string, maxSharedMediaQueueItems+1)
	for i := range tooManyQueueItems {
		tooManyQueueItems[i] = map[string]string{"url": "https://example.com/track.mp3", "title": "track"}
	}
	tooManyQueuePayload, _ := json.Marshal(map[string]any{
		"channel_id": "private-acl", "action": "queue",
		"url": "https://example.com/current.mp3", "title": "current", "time": 0,
		"queue": tooManyQueueItems,
	})
	hub.handleMessage(allowed, Envelope{Type: "media.sync", Payload: tooManyQueuePayload})
	for _, recipient := range []*Client{allowed, admin} {
		select {
		case leaked := <-recipient.Send:
			t.Fatalf("oversized media queue reached %s: %s", recipient.UserID, leaked.payload)
		default:
		}
	}
	hub.handleMessage(allowed, Envelope{Type: "fx.trigger", Payload: json.RawMessage(`{"channel_id":"private-acl","effect":"pee"}`)})
	if got := readHubTestEnvelope(t, allowed.Send); got.Type != "fx.trigger" {
		t.Fatalf("authorized effect sender event = %s", got.Type)
	}
	if got := readHubTestEnvelope(t, admin.Send); got.Type != "fx.trigger" {
		t.Fatalf("authorized effect admin event = %s", got.Type)
	}
	hub.handleMessage(allowed, Envelope{Type: "board.draw", Payload: json.RawMessage(`{"channel_id":"private-acl","strokes":[]}`)})
	if got := readHubTestEnvelope(t, admin.Send); got.Type != "board.draw" {
		t.Fatalf("authorized board draw event = %s", got.Type)
	}

	// Key-distribution prompts are admin-only; members do not receive the
	// privileged workflow event even though they can trigger the request.
	hub.handleMessage(allowed, Envelope{Type: "room.key_needed"})
	if got := readHubTestEnvelope(t, admin.Send); got.Type != "room.key_needed" {
		t.Fatalf("admin key-needed event = %s, want room.key_needed", got.Type)
	}
	for _, recipient := range []*Client{allowed, outsider} {
		select {
		case leaked := <-recipient.Send:
			t.Fatalf("admin-only key-needed event reached %s: %s", recipient.UserID, leaked.payload)
		default:
		}
	}
}

func TestPendingSignalQueueIsBoundedDeduplicatedAndReclaimsCapacity(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	newPayload := func(seq int64, blob string) map[string]any {
		return map[string]any{
			"call_id":        "call",
			"from_device_id": "sender-1",
			"seq":            seq,
			"blob":           blob,
			"nonce":          "nonce",
		}
	}

	t.Run("per-user cap and dedupe", func(t *testing.T) {
		dedupeHub := NewHub(nil, slog.Default())
		if !dedupeHub.queuePendingSignalAt("user-1", "call", newPayload(0, "cipher"), now) {
			t.Fatal("initial dedupe signal was rejected")
		}
		if dedupeHub.queuePendingSignalAt("user-1", "call", newPayload(0, "cipher"), now) {
			t.Fatal("duplicate call/sequence from the same device was accepted")
		}
		otherDevice := newPayload(0, "cipher")
		otherDevice["from_device_id"] = "sender-2"
		if !dedupeHub.queuePendingSignalAt("user-1", "call", otherDevice, now) {
			t.Fatal("same call/sequence from a different device was incorrectly deduplicated")
		}

		hub := NewHub(nil, slog.Default())
		for i := int64(0); i < maxPendingSignalsPerUser; i++ {
			if !hub.queuePendingSignalAt("user-1", "call", newPayload(i, "cipher"), now) {
				t.Fatalf("signal %d unexpectedly rejected", i)
			}
		}
		if hub.queuePendingSignalAt("user-1", "call", newPayload(maxPendingSignalsPerUser, "cipher"), now) {
			t.Fatal("signal beyond per-user capacity was accepted")
		}
		if got := len(hub.pendingSignals["user-1"]); got != maxPendingSignalsPerUser {
			t.Fatalf("per-user queue length = %d, want %d", got, maxPendingSignalsPerUser)
		}
		if hub.pendingSignalCount != maxPendingSignalsPerUser {
			t.Fatalf("global pending count = %d, want %d", hub.pendingSignalCount, maxPendingSignalsPerUser)
		}
	})

	t.Run("global cap and byte cap", func(t *testing.T) {
		hub := NewHub(nil, slog.Default())
		for i := 0; i < maxPendingSignalsTotal; i++ {
			userID := fmt.Sprintf("user-%d", i)
			if !hub.queuePendingSignalAt(userID, "call", newPayload(int64(i), "cipher"), now) {
				t.Fatalf("signal %d unexpectedly rejected before global cap", i)
			}
		}
		if hub.queuePendingSignalAt("overflow-user", "call", newPayload(1, "cipher"), now) {
			t.Fatal("signal beyond global capacity was accepted")
		}
		if hub.pendingSignalCount != maxPendingSignalsTotal {
			t.Fatalf("global pending count = %d, want %d", hub.pendingSignalCount, maxPendingSignalsTotal)
		}

		byteLimitedHub := NewHub(nil, slog.Default())
		nearLimitBlob := strings.Repeat("x", maxPendingSignalPayload-256)
		accepted := 0
		for i := 0; i < maxPendingSignalsTotal; i++ {
			userID := fmt.Sprintf("user-%d", i/maxPendingSignalsPerUser)
			if !byteLimitedHub.queuePendingSignalAt(userID, fmt.Sprintf("call-%d", i),
				newPayload(int64(i), nearLimitBlob), now) {
				break
			}
			accepted++
		}
		if accepted == 0 || accepted >= maxPendingSignalsTotal {
			t.Fatalf("byte cap accepted %d near-maximum signals; expected a bounded prefix", accepted)
		}
		if byteLimitedHub.pendingSignalBytes > maxPendingSignalBytes {
			t.Fatalf("pending bytes = %d, exceeds cap %d",
				byteLimitedHub.pendingSignalBytes, maxPendingSignalBytes)
		}

		largeHub := NewHub(nil, slog.Default())
		largeBlob := strings.Repeat("x", maxPendingSignalPayload)
		if largeHub.queuePendingSignalAt("user-1", "call", newPayload(1, largeBlob), now) {
			t.Fatal("oversized pending signal payload was accepted")
		}
		if largeHub.pendingSignalCount != 0 || largeHub.pendingSignalBytes != 0 {
			t.Fatalf("oversized payload changed queue accounting: count=%d bytes=%d",
				largeHub.pendingSignalCount, largeHub.pendingSignalBytes)
		}
	})

	t.Run("expiry and cancellation reclaim accounting", func(t *testing.T) {
		hub := NewHub(nil, slog.Default())
		if !hub.queuePendingSignalAt("user-1", "call-a", newPayload(1, "one"), now) ||
			!hub.queuePendingSignalAt("user-1", "call-a", newPayload(2, "two"), now) ||
			!hub.queuePendingSignalAt("user-1", "call-b", newPayload(1, "three"), now) {
			t.Fatal("initial pending signals were rejected")
		}
		otherSender := newPayload(3, "other-device")
		otherSender["from_device_id"] = "sender-2"
		if !hub.queuePendingSignalAt("user-1", "call-a", otherSender, now) {
			t.Fatal("same call ID from a different sender device was rejected")
		}
		hub.cancelPendingSignal("user-1", "call-a", "sender-2")
		if hub.pendingSignalCount != 3 {
			t.Fatalf("foreign-device cancellation removed another sender's packets: count=%d", hub.pendingSignalCount)
		}
		hub.cancelPendingSignal("user-1", "call-a", "sender-1")
		if hub.pendingSignalCount != 1 || len(hub.pendingSignals["user-1"]) != 1 {
			t.Fatalf("sender-scoped cancel did not reclaim entries: count=%d list=%d",
				hub.pendingSignalCount, len(hub.pendingSignals["user-1"]))
		}
		if hub.pendingSignalBytes == 0 {
			t.Fatal("cancel accounting removed the remaining signal bytes")
		}
		if !hub.queuePendingSignalAt("user-1", "call-c", newPayload(1, "four"), now.Add(pendingSignalTTL+time.Second)) {
			t.Fatal("expired entries did not release per-user/global capacity")
		}
		if hub.pendingSignalCount != 1 || len(hub.pendingSignals["user-1"]) != 1 {
			t.Fatalf("expiry did not prune old entries: count=%d list=%d",
				hub.pendingSignalCount, len(hub.pendingSignals["user-1"]))
		}
		client := &Client{UserID: "user-1", DeviceID: "device-1", Send: make(chan outboundFrame, 4)}
		hub.mu.Lock()
		hub.clients[client.DeviceID] = client
		hub.mu.Unlock()
		hub.deliverPendingSignals(client)
		if hub.pendingSignalCount != 0 || hub.pendingSignalBytes != 0 {
			t.Fatalf("delivery did not reclaim queue accounting: count=%d bytes=%d",
				hub.pendingSignalCount, hub.pendingSignalBytes)
		}
		select {
		case raw := <-client.Send:
			var env Envelope
			if err := json.Unmarshal(raw.payload, &env); err != nil || env.Type != "signal" {
				t.Fatalf("delivered pending signal envelope = %s, err=%v", raw.payload, err)
			}
		default:
			t.Fatal("pending signal was not delivered")
		}
	})
}

func TestSignalCancelCannotRemoveAnotherDevicesPendingCall(t *testing.T) {
	hub := NewHub(nil, slog.Default())
	now := time.Now()
	recipient := "550e8400-e29b-41d4-a716-446655440000"
	firstSender := "550e8400-e29b-41d4-a716-446655440001"
	secondSender := "550e8400-e29b-41d4-a716-446655440002"
	for _, sender := range []string{firstSender, secondSender} {
		payload := map[string]any{
			"from_device_id": sender,
			"seq":            int64(1),
			"blob":           "encrypted-signal",
			"nonce":          "nonce",
		}
		if !hub.queuePendingSignalAt(recipient, "shared-call-id", payload, now) {
			t.Fatalf("could not queue signal for sender %s", sender)
		}
	}

	client := &Client{
		UserID:   "550e8400-e29b-41d4-a716-446655440003",
		DeviceID: secondSender,
		Send:     make(chan outboundFrame, 4),
	}
	hub.handleMessage(client, Envelope{
		Type:    "signal",
		Payload: json.RawMessage(`{"to_user_id":"550e8400-e29b-41d4-a716-446655440000","call_id":"shared-call-id","seq":2,"blob":"cancel","nonce":"nonce","cancel":true}`),
	})

	list := hub.pendingSignals[recipient]
	if len(list) != 1 || list[0].SenderDeviceID != firstSender {
		t.Fatalf("cancel from device %s removed or changed another device's pending signal: %#v", secondSender, list)
	}
}

func TestEphemeralWebSocketRateLimitDoesNotStarveControlMessages(t *testing.T) {
	client := &Client{}
	now := time.Now()
	for i := 0; i < wsEphemeralRateBurst; i++ {
		if !client.allowEphemeralInbound(now) {
			t.Fatalf("ephemeral event %d in initial burst was rejected", i+1)
		}
	}
	if client.allowEphemeralInbound(now) {
		t.Fatal("ephemeral event beyond its drop-only burst was accepted")
	}
	if !client.allowInbound(now) {
		t.Fatal("ephemeral cursor/typing traffic consumed the normal control-message budget")
	}

	refilled := now.Add(time.Second)
	for i := 0; i < int(wsEphemeralRatePerSecond); i++ {
		if !client.allowEphemeralInbound(refilled) {
			t.Fatalf("ephemeral event %d after refill was rejected", i+1)
		}
	}
	if client.allowEphemeralInbound(refilled) {
		t.Fatal("ephemeral event beyond the refill rate was accepted")
	}
	if !client.allowInbound(refilled) {
		t.Fatal("ephemeral refill consumed the normal control-message budget")
	}
}

func newRateLimitWebSocketTestClient(t *testing.T) (*websocket.Conn, func()) {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	hub := NewHub(st, slog.Default())
	RegisterWhiteboardWSModule(hub)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hub.HandleWS(w, r, "rate-test-user", "rate-test-device", "member")
	}))
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		cancel()
		server.Close()
		_ = st.Close()
		t.Fatal(err)
	}
	cleanup := func() {
		_ = conn.Close(websocket.StatusNormalClosure, "test complete")
		cancel()
		server.Close()
		_ = st.Close()
	}
	return conn, cleanup
}

func TestWebSocketEphemeralFloodDoesNotDisconnectControlTraffic(t *testing.T) {
	conn, cleanup := newRateLimitWebSocketTestClient(t)
	defer cleanup()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	cursor, err := json.Marshal(Envelope{
		Type:    "wb.cursor",
		Payload: json.RawMessage(`{"board_id":"default","x":0.5,"y":0.5}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < wsRateBurst*2; i++ {
		if err := conn.Write(ctx, websocket.MessageText, cursor); err != nil {
			t.Fatalf("ephemeral cursor flood disconnected the WebSocket at frame %d: %v", i+1, err)
		}
	}

	ping, _ := json.Marshal(Envelope{Type: "ping", ID: "after-ephemeral-flood"})
	if err := conn.Write(ctx, websocket.MessageText, ping); err != nil {
		t.Fatalf("normal control message could not be sent after cursor flood: %v", err)
	}
	for {
		_, raw, err := conn.Read(ctx)
		if err != nil {
			t.Fatalf("WebSocket closed after ephemeral flood: %v", err)
		}
		var env Envelope
		if err := json.Unmarshal(raw, &env); err != nil {
			t.Fatalf("invalid server envelope %q: %v", raw, err)
		}
		if env.Type == "pong" && env.ID == "after-ephemeral-flood" {
			return
		}
	}
}

func TestWebSocketMalformedFramesConsumeControlRateBudget(t *testing.T) {
	conn, cleanup := newRateLimitWebSocketTestClient(t)
	defer cleanup()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	for i := 0; i < wsRateBurst+1; i++ {
		if err := conn.Write(ctx, websocket.MessageText, []byte("{")); err != nil {
			break // The server may have closed the connection as soon as the cap was reached.
		}
	}
	for {
		_, _, err := conn.Read(ctx)
		if err == nil {
			continue // Ignore the initial presence snapshot.
		}
		if status := websocket.CloseStatus(err); status != websocket.StatusPolicyViolation {
			t.Fatalf("malformed-frame flood close status = %v, want policy violation: %v", status, err)
		}
		return
	}
}

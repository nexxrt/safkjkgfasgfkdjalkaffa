package ws

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
	"github.com/pion/webrtc/v4"

	"hypercord/server/internal/sfu"
	"hypercord/server/internal/store"
)

type Envelope struct {
	Type    string          `json:"t"`
	ID      string          `json:"id,omitempty"`
	TS      int64           `json:"ts"`
	Payload json.RawMessage `json:"payload,omitempty"`
}

// ClientOptions restricts an MCP/bot WebSocket client to explicit scopes and channels.
type ClientOptions struct {
	MCPKeyID        string
	AllowedChannels []string
	Scopes          []string
}

type Client struct {
	UserID          string
	DeviceID        string
	Role            string
	IsMobile        bool
	Active          bool
	MCPKeyID        string
	AllowedChannels map[string]struct{}
	Scopes          map[string]struct{}
	Conn            *websocket.Conn
	Send            chan []byte

	sendMu               sync.RWMutex
	sendClosed           bool
	rateMu               sync.Mutex
	rateTokens           float64
	rateUpdated          time.Time
	ephemeralRateTokens  float64
	ephemeralRateUpdated time.Time
	lastPong             atomic.Int64
}

func (c *Client) isMCPClient() bool {
	return c != nil && c.MCPKeyID != ""
}

func (c *Client) hasScope(scope string) bool {
	if !c.isMCPClient() {
		return true
	}
	_, ok := c.Scopes[scope]
	return ok
}

func (c *Client) allowsChannel(channelID string) bool {
	if !c.isMCPClient() || len(c.AllowedChannels) == 0 {
		return true
	}
	_, ok := c.AllowedChannels[channelID]
	return ok
}

func (c *Client) allowsOutboundEvent(eventType string) bool {
	if !c.isMCPClient() {
		return true
	}
	switch {
	case eventType == "signal":
		return false
	case strings.HasPrefix(eventType, "msg."), eventType == "typing", eventType == "fx.trigger":
		return c.hasScope("chat:read")
	case strings.HasPrefix(eventType, "kanban."):
		return c.hasScope("kanban:read")
	case strings.HasPrefix(eventType, "wb."):
		return c.hasScope("whiteboard:read")
	case eventType == "room.key_updated":
		return c.hasScope("chat:read") || c.hasScope("platform:read")
	case eventType == "room.key_needed":
		return c.hasScope("platform:read")
	case strings.HasPrefix(eventType, "channel."):
		return c.hasScope("channels:read") || c.hasScope("chat:read")
	case strings.HasPrefix(eventType, "presence"), strings.HasPrefix(eventType, "user."), strings.HasPrefix(eventType, "room.member"):
		return c.hasScope("users:read") || c.hasScope("platform:read")
	case strings.HasPrefix(eventType, "file."):
		return c.hasScope("files:read")
	case strings.HasPrefix(eventType, "media."):
		return c.hasScope("chat:read") || c.hasScope("platform:read")
	case strings.HasPrefix(eventType, "voice."):
		return c.hasScope("channels:read") || c.hasScope("platform:read")
	case strings.HasPrefix(eventType, "module."):
		return c.hasScope("platform:read")
	default:
		return c.hasScope("platform:read")
	}
}

func (c *Client) allowsInboundType(msgType string) bool {
	if !c.isMCPClient() {
		return true
	}
	switch msgType {
	case "ping", "pong", "client.focus":
		return true
	case "msg.send", "msg.edit", "msg.delete", "msg.react", "msg.pin", "msg.todo.toggle", "msg.read", "typing":
		return c.hasScope("chat:write")
	case "fx.trigger":
		return c.hasScope("fx:trigger")
	default:
		return false
	}
}

func (c *Client) trySend(payload []byte) (sent, open bool) {
	c.sendMu.RLock()
	defer c.sendMu.RUnlock()
	if c.sendClosed {
		return false, false
	}
	select {
	case c.Send <- payload:
		return true, true
	default:
		return false, true
	}
}

func (c *Client) closeSend() {
	c.sendMu.Lock()
	if !c.sendClosed {
		c.sendClosed = true
		close(c.Send)
	}
	c.sendMu.Unlock()
}

const (
	wsRateBurst              = 160
	wsRatePerSecond          = 20.0
	wsEphemeralRateBurst     = 32
	wsEphemeralRatePerSecond = 10.0
	wsPongTimeout            = 90 * time.Second
	wsPingInterval           = 25 * time.Second
)

func (c *Client) allowInbound(now time.Time) bool {
	c.rateMu.Lock()
	defer c.rateMu.Unlock()
	if c.rateUpdated.IsZero() {
		c.rateTokens = wsRateBurst
		c.rateUpdated = now
	}
	elapsed := now.Sub(c.rateUpdated).Seconds()
	if elapsed > 0 {
		c.rateTokens += elapsed * wsRatePerSecond
		if c.rateTokens > wsRateBurst {
			c.rateTokens = wsRateBurst
		}
		c.rateUpdated = now
	}
	if c.rateTokens < 1 {
		return false
	}
	c.rateTokens--
	return true
}

// allowEphemeralInbound applies a separate drop-only budget to high-frequency
// cursor/typing traffic. A cursor flood must not consume the control-message
// budget and disconnect a client when it sends a normal chat/call event.
func (c *Client) allowEphemeralInbound(now time.Time) bool {
	c.rateMu.Lock()
	defer c.rateMu.Unlock()
	if c.ephemeralRateUpdated.IsZero() {
		c.ephemeralRateTokens = wsEphemeralRateBurst
		c.ephemeralRateUpdated = now
	}
	elapsed := now.Sub(c.ephemeralRateUpdated).Seconds()
	if elapsed > 0 {
		c.ephemeralRateTokens += elapsed * wsEphemeralRatePerSecond
		if c.ephemeralRateTokens > wsEphemeralRateBurst {
			c.ephemeralRateTokens = wsEphemeralRateBurst
		}
		c.ephemeralRateUpdated = now
	}
	if c.ephemeralRateTokens < 1 {
		return false
	}
	c.ephemeralRateTokens--
	return true
}

func validWSUUID(value string) bool {
	id, err := uuid.Parse(value)
	return err == nil && id.String() == strings.ToLower(value)
}

func validWSID(value string) bool {
	if len(value) == 0 || len(value) > 64 {
		return false
	}
	for _, r := range value {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

func isMobileUA(ua string) bool {
	u := strings.ToLower(ua)
	return strings.Contains(u, "hypercordandroid") ||
		strings.Contains(u, "android") ||
		strings.Contains(u, "iphone") ||
		strings.Contains(u, "ipad") ||
		strings.Contains(u, "mobile")
}

type PushSender interface {
	Send(ctx context.Context, fcmToken, title, body, kind string) error
}

const (
	maxNotifiedCallEntries = 4096
	notifiedCallTTL        = 10 * time.Minute
	notifiedCallPruneEvery = 30 * time.Second
	minOfflineCallInterval = 30 * time.Second

	maxPendingSignalsPerUser = 16
	maxPendingSignalsTotal   = 256
	maxPendingSignalPayload  = 68 * 1024
	maxPendingSignalBytes    = 16 * 1024 * 1024
	pendingSignalTTL         = 60 * time.Second

	pushWorkerCount = 4
	pushQueueSize   = 128
	pushSendTimeout = 12 * time.Second
)

type pushJob func(context.Context)

type pendingSignal struct {
	CallID         string
	SenderDeviceID string
	Seq            int64
	Payload        map[string]any
	PayloadBytes   int
	ExpiresAt      time.Time
}

// ModuleWSHandler processes a WebSocket event contributed by a server or hybrid module.
type ModuleWSHandler func(h *Hub, c *Client, eventType string, payload json.RawMessage)

type moduleWSBinding struct {
	moduleID string
	fn       ModuleWSHandler
}

type Hub struct {
	mu                    sync.RWMutex
	clients               map[string]*Client // keyed by device_id
	store                 *store.Store
	log                   *slog.Logger
	push                  PushSender
	pushQueue             chan pushJob
	pushCtx               context.Context
	pushCancel            context.CancelFunc
	pushWorkers           sync.WaitGroup
	pushWorkersOnce       sync.Once
	notifiedCalls         map[string]int64
	lastCallNotification  map[string]int64
	notifiedCallsPrunedAt int64
	pendingSignals        map[string][]pendingSignal
	pendingSignalCount    int
	pendingSignalBytes    int
	lastMediaState        map[string]map[string]any
	sfu                   *sfu.Manager
	moduleEnabled         func(string) bool
	modWSMu               sync.RWMutex
	modWSHandlers         map[string]moduleWSBinding
	voiceRooms            map[string]map[string]*VoiceParticipant // channel_id -> device_id -> participant
	voiceDeviceRoom       map[string]string                       // device_id -> channel_id
}

func NewHub(st *store.Store, log *slog.Logger) *Hub {
	h := &Hub{
		clients:              make(map[string]*Client),
		store:                st,
		log:                  log,
		pushQueue:            make(chan pushJob, pushQueueSize),
		notifiedCalls:        make(map[string]int64),
		lastCallNotification: make(map[string]int64),
		pendingSignals:       make(map[string][]pendingSignal),
		lastMediaState:       make(map[string]map[string]any),
		modWSHandlers:        make(map[string]moduleWSBinding),
		voiceRooms:           make(map[string]map[string]*VoiceParticipant),
		voiceDeviceRoom:      make(map[string]string),
	}
	h.sfu = sfu.NewManager(func(deviceID, eventType string, payload map[string]any) {
		h.SendToDevice(deviceID, eventType, payload)
	}, log, nil)
	h.sfu.SetOnPeerRemoved(func(roomID, deviceID, reason string) {
		// Keep voice room state synchronized if SFU evicts a peer after transport failure.
		if reason == "ice_failed" || reason == "connection_closed" {
			h.removeDeviceFromVoice(deviceID)
		}
	})
	return h
}

func (h *Hub) GetMediaState(channelID string) map[string]any {
	h.mu.RLock()
	defer h.mu.RUnlock()
	if h.lastMediaState == nil {
		return nil
	}
	return h.lastMediaState[channelID]
}

func (h *Hub) SetPushSender(ps PushSender) {
	h.mu.Lock()
	h.push = ps
	h.mu.Unlock()
}

// RegisterModuleWSHandler registers a dynamically dispatched WebSocket event owned by moduleID.
// When an event arrives, Hub automatically verifies h.isModuleEnabled(moduleID) before invoking fn.
func (h *Hub) RegisterModuleWSHandler(moduleID, eventType string, fn ModuleWSHandler) {
	if moduleID == "" || eventType == "" || fn == nil {
		return
	}
	h.modWSMu.Lock()
	if h.modWSHandlers == nil {
		h.modWSHandlers = make(map[string]moduleWSBinding)
	}
	h.modWSHandlers[eventType] = moduleWSBinding{moduleID: moduleID, fn: fn}
	h.modWSMu.Unlock()
}

// UnregisterModuleWSHandlers removes all WebSocket event bindings registered by moduleID.
func (h *Hub) UnregisterModuleWSHandlers(moduleID string) {
	h.modWSMu.Lock()
	for ev, b := range h.modWSHandlers {
		if b.moduleID == moduleID {
			delete(h.modWSHandlers, ev)
		}
	}
	h.modWSMu.Unlock()
}

func (h *Hub) dispatchModuleWSEvent(c *Client, eventType string, payload json.RawMessage) bool {
	h.modWSMu.RLock()
	binding, ok := h.modWSHandlers[eventType]
	h.modWSMu.RUnlock()
	if !ok || binding.fn == nil {
		return false
	}
	if !h.isModuleEnabled(binding.moduleID) {
		return true
	}
	binding.fn(h, c, eventType, payload)
	return true
}

func (h *Hub) StartPushWorkers(parent context.Context) {
	if parent == nil {
		parent = context.Background()
	}
	h.pushWorkersOnce.Do(func() {
		ctx, cancel := context.WithCancel(parent)
		h.mu.Lock()
		h.pushCtx = ctx
		h.pushCancel = cancel
		h.mu.Unlock()

		for i := 0; i < pushWorkerCount; i++ {
			h.pushWorkers.Add(1)
			go func() {
				defer h.pushWorkers.Done()
				for {
					select {
					case <-ctx.Done():
						return
					case job := <-h.pushQueue:
						if job != nil && ctx.Err() == nil {
							job(ctx)
						}
					}
				}
			}()
		}
	})
}

func (h *Hub) StopPushWorkers() {
	h.mu.RLock()
	cancel := h.pushCancel
	h.mu.RUnlock()
	if cancel != nil {
		cancel()
	}
	h.pushWorkers.Wait()
}

func (h *Hub) enqueuePushJob(job pushJob) bool {
	h.mu.RLock()
	ctx := h.pushCtx
	h.mu.RUnlock()
	if ctx == nil || ctx.Err() != nil {
		return false
	}
	select {
	case <-ctx.Done():
		return false
	case h.pushQueue <- job:
		return true
	default:
		return false
	}
}

func (h *Hub) enqueueOfflineNotification(kind string, job pushJob) {
	h.mu.RLock()
	enabled := h.push != nil
	h.mu.RUnlock()
	if !enabled {
		return
	}
	if !h.enqueuePushJob(job) {
		h.log.Warn("push notification dropped because queue is unavailable or full", "kind", kind)
	}
}

func (h *Hub) enqueueFCMSend(ps PushSender, token, title, body, kind string) bool {
	return h.enqueuePushJob(func(parent context.Context) {
		ctx, cancel := context.WithTimeout(parent, pushSendTimeout)
		defer cancel()
		if err := ps.Send(ctx, token, title, body, kind); err != nil {
			if parent.Err() != nil {
				return
			}
			h.log.Warn("fcm push failed", "kind", kind, "err", err)
			if strings.Contains(err.Error(), "UNREGISTERED") || strings.Contains(err.Error(), "HTTP 404") {
				if h.store != nil {
					if err := h.store.DeletePushTokenByFCM(token); err != nil {
						h.log.Warn("delete unregistered FCM token failed", "err", err)
					}
				}
			}
		}
	})
}

func (h *Hub) snapshotClients() []*Client {
	h.mu.RLock()
	clients := make([]*Client, 0, len(h.clients))
	for _, client := range h.clients {
		clients = append(clients, client)
	}
	h.mu.RUnlock()
	return clients
}

func (h *Hub) IsUserOnline(userID string) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for _, c := range h.clients {
		if c.UserID == userID && !c.isMCPClient() {
			return true
		}
	}
	return false
}

func (h *Hub) UserPlatforms(userID string) []string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	var hasDesktop, hasMobile bool
	for _, c := range h.clients {
		if c.UserID != userID || c.isMCPClient() {
			continue
		}
		if c.IsMobile {
			hasMobile = true
		} else {
			hasDesktop = true
		}
	}
	out := make([]string, 0, 2)
	if hasDesktop {
		out = append(out, "desktop")
	}
	if hasMobile {
		out = append(out, "mobile")
	}
	return out
}

func (h *Hub) queuePendingSignal(toUserID, callID string, payload map[string]any) bool {
	return h.queuePendingSignalAt(toUserID, callID, payload, time.Now())
}

func (h *Hub) queuePendingSignalAt(toUserID, callID string, payload map[string]any, now time.Time) bool {
	if toUserID == "" || callID == "" || payload == nil {
		return false
	}
	raw, err := json.Marshal(payload)
	if err != nil || len(raw) == 0 || len(raw) > maxPendingSignalPayload {
		return false
	}
	seq, _ := payload["seq"].(int64)
	senderDeviceID, _ := payload["from_device_id"].(string)

	h.mu.Lock()
	defer h.mu.Unlock()
	if h.pendingSignals == nil {
		h.pendingSignals = make(map[string][]pendingSignal)
	}
	h.prunePendingSignalsLocked(now)

	list := h.pendingSignals[toUserID]
	for _, existing := range list {
		if existing.CallID == callID && existing.SenderDeviceID == senderDeviceID && existing.Seq == seq {
			return false
		}
	}
	if len(list) >= maxPendingSignalsPerUser ||
		h.pendingSignalCount >= maxPendingSignalsTotal ||
		h.pendingSignalBytes+len(raw) > maxPendingSignalBytes {
		return false
	}

	h.pendingSignals[toUserID] = append(list, pendingSignal{
		CallID:         callID,
		SenderDeviceID: senderDeviceID,
		Seq:            seq,
		Payload:        payload,
		PayloadBytes:   len(raw),
		ExpiresAt:      now.Add(pendingSignalTTL),
	})
	h.pendingSignalCount++
	h.pendingSignalBytes += len(raw)
	return true
}

func (h *Hub) prunePendingSignalsLocked(now time.Time) {
	for userID, list := range h.pendingSignals {
		kept := list[:0]
		for _, ps := range list {
			if ps.ExpiresAt.After(now) {
				kept = append(kept, ps)
				continue
			}
			h.pendingSignalCount--
			h.pendingSignalBytes -= ps.PayloadBytes
		}
		if len(kept) == 0 {
			delete(h.pendingSignals, userID)
		} else {
			h.pendingSignals[userID] = kept
		}
	}
	if h.pendingSignalCount < 0 {
		h.pendingSignalCount = 0
	}
	if h.pendingSignalBytes < 0 {
		h.pendingSignalBytes = 0
	}
}

func (h *Hub) cancelPendingSignal(toUserID, callID, senderDeviceID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	list := h.pendingSignals[toUserID]
	if len(list) == 0 {
		return
	}
	kept := list[:0]
	for _, ps := range list {
		if ps.CallID != callID || ps.SenderDeviceID != senderDeviceID {
			kept = append(kept, ps)
			continue
		}
		h.pendingSignalCount--
		h.pendingSignalBytes -= ps.PayloadBytes
	}
	if len(kept) == 0 {
		delete(h.pendingSignals, toUserID)
	} else {
		h.pendingSignals[toUserID] = kept
	}
}

func (h *Hub) deliverPendingSignals(c *Client) {
	now := time.Now()
	h.mu.Lock()
	list := h.pendingSignals[c.UserID]
	delete(h.pendingSignals, c.UserID)
	for _, ps := range list {
		h.pendingSignalCount--
		h.pendingSignalBytes -= ps.PayloadBytes
	}
	if h.pendingSignalCount < 0 {
		h.pendingSignalCount = 0
	}
	if h.pendingSignalBytes < 0 {
		h.pendingSignalBytes = 0
	}
	h.mu.Unlock()
	for _, ps := range list {
		if ps.ExpiresAt.Before(now) {
			continue
		}
		raw, _ := json.Marshal(ps.Payload)
		h.sendRaw(c, Envelope{
			Type:    "signal",
			TS:      now.Unix(),
			Payload: raw,
		})
	}
}

func (h *Hub) IsUserActive(userID string) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for _, c := range h.clients {
		if c.UserID == userID && c.Active {
			return true
		}
	}
	return false
}

func (h *Hub) notifyOfflineMessage(ctx context.Context, senderUserID, channelID string, silent bool) {
	if silent {
		return
	}
	if ctx.Err() != nil {
		return
	}
	h.mu.RLock()
	ps := h.push
	h.mu.RUnlock()
	if ps == nil {
		return
	}
	if h.store == nil {
		return
	}
	allowed, err := h.store.GetChannelAllowedUsers(channelID)
	if err != nil {
		// Never turn a failed or malformed ACL lookup into a room-wide push.
		h.log.Warn("offline message push suppressed because channel ACL could not be loaded", "channel_id", channelID, "err", err)
		return
	}
	allowedSet := make(map[string]struct{}, len(allowed))
	for _, uid := range allowed {
		allowedSet[uid] = struct{}{}
	}
	senderName := senderUserID
	if u, err := h.store.GetUserByID(senderUserID); err == nil && u.Username != "" {
		senderName = u.Username
	}
	tokens, err := h.store.ListPushTokens()
	if err != nil {
		return
	}
	seenTokens := make(map[string]bool)
	dropped := 0
	for _, pt := range tokens {
		if ctx.Err() != nil {
			return
		}
		if pt.UserID == senderUserID || h.IsUserActive(pt.UserID) {
			continue
		}
		if len(allowedSet) > 0 {
			if _, ok := allowedSet[pt.UserID]; !ok {
				user, userErr := h.store.GetUserByID(pt.UserID)
				if userErr != nil || user.Role != "admin" {
					continue
				}
			}
		}
		if h.store.GetUserPresenceStatus(pt.UserID) == "dnd" {
			continue
		}
		if pt.FCMToken == "" || seenTokens[pt.FCMToken] {
			continue
		}
		seenTokens[pt.FCMToken] = true
		if !h.enqueueFCMSend(ps, pt.FCMToken, "HyperCord — Новое сообщение", "От "+senderName+" (#"+channelID+")", "message") {
			dropped++
		}
	}
	if dropped > 0 {
		h.log.Warn("fcm message pushes dropped because queue is full", "count", dropped)
	}
}

func (h *Hub) claimOfflineCallNotification(key, recipientUserID string, now time.Time) bool {
	h.mu.Lock()
	defer h.mu.Unlock()

	if h.notifiedCalls == nil {
		h.notifiedCalls = make(map[string]int64)
	}
	if h.lastCallNotification == nil {
		h.lastCallNotification = make(map[string]int64)
	}
	if h.notifiedCallsPrunedAt == 0 || now.Sub(time.Unix(h.notifiedCallsPrunedAt, 0)) >= notifiedCallPruneEvery || len(h.notifiedCalls) >= maxNotifiedCallEntries {
		cutoff := now.Add(-notifiedCallTTL).Unix()
		for existingKey, createdAt := range h.notifiedCalls {
			if createdAt <= cutoff {
				delete(h.notifiedCalls, existingKey)
			}
		}
		for recipient, createdAt := range h.lastCallNotification {
			if createdAt <= cutoff {
				delete(h.lastCallNotification, recipient)
			}
		}
		h.notifiedCallsPrunedAt = now.Unix()
	}
	if _, seen := h.notifiedCalls[key]; seen {
		return false
	}
	if len(h.notifiedCalls) >= maxNotifiedCallEntries {
		return false
	}
	if last := h.lastCallNotification[recipientUserID]; last != 0 && now.Sub(time.Unix(last, 0)) < minOfflineCallInterval {
		return false
	}
	h.notifiedCalls[key] = now.Unix()
	h.lastCallNotification[recipientUserID] = now.Unix()
	return true
}

func (h *Hub) isUserLiveOnline(userID string) bool {
	cutoff := time.Now().Add(-35 * time.Second).Unix()
	h.mu.RLock()
	defer h.mu.RUnlock()
	for _, c := range h.clients {
		if c.UserID == userID && !c.isMCPClient() && c.lastPong.Load() >= cutoff {
			return true
		}
	}
	return false
}

func (h *Hub) notifyOfflineCall(ctx context.Context, fromUserID, toUserID, callID string) {
	if toUserID == "" || callID == "" || h.isUserLiveOnline(toUserID) {
		return
	}
	// Strict DND: never send offline FCM call push notifications while recipient is in "dnd" status.
	if h.store != nil && h.store.GetUserPresenceStatus(toUserID) == "dnd" {
		return
	}
	if ctx.Err() != nil {
		return
	}
	h.mu.RLock()
	ps := h.push
	h.mu.RUnlock()
	if ps == nil {
		return
	}
	key := callID + ":" + toUserID
	if !h.claimOfflineCallNotification(key, toUserID, time.Now()) {
		return
	}

	callerName := fromUserID
	if u, err := h.store.GetUserByID(fromUserID); err == nil && u.Username != "" {
		callerName = u.Username
	}
	tokens, err := h.store.ListPushTokens()
	if err != nil {
		return
	}
	seenTokens := make(map[string]bool)
	dropped := 0
	for _, pt := range tokens {
		if ctx.Err() != nil {
			return
		}
		if pt.UserID != toUserID || pt.FCMToken == "" || seenTokens[pt.FCMToken] {
			continue
		}
		seenTokens[pt.FCMToken] = true
		if !h.enqueueFCMSend(ps, pt.FCMToken, "Входящий звонок HyperCord", "Пользователь "+callerName+" звонит вам", "call") {
			dropped++
		}
	}
	if dropped > 0 {
		h.log.Warn("fcm call pushes dropped because queue is full", "count", dropped)
	}
}

func (h *Hub) HandleWS(w http.ResponseWriter, r *http.Request, userID, deviceID, role string) {
	h.HandleWSWithOptions(w, r, userID, deviceID, role, ClientOptions{})
}

func (h *Hub) HandleWSWithOptions(w http.ResponseWriter, r *http.Request, userID, deviceID, role string, opts ClientOptions) {
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		h.log.Warn("ws accept failed", "err", err)
		return
	}
	conn.SetReadLimit(512 * 1024)

	var allowedChans map[string]struct{}
	if len(opts.AllowedChannels) > 0 {
		allowedChans = make(map[string]struct{}, len(opts.AllowedChannels))
		for _, ch := range opts.AllowedChannels {
			ch = strings.TrimSpace(ch)
			if ch != "" {
				allowedChans[ch] = struct{}{}
			}
		}
	}
	var scopeSet map[string]struct{}
	if opts.MCPKeyID != "" {
		scopeSet = make(map[string]struct{}, len(opts.Scopes))
		for _, s := range opts.Scopes {
			s = strings.TrimSpace(s)
			if s != "" {
				scopeSet[s] = struct{}{}
			}
		}
	}

	c := &Client{
		UserID:          userID,
		DeviceID:        deviceID,
		Role:            role,
		IsMobile:        isMobileUA(r.Header.Get("User-Agent")),
		Active:          opts.MCPKeyID == "",
		MCPKeyID:        opts.MCPKeyID,
		AllowedChannels: allowedChans,
		Scopes:          scopeSet,
		Conn:            conn,
		Send:            make(chan []byte, 64),
	}
	c.lastPong.Store(time.Now().Unix())

	if !h.register(c) {
		_ = conn.Close(websocket.StatusPolicyViolation, "mcp disabled")
		return
	}
	defer h.unregister(c)

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	go h.writeLoop(ctx, c)
	if c.allowsOutboundEvent("presence.snapshot") {
		h.sendPresenceSnapshot(c)
	}
	if !c.isMCPClient() {
		h.sendVoiceSnapshot(c)
		h.deliverPendingSignals(c)
	}
	h.readLoop(ctx, c)
}

func (h *Hub) markUserActive(userID string) {
	if h.store.GetUserPresenceStatus(userID) == "idle" {
		_ = h.store.SetUserPresenceStatus(userID, "online")
		h.BroadcastEvent("presence.status", map[string]any{
			"user_id": userID,
			"status":  "online",
		}, "")
	}
}

func (h *Hub) hasOtherActiveClient(userID, excludeDeviceID string) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for _, cl := range h.clients {
		if cl.UserID == userID && cl.DeviceID != excludeDeviceID && cl.Active {
			return true
		}
	}
	return false
}

func (h *Hub) register(c *Client) bool {
	h.mu.Lock()
	if c.isMCPClient() && h.moduleEnabled != nil && !h.moduleEnabled("builtin.mcp") {
		h.mu.Unlock()
		return false
	}
	if old, ok := h.clients[c.DeviceID]; ok {
		old.closeSend()
		_ = old.Conn.Close(websocket.StatusNormalClosure, "replaced")
	}
	h.clients[c.DeviceID] = c
	h.mu.Unlock()

	if !c.isMCPClient() {
		h.markUserActive(c.UserID)
		h.broadcastPresence(c.UserID, c.DeviceID, true)
	}
	return true
}

func (h *Hub) unregister(c *Client) {
	wasCurrent := false
	h.mu.Lock()
	if cur, ok := h.clients[c.DeviceID]; ok && cur == c {
		delete(h.clients, c.DeviceID)
		c.closeSend()
		wasCurrent = true
	}
	h.mu.Unlock()
	if c.Conn != nil {
		_ = c.Conn.Close(websocket.StatusNormalClosure, "bye")
	}
	if !wasCurrent {
		// Replaced by a newer WS connection for the same device; never tear down its active SFU/voice session!
		return
	}
	if h.sfu != nil {
		h.sfu.RemoveDevice(c.DeviceID)
	}
	h.removeDeviceFromVoice(c.DeviceID)
	if !c.isMCPClient() {
		h.broadcastPresence(c.UserID, c.DeviceID, false)
	}
}

func (h *Hub) OnlineDeviceIDs() []string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := make([]string, 0, len(h.clients))
	for id := range h.clients {
		out = append(out, id)
	}
	return out
}

func (h *Hub) DisconnectUser(userID string) {
	h.mu.Lock()
	var toClose []*Client
	for _, c := range h.clients {
		if c.UserID == userID {
			toClose = append(toClose, c)
		}
	}
	h.mu.Unlock()
	for _, c := range toClose {
		_ = c.Conn.Close(websocket.StatusPolicyViolation, "disabled")
	}
}

func (h *Hub) DisconnectDevice(deviceID string) {
	h.mu.RLock()
	c, ok := h.clients[deviceID]
	h.mu.RUnlock()
	if ok {
		_ = c.Conn.Close(websocket.StatusPolicyViolation, "revoked")
	}
}

// DisconnectAllMCPClients closes every live WebSocket session authenticated via an MCP/bot key.
func (h *Hub) DisconnectAllMCPClients() {
	h.mu.Lock()
	var toClose []*Client
	for _, c := range h.clients {
		if c.isMCPClient() {
			toClose = append(toClose, c)
		}
	}
	h.mu.Unlock()
	for _, c := range toClose {
		_ = c.Conn.Close(websocket.StatusPolicyViolation, "mcp disabled")
	}
}

// liveClientRole resolves the user's current role and active status from SQLite
// so demoted or disabled users cannot exercise stale WebSocket handshake privileges.
func (h *Hub) liveClientRole(c *Client) (string, bool) {
	role, _, active := h.liveClientAccess(c)
	return role, active
}

// liveClientAccess resolves the user's current role, granular permissions, and active status live from SQLite.
func (h *Hub) liveClientAccess(c *Client) (string, store.UserPermissions, bool) {
	if c == nil {
		return "", store.UserPermissions{}, false
	}
	if h.store == nil {
		return c.Role, store.DefaultUserPermissions(c.Role), true
	}
	u, err := h.store.GetUserByID(c.UserID)
	if err == nil {
		if u.Disabled {
			return "", store.UserPermissions{}, false
		}
		return u.Role, u.Permissions, true
	}
	if errors.Is(err, store.ErrNotFound) {
		return c.Role, store.DefaultUserPermissions(c.Role), true
	}
	return "", store.UserPermissions{}, false
}

func (h *Hub) BroadcastEvent(eventType string, payload any, excludeDeviceID string) {
	rawPayload, _ := json.Marshal(payload)
	env := Envelope{
		Type:    eventType,
		ID:      uuid.NewString(),
		TS:      time.Now().Unix(),
		Payload: rawPayload,
	}
	b, _ := json.Marshal(env)

	for _, c := range h.snapshotClients() {
		if c.DeviceID == excludeDeviceID {
			continue
		}
		if !c.allowsOutboundEvent(eventType) {
			continue
		}
		sent, open := c.trySend(b)
		if !sent && open {
			h.log.Warn("ws send buffer full", "device_id", c.DeviceID)
		}
	}
}

// BroadcastAdminEvent sends operational events only to authenticated admin
// sessions. Events that prompt privileged actions must not be exposed to members.
func (h *Hub) BroadcastAdminEvent(eventType string, payload any, excludeDeviceID string) {
	rawPayload, err := json.Marshal(payload)
	if err != nil {
		h.log.Warn("admin event serialization failed", "event", eventType, "err", err)
		return
	}
	env := Envelope{Type: eventType, ID: uuid.NewString(), TS: time.Now().Unix(), Payload: rawPayload}
	b, err := json.Marshal(env)
	if err != nil {
		h.log.Warn("admin envelope serialization failed", "event", eventType, "err", err)
		return
	}
	for _, client := range h.snapshotClients() {
		if client.DeviceID == excludeDeviceID || !client.allowsOutboundEvent(eventType) {
			continue
		}
		liveRole, active := h.liveClientRole(client)
		if !active || liveRole != "admin" {
			continue
		}
		sent, open := client.trySend(b)
		if !sent && open {
			h.log.Warn("ws admin send buffer full", "device_id", client.DeviceID, "event", eventType)
		}
	}
}

// BroadcastChannelEvent delivers channel-scoped data only to devices whose
// authenticated user is currently authorized for the channel. Missing or
// malformed ACL state fails closed; it is never interpreted as a public channel.
func (h *Hub) BroadcastChannelEvent(channelID, eventType string, payload any, excludeDeviceID string) bool {
	if h.store == nil || channelID == "" || len(channelID) > 128 {
		return false
	}
	allowedUsers, err := h.store.GetChannelAllowedUsers(channelID)
	if err != nil {
		h.log.Warn("channel event suppressed because access policy could not be loaded", "channel_id", channelID, "event", eventType, "err", err)
		return false
	}
	allowed := make(map[string]struct{}, len(allowedUsers))
	for _, userID := range allowedUsers {
		allowed[userID] = struct{}{}
	}
	rawPayload, err := json.Marshal(payload)
	if err != nil {
		h.log.Warn("channel event serialization failed", "channel_id", channelID, "event", eventType, "err", err)
		return false
	}
	env := Envelope{Type: eventType, ID: uuid.NewString(), TS: time.Now().Unix(), Payload: rawPayload}
	b, err := json.Marshal(env)
	if err != nil {
		h.log.Warn("channel envelope serialization failed", "channel_id", channelID, "event", eventType, "err", err)
		return false
	}
	isDM := false
	if ch, chErr := h.store.GetChannel(channelID); chErr == nil && ch.Kind == "dm" {
		isDM = true
	}
	for _, client := range h.snapshotClients() {
		if client.DeviceID == excludeDeviceID {
			continue
		}
		if !client.allowsOutboundEvent(eventType) || !client.allowsChannel(channelID) {
			continue
		}
		liveRole, active := h.liveClientRole(client)
		if !active {
			continue
		}
		if (isDM || liveRole != "admin") && len(allowed) > 0 {
			if _, ok := allowed[client.UserID]; !ok {
				continue
			}
		}
		sent, open := client.trySend(b)
		if !sent && open {
			h.log.Warn("ws channel send buffer full", "device_id", client.DeviceID, "channel_id", channelID, "event", eventType)
		}
	}
	return true
}

var sharedMediaYouTubeHosts = map[string]struct{}{
	"youtube.com": {}, "www.youtube.com": {}, "m.youtube.com": {},
	"music.youtube.com": {}, "youtube-nocookie.com": {},
	"www.youtube-nocookie.com": {},
}

var sharedMediaAudioExtensions = map[string]struct{}{
	".mp3": {}, ".m4a": {}, ".aac": {}, ".ogg": {},
	".opus": {}, ".wav": {}, ".flac": {}, ".webm": {},
}

func unsafeSharedMediaHost(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "" || host == "localhost" ||
		strings.HasSuffix(host, ".localhost") ||
		strings.HasSuffix(host, ".local") ||
		strings.HasSuffix(host, ".lan") ||
		strings.HasSuffix(host, ".internal") ||
		strings.HasSuffix(host, ".home") ||
		host == "home.arpa" || strings.HasSuffix(host, ".home.arpa") {
		return true
	}
	if net.ParseIP(host) != nil || strings.HasPrefix(host, "0x") {
		return true
	}
	return strings.Trim(host, "0123456789.") == ""
}

func validYouTubeVideoID(id string) bool {
	if len(id) != 11 {
		return false
	}
	for _, ch := range id {
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') ||
			(ch >= '0' && ch <= '9') || ch == '_' || ch == '-' {
			continue
		}
		return false
	}
	return true
}

func allowedSharedMediaURL(u *url.URL) bool {
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if unsafeSharedMediaHost(host) {
		return false
	}
	if host == "youtu.be" {
		parts := strings.Split(strings.Trim(u.Path, "/"), "/")
		return len(parts) > 0 && validYouTubeVideoID(parts[0])
	}
	if _, ok := sharedMediaYouTubeHosts[host]; ok {
		videoID := u.Query().Get("v")
		if videoID == "" {
			parts := strings.Split(strings.Trim(u.Path, "/"), "/")
			if len(parts) == 2 && (parts[0] == "shorts" || parts[0] == "embed" || parts[0] == "live") {
				videoID = parts[1]
			}
		}
		return validYouTubeVideoID(videoID)
	}
	_, ok := sharedMediaAudioExtensions[strings.ToLower(path.Ext(u.Path))]
	return ok
}

func validInternalSharedMediaID(mediaID string) bool {
	ext := strings.ToLower(path.Ext(mediaID))
	switch ext {
	case ".mp3", ".ogg", ".wav", ".m4a", ".aac", ".opus", ".flac", ".mp4", ".webm":
	default:
		return false
	}
	base := strings.TrimSuffix(mediaID, ext)
	parsed, err := uuid.Parse(base)
	return err == nil && parsed.String() == base
}

func (h *Hub) canShareInternalMedia(rawURL, channelID string) bool {
	if h.store == nil || channelID == "" || len(rawURL) > 128 {
		return false
	}
	parsed, err := url.ParseRequestURI(rawURL)
	if err != nil || parsed.Path != rawURL || parsed.RawQuery != "" || parsed.Fragment != "" {
		return false
	}
	const prefix = "/api/media/"
	if !strings.HasPrefix(parsed.Path, prefix) {
		return false
	}
	mediaID := strings.TrimPrefix(parsed.Path, prefix)
	if mediaID == "" || strings.ContainsAny(mediaID, "/\\") || strings.Contains(mediaID, "..") ||
		!validInternalSharedMediaID(mediaID) {
		return false
	}
	media, err := h.store.GetSharedMedia(mediaID)
	return err == nil && media.ChannelID == channelID && media.ExpiresAt > time.Now().Unix()
}

const maxSharedMediaQueueItems = 64

func (h *Hub) canShareMediaURL(rawURL, channelID string) bool {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" || len(rawURL) > 2048 {
		return false
	}
	if strings.HasPrefix(rawURL, "/api/media/") {
		return h.canShareInternalMedia(rawURL, channelID)
	}
	parsedURL, err := url.ParseRequestURI(rawURL)
	return err == nil && parsedURL.Scheme == "https" && parsedURL.Host != "" &&
		parsedURL.User == nil && allowedSharedMediaURL(parsedURL)
}

func (h *Hub) canAccessChannel(client *Client, channelID string) bool {
	if h.store == nil || client == nil || channelID == "" || len(channelID) > 128 {
		return false
	}
	if !client.allowsChannel(channelID) {
		return false
	}
	liveRole, active := h.liveClientRole(client)
	if !active {
		return false
	}
	allowed, err := h.store.CanUserAccessChannel(channelID, client.UserID, liveRole)
	if err != nil {
		h.log.Warn("channel access check failed closed", "user_id", client.UserID, "channel_id", channelID, "err", err)
		return false
	}
	return allowed
}

func (h *Hub) SendToUser(userID string, eventType string, payload any, excludeDeviceID string) {
	rawPayload, _ := json.Marshal(payload)
	env := Envelope{
		Type:    eventType,
		ID:      uuid.NewString(),
		TS:      time.Now().Unix(),
		Payload: rawPayload,
	}
	b, _ := json.Marshal(env)

	clients := h.snapshotClients()
	desktopOnly := false
	if eventType == "signal" {
		for _, c := range clients {
			if c.UserID == userID && c.DeviceID != excludeDeviceID && !c.isMCPClient() && !c.IsMobile {
				desktopOnly = true
				break
			}
		}
	}
	for _, c := range clients {
		if c.UserID == userID && c.DeviceID != excludeDeviceID && !c.isMCPClient() {
			if desktopOnly && c.IsMobile {
				continue
			}
			c.trySend(b)
		}
	}
}

func (h *Hub) SendToDevice(deviceID string, eventType string, payload any) {
	rawPayload, _ := json.Marshal(payload)
	env := Envelope{
		Type:    eventType,
		ID:      uuid.NewString(),
		TS:      time.Now().Unix(),
		Payload: rawPayload,
	}
	b, _ := json.Marshal(env)

	h.mu.RLock()
	defer h.mu.RUnlock()
	c, ok := h.clients[deviceID]
	if !ok {
		return
	}
	select {
	case c.Send <- b:
	default:
	}
}

func (h *Hub) sendRaw(c *Client, env Envelope) {
	b, _ := json.Marshal(env)
	h.mu.RLock()
	defer h.mu.RUnlock()
	if current, ok := h.clients[c.DeviceID]; !ok || current != c {
		return
	}
	select {
	case c.Send <- b:
	default:
	}
}

func (h *Hub) writeLoop(ctx context.Context, c *Client) {
	ticker := time.NewTicker(wsPingInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case msg, ok := <-c.Send:
			if !ok {
				return
			}
			wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			err := c.Conn.Write(wctx, websocket.MessageText, msg)
			cancel()
			if err != nil {
				return
			}
		case <-ticker.C:
			lastPong := time.Unix(c.lastPong.Load(), 0)
			if time.Since(lastPong) > wsPongTimeout {
				_ = c.Conn.Close(websocket.StatusGoingAway, "heartbeat timeout")
				return
			}
			ping, _ := json.Marshal(Envelope{Type: "ping", TS: time.Now().Unix()})
			wctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			err := c.Conn.Write(wctx, websocket.MessageText, ping)
			cancel()
			if err != nil {
				return
			}
		}
	}
}

func (h *Hub) readLoop(ctx context.Context, c *Client) {
	for {
		_, data, err := c.Conn.Read(ctx)
		if err != nil {
			return
		}
		var env Envelope
		if err := json.Unmarshal(data, &env); err != nil {
			// Malformed frames still consume the regular budget; otherwise an
			// authenticated peer can bypass rate limiting with invalid JSON.
			if !c.allowInbound(time.Now()) {
				_ = c.Conn.Close(websocket.StatusPolicyViolation, "message rate limit exceeded")
				return
			}
			continue
		}
		if env.Type == "wb.cursor" || env.Type == "typing" {
			// Ephemeral traffic is dropped when over budget, without consuming
			// the control-message budget or disconnecting the WebSocket.
			if c.allowEphemeralInbound(time.Now()) {
				h.handleMessage(c, env)
			}
			continue
		}
		if !c.allowInbound(time.Now()) {
			_ = c.Conn.Close(websocket.StatusPolicyViolation, "message rate limit exceeded")
			return
		}
		h.handleMessage(c, env)
	}
}

func (h *Hub) handleMessage(c *Client, env Envelope) {
	if !c.allowsInboundType(env.Type) {
		if env.ID != "" && env.Type == "msg.send" {
			h.sendRaw(c, Envelope{Type: "msg.rejected", ID: env.ID, TS: time.Now().Unix(), Payload: json.RawMessage(`{"reason":"forbidden"}`)})
		}
		return
	}
	switch env.Type {
	case "ping":
		h.sendRaw(c, Envelope{Type: "pong", ID: env.ID, TS: time.Now().Unix()})
	case "pong":
		c.lastPong.Store(time.Now().Unix())
		return

	case "msg.send":
		var p struct {
			MessageID  string `json:"message_id"`
			ChannelID  string `json:"channel_id"`
			KeyEpoch   int    `json:"key_epoch"`
			Ciphertext string `json:"ciphertext"`
			Nonce      string `json:"nonce"`
			ExpiresAt  *int64 `json:"expires_at,omitempty"`
			Silent     bool   `json:"silent,omitempty"`
			HasFile    bool   `json:"has_file,omitempty"`
			IsSystem   bool   `json:"is_system,omitempty"`
			SystemType string `json:"system_type,omitempty"`
		}
		requestID := env.ID
		if !validWSID(requestID) {
			requestID = ""
		}
		if err := json.Unmarshal(env.Payload, &p); err != nil || !validWSID(p.MessageID) || (requestID != "" && requestID != p.MessageID) || p.Ciphertext == "" || len(p.Ciphertext) > 256*1024 || p.Nonce == "" || len(p.Nonce) > 128 || len(p.ChannelID) > 128 {
			if requestID != "" {
				h.sendRaw(c, Envelope{Type: "msg.rejected", ID: requestID, TS: time.Now().Unix(), Payload: json.RawMessage(`{"reason":"invalid_message"}`)})
			}
			return
		}
		if p.ChannelID == "" {
			p.ChannelID = "general"
		}
		if !c.allowsChannel(p.ChannelID) {
			if requestID != "" {
				h.sendRaw(c, Envelope{Type: "msg.rejected", ID: requestID, TS: time.Now().Unix(), Payload: json.RawMessage(`{"reason":"forbidden"}`)})
			}
			return
		}
		now := time.Now().Unix()
		liveRole, _, active := h.liveClientAccess(c)
		if !active {
			if requestID != "" {
				h.sendRaw(c, Envelope{Type: "msg.rejected", ID: requestID, TS: time.Now().Unix(), Payload: json.RawMessage(`{"reason":"forbidden"}`)})
			}
			return
		}
		var (
			seq      int64
			inserted bool
			err      error
			msg      store.Message
		)
		if p.IsSystem {
			if c.isMCPClient() || p.SystemType != "call_ended" || p.HasFile || p.ExpiresAt != nil {
				if requestID != "" {
					h.sendRaw(c, Envelope{Type: "msg.rejected", ID: requestID, TS: time.Now().Unix(), Payload: json.RawMessage(`{"reason":"invalid_system_message"}`)})
				}
				return
			}
			msg = store.Message{
				MessageID:      p.MessageID,
				ChannelID:      p.ChannelID,
				SenderUserID:   "",
				SenderDeviceID: c.DeviceID,
				KeyEpoch:       p.KeyEpoch,
				Ciphertext:     p.Ciphertext,
				Nonce:          p.Nonce,
				CreatedAt:      now,
				IsSystem:       true,
				SystemType:     p.SystemType,
			}
			seq, inserted, err = h.store.InsertSystemMessageForUser(c.UserID, liveRole, msg)
		} else {
			msg = store.Message{
				MessageID:      p.MessageID,
				ChannelID:      p.ChannelID,
				SenderUserID:   c.UserID,
				SenderDeviceID: c.DeviceID,
				KeyEpoch:       p.KeyEpoch,
				Ciphertext:     p.Ciphertext,
				Nonce:          p.Nonce,
				CreatedAt:      now,
				HasFile:        p.HasFile,
				ExpiresAt:      p.ExpiresAt,
			}
			seq, inserted, err = h.store.InsertMessageForUser(msg, liveRole)
		}
		if err != nil {
			h.log.Warn("insert message failed", "err", err)
			if requestID != "" {
				reason := "storage_error"
				eventType := "msg.uncertain"
				switch {
				case errors.Is(err, store.ErrConflict):
					reason = "message_id_conflict"
					eventType = "msg.rejected"
				case errors.Is(err, store.ErrChannelAccessDenied),
					errors.Is(err, store.ErrNotFound),
					errors.Is(err, store.ErrInvalidChannelAccessList):
					reason = "channel_unavailable"
					eventType = "msg.rejected"
				}
				payload, _ := json.Marshal(map[string]string{"reason": reason})
				h.sendRaw(c, Envelope{Type: eventType, ID: requestID, TS: time.Now().Unix(), Payload: payload})
			}
			return
		}
		msg.Seq = seq
		h.markUserActive(c.UserID)
		if inserted {
			newPayload := map[string]any{
				"seq":              msg.Seq,
				"message_id":       msg.MessageID,
				"channel_id":       msg.ChannelID,
				"sender_user_id":   msg.SenderUserID,
				"sender_device_id": msg.SenderDeviceID,
				"key_epoch":        msg.KeyEpoch,
				"ciphertext":       msg.Ciphertext,
				"nonce":            msg.Nonce,
				"created_at":       msg.CreatedAt,
				"expires_at":       msg.ExpiresAt,
				"silent":           p.Silent,
			}
			if msg.IsSystem {
				newPayload["is_system"] = true
				newPayload["system_type"] = msg.SystemType
			}
			h.BroadcastChannelEvent(msg.ChannelID, "msg.new", newPayload, "")
			if !msg.IsSystem {
				h.enqueueOfflineNotification("message", func(ctx context.Context) {
					h.notifyOfflineMessage(ctx, c.UserID, msg.ChannelID, p.Silent)
				})
			}
		}
		if requestID != "" {
			ackPayload, _ := json.Marshal(map[string]any{"message_id": p.MessageID, "seq": seq})
			h.sendRaw(c, Envelope{Type: "msg.accepted", ID: requestID, TS: time.Now().Unix(), Payload: ackPayload})
		}

	case "msg.pin":
		var p struct {
			MessageID string `json:"message_id"`
			Pinned    bool   `json:"pinned"`
		}
		if err := json.Unmarshal(env.Payload, &p); err != nil || !validWSID(p.MessageID) {
			return
		}
		channelID, err := h.store.GetMessageChannelID(p.MessageID)
		if err != nil || !c.allowsChannel(channelID) {
			return
		}
		liveRole, perms, active := h.liveClientAccess(c)
		if !active || !perms.CanPinMessages {
			return
		}
		if err := h.store.PinMessageForUser(p.MessageID, c.UserID, liveRole, p.Pinned); err != nil {
			return
		}
		h.BroadcastChannelEvent(channelID, "msg.pin", map[string]any{
			"message_id": p.MessageID,
			"pinned":     p.Pinned,
		}, "")

	case "msg.react":
		var p struct {
			MessageID string `json:"message_id"`
			Emoji     string `json:"emoji"`
		}
		if err := json.Unmarshal(env.Payload, &p); err != nil || !validWSID(p.MessageID) || p.Emoji == "" || len(p.Emoji) > 32 {
			return
		}
		channelID, err := h.store.GetMessageChannelID(p.MessageID)
		if err != nil || !c.allowsChannel(channelID) {
			return
		}
		liveRole, active := h.liveClientRole(c)
		if !active {
			return
		}
		activeReact, err := h.store.ToggleReactionForUser(p.MessageID, c.UserID, liveRole, p.Emoji)
		if err != nil {
			return
		}
		h.BroadcastChannelEvent(channelID, "msg.react", map[string]any{
			"message_id": p.MessageID,
			"user_id":    c.UserID,
			"emoji":      p.Emoji,
			"active":     activeReact,
		}, "")

	case "msg.todo.toggle":
		var p struct {
			MessageID string `json:"message_id"`
			ItemIdx   int    `json:"item_idx"`
			Done      bool   `json:"done"`
		}
		if err := json.Unmarshal(env.Payload, &p); err != nil || !validWSID(p.MessageID) || p.ItemIdx < 0 || p.ItemIdx > 1000 {
			return
		}
		channelID, err := h.store.GetMessageChannelID(p.MessageID)
		if err != nil || !c.allowsChannel(channelID) {
			return
		}
		liveRole, active := h.liveClientRole(c)
		if !active {
			return
		}
		if err := h.store.SetTodoCheckForUser(p.MessageID, p.ItemIdx, p.Done, c.UserID, liveRole); err != nil {
			return
		}
		h.BroadcastChannelEvent(channelID, "msg.todo.toggle", map[string]any{
			"message_id": p.MessageID,
			"item_idx":   p.ItemIdx,
			"done":       p.Done,
			"user_id":    c.UserID,
		}, "")

	case "msg.edit":
		var p struct {
			MessageID  string `json:"message_id"`
			Ciphertext string `json:"ciphertext"`
			Nonce      string `json:"nonce"`
		}
		if err := json.Unmarshal(env.Payload, &p); err != nil || !validWSID(p.MessageID) || p.Ciphertext == "" || len(p.Ciphertext) > 256*1024 || p.Nonce == "" || len(p.Nonce) > 128 {
			return
		}
		channelID, err := h.store.GetMessageChannelID(p.MessageID)
		if err != nil || !c.allowsChannel(channelID) {
			return
		}
		now := time.Now().Unix()
		liveRole, perms, active := h.liveClientAccess(c)
		if !active || !perms.CanEditOwnMessages {
			return
		}
		if err := h.store.EditMessageForUser(p.MessageID, c.UserID, liveRole, p.Ciphertext, p.Nonce, now); err != nil {
			return
		}
		h.BroadcastChannelEvent(channelID, "msg.edit", map[string]any{
			"message_id": p.MessageID,
			"ciphertext": p.Ciphertext,
			"nonce":      p.Nonce,
			"edited_at":  now,
		}, "")

	case "msg.delete":
		var p struct {
			MessageID string `json:"message_id"`
		}
		if err := json.Unmarshal(env.Payload, &p); err != nil || !validWSID(p.MessageID) {
			return
		}
		channelID, err := h.store.GetMessageChannelID(p.MessageID)
		if err != nil || !c.allowsChannel(channelID) {
			return
		}
		liveRole, perms, active := h.liveClientAccess(c)
		if !active {
			return
		}
		if err := h.store.DeleteMessageWithPerm(p.MessageID, c.UserID, liveRole, perms.CanDeleteOwnMessages, perms.CanDeleteAnyMessages); err != nil {
			return
		}
		h.BroadcastChannelEvent(channelID, "msg.delete", map[string]any{
			"message_id": p.MessageID,
		}, "")

	case "msg.ack":
		var p struct {
			MessageID string `json:"message_id"`
			Status    string `json:"status"` // delivered | read
		}
		if err := json.Unmarshal(env.Payload, &p); err != nil || !validWSID(p.MessageID) {
			return
		}
		channelID, err := h.store.GetMessageChannelID(p.MessageID)
		if err != nil {
			return
		}
		now := time.Now().Unix()
		var deliv, read *int64
		if p.Status == "delivered" {
			deliv = &now
		} else if p.Status == "read" {
			read = &now
		} else {
			return
		}
		liveRole, active := h.liveClientRole(c)
		if !active {
			return
		}
		if err := h.store.UpsertReceiptForUser(p.MessageID, c.UserID, liveRole, deliv, read); err != nil {
			return
		}
		h.BroadcastChannelEvent(channelID, "msg.ack", map[string]any{
			"message_id": p.MessageID,
			"user_id":    c.UserID,
			"status":     p.Status,
			"at":         now,
		}, c.DeviceID)

	case "msg.sync":
		var p struct {
			AfterSeq int64 `json:"after_seq"`
			Limit    int   `json:"limit"`
		}
		if err := json.Unmarshal(env.Payload, &p); err != nil || p.AfterSeq < 0 {
			return
		}
		if p.Limit <= 0 || p.Limit > 100 {
			p.Limit = 100
		}
		liveRole, active := h.liveClientRole(c)
		if !active {
			return
		}
		msgs, err := h.store.ListMessagesAfterForUser(c.UserID, liveRole, p.AfterSeq, p.Limit)
		if err != nil {
			h.log.Warn("message sync failed", "user_id", c.UserID, "err", err)
			return
		}
		raw, _ := json.Marshal(map[string]any{"messages": msgs})
		h.sendRaw(c, Envelope{
			Type:    "msg.sync.res",
			ID:      env.ID,
			TS:      time.Now().Unix(),
			Payload: raw,
		})

	case "typing":
		var p struct {
			ChannelID string `json:"channel_id"`
			Active    bool   `json:"active"`
		}
		if err := json.Unmarshal(env.Payload, &p); err != nil || !h.canAccessChannel(c, p.ChannelID) {
			return
		}
		h.BroadcastChannelEvent(p.ChannelID, "typing", map[string]any{
			"channel_id": p.ChannelID,
			"user_id":    c.UserID,
			"device_id":  c.DeviceID,
			"active":     p.Active,
		}, c.DeviceID)

	case "call.claimed":
		if c.isMCPClient() {
			return
		}
		var p struct {
			CallID string `json:"call_id"`
		}
		if err := json.Unmarshal(env.Payload, &p); err != nil || p.CallID == "" || len(p.CallID) > 128 {
			return
		}
		h.cancelPendingSignal(c.UserID, p.CallID, c.DeviceID)
		h.SendToUser(c.UserID, "call.claimed", map[string]any{
			"call_id":      p.CallID,
			"by_device_id": c.DeviceID,
		}, c.DeviceID)

	case "signal":
		if _, perms, active := h.liveClientAccess(c); !active || !perms.CanUseP2PCalls {
			return
		}
		var p struct {
			ToDeviceID string `json:"to_device_id,omitempty"`
			ToUserID   string `json:"to_user_id,omitempty"`
			CallID     string `json:"call_id"`
			Seq        int64  `json:"seq"`
			Blob       string `json:"blob"`
			Nonce      string `json:"nonce"`
			Cancel     bool   `json:"cancel,omitempty"`
		}
		if err := json.Unmarshal(env.Payload, &p); err != nil || p.Blob == "" || len(p.Blob) > 64*1024 || len(p.Nonce) > 128 || p.CallID == "" || len(p.CallID) > 128 || p.Seq < 0 || (p.ToDeviceID != "" && !validWSUUID(p.ToDeviceID)) || (p.ToUserID != "" && !validWSUUID(p.ToUserID)) {
			return
		}
		out := map[string]any{
			"from_user_id":   c.UserID,
			"from_device_id": c.DeviceID,
			"call_id":        p.CallID,
			"seq":            p.Seq,
			"blob":           p.Blob,
			"nonce":          p.Nonce,
		}
		if p.ToDeviceID != "" {
			h.SendToDevice(p.ToDeviceID, "signal", out)
		} else if p.ToUserID != "" {
			if p.Cancel {
				h.cancelPendingSignal(p.ToUserID, p.CallID, c.DeviceID)
			} else if !h.isUserLiveOnline(p.ToUserID) {
				if !h.queuePendingSignal(p.ToUserID, p.CallID, out) {
					h.log.Debug("pending call signal dropped because queue is full or duplicate",
						"to_user_id", p.ToUserID, "call_id", p.CallID, "seq", p.Seq)
				}
			}
			h.SendToUser(p.ToUserID, "signal", out, c.DeviceID)
			if !p.Cancel {
				h.enqueueOfflineNotification("call", func(ctx context.Context) {
					h.notifyOfflineCall(ctx, c.UserID, p.ToUserID, p.CallID)
				})
			}
		} else {
			// Unaddressed signaling would disclose call metadata and SDP to every
			// connected user. Calls must target a concrete device or user.
			return
		}

	case "fx.trigger":
		if _, perms, active := h.liveClientAccess(c); !active || !perms.CanTriggerFX {
			return
		}
		var p struct {
			Effect    string `json:"effect"`
			ChannelID string `json:"channel_id"`
			SoundID   string `json:"sound_id,omitempty"`
			SoundName string `json:"sound_name,omitempty"`
		}
		if err := json.Unmarshal(env.Payload, &p); err != nil ||
			len(p.ChannelID) == 0 || len(p.ChannelID) > 128 ||
			len(p.Effect) == 0 || len(p.Effect) > 32 ||
			len(p.SoundID) > 128 || len(p.SoundName) > 256 ||
			!h.canAccessChannel(c, p.ChannelID) {
			return
		}
		if p.Effect == "soundpad" {
			// Delegate Soundpad playback through the dynamically registered builtin.soundpad WS module.
			h.dispatchModuleWSEvent(c, "soundpad.trigger", env.Payload)
			return
		}
		switch p.Effect {
		case "pee", "doodoo", "megadoodoo", "goyda":
		default:
			return
		}
		h.BroadcastChannelEvent(p.ChannelID, "fx.trigger", map[string]any{
			"from_user_id": c.UserID,
			"effect":       p.Effect,
			"channel_id":   p.ChannelID,
			"sound_id":     p.SoundID,
			"sound_name":   p.SoundName,
		}, "")

	case "media.sync":
		if _, perms, active := h.liveClientAccess(c); !active || !perms.CanUseSharedMedia {
			return
		}
		var p struct {
			ChannelID string              `json:"channel_id"`
			Action    string              `json:"action"`
			URL       string              `json:"url"`
			Title     string              `json:"title"`
			Time      float64             `json:"time"`
			Queue     []map[string]string `json:"queue,omitempty"`
		}
		if err := json.Unmarshal(env.Payload, &p); err != nil ||
			len(p.ChannelID) == 0 || len(p.ChannelID) > 128 ||
			len(p.Action) == 0 || len(p.Action) > 16 ||
			len(p.URL) > 2048 || len(p.Title) > 512 ||
			math.IsNaN(p.Time) || math.IsInf(p.Time, 0) || p.Time < 0 || p.Time > 86400 ||
			(p.ChannelID != "global" && !h.canAccessChannel(c, p.ChannelID)) {
			return
		}
		switch p.Action {
		case "load", "play", "pause", "seek", "close", "queue":
		default:
			return
		}
		p.URL = strings.TrimSpace(p.URL)
		p.Title = strings.TrimSpace(p.Title)
		if len(p.Queue) > maxSharedMediaQueueItems {
			return
		}
		if p.Action != "close" && !h.canShareMediaURL(p.URL, p.ChannelID) {
			return
		}
		if p.Action == "close" {
			p.URL = ""
			p.Title = ""
		}
		safeQueue := make([]map[string]string, 0, len(p.Queue))
		for _, item := range p.Queue {
			queueURL := strings.TrimSpace(item["url"])
			title := strings.TrimSpace(item["title"])
			if len(title) > 512 || !h.canShareMediaURL(queueURL, p.ChannelID) {
				return
			}
			safeQueue = append(safeQueue, map[string]string{"url": queueURL, "title": title})
		}
		nowMs := time.Now().UnixMilli()
		out := map[string]any{
			"channel_id":    p.ChannelID,
			"action":        p.Action,
			"url":           p.URL,
			"title":         p.Title,
			"time":          p.Time,
			"queue":         safeQueue,
			"updated_at":    nowMs / 1000,
			"updated_at_ms": nowMs,
			"from_user_id":  c.UserID,
		}
		h.mu.Lock()
		if h.lastMediaState == nil {
			h.lastMediaState = make(map[string]map[string]any)
		}
		if p.Action == "close" {
			delete(h.lastMediaState, p.ChannelID)
		} else {
			h.lastMediaState[p.ChannelID] = out
		}
		h.mu.Unlock()
		if p.ChannelID == "global" {
			h.BroadcastEvent("media.sync", out, "")
		} else {
			h.BroadcastChannelEvent(p.ChannelID, "media.sync", out, "")
		}

	case "client.focus":
		var p struct {
			Active bool `json:"active"`
		}
		if err := json.Unmarshal(env.Payload, &p); err == nil {
			h.mu.Lock()
			c.Active = p.Active
			h.mu.Unlock()
			if p.Active {
				h.markUserActive(c.UserID)
			}
		}

	case "presence.status":
		var p struct {
			Status string `json:"status"`
		}
		if err := json.Unmarshal(env.Payload, &p); err == nil && p.Status != "" {
			if p.Status == "idle" && h.hasOtherActiveClient(c.UserID, c.DeviceID) {
				// Keep the requesting tab synchronized with actual server status instead of desyncing.
				if h.store != nil {
					h.SendToDevice(c.DeviceID, "presence.status", map[string]any{
						"user_id": c.UserID,
						"status":  h.store.GetUserPresenceStatus(c.UserID),
					})
				}
				return
			}
			_ = h.store.SetUserPresenceStatus(c.UserID, p.Status)
			h.BroadcastEvent("presence.status", map[string]any{
				"user_id": c.UserID,
				"status":  h.store.GetUserPresenceStatus(c.UserID),
			}, "")
		}

	case "msg.read":
		var p struct {
			ChannelID string `json:"channel_id"`
			UpToSeq   int64  `json:"up_to_seq"`
		}
		if err := json.Unmarshal(env.Payload, &p); err == nil && p.UpToSeq > 0 && h.canAccessChannel(c, p.ChannelID) {
			_ = h.store.UpsertChannelRead(p.ChannelID, c.UserID, p.UpToSeq)
			h.BroadcastChannelEvent(p.ChannelID, "msg.read", map[string]any{
				"channel_id": p.ChannelID,
				"up_to_seq":  p.UpToSeq,
				"user_id":    c.UserID,
			}, c.DeviceID)
		}

	case "room.key_needed":
		h.BroadcastAdminEvent("room.key_needed", map[string]any{
			"user_id": c.UserID,
		}, c.DeviceID)

	case "voice.join":
		var p struct {
			ChannelID string `json:"channel_id"`
			Muted     bool   `json:"muted"`
			Deafened  bool   `json:"deafened"`
			CamOn     bool   `json:"cam_on"`
			ScreenOn  bool   `json:"screen_on"`
			MediaE2EE bool   `json:"media_e2ee"`
		}
		if err := json.Unmarshal(env.Payload, &p); err == nil && p.ChannelID != "" {
			h.handleVoiceJoin(c, p.ChannelID, p.Muted, p.Deafened, p.CamOn, p.ScreenOn, p.MediaE2EE)
		}

	case "voice.leave":
		var p struct {
			ChannelID string `json:"channel_id"`
		}
		_ = json.Unmarshal(env.Payload, &p)
		h.handleVoiceLeave(c, p.ChannelID)

	case "voice.state":
		var p struct {
			Muted    bool `json:"muted"`
			Deafened bool `json:"deafened"`
			Speaking bool `json:"speaking"`
			CamOn    bool `json:"cam_on"`
			ScreenOn bool `json:"screen_on"`
		}
		if err := json.Unmarshal(env.Payload, &p); err == nil {
			h.handleVoiceState(c, p.Muted, p.Deafened, p.Speaking, p.CamOn, p.ScreenOn)
		}

	case "voice.key_dist":
		var p struct {
			ChannelID     string `json:"channel_id"`
			ToDeviceID    string `json:"to_device_id"`
			Epoch         int64  `json:"epoch"`
			SealedKey     string `json:"sealed_key"`
			Nonce         string `json:"nonce"`
			RevokeOldKeys bool   `json:"revoke_old_keys"`
		}
		if err := json.Unmarshal(env.Payload, &p); err == nil {
			h.handleVoiceKeyDist(c, p.ChannelID, p.ToDeviceID, p.Epoch, p.SealedKey, p.Nonce, p.RevokeOldKeys)
		}

	case "voice.key_request":
		var p struct {
			ChannelID  string `json:"channel_id"`
			ToDeviceID string `json:"to_device_id"`
			Reason     string `json:"reason"`
		}
		if err := json.Unmarshal(env.Payload, &p); err == nil {
			h.handleVoiceKeyRequest(c, p.ChannelID, p.ToDeviceID, p.Reason)
		}

	case "sfu.join":
		if c.isMCPClient() || h.sfu == nil {
			return
		}
		if _, perms, active := h.liveClientAccess(c); !active || !perms.CanUseVoice {
			h.SendToDevice(c.DeviceID, "sfu.error", map[string]any{
				"error": "voice permission revoked",
			})
			return
		}
		var p struct {
			RoomID string `json:"room_id"`
			SDP    string `json:"sdp"`
		}
		if err := json.Unmarshal(env.Payload, &p); err != nil || p.RoomID == "" || p.SDP == "" {
			return
		}
		ch, ok := h.resolveSFUChannel(c, p.RoomID)
		if !ok {
			h.SendToDevice(c.DeviceID, "sfu.error", map[string]any{
				"room_id": p.RoomID,
				"error":   "channel access denied",
			})
			return
		}
		answerSDP, peerCount, err := h.sfu.JoinWithLimit(p.RoomID, c.UserID, c.DeviceID, p.SDP, ch.MaxParticipants)
		if err != nil {
			h.log.Warn("sfu join failed", "room_id", p.RoomID, "device_id", c.DeviceID, "err", err)
			h.SendToDevice(c.DeviceID, "sfu.error", map[string]any{
				"room_id": p.RoomID,
				"error":   err.Error(),
			})
			return
		}
		h.SendToDevice(c.DeviceID, "sfu.answer", map[string]any{
			"room_id":    p.RoomID,
			"sdp":        answerSDP,
			"type":       "answer",
			"peer_count": peerCount,
		})
		// Flush buffered ICE candidates and send follow-up renegotiation offer strictly AFTER sfu.answer.
		h.sfu.OnJoinAnswerSent(p.RoomID, c.DeviceID)

	case "sfu.offer":
		if c.isMCPClient() || h.sfu == nil {
			return
		}
		var p struct {
			RoomID string `json:"room_id"`
			SDP    string `json:"sdp"`
		}
		if err := json.Unmarshal(env.Payload, &p); err != nil || p.RoomID == "" || p.SDP == "" {
			return
		}
		if !h.canAccessSFURoom(c, p.RoomID) {
			h.SendToDevice(c.DeviceID, "sfu.error", map[string]any{
				"room_id": p.RoomID,
				"error":   "channel access denied",
			})
			return
		}
		answerSDP, err := h.sfu.HandleOffer(p.RoomID, c.DeviceID, p.SDP)
		if err != nil {
			if errors.Is(err, sfu.ErrPeerMissing) {
				h.SendToDevice(c.DeviceID, "sfu.rejoin_required", map[string]any{
					"room_id": p.RoomID,
					"reason":  "peer_missing",
				})
				return
			}
			h.SendToDevice(c.DeviceID, "sfu.error", map[string]any{
				"room_id": p.RoomID,
				"error":   err.Error(),
			})
			return
		}
		h.SendToDevice(c.DeviceID, "sfu.answer", map[string]any{
			"room_id": p.RoomID,
			"sdp":     answerSDP,
			"type":    "answer",
		})
		h.sfu.FlushPendingRenegotiation(p.RoomID, c.DeviceID)

	case "sfu.answer":
		if c.isMCPClient() || h.sfu == nil {
			return
		}
		var p struct {
			RoomID string `json:"room_id"`
			SDP    string `json:"sdp"`
		}
		if err := json.Unmarshal(env.Payload, &p); err != nil || p.RoomID == "" || p.SDP == "" {
			return
		}
		if !h.canAccessSFURoom(c, p.RoomID) {
			return
		}
		_ = h.sfu.HandleAnswer(p.RoomID, c.DeviceID, p.SDP)

	case "sfu.ice":
		if c.isMCPClient() || h.sfu == nil {
			return
		}
		var p struct {
			RoomID    string                  `json:"room_id"`
			Candidate webrtc.ICECandidateInit `json:"candidate"`
		}
		if err := json.Unmarshal(env.Payload, &p); err != nil || p.RoomID == "" || p.Candidate.Candidate == "" {
			return
		}
		if !h.canAccessSFURoom(c, p.RoomID) {
			return
		}
		_ = h.sfu.AddICECandidate(p.RoomID, c.DeviceID, p.Candidate)

	case "sfu.leave":
		if c.isMCPClient() || h.sfu == nil {
			return
		}
		var p struct {
			RoomID string `json:"room_id"`
		}
		if err := json.Unmarshal(env.Payload, &p); err == nil && p.RoomID != "" {
			h.sfu.Leave(p.RoomID, c.DeviceID)
		} else {
			h.sfu.RemoveDevice(c.DeviceID)
		}

	default:
		h.dispatchModuleWSEvent(c, env.Type, env.Payload)
	}
}

func (h *Hub) resolveSFUChannel(c *Client, roomID string) (store.Channel, bool) {
	if h.store == nil || c == nil || c.isMCPClient() {
		return store.Channel{}, false
	}
	if !strings.HasPrefix(roomID, "room_") {
		return store.Channel{}, false
	}
	channelID := strings.TrimPrefix(roomID, "room_")
	if channelID == "" {
		return store.Channel{}, false
	}
	ch, err := h.store.GetChannel(channelID)
	if err != nil || ch.Kind == "dm" {
		return store.Channel{}, false
	}
	liveRole, active := h.liveClientRole(c)
	if !active {
		return store.Channel{}, false
	}
	allowed, err := h.store.CanUserAccessChannel(channelID, c.UserID, liveRole)
	if err != nil || !allowed {
		return store.Channel{}, false
	}
	return ch, true
}

func (h *Hub) canAccessSFURoom(c *Client, roomID string) bool {
	_, ok := h.resolveSFUChannel(c, roomID)
	return ok
}

func (h *Hub) sendPresenceSnapshot(c *Client) {
	h.mu.RLock()
	type item struct {
		UserID         string `json:"user_id"`
		DeviceID       string `json:"device_id"`
		Online         bool   `json:"online"`
		Platform       string `json:"platform"`
		PresenceStatus string `json:"presence_status,omitempty"`
	}
	var online []item
	for _, cl := range h.clients {
		if cl.isMCPClient() {
			continue
		}
		plat := "desktop"
		if cl.IsMobile {
			plat = "mobile"
		}
		online = append(online, item{
			UserID:   cl.UserID,
			DeviceID: cl.DeviceID,
			Online:   true,
			Platform: plat,
		})
	}
	h.mu.RUnlock()

	selfStatus := "online"
	if h.store != nil {
		selfStatus = h.store.GetUserPresenceStatus(c.UserID)
		for i := range online {
			online[i].PresenceStatus = h.store.GetUserPresenceStatus(online[i].UserID)
		}
	}

	raw, _ := json.Marshal(map[string]any{
		"devices":     online,
		"self_status": selfStatus,
	})
	h.sendRaw(c, Envelope{
		Type:    "presence.snapshot",
		TS:      time.Now().Unix(),
		Payload: raw,
	})
}

func (h *Hub) broadcastPresence(userID, deviceID string, online bool) {
	aggOnline := h.IsUserOnline(userID)
	status := "online"
	if h.store != nil {
		status = h.store.GetUserPresenceStatus(userID)
	}
	h.BroadcastEvent("presence", map[string]any{
		"user_id":         userID,
		"device_id":       deviceID,
		"online":          aggOnline,
		"platforms":       h.UserPlatforms(userID),
		"presence_status": status,
	}, "")
}

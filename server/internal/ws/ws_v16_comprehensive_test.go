package ws

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/pion/webrtc/v4"

	"hypercord/server/internal/store"
)

func setupHubWithUsersAndChannels(t *testing.T) (*Hub, *store.Store, string, string, string) {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	adminID := "u-admin"
	memberID := "u-member"
	now := time.Now().Unix()

	for _, u := range []store.User{
		{
			UserID: adminID, Username: "admin", DisplayName: "Admin", Role: "admin",
			KdfSalt: "0123456789abcdef0123456789abcdef", AuthPubkey: make([]byte, 32), IdentityPubkey: make([]byte, 32),
			EncKeyBundle: "{}", BundleVersion: 2, CreatedAt: now,
		},
		{
			UserID: memberID, Username: "bob", DisplayName: "Bob", Role: "member",
			KdfSalt: "0123456789abcdef0123456789abcdef", AuthPubkey: make([]byte, 32), IdentityPubkey: make([]byte, 32),
			EncKeyBundle: "{}", BundleVersion: 2, CreatedAt: now,
		},
	} {
		dev := store.Device{DeviceID: "dev-" + u.Username, UserID: u.UserID, DeviceName: "Web", CreatedAt: now, LastSeenAt: now}
		if err := st.CreateUserByAdmin(10, u, dev, nil); err != nil {
			t.Fatal(err)
		}
	}

	// Create a private channel accessible ONLY to admin (Bob excluded) and a bot channel accessible to both.
	if err := st.CreateChannel(store.Channel{
		ChannelID: "priv-admin", Name: "Secret Admin", CreatedBy: adminID, CreatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.UpdateChannel("priv-admin", "Secret Admin", []string{adminID}); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateChannel(store.Channel{
		ChannelID: "ch-bot", Name: "Bot Channel", CreatedBy: adminID, CreatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}

	hub := NewHub(st, slog.Default())
	return hub, st, adminID, memberID, "priv-admin"
}

func dialTestWS(t *testing.T, handler http.HandlerFunc) (*websocket.Conn, func()) {
	t.Helper()
	srv := httptest.NewServer(handler)
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	cancel()
	if err != nil {
		srv.Close()
		t.Fatalf("websocket.Dial: %v", err)
	}
	return conn, func() {
		_ = conn.Close(websocket.StatusNormalClosure, "done")
		srv.Close()
	}
}

func TestMCPBotWSChannelACLAndPresenceIsolation(t *testing.T) {
	hub, st, adminID, _, privCh := setupHubWithUsersAndChannels(t)

	// Seed a message in priv-admin that the scoped MCP key MUST NOT be able to mutate.
	if _, _, err := st.InsertMessageForUser(store.Message{
		MessageID: "11111111-1111-4111-8111-111111111111", ChannelID: privCh,
		SenderUserID: adminID, SenderDeviceID: "dev-admin", KeyEpoch: 1,
		Ciphertext: "orig-ct", Nonce: "orig-n", CreatedAt: time.Now().Unix(),
	}, "admin"); err != nil {
		t.Fatal(err)
	}

	// Connect an admin MCP WS client restricted strictly to allowed_channels=["ch-bot"] and scopes=["chat:read","chat:write"].
	mcpConn, closeMCP := dialTestWS(t, func(w http.ResponseWriter, r *http.Request) {
		hub.HandleWSWithOptions(w, r, adminID, "mcp-key-1", "admin", ClientOptions{
			MCPKeyID:        "key-1",
			Scopes:          []string{"chat:read", "chat:write"},
			AllowedChannels: []string{"ch-bot"},
		})
	})
	defer closeMCP()

	// Wait for registration.
	time.Sleep(100 * time.Millisecond)

	// 1. Presence isolation: MCP WS client MUST NOT mark admin online or suppress offline call pushes!
	if hub.IsUserOnline(adminID) {
		t.Fatal("MCP WS client must NOT make user appear online in IsUserOnline")
	}
	if plats := hub.UserPlatforms(adminID); len(plats) != 0 {
		t.Fatalf("MCP WS client must NOT appear in UserPlatforms, got %v", plats)
	}
	if hub.isUserLiveOnline(adminID) {
		t.Fatal("MCP WS client must NOT suppress offline call notifications in isUserLiveOnline")
	}

	// 2. Connect a mobile device for admin and verify SendToUser("signal") delivers to mobile (NOT suppressed by desktopOnly from MCP!) and NOT to MCP!
	mobileClient := &Client{UserID: adminID, DeviceID: "dev-admin-mobile", Role: "admin", IsMobile: true, Send: make(chan outboundFrame, 4)}
	hub.mu.Lock()
	hub.clients[mobileClient.DeviceID] = mobileClient
	hub.mu.Unlock()
	defer func() {
		hub.mu.Lock()
		delete(hub.clients, mobileClient.DeviceID)
		hub.mu.Unlock()
	}()

	hub.SendToUser(adminID, "signal", map[string]any{"call_id": "c-1", "type": "offer"}, "dev-other")
	select {
	case raw := <-mobileClient.Send:
		if !strings.Contains(string(raw.payload), `"c-1"`) {
			t.Fatalf("unexpected signal payload: %s", raw.payload)
		}
	case <-time.After(time.Second):
		t.Fatal("mobile device did NOT receive call signal when admin had MCP WS client connected!")
	}

	// 3. BroadcastAdminEvent("room.key_needed") MUST NOT leak to MCP client lacking room:read.
	hub.BroadcastAdminEvent("room.key_needed", map[string]any{"user_id": "u-member"}, "")

	// 4. Channel ACL enforcement: MCP client restricted to "ch-bot" tries to edit, delete, pin, react, and todo-toggle
	//    the message in "priv-admin". EVERY mutation MUST be blocked!
	sendFrame := func(typ string, payload map[string]any) {
		pB, _ := json.Marshal(payload)
		env, _ := json.Marshal(Envelope{Type: typ, ID: "req-" + typ, Payload: pB})
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := mcpConn.Write(ctx, websocket.MessageText, env); err != nil {
			t.Fatalf("write %s: %v", typ, err)
		}
	}

	sendFrame("msg.edit", map[string]any{"message_id": "11111111-1111-4111-8111-111111111111", "ciphertext": "hacked", "nonce": "hacked"})
	sendFrame("msg.pin", map[string]any{"message_id": "11111111-1111-4111-8111-111111111111", "pinned": true})
	sendFrame("msg.react", map[string]any{"message_id": "11111111-1111-4111-8111-111111111111", "emoji": "🔥"})
	sendFrame("msg.todo.toggle", map[string]any{"message_id": "11111111-1111-4111-8111-111111111111", "item_idx": 0, "done": true})
	sendFrame("msg.delete", map[string]any{"message_id": "11111111-1111-4111-8111-111111111111"})

	// Allowed channel send MUST succeed (env.ID matches message_id UUID per WS protocol for msg.accepted).
	allowedMsgID := "22222222-2222-4222-8222-222222222222"
	{
		pB, _ := json.Marshal(map[string]any{
			"message_id": allowedMsgID,
			"channel_id": "ch-bot",
			"key_epoch":  1,
			"ciphertext": "allowed-ct",
			"nonce":      "allowed-n",
		})
		env, _ := json.Marshal(Envelope{Type: "msg.send", ID: allowedMsgID, Payload: pB})
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		if err := mcpConn.Write(ctx, websocket.MessageText, env); err != nil {
			cancel()
			t.Fatalf("write msg.send: %v", err)
		}
		cancel()
	}

	// Wait for msg.accepted on allowed channel, verifying no signal or room.key_needed leaked.
	readCtx, cancelRead := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancelRead()
	acceptedAllowed := false
	for !acceptedAllowed {
		_, data, err := mcpConn.Read(readCtx)
		if err != nil {
			t.Fatalf("read from MCP WS failed before msg.accepted: %v", err)
		}
		var env Envelope
		_ = json.Unmarshal(data, &env)
		if env.Type == "signal" || env.Type == "room.key_needed" {
			t.Fatalf("forbidden event %q leaked to scoped MCP WS client!", env.Type)
		}
		if env.Type == "msg.accepted" {
			acceptedAllowed = true
		}
	}

	// Verify priv-admin message is completely untouched in SQLite!
	msg, err := st.GetMessageByID("11111111-1111-4111-8111-111111111111")
	if err != nil {
		t.Fatalf("GetMessageByID: %v", err)
	}
	if msg.Ciphertext != "orig-ct" || msg.Deleted || msg.Pinned {
		t.Fatalf("MCP channel ACL bypass! priv-admin message was mutated: %+v", msg)
	}
}

func TestSFUWSChannelACLEnforcementAndDisconnectCleanup(t *testing.T) {
	hub, _, _, memberID, privCh := setupHubWithUsersAndChannels(t)

	// Prepare a valid WebRTC SDP offer for Bob.
	pc, err := webrtc.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	_, _ = pc.AddTransceiverFromKind(webrtc.RTPCodecTypeAudio, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionRecvonly})
	offer, err := pc.CreateOffer(nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = pc.SetLocalDescription(offer)

	bobConn, closeBob := dialTestWS(t, func(w http.ResponseWriter, r *http.Request) {
		hub.HandleWS(w, r, memberID, "dev-bob", "member")
	})
	defer closeBob()

	sendSFU := func(typ string, payload map[string]any) {
		pB, _ := json.Marshal(payload)
		env, _ := json.Marshal(Envelope{Type: typ, ID: "sfu-" + typ, Payload: pB})
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := bobConn.Write(ctx, websocket.MessageText, env); err != nil {
			t.Fatalf("write %s: %v", typ, err)
		}
	}

	// 1. Bob is NOT allowed in priv-admin -> sfu.join MUST fail with sfu.error ("channel access denied").
	sendSFU("sfu.join", map[string]any{"room_id": "room_" + privCh, "sdp": offer.SDP})
	readCtx, cancelRead := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancelRead()
	gotDenied := false
	for !gotDenied {
		_, data, err := bobConn.Read(readCtx)
		if err != nil {
			t.Fatalf("waiting for sfu.error: %v", err)
		}
		var env Envelope
		_ = json.Unmarshal(data, &env)
		if env.Type == "sfu.answer" {
			t.Fatal("Bob was admitted into private channel SFU room without ACL access!")
		}
		if env.Type == "sfu.error" && strings.Contains(string(env.Payload), "channel access denied") {
			gotDenied = true
		}
	}

	// 2. Bob IS allowed in general -> sfu.join MUST return sfu.answer strictly BEFORE any sfu.ice.
	sendSFU("sfu.join", map[string]any{"room_id": "room_general", "sdp": offer.SDP})
	readCtx2, cancelRead2 := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancelRead2()
	gotAnswer := false
	for !gotAnswer {
		_, data, err := bobConn.Read(readCtx2)
		if err != nil {
			t.Fatalf("waiting for sfu.answer: %v", err)
		}
		var env Envelope
		_ = json.Unmarshal(data, &env)
		if env.Type == "sfu.ice" && !gotAnswer {
			t.Fatal("sfu.ice arrived BEFORE sfu.answer!")
		}
		if env.Type == "sfu.answer" {
			gotAnswer = true
		}
	}
	if stats := hub.sfu.RoomStats(); stats["room_general"] != 1 {
		t.Fatalf("expected 1 peer in room_general, got %v", stats)
	}

	// 3. Disconnecting Bob's WS MUST clean up his SFU membership automatically.
	closeBob()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(hub.sfu.RoomStats()) == 0 {
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatalf("SFU peer was not cleaned up on WS disconnect: %v", hub.sfu.RoomStats())
}

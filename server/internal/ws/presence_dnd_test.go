package ws

import (
	"context"
	"encoding/json"
	"log/slog"
	"testing"

	"hypercord/server/internal/store"
)

func TestPresenceSnapshotIncludesSelfStatusAndMultiTabIdleSync(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.DB.Exec(
		`INSERT INTO users (user_id, username, role, kdf_salt, auth_pubkey, identity_pubkey, enc_key_bundle, created_at) VALUES (?, ?, ?, '', ?, ?, '', 1)`,
		"u-dnd", "alice", "admin", make([]byte, 32), make([]byte, 32),
	); err != nil {
		t.Fatal(err)
	}
	if err := st.SetUserPresenceStatus("u-dnd", "dnd"); err != nil {
		t.Fatal(err)
	}

	hub := NewHub(st, slog.Default())
	c1 := &Client{UserID: "u-dnd", DeviceID: "dev-1", Role: "admin", Active: true, Send: make(chan outboundFrame, 16)}
	c2 := &Client{UserID: "u-dnd", DeviceID: "dev-2", Role: "admin", Active: false, Send: make(chan outboundFrame, 16)}
	hub.mu.Lock()
	hub.clients["dev-1"] = c1
	hub.clients["dev-2"] = c2
	hub.mu.Unlock()
	defer hub.unregister(c1)
	defer hub.unregister(c2)

	// Snapshot MUST include self_status: "dnd" and presence_status on devices
	hub.sendPresenceSnapshot(c1)
	events := drainClientEvents(c1)
	if len(events) != 1 || events[0].Type != "presence.snapshot" {
		t.Fatalf("expected presence.snapshot, got %+v", events)
	}
	var snap struct {
		SelfStatus string `json:"self_status"`
		Devices    []struct {
			UserID         string `json:"user_id"`
			PresenceStatus string `json:"presence_status"`
		} `json:"devices"`
	}
	if err := json.Unmarshal(events[0].Payload, &snap); err != nil {
		t.Fatal(err)
	}
	if snap.SelfStatus != "dnd" {
		t.Fatalf("expected self_status=dnd, got %q", snap.SelfStatus)
	}
	if len(snap.Devices) != 2 || snap.Devices[0].PresenceStatus != "dnd" {
		t.Fatalf("expected device presence_status=dnd, got %+v", snap.Devices)
	}

	// When inactive tab c2 sends idle while active tab c1 exists, server MUST reply to c2 with current status ("dnd")
	idlePayload, _ := json.Marshal(map[string]any{"status": "idle"})
	hub.handleMessage(c2, Envelope{Type: "presence.status", Payload: idlePayload})
	c2Events := drainClientEvents(c2)
	if len(c2Events) != 1 || c2Events[0].Type != "presence.status" {
		t.Fatalf("expected server resync presence.status on c2, got %+v", c2Events)
	}
	var resync map[string]any
	_ = json.Unmarshal(c2Events[0].Payload, &resync)
	if resync["status"] != "dnd" {
		t.Fatalf("expected server status dnd preserved, got %+v", resync)
	}
	if got := st.GetUserPresenceStatus("u-dnd"); got != "dnd" {
		t.Fatalf("stored presence status was clobbered: got %q want dnd", got)
	}
}

func TestNotifyOfflineCallRespectsStrictDND(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.DB.Exec(
		`INSERT INTO users (user_id, username, role, kdf_salt, auth_pubkey, identity_pubkey, enc_key_bundle, created_at) VALUES (?, ?, ?, '', ?, ?, '', 1)`,
		"u-callee", "bob", "member", make([]byte, 32), make([]byte, 32),
	); err != nil {
		t.Fatal(err)
	}
	if err := st.SetUserPresenceStatus("u-callee", "dnd"); err != nil {
		t.Fatal(err)
	}

	hub := NewHub(st, slog.Default())
	// Call notifyOfflineCall while recipient is in DND: MUST exit BEFORE claiming notification dedupe slot!
	hub.notifyOfflineCall(context.Background(), "u-caller", "u-callee", "call-dnd-1")
	hub.mu.Lock()
	claimed := len(hub.notifiedCalls)
	hub.mu.Unlock()
	if claimed != 0 {
		t.Fatalf("expected strict DND to skip offline call notification before dedupe claim, got %d claimed", claimed)
	}
}

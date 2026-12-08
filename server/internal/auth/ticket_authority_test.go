package auth

import (
	"errors"
	"testing"
	"time"
)

func TestWebSocketTicketAuthorityFailurePreservesManagerState(t *testing.T) {
	m := NewManager()
	valid := func() error { return nil }
	reject := errors.New("store unavailable")
	for _, tc := range []struct {
		name, hash string
		validate   func() error
		want       error
	}{
		{"nil callback", "old", nil, ErrWSTicketUnauthorized},
		{"empty hash", "", valid, ErrWSTicketUnauthorized},
		{"revoked", "old", func() error { return ErrWSTicketUnauthorized }, ErrWSTicketUnauthorized},
		{"store failure", "old", func() error { return reject }, reject},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ticket, expiry, err := m.NewWebSocketTicket("u", "d", "member", tc.hash, tc.validate)
			if !errors.Is(err, tc.want) || ticket != "" || !expiry.IsZero() {
				t.Fatalf("invalid result: %v", err)
			}
			if len(m.webSocketTickets) != 0 || len(m.wsTicketIssuedAt) != 0 {
				t.Fatal("failed authority changed manager state")
			}
		})
	}
	ticket, _, err := m.NewWebSocketTicket("u", "d", "member", "new", valid)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.NewWebSocketTicket("u", "d", "member", "old", func() error { return ErrWSTicketUnauthorized }); !errors.Is(err, ErrWSTicketUnauthorized) {
		t.Fatalf("stale authority must precede rate limit: %v", err)
	}
	if len(m.webSocketTickets) != 1 || m.wsTicketIssuedAt["d"].sessionTokenHash != "new" {
		t.Fatal("replacement state changed")
	}
	if _, ok := m.ConsumeWebSocketTicket(ticket); !ok {
		t.Fatal("replacement ticket lost")
	}
}

func TestWebSocketTicketPublicationOrdersWithRevocation(t *testing.T) {
	m := NewManager()
	entered, release := make(chan struct{}), make(chan struct{})
	type issued struct {
		ticket string
		err    error
	}
	result := make(chan issued, 1)
	go func() {
		ticket, _, err := m.NewWebSocketTicket("u", "d", "member", "old", func() error { close(entered); <-release; return nil })
		result <- issued{ticket, err}
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("validation not reached")
	}
	// Authority was validated before the store commit. A post-commit purge
	// must serialize after this publication, even when it arrives mid-issue.
	purged := make(chan struct{})
	go func() { m.RevokeWebSocketTicketsForSessions("u", "d", map[string]struct{}{"old": {}}); close(purged) }()
	close(release)
	var got issued
	select {
	case got = <-result:
	case <-time.After(3 * time.Second):
		t.Fatal("issue deadlock")
	}
	if got.err != nil || got.ticket == "" {
		t.Fatalf("issue: %v", got.err)
	}
	select {
	case <-purged:
	case <-time.After(3 * time.Second):
		t.Fatal("purge deadlock")
	}
	if _, ok := m.ConsumeWebSocketTicket(got.ticket); ok {
		t.Fatal("revoked ticket survives")
	}
	if _, _, err := m.NewWebSocketTicket("u", "d", "member", "new", func() error { return nil }); err != nil {
		t.Fatalf("replacement rate state: %v", err)
	}
}

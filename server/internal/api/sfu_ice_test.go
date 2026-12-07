package api

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"strings"
	"testing"

	"hypercord/server/internal/config"
)

func TestBuildSFUICEServersProvidesFreshTurnCredentialsForPublicHost(t *testing.T) {
	turnFixture := "test-turn-secret-000"
	srv := &Server{
		cfg: config.Config{
			TurnHost:     "turn.example.com",
			TurnPort:     3478,
			TurnSecret:   turnFixture,
			TurnTTLHours: 6,
		},
	}
	servers := srv.buildSFUICEServers()
	if len(servers) != 3 {
		t.Fatalf("expected STUN + UDP TURN + TCP TURN ICE entries, got %d: %+v", len(servers), servers)
	}
	var allTurnURLs []string
	for _, turnEntry := range servers[1:] {
		if !strings.HasSuffix(turnEntry.Username, ":sfu") {
			t.Fatalf("expected SFU TURN username ending in :sfu, got %q", turnEntry.Username)
		}
		mac := hmac.New(sha1.New, []byte(turnFixture))
		mac.Write([]byte(turnEntry.Username))
		expectedCred := base64.StdEncoding.EncodeToString(mac.Sum(nil))
		if cred, _ := turnEntry.Credential.(string); cred != expectedCred {
			t.Fatalf("TURN HMAC-SHA1 credential mismatch: got %q want %q", cred, expectedCred)
		}
		allTurnURLs = append(allTurnURLs, turnEntry.URLs...)
	}
	joined := strings.Join(allTurnURLs, ",")
	if !strings.Contains(joined, "turn:turn.example.com:3478?transport=udp") ||
		!strings.Contains(joined, "turn:turn.example.com:3478?transport=tcp") {
		t.Fatalf("expected UDP and TCP TURN URLs, got %v", allTurnURLs)
	}

	tlsSrv := &Server{
		cfg: config.Config{
			TurnHost:     "turn.example.com",
			SFUTurnHost:  "host.docker.internal",
			TurnPort:     3478,
			TurnTLSPort:  5349,
			TurnSecret:   turnFixture,
			TurnTTLHours: 6,
		},
	}
	tlsServers := tlsSrv.buildSFUICEServers()
	if len(tlsServers) != 4 {
		t.Fatalf("expected STUN + UDP + TCP + TURNS entries with SFUTurnHost override, got %d: %+v", len(tlsServers), tlsServers)
	}
	var tlsURLs []string
	for _, entry := range tlsServers {
		tlsURLs = append(tlsURLs, entry.URLs...)
	}
	tlsJoined := strings.Join(tlsURLs, ",")
	if !strings.Contains(tlsJoined, "turn:host.docker.internal:3478?transport=udp") ||
		!strings.Contains(tlsJoined, "turn:host.docker.internal:3478?transport=tcp") ||
		!strings.Contains(tlsJoined, "turns:host.docker.internal:5349?transport=tcp") {
		t.Fatalf("expected SFU_TURN_HOST override URLs including TURNS, got %v", tlsURLs)
	}

	localSrv := &Server{cfg: config.Config{TurnHost: "localhost", TurnPort: 3478, TurnSecret: turnFixture}}
	localServers := localSrv.buildSFUICEServers()
	if len(localServers) != 1 {
		t.Fatalf("expected localhost to use STUN-only, got %+v", localServers)
	}
}

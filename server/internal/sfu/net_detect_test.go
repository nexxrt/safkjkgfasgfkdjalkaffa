package sfu

import (
	"context"
	"encoding/binary"
	"log/slog"
	"net"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"
)

func startMockSTUNServer(t *testing.T, replyIP net.IP, useXor bool, corruptTx bool) string {
	t.Helper()
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen mock stun: %v", err)
	}
	t.Cleanup(func() { _ = pc.Close() })

	go func() {
		buf := make([]byte, 256)
		for {
			n, addr, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			if n < 20 {
				continue
			}
			resp := make([]byte, 20+12)
			binary.BigEndian.PutUint16(resp[0:2], stunBindingResponse)
			binary.BigEndian.PutUint16(resp[2:4], 12)
			binary.BigEndian.PutUint32(resp[4:8], stunMagicCookie)
			copy(resp[8:20], buf[8:20])
			if corruptTx {
				resp[8] ^= 0xff
			}
			attrType := stunAttrMapped
			if useXor {
				attrType = stunAttrXorMapped
			}
			binary.BigEndian.PutUint16(resp[20:22], attrType)
			binary.BigEndian.PutUint16(resp[22:24], 8)
			resp[24] = 0
			resp[25] = 0x01 // IPv4
			port := uint16(50000)
			ip4 := replyIP.To4()
			if useXor {
				port ^= uint16(stunMagicCookie >> 16)
				binary.BigEndian.PutUint16(resp[26:28], port)
				var cookieBytes [4]byte
				binary.BigEndian.PutUint32(cookieBytes[:], stunMagicCookie)
				for i := 0; i < 4; i++ {
					resp[28+i] = ip4[i] ^ cookieBytes[i]
				}
			} else {
				binary.BigEndian.PutUint16(resp[26:28], port)
				copy(resp[28:32], ip4)
			}
			_, _ = pc.WriteTo(resp, addr)
		}
	}()
	return pc.LocalAddr().String()
}

func TestIsPublicIPv4(t *testing.T) {
	cases := []struct {
		ip   string
		want bool
	}{
		{"203.0.113.42", true},
		{"1.1.1.1", true},
		{"127.0.0.1", false},
		{"10.0.0.1", false},
		{"172.18.0.3", false},
		{"192.168.1.77", false},
		{"100.64.0.5", false},
		{"169.254.1.1", false},
		{"0.0.0.0", false},
		{"255.255.255.255", false},
	}
	for _, tc := range cases {
		if got := IsPublicIPv4(net.ParseIP(tc.ip)); got != tc.want {
			t.Errorf("IsPublicIPv4(%s) = %v, want %v", tc.ip, got, tc.want)
		}
	}
}

func TestDiscoverPublicIPv4XorAndFallback(t *testing.T) {
	privAddr := startMockSTUNServer(t, net.ParseIP("172.18.0.1"), true, false)
	badTxAddr := startMockSTUNServer(t, net.ParseIP("198.51.100.7"), true, true)
	pubAddr := startMockSTUNServer(t, net.ParseIP("203.0.113.99"), true, false)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	got, err := DiscoverPublicIPv4(ctx, []string{privAddr, badTxAddr, pubAddr})
	if err != nil {
		t.Fatalf("DiscoverPublicIPv4 unexpected error: %v", err)
	}
	if got != "203.0.113.99" {
		t.Fatalf("DiscoverPublicIPv4 = %q, want 203.0.113.99", got)
	}

	mappedAddr := startMockSTUNServer(t, net.ParseIP("198.51.100.12"), false, false)
	gotMapped, err := DiscoverPublicIPv4(ctx, []string{mappedAddr})
	if err != nil || gotMapped != "198.51.100.12" {
		t.Fatalf("DiscoverPublicIPv4 mapped = %q (%v), want 198.51.100.12", gotMapped, err)
	}
}

func TestManagerDirectMuxConnectsAndReportsTelemetry(t *testing.T) {
	// Pick a free UDP+TCP port on localhost.
	probe, err := net.ListenUDP("udp4", &net.UDPAddr{Port: 0})
	if err != nil {
		t.Fatalf("probe udp port: %v", err)
	}
	port := probe.LocalAddr().(*net.UDPAddr).Port
	_ = probe.Close()

	t.Setenv("SFU_UDP_PORT", strconv.Itoa(port))
	t.Setenv("SFU_NAT_1TO1_IP", "127.0.0.1")

	var mu sync.Mutex
	var telemetryEvents []map[string]any
	var clientPC *webrtc.PeerConnection
	var mgr *Manager
	var cands []string

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug}))
	mgr = NewManager(func(deviceID, eventType string, payload map[string]any) {
		switch eventType {
		case "sfu.ice":
			if init, ok := payload["candidate"].(webrtc.ICECandidateInit); ok {
				mu.Lock()
				cands = append(cands, init.Candidate)
				pc := clientPC
				mu.Unlock()
				if pc != nil {
					_ = pc.AddICECandidate(init)
				}
			}
		case "sfu.telemetry":
			mu.Lock()
			telemetryEvents = append(telemetryEvents, payload)
			mu.Unlock()
		}
	}, logger, []webrtc.ICEServer{{URLs: []string{"stun:stun.l.google.com:19302"}}})

	if !mgr.DirectMuxActive() {
		t.Fatalf("expected DirectMuxActive() == true")
	}
	// Regression: iceProvider calling back into mgr.DirectMuxActive() must never deadlock m.mu!
	mgr.SetICEServersProvider(func() []webrtc.ICEServer {
		if !mgr.DirectMuxActive() {
			t.Errorf("expected DirectMuxActive inside iceProvider")
		}
		return []webrtc.ICEServer{{URLs: []string{"stun:stun.l.google.com:19302"}}}
	})

	se := webrtc.SettingEngine{}
	se.SetIncludeLoopbackCandidate(true)
	clientAPI := webrtc.NewAPI(webrtc.WithSettingEngine(se))
	pc, err := clientAPI.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatalf("client pc: %v", err)
	}
	defer pc.Close()
	mu.Lock()
	clientPC = pc
	mu.Unlock()

	if _, err := pc.AddTransceiverFromKind(webrtc.RTPCodecTypeAudio, webrtc.RTPTransceiverInit{
		Direction: webrtc.RTPTransceiverDirectionSendrecv,
	}); err != nil {
		t.Fatalf("add transceiver: %v", err)
	}

	pc.OnICECandidate(func(c *webrtc.ICECandidate) {
		if c != nil {
			_ = mgr.AddICECandidate("room-mux", "dev-1", c.ToJSON())
		}
	})

	connected := make(chan struct{}, 1)
	pc.OnICEConnectionStateChange(func(s webrtc.ICEConnectionState) {
		if s == webrtc.ICEConnectionStateConnected || s == webrtc.ICEConnectionStateCompleted {
			select {
			case connected <- struct{}{}:
			default:
			}
		}
	})

	offer, err := pc.CreateOffer(nil)
	if err != nil {
		t.Fatalf("create offer: %v", err)
	}
	if err := pc.SetLocalDescription(offer); err != nil {
		t.Fatalf("set local desc: %v", err)
	}

	answerSDP, _, err := mgr.JoinWithLimit("room-mux", "u1", "dev-1", offer.SDP, 10)
	if err != nil {
		t.Fatalf("mgr.JoinWithLimit: %v", err)
	}
	if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answerSDP}); err != nil {
		t.Fatalf("set remote desc: %v", err)
	}
	mgr.OnJoinAnswerSent("room-mux", "dev-1")
	defer mgr.Leave("room-mux", "dev-1")

	select {
	case <-connected:
	case <-time.After(6 * time.Second):
		mu.Lock()
		t.Logf("sfu candidates sent: %v", cands)
		mu.Unlock()
		t.Fatalf("timed out waiting for direct mux ICE connection")
	}

	// Wait briefly for telemetry with selected_pair.
	deadline := time.Now().Add(3 * time.Second)
	var gotPair string
	for time.Now().Before(deadline) {
		mu.Lock()
		for _, ev := range telemetryEvents {
			if p, _ := ev["selected_pair"].(string); p != "" {
				gotPair = p
			}
		}
		mu.Unlock()
		if gotPair != "" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Logf("sfu candidates sent: %v", cands)
	t.Logf("selected_pair reported: %q", gotPair)
	if gotPair == "" {
		t.Fatalf("expected non-empty selected_pair in sfu.telemetry for audio-only PeerConnection")
	}
}

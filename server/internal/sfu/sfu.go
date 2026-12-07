package sfu

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/rtcp"
	"github.com/pion/webrtc/v4"
)

const (
	MaxParticipantsPerRoom = 10
	MaxRooms               = 32
	rtpForwardBufSize      = 4096
	pliRateLimitInterval   = 500 * time.Millisecond
	iceFailEvictionGrace   = 8 * time.Second
	peerTelemetryInterval  = 2 * time.Second
)

var (
	ErrRoomFull    = errors.New("sfu room participant limit reached")
	ErrTooManyRoom = errors.New("sfu maximum rooms reached")
	ErrPeerMissing = errors.New("sfu peer not found in room")
	ErrInvalidRoom = errors.New("invalid sfu room id")
)

// SignalFunc sends an SFU signaling message back to a connected device over WebSocket.
type SignalFunc func(deviceID, eventType string, payload map[string]any)

// MetricsSnapshot captures live SFU operational telemetry.
type MetricsSnapshot struct {
	ActiveRooms      int    `json:"active_rooms"`
	ActivePeers      int    `json:"active_peers"`
	ActiveTracks     int    `json:"active_tracks"`
	ForwardedPackets uint64 `json:"forwarded_packets"`
	ForwardedBytes   uint64 `json:"forwarded_bytes"`
	PLIsForwarded    uint64 `json:"plis_forwarded"`
}

type peerSession struct {
	userID             string
	deviceID           string
	roomID             string
	pc                 *webrtc.PeerConnection
	mu                 sync.Mutex
	senders            map[string]*webrtc.RTPSender // trackID -> sender
	iceBuffered        bool
	pendingICE         []webrtc.ICECandidateInit
	needsRenegotiation bool
	failTimer          *time.Timer
	iceState           string
	connState          string
	selectedPair       string
	rxPackets          atomic.Uint64
	rxBytes            atomic.Uint64
	doneCh             chan struct{}
	doneClosed         bool
	closed             bool
}

func (p *peerSession) closeDoneLocked() {
	if !p.doneClosed && p.doneCh != nil {
		p.doneClosed = true
		close(p.doneCh)
	}
}

type publishedTrack struct {
	ownerDeviceID string
	ownerUserID   string
	kind          string
	track         *webrtc.TrackLocalStaticRTP
	ssrc          webrtc.SSRC
	publisher     *peerSession
	pliMu         sync.Mutex
	lastPLI       time.Time
}

type room struct {
	id       string
	maxPeers int
	peers    map[string]*peerSession    // deviceID -> peer
	tracks   map[string]*publishedTrack // trackID -> track
}

// Manager coordinates embedded Pion WebRTC SFU rooms for multi-user voice channels
// (1 to 10 participants). All RTP media payloads are forwarded verbatim as opaque
// packets, preserving client-side WebRTC Encoded Transform (Insertable Streams)
// Media E2EE v4 without server access to plaintext audio/video.
type Manager struct {
	mu             sync.Mutex
	rooms          map[string]*room
	byDevice       map[string]string // deviceID -> roomID
	signal         SignalFunc
	onPeerRemoved  func(roomID, deviceID, reason string)
	log            *slog.Logger
	ice            []webrtc.ICEServer
	iceProvider    func() []webrtc.ICEServer
	api            *webrtc.API
	directMux      bool
	directPublicIP string

	forwardedPackets atomic.Uint64
	forwardedBytes   atomic.Uint64
	plisForwarded    atomic.Uint64
}

// DirectMuxActive reports whether the SFU is running with a direct single-port public
// UDP mux (ICEUDPMux + 1:1 public IPv4), eliminating the need for server-side TURN relays.
// directMux is immutable after NewManager completes, so reading it requires no lock and is
// safe from re-entrant callbacks such as SetICEServersProvider.
func (m *Manager) DirectMuxActive() bool {
	return m != nil && m.directMux
}

// SetOnPeerRemoved registers a callback invoked when the SFU evicts a peer due to transport failure/close.
func (m *Manager) SetOnPeerRemoved(fn func(roomID, deviceID, reason string)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.onPeerRemoved = fn
}

func NewManager(signal SignalFunc, log *slog.Logger, iceServers []webrtc.ICEServer) *Manager {
	if log == nil {
		log = slog.Default()
	}
	if iceServers == nil {
		iceServers = []webrtc.ICEServer{
			{URLs: []string{"stun:stun.l.google.com:19302"}},
		}
	}
	api, directMux, pubIP := buildDefaultWebRTCAPI(log)
	return &Manager{
		rooms:          make(map[string]*room),
		byDevice:       make(map[string]string),
		signal:         signal,
		log:            log,
		ice:            iceServers,
		api:            api,
		directMux:      directMux,
		directPublicIP: pubIP,
	}
}

func buildDefaultWebRTCAPI(log *slog.Logger) (*webrtc.API, bool, string) {
	se := webrtc.SettingEngine{}
	// Prefer IPv4 UDP+TCP so IPv4-only Docker bridges never stall on unreachable link-local IPv6 candidates.
	se.SetNetworkTypes([]webrtc.NetworkType{
		webrtc.NetworkTypeUDP4,
		webrtc.NetworkTypeTCP4,
	})
	// Keep NAT bindings warm every 2s and give transient drops 6s/20s before failing ICE.
	se.SetICETimeouts(6*time.Second, 20*time.Second, 2*time.Second)

	udpMuxBound := false
	muxPort, _ := strconv.Atoi(strings.TrimSpace(os.Getenv("SFU_UDP_PORT")))
	if muxPort > 0 && muxPort <= 65535 {
		if udpConn, err := net.ListenUDP("udp4", &net.UDPAddr{Port: muxPort}); err == nil {
			se.SetICEUDPMux(webrtc.NewICEUDPMux(nil, udpConn))
			udpMuxBound = true
			if log != nil {
				log.Info("sfu single-port ICEUDPMux enabled", "udp_port", muxPort)
			}
		} else if log != nil {
			log.Warn("sfu failed to bind SFU_UDP_PORT; falling back to ephemeral/TURN", "udp_port", muxPort, "err", err)
		}

		// Optional direct ICETCPMux for clients behind strict UDP-blocking firewalls.
		tcpRaw := strings.TrimSpace(os.Getenv("SFU_TCP_PORT"))
		tcpPort := muxPort
		if tcpRaw != "" {
			if parsed, err := strconv.Atoi(tcpRaw); err == nil {
				tcpPort = parsed
			}
		}
		tcpDisabled := strings.EqualFold(strings.TrimSpace(os.Getenv("SFU_TCP_MUX")), "false") ||
			strings.TrimSpace(os.Getenv("SFU_TCP_MUX")) == "0"
		if !tcpDisabled && tcpPort > 0 && tcpPort <= 65535 {
			if tcpLn, err := net.ListenTCP("tcp4", &net.TCPAddr{Port: tcpPort}); err == nil {
				se.SetICETCPMux(webrtc.NewICETCPMux(nil, tcpLn, 8))
				if log != nil {
					log.Info("sfu single-port ICETCPMux enabled", "tcp_port", tcpPort)
				}
			} else if log != nil {
				log.Warn("sfu failed to bind SFU_TCP_PORT; continuing with UDP mux only", "tcp_port", tcpPort, "err", err)
			}
		}
	} else {
		minPort, _ := strconv.Atoi(strings.TrimSpace(os.Getenv("SFU_UDP_MIN_PORT")))
		maxPort, _ := strconv.Atoi(strings.TrimSpace(os.Getenv("SFU_UDP_MAX_PORT")))
		if minPort > 0 && maxPort >= minPort && maxPort <= 65535 {
			if err := se.SetEphemeralUDPPortRange(uint16(minPort), uint16(maxPort)); err != nil && log != nil {
				log.Warn("invalid SFU UDP port range ignored", "min", minPort, "max", maxPort, "err", err)
			}
		}
	}

	directMuxActive := false
	resolvedPublicIP := ""
	natEnv := strings.TrimSpace(os.Getenv("SFU_NAT_1TO1_IP"))
	switch strings.ToLower(natEnv) {
	case "none", "off", "false":
		// Explicitly disabled.
	case "", "auto":
		if udpMuxBound {
			stunAddrs := make([]string, 0, 3)
			if th := strings.TrimSpace(os.Getenv("TURN_HOST")); th != "" && th != "localhost" && th != "127.0.0.1" {
				tp := strings.TrimSpace(os.Getenv("TURN_PORT"))
				if tp == "" {
					tp = "3478"
				}
				stunAddrs = append(stunAddrs, net.JoinHostPort(th, tp))
			}
			stunAddrs = append(stunAddrs, "stun.l.google.com:19302", "stun.cloudflare.com:3478")
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			pubIP, err := DiscoverPublicIPv4(ctx, stunAddrs)
			cancel()
			if err == nil && pubIP != "" {
				se.SetNAT1To1IPs([]string{pubIP}, webrtc.ICECandidateTypeHost)
				directMuxActive = true
				resolvedPublicIP = pubIP
				if log != nil {
					log.Info("sfu auto-discovered public IPv4 for direct ICEUDPMux", "public_ip", pubIP, "udp_port", muxPort)
				}
			} else if log != nil {
				log.Warn("sfu public IPv4 auto-discovery failed; falling back to STUN/TURN", "err", err)
			}
		}
	default:
		if parsed := net.ParseIP(natEnv); parsed != nil && parsed.To4() != nil {
			se.SetNAT1To1IPs([]string{parsed.To4().String()}, webrtc.ICECandidateTypeHost)
			resolvedPublicIP = parsed.To4().String()
			directMuxActive = udpMuxBound
			if log != nil {
				log.Info("sfu configured explicit SFU_NAT_1TO1_IP", "public_ip", resolvedPublicIP, "direct_mux", directMuxActive)
			}
		} else if log != nil {
			log.Warn("sfu ignoring invalid SFU_NAT_1TO1_IP", "value", natEnv)
		}
	}
	return webrtc.NewAPI(webrtc.WithSettingEngine(se)), directMuxActive, resolvedPublicIP
}

// SetICEServers updates ICE/STUN/TURN configuration for newly created SFU PeerConnections.
func (m *Manager) SetICEServers(servers []webrtc.ICEServer) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.iceProvider = nil
	if len(servers) == 0 {
		m.ice = []webrtc.ICEServer{}
		return
	}
	cp := make([]webrtc.ICEServer, len(servers))
	copy(cp, servers)
	m.ice = cp
}

// SetICEServersProvider registers a callback that produces fresh STUN/TURN ICE servers
// (including short-lived HMAC-SHA1 TURN credentials) for every newly created SFU PeerConnection.
func (m *Manager) SetICEServersProvider(fn func() []webrtc.ICEServer) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.iceProvider = fn
}

func (m *Manager) resolveICEServers() []webrtc.ICEServer {
	m.mu.Lock()
	provider := m.iceProvider
	fallback := make([]webrtc.ICEServer, len(m.ice))
	copy(fallback, m.ice)
	m.mu.Unlock()

	if provider != nil {
		if provided := provider(); len(provided) > 0 {
			cp := make([]webrtc.ICEServer, len(provided))
			copy(cp, provided)
			return cp
		}
	}
	return fallback
}

// SetWebRTCAPI allows tests or deployment configs to inject a custom Pion WebRTC API (e.g., VNet / SettingEngine).
func (m *Manager) SetWebRTCAPI(api *webrtc.API) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.api = api
}

func validRoomID(id string) bool {
	if len(id) == 0 || len(id) > 64 {
		return false
	}
	for _, r := range id {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

func (m *Manager) newPeerConnection(ice []webrtc.ICEServer) (*webrtc.PeerConnection, error) {
	m.mu.Lock()
	api := m.api
	m.mu.Unlock()
	cfg := webrtc.Configuration{
		ICEServers:   ice,
		BundlePolicy: webrtc.BundlePolicyMaxBundle,
	}
	if api != nil {
		return api.NewPeerConnection(cfg)
	}
	return webrtc.NewPeerConnection(cfg)
}

// Join admits a peer into an SFU room using the default participant cap (10).
func (m *Manager) Join(roomID, userID, deviceID, offerSDP string) (string, int, error) {
	return m.JoinWithLimit(roomID, userID, deviceID, offerSDP, MaxParticipantsPerRoom)
}

// JoinWithLimit admits a peer into an SFU room using the client's SDP offer and returns an SDP answer.
// Callers must send sfu.answer to the client and then invoke OnJoinAnswerSent so trickle ICE
// candidates and follow-up renegotiation offers for existing room tracks arrive strictly after sfu.answer.
func (m *Manager) JoinWithLimit(roomID, userID, deviceID, offerSDP string, maxPeers int) (string, int, error) {
	if !validRoomID(roomID) || deviceID == "" || offerSDP == "" {
		return "", 0, ErrInvalidRoom
	}
	if maxPeers <= 0 || maxPeers > MaxParticipantsPerRoom {
		maxPeers = MaxParticipantsPerRoom
	}

	// Clean up any prior room session for this device, and evict any other device of the same user in this room.
	m.RemoveDevice(deviceID)
	if userID != "" {
		m.RemoveUserInRoomExcept(roomID, userID, deviceID)
	}

	// Pre-check room & participant capacity BEFORE allocating WebRTC resources.
	m.mu.Lock()
	if rm, exists := m.rooms[roomID]; exists {
		limit := rm.maxPeers
		if limit <= 0 || limit > MaxParticipantsPerRoom {
			limit = maxPeers
		}
		if len(rm.peers) >= limit {
			m.mu.Unlock()
			return "", 0, ErrRoomFull
		}
	} else if len(m.rooms) >= MaxRooms {
		m.mu.Unlock()
		return "", 0, ErrTooManyRoom
	}
	m.mu.Unlock()

	ice := m.resolveICEServers()
	pc, err := m.newPeerConnection(ice)
	if err != nil {
		return "", 0, err
	}

	peer := &peerSession{
		userID:      userID,
		deviceID:    deviceID,
		roomID:      roomID,
		pc:          pc,
		senders:     make(map[string]*webrtc.RTPSender),
		iceBuffered: true,
		iceState:    "new",
		connState:   "new",
		doneCh:      make(chan struct{}),
	}

	pc.OnICECandidate(func(c *webrtc.ICECandidate) {
		if c == nil || m.signal == nil {
			return
		}
		m.log.Debug("sfu ice candidate gathered", "room_id", roomID, "device_id", deviceID, "type", c.Typ.String(), "protocol", c.Protocol.String())
		init := c.ToJSON()
		peer.mu.Lock()
		if peer.closed {
			peer.mu.Unlock()
			return
		}
		if peer.iceBuffered {
			peer.pendingICE = append(peer.pendingICE, init)
			peer.mu.Unlock()
			return
		}
		peer.mu.Unlock()
		m.signal(deviceID, "sfu.ice", map[string]any{
			"room_id":   roomID,
			"candidate": init,
		})
	})

	pc.OnICEConnectionStateChange(func(state webrtc.ICEConnectionState) {
		pairStr := ""
		if state == webrtc.ICEConnectionStateConnected || state == webrtc.ICEConnectionStateCompleted {
			if sctp := pc.SCTP(); sctp != nil {
				if tr := sctp.Transport(); tr != nil {
					if iceTr := tr.ICETransport(); iceTr != nil {
						if pair, err := iceTr.GetSelectedCandidatePair(); err == nil && pair != nil && pair.Local != nil && pair.Remote != nil {
							pairStr = fmt.Sprintf("%s/%s <-> %s/%s",
								pair.Local.Typ.String(), pair.Local.Protocol.String(),
								pair.Remote.Typ.String(), pair.Remote.Protocol.String())
						}
					}
				}
			}
		}
		peer.mu.Lock()
		peer.iceState = state.String()
		if pairStr != "" {
			peer.selectedPair = pairStr
		}
		peer.mu.Unlock()
		if pairStr != "" {
			m.log.Info("sfu ice connection state", "room_id", roomID, "device_id", deviceID, "state", state.String(), "pair", pairStr, "direct_mux", m.DirectMuxActive())
		} else {
			m.log.Info("sfu ice connection state", "room_id", roomID, "device_id", deviceID, "state", state.String())
		}
		m.sendPeerTelemetry(roomID, peer)
	})

	pc.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		m.log.Info("sfu peer connection state", "room_id", roomID, "device_id", deviceID, "state", state.String())
		peer.mu.Lock()
		peer.connState = state.String()
		switch state {
		case webrtc.PeerConnectionStateConnected, webrtc.PeerConnectionStateConnecting:
			if peer.failTimer != nil {
				peer.failTimer.Stop()
				peer.failTimer = nil
			}
		case webrtc.PeerConnectionStateFailed:
			// Give client ICE restart a bounded grace window before evicting so sfu.offer restart succeeds cleanly.
			if !peer.closed && peer.failTimer == nil {
				peer.failTimer = time.AfterFunc(iceFailEvictionGrace, func() {
					m.evictTransportFailure(roomID, deviceID, peer, "ice_failed")
				})
			}
		case webrtc.PeerConnectionStateClosed:
			peer.mu.Unlock()
			go m.evictTransportFailure(roomID, deviceID, peer, "connection_closed")
			return
		}
		peer.mu.Unlock()
		m.sendPeerTelemetry(roomID, peer)
	})

	pc.OnTrack(func(remote *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		m.handleRemoteTrack(roomID, peer, remote)
	})

	// Complete initial offer/answer handshake BEFORE registering peer in room map,
	// preventing SDP glare with concurrent publisher tracks and respecting RFC 3264 m-line rules.
	peer.mu.Lock()
	if err := pc.SetRemoteDescription(webrtc.SessionDescription{
		Type: webrtc.SDPTypeOffer,
		SDP:  offerSDP,
	}); err != nil {
		peer.closed = true
		peer.pc = nil
		peer.mu.Unlock()
		_ = pc.Close()
		return "", 0, err
	}
	answer, err := pc.CreateAnswer(nil)
	if err != nil {
		peer.closed = true
		peer.pc = nil
		peer.mu.Unlock()
		_ = pc.Close()
		return "", 0, err
	}
	if err := pc.SetLocalDescription(answer); err != nil {
		peer.closed = true
		peer.pc = nil
		peer.mu.Unlock()
		_ = pc.Close()
		return "", 0, err
	}
	peer.mu.Unlock()

	m.mu.Lock()
	rm, exists := m.rooms[roomID]
	if !exists {
		if len(m.rooms) >= MaxRooms {
			m.mu.Unlock()
			peer.mu.Lock()
			peer.closed = true
			peer.pc = nil
			peer.mu.Unlock()
			_ = pc.Close()
			return "", 0, ErrTooManyRoom
		}
		rm = &room{
			id:       roomID,
			maxPeers: maxPeers,
			peers:    make(map[string]*peerSession),
			tracks:   make(map[string]*publishedTrack),
		}
		m.rooms[roomID] = rm
	}
	limit := rm.maxPeers
	if limit <= 0 || limit > MaxParticipantsPerRoom {
		limit = maxPeers
	}
	if len(rm.peers) >= limit {
		m.mu.Unlock()
		peer.mu.Lock()
		peer.closed = true
		peer.pc = nil
		peer.mu.Unlock()
		_ = pc.Close()
		return "", 0, ErrRoomFull
	}
	rm.peers[deviceID] = peer
	m.byDevice[deviceID] = roomID
	peerCount := len(rm.peers)
	m.mu.Unlock()

	go m.peerTelemetryLoop(roomID, peer)

	return answer.SDP, peerCount, nil
}

func (m *Manager) sendPeerTelemetry(roomID string, peer *peerSession) {
	if m.signal == nil || peer == nil {
		return
	}
	peer.mu.Lock()
	if peer.closed || peer.iceBuffered {
		peer.mu.Unlock()
		return
	}
	iceState := peer.iceState
	connState := peer.connState
	selectedPair := peer.selectedPair
	devID := peer.deviceID
	sendersCount := len(peer.senders)
	peer.mu.Unlock()

	m.mu.Lock()
	activePeers := 0
	activeTracks := 0
	if rm, ok := m.rooms[roomID]; ok {
		activePeers = len(rm.peers)
		activeTracks = len(rm.tracks)
	}
	directMux := m.directMux
	m.mu.Unlock()

	m.signal(devID, "sfu.telemetry", map[string]any{
		"room_id":           roomID,
		"ice_state":         iceState,
		"conn_state":        connState,
		"selected_pair":     selectedPair,
		"direct_mux":        directMux,
		"rx_packets":        peer.rxPackets.Load(),
		"rx_bytes":          peer.rxBytes.Load(),
		"forwarded_packets": m.forwardedPackets.Load(),
		"senders_count":     sendersCount,
		"active_peers":      activePeers,
		"active_tracks":     activeTracks,
	})
}

func (m *Manager) peerTelemetryLoop(roomID string, peer *peerSession) {
	ticker := time.NewTicker(peerTelemetryInterval)
	defer ticker.Stop()
	for {
		select {
		case <-peer.doneCh:
			return
		case <-ticker.C:
			m.sendPeerTelemetry(roomID, peer)
		}
	}
}

// OnJoinAnswerSent flushes any buffered server ICE candidates and triggers a single
// renegotiation offer containing all currently active tracks from other room participants.
func (m *Manager) OnJoinAnswerSent(roomID, deviceID string) {
	m.mu.Lock()
	rm, ok := m.rooms[roomID]
	var peer *peerSession
	var existingTracks []*publishedTrack
	if ok {
		peer = rm.peers[deviceID]
		if peer != nil {
			existingTracks = make([]*publishedTrack, 0, len(rm.tracks))
			for _, pt := range rm.tracks {
				if pt.ownerDeviceID != deviceID {
					existingTracks = append(existingTracks, pt)
				}
			}
		}
	}
	m.mu.Unlock()
	if peer == nil {
		return
	}

	peer.mu.Lock()
	if peer.closed || peer.pc == nil {
		peer.mu.Unlock()
		return
	}
	peer.iceBuffered = false
	buffered := peer.pendingICE
	peer.pendingICE = nil

	addedTracks := make([]*publishedTrack, 0, len(existingTracks))
	for _, pt := range existingTracks {
		if _, already := peer.senders[pt.track.ID()]; already {
			continue
		}
		if sender, addErr := peer.pc.AddTrack(pt.track); addErr == nil {
			peer.senders[pt.track.ID()] = sender
			addedTracks = append(addedTracks, pt)
			go m.forwardSubscriberRTCP(sender, pt)
			m.requestPLI(pt)
		}
	}
	if len(addedTracks) > 0 {
		peer.needsRenegotiation = true
	}
	offer := m.prepareOfferLocked(peer)
	peer.mu.Unlock()

	if m.signal != nil {
		for _, cand := range buffered {
			m.signal(deviceID, "sfu.ice", map[string]any{
				"room_id":   roomID,
				"candidate": cand,
			})
		}
		for _, pt := range addedTracks {
			m.signal(deviceID, "sfu.track_meta", map[string]any{
				"room_id":   roomID,
				"track_id":  pt.track.ID(),
				"stream_id": pt.track.StreamID(),
				"user_id":   pt.ownerUserID,
				"device_id": pt.ownerDeviceID,
				"kind":      pt.kind,
			})
		}
		if offer != nil {
			m.signal(deviceID, "sfu.offer", map[string]any{
				"room_id": roomID,
				"sdp":     offer.SDP,
				"type":    offer.Type.String(),
			})
		}
	}
}

// HandleOffer processes a client-initiated SDP renegotiation offer (e.g., adding/removing camera,
// screen share, or ICE restart) with rollback handling for SDP glare.
// Callers should send sfu.answer to the client and then invoke FlushPendingRenegotiation.
func (m *Manager) HandleOffer(roomID, deviceID, offerSDP string) (string, error) {
	if offerSDP == "" {
		return "", ErrInvalidRoom
	}
	m.mu.Lock()
	rm, ok := m.rooms[roomID]
	var peer *peerSession
	if ok {
		peer = rm.peers[deviceID]
	}
	m.mu.Unlock()
	if peer == nil {
		return "", ErrPeerMissing
	}

	peer.mu.Lock()
	defer peer.mu.Unlock()
	if peer.closed || peer.pc == nil {
		return "", ErrPeerMissing
	}
	// Cancel any pending ICE failure eviction while the client is actively renegotiating / restarting ICE.
	if peer.failTimer != nil {
		peer.failTimer.Stop()
		peer.failTimer = nil
	}
	if peer.pc.SignalingState() == webrtc.SignalingStateHaveLocalOffer {
		// Client offer takes precedence during glare; mark renegotiation needed so any
		// server-side tracks added in the rolled-back offer are re-offered cleanly after answer.
		if err := peer.pc.SetLocalDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeRollback}); err != nil {
			return "", err
		}
		peer.needsRenegotiation = true
	}
	if err := peer.pc.SetRemoteDescription(webrtc.SessionDescription{
		Type: webrtc.SDPTypeOffer,
		SDP:  offerSDP,
	}); err != nil {
		return "", err
	}
	answer, err := peer.pc.CreateAnswer(nil)
	if err != nil {
		return "", err
	}
	if err := peer.pc.SetLocalDescription(answer); err != nil {
		return "", err
	}
	return answer.SDP, nil
}

// FlushPendingRenegotiation sends a queued server-initiated SDP offer if tracks changed during glare.
func (m *Manager) FlushPendingRenegotiation(roomID, deviceID string) {
	m.mu.Lock()
	rm, ok := m.rooms[roomID]
	var peer *peerSession
	if ok {
		peer = rm.peers[deviceID]
	}
	m.mu.Unlock()
	if peer == nil {
		return
	}
	peer.mu.Lock()
	offer := m.prepareOfferLocked(peer)
	peer.mu.Unlock()
	if offer != nil && m.signal != nil {
		m.signal(deviceID, "sfu.offer", map[string]any{
			"room_id": roomID,
			"sdp":     offer.SDP,
			"type":    offer.Type.String(),
		})
	}
}

func (m *Manager) requestPLI(pt *publishedTrack) {
	if pt == nil || pt.publisher == nil || pt.ssrc == 0 || pt.kind != "video" {
		return
	}
	now := time.Now()
	pt.pliMu.Lock()
	if !pt.lastPLI.IsZero() && now.Sub(pt.lastPLI) < pliRateLimitInterval {
		pt.pliMu.Unlock()
		return
	}
	pt.lastPLI = now
	pt.pliMu.Unlock()

	pt.publisher.mu.Lock()
	pc := pt.publisher.pc
	closed := pt.publisher.closed
	pt.publisher.mu.Unlock()
	if closed || pc == nil {
		return
	}
	if err := pc.WriteRTCP([]rtcp.Packet{&rtcp.PictureLossIndication{MediaSSRC: uint32(pt.ssrc)}}); err == nil {
		m.plisForwarded.Add(1)
	}
}

func (m *Manager) handleRemoteTrack(roomID string, publisher *peerSession, remote *webrtc.TrackRemote) {
	trackID := publisher.deviceID + "-" + remote.ID()
	streamID := publisher.userID
	if streamID == "" {
		streamID = publisher.deviceID
	}
	localTrack, err := webrtc.NewTrackLocalStaticRTP(remote.Codec().RTPCodecCapability, trackID, streamID)
	if err != nil {
		m.log.Warn("sfu failed to create local forwarding track", "room_id", roomID, "err", err)
		return
	}

	kind := "audio"
	if remote.Kind() == webrtc.RTPCodecTypeVideo {
		kind = "video"
	}
	pt := &publishedTrack{
		ownerDeviceID: publisher.deviceID,
		ownerUserID:   publisher.userID,
		kind:          kind,
		track:         localTrack,
		ssrc:          remote.SSRC(),
		publisher:     publisher,
	}

	m.mu.Lock()
	rm, ok := m.rooms[roomID]
	if !ok || rm.peers[publisher.deviceID] != publisher {
		m.mu.Unlock()
		return
	}
	rm.tracks[trackID] = pt
	subscribers := make([]*peerSession, 0, len(rm.peers))
	for devID, p := range rm.peers {
		if devID != publisher.deviceID {
			subscribers = append(subscribers, p)
		}
	}
	m.mu.Unlock()

	for _, sub := range subscribers {
		m.attachPublishedTrackAndRenegotiate(roomID, sub, pt)
	}

	// Request initial keyframes for video streams safely without racing PeerConnection close.
	if remote.Kind() == webrtc.RTPCodecTypeVideo {
		ssrc := remote.SSRC()
		go func() {
			ticker := time.NewTicker(3 * time.Second)
			defer ticker.Stop()
			for i := 0; i < 2; i++ {
				publisher.mu.Lock()
				pc := publisher.pc
				closed := publisher.closed
				publisher.mu.Unlock()
				if closed || pc == nil {
					return
				}
				if err := pc.WriteRTCP([]rtcp.Packet{
					&rtcp.PictureLossIndication{MediaSSRC: uint32(ssrc)},
				}); err != nil {
					return
				}
				m.plisForwarded.Add(1)
				<-ticker.C
			}
		}()
	}

	// Forward opaque RTP packets directly — zero payload inspection or decryption (Media E2EE v4 safe).
	buf := make([]byte, rtpForwardBufSize)
	for {
		n, _, readErr := remote.Read(buf)
		if readErr != nil {
			if !errors.Is(readErr, io.EOF) {
				m.log.Debug("sfu remote track read ended", "room_id", roomID, "track_id", trackID, "err", readErr)
			}
			break
		}
		if _, writeErr := localTrack.Write(buf[:n]); writeErr != nil && !errors.Is(writeErr, io.ErrClosedPipe) {
			m.log.Debug("sfu track write ended", "room_id", roomID, "track_id", trackID, "err", writeErr)
			break
		}
		publisher.rxPackets.Add(1)
		publisher.rxBytes.Add(uint64(n))
		m.forwardedPackets.Add(1)
		m.forwardedBytes.Add(uint64(n))
	}

	m.removePublishedTrack(roomID, trackID)
}

// prepareOfferLocked creates and sets a local SDP offer if renegotiation is needed and the peer is stable.
// Caller must hold peer.mu.
func (m *Manager) prepareOfferLocked(peer *peerSession) *webrtc.SessionDescription {
	if peer.closed || peer.pc == nil || peer.iceBuffered || !peer.needsRenegotiation {
		return nil
	}
	if peer.pc.SignalingState() != webrtc.SignalingStateStable {
		return nil
	}
	offer, err := peer.pc.CreateOffer(nil)
	if err != nil {
		return nil
	}
	if err := peer.pc.SetLocalDescription(offer); err != nil {
		return nil
	}
	peer.needsRenegotiation = false
	return &offer
}

func (m *Manager) attachTrackAndRenegotiate(roomID string, sub *peerSession, track *webrtc.TrackLocalStaticRTP) {
	m.attachPublishedTrackAndRenegotiate(roomID, sub, &publishedTrack{
		track: track,
		kind:  "video",
	})
}

func (m *Manager) attachPublishedTrackAndRenegotiate(roomID string, sub *peerSession, pt *publishedTrack) {
	if pt == nil || pt.track == nil {
		return
	}
	sub.mu.Lock()
	if sub.closed || sub.pc == nil {
		sub.mu.Unlock()
		return
	}
	if _, already := sub.senders[pt.track.ID()]; already {
		sub.mu.Unlock()
		return
	}
	sender, err := sub.pc.AddTrack(pt.track)
	if err != nil {
		sub.mu.Unlock()
		return
	}
	sub.senders[pt.track.ID()] = sender
	go m.forwardSubscriberRTCP(sender, pt)
	sub.needsRenegotiation = true
	offer := m.prepareOfferLocked(sub)
	devID := sub.deviceID
	sub.mu.Unlock()

	if m.signal != nil {
		if pt.ownerDeviceID != "" {
			m.signal(devID, "sfu.track_meta", map[string]any{
				"room_id":   roomID,
				"track_id":  pt.track.ID(),
				"stream_id": pt.track.StreamID(),
				"user_id":   pt.ownerUserID,
				"device_id": pt.ownerDeviceID,
				"kind":      pt.kind,
			})
		}
		if offer != nil {
			m.signal(devID, "sfu.offer", map[string]any{
				"room_id": roomID,
				"sdp":     offer.SDP,
				"type":    offer.Type.String(),
			})
		}
	}
}

func (m *Manager) removePublishedTrack(roomID, trackID string) {
	m.mu.Lock()
	rm, ok := m.rooms[roomID]
	if !ok {
		m.mu.Unlock()
		return
	}
	delete(rm.tracks, trackID)
	peers := make([]*peerSession, 0, len(rm.peers))
	for _, p := range rm.peers {
		peers = append(peers, p)
	}
	m.mu.Unlock()

	for _, p := range peers {
		p.mu.Lock()
		var offer *webrtc.SessionDescription
		if sender, exists := p.senders[trackID]; exists && !p.closed && p.pc != nil {
			_ = p.pc.RemoveTrack(sender)
			delete(p.senders, trackID)
			p.needsRenegotiation = true
			offer = m.prepareOfferLocked(p)
		}
		devID := p.deviceID
		p.mu.Unlock()

		if offer != nil && m.signal != nil {
			m.signal(devID, "sfu.offer", map[string]any{
				"room_id": roomID,
				"sdp":     offer.SDP,
				"type":    offer.Type.String(),
			})
		}
	}
}

// HandleAnswer applies a subscriber's SDP answer after server-initiated renegotiation
// and immediately dispatches any queued follow-up renegotiation offer.
func (m *Manager) HandleAnswer(roomID, deviceID, answerSDP string) error {
	m.mu.Lock()
	rm, ok := m.rooms[roomID]
	var peer *peerSession
	if ok {
		peer = rm.peers[deviceID]
	}
	m.mu.Unlock()
	if peer == nil {
		return ErrPeerMissing
	}
	peer.mu.Lock()
	if peer.closed || peer.pc == nil {
		peer.mu.Unlock()
		return ErrPeerMissing
	}
	err := peer.pc.SetRemoteDescription(webrtc.SessionDescription{
		Type: webrtc.SDPTypeAnswer,
		SDP:  answerSDP,
	})
	var nextOffer *webrtc.SessionDescription
	if err == nil {
		nextOffer = m.prepareOfferLocked(peer)
	}
	peer.mu.Unlock()

	if nextOffer != nil && m.signal != nil {
		m.signal(deviceID, "sfu.offer", map[string]any{
			"room_id": roomID,
			"sdp":     nextOffer.SDP,
			"type":    nextOffer.Type.String(),
		})
	}
	return err
}

// AddICECandidate delivers a trickle ICE candidate from a client to its SFU PeerConnection.
func (m *Manager) AddICECandidate(roomID, deviceID string, cand webrtc.ICECandidateInit) error {
	m.mu.Lock()
	rm, ok := m.rooms[roomID]
	var peer *peerSession
	if ok {
		peer = rm.peers[deviceID]
	}
	m.mu.Unlock()
	if peer == nil {
		return ErrPeerMissing
	}
	peer.mu.Lock()
	defer peer.mu.Unlock()
	if peer.closed || peer.pc == nil {
		return ErrPeerMissing
	}
	return peer.pc.AddICECandidate(cand)
}

// Leave removes a device from a specific SFU room and notifies remaining peers.
func (m *Manager) Leave(roomID, deviceID string) {
	m.leaveIfSame(roomID, deviceID, nil)
}

func (m *Manager) evictTransportFailure(roomID, deviceID string, expected *peerSession, reason string) {
	if !m.leaveIfSame(roomID, deviceID, expected) {
		return
	}
	m.mu.Lock()
	cb := m.onPeerRemoved
	m.mu.Unlock()
	if cb != nil {
		cb(roomID, deviceID, reason)
	}
	if m.signal != nil {
		m.signal(deviceID, "sfu.rejoin_required", map[string]any{
			"room_id": roomID,
			"reason":  reason,
		})
	}
}

func (m *Manager) leaveIfSame(roomID, deviceID string, expected *peerSession) bool {
	m.mu.Lock()
	rm, ok := m.rooms[roomID]
	if !ok {
		m.mu.Unlock()
		return false
	}
	peer, exists := rm.peers[deviceID]
	if !exists || (expected != nil && peer != expected) {
		m.mu.Unlock()
		return false
	}
	delete(rm.peers, deviceID)
	if m.byDevice[deviceID] == roomID {
		delete(m.byDevice, deviceID)
	}
	var ownedTracks []string
	for tid, pt := range rm.tracks {
		if pt.ownerDeviceID == deviceID {
			ownedTracks = append(ownedTracks, tid)
			delete(rm.tracks, tid)
		}
	}
	remaining := make([]string, 0, len(rm.peers))
	for devID := range rm.peers {
		remaining = append(remaining, devID)
	}
	if len(rm.peers) == 0 {
		delete(m.rooms, roomID)
	}
	m.mu.Unlock()

	peer.mu.Lock()
	peer.closed = true
	peer.closeDoneLocked()
	if peer.failTimer != nil {
		peer.failTimer.Stop()
		peer.failTimer = nil
	}
	pc := peer.pc
	peer.pc = nil
	peer.pendingICE = nil
	peer.mu.Unlock()
	if pc != nil {
		_ = pc.Close()
	}

	for _, tid := range ownedTracks {
		m.removePublishedTrack(roomID, tid)
	}
	if m.signal != nil {
		for _, devID := range remaining {
			m.signal(devID, "sfu.peer_left", map[string]any{
				"room_id":    roomID,
				"user_id":    peer.userID,
				"device_id":  deviceID,
				"peer_count": len(remaining),
			})
		}
	}
	return true
}

// RemoveDevice cleans up any SFU room membership when a client disconnects from WebSocket.
func (m *Manager) RemoveDevice(deviceID string) {
	m.mu.Lock()
	roomID := m.byDevice[deviceID]
	m.mu.Unlock()
	if roomID != "" {
		m.Leave(roomID, deviceID)
	}
}

// EvictRoom forcefully disconnects all participants in an SFU room (e.g., when a voice channel is deleted).
func (m *Manager) EvictRoom(roomID string) {
	m.mu.Lock()
	rm, ok := m.rooms[roomID]
	if !ok {
		m.mu.Unlock()
		return
	}
	devIDs := make([]string, 0, len(rm.peers))
	for devID := range rm.peers {
		devIDs = append(devIDs, devID)
	}
	m.mu.Unlock()

	for _, devID := range devIDs {
		m.Leave(roomID, devID)
		if m.signal != nil {
			m.signal(devID, "sfu.evicted", map[string]any{
				"room_id": roomID,
				"reason":  "channel_closed",
			})
		}
	}
}

// EvictUserFromRoom disconnects all devices of a specific user from an SFU room (e.g., on ACL revocation).
func (m *Manager) EvictUserFromRoom(roomID, userID string) {
	m.mu.Lock()
	rm, ok := m.rooms[roomID]
	if !ok {
		m.mu.Unlock()
		return
	}
	var devIDs []string
	for devID, p := range rm.peers {
		if p.userID == userID {
			devIDs = append(devIDs, devID)
		}
	}
	m.mu.Unlock()

	for _, devID := range devIDs {
		m.Leave(roomID, devID)
		if m.signal != nil {
			m.signal(devID, "sfu.evicted", map[string]any{
				"room_id": roomID,
				"reason":  "access_revoked",
			})
		}
	}
}

// RemoveUserInRoomExcept disconnects any OTHER device of the same user inside roomID
// so one user can never hold duplicate concurrent SFU peer sessions in the same room.
func (m *Manager) RemoveUserInRoomExcept(roomID, userID, keepDeviceID string) []string {
	if roomID == "" || userID == "" {
		return nil
	}
	m.mu.Lock()
	var devIDs []string
	if rm, ok := m.rooms[roomID]; ok {
		for devID, p := range rm.peers {
			if p.userID == userID && devID != keepDeviceID {
				devIDs = append(devIDs, devID)
			}
		}
	}
	m.mu.Unlock()

	for _, devID := range devIDs {
		m.Leave(roomID, devID)
		if m.signal != nil {
			m.signal(devID, "sfu.evicted", map[string]any{
				"room_id": roomID,
				"reason":  "connected_elsewhere",
			})
		}
	}
	return devIDs
}

// CloseAll cleanly terminates every active SFU PeerConnection (called on graceful server shutdown).
func (m *Manager) CloseAll() {
	m.mu.Lock()
	var pcs []*webrtc.PeerConnection
	for _, rm := range m.rooms {
		for _, peer := range rm.peers {
			peer.mu.Lock()
			peer.closed = true
			peer.closeDoneLocked()
			if peer.failTimer != nil {
				peer.failTimer.Stop()
				peer.failTimer = nil
			}
			if peer.pc != nil {
				pcs = append(pcs, peer.pc)
				peer.pc = nil
			}
			peer.pendingICE = nil
			peer.mu.Unlock()
		}
	}
	m.rooms = make(map[string]*room)
	m.byDevice = make(map[string]string)
	m.mu.Unlock()

	for _, pc := range pcs {
		_ = pc.Close()
	}
}

// RoomStats returns active room IDs mapped to participant counts.
func (m *Manager) RoomStats() map[string]int {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[string]int, len(m.rooms))
	for id, rm := range m.rooms {
		out[id] = len(rm.peers)
	}
	return out
}

// Metrics returns real-time operational counters for SFU observability and load verification.
func (m *Manager) Metrics() MetricsSnapshot {
	m.mu.Lock()
	activeRooms := len(m.rooms)
	activePeers := 0
	activeTracks := 0
	for _, rm := range m.rooms {
		activePeers += len(rm.peers)
		activeTracks += len(rm.tracks)
	}
	m.mu.Unlock()
	return MetricsSnapshot{
		ActiveRooms:      activeRooms,
		ActivePeers:      activePeers,
		ActiveTracks:     activeTracks,
		ForwardedPackets: m.forwardedPackets.Load(),
		ForwardedBytes:   m.forwardedBytes.Load(),
		PLIsForwarded:    m.plisForwarded.Load(),
	}
}

// forwardSubscriberRTCP drains RTCP from a subscriber's RTPSender and forwards keyframe requests
// (PLI / FIR) back to the track's publisher with rate limiting.
func (m *Manager) forwardSubscriberRTCP(sender *webrtc.RTPSender, pt *publishedTrack) {
	for {
		pkts, _, err := sender.ReadRTCP()
		if err != nil {
			return
		}
		if pt == nil || pt.kind != "video" {
			continue
		}
		for _, pkt := range pkts {
			switch pkt.(type) {
			case *rtcp.PictureLossIndication, *rtcp.FullIntraRequest:
				m.requestPLI(pt)
			}
		}
	}
}

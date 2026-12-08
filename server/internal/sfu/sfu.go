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
	ErrRoomFull       = errors.New("sfu room participant limit reached")
	ErrTooManyRoom    = errors.New("sfu maximum rooms reached")
	ErrPeerMissing    = errors.New("sfu peer not found in room")
	ErrInvalidRoom    = errors.New("invalid sfu room id")
	ErrJoinSuperseded = errors.New("sfu join superseded")
)

// SignalFunc sends an SFU signaling message back to a connected device over WebSocket.
type SignalFunc func(deviceID, eventType string, payload map[string]any)

// PeerICEFunc carries the producer's exact peer identity outside the wire payload.
type PeerICEFunc func(roomID, deviceID string, ref PeerRef, candidate webrtc.ICECandidateInit)

// PeerOfferFunc carries the peer incarnation that produced the server offer.
type PeerOfferFunc func(roomID, deviceID string, ref PeerRef, offer webrtc.SessionDescription)

// PeerTelemetryFunc binds a captured telemetry snapshot to its producing peer.
type PeerTelemetryFunc func(roomID, deviceID string, ref PeerRef, payload map[string]any)

// PeerTrackMetaFunc binds metadata to the original subscriber and published track.
type PeerTrackMetaFunc func(roomID, deviceID string, ref PeerRef, source TrackRef, payload map[string]any)

// PeerLeftFunc carries the remaining recipient's incarnation at peer removal.
type PeerLeftFunc func(roomID, deviceID string, ref PeerRef, payload map[string]any)

// MetricsSnapshot captures live SFU operational telemetry.
type MetricsSnapshot struct {
	ActiveRooms      int    `json:"active_rooms"`
	ActivePeers      int    `json:"active_peers"`
	ActiveTracks     int    `json:"active_tracks"`
	ForwardedPackets uint64 `json:"forwarded_packets"`
	ForwardedBytes   uint64 `json:"forwarded_bytes"`
	PLIsForwarded    uint64 `json:"plis_forwarded"`
}

// PeerRef identifies the exact peer incarnation admitted by the Manager.
// The zero value is invalid. No peer state is exposed to the caller.
type PeerRef struct {
	peer *peerSession
}

// IsCurrentPeer checks the captured incarnation, not merely a reused room
// or device ID. It does not hold a lock across the caller's delivery.
func (m *Manager) IsCurrentPeer(ref PeerRef, roomID, userID, deviceID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	rm := m.rooms[roomID]
	return ref.peer != nil && rm != nil && m.byDevice[deviceID] == roomID &&
		rm.peers[deviceID] == ref.peer && ref.peer.userID == userID
}

// IsCurrentPeerForSession additionally binds delivery to the immutable
// admitting credential of the captured peer. An empty hash is not a wildcard.
func (m *Manager) IsCurrentPeerForSession(ref PeerRef, roomID, userID, deviceID, sessionHash string) bool {
	return ref.peer != nil && m.peerForSignal(roomID, deviceID, &peerSignalAuthority{userID: userID, sessionHash: sessionHash}) == ref.peer
}

// IsRemovedPeerForSession checks the immutable admitting principal and
// absence of a currently indexed peer for the device. Callers must supply
// a ref captured by a successful removal, not a newly negotiated ref.
func (m *Manager) IsRemovedPeerForSession(ref PeerRef, roomID, userID, deviceID, sessionHash string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := ref.peer
	return p != nil && p.roomID == roomID && p.userID == userID && p.deviceID == deviceID &&
		p.sessionHash == sessionHash && m.byDevice[deviceID] == ""
}

// TrackRef identifies one published track incarnation, not a reused wire ID.
// The zero value is invalid. Track and publisher state remain internal.
type TrackRef struct {
	track *publishedTrack
}

// IsCurrentTrack checks publication and publisher membership in one Manager
// snapshot. It does not hold a lock across the caller's network write.
func (m *Manager) IsCurrentTrack(ref TrackRef, roomID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.isCurrentTrackLocked(ref.track, roomID)
}

// Caller holds m.mu.
func (m *Manager) isCurrentTrackLocked(pt *publishedTrack, roomID string) bool {
	rm := m.rooms[roomID]
	return rm != nil && pt != nil && pt.track != nil && pt.publisher != nil &&
		rm.tracks[pt.track.ID()] == pt &&
		m.byDevice[pt.ownerDeviceID] == roomID &&
		rm.peers[pt.ownerDeviceID] == pt.publisher &&
		pt.publisher.userID == pt.ownerUserID
}

// CurrentTrackSource returns the immutable authority of the exact publisher.
// The session hash is internal server state, never part of signaling payloads.
func (m *Manager) CurrentTrackSource(ref TrackRef, roomID string) (userID, deviceID, sessionHash string, ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.isCurrentTrackLocked(ref.track, roomID) {
		return "", "", "", false
	}
	p := ref.track.publisher
	return p.userID, p.deviceID, p.sessionHash, true
}

type peerSession struct {
	sessionHash        string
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
	failGeneration     uint64
	iceFailureEpoch    uint64
	failICEEpoch       uint64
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
	peerICE        PeerICEFunc
	peerOffer      PeerOfferFunc
	peerTelemetry  PeerTelemetryFunc
	peerTrackMeta  PeerTrackMetaFunc
	peerLeft       PeerLeftFunc
	onPeerRemoved  func(roomID, deviceID, reason string)
	peerTransfer   func(roomID, deviceID string, ref PeerRef, payload map[string]any)
	peerFailure    func(roomID, deviceID string, ref PeerRef, reason string)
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

// SetPeerFailureSignaling delivers transport-failure cleanup and recovery
// together, with the exact removed peer. A configured callback replaces
// both legacy failure notifications; it runs outside Manager locks.
func (m *Manager) SetPeerFailureSignaling(fn func(roomID, deviceID string, ref PeerRef, reason string)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.peerFailure = fn
}

// SetPeerTransferSignaling scopes eviction controls to the removed peer.
// A nil callback preserves the legacy signaling contract.
func (m *Manager) SetPeerTransferSignaling(fn func(roomID, deviceID string, ref PeerRef, payload map[string]any)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.peerTransfer = fn
}

func (m *Manager) emitPeerTransfer(p *peerSession) {
	m.emitPeerEviction(p, "connected_elsewhere")
}

func (m *Manager) emitPeerEviction(p *peerSession, reason string) {
	payload := map[string]any{"room_id": p.roomID, "reason": reason}
	m.mu.Lock()
	cb := m.peerTransfer
	m.mu.Unlock()
	if cb != nil {
		cb(p.roomID, p.deviceID, PeerRef{peer: p}, payload)
	} else if m.signal != nil {
		m.signal(p.deviceID, "sfu.evicted", payload)
	}
}

func NewManager(signal SignalFunc, log *slog.Logger, iceServers []webrtc.ICEServer) *Manager {
	return NewManagerWithPeerICE(signal, nil, log, iceServers)
}

// NewManagerWithPeerICE sets the ICE-specific delivery callback before any peer
// can be admitted. Existing Manager callers retain the legacy signal contract.
func NewManagerWithPeerICE(signal SignalFunc, peerICE PeerICEFunc, log *slog.Logger, iceServers []webrtc.ICEServer) *Manager {
	return NewManagerWithPeerSignaling(signal, peerICE, nil, nil, nil, nil, log, iceServers)
}

// NewManagerWithPeerSignaling sets scoped delivery callbacks before admission.
func NewManagerWithPeerSignaling(signal SignalFunc, peerICE PeerICEFunc, peerOffer PeerOfferFunc, peerTelemetry PeerTelemetryFunc, peerTrackMeta PeerTrackMetaFunc, peerLeft PeerLeftFunc, log *slog.Logger, iceServers []webrtc.ICEServer) *Manager {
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
		peerICE:        peerICE,
		peerOffer:      peerOffer,
		peerTelemetry:  peerTelemetry,
		peerTrackMeta:  peerTrackMeta,
		peerLeft:       peerLeft,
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
	answer, count, _, err := m.JoinWithLimitRef(roomID, userID, deviceID, offerSDP, maxPeers)
	return answer, count, err
}

// JoinWithLimitRef returns the peer incarnation associated with the answer.
func (m *Manager) JoinWithLimitRef(roomID, userID, deviceID, offerSDP string, maxPeers int) (string, int, PeerRef, error) {
	return m.JoinWithLimitRefForSession(roomID, userID, deviceID, offerSDP, maxPeers, "")
}

// JoinWithLimitRefForSession captures the admitting credential before any
// publication is possible. Empty hash preserves trusted in-process callers.
func (m *Manager) JoinWithLimitRefForSession(roomID, userID, deviceID, offerSDP string, maxPeers int, sessionHash string) (string, int, PeerRef, error) {
	return m.JoinWithLimitRefForSessionGuarded(roomID, userID, deviceID, offerSDP, maxPeers, sessionHash, nil, nil)
}

// JoinWithLimitRefForSessionGuarded lets the caller authorize registry
// snapshots and publication under its own current-connection lock.
// A non-nil guard must run the supplied closure synchronously exactly once
// while authorized and return true, or return false without running it.
// No teardown, SDP work or external signaling callbacks run inside the closure.
// onPublished, if non-nil, performs only synchronous caller bookkeeping
// after successful publication under the guard and Manager lock. It must not
// block or reenter the Manager.
func (m *Manager) JoinWithLimitRefForSessionGuarded(roomID, userID, deviceID, offerSDP string, maxPeers int, sessionHash string, guard func(func()) bool, onPublished func()) (string, int, PeerRef, error) {
	if guard == nil {
		guard = func(fn func()) bool { fn(); return true }
	}
	if !validRoomID(roomID) || deviceID == "" || offerSDP == "" {
		return "", 0, PeerRef{}, ErrInvalidRoom
	}
	if maxPeers <= 0 || maxPeers > MaxParticipantsPerRoom {
		maxPeers = MaxParticipantsPerRoom
	}

	// Capture prior peers while the initiating connection is current.
	// Exact-reference teardown outside both locks cannot select a successor.
	var prior *peerSession
	var others []*peerSession
	if !guard(func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		prior = m.peerForSignalLocked(m.byDevice[deviceID], deviceID, nil)
		if rm := m.rooms[roomID]; rm != nil && userID != "" {
			for devID, p := range rm.peers {
				if devID != deviceID && p.userID == userID {
					others = append(others, p)
				}
			}
		}
	}) {
		return "", 0, PeerRef{}, ErrJoinSuperseded
	}
	m.RemoveCapturedPeer(PeerRef{peer: prior})
	for _, p := range others {
		if m.leaveIfSame(roomID, p.deviceID, p) {
			m.emitPeerTransfer(p)
		}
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
			return "", 0, PeerRef{}, ErrRoomFull
		}
	} else if len(m.rooms) >= MaxRooms {
		m.mu.Unlock()
		return "", 0, PeerRef{}, ErrTooManyRoom
	}
	m.mu.Unlock()

	ice := m.resolveICEServers()
	pc, err := m.newPeerConnection(ice)
	if err != nil {
		return "", 0, PeerRef{}, err
	}

	peer := &peerSession{
		sessionHash: sessionHash,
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
		if c == nil || (m.signal == nil && m.peerICE == nil) {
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
		m.emitPeerICE(roomID, peer, init)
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
		if peer.closed || peer.pc != pc {
			peer.mu.Unlock()
			return
		}
		// Pion's ICE notifier delivers transitions in order, before its
		// asynchronous aggregate PeerConnection notifications. A new ICE
		// failure must not inherit the deadline of an earlier failure.
		if state == webrtc.ICEConnectionStateFailed &&
			peer.iceState != webrtc.ICEConnectionStateFailed.String() {
			peer.iceFailureEpoch++
		}
		peer.iceState = state.String()
		if state == webrtc.ICEConnectionStateFailed && peer.failTimer != nil &&
			peer.failICEEpoch != 0 && peer.failICEEpoch != peer.iceFailureEpoch {
			// Do not extend a deadline for a concurrently failed DTLS
			// transport. Only a surviving DTLS connection permits ICE retry.
			if sctp := pc.SCTP(); sctp != nil {
				if dtls := sctp.Transport(); dtls != nil && dtls.State() == webrtc.DTLSTransportStateConnected {
					peer.failTimer.Stop()
					peer.failTimer = nil
					m.armTransportFailureLocked(peer, iceFailEvictionGrace)
				}
			}
		}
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
		m.handlePeerConnectionState(peer, pc, state)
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
		return "", 0, PeerRef{}, err
	}
	answer, err := pc.CreateAnswer(nil)
	if err != nil {
		peer.closed = true
		peer.pc = nil
		peer.mu.Unlock()
		_ = pc.Close()
		return "", 0, PeerRef{}, err
	}
	if err := pc.SetLocalDescription(answer); err != nil {
		peer.closed = true
		peer.pc = nil
		peer.mu.Unlock()
		_ = pc.Close()
		return "", 0, PeerRef{}, err
	}
	peer.mu.Unlock()

	// Recheck the caller and registry at publication, after negotiation.
	// Never overwrite a peer installed by a concurrent join.
	var peerCount int
	var publishErr error
	if !guard(func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		if _, exists := m.byDevice[deviceID]; exists {
			publishErr = ErrJoinSuperseded
			return
		}
		rm := m.rooms[roomID]
		if rm != nil {
			for _, p := range rm.peers {
				if userID != "" && p.userID == userID {
					publishErr = ErrJoinSuperseded
					return
				}
			}
			limit := rm.maxPeers
			if limit <= 0 || limit > MaxParticipantsPerRoom {
				limit = maxPeers
			}
			if len(rm.peers) >= limit {
				publishErr = ErrRoomFull
				return
			}
		} else {
			if len(m.rooms) >= MaxRooms {
				publishErr = ErrTooManyRoom
				return
			}
			rm = &room{
				id:       roomID,
				maxPeers: maxPeers,
				peers:    make(map[string]*peerSession),
				tracks:   make(map[string]*publishedTrack),
			}
			m.rooms[roomID] = rm
		}
		rm.peers[deviceID] = peer
		m.byDevice[deviceID] = roomID
		peerCount = len(rm.peers)
		if onPublished != nil {
			onPublished()
		}
	}) {
		publishErr = ErrJoinSuperseded
	}
	if publishErr != nil {
		peer.mu.Lock()
		peer.closed = true
		peer.closeDoneLocked()
		if peer.failTimer != nil {
			peer.failTimer.Stop()
			peer.failTimer = nil
		}
		peer.pc = nil
		peer.pendingICE = nil
		peer.mu.Unlock()
		_ = pc.Close()
		return "", 0, PeerRef{}, publishErr
	}

	go m.peerTelemetryLoop(roomID, peer)

	return answer.SDP, peerCount, PeerRef{peer: peer}, nil
}

func (m *Manager) emitPeerICE(roomID string, peer *peerSession, candidate webrtc.ICECandidateInit) {
	if m.peerICE != nil {
		m.peerICE(roomID, peer.deviceID, PeerRef{peer: peer}, candidate)
	} else if m.signal != nil {
		m.signal(peer.deviceID, "sfu.ice", map[string]any{
			"room_id":   roomID,
			"candidate": candidate,
		})
	}
}

func (m *Manager) emitPeerOffer(roomID string, peer *peerSession, offer *webrtc.SessionDescription) {
	if offer == nil {
		return
	}
	if m.peerOffer != nil {
		m.peerOffer(roomID, peer.deviceID, PeerRef{peer: peer}, *offer)
	} else if m.signal != nil {
		m.signal(peer.deviceID, "sfu.offer", map[string]any{
			"room_id": roomID,
			"sdp":     offer.SDP,
			"type":    offer.Type.String(),
		})
	}
}

func (m *Manager) emitPeerTrackMeta(roomID string, sub *peerSession, pt *publishedTrack) {
	if m.peerTrackMeta == nil && m.signal == nil {
		return
	}
	payload := map[string]any{
		"room_id":   roomID,
		"track_id":  pt.track.ID(),
		"stream_id": pt.track.StreamID(),
		"user_id":   pt.ownerUserID,
		"device_id": pt.ownerDeviceID,
		"kind":      pt.kind,
	}
	if m.peerTrackMeta != nil {
		m.peerTrackMeta(roomID, sub.deviceID, PeerRef{peer: sub}, TrackRef{track: pt}, payload)
	} else {
		m.signal(sub.deviceID, "sfu.track_meta", payload)
	}
}

func (m *Manager) sendPeerTelemetry(roomID string, peer *peerSession) {
	if (m.signal == nil && m.peerTelemetry == nil) || peer == nil {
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

	payload := map[string]any{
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
	}
	if m.peerTelemetry != nil {
		m.peerTelemetry(roomID, devID, PeerRef{peer: peer}, payload)
	} else if m.signal != nil {
		m.signal(devID, "sfu.telemetry", payload)
	}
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
	m.onJoinAnswerSent(roomID, deviceID, nil)
}

// OnJoinAnswerSentForPeer never flushes the buffers of a replacement peer.
func (m *Manager) OnJoinAnswerSentForPeer(roomID, deviceID string, ref PeerRef) {
	if ref.peer != nil {
		m.onJoinAnswerSent(roomID, deviceID, ref.peer)
	}
}

func (m *Manager) onJoinAnswerSent(roomID, deviceID string, expected *peerSession) {
	m.mu.Lock()
	rm, ok := m.rooms[roomID]
	var peer *peerSession
	var existingTracks []*publishedTrack
	if ok {
		peer = rm.peers[deviceID]
		if expected != nil && (peer != expected || m.byDevice[deviceID] != roomID) {
			peer = nil
		}
		if peer != nil {
			existingTracks = make([]*publishedTrack, 0, len(rm.tracks))
			for _, pt := range rm.tracks {
				if pt.ownerDeviceID != deviceID && m.isCurrentTrackLocked(pt, roomID) {
					existingTracks = append(existingTracks, pt)
				}
			}
		}
	}
	if peer == nil {
		m.mu.Unlock()
		return
	}
	// Acquire the subscriber lock before releasing the registry snapshot.
	// Cleanup and subsequent attachment serialize on this same lock.
	peer.mu.Lock()
	m.mu.Unlock()
	if peer.closed || peer.pc == nil {
		peer.mu.Unlock()
		return
	}
	peer.iceBuffered = false
	buffered := peer.pendingICE
	peer.pendingICE = nil

	addedTracks := make([]*publishedTrack, 0, len(existingTracks))
	for _, pt := range existingTracks {
		if m.attachTrackLocked(peer, pt) {
			addedTracks = append(addedTracks, pt)
		}
	}
	if len(addedTracks) > 0 {
		peer.needsRenegotiation = true
	}
	offer := m.prepareOfferLocked(peer)
	peer.mu.Unlock()

	for _, cand := range buffered {
		m.emitPeerICE(roomID, peer, cand)
	}
	for _, pt := range addedTracks {
		m.requestPLI(pt)
		m.emitPeerTrackMeta(roomID, peer, pt)
	}
	m.emitPeerOffer(roomID, peer, offer)
}

// HandleOffer processes a client-initiated SDP renegotiation offer (e.g., adding/removing camera,
// screen share, or ICE restart) with rollback handling for SDP glare.
// Callers should send sfu.answer to the client and then invoke FlushPendingRenegotiation.
func (m *Manager) HandleOffer(roomID, deviceID, offerSDP string) (string, error) {
	answer, _, err := m.HandleOfferRef(roomID, deviceID, offerSDP)
	return answer, err
}

// HandleOfferRef returns the exact peer that processed the renegotiation offer.
func (m *Manager) HandleOfferRef(roomID, deviceID, offerSDP string) (string, PeerRef, error) {
	return m.handleOfferRef(roomID, deviceID, offerSDP, nil)
}

type peerSignalAuthority struct {
	userID, sessionHash string
}

// HandleOfferRefForSession resolves the peer and its immutable admitting
// credential together. A different session must establish its own peer.
// The trusted Manager-only wrapper retains its original behavior.
func (m *Manager) HandleOfferRefForSession(roomID, userID, deviceID, sessionHash, offerSDP string) (string, PeerRef, error) {
	return m.handleOfferRef(roomID, deviceID, offerSDP, &peerSignalAuthority{userID: userID, sessionHash: sessionHash})
}

// peerForSignal resolves the exact peer and its admitting credential in
// one registry lookup. Callers operate on this captured pointer only.
func (m *Manager) peerForSignal(roomID, deviceID string, authority *peerSignalAuthority) *peerSession {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.peerForSignalLocked(roomID, deviceID, authority)
}

// peerForSignalLocked requires m.mu.
func (m *Manager) peerForSignalLocked(roomID, deviceID string, authority *peerSignalAuthority) *peerSession {
	rm, ok := m.rooms[roomID]
	var peer *peerSession
	if ok && m.byDevice[deviceID] == roomID {
		peer = rm.peers[deviceID]
	}
	if peer != nil && authority != nil &&
		(peer.userID != authority.userID || peer.sessionHash != authority.sessionHash) {
		peer = nil
	}
	return peer
}

func (m *Manager) handleOfferRef(roomID, deviceID, offerSDP string, authority *peerSignalAuthority) (string, PeerRef, error) {
	if offerSDP == "" {
		return "", PeerRef{}, ErrInvalidRoom
	}
	return m.HandleCapturedOffer(PeerRef{peer: m.peerForSignal(roomID, deviceID, authority)}, offerSDP)
}

// HandleCapturedOffer renegotiates only the peer captured by the caller.
// A zero or closed reference cannot select a replacement peer.
func (m *Manager) HandleCapturedOffer(ref PeerRef, offerSDP string) (string, PeerRef, error) {
	if offerSDP == "" {
		return "", PeerRef{}, ErrInvalidRoom
	}
	peer := ref.peer
	if peer == nil {
		return "", PeerRef{}, ErrPeerMissing
	}

	peer.mu.Lock()
	defer peer.mu.Unlock()
	if peer.closed || peer.pc == nil {
		return "", PeerRef{}, ErrPeerMissing
	}
	if peer.pc.SignalingState() == webrtc.SignalingStateHaveLocalOffer {
		// Client offer takes precedence during glare; mark renegotiation needed so any
		// server-side tracks added in the rolled-back offer are re-offered cleanly after answer.
		if err := peer.pc.SetLocalDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeRollback}); err != nil {
			return "", PeerRef{}, err
		}
		peer.needsRenegotiation = true
	}
	if err := peer.pc.SetRemoteDescription(webrtc.SessionDescription{
		Type: webrtc.SDPTypeOffer,
		SDP:  offerSDP,
	}); err != nil {
		return "", PeerRef{}, err
	}
	answer, err := peer.pc.CreateAnswer(nil)
	if err != nil {
		return "", PeerRef{}, err
	}
	if err := peer.pc.SetLocalDescription(answer); err != nil {
		return "", PeerRef{}, err
	}
	// Completing SDP alone does not recover ICE. Preserve the existing
	// failure deadline unless the live transport is recovering or connected.
	if peer.failTimer != nil {
		switch peer.pc.ConnectionState() {
		case webrtc.PeerConnectionStateConnecting, webrtc.PeerConnectionStateConnected:
			peer.failTimer.Stop()
			peer.failTimer = nil
		}
	}
	return answer.SDP, PeerRef{peer: peer}, nil
}

// FlushPendingRenegotiation sends a queued server-initiated SDP offer if tracks changed during glare.
func (m *Manager) FlushPendingRenegotiation(roomID, deviceID string) {
	m.flushPendingRenegotiation(roomID, deviceID, nil)
}

// FlushPendingRenegotiationForPeer does not negotiate a replacement peer.
func (m *Manager) FlushPendingRenegotiationForPeer(roomID, deviceID string, ref PeerRef) {
	if ref.peer != nil {
		m.flushPendingRenegotiation(roomID, deviceID, ref.peer)
	}
}

func (m *Manager) flushPendingRenegotiation(roomID, deviceID string, expected *peerSession) {
	m.mu.Lock()
	rm, ok := m.rooms[roomID]
	var peer *peerSession
	if ok {
		peer = rm.peers[deviceID]
		if expected != nil && (peer != expected || m.byDevice[deviceID] != roomID) {
			peer = nil
		}
	}
	m.mu.Unlock()
	if peer == nil {
		return
	}
	peer.mu.Lock()
	offer := m.prepareOfferLocked(peer)
	peer.mu.Unlock()
	m.emitPeerOffer(roomID, peer, offer)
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

	m.removePublishedTrack(roomID, localTrack)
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

// attachTrackLocked installs the captured forwarding track. Caller holds
// sub.mu and has validated the publication and recipient registry snapshot.
func (m *Manager) attachTrackLocked(sub *peerSession, pt *publishedTrack) bool {
	if sub.closed || sub.pc == nil {
		return false
	}
	tid := pt.track.ID()
	if sender := sub.senders[tid]; sender != nil {
		if sender.Track() == pt.track {
			return false
		}
		// Stop the old sender (and its RTCP reader) before adding the new
		// publication. Reusing the sender would retain the old RTCP source.
		if err := sub.pc.RemoveTrack(sender); err != nil {
			return false
		}
		delete(sub.senders, tid)
		sub.needsRenegotiation = true
	}
	sender, err := sub.pc.AddTrack(pt.track)
	if err != nil {
		return false
	}
	sub.senders[tid] = sender
	go m.forwardSubscriberRTCP(sender, pt)
	sub.needsRenegotiation = true
	return true
}

func (m *Manager) attachPublishedTrackAndRenegotiate(roomID string, sub *peerSession, pt *publishedTrack) {
	m.mu.Lock()
	rm := m.rooms[roomID]
	if sub == nil || !m.isCurrentTrackLocked(pt, roomID) ||
		rm.peers[sub.deviceID] != sub || m.byDevice[sub.deviceID] != roomID ||
		pt.ownerDeviceID == sub.deviceID {
		m.mu.Unlock()
		return
	}
	sub.mu.Lock()
	m.mu.Unlock()
	added := m.attachTrackLocked(sub, pt)
	offer := m.prepareOfferLocked(sub)
	sub.mu.Unlock()
	if added {
		m.emitPeerTrackMeta(roomID, sub, pt)
	}
	m.emitPeerOffer(roomID, sub, offer)
}

// removePublishedTrack removes only the captured forwarding track. An old
// reader or departure may finish after a replacement reuses the wire ID.
func (m *Manager) removePublishedTrack(roomID string, track *webrtc.TrackLocalStaticRTP) {
	if track == nil {
		return
	}
	trackID := track.ID()
	m.mu.Lock()
	rm, ok := m.rooms[roomID]
	if !ok {
		m.mu.Unlock()
		return
	}
	if pt := rm.tracks[trackID]; pt != nil && pt.track == track {
		delete(rm.tracks, trackID)
	}
	peers := make([]*peerSession, 0, len(rm.peers))
	for _, p := range rm.peers {
		peers = append(peers, p)
	}
	m.mu.Unlock()

	for _, p := range peers {
		p.mu.Lock()
		var offer *webrtc.SessionDescription
		if sender, exists := p.senders[trackID]; exists && !p.closed && p.pc != nil && sender.Track() == track {
			_ = p.pc.RemoveTrack(sender)
			delete(p.senders, trackID)
			p.needsRenegotiation = true
			offer = m.prepareOfferLocked(p)
		}
		p.mu.Unlock()

		m.emitPeerOffer(roomID, p, offer)
	}
}

// HandleAnswer applies a subscriber's SDP answer after server-initiated renegotiation
// and immediately dispatches any queued follow-up renegotiation offer.
func (m *Manager) HandleAnswer(roomID, deviceID, answerSDP string) error {
	return m.handleAnswer(roomID, deviceID, answerSDP, nil)
}

// HandleAnswerForSession accepts an answer only for the peer admitted by
// this user and session. Trusted Manager-only callers use HandleAnswer.
func (m *Manager) HandleAnswerForSession(roomID, userID, deviceID, sessionHash, answerSDP string) error {
	return m.handleAnswer(roomID, deviceID, answerSDP, &peerSignalAuthority{userID: userID, sessionHash: sessionHash})
}

func (m *Manager) handleAnswer(roomID, deviceID, answerSDP string, authority *peerSignalAuthority) error {
	return m.HandleCapturedAnswer(PeerRef{peer: m.peerForSignal(roomID, deviceID, authority)}, answerSDP)
}

// HandleCapturedAnswer applies SDP only to the exact captured peer and
// emits any follow-up offer for that same incarnation.
func (m *Manager) HandleCapturedAnswer(ref PeerRef, answerSDP string) error {
	peer := ref.peer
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

	m.emitPeerOffer(peer.roomID, peer, nextOffer)
	return err
}

// AddICECandidate delivers a trickle ICE candidate from a client to its SFU PeerConnection.
func (m *Manager) AddICECandidate(roomID, deviceID string, cand webrtc.ICECandidateInit) error {
	return m.addICECandidate(roomID, deviceID, cand, nil)
}

// AddICECandidateForSession applies trickle ICE only to the peer admitted
// by this user and session. The trusted Manager-only wrapper is unchanged.
func (m *Manager) AddICECandidateForSession(roomID, userID, deviceID, sessionHash string, cand webrtc.ICECandidateInit) error {
	return m.addICECandidate(roomID, deviceID, cand, &peerSignalAuthority{userID: userID, sessionHash: sessionHash})
}

func (m *Manager) addICECandidate(roomID, deviceID string, cand webrtc.ICECandidateInit, authority *peerSignalAuthority) error {
	return m.AddCapturedICECandidate(PeerRef{peer: m.peerForSignal(roomID, deviceID, authority)}, cand)
}

// AddCapturedICECandidate applies trickle ICE to the exact captured peer,
// without selecting a successor by device ID.
func (m *Manager) AddCapturedICECandidate(ref PeerRef, cand webrtc.ICECandidateInit) error {
	peer := ref.peer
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

// LeaveForSession relinquishes only the peer admitted by the caller's
// credential. An empty room selects its current room for legacy clients.
// Room access is deliberately not required to relinquish an existing peer.
func (m *Manager) LeaveForSession(roomID, userID, deviceID, sessionHash string) {
	m.RemoveCapturedPeer(m.CapturePeerForSession(roomID, userID, deviceID, sessionHash))
}

// CapturePeerForSession selects the exact authorized peer without teardown
// or callbacks. An empty room selects the current room.
func (m *Manager) CapturePeerForSession(roomID, userID, deviceID, sessionHash string) PeerRef {
	m.mu.Lock()
	defer m.mu.Unlock()
	if roomID == "" {
		roomID = m.byDevice[deviceID]
	}
	return PeerRef{peer: m.peerForSignalLocked(roomID, deviceID, &peerSignalAuthority{userID: userID, sessionHash: sessionHash})}
}

func (m *Manager) handlePeerConnectionState(peer *peerSession, pc *webrtc.PeerConnection, state webrtc.PeerConnectionState) {
	roomID, deviceID := peer.roomID, peer.deviceID
	peer.mu.Lock()
	// Pion dispatches callbacks asynchronously. An older notification must
	// not overwrite current state or cancel/arm a different failure timer.
	if peer.closed || peer.pc != pc || pc.ConnectionState() != state {
		peer.mu.Unlock()
		return
	}
	peer.connState = state.String()
	m.log.Info("sfu peer connection state", "room_id", roomID, "device_id", deviceID, "state", state.String())
	switch state {
	case webrtc.PeerConnectionStateConnected, webrtc.PeerConnectionStateConnecting:
		if peer.failTimer != nil {
			peer.failTimer.Stop()
			peer.failTimer = nil
		}
	case webrtc.PeerConnectionStateFailed:
		// Give client ICE restart a bounded grace window before evicting so sfu.offer restart succeeds cleanly.
		m.armTransportFailureLocked(peer, iceFailEvictionGrace)
	case webrtc.PeerConnectionStateClosed:
		peer.mu.Unlock()
		go m.evictTransportFailure(roomID, deviceID, peer, "connection_closed")
		return
	}
	peer.mu.Unlock()
	m.sendPeerTelemetry(roomID, peer)
}

// Caller holds peer.mu.
func (m *Manager) armTransportFailureLocked(peer *peerSession, grace time.Duration) {
	if peer.closed || peer.failTimer != nil {
		return
	}
	peer.failGeneration++
	peer.failICEEpoch = 0
	if peer.iceState == webrtc.ICEConnectionStateFailed.String() {
		peer.failICEEpoch = peer.iceFailureEpoch
	}
	generation := peer.failGeneration
	peer.failTimer = time.AfterFunc(grace, func() {
		m.evictExpiredTransportFailure(peer, generation)
	})
}

func (m *Manager) evictExpiredTransportFailure(peer *peerSession, generation uint64) {
	m.evictTransportFailureWithGeneration(peer.roomID, peer.deviceID, peer, "ice_failed", &generation)
}

func (m *Manager) evictTransportFailure(roomID, deviceID string, expected *peerSession, reason string) {
	m.evictTransportFailureWithGeneration(roomID, deviceID, expected, reason, nil)
}

func (m *Manager) evictTransportFailureWithGeneration(roomID, deviceID string, expected *peerSession, reason string, generation *uint64) {
	if expected == nil || !m.leaveIfSameWithGeneration(roomID, deviceID, expected, generation) {
		return
	}
	m.mu.Lock()
	scoped := m.peerFailure
	cb := m.onPeerRemoved
	m.mu.Unlock()
	if scoped != nil {
		scoped(roomID, deviceID, PeerRef{peer: expected}, reason)
		return
	}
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
	return m.leaveIfSameWithGeneration(roomID, deviceID, expected, nil)
}

// Timer expiry must claim the current generation and remove the peer under
// the same registry/peer locks; a check before acquiring the registry is stale.
func (m *Manager) leaveIfSameWithGeneration(roomID, deviceID string, expected *peerSession, generation *uint64) bool {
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
	if generation != nil {
		peer.mu.Lock()
		if peer.closed || peer.pc == nil || peer.failTimer == nil || peer.failGeneration != *generation {
			peer.mu.Unlock()
			m.mu.Unlock()
			return false
		}
		// A recovery notification can still be queued when the timer fires.
		// Consult the live PC before claiming removal of this generation.
		switch peer.pc.ConnectionState() {
		case webrtc.PeerConnectionStateConnected, webrtc.PeerConnectionStateConnecting:
			peer.failTimer.Stop()
			peer.failTimer = nil
			peer.mu.Unlock()
			m.mu.Unlock()
			return false
		}
	}
	delete(rm.peers, deviceID)
	if m.byDevice[deviceID] == roomID {
		delete(m.byDevice, deviceID)
	}
	var ownedTracks []*webrtc.TrackLocalStaticRTP
	for tid, pt := range rm.tracks {
		if pt.ownerDeviceID == deviceID {
			ownedTracks = append(ownedTracks, pt.track)
			delete(rm.tracks, tid)
		}
	}
	remaining := make([]*peerSession, 0, len(rm.peers))
	for _, recipient := range rm.peers {
		remaining = append(remaining, recipient)
	}
	if len(rm.peers) == 0 {
		delete(m.rooms, roomID)
	}
	m.mu.Unlock()

	if generation == nil {
		peer.mu.Lock()
	}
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

	for _, track := range ownedTracks {
		m.removePublishedTrack(roomID, track)
	}
	if m.peerLeft != nil || m.signal != nil {
		for _, recipient := range remaining {
			payload := map[string]any{
				"room_id":    roomID,
				"user_id":    peer.userID,
				"device_id":  deviceID,
				"peer_count": len(remaining),
			}
			if m.peerLeft != nil {
				m.peerLeft(roomID, recipient.deviceID, PeerRef{peer: recipient}, payload)
			} else {
				m.signal(recipient.deviceID, "sfu.peer_left", payload)
			}
		}
	}
	return true
}

// CaptureDevicePeer snapshots the current peer without performing teardown.
// Callers may hold their own registry lock; no callbacks run here.
func (m *Manager) CaptureDevicePeer(deviceID string) PeerRef {
	m.mu.Lock()
	defer m.mu.Unlock()
	return PeerRef{peer: m.peerForSignalLocked(m.byDevice[deviceID], deviceID, nil)}
}

// CaptureRoomPeer snapshots the exact peer in a specified room for
// server-authorized deferred voice cleanup. It performs no teardown.
func (m *Manager) CaptureRoomPeer(roomID, deviceID string) PeerRef {
	return PeerRef{peer: m.peerForSignal(roomID, deviceID, nil)}
}

// RemoveCapturedPeer removes only the captured incarnation, even if the
// device has since joined again. A zero reference never removes anything.
func (m *Manager) RemoveCapturedPeer(ref PeerRef) {
	if ref.peer != nil {
		m.leaveIfSame(ref.peer.roomID, ref.peer.deviceID, ref.peer)
	}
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

// EvictRoom forcefully disconnects all participants captured in an SFU room
// (e.g., when a voice channel is deleted).
func (m *Manager) EvictRoom(roomID string) {
	m.evictRoomPeers(roomID, "", "channel_closed")
}

// EvictUserFromRoom disconnects captured devices of a specific user from an
// SFU room (e.g., on ACL revocation).
func (m *Manager) EvictUserFromRoom(roomID, userID string) {
	if userID == "" {
		return
	}
	m.evictRoomPeers(roomID, userID, "access_revoked")
}

func (m *Manager) evictRoomPeers(roomID, userID, reason string) {
	for _, ref := range m.CaptureRoomPeers(roomID, userID) {
		m.EvictCapturedPeer(ref, reason)
	}
}

// CaptureRoomPeers snapshots exact peers for trusted administrative cleanup.
// An empty user ID selects all peers in the room. No callbacks run here.
func (m *Manager) CaptureRoomPeers(roomID, userID string) []PeerRef {
	m.mu.Lock()
	defer m.mu.Unlock()
	var peers []PeerRef
	if rm := m.rooms[roomID]; rm != nil {
		for _, p := range rm.peers {
			if userID == "" || p.userID == userID {
				peers = append(peers, PeerRef{peer: p})
			}
		}
	}
	return peers
}

// EvictCapturedPeer emits a control only after exact-reference removal.
func (m *Manager) EvictCapturedPeer(ref PeerRef, reason string) {
	if p := ref.peer; p != nil && m.leaveIfSame(p.roomID, p.deviceID, p) {
		m.emitPeerEviction(p, reason)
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

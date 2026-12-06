package sfu

import (
	"errors"
	"io"
	"log/slog"
	"sync"
	"time"

	"github.com/pion/rtcp"
	"github.com/pion/webrtc/v4"
)

const (
	MaxParticipantsPerRoom = 10
	MaxRooms               = 32
	rtpForwardBufSize      = 4096
)

var (
	ErrRoomFull    = errors.New("sfu room participant limit reached")
	ErrTooManyRoom = errors.New("sfu maximum rooms reached")
	ErrPeerMissing = errors.New("sfu peer not found in room")
	ErrInvalidRoom = errors.New("invalid sfu room id")
)

// SignalFunc sends an SFU signaling message back to a connected device over WebSocket.
type SignalFunc func(deviceID, eventType string, payload map[string]any)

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
	closed             bool
}

type publishedTrack struct {
	ownerDeviceID string
	ownerUserID   string
	track         *webrtc.TrackLocalStaticRTP
	ssrc          webrtc.SSRC
	publisher     *peerSession
}

type room struct {
	id     string
	peers  map[string]*peerSession    // deviceID -> peer
	tracks map[string]*publishedTrack // trackID -> track
}

// Manager coordinates embedded SFU rooms for 5–10 participant E2EE group calls.
// All RTP media payloads are forwarded verbatim as opaque packets, preserving client-side
// WebRTC Encoded Transform (Insertable Streams) Media E2EE.
type Manager struct {
	mu       sync.Mutex
	rooms    map[string]*room
	byDevice map[string]string // deviceID -> roomID
	signal   SignalFunc
	log      *slog.Logger
	ice      []webrtc.ICEServer
}

func NewManager(signal SignalFunc, log *slog.Logger, iceServers []webrtc.ICEServer) *Manager {
	if log == nil {
		log = slog.Default()
	}
	if len(iceServers) == 0 {
		iceServers = []webrtc.ICEServer{
			{URLs: []string{"stun:stun.l.google.com:19302"}},
		}
	}
	return &Manager{
		rooms:    make(map[string]*room),
		byDevice: make(map[string]string),
		signal:   signal,
		log:      log,
		ice:      iceServers,
	}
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

// Join admits a peer into an SFU room using the client's SDP offer and returns an SDP answer.
// Callers should send sfu.answer to the client and then invoke OnJoinAnswerSent so trickle ICE
// candidates and follow-up renegotiation offers for existing room tracks arrive strictly after sfu.answer.
func (m *Manager) Join(roomID, userID, deviceID, offerSDP string) (string, int, error) {
	if !validRoomID(roomID) || deviceID == "" || offerSDP == "" {
		return "", 0, ErrInvalidRoom
	}

	// Clean up any prior room session for this device first.
	m.RemoveDevice(deviceID)

	pc, err := webrtc.NewPeerConnection(webrtc.Configuration{
		ICEServers: m.ice,
	})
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
	}

	pc.OnICECandidate(func(c *webrtc.ICECandidate) {
		if c == nil || m.signal == nil {
			return
		}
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

	pc.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		if state == webrtc.PeerConnectionStateFailed || state == webrtc.PeerConnectionStateClosed {
			go m.leaveIfSame(roomID, deviceID, peer)
		}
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
			id:     roomID,
			peers:  make(map[string]*peerSession),
			tracks: make(map[string]*publishedTrack),
		}
		m.rooms[roomID] = rm
	}
	if len(rm.peers) >= MaxParticipantsPerRoom {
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

	return answer.SDP, peerCount, nil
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

	addedAny := false
	for _, pt := range existingTracks {
		if _, already := peer.senders[pt.track.ID()]; already {
			continue
		}
		if sender, addErr := peer.pc.AddTrack(pt.track); addErr == nil {
			peer.senders[pt.track.ID()] = sender
			addedAny = true
			go drainRTCP(sender)
			m.requestPLI(pt.publisher, pt.ssrc)
		}
	}
	if addedAny {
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
		if offer != nil {
			m.signal(deviceID, "sfu.offer", map[string]any{
				"room_id": roomID,
				"sdp":     offer.SDP,
				"type":    offer.Type.String(),
			})
		}
	}
}

func (m *Manager) requestPLI(publisher *peerSession, ssrc webrtc.SSRC) {
	if publisher == nil || ssrc == 0 {
		return
	}
	publisher.mu.Lock()
	pc := publisher.pc
	closed := publisher.closed
	publisher.mu.Unlock()
	if closed || pc == nil {
		return
	}
	_ = pc.WriteRTCP([]rtcp.Packet{&rtcp.PictureLossIndication{MediaSSRC: uint32(ssrc)}})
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

	pt := &publishedTrack{
		ownerDeviceID: publisher.deviceID,
		ownerUserID:   publisher.userID,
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
		m.attachTrackAndRenegotiate(roomID, sub, localTrack)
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
				<-ticker.C
			}
		}()
	}

	// Forward opaque RTP packets directly — zero payload inspection or decryption (E2EE safe).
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
	sub.mu.Lock()
	if sub.closed || sub.pc == nil {
		sub.mu.Unlock()
		return
	}
	if _, already := sub.senders[track.ID()]; already {
		sub.mu.Unlock()
		return
	}
	sender, err := sub.pc.AddTrack(track)
	if err != nil {
		sub.mu.Unlock()
		return
	}
	sub.senders[track.ID()] = sender
	go drainRTCP(sender)
	sub.needsRenegotiation = true
	offer := m.prepareOfferLocked(sub)
	devID := sub.deviceID
	sub.mu.Unlock()

	if offer != nil && m.signal != nil {
		m.signal(devID, "sfu.offer", map[string]any{
			"room_id": roomID,
			"sdp":     offer.SDP,
			"type":    offer.Type.String(),
		})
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

func (m *Manager) leaveIfSame(roomID, deviceID string, expected *peerSession) {
	m.mu.Lock()
	rm, ok := m.rooms[roomID]
	if !ok {
		m.mu.Unlock()
		return
	}
	peer, exists := rm.peers[deviceID]
	if !exists || (expected != nil && peer != expected) {
		m.mu.Unlock()
		return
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

func drainRTCP(sender *webrtc.RTPSender) {
	buf := make([]byte, 1500)
	for {
		if _, _, err := sender.Read(buf); err != nil {
			return
		}
	}
}

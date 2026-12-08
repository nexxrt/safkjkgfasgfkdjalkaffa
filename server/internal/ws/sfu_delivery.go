package ws

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/pion/webrtc/v4"
	"hypercord/server/internal/sfu"
	"hypercord/server/internal/store"
)

// queuedSFUPeer binds a signaling frame to the Manager's
// admitted peer incarnation. The channel ID is separately captured from the
// resolved Store channel or the trusted Manager room, not a wire payload.
type queuedSFUPeer struct {
	roomID string
	ref    sfu.PeerRef
	track  *sfu.TrackRef
}

func (h *Hub) queueSFUInitialAnswer(c *Client, channelID, roomID string, ref sfu.PeerRef, answerSDP string, peerCount int) bool {
	return h.queueSFUAnswer(c, channelID, roomID, ref, answerSDP, &peerCount)
}

func (h *Hub) queueSFUAnswer(c *Client, channelID, roomID string, ref sfu.PeerRef, answerSDP string, peerCount *int) bool {
	payload := map[string]any{
		"room_id": roomID,
		"sdp":     answerSDP,
		"type":    "answer",
	}
	if peerCount != nil {
		payload["peer_count"] = *peerCount
	}
	return h.queueSFUPeerEvent(c, channelID, roomID, ref, nil, "sfu.answer", payload)
}

func (h *Hub) queueSFUICE(roomID, deviceID string, ref sfu.PeerRef, candidate webrtc.ICECandidateInit) {
	h.queueSFUCallback(roomID, deviceID, ref, nil, "sfu.ice", map[string]any{
		"room_id":   roomID,
		"candidate": candidate,
	})
}

func (h *Hub) queueSFUOffer(roomID, deviceID string, ref sfu.PeerRef, offer webrtc.SessionDescription) {
	h.queueSFUCallback(roomID, deviceID, ref, nil, "sfu.offer", map[string]any{
		"room_id": roomID,
		"sdp":     offer.SDP,
		"type":    offer.Type.String(),
	})
}

func (h *Hub) queueSFUTelemetry(roomID, deviceID string, ref sfu.PeerRef, payload map[string]any) {
	h.queueSFUCallback(roomID, deviceID, ref, nil, "sfu.telemetry", payload)
}

func (h *Hub) queueSFUTrackMeta(roomID, deviceID string, ref sfu.PeerRef, source sfu.TrackRef, payload map[string]any) {
	h.queueSFUCallback(roomID, deviceID, ref, &source, "sfu.track_meta", payload)
}

func (h *Hub) queueSFUPeerLeft(roomID, deviceID string, ref sfu.PeerRef, payload map[string]any) {
	h.queueSFUCallback(roomID, deviceID, ref, nil, "sfu.peer_left", payload)
}

func (h *Hub) queueSFUCallback(roomID, deviceID string, ref sfu.PeerRef, track *sfu.TrackRef, eventType string, payload map[string]any) {
	channelID, ok := strings.CutPrefix(roomID, "room_")
	if !ok || channelID == "" {
		return
	}
	h.mu.RLock()
	c := h.clients[deviceID]
	h.mu.RUnlock()
	if c == nil {
		return
	}
	h.queueSFUPeerEvent(c, channelID, roomID, ref, track, eventType, payload)
}

func (h *Hub) queueSFUPeerEvent(c *Client, channelID, roomID string, ref sfu.PeerRef, track *sfu.TrackRef, eventType string, payload map[string]any) bool {
	raw, err := json.Marshal(payload)
	if err != nil {
		return false
	}
	b, err := json.Marshal(Envelope{Type: eventType, ID: uuid.NewString(), TS: time.Now().Unix(), Payload: raw})
	if err != nil {
		return false
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	if h.clients[c.DeviceID] != c || c.isMCPClient() {
		return false
	}
	sent, _ := c.trySend(outboundFrame{
		payload:   b,
		channelID: channelID,
		sfuPeer:   &queuedSFUPeer{roomID: roomID, ref: ref, track: track},
	})
	return sent
}

func (h *Hub) canDeliverSFUPeerFrame(c *Client, frame outboundFrame) bool {
	audience := frame.sfuPeer
	var allowed bool
	var err error
	if audience.track == nil {
		allowed, err = h.store.CanSFURecipientReceive(frame.channelID, c.UserID, c.DeviceID, c.sessionTokenHash)
	} else {
		userID, deviceID, hash, ok := h.sfu.CurrentTrackSource(*audience.track, audience.roomID)
		if !ok {
			return false
		}
		allowed, err = h.store.CanSFUTrackMetadataReceive(frame.channelID,
			store.SFUPrincipal{UserID: c.UserID, DeviceID: c.DeviceID, SessionHash: c.sessionTokenHash},
			store.SFUPrincipal{UserID: userID, DeviceID: deviceID, SessionHash: hash})
	}
	return err == nil && allowed && h.currentSFUPeerRecipient(c, audience)
}

func (h *Hub) currentSFUPeerRecipient(c *Client, audience *queuedSFUPeer) bool {
	if !h.sfu.IsCurrentPeerForSession(audience.ref, audience.roomID, c.UserID, c.DeviceID, c.sessionTokenHash) {
		return false
	}
	if audience.track != nil && !h.sfu.IsCurrentTrack(*audience.track, audience.roomID) {
		return false
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.clients[c.DeviceID] == c
}

// Removed-peer controls must not require active channel/peer eligibility.
// Bind them to the admitting principal and suppress them after replacement.
func (h *Hub) queueSFUTransferEviction(roomID, deviceID string, ref sfu.PeerRef, payload map[string]any) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	c := h.clients[deviceID]
	audience := &queuedSFUPeer{roomID: roomID, ref: ref}
	if h.sfuRemovedPeerCurrentLocked(c, audience) {
		h.queueSFURemovedPeerControlLocked(c, audience, "sfu.evicted", payload)
	}
}

// The callback runs after Manager removal. Serialize roster cleanup
// against guarded successor publication, then recheck before enqueue.
func (h *Hub) handleSFUTransportFailure(roomID, deviceID string, ref sfu.PeerRef, reason string) {
	if reason != "ice_failed" && reason != "connection_closed" {
		return
	}
	h.mu.Lock()
	c := h.clients[deviceID]
	audience := &queuedSFUPeer{roomID: roomID, ref: ref}
	if !h.sfuRemovedPeerCurrentLocked(c, audience) {
		h.mu.Unlock()
		return
	}
	var removed string
	if channelID, ok := strings.CutPrefix(roomID, "room_"); ok && channelID != "" && h.voiceDeviceRoom[deviceID] == channelID {
		if p := h.voiceRooms[channelID][deviceID]; p != nil && p.UserID == c.UserID {
			removed = h.removeDeviceFromVoiceLocked(deviceID)
		}
	}
	h.mu.Unlock()
	if removed != "" {
		h.broadcastVoiceRoomUpdate(removed)
	}
	// Preserve the original roster update before recovery ordering, but
	// never retarget the control to a socket published during the broadcast.
	h.mu.RLock()
	defer h.mu.RUnlock()
	if h.sfuRemovedPeerCurrentLocked(c, audience) {
		h.queueSFURemovedPeerControlLocked(c, audience, "sfu.rejoin_required", map[string]any{"room_id": roomID, "reason": reason})
	}
}

// Caller holds h.mu and has validated the captured recipient.
func (h *Hub) queueSFURemovedPeerControlLocked(c *Client, audience *queuedSFUPeer, eventType string, payload map[string]any) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return
	}
	b, err := json.Marshal(Envelope{Type: eventType, ID: uuid.NewString(), TS: time.Now().Unix(), Payload: raw})
	if err != nil {
		return
	}
	c.trySend(outboundFrame{payload: b, directRecipient: true, sfuRemovedPeer: audience})
}

func (h *Hub) sfuRemovedPeerCurrentLocked(c *Client, audience *queuedSFUPeer) bool {
	return c != nil && !c.isMCPClient() && h.clients[c.DeviceID] == c && h.sfu != nil &&
		h.sfu.IsRemovedPeerForSession(audience.ref, audience.roomID, c.UserID, c.DeviceID, c.sessionTokenHash)
}

func (h *Hub) canDeliverSFURemovedPeer(c *Client, audience *queuedSFUPeer) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.sfuRemovedPeerCurrentLocked(c, audience)
}

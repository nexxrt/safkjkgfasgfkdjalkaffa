package sfu

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"math"
	mrand "math/rand"
	"runtime"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/rtcp"
	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
)

// simulatedClient wraps a real pion/webrtc PeerConnection connected to sfu.Manager.
type simulatedClient struct {
	t        *testing.T
	mgr      *Manager
	roomID   string
	userID   string
	deviceID string
	pc       *webrtc.PeerConnection

	mu                 sync.Mutex
	audioTrack         *webrtc.TrackLocalStaticRTP
	videoTrack         *webrtc.TrackLocalStaticRTP
	receivedBytes      atomic.Uint64
	receivedPkts       atomic.Uint64
	opaqueMatches      atomic.Uint64
	replacementMatches atomic.Uint64
	videoPkts          atomic.Uint64
	remoteTrackCnt     atomic.Int32
	connectedCh        chan struct{}
	connectedOnce      sync.Once
	seenStreams        map[string]int
	latenciesUs        []int64
	interArrivalUs     []int64
	lastRxNs           int64
	closed             bool
}

type signalBus struct {
	mu      sync.RWMutex
	clients map[string]*simulatedClient
}

func newSignalBus() *signalBus {
	return &signalBus{clients: make(map[string]*simulatedClient)}
}

func (b *signalBus) register(c *simulatedClient) {
	b.mu.Lock()
	b.clients[c.deviceID] = c
	b.mu.Unlock()
}

func (b *signalBus) unregister(deviceID string) {
	b.mu.Lock()
	delete(b.clients, deviceID)
	b.mu.Unlock()
}

func (b *signalBus) dispatch(deviceID, eventType string, payload map[string]any) {
	b.mu.RLock()
	c := b.clients[deviceID]
	b.mu.RUnlock()
	if c == nil {
		return
	}
	go c.onSignal(eventType, payload)
}

func newSimulatedClient(t *testing.T, mgr *Manager, bus *signalBus, roomID, userID, deviceID string) *simulatedClient {
	t.Helper()
	pc, err := webrtc.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatalf("new client pc: %v", err)
	}
	audioTrack, err := webrtc.NewTrackLocalStaticRTP(
		webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus, ClockRate: 48000, Channels: 2},
		"audio-"+deviceID,
		userID,
	)
	if err != nil {
		_ = pc.Close()
		t.Fatalf("new audio track: %v", err)
	}
	if _, err := pc.AddTrack(audioTrack); err != nil {
		_ = pc.Close()
		t.Fatalf("add audio track: %v", err)
	}

	c := &simulatedClient{
		t:           t,
		mgr:         mgr,
		roomID:      roomID,
		userID:      userID,
		deviceID:    deviceID,
		pc:          pc,
		audioTrack:  audioTrack,
		connectedCh: make(chan struct{}),
		seenStreams: make(map[string]int),
	}

	pc.OnICECandidate(func(cand *webrtc.ICECandidate) {
		if cand == nil {
			return
		}
		_ = mgr.AddICECandidate(roomID, deviceID, cand.ToJSON())
	})
	pc.OnConnectionStateChange(func(st webrtc.PeerConnectionState) {
		if st == webrtc.PeerConnectionStateConnected {
			c.connectedOnce.Do(func() { close(c.connectedCh) })
		}
	})
	pc.OnTrack(func(remote *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		c.remoteTrackCnt.Add(1)
		isVideo := remote.Kind() == webrtc.RTPCodecTypeVideo
		streamID := remote.StreamID()
		buf := make([]byte, 4096)
		var pkt rtp.Packet
		for {
			n, _, err := remote.Read(buf)
			if err != nil {
				return
			}
			nowNs := time.Now().UnixNano()
			c.receivedPkts.Add(1)
			c.receivedBytes.Add(uint64(n))
			if isVideo {
				c.videoPkts.Add(1)
			}
			if err := pkt.Unmarshal(buf[:n]); err == nil && len(pkt.Payload) >= 16 {
				// Check our synthetic opaque E2EE v4 frame header: magic "HCE4" + 8-byte send UnixNano.
				if bytes.Equal(pkt.Payload[:4], []byte("HCE4")) {
					c.opaqueMatches.Add(1)
					if bytes.Equal(pkt.Payload[12:], []byte("replacement-payload")) {
						c.replacementMatches.Add(1)
					}
					sentNs := int64(binary.BigEndian.Uint64(pkt.Payload[4:12]))
					latUs := (nowNs - sentNs) / 1000
					if latUs >= 0 && latUs < 10_000_000 {
						c.mu.Lock()
						c.latenciesUs = append(c.latenciesUs, latUs)
						if c.lastRxNs > 0 {
							c.interArrivalUs = append(c.interArrivalUs, (nowNs-c.lastRxNs)/1000)
						}
						c.lastRxNs = nowNs
						c.seenStreams[streamID]++
						c.mu.Unlock()
					}
				} else {
					c.mu.Lock()
					c.seenStreams[streamID]++
					c.mu.Unlock()
				}
			}
		}
	})

	bus.register(c)
	return c
}

func (c *simulatedClient) join() error {
	c.mu.Lock()
	offer, err := c.pc.CreateOffer(nil)
	if err != nil {
		c.mu.Unlock()
		return err
	}
	if err := c.pc.SetLocalDescription(offer); err != nil {
		c.mu.Unlock()
		return err
	}
	c.mu.Unlock()

	ansSDP, _, err := c.mgr.Join(c.roomID, c.userID, c.deviceID, offer.SDP)
	if err != nil {
		return err
	}

	c.mu.Lock()
	err = c.pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: ansSDP})
	c.mu.Unlock()
	if err != nil {
		return err
	}
	c.mgr.OnJoinAnswerSent(c.roomID, c.deviceID)
	return nil
}

func (c *simulatedClient) onSignal(eventType string, payload map[string]any) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	switch eventType {
	case "sfu.ice":
		if cand, ok := payload["candidate"].(webrtc.ICECandidateInit); ok {
			_ = c.pc.AddICECandidate(cand)
		}
	case "sfu.offer":
		sdp, _ := payload["sdp"].(string)
		if sdp == "" {
			c.mu.Unlock()
			return
		}
		if err := c.pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: sdp}); err != nil {
			c.mu.Unlock()
			return
		}
		ans, err := c.pc.CreateAnswer(nil)
		if err != nil {
			c.mu.Unlock()
			return
		}
		if err := c.pc.SetLocalDescription(ans); err != nil {
			c.mu.Unlock()
			return
		}
		c.mu.Unlock()
		_ = c.mgr.HandleAnswer(c.roomID, c.deviceID, ans.SDP)
		return
	}
	c.mu.Unlock()
}

func (c *simulatedClient) waitConnected(timeout time.Duration) error {
	select {
	case <-c.connectedCh:
		return nil
	case <-time.After(timeout):
		return fmt.Errorf("client %s failed to reach ICE connected state within %v", c.deviceID, timeout)
	}
}

func (c *simulatedClient) publishScreenShareTrack() error {
	c.mu.Lock()
	vt, err := webrtc.NewTrackLocalStaticRTP(
		webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeVP8, ClockRate: 90000},
		"screen-"+c.deviceID,
		c.userID,
	)
	if err != nil {
		c.mu.Unlock()
		return err
	}
	if _, err := c.pc.AddTrack(vt); err != nil {
		c.mu.Unlock()
		return err
	}
	c.videoTrack = vt
	offer, err := c.pc.CreateOffer(nil)
	if err != nil {
		c.mu.Unlock()
		return err
	}
	if err := c.pc.SetLocalDescription(offer); err != nil {
		c.mu.Unlock()
		return err
	}
	c.mu.Unlock()

	ansSDP, err := c.mgr.HandleOffer(c.roomID, c.deviceID, offer.SDP)
	if err != nil {
		return err
	}
	c.mu.Lock()
	err = c.pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: ansSDP})
	c.mu.Unlock()
	if err != nil {
		return err
	}
	c.mgr.FlushPendingRenegotiation(c.roomID, c.deviceID)
	return nil
}

func (c *simulatedClient) sendOpaqueAudioPacket(seq uint16, ts uint32, opaqueBody []byte) error {
	payload := make([]byte, 12+len(opaqueBody))
	copy(payload[:4], "HCE4")
	binary.BigEndian.PutUint64(payload[4:12], uint64(time.Now().UnixNano()))
	copy(payload[12:], opaqueBody)
	pkt := &rtp.Packet{
		Header: rtp.Header{
			Version:        2,
			PayloadType:    111,
			SequenceNumber: seq,
			Timestamp:      ts,
			SSRC:           0x12340000 + uint32(len(c.deviceID)),
		},
		Payload: payload,
	}
	return c.audioTrack.WriteRTP(pkt)
}

func (c *simulatedClient) sendOpaqueVideoPacket(seq uint16, ts uint32) error {
	c.mu.Lock()
	vt := c.videoTrack
	c.mu.Unlock()
	if vt == nil {
		return nil
	}
	// Minimal VP8-like opaque E2EE payload (1000 bytes per frame chunk)
	payload := make([]byte, 1000)
	copy(payload[:4], "HCE4")
	binary.BigEndian.PutUint64(payload[4:12], uint64(time.Now().UnixNano()))
	pkt := &rtp.Packet{
		Header: rtp.Header{
			Version:        2,
			PayloadType:    96,
			Marker:         true,
			SequenceNumber: seq,
			Timestamp:      ts,
			SSRC:           0x55550000 + uint32(len(c.deviceID)),
		},
		Payload: payload,
	}
	return vt.WriteRTP(pkt)
}

func (c *simulatedClient) close(bus *signalBus) {
	c.mu.Lock()
	c.closed = true
	pc := c.pc
	c.mu.Unlock()
	bus.unregister(c.deviceID)
	c.mgr.Leave(c.roomID, c.deviceID)
	_ = pc.Close()
}

func TestSFUMultiParticipantScalingAndMediaDelivery(t *testing.T) {
	for _, n := range []int{2, 4, 6, 10} {
		n := n
		t.Run(fmt.Sprintf("%d_participants", n), func(t *testing.T) {
			runtime.GC()
			var memBefore runtime.MemStats
			runtime.ReadMemStats(&memBefore)
			goroutinesBefore := runtime.NumGoroutine()

			bus := newSignalBus()
			mgr := NewManager(bus.dispatch, nil, []webrtc.ICEServer{})
			defer mgr.CloseAll()

			roomID := fmt.Sprintf("room_scale_%d", n)
			clients := make([]*simulatedClient, n)
			tStart := time.Now()
			for i := 0; i < n; i++ {
				clients[i] = newSimulatedClient(t, mgr, bus, roomID, fmt.Sprintf("user-%d", i), fmt.Sprintf("dev-%d-%d", n, i))
				if err := clients[i].join(); err != nil {
					t.Fatalf("client %d join failed: %v", i, err)
				}
			}
			for i, c := range clients {
				if err := c.waitConnected(10 * time.Second); err != nil {
					t.Fatalf("client %d connect failed: %v", i, err)
				}
			}
			connectElapsed := time.Since(tStart)

			// Pump real opaque E2EE Opus RTP packets (20ms cadence = 50 pps) from every participant.
			opaqueCiphertext := make([]byte, 80)
			_, _ = rand.Read(opaqueCiphertext)
			const pktsPerPeer = 25
			streamStart := time.Now()

			var wg sync.WaitGroup
			for i, c := range clients {
				wg.Add(1)
				go func(idx int, cl *simulatedClient) {
					defer wg.Done()
					for s := 0; s < pktsPerPeer; s++ {
						_ = cl.sendOpaqueAudioPacket(uint16(s+1), uint32(s*960), opaqueCiphertext)
						time.Sleep(20 * time.Millisecond)
					}
				}(i, c)
			}
			wg.Wait()
			// Allow final in-flight renegotiation & RTP packets to settle.
			time.Sleep(450 * time.Millisecond)
			streamElapsed := time.Since(streamStart)

			var totalRxPkts, totalRxBytes, totalOpaque uint64
			var allLatencies []int64
			var allJitter []float64
			for i, c := range clients {
				rx := c.receivedPkts.Load()
				if rx == 0 {
					t.Errorf("participant %d (%s) received 0 RTP packets in %d-peer room", i, c.deviceID, n)
				}
				totalRxPkts += rx
				totalRxBytes += c.receivedBytes.Load()
				totalOpaque += c.opaqueMatches.Load()
				c.mu.Lock()
				allLatencies = append(allLatencies, c.latenciesUs...)
				if len(c.interArrivalUs) > 1 {
					for k := 1; k < len(c.interArrivalUs); k++ {
						allJitter = append(allJitter, math.Abs(float64(c.interArrivalUs[k]-c.interArrivalUs[k-1]))/1000.0)
					}
				}
				c.mu.Unlock()
			}

			if totalOpaque == 0 {
				t.Fatalf("opaque Media E2EE v4 payloads were not preserved verbatim through SFU")
			}

			sort.Slice(allLatencies, func(i, j int) bool { return allLatencies[i] < allLatencies[j] })
			var p50Ms, p95Ms, maxMs float64
			if len(allLatencies) > 0 {
				p50Ms = float64(allLatencies[len(allLatencies)/2]) / 1000.0
				p95Ms = float64(allLatencies[(len(allLatencies)*95)/100]) / 1000.0
				maxMs = float64(allLatencies[len(allLatencies)-1]) / 1000.0
			}
			var avgJitterMs float64
			if len(allJitter) > 0 {
				var sum float64
				for _, j := range allJitter {
					sum += j
				}
				avgJitterMs = sum / float64(len(allJitter))
			}

			metrics := mgr.Metrics()
			var memAfter runtime.MemStats
			runtime.ReadMemStats(&memAfter)
			goroutinesPeak := runtime.NumGoroutine() - goroutinesBefore
			kbps := float64(totalRxBytes*8) / 1000.0 / streamElapsed.Seconds()

			t.Logf("[SFU METRICS %d peers] connect=%v sfu_fwd_pkts=%d client_rx_pkts=%d opaque_e2ee_ok=%d throughput=%.1fkbps lat_p50=%.2fms lat_p95=%.2fms lat_max=%.2fms jitter=%.2fms heap_alloc=%.1fMB goroutine_delta=%d",
				n, connectElapsed.Round(time.Millisecond), metrics.ForwardedPackets, totalRxPkts, totalOpaque,
				kbps, p50Ms, p95Ms, maxMs, avgJitterMs, float64(memAfter.Alloc)/(1024*1024), goroutinesPeak)

			for _, c := range clients {
				c.close(bus)
			}
			if st := mgr.RoomStats(); len(st) != 0 {
				t.Fatalf("expected all SFU rooms empty after close, got %v", st)
			}
		})
	}
}

func TestSFUMultiRoomIsolation(t *testing.T) {
	bus := newSignalBus()
	mgr := NewManager(bus.dispatch, nil, []webrtc.ICEServer{})
	defer mgr.CloseAll()

	rooms := []string{"room_iso_a", "room_iso_b", "room_iso_c"}
	var all []*simulatedClient
	for rIdx, rid := range rooms {
		for p := 0; p < 2; p++ {
			c := newSimulatedClient(t, mgr, bus, rid, fmt.Sprintf("r%d-u%d", rIdx, p), fmt.Sprintf("r%d-d%d", rIdx, p))
			if err := c.join(); err != nil {
				t.Fatalf("join %s: %v", rid, err)
			}
			all = append(all, c)
		}
	}
	for _, c := range all {
		if err := c.waitConnected(8 * time.Second); err != nil {
			t.Fatal(err)
		}
	}

	// Each peer sends room-tagged payload; verify zero cross-room streams received.
	for i := 0; i < 20; i++ {
		for _, c := range all {
			_ = c.sendOpaqueAudioPacket(uint16(i+1), uint32(i*960), []byte(c.roomID))
		}
		time.Sleep(15 * time.Millisecond)
	}
	time.Sleep(350 * time.Millisecond)

	for _, c := range all {
		prefix := c.userID[:3] // "r0-", "r1-", "r2-"
		c.mu.Lock()
		for streamUserID := range c.seenStreams {
			if len(streamUserID) >= 3 && streamUserID[:3] != prefix {
				c.mu.Unlock()
				t.Fatalf("CROSS-ROOM LEAKAGE! client %s (%s) received stream from %s", c.userID, c.roomID, streamUserID)
			}
		}
		c.mu.Unlock()
		if c.receivedPkts.Load() == 0 {
			t.Fatalf("client %s in %s received 0 packets from its room peer", c.userID, c.roomID)
		}
	}
	for _, c := range all {
		c.close(bus)
	}
}

func TestSFUBidirectionalAudioAndScreenShareRenegotiationAndPLI(t *testing.T) {
	bus := newSignalBus()
	mgr := NewManager(bus.dispatch, nil, []webrtc.ICEServer{})
	defer mgr.CloseAll()

	c1 := newSimulatedClient(t, mgr, bus, "room_screen", "u-pub", "dev-pub")
	c2 := newSimulatedClient(t, mgr, bus, "room_screen", "u-sub", "dev-sub")
	defer c1.close(bus)
	defer c2.close(bus)

	if err := c1.join(); err != nil {
		t.Fatal(err)
	}
	if err := c2.join(); err != nil {
		t.Fatal(err)
	}
	if err := c1.waitConnected(8 * time.Second); err != nil {
		t.Fatal(err)
	}
	if err := c2.waitConnected(8 * time.Second); err != nil {
		t.Fatal(err)
	}

	// Initial audio flows both ways.
	for i := 0; i < 12; i++ {
		_ = c1.sendOpaqueAudioPacket(uint16(i+1), uint32(i*960), []byte("audio-1"))
		_ = c2.sendOpaqueAudioPacket(uint16(i+1), uint32(i*960), []byte("audio-2"))
		time.Sleep(15 * time.Millisecond)
	}

	// Mid-call: publisher enables screen share via client-initiated HandleOffer renegotiation!
	if err := c1.publishScreenShareTrack(); err != nil {
		t.Fatalf("publishScreenShareTrack (HandleOffer) failed: %v", err)
	}
	for i := 0; i < 30; i++ {
		_ = c1.sendOpaqueVideoPacket(uint16(i+1), uint32(i*3000))
		time.Sleep(25 * time.Millisecond)
	}
	// Subscriber sends RTCP PLI to request a fresh keyframe from publisher.
	_ = c2.pc.WriteRTCP([]rtcp.Packet{&rtcp.PictureLossIndication{MediaSSRC: 0x55550000 + uint32(len(c1.deviceID))}})
	time.Sleep(350 * time.Millisecond)

	if c2.videoPkts.Load() == 0 {
		t.Fatalf("subscriber received 0 screen-share VP8 packets after mid-call HandleOffer renegotiation")
	}
	if m := mgr.Metrics(); m.PLIsForwarded == 0 {
		t.Fatalf("expected SFU to forward at least 1 PLI keyframe request to video publisher, got %+v", m)
	}
}

func TestSFUMidCallJoinLeaveReconnectAndRestartRecovery(t *testing.T) {
	bus := newSignalBus()
	mgr := NewManager(bus.dispatch, nil, []webrtc.ICEServer{})

	// Start with 2 active peers.
	c1 := newSimulatedClient(t, mgr, bus, "room_churn", "u1", "d1")
	c2 := newSimulatedClient(t, mgr, bus, "room_churn", "u2", "d2")
	if err := c1.join(); err != nil {
		t.Fatal(err)
	}
	if err := c2.join(); err != nil {
		t.Fatal(err)
	}
	if err := c1.waitConnected(8 * time.Second); err != nil {
		t.Fatal(err)
	}
	if err := c2.waitConnected(8 * time.Second); err != nil {
		t.Fatal(err)
	}

	// Pump initial media.
	for i := 0; i < 10; i++ {
		_ = c1.sendOpaqueAudioPacket(uint16(i+1), uint32(i*960), []byte("steady"))
		time.Sleep(15 * time.Millisecond)
	}
	beforeJoinRx := c2.receivedPkts.Load()

	// Mid-call: c3 joins, sends media, then leaves while c1->c2 continues uninterrupted.
	c3 := newSimulatedClient(t, mgr, bus, "room_churn", "u3", "d3")
	if err := c3.join(); err != nil {
		t.Fatal(err)
	}
	if err := c3.waitConnected(8 * time.Second); err != nil {
		t.Fatal(err)
	}
	for i := 10; i < 25; i++ {
		_ = c1.sendOpaqueAudioPacket(uint16(i+1), uint32(i*960), []byte("steady"))
		_ = c3.sendOpaqueAudioPacket(uint16(i+1), uint32(i*960), []byte("joiner"))
		time.Sleep(15 * time.Millisecond)
	}
	c3.close(bus)
	for i := 25; i < 40; i++ {
		_ = c1.sendOpaqueAudioPacket(uint16(i+1), uint32(i*960), []byte("after-leave"))
		time.Sleep(15 * time.Millisecond)
	}
	time.Sleep(250 * time.Millisecond)
	if c2.receivedPkts.Load() <= beforeJoinRx+5 {
		t.Fatalf("active c1->c2 stream stalled during mid-call c3 join/leave: before=%d after=%d", beforeJoinRx, c2.receivedPkts.Load())
	}

	// Simulate full SFU server restart (CloseAll -> new Manager) and verify rapid reconnection recovery!
	restartStart := time.Now()
	mgr.CloseAll()
	c1.close(bus)
	c2.close(bus)

	mgr2 := NewManager(bus.dispatch, nil, []webrtc.ICEServer{})
	defer mgr2.CloseAll()
	r1 := newSimulatedClient(t, mgr2, bus, "room_churn", "u1", "d1")
	r2 := newSimulatedClient(t, mgr2, bus, "room_churn", "u2", "d2")
	defer r1.close(bus)
	defer r2.close(bus)
	if err := r1.join(); err != nil {
		t.Fatal(err)
	}
	if err := r2.join(); err != nil {
		t.Fatal(err)
	}
	if err := r1.waitConnected(8 * time.Second); err != nil {
		t.Fatal(err)
	}
	if err := r2.waitConnected(8 * time.Second); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 15; i++ {
		_ = r1.sendOpaqueAudioPacket(uint16(i+1), uint32(i*960), []byte("recovered"))
		time.Sleep(15 * time.Millisecond)
	}
	time.Sleep(250 * time.Millisecond)
	if r2.receivedPkts.Load() == 0 {
		t.Fatalf("media failed to recover after simulated SFU restart")
	}
	t.Logf("[SFU RESTART RECOVERY] recovered in %v (rx_pkts=%d)", time.Since(restartStart).Round(time.Millisecond), r2.receivedPkts.Load())
}

func TestSFUImpairedNetworkAndConcurrentDirectP2PCall(t *testing.T) {
	bus := newSignalBus()
	mgr := NewManager(bus.dispatch, nil, []webrtc.ICEServer{})
	defer mgr.CloseAll()

	// 1) Start a 4-participant SFU voice room with simulated 5% packet loss + 10-30ms jitter.
	sfuPeers := make([]*simulatedClient, 4)
	for i := 0; i < 4; i++ {
		sfuPeers[i] = newSimulatedClient(t, mgr, bus, "room_impair", fmt.Sprintf("su-%d", i), fmt.Sprintf("sd-%d", i))
		if err := sfuPeers[i].join(); err != nil {
			t.Fatal(err)
		}
		defer sfuPeers[i].close(bus)
	}
	for _, c := range sfuPeers {
		if err := c.waitConnected(8 * time.Second); err != nil {
			t.Fatal(err)
		}
	}

	// 2) Simultaneously establish a completely independent Direct P2P 1-on-1 call (audio + "files" DataChannel).
	p2pA, err := webrtc.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	defer p2pA.Close()
	p2pB, err := webrtc.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	defer p2pB.Close()

	p2pTrack, err := webrtc.NewTrackLocalStaticRTP(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus, ClockRate: 48000, Channels: 2}, "p2p-a", "p2p-user-a")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p2pA.AddTrack(p2pTrack); err != nil {
		t.Fatal(err)
	}
	dcA, err := p2pA.CreateDataChannel("files", nil)
	if err != nil {
		t.Fatal(err)
	}
	dcOpenCh := make(chan struct{})
	dcA.OnOpen(func() { close(dcOpenCh) })

	var p2pAudioRx atomic.Uint64
	p2pFileMsgCh := make(chan string, 1)
	p2pB.OnTrack(func(tr *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		buf := make([]byte, 2048)
		for {
			if _, _, err := tr.Read(buf); err != nil {
				return
			}
			p2pAudioRx.Add(1)
		}
	})
	p2pB.OnDataChannel(func(dc *webrtc.DataChannel) {
		dc.OnMessage(func(msg webrtc.DataChannelMessage) {
			select {
			case p2pFileMsgCh <- string(msg.Data):
			default:
			}
		})
	})
	// Trickle ICE callbacks can run before the receiving peer has applied
	// the offer or answer. Serialize candidate delivery with that transition.
	toA, toB := &directP2PIceInbox{pc: p2pA}, &directP2PIceInbox{pc: p2pB}
	signalErrors := make(chan error, 1)
	forward := func(inbox *directP2PIceInbox, c *webrtc.ICECandidate) {
		if c == nil {
			return
		}
		if err := inbox.add(c.ToJSON()); err != nil {
			select {
			case signalErrors <- err:
			default:
			}
		}
	}
	p2pA.OnICECandidate(func(c *webrtc.ICECandidate) { forward(toB, c) })
	p2pB.OnICECandidate(func(c *webrtc.ICECandidate) { forward(toA, c) })
	offer, err := p2pA.CreateOffer(nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := p2pA.SetLocalDescription(offer); err != nil {
		t.Fatal(err)
	}
	if err := toB.setRemote(offer); err != nil {
		t.Fatal(err)
	}
	ans, err := p2pB.CreateAnswer(nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := p2pB.SetLocalDescription(ans); err != nil {
		t.Fatal(err)
	}
	if err := toA.setRemote(ans); err != nil {
		t.Fatal(err)
	}

	select {
	case <-dcOpenCh:
	case err := <-signalErrors:
		t.Fatalf("direct P2P ICE signaling: %v", err)
	case <-time.After(8 * time.Second):
		t.Fatalf("direct P2P DataChannel('files') failed to open while SFU room was active: A=%s/%s B=%s/%s", p2pA.ConnectionState(), p2pA.ICEConnectionState(), p2pB.ConnectionState(), p2pB.ICEConnectionState())
	}
	if err := dcA.SendText("e2ee-p2p-file-chunk-ok"); err != nil {
		t.Fatal(err)
	}

	// Pump impaired SFU packets + direct P2P audio concurrently.
	rng := mrand.New(mrand.NewSource(42))
	var sentNonDropped int
	for s := 0; s < 30; s++ {
		for _, c := range sfuPeers {
			// Synthetic 5% packet loss + 5..25ms jitter
			if rng.Intn(100) < 5 {
				continue
			}
			sentNonDropped++
			_ = c.sendOpaqueAudioPacket(uint16(s+1), uint32(s*960), []byte("impaired"))
		}
		_ = p2pTrack.WriteRTP(&rtp.Packet{
			Header:  rtp.Header{Version: 2, PayloadType: 111, SequenceNumber: uint16(s + 1), Timestamp: uint32(s * 960), SSRC: 0x9999},
			Payload: []byte("HCE4p2p-direct-frame"),
		})
		time.Sleep(time.Duration(10+rng.Intn(20)) * time.Millisecond)
	}
	time.Sleep(350 * time.Millisecond)

	select {
	case got := <-p2pFileMsgCh:
		if got != "e2ee-p2p-file-chunk-ok" {
			t.Fatalf("unexpected P2P DataChannel payload: %q", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("direct P2P DataChannel('files') message did not arrive")
	}
	if p2pAudioRx.Load() == 0 {
		t.Fatalf("direct P2P call received 0 audio packets during concurrent SFU load")
	}
	for _, c := range sfuPeers {
		if c.receivedPkts.Load() == 0 {
			t.Fatalf("SFU peer %s received 0 packets under impaired network + concurrent P2P", c.deviceID)
		}
	}
	select {
	case err := <-signalErrors:
		t.Fatalf("direct P2P ICE signaling: %v", err)
	default:
	}
	t.Logf("[SFU + CONCURRENT P2P] sfu_sent_non_dropped=%d p2p_audio_rx=%d p2p_dc=OK", sentNonDropped, p2pAudioRx.Load())
}

// Exercise a real publisher departure paused after registry removal but
// before transport teardown. A replacement publisher may reuse the track ID
// while an independent subscriber negotiates and receives its actual RTP.
func TestSFUStaleTrackTeardownPreservesReplacementRTP(t *testing.T) {
	bus := newSignalBus()
	mgr := NewManager(bus.dispatch, nil, []webrtc.ICEServer{})
	defer mgr.CloseAll()
	const roomID, sourceID, sourceUser = "room_track_teardown", "source", "publisher"
	const trackID = "source-audio-source"
	join := func(userID, deviceID string) *simulatedClient {
		t.Helper()
		c := newSimulatedClient(t, mgr, bus, roomID, userID, deviceID)
		t.Cleanup(func() { _ = c.pc.Close() })
		if err := c.join(); err != nil {
			t.Fatal(err)
		}
		if err := c.waitConnected(8 * time.Second); err != nil {
			t.Fatal(err)
		}
		return c
	}
	getTrack := func() *publishedTrack {
		mgr.mu.Lock()
		defer mgr.mu.Unlock()
		if rm := mgr.rooms[roomID]; rm != nil {
			return rm.tracks[trackID]
		}
		return nil
	}
	wait := func(label string, condition func() bool) {
		t.Helper()
		deadline := time.NewTimer(8 * time.Second)
		defer deadline.Stop()
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		for !condition() {
			select {
			case <-deadline.C:
				t.Fatalf("timed out: %s", label)
			case <-ticker.C:
			}
		}
	}
	pump := func(c *simulatedClient, seq *uint16, body, label string, condition func() bool) {
		t.Helper()
		wait(label, func() bool {
			*seq++
			if err := c.sendOpaqueAudioPacket(*seq, uint32(*seq)*960, []byte(body)); err != nil {
				t.Fatal(err)
			}
			return condition()
		})
	}
	oldSource := join(sourceUser, sourceID)
	witness := join("witness", "witness")
	var oldSeq uint16
	pump(oldSource, &oldSeq, "original-payload", "original track and RTP", func() bool {
		return getTrack() != nil && witness.opaqueMatches.Load() > 0
	})
	oldTrack := getTrack()
	oldPeer := oldTrack.publisher
	oldPeer.mu.Lock()
	done := make(chan struct{})
	go func() {
		defer close(done)
		mgr.Leave(roomID, sourceID)
	}()
	released := false
	defer func() {
		if !released {
			oldPeer.mu.Unlock()
			<-done
		}
	}()
	wait("original peer removed before transport teardown", func() bool {
		return !mgr.IsCurrentPeer(PeerRef{peer: oldPeer}, roomID, sourceUser, sourceID) && getTrack() == nil
	})
	witnessBefore := witness.replacementMatches.Load()
	freshSource := join(sourceUser, sourceID)
	var freshSeq uint16
	pump(freshSource, &freshSeq, "replacement-payload", "replacement track published", func() bool {
		pt := getTrack()
		return pt != nil && pt != oldTrack && pt.publisher != oldPeer
	})
	freshTrack := getTrack()
	freshSub := join("fresh-subscriber", "fresh-sub")
	pump(freshSource, &freshSeq, "replacement-payload", "replacement RTP before stale teardown", func() bool {
		return freshSub.replacementMatches.Load() > 0
	})
	mgr.mu.Lock()
	sub := mgr.rooms[roomID].peers[freshSub.deviceID]
	witnessPeer := mgr.rooms[roomID].peers[witness.deviceID]
	mgr.mu.Unlock()
	getSenderTrack := func(peer *peerSession) webrtc.TrackLocal {
		peer.mu.Lock()
		defer peer.mu.Unlock()
		if sender := peer.senders[trackID]; sender != nil {
			return sender.Track()
		}
		return nil
	}
	if getSenderTrack(sub) != freshTrack.track {
		t.Fatal("fresh subscriber did not attach replacement publication")
	}
	if getSenderTrack(witnessPeer) != freshTrack.track {
		t.Fatal("existing subscriber failed to replace obsolete sender")
	}
	pump(freshSource, &freshSeq, "replacement-payload", "existing subscriber RTP before old teardown", func() bool {
		return witness.replacementMatches.Load() >= witnessBefore+5
	})
	oldPeer.mu.Unlock()
	released = true
	select {
	case <-done:
	case <-time.After(8 * time.Second):
		t.Fatal("old departure did not finish")
	}
	// The old publisher's transport has closed and its cleanup ran. Neither
	// the new registry entry nor its actual RTP sender may be removed.
	if getTrack() != freshTrack || getSenderTrack(sub) != freshTrack.track {
		t.Fatal("stale track teardown removed replacement publication or sender")
	}
	if getSenderTrack(witnessPeer) != freshTrack.track {
		t.Fatal("old teardown removed the existing subscriber's replacement sender")
	}
	witnessBefore = witness.replacementMatches.Load()
	pump(freshSource, &freshSeq, "replacement-payload", "existing subscriber RTP after old teardown", func() bool {
		return witness.replacementMatches.Load() >= witnessBefore+5
	})
	before := freshSub.replacementMatches.Load()
	pump(freshSource, &freshSeq, "replacement-payload", "replacement RTP after stale teardown", func() bool {
		return freshSub.replacementMatches.Load() >= before+5
	})
	lateSub := join("late-subscriber", "late-sub")
	pump(freshSource, &freshSeq, "replacement-payload", "late subscriber RTP from surviving registry", func() bool {
		return lateSub.replacementMatches.Load() >= 5
	})
	if getTrack() != freshTrack {
		t.Fatal("replacement publication disappeared after late subscriber admission")
	}
}

package sfu

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"
)

// directP2PIceInbox is the test fixture's signaling receiver. It must not
// deliver remote candidates before applying the corresponding description.
type directP2PIceInbox struct {
	pc      *webrtc.PeerConnection
	mu      sync.Mutex
	pending []webrtc.ICECandidateInit
}

func (i *directP2PIceInbox) add(candidate webrtc.ICECandidateInit) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.pc.RemoteDescription() == nil {
		i.pending = append(i.pending, candidate)
		return nil
	}
	return i.pc.AddICECandidate(candidate)
}

func (i *directP2PIceInbox) setRemote(desc webrtc.SessionDescription) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	if err := i.pc.SetRemoteDescription(desc); err != nil {
		return err
	}
	for _, candidate := range i.pending {
		if err := i.pc.AddICECandidate(candidate); err != nil {
			return err
		}
	}
	i.pending = nil
	return nil
}

// Force a real candidate to arrive before the remote SDP in both directions.
// Use the original offer/answer values, not the gathered local descriptions:
// only the signaling path can deliver those candidates.
func TestDirectP2PSignalingRetainsEarlyCandidates(t *testing.T) {
	a, err := webrtc.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := webrtc.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	toA, toB := &directP2PIceInbox{pc: a}, &directP2PIceInbox{pc: b}
	data, err := a.CreateDataChannel("files", nil)
	if err != nil {
		t.Fatal(err)
	}
	opened := make(chan struct{})
	data.OnOpen(func() { close(opened) })
	received := make(chan string, 1)
	b.OnDataChannel(func(dc *webrtc.DataChannel) {
		dc.OnMessage(func(msg webrtc.DataChannelMessage) {
			select {
			case received <- string(msg.Data):
			default:
			}
		})
	})
	// One deadline for negotiation and data-channel opening, not a series
	// of extended timeouts. Nil signals gathering completion.
	deadline := time.After(8 * time.Second)
	collect := func(pc *webrtc.PeerConnection, inbox *directP2PIceInbox) (<-chan struct{}, <-chan error) {
		done := make(chan struct{})
		failures := make(chan error, 1)
		count := 0
		pc.OnICECandidate(func(c *webrtc.ICECandidate) {
			if c == nil {
				if count == 0 {
					select {
					case failures <- fmt.Errorf("no candidates gathered"):
					default:
					}
				}
				close(done)
				return
			}
			count++
			if err := inbox.add(c.ToJSON()); err != nil {
				select {
				case failures <- err:
				default:
				}
			}
		})
		return done, failures
	}
	waitGather := func(done <-chan struct{}, failures <-chan error) {
		t.Helper()
		select {
		case err := <-failures:
			t.Fatalf("candidate before remote SDP: %v", err)
		case <-done:
			select {
			case err := <-failures:
				t.Fatalf("candidate before remote SDP: %v", err)
			default:
			}
		case <-deadline:
			t.Fatal("ICE gathering deadline")
		}
	}
	aDone, aErrors := collect(a, toB)
	bDone, bErrors := collect(b, toA)
	offer, err := a.CreateOffer(nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.SetLocalDescription(offer); err != nil {
		t.Fatal(err)
	}
	waitGather(aDone, aErrors)
	if b.RemoteDescription() != nil {
		t.Fatal("fixture did not force early candidates")
	}
	if err := toB.setRemote(offer); err != nil {
		t.Fatal(err)
	}
	answer, err := b.CreateAnswer(nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.SetLocalDescription(answer); err != nil {
		t.Fatal(err)
	}
	waitGather(bDone, bErrors)
	if a.RemoteDescription() != nil {
		t.Fatal("fixture did not force early candidates")
	}
	if err := toA.setRemote(answer); err != nil {
		t.Fatal(err)
	}
	select {
	case <-opened:
	case <-deadline:
		t.Fatalf("DataChannel did not open: a=%s b=%s", a.ConnectionState(), b.ConnectionState())
	}
	if err := data.SendText("early-ice-retained"); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-received:
		if got != "early-ice-retained" {
			t.Fatalf("payload: %q", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("DataChannel payload not received")
	}
}

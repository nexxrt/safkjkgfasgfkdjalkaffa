package ws

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
)

func benchmarkLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

type benchmarkPushSender struct{}

func (benchmarkPushSender) Send(context.Context, string, string, string, string) error {
	return nil
}

func BenchmarkHubFanOut(b *testing.B) {
	for _, clientCount := range []int{10, 100, 1000} {
		for _, slow := range []bool{false, true} {
			mode := "fast"
			if slow {
				mode = "slow"
			}
			b.Run(fmt.Sprintf("Broadcast/%s/clients=%d", mode, clientCount), func(b *testing.B) {
				hub := NewHub(nil, benchmarkLogger())
				clients := make([]*Client, 0, clientCount)
				done := make(chan struct{})
				for i := 0; i < clientCount; i++ {
					send := make(chan outboundFrame, 1)
					client := &Client{
						UserID:   fmt.Sprintf("user-%d", i),
						DeviceID: fmt.Sprintf("device-%d", i),
						Send:     send,
					}
					hub.mu.Lock()
					hub.clients[client.DeviceID] = client
					hub.mu.Unlock()
					clients = append(clients, client)
					if !slow {
						go func() {
							for {
								select {
								case <-send:
								case <-done:
									return
								}
							}
						}()
					}
				}

				b.ReportAllocs()
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					hub.BroadcastEvent("benchmark", map[string]any{"sequence": i}, "")
				}
				b.StopTimer()
				close(done)
				for _, client := range clients {
					client.closeSend()
				}
			})
		}
	}

	for _, roomSize := range []int{10, 100, 1000} {
		b.Run(fmt.Sprintf("SendToUser/fast/room=%d", roomSize), func(b *testing.B) {
			hub := NewHub(nil, benchmarkLogger())
			done := make(chan struct{})
			clients := make([]*Client, 0, roomSize)
			for i := 0; i < roomSize; i++ {
				send := make(chan outboundFrame, 1)
				client := &Client{
					UserID:   "room-user",
					DeviceID: fmt.Sprintf("room-device-%d", i),
					Send:     send,
				}
				hub.mu.Lock()
				hub.clients[client.DeviceID] = client
				hub.mu.Unlock()
				clients = append(clients, client)
				go func() {
					for {
						select {
						case <-send:
						case <-done:
							return
						}
					}
				}()
			}

			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				hub.SendToUser("room-user", "benchmark", map[string]any{"sequence": i}, "")
			}
			b.StopTimer()
			close(done)
			for _, client := range clients {
				client.closeSend()
			}
		})
	}
}

func BenchmarkPushQueue(b *testing.B) {
	b.Run("FCMCapacity/deterministic-sender", func(b *testing.B) {
		hub := NewHub(nil, benchmarkLogger())
		ctx, cancel := context.WithCancel(context.Background())
		hub.mu.Lock()
		hub.pushCtx = ctx
		hub.pushCancel = cancel
		hub.mu.Unlock()
		defer cancel()

		sender := benchmarkPushSender{}
		var accepted atomic.Int64
		var dropped atomic.Int64

		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			accepted.Store(0)
			dropped.Store(0)
			for j := 0; j < pushQueueSize+1; j++ {
				if hub.enqueueFCMSend(sender, "benchmark-token", "title", "body", "benchmark") {
					accepted.Add(1)
				} else {
					dropped.Add(1)
				}
			}
			if accepted.Load() != pushQueueSize || dropped.Load() != 1 {
				b.Fatalf("FCM capacity contract changed: accepted=%d dropped=%d", accepted.Load(), dropped.Load())
			}
			for j := 0; j < pushQueueSize; j++ {
				<-hub.pushQueue
			}
		}
		b.ReportMetric(float64(accepted.Load()), "accepted-ops")
		b.ReportMetric(float64(dropped.Load()), "dropped-ops")
	})

	b.Run("DeterministicCapacity/fast-enqueue-and-drain", func(b *testing.B) {
		hub := NewHub(nil, benchmarkLogger())
		ctx, cancel := context.WithCancel(context.Background())
		hub.mu.Lock()
		hub.pushCtx = ctx
		hub.pushCancel = cancel
		hub.mu.Unlock()
		defer cancel()

		var accepted atomic.Int64
		var dropped atomic.Int64
		job := func(context.Context) {}

		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			accepted.Store(0)
			dropped.Store(0)
			for j := 0; j < pushQueueSize+1; j++ {
				if hub.enqueuePushJob(job) {
					accepted.Add(1)
				} else {
					dropped.Add(1)
				}
			}
			if accepted.Load() != pushQueueSize || dropped.Load() != 1 {
				b.Fatalf("capacity contract changed: accepted=%d dropped=%d", accepted.Load(), dropped.Load())
			}
			for j := 0; j < pushQueueSize; j++ {
				<-hub.pushQueue
			}
		}
		b.ReportMetric(float64(accepted.Load()), "accepted-ops")
		b.ReportMetric(float64(dropped.Load()), "dropped-ops")
	})

	b.Run("WorkerCancellation/cancel-in-flight", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			hub := NewHub(nil, benchmarkLogger())
			ctx, cancel := context.WithCancel(context.Background())
			hub.StartPushWorkers(ctx)

			started := make(chan struct{})
			canceled := make(chan struct{})
			if !hub.enqueuePushJob(func(ctx context.Context) {
				close(started)
				<-ctx.Done()
				close(canceled)
			}) {
				b.Fatal("failed to enqueue cancellation benchmark job")
			}
			<-started
			cancel()
			hub.StopPushWorkers()
			select {
			case <-canceled:
			default:
				b.Fatal("in-flight push job did not observe cancellation")
			}
		}
	})
}

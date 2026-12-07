package sfu

import (
	"context"
	"encoding/binary"
	"net"
	"testing"
	"time"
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

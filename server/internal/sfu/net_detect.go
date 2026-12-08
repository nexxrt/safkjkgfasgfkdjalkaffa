package sfu

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"
)

const (
	stunBindingRequest  uint16 = 0x0001
	stunBindingResponse uint16 = 0x0101
	stunMagicCookie     uint32 = 0x2112A442
	stunAttrMapped      uint16 = 0x0001
	stunAttrXorMapped   uint16 = 0x0020
)

// IsPublicIPv4 returns true iff ip is a globally routable public IPv4 address
// (excluding loopback, RFC 1918 private, link-local, CGNAT 100.64.0.0/10, multicast, and unspecified).
func IsPublicIPv4(ip net.IP) bool {
	ip4 := ip.To4()
	if ip4 == nil {
		return false
	}
	if ip4.IsLoopback() || ip4.IsPrivate() || ip4.IsLinkLocalUnicast() || ip4.IsLinkLocalMulticast() || ip4.IsMulticast() || ip4.IsUnspecified() {
		return false
	}
	// CGNAT 100.64.0.0/10
	if ip4[0] == 100 && ip4[1] >= 64 && ip4[1] <= 127 {
		return false
	}
	// Broadcast 255.255.255.255
	if ip4[0] == 255 {
		return false
	}
	return true
}

// DiscoverPublicIPv4 performs a lightweight RFC 5389 STUN Binding Request against the
// supplied host:port servers and returns the first valid public IPv4 reported via
// XOR-MAPPED-ADDRESS or MAPPED-ADDRESS.
func DiscoverPublicIPv4(ctx context.Context, stunAddrs []string) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	var lastErr error
	for _, rawAddr := range stunAddrs {
		addr := strings.TrimSpace(rawAddr)
		if addr == "" {
			continue
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		ip, err := querySTUNIPv4(ctx, addr)
		if err != nil {
			lastErr = err
			continue
		}
		if !IsPublicIPv4(ip) {
			lastErr = fmt.Errorf("stun %s returned non-public ipv4 %s", addr, ip.String())
			continue
		}
		return ip.String(), nil
	}
	if lastErr == nil {
		lastErr = errors.New("no stun servers configured")
	}
	return "", lastErr
}

func querySTUNIPv4(ctx context.Context, addr string) (net.IP, error) {
	return querySTUNIPv4Raw(ctx, addr)
}

func querySTUNIPv4Raw(ctx context.Context, addr string) (net.IP, error) {
	dialer := net.Dialer{Timeout: 1500 * time.Millisecond}
	conn, err := dialer.DialContext(ctx, "udp4", addr)
	if err != nil {
		return nil, err
	}
	defer func() { _ = conn.Close() }()

	deadline := time.Now().Add(1500 * time.Millisecond)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}
	_ = conn.SetDeadline(deadline)

	var req [20]byte
	binary.BigEndian.PutUint16(req[0:2], stunBindingRequest)
	binary.BigEndian.PutUint16(req[2:4], 0)
	binary.BigEndian.PutUint32(req[4:8], stunMagicCookie)
	if _, err := rand.Read(req[8:20]); err != nil {
		return nil, err
	}

	if _, err := conn.Write(req[:]); err != nil {
		return nil, err
	}

	buf := make([]byte, 512)
	n, err := conn.Read(buf)
	if err != nil {
		return nil, err
	}
	return parseSTUNMappedIPv4(buf[:n], req[8:20])
}

func parseSTUNMappedIPv4(resp []byte, expectedTxID []byte) (net.IP, error) {
	if len(resp) < 20 {
		return nil, errors.New("stun response too short")
	}
	msgType := binary.BigEndian.Uint16(resp[0:2])
	msgLen := int(binary.BigEndian.Uint16(resp[2:4]))
	cookie := binary.BigEndian.Uint32(resp[4:8])
	if msgType != stunBindingResponse || cookie != stunMagicCookie {
		return nil, errors.New("invalid stun binding response header")
	}
	if !bytes.Equal(resp[8:20], expectedTxID) {
		return nil, errors.New("stun transaction id mismatch")
	}
	end := 20 + msgLen
	if end > len(resp) {
		end = len(resp)
	}

	var fallbackIP net.IP
	off := 20
	for off+4 <= end {
		attrType := binary.BigEndian.Uint16(resp[off : off+2])
		attrLen := int(binary.BigEndian.Uint16(resp[off+2 : off+4]))
		valStart := off + 4
		valEnd := valStart + attrLen
		if valEnd > end {
			break
		}
		if (attrType == stunAttrXorMapped || attrType == stunAttrMapped) && attrLen >= 8 {
			family := resp[valStart+1]
			if family == 0x01 { // IPv4
				rawIP := make([]byte, 4)
				copy(rawIP, resp[valStart+4:valStart+8])
				if attrType == stunAttrXorMapped {
					var cookieBytes [4]byte
					binary.BigEndian.PutUint32(cookieBytes[:], stunMagicCookie)
					for i := 0; i < 4; i++ {
						rawIP[i] ^= cookieBytes[i]
					}
					return net.IPv4(rawIP[0], rawIP[1], rawIP[2], rawIP[3]), nil
				}
				fallbackIP = net.IPv4(rawIP[0], rawIP[1], rawIP[2], rawIP[3])
			}
		}
		padded := (attrLen + 3) &^ 3
		off = valStart + padded
	}
	if fallbackIP != nil {
		return fallbackIP, nil
	}
	return nil, errors.New("no ipv4 mapped address in stun response")
}

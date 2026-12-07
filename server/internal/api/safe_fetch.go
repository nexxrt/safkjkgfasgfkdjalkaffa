package api

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

type ipResolver interface {
	LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error)
}

type contextDialFunc func(ctx context.Context, network, address string) (net.Conn, error)

var blockedIPPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("192.88.99.0/24"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("::/96"),
	netip.MustParsePrefix("100::/64"),
	netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("3fff::/20"),
	netip.MustParsePrefix("5f00::/16"),
}

func isPublicIP(ip net.IP) bool {
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return false
	}
	addr = addr.Unmap()
	if !addr.IsValid() || !addr.IsGlobalUnicast() || addr.IsPrivate() || addr.IsLoopback() ||
		addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() || addr.IsMulticast() || addr.IsUnspecified() {
		return false
	}
	for _, prefix := range blockedIPPrefixes {
		if prefix.Contains(addr) {
			return false
		}
	}
	return true
}

func resolvePublicIPs(ctx context.Context, resolver ipResolver, host string) ([]net.IPAddr, error) {
	host = strings.TrimSuffix(strings.TrimSpace(host), ".")
	if host == "" || strings.Contains(host, "%") {
		return nil, errors.New("invalid host")
	}
	if ip := net.ParseIP(host); ip != nil {
		if !isPublicIP(ip) {
			return nil, errors.New("non-public address blocked")
		}
		return []net.IPAddr{{IP: ip}}, nil
	}
	ips, err := resolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, fmt.Errorf("resolve host: %w", err)
	}
	if len(ips) == 0 {
		return nil, errors.New("host has no addresses")
	}
	for _, candidate := range ips {
		if !isPublicIP(candidate.IP) {
			return nil, errors.New("host resolves to a non-public address")
		}
	}
	return ips, nil
}

func validatePublicURL(ctx context.Context, target *url.URL, resolver ipResolver) error {
	if target == nil || target.Opaque != "" || target.User != nil {
		return errors.New("invalid URL")
	}
	scheme := strings.ToLower(target.Scheme)
	if scheme != "http" && scheme != "https" {
		return errors.New("unsupported URL scheme")
	}
	if target.Hostname() == "" {
		return errors.New("URL host is required")
	}
	if port := target.Port(); port != "" && !((scheme == "http" && port == "80") || (scheme == "https" && port == "443")) {
		return errors.New("non-standard URL port blocked")
	}
	_, err := resolvePublicIPs(ctx, resolver, target.Hostname())
	return err
}

// validateHTTPSPublicURL enforces strict HTTPS-only public destinations with no embedded credentials,
// query strings, or fragments (used by module server:webhook dispatch).
func validateHTTPSPublicURL(ctx context.Context, target *url.URL, resolver ipResolver) error {
	if target == nil || target.Opaque != "" || target.User != nil {
		return errors.New("invalid URL")
	}
	if !strings.EqualFold(target.Scheme, "https") {
		return errors.New("HTTPS scheme required")
	}
	if target.Hostname() == "" {
		return errors.New("URL host is required")
	}
	if target.RawQuery != "" || target.Fragment != "" {
		return errors.New("webhook URL must not contain query parameters or fragments")
	}
	if port := target.Port(); port != "" && port != "443" {
		return errors.New("non-standard HTTPS port blocked")
	}
	_, err := resolvePublicIPs(ctx, resolver, target.Hostname())
	return err
}

func newSafeHTTPSOnlyHTTPClient(timeout time.Duration) *http.Client {
	dialer := &net.Dialer{Timeout: 3 * time.Second, KeepAlive: 30 * time.Second}
	return newSafeHTTPSOnlyHTTPClientWithDial(timeout, net.DefaultResolver, dialer.DialContext)
}

func newSafeHTTPSOnlyHTTPClientWithDial(timeout time.Duration, resolver ipResolver, dial contextDialFunc) *http.Client {
	transport := &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(address)
			if err != nil {
				return nil, err
			}
			if port != "443" {
				return nil, errors.New("non-HTTPS destination port blocked")
			}
			ips, err := resolvePublicIPs(ctx, resolver, host)
			if err != nil {
				return nil, err
			}
			var lastErr error
			for _, candidate := range ips {
				pinnedAddress := net.JoinHostPort(candidate.IP.String(), port)
				conn, dialErr := dial(ctx, network, pinnedAddress)
				if dialErr == nil {
					return conn, nil
				}
				lastErr = dialErr
			}
			if lastErr == nil {
				lastErr = errors.New("no usable public address")
			}
			return nil, lastErr
		},
		TLSHandshakeTimeout:   3 * time.Second,
		ResponseHeaderTimeout: 3 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		MaxIdleConns:          4,
		MaxIdleConnsPerHost:   2,
		IdleConnTimeout:       15 * time.Second,
	}
	return &http.Client{
		Transport: transport,
		Timeout:   timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return errors.New("too many redirects")
			}
			if !strings.EqualFold(req.URL.Scheme, "https") {
				return errors.New("HTTPS downgrade redirect blocked")
			}
			return validateHTTPSPublicURL(req.Context(), req.URL, resolver)
		},
	}
}

func newSafeHTTPClient(timeout time.Duration) *http.Client {
	dialer := &net.Dialer{Timeout: 3 * time.Second, KeepAlive: 30 * time.Second}
	return newSafeHTTPClientWithDial(timeout, net.DefaultResolver, dialer.DialContext)
}

func newSafeHTTPClientWithDial(timeout time.Duration, resolver ipResolver, dial contextDialFunc) *http.Client {
	transport := &http.Transport{
		Proxy: nil, // Do not allow environment proxies to bypass address validation.
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(address)
			if err != nil {
				return nil, err
			}
			if port != "80" && port != "443" {
				return nil, errors.New("non-standard destination port blocked")
			}
			ips, err := resolvePublicIPs(ctx, resolver, host)
			if err != nil {
				return nil, err
			}
			var lastErr error
			for _, candidate := range ips {
				pinnedAddress := net.JoinHostPort(candidate.IP.String(), port)
				conn, dialErr := dial(ctx, network, pinnedAddress)
				if dialErr == nil {
					return conn, nil
				}
				lastErr = dialErr
			}
			if lastErr == nil {
				lastErr = errors.New("no usable public address")
			}
			return nil, lastErr
		},
		TLSHandshakeTimeout:   3 * time.Second,
		ResponseHeaderTimeout: 3 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		MaxIdleConns:          4,
		MaxIdleConnsPerHost:   2,
		IdleConnTimeout:       15 * time.Second,
	}
	return &http.Client{
		Transport: transport,
		Timeout:   timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return errors.New("too many redirects")
			}
			if len(via) > 0 && strings.EqualFold(via[0].URL.Scheme, "https") && strings.EqualFold(req.URL.Scheme, "http") {
				return errors.New("HTTPS downgrade redirect blocked")
			}
			return validatePublicURL(req.Context(), req.URL, resolver)
		},
	}
}

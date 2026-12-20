// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs LLC licenses this file to you under the Apache License,
// Version 2.0 (the "License"); you may not use this file except
// in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on an
// "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations
// under the License.

package ssrf

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"
)

// ErrAddressRefused is returned for a host that resolves to an address no server on a private
// network may have: what private-network access (ResolvePrivateAllowed, NewPrivateNetworkClient)
// still refuses.
var ErrAddressRefused = errors.New("address refused")

var (
	// The EC2 metadata service's IPv6 address sits in unique-local space, not link-local.
	awsIPv6Metadata = netip.MustParseAddr("fd00:ec2::254")
	ipv4Broadcast   = netip.MustParseAddr("255.255.255.255")
	sixToFour       = netip.MustParsePrefix("2002::/16")
	nat64           = netip.MustParsePrefix("64:ff9b::/96")
)

// PrivateAddressAllowed reports whether a server on a private network may be at ip, as the
// control plane's "permit private, block metadata" policy does: private and loopback addresses
// are allowed; link-local (where the cloud metadata endpoint lives), unspecified, multicast and
// broadcast never are, nor an IPv6 address that embeds one of them (6to4, NAT64).
func PrivateAddressAllowed(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsValid() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() ||
		ip.IsMulticast() || ip == ipv4Broadcast || ip == awsIPv6Metadata {
		return false
	}
	if ip.Is6() {
		b := ip.As16()
		switch {
		case sixToFour.Contains(ip):
			return PrivateAddressAllowed(netip.AddrFrom4([4]byte{b[2], b[3], b[4], b[5]}))
		case nat64.Contains(ip):
			return PrivateAddressAllowed(netip.AddrFrom4([4]byte{b[12], b[13], b[14], b[15]}))
		}
	}
	return true
}

// ResolvePrivateAllowed resolves host for a server on a private network: every address it
// resolves to must pass PrivateAddressAllowed.
func ResolvePrivateAllowed(ctx context.Context, host string) ([]netip.Addr, error) {
	host = strings.TrimSuffix(strings.TrimSpace(host), ".")
	if host == "" || strings.Contains(host, "%") {
		return nil, fmt.Errorf("%w: invalid host", ErrAddressRefused)
	}
	var ips []netip.Addr
	if ip, err := netip.ParseAddr(host); err == nil {
		ips = []netip.Addr{ip}
	} else if ips, err = lookupNetIP(ctx, "ip", host); err != nil {
		return nil, fmt.Errorf("resolve %s: %w", host, err)
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("resolve %s: no address", host)
	}
	for i, ip := range ips {
		if !PrivateAddressAllowed(ip) {
			return nil, fmt.Errorf("%w: %s is link-local, unspecified, multicast or broadcast", ErrAddressRefused, host)
		}
		ips[i] = ip.Unmap()
	}
	return ips, nil
}

// NewPrivateNetworkClient returns an *http.Client for a server on a private network: it may
// reach private and loopback addresses, never one PrivateAddressAllowed refuses. Connections
// are pinned to addresses ResolvePrivateAllowed accepted, resolved at dial time so a host that
// later resolves elsewhere (DNS rebinding) is still refused; proxies are ignored, and redirects
// are followed at most 10 times, each dialled through the same guard.
func NewPrivateNetworkClient(timeout time.Duration) *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.DialContext = NewPrivateDialer(timeout).DialContext
	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
		CheckRedirect: func(_ *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("stopped after 10 redirects")
			}
			return nil
		},
	}
}

// PrivateDialer pins each connection to an address ResolvePrivateAllowed accepted, resolved at
// dial time so a host that later resolves elsewhere (DNS rebinding) is still refused.
type PrivateDialer struct{ dialer *net.Dialer }

// NewPrivateDialer returns a PrivateDialer whose connections time out after timeout.
func NewPrivateDialer(timeout time.Duration) *PrivateDialer {
	return &PrivateDialer{dialer: &net.Dialer{Timeout: timeout}}
}

// DialContext dials one of the addresses ResolvePrivateAllowed accepts for address's host.
func (d *PrivateDialer) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	ips, err := ResolvePrivateAllowed(ctx, host)
	if err != nil {
		return nil, err
	}
	var firstErr error
	for _, ip := range ips {
		if (network == "tcp4" && !ip.Is4()) || (network == "tcp6" && !ip.Is6()) {
			continue
		}
		conn, err := d.dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
		if firstErr == nil {
			firstErr = err
		}
	}
	if firstErr == nil {
		firstErr = fmt.Errorf("no %s address for %s", network, host)
	}
	return nil, firstErr
}

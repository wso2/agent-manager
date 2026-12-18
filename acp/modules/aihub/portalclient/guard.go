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

// Package portalclient calls an API portal's REST API. Every call carries the
package portalclient

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"time"
)

// ErrAddressRefused is returned for a host that resolves to an address no API portal may have,
// even with private addresses allowed.
var ErrAddressRefused = errors.New("address refused")

var (
	// The EC2 metadata service's IPv6 address sits in unique-local space, not link-local.
	awsIPv6Metadata = netip.MustParseAddr("fd00:ec2::254")
	ipv4Broadcast   = netip.MustParseAddr("255.255.255.255")
	sixToFour       = netip.MustParsePrefix("2002::/16")
	nat64           = netip.MustParsePrefix("64:ff9b::/96")
)

// privateAddressAllowed reports whether a portal on a private network may be at ip, as the API
// Control Plane's "permit private, block metadata" policy does: private and loopback addresses
// are allowed; link-local (where the cloud metadata endpoint lives), unspecified, multicast and
// broadcast never are, nor an IPv6 address that embeds one of them (6to4, NAT64).
func privateAddressAllowed(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsValid() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() ||
		ip.IsMulticast() || ip == ipv4Broadcast || ip == awsIPv6Metadata {
		return false
	}
	if ip.Is6() {
		b := ip.As16()
		switch {
		case sixToFour.Contains(ip):
			return privateAddressAllowed(netip.AddrFrom4([4]byte{b[2], b[3], b[4], b[5]}))
		case nat64.Contains(ip):
			return privateAddressAllowed(netip.AddrFrom4([4]byte{b[12], b[13], b[14], b[15]}))
		}
	}
	return true
}

var lookupNetIP = net.DefaultResolver.LookupNetIP

// ResolvePrivateAllowed resolves host for a portal on a private network: every address it
// resolves to must pass privateAddressAllowed.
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
		if !privateAddressAllowed(ip) {
			return nil, fmt.Errorf("%w: %s is link-local, unspecified, multicast or broadcast", ErrAddressRefused, host)
		}
		ips[i] = ip.Unmap()
	}
	return ips, nil
}

// privateDialer pins each connection to an address ResolvePrivateAllowed accepted, resolved at
// dial time so a host that later resolves elsewhere (DNS rebinding) is still refused.
type privateDialer struct{ dialer *net.Dialer }

func newPrivateDialer(timeout time.Duration) *privateDialer {
	return &privateDialer{dialer: &net.Dialer{Timeout: timeout}}
}

func (d *privateDialer) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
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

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
	"net/netip"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// With private addresses allowed, a portal may be on a private network or this host, but
// never at the cloud metadata endpoint or another address no server has, however it is written.
func TestPrivateAddressAllowed(t *testing.T) {
	allowed := []string{
		"10.0.0.5", "192.168.1.10", "172.16.0.1", "127.0.0.1", "::1", "fd12::1", "8.8.8.8",
		"::ffff:10.0.0.5",
	}
	refused := []string{
		"169.254.169.254", "::ffff:169.254.169.254", "fe80::1", "fd00:ec2::254", // metadata, link-local
		"0.0.0.0", "::", // unspecified
		"224.0.0.1", "ff02::1", "255.255.255.255", // multicast, broadcast
		"2002:a9fe:a9fe::", "64:ff9b::a9fe:a9fe", // 169.254.169.254 inside 6to4 and NAT64
	}
	for _, s := range allowed {
		assert.True(t, privateAddressAllowed(netip.MustParseAddr(s)), s)
	}
	for _, s := range refused {
		assert.False(t, privateAddressAllowed(netip.MustParseAddr(s)), s)
	}
}

// A host is refused when any address it resolves to is; DNS is checked, not only literals.
func TestResolvePrivateAllowed(t *testing.T) {
	orig := lookupNetIP
	t.Cleanup(func() { lookupNetIP = orig })
	lookupNetIP = func(_ context.Context, _, host string) ([]netip.Addr, error) {
		if host == "metadata.internal" {
			return []netip.Addr{netip.MustParseAddr("10.0.0.1"), netip.MustParseAddr("169.254.169.254")}, nil
		}
		return []netip.Addr{netip.MustParseAddr("10.0.0.7")}, nil
	}
	ips, err := ResolvePrivateAllowed(context.Background(), "portal.internal")
	require.NoError(t, err)
	assert.Equal(t, []netip.Addr{netip.MustParseAddr("10.0.0.7")}, ips)
	_, err = ResolvePrivateAllowed(context.Background(), "metadata.internal")
	require.ErrorIs(t, err, ErrAddressRefused)
	_, err = ResolvePrivateAllowed(context.Background(), "169.254.169.254")
	require.ErrorIs(t, err, ErrAddressRefused)
}

// The client dials through the guard with private addresses allowed: the metadata endpoint is
// refused before any connection is made.
func TestClientRefusesMetadataWithPrivateAllowed(t *testing.T) {
	c, err := New(Config{AllowPrivateAddresses: true, Timeout: 2 * time.Second})
	require.NoError(t, err)
	start := time.Now()
	_, err = c.Exists(context.Background(), Target{BaseURL: "https://169.254.169.254", Authorization: "Bearer k"}, MCPServer, "x")
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrAddressRefused)
	// Refused once, not retried with backoff.
	assert.Less(t, time.Since(start), 400*time.Millisecond)
}

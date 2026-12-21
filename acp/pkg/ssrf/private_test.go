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
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// With private addresses allowed, a server may be on a private network or this host, but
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
		assert.True(t, PrivateAddressAllowed(netip.MustParseAddr(s)), s)
	}
	for _, s := range refused {
		assert.False(t, PrivateAddressAllowed(netip.MustParseAddr(s)), s)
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

// The private-network client reaches a server on this host but refuses the metadata endpoint
// before dialling it.
func TestNewPrivateNetworkClient(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	t.Cleanup(srv.Close)
	c := NewPrivateNetworkClient(2 * time.Second)

	resp, err := c.Get(srv.URL)
	require.NoError(t, err)
	_ = resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	_, err = c.Get("http://169.254.169.254/latest/meta-data/")
	require.ErrorIs(t, err, ErrAddressRefused)
}

// The private client follows a redirect to any address the guard allows, up to 10 hops, and
// says when an allowed host has no address for the network asked for.
func TestNewPrivateNetworkClientRedirectsAndNetworks(t *testing.T) {
	c := NewPrivateNetworkClient(time.Second)
	hop := httptest.NewRequest(http.MethodGet, "http://10.1.2.3/", nil)
	require.NoError(t, c.CheckRedirect(hop, []*http.Request{{}}))
	assert.ErrorContains(t, c.CheckRedirect(hop, make([]*http.Request, 10)), "10 redirects")

	dial := c.Transport.(*http.Transport).DialContext
	_, err := dial(context.Background(), "tcp6", "10.1.2.3:80")
	assert.ErrorContains(t, err, "no tcp6 address for 10.1.2.3")
}

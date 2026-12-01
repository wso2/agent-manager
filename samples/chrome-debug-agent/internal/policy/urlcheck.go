// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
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

package policy

import (
	"context"
	"net"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Resolver looks up the addresses of a host. *net.Resolver satisfies it.
type Resolver interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
}

// URLVerdict is the result of checking a URL the agent wants to open.
type URLVerdict struct {
	OK     bool
	Host   string
	RuleID string
	Reason string
}

func urlDeny(rule, reason string) URLVerdict { return URLVerdict{RuleID: rule, Reason: reason} }

var extraBlocked = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),       // "this network"
	netip.MustParsePrefix("100.64.0.0/10"),   // carrier-grade NAT
	netip.MustParsePrefix("192.0.0.0/24"),    // IETF protocol assignments
	netip.MustParsePrefix("192.0.2.0/24"),    // documentation
	netip.MustParsePrefix("198.18.0.0/15"),   // benchmarking
	netip.MustParsePrefix("198.51.100.0/24"), // documentation
	netip.MustParsePrefix("203.0.113.0/24"),  // documentation
	netip.MustParsePrefix("240.0.0.0/4"),     // reserved, includes broadcast
	netip.MustParsePrefix("64:ff9b::/96"),    // NAT64, embeds IPv4
	netip.MustParsePrefix("64:ff9b:1::/48"),  // local-use NAT64
	netip.MustParsePrefix("2001:db8::/32"),   // documentation
}

// BlockedIP reports whether the agent must never connect to ip: loopback,
// private, link-local (which includes cloud metadata 169.254.169.254),
// multicast, unspecified and other non-public ranges.
func BlockedIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() || !ip.IsValid() {
		return true
	}
	for _, p := range extraBlocked {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

// numericLabel matches a label browsers may read as part of an IPv4 address
// written in decimal, octal or hex (http://2130706433/, http://0x7f.1/).
var numericLabel = regexp.MustCompile(`^(0x[0-9a-f]*|[0-9]+)$`)

func nonCanonicalIPv4(host string) bool {
	labels := strings.Split(host, ".")
	for _, l := range labels {
		if !numericLabel.MatchString(l) {
			return false
		}
	}
	// Every label is numeric. Only a plain dotted quad is acceptable, and
	// that is handled as an IP literal before this check.
	return true
}

// MatchesDomain reports whether host is covered by the allowlist. "*" allows
// any host; "example.com" allows example.com and its subdomains.
func MatchesDomain(host string, allowed []string) bool {
	for _, d := range allowed {
		d = strings.ToLower(strings.TrimSpace(d))
		if d == "*" {
			return true
		}
		d = strings.TrimPrefix(d, "*.")
		if d != "" && (host == d || strings.HasSuffix(host, "."+d)) {
			return true
		}
	}
	return false
}

// CheckURL decides whether the agent may open raw. It enforces the scheme,
// the allowlist, and that the host resolves only to public addresses.
//
// This check runs in the harness before Chrome is asked to navigate. The
// egress proxy repeats it on every connection Chrome makes, which also covers
// redirects and DNS answers that change between the two lookups.
func CheckURL(ctx context.Context, r Resolver, allowed []string, raw string) URLVerdict {
	if raw == "about:blank" {
		return URLVerdict{OK: true, Host: ""}
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return urlDeny("hard-url-invalid", "the URL could not be parsed")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return urlDeny("hard-scheme", "only http and https URLs may be opened")
	}
	if u.User != nil {
		return urlDeny("hard-userinfo", "URLs with user:password@ are not allowed")
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if host == "" {
		return urlDeny("hard-url-invalid", "the URL has no host")
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".internal") ||
		strings.HasSuffix(host, ".local") {
		return urlDeny("hard-private-host", "local and internal host names are never allowed")
	}

	if ip, err := netip.ParseAddr(host); err == nil {
		if BlockedIP(ip) {
			return urlDeny("hard-private-ip", "private, loopback, link-local and metadata addresses are never allowed")
		}
	} else if nonCanonicalIPv4(host) {
		return urlDeny("hard-numeric-host", "IP addresses written in decimal, octal or hex are not allowed")
	}

	if paymentHost(host) {
		return urlDeny("hard-payment-domain", "payment and checkout sites are never opened")
	}
	if !MatchesDomain(host, allowed) {
		return urlDeny("deny-domain-not-allowed", "the host is not in ALLOWED_DOMAINS")
	}

	if _, err := netip.ParseAddr(host); err != nil {
		lctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		addrs, err := r.LookupNetIP(lctx, "ip", host)
		if err != nil || len(addrs) == 0 {
			return urlDeny("hard-dns-failed", "the host name could not be resolved")
		}
		for _, a := range addrs {
			if BlockedIP(a) {
				return urlDeny("hard-private-ip", "the host resolves to a private or reserved address")
			}
		}
	}
	return URLVerdict{OK: true, Host: host}
}

// DefaultResolver is the system resolver.
var DefaultResolver Resolver = net.DefaultResolver

// paymentDomains are never opened, in any mode.
var paymentDomains = []string{
	"checkout.stripe.com", "billing.stripe.com", "paypal.com", "pay.google.com",
	"payments.google.com", "pay.amazon.com", "checkout.shopify.com", "squareup.com",
	"adyen.com", "braintreegateway.com", "klarna.com", "afterpay.com",
}

func paymentHost(host string) bool { return MatchesDomain(host, paymentDomains) }

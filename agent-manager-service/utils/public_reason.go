// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs licenses this file to you under the Apache License,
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

package utils

import (
	"errors"
	"net"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
)

// PublicReason returns the text of err that is safe to send to an API caller as
// an error response's reason or message.
//
// The ErrorResponse contract says reason is sanitized, but an error's text is
// built for logs: the service's own wording ("endpoint "x" upstream url: url
// host could not be resolved") is followed by whatever low-level error it
// wrapped ("lookup x on 10.0.0.10:53: no such host"), which can carry resolver
// and pod addresses, internal URLs, file paths or database detail. So:
//
//   - A ValidationError's Reason was written for the caller and is returned as is.
//   - Otherwise the text is cut where the first wrapped low-level error begins,
//     keeping the service's wording and dropping what that error adds.
//   - Any non-public IP address still left in the text is replaced.
//
// The full error is unchanged, so callers keep logging err itself; only what
// reaches the response goes through here. It returns "" when nothing is left.
func PublicReason(err error) string {
	if err == nil {
		return ""
	}
	if ve := IsValidationError(err); ve != nil {
		return redactInternalAddresses(ve.Reason)
	}
	text := err.Error()
	for _, inner := range internalErrors(err) {
		innerText := inner.Error()
		if innerText == "" {
			continue
		}
		if i := strings.Index(text, innerText); i >= 0 {
			text = text[:i]
		}
	}
	text = strings.TrimRight(text, ": \t\n")
	return redactInternalAddresses(text)
}

// PublicMessage is PublicReason with a fallback for when nothing safe is left,
// for a response's user-facing message, which must not be empty.
func PublicMessage(err error, fallback string) string {
	if msg := PublicReason(err); msg != "" {
		return msg
	}
	return fallback
}

// internalErrors returns the errors in err's tree whose text describes the
// platform rather than the caller's request: network and resolver failures,
// outbound HTTP calls, file system errors and database errors. errors.As finds
// the outermost of each type, whose text holds anything it wraps in turn.
func internalErrors(err error) []error {
	var found []error
	collectAs[*net.DNSError](err, &found)
	collectAs[*net.OpError](err, &found)
	collectAs[*net.AddrError](err, &found)
	collectAs[*url.Error](err, &found)
	collectAs[*os.PathError](err, &found)
	collectAs[*os.LinkError](err, &found)
	collectAs[*os.SyscallError](err, &found)
	collectAs[*pgconn.PgError](err, &found)
	collectAs[*pgconn.ConnectError](err, &found)
	return found
}

func collectAs[T error](err error, found *[]error) {
	var target T
	if errors.As(err, &target) {
		*found = append(*found, target)
	}
}

var (
	ipv4Candidate = regexp.MustCompile(`\b\d{1,3}(?:\.\d{1,3}){3}(?::\d{1,5})?\b`)
	ipv6Candidate = regexp.MustCompile(`\[?[0-9A-Fa-f]{0,4}(?::[0-9A-Fa-f]{0,4}){2,7}(?:%[0-9A-Za-z]+)?(?:\]:\d{1,5}|\])?`)
	cgnatPrefix   = netip.MustParsePrefix("100.64.0.0/10")
)

// redactedAddress replaces a non-public IP address in a response.
const redactedAddress = "[internal address]"

// redactInternalAddresses replaces every non-public IP address in s. Public
// addresses are left alone: they are usually the caller's own input.
func redactInternalAddresses(s string) string {
	replace := func(candidate string) string {
		ip, err := netip.ParseAddr(addressPart(candidate))
		if err != nil {
			return candidate
		}
		if isNonPublicAddr(ip.Unmap()) {
			return redactedAddress
		}
		return candidate
	}
	s = ipv4Candidate.ReplaceAllStringFunc(s, replace)
	return ipv6Candidate.ReplaceAllStringFunc(s, replace)
}

// addressPart strips brackets and a trailing port from an address candidate.
func addressPart(candidate string) string {
	if strings.HasPrefix(candidate, "[") {
		if end := strings.Index(candidate, "]"); end > 0 {
			return candidate[1:end]
		}
	}
	if strings.Count(candidate, ":") == 1 {
		return candidate[:strings.Index(candidate, ":")]
	}
	return strings.Trim(candidate, "[]")
}

func isNonPublicAddr(ip netip.Addr) bool {
	return ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsUnspecified() || cgnatPrefix.Contains(ip) || !ip.IsGlobalUnicast() && !ip.IsMulticast()
}

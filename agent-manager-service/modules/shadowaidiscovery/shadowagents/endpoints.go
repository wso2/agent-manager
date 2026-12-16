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

package shadowagents

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

var placeholderRE = regexp.MustCompile(`\{([a-zA-Z]+)\}`)

// ValidateEndpoint checks an endpoint the user entered: an absolute http(s)
// URL with a host, no user info, query or fragment, and only the
// placeholders the endpoint declares.
func ValidateEndpoint(spec EndpointSpec, raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fmt.Errorf("%s: a URL is required", spec.Label)
	}
	allowed := map[string]bool{}
	for _, p := range spec.Placeholders {
		allowed[p] = true
	}
	for _, m := range placeholderRE.FindAllStringSubmatch(raw, -1) {
		if !allowed[m[1]] {
			return fmt.Errorf("%s: unknown placeholder {%s}", spec.Label, m[1])
		}
	}
	// Parse with the placeholders filled in, so {location}-host parses.
	probe := placeholderRE.ReplaceAllString(raw, "x")
	u, err := url.Parse(probe)
	if err != nil || u.Host == "" {
		return fmt.Errorf("%s: not a valid URL", spec.Label)
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return fmt.Errorf("%s: the URL must start with https:// or http://", spec.Label)
	}
	// A host is compared as written but dialled in its punycode form, so a
	// non-ASCII host (İ lowercases to i) could pass for another host.
	for i := 0; i < len(u.Host); i++ {
		if u.Host[i] >= 0x80 {
			return fmt.Errorf("%s: use the xn-- (punycode) form of the host", spec.Label)
		}
	}
	if u.User != nil {
		return fmt.Errorf("%s: the URL must not contain a user name or password", spec.Label)
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("%s: the URL must not contain a query or fragment", spec.Label)
	}
	return nil
}

// EndpointOrigin returns an endpoint URL's origin, scheme://host[:port],
// with ASCII letters lowercased (other characters are kept, so a non-ASCII
// host never matches an ASCII one) and without a default port (443 for https, 80 for http). A
// placeholder in the host is kept as written, so a template and a concrete
// host differ. It is compared to tell a host change from a path change; any
// other difference in the authority counts as a change.
func EndpointOrigin(raw string) string {
	s := asciiLower(strings.TrimSpace(raw))
	scheme, rest, ok := strings.Cut(s, "://")
	if !ok {
		return s
	}
	host := rest
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		host = rest[:i]
	}
	switch scheme {
	case "https":
		host = strings.TrimSuffix(host, ":443")
	case "http":
		host = strings.TrimSuffix(host, ":80")
	}
	return scheme + "://" + host
}

// asciiLower lowercases ASCII letters only. strings.ToLower also folds some
// non-ASCII letters to ASCII ones (U+0130 İ to i), which would make a host
// that is dialled as punycode compare equal to an official host.
func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	return string(b)
}

// IsPlainHTTP reports whether an endpoint URL uses http:// rather than https://.
func IsPlainHTTP(raw string) bool {
	return strings.HasPrefix(asciiLower(strings.TrimSpace(raw)), "http://")
}

// EndpointOriginsChanged reports whether any endpoint of a connection would be
// called at a different origin after an edit: a plain endpoint (an absent one
// is the official default), or one value's URL ("<key>@<value>"), whose old
// and new URLs are each the override when set, else the template filled in.
// Only keys of the provider's current endpoints are compared: a connection
// saved before an endpoint was removed may still hold its key, which the
// service drops on save and never calls.
func EndpointOriginsChanged(spec ProviderSpec, before, after map[string]string) bool {
	known := map[string]bool{}
	for _, e := range spec.Endpoints {
		known[e.Key] = true
	}
	keys := map[string]bool{}
	for k := range known {
		keys[k] = true
	}
	for _, m := range []map[string]string{before, after} {
		for k := range m {
			base, _, perValue := SplitValueKey(k)
			if !perValue {
				base = k
			}
			if known[base] {
				keys[k] = true
			}
		}
	}
	for k := range keys {
		if EndpointOrigin(effectiveEndpoint(spec, before, k)) != EndpointOrigin(effectiveEndpoint(spec, after, k)) {
			return true
		}
	}
	return false
}

// effectiveEndpoint is the URL a connection with these endpoints calls for
// key: the stored value or the official default, and for "<key>@<value>"
// the override or the template filled in with value.
func effectiveEndpoint(spec ProviderSpec, endpoints map[string]string, key string) string {
	base, value, perValue := SplitValueKey(key)
	if !perValue {
		base = key
	}
	var e *EndpointSpec
	for i := range spec.Endpoints {
		if spec.Endpoints[i].Key == base {
			e = &spec.Endpoints[i]
		}
	}
	tmpl := strings.TrimSpace(endpoints[base])
	if tmpl == "" && e != nil {
		tmpl = e.Default
	}
	if !perValue {
		return tmpl
	}
	if v := strings.TrimSpace(endpoints[key]); v != "" {
		return v
	}
	if e == nil || len(e.Placeholders) != 1 {
		return tmpl
	}
	if filled, err := Expand(tmpl, map[string]string{e.Placeholders[0]: value}); err == nil {
		return filled
	}
	return tmpl
}

// IsOfficialHost reports whether an endpoint's host is one the provider
// officially serves it from. A false result only produces a warning.
func IsOfficialHost(spec EndpointSpec, raw string) bool {
	if len(spec.OfficialHostSuffixes) == 0 {
		return true
	}
	u, err := url.Parse(placeholderRE.ReplaceAllString(strings.TrimSpace(raw), "x"))
	if err != nil || u.Scheme != "https" {
		return false
	}
	host := asciiLower(u.Hostname())
	for _, s := range spec.OfficialHostSuffixes {
		s = asciiLower(s)
		if host == strings.TrimPrefix(s, ".") || strings.HasSuffix(host, s) || strings.HasSuffix(host, "."+s) || strings.HasSuffix(host, "-"+s) {
			return true
		}
	}
	return false
}

// Expand fills an endpoint template's placeholders and trims a trailing
// slash. It fails if a placeholder is left unfilled.
func Expand(tmpl string, vars map[string]string) (string, error) {
	var missing []string
	out := placeholderRE.ReplaceAllStringFunc(tmpl, func(m string) string {
		name := m[1 : len(m)-1]
		v, ok := vars[name]
		if !ok || v == "" {
			missing = append(missing, name)
			return m
		}
		return v
	})
	if len(missing) > 0 {
		return "", fmt.Errorf("the endpoint needs a value for {%s}", strings.Join(missing, "}, {"))
	}
	return strings.TrimRight(strings.TrimSpace(out), "/"), nil
}

// EndpointOf returns the connection's value for an endpoint key, falling
// back to the provider's official default.
func EndpointOf(conn Connection, key string) string {
	if v := strings.TrimSpace(conn.Config.Endpoints[key]); v != "" {
		return v
	}
	return DefaultEndpoints(conn.Provider)[key]
}

// Per-value endpoints. An endpoint with one placeholder ({region},
// {location}) is used once per value the connection scans; the user can
// replace the URL of one value, stored as "<endpoint key>@<value>".
const valueSep = "@"

// placeValueRE bounds a placeholder value (a region or location code).
var placeValueRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// awsRegionRE matches an AWS region code such as us-east-1 or us-gov-west-1.
var awsRegionRE = regexp.MustCompile(`^[a-z]{2}(-[a-z]+)+-[0-9]+$`)

// ValueOverrideKey is the endpoints-map key of one value's URL.
func ValueOverrideKey(key, value string) string { return key + valueSep + value }

// SplitValueKey splits an endpoints-map key "<key>@<value>"; ok is false for
// a plain endpoint key.
func SplitValueKey(k string) (key, value string, ok bool) {
	key, value, ok = strings.Cut(k, valueSep)
	return key, value, ok && key != "" && value != ""
}

// ValidRegion reports whether s is an AWS region code.
func ValidRegion(s string) bool { return awsRegionRE.MatchString(s) }

// ValidPlaceValue reports whether s can fill an endpoint placeholder.
func ValidPlaceValue(s string) bool { return placeValueRE.MatchString(s) }

// PerValue reports whether the endpoint is used once per value.
func (e EndpointSpec) PerValue() bool {
	return len(e.Placeholders) == 1 && (e.FillFrom != "" || len(e.FillValues) > 0)
}

// ValueEndpoint returns an endpoint's URL for one value of its placeholder:
// the URL the user set for that value, or the template filled in.
func ValueEndpoint(conn Connection, key, placeholder, value string) (string, error) {
	if v := strings.TrimSpace(conn.Config.Endpoints[ValueOverrideKey(key, value)]); v != "" {
		return strings.TrimRight(v, "/"), nil
	}
	return Expand(EndpointOf(conn, key), map[string]string{placeholder: value})
}

// RegionEndpoint is ValueEndpoint for a {region} endpoint.
func RegionEndpoint(conn Connection, key, region string) (string, error) {
	return ValueEndpoint(conn, key, "region", region)
}

// MustExpand is Expand for templates without placeholders, or with every
// placeholder given; it returns "" when the template cannot be expanded.
func MustExpand(tmpl string, vars map[string]string) string {
	s, err := Expand(tmpl, vars)
	if err != nil {
		return ""
	}
	return s
}

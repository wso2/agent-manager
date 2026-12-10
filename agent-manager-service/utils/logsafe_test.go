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
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSanitizeErrorForLog(t *testing.T) {
	if got := SanitizeErrorForLog(nil); got != "" {
		t.Fatalf("nil error: got %q, want empty", got)
	}
	err := errors.New("bad handle\r\nlevel=ERROR msg=forged\x1b[31m")
	if got, want := SanitizeErrorForLog(err), "bad handlelevel=ERROR msg=forged[31m"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestSanitizeAllForLogLeavesInputUnchanged(t *testing.T) {
	in := []string{"a\nb", "c"}
	got := SanitizeAllForLog(in)
	if got[0] != "ab" || got[1] != "c" || in[0] != "a\nb" {
		t.Fatalf("got %q, input now %q", got, in)
	}
}

func TestTrustedClientIP(t *testing.T) {
	for name, tc := range map[string]struct {
		remote string
		xff    []string
		hops   int
		want   string
	}{
		"no header uses the peer":                     {remote: "10.0.0.1:4242", hops: 1, want: "10.0.0.1"},
		"one proxy: the entry it appended":            {remote: "10.0.0.1:4242", xff: []string{"198.51.100.7"}, hops: 1, want: "198.51.100.7"},
		"caller-set entries are ignored":              {remote: "10.0.0.1:4242", xff: []string{"203.0.113.9, 198.51.100.7"}, hops: 1, want: "198.51.100.7"},
		"two proxies: the entry the first appended":   {remote: "10.0.0.1:4242", xff: []string{"203.0.113.9, 198.51.100.7, 10.0.0.9"}, hops: 2, want: "198.51.100.7"},
		"entries across header lines":                 {remote: "10.0.0.1:4242", xff: []string{"203.0.113.9", "198.51.100.7"}, hops: 1, want: "198.51.100.7"},
		"fewer entries than proxies uses the peer":    {remote: "10.0.0.1:4242", xff: []string{"198.51.100.7"}, hops: 2, want: "10.0.0.1"},
		"an entry that is not an IP uses the peer":    {remote: "10.0.0.1:4242", xff: []string{"198.51.100.7, unknown"}, hops: 1, want: "10.0.0.1"},
		"no trusted proxy uses the peer":              {remote: "10.0.0.1:4242", xff: []string{"198.51.100.7"}, hops: 0, want: "10.0.0.1"},
		"IPv6 entries are normalised":                 {remote: "[::1]:4242", xff: []string{"2001:DB8::1"}, hops: 1, want: "2001:db8::1"},
		"a peer without a port is used as it is":      {remote: "10.0.0.1", hops: 1, want: "10.0.0.1"},
		"negative hops trust no entry":                {remote: "10.0.0.1:4242", xff: []string{"198.51.100.7"}, hops: -1, want: "10.0.0.1"},
		"an empty entry from the proxy uses the peer": {remote: "10.0.0.1:4242", xff: []string{"198.51.100.7, "}, hops: 1, want: "10.0.0.1"},
	} {
		t.Run(name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/", nil)
			r.RemoteAddr = tc.remote
			for _, v := range tc.xff {
				r.Header.Add("X-Forwarded-For", v)
			}
			if got := TrustedClientIP(r, tc.hops); got != tc.want {
				t.Errorf("TrustedClientIP = %q, want %q", got, tc.want)
			}
		})
	}
}

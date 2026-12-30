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

package cmdutil

import (
	"testing"
	"time"
)

func TestParseDuration(t *testing.T) {
	tests := []struct {
		in   string
		want time.Duration
		ok   bool
	}{
		// Empty defaults to the 24h window.
		{in: "", want: 24 * time.Hour, ok: true},
		{in: "1d", want: 24 * time.Hour, ok: true},
		{in: "7d", want: 7 * 24 * time.Hour, ok: true},
		{in: "30d", want: 30 * 24 * time.Hour, ok: true},
		{in: "106751d", want: 106751 * 24 * time.Hour, ok: true},
		{in: "1h", want: time.Hour, ok: true},
		{in: "30m", want: 30 * time.Minute, ok: true},
		{in: "1h30m", want: 90 * time.Minute, ok: true},
		// Fractional hours are what time.ParseDuration takes.
		{in: "1.5h", want: 90 * time.Minute, ok: true},

		// A day count that is not a whole number of days is rejected, not
		// truncated: 1.5d used to become 1d.
		{in: "1.5d", ok: false},
		{in: "0.5d", ok: false},
		// Trailing characters after the day count are rejected, not
		// read as the number before them: 2xd used to become 2d, 7dd 7d.
		{in: "2xd", ok: false},
		{in: "7dd", ok: false},
		{in: "1 d", ok: false},
		{in: "d", ok: false},
		// Zero, negative and overflowing day counts are rejected so callers
		// never build a window that ends before it starts.
		{in: "0d", ok: false},
		{in: "-3d", ok: false},
		{in: "106752d", ok: false},
		// At 213504 days the overflow wraps to a positive duration.
		{in: "213504d", ok: false},
		{in: "999999999d", ok: false},
		// The rest is left to time.ParseDuration, which rejects these too.
		{in: "0s", ok: false},
		{in: "-1h", ok: false},
		{in: "abc", ok: false},
	}
	for _, tc := range tests {
		got, err := ParseDuration(tc.in)
		if tc.ok {
			if err != nil {
				t.Errorf("ParseDuration(%q) = %v, want %v, no error", tc.in, got, tc.want)
				continue
			}
			if got != tc.want {
				t.Errorf("ParseDuration(%q) = %v, want %v", tc.in, got, tc.want)
			}
			continue
		}
		if err == nil {
			t.Errorf("ParseDuration(%q) = %v, want an error", tc.in, got)
		}
	}
}

func TestResolveSinceWindowRejectsPartialDay(t *testing.T) {
	for _, in := range []string{"1.5d", "2xd"} {
		if _, _, err := ResolveSinceWindow(in); err == nil {
			t.Errorf("ResolveSinceWindow(%q) returned no error, want an error", in)
		}
	}
}

func TestResolveSinceWindow(t *testing.T) {
	start, end, err := ResolveSinceWindow("2d")
	if err != nil {
		t.Fatalf("ResolveSinceWindow(\"2d\") returned error: %v", err)
	}
	s, err := time.Parse(time.RFC3339, start)
	if err != nil {
		t.Fatalf("start %q is not RFC 3339: %v", start, err)
	}
	e, err := time.Parse(time.RFC3339, end)
	if err != nil {
		t.Fatalf("end %q is not RFC 3339: %v", end, err)
	}
	if got, want := e.Sub(s), 48*time.Hour; got != want {
		t.Errorf("window from --since 2d = %v, want %v", got, want)
	}
}

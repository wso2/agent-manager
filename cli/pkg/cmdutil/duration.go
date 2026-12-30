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
	"fmt"
	"math"
	"strconv"
	"time"
)

// ParseDuration extends time.ParseDuration with a "d" (days) suffix.
// Empty input defaults to 24h. Zero and negative durations are rejected so
// callers don't produce a future-dated start time.
func ParseDuration(s string) (time.Duration, error) {
	if s == "" {
		return 24 * time.Hour, nil
	}
	if s[len(s)-1] == 'd' {
		const day = 24 * time.Hour
		const maxDays = math.MaxInt64 / int64(day)
		n, err := strconv.ParseInt(s[:len(s)-1], 10, 64)
		if err != nil || n <= 0 || n > maxDays {
			return 0, fmt.Errorf("invalid duration: %s", s)
		}
		return time.Duration(n) * day, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, err
	}
	if d <= 0 {
		return 0, fmt.Errorf("invalid duration: %s (must be positive)", s)
	}
	return d, nil
}

// ResolveSinceWindow turns a --since string into an RFC3339 [start, end] pair
// anchored at now (UTC). end is "now"; start is "now - since". Returns a
// FlagError wrapped via the caller if parsing fails.
func ResolveSinceWindow(since string) (start, end string, err error) {
	dur, perr := ParseDuration(since)
	if perr != nil {
		return "", "", perr
	}
	now := time.Now().UTC()
	return now.Add(-dur).Format(time.RFC3339), now.Format(time.RFC3339), nil
}

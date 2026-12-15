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

package app

import (
	"fmt"
	"strconv"
	"strings"
)

// memoryLimitEnv is the container's memory limit in bytes. The Helm chart
// sets it from the container's resources.limits.memory, and only when that
// is set.
const memoryLimitEnv = "AMP_MEMORY_LIMIT_BYTES"

// goMemoryLimit returns the soft memory limit for the Go runtime: 90% of
// the container's memory limit (AMP_MEMORY_LIMIT_BYTES), so the garbage
// collector works harder as the heap nears the limit instead of the
// container being killed. It returns 0 when there is nothing to set:
// GOMEMLIMIT is set (the runtime applies it itself), or no container limit
// is given. A value that is not a positive whole number is an error.
func goMemoryLimit(getenv func(string) string) (int64, error) {
	if getenv("GOMEMLIMIT") != "" {
		return 0, nil
	}
	v := strings.TrimSpace(getenv(memoryLimitEnv))
	if v == "" {
		return 0, nil
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("%s must be a positive number of bytes, got %q", memoryLimitEnv, v)
	}
	return n - n/10, nil
}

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

package gwsvc

import (
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwutil"
)

const (
	// reportWarnInterval is how often a warning for one report row is logged.
	reportWarnInterval = time.Minute
	// reportWarnMaxKeys bounds the rows remembered; past it the memory starts over.
	reportWarnMaxKeys = 1024
)

var reportWarns = struct {
	mu   sync.Mutex
	last map[string]time.Time
}{last: map[string]time.Time{}}

// warnLimited logs a warning for a rejected report row at most once a minute per key, so a
// gateway repeating a bad total at every flush does not flood the log.
func warnLimited(key, msg string, args ...any) {
	now := time.Now()
	reportWarns.mu.Lock()
	if t, ok := reportWarns.last[key]; ok && now.Sub(t) < reportWarnInterval {
		reportWarns.mu.Unlock()
		return
	}
	if len(reportWarns.last) >= reportWarnMaxKeys {
		reportWarns.last = map[string]time.Time{}
	}
	reportWarns.last[key] = now
	reportWarns.mu.Unlock()
	slog.Warn(msg, args...)
}

// amountReason says why a reported amount was rejected without repeating its value, which
// a gateway fully controls: only its length.
func amountReason(field, value string) string {
	return fmt.Sprintf("%s is not a canonical non-negative decimal (length %d, at most %d characters)",
		field, len(value), gwutil.MaxAmountLength)
}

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

package controllers

import (
	"sync"
	"sync/atomic"
	"testing"

	"github.com/wso2/agent-manager/agent-manager-observer/observer"
)

// Concurrent reservations never hand out more than the request's budget.
func FuzzReserveLeafFetches(f *testing.F) {
	f.Add([]byte{50, 50, 200, 0, 7}, int32(0))
	f.Add([]byte{255}, int32(maxLeafFetchesPerRequest-1))
	f.Fuzz(func(t *testing.T, wants []byte, start int32) {
		start = max(0, min(start, maxLeafFetchesPerRequest))
		used := new(atomic.Int32)
		used.Store(start)
		var granted atomic.Int32
		var wg sync.WaitGroup
		for _, w := range wants {
			wg.Add(1)
			go func(want int) {
				defer wg.Done()
				n := reserveLeafFetches(used, want)
				if n < 0 || n > want {
					t.Errorf("reserveLeafFetches(%d) = %d", want, n)
				}
				granted.Add(int32(n))
			}(int(w))
		}
		wg.Wait()
		if got := start + granted.Load(); got > maxLeafFetchesPerRequest || got != used.Load() {
			t.Fatalf("granted %d from %d, counter %d, budget %d", granted.Load(), start, used.Load(), maxLeafFetchesPerRequest)
		}
	})
}

// The kept traces fit the export's span budget, and the next one would not.
func FuzzTracesWithinSpanBudget(f *testing.F) {
	f.Add([]byte{0, 1, 2, 3}, 1000)
	f.Add([]byte{255, 255}, -1)
	f.Fuzz(func(t *testing.T, counts []byte, scale int) {
		traces := make([]observer.TraceInfo, len(counts))
		for i, c := range counts {
			traces[i].SpanCount = int(c) * scale
		}
		n := tracesWithinSpanBudget(traces)
		total := 0
		for _, tr := range traces[:n] {
			total += exportSpanLimit(tr)
		}
		if total > maxExportSpans {
			t.Fatalf("kept %d traces holding %d spans, budget %d", n, total, maxExportSpans)
		}
		if n < len(traces) && total+exportSpanLimit(traces[n]) <= maxExportSpans {
			t.Fatalf("left out trace %d although it fits", n)
		}
	})
}

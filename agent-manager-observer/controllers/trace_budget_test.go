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
	"context"
	"fmt"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wso2/agent-manager/agent-manager-observer/observer"
)

// A list request stops fetching leaf LLM spans once its budget is spent.
func TestEnrichTrace_LeafFetchesStopAtRequestBudget(t *testing.T) {
	const leaves, left = 10, 3
	spans := make([]observer.SpanInfo, 0, leaves)
	details := make(map[string]*observer.SpanDetailsResponse, leaves)
	start := time.Now().Add(-time.Hour)
	for i := range leaves {
		id := fmt.Sprintf("leaf-%02d", i)
		spans = append(spans, observer.SpanInfo{SpanID: id, SpanName: "openai.chat", ParentSpanID: "root", StartTime: start.Add(time.Duration(i) * time.Second)})
		details[id] = &observer.SpanDetailsResponse{SpanID: id, SpanName: "openai.chat", Attributes: map[string]interface{}{
			"gen_ai.usage.input_tokens":  float64(1),
			"gen_ai.usage.output_tokens": float64(1),
		}}
	}
	fake := &fakeObserverClient{spans: spans, spanDetails: details}
	used := new(atomic.Int32)
	used.Store(maxLeafFetchesPerRequest - left)

	res, _ := NewTracingController(fake).enrichTrace(context.Background(), baseParams(), baseTraceInfo(leaves+1),
		makeRootSpan("root", map[string]interface{}{}), nil, testFetchSem(), used, testMCP())

	if got := atomic.LoadInt32(&fake.getSpanDetailsCalls); got != left {
		t.Errorf("GetSpanDetails calls = %d, want %d", got, left)
	}
	if res.tokenUsage == nil || !res.tokenUsage.Partial {
		t.Errorf("tokenUsage = %+v, want Partial", res.tokenUsage)
	}
}

// The trace output falls back to the final LLM call's reply. A request budget that cuts the leaves still
// fetches the final one, and when it can't be read the output is left unset rather than taken from an
// earlier call, whose reply is not the trace's answer.
func TestEnrichTrace_OutputFallbackNeedsTheFinalLeaf(t *testing.T) {
	const leaves = 3
	spans := make([]observer.SpanInfo, 0, leaves)
	details := make(map[string]*observer.SpanDetailsResponse, leaves)
	start := time.Now().Add(-time.Hour)
	for i := range leaves {
		id := fmt.Sprintf("leaf-%02d", i)
		spans = append(spans, observer.SpanInfo{SpanID: id, SpanName: "openai.chat", ParentSpanID: "root", StartTime: start.Add(time.Duration(i) * time.Second)})
		details[id] = &observer.SpanDetailsResponse{SpanID: id, SpanName: "openai.chat", Attributes: map[string]interface{}{
			"gen_ai.output.messages": fmt.Sprintf(`[{"role":"assistant","parts":[{"type":"text","content":"answer-%d"}]}]`, i),
		}}
	}
	finalFails := func(id string) error {
		if id == "leaf-02" {
			return fmt.Errorf("fake: %s unavailable", id)
		}
		return nil
	}
	for name, tc := range map[string]struct {
		left     int32
		failCall func(string) error
		want     interface{}
		fetched  []string
	}{
		"every leaf read":         {left: leaves, want: "answer-2", fetched: []string{"leaf-00", "leaf-01", "leaf-02"}},
		"budget keeps final leaf": {left: 2, want: "answer-2", fetched: []string{"leaf-00", "leaf-02"}},
		"final leaf fails":        {left: leaves, failCall: finalFails, want: nil, fetched: []string{"leaf-00", "leaf-01", "leaf-02"}},
	} {
		t.Run(name, func(t *testing.T) {
			fake := &fakeObserverClient{spans: spans, spanDetails: details, failCall: tc.failCall}
			used := new(atomic.Int32)
			used.Store(maxLeafFetchesPerRequest - tc.left)

			res, _ := NewTracingController(fake).enrichTrace(context.Background(), baseParams(), baseTraceInfo(leaves+1),
				makeRootSpan("root", map[string]interface{}{}), nil, testFetchSem(), used, testMCP())

			if res.output != tc.want {
				t.Errorf("output = %v, want %v", res.output, tc.want)
			}
			got := append([]string(nil), fake.detailSpanIDs...)
			slices.Sort(got)
			if !slices.Equal(got, tc.fetched) {
				t.Errorf("fetched leaves = %v, want %v", got, tc.fetched)
			}
		})
	}
}

func TestKeepFinalLeaf(t *testing.T) {
	leaves := []observer.SpanInfo{{SpanID: "a"}, {SpanID: "b"}, {SpanID: "c"}, {SpanID: "d"}}
	ids := func(s []observer.SpanInfo) []string {
		out := make([]string, 0, len(s))
		for _, l := range s {
			out = append(out, l.SpanID)
		}
		return out
	}
	for n, want := range map[int][]string{0: {}, 1: {"d"}, 2: {"a", "d"}, 4: {"a", "b", "c", "d"}, 9: {"a", "b", "c", "d"}} {
		if got := ids(keepFinalLeaf(leaves, n)); !slices.Equal(got, want) {
			t.Errorf("keepFinalLeaf(n=%d) = %v, want %v", n, got, want)
		}
	}
	if got := ids(leaves); !slices.Equal(got, []string{"a", "b", "c", "d"}) {
		t.Errorf("input changed to %v", got)
	}
}

// An export stops taking traces once their spans would pass maxExportSpans.
func TestExportTraces_StopsAtSpanBudget(t *testing.T) {
	const fit = maxExportSpans / MaxSpansPerRequest
	now := time.Now()
	traces := make([]observer.TraceInfo, 0, fit+5)
	for i := range fit + 5 {
		traces = append(traces, observer.TraceInfo{
			TraceID: fmt.Sprintf("trace-%d", i), RootSpanID: "root",
			StartTime: now.Add(-time.Minute), EndTime: now, SpanCount: 5 * MaxSpansPerRequest,
		})
	}
	fake := &fakeObserverClient{
		traces: traces,
		spans:  []observer.SpanInfo{{SpanID: "root", SpanName: "invoke_agent", StartTime: now.Add(-time.Minute), EndTime: now}},
	}

	resp, err := NewTracingController(fake).ExportTraces(context.Background(), baseParams())
	if err != nil {
		t.Fatalf("ExportTraces returned error: %v", err)
	}
	if len(fake.spansTraceIDs) != fit || len(resp.Traces) != fit {
		t.Errorf("fetched %d traces and exported %d, want %d", len(fake.spansTraceIDs), len(resp.Traces), fit)
	}
	if !resp.Truncated || !resp.TracesOmitted {
		t.Errorf("truncated = %v, tracesOmitted = %v, want both true", resp.Truncated, resp.TracesOmitted)
	}
}

func TestExportSpanLimit(t *testing.T) {
	for count, want := range map[int]int{0: MaxSpansPerRequest, -5: MaxSpansPerRequest, 1: 1, MaxSpansPerRequest + 1: MaxSpansPerRequest} {
		if got := exportSpanLimit(observer.TraceInfo{SpanCount: count}); got != want {
			t.Errorf("exportSpanLimit(SpanCount=%d) = %d, want %d", count, got, want)
		}
	}
}

func TestReserveLeafFetches_LastOne(t *testing.T) {
	used := new(atomic.Int32)
	used.Store(maxLeafFetchesPerRequest - 1)
	if got := reserveLeafFetches(used, 5); got != 1 {
		t.Errorf("reserved %d with one left, want 1", got)
	}
	if got := reserveLeafFetches(used, 1); got != 0 {
		t.Errorf("reserved %d with none left, want 0", got)
	}
}

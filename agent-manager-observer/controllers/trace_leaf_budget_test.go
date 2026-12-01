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
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wso2/agent-manager/agent-manager-observer/observer"
)

// leafSpecs builds one trace's leaf LLM spans in start order, the details holding attrs(j) for leaf j.
func leafSpecs(traceID string, start time.Time, n int, attrs func(j int) map[string]interface{}) (
	[]observer.SpanInfo, map[string]*observer.SpanDetailsResponse,
) {
	spans := make([]observer.SpanInfo, 0, n)
	details := make(map[string]*observer.SpanDetailsResponse, n)
	for j := range n {
		id := fmt.Sprintf("%s-leaf-%02d", traceID, j)
		spans = append(spans, observer.SpanInfo{SpanID: id, SpanName: "openai.chat", ParentSpanID: "root",
			StartTime: start.Add(time.Duration(j) * time.Millisecond)})
		details[id] = &observer.SpanDetailsResponse{SpanID: id, SpanName: "openai.chat", Attributes: attrs(j)}
	}
	return spans, details
}

// aggregateWithBudget aggregates spans' leaves with left leaf fetches remaining in the request.
func aggregateWithBudget(spans []observer.SpanInfo, details map[string]*observer.SpanDetailsResponse, left int32) (
	input, output interface{}, conversationID string, idUnread bool,
) {
	fake := &fakeObserverClient{spans: spans, spanDetails: details}
	used := new(atomic.Int32)
	used.Store(maxLeafFetchesPerRequest - left)
	input, output, _, _, conversationID, _, idUnread, _ = NewTracingController(fake).aggregateFromLeafLLMSpans(
		context.Background(), "t", spans, false, testFetchSem(), used)
	return input, output, conversationID, idUnread
}

// The caps keep the final leaf, so the leaves they leave out sit just before it. A conversation ID seen only on
// that final leaf is not the trace's first, so it is reported unread; one seen before the gap is not.
func TestAggregateFromLeafLLMSpans_IDPastLeftOutLeavesIsUnread(t *testing.T) {
	for name, tc := range map[string]struct {
		ids          []string
		left         int32
		wantID       string
		wantIDUnread bool
	}{
		"first ID left out":      {ids: []string{"", "A", "B"}, left: 2, wantID: "B", wantIDUnread: true},
		"first ID kept":          {ids: []string{"A", "x", "B"}, left: 2, wantID: "A", wantIDUnread: false},
		"only final leaf kept":   {ids: []string{"A", "A", "A"}, left: 1, wantID: "A", wantIDUnread: true},
		"every leaf read":        {ids: []string{"", "A", "B"}, left: 3, wantID: "A", wantIDUnread: false},
		"no ID on any leaf read": {ids: []string{"", "A", ""}, left: 2, wantID: "", wantIDUnread: true},
	} {
		t.Run(name, func(t *testing.T) {
			spans, details := leafSpecs("t", time.Now().Add(-time.Hour), len(tc.ids), func(j int) map[string]interface{} {
				if tc.ids[j] == "" {
					return map[string]interface{}{}
				}
				return map[string]interface{}{"session.id": tc.ids[j]}
			})
			_, _, id, idUnread := aggregateWithBudget(spans, details, tc.left)
			if id != tc.wantID || idUnread != tc.wantIDUnread {
				t.Errorf("conversationID, idUnread = %q, %v; want %q, %v", id, idUnread, tc.wantID, tc.wantIDUnread)
			}
		})
	}
}

// The input preview is the first input: a leaf kept after left-out leaves is a later call, so its input is not
// used. The output still comes from the final leaf.
func TestAggregateFromLeafLLMSpans_InputNeedsTheLeavesBeforeTheGap(t *testing.T) {
	spans, details := leafSpecs("t", time.Now().Add(-time.Hour), 3, func(j int) map[string]interface{} {
		return map[string]interface{}{
			"gen_ai.input.messages":  fmt.Sprintf(`[{"role":"user","parts":[{"type":"text","content":"question %d"}]}]`, j),
			"gen_ai.output.messages": fmt.Sprintf(`[{"role":"assistant","parts":[{"type":"text","content":"answer %d"}]}]`, j),
		}
	})
	for name, tc := range map[string]struct {
		left       int32
		wantInput  interface{}
		wantOutput interface{}
	}{
		"only final leaf kept": {left: 1, wantInput: nil, wantOutput: "answer 2"},
		"first leaf kept":      {left: 2, wantInput: "question 0", wantOutput: "answer 2"},
		"every leaf read":      {left: 3, wantInput: "question 0", wantOutput: "answer 2"},
	} {
		t.Run(name, func(t *testing.T) {
			input, output, _, _ := aggregateWithBudget(spans, details, tc.left)
			if input != tc.wantInput || output != tc.wantOutput {
				t.Errorf("input, output = %v, %v; want %v, %v", input, output, tc.wantInput, tc.wantOutput)
			}
		})
	}
}

// leafBudgetFake scripts n traces, newest first, each a root with no input, output or ID and leaves LLM leaves
// carrying conversation ID conv and one input and one output token each.
func leafBudgetFake(n, leaves int, conv string) *fakeObserverClient {
	fake := &fakeObserverClient{
		windowed:     true,
		spanDetails:  map[string]*observer.SpanDetailsResponse{},
		spansByTrace: map[string][]observer.SpanInfo{},
	}
	for i := range n {
		info := baseTraceInfo(leaves + 1)
		info.TraceID = fmt.Sprintf("trace-%04d", i)
		info.RootSpanID = fmt.Sprintf("root-%04d", i)
		info.StartTime = lookBackWindowEnd.Add(-time.Duration(i+1) * time.Second)
		info.EndTime = info.StartTime
		fake.traces = append(fake.traces, info)

		spans, details := leafSpecs(info.TraceID, info.StartTime, leaves, func(int) map[string]interface{} {
			return map[string]interface{}{
				"session.id":                 conv,
				"gen_ai.usage.input_tokens":  float64(1),
				"gen_ai.usage.output_tokens": float64(1),
			}
		})
		for j := range spans {
			spans[j].ParentSpanID = info.RootSpanID
		}
		root := observer.SpanInfo{SpanID: info.RootSpanID, SpanName: "invoke_agent",
			Attributes: map[string]interface{}{"gen_ai.operation.name": "invoke_agent"}}
		fake.spansByTrace[info.TraceID] = append(spans, root)
		for id, d := range details {
			fake.spanDetails[id] = d
		}
		fake.spanDetails[root.SpanID] = &observer.SpanDetailsResponse{SpanID: root.SpanID, SpanName: root.SpanName,
			Attributes: root.Attributes}
	}
	return fake
}

// A filtered walk reads every trace's leaves in full and stops before the next chunk once the request's leaf
// budget is spent, like the handshake cap, instead of reporting the traces past the budget as unreadable. The
// next page reads the rest.
func TestGetTraceOverviews_FilteredWalkStopsAtLeafBudget(t *testing.T) {
	const traces, leaves = lookBackBatchSize + 10, 40
	fake := leafBudgetFake(traces, leaves, "conv-match")
	c := NewTracingController(fake)
	params := lookBackParams(100)
	ctx, logs := logContext()

	first, err := c.GetTraceOverviews(ctx, params)
	if err != nil {
		t.Fatalf("GetTraceOverviews returned error: %v", err)
	}
	if len(first.Traces) != lookBackBatchSize || !first.Truncated || first.NextCursor == "" {
		t.Fatalf("first page: %d traces, truncated %v, cursor %q; want %d, true, set",
			len(first.Traces), first.Truncated, first.NextCursor, lookBackBatchSize)
	}
	if got := logField(t, logs, "Retrieved trace overviews", "failed"); got != float64(0) {
		t.Errorf("failed logged as %v, want 0", got)
	}
	if got := logField(t, logs, "Retrieved trace overviews", "leafCapReached"); got != true {
		t.Errorf("leafCapReached logged as %v, want true", got)
	}
	for _, ov := range first.Traces {
		if ov.ConversationID != "conv-match" || ov.TokenUsage == nil || ov.TokenUsage.TotalTokens != 2*leaves || ov.TokenUsage.Partial {
			t.Fatalf("trace %s: conversation %q, tokens %+v; want every leaf read", ov.TraceID, ov.ConversationID, ov.TokenUsage)
		}
	}

	cursor, err := DecodeTraceCursor(first.NextCursor)
	if err != nil {
		t.Fatalf("decode cursor: %v", err)
	}
	params.Cursor = cursor
	second, err := c.GetTraceOverviews(context.Background(), params)
	if err != nil {
		t.Fatalf("second GetTraceOverviews returned error: %v", err)
	}
	if len(second.Traces) != traces-lookBackBatchSize || second.Truncated {
		t.Errorf("second page: %d traces, truncated %v; want %d, false", len(second.Traces), second.Truncated, traces-lookBackBatchSize)
	}
}

// An unfiltered page shares one leaf budget across its traces. Those it cuts short keep their row, with the token
// total marked partial instead of left out.
func TestGetTraceOverviews_UnfilteredPageMarksBudgetCutTracesPartial(t *testing.T) {
	const traces, leaves = 30, 40 // 1,200 leaves against a budget of 1,000
	fake := leafBudgetFake(traces, leaves, "")
	params := lookBackParams(traces)
	params.Filters = TraceFilters{}

	resp, err := NewTracingController(fake).GetTraceOverviews(context.Background(), params)
	if err != nil {
		t.Fatalf("GetTraceOverviews returned error: %v", err)
	}
	if len(resp.Traces) != traces {
		t.Fatalf("got %d traces, want %d", len(resp.Traces), traces)
	}
	partial := 0
	for _, ov := range resp.Traces {
		switch {
		case ov.TokenUsage == nil:
			t.Errorf("trace %s has no token usage, want a total or a partial marker", ov.TraceID)
		case ov.TokenUsage.Partial:
			partial++
		case ov.TokenUsage.TotalTokens != 2*leaves:
			t.Errorf("trace %s: total %d, want %d when not partial", ov.TraceID, ov.TokenUsage.TotalTokens, 2*leaves)
		}
	}
	if partial < traces-maxLeafFetchesPerRequest/leaves {
		t.Errorf("%d traces marked partial, want at least %d", partial, traces-maxLeafFetchesPerRequest/leaves)
	}
}

// A chunk's failed traces are retried even when the chunk took the walk past the leaf budget, so the budget never
// leaves out a trace a retry would read. Each trace reads at most maxLLMLeavesPerTrace leaves per attempt, so the
// chunk and its retry stay within 999 + 2 × 50 × 50 leaf fetches.
func TestGetTraceOverviews_FilteredWalkRetriesPastLeafBudget(t *testing.T) {
	const traces, leaves = lookBackBatchSize + 10, maxLLMLeavesPerTrace
	fake := leafBudgetFake(traces, leaves, "conv-match")
	// Each trace's first leaf fails once, so the trace can't tell whether that leaf held another conversation ID.
	var mu sync.Mutex
	failedOnce := map[string]bool{}
	var leafFetches atomic.Int32
	fake.failCall = func(id string) error {
		if !strings.Contains(id, "-leaf-") {
			return nil
		}
		leafFetches.Add(1)
		if !strings.HasSuffix(id, "-leaf-00") {
			return nil
		}
		mu.Lock()
		defer mu.Unlock()
		if failedOnce[id] {
			return nil
		}
		failedOnce[id] = true
		return errors.New("fake: transient failure")
	}
	ctx, logs := logContext()

	resp, err := NewTracingController(fake).GetTraceOverviews(ctx, lookBackParams(100))
	if err != nil {
		t.Fatalf("GetTraceOverviews returned error: %v", err)
	}
	if len(resp.Traces) != lookBackBatchSize || !resp.Truncated || resp.NextCursor == "" {
		t.Fatalf("got %d traces, truncated %v, cursor %q; want %d, true, set",
			len(resp.Traces), resp.Truncated, resp.NextCursor, lookBackBatchSize)
	}
	if got := logField(t, logs, "Retrieved trace overviews", "failed"); got != float64(0) {
		t.Errorf("failed logged as %v, want 0: the retry reads every trace", got)
	}
	if got := logField(t, logs, "Retrieved trace overviews", "leafCapReached"); got != true {
		t.Errorf("leafCapReached logged as %v, want true", got)
	}
	if limit := maxLeafFetchesPerRequest - 1 + 2*lookBackBatchSize*maxLLMLeavesPerTrace; leafFetches.Load() > int32(limit) {
		t.Errorf("%d leaf fetches, want at most %d", leafFetches.Load(), limit)
	}
}

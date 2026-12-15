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

package query

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
)

// fakeCollector is a collector's agent port: it keeps each request's key and body and answers with status and answer.
type fakeCollector struct {
	mu     sync.Mutex
	status int
	answer string
	paths  []string
	keys   []string
	bodies []otlpRequest
}

func (f *fakeCollector) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var body otlpRequest
	_ = json.Unmarshal(raw, &body)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.paths = append(f.paths, r.Method+" "+r.URL.Path)
	f.keys = append(f.keys, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	f.bodies = append(f.bodies, body)
	w.WriteHeader(f.status)
	_, _ = io.WriteString(w, f.answer)
}

// testScoreSpan is a score span of a span that started at at.
func testScoreSpan(at time.Time) store.ScoreSpan {
	value := 0.25
	return store.ScoreSpan{
		Score: store.Score{
			MonitorID: "monitor-id", RunID: "run-id", Evaluator: "Polite", Level: store.LevelLLM, TraceID: strings.Repeat("ab", 16),
			SpanID: strings.Repeat("cd", 8), Value: &value, Explanation: "kind words", SpanLabel: "gpt-4o", At: at,
			ScoredAt: at.Add(time.Hour),
		},
		ID: strings.Repeat("ef", 8), ParentSpanID: strings.Repeat("cd", 8),
	}
}

// TestCollectorSinkSendsScoreSpansWithAScoreKey: a score span goes to the collector's OTLP path as a span of the
// scored trace under the scored span, starting and ending when that span started, in the score scope, with a key
// that verifies against the keys URL and names the scored agent.
func TestCollectorSinkSendsScoreSpansWithAScoreKey(t *testing.T) {
	signer, _ := newSigner(t)
	fake := &fakeCollector{status: http.StatusOK, answer: `{"partialSuccess":{}}`}
	collector := httptest.NewServer(fake)
	defer collector.Close()
	sink, err := NewCollectorSink(collector.URL+"/", signer)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 11, 2, 10, 30, 0, 123, time.UTC)
	scope := store.Scope{OrgID: "org-id", ProjectID: "project-id", AgentID: "agent-id"}
	if err := sink.Send(context.Background(), scope, []store.ScoreSpan{testScoreSpan(at)}); err != nil {
		t.Fatal(err)
	}
	if len(fake.paths) != 1 || fake.paths[0] != "POST /v1/traces" {
		t.Fatalf("requests = %v, want one POST /v1/traces", fake.paths)
	}
	_, keys := keysURL(t, signer)
	claims, err := verifyAgentKey(fake.keys[0], publicKeys(t, keys))
	if err != nil {
		t.Fatalf("the request's key doesn't verify: %v", err)
	}
	for claim, want := range map[string]string{"org_id": "org-id", "project_uid": "project-id", "component_uid": "agent-id", store.ScoreClaim: store.ScoreLabelValue} {
		if claims[claim] != want {
			t.Errorf("the key's %s = %v, want %s", claim, claims[claim], want)
		}
	}
	rs := fake.bodies[0].ResourceSpans
	if len(rs) != 1 || len(rs[0].ScopeSpans) != 1 || rs[0].ScopeSpans[0].Scope.Name != store.ScoreScope || len(rs[0].ScopeSpans[0].Spans) != 1 {
		t.Fatalf("the request is not one span in the scope %s: %+v", store.ScoreScope, rs)
	}
	for _, a := range rs[0].Resource.Attributes {
		if strings.HasPrefix(a.Key, "agent-manager/") {
			t.Errorf("the request sets the label %s itself; the collector sets them from the key", a.Key)
		}
	}
	var span otlpSpan
	if err := json.Unmarshal(rs[0].ScopeSpans[0].Spans[0], &span); err != nil {
		t.Fatal(err)
	}
	nanos := "1793615400000000123"
	if span.TraceID != strings.Repeat("ab", 16) || span.SpanID != strings.Repeat("ef", 8) || span.ParentSpanID != strings.Repeat("cd", 8) ||
		span.Name != store.ScoreSpanName || span.Start != nanos || span.End != nanos {
		t.Errorf("span = %+v", span)
	}
	got := map[string]string{}
	for _, a := range span.Attributes {
		got[a.Key] = a.Value.StringValue
	}
	want := map[string]string{
		store.AttrScoreEvaluator: "Polite", store.AttrScoreValue: "0.25", store.AttrScoreExplanation: "kind words",
		store.AttrScoreMonitor: "monitor-id", store.AttrScoreRun: "run-id", store.AttrScoreLevel: store.LevelLLM,
		store.AttrScoreSpanLabel: "gpt-4o", store.AttrScoredAt: "2026-11-02T11:30:00.000000123Z",
	}
	if len(got) != len(want) {
		t.Errorf("attributes = %v\nwant         %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("attribute %s = %q, want %q", k, got[k], v)
		}
	}
}

// TestCollectorSinkFailsUnlessEverySpanWasAccepted: an answer that is not 2xx, an answer that rejects some spans, a
// collector that is away and a span with an ID OTLP can't carry are errors, and no error holds the key.
func TestCollectorSinkFailsUnlessEverySpanWasAccepted(t *testing.T) {
	signer, _ := newSigner(t)
	fake := &fakeCollector{}
	collector := httptest.NewServer(fake)
	sink, err := NewCollectorSink(collector.URL, signer)
	if err != nil {
		t.Fatal(err)
	}
	scope := store.Scope{OrgID: "org-id", ProjectID: "project-id", AgentID: "agent-id"}
	spans := []store.ScoreSpan{testScoreSpan(testNow)}
	check := func(what string, err error) {
		t.Helper()
		if err == nil {
			t.Fatalf("%s: the send passed", what)
		}
		for _, key := range fake.keys {
			if key != "" && strings.Contains(err.Error(), key) {
				t.Errorf("%s: the error holds the key", what)
			}
		}
	}
	for _, c := range []struct {
		what, answer string
		status       int
	}{
		{"the key is refused", "", http.StatusUnauthorized},
		{"the collector is full", "", http.StatusServiceUnavailable},
		{"a span is rejected", `{"partialSuccess":{"rejectedSpans":"1","errorMessage":"no"}}`, http.StatusOK},
	} {
		fake.status, fake.answer = c.status, c.answer
		check(c.what, sink.Send(context.Background(), scope, spans))
	}
	collector.Close()
	check("the collector is away", sink.Send(context.Background(), scope, spans))
	bad := testScoreSpan(testNow)
	bad.ParentSpanID = "not-a-span-id"
	check("an ID is not OTLP's", sink.Send(context.Background(), scope, []store.ScoreSpan{bad}))
	for _, u := range []string{"", "collector:4318", "ftp://collector", "http://user:pw@collector:4318", "http://collector:4318?x=1"} {
		if _, err := NewCollectorSink(u, signer); err == nil {
			t.Errorf("the collector address %q was accepted", u)
		}
	}
}

// TestSkippedScoreSpanHasNoValueAndAReason: a skipped score's span has no score value attribute and says why.
func TestSkippedScoreSpanHasNoValueAndAReason(t *testing.T) {
	s := testScoreSpan(testNow)
	s.Value, s.Explanation, s.SkipReason = nil, "", "no output to judge"
	attrs := s.Attributes()
	if _, has := attrs[store.AttrScoreValue]; has {
		t.Error("a skipped score has a value")
	}
	if attrs[store.AttrScoreSkipReason] != "no output to judge" {
		t.Errorf("skip reason = %q", attrs[store.AttrScoreSkipReason])
	}
	d := s.Details()
	if d.ScopeName != store.ScoreScope || !d.StartTime.Equal(d.EndTime) || d.ParentSpanID != s.ParentSpanID || d.ResourceAttributes[store.ScoreLabel] != store.ScoreLabelValue {
		t.Errorf("details = %+v", d)
	}
}

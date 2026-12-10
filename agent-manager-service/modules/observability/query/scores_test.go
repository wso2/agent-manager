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
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/query/querytest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store/memory"
)

// scoredAt is when the score tests' traces start, inside testWindow.
var scoredAt = time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)

// scoreWindow is a monitor score query's window around scoredAt.
const scoreWindow = "startTime=2026-11-01T00:00:00Z&endTime=2026-11-02T00:00:00Z"

// addScores writes, for org's bot, a trace score and a span score of monitor m1's run r1 on the org's trace, and the same of m2's run r2.
func addScores(t *testing.T, srv *Server, org string, value float64) {
	t.Helper()
	sc := store.Scope{OrgID: org + "-id", ProjectID: "shop-id", AgentID: "bot-id"}
	trace := org + "-bot"
	var scores []store.Score
	for m, run := range map[string]string{"m1": "r1", "m2": "r2"} {
		v := value
		scores = append(scores,
			store.Score{MonitorID: m, RunID: run, Evaluator: "Speed", Level: store.LevelTrace, TraceID: trace, Value: &v, Explanation: org + " explains", TraceStart: scoredAt},
			store.Score{MonitorID: m, RunID: run, Evaluator: "Plan", Level: store.LevelAgent, TraceID: trace, SpanID: trace + "-span", SpanLabel: "planner", SkipReason: "no tools", TraceStart: scoredAt},
		)
	}
	if err := srv.scores.WriteScores(context.Background(), sc, scores); err != nil {
		t.Fatal(err)
	}
}

// scoreRoutes are a request to each score route for org's bot.
func scoreRoutes(org string) map[string]string {
	return map[string]string{
		"trace":      "/traces/" + org + "-bot/scores?" + bot,
		"run":        "/monitors/m1/runs/r1/scores?" + bot,
		"summary":    "/monitors/m1/scores?" + bot + "&" + scoreWindow,
		"timeseries": "/monitors/m1/scores/timeseries?" + bot + "&" + scoreWindow,
		"breakdown":  "/monitors/m1/scores/breakdown?" + bot + "&" + scoreWindow + "&level=agent",
		"list":       "/traces?" + bot + "&" + testWindow + "&includeScores=true",
		"spans":      "/traces/" + org + "-bot/spans?" + bot + "&" + testWindow + "&includeScores=true",
		"filter":     "/traces?" + bot + "&" + testWindow + "&minScore=0.5",
		"export":     "/traces/export?" + bot + "&" + testWindow + "&evaluator=Speed",
	}
}

// decode reads a 200 body into v, a pointer to a struct it zeroes first.
func decode[T any](t *testing.T, w *httptest.ResponseRecorder, v *T) {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("%d %s, want 200", w.Code, w.Body.String())
	}
	var zero T
	*v = zero
	if err := json.Unmarshal(w.Body.Bytes(), v); err != nil {
		t.Fatal(err)
	}
}

// TestScoreRoutesNeedThePermission: every score route, and includeScores,
// refuses no token, an agent key and a heartbeat token, refuses with 403 a
// user who may read traces but not scores, and answers one who may.
func TestScoreRoutesNeedThePermission(t *testing.T) {
	srv, core, _ := testServer(t)
	addScores(t, srv, "acme", 0.5)
	tracesOnly := core.Sign(t, with(querytest.User("acme", testNow), "scope", "amp:agent:read "+obsproto.UserTracesScope))
	scoresOnly := core.Sign(t, with(querytest.User("acme", testNow), "scope", obsproto.UserScoresScope))
	for name, target := range scoreRoutes("acme") {
		for who, token := range map[string]string{
			"no token":          "",
			"an agent key":      core.Sign(t, querytest.AgentKey("acme", "shop", "bot", testNow)),
			"a heartbeat token": core.Sign(t, querytest.Heartbeat("acme", testNow)),
		} {
			if w := get(srv, target, token); w.Code != http.StatusUnauthorized {
				t.Errorf("%s, %s: %d, want 401", name, who, w.Code)
			}
		}
		for who, token := range map[string]string{"a user who may read traces only": tracesOnly, "a user who may read scores only": scoresOnly} {
			w := get(srv, target, token)
			if w.Code != http.StatusForbidden || !strings.Contains(w.Header().Get("WWW-Authenticate"), "insufficient_scope") {
				t.Errorf("%s, %s: %d %s, want 403", name, who, w.Code, w.Body.String())
			}
		}
		if w := get(srv, target, userToken(t, core, "acme")); w.Code != http.StatusOK {
			t.Errorf("%s, a user who may read scores: %d %s", name, w.Code, w.Body.String())
		}
	}
	if w := get(srv, "/traces?"+bot+"&"+testWindow+"&includeScores=false", tracesOnly); w.Code != http.StatusOK {
		t.Errorf("the list without scores, for a user who may read traces: %d", w.Code)
	}
}

// TestScoresReadOnlyTheirOrganization: two organizations share project,
// agent, monitor, run and evaluator IDs; each user reads only their own
// organization's scores on every route, whatever the request names.
func TestScoresReadOnlyTheirOrganization(t *testing.T) {
	srv, core, _ := testServer(t)
	addScores(t, srv, "acme", 0.25)
	addScores(t, srv, "other", 0.75)
	acme := userToken(t, core, "acme")
	for name, target := range scoreRoutes("acme") {
		for _, extra := range []string{"", "&orgId=other-id&ouId=other-id&organization=other"} {
			w := get(srv, target+extra, acme)
			if w.Code != http.StatusOK {
				t.Fatalf("%s: %d %s", name, w.Code, w.Body.String())
			}
			body := w.Body.String()
			if strings.Contains(body, "other") || strings.Contains(body, "0.75") {
				t.Errorf("%s%s for acme shows the other organization's scores: %s", name, extra, body)
			}
		}
	}
	// The other organization's trace, through acme's token, has no scores.
	var tr TraceScoresResponse
	decode(t, get(srv, "/traces/other-bot/scores?"+bot, acme), &tr)
	if len(tr.Monitors) != 0 {
		t.Errorf("acme reads other-bot's scores: %+v", tr)
	}
	var sum MonitorScoresResponse
	decode(t, get(srv, scoreRoutes("other")["summary"], userToken(t, core, "other")), &sum)
	if len(sum.Evaluators) != 2 || *meanOf(t, sum.Evaluators[1].Aggregations) != 0.75 {
		t.Errorf("other's summary = %+v, want its own 0.75", sum)
	}
	// Another agent of the same organization has none.
	decode(t, get(srv, "/monitors/m1/scores?"+pal+"&"+scoreWindow, acme), &sum)
	if len(sum.Evaluators) != 0 {
		t.Errorf("pal's summary = %+v, want none", sum)
	}
}

// meanOf is an aggregations' mean.
func meanOf(t *testing.T, a map[string]any) *float64 {
	t.Helper()
	m, ok := a["mean"].(float64)
	if !ok {
		return nil
	}
	return &m
}

// TestScoreRoutesShapes: each route's answer holds the scores written, grouped as the routes say.
func TestScoreRoutesShapes(t *testing.T) {
	srv, core, _ := testServer(t)
	addScores(t, srv, "acme", 0.5)
	token := userToken(t, core, "acme")
	routes := scoreRoutes("acme")

	var tr TraceScoresResponse
	decode(t, get(srv, routes["trace"], token), &tr)
	if len(tr.Monitors) != 2 || tr.Monitors[0].MonitorID != "m1" || len(tr.Monitors[0].Evaluators) != 1 || len(tr.Monitors[0].Spans) != 1 {
		t.Fatalf("trace scores = %+v", tr)
	}
	if e := tr.Monitors[0].Evaluators[0]; e.EvaluatorName != "Speed" || *e.Score != 0.5 || e.Explanation != "acme explains" || e.RunID != "r1" {
		t.Errorf("trace score = %+v", e)
	}
	if s := tr.Monitors[0].Spans[0]; s.SpanID != "acme-bot-span" || s.SpanLabel != "planner" || s.Evaluators[0].SkipReason != "no tools" || s.Evaluators[0].Score != nil {
		t.Errorf("span scores = %+v", s)
	}

	var run RunScoresResponse
	decode(t, get(srv, routes["run"]+"&limit=1", token), &run)
	if len(run.Scores) != 1 || run.Pagination.NextCursor == "" || run.Scores[0].EvaluatorName != "Plan" || run.Scores[0].TraceStartTime != formatTime(scoredAt) {
		t.Fatalf("run page 1 = %+v", run)
	}
	decode(t, get(srv, routes["run"]+"&limit=1&cursor="+run.Pagination.NextCursor, token), &run)
	if len(run.Scores) != 1 || run.Pagination.NextCursor != "" || run.Scores[0].EvaluatorName != "Speed" {
		t.Errorf("run page 2 = %+v", run)
	}
	if w := get(srv, routes["run"]+"&cursor=bogus", token); w.Code != http.StatusBadRequest {
		t.Errorf("a bad cursor: %d, want 400", w.Code)
	}
	decode(t, get(srv, "/monitors/m9/runs/r1/scores?"+bot, token), &run)
	if len(run.Scores) != 0 {
		t.Errorf("run r1 under another monitor = %+v, want none", run)
	}

	var sum MonitorScoresResponse
	decode(t, get(srv, routes["summary"]+"&evaluator=Speed", token), &sum)
	if len(sum.Evaluators) != 1 || sum.Evaluators[0].Count != 1 || *meanOf(t, sum.Evaluators[0].Aggregations) != 0.5 {
		t.Errorf("summary = %+v", sum)
	}

	var series TimeSeriesResponse
	decode(t, get(srv, routes["timeseries"]+"&evaluator=Speed,Missing", token), &series)
	if series.Granularity != "trace" || len(series.Evaluators) != 2 || series.Evaluators[0].Points[0].TraceID != "acme-bot" || len(series.Evaluators[1].Points) != 0 {
		t.Errorf("series = %+v", series)
	}

	var bd BreakdownResponse
	decode(t, get(srv, routes["breakdown"], token), &bd)
	if len(bd.Groups) != 1 || bd.Groups[0].Label != "planner" || bd.Groups[0].Evaluators[0].SkippedCount != 1 || bd.Groups[0].Evaluators[0].Mean != nil {
		t.Errorf("breakdown = %+v", bd)
	}

	var list TraceListResponse
	decode(t, get(srv, routes["list"], token), &list)
	s := list.Traces[0].Scores
	if s == nil || s.Count != 4 || s.SkippedCount != 2 || *s.Mean != 0.5 || len(s.Evaluators) != 4 {
		t.Fatalf("list scores = %+v", s)
	}
	var spans SpanListResponse
	decode(t, get(srv, routes["spans"], token), &spans)
	if spans.Scores == nil || len(spans.Scores.Monitors) != 2 {
		t.Errorf("spans' scores = %+v", spans.Scores)
	}
	decode(t, get(srv, "/traces/acme-bot/spans?"+bot+"&"+testWindow, token), &spans)
	if spans.Scores != nil {
		t.Error("spans without includeScores have scores")
	}
}

// TestScoreQueryRefusals: bad windows, levels, granularities and filters are 400s.
func TestScoreQueryRefusals(t *testing.T) {
	srv, core, _ := testServer(t)
	token := userToken(t, core, "acme")
	for name, target := range map[string]string{
		"no window":                 "/monitors/m1/scores?" + bot,
		"an end before start":       "/monitors/m1/scores?" + bot + "&startTime=2026-11-02T00:00:00Z&endTime=2026-11-01T00:00:00Z",
		"an unknown level":          "/monitors/m1/scores?" + bot + "&" + scoreWindow + "&level=span",
		"a breakdown of traces":     "/monitors/m1/scores/breakdown?" + bot + "&" + scoreWindow + "&level=trace",
		"a breakdown with no level": "/monitors/m1/scores/breakdown?" + bot + "&" + scoreWindow,
		"an unknown granularity":    "/monitors/m1/scores/timeseries?" + bot + "&" + scoreWindow + "&granularity=year",
		"a long evaluator name":     "/monitors/m1/scores?" + bot + "&" + scoreWindow + "&evaluator=" + strings.Repeat("e", 129),
		"too many evaluators":       "/monitors/m1/scores?" + bot + "&" + scoreWindow + "&evaluator=" + strings.Repeat("e,", 51),
		"a bad limit":               "/monitors/m1/runs/r1/scores?" + bot + "&limit=0",
		"a bad includeScores":       "/traces?" + bot + "&" + testWindow + "&includeScores=yes",
	} {
		if w := get(srv, target, token); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s, want 400", name, w.Code, w.Body.String())
		}
	}
	if w := get(srv, "/monitors/m%20x/scores?"+bot+"&"+scoreWindow, token); w.Code != http.StatusNotFound {
		t.Errorf("a monitor ID that isn't one: %d, want 404", w.Code)
	}
}

// TestSeriesGroupsManyTracesByTime: up to 50 traces are a point each; past
// that, points are time buckets picked by the window's length.
func TestSeriesGroupsManyTracesByTime(t *testing.T) {
	srv, core, _ := testServer(t)
	sc := store.Scope{OrgID: "acme-id", ProjectID: "shop-id", AgentID: "bot-id"}
	write := func(n int) {
		var scores []store.Score
		for i := range n {
			v := 1.0
			scores = append(scores, store.Score{
				MonitorID: "m1", RunID: "r1", Evaluator: "Speed", Level: store.LevelTrace,
				TraceID: fmt.Sprintf("t%03d", i), Value: &v, TraceStart: scoredAt.Add(time.Duration(i) * time.Minute),
			})
		}
		if err := srv.scores.WriteScores(context.Background(), sc, scores); err != nil {
			t.Fatal(err)
		}
	}
	token := userToken(t, core, "acme")
	var series TimeSeriesResponse
	write(50)
	decode(t, get(srv, "/monitors/m1/scores/timeseries?"+bot+"&"+scoreWindow, token), &series)
	if series.Granularity != "trace" || len(series.Evaluators[0].Points) != 50 {
		t.Errorf("50 traces: %s with %d points, want trace with 50", series.Granularity, len(series.Evaluators[0].Points))
	}
	write(51)
	decode(t, get(srv, "/monitors/m1/scores/timeseries?"+bot+"&"+scoreWindow, token), &series)
	if series.Granularity != "hour" || len(series.Evaluators[0].Points) != 1 || series.Evaluators[0].Points[0].Count != 51 {
		t.Errorf("51 traces in a day: %+v, want one hour bucket of 51", series)
	}
	decode(t, get(srv, "/monitors/m1/scores/timeseries?"+bot+"&startTime=2026-11-01T11:00:00Z&endTime=2026-11-01T13:00:00Z", token), &series)
	if series.Granularity != "minute" || len(series.Evaluators[0].Points) != 51 {
		t.Errorf("51 traces in 2 hours: %s with %d points, want 51 minutes", series.Granularity, len(series.Evaluators[0].Points))
	}
	decode(t, get(srv, "/monitors/m1/scores/timeseries?"+bot+"&"+scoreWindow+"&granularity=day", token), &series)
	if series.Granularity != "day" || len(series.Evaluators[0].Points) != 1 {
		t.Errorf("asked for days: %+v", series)
	}
}

// TestAStoreWithoutScores: score routes answer 501 when the trace store keeps no scores.
func TestAStoreWithoutScores(t *testing.T) {
	srv, core, _ := testServer(t)
	srv.scores = nil
	token := userToken(t, core, "acme")
	for name, target := range scoreRoutes("acme") {
		if w := get(srv, target, token); w.Code != http.StatusNotImplemented {
			t.Errorf("%s: %d, want 501", name, w.Code)
		}
	}
	if NewServer(memory.New(), UserTokens{}, nil, nil).scores == nil {
		t.Error("the memory store's scores are not served")
	}
}

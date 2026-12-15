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

package store

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"
)

// ScoreScope is a score span's scope name: how every query finds or skips score spans.
const ScoreScope = "amp.evaluation"

// ScoreSpanName is a score span's name.
const ScoreSpanName = "gen_ai.evaluation.result"

// ScoreLabel is the resource attribute the collector sets on spans sent with a score key, and deletes from every
// other; ScoreClaim is the key's claim it is set from. A span in ScoreScope without it is not a score: an agent sent it.
const (
	ScoreLabel = "agent-manager/evaluation"
	ScoreClaim = "evaluation"
	// ScoreLabelValue is the label's and the claim's value.
	ScoreLabelValue = "true"
)

// A score span's attributes.
const (
	// AttrScoreEvaluator is the evaluator's name in the monitor.
	AttrScoreEvaluator = "gen_ai.evaluation.name"
	// AttrScoreValue is the score, from 0 to 1; left out when the evaluator skipped.
	AttrScoreValue       = "gen_ai.evaluation.score.value"
	AttrScoreExplanation = "gen_ai.evaluation.explanation"
	AttrScoreMonitor     = "amp.evaluation.monitor_id"
	AttrScoreRun         = "amp.evaluation.run_id"
	// AttrScoreLevel is LevelTrace, LevelAgent or LevelLLM.
	AttrScoreLevel      = "amp.evaluation.level"
	AttrScoreSkipReason = "amp.evaluation.skip_reason"
	AttrScoreSpanLabel  = "amp.evaluation.span_label"
	// AttrScoredAt is when the score was made, in ScoredAtLayout; of two scores of one span the later wins.
	AttrScoredAt = "amp.evaluation.scored_at"
)

// ScoredAtLayout writes AttrScoredAt in UTC with a fixed width, so later times sort later as text.
const ScoredAtLayout string = "2006-01-02T15:04:05.000000000Z"

// Score levels: what one score is for.
const (
	LevelTrace = "trace"
	LevelAgent = "agent"
	LevelLLM   = "llm"
)

// Score is one evaluator's result for one trace or span in a monitor run.
type Score struct {
	MonitorID string
	RunID     string
	// Evaluator is the evaluator's name in the monitor.
	Evaluator string
	// Level is LevelTrace, LevelAgent or LevelLLM; only a trace score has no SpanID.
	Level   string
	TraceID string
	// SpanID is the scored span; empty for a trace's own score.
	SpanID string
	// Value is from 0 to 1, or nil when the evaluator skipped; SkipReason then says why.
	Value       *float64
	Explanation string
	SkipReason  string
	// SpanLabel names a span score's agent or model.
	SpanLabel string
	// At is the scored span's start, or the start of the trace's first span for a trace's own score.
	At time.Time
	// ScoredAt is when the score was made.
	ScoredAt time.Time
}

// ScoreSpan is a score as the span that carries it.
type ScoreSpan struct {
	Score
	// ID is the score span's own ID, new for every score.
	ID string
	// ParentSpanID is the scored span, or the trace's first span for a trace's own score.
	ParentSpanID string
}

// Attributes are the score span's attributes.
func (s ScoreSpan) Attributes() map[string]string {
	attrs := map[string]string{
		AttrScoreEvaluator: s.Evaluator, AttrScoreMonitor: s.MonitorID, AttrScoreRun: s.RunID, AttrScoreLevel: s.Level,
		AttrScoredAt: s.ScoredAt.UTC().Format(ScoredAtLayout),
	}
	if s.Value != nil {
		attrs[AttrScoreValue] = strconv.FormatFloat(*s.Value, 'g', -1, 64)
	}
	for key, value := range map[string]string{
		AttrScoreExplanation: s.Explanation, AttrScoreSkipReason: s.SkipReason, AttrScoreSpanLabel: s.SpanLabel,
	} {
		if value != "" {
			attrs[key] = value
		}
	}
	return attrs
}

// Details is the score span as a store keeps it once the collector took it: it starts and ends at the scored span's
// start, so it never changes the trace's duration.
func (s ScoreSpan) Details() SpanDetails {
	attrs := map[string]any{}
	for k, v := range s.Attributes() {
		attrs[k] = v
	}
	return SpanDetails{
		SpanID: s.ID, SpanName: ScoreSpanName, ParentSpanID: s.ParentSpanID, StartTime: s.At, EndTime: s.At, Kind: "Internal",
		Attributes: attrs, ResourceAttributes: map[string]any{ScoreLabel: ScoreLabelValue}, ScopeName: ScoreScope,
	}
}

// ScoreReader reads the scores score spans carry; optional. Every read is for one Scope and one list of monitors,
// takes only score spans the collector labelled, and of two scores of one monitor, evaluator and scored span the one
// scored last.
type ScoreReader interface {
	// TraceScores lists the scores of the traces, by trace, monitor, evaluator and span.
	TraceScores(ctx context.Context, s Scope, q TraceScoreQuery) ([]Score, error)
	// RunScores pages the scores one run gave that no later run replaced, by evaluator, trace and span.
	RunScores(ctx context.Context, s Scope, q RunScoreQuery) (*ScorePage, error)
	// TraceSeries totals one monitor's scores per trace and evaluator for the traces that start in the window, oldest
	// first; at most limit points, or all for zero.
	TraceSeries(ctx context.Context, s Scope, q MonitorScoreQuery, limit int) ([]TracePoint, error)
}

// TraceScoreQuery picks the scores of some traces.
type TraceScoreQuery struct {
	TraceIDs []string
	// MonitorIDs are the monitors whose scores are read; none reads no score.
	MonitorIDs []string
	// StartTime and EndTime are the window the traces were listed in, as a SpanQuery's; a zero bound is open.
	StartTime time.Time
	EndTime   time.Time
}

// RunScoreQuery picks a page of one run's scores.
type RunScoreQuery struct {
	MonitorID string
	RunID     string
	// StartTime and EndTime are the run's window of trace starts.
	StartTime time.Time
	EndTime   time.Time
	// Limit is the most scores on a page; zero or less lists them all.
	Limit int
	// Cursor is an earlier page's NextCursor; empty starts at the first page.
	Cursor string
}

// ScorePage is one page of scores and where the list continues.
type ScorePage struct {
	Scores []Score
	// NextCursor continues the list; empty when it has no more scores.
	NextCursor string
}

// MonitorScoreQuery picks one monitor's scores of the traces that start in a window.
type MonitorScoreQuery struct {
	MonitorID string
	// StartTime and EndTime bound the trace start, both included; a zero bound is open.
	StartTime time.Time
	EndTime   time.Time
	// Evaluators keeps only these evaluators' scores; empty keeps all.
	Evaluators []string
	// Level keeps only scores of this level; empty keeps all.
	Level string
}

// TracePoint is one evaluator's scores of one trace.
type TracePoint struct {
	Evaluator string
	TraceID   string
	// At is the start of the earliest scored span, the trace's first span for a trace's own score.
	At time.Time
	// Count is every score, skipped ones included.
	Count   int
	Skipped int
	// Sum is the sum of the scores not skipped.
	Sum float64
}

// Score filter levels: which scores a trace list's score bounds apply to.
const (
	ScoreLevelTrace = "trace"
	ScoreLevelSpan  = "span"
)

// HasScoreFilter reports whether f keeps only traces with a matching score.
func (f TraceFilters) HasScoreFilter() bool {
	return f.MinScore != nil || f.MaxScore != nil || f.Evaluator != "" || f.ScoreLevel != ""
}

// MatchScore reports whether sc, a score of the filtered trace no later score replaced, meets f's score filter.
func (f TraceFilters) MatchScore(sc Score) bool {
	if sc.Value == nil || f.Evaluator != "" && sc.Evaluator != f.Evaluator {
		return false
	}
	if (f.ScoreLevel == ScoreLevelSpan) != (sc.Level != LevelTrace) {
		return false
	}
	return (f.MinScore == nil || *sc.Value >= *f.MinScore) && (f.MaxScore == nil || *sc.Value <= *f.MaxScore)
}

// ScoreOf reads the score a stored span of traceID carries; false when the span is not a score span the collector
// labelled, or holds no score a run could have sent.
func ScoreOf(traceID string, d SpanDetails) (ScoreSpan, bool) {
	if d.ScopeName != ScoreScope || StringAttrs(d.ResourceAttributes)[ScoreLabel] != ScoreLabelValue {
		return ScoreSpan{}, false
	}
	a := StringAttrs(d.Attributes)
	sc := Score{
		MonitorID: a[AttrScoreMonitor], RunID: a[AttrScoreRun], Evaluator: a[AttrScoreEvaluator], Level: a[AttrScoreLevel],
		TraceID: traceID, Explanation: a[AttrScoreExplanation], SkipReason: a[AttrScoreSkipReason], SpanLabel: a[AttrScoreSpanLabel],
		At: d.StartTime,
	}
	switch sc.Level {
	case LevelTrace:
	case LevelAgent, LevelLLM:
		sc.SpanID = d.ParentSpanID
	default:
		return ScoreSpan{}, false
	}
	at, err := time.Parse(ScoredAtLayout, a[AttrScoredAt])
	if err != nil || sc.MonitorID == "" || sc.RunID == "" || sc.Evaluator == "" {
		return ScoreSpan{}, false
	}
	sc.ScoredAt = at
	if raw, ok := a[AttrScoreValue]; ok && raw != "" {
		v, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			return ScoreSpan{}, false
		}
		sc.Value = &v
	}
	return ScoreSpan{Score: sc, ID: d.SpanID, ParentSpanID: d.ParentSpanID}, true
}

// NewestScores keeps, of the score spans of one trace, monitor, evaluator and scored span, the one scored last, the
// larger span ID when two were scored together; sorted by trace, monitor, evaluator and span.
func NewestScores(spans []ScoreSpan) []Score {
	type key struct{ trace, monitor, evaluator, span string }
	newest := map[key]ScoreSpan{}
	for _, sp := range spans {
		k := key{sp.TraceID, sp.MonitorID, sp.Evaluator, sp.SpanID}
		old, ok := newest[k]
		if !ok || sp.ScoredAt.After(old.ScoredAt) || sp.ScoredAt.Equal(old.ScoredAt) && sp.ID > old.ID {
			newest[k] = sp
		}
	}
	out := make([]Score, 0, len(newest))
	for _, sp := range newest {
		out = append(out, sp.Score)
	}
	slices.SortFunc(out, func(a, b Score) int {
		return cmp.Or(strings.Compare(a.TraceID, b.TraceID), strings.Compare(a.MonitorID, b.MonitorID),
			strings.Compare(a.Evaluator, b.Evaluator), strings.Compare(a.SpanID, b.SpanID))
	})
	return out
}

// maxScoreCursorLen is longer than any cursor EncodeScoreCursor makes.
const maxScoreCursorLen = 1024

// ScoreCursorKey is the last score of a page sorted by evaluator, trace and span.
type ScoreCursorKey struct {
	Evaluator string `json:"e"`
	TraceID   string `json:"t"`
	SpanID    string `json:"s"`
}

// After reports whether sc comes after k.
func (k ScoreCursorKey) After(sc Score) bool {
	return cmp.Or(strings.Compare(sc.Evaluator, k.Evaluator), strings.Compare(sc.TraceID, k.TraceID), strings.Compare(sc.SpanID, k.SpanID)) > 0
}

// EncodeScoreCursor is the place of sc, a page's last score, as an opaque cursor; the store filters by Scope and run,
// so it is only a position.
func EncodeScoreCursor(sc Score) string {
	b, _ := json.Marshal(ScoreCursorKey{Evaluator: sc.Evaluator, TraceID: sc.TraceID, SpanID: sc.SpanID})
	return base64.RawURLEncoding.EncodeToString(b)
}

// DecodeScoreCursor reads a cursor EncodeScoreCursor made; any other is ErrInvalidCursor.
func DecodeScoreCursor(raw string) (ScoreCursorKey, error) {
	var k ScoreCursorKey
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if len(raw) > maxScoreCursorLen || err != nil || json.Unmarshal(b, &k) != nil || k.TraceID == "" {
		return ScoreCursorKey{}, ErrInvalidCursor
	}
	return k, nil
}

// RunScoresPage is the page q asks for of scores, a run's own sorted by evaluator, trace and span.
func RunScoresPage(scores []Score, q RunScoreQuery) (*ScorePage, error) {
	if q.Cursor != "" {
		k, err := DecodeScoreCursor(q.Cursor)
		if err != nil {
			return nil, err
		}
		scores = slices.DeleteFunc(slices.Clone(scores), func(sc Score) bool { return !k.After(sc) })
	}
	page := &ScorePage{Scores: scores}
	if q.Limit > 0 && len(scores) > q.Limit {
		page.Scores = scores[:q.Limit]
		page.NextCursor = EncodeScoreCursor(page.Scores[q.Limit-1])
	}
	return page, nil
}

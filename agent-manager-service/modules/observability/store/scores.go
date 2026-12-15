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
	"strconv"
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

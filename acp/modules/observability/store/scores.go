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
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
	"unicode/utf8"
)

// ErrInvalidScore is returned by WriteScores for a score no store keeps.
var ErrInvalidScore = errors.New("store: invalid score")

// Score levels: what one score is for.
const (
	LevelTrace = "trace"
	LevelAgent = "agent"
	LevelLLM   = "llm"
)

// ScoreStore keeps evaluation scores beside the spans, one per organization, monitor, evaluator, trace and span: a
// score of a newer run replaces an older run's, whichever was written last. Every read is for one Scope and the
// monitors that still exist, filters on the Scope's organization first and never returns a replaced score.
type ScoreStore interface {
	// WriteScores saves a batch of scores under the Scope, whose organization, project and agent must be set.
	WriteScores(ctx context.Context, s Scope, scores []Score) error
	// TraceScores are the scores of traceIDs that started from from to to, by trace, monitor, evaluator and span.
	TraceScores(ctx context.Context, s Scope, monitorIDs, traceIDs []string, from, to time.Time) ([]Score, error)
	// TraceTotals are each monitor's evaluator's totals over each of traceIDs and its spans, by trace, monitor and evaluator.
	TraceTotals(ctx context.Context, s Scope, monitorIDs, traceIDs []string, from, to time.Time) ([]ScoreTotal, error)
	// RunScores are up to limit of a run's scores after after (nil: from the first), by evaluator, trace and span.
	RunScores(ctx context.Context, s Scope, monitorID, runID string, after *ScorePosition, limit int) ([]Score, error)
	// ScorePoints are a monitor's chart points by evaluator, per trace or per minute of trace starts, oldest first.
	ScorePoints(ctx context.Context, s Scope, q PointQuery) ([]ScorePoint, error)
	// DeleteAgentScores deletes every score of an agent; deleting what is gone succeeds, so a retry is safe.
	DeleteAgentScores(ctx context.Context, orgID, agentID string) error
}

// Score is one evaluator's result for one trace or span in a monitor run.
type Score struct {
	MonitorID string
	RunID     string
	// RunCreatedAt is when the run was made: of two scores of one key, the later run's is kept.
	RunCreatedAt time.Time
	// Evaluator is the evaluator's name in the monitor.
	Evaluator string
	// Level is LevelTrace, LevelAgent or LevelLLM; only a trace score has no SpanID.
	Level   string
	TraceID string
	SpanID  string
	// Value is from 0 to 1, or nil when the evaluator skipped or failed; SkipReason then says why.
	Value       *float64
	Explanation string
	SkipReason  string
	// SpanLabel names a span score's agent or model.
	SpanLabel  string
	TraceStart time.Time
	// ScoredAt is when the score was checked and kept.
	ScoredAt time.Time
}

// ScoreKey is what makes two scores the same score: the later run's replaces the other.
type ScoreKey struct {
	OrgID, AgentID, MonitorID, Evaluator, TraceID, SpanID string
}

// KeyOf is the key of score sc written under Scope s.
func KeyOf(s Scope, sc Score) ScoreKey {
	return ScoreKey{OrgID: s.OrgID, AgentID: s.AgentID, MonitorID: sc.MonitorID, Evaluator: sc.Evaluator, TraceID: sc.TraceID, SpanID: sc.SpanID}
}

// ScorePosition is a score's place in a run's list, sorted by evaluator, trace and span.
type ScorePosition struct {
	Evaluator, TraceID, SpanID string
}

// Before reports whether p comes before a score with these evaluator, trace and span.
func (p ScorePosition) Before(evaluator, traceID, spanID string) bool {
	if evaluator != p.Evaluator {
		return evaluator > p.Evaluator
	}
	if traceID != p.TraceID {
		return traceID > p.TraceID
	}
	return spanID > p.SpanID
}

// ScoreTotal is one monitor's evaluator's scores of one trace and its spans, added up.
type ScoreTotal struct {
	TraceID   string
	MonitorID string
	Evaluator string
	Level     string
	// Count is every score, Skipped those with no value, and Sum the values added up.
	Count   int
	Skipped int
	Sum     float64
}

// PointQuery picks a monitor's chart points: the scores of the traces that started in a window.
type PointQuery struct {
	MonitorID string
	// From and To bound the trace start, both included.
	From, To time.Time
	// Evaluators keeps only these evaluators' scores, and Level only this level's; empty keeps all.
	Evaluators []string
	Level      string
	// ByMinute makes a point of each minute's traces; else each trace is a point.
	ByMinute bool
	// Limit is the most points.
	Limit int
}

// ScorePoint is an evaluator's scores of one trace, or of the traces that started in one minute.
type ScorePoint struct {
	Evaluator string
	// TraceID is the trace's, for a point per trace only.
	TraceID string
	// At is the trace's start, or the minute's.
	At time.Time
	// Count is every score, Skipped those with no value, and Sum the values added up.
	Count   int
	Skipped int
	Sum     float64
}

// ScoreFilter keeps the traces with a score that meets it, of a monitor that exists: a replaced or skipped score never
// matches.
type ScoreFilter struct {
	// Min and Max bound the score, each from 0 to 1 and either open.
	Min, Max *float64
	// Evaluator applies the bounds to that evaluator only; empty means any evaluator.
	Evaluator string
	// Level is ScoreLevelTrace, the trace's own scores, or ScoreLevelSpan, any span's; empty is ScoreLevelTrace.
	Level string
	// Monitors are the monitors whose scores count; a cursor is not bound to them.
	Monitors []string `json:"-"`
}

// Score filter levels: which scores a filter's bounds apply to.
const (
	ScoreLevelTrace = "trace"
	ScoreLevelSpan  = "span"
)

// Matches reports whether sc, a score of the filtered trace, meets f.
func (f ScoreFilter) Matches(sc Score) bool {
	switch {
	case sc.Value == nil || (f.Level == ScoreLevelSpan) != (sc.Level != LevelTrace):
		return false
	case f.Evaluator != "" && sc.Evaluator != f.Evaluator:
		return false
	}
	return (f.Min == nil || *sc.Value >= *f.Min) && (f.Max == nil || *sc.Value <= *f.Max)
}

// The trace starts every store keeps: a second-precision time ends early in 2106.
var (
	firstTraceStart = time.Date(1970, 1, 1, 0, 0, 0, 0, time.UTC)
	lastTraceStart  = time.Date(2106, 1, 1, 0, 0, 0, 0, time.UTC)
)

// CheckScores refuses a write no store keeps: a Scope without organization, project or agent, or any score
// checkScore faults.
func CheckScores(s Scope, scores []Score) error {
	if err := s.Validate(); err != nil {
		return err
	}
	if strings.TrimSpace(s.ProjectID) == "" || strings.TrimSpace(s.AgentID) == "" {
		return fmt.Errorf("%w: the scope needs its project and agent", ErrInvalidScore)
	}
	for i, sc := range scores {
		if problem := checkScore(sc); problem != "" {
			return fmt.Errorf("%w: score %d %s", ErrInvalidScore, i, problem)
		}
	}
	return nil
}

// checkScore is what is wrong with sc, or "".
func checkScore(sc Score) string {
	switch {
	case sc.MonitorID == "" || sc.RunID == "" || sc.Evaluator == "" || sc.TraceID == "":
		return "needs its monitor, run, evaluator and trace"
	case sc.TraceStart.Before(firstTraceStart) || !sc.TraceStart.Before(lastTraceStart):
		return "needs a trace start from 1970 to 2105"
	case sc.RunCreatedAt.Before(firstTraceStart) || !sc.RunCreatedAt.Before(lastTraceStart):
		return "needs its run's creation time"
	case sc.Level != LevelTrace && sc.Level != LevelAgent && sc.Level != LevelLLM:
		return "has an unknown level"
	case (sc.Level == LevelTrace) != (sc.SpanID == ""):
		return "must name a span if and only if it is not a trace score"
	case (sc.Value == nil) == (sc.SkipReason == ""):
		return "must have either a value or a skip reason"
	case sc.Value != nil && (math.IsNaN(*sc.Value) || *sc.Value < 0 || *sc.Value > 1):
		return "must have a value from 0 to 1"
	}
	for _, text := range []string{sc.MonitorID, sc.RunID, sc.Evaluator, sc.TraceID, sc.SpanID, sc.Explanation, sc.SkipReason, sc.SpanLabel} {
		if !utf8.ValidString(text) {
			return "has text that is not UTF-8"
		}
	}
	return ""
}

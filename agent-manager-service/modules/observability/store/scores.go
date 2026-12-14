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
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
	"unicode/utf8"
)

var (
	// ErrInvalidScore is returned by WriteScores for a score no store keeps.
	ErrInvalidScore = errors.New("store: invalid score")
	// ErrInvalidScoreQuery is returned for a score read without a monitor or with an unknown granularity.
	ErrInvalidScoreQuery = errors.New("store: invalid score query")
)

// Score levels: what one score is for.
const (
	LevelTrace = "trace"
	LevelAgent = "agent"
	LevelLLM   = "llm"
)

// ScoreStore keeps evaluation scores; every read is for one Scope, filters on its org first and never returns a replaced score.
type ScoreStore interface {
	// WriteScores stores scores under the Scope, whose org, project and agent must be set.
	WriteScores(ctx context.Context, s Scope, scores []Score) error
	// TraceScores lists the Scope's scores of traceIDs, by trace, monitor, evaluator and span.
	TraceScores(ctx context.Context, s Scope, traceIDs []string) ([]Score, error)
	// RunScores pages one monitor run's scores in the Scope by evaluator, trace and span; a replaced score is not listed.
	RunScores(ctx context.Context, s Scope, monitorID, runID string, q ScorePageQuery) (*ScorePage, error)
	// MonitorSummary totals each evaluator's scores of one monitor.
	MonitorSummary(ctx context.Context, s Scope, q MonitorScoreQuery) ([]EvaluatorSummary, error)
	// MonitorSeries is each evaluator's scores of one monitor over time, at most limit points (zero for all).
	MonitorSeries(ctx context.Context, s Scope, q MonitorScoreQuery, g Granularity, limit int) ([]SeriesPoint, error)
	// MonitorBreakdown totals one monitor's span scores by span label and evaluator.
	MonitorBreakdown(ctx context.Context, s Scope, q MonitorScoreQuery) ([]LabelSummary, error)
}

// Score is one evaluator's result for one trace or span in a monitor run.
type Score struct {
	MonitorID string
	RunID     string
	// Evaluator is the evaluator's name in the monitor.
	Evaluator string
	// Level is LevelTrace, LevelAgent or LevelLLM; only a trace score has no SpanID.
	Level   string
	TraceID string
	SpanID  string
	// Value is from 0 to 1, or nil when the evaluator skipped; SkipReason then says why.
	Value       *float64
	Explanation string
	SkipReason  string
	// SpanLabel names a span score's agent or model.
	SpanLabel  string
	TraceStart time.Time
	// CreatedAt is when the store wrote the score; WriteScores ignores it.
	CreatedAt time.Time
}

// ScoreKey is what makes two scores the same score: a write of one replaces the other.
type ScoreKey struct {
	OrgID, AgentID, Evaluator, MonitorID, TraceID, SpanID string
}

// KeyOf is the key of score sc written under Scope s.
func KeyOf(s Scope, sc Score) ScoreKey {
	return ScoreKey{OrgID: s.OrgID, AgentID: s.AgentID, Evaluator: sc.Evaluator, MonitorID: sc.MonitorID, TraceID: sc.TraceID, SpanID: sc.SpanID}
}

// The trace starts every store keeps: a second-precision time ends early in 2106.
var (
	firstTraceStart = time.Date(1970, 1, 1, 0, 0, 0, 0, time.UTC)
	lastTraceStart  = time.Date(2106, 1, 1, 0, 0, 0, 0, time.UTC)
)

// CheckScores refuses a write no store keeps: a Scope without org, project or agent, or any score checkScore faults.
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

// ScorePageQuery is the paging of a score list.
type ScorePageQuery struct {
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

// Check refuses a query in a Scope without an organization, or without its monitor.
func (q MonitorScoreQuery) Check(s Scope) error {
	if err := s.Validate(); err != nil {
		return err
	}
	if q.MonitorID == "" {
		return fmt.Errorf("%w: it needs a monitor", ErrInvalidScoreQuery)
	}
	return nil
}

// EvaluatorSummary is one evaluator's scores at one level.
type EvaluatorSummary struct {
	Evaluator string
	Level     string
	// Count is every score, skipped ones included.
	Count   int
	Skipped int
	// Mean is the mean of the scores not skipped; nil when all were skipped.
	Mean *float64
}

// LabelSummary is one evaluator's span scores under one span label.
type LabelSummary struct {
	Label     string
	Evaluator string
	Count     int
	Skipped   int
	Mean      *float64
}

// Granularity is what one SeriesPoint covers: one trace, or a time bucket.
type Granularity string

// The granularities of a series.
const (
	GranularityTrace  Granularity = "trace"
	GranularityMinute Granularity = "minute"
	GranularityHour   Granularity = "hour"
	GranularityDay    Granularity = "day"
	GranularityWeek   Granularity = "week"
)

// Check refuses an unknown granularity.
func (g Granularity) Check() error {
	switch g {
	case GranularityTrace, GranularityMinute, GranularityHour, GranularityDay, GranularityWeek:
		return nil
	}
	return fmt.Errorf("%w: unknown granularity %q", ErrInvalidScoreQuery, string(g))
}

// BucketStart is the start, in UTC, of the bucket at falls in; weeks start on Monday.
func (g Granularity) BucketStart(at time.Time) time.Time {
	at = at.UTC()
	day := time.Date(at.Year(), at.Month(), at.Day(), 0, 0, 0, 0, time.UTC)
	switch g {
	case GranularityMinute:
		return at.Truncate(time.Minute)
	case GranularityHour:
		return at.Truncate(time.Hour)
	case GranularityDay:
		return day
	case GranularityWeek:
		return day.AddDate(0, 0, -(int(day.Weekday())+6)%7)
	}
	return at
}

// SeriesPoint is one evaluator's scores of a trace, or of a bucket's traces: Count and Skipped then count traces, and Mean averages their means.
type SeriesPoint struct {
	Evaluator string
	// Time is the trace's start, or the bucket's.
	Time time.Time
	// TraceID is the trace's, for GranularityTrace only.
	TraceID string
	Count   int
	Skipped int
	Mean    *float64
}

// maxScoreCursorLen is longer than any cursor EncodeScoreCursor makes.
const maxScoreCursorLen = 1024

// ScoreCursorKey is the last score of a page sorted by evaluator, trace and span.
type ScoreCursorKey struct {
	Evaluator string `json:"e"`
	TraceID   string `json:"t"`
	SpanID    string `json:"s"`
}

// After reports whether a score with these evaluator, trace and span comes after k.
func (k ScoreCursorKey) After(evaluator, traceID, spanID string) bool {
	if evaluator != k.Evaluator {
		return evaluator > k.Evaluator
	}
	if traceID != k.TraceID {
		return traceID > k.TraceID
	}
	return spanID > k.SpanID
}

// EncodeScoreCursor is k as an opaque cursor; RunScores filters by Scope and run, so k is only a position.
func EncodeScoreCursor(k ScoreCursorKey) string {
	b, _ := json.Marshal(k)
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

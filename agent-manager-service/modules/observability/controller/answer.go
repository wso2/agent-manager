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

package controller

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
)

const (
	// maxScoreText caps an explanation, skip reason or error.
	maxScoreText = 10_000
	// maxSpanLabel caps a span label.
	maxSpanLabel = 256
	// maxLoggedError caps an evaluator's error in the log.
	maxLoggedError = 500
	// maxRunnerReason caps a runner's own reason for a batch it could not score.
	maxRunnerReason = 300
	// maxRunnerAnswer caps any runner answer; a batch's own cap is its rows times maxRunnerRow.
	maxRunnerAnswer = 32 << 20
	// maxRunnerRow is the most one result row can take: two texts of 10,000 characters, \u-escaped.
	maxRunnerRow = 256 << 10
	// judgeKeyMark replaces the judge key in runner text.
	judgeKeyMark = "[judge key]"
)

// batchError fails one batch only; its reason is the worker's own text.
type batchError struct{ reason string }

func (e batchError) Error() string { return e.reason }

// runnerAnswer is an answer's rows; each is read on its own, so one bad row fails only itself.
type runnerAnswer struct {
	Scores []json.RawMessage
	Errors []json.RawMessage
}

// runnerRow is one score, skip or error the runner gave.
type runnerRow struct {
	Evaluator   string          `json:"evaluator"`
	Level       string          `json:"level"`
	TraceID     string          `json:"traceId"`
	SpanID      string          `json:"spanId"`
	SpanLabel   string          `json:"spanLabel"`
	Score       json.RawMessage `json:"score"`
	Explanation string          `json:"explanation"`
	SkipReason  *string         `json:"skipReason"`
	Error       *string         `json:"error"`
}

// readAnswer reads an answer, {"scores":[...],"errors":[...]}, a row at a time, and fails the batch as soon as it has
// more than rows rows or a row over maxRunnerRow.
func readAnswer(b []byte, rows int) (*runnerAnswer, error) {
	bad := batchError{reasonBadAnswer}
	dec := json.NewDecoder(bytes.NewReader(b))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil, bad
	}
	ans, n := &runnerAnswer{}, 0
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, bad
		}
		var list *[]json.RawMessage
		switch tok {
		case "scores":
			list = &ans.Scores
		case "errors":
			list = &ans.Errors
		default:
			var skip json.RawMessage
			if err := dec.Decode(&skip); err != nil {
				return nil, bad
			}
			continue
		}
		switch tok, err := dec.Token(); {
		case err != nil:
			return nil, bad
		case tok == nil:
			continue
		case tok != json.Delim('['):
			return nil, bad
		}
		for dec.More() {
			if n++; n > rows {
				return nil, batchError{"the runner's answer to a batch had more results than the batch can have"}
			}
			var raw json.RawMessage
			if err := dec.Decode(&raw); err != nil {
				return nil, bad
			}
			if len(raw) > maxRunnerRow {
				return nil, batchError{"the runner's answer to a batch had a result larger than one result can be"}
			}
			*list = append(*list, raw)
		}
		if _, err := dec.Token(); err != nil {
			return nil, bad
		}
	}
	if _, err := dec.Token(); err != nil {
		return nil, bad
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, bad
	}
	return ans, nil
}

// Kinds of runner result.
const (
	resultScore = iota
	resultSkip
	resultError
)

// result is the row's one result: a score from 0 to 1, a skip reason or an error.
func (r runnerRow) result() (float64, int, bool) {
	hasScore := len(r.Score) > 0 && !bytes.Equal(r.Score, []byte("null"))
	n := 0
	for _, has := range []bool{hasScore, r.SkipReason != nil, r.Error != nil} {
		if has {
			n++
		}
	}
	switch {
	case n != 1:
		return 0, 0, false
	case r.SkipReason != nil:
		return 0, resultSkip, true
	case r.Error != nil:
		return 0, resultError, true
	}
	var v float64
	// NaN fails both comparisons.
	if err := json.Unmarshal(r.Score, &v); err != nil || !(v >= 0 && v <= 1) {
		return 0, 0, false
	}
	return v, resultScore, true
}

// check keeps the answer's rows that are the batch's own: an evaluator of the run at its level, a trace of the batch,
// a span of that trace for a span score, and exactly one of a score from 0 to 1, a skip reason or an error. Text is
// cut and holds no judge key. Each kept row becomes a score of the run, kept at now. It also counts, for each
// evaluator, the traces that got nothing back as failed; a trace evaluator's such trace gets an error row, so it
// replaces an older run's score.
func check(rw *runWork, group []sentTrace, ans *runnerAnswer, now time.Time, log *slog.Logger) ([]store.Score, batchTally) {
	evals := map[string]runEvaluator{}
	for _, e := range rw.evaluators {
		evals[e.Name] = e
	}
	traces := map[string]*sentTrace{}
	for i := range group {
		traces[group[i].id] = &group[i]
	}
	b := batchTally{counts: map[tallyKey]*evalCount{}}
	type rowKey struct{ evaluator, trace, span string }
	type traceKey struct{ evaluator, trace string }
	seen := map[rowKey]bool{}
	answered := map[traceKey]bool{}
	var rows []store.Score
	for _, raw := range ans.Scores {
		var r runnerRow
		if err := json.Unmarshal(raw, &r); err != nil {
			b.dropped++
			continue
		}
		ev, known := evals[r.Evaluator]
		tr, inBatch := traces[r.TraceID]
		value, kind, ok := r.result()
		switch {
		case !known || r.Level != ev.Level || !inBatch || !ok:
			b.dropped++
			continue
		case ev.Level == levelTrace && r.SpanID != "":
			b.dropped++
			continue
		case ev.Level != levelTrace && r.SpanID == "":
			// A span evaluator's error for the whole trace has no span to keep it under.
			if kind != resultError || seen[rowKey{ev.Name, tr.id, ""}] {
				b.dropped++
				continue
			}
			seen[rowKey{ev.Name, tr.id, ""}] = true
			b.count(ev.Name, "", tr).failed++
			answered[traceKey{ev.Name, tr.id}] = true
			continue
		case ev.Level != levelTrace && !tr.spans[r.SpanID]:
			b.dropped++
			continue
		case seen[rowKey{ev.Name, tr.id, r.SpanID}]:
			b.dropped++
			continue
		}
		seen[rowKey{ev.Name, tr.id, r.SpanID}] = true
		answered[traceKey{ev.Name, tr.id}] = true
		sc := scoreRow(rw, ev, tr, r.SpanID, now)
		if ev.Level != levelTrace {
			// The label and its note fit the totals' column.
			sc.SpanLabel = cleanText(r.SpanLabel, rw.key, maxSpanLabel-40)
		}
		c := b.count(ev.Name, sc.SpanLabel, tr)
		switch kind {
		case resultScore:
			sc.Value = &value
			sc.Explanation = cleanText(r.Explanation, rw.key, maxScoreText)
			c.scored++
			c.sum += value
		case resultSkip:
			sc.SkipReason = cmpText(cleanText(*r.SkipReason, rw.key, maxScoreText), "skipped")
			c.skipped++
		default:
			sc.SkipReason = "error: " + cmpText(cleanText(*r.Error, rw.key, maxScoreText), "failed")
			c.failed++
		}
		rows = append(rows, sc)
	}
	failedWhole := map[string]string{}
	for _, raw := range ans.Errors {
		var e struct {
			Evaluator string `json:"evaluator"`
			Error     string `json:"error"`
		}
		if err := json.Unmarshal(raw, &e); err != nil || evals[e.Evaluator].Name == "" {
			b.dropped++
			continue
		}
		if _, ok := failedWhole[e.Evaluator]; !ok {
			text := cmpText(cleanText(e.Error, rw.key, maxScoreText), "failed")
			failedWhole[e.Evaluator] = text
			log.Warn("observability-controller: an evaluator failed on a batch", "evaluator", e.Evaluator,
				"traces", len(group), "error", cleanText(text, rw.key, maxLoggedError))
		}
	}
	for _, ev := range rw.evaluators {
		text, whole := failedWhole[ev.Name]
		for i := range group {
			tr := &group[i]
			if answered[traceKey{ev.Name, tr.id}] || (ev.Level != levelTrace && !whole) {
				continue
			}
			b.count(ev.Name, "", tr).failed++
			if ev.Level == levelTrace {
				sc := scoreRow(rw, ev, tr, "", now)
				sc.SkipReason = "error: " + cmpText(text, "the runner sent no answer")
				rows = append(rows, sc)
			}
		}
	}
	return rows, b
}

// scoreRow is a score of ev for tr's span, or for tr itself when spanID is empty.
func scoreRow(rw *runWork, ev runEvaluator, tr *sentTrace, spanID string, now time.Time) store.Score {
	return store.Score{
		MonitorID: rw.run.MonitorID, RunID: rw.run.ID, RunCreatedAt: rw.run.CreatedAt, Evaluator: ev.Name, Level: ev.Level,
		TraceID: tr.id, SpanID: spanID, TraceStart: tr.start, ScoredAt: now,
	}
}

// failedRows are an error row of each trace evaluator for each trace of a failed batch, so it replaces an older run's score.
func failedRows(rw *runWork, group []sentTrace, reason string, now time.Time) []store.Score {
	var rows []store.Score
	for _, ev := range rw.evaluators {
		if ev.Level != levelTrace {
			continue
		}
		for i := range group {
			sc := scoreRow(rw, ev, &group[i], "", now)
			sc.SkipReason = "error: " + cmpText(reason, "the batch failed")
			rows = append(rows, sc)
		}
	}
	return rows
}

// cleanText is runner text as kept: valid UTF-8, no judge key, at most limit characters with a note of how many were cut.
func cleanText(s, key string, limit int) string {
	if len(key) >= 4 {
		s = strings.ReplaceAll(s, key, judgeKeyMark)
	}
	s = strings.ToValidUTF8(s, "�")
	n := utf8.RuneCountInString(s)
	if n <= limit {
		return s
	}
	end := 0
	for range limit {
		_, size := utf8.DecodeRuneInString(s[end:])
		end += size
	}
	return s[:end] + fmt.Sprintf(" [truncated %d characters]", n-limit)
}

// cmpText is s, or fallback when s is empty.
func cmpText(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

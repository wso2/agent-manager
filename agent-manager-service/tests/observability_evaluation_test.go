//go:build integration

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

package tests

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
)

// Evaluation scopes: all of them, and those of a user who may create
// evaluators and monitors but not write code, as AI Lead.
var (
	evaluationScopes = []string{
		"amp:" + observability.EvaluatorRead, "amp:" + observability.EvaluatorCreate, "amp:" + observability.EvaluatorUpdate,
		"amp:" + observability.EvaluatorDelete, "amp:" + observability.EvaluatorWriteCode,
		"amp:" + observability.MonitorRead, "amp:" + observability.MonitorCreate, "amp:" + observability.MonitorUpdate,
		"amp:" + observability.MonitorDelete, "amp:" + observability.MonitorExecute, "amp:" + observability.JudgeManage,
	}
	noCodeScopes = []string{
		"amp:" + observability.EvaluatorRead, "amp:" + observability.EvaluatorCreate, "amp:" + observability.EvaluatorUpdate,
		"amp:" + observability.EvaluatorDelete, "amp:" + observability.MonitorCreate, "amp:" + observability.MonitorRead,
	}
)

// onlyScopes signs in to an organization with exactly scopes.
func onlyScopes(org, handle string, scopes ...string) jwtassertion.Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			claims := &jwtassertion.TokenClaims{
				Sub: "evaluation-tester", Scope: strings.Join(scopes, " "), OuId: org, OuHandle: handle,
				RegisteredClaims: jwt.RegisteredClaims{ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour))},
			}
			ctx := jwtassertion.ContextWithJWT(jwtassertion.ContextWithTokenClaimsAndScope(r.Context(), claims), "test-token")
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

const (
	evalMonitors = "/api/v1/observability/agents/" + obsAgent + "/monitors"
	evalProject  = "?project=" + obsProject
)

func evalMonitor(suffix string) string {
	return evalMonitors + "/quality" + suffix + evalProject
}

// evalRoute is one evaluation route with a body that succeeds.
type evalRoute struct {
	method, path string
	body         any
	want         int
}

// TestObservabilityEvaluationRoutes: each route works for a caller with its
// permission and is refused without it, and answers 501 while the module is off.
func TestObservabilityEvaluationRoutes(t *testing.T) {
	w := newObsWorld(t)

	// A run, as the scheduler will make one, to read back.
	runID := uuid.NewString()
	routes := []evalRoute{
		{http.MethodGet, "/api/v1/observability/evaluators", nil, http.StatusOK},
		{http.MethodPost, "/api/v1/observability/evaluators", map[string]any{"displayName": "Polite", "type": "llm_judge", "level": "trace", "source": "Is it polite? {trace.output}"}, http.StatusCreated},
		{http.MethodGet, "/api/v1/observability/evaluators/polite", nil, http.StatusOK},
		{http.MethodPut, "/api/v1/observability/evaluators/polite", map[string]any{"description": "Polite answers"}, http.StatusOK},
		{http.MethodPost, evalMonitors + evalProject, map[string]any{
			"name": "quality", "displayName": "Quality", "type": "future",
			"evaluators": []any{map[string]any{"identifier": "polite", "displayName": "Polite"}, map[string]any{"identifier": "accuracy", "displayName": "Accuracy"}},
		}, http.StatusCreated},
		{http.MethodGet, evalMonitors + evalProject, nil, http.StatusOK},
		{http.MethodGet, evalMonitor(""), nil, http.StatusOK},
		{http.MethodPatch, evalMonitor(""), map[string]any{"intervalMinutes": 30}, http.StatusOK},
		{http.MethodPost, evalMonitor("/stop"), nil, http.StatusOK},
		{http.MethodPost, evalMonitor("/start"), nil, http.StatusOK},
		{http.MethodGet, evalMonitor("/runs"), nil, http.StatusOK},
		{http.MethodGet, evalMonitors + "/quality/runs/" + runID + evalProject, nil, http.StatusOK},
		{http.MethodPost, evalMonitors + "/quality/runs/" + runID + "/rerun" + evalProject, nil, http.StatusCreated},
		{http.MethodDelete, evalMonitor(""), nil, http.StatusNoContent},
		{http.MethodDelete, "/api/v1/observability/evaluators/polite", nil, http.StatusNoContent},
		{http.MethodPut, "/api/v1/observability/judge-connection", map[string]any{"baseUrl": "http://fake-llm:8080/v1", "model": "small"}, http.StatusOK},
		{http.MethodGet, "/api/v1/observability/judge-connection", nil, http.StatusOK},
	}
	for _, r := range routes {
		code, body := w.call(t, w.as(w.a, evaluationScopes...), r.method, r.path, r.body)
		assert.Equal(t, http.StatusNotImplemented, code, "while the module is off: %s %s: %s", r.method, r.path, body)
	}
	w = w.restart(observability.Name)
	w.withAgents(t)
	admin := w.as(w.a, evaluationScopes...)
	// Core admin and trace:read, but no evaluation permission.
	none := w.a.full
	var monitorID string
	for _, r := range routes {
		code, body := w.call(t, none, r.method, r.path, r.body)
		assert.Equal(t, http.StatusForbidden, code, "without the permission: %s %s: %s", r.method, r.path, body)
		if r.path == evalMonitors+"/quality/runs/"+runID+evalProject {
			addEvalRun(t, w, runID)
		}
		if r.method == http.MethodDelete && r.path == evalMonitor("") {
			require.NoError(t, w.db.Table("mod_observability_monitors").Where("org_id = ? AND name = ?", w.a.id, "quality").Pluck("id", &monitorID).Error)
		}
		code, body = w.call(t, admin, r.method, r.path, r.body)
		assert.Equal(t, r.want, code, "%s %s: %s", r.method, r.path, body)
	}
	var queued int64
	require.NoError(t, w.db.Table("mod_observability_score_deletes").Where("org_id = ? AND monitor_id = ?", w.a.id, monitorID).Count(&queued).Error)
	assert.Equal(t, int64(1), queued, "deleting the monitor queues the delete of its scores")

	w = w.restart()
	for _, r := range routes {
		code, _ := w.call(t, w.as(w.a, evaluationScopes...), r.method, r.path, r.body)
		assert.Equal(t, http.StatusNotImplemented, code, "after a restart with the module off: %s %s", r.method, r.path)
	}
}

// addEvalRun stores a run of orgA's monitor "quality", with a total for one evaluator.
func addEvalRun(t *testing.T, w obsWorld, runID string) {
	t.Helper()
	var monitorID string
	require.NoError(t, w.db.Table("mod_observability_monitors").Where("org_id = ? AND name = ?", w.a.id, "quality").Pluck("id", &monitorID).Error)
	now := time.Now().UTC().Truncate(time.Microsecond)
	require.NoError(t, w.db.Exec(`INSERT INTO mod_observability_runs (id, org_id, monitor_id, trace_start, trace_end, evaluators, state, attempts, created_at)
		VALUES (?, ?, ?, ?, ?, ?, 'success', 1, ?)`, runID, w.a.id, monitorID, now.Add(-time.Hour), now, "[]", now).Error)
	require.NoError(t, w.db.Exec(`INSERT INTO mod_observability_run_totals (org_id, run_id, display_name, identifier, level, total, skipped, failed, mean_ppm)
		VALUES (?, ?, 'Polite', 'polite', 'trace', 4, 0, 0, 500000)`, w.a.id, runID).Error)
}

// TestObservabilityEvaluationIsolation: a user of orgB can't see, change or
// name orgA's monitors, custom evaluators, or a project and agent only orgA
// has, though both organizations have a project and agent of the same names;
// orgB's own routes reach orgB's agent.
func TestObservabilityEvaluationIsolation(t *testing.T) {
	w := newObsWorld(t)
	w = w.restart(observability.Name)
	w.withAgents(t)
	w.addAgent(t, w.a, "onlya", "onlyabot")
	a, b := w.as(w.a, evaluationScopes...), w.as(w.b, evaluationScopes...)
	onlyA := "/api/v1/observability/agents/onlyabot/monitors"
	accuracy := map[string]any{
		"name": "mine", "displayName": "Mine", "type": "future",
		"evaluators": []any{map[string]any{"identifier": "accuracy", "displayName": "Accuracy"}},
	}
	code, body := w.call(t, a, http.MethodPost, onlyA+"?project=onlya", accuracy)
	require.Equal(t, http.StatusCreated, code, string(body))

	code, body = w.call(t, a, http.MethodPost, "/api/v1/observability/evaluators", map[string]any{"identifier": "secret", "displayName": "Secret", "type": "code", "level": "trace", "source": "def evaluate(trace):\n    return 1"})
	require.Equal(t, http.StatusCreated, code, string(body))
	code, body = w.call(t, a, http.MethodPost, evalMonitors+evalProject, map[string]any{
		"name": "quality", "displayName": "Quality", "type": "future",
		"evaluators": []any{map[string]any{"identifier": "secret", "displayName": "Secret"}},
	})
	require.Equal(t, http.StatusCreated, code, string(body))
	var made observability.MonitorResponse
	require.NoError(t, json.Unmarshal(body, &made))
	assert.Equal(t, w.a.agentID, made.AgentID)
	runID := uuid.NewString()
	addEvalRun(t, w, runID)

	for _, r := range []evalRoute{
		{http.MethodGet, "/api/v1/observability/evaluators/secret", nil, http.StatusNotFound},
		{http.MethodPut, "/api/v1/observability/evaluators/secret", map[string]any{"source": "def evaluate(trace):\n    return 0"}, http.StatusNotFound},
		{http.MethodDelete, "/api/v1/observability/evaluators/secret", nil, http.StatusNotFound},
		{http.MethodGet, evalMonitor(""), nil, http.StatusNotFound},
		{http.MethodPatch, evalMonitor(""), map[string]any{"displayName": "Mine"}, http.StatusNotFound},
		{http.MethodPost, evalMonitor("/stop"), nil, http.StatusNotFound},
		{http.MethodGet, evalMonitor("/runs"), nil, http.StatusNotFound},
		{http.MethodGet, evalMonitors + "/quality/runs/" + runID + evalProject, nil, http.StatusNotFound},
		{http.MethodDelete, evalMonitor(""), nil, http.StatusNotFound},
		// orgB can't name orgA's evaluator in its own monitor.
		{http.MethodPost, evalMonitors + evalProject, map[string]any{
			"name": "borrow", "displayName": "Borrow", "type": "future",
			"evaluators": []any{map[string]any{"identifier": "secret", "displayName": "Secret"}},
		}, http.StatusBadRequest},
		// Names orgB doesn't have are not found, whoever has them.
		{http.MethodGet, "/api/v1/observability/agents/nosuch/monitors" + evalProject, nil, http.StatusNotFound},
		{http.MethodGet, evalMonitors + "?project=nosuch", nil, http.StatusNotFound},
		{http.MethodGet, onlyA + "?project=onlya", nil, http.StatusNotFound},
		{http.MethodPost, onlyA + "?project=onlya", accuracy, http.StatusNotFound},
		{http.MethodGet, onlyA + "/mine?project=onlya", nil, http.StatusNotFound},
		{http.MethodGet, onlyA + evalProject, nil, http.StatusNotFound},
		{http.MethodPost, onlyA + evalProject, accuracy, http.StatusNotFound},
		{http.MethodGet, evalMonitors + "?project=onlya", nil, http.StatusNotFound},
	} {
		code, body := w.call(t, b, r.method, r.path, r.body)
		assert.Equal(t, r.want, code, "orgB: %s %s: %s", r.method, r.path, body)
	}

	var list observability.EvaluatorListResponse
	code, body = w.call(t, b, http.MethodGet, "/api/v1/observability/evaluators?source=custom", nil)
	require.Equal(t, http.StatusOK, code, string(body))
	require.NoError(t, json.Unmarshal(body, &list))
	assert.Empty(t, list.Evaluators)
	var monitors observability.MonitorListResponse
	code, body = w.call(t, b, http.MethodGet, evalMonitors+evalProject, nil)
	require.Equal(t, http.StatusOK, code, string(body))
	require.NoError(t, json.Unmarshal(body, &monitors))
	assert.Empty(t, monitors.Monitors)

	// orgA's rows are as they were.
	var got observability.MonitorResponse
	code, body = w.call(t, a, http.MethodGet, evalMonitor(""), nil)
	require.Equal(t, http.StatusOK, code, string(body))
	require.NoError(t, json.Unmarshal(body, &got))
	assert.Equal(t, "Quality", got.DisplayName)
	assert.Equal(t, "Active", got.Status)
	code, _ = w.call(t, a, http.MethodGet, evalMonitors+"/quality/runs/"+runID+evalProject, nil)
	assert.Equal(t, http.StatusOK, code)
	var mine observability.MonitorListResponse
	code, body = w.call(t, a, http.MethodGet, onlyA+"?project=onlya", nil)
	require.Equal(t, http.StatusOK, code, string(body))
	require.NoError(t, json.Unmarshal(body, &mine))
	assert.Len(t, mine.Monitors, 1, "orgB's create under orgA's agent made nothing")

	// orgB's start doesn't reach orgA's stopped monitor.
	code, body = w.call(t, a, http.MethodPost, evalMonitor("/stop"), nil)
	require.Equal(t, http.StatusOK, code, string(body))
	code, body = w.call(t, b, http.MethodPost, evalMonitor("/start"), nil)
	assert.Equal(t, http.StatusNotFound, code, string(body))
	code, body = w.call(t, a, http.MethodGet, evalMonitor(""), nil)
	require.Equal(t, http.StatusOK, code, string(body))
	require.NoError(t, json.Unmarshal(body, &got))
	assert.Equal(t, "Suspended", got.Status)

	// orgB's monitor of the same name is its own agent's.
	code, body = w.call(t, b, http.MethodPost, evalMonitors+evalProject, map[string]any{
		"name": "quality", "displayName": "B", "type": "future",
		"evaluators": []any{map[string]any{"identifier": "accuracy", "displayName": "Accuracy"}},
	})
	require.Equal(t, http.StatusCreated, code, string(body))
	require.NoError(t, json.Unmarshal(body, &got))
	assert.Equal(t, w.b.agentID, got.AgentID)
}

// TestObservabilityEvaluationCodeNeedsItsPermission: a user who may create
// evaluators and monitors but not write code can't create, change or delete a
// code evaluator, can write a judge, and can use the code evaluator in a monitor.
// A monitor naming a missing evaluator, or bad settings, is refused.
func TestObservabilityEvaluationCodeNeedsItsPermission(t *testing.T) {
	w := newObsWorld(t)
	w = w.restart(observability.Name)
	w.withAgents(t)
	admin, lead := w.as(w.a, evaluationScopes...), w.as(w.a, noCodeScopes...)
	code := map[string]any{"identifier": "short", "displayName": "Short", "type": "code", "level": "trace", "source": "def evaluate(trace):\n    return 1"}

	status, body := w.call(t, lead, http.MethodPost, "/api/v1/observability/evaluators", code)
	assert.Equal(t, http.StatusForbidden, status, string(body))
	assert.Contains(t, string(body), "amp:"+observability.EvaluatorWriteCode)
	status, body = w.call(t, lead, http.MethodPost, "/api/v1/observability/evaluators", map[string]any{"displayName": "Kind", "type": "llm_judge", "level": "trace", "source": "Is it kind? {trace.output}"})
	assert.Equal(t, http.StatusCreated, status, string(body))

	status, body = w.call(t, admin, http.MethodPost, "/api/v1/observability/evaluators", code)
	require.Equal(t, http.StatusCreated, status, string(body))
	status, body = w.call(t, lead, http.MethodPut, "/api/v1/observability/evaluators/short", map[string]any{"source": "def evaluate(trace):\n    return 0"})
	assert.Equal(t, http.StatusForbidden, status, string(body))
	status, body = w.call(t, lead, http.MethodPut, "/api/v1/observability/evaluators/kind", map[string]any{"source": "Is it kinder? {trace.output}"})
	assert.Equal(t, http.StatusOK, status, string(body))
	status, body = w.call(t, lead, http.MethodDelete, "/api/v1/observability/evaluators/short", nil)
	assert.Equal(t, http.StatusForbidden, status, string(body))
	status, body = w.call(t, lead, http.MethodPost, "/api/v1/observability/evaluators", map[string]any{"displayName": "Gentle", "type": "llm_judge", "level": "trace", "source": "Is it gentle? {trace.output}"})
	require.Equal(t, http.StatusCreated, status, string(body))
	status, body = w.call(t, lead, http.MethodDelete, "/api/v1/observability/evaluators/gentle", nil)
	assert.Equal(t, http.StatusNoContent, status, string(body))

	monitor := func(evals ...map[string]any) map[string]any {
		return map[string]any{"name": "quality", "displayName": "Quality", "type": "future", "evaluators": evals}
	}
	for name, ev := range map[string]map[string]any{
		"missing evaluator":    {"identifier": "nosuch", "displayName": "X"},
		"unknown setting":      {"identifier": "length_compliance", "displayName": "Length", "config": map[string]any{"colour": "red"}},
		"setting out of range": {"identifier": "length_compliance", "displayName": "Length", "config": map[string]any{"max_length": 0}},
	} {
		status, body := w.call(t, lead, http.MethodPost, evalMonitors+evalProject, monitor(ev))
		assert.Equal(t, http.StatusBadRequest, status, "%s: %s", name, body)
	}
	used := monitor(map[string]any{"identifier": "short", "displayName": "Short"}, map[string]any{"identifier": "kind", "displayName": "Kind"})
	status, body = w.call(t, lead, http.MethodPost, evalMonitors+evalProject, used)
	assert.Equal(t, http.StatusCreated, status, string(body))
	status, body = w.call(t, admin, http.MethodPatch, evalMonitor(""), map[string]any{"displayName": "Renamed", "evaluators": used["evaluators"]})
	assert.Equal(t, http.StatusOK, status, string(body))

	// An evaluator a monitor uses keeps its settings and can't be deleted.
	status, body = w.call(t, admin, http.MethodPut, "/api/v1/observability/evaluators/kind",
		map[string]any{"configSchema": []any{map[string]any{"key": "tone", "type": "string", "description": "", "required": true}}})
	assert.Equal(t, http.StatusConflict, status, string(body))
	status, body = w.call(t, admin, http.MethodDelete, "/api/v1/observability/evaluators/kind", nil)
	assert.Equal(t, http.StatusConflict, status, string(body))
}

// auditCapture keeps the audit records it is given.
type auditCapture struct {
	mu     sync.Mutex
	events []audit.Event
}

func (c *auditCapture) Record(_ context.Context, e audit.Event) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.events = append(c.events, e)
}

func (c *auditCapture) RecordSync(ctx context.Context, e audit.Event) error {
	c.Record(ctx, e)
	return nil
}

func (c *auditCapture) Close(context.Context) error { return nil }

// outcomes are the records of action that carry a status code, in order.
func (c *auditCapture) outcomes(action string) []audit.Event {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []audit.Event
	for _, e := range c.events {
		if string(e.Action) == action && e.StatusCode != 0 {
			out = append(out, e)
		}
	}
	return out
}

// TestObservabilityEvaluationAudit: creating, changing and deleting a code
// evaluator is recorded with its kind and a hash of its source, never the
// source; a refused create or delete of code is recorded with the scope it lacked.
func TestObservabilityEvaluationAudit(t *testing.T) {
	w := newObsWorld(t)
	w = w.restart(observability.Name)
	rec := w.audit
	admin, lead := w.as(w.a, evaluationScopes...), w.as(w.a, noCodeScopes...)
	source := "def evaluate(trace):\n    return 0.5  # marker-in-source"
	body := map[string]any{"identifier": "half", "displayName": "Half", "type": "code", "level": "trace", "source": source}

	status, _ := w.call(t, lead, http.MethodPost, "/api/v1/observability/evaluators", body)
	require.Equal(t, http.StatusForbidden, status)
	status, _ = w.call(t, admin, http.MethodPost, "/api/v1/observability/evaluators", body)
	require.Equal(t, http.StatusCreated, status)
	status, _ = w.call(t, admin, http.MethodPut, "/api/v1/observability/evaluators/half", map[string]any{"displayName": "Half score"})
	require.Equal(t, http.StatusOK, status)
	status, _ = w.call(t, lead, http.MethodDelete, "/api/v1/observability/evaluators/half", nil)
	require.Equal(t, http.StatusForbidden, status)
	status, _ = w.call(t, admin, http.MethodDelete, "/api/v1/observability/evaluators/half", nil)
	require.Equal(t, http.StatusNoContent, status)

	created, deleted := rec.outcomes("observability:evaluator:create"), rec.outcomes("observability:evaluator:delete")
	require.Len(t, created, 2)
	require.Len(t, deleted, 2)
	for _, refused := range []audit.Event{created[0], deleted[0]} {
		assert.Equal(t, http.StatusForbidden, refused.StatusCode, refused.Action)
		assert.Equal(t, "missing-write-code-scope", refused.Details["reason"], refused.Action)
		assert.Equal(t, "amp:"+observability.EvaluatorWriteCode, refused.Details["missingScope"], refused.Action)
	}
	assert.Equal(t, "half", deleted[0].ResourceName, "a refused delete names the evaluator")
	sum := sha256.Sum256([]byte(source))
	for _, e := range append(created[1:], append(rec.outcomes("observability:evaluator:update"), deleted[1:]...)...) {
		assert.Equal(t, "evaluator", e.ResourceType, e.Action)
		assert.Equal(t, "half", e.ResourceName, e.Action)
		assert.Equal(t, "code", e.Details["evaluatorType"], e.Action)
		assert.Equal(t, hex.EncodeToString(sum[:]), e.Details["sourceSha256"], e.Action)
	}
	assert.Len(t, rec.outcomes("observability:evaluator:update"), 1)
	raw, err := json.Marshal(rec.events)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "marker-in-source", "no record carries the source")
}

// TestObservabilityJudgeConnection: only the judge permission sets and reads
// an organization's judge connection; the key is never in an answer or an
// audit record, and another organization doesn't see it.
func TestObservabilityJudgeConnection(t *testing.T) {
	w := newObsWorld(t)
	w = w.restart(observability.Name)
	const key = "sk-integration-judge-key-7d1e"
	const path = "/api/v1/observability/judge-connection"
	body := map[string]any{"baseUrl": "https://llm.example.com/v1", "model": "gpt-4o-mini", "apiKey": key}
	admin, noJudge := w.as(w.a, evaluationScopes...), w.as(w.a, noCodeScopes...)

	for _, method := range []string{http.MethodPut, http.MethodGet} {
		code, _ := w.call(t, noJudge, method, path, body)
		assert.Equal(t, http.StatusForbidden, code, method)
	}
	code, raw := w.call(t, admin, http.MethodPut, path, body)
	require.Equal(t, http.StatusOK, code, string(raw))
	assert.NotContains(t, string(raw), key)
	code, raw = w.call(t, admin, http.MethodGet, path, nil)
	require.Equal(t, http.StatusOK, code, string(raw))
	assert.NotContains(t, string(raw), key)
	var got observability.JudgeConnectionResponse
	require.NoError(t, json.Unmarshal(raw, &got))
	assert.Equal(t, observability.JudgeConnectionResponse{
		BaseURL: "https://llm.example.com/v1", Model: "gpt-4o-mini", HasAPIKey: true, UpdatedBy: got.UpdatedBy, UpdatedAt: got.UpdatedAt,
	}, got)
	code, _ = w.call(t, w.as(w.b, evaluationScopes...), http.MethodGet, path, nil)
	assert.Equal(t, http.StatusNotFound, code, "another organization has none")

	set := w.audit.outcomes("observability:judge:set")
	require.Len(t, set, 2, "the refused change and the change")
	assert.Equal(t, http.StatusForbidden, set[0].StatusCode)
	assert.Equal(t, http.StatusOK, set[1].StatusCode)
	assert.Equal(t, true, set[1].Details["apiKeyChanged"])
	assert.Equal(t, "gpt-4o-mini", set[1].Details["model"])
	all, err := json.Marshal(w.audit.events)
	require.NoError(t, err)
	assert.NotContains(t, string(all), key, "no audit record carries the key")
	assert.NotContains(t, w.logs.String(), key, "no log line carries the key")
}

// TestObservabilityRunQueue: observability-query's heartbeat token leases a
// pending run with its monitor's organization, project and agent and the
// judge connection, and reports it; a user token or another token is refused,
// and with the module off both routes answer 401.
func TestObservabilityRunQueue(t *testing.T) {
	w := newObsWorld(t)
	w = w.restart(observability.Name)
	w.withAgents(t)
	admin := w.as(w.a, evaluationScopes...)
	const key = "sk-integration-run-key-55aa"
	for _, call := range []struct {
		method, path string
		body         any
	}{
		{http.MethodPost, "/api/v1/observability/evaluators", map[string]any{"displayName": "Polite", "type": "llm_judge", "level": "trace", "source": "Is it polite? {trace.output}"}},
		{http.MethodPut, "/api/v1/observability/judge-connection", map[string]any{"baseUrl": "http://fake-llm:8080/v1", "model": "small", "apiKey": key}},
		{http.MethodPost, evalMonitors + evalProject, map[string]any{
			"name": "quality", "displayName": "Quality", "type": "future",
			"evaluators": []any{map[string]any{"identifier": "polite", "displayName": "Polite"}},
		}},
	} {
		code, body := w.call(t, admin, call.method, call.path, call.body)
		require.Less(t, code, 300, "%s %s: %s", call.method, call.path, body)
	}
	var monitorID string
	require.NoError(t, w.db.Table("mod_observability_monitors").Where("org_id = ? AND name = ?", w.a.id, "quality").Pluck("id", &monitorID).Error)
	runID := uuid.NewString()
	now := time.Now().UTC().Truncate(time.Microsecond)
	require.NoError(t, w.db.Exec(`INSERT INTO mod_observability_runs (id, org_id, monitor_id, trace_start, trace_end, evaluators, state, attempts, created_at)
		VALUES (?, ?, ?, ?, ?, ?, 'pending', 0, ?)`, runID, w.a.id, monitorID, now.Add(-time.Hour), now,
		`[{"identifier":"polite","displayName":"Polite","config":{"model":""}}]`, now).Error)

	const leasePath, reportPath = "/m/observability/internal/runs/lease", "/m/observability/internal/runs/report"
	code, _ := w.call(t, w.internal, http.MethodPost, leasePath, map[string]any{}, "Authorization", "Bearer "+signIn(t, w.a))
	assert.Equal(t, http.StatusUnauthorized, code, "a user token")
	issued, _, err := w.signer.IssueWorkload(modkit.Workload{Module: observability.Name, Subject: "run:x", OrgID: w.a.id, Scopes: []string{obsproto.ScopeRunsExecute}}, time.Minute)
	require.NoError(t, err)
	code, _ = w.call(t, w.internal, http.MethodPost, leasePath, map[string]any{}, "Authorization", "Bearer "+issued)
	assert.Equal(t, http.StatusForbidden, code, "a token with the scope that names no workload")

	token := w.heartbeat(t)
	code, body := w.call(t, w.internal, http.MethodPost, leasePath, map[string]any{}, "Authorization", "Bearer "+token)
	require.Equal(t, http.StatusOK, code, string(body))
	var leased obsproto.RunLeaseResponse
	require.NoError(t, json.Unmarshal(body, &leased))
	require.NotNil(t, leased.Run)
	run := leased.Run
	assert.Equal(t, runID, run.ID)
	assert.Equal(t, w.a.id, run.OrgID)
	assert.Equal(t, w.a.projectID, run.ProjectID)
	assert.Equal(t, w.a.agentID, run.AgentID)
	assert.Equal(t, monitorID, run.MonitorID)
	assert.True(t, run.TraceEnd.Equal(now), run.TraceEnd)
	assert.Equal(t, &obsproto.JudgeConnection{BaseURL: "http://fake-llm:8080/v1", Model: "small", APIKey: key}, run.Judge)
	require.Len(t, run.Evaluators, 1)
	assert.Equal(t, "Is it polite? {trace.output}", run.Evaluators[0].Source)
	assert.Equal(t, "small", run.Evaluators[0].Config["model"])
	code, body = w.call(t, w.internal, http.MethodPost, leasePath, obsproto.RunLeaseRequest{RunID: runID, LeaseID: run.LeaseID}, "Authorization", "Bearer "+token)
	require.Equal(t, http.StatusOK, code, string(body))
	assert.NotContains(t, string(body), key, "an extension doesn't send the key again")
	w.audit.mu.Lock()
	events, err := json.Marshal(w.audit.events)
	w.audit.mu.Unlock()
	require.NoError(t, err)
	assert.NotContains(t, string(events), key, "no audit record carries the key")
	assert.Contains(t, w.logs.String(), "observability", "the module's log is captured")
	assert.NotContains(t, w.logs.String(), key, "no log line carries the key")

	mean := 0.5
	report := obsproto.RunReport{RunID: runID, LeaseID: run.LeaseID, State: obsproto.RunSuccess, Totals: []obsproto.RunTotal{
		{Evaluator: "Polite", Total: 4, Mean: &mean},
	}}
	code, _ = w.call(t, w.internal, http.MethodPost, reportPath, report, "Authorization", "Bearer "+issued)
	assert.Equal(t, http.StatusForbidden, code)
	code, body = w.call(t, w.internal, http.MethodPost, reportPath, report, "Authorization", "Bearer "+token)
	require.Equal(t, http.StatusNoContent, code, string(body))
	code, body = w.call(t, w.internal, http.MethodPost, reportPath, report, "Authorization", "Bearer "+token)
	assert.Equal(t, http.StatusConflict, code, "a second report: %s", body)

	code, body = w.call(t, admin, http.MethodGet, evalMonitors+"/quality/runs/"+runID+evalProject, nil)
	require.Equal(t, http.StatusOK, code, string(body))
	var got observability.RunResponse
	require.NoError(t, json.Unmarshal(body, &got))
	assert.Equal(t, "success", got.Status)
	require.Len(t, got.Scores, 1)
	assert.Equal(t, 4, got.Scores[0].Count)
	assert.Equal(t, 0.5, got.Scores[0].Aggregations["mean"])

	w = w.restart()
	for _, path := range []string{leasePath, reportPath} {
		code, _ = w.call(t, w.internal, http.MethodPost, path, map[string]any{}, "Authorization", "Bearer "+token)
		assert.Equal(t, http.StatusUnauthorized, code, "the module off: %s", path)
	}
}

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
)

// Evaluation scopes: all of them, and those of a user who may create evaluators and monitors but not write code.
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
	evalMonitors = "/api/v2/observability/agents/" + obsAgent + "/monitors"
	evalProject  = "?project=" + obsProject
)

func evalMonitor(suffix string) string {
	return evalMonitors + "/quality" + suffix + evalProject
}

// obsAPIVersion is the apiVersion of the evaluation documents.
const obsAPIVersion = "ai-control-plane.choreolabs.com/v1"

// monitorDoc is a Monitor document of the test agent named name, with spec.
func monitorDoc(name string, spec map[string]any) map[string]any {
	return monitorDocOf(obsProject, obsAgent, name, spec)
}

// monitorDocOf is a Monitor document of agent in project named name, with spec.
func monitorDocOf(project, agent, name string, spec map[string]any) map[string]any {
	annotations := map[string]any{modkit.AnnotationProjectID: project, modkit.AnnotationAgent: agent}
	return map[string]any{"apiVersion": obsAPIVersion, "kind": "Monitor", "metadata": map[string]any{"name": name, "annotations": annotations}, "spec": spec}
}

// evaluatorDoc is an Evaluator document named name, with spec.
func evaluatorDoc(name string, spec map[string]any) map[string]any {
	return map[string]any{"apiVersion": obsAPIVersion, "kind": "Evaluator", "metadata": map[string]any{"name": name}, "spec": spec}
}

// judgeDoc is the JudgeConnection document with spec.
func judgeDoc(spec map[string]any) map[string]any {
	return map[string]any{"apiVersion": obsAPIVersion, "kind": "JudgeConnection", "spec": spec}
}

// evalRoute is one evaluation route with a body that succeeds, and the audit action it is recorded as, if any.
type evalRoute struct {
	method, path string
	body         any
	want         int
	action       string
}

// TestObservabilityEvaluationRoutes: each route needs its permission, writes its audit record, and answers 501 while the module is off.
func TestObservabilityEvaluationRoutes(t *testing.T) {
	w := newObsWorld(t)
	rerun := uuid.NewString()

	routes := []evalRoute{
		{http.MethodGet, "/api/v2/observability/evaluators", nil, http.StatusOK, ""},
		{http.MethodPost, "/api/v2/observability/evaluators", evaluatorDoc("polite", map[string]any{"displayName": "Polite", "type": "llm_judge", "level": "trace", "source": "Is it polite? {trace.output}"}), http.StatusCreated, observability.EvaluatorCreate},
		{http.MethodGet, "/api/v2/observability/evaluators/polite", nil, http.StatusOK, ""},
		{http.MethodPut, "/api/v2/observability/evaluators/polite", evaluatorDoc("polite", map[string]any{
			"displayName": "Polite", "type": "llm_judge", "level": "trace", "source": "Is it polite? {trace.output}", "description": "Polite answers",
		}), http.StatusOK, observability.EvaluatorUpdate},
		{http.MethodPost, evalMonitors + evalProject, monitorDoc("quality", map[string]any{
			"displayName": "Quality", "type": "future",
			"evaluators": []any{map[string]any{"identifier": "polite", "displayName": "Polite"}, map[string]any{"identifier": "accuracy", "displayName": "Accuracy"}},
		}), http.StatusCreated, observability.MonitorCreate},
		{http.MethodGet, evalMonitors + evalProject, nil, http.StatusOK, ""},
		{http.MethodGet, evalMonitor(""), nil, http.StatusOK, ""},
		{http.MethodPut, evalMonitor(""), monitorDoc("quality", map[string]any{
			"type": "future", "displayName": "Quality", "intervalMinutes": 30,
			"evaluators": []any{map[string]any{"identifier": "polite", "displayName": "Polite"}, map[string]any{"identifier": "accuracy", "displayName": "Accuracy"}},
		}), http.StatusOK, observability.MonitorUpdate},
		{http.MethodPost, evalMonitor("/stop"), nil, http.StatusOK, "observability:monitor:stop"},
		{http.MethodPost, evalMonitor("/start"), nil, http.StatusOK, "observability:monitor:start"},
		{http.MethodPost, evalMonitor("/runs/" + rerun + "/rerun"), nil, http.StatusAccepted, "observability:monitor:rerun"},
		{http.MethodDelete, evalMonitor(""), nil, http.StatusNoContent, observability.MonitorDelete},
		{http.MethodDelete, "/api/v2/observability/evaluators/polite", nil, http.StatusNoContent, observability.EvaluatorDelete},
		{http.MethodPut, "/api/v2/observability/judge-connection", judgeDoc(map[string]any{"baseUrl": "http://fake-llm:8080/v1", "model": "small"}), http.StatusOK, "observability:judge:set"},
		{http.MethodGet, "/api/v2/observability/judge-connection", nil, http.StatusOK, ""},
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
	for _, r := range routes {
		before := len(w.audit.outcomes(r.action))
		code, body := w.call(t, none, r.method, r.path, r.body)
		assert.Equal(t, http.StatusForbidden, code, "without the permission: %s %s: %s", r.method, r.path, body)
		code, body = w.call(t, admin, r.method, r.path, r.body)
		assert.Equal(t, r.want, code, "%s %s: %s", r.method, r.path, body)
		if r.action == "" {
			continue
		}
		records := w.audit.outcomes(r.action)[before:]
		if assert.NotEmpty(t, records, "%s %s wrote no audit record", r.method, r.path) {
			last := records[len(records)-1]
			assert.Equal(t, r.want, last.StatusCode, "%s %s", r.method, r.path)
			assert.Equal(t, w.a.id, last.OUID, "%s %s", r.method, r.path)
			assert.NotEmpty(t, last.ResourceName, "%s %s names what it changed", r.method, r.path)
		}
	}

	reruns := w.audit.outcomes("observability:monitor:rerun")
	if assert.NotEmpty(t, reruns) {
		assert.Equal(t, rerun, reruns[len(reruns)-1].Details["runId"], "the rerun's record names the run")
	}

	w = w.restart()
	for _, r := range routes {
		code, _ := w.call(t, w.as(w.a, evaluationScopes...), r.method, r.path, r.body)
		assert.Equal(t, http.StatusNotImplemented, code, "after a restart with the module off: %s %s", r.method, r.path)
	}
}

// TestObservabilityEvaluationIsolation: orgB can't see, change or name orgA's monitors, evaluators, project or agent.
func TestObservabilityEvaluationIsolation(t *testing.T) {
	w := newObsWorld(t)
	w = w.restart(observability.Name)
	w.withAgents(t)
	w.addAgent(t, w.a, "onlya", "onlyabot")
	a, b := w.as(w.a, evaluationScopes...), w.as(w.b, evaluationScopes...)
	onlyA := "/api/v2/observability/agents/onlyabot/monitors"
	accuracy := monitorDocOf("onlya", "onlyabot", "mine", map[string]any{
		"displayName": "Mine", "type": "future",
		"evaluators": []any{map[string]any{"identifier": "accuracy", "displayName": "Accuracy"}},
	})
	code, body := w.call(t, a, http.MethodPost, onlyA+"?project=onlya", accuracy)
	require.Equal(t, http.StatusCreated, code, string(body))

	code, body = w.call(t, a, http.MethodPost, "/api/v2/observability/evaluators", evaluatorDoc("secret", map[string]any{"displayName": "Secret", "type": "code", "level": "trace", "source": "def evaluate(trace):\n    return 1"}))
	require.Equal(t, http.StatusCreated, code, string(body))
	code, body = w.call(t, a, http.MethodPost, evalMonitors+evalProject, monitorDoc("quality", map[string]any{
		"displayName": "Quality", "type": "future",
		"evaluators": []any{map[string]any{"identifier": "secret", "displayName": "Secret"}},
	}))
	require.Equal(t, http.StatusCreated, code, string(body))
	var made observability.MonitorDocument
	require.NoError(t, json.Unmarshal(body, &made))
	assert.Equal(t, w.a.agentID, made.Status.AgentID)
	code, body = w.call(t, a, http.MethodPut, "/api/v2/observability/judge-connection", judgeDoc(map[string]any{"baseUrl": "http://fake-llm:8080/v1", "model": "small"}))
	require.Equal(t, http.StatusOK, code, string(body))

	for _, r := range []evalRoute{
		{method: http.MethodGet, path: "/api/v2/observability/evaluators/secret", want: http.StatusNotFound},
		{method: http.MethodPut, path: "/api/v2/observability/evaluators/secret", body: evaluatorDoc("secret", map[string]any{"displayName": "Secret", "type": "code", "level": "trace", "source": "def evaluate(trace):\n    return 0"}), want: http.StatusNotFound},
		{method: http.MethodDelete, path: "/api/v2/observability/evaluators/secret", want: http.StatusNotFound},
		{method: http.MethodGet, path: evalMonitor(""), want: http.StatusNotFound},
		{method: http.MethodPut, path: evalMonitor(""), body: monitorDoc("quality", map[string]any{"type": "future", "displayName": "Mine", "evaluators": []any{map[string]any{"identifier": "accuracy", "displayName": "Accuracy"}}}), want: http.StatusNotFound},
		{method: http.MethodPost, path: evalMonitor("/stop"), want: http.StatusNotFound},
		{method: http.MethodDelete, path: evalMonitor(""), want: http.StatusNotFound},
		{method: http.MethodGet, path: "/api/v2/observability/judge-connection", want: http.StatusNotFound},
		// orgB can't name orgA's evaluator in its own monitor.
		{method: http.MethodPost, path: evalMonitors + evalProject, body: monitorDoc("borrow", map[string]any{
			"displayName": "Borrow", "type": "future",
			"evaluators": []any{map[string]any{"identifier": "secret", "displayName": "Secret"}},
		}), want: http.StatusBadRequest},
		// Names orgB doesn't have are not found, whoever has them.
		{method: http.MethodGet, path: "/api/v2/observability/agents/nosuch/monitors" + evalProject, want: http.StatusNotFound},
		{method: http.MethodGet, path: evalMonitors + "?project=nosuch", want: http.StatusNotFound},
		{method: http.MethodGet, path: onlyA + "?project=onlya", want: http.StatusNotFound},
		{method: http.MethodPost, path: onlyA + "?project=onlya", body: accuracy, want: http.StatusNotFound},
		{method: http.MethodGet, path: onlyA + "/mine?project=onlya", want: http.StatusNotFound},
		{method: http.MethodGet, path: onlyA + evalProject, want: http.StatusNotFound},
		{method: http.MethodPost, path: onlyA + evalProject, body: accuracy, want: http.StatusNotFound},
		{method: http.MethodGet, path: evalMonitors + "?project=onlya", want: http.StatusNotFound},
	} {
		code, body := w.call(t, b, r.method, r.path, r.body)
		assert.Equal(t, r.want, code, "orgB: %s %s: %s", r.method, r.path, body)
	}

	var list observability.EvaluatorListResponse
	code, body = w.call(t, b, http.MethodGet, "/api/v2/observability/evaluators?source=custom", nil)
	require.Equal(t, http.StatusOK, code, string(body))
	require.NoError(t, json.Unmarshal(body, &list))
	assert.Empty(t, list.List)
	var monitors observability.MonitorListResponse
	code, body = w.call(t, b, http.MethodGet, evalMonitors+evalProject, nil)
	require.Equal(t, http.StatusOK, code, string(body))
	require.NoError(t, json.Unmarshal(body, &monitors))
	assert.Empty(t, monitors.List)

	// orgA's rows are as they were.
	var got observability.MonitorDocument
	code, body = w.call(t, a, http.MethodGet, evalMonitor(""), nil)
	require.Equal(t, http.StatusOK, code, string(body))
	require.NoError(t, json.Unmarshal(body, &got))
	assert.Equal(t, "Quality", got.Spec.DisplayName)
	assert.Equal(t, "Active", got.Status.State)
	var mine observability.MonitorListResponse
	code, body = w.call(t, a, http.MethodGet, onlyA+"?project=onlya", nil)
	require.Equal(t, http.StatusOK, code, string(body))
	require.NoError(t, json.Unmarshal(body, &mine))
	assert.Len(t, mine.List, 1, "orgB's create under orgA's agent made nothing")

	// orgB's start doesn't reach orgA's stopped monitor.
	code, body = w.call(t, a, http.MethodPost, evalMonitor("/stop"), nil)
	require.Equal(t, http.StatusOK, code, string(body))
	code, body = w.call(t, b, http.MethodPost, evalMonitor("/start"), nil)
	assert.Equal(t, http.StatusNotFound, code, string(body))
	code, body = w.call(t, a, http.MethodGet, evalMonitor(""), nil)
	require.Equal(t, http.StatusOK, code, string(body))
	require.NoError(t, json.Unmarshal(body, &got))
	assert.Equal(t, "Suspended", got.Status.State)

	// orgB's monitor of the same name is its own agent's.
	code, body = w.call(t, b, http.MethodPost, evalMonitors+evalProject, monitorDoc("quality", map[string]any{
		"displayName": "B", "type": "future",
		"evaluators": []any{map[string]any{"identifier": "accuracy", "displayName": "Accuracy"}},
	}))
	require.Equal(t, http.StatusCreated, code, string(body))
	require.NoError(t, json.Unmarshal(body, &got))
	assert.Equal(t, w.b.agentID, got.Status.AgentID)
}

// TestObservabilityEvaluationCodeNeedsItsPermission: without write_code a user can write a judge but not a code evaluator.
func TestObservabilityEvaluationCodeNeedsItsPermission(t *testing.T) {
	w := newObsWorld(t)
	w = w.restart(observability.Name)
	w.withAgents(t)
	admin, lead := w.as(w.a, evaluationScopes...), w.as(w.a, noCodeScopes...)
	code := evaluatorDoc("short", map[string]any{"displayName": "Short", "type": "code", "level": "trace", "source": "def evaluate(trace):\n    return 1"})

	status, body := w.call(t, lead, http.MethodPost, "/api/v2/observability/evaluators", code)
	assert.Equal(t, http.StatusForbidden, status, string(body))
	assert.Contains(t, string(body), "amp:"+observability.EvaluatorWriteCode)
	status, body = w.call(t, lead, http.MethodPost, "/api/v2/observability/evaluators", evaluatorDoc("kind", map[string]any{"displayName": "Kind", "type": "llm_judge", "level": "trace", "source": "Is it kind? {trace.output}"}))
	assert.Equal(t, http.StatusCreated, status, string(body))

	status, body = w.call(t, admin, http.MethodPost, "/api/v2/observability/evaluators", code)
	require.Equal(t, http.StatusCreated, status, string(body))
	status, body = w.call(t, lead, http.MethodPut, "/api/v2/observability/evaluators/short", evaluatorDoc("short", map[string]any{"displayName": "Short", "type": "code", "level": "trace", "source": "def evaluate(trace):\n    return 0"}))
	assert.Equal(t, http.StatusForbidden, status, string(body))
	status, body = w.call(t, lead, http.MethodPut, "/api/v2/observability/evaluators/kind", evaluatorDoc("kind", map[string]any{"displayName": "Kind", "type": "llm_judge", "level": "trace", "source": "Is it kinder? {trace.output}"}))
	assert.Equal(t, http.StatusOK, status, string(body))
	status, body = w.call(t, lead, http.MethodDelete, "/api/v2/observability/evaluators/short", nil)
	assert.Equal(t, http.StatusForbidden, status, string(body))
	status, body = w.call(t, lead, http.MethodPost, "/api/v2/observability/evaluators", evaluatorDoc("gentle", map[string]any{"displayName": "Gentle", "type": "llm_judge", "level": "trace", "source": "Is it gentle? {trace.output}"}))
	require.Equal(t, http.StatusCreated, status, string(body))
	status, body = w.call(t, lead, http.MethodDelete, "/api/v2/observability/evaluators/gentle", nil)
	assert.Equal(t, http.StatusNoContent, status, string(body))

	monitor := func(evals ...map[string]any) map[string]any {
		return monitorDoc("quality", map[string]any{"displayName": "Quality", "type": "future", "evaluators": evals})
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
	status, body = w.call(t, admin, http.MethodPut, evalMonitor(""), monitorDoc("quality", map[string]any{
		"type": "future", "displayName": "Renamed", "evaluators": used["spec"].(map[string]any)["evaluators"],
	}))
	assert.Equal(t, http.StatusOK, status, string(body))

	// An evaluator a monitor uses keeps its settings and can't be deleted.
	status, body = w.call(t, admin, http.MethodPut, "/api/v2/observability/evaluators/kind",
		evaluatorDoc("kind", map[string]any{
			"displayName": "Kind", "type": "llm_judge", "level": "trace", "source": "Is it kinder? {trace.output}",
			"configSchema": []any{map[string]any{"key": "tone", "type": "string", "description": "", "required": true}},
		}))
	assert.Equal(t, http.StatusConflict, status, string(body))
	status, body = w.call(t, admin, http.MethodDelete, "/api/v2/observability/evaluators/kind", nil)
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

// TestObservabilityEvaluationAudit: a code evaluator's records carry its kind and a hash of its source, never the source.
func TestObservabilityEvaluationAudit(t *testing.T) {
	w := newObsWorld(t)
	w = w.restart(observability.Name)
	rec := w.audit
	admin, lead := w.as(w.a, evaluationScopes...), w.as(w.a, noCodeScopes...)
	source := "def evaluate(trace):\n    return 0.5  # marker-in-source"
	body := evaluatorDoc("half", map[string]any{"displayName": "Half", "type": "code", "level": "trace", "source": source})

	status, _ := w.call(t, lead, http.MethodPost, "/api/v2/observability/evaluators", body)
	require.Equal(t, http.StatusForbidden, status)
	status, _ = w.call(t, admin, http.MethodPost, "/api/v2/observability/evaluators", body)
	require.Equal(t, http.StatusCreated, status)
	status, _ = w.call(t, admin, http.MethodPut, "/api/v2/observability/evaluators/half", evaluatorDoc("half", map[string]any{"displayName": "Half score", "type": "code", "level": "trace", "source": source}))
	require.Equal(t, http.StatusOK, status)
	status, _ = w.call(t, lead, http.MethodDelete, "/api/v2/observability/evaluators/half", nil)
	require.Equal(t, http.StatusForbidden, status)
	status, _ = w.call(t, admin, http.MethodDelete, "/api/v2/observability/evaluators/half", nil)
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

// TestObservabilityJudgeConnection: the judge key is never in an answer, an audit record or a log line.
func TestObservabilityJudgeConnection(t *testing.T) {
	w := newObsWorld(t)
	w = w.restart(observability.Name)
	key := "judge-" + uuid.NewString()
	const path = "/api/v2/observability/judge-connection"
	body := judgeDoc(map[string]any{"baseUrl": "https://llm.example.com/v1", "model": "gpt-4o-mini", "apiKey": key})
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
	var got observability.JudgeConnectionDocument
	require.NoError(t, json.Unmarshal(raw, &got))
	assert.Equal(t, observability.JudgeConnectionSpec{BaseURL: "https://llm.example.com/v1", Model: "gpt-4o-mini", APIKeyHeader: "api-key"}, got.Spec)
	require.NotNil(t, got.Status)
	assert.True(t, got.Status.HasAPIKey)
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

// TestObservabilityAgentDeleteDeletesItsMonitors: deleting an agent deletes its monitors, with the module on or off, and leaves another organization's.
func TestObservabilityAgentDeleteDeletesItsMonitors(t *testing.T) {
	w := newObsWorld(t)
	w = w.restart(observability.Name)
	w.withAgents(t)
	monitor := monitorDoc("quality", map[string]any{
		"displayName": "Quality", "type": "future",
		"evaluators": []any{map[string]any{"identifier": "accuracy", "displayName": "Accuracy"}},
	})
	for _, o := range []obsOrg{w.a, w.b} {
		code, body := w.call(t, w.as(o, evaluationScopes...), http.MethodPost, evalMonitors+evalProject, monitor)
		require.Equal(t, http.StatusCreated, code, string(body))
	}
	count := func(table, org string) int64 {
		var n int64
		require.NoError(t, w.db.Table(table).Where("org_id = ?", org).Count(&n).Error)
		return n
	}
	require.Equal(t, int64(1), count("mod_observability_monitors", w.a.id))
	// A restart forgets the agents' IDs.
	deletedA := map[string]string{w.a.id: w.a.agentID}
	deletedBoth := map[string]string{w.a.id: w.a.agentID, w.b.id: w.b.agentID}

	code, body := w.call(t, w.a.full, http.MethodDelete, "/api/v2/agents/"+obsAgent+"?project="+obsProject, nil)
	require.Equal(t, http.StatusNoContent, code, string(body))
	assert.Zero(t, count("mod_observability_monitors", w.a.id), "deleted in the agent's delete")
	assert.Zero(t, count("mod_observability_monitor_evaluators", w.a.id))
	assert.Equal(t, int64(1), count("mod_observability_monitors", w.b.id), "another organization's agent keeps its monitor")
	assert.Equal(t, int64(1), count("mod_observability_monitor_evaluators", w.b.id))
	eventually(t, "the plane's message of the deleted agent waits", func() bool { return len(w.waitingDeletes(t)) == 1 })
	assert.Equal(t, deletedA, w.waitingDeletes(t))

	// With the module off, an agent's delete still deletes its monitors.
	w = w.restart()
	code, body = w.call(t, w.b.full, http.MethodDelete, "/api/v2/agents/"+obsAgent+"?project="+obsProject, nil)
	require.Equal(t, http.StatusNoContent, code, string(body))
	assert.Zero(t, count("mod_observability_monitors", w.b.id), "deleted while the module is off")
	assert.Zero(t, count("mod_observability_monitor_evaluators", w.b.id))
	w = w.restart(observability.Name)
	eventually(t, "the plane's message waits once the module is on", func() bool { return len(w.waitingDeletes(t)) == 2 })
	assert.Equal(t, deletedBoth, w.waitingDeletes(t))
}

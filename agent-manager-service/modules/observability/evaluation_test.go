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

package observability

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/catalog"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// twoOrgCore holds project "shop" with agent "bot" in orgA and in orgB, with different IDs.
type twoOrgCore struct{ modkit.CoreAPI }

var botIDs = map[string]string{orgA: agent1, orgB: agent2}

func (twoOrgCore) GetProjectByName(_ context.Context, orgID, name string) (modkit.Project, error) {
	if _, ok := botIDs[orgID]; !ok || name != "shop" {
		return modkit.Project{}, modkit.ErrNotFound
	}
	return modkit.Project{ID: "p-" + orgID, OrgID: orgID, Name: name}, nil
}

func (twoOrgCore) GetAgentByName(_ context.Context, orgID, project, name string) (modkit.Agent, error) {
	id, ok := botIDs[orgID]
	if !ok || project != "shop" || name != "bot" {
		return modkit.Agent{}, modkit.ErrNotFound
	}
	return modkit.Agent{ID: id, OrgID: orgID, ProjectID: "p-" + orgID, Name: name}, nil
}

func (twoOrgCore) EnsureOrg(_ context.Context, orgID string) (modkit.Org, error) {
	return modkit.Org{ID: orgID}, nil
}

// grantsKey carries the test caller's permissions, by short name.
type grantsKey struct{}

// testRuntime mounts the routes on a mux, refusing a caller without the route's permission as the host does.
type testRuntime struct {
	modkit.Runtime
	db      *gorm.DB
	mux     *http.ServeMux
	secrets *memSecrets
	logs    *syncBuffer
}

func (rt *testRuntime) DB() *gorm.DB            { return rt.db }
func (rt *testRuntime) Core() modkit.CoreAPI    { return twoOrgCore{} }
func (rt *testRuntime) Logger() *slog.Logger    { return slog.New(slog.NewTextHandler(rt.logs, nil)) }
func (rt *testRuntime) Secrets() modkit.Secrets { return rt.secrets }

// memSecrets is the module's secret store in memory, by organization and path; fail makes every call fail.
type memSecrets struct {
	mu   sync.Mutex
	m    map[string]string
	fail error
}

func (s *memSecrets) Put(_ context.Context, orgID, path, value string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail != nil {
		return s.fail
	}
	s.m[orgID+"/"+path] = value
	return nil
}

func (s *memSecrets) Get(_ context.Context, orgID, path string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail != nil {
		return "", s.fail
	}
	v, ok := s.m[orgID+"/"+path]
	if !ok {
		return "", modkit.ErrNotFound
	}
	return v, nil
}

func (s *memSecrets) Delete(_ context.Context, orgID, path string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m, orgID+"/"+path)
	return nil
}

func (s *memSecrets) In(*gorm.DB) modkit.Secrets { return s }

// syncBuffer is a log sink safe for concurrent writes.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func (rt *testRuntime) Can(ctx context.Context, perm string) bool {
	grants, _ := ctx.Value(grantsKey{}).(map[string]bool)
	return grants[perm]
}

func (rt *testRuntime) Handle(method, path, perm string, h http.HandlerFunc, _ ...modkit.RouteOption) {
	rt.mux.HandleFunc(method+" "+path, func(w http.ResponseWriter, r *http.Request) {
		if !rt.Can(r.Context(), perm) {
			writeError(w, http.StatusForbidden, "missing "+perm)
			return
		}
		h(w, r)
	})
}

// evalWorld is the evaluation routes over a fresh database, with the secret store and log lines they use.
type evalWorld struct {
	db      *gorm.DB
	mux     *http.ServeMux
	rt      *testRuntime
	secrets *memSecrets
	logs    *syncBuffer
}

func newEvalWorld(t *testing.T) evalWorld {
	t.Helper()
	rt := &testRuntime{db: queueDB(t), mux: http.NewServeMux(), secrets: &memSecrets{m: map[string]string{}}, logs: &syncBuffer{}}
	evaluationRoutes(rt)
	return evalWorld{db: rt.db, mux: rt.mux, rt: rt, secrets: rt.secrets, logs: rt.logs}
}

// admin holds every evaluation permission; lead lacks writing code, as AI Lead does.
var (
	admin = grants(evaluationGrants["Agent Manager Admin"]...)
	lead  = grants(evaluationGrants["AI Lead"]...)
	dev   = grants(evaluationGrants["Developer"]...)
)

func grants(perms ...string) map[string]bool {
	m := map[string]bool{}
	for _, p := range perms {
		m[p] = true
	}
	return m
}

// call sends a request as a caller of org with perms, and decodes a JSON answer into out when given.
func (w evalWorld) call(t *testing.T, org string, perms map[string]bool, method, target string, body any, out any) int {
	t.Helper()
	rec := w.raw(t, org, perms, method, target, body)
	if out != nil && rec.Body.Len() > 0 {
		v := reflect.ValueOf(out).Elem()
		v.Set(reflect.Zero(v.Type()))
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), out), rec.Body.String())
	}
	return rec.Code
}

// raw sends a request as a caller of org with perms and returns the recorded answer.
func (w evalWorld) raw(t *testing.T, org string, perms map[string]bool, method, target string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var rd *bytes.Reader
	if s, ok := body.(string); ok {
		rd = bytes.NewReader([]byte(s))
	} else {
		b, err := json.Marshal(body)
		require.NoError(t, err)
		rd = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, target, rd)
	ctx := modkit.WithPrincipal(modkit.WithOrgID(req.Context(), org), modkit.Principal{User: "user-" + org})
	rec := httptest.NewRecorder()
	w.mux.ServeHTTP(rec, req.WithContext(context.WithValue(ctx, grantsKey{}, perms)))
	return rec
}

const (
	monitorsURL = "/observability/agents/bot/monitors?project=shop"
	judgeSource = "Rate the answer: {trace.output}"
	codeSource  = "def evaluate(trace):\n    return 1.0"
)

func monitorURL(name, suffix string) string {
	return "/observability/agents/bot/monitors/" + name + suffix + "?project=shop"
}

func judgeBody(name string) map[string]any {
	return map[string]any{"displayName": name, "type": "llm_judge", "level": "trace", "source": judgeSource}
}

func futureMonitor(name string, evals ...map[string]any) map[string]any {
	return map[string]any{"name": name, "displayName": name, "type": "future", "evaluators": evals}
}

func eval(identifier, displayName string, config map[string]any) map[string]any {
	return map[string]any{"identifier": identifier, "displayName": displayName, "config": config}
}

func TestEvaluatorListHasBuiltInAndCustom(t *testing.T) {
	w := newEvalWorld(t)
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, "/observability/evaluators", judgeBody("Polite Reply"), nil))

	var all EvaluatorListResponse
	require.Equal(t, http.StatusOK, w.call(t, orgA, dev, http.MethodGet, "/observability/evaluators?limit=100", nil, &all))
	assert.Equal(t, len(catalog.All())+1, all.Total)
	assert.Equal(t, "polite-reply", all.Evaluators[0].Identifier, "custom evaluators come first")
	assert.False(t, all.Evaluators[0].IsBuiltin)
	assert.Equal(t, "custom_llm_judge", all.Evaluators[0].Provider)
	assert.Equal(t, "model", all.Evaluators[0].ConfigSchema[0].Key, "a judge takes the settings every judge takes")
	assert.False(t, all.Evaluators[0].ConfigSchema[0].Required, "a judge's model may be left empty")
	for _, b := range catalog.All() {
		for _, p := range b.ConfigSchema {
			assert.False(t, p.Key == "model" && p.Required, "built-in judge %s: model may be left empty", b.Identifier)
		}
	}
	assert.True(t, all.Evaluators[1].IsBuiltin)

	var page EvaluatorListResponse
	require.Equal(t, http.StatusOK, w.call(t, orgA, dev, http.MethodGet, "/observability/evaluators", nil, &page))
	assert.Len(t, page.Evaluators, 20)
	assert.Equal(t, 20, page.Limit)

	for query, want := range map[string]int{
		"source=custom":              1,
		"source=builtin&limit=100":   len(catalog.All()),
		"provider=custom_llm_judge":  1,
		"provider=standard&limit=50": len(catalog.List(nil, "standard", "")),
		"search=polite":              1,
		"tags=quality&limit=100":     len(catalog.List([]string{"quality"}, "", "")),
		"limit=5&offset=23":          len(catalog.All()) + 1 - 23,
	} {
		var got EvaluatorListResponse
		require.Equal(t, http.StatusOK, w.call(t, orgA, dev, http.MethodGet, "/observability/evaluators?"+query, nil, &got), query)
		assert.Equal(t, want, len(got.Evaluators), query)
	}
	for _, query := range []string{"source=mine", "limit=0", "offset=-1"} {
		assert.Equal(t, http.StatusBadRequest, w.call(t, orgA, dev, http.MethodGet, "/observability/evaluators?"+query, nil, nil), query)
	}

	var one EvaluatorResponse
	require.Equal(t, http.StatusOK, w.call(t, orgA, dev, http.MethodGet, "/observability/evaluators/accuracy", nil, &one))
	assert.True(t, one.IsBuiltin)
	assert.Equal(t, http.StatusOK, w.call(t, orgA, dev, http.MethodGet, "/observability/evaluators/polite-reply", nil, nil))
	assert.Equal(t, http.StatusNotFound, w.call(t, orgA, dev, http.MethodGet, "/observability/evaluators/nosuch", nil, nil))
}

// TestCodeEvaluatorNeedsWriteCode: a caller who may create evaluators but not
// write code can create, change and delete a judge, but not a code evaluator.
func TestCodeEvaluatorNeedsWriteCode(t *testing.T) {
	w := newEvalWorld(t)
	code := map[string]any{"identifier": "short-answer", "displayName": "Short", "type": "code", "level": "trace", "source": codeSource}

	assert.Equal(t, http.StatusForbidden, w.call(t, orgA, lead, http.MethodPost, "/observability/evaluators", code, nil))
	assert.Equal(t, http.StatusNotFound, w.call(t, orgA, admin, http.MethodGet, "/observability/evaluators/short-answer", nil, nil), "nothing was saved")
	assert.Equal(t, http.StatusCreated, w.call(t, orgA, lead, http.MethodPost, "/observability/evaluators", judgeBody("Kind"), nil))
	assert.Equal(t, http.StatusOK, w.call(t, orgA, lead, http.MethodPut, "/observability/evaluators/kind", map[string]any{"source": "Is it kind? {trace.output}"}, nil))

	assert.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, "/observability/evaluators", code, nil))
	assert.Equal(t, http.StatusForbidden, w.call(t, orgA, lead, http.MethodPut, "/observability/evaluators/short-answer", map[string]any{"source": "def evaluate(t):\n    return 0"}, nil))
	var got EvaluatorResponse
	require.Equal(t, http.StatusOK, w.call(t, orgA, admin, http.MethodGet, "/observability/evaluators/short-answer", nil, &got))
	assert.Equal(t, codeSource, got.Source, "the refused change was not saved")
	assert.Equal(t, http.StatusOK, w.call(t, orgA, admin, http.MethodPut, "/observability/evaluators/short-answer", map[string]any{"displayName": "Shorter"}, &got))
	assert.Equal(t, "Shorter", got.DisplayName)

	require.True(t, lead[PermEvaluatorDelete])
	assert.Equal(t, http.StatusForbidden, w.call(t, orgA, lead, http.MethodDelete, "/observability/evaluators/short-answer", nil, nil))
	assert.Equal(t, http.StatusOK, w.call(t, orgA, admin, http.MethodGet, "/observability/evaluators/short-answer", nil, nil), "the refused delete kept it")
	assert.Equal(t, http.StatusNoContent, w.call(t, orgA, lead, http.MethodDelete, "/observability/evaluators/kind", nil, nil))
	assert.Equal(t, http.StatusNoContent, w.call(t, orgA, admin, http.MethodDelete, "/observability/evaluators/short-answer", nil, nil))
}

func TestCustomEvaluatorChecks(t *testing.T) {
	w := newEvalWorld(t)
	with := func(changes map[string]any) map[string]any {
		b := judgeBody("Checked")
		for k, v := range changes {
			b[k] = v
		}
		return b
	}
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, "/observability/evaluators", with(nil), nil))
	assert.Equal(t, http.StatusConflict, w.call(t, orgA, admin, http.MethodPost, "/observability/evaluators", with(nil), nil), "the same identifier twice")
	assert.Equal(t, http.StatusConflict, w.call(t, orgA, admin, http.MethodPost, "/observability/evaluators", judgeBody("Accuracy"), nil), "a built-in's identifier")
	assert.Equal(t, http.StatusConflict, w.call(t, orgA, admin, http.MethodPut, "/observability/evaluators/accuracy", map[string]any{"displayName": "x"}, nil))
	assert.Equal(t, http.StatusConflict, w.call(t, orgA, admin, http.MethodDelete, "/observability/evaluators/accuracy", nil, nil))

	bad := map[string]map[string]any{
		"source too large":     {"source": strings.Repeat("x", maxEvaluatorSource+1)},
		"empty source":         {"source": "  "},
		"identifier not slug":  {"identifier": "Not_A_Slug"},
		"no display name":      {"displayName": ""},
		"unknown type":         {"type": "wasm"},
		"unknown level":        {"level": "span"},
		"enum with no values":  {"configSchema": []map[string]any{{"key": "mode", "type": "enum", "description": "", "required": false}}},
		"min above max":        {"configSchema": []map[string]any{{"key": "n", "type": "integer", "description": "", "required": false, "min": 5, "max": 1}}},
		"key not identifier":   {"configSchema": []map[string]any{{"key": "a-b", "type": "string", "description": "", "required": false}}},
		"default of bad type":  {"configSchema": []map[string]any{{"key": "n", "type": "integer", "description": "", "required": false, "default": "five"}}},
		"setting type unknown": {"configSchema": []map[string]any{{"key": "n", "type": "date", "description": "", "required": false}}},
	}
	for name, change := range bad {
		change["identifier"] = "bad-" + strings.ReplaceAll(name, " ", "-")
		if name == "identifier not slug" {
			change["identifier"] = "Not_A_Slug"
		}
		assert.Equal(t, http.StatusBadRequest, w.call(t, orgA, admin, http.MethodPost, "/observability/evaluators", with(change), nil), name)
	}
	assert.Equal(t, http.StatusRequestEntityTooLarge, w.call(t, orgA, admin, http.MethodPost, "/observability/evaluators",
		with(map[string]any{"identifier": "huge", "description": strings.Repeat("x", maxEvaluationBody)}), nil))
	assert.Equal(t, http.StatusBadRequest, w.call(t, orgA, admin, http.MethodPost, "/observability/evaluators", "not json", nil))
	assert.Equal(t, "made-up-name-1", slugify("  Made up: name #1 "))
}

// TestEvaluatorsAreOrgScoped: another organization can't see, change, delete
// or name an organization's custom evaluator.
func TestEvaluatorsAreOrgScoped(t *testing.T) {
	w := newEvalWorld(t)
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, "/observability/evaluators", judgeBody("Secret Judge"), nil))

	assert.Equal(t, http.StatusNotFound, w.call(t, orgB, admin, http.MethodGet, "/observability/evaluators/secret-judge", nil, nil))
	assert.Equal(t, http.StatusNotFound, w.call(t, orgB, admin, http.MethodPut, "/observability/evaluators/secret-judge", map[string]any{"source": "stolen"}, nil))
	assert.Equal(t, http.StatusNotFound, w.call(t, orgB, admin, http.MethodDelete, "/observability/evaluators/secret-judge", nil, nil))
	var list EvaluatorListResponse
	require.Equal(t, http.StatusOK, w.call(t, orgB, admin, http.MethodGet, "/observability/evaluators?source=custom", nil, &list))
	assert.Empty(t, list.Evaluators)
	assert.Equal(t, http.StatusBadRequest, w.call(t, orgB, admin, http.MethodPost, monitorsURL,
		futureMonitor("borrow", eval("secret-judge", "Borrowed", nil)), nil), "orgB can't name orgA's evaluator")

	// orgB may make its own with the same identifier.
	assert.Equal(t, http.StatusCreated, w.call(t, orgB, admin, http.MethodPost, "/observability/evaluators", judgeBody("Secret Judge"), nil))
	var got EvaluatorResponse
	require.Equal(t, http.StatusOK, w.call(t, orgA, admin, http.MethodGet, "/observability/evaluators/secret-judge", nil, &got))
	assert.Equal(t, judgeSource, got.Source)
}

// TestMonitorChecksItsEvaluators: a monitor naming a missing evaluator, or
// settings that don't fit its schema, is refused; missing settings get defaults.
func TestMonitorChecksItsEvaluators(t *testing.T) {
	w := newEvalWorld(t)
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, "/observability/evaluators", with(judgeBody("Strict"), "configSchema",
		[]map[string]any{{"key": "strictness", "type": "enum", "description": "", "required": true, "enumValues": []string{"low", "high"}}}), nil))

	refused := map[string]map[string]any{
		"missing evaluator":      eval("no-such-evaluator", "X", nil),
		"unknown setting":        eval("length_compliance", "Length", map[string]any{"colour": "red"}),
		"setting of wrong type":  eval("length_compliance", "Length", map[string]any{"max_length": "long"}),
		"setting below min":      eval("length_compliance", "Length", map[string]any{"max_length": 0}),
		"integer with fraction":  eval("length_compliance", "Length", map[string]any{"max_length": 10.5}),
		"required setting unset": eval("strict", "Strict", nil),
		"value not in enum":      eval("strict", "Strict", map[string]any{"strictness": "medium"}),
		"judge setting of type":  eval("accuracy", "Acc", map[string]any{"temperature": "hot"}),
	}
	for name, ev := range refused {
		assert.Equal(t, http.StatusBadRequest, w.call(t, orgA, admin, http.MethodPost, monitorsURL, futureMonitor("m", ev), nil), name)
	}
	assert.Equal(t, http.StatusBadRequest, w.call(t, orgA, admin, http.MethodPost, monitorsURL,
		futureMonitor("m", eval("accuracy", "Same", nil), eval("clarity", "Same", nil)), nil), "two evaluators with one display name")
	assert.Equal(t, http.StatusBadRequest, w.call(t, orgA, admin, http.MethodPost, monitorsURL, futureMonitor("m"), nil), "no evaluators")

	var m MonitorResponse
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, monitorsURL, futureMonitor("quality",
		eval("length_compliance", "Length", map[string]any{"max_length": 500}),
		eval("strict", "Strict", map[string]any{"strictness": "high"}),
		eval("accuracy", "Accuracy", nil)), &m))
	require.Len(t, m.Evaluators, 3)
	assert.Equal(t, 500.0, m.Evaluators[0].Config["max_length"])
	assert.Contains(t, m.Evaluators[0].Config, "min_length", "a default fills an unset setting")
	assert.Equal(t, "", m.Evaluators[2].Config["model"], "an unset model is empty: the judge connection's model")
	assert.Equal(t, 1024.0, m.Evaluators[2].Config["max_tokens"])

	var count int64
	require.NoError(t, w.db.Table(monitorsTable).Count(&count).Error)
	assert.Equal(t, int64(1), count, "no refused monitor was saved")
}

func with(body map[string]any, key string, value any) map[string]any {
	body[key] = value
	return body
}

func TestMonitorLifecycle(t *testing.T) {
	w := newEvalWorld(t)
	acc := eval("accuracy", "Accuracy", nil)
	var m MonitorResponse
	require.Equal(t, http.StatusCreated, w.call(t, orgA, dev, http.MethodPost, monitorsURL, futureMonitor("quality", acc), &m))
	assert.Equal(t, "Active", m.Status)
	assert.Equal(t, 60, *m.IntervalMinutes)
	assert.NotNil(t, m.NextRunTime, "the scheduler makes its first run when it next looks")
	assert.Equal(t, "shop", m.ProjectName)
	assert.Equal(t, agent1, m.AgentID)
	assert.Equal(t, 1.0, m.SamplingRate)
	assert.Equal(t, http.StatusConflict, w.call(t, orgA, dev, http.MethodPost, monitorsURL, futureMonitor("quality", acc), nil))

	var list MonitorListResponse
	require.Equal(t, http.StatusOK, w.call(t, orgA, dev, http.MethodGet, monitorsURL, nil, &list))
	assert.Equal(t, 1, list.Total)

	require.Equal(t, http.StatusOK, w.call(t, orgA, dev, http.MethodPatch, monitorURL("quality", ""),
		map[string]any{"displayName": "Quality", "intervalMinutes": 15, "samplingRate": 0.25}, &m))
	assert.Equal(t, "Quality", m.DisplayName)
	assert.Equal(t, 15, *m.IntervalMinutes)
	assert.Equal(t, 0.25, m.SamplingRate)
	assert.Equal(t, http.StatusBadRequest, w.call(t, orgA, dev, http.MethodPatch, monitorURL("quality", ""), map[string]any{"intervalMinutes": 1}, nil))
	assert.Equal(t, http.StatusBadRequest, w.call(t, orgA, dev, http.MethodPatch, monitorURL("quality", ""), map[string]any{"samplingRate": 0}, nil))

	require.Equal(t, http.StatusOK, w.call(t, orgA, dev, http.MethodPost, monitorURL("quality", "/stop"), nil, &m))
	assert.Equal(t, "Suspended", m.Status)
	assert.Nil(t, m.NextRunTime)
	assert.Equal(t, http.StatusConflict, w.call(t, orgA, dev, http.MethodPost, monitorURL("quality", "/stop"), nil, nil))
	require.Equal(t, http.StatusOK, w.call(t, orgA, dev, http.MethodPost, monitorURL("quality", "/start"), nil, &m))
	assert.Equal(t, "Active", m.Status)
	assert.Equal(t, http.StatusConflict, w.call(t, orgA, dev, http.MethodPost, monitorURL("quality", "/start"), nil, nil))

	now := time.Now().UTC()
	past := map[string]any{
		"name": "last-week", "displayName": "Last week", "type": "past", "evaluators": []any{acc},
		"traceStart": now.Add(-7 * 24 * time.Hour), "traceEnd": now.Add(-time.Hour),
	}
	require.Equal(t, http.StatusCreated, w.call(t, orgA, dev, http.MethodPost, monitorsURL, past, &m))
	assert.Equal(t, "Active", m.Status)
	assert.Nil(t, m.IntervalMinutes)
	assert.Equal(t, http.StatusBadRequest, w.call(t, orgA, dev, http.MethodPost, monitorURL("last-week", "/start"), nil, nil))
	for name, window := range map[string][2]time.Time{
		"end before start":   {now.Add(-time.Hour), now.Add(-2 * time.Hour)},
		"end in the future":  {now.Add(-time.Hour), now.Add(time.Hour)},
		"start over 30 days": {now.Add(-31 * 24 * time.Hour), now.Add(-time.Hour)},
		"start equal to end": {now.Add(-time.Hour), now.Add(-time.Hour)},
	} {
		body := with(with(with(map[string]any{}, "name", "bad-window"), "displayName", "w"), "type", "past")
		body["evaluators"], body["traceStart"], body["traceEnd"] = []any{acc}, window[0], window[1]
		assert.Equal(t, http.StatusBadRequest, w.call(t, orgA, dev, http.MethodPost, monitorsURL, body, nil), name)
	}
	assert.Equal(t, http.StatusBadRequest, w.call(t, orgA, dev, http.MethodPost, monitorsURL,
		map[string]any{"name": "Bad_Name", "displayName": "x", "type": "future", "evaluators": []any{acc}}, nil))

	assert.Equal(t, http.StatusNoContent, w.call(t, orgA, dev, http.MethodDelete, monitorURL("quality", ""), nil, nil))
	assert.Equal(t, http.StatusNotFound, w.call(t, orgA, dev, http.MethodGet, monitorURL("quality", ""), nil, nil))
}

// raceWrite calls race once inside the next write to table, on that write's connection,
// as a request that commits just before it. register is a gorm callback's Register.
func raceWrite(t *testing.T, register func(string, func(*gorm.DB)) error, table string, race func(context.Context, gorm.ConnPool)) {
	t.Helper()
	var once sync.Once
	require.NoError(t, register("test:race:"+uuid.NewString(), func(tx *gorm.DB) {
		if tx.Statement.Table == table {
			once.Do(func() { race(tx.Statement.Context, tx.Statement.ConnPool) })
		}
	}))
}

// execSQL is a race that runs statements.
func execSQL(t *testing.T, stmts ...[]any) func(context.Context, gorm.ConnPool) {
	return func(ctx context.Context, conn gorm.ConnPool) {
		for _, st := range stmts {
			_, err := conn.ExecContext(ctx, st[0].(string), st[1:]...)
			assert.NoError(t, err)
		}
	}
}

// stopMonitor is a race: the monitor is stopped.
func stopMonitor(t *testing.T, id string) func(context.Context, gorm.ConnPool) {
	return execSQL(t, []any{"UPDATE " + monitorsTable + " SET next_run_at = NULL WHERE id = ?", id})
}

// TestMonitorChangeKeepsAStop: a PATCH racing a stop leaves the monitor stopped.
func TestMonitorChangeKeepsAStop(t *testing.T) {
	w := newEvalWorld(t)
	var m MonitorResponse
	require.Equal(t, http.StatusCreated, w.call(t, orgA, dev, http.MethodPost, monitorsURL, futureMonitor("quality", eval("accuracy", "Accuracy", nil)), &m))
	require.NotNil(t, m.NextRunTime)

	raceWrite(t, w.db.Callback().Update().Before("gorm:update").Register, monitorsTable, stopMonitor(t, m.ID))
	require.Equal(t, http.StatusOK, w.call(t, orgA, dev, http.MethodPatch, monitorURL("quality", ""), map[string]any{"displayName": "Q", "intervalMinutes": 15}, &m))
	assert.Equal(t, "Suspended", m.Status, "the change did not undo the stop")
	assert.Nil(t, m.NextRunTime)
	assert.Equal(t, 15, *m.IntervalMinutes)
	assert.Equal(t, "Q", m.DisplayName)
}

// TestPastMonitorRunsAgainOnlyWhenItsWorkChanges: a past monitor runs again
// when its window, evaluators or sampling rate change, not for a new name or an
// unchanged form; its window is checked against the 30 days only when it changes.
func TestPastMonitorRunsAgainOnlyWhenItsWorkChanges(t *testing.T) {
	w := newEvalWorld(t)
	now := time.Now().UTC().Truncate(time.Second)
	start, end := now.Add(-7*24*time.Hour), now.Add(-time.Hour)
	acc := eval("accuracy", "Accuracy", nil)
	var m MonitorResponse
	require.Equal(t, http.StatusCreated, w.call(t, orgA, dev, http.MethodPost, monitorsURL, map[string]any{
		"name": "last-week", "displayName": "Last week", "type": "past", "evaluators": []any{acc}, "traceStart": start, "traceEnd": end,
	}, &m))
	queued := func() bool {
		var row monitorRow
		require.NoError(t, w.db.Where("id = ?", m.ID).Take(&row).Error)
		return row.NextRunAt != nil
	}
	ran := func() {
		require.NoError(t, w.db.Model(&monitorRow{}).Where("id = ?", m.ID).Update("next_run_at", nil).Error)
	}
	patch := func(body map[string]any) int {
		return w.call(t, orgA, dev, http.MethodPatch, monitorURL("last-week", ""), body, nil)
	}
	require.True(t, queued(), "a new past monitor runs")
	ran()

	for name, body := range map[string]map[string]any{
		"display name":   {"displayName": "Week"},
		"description":    {"description": "The week before"},
		"unchanged form": {"displayName": "Week", "evaluators": []any{acc}, "traceStart": start, "traceEnd": end, "samplingRate": 1},
	} {
		require.Equal(t, http.StatusOK, patch(body), name)
		assert.False(t, queued(), "%s: no new run", name)
	}
	for name, body := range map[string]map[string]any{
		"sampling rate":     {"samplingRate": 0.5},
		"another evaluator": {"evaluators": []any{acc, eval("clarity", "Clarity", nil)}},
		"a setting":         {"evaluators": []any{acc, eval("clarity", "Clarity", map[string]any{"temperature": 0.5})}},
		"window":            {"traceEnd": end.Add(-time.Minute)},
	} {
		require.Equal(t, http.StatusOK, patch(body), name)
		assert.True(t, queued(), "%s: a new run", name)
		ran()
	}

	require.Equal(t, http.StatusOK, patch(map[string]any{"samplingRate": 0.25}))
	raceWrite(t, w.db.Callback().Update().Before("gorm:update").Register, monitorsTable, stopMonitor(t, m.ID))
	require.Equal(t, http.StatusOK, patch(map[string]any{"displayName": "Raced"}))
	assert.False(t, queued(), "a rename racing the run doesn't queue the window again")

	// A monitor made 40 days ago keeps its window.
	oldStart, oldEnd := now.Add(-40*24*time.Hour), now.Add(-39*24*time.Hour)
	require.NoError(t, w.db.Model(&monitorRow{}).Where("id = ?", m.ID).Updates(map[string]any{"trace_start": oldStart, "trace_end": oldEnd}).Error)
	assert.Equal(t, http.StatusOK, patch(map[string]any{"samplingRate": 0.75}), "the old window isn't checked again")
	assert.Equal(t, http.StatusOK, patch(map[string]any{"traceStart": oldStart, "traceEnd": oldEnd}), "nor when it's sent back unchanged")
	assert.Equal(t, http.StatusBadRequest, patch(map[string]any{"traceEnd": oldEnd.Add(-time.Minute)}), "a changed window is checked")
}

// TestMonitorsAreOrgScoped: the project and agent are looked up in the
// caller's organization, so orgB never reaches orgA's monitors, even by the same names.
func TestMonitorsAreOrgScoped(t *testing.T) {
	w := newEvalWorld(t)
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, monitorsURL, futureMonitor("quality", eval("accuracy", "Accuracy", nil)), nil))

	var list MonitorListResponse
	require.Equal(t, http.StatusOK, w.call(t, orgB, admin, http.MethodGet, monitorsURL, nil, &list))
	assert.Empty(t, list.Monitors)
	for _, req := range []struct{ method, url string }{
		{http.MethodGet, monitorURL("quality", "")},
		{http.MethodPatch, monitorURL("quality", "")},
		{http.MethodDelete, monitorURL("quality", "")},
		{http.MethodPost, monitorURL("quality", "/stop")},
		{http.MethodGet, monitorURL("quality", "/runs")},
	} {
		assert.Equal(t, http.StatusNotFound, w.call(t, orgB, admin, req.method, req.url, map[string]any{}, nil), req.method+" "+req.url)
	}
	var m MonitorResponse
	require.Equal(t, http.StatusOK, w.call(t, orgA, admin, http.MethodGet, monitorURL("quality", ""), nil, &m))
	assert.Equal(t, "Active", m.Status, "orgB's stop did not reach it")

	assert.Equal(t, http.StatusNotFound, w.call(t, orgC, admin, http.MethodGet, monitorsURL, nil, nil), "an organization without the project")
	assert.Equal(t, http.StatusNotFound, w.call(t, orgA, admin, http.MethodGet, "/observability/agents/other/monitors?project=shop", nil, nil))
	assert.Equal(t, http.StatusNotFound, w.call(t, orgA, admin, http.MethodGet, "/observability/agents/bot/monitors?project=other", nil, nil))
	assert.Equal(t, http.StatusBadRequest, w.call(t, orgA, admin, http.MethodGet, "/observability/agents/bot/monitors", nil, nil))
}

// addRun stores a run of the monitor with one total, as the run report will.
func addRun(t *testing.T, db *gorm.DB, org, monitorID, state string, created time.Time, mean *int) string {
	t.Helper()
	id := uuid.NewString()
	start := created.Add(-time.Hour)
	require.NoError(t, db.Create(&runRow{
		ID: id, OrgID: org, MonitorID: monitorID, TraceStart: start, TraceEnd: created, State: state,
		Evaluators: []MonitorEvaluator{{Identifier: "accuracy", DisplayName: "Accuracy", Config: map[string]any{}}}, CreatedAt: created,
	}).Error)
	require.NoError(t, db.Create(&runTotalRow{OrgID: org, RunID: id, DisplayName: "Accuracy", Identifier: "accuracy", Level: "trace", Total: 10, Skipped: 2, Failed: 1, MeanPPM: mean}).Error)
	return id
}

func TestRunsWithTheirTotals(t *testing.T) {
	w := newEvalWorld(t)
	var a, other MonitorResponse
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, monitorsURL, futureMonitor("quality", eval("accuracy", "Accuracy", nil)), &a))
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, monitorsURL, futureMonitor("other", eval("accuracy", "Accuracy", nil)), &other))
	now := dbx.Now()
	mean := 750_000
	older := addRun(t, w.db, orgA, a.ID, "success", now.Add(-2*time.Hour), &mean)
	newer := addRun(t, w.db, orgA, a.ID, "failed", now.Add(-time.Hour), nil)
	otherRun := addRun(t, w.db, orgA, other.ID, "success", now, &mean)

	var runs RunListResponse
	require.Equal(t, http.StatusOK, w.call(t, orgA, dev, http.MethodGet, monitorURL("quality", "/runs"), nil, &runs))
	require.Equal(t, 2, runs.Total)
	assert.Equal(t, RunnerUnknown, runs.EvaluationRunner, "observability-query never reported")
	assert.Equal(t, []string{newer, older}, []string{runs.Runs[0].ID, runs.Runs[1].ID}, "newest first")
	assert.Nil(t, runs.Runs[0].Scores[0].Aggregations["mean"], "nothing scored: mean is null")
	assert.Equal(t, 0.75, runs.Runs[1].Scores[0].Aggregations["mean"])
	assert.Equal(t, ScoreSummary{EvaluatorName: "Accuracy", Level: "trace", Count: 10, SkippedCount: 2, FailedCount: 1, Aggregations: map[string]any{"mean": 0.75}}, runs.Runs[1].Scores[0])

	require.NoError(t, w.db.Create(&runnerReport{Instance: "q-0", Runner: RunnerConnected, ReportedAt: dbx.Now()}).Error)
	require.Equal(t, http.StatusOK, w.call(t, orgA, dev, http.MethodGet, monitorURL("quality", "/runs")+"&limit=1&offset=1", nil, &runs))
	assert.Equal(t, older, runs.Runs[0].ID)
	assert.Equal(t, RunnerConnected, runs.EvaluationRunner)

	var run RunResponse
	require.Equal(t, http.StatusOK, w.call(t, orgA, dev, http.MethodGet, monitorURL("quality", "/runs/"+older), nil, &run))
	assert.Equal(t, "quality", run.MonitorName)
	assert.Equal(t, http.StatusNotFound, w.call(t, orgA, dev, http.MethodGet, monitorURL("quality", "/runs/"+otherRun), nil, nil), "another monitor's run")
	assert.Equal(t, http.StatusNotFound, w.call(t, orgA, dev, http.MethodGet, monitorURL("quality", "/runs/not-a-uuid"), nil, nil))
	assert.Equal(t, http.StatusNotFound, w.call(t, orgB, dev, http.MethodGet, monitorURL("quality", "/runs/"+older), nil, nil))

	var m MonitorResponse
	require.Equal(t, http.StatusOK, w.call(t, orgA, dev, http.MethodGet, monitorURL("quality", ""), nil, &m))
	require.NotNil(t, m.LatestRun)
	assert.Equal(t, newer, m.LatestRun.ID)

	// Deleting the monitor deletes its runs and their totals.
	require.Equal(t, http.StatusNoContent, w.call(t, orgA, dev, http.MethodDelete, monitorURL("quality", ""), nil, nil))
	var left int64
	require.NoError(t, w.db.Table(runsTable).Where("monitor_id = ?", a.ID).Count(&left).Error)
	assert.Zero(t, left)
	require.NoError(t, w.db.Table(runTotalsTable).Where("run_id IN ?", []string{older, newer}).Count(&left).Error)
	assert.Zero(t, left)
}

func TestPastMonitorStatusFollowsItsRun(t *testing.T) {
	for _, tc := range []struct {
		next   bool
		latest *RunResponse
		want   string
	}{
		{true, nil, "Active"},
		{false, nil, "Unknown"},
		{false, &RunResponse{Status: "running"}, "Active"},
		{false, &RunResponse{Status: "success"}, "Active"},
		{false, &RunResponse{Status: "failed"}, "Failed"},
	} {
		row := monitorRow{Kind: monitorPast}
		if tc.next {
			now := time.Now()
			row.NextRunAt = &now
		}
		assert.Equal(t, tc.want, monitorStatus(row, tc.latest), "%+v", tc)
	}
}

func TestEvaluatorInUseIsKept(t *testing.T) {
	w := newEvalWorld(t)
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, "/observability/evaluators", judgeBody("Used"), nil))
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, monitorsURL, futureMonitor("quality", eval("used", "Used", nil)), nil))
	assert.Equal(t, http.StatusConflict, w.call(t, orgA, admin, http.MethodDelete, "/observability/evaluators/used", nil, nil))
	strict := map[string]any{"configSchema": []map[string]any{{"key": "strictness", "type": "string", "description": "", "required": true}}}
	assert.Equal(t, http.StatusConflict, w.call(t, orgA, admin, http.MethodPut, "/observability/evaluators/used", strict, nil), "its settings can't change")
	assert.Equal(t, http.StatusOK, w.call(t, orgA, admin, http.MethodPut, "/observability/evaluators/used",
		map[string]any{"description": "Still used", "configSchema": []any{}}, nil), "other fields, with the same settings, can")
	require.Equal(t, http.StatusNoContent, w.call(t, orgA, admin, http.MethodDelete, monitorURL("quality", ""), nil, nil))
	assert.Equal(t, http.StatusOK, w.call(t, orgA, admin, http.MethodPut, "/observability/evaluators/used", strict, nil), "unused, its settings can change")
	assert.Equal(t, http.StatusNoContent, w.call(t, orgA, admin, http.MethodDelete, "/observability/evaluators/used", nil, nil))
	assert.Equal(t, http.StatusNotFound, w.call(t, orgA, admin, http.MethodGet, "/observability/evaluators/used", nil, nil))

	// A monitor saved just before the delete keeps its evaluator.
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, "/observability/evaluators", judgeBody("Used"), nil))
	monitorID, now := uuid.NewString(), dbx.Now()
	raceWrite(t, w.db.Callback().Delete().Before("gorm:delete").Register, evaluatorsTable, execSQL(t,
		[]any{"INSERT INTO " + monitorsTable + " (id, org_id, project_id, agent_id, name, display_name, description, kind, interval_minutes, sampling_ppm, created_by, created_at, updated_at)" +
			" VALUES (?, ?, 'p', ?, 'late', 'Late', '', 'future', 60, 1000000, 'u', ?, ?)", monitorID, orgA, agent1, now, now},
		[]any{"INSERT INTO " + monitorEvaluatorsTable + " (org_id, monitor_id, sort_order, identifier, display_name, config) VALUES (?, ?, 0, 'used', 'Used', '{}')", orgA, monitorID},
	))
	assert.Equal(t, http.StatusConflict, w.call(t, orgA, admin, http.MethodDelete, "/observability/evaluators/used", nil, nil))
	assert.Equal(t, http.StatusOK, w.call(t, orgA, admin, http.MethodGet, "/observability/evaluators/used", nil, nil))
}

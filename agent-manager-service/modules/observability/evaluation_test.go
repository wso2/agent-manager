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
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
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
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// twoOrgCore holds project "shop" with agent "bot" in orgA and in orgB, with different IDs.
type twoOrgCore struct {
	modkit.CoreAPI
	mu sync.Mutex
	// ensured are the organizations EnsureOrg was called for; gone is an agent LockAgent no longer finds.
	ensured []string
	gone    string
}

var botIDs = map[string]string{orgA: agent1, orgB: agent2}

func (*twoOrgCore) GetProjectByName(_ context.Context, orgID, name string) (modkit.Project, error) {
	if _, ok := botIDs[orgID]; !ok || name != "shop" {
		return modkit.Project{}, modkit.ErrNotFound
	}
	return modkit.Project{ID: "p-" + orgID, OrgID: orgID, Name: name}, nil
}

func (*twoOrgCore) GetAgentByName(_ context.Context, orgID, project, name string) (modkit.Agent, error) {
	id, ok := botIDs[orgID]
	if !ok || project != "shop" || name != "bot" {
		return modkit.Agent{}, modkit.ErrNotFound
	}
	return modkit.Agent{ID: id, OrgID: orgID, ProjectID: "p-" + orgID, Name: name}, nil
}

func (c *twoOrgCore) EnsureOrg(_ context.Context, orgID string) (modkit.Org, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ensured = append(c.ensured, orgID)
	return modkit.Org{ID: orgID}, nil
}

func (c *twoOrgCore) LockAgent(_ context.Context, _ *gorm.DB, orgID, agentID string) (modkit.Agent, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if botIDs[orgID] != agentID || c.gone == agentID {
		return modkit.Agent{}, modkit.ErrNotFound
	}
	return modkit.Agent{ID: agentID, OrgID: orgID, ProjectID: "p-" + orgID, Name: "bot"}, nil
}

// grantsKey carries the test caller's permissions, by short name.
type grantsKey struct{}

// testRuntime mounts the routes on a mux, refusing a caller without the route's permission as the host does.
type testRuntime struct {
	modkit.Runtime
	db      *gorm.DB
	mux     *http.ServeMux
	core    *twoOrgCore
	secrets *memSecrets
	logs    *syncBuffer
	// notifier is the core's notifications/v1, when a test sets it.
	notifier *fakeNotifier
}

func (rt *testRuntime) DB() *gorm.DB            { return rt.db }
func (rt *testRuntime) Core() modkit.CoreAPI    { return rt.core }
func (rt *testRuntime) Logger() *slog.Logger    { return slog.New(slog.NewTextHandler(rt.logs, nil)) }
func (rt *testRuntime) Secrets() modkit.Secrets { return rt.secrets }

// memSecrets is the module's secret store in memory; Put stores only a value Prepare staged, fail fails every call,
// and Get gives no secret of the organization unreadable names.
type memSecrets struct {
	mu         sync.Mutex
	m          map[string]string
	staged     map[string]string
	fail       error
	unreadable string
}

func (s *memSecrets) Prepare(ctx context.Context, orgID, path, value string) (context.Context, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail != nil {
		return ctx, s.fail
	}
	s.staged[orgID+"/"+path] = value
	return ctx, nil
}

func (s *memSecrets) Put(_ context.Context, orgID, path, value string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail != nil {
		return s.fail
	}
	if s.staged[orgID+"/"+path] != value {
		return errors.New("the value was not staged")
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
	if orgID == s.unreadable {
		return "", errors.New("the secret is not readable")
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
	core    *twoOrgCore
	secrets *memSecrets
	logs    *syncBuffer
	// copy is what tells the plane of each change; its hub sends nothing until a test serves it.
	copy settingsCopy
}

func newEvalWorld(t *testing.T) evalWorld {
	t.Helper()
	rt := &testRuntime{
		db: queueDB(t), mux: http.NewServeMux(), core: &twoOrgCore{},
		secrets: &memSecrets{m: map[string]string{}, staged: map[string]string{}}, logs: &syncBuffer{},
	}
	copy := settingsCopy{db: rt.DB, secrets: rt.Secrets, hub: newHub(rt.DB, rt.Logger(), nil)}
	evaluationRoutes(rt, copy)
	return evalWorld{db: rt.db, mux: rt.mux, rt: rt, core: rt.core, secrets: rt.secrets, logs: rt.logs, copy: copy}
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

// evaluatorDoc is an Evaluator document named name with spec.
func evaluatorDoc(name string, spec map[string]any) map[string]any {
	return map[string]any{"apiVersion": apiVersion, "kind": kindEvaluator, "metadata": map[string]any{"name": name}, "spec": spec}
}

// monitorDoc is a Monitor document named name with spec, of the agent bot in the project shop.
func monitorDoc(name string, spec map[string]any) map[string]any {
	annotations := map[string]string{modkit.AnnotationProjectID: "shop", modkit.AnnotationAgent: "bot"}
	return map[string]any{"apiVersion": apiVersion, "kind": kindMonitor, "metadata": map[string]any{"name": name, "annotations": annotations}, "spec": spec}
}

// judgeBody is an LLM judge named after its display name.
func judgeBody(name string) map[string]any {
	return evaluatorDoc(strings.ToLower(strings.ReplaceAll(name, " ", "-")),
		map[string]any{"displayName": name, "type": "llm_judge", "level": "trace", "source": judgeSource})
}

func futureMonitor(name string, evals ...map[string]any) map[string]any {
	return monitorDoc(name, map[string]any{"displayName": name, "type": "future", "evaluators": evals})
}

// put changes the document at target as a client does: it reads it, lays change over its spec and puts it back.
func (w evalWorld) put(t *testing.T, org string, perms map[string]bool, target string, change map[string]any, out any) int {
	t.Helper()
	var doc map[string]any
	require.Equal(t, http.StatusOK, w.call(t, org, perms, http.MethodGet, target, nil, &doc))
	delete(doc, "status")
	for k, v := range change {
		doc = with(doc, k, v)
	}
	return w.call(t, org, perms, http.MethodPut, target, doc, out)
}

func eval(identifier, displayName string, config map[string]any) map[string]any {
	return map[string]any{"identifier": identifier, "displayName": displayName, "config": config}
}

func TestEvaluatorListHasBuiltInAndCustom(t *testing.T) {
	w := newEvalWorld(t)
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, "/observability/evaluators", judgeBody("Polite Reply"), nil))

	var all EvaluatorListResponse
	require.Equal(t, http.StatusOK, w.call(t, orgA, dev, http.MethodGet, "/observability/evaluators?limit=100", nil, &all))
	assert.Equal(t, len(catalog.All())+1, all.Pagination.Total)
	assert.Equal(t, len(all.List), all.Count)
	first := all.List[0]
	assert.Equal(t, apiVersion, first.APIVersion)
	assert.Equal(t, kindEvaluator, first.Kind)
	assert.Equal(t, "polite-reply", first.Metadata.Name, "custom evaluators come first")
	assert.Empty(t, first.Metadata.Annotations, "an evaluator belongs to the organization")
	assert.False(t, first.Status.Builtin)
	assert.Equal(t, "custom_llm_judge", first.Status.Provider)
	assert.Equal(t, "model", (*first.Spec.ConfigSchema)[0].Key, "a judge takes the settings every judge takes")
	assert.False(t, (*first.Spec.ConfigSchema)[0].Required, "a judge's model may be left empty")
	for _, b := range catalog.All() {
		for _, p := range b.ConfigSchema {
			assert.False(t, p.Key == "model" && p.Required, "built-in judge %s: model may be left empty", b.Identifier)
		}
	}
	assert.True(t, all.List[1].Status.Builtin)

	var page EvaluatorListResponse
	require.Equal(t, http.StatusOK, w.call(t, orgA, dev, http.MethodGet, "/observability/evaluators", nil, &page))
	assert.Len(t, page.List, len(catalog.All())+1)
	assert.Equal(t, len(catalog.All())+1, page.Count)
	assert.Equal(t, Pagination{Limit: 50, Offset: 0, Total: len(catalog.All()) + 1}, page.Pagination)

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
		assert.Equal(t, want, len(got.List), query)
		assert.Equal(t, want, got.Count, query)
	}
	for _, query := range []string{"source=mine", "limit=0", "limit=101", "offset=-1"} {
		assert.Equal(t, http.StatusBadRequest, w.call(t, orgA, dev, http.MethodGet, "/observability/evaluators?"+query, nil, nil), query)
	}

	var one EvaluatorDocument
	require.Equal(t, http.StatusOK, w.call(t, orgA, dev, http.MethodGet, "/observability/evaluators/accuracy", nil, &one))
	assert.True(t, one.Status.Builtin)
	assert.Equal(t, "accuracy", one.Metadata.Name)
	assert.Equal(t, http.StatusOK, w.call(t, orgA, dev, http.MethodGet, "/observability/evaluators/polite-reply", nil, nil))
	assert.Equal(t, http.StatusNotFound, w.call(t, orgA, dev, http.MethodGet, "/observability/evaluators/nosuch", nil, nil))
}

// TestCodeEvaluatorNeedsWriteCode: without evaluator:write_code a caller can write a judge but not a code evaluator.
func TestCodeEvaluatorNeedsWriteCode(t *testing.T) {
	w := newEvalWorld(t)
	code := evaluatorDoc("short-answer", map[string]any{"displayName": "Short", "type": "code", "level": "trace", "source": codeSource})

	assert.Equal(t, http.StatusForbidden, w.call(t, orgA, lead, http.MethodPost, "/observability/evaluators", code, nil))
	assert.Equal(t, http.StatusNotFound, w.call(t, orgA, admin, http.MethodGet, "/observability/evaluators/short-answer", nil, nil), "nothing was saved")
	assert.Equal(t, http.StatusCreated, w.call(t, orgA, lead, http.MethodPost, "/observability/evaluators", judgeBody("Kind"), nil))
	assert.Equal(t, http.StatusOK, w.put(t, orgA, lead, "/observability/evaluators/kind", map[string]any{"source": "Is it kind? {trace.output}"}, nil))

	assert.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, "/observability/evaluators", code, nil))
	assert.Equal(t, http.StatusForbidden, w.put(t, orgA, lead, "/observability/evaluators/short-answer", map[string]any{"source": "def evaluate(t):\n    return 0"}, nil))
	var got EvaluatorDocument
	require.Equal(t, http.StatusOK, w.call(t, orgA, admin, http.MethodGet, "/observability/evaluators/short-answer", nil, &got))
	assert.Equal(t, codeSource, got.Spec.Source, "the refused change was not saved")
	assert.Equal(t, http.StatusOK, w.put(t, orgA, admin, "/observability/evaluators/short-answer", map[string]any{"displayName": "Shorter"}, &got))
	assert.Equal(t, "Shorter", got.Spec.DisplayName)

	require.True(t, lead[PermEvaluatorDelete])
	assert.Equal(t, http.StatusForbidden, w.call(t, orgA, lead, http.MethodDelete, "/observability/evaluators/short-answer", nil, nil))
	assert.Equal(t, http.StatusOK, w.call(t, orgA, admin, http.MethodGet, "/observability/evaluators/short-answer", nil, nil), "the refused delete kept it")
	assert.Equal(t, http.StatusNoContent, w.call(t, orgA, lead, http.MethodDelete, "/observability/evaluators/kind", nil, nil))
	assert.Equal(t, http.StatusNoContent, w.call(t, orgA, admin, http.MethodDelete, "/observability/evaluators/short-answer", nil, nil))
}

func TestCustomEvaluatorChecks(t *testing.T) {
	w := newEvalWorld(t)
	checked := func(name string, changes map[string]any) map[string]any {
		b := judgeBody("Checked")
		b["metadata"] = map[string]any{"name": name}
		for k, v := range changes {
			b = with(b, k, v)
		}
		return b
	}
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, "/observability/evaluators", checked("checked", nil), nil))
	assert.Equal(t, http.StatusConflict, w.call(t, orgA, admin, http.MethodPost, "/observability/evaluators", checked("checked", nil), nil), "the same identifier twice")
	assert.Equal(t, http.StatusConflict, w.call(t, orgA, admin, http.MethodPost, "/observability/evaluators", judgeBody("Accuracy"), nil), "a built-in's identifier")
	var builtin map[string]any
	require.Equal(t, http.StatusOK, w.call(t, orgA, admin, http.MethodGet, "/observability/evaluators/accuracy", nil, &builtin))
	assert.Equal(t, http.StatusConflict, w.call(t, orgA, admin, http.MethodPut, "/observability/evaluators/accuracy", with(builtin, "displayName", "x"), nil), "a built-in can't be changed")
	assert.Equal(t, http.StatusConflict, w.call(t, orgA, admin, http.MethodDelete, "/observability/evaluators/accuracy", nil, nil))

	bad := map[string]map[string]any{
		"source too large":     {"source": strings.Repeat("x", maxEvaluatorSource+1)},
		"empty source":         {"source": "  "},
		"identifier not slug":  {},
		"no display name":      {"displayName": ""},
		"unknown type":         {"type": "wasm"},
		"unknown level":        {"level": "span"},
		"enum with no values":  {"configSchema": []map[string]any{{"key": "mode", "type": "enum", "description": "", "required": false}}},
		"min above max":        {"configSchema": []map[string]any{{"key": "n", "type": "integer", "description": "", "required": false, "min": 5, "max": 1}}},
		"key not identifier":   {"configSchema": []map[string]any{{"key": "a-b", "type": "string", "description": "", "required": false}}},
		"default of bad type":  {"configSchema": []map[string]any{{"key": "n", "type": "integer", "description": "", "required": false, "default": "five"}}},
		"setting type unknown": {"configSchema": []map[string]any{{"key": "n", "type": "date", "description": "", "required": false}}},
		"setting declared 2x":  {"configSchema": []map[string]any{{"key": "n", "type": "string", "description": "", "required": false}, {"key": "n", "type": "string", "description": "", "required": false}}},
		"fractional bound":     {"configSchema": []map[string]any{{"key": "n", "type": "integer", "description": "", "required": false, "min": 0.5}}},
		"long description":     {"description": strings.Repeat("x", 513)},
		"too many tags":        {"tags": slices.Repeat([]string{"t"}, maxTags+1)},
		"empty tag":            {"tags": []string{""}},
	}
	for name, change := range bad {
		id := "bad-" + strings.ReplaceAll(name, " ", "-")
		if name == "identifier not slug" {
			id = "Not_A_Slug"
		}
		assert.Equal(t, http.StatusBadRequest, w.call(t, orgA, admin, http.MethodPost, "/observability/evaluators", checked(id, change), nil), name)
	}
	assert.Equal(t, http.StatusBadRequest, w.call(t, orgA, admin, http.MethodPost, "/observability/evaluators", checked("", nil), nil), "no metadata.name")
	assert.Equal(t, http.StatusRequestEntityTooLarge, w.call(t, orgA, admin, http.MethodPost, "/observability/evaluators",
		checked("huge", map[string]any{"description": strings.Repeat("x", maxEvaluationBody)}), nil))
	assert.Equal(t, http.StatusBadRequest, w.call(t, orgA, admin, http.MethodPost, "/observability/evaluators", "not json", nil))
}

// TestEvaluatorsAreOrgScoped: another organization can't see, change, delete or name a custom evaluator.
func TestEvaluatorsAreOrgScoped(t *testing.T) {
	w := newEvalWorld(t)
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, "/observability/evaluators", judgeBody("Secret Judge"), nil))

	assert.Equal(t, http.StatusNotFound, w.call(t, orgB, admin, http.MethodGet, "/observability/evaluators/secret-judge", nil, nil))
	assert.Equal(t, http.StatusNotFound, w.call(t, orgB, admin, http.MethodPut, "/observability/evaluators/secret-judge", with(judgeBody("Secret Judge"), "source", "stolen"), nil))
	assert.Equal(t, http.StatusNotFound, w.call(t, orgB, admin, http.MethodDelete, "/observability/evaluators/secret-judge", nil, nil))
	var list EvaluatorListResponse
	require.Equal(t, http.StatusOK, w.call(t, orgB, admin, http.MethodGet, "/observability/evaluators?source=custom", nil, &list))
	assert.Empty(t, list.List)
	assert.Zero(t, list.Count)
	assert.Equal(t, http.StatusBadRequest, w.call(t, orgB, admin, http.MethodPost, monitorsURL,
		futureMonitor("borrow", eval("secret-judge", "Borrowed", nil)), nil), "orgB can't name orgA's evaluator")

	// orgB may make its own with the same identifier.
	assert.Equal(t, http.StatusCreated, w.call(t, orgB, admin, http.MethodPost, "/observability/evaluators", judgeBody("Secret Judge"), nil))
	var got EvaluatorDocument
	require.Equal(t, http.StatusOK, w.call(t, orgA, admin, http.MethodGet, "/observability/evaluators/secret-judge", nil, &got))
	assert.Equal(t, judgeSource, got.Spec.Source)
}

// TestMonitorChecksItsEvaluators: a missing evaluator or settings off its schema are refused; missing settings get defaults.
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
	assert.Equal(t, http.StatusBadRequest, w.call(t, orgA, admin, http.MethodPost, monitorsURL,
		futureMonitor("m", eval("accuracy", "Same", nil), eval("clarity", "Same ", nil)), nil), "display names that differ by a trailing space")
	assert.Equal(t, http.StatusBadRequest, w.call(t, orgA, admin, http.MethodPost, monitorsURL, futureMonitor("m"), nil), "no evaluators")

	var m MonitorDocument
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, monitorsURL, futureMonitor("quality",
		eval("length_compliance", "Length", map[string]any{"max_length": 500}),
		eval("strict", "Strict", map[string]any{"strictness": "high"}),
		eval("accuracy", "Accuracy", nil)), &m))
	require.Len(t, m.Spec.Evaluators, 3)
	assert.Equal(t, 500.0, m.Spec.Evaluators[0].Config["max_length"])
	assert.Contains(t, m.Spec.Evaluators[0].Config, "min_length", "a default fills an unset setting")
	assert.Equal(t, "", m.Spec.Evaluators[2].Config["model"], "an unset model is empty: the judge connection's model")
	assert.Equal(t, 1024.0, m.Spec.Evaluators[2].Config["max_tokens"])

	var count int64
	require.NoError(t, w.db.Table(monitorsTable).Count(&count).Error)
	assert.Equal(t, int64(1), count, "no refused monitor was saved")
}

// with sets key in doc's spec.
func with(doc map[string]any, key string, value any) map[string]any {
	doc["spec"].(map[string]any)[key] = value
	return doc
}

// TestMonitorCopyIsAtMostOneMebibyte: a monitor whose copy for observability-controller is over 1 MiB once each evaluator's
// settings are filled in is refused, when it is made and when it is changed, and nothing of it is kept.
func TestMonitorCopyIsAtMostOneMebibyte(t *testing.T) {
	w := newEvalWorld(t)
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, "/observability/evaluators", with(judgeBody("Big"), "configSchema",
		[]map[string]any{{"key": "rubric", "type": "string", "description": "", "required": false, "default": strings.Repeat("a", 25<<10)}}), nil))
	evals := make([]map[string]any, maxMonitorEvaluators)
	for i := range evals {
		evals[i] = eval("big", fmt.Sprintf("Big %d", i), nil)
	}

	rec := w.raw(t, orgA, admin, http.MethodPost, monitorsURL, futureMonitor("huge", evals...))
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Contains(t, rec.Body.String(), "at most 1 MiB with each evaluator's settings filled in")
	assert.Equal(t, http.StatusNotFound, w.call(t, orgA, dev, http.MethodGet, monitorURL("huge", ""), nil, nil), "the transaction was rolled back")

	var m MonitorDocument
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, monitorsURL, futureMonitor("quality", evals[:2]...), &m), "a normal monitor")
	assert.Equal(t, http.StatusBadRequest, w.put(t, orgA, admin, monitorURL("quality", ""), map[string]any{"evaluators": evals}, nil))
	require.Equal(t, http.StatusOK, w.call(t, orgA, dev, http.MethodGet, monitorURL("quality", ""), nil, &m))
	assert.Len(t, m.Spec.Evaluators, 2, "the refused change kept nothing")
}

func TestMonitorLifecycle(t *testing.T) {
	w := newEvalWorld(t)
	acc := eval("accuracy", "Accuracy", nil)
	var m MonitorDocument
	require.Equal(t, http.StatusCreated, w.call(t, orgA, dev, http.MethodPost, monitorsURL, futureMonitor("quality", acc), &m))
	assert.Equal(t, apiVersion, m.APIVersion)
	assert.Equal(t, kindMonitor, m.Kind)
	assert.Equal(t, "quality", m.Metadata.Name)
	assert.NotEmpty(t, m.Metadata.UID)
	assert.NotNil(t, m.Metadata.CreationTimestamp)
	assert.Equal(t, map[string]string{modkit.AnnotationProjectID: "shop", modkit.AnnotationAgent: "bot"}, m.Metadata.Annotations)
	assert.Equal(t, "Active", m.Status.State)
	assert.Equal(t, 60, *m.Spec.IntervalMinutes)
	assert.Equal(t, agent1, m.Status.AgentID)
	assert.Equal(t, 1.0, *m.Spec.SamplingRate)
	assert.Equal(t, http.StatusConflict, w.call(t, orgA, dev, http.MethodPost, monitorsURL, futureMonitor("quality", acc), nil))

	var list MonitorListResponse
	require.Equal(t, http.StatusOK, w.call(t, orgA, dev, http.MethodGet, monitorsURL, nil, &list))
	assert.Equal(t, 1, list.Count)
	assert.Equal(t, Pagination{Limit: 50, Offset: 0, Total: 1}, list.Pagination)
	assert.Equal(t, "quality", list.List[0].Metadata.Name)

	require.Equal(t, http.StatusOK, w.put(t, orgA, dev, monitorURL("quality", ""),
		map[string]any{"displayName": "Quality", "intervalMinutes": 15, "samplingRate": 0.25}, &m))
	assert.Equal(t, "Quality", m.Spec.DisplayName)
	assert.Equal(t, 15, *m.Spec.IntervalMinutes)
	assert.Equal(t, 0.25, *m.Spec.SamplingRate)
	assert.Equal(t, http.StatusBadRequest, w.put(t, orgA, dev, monitorURL("quality", ""), map[string]any{"intervalMinutes": 1}, nil))
	assert.Equal(t, http.StatusBadRequest, w.put(t, orgA, dev, monitorURL("quality", ""), map[string]any{"samplingRate": 0}, nil))

	require.Equal(t, http.StatusOK, w.call(t, orgA, dev, http.MethodPost, monitorURL("quality", "/stop"), nil, &m))
	assert.Equal(t, "Suspended", m.Status.State)
	assert.Equal(t, http.StatusConflict, w.call(t, orgA, dev, http.MethodPost, monitorURL("quality", "/stop"), nil, nil))
	require.Equal(t, http.StatusOK, w.call(t, orgA, dev, http.MethodPost, monitorURL("quality", "/start"), nil, &m))
	assert.Equal(t, "Active", m.Status.State)
	assert.Equal(t, http.StatusConflict, w.call(t, orgA, dev, http.MethodPost, monitorURL("quality", "/start"), nil, nil))

	now := time.Now().UTC()
	past := monitorDoc("last-week", map[string]any{
		"displayName": "Last week", "type": "past", "evaluators": []any{acc},
		"traceStart": now.Add(-7 * 24 * time.Hour), "traceEnd": now.Add(-time.Hour),
	})
	require.Equal(t, http.StatusCreated, w.call(t, orgA, dev, http.MethodPost, monitorsURL, past, &m))
	assert.Equal(t, "Active", m.Status.State)
	assert.Nil(t, m.Spec.IntervalMinutes)
	assert.Equal(t, http.StatusBadRequest, w.call(t, orgA, dev, http.MethodPost, monitorURL("last-week", "/start"), nil, nil))
	for name, window := range map[string][2]time.Time{
		"end before start":   {now.Add(-time.Hour), now.Add(-2 * time.Hour)},
		"end in the future":  {now.Add(-time.Hour), now.Add(time.Hour)},
		"start over 30 days": {now.Add(-31 * 24 * time.Hour), now.Add(-time.Hour)},
		"start equal to end": {now.Add(-time.Hour), now.Add(-time.Hour)},
	} {
		body := monitorDoc("bad-window", map[string]any{
			"displayName": "w", "type": "past", "evaluators": []any{acc}, "traceStart": window[0], "traceEnd": window[1],
		})
		assert.Equal(t, http.StatusBadRequest, w.call(t, orgA, dev, http.MethodPost, monitorsURL, body, nil), name)
	}
	for name, change := range map[string][2]any{
		"no display name":      {"displayName", ""},
		"long description":     {"description", strings.Repeat("x", 513)},
		"unknown type":         {"type", "sometimes"},
		"sampling rate over 1": {"samplingRate", 1.5},
	} {
		body := with(futureMonitor("checked", acc), change[0].(string), change[1])
		assert.Equal(t, http.StatusBadRequest, w.call(t, orgA, dev, http.MethodPost, monitorsURL, body, nil), name)
	}
	assert.Equal(t, http.StatusBadRequest, w.call(t, orgA, dev, http.MethodPost, monitorsURL, futureMonitor("Bad_Name", acc), nil), "name not a DNS label")

	assert.Equal(t, http.StatusNoContent, w.call(t, orgA, dev, http.MethodDelete, monitorURL("quality", ""), nil, nil))
	assert.Equal(t, http.StatusNotFound, w.call(t, orgA, dev, http.MethodGet, monitorURL("quality", ""), nil, nil))
}

// raceWrite calls race once inside the next write to table, as a request that commits just before it.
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
	return execSQL(t, []any{"UPDATE " + monitorsTable + " SET started = ? WHERE id = ?", false, id})
}

// TestMonitorChangeKeepsAStop: a PUT racing a stop leaves the monitor stopped.
func TestMonitorChangeKeepsAStop(t *testing.T) {
	w := newEvalWorld(t)
	var m MonitorDocument
	require.Equal(t, http.StatusCreated, w.call(t, orgA, dev, http.MethodPost, monitorsURL, futureMonitor("quality", eval("accuracy", "Accuracy", nil)), &m))
	require.Equal(t, "Active", m.Status.State)

	raceWrite(t, w.db.Callback().Update().Before("gorm:update").Register, monitorsTable, stopMonitor(t, m.Metadata.UID))
	change := with(with(futureMonitor("quality", eval("accuracy", "Accuracy", nil)), "displayName", "Q"), "intervalMinutes", 15)
	require.Equal(t, http.StatusOK, w.call(t, orgA, dev, http.MethodPut, monitorURL("quality", ""), change, &m))
	assert.Equal(t, "Suspended", m.Status.State, "the change did not undo the stop")
	assert.Equal(t, 15, *m.Spec.IntervalMinutes)
	assert.Equal(t, "Q", m.Spec.DisplayName)
}

// monitorState is a monitor's row and its evaluators' rows, as stored.
func monitorState(t *testing.T, db *gorm.DB, id string) (monitorRow, []monitorEvaluatorRow) {
	t.Helper()
	var row monitorRow
	require.NoError(t, db.Where("id = ?", id).Take(&row).Error)
	var evals []monitorEvaluatorRow
	require.NoError(t, db.Where("monitor_id = ?", id).Order("sort_order").Find(&evals).Error)
	return row, evals
}

// TestStartAndStopChangeOnlyTheStoredState: stop and start write only the monitor's started flag and change time, and one message for the plane.
func TestStartAndStopChangeOnlyTheStoredState(t *testing.T) {
	w := newEvalWorld(t)
	var m, other MonitorDocument
	body := futureMonitor("quality", eval("accuracy", "Accuracy", nil), eval("clarity", "Clarity", map[string]any{"temperature": 0.5}))
	require.Equal(t, http.StatusCreated, w.call(t, orgA, dev, http.MethodPost, monitorsURL, body, &m))
	require.Equal(t, http.StatusCreated, w.call(t, orgA, dev, http.MethodPost, monitorsURL, futureMonitor("other", eval("accuracy", "Accuracy", nil)), &other))
	before, evalsBefore := monitorState(t, w.db, m.Metadata.UID)
	otherBefore, _ := monitorState(t, w.db, other.Metadata.UID)
	require.True(t, before.Started, "a new monitor is started")
	tables := func() []string {
		var names []string
		require.NoError(t, w.db.Raw("SELECT name FROM sqlite_master WHERE type = 'table' ORDER BY name").Scan(&names).Error)
		return names
	}
	counts := func() map[string]int64 {
		out := map[string]int64{}
		for _, table := range tables() {
			var n int64
			require.NoError(t, w.db.Table(table).Count(&n).Error)
			out[table] = n
		}
		return out
	}
	rows := counts()

	for _, step := range []struct {
		path    string
		started bool
	}{{"/stop", false}, {"/start", true}} {
		require.Equal(t, http.StatusOK, w.call(t, orgA, dev, http.MethodPost, monitorURL("quality", step.path), nil, nil), step.path)
		after, evalsAfter := monitorState(t, w.db, m.Metadata.UID)
		assert.Equal(t, step.started, after.Started, step.path)
		assert.False(t, after.UpdatedAt.Before(before.UpdatedAt), step.path)
		after.Started, after.UpdatedAt = before.Started, before.UpdatedAt
		assert.Equal(t, before, after, "%s changed another column", step.path)
		assert.Equal(t, evalsBefore, evalsAfter, "%s changed the evaluators", step.path)
		otherAfter, _ := monitorState(t, w.db, other.Metadata.UID)
		assert.Equal(t, otherBefore, otherAfter, "%s changed another monitor", step.path)
		rows[planeMessage{}.TableName()]++
		assert.Equal(t, rows, counts(), "%s added or removed a row besides its message for the plane", step.path)
	}
}

// TestRerunAsksThePlane: a rerun queues one run.rerun message for the organization's plane and answers 202 with no
// body; it needs monitor:execute, a run's ID and a monitor of the caller's organization.
func TestRerunAsksThePlane(t *testing.T) {
	w := newEvalWorld(t)
	var m MonitorDocument
	require.Equal(t, http.StatusCreated, w.call(t, orgA, dev, http.MethodPost, monitorsURL, futureMonitor("quality", eval("accuracy", "Accuracy", nil)), &m))
	run := uuid.NewString()
	rerun := func(monitor, runID string) string { return monitorURL(monitor, "/runs/"+runID+"/rerun") }
	reruns := func() []planeMessage {
		var rows []planeMessage
		require.NoError(t, w.db.Where("kind = ?", obsproto.KindRunRerun).Find(&rows).Error)
		return rows
	}
	noExecute := grants(slices.DeleteFunc(slices.Clone(evaluationGrants["Developer"]), func(p string) bool { return p == PermMonitorExecute })...)

	assert.Equal(t, http.StatusForbidden, w.call(t, orgA, noExecute, http.MethodPost, rerun("quality", run), nil, nil))
	assert.Equal(t, http.StatusBadRequest, w.call(t, orgA, dev, http.MethodPost, rerun("quality", "latest"), nil, nil))
	assert.Equal(t, http.StatusNotFound, w.call(t, orgA, dev, http.MethodPost, rerun("nosuch", run), nil, nil))
	assert.Equal(t, http.StatusNotFound, w.call(t, orgB, admin, http.MethodPost, rerun("quality", run), nil, nil), "another organization's monitor")
	assert.Empty(t, reruns())

	rec := w.raw(t, orgA, dev, http.MethodPost, rerun("quality", run), nil)
	require.Equal(t, http.StatusAccepted, rec.Code, rec.Body.String())
	assert.Empty(t, rec.Body.String())
	sent := reruns()
	require.Len(t, sent, 1)
	assert.Equal(t, obsproto.SharedPlane, sent[0].PlaneID)
	var body obsproto.RunRerun
	require.NoError(t, json.Unmarshal([]byte(sent[0].Body), &body))
	assert.Equal(t, obsproto.RunRerun{OrgID: orgA, MonitorID: m.Metadata.UID, RunID: run}, body)
}

// TestPastMonitorChange: a past monitor's change never starts or stops it, and its window is checked only when it changes.
func TestPastMonitorChange(t *testing.T) {
	w := newEvalWorld(t)
	now := time.Now().UTC().Truncate(time.Second)
	start, end := now.Add(-7*24*time.Hour), now.Add(-time.Hour)
	acc := eval("accuracy", "Accuracy", nil)
	var m MonitorDocument
	require.Equal(t, http.StatusCreated, w.call(t, orgA, dev, http.MethodPost, monitorsURL, monitorDoc("last-week", map[string]any{
		"displayName": "Last week", "type": "past", "evaluators": []any{acc}, "traceStart": start, "traceEnd": end,
	}), &m))
	id := m.Metadata.UID
	patch := func(body map[string]any) int {
		return w.put(t, orgA, dev, monitorURL("last-week", ""), body, &m)
	}
	for _, change := range []struct {
		name string
		body map[string]any
	}{
		{"display name", map[string]any{"displayName": "Week"}},
		{"description", map[string]any{"description": "The week before"}},
		{"unchanged form", map[string]any{"displayName": "Week", "evaluators": []any{acc}, "traceStart": start, "traceEnd": end, "samplingRate": 1}},
		{"sampling rate", map[string]any{"samplingRate": 0.5}},
		{"another evaluator", map[string]any{"evaluators": []any{acc, eval("clarity", "Clarity", nil)}}},
		{"a setting", map[string]any{"evaluators": []any{acc, eval("clarity", "Clarity", map[string]any{"temperature": 0.5})}}},
		{"window", map[string]any{"traceEnd": end.Add(-time.Minute)}},
	} {
		require.Equal(t, http.StatusOK, patch(change.body), change.name)
		assert.Equal(t, "Active", m.Status.State, change.name)
		row, _ := monitorState(t, w.db, id)
		assert.True(t, row.Started, change.name)
	}
	assert.Equal(t, "The week before", *m.Spec.Description)
	assert.Equal(t, 0.5, *m.Spec.SamplingRate)
	require.Len(t, m.Spec.Evaluators, 2)
	assert.Equal(t, 0.5, m.Spec.Evaluators[1].Config["temperature"])
	assert.True(t, m.Spec.TraceEnd.Equal(end.Add(-time.Minute)), m.Spec.TraceEnd)
	assert.Equal(t, http.StatusBadRequest, patch(map[string]any{"traceStart": start, "traceEnd": start.Add(400 * time.Nanosecond)}), "a window under a microsecond")
	assert.Equal(t, http.StatusBadRequest, patch(map[string]any{"evaluators": []any{eval("no-such-evaluator", "X", nil)}}))
	_, evals := monitorState(t, w.db, id)
	assert.Len(t, evals, 2, "a refused change keeps the evaluators")

	// A monitor made 40 days ago keeps its window.
	oldStart, oldEnd := now.Add(-40*24*time.Hour), now.Add(-39*24*time.Hour)
	require.NoError(t, w.db.Model(&monitorRow{}).Where("id = ?", id).Updates(map[string]any{"trace_start": oldStart, "trace_end": oldEnd}).Error)
	assert.Equal(t, http.StatusOK, patch(map[string]any{"samplingRate": 0.75}), "the old window isn't checked again")
	assert.Equal(t, http.StatusOK, patch(map[string]any{"traceStart": oldStart, "traceEnd": oldEnd}), "nor when it's sent back unchanged")
	assert.Equal(t, http.StatusOK, patch(map[string]any{"traceStart": oldStart.Add(300 * time.Nanosecond), "traceEnd": oldEnd.Add(300 * time.Nanosecond)}), "nor with digits under a microsecond")
	assert.Equal(t, http.StatusBadRequest, patch(map[string]any{"traceEnd": oldEnd.Add(-time.Minute)}), "a changed window is checked")
}

// TestPastWindowChangesAtOnce: two changes at once, each naming one end, never save a window that ends before it starts.
func TestPastWindowChangesAtOnce(t *testing.T) {
	w := newEvalWorld(t)
	now := time.Now().UTC().Truncate(time.Second)
	start, end := now.Add(-4*time.Hour), now.Add(-time.Hour)
	var m MonitorDocument
	window := func(end string, at time.Time) map[string]any {
		return monitorDoc("window", map[string]any{
			"displayName": "Window", "type": "past", "evaluators": []any{eval("accuracy", "Accuracy", nil)}, end: at,
		})
	}
	require.Equal(t, http.StatusCreated, w.call(t, orgA, dev, http.MethodPost, monitorsURL, with(window("traceStart", start), "traceEnd", end), &m))
	// Each fits the saved window; the two together do not.
	changes := []map[string]any{window("traceStart", now.Add(-2*time.Hour)), window("traceEnd", now.Add(-3*time.Hour))}
	for range 10 {
		require.NoError(t, w.db.Model(&monitorRow{}).Where("id = ?", m.Metadata.UID).Updates(map[string]any{"trace_start": start, "trace_end": end}).Error)
		codes := make([]int, len(changes))
		var wg sync.WaitGroup
		for i, body := range changes {
			wg.Go(func() { codes[i] = w.call(t, orgA, dev, http.MethodPut, monitorURL("window", ""), body, nil) })
		}
		wg.Wait()
		assert.ElementsMatch(t, []int{http.StatusOK, http.StatusBadRequest}, codes, "the later change is checked against the earlier one")
		row, _ := monitorState(t, w.db, m.Metadata.UID)
		assert.True(t, row.TraceEnd.After(*row.TraceStart), "the saved window ends after it starts")
	}
}

// TestMonitorsAreOrgScoped: orgB never reaches orgA's monitors, even by the same project and agent names.
func TestMonitorsAreOrgScoped(t *testing.T) {
	w := newEvalWorld(t)
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, monitorsURL, futureMonitor("quality", eval("accuracy", "Accuracy", nil)), nil))

	var list MonitorListResponse
	require.Equal(t, http.StatusOK, w.call(t, orgB, admin, http.MethodGet, monitorsURL, nil, &list))
	assert.Empty(t, list.List)
	for _, req := range []struct{ method, url string }{
		{http.MethodGet, monitorURL("quality", "")},
		{http.MethodPut, monitorURL("quality", "")},
		{http.MethodDelete, monitorURL("quality", "")},
		{http.MethodPost, monitorURL("quality", "/stop")},
		{http.MethodPost, monitorURL("quality", "/start")},
	} {
		assert.Equal(t, http.StatusNotFound, w.call(t, orgB, admin, req.method, req.url, futureMonitor("quality", eval("accuracy", "Accuracy", nil)), nil), req.method+" "+req.url)
	}
	var m MonitorDocument
	require.Equal(t, http.StatusOK, w.call(t, orgA, admin, http.MethodGet, monitorURL("quality", ""), nil, &m))
	assert.Equal(t, "Active", m.Status.State, "orgB's stop did not reach it")

	assert.Equal(t, http.StatusNotFound, w.call(t, orgC, admin, http.MethodGet, monitorsURL, nil, nil), "an organization without the project")
	assert.Equal(t, http.StatusNotFound, w.call(t, orgA, admin, http.MethodGet, "/observability/agents/other/monitors?project=shop", nil, nil))
	assert.Equal(t, http.StatusNotFound, w.call(t, orgA, admin, http.MethodGet, "/observability/agents/bot/monitors?project=other", nil, nil))
	assert.Equal(t, http.StatusBadRequest, w.call(t, orgA, admin, http.MethodGet, "/observability/agents/bot/monitors", nil, nil))
}

// TestMonitorIsNotSavedForADeletedAgent: an agent deleted after its lookup gets no monitor.
func TestMonitorIsNotSavedForADeletedAgent(t *testing.T) {
	w := newEvalWorld(t)
	w.core.gone = agent1
	assert.Equal(t, http.StatusNotFound, w.call(t, orgA, admin, http.MethodPost, monitorsURL, futureMonitor("quality", eval("accuracy", "Accuracy", nil)), nil))
	var n int64
	require.NoError(t, w.db.Table(monitorsTable).Count(&n).Error)
	assert.Zero(t, n)
}

func TestEvaluatorInUseIsKept(t *testing.T) {
	w := newEvalWorld(t)
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, "/observability/evaluators", judgeBody("Used"), nil))
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, monitorsURL, futureMonitor("quality", eval("used", "Used", nil)), nil))
	assert.Equal(t, http.StatusConflict, w.call(t, orgA, admin, http.MethodDelete, "/observability/evaluators/used", nil, nil))
	strict := map[string]any{"configSchema": []map[string]any{{"key": "strictness", "type": "string", "description": "", "required": true}}}
	assert.Equal(t, http.StatusConflict, w.put(t, orgA, admin, "/observability/evaluators/used", strict, nil), "its settings can't change")
	assert.Equal(t, http.StatusOK, w.put(t, orgA, admin, "/observability/evaluators/used",
		map[string]any{"description": "Still used"}, nil), "other fields, with the same settings as read, can")
	require.Equal(t, http.StatusNoContent, w.call(t, orgA, admin, http.MethodDelete, monitorURL("quality", ""), nil, nil))
	assert.Equal(t, http.StatusOK, w.put(t, orgA, admin, "/observability/evaluators/used", strict, nil), "unused, its settings can change")
	assert.Equal(t, http.StatusNoContent, w.call(t, orgA, admin, http.MethodDelete, "/observability/evaluators/used", nil, nil))
	assert.Equal(t, http.StatusNotFound, w.call(t, orgA, admin, http.MethodGet, "/observability/evaluators/used", nil, nil))

	// A monitor saved just before the delete keeps its evaluator.
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, "/observability/evaluators", judgeBody("Used"), nil))
	monitorID, now := uuid.NewString(), dbx.Now()
	raceWrite(t, w.db.Callback().Delete().Before("gorm:delete").Register, evaluatorsTable, execSQL(t,
		[]any{"INSERT INTO " + monitorsTable + " (id, org_id, project_id, agent_id, name, display_name, description, kind, interval_minutes, sampling_ppm, started, alert_channels, created_by, created_at, updated_at)" +
			" VALUES (?, ?, 'p', ?, 'late', 'Late', '', 'future', 60, 1000000, ?, '[]', 'u', ?, ?)", monitorID, orgA, agent1, true, now, now},
		[]any{"INSERT INTO " + monitorEvaluatorsTable + " (org_id, monitor_id, sort_order, name, identifier, display_name, config) VALUES (?, ?, 0, 'used', 'used', 'Used', '{}')", orgA, monitorID},
	))
	assert.Equal(t, http.StatusConflict, w.call(t, orgA, admin, http.MethodDelete, "/observability/evaluators/used", nil, nil))
	assert.Equal(t, http.StatusOK, w.call(t, orgA, admin, http.MethodGet, "/observability/evaluators/used", nil, nil))
}

// TestMonitorNeverNamesADeletedEvaluator: a monitor saved while its evaluator is deleted keeps it or is refused.
func TestMonitorNeverNamesADeletedEvaluator(t *testing.T) {
	w := newEvalWorld(t)
	for round := range 10 {
		name := fmt.Sprintf("m%d", round)
		require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, "/observability/evaluators", judgeBody("Used"), nil))
		var saved, deleted int
		var wg sync.WaitGroup
		wg.Go(func() {
			saved = w.raw(t, orgA, admin, http.MethodPost, monitorsURL, futureMonitor(name, eval("used", "Used", nil))).Code
		})
		wg.Go(func() {
			deleted = w.raw(t, orgA, admin, http.MethodDelete, "/observability/evaluators/used", nil).Code
		})
		wg.Wait()
		if saved == http.StatusCreated {
			require.Equal(t, http.StatusConflict, deleted, "round %d: the monitor keeps its evaluator", round)
			require.Equal(t, http.StatusNoContent, w.call(t, orgA, admin, http.MethodDelete, monitorURL(name, ""), nil, nil))
			require.Equal(t, http.StatusNoContent, w.call(t, orgA, admin, http.MethodDelete, "/observability/evaluators/used", nil, nil))
			continue
		}
		require.Equal(t, http.StatusBadRequest, saved, "round %d", round)
		require.Equal(t, http.StatusNoContent, deleted, "round %d", round)
		var named int64
		require.NoError(t, w.db.Table(monitorEvaluatorsTable).Where("identifier = ?", "used").Count(&named).Error)
		require.Zero(t, named, "round %d: no monitor names the deleted evaluator", round)
	}
}

// TestEvaluatorChangeKeepsWhatItDoesNotName: a PUT racing another change keeps the optional fields it leaves out.
func TestEvaluatorChangeKeepsWhatItDoesNotName(t *testing.T) {
	w := newEvalWorld(t)
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, "/observability/evaluators", judgeBody("Polite"), nil))
	raceWrite(t, w.db.Callback().Update().Before("gorm:update").Register, evaluatorsTable, execSQL(t,
		[]any{"UPDATE " + evaluatorsTable + " SET description = 'Raced' WHERE org_id = ? AND identifier = 'polite'", orgA}))
	var got EvaluatorDocument
	require.Equal(t, http.StatusOK, w.call(t, orgA, admin, http.MethodPut, "/observability/evaluators/polite", with(judgeBody("Polite"), "displayName", "Kind words"), &got))
	assert.Equal(t, "Raced", *got.Spec.Description)
	assert.Equal(t, "Kind words", got.Spec.DisplayName)
}

// TestDocumentsAreChecked: a document of another apiVersion or kind, with annotations naming another project or agent,
// or naming another document or type than the one it changes, is refused with 400, a message and a code.
func TestDocumentsAreChecked(t *testing.T) {
	w := newEvalWorld(t)
	acc := eval("accuracy", "Accuracy", nil)
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, monitorsURL, futureMonitor("quality", acc), nil))
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, "/observability/evaluators", judgeBody("Polite"), nil))
	top := func(doc map[string]any, key string, value any) map[string]any {
		doc[key] = value
		return doc
	}
	annotated := func(doc map[string]any, project, agent string) map[string]any {
		doc["metadata"].(map[string]any)["annotations"] = map[string]string{modkit.AnnotationProjectID: project, modkit.AnnotationAgent: agent}
		return doc
	}
	for _, c := range []struct {
		name, method, target string
		body                 map[string]any
	}{
		{"another apiVersion", http.MethodPost, monitorsURL, top(futureMonitor("m", acc), "apiVersion", "ai-control-plane.choreolabs.com/v2")},
		{"another kind", http.MethodPost, monitorsURL, top(futureMonitor("m", acc), "kind", kindEvaluator)},
		{"another project", http.MethodPost, monitorsURL, annotated(futureMonitor("m", acc), "other", "bot")},
		{"another agent", http.MethodPost, monitorsURL, annotated(futureMonitor("m", acc), "shop", "other")},
		{"another monitor", http.MethodPut, monitorURL("quality", ""), futureMonitor("other", acc)},
		{"another monitor type", http.MethodPut, monitorURL("quality", ""), with(futureMonitor("quality", acc), "type", "past")},
		{"an evaluator with annotations", http.MethodPost, "/observability/evaluators", annotated(judgeBody("Noted"), "shop", "bot")},
		{"a monitor on the evaluator route", http.MethodPost, "/observability/evaluators", top(judgeBody("Noted"), "kind", kindMonitor)},
		{"another evaluator", http.MethodPut, "/observability/evaluators/polite", judgeBody("Rude")},
		{"another evaluator type", http.MethodPut, "/observability/evaluators/polite", with(judgeBody("Polite"), "type", "code")},
		{"another evaluator level", http.MethodPut, "/observability/evaluators/polite", with(judgeBody("Polite"), "level", "agent")},
	} {
		rec := w.raw(t, orgA, admin, c.method, c.target, c.body)
		assert.Equal(t, http.StatusBadRequest, rec.Code, c.name)
		var body map[string]any
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body), c.name)
		assert.Equal(t, "BAD_REQUEST", body["code"], c.name)
		assert.NotEmpty(t, body["message"], c.name)
	}
	assert.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, monitorsURL, annotated(futureMonitor("noted", acc), "shop", "bot"), nil),
		"annotations naming the route's project and agent")
}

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
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/catalog"
)

// recordedTool is a tool as evaluationTools registered it.
type recordedTool struct {
	tool modkit.MCPTool
	perm string
	h    modkit.MCPToolHandler
	opts modkit.RouteOptions
}

// toolRecorder keeps the tools registered with it, by name.
type toolRecorder map[string]recordedTool

func (r toolRecorder) MCPTool(tool modkit.MCPTool, perm string, h modkit.MCPToolHandler, opts ...modkit.RouteOption) {
	r[tool.Name] = recordedTool{tool: tool, perm: perm, h: h, opts: modkit.Options(opts)}
}

// recordedRoute is a route's permission and options as evaluationRoutes registered it.
type recordedRoute struct {
	perm string
	opts modkit.RouteOptions
}

// routeRecorder keeps the routes registered with it, by "METHOD path".
type routeRecorder struct {
	*testRuntime
	routes map[string]recordedRoute
}

func (r *routeRecorder) Handle(method, path, perm string, _ http.HandlerFunc, opts ...modkit.RouteOption) {
	r.routes[method+" "+path] = recordedRoute{perm: perm, opts: modkit.Options(opts)}
}

// toolAudit is a tool call's audit record, with the resource it names.
type toolAudit struct {
	auditRecord
	resource [3]string
}

func (a *toolAudit) AuditResource(kind, id, name string) { a.resource = [3]string{kind, id, name} }

// toolWorld is the evaluation routes over a fresh database and the tools over the same.
type toolWorld struct {
	evalWorld
	tools toolRecorder
}

func newToolWorld(t *testing.T) toolWorld {
	t.Helper()
	w := newEvalWorld(t)
	tools := toolRecorder{}
	evaluationTools(tools, newEvaluation(w.rt, w.copy))
	return toolWorld{evalWorld: w, tools: tools}
}

// callTool calls a tool as a caller of org with perms, the way the core's MCP server does, with audit as its record.
func (w toolWorld) callTool(t *testing.T, org string, perms map[string]bool, name string, args any, audit *toolAudit) (json.RawMessage, error) {
	t.Helper()
	tool, ok := w.tools[name]
	require.True(t, ok, "no tool %s", name)
	raw, err := json.Marshal(args)
	require.NoError(t, err)
	ctx := modkit.WithPrincipal(modkit.WithOrgID(context.Background(), org), modkit.Principal{User: "user-" + org})
	ctx = context.WithValue(ctx, grantsKey{}, perms)
	if audit != nil {
		ctx = modkit.WithAuditScope(ctx, audit)
	}
	out, err := tool.h(ctx, raw)
	if err != nil {
		var shown *modkit.Error
		require.True(t, errors.As(err, &shown), "%s failed with an error the model is not shown: %v", name, err)
		return nil, err
	}
	b, err := json.Marshal(out)
	require.NoError(t, err)
	return b, nil
}

// toolRoutes are each tool's route: the tool must need its permission and be recorded under its audit action.
var toolRoutes = map[string]string{
	"list_evaluators": "GET /observability/evaluators",
	"get_evaluator":   "GET /observability/evaluators/{identifier}",
	"list_monitors":   "GET /observability/agents/{agentName}/monitors",
	"get_monitor":     "GET /observability/agents/{agentName}/monitors/{monitorName}",
	"start_monitor":   "POST /observability/agents/{agentName}/monitors/{monitorName}/start",
	"stop_monitor":    "POST /observability/agents/{agentName}/monitors/{monitorName}/stop",
}

// TestEvaluationToolsAreTheirRoutes: there is a tool for each listed operation and no other; each needs its route's
// permission and is recorded under its route's audit action, is read-only exactly when its route is a GET, and has a
// strict object schema.
func TestEvaluationToolsAreTheirRoutes(t *testing.T) {
	w := newToolWorld(t)
	routes := &routeRecorder{testRuntime: w.rt, routes: map[string]recordedRoute{}}
	evaluationRoutes(routes, w.copy)

	var names []string
	for name := range w.tools {
		names = append(names, name)
	}
	sort.Strings(names)
	assert.Equal(t, []string{"get_evaluator", "get_monitor", "list_evaluators", "list_monitors", "start_monitor", "stop_monitor"}, names)
	for name, tool := range w.tools {
		route, ok := routes.routes[toolRoutes[name]]
		require.True(t, ok, "%s: no route %s", name, toolRoutes[name])
		assert.Equal(t, route.perm, tool.perm, "%s needs its route's permission", name)
		assert.Equal(t, route.opts.AuditAction, tool.opts.AuditAction, "%s is recorded under its route's action", name)
		read := toolRoutes[name][:4] == "GET "
		assert.Equal(t, read, tool.tool.ReadOnly, "%s read-only", name)
		assert.False(t, tool.opts.AuditRead && read, "%s: a read the route does not record is not recorded", name)
		assert.NotEmpty(t, tool.tool.Description, name)
		var schema map[string]any
		require.NoError(t, json.Unmarshal(tool.tool.InputSchema, &schema), name)
		assert.Equal(t, "object", schema["type"], name)
		assert.Equal(t, false, schema["additionalProperties"], "%s refuses properties it does not declare", name)
	}
	assert.Equal(t, PermMonitorExecute, w.tools["start_monitor"].perm)
	assert.Equal(t, ActionMonitorStart, w.tools["start_monitor"].opts.AuditAction)
	assert.Equal(t, ActionMonitorStop, w.tools["stop_monitor"].opts.AuditAction)
}

// TestEvaluationToolsAnswerAsTheirRoutes: each read tool returns what its route answers, and start and stop change
// the monitor as their routes do, naming it in the call's audit record.
func TestEvaluationToolsAnswerAsTheirRoutes(t *testing.T) {
	w := newToolWorld(t)
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, "/observability/evaluators", judgeBody("House Tone"), nil))
	require.Equal(t, http.StatusCreated, w.call(t, orgA, dev, http.MethodPost, monitorsURL, futureMonitor("quality", eval("accuracy", "Accuracy", nil)), nil))
	builtin := catalog.List(nil, "", "")[0].Identifier

	for _, c := range []struct {
		tool   string
		args   map[string]any
		target string
	}{
		{"list_evaluators", map[string]any{}, "/observability/evaluators"},
		{"list_evaluators", map[string]any{"source": "builtin", "limit": 2, "offset": 1}, "/observability/evaluators?source=builtin&limit=2&offset=1"},
		{"list_evaluators", map[string]any{"source": "custom", "search": "house"}, "/observability/evaluators?source=custom&search=house"},
		{"get_evaluator", map[string]any{"identifier": builtin}, "/observability/evaluators/" + builtin},
		{"get_evaluator", map[string]any{"identifier": "house-tone"}, "/observability/evaluators/house-tone"},
		{"list_monitors", map[string]any{"project_name": "shop", "agent_name": "bot"}, monitorsURL},
		{"get_monitor", map[string]any{"project_name": "shop", "agent_name": "bot", "monitor_name": "quality"}, monitorURL("quality", "")},
	} {
		rest := w.raw(t, orgA, dev, http.MethodGet, c.target, nil)
		require.Equal(t, http.StatusOK, rest.Code, "%s: %s", c.target, rest.Body.String())
		got, err := w.callTool(t, orgA, dev, c.tool, c.args, nil)
		require.NoError(t, err, c.tool)
		assert.JSONEq(t, rest.Body.String(), string(got), "%s %v", c.tool, c.args)
	}

	quality := map[string]any{"project_name": "shop", "agent_name": "bot", "monitor_name": "quality"}
	audit := &toolAudit{auditRecord: auditRecord{details: map[string]any{}}}
	out, err := w.callTool(t, orgA, dev, "stop_monitor", quality, audit)
	require.NoError(t, err)
	var m MonitorDocument
	require.NoError(t, json.Unmarshal(out, &m))
	assert.Equal(t, "Suspended", m.Status.State)
	assert.Equal(t, [3]string{"monitor", m.Metadata.UID, "quality"}, audit.resource, "the call's record names the monitor")
	assert.Equal(t, "bot", audit.details["agentName"])
	_, err = w.callTool(t, orgA, dev, "stop_monitor", quality, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "stop_monitor: the monitor is already stopped")
	out, err = w.callTool(t, orgA, dev, "start_monitor", quality, nil)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(out, &m))
	assert.Equal(t, "Active", m.Status.State)
	require.Equal(t, http.StatusOK, w.call(t, orgA, dev, http.MethodGet, monitorURL("quality", ""), nil, &m))
	assert.Equal(t, "Active", m.Status.State, "the start is stored")
}

// TestEvaluationToolRefusals: arguments the tool does not declare or leaves empty, values the route refuses, and
// names the caller's organization doesn't have give an error that says what to call next.
func TestEvaluationToolRefusals(t *testing.T) {
	w := newToolWorld(t)
	require.Equal(t, http.StatusCreated, w.call(t, orgA, dev, http.MethodPost, monitorsURL, futureMonitor("quality", eval("accuracy", "Accuracy", nil)), nil))
	monitor := func(project, agent, name string) map[string]any {
		return map[string]any{"project_name": project, "agent_name": agent, "monitor_name": name}
	}
	for _, c := range []struct {
		org, tool string
		args      map[string]any
		want      string
	}{
		{orgA, "list_evaluators", map[string]any{"page": 2}, `list_evaluators: invalid arguments: json: unknown field "page"`},
		{orgA, "list_evaluators", map[string]any{"limit": 0}, "list_evaluators: Invalid limit parameter: must be between 1 and 100"},
		{orgA, "list_evaluators", map[string]any{"source": "theirs"}, "list_evaluators: source must be all, builtin or custom"},
		{orgA, "get_evaluator", map[string]any{"identifier": ""}, "identifier is required: call list_evaluators"},
		{orgA, "get_evaluator", map[string]any{"identifier": "nope"}, "get_evaluator: evaluator not found. Call list_evaluators"},
		{orgA, "list_monitors", map[string]any{"agent_name": "bot"}, "project_name and agent_name are required"},
		{orgA, "list_monitors", map[string]any{"project_name": "garage", "agent_name": "bot"}, "list_monitors: project not found. Call list_projects"},
		{orgA, "get_monitor", monitor("shop", "ghost", "quality"), "get_monitor: agent not found. Call list_agents"},
		{orgA, "get_monitor", monitor("shop", "bot", ""), "monitor_name is required: call list_monitors"},
		{orgA, "start_monitor", monitor("shop", "bot", "nope"), "start_monitor: monitor not found. Call list_monitors"},
		{orgA, "get_monitor", map[string]any{"project_name": "shop", "agent_name": "bot", "monitor_name": "quality", "org": orgB}, `unknown field "org"`},
		// Another organization's caller never reaches this organization's monitor.
		{orgB, "stop_monitor", monitor("shop", "bot", "quality"), "stop_monitor: monitor not found"},
	} {
		_, err := w.callTool(t, c.org, dev, c.tool, c.args, nil)
		require.Error(t, err, "%s %v", c.tool, c.args)
		assert.Contains(t, err.Error(), c.want, "%s %v", c.tool, c.args)
	}
	var m MonitorDocument
	require.Equal(t, http.StatusOK, w.call(t, orgA, dev, http.MethodGet, monitorURL("quality", ""), nil, &m))
	assert.Equal(t, "Active", m.Status.State, "another organization's stop changed nothing")
}

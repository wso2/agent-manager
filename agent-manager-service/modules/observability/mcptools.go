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
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
)

// toolRegistrar adds a tool to the core's MCP server: modkit.Runtime is one.
type toolRegistrar interface {
	MCPTool(tool modkit.MCPTool, perm string, h modkit.MCPToolHandler, opts ...modkit.RouteOption)
}

// evaluatorsInput is list_evaluators' input.
type evaluatorsInput struct {
	Limit    *int     `json:"limit"`
	Offset   *int     `json:"offset"`
	Source   string   `json:"source"`
	Provider string   `json:"provider"`
	Search   string   `json:"search"`
	Tags     []string `json:"tags"`
}

// evaluatorInput is get_evaluator's input.
type evaluatorInput struct {
	Identifier string `json:"identifier"`
}

// agentToolInput names an agent, as the monitor routes' ?project= and {agentName} do.
type agentToolInput struct {
	ProjectName string `json:"project_name"`
	AgentName   string `json:"agent_name"`
}

// monitorToolInput names a monitor of an agent.
type monitorToolInput struct {
	agentToolInput
	MonitorName string `json:"monitor_name"`
}

// evaluationTools adds the evaluator and monitor tools to the core's MCP server. Each runs the route of its operation,
// in the caller's organization, under that route's permission and audit action.
func evaluationTools(reg toolRegistrar, e evaluation) {
	agentProps := map[string]any{
		"project_name": stringProperty("The project's name. Call list_projects to see the projects."),
		"agent_name":   stringProperty("The agent's name, in the project. Call list_agents to see the agents."),
	}
	monitorProps := withProperty(agentProps, "monitor_name", stringProperty("The monitor's name. Call list_monitors to see the agent's monitors."))
	agentRequired := []string{"project_name", "agent_name"}
	monitorRequired := []string{"project_name", "agent_name", "monitor_name"}

	addTool(reg, modkit.MCPTool{
		Name: "list_evaluators",
		Description: "Lists the evaluators monitors can score traces with: the organization's custom evaluators, then the built-in ones, " +
			"each with its identifier, level, tags and the settings it takes.",
		InputSchema: objectSchema(map[string]any{
			"limit":    map[string]any{"type": "integer", "minimum": 1, "maximum": 100, "description": "The most evaluators to return; 20 by default."},
			"offset":   map[string]any{"type": "integer", "minimum": 0, "description": "Evaluators to skip, for the next page."},
			"source":   map[string]any{"type": "string", "enum": []string{"all", "builtin", "custom"}, "description": "Built-in or custom evaluators only; all by default."},
			"provider": stringProperty("Only evaluators of this provider, such as custom_llm_judge or custom_code."),
			"search":   stringProperty("Only evaluators whose name or description contains this text."),
			"tags":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Only evaluators with every one of these tags."},
		}, nil),
		ReadOnly: true,
	}, PermEvaluatorRead, func(_ context.Context, in evaluatorsInput) (*toolCall, error) {
		q := url.Values{}
		if in.Limit != nil {
			q.Set("limit", strconv.Itoa(*in.Limit))
		}
		if in.Offset != nil {
			q.Set("offset", strconv.Itoa(*in.Offset))
		}
		for key, v := range map[string]string{"source": in.Source, "provider": in.Provider, "search": in.Search, "tags": strings.Join(in.Tags, ",")} {
			if v != "" {
				q.Set(key, v)
			}
		}
		return &toolCall{handler: e.listEvaluators, query: q}, nil
	})

	addTool(reg, modkit.MCPTool{
		Name:        "get_evaluator",
		Description: "Returns one evaluator, built-in or custom, by identifier: its level, tags, the settings it takes and its source.",
		InputSchema: objectSchema(map[string]any{
			"identifier": stringProperty("The evaluator's identifier. Call list_evaluators to see the evaluators."),
		}, []string{"identifier"}),
		ReadOnly: true,
	}, PermEvaluatorRead, func(_ context.Context, in evaluatorInput) (*toolCall, error) {
		if in.Identifier == "" {
			return nil, fmt.Errorf("identifier is required: call list_evaluators to see the evaluators")
		}
		return &toolCall{handler: e.getEvaluator, path: map[string]string{"identifier": in.Identifier}}, nil
	})

	addTool(reg, modkit.MCPTool{
		Name: "list_monitors",
		Description: "Lists an agent's monitors: each one's ID, name, evaluators, schedule, status and latest run. " +
			"Pass a monitor's name to list_monitor_runs and get_monitor_scores on the observability MCP server to read its runs and scores.",
		InputSchema: objectSchema(agentProps, agentRequired),
		ReadOnly:    true,
	}, PermMonitorRead, func(_ context.Context, in agentToolInput) (*toolCall, error) {
		if err := in.check(); err != nil {
			return nil, err
		}
		return &toolCall{handler: e.listMonitors, query: in.query(), path: in.path()}, nil
	})

	addTool(reg, modkit.MCPTool{
		Name:        "get_monitor",
		Description: "Returns one monitor of an agent by name: its ID, evaluators, schedule, sampling rate, status and latest run.",
		InputSchema: objectSchema(monitorProps, monitorRequired),
		ReadOnly:    true,
	}, PermMonitorRead, func(_ context.Context, in monitorToolInput) (*toolCall, error) {
		if err := in.check(); err != nil {
			return nil, err
		}
		return &toolCall{handler: e.getMonitor, query: in.query(), path: in.path()}, nil
	})

	for _, op := range []struct {
		name, verb, action string
		handler            http.HandlerFunc
	}{
		{"start_monitor", "Starts a stopped monitor that scores traces every interval, so it runs again on its schedule.", ActionMonitorStart, e.startMonitor},
		{"stop_monitor", "Stops a monitor that scores traces every interval, so it runs no more until it is started; its runs and scores are kept.", ActionMonitorStop, e.stopMonitor},
	} {
		addTool(reg, modkit.MCPTool{
			Name:        op.name,
			Description: op.verb + " A monitor over a past window can't be started or stopped. Returns the monitor.",
			InputSchema: objectSchema(monitorProps, monitorRequired),
		}, PermMonitorExecute, func(_ context.Context, in monitorToolInput) (*toolCall, error) {
			if err := in.check(); err != nil {
				return nil, err
			}
			return &toolCall{method: http.MethodPost, handler: op.handler, query: in.query(), path: in.path()}, nil
		}, modkit.Audit(op.action))
	}
}

// check refuses an agent the input does not name.
func (in agentToolInput) check() error {
	if in.ProjectName == "" || in.AgentName == "" {
		return fmt.Errorf("project_name and agent_name are required: call list_projects and list_agents to find them")
	}
	return nil
}

func (in agentToolInput) query() url.Values { return url.Values{"project": {in.ProjectName}} }
func (in agentToolInput) path() map[string]string {
	return map[string]string{"agentName": in.AgentName}
}

// check refuses a monitor the input does not name.
func (in monitorToolInput) check() error {
	if err := in.agentToolInput.check(); err != nil {
		return err
	}
	if in.MonitorName == "" {
		return fmt.Errorf("monitor_name is required: call list_monitors to see the agent's monitors")
	}
	return nil
}

func (in monitorToolInput) path() map[string]string {
	return map[string]string{"agentName": in.AgentName, "monitorName": in.MonitorName}
}

// toolCall is the route request a tool makes: its handler, method (GET unless set), query and path values.
type toolCall struct {
	method  string
	handler http.HandlerFunc
	query   url.Values
	path    map[string]string
}

// addTool registers a tool that decodes its arguments strictly, so a misspelled property is refused rather than
// dropped, and runs the route request build makes with the tool call's context: its organization, caller and audit
// record. The route's JSON answer is the result; its refusal is an error shown to the model, saying what to call next.
func addTool[T any](reg toolRegistrar, tool modkit.MCPTool, perm string, build func(_ context.Context, in T) (*toolCall, error), opts ...modkit.RouteOption) {
	reg.MCPTool(tool, perm, func(ctx context.Context, args json.RawMessage) (any, error) {
		var in T
		dec := json.NewDecoder(bytes.NewReader(args))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&in); err != nil {
			return nil, &modkit.Error{Message: fmt.Sprintf("%s: invalid arguments: %v", tool.Name, err)}
		}
		call, err := build(ctx, in)
		if err != nil {
			return nil, &modkit.Error{Message: fmt.Sprintf("%s: %v", tool.Name, err)}
		}
		return call.run(ctx, tool.Name)
	}, opts...)
}

// run serves the call's route request in-process and returns its JSON body.
func (c *toolCall) run(ctx context.Context, tool string) (any, error) {
	target := "/"
	if len(c.query) > 0 {
		target += "?" + c.query.Encode()
	}
	r, err := http.NewRequestWithContext(ctx, cmp.Or(c.method, http.MethodGet), target, http.NoBody)
	if err != nil {
		return nil, fmt.Errorf("%s: building the request: %w", tool, err)
	}
	for k, v := range c.path {
		r.SetPathValue(k, v)
	}
	w := &toolResponse{header: http.Header{}, status: http.StatusOK}
	c.handler(w, r)
	if w.status >= 200 && w.status < 300 {
		return json.RawMessage(bytes.TrimSpace(w.body.Bytes())), nil
	}
	var refusal struct {
		Message string `json:"message"`
	}
	_ = json.Unmarshal(w.body.Bytes(), &refusal)
	return nil, &modkit.Error{Message: toolMessage(tool, w.status, cmp.Or(refusal.Message, http.StatusText(w.status)))}
}

// toolMessage is a route's refusal as a tool shows it: a thing not found says which tool lists the valid ones.
func toolMessage(tool string, status int, msg string) string {
	if status == http.StatusNotFound {
		for what, next := range map[string]string{
			"project not found": "list_projects", "agent not found": "list_agents",
			"monitor not found": "list_monitors", "evaluator not found": "list_evaluators",
		} {
			if msg == what {
				return fmt.Sprintf("%s: %s. Call %s to see the valid names", tool, msg, next)
			}
		}
	}
	return tool + ": " + msg
}

// toolResponse keeps what a route writes, for a tool.
type toolResponse struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (w *toolResponse) Header() http.Header         { return w.header }
func (w *toolResponse) Write(b []byte) (int, error) { return w.body.Write(b) }
func (w *toolResponse) WriteHeader(status int)      { w.status = status }

// objectSchema is an object schema that refuses properties it does not declare, as addTool's decoding does.
func objectSchema(properties map[string]any, required []string) json.RawMessage {
	schema := map[string]any{"type": "object", "properties": properties, "additionalProperties": false}
	if len(required) > 0 {
		schema["required"] = required
	}
	b, err := json.Marshal(schema)
	if err != nil {
		panic(fmt.Sprintf("observability: an MCP tool schema: %v", err))
	}
	return b
}

func stringProperty(description string) map[string]any {
	return map[string]any{"type": "string", "description": description}
}

// withProperty is properties with one more, leaving properties as they were.
func withProperty(properties map[string]any, key string, v any) map[string]any {
	out := maps.Clone(properties)
	out[key] = v
	return out
}

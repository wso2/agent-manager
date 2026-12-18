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

package tools

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
)

// fakeModules is a module tool source whose tools tests change between calls.
type fakeModules struct {
	mu    sync.Mutex
	tools []ModuleTool
}

func (f *fakeModules) ModuleTools() []ModuleTool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]ModuleTool(nil), f.tools...)
}

func (f *fakeModules) set(tools ...ModuleTool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tools = tools
}

func moduleTool(name string, perm rbac.Permission, h modkit.MCPToolHandler) ModuleTool {
	return ModuleTool{
		Module: "widgets", Name: name, Description: "A module tool", ReadOnly: true,
		InputSchema: json.RawMessage(`{"type":"object","properties":{"n":{"type":"integer"}}}`),
		Permission:  perm, Action: "widgets:read", Handler: h,
	}
}

func listed(t *testing.T, s *gomcp.ClientSession) map[string]*gomcp.Tool {
	t.Helper()
	res, err := s.ListTools(context.Background(), nil)
	require.NoError(t, err)
	out := map[string]*gomcp.Tool{}
	for _, tool := range res.Tools {
		out[tool.Name] = tool
	}
	return out
}

func call(t *testing.T, s *gomcp.ClientSession, name string, args map[string]any) (bool, string) {
	t.Helper()
	res, err := s.CallTool(context.Background(), &gomcp.CallToolParams{Name: name, Arguments: args})
	require.NoError(t, err)
	require.NotEmpty(t, res.Content)
	text, _ := res.Content[0].(*gomcp.TextContent)
	require.NotNil(t, text)
	return res.IsError, text.Text
}

func TestModuleToolsAreListedAndCalledPerRequest(t *testing.T) {
	mods := &fakeModules{}
	mock := NewMockToolsetHandler()
	session := setupTestServerWithClaims(t, &Toolsets{ProjectToolset: mock, Modules: mods}, &jwtassertion.TokenClaims{
		OuId:  testOrgName,
		Scope: "amp:widgets:read " + rbac.ProjectRead.Scope(),
	})

	tools := listed(t, session)
	assert.Contains(t, tools, "list_projects")
	assert.NotContains(t, tools, "widgets_count", "no module, no module tools")

	var gotOrg string
	var gotArgs string
	mods.set(
		moduleTool("widgets_count", "widgets:read", func(ctx context.Context, args json.RawMessage) (any, error) {
			gotOrg, gotArgs = modkit.OrgID(ctx), string(args)
			return map[string]int{"count": 3}, nil
		}),
		moduleTool("widgets_secret", "widgets:admin", func(context.Context, json.RawMessage) (any, error) { return "x", nil }),
		moduleTool("widgets_refuse", "widgets:read", func(context.Context, json.RawMessage) (any, error) {
			return nil, modkit.Reject("not today")
		}),
		moduleTool("widgets_crash", "widgets:read", func(context.Context, json.RawMessage) (any, error) {
			return nil, errors.New("internal detail that must not leak")
		}),
		moduleTool("list_projects", "widgets:read", func(context.Context, json.RawMessage) (any, error) {
			return "a module cannot take over a core tool", nil
		}),
	)
	tools = listed(t, session)
	require.Contains(t, tools, "widgets_count", "a module's tools appear as soon as it is active")
	assert.True(t, tools["widgets_count"].Annotations.ReadOnlyHint)
	schema, _ := json.Marshal(tools["widgets_count"].InputSchema)
	assert.JSONEq(t, `{"type":"object","properties":{"n":{"type":"integer"}}}`, string(schema))

	isErr, text := call(t, session, "widgets_count", map[string]any{"n": 2})
	assert.False(t, isErr, text)
	assert.JSONEq(t, `{"count":3}`, text)
	assert.Equal(t, testOrgName, gotOrg, "the handler's ctx carries the caller's organization")
	assert.JSONEq(t, `{"n":2}`, gotArgs)

	isErr, text = call(t, session, "widgets_secret", nil)
	assert.True(t, isErr)
	assert.Contains(t, text, "amp:widgets:admin", "a tool needs its permission")

	isErr, text = call(t, session, "widgets_refuse", nil)
	assert.True(t, isErr)
	assert.Equal(t, "not today", text, "a modkit.Error reaches the caller")

	isErr, text = call(t, session, "widgets_crash", nil)
	assert.True(t, isErr)
	assert.NotContains(t, text, "internal detail", "other errors do not")

	isErr, text = call(t, session, "list_projects", nil)
	assert.False(t, isErr, text)
	assert.NotContains(t, text, "take over", "the core's tool answers")

	mods.set()
	assert.NotContains(t, listed(t, session), "widgets_count", "and they go with the module")
	isErr, _ = call(t, session, "widgets_count", nil)
	assert.True(t, isErr, "a tool of an inactive module is refused as unknown")
}

// toolAuditSink keeps the audit records written during a test.
type toolAuditSink struct {
	mu     sync.Mutex
	events []audit.Event
}

func (s *toolAuditSink) Name() string { return "test" }

func (s *toolAuditSink) Write(_ context.Context, events []audit.Event) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, events...)
	return nil
}

func (s *toolAuditSink) recorded() []audit.Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]audit.Event(nil), s.events...)
}

// A module tool names what it acted on through modkit.AuditResource, as its
// REST route does. /mcp is not mounted through the route registrar, so the
// call needs its own audit scope for that to reach the tool's record.
func TestModuleToolAuditResourceReachesItsRecord(t *testing.T) {
	sink := &toolAuditSink{}
	rec := audit.NewRecorder(sink, slog.New(slog.NewTextHandler(io.Discard, nil)), audit.Config{BufferSize: 8, BatchSize: 1})
	ctx := audit.WithRecorder(context.Background(), rec)
	ctx = jwtassertion.ContextWithTokenClaims(ctx, &jwtassertion.TokenClaims{OuId: testOrgName, Scope: "amp:widgets:write"})
	ctx = jwtassertion.ContextWithScopeList(ctx, []string{"amp:widgets:write"})

	tool := moduleTool("widgets_rename", "widgets:write", func(ctx context.Context, _ json.RawMessage) (any, error) {
		modkit.AuditResource(ctx, "widget", "w-1", "blue-widget")
		return map[string]bool{"ok": true}, nil
	})
	tool.ReadOnly, tool.Action = false, "widgets:rename"

	res := callModuleTool(ctx, &gomcp.CallToolRequest{Params: &gomcp.CallToolParamsRaw{Name: tool.Name}}, tool)
	require.False(t, res.IsError, res.Content[0].(*gomcp.TextContent).Text)
	require.NoError(t, rec.Close(context.Background()))

	events := sink.recorded()
	require.Len(t, events, 1)
	assert.Equal(t, audit.Action("widgets:rename"), events[0].Action)
	assert.Equal(t, "widget", events[0].ResourceType)
	assert.Equal(t, "w-1", events[0].ResourceID)
	assert.Equal(t, "blue-widget", events[0].ResourceName)
}

// A permission a module tool finds missing itself (modkit.PermissionDenied) is refused and recorded as an
// authorization denial naming the scope, as a route's AlsoRequires is, and the tool's action is not recorded as failed.
func TestModuleToolPermissionDeniedIsRecordedAsADenial(t *testing.T) {
	sink := &toolAuditSink{}
	rec := audit.NewRecorder(sink, slog.New(slog.NewTextHandler(io.Discard, nil)), audit.Config{BufferSize: 8, BatchSize: 1})
	ctx := audit.WithRecorder(context.Background(), rec)
	ctx = jwtassertion.ContextWithTokenClaims(ctx, &jwtassertion.TokenClaims{OuId: testOrgName, Scope: "amp:widgets:write"})
	ctx = jwtassertion.ContextWithScopeList(ctx, []string{"amp:widgets:write"})

	tool := moduleTool("widgets_stamp", "widgets:write", func(context.Context, json.RawMessage) (any, error) {
		return nil, &modkit.PermissionDenied{Permission: "agent:read", Message: "widgets_stamp: stamping also requires agent:read"}
	})
	tool.ReadOnly, tool.Action = false, "widgets:stamp"

	res := callModuleTool(ctx, &gomcp.CallToolRequest{Params: &gomcp.CallToolParamsRaw{Name: tool.Name}}, tool)
	require.True(t, res.IsError)
	assert.Contains(t, res.Content[0].(*gomcp.TextContent).Text, "stamping also requires agent:read")
	require.NoError(t, rec.Close(context.Background()))

	events := sink.recorded()
	require.Len(t, events, 1)
	assert.Equal(t, audit.ActionAuthzDeny, events[0].Action)
	assert.Equal(t, audit.OutcomeDeny, events[0].Outcome)
	assert.Equal(t, rbac.Permission("agent:read").Scope(), events[0].RequiredPermission)
}

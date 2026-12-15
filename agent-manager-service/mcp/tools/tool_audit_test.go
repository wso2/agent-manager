// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs licenses this file to you under the Apache License,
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
	"errors"
	"fmt"
	"strings"
	"testing"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// runAuditedTool runs a handler through withToolAudit inside one request
// scope, the way the MCP surface does, and returns what was recorded.
func runAuditedTool(t *testing.T, action audit.Action,
	handler func(context.Context, *gomcp.CallToolRequest, struct{}) (*gomcp.CallToolResult, any, error),
) []audit.Event {
	t.Helper()
	recorder := &capturingRecorder{}
	ctx := audit.WithRecorder(context.Background(), recorder)
	ctx, _ = audit.NewRequestScope(ctx)

	wrapped := withToolAudit("attach_llm_provider_to_agent", action, nil, handler)
	_, _, _ = wrapped(ctx, &gomcp.CallToolRequest{}, struct{}{})
	return recorder.events
}

// The service already recorded the operation with the agent and config named,
// so the tool's own record, which names neither, would only duplicate it.
func TestToolAuditSkipsAnActionTheServiceRecorded(t *testing.T) {
	events := runAuditedTool(t, audit.ActionAgentConfigCreate,
		func(ctx context.Context, _ *gomcp.CallToolRequest, _ struct{}) (*gomcp.CallToolResult, any, error) {
			audit.Record(ctx, audit.ActionAgentConfigCreate,
				audit.ResourceNamed("agent-config", "cfg-1", "openai-config"))
			return &gomcp.CallToolResult{}, nil, nil
		})

	if len(events) != 1 {
		t.Fatalf("recorded %d events, want only the service's record: %+v", len(events), events)
	}
	if events[0].ResourceName != "openai-config" {
		t.Errorf("the surviving record is not the service's named one: %+v", events[0])
	}
}

// A record of a step, such as the API key minted for the config, does not say
// the tool's operation happened, so the tool still records it.
func TestToolAuditKeepsItsRecordBesideARecordOfAStep(t *testing.T) {
	events := runAuditedTool(t, audit.ActionAgentConfigCreate,
		func(ctx context.Context, _ *gomcp.CallToolRequest, _ struct{}) (*gomcp.CallToolResult, any, error) {
			audit.Record(ctx, audit.ActionAPIKeyCreate)
			return &gomcp.CallToolResult{}, nil, nil
		})

	if len(events) != 2 || events[1].Action != audit.ActionAgentConfigCreate {
		t.Fatalf("want the key record then the tool's agent-config:create record, got %+v", events)
	}
	if events[1].Details["tool"] != "attach_llm_provider_to_agent" {
		t.Errorf("tool record does not name the tool: %+v", events[1].Details)
	}
}

// A failed tool call is recorded by the tool even if the service recorded the
// same action first: the service record says what it did, the tool record says
// the call as a whole failed.
func TestToolAuditRecordsAFailureEvenAfterTheServiceRecorded(t *testing.T) {
	events := runAuditedTool(t, audit.ActionAgentConfigCreate,
		func(ctx context.Context, _ *gomcp.CallToolRequest, _ struct{}) (*gomcp.CallToolResult, any, error) {
			audit.Record(ctx, audit.ActionAgentConfigCreate)
			return nil, nil, errors.New("response could not be built")
		})

	if len(events) != 2 {
		t.Fatalf("recorded %d events, want the service record plus the tool failure", len(events))
	}
	if events[1].Outcome != audit.OutcomeFailure {
		t.Errorf("tool record outcome = %q, want failure", events[1].Outcome)
	}
}

// Several calls can share one HTTP request (a JSON-RPC batch from a client on
// an older protocol version). One call's record must not stand in for the
// next's: each successful call the service did not record is recorded.
func TestToolAuditRecordsEachCallInASharedRequest(t *testing.T) {
	recorder := &capturingRecorder{}
	ctx := audit.WithRecorder(context.Background(), recorder)
	ctx, _ = audit.NewRequestScope(ctx)

	wrapped := withToolAudit("create_project", audit.ActionProjectCreate, nil,
		func(context.Context, *gomcp.CallToolRequest, struct{}) (*gomcp.CallToolResult, any, error) {
			return &gomcp.CallToolResult{}, nil, nil
		})
	for range 2 {
		_, _, err := wrapped(ctx, &gomcp.CallToolRequest{}, struct{}{})
		if err != nil {
			t.Fatal(err)
		}
	}

	if len(recorder.events) != 2 {
		t.Fatalf("recorded %d events for two successful calls in one request, want 2", len(recorder.events))
	}
}

// Read-only tools are never recorded, whatever the handler does.
func TestToolAuditSkipsReadTools(t *testing.T) {
	events := runAuditedTool(t, "agent:read",
		func(context.Context, *gomcp.CallToolRequest, struct{}) (*gomcp.CallToolResult, any, error) {
			return &gomcp.CallToolResult{}, nil, nil
		})

	if len(events) != 0 {
		t.Fatalf("a read tool was recorded: %+v", events)
	}
}

// wantToolTarget is what a write tool's record names, given the spec's
// testArgs: the resource, the project and the environment.
type wantToolTarget struct {
	resourceType string
	resourceName string
	project      string
	environment  string
}

// toolAuditTargets lists every tool whose action is not a read, with what its
// record must name. A new write tool fails TestEveryWriteToolNamesItsResource
// until it is added here.
var toolAuditTargets = map[string]wantToolTarget{
	"create_external_agent":         {audit.ResourceAgent, testAgentName, testProjectName, testEnvName},
	"create_internal_agent_python":  {audit.ResourceAgent, testAgentName, testProjectName, ""},
	"build_agent":                   {audit.ResourceAgent, testAgentName, testProjectName, ""},
	"deploy_agent":                  {audit.ResourceAgent, testAgentName, testProjectName, ""},
	"update_deployment_state":       {audit.ResourceAgent, testAgentName, testProjectName, testEnvName},
	"attach_llm_provider_to_agent":  {audit.ResourceAgentConfig, testProviderID, testProjectName, ""},
	"attach_mcp_proxy_to_agent":     {audit.ResourceAgentConfig, testProxyID, testProjectName, ""},
	"add_llm_provider_guardrails":   {audit.ResourceLLMProvider, testProviderID, "", ""},
	"remove_llm_provider_guardrail": {audit.ResourceLLMProvider, testProviderID, "", ""},
	"add_llm_provider_to_catalog":   {audit.ResourceLLMProvider, testProviderID, "", ""},
	"create_project":                {audit.ResourceProject, testProjectName, testProjectName, ""},
}

// toolAuditArgs are arguments for write tools whose spec has no testArgs.
var toolAuditArgs = map[string]map[string]any{
	"create_internal_agent_python": {
		"project_name":   testProjectName,
		"agent_name":     testAgentName,
		"display_name":   testDisplayName,
		"repository_url": "https://github.com/example/agent",
		"branch":         "main",
		"app_path":       "/",
		"interface_type": "DEFAULT",
		"env":            []any{map[string]any{"key": "MODE", "value": "test"}},
	},
}

// Every tool that changes state is called through the MCP server with its
// spec's arguments, and its record must name the resource and project it acted
// on, with only details its action's schema declares.
func TestEveryWriteToolNamesItsResource(t *testing.T) {
	reg := registerMockToolsets()
	recorder := &capturingRecorder{}
	session := setupTestServerWithContext(t, audit.WithRecorder(context.Background(), recorder))

	writeTools := 0
	for _, spec := range allToolSpecs {
		action := reg.actions[spec.name]
		if action.Class() == audit.ClassRead {
			continue
		}
		writeTools++
		t.Run(spec.name, func(t *testing.T) {
			want, listed := toolAuditTargets[spec.name]
			if !listed {
				t.Fatalf("write tool %q has no entry in toolAuditTargets", spec.name)
			}
			args := spec.testArgs
			if args == nil {
				args = toolAuditArgs[spec.name]
			}
			recorder.events = nil
			if _, err := session.CallTool(context.Background(), &gomcp.CallToolParams{
				Name: spec.name, Arguments: args,
			}); err != nil {
				t.Fatalf("CallTool: %v", err)
			}

			var record *audit.Event
			for i := range recorder.events {
				if recorder.events[i].Action == action && recorder.events[i].Details["tool"] == spec.name {
					record = &recorder.events[i]
				}
			}
			if record == nil {
				t.Fatalf("no %s record for the tool; recorded %+v", action, recorder.events)
			}
			if record.ResourceType != want.resourceType || record.ResourceName != want.resourceName {
				t.Errorf("resource = %s/%q, want %s/%q", record.ResourceType, record.ResourceName, want.resourceType, want.resourceName)
			}
			if record.ProjectName != want.project {
				t.Errorf("project = %q, want %q", record.ProjectName, want.project)
			}
			if record.Environment != want.environment {
				t.Errorf("environment = %q, want %q", record.Environment, want.environment)
			}
			schema := audit.DetailSchema(action)
			for key := range record.Details {
				if _, declared := schema[key]; !declared {
					t.Errorf("detail %q is not in %s's schema and would be dropped", key, action)
				}
			}
		})
	}
	if writeTools != len(toolAuditTargets) {
		t.Errorf("found %d write tools, toolAuditTargets lists %d", writeTools, len(toolAuditTargets))
	}
}

// A call that fails still names what it was trying to change: the failure
// record is the one an investigation of a refused change starts from.
func TestToolAuditNamesTheResourceOfAFailedCall(t *testing.T) {
	recorder := &capturingRecorder{}
	ctx := audit.WithRecorder(context.Background(), recorder)

	wrapped := withToolAudit("update_deployment_state", audit.ActionAgentChangeDeploymentState, updateDeploymentStateTarget,
		func(context.Context, *gomcp.CallToolRequest, updateDeploymentStateInput) (*gomcp.CallToolResult, any, error) {
			return nil, nil, errors.New("deployment not found")
		})
	_, _, _ = wrapped(ctx, &gomcp.CallToolRequest{}, updateDeploymentStateInput{
		ProjectName: " shop ", AgentName: "checkout", Environment: "staging", State: "undeploy",
	})

	if len(recorder.events) != 1 {
		t.Fatalf("recorded %d events, want the tool's failure record", len(recorder.events))
	}
	e := recorder.events[0]
	if e.Outcome != audit.OutcomeFailure {
		t.Errorf("outcome = %q, want failure", e.Outcome)
	}
	if e.ResourceType != audit.ResourceAgent || e.ResourceName != "checkout" || e.ProjectName != "shop" || e.Environment != "staging" {
		t.Errorf("failure record does not name agent checkout in shop/staging: %+v", e)
	}
	if e.Details["toState"] != utils.DeploymentStateUndeploy || e.Details["tool"] != "update_deployment_state" {
		t.Errorf("details = %v", e.Details)
	}
}

// A guardrail is recorded by name. Its params can hold a credential, and the
// options never see them.
func TestLLMProviderToolRecordsGuardrailNamesOnly(t *testing.T) {
	recorder := &capturingRecorder{}
	ctx := audit.WithRecorder(context.Background(), recorder)

	wrapped := withToolAudit("add_llm_provider_guardrails", audit.ActionLLMProviderUpdate, addLLMProviderGuardrailsTarget,
		func(context.Context, *gomcp.CallToolRequest, addLLMProviderGuardrailsInput) (*gomcp.CallToolResult, any, error) {
			return &gomcp.CallToolResult{}, nil, nil
		})
	_, _, _ = wrapped(ctx, &gomcp.CallToolRequest{}, addLLMProviderGuardrailsInput{
		ProviderID: "openai",
		Guardrails: []guardrailInput{{Name: "pii-masking", Version: "v1", Params: map[string]any{"apiKey": testSecret}}},
	})

	if len(recorder.events) != 1 {
		t.Fatalf("recorded %d events, want 1", len(recorder.events))
	}
	e := recorder.events[0]
	if e.ResourceType != audit.ResourceLLMProvider || e.ResourceName != "openai" {
		t.Errorf("resource = %s/%q, want llm-provider/openai", e.ResourceType, e.ResourceName)
	}
	if got, ok := e.Details["guardrails"].([]string); !ok || len(got) != 1 || got[0] != "pii-masking" {
		t.Errorf("guardrails detail = %v, want [pii-masking]", e.Details["guardrails"])
	}
	if strings.Contains(fmt.Sprint(e), testSecret) {
		t.Errorf("record carries a guardrail param value: %+v", e)
	}
}

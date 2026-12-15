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
	"testing"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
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

	wrapped := withToolAudit("attach_llm_provider_to_agent", action, handler)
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

	wrapped := withToolAudit("create_project", audit.ActionProjectCreate,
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

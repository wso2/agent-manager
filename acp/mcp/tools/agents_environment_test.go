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
	"testing"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

func callCreateExternalAgent(t *testing.T, session *gomcp.ClientSession, args map[string]any) *gomcp.CallToolResult {
	t.Helper()
	base := map[string]any{
		"project_name": testProjectName,
		"agent_name":   testAgentName,
		"display_name": testDisplayName,
	}
	for k, v := range args {
		base[k] = v
	}
	result, err := session.CallTool(context.Background(), &gomcp.CallToolParams{
		Name:      "create_external_agent",
		Arguments: base,
	})
	if err != nil {
		t.Fatalf("CallTool failed: %v", err)
	}
	return result
}

func TestCreateExternalAgentRecordsTheKeyForTheEnvironment(t *testing.T) {
	withIssuer(t, &fakeIssuer{})
	log := &auditLog{}
	out, err := runCreateExternalAgent(t, keyContext(log), NewMockToolsetHandler(), testEnvName)
	if err != nil {
		t.Fatalf("create_external_agent: %v", err)
	}
	if out.TokenDetails == nil {
		t.Fatalf("no span key: %+v", out)
	}
	if got := log.only(t).Environment; got != testEnvName {
		t.Errorf("audited environment: got %q, want %q", got, testEnvName)
	}
}

func TestCreateExternalAgentDefaultsToOnlyEnvironment(t *testing.T) {
	withIssuer(t, &fakeIssuer{})
	log := &auditLog{}
	if _, err := runCreateExternalAgent(t, keyContext(log), NewMockToolsetHandler(), ""); err != nil {
		t.Fatalf("create_external_agent: %v", err)
	}
	// the mock exposes a single environment, so the omitted input must resolve to it
	if got := log.only(t).Environment; got != testEnvName {
		t.Errorf("audited environment: got %q, want %q", got, testEnvName)
	}
}

func TestCreateExternalAgentRejectsUnknownEnvironmentBeforeCreation(t *testing.T) {
	issuer := &fakeIssuer{}
	withIssuer(t, issuer)
	session, mock := setupTestServer(t)
	result := callCreateExternalAgent(t, session, map[string]any{"environment": "no-such-env"})
	if !result.IsError {
		t.Fatal("expected error result for unknown environment")
	}
	if calls := mock.calls["CreateAgent"]; len(calls) != 0 {
		t.Fatalf("CreateAgent was invoked %d times despite invalid environment", len(calls))
	}
	if len(issuer.got) != 0 {
		t.Fatalf("a span key was asked for %d times despite invalid environment", len(issuer.got))
	}
}

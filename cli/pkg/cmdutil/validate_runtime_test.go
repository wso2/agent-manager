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

// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Licensed under the Apache License, Version 2.0.
package cmdutil

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
)

func newGetAgentServer(t *testing.T, agent *amsvc.AgentDocument, status int) *amsvc.ClientWithResponses {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if status == http.StatusOK && agent != nil {
			_ = json.NewEncoder(w).Encode(agent)
		}
		if status == http.StatusNotFound {
			_ = json.NewEncoder(w).Encode(amsvc.ErrorResponse{Message: "agent not found"})
		}
	}))
	t.Cleanup(server.Close)
	client, err := amsvc.NewClientWithResponses(server.URL)
	if err != nil {
		t.Fatalf("new client: %v", err)
	}
	return client
}

func TestValidateRuntimeManaged_InternalPasses(t *testing.T) {
	agent := &amsvc.AgentDocument{
		Metadata: amsvc.DocumentMetadata{Name: "my-agent", Annotations: ProjectAnnotations("proj")},
		Spec: amsvc.AgentSpec{
			DisplayName:  "My Agent",
			Provisioning: amsvc.AgentProvisioning{Type: amsvc.AgentProvisioningKind(amsvc.ProvisioningTypeInternal)},
		},
	}
	client := newGetAgentServer(t, agent, http.StatusOK)

	err := ValidateRuntimeManaged(context.Background(), client, "org", "proj", "my-agent")
	if err != nil {
		t.Errorf("ValidateRuntimeManaged = %v, want nil for internal agent", err)
	}
}

func TestValidateRuntimeManaged_ExternalFails(t *testing.T) {
	agent := &amsvc.AgentDocument{
		Metadata: amsvc.DocumentMetadata{Name: "ext-agent", Annotations: ProjectAnnotations("proj")},
		Spec: amsvc.AgentSpec{
			DisplayName:  "Ext",
			Provisioning: amsvc.AgentProvisioning{Type: amsvc.AgentProvisioningKind("external")},
		},
	}
	client := newGetAgentServer(t, agent, http.StatusOK)

	err := ValidateRuntimeManaged(context.Background(), client, "org", "proj", "ext-agent")
	if err == nil {
		t.Fatal("ValidateRuntimeManaged = nil, want error for external agent")
	}
	var cliErr clierr.CLIError
	if !errors.As(err, &cliErr) {
		t.Fatalf("error is not CLIError: %T", err)
	}
	if cliErr.Code != clierr.Validation {
		t.Errorf("code = %q, want %q", cliErr.Code, clierr.Validation)
	}
	if !strings.Contains(cliErr.Message, "Runtime logs and metrics") {
		t.Errorf("message = %q, want to contain 'Runtime logs and metrics'", cliErr.Message)
	}
}

func TestValidateRuntimeManaged_NotFoundReturnsServerError(t *testing.T) {
	client := newGetAgentServer(t, nil, http.StatusNotFound)

	err := ValidateRuntimeManaged(context.Background(), client, "org", "proj", "missing")
	if err == nil {
		t.Fatal("ValidateRuntimeManaged = nil, want error for 404")
	}
	var cliErr clierr.CLIError
	if !errors.As(err, &cliErr) {
		t.Fatalf("error is not CLIError: %T", err)
	}
	if cliErr.Code == clierr.Validation {
		t.Error("404 should not produce Validation code")
	}
}

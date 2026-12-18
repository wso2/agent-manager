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

package gwmcp

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsvc"
)

type stubAgentConfigService struct {
	gwsvc.AgentConfigurationService
	createFunc func(ctx context.Context, ouID, projectName, agentID string, req gwmodels.CreateAgentModelConfigRequest, createdBy string) (*gwmodels.AgentModelConfigResponse, error)
}

func (s *stubAgentConfigService) Create(
	ctx context.Context,
	ouID, projectName, agentID string,
	req gwmodels.CreateAgentModelConfigRequest,
	createdBy string,
) (*gwmodels.AgentModelConfigResponse, error) {
	return s.createFunc(ctx, ouID, projectName, agentID, req, createdBy)
}

func TestAgentConfigHandlerCreateAgentConfigRecordsCallerSubject(t *testing.T) {
	tests := []struct {
		name      string
		principal *modkit.Principal
		want      string
	}{
		{
			name:      "signed-in user",
			principal: &modkit.Principal{User: "alice"},
			want:      "alice",
		},
		{
			name:      "no user principal falls back to system",
			principal: nil,
			want:      gwmodels.UserRoleSystem,
		},
		{
			name:      "client credentials without user falls back to system",
			principal: &modkit.Principal{ClientID: "svc-client"},
			want:      gwmodels.UserRoleSystem,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotCreatedBy string
			stub := &stubAgentConfigService{
				createFunc: func(_ context.Context, _, _, _ string, _ gwmodels.CreateAgentModelConfigRequest, createdBy string) (*gwmodels.AgentModelConfigResponse, error) {
					gotCreatedBy = createdBy
					return &gwmodels.AgentModelConfigResponse{UUID: "cfg-1"}, nil
				},
			}
			handler := NewAgentConfigHandler(stub)

			ctx := context.Background()
			if tt.principal != nil {
				ctx = modkit.WithPrincipal(ctx, *tt.principal)
			}

			resp, err := handler.CreateAgentConfig(ctx, testOrgName, testProjectName, testAgentName, gwmodels.CreateAgentModelConfigRequest{
				Name: "cfg",
				Type: gwmodels.AgentConfigTypeLLM,
			})
			require.NoError(t, err)
			require.NotNil(t, resp)
			require.Equal(t, tt.want, gotCreatedBy)
		})
	}
}

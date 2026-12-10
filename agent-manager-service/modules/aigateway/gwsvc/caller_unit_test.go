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

package gwsvc

import (
	"context"
	"log/slog"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
)

func TestCallerSubject(t *testing.T) {
	tests := []struct {
		name string
		ctx  context.Context
		want string
	}{
		{
			name: "returns user subject when principal is present",
			ctx:  modkit.WithPrincipal(context.Background(), modkit.Principal{User: "alice"}),
			want: "alice",
		},
		{
			name: "falls back to system when principal user is empty",
			ctx:  modkit.WithPrincipal(context.Background(), modkit.Principal{ClientID: "svc-client"}),
			want: gwmodels.UserRoleSystem,
		},
		{
			name: "falls back to system when no principal is set",
			ctx:  context.Background(),
			want: gwmodels.UserRoleSystem,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, CallerSubject(tt.ctx))
		})
	}
}

func TestAgentConfigUpdateProxyCreationRecordsCallerSubject(t *testing.T) {
	cases := []struct {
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
	}

	newFixture := func(t *testing.T) (*llmPlacementFixture, *string) {
		t.Helper()
		f := newLLMPlacementFixture(t, "dev")
		p := f.provider("self-p", gwmodels.GatewayHostingSelfHosted)
		selfHosted := f.placedOn[p.UUID]
		selfHosted.GatewayFunctionalityType = gwmodels.GatewayRoleBoth
		f.gatewayRepo.ListWithFiltersFunc = func(gwrepo.GatewayFilterOptions) ([]*gwmodels.Gateway, error) {
			return []*gwmodels.Gateway{selfHosted}, nil
		}
		f.svc.logger = slog.Default()
		f.svc.ocClient = gwtest.Merge(f.svc.ocClient, &gwtest.Core{
			GetProjectFunc: func(context.Context, string, string) (*modkit.Project, error) {
				return &modkit.Project{ID: uuid.NewString()}, nil
			},
		})
		var captured string
		f.svc.llmProxyService = NewLLMProxyService(
			&gwrepomocks.LLMProxyRepositoryMock{
				ExistsFunc: func(string, string) (bool, error) { return false, nil },
				CreateFunc: func(_ context.Context, proxy *gwmodels.LLMProxy, _, _, _, _ string) error {
					captured = proxy.CreatedBy
					return errReachedProxyWrite
				},
			},
			&gwrepomocks.LLMProviderRepositoryMock{
				GetByUUIDFunc: func(context.Context, string, string) (*gwmodels.LLMProvider, error) { return p, nil },
			},
		)
		return f, &captured
	}

	ctxFor := func(p *modkit.Principal) context.Context {
		ctx := context.Background()
		if p != nil {
			ctx = modkit.WithPrincipal(ctx, *p)
		}
		return ctx
	}

	t.Run("processNewEnv", func(t *testing.T) {
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				f, captured := newFixture(t)
				config := &gwmodels.AgentConfiguration{UUID: uuid.New(), OUID: llmPlacementOU, ProjectName: "proj", AgentID: "agent", Name: "cfg"}
				_, _, err := f.svc.processNewEnv(ctxFor(tc.principal), config.UUID, config, f.envs["dev"], f.env("dev"), "dev",
					gwmodels.EnvModelConfigRequest{ProviderName: "self-p"}, llmPlacementOU, nil, externalAgentPolicy, "")
				require.ErrorIs(t, err, errReachedProxyWrite)
				require.Equal(t, tc.want, *captured)
			})
		}
	})

	t.Run("processEnvProviderChange", func(t *testing.T) {
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				f, captured := newFixture(t)
				config := &gwmodels.AgentConfiguration{UUID: uuid.New(), OUID: llmPlacementOU, ProjectName: "proj", AgentID: "agent", Name: "cfg"}
				oldProvider := uuid.NewString()
				existing := &gwmodels.EnvAgentModelMapping{
					ConfigUUID:      config.UUID,
					EnvironmentUUID: f.env("dev"),
					LLMProxyUUID:    uuid.New(),
					LLMProxy:        &gwmodels.LLMProxy{Configuration: gwmodels.LLMProxyConfig{Provider: oldProvider}},
				}
				_, _, _, err := f.svc.processEnvProviderChange(ctxFor(tc.principal), config.UUID, config, f.envs["dev"], f.env("dev"), "dev",
					gwmodels.EnvModelConfigRequest{ProviderName: "self-p"}, existing, llmPlacementOU, nil, externalAgentPolicy, "")
				require.ErrorIs(t, err, errReachedProxyWrite)
				require.Equal(t, tc.want, *captured)
			})
		}
	})
}

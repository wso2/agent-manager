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
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
)

type modelsTargetingFunc func(ctx context.Context, orgID, providerID string) ([]modkit.Model, error)

func (f modelsTargetingFunc) ListModelsTargeting(ctx context.Context, orgID, providerID string) ([]modkit.Model, error) {
	return f(ctx, orgID, providerID)
}

// A provider can't come off a gateway where a Model that targets it is placed; it can where none is.
func TestModelsOnGatewayRefusesDroppingAProviderAModelNeeds(t *testing.T) {
	provider, onGW, elsewhere := uuid.New(), uuid.New(), uuid.New()
	router := modkit.Model{ID: onGW.String(), Handle: "router"}
	other := modkit.Model{ID: elsewhere.String(), Handle: "other"}
	repo := &gwrepomocks.DeploymentRepositoryMock{
		PlacedGatewaysFunc: func(_ context.Context, _ string, id uuid.UUID) ([]string, error) {
			if id == onGW {
				return []string{"gw-1"}, nil
			}
			return []string{"gw-2"}, nil
		},
	}
	s := &LLMProviderDeploymentService{deploymentRepo: repo}
	assert.NoError(t, s.modelsOnGateway(context.Background(), "org", provider, "gw-1"), "no lookup set: no check")

	var asked string
	s.SetModelLookup(modelsTargetingFunc(func(_ context.Context, _, providerID string) ([]modkit.Model, error) {
		asked = providerID
		return []modkit.Model{router, other}, nil
	}))
	err := s.modelsOnGateway(context.Background(), "org", provider, "gw-1")
	require.ErrorIs(t, err, gwerr.ErrLLMProviderUsedByModels)
	assert.Contains(t, err.Error(), "router")
	assert.NotContains(t, err.Error(), "other")
	assert.Equal(t, provider.String(), asked)

	assert.NoError(t, s.modelsOnGateway(context.Background(), "org", provider, "gw-3"), "no Model on that gateway")
}

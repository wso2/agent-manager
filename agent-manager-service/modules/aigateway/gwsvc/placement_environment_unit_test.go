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
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// Two gateways of one environment that the proxy is already on (what a failed move can leave) are refused when a
// request names both, and a request naming one of them is accepted so the placement can be repaired.
func TestValidatePlacementRefusesTwoPlacedGatewaysOfOneEnvironment(t *testing.T) {
	const ouID = "ou-acme"
	a, b := uuid.New(), uuid.New()
	environment := uuid.New()
	proxyUUID := uuid.New()

	proxies := &gwrepomocks.LLMProxyRepositoryMock{
		GetByIDFunc: func(_, _ string) (*gwmodels.LLMProxy, error) {
			return &gwmodels.LLMProxy{UUID: proxyUUID, Handle: "px"}, nil
		},
	}
	deployments := &gwrepomocks.DeploymentRepositoryMock{
		PlacedGatewaysFunc: func(context.Context, string, uuid.UUID) ([]string, error) {
			return []string{a.String(), b.String()}, nil
		},
	}
	names := map[string]string{a.String(): "gw-a", b.String(): "gw-b"}
	gateways := &gwrepomocks.GatewayRepositoryMock{
		GetByUUIDFunc: func(id string) (*gwmodels.Gateway, error) {
			return &gwmodels.Gateway{UUID: uuid.MustParse(id), OUID: ouID, Name: names[id]}, nil
		},
		GetEnvironmentMappingsByGatewayIDFunc: func(string) ([]gwmodels.GatewayEnvironmentMapping, error) {
			return []gwmodels.GatewayEnvironmentMapping{{EnvironmentUUID: environment}}, nil
		},
	}
	service := NewLLMProxyDeploymentService(nil, deployments, proxies, nil, gateways, nil, nil, nil, nil)

	_, err := service.ValidatePlacement(context.Background(), "px", ouID, []string{a.String(), b.String()})
	require.ErrorIs(t, err, httpx.ErrInvalidInput)
	require.ErrorIs(t, err, errPlacementFixed)
	require.ErrorContains(t, err, `gateways "gw-a" and "gw-b" belong to the same environment`,
		"the refusal names the gateways by the handles the caller wrote")

	order, err := service.ValidatePlacement(context.Background(), "px", ouID, []string{a.String()})
	require.NoError(t, err)
	require.Equal(t, []uuid.UUID{a}, order)
}

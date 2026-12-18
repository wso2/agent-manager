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

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
)

// budgetGatewaysEnv is a BudgetGateways over a recording hub with one egress gateway.
func budgetGatewaysEnv(t *testing.T, budgets gwrepo.BudgetRepository) (*BudgetGateways, *recordingEventHub) {
	t.Helper()
	hub := &recordingEventHub{}
	gateways := &gwrepomocks.GatewayRepositoryMock{
		ListWithFiltersCtxFunc: func(context.Context, gwrepo.GatewayFilterOptions) ([]*gwmodels.Gateway, error) {
			return []*gwmodels.Gateway{{UUID: uuid.New(), OUID: budgetTestOrg, GatewayFunctionalityType: gwmodels.GatewayRoleEgress}}, nil
		},
	}
	return NewBudgetGateways(NewGatewayEventsService(hub), gateways, budgets), hub
}

func budgetWithOrigin(origin gwmodels.BudgetOrigin) *gwmodels.Budget {
	return &gwmodels.Budget{ID: uuid.New(), OrgID: budgetTestOrg, Name: "team-" + string(origin), Key: "key-" + string(origin), Origin: origin}
}

// An imported budget never reaches a gateway; a console budget does.
func TestImportedBudgetNotBroadcast(t *testing.T) {
	g, hub := budgetGatewaysEnv(t, nil)
	imported := budgetWithOrigin(gwmodels.BudgetOriginGateway)
	ctx := context.Background()

	g.SendBudget(ctx, imported, true)
	g.SendBudget(ctx, imported, false)
	g.SendBudgetDeleted(ctx, imported)
	assert.Empty(t, hub.published, "an imported budget is not broadcast")

	console := budgetWithOrigin(gwmodels.BudgetOriginControlPlane)
	g.SendBudget(ctx, console, true)
	g.SendBudgetDeleted(ctx, console)
	require.Len(t, hub.published, 2, "a console budget is broadcast")
	assert.Equal(t, BudgetEventCreated, string(hub.published[0].EventType))
	assert.Equal(t, BudgetEventDeleted, string(hub.published[1].EventType))
}

// A gateway's connect list holds the console budgets only.
func TestForGatewaySkipsImported(t *testing.T) {
	console := budgetWithOrigin(gwmodels.BudgetOriginControlPlane)
	imported := budgetWithOrigin(gwmodels.BudgetOriginGateway)
	budgets := &gwrepomocks.BudgetRepositoryMock{
		ListFunc: func(context.Context, string) ([]gwmodels.Budget, error) {
			return []gwmodels.Budget{*imported, *console}, nil
		},
	}
	g, _ := budgetGatewaysEnv(t, budgets)
	gateway := &gwmodels.Gateway{OUID: budgetTestOrg, GatewayFunctionalityType: gwmodels.GatewayRoleEgress}

	list, err := g.ForGateway(context.Background(), budgetTestOrg, gateway)

	require.NoError(t, err)
	require.Len(t, list, 1, "only the console budget is listed")
	assert.Equal(t, console.ID.String(), list[0].BudgetID)
}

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

package aigateway

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/subplanv1"
)

// recordingPlanGateways records the plan changes sent to gateways, and fails each with err.
type recordingPlanGateways struct {
	sent []string
	err  error
}

func (g *recordingPlanGateways) PlanChanged(_ context.Context, orgID string, action subplanv1.Action, p subplanv1.Plan) error {
	g.sent = append(g.sent, orgID+" "+string(action)+" "+p.ID+" "+p.Handle+" "+p.Name)
	return g.err
}

// A deleted plan's event tells the organization's gateways to drop it; an event that can't be read, or a send
// that fails, is an error that says which, so the event is retried.
func TestPlanDeletedTellsTheGateways(t *testing.T) {
	data, err := json.Marshal(modkit.SubscriptionPlan{ID: "p-1", Handle: "gold", DisplayName: "Gold"})
	require.NoError(t, err)
	event := modkit.Event{Type: modkit.EventSubscriptionPlanDeleted, OrgID: "org-1", Data: data}

	gateways := &recordingPlanGateways{}
	require.NoError(t, planDeleted(gateways)(context.Background(), event))
	assert.Equal(t, []string{"org-1 " + string(subplanv1.Deleted) + " p-1 gold Gold"}, gateways.sent)

	gateways = &recordingPlanGateways{}
	err = planDeleted(gateways)(context.Background(), modkit.Event{OrgID: "org-1", Data: []byte("{")})
	require.ErrorContains(t, err, "decode deleted subscription plan event")
	assert.Empty(t, gateways.sent)

	down := errors.New("gateways down")
	gateways = &recordingPlanGateways{err: down}
	err = planDeleted(gateways)(context.Background(), event)
	require.ErrorIs(t, err, down)
	assert.ErrorContains(t, err, "p-1")
}

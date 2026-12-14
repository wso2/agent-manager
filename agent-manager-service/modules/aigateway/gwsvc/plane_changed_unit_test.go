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
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/spankeyv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
)

// planeOrgGateways lists the gateways it holds for one organization.
type planeOrgGateways struct {
	org  string
	list []*gwmodels.Gateway
	err  error
}

func (g planeOrgGateways) GetByOrganizationID(_ context.Context, ouID string) ([]*gwmodels.Gateway, error) {
	if ouID != g.org {
		return nil, g.err
	}
	return g.list, g.err
}

// TestPlaneChangedSendsEachGatewayOfTheOrganization: when an organization
// connects or disconnects its own observability plane, each of its gateways,
// and no other, is sent where its spans go.
func TestPlaneChangedSendsEachGatewayOfTheOrganization(t *testing.T) {
	org := uuid.NewString()
	gw1, gw2 := uuid.New(), uuid.New()
	var sent []string
	publish := func(_ context.Context, tx *gorm.DB, gatewayID string) error {
		assert.Nil(t, tx)
		sent = append(sent, gatewayID)
		return nil
	}
	gateways := planeOrgGateways{org: org, list: []*gwmodels.Gateway{{UUID: gw1}, nil, {UUID: gw2}}}
	handle := PlaneChangedHandler(gateways, publish)
	require.NoError(t, handle(context.Background(), modkit.Event{}, spankeyv1.PlaneChange{OrgID: org}))
	assert.Equal(t, []string{gw1.String(), gw2.String()}, sent)

	sent = nil
	require.NoError(t, handle(context.Background(), modkit.Event{}, spankeyv1.PlaneChange{OrgID: uuid.NewString()}))
	assert.Empty(t, sent, "another organization's gateways are sent nothing")

	down := errors.New("database down")
	assert.ErrorIs(t, PlaneChangedHandler(planeOrgGateways{org: org, err: down}, publish)(context.Background(), modkit.Event{},
		spankeyv1.PlaneChange{OrgID: org}), down, "a failure is returned, so the event is delivered again")
	failing := func(context.Context, *gorm.DB, string) error { return down }
	assert.ErrorIs(t, PlaneChangedHandler(gateways, failing)(context.Background(), modkit.Event{},
		spankeyv1.PlaneChange{OrgID: org}), down)
	assert.NoError(t, PlaneChangedHandler(gateways, nil)(context.Background(), modkit.Event{},
		spankeyv1.PlaneChange{OrgID: org}), "with no event hub there is nothing to send")
}

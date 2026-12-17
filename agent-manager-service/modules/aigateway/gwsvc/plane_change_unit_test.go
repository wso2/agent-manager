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
}

func (g planeOrgGateways) GetByOrganizationID(_ context.Context, ouID string) ([]*gwmodels.Gateway, error) {
	if ouID != g.org {
		return nil, nil
	}
	return g.list, nil
}

// planeKeysStub records the organizations whose keys it dropped, and fails with err.
type planeKeysStub struct {
	dropped []string
	err     error
}

func (k *planeKeysStub) PlaneChanged(_ context.Context, orgID string) error {
	k.dropped = append(k.dropped, orgID)
	return k.err
}

// TestPlaneChangeDropsTheKeysThenSendsEachGatewayOfTheOrganization: after an organization moves to another plane its
// keys are dropped first, then each of its gateways, and no other, is sent where its spans go.
func TestPlaneChangeDropsTheKeysThenSendsEachGatewayOfTheOrganization(t *testing.T) {
	org := uuid.NewString()
	gw1, gw2 := uuid.New(), uuid.New()
	gateways := planeOrgGateways{org: org, list: []*gwmodels.Gateway{{UUID: gw1}, nil, {UUID: gw2}}}
	keys := &planeKeysStub{}
	var sent []string
	publish := func(_ context.Context, tx *gorm.DB, gatewayID string) error {
		assert.Nil(t, tx, "sent after the move committed")
		assert.Len(t, keys.dropped, 1, "the keys are dropped before a gateway asks for a new one")
		sent = append(sent, gatewayID)
		return nil
	}
	handle := PlaneChangeHandler(keys, gateways, publish)

	require.NoError(t, handle(context.Background(), modkit.Event{}, spankeyv1.PlaneChange{OrgID: org}))
	assert.Equal(t, []string{gw1.String(), gw2.String()}, sent)

	sent, keys.dropped = nil, nil
	require.NoError(t, handle(context.Background(), modkit.Event{OrgID: org}, spankeyv1.PlaneChange{}), "the event's organization")
	assert.Equal(t, []string{gw1.String(), gw2.String()}, sent)

	sent, keys.dropped = nil, nil
	require.NoError(t, handle(context.Background(), modkit.Event{}, spankeyv1.PlaneChange{OrgID: uuid.NewString()}))
	assert.Empty(t, sent, "another organization's gateways")
}

// TestPlaneChangeIsRetriedWhenItsKeysCantBeDropped: a failed drop sends no gateway anything, so a retry does both.
func TestPlaneChangeIsRetriedWhenItsKeysCantBeDropped(t *testing.T) {
	org := uuid.NewString()
	keys := &planeKeysStub{err: errors.New("database down")}
	called := false
	handle := PlaneChangeHandler(keys, planeOrgGateways{org: org, list: []*gwmodels.Gateway{{UUID: uuid.New()}}},
		func(context.Context, *gorm.DB, string) error { called = true; return nil })
	require.Error(t, handle(context.Background(), modkit.Event{}, spankeyv1.PlaneChange{OrgID: org}))
	assert.False(t, called)
}

// TestPlaneChangeWithNoKeysOrNoEventsDoesWhatItCan: with gateway keys off nothing is dropped, and with no event hub
// no gateway is sent anything.
func TestPlaneChangeWithNoKeysOrNoEventsDoesWhatItCan(t *testing.T) {
	org := uuid.NewString()
	gateways := planeOrgGateways{org: org, list: []*gwmodels.Gateway{{UUID: uuid.New()}}}
	var sent int
	require.NoError(t, PlaneChangeHandler(nil, gateways, func(context.Context, *gorm.DB, string) error { sent++; return nil })(
		context.Background(), modkit.Event{}, spankeyv1.PlaneChange{OrgID: org}))
	assert.Equal(t, 1, sent)
	keys := &planeKeysStub{}
	require.NoError(t, PlaneChangeHandler(keys, gateways, nil)(context.Background(), modkit.Event{}, spankeyv1.PlaneChange{OrgID: org}))
	assert.Equal(t, []string{org}, keys.dropped)
}

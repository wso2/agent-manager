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
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// handleRepo is a gateway repository holding the given gateways of org1, looked up by name within an organization.
func handleRepo(gateways ...*gwmodels.Gateway) *gwrepomocks.GatewayRepositoryMock {
	return &gwrepomocks.GatewayRepositoryMock{
		GetByNameAndOrgIDFunc: func(name, ouID string) (*gwmodels.Gateway, error) {
			for _, gw := range gateways {
				if gw.Name == name && gw.OUID == ouID {
					return gw, nil
				}
			}
			return nil, gwerr.ErrGatewayNotFound
		},
	}
}

func TestResolveGatewayHandles(t *testing.T) {
	prod := &gwmodels.Gateway{UUID: uuid.New(), OUID: "org1", Name: "prod-egress"}
	dev := &gwmodels.Gateway{UUID: uuid.New(), OUID: "org1", Name: "dev-egress"}
	foreign := &gwmodels.Gateway{UUID: uuid.New(), OUID: "org2", Name: "other-org-gw"}
	repo := handleRepo(prod, dev, foreign)

	t.Run("handles resolve to UUIDs in order", func(t *testing.T) {
		got, err := ResolveGatewayHandles(repo, "org1", []string{"dev-egress", " prod-egress "})
		require.NoError(t, err)
		assert.Equal(t, []string{dev.UUID.String(), prod.UUID.String()}, got)
	})

	t.Run("a gateway registered with a UUID-shaped name still resolves by it", func(t *testing.T) {
		legacy := &gwmodels.Gateway{UUID: uuid.New(), OUID: "org1", Name: uuid.NewString()}
		got, err := ResolveGatewayHandles(handleRepo(prod, legacy), "org1", []string{legacy.Name})
		require.NoError(t, err)
		assert.Equal(t, []string{legacy.UUID.String()}, got)
	})

	t.Run("absent stays absent and empty stays empty", func(t *testing.T) {
		got, err := ResolveGatewayHandles(repo, "org1", nil)
		require.NoError(t, err)
		assert.Nil(t, got, "an absent list leaves the placement alone")

		got, err = ResolveGatewayHandles(repo, "org1", []string{})
		require.NoError(t, err)
		require.NotNil(t, got, "an empty list undeploys everywhere")
		assert.Empty(t, got)
	})

	refusals := []struct {
		name     string
		handles  []string
		contains string
	}{
		{"unknown handle", []string{"no-such-gw"}, `gateway "no-such-gw" not found`},
		{"another organization's gateway", []string{"other-org-gw"}, "not found"},
		{"a UUID", []string{prod.UUID.String()}, "not its UUID"},
		{"a UUID in another form", []string{strings.ToUpper(strings.ReplaceAll(prod.UUID.String(), "-", ""))}, "not its UUID"},
		{"an empty handle", []string{""}, "handle is empty"},
		{"listed twice", []string{"prod-egress", "prod-egress"}, "listed more than once"},
	}
	for _, tc := range refusals {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ResolveGatewayHandles(repo, "org1", tc.handles)
			require.ErrorIs(t, err, httpx.ErrInvalidInput)
			assert.ErrorContains(t, err, tc.contains)
			assert.Nil(t, got)
		})
	}

	t.Run("a failed lookup is not a 400", func(t *testing.T) {
		boom := errors.New("database unavailable")
		failing := &gwrepomocks.GatewayRepositoryMock{
			GetByNameAndOrgIDFunc: func(string, string) (*gwmodels.Gateway, error) { return nil, boom },
		}
		_, err := ResolveGatewayHandles(failing, "org1", []string{"prod-egress"})
		require.ErrorIs(t, err, boom)
		assert.NotErrorIs(t, err, httpx.ErrInvalidInput)
	})
}

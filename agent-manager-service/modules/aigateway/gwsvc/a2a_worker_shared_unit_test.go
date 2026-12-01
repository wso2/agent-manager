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
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
)

func TestUserFacingA2AErrorShowsOnlyPublicMessages(t *testing.T) {
	public := newA2APublicError("agent card request returned HTTP 404", nil)
	assert.Equal(t, "agent card request returned HTTP 404", userFacingA2AError(public, "fallback"))
	assert.Equal(t, "agent card request returned HTTP 404",
		userFacingA2AError(fmt.Errorf("outer: %w", public), "fallback"), "wrapping keeps it public")
	assert.Equal(t, "fallback",
		userFacingA2AError(errors.New("failed to connect to `user=ams database=amdb`: SQLSTATE 28P01"), "fallback"))
}

func TestPrefixA2APublicErrorKeepsThePrefixOnlyWhenPublic(t *testing.T) {
	err := prefixA2APublicError("http://gw/a", newA2APublicError("agent card request returned HTTP 404", nil))
	assert.Equal(t, "http://gw/a: agent card request returned HTTP 404", userFacingA2AError(err, "fallback"))

	raw := errors.New("dial tcp 10.0.0.5:8080: connect: refused")
	wrapped := prefixA2APublicError("http://gw/a", raw)
	assert.Equal(t, "fallback", userFacingA2AError(wrapped, "fallback"))
	assert.ErrorIs(t, wrapped, raw)
}

func TestA2ALogErrorExposesTheHiddenCauseOnlyForLogs(t *testing.T) {
	err := prefixA2APublicError("http://gw/a", newA2APublicError("could not reach the agent card URL",
		errors.New("dial tcp 10.0.0.5:8080: connect: connection refused")))
	logged := a2aLogError(err)
	assert.Contains(t, logged, "could not reach the agent card URL")
	assert.Contains(t, logged, "dial tcp 10.0.0.5:8080")
	assert.NotContains(t, userFacingA2AError(err, "fallback"), "10.0.0.5")
}

func TestDrainWithinLeaseRunsEveryRowWithinTheConcurrencyCap(t *testing.T) {
	var mu sync.Mutex
	var inFlight, peak, ran int
	rows := make([]int, 3*a2aWorkerConcurrency)

	drainWithinLease(context.Background(), testLogger(), time.Now().Add(time.Minute), rows, "test", func(context.Context, int) {
		mu.Lock()
		inFlight++
		peak = max(peak, inFlight)
		mu.Unlock()
		time.Sleep(5 * time.Millisecond)
		mu.Lock()
		inFlight--
		ran++
		mu.Unlock()
	})

	assert.Equal(t, len(rows), ran, "it returns only once every started row is done")
	assert.LessOrEqual(t, peak, a2aWorkerConcurrency)
	assert.Greater(t, peak, 1, "rows overlap")
}

func TestDrainWithinLeaseStartsNoRowOnceTheLeaseIsSpent(t *testing.T) {
	var ran atomic.Int32

	drainWithinLease(context.Background(), testLogger(), time.Now().Add(-time.Second), []int{1, 2}, "test",
		func(context.Context, int) { ran.Add(1) })

	assert.Zero(t, ran.Load())
}

// Inbound A2A traffic is routed through the platform's gateway, never a customer's self-hosted one: self-hosted
// gateways are egress-only (chk_gateways_self_hosted_egress), so the ingress role filter excludes them.
func TestFindIngressGateway_IngressRolesOnly(t *testing.T) {
	env := uuid.New()
	managed := newGateway(t, gwmodels.GatewayRoleIngress, true)
	var got gwrepo.GatewayFilterOptions
	repo := &gwrepomocks.GatewayRepositoryMock{
		ListWithFiltersFunc: func(f gwrepo.GatewayFilterOptions) ([]*gwmodels.Gateway, error) {
			got = f
			return []*gwmodels.Gateway{managed}, nil
		},
	}

	gateway, err := findIngressGateway(repo, "org", env)

	require.NoError(t, err)
	assert.Equal(t, managed, gateway)
	assert.Equal(t, gwmodels.IngressGatewayRoles, got.FunctionalityTypeIn)
}

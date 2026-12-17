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
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// lockingCore locks the plans it knows by handle, records each lock, and fails the lock of a plan named "broken".
type lockingCore struct {
	modkit.CoreAPI
	plans  map[string]modkit.SubscriptionPlan
	locked []string
}

func (c *lockingCore) LockSubscriptionPlan(_ context.Context, _ *gorm.DB, _ string, handle string) (modkit.SubscriptionPlan, error) {
	c.locked = append(c.locked, handle)
	if handle == "broken" {
		return modkit.SubscriptionPlan{}, errors.New("database down")
	}
	p, ok := c.plans[handle]
	if !ok {
		return modkit.SubscriptionPlan{}, modkit.ErrNotFound
	}
	return p, nil
}

// An MCP proxy save locks each plan it starts to offer, in handle order, and refuses one that is gone or
// deprecated; a plan it already offers isn't locked again, and a host with no core locks nothing.
func TestLockAddedPlans(t *testing.T) {
	ctx := context.Background()
	deprecatedAt := time.Now()
	core := &lockingCore{plans: map[string]modkit.SubscriptionPlan{
		"bronze": {Handle: "bronze"}, "gold": {Handle: "gold"}, "old": {Handle: "old", DeprecatedAt: &deprecatedAt},
	}}
	s := &MCPProxyService{coreAPI: core}

	require.NoError(t, s.lockAddedPlans(ctx, nil, "org", []string{"gold", "bronze", "old"}, []string{"old"}))
	assert.Equal(t, []string{"bronze", "gold"}, core.locked, "added plans only, in handle order")

	err := s.lockAddedPlans(ctx, nil, "org", []string{"missing"}, nil)
	require.ErrorIs(t, err, httpx.ErrInvalidInput)
	assert.ErrorContains(t, err, `"missing" was not found`)

	err = s.lockAddedPlans(ctx, nil, "org", []string{"old"}, nil)
	require.ErrorIs(t, err, httpx.ErrInvalidInput)
	assert.ErrorContains(t, err, "deprecated")

	err = s.lockAddedPlans(ctx, nil, "org", []string{"broken"}, nil)
	require.Error(t, err)
	assert.NotErrorIs(t, err, httpx.ErrInvalidInput)
	assert.ErrorContains(t, err, "failed to lock subscription plan broken")

	require.NoError(t, (&MCPProxyService{}).lockAddedPlans(ctx, nil, "org", []string{"gold"}, nil), "no core, no locks")
}

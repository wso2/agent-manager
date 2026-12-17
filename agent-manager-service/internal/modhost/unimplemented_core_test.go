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

package modhost

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
)

// A host with no core (a CLI host) answers every subscription plan call with ErrNotImplemented, so a module tells
// it apart from a plan that isn't there.
func TestUnimplementedCoreSubscriptionPlans(t *testing.T) {
	ctx := context.Background()
	core := unimplementedCore{}

	_, err := core.GetSubscriptionPlan(ctx, "org", "gold")
	require.ErrorIs(t, err, modkit.ErrNotImplemented)
	_, err = core.GetSubscriptionPlanByID(ctx, "org", "id")
	require.ErrorIs(t, err, modkit.ErrNotImplemented)
	plans, err := core.ListSubscriptionPlans(ctx, "org")
	require.ErrorIs(t, err, modkit.ErrNotImplemented)
	assert.Nil(t, plans)
	require.ErrorIs(t, core.ApplySubscriptionPlanSourceChange(ctx, modkit.SubscriptionPlanSourceChange{}), modkit.ErrNotImplemented)
	require.ErrorIs(t, core.DeprecateSubscriptionPlanFromSource(ctx, "org", "portal", "gold", time.Now()), modkit.ErrNotImplemented)
	require.ErrorIs(t, core.DeleteSubscriptionPlanFromSource(ctx, "org", "portal", "gold", time.Now()), modkit.ErrNotImplemented)
	_, err = core.LockSubscriptionPlan(ctx, nil, "org", "gold")
	require.ErrorIs(t, err, modkit.ErrNotImplemented)
	_, err = core.LockSubscriptionPlanByID(ctx, nil, "org", "id")
	require.ErrorIs(t, err, modkit.ErrNotImplemented)
}

// The core's plan events can be subscribed to like its other events.
func TestPlanEventsAreCoreEvents(t *testing.T) {
	h := &Host{}
	for _, e := range []string{modkit.EventSubscriptionPlanCreated, modkit.EventSubscriptionPlanUpdated} {
		assert.True(t, h.knownEvent(e), e)
	}
}

// A subscription plan takes only Validate hooks, which a locked-field update runs.
func TestPlanHooksAreValidateOnly(t *testing.T) {
	noop := func(context.Context, modkit.HookRequest) error { return nil }
	d := &deleteHooks{module: "m"}
	d.OnDelete(modkit.ResourceSubscriptionPlan, modkit.Validate, noop)
	assert.Empty(t, d.errs)
	assert.Len(t, d.entries, 1)
	d.OnDelete(modkit.ResourceSubscriptionPlan, modkit.Finalize, noop)
	require.Len(t, d.errs, 1)
	assert.Contains(t, d.errs[0].Error(), "subscription plans take only")
}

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

package gwtest

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

// The test core has no plan store: a test that reaches the core's plan sources or plan locks panics, naming the
// call, instead of passing on a zero plan.
func TestCorePlanSourcesAndLocksPanic(t *testing.T) {
	ctx := context.Background()
	c := &Core{}
	assert.PanicsWithValue(t, "gwtest.Core: DeprecateSubscriptionPlanFromSource", func() {
		_ = c.DeprecateSubscriptionPlanFromSource(ctx, "org", "portal", "gold", time.Now())
	})
	assert.PanicsWithValue(t, "gwtest.Core: DeleteSubscriptionPlanFromSource", func() {
		_ = c.DeleteSubscriptionPlanFromSource(ctx, "org", "portal", "gold", time.Now())
	})
	assert.PanicsWithValue(t, "gwtest.Core: LockSubscriptionPlan", func() {
		_, _ = c.LockSubscriptionPlan(ctx, nil, "org", "gold")
	})
	assert.PanicsWithValue(t, "gwtest.Core: LockSubscriptionPlanByID", func() {
		_, _ = c.LockSubscriptionPlanByID(ctx, nil, "org", "id")
	})
}

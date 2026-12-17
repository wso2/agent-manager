//go:build integration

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

package repositories

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/subplanv1"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/subscriptionplan"
)

// failingPlans is the plan service whose count named by failing fails with err; the other counts find nothing.
func failingPlans(failing string, err error) *planService {
	count := func(name string) func(context.Context, *gorm.DB, string, string) (int, error) {
		return func(context.Context, *gorm.DB, string, string) (int, error) {
			if name == failing {
				return 0, err
			}
			return 0, nil
		}
	}
	s := &planService{db: db.GetDB(), log: slog.Default(), now: time.Now}
	s.subscriptions = func() (subplanv1.SubscriptionCounter, bool) { return count("subscriptions"), true }
	s.publications = func() (subplanv1.PublicationCounter, bool) { return count("listings"), true }
	s.offersInTx = func() (subplanv1.OfferCounterInTx, bool) { return count("offers"), true }
	return s
}

// A count that fails refuses the delete with that error, not as in use, and keeps the plan; a deletion from the
// source whose count fails is the error too, so the delivery is retried.
func TestSubscriptionPlanDeleteCountFailures(t *testing.T) {
	ctx := context.Background()
	down := errors.New("database down")
	for name, says := range map[string]string{
		"subscriptions": "count subscriptions on plan",
		"listings":      "count the developer portal listings offering plan",
		"offers":        "count the MCP proxies offering plan",
	} {
		t.Run(name, func(t *testing.T) {
			ou := newOrg(t)
			_, err := NewSubscriptionPlanRepo(db.GetDB()).Create(ctx, ou, "alice", &models.SubscriptionPlan{Handle: "gold", Name: "Gold"})
			require.NoError(t, err)
			plans := failingPlans(name, down)
			_, err = plans.Delete(ctx, ou, "gold", "admin")
			require.ErrorIs(t, err, down)
			assert.ErrorContains(t, err, says)
			var inUse *subscriptionplan.InUseError
			assert.NotErrorAs(t, err, &inUse)
			_, err = plans.Get(ctx, ou, "gold")
			require.NoError(t, err, "the plan is kept")
		})
	}

	t.Run("a deletion from the source whose count fails", func(t *testing.T) {
		ou := newOrg(t)
		own := modkit.WithOrgID(ctx, ou)
		require.NoError(t, NewCoreReadAPI(db.GetDB(), nil, nil).ApplySubscriptionPlanSourceChange(own, modkit.SubscriptionPlanSourceChange{
			OrgID: ou, Origin: "developer-portal", Handle: "portal-gold", DisplayName: "Gold", Created: true,
			OccurredAt: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC),
		}))
		err := failingPlans("subscriptions", down).DeleteFromSource(own, ou, "developer-portal", "portal-gold",
			time.Date(2026, 12, 1, 11, 0, 0, 0, time.UTC))
		require.ErrorIs(t, err, down)
	})
}

// The delete leaves a plan made again with the handle since the caller read it.
func TestSubscriptionPlanDeleteLeavesAPlanMadeAgain(t *testing.T) {
	ctx := context.Background()
	ou := newOrg(t)
	_, err := NewSubscriptionPlanRepo(db.GetDB()).Create(ctx, ou, "alice", &models.SubscriptionPlan{Handle: "gold", Name: "Gold"})
	require.NoError(t, err)
	zero := 0
	deleted, stale, err := countingPlans(&zero, &zero, &zero).deleteUnused(ctx, ou, "gold", "admin", uuid.NewString(), nil)
	require.ErrorIs(t, err, subscriptionplan.ErrNotFound)
	assert.Nil(t, deleted)
	assert.False(t, stale)
	_, err = NewSubscriptionPlanRepo(db.GetDB()).Get(ctx, ou, "gold")
	require.NoError(t, err, "the plan is kept")
}

// A plan is locked only inside a transaction, by an id that is a UUID, and only through the plan service.
func TestSubscriptionPlanLockRefusals(t *testing.T) {
	ctx := context.Background()
	ou := newOrg(t)
	own := modkit.WithOrgID(ctx, ou)
	api := NewCoreReadAPI(db.GetDB(), nil, nil)

	_, err := api.LockSubscriptionPlan(own, nil, ou, "gold")
	require.ErrorContains(t, err, "needs a transaction")

	require.NoError(t, db.GetDB().Transaction(func(tx *gorm.DB) error {
		_, err := api.LockSubscriptionPlanByID(own, tx, ou, "not-a-uuid")
		require.ErrorIs(t, err, modkit.ErrNotFound)
		_, err = lockPlanTx(tx, struct{ SubscriptionPlanRepository }{}, ou, "gold", false)
		require.ErrorContains(t, err, "no plan service to lock with")
		return nil
	}))
}

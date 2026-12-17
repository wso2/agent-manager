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
	"time"

	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/subscriptionplan"
)

// Subscription plans in the core read API: modules read plans, and the AI Hub copies in the plans a developer
// portal sends it. Each call goes through the plan rules of SubscriptionPlanRepository.

func (c *coreReadAPI) plans() SubscriptionPlanRepository { return NewSubscriptionPlanRepo(c.db) }

// planErr turns the repository's not found into modkit.ErrNotFound.
func planErr(err error) error {
	if errors.Is(err, subscriptionplan.ErrNotFound) {
		return modkit.ErrNotFound
	}
	return err
}

// GetSubscriptionPlan is the organization's plan with the handle.
func (c *coreReadAPI) GetSubscriptionPlan(ctx context.Context, orgID, handle string) (modkit.SubscriptionPlan, error) {
	if foreign(ctx, orgID) {
		return modkit.SubscriptionPlan{}, modkit.ErrNotFound
	}
	p, err := c.plans().Get(ctx, orgID, handle)
	if err != nil {
		return modkit.SubscriptionPlan{}, planErr(err)
	}
	return SubscriptionPlanObject(p), nil
}

// GetSubscriptionPlanByID is the organization's plan with the id.
func (c *coreReadAPI) GetSubscriptionPlanByID(ctx context.Context, orgID, id string) (modkit.SubscriptionPlan, error) {
	if foreign(ctx, orgID) {
		return modkit.SubscriptionPlan{}, modkit.ErrNotFound
	}
	p, err := c.plans().GetByID(ctx, orgID, id)
	if err != nil {
		return modkit.SubscriptionPlan{}, planErr(err)
	}
	return SubscriptionPlanObject(p), nil
}

// ListSubscriptionPlans lists the organization's plans, deprecated ones included.
func (c *coreReadAPI) ListSubscriptionPlans(ctx context.Context, orgID string) ([]modkit.SubscriptionPlan, error) {
	if foreign(ctx, orgID) {
		return nil, modkit.ErrNotFound
	}
	plans, err := c.plans().ListAll(ctx, orgID)
	if err != nil {
		return nil, err
	}
	out := make([]modkit.SubscriptionPlan, 0, len(plans))
	for _, p := range plans {
		out = append(out, SubscriptionPlanObject(p))
	}
	return out, nil
}

// ApplySubscriptionPlanSourceChange copies in a plan created or changed at its source.
func (c *coreReadAPI) ApplySubscriptionPlanSourceChange(ctx context.Context, ch modkit.SubscriptionPlanSourceChange) error {
	if foreign(ctx, ch.OrgID) {
		return modkit.ErrNotFound
	}
	change := SubscriptionPlanSourceChange{
		OrgID: ch.OrgID, Origin: ch.Origin, Handle: ch.Handle, Name: ch.DisplayName, Description: ch.Description,
		Paid: ch.Paid, Created: ch.Created, OccurredAt: ch.OccurredAt,
	}
	if ch.Conditions != nil {
		conditions := make([]subscriptionplan.Condition, 0, len(*ch.Conditions))
		for _, cond := range *ch.Conditions {
			conditions = append(conditions, subscriptionplan.Condition(cond))
		}
		change.Conditions = &conditions
	}
	for _, w := range ch.RequestWindows {
		change.RequestWindows = append(change.RequestWindows, subscriptionplan.Window(w))
	}
	return c.plans().ApplyFromSource(ctx, change)
}

// DeprecateSubscriptionPlanFromSource follows a plan deprecated at its source by deprecating it.
func (c *coreReadAPI) DeprecateSubscriptionPlanFromSource(ctx context.Context, orgID, origin, handle string, occurredAt time.Time) error {
	if foreign(ctx, orgID) {
		return modkit.ErrNotFound
	}
	return c.plans().DeprecateFromSource(ctx, orgID, origin, handle, occurredAt)
}

// LockSubscriptionPlan locks a plan's row, by its handle, inside tx, and returns the plan.
func (c *coreReadAPI) LockSubscriptionPlan(ctx context.Context, tx *gorm.DB, orgID, handle string) (modkit.SubscriptionPlan, error) {
	return c.lockPlan(ctx, tx, orgID, handle, false)
}

// LockSubscriptionPlanByID locks the plan with the id inside tx, and returns it.
func (c *coreReadAPI) LockSubscriptionPlanByID(ctx context.Context, tx *gorm.DB, orgID, planID string) (modkit.SubscriptionPlan, error) {
	return c.lockPlan(ctx, tx, orgID, planID, true)
}

func (c *coreReadAPI) lockPlan(ctx context.Context, tx *gorm.DB, orgID, key string, byID bool) (modkit.SubscriptionPlan, error) {
	if tx == nil {
		return modkit.SubscriptionPlan{}, errors.New("modkit: LockSubscriptionPlan needs a transaction")
	}
	if foreign(ctx, orgID) {
		return modkit.SubscriptionPlan{}, modkit.ErrNotFound
	}
	p, err := lockPlanTx(tx.WithContext(ctx), c.plans(), orgID, key, byID)
	if err != nil {
		return modkit.SubscriptionPlan{}, planErr(err)
	}
	return SubscriptionPlanObject(p), nil
}

// DeleteSubscriptionPlanFromSource follows a plan deleted at its source by deleting it here too.
func (c *coreReadAPI) DeleteSubscriptionPlanFromSource(ctx context.Context, orgID, origin, handle string, occurredAt time.Time) error {
	if foreign(ctx, orgID) {
		return modkit.ErrNotFound
	}
	return c.plans().DeleteFromSource(ctx, orgID, origin, handle, occurredAt)
}

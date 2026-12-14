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

package gwrepo

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/notifyv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
)

// seedUsageBudget stores a budget for the test's organization and returns its id.
func seedUsageBudget(t *testing.T, org string) uuid.UUID {
	t.Helper()
	repo := NewBudgetRepository(db.GetDB(), nil)
	name := "usage-" + uuid.New().String()[:8]
	budget := &gwmodels.Budget{
		OrgID: org,
		Configuration: gwmodels.BudgetConfig{
			DisplayName: name,
			Status:      "enabled",
			Limit:       gwmodels.BudgetLimit{Amount: "100", Period: "monthly", Action: "block"},
		},
	}
	require.NoError(t, repo.CreateForControlPlane(context.Background(), budget, name))
	t.Cleanup(func() { _ = repo.Delete(context.Background(), org, name) })
	return budget.ID
}

func usageRow(org string, budget uuid.UUID, period time.Time) gwmodels.BudgetUsage {
	return gwmodels.BudgetUsage{
		BudgetID: budget, BudgetUsageID: uuid.New(), OUID: org,
		Usage:       map[string]string{"llmProvider": "openai-prod"},
		PeriodStart: period, Source: gwmodels.BudgetUsageNoSource, Spent: "1.5",
	}
}

func TestBudgetUsageRecordSkipsAPeriodThatHasNotStarted(t *testing.T) {
	ctx := context.Background()
	org := testOrg(t)
	budget := seedUsageBudget(t, org)
	repo := NewBudgetUsageRepository(db.GetDB())
	now := time.Now().UTC()

	started := usageRow(org, budget, now.AddDate(0, -1, 0))
	nearlyStarted := usageRow(org, budget, now.Add(usageClockTolerance/2))
	notStarted := usageRow(org, budget, now.Add(2*usageClockTolerance))
	require.NoError(t, repo.Record(ctx, []gwmodels.BudgetUsage{started, notStarted, nearlyStarted}, nil, nil))

	stored, err := repo.ForBudget(ctx, org, budget)
	require.NoError(t, err)
	var ids []uuid.UUID
	for _, u := range stored {
		ids = append(ids, u.BudgetUsageID)
	}
	assert.ElementsMatch(t, []uuid.UUID{started.BudgetUsageID, nearlyStarted.BudgetUsageID}, ids,
		"the usage of a period that has not started is not stored, the others are")
}

func TestBudgetUsageDeletePeriodsBeforeIgnoresACutOffAhead(t *testing.T) {
	ctx := context.Background()
	org := testOrg(t)
	budget := seedUsageBudget(t, org)
	repo := NewBudgetUsageRepository(db.GetDB())
	now := time.Now().UTC()

	usage := usageRow(org, budget, now.AddDate(0, -2, 0))
	later := usage
	later.PeriodStart = now.AddDate(0, -1, 0)
	require.NoError(t, repo.Record(ctx, []gwmodels.BudgetUsage{usage, later}, nil, nil))
	stored := func() int64 {
		var n int64
		require.NoError(t, db.GetDB().Model(&gwmodels.BudgetUsage{}).Where("budget_id = ?", budget).Count(&n).Error)
		return n
	}
	require.EqualValues(t, 2, stored())

	deleted, err := repo.DeletePeriodsBefore(ctx, org, budget, now.AddDate(1, 0, 0))
	require.NoError(t, err)
	assert.Zero(t, deleted, "a cut-off far ahead deletes nothing")
	assert.EqualValues(t, 2, stored())

	deleted, err = repo.DeletePeriodsBefore(ctx, org, budget, now.Add(usageClockTolerance/2))
	require.NoError(t, err)
	assert.EqualValues(t, 2, deleted, "a cut-off within the tolerance deletes the periods before it")
	assert.Zero(t, stored())
}

// A warning that cannot be queued does not undo the spend, and the other warnings of the write
// are queued in the spend's transaction.
func TestBudgetUsageRecordKeepsTheSpendWhenAWarningCannotBeQueued(t *testing.T) {
	ctx := context.Background()
	org := testOrg(t)
	budget := seedUsageBudget(t, org)
	repo := NewBudgetUsageRepository(db.GetDB())
	row := usageRow(org, budget, time.Now().UTC().AddDate(0, 0, -1))
	warn := func(string, gwmodels.BudgetUsage) []notifyv1.Notification {
		return []notifyv1.Notification{{ID: "broken"}, {ID: "fine"}}
	}
	var queued []string
	publish := func(_ context.Context, tx *gorm.DB, n notifyv1.Notification) error {
		require.NotNil(t, tx, "a warning is queued in the transaction of the spend")
		if n.ID == "broken" {
			// A statement the database refuses: on PostgreSQL it aborts the transaction it runs in.
			return tx.Exec("INSERT INTO no_such_table (x) VALUES (1)").Error
		}
		queued = append(queued, n.ID)
		return nil
	}

	err := repo.Record(ctx, []gwmodels.BudgetUsage{row}, warn, publish)

	var unsent *WarningsNotSentError
	require.ErrorAs(t, err, &unsent)
	require.Len(t, unsent.Warnings, 1)
	assert.Equal(t, "broken", unsent.Warnings[0].ID)
	assert.Equal(t, []string{"fine"}, queued)
	stored, err := repo.ForBudget(ctx, org, budget)
	require.NoError(t, err)
	require.Len(t, stored, 1)
	assert.Equal(t, "1.5", stored[0].Spent, "the spend is stored")
}

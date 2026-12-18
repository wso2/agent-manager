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

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/db/dbtest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
)

func TestUpdateLocalFieldsLeavesGatewayFields(t *testing.T) {
	gdb := db.GetDB()
	ctx := context.Background()
	ouID := dbtest.Org(t, gdb)
	repo := newBudgetRepo(gdb)
	createBudget(t, gdb, ouID, "team-a")
	stored, err := repo.Get(ctx, ouID, "team-a")
	require.NoError(t, err)

	// A gateway push changes the amount after the read below.
	stale := *stored
	pushed := *stored
	pushed.Configuration.Limit.Amount = "250"
	pushed.Configuration.Status = "inactive"
	pushed.Configuration.Labels = []string{"gw"}
	require.NoError(t, gdb.Transaction(func(tx *gorm.DB) error { return repo.UpdateInTx(ctx, tx, &pushed) }))

	desc := "new"
	stale.Configuration.DisplayName, stale.Configuration.Description = "New name", &desc
	stale.Configuration.Warnings = &gwmodels.BudgetWarnings{Thresholds: []int32{80}, Channels: []string{"ops"}}
	require.NoError(t, repo.UpdateLocalFields(ctx, ouID, &stale))

	got, err := repo.Get(ctx, ouID, "team-a")
	require.NoError(t, err)
	assert.Equal(t, "New name", got.Configuration.DisplayName)
	assert.Equal(t, "new", *got.Configuration.Description)
	assert.Equal(t, []int32{80}, got.Configuration.Warnings.Thresholds)
	assert.Equal(t, []string{"ops"}, got.Configuration.Warnings.Channels)
	assert.Equal(t, "250", got.Configuration.Limit.Amount)
	assert.Equal(t, "inactive", got.Configuration.Status)
	assert.Equal(t, []string{"gw"}, got.Configuration.Labels)
	assert.True(t, got.UpdatedAt.After(pushed.UpdatedAt) || got.UpdatedAt.Equal(stale.UpdatedAt))
	assert.True(t, got.UpdatedAt.After(stored.UpdatedAt))
}

func TestUpdateLocalFieldsMissingBudget(t *testing.T) {
	gdb := db.GetDB()
	ouID := dbtest.Org(t, gdb)
	b := &gwmodels.Budget{ID: uuid.New(), Name: "ghost"}

	err := newBudgetRepo(gdb).UpdateLocalFields(context.Background(), ouID, b)

	assert.ErrorIs(t, err, gwerr.ErrBudgetNotFound)
}

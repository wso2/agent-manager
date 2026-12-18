//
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
//

package gwsvc

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
)

var (
	usageGW1 = uuid.MustParse("0193f1c2-0000-7000-8000-0000000000a1")
	usageGW2 = uuid.MustParse("0193f1c2-0000-7000-8000-0000000000a2")
	usageGW3 = uuid.MustParse("0193f1c2-0000-7000-8000-0000000000a3")
	usageUID = uuid.MustParse("5d6e2c1a-8f3b-5c47-a1d9-7e2b4c6f0a83")
)

// importedUsageEnv makes the env's budget an imported one, held by gw-1 (live), gw-2 (removed),
// and gw-3 (refused); gw-4 has no copy.
func importedUsageEnv(t *testing.T) *warningsEnv {
	t.Helper()
	env := newWarningsEnv(t)
	env.budget.Origin = gwmodels.BudgetOriginGateway
	removed := budgetTestNow
	env.copies = map[uuid.UUID][]gwmodels.ImportedBudgetCopy{env.budget.ID: {
		{BudgetID: env.budget.ID, GatewayID: usageGW1},
		{BudgetID: env.budget.ID, GatewayID: usageGW2, RemovedAt: &removed},
	}}
	env.refused = map[string][]uuid.UUID{env.budget.Name: {usageGW3}}
	return env
}

func TestImportedUsageFromHolderCounts(t *testing.T) {
	env := importedUsageEnv(t)
	env.svc.HandleUsage(context.Background(), usageGW1.String(), usagePayload(t, supportAgentUsage("40")))
	assert.Equal(t, "40", env.rows[usageUID].Spent)
}

func TestImportedUsageFromNonHolderDropped(t *testing.T) {
	for name, gw := range map[string]string{
		"removed copy": usageGW2.String(), "refused": usageGW3.String(), "no copy": uuid.NewString(),
	} {
		t.Run(name, func(t *testing.T) {
			env := importedUsageEnv(t)
			env.svc.HandleUsage(context.Background(), gw, usagePayload(t, supportAgentUsage("40")))
			assert.Empty(t, env.rows)
			assert.Empty(t, env.published)
		})
	}
}

func TestConsoleBudgetUsageFromRefusedGatewayDropped(t *testing.T) {
	env := newWarningsEnv(t)
	env.refused = map[string][]uuid.UUID{env.budget.Name: {usageGW3}}
	env.svc.HandleUsage(context.Background(), usageGW3.String(), usagePayload(t, supportAgentUsage("40")))
	assert.Empty(t, env.rows, "a refused gateway's report is about its own budget")
	env.svc.HandleUsage(context.Background(), usageGW1.String(), usagePayload(t, supportAgentUsage("30")))
	assert.Equal(t, "30", env.rows[usageUID].Spent)
}

func TestSharedRedisUsageNotDoubled(t *testing.T) {
	env := importedUsageEnv(t)
	env.copies[env.budget.ID] = append(env.copies[env.budget.ID], gwmodels.ImportedBudgetCopy{BudgetID: env.budget.ID, GatewayID: usageGW4()})
	env.svc.started.Store(true)
	record := env.usage.RecordFunc
	written := 0
	env.usage.RecordFunc = func(ctx context.Context, rows []gwmodels.BudgetUsage, w gwrepo.WarnFunc, p gwrepo.WarningPublisher) error {
		written += len(rows)
		return record(ctx, rows, w, p)
	}
	ctx := context.Background()
	env.svc.HandleUsage(ctx, usageGW1.String(), usagePayload(t, supportAgentUsage("40")))
	env.svc.HandleUsage(ctx, usageGW4().String(), usagePayload(t, supportAgentUsage("45")))
	env.svc.HandleUsage(ctx, usageGW1.String(), usagePayload(t, supportAgentUsage("42")))
	env.svc.writePending(ctx)
	require.Len(t, env.rows, 1)
	assert.Equal(t, 1, written, "the gateways' totals are merged before the write")
	assert.Equal(t, "45", env.rows[usageUID].Spent, "one row with the highest total")
}

func usageGW4() uuid.UUID { return uuid.MustParse("0193f1c2-0000-7000-8000-0000000000a4") }

func TestUsageFlushHoldsBatchWhenAHoldersLookupFails(t *testing.T) {
	env := importedUsageEnv(t)
	env.imports.BudgetCopiesFunc = func(context.Context, *gorm.DB, string, []uuid.UUID) (map[uuid.UUID][]gwmodels.ImportedBudgetCopy, error) {
		return nil, errors.New("down")
	}
	env.svc.started.Store(true)
	ctx := context.Background()
	env.svc.HandleUsage(ctx, usageGW1.String(), usagePayload(t, supportAgentUsage("40")))
	env.svc.writePending(ctx)
	assert.Empty(t, env.rows)
	env.imports.BudgetCopiesFunc = func(context.Context, *gorm.DB, string, []uuid.UUID) (map[uuid.UUID][]gwmodels.ImportedBudgetCopy, error) {
		return env.copies, nil
	}
	env.svc.writePending(ctx)
	assert.Equal(t, "40", env.rows[usageUID].Spent, "the held batch is written on the next flush")
}

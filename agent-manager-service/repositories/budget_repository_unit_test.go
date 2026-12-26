// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs licenses this file to you under the Apache License,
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
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/wso2/agent-manager/agent-manager-service/models"
)

// Every entry point refuses a caller without an organization before it reaches the database,
// which is nil here.
func TestBudgetRepository_RequiresAnOrganization(t *testing.T) {
	repo := NewBudgetRepository(nil)
	ctx := context.Background()
	none, one := &models.Budget{Name: "team"}, &models.Budget{OUID: "org-1", Name: "other"}

	_, takenErr := repo.TakenNames(ctx, "", []string{"team"})
	_, getErr := repo.Get(ctx, "", "team")
	_, listErr := repo.List(ctx, "")
	_, _, searchErr := repo.Search(ctx, "", BudgetSearch{})
	for call, err := range map[string]error{
		"create":      repo.CreateForControlPlane(ctx, none),
		"bulk create": repo.CreateManyForControlPlane(ctx, []*models.Budget{one, none}, nil),
		"bulk update": repo.CreateManyForControlPlane(ctx, nil, []*models.Budget{none}),
		"taken names": takenErr,
		"get":         getErr,
		"update":      repo.Update(ctx, none),
		"delete":      repo.Delete(ctx, "", "team"),
		"list":        listErr,
		"search":      searchErr,
	} {
		assert.ErrorIs(t, err, errNoOrganization, call)
	}
}

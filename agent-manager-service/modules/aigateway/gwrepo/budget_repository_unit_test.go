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

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
)

// A call with no organization is refused before the database is touched: there is none here.
func TestBudgetRepository_RequiresAnOrganization(t *testing.T) {
	ctx := context.Background()
	repo := &budgetRepository{}
	none := &gwmodels.Budget{ID: uuid.New()}
	held := &gwmodels.Budget{ID: uuid.New(), OrgID: "ou-1"}

	for name, call := range map[string]func() error{
		"create": func() error { return repo.CreateForControlPlane(ctx, none, "b") },
		"create many": func() error {
			return repo.CreateManyForControlPlane(ctx, []*gwmodels.Budget{none}, []string{"b"}, nil)
		},
		"update many": func() error {
			return repo.CreateManyForControlPlane(ctx, nil, nil, []*gwmodels.Budget{held, none})
		},
		"taken names": func() error { _, err := repo.TakenNames(ctx, "", []string{"b"}); return err },
		"get":         func() error { _, err := repo.Get(ctx, "", "b"); return err },
		"update":      func() error { return repo.Update(ctx, none) },
		"delete":      func() error { return repo.Delete(ctx, "", "b") },
		"list":        func() error { _, err := repo.List(ctx, ""); return err },
	} {
		assert.ErrorIs(t, call(), errNoOrganization, name)
	}
}

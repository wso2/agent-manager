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
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwconv"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwperm"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
)

// importedBudgetEditable is what Agent Control Plane may still change on an imported budget.
var importedBudgetEditable = []string{"spec.displayName", "spec.description", "spec.warnings"}

// fillImported sets status.managed and status.gateways on the responses of the budgets a gateway made, from
// one read of their copies and one read of the organization's gateways.
func (s *budgetService) fillImported(ctx context.Context, ouID string, budgets []*gwmodels.Budget, out []apiv1.Budget) error {
	var ids []uuid.UUID
	for _, b := range budgets {
		if b.Origin == gwmodels.BudgetOriginGateway {
			ids = append(ids, b.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	copies, err := s.imports.BudgetCopies(ctx, nil, ouID, ids)
	if err != nil {
		return err
	}
	all, err := s.gatewayRepo.GetByOrganizationID(ctx, ouID)
	if err != nil {
		return fmt.Errorf("failed to read the gateways: %w", err)
	}
	names := make(map[uuid.UUID]string, len(all))
	for _, g := range all {
		names[g.UUID] = g.Name
	}
	for i, b := range budgets {
		if b.Origin != gwmodels.BudgetOriginGateway || out[i].Status == nil {
			continue
		}
		var gateways []apiv1.BudgetServerStatusGatewaysInner
		var holders []string
		var lastName string
		var last *gwmodels.ImportedBudgetCopy
		for _, c := range copies[b.ID] {
			name, ok := names[c.GatewayID]
			if !ok {
				continue
			}
			gateways = append(gateways, apiv1.BudgetServerStatusGatewaysInner{Name: name, Removed: c.RemovedAt != nil})
			if c.RemovedAt == nil {
				holders = append(holders, name)
			} else if last == nil || c.RemovedAt.After(*last.RemovedAt) {
				c := c
				last, lastName = &c, name
			}
		}
		slices.SortFunc(gateways, func(a, b apiv1.BudgetServerStatusGatewaysInner) int { return strings.Compare(a.Name, b.Name) })
		slices.Sort(holders)
		label := strings.Join(holders, ", ")
		if len(holders) == 0 {
			label = lastName
		}
		out[i].Status.Gateways = gateways
		out[i].Status.Managed = &apiv1.ManagedStatus{
			Manager: gwperm.Module, ManagerDisplayName: gwconv.ManagedDisplayName, ManagerActive: true,
			SourceLabel: label, EditableFields: slices.Clone(importedBudgetEditable),
		}
	}
	return nil
}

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

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
)

// requireImportUndeployed is ErrArtifactDeployed while any of the artifacts has a status row that is not
// UNDEPLOYED: a gateway still runs it, so AMP must not delete it.
func requireImportUndeployed(
	ctx context.Context, deployments gwrepo.DeploymentRepository, ouID string, artifactUUIDs ...uuid.UUID,
) error {
	rows, err := deployments.StatusRecordsFor(ctx, ouID, artifactUUIDs)
	if err != nil {
		return fmt.Errorf("failed to read the deployment status: %w", err)
	}
	for _, row := range rows {
		if row.Status != gwmodels.DeploymentStatusUndeployed {
			return gwerr.ErrArtifactDeployed
		}
	}
	return nil
}

// importPlacedGateways are the gateways an import is placed on: those whose status row is not UNDEPLOYED.
func importPlacedGateways(
	ctx context.Context, deployments gwrepo.DeploymentRepository, ouID string, artifactUUID uuid.UUID,
) ([]string, error) {
	rows, err := deployments.StatusRecordsFor(ctx, ouID, []uuid.UUID{artifactUUID})
	if err != nil {
		return nil, fmt.Errorf("failed to read the deployment status: %w", err)
	}
	placed := make([]string, 0, len(rows))
	for _, row := range rows {
		if row.Status != gwmodels.DeploymentStatusUndeployed {
			placed = append(placed, row.GatewayUUID.String())
		}
	}
	return placed, nil
}

// sameGateways reports whether both lists name the same gateways, in any order and ignoring repeats. Ids compare as
// UUIDs, so an echo in another case or form is the same gateway.
func sameGateways(requested, placed []string) bool {
	want := make(map[string]struct{}, len(placed))
	for _, id := range uniqueGatewayIDs(placed) {
		want[id] = struct{}{}
	}
	got := make(map[string]struct{}, len(requested))
	for _, id := range uniqueGatewayIDs(requested) {
		got[id] = struct{}{}
	}
	if len(got) != len(want) {
		return false
	}
	for id := range got {
		if _, ok := want[id]; !ok {
			return false
		}
	}
	return true
}

// keepImportedProviderRuntime makes the update leave the runtime a gateway owns as stored; the description,
// OpenAPI and models in updates are what remains to save.
func keepImportedProviderRuntime(stored, updates *gwmodels.LLMProvider) {
	updates.Configuration = stored.Configuration
	updates.TemplateHandle = stored.TemplateHandle
}

// keepImportedProxyRuntime makes the update leave the runtime a gateway owns as stored; the description and OpenAPI
// in updates are what remains to save.
func keepImportedProxyRuntime(stored, updates *gwmodels.LLMProxy) {
	updates.Configuration = stored.Configuration
	updates.ProviderUUID = stored.ProviderUUID
}

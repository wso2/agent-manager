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

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
)

// ProviderPlacement reports, per provider, the gateways it is placed on (status heading for DEPLOYED) with each one's status.
// It reads every provider's status rows in one query, and skips a gateway that no longer exists.
func (s *LLMProviderService) ProviderPlacement(
	ctx context.Context, ouID string, providers []uuid.UUID,
) (map[uuid.UUID][]gwmodels.DeploymentSummary, error) {
	return artifactPlacement(ctx, s.gatewayRepo, s.deploymentRepo, ouID, providers)
}

// artifactPlacement reports, per artifact, the gateways it is placed on (status heading for DEPLOYED) with each
// one's status and the reason for it. It skips a gateway that no longer exists.
func artifactPlacement(
	ctx context.Context, gatewayRepo gwrepo.GatewayRepository, deploymentRepo gwrepo.DeploymentRepository,
	ouID string, artifacts []uuid.UUID,
) (map[uuid.UUID][]gwmodels.DeploymentSummary, error) {
	out := make(map[uuid.UUID][]gwmodels.DeploymentSummary, len(artifacts))
	if len(artifacts) == 0 {
		return out, nil
	}

	gateways, err := gatewayRepo.GetByOrganizationID(ctx, ouID)
	if err != nil {
		return nil, fmt.Errorf("failed to read the organization's gateways: %w", err)
	}
	byUUID := make(map[uuid.UUID]*gwmodels.Gateway, len(gateways))
	for _, g := range gateways {
		byUUID[g.UUID] = g
	}

	rows, err := deploymentRepo.StatusRecordsFor(ctx, ouID, artifacts)
	if err != nil {
		return nil, fmt.Errorf("failed to read the placement: %w", err)
	}
	for _, id := range artifacts {
		out[id] = []gwmodels.DeploymentSummary{}
	}
	for _, row := range rows {
		g, ok := byUUID[row.GatewayUUID]
		if !ok || row.StatusDesired != gwmodels.DeploymentStatusDeployed {
			continue
		}
		updatedAt := row.UpdatedAt
		shown := gwmodels.UserStatusOf(row)
		out[row.ArtifactUUID] = append(out[row.ArtifactUUID], gwmodels.DeploymentSummary{
			GatewayID:   row.GatewayUUID,
			GatewayName: g.Name,
			Status:      shown.Status,
			Reason:      shown.Reason,
			DeployedAt:  &updatedAt,
			VHost:       g.Vhost,
		})
	}
	return out, nil
}

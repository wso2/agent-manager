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

package reconcile

import (
	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
)

// RecordColumns names the SQL expressions of a kind's record query that UnplacedCondition reads.
type RecordColumns struct {
	OUID            string
	ArtifactUUID    string
	EnvironmentUUID string
}

// UnplacedCondition is the WHERE condition every UnplacedRecords shares: the record's artifact has no status row at
// all (an UNDEPLOYED row counts, so a user's undeploy sticks), and its environment has a gateway attached whose role
// is one of roles, the roles the kind can be placed on, and that is managed (a self-hosted gateway is never a
// default). A steady-state pass reads nothing, and a record in an environment with no such gateway isn't re-read on
// every pass. An imported artifact is never placed, even once its own gateway and status row are gone.
// ouID "" means every org; env nil means every environment.
func UnplacedCondition(cols RecordColumns, roles []string, ouID string, env *uuid.UUID) (string, []any) {
	condition := `NOT EXISTS (SELECT 1 FROM mod_ai_gateway_artifact_gateway_status ds
			WHERE ds.artifact_id = ` + cols.ArtifactUUID + `)
		AND EXISTS (SELECT 1 FROM mod_ai_gateway_gateway_environments gem
			INNER JOIN mod_ai_gateway_gateways g ON g.id = gem.gateway_id AND g.hosting = ? AND g.functionality_type IN ?
			WHERE gem.environment_id = ` + cols.EnvironmentUUID + `)
		AND ` + gwrepo.NotImported(cols.ArtifactUUID)
	args := []any{gwmodels.GatewayHostingManaged, roles}
	if ouID != "" {
		condition += " AND " + cols.OUID + " = ?"
		args = append(args, ouID)
	}
	if env != nil {
		condition += " AND " + cols.EnvironmentUUID + " = ?"
		args = append(args, *env)
	}
	return condition, args
}

// PlacedCondition is the WHERE condition every PlacedOn shares: the record is in env, and its artifact has a row on
// gateway that is to be deployed or has a deploy owed, whatever its status. A row the user undeployed, with nothing
// owed, doesn't count, and nor does an import: it is the gateway's own.
func PlacedCondition(cols RecordColumns, env, gateway uuid.UUID) (string, []any) {
	condition := cols.EnvironmentUUID + ` = ? AND EXISTS (SELECT 1 FROM mod_ai_gateway_artifact_gateway_status ds
			WHERE ds.artifact_id = ` + cols.ArtifactUUID + `
			AND ds.gateway_id = ? AND (ds.status_desired = ? OR ds.next_attempt_at IS NOT NULL))
		AND ` + gwrepo.NotImported(cols.ArtifactUUID)
	return condition, []any{env, gateway, gwmodels.DeploymentStatusDeployed}
}

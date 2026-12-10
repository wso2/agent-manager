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
	"errors"
	"fmt"
	"slices"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
)

func agentEnvAPIArtifactHandle(projectName, agentName, environmentID string) string {
	return agentAPIArtifactHandlePrefix(projectName, agentName) + environmentID
}

func agentAPIArtifactHandlePrefix(projectName, agentName string) string {
	return fmt.Sprintf("%s/%s/", projectName, agentName)
}

// agentEnvAPIArtifact reads the agent's API artifact for the environment; a missing row, or one whose kind is not
// in kinds, is gwerr.ErrArtifactNotFound.
func agentEnvAPIArtifact(
	artifactRepo gwrepo.ArtifactRepository, ouID, projectName, agentName, environmentID string, kinds ...string,
) (*gwmodels.Artifact, error) {
	artifact, err := artifactRepo.GetByHandle(agentEnvAPIArtifactHandle(projectName, agentName, environmentID), ouID)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(kinds, artifact.Kind) {
		return nil, gwerr.ErrArtifactNotFound
	}
	return artifact, nil
}

// ensureAgentEnvAPIArtifact reads or creates the agent's API artifact of the given kind for the environment through
// db, which may be the caller's transaction. An existing artifact of another kind is an error. A new artifact records
// agentID, the agent's id, which its teardown finds it by.
func ensureAgentEnvAPIArtifact(
	db *gorm.DB,
	artifactRepo gwrepo.ArtifactRepository,
	ouID, agentID, projectName, agentName, environmentID, kind string,
) (*gwmodels.Artifact, error) {
	agentUUID, err := uuid.Parse(agentID)
	if err != nil {
		return nil, fmt.Errorf("invalid agent id %q: %w", agentID, err)
	}
	artifactRepo = artifactRepo.WithTx(db)
	handle := agentEnvAPIArtifactHandle(projectName, agentName, environmentID)
	artifact, err := artifactRepo.GetByHandle(handle, ouID)
	if err == nil {
		return requireArtifactKind(artifact, kind)
	}
	if !errors.Is(err, gwerr.ErrArtifactNotFound) {
		return nil, err
	}

	artifactUUID := uuid.Must(uuid.NewV7())
	artifact = &gwmodels.Artifact{
		UUID:      artifactUUID,
		Handle:    handle,
		Name:      fmt.Sprintf("%s-%s-api-%s", agentName, environmentID, artifactUUID.String()[:8]),
		Version:   "v1.0",
		Kind:      kind,
		OUID:      ouID,
		AgentUUID: &agentUUID,
	}
	// A savepoint inside a caller's transaction, so losing the insert race does not abort it.
	err = db.Transaction(func(tx *gorm.DB) error {
		if err := artifactRepo.Create(tx, artifact); err != nil {
			return err
		}
		// Handles are unique per kind only, so an artifact of the agent's other kind under the handle, created
		// meanwhile, is refused here: the savepoint rolls this one back and the winner is read below.
		var others int64
		if err := tx.Model(&gwmodels.Artifact{}).Where("org_id = ? AND handle = ? AND kind IN ? AND id <> ?",
			ouID, handle, gwmodels.AgentArtifactKinds, artifactUUID).Count(&others).Error; err != nil {
			return err
		}
		if others > 0 {
			return fmt.Errorf("agent API artifact handle %q exists with another kind", handle)
		}
		return nil
	})
	if err != nil {
		existing, getErr := artifactRepo.GetByHandle(handle, ouID)
		if getErr == nil {
			return requireArtifactKind(existing, kind)
		}
		return nil, err
	}
	return artifact, nil
}

// ensureExposedAgentEnvAPIArtifact is ensureAgentEnvAPIArtifact for an agent being exposed on the gateway with
// shape. Its only caller is the transaction that writes the agent's exposure.
func ensureExposedAgentEnvAPIArtifact(
	db *gorm.DB,
	artifactRepo gwrepo.ArtifactRepository,
	ouID, agentID, projectName, agentName, environmentID string,
	shape agentGatewayShape,
) (*gwmodels.Artifact, error) {
	return ensureAgentEnvAPIArtifact(db, artifactRepo, ouID, agentID, projectName, agentName, environmentID, shape.ArtifactKind)
}

func requireArtifactKind(artifact *gwmodels.Artifact, kind string) (*gwmodels.Artifact, error) {
	if artifact.Kind != kind {
		return nil, fmt.Errorf("agent API artifact handle %q exists with kind %q, not %q", artifact.Handle, artifact.Kind, kind)
	}
	return artifact, nil
}

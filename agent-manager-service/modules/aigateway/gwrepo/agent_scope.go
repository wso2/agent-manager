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
	"errors"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
)

// newID is the id of a new row: a UUIDv7, so ids sort by creation time.
func newID() uuid.UUID { return uuid.Must(uuid.NewV7()) }

// agentCond matches the rows of the named agent, none when it does not exist. db carries the request's context.
func agentCond(db *gorm.DB, ouID, projectName, agentName string) (string, []any, error) {
	id, err := gwmodels.AgentIDByNames(db, ouID, projectName, agentName)
	if err != nil && !errors.Is(err, gwmodels.ErrAgentRefNotFound) {
		return "", nil, err
	}
	return "org_id = ? AND agent_id = ?", []any{ouID, id}, nil
}

// agentEnvCond matches the named agent's rows in the named environment, none when either does not exist.
func agentEnvCond(db *gorm.DB, ouID, projectName, agentName, environmentName string) (string, []any, error) {
	cond, args, err := agentCond(db, ouID, projectName, agentName)
	if err != nil {
		return "", nil, err
	}
	envID, err := environmentID(db, ouID, environmentName)
	if err != nil {
		return "", nil, err
	}
	return cond + " AND environment_id = ?", append(args, envID), nil
}

// environmentID is the id of the named environment, uuid.Nil (matching no row) when it does not exist.
func environmentID(db *gorm.DB, ouID, environmentName string) (uuid.UUID, error) {
	id, err := gwmodels.EnvironmentIDByName(db, ouID, environmentName)
	if err != nil && !errors.Is(err, gwmodels.ErrEnvironmentRefNotFound) {
		return uuid.Nil, err
	}
	return id, nil
}

// lockAgent locks the named agent's row for the rest of tx through the core, serialising work on that agent, and
// returns the agent's id.
func lockAgent(ctx context.Context, core modkit.CoreAPI, tx *gorm.DB, ouID, projectName, agentName string) (string, error) {
	agent, err := core.GetAgentByName(ctx, ouID, projectName, agentName)
	if err != nil {
		return "", err
	}
	_, err = core.LockAgent(ctx, tx, ouID, agent.ID)
	return agent.ID, err
}

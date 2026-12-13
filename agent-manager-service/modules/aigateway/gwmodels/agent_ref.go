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

package gwmodels

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
)

// Services address agent-owned rows by OU and by project and agent names, and tables store the agent's id. These
// lookups let a model's hooks translate between the two through the core's read API, so callers keep setting and
// reading names.

// ErrAgentRefNotFound is an agent named by a row that doesn't exist.
var ErrAgentRefNotFound = errors.New("agent not found")

// ErrEnvironmentRefNotFound is an environment named by a row that doesn't exist.
var ErrEnvironmentRefNotFound = errors.New("environment not found")

const corePluginName = "ai-gateway:core"

// corePlugin carries the core's read API on a database handle, for the hooks of the rows read and written through it.
type corePlugin struct {
	core atomic.Pointer[modkit.CoreAPI]
}

func (*corePlugin) Name() string              { return corePluginName }
func (*corePlugin) Initialize(*gorm.DB) error { return nil }

// UseCore has the hooks of rows read and written through db look agents, projects and environments up through core.
// The module calls it once it starts, before any of its rows are touched.
func UseCore(db *gorm.DB, core modkit.CoreAPI) {
	p, ok := db.Plugins[corePluginName].(*corePlugin)
	if !ok {
		p = &corePlugin{}
		db.Plugins[corePluginName] = p
	}
	p.core.Store(&core)
}

// coreOf is the core's read API set on tx with UseCore, and the context of tx's statement.
func coreOf(tx *gorm.DB) (context.Context, modkit.CoreAPI, error) {
	p, ok := tx.Plugins[corePluginName].(*corePlugin)
	if !ok || p.core.Load() == nil {
		return nil, nil, errors.New("the core's read API is not set on this database handle (gwmodels.UseCore)")
	}
	ctx := context.Background()
	if tx.Statement != nil && tx.Statement.Context != nil {
		ctx = tx.Statement.Context
	}
	return ctx, *p.core.Load(), nil
}

// fresh is a clean session on tx's connection, for a lookup inside a hook.
func fresh(tx *gorm.DB) *gorm.DB {
	return tx.Session(&gorm.Session{NewDB: true, SkipHooks: true})
}

// AgentIDByNames is the id of an agent named by OU, project and agent name, or ErrAgentRefNotFound.
func AgentIDByNames(db *gorm.DB, ouID, projectName, agentName string) (uuid.UUID, error) {
	ctx, core, err := coreOf(db)
	if err != nil {
		return uuid.Nil, err
	}
	agent, err := core.GetAgentByName(ctx, ouID, projectName, agentName)
	if errors.Is(err, modkit.ErrNotFound) {
		return uuid.Nil, fmt.Errorf("%w: %s/%s", ErrAgentRefNotFound, projectName, agentName)
	}
	if err != nil {
		return uuid.Nil, err
	}
	return uuid.Parse(agent.ID)
}

// AgentNamesByID are the project and agent names of an agent, or ErrAgentRefNotFound.
func AgentNamesByID(db *gorm.DB, ouID string, agentID uuid.UUID) (projectName, agentName string, err error) {
	ctx, core, err := coreOf(db)
	if err != nil {
		return "", "", err
	}
	agent, err := core.GetAgent(ctx, ouID, agentID.String())
	if errors.Is(err, modkit.ErrNotFound) {
		return "", "", fmt.Errorf("%w: %s", ErrAgentRefNotFound, agentID)
	}
	return agent.ProjectName, agent.Name, err
}

// orgIDOf reads the org_id of a row, for children that copy their parent's organization.
func orgIDOf(db *gorm.DB, table string, id uuid.UUID) (string, error) {
	var row struct{ OrgID string }
	if err := fresh(db).Table(table).Select("org_id").Where("id = ?", id).Take(&row).Error; err != nil {
		return "", fmt.Errorf("reading %s %s: %w", table, id, err)
	}
	return row.OrgID, nil
}

// EnvironmentIDByName is the id of the environment named envName in ouID, or ErrEnvironmentRefNotFound.
func EnvironmentIDByName(db *gorm.DB, ouID, envName string) (uuid.UUID, error) {
	ctx, core, err := coreOf(db)
	if err != nil {
		return uuid.Nil, err
	}
	env, err := core.GetEnvironmentByName(ctx, ouID, envName)
	if errors.Is(err, modkit.ErrNotFound) {
		return uuid.Nil, fmt.Errorf("%w: %s", ErrEnvironmentRefNotFound, envName)
	}
	if err != nil {
		return uuid.Nil, err
	}
	return uuid.Parse(env.ID)
}

// EnvironmentNameByID is the name of an environment of ouID, or ErrEnvironmentRefNotFound.
func EnvironmentNameByID(db *gorm.DB, ouID string, envID uuid.UUID) (string, error) {
	ctx, core, err := coreOf(db)
	if err != nil {
		return "", err
	}
	envs, err := core.ListEnvironments(ctx, ouID)
	if err != nil {
		return "", err
	}
	for _, env := range envs {
		if env.ID == envID.String() {
			return env.Name, nil
		}
	}
	return "", fmt.Errorf("%w: %s", ErrEnvironmentRefNotFound, envID)
}

// agentRef is how a per-environment row's hooks move between the stored agent id and the names services use.
type agentRef struct {
	orgID, projectName, agentName *string
	agentID                       **uuid.UUID
	environmentID                 uuid.UUID
	environmentName               *string
}

// resolve sets the stored agent id from the names when it is unset.
func (r agentRef) resolve(tx *gorm.DB) error {
	if *r.agentID != nil && **r.agentID != uuid.Nil {
		return nil
	}
	id, err := AgentIDByNames(tx, *r.orgID, *r.projectName, *r.agentName)
	if err != nil {
		return err
	}
	*r.agentID = &id
	return nil
}

// fill sets the names from the stored ids. A deleted agent, whose rows its teardown still reads, keeps them empty.
func (r agentRef) fill(tx *gorm.DB) error {
	if *r.agentID != nil && *r.agentName == "" {
		project, agent, err := AgentNamesByID(tx, *r.orgID, **r.agentID)
		if err != nil && !errors.Is(err, ErrAgentRefNotFound) {
			return err
		}
		*r.projectName, *r.agentName = project, agent
	}
	if r.environmentName != nil && *r.environmentName == "" && r.environmentID != uuid.Nil {
		name, err := EnvironmentNameByID(tx, *r.orgID, r.environmentID)
		if err != nil {
			return err
		}
		*r.environmentName = name
	}
	return nil
}

// resolveEnvironment sets *envID from the environment's name when it is unset.
func resolveEnvironment(tx *gorm.DB, orgID, envName string, envID *uuid.UUID) error {
	if *envID != uuid.Nil {
		return nil
	}
	id, err := EnvironmentIDByName(tx, orgID, envName)
	if err != nil {
		return err
	}
	*envID = id
	return nil
}

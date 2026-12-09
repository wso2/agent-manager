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
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
)

// When an agent goes, its finalize hook records a teardown row and the
// agent.deleted handler revokes what its configurations and exposure hold,
// retrying until it is done.

// AgentTeardown is a row of mod_ai_gateway_agent_teardowns.
type AgentTeardown struct {
	AgentID     uuid.UUID `gorm:"column:agent_id;primaryKey"`
	OrgID       uuid.UUID `gorm:"column:org_id"`
	ProjectName string    `gorm:"column:project_name"`
	AgentName   string    `gorm:"column:agent_name"`
	LastError   *string   `gorm:"column:last_error"`
	CreatedAt   time.Time `gorm:"column:created_at"`
	UpdatedAt   time.Time `gorm:"column:updated_at"`
}

// TableName is the module's table.
func (AgentTeardown) TableName() string { return "mod_ai_gateway_agent_teardowns" }

// TeardownTables hold rows of an agent that its teardown revokes before
// deleting them: the configurations and the exposure, card and proxy rows.
var TeardownTables = []string{
	"mod_ai_gateway_agent_model_configs",
	"mod_ai_gateway_ai_applications",
	"mod_ai_gateway_agent_exposures",
	"mod_ai_gateway_agent_cards",
	"mod_ai_gateway_a2a_proxies",
}

// FinalizeTables hold rows of an agent that go in its delete transaction.
var FinalizeTables = []string{
	"mod_ai_gateway_agent_gateway_settings",
}

// RecordAgentTeardown is the agent finalize hook's work: it keeps the agent's
// names for its teardown and deletes its settings.
func RecordAgentTeardown(tx *gorm.DB, req modkit.HookRequest) error {
	project, _ := req.Object["projectName"].(string)
	name, _ := req.Object["name"].(string)
	now := time.Now().UTC()
	row := AgentTeardown{
		AgentID: uuid.MustParse(req.ID), OrgID: uuid.MustParse(req.OrgID),
		ProjectName: project, AgentName: name, CreatedAt: now, UpdatedAt: now,
	}
	if err := tx.Create(&row).Error; err != nil {
		return fmt.Errorf("record teardown of agent %s: %w", req.ID, err)
	}
	for _, table := range FinalizeTables {
		if err := tx.Exec("DELETE FROM "+table+" WHERE org_id = ? AND agent_id = ?", req.OrgID, req.ID).Error; err != nil {
			return fmt.Errorf("delete %s of agent %s: %w", table, req.ID, err)
		}
	}
	return nil
}

// TeardownAgent is the agent.deleted handler's work: it revokes the deleted
// agent's configurations and withdraws its exposure from the gateways, then
// deletes its remaining rows and the teardown row. It returns an error while
// anything is left, so the event is retried.
func (s *AgentGatewayService) TeardownAgent(ctx context.Context, agentID string) error {
	db := s.db.WithContext(ctx)
	var td AgentTeardown
	err := db.Where("agent_id = ?", agentID).Take(&td).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	orgID := td.OrgID.String()
	err = errors.Join(
		s.revokeAgentConfigurations(ctx, orgID, td.ProjectName, td.AgentName),
		s.deleteAgentAPIArtifact(ctx, orgID, td.ProjectName, td.AgentName, true),
	)
	if err != nil {
		msg := err.Error()
		if len(msg) > 2000 {
			msg = msg[:2000]
		}
		if uerr := db.Model(&AgentTeardown{}).Where("agent_id = ?", agentID).
			Updates(map[string]any{"last_error": msg, "updated_at": time.Now().UTC()}).Error; uerr != nil {
			s.logger.Error("Failed to record a teardown failure", "agentID", agentID, "error", uerr)
		}
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		if err := gwrepo.DeleteA2AProxySecrets(ctx, tx, s.secrets, "org_id = ? AND agent_id = ?", orgID, agentID); err != nil {
			return err
		}
		for _, table := range TeardownTables {
			if err := tx.Exec("DELETE FROM "+table+" WHERE org_id = ? AND agent_id = ?", orgID, agentID).Error; err != nil {
				return fmt.Errorf("delete %s of agent %s: %w", table, agentID, err)
			}
		}
		return tx.Delete(&AgentTeardown{}, "agent_id = ?", agentID).Error
	})
}

// AgentConfigurations reads an agent's gateway settings in an environment,
// nil when none are stored yet.
func (s *AgentGatewayService) AgentConfigurations(ctx context.Context, ouID, projectName, agentName, environment string) (*gwmodels.AgentConfig, error) {
	if _, err := LookupAgent(ctx, s.platform, ouID, projectName, agentName); err != nil {
		return nil, err
	}
	cfg, err := s.agentConfigRepo.Get(ctx, ouID, projectName, agentName, environment)
	if errors.Is(err, gwrepo.ErrAgentConfigNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read gateway settings: %w", err)
	}
	return cfg, nil
}

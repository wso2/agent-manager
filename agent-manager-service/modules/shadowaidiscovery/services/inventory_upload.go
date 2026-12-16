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

// Package services is Shadow AI Discovery's service layer: platform connections, scans and the agents they found.
// It is main's services/shadow_agent_service.go, ported to the module: a connection's credential is kept in the
// module's secrets (rt.Secrets()), the caller comes from modkit, and the routes record the audit trail.
package services

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/shadowaidiscovery/models"
	sa "github.com/wso2/agent-manager/agent-manager-service/modules/shadowaidiscovery/shadowagents"
)

// ShadowInventoryUpload is what an inventory file upload saved: the finished
// scan it created, and what was read from the file.
type ShadowInventoryUpload struct {
	Scan *models.ShadowScan
	// AgentsRead counts the agent rows or objects in the file.
	AgentsRead int
	// AgentsSaved counts the distinct agents saved.
	AgentsSaved int
	// LeftOut counts the rows or objects left out: invalid, or repeating an id.
	LeftOut int
	// Problems are the first problems found in the file, in file order.
	Problems []sa.InventoryProblem
	// ProblemCount counts every problem found in the file, before the cap.
	ProblemCount int
	// IgnoredColumns are the columns or keys not in the format, sorted.
	IgnoredColumns []string
}

// UploadInventory saves the agents of a Bring your own inventory file for
// the connection, as a finished scan of that connection. The file is the
// complete inventory, so the connection's agents that are not in it are
// marked as no longer present. fileName is used only for its extension and
// is never stored or logged. A file that cannot be used fails with
// models.ErrInvalidInput wrapping an *sa.InventoryFileError and saves nothing; a connection that is not a Bring
// your own inventory connection is not found.
func (s *shadowAgentService) UploadInventory(
	ctx context.Context, orgID string, id uuid.UUID, fileName string, data []byte,
) (*ShadowInventoryUpload, error) {
	c, err := s.loadConnection(ctx, orgID, id)
	if err != nil {
		return nil, err
	}
	if spec, ok := sa.Provider(c.Provider); !ok || !spec.FileUpload {
		return nil, fmt.Errorf("%w: not a Bring your own inventory connection", models.ErrShadowConnectionNotFound)
	}
	file, err := sa.ParseInventoryFile(fileName, data)
	if err != nil {
		var bad *sa.InventoryFileError
		if errors.As(err, &bad) {
			// The controller shows bad.Message to the user as it is.
			return nil, fmt.Errorf("%w: %w", models.ErrInvalidInput, bad)
		}
		return nil, fmt.Errorf("failed to read the inventory file: %w", err)
	}

	now := s.now().UTC().Truncate(time.Microsecond)
	call := models.ShadowScanCallResult{
		Call: sa.InventoryCallName(file.Format), Outcome: models.ShadowCallOK, Items: len(file.Findings),
	}
	if file.LeftOut > 0 {
		call.Message = fmt.Sprintf("%s left out: no id or name, an id longer than 256 characters, "+
			"or an id listed in an earlier row", sa.Plural(file.LeftOut, "agent", "agents"))
	}
	scan := &models.ShadowScan{
		ID:            uuid.New(),
		OrgID:         orgID,
		Status:        models.ShadowScanSucceeded,
		ConnectionIDs: []string{c.ID.String()},
		Options: models.ShadowScanOptions{
			AIReview: false, DirectUpload: false, InventoryUpload: true,
		},
		Results: []models.ShadowScanConnectionResult{{
			ConnectionID: c.ID.String(), ConnectionName: c.Name, Provider: c.Provider,
			Outcome: shadowConnectionOK, Calls: []models.ShadowScanCallResult{call},
			StartedAt: &now, FinishedAt: &now,
		}},
		FindingsCount: 0,
		RequestedBy:   caller(ctx),
		ClaimedUntil:  nil,
		Attempts:      0,
		StartedAt:     &now,
		FinishedAt:    &now,
		CreatedAt:     now,
		UpdatedAt:     now,
	}
	// The file lists the complete inventory: like a complete scan, the
	// connection's agents it does not list are marked as gone.
	apply := toShadowApply(scan, c, &sa.Result{Findings: file.Findings}, now, now, true, s.logger)

	// The upload changes the organization's agents, so its route is audited
	// fail-closed: nothing is saved unrecorded. The file's agents are counted,
	// never named.
	modkit.AuditResource(ctx, AuditResourceConnection, c.ID.String(), c.Name)
	modkit.AuditDetail(ctx, AuditDetailProvider, c.Provider)
	modkit.AuditDetail(ctx, AuditDetailScanID, scan.ID.String())
	modkit.AuditDetail(ctx, AuditDetailFormat, file.Format)
	modkit.AuditDetail(ctx, AuditDetailAgentsRead, file.AgentsRead)
	modkit.AuditDetail(ctx, AuditDetailAgents, len(apply.Findings))
	modkit.AuditDetail(ctx, AuditDetailLeftOut, file.LeftOut)
	modkit.AuditDetail(ctx, AuditDetailIgnoredColumns, len(file.IgnoredColumns))
	n, err := s.repo.SaveUploadedScan(ctx, scan, apply)
	if err != nil {
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound):
			return nil, models.ErrShadowConnectionNotFound
		case errors.Is(err, models.ErrShadowScanSuperseded):
			return nil, err
		default:
			return nil, fmt.Errorf("failed to save the inventory: %w", err)
		}
	}
	// The agents are saved; possible duplicates across connections are
	// recomputed as after a scan, and a failure there is only logged.
	if err := correlateShadowOrg(context.WithoutCancel(ctx), s.repo, orgID, now); err != nil {
		s.logger.Error("Failed to correlate agents across connections", "orgID", orgID, "scanId", scan.ID, "error", err)
	}
	s.logger.Info("Shadow agent inventory file uploaded", "orgID", orgID, "connectionId", c.ID, "scanId", scan.ID,
		"format", file.Format, "agentsRead", file.AgentsRead, "agents", n, "leftOut", file.LeftOut)
	return &ShadowInventoryUpload{
		Scan: scan, AgentsRead: file.AgentsRead, AgentsSaved: n, LeftOut: file.LeftOut,
		Problems: file.Problems, ProblemCount: file.ProblemCount, IgnoredColumns: file.IgnoredColumns,
	}, nil
}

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

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/shadowaidiscovery/models"
	sa "github.com/wso2/agent-manager/agent-manager-service/modules/shadowaidiscovery/shadowagents"
)

// ShadowRunnerScan is a pending source code scan and the parts of the scan
// command that runs it. The command saves a results file on the customer's
// machine, which is uploaded from the console (UploadScanResults): it never
// sends its results itself, so it is given no token.
type ShadowRunnerScan struct {
	ScanID uuid.UUID
	Image  string
}

// CreateRunnerScan creates a pending scan of a source code connection
// (GitHub) and returns the parts of its scan command. It is refused with
// models.ErrShadowScanCommandUnavailable while the module setting
// scanner_image is not set: there is no published scanner image to default to.
func (s *shadowAgentService) CreateRunnerScan(
	ctx context.Context, orgID string, id uuid.UUID, opts models.ShadowScanOptions,
) (*ShadowRunnerScan, error) {
	c, err := s.loadConnection(ctx, orgID, id)
	if err != nil {
		return nil, err
	}
	if spec, ok := sa.Provider(c.Provider); !ok || !spec.SourceHost {
		return nil, fmt.Errorf("%w: only source code repository connections (GitHub) have a scan command",
			models.ErrInvalidInput)
	}
	if s.scannerImage == "" {
		return nil, fmt.Errorf("%w: they need the module setting %s", models.ErrShadowScanCommandUnavailable,
			SettingScannerImage)
	}
	scan := &models.ShadowScan{
		ID:            uuid.New(),
		OrgID:         orgID,
		Status:        models.ShadowScanPending,
		ConnectionIDs: []string{c.ID.String()},
		Options:       opts,
		Results:       []models.ShadowScanConnectionResult{},
		RequestedBy:   caller(ctx),
	}
	modkit.AuditResource(ctx, AuditResourceConnection, c.ID.String(), c.Name)
	modkit.AuditDetail(ctx, AuditDetailProvider, c.Provider)
	modkit.AuditDetail(ctx, AuditDetailScanID, scan.ID.String())
	if err := s.repo.CreatePendingScan(ctx, scan); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			// The platform was deleted after it was read.
			return nil, models.ErrShadowConnectionNotFound
		}
		return nil, fmt.Errorf("failed to create the scan: %w", err)
	}
	return &ShadowRunnerScan{ScanID: scan.ID, Image: s.scannerImage}, nil
}

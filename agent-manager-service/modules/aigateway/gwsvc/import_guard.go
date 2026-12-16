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
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/managedv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// ManagedLister lists the module's managed core rows of a kind.
type ManagedLister interface {
	List(ctx context.Context, kind string) ([]modkit.ManagedRow, error)
}

// listedKinds are the managed kinds, with their version, that a mark's core kind names.
var listedKinds = map[string]string{
	gwmodels.CoreKindTemplate:      string(managedv1.LLMProviderTemplate),
	gwmodels.CoreKindProvider:      string(managedv1.LLMProvider),
	gwmodels.CoreKindMCPServer:     string(managedv1.MCPServer),
	gwmodels.CoreKindModelEndpoint: string(managedv1.ModelEndpoint),
	gwmodels.CoreKindModel:         string(managedv1.Model),
}

// ImportGuard keeps the module's own pages from changing what a gateway manages. An artifact is imported while it
// has a mark and, when the mark names a core row, while the core still lists that row as managed. The module learns
// of a release lazily: a guard call that finds the row gone cleans the import up.
//
// Guard calls may write, so a service calls them before it opens a transaction or takes a lock.
type ImportGuard struct {
	db          *gorm.DB
	imports     gwrepo.GatewayImportRepository
	deployments gwrepo.DeploymentRepository
	managed     ManagedLister
}

// NewImportGuard creates the guard.
func NewImportGuard(
	db *gorm.DB, imports gwrepo.GatewayImportRepository, deployments gwrepo.DeploymentRepository, managed ManagedLister,
) *ImportGuard {
	return &ImportGuard{db: db, imports: imports, deployments: deployments, managed: managed}
}

// listed reports whether the core still lists the row as managed.
func (g *ImportGuard) listed(ctx context.Context, ouID, coreKind, coreID string) (bool, error) {
	kind, ok := listedKinds[coreKind]
	if !ok {
		return false, fmt.Errorf("unknown core kind %q", coreKind)
	}
	rows, err := g.managed.List(modkit.WithOrgID(ctx, ouID), kind)
	if err != nil {
		return false, fmt.Errorf("failed to list the managed %s rows: %w", coreKind, err)
	}
	for _, row := range rows {
		if row.ID == coreID {
			return true, nil
		}
	}
	return false, nil
}

// release cleans up the import of a core row that is no longer managed, in its own transaction.
func (g *ImportGuard) release(ctx context.Context, ouID, coreKind, coreID string) error {
	return dbx.RetryTx(ctx, g.db, func(tx *gorm.DB) error {
		return dropReleasedImport(ctx, tx, g.imports, g.deployments, ouID, coreKind, coreID)
	})
}

// Imported reports whether the artifact is still an import. It cleans up an import whose core row was released.
func (g *ImportGuard) Imported(ctx context.Context, ouID string, artifactID uuid.UUID) (bool, error) {
	mark, err := g.imports.Mark(ctx, nil, ouID, artifactID)
	if err != nil {
		return false, fmt.Errorf("failed to read the import mark: %w", err)
	}
	if mark == nil {
		return false, nil
	}
	if mark.CoreKind == nil || mark.CoreID == nil {
		return true, nil
	}
	listed, err := g.listed(ctx, ouID, *mark.CoreKind, *mark.CoreID)
	if err != nil {
		return false, err
	}
	if listed {
		return true, nil
	}
	return false, g.release(ctx, ouID, *mark.CoreKind, *mark.CoreID)
}

// RequireEditable is nil, or gwerr.ErrArtifactReadOnly while the artifact is an import.
func (g *ImportGuard) RequireEditable(ctx context.Context, ouID string, artifactID uuid.UUID) error {
	imported, err := g.Imported(ctx, ouID, artifactID)
	if err != nil {
		return err
	}
	if imported {
		return gwerr.ErrArtifactReadOnly
	}
	return nil
}

// RequireTemplateEditable is nil, or gwerr.ErrArtifactReadOnly while a gateway's import still manages the template.
// A template has no mark, so the claim on its handle says whether the module applied it.
func (g *ImportGuard) RequireTemplateEditable(ctx context.Context, ouID, handle string) error {
	claim, err := g.imports.Claim(ctx, nil, ouID, gwmodels.CoreKindTemplate, handle)
	if err != nil {
		return fmt.Errorf("failed to read the claim on template %q: %w", handle, err)
	}
	if claim == nil || claim.Released {
		return nil
	}
	listed, err := g.listed(ctx, ouID, gwmodels.CoreKindTemplate, claim.CoreID)
	if err != nil {
		return err
	}
	if listed {
		return gwerr.ErrArtifactReadOnly
	}
	return g.release(ctx, ouID, gwmodels.CoreKindTemplate, claim.CoreID)
}

// StillImported is the marks whose core row is still managed, or that name no core row. It reads only, so a
// release is left for a later guard call to clean up. It lists each core kind once.
func (g *ImportGuard) StillImported(
	ctx context.Context, ouID string, marks map[uuid.UUID]gwmodels.ImportedArtifact,
) (map[uuid.UUID]gwmodels.ImportedArtifact, error) {
	kept := make(map[uuid.UUID]gwmodels.ImportedArtifact, len(marks))
	listed := map[string]map[string]bool{}
	for id, m := range marks {
		if m.CoreKind == nil || m.CoreID == nil {
			kept[id] = m
			continue
		}
		ids, ok := listed[*m.CoreKind]
		if !ok {
			kind, known := listedKinds[*m.CoreKind]
			if !known {
				return nil, fmt.Errorf("unknown core kind %q", *m.CoreKind)
			}
			rows, err := g.managed.List(modkit.WithOrgID(ctx, ouID), kind)
			if err != nil {
				return nil, fmt.Errorf("failed to list the managed %s rows: %w", *m.CoreKind, err)
			}
			ids = make(map[string]bool, len(rows))
			for _, row := range rows {
				ids[row.ID] = true
			}
			listed[*m.CoreKind] = ids
		}
		if ids[*m.CoreID] {
			kept[id] = m
		}
	}
	return kept, nil
}

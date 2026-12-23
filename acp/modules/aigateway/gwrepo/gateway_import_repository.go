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
	"fmt"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/acp/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/acp/pkg/dbx"
)

// GatewayImportRepository keeps what the module knows about artifacts that gateways pushed. A nil tx means the
// repository's own connection. Writers read first, then create or update, so they open no savepoint and run inside
// a managed unit.
//
//go:generate moq -rm -fmt goimports -skip-ensure -pkg gwrepomocks -out gwrepomocks/gateway_import_repository_mock.go . GatewayImportRepository:GatewayImportRepositoryMock
type GatewayImportRepository interface {
	// MarkImported inserts the mark, or updates its label and core fields.
	MarkImported(ctx context.Context, tx *gorm.DB, m gwmodels.ImportedArtifact) error
	// Mark returns the artifact's mark, or nil when it is unmarked.
	Mark(ctx context.Context, tx *gorm.DB, ouID string, artifactID uuid.UUID) (*gwmodels.ImportedArtifact, error)
	MarksOfCore(ctx context.Context, tx *gorm.DB, ouID, coreKind, coreID string) ([]gwmodels.ImportedArtifact, error)
	// MarksOf returns the marks of the artifacts that have one, by artifact, in one query.
	MarksOf(ctx context.Context, ouID string, artifactIDs []uuid.UUID) (map[uuid.UUID]gwmodels.ImportedArtifact, error)
	// Claim returns the claim on the handle, or nil when there is none.
	Claim(ctx context.Context, tx *gorm.DB, ouID, kind, handle string) (*gwmodels.ImportClaim, error)
	ClaimOfCore(ctx context.Context, tx *gorm.DB, ouID, kind, coreID string) (*gwmodels.ImportClaim, error)
	PutClaim(ctx context.Context, tx *gorm.DB, c gwmodels.ImportClaim) error
	// ForgetCore drops the claim and the marks of a core row.
	ForgetCore(ctx context.Context, tx *gorm.DB, ouID, kind, coreID string) error
	// DetachCore marks the claim of a detached core row detached and drops its marks. It touches only rows that still
	// name that core row, so a claim the handle has since given to another row stays.
	DetachCore(ctx context.Context, tx *gorm.DB, ouID, kind, coreID string) error
	// ForgetTemplate drops the claim and the refused rows of a template handle.
	ForgetTemplate(ctx context.Context, tx *gorm.DB, ouID, handle string) error
	RefuseTemplate(ctx context.Context, tx *gorm.DB, ouID string, gatewayID uuid.UUID, handle string) error
	ClearRefusedTemplate(ctx context.Context, tx *gorm.DB, ouID string, gatewayID uuid.UUID, handle string) error
	TemplateRefused(ctx context.Context, tx *gorm.DB, ouID string, gatewayID uuid.UUID, handle string) (bool, error)
	// PutBudgetCopy inserts a gateway's copy of a budget, or updates its dpid, revision and removal time; a copy with
	// no removal time is live.
	PutBudgetCopy(ctx context.Context, tx *gorm.DB, c gwmodels.ImportedBudgetCopy) error
	// RemoveBudgetCopy marks the gateway's copy removed at the time, unless it already was, and sets its revision; it
	// reports whether a copy was there to mark.
	RemoveBudgetCopy(ctx context.Context, tx *gorm.DB, ouID string, budgetID, gatewayID uuid.UUID, revision int64, at time.Time) (bool, error)
	// BudgetCopies returns the copies of the budgets, by budget, in one query; a nil tx is the repository's own connection. A holder is a copy not removed.
	BudgetCopies(ctx context.Context, tx *gorm.DB, ouID string, budgetIDs []uuid.UUID) (map[uuid.UUID][]gwmodels.ImportedBudgetCopy, error)
	// RefuseBudget records that the gateway's budget of the name was refused; recording it again changes nothing, and
	// puts a cleared refusal back in force.
	RefuseBudget(ctx context.Context, tx *gorm.DB, ouID string, gatewayID uuid.UUID, name string) error
	// ClearRefusedBudget records that the gateway deleted its refused budget of the name, unless that is recorded
	// already. The refusal is kept: reports the gateway sent before may still wait to be written.
	ClearRefusedBudget(ctx context.Context, tx *gorm.DB, ouID string, gatewayID uuid.UUID, name string) error
	// RefusedBudgetGateways returns, for each of the names that has any, the gateways whose budget of it was refused
	// and not cleared before since.
	RefusedBudgetGateways(ctx context.Context, ouID string, names []string, since time.Time) (map[string][]uuid.UUID, error)
}

// NotImportedArtifactSQL is the SQL condition that the artifact in col is not marked as imported, so the Agent
// Control Plane never renders or places it. It binds no arguments.
func NotImportedArtifactSQL(col string) string {
	return "NOT EXISTS (SELECT 1 FROM mod_ai_gateway_imported_artifacts im WHERE im.artifact_id = " + col + ")"
}

// GatewayImportRepo implements GatewayImportRepository using GORM.
type GatewayImportRepo struct {
	db *gorm.DB
}

// NewGatewayImportRepo creates a gateway import repository.
func NewGatewayImportRepo(db *gorm.DB) GatewayImportRepository {
	return &GatewayImportRepo{db: db}
}

// on returns tx, or the repository's own connection when tx is nil, bound to ctx.
func (r *GatewayImportRepo) on(ctx context.Context, tx *gorm.DB) *gorm.DB {
	if tx == nil {
		tx = r.db
	}
	return tx.WithContext(ctx)
}

func (r *GatewayImportRepo) MarkImported(ctx context.Context, tx *gorm.DB, m gwmodels.ImportedArtifact) error {
	conn := r.on(ctx, tx)
	existing, err := r.Mark(ctx, tx, m.OUID, m.ArtifactUUID)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	if existing == nil {
		m.CreatedAt, m.UpdatedAt = now, now
		if err := conn.Create(&m).Error; err != nil {
			return fmt.Errorf("failed to create the import mark: %w", err)
		}
		return nil
	}
	err = conn.Model(&gwmodels.ImportedArtifact{}).
		Where("org_id = ? AND artifact_id = ?", m.OUID, m.ArtifactUUID).
		Updates(map[string]any{
			"core_kind": m.CoreKind, "core_id": m.CoreID, "source_label": m.SourceLabel, "updated_at": now,
		}).Error
	if err != nil {
		return fmt.Errorf("failed to update the import mark: %w", err)
	}
	return nil
}

func (r *GatewayImportRepo) Mark(ctx context.Context, tx *gorm.DB, ouID string, artifactID uuid.UUID) (*gwmodels.ImportedArtifact, error) {
	var m gwmodels.ImportedArtifact
	err := r.on(ctx, tx).Where("org_id = ? AND artifact_id = ?", ouID, artifactID).Take(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		//nolint:nilnil // no mark is a valid answer: the artifact was not imported
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to read the import mark: %w", err)
	}
	return &m, nil
}

func (r *GatewayImportRepo) MarksOfCore(ctx context.Context, tx *gorm.DB, ouID, coreKind, coreID string) ([]gwmodels.ImportedArtifact, error) {
	var marks []gwmodels.ImportedArtifact
	err := r.on(ctx, tx).Where("org_id = ? AND core_kind = ? AND core_id = ?", ouID, coreKind, coreID).
		Order("artifact_id").Find(&marks).Error
	if err != nil {
		return nil, fmt.Errorf("failed to list the import marks of the core row: %w", err)
	}
	return marks, nil
}

func (r *GatewayImportRepo) MarksOf(ctx context.Context, ouID string, artifactIDs []uuid.UUID) (map[uuid.UUID]gwmodels.ImportedArtifact, error) {
	out := make(map[uuid.UUID]gwmodels.ImportedArtifact, len(artifactIDs))
	if len(artifactIDs) == 0 {
		return out, nil
	}
	var marks []gwmodels.ImportedArtifact
	if err := r.on(ctx, nil).Where("org_id = ? AND artifact_id IN ?", ouID, artifactIDs).Find(&marks).Error; err != nil {
		return nil, fmt.Errorf("failed to list the import marks: %w", err)
	}
	for _, m := range marks {
		out[m.ArtifactUUID] = m
	}
	return out, nil
}

func (r *GatewayImportRepo) Claim(ctx context.Context, tx *gorm.DB, ouID, kind, handle string) (*gwmodels.ImportClaim, error) {
	return r.takeClaim(r.on(ctx, tx).Where("org_id = ? AND kind = ? AND handle = ?", ouID, kind, handle))
}

func (r *GatewayImportRepo) ClaimOfCore(ctx context.Context, tx *gorm.DB, ouID, kind, coreID string) (*gwmodels.ImportClaim, error) {
	return r.takeClaim(r.on(ctx, tx).Where("org_id = ? AND kind = ? AND core_id = ?", ouID, kind, coreID))
}

func (r *GatewayImportRepo) takeClaim(q *gorm.DB) (*gwmodels.ImportClaim, error) {
	var c gwmodels.ImportClaim
	err := q.Take(&c).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		//nolint:nilnil // no claim is a valid answer: the handle was never applied
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to read the import claim: %w", err)
	}
	return &c, nil
}

func (r *GatewayImportRepo) PutClaim(ctx context.Context, tx *gorm.DB, c gwmodels.ImportClaim) error {
	conn := r.on(ctx, tx)
	existing, err := r.Claim(ctx, tx, c.OUID, c.Kind, c.Handle)
	if err != nil {
		return err
	}
	c.UpdatedAt = time.Now().UTC()
	if existing == nil {
		if err := conn.Create(&c).Error; err != nil {
			return fmt.Errorf("failed to create the import claim: %w", err)
		}
		return nil
	}
	err = conn.Model(&gwmodels.ImportClaim{}).
		Where("org_id = ? AND kind = ? AND handle = ?", c.OUID, c.Kind, c.Handle).
		Updates(map[string]any{"core_id": c.CoreID, "detached": c.Detached, "updated_at": c.UpdatedAt}).Error
	if err != nil {
		return fmt.Errorf("failed to update the import claim: %w", err)
	}
	return nil
}

func (r *GatewayImportRepo) ForgetCore(ctx context.Context, tx *gorm.DB, ouID, kind, coreID string) error {
	conn := r.on(ctx, tx)
	if err := conn.Where("org_id = ? AND kind = ? AND core_id = ?", ouID, kind, coreID).
		Delete(&gwmodels.ImportClaim{}).Error; err != nil {
		return fmt.Errorf("failed to delete the import claim: %w", err)
	}
	return r.dropMarksOfCore(conn, ouID, kind, coreID)
}

func (r *GatewayImportRepo) DetachCore(ctx context.Context, tx *gorm.DB, ouID, kind, coreID string) error {
	conn := r.on(ctx, tx)
	err := conn.Model(&gwmodels.ImportClaim{}).Where("org_id = ? AND kind = ? AND core_id = ?", ouID, kind, coreID).
		Updates(map[string]any{"detached": true, "updated_at": time.Now().UTC()}).Error
	if err != nil {
		return fmt.Errorf("failed to detach the import claim: %w", err)
	}
	return r.dropMarksOfCore(conn, ouID, kind, coreID)
}

func (r *GatewayImportRepo) dropMarksOfCore(conn *gorm.DB, ouID, kind, coreID string) error {
	err := conn.Where("org_id = ? AND core_kind = ? AND core_id = ?", ouID, kind, coreID).
		Delete(&gwmodels.ImportedArtifact{}).Error
	if err != nil {
		return fmt.Errorf("failed to delete the import marks: %w", err)
	}
	return nil
}

func (r *GatewayImportRepo) ForgetTemplate(ctx context.Context, tx *gorm.DB, ouID, handle string) error {
	conn := r.on(ctx, tx)
	if err := conn.Where("org_id = ? AND kind = ? AND handle = ?", ouID, gwmodels.CoreKindTemplate, handle).
		Delete(&gwmodels.ImportClaim{}).Error; err != nil {
		return fmt.Errorf("failed to delete the template's import claim: %w", err)
	}
	err := conn.Where("org_id = ? AND template_handle = ?", ouID, handle).Delete(&gwmodels.RefusedTemplate{}).Error
	if err != nil {
		return fmt.Errorf("failed to delete the template's refusals: %w", err)
	}
	return nil
}

func (r *GatewayImportRepo) RefuseTemplate(ctx context.Context, tx *gorm.DB, ouID string, gatewayID uuid.UUID, handle string) error {
	refused, err := r.TemplateRefused(ctx, tx, ouID, gatewayID, handle)
	if err != nil || refused {
		return err
	}
	err = r.on(ctx, tx).Create(&gwmodels.RefusedTemplate{
		OUID: ouID, GatewayUUID: gatewayID, TemplateHandle: handle, CreatedAt: time.Now().UTC(),
	}).Error
	if err != nil {
		return fmt.Errorf("failed to record the template refusal: %w", err)
	}
	return nil
}

func (r *GatewayImportRepo) ClearRefusedTemplate(ctx context.Context, tx *gorm.DB, ouID string, gatewayID uuid.UUID, handle string) error {
	err := r.on(ctx, tx).Where("org_id = ? AND gateway_id = ? AND template_handle = ?", ouID, gatewayID, handle).
		Delete(&gwmodels.RefusedTemplate{}).Error
	if err != nil {
		return fmt.Errorf("failed to clear the template refusal: %w", err)
	}
	return nil
}

func (r *GatewayImportRepo) TemplateRefused(ctx context.Context, tx *gorm.DB, ouID string, gatewayID uuid.UUID, handle string) (bool, error) {
	var n int64
	err := r.on(ctx, tx).Model(&gwmodels.RefusedTemplate{}).
		Where("org_id = ? AND gateway_id = ? AND template_handle = ?", ouID, gatewayID, handle).Count(&n).Error
	if err != nil {
		return false, fmt.Errorf("failed to read the template refusals: %w", err)
	}
	return n > 0, nil
}

func (r *GatewayImportRepo) PutBudgetCopy(ctx context.Context, tx *gorm.DB, c gwmodels.ImportedBudgetCopy) error {
	conn := r.on(ctx, tx)
	var n int64
	err := conn.Model(&gwmodels.ImportedBudgetCopy{}).
		Where("budget_id = ? AND gateway_id = ?", c.BudgetID, c.GatewayID).Count(&n).Error
	if err != nil {
		return fmt.Errorf("failed to read the budget copy: %w", err)
	}
	now := time.Now().UTC()
	if n == 0 {
		c.CreatedAt, c.UpdatedAt = now, now
		if err := conn.Create(&c).Error; err != nil {
			return fmt.Errorf("failed to create the budget copy: %w", err)
		}
		return nil
	}
	var removedAt any
	if c.RemovedAt != nil {
		removedAt = *c.RemovedAt
	}
	err = conn.Model(&gwmodels.ImportedBudgetCopy{}).
		Where("budget_id = ? AND gateway_id = ?", c.BudgetID, c.GatewayID).
		Updates(map[string]any{"dpid": c.DPID, "revision": c.Revision, "removed_at": removedAt, "updated_at": now}).Error
	if err != nil {
		return fmt.Errorf("failed to update the budget copy: %w", err)
	}
	return nil
}

func (r *GatewayImportRepo) RemoveBudgetCopy(ctx context.Context, tx *gorm.DB, ouID string, budgetID, gatewayID uuid.UUID, revision int64, at time.Time) (bool, error) {
	res := r.on(ctx, tx).Model(&gwmodels.ImportedBudgetCopy{}).
		Where("org_id = ? AND budget_id = ? AND gateway_id = ?", ouID, budgetID, gatewayID).
		Updates(map[string]any{
			"removed_at": gorm.Expr("COALESCE(removed_at, ?)", at), "revision": revision, "updated_at": time.Now().UTC(),
		})
	if res.Error != nil {
		return false, fmt.Errorf("failed to remove the budget copy: %w", res.Error)
	}
	return res.RowsAffected > 0, nil
}

func (r *GatewayImportRepo) BudgetCopies(ctx context.Context, tx *gorm.DB, ouID string, budgetIDs []uuid.UUID) (map[uuid.UUID][]gwmodels.ImportedBudgetCopy, error) {
	out := map[uuid.UUID][]gwmodels.ImportedBudgetCopy{}
	for _, chunk := range dbx.Chunks(budgetIDs) {
		var rows []gwmodels.ImportedBudgetCopy
		if err := r.on(ctx, tx).Where("org_id = ? AND budget_id IN ?", ouID, chunk).Find(&rows).Error; err != nil {
			return nil, fmt.Errorf("failed to read the budget copies: %w", err)
		}
		for _, c := range rows {
			out[c.BudgetID] = append(out[c.BudgetID], c)
		}
	}
	return out, nil
}

func (r *GatewayImportRepo) RefuseBudget(ctx context.Context, tx *gorm.DB, ouID string, gatewayID uuid.UUID, name string) error {
	conn := r.on(ctx, tx)
	var n int64
	err := conn.Model(&gwmodels.RefusedBudget{}).
		Where("org_id = ? AND gateway_id = ? AND name = ?", ouID, gatewayID, name).Count(&n).Error
	if err != nil {
		return fmt.Errorf("failed to read the budget refusals: %w", err)
	}
	if n > 0 {
		err = conn.Model(&gwmodels.RefusedBudget{}).
			Where("org_id = ? AND gateway_id = ? AND name = ?", ouID, gatewayID, name).Update("cleared_at", nil).Error
		if err != nil {
			return fmt.Errorf("failed to record the budget refusal: %w", err)
		}
		return nil
	}
	err = conn.Create(&gwmodels.RefusedBudget{OrgID: ouID, GatewayID: gatewayID, Name: name, CreatedAt: time.Now().UTC()}).Error
	if err != nil {
		return fmt.Errorf("failed to record the budget refusal: %w", err)
	}
	return nil
}

// clearedRefusalKept is how long a cleared refusal is kept: far longer than any report waits to be written.
const clearedRefusalKept = 24 * time.Hour

func (r *GatewayImportRepo) ClearRefusedBudget(ctx context.Context, tx *gorm.DB, ouID string, gatewayID uuid.UUID, name string) error {
	conn := r.on(ctx, tx)
	now := time.Now().UTC()
	err := conn.Where("org_id = ? AND gateway_id = ? AND cleared_at < ?", ouID, gatewayID, now.Add(-clearedRefusalKept)).
		Delete(&gwmodels.RefusedBudget{}).Error
	if err != nil {
		return fmt.Errorf("failed to delete the old budget refusals: %w", err)
	}
	err = conn.Model(&gwmodels.RefusedBudget{}).
		Where("org_id = ? AND gateway_id = ? AND name = ? AND cleared_at IS NULL", ouID, gatewayID, name).
		Update("cleared_at", now).Error
	if err != nil {
		return fmt.Errorf("failed to clear the budget refusal: %w", err)
	}
	return nil
}

func (r *GatewayImportRepo) RefusedBudgetGateways(
	ctx context.Context, ouID string, names []string, since time.Time,
) (map[string][]uuid.UUID, error) {
	out := map[string][]uuid.UUID{}
	for _, chunk := range dbx.Chunks(names) {
		var rows []gwmodels.RefusedBudget
		err := r.db.WithContext(ctx).
			Where("org_id = ? AND name IN ? AND (cleared_at IS NULL OR cleared_at > ?)", ouID, chunk, since.UTC()).
			Find(&rows).Error
		if err != nil {
			return nil, fmt.Errorf("failed to read the budget refusals: %w", err)
		}
		for _, row := range rows {
			out[row.Name] = append(out[row.Name], row.GatewayID)
		}
	}
	return out, nil
}

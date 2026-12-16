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

// Package repositories stores Shadow AI Discovery's connections, scans and
// findings in the module's tables. It is main's ShadowAgentRepository with
// its PostgreSQL-only SQL rewritten as portable SQL (schema rule 10), so it
// runs on SQLite, PostgreSQL and SQL Server.
package repositories

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/shadowaidiscovery/models"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dberr"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// ShadowCorrelationSource is the signal source of signals derived across
// connections (not from one provider call).
const ShadowCorrelationSource = "correlation"

// How many rows one insert writes. SQL Server takes at most 2,100
// parameters a statement: a finding row takes 22, a signal 8, a scan's
// finding 3 and a scan's connection 4.
const (
	findingInsertBatch     = 90
	signalInsertBatch      = 250
	scanFindingInsertBatch = 500
)

// TxStep runs inside a repository method's transaction, after its rows are
// written: the service stores or deletes a connection's secret with it, so
// the row and its secret change together.
type TxStep func(tx *gorm.DB) error

func (s TxStep) run(tx *gorm.DB) error {
	if s == nil {
		return nil
	}
	return s(tx)
}

// ShadowFindingInput is one agent of a connection's scan, as persisted.
type ShadowFindingInput struct {
	Finding models.ShadowFinding
	Signals []models.ShadowFindingSignal
}

// ShadowConnectionApply is what one connection's scan found.
type ShadowConnectionApply struct {
	OrgID         string
	ConnectionID  uuid.UUID
	ScanID        uuid.UUID
	ScanStartedAt time.Time
	Findings      []ShadowFindingInput
	// Complete is true when every listing the connection's settings enable
	// succeeded completely. Only then is an agent of the connection that the
	// scan did not return marked as no longer present, and its stale
	// evidence removed.
	Complete bool
	// UnfinishedScopes are the scopes (for a source code scan, the
	// repositories) the scan could not finish; when Complete, their agents
	// and evidence are left as they are. Empty for cloud scans.
	UnfinishedScopes []string
	// Result, when set, is the connection's final result in a running cloud
	// scan, stored at ResultIndex of the scan's results in the same
	// transaction (its FindingsCount set to the agents written). The scan
	// must still be running under Attempt: otherwise nothing is written and
	// ApplyConnectionResult fails with models.ErrShadowScanNotRunning.
	Result      *models.ShadowScanConnectionResult
	ResultIndex int
	// Attempt is the scan's attempts value when the worker claimed it, used
	// with Result as a fencing token: a worker whose lease another worker
	// took over (which raised attempts) writes nothing.
	Attempt int
}

// ShadowScanPublish is what a source code scan command published for its
// pending scan of one connection.
type ShadowScanPublish struct {
	// Apply is the connection's result; Apply.ScanID is the scan.
	Apply ShadowConnectionApply
	// Status is the scan's final status.
	Status string
	// Result is the connection's result in the scan. Its FindingsCount is set
	// to the number of agents written.
	Result     models.ShadowScanConnectionResult
	FinishedAt time.Time
	// TokenExpiredCreatedBy is, for a publish with a scan token, when a scan
	// created at or before it has outlived its own scan token, so its results
	// may only be uploaded from the console. The zero time (a console upload)
	// limits none.
	TokenExpiredCreatedBy time.Time
	// BodySHA256 is, for a publish with a scan token, the SHA-256 of its
	// request body, stored with the scan so a repeat of the same publish can
	// be told apart from a different one. Nil (a console upload) stores none.
	BodySHA256 []byte
}

// ShadowFindingFilter selects agents.
type ShadowFindingFilter struct {
	Provider string
	// Onboarded keeps only the onboarded agents (true) or only the others
	// (false); nil keeps both.
	Onboarded    *bool
	ConnectionID *uuid.UUID
	// ScanID keeps the agents that scan found, present or not. Without it,
	// only the agents present now are listed.
	ScanID *uuid.UUID
	Search string
	Limit  int
	Offset int
}

// ShadowFindingSource is one connection that found an agent: the agent's
// finding in that connection.
type ShadowFindingSource struct {
	FindingID      string `json:"findingId"`
	ConnectionID   string `json:"connectionId"`
	ConnectionName string `json:"connectionName"`
	Present        bool   `json:"present"`
}

// ShadowFindingRow is one agent: a finding, its connection's name, and
// every connection that found the same agent (same platform, kind and
// external ID).
type ShadowFindingRow struct {
	models.ShadowFinding
	ConnectionName string                `gorm:"column:connection_name"`
	FoundBy        []ShadowFindingSource `gorm:"-"`
}

// ShadowSummary counts an org's agents (each agent once, however many
// connections found it, and only the agents their platforms still list),
// how many of them are onboarded, and the connections.
type ShadowSummary struct {
	Total       int
	ByProvider  map[string]int
	Onboarded   int
	Connections int
}

// ShadowAgentRepository persists Shadow AI Discovery connections, scans and
// findings. Every method is scoped to an org (org_id) except the scan
// worker's claim and lease calls, which work across orgs by design.
//
//go:generate moq -rm -fmt goimports -skip-ensure -pkg repomocks -out repomocks/repository_mock.go . ShadowAgentRepository:ShadowAgentRepositoryMock
type ShadowAgentRepository interface {
	ListConnections(ctx context.Context, orgID string) ([]models.ShadowConnection, error)
	GetConnection(ctx context.Context, orgID string, id uuid.UUID) (*models.ShadowConnection, error)
	// CreateConnection inserts c and runs also in the same transaction (to
	// store its secret). It fails with models.ErrShadowConnectionNameTaken
	// when the org has a connection of that name in any case.
	CreateConnection(ctx context.Context, c *models.ShadowConnection, also TxStep) error
	// UpdateConnection saves c's name and settings and runs also in the same
	// transaction (to replace its secret). It fails with
	// models.ErrShadowConnectionNameTaken on a duplicate name, and with
	// gorm.ErrRecordNotFound when the connection is gone.
	UpdateConnection(ctx context.Context, c *models.ShadowConnection, also TxStep) error
	// DeleteConnection deletes the org's connection id with its agents and
	// evidence, fails its pending scans with
	// models.ShadowScanPlatformDeletedMessage, and runs also (to delete its
	// secret), in one transaction. A publish to one of those scans waiting
	// on the connection then fails with models.ErrShadowScanNotPending. It
	// returns false when the org has no connection id.
	DeleteConnection(ctx context.Context, orgID string, id uuid.UUID, also TxStep) (bool, error)
	SaveConnectionTest(ctx context.Context, orgID string, id uuid.UUID, at time.Time, result models.ShadowConnectionTestInfo) error

	// CreateScan records s. A queued or running scan takes the org's one
	// active scan: it fails with models.ErrShadowScanInProgress while another
	// scan of the org is queued or running.
	CreateScan(ctx context.Context, s *models.ShadowScan) error
	// CreatePendingScan records s, a pending source code scan of one
	// connection, while it holds a lock on that connection, so a delete of
	// the connection either waits and then fails the scan, or ran first. It
	// fails with gorm.ErrRecordNotFound when the org has no such connection.
	CreatePendingScan(ctx context.Context, s *models.ShadowScan) error
	// ListScans returns a page of the org's scans, newest first, and the
	// count of all its scans.
	ListScans(ctx context.Context, orgID string, limit, offset int) ([]models.ShadowScan, int64, error)
	GetScan(ctx context.Context, orgID string, id uuid.UUID) (*models.ShadowScan, error)
	// DeleteFinishedScans deletes the org's scans that are not pending, queued
	// or running, and returns how many it deleted. Agents and their evidence
	// are kept; only the scan records and their per-scan lists go.
	DeleteFinishedScans(ctx context.Context, orgID string) (int64, error)
	// DeleteScan deletes the org's scan id like DeleteFinishedScans does. It
	// fails with gorm.ErrRecordNotFound when the org has no scan id, and with
	// models.ErrShadowScanActive when the scan is pending, queued or running.
	DeleteScan(ctx context.Context, orgID string, id uuid.UUID) error
	// CancelPendingScan fails the org's pending scan id: no results were
	// published or uploaded for it. Each connection of the scan gets a failed
	// result saying so. It returns false when the org has no pending scan id.
	CancelPendingScan(ctx context.Context, orgID string, id uuid.UUID, now time.Time) (bool, error)
	// CancelActiveScan fails the org's queued or running cloud scan id at
	// once. Connections that finished keep their results and agents (counted
	// in findings_count); each connection still queued or running fails with
	// models.ShadowConnectionCancelledMessage and keeps what it recorded so
	// far. It returns false when the org has no queued or running scan id, and
	// when every connection of a running scan has finished (its worker
	// records it).
	CancelActiveScan(ctx context.Context, orgID string, id uuid.UUID, now time.Time) (bool, error)
	// LatestScan returns the org's newest scan that is not pending (a pending
	// source code scan must not hide a cloud scan that is running) and not an
	// inventory file upload (finished when created, it must not hide one
	// either), or gorm.ErrRecordNotFound when it has none.
	LatestScan(ctx context.Context, orgID string) (*models.ShadowScan, error)
	// ClaimDueScans leases queued scans, and running scans whose lease ran
	// out (their worker died), across orgs. Each claim raises the scan's
	// attempts; the worker passes the claimed value as attempt to the calls
	// below, a fencing token, so a worker whose lease ran out and was taken
	// over changes nothing.
	ClaimDueScans(ctx context.Context, now time.Time, lease time.Duration, limit int) ([]models.ShadowScan, error)
	// RenewScanLease extends the lease of scan id. It returns false, and
	// changes nothing, when the scan is no longer running under attempt (it
	// was cancelled, or another worker took it over).
	RenewScanLease(ctx context.Context, id uuid.UUID, attempt int, until time.Time) (bool, error)
	// UpdateScanProgress writes the results of a running scan so far. It
	// returns false, and changes nothing, when the scan is no longer running
	// under attempt (it was cancelled, or another worker took it over).
	UpdateScanProgress(
		ctx context.Context, id uuid.UUID, attempt int, results []models.ShadowScanConnectionResult,
	) (bool, error)
	// ScanRunning reports whether scan id is still running under attempt.
	ScanRunning(ctx context.Context, id uuid.UUID, attempt int) (bool, error)
	// FinishScan records the outcome of a scan running under s.Attempts. It
	// returns false, and changes nothing, when the scan is no longer running
	// under it (it was cancelled, or another worker took it over).
	FinishScan(ctx context.Context, s *models.ShadowScan) (bool, error)

	// ApplyConnectionResult writes one connection's scan in one transaction
	// and returns how many agents it wrote.
	ApplyConnectionResult(ctx context.Context, in ShadowConnectionApply) (int, error)
	// PublishScanResults finishes a pending source code scan with what its
	// scan command found, in one transaction, and returns how many agents it
	// wrote. It locks the connection and the scan, so publishes of one
	// connection run one at a time. It fails with gorm.ErrRecordNotFound when
	// the org has no such scan or connection, models.ErrShadowScanNotPending
	// when the scan was published, cancelled or expired already, or its
	// connection was deleted, models.ErrShadowScanTokenExpired for a scan
	// created at or before in.TokenExpiredCreatedBy, and
	// models.ErrShadowScanSuperseded when a newer scan of the connection has
	// published its results. In the same transaction it fails every older
	// pending scan of the connection with models.ShadowScanSupersededMessage:
	// their publish would be refused.
	PublishScanResults(ctx context.Context, in ShadowScanPublish) (int, error)
	// SaveUploadedScan records scan, a finished scan of one connection whose
	// agents came from an uploaded inventory file, and applies in (its
	// agents) in one transaction. It returns how many agents it wrote, and
	// sets scan's findings counts to it, and the connection's last upload
	// time to scan's finish. It locks the connection, so uploads of one
	// connection run one at a time. It fails with gorm.ErrRecordNotFound
	// when the org has no such connection, and models.ErrShadowScanSuperseded
	// when a scan of the connection created after this one has finished
	// meanwhile (one that expired or was cancelled does not count).
	SaveUploadedScan(ctx context.Context, scan *models.ShadowScan, in ShadowConnectionApply) (int, error)
	// ListOrgFindings returns the org's present agents (for correlation).
	ListOrgFindings(ctx context.Context, orgID string) ([]models.ShadowFinding, error)
	// ApplyCorrelation replaces the org's cross-connection relations and
	// evidence.
	ApplyCorrelation(ctx context.Context, orgID string, relations map[uuid.UUID][]models.ShadowFindingRelation,
		signals map[uuid.UUID][]models.ShadowFindingSignal) error

	// ListFindings lists agents, one row per agent however many connections
	// found it.
	ListFindings(ctx context.Context, orgID string, f ShadowFindingFilter) ([]ShadowFindingRow, int, error)
	GetFinding(ctx context.Context, orgID string, id uuid.UUID) (*ShadowFindingRow, error)
	ListSignals(ctx context.Context, orgID string, findingID uuid.UUID) ([]models.ShadowFindingSignal, error)
	// OnboardFinding links the agent (its finding in every connection that
	// found it) to the Agent Manager agent agentID registered for it. It fails
	// with models.ErrShadowAlreadyOnboarded when the agent is already linked,
	// and gorm.ErrRecordNotFound when the org has no such finding. also runs
	// first in the same transaction (to lock the agent).
	OnboardFinding(ctx context.Context, orgID string, id, agentID uuid.UUID, by string, at time.Time, also TxStep) error
	// UnlinkAgent removes the onboarding link to agent agentID, which is
	// being deleted: every finding of the org linked to it, on every
	// connection, is unmanaged again. It runs in tx, the agent delete's
	// transaction, and returns how many rows it changed.
	UnlinkAgent(ctx context.Context, tx *gorm.DB, orgID string, agentID uuid.UUID) (int64, error)
	// DeleteFinding deletes an agent: every row of it (one per connection
	// that found it) with its evidence and its per-scan links. It returns
	// false when the org has no finding with that ID.
	DeleteFinding(ctx context.Context, orgID string, id uuid.UUID) (bool, error)
	// DeleteFindings deletes every agent of the org with its evidence, and
	// returns how many agents it deleted. Connections and scans are kept.
	DeleteFindings(ctx context.Context, orgID string) (int64, error)
	Summary(ctx context.Context, orgID string) (ShadowSummary, error)
}

type shadowAgentRepository struct {
	db *gorm.DB
}

// NewShadowAgentRepository creates a ShadowAgentRepository.
func NewShadowAgentRepository(db *gorm.DB) ShadowAgentRepository {
	return &shadowAgentRepository{db: db}
}

func newID() uuid.UUID { return uuid.Must(uuid.NewV7()) }

// ---- connections ----

func (r *shadowAgentRepository) ListConnections(ctx context.Context, orgID string) ([]models.ShadowConnection, error) {
	var out []models.ShadowConnection
	err := r.db.WithContext(ctx).Where("org_id = ?", orgID).Order("name_key, id").Find(&out).Error
	return out, err
}

func (r *shadowAgentRepository) GetConnection(ctx context.Context, orgID string, id uuid.UUID) (*models.ShadowConnection, error) {
	var c models.ShadowConnection
	if err := r.db.WithContext(ctx).Where("org_id = ? AND id = ?", orgID, id).First(&c).Error; err != nil {
		return nil, err
	}
	return &c, nil
}

func (r *shadowAgentRepository) CreateConnection(ctx context.Context, c *models.ShadowConnection, also TxStep) error {
	if c.ID == uuid.Nil {
		c.ID = newID()
	}
	c.NameKey = strings.ToLower(c.Name)
	if c.SecretHints == nil {
		c.SecretHints = map[string]string{}
	}
	now := dbx.Now()
	c.CreatedAt, c.UpdatedAt = now, now
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(c).Error; err != nil {
			if dberr.IsDuplicateKey(err) {
				return models.ErrShadowConnectionNameTaken
			}
			return err
		}
		return also.run(tx)
	})
}

func (r *shadowAgentRepository) UpdateConnection(ctx context.Context, c *models.ShadowConnection, also TxStep) error {
	c.NameKey = strings.ToLower(c.Name)
	if c.SecretHints == nil {
		c.SecretHints = map[string]string{}
	}
	c.UpdatedAt = dbx.Now()
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Table(models.TableConnections).
			Where("org_id = ? AND id = ?", c.OrgID, c.ID).
			Updates(map[string]any{
				"name":         c.Name,
				"name_key":     c.NameKey,
				"config":       dbx.JSON(c.Config),
				"secret_hints": dbx.JSON(c.SecretHints),
				"updated_at":   c.UpdatedAt,
			})
		if dberr.IsDuplicateKey(res.Error) {
			return models.ErrShadowConnectionNameTaken
		}
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		return also.run(tx)
	})
}

func (r *shadowAgentRepository) DeleteConnection(ctx context.Context, orgID string, id uuid.UUID, also TxStep) (bool, error) {
	deleted := false
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// The connection first, as a publish does, so a publish of its
		// pending scan waits and then finds the scan failed (409), and a
		// pending scan being created waits and is then failed too.
		err := dbx.LockRow(tx, models.TableConnections, "updated_at", "org_id = ? AND id = ?", orgID, id)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("locking the connection: %w", err)
		}
		// Scans have no foreign key to their connection, so a pending scan
		// would wait for results forever. It fails while the connection
		// still exists, so its result keeps the connection's name.
		pending, err := pendingScansOfConnection(tx, orgID, id, "", time.Time{})
		if err != nil {
			return err
		}
		if _, err := failPendingScans(tx, orgID, pending, dbx.Now(),
			models.ShadowScanPlatformDeletedMessage, nil); err != nil {
			return fmt.Errorf("failing the pending scans: %w", err)
		}
		// Its findings, their evidence and their per-scan links go with it
		// (ON DELETE CASCADE).
		res := tx.Where("org_id = ? AND id = ?", orgID, id).Delete(&models.ShadowConnection{})
		if res.Error != nil {
			return res.Error
		}
		deleted = res.RowsAffected > 0
		return also.run(tx)
	})
	return deleted, err
}

func (r *shadowAgentRepository) SaveConnectionTest(
	ctx context.Context, orgID string, id uuid.UUID, at time.Time, result models.ShadowConnectionTestInfo,
) error {
	return r.db.WithContext(ctx).Table(models.TableConnections).
		Where("org_id = ? AND id = ?", orgID, id).
		Updates(map[string]any{"last_tested_at": at, "last_test_result": dbx.JSON(result)}).Error
}

// ---- scans ----

// insertScan writes s and the connections it covers, in order.
func insertScan(tx *gorm.DB, s *models.ShadowScan) error {
	if s.ID == uuid.Nil {
		s.ID = newID()
	}
	if s.Results == nil {
		s.Results = []models.ShadowScanConnectionResult{}
	}
	if s.ConnectionIDs == nil {
		s.ConnectionIDs = []string{}
	}
	s.InventoryUpload = s.Options.InventoryUpload
	if err := tx.Create(s).Error; err != nil {
		return err
	}
	rows := make([]models.ShadowScanConnection, 0, len(s.ConnectionIDs))
	for i, idStr := range s.ConnectionIDs {
		id, err := uuid.Parse(idStr)
		if err != nil {
			return fmt.Errorf("the scan's connection ID %q: %w", idStr, err)
		}
		rows = append(rows, models.ShadowScanConnection{OrgID: s.OrgID, ScanID: s.ID, ConnectionID: id, Position: i})
	}
	if len(rows) == 0 {
		return nil
	}
	if err := tx.CreateInBatches(&rows, scanFindingInsertBatch).Error; err != nil {
		return fmt.Errorf("recording the scan's connections: %w", err)
	}
	return nil
}

// loadScanConnections fills in the ConnectionIDs of scans, in order.
func loadScanConnections(db *gorm.DB, scans []models.ShadowScan) error {
	if len(scans) == 0 {
		return nil
	}
	ids := make([]uuid.UUID, len(scans))
	for i := range scans {
		ids[i] = scans[i].ID
		scans[i].ConnectionIDs = []string{}
	}
	byScan := make(map[uuid.UUID][]string, len(scans))
	for _, chunk := range dbx.Chunks(ids) {
		var rows []models.ShadowScanConnection
		if err := db.Where("scan_id IN ?", chunk).Order("scan_id, position").Find(&rows).Error; err != nil {
			return fmt.Errorf("reading the scans' connections: %w", err)
		}
		for _, row := range rows {
			byScan[row.ScanID] = append(byScan[row.ScanID], row.ConnectionID.String())
		}
	}
	for i := range scans {
		if list, ok := byScan[scans[i].ID]; ok {
			scans[i].ConnectionIDs = list
		}
	}
	return nil
}

// getScan reads the org's scan id with its connections; gorm.ErrRecordNotFound
// when there is none.
func getScan(db *gorm.DB, orgID string, id uuid.UUID) (*models.ShadowScan, error) {
	var scans []models.ShadowScan
	if err := db.Where("org_id = ? AND id = ?", orgID, id).Limit(1).Find(&scans).Error; err != nil {
		return nil, err
	}
	if len(scans) == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	if err := loadScanConnections(db, scans); err != nil {
		return nil, err
	}
	return &scans[0], nil
}

func (r *shadowAgentRepository) CreateScan(ctx context.Context, s *models.ShadowScan) error {
	now := dbx.Now()
	s.CreatedAt, s.UpdatedAt = now, now
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := insertScan(tx, s); err != nil {
			return err
		}
		if s.Status != models.ShadowScanQueued && s.Status != models.ShadowScanRunning {
			return nil
		}
		// One row per org: a second active scan is refused by its key.
		inserted, err := dbx.InsertIfAbsent(tx, &models.ShadowActiveScan{OrgID: s.OrgID, ScanID: s.ID})
		if err != nil {
			return fmt.Errorf("recording the active scan: %w", err)
		}
		if !inserted {
			return models.ErrShadowScanInProgress
		}
		return nil
	})
}

func (r *shadowAgentRepository) CreatePendingScan(ctx context.Context, s *models.ShadowScan) error {
	if len(s.ConnectionIDs) != 1 {
		return fmt.Errorf("a pending scan has one connection, not %d", len(s.ConnectionIDs))
	}
	connID, err := uuid.Parse(s.ConnectionIDs[0])
	if err != nil {
		return fmt.Errorf("the scan's connection ID: %w", err)
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := dbx.LockRow(tx, models.TableConnections, "updated_at", "org_id = ? AND id = ?", s.OrgID, connID); err != nil {
			return err
		}
		now := dbx.Now()
		s.CreatedAt, s.UpdatedAt = now, now
		return insertScan(tx, s)
	})
}

func (r *shadowAgentRepository) ListScans(
	ctx context.Context, orgID string, limit, offset int,
) ([]models.ShadowScan, int64, error) {
	db := r.db.WithContext(ctx)
	var total int64
	if err := db.Model(&models.ShadowScan{}).Where("org_id = ?", orgID).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var out []models.ShadowScan
	// The id breaks ties so pages do not overlap.
	if err := db.Where("org_id = ?", orgID).Order("created_at DESC, id DESC").
		Limit(limit).Offset(offset).Find(&out).Error; err != nil {
		return nil, 0, err
	}
	if err := loadScanConnections(db, out); err != nil {
		return nil, 0, err
	}
	return out, total, nil
}

func (r *shadowAgentRepository) GetScan(ctx context.Context, orgID string, id uuid.UUID) (*models.ShadowScan, error) {
	return getScan(r.db.WithContext(ctx), orgID, id)
}

// activeStatuses are the statuses of a scan that has not finished.
var activeStatuses = []string{models.ShadowScanPending, models.ShadowScanQueued, models.ShadowScanRunning}

// deleteScans deletes the org's scans ids, which are locked and finished.
// last_scan_id, a signal's scan_id and a scan's findings have no foreign key
// that follows the scan (SQL Server refuses a second cascade path), so they
// are cleared here, and nothing points at a deleted scan.
func deleteScans(tx *gorm.DB, orgID string, ids []uuid.UUID) (int64, error) {
	var deleted int64
	for _, chunk := range dbx.Chunks(ids) {
		if err := tx.Table(models.TableFindings).Where("org_id = ? AND last_scan_id IN ?", orgID, chunk).
			Update("last_scan_id", nil).Error; err != nil {
			return 0, fmt.Errorf("clearing last scan of findings: %w", err)
		}
		if err := tx.Table(models.TableFindingSignals).Where("org_id = ? AND scan_id IN ?", orgID, chunk).
			Update("scan_id", nil).Error; err != nil {
			return 0, fmt.Errorf("clearing scan of signals: %w", err)
		}
		if err := tx.Where("org_id = ? AND scan_id IN ?", orgID, chunk).
			Delete(&models.ShadowScanFinding{}).Error; err != nil {
			return 0, fmt.Errorf("deleting the scans' findings: %w", err)
		}
		// Its connections list goes with the scan (ON DELETE CASCADE).
		res := tx.Where("org_id = ? AND id IN ?", orgID, chunk).Delete(&models.ShadowScan{})
		if res.Error != nil {
			return 0, fmt.Errorf("deleting scans: %w", res.Error)
		}
		deleted += res.RowsAffected
	}
	return deleted, nil
}

func (r *shadowAgentRepository) DeleteFinishedScans(ctx context.Context, orgID string) (int64, error) {
	var deleted int64
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Lock the finished scans first, as DeleteScan does, so the two never
		// wait on each other's findings.
		finished := "org_id = ? AND status NOT IN ?"
		if _, err := dbx.LockRows(tx, models.TableScans, "updated_at", finished, orgID, activeStatuses); err != nil {
			return fmt.Errorf("locking the finished scans: %w", err)
		}
		var ids []uuid.UUID
		if err := tx.Model(&models.ShadowScan{}).Where(finished, orgID, activeStatuses).
			Order("id").Pluck("id", &ids).Error; err != nil {
			return fmt.Errorf("listing the finished scans: %w", err)
		}
		n, err := deleteScans(tx, orgID, ids)
		deleted = n
		return err
	})
	return deleted, err
}

func (r *shadowAgentRepository) DeleteScan(ctx context.Context, orgID string, id uuid.UUID) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// The row lock orders the delete with a worker or publish that
		// changes the scan's status.
		if err := dbx.LockRow(tx, models.TableScans, "updated_at", "org_id = ? AND id = ?", orgID, id); err != nil {
			return err
		}
		var status string
		if err := tx.Model(&models.ShadowScan{}).Select("status").
			Where("org_id = ? AND id = ?", orgID, id).Scan(&status).Error; err != nil {
			return fmt.Errorf("reading the scan's status: %w", err)
		}
		switch status {
		case models.ShadowScanPending, models.ShadowScanQueued, models.ShadowScanRunning:
			return models.ErrShadowScanActive
		}
		_, err := deleteScans(tx, orgID, []uuid.UUID{id})
		return err
	})
}

func (r *shadowAgentRepository) LatestScan(ctx context.Context, orgID string) (*models.ShadowScan, error) {
	db := r.db.WithContext(ctx)
	var scans []models.ShadowScan
	if err := db.Where("org_id = ? AND status <> ? AND inventory_upload = ?", orgID, models.ShadowScanPending, false).
		Order("created_at DESC, id DESC").Limit(1).Find(&scans).Error; err != nil {
		return nil, err
	}
	if len(scans) == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	if err := loadScanConnections(db, scans); err != nil {
		return nil, err
	}
	return &scans[0], nil
}

func (r *shadowAgentRepository) ClaimDueScans(
	ctx context.Context, now time.Time, lease time.Duration, limit int,
) ([]models.ShadowScan, error) {
	db := r.db.WithContext(ctx)
	// Queued scans have no lease; a running scan's lease runs out when its
	// worker died. ClaimRows takes only rows whose lease is free or expired,
	// each for one caller.
	claimed, err := dbx.ClaimRows(ctx, db, dbx.Claim{
		Table: models.TableScans,
		Key:   []string{"id"},
		Due: func(q *gorm.DB) *gorm.DB {
			return q.Where("status IN ?", []string{models.ShadowScanQueued, models.ShadowScanRunning}).
				Order("created_at, id")
		},
		Limit: limit,
		Now:   now,
		Lease: lease,
	})
	if err != nil {
		return nil, err
	}
	if len(claimed.Keys) == 0 {
		return nil, nil
	}
	// The claim starts a new attempt. A cancel that committed after the
	// claim left the scan failed, so the status is checked again.
	if err := db.Table(models.TableScans).
		Where("claimed_by = ? AND status IN ?", claimed.Token, []string{models.ShadowScanQueued, models.ShadowScanRunning}).
		Updates(map[string]any{
			"status":     models.ShadowScanRunning,
			"attempts":   gorm.Expr("attempts + 1"),
			"started_at": gorm.Expr("COALESCE(started_at, ?)", now),
			"updated_at": now,
		}).Error; err != nil {
		return nil, fmt.Errorf("starting the claimed scans: %w", err)
	}
	var out []models.ShadowScan
	if err := db.Where("claimed_by = ? AND status = ?", claimed.Token, models.ShadowScanRunning).
		Order("created_at, id").Find(&out).Error; err != nil {
		return nil, fmt.Errorf("reading the claimed scans: %w", err)
	}
	if err := loadScanConnections(db, out); err != nil {
		return nil, err
	}
	return out, nil
}

func (r *shadowAgentRepository) CancelPendingScan(
	ctx context.Context, orgID string, id uuid.UUID, now time.Time,
) (bool, error) {
	cancelled := false
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		reason := models.ShadowScanEndCancelled
		n, err := failPendingScans(tx, orgID, []uuid.UUID{id}, now, models.ShadowScanCancelledMessage, &reason)
		cancelled = n > 0
		return err
	})
	return cancelled, err
}

// pendingScansOfConnection returns the org's pending scans that cover the
// connection, other than scan except (empty for none) and, unless
// createdBefore is zero, created before it.
func pendingScansOfConnection(
	tx *gorm.DB, orgID string, connID uuid.UUID, except string, createdBefore time.Time,
) ([]uuid.UUID, error) {
	q := tx.Table(models.TableScans+" s").
		Joins("JOIN "+models.TableScanConnections+" sc ON sc.scan_id = s.id").
		Where("s.org_id = ? AND sc.connection_id = ? AND s.status = ?", orgID, connID, models.ShadowScanPending)
	if except != "" {
		q = q.Where("s.id <> ?", except)
	}
	if !createdBefore.IsZero() {
		q = q.Where("s.created_at < ?", createdBefore)
	}
	var ids []uuid.UUID
	if err := q.Order("s.id").Pluck("s.id", &ids).Error; err != nil {
		return nil, fmt.Errorf("listing the connection's pending scans: %w", err)
	}
	return ids, nil
}

// connectionsByID reads the org's connections among ids.
func connectionsByID(tx *gorm.DB, orgID string, ids []string) (map[string]models.ShadowConnection, error) {
	out := make(map[string]models.ShadowConnection, len(ids))
	for _, chunk := range dbx.Chunks(ids) {
		var conns []models.ShadowConnection
		if err := tx.Where("org_id = ? AND id IN ?", orgID, chunk).Find(&conns).Error; err != nil {
			return nil, fmt.Errorf("reading the scan's connections: %w", err)
		}
		for _, c := range conns {
			out[c.ID.String()] = c
		}
	}
	return out, nil
}

// failPendingScans fails the org's scans ids that are still pending: each
// connection of a scan gets a failed result with message and no agents, and
// the scan's end_reason is endReason (nil for none). It returns how many
// scans it failed.
func failPendingScans(
	tx *gorm.DB, orgID string, ids []uuid.UUID, now time.Time, message string, endReason *string,
) (int64, error) {
	var failed int64
	for _, id := range ids {
		scan, err := getScan(tx, orgID, id)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			continue
		}
		if err != nil {
			return failed, err
		}
		if scan.Status != models.ShadowScanPending {
			continue
		}
		conns, err := connectionsByID(tx, orgID, scan.ConnectionIDs)
		if err != nil {
			return failed, err
		}
		results := make([]models.ShadowScanConnectionResult, 0, len(scan.ConnectionIDs))
		for _, connID := range scan.ConnectionIDs {
			c := conns[connID]
			results = append(results, models.ShadowScanConnectionResult{
				ConnectionID: connID, ConnectionName: c.Name, Provider: c.Provider,
				Outcome: models.ShadowScanFailed, Message: message, Calls: []models.ShadowScanCallResult{},
			})
		}
		res := tx.Table(models.TableScans).
			Where("org_id = ? AND id = ? AND status = ?", orgID, id, models.ShadowScanPending).
			Updates(map[string]any{
				"status":      models.ShadowScanFailed,
				"finished_at": now,
				"updated_at":  now,
				"results":     dbx.JSON(results),
				"end_reason":  endReason,
			})
		if res.Error != nil {
			return failed, res.Error
		}
		failed += res.RowsAffected
	}
	return failed, nil
}

func (r *shadowAgentRepository) CancelActiveScan(
	ctx context.Context, orgID string, id uuid.UUID, now time.Time,
) (bool, error) {
	cancelled := false
	active := []string{models.ShadowScanQueued, models.ShadowScanRunning}
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// The row lock orders the cancel with the worker's claim, progress
		// and finish, which all change only a queued or running scan.
		err := dbx.LockRow(tx, models.TableScans, "updated_at", "org_id = ? AND id = ? AND status IN ?", orgID, id, active)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("locking the scan: %w", err)
		}
		scan, err := getScan(tx, orgID, id)
		if err != nil {
			return err
		}
		connByID, err := connectionsByID(tx, orgID, scan.ConnectionIDs)
		if err != nil {
			return err
		}
		conns := make([]models.ShadowConnection, 0, len(connByID))
		for _, c := range connByID {
			conns = append(conns, c)
		}
		results, unfinished := FailUnfinishedScanResults(scan, conns, models.ShadowConnectionCancelledMessage)
		if scan.Status == models.ShadowScanRunning && unfinished == 0 {
			// Every connection has finished: the worker records the scan.
			return nil
		}
		res := tx.Table(models.TableScans).
			Where("org_id = ? AND id = ? AND status IN ?", orgID, id, active).
			Updates(map[string]any{
				"status":         models.ShadowScanFailed,
				"results":        dbx.JSON(results),
				"findings_count": ShadowResultsFindingsCount(results),
				"finished_at":    now,
				"claimed_until":  nil,
				"updated_at":     now,
			})
		if res.Error != nil {
			return fmt.Errorf("cancelling the scan: %w", res.Error)
		}
		cancelled = res.RowsAffected > 0
		if !cancelled {
			return nil
		}
		return endActiveScan(tx, orgID, id)
	})
	return cancelled, err
}

// endActiveScan frees the org's active scan slot held by scan id, so the
// org can start another scan.
func endActiveScan(tx *gorm.DB, orgID string, id uuid.UUID) error {
	if err := tx.Where("org_id = ? AND scan_id = ?", orgID, id).Delete(&models.ShadowActiveScan{}).Error; err != nil {
		return fmt.Errorf("freeing the active scan: %w", err)
	}
	return nil
}

// ShadowResultsFindingsCount is the number of agents the connections of
// results found.
func ShadowResultsFindingsCount(results []models.ShadowScanConnectionResult) int {
	n := 0
	for _, r := range results {
		n += r.FindingsCount
	}
	return n
}

// FailUnfinishedScanResults returns the results of a scan that stopped
// before it finished (cancelled, or given up): one per connection, in order,
// and how many connections had not finished. A connection that finished
// keeps its result; one still queued or running fails with message and
// keeps the calls it made so far. conns fill in the name and platform of a
// connection that has none yet.
func FailUnfinishedScanResults(
	scan *models.ShadowScan, conns []models.ShadowConnection, message string,
) ([]models.ShadowScanConnectionResult, int) {
	byID := make(map[string]models.ShadowScanConnectionResult, len(scan.Results))
	for _, r := range scan.Results {
		byID[r.ConnectionID] = r
	}
	connByID := make(map[string]models.ShadowConnection, len(conns))
	for _, c := range conns {
		connByID[c.ID.String()] = c
	}
	out := make([]models.ShadowScanConnectionResult, 0, len(scan.ConnectionIDs))
	unfinished := 0
	for _, id := range scan.ConnectionIDs {
		r, ok := byID[id]
		if ok && r.Outcome != models.ShadowConnectionQueued && r.Outcome != models.ShadowConnectionRunning {
			out = append(out, r)
			continue
		}
		unfinished++
		r.ConnectionID = id
		if c, found := connByID[id]; found {
			if r.ConnectionName == "" {
				r.ConnectionName = c.Name
			}
			if r.Provider == "" {
				r.Provider = c.Provider
			}
		}
		r.Outcome, r.Message, r.FindingsCount, r.FinishedAt = models.ShadowScanFailed, message, 0, nil
		if r.Calls == nil {
			r.Calls = []models.ShadowScanCallResult{}
		}
		out = append(out, r)
	}
	return out, unfinished
}

func (r *shadowAgentRepository) RenewScanLease(
	ctx context.Context, id uuid.UUID, attempt int, until time.Time,
) (bool, error) {
	res := r.db.WithContext(ctx).Table(models.TableScans).
		Where("id = ? AND status = ? AND attempts = ?", id, models.ShadowScanRunning, attempt).
		Update("claimed_until", until)
	return res.RowsAffected > 0, res.Error
}

func (r *shadowAgentRepository) UpdateScanProgress(
	ctx context.Context, id uuid.UUID, attempt int, results []models.ShadowScanConnectionResult,
) (bool, error) {
	res := r.db.WithContext(ctx).Table(models.TableScans).
		Where("id = ? AND status = ? AND attempts = ?", id, models.ShadowScanRunning, attempt).
		Updates(map[string]any{"results": dbx.JSON(results), "updated_at": dbx.Now()})
	return res.RowsAffected > 0, res.Error
}

func (r *shadowAgentRepository) ScanRunning(ctx context.Context, id uuid.UUID, attempt int) (bool, error) {
	var n int64
	err := r.db.WithContext(ctx).Model(&models.ShadowScan{}).
		Where("id = ? AND status = ? AND attempts = ?", id, models.ShadowScanRunning, attempt).Count(&n).Error
	return n > 0, err
}

func (r *shadowAgentRepository) FinishScan(ctx context.Context, s *models.ShadowScan) (bool, error) {
	finished := false
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Table(models.TableScans).
			Where("org_id = ? AND id = ? AND status = ? AND attempts = ?", s.OrgID, s.ID, models.ShadowScanRunning, s.Attempts).
			Updates(map[string]any{
				"status":         s.Status,
				"results":        dbx.JSON(s.Results),
				"findings_count": s.FindingsCount,
				"finished_at":    s.FinishedAt,
				"claimed_until":  nil,
				"updated_at":     dbx.Now(),
			})
		if res.Error != nil {
			return res.Error
		}
		finished = res.RowsAffected > 0
		if !finished {
			return nil
		}
		return endActiveScan(tx, s.OrgID, s.ID)
	})
	return finished, err
}

// ---- scan results ----

func (r *shadowAgentRepository) ApplyConnectionResult(ctx context.Context, in ShadowConnectionApply) (int, error) {
	// An agent that cannot be prepared fails the write after the scan's
	// checks, so a scan that is no longer running still reports that.
	rows, prepErr := prepareShadowApply(&in)
	written := 0
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var scan *models.ShadowScan
		if in.Result != nil {
			// The row lock orders this with a cancel or a take-over: after
			// either nothing is written, and a cancel after this sees the
			// final result.
			err := dbx.LockRow(tx, models.TableScans, "updated_at", "org_id = ? AND id = ? AND status = ? AND attempts = ?",
				in.OrgID, in.ScanID, models.ShadowScanRunning, in.Attempt)
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return models.ErrShadowScanNotRunning
			}
			if err != nil {
				return fmt.Errorf("locking the scan: %w", err)
			}
			if scan, err = getScan(tx, in.OrgID, in.ScanID); err != nil {
				return err
			}
		}
		if prepErr != nil {
			return prepErr
		}
		n, err := applyConnectionResult(tx, in, rows)
		written = n
		if err != nil || in.Result == nil {
			return err
		}
		results := scanResultsWith(scan, in.ResultIndex, *in.Result, n)
		if err := tx.Table(models.TableScans).Where("org_id = ? AND id = ?", in.OrgID, in.ScanID).
			Updates(map[string]any{"results": dbx.JSON(results), "updated_at": dbx.Now()}).Error; err != nil {
			return fmt.Errorf("recording the connection's result: %w", err)
		}
		return nil
	})
	return written, err
}

// scanResultsWith returns scan's results, one per connection, with result
// (finding n agents) at index i. A connection with no stored result yet is
// queued.
func scanResultsWith(
	scan *models.ShadowScan, i int, result models.ShadowScanConnectionResult, n int,
) []models.ShadowScanConnectionResult {
	byID := make(map[string]models.ShadowScanConnectionResult, len(scan.Results))
	for _, r := range scan.Results {
		byID[r.ConnectionID] = r
	}
	out := make([]models.ShadowScanConnectionResult, len(scan.ConnectionIDs))
	for j, id := range scan.ConnectionIDs {
		r, ok := byID[id]
		if !ok {
			r = models.ShadowScanConnectionResult{
				ConnectionID: id, Outcome: models.ShadowConnectionQueued, Calls: []models.ShadowScanCallResult{},
			}
		}
		out[j] = r
	}
	if i >= 0 && i < len(out) {
		result.FindingsCount = n
		out[i] = result
	}
	return out
}

// shadowApplyRows is a connection's scan ready for applyConnectionResult:
// its agents deduplicated, so the transaction only writes.
type shadowApplyRows struct {
	// count is how many agents the scan found, duplicates included.
	count    int
	findings []shadowFindingRow
}

// shadowFindingRow is one agent to write. f and each signal point into the
// ShadowConnectionApply the row was prepared from, so a shift of its times
// after that (afterLatestSighting) is what gets written.
type shadowFindingRow struct {
	f       *models.ShadowFinding
	signals []*models.ShadowFindingSignal
}

// shadowFindingKey is a finding's identity within its connection.
type shadowFindingKey struct{ kind, externalID string }

// shadowAgentKey is an agent's identity across the org's connections.
type shadowAgentKey struct{ provider, kind, externalID string }

// prepareShadowApply readies in's agents for applyConnectionResult. An agent
// listed twice becomes one row with the later listing's fields and the
// evidence of both, and two pieces of an agent's evidence with the same code
// and source become the later one: what writing them one after another
// leaves. Optional text that is empty becomes NULL (schema rule 3).
func prepareShadowApply(in *ShadowConnectionApply) (shadowApplyRows, error) {
	rows := shadowApplyRows{count: len(in.Findings), findings: make([]shadowFindingRow, 0, len(in.Findings))}
	pos := make(map[shadowFindingKey]int, len(in.Findings))
	for i := range in.Findings {
		fi := &in.Findings[i]
		if fi.Finding.Kind == "" || fi.Finding.ExternalID == "" {
			return rows, fmt.Errorf("an agent of the scan has no kind or external ID")
		}
		fi.Finding.DisplayName = nilIfEmpty(fi.Finding.DisplayName)
		fi.Finding.Scope = nilIfEmpty(fi.Finding.Scope)
		fi.Finding.State = nilIfEmpty(fi.Finding.State)
		signals := make([]*models.ShadowFindingSignal, 0, len(fi.Signals))
		for j := range fi.Signals {
			signals = append(signals, &fi.Signals[j])
		}
		key := shadowFindingKey{kind: fi.Finding.Kind, externalID: fi.Finding.ExternalID}
		if k, ok := pos[key]; ok {
			r := &rows.findings[k]
			// The later listing's fields win, except what a second upsert
			// left alone: the provider, and a creation time it lacks.
			merged := fi.Finding
			merged.Provider = r.f.Provider
			if merged.ProviderCreatedAt == nil {
				merged.ProviderCreatedAt = r.f.ProviderCreatedAt
			}
			r.f = &merged
			r.signals = append(r.signals, signals...)
			continue
		}
		pos[key] = len(rows.findings)
		rows.findings = append(rows.findings, shadowFindingRow{f: &fi.Finding, signals: signals})
	}
	for k := range rows.findings {
		rows.findings[k].signals = lastShadowSignals(rows.findings[k].signals)
	}
	return rows, nil
}

// lastShadowSignals keeps the last of the signals with the same code and
// source.
func lastShadowSignals(signals []*models.ShadowFindingSignal) []*models.ShadowFindingSignal {
	type key struct{ code, source string }
	pos := make(map[key]int, len(signals))
	out := signals[:0:0]
	for _, s := range signals {
		k := key{code: s.Code, source: s.Source}
		if i, ok := pos[k]; ok {
			out[i] = s
			continue
		}
		pos[k] = len(out)
		out = append(out, s)
	}
	return out
}

// applyConnectionResult writes one connection's scan in tx, rows being in's
// agents from prepareShadowApply, and returns how many agents it wrote.
func applyConnectionResult(tx *gorm.DB, in ShadowConnectionApply, rows shadowApplyRows) (int, error) {
	ids := make(map[shadowFindingKey]uuid.UUID, len(rows.findings))
	for start := 0; start < len(rows.findings); start += dbx.MaxInList {
		chunk := rows.findings[start:min(start+dbx.MaxInList, len(rows.findings))]
		if err := writeShadowFindings(tx, in, chunk, ids); err != nil {
			return 0, err
		}
	}
	if err := writeShadowSignals(tx, in, rows, ids); err != nil {
		return 0, err
	}
	written := rows.count
	if !in.Complete {
		return written, nil
	}
	// Every listing succeeded: an agent this scan did not return is no
	// longer listed by the platform (or no longer in the connection's
	// scope), and evidence this scan did not see again is gone. Agents
	// of a scope the scan could not finish (a repository a source code
	// scan failed on) keep their presence and evidence.
	stale := func(q *gorm.DB) *gorm.DB {
		q = q.Where("org_id = ? AND connection_id = ? AND present = ?", in.OrgID, in.ConnectionID, true)
		return skipUnfinishedScopes(q, in.UnfinishedScopes)
	}
	if err := stale(tx.Table(models.TableFindings)).Where("last_seen_at < ?", in.ScanStartedAt).
		Updates(map[string]any{"present": false, "updated_at": dbx.Now()}).Error; err != nil {
		return 0, fmt.Errorf("marking agents no longer listed: %w", err)
	}
	present := stale(tx.Model(&models.ShadowFinding{}).Select("id"))
	if err := tx.Where("org_id = ? AND source <> ? AND detected_at < ? AND finding_id IN (?)",
		in.OrgID, ShadowCorrelationSource, in.ScanStartedAt, present).
		Delete(&models.ShadowFindingSignal{}).Error; err != nil {
		return 0, fmt.Errorf("removing evidence no longer seen: %w", err)
	}
	return written, nil
}

// skipUnfinishedScopes leaves out of q the findings of the scopes a scan
// could not finish. A finding with no scope is never left out.
func skipUnfinishedScopes(q *gorm.DB, scopes []string) *gorm.DB {
	if len(scopes) == 0 {
		return q
	}
	chunks := dbx.Chunks(scopes)
	conds := make([]string, len(chunks))
	args := make([]any, len(chunks))
	for i, chunk := range chunks {
		conds[i] = "scope NOT IN ?"
		args[i] = chunk
	}
	return q.Where("(scope IS NULL OR ("+strings.Join(conds, " AND ")+"))", args...)
}

// writeShadowFindings writes chunk, at most dbx.MaxInList agents of one
// connection's scan with distinct (kind, external ID): an agent the
// connection found before is updated, a new one inserted. It links them to
// the scan, and adds their IDs to ids.
func writeShadowFindings(
	tx *gorm.DB, in ShadowConnectionApply, chunk []shadowFindingRow, ids map[shadowFindingKey]uuid.UUID,
) error {
	externalIDs := make([]string, 0, len(chunk))
	for _, r := range chunk {
		externalIDs = append(externalIDs, r.f.ExternalID)
	}
	var existing []models.ShadowFinding
	if err := tx.Select("id", "kind", "external_id").
		Where("org_id = ? AND connection_id = ? AND external_id IN ?", in.OrgID, in.ConnectionID, externalIDs).
		Find(&existing).Error; err != nil {
		return fmt.Errorf("reading the connection's findings: %w", err)
	}
	found := make(map[shadowFindingKey]uuid.UUID, len(existing))
	for _, f := range existing {
		found[shadowFindingKey{kind: f.Kind, externalID: f.ExternalID}] = f.ID
	}
	links, err := shadowAgentOnboardings(tx, in.OrgID, externalIDs)
	if err != nil {
		return fmt.Errorf("reading the agents' onboarding: %w", err)
	}
	seenAt := in.ScanStartedAt
	var scanID *uuid.UUID
	if in.ScanID != uuid.Nil {
		scanID = &in.ScanID
	}
	now := dbx.Now()
	var inserts []models.ShadowFinding
	for _, r := range chunk {
		f := r.f
		key := shadowFindingKey{kind: f.Kind, externalID: f.ExternalID}
		if id, ok := found[key]; ok {
			// A finding keeps its own onboarding link and first sighting.
			updates := map[string]any{
				"display_name": f.DisplayName,
				"scope":        f.Scope,
				"state":        f.State,
				"owner_hint":   dbx.JSON(f.OwnerHint),
				"attributes":   dbx.JSON(nonNilMap(f.Attributes)),
				"last_seen_at": seenAt,
				"last_scan_id": scanID,
				"present":      true,
				"updated_at":   now,
			}
			if f.ProviderCreatedAt != nil {
				updates["provider_created_at"] = f.ProviderCreatedAt
			}
			if err := tx.Table(models.TableFindings).Where("id = ?", id).Updates(updates).Error; err != nil {
				return fmt.Errorf("writing findings: %w", err)
			}
			ids[key] = id
			continue
		}
		row := models.ShadowFinding{
			ID: newID(), OrgID: in.OrgID, ConnectionID: in.ConnectionID,
			Provider: f.Provider, Kind: f.Kind, ExternalID: f.ExternalID,
			DisplayName: f.DisplayName, Scope: f.Scope, State: f.State,
			OwnerHint: f.OwnerHint, Attributes: nonNilMap(f.Attributes), Related: []models.ShadowFindingRelation{},
			ProviderCreatedAt: f.ProviderCreatedAt, FirstSeenAt: seenAt, LastSeenAt: seenAt, LastScanID: scanID,
			Present: true, CreatedAt: now, UpdatedAt: now,
		}
		// A new finding of an agent another connection onboarded starts
		// onboarded too, so the agent stays out of the unmanaged list.
		if link, ok := links[shadowAgentKey{provider: f.Provider, kind: f.Kind, externalID: f.ExternalID}]; ok {
			row.LinkedAgentID, row.OnboardedAt, row.OnboardedBy = link.LinkedAgentID, link.OnboardedAt, link.OnboardedBy
		}
		inserts = append(inserts, row)
		ids[key] = row.ID
	}
	if len(inserts) > 0 {
		if err := tx.CreateInBatches(&inserts, findingInsertBatch).Error; err != nil {
			return fmt.Errorf("writing findings: %w", err)
		}
	}
	if scanID == nil {
		return nil
	}
	return linkScanFindings(tx, in.OrgID, in.ScanID, chunk, ids)
}

// linkScanFindings records that scan found the findings of chunk, once.
func linkScanFindings(
	tx *gorm.DB, orgID string, scanID uuid.UUID, chunk []shadowFindingRow, ids map[shadowFindingKey]uuid.UUID,
) error {
	findingIDs := make([]uuid.UUID, 0, len(chunk))
	for _, r := range chunk {
		findingIDs = append(findingIDs, ids[shadowFindingKey{kind: r.f.Kind, externalID: r.f.ExternalID}])
	}
	var linked []uuid.UUID
	if err := tx.Model(&models.ShadowScanFinding{}).Where("scan_id = ? AND finding_id IN ?", scanID, findingIDs).
		Pluck("finding_id", &linked).Error; err != nil {
		return fmt.Errorf("reading the scan's findings: %w", err)
	}
	have := make(map[uuid.UUID]bool, len(linked))
	for _, id := range linked {
		have[id] = true
	}
	var links []models.ShadowScanFinding
	for _, id := range findingIDs {
		if !have[id] {
			have[id] = true
			links = append(links, models.ShadowScanFinding{OrgID: orgID, ScanID: scanID, FindingID: id})
		}
	}
	if len(links) == 0 {
		return nil
	}
	if err := tx.CreateInBatches(&links, scanFindingInsertBatch).Error; err != nil {
		return fmt.Errorf("recording the scan's findings: %w", err)
	}
	return nil
}

// writeShadowSignals writes the evidence of rows: a piece of evidence the
// finding already has (same code and source) is updated, a new one inserted.
func writeShadowSignals(tx *gorm.DB, in ShadowConnectionApply, rows shadowApplyRows, ids map[shadowFindingKey]uuid.UUID) error {
	type signalKey struct {
		findingID    uuid.UUID
		code, source string
	}
	findingIDs := make([]uuid.UUID, 0, len(rows.findings))
	for _, r := range rows.findings {
		if len(r.signals) > 0 {
			findingIDs = append(findingIDs, ids[shadowFindingKey{kind: r.f.Kind, externalID: r.f.ExternalID}])
		}
	}
	found := map[signalKey]uuid.UUID{}
	for _, chunk := range dbx.Chunks(findingIDs) {
		var existing []models.ShadowFindingSignal
		if err := tx.Select("id", "finding_id", "code", "source").Where("finding_id IN ?", chunk).
			Find(&existing).Error; err != nil {
			return fmt.Errorf("reading evidence: %w", err)
		}
		for _, s := range existing {
			found[signalKey{findingID: s.FindingID, code: s.Code, source: s.Source}] = s.ID
		}
	}
	var scanID *uuid.UUID
	if in.ScanID != uuid.Nil {
		scanID = &in.ScanID
	}
	var inserts []models.ShadowFindingSignal
	for _, r := range rows.findings {
		findingID := ids[shadowFindingKey{kind: r.f.Kind, externalID: r.f.ExternalID}]
		for _, s := range r.signals {
			key := signalKey{findingID: findingID, code: s.Code, source: s.Source}
			if id, ok := found[key]; ok {
				if err := tx.Table(models.TableFindingSignals).Where("id = ?", id).Updates(map[string]any{
					"observed":    dbx.JSON(nonNilMap(s.Observed)),
					"scan_id":     scanID,
					"detected_at": s.DetectedAt,
				}).Error; err != nil {
					return fmt.Errorf("writing evidence: %w", err)
				}
				continue
			}
			inserts = append(inserts, models.ShadowFindingSignal{
				ID: newID(), OrgID: in.OrgID, FindingID: findingID, Code: s.Code, Source: s.Source,
				Observed: nonNilMap(s.Observed), ScanID: scanID, DetectedAt: s.DetectedAt,
			})
		}
	}
	if len(inserts) == 0 {
		return nil
	}
	if err := tx.CreateInBatches(&inserts, signalInsertBatch).Error; err != nil {
		return fmt.Errorf("writing evidence: %w", err)
	}
	return nil
}

// shadowAgentOnboardings returns, for each onboarded agent with one of
// externalIDs, the onboarding link a new finding of it starts with: the
// link the same agent already has through another connection (the earliest
// onboarding), so an onboarded agent stays onboarded when another connection
// finds it. A finding that exists already keeps its own link.
func shadowAgentOnboardings(
	tx *gorm.DB, orgID string, externalIDs []string,
) (map[shadowAgentKey]models.ShadowFinding, error) {
	var found []models.ShadowFinding
	if err := tx.Select("provider", "kind", "external_id", "linked_agent_id", "onboarded_at", "onboarded_by").
		Where("org_id = ? AND linked_agent_id IS NOT NULL AND external_id IN ?", orgID, externalIDs).
		Order("onboarded_at, id").Find(&found).Error; err != nil {
		return nil, err
	}
	links := make(map[shadowAgentKey]models.ShadowFinding, len(found))
	for _, f := range found {
		key := shadowAgentKey{provider: f.Provider, kind: f.Kind, externalID: f.ExternalID}
		if _, ok := links[key]; !ok {
			links[key] = f
		}
	}
	return links, nil
}

// newerScanFinished reports whether a scan of the connection created after
// createdAfter, other than except (empty for none), has finished with
// results: one that ended with none (expired, cancelled or superseded) does
// not count. publishedOnly keeps only the scans that a publish finishes.
func newerScanFinished(
	tx *gorm.DB, orgID string, connID uuid.UUID, except string, createdAfter time.Time, publishedOnly bool,
) (bool, error) {
	q := tx.Table(models.TableScans+" s").
		Joins("JOIN "+models.TableScanConnections+" sc ON sc.scan_id = s.id").
		Where("s.org_id = ? AND sc.connection_id = ? AND s.created_at > ? AND s.finished_at IS NOT NULL AND s.end_reason IS NULL",
			orgID, connID, createdAfter)
	if except != "" {
		q = q.Where("s.id <> ?", except)
	}
	if publishedOnly {
		q = q.Where("s.status IN ?", []string{models.ShadowScanSucceeded, models.ShadowScanPartial, models.ShadowScanFailed})
	}
	var n int64
	if err := q.Count(&n).Error; err != nil {
		return false, fmt.Errorf("checking for a newer scan: %w", err)
	}
	return n > 0, nil
}

func (r *shadowAgentRepository) PublishScanResults(ctx context.Context, in ShadowScanPublish) (int, error) {
	// Everything that needs no database is done before the locks are taken.
	ap := in.Apply
	rows, prepErr := prepareShadowApply(&ap)
	result := in.Result
	result.FindingsCount = rows.count
	written := 0
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// The connection first: publishes of one connection queue here, so
		// the newer-scan check below sees every publish committed before.
		err := dbx.LockRow(tx, models.TableConnections, "updated_at", "org_id = ? AND id = ?", ap.OrgID, ap.ConnectionID)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			// A delete of the connection that committed while this publish
			// waited failed the scan: say so, as a later publish would.
			scan, err := getScan(tx, ap.OrgID, ap.ScanID)
			if err == nil {
				if err := ShadowScanNotPendingError(scan); err != nil {
					return err
				}
			}
			return gorm.ErrRecordNotFound
		}
		if err != nil {
			return fmt.Errorf("locking the connection: %w", err)
		}
		if err := dbx.LockRow(tx, models.TableScans, "updated_at", "org_id = ? AND id = ?", ap.OrgID, ap.ScanID); err != nil {
			return err
		}
		scan, err := getScan(tx, ap.OrgID, ap.ScanID)
		if err != nil {
			return err
		}
		if err := ShadowScanNotPendingError(scan); err != nil {
			return err
		}
		if !in.TokenExpiredCreatedBy.IsZero() && !scan.CreatedAt.After(in.TokenExpiredCreatedBy) {
			return models.ErrShadowScanTokenExpired
		}
		// A newer scan that expired, was cancelled or was superseded
		// published nothing, so it does not stop this one.
		newer, err := newerScanFinished(tx, ap.OrgID, ap.ConnectionID, ap.ScanID.String(), scan.CreatedAt, true)
		if err != nil {
			return err
		}
		if newer {
			return models.ErrShadowScanSuperseded
		}
		// This scan is now the newer scan that refuses the publish of every
		// older pending scan of the connection (the check above), so those
		// end here instead of waiting for results forever. Scans are locked
		// before agents, as the scan deletes do.
		older, err := pendingScansOfConnection(tx, ap.OrgID, ap.ConnectionID, ap.ScanID.String(), scan.CreatedAt)
		if err != nil {
			return err
		}
		superseded := models.ShadowScanEndSuperseded
		if _, err := failPendingScans(tx, ap.OrgID, older, in.FinishedAt, models.ShadowScanSupersededMessage, &superseded); err != nil {
			return fmt.Errorf("failing the older pending scans: %w", err)
		}
		if prepErr != nil {
			return prepErr
		}
		n, err := applyConnectionResult(tx, ap, rows)
		if err != nil {
			return err
		}
		written = n
		return tx.Table(models.TableScans).Where("org_id = ? AND id = ?", ap.OrgID, ap.ScanID).
			Updates(map[string]any{
				"status":              in.Status,
				"results":             dbx.JSON([]models.ShadowScanConnectionResult{result}),
				"findings_count":      n,
				"started_at":          gorm.Expr("COALESCE(started_at, created_at)"),
				"finished_at":         in.FinishedAt,
				"claimed_until":       nil,
				"updated_at":          dbx.Now(),
				"publish_body_sha256": in.BodySHA256,
			}).Error
	})
	return written, err
}

// afterLatestSighting moves an upload's times just after the latest time
// an agent of its connection was seen. An upload marks as gone the agents
// last seen before it started, so an upload saved in the same microsecond as
// the one before it would leave that upload's agents present.
func afterLatestSighting(tx *gorm.DB, scan *models.ShadowScan, in *ShadowConnectionApply) error {
	var latest []models.ShadowFinding
	if err := tx.Select("last_seen_at").Where("org_id = ? AND connection_id = ?", in.OrgID, in.ConnectionID).
		Order("last_seen_at DESC").Limit(1).Find(&latest).Error; err != nil {
		return fmt.Errorf("reading the latest sighting: %w", err)
	}
	if len(latest) == 0 || in.ScanStartedAt.After(latest[0].LastSeenAt) {
		return nil
	}
	shift := latest[0].LastSeenAt.Sub(in.ScanStartedAt) + time.Microsecond
	moved := func(t *time.Time) *time.Time {
		if t == nil {
			return nil
		}
		m := t.Add(shift)
		return &m
	}
	in.ScanStartedAt = in.ScanStartedAt.Add(shift)
	// Its evidence too, or the removal of evidence detected before the
	// upload started would take it.
	for i := range in.Findings {
		for j := range in.Findings[i].Signals {
			in.Findings[i].Signals[j].DetectedAt = in.Findings[i].Signals[j].DetectedAt.Add(shift)
		}
	}
	scan.CreatedAt = scan.CreatedAt.Add(shift)
	scan.UpdatedAt = scan.UpdatedAt.Add(shift)
	scan.StartedAt, scan.FinishedAt = moved(scan.StartedAt), moved(scan.FinishedAt)
	for i := range scan.Results {
		scan.Results[i].StartedAt = moved(scan.Results[i].StartedAt)
		scan.Results[i].FinishedAt = moved(scan.Results[i].FinishedAt)
	}
	return nil
}

func (r *shadowAgentRepository) SaveUploadedScan(
	ctx context.Context, scan *models.ShadowScan, in ShadowConnectionApply,
) (int, error) {
	// Everything that needs no database is done before the locks are taken.
	// afterLatestSighting shifts times only, which rows reads when written.
	rows, prepErr := prepareShadowApply(&in)
	written := 0
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// The connection first: uploads of one connection queue here, so the
		// newer-scan check below sees every upload committed before.
		if err := dbx.LockRow(tx, models.TableConnections, "updated_at", "org_id = ? AND id = ?", in.OrgID, in.ConnectionID); err != nil {
			return err
		}
		// As for a publish, a newer scan that expired, was cancelled or was
		// superseded saved nothing, so it does not stop this one.
		newer, err := newerScanFinished(tx, in.OrgID, in.ConnectionID, "", scan.CreatedAt, false)
		if err != nil {
			return err
		}
		if newer {
			return models.ErrShadowScanSuperseded
		}
		if err := afterLatestSighting(tx, scan, &in); err != nil {
			return err
		}
		if scan.UpdatedAt.IsZero() {
			scan.UpdatedAt = scan.CreatedAt
		}
		if err := insertScan(tx, scan); err != nil {
			return fmt.Errorf("recording the scan: %w", err)
		}
		if prepErr != nil {
			return prepErr
		}
		n, err := applyConnectionResult(tx, in, rows)
		if err != nil {
			return err
		}
		written = n
		for i := range scan.Results {
			if scan.Results[i].ConnectionID == in.ConnectionID.String() {
				scan.Results[i].FindingsCount = n
			}
		}
		scan.FindingsCount = n
		if err := tx.Table(models.TableScans).Where("org_id = ? AND id = ?", scan.OrgID, scan.ID).
			Updates(map[string]any{"results": dbx.JSON(scan.Results), "findings_count": n}).Error; err != nil {
			return fmt.Errorf("recording the scan's counts: %w", err)
		}
		uploadedAt := scan.CreatedAt
		if scan.FinishedAt != nil {
			uploadedAt = *scan.FinishedAt
		}
		if err := tx.Table(models.TableConnections).Where("org_id = ? AND id = ?", in.OrgID, in.ConnectionID).
			Update("last_upload_at", uploadedAt).Error; err != nil {
			return fmt.Errorf("recording the upload time: %w", err)
		}
		return nil
	})
	return written, err
}

// ShadowScanPublished reports whether s is a source code scan that finished
// with published or uploaded results: it is not pending, and it did not end
// without results (expired, cancelled, superseded, or its connection was
// deleted).
func ShadowScanPublished(s *models.ShadowScan) bool {
	if s.Status == models.ShadowScanPending {
		return false
	}
	for _, r := range s.Results {
		if models.ShadowScanEndedWithoutResults(r.Message) {
			return false
		}
	}
	return true
}

// ShadowScanNotPendingError returns nil for a pending scan,
// models.ErrShadowScanSuperseded for one a newer scan superseded, and
// otherwise models.ErrShadowScanNotPending saying whether the scan was
// published already, cancelled, or expired waiting for its results.
func ShadowScanNotPendingError(s *models.ShadowScan) error {
	if s.Status == models.ShadowScanPending {
		return nil
	}
	for _, r := range s.Results {
		if r.Message == models.ShadowScanSupersededMessage {
			return models.ErrShadowScanSuperseded
		}
		if models.ShadowScanEndedWithoutResults(r.Message) {
			return fmt.Errorf("%w: %s", models.ErrShadowScanNotPending, r.Message)
		}
	}
	return fmt.Errorf("%w: already published", models.ErrShadowScanNotPending)
}

func (r *shadowAgentRepository) ListOrgFindings(ctx context.Context, orgID string) ([]models.ShadowFinding, error) {
	var out []models.ShadowFinding
	err := r.db.WithContext(ctx).Where("org_id = ? AND present = ?", orgID, true).Order("id").Find(&out).Error
	return out, err
}

func (r *shadowAgentRepository) ApplyCorrelation(
	ctx context.Context, orgID string, relations map[uuid.UUID][]models.ShadowFindingRelation,
	signals map[uuid.UUID][]models.ShadowFindingSignal,
) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("org_id = ? AND source = ?", orgID, ShadowCorrelationSource).
			Delete(&models.ShadowFindingSignal{}).Error; err != nil {
			return fmt.Errorf("clearing correlation evidence: %w", err)
		}
		var inserts []models.ShadowFindingSignal
		for findingID, list := range signals {
			byCode := map[string]int{}
			for i := range list {
				s := models.ShadowFindingSignal{
					ID: newID(), OrgID: orgID, FindingID: findingID, Code: list[i].Code, Source: ShadowCorrelationSource,
					Observed: nonNilMap(list[i].Observed), DetectedAt: list[i].DetectedAt,
				}
				// The later of two with the same code wins, as an upsert
				// would leave it.
				if k, ok := byCode[s.Code]; ok {
					inserts[k] = s
					continue
				}
				byCode[s.Code] = len(inserts)
				inserts = append(inserts, s)
			}
		}
		if len(inserts) > 0 {
			if err := tx.CreateInBatches(&inserts, signalInsertBatch).Error; err != nil {
				return fmt.Errorf("writing correlation evidence: %w", err)
			}
		}
		// Every finding's relations are replaced; a JSON column is not
		// filtered on (schema rule 1), so all of the org's findings are reset.
		if err := tx.Table(models.TableFindings).Where("org_id = ?", orgID).
			Update("related", dbx.JSON([]models.ShadowFindingRelation{})).Error; err != nil {
			return fmt.Errorf("clearing relations: %w", err)
		}
		for id, rels := range relations {
			for i := range rels {
				rels[i].Source = ShadowCorrelationSource
			}
			if err := tx.Table(models.TableFindings).Where("org_id = ? AND id = ?", orgID, id).
				Update("related", dbx.JSON(rels)).Error; err != nil {
				return fmt.Errorf("writing relations: %w", err)
			}
		}
		return nil
	})
}

// ---- agents ----

// findingsWithConnection selects the org's findings f with their
// connection's name (and its lower-case key, for ordering).
func findingsWithConnection(db *gorm.DB, orgID string) *gorm.DB {
	return db.Table(models.TableFindings+" f").
		Select("f.*, c.name AS connection_name, c.name_key AS connection_name_key").
		Joins("JOIN "+models.TableConnections+" c ON c.org_id = f.org_id AND c.id = f.connection_id").
		Where("f.org_id = ?", orgID)
}

func (r *shadowAgentRepository) ListFindings(
	ctx context.Context, orgID string, flt ShadowFindingFilter,
) ([]ShadowFindingRow, int, error) {
	db := r.db.WithContext(ctx)
	base := findingsWithConnection(db, orgID)
	if flt.ScanID != nil {
		base = base.Where("EXISTS (SELECT 1 FROM "+models.TableScanFindings+
			" sf WHERE sf.finding_id = f.id AND sf.scan_id = ?)", *flt.ScanID)
	} else {
		// The agents their platforms still list.
		base = base.Where("f.present = ?", true)
	}
	if flt.Provider != "" {
		base = base.Where("f.provider = ?", flt.Provider)
	}
	if flt.Onboarded != nil {
		if *flt.Onboarded {
			base = base.Where("f.linked_agent_id IS NOT NULL")
		} else {
			base = base.Where("f.linked_agent_id IS NULL")
		}
	}
	if flt.ConnectionID != nil {
		base = base.Where("f.connection_id = ?", *flt.ConnectionID)
	}
	if s := strings.TrimSpace(flt.Search); s != "" {
		like := dbx.LikePattern(strings.ToLower(s))
		base = base.Where("(LOWER(f.display_name) LIKE ? "+dbx.LikeEscape+" OR LOWER(f.external_id) LIKE ? "+
			dbx.LikeEscape+" OR LOWER(f.scope) LIKE ? "+dbx.LikeEscape+")", like, like, like)
	}
	// One row per agent: its finding in the connection that saw it last, so
	// the row's last_seen_at is the agent's latest sighting.
	ranked := db.Table("(?) b", base).Select("b.*, ROW_NUMBER() OVER (PARTITION BY b.provider, b.kind, b.external_id " +
		"ORDER BY b.present DESC, b.last_seen_at DESC, b.connection_name_key, b.id) AS rn")
	agents := func() *gorm.DB { return db.Table("(?) g", ranked).Where("g.rn = ?", 1) }

	var total int64
	if err := agents().Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []ShadowFindingRow
	// Most recently seen first; the name, provider, ID and row make the
	// order total for paging.
	if err := agents().Order("g.last_seen_at DESC, COALESCE(LOWER(g.display_name), ''), g.provider, g.external_id, g.id").
		Limit(flt.Limit).Offset(flt.Offset).Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	if err := r.fillFoundBy(db, orgID, rows); err != nil {
		return nil, 0, err
	}
	return rows, int(total), nil
}

func (r *shadowAgentRepository) GetFinding(ctx context.Context, orgID string, id uuid.UUID) (*ShadowFindingRow, error) {
	db := r.db.WithContext(ctx)
	var rows []ShadowFindingRow
	if err := findingsWithConnection(db, orgID).Where("f.id = ?", id).Limit(1).Find(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	if err := r.fillFoundBy(db, orgID, rows); err != nil {
		return nil, err
	}
	return &rows[0], nil
}

// fillFoundBy sets each row's FoundBy: every connection that found the same
// agent (same provider, kind and external ID), present or not, whatever the
// list's filters, ordered by connection name.
func (r *shadowAgentRepository) fillFoundBy(db *gorm.DB, orgID string, rows []ShadowFindingRow) error {
	type sameAgent struct {
		ID                uuid.UUID `gorm:"column:id"`
		Provider          string    `gorm:"column:provider"`
		Kind              string    `gorm:"column:kind"`
		ExternalID        string    `gorm:"column:external_id"`
		ConnectionID      uuid.UUID `gorm:"column:connection_id"`
		Present           bool      `gorm:"column:present"`
		ConnectionName    string    `gorm:"column:connection_name"`
		ConnectionNameKey string    `gorm:"column:connection_name_key"`
	}
	externalIDs := make([]string, 0, len(rows))
	for i := range rows {
		rows[i].FoundBy = []ShadowFindingSource{}
		externalIDs = append(externalIDs, rows[i].ExternalID)
	}
	byAgent := map[shadowAgentKey][]sameAgent{}
	for _, chunk := range dbx.Chunks(externalIDs) {
		var found []sameAgent
		if err := db.Table(models.TableFindings+" f").
			Select("f.id, f.provider, f.kind, f.external_id, f.connection_id, f.present, "+
				"c.name AS connection_name, c.name_key AS connection_name_key").
			Joins("JOIN "+models.TableConnections+" c ON c.org_id = f.org_id AND c.id = f.connection_id").
			Where("f.org_id = ? AND f.external_id IN ?", orgID, chunk).Scan(&found).Error; err != nil {
			return fmt.Errorf("reading the connections that found the agents: %w", err)
		}
		for _, f := range found {
			key := shadowAgentKey{provider: f.Provider, kind: f.Kind, externalID: f.ExternalID}
			byAgent[key] = append(byAgent[key], f)
		}
	}
	for i := range rows {
		same := byAgent[shadowAgentKey{provider: rows[i].Provider, kind: rows[i].Kind, externalID: rows[i].ExternalID}]
		sort.Slice(same, func(a, b int) bool {
			if same[a].ConnectionNameKey != same[b].ConnectionNameKey {
				return same[a].ConnectionNameKey < same[b].ConnectionNameKey
			}
			return same[a].ID.String() < same[b].ID.String()
		})
		for _, f := range same {
			rows[i].FoundBy = append(rows[i].FoundBy, ShadowFindingSource{
				FindingID: f.ID.String(), ConnectionID: f.ConnectionID.String(),
				ConnectionName: f.ConnectionName, Present: f.Present,
			})
		}
	}
	return nil
}

// agentOf reads the provider, kind and external ID of the org's finding id;
// gorm.ErrRecordNotFound when there is none.
func agentOf(db *gorm.DB, orgID string, id uuid.UUID) (shadowAgentKey, error) {
	var found []models.ShadowFinding
	if err := db.Select("provider", "kind", "external_id").Where("org_id = ? AND id = ?", orgID, id).
		Limit(1).Find(&found).Error; err != nil {
		return shadowAgentKey{}, err
	}
	if len(found) == 0 {
		return shadowAgentKey{}, gorm.ErrRecordNotFound
	}
	return shadowAgentKey{provider: found[0].Provider, kind: found[0].Kind, externalID: found[0].ExternalID}, nil
}

// sameAgentWhere selects the org's findings of agent: one per connection
// that found it.
const sameAgentWhere = "org_id = ? AND provider = ? AND kind = ? AND external_id = ?"

func sameAgentArgs(orgID string, agent shadowAgentKey) []any {
	return []any{orgID, agent.provider, agent.kind, agent.externalID}
}

// ListSignals returns the evidence of the agent a finding stands for, from
// every connection that found it: each code and source once, as last seen.
func (r *shadowAgentRepository) ListSignals(ctx context.Context, orgID string, findingID uuid.UUID) ([]models.ShadowFindingSignal, error) {
	db := r.db.WithContext(ctx)
	agent, err := agentOf(db, orgID, findingID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return []models.ShadowFindingSignal{}, nil
	}
	if err != nil {
		return nil, err
	}
	var all []models.ShadowFindingSignal
	if err := db.Table(models.TableFindingSignals+" s").Select("s.*").
		Joins("JOIN "+models.TableFindings+" g ON g.org_id = s.org_id AND g.id = s.finding_id").
		Where("g.org_id = ? AND g.provider = ? AND g.kind = ? AND g.external_id = ?", sameAgentArgs(orgID, agent)...).
		Order("s.code, s.source, s.detected_at DESC, s.id").Find(&all).Error; err != nil {
		return nil, err
	}
	out := make([]models.ShadowFindingSignal, 0, len(all))
	for i, s := range all {
		// all is ordered by code and source, latest first: keep the first of each.
		if i > 0 && all[i-1].Code == s.Code && all[i-1].Source == s.Source {
			continue
		}
		out = append(out, s)
	}
	return out, nil
}

func (r *shadowAgentRepository) OnboardFinding(
	ctx context.Context, orgID string, id, agentID uuid.UUID, by string, at time.Time, also TxStep,
) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// also runs first: it locks the agent being linked, so a delete of that
		// agent waits until the link is saved, and its hook then removes it.
		if err := also.run(tx); err != nil {
			return err
		}
		agent, err := agentOf(tx, orgID, id)
		if err != nil {
			return err
		}
		// Lock every connection's finding of the agent, then check and set
		// the link: only an agent that is not onboarded yet is onboarded.
		if _, err := dbx.LockRows(tx, models.TableFindings, "updated_at", sameAgentWhere, sameAgentArgs(orgID, agent)...); err != nil {
			return fmt.Errorf("locking the agent: %w", err)
		}
		var linked int64
		if err := tx.Model(&models.ShadowFinding{}).Where(sameAgentWhere, sameAgentArgs(orgID, agent)...).
			Where("linked_agent_id IS NOT NULL").Count(&linked).Error; err != nil {
			return err
		}
		if linked > 0 {
			return models.ErrShadowAlreadyOnboarded
		}
		return tx.Table(models.TableFindings).Where(sameAgentWhere, sameAgentArgs(orgID, agent)...).
			Updates(map[string]any{
				"linked_agent_id": agentID,
				"onboarded_at":    at,
				"onboarded_by":    nilIfEmpty(&by),
				"updated_at":      dbx.Now(),
			}).Error
	})
}

func (r *shadowAgentRepository) UnlinkAgent(ctx context.Context, tx *gorm.DB, orgID string, agentID uuid.UUID) (int64, error) {
	res := tx.WithContext(ctx).Table(models.TableFindings).
		Where("org_id = ? AND linked_agent_id = ?", orgID, agentID).
		Updates(map[string]any{
			"linked_agent_id": nil,
			"onboarded_at":    nil,
			"onboarded_by":    nil,
			"updated_at":      dbx.Now(),
		})
	return res.RowsAffected, res.Error
}

func (r *shadowAgentRepository) DeleteFinding(ctx context.Context, orgID string, id uuid.UUID) (bool, error) {
	deleted := false
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		agent, err := agentOf(tx, orgID, id)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		// Evidence and per-scan links go with their rows (ON DELETE CASCADE).
		res := tx.Where(sameAgentWhere, sameAgentArgs(orgID, agent)...).Delete(&models.ShadowFinding{})
		deleted = res.RowsAffected > 0
		return res.Error
	})
	return deleted, err
}

func (r *shadowAgentRepository) DeleteFindings(ctx context.Context, orgID string) (int64, error) {
	var agents int64
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		distinct := tx.Model(&models.ShadowFinding{}).Select("DISTINCT provider, kind, external_id").Where("org_id = ?", orgID)
		if err := tx.Table("(?) a", distinct).Count(&agents).Error; err != nil {
			return fmt.Errorf("counting agents: %w", err)
		}
		if err := tx.Where("org_id = ?", orgID).Delete(&models.ShadowFinding{}).Error; err != nil {
			return fmt.Errorf("deleting agents: %w", err)
		}
		return nil
	})
	return agents, err
}

func (r *shadowAgentRepository) Summary(ctx context.Context, orgID string) (ShadowSummary, error) {
	db := r.db.WithContext(ctx)
	sum := ShadowSummary{ByProvider: map[string]int{}}
	// One row per present agent; it is onboarded when its findings carry a
	// link (every connection's finding of an agent carries the same one).
	perAgent := db.Model(&models.ShadowFinding{}).
		Select("provider, kind, external_id, MAX(CASE WHEN linked_agent_id IS NULL THEN 0 ELSE 1 END) AS onboarded").
		Where("org_id = ? AND present = ?", orgID, true).
		Group("provider, kind, external_id")
	var rows []struct {
		Provider  string `gorm:"column:provider"`
		Onboarded int    `gorm:"column:onboarded"`
		N         int    `gorm:"column:n"`
	}
	if err := db.Table("(?) a", perAgent).Select("provider, onboarded, COUNT(*) AS n").
		Group("provider, onboarded").Scan(&rows).Error; err != nil {
		return sum, err
	}
	for _, row := range rows {
		sum.Total += row.N
		sum.ByProvider[row.Provider] += row.N
		if row.Onboarded == 1 {
			sum.Onboarded += row.N
		}
	}
	var conns int64
	if err := db.Model(&models.ShadowConnection{}).Where("org_id = ?", orgID).Count(&conns).Error; err != nil {
		return sum, err
	}
	sum.Connections = int(conns)
	return sum, nil
}

// ---- helpers ----

func nonNilMap(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	return m
}

// nilIfEmpty is s, or nil when s is empty: text that is not set is NULL,
// never an empty string (schema rule 3).
func nilIfEmpty(s *string) *string {
	if s == nil || *s == "" {
		return nil
	}
	return s
}

// IsShadowNotFound reports gorm's not-found error.
func IsShadowNotFound(err error) bool { return errors.Is(err, gorm.ErrRecordNotFound) }

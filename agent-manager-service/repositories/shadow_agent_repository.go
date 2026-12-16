// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs licenses this file to you under the Apache License,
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

package repositories

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// ShadowCorrelationSource is the signal source of signals derived across
// connections (not from one provider call).
const ShadowCorrelationSource = "correlation"

// ShadowFindingInput is one agent of a connection's scan, as persisted.
type ShadowFindingInput struct {
	Finding models.ShadowFinding
	Signals []models.ShadowFindingSignal
}

// ShadowConnectionApply is what one connection's scan found.
type ShadowConnectionApply struct {
	OUID          string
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
	// Task and Result are for FinishScanTask: the claimed task of a running
	// cloud scan, and its connection's final result, stored in the scan's
	// results in the same transaction (its FindingsCount set to the agents
	// written). ApplyConnectionResult ignores them.
	Task   *ShadowScanTaskRef
	Result *models.ShadowScanConnectionResult
	// MaxScanAgents, when above zero, is the most agents the scan keeps
	// across its connections (FinishScanTask): the agents past what its other
	// connections saved are not written, the listing is then not complete,
	// and OverLimitResult (when set) is saved instead of Result.
	MaxScanAgents   int
	OverLimitResult *models.ShadowScanConnectionResult
}

// ShadowScanTaskRef names a claimed scan task. Attempt is the task's attempts
// value when the worker claimed it, a fencing token: a worker whose lease
// another worker took over (which raised attempts) writes nothing.
type ShadowScanTaskRef struct {
	ID      uuid.UUID
	ScanID  uuid.UUID
	Attempt int
}

// ShadowScanClaimLimits bound a claim of scan tasks.
type ShadowScanClaimLimits struct {
	// Slots is how many tasks to claim at most.
	Slots int
	// OrgLimit is how many tasks of one organization may run at once, on all
	// replicas together.
	OrgLimit int
	// OrgBusyLimit replaces OrgLimit for an organization that runs a task
	// while another organization has a task to claim and none running.
	OrgBusyLimit int
}

// ShadowClaimedTask is a task a worker claimed, with its scan.
type ShadowClaimedTask struct {
	Task models.ShadowScanTask
	Scan models.ShadowScan
}

// ShadowScanTaskFinish is what FinishScanTask did.
type ShadowScanTaskFinish struct {
	// Written is how many agents the connection saved.
	Written int
	// LimitReached is true when the scan's agent limit left some of the
	// connection's agents out.
	LimitReached bool
	// ScanFinished is true when the task was its scan's last: the scan was
	// finished in the same transaction, with ScanStatus and ScanFindings.
	ScanFinished bool
	ScanStatus   string
	ScanFindings int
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
	// Part, when set, makes this one part of results split into parts: its
	// agents are saved and the scan stays pending until every part is in.
	// The last part to arrive finishes the scan with Status and Result, and
	// only then are agents marked as gone (when Apply.Complete).
	Part *ShadowScanPartPublish
}

// ShadowScanPartPublish is one part of a scan's results split into parts.
type ShadowScanPartPublish struct {
	// Part is this part's number, from 1 to Parts.
	Part  int
	Parts int
	// ResultsID names the scan command's run the parts come from.
	ResultsID string
	// CoverageSHA256 is the SHA-256 of the part's coverage (its normalised
	// repository lists and complete), which every part of a run repeats.
	CoverageSHA256 []byte
	// BodySHA256 is the SHA-256 of the part's request body.
	BodySHA256 []byte
}

// ShadowFindingFilter selects agents.
type ShadowFindingFilter struct {
	Provider string
	// Onboarded keeps only the onboarded agents (true) or only the others
	// (false); nil keeps both.
	Onboarded    *bool
	ConnectionID *uuid.UUID
	// ScanID keeps the agents that scan found: present, gone or deleted.
	// Without it, only the agents present now are listed.
	ScanID *uuid.UUID
	// Search matches the agent's name, platform ID and scope, and the name
	// of the connection that found it.
	Search string
	// SearchProviders are the platforms whose name matches Search: their
	// agents match it too.
	SearchProviders []string
	Limit           int
	Offset          int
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
	FoundByJSON    string                `gorm:"column:found_by"`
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

// ShadowAgentRepository persists Shadow Agent Discovery connections, scans
// and findings. Every method is scoped to an org (ou_id) except the scan
// worker's claim, which works across orgs by design.
//
//go:generate moq -rm -fmt goimports -skip-ensure -pkg repomocks -out repomocks/shadow_agent_repository_mock.go . ShadowAgentRepository:ShadowAgentRepositoryMock
type ShadowAgentRepository interface {
	ListConnections(ctx context.Context, ouID string) ([]models.ShadowConnection, error)
	GetConnection(ctx context.Context, ouID string, id uuid.UUID) (*models.ShadowConnection, error)
	// CreateConnection fails with utils.ErrShadowConnectionNameTaken on a
	// duplicate name.
	CreateConnection(ctx context.Context, c *models.ShadowConnection) error
	// UpdateConnection locks and reads the org's connection id, lets change
	// apply an update to it, and saves the result, in one transaction, so the
	// update starts from the connection as stored, never from a copy another
	// update has changed since. change reports whether the update changes the
	// credential or an endpoint: then it fails with
	// utils.ErrShadowConnectionCredentialScanActive while a queued or running
	// scan includes the connection, since the worker may hold its old
	// credential and endpoints. It fails with gorm.ErrRecordNotFound when the
	// org has no such connection, and with change's error as it is. It
	// returns the saved connection.
	UpdateConnection(ctx context.Context, ouID string, id uuid.UUID,
		change func(c *models.ShadowConnection) (credentialChanged bool, err error)) (*models.ShadowConnection, error)
	// DeleteConnection deletes the org's connection id with its agents and
	// evidence, and fails its pending scans with
	// models.ShadowScanPlatformDeletedMessage in the same transaction. A
	// publish to one of them waiting on the connection then fails with
	// utils.ErrShadowScanNotPending. It fails with
	// utils.ErrShadowConnectionScanActive while a queued or running scan
	// includes the connection. It returns false when the org has no
	// connection id.
	DeleteConnection(ctx context.Context, ouID string, id uuid.UUID) (bool, error)
	SaveConnectionTest(ctx context.Context, ouID string, id uuid.UUID, at time.Time, result models.ShadowConnectionTestInfo) error

	// CreateScan fails with utils.ErrShadowScanInProgress while another scan
	// of the org is queued or running, and with utils.ErrInvalidInput when one
	// of its connections no longer exists. It share-locks the connections, so
	// it is serialized with their deletes and credential changes. A queued or
	// running scan gets a queued task for each of its connections in the
	// same transaction.
	CreateScan(ctx context.Context, s *models.ShadowScan) error
	// CreatePendingScan records s, a pending source code scan of one
	// connection, while it holds a share lock on that connection, so a delete
	// of the connection either waits and then fails the scan, or ran first.
	// It fails with gorm.ErrRecordNotFound when the org has no such
	// connection.
	CreatePendingScan(ctx context.Context, s *models.ShadowScan) error
	// ListScans returns a page of the org's scans, newest first, and the
	// count of all its scans.
	ListScans(ctx context.Context, ouID string, limit, offset int) ([]models.ShadowScan, int64, error)
	GetScan(ctx context.Context, ouID string, id uuid.UUID) (*models.ShadowScan, error)
	// GetScanTokenSHA256 returns the SHA-256 of the scan token issued for the
	// org's scan id (nil when the scan has none), or gorm.ErrRecordNotFound
	// when the org has no scan id. It reads that one column only.
	GetScanTokenSHA256(ctx context.Context, ouID string, id uuid.UUID) ([]byte, error)
	// DeleteFinishedScans deletes the org's scans that are not pending, queued
	// or running, and returns how many it deleted. In the same transaction it
	// removes the agents that are no longer live (gone or deleted), not
	// onboarded, and listed by no scan left. Live agents and their evidence are
	// kept.
	DeleteFinishedScans(ctx context.Context, ouID string) (int64, error)
	// DeleteScan deletes the org's scan id like DeleteFinishedScans does. It
	// fails with gorm.ErrRecordNotFound when the org has no scan id, and with
	// utils.ErrShadowScanActive when the scan is pending, queued or running.
	DeleteScan(ctx context.Context, ouID string, id uuid.UUID) error
	// PruneScans deletes old finished scans of the org's connections
	// connectionIDs, with their per-scan agent lists and parts, and returns
	// how many it deleted. A finished scan is deleted only when, for every
	// connection it lists, at least keep finished scans of that connection
	// finished after it and it is not the connection's newest complete scan
	// (outcome ok). Pending, queued and running scans are never deleted. Like
	// DeleteScan, it clears the agents' and evidence's links to the deleted
	// scans and removes the agents that are no longer live (gone or deleted),
	// not onboarded, and listed by no scan left. Live agents and their
	// evidence are kept. One call deletes at most shadowPruneBatch scans.
	PruneScans(ctx context.Context, ouID string, connectionIDs []uuid.UUID, keep int) (int64, error)
	// CancelPendingScan fails the org's pending scan id: no results were
	// published or uploaded for it. Each connection of the scan gets a failed
	// result saying so. It returns false when the org has no pending scan id.
	CancelPendingScan(ctx context.Context, ouID string, id uuid.UUID, now time.Time) (bool, error)
	// CancelActiveScan fails the org's queued or running cloud scan id at
	// once. Connections that finished keep their results and agents (counted
	// in findings_count); each connection still queued or running fails with
	// models.ShadowConnectionCancelledMessage and keeps what it recorded so
	// far. Its tasks end, so their workers stop. It returns false when the
	// org has no queued or running scan id. It also returns false for a
	// running scan whose connections have all finished: only a replica from
	// before scans were split into tasks, running the scan whole, leaves one
	// so (during a rolling upgrade), and it finishes the scan itself.
	CancelActiveScan(ctx context.Context, ouID string, id uuid.UUID, now time.Time) (bool, error)
	// LatestScan returns the org's newest scan that is not pending (a pending
	// source code scan must not hide a cloud scan that is running) and not an
	// inventory file upload (finished when created, it must not hide one
	// either), or gorm.ErrRecordNotFound when it has none.
	LatestScan(ctx context.Context, ouID string) (*models.ShadowScan, error)
	// ClaimScanTasks leases up to limits.Slots tasks of queued and running
	// scans, across orgs: queued tasks, and running tasks whose lease ran out
	// (their worker stopped). An org runs at most limits.OrgLimit tasks under
	// a live lease, and at most limits.OrgBusyLimit while another org has a
	// task to claim and none running; running tasks are never stopped, and a
	// slot stays free rather than take an org past its limit. The orgs with
	// the fewest running tasks go first, then the org whose oldest task has
	// waited longest. Claims are serialized across replicas, so the limits
	// hold for all replicas together. A queued task created after now is not
	// claimed. Each claim raises the task's attempts (see ShadowScanTaskRef),
	// and the first claim of a queued scan's task makes the scan running
	// with started_at set. Each task comes with its scan.
	//
	// During a rolling upgrade, replicas from before scans were split into
	// tasks still queue and claim whole scans. A scan such a replica queued,
	// or claimed and stopped running (its lease ran out), gets its tasks here
	// first; and claiming a task of a scan such a
	// replica holds raises the scan's attempts and clears its lease, so that
	// replica stops.
	ClaimScanTasks(
		ctx context.Context, now time.Time, lease time.Duration, limits ShadowScanClaimLimits,
	) ([]ShadowClaimedTask, error)
	// RenewScanTaskLeases extends the leases of tasks that have not run out
	// by now to until, and returns the IDs of those it renewed. A task not
	// renewed no longer runs under its claim: its scan was cancelled or
	// deleted, its lease ran out or was released (see ReleaseScanTaskLease),
	// or another worker took it over. The task rows are locked in ID order,
	// as a cancel locks them.
	RenewScanTaskLeases(ctx context.Context, tasks []ShadowScanTaskRef, now, until time.Time) ([]uuid.UUID, error)
	// ReleaseScanTaskLease ends the lease of a task its worker stopped
	// running because the worker is stopping, so a later claim takes it over
	// at once, and counts the release, so that claim does not count as an
	// attempt (see models.ShadowScanTask). Attempts still rise with every
	// claim, so the stopped worker's claim stays fenced out. It returns false,
	// and changes nothing, when the task no longer runs under the claim, its
	// lease already ran out, or its scan is not running.
	ReleaseScanTaskLease(ctx context.Context, task ShadowScanTaskRef, now time.Time) (bool, error)
	// LiveScanTasks returns the IDs of tasks that still run under their
	// claim in a running scan.
	LiveScanTasks(ctx context.Context, tasks []ShadowScanTaskRef) ([]uuid.UUID, error)
	// UpdateScanTaskProgress writes result, the result so far of a running
	// task's connection, into its scan's results. It returns false, and
	// changes nothing, when the task no longer runs under its claim or the
	// scan is not running.
	UpdateScanTaskProgress(ctx context.Context, task ShadowScanTaskRef, result models.ShadowScanConnectionResult) (bool, error)
	// FinishScanTask ends in.Task in one transaction: it saves in's agents
	// and in.Result as the connection's final result, and marks the task
	// done. When no task of the scan is left, it also finishes the scan:
	// succeeded when every connection is ok or skipped, failed when none is
	// ok or partial, partial otherwise, with the agents of all connections
	// counted. The scan row is locked first, so the scan is finished exactly
	// once. It fails with utils.ErrShadowScanNotRunning, and writes nothing,
	// when the scan is not running or the task no longer runs under its
	// claim.
	FinishScanTask(ctx context.Context, in ShadowConnectionApply) (ShadowScanTaskFinish, error)

	// ApplyConnectionResult writes one connection's scan in one transaction
	// and returns how many agents it wrote.
	ApplyConnectionResult(ctx context.Context, in ShadowConnectionApply) (int, error)
	// PublishScanResults finishes a pending source code scan with what its
	// scan command found, in one transaction, and returns how many agents it
	// wrote. It locks the connection and the scan, so publishes of one
	// connection run one at a time. It fails with gorm.ErrRecordNotFound when
	// the org has no such scan or connection, utils.ErrShadowScanNotPending
	// when the scan was published, cancelled or expired already, or its
	// connection was deleted,
	// utils.ErrShadowScanTokenExpired for a scan created at or before
	// in.TokenExpiredCreatedBy, and utils.ErrShadowScanSuperseded when a newer
	// scan of the connection has published its results. In the same
	// transaction it fails every older pending scan of the connection with
	// models.ShadowScanSupersededMessage: their publish would be refused.
	//
	// With in.Part, the publish is one part of results split into parts (see
	// ShadowScanPartCheck): it is checked against the parts received before,
	// a repeat of a part received before writes nothing and returns 0, and
	// the scan stays pending until its last part arrives.
	PublishScanResults(ctx context.Context, in ShadowScanPublish) (int, error)
	// SaveUploadedScan records scan, a finished scan of one connection whose
	// agents came from an uploaded inventory file, and applies in (its
	// agents) in one transaction. It returns how many agents it wrote, and
	// sets scan's findings counts to it, and the connection's last upload
	// time to scan's finish. The agents it lists lose their older evidence
	// (other than correlation), so an agent keeps only its latest file's. It
	// locks the connection, so uploads of one connection run one at a time.
	// It fails with gorm.ErrRecordNotFound when the org has no such
	// connection.
	SaveUploadedScan(ctx context.Context, scan *models.ShadowScan, in ShadowConnectionApply) (int, error)
	// ListOrgFindings returns the org's present agents (for correlation).
	ListOrgFindings(ctx context.Context, ouID string) ([]models.ShadowFinding, error)
	// ApplyCorrelation replaces the org's cross-connection relations and
	// evidence.
	ApplyCorrelation(ctx context.Context, ouID string, relations map[uuid.UUID][]models.ShadowFindingRelation,
		signals map[uuid.UUID][]models.ShadowFindingSignal) error

	// ListFindings lists agents, one row per agent however many connections
	// found it.
	ListFindings(ctx context.Context, ouID string, f ShadowFindingFilter) ([]ShadowFindingRow, int, error)
	GetFinding(ctx context.Context, ouID string, id uuid.UUID) (*ShadowFindingRow, error)
	ListSignals(ctx context.Context, ouID string, findingID uuid.UUID) ([]models.ShadowFindingSignal, error)
	// OnboardFinding links the agent (its finding in every connection that
	// found it) to the externally-hosted agent registered for it. It fails
	// with utils.ErrShadowAlreadyOnboarded when the agent is already linked,
	// and gorm.ErrRecordNotFound when the org has no such finding.
	OnboardFinding(ctx context.Context, ouID string, id uuid.UUID, project, agent, by string, at time.Time) error
	// UnlinkAgent removes the onboarding link to the agent named, after the
	// agent is deleted: every finding of the org linked to it, on every
	// connection, is unmanaged again and back in the unmanaged agents list.
	// It returns how many rows it changed.
	UnlinkAgent(ctx context.Context, ouID, project, agent string) (int64, error)
	// DeleteFinding deletes an agent: every row of it (one per connection
	// that found it) and its evidence. A row a scan lists stays on that scan's
	// page as deleted (name, scope and sightings only, no onboarding link); a
	// row no scan lists is removed. It returns false when the org has no
	// finding with that ID that is not deleted already.
	DeleteFinding(ctx context.Context, ouID string, id uuid.UUID) (bool, error)
	// DeleteFindings deletes every agent of the org like DeleteFinding does,
	// and returns how many agents it deleted. Connections and scans are kept.
	DeleteFindings(ctx context.Context, ouID string) (int64, error)
	// CountStoredFindings returns how many finding rows the org stores, one
	// for each connection that found an agent, present or not.
	CountStoredFindings(ctx context.Context, ouID string) (int64, error)
	Summary(ctx context.Context, ouID string) (ShadowSummary, error)
}

type shadowAgentRepository struct {
	db *gorm.DB
}

// NewShadowAgentRepository creates a ShadowAgentRepository.
func NewShadowAgentRepository(db *gorm.DB) ShadowAgentRepository {
	return &shadowAgentRepository{db: db}
}

// ---- connections ----

func (r *shadowAgentRepository) ListConnections(ctx context.Context, ouID string) ([]models.ShadowConnection, error) {
	var out []models.ShadowConnection
	err := r.db.WithContext(ctx).Where("ou_id = ?", ouID).Order("lower(name)").Find(&out).Error
	return out, err
}

func (r *shadowAgentRepository) GetConnection(ctx context.Context, ouID string, id uuid.UUID) (*models.ShadowConnection, error) {
	var c models.ShadowConnection
	if err := r.db.WithContext(ctx).Where("ou_id = ? AND id = ?", ouID, id).First(&c).Error; err != nil {
		return nil, err
	}
	return &c, nil
}

func (r *shadowAgentRepository) CreateConnection(ctx context.Context, c *models.ShadowConnection) error {
	now := time.Now().UTC().Truncate(time.Microsecond)
	c.CreatedAt, c.UpdatedAt = now, now
	err := r.db.WithContext(ctx).Create(c).Error
	if pgErrorCode(err) == pgUniqueViolation {
		return utils.ErrShadowConnectionNameTaken
	}
	return err
}

func (r *shadowAgentRepository) UpdateConnection(
	ctx context.Context, ouID string, id uuid.UUID,
	change func(c *models.ShadowConnection) (credentialChanged bool, err error),
) (*models.ShadowConnection, error) {
	var c models.ShadowConnection
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// The connection is locked as a delete locks it, so the read, the
		// scan check and the write are serialized with a delete or another
		// update of the connection on any replica.
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("ou_id = ? AND id = ?", ouID, id).Take(&c).Error; err != nil {
			return err
		}
		credentialChanged, err := change(&c)
		if err != nil {
			return err
		}
		if credentialChanged {
			active, err := shadowConnectionScanActive(tx, ouID, id)
			if err != nil {
				return err
			}
			if active {
				return utils.ErrShadowConnectionCredentialScanActive
			}
		}
		c.UpdatedAt = time.Now().UTC().Truncate(time.Microsecond)
		cfg, err := toJSON(c.Config)
		if err != nil {
			return err
		}
		hints, err := toJSON(c.SecretHints)
		if err != nil {
			return err
		}
		res := tx.Model(&models.ShadowConnection{}).
			Where("ou_id = ? AND id = ?", ouID, id).
			Updates(map[string]any{
				"name":             c.Name,
				"config":           gorm.Expr("?::jsonb", cfg),
				"secret_encrypted": c.SecretEncrypted,
				"secret_hints":     gorm.Expr("?::jsonb", hints),
				"updated_at":       c.UpdatedAt,
			})
		if pgErrorCode(res.Error) == pgUniqueViolation {
			return utils.ErrShadowConnectionNameTaken
		}
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// lockShadowConnection locks the org's connection id for update, and reports
// whether it exists.
func lockShadowConnection(tx *gorm.DB, ouID string, id uuid.UUID) (bool, error) {
	var found []int
	if err := tx.Raw(`SELECT 1 FROM shadow_connections WHERE ou_id = ? AND id = ? FOR UPDATE`,
		ouID, id).Scan(&found).Error; err != nil {
		return false, fmt.Errorf("locking the connection: %w", err)
	}
	return len(found) > 0, nil
}

// shadowConnectionScanActive reports whether a queued or running scan of the
// org includes the connection id. The scan worker loads a connection's
// credential when it reaches it and keeps it for that connection's run, so
// the credential must not be deleted or replaced under such a scan. A pending
// (source code) scan uses no stored credential and does not count.
func shadowConnectionScanActive(tx *gorm.DB, ouID string, id uuid.UUID) (bool, error) {
	connIDs, err := toJSON([]string{id.String()})
	if err != nil {
		return false, err
	}
	var active bool
	if err := tx.Raw(`SELECT EXISTS (SELECT 1 FROM shadow_scans
			WHERE ou_id = ? AND status IN (?, ?) AND connection_ids @> ?::jsonb)`,
		ouID, models.ShadowScanQueued, models.ShadowScanRunning, connIDs).Scan(&active).Error; err != nil {
		return false, fmt.Errorf("checking the scans of the connection: %w", err)
	}
	return active, nil
}

func (r *shadowAgentRepository) DeleteConnection(ctx context.Context, ouID string, id uuid.UUID) (bool, error) {
	deleted := false
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// The connection first, as a publish does, so a publish of its
		// pending scan waits and then finds the scan failed (409), and a
		// pending scan being created waits and is then failed too.
		var conn models.ShadowConnection
		if err := tx.Raw(`SELECT * FROM shadow_connections WHERE ou_id = ? AND id = ? FOR UPDATE`,
			ouID, id).Scan(&conn).Error; err != nil {
			return fmt.Errorf("locking the connection: %w", err)
		}
		if conn.ID == uuid.Nil {
			return nil
		}
		// A queued or running scan may hold the connection's credential: it
		// must be cancelled first.
		active, err := shadowConnectionScanActive(tx, ouID, id)
		if err != nil {
			return err
		}
		if active {
			return utils.ErrShadowConnectionScanActive
		}
		// Scans have no foreign key to their connection, so a pending scan
		// would wait for results forever. It fails while the connection
		// still exists, so its result keeps the connection's name.
		connIDs, err := toJSON([]string{id.String()})
		if err != nil {
			return err
		}
		if err := failPendingScans(tx, time.Now().UTC(), models.ShadowScanPlatformDeletedMessage,
			`s.ou_id = ? AND s.connection_ids @> ?::jsonb`, ouID, connIDs).Error; err != nil {
			return fmt.Errorf("failing the pending scans: %w", err)
		}
		// The scans are kept, but the parts of results they received go.
		if err := tx.Exec(`UPDATE shadow_scans SET parts = '[]'::jsonb
			WHERE ou_id = ? AND connection_ids @> ?::jsonb AND parts <> '[]'::jsonb`, ouID, connIDs).Error; err != nil {
			return fmt.Errorf("deleting the scans' parts: %w", err)
		}
		res := tx.Where("ou_id = ? AND id = ?", ouID, id).Delete(&models.ShadowConnection{})
		deleted = res.RowsAffected > 0
		return res.Error
	})
	return deleted, err
}

func (r *shadowAgentRepository) SaveConnectionTest(
	ctx context.Context, ouID string, id uuid.UUID, at time.Time, result models.ShadowConnectionTestInfo,
) error {
	res, err := toJSON(result)
	if err != nil {
		return err
	}
	return r.db.WithContext(ctx).Model(&models.ShadowConnection{}).
		Where("ou_id = ? AND id = ?", ouID, id).
		Updates(map[string]any{"last_tested_at": at, "last_test_result": gorm.Expr("?::jsonb", res)}).Error
}

// ---- scans ----

func (r *shadowAgentRepository) CreateScan(ctx context.Context, s *models.ShadowScan) error {
	now := time.Now().UTC().Truncate(time.Microsecond)
	s.CreatedAt, s.UpdatedAt = now, now
	if s.Results == nil {
		s.Results = []models.ShadowScanConnectionResult{}
	}
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// The connections are share-locked, in ID order, until the scan is
		// saved: a delete or credential change of one waits for the scan and
		// then sees it, or the scan waits for that change and then scans what
		// it left.
		ids := append([]string(nil), s.ConnectionIDs...)
		sort.Strings(ids)
		if len(ids) == 0 {
			return tx.Create(s).Error
		}
		var found []string
		if err := tx.Raw(`SELECT id FROM shadow_connections WHERE ou_id = ? AND id IN ? ORDER BY id FOR SHARE`,
			s.OUID, ids).Scan(&found).Error; err != nil {
			return fmt.Errorf("locking the connections: %w", err)
		}
		if len(found) != len(ids) {
			return fmt.Errorf("%w: a connection of the scan no longer exists", utils.ErrInvalidInput)
		}
		if err := tx.Create(s).Error; err != nil {
			return err
		}
		if s.Status != models.ShadowScanQueued && s.Status != models.ShadowScanRunning {
			return nil
		}
		// One task per connection, which the scan workers claim. The tasks
		// are a microsecond apart, so a scan's connections are claimed in
		// order: the connections scanned least recently first, so that a
		// scan cut by its time limit does not leave the same connections
		// unscanned every time, then in the scan's order.
		order, err := shadowLeastRecentlyScanned(tx, s.OUID, s.ConnectionIDs)
		if err != nil {
			return err
		}
		tasks := make([]models.ShadowScanTask, 0, len(order))
		for i, id := range order {
			tasks = append(tasks, models.ShadowScanTask{
				ID: uuid.New(), ScanID: s.ID, OUID: s.OUID, ConnectionID: id,
				Status: models.ShadowScanTaskQueued, CreatedAt: now.Add(time.Duration(i) * time.Microsecond),
			})
		}
		if err := tx.Create(&tasks).Error; err != nil {
			return fmt.Errorf("queueing the scan's connections: %w", err)
		}
		return nil
	})
	if pgErrorCode(err) == pgUniqueViolation {
		return utils.ErrShadowScanInProgress
	}
	return err
}

// shadowScanHistory is how many of an org's latest scans tell when its
// connections were last scanned.
const shadowScanHistory = 50

// shadowLeastRecentlyScanned returns ids, the connections of a new scan of
// org ouID, ordered by when a scan worker last started each (its result's
// startedAt in the org's latest scans): never first, then the least recent.
// Ties keep their order in ids.
func shadowLeastRecentlyScanned(tx *gorm.DB, ouID string, ids []string) ([]string, error) {
	var rows []struct {
		ID   string    `gorm:"column:id"`
		Last time.Time `gorm:"column:last"`
	}
	if err := tx.Raw(`SELECT r.v->>'connectionId' AS id, MAX((r.v->>'startedAt')::timestamptz) AS last
		FROM (SELECT results FROM shadow_scans WHERE ou_id = ? ORDER BY created_at DESC LIMIT ?) s
		CROSS JOIN LATERAL jsonb_array_elements(s.results) AS r(v)
		WHERE jsonb_typeof(r.v->'startedAt') = 'string' AND r.v->>'connectionId' IN ?
		GROUP BY 1`, ouID, shadowScanHistory, ids).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("reading when the connections were last scanned: %w", err)
	}
	last := make(map[string]time.Time, len(rows))
	for _, r := range rows {
		last[r.ID] = r.Last
	}
	out := append([]string(nil), ids...)
	sort.SliceStable(out, func(i, j int) bool {
		a, aok := last[out[i]]
		b, bok := last[out[j]]
		if aok != bok {
			return !aok
		}
		return aok && a.Before(b)
	})
	return out, nil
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
		var found []int
		if err := tx.Raw(`SELECT 1 FROM shadow_connections WHERE ou_id = ? AND id = ? FOR SHARE`,
			s.OUID, connID).Scan(&found).Error; err != nil {
			return fmt.Errorf("locking the connection: %w", err)
		}
		if len(found) == 0 {
			return gorm.ErrRecordNotFound
		}
		now := time.Now().UTC().Truncate(time.Microsecond)
		s.CreatedAt, s.UpdatedAt = now, now
		if s.Results == nil {
			s.Results = []models.ShadowScanConnectionResult{}
		}
		return tx.Create(s).Error
	})
}

func (r *shadowAgentRepository) ListScans(
	ctx context.Context, ouID string, limit, offset int,
) ([]models.ShadowScan, int64, error) {
	var total int64
	if err := r.db.WithContext(ctx).Model(&models.ShadowScan{}).Where("ou_id = ?", ouID).
		Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var out []models.ShadowScan
	// The id breaks ties so pages do not overlap.
	err := r.db.WithContext(ctx).Where("ou_id = ?", ouID).Order("created_at DESC, id DESC").
		Limit(limit).Offset(offset).Find(&out).Error
	return out, total, err
}

func (r *shadowAgentRepository) GetScan(ctx context.Context, ouID string, id uuid.UUID) (*models.ShadowScan, error) {
	var s models.ShadowScan
	if err := r.db.WithContext(ctx).Where("ou_id = ? AND id = ?", ouID, id).
		First(&s).Error; err != nil {
		return nil, err
	}
	return &s, nil
}

func (r *shadowAgentRepository) GetScanTokenSHA256(ctx context.Context, ouID string, id uuid.UUID) ([]byte, error) {
	var s models.ShadowScan
	if err := r.db.WithContext(ctx).Select("scan_token_sha256").Where("ou_id = ? AND id = ?", ouID, id).
		Take(&s).Error; err != nil {
		return nil, err
	}
	return s.ScanTokenSHA256, nil
}

func (r *shadowAgentRepository) DeleteFinishedScans(ctx context.Context, ouID string) (int64, error) {
	var deleted int64
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Lock the finished scans first, as DeleteScan does, so the two never
		// wait on each other's findings.
		var ids []uuid.UUID
		if err := tx.Raw(`SELECT id FROM shadow_scans WHERE ou_id = ? AND status NOT IN (?, ?, ?) ORDER BY id FOR UPDATE`,
			ouID, models.ShadowScanPending, models.ShadowScanQueued, models.ShadowScanRunning).
			Scan(&ids).Error; err != nil {
			return fmt.Errorf("locking the finished scans: %w", err)
		}
		if len(ids) == 0 {
			return nil
		}
		// One parameter for every id, however many scans the org has.
		locked := make([]string, len(ids))
		for i, id := range ids {
			locked[i] = id.String()
		}
		idList := strings.Join(locked, ",")
		// last_scan_id and a signal's scan_id have no foreign key: clear them
		// so nothing points at a deleted scan.
		if err := tx.Exec(`UPDATE shadow_findings SET last_scan_id = NULL
			WHERE ou_id = ? AND last_scan_id = ANY(string_to_array(?, ',')::uuid[])`, ouID, idList).Error; err != nil {
			return fmt.Errorf("clearing last scan of findings: %w", err)
		}
		if err := tx.Exec(`UPDATE shadow_finding_signals SET scan_id = NULL
			WHERE ou_id = ? AND scan_id = ANY(string_to_array(?, ',')::uuid[])`, ouID, idList).Error; err != nil {
			return fmt.Errorf("clearing scan of signals: %w", err)
		}
		// shadow_scan_findings rows go with their scan (ON DELETE CASCADE).
		res := tx.Exec(`DELETE FROM shadow_scans WHERE ou_id = ? AND id = ANY(string_to_array(?, ',')::uuid[])`,
			ouID, idList)
		if res.Error != nil {
			return fmt.Errorf("deleting scans: %w", res.Error)
		}
		deleted = res.RowsAffected
		return removeUnlistedFindings(tx, ouID)
	})
	return deleted, err
}

func (r *shadowAgentRepository) DeleteScan(ctx context.Context, ouID string, id uuid.UUID) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// The row lock orders the delete with a worker or publish that
		// changes the scan's status.
		var status []string
		if err := tx.Raw(`SELECT status FROM shadow_scans WHERE ou_id = ? AND id = ? FOR UPDATE`,
			ouID, id).Scan(&status).Error; err != nil {
			return fmt.Errorf("locking the scan: %w", err)
		}
		if len(status) == 0 {
			return gorm.ErrRecordNotFound
		}
		switch status[0] {
		case models.ShadowScanPending, models.ShadowScanQueued, models.ShadowScanRunning:
			return utils.ErrShadowScanActive
		}
		// last_scan_id and a signal's scan_id have no foreign key: clear them
		// so nothing points at the deleted scan.
		if err := tx.Exec(`UPDATE shadow_findings SET last_scan_id = NULL WHERE ou_id = ? AND last_scan_id = ?`,
			ouID, id).Error; err != nil {
			return fmt.Errorf("clearing last scan of findings: %w", err)
		}
		if err := tx.Exec(`UPDATE shadow_finding_signals SET scan_id = NULL WHERE ou_id = ? AND scan_id = ?`,
			ouID, id).Error; err != nil {
			return fmt.Errorf("clearing scan of signals: %w", err)
		}
		// shadow_scan_findings rows go with their scan (ON DELETE CASCADE).
		if err := tx.Exec(`DELETE FROM shadow_scans WHERE ou_id = ? AND id = ?`, ouID, id).Error; err != nil {
			return fmt.Errorf("deleting the scan: %w", err)
		}
		return removeUnlistedFindings(tx, ouID)
	})
}

// shadowPruneBatch is the most scans one PruneScans call deletes, so one
// call stays short: each scan can take up to 5000 per-scan agent rows with
// it. A later scan's call deletes more.
const shadowPruneBatch = 20

func (r *shadowAgentRepository) PruneScans(
	ctx context.Context, ouID string, connectionIDs []uuid.UUID, keep int,
) (int64, error) {
	if len(connectionIDs) == 0 || keep < 1 {
		return 0, nil
	}
	conns := make([]string, len(connectionIDs))
	for i, id := range connectionIDs {
		conns[i] = id.String()
	}
	var deleted int64
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Each finished scan is ranked per connection it lists, newest
		// finished first. finished_at is set by every path that finishes a
		// scan; created_at stands in for an older row without it.
		var ids []string
		if err := tx.Raw(`
			WITH finished AS (
				SELECT s.id, c.conn, COALESCE(s.finished_at, s.created_at) AS done, s.created_at,
					s.results @> jsonb_build_array(jsonb_build_object('connectionId', c.conn, 'outcome', ?::text))
						AS complete
				FROM shadow_scans s CROSS JOIN LATERAL jsonb_array_elements_text(s.connection_ids) AS c(conn)
				WHERE s.ou_id = ? AND s.status NOT IN (?, ?, ?)
			), ranked AS (
				SELECT id, conn,
					ROW_NUMBER() OVER (PARTITION BY conn ORDER BY done DESC, created_at DESC, id DESC) AS rn,
					complete AND ROW_NUMBER() OVER (PARTITION BY conn, complete
						ORDER BY done DESC, created_at DESC, id DESC) = 1 AS newest_complete
				FROM finished
			)
			SELECT id::text FROM ranked
			GROUP BY id
			HAVING bool_or(conn IN ?) AND bool_and(rn > ? AND NOT newest_complete)
			ORDER BY id
			LIMIT ?`,
			models.ShadowCallOK, ouID, models.ShadowScanPending, models.ShadowScanQueued, models.ShadowScanRunning,
			conns, keep, shadowPruneBatch,
		).Scan(&ids).Error; err != nil {
			return fmt.Errorf("finding the scans past those kept: %w", err)
		}
		if len(ids) == 0 {
			return nil
		}
		idList := strings.Join(ids, ",")
		// Locked in ID order, as the scan deletes do, so they never wait on
		// each other. A finished scan never becomes active again.
		var locked []uuid.UUID
		if err := tx.Raw(`SELECT id FROM shadow_scans
			WHERE ou_id = ? AND id = ANY(string_to_array(?, ',')::uuid[]) AND status NOT IN (?, ?, ?)
			ORDER BY id FOR UPDATE`,
			ouID, idList, models.ShadowScanPending, models.ShadowScanQueued, models.ShadowScanRunning,
		).Scan(&locked).Error; err != nil {
			return fmt.Errorf("locking the scans past those kept: %w", err)
		}
		if len(locked) == 0 {
			return nil
		}
		lockedIDs := make([]string, len(locked))
		for i, id := range locked {
			lockedIDs[i] = id.String()
		}
		lockedList := strings.Join(lockedIDs, ",")
		// last_scan_id and a signal's scan_id have no foreign key: clear them
		// so nothing points at a deleted scan, as the scan deletes do.
		if err := tx.Exec(`UPDATE shadow_findings SET last_scan_id = NULL
			WHERE ou_id = ? AND last_scan_id = ANY(string_to_array(?, ',')::uuid[])`, ouID, lockedList).Error; err != nil {
			return fmt.Errorf("clearing last scan of findings: %w", err)
		}
		if err := tx.Exec(`UPDATE shadow_finding_signals SET scan_id = NULL
			WHERE ou_id = ? AND scan_id = ANY(string_to_array(?, ',')::uuid[])`, ouID, lockedList).Error; err != nil {
			return fmt.Errorf("clearing scan of signals: %w", err)
		}
		// Their shadow_scan_findings rows go with them (ON DELETE CASCADE).
		res := tx.Exec(`DELETE FROM shadow_scans WHERE ou_id = ? AND id = ANY(string_to_array(?, ',')::uuid[])`,
			ouID, lockedList)
		if res.Error != nil {
			return fmt.Errorf("deleting the scans past those kept: %w", res.Error)
		}
		deleted = res.RowsAffected
		return removeUnlistedFindings(tx, ouID)
	})
	return deleted, err
}

// removeUnlistedFindings removes the org's findings that are no longer live
// (gone or deleted), are not onboarded and no scan lists: no page shows them
// any more. Live findings are never removed, and an onboarded finding that is
// gone keeps its link. With connectionID, only that connection's findings
// are removed.
func removeUnlistedFindings(tx *gorm.DB, ouID string, connectionID ...uuid.UUID) error {
	scope, args := "", []any{ouID}
	if len(connectionID) > 0 {
		scope, args = " AND f.connection_id = ?", append(args, connectionID[0])
	}
	if err := tx.Exec(`DELETE FROM shadow_findings f
		WHERE f.ou_id = ?`+scope+` AND NOT f.present AND f.linked_agent = ''
			AND NOT EXISTS (SELECT 1 FROM shadow_scan_findings sf WHERE sf.finding_id = f.id)`,
		args...).Error; err != nil {
		return fmt.Errorf("removing agents no scan lists: %w", err)
	}
	return nil
}

func (r *shadowAgentRepository) LatestScan(ctx context.Context, ouID string) (*models.ShadowScan, error) {
	var s models.ShadowScan
	if err := r.db.WithContext(ctx).
		Where("ou_id = ? AND status <> ? AND NOT (options @> ?::jsonb)", ouID, models.ShadowScanPending,
			`{"inventoryUpload": true}`).
		Order("created_at DESC").First(&s).Error; err != nil {
		return nil, err
	}
	return &s, nil
}

// shadowTaskCandidate is a task a claim may take.
type shadowTaskCandidate struct {
	ID        uuid.UUID `gorm:"column:id"`
	OUID      string    `gorm:"column:ou_id"`
	CreatedAt time.Time `gorm:"column:created_at"`
}

// shadowScanClaimLockKey is the key, within shadowScanClaimLockNamespace, of
// the lock that serializes claims of scan tasks.
const shadowScanClaimLockKey = "claim"

func (r *shadowAgentRepository) ClaimScanTasks(
	ctx context.Context, now time.Time, lease time.Duration, limits ShadowScanClaimLimits,
) ([]ShadowClaimedTask, error) {
	out := []ShadowClaimedTask{}
	if limits.Slots < 1 {
		return out, nil
	}
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		out = out[:0]
		// One claim at a time, on every replica: the running counts read
		// below stay true until this claim commits.
		if err := advisoryXactLock(tx, shadowScanClaimLockNamespace, shadowScanClaimLockKey); err != nil {
			return fmt.Errorf("locking the claim: %w", err)
		}
		if err := backfillShadowScanTasks(tx, now); err != nil {
			return err
		}
		var counts []struct {
			OUID string `gorm:"column:ou_id"`
			N    int    `gorm:"column:n"`
		}
		if err := tx.Raw(`SELECT t.ou_id, COUNT(*) AS n FROM shadow_scan_tasks t
				JOIN shadow_scans s ON s.id = t.scan_id AND s.status = ?
				WHERE t.status = ? AND t.claimed_until >= ?
				GROUP BY t.ou_id`,
			models.ShadowScanRunning, models.ShadowScanTaskRunning, now).Scan(&counts).Error; err != nil {
			return fmt.Errorf("counting the running tasks: %w", err)
		}
		running := make(map[string]int, len(counts))
		for _, c := range counts {
			running[c.OUID] = c.N
		}
		// Each org's oldest tasks to claim, no more than it may run.
		var candidates []shadowTaskCandidate
		if err := tx.Raw(`SELECT id, ou_id, created_at FROM (
				SELECT t.id, t.ou_id, t.created_at,
					ROW_NUMBER() OVER (PARTITION BY t.ou_id ORDER BY t.created_at, t.id) AS n
				FROM shadow_scan_tasks t
				JOIN shadow_scans s ON s.id = t.scan_id AND s.status IN (?, ?)
				WHERE (t.status = ? AND t.created_at <= ?) OR (t.status = ? AND t.claimed_until < ?)
			) c WHERE c.n <= ? ORDER BY c.ou_id, c.n`,
			models.ShadowScanQueued, models.ShadowScanRunning,
			models.ShadowScanTaskQueued, now, models.ShadowScanTaskRunning, now,
			max(limits.OrgLimit, limits.OrgBusyLimit)).Scan(&candidates).Error; err != nil {
			return fmt.Errorf("listing the tasks to claim: %w", err)
		}
		picked := pickShadowScanTasks(candidates, running, limits)
		if len(picked) == 0 {
			return nil
		}
		// The scans first, as a cancel locks them, then the tasks: a task a
		// finishing worker holds is skipped, not waited for.
		if err := tx.Exec(`UPDATE shadow_scans SET status = ?, started_at = COALESCE(started_at, ?), updated_at = ?
				WHERE status = ? AND id IN (SELECT DISTINCT scan_id FROM shadow_scan_tasks WHERE id IN ?)`,
			models.ShadowScanRunning, now, now, models.ShadowScanQueued, picked).Error; err != nil {
			return fmt.Errorf("starting the scans: %w", err)
		}
		// Only a replica from before scans were split into tasks sets a
		// scan's own lease: it claimed the scan whole (during a rolling
		// upgrade). Raising the scan's attempts fences it out, as a
		// take-over did, and with no lease it never claims the scan again.
		if err := tx.Exec(`UPDATE shadow_scans SET attempts = attempts + 1, claimed_until = NULL, updated_at = ?
				WHERE status = ? AND claimed_until IS NOT NULL
					AND id IN (SELECT DISTINCT scan_id FROM shadow_scan_tasks WHERE id IN ?)`,
			now, models.ShadowScanRunning, picked).Error; err != nil {
			return fmt.Errorf("fencing out an older replica: %w", err)
		}
		var tasks []models.ShadowScanTask
		if err := tx.Raw(`UPDATE shadow_scan_tasks t
				SET status = ?, attempts = t.attempts + 1, claimed_until = ?, started_at = COALESCE(t.started_at, ?)
				WHERE t.id IN (
					SELECT id FROM shadow_scan_tasks
					WHERE id IN ? AND (status = ? OR (status = ? AND claimed_until < ?))
					FOR UPDATE SKIP LOCKED
				)
				RETURNING t.*`,
			models.ShadowScanTaskRunning, now.Add(lease), now,
			picked, models.ShadowScanTaskQueued, models.ShadowScanTaskRunning, now).Scan(&tasks).Error; err != nil {
			return fmt.Errorf("claiming the tasks: %w", err)
		}
		if len(tasks) == 0 {
			return nil
		}
		scanIDs := make([]uuid.UUID, 0, len(tasks))
		for _, t := range tasks {
			scanIDs = append(scanIDs, t.ScanID)
		}
		var scans []models.ShadowScan
		if err := tx.Where("id IN ?", scanIDs).Find(&scans).Error; err != nil {
			return fmt.Errorf("reading the claimed tasks' scans: %w", err)
		}
		byID := make(map[uuid.UUID]models.ShadowScan, len(scans))
		for _, s := range scans {
			byID[s.ID] = s
		}
		for _, t := range tasks {
			out = append(out, ShadowClaimedTask{Task: t, Scan: byID[t.ScanID]})
		}
		return nil
	})
	return out, err
}

// shadowScanNeedsTasks matches a scan s that has no task but should: a
// replica from before scans were split into tasks (during a rolling upgrade)
// queued it, or claimed it whole and stopped (its lease ran out). Its one
// argument is the claim's now.
const shadowScanNeedsTasks = `(s.status = 'queued' OR (s.status = 'running' AND s.claimed_until < ?))
	AND NOT EXISTS (SELECT 1 FROM shadow_scan_tasks t WHERE t.scan_id = s.id)`

// shadowConnectionFinished matches a connection c.id that has a final
// result in scan s.
const shadowConnectionFinished = `EXISTS (
	SELECT 1 FROM jsonb_array_elements(s.results) AS r(v)
	WHERE r.v->>'connectionId' = c.id AND r.v->>'outcome' NOT IN ('queued', 'running'))`

// backfillShadowScanTasks gives the scans shadowScanNeedsTasks matches a task
// for each connection that has not finished. A queued scan's tasks are
// queued; a running scan's tasks are running under the scan's expired lease
// and its attempts, so the claim takes them over at once (and fences the old
// replica out). A running scan whose connections had all finished runs again
// from the start.
//
// It also ends the tasks of scans no longer queued or running: an older
// replica that finished, gave up or cancelled a scan left its tasks as they
// were. A task another transaction holds is skipped, and ended by a later
// claim. Only queued and running tasks are read: the two statuses are
// matched one by one, so each uses its partial index, and the done tasks
// that stay until their scan is deleted are not read under the claim lock.
func backfillShadowScanTasks(tx *gorm.DB, now time.Time) error {
	if err := tx.Exec(`UPDATE shadow_scan_tasks t SET status = 'done', finished_at = ?, claimed_until = NULL
		FROM shadow_scans s
		WHERE s.id = t.scan_id AND s.status NOT IN ('queued', 'running')
			AND (t.status = 'queued' OR t.status = 'running')
			AND t.id IN (
				SELECT o.id FROM shadow_scan_tasks o
				JOIN shadow_scans os ON os.id = o.scan_id AND os.status NOT IN ('queued', 'running')
				WHERE (o.status = 'queued' OR o.status = 'running')
				ORDER BY o.id
				FOR UPDATE OF o SKIP LOCKED
			)`, now).Error; err != nil {
		return fmt.Errorf("ending the tasks of finished scans: %w", err)
	}
	if err := tx.Exec(`UPDATE shadow_scans s SET results = '[]'::jsonb, updated_at = ?
		WHERE s.status = 'running' AND `+shadowScanNeedsTasks+`
			AND NOT EXISTS (
				SELECT 1 FROM jsonb_array_elements_text(s.connection_ids) AS c(id)
				WHERE NOT `+shadowConnectionFinished+`
			)`, now, now).Error; err != nil {
		return fmt.Errorf("resetting a finished scan to run again: %w", err)
	}
	if err := tx.Exec(`INSERT INTO shadow_scan_tasks
			(scan_id, ou_id, connection_id, status, attempts, claimed_until, created_at, started_at)
		SELECT s.id, s.ou_id, c.id,
			CASE WHEN s.status = 'running' THEN 'running' ELSE 'queued' END,
			CASE WHEN s.status = 'running' THEN s.attempts ELSE 0 END,
			CASE WHEN s.status = 'running' THEN s.claimed_until END,
			s.created_at + (c.n - 1) * INTERVAL '1 microsecond',
			CASE WHEN s.status = 'running' THEN s.started_at END
		FROM shadow_scans s
		CROSS JOIN LATERAL jsonb_array_elements_text(s.connection_ids) WITH ORDINALITY AS c(id, n)
		WHERE `+shadowScanNeedsTasks+` AND NOT `+shadowConnectionFinished+`
		ON CONFLICT (scan_id, connection_id) DO NOTHING`, now).Error; err != nil {
		return fmt.Errorf("queueing the connections of an older replica's scan: %w", err)
	}
	return nil
}

// pickShadowScanTasks picks up to limits.Slots of candidates (each org's in
// claim order) for orgs running as many tasks as running says. Each pick
// goes to the org with the fewest running tasks, then the one whose next
// task is oldest, and only while the org stays within its limit: OrgLimit,
// or OrgBusyLimit when it runs a task and another org with a task to claim
// runs none.
func pickShadowScanTasks(
	candidates []shadowTaskCandidate, running map[string]int, limits ShadowScanClaimLimits,
) []uuid.UUID {
	queues := map[string][]shadowTaskCandidate{}
	var orgs []string
	for _, c := range candidates {
		if _, ok := queues[c.OUID]; !ok {
			orgs = append(orgs, c.OUID)
		}
		queues[c.OUID] = append(queues[c.OUID], c)
	}
	var picked []uuid.UUID
	for len(picked) < limits.Slots {
		waiting := 0 // orgs with a task to claim and none running
		for _, org := range orgs {
			if len(queues[org]) > 0 && running[org] == 0 {
				waiting++
			}
		}
		best := ""
		for _, org := range orgs {
			q := queues[org]
			if len(q) == 0 {
				continue
			}
			limit := limits.OrgLimit
			if running[org] > 0 && waiting > 0 {
				limit = limits.OrgBusyLimit
			}
			if running[org] >= limit {
				continue
			}
			if best == "" || running[org] < running[best] ||
				(running[org] == running[best] && shadowCandidateBefore(q[0], queues[best][0])) {
				best = org
			}
		}
		if best == "" {
			break
		}
		picked = append(picked, queues[best][0].ID)
		queues[best] = queues[best][1:]
		running[best]++
	}
	return picked
}

// shadowCandidateBefore reports whether a has waited longer than b.
func shadowCandidateBefore(a, b shadowTaskCandidate) bool {
	if !a.CreatedAt.Equal(b.CreatedAt) {
		return a.CreatedAt.Before(b.CreatedAt)
	}
	return a.ID.String() < b.ID.String()
}

func (r *shadowAgentRepository) CancelPendingScan(
	ctx context.Context, ouID string, id uuid.UUID, now time.Time,
) (bool, error) {
	res := failPendingScans(r.db.WithContext(ctx), now, models.ShadowScanCancelledMessage,
		`s.ou_id = ? AND s.id = ?`, ouID, id)
	return res.RowsAffected > 0, res.Error
}

// failPendingScans fails the pending scans that match where (conditions on
// the scan s joined with AND, no top-level OR): each connection of a scan
// gets a failed result with message and no agents.
func failPendingScans(tx *gorm.DB, now time.Time, message, where string, args ...any) *gorm.DB {
	return tx.Exec(`UPDATE shadow_scans s
		SET status = ?, finished_at = ?, updated_at = ?,
			results = (
				SELECT COALESCE(jsonb_agg(jsonb_build_object(
					'connectionId', c.id, 'connectionName', COALESCE(sc.name, ''),
					'provider', COALESCE(sc.provider, ''), 'outcome', ?::text, 'message', ?::text,
					'findingsCount', 0, 'calls', '[]'::jsonb)), '[]'::jsonb)
				FROM jsonb_array_elements_text(s.connection_ids) AS c(id)
				LEFT JOIN shadow_connections sc ON sc.ou_id = s.ou_id AND sc.id::text = c.id
			)
		WHERE s.status = ? AND `+where,
		append([]any{
			models.ShadowScanFailed, now, now, models.ShadowScanFailed, message,
			models.ShadowScanPending,
		}, args...)...)
}

func (r *shadowAgentRepository) CancelActiveScan(
	ctx context.Context, ouID string, id uuid.UUID, now time.Time,
) (bool, error) {
	cancelled := false
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// The row lock orders the cancel with the worker's claim, progress
		// and finish, which all change only a queued or running scan.
		var scan models.ShadowScan
		if err := tx.Raw(`SELECT * FROM shadow_scans WHERE ou_id = ? AND id = ? AND status IN (?, ?) FOR UPDATE`,
			ouID, id, models.ShadowScanQueued, models.ShadowScanRunning).Scan(&scan).Error; err != nil {
			return fmt.Errorf("locking the scan: %w", err)
		}
		if scan.ID == uuid.Nil {
			return nil
		}
		var conns []models.ShadowConnection
		if err := tx.Where("ou_id = ? AND id::text IN ?", ouID, scan.ConnectionIDs).
			Find(&conns).Error; err != nil {
			return fmt.Errorf("listing the scan's connections: %w", err)
		}
		results, unfinished := FailUnfinishedScanResults(&scan, conns, models.ShadowConnectionCancelledMessage)
		if scan.Status == models.ShadowScanRunning && unfinished == 0 {
			// Every connection has finished, yet the scan runs: a task's
			// final result finishes its scan in the same transaction, so only
			// a replica from before scans were split into tasks, running the
			// scan whole, leaves this (during a rolling upgrade). It
			// finishes the scan.
			return nil
		}
		js, err := toJSON(results)
		if err != nil {
			return err
		}
		res := tx.Exec(`UPDATE shadow_scans SET status = ?, results = ?::jsonb, findings_count = ?, finished_at = ?,
				claimed_until = NULL, updated_at = ?
			WHERE ou_id = ? AND id = ? AND status IN (?, ?)`,
			models.ShadowScanFailed, js, ShadowResultsFindingsCount(results), now, now,
			ouID, id, models.ShadowScanQueued, models.ShadowScanRunning)
		if res.Error != nil {
			return fmt.Errorf("cancelling the scan: %w", res.Error)
		}
		cancelled = res.RowsAffected > 0
		// Its tasks end: their workers stop at their next check, and nothing
		// claims them again. They are locked in ID order first, the order a
		// lease renewal takes, so the two never deadlock.
		if err := lockShadowScanTasks(tx, `scan_id = ? AND status <> ?`, id, models.ShadowScanTaskDone); err != nil {
			return err
		}
		if err := tx.Exec(`UPDATE shadow_scan_tasks SET status = ?, finished_at = ?, claimed_until = NULL
			WHERE scan_id = ? AND status <> ?`,
			models.ShadowScanTaskDone, now, id, models.ShadowScanTaskDone).Error; err != nil {
			return fmt.Errorf("ending the scan's tasks: %w", err)
		}
		return nil
	})
	return cancelled, err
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

// shadowTaskRefValues is a VALUES list of tasks' IDs and attempts, with its
// arguments.
func shadowTaskRefValues(tasks []ShadowScanTaskRef) (string, []any) {
	args := make([]any, 0, 2*len(tasks))
	for _, t := range tasks {
		args = append(args, t.ID, t.Attempt)
	}
	return sqlValues("(?::uuid, ?::int)", len(tasks)), args
}

func (r *shadowAgentRepository) RenewScanTaskLeases(
	ctx context.Context, tasks []ShadowScanTaskRef, now, until time.Time,
) ([]uuid.UUID, error) {
	renewed := []uuid.UUID{}
	if len(tasks) == 0 {
		return renewed, nil
	}
	ids := make([]uuid.UUID, len(tasks))
	for i, t := range tasks {
		ids[i] = t.ID
	}
	values, args := shadowTaskRefValues(tasks)
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// The tasks are locked in ID order first, as a cancel locks a scan's
		// tasks: two tasks locked in opposite orders would deadlock.
		if err := lockShadowScanTasks(tx, `id IN ?`, ids); err != nil {
			return err
		}
		return tx.Raw(`UPDATE shadow_scan_tasks t SET claimed_until = ?
			FROM shadow_scans s, (VALUES `+values+`) AS k(id, attempts)
			WHERE t.id = k.id AND t.attempts = k.attempts AND t.status = ? AND t.claimed_until > ?
				AND s.id = t.scan_id AND s.status = ?
			RETURNING t.id`,
			append(append([]any{until}, args...), models.ShadowScanTaskRunning, now, models.ShadowScanRunning)...).
			Scan(&renewed).Error
	})
	return renewed, err
}

func (r *shadowAgentRepository) ReleaseScanTaskLease(
	ctx context.Context, task ShadowScanTaskRef, now time.Time,
) (bool, error) {
	// One task row is locked, so no lock order is needed.
	res := r.db.WithContext(ctx).Exec(`UPDATE shadow_scan_tasks t SET claimed_until = ?, releases = t.releases + 1
		FROM shadow_scans s
		WHERE t.id = ? AND t.attempts = ? AND t.status = ? AND t.claimed_until > ?
			AND s.id = t.scan_id AND s.status = ?`,
		now, task.ID, task.Attempt, models.ShadowScanTaskRunning, now, models.ShadowScanRunning)
	if res.Error != nil {
		return false, fmt.Errorf("releasing the task's lease: %w", res.Error)
	}
	return res.RowsAffected > 0, nil
}

// lockShadowScanTasks locks the scan tasks that match where, in ID order:
// the order every writer of several tasks takes them in.
func lockShadowScanTasks(tx *gorm.DB, where string, args ...any) error {
	var locked []uuid.UUID
	if err := tx.Raw(`SELECT id FROM shadow_scan_tasks WHERE `+where+` ORDER BY id FOR UPDATE`, args...).
		Scan(&locked).Error; err != nil {
		return fmt.Errorf("locking the scan's tasks: %w", err)
	}
	return nil
}

func (r *shadowAgentRepository) LiveScanTasks(ctx context.Context, tasks []ShadowScanTaskRef) ([]uuid.UUID, error) {
	live := []uuid.UUID{}
	if len(tasks) == 0 {
		return live, nil
	}
	values, args := shadowTaskRefValues(tasks)
	err := r.db.WithContext(ctx).Raw(`SELECT t.id FROM shadow_scan_tasks t
		JOIN (VALUES `+values+`) AS k(id, attempts) ON t.id = k.id AND t.attempts = k.attempts
		JOIN shadow_scans s ON s.id = t.scan_id AND s.status = ?
		WHERE t.status = ?`,
		append(args, models.ShadowScanRunning, models.ShadowScanTaskRunning)...).Scan(&live).Error
	return live, err
}

// lockRunningScanTask locks task's scan and then the task (the order every
// writer of a running scan's tasks takes), when the scan is running (and of
// org ouID, unless it is empty) and the task still runs under its claim. It
// returns the scan, the task's connection ID, and false when either is not
// running.
func lockRunningScanTask(tx *gorm.DB, ouID string, task ShadowScanTaskRef) (*models.ShadowScan, string, bool, error) {
	var scan models.ShadowScan
	q := `SELECT * FROM shadow_scans WHERE id = ? AND status = ? FOR UPDATE`
	args := []any{task.ScanID, models.ShadowScanRunning}
	if ouID != "" {
		q = `SELECT * FROM shadow_scans WHERE id = ? AND status = ? AND ou_id = ? FOR UPDATE`
		args = append(args, ouID)
	}
	if err := tx.Raw(q, args...).Scan(&scan).Error; err != nil {
		return nil, "", false, fmt.Errorf("locking the scan: %w", err)
	}
	if scan.ID == uuid.Nil {
		return nil, "", false, nil
	}
	var connIDs []string
	if err := tx.Raw(`SELECT connection_id FROM shadow_scan_tasks
			WHERE id = ? AND scan_id = ? AND status = ? AND attempts = ? FOR UPDATE`,
		task.ID, task.ScanID, models.ShadowScanTaskRunning, task.Attempt).Scan(&connIDs).Error; err != nil {
		return nil, "", false, fmt.Errorf("locking the task: %w", err)
	}
	if len(connIDs) == 0 {
		return nil, "", false, nil
	}
	return &scan, connIDs[0], true, nil
}

func (r *shadowAgentRepository) UpdateScanTaskProgress(
	ctx context.Context, task ShadowScanTaskRef, result models.ShadowScanConnectionResult,
) (bool, error) {
	written := false
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		scan, connID, ok, err := lockRunningScanTask(tx, "", task)
		if err != nil || !ok {
			return err
		}
		js, err := toJSON(scanResultsWith(scan, slices.Index(scan.ConnectionIDs, connID), result, result.FindingsCount))
		if err != nil {
			return err
		}
		if err := tx.Exec(`UPDATE shadow_scans SET results = ?::jsonb, updated_at = ? WHERE id = ?`,
			js, time.Now().UTC().Truncate(time.Microsecond), scan.ID).Error; err != nil {
			return fmt.Errorf("recording the progress: %w", err)
		}
		written = true
		return nil
	})
	return written, err
}

func (r *shadowAgentRepository) FinishScanTask(ctx context.Context, in ShadowConnectionApply) (ShadowScanTaskFinish, error) {
	if in.Task == nil || in.Result == nil {
		return ShadowScanTaskFinish{}, errors.New("finishing a scan task needs the task and its connection's result")
	}
	// An agent that cannot be encoded fails the write after the scan's checks,
	// so a scan that is no longer running still reports that.
	rows, prepErr := prepareShadowApply(&in)
	var out ShadowScanTaskFinish
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		out = ShadowScanTaskFinish{}
		// The scan's row lock orders this with a cancel, the other tasks'
		// finishes and a take-over: after a cancel or a take-over nothing is
		// written, and only the last task to finish finishes the scan.
		scan, connID, ok, err := lockRunningScanTask(tx, in.OUID, *in.Task)
		if err != nil {
			return err
		}
		if !ok {
			return utils.ErrShadowScanNotRunning
		}
		if prepErr != nil {
			return prepErr
		}
		apply, result := in, *in.Result
		keep := rows
		if in.MaxScanAgents > 0 {
			// The scan keeps at most MaxScanAgents across its connections,
			// which may run on other replicas: what this one keeps is what
			// the others left.
			left := max(in.MaxScanAgents-shadowOtherFindings(scan.Results, connID), 0)
			// Duplicates are written once, so only the agents left after
			// de-duplication count against the limit.
			if len(keep.findings) > left {
				keep.findings = keep.findings[:min(len(keep.findings), left)]
				keep.count = len(keep.findings)
				apply.Complete = false // the agents left out are not gone
				if in.OverLimitResult != nil {
					result = *in.OverLimitResult
				}
				out.LimitReached = true
			}
		}
		n, err := applyConnectionResult(tx, apply, keep)
		if err != nil {
			return err
		}
		out.Written = n
		results := scanResultsWith(scan, slices.Index(scan.ConnectionIDs, connID), result, n)
		now := time.Now().UTC().Truncate(time.Microsecond)
		if err := tx.Exec(`UPDATE shadow_scan_tasks SET status = ?, finished_at = ?, claimed_until = NULL WHERE id = ?`,
			models.ShadowScanTaskDone, now, in.Task.ID).Error; err != nil {
			return fmt.Errorf("ending the task: %w", err)
		}
		var left int64
		if err := tx.Raw(`SELECT COUNT(*) FROM shadow_scan_tasks WHERE scan_id = ? AND status <> ?`,
			scan.ID, models.ShadowScanTaskDone).Scan(&left).Error; err != nil {
			return fmt.Errorf("counting the scan's tasks: %w", err)
		}
		js, err := toJSON(results)
		if err != nil {
			return err
		}
		if left > 0 {
			if err := tx.Exec(`UPDATE shadow_scans SET results = ?::jsonb, updated_at = ? WHERE id = ?`,
				js, now, scan.ID).Error; err != nil {
				return fmt.Errorf("recording the connection's result: %w", err)
			}
			return nil
		}
		status, total := ShadowScanFinalStatus(results), ShadowResultsFindingsCount(results)
		if err := tx.Exec(`UPDATE shadow_scans SET status = ?, results = ?::jsonb, findings_count = ?, finished_at = ?,
				claimed_until = NULL, updated_at = ?
			WHERE id = ?`, status, js, total, now, now, scan.ID).Error; err != nil {
			return fmt.Errorf("finishing the scan: %w", err)
		}
		out.ScanFinished, out.ScanStatus, out.ScanFindings = true, status, total
		return nil
	})
	return out, err
}

// shadowOtherFindings is how many agents the connections of results other
// than connID saved.
func shadowOtherFindings(results []models.ShadowScanConnectionResult, connID string) int {
	n := 0
	for _, r := range results {
		if r.ConnectionID != connID {
			n += r.FindingsCount
		}
	}
	return n
}

// ShadowScanFinalStatus is the status of a cloud scan whose connections
// ended with results: succeeded when every connection is ok or skipped,
// failed when none is ok, skipped or partial, partial otherwise.
func ShadowScanFinalStatus(results []models.ShadowScanConnectionResult) string {
	okCount, failCount := 0, 0
	for _, r := range results {
		switch r.Outcome {
		case models.ShadowCallOK, models.ShadowCallSkipped:
			okCount++
		case models.ShadowScanPartial:
		default:
			failCount++
		}
	}
	switch {
	case okCount == len(results):
		return models.ShadowScanSucceeded
	case failCount == len(results):
		return models.ShadowScanFailed
	default:
		return models.ShadowScanPartial
	}
}

// ---- scan results ----

func (r *shadowAgentRepository) ApplyConnectionResult(ctx context.Context, in ShadowConnectionApply) (int, error) {
	rows, err := prepareShadowApply(&in)
	if err != nil {
		return 0, err
	}
	written := 0
	err = r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		n, err := applyConnectionResult(tx, in, rows)
		written = n
		return err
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

// shadowWriteBatch is how many rows one statement of applyConnectionResult
// writes. Postgres takes at most 65535 parameters a statement; a finding row
// takes 20.
const shadowWriteBatch = 500

// shadowApplyRows is a connection's scan ready for applyConnectionResult:
// its agents deduplicated and their JSON encoded, so the transaction runs
// only SQL.
type shadowApplyRows struct {
	// count is how many agents the scan found, duplicates included.
	count    int
	findings []shadowFindingRow
}

// shadowFindingRow is one agent to write. f and each signal's s point into
// the ShadowConnectionApply the row was prepared from, so a shift of its
// times after that (afterLatestSighting) is what gets written.
type shadowFindingRow struct {
	f       *models.ShadowFinding
	owner   string
	attrs   string
	signals []shadowSignalRow
}

type shadowSignalRow struct {
	s        *models.ShadowFindingSignal
	observed string
}

// shadowFindingKey is a finding's identity within its connection.
type shadowFindingKey struct{ kind, externalID string }

// shadowAgentKey is an agent's identity across the org's connections.
type shadowAgentKey struct{ provider, kind, externalID string }

// prepareShadowApply encodes in's agents for applyConnectionResult. One
// statement cannot write a row twice, so an agent listed twice becomes one
// row with the later listing's fields and the evidence of both, and two
// pieces of an agent's evidence with the same code and source become the
// later one: what writing them one after another leaves.
func prepareShadowApply(in *ShadowConnectionApply) (shadowApplyRows, error) {
	rows := shadowApplyRows{count: len(in.Findings), findings: make([]shadowFindingRow, 0, len(in.Findings))}
	pos := make(map[shadowFindingKey]int, len(in.Findings))
	for i := range in.Findings {
		fi := &in.Findings[i]
		owner, err := ownerHintJSON(fi.Finding.OwnerHint)
		if err != nil {
			return rows, err
		}
		attrs, err := toJSON(nonNilMap(fi.Finding.Attributes))
		if err != nil {
			return rows, err
		}
		signals := make([]shadowSignalRow, 0, len(fi.Signals))
		for j := range fi.Signals {
			observed, err := toJSON(nonNilMap(fi.Signals[j].Observed))
			if err != nil {
				return rows, err
			}
			signals = append(signals, shadowSignalRow{s: &fi.Signals[j], observed: observed})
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
			r.f, r.owner, r.attrs = &merged, owner, attrs
			r.signals = append(r.signals, signals...)
			continue
		}
		pos[key] = len(rows.findings)
		rows.findings = append(rows.findings, shadowFindingRow{f: &fi.Finding, owner: owner, attrs: attrs, signals: signals})
	}
	for k := range rows.findings {
		rows.findings[k].signals = lastShadowSignals(rows.findings[k].signals)
	}
	return rows, nil
}

// lastShadowSignals keeps the last of the signals with the same code and
// source.
func lastShadowSignals(signals []shadowSignalRow) []shadowSignalRow {
	type key struct{ code, source string }
	pos := make(map[key]int, len(signals))
	out := signals[:0:0]
	for _, s := range signals {
		k := key{code: s.s.Code, source: s.s.Source}
		if i, ok := pos[k]; ok {
			out[i] = s
			continue
		}
		pos[k] = len(out)
		out = append(out, s)
	}
	return out
}

// sqlValues returns n copies of row, comma-separated: the VALUES list of a
// multi-row insert.
func sqlValues(row string, n int) string {
	return strings.TrimSuffix(strings.Repeat(row+", ", n), ", ")
}

// applyConnectionResult writes one connection's scan in tx, rows being in's
// agents from prepareShadowApply, and returns how many agents it wrote.
func applyConnectionResult(tx *gorm.DB, in ShadowConnectionApply, rows shadowApplyRows) (int, error) {
	ids := make(map[shadowFindingKey]uuid.UUID, len(rows.findings))
	for start := 0; start < len(rows.findings); start += shadowWriteBatch {
		chunk := rows.findings[start:min(start+shadowWriteBatch, len(rows.findings))]
		if err := writeShadowFindings(tx, in, chunk, ids); err != nil {
			return 0, err
		}
	}
	var scanID *uuid.UUID
	if in.ScanID != uuid.Nil {
		scanID = &in.ScanID
	}
	const signalRow = `(?, ?, ?, ?, ?::jsonb, ?, ?)`
	args := make([]any, 0, 7*shadowWriteBatch)
	n := 0
	flush := func() error {
		if n == 0 {
			return nil
		}
		err := tx.Exec(`
			INSERT INTO shadow_finding_signals (ou_id, finding_id, code, source, observed, scan_id, detected_at)
			VALUES `+sqlValues(signalRow, n)+`
			ON CONFLICT (finding_id, code, source) DO UPDATE SET
				observed = EXCLUDED.observed, scan_id = EXCLUDED.scan_id, detected_at = EXCLUDED.detected_at`,
			args...).Error
		args, n = args[:0], 0
		if err != nil {
			return fmt.Errorf("writing evidence: %w", err)
		}
		return nil
	}
	for _, r := range rows.findings {
		id := ids[shadowFindingKey{kind: r.f.Kind, externalID: r.f.ExternalID}]
		for _, s := range r.signals {
			args = append(args, in.OUID, id, s.s.Code, s.s.Source, s.observed, scanID, s.s.DetectedAt)
			if n++; n == shadowWriteBatch {
				if err := flush(); err != nil {
					return 0, err
				}
			}
		}
	}
	if err := flush(); err != nil {
		return 0, err
	}
	if !in.Complete {
		return rows.count, nil
	}
	if err := markShadowAgentsGone(tx, in); err != nil {
		return 0, err
	}
	return rows.count, nil
}

// markShadowAgentsGone marks the agents of in's connection that in's scan
// did not see (last seen before in.ScanStartedAt) as no longer present, and
// removes their evidence it did not see, outside in.UnfinishedScopes. Call
// it only when in.Complete.
func markShadowAgentsGone(tx *gorm.DB, in ShadowConnectionApply) error {
	// Every listing succeeded: an agent this scan did not return is no
	// longer listed by the platform (or no longer in the connection's
	// scope), and evidence this scan did not see again is gone. Agents
	// of a scope the scan could not finish (a repository a source code
	// scan failed on) keep their presence and evidence.
	skipScopes, skipArgs := "", []any{}
	if len(in.UnfinishedScopes) > 0 {
		skipScopes, skipArgs = " AND f.scope NOT IN ?", []any{in.UnfinishedScopes}
	}
	// An agent no longer listed keeps only its name, scope, sightings and
	// onboarding link, and loses its evidence.
	if err := tx.Exec(`UPDATE shadow_findings f SET present = FALSE, `+shadowNotLiveFields+`, updated_at = NOW()
		WHERE f.ou_id = ? AND f.connection_id = ? AND f.present AND f.last_seen_at < ?`+skipScopes,
		append([]any{in.OUID, in.ConnectionID, in.ScanStartedAt}, skipArgs...)...).Error; err != nil {
		return fmt.Errorf("marking agents no longer listed: %w", err)
	}
	// A statement of its own, so it sees evidence that a transaction the
	// update above waited for wrote and committed meanwhile.
	if err := tx.Exec(`DELETE FROM shadow_finding_signals s USING shadow_findings f
		WHERE s.finding_id = f.id AND f.ou_id = ? AND f.connection_id = ? AND NOT f.present`,
		in.OUID, in.ConnectionID).Error; err != nil {
		return fmt.Errorf("removing the evidence of agents no longer listed: %w", err)
	}
	if err := tx.Exec(`DELETE FROM shadow_finding_signals s USING shadow_findings f
		WHERE s.finding_id = f.id AND f.ou_id = ? AND f.connection_id = ? AND f.present
			AND s.source <> ? AND s.detected_at < ?`+skipScopes,
		append([]any{in.OUID, in.ConnectionID, ShadowCorrelationSource, in.ScanStartedAt}, skipArgs...)...).Error; err != nil {
		return fmt.Errorf("removing evidence no longer seen: %w", err)
	}
	// An agent whose scans were all deleted while it was live is listed by
	// no scan once it is gone, so no page would show it: remove it now.
	// Scoped to the connection, so parallel scans of the org's other
	// connections never wait on each other's agents.
	return removeUnlistedFindings(tx, in.OUID, in.ConnectionID)
}

// shadowNotLiveFields is the SET list that clears what a finding that is no
// longer live (gone or deleted) does not keep: its state, owner, attributes,
// relations and creation time at the platform. Its identity, name, scope,
// sightings and scan links are kept, and so is a code agent's reviewedBy
// attribute, so a scan's list still marks the agents AI review confirmed.
const shadowNotLiveFields = `state = '', owner_hint = '{}'::jsonb,
	attributes = jsonb_strip_nulls(jsonb_build_object('reviewedBy', attributes->'reviewedBy')),
	related = '[]'::jsonb, provider_created_at = NULL`

// writeShadowFindings writes chunk, at most shadowWriteBatch agents of one
// connection's scan with distinct (kind, external ID), links them to the
// scan, and adds their IDs to ids. A deleted agent the scan lists comes back
// as a new one: first seen now, with the onboarding link a new finding of it
// starts with.
func writeShadowFindings(
	tx *gorm.DB, in ShadowConnectionApply, chunk []shadowFindingRow, ids map[shadowFindingKey]uuid.UUID,
) error {
	links, err := shadowAgentOnboardings(tx, in.OUID, chunk)
	if err != nil {
		return fmt.Errorf("reading the agents' onboarding: %w", err)
	}
	now := in.ScanStartedAt
	args := make([]any, 0, 18*len(chunk))
	for _, r := range chunk {
		f := r.f
		link := links[shadowAgentKey{provider: f.Provider, kind: f.Kind, externalID: f.ExternalID}]
		args = append(args, in.OUID, in.ConnectionID, f.Provider, f.Kind, f.ExternalID, f.DisplayName, f.Scope, f.State,
			r.owner, r.attrs, f.ProviderCreatedAt, now, now, in.ScanID,
			link.LinkedProject, link.LinkedAgent, link.OnboardedAt, link.OnboardedBy)
	}
	var written []struct {
		ID         uuid.UUID `gorm:"column:id"`
		Kind       string    `gorm:"column:kind"`
		ExternalID string    `gorm:"column:external_id"`
	}
	const findingRow = `(?, ?, ?, ?, ?, ?, ?, ?, ?::jsonb, ?::jsonb, ?, ?, ?, ?, TRUE, '[]'::jsonb, ?, ?, ?, ?)`
	err = tx.Raw(`
		INSERT INTO shadow_findings (ou_id, connection_id, provider, kind, external_id, display_name, scope, state,
			owner_hint, attributes, provider_created_at, first_seen_at, last_seen_at, last_scan_id, present, related,
			linked_project, linked_agent, onboarded_at, onboarded_by)
		VALUES `+sqlValues(findingRow, len(chunk))+`
		ON CONFLICT (ou_id, connection_id, kind, external_id) DO UPDATE SET
			display_name = EXCLUDED.display_name,
			scope = EXCLUDED.scope,
			state = EXCLUDED.state,
			owner_hint = EXCLUDED.owner_hint,
			attributes = EXCLUDED.attributes,
			provider_created_at = COALESCE(EXCLUDED.provider_created_at, shadow_findings.provider_created_at),
			first_seen_at = CASE WHEN shadow_findings.deleted_at IS NULL
				THEN shadow_findings.first_seen_at ELSE EXCLUDED.first_seen_at END,
			last_seen_at = EXCLUDED.last_seen_at,
			last_scan_id = EXCLUDED.last_scan_id,
			present = TRUE,
			linked_project = CASE WHEN shadow_findings.deleted_at IS NULL
				THEN shadow_findings.linked_project ELSE EXCLUDED.linked_project END,
			linked_agent = CASE WHEN shadow_findings.deleted_at IS NULL
				THEN shadow_findings.linked_agent ELSE EXCLUDED.linked_agent END,
			onboarded_at = CASE WHEN shadow_findings.deleted_at IS NULL
				THEN shadow_findings.onboarded_at ELSE EXCLUDED.onboarded_at END,
			onboarded_by = CASE WHEN shadow_findings.deleted_at IS NULL
				THEN shadow_findings.onboarded_by ELSE EXCLUDED.onboarded_by END,
			deleted_at = NULL,
			updated_at = NOW()
		RETURNING id, kind, external_id`, args...).Scan(&written).Error
	if err != nil {
		return fmt.Errorf("writing findings: %w", err)
	}
	if len(written) != len(chunk) {
		return fmt.Errorf("writing findings: wrote %d of %d", len(written), len(chunk))
	}
	args = args[:0]
	for _, w := range written {
		ids[shadowFindingKey{kind: w.Kind, externalID: w.ExternalID}] = w.ID
		args = append(args, in.OUID, in.ScanID, w.ID)
	}
	if err := tx.Exec(`INSERT INTO shadow_scan_findings (ou_id, scan_id, finding_id) VALUES `+
		sqlValues(`(?, ?, ?)`, len(written))+` ON CONFLICT DO NOTHING`, args...).Error; err != nil {
		return fmt.Errorf("recording the scan's findings: %w", err)
	}
	return nil
}

// shadowAgentOnboardings returns, for each agent of chunk that is onboarded,
// the onboarding link a new finding of it starts with: the link the same
// agent already has through another connection (the earliest onboarding), so
// an onboarded agent stays onboarded when another connection finds it. A
// finding that exists already keeps its own link: the upsert does not change
// it, unless the finding was deleted. A deleted finding has no link to give.
func shadowAgentOnboardings(
	tx *gorm.DB, ouID string, chunk []shadowFindingRow,
) (map[shadowAgentKey]models.ShadowFinding, error) {
	args := make([]any, 0, 1+3*len(chunk))
	args = append(args, ouID)
	for _, r := range chunk {
		args = append(args, r.f.Provider, r.f.Kind, r.f.ExternalID)
	}
	var found []models.ShadowFinding
	if err := tx.Raw(`SELECT DISTINCT ON (provider, kind, external_id) provider, kind, external_id,
			linked_project, linked_agent, onboarded_at, onboarded_by
		FROM shadow_findings
		WHERE ou_id = ? AND linked_agent <> '' AND deleted_at IS NULL AND (provider, kind, external_id) IN (`+
		sqlValues(`(?, ?, ?)`, len(chunk))+`)
		ORDER BY provider, kind, external_id, onboarded_at`, args...).Scan(&found).Error; err != nil {
		return nil, err
	}
	links := make(map[shadowAgentKey]models.ShadowFinding, len(found))
	for _, f := range found {
		links[shadowAgentKey{provider: f.Provider, kind: f.Kind, externalID: f.ExternalID}] = f
	}
	return links, nil
}

func (r *shadowAgentRepository) PublishScanResults(ctx context.Context, in ShadowScanPublish) (int, error) {
	// Everything that needs no database is done before the locks are taken.
	ap := in.Apply
	rows, prepErr := prepareShadowApply(&ap)
	filters, err := shadowNewerScanFilters(ap.ConnectionID)
	if err != nil {
		return 0, err
	}
	result := in.Result
	result.FindingsCount = rows.count
	results, err := toJSON([]models.ShadowScanConnectionResult{result})
	if err != nil {
		return 0, err
	}
	written := 0
	err = r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// The connection first: publishes of one connection queue here, so
		// the newer-scan check below sees every publish committed before.
		var conn models.ShadowConnection
		if err := tx.Raw(`SELECT * FROM shadow_connections WHERE ou_id = ? AND id = ? FOR UPDATE`,
			ap.OUID, ap.ConnectionID).Scan(&conn).Error; err != nil {
			return fmt.Errorf("locking the connection: %w", err)
		}
		if conn.ID == uuid.Nil {
			// A delete of the connection that committed while this publish
			// waited failed the scan: say so, as a later publish would.
			var scan models.ShadowScan
			if err := tx.Raw(`SELECT * FROM shadow_scans WHERE ou_id = ? AND id = ?`,
				ap.OUID, ap.ScanID).Scan(&scan).Error; err != nil {
				return fmt.Errorf("reading the scan: %w", err)
			}
			if scan.ID != uuid.Nil {
				if err := ShadowScanNotPendingError(&scan); err != nil {
					return err
				}
			}
			return gorm.ErrRecordNotFound
		}
		var scan models.ShadowScan
		if err := tx.Raw(`SELECT * FROM shadow_scans WHERE ou_id = ? AND id = ? FOR UPDATE`,
			ap.OUID, ap.ScanID).Scan(&scan).Error; err != nil {
			return fmt.Errorf("locking the scan: %w", err)
		}
		if scan.ID == uuid.Nil {
			return gorm.ErrRecordNotFound
		}
		if scan.Status == models.ShadowScanPending || (in.Part != nil && ShadowScanPublished(&scan)) {
			var prevPart *models.ShadowScanPart
			if in.Part != nil {
				prevPart = scan.Part(in.Part.Part)
			}
			repeat, err := ShadowScanPartCheck(&scan, prevPart, in.Part)
			if err != nil || repeat {
				// A repeat of a part received before (sent again while the
				// first one was being saved) writes nothing.
				return err
			}
		}
		if err := ShadowScanNotPendingError(&scan); err != nil {
			return err
		}
		if !in.TokenExpiredCreatedBy.IsZero() && !scan.CreatedAt.After(in.TokenExpiredCreatedBy) {
			return utils.ErrShadowScanTokenExpired
		}
		// A newer scan that expired, was cancelled or was superseded
		// published nothing, so it does not stop this one.
		var newer bool
		if err := tx.Raw(`SELECT EXISTS (SELECT 1 FROM shadow_scans
			WHERE ou_id = ? AND id <> ? AND connection_ids @> ?::jsonb AND created_at > ?
				AND status IN (?, ?, ?) AND finished_at IS NOT NULL
				AND NOT (results @> ?::jsonb) AND NOT (results @> ?::jsonb) AND NOT (results @> ?::jsonb))`,
			ap.OUID, ap.ScanID, filters.connIDs, scan.CreatedAt,
			models.ShadowScanSucceeded, models.ShadowScanPartial, models.ShadowScanFailed,
			filters.expired, filters.cancelled, filters.superseded,
		).Scan(&newer).Error; err != nil {
			return fmt.Errorf("checking for a newer scan: %w", err)
		}
		if newer {
			return utils.ErrShadowScanSuperseded
		}
		// This scan is now the newer scan that refuses the publish of every
		// older pending scan of the connection (the check above), so those
		// end here instead of waiting for results forever. Scans are locked
		// before agents, as the scan deletes do.
		if err := failPendingScans(tx, in.FinishedAt, models.ShadowScanSupersededMessage,
			`s.ou_id = ? AND s.id <> ? AND s.connection_ids @> ?::jsonb AND s.created_at < ?`,
			ap.OUID, ap.ScanID, filters.connIDs, scan.CreatedAt).Error; err != nil {
			return fmt.Errorf("failing the older pending scans: %w", err)
		}
		if prepErr != nil {
			return prepErr
		}
		if in.Part != nil {
			n, err := savePublishedPart(tx, &scan, in, rows)
			written = n
			return err
		}
		n, err := applyConnectionResult(tx, ap, rows)
		if err != nil {
			return err
		}
		written = n
		return tx.Exec(`UPDATE shadow_scans SET status = ?, results = ?::jsonb, findings_count = ?,
				started_at = COALESCE(started_at, created_at), finished_at = ?, claimed_until = NULL, updated_at = NOW(),
				publish_body_sha256 = ?
			WHERE ou_id = ? AND id = ?`,
			in.Status, results, n, in.FinishedAt, in.BodySHA256, ap.OUID, ap.ScanID).Error
	})
	return written, err
}

// savePublishedPart saves one part of a scan's results in tx, scan being
// locked, and returns how many agents it wrote. Its agents are saved without
// marking any agent as gone, and the part is recorded with what it shares
// with the other parts. When it is the last part to arrive, the scan
// finishes as a publish of the whole results would: the agents its scan did
// not see are marked as gone (when in.Apply.Complete). Every part's agents
// were seen at the scan's start (in.Apply.ScanStartedAt), so none of them
// is marked.
func savePublishedPart(tx *gorm.DB, scan *models.ShadowScan, in ShadowScanPublish, rows shadowApplyRows) (int, error) {
	p := in.Part
	partApply := in.Apply
	partApply.Complete = false
	n, err := applyConnectionResult(tx, partApply, rows)
	if err != nil {
		return 0, err
	}
	// The scan is locked, so its parts list is the one in the database, and
	// ShadowScanPartCheck refused a part with this number received before.
	parts := append(append([]models.ShadowScanPart{}, scan.Parts...), models.ShadowScanPart{
		Part: p.Part, BodySHA256: p.BodySHA256, FindingsCount: n, ReceivedAt: in.FinishedAt,
	})
	partsJSON, err := toJSON(parts)
	if err != nil {
		return 0, err
	}
	total := scan.FindingsCount + n
	if len(parts) < p.Parts {
		if err := tx.Exec(`UPDATE shadow_scans SET findings_count = ?, parts_total = ?, results_id = ?,
				coverage_sha256 = ?, parts = ?::jsonb, updated_at = NOW()
			WHERE ou_id = ? AND id = ?`,
			total, p.Parts, p.ResultsID, p.CoverageSHA256, partsJSON, in.Apply.OUID, in.Apply.ScanID).Error; err != nil {
			return 0, fmt.Errorf("recording the part on the scan: %w", err)
		}
		return n, nil
	}
	// Every part is in.
	if in.Apply.Complete {
		if err := markShadowAgentsGone(tx, in.Apply); err != nil {
			return 0, err
		}
	}
	result := in.Result
	result.FindingsCount = total
	results, err := toJSON([]models.ShadowScanConnectionResult{result})
	if err != nil {
		return 0, err
	}
	if err := tx.Exec(`UPDATE shadow_scans SET status = ?, results = ?::jsonb, findings_count = ?,
			started_at = COALESCE(started_at, created_at), finished_at = ?, claimed_until = NULL, updated_at = NOW(),
			parts_total = ?, results_id = ?, coverage_sha256 = ?, parts = ?::jsonb
		WHERE ou_id = ? AND id = ?`,
		in.Status, results, total, in.FinishedAt, p.Parts, p.ResultsID, p.CoverageSHA256, partsJSON,
		in.Apply.OUID, in.Apply.ScanID).Error; err != nil {
		return 0, fmt.Errorf("finishing the scan: %w", err)
	}
	return n, nil
}

// ShadowScanPartCheck checks a publish to scan, pending or finished with its
// results, against the parts of results scan received before. part is the
// publish's part (nil for results in one body), and prev the part received
// before with the same number, if any. Results in one body are refused once
// scan has received parts. A part is refused unless it is from the same run,
// with the same number of parts and coverage, as the first part received
// (ErrShadowScanPartMismatch). A part received before with the same body is
// a repeat (true), and with another body refused (ErrShadowScanPartConflict).
func ShadowScanPartCheck(scan *models.ShadowScan, prev *models.ShadowScanPart, part *ShadowScanPartPublish) (bool, error) {
	mismatch := func(msg string) error {
		return &utils.ShadowScanPartError{Sentinel: utils.ErrShadowScanPartMismatch, Message: msg}
	}
	const onePart = " Upload the part files of one run of the scan command."
	if part == nil {
		if scan.PartsTotal != nil {
			return false, mismatch("These results are from another run of this scan: it is receiving its " +
				"results in parts." + onePart)
		}
		return false, nil
	}
	if scan.PartsTotal != nil {
		switch {
		case scan.ResultsID == nil || *scan.ResultsID != part.ResultsID:
			return false, mismatch("These results are from another run of this scan than the parts " +
				"received before." + onePart)
		case *scan.PartsTotal != part.Parts:
			return false, mismatch(fmt.Sprintf("These results say a different number of parts (%d) than "+
				"the parts of this scan received before (%d).%s", part.Parts, *scan.PartsTotal, onePart))
		case subtle.ConstantTimeCompare(scan.CoverageSHA256, part.CoverageSHA256) != 1:
			return false, mismatch("These results list different repositories than the parts of this scan " +
				"received before." + onePart)
		}
	}
	if prev == nil {
		return false, nil
	}
	if len(part.BodySHA256) > 0 && subtle.ConstantTimeCompare(prev.BodySHA256, part.BodySHA256) == 1 {
		return true, nil
	}
	return false, &utils.ShadowScanPartError{
		Sentinel: utils.ErrShadowScanPartConflict,
		Message:  fmt.Sprintf("Part %d of this scan was already uploaded with different results.", part.Part),
	}
}

// shadowScanFilters are the JSON arguments of the newer-scan check of a
// publish to one connection.
type shadowScanFilters struct {
	// connIDs matches the scans of the connection.
	connIDs string
	// expired, cancelled and superseded match the results of a scan that
	// ended without results.
	expired, cancelled, superseded string
}

func shadowNewerScanFilters(connectionID uuid.UUID) (shadowScanFilters, error) {
	var f shadowScanFilters
	var err error
	if f.connIDs, err = toJSON([]string{connectionID.String()}); err != nil {
		return f, err
	}
	if f.expired, err = toJSON([]map[string]string{{"message": models.ShadowScanExpiredMessage}}); err != nil {
		return f, err
	}
	if f.cancelled, err = toJSON([]map[string]string{{"message": models.ShadowScanCancelledMessage}}); err != nil {
		return f, err
	}
	f.superseded, err = toJSON([]map[string]string{{"message": models.ShadowScanSupersededMessage}})
	return f, err
}

// afterLatestSighting moves an upload's times just after the latest time
// an agent of its connection was seen, so the agents an upload lists are
// always seen after those of the uploads before it, even one saved in the
// same microsecond.
func afterLatestSighting(tx *gorm.DB, scan *models.ShadowScan, in *ShadowConnectionApply) error {
	var latest sql.NullTime
	if err := tx.Raw(`SELECT MAX(last_seen_at) FROM shadow_findings WHERE ou_id = ? AND connection_id = ?`,
		in.OUID, in.ConnectionID).Scan(&latest).Error; err != nil {
		return fmt.Errorf("reading the latest sighting: %w", err)
	}
	if !latest.Valid || in.ScanStartedAt.After(latest.Time) {
		return nil
	}
	shift := latest.Time.Sub(in.ScanStartedAt) + time.Microsecond
	moved := func(t *time.Time) *time.Time {
		if t == nil {
			return nil
		}
		m := t.Add(shift)
		return &m
	}
	in.ScanStartedAt = in.ScanStartedAt.Add(shift)
	// Its evidence too, so it is detected when the upload started.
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
		// The connection first: uploads of one connection queue here, so
		// afterLatestSighting sees every upload committed before.
		var conn models.ShadowConnection
		if err := tx.Raw(`SELECT * FROM shadow_connections WHERE ou_id = ? AND id = ? FOR UPDATE`,
			in.OUID, in.ConnectionID).Scan(&conn).Error; err != nil {
			return fmt.Errorf("locking the connection: %w", err)
		}
		if conn.ID == uuid.Nil {
			return gorm.ErrRecordNotFound
		}
		if err := afterLatestSighting(tx, scan, &in); err != nil {
			return err
		}
		if scan.Results == nil {
			scan.Results = []models.ShadowScanConnectionResult{}
		}
		if scan.UpdatedAt.IsZero() {
			scan.UpdatedAt = scan.CreatedAt
		}
		if err := tx.Create(scan).Error; err != nil {
			return fmt.Errorf("recording the scan: %w", err)
		}
		if prepErr != nil {
			return prepErr
		}
		n, err := applyConnectionResult(tx, in, rows)
		if err != nil {
			return err
		}
		// The agents this file lists keep only its evidence (and correlation):
		// an agent an earlier file listed in another format loses that file's.
		// Their evidence from this upload was detected at in.ScanStartedAt.
		if err := tx.Exec(`DELETE FROM shadow_finding_signals s USING shadow_scan_findings sf
			WHERE sf.ou_id = ? AND sf.scan_id = ? AND s.ou_id = sf.ou_id AND s.finding_id = sf.finding_id
				AND s.source <> ? AND s.detected_at < ?`,
			in.OUID, in.ScanID, ShadowCorrelationSource, in.ScanStartedAt).Error; err != nil {
			return fmt.Errorf("removing the listed agents' older evidence: %w", err)
		}
		written = n
		for i := range scan.Results {
			if scan.Results[i].ConnectionID == in.ConnectionID.String() {
				scan.Results[i].FindingsCount = n
			}
		}
		scan.FindingsCount = n
		results, err := toJSON(scan.Results)
		if err != nil {
			return err
		}
		if err := tx.Exec(`UPDATE shadow_scans SET results = ?::jsonb, findings_count = ? WHERE ou_id = ? AND id = ?`,
			results, n, scan.OUID, scan.ID).Error; err != nil {
			return fmt.Errorf("recording the scan's counts: %w", err)
		}
		uploadedAt := scan.CreatedAt
		if scan.FinishedAt != nil {
			uploadedAt = *scan.FinishedAt
		}
		if err := tx.Exec(`UPDATE shadow_connections SET last_upload_at = ? WHERE ou_id = ? AND id = ?`,
			uploadedAt, in.OUID, in.ConnectionID).Error; err != nil {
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
// utils.ErrShadowScanSuperseded for one a newer scan superseded, and
// otherwise utils.ErrShadowScanNotPending saying whether the scan was
// published already, cancelled, or expired waiting for its results.
func ShadowScanNotPendingError(s *models.ShadowScan) error {
	if s.Status == models.ShadowScanPending {
		return nil
	}
	for _, r := range s.Results {
		if r.Message == models.ShadowScanSupersededMessage {
			return utils.ErrShadowScanSuperseded
		}
		if models.ShadowScanEndedWithoutResults(r.Message) {
			return fmt.Errorf("%w: %s", utils.ErrShadowScanNotPending, r.Message)
		}
	}
	return fmt.Errorf("%w: already published", utils.ErrShadowScanNotPending)
}

func upsertShadowSignal(tx *gorm.DB, ouID string, findingID, scanID uuid.UUID, s *models.ShadowFindingSignal) error {
	observed, err := toJSON(nonNilMap(s.Observed))
	if err != nil {
		return err
	}
	var scan *uuid.UUID
	if scanID != uuid.Nil {
		scan = &scanID
	}
	err = tx.Exec(`
		INSERT INTO shadow_finding_signals (ou_id, finding_id, code, source, observed, scan_id, detected_at)
		VALUES (?, ?, ?, ?, ?::jsonb, ?, ?)
		ON CONFLICT (finding_id, code, source) DO UPDATE SET
			observed = EXCLUDED.observed, scan_id = EXCLUDED.scan_id, detected_at = EXCLUDED.detected_at`,
		ouID, findingID, s.Code, s.Source, observed, scan, s.DetectedAt,
	).Error
	if err != nil {
		return fmt.Errorf("writing evidence: %w", err)
	}
	return nil
}

func (r *shadowAgentRepository) ListOrgFindings(ctx context.Context, ouID string) ([]models.ShadowFinding, error) {
	var out []models.ShadowFinding
	err := r.db.WithContext(ctx).Where("ou_id = ? AND present", ouID).Find(&out).Error
	return out, err
}

func (r *shadowAgentRepository) ApplyCorrelation(
	ctx context.Context, ouID string, relations map[uuid.UUID][]models.ShadowFindingRelation,
	signals map[uuid.UUID][]models.ShadowFindingSignal,
) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		live, err := lockLiveFindings(tx, ouID, relations, signals)
		if err != nil {
			return err
		}
		if err := tx.Exec(`DELETE FROM shadow_finding_signals WHERE ou_id = ? AND source = ?`,
			ouID, ShadowCorrelationSource).Error; err != nil {
			return fmt.Errorf("clearing correlation evidence: %w", err)
		}
		for id, list := range signals {
			if !live[id] {
				continue
			}
			for i := range list {
				list[i].Source = ShadowCorrelationSource
				if err := upsertShadowSignal(tx, ouID, id, uuid.Nil, &list[i]); err != nil {
					return err
				}
			}
		}
		if err := tx.Exec(`UPDATE shadow_findings SET related = '[]'::jsonb WHERE ou_id = ? AND related <> '[]'::jsonb`,
			ouID).Error; err != nil {
			return fmt.Errorf("clearing relations: %w", err)
		}
		for id, rels := range relations {
			if !live[id] {
				continue
			}
			for i := range rels {
				rels[i].Source = ShadowCorrelationSource
			}
			encoded, err := toJSON(rels)
			if err != nil {
				return err
			}
			if err := tx.Exec(`UPDATE shadow_findings SET related = ?::jsonb WHERE ou_id = ? AND id = ?`,
				encoded, ouID, id).Error; err != nil {
				return fmt.Errorf("writing relations: %w", err)
			}
		}
		return nil
	})
}

// lockLiveFindings locks the findings of relations and signals that are
// still live, in ID order, and returns them. The lock is the one the UPDATE
// of related takes, so two correlations of an org wait for each other
// instead of deadlocking. Correlation writes only to those: an
// agent that stopped being live after it was read for correlation gets no
// evidence or relations, and one that a scan or delete is changing now waits
// for this transaction, whose evidence it then removes.
func lockLiveFindings(
	tx *gorm.DB, ouID string, relations map[uuid.UUID][]models.ShadowFindingRelation,
	signals map[uuid.UUID][]models.ShadowFindingSignal,
) (map[uuid.UUID]bool, error) {
	ids := make([]string, 0, len(relations)+len(signals))
	for id := range relations {
		ids = append(ids, id.String())
	}
	for id := range signals {
		if _, ok := relations[id]; !ok {
			ids = append(ids, id.String())
		}
	}
	live := make(map[uuid.UUID]bool, len(ids))
	if len(ids) == 0 {
		return live, nil
	}
	var locked []uuid.UUID
	// One parameter for every id, however many agents correlation found.
	if err := tx.Raw(`SELECT id FROM shadow_findings
		WHERE ou_id = ? AND id = ANY(string_to_array(?, ',')::uuid[]) AND present AND deleted_at IS NULL
		ORDER BY id FOR NO KEY UPDATE`, ouID, strings.Join(ids, ",")).Scan(&locked).Error; err != nil {
		return nil, fmt.Errorf("locking the correlated agents: %w", err)
	}
	for _, id := range locked {
		live[id] = true
	}
	return live, nil
}

// ---- agents ----

// shadowFoundBy aggregates every connection whose finding is the same agent
// (same provider, kind and external ID), present or not. A deleted finding
// is left out.
const shadowFoundBy = `jsonb_agg(jsonb_build_object('findingId', id, 'connectionId', connection_id,
	'connectionName', connection_name, 'present', present) ORDER BY lower(connection_name), id)`

// shadowFoundByAll is, per agent of the org (first argument), every
// connection that found it, whatever the list's filters.
const shadowFoundByAll = `SELECT provider, kind, external_id, ` + shadowFoundBy + ` AS found_by
	FROM (SELECT a.id, a.provider, a.kind, a.external_id, a.connection_id, a.present, ac.name AS connection_name
		FROM shadow_findings a JOIN shadow_connections ac ON ac.id = a.connection_id
		WHERE a.ou_id = ? AND a.deleted_at IS NULL) same
	GROUP BY provider, kind, external_id`

func (r *shadowAgentRepository) ListFindings(
	ctx context.Context, ouID string, flt ShadowFindingFilter,
) ([]ShadowFindingRow, int, error) {
	where := []string{"f.ou_id = ?"}
	args := []any{ouID}
	if flt.ScanID != nil {
		where = append(where, "EXISTS (SELECT 1 FROM shadow_scan_findings sf WHERE sf.finding_id = f.id AND sf.scan_id = ?)")
		args = append(args, *flt.ScanID)
	} else {
		// The agents their platforms still list. A deleted agent is never
		// present.
		where = append(where, "f.present")
	}
	if flt.Provider != "" {
		where = append(where, "f.provider = ?")
		args = append(args, flt.Provider)
	}
	if flt.Onboarded != nil {
		if *flt.Onboarded {
			where = append(where, "f.linked_agent <> ''")
		} else {
			where = append(where, "f.linked_agent = ''")
		}
	}
	if flt.ConnectionID != nil {
		where = append(where, "f.connection_id = ?")
		args = append(args, *flt.ConnectionID)
	}
	if s := strings.TrimSpace(flt.Search); s != "" {
		like := "%" + escapeLike(strings.ToLower(s)) + "%"
		match := `lower(f.display_name) LIKE ? ESCAPE '\' OR lower(f.external_id) LIKE ? ESCAPE '\'
			OR lower(f.scope) LIKE ? ESCAPE '\' OR lower(c.name) LIKE ? ESCAPE '\'`
		args = append(args, like, like, like, like)
		if len(flt.SearchProviders) > 0 {
			match += " OR f.provider IN ?"
			args = append(args, flt.SearchProviders)
		}
		where = append(where, "("+match+")")
	}
	base := `SELECT f.*, c.name AS connection_name FROM shadow_findings f
		JOIN shadow_connections c ON c.id = f.connection_id WHERE ` + strings.Join(where, " AND ")

	var total int64
	if err := r.db.WithContext(ctx).Raw(`SELECT COUNT(*) FROM (SELECT DISTINCT provider, kind, external_id FROM (`+
		base+`) b) g`, args...).Scan(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []ShadowFindingRow
	// One row per agent: its finding in the connection that saw it last, so
	// g.last_seen_at is the agent's latest sighting. Most recently seen
	// first; the name, provider and ID make the order total for paging.
	// found_by lists every connection that found the agent, whatever the
	// filters, so a row always says where else the agent was found. A scan's
	// list also has its deleted agents, which no connection lists any more.
	q := `WITH b AS (` + base + `),
		g AS (
			SELECT b.*,
				ROW_NUMBER() OVER (PARTITION BY provider, kind, external_id
					ORDER BY present DESC, deleted_at IS NULL DESC, last_seen_at DESC, lower(connection_name), id) AS rn
			FROM b),
		fb AS (` + shadowFoundByAll + `)
		SELECT g.*, COALESCE(fb.found_by, '[]'::jsonb) AS found_by
		FROM g LEFT JOIN fb USING (provider, kind, external_id)
		WHERE g.rn = 1
		ORDER BY g.last_seen_at DESC, lower(g.display_name), g.provider, g.external_id
		LIMIT ? OFFSET ?`
	qargs := append(append([]any{}, args...), ouID, flt.Limit, flt.Offset)
	if err := r.db.WithContext(ctx).Raw(q, qargs...).Scan(&rows).Error; err != nil {
		return nil, 0, err
	}
	for i := range rows {
		if err := decodeFoundBy(&rows[i]); err != nil {
			return nil, 0, err
		}
	}
	return rows, int(total), nil
}

func (r *shadowAgentRepository) GetFinding(ctx context.Context, ouID string, id uuid.UUID) (*ShadowFindingRow, error) {
	var rows []ShadowFindingRow
	err := r.db.WithContext(ctx).Raw(`
		SELECT f.*, c.name AS connection_name,
			(SELECT `+shadowFoundBy+` FROM (
				SELECT g.id, g.connection_id, gc.name AS connection_name, g.present
				FROM shadow_findings g JOIN shadow_connections gc ON gc.id = g.connection_id
				WHERE g.ou_id = f.ou_id AND g.provider = f.provider AND g.kind = f.kind AND g.external_id = f.external_id
					AND g.deleted_at IS NULL
			) same) AS found_by
		FROM shadow_findings f JOIN shadow_connections c ON c.id = f.connection_id
		WHERE f.ou_id = ? AND f.id = ? AND f.deleted_at IS NULL
		LIMIT 1`, ouID, id).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	if err := decodeFoundBy(&rows[0]); err != nil {
		return nil, err
	}
	return &rows[0], nil
}

func decodeFoundBy(row *ShadowFindingRow) error {
	row.FoundBy = []ShadowFindingSource{}
	if strings.TrimSpace(row.FoundByJSON) == "" {
		return nil
	}
	if err := json.Unmarshal([]byte(row.FoundByJSON), &row.FoundBy); err != nil {
		return fmt.Errorf("decoding the connections that found an agent: %w", err)
	}
	return nil
}

// ListSignals returns the evidence of the agent a finding stands for, from
// every connection that found it: each code and source once, as last seen.
func (r *shadowAgentRepository) ListSignals(ctx context.Context, ouID string, findingID uuid.UUID) ([]models.ShadowFindingSignal, error) {
	var out []models.ShadowFindingSignal
	err := r.db.WithContext(ctx).Raw(`
		SELECT * FROM (
			SELECT DISTINCT ON (s.code, s.source) s.*
			FROM shadow_finding_signals s
			JOIN shadow_findings g ON g.id = s.finding_id
			JOIN shadow_findings f ON f.ou_id = g.ou_id AND f.provider = g.provider AND f.kind = g.kind
				AND f.external_id = g.external_id
			WHERE f.ou_id = ? AND f.id = ? AND f.deleted_at IS NULL AND s.ou_id = ?
			ORDER BY s.code, s.source, s.detected_at DESC
		) evidence ORDER BY code ASC, source ASC`, ouID, findingID, ouID).Scan(&out).Error
	return out, err
}

func (r *shadowAgentRepository) OnboardFinding(
	ctx context.Context, ouID string, id uuid.UUID, project, agent, by string, at time.Time,
) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var f models.ShadowFinding
		if err := tx.Select("id").Where("ou_id = ? AND id = ? AND deleted_at IS NULL", ouID, id).First(&f).Error; err != nil {
			return err
		}
		// Every connection's finding of the agent that is not deleted gets the
		// link, and only an agent that is not onboarded yet is onboarded
		// (atomic).
		res := tx.Exec(`
			UPDATE shadow_findings f SET linked_project = ?, linked_agent = ?, onboarded_at = ?, onboarded_by = ?, updated_at = NOW()
			FROM shadow_findings o
			WHERE o.ou_id = ? AND o.id = ? AND o.deleted_at IS NULL
				AND f.ou_id = o.ou_id AND f.provider = o.provider AND f.kind = o.kind AND f.external_id = o.external_id
				AND f.deleted_at IS NULL
				AND NOT EXISTS (SELECT 1 FROM shadow_findings l
					WHERE l.ou_id = o.ou_id AND l.provider = o.provider AND l.kind = o.kind
						AND l.external_id = o.external_id AND l.linked_agent <> '')`,
			project, agent, at, by, ouID, id)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return utils.ErrShadowAlreadyOnboarded
		}
		return nil
	})
}

func (r *shadowAgentRepository) UnlinkAgent(ctx context.Context, ouID, project, agent string) (int64, error) {
	if project == "" || agent == "" {
		return 0, nil
	}
	// GORM's own log is silenced for this one statement: the caller logs a failure,
	// and skips it quietly on a database without the shadow tables.
	quiet := r.db.WithContext(ctx).Session(&gorm.Session{Logger: r.db.Logger.LogMode(logger.Silent)})
	var unlinked int64
	err := quiet.Transaction(func(tx *gorm.DB) error {
		var ids []uuid.UUID
		res := tx.Raw(`
			UPDATE shadow_findings SET linked_project = '', linked_agent = '', onboarded_at = NULL, onboarded_by = '',
				updated_at = NOW()
			WHERE ou_id = ? AND linked_project = ? AND linked_agent = ?
			RETURNING id`,
			ouID, project, agent).Scan(&ids)
		if res.Error != nil {
			return res.Error
		}
		unlinked = int64(len(ids))
		if len(ids) == 0 {
			return nil
		}
		// An agent the link kept that is no longer live and that no scan
		// lists is shown nowhere once unlinked, so it is removed.
		return tx.Exec(`DELETE FROM shadow_findings f
			WHERE f.ou_id = ? AND f.id IN ? AND NOT f.present AND f.linked_agent = ''
				AND NOT EXISTS (SELECT 1 FROM shadow_scan_findings sf WHERE sf.finding_id = f.id)`,
			ouID, ids).Error
	})
	if err != nil {
		return 0, err
	}
	return unlinked, nil
}

func (r *shadowAgentRepository) DeleteFinding(ctx context.Context, ouID string, id uuid.UUID) (bool, error) {
	found := false
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var agent []struct {
			Provider   string `gorm:"column:provider"`
			Kind       string `gorm:"column:kind"`
			ExternalID string `gorm:"column:external_id"`
		}
		if err := tx.Raw(`SELECT provider, kind, external_id FROM shadow_findings
			WHERE ou_id = ? AND id = ? AND deleted_at IS NULL`, ouID, id).Scan(&agent).Error; err != nil {
			return fmt.Errorf("reading the agent: %w", err)
		}
		if len(agent) == 0 {
			return nil
		}
		n, err := deleteShadowFindings(tx, `f.ou_id = ? AND f.provider = ? AND f.kind = ? AND f.external_id = ?`,
			ouID, agent[0].Provider, agent[0].Kind, agent[0].ExternalID)
		found = n > 0
		return err
	})
	return found, err
}

func (r *shadowAgentRepository) DeleteFindings(ctx context.Context, ouID string) (int64, error) {
	var agents int64
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Raw(`SELECT COUNT(DISTINCT (provider, kind, external_id)) FROM shadow_findings
			WHERE ou_id = ? AND deleted_at IS NULL`, ouID).Scan(&agents).Error; err != nil {
			return fmt.Errorf("counting agents: %w", err)
		}
		_, err := deleteShadowFindings(tx, `f.ou_id = ?`, ouID)
		return err
	})
	return agents, err
}

// CountStoredFindings counts on the indexes that start with ou_id (the
// unique key and idx_shadow_findings_agent).
func (r *shadowAgentRepository) CountStoredFindings(ctx context.Context, ouID string) (int64, error) {
	var n int64
	err := r.db.WithContext(ctx).Raw(`SELECT COUNT(*) FROM shadow_findings WHERE ou_id = ?`, ouID).Scan(&n).Error
	return n, err
}

// deleteShadowFindings deletes the findings that match where (conditions on
// the finding f, joined with AND, no top-level OR) and are not deleted
// already, and returns how many. A finding a scan lists stays on that scan's
// page as deleted: not present, with its name, scope and sightings only, no
// evidence, and no onboarding link. A finding no scan lists is removed, with
// its links (ON DELETE CASCADE).
//
// Each step is a statement of its own. The update holds the findings' row
// locks once a scan, publish or correlation writing to them has committed;
// the later statements then see what that transaction wrote, so no evidence
// or scan link it added is missed.
func deleteShadowFindings(tx *gorm.DB, where string, args ...any) (int64, error) {
	marked := tx.Exec(`UPDATE shadow_findings f SET deleted_at = NOW(), present = FALSE, `+shadowNotLiveFields+`,
			linked_project = '', linked_agent = '', onboarded_at = NULL, onboarded_by = '', updated_at = NOW()
		WHERE `+where+` AND f.deleted_at IS NULL`, args...)
	if marked.Error != nil {
		return 0, fmt.Errorf("marking agents deleted: %w", marked.Error)
	}
	if marked.RowsAffected == 0 {
		return 0, nil
	}
	if err := tx.Exec(`DELETE FROM shadow_finding_signals s USING shadow_findings f
		WHERE s.finding_id = f.id AND f.deleted_at IS NOT NULL AND `+where, args...).Error; err != nil {
		return 0, fmt.Errorf("removing the deleted agents' evidence: %w", err)
	}
	if err := tx.Exec(`DELETE FROM shadow_findings f WHERE `+where+` AND f.deleted_at IS NOT NULL
		AND NOT EXISTS (SELECT 1 FROM shadow_scan_findings sf WHERE sf.finding_id = f.id)`, args...).Error; err != nil {
		return 0, fmt.Errorf("removing deleted agents no scan lists: %w", err)
	}
	return marked.RowsAffected, nil
}

func (r *shadowAgentRepository) Summary(ctx context.Context, ouID string) (ShadowSummary, error) {
	sum := ShadowSummary{ByProvider: map[string]int{}}
	var rows []struct {
		Provider  string `gorm:"column:provider"`
		Onboarded bool   `gorm:"column:onboarded"`
		N         int    `gorm:"column:n"`
	}
	if err := r.db.WithContext(ctx).Raw(`
		SELECT provider, onboarded, COUNT(*) AS n FROM (
			SELECT DISTINCT ON (provider, kind, external_id) provider, linked_agent <> '' AS onboarded
			FROM shadow_findings WHERE ou_id = ? AND present
			ORDER BY provider, kind, external_id, last_seen_at DESC
		) agents GROUP BY provider, onboarded`, ouID).Scan(&rows).Error; err != nil {
		return sum, err
	}
	for _, row := range rows {
		sum.Total += row.N
		sum.ByProvider[row.Provider] += row.N
		if row.Onboarded {
			sum.Onboarded += row.N
		}
	}
	var conns int64
	if err := r.db.WithContext(ctx).Model(&models.ShadowConnection{}).Where("ou_id = ?", ouID).Count(&conns).Error; err != nil {
		return sum, err
	}
	sum.Connections = int(conns)
	return sum, nil
}

// ---- helpers ----

func toJSON(v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", fmt.Errorf("encoding JSON: %w", err)
	}
	return string(b), nil
}

func nonNilMap(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	return m
}

func ownerHintJSON(h models.ShadowOwnerHint) (string, error) {
	if h == (models.ShadowOwnerHint{}) {
		return "{}", nil
	}
	return toJSON(h)
}

func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// IsShadowNotFound reports gorm's not-found error.
func IsShadowNotFound(err error) bool { return errors.Is(err, gorm.ErrRecordNotFound) }

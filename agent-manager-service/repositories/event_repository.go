// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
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
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// EventTarget selects the subscriptions of one owner: an org, a project or an
// agent. Fields below the scope are ignored.
type EventTarget struct {
	OUID        string
	Scope       string
	ProjectName string
	AgentName   string
}

// DestinationStats summarises how a destination is used and how its
// deliveries go.
type DestinationStats struct {
	// UsedBy is the number of subscriptions that send to the destination.
	UsedBy int
	// LastDeliveryAt is when the latest delivery was queued, nil if none.
	LastDeliveryAt *time.Time
	// LastStatus is the status of the latest delivery that was not skipped.
	LastStatus string
	// ConsecutiveFailures counts the deliveries that failed, or are being
	// retried, since the latest one that was delivered.
	ConsecutiveFailures int
}

// DeliveryLocation narrows deliveries to the events of a project or an
// agent. An empty ProjectName keeps the whole org.
type DeliveryLocation struct {
	ProjectName string
	AgentName   string
	// EventScopes lists the event scopes kept; empty keeps all.
	EventScopes []string
}

// DeliveryFilter selects a page of a delivery log, newest first.
type DeliveryFilter struct {
	OUID           string
	Location       DeliveryLocation
	DestinationID  *uuid.UUID
	SubscriptionID *uuid.UUID
	Status         string
	Limit          int
	Offset         int
}

// SubscriptionCounts holds, per subscription, its deliveries by status.
type SubscriptionCounts map[uuid.UUID]map[string]int

// EventRepository persists event destinations, event subscriptions and the
// delivery log.
//
//go:generate moq -rm -fmt goimports -skip-ensure -pkg repomocks -out repomocks/event_repository_mock.go . EventRepository:EventRepositoryMock
type EventRepository interface {
	MonitorAlertWants(ctx context.Context, ouID string, alertID, destinationID uuid.UUID, project, agent string) (bool, error)
	ListDestinations(ctx context.Context, ouID string) ([]models.EventDestination, error)
	// GetDestination returns the org's destination with id, or
	// gorm.ErrRecordNotFound.
	GetDestination(ctx context.Context, ouID string, id uuid.UUID) (*models.EventDestination, error)
	// DestinationsByID returns those of ids that are the org's destinations.
	DestinationsByID(ctx context.Context, ouID string, ids []uuid.UUID) ([]models.EventDestination, error)
	// CreateDestination saves a new destination. A name the org already uses,
	// in any case, fails with utils.ErrEventDestinationNameTaken, and an org
	// that already has MaxEventDestinationsPerOrg destinations fails with
	// utils.ErrEventDestinationLimitReached.
	CreateDestination(ctx context.Context, d *models.EventDestination) error
	// UpdateDestination saves d with its row locked. check gets the
	// subscriptions that send to it, read under the lock so none can be added
	// meanwhile, and can veto the update: its error is returned as is.
	UpdateDestination(ctx context.Context, d *models.EventDestination, check func(using []models.EventSubscription) error) error
	// DeleteDestination deletes the org's destination with id. One that
	// subscriptions still send to fails with utils.ErrEventDestinationInUse.
	DeleteDestination(ctx context.Context, ouID string, id uuid.UUID) (bool, error)
	// DestinationStats returns the stats of each of the org's destinations.
	DestinationStats(ctx context.Context, ouID string) (map[uuid.UUID]DestinationStats, error)
	// DestinationStatsOf returns the stats of one of the org's destinations,
	// zero when it has none.
	DestinationStatsOf(ctx context.Context, ouID string, id uuid.UUID) (DestinationStats, error)
	// SubscriptionsUsing returns the subscriptions that send to a destination.
	SubscriptionsUsing(ctx context.Context, ouID string, destinationID uuid.UUID) ([]models.EventSubscription, error)
	// ReserveDestinationTest records the start of a test send to a destination
	// and returns its ID. Past the limits, it fails with
	// utils.ErrEventDestinationTestLimit.
	ReserveDestinationTest(ctx context.Context, ouID string, destinationID uuid.UUID) (uuid.UUID, error)
	// FinishDestinationTest records the end of a reserved test send.
	FinishDestinationTest(ctx context.Context, id uuid.UUID) error
	// ClearExpiredSecrets deletes the replaced secrets that expired by now.
	ClearExpiredSecrets(ctx context.Context, now time.Time) (int64, error)
	// DestinationsMissingProjectIDs returns the destinations made available to
	// a project whose ID they do not hold.
	DestinationsMissingProjectIDs(ctx context.Context) ([]models.EventDestination, error)
	// RecordProjectID stores the ID of one of a destination's projects, unless
	// it holds one already or is no longer available to the project.
	RecordProjectID(ctx context.Context, destinationID uuid.UUID, projectName, projectID string) error
	// RemoveProjectFromDestinations takes a deleted project out of the
	// destinations made available to it.
	RemoveProjectFromDestinations(ctx context.Context, ouID, projectName string) error

	// ListSubscriptions returns the subscriptions target owns, oldest first.
	ListSubscriptions(ctx context.Context, target EventTarget) ([]models.EventSubscription, error)
	// GetSubscription returns target's subscription with id, or
	// gorm.ErrRecordNotFound.
	GetSubscription(ctx context.Context, target EventTarget, id uuid.UUID) (*models.EventSubscription, error)
	// SubscriptionsByID returns those of ids that are the org's
	// subscriptions.
	SubscriptionsByID(ctx context.Context, ouID string, ids []uuid.UUID) ([]models.EventSubscription, error)
	// CreateSubscription saves a new subscription. check gets its
	// destination, read with the row share-locked so its availability cannot
	// change meanwhile, and can veto the save: its error is returned as is.
	// A destination that is not the org's fails with gorm.ErrRecordNotFound.
	// An owner at the subscription limit fails with utils.ErrInvalidInput.
	CreateSubscription(ctx context.Context, s *models.EventSubscription, check func(*models.EventDestination) error) error
	// UpdateSubscription saves s, checking its destination as
	// CreateSubscription does.
	UpdateSubscription(ctx context.Context, s *models.EventSubscription, check func(*models.EventDestination) error) error
	DeleteSubscription(ctx context.Context, target EventTarget, id uuid.UUID) (bool, error)
	// DeleteSubscriptionsUnder removes the subscriptions of a deleted project
	// (agentName empty: its own and its agents') or agent.
	DeleteSubscriptionsUnder(ctx context.Context, ouID, projectName, agentName string) error
	// CandidateSubscriptions returns the enabled subscriptions an event of
	// the project and agent could reach: the org's, the project's and the
	// agent's. The caller applies the matching rules.
	CandidateSubscriptions(ctx context.Context, ouID, projectName, agentName string) ([]models.EventSubscription, error)
	// SubscriptionCounts counts, by status, each subscription's deliveries
	// queued since since, keeping only the deliveries in loc.
	SubscriptionCounts(ctx context.Context, ouID string, ids []uuid.UUID, since time.Time, loc DeliveryLocation) (SubscriptionCounts, error)

	// RecordQueuedDelivery creates the pending row of a newly queued
	// delivery. It never overwrites an existing row, so a fan-out repeated
	// after the delivery already ran cannot turn "delivered" back into
	// "pending".
	RecordQueuedDelivery(ctx context.Context, d *models.EventDelivery) error
	// ClaimDelivery leases a pending delivery to one worker for lease, so a
	// redelivered job cannot send it while another worker is. It reports
	// false when the delivery is no longer pending or is claimed already.
	ClaimDelivery(ctx context.Context, id uuid.UUID, lease time.Duration) (bool, error)
	// RecordDelivery records the outcome of a delivery attempt and releases
	// its claim. A delivery already delivered or skipped is left as it is.
	RecordDelivery(ctx context.Context, d *models.EventDelivery) error
	// GetDelivery returns the delivery of an event to a destination, or
	// gorm.ErrRecordNotFound.
	GetDelivery(ctx context.Context, destinationID uuid.UUID, eventID string) (*models.EventDelivery, error)
	// ListDeliveries returns a page of deliveries and the number matching
	// the filter, counted up to MaxListedDeliveries.
	ListDeliveries(ctx context.Context, f DeliveryFilter) ([]models.EventDelivery, int64, error)
	// PruneDeliveries deletes deliveries queued before cutoff.
	PruneDeliveries(ctx context.Context, cutoff time.Time) (int64, error)
	// FailStaleDeliveries marks as failed, with reason, the deliveries still
	// pending and unclaimed with no activity since cutoff: their job is gone.
	FailStaleDeliveries(ctx context.Context, cutoff time.Time, reason string) (int64, error)
}

type eventRepository struct {
	db *gorm.DB
}

// NewEventRepository creates an EventRepository.
func NewEventRepository(db *gorm.DB) EventRepository {
	return &eventRepository{db: db}
}

// pgErrorCode returns the PostgreSQL error code of err, if it has one.
func pgErrorCode(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code
	}
	return ""
}

const (
	pgUniqueViolation     = "23505"
	pgForeignKeyViolation = "23503"
)

func (r *eventRepository) ListDestinations(ctx context.Context, ouID string) ([]models.EventDestination, error) {
	var out []models.EventDestination
	err := r.db.WithContext(ctx).Where("ou_id = ?", ouID).Order("lower(name) ASC").Find(&out).Error
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (r *eventRepository) GetDestination(ctx context.Context, ouID string, id uuid.UUID) (*models.EventDestination, error) {
	var d models.EventDestination
	if err := r.db.WithContext(ctx).Where("ou_id = ? AND id = ?", ouID, id).First(&d).Error; err != nil {
		return nil, err
	}
	return &d, nil
}

func (r *eventRepository) DestinationsByID(ctx context.Context, ouID string, ids []uuid.UUID) ([]models.EventDestination, error) {
	out := []models.EventDestination{}
	if len(ids) == 0 {
		return out, nil
	}
	if err := r.db.WithContext(ctx).Where("ou_id = ? AND id IN ?", ouID, ids).Find(&out).Error; err != nil {
		return nil, err
	}
	return out, nil
}

// MaxEventDestinationsPerOrg is how many event destinations an organization can have.
const MaxEventDestinationsPerOrg = 50

// CreateDestination counts the org's destinations and inserts d in one transaction holding the org's advisory lock,
// so concurrent creates are serialised and cannot each see room under the limit and all insert.
func (r *eventRepository) CreateDestination(ctx context.Context, d *models.EventDestination) error {
	now := time.Now().UTC().Truncate(time.Microsecond)
	d.CreatedAt, d.UpdatedAt = now, now
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := advisoryXactLock(tx, eventDestinationLockNamespace, d.OUID); err != nil {
			return fmt.Errorf("failed to lock the organization's event destinations: %w", err)
		}
		var count int64
		if err := tx.Model(&models.EventDestination{}).Where("ou_id = ?", d.OUID).Count(&count).Error; err != nil {
			return fmt.Errorf("failed to count event destinations: %w", err)
		}
		if count >= MaxEventDestinationsPerOrg {
			return utils.ErrEventDestinationLimitReached
		}
		return tx.Create(d).Error
	})
	if pgErrorCode(err) == pgUniqueViolation {
		return utils.ErrEventDestinationNameTaken
	}
	return err
}

func (r *eventRepository) UpdateDestination(
	ctx context.Context, d *models.EventDestination, check func(using []models.EventSubscription) error,
) error {
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var locked models.EventDestination
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("ou_id = ? AND id = ?", d.OUID, d.ID).First(&locked).Error
		if err != nil {
			return err
		}
		// The caller loaded d before this transaction. A row lock alone does
		// not prevent its stale settings or secret from undoing another write.
		if !locked.UpdatedAt.Equal(d.UpdatedAt) {
			return fmt.Errorf("%w: destination changed; reload it before saving", utils.ErrConflict)
		}
		var using []models.EventSubscription
		if err := tx.Where("destination_id = ?", d.ID).Order("created_at ASC").Find(&using).Error; err != nil {
			return err
		}
		if check != nil {
			if err := check(using); err != nil {
				return err
			}
		}
		projects, err := monitorProjectsUsingDestination(tx, d.OUID, d.ID)
		if err != nil {
			return err
		}
		for _, project := range projects {
			if !d.UsableBy(models.EventScopeAgent, project) {
				return fmt.Errorf("%w: destination is used by monitor alerting in project %s", utils.ErrEventDestinationInUse, project)
			}
		}
		// PostgreSQL stores microseconds. Keep the returned revision identical
		// to the stored one and advance it even for writes in one clock tick.
		d.UpdatedAt = time.Now().UTC().Truncate(time.Microsecond)
		if !d.UpdatedAt.After(locked.UpdatedAt) {
			d.UpdatedAt = locked.UpdatedAt.Add(time.Microsecond)
		}
		// Update from the struct, not a map, so the JSON columns go through
		// their serializers; Select also writes zero values.
		return tx.Model(&models.EventDestination{}).Where("id = ?", d.ID).
			Select("name", "description", "config", "secret_encrypted", "previous_secret_encrypted",
				"previous_secret_expires_at", "availability", "projects", "project_ids", "updated_at").
			UpdateColumns(d).Error
	})
	if pgErrorCode(err) == pgUniqueViolation {
		return utils.ErrEventDestinationNameTaken
	}
	return err
}

func (r *eventRepository) DeleteDestination(ctx context.Context, ouID string, id uuid.UUID) (bool, error) {
	deleted := false
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var destination models.EventDestination
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("ou_id = ? AND id = ?", ouID, id).First(&destination).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		projects, err := monitorProjectsUsingDestination(tx, ouID, id)
		if err != nil {
			return err
		}
		if len(projects) > 0 {
			return fmt.Errorf("%w: remove the destination from monitor alert settings first", utils.ErrEventDestinationInUse)
		}
		res := tx.Delete(&destination)
		deleted = res.RowsAffected > 0
		return res.Error
	})
	if pgErrorCode(err) == pgForeignKeyViolation {
		return false, utils.ErrEventDestinationInUse
	}
	return deleted, err
}

// destinationStatsRow is one row of the destination stats query.
type destinationStatsRow struct {
	DestinationID       uuid.UUID
	UsedBy              int
	LastDeliveryAt      *time.Time
	LastStatus          string
	ConsecutiveFailures int
}

func (r *eventRepository) DestinationStats(ctx context.Context, ouID string) (map[uuid.UUID]DestinationStats, error) {
	return r.destinationStats(ctx, ouID, nil)
}

func (r *eventRepository) DestinationStatsOf(ctx context.Context, ouID string, id uuid.UUID) (DestinationStats, error) {
	stats, err := r.destinationStats(ctx, ouID, &id)
	if err != nil {
		return DestinationStats{}, err
	}
	return stats[id], nil
}

// destinationStats reads the stats of the org's destinations, or of only the
// one with id when id is set.
func (r *eventRepository) destinationStats(
	ctx context.Context, ouID string, id *uuid.UUID,
) (map[uuid.UUID]DestinationStats, error) {
	only := ""
	args := []any{
		models.EventDeliverySkipped,
		models.EventDeliveryFailed, models.EventDeliveryPending,
		models.EventDeliveryDelivered,
		ouID,
	}
	if id != nil {
		only = " AND d.id = ?"
		args = append(args, *id)
	}
	var rows []destinationStatsRow
	err := r.db.WithContext(ctx).Raw(`
		SELECT d.id AS destination_id,
			COALESCE(u.used_by, 0) AS used_by,
			l.created_at AS last_delivery_at,
			COALESCE(l.status, '') AS last_status,
			COALESCE(f.failures, 0) AS consecutive_failures
		FROM event_destinations d
		LEFT JOIN LATERAL (
			SELECT count(*) AS used_by FROM event_subscriptions s WHERE s.destination_id = d.id
		) u ON TRUE
		LEFT JOIN LATERAL (
			SELECT x.created_at, x.status FROM event_deliveries x
			WHERE x.destination_id = d.id AND x.status <> ?
			ORDER BY x.created_at DESC LIMIT 1
		) l ON TRUE
		LEFT JOIN LATERAL (
			SELECT count(*) AS failures FROM event_deliveries x
			WHERE x.destination_id = d.id
				AND (x.status = ? OR (x.status = ? AND x.attempts > 0))
				AND x.created_at > COALESCE((
					SELECT max(y.created_at) FROM event_deliveries y
					WHERE y.destination_id = d.id AND y.status = ?
				), '-infinity'::timestamptz)
		) f ON TRUE
		WHERE d.ou_id = ?`+only,
		args...,
	).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]DestinationStats, len(rows))
	for _, row := range rows {
		out[row.DestinationID] = DestinationStats{
			UsedBy:              row.UsedBy,
			LastDeliveryAt:      row.LastDeliveryAt,
			LastStatus:          row.LastStatus,
			ConsecutiveFailures: row.ConsecutiveFailures,
		}
	}
	return out, nil
}

func (r *eventRepository) SubscriptionsUsing(
	ctx context.Context, ouID string, destinationID uuid.UUID,
) ([]models.EventSubscription, error) {
	var out []models.EventSubscription
	err := r.db.WithContext(ctx).Where("ou_id = ? AND destination_id = ?", ouID, destinationID).
		Order("created_at ASC").Find(&out).Error
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (r *eventRepository) RemoveProjectFromDestinations(ctx context.Context, ouID, projectName string) error {
	selected, err := json.Marshal([]string{projectName})
	if err != nil {
		return err
	}
	// "@>" rather than the jsonb "?" operator, which gorm would read as a
	// placeholder. A destination left with no project becomes org-only:
	// available to none, rather than silently to all, and still valid to save
	// unchanged.
	return r.db.WithContext(ctx).Exec(`
		UPDATE event_destinations
		SET projects = projects - ?::text,
			project_ids = project_ids - ?::text,
			availability = CASE WHEN jsonb_array_length(projects - ?::text) = 0 THEN ? ELSE availability END,
			updated_at = NOW()
		WHERE ou_id = ? AND availability = ? AND projects @> ?::jsonb`,
		projectName, projectName, projectName, models.DestinationAvailableOrg,
		ouID, models.DestinationAvailableProjects, string(selected),
	).Error
}

// Limits on test sends, per destination and per organization.
const (
	MaxDestinationTestsPerMinute = 5
	MaxOrgTestsPerMinute         = 20
	maxRunningTestsPerOrg        = 5

	destinationTestWindow = time.Minute
	// destinationTestLease is how long a test that never finished counts as
	// running. It outlasts a driver's send timeout.
	destinationTestLease = 30 * time.Second
)

// ReserveDestinationTest counts and inserts under the org's advisory lock, so
// the limits hold across replicas.
func (r *eventRepository) ReserveDestinationTest(
	ctx context.Context, ouID string, destinationID uuid.UUID,
) (uuid.UUID, error) {
	id := uuid.New()
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := advisoryXactLock(tx, eventDestinationTestNamespace, ouID); err != nil {
			return fmt.Errorf("failed to lock the organization's destination tests: %w", err)
		}
		var n struct{ Org, Destination, OrgRunning, DestinationRunning int }
		// clock_timestamp, not NOW: waiting for the lock takes time too.
		err := tx.Raw(`
			SELECT count(*) AS org,
				count(*) FILTER (WHERE destination_id = @destination) AS destination,
				count(*) FILTER (WHERE running) AS org_running,
				count(*) FILTER (WHERE running AND destination_id = @destination) AS destination_running
			FROM (
				SELECT destination_id,
					finished_at IS NULL AND started_at > clock_timestamp() - make_interval(secs => @lease) AS running
				FROM event_destination_tests
				WHERE ou_id = @org AND started_at > clock_timestamp() - make_interval(secs => @window)
			) recent`,
			sql.Named("destination", destinationID), sql.Named("org", ouID),
			sql.Named("lease", destinationTestLease.Seconds()), sql.Named("window", destinationTestWindow.Seconds()),
		).Scan(&n).Error
		if err != nil {
			return fmt.Errorf("failed to count destination tests: %w", err)
		}
		switch {
		case n.DestinationRunning > 0:
			return fmt.Errorf("%w: a test of this destination is still running", utils.ErrEventDestinationTestLimit)
		case n.Destination >= MaxDestinationTestsPerMinute:
			return fmt.Errorf("%w: a destination can be tested %d times a minute; try again shortly",
				utils.ErrEventDestinationTestLimit, MaxDestinationTestsPerMinute)
		case n.OrgRunning >= maxRunningTestsPerOrg, n.Org >= MaxOrgTestsPerMinute:
			return fmt.Errorf("%w: the organization is testing many destinations; try again shortly",
				utils.ErrEventDestinationTestLimit)
		}
		return tx.Exec(`INSERT INTO event_destination_tests (id, ou_id, destination_id, started_at)
			VALUES (?, ?, ?, clock_timestamp())`, id, ouID, destinationID).Error
	}, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return uuid.Nil, err
	}
	return id, nil
}

// FinishDestinationTest also deletes the tests that no longer count.
func (r *eventRepository) FinishDestinationTest(ctx context.Context, id uuid.UUID) error {
	db := r.db.WithContext(ctx)
	if err := db.Exec("UPDATE event_destination_tests SET finished_at = clock_timestamp() WHERE id = ?", id).Error; err != nil {
		return err
	}
	return db.Exec("DELETE FROM event_destination_tests WHERE started_at < clock_timestamp() - make_interval(secs => ?)",
		destinationTestWindow.Seconds()).Error
}

func (r *eventRepository) ClearExpiredSecrets(ctx context.Context, now time.Time) (int64, error) {
	// updated_at stays: nothing a user could be editing changes.
	res := r.db.WithContext(ctx).Exec(`
		UPDATE event_destinations SET previous_secret_encrypted = NULL, previous_secret_expires_at = NULL
		WHERE previous_secret_expires_at <= ?`, now)
	return res.RowsAffected, res.Error
}

func (r *eventRepository) DestinationsMissingProjectIDs(ctx context.Context) ([]models.EventDestination, error) {
	var out []models.EventDestination
	err := r.db.WithContext(ctx).Where(`availability = ? AND EXISTS (
		SELECT 1 FROM jsonb_array_elements_text(projects) AS p(name) WHERE NOT jsonb_exists(project_ids, p.name))`,
		models.DestinationAvailableProjects).Find(&out).Error
	return out, err
}

func (r *eventRepository) RecordProjectID(
	ctx context.Context, destinationID uuid.UUID, projectName, projectID string,
) error {
	return r.db.WithContext(ctx).Exec(`
		UPDATE event_destinations SET project_ids = project_ids || jsonb_build_object(?::text, ?::text)
		WHERE id = ? AND jsonb_exists(projects, ?) AND NOT jsonb_exists(project_ids, ?)`,
		projectName, projectID, destinationID, projectName, projectName).Error
}

func ownedSubscriptions(db *gorm.DB, t EventTarget) *gorm.DB {
	q := db.Where("ou_id = ? AND scope = ?", t.OUID, t.Scope)
	switch t.Scope {
	case models.EventScopeProject:
		q = q.Where("project_name = ?", t.ProjectName)
	case models.EventScopeAgent:
		q = q.Where("project_name = ? AND agent_name = ?", t.ProjectName, t.AgentName)
	}
	return q
}

func (r *eventRepository) ListSubscriptions(ctx context.Context, t EventTarget) ([]models.EventSubscription, error) {
	var out []models.EventSubscription
	if err := ownedSubscriptions(r.db.WithContext(ctx), t).Order("created_at ASC").Find(&out).Error; err != nil {
		return nil, err
	}
	return out, nil
}

func (r *eventRepository) GetSubscription(ctx context.Context, t EventTarget, id uuid.UUID) (*models.EventSubscription, error) {
	var s models.EventSubscription
	if err := ownedSubscriptions(r.db.WithContext(ctx), t).Where("id = ?", id).First(&s).Error; err != nil {
		return nil, err
	}
	return &s, nil
}

func (r *eventRepository) SubscriptionsByID(ctx context.Context, ouID string, ids []uuid.UUID) ([]models.EventSubscription, error) {
	out := []models.EventSubscription{}
	if len(ids) == 0 {
		return out, nil
	}
	if err := r.db.WithContext(ctx).Where("ou_id = ? AND id IN ?", ouID, ids).Find(&out).Error; err != nil {
		return nil, err
	}
	return out, nil
}

// checkSubscriptionDestination protects destination availability until the save commits.
func checkSubscriptionDestination(tx *gorm.DB, s *models.EventSubscription, check func(*models.EventDestination) error) error {
	var d models.EventDestination
	if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).
		Where("ou_id = ? AND id = ?", s.OUID, s.DestinationID).First(&d).Error; err != nil {
		return err
	}
	if check != nil {
		return check(&d)
	}
	return nil
}

const maxEventSubscriptionsPerOwner = 25

func (r *eventRepository) CreateSubscription(
	ctx context.Context, s *models.EventSubscription, check func(*models.EventDestination) error,
) error {
	target := EventTarget{OUID: s.OUID, Scope: s.Scope, ProjectName: s.ProjectName, AgentName: s.AgentName}
	// Use the same owner fields as ownedSubscriptions. Quoting preserves field boundaries.
	lockKey := fmt.Sprintf("%q/%q", target.OUID, target.Scope)
	switch target.Scope {
	case models.EventScopeProject:
		lockKey += fmt.Sprintf("/%q", target.ProjectName)
	case models.EventScopeAgent:
		lockKey += fmt.Sprintf("/%q/%q", target.ProjectName, target.AgentName)
	}

	// Read committed gives the count a fresh snapshot after a preceding creator releases the lock.
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := advisoryXactLock(tx, eventSubscriptionLockNamespace, lockKey); err != nil {
			return fmt.Errorf("failed to lock the owner's event subscriptions: %w", err)
		}
		var count int64
		if err := ownedSubscriptions(tx, target).Model(&models.EventSubscription{}).Count(&count).Error; err != nil {
			return fmt.Errorf("failed to count event subscriptions: %w", err)
		}
		if count >= maxEventSubscriptionsPerOwner {
			return fmt.Errorf("%w: at most %d event subscriptions are allowed here",
				utils.ErrInvalidInput, maxEventSubscriptionsPerOwner)
		}
		if err := checkSubscriptionDestination(tx, s, check); err != nil {
			return err
		}
		now := time.Now()
		s.CreatedAt, s.UpdatedAt = now, now
		return tx.Create(s).Error
	}, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
}

func (r *eventRepository) UpdateSubscription(
	ctx context.Context, s *models.EventSubscription, check func(*models.EventDestination) error,
) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := checkSubscriptionDestination(tx, s, check); err != nil {
			return err
		}
		s.UpdatedAt = time.Now()
		return tx.Model(&models.EventSubscription{}).Where("id = ?", s.ID).
			Select("name", "description", "destination_id", "event_types", "environments", "enabled", "updated_at").
			Updates(s).Error
	})
}

func (r *eventRepository) DeleteSubscription(ctx context.Context, t EventTarget, id uuid.UUID) (bool, error) {
	res := ownedSubscriptions(r.db.WithContext(ctx), t).Where("id = ?", id).Delete(&models.EventSubscription{})
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

func (r *eventRepository) DeleteSubscriptionsUnder(ctx context.Context, ouID, projectName, agentName string) error {
	q := r.db.WithContext(ctx).Where("ou_id = ? AND project_name = ?", ouID, projectName)
	if agentName != "" {
		q = q.Where("agent_name = ?", agentName)
	}
	return q.Delete(&models.EventSubscription{}).Error
}

func (r *eventRepository) CandidateSubscriptions(
	ctx context.Context, ouID, projectName, agentName string,
) ([]models.EventSubscription, error) {
	var out []models.EventSubscription
	err := r.db.WithContext(ctx).
		Where("ou_id = ? AND enabled = TRUE", ouID).
		Where(r.db.Where("scope = ?", models.EventScopeOrg).
			Or("scope = ? AND project_name = ?", models.EventScopeProject, projectName).
			Or("scope = ? AND project_name = ? AND agent_name = ?", models.EventScopeAgent, projectName, agentName)).
		Find(&out).Error
	if err != nil {
		return nil, err
	}
	return out, nil
}

// located narrows q, on event_deliveries aliased x, to loc.
func located(q *gorm.DB, loc DeliveryLocation) *gorm.DB {
	if loc.ProjectName != "" {
		q = q.Where("x.project_name = ?", loc.ProjectName)
		if loc.AgentName != "" {
			q = q.Where("x.agent_name = ?", loc.AgentName)
		}
	}
	if len(loc.EventScopes) > 0 {
		q = q.Where("x.event_scope IN ?", loc.EventScopes)
	}
	return q
}

// subscriptionCountRow is one row of the subscription counts query.
type subscriptionCountRow struct {
	SubscriptionID string
	Status         string
	Count          int
}

func (r *eventRepository) SubscriptionCounts(
	ctx context.Context, ouID string, ids []uuid.UUID, since time.Time, loc DeliveryLocation,
) (SubscriptionCounts, error) {
	out := SubscriptionCounts{}
	if len(ids) == 0 {
		return out, nil
	}
	wanted := make([]string, len(ids))
	for i, id := range ids {
		wanted[i] = id.String()
	}
	q := r.db.WithContext(ctx).
		Table("event_deliveries AS x CROSS JOIN LATERAL jsonb_array_elements_text(x.subscription_ids) AS s(sid)").
		Select("s.sid AS subscription_id, x.status AS status, count(*) AS count").
		Where("x.ou_id = ? AND x.created_at >= ? AND s.sid IN ?", ouID, since, wanted)
	var rows []subscriptionCountRow
	if err := located(q, loc).Group("s.sid, x.status").Scan(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		id, err := uuid.Parse(row.SubscriptionID)
		if err != nil {
			continue
		}
		if out[id] == nil {
			out[id] = map[string]int{}
		}
		out[id][row.Status] += row.Count
	}
	return out, nil
}

func (r *eventRepository) RecordQueuedDelivery(ctx context.Context, d *models.EventDelivery) error {
	d.UpdatedAt = time.Now()
	if d.CreatedAt.IsZero() {
		d.CreatedAt = d.UpdatedAt
	}
	return r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "destination_id"}, {Name: "event_id"}},
		DoNothing: true,
	}).Create(d).Error
}

func (r *eventRepository) ClaimDelivery(ctx context.Context, id uuid.UUID, lease time.Duration) (bool, error) {
	res := r.db.WithContext(ctx).Exec(`
  UPDATE event_deliveries SET claimed_until = NOW() + make_interval(secs => ?)
  WHERE id = ? AND status = ? AND (claimed_until IS NULL OR claimed_until < NOW())`,
		lease.Seconds(), id, models.EventDeliveryPending)
	return res.RowsAffected == 1, res.Error
}

func (r *eventRepository) RecordDelivery(ctx context.Context, d *models.EventDelivery) error {
	d.UpdatedAt = time.Now()
	if d.CreatedAt.IsZero() {
		d.CreatedAt = d.UpdatedAt
	}
	d.ClaimedUntil = nil
	return r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "destination_id"}, {Name: "event_id"}},
		DoUpdates: clause.AssignmentColumns([]string{
			"status", "attempts", "response_code", "last_error", "delivered_at", "claimed_until", "updated_at",
		}),
		// A late worker, one whose job was redelivered say, must not turn a
		// finished delivery back into pending or failed.
		Where: clause.Where{Exprs: []clause.Expression{clause.Expr{
			SQL:  "event_deliveries.status NOT IN (?, ?)",
			Vars: []any{models.EventDeliveryDelivered, models.EventDeliverySkipped},
		}}},
	}).Create(d).Error
}

func (r *eventRepository) GetDelivery(ctx context.Context, destinationID uuid.UUID, eventID string) (*models.EventDelivery, error) {
	var d models.EventDelivery
	err := r.db.WithContext(ctx).Where("destination_id = ? AND event_id = ?", destinationID, eventID).First(&d).Error
	if err != nil {
		return nil, err
	}
	return &d, nil
}

// MaxListedDeliveries bounds how far into a delivery log ListDeliveries counts
// and callers may page.
const MaxListedDeliveries = 10000

func (r *eventRepository) ListDeliveries(ctx context.Context, f DeliveryFilter) ([]models.EventDelivery, int64, error) {
	var subscription string
	if f.SubscriptionID != nil {
		selected, err := json.Marshal([]string{f.SubscriptionID.String()})
		if err != nil {
			return nil, 0, err
		}
		subscription = string(selected)
	}
	// Built afresh for the count and the page: a gorm query reused after
	// Count keeps the count's select.
	filtered := func() *gorm.DB {
		q := located(r.db.WithContext(ctx).Table("event_deliveries AS x").Where("x.ou_id = ?", f.OUID), f.Location)
		if f.DestinationID != nil {
			q = q.Where("x.destination_id = ?", *f.DestinationID)
		}
		if subscription != "" {
			q = q.Where("x.subscription_ids @> ?::jsonb", subscription)
		}
		if f.Status != "" {
			q = q.Where("x.status = ?", f.Status)
		}
		return q
	}
	var total int64
	counted := filtered().Select("1").Limit(MaxListedDeliveries)
	if err := r.db.WithContext(ctx).Table("(?) AS counted", counted).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var out []models.EventDelivery
	err := filtered().Select("x.*").Order("x.created_at DESC, x.id DESC").Limit(f.Limit).Offset(f.Offset).Find(&out).Error
	if err != nil {
		return nil, 0, err
	}
	return out, total, nil
}

func (r *eventRepository) FailStaleDeliveries(ctx context.Context, cutoff time.Time, reason string) (int64, error) {
	// created_at never follows updated_at, so it narrows the scan through
	// its index.
	res := r.db.WithContext(ctx).Exec(`
  UPDATE event_deliveries SET status = ?, last_error = ?, claimed_until = NULL, updated_at = NOW()
  WHERE status = ? AND created_at < ? AND updated_at < ? AND (claimed_until IS NULL OR claimed_until < NOW())`,
		models.EventDeliveryFailed, reason, models.EventDeliveryPending, cutoff, cutoff)
	return res.RowsAffected, res.Error
}

func (r *eventRepository) PruneDeliveries(ctx context.Context, cutoff time.Time) (int64, error) {
	res := r.db.WithContext(ctx).Where("created_at < ?", cutoff).Delete(&models.EventDelivery{})
	return res.RowsAffected, res.Error
}

// MonitorAlertWants rechecks current shared settings and monitor ownership before delivery.
func (r *eventRepository) MonitorAlertWants(ctx context.Context, ouID string, alertID, destinationID uuid.UUID, project, agent string) (bool, error) {
	var count int64
	err := r.db.WithContext(ctx).Table("monitor_alerts AS a").Joins("JOIN monitors m ON m.id = a.monitor_id").Where("a.id = ? AND a.ou_id = ? AND m.ou_id = ? AND m.project_name = ? AND m.agent_name = ? AND a.destination_ids @> ?::jsonb", alertID, ouID, ouID, project, agent, `[`+`"`+destinationID.String()+`"`+`]`).Count(&count).Error
	return count > 0, err
}

// The destination row is locked by callers, serializing this check with alert saves.
func monitorProjectsUsingDestination(tx *gorm.DB, ouID string, id uuid.UUID) ([]string, error) {
	var projects []string
	ids, err := json.Marshal([]string{id.String()})
	if err != nil {
		return nil, err
	}
	err = tx.Table("monitor_alerts AS a").Joins("JOIN monitors AS m ON m.id = a.monitor_id AND m.ou_id = a.ou_id").
		Where("a.ou_id = ? AND a.destination_ids @> ?::jsonb", ouID, string(ids)).Pluck("m.project_name", &projects).Error
	return projects, err
}

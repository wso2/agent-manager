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

package controller

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

const (
	copyStateTable       = "mod_observability_copy_state"
	evaluatorCopiesTable = "mod_observability_copy_evaluators"
	monitorCopiesTable   = "mod_observability_copy_monitors"
	judgeCopiesTable     = "mod_observability_copy_judges"
	// copyBatch is how many rows one insert of a full copy holds at most.
	copyBatch = 200
)

// The kinds of monitor: one that runs every interval from now on, and one that runs once over a past window.
const (
	monitorFuture = "future"
	monitorPast   = "past"
)

// copyStateRow is the number of the newest message from amp-api the copy of the settings holds.
type copyStateRow struct {
	Part string `gorm:"column:part;primaryKey"`
	Seq  int64  `gorm:"column:seq"`
}

func (copyStateRow) TableName() string { return copyStateTable }

// evaluatorCopy is a custom evaluator as a run needs it.
type evaluatorCopy struct {
	ID         string `gorm:"column:id;primaryKey"`
	OrgID      string `gorm:"column:org_id"`
	Identifier string `gorm:"column:identifier"`
	Kind       string `gorm:"column:kind"`
	Level      string `gorm:"column:level"`
	Source     string `gorm:"column:source"`
}

func (evaluatorCopy) TableName() string { return evaluatorCopiesTable }

// monitorCopy is a monitor as its runs need it, when the schedule makes its next run, and when it was last started after a stop.
type monitorCopy struct {
	ID              string                      `gorm:"column:id;primaryKey"`
	OrgID           string                      `gorm:"column:org_id"`
	ProjectID       string                      `gorm:"column:project_id"`
	AgentID         string                      `gorm:"column:agent_id"`
	Name            string                      `gorm:"column:name"`
	Kind            string                      `gorm:"column:kind"`
	IntervalMinutes *int                        `gorm:"column:interval_minutes"`
	TraceStart      *time.Time                  `gorm:"column:trace_start"`
	TraceEnd        *time.Time                  `gorm:"column:trace_end"`
	SamplingPPM     int                         `gorm:"column:sampling_ppm"`
	Started         bool                        `gorm:"column:started"`
	Evaluators      []obsproto.MonitorEvaluator `gorm:"column:evaluators;serializer:json"`
	NextRunAt       *time.Time                  `gorm:"column:next_run_at"`
	StartedAt       *time.Time                  `gorm:"column:started_at"`
}

func (monitorCopy) TableName() string { return monitorCopiesTable }

// judgeCopy is an organization's judge connection; its key is sealed with the plane's own key.
type judgeCopy struct {
	OrgID        string  `gorm:"column:org_id;primaryKey"`
	BaseURL      string  `gorm:"column:base_url"`
	Model        string  `gorm:"column:model"`
	APIKeyHeader string  `gorm:"column:api_key_header"`
	SealedAPIKey *string `gorm:"column:sealed_api_key"`
}

func (judgeCopy) TableName() string { return judgeCopiesTable }

var (
	// errOlderCopy is a full copy read before changes the plane already holds.
	errOlderCopy = errors.New("the full copy is older than the changes held; asking for a new one")
	// errCopyOvertaken is a full copy during which another observability-controller on the database kept a change.
	errCopyOvertaken = errors.New("another observability-controller kept a change during the full copy; asking for a new one")
)

// orgSettings are the settings of one organization that arrived so far in a full copy.
type orgSettings struct {
	evaluators []obsproto.Evaluator
	monitors   []obsproto.Monitor
	judge      *obsproto.JudgeConnection
	// keepJudge is set when amp-api could not read the judge connection: the one held stays.
	keepJudge bool
}

// fullCopy is a full copy while its pieces arrive.
type fullCopy struct {
	// seq is the message number the copy was read at, and held the one the database held when it began.
	seq, held int64
	pieces    int
	// waiting are the organizations whose settings have not all arrived, and whole those whose settings were replaced.
	waiting map[string]*orgSettings
	whole   map[string]bool
}

// Settings keeps observability-controller's copy of the evaluation settings amp-api owns, in the plane's own database.
type Settings struct {
	db     *gorm.DB
	sealer *Sealer
	// resync opens the channel again, which brings a new full copy.
	resync func()
	log    *slog.Logger
	now    func() time.Time

	mu sync.Mutex
	// turnedBack is set once a full copy older than the changes held was refused; the next one is kept whatever its number.
	turnedBack bool
	// copying is the full copy arriving now, if any.
	copying *fullCopy
}

// NewSettings keeps the copy in db, sealing judge keys with sealer; resync is called when a change could not be kept.
func NewSettings(db *gorm.DB, sealer *Sealer, resync func(), log *slog.Logger) *Settings {
	return &Settings{db: db, sealer: sealer, resync: resync, log: log, now: dbx.Now}
}

// lockCopy takes the copy's lock for the rest of tx and returns the number of the newest message the copy holds.
func lockCopy(tx *gorm.DB) (int64, error) {
	if err := dbx.LockRow(tx, copyStateTable, "seq", "part = ?", obsproto.CopySettings); err != nil {
		return 0, fmt.Errorf("locking the copy of the settings: %w", err)
	}
	var state copyStateRow
	err := tx.Where("part = ?", obsproto.CopySettings).Take(&state).Error
	return state.Seq, err
}

// setCopySeq records seq as the newest message the copy holds.
func setCopySeq(tx *gorm.DB, seq int64) error {
	return tx.Model(&copyStateRow{}).Where("part = ?", obsproto.CopySettings).Update("seq", seq).Error
}

// BeginCopy starts a full copy read at message number seq. One older than the changes held is refused once, so the
// channel opens again for a newer one. The copy's number is written when the copy ends.
func (s *Settings) BeginCopy(ctx context.Context, seq int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.copying = nil
	var held int64
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		if held, err = lockCopy(tx); err != nil {
			return err
		}
		if seq < held && !s.turnedBack {
			return errOlderCopy
		}
		return nil
	})
	s.turnedBack = errors.Is(err, errOlderCopy)
	if err == nil {
		s.copying = &fullCopy{seq: seq, held: held, waiting: map[string]*orgSettings{}, whole: map[string]bool{}}
	}
	return err
}

// lockCopyFor takes the copy's lock for the rest of tx and checks that no other observability-controller kept a change since c began.
func lockCopyFor(tx *gorm.DB, c *fullCopy) error {
	held, err := lockCopy(tx)
	switch {
	case err != nil:
		return err
	case held != c.held:
		return errCopyOvertaken
	}
	return nil
}

// CopyPiece takes one piece of the settings in a full copy. An organization's settings replace what the plane holds of
// it once the piece that completes them arrived, in one transaction; until then the plane keeps what it holds. A copy
// during which another observability-controller kept a change writes nothing more and is refused, so a new one is asked for.
func (s *Settings) CopyPiece(ctx context.Context, piece json.RawMessage) error {
	var p obsproto.Settings
	if err := json.Unmarshal(piece, &p); err != nil {
		return errors.New("amp-api's full copy holds no readable settings")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.copying
	if c == nil {
		return errors.New("a piece of the settings arrived outside a full copy")
	}
	of := func(orgID string) *orgSettings {
		if c.waiting[orgID] == nil {
			c.waiting[orgID] = &orgSettings{}
		}
		return c.waiting[orgID]
	}
	for _, ev := range p.Evaluators {
		of(ev.OrgID).evaluators = append(of(ev.OrgID).evaluators, ev)
	}
	for _, m := range p.Monitors {
		of(m.OrgID).monitors = append(of(m.OrgID).monitors, m)
	}
	for _, j := range p.Judges {
		of(j.OrgID).judge = &j
	}
	for _, orgID := range p.JudgesUnread {
		of(orgID).keepJudge = true
	}
	now := s.now()
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockCopyFor(tx, c); err != nil {
			return err
		}
		for _, orgID := range p.Complete {
			if err := s.replaceOrg(tx, orgID, *of(orgID), now); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, errCopyOvertaken) {
			s.copying = nil
		}
		return err
	}
	for _, orgID := range p.Complete {
		delete(c.waiting, orgID)
		c.whole[orgID] = true
	}
	c.pieces++
	return nil
}

// EndCopy drops the settings of every organization the full copy did not hold and records the copy's number. A copy
// that brought no settings, only a part of an organization's, or during which another observability-controller kept a
// change, is refused.
func (s *Settings) EndCopy(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.copying
	s.copying = nil
	switch {
	case c == nil || c.pieces == 0:
		return errors.New("amp-api's full copy holds no settings")
	case len(c.waiting) > 0:
		return errors.New("amp-api's full copy ended before an organization's settings were whole")
	}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockCopyFor(tx, c); err != nil {
			return err
		}
		for _, model := range []any{&evaluatorCopy{}, &monitorCopy{}, &judgeCopy{}} {
			var held []string
			if err := tx.Model(model).Distinct().Pluck("org_id", &held).Error; err != nil {
				return err
			}
			gone := slices.DeleteFunc(held, func(orgID string) bool { return c.whole[orgID] })
			for _, chunk := range dbx.Chunks(gone) {
				if err := tx.Where("org_id IN ?", chunk).Delete(model).Error; err != nil {
					return err
				}
			}
		}
		return setCopySeq(tx, c.seq)
	})
	if err == nil {
		s.log.InfoContext(ctx, "observability-controller: kept amp-api's full copy of the evaluation settings", "organizations", len(c.whole))
	}
	return err
}

// replaceOrg makes the settings held of one organization exactly those given. A monitor that stays keeps its row, and so its schedule.
func (s *Settings) replaceOrg(tx *gorm.DB, orgID string, o orgSettings, now time.Time) error {
	if err := tx.Where("org_id = ?", orgID).Delete(&evaluatorCopy{}).Error; err != nil {
		return err
	}
	evaluators := make([]evaluatorCopy, len(o.evaluators))
	for i, ev := range o.evaluators {
		evaluators[i] = evaluatorCopyOf(ev)
	}
	if len(evaluators) > 0 {
		if err := tx.CreateInBatches(&evaluators, copyBatch).Error; err != nil {
			return err
		}
	}
	if !o.keepJudge {
		if err := tx.Where("org_id = ?", orgID).Delete(&judgeCopy{}).Error; err != nil {
			return err
		}
	}
	if o.judge != nil {
		row, err := s.judgeCopyOf(*o.judge)
		if err != nil {
			return err
		}
		if err := tx.Create(&row).Error; err != nil {
			return err
		}
	}
	keep := make(map[string]bool, len(o.monitors))
	for _, m := range o.monitors {
		keep[m.ID] = true
		if err := s.putMonitor(tx, m, now); err != nil {
			return err
		}
	}
	var held []string
	if err := tx.Model(&monitorCopy{}).Where("org_id = ?", orgID).Pluck("id", &held).Error; err != nil {
		return err
	}
	gone := slices.DeleteFunc(held, func(id string) bool { return keep[id] })
	for _, chunk := range dbx.Chunks(gone) {
		if err := tx.Where("id IN ?", chunk).Delete(&monitorCopy{}).Error; err != nil {
			return err
		}
	}
	return nil
}

// Changed keeps one setting as amp-api sent it, or drops it when it was deleted. A change numbered at or before the
// one the database holds is skipped, and so is one at or before a full copy this observability-controller is taking: the
// copy has it. When keeping it fails the channel is opened again, so a new full copy brings it and no later change is
// kept before it.
func (s *Settings) Changed(ctx context.Context, msg obsproto.Message) error {
	var c obsproto.SettingChanged
	if !readBody(msg, &c) || !isUUID(c.OrgID) {
		s.log.WarnContext(ctx, "observability-controller: amp-api sent a setting change that is not readable; dropping it", "message", msg.ID)
		return nil
	}
	// Held to the end, so no full copy begins between this check and the write.
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.copying != nil && msg.Seq <= s.copying.seq {
		return nil
	}
	now := s.now()
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		held, err := lockCopy(tx)
		if err != nil || msg.Seq <= held {
			return err
		}
		if err := s.apply(tx, c, now); err != nil {
			return err
		}
		return setCopySeq(tx, msg.Seq)
	})
	if err != nil {
		s.log.WarnContext(ctx, "observability-controller: keeping a setting change failed; asking amp-api for a full copy",
			"setting", c.Setting, "org", c.OrgID, "error", err)
		s.resync()
	}
	return err
}

// apply keeps or drops the one setting c names.
func (s *Settings) apply(tx *gorm.DB, c obsproto.SettingChanged, now time.Time) error {
	switch {
	case c.Setting == obsproto.SettingEvaluator && c.Deleted:
		return tx.Where("org_id = ? AND id = ?", c.OrgID, c.ID).Delete(&evaluatorCopy{}).Error
	case c.Setting == obsproto.SettingEvaluator && c.Evaluator != nil && c.Evaluator.OrgID == c.OrgID:
		row := evaluatorCopyOf(*c.Evaluator)
		// Its identifier is free: another evaluator that had it is gone in amp-api.
		if err := tx.Where("org_id = ? AND identifier = ? AND id <> ?", row.OrgID, row.Identifier, row.ID).Delete(&evaluatorCopy{}).Error; err != nil {
			return err
		}
		return tx.Save(&row).Error
	case c.Setting == obsproto.SettingMonitor && c.Deleted:
		return tx.Where("org_id = ? AND id = ?", c.OrgID, c.ID).Delete(&monitorCopy{}).Error
	case c.Setting == obsproto.SettingMonitor && c.Monitor != nil && c.Monitor.OrgID == c.OrgID:
		return s.putMonitor(tx, *c.Monitor, now)
	case c.Setting == obsproto.SettingJudge && c.Unread:
		return nil
	case c.Setting == obsproto.SettingJudge && c.Deleted:
		return tx.Where("org_id = ?", c.OrgID).Delete(&judgeCopy{}).Error
	case c.Setting == obsproto.SettingJudge && c.Judge != nil && c.Judge.OrgID == c.OrgID:
		row, err := s.judgeCopyOf(*c.Judge)
		if err != nil {
			return err
		}
		return tx.Save(&row).Error
	}
	return fmt.Errorf("a %q change without its setting", c.Setting)
}

// putMonitor keeps a monitor and sets when it runs next: a new one, one started again and a future one whose interval
// got shorter run from now, a stopped one not at all, and a past one again when its window, sampling rate or
// evaluators changed. Any other keeps its time.
// One started again also keeps the time of the start, which no later window begins before. Stopping it fails its
// waiting runs, so none starts after the stop.
func (s *Settings) putMonitor(tx *gorm.DB, m obsproto.Monitor, now time.Time) error {
	row := monitorCopy{
		ID: m.ID, OrgID: m.OrgID, ProjectID: m.ProjectID, AgentID: m.AgentID, Name: m.Name, Kind: m.Kind,
		IntervalMinutes: m.IntervalMinutes, TraceStart: m.TraceStart, TraceEnd: m.TraceEnd,
		SamplingPPM: m.SamplingPPM, Started: m.Started, Evaluators: m.Evaluators,
	}
	if row.Evaluators == nil {
		row.Evaluators = []obsproto.MonitorEvaluator{}
	}
	// Locked before it is read, so its next run time is not one the scheduler has just moved on.
	if err := dbx.LockRow(tx, monitorCopiesTable, "started", "org_id = ? AND id = ?", m.OrgID, m.ID); err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	var held []monitorCopy
	if err := tx.Where("id = ?", m.ID).Find(&held).Error; err != nil {
		return err
	}
	switch {
	case !row.Started:
	case len(held) == 0:
		row.NextRunAt = &now
	case !held[0].Started:
		row.NextRunAt, row.StartedAt = &now, &now
	case row.Kind == monitorPast && !sameRun(held[0], row),
		row.Kind == monitorFuture && shorter(row.IntervalMinutes, held[0].IntervalMinutes):
		row.NextRunAt, row.StartedAt = &now, held[0].StartedAt
	default:
		row.NextRunAt, row.StartedAt = held[0].NextRunAt, held[0].StartedAt
	}
	if err := tx.Save(&row).Error; err != nil {
		return err
	}
	if len(held) == 1 && held[0].Started && !row.Started {
		return failWaitingRuns(tx, row.OrgID, row.ID, errMonitorStopped, now)
	}
	return nil
}

// AgentDeleted handles an agent.deleted message: it drops the agent's monitors, and with them their runs and totals.
func (s *Settings) AgentDeleted(ctx context.Context, msg obsproto.Message) error {
	var agent obsproto.AgentDeleted
	if !readBody(msg, &agent) || !isUUID(agent.OrgID) || !isUUID(agent.AgentID) {
		return nil
	}
	return s.db.WithContext(ctx).Where("org_id = ? AND agent_id = ?", agent.OrgID, agent.AgentID).Delete(&monitorCopy{}).Error
}

// shorter reports whether interval a is set and shorter than b.
func shorter(a, b *int) bool { return a != nil && b != nil && *a < *b }

// sameRun reports whether a past monitor's run would score the same: the window, sampling rate and evaluators are unchanged.
func sameRun(a, b monitorCopy) bool {
	sameTime := func(x, y *time.Time) bool { return (x == nil) == (y == nil) && (x == nil || x.Equal(*y)) }
	ea, errA := json.Marshal(a.Evaluators)
	eb, errB := json.Marshal(b.Evaluators)
	return errA == nil && errB == nil && bytes.Equal(ea, eb) && a.SamplingPPM == b.SamplingPPM &&
		sameTime(a.TraceStart, b.TraceStart) && sameTime(a.TraceEnd, b.TraceEnd)
}

func evaluatorCopyOf(ev obsproto.Evaluator) evaluatorCopy {
	return evaluatorCopy{ID: ev.ID, OrgID: ev.OrgID, Identifier: ev.Identifier, Kind: ev.Kind, Level: ev.Level, Source: ev.Source}
}

// judgeCopyOf is the judge connection's row, its key sealed.
func (s *Settings) judgeCopyOf(j obsproto.JudgeConnection) (judgeCopy, error) {
	row := judgeCopy{OrgID: j.OrgID, BaseURL: j.BaseURL, Model: j.Model, APIKeyHeader: j.APIKeyHeader}
	if j.APIKey == "" {
		return row, nil
	}
	sealed, err := s.sealer.Seal(j.APIKey)
	if err != nil {
		return row, err
	}
	row.SealedAPIKey = &sealed
	return row, nil
}

// Judge is an organization's judge connection with its key opened; nil when none is set.
func (s *Settings) Judge(ctx context.Context, orgID string) (*obsproto.JudgeConnection, error) {
	var rows []judgeCopy
	if err := s.db.WithContext(ctx).Where("org_id = ?", orgID).Find(&rows).Error; err != nil || len(rows) == 0 {
		return nil, err
	}
	conn := &obsproto.JudgeConnection{OrgID: orgID, BaseURL: rows[0].BaseURL, Model: rows[0].Model, APIKeyHeader: rows[0].APIKeyHeader}
	if rows[0].SealedAPIKey == nil {
		return conn, nil
	}
	key, err := s.sealer.Open(*rows[0].SealedAPIKey)
	if err != nil {
		return nil, fmt.Errorf("the judge connection's key: %w", err)
	}
	conn.APIKey = key
	return conn, nil
}

// isUUID reports whether s is a UUID, as every ID amp-api sends is.
func isUUID(s string) bool { return uuid.Validate(s) == nil }

// readBody reads a message's body into v; false when it is not readable.
func readBody(msg obsproto.Message, v any) bool { return json.Unmarshal(msg.Body, v) == nil }

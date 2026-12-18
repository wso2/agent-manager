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

package observability

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// copyPieceBytes is about how large one piece of the settings in a full copy gets: far below what a plane reads in one message.
const copyPieceBytes = 1 << 20

// errJudgeKeyUnread is a judge connection whose key the secret store could not give.
var errJudgeKeyUnread = errors.New("the judge key could not be read")

// settingsCopy gives each plane its copy of the evaluation settings: all of them when it connects, then each change.
type settingsCopy struct {
	db      func() *gorm.DB
	secrets func() modkit.Secrets
	hub     *hub
}

// changed queues, in tx, the message that one setting of orgID changed or was deleted, for the plane that serves
// orgID, or none when no plane does. It carries only the setting's name and ID: what the setting is, and the judge
// key, are read when the message is sent.
func (s settingsCopy) changed(ctx context.Context, tx *gorm.DB, orgID, setting, id string) error {
	plane, err := s.hub.planeFor(ctx, tx, orgID)
	if err != nil || plane == "" {
		return err
	}
	if err := s.changedOn(ctx, tx, plane, orgID, setting, id); err != nil {
		return err
	}
	// Queueing waited for the plane's lock, so a move off it that read the settings before this change has committed:
	// the plane the organization is on now gets the change too.
	now, err := s.hub.planeFor(ctx, tx, orgID)
	if err != nil || now == "" || now == plane {
		return err
	}
	return s.changedOn(ctx, tx, now, orgID, setting, id)
}

// changedOn queues the setting.changed message for plane in tx.
func (s settingsCopy) changedOn(ctx context.Context, tx *gorm.DB, plane, orgID, setting, id string) error {
	return s.hub.queueTx(ctx, tx, plane, outbound{
		ID: uuid.NewString(), Kind: obsproto.KindSettingChanged,
		Body: obsproto.SettingChanged{OrgID: orgID, Setting: setting, ID: id},
	})
}

// moved queues, in tx, a change of every setting of orgID for the plane it left and the plane it is on now: the one it
// left gets each as deleted, so it stops running the organization's monitors and drops its judge key, and the one it
// is on gets each as it is.
func (s settingsCopy) moved(ctx context.Context, tx *gorm.DB, orgID, from string) error {
	now, err := s.hub.planeFor(ctx, tx, orgID)
	if err != nil {
		return err
	}
	db := tx.WithContext(ctx)
	var evaluators, monitors, judges []string
	if err := db.Model(&evaluatorRow{}).Where("org_id = ?", orgID).Order("id").Pluck("id", &evaluators).Error; err != nil {
		return err
	}
	if err := db.Model(&monitorRow{}).Where("org_id = ?", orgID).Order("id").Pluck("id", &monitors).Error; err != nil {
		return err
	}
	if err := db.Model(&judgeConnectionRow{}).Where("org_id = ?", orgID).Pluck("org_id", &judges).Error; err != nil {
		return err
	}
	for _, plane := range []string{from, now} {
		if plane == "" {
			continue
		}
		for _, id := range evaluators {
			if err := s.changedOn(ctx, tx, plane, orgID, obsproto.SettingEvaluator, id); err != nil {
				return err
			}
		}
		for _, id := range monitors {
			if err := s.changedOn(ctx, tx, plane, orgID, obsproto.SettingMonitor, id); err != nil {
				return err
			}
		}
		if len(judges) > 0 {
			if err := s.changedOn(ctx, tx, plane, orgID, obsproto.SettingJudge, ""); err != nil {
				return err
			}
		}
	}
	return nil
}

// current completes a setting.changed message with the setting as it is now; one that is gone, or whose organization
// plane doesn't serve, is sent as deleted. A judge connection whose key can't be read is sent as unread, so the plane
// keeps the one it holds and the messages after this one go on.
func (s settingsCopy) current(ctx context.Context, plane string, body json.RawMessage) (json.RawMessage, error) {
	var c obsproto.SettingChanged
	if err := json.Unmarshal(body, &c); err != nil {
		return nil, fmt.Errorf("reading a setting.changed message: %w", err)
	}
	c.Deleted, c.Evaluator, c.Monitor, c.Judge = true, nil, nil, nil
	db := s.db().WithContext(ctx)
	serving, err := s.hub.planeFor(ctx, db, c.OrgID)
	if err != nil {
		return nil, err
	}
	if serving != plane {
		return json.Marshal(c)
	}
	switch c.Setting {
	case obsproto.SettingEvaluator:
		var rows []evaluatorRow
		if err = db.Where("org_id = ? AND id = ?", c.OrgID, c.ID).Find(&rows).Error; err == nil && len(rows) == 1 {
			ev := rows[0].copy()
			c.Deleted, c.Evaluator = false, &ev
		}
	case obsproto.SettingMonitor:
		var monitors []obsproto.Monitor
		if monitors, err = copyMonitors(db, "org_id = ? AND id = ?", c.OrgID, c.ID); err == nil && len(monitors) == 1 {
			c.Deleted, c.Monitor = false, &monitors[0]
		}
	case obsproto.SettingJudge:
		var judge *obsproto.JudgeConnection
		switch judge, err = s.judge(ctx, c.OrgID); {
		case errors.Is(err, errJudgeKeyUnread):
			s.judgeUnread(ctx, c.OrgID, err)
			c.Deleted, c.Unread, err = false, true, nil
		case err == nil && judge != nil:
			c.Deleted, c.Judge = false, judge
		}
	}
	if err != nil {
		return nil, err
	}
	return json.Marshal(c)
}

// full sends the settings part of plane's full copy: every setting of the organizations it serves, one organization
// after the other, in pieces of about copyPieceBytes. An organization whose judge key can't be read is sent without
// its judge connection, which the plane then keeps as it holds it.
func (s settingsCopy) full(ctx context.Context, plane string, send func(piece any) error) error {
	db := s.db().WithContext(ctx)
	serves, err := s.hub.serves(ctx, db, plane)
	if err != nil {
		return err
	}
	byOrg := map[string]*obsproto.Settings{}
	of := func(orgID string) *obsproto.Settings {
		if byOrg[orgID] == nil {
			byOrg[orgID] = &obsproto.Settings{}
		}
		return byOrg[orgID]
	}
	var evaluators []evaluatorRow
	if err := db.Order("org_id, id").Find(&evaluators).Error; err != nil {
		return err
	}
	for _, row := range evaluators {
		of(row.OrgID).Evaluators = append(of(row.OrgID).Evaluators, row.copy())
	}
	monitors, err := copyMonitors(db, "")
	if err != nil {
		return err
	}
	for _, m := range monitors {
		of(m.OrgID).Monitors = append(of(m.OrgID).Monitors, m)
	}
	var judged []string
	if err := db.Model(&judgeConnectionRow{}).Pluck("org_id", &judged).Error; err != nil {
		return err
	}
	for _, orgID := range judged {
		of(orgID)
	}

	piece, size := newSettingsPiece(), 0
	// room sends the piece first when v would make it larger than copyPieceBytes.
	room := func(v any) error {
		raw, err := json.Marshal(v)
		if err != nil {
			return err
		}
		if size > 0 && size+len(raw) > copyPieceBytes {
			if err := send(piece); err != nil {
				return err
			}
			piece, size = newSettingsPiece(), 0
		}
		size += len(raw)
		return nil
	}
	for _, orgID := range slices.Sorted(maps.Keys(byOrg)) {
		if !serves(orgID) {
			continue
		}
		for _, ev := range byOrg[orgID].Evaluators {
			if err := room(ev); err != nil {
				return err
			}
			piece.Evaluators = append(piece.Evaluators, ev)
		}
		for _, m := range byOrg[orgID].Monitors {
			if err := room(m); err != nil {
				return err
			}
			piece.Monitors = append(piece.Monitors, m)
		}
		switch judge, err := s.judge(ctx, orgID); {
		case errors.Is(err, errJudgeKeyUnread):
			s.judgeUnread(ctx, orgID, err)
			piece.JudgesUnread = append(piece.JudgesUnread, orgID)
			size += len(orgID) + 3
		case err != nil:
			return err
		case judge != nil:
			if err := room(*judge); err != nil {
				return err
			}
			piece.Judges = append(piece.Judges, *judge)
		}
		// Each ID adds a quoted list entry to the piece.
		piece.Complete = append(piece.Complete, orgID)
		size += len(orgID) + 3
	}
	// The last piece is sent even when it is empty, so the plane knows the settings arrived.
	return send(piece)
}

// newSettingsPiece is an empty piece of the settings in a full copy.
func newSettingsPiece() obsproto.Settings {
	return obsproto.Settings{Evaluators: []obsproto.Evaluator{}, Monitors: []obsproto.Monitor{}, Judges: []obsproto.JudgeConnection{}}
}

// judgeUnread logs that orgID's judge key could not be read, once for each time it was needed.
func (s settingsCopy) judgeUnread(ctx context.Context, orgID string, err error) {
	s.hub.log.WarnContext(ctx, "observability: an organization's judge key could not be read; observability-controller keeps the judge connection it holds",
		"org", orgID, "error", err)
}

// copy is the evaluator as a plane keeps it.
func (row evaluatorRow) copy() obsproto.Evaluator {
	return obsproto.Evaluator{OrgID: row.OrgID, ID: row.ID, Identifier: row.Identifier, Kind: row.Kind, Level: row.Level, Source: row.Source}
}

// copyMonitors are the monitors where matches, all of them when it is empty, with their evaluators, as a plane keeps them.
func copyMonitors(db *gorm.DB, where string, args ...any) ([]obsproto.Monitor, error) {
	q := db
	if where != "" {
		q = db.Where(where, args...)
	}
	var rows []monitorRow
	if err := q.Order("org_id, id").Find(&rows).Error; err != nil || len(rows) == 0 {
		return nil, err
	}
	ids := make([]string, len(rows))
	for i, row := range rows {
		ids[i] = row.ID
	}
	byMonitor := map[string][]obsproto.MonitorEvaluator{}
	for _, chunk := range dbx.Chunks(ids) {
		var evals []monitorEvaluatorRow
		if err := db.Where("monitor_id IN ?", chunk).Order("monitor_id, sort_order").Find(&evals).Error; err != nil {
			return nil, err
		}
		for _, ev := range evals {
			byMonitor[ev.MonitorID] = append(byMonitor[ev.MonitorID], obsproto.MonitorEvaluator{
				Name: ev.Name, Identifier: ev.Identifier, DisplayName: ev.DisplayName, Config: ev.Config,
			})
		}
	}
	out := make([]obsproto.Monitor, len(rows))
	for i, row := range rows {
		out[i] = obsproto.Monitor{
			OrgID: row.OrgID, ID: row.ID, ProjectID: row.ProjectID, AgentID: row.AgentID, Name: row.Name, Kind: row.Kind,
			IntervalMinutes: row.IntervalMinutes, TraceStart: row.TraceStart, TraceEnd: row.TraceEnd,
			SamplingPPM: row.SamplingPPM, Started: row.Started, Evaluators: nonNil(byMonitor[row.ID]),
		}
	}
	return out, nil
}

// judge is orgID's judge connection with its key, both read under the connection's lock so a change can't pair one
// address with another's key; nil when none is set, and errJudgeKeyUnread when the secret store can't give the key.
func (s settingsCopy) judge(ctx context.Context, orgID string) (*obsproto.JudgeConnection, error) {
	var conn *obsproto.JudgeConnection
	err := s.db().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := dbx.LockRow(tx, judgeConnectionsTable, "updated_at", "org_id = ?", orgID); err != nil {
			return err
		}
		var row judgeConnectionRow
		if err := tx.Where("org_id = ?", orgID).Take(&row).Error; err != nil {
			return err
		}
		conn = &obsproto.JudgeConnection{OrgID: orgID, BaseURL: row.BaseURL, Model: row.Model, APIKeyHeader: cmp.Or(row.APIKeyHeader, defaultJudgeHeader)}
		if !row.HasAPIKey {
			return nil
		}
		key, err := s.secrets().In(tx).Get(ctx, orgID, judgeKeyPath)
		if errors.Is(err, modkit.ErrNotFound) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("%w: %w", errJudgeKeyUnread, err)
		}
		conn.APIKey = key
		return nil
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil //nolint:nilnil // no judge connection is a value, not a failure
	}
	if err != nil {
		return nil, fmt.Errorf("reading a judge connection: %w", err)
	}
	return conn, nil
}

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
	"context"
	"encoding/json"
	"log/slog"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/planedb"
)

// Organizations as amp-api names them.
var (
	orgOne   = "01000000-0000-4000-8000-000000000000"
	orgTwo   = "02000000-0000-4000-8000-000000000000"
	orgThree = "03000000-0000-4000-8000-000000000000"
)

// planeDB is a new SQLite database with the plane's tables.
func planeDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := planedb.Open(context.Background(), planedb.Config{File: filepath.Join(t.TempDir(), "observability.db")}, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	t.Cleanup(func() { planedb.Close(db) })
	return db
}

// testSettings is a copy of the settings in db, on a clock the test moves, counting how often it asked for a full copy.
type testSettings struct {
	*Settings
	db      *gorm.DB
	clock   time.Time
	resyncs atomic.Int32
}

func newTestSettings(t *testing.T, db *gorm.DB) *testSettings {
	t.Helper()
	sealer, _ := newSealer(t)
	ts := &testSettings{db: db, clock: testNow}
	ts.Settings = NewSettings(db, sealer, func() { ts.resyncs.Add(1) }, slog.New(slog.DiscardHandler))
	ts.now = func() time.Time { return ts.clock }
	return ts
}

// copy applies a full copy read at seq, with the settings in one piece that completes every organization it holds.
func (ts *testSettings) copy(t *testing.T, seq int64, full obsproto.Settings) error {
	t.Helper()
	for _, ev := range full.Evaluators {
		full.Complete = append(full.Complete, ev.OrgID)
	}
	for _, m := range full.Monitors {
		full.Complete = append(full.Complete, m.OrgID)
	}
	for _, j := range full.Judges {
		full.Complete = append(full.Complete, j.OrgID)
	}
	slices.Sort(full.Complete)
	full.Complete = slices.Compact(full.Complete)
	return ts.pieces(t, seq, full)
}

// pieces applies a full copy read at seq whose settings are the pieces given.
func (ts *testSettings) pieces(t *testing.T, seq int64, pieces ...obsproto.Settings) error {
	t.Helper()
	ctx := context.Background()
	if err := ts.BeginCopy(ctx, seq); err != nil {
		return err
	}
	for _, piece := range pieces {
		raw, err := json.Marshal(piece)
		require.NoError(t, err)
		if err := ts.CopyPiece(ctx, raw); err != nil {
			return err
		}
	}
	return ts.EndCopy(ctx)
}

// change applies one setting change numbered seq.
func (ts *testSettings) change(t *testing.T, seq int64, c obsproto.SettingChanged) error {
	t.Helper()
	body, err := json.Marshal(c)
	require.NoError(t, err)
	return ts.Changed(context.Background(), obsproto.Message{ID: uuid.NewString(), Kind: obsproto.KindSettingChanged, Seq: seq, Body: body})
}

// monitor is the monitor's row; nil when the copy holds none.
func (ts *testSettings) monitor(t *testing.T, id string) *monitorCopy {
	t.Helper()
	var rows []monitorCopy
	require.NoError(t, ts.db.Where("id = ?", id).Find(&rows).Error)
	if len(rows) == 0 {
		return nil
	}
	return &rows[0]
}

// held is how many rows the copy holds of each setting.
func (ts *testSettings) held(t *testing.T) (evaluators, monitors, judges int64) {
	t.Helper()
	require.NoError(t, ts.db.Model(&evaluatorCopy{}).Count(&evaluators).Error)
	require.NoError(t, ts.db.Model(&monitorCopy{}).Count(&monitors).Error)
	require.NoError(t, ts.db.Model(&judgeCopy{}).Count(&judges).Error)
	return evaluators, monitors, judges
}

func futureMonitor(org string, minutes int) obsproto.Monitor {
	return obsproto.Monitor{
		OrgID: org, ID: uuid.NewString(), ProjectID: uuid.NewString(), AgentID: uuid.NewString(), Name: "quality", Kind: monitorFuture,
		IntervalMinutes: &minutes, SamplingPPM: 1_000_000, Started: true,
		Evaluators: []obsproto.MonitorEvaluator{{Name: "Accuracy", Identifier: "accuracy", DisplayName: "Accuracy", Config: map[string]any{"temperature": 0.5}}},
	}
}

func pastMonitor(org string, start, end time.Time) obsproto.Monitor {
	m := futureMonitor(org, 0)
	m.Name, m.Kind, m.IntervalMinutes, m.TraceStart, m.TraceEnd = "last-week", monitorPast, nil, &start, &end
	return m
}

func monitorChange(m obsproto.Monitor) obsproto.SettingChanged {
	return obsproto.SettingChanged{OrgID: m.OrgID, Setting: obsproto.SettingMonitor, ID: m.ID, Monitor: &m}
}

func judgeEvaluator(org, identifier string) obsproto.Evaluator {
	return obsproto.Evaluator{OrgID: org, ID: uuid.NewString(), Identifier: identifier, Kind: "llm_judge", Level: "trace", Source: "Rate: {trace.output}"}
}

// TestFullCopyReplacesWhatThePlaneHolds: after a full copy the plane holds exactly its settings, so one deleted while
// the plane was away is gone, and a monitor that stays keeps its schedule.
func TestFullCopyReplacesWhatThePlaneHolds(t *testing.T) { eachDB(t, fullCopyReplaces) }

func fullCopyReplaces(t *testing.T, db *gorm.DB) {
	ts := newTestSettings(t, db)
	stays, goes := futureMonitor(orgOne, 60), futureMonitor(orgTwo, 30)
	polite, kind := judgeEvaluator(orgOne, "polite"), judgeEvaluator(orgOne, "kind")
	require.NoError(t, ts.copy(t, 4, obsproto.Settings{
		Evaluators: []obsproto.Evaluator{polite, kind},
		Monitors:   []obsproto.Monitor{stays, goes},
		Judges:     []obsproto.JudgeConnection{{OrgID: orgOne, BaseURL: "https://llm.example.com/v1", Model: "m"}, {OrgID: orgTwo, BaseURL: "http://fake-llm:8080", Model: "small"}},
	}))
	e, m, j := ts.held(t)
	assert.Equal(t, []int64{2, 2, 2}, []int64{e, m, j})
	first := ts.monitor(t, stays.ID)
	require.NotNil(t, first.NextRunAt)
	assert.True(t, first.NextRunAt.Equal(testNow), "a new started monitor runs from now")
	assert.Equal(t, stays.Evaluators, first.Evaluators)

	ts.clock = testNow.Add(10 * time.Minute)
	stays.Name = "renamed"
	replaced := judgeEvaluator(orgOne, "polite")
	require.NoError(t, ts.copy(t, 9, obsproto.Settings{
		Evaluators: []obsproto.Evaluator{replaced},
		Monitors:   []obsproto.Monitor{stays},
		Judges:     []obsproto.JudgeConnection{{OrgID: orgTwo, BaseURL: "http://fake-llm:8080", Model: "large"}},
	}))
	e, m, j = ts.held(t)
	assert.Equal(t, []int64{1, 1, 1}, []int64{e, m, j}, "what the copy doesn't hold is gone")
	assert.Nil(t, ts.monitor(t, goes.ID))
	kept := ts.monitor(t, stays.ID)
	assert.Equal(t, "renamed", kept.Name)
	assert.True(t, kept.NextRunAt.Equal(testNow), "a monitor that stays keeps when it runs next")
	var ev evaluatorCopy
	require.NoError(t, ts.db.Take(&ev).Error)
	assert.Equal(t, replaced.ID, ev.ID, "an identifier free in amp-api is free here")
	judge, err := ts.Judge(context.Background(), orgTwo)
	require.NoError(t, err)
	assert.Equal(t, "large", judge.Model)
	none, err := ts.Judge(context.Background(), orgOne)
	require.NoError(t, err)
	assert.Nil(t, none)

	require.Error(t, ts.pieces(t, 10), "a copy without its settings is refused")
	e, m, j = ts.held(t)
	assert.Equal(t, []int64{1, 1, 1}, []int64{e, m, j}, "and changes nothing")
}

// TestFullCopyInPiecesReplacesEachOrganizationWhenItIsWhole: an organization keeps the settings the plane holds until
// the piece that completes its settings arrived, and a copy that stops before its end drops nothing.
func TestFullCopyInPiecesReplacesEachOrganizationWhenItIsWhole(t *testing.T) {
	eachDB(t, fullCopyInPieces)
}

func fullCopyInPieces(t *testing.T, db *gorm.DB) {
	ts := newTestSettings(t, db)
	ctx := context.Background()
	old, stays, gone := judgeEvaluator(orgOne, "old"), futureMonitor(orgTwo, 60), judgeEvaluator(orgThree, "gone")
	require.NoError(t, ts.copy(t, 1, obsproto.Settings{Evaluators: []obsproto.Evaluator{old, gone}, Monitors: []obsproto.Monitor{stays}}))
	identifiers := func(org string) []string {
		var held []string
		require.NoError(t, db.Model(&evaluatorCopy{}).Where("org_id = ?", org).Order("identifier").Pluck("identifier", &held).Error)
		return held
	}
	piece := func(s obsproto.Settings) json.RawMessage {
		raw, err := json.Marshal(s)
		require.NoError(t, err)
		return raw
	}
	first, second := judgeEvaluator(orgOne, "first"), judgeEvaluator(orgOne, "second")
	stays.Name = "renamed"

	require.NoError(t, ts.BeginCopy(ctx, 5))
	require.NoError(t, ts.CopyPiece(ctx, piece(obsproto.Settings{Evaluators: []obsproto.Evaluator{first}, Monitors: []obsproto.Monitor{stays}, Complete: []string{orgTwo}})))
	assert.Equal(t, []string{"old"}, identifiers(orgOne), "a part of its settings changes nothing")
	assert.Equal(t, "renamed", ts.monitor(t, stays.ID).Name, "an organization whose settings are whole is replaced")
	require.Error(t, ts.EndCopy(ctx), "a copy that ends with a part of an organization's settings is refused")
	assert.Equal(t, []string{"gone"}, identifiers(orgThree), "and drops nothing")

	require.NoError(t, ts.BeginCopy(ctx, 5))
	require.NoError(t, ts.CopyPiece(ctx, piece(obsproto.Settings{Evaluators: []obsproto.Evaluator{first}, Monitors: []obsproto.Monitor{stays}, Complete: []string{orgTwo}})))
	require.NoError(t, ts.CopyPiece(ctx, piece(obsproto.Settings{Evaluators: []obsproto.Evaluator{second}, Complete: []string{orgOne}})))
	assert.Equal(t, []string{"first", "second"}, identifiers(orgOne), "every piece of its settings, once the last arrived")
	assert.Equal(t, []string{"gone"}, identifiers(orgThree), "what the copy doesn't hold stays until the copy ends")
	require.NoError(t, ts.EndCopy(ctx))
	assert.Empty(t, identifiers(orgThree))
	e, m, _ := ts.held(t)
	assert.Equal(t, []int64{2, 1}, []int64{e, m})
	require.Error(t, ts.CopyPiece(ctx, piece(obsproto.Settings{})), "a piece outside a full copy is refused")
}

// TestUnreadJudgeConnectionIsKept: a full copy or a change that says amp-api could not read an organization's judge
// connection leaves the one the plane holds, with its key.
func TestUnreadJudgeConnectionIsKept(t *testing.T) {
	ts := newTestSettings(t, planeDB(t))
	ctx := context.Background()
	key := "judge-" + uuid.NewString()
	held := obsproto.JudgeConnection{OrgID: orgOne, BaseURL: "https://llm.example.com/v1", Model: "m", APIKey: key}
	other := obsproto.JudgeConnection{OrgID: orgTwo, BaseURL: "http://fake-llm:8080", Model: "small"}
	require.NoError(t, ts.copy(t, 1, obsproto.Settings{Judges: []obsproto.JudgeConnection{held, other}}))

	require.NoError(t, ts.pieces(t, 2, obsproto.Settings{JudgesUnread: []string{orgOne}, Complete: []string{orgOne}}))
	judge, err := ts.Judge(ctx, orgOne)
	require.NoError(t, err)
	assert.Equal(t, &held, judge, "the unread judge connection is kept")
	none, err := ts.Judge(ctx, orgTwo)
	require.NoError(t, err)
	assert.Nil(t, none, "one the copy doesn't hold is dropped")

	require.NoError(t, ts.change(t, 3, obsproto.SettingChanged{OrgID: orgOne, Setting: obsproto.SettingJudge, Unread: true}))
	judge, err = ts.Judge(ctx, orgOne)
	require.NoError(t, err)
	assert.Equal(t, &held, judge)
	assert.Zero(t, ts.resyncs.Load(), "an unread change asks for no full copy")
	var state copyStateRow
	require.NoError(t, ts.db.Take(&state).Error)
	assert.Equal(t, int64(3), state.Seq)
}

// TestSettingChangeIsKeptOnce: a change is kept or its setting dropped; one numbered at or before the copy is
// skipped, so a message sent again never puts back what a newer one changed.
func TestSettingChangeIsKeptOnce(t *testing.T) { eachDB(t, settingChangeKeptOnce) }

func settingChangeKeptOnce(t *testing.T, db *gorm.DB) {
	ts := newTestSettings(t, db)
	require.NoError(t, ts.copy(t, 5, obsproto.Settings{}))
	ev := judgeEvaluator(orgOne, "polite")
	evChange := obsproto.SettingChanged{OrgID: orgOne, Setting: obsproto.SettingEvaluator, ID: ev.ID, Evaluator: &ev}
	require.NoError(t, ts.change(t, 5, evChange), "the copy read at 5 already holds it")
	e, _, _ := ts.held(t)
	assert.Zero(t, e)

	require.NoError(t, ts.change(t, 6, evChange))
	ev.Source = "Rate strictly: {trace.output}"
	require.NoError(t, ts.change(t, 7, evChange))
	var row evaluatorCopy
	require.NoError(t, ts.db.Take(&row).Error)
	assert.Equal(t, evaluatorCopy{ID: ev.ID, OrgID: orgOne, Identifier: "polite", Kind: "llm_judge", Level: "trace", Source: "Rate strictly: {trace.output}"}, row)

	m := futureMonitor(orgOne, 60)
	require.NoError(t, ts.change(t, 8, monitorChange(m)))
	gone := obsproto.SettingChanged{OrgID: orgOne, Setting: obsproto.SettingMonitor, ID: m.ID, Deleted: true}
	require.NoError(t, ts.change(t, 9, gone))
	assert.Nil(t, ts.monitor(t, m.ID))
	require.NoError(t, ts.change(t, 8, monitorChange(m)), "the older message again")
	assert.Nil(t, ts.monitor(t, m.ID), "a deleted monitor stays deleted")

	require.NoError(t, ts.change(t, 10, obsproto.SettingChanged{OrgID: orgOne, Setting: obsproto.SettingEvaluator, ID: ev.ID, Deleted: true}))
	require.NoError(t, ts.change(t, 11, obsproto.SettingChanged{OrgID: orgTwo, Setting: obsproto.SettingEvaluator, ID: uuid.NewString(), Deleted: true}), "deleting what is not held")
	e, _, _ = ts.held(t)
	assert.Zero(t, e)
	var state copyStateRow
	require.NoError(t, ts.db.Take(&state).Error)
	assert.Equal(t, int64(11), state.Seq)
	assert.Zero(t, ts.resyncs.Load())
}

// TestSettingChangeThatCannotBeKeptAsksForAFullCopy: a change the plane can't keep fails and opens the channel
// again, and an unreadable one is dropped, since no retry can keep it.
func TestSettingChangeThatCannotBeKeptAsksForAFullCopy(t *testing.T) {
	ts := newTestSettings(t, planeDB(t))
	m := futureMonitor(orgOne, 60)
	wrongOrg := monitorChange(m)
	wrongOrg.OrgID = orgTwo
	for name, c := range map[string]obsproto.SettingChanged{
		"no setting":           {OrgID: orgOne, Setting: obsproto.SettingMonitor, ID: m.ID},
		"another organization": wrongOrg,
		"an unknown setting":   {OrgID: orgOne, Setting: "alert", ID: m.ID, Deleted: true},
	} {
		before := ts.resyncs.Load()
		require.Error(t, ts.change(t, 3, c), name)
		assert.Equal(t, before+1, ts.resyncs.Load(), name)
	}
	_, monitors, _ := ts.held(t)
	assert.Zero(t, monitors)
	var state copyStateRow
	require.NoError(t, ts.db.Take(&state).Error)
	assert.Zero(t, state.Seq, "a change that failed is not counted as held")

	before := ts.resyncs.Load()
	require.NoError(t, ts.Changed(context.Background(), obsproto.Message{ID: uuid.NewString(), Kind: obsproto.KindSettingChanged, Seq: 4, Body: json.RawMessage("{")}))
	require.NoError(t, ts.change(t, 4, obsproto.SettingChanged{OrgID: "default", Setting: obsproto.SettingJudge, Deleted: true}))
	assert.Equal(t, before, ts.resyncs.Load())
}

// TestOlderFullCopyIsAskedForAgainOnce: a full copy read before changes the plane already holds is refused, so the
// channel opens again; the next one is kept whatever its number, as after amp-api's database was restored.
func TestOlderFullCopyIsAskedForAgainOnce(t *testing.T) { eachDB(t, olderFullCopy) }

func olderFullCopy(t *testing.T, db *gorm.DB) {
	ts := newTestSettings(t, db)
	m := futureMonitor(orgOne, 60)
	require.NoError(t, ts.copy(t, 10, obsproto.Settings{}))
	require.NoError(t, ts.change(t, 12, monitorChange(m)))

	require.ErrorIs(t, ts.copy(t, 11, obsproto.Settings{}), errOlderCopy)
	assert.NotNil(t, ts.monitor(t, m.ID), "the refused copy changed nothing")
	require.NoError(t, ts.copy(t, 12, obsproto.Settings{Monitors: []obsproto.Monitor{m}}), "a copy as new as the changes is kept")
	require.ErrorIs(t, ts.copy(t, 3, obsproto.Settings{}), errOlderCopy)
	require.NoError(t, ts.copy(t, 3, obsproto.Settings{}), "the second older copy in a row is kept")
	assert.Nil(t, ts.monitor(t, m.ID))
	require.NoError(t, ts.change(t, 4, monitorChange(m)), "and changes count from it")
	assert.NotNil(t, ts.monitor(t, m.ID))
}

// TestMonitorChangeSetsWhenItRunsNext: a stop clears the next run, a start and a shorter interval set it to now, a
// past monitor runs again only when what it scores changed, and any other change keeps the time.
func TestMonitorChangeSetsWhenItRunsNext(t *testing.T) { eachDB(t, monitorChangeSetsNextRun) }

func monitorChangeSetsNextRun(t *testing.T, db *gorm.DB) {
	ts := newTestSettings(t, db)
	seq := int64(0)
	put := func(m obsproto.Monitor) *time.Time {
		t.Helper()
		seq++
		require.NoError(t, ts.change(t, seq, monitorChange(m)))
		return ts.monitor(t, m.ID).NextRunAt
	}
	at := func(d time.Duration) time.Time { return testNow.Add(d) }

	future := futureMonitor(orgOne, 60)
	require.True(t, put(future).Equal(at(0)))
	assert.Nil(t, ts.monitor(t, future.ID).StartedAt, "a new monitor was never stopped")
	ts.clock = at(time.Minute)
	future.Name, future.SamplingPPM = "renamed", 500_000
	*future.IntervalMinutes = 90
	assert.True(t, put(future).Equal(at(0)), "a change, and a longer interval, keep the time")
	ts.clock = at(2 * time.Minute)
	*future.IntervalMinutes = 15
	assert.True(t, put(future).Equal(at(2*time.Minute)), "a shorter interval runs it now")
	assert.Nil(t, ts.monitor(t, future.ID).StartedAt, "and no start time comes with it")
	ts.clock = at(3 * time.Minute)
	*future.IntervalMinutes = 20
	assert.True(t, put(future).Equal(at(2*time.Minute)), "a longer interval keeps the time")
	future.Started = false
	assert.Nil(t, put(future), "stopped")
	future.Name = "renamed-again"
	assert.Nil(t, put(future), "a change keeps the stop")
	ts.clock = at(2 * time.Hour)
	future.Started = true
	assert.True(t, put(future).Equal(at(2*time.Hour)), "started again: from now, with no backlog")
	assert.True(t, ts.monitor(t, future.ID).StartedAt.Equal(at(2*time.Hour)), "and no window begins before the start")

	stopped := futureMonitor(orgOne, 60)
	stopped.Started = false
	assert.Nil(t, put(stopped), "a monitor that arrives stopped")

	start, end := at(-48*time.Hour), at(-24*time.Hour)
	past := pastMonitor(orgOne, start, end)
	ts.clock = at(3 * time.Hour)
	require.True(t, put(past).Equal(at(3*time.Hour)))
	require.NoError(t, ts.db.Model(&monitorCopy{}).Where("id = ?", past.ID).Update("next_run_at", nil).Error, "the schedule made its run")
	ts.clock = at(4 * time.Hour)
	past.Name = "another-name"
	sameStart, sameEnd := start.In(time.FixedZone("x", 3600)), end
	past.TraceStart, past.TraceEnd = &sameStart, &sameEnd
	assert.Nil(t, put(past), "a change to what is not scored makes no run")
	for name, edit := range map[string]func(){
		"the window":   func() { earlier := end.Add(-time.Hour); past.TraceEnd = &earlier },
		"the sampling": func() { past.SamplingPPM = 250_000 },
		"an evaluator": func() {
			past.Evaluators = append(past.Evaluators, obsproto.MonitorEvaluator{Name: "Clarity", Identifier: "clarity", DisplayName: "Clarity"})
		},
		"its settings":   func() { past.Evaluators[0].Config = map[string]any{"temperature": 0.9} },
		"its name there": func() { past.Evaluators[0].DisplayName = "Exactness" },
	} {
		ts.clock = ts.clock.Add(time.Minute)
		edit()
		next := put(past)
		require.NotNil(t, next, name)
		assert.True(t, next.Equal(ts.clock), name)
		require.NoError(t, ts.db.Model(&monitorCopy{}).Where("id = ?", past.ID).Update("next_run_at", nil).Error)
		assert.Nil(t, put(past), "%s: the same change again makes no run", name)
	}
}

// TestJudgeKeyIsSealedInThePlanesDatabase: the judge key is in the database only encrypted with the plane's key, and
// another plane's key can't open it.
func TestJudgeKeyIsSealedInThePlanesDatabase(t *testing.T) {
	db := planeDB(t)
	ts := newTestSettings(t, db)
	key := "judge-" + uuid.NewString()
	conn := obsproto.JudgeConnection{OrgID: orgOne, BaseURL: "https://llm.example.com/v1", Model: "gpt-4o-mini", APIKey: key}
	require.NoError(t, ts.copy(t, 1, obsproto.Settings{Judges: []obsproto.JudgeConnection{conn}}))
	conn.Model = "gpt-4o"
	require.NoError(t, ts.change(t, 2, obsproto.SettingChanged{OrgID: orgOne, Setting: obsproto.SettingJudge, Judge: &conn}))
	noKey := obsproto.JudgeConnection{OrgID: orgTwo, BaseURL: "http://fake-llm:8080", Model: "small"}
	require.NoError(t, ts.change(t, 3, obsproto.SettingChanged{OrgID: orgTwo, Setting: obsproto.SettingJudge, Judge: &noKey}))

	var tables []string
	require.NoError(t, db.Raw("SELECT name FROM sqlite_master WHERE type = 'table'").Scan(&tables).Error)
	for _, table := range tables {
		var rows []map[string]any
		require.NoError(t, db.Table(table).Find(&rows).Error)
		text, err := json.Marshal(rows)
		require.NoError(t, err)
		assert.NotContains(t, string(text), key, table)
	}
	var row judgeCopy
	require.NoError(t, db.Where("org_id = ?", orgOne).Take(&row).Error)
	require.NotNil(t, row.SealedAPIKey)

	got, err := ts.Judge(context.Background(), orgOne)
	require.NoError(t, err)
	assert.Equal(t, conn, *got, "the plane's own key opens it")
	got, err = ts.Judge(context.Background(), orgTwo)
	require.NoError(t, err)
	assert.Equal(t, noKey, *got)

	other := newTestSettings(t, db)
	_, err = other.Judge(context.Background(), orgOne)
	require.Error(t, err, "another key")
	assert.NotContains(t, err.Error(), key)

	require.NoError(t, ts.change(t, 4, obsproto.SettingChanged{OrgID: orgOne, Setting: obsproto.SettingJudge, Deleted: true}))
	got, err = ts.Judge(context.Background(), orgOne)
	require.NoError(t, err)
	assert.Nil(t, got)
}

// TestPlaneTablesAreMadeFromAnEmptyDatabase: on SQLite and PostgreSQL, a first start makes every table the plane reads, and a second applies nothing.
func TestPlaneTablesAreMadeFromAnEmptyDatabase(t *testing.T) {
	eachDB(t, func(t *testing.T, db *gorm.DB) {
		for _, model := range []any{&copyStateRow{}, &evaluatorCopy{}, &monitorCopy{}, &judgeCopy{}, &runRow{}, &runTotalRow{}} {
			var n int64
			require.NoError(t, db.Model(model).Count(&n).Error)
		}
		var locks int64
		require.NoError(t, db.Table(locksTable).Where("name = ?", schedulerLock).Count(&locks).Error)
		assert.Equal(t, int64(1), locks, "the scheduler's lock row is seeded")
		applied, err := planedb.Migrate(context.Background(), db)
		require.NoError(t, err)
		assert.Zero(t, applied)
	})
}

// TestTwoPlanesOnOneDatabaseKeepEachOthersChanges: with two observability-controller copies on one database, a full copy
// one takes never undoes a change the other kept meanwhile. The copy's number is stored only when the copy ends, a
// copy during which the other kept a change writes nothing more and is asked for again, and a change at or before a
// copy being taken is left to that copy.
func TestTwoPlanesOnOneDatabaseKeepEachOthersChanges(t *testing.T) { eachDB(t, twoPlanesOnOneDatabase) }

func twoPlanesOnOneDatabase(t *testing.T, db *gorm.DB) {
	ctx := context.Background()
	a, b := newTestSettings(t, db), newTestSettings(t, db)
	piece := func(s obsproto.Settings) json.RawMessage {
		t.Helper()
		raw, err := json.Marshal(s)
		require.NoError(t, err)
		return raw
	}
	stored := func() int64 {
		t.Helper()
		var state copyStateRow
		require.NoError(t, db.Take(&state).Error)
		return state.Seq
	}
	m := futureMonitor(orgOne, 60)
	stopped := m
	stopped.Started = false
	require.NoError(t, a.copy(t, 1, obsproto.Settings{Monitors: []obsproto.Monitor{m}}))

	// B's copy, read at 5, breaks after A kept a stop numbered 3: the stop holds.
	require.NoError(t, b.BeginCopy(ctx, 5))
	require.NoError(t, a.change(t, 3, monitorChange(stopped)))
	assert.False(t, a.monitor(t, m.ID).Started, "A keeps the stop: B's copy number is not stored before it ends")
	assert.Equal(t, int64(3), stored())
	require.NoError(t, b.BeginCopy(ctx, 6), "B's broken copy is forgotten when the channel opens again")
	assert.False(t, a.monitor(t, m.ID).Started, "the stop held after B's copy broke")

	// A copy read before a change can't put the monitor back after A kept the change.
	require.NoError(t, a.change(t, 7, monitorChange(m)))
	require.NoError(t, a.change(t, 8, monitorChange(stopped)))
	require.ErrorIs(t, b.CopyPiece(ctx, piece(obsproto.Settings{Monitors: []obsproto.Monitor{m}, Complete: []string{orgOne}})), errCopyOvertaken)
	assert.False(t, a.monitor(t, m.ID).Started, "the copy read at 6 did not start it again")
	require.Error(t, b.EndCopy(ctx), "the copy was stopped")
	assert.Equal(t, int64(8), stored())

	// An organization a change added during the copy is not dropped when the copy ends.
	require.NoError(t, b.BeginCopy(ctx, 9))
	require.NoError(t, b.CopyPiece(ctx, piece(obsproto.Settings{Monitors: []obsproto.Monitor{stopped}, Complete: []string{orgOne}})))
	other := futureMonitor(orgTwo, 30)
	require.NoError(t, a.change(t, 10, monitorChange(other)))
	require.ErrorIs(t, b.EndCopy(ctx), errCopyOvertaken)
	assert.NotNil(t, a.monitor(t, other.ID), "the other organization's monitor stays")
	assert.Equal(t, int64(10), stored())

	// A copy no change overtakes is kept and stores its number; a change at or before it that arrives meanwhile is left to it.
	require.NoError(t, b.BeginCopy(ctx, 12))
	require.NoError(t, b.change(t, 11, monitorChange(m)), "an older change on B's earlier connection")
	assert.False(t, a.monitor(t, m.ID).Started, "left to the copy")
	require.NoError(t, b.CopyPiece(ctx, piece(obsproto.Settings{Monitors: []obsproto.Monitor{stopped, other}, Complete: []string{orgOne, orgTwo}})))
	require.NoError(t, b.EndCopy(ctx))
	assert.Equal(t, int64(12), stored())
	assert.Zero(t, a.resyncs.Load()+b.resyncs.Load(), "no change failed")
}

// TestChangeLeftToABrokenCopyComesWithTheNextCopy: a change at or before a full copy in progress is skipped, so it is
// confirmed; when that copy breaks, the stored number stays below the change and the next full copy brings it.
func TestChangeLeftToABrokenCopyComesWithTheNextCopy(t *testing.T) { eachDB(t, changeLeftToBrokenCopy) }

func changeLeftToBrokenCopy(t *testing.T, db *gorm.DB) {
	ctx := context.Background()
	ts := newTestSettings(t, db)
	stored := func() int64 {
		t.Helper()
		var state copyStateRow
		require.NoError(t, db.Take(&state).Error)
		return state.Seq
	}
	m := futureMonitor(orgOne, 60)
	stopped := m
	stopped.Started = false
	require.NoError(t, ts.copy(t, 1, obsproto.Settings{Monitors: []obsproto.Monitor{m}}))

	require.NoError(t, ts.BeginCopy(ctx, 5))
	require.NoError(t, ts.change(t, 3, monitorChange(stopped)), "a stop from the earlier connection is left to the copy read at 5")
	raw, err := json.Marshal(obsproto.Settings{Monitors: []obsproto.Monitor{stopped}})
	require.NoError(t, err)
	require.NoError(t, ts.CopyPiece(ctx, raw), "the organization's first piece, not yet whole")
	// The connection drops here, before the copy ends.
	assert.True(t, ts.monitor(t, m.ID).Started, "nothing of the broken copy was kept")
	assert.Equal(t, int64(1), stored(), "the stored number is still below the stop")

	require.NoError(t, ts.copy(t, 5, obsproto.Settings{Monitors: []obsproto.Monitor{stopped}}), "the next connection's full copy is kept")
	assert.False(t, ts.monitor(t, m.ID).Started, "the monitor ends stopped")
	assert.Equal(t, int64(5), stored())
	assert.Zero(t, ts.resyncs.Load(), "no change failed")
}

// TestCopyBeginningDuringAnOlderChangeIsKept: a full copy that begins while an older change is being kept waits for
// that change, so the change doesn't overtake the copy and the copy's settings are the ones that stay.
func TestCopyBeginningDuringAnOlderChangeIsKept(t *testing.T) {
	eachDB(t, copyBeginningDuringOlderChange)
}

func copyBeginningDuringOlderChange(t *testing.T, db *gorm.DB) {
	ctx := context.Background()
	ts := newTestSettings(t, db)
	m := futureMonitor(orgOne, 60)
	stopped := m
	stopped.Started = false
	require.NoError(t, ts.copy(t, 1, obsproto.Settings{Monitors: []obsproto.Monitor{stopped}}))

	began := make(chan error, 1)
	ts.now = func() time.Time {
		ts.now = func() time.Time { return ts.clock }
		// The channel's reader begins the next connection's copy while the change is between its check and its write.
		go func() { began <- ts.BeginCopy(ctx, 5) }()
		time.Sleep(50 * time.Millisecond)
		return ts.clock
	}
	require.NoError(t, ts.change(t, 3, monitorChange(m)), "a start from the earlier connection")
	require.NoError(t, <-began)
	raw, err := json.Marshal(obsproto.Settings{Monitors: []obsproto.Monitor{stopped}, Complete: []string{orgOne}})
	require.NoError(t, err)
	require.NoError(t, ts.CopyPiece(ctx, raw), "the older change didn't overtake the copy")
	require.NoError(t, ts.EndCopy(ctx))
	assert.False(t, ts.monitor(t, m.ID).Started, "the monitor ends stopped, as the copy read at 5 says")
	assert.Zero(t, ts.resyncs.Load(), "no change failed")
}

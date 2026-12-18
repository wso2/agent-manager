//go:build integration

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

package tests

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/controller"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/planedb"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store/memory"
)

// obsPlane is observability-controller's own database, encryption key and schedule, which go on while its channel to
// amp-api is closed.
type obsPlane struct {
	db        *gorm.DB
	sealer    *controller.Sealer
	logs      *logBuffer
	scheduler *controller.Scheduler
	// reports are the run reports on the channel of the last start.
	reports *controller.RunReports
}

// tick has the schedule make the runs that are due now.
func (p *obsPlane) tick(t *testing.T) {
	t.Helper()
	require.NoError(t, p.scheduler.Tick(context.Background()))
}

// newObsPlane makes the plane's database, a SQLite file, its encryption key and its schedule.
func newObsPlane(t *testing.T) *obsPlane {
	t.Helper()
	logs := &logBuffer{}
	dir := t.TempDir()
	database, err := planedb.Open(context.Background(), planedb.Config{File: filepath.Join(dir, "observability.db")}, slog.New(slog.NewTextHandler(logs, nil)))
	require.NoError(t, err)
	t.Cleanup(func() { planedb.Close(database) })
	sealer, err := controller.LoadSealer(filepath.Join(dir, "encryption-key"))
	require.NoError(t, err)
	scheduler := controller.NewScheduler(database, func() bool { return false }, slog.New(slog.NewTextHandler(logs, nil)))
	return &obsPlane{db: database, sealer: sealer, logs: logs, scheduler: scheduler}
}

// start opens the plane's channel to amp-api on w and handles its messages, as serve does, until the returned stop is
// called or the test ends. The schedule ticks, and run reports are sent, only when the test says.
func (p *obsPlane) start(t *testing.T, w obsWorld) (stop func()) {
	t.Helper()
	target, cfg := w.channelServer(t)
	log := slog.New(slog.NewTextHandler(p.logs, nil))
	c := controller.NewChannel(target, w.credential(t), "q-0", "test", cfg, log)
	settings := controller.NewSettings(p.db, p.sealer, c.Reopen, log)
	c.HandleCopy(obsproto.CopySettings, settings)
	c.Handle(obsproto.KindSettingChanged, settings.Changed)
	c.Handle(obsproto.KindAgentDeleted, settings.AgentDeleted)
	p.reports = controller.NewRunReports(p.db, c.SendForConfirm, log)
	c.Handle(obsproto.KindConfirm, p.reports.Confirmed)
	c.Handle(obsproto.KindRunRerun, controller.Reruns(p.db, log))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.Run(ctx)
	}()
	var once sync.Once
	stop = func() {
		once.Do(func() {
			cancel()
			<-done
		})
	}
	t.Cleanup(stop)
	return stop
}

// copied are the plane's rows of table for an organization, by ID (the organization's, for its judge connection).
func (p *obsPlane) copied(t *testing.T, table, org string) map[string]map[string]any {
	t.Helper()
	var rows []map[string]any
	require.NoError(t, p.db.Table(table).Where("org_id = ?", org).Find(&rows).Error)
	out := map[string]map[string]any{}
	for _, row := range rows {
		id, ok := row["id"].(string)
		if !ok {
			id = org
		}
		out[id] = row
	}
	return out
}

// planeMessages counts the messages of a kind that wait for the plane in amp-api.
func (w obsWorld) planeMessages(t *testing.T, kind string) int64 {
	t.Helper()
	var n int64
	require.NoError(t, w.db.Table("mod_observability_plane_messages").Where("kind = ?", kind).Count(&n).Error)
	return n
}

// The plane's tables of the settings copy.
const (
	planeEvaluators = "mod_observability_copy_evaluators"
	planeMonitors   = "mod_observability_copy_monitors"
	planeJudges     = "mod_observability_copy_judges"
)

// TestObservabilitySettingsReachThePlane: a setting created, edited or deleted in amp-api is the same in the plane's
// copy; changes made while the plane is away arrive when it connects, and what was deleted meanwhile is gone. The
// judge key is in the plane's database only sealed, and in no waiting message or log line.
func TestObservabilitySettingsReachThePlane(t *testing.T) {
	w := newObsWorld(t)
	w = w.restart(observability.Name)
	w.withAgents(t)
	a, b := w.as(w.a, evaluationScopes...), w.as(w.b, evaluationScopes...)
	p := newObsPlane(t)
	stop := p.start(t, w)
	post := func(h http.Handler, method, path string, body any, want int) map[string]any {
		t.Helper()
		code, raw := w.call(t, h, method, path, body)
		require.Equal(t, want, code, "%s %s: %s", method, path, raw)
		var out map[string]any
		if len(raw) > 0 {
			require.NoError(t, json.Unmarshal(raw, &out))
		}
		return out
	}
	const evaluators = "/api/v1/observability/evaluators"
	monitor := func(name string, evals ...string) map[string]any {
		list := []any{}
		for _, e := range evals {
			list = append(list, map[string]any{"identifier": e, "displayName": e})
		}
		return monitorDoc(name, map[string]any{"displayName": name, "type": "future", "evaluators": list})
	}
	// with is doc with more set in its spec.
	with := func(doc, more map[string]any) map[string]any {
		maps.Copy(doc["spec"].(map[string]any), more)
		return doc
	}
	monitorPath := func(name, suffix string) string { return evalMonitors + "/" + name + suffix + evalProject }

	// Created.
	post(a, http.MethodPost, evaluators, evaluatorDoc("polite", map[string]any{"displayName": "Polite", "type": "llm_judge", "level": "trace", "source": "Is it polite? {trace.output}"}), http.StatusCreated)
	quality := post(a, http.MethodPost, evalMonitors+evalProject, monitor("quality", "polite", "accuracy"), http.StatusCreated)["metadata"].(map[string]any)["uid"].(string)
	other := post(b, http.MethodPost, evalMonitors+evalProject, monitor("quality", "accuracy"), http.StatusCreated)["metadata"].(map[string]any)["uid"].(string)
	key := "judge-" + uuid.NewString()
	post(a, http.MethodPut, "/api/v1/observability/judge-connection", judgeDoc(map[string]any{"baseUrl": "https://llm.example.com/v1", "model": "gpt-4o-mini", "apiKey": key}), http.StatusOK)
	eventually(t, "the plane's copy of what was created", func() bool {
		return len(p.copied(t, planeEvaluators, w.a.id)) == 1 && len(p.copied(t, planeMonitors, w.a.id)) == 1 &&
			len(p.copied(t, planeMonitors, w.b.id)) == 1 && len(p.copied(t, planeJudges, w.a.id)) == 1
	})
	row := p.copied(t, planeMonitors, w.a.id)[quality]
	assert.Equal(t, []any{w.a.projectID, w.a.agentID, "quality", "future", int64(60), int64(1_000_000)},
		[]any{row["project_id"], row["agent_id"], row["name"], row["kind"], row["interval_minutes"], row["sampling_ppm"]})
	assert.NotNil(t, row["next_run_at"], "a started monitor is scheduled")
	var evals []obsproto.MonitorEvaluator
	require.NoError(t, json.Unmarshal([]byte(row["evaluators"].(string)), &evals))
	require.Len(t, evals, 2)
	assert.Equal(t, []string{"polite", "accuracy"}, []string{evals[0].Identifier, evals[1].Identifier})
	for _, ev := range p.copied(t, planeEvaluators, w.a.id) {
		assert.Equal(t, []any{"polite", "llm_judge", "trace", "Is it polite? {trace.output}"}, []any{ev["identifier"], ev["kind"], ev["level"], ev["source"]})
	}
	judge := p.copied(t, planeJudges, w.a.id)[w.a.id]
	assert.Equal(t, []any{"https://llm.example.com/v1", "gpt-4o-mini"}, []any{judge["base_url"], judge["model"]})
	sealed, _ := judge["sealed_api_key"].(string)
	require.NotEmpty(t, sealed)
	assert.NotContains(t, sealed, key)
	opened, err := p.sealer.Open(sealed)
	require.NoError(t, err)
	assert.Equal(t, key, opened, "the plane's own key opens it")
	assert.Empty(t, p.copied(t, planeEvaluators, w.b.id), "another organization's copy holds only its own")

	// Edited and stopped.
	post(a, http.MethodPut, evaluators+"/polite", evaluatorDoc("polite", map[string]any{"displayName": "Polite", "type": "llm_judge", "level": "trace", "source": "Is it very polite? {trace.output}"}), http.StatusOK)
	post(a, http.MethodPut, monitorPath("quality", ""), with(monitor("quality", "polite", "accuracy"), map[string]any{"intervalMinutes": 15, "samplingRate": 0.5}), http.StatusOK)
	post(a, http.MethodPost, monitorPath("quality", "/stop"), nil, http.StatusOK)
	eventually(t, "the plane's copy of what was edited", func() bool {
		m := p.copied(t, planeMonitors, w.a.id)[quality]
		edited := false
		for _, ev := range p.copied(t, planeEvaluators, w.a.id) {
			edited = ev["source"] == "Is it very polite? {trace.output}"
		}
		return edited && m["interval_minutes"] == int64(15) && m["sampling_ppm"] == int64(500_000) && m["next_run_at"] == nil
	})
	eventually(t, "every change confirmed", func() bool { return w.planeMessages(t, obsproto.KindSettingChanged) == 0 })

	// Changed while the plane is away.
	stop()
	post(a, http.MethodDelete, monitorPath("quality", ""), nil, http.StatusNoContent)
	post(a, http.MethodDelete, evaluators+"/polite", nil, http.StatusNoContent)
	post(a, http.MethodPost, evaluators, evaluatorDoc("kind", map[string]any{"displayName": "Kind", "type": "llm_judge", "level": "trace", "source": "Is it kind? {trace.output}"}), http.StatusCreated)
	speed := post(a, http.MethodPost, evalMonitors+evalProject, monitor("speed", "kind"), http.StatusCreated)["metadata"].(map[string]any)["uid"].(string)
	post(b, http.MethodPut, monitorPath("quality", ""), with(monitor("quality", "accuracy"), map[string]any{"intervalMinutes": 30}), http.StatusOK)
	assert.Equal(t, int64(5), w.planeMessages(t, obsproto.KindSettingChanged), "each change waits for the plane")
	var waiting []string
	require.NoError(t, w.db.Table("mod_observability_plane_messages").Pluck("body", &waiting).Error)
	for _, body := range waiting {
		assert.NotContains(t, body, "Is it kind?", "a waiting message names the setting and holds none of it")
	}
	assert.Len(t, p.copied(t, planeMonitors, w.a.id), 1, "the plane still holds what it had")

	p.start(t, w)
	eventually(t, "the plane's copy after it connected again", func() bool {
		mine, theirs := p.copied(t, planeMonitors, w.a.id), p.copied(t, planeMonitors, w.b.id)
		return len(mine) == 1 && mine[speed] != nil && theirs[other]["interval_minutes"] == int64(30)
	})
	kept := p.copied(t, planeEvaluators, w.a.id)
	require.Len(t, kept, 1, "the evaluator deleted meanwhile is gone")
	for _, ev := range kept {
		assert.Equal(t, "kind", ev["identifier"])
	}
	assert.Len(t, p.copied(t, planeJudges, w.a.id), 1)
	eventually(t, "the changes that waited confirmed", func() bool { return w.planeMessages(t, obsproto.KindSettingChanged) == 0 })

	for name, text := range map[string]string{"amp-api's log": w.logs.String(), "the plane's log": p.logs.String()} {
		assert.NotContains(t, text, key, name)
	}
}

// TestObservabilityLargeSettingsReachThePlane: settings larger than one piece of the full copy all reach a plane that
// connects, beside another organization's.
func TestObservabilityLargeSettingsReachThePlane(t *testing.T) {
	w := newObsWorld(t)
	w = w.restart(observability.Name)
	w.withAgents(t)
	a, b := w.as(w.a, evaluationScopes...), w.as(w.b, evaluationScopes...)
	create := func(h http.Handler, name, source string) {
		t.Helper()
		body := evaluatorDoc(strings.ToLower(strings.ReplaceAll(name, " ", "-")), map[string]any{"displayName": name, "type": "llm_judge", "level": "trace", "source": source})
		code, raw := w.call(t, h, http.MethodPost, "/api/v1/observability/evaluators", body)
		require.Equal(t, http.StatusCreated, code, "%s", raw)
	}
	// 40 evaluators of 60 KiB each are more than two pieces of 1 MiB.
	const many = 40
	source := "Is it polite? {trace.output}" + strings.Repeat(" Be strict.", 60<<10/len(" Be strict."))
	for i := range many {
		create(a, fmt.Sprintf("Polite %02d", i), source)
	}
	create(b, "Kind", "Is it kind? {trace.output}")

	p := newObsPlane(t)
	p.start(t, w)
	eventually(t, "the plane's copy of every evaluator", func() bool {
		return len(p.copied(t, planeEvaluators, w.a.id)) == many && len(p.copied(t, planeEvaluators, w.b.id)) == 1
	})
	for _, ev := range p.copied(t, planeEvaluators, w.a.id) {
		assert.Equal(t, source, ev["source"])
	}
	eventually(t, "the changes that waited confirmed", func() bool { return w.planeMessages(t, obsproto.KindSettingChanged) == 0 })
}

// planeRuns are the plane's runs of a monitor, oldest first.
func (p *obsPlane) planeRuns(t *testing.T, monitorID string) []map[string]any {
	t.Helper()
	var rows []map[string]any
	require.NoError(t, p.db.Table("mod_observability_runs").Where("monitor_id = ?", monitorID).Order("created_at, id").Find(&rows).Error)
	return rows
}

// TestObservabilityPlaneRunsFromItsCopy: the plane makes a started monitor's runs from its copy, also with no
// channel to amp-api; a monitor stopped in amp-api gets no further run and its waiting run fails; a deleted agent's
// monitors and runs leave the plane.
func TestObservabilityPlaneRunsFromItsCopy(t *testing.T) {
	w := newObsWorld(t)
	w = w.restart(observability.Name)
	w.withAgents(t)
	a, b := w.as(w.a, evaluationScopes...), w.as(w.b, evaluationScopes...)
	p := newObsPlane(t)
	stop := p.start(t, w)
	monitor := monitorDoc("quality", map[string]any{
		"displayName": "Quality", "type": "future",
		"evaluators": []any{map[string]any{"identifier": "accuracy", "displayName": "Accuracy"}},
	})
	ids := map[string]string{}
	for org, h := range map[string]http.Handler{w.a.id: a, w.b.id: b} {
		code, raw := w.call(t, h, http.MethodPost, evalMonitors+evalProject, monitor)
		require.Equal(t, http.StatusCreated, code, string(raw))
		var made map[string]any
		require.NoError(t, json.Unmarshal(raw, &made))
		ids[org] = made["metadata"].(map[string]any)["uid"].(string)
	}
	mine, theirs := ids[w.a.id], ids[w.b.id]
	eventually(t, "both monitors in the plane's copy", func() bool {
		return len(p.copied(t, planeMonitors, w.a.id)) == 1 && len(p.copied(t, planeMonitors, w.b.id)) == 1
	})
	p.tick(t)
	p.tick(t)
	require.Len(t, p.planeRuns(t, mine), 1, "one run for the window")
	require.Len(t, p.planeRuns(t, theirs), 1)
	assert.Equal(t, "pending", p.planeRuns(t, mine)[0]["state"], "the run waits: nothing takes it yet")

	// With no channel to amp-api, the monitor's next run is made when it is due.
	stop()
	require.NoError(t, p.db.Table("mod_observability_runs").Where("monitor_id = ?", mine).Updates(map[string]any{"state": "success", "started_at": time.Now().UTC()}).Error)
	require.NoError(t, p.db.Table(planeMonitors).Where("id = ?", mine).Update("next_run_at", time.Now().UTC().Add(-time.Second)).Error)
	p.tick(t)
	runs := p.planeRuns(t, mine)
	require.Len(t, runs, 2, "the next run, made without amp-api")
	assert.Equal(t, "pending", runs[1]["state"])

	// Stopped in amp-api: the waiting run fails, and no run follows.
	p.start(t, w)
	code, raw := w.call(t, a, http.MethodPost, evalMonitor("/stop"), nil)
	require.Equal(t, http.StatusOK, code, string(raw))
	eventually(t, "the stopped monitor's waiting run failed", func() bool { return p.planeRuns(t, mine)[1]["state"] == "failed" })
	assert.Equal(t, "the monitor was stopped before the run started", p.planeRuns(t, mine)[1]["error"])
	assert.Nil(t, p.copied(t, planeMonitors, w.a.id)[mine]["next_run_at"])
	p.tick(t)
	assert.Len(t, p.planeRuns(t, mine), 2, "stopped: no further run")
	assert.Len(t, p.planeRuns(t, theirs), 1, "another organization's monitor is untouched")

	// The agent is deleted in amp-api.
	code, raw = w.call(t, w.b.full, http.MethodDelete, "/api/v1/agents/"+obsAgent+"?project="+obsProject, nil)
	require.Equal(t, http.StatusNoContent, code, string(raw))
	eventually(t, "the deleted agent's monitor and runs gone from the plane", func() bool {
		return len(p.copied(t, planeMonitors, w.b.id)) == 0 && len(p.planeRuns(t, theirs)) == 0
	})
	assert.Len(t, p.copied(t, planeMonitors, w.a.id), 1)
	assert.Len(t, p.planeRuns(t, mine), 2)
}

// TestObservabilityRunReportWaitsForAmpAPI: a run that ends while the plane has no channel to amp-api is reported
// once the channel is back, and once only: the monitor then shows it as its last run. The plane serves the
// monitor's runs to the organization's own sign-in token, and a rerun asked of amp-api makes a new run over the same
// window.
func TestObservabilityRunReportWaitsForAmpAPI(t *testing.T) {
	w := newObsWorld(t)
	w = w.restart(observability.Name)
	w.withAgents(t)
	a := w.as(w.a, evaluationScopes...)
	p := newObsPlane(t)
	stop := p.start(t, w)
	ctx := context.Background()
	code, raw := w.call(t, a, http.MethodPost, evalMonitors+evalProject, monitorDoc("quality", map[string]any{
		"displayName": "Quality", "type": "future",
		"evaluators": []any{map[string]any{"identifier": "accuracy", "displayName": "Accuracy"}},
	}))
	require.Equal(t, http.StatusCreated, code, string(raw))
	var made struct {
		Metadata struct {
			UID string `json:"uid"`
		} `json:"metadata"`
		Status struct {
			LatestRun map[string]any `json:"latestRun"`
		} `json:"status"`
	}
	require.NoError(t, json.Unmarshal(raw, &made))
	eventually(t, "the monitor in the plane's copy", func() bool { return len(p.copied(t, planeMonitors, w.a.id)) == 1 })
	p.tick(t)
	runs := p.planeRuns(t, made.Metadata.UID)
	require.Len(t, runs, 1)
	run := runs[0]["id"].(string)

	// The run ends while amp-api is away: nothing took it for 30 minutes.
	stop()
	require.NoError(t, p.db.Table("mod_observability_runs").Where("id = ?", run).Update("created_at", time.Now().UTC().Add(-31*time.Minute)).Error)
	p.tick(t)
	require.Equal(t, "failed", p.planeRuns(t, made.Metadata.UID)[0]["state"])
	require.Error(t, p.reports.Send(ctx), "no channel to send the report on")
	lastRuns := func() []map[string]any {
		var rows []map[string]any
		require.NoError(t, w.db.Table("mod_observability_last_runs").Where("org_id = ?", w.a.id).Find(&rows).Error)
		return rows
	}
	assert.Empty(t, lastRuns(), "amp-api has no report yet")
	reported := func() bool {
		var n int64
		require.NoError(t, p.db.Table("mod_observability_runs").Where("id = ? AND reported = ?", run, true).Count(&n).Error)
		return n == 1
	}
	assert.False(t, reported(), "the report waits in the plane")

	// The channel is back: the report arrives, and is sent no more once amp-api confirmed it.
	p.start(t, w)
	eventually(t, "the report confirmed by amp-api", func() bool {
		_ = p.reports.Send(ctx)
		return reported()
	})
	kept := lastRuns()
	require.Len(t, kept, 1)
	assert.Equal(t, []any{made.Metadata.UID, run, "failed"}, []any{kept[0]["monitor_id"], kept[0]["run_id"], kept[0]["state"]})
	require.NoError(t, p.reports.Send(ctx))
	require.NoError(t, p.reports.Send(ctx))
	assert.Equal(t, kept, lastRuns(), "the report arrived once")

	code, raw = w.call(t, a, http.MethodGet, evalMonitors+evalProject, nil)
	require.Equal(t, http.StatusOK, code, string(raw))
	var list struct {
		List []struct {
			Status struct {
				State     string `json:"state"`
				LatestRun struct {
					ID           string    `json:"id"`
					Status       string    `json:"status"`
					ErrorMessage string    `json:"errorMessage"`
					TraceEnd     time.Time `json:"traceEnd"`
				} `json:"latestRun"`
				NextRunTime *time.Time `json:"nextRunTime"`
			} `json:"status"`
		} `json:"list"`
	}
	require.NoError(t, json.Unmarshal(raw, &list))
	require.Len(t, list.List, 1)
	last := list.List[0].Status.LatestRun
	assert.Equal(t, []any{run, "failed", "Active"}, []any{last.ID, last.Status, list.List[0].Status.State})
	assert.Contains(t, last.ErrorMessage, "no runner started the run")
	assert.False(t, last.TraceEnd.IsZero(), "the report holds the run's window")
	var planeNext []time.Time
	require.NoError(t, p.db.Table(planeMonitors).Where("id = ?", made.Metadata.UID).Pluck("next_run_at", &planeNext).Error)
	require.Len(t, planeNext, 1)
	if next := list.List[0].Status.NextRunTime; assert.NotNil(t, next) {
		assert.True(t, next.Equal(planeNext[0]), "the next run the report carried, the plane's: %s, want %s", next, planeNext[0])
	}

	// The plane serves the monitor's runs to its organization's sign-in token.
	code, jwks := w.call(t, w.a.full, http.MethodGet, "/auth/external/jwks.json", nil)
	require.Equal(t, http.StatusOK, code, string(jwks))
	keys, err := controller.ParseKeys(jwks)
	require.NoError(t, err)
	users := controller.UserTokens{Keys: keys, Issuers: []string{"amp-file-auth"}, Audiences: []string{"urn:wso2:amp"}}
	srv := controller.NewServer(memory.New(), users, nil, slog.New(slog.DiscardHandler)).ServeRuns(p.db, memory.New()).Handler()
	runsPath := func(o obsOrg, suffix string) string {
		return "/api/v1/monitors/" + made.Metadata.UID + "/runs" + suffix + "?projectId=" + o.projectID + "&agentId=" + o.agentID
	}
	mine, theirs := "Bearer "+signIn(t, w.a), "Bearer "+signIn(t, w.b)
	code, raw = w.call(t, srv, http.MethodGet, runsPath(w.a, ""), nil, "Authorization", mine)
	require.Equal(t, http.StatusOK, code, string(raw))
	assert.Contains(t, string(raw), run)
	code, raw = w.call(t, srv, http.MethodGet, runsPath(w.a, ""), nil, "Authorization", theirs)
	assert.Equal(t, http.StatusNotFound, code, "another organization's token: "+string(raw))
	rerun := evalMonitor("/runs/" + run + "/rerun")
	code, raw = w.call(t, w.as(w.b, evaluationScopes...), http.MethodPost, rerun, nil)
	assert.Equal(t, http.StatusNotFound, code, "another organization's monitor: "+string(raw))
	code, raw = w.call(t, a, http.MethodPost, rerun, nil)
	require.Equal(t, http.StatusAccepted, code, string(raw))
	eventually(t, "the rerun made by the plane", func() bool { return len(p.planeRuns(t, made.Metadata.UID)) == 2 })
	runs = p.planeRuns(t, made.Metadata.UID)
	assert.Equal(t, []any{"pending", runs[0]["trace_start"], runs[0]["trace_end"]}, []any{runs[1]["state"], runs[1]["trace_start"], runs[1]["trace_end"]})

	// The rerun ends too: its report replaces the first as the monitor's last run.
	again := runs[1]["id"].(string)
	require.NoError(t, p.db.Table("mod_observability_runs").Where("id = ?", again).Update("created_at", time.Now().UTC().Add(-31*time.Minute)).Error)
	p.tick(t)
	eventually(t, "the rerun's report kept by amp-api", func() bool {
		_ = p.reports.Send(ctx)
		rows := lastRuns()
		return len(rows) == 1 && rows[0]["run_id"] == again
	})
}

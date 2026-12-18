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
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability"
)

// TestObservabilityAlertWaitsForAmpAPI: a monitor's alert rule and channel are saved with the monitor, under its
// permission and in its audit record. A run that fails while amp-api is away alerts once it is back: one event for
// the monitor's channel in the core's outbox, showing the run's own time.
func TestObservabilityAlertWaitsForAmpAPI(t *testing.T) {
	cfg := config.GetConfig()
	prev := cfg.Events.AllowPrivateDestinations
	cfg.Events.AllowPrivateDestinations = true
	t.Cleanup(func() { cfg.Events.AllowPrivateDestinations = prev })
	w := newObsWorld(t)
	w = w.restart(observability.Name)
	w.withAgents(t)
	t.Cleanup(func() { _ = w.db.Exec("DELETE FROM event_outbox WHERE org_id IN ?", []string{w.a.id, w.b.id}).Error })
	code, raw := w.call(t, w.a.full, http.MethodPost, "/api/v1/events/destinations", map[string]any{
		"name": "alerts", "handle": "alerts", "kind": "webhook", "config": map[string]any{"url": "http://127.0.0.1:9/hook"}, "availability": "all",
	})
	require.Equal(t, http.StatusCreated, code, string(raw))

	a := w.as(w.a, evaluationScopes...)
	code, raw = w.call(t, a, http.MethodPost, evalMonitors+evalProject, monitorDoc("quality", map[string]any{
		"displayName": "Quality", "type": "future", "alertChannels": []string{"alerts"},
		"evaluators": []any{map[string]any{"identifier": "accuracy", "displayName": "Accuracy", "alertBelow": 0.9}},
	}))
	require.Equal(t, http.StatusCreated, code, string(raw))
	var made struct {
		Metadata struct {
			UID string `json:"uid"`
		} `json:"metadata"`
	}
	require.NoError(t, json.Unmarshal(raw, &made))
	created := w.audit.outcomes(observability.MonitorCreate)
	require.NotEmpty(t, created)
	assert.Equal(t, []string{"alerts"}, created[len(created)-1].Details["alertChannels"])
	assert.Equal(t, []string{"accuracy below 0.9"}, created[len(created)-1].Details["alertRules"])

	stricter := monitorDoc("quality", map[string]any{
		"type": "future", "displayName": "Quality",
		"evaluators": []any{map[string]any{"identifier": "accuracy", "displayName": "Accuracy", "alertBelow": 0.95}},
	})
	code, raw = w.call(t, w.as(w.a, "amp:"+observability.MonitorRead, "amp:"+observability.MonitorCreate), http.MethodPut, evalMonitor(""), stricter)
	assert.Equal(t, http.StatusForbidden, code, string(raw))
	code, raw = w.call(t, a, http.MethodPut, evalMonitor(""), stricter)
	require.Equal(t, http.StatusOK, code, string(raw))
	updated := w.audit.outcomes(observability.MonitorUpdate)
	require.NotEmpty(t, updated)
	assert.Equal(t, []string{"accuracy below 0.95"}, updated[len(updated)-1].Details["alertRules"])

	// The run fails while amp-api is away, as in TestObservabilityRunReportWaitsForAmpAPI.
	p := newObsPlane(t)
	stop := p.start(t, w)
	eventually(t, "the monitor in the plane's copy", func() bool { return len(p.copied(t, planeMonitors, w.a.id)) == 1 })
	p.tick(t)
	runs := p.planeRuns(t, made.Metadata.UID)
	require.Len(t, runs, 1)
	run := runs[0]["id"].(string)
	stop()
	require.NoError(t, p.db.Table("mod_observability_runs").Where("id = ?", run).Update("created_at", time.Now().UTC().Add(-31*time.Minute)).Error)
	p.tick(t)
	require.Equal(t, "failed", p.planeRuns(t, made.Metadata.UID)[0]["state"])
	outbox := func() []map[string]any {
		var rows []struct{ Body string }
		require.NoError(t, w.db.Table("event_outbox").Select("body").Where("org_id = ?", w.a.id).Find(&rows).Error)
		out := make([]map[string]any, len(rows))
		for i, row := range rows {
			require.NoError(t, json.Unmarshal([]byte(row.Body), &out[i]))
		}
		return out
	}
	assert.Empty(t, outbox(), "nothing is sent while the report waits in the plane")

	ctx := context.Background()
	p.start(t, w)
	eventually(t, "the alert queued", func() bool {
		_ = p.reports.Send(ctx)
		return len(outbox()) > 0
	})
	events := outbox()
	require.Len(t, events, 1, "one alert for the failed run")
	event := events[0]
	assert.Equal(t, "com.choreo.agentmanager."+observability.EventRunFailed, event["type"])
	assert.Equal(t, "monitor-run:"+made.Metadata.UID+":"+run+":failed", event["id"])
	data, _ := event["data"].(map[string]any)
	message, _ := data["message"].(string)
	assert.Contains(t, message, "Monitor: Quality\nError: ")
	assert.Contains(t, message, "no runner started the run")

	code, raw = w.call(t, a, http.MethodGet, evalMonitor(""), nil)
	require.Equal(t, http.StatusOK, code, string(raw))
	var shown struct {
		Status struct {
			LatestRun struct {
				ID          string    `json:"id"`
				TraceStart  time.Time `json:"traceStart"`
				TraceEnd    time.Time `json:"traceEnd"`
				CompletedAt time.Time `json:"completedAt"`
			} `json:"latestRun"`
		} `json:"status"`
	}
	require.NoError(t, json.Unmarshal(raw, &shown))
	require.Equal(t, run, shown.Status.LatestRun.ID)
	start, end, ended := shown.Status.LatestRun.TraceStart.UTC(), shown.Status.LatestRun.TraceEnd.UTC(), shown.Status.LatestRun.CompletedAt.UTC()
	endLayout := "15:04"
	if start.Format(time.DateOnly) != end.Format(time.DateOnly) {
		endLayout = "2 Jan 2006, 15:04"
	}
	assert.Contains(t, message, "Traces: "+start.Format("2 Jan 2006, 15:04")+" to "+end.Format(endLayout)+" UTC")
	assert.Contains(t, message, "Run ended: "+ended.Format("2 Jan 2006, 15:04")+" UTC")
}

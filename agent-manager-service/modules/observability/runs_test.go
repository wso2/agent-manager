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
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

func TestRerunRun(t *testing.T) {
	w := newEvalWorld(t)
	var a, other MonitorResponse
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, monitorsURL, futureMonitor("quality", eval("accuracy", "Accuracy", nil)), &a))
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, monitorsURL, futureMonitor("other", eval("accuracy", "Accuracy", nil)), &other))
	orig := addRun(t, w.db, orgA, a.ID, runFailed, dbx.Now().Add(-time.Hour), nil)
	otherRun := addRun(t, w.db, orgA, other.ID, runSuccess, dbx.Now(), nil)

	// The monitor's evaluators change after the run; the rerun keeps the run's own.
	require.Equal(t, http.StatusOK, w.call(t, orgA, admin, http.MethodPatch, monitorURL("quality", ""),
		map[string]any{"evaluators": []map[string]any{eval("latency_performance", "Latency", nil)}}, nil))

	rerun := monitorURL("quality", "/runs/"+orig+"/rerun")
	var got RunResponse
	require.Equal(t, http.StatusCreated, w.call(t, orgA, dev, http.MethodPost, rerun, nil, &got))
	assert.NotEqual(t, orig, got.ID)
	assert.Equal(t, runPending, got.Status)
	var before, after runRow
	require.NoError(t, w.db.Where("id = ?", orig).Take(&before).Error)
	require.NoError(t, w.db.Where("id = ?", got.ID).Take(&after).Error)
	assert.True(t, before.TraceStart.Equal(after.TraceStart) && before.TraceEnd.Equal(after.TraceEnd), "the same window")
	assert.Equal(t, before.Evaluators, after.Evaluators, "the same evaluators")
	assert.Equal(t, a.ID, after.MonitorID)

	assert.Equal(t, http.StatusForbidden, w.call(t, orgA, grants(PermMonitorRead), http.MethodPost, rerun, nil, nil))
	assert.Equal(t, http.StatusNotFound, w.call(t, orgA, dev, http.MethodPost, monitorURL("quality", "/runs/"+otherRun+"/rerun"), nil, nil), "another monitor's run")
	assert.Equal(t, http.StatusNotFound, w.call(t, orgA, dev, http.MethodPost, monitorURL("quality", "/runs/not-a-uuid/rerun"), nil, nil))
	assert.Equal(t, http.StatusNotFound, w.call(t, orgB, dev, http.MethodPost, rerun, nil, nil), "another organization")
	assert.Equal(t, http.StatusNotFound, w.call(t, orgA, dev, http.MethodPost, monitorURL("gone", "/runs/"+orig+"/rerun"), nil, nil))

	// Up to maxWaitingRuns runs wait; then a rerun is refused until one starts.
	for range maxWaitingRuns - 1 {
		require.Equal(t, http.StatusCreated, w.call(t, orgA, dev, http.MethodPost, rerun, nil, nil))
	}
	assert.Equal(t, http.StatusConflict, w.call(t, orgA, dev, http.MethodPost, rerun, nil, nil))
	require.NoError(t, w.db.Model(&runRow{}).Where("id = ?", got.ID).Update("state", runRunning).Error)
	assert.Equal(t, http.StatusCreated, w.call(t, orgA, dev, http.MethodPost, rerun, nil, nil))
	assert.Len(t, runsOf(t, w.db, a.ID), maxWaitingRuns+2)
}

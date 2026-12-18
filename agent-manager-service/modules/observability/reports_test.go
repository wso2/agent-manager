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
	"context"
	"encoding/json"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// reportAs handles rep as a health.report from instance's channel.
func reportAs(h reports, instance string, rep any) error {
	body, _ := json.Marshal(rep)
	from := &planeConn{plane: obsproto.SharedPlane, instance: instance}
	return h.report(context.Background(), from, obsproto.Message{Kind: obsproto.KindHealthReport, Body: body})
}

func TestReportKeepsEachInstancesLatest(t *testing.T) {
	db := queueDB(t)
	h := reports{db: func() *gorm.DB { return db }, log: slog.New(slog.DiscardHandler)}
	yes := true
	newest := time.Now().UTC().Add(-time.Minute)

	for name, rep := range map[string]any{
		"no store":        obsproto.Report{},
		"a store's text":  obsproto.Report{Store: "Code: 516. DB::Exception"},
		"an unknown code": obsproto.Report{Store: "clickhouse", Error: "password secret-pw refused"},
		"not JSON":        "report",
	} {
		assert.Error(t, reportAs(h, "q-0", rep), name)
	}

	require.NoError(t, reportAs(h, "q-0", obsproto.Report{Store: "clickhouse", StoreReachable: &yes, NewestSpan: &newest, KeysAgeSeconds: 30}))
	no := false
	require.NoError(t, reportAs(h, "q-0", obsproto.Report{Store: "clickhouse", StoreReachable: &no, Error: obsproto.ErrorTimeout, KeysAgeSeconds: 40}))
	require.NoError(t, reportAs(h, "q-1", obsproto.Report{Store: "clickhouse", StoreReachable: &yes, NewestSpan: &newest, KeysAgeSeconds: 10}))
	var rows []healthReport
	require.NoError(t, db.Order("instance").Find(&rows).Error)
	require.Len(t, rows, 2, "one row per instance")
	assert.False(t, *rows[0].StoreReachable)
	assert.Nil(t, rows[0].NewestSpan, "a later report clears what it no longer says")
	assert.Equal(t, obsproto.ErrorTimeout, rows[0].Error)

	// A negative keys age, from a clock that is ahead, is 0 seconds, and a
	// report forgets an instance silent for over a day.
	require.NoError(t, db.Save(&healthReport{Instance: "gone", Store: "clickhouse", ReportedAt: time.Now().UTC().Add(-keepReports - time.Minute)}).Error)
	require.NoError(t, reportAs(h, "q-1", obsproto.Report{Store: "clickhouse", KeysAgeSeconds: -2}))
	rows = nil
	require.NoError(t, db.Order("instance").Find(&rows).Error)
	require.Len(t, rows, 2)
	assert.Equal(t, []string{"q-0", "q-1"}, []string{rows[0].Instance, rows[1].Instance})
	assert.Zero(t, rows[1].KeysAgeSeconds)
}

// TestHealthShowsTheRunnerAndTheWaitingRuns: Health says when an evaluation runner last asked for work and how many
// runs wait, and notes runs that wait while no runner has asked for two minutes; a report keeps both figures, never
// below zero.
func TestHealthShowsTheRunnerAndTheWaitingRuns(t *testing.T) {
	db := queueDB(t)
	h := reports{db: func() *gorm.DB { return db }, log: slog.New(slog.DiscardHandler)}
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)
	n := func(v int64) *int64 { return &v }

	require.NoError(t, reportAs(h, "q-0", obsproto.Report{Store: "clickhouse", RunnerAskedAgeSeconds: n(20), RunsWaiting: n(3)}))
	got := h.health(ctx, dbx.Now())
	assert.Regexp(t, `^a runner asked for work 2\d s ago$`, got["evaluation-runner"])
	assert.Equal(t, int64(3), got["runsWaiting"])
	assert.Nil(t, got["notes"], "runs wait, but a runner asked for work lately")

	put := func(r healthReport) { require.NoError(t, db.Save(&r).Error) }
	put(healthReport{Instance: "q-0", Store: "clickhouse", RunnerAskedAgeSeconds: n(600), RunsWaiting: n(2), ReportedAt: now})
	got = h.health(ctx, now)
	assert.Equal(t, "no runner has asked for work for 10 min", got["evaluation-runner"])
	assert.ElementsMatch(t, []string{runsWaitAlone}, got["notes"])

	put(healthReport{Instance: "q-0", Store: "clickhouse", RunsWaiting: n(1), ReportedAt: now})
	got = h.health(ctx, now)
	assert.Equal(t, "no runner has asked for work since observability-controller started", got["evaluation-runner"])
	assert.ElementsMatch(t, []string{runsWaitAlone}, got["notes"])

	// No run waits: a plane with no runner is not a problem.
	put(healthReport{Instance: "q-0", Store: "clickhouse", RunsWaiting: n(0), ReportedAt: now})
	got = h.health(ctx, now)
	assert.Equal(t, int64(0), got["runsWaiting"])
	assert.Nil(t, got["notes"])

	require.NoError(t, reportAs(h, "q-0", obsproto.Report{Store: "clickhouse", RunnerAskedAgeSeconds: n(-5), RunsWaiting: n(-1)}))
	var row healthReport
	require.NoError(t, db.Where("instance = ?", "q-0").Take(&row).Error)
	assert.Zero(t, *row.RunnerAskedAgeSeconds)
	assert.Zero(t, *row.RunsWaiting)
	require.NoError(t, reportAs(h, "q-0", obsproto.Report{Store: "clickhouse"}))
	require.NoError(t, db.Where("instance = ?", "q-0").Take(&row).Error)
	assert.Nil(t, row.RunnerAskedAgeSeconds, "a later report clears what it no longer says")
	assert.Nil(t, row.RunsWaiting)
}

func TestHealthShowsTheNewestReport(t *testing.T) {
	db := queueDB(t)
	h := reports{db: func() *gorm.DB { return db }, log: slog.New(slog.DiscardHandler)}
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)
	assert.Equal(t, map[string]any{
		"report":            noReport,
		"otel-collector":    "unknown: observability-controller has not reported yet",
		"keys":              "unknown: observability-controller has not reported yet",
		"evaluation-runner": "unknown: observability-controller has not reported yet",
	}, h.health(ctx, now))

	yes, no := true, false
	span := now.Add(-time.Minute)
	put := func(r healthReport) { require.NoError(t, db.Save(&r).Error) }
	put(healthReport{Instance: "old", Store: "clickhouse", StoreReachable: &no, Error: obsproto.ErrorUnreachable, ReportedAt: now.Add(-time.Hour)})
	put(healthReport{Instance: "q-0", Store: "clickhouse", StoreReachable: &yes, NewestSpan: &span, KeysAgeSeconds: 5, ReportedAt: now.Add(-10 * time.Second)})
	assert.Equal(t, map[string]any{
		"store": "clickhouse", "instance": "q-0", "reportedAt": now.Add(-10 * time.Second), "keysAgeSeconds": int64(5),
		"storeReachable": true, "newestSpan": span,
		"otel-collector": "newest span 1 min ago", "keys": "fetched, or observability-controller started, 15 s ago",
		"evaluation-runner": "no runner has asked for work since observability-controller started",
	}, h.health(ctx, now))

	put(healthReport{Instance: "q-0", Store: "clickhouse", StoreReachable: &yes, KeysAgeSeconds: 3600, ReportedAt: now.Add(-10 * time.Second)})
	got := h.health(ctx, now.Add(2*time.Minute))
	assert.ElementsMatch(t, []string{reportIsStale, keysAreStale, noRecentSpans}, got["notes"])
	assert.Equal(t, "no spans in the last day", got["otel-collector"])
	assert.Equal(t, "fetched, or observability-controller started, 1 h ago at the last report", got["keys"])

	put(healthReport{Instance: "q-0", Store: "clickhouse", StoreReachable: &no, Error: obsproto.ErrorTimeout, ReportedAt: now})
	got = h.health(ctx, now)
	assert.Equal(t, obsproto.ErrorTimeout, got["error"])
	assert.Equal(t, false, got["storeReachable"])
	assert.Nil(t, got["notes"])
	assert.Equal(t, "unknown: the store didn't answer", got["otel-collector"])

	// An unreachable store with no code names no collector problem.
	put(healthReport{Instance: "q-0", Store: "clickhouse", StoreReachable: &no, ReportedAt: now})
	assert.Equal(t, map[string]any{
		"store": "clickhouse", "instance": "q-0", "reportedAt": now, "keysAgeSeconds": int64(0), "storeReachable": false,
		"otel-collector": "unknown: the store didn't answer", "keys": "fetched, or observability-controller started, 0 s ago",
		"evaluation-runner": "no runner has asked for work since observability-controller started",
	}, h.health(ctx, now))

	// A store with no reachability check and no newest span says nothing of the collector.
	put(healthReport{Instance: "q-0", Store: "memory", KeysAgeSeconds: 12, ReportedAt: now})
	got = h.health(ctx, now)
	assert.Equal(t, "unknown: the store reports no newest span", got["otel-collector"])
	assert.Equal(t, "fetched, or observability-controller started, 12 s ago", got["keys"])

	// The last good fetch has aged since a recent report; only its age in the
	// report makes it stale, so a missed report doesn't.
	put(healthReport{Instance: "q-0", Store: "clickhouse", KeysAgeSeconds: 20, ReportedAt: now.Add(-30 * time.Second)})
	got = h.health(ctx, now)
	assert.Equal(t, "fetched, or observability-controller started, 50 s ago", got["keys"])
	assert.Nil(t, got["notes"])
	put(healthReport{Instance: "q-0", Store: "clickhouse", KeysAgeSeconds: 30, ReportedAt: now.Add(-60 * time.Second)})
	got = h.health(ctx, now)
	assert.Equal(t, "fetched, or observability-controller started, 1 min ago", got["keys"])
	assert.Nil(t, got["notes"])
	put(healthReport{Instance: "q-0", Store: "clickhouse", KeysAgeSeconds: 601, ReportedAt: now.Add(-60 * time.Second)})
	got = h.health(ctx, now)
	assert.Equal(t, "fetched, or observability-controller started, 11 min ago", got["keys"])
	assert.ElementsMatch(t, []string{keysAreStale}, got["notes"])

	// Past a stale report the keys may have been fetched since, so their age
	// is only as reported; a report stamped ahead adds nothing.
	put(healthReport{Instance: "q-0", Store: "clickhouse", KeysAgeSeconds: 20, ReportedAt: now.Add(-20 * time.Minute)})
	got = h.health(ctx, now)
	assert.Equal(t, "fetched, or observability-controller started, 20 s ago at the last report", got["keys"])
	assert.ElementsMatch(t, []string{reportIsStale}, got["notes"])
	put(healthReport{Instance: "q-0", Store: "clickhouse", KeysAgeSeconds: 20, ReportedAt: now.Add(time.Minute)})
	assert.Equal(t, "fetched, or observability-controller started, 20 s ago", h.health(ctx, now)["keys"])
}

// TestAge: whole seconds, minutes, hours or days, never negative.
func TestAge(t *testing.T) {
	for d, want := range map[time.Duration]string{
		-time.Second:                   "0 s",
		12 * time.Second:               "12 s",
		3*time.Minute + 59*time.Second: "3 min",
		5 * time.Hour:                  "5 h",
		47 * time.Hour:                 "47 h",
		72 * time.Hour:                 "3 d",
	} {
		assert.Equal(t, want, age(d), d)
	}
}

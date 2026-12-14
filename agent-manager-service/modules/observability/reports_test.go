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
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
)

// reportAs posts rep as instance of workload wl.
func reportAs(h reports, wl, instance string, rep any) int {
	return reportFor(h, wl, instance, "", rep)
}

// reportFor reports as instance of wl serving org, or every organization when org is empty.
func reportFor(h reports, wl, instance, org string, rep any) int {
	b := call(func(w http.ResponseWriter, r *http.Request) {
		if wl != "-" {
			r = r.WithContext(modkit.WithWorkload(r.Context(), modkit.Workload{Module: Name, Name: wl, Instance: instance, OrgID: org}))
		}
		h.report(w, r)
	}, "-", rep)
	return b.Code
}

func TestReportKeepsEachInstancesLatest(t *testing.T) {
	db := queueDB(t)
	h := reports{db: func() *gorm.DB { return db }, log: slog.New(slog.DiscardHandler)}
	yes := true
	newest := time.Now().UTC().Add(-time.Minute)

	for name, wl := range map[string]string{"a token from IssueToken": "", "another workload": "other-workload", "no workload": "-"} {
		assert.Equal(t, http.StatusForbidden, reportAs(h, wl, "q-0", obsproto.Report{Store: "clickhouse"}), name)
	}
	for name, rep := range map[string]any{
		"no store":        obsproto.Report{},
		"a store's text":  obsproto.Report{Store: "Code: 516. DB::Exception"},
		"an unknown code": obsproto.Report{Store: "clickhouse", Error: "password secret-pw refused"},
		"not JSON":        "report",
	} {
		assert.Equal(t, http.StatusBadRequest, reportAs(h, QueryWorkload, "q-0", rep), name)
	}

	assert.Equal(t, http.StatusNoContent, reportAs(h, QueryWorkload, "q-0", obsproto.Report{Store: "clickhouse", StoreReachable: &yes, NewestSpan: &newest, KeysFileAgeSeconds: 30}))
	no := false
	assert.Equal(t, http.StatusNoContent, reportAs(h, QueryWorkload, "q-0", obsproto.Report{Store: "clickhouse", StoreReachable: &no, Error: obsproto.ErrorTimeout, KeysFileAgeSeconds: 40}))
	assert.Equal(t, http.StatusNoContent, reportAs(h, QueryWorkload, "q-1", obsproto.Report{Store: "clickhouse", StoreReachable: &yes, NewestSpan: &newest, KeysFileAgeSeconds: 10}))
	var rows []healthReport
	require.NoError(t, db.Order("instance").Find(&rows).Error)
	require.Len(t, rows, 2, "one row per instance")
	assert.False(t, *rows[0].StoreReachable)
	assert.Nil(t, rows[0].NewestSpan, "a later report clears what it no longer says")
	assert.Equal(t, obsproto.ErrorTimeout, rows[0].Error)

	// A keys file stamped ahead by the writer's clock is 0 seconds old, and a
	// report forgets an instance silent for over a day.
	require.NoError(t, db.Save(&healthReport{Instance: "gone", Store: "clickhouse", ReportedAt: time.Now().UTC().Add(-keepReports - time.Minute)}).Error)
	assert.Equal(t, http.StatusNoContent, reportAs(h, QueryWorkload, "q-1", obsproto.Report{Store: "clickhouse", KeysFileAgeSeconds: -2}))
	rows = nil
	require.NoError(t, db.Order("instance").Find(&rows).Error)
	require.Len(t, rows, 2)
	assert.Equal(t, []string{"q-0", "q-1"}, []string{rows[0].Instance, rows[1].Instance})
	assert.Zero(t, rows[1].KeysFileAgeSeconds)
}

// TestReportKeepsTheRunnersState: each instance's word on the evaluation
// runner is kept with its report, and the newest recent one is shown.
func TestReportKeepsTheRunnersState(t *testing.T) {
	db := queueDB(t)
	h := reports{db: func() *gorm.DB { return db }, log: slog.New(slog.DiscardHandler)}
	assert.Equal(t, http.StatusBadRequest, reportAs(h, QueryWorkload, "q-0", obsproto.Report{Store: "clickhouse", Runner: "busy for ever"}))
	state := func() string {
		s, err := runnerState(db, "", time.Now().UTC())
		require.NoError(t, err)
		return s
	}
	assert.Equal(t, RunnerUnknown, state(), "no report")
	for _, tc := range []struct{ sent, want string }{
		{"", RunnerNone},
		{obsproto.RunnerUnreachable, RunnerUnreachable},
		{obsproto.RunnerConnected, RunnerConnected},
		{"", RunnerNone},
	} {
		require.Equal(t, http.StatusNoContent, reportAs(h, QueryWorkload, "q-0", obsproto.Report{Store: "clickhouse", Runner: tc.sent}))
		assert.Equal(t, tc.want, state(), "after %q", tc.sent)
		assert.Equal(t, tc.want, h.health(context.Background(), time.Now().UTC())[runnerLine])
	}
	var rows []runnerReport
	require.NoError(t, db.Find(&rows).Error)
	assert.Len(t, rows, 1, "one row per instance")
	require.NoError(t, db.Model(&runnerReport{}).Where("1 = 1").Update("reported_at", time.Now().UTC().Add(-staleReport-time.Second)).Error)
	assert.Equal(t, RunnerUnknown, state(), "a stale report")
}

// TestRunnerStateIsTheOrgs: an organization's runs see the runner as the
// recent reports of the instances serving it (it alone, or every
// organization) say, connected if any of them is.
func TestRunnerStateIsTheOrgs(t *testing.T) {
	db := queueDB(t)
	h := reports{db: func() *gorm.DB { return db }, log: slog.New(slog.DiscardHandler)}
	put := func(instance, org, runner string) {
		t.Helper()
		require.Equal(t, http.StatusNoContent, reportFor(h, QueryWorkload, instance, org, obsproto.Report{Store: "clickhouse", Runner: runner}))
	}
	state := func(org string) string {
		t.Helper()
		s, err := runnerState(db, org, time.Now().UTC())
		require.NoError(t, err)
		return s
	}
	put("q-a", "org-a", obsproto.RunnerUnreachable)
	put("q-all", "", "")
	put("q-b", "org-b", obsproto.RunnerConnected)
	assert.Equal(t, RunnerUnreachable, state("org-a"), "org-a's own instance can't reach its runner")
	assert.Equal(t, RunnerConnected, state("org-b"))
	assert.Equal(t, RunnerNone, state("org-c"), "only the instance for every organization, with no runner")
	assert.Equal(t, RunnerConnected, state(""), "any instance")

	put("q-all", "", obsproto.RunnerConnected)
	assert.Equal(t, RunnerConnected, state("org-a"), "the instance for every organization reaches its runner")
	assert.Equal(t, RunnerConnected, state("org-c"))
	var row runnerReport
	require.NoError(t, db.Where("instance = ?", "q-a").Take(&row).Error)
	assert.Equal(t, "org-a", row.OrgID)

	require.NoError(t, db.Model(&runnerReport{}).Where("instance <> ?", "q-a").
		Update("reported_at", time.Now().UTC().Add(-staleReport-time.Second)).Error)
	assert.Equal(t, RunnerUnreachable, state("org-a"), "a stale report is not counted")
	assert.Equal(t, RunnerUnknown, state("org-b"))
}

// TestRunnerStateOfSameNamedInstances: an instance of one organization named
// like another organization's keeps its own row and leaves the other's state.
func TestRunnerStateOfSameNamedInstances(t *testing.T) {
	db := queueDB(t)
	h := reports{db: func() *gorm.DB { return db }, log: slog.New(slog.DiscardHandler)}
	put := func(org, runner string) {
		t.Helper()
		require.Equal(t, http.StatusNoContent, reportFor(h, QueryWorkload, "observability-query", org, obsproto.Report{Store: "clickhouse", Runner: runner}))
	}
	put("org-a", obsproto.RunnerConnected)
	put("org-b", "")
	put("org-b", obsproto.RunnerUnreachable)
	for org, want := range map[string]string{"org-a": RunnerConnected, "org-b": RunnerUnreachable} {
		s, err := runnerState(db, org, time.Now().UTC())
		require.NoError(t, err)
		assert.Equal(t, want, s, org)
	}
	var n int64
	require.NoError(t, db.Model(&runnerReport{}).Count(&n).Error)
	assert.EqualValues(t, 2, n, "one row per organization's instance")
}

func TestHealthShowsTheNewestReport(t *testing.T) {
	db := queueDB(t)
	h := reports{db: func() *gorm.DB { return db }, log: slog.New(slog.DiscardHandler)}
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)
	assert.Equal(t, map[string]any{
		"report":         noReport,
		"otel-collector": "unknown: observability-query has not reported yet",
		"keys":           "unknown: observability-query has not reported yet",
	}, h.health(ctx, now))

	yes, no := true, false
	span := now.Add(-time.Minute)
	put := func(r healthReport) { require.NoError(t, db.Save(&r).Error) }
	put(healthReport{Instance: "old", Store: "clickhouse", StoreReachable: &no, Error: obsproto.ErrorUnreachable, ReportedAt: now.Add(-time.Hour)})
	put(healthReport{Instance: "q-0", Store: "clickhouse", StoreReachable: &yes, NewestSpan: &span, KeysFileAgeSeconds: 5, ReportedAt: now.Add(-10 * time.Second)})
	assert.Equal(t, map[string]any{
		"store": "clickhouse", "instance": "q-0", "reportedAt": now.Add(-10 * time.Second), "keysFileAgeSeconds": int64(5),
		"storeReachable": true, "newestSpan": span,
		"otel-collector": "newest span 1 min ago", "keys": "loaded or fetched 15 s ago", "evaluationRunner": RunnerUnknown,
	}, h.health(ctx, now))

	put(healthReport{Instance: "q-0", Store: "clickhouse", StoreReachable: &yes, KeysFileAgeSeconds: 3600, ReportedAt: now.Add(-10 * time.Second)})
	got := h.health(ctx, now.Add(2*time.Minute))
	assert.ElementsMatch(t, []string{reportIsStale, keysAreStale, noRecentSpans}, got["notes"])
	assert.Equal(t, "no spans in the last day", got["otel-collector"])
	assert.Equal(t, "loaded or fetched 1 h ago at the last report", got["keys"])

	put(healthReport{Instance: "q-0", Store: "clickhouse", StoreReachable: &no, Error: obsproto.ErrorTimeout, ReportedAt: now})
	got = h.health(ctx, now)
	assert.Equal(t, obsproto.ErrorTimeout, got["error"])
	assert.Equal(t, false, got["storeReachable"])
	assert.Nil(t, got["notes"])
	assert.Equal(t, "unknown: the store didn't answer", got["otel-collector"])

	// An unreachable store with no code names no collector problem.
	put(healthReport{Instance: "q-0", Store: "clickhouse", StoreReachable: &no, ReportedAt: now})
	assert.Equal(t, map[string]any{
		"store": "clickhouse", "instance": "q-0", "reportedAt": now, "keysFileAgeSeconds": int64(0), "storeReachable": false,
		"otel-collector": "unknown: the store didn't answer", "keys": "loaded or fetched 0 s ago", "evaluationRunner": RunnerUnknown,
	}, h.health(ctx, now))

	// A store with no reachability check and no newest span says nothing of the collector.
	put(healthReport{Instance: "q-0", Store: "memory", KeysFileAgeSeconds: 12, ReportedAt: now})
	got = h.health(ctx, now)
	assert.Equal(t, "unknown: the store reports no newest span", got["otel-collector"])
	assert.Equal(t, "loaded or fetched 12 s ago", got["keys"])

	// The last good fetch has aged since a recent report; only its age in the
	// report makes it stale, so a missed report doesn't.
	put(healthReport{Instance: "q-0", Store: "clickhouse", KeysFileAgeSeconds: 20, ReportedAt: now.Add(-30 * time.Second)})
	got = h.health(ctx, now)
	assert.Equal(t, "loaded or fetched 50 s ago", got["keys"])
	assert.Nil(t, got["notes"])
	put(healthReport{Instance: "q-0", Store: "clickhouse", KeysFileAgeSeconds: 30, ReportedAt: now.Add(-60 * time.Second)})
	got = h.health(ctx, now)
	assert.Equal(t, "loaded or fetched 1 min ago", got["keys"])
	assert.Nil(t, got["notes"])
	put(healthReport{Instance: "q-0", Store: "clickhouse", KeysFileAgeSeconds: 601, ReportedAt: now.Add(-60 * time.Second)})
	got = h.health(ctx, now)
	assert.Equal(t, "loaded or fetched 11 min ago", got["keys"])
	assert.ElementsMatch(t, []string{keysAreStale}, got["notes"])

	// Past a stale report the keys may have been fetched since, so their age
	// is only as reported; a report stamped ahead adds nothing.
	put(healthReport{Instance: "q-0", Store: "clickhouse", KeysFileAgeSeconds: 20, ReportedAt: now.Add(-20 * time.Minute)})
	got = h.health(ctx, now)
	assert.Equal(t, "loaded or fetched 20 s ago at the last report", got["keys"])
	assert.ElementsMatch(t, []string{reportIsStale}, got["notes"])
	put(healthReport{Instance: "q-0", Store: "clickhouse", KeysFileAgeSeconds: 20, ReportedAt: now.Add(time.Minute)})
	assert.Equal(t, "loaded or fetched 20 s ago", h.health(ctx, now)["keys"])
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

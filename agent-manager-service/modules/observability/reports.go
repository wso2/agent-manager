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
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"time"

	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

const (
	// staleReport is how old the newest report may be before Health says so;
	// observability-query reports every 30 seconds.
	staleReport = 90 * time.Second
	// staleKeys is how long before its report observability-query may have
	// last fetched the keys that check user tokens good before Health says
	// so; it fetches them every 5 minutes.
	staleKeys = 10 * time.Minute
	// keepReports is how long an instance's last report is kept: an instance
	// silent for longer, such as a replaced container, is forgotten.
	keepReports = 24 * time.Hour
	// staleRunner is how long ago a runner may have last asked for work and
	// still count as there; a runner asks at least once a minute.
	staleRunner = 2 * time.Minute
)

// Health's notes.
const (
	noReport      = "observability-query has not reported yet"
	reportIsStale = "observability-query has not reported in the last 90 seconds"
	keysAreStale  = "observability-query has not fetched the keys that check user tokens in the last 10 minutes: a key added or removed may not be in use yet"
	runsWaitAlone = "monitor runs are waiting and no evaluation runner has asked for work in the last 2 minutes: start a runner, or check that it reaches the runner port with the runner token"
	noRecentSpans = "no spans in the last day: the collector may be down, or no agent is sending"
)

// Health's lines from observability-query's report: the collector, which
// opens no channel, and the keys observability-query keeps for it.
const (
	collector  = "otel-collector"
	keysLine   = "keys"
	runnerLine = "evaluation-runner"
)

// storeName is a store's name as observability-query reports it.
var storeName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,63}$`)

// healthReport is observability-query's last report, one row per instance.
type healthReport struct {
	Instance           string     `gorm:"column:instance;primaryKey"`
	Store              string     `gorm:"column:store"`
	StoreReachable     *bool      `gorm:"column:store_reachable"`
	NewestSpan         *time.Time `gorm:"column:newest_span"`
	KeysFileAgeSeconds int64      `gorm:"column:keys_file_age_seconds"`
	Error              string     `gorm:"column:error"`
	// RunnerAskedAgeSeconds is nil when no runner asked since the instance started.
	RunnerAskedAgeSeconds *int64    `gorm:"column:runner_asked_age_seconds"`
	RunsWaiting           *int64    `gorm:"column:runs_waiting"`
	ReportedAt            time.Time `gorm:"column:reported_at"`
}

func (healthReport) TableName() string { return "mod_observability_reports" }

// reports keeps observability-query's reports and shows the newest in Health.
type reports struct {
	db  func() *gorm.DB
	log *slog.Logger
}

// report handles a plane's health.report: the instance's view of the trace store, kept until its next one. A
// connected plane's newest report is kept on its row; the shared plane's, one per instance, in the reports table.
func (h reports) report(ctx context.Context, from *planeConn, msg obsproto.Message) error {
	var rep obsproto.Report
	if err := json.Unmarshal(msg.Body, &rep); err != nil || !storeName.MatchString(rep.Store) ||
		(rep.Error != "" && rep.Error != obsproto.ErrorUnreachable && rep.Error != obsproto.ErrorTimeout) {
		return errors.New("not a health report")
	}
	if from.plane != obsproto.SharedPlane {
		return h.planeReport(ctx, from.plane, rep)
	}
	row := healthReport{
		Instance: from.instance, Store: rep.Store, StoreReachable: rep.StoreReachable,
		KeysFileAgeSeconds: max(rep.KeysFileAgeSeconds, 0), Error: rep.Error, ReportedAt: dbx.Now(),
		RunnerAskedAgeSeconds: notBelowZero(rep.RunnerAskedAgeSeconds), RunsWaiting: notBelowZero(rep.RunsWaiting),
	}
	if rep.NewestSpan != nil {
		t := rep.NewestSpan.UTC().Truncate(time.Microsecond)
		row.NewestSpan = &t
	}
	db := h.db().WithContext(ctx)
	if _, err := dbx.Upsert(db, &row, func(db *gorm.DB) error {
		return db.Model(&healthReport{}).Where("instance = ?", row.Instance).Updates(map[string]any{
			"store": row.Store, "store_reachable": row.StoreReachable, "newest_span": row.NewestSpan,
			"keys_file_age_seconds": row.KeysFileAgeSeconds, "error": row.Error, "reported_at": row.ReportedAt,
			"runner_asked_age_seconds": row.RunnerAskedAgeSeconds, "runs_waiting": row.RunsWaiting,
		}).Error
	}); err != nil {
		return fmt.Errorf("keeping the report: %w", err)
	}
	if err := db.Where("reported_at < ?", row.ReportedAt.Add(-keepReports)).Delete(&healthReport{}).Error; err != nil {
		h.log.WarnContext(ctx, "observability: removing old health reports failed", "error", err)
	}
	return nil
}

// notBelowZero is v, or 0 when v is below it.
func notBelowZero(v *int64) *int64 {
	if v != nil && *v < 0 {
		zero := int64(0)
		return &zero
	}
	return v
}

// planeReport keeps a connected plane's newest report on its row.
func (h reports) planeReport(ctx context.Context, planeID string, rep obsproto.Report) error {
	now := dbx.Now()
	var newest, failed any
	if rep.NewestSpan != nil {
		newest = rep.NewestSpan.UTC().Truncate(time.Microsecond)
	}
	if rep.Error != "" {
		failed = rep.Error
	}
	err := h.db().WithContext(ctx).Model(&plane{}).Where("id = ?", planeID).Updates(map[string]any{
		"store": rep.Store, "store_reachable": rep.StoreReachable, "newest_span": newest, "report_error": failed, "reported_at": now,
	}).Error
	if err != nil {
		return fmt.Errorf("keeping the plane's report: %w", err)
	}
	return nil
}

// health is the shared plane's newest report: the store, whether it answered, its newest
// span of the last day, how long ago the keys that check user tokens were
// last fetched good, a line each for the collector and the keys, and notes for what looks wrong. The core adds the
// workload registry; neither workload is required, so a missing plane shows in the channel line, not the status.
func (h reports) health(ctx context.Context, now time.Time) map[string]any {
	var r healthReport
	err := h.db().WithContext(ctx).Order("reported_at DESC").Take(&r).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return withoutReport(noReport)
	}
	if err != nil {
		return withoutReport("reading the last report failed")
	}
	detail := map[string]any{
		"store": r.Store, "instance": r.Instance, "reportedAt": r.ReportedAt.UTC(),
		"keysFileAgeSeconds": r.KeysFileAgeSeconds,
		collector:            collectorLine(r, now),
		keysLine:             keysAgeLine(r, now),
		runnerLine:           runnerAskedLine(r, now),
	}
	var notes []string
	if r.RunsWaiting != nil {
		detail["runsWaiting"] = *r.RunsWaiting
		if *r.RunsWaiting > 0 && !runnerAskedLately(r, now) {
			notes = append(notes, runsWaitAlone)
		}
	}
	if now.Sub(r.ReportedAt) > staleReport {
		notes = append(notes, reportIsStale)
	}
	if time.Duration(r.KeysFileAgeSeconds)*time.Second > staleKeys {
		notes = append(notes, keysAreStale)
	}
	if r.StoreReachable != nil {
		detail["storeReachable"] = *r.StoreReachable
	}
	switch {
	case r.Error != "":
		detail["error"] = r.Error
	case r.NewestSpan != nil:
		detail["newestSpan"] = r.NewestSpan.UTC()
	case r.StoreReachable != nil && *r.StoreReachable:
		notes = append(notes, noRecentSpans)
	}
	if len(notes) > 0 {
		detail["notes"] = notes
	}
	return detail
}

// withoutReport is Health's detail when there is no report to show.
func withoutReport(why string) map[string]any {
	return map[string]any{"report": why, collector: "unknown: " + why, keysLine: "unknown: " + why, runnerLine: "unknown: " + why}
}

// runnerAsked is how long before now a runner last asked for work, as far as the report shows; false when none has.
func runnerAsked(r healthReport, now time.Time) (time.Duration, bool) {
	if r.RunnerAskedAgeSeconds == nil {
		return 0, false
	}
	return time.Duration(*r.RunnerAskedAgeSeconds)*time.Second + max(now.Sub(r.ReportedAt), 0), true
}

// runnerAskedLately reports whether a runner asked for work within staleRunner.
func runnerAskedLately(r healthReport, now time.Time) bool {
	ago, asked := runnerAsked(r, now)
	return asked && ago <= staleRunner
}

// runnerAskedLine says when an evaluation runner last asked for work.
func runnerAskedLine(r healthReport, now time.Time) string {
	ago, asked := runnerAsked(r, now)
	switch {
	case !asked:
		return "no runner has asked for work since observability-query started"
	case ago > staleRunner:
		return "no runner has asked for work for " + age(ago)
	}
	return "a runner asked for work " + age(ago) + " ago"
}

// collectorLine says when the newest span arrived, as far as the report shows.
func collectorLine(r healthReport, now time.Time) string {
	switch {
	case r.Error != "" || (r.StoreReachable != nil && !*r.StoreReachable):
		return "unknown: the store didn't answer"
	case r.NewestSpan != nil:
		return "newest span " + age(now.Sub(*r.NewestSpan)) + " ago"
	case r.StoreReachable != nil:
		return "no spans in the last day"
	default:
		return "unknown: the store reports no newest span"
	}
}

// keysAgeLine says when the keys were last fetched good, or, before the first
// good fetch, observability-query started; past a stale report, only as it
// was reported.
func keysAgeLine(r healthReport, now time.Time) string {
	line := "fetched, or observability-query started, " + age(keysFileAge(r, now)) + " ago"
	if now.Sub(r.ReportedAt) > staleReport {
		line += " at the last report"
	}
	return line
}

// keysFileAge is how long ago the keys were last fetched good when
// reported, plus the time since a report that isn't stale; past that they may
// have been fetched since.
func keysFileAge(r healthReport, now time.Time) time.Duration {
	reported := time.Duration(r.KeysFileAgeSeconds) * time.Second
	if since := now.Sub(r.ReportedAt); since > 0 && since <= staleReport {
		return reported + since
	}
	return reported
}

// age is d in whole seconds, minutes, hours or days.
func age(d time.Duration) string {
	d = max(d, 0)
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%d s", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%d min", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d h", int(d.Hours()))
	default:
		return fmt.Sprintf("%d d", int(d.Hours()/24))
	}
}

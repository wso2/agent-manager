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
	"net/http"
	"regexp"
	"time"

	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/spankeyv1"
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
)

// Health's notes.
const (
	noReport      = "observability-query has not reported yet"
	reportIsStale = "observability-query has not reported in the last 90 seconds"
	keysAreStale  = "observability-query has not fetched the keys that check user tokens in the last 10 minutes: a key added or removed may not be in use yet"
	noRecentSpans = "no spans in the last day: the collector may be down, or no agent is sending"
)

// Health's lines from observability-query's report: the collector, which
// sends no heartbeat, and the keys observability-query keeps for it.
const (
	collector = "otel-collector"
	keysLine  = "keys"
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
	ReportedAt         time.Time  `gorm:"column:reported_at"`
}

func (healthReport) TableName() string { return "mod_observability_reports" }

// reports keeps observability-query's reports and shows the newest in Health.
type reports struct {
	db     func() *gorm.DB
	events eventPublisher
	log    *slog.Logger
}

// report serves POST /internal/report: the reporting instance's view of the
// trace store, kept until its next report. A negative keys age is kept as 0.
// An organization's own plane's report is kept in its row instead, and
// Health, the shared plane's, never shows it.
func (h reports) report(w http.ResponseWriter, r *http.Request) {
	s, ok := servedBy(w, r, h.db, h.log, "only observability-query reports the trace store's health")
	if !ok {
		return
	}
	wl, _ := modkit.WorkloadFrom(r.Context())
	var rep obsproto.Report
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxInternalBody)).Decode(&rep); err != nil ||
		!storeName.MatchString(rep.Store) ||
		(rep.Error != "" && rep.Error != obsproto.ErrorUnreachable && rep.Error != obsproto.ErrorTimeout) {
		writeError(w, http.StatusBadRequest, "not a health report")
		return
	}
	if s.org != "" {
		h.planeReport(w, r, s, rep)
		return
	}
	row := healthReport{
		Instance: wl.Instance, Store: rep.Store, StoreReachable: rep.StoreReachable,
		KeysFileAgeSeconds: max(rep.KeysFileAgeSeconds, 0), Error: rep.Error, ReportedAt: dbx.Now(),
	}
	if row.Instance == "" {
		row.Instance = "default"
	}
	if rep.NewestSpan != nil {
		t := rep.NewestSpan.UTC().Truncate(time.Microsecond)
		row.NewestSpan = &t
	}
	db := h.db().WithContext(r.Context())
	if _, err := dbx.Upsert(db, &row, func(db *gorm.DB) error {
		return db.Model(&healthReport{}).Where("instance = ?", row.Instance).Updates(map[string]any{
			"store": row.Store, "store_reachable": row.StoreReachable, "newest_span": row.NewestSpan,
			"keys_file_age_seconds": row.KeysFileAgeSeconds, "error": row.Error, "reported_at": row.ReportedAt,
		}).Error
	}); err != nil {
		h.log.ErrorContext(r.Context(), "observability: keeping a health report failed", "error", err)
		writeError(w, http.StatusInternalServerError, "keeping the report failed")
		return
	}
	if err := db.Where("reported_at < ?", row.ReportedAt.Add(-keepReports)).Delete(&healthReport{}).Error; err != nil {
		h.log.WarnContext(r.Context(), "observability: removing old health reports failed", "error", err)
	}
	w.WriteHeader(http.StatusNoContent)
}

// planeReport keeps an own plane's report in its organization's row, as
// when the plane was last seen. The plane's first report also tells its
// organization's gateways to send spans to it, now that it runs to sign their
// keys.
func (h reports) planeReport(w http.ResponseWriter, r *http.Request, s served, rep obsproto.Report) {
	ctx := r.Context()
	fields := map[string]any{
		"last_seen_at": dbx.Now(), "store": rep.Store, "store_reachable": rep.StoreReachable,
		"newest_span": nil, "report_error": nil,
	}
	if rep.NewestSpan != nil {
		fields["newest_span"] = rep.NewestSpan.UTC().Truncate(time.Microsecond)
	}
	if rep.Error != "" {
		fields["report_error"] = rep.Error
	}
	err := h.db().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		first := tx.Model(&plane{}).Where("org_id = ? AND subject = ? AND last_seen_at IS NULL", s.org, s.subject).Updates(fields)
		if first.Error != nil {
			return first.Error
		}
		if first.RowsAffected > 0 {
			return h.events.PublishTx(ctx, tx, spankeyv1.PlaneChanged.Name(), spankeyv1.PlaneChange{OrgID: s.org})
		}
		return tx.Model(&plane{}).Where("org_id = ? AND subject = ?", s.org, s.subject).Updates(fields).Error
	})
	if err != nil {
		h.log.ErrorContext(ctx, "observability: keeping an own plane's health report failed", "org", s.org, "error", err)
		writeError(w, http.StatusInternalServerError, "keeping the report failed")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// health is the newest report: the store, whether it answered, its newest
// span of the last day, how long ago the keys that check user tokens were
// last fetched good, a line each for the collector and the keys, and notes for what looks wrong. The core adds the
// workload registry: the module is degraded while no observability-query
// instance is connected.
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
	}
	var notes []string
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
	return map[string]any{"report": why, collector: "unknown: " + why, keysLine: "unknown: " + why}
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

// keysAgeLine says when the keys were last fetched good; past a stale
// report, only as it was reported.
func keysAgeLine(r healthReport, now time.Time) string {
	line := "fetched " + age(keysFileAge(r, now)) + " ago"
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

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
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"regexp"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dberr"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

const (
	monitorsTable          = "mod_observability_monitors"
	monitorEvaluatorsTable = "mod_observability_monitor_evaluators"
)

// The kinds of monitor: one for every interval from now on, and one for a past window.
const (
	monitorFuture = "future"
	monitorPast   = "past"
)

// Monitor limits and defaults.
const (
	defaultIntervalMinutes = 60
	minIntervalMinutes     = 5
	maxIntervalMinutes     = 30 * 24 * 60
	maxPastWindow          = 30 * 24 * time.Hour
	// maxMonitorCopyBytes is the largest a monitor may be as JSON in observability-query's copy, each evaluator's settings filled in.
	maxMonitorCopyBytes = 1 << 20
)

// monitorNamePattern is a monitor's name: a DNS label.
var monitorNamePattern = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)

// monitorRow is a monitor of one agent.
type monitorRow struct {
	ID              string     `gorm:"column:id;primaryKey"`
	OrgID           string     `gorm:"column:org_id"`
	ProjectID       string     `gorm:"column:project_id"`
	AgentID         string     `gorm:"column:agent_id"`
	Name            string     `gorm:"column:name"`
	DisplayName     string     `gorm:"column:display_name"`
	Description     string     `gorm:"column:description"`
	Kind            string     `gorm:"column:kind"`
	IntervalMinutes *int       `gorm:"column:interval_minutes"`
	TraceStart      *time.Time `gorm:"column:trace_start"`
	TraceEnd        *time.Time `gorm:"column:trace_end"`
	SamplingPPM     int        `gorm:"column:sampling_ppm"`
	Started         bool       `gorm:"column:started"`
	AlertChannels   []string   `gorm:"column:alert_channels;serializer:json"`
	CreatedBy       string     `gorm:"column:created_by"`
	CreatedAt       time.Time  `gorm:"column:created_at"`
	UpdatedAt       time.Time  `gorm:"column:updated_at"`
}

func (monitorRow) TableName() string { return monitorsTable }

// monitorEvaluatorRow is one evaluator of a monitor, in order.
type monitorEvaluatorRow struct {
	OrgID         string         `gorm:"column:org_id"`
	MonitorID     string         `gorm:"column:monitor_id;primaryKey"`
	SortOrder     int            `gorm:"column:sort_order;primaryKey"`
	Name          string         `gorm:"column:name"`
	Identifier    string         `gorm:"column:identifier"`
	DisplayName   string         `gorm:"column:display_name"`
	Config        map[string]any `gorm:"column:config;serializer:json"`
	AlertBelowPPM *int           `gorm:"column:alert_below_ppm"`
}

func (monitorEvaluatorRow) TableName() string { return monitorEvaluatorsTable }

// evaluator is the row as the API shows it.
func (ev monitorEvaluatorRow) evaluator() MonitorEvaluator {
	return MonitorEvaluator{
		Name: ev.Name, Identifier: ev.Identifier, DisplayName: ev.DisplayName, Config: ev.Config, AlertBelow: fraction(ev.AlertBelowPPM),
	}
}

// MonitorDocument is a monitor as a document: metadata.name is its name, metadata.uid its ID, and its annotations
// name its project and agent.
type MonitorDocument struct {
	APIVersion string           `json:"apiVersion"`
	Kind       string           `json:"kind"`
	Metadata   DocumentMetadata `json:"metadata"`
	Spec       MonitorSpec      `json:"spec"`
	Status     *MonitorStatus   `json:"status,omitempty"`
}

// MonitorSpec is what the user sets on a monitor. An optional field left out of a change is kept.
type MonitorSpec struct {
	DisplayName     string             `json:"displayName"`
	Description     *string            `json:"description,omitempty"`
	Type            string             `json:"type"`
	Evaluators      []MonitorEvaluator `json:"evaluators"`
	IntervalMinutes *int               `json:"intervalMinutes,omitempty"`
	TraceStart      *time.Time         `json:"traceStart,omitempty"`
	TraceEnd        *time.Time         `json:"traceEnd,omitempty"`
	SamplingRate    *float64           `json:"samplingRate,omitempty"`
	AlertChannels   *[]string          `json:"alertChannels,omitempty"`
}

// MonitorStatus is what the server sets on a monitor.
type MonitorStatus struct {
	State   string `json:"state"`
	AgentID string `json:"agentId"`
	// LatestRun is the last run observability-query reported, if any.
	LatestRun *LatestRun `json:"latestRun,omitempty"`
	// NextRunTime is when a started future monitor runs next, as its last run report said.
	NextRunTime *time.Time `json:"nextRunTime,omitempty"`
}

// MonitorListResponse is a page of an agent's monitors.
type MonitorListResponse struct {
	Count      int               `json:"count"`
	List       []MonitorDocument `json:"list"`
	Pagination Pagination        `json:"pagination"`
}

// monitorChange is a change to a monitor: the fields it names.
type monitorChange struct {
	DisplayName     *string
	Description     *string
	Evaluators      *[]MonitorEvaluator
	IntervalMinutes *int
	TraceStart      *time.Time
	TraceEnd        *time.Time
	SamplingRate    *float64
	AlertChannels   *[]string
}

// monitorTarget is the project and agent a monitor route names, in the caller's organization.
type monitorTarget struct {
	orgID   string
	project modkit.Project
	agent   modkit.Agent
}

// target looks up ?project= and {agentName} in the caller's organization; false means it answered.
func (e evaluation) target(w http.ResponseWriter, r *http.Request) (monitorTarget, bool) {
	ctx := r.Context()
	projectName, agentName := r.URL.Query().Get("project"), r.PathValue("agentName")
	if projectName == "" {
		writeError(w, http.StatusBadRequest, "the project query parameter is required")
		return monitorTarget{}, false
	}
	orgID, core := modkit.OrgID(ctx), e.core()
	project, err := core.GetProjectByName(ctx, orgID, projectName)
	if err != nil {
		e.lookupFailed(w, r, "project", err)
		return monitorTarget{}, false
	}
	agent, err := core.GetAgentByName(ctx, orgID, project.Name, agentName)
	if err != nil {
		e.lookupFailed(w, r, "agent", err)
		return monitorTarget{}, false
	}
	return monitorTarget{orgID: orgID, project: project, agent: agent}, true
}

// decodeMonitor reads a monitor document whose envelope and annotations name the route's kind, project and agent;
// false means it answered.
func decodeMonitor(w http.ResponseWriter, r *http.Request, t monitorTarget) (MonitorDocument, bool) {
	var doc MonitorDocument
	if !decodeBody(w, r, &doc) {
		return doc, false
	}
	err := checkEnvelope(doc.APIVersion, doc.Kind, kindMonitor)
	if err == nil {
		err = modkit.CheckAgentAnnotations(annotationsOf(doc.Metadata.Annotations), t.project.Name, t.agent.Name)
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return doc, false
	}
	return doc, true
}

// lookupFailed answers 404 when what isn't in the organization, else 500.
func (e evaluation) lookupFailed(w http.ResponseWriter, r *http.Request, what string, err error) {
	if errors.Is(err, modkit.ErrNotFound) {
		writeError(w, http.StatusNotFound, what+" not found")
		return
	}
	e.fail(w, r, "looking up the "+what, err)
}

// monitor loads the agent's monitor the path names; false means it answered.
func (e evaluation) monitor(w http.ResponseWriter, r *http.Request) (monitorTarget, monitorRow, bool) {
	t, ok := e.target(w, r)
	if !ok {
		return t, monitorRow{}, false
	}
	var row monitorRow
	err := e.db().WithContext(r.Context()).Where("org_id = ? AND agent_id = ? AND name = ?", t.orgID, t.agent.ID, r.PathValue("monitorName")).Take(&row).Error
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		writeError(w, http.StatusNotFound, "monitor not found")
		return t, row, false
	case err != nil:
		e.fail(w, r, "reading the monitor", err)
		return t, row, false
	}
	return t, row, true
}

// listMonitors serves GET /agents/{agentName}/monitors?project=: a page of the agent's monitors, newest first.
func (e evaluation) listMonitors(w http.ResponseWriter, r *http.Request) {
	limit, offset, ok := page(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "limit must be a positive number and offset zero or more")
		return
	}
	t, ok := e.target(w, r)
	if !ok {
		return
	}
	db := e.db().WithContext(r.Context())
	var total int64
	if err := db.Model(&monitorRow{}).Where("org_id = ? AND agent_id = ?", t.orgID, t.agent.ID).Count(&total).Error; err != nil {
		e.fail(w, r, "listing monitors", err)
		return
	}
	var rows []monitorRow
	if err := db.Where("org_id = ? AND agent_id = ?", t.orgID, t.agent.ID).
		Order("created_at DESC, name").Limit(limit).Offset(offset).Find(&rows).Error; err != nil {
		e.fail(w, r, "listing monitors", err)
		return
	}
	out, err := e.monitorDocuments(r, t, rows)
	if err != nil {
		e.fail(w, r, "listing monitors", err)
		return
	}
	writeJSON(w, http.StatusOK, MonitorListResponse{
		Count: len(out), List: out, Pagination: Pagination{Limit: limit, Offset: offset, Total: int(total)},
	})
}

// getMonitor serves GET /agents/{agentName}/monitors/{monitorName}?project=.
func (e evaluation) getMonitor(w http.ResponseWriter, r *http.Request) {
	t, row, ok := e.monitor(w, r)
	if ok {
		e.writeMonitor(w, r, http.StatusOK, t, row)
	}
}

// createMonitor serves POST /agents/{agentName}/monitors?project=. The monitor is created started.
func (e evaluation) createMonitor(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	t, ok := e.target(w, r)
	if !ok {
		return
	}
	doc, ok := decodeMonitor(w, r, t)
	if !ok {
		return
	}
	spec := doc.Spec
	evaluators := spec.Evaluators
	nameEvaluators(nil, evaluators)
	now := dbx.Now()
	row := monitorRow{
		ID: uuid.NewString(), OrgID: t.orgID, ProjectID: t.project.ID, AgentID: t.agent.ID,
		Name: doc.Metadata.Name, DisplayName: spec.DisplayName, Description: deref(spec.Description), Kind: spec.Type,
		SamplingPPM: 1_000_000, Started: true, CreatedBy: createdBy(ctx), CreatedAt: now, UpdatedAt: now,
	}
	err := checkMonitorFields(row)
	if err == nil {
		err = applyMonitorSchedule(&row, spec.IntervalMinutes, spec.TraceStart, spec.TraceEnd, spec.SamplingRate, now)
	}
	if err == nil {
		row.AlertChannels, err = e.checkAlertChannels(ctx, t.orgID, t.project.Name, deref(spec.AlertChannels))
	}
	if e.refused(w, r, "creating the monitor", err) {
		return
	}
	err = e.db().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Locked first, so the agent's delete waits for this save and then removes the monitor.
		if _, err := e.core().LockAgent(ctx, tx, row.OrgID, row.AgentID); err != nil {
			return err
		}
		if err := checkMonitorEvaluators(tx, row.OrgID, evaluators); err != nil {
			return err
		}
		if err := checkAlertRules(evaluators, row.AlertChannels); err != nil {
			return err
		}
		if err := tx.Create(&row).Error; err != nil {
			return err
		}
		if err := insertMonitorEvaluators(tx, row, evaluators); err != nil {
			return err
		}
		if err := checkCopySize(tx, row.OrgID, row.ID); err != nil {
			return err
		}
		return e.copy.changed(ctx, tx, row.OrgID, obsproto.SettingMonitor, row.ID)
	})
	if dberr.IsDuplicateKey(err) {
		writeError(w, http.StatusConflict, "the agent already has a monitor "+row.Name)
		return
	}
	if errors.Is(err, modkit.ErrNotFound) {
		writeError(w, http.StatusNotFound, "agent not found")
		return
	}
	if e.refused(w, r, "creating the monitor", err) {
		return
	}
	e.copy.hub.nudge()
	auditMonitor(r, t, row, evaluators)
	modkit.AuditDetail(ctx, "alertChannels", row.AlertChannels)
	e.writeMonitor(w, r, http.StatusCreated, t, row)
}

// updateMonitor serves PUT /agents/{agentName}/monitors/{monitorName}?project=. The document must name the monitor and
// its type; an optional field it leaves out is kept. It never writes started, so it never undoes a stop.
func (e evaluation) updateMonitor(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	t, row, ok := e.monitor(w, r)
	if !ok {
		return
	}
	doc, ok := decodeMonitor(w, r, t)
	if !ok {
		return
	}
	switch {
	case doc.Metadata.Name != row.Name:
		writeError(w, http.StatusBadRequest, "metadata.name must be the monitor's name in the path")
		return
	case doc.Spec.Type != row.Kind:
		writeError(w, http.StatusBadRequest, "spec.type can't change: it is "+row.Kind)
		return
	}
	req := changeOf(doc.Spec)
	var channels []string
	if req.AlertChannels != nil {
		var err error
		channels, err = e.checkAlertChannels(ctx, t.orgID, t.project.Name, *req.AlertChannels)
		if e.refused(w, r, "changing the monitor", err) {
			return
		}
	}
	now := dbx.Now()
	err := e.db().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Locked and read again, so two changes at once each work from the saved monitor.
		if err := dbx.LockRow(tx, monitorsTable, "updated_at", "org_id = ? AND id = ?", row.OrgID, row.ID); err != nil {
			return err
		}
		var locked monitorRow
		if err := tx.Where("org_id = ? AND id = ?", row.OrgID, row.ID).Take(&locked).Error; err != nil {
			return err
		}
		row = locked
		fields := map[string]any{"updated_at": now}
		if req.DisplayName != nil {
			row.DisplayName, fields["display_name"] = *req.DisplayName, *req.DisplayName
		}
		if req.Description != nil {
			row.Description, fields["description"] = *req.Description, *req.Description
		}
		if err := checkMonitorFields(row); err != nil {
			return err
		}
		oldInterval := row.IntervalMinutes
		if err := changeSchedule(&row, req, now, fields); err != nil {
			return err
		}
		// The next run time amp-api shows is the last report's, made with the old interval.
		intervalChanged := row.Kind == monitorFuture && !sameInt(oldInterval, row.IntervalMinutes)
		evals, err := savedEvaluators(tx, row)
		if err != nil {
			return err
		}
		evalsChanged := false
		if req.Evaluators != nil {
			nameEvaluators(evals, *req.Evaluators)
			if err := checkMonitorEvaluators(tx, row.OrgID, *req.Evaluators); err != nil {
				return err
			}
			if err := keepsEvaluators(evals, *req.Evaluators); err != nil {
				return err
			}
			evalsChanged = !sameJSON(evals, *req.Evaluators)
			evals = *req.Evaluators
		}
		if req.AlertChannels != nil {
			row.AlertChannels, fields["alert_channels"] = channels, dbx.JSON(channels)
		}
		if err := checkAlertRules(evals, row.AlertChannels); err != nil {
			return err
		}
		res := tx.Model(&monitorRow{}).Where("org_id = ? AND id = ?", row.OrgID, row.ID).Updates(fields)
		switch {
		case res.Error != nil:
			return res.Error
		case res.RowsAffected == 0:
			return gorm.ErrRecordNotFound
		}
		if evalsChanged {
			if err := tx.Where("org_id = ? AND monitor_id = ?", row.OrgID, row.ID).Delete(&monitorEvaluatorRow{}).Error; err != nil {
				return err
			}
			if err := insertMonitorEvaluators(tx, row, *req.Evaluators); err != nil {
				return err
			}
		}
		// Read it back into a fresh row: gorm leaves a field as it was when the column is NULL.
		var saved monitorRow
		if err := tx.Where("org_id = ? AND id = ?", row.OrgID, row.ID).Take(&saved).Error; err != nil {
			return err
		}
		row = saved
		if intervalChanged {
			if err := clearNextRun(tx, row.OrgID, row.ID); err != nil {
				return err
			}
		}
		if err := checkCopySize(tx, row.OrgID, row.ID); err != nil {
			return err
		}
		return e.copy.changed(ctx, tx, row.OrgID, obsproto.SettingMonitor, row.ID)
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		writeError(w, http.StatusNotFound, "monitor not found")
		return
	}
	if e.refused(w, r, "changing the monitor", err) {
		return
	}
	var evals []MonitorEvaluator
	if req.Evaluators != nil {
		evals = *req.Evaluators
	}
	e.copy.hub.nudge()
	auditMonitor(r, t, row, evals)
	if req.AlertChannels != nil {
		modkit.AuditDetail(ctx, "alertChannels", row.AlertChannels)
	}
	e.writeMonitor(w, r, http.StatusOK, t, row)
}

// changeOf is the change a monitor document asks for: its required fields always, its optional ones when set.
func changeOf(spec MonitorSpec) monitorChange {
	evaluators := spec.Evaluators
	return monitorChange{
		DisplayName: &spec.DisplayName, Description: spec.Description, Evaluators: &evaluators,
		IntervalMinutes: spec.IntervalMinutes, TraceStart: spec.TraceStart, TraceEnd: spec.TraceEnd,
		SamplingRate: spec.SamplingRate, AlertChannels: spec.AlertChannels,
	}
}

// sameInt reports whether a and b are both unset or the same number.
func sameInt(a, b *int) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }

// checkCopySize refuses, in tx, a monitor whose copy for observability-query is over maxMonitorCopyBytes.
func checkCopySize(tx *gorm.DB, orgID, id string) error {
	monitors, err := copyMonitors(tx, "org_id = ? AND id = ?", orgID, id)
	if err != nil {
		return err
	}
	for _, m := range monitors {
		raw, err := json.Marshal(m)
		if err != nil {
			return err
		}
		if len(raw) > maxMonitorCopyBytes {
			return badRequest("the monitor's settings are too large: at most 1 MiB with each evaluator's settings filled in")
		}
	}
	return nil
}

// savedEvaluators are the monitor's saved evaluators, in order.
func savedEvaluators(tx *gorm.DB, row monitorRow) ([]MonitorEvaluator, error) {
	var saved []monitorEvaluatorRow
	if err := tx.Where("org_id = ? AND monitor_id = ?", row.OrgID, row.ID).Order("sort_order").Find(&saved).Error; err != nil {
		return nil, err
	}
	out := make([]MonitorEvaluator, len(saved))
	for i, s := range saved {
		out[i] = s.evaluator()
	}
	return out, nil
}

// sameJSON reports whether a and b encode to the same JSON.
func sameJSON(a, b any) bool {
	x, errX := json.Marshal(a)
	y, errY := json.Marshal(b)
	return errX == nil && errY == nil && bytes.Equal(x, y)
}

// deleteMonitor serves DELETE /agents/{agentName}/monitors/{monitorName}?project=; its evaluators go with it.
func (e evaluation) deleteMonitor(w http.ResponseWriter, r *http.Request) {
	t, row, ok := e.monitor(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	err := e.db().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("org_id = ? AND id = ?", row.OrgID, row.ID).Delete(&monitorRow{}).Error; err != nil {
			return err
		}
		return e.copy.changed(ctx, tx, row.OrgID, obsproto.SettingMonitor, row.ID)
	})
	if err != nil {
		e.fail(w, r, "deleting the monitor", err)
		return
	}
	e.copy.hub.nudge()
	auditMonitor(r, t, row, nil)
	w.WriteHeader(http.StatusNoContent)
}

// deleteAgentMonitors is the delete hook that deletes a deleted agent's monitors in the delete's transaction.
func deleteAgentMonitors(_ context.Context, req modkit.HookRequest) error {
	return deleteMonitorsOf(req.Tx, req.OrgID, req.ID)
}

// deleteMonitorsOf deletes an agent's monitors; their evaluators go with them.
func deleteMonitorsOf(db *gorm.DB, orgID, agentID string) error {
	return db.Where("org_id = ? AND agent_id = ?", orgID, agentID).Delete(&monitorRow{}).Error
}

// startMonitor serves POST .../{monitorName}/start: a stopped future monitor is stored as started.
func (e evaluation) startMonitor(w http.ResponseWriter, r *http.Request) {
	e.setStarted(w, r, true)
}

// stopMonitor serves POST .../{monitorName}/stop: a future monitor is stored as stopped.
func (e evaluation) stopMonitor(w http.ResponseWriter, r *http.Request) {
	e.setStarted(w, r, false)
}

// setStarted starts or stops a future monitor, forgetting when it runs next; 409 when it already is.
func (e evaluation) setStarted(w http.ResponseWriter, r *http.Request, on bool) {
	t, row, ok := e.monitor(w, r)
	if !ok {
		return
	}
	if row.Kind != monitorFuture {
		writeError(w, http.StatusBadRequest, "only a future monitor can be started or stopped")
		return
	}
	ctx, now := r.Context(), dbx.Now()
	changed := false
	err := e.db().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&monitorRow{}).Where("org_id = ? AND id = ? AND started = ?", row.OrgID, row.ID, !on).
			Updates(map[string]any{"started": on, "updated_at": now})
		if changed = res.RowsAffected > 0; res.Error != nil || !changed {
			return res.Error
		}
		if err := clearNextRun(tx, row.OrgID, row.ID); err != nil {
			return err
		}
		return e.copy.changed(ctx, tx, row.OrgID, obsproto.SettingMonitor, row.ID)
	})
	if err != nil {
		e.fail(w, r, "changing the monitor", err)
		return
	}
	if !changed {
		state := map[bool]string{true: "started", false: "stopped"}[on]
		writeError(w, http.StatusConflict, "the monitor is already "+state)
		return
	}
	e.copy.hub.nudge()
	row.Started, row.UpdatedAt = on, now
	auditMonitor(r, t, row, nil)
	e.writeMonitor(w, r, http.StatusOK, t, row)
}

// rerunRun serves POST .../{monitorName}/runs/{runId}/rerun: the plane is asked, as a run.rerun message, for a new
// run over that run's window with its evaluators.
func (e evaluation) rerunRun(w http.ResponseWriter, r *http.Request) {
	t, row, ok := e.monitor(w, r)
	if !ok {
		return
	}
	runID := r.PathValue("runId")
	if !isUUID(runID) {
		writeError(w, http.StatusBadRequest, "runId must be a run's ID")
		return
	}
	plane, err := e.copy.hub.planeFor(r.Context(), e.copy.db(), row.OrgID)
	if err != nil {
		e.fail(w, r, "asking for the rerun", err)
		return
	}
	if plane == "" {
		writeError(w, http.StatusConflict, errNoPlaneMessage)
		return
	}
	err = e.copy.hub.queue(r.Context(), plane, outbound{
		ID: uuid.NewString(), Kind: obsproto.KindRunRerun,
		Body: obsproto.RunRerun{OrgID: row.OrgID, MonitorID: row.ID, RunID: runID},
	})
	if err != nil {
		e.fail(w, r, "asking for the rerun", err)
		return
	}
	auditMonitor(r, t, row, nil)
	modkit.AuditDetail(r.Context(), "runId", runID)
	w.WriteHeader(http.StatusAccepted)
}

// refused answers err: 400 with its message when the caller must fix it, else 500.
func (e evaluation) refused(w http.ResponseWriter, r *http.Request, what string, err error) bool {
	var bad badRequest
	switch {
	case err == nil:
		return false
	case errors.As(err, &bad):
		writeError(w, http.StatusBadRequest, bad.Error())
	default:
		e.fail(w, r, what, err)
	}
	return true
}

// checkMonitorFields checks a monitor's name, display name, description and kind.
func checkMonitorFields(row monitorRow) error {
	switch {
	case len(row.Name) > 63 || !monitorNamePattern.MatchString(row.Name):
		return badRequest("name must be a DNS label: lowercase letters, digits and hyphens, at most 63 characters")
	case !lengthOK(row.DisplayName, 1, 128):
		return badRequest("displayName must have 1 to 128 characters")
	case !lengthOK(row.Description, 0, 512):
		return badRequest("description must have at most 512 characters")
	case row.Kind != monitorFuture && row.Kind != monitorPast:
		return badRequest("type must be future or past")
	}
	return nil
}

// applyMonitorSchedule checks and sets a new monitor's interval (future) or window (past), and its sampling rate.
func applyMonitorSchedule(row *monitorRow, interval *int, start, end *time.Time, rate *float64, now time.Time) error {
	if row.Kind == monitorFuture {
		minutes := defaultIntervalMinutes
		if interval != nil {
			minutes = *interval
		}
		if err := setInterval(row, minutes); err != nil {
			return err
		}
	} else if err := setWindow(row, start, end, now); err != nil {
		return err
	}
	if rate != nil {
		return setSampling(row, *rate)
	}
	return nil
}

// changeSchedule applies a change's interval, window and sampling rate, adding the changed columns to fields.
func changeSchedule(row *monitorRow, req monitorChange, now time.Time, fields map[string]any) error {
	if row.Kind == monitorFuture && req.IntervalMinutes != nil {
		if err := setInterval(row, *req.IntervalMinutes); err != nil {
			return err
		}
		fields["interval_minutes"] = row.IntervalMinutes
	}
	if row.Kind == monitorPast && (req.TraceStart != nil || req.TraceEnd != nil) {
		start, end := cmp.Or(req.TraceStart, row.TraceStart), cmp.Or(req.TraceEnd, row.TraceEnd)
		if !sameTime(start, row.TraceStart) || !sameTime(end, row.TraceEnd) {
			if err := setWindow(row, start, end, now); err != nil {
				return err
			}
			fields["trace_start"], fields["trace_end"] = row.TraceStart, row.TraceEnd
		}
	}
	if req.SamplingRate != nil {
		if err := setSampling(row, *req.SamplingRate); err != nil {
			return err
		}
		fields["sampling_ppm"] = row.SamplingPPM
	}
	return nil
}

// setInterval checks and sets a future monitor's interval.
func setInterval(row *monitorRow, minutes int) error {
	if minutes < minIntervalMinutes || minutes > maxIntervalMinutes {
		return badRequest("intervalMinutes must be from 5 to 43200")
	}
	row.IntervalMinutes = &minutes
	return nil
}

// setWindow checks and sets a past monitor's window.
func setWindow(row *monitorRow, start, end *time.Time, now time.Time) error {
	if start == nil || end == nil {
		return badRequest("traceStart and traceEnd are required for a past monitor")
	}
	// Cut to microseconds, as the database stores them, before the checks.
	s, e := start.UTC().Truncate(time.Microsecond), end.UTC().Truncate(time.Microsecond)
	switch {
	case !e.After(s):
		return badRequest("traceEnd must be after traceStart")
	case e.After(now):
		return badRequest("traceEnd must not be in the future")
	case now.Sub(s) > maxPastWindow:
		return badRequest("traceStart must be within the last 30 days")
	}
	row.TraceStart, row.TraceEnd = &s, &e
	return nil
}

// setSampling checks and sets the share of traces a monitor scores, in millionths.
func setSampling(row *monitorRow, rate float64) error {
	if rate <= 0 || rate > 1 {
		return badRequest("samplingRate must be above 0 and at most 1")
	}
	row.SamplingPPM = *ppm(&rate)
	return nil
}

// ppm is a fraction above 0 in millionths, at least one; nil stays nil.
func ppm(f *float64) *int {
	if f == nil {
		return nil
	}
	n := max(1, int(math.Round(*f*1e6)))
	return &n
}

// fraction is millionths as a fraction; nil stays nil.
func fraction(n *int) *float64 {
	if n == nil {
		return nil
	}
	f := float64(*n) / 1e6
	return &f
}

// sameTime reports whether a and b are both unset or the same instant, to the microsecond the database stores.
func sameTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Truncate(time.Microsecond).Equal(b.Truncate(time.Microsecond))
}

// insertMonitorEvaluators writes a monitor's evaluators in order.
func insertMonitorEvaluators(tx *gorm.DB, row monitorRow, evals []MonitorEvaluator) error {
	rows := make([]monitorEvaluatorRow, len(evals))
	for i, ev := range evals {
		rows[i] = monitorEvaluatorRow{
			OrgID: row.OrgID, MonitorID: row.ID, SortOrder: i, Name: ev.Name, Identifier: ev.Identifier, DisplayName: ev.DisplayName,
			Config: ev.Config, AlertBelowPPM: ppm(ev.AlertBelow),
		}
	}
	return tx.Create(&rows).Error
}

// auditMonitor names the monitor in the request's audit record.
func auditMonitor(r *http.Request, t monitorTarget, row monitorRow, evals []MonitorEvaluator) {
	ctx := r.Context()
	modkit.AuditResource(ctx, "monitor", row.ID, row.Name)
	modkit.AuditDetail(ctx, "projectName", t.project.Name)
	modkit.AuditDetail(ctx, "agentName", t.agent.Name)
	modkit.AuditDetail(ctx, "monitorType", row.Kind)
	if evals != nil {
		names := make([]string, len(evals))
		for i, ev := range evals {
			names[i] = ev.Identifier
		}
		modkit.AuditDetail(ctx, "evaluators", names)
		modkit.AuditDetail(ctx, "alertRules", alertRules(evals))
	}
}

// writeMonitor answers with one monitor.
func (e evaluation) writeMonitor(w http.ResponseWriter, r *http.Request, status int, t monitorTarget, row monitorRow) {
	out, err := e.monitorDocuments(r, t, []monitorRow{row})
	if err != nil {
		e.fail(w, r, "reading the monitor", err)
		return
	}
	writeJSON(w, status, out[0])
}

// monitorDocuments builds the documents of an agent's monitors, with their evaluators and last reported runs; a next
// run time is shown only while it is ahead.
func (e evaluation) monitorDocuments(r *http.Request, t monitorTarget, rows []monitorRow) ([]MonitorDocument, error) {
	out := make([]MonitorDocument, 0, len(rows))
	if len(rows) == 0 {
		return out, nil
	}
	ids := make([]string, len(rows))
	for i, row := range rows {
		ids[i] = row.ID
	}
	db := e.db().WithContext(r.Context())
	var evals []monitorEvaluatorRow
	if err := db.Where("org_id = ? AND monitor_id IN ?", t.orgID, ids).Order("monitor_id, sort_order").Find(&evals).Error; err != nil {
		return nil, err
	}
	byMonitor := map[string][]MonitorEvaluator{}
	for _, ev := range evals {
		byMonitor[ev.MonitorID] = append(byMonitor[ev.MonitorID], ev.evaluator())
	}
	latest, err := latestRuns(db, t.orgID, ids)
	if err != nil {
		return nil, err
	}
	// A run's means are scores: shown only to a caller who may read scores and traces.
	showScores := e.can(r.Context(), PermScoreRead) && e.can(r.Context(), PermTracesRead)
	now := dbx.Now()
	for _, row := range rows {
		description, rate, channels, created := row.Description, float64(row.SamplingPPM)/1e6, nonNil(row.AlertChannels), row.CreatedAt
		m := MonitorDocument{
			APIVersion: apiVersion, Kind: kindMonitor,
			Metadata: DocumentMetadata{
				Name: row.Name, UID: row.ID, CreationTimestamp: &created,
				Annotations: *modkit.AgentAnnotations(t.project.Name, t.agent.Name),
			},
			Spec: MonitorSpec{
				DisplayName: row.DisplayName, Description: &description, Type: row.Kind, Evaluators: nonNil(byMonitor[row.ID]),
				TraceStart: row.TraceStart, TraceEnd: row.TraceEnd, SamplingRate: &rate, AlertChannels: &channels,
			},
			Status: &MonitorStatus{AgentID: row.AgentID},
		}
		if row.Kind == monitorFuture {
			m.Spec.IntervalMinutes = row.IntervalMinutes
		}
		if run, ok := latest[row.ID]; ok {
			m.Status.LatestRun = run.response(evaluatorLabels(byMonitor[row.ID]))
			if !showScores {
				m.Status.LatestRun.Scores = []EvaluatorScoreSummary{}
			}
			if row.Kind == monitorFuture && row.Started && run.NextRunAt != nil && run.NextRunAt.After(now) {
				m.Status.NextRunTime = run.NextRunAt
			}
		}
		m.Status.State = monitorStatus(row, m.Status.LatestRun)
		out = append(out, m)
	}
	return out, nil
}

// monitorStatus is Suspended for a stopped future monitor, Failed for a past monitor whose run over its window
// failed, and Active for every other monitor.
func monitorStatus(row monitorRow, latest *LatestRun) string {
	switch {
	case row.Kind == monitorFuture && !row.Started:
		return "Suspended"
	case row.Kind == monitorPast && latest != nil && latest.Status == obsproto.RunFailed &&
		row.TraceStart != nil && row.TraceEnd != nil && latest.TraceStart.Equal(*row.TraceStart) && latest.TraceEnd.Equal(*row.TraceEnd):
		return "Failed"
	}
	return "Active"
}

// evaluatorLabels are a monitor's evaluators' display names, by their names.
func evaluatorLabels(evals []MonitorEvaluator) map[string]string {
	out := make(map[string]string, len(evals))
	for _, ev := range evals {
		out[ev.Name] = ev.DisplayName
	}
	return out
}

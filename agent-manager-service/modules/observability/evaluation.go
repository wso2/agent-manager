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
	"math"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/notifyv1"
)

// Evaluation's permissions, by short name.
const (
	PermEvaluatorRead   = "evaluator:read"
	PermEvaluatorCreate = "evaluator:create"
	PermEvaluatorUpdate = "evaluator:update"
	PermEvaluatorDelete = "evaluator:delete"
	// PermEvaluatorWriteCode is needed, besides create, update or delete, to write or delete a custom code evaluator.
	PermEvaluatorWriteCode = "evaluator:write_code"
	PermMonitorRead        = "monitor:read"
	PermMonitorCreate      = "monitor:create"
	PermMonitorUpdate      = "monitor:update"
	PermMonitorDelete      = "monitor:delete"
	// PermMonitorExecute starts and stops a monitor, and runs it again on observability-controller.
	PermMonitorExecute = "monitor:execute"
	// PermScoreRead reads scores from observability-controller; no amp-api route needs it.
	PermScoreRead = "score:read"
)

// Evaluation's permissions by their full names, as the host names them.
const (
	EvaluatorRead      = "observability:evaluator:read"
	EvaluatorCreate    = "observability:evaluator:create"
	EvaluatorUpdate    = "observability:evaluator:update"
	EvaluatorDelete    = "observability:evaluator:delete"
	EvaluatorWriteCode = "observability:evaluator:write_code"
	MonitorRead        = "observability:monitor:read"
	MonitorCreate      = "observability:monitor:create"
	MonitorUpdate      = "observability:monitor:update"
	MonitorDelete      = "observability:monitor:delete"
	MonitorExecute     = "observability:monitor:execute"
	ScoreRead          = "observability:score:read"
)

// Starting, stopping and rerunning share monitor:execute, so each is recorded as its own action.
const (
	ActionMonitorStart = "monitor:start"
	ActionMonitorStop  = "monitor:stop"
	ActionMonitorRerun = "monitor:rerun"
)

// evaluationPermissions are evaluation's permissions in the manifest.
var evaluationPermissions = []modkit.Permission{
	{Name: PermEvaluatorRead, DisplayName: "Read Evaluators", Description: "List and read the built-in and custom evaluators"},
	{Name: PermEvaluatorCreate, DisplayName: "Create Evaluators", Description: "Create custom evaluators"},
	{Name: PermEvaluatorUpdate, DisplayName: "Update Evaluators", Description: "Change custom evaluators"},
	{Name: PermEvaluatorDelete, DisplayName: "Delete Evaluators", Description: "Delete custom evaluators"},
	{Name: PermEvaluatorWriteCode, DisplayName: "Write Evaluator Code", Description: "Create, change and delete custom evaluators that run Python code"},
	{Name: PermMonitorRead, DisplayName: "Read Monitors", Description: "List and read monitors and their runs"},
	{Name: PermMonitorCreate, DisplayName: "Create Monitors", Description: "Create monitors"},
	{Name: PermMonitorUpdate, DisplayName: "Update Monitors", Description: "Change monitors"},
	{Name: PermMonitorDelete, DisplayName: "Delete Monitors", Description: "Delete monitors"},
	{Name: PermMonitorExecute, DisplayName: "Run Monitors", Description: "Start and stop monitors, and run them again"},
	{Name: PermScoreRead, DisplayName: "Read Scores", Description: "Read the scores monitors gave the organization's traces, with their explanations"},
	{Name: PermJudgeManage, DisplayName: "Manage Judge Connection", Description: "Set and read the address, model and key LLM judges call; the key is never shown"},
}

// monitorPermissions are the monitor and score permissions every role has.
var monitorPermissions = []string{PermMonitorRead, PermMonitorCreate, PermMonitorUpdate, PermMonitorDelete, PermMonitorExecute, PermScoreRead}

// evaluationGrants are the roles' evaluation permissions; only the admin writes code and manages the judge connection.
var evaluationGrants = map[string][]string{
	"Agent Manager Admin": append([]string{PermEvaluatorRead, PermEvaluatorCreate, PermEvaluatorUpdate, PermEvaluatorDelete, PermEvaluatorWriteCode, PermJudgeManage}, monitorPermissions...),
	"Developer":           append([]string{PermEvaluatorRead}, monitorPermissions...),
	"AI Lead":             append([]string{PermEvaluatorRead, PermEvaluatorCreate, PermEvaluatorUpdate, PermEvaluatorDelete}, monitorPermissions...),
	"Platform Engineer":   append([]string{PermEvaluatorRead}, monitorPermissions...),
}

// evaluatorAuditDetails are what an evaluator change records: its kind and a hash of its source, never the source.
var evaluatorAuditDetails = map[string]string{"evaluatorType": "enum", "level": "enum", "sourceSha256": "identifier", "sourceBytes": "count"}

// monitorAuditDetails are what a monitor change records.
var monitorAuditDetails = map[string]string{
	"projectName": "name", "agentName": "name", "monitorType": "enum", "evaluators": "name-list",
	"alertChannels": "name-list", "alertRules": "name-list",
}

// monitorRerunAuditDetails are what a rerun records: the monitor and the run asked for again.
var monitorRerunAuditDetails = map[string]string{"projectName": "name", "agentName": "name", "monitorType": "enum", "runId": "identifier"}

// evaluationAuditActions classify evaluation's changes and declare their details.
var evaluationAuditActions = []modkit.AuditAction{
	{Name: PermEvaluatorCreate, Severity: "notice", Description: "Create a custom evaluator", Details: evaluatorAuditDetails},
	{Name: PermEvaluatorUpdate, Severity: "notice", Description: "Change a custom evaluator", Details: evaluatorAuditDetails},
	{Name: PermEvaluatorDelete, Severity: "notice", Description: "Delete a custom evaluator", Details: evaluatorAuditDetails},
	{Name: PermMonitorCreate, Description: "Create a monitor", Details: monitorAuditDetails},
	{Name: PermMonitorUpdate, Description: "Change a monitor", Details: monitorAuditDetails},
	{Name: PermMonitorDelete, Description: "Delete a monitor", Details: monitorAuditDetails},
	{Name: ActionMonitorStart, Description: "Start a monitor", Details: monitorAuditDetails},
	{Name: ActionMonitorStop, Description: "Stop a monitor", Details: monitorAuditDetails},
	{Name: ActionMonitorRerun, Description: "Run a monitor again over one of its runs' window", Details: monitorRerunAuditDetails},
	{Name: ActionJudgeSet, Class: "credential", Description: "Set the judge connection LLM judges call", Details: judgeAuditDetails},
}

// evaluation serves the evaluator, monitor and judge connection routes, always within the token's organization.
type evaluation struct {
	db      func() *gorm.DB
	core    func() modkit.CoreAPI
	can     func(ctx context.Context, perm string) bool
	secrets func() modkit.Secrets
	log     *slog.Logger
	// copy tells the organization's plane of each change, in the change's transaction.
	copy settingsCopy
	// notify checks the notification channels a monitor's alerts go to.
	notify func() (notifyv1.Notifier, bool)
}

// evaluationRoutes mounts the evaluator, monitor and judge connection routes; each change is also queued for the plane through copy.
func evaluationRoutes(rt modkit.Runtime, copy settingsCopy) {
	e := newEvaluation(rt, copy)
	const evaluators = "/observability/evaluators"
	const monitors = "/observability/agents/{agentName}/monitors"
	const monitor = monitors + "/{monitorName}"
	// A custom evaluator change is refused when it can't be recorded.
	failClosed := []modkit.RouteOption{modkit.AuditFailClosed()}
	for _, r := range []struct {
		method, path, perm string
		h                  http.HandlerFunc
		opts               []modkit.RouteOption
	}{
		{http.MethodGet, evaluators, PermEvaluatorRead, e.listEvaluators, nil},
		{http.MethodPost, evaluators, PermEvaluatorCreate, e.createEvaluator, failClosed},
		{http.MethodGet, evaluators + "/{identifier}", PermEvaluatorRead, e.getEvaluator, nil},
		{http.MethodPut, evaluators + "/{identifier}", PermEvaluatorUpdate, e.updateEvaluator, failClosed},
		{http.MethodDelete, evaluators + "/{identifier}", PermEvaluatorDelete, e.deleteEvaluator, failClosed},
		{http.MethodGet, monitors, PermMonitorRead, e.listMonitors, nil},
		{http.MethodPost, monitors, PermMonitorCreate, e.createMonitor, nil},
		{http.MethodGet, monitor, PermMonitorRead, e.getMonitor, nil},
		{http.MethodPut, monitor, PermMonitorUpdate, e.updateMonitor, nil},
		{http.MethodDelete, monitor, PermMonitorDelete, e.deleteMonitor, nil},
		{http.MethodPost, monitor + "/start", PermMonitorExecute, e.startMonitor, []modkit.RouteOption{modkit.Audit(ActionMonitorStart)}},
		{http.MethodPost, monitor + "/stop", PermMonitorExecute, e.stopMonitor, []modkit.RouteOption{modkit.Audit(ActionMonitorStop)}},
		{http.MethodPost, monitor + "/runs/{runId}/rerun", PermMonitorExecute, e.rerunRun, []modkit.RouteOption{modkit.Audit(ActionMonitorRerun)}},
		{http.MethodGet, "/observability/judge-connection", PermJudgeManage, e.getJudge, nil},
		{http.MethodPut, "/observability/judge-connection", PermJudgeManage, e.putJudge, []modkit.RouteOption{modkit.Audit(ActionJudgeSet), modkit.AuditFailClosed()}},
	} {
		rt.Handle(r.method, r.path, r.perm, r.h, r.opts...)
	}
}

// newEvaluation is what serves the evaluation routes and tools, from rt.
func newEvaluation(rt modkit.Runtime, copy settingsCopy) evaluation {
	return evaluation{db: rt.DB, core: rt.Core, can: rt.Can, secrets: rt.Secrets, log: rt.Logger(), copy: copy, notify: notifierOf(rt)}
}

// maxEvaluationBody caps a request body on the evaluation routes.
const maxEvaluationBody = 256 << 10

// decodeBody reads a JSON body into v; false means it answered 400.
func decodeBody(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxEvaluationBody)).Decode(v); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, http.StatusRequestEntityTooLarge, "the request body is too large")
			return false
		}
		writeError(w, http.StatusBadRequest, "the request body must be a JSON object")
		return false
	}
	return true
}

// Paging as the core's lists page: limit 1 to 100, 50 by default.
const (
	defaultLimit = 50
	maxLimit     = 100
)

// page reads a list's limit and offset as the core does, answering 400 for one out of range.
func page(w http.ResponseWriter, r *http.Request) (limit, offset int, ok bool) {
	limit = defaultLimit
	q := r.URL.Query()
	var err error
	if s := q.Get("limit"); s != "" {
		if limit, err = strconv.Atoi(s); err != nil || limit < 1 || limit > maxLimit {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("Invalid limit parameter: must be between 1 and %d", maxLimit))
			return 0, 0, false
		}
	}
	if s := q.Get("offset"); s != "" {
		if offset, err = strconv.Atoi(s); err != nil || offset < 0 || offset > math.MaxInt32 {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("Invalid offset parameter: must be between 0 and %d", math.MaxInt32))
			return 0, 0, false
		}
	}
	return limit, offset, true
}

// fail answers a failure the caller can't fix with 500, logging it.
func (e evaluation) fail(w http.ResponseWriter, r *http.Request, what string, err error) {
	e.log.ErrorContext(r.Context(), "observability: "+what+" failed", "error", err)
	writeError(w, http.StatusInternalServerError, what+" failed")
}

// badRequest is a request the caller must fix, answered with 400 and its message.
type badRequest string

func (b badRequest) Error() string { return string(b) }

// lengthOK reports whether s has from lo to hi characters.
func lengthOK(s string, lo, hi int) bool {
	n := utf8.RuneCountInString(s)
	return n >= lo && n <= hi
}

// createdBy is the caller, cut to the column's size.
func createdBy(ctx context.Context) string {
	user := modkit.PrincipalFrom(ctx).User
	if utf8.RuneCountInString(user) > 255 {
		user = string([]rune(user)[:255])
	}
	return user
}

// splitList splits a comma-separated query value, dropping empty items.
func splitList(s string) []string {
	var out []string
	for _, item := range strings.Split(s, ",") {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}

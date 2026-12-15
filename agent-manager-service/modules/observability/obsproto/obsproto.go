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

// Package obsproto is what the observability module's control part (inside
// amp) and its data plane (amp-observability, outside it) agree on. It
// imports only the standard library, so the data plane never links amp.
package obsproto

import (
	"errors"
	"fmt"
	"log/slog"
	"time"
)

// Protocol is the version observability-query speaks in its heartbeats.
const Protocol = "amp-observability/v1"

// Module is the module's name, as tokens name it.
const Module = "observability"

// CredentialRefused is the core's heartbeat error for a credential it
// doesn't hold: unknown, revoked, or for a workload no longer declared.
const CredentialRefused = "invalid_credential"

// ModuleInactive is the core's heartbeat and internal-route error while the
// module is off.
const ModuleInactive = "module_inactive"

// UserTracesScope is the scope a user token needs to read traces.
const UserTracesScope = "amp:" + Module + ":trace:read"

// UserScoresScope is the scope a user token needs, besides UserTracesScope, to read scores.
const UserScoresScope = "amp:" + Module + ":score:read"

// Scopes of the tokens the core issues for the module.
const (
	// ScopeTracesDelete is observability-query's: it leases span deletes.
	ScopeTracesDelete = "traces.delete"
	// ScopeHealthReport is observability-query's: it reports the store's health.
	ScopeHealthReport = "health.report"
	// ScopeRunsExecute is observability-query's: it leases monitor runs and reports them.
	ScopeRunsExecute = "runs.execute"
)

// The AI Gateway module's gateway keys, which the collector's port 4319
// accepts: each names its gateway and organization.
const (
	// GatewayKeyIssuer is a gateway key's issuer.
	GatewayKeyIssuer = "agent-manager-ai-gateway"
	// GatewayKeyAudience is a gateway key's audience.
	GatewayKeyAudience = "amp-gateway-spans"
)

// The module's internal routes for observability-query, under the module's
// internal root. The heartbeat response gives each as an absolute URL by its
// endpoint name.
const (
	EndpointLease  = "deletes-lease"
	PathLease      = "/deletes/lease"
	EndpointDone   = "deletes-done"
	PathDone       = "/deletes/done"
	EndpointReport = "report"
	PathReport     = "/report"

	EndpointRunsLease  = "runs-lease"
	PathRunsLease      = "/runs/lease"
	EndpointRunsReport = "runs-report"
	PathRunsReport     = "/runs/report"
)

// MaxLease is the most delete tasks one lease returns.
const MaxLease = 10

// LeaseRequest asks for up to Max of the delete tasks no live lease holds.
type LeaseRequest struct {
	Max int `json:"max"`
}

// The kinds of delete task.
const (
	// DeleteKindAgent deletes an agent's spans and scores.
	DeleteKindAgent = "agent"
	// DeleteKindMonitor deletes one monitor's scores.
	DeleteKindMonitor = "monitor"
)

// DeleteTask is a leased task: delete what Kind names, then report it done under LeaseID before LeaseExpires.
type DeleteTask struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	OrgID   string `json:"orgId"`
	AgentID string `json:"agentId"`
	// MonitorID is set on a DeleteKindMonitor task only.
	MonitorID    string    `json:"monitorId,omitempty"`
	LeaseID      string    `json:"leaseId"`
	Attempt      int       `json:"attempt"`
	LeaseExpires time.Time `json:"leaseExpires"`
}

// Check refuses a task of an unknown kind, a monitor task without its monitor, or an agent task naming one.
func (t DeleteTask) Check() error {
	switch {
	case t.Kind == DeleteKindAgent && t.MonitorID == "", t.Kind == DeleteKindMonitor && t.MonitorID != "":
		return nil
	case t.Kind == DeleteKindAgent:
		return errors.New("obsproto: an agent delete task names a monitor")
	case t.Kind == DeleteKindMonitor:
		return errors.New("obsproto: a monitor delete task names no monitor")
	}
	return fmt.Errorf("obsproto: unknown delete task kind %q", t.Kind)
}

// LeaseResponse is the tasks leased, possibly none.
type LeaseResponse struct {
	Tasks []DeleteTask `json:"tasks"`
}

// DoneRequest marks a task done under the lease it was given with.
type DoneRequest struct {
	ID      string `json:"id"`
	LeaseID string `json:"leaseId"`
}

// Report is observability-query's view of the trace store: aggregates only.
type Report struct {
	// Store names the store, as its backend names itself.
	Store string `json:"store"`
	// StoreReachable is whether the store answered the last check; absent
	// when the store has none.
	StoreReachable *bool `json:"storeReachable,omitempty"`
	// NewestSpan is the start of the newest span of the last day, if the
	// store reports it and has one.
	NewestSpan *time.Time `json:"newestSpan,omitempty"`
	// KeysFileAgeSeconds is how long ago the older of amp-api's keys and the
	// identity provider's, when one is set, was last fetched and found
	// current; before a set's first good fetch, how long ago
	// observability-query started.
	KeysFileAgeSeconds int64 `json:"keysFileAgeSeconds"`
	// Error is a code when the store didn't answer: ErrorUnreachable or
	// ErrorTimeout. Never the store's own text.
	Error string `json:"error,omitempty"`
	// Runner is RunnerConnected or RunnerUnreachable; absent when no evaluation runner is set up.
	Runner string `json:"runner,omitempty"`
}

// Report error codes.
const (
	ErrorUnreachable = "unreachable"
	ErrorTimeout     = "timeout"
)

// Runner states a report may give.
const (
	RunnerConnected   = "connected"
	RunnerUnreachable = "unreachable"
)

// MaxRunAttempts is how many leases a run gets before it fails.
const MaxRunAttempts = 3

// RunLeaseLength is how long a run lease or an extension lasts.
const RunLeaseLength = 2 * time.Minute

// RunLeaseRequest asks for the oldest pending run, answered with a
// RunLeaseResponse. With RunID and LeaseID it extends the lease the caller
// holds on that run instead, answered with a RunLeaseExtension.
type RunLeaseRequest struct {
	RunID   string `json:"runId,omitempty"`
	LeaseID string `json:"leaseId,omitempty"`
}

// RunLeaseExtension is an extended lease: the run, its lease, and when the lease now ends.
type RunLeaseExtension struct {
	ID           string    `json:"id"`
	LeaseID      string    `json:"leaseId"`
	LeaseExpires time.Time `json:"leaseExpires"`
}

// RunLeaseResponse is the run leased, or null when none is waiting.
type RunLeaseResponse struct {
	Run *RunLease `json:"run"`
}

// RunLease is a monitor run to score: the traces of one agent in one window,
// with the evaluators to run on them. The caller reports it under LeaseID
// before LeaseExpires, or asks again with RunID and LeaseID to hold it longer.
type RunLease struct {
	ID           string    `json:"id"`
	LeaseID      string    `json:"leaseId"`
	Attempt      int       `json:"attempt"`
	LeaseExpires time.Time `json:"leaseExpires"`
	// Deadline is when the run fails if it hasn't been reported.
	Deadline time.Time `json:"deadline"`
	// OrgID, ProjectID and AgentID are the only traces the run may read.
	OrgID      string    `json:"orgId"`
	ProjectID  string    `json:"projectId"`
	AgentID    string    `json:"agentId"`
	MonitorID  string    `json:"monitorId"`
	TraceStart time.Time `json:"traceStart"`
	TraceEnd   time.Time `json:"traceEnd"`
	// SamplingRate is the share of the window's traces to score, above 0 and at most 1.
	SamplingRate float64        `json:"samplingRate"`
	Evaluators   []RunEvaluator `json:"evaluators"`
	// Judge is the organization's judge connection, sent only when an evaluator is an LLM judge.
	Judge *JudgeConnection `json:"judge,omitempty"`
}

// LogValue is the lease without the judge key, for slog.
func (l RunLease) LogValue() slog.Value {
	attrs := []slog.Attr{
		slog.String("id", l.ID), slog.String("orgId", l.OrgID), slog.String("monitorId", l.MonitorID),
		slog.Int("attempt", l.Attempt), slog.Int("evaluators", len(l.Evaluators)),
	}
	if l.Judge != nil {
		attrs = append(attrs, slog.Any("judge", *l.Judge))
	}
	return slog.GroupValue(attrs...)
}

// LogValue is the leased run without the judge key, for slog.
func (r RunLeaseResponse) LogValue() slog.Value {
	if r.Run == nil {
		return slog.StringValue("no run")
	}
	return r.Run.LogValue()
}

// RunEvaluator is one evaluator of a run. A built-in one runs from the
// library by Identifier; a custom one runs Source.
type RunEvaluator struct {
	// Name is the evaluator's name in the monitor; scores and totals use it.
	Name       string `json:"name"`
	Identifier string `json:"identifier"`
	Builtin    bool   `json:"builtin"`
	// Kind is code or llm_judge.
	Kind string `json:"kind"`
	// Level is trace, agent or llm: what one score is for.
	Level string `json:"level"`
	// Source is a custom evaluator's Python code or judge prompt.
	Source string `json:"source,omitempty"`
	// Config is the evaluator's settings; a judge's empty model is the judge connection's.
	Config map[string]any `json:"config"`
}

// JudgeConnection is where LLM judges send their prompts. It logs and prints without its key.
type JudgeConnection struct {
	BaseURL string `json:"baseUrl"`
	Model   string `json:"model"`
	APIKey  string `json:"apiKey,omitempty"`
}

// LogValue is the connection without its key, for slog.
func (c JudgeConnection) LogValue() slog.Value {
	return slog.GroupValue(slog.String("baseUrl", c.BaseURL), slog.String("model", c.Model), slog.Bool("hasApiKey", c.APIKey != ""))
}

// String is the connection without its key, for fmt.
func (c JudgeConnection) String() string {
	return fmt.Sprintf("{baseUrl:%s model:%s hasApiKey:%t}", c.BaseURL, c.Model, c.APIKey != "")
}

// GoString is String, for fmt's %#v.
func (c JudgeConnection) GoString() string { return c.String() }

// Run states a report may give.
const (
	RunSuccess = "success"
	RunFailed  = "failed"
)

// RunReport ends a run the caller holds under LeaseID. It carries totals
// only: no score, trace or explanation of its own.
type RunReport struct {
	RunID   string `json:"runId"`
	LeaseID string `json:"leaseId"`
	// State is RunSuccess or RunFailed.
	State string `json:"state"`
	// Error says what failed, for a failed run or a run that scored only some traces.
	Error  string     `json:"error,omitempty"`
	Totals []RunTotal `json:"totals"`
}

// RunTotal is a run's totals for one of its evaluators; its level is the evaluator's.
type RunTotal struct {
	// Evaluator is the evaluator's Name in the run.
	Evaluator string `json:"evaluator"`
	// Total counts every trace or span the evaluator was given, skipped and failed ones included.
	Total   int `json:"total"`
	Skipped int `json:"skipped"`
	Failed  int `json:"failed"`
	// Mean is the mean score, from 0 to 1, of the ones scored; null when none was.
	Mean *float64 `json:"mean"`
}

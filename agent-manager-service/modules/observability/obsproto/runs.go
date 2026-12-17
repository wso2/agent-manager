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

package obsproto

import "time"

// The states a run ends in.
const (
	RunSuccess = "success"
	RunFailed  = "failed"
)

// The errors amp-api raises no alert for: a run its monitor's stop failed, or one failed with an older run no runner
// started, which alerts itself.
const (
	RunErrorStoppedBeforeStart  = "the monitor was stopped before the run started"
	RunErrorStoppedWhileRunning = "the monitor was stopped while the run was running"
	RunErrorOlderNotStarted     = "an older run of the monitor found no runner within 30 minutes"
)

// RunReport says how a monitor's run ended. It carries totals only: no score, trace or explanation.
type RunReport struct {
	RunID     string `json:"runId"`
	OrgID     string `json:"orgId"`
	MonitorID string `json:"monitorId"`
	// State is RunSuccess or RunFailed.
	State string `json:"state"`
	// TraceStart and TraceEnd are the time window the run scored.
	TraceStart  time.Time  `json:"traceStart"`
	TraceEnd    time.Time  `json:"traceEnd"`
	StartedAt   *time.Time `json:"startedAt,omitempty"`
	CompletedAt time.Time  `json:"completedAt"`
	// Error says what failed, for a failed run or a run that scored only some traces.
	Error  string     `json:"error,omitempty"`
	Totals []RunTotal `json:"totals"`
	// NextRunAt is when the monitor runs next, as the plane has it when the report is sent; only for a started future monitor.
	NextRunAt *time.Time `json:"nextRunAt,omitempty"`
}

// RunRerun names the run of a monitor that a user asked to run again.
type RunRerun struct {
	OrgID     string `json:"orgId"`
	MonitorID string `json:"monitorId"`
	RunID     string `json:"runId"`
}

// RunTotal is a run's totals for one of its evaluators.
type RunTotal struct {
	// Evaluator is the evaluator's display name in the monitor, and Identifier the evaluator it is.
	Evaluator  string `json:"evaluator"`
	Identifier string `json:"identifier"`
	// Level is trace, agent or llm: what one score is for.
	Level string `json:"level"`
	// Total counts every trace or span the evaluator was given, skipped and failed ones included.
	Total   int `json:"total"`
	Skipped int `json:"skipped"`
	Failed  int `json:"failed"`
	// Mean is the mean score, from 0 to 1, of the ones scored; null when none was.
	Mean *float64 `json:"mean"`
}

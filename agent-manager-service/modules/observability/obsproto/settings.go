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

import (
	"fmt"
	"log/slog"
	"time"
)

// KindSettingChanged, from amp-api, is one evaluation setting as it is when the message is sent, or its deletion; its body is a SettingChanged.
const KindSettingChanged = "setting.changed"

// CopySettings is the part of the full copy that holds the evaluation settings; it is a Settings.
const CopySettings = "settings"

// The settings a SettingChanged names.
const (
	SettingEvaluator = "evaluator"
	SettingMonitor   = "monitor"
	SettingJudge     = "judge"
)

// Settings is one piece of the evaluation settings of the organizations a plane serves. An organization with many
// settings has them over several pieces, and they replace what the plane holds of it once a piece names it in Complete.
type Settings struct {
	Evaluators []Evaluator       `json:"evaluators"`
	Monitors   []Monitor         `json:"monitors"`
	Judges     []JudgeConnection `json:"judges"`
	// JudgesUnread are the organizations whose judge connection amp-api could not read: the plane keeps the one it holds.
	JudgesUnread []string `json:"judgesUnread,omitempty"`
	// Complete are the organizations whose settings end with this piece.
	Complete []string `json:"complete,omitempty"`
}

// SettingChanged is one setting of an organization: deleted, or as it is now in Evaluator, Monitor or Judge.
type SettingChanged struct {
	OrgID   string `json:"orgId"`
	Setting string `json:"setting"`
	// ID is the evaluator's or the monitor's; an organization has one judge connection, which needs none.
	ID      string `json:"id,omitempty"`
	Deleted bool   `json:"deleted,omitempty"`
	// Unread is set when amp-api could not read the setting: the plane keeps what it holds.
	Unread    bool             `json:"unread,omitempty"`
	Evaluator *Evaluator       `json:"evaluator,omitempty"`
	Monitor   *Monitor         `json:"monitor,omitempty"`
	Judge     *JudgeConnection `json:"judge,omitempty"`
}

// Evaluator is a custom evaluator as a run needs it.
type Evaluator struct {
	OrgID      string `json:"orgId"`
	ID         string `json:"id"`
	Identifier string `json:"identifier"`
	// Kind is code or llm_judge.
	Kind string `json:"kind"`
	// Level is trace, agent or llm: what one score is for.
	Level string `json:"level"`
	// Source is the Python code or the judge's prompt.
	Source string `json:"source"`
}

// Monitor is a monitor as its runs need it.
type Monitor struct {
	OrgID     string `json:"orgId"`
	ID        string `json:"id"`
	ProjectID string `json:"projectId"`
	AgentID   string `json:"agentId"`
	Name      string `json:"name"`
	// Kind is future, with IntervalMinutes, or past, with TraceStart and TraceEnd.
	Kind            string     `json:"kind"`
	IntervalMinutes *int       `json:"intervalMinutes,omitempty"`
	TraceStart      *time.Time `json:"traceStart,omitempty"`
	TraceEnd        *time.Time `json:"traceEnd,omitempty"`
	// SamplingPPM is the share of traces scored, in millionths.
	SamplingPPM int `json:"samplingPpm"`
	// Started is false while a future monitor is stopped.
	Started    bool               `json:"started"`
	Evaluators []MonitorEvaluator `json:"evaluators"`
}

// MonitorEvaluator is one evaluator of a monitor, by the name it has there, with its settings.
type MonitorEvaluator struct {
	// Name is the evaluator's fixed key in the monitor: its scores, totals and alert rule go under it.
	Name        string         `json:"name"`
	Identifier  string         `json:"identifier"`
	DisplayName string         `json:"displayName"`
	Config      map[string]any `json:"config,omitempty"`
}

// JudgeConnection is where an organization's LLM judges send their prompts. It logs and prints without its key.
type JudgeConnection struct {
	OrgID   string `json:"orgId"`
	BaseURL string `json:"baseUrl"`
	Model   string `json:"model"`
	// APIKeyHeader is the header the key is sent in.
	APIKeyHeader string `json:"apiKeyHeader,omitempty"`
	APIKey       string `json:"apiKey,omitempty"`
}

// LogValue is the connection without its key, for slog.
func (c JudgeConnection) LogValue() slog.Value {
	return slog.GroupValue(slog.String("orgId", c.OrgID), slog.String("baseUrl", c.BaseURL), slog.String("model", c.Model), slog.Bool("hasApiKey", c.APIKey != ""))
}

// String is the connection without its key, for fmt.
func (c JudgeConnection) String() string {
	return fmt.Sprintf("{orgId:%s baseUrl:%s model:%s hasApiKey:%t}", c.OrgID, c.BaseURL, c.Model, c.APIKey != "")
}

// GoString is String, for fmt's %#v.
func (c JudgeConnection) GoString() string { return c.String() }

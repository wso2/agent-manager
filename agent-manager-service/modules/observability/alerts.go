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
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/notifyv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
)

// The event types of a monitor's alerts.
const (
	EventScoreBreached = "observability.monitor.score_breached"
	EventRunFailed     = "observability.monitor.run_failed"
)

const (
	// maxAlertChannels caps the notification channels of one monitor.
	maxAlertChannels = 20
	// maxAlertError is the longest run error an alert shows.
	maxAlertError = 300
	// alertTime is how an alert writes a time.
	alertTime = "2 Jan 2006, 15:04"
)

// monitorAlerts decides the alerts of a run report and queues them for the monitor's notification channels.
type monitorAlerts struct {
	core   func() modkit.CoreAPI
	notify func() (notifyv1.Notifier, bool)
}

// notifierOf looks up the core's notifications/v1 each time it is called, as a capability is looked up when needed.
func notifierOf(rt modkit.Runtime) func() (notifyv1.Notifier, bool) {
	return func() (notifyv1.Notifier, bool) { return modkit.Lookup(rt, notifyv1.ID) }
}

// alertTarget is what a run report's alerts name from the core: the monitor's agent and the organization's handle.
type alertTarget struct {
	agent   modkit.Agent
	orgName string
}

// target looks up what rep's alerts name, before its transaction: the core reads on its own connection, and SQLite
// has one. ok is false when nothing can be sent, or the monitor or its agent is gone.
func (a monitorAlerts) target(ctx context.Context, db *gorm.DB, rep lastRunRow) (alertTarget, bool, error) {
	if a.notify == nil {
		return alertTarget{}, false, nil
	}
	if _, ok := a.notify(); !ok {
		return alertTarget{}, false, nil
	}
	var mon monitorRow
	err := db.Select("agent_id").Where("org_id = ? AND id = ?", rep.OrgID, rep.MonitorID).Take(&mon).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return alertTarget{}, false, nil
	}
	if err != nil {
		return alertTarget{}, false, err
	}
	core := a.core()
	agent, err := core.GetAgent(ctx, rep.OrgID, mon.AgentID)
	if errors.Is(err, modkit.ErrNotFound) {
		return alertTarget{}, false, nil
	}
	if err != nil {
		return alertTarget{}, false, err
	}
	// The handle names the organization in the message; without it the message shows the ID.
	org, _ := core.GetOrg(ctx, rep.OrgID)
	return alertTarget{agent: agent, orgName: org.Handle}, true, nil
}

// of are the alerts rep raises, read in tx after the monitor's lock, so the rules and channels are the ones kept;
// none when the monitor has no channel or no rule.
func (a monitorAlerts) of(tx *gorm.DB, rep lastRunRow, to alertTarget) ([]notifyv1.Notification, error) {
	var mon monitorRow
	if err := tx.Where("org_id = ? AND id = ?", rep.OrgID, rep.MonitorID).Take(&mon).Error; err != nil || len(mon.AlertChannels) == 0 {
		return nil, err
	}
	var evals []monitorEvaluatorRow
	if err := tx.Where("org_id = ? AND monitor_id = ? AND alert_below_ppm IS NOT NULL", rep.OrgID, rep.MonitorID).Find(&evals).Error; err != nil || len(evals) == 0 {
		return nil, err
	}
	rules := make(map[string]alertRule, len(evals))
	for _, ev := range evals {
		rules[ev.Name] = alertRule{below: *ev.AlertBelowPPM, label: ev.DisplayName}
	}
	return runAlerts(rep, mon, to.agent, to.orgName, rules), nil
}

// queue queues the alerts in tx, so they go out only if the report's transaction commits.
func (a monitorAlerts) queue(ctx context.Context, tx *gorm.DB, alerts []notifyv1.Notification) error {
	if len(alerts) == 0 {
		return nil
	}
	notifier, ok := a.notify()
	if !ok {
		return nil
	}
	for _, n := range alerts {
		if err := notifier.Notify(ctx, tx, n); err != nil {
			return err
		}
	}
	return nil
}

// alertRule is an evaluator's alert rule in millionths, and the evaluator's display name for the message.
type alertRule struct {
	below int
	label string
}

// runAlerts are one alert for a failed run, none when its monitor's stop failed it, else one for each evaluator whose
// mean is under its rule. rules are by the evaluator's name in the monitor. Each ID is made from the monitor and the
// run, so a report sent again sends nothing new, and a run ID reused for another monitor can't stand in for its alerts.
func runAlerts(rep lastRunRow, mon monitorRow, agent modkit.Agent, orgName string, rules map[string]alertRule) []notifyv1.Notification {
	idOf := "monitor-run:" + mon.ID + ":" + rep.RunID + ":"
	alert := func(kind, id string, data map[string]any, lines ...string) notifyv1.Notification {
		data["displayName"] = plainText(mon.DisplayName)
		data["monitor"] = mon.Name
		data["runId"] = rep.RunID
		data["traceStart"] = rep.TraceStart.UTC().Format(time.RFC3339)
		data["traceEnd"] = rep.TraceEnd.UTC().Format(time.RFC3339)
		data["completedAt"] = rep.CompletedAt.UTC().Format(time.RFC3339)
		lines = append([]string{"Monitor: " + plainText(mon.DisplayName)}, lines...)
		lines = append(lines, "Traces: "+timeWindow(rep.TraceStart, rep.TraceEnd), "Run ended: "+rep.CompletedAt.UTC().Format(alertTime)+" UTC")
		data["message"] = strings.Join(lines, "\n")
		return notifyv1.Notification{
			OrgID: rep.OrgID, OrgName: orgName, Channels: mon.AlertChannels, Type: kind, ID: id,
			Project: agent.ProjectName, Agent: agent.Name, Subject: mon.Name, Data: data,
		}
	}
	if rep.State == obsproto.RunFailed {
		if stoppedRun(rep) {
			return nil
		}
		errText, line := "", "The evaluation run failed."
		if rep.Error != nil && *rep.Error != "" {
			text := []rune(oneLine(*rep.Error))
			errText = plainText(string(text[:min(len(text), maxAlertError)]))
			line = "Error: " + errText
		}
		return []notifyv1.Notification{alert(EventRunFailed, idOf+"failed", map[string]any{"error": errText}, line)}
	}
	var out []notifyv1.Notification
	for _, t := range rep.Totals {
		rule, ok := rules[t.Evaluator]
		if !ok || t.Mean == nil {
			continue
		}
		below := rule.below
		// Compared in millionths, as the rule is kept, so a mean that is the rule but for rounding is not under it.
		mean := int(math.Round(*t.Mean * 1e6))
		if mean >= below {
			continue
		}
		scored := max(0, t.Total-t.Skipped-t.Failed)
		// The name is hashed, so the ID is short and shows no name.
		sum := sha256.Sum256([]byte(t.Evaluator))
		out = append(out, alert(EventScoreBreached, idOf+hex.EncodeToString(sum[:8]), map[string]any{
			"evaluator": plainText(rule.label), "level": t.Level, "mean": *t.Mean, "alertBelow": float64(below) / 1e6,
			"total": t.Total, "scored": scored, "skipped": t.Skipped, "failed": t.Failed,
		},
			"Evaluator: "+plainText(rule.label),
			fmt.Sprintf("Mean: %s, under the alert rule of %s", percentDown(mean), percentOf(below)),
			"Scored: "+scoredLine(t, scored),
		))
	}
	return out
}

// stoppedRun is a run failed by its monitor's stop or with an older run that found no runner; neither raises an alert.
func stoppedRun(rep lastRunRow) bool {
	if rep.Error == nil {
		return false
	}
	switch *rep.Error {
	case obsproto.RunErrorStoppedBeforeStart, obsproto.RunErrorStoppedWhileRunning, obsproto.RunErrorOlderNotStarted:
		return true
	}
	return false
}

// percentDown is millionths as a percent cut to two decimals, so a mean under a rule never reads as the rule.
func percentDown(ppm int) string {
	return strconv.FormatFloat(float64(ppm/100)/100, 'f', -1, 64) + "%"
}

// percentOf is millionths as a percent.
func percentOf(ppm int) string {
	return strconv.FormatFloat(float64(ppm)/1e4, 'f', -1, 64) + "%"
}

// scoredLine says how many of the traces or spans an evaluator was given it scored.
func scoredLine(t obsproto.RunTotal, scored int) string {
	unit := "spans"
	if t.Level == "trace" {
		unit = "traces"
	}
	line := fmt.Sprintf("%d of %d %s", scored, t.Total, unit)
	var notes []string
	if t.Skipped > 0 {
		notes = append(notes, fmt.Sprintf("%d skipped", t.Skipped))
	}
	if t.Failed > 0 {
		notes = append(notes, fmt.Sprintf("%d failed", t.Failed))
	}
	if len(notes) > 0 {
		line += " (" + strings.Join(notes, ", ") + ")"
	}
	return line
}

// timeWindow is a run's window in UTC, its date once when both ends are on one day.
func timeWindow(start, end time.Time) string {
	start, end = start.UTC(), end.UTC()
	if start.Format(time.DateOnly) == end.Format(time.DateOnly) {
		return start.Format(alertTime) + " to " + end.Format("15:04") + " UTC"
	}
	return start.Format(alertTime) + " to " + end.Format(alertTime) + " UTC"
}

// oneLine is s with control and format characters as spaces, so each value stays on its line of the message.
func oneLine(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029' {
			return ' '
		}
		return r
	}, s)
}

// chatMarkup turns what chat apps read as a link or a mention into plain text: Slack's <...> (escaped as Slack
// escapes), a Markdown link [text](url) (split), and an @ mention (a zero-width space after the @).
var chatMarkup = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "](", "] (", "@", "@\u200b")

// plainText is s on one line, with no link or mention a chat app would act on: for names and run errors, which any
// monitor editor or the plane writes.
func plainText(s string) string {
	return chatMarkup.Replace(oneLine(s))
}

// checkAlertChannels checks a monitor's notification channels, given by handle, and returns them trimmed. Each must be
// one of the organization's channels and available to the project.
func (e evaluation) checkAlertChannels(ctx context.Context, orgID, project string, handles []string) ([]string, error) {
	if len(handles) > maxAlertChannels {
		return nil, badRequest(fmt.Sprintf("alertChannels: a monitor can have at most %d notification channels", maxAlertChannels))
	}
	out := make([]string, 0, len(handles))
	for i, raw := range handles {
		handle := strings.TrimSpace(raw)
		switch {
		case !lengthOK(handle, 1, 63):
			return nil, badRequest(fmt.Sprintf("alertChannels[%d]: a channel handle must have 1 to 63 characters", i))
		case slices.Contains(out, handle):
			return nil, badRequest(fmt.Sprintf("alertChannels[%d]: %q is named twice", i, handle))
		}
		out = append(out, handle)
	}
	if len(out) == 0 || e.notify == nil {
		return out, nil
	}
	notifier, ok := e.notify()
	if !ok {
		return out, nil
	}
	unusable, err := notifier.Unusable(ctx, orgID, project, out)
	if err != nil {
		return nil, fmt.Errorf("checking the notification channels: %w", err)
	}
	if len(unusable) > 0 {
		// One message for a missing channel and one not available, so neither tells the other apart.
		handle := unusable[0].Handle
		return nil, badRequest(fmt.Sprintf("alertChannels[%d]: no notification channel %q is available to project %s", slices.Index(out, handle), handle, project))
	}
	return out, nil
}

// checkAlertRules refuses an alert rule on a monitor with no notification channel to send it to.
func checkAlertRules(evals []MonitorEvaluator, channels []string) error {
	if len(channels) > 0 {
		return nil
	}
	for i, ev := range evals {
		if ev.AlertBelow != nil {
			return badRequest(fmt.Sprintf("evaluators[%d]: alertBelow needs at least one notification channel in alertChannels", i))
		}
	}
	return nil
}

// alertRules are the audit's view of a monitor's alert rules: each evaluator with one, and its value.
func alertRules(evals []MonitorEvaluator) []string {
	out := []string{}
	for _, ev := range evals {
		if ev.AlertBelow != nil {
			out = append(out, ev.Name+" below "+strconv.FormatFloat(*ev.AlertBelow, 'f', -1, 64))
		}
	}
	return out
}

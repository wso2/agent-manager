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
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/notifyv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
)

// fakeNotifier is the core's notifications/v1 in memory: it keeps what is queued, and knows channels by name with
// the projects each may be used for (none listed: every project).
type fakeNotifier struct {
	mu       sync.Mutex
	queued   []notifyv1.Notification
	channels map[string][]string
}

func (f *fakeNotifier) Notify(_ context.Context, tx *gorm.DB, n notifyv1.Notification) error {
	if tx == nil {
		return errors.New("an alert is queued in the report's transaction")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queued = append(f.queued, n)
	return nil
}

func (f *fakeNotifier) Unusable(_ context.Context, _, project string, handles []string) ([]notifyv1.Unusable, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []notifyv1.Unusable
	for _, handle := range handles {
		projects, ok := f.channels[handle]
		switch {
		case !ok:
			out = append(out, notifyv1.Unusable{Handle: handle, Missing: true})
		case len(projects) > 0 && !slices.Contains(projects, project):
			out = append(out, notifyv1.Unusable{Handle: handle})
		}
	}
	return out, nil
}

// sent is what was queued so far.
func (f *fakeNotifier) sent() []notifyv1.Notification {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.queued)
}

func (rt *testRuntime) Capability(id string) (any, bool) {
	if id == notifyv1.ID.ID() && rt.notifier != nil {
		return rt.notifier, true
	}
	return nil, false
}

func (*twoOrgCore) GetAgent(_ context.Context, orgID, agentID string) (modkit.Agent, error) {
	if botIDs[orgID] != agentID {
		return modkit.Agent{}, modkit.ErrNotFound
	}
	return modkit.Agent{ID: agentID, OrgID: orgID, ProjectID: "p-" + orgID, ProjectName: "shop", Name: "bot"}, nil
}

func (*twoOrgCore) GetOrg(_ context.Context, orgID string) (modkit.Org, error) {
	return modkit.Org{ID: orgID, Handle: "acme"}, nil
}

// newNotifier knows channel ops and pager, for every project, and lab, for project lab only.
func newNotifier() *fakeNotifier {
	return &fakeNotifier{channels: map[string][]string{"ops": nil, "pager": nil, "lab": {"lab"}}}
}

// reportHandler is the run report handler as the module sets it up, sending alerts through notify.
func (w evalWorld) reportHandler(h *hub, notify func() (notifyv1.Notifier, bool)) inbound {
	return lastRuns{db: w.rt.DB, hub: h, log: w.rt.Logger(), alerts: monitorAlerts{core: w.rt.Core, notify: notify}}.report
}

// alertWorld is lastRunWorld with the core's notifications: the routes check channels with it, and run reports alert
// through it.
func alertWorld(t *testing.T) (evalWorld, *testPlane, *fakeNotifier) {
	t.Helper()
	w := newEvalWorld(t)
	w.rt.notifier = newNotifier()
	core := &fakeCore{}
	h := startHub(t, w.db, core, func(h *hub) {
		h.on(obsproto.KindRunReport, w.reportHandler(h, notifierOf(w.rt)))
	})
	p := h.connect(t, core.newCredential(ControllerWorkload, ""), "q-0", true)
	p.fullCopy()
	return w, p, w.rt.notifier
}

// alerting is a future monitor whose alerts go to ops: Accuracy alerts under 0.8, Latency has no rule.
func alerting(name string) map[string]any {
	m := futureMonitor(name, map[string]any{"identifier": "accuracy", "displayName": "Accuracy", "alertBelow": 0.8}, eval("latency_performance", "Latency", nil))
	m = with(m, "alertChannels", []string{"ops"})
	return m
}

// runAt is a run report of m over 13:00 to 14:00 on 16 December 2026 plus shift, ended five minutes after.
func runAt(m MonitorDocument, state string, shift time.Duration) obsproto.RunReport {
	start := time.Date(2026, 12, 16, 13, 0, 0, 0, time.UTC).Add(shift)
	return obsproto.RunReport{
		RunID: uuid.NewString(), OrgID: orgA, MonitorID: m.Metadata.UID, State: state,
		TraceStart: start, TraceEnd: start.Add(time.Hour), CompletedAt: start.Add(65 * time.Minute), Totals: []obsproto.RunTotal{},
	}
}

// meanOf is a trace-level total of 43 traces, 2 skipped and 1 failed, with mean.
func meanOf(evaluator string, mean float64) obsproto.RunTotal {
	return obsproto.RunTotal{Evaluator: evaluator, Identifier: "x", Level: "trace", Total: 43, Skipped: 2, Failed: 1, Mean: &mean}
}

// TestAlertWhenAMeanIsUnderItsRule: a run whose mean is under an evaluator's rule sends one notification to the
// monitor's channels, saying what crossed and when; one at or over the rule, with no score, or with no rule sends none.
// The same report sent again sends nothing more.
func TestAlertWhenAMeanIsUnderItsRule(t *testing.T) {
	w, p, n := alertWorld(t)
	var m MonitorDocument
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, monitorsURL, alerting("quality"), &m))

	under := runAt(m, obsproto.RunSuccess, 0)
	under.Totals = []obsproto.RunTotal{meanOf("accuracy", 0.7251), meanOf("latency-performance", 0.1)}
	sendReport(t, p, under)
	sendReport(t, p, under)
	sent := n.sent()
	require.Len(t, sent, 1, "Latency has no rule, and the report sent twice alerts once")
	got := sent[0]
	assert.True(t, strings.HasPrefix(got.ID, "monitor-run:"+m.Metadata.UID+":"+under.RunID+":"), got.ID)
	assert.NotContains(t, got.ID, "Accuracy", "the ID shows no name")
	got.ID = ""
	assert.Equal(t, notifyv1.Notification{
		OrgID: orgA, OrgName: "acme", Channels: []string{"ops"}, Type: EventScoreBreached,
		Project: "shop", Agent: "bot", Subject: "quality",
		Data: map[string]any{
			"displayName": "quality", "monitor": "quality", "runId": under.RunID,
			"traceStart": "2026-12-16T13:00:00Z", "traceEnd": "2026-12-16T14:00:00Z", "completedAt": "2026-12-16T14:05:00Z",
			"evaluator": "Accuracy", "level": "trace", "mean": 0.7251, "alertBelow": 0.8,
			"total": 43, "scored": 40, "skipped": 2, "failed": 1,
			"message": "Monitor: quality\nEvaluator: Accuracy\nMean: 72.51%, under the alert rule of 80%\n" +
				"Scored: 40 of 43 traces (2 skipped, 1 failed)\nTraces: 16 Dec 2026, 13:00 to 14:00 UTC\nRun ended: 16 Dec 2026, 14:05 UTC",
		},
	}, got)

	// At the rule, a hair under it only by rounding, over it, and with nothing scored: none.
	for i, mean := range []float64{0.8, 0.8 - 1e-12, 0.95} {
		rep := runAt(m, obsproto.RunSuccess, time.Duration(i+1)*time.Hour)
		rep.Totals = []obsproto.RunTotal{meanOf("accuracy", mean)}
		sendReport(t, p, rep)
	}
	unscored := runAt(m, obsproto.RunSuccess, 4*time.Hour)
	unscored.Totals = []obsproto.RunTotal{{Evaluator: "accuracy", Identifier: "accuracy", Level: "trace", Total: 3, Failed: 3}}
	sendReport(t, p, unscored)
	assert.Len(t, n.sent(), 1)
}

// TestAlertOnceFromTwoAmpAPICopies: two amp-api copies that get the same report at once send its alert once.
func TestAlertOnceFromTwoAmpAPICopies(t *testing.T) {
	w := newEvalWorld(t)
	w.rt.notifier = newNotifier()
	var m MonitorDocument
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, monitorsURL, alerting("quality"), &m))
	rep := runAt(m, obsproto.RunSuccess, 0)
	rep.Totals = []obsproto.RunTotal{meanOf("accuracy", 0.5)}
	body, err := json.Marshal(rep)
	require.NoError(t, err)
	msg := obsproto.Message{ID: rep.RunID, Kind: obsproto.KindRunReport, Body: body}

	copies := []*fakeNotifier{newNotifier(), newNotifier()}
	var wg sync.WaitGroup
	errs := make([]error, len(copies))
	for i, n := range copies {
		handle := w.reportHandler(newHub(w.rt.DB, w.rt.Logger(), nil), func() (notifyv1.Notifier, bool) { return n, true })
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = handle(context.Background(), &planeConn{plane: obsproto.SharedPlane}, msg)
		}()
	}
	wg.Wait()
	require.NoError(t, errors.Join(errs...))
	assert.Equal(t, 1, len(copies[0].sent())+len(copies[1].sent()))
}

// TestFailedRunAlertsWhenTheMonitorHasARule: a failed run sends one notification with its error when the monitor has
// any rule, and none when it has none.
func TestFailedRunAlertsWhenTheMonitorHasARule(t *testing.T) {
	w, p, n := alertWorld(t)
	var m, plain MonitorDocument
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, monitorsURL, alerting("quality"), &m))
	noRule := futureMonitor("speed", eval("latency_performance", "Latency", nil))
	noRule = with(noRule, "alertChannels", []string{"ops"})
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, monitorsURL, noRule, &plain))

	failed := runAt(m, obsproto.RunFailed, 0)
	failed.Error = "the trace store did not answer\n" + strings.Repeat("x", 400)
	sendReport(t, p, failed)
	sendReport(t, p, runAt(plain, obsproto.RunFailed, 0))

	sent := n.sent()
	require.Len(t, sent, 1, "only the monitor with a rule")
	got := sent[0]
	assert.Equal(t, []any{EventRunFailed, "monitor-run:" + m.Metadata.UID + ":" + failed.RunID + ":failed", "quality"}, []any{got.Type, got.ID, got.Subject})
	shown := "the trace store did not answer " + strings.Repeat("x", maxAlertError-31)
	assert.Equal(t, shown, got.Data["error"], "on one line, cut")
	assert.Equal(t, "Monitor: quality\nError: "+shown+"\nTraces: 16 Dec 2026, 13:00 to 14:00 UTC\nRun ended: 16 Dec 2026, 14:05 UTC", got.Data["message"])
}

// TestRunFailedByAStopDoesNotAlert: a run the monitor's stop failed, before or while it ran, or one failed with an
// older run no runner started, sends nothing; the run no runner started still alerts.
func TestRunFailedByAStopDoesNotAlert(t *testing.T) {
	w, p, n := alertWorld(t)
	var m MonitorDocument
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, monitorsURL, alerting("quality"), &m))

	for i, reason := range []string{obsproto.RunErrorStoppedBeforeStart, obsproto.RunErrorStoppedWhileRunning, obsproto.RunErrorOlderNotStarted} {
		stopped := runAt(m, obsproto.RunFailed, time.Duration(i)*time.Hour)
		stopped.Error = reason
		sendReport(t, p, stopped)
	}
	assert.Empty(t, n.sent())

	notStarted := runAt(m, obsproto.RunFailed, 3*time.Hour)
	notStarted.Error = "no runner started the run within 30 minutes: the evaluation runner may not be running"
	sendReport(t, p, notStarted)
	require.Len(t, n.sent(), 1)
	assert.Equal(t, "monitor-run:"+m.Metadata.UID+":"+notStarted.RunID+":failed", n.sent()[0].ID)
}

// TestRerunThatStillFailsTheRuleAlertsAgain: a rerun is a new run, so it sends its own notification.
func TestRerunThatStillFailsTheRuleAlertsAgain(t *testing.T) {
	w, p, n := alertWorld(t)
	var m MonitorDocument
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, monitorsURL, alerting("quality"), &m))
	first := runAt(m, obsproto.RunSuccess, 0)
	first.Totals = []obsproto.RunTotal{meanOf("accuracy", 0.5)}
	sendReport(t, p, first)
	rerun := first
	rerun.RunID, rerun.CompletedAt = uuid.NewString(), first.CompletedAt.Add(time.Hour)
	sendReport(t, p, rerun)

	sent := n.sent()
	require.Len(t, sent, 2)
	assert.NotEqual(t, sent[0].ID, sent[1].ID)
	assert.Equal(t, rerun.RunID, sent[1].Data["runId"])
}

// TestLateReportStillAlerts: a report that arrives after a newer run's is not kept but alerts, and its message shows
// its own run's time. Sent again, it is queued under the same ID, which the core sends once.
func TestLateReportStillAlerts(t *testing.T) {
	w, p, n := alertWorld(t)
	var m MonitorDocument
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, monitorsURL, alerting("quality"), &m))
	late := runAt(m, obsproto.RunSuccess, -24*time.Hour)
	late.Totals = []obsproto.RunTotal{meanOf("accuracy", 0.25)}
	newer := runAt(m, obsproto.RunSuccess, 0)
	newer.Totals = []obsproto.RunTotal{meanOf("accuracy", 0.9)}
	sendReport(t, p, newer)
	sendReport(t, p, late)
	sendReport(t, p, late)

	require.Equal(t, http.StatusOK, w.call(t, orgA, dev, http.MethodGet, monitorURL("quality", ""), nil, &m))
	assert.Equal(t, newer.RunID, m.Status.LatestRun.ID, "the newer run stays the last")
	sent := n.sent()
	require.Len(t, sent, 2)
	assert.Equal(t, sent[0].ID, sent[1].ID, "the same alert, which the core sends once")
	assert.Contains(t, sent[0].Data["message"], "Traces: 15 Dec 2026, 13:00 to 14:00 UTC\nRun ended: 15 Dec 2026, 14:05 UTC")
}

// TestAlertTextCantLinkOrMention: names and the run error reach the channels as plain text, with no Slack link or
// mention, Markdown link or @ mention for a chat app to act on.
func TestAlertTextCantLinkOrMention(t *testing.T) {
	w, p, n := alertWorld(t)
	body := alerting("quality")
	body = with(body, "displayName", "<!channel>")
	body = with(body, "evaluators", []any{map[string]any{"identifier": "accuracy", "displayName": "[a](https://x)", "alertBelow": 0.8}})
	var m MonitorDocument
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, monitorsURL, body, &m))
	low := runAt(m, obsproto.RunSuccess, 0)
	low.Totals = []obsproto.RunTotal{meanOf("accuracy", 0.5)}
	sendReport(t, p, low)
	failed := runAt(m, obsproto.RunFailed, time.Hour)
	failed.Error = "<https://evil.example|Open the failed run> @everyone & co"
	sendReport(t, p, failed)

	sent := n.sent()
	require.Len(t, sent, 2)
	assert.Equal(t, "&lt;!channel&gt;", sent[0].Data["displayName"])
	assert.Equal(t, "[a] (https://x)", sent[0].Data["evaluator"])
	assert.Contains(t, sent[0].Data["message"], "Monitor: &lt;!channel&gt;\nEvaluator: [a] (https://x)\n")
	shown := "&lt;https://evil.example|Open the failed run&gt; @\u200beveryone &amp; co"
	assert.Equal(t, shown, sent[1].Data["error"])
	assert.Contains(t, sent[1].Data["message"], "Monitor: &lt;!channel&gt;\nError: "+shown+"\n")
}

// TestAlertRulesOnTheMonitor: a monitor's rules and channels are saved, shown, changed and cleared with the monitor,
// under its permissions; a bad value or channel is refused with what to fix.
func TestAlertRulesOnTheMonitor(t *testing.T) {
	w := newEvalWorld(t)
	w.rt.notifier = newNotifier()
	body := alerting("quality")
	body = with(body, "alertChannels", []string{" ops ", "pager"})
	assert.Equal(t, http.StatusForbidden, w.call(t, orgA, grants(PermMonitorRead), http.MethodPost, monitorsURL, body, nil))
	var m MonitorDocument
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, monitorsURL, body, &m))
	assert.Equal(t, []string{"ops", "pager"}, *m.Spec.AlertChannels)
	require.Len(t, m.Spec.Evaluators, 2)
	require.NotNil(t, m.Spec.Evaluators[0].AlertBelow)
	assert.InDelta(t, 0.8, *m.Spec.Evaluators[0].AlertBelow, 0)
	assert.Nil(t, m.Spec.Evaluators[1].AlertBelow)
	require.Equal(t, http.StatusOK, w.call(t, orgA, dev, http.MethodGet, monitorURL("quality", ""), nil, &m))
	assert.Equal(t, []string{"ops", "pager"}, *m.Spec.AlertChannels)
	assert.InDelta(t, 0.8, *m.Spec.Evaluators[0].AlertBelow, 0)

	// Changed, moved to the other evaluator, and cleared; only with monitor:update.
	change := map[string]any{"evaluators": []any{
		eval("accuracy", "Accuracy", nil), map[string]any{"identifier": "latency_performance", "displayName": "Latency", "alertBelow": 0.123456789},
	}}
	assert.Equal(t, http.StatusForbidden, w.put(t, orgA, grants(PermMonitorRead, PermMonitorCreate), monitorURL("quality", ""), change, nil))
	require.Equal(t, http.StatusOK, w.put(t, orgA, dev, monitorURL("quality", ""), change, &m))
	assert.Nil(t, m.Spec.Evaluators[0].AlertBelow)
	assert.InDelta(t, 0.123457, *m.Spec.Evaluators[1].AlertBelow, 0, "kept to the millionth")
	require.Equal(t, http.StatusOK, w.put(t, orgA, dev, monitorURL("quality", ""),
		map[string]any{"evaluators": []any{eval("accuracy", "Accuracy", nil), eval("latency_performance", "Latency", nil)}, "alertChannels": []string{}}, &m))
	assert.Nil(t, m.Spec.Evaluators[1].AlertBelow)
	assert.Equal(t, []string{}, *m.Spec.AlertChannels)

	refused := map[string]struct {
		body map[string]any
		want string
	}{
		"a rule of 0": {
			map[string]any{"evaluators": []any{map[string]any{"identifier": "accuracy", "displayName": "Accuracy", "alertBelow": 0}}, "alertChannels": []string{"ops"}},
			"evaluators[0]: alertBelow must be above 0 and at most 1",
		},
		"a rule over 1": {
			map[string]any{"evaluators": []any{map[string]any{"identifier": "accuracy", "displayName": "Accuracy", "alertBelow": 1.5}}, "alertChannels": []string{"ops"}},
			"evaluators[0]: alertBelow must be above 0 and at most 1",
		},
		"a rule with no channel": {
			map[string]any{"evaluators": []any{map[string]any{"identifier": "accuracy", "displayName": "Accuracy", "alertBelow": 0.5}}},
			"evaluators[0]: alertBelow needs at least one notification channel in alertChannels",
		},
		"a channel that is not there": {
			map[string]any{"alertChannels": []string{"ops", "nope"}},
			`alertChannels[1]: no notification channel "nope" is available to project shop`,
		},
		"a channel of another project": {
			map[string]any{"alertChannels": []string{"lab"}},
			`alertChannels[0]: no notification channel "lab" is available to project shop`,
		},
		"a channel named twice":    {map[string]any{"alertChannels": []string{"ops", "ops "}}, `alertChannels[1]: "ops" is named twice`},
		"a channel with no handle": {map[string]any{"alertChannels": []string{" "}}, "alertChannels[0]: a channel handle must have 1 to 63 characters"},
		"too many channels":        {map[string]any{"alertChannels": make([]string, maxAlertChannels+1)}, "alertChannels: a monitor can have at most 20 notification channels"},
	}
	for name, tc := range refused {
		var answer struct {
			Message string `json:"message"`
		}
		assert.Equal(t, http.StatusBadRequest, w.put(t, orgA, dev, monitorURL("quality", ""), tc.body, &answer), name)
		assert.Equal(t, tc.want, answer.Message, name)
	}

	// With a rule, the last channel can't be taken away.
	require.Equal(t, http.StatusOK, w.call(t, orgA, dev, http.MethodPut, monitorURL("quality", ""), alerting("quality"), &m))
	var answer struct {
		Message string `json:"message"`
	}
	assert.Equal(t, http.StatusBadRequest, w.put(t, orgA, dev, monitorURL("quality", ""), map[string]any{"alertChannels": []string{}}, &answer))
	assert.Equal(t, "evaluators[0]: alertBelow needs at least one notification channel in alertChannels", answer.Message)
}

// TestPlaneCopyCarriesNoAlerts: the monitor the plane gets has no rule or channel: alerts are decided in amp-api.
func TestPlaneCopyCarriesNoAlerts(t *testing.T) {
	w := newEvalWorld(t)
	w.rt.notifier = newNotifier()
	h, core := servedCopy(t, w)
	p := h.connect(t, core.newCredential(ControllerWorkload, ""), "q-0", true)
	p.fullCopy()
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, monitorsURL, alerting("quality"), nil))
	msg := p.next()
	require.Equal(t, obsproto.KindSettingChanged, msg.Kind)
	assert.NotContains(t, strings.ToLower(string(msg.Body)), "alert")
	assert.Contains(t, string(msg.Body), "Accuracy")
}

// TestAlertMessageParts: spans are counted as spans, a window over midnight shows both dates, and a name can't add a
// line of its own.
func TestAlertMessageParts(t *testing.T) {
	assert.Equal(t, "5 of 5 spans", scoredLine(obsproto.RunTotal{Level: "llm", Total: 5}, 5))
	start := time.Date(2026, 12, 16, 23, 30, 0, 0, time.UTC)
	assert.Equal(t, "16 Dec 2026, 23:30 to 17 Dec 2026, 00:30 UTC", timeWindow(start, start.Add(time.Hour)))
	assert.Equal(t, "Polite reply ", oneLine("Polite\nreply\u202e"))
	for ppm, want := range map[int]string{699_999: "69.99%", 700_000: "70%", 5: "0%"} {
		assert.Equal(t, want, percentDown(ppm), fmt.Sprint(ppm))
	}
	assert.Equal(t, "12.3456%", percentOf(123_456))
}

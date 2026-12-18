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
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
)

// servedCopy serves w's settings to planes over a hub, as amp-api does.
func servedCopy(t *testing.T, w evalWorld) (*testHub, *fakeCore) {
	t.Helper()
	core := &fakeCore{}
	h := startHub(t, w.db, core, func(h *hub) {
		c := settingsCopy{db: w.rt.DB, secrets: w.rt.Secrets, hub: h}
		h.addCopy(obsproto.CopySettings, c.full)
		h.completeOnSend(obsproto.KindSettingChanged, c.current)
	})
	return h, core
}

// settingsOf is the settings part of a full copy, its pieces put together.
func settingsOf(t *testing.T, full testCopy) obsproto.Settings {
	t.Helper()
	var s obsproto.Settings
	require.NotEmpty(t, full.pieces[obsproto.CopySettings], "the full copy holds its settings")
	for _, raw := range full.pieces[obsproto.CopySettings] {
		var piece obsproto.Settings
		require.NoError(t, json.Unmarshal(raw, &piece))
		s.Evaluators = append(s.Evaluators, piece.Evaluators...)
		s.Monitors = append(s.Monitors, piece.Monitors...)
		s.Judges = append(s.Judges, piece.Judges...)
		s.JudgesUnread = append(s.JudgesUnread, piece.JudgesUnread...)
		s.Complete = append(s.Complete, piece.Complete...)
	}
	return s
}

// change is the plane's next message, which must be a setting change; it is confirmed.
func change(t *testing.T, p *testPlane) obsproto.SettingChanged {
	t.Helper()
	msg := p.next()
	require.Equal(t, obsproto.KindSettingChanged, msg.Kind)
	require.NotZero(t, msg.Seq)
	var c obsproto.SettingChanged
	require.NoError(t, json.Unmarshal(msg.Body, &c))
	p.confirm(msg.ID)
	return c
}

// TestEachSettingChangeReachesThePlane: a created, changed, started, stopped and deleted setting is each one message
// with the setting as it is, and a refused change is none.
func TestEachSettingChangeReachesThePlane(t *testing.T) {
	w := newEvalWorld(t)
	h, core := servedCopy(t, w)
	p := h.connect(t, core.newCredential(ControllerWorkload, ""), "q-0", true)
	first := settingsOf(t, p.fullCopy())
	assert.Empty(t, first.Evaluators)
	assert.Empty(t, first.Monitors)
	assert.Empty(t, first.Judges)

	var ev EvaluatorDocument
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, "/observability/evaluators", judgeBody("Polite Reply"), &ev))
	c := change(t, p)
	require.NotNil(t, c.Evaluator)
	assert.Equal(t, obsproto.Evaluator{OrgID: orgA, ID: c.ID, Identifier: "polite-reply", Kind: "llm_judge", Level: "trace", Source: judgeSource}, *c.Evaluator)
	assert.False(t, c.Deleted)
	evaluatorID := c.ID

	edited := judgeBody("Polite Reply")
	edited = with(edited, "source", judgeSource+" Be strict.")
	require.Equal(t, http.StatusOK, w.call(t, orgA, admin, http.MethodPut, "/observability/evaluators/polite-reply", edited, nil))
	c = change(t, p)
	assert.Equal(t, evaluatorID, c.ID)
	assert.Equal(t, judgeSource+" Be strict.", c.Evaluator.Source)

	assert.Equal(t, http.StatusConflict, w.call(t, orgA, admin, http.MethodPost, "/observability/evaluators", judgeBody("Polite Reply"), nil))

	var m MonitorDocument
	body := futureMonitor("quality", eval("accuracy", "Accuracy", nil), eval("polite-reply", "Polite", map[string]any{"temperature": 0.5}))
	require.Equal(t, http.StatusCreated, w.call(t, orgA, dev, http.MethodPost, monitorsURL, body, &m))
	c = change(t, p)
	require.NotNil(t, c.Monitor)
	interval := 60
	evals := c.Monitor.Evaluators
	c.Monitor.Evaluators = nil
	assert.Equal(t, obsproto.Monitor{
		OrgID: orgA, ID: m.Metadata.UID, ProjectID: c.Monitor.ProjectID, AgentID: agent1, Name: "quality", Kind: "future",
		IntervalMinutes: &interval, SamplingPPM: 1_000_000, Started: true,
	}, *c.Monitor)
	require.Len(t, evals, 2, "its evaluators in order, with their settings")
	assert.Equal(t, []string{"accuracy", "Accuracy", "polite-reply", "Polite"}, []string{evals[0].Identifier, evals[0].DisplayName, evals[1].Identifier, evals[1].DisplayName})
	assert.Equal(t, 0.5, evals[1].Config["temperature"])
	assert.NotEmpty(t, c.Monitor.ProjectID)
	assert.Equal(t, http.StatusConflict, w.call(t, orgA, dev, http.MethodPost, monitorsURL, body, nil))

	require.Equal(t, http.StatusOK, w.put(t, orgA, dev, monitorURL("quality", ""),
		map[string]any{"intervalMinutes": 15, "samplingRate": 0.25, "evaluators": []any{eval("accuracy", "Accuracy", nil)}}, nil))
	c = change(t, p)
	assert.Equal(t, 15, *c.Monitor.IntervalMinutes)
	assert.Equal(t, 250_000, c.Monitor.SamplingPPM)
	assert.Len(t, c.Monitor.Evaluators, 1)

	require.Equal(t, http.StatusOK, w.call(t, orgA, dev, http.MethodPost, monitorURL("quality", "/stop"), nil, nil))
	assert.False(t, change(t, p).Monitor.Started)
	assert.Equal(t, http.StatusConflict, w.call(t, orgA, dev, http.MethodPost, monitorURL("quality", "/stop"), nil, nil))
	require.Equal(t, http.StatusOK, w.call(t, orgA, dev, http.MethodPost, monitorURL("quality", "/start"), nil, nil))
	assert.True(t, change(t, p).Monitor.Started)

	require.Equal(t, http.StatusNoContent, w.call(t, orgA, dev, http.MethodDelete, monitorURL("quality", ""), nil, nil))
	c = change(t, p)
	assert.Equal(t, obsproto.SettingChanged{OrgID: orgA, Setting: obsproto.SettingMonitor, ID: m.Metadata.UID, Deleted: true}, c)

	require.Equal(t, http.StatusNoContent, w.call(t, orgA, admin, http.MethodDelete, "/observability/evaluators/polite-reply", nil, nil))
	c = change(t, p)
	assert.Equal(t, obsproto.SettingChanged{OrgID: orgA, Setting: obsproto.SettingEvaluator, ID: evaluatorID, Deleted: true}, c)
	p.quiet("each change is one message, a refused one none")
}

// TestJudgeKeyIsReadOnlyWhenItIsSent: the judge key reaches the plane in the change and in the full copy, and is
// never in the waiting-message table or in a log line.
func TestJudgeKeyIsReadOnlyWhenItIsSent(t *testing.T) {
	w := newEvalWorld(t)
	h, core := servedCopy(t, w)
	credential := core.newCredential(ControllerWorkload, "")
	judge := grants(PermJudgeManage)
	require.Equal(t, http.StatusOK, w.call(t, orgA, judge, http.MethodPut, "/observability/judge-connection", judgeBodyWithKey(judgeKey), nil))
	require.Equal(t, http.StatusOK, w.call(t, orgB, judge, http.MethodPut, "/observability/judge-connection",
		judgeDoc(map[string]any{"baseUrl": "http://fake-llm:8080", "model": "small"}), nil))

	var rows []planeMessage
	require.NoError(t, w.db.Order("seq").Find(&rows).Error)
	require.Len(t, rows, 2)
	for _, row := range rows {
		assert.Equal(t, obsproto.KindSettingChanged, row.Kind)
		assert.NotContains(t, row.Body, judgeKey)
		assert.NotContains(t, row.Body, "llm.example.com", "the message names the setting, and holds none of it")
	}

	p := h.connect(t, credential, "q-0", true)
	full := settingsOf(t, p.fullCopy())
	assert.Equal(t, []obsproto.JudgeConnection{
		{OrgID: orgA, BaseURL: "https://llm.example.com/v1", Model: "gpt-4o-mini", APIKeyHeader: "api-key", APIKey: judgeKey},
		{OrgID: orgB, BaseURL: "http://fake-llm:8080", Model: "small", APIKeyHeader: "api-key"},
	}, full.Judges)
	c := change(t, p)
	assert.Equal(t, obsproto.SettingJudge, c.Setting)
	require.NotNil(t, c.Judge)
	assert.Equal(t, judgeKey, c.Judge.APIKey)
	assert.Empty(t, change(t, p).Judge.APIKey)

	for name, text := range map[string]string{"the hub's log": h.logs.String(), "the routes' log": w.logs.String()} {
		assert.NotContains(t, text, judgeKey, name)
	}
}

// TestUnreadableJudgeKeyFailsAlone: while the secret store can't give one organization's judge key, the plane still
// connects and gets every other setting. That organization's judge connection is sent as unread, in the full copy and
// in a change, the messages after the change go on, and each failure is logged once, without a key.
func TestUnreadableJudgeKeyFailsAlone(t *testing.T) {
	w := newEvalWorld(t)
	h, core := servedCopy(t, w)
	judge := grants(PermJudgeManage)
	require.Equal(t, http.StatusOK, w.call(t, orgA, judge, http.MethodPut, "/observability/judge-connection", judgeBodyWithKey(judgeKey), nil))
	require.Equal(t, http.StatusOK, w.call(t, orgB, judge, http.MethodPut, "/observability/judge-connection", judgeBodyWithKey(judgeKey+"-b"), nil))
	unreadable := func(orgID string) {
		w.secrets.mu.Lock()
		w.secrets.unreadable = orgID
		w.secrets.mu.Unlock()
	}
	unreadable(orgA)
	// judgeChanged queues orgA's judge change in a transaction, as every caller does.
	judgeChanged := func() {
		require.NoError(t, w.db.Transaction(func(tx *gorm.DB) error {
			return w.copy.changed(t.Context(), tx, orgA, obsproto.SettingJudge, "")
		}))
	}

	p := h.connect(t, core.newCredential(ControllerWorkload, ""), "q-0", true)
	full := settingsOf(t, p.fullCopy())
	assert.Equal(t, []string{orgA}, full.JudgesUnread, "the plane keeps the judge connection it holds")
	assert.Equal(t, []obsproto.JudgeConnection{{OrgID: orgB, BaseURL: "https://llm.example.com/v1", Model: "gpt-4o-mini", APIKeyHeader: "api-key", APIKey: judgeKey + "-b"}}, full.Judges)
	assert.ElementsMatch(t, []string{orgA, orgB}, full.Complete)
	unread := obsproto.SettingChanged{OrgID: orgA, Setting: obsproto.SettingJudge, Unread: true}
	assert.Equal(t, unread, change(t, p))
	assert.Equal(t, judgeKey+"-b", change(t, p).Judge.APIKey, "another organization's change goes on")

	judgeChanged()
	next := queued(t, h, 1)
	assert.Equal(t, unread, change(t, p))
	assert.Equal(t, next[0], p.next().ID, "a message after the unread change is not held back")
	p.confirm(next[0])
	p.quiet("the unread change is sent once")
	assert.Equal(t, 3, strings.Count(h.logs.String(), "an organization's judge key could not be read"), "one line for the copy and one for each change")
	assert.NotContains(t, h.logs.String(), "completing a message failed")
	assert.NotContains(t, h.logs.String(), judgeKey)

	unreadable("")
	judgeChanged()
	h.nudge()
	assert.Equal(t, judgeKey, change(t, p).Judge.APIKey, "readable again, the next change brings the key")
}

// TestFullCopyLargerThanOnePiece: settings too large for one message reach the plane in several pieces, each small,
// and an organization is named complete only in the piece that ends its settings.
func TestFullCopyLargerThanOnePiece(t *testing.T) {
	w := newEvalWorld(t)
	h, core := servedCopy(t, w)
	source := judgeSource + strings.Repeat(" Be strict.", (maxEvaluatorSource-len(judgeSource))/len(" Be strict."))
	const many = 40
	for i := range many {
		large := judgeBody(fmt.Sprintf("Polite %02d", i))
		large["spec"].(map[string]any)["source"] = source
		require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, "/observability/evaluators", large, nil))
	}
	require.Equal(t, http.StatusCreated, w.call(t, orgB, admin, http.MethodPost, "/observability/evaluators", judgeBody("Kind Reply"), nil))
	require.Greater(t, many*len(source), 2*copyPieceBytes, "the settings fill more than two pieces")

	p := h.connect(t, core.newCredential(ControllerWorkload, ""), "q-0", true)
	copied := p.fullCopy()
	pieces := copied.pieces[obsproto.CopySettings]
	require.Greater(t, len(pieces), 2)
	held := 0
	for i, raw := range pieces {
		assert.Less(t, len(raw), copyPieceBytes+4096, "piece %d", i)
		var piece obsproto.Settings
		require.NoError(t, json.Unmarshal(raw, &piece))
		held += len(piece.Evaluators)
		if i < len(pieces)-1 {
			assert.Empty(t, piece.Complete, "piece %d holds a part of the organization's settings", i)
		} else {
			assert.Equal(t, []string{orgA, orgB}, piece.Complete)
		}
	}
	assert.Equal(t, many+1, held, "every evaluator arrives once")
	for i := 0; i < many+1; i++ {
		assert.Equal(t, obsproto.KindSettingChanged, p.next().Kind, "the changes follow the copy")
	}
}

// TestJudgeConnectionsFillPiecesLikeTheOtherSettings: organizations that have only a judge connection, too many for
// one piece, arrive in pieces of about copyPieceBytes, each judge connection in the piece that completes its organization.
func TestJudgeConnectionsFillPiecesLikeTheOtherSettings(t *testing.T) {
	w := newEvalWorld(t)
	h, core := servedCopy(t, w)
	const orgs = 1000
	rows := make([]judgeConnectionRow, orgs)
	for i := range rows {
		rows[i] = judgeConnectionRow{
			OrgID: uuid.NewString(), BaseURL: "https://judge.example/" + strings.Repeat("v", maxJudgeURL-22), Model: strings.Repeat("m", maxJudgeModel),
			UpdatedBy: "admin", UpdatedAt: time.Now().UTC(),
		}
	}
	require.NoError(t, w.db.CreateInBatches(&rows, 100).Error)

	pieces := h.connect(t, core.newCredential(ControllerWorkload, ""), "q-0", true).fullCopy().pieces[obsproto.CopySettings]
	require.Greater(t, len(pieces), 2)
	judged, complete := map[string]bool{}, map[string]bool{}
	for i, raw := range pieces {
		assert.Less(t, len(raw), copyPieceBytes+4096, "piece %d", i)
		var piece obsproto.Settings
		require.NoError(t, json.Unmarshal(raw, &piece))
		for _, orgID := range piece.Complete {
			complete[orgID] = true
		}
		for _, j := range piece.Judges {
			judged[j.OrgID] = true
			assert.Contains(t, piece.Complete, j.OrgID, "piece %d: the judge connection comes with its organization's end", i)
		}
	}
	assert.Len(t, judged, orgs, "every judge connection arrives")
	assert.Len(t, complete, orgs, "and every organization is whole")
}

// TestSettingsChangedWhileThePlaneIsAway: the full copy on connect is the settings as they are, without what was
// deleted meanwhile, and each change that waited says how its setting is now.
func TestSettingsChangedWhileThePlaneIsAway(t *testing.T) {
	w := newEvalWorld(t)
	h, core := servedCopy(t, w)
	credential := core.newCredential(ControllerWorkload, "")
	before := h.connect(t, credential, "q-0", true)
	before.fullCopy()
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, "/observability/evaluators", judgeBody("Polite Reply"), nil))
	gone := change(t, before).ID
	require.NoError(t, before.ws.Close())
	require.Eventually(t, func() bool { return h.connected() == 0 }, 5*time.Second, 10*time.Millisecond)

	require.Equal(t, http.StatusNoContent, w.call(t, orgA, admin, http.MethodDelete, "/observability/evaluators/polite-reply", nil, nil))
	require.Equal(t, http.StatusCreated, w.call(t, orgA, admin, http.MethodPost, "/observability/evaluators", judgeBody("Kind Reply"), nil))
	var m MonitorDocument
	require.Equal(t, http.StatusCreated, w.call(t, orgA, dev, http.MethodPost, monitorsURL, futureMonitor("quality", eval("accuracy", "Accuracy", nil)), &m))
	require.Equal(t, http.StatusOK, w.call(t, orgA, dev, http.MethodPost, monitorURL("quality", "/stop"), nil, nil))
	require.Equal(t, http.StatusCreated, w.call(t, orgB, dev, http.MethodPost, monitorsURL, futureMonitor("quality", eval("accuracy", "Accuracy", nil)), nil))

	p := h.connect(t, credential, "q-0", true)
	copied := p.fullCopy()
	assert.Equal(t, int64(6), copied.Seq, "the copy says which changes it already holds")
	full := settingsOf(t, copied)
	require.Len(t, full.Evaluators, 1)
	assert.Equal(t, "kind-reply", full.Evaluators[0].Identifier)
	require.Len(t, full.Monitors, 2, "every organization the plane serves")
	byOrg := map[string]obsproto.Monitor{}
	for _, mon := range full.Monitors {
		byOrg[mon.OrgID] = mon
	}
	assert.False(t, byOrg[orgA].Started)
	assert.True(t, byOrg[orgB].Started)
	require.Len(t, byOrg[orgA].Evaluators, 1)
	assert.Equal(t, "accuracy", byOrg[orgA].Evaluators[0].Identifier)

	c := change(t, p)
	assert.Equal(t, obsproto.SettingChanged{OrgID: orgA, Setting: obsproto.SettingEvaluator, ID: gone, Deleted: true}, c)
	assert.Equal(t, "kind-reply", change(t, p).Evaluator.Identifier)
	for range 2 {
		c = change(t, p)
		assert.Equal(t, m.Metadata.UID, c.ID)
		assert.False(t, c.Monitor.Started, "both of the monitor's changes say how it is now")
	}
	assert.Equal(t, orgB, change(t, p).OrgID)
	p.quiet("nothing else waited")
}

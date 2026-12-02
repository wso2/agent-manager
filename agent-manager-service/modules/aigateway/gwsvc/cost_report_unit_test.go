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

package gwsvc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	ws "github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/websocket"
)

const reportSource = "6f1c1e0a-0000-4000-8000-000000000001"

// costRowJSON is one wire row; "cost" and the counters are written as given so a test can
// make them wrong.
func costRowJSON(key, month, cost, missing, unavailable string) string {
	return fmt.Sprintf(`{"month":%q,"costKey":%q,"project":"api-platform","agent":"support-agent","apiKey":"","user":"","llmProvider":"openai","model":"gpt-4o","cost":%s,"missingPriceRequests":%s,"usageUnavailableRequests":%s}`,
		month, key, cost, missing, unavailable)
}

func reportPayload(source string, seq string, rows ...string) json.RawMessage {
	return json.RawMessage(fmt.Sprintf(`{"source":%q,"seq":%s,"rows":[%s]}`, source, seq, strings.Join(rows, ",")))
}

// applyCalls records what the repository was asked to apply.
type applyCall struct {
	ou, source string
	seq        int64
	rows       []gwmodels.CostUsage
}

func costServiceWithApply(t *testing.T, apply func(call applyCall) (bool, error)) (*costService, *[]applyCall) {
	t.Helper()
	s, repo := newCostTestService(nil)
	calls := &[]applyCall{}
	repo.ApplyBatchFunc = func(_ context.Context, ou, source string, seq int64, rows []gwmodels.CostUsage) (bool, error) {
		c := applyCall{ou, source, seq, rows}
		*calls = append(*calls, c)
		return apply(c)
	}
	return s, calls
}

func TestApplyCostReport_AppliesValidRowsAndCountsSkippedOnes(t *testing.T) {
	s, calls := costServiceWithApply(t, func(applyCall) (bool, error) { return true, nil })
	key := uuid.NewString()
	ack, err := s.ApplyCostReport(context.Background(), budgetTestOrg, reportPayload(reportSource, "4",
		costRowJSON(key, "2026-11-01", `"80.14"`, "3", "1"),
		costRowJSON(uuid.NewString(), "2026-08-01", `"1"`, "0", "0"),                                        // older than the kept months
		costRowJSON(uuid.NewString(), "not-a-date", `"1"`, "0", "0"),                                        // bad month
		costRowJSON("x", "2026-11-01", `"1"`, "0", "0"),                                                     // bad costKey
		costRowJSON(uuid.NewString(), "2026-11-01", `"ten"`, "0", "0"),                                      // non-canonical amount
		costRowJSON(uuid.NewString(), "2026-11-01", `"-5"`, "0", "0"),                                       // negative amount
		costRowJSON(uuid.NewString(), "2026-11-01", `1.5`, "0", "0"),                                        // amount is not a string
		costRowJSON(uuid.NewString(), "2026-11-01", `"1"`, "-1", "0"),                                       // negative counter
		costRowJSON(uuid.NewString(), "2026-11-01", `"1"`, "1.5", "0"),                                      // non-integer counter
		costRowJSON(uuid.NewString(), "2026-11-01", `"1"`, `"2"`, "0"),                                      // counter as text
		costRowJSON(uuid.NewString(), "2026-11-01", `"1"`, "0", "1e3"),                                      // counter in exponent form
		strings.Replace(costRowJSON(uuid.NewString(), "2026-11-01", `"1"`, "0", "0"), `"openai"`, `" "`, 1), // blank provider
		`"not an object"`,
	))
	require.NoError(t, err)
	assert.Equal(t, CostAck{Source: reportSource, Seq: 4, Status: CostAckApplied, Applied: 1, Skipped: 12}, ack)
	require.Len(t, *calls, 1)
	c := (*calls)[0]
	assert.Equal(t, budgetTestOrg, c.ou)
	assert.Equal(t, reportSource, c.source)
	assert.Equal(t, int64(4), c.seq)
	require.Len(t, c.rows, 1)
	assert.Equal(t, key, c.rows[0].CostKey.String())
	assert.Equal(t, "80.14", c.rows[0].Cost)
	assert.Equal(t, int64(3), c.rows[0].MissingPriceRequests)
	assert.Equal(t, int64(1), c.rows[0].UsageUnavailableRequests)
	assert.Equal(t, map[string]string{
		"project": "api-platform", "agent": "support-agent", "llmProvider": "openai", "model": "gpt-4o",
	}, c.rows[0].Dimensions, "an empty value leaves its key out")
}

func TestApplyCostReport_RejectsAWholeBatchWithoutCallingTheRepository(t *testing.T) {
	s, calls := costServiceWithApply(t, func(applyCall) (bool, error) { return true, nil })
	tooMany := make([]string, maxCostBatchRows+1)
	for i := range tooMany {
		tooMany[i] = costRowJSON(uuid.NewString(), "2026-11-01", `"1"`, "0", "0")
	}
	for name, tc := range map[string]struct {
		payload json.RawMessage
		source  string
		seq     uint64
	}{
		"not JSON":       {json.RawMessage(`nope`), "", 0},
		"not an object":  {json.RawMessage(`[1]`), "", 0},
		"missing source": {json.RawMessage(`{"seq":1,"rows":[]}`), "", 1},
		"empty source":   {reportPayload("", "1"), "", 1},
		"long source":    {reportPayload(strings.Repeat("a", 65), "1"), strings.Repeat("a", 65), 1},
		"control source": {reportPayload("a\nb", "1"), "a\nb", 1},
		"missing seq":    {json.RawMessage(`{"source":"s","rows":[]}`), "s", 0},
		"zero seq":       {reportPayload("s", "0"), "s", 0},
		"negative seq":   {reportPayload("s", "-1"), "s", 0},
		"fractional seq": {reportPayload("s", "1.5"), "s", 0},
		"text seq":       {reportPayload("s", `"1"`), "s", 0},
		"seq over int64": {reportPayload("s", "9223372036854775808"), "s", 9223372036854775808},
		"missing rows":   {json.RawMessage(`{"source":"s","seq":1}`), "s", 1},
		"rows not array": {json.RawMessage(`{"source":"s","seq":1,"rows":{}}`), "s", 1},
		"rows null":      {json.RawMessage(`{"source":"s","seq":1,"rows":null}`), "s", 1},
		"more than 500":  {reportPayload("s", "1", tooMany...), "s", 1},
	} {
		ack, err := s.ApplyCostReport(context.Background(), budgetTestOrg, tc.payload)
		require.NoError(t, err, name)
		assert.Equal(t, CostAckRejected, ack.Status, name)
		assert.NotEmpty(t, ack.Reason, name)
		assert.Zero(t, ack.Applied, name)
		assert.Zero(t, ack.Skipped, name)
		assert.Equal(t, tc.source, ack.Source, name)
		assert.Equal(t, tc.seq, ack.Seq, name)
	}
	assert.Empty(t, *calls, "a rejected batch changes nothing")

	ack, err := s.ApplyCostReport(context.Background(), budgetTestOrg, reportPayload("s", "1", tooMany[:maxCostBatchRows]...))
	require.NoError(t, err)
	assert.Equal(t, CostAckApplied, ack.Status, "exactly 500 rows are fine")
	assert.Equal(t, maxCostBatchRows, ack.Applied)
}

func TestApplyCostReport_DuplicateAndFailure(t *testing.T) {
	applied, fail := false, error(nil)
	s, calls := costServiceWithApply(t, func(applyCall) (bool, error) { return applied, fail })
	row := costRowJSON(uuid.NewString(), "2026-11-01", `"1"`, "0", "0")

	ack, err := s.ApplyCostReport(context.Background(), budgetTestOrg, reportPayload("s", "3", row))
	require.NoError(t, err)
	assert.Equal(t, CostAck{Source: "s", Seq: 3, Status: CostAckDuplicate}, ack, "nothing was added: applied is 0")

	fail = errors.New("database is down")
	_, err = s.ApplyCostReport(context.Background(), budgetTestOrg, reportPayload("s", "3", row))
	require.Error(t, err, "a transient failure is an error: the caller sends no ack")
	assert.Len(t, *calls, 2)

	// An empty batch is valid: it moves the cursor.
	applied, fail = true, nil
	ack, err = s.ApplyCostReport(context.Background(), budgetTestOrg, reportPayload("s", "4"))
	require.NoError(t, err)
	assert.Equal(t, CostAck{Source: "s", Seq: 4, Status: CostAckApplied}, ack)
}

func TestApplyCostReport_ANewMonthDropsTheOldestMonthsAndStaleCursorsOnce(t *testing.T) {
	s, repo := newCostTestService(nil)
	send := func(seq int) {
		ack, err := s.ApplyCostReport(context.Background(), budgetTestOrg, reportPayload("s", fmt.Sprint(seq),
			costRowJSON(uuid.NewString(), s.now().UTC().Format("2006-01")+"-01", `"1"`, "0", "0")))
		require.NoError(t, err)
		require.Equal(t, CostAckApplied, ack.Status)
	}
	send(1)
	send(2)
	require.Len(t, repo.DeleteBeforeCalls(), 1, "deleted once per month, on the organization's first write")
	assert.Equal(t, time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC), repo.DeleteBeforeCalls()[0].Before)
	require.Len(t, repo.DeleteCursorsBeforeCalls(), 1)
	assert.Equal(t, costTestNow.Add(-60*24*time.Hour), repo.DeleteCursorsBeforeCalls()[0].Before, "cursors idle for 60 days go")

	s.now = func() time.Time { return time.Date(2026, 12, 1, 0, 5, 0, 0, time.UTC) }
	send(3)
	send(4)
	require.Len(t, repo.DeleteBeforeCalls(), 2)
	assert.Equal(t, time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC), repo.DeleteBeforeCalls()[1].Before)
	assert.Len(t, repo.DeleteCursorsBeforeCalls(), 2)
}

func TestApplyCostReport_ADuplicateOrRejectedBatchPurgesNothing(t *testing.T) {
	s, repo := newCostTestService(nil)
	repo.ApplyBatchFunc = func(context.Context, string, string, int64, []gwmodels.CostUsage) (bool, error) { return false, nil }
	_, err := s.ApplyCostReport(context.Background(), budgetTestOrg, reportPayload("s", "1"))
	require.NoError(t, err)
	assert.Empty(t, repo.DeleteBeforeCalls())
}

// fakeTransport records what a connection was sent.
type fakeTransport struct {
	mu   sync.Mutex
	sent [][]byte
}

func (f *fakeTransport) Send(m []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, m)
	return nil
}
func (*fakeTransport) Close(int, string) error              { return nil }
func (*fakeTransport) SetReadDeadline(time.Time) error      { return nil }
func (*fakeTransport) SetWriteDeadline(time.Time) error     { return nil }
func (*fakeTransport) EnablePongHandler(func(string) error) {}
func (*fakeTransport) SendPing() error                      { return nil }
func (f *fakeTransport) count() int                         { f.mu.Lock(); defer f.mu.Unlock(); return len(f.sent) }

// The ack goes to the connection that sent the batch (its Send is the reply), not to other
// connections, even those of the same gateway, and not through the event hub.
func TestGatewayMessages_TheAckReachesOnlyTheSendingConnection(t *testing.T) {
	env := newWarningsEnv(t)
	env.svc.costs = &recordedCosts{ack: CostAck{Source: "s", Seq: 1, Status: CostAckApplied}}
	h := NewDeploymentAckHandler(nil, nil, env.svc)
	sender, other, sameGateway := &fakeTransport{}, &fakeTransport{}, &fakeTransport{}
	connSender := ws.NewConnection("gw-1", "conn-a", sender, "")
	_ = ws.NewConnection("gw-2", "conn-b", other, "")
	_ = ws.NewConnection("gw-1", "conn-c", sameGateway, "")

	assert.True(t, h.HandleMessageFrom("gw-1", []byte(`{"type":"cost.report","payload":{"source":"s","seq":1,"rows":[]}}`), connSender.Send))

	require.Equal(t, 1, sender.count())
	assert.JSONEq(t, `{"type":"cost.ack","payload":{"source":"s","seq":1,"status":"applied","applied":0,"skipped":0}}`, string(sender.sent[0]))
	assert.Zero(t, other.count(), "another gateway's connection")
	assert.Zero(t, sameGateway.count(), "another connection of the same gateway")
}

// A row with text the database cannot store is skipped, and a batch the database rejects for
// its data is acknowledged as rejected, so the gateway does not send either again.
func TestApplyCostReport_DataTheDatabaseRefusesIsNotSentAgain(t *testing.T) {
	fail := error(nil)
	s, calls := costServiceWithApply(t, func(applyCall) (bool, error) { return fail == nil, fail })
	good := costRowJSON(uuid.NewString(), "2026-11-01", `"1"`, "0", "0")
	bad := strings.Replace(costRowJSON(uuid.NewString(), "2026-11-01", `"1"`, "0", "0"), `"openai"`, `"open\u0000ai"`, 1)

	ack, err := s.ApplyCostReport(context.Background(), budgetTestOrg, reportPayload(reportSource, "1", good, bad))
	require.NoError(t, err)
	assert.Equal(t, CostAck{Source: reportSource, Seq: 1, Status: CostAckApplied, Applied: 1, Skipped: 1}, ack)
	require.Len(t, (*calls)[0].rows, 1)

	fail = &pgconn.PgError{Code: "22001"}
	ack, err = s.ApplyCostReport(context.Background(), budgetTestOrg, reportPayload(reportSource, "2", good))
	require.NoError(t, err)
	assert.Equal(t, CostAckRejected, ack.Status)
	assert.Equal(t, "the database rejected the batch", ack.Reason)
}

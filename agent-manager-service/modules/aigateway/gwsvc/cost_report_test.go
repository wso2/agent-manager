//go:build integration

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
	"math/big"
	"math/rand"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwconfig"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
)

// acks collects what a gateway's connection was sent.
type acks struct {
	mu   sync.Mutex
	sent []CostAck
}

func (a *acks) reply(b []byte) error {
	var msg struct {
		Type    string  `json:"type"`
		Payload CostAck `json:"payload"`
	}
	if err := json.Unmarshal(b, &msg); err != nil || msg.Type != GatewayMessageCostAck {
		return fmt.Errorf("not a cost.ack: %s", b)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.sent = append(a.sent, msg.Payload)
	return nil
}

func (a *acks) all() []CostAck {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]CostAck(nil), a.sent...)
}

func monthStart() string { return time.Now().UTC().Format("2006-01") + "-01" }

func report(source string, seq int, rows ...string) json.RawMessage {
	return reportPayload(source, fmt.Sprint(seq), rows...)
}

func rowFor(key, project, agent, cost string, missing int) string {
	return fmt.Sprintf(`{"month":%q,"costKey":%q,"project":%q,"agent":%q,"llmProvider":"openai","model":"gpt-4o","cost":%q,"missingPriceRequests":%d,"usageUnavailableRequests":0}`,
		monthStart(), key, project, agent, cost, missing)
}

func orgCost(t *testing.T, e *moEnv, org moOrg) string {
	t.Helper()
	r, err := e.costs.Costs(context.Background(), org.id, org.handle, "", nil)
	require.NoError(t, err)
	if len(r.CostByGroup) == 0 {
		return "none"
	}
	return r.CostByGroup[0].Cost
}

func TestCostReport_DuplicateGapStaleAndRejectedAcks(t *testing.T) {
	e := newMOEnv(t)
	ctx := context.Background()
	gw := e.a.gateway.UUID.String()
	var a acks
	key := uuid.NewString()
	row := rowFor(key, "p", "x", "1.5", 2)

	e.warn.HandleCostReport(ctx, gw, report("s1", 1, row), a.reply)
	e.warn.HandleCostReport(ctx, gw, report("s1", 1, row), a.reply) // the ack was lost: sent again
	e.warn.HandleCostReport(ctx, gw, report("s1", 5, row), a.reply) // a gap
	e.warn.HandleCostReport(ctx, gw, report("s1", 3, row), a.reply) // below the cursor
	e.warn.HandleCostReport(ctx, gw, json.RawMessage(`{"source":"s1","seq":6,"rows":{}}`), a.reply)

	assert.Equal(t, []CostAck{
		{Source: "s1", Seq: 1, Status: CostAckApplied, Applied: 1},
		{Source: "s1", Seq: 1, Status: CostAckDuplicate},
		{Source: "s1", Seq: 5, Status: CostAckApplied, Applied: 1},
		{Source: "s1", Seq: 3, Status: CostAckDuplicate},
		{Source: "s1", Seq: 6, Status: CostAckRejected, Reason: "rows must be an array"},
	}, a.all())
	assert.Equal(t, "3.00", orgCost(t, e, e.a), "1.5 twice: seq 1 once, seq 5, no duplicates")
	r, _ := e.costs.Costs(ctx, e.a.id, e.a.handle, "", nil)
	assert.EqualValues(t, 4, r.CostByGroup[0].UnpricedRequests.MissingPrice)
}

func TestCostReport_InvalidRowsAreSkippedAndCounted(t *testing.T) {
	e := newMOEnv(t)
	gw := e.a.gateway.UUID.String()
	var a acks
	good := rowFor(uuid.NewString(), "p", "x", "2.25", 0)
	bad1 := rowFor(uuid.NewString(), "p", "x", "1e3", 0)
	bad2 := strings.Replace(rowFor(uuid.NewString(), "p", "x", "1", 0), `"missingPriceRequests":0`, `"missingPriceRequests":-1`, 1)
	e.warn.HandleCostReport(context.Background(), gw, report("s", 1, bad1, good, bad2), a.reply)
	assert.Equal(t, []CostAck{{Source: "s", Seq: 1, Status: CostAckApplied, Applied: 1, Skipped: 2}}, a.all())
	assert.Equal(t, "2.25", orgCost(t, e, e.a))
}

// The batch's organization is the gateway's; the same source and seq in two organizations
// are two batches.
func TestCostReport_TwoOrganizationsWithOneSourceNeverMix(t *testing.T) {
	e := newMOEnv(t)
	ctx := context.Background()
	var a, b acks
	key := uuid.NewString()
	e.warn.HandleCostReport(ctx, e.a.gateway.UUID.String(), report("same", 1, rowFor(key, "p", "x", "85", 0)), a.reply)
	e.warn.HandleCostReport(ctx, e.b.gateway.UUID.String(), report("same", 1, rowFor(key, "p", "x", "10", 0)), b.reply)
	assert.Equal(t, CostAckApplied, a.all()[0].Status)
	assert.Equal(t, CostAckApplied, b.all()[0].Status, "not a duplicate of the other organization's batch")
	assert.Equal(t, "85.00", orgCost(t, e, e.a))
	assert.Equal(t, "10.00", orgCost(t, e, e.b))
}

// The ack is sent after the commit: when the transaction fails nothing is sent and
// nothing changed; the same batch sent again is applied once.
func TestCostReport_NoAckWhenTheTransactionFails(t *testing.T) {
	e := newMOEnv(t)
	ctx := context.Background()
	gw := e.a.gateway.UUID.String()
	var a acks
	k1, k2 := uuid.NewString(), uuid.NewString()
	e.warn.HandleCostReport(ctx, gw, report("s", 1, rowFor(k1, "p", "x", "1", 0), rowFor(k2, "p", "y", "1", 0)), a.reply)
	require.Len(t, a.all(), 1)

	var fail atomic.Bool
	name := "test:fail-cost-" + uuid.NewString()
	hook := func(tx *gorm.DB) {
		if fail.Load() && tx.Statement.Table == "mod_ai_gateway_cost_usage" {
			_ = tx.AddError(errors.New("injected database error"))
		}
	}
	require.NoError(t, e.gdb.Callback().Update().Before("gorm:update").Register(name, hook))
	t.Cleanup(func() { _ = e.gdb.Callback().Update().Remove(name) })

	batch := report("s", 2, rowFor(k1, "p", "x", "10", 0), rowFor(k2, "p", "y", "10", 0))
	fail.Store(true)
	e.warn.HandleCostReport(ctx, gw, batch, a.reply)
	assert.Len(t, a.all(), 1, "no ack after a failed transaction")
	fail.Store(false)
	assert.Equal(t, "2.00", orgCost(t, e, e.a), "nothing changed")

	e.warn.HandleCostReport(ctx, gw, batch, a.reply)
	e.warn.HandleCostReport(ctx, gw, batch, a.reply)
	got := a.all()
	require.Len(t, got, 3)
	assert.Equal(t, CostAckApplied, got[1].Status, "the retry applies")
	assert.Equal(t, CostAckDuplicate, got[2].Status)
	assert.Equal(t, "22.00", orgCost(t, e, e.a))

	// An ack that cannot be delivered (closed connection) leaves the batch applied: the
	// resend is a duplicate.
	e.warn.HandleCostReport(ctx, gw, report("s", 3, rowFor(k1, "p", "x", "1", 0)), func([]byte) error { return errors.New("closed") })
	e.warn.HandleCostReport(ctx, gw, report("s", 3, rowFor(k1, "p", "x", "1", 0)), a.reply)
	assert.Equal(t, CostAckDuplicate, a.all()[3].Status)
	assert.Equal(t, "23.00", orgCost(t, e, e.a))
}

// A service created again (a replica restart) still knows what each source sent.
func TestCostReport_ARestartedServiceKeepsTheCursors(t *testing.T) {
	e := newMOEnv(t)
	ctx := context.Background()
	gw := e.a.gateway.UUID.String()
	key := uuid.NewString()
	var a acks
	e.warn.HandleCostReport(ctx, gw, report("s", 1, rowFor(key, "p", "x", "4", 0)), a.reply)
	again := NewBudgetWarningService(e.budgets, e.usage, e.gateways, NewCostService(e.costRepo).(CostRecorder), e.notifier, gwconfig.Settings{})
	again.HandleCostReport(ctx, gw, report("s", 1, rowFor(key, "p", "x", "4", 0)), a.reply)
	assert.Equal(t, CostAckDuplicate, a.all()[1].Status)
	assert.Equal(t, "4.00", orgCost(t, e, e.a))
}

// /costs after several sources and batches is the sum of every batch applied once.
func TestCostReport_CostsEqualTheSumOfAllSourcesAndBatches(t *testing.T) {
	e := newMOEnv(t)
	ctx := context.Background()
	gw := e.a.gateway.UUID.String()
	k1, k2 := uuid.NewString(), uuid.NewString()
	var a acks
	for s, src := range []string{"controller-1", "controller-2", "controller-3"} {
		for seq := 1; seq <= 4; seq++ {
			e.warn.HandleCostReport(ctx, gw, report(src, seq,
				rowFor(k1, "p", "x", "0.25", 1), rowFor(k2, "p", "y", fmt.Sprintf("1.%d", s), 0)), a.reply)
		}
		e.warn.HandleCostReport(ctx, gw, report(src, 4, rowFor(k1, "p", "x", "0.25", 1)), a.reply) // resend
	}
	byAgent, err := e.costs.Costs(ctx, e.a.id, e.a.handle, "agent", nil)
	require.NoError(t, err)
	got := map[string]string{}
	for _, g := range byAgent.CostByGroup {
		got[*g.Id.Get()] = g.Cost
	}
	assert.Equal(t, map[string]string{"x": "3.00", "y": "13.20"}, got, "3 sources x 4 batches; the resends added nothing")
	assert.Equal(t, "16.20", orgCost(t, e, e.a))
}

// Many controllers send at once through the handler, each with one batch in flight and
// random resends after lost acks; the total is exact.
func TestCostReport_ConcurrentControllersWithResendsEndWithTheExactTotal(t *testing.T) {
	e := newMOEnv(t)
	ctx := context.Background()
	gw := e.a.gateway.UUID.String()
	keys := []string{uuid.NewString(), uuid.NewString(), uuid.NewString()}
	const senders, batches = 6, 20
	var mu sync.Mutex
	expected := new(big.Rat)
	var wg sync.WaitGroup
	for s := range senders {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rnd := rand.New(rand.NewSource(int64(s) + 7))
			src := fmt.Sprintf("controller-%d-%s", s, uuid.NewString())
			var a acks
			for seq := 1; seq <= batches; seq++ {
				cost := fmt.Sprintf("0.%06d", 1+rnd.Intn(999999))
				c, _ := new(big.Rat).SetString(cost)
				mu.Lock()
				expected.Add(expected, c)
				mu.Unlock()
				payload := report(src, seq, rowFor(keys[rnd.Intn(len(keys))], "p", "x", cost, 0))
				// Resend until an ack arrives (an ack is "lost" half the time).
				for {
					n := len(a.all())
					lose := rnd.Intn(2) == 0
					e.warn.HandleCostReport(ctx, gw, payload, func(b []byte) error {
						if lose {
							return errors.New("lost")
						}
						return a.reply(b)
					})
					if len(a.all()) > n {
						break
					}
				}
			}
		}()
	}
	wg.Wait()
	r, err := e.costs.Costs(ctx, e.a.id, e.a.handle, "", nil)
	require.NoError(t, err)
	require.Len(t, r.CostByGroup, 1)
	total, ok := new(big.Rat).SetString(r.CostByGroup[0].Cost)
	require.True(t, ok)
	assert.Zerof(t, total.Cmp(expected), "got %s want %s", r.CostByGroup[0].Cost, expected.FloatString(6))
}

// The older months and idle cursors are purged with the first write of a new month.
func TestCostReport_RetentionPurgesIdleCursors(t *testing.T) {
	e := newMOEnv(t)
	ctx := context.Background()
	gw := e.a.gateway.UUID.String()
	var a acks
	e.warn.HandleCostReport(ctx, gw, report("idle", 1, rowFor(uuid.NewString(), "p", "x", "1", 0)), a.reply)
	require.NoError(t, e.gdb.Model(&gwmodels.CostReportCursor{}).Where("org_id = ? AND source = ?", e.a.id, "idle").
		Update("updated_at", time.Now().UTC().Add(-61*24*time.Hour)).Error)
	// A fresh service has not purged for this month yet: its first write does.
	fresh := NewBudgetWarningService(e.budgets, e.usage, e.gateways, NewCostService(e.costRepo).(CostRecorder), e.notifier, gwconfig.Settings{})
	fresh.HandleCostReport(ctx, gw, report("active", 1, rowFor(uuid.NewString(), "p", "x", "1", 0)), a.reply)
	var n int64
	require.NoError(t, e.gdb.Model(&gwmodels.CostReportCursor{}).Where("org_id = ?", e.a.id).Count(&n).Error)
	assert.EqualValues(t, 1, n, "the idle cursor went, the active one stayed")
}

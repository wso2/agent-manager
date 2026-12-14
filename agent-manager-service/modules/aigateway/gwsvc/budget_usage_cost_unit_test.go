//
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
//

package gwsvc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/notifyv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwaudit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwconfig"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwutil"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// budgetTestNow is Thursday 12 November 2026: in the week from Monday 9 November.
var budgetTestNow = time.Date(2026, 11, 12, 15, 30, 0, 0, time.UTC)

const (
	budgetTestOrg     = "0193f1c2-0000-7000-8000-000000000001"
	budgetTestOrgName = "choreo"
)

// warningsEnv is a BudgetWarningService over mocks: one budget "per-agent" in project
// api-platform ($100 a month, warnings at 80 and 100, two channels), a usage store that
// keeps the higher total per usage and period as the repository does, and a
// publisher that records the events raised.
type warningsEnv struct {
	svc       *BudgetWarningService
	budget    *gwmodels.Budget
	rows      map[uuid.UUID]gwmodels.BudgetUsage
	published []notifyv1.Notification
	usage     *gwrepomocks.BudgetUsageRepositoryMock
	// publishErr, when set, fails the publisher: the spend is stored and the warnings are kept to be sent again.
	publishErr error
}

func newWarningsEnv(t *testing.T) *warningsEnv {
	t.Helper()
	project := "api-platform"
	env := &warningsEnv{rows: map[uuid.UUID]gwmodels.BudgetUsage{}}
	env.budget = &gwmodels.Budget{
		ID: uuid.MustParse("0193f1c2-0000-7000-8000-0000000000b1"), Name: "per-agent", OrgID: budgetTestOrg, OrgName: budgetTestOrgName,
		Configuration: gwmodels.BudgetConfig{
			DisplayName: "API Platform, per agent", Status: budgetStatusActive,
			Limit: gwmodels.BudgetLimit{
				Amount: "100.00", Period: "month", Action: "block", SplitBy: &gwmodels.BudgetSplit{Type: budgetTypeAgent},
			},
			Filters: []gwmodels.BudgetFilter{
				{Type: budgetTypeProject, ID: &project},
			},
			Warnings: &gwmodels.BudgetWarnings{Thresholds: []int32{80, 100}, Channels: []string{"all-email", "org-slack"}},
		},
	}
	budgets := &gwrepomocks.BudgetRepositoryMock{
		GetFunc: func(_ context.Context, ouID, name string) (*gwmodels.Budget, error) {
			if ouID == budgetTestOrg && name == env.budget.Name {
				return env.budget, nil
			}
			return nil, gwerr.ErrBudgetNotFound
		},
	}
	usage := &gwrepomocks.BudgetUsageRepositoryMock{
		// Record keeps what the repository does: a row only rises, a write that changed
		// one hands warn the total it held before (0 for a new row), and the warnings are
		// published once the rows are stored: those that fail come back as a
		// *WarningsNotSentError, the spend kept.
		RecordFunc: func(ctx context.Context, rows []gwmodels.BudgetUsage, warn gwrepo.WarnFunc, publish gwrepo.WarningPublisher) error {
			stored := map[uuid.UUID]gwmodels.BudgetUsage{}
			for k, v := range env.rows {
				stored[k] = v
			}
			var raised []notifyv1.Notification
			for _, u := range rows {
				before, had := stored[u.BudgetUsageID]
				was := "0"
				if had && before.PeriodStart.Equal(u.PeriodStart) {
					was = before.Spent
					if !gwutil.DecimalGreater(u.Spent, was) {
						continue
					}
				}
				stored[u.BudgetUsageID] = u
				if warn == nil || publish == nil {
					continue
				}
				raised = append(raised, warn(was, u)...)
			}
			env.rows = stored
			var unsent []notifyv1.Notification
			var failure error
			for _, n := range raised {
				if err := publish(ctx, nil, n); err != nil {
					unsent, failure = append(unsent, n), err
				}
			}
			if len(unsent) > 0 {
				return &gwrepo.WarningsNotSentError{Warnings: unsent, Err: failure}
			}
			return nil
		},
		ForBudgetFunc: func(context.Context, string, uuid.UUID) ([]gwmodels.BudgetUsage, error) {
			out := []gwmodels.BudgetUsage{}
			for _, r := range env.rows {
				out = append(out, r)
			}
			return out, nil
		},
		DeletePeriodsBeforeFunc: func(context.Context, string, uuid.UUID, time.Time) (int64, error) {
			return 0, nil
		},
	}
	gateways := &gwrepomocks.GatewayRepositoryMock{
		GetByUUIDFunc: func(string) (*gwmodels.Gateway, error) { return &gwmodels.Gateway{OUID: budgetTestOrg}, nil },
	}
	env.usage = usage
	env.svc = NewBudgetWarningService(budgets, usage, gateways, nil, &failingNotifier{env: env}, gwconfig.Settings{})
	env.svc.now = func() time.Time { return budgetTestNow }
	return env
}

// failingNotifier records the warnings sent, and fails while env.publishErr is set.
type failingNotifier struct{ env *warningsEnv }

func (n *failingNotifier) Notify(_ context.Context, _ *gorm.DB, in notifyv1.Notification) error {
	if n.env.publishErr != nil {
		return n.env.publishErr
	}
	n.env.published = append(n.env.published, in)
	return nil
}

func (*failingNotifier) Unusable(context.Context, string, string, []string) ([]notifyv1.Unusable, error) {
	return nil, nil
}

func usagePayload(t *testing.T, usages ...GatewayUsageEntry) json.RawMessage {
	t.Helper()
	data, err := json.Marshal(GatewayUsageMessage{Usages: usages})
	require.NoError(t, err)
	return data
}

func supportAgentUsage(spent string) GatewayUsageEntry {
	return GatewayUsageEntry{
		Budget: "per-agent", PeriodStart: "2026-11-01", UsageUUID: "5d6e2c1a-8f3b-5c47-a1d9-7e2b4c6f0a83",
		Usage: map[string]string{"agent": "api-platform/support-agent"}, Spent: spent, UnpricedRequests: 3,
	}
}

func TestBudgetWarnings_ACrossedThresholdRaisesOneEvent(t *testing.T) {
	env := newWarningsEnv(t)
	env.svc.HandleUsage(context.Background(), "gw-1", usagePayload(t, supportAgentUsage("80.14")))

	row := env.rows[uuid.MustParse("5d6e2c1a-8f3b-5c47-a1d9-7e2b4c6f0a83")]
	assert.Equal(t, map[string]string{"project": "api-platform", "agent": "support-agent"}, row.Usage,
		"an agent is stored as project and agent")
	assert.Equal(t, "80.14", row.Spent)
	assert.True(t, row.PeriodStart.Equal(time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)))

	require.Len(t, env.published, 1, "80% crossed, 100% not")
	e := env.published[0]
	assert.Equal(t, BudgetWarningEvent, e.Type)
	assert.Equal(t, budgetTestOrg, e.OrgID)
	assert.Equal(t, budgetTestOrgName, e.OrgName, "notifications name the organization by its handle")
	assert.Equal(t, []string{"all-email", "org-slack"}, e.Channels, "sent to the budget's channels")
	assert.Equal(t, "api-platform", e.Project)
	assert.Equal(t, "support-agent", e.Agent)
	assert.Equal(t, "per-agent", e.Subject)
	assert.Equal(t, "budget:"+env.budget.ID.String()+":2026-11-01:5d6e2c1a-8f3b-5c47-a1d9-7e2b4c6f0a83:80", e.ID,
		"the ID is the budget, period, usage and threshold amount")
	assert.Equal(t, "per-agent", e.Data["budget"])
	assert.Equal(t, "API Platform, per agent", e.Data["displayName"])
	assert.Equal(t, "80.14", e.Data["spent"])
	assert.EqualValues(t, 80, e.Data["threshold"])
	assert.Equal(t, "2026-12-01T00:00:00Z", e.Data["resetsAt"])
	assert.Equal(t, "Budget: API Platform, per agent\nReached: 80% of the monthly limit\n"+
		"Spent: $80.14 of $100.00\nFor: support-agent\nResets: 1 Dec (UTC)\nAt the limit: requests are blocked",
		e.Data["message"])

	// The same total again, or a higher one below 100%, raises nothing new.
	env.svc.HandleUsage(context.Background(), "gw-1", usagePayload(t, supportAgentUsage("85")))
	assert.Len(t, env.published, 1, "a threshold warns once per period")
}

// Without a publisher (the module not yet activated) spend is recorded and nothing is raised.
func TestBudgetWarnings_NoPublisherRecordsSpendWithoutWarnings(t *testing.T) {
	env := newWarningsEnv(t)
	env.svc.notifier = nil
	env.svc.HandleUsage(context.Background(), "gw-1", usagePayload(t, supportAgentUsage("99")))
	assert.Len(t, env.rows, 1, "spend is recorded")
	assert.Empty(t, env.published)
}

func TestBudgetWarnings_SkipsUnknownBudgetsAndInvalidTotals(t *testing.T) {
	env := newWarningsEnv(t)
	bad := supportAgentUsage("-1")
	unknown := supportAgentUsage("500")
	unknown.Budget = "gone"
	noUUID := supportAgentUsage("500")
	noUUID.UsageUUID = "x"
	env.svc.HandleUsage(context.Background(), "gw-1", usagePayload(t, bad, unknown, noUUID))
	assert.Empty(t, env.rows)
	assert.Empty(t, env.published)
}

func TestBudgetWarnings_NoWarningsWithoutThresholdsOrWhenDisabled(t *testing.T) {
	env := newWarningsEnv(t)
	env.budget.Configuration.Status = budgetStatusInactive
	env.svc.HandleUsage(context.Background(), "gw-1", usagePayload(t, supportAgentUsage("99")))
	assert.Len(t, env.rows, 1, "spend is still recorded")
	assert.Empty(t, env.published)
}

// An edit warns nothing by itself: a lowered limit does not warn for spend already past
// the new threshold, and raising it gives new amounts, which warn as the spend crosses them.
func TestBudgetWarnings_AnEditWarnsNothingAndNewAmountsWarnAgain(t *testing.T) {
	env := newWarningsEnv(t)
	handle := func(spent string) {
		env.svc.HandleUsage(context.Background(), "gw-1", usagePayload(t, supportAgentUsage(spent)))
	}
	handle("60")
	assert.Empty(t, env.published)

	env.budget.Configuration.Limit.Amount = "70.00"
	handle("61")
	assert.Empty(t, env.published, "60 was already past 80% of the lowered $70 limit: nothing crosses it")

	handle("70")
	require.Len(t, env.published, 1, "100% of $70 is crossed by the next write")
	assert.EqualValues(t, 100, env.published[0].Data["threshold"])

	env.budget.Configuration.Limit.Amount = "200.00"
	handle("150")
	handle("160")
	require.Len(t, env.published, 2, "the raised limit has new amounts: 80% of $200 is $160")
	assert.EqualValues(t, 80, env.published[1].Data["threshold"])
	assert.Contains(t, env.published[1].ID, ":160")
}

// A threshold is crossed by the write that takes the total from below it to or past it,
// and by no other.
func TestBudgetWarnings_ACrossingWarnsOnceWhateverFollows(t *testing.T) {
	handle := func(env *warningsEnv, period, spent string) {
		u := supportAgentUsage(spent)
		u.PeriodStart = period
		env.svc.HandleUsage(context.Background(), "gw-1", usagePayload(t, u))
	}

	t.Run("exactly reaching a threshold crosses it", func(t *testing.T) {
		env := newWarningsEnv(t)
		handle(env, "2026-11-01", "79.99")
		assert.Empty(t, env.published)
		handle(env, "2026-11-01", "80")
		require.Len(t, env.published, 1)
		assert.EqualValues(t, 80, env.published[0].Data["threshold"])
	})

	t.Run("a later write above a crossed threshold does not warn again", func(t *testing.T) {
		env := newWarningsEnv(t)
		handle(env, "2026-11-01", "85")
		handle(env, "2026-11-01", "90")
		handle(env, "2026-11-01", "90")
		handle(env, "2026-11-01", "84")
		assert.Len(t, env.published, 1)
	})

	t.Run("one write crossing several thresholds warns for each, once", func(t *testing.T) {
		env := newWarningsEnv(t)
		handle(env, "2026-11-01", "120")
		require.Len(t, env.published, 2)
		got := []any{env.published[0].Data["threshold"], env.published[1].Data["threshold"]}
		assert.ElementsMatch(t, []any{80, 100}, got)
		handle(env, "2026-11-01", "130")
		assert.Len(t, env.published, 2)
	})

	t.Run("a new period starts again", func(t *testing.T) {
		env := newWarningsEnv(t)
		handle(env, "2026-11-01", "85")
		env.svc.now = func() time.Time { return time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC) }
		handle(env, "2026-12-01", "10")
		assert.Len(t, env.published, 1)
		handle(env, "2026-12-01", "85")
		require.Len(t, env.published, 2, "the same threshold warns again in the next period")
		assert.Contains(t, env.published[1].ID, ":2026-12-01:")
	})

	t.Run("a warning that cannot be queued does not stop the spend, and is sent on a later flush", func(t *testing.T) {
		env := newWarningsEnv(t)
		env.svc.flush = time.Hour
		ctx := context.Background()
		require.NoError(t, env.svc.Start(ctx))
		defer func() { require.NoError(t, env.svc.Stop()) }()
		env.publishErr = errors.New("queue unavailable")
		env.svc.HandleUsage(ctx, "gw-1", usagePayload(t, supportAgentUsage("85")))
		env.svc.writePending(ctx)
		assert.Equal(t, "85", env.rows[uuid.MustParse("5d6e2c1a-8f3b-5c47-a1d9-7e2b4c6f0a83")].Spent, "the spend is stored")
		assert.Empty(t, env.published)

		env.svc.writePending(ctx)
		assert.Empty(t, env.published, "still failing: tried again, nothing sent")

		env.publishErr = nil
		env.svc.writePending(ctx)
		require.Len(t, env.published, 1, "the warning is sent on the first flush after the queue works")
		assert.EqualValues(t, 80, env.published[0].Data["threshold"])
		env.svc.writePending(ctx)
		assert.Len(t, env.published, 1, "and only once")
	})
}

func TestBudgetWarnings_LabelsAndPeriods(t *testing.T) {
	assert.Equal(t, "Spend", usageLabel(nil))
	assert.Equal(t, "alice@choreolabs.com, openai", usageLabel(map[string]string{"attribute": "alice@choreolabs.com", "llmProvider": "openai"}))
	start := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	assert.Equal(t, start.AddDate(0, 0, 1), periodEnd("day", start))
	assert.Equal(t, start.AddDate(0, 0, 7), periodEnd("week", start))
	assert.Equal(t, time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC), periodEnd("month", start))
}

// usageRecorder records the usage messages the gateway message handler passes on.
type usageRecorder struct {
	gateway string
	payload json.RawMessage
}

func (u *usageRecorder) HandleUsage(_ context.Context, gatewayID string, payload json.RawMessage) {
	u.gateway, u.payload = gatewayID, payload
}

func (u *usageRecorder) HandleCostReport(_ context.Context, gatewayID string, payload json.RawMessage) {
	u.gateway, u.payload = gatewayID, payload
}

func TestGatewayMessages_UsageGoesToTheWarningService(t *testing.T) {
	usage := &usageRecorder{}
	h := NewDeploymentAckHandler(nil, nil, usage)
	assert.True(t, h.HandleMessage("gw-1", []byte(`{"type":"budget.usage","payload":{"usages":[]}}`)))
	assert.Equal(t, "gw-1", usage.gateway)
	assert.JSONEq(t, `{"usages":[]}`, string(usage.payload))
	assert.False(t, NewDeploymentAckHandler(nil, nil, nil).HandleMessage("gw-1", []byte(`{"type":"budget.usage","payload":{}}`)),
		"without budgets the message is not handled")
}

func TestGatewayMessages_CostReportGoesToTheWarningService(t *testing.T) {
	usage := &usageRecorder{}
	h := NewDeploymentAckHandler(nil, nil, usage)
	assert.True(t, h.HandleMessage("gw-1", []byte(`{"type":"cost.report","payload":{"rows":[]}}`)))
	assert.Equal(t, "gw-1", usage.gateway)
	assert.JSONEq(t, `{"rows":[]}`, string(usage.payload))
	assert.False(t, NewDeploymentAckHandler(nil, nil, nil).HandleMessage("gw-1", []byte(`{"type":"cost.report","payload":{}}`)),
		"without budgets the message is not handled")
}

// recordedCosts is a CostRecorder that records what it was handed and how often it was
// told to write.
type recordedCosts struct {
	mu     sync.Mutex
	held   []string // "<organization> <payload>"
	writes int
}

func (r *recordedCosts) HoldCostReport(ouID string, payload json.RawMessage) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.held = append(r.held, ouID+" "+string(payload))
}

func (r *recordedCosts) WriteCostTotals(context.Context) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.writes++
}

func (r *recordedCosts) seen() ([]string, int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.held...), r.writes
}

// A cost.report is held for the gateway's organization (never one in the message), and
// before Start written inline.
func TestBudgetWarnings_BeforeStartACostReportIsWrittenInline(t *testing.T) {
	env := newWarningsEnv(t)
	recorder := &recordedCosts{}
	env.svc.costs = recorder

	env.svc.HandleCostReport(context.Background(), "gw-1", json.RawMessage(`{"organization":"other","rows":[]}`))

	held, writes := recorder.seen()
	assert.Equal(t, []string{budgetTestOrg + ` {"organization":"other","rows":[]}`}, held)
	assert.Equal(t, 1, writes)
}

// Once started, a gateway's connection never waits on the database: the totals are written
// by the flush, and by Stop.
func TestBudgetWarnings_ACostReportIsHeldUntilTheFlush(t *testing.T) {
	env := newWarningsEnv(t)
	recorder := &recordedCosts{}
	env.svc.costs, env.svc.flush = recorder, time.Hour
	require.NoError(t, env.svc.Start(context.Background()))

	env.svc.HandleCostReport(context.Background(), "gw-1", json.RawMessage(`{"rows":[]}`))
	held, writes := recorder.seen()
	assert.Len(t, held, 1)
	assert.Zero(t, writes)

	require.NoError(t, env.svc.Stop())
	_, writes = recorder.seen()
	assert.Equal(t, 1, writes, "Stop writes what is held")
}

func TestBudgetWarnings_ACostReportOfAnUnknownGatewayIsIgnored(t *testing.T) {
	env := newWarningsEnv(t)
	recorder := &recordedCosts{}
	env.svc.costs = recorder
	env.svc.gateways = &gwrepomocks.GatewayRepositoryMock{
		GetByUUIDFunc: func(string) (*gwmodels.Gateway, error) { return nil, gorm.ErrRecordNotFound },
	}

	env.svc.HandleCostReport(context.Background(), "gw-gone", json.RawMessage(`{"rows":[]}`))

	held, writes := recorder.seen()
	assert.Empty(t, held)
	assert.Zero(t, writes)
}

// A message is written in one transaction.
func TestBudgetWarnings_OneMessageIsOneWrite(t *testing.T) {
	env := newWarningsEnv(t)
	other := supportAgentUsage("10")
	other.UsageUUID = "6e7f3d2b-9a4c-5d58-b2ea-8f3c5d7a1b94"
	other.Usage = map[string]string{"agent": "api-platform/billing-agent"}
	env.svc.HandleUsage(context.Background(), "gw-1", usagePayload(t, supportAgentUsage("80.14"), other))

	require.Len(t, env.usage.RecordCalls(), 1)
	assert.Len(t, env.usage.RecordCalls()[0].Rows, 2)
	assert.Len(t, env.rows, 2)
}

// Once started, usage is recorded by the worker, not on the gateway's connection.
func TestBudgetWarnings_StartedUsageIsRecordedByTheWorker(t *testing.T) {
	env := newWarningsEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	env.svc.flush = 10 * time.Millisecond // the default is longer than this test waits
	require.NoError(t, env.svc.Start(ctx))
	defer func() { require.NoError(t, env.svc.Stop()) }()

	env.svc.HandleUsage(ctx, "gw-1", usagePayload(t, supportAgentUsage("80.14")))
	assert.Eventually(t, func() bool { return len(env.usage.RecordCalls()) == 1 }, 5*time.Second, 10*time.Millisecond)
}

func TestBudgetWarnings_ReportsAreCoalescedAndWrittenOncePerFlush(t *testing.T) {
	env := newWarningsEnv(t)
	env.svc.flush = time.Hour // only Stop writes, so every report below is coalesced
	ctx := context.Background()
	require.NoError(t, env.svc.Start(ctx))

	// Two gateways report the same usage; one lags behind the other.
	for _, spent := range []string{"10", "45.5", "30", "80.14", "79"} {
		env.svc.HandleUsage(ctx, "gw-1", usagePayload(t, supportAgentUsage(spent)))
		env.svc.HandleUsage(ctx, "gw-2", usagePayload(t, supportAgentUsage("12")))
	}
	assert.Empty(t, env.usage.RecordCalls(), "nothing is written before the flush")

	require.NoError(t, env.svc.Stop())
	calls := env.usage.RecordCalls()
	require.Len(t, calls, 1, "ten reports for one usage are one write")
	require.Len(t, calls[0].Rows, 1)
	assert.Equal(t, "80.14", calls[0].Rows[0].Spent, "the highest total reported is written")
	assert.Equal(t, int64(3), calls[0].Rows[0].UnpricedRequests)
}

func TestBudgetWarnings_TotalsAFailedWriteLostAreWrittenByTheNextFlush(t *testing.T) {
	env := newWarningsEnv(t)
	env.svc.flush = time.Hour // flushes are driven by hand below
	ctx := context.Background()
	require.NoError(t, env.svc.Start(ctx))
	defer func() { require.NoError(t, env.svc.Stop()) }()

	written := env.usage.RecordFunc
	env.usage.RecordFunc = func(context.Context, []gwmodels.BudgetUsage, gwrepo.WarnFunc, gwrepo.WarningPublisher) error {
		return errors.New("database unavailable")
	}
	env.svc.HandleUsage(ctx, "gw-1", usagePayload(t, supportAgentUsage("80.14")))
	env.svc.writePending(ctx)
	assert.Empty(t, env.rows, "the write failed")

	// The gateway sends nothing more; the next flush still writes the total.
	env.usage.RecordFunc = written
	env.svc.writePending(ctx)
	row, ok := env.rows[uuid.MustParse("5d6e2c1a-8f3b-5c47-a1d9-7e2b4c6f0a83")]
	require.True(t, ok, "the kept total is written by the next flush")
	assert.Equal(t, "80.14", row.Spent)
}

func TestBudgetWarnings_ANewPeriodDeletesThePastOnes(t *testing.T) {
	env := newWarningsEnv(t)
	type call struct {
		budget uuid.UUID
		before time.Time
	}
	var calls []call
	fail := true
	env.usage.DeletePeriodsBeforeFunc = func(_ context.Context, _ string, budgetID uuid.UUID, before time.Time) (int64, error) {
		calls = append(calls, call{budgetID, before})
		if fail {
			return 0, errors.New("database unavailable")
		}
		return 1, nil
	}
	report := func(period, spent string) {
		u := supportAgentUsage(spent)
		u.PeriodStart = period
		env.svc.HandleUsage(context.Background(), "gw-1", usagePayload(t, u))
	}
	nov := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	dec := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

	report("2026-11-01", "10")
	require.Len(t, calls, 1, "the first write of a period deletes the earlier ones")
	assert.Equal(t, call{env.budget.ID, nov}, calls[0])

	fail = false
	report("2026-11-01", "11")
	require.Len(t, calls, 2, "a failed delete is tried again with the next write")

	report("2026-11-01", "12")
	assert.Len(t, calls, 2, "once per period")

	env.svc.now = func() time.Time { return time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC) }
	report("2026-12-01", "1")
	require.Len(t, calls, 3, "the next period deletes again")
	assert.Equal(t, call{env.budget.ID, dec}, calls[2])

	report("2026-11-01", "13")
	assert.Len(t, calls, 3, "a late report of a past period deletes nothing")
}

func TestBudgetWarnings_SkipsNonCanonicalSpentOnly(t *testing.T) {
	env := newWarningsEnv(t)
	usages := []GatewayUsageEntry{supportAgentUsage("12.5")}
	for i, bad := range nonCanonicalAmounts {
		u := supportAgentUsage(bad)
		u.UsageUUID = uuid.NewString()
		u.Usage = map[string]string{"agent": fmt.Sprintf("api-platform/agent-%d", i)}
		usages = append(usages, u)
	}
	env.svc.HandleUsage(context.Background(), "gw-1", usagePayload(t, usages...))
	env.svc.writePending(context.Background())
	require.Len(t, env.rows, 1, "the rest of the message still applies")
	for _, r := range env.rows {
		assert.Equal(t, "12.5", r.Spent)
	}

	_, err := usageRow(&gwmodels.Budget{}, budgetTestOrg, usages[1])
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "+5")
}

func TestBudgetWarnings_ABadTotalDoesNotReplaceAGoodOne(t *testing.T) {
	env := newWarningsEnv(t)
	good := supportAgentUsage("20")
	bad := supportAgentUsage("1e100")
	env.svc.coalesce(budgetTestOrg, GatewayUsageMessage{Usages: []GatewayUsageEntry{good}})
	env.svc.coalesce(budgetTestOrg, GatewayUsageMessage{Usages: []GatewayUsageEntry{bad}})
	for _, e := range env.svc.pending[budgetTestOrg].usages {
		assert.Equal(t, "20", e.Spent)
	}
}

func TestBudgetWarnings_ARowTheDatabaseRejectsDoesNotHoldBackTheOthers(t *testing.T) {
	data := &pgconn.PgError{Code: "22001", Message: "value too long"}
	rows := []int{1, 2, 3, 4}
	var written, dropped []int
	// 1 is rejected for its data; the connection fails when 3 and 4 are written.
	left := writeIsolating(rows, func(batch []int) error {
		if slices.Contains(batch, 1) {
			return data
		}
		if slices.Contains(batch, 3) || slices.Contains(batch, 4) {
			return errors.New("connection reset by peer")
		}
		written = append(written, batch...)
		return nil
	}, func(r int, _ error) { dropped = append(dropped, r) })
	assert.Equal(t, []int{1}, dropped)
	assert.Equal(t, []int{2}, written)
	assert.Equal(t, []int{3, 4}, left)
}

// A usage with text the database cannot store is skipped; the others of the report are written.
func TestBudgetWarnings_AUsageWithUnstorableTextIsSkipped(t *testing.T) {
	env := newWarningsEnv(t)
	badLabel := supportAgentUsage("10")
	badLabel.UsageUUID = "0193f1c2-0000-7000-8000-0000000000c1"
	badLabel.Usage = map[string]string{"user": "dev\x00ops"}
	badName := supportAgentUsage("10")
	badName.UsageUUID = "0193f1c2-0000-7000-8000-0000000000c2"
	badName.Budget += "\x00"
	// PostgreSQL refuses even to look such a name up, which would hold the whole report.
	env.svc.budgets = &gwrepomocks.BudgetRepositoryMock{
		GetFunc: func(_ context.Context, _, name string) (*gwmodels.Budget, error) {
			if strings.ContainsRune(name, 0) {
				return nil, &pgconn.PgError{Code: "22021"}
			}
			return env.budget, nil
		},
	}

	env.svc.RecordUsage(context.Background(), "gw-1", usagePayload(t, badLabel, badName, supportAgentUsage("80.14")))

	require.Len(t, env.usage.RecordCalls(), 1)
	rows := env.usage.RecordCalls()[0].Rows
	require.Len(t, rows, 1)
	assert.Equal(t, "80.14", rows[0].Spent)
}

// Totals of one usage and period from different sources are kept apart: each source keeps its
// own highest total, and the repository adds them. A gateway without a source is stored as "-".
func TestBudgetWarnings_SourcesAreCoalescedApart(t *testing.T) {
	env := newWarningsEnv(t)
	env.svc.flush = time.Hour // only Stop writes, so every report below is coalesced
	ctx := context.Background()
	require.NoError(t, env.svc.Start(ctx))

	from := func(source, spent string) GatewayUsageEntry {
		u := supportAgentUsage(spent)
		u.Source = source
		return u
	}
	for _, u := range []GatewayUsageEntry{
		from("counter-a", "10"), from("counter-a", "7"), // the second lags
		from("counter-b", "4"), from("", "1"), from("-", "2"), from("counter-a", "12.5"),
	} {
		env.svc.HandleUsage(ctx, "gw-1", usagePayload(t, u))
	}
	require.NoError(t, env.svc.Stop())

	calls := env.usage.RecordCalls()
	require.Len(t, calls, 1)
	spent := map[string]string{}
	for _, r := range calls[0].Rows {
		spent[r.Source] = r.Spent
	}
	assert.Equal(t, map[string]string{"counter-a": "12.5", "counter-b": "4", gwmodels.BudgetUsageNoSource: "2"}, spent,
		"a report without a source and one from the source \"-\" are one source")
}

// A source is 1 to 64 printable characters, as for cost, or none at all; an entry with another
// is skipped and the rest recorded.
func TestBudgetWarnings_ASourceIsOptionalAndChecked(t *testing.T) {
	env := newWarningsEnv(t)
	from := func(source string) GatewayUsageEntry {
		u := supportAgentUsage("1")
		u.UsageUUID = uuid.NewString()
		u.Source = source
		return u
	}

	env.svc.RecordUsage(context.Background(), "gw-1", usagePayload(t,
		from(""), from("7VREZW4ZRTK52ZGQKOUHM7P36C"), from(uuid.NewString()), from(strings.Repeat("a", 64)),
		from(strings.Repeat("a", 65)), from("a\x00b"), from("a\tb")))

	require.Len(t, env.usage.RecordCalls(), 1)
	assert.Len(t, env.usage.RecordCalls()[0].Rows, 4, "the four valid sources are recorded, the three invalid ones skipped")
}

// costTestNow is in November 2026: the kept months are September to November.
var costTestNow = time.Date(2026, 11, 16, 10, 0, 0, 0, time.UTC)

func costRowFor(month time.Month, project, agent, apiKey, user, provider, model, cost string, missing int64) gwmodels.CostUsage {
	dims := map[string]string{}
	for k, v := range map[string]string{
		gwmodels.CostDimProject: project, gwmodels.CostDimAgent: agent, gwmodels.CostDimAPIKey: apiKey,
		gwmodels.CostDimUser: user, gwmodels.CostDimLLMProvider: provider, gwmodels.CostDimModel: model,
	} {
		if v != "" {
			dims[k] = v
		}
	}
	return gwmodels.CostUsage{
		OUID: budgetTestOrg, Month: time.Date(2026, month, 1, 0, 0, 0, 0, time.UTC), CostKey: uuid.New(),
		Dimensions: dims, Cost: cost, MissingPriceRequests: missing,
	}
}

func newCostTestService(rows []gwmodels.CostUsage) (*costService, *gwrepomocks.CostUsageRepositoryMock) {
	repo := &gwrepomocks.CostUsageRepositoryMock{
		SinceFunc: func(_ context.Context, ouID string, from time.Time) ([]gwmodels.CostUsage, error) {
			out := []gwmodels.CostUsage{}
			for _, r := range rows {
				if r.OUID == ouID && !r.Month.Before(from) {
					out = append(out, r)
				}
			}
			return out, nil
		},
		RecordFunc:              func(context.Context, string, []gwmodels.CostUsage) error { return nil },
		DeleteBeforeAllOrgsFunc: func(context.Context, time.Time) (int64, error) { return 0, nil },
	}
	s := NewCostService(repo).(*costService)
	s.now = func() time.Time { return costTestNow }
	return s, repo
}

var costTestRows = []gwmodels.CostUsage{
	costRowFor(time.November, "api-platform", "support-agent", "support-prod", "", "openai", "gpt-4o", "80.14", 3),
	costRowFor(time.October, "api-platform", "support-agent", "support-prod", "", "openai", "gpt-4o", "100", 0),
	costRowFor(time.November, "api-platform", "hotel-booking", "", "", "anthropic", "claude", "20.006", 0),
	costRowFor(time.November, "", "", "", "alice@choreolabs.com", "openai", "gpt-4o", "5", 1),
	costRowFor(time.May, "api-platform", "support-agent", "", "", "openai", "gpt-4o", "999", 0),
}

// costs returns an entry's monthly costs, oldest first.
func costs(e apiv1.CostByGroup) []string {
	out := make([]string, len(e.Monthly))
	for i, m := range e.Monthly {
		out[i] = m.Cost
	}
	return out
}

func TestCostService_OrganizationTotalPerMonth(t *testing.T) {
	s, _ := newCostTestService(costTestRows)
	report, err := s.Costs(context.Background(), budgetTestOrg, "acme", "", nil)
	require.NoError(t, err)
	require.Len(t, report.CostByGroup, 1)
	g := report.CostByGroup[0]
	assert.Equal(t, "acme", *g.Id.Get(), "grouped by organization, the id is its handle")
	assert.Nil(t, g.Project)
	months := []string{}
	for _, m := range g.Monthly {
		months = append(months, m.Month)
	}
	assert.Equal(t, []string{"2026-09", "2026-10", "2026-11"}, months)
	assert.Equal(t, []string{"0", "100.00", "105.146"}, costs(g), "May is older than the kept months; a month without cost is 0")
	assert.Equal(t, "205.146", g.Cost)
	assert.Equal(t, int64(4), g.UnpricedRequests.MissingPrice)
}

func TestCostService_HighestCostFirst(t *testing.T) {
	s, _ := newCostTestService(costTestRows)
	report, err := s.Costs(context.Background(), budgetTestOrg, "acme", "agent", nil)
	require.NoError(t, err)
	require.Len(t, report.CostByGroup, 3)
	first := report.CostByGroup[0]
	assert.Equal(t, "api-platform", *first.Project, "an agent names its project")
	assert.Equal(t, "support-agent", *first.Id.Get())
	assert.Equal(t, "180.14", first.Cost)
	assert.Equal(t, "hotel-booking", *report.CostByGroup[1].Id.Get())
	last := report.CostByGroup[2]
	assert.Nil(t, last.Id.Get(), "requests with no agent are an entry of their own")
	assert.True(t, last.Id.IsSet())
	assert.Equal(t, "5.00", last.Cost)

	body, err := json.Marshal(last)
	require.NoError(t, err)
	assert.Contains(t, string(body), `"id":null`)
}

func TestCostService_ProjectOnlyForAgents(t *testing.T) {
	s, _ := newCostTestService(costTestRows)
	report, err := s.Costs(context.Background(), budgetTestOrg, "acme", "model", nil)
	require.NoError(t, err)
	for _, e := range report.CostByGroup {
		assert.Nil(t, e.Project, "only agent entries name a project")
		body, err := json.Marshal(e)
		require.NoError(t, err)
		assert.NotContains(t, string(body), `"project"`)
	}
}

func TestCostService_Filters(t *testing.T) {
	s, _ := newCostTestService(costTestRows)
	report, err := s.Costs(context.Background(), budgetTestOrg, "acme", "model",
		[]string{"agent:api-platform/support-agent,api-platform/hotel-booking", "llmProvider:openai"})
	require.NoError(t, err)
	require.Len(t, report.CostByGroup, 1, "a comma list is any of them; a repeated filter is AND")
	assert.Equal(t, "gpt-4o", *report.CostByGroup[0].Id.Get())
	assert.Equal(t, "180.14", report.CostByGroup[0].Cost)

	report, err = s.Costs(context.Background(), budgetTestOrg, "acme", "user", []string{"user:alice@choreolabs.com"})
	require.NoError(t, err)
	require.Len(t, report.CostByGroup, 1)
	assert.Equal(t, "alice@choreolabs.com", *report.CostByGroup[0].Id.Get())
}

func TestCostService_RefusesBadQueries(t *testing.T) {
	s, _ := newCostTestService(nil)
	for _, tc := range []struct {
		groupBy string
		filters []string
		field   string
	}{
		{"environment", nil, "groupBy"},
		{"", []string{"environment:production"}, "filter"},
		{"", []string{"project"}, "filter"},
		{"", []string{"project:"}, "filter"},
	} {
		_, err := s.Costs(context.Background(), budgetTestOrg, "acme", tc.groupBy, tc.filters)
		var be *BudgetError
		require.ErrorAs(t, err, &be, "%v", tc)
		assert.Equal(t, httpx.ErrCodeValidation, be.Code)
		assert.Equal(t, tc.field, be.Field)
	}
	report, err := s.Costs(context.Background(), budgetTestOrg, "acme", "project", nil)
	require.NoError(t, err)
	assert.Empty(t, report.CostByGroup, "no costs yet")
	assert.NotNil(t, report.CostByGroup)
}

func TestUSDString_KeepsFractionsOfACent(t *testing.T) {
	for in, want := range map[string]string{
		"1.5": "1.50", "0.0325": "0.0325", "1.045850": "1.04585", "2/3": "0.666667",
		"312.4": "312.40", "104.21": "104.21", "0.025": "0.025", "100": "100.00", "0.000001": "0.000001",
	} {
		r, ok := new(big.Rat).SetString(in)
		require.True(t, ok)
		assert.Equal(t, want, usdString(r), in)
	}
}

// Zero is 0, not 0.00; every other amount has at least two decimals.
func TestUSDString_ZeroHasNoDecimals(t *testing.T) {
	for _, in := range []string{"0", "0.0", "0.00", "-0", "0/5"} {
		r, ok := new(big.Rat).SetString(in)
		require.True(t, ok)
		assert.Equal(t, "0", usdString(r), in)
	}
	assert.Equal(t, "0", usdString(new(big.Rat)))
	tiny, ok := new(big.Rat).SetString("0.0000004")
	require.True(t, ok)
	assert.Equal(t, "0", usdString(tiny), "an amount that rounds to zero at six decimals reads as zero")
}

func TestParseCostFilters_AgentNeedsItsProject(t *testing.T) {
	for _, bad := range []string{"agent:support-agent", "agent:/support-agent", "agent:api-platform/", "agent:api-platform/a,lonely"} {
		_, err := parseCostFilters([]string{bad})
		var be *BudgetError
		require.ErrorAs(t, err, &be, bad)
		assert.Equal(t, "filter", be.Field)
	}
	got, err := parseCostFilters([]string{"agent:api-platform/support-agent,api-platform/billing"})
	require.NoError(t, err)
	assert.Equal(t, []string{"api-platform/support-agent", "api-platform/billing"}, got[0].values)
}

func TestCostRow_PacksFixedFieldsIntoDimensions(t *testing.T) {
	row, err := costRow(budgetTestOrg, GatewayCostUsage{
		Source: "redis-1", Month: "2026-11-01", CostKey: uuid.New().String(), Project: " api-platform ", Agent: "support-agent",
		APIKey: "k1", User: "alice@choreolabs.com", LLMProvider: "openai", Model: "  ", Cost: "1",
	})
	require.NoError(t, err)
	assert.Equal(t, map[string]string{
		"project": "api-platform", "agent": "support-agent", "apiKey": "k1", "user": "alice@choreolabs.com", "llmProvider": "openai",
	}, row.Dimensions, "blank model is dropped, values are trimmed")
	assert.Equal(t, "redis-1", row.Source, "the source is a column, not a dimension")
	assert.LessOrEqual(t, len(row.Dimensions), gwmodels.MaxCostDimensions)
	for k := range row.Dimensions {
		assert.Contains(t, gwmodels.CostDimensionKeys, k)
	}

	_, err = costRow(budgetTestOrg, GatewayCostUsage{Source: "redis-1", Month: "2026-11-01", CostKey: uuid.New().String(), LLMProvider: " ", Cost: "1"})
	assert.ErrorContains(t, err, "llmProvider", "a row needs a provider")
}

func TestCostDimension_WhitelistCoversEveryGroupType(t *testing.T) {
	for _, typ := range costGroupTypes {
		if typ == costByOrganization {
			continue
		}
		assert.Contains(t, gwmodels.CostDimensionKeys, costDimension[typ], typ)
		assert.Equal(t, typ, costDimension[typ], "the JSON key is the REST name")
	}
	assert.Equal(t, "", costValue(gwmodels.CostUsage{Dimensions: map[string]string{"x": "y"}}, "x"))
}

func TestCostService_AgentWithoutProjectKeyAndAbsentGroupID(t *testing.T) {
	rows := []gwmodels.CostUsage{
		costRowFor(time.November, "", "solo", "", "", "openai", "", "2", 0),
		costRowFor(time.November, "p", "", "", "", "openai", "", "1", 0),
	}
	s, _ := newCostTestService(rows)
	report, err := s.Costs(context.Background(), budgetTestOrg, "acme", "agent", nil)
	require.NoError(t, err)
	require.Len(t, report.CostByGroup, 2)
	assert.Equal(t, "solo", *report.CostByGroup[0].Id.Get())
	assert.Nil(t, report.CostByGroup[0].Project)
	assert.Nil(t, report.CostByGroup[1].Id.Get(), "no agent key: id null")
	report, err = s.Costs(context.Background(), budgetTestOrg, "acme", "model", nil)
	require.NoError(t, err)
	require.Len(t, report.CostByGroup, 1)
	assert.Nil(t, report.CostByGroup[0].Id.Get())
}

var nonCanonicalAmounts = []string{
	"+5", "1/3", "0x10", "1e100", " 5", "5 ", "5.", ".5", "-1", "00.5", "", "1.1234567890123", "NaN", "Inf",
	"1_0", "٣", strings.Repeat("9", 33),
}

func TestIsCanonicalAmount(t *testing.T) {
	for _, ok := range []string{"0", "5", "80.14", "0.000001", "1.123456789012", strings.Repeat("9", 32), "10"} {
		assert.True(t, gwutil.IsCanonicalAmount(ok), ok)
	}
	for _, bad := range nonCanonicalAmounts {
		assert.False(t, gwutil.IsCanonicalAmount(bad), "%q", bad)
	}
}

func TestCostRow_NeverEchoesAnInvalidAmount(t *testing.T) {
	_, err := costRow(budgetTestOrg, GatewayCostUsage{Source: "redis-1", Month: "2026-11-01", CostKey: uuid.NewString(), LLMProvider: "openai", Cost: "+5"})
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "+5", "the value is never echoed")
}

// A page never reaches outside the list, however large the offset and the limit.
func TestPageBounds(t *testing.T) {
	const largest = int32(2147483647)
	tests := []struct {
		name                 string
		offset, limit, total int32
		wantStart, wantEnd   int32
	}{
		{"the first page", 0, 20, 50, 0, 20},
		{"a last page that is not full", 40, 20, 50, 40, 50},
		{"an offset at the end", 50, 20, 50, 50, 50},
		{"an offset past the end", 60, 20, 50, 50, 50},
		{"an empty list", 0, 20, 0, 0, 0},
		{"the largest offset over an empty list", largest, 1, 0, 0, 0},
		{"the largest offset over one entry", largest, 1, 1, 1, 1},
		{"the largest limit", 0, largest, 3, 0, 3},
		{"the largest offset and limit", largest, largest, 5, 5, 5},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			start, end := pageBounds(tc.offset, tc.limit, tc.total)
			assert.Equal(t, tc.wantStart, start)
			assert.Equal(t, tc.wantEnd, end)
		})
	}
}

// twoProjectChannels answers as the core does for channels available to the projects shop and
// payments only.
type twoProjectChannels struct{ notifyv1.Notifier }

func (twoProjectChannels) Unusable(_ context.Context, _, project string, names []string) ([]notifyv1.Unusable, error) {
	if project == "shop" || project == "payments" {
		return []notifyv1.Unusable{}, nil
	}
	var out []notifyv1.Unusable
	for _, name := range names {
		out = append(out, notifyv1.Unusable{Name: name})
	}
	return out, nil
}

// A warning of a budget counting several projects belongs to none of them, unless the limit is
// split by project or agent, so only such a budget may name a channel limited to projects.
func TestCheckChannels_ProjectChannelsNeedAProjectToWarnFor(t *testing.T) {
	shop, payments := "shop", "payments"
	tests := []struct {
		name     string
		split    string
		projects []*string
		accepted bool
	}{
		{"one project", "", []*string{&shop}, true},
		{"two projects, one shared limit", "", []*string{&shop, &payments}, false},
		{"two projects, split by API key", "apiKey", []*string{&shop, &payments}, false},
		{"two projects, split by project", budgetTypeProject, []*string{&shop, &payments}, true},
		{"two projects, split by agent", budgetTypeAgent, []*string{&shop, &payments}, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &gwmodels.BudgetConfig{Warnings: &gwmodels.BudgetWarnings{Channels: []string{"team-chat"}}}
			for _, p := range tc.projects {
				cfg.Filters = append(cfg.Filters, gwmodels.BudgetFilter{Type: budgetTypeProject, ID: p})
			}
			if tc.split != "" {
				cfg.Limit.SplitBy = &gwmodels.BudgetSplit{Type: tc.split}
			}
			s := &budgetService{channels: twoProjectChannels{}}

			// Only the channel check is left: the filters are not looked up here.
			err := s.checkEditableReferences(context.Background(), budgetTestOrg, cfg)

			if tc.accepted {
				assert.NoError(t, err)
				return
			}
			var refused *BudgetError
			require.ErrorAs(t, err, &refused)
			assert.Equal(t, "spec.warnings.channels[0]", refused.Field)
		})
	}
}

// An entry that cannot be stored does not change a total that is waiting to be written.
func TestCoalesce_AnInvalidEntryLeavesThePendingTotalAlone(t *testing.T) {
	env := newWarningsEnv(t)
	good := supportAgentUsage("85")
	bad := supportAgentUsage("84")
	bad.Usage = map[string]string{"agent": "api-platform/\x00"}

	env.svc.coalesce(budgetTestOrg, GatewayUsageMessage{Usages: []GatewayUsageEntry{good}})
	env.svc.coalesce(budgetTestOrg, GatewayUsageMessage{Usages: []GatewayUsageEntry{bad}})

	pending := env.svc.pending[budgetTestOrg].usages
	require.Len(t, pending, 1)
	for _, u := range pending {
		assert.Equal(t, "85", u.Spent)
		assert.Equal(t, good.Usage, u.Usage)
	}
}

// Two thresholds that round to the same cent are two warnings.
func TestWarningNotice_ThresholdsInTheSameCentKeepTheirOwnIDs(t *testing.T) {
	b := &gwmodels.Budget{
		ID: uuid.New(), Name: "tiny", OrgID: budgetTestOrg,
		Configuration: gwmodels.BudgetConfig{Limit: gwmodels.BudgetLimit{Amount: "0.05", Period: "month"}},
	}
	row := gwmodels.BudgetUsage{BudgetUsageID: uuid.New(), PeriodStart: budgetTestNow}
	at := func(percent int64) *big.Rat { return new(big.Rat).Mul(big.NewRat(5, 100), big.NewRat(percent, 100)) }

	half := warningNotice(b, row, 50, at(50), at(60))
	more := warningNotice(b, row, 51, at(51), at(60))

	assert.NotEqual(t, half.ID, more.ID)
	assert.True(t, strings.HasSuffix(half.ID, ":0.025"), half.ID)
	assert.True(t, strings.HasSuffix(more.ID, ":0.0255"), more.ID)
}

// A stored write is answered even when its spend cannot be read.
func TestBudgetService_ASavedBudgetIsAnsweredWhenItsSpendCannotBeRead(t *testing.T) {
	s := &budgetService{
		usageRepo: &gwrepomocks.BudgetUsageRepositoryMock{
			ForBudgetsFunc: func(context.Context, string, []uuid.UUID) ([]gwmodels.BudgetUsage, error) {
				return nil, errors.New("database unavailable")
			},
		},
		now: func() time.Time { return budgetTestNow },
	}
	saved := &gwmodels.Budget{
		ID: uuid.New(), Name: "team-cap", OrgName: budgetTestOrgName,
		Configuration: gwmodels.BudgetConfig{Limit: gwmodels.BudgetLimit{Amount: "100", Period: "month"}},
	}

	got := s.committed(context.Background(), budgetTestOrg, saved)

	require.NotNil(t, got)
	assert.Equal(t, "team-cap", got.Metadata.Name)
	require.NotNil(t, got.Status)
	assert.Nil(t, got.Status.CurrentPeriod)
}

// The agent filter lists the budgets that count the agent.
func TestBudgetCountsAgent_ProjectFiltersAndExemptions(t *testing.T) {
	shop, billing, bot := "shop", "billing", "checkout"
	named := gwmodels.BudgetFilter{Type: budgetTypeAgent, Project: &shop, ID: &bot}
	project := func(id *string) gwmodels.BudgetFilter { return gwmodels.BudgetFilter{Type: budgetTypeProject, ID: id} }
	tests := []struct {
		name string
		cfg  gwmodels.BudgetConfig
		want bool
	}{
		{"named", gwmodels.BudgetConfig{Filters: []gwmodels.BudgetFilter{named}}, true},
		{"named, in its project", gwmodels.BudgetConfig{Filters: []gwmodels.BudgetFilter{project(&shop), named}}, true},
		{"named, but the project filter is another", gwmodels.BudgetConfig{Filters: []gwmodels.BudgetFilter{project(&billing), named}}, false},
		{"its project, but the agent is exempt", gwmodels.BudgetConfig{
			Filters:    []gwmodels.BudgetFilter{project(&shop)},
			Exemptions: []gwmodels.BudgetExemption{{Type: budgetTypeAgent, Project: &shop, ID: &bot}},
		}, false},
		{"its project, but the project is exempt", gwmodels.BudgetConfig{
			Filters:    []gwmodels.BudgetFilter{named},
			Exemptions: []gwmodels.BudgetExemption{{Type: budgetTypeProject, ID: &shop}},
		}, false},
	}
	for _, tc := range tests {
		assert.Equal(t, tc.want, budgetCountsAgent(&tc.cfg, shop, bot), tc.name)
	}
}

// The org id is the one annotation a Budget carries: another one would be dropped unseen.
func TestBudgetFromKind_RefusesAnUnknownAnnotation(t *testing.T) {
	annotations := map[string]string{AnnotationOrgID: "acme", "example.com/owner": "finance"}
	kind := apiv1.Budget{
		ApiVersion: budgetAPIVersion, Kind: gwmodels.KindBudget,
		Metadata: apiv1.BudgetMetadata{Name: "team-cap", Annotations: &annotations},
	}

	_, err := budgetFromKind(kind)

	var refused *BudgetError
	require.ErrorAs(t, err, &refused)
	assert.Equal(t, "metadata.annotations", refused.Field)
}

func TestSameBudgetFilters_IgnoresOrder(t *testing.T) {
	a, b := "payments", "ci-key"
	project := gwmodels.BudgetFilter{Type: budgetTypeProject, ID: &a}
	key := gwmodels.BudgetFilter{Type: "apiKey", ID: &b}

	assert.True(t, sameBudgetFilters([]gwmodels.BudgetFilter{key, project}, []gwmodels.BudgetFilter{project, key}))
	assert.True(t, sameBudgetFilters(nil, []gwmodels.BudgetFilter{}))
	assert.False(t, sameBudgetFilters([]gwmodels.BudgetFilter{project}, []gwmodels.BudgetFilter{key}))
	assert.False(t, sameBudgetFilters([]gwmodels.BudgetFilter{project, project}, []gwmodels.BudgetFilter{project, key}))
}

// Nothing may follow the JSON value of a price file or of a CSV cell.
func TestJSONInputs_RefuseContentAfterTheValue(t *testing.T) {
	file := `{"gpt-4o": {"input_cost_per_token": 0.000001, "output_cost_per_token": 0.000002}}`
	_, err := SanitizePricing([]byte(file + "\n"))
	require.NoError(t, err)
	for _, trailing := range []string{" junk", " {}", "}"} {
		_, err := SanitizePricing([]byte(file + trailing))
		assert.Error(t, err, trailing)
	}

	var list []string
	require.NoError(t, decodeCSVJSON(`["a"] `, &list))
	assert.Error(t, decodeCSVJSON(`[] trailing`, &list))
}

// The bound on a price is exact.
func TestPricePerMillion_RefusesAPriceJustOverTheBound(t *testing.T) {
	assert.NotNil(t, pricePerMillion(json.Number("1000")))
	assert.Nil(t, pricePerMillion(json.Number("1000.00000000000001")))
}

// Requests without an agent are one group, so it names no project.
func TestCostGroupOf_TheGroupWithoutAnAgentHasNoProject(t *testing.T) {
	row := costRowFor(time.November, "shop", "", "", "", "openai", "gpt-4o", "1", 0)

	id, project := costGroupOf(row, costByAgent, "acme")

	assert.Nil(t, id)
	assert.Nil(t, project)
}

// A gateway deleted since it authenticated is not found, not a server error.
func TestBudgetGateways_AGatewayThatIsGoneIsNotFound(t *testing.T) {
	g := NewBudgetGateways(nil, &gwrepomocks.GatewayRepositoryMock{
		GetByUUIDFunc: func(string) (*gwmodels.Gateway, error) { return nil, gorm.ErrRecordNotFound },
	}, nil)

	_, err := g.ForGatewayID(context.Background(), budgetTestOrg, "gw-1")

	assert.ErrorIs(t, err, gwerr.ErrGatewayNotFound)
}

// The audit record of a price file keeps what changed.
func TestAuditSchema_PricingPushKeepsItsCounts(t *testing.T) {
	for _, action := range gwaudit.Actions {
		if action.Name == "gateway:push_pricing" {
			assert.Contains(t, action.Details, "updatedCount")
			return
		}
	}
	t.Fatal("gateway:push_pricing is not declared")
}

// A CSV update that lists the same filters in another order changes none of them.
func TestImportUpdateRefusal_IgnoresTheFiltersOrder(t *testing.T) {
	project, key := "payments", "ci-key"
	budget := func(filters ...gwmodels.BudgetFilter) *gwmodels.Budget {
		return &gwmodels.Budget{Configuration: gwmodels.BudgetConfig{
			Limit: gwmodels.BudgetLimit{Amount: "100", Period: "month"}, Filters: filters,
		}}
	}
	byProject := gwmodels.BudgetFilter{Type: budgetTypeProject, ID: &project}
	byKey := gwmodels.BudgetFilter{Type: "apiKey", ID: &key}

	_, refused := importUpdateRefusal(budget(byKey, byProject), budget(byProject, byKey))
	assert.Empty(t, refused)
	_, refused = importUpdateRefusal(budget(byKey, byProject), budget(byProject))
	assert.NotEmpty(t, refused, "a filter less is a change")
}

// canceledUnseen is a canceled context whose Done channel never fires, so that the worker takes
// its stop branch with a canceled parent, as it may when both happen at once.
type canceledUnseen struct{ context.Context }

func (canceledUnseen) Err() error            { return context.Canceled }
func (canceledUnseen) Done() <-chan struct{} { return nil }

// Stopping after the parent was canceled still writes what is pending.
func TestBudgetWarnings_StopWritesAfterTheParentIsCanceled(t *testing.T) {
	env := newWarningsEnv(t)
	env.svc.flush = time.Hour // only Stop writes
	record := env.usage.RecordFunc
	var writeErr error
	env.usage.RecordFunc = func(ctx context.Context, rows []gwmodels.BudgetUsage, warn gwrepo.WarnFunc, publish gwrepo.WarningPublisher) error {
		writeErr = ctx.Err()
		return record(ctx, rows, warn, publish)
	}
	require.NoError(t, env.svc.Start(canceledUnseen{context.Background()}))
	env.svc.HandleUsage(context.Background(), "gw-1", usagePayload(t, supportAgentUsage("12")))

	require.NoError(t, env.svc.Stop())

	require.Len(t, env.usage.RecordCalls(), 1)
	assert.NoError(t, writeErr, "written on a context that is still live")
}

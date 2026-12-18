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
	"maps"
	"math"
	"math/big"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/notifyv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwaudit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwconfig"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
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
	imports   *gwrepomocks.GatewayImportRepositoryMock
	// copies and refused are what the import repository holds, by budget ID and by name.
	copies  map[uuid.UUID][]gwmodels.ImportedBudgetCopy
	refused map[string][]uuid.UUID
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
	env.imports = &gwrepomocks.GatewayImportRepositoryMock{
		BudgetCopiesFunc: func(context.Context, *gorm.DB, string, []uuid.UUID) (map[uuid.UUID][]gwmodels.ImportedBudgetCopy, error) {
			return env.copies, nil
		},
		RefusedBudgetGatewaysFunc: func(context.Context, string, []string) (map[string][]uuid.UUID, error) {
			return env.refused, nil
		},
	}
	env.svc = NewBudgetWarningService(budgets, usage, gateways, env.imports, nil, &failingNotifier{env: env}, gwconfig.Settings{})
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
	return []notifyv1.Unusable{}, nil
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
	noKeys := &gwrepomocks.APIKeyRepositoryMock{
		ListPermanentByArtifactKindsFunc: func(string, []string) ([]gwmodels.StoredAPIKey, error) {
			return []gwmodels.StoredAPIKey{}, nil
		},
	}
	s := NewCostService(repo, noKeys, keyTestCore(), providerKeyPerms()).(*costService)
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
		out = append(out, notifyv1.Unusable{Handle: name})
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
	var wait time.Duration
	env.usage.RecordFunc = func(ctx context.Context, rows []gwmodels.BudgetUsage, warn gwrepo.WarnFunc, publish gwrepo.WarningPublisher) error {
		writeErr = ctx.Err()
		if deadline, ok := ctx.Deadline(); ok {
			wait = time.Until(deadline)
		}
		return record(ctx, rows, warn, publish)
	}
	require.NoError(t, env.svc.Start(canceledUnseen{context.Background()}))
	env.svc.HandleUsage(context.Background(), "gw-1", usagePayload(t, supportAgentUsage("12")))

	require.NoError(t, env.svc.Stop())

	require.Len(t, env.usage.RecordCalls(), 1)
	assert.NoError(t, writeErr, "written on a context that is still live")
	assert.Positive(t, wait, "the final write has a deadline")
	assert.Less(t, wait, 10*time.Second, "within the 10 s the module host waits for a stopping worker")
}

const budgetTestProjectID = "0193f1c2-0000-7000-8000-0000000000a1"

func budgetI32(v int32) *int32 { return &v }

// Gateways identify consumers by token claims (attributes) today.
const (
	budgetGroupExpr = `'research' in request.Auth.Claims["groups"]`
	budgetEmailExpr = `request.Auth.Claims["email"]`
	budgetAdminExpr = `request.Auth.Claims["role"] == "admin"`
)

// recordingSender records the budgets sent to gateways.
type recordingSender struct {
	sent []string
	// last is the budget most recently sent, as the gateways got it.
	last gwmodels.Budget
}

func (r *recordingSender) SendBudget(_ context.Context, b *gwmodels.Budget, created bool) {
	event := "updated"
	if created {
		event = "created"
	}
	r.sent = append(r.sent, event+":"+b.Name+":"+b.Configuration.Status)
	r.last = *b
}

func (r *recordingSender) SendBudgetDeleted(_ context.Context, b *gwmodels.Budget) {
	r.sent = append(r.sent, "deleted:"+b.Name)
}

// budgetTestRequest is an example payload.
func budgetTestRequest() budgetRequest {
	return budgetRequest{
		Name:        "api-platform-per-agent-openai",
		DisplayName: strPtr("API Platform, per agent on OpenAI"),
		Description: strPtr("Every agent in API Platform gets $100 a month on OpenAI."),
		Limit: apiv1.BudgetLimit{
			Amount: "100.00", Period: "month", Action: "block",
			SplitBy: &apiv1.BudgetSplit{Type: "attribute", Expression: strPtr(budgetEmailExpr)},
		},
		Filters: []apiv1.BudgetFilter{
			{Type: "llmProvider", Id: strPtr("openai")},
			{Type: "attribute", Expression: strPtr(budgetGroupExpr)},
		},
		Exemptions: []apiv1.BudgetExemption{{Type: "attribute", Expression: strPtr(budgetAdminExpr)}},
		Warnings:   &apiv1.BudgetWarnings{Thresholds: []int32{80, 100}, Channels: []string{"finance-email"}},
	}
}

type budgetTestEnv struct {
	svc     BudgetService
	usage   []gwmodels.BudgetUsage
	budgets *gwrepomocks.BudgetRepositoryMock
	apiKeys *gwrepomocks.APIKeyRepositoryMock
	created []gwmodels.Budget
	store   map[string]gwmodels.Budget
	sender  *recordingSender
	// channels are the organization's notification channels: finance-email for the whole
	// organization, platform-slack for project api-platform only.
	channels testChannels
	// channelAccess is whether the caller holds events:read; it starts true.
	channelAccess bool
}

// testChannels stands in for notifications/v1's channel check.
type testChannels struct{}

func (testChannels) Notify(context.Context, *gorm.DB, notifyv1.Notification) error { return nil }

func (testChannels) Unusable(_ context.Context, _, project string, names []string) ([]notifyv1.Unusable, error) {
	var out []notifyv1.Unusable
	for _, name := range names {
		switch {
		case name == "finance-email":
		case name == "platform-slack" && project == "api-platform":
		case name == "platform-slack":
			out = append(out, notifyv1.Unusable{Handle: name})
		default:
			out = append(out, notifyv1.Unusable{Handle: name, Missing: true})
		}
	}
	return out, nil
}

// newBudgetTestEnv has: provider openai, proxy support-proxy, project api-platform with
// agent hotel-booking, an org-wide channel and a channel for
// project api-platform only.
// asKind is a request as the Budget kind the API takes.
func asKind(req budgetRequest) apiv1.Budget {
	kind := apiv1.Budget{
		ApiVersion: budgetAPIVersion, Kind: gwmodels.KindBudget, Metadata: apiv1.BudgetMetadata{Name: req.Name},
		Spec: apiv1.BudgetSpec{
			DisplayName: req.DisplayName, Description: req.Description, Status: req.Status, Limit: req.Limit,
			Filters: req.Filters, Exemptions: req.Exemptions, Warnings: req.Warnings, BudgetKey: req.Key,
		},
	}
	annotations := map[string]string{}
	if req.OrgId != nil {
		annotations[AnnotationOrgID] = *req.OrgId
	}
	if len(annotations) > 0 {
		kind.Metadata.Annotations = &annotations
	}
	kind.Metadata.Labels = req.Labels
	return kind
}

func (e *budgetTestEnv) create(ctx context.Context, ouID, createdBy string, req budgetRequest) (*apiv1.Budget, error) {
	return e.svc.Create(ctx, ouID, createdBy, asKind(req))
}

// update sends the stored budget as a kind with the update's editable fields, as a client
// that GETs the budget and PUTs it back would.
func (e *budgetTestEnv) update(ctx context.Context, ouID, name string, u budgetUpdateRequest) (*apiv1.Budget, error) {
	current, err := e.svc.Get(ctx, ouID, name)
	if err != nil {
		return nil, err
	}
	kind := *current
	kind.Status = nil
	kind.Spec.DisplayName, kind.Spec.Description, kind.Spec.Status = u.DisplayName, u.Description, u.Status
	kind.Spec.Limit.Amount, kind.Spec.Limit.Action, kind.Spec.Limit.BlockAt = u.Limit.Amount, u.Limit.Action, u.Limit.BlockAt
	kind.Spec.Exemptions, kind.Spec.Warnings = u.Exemptions, u.Warnings
	return e.svc.Update(ctx, ouID, name, kind)
}

func newBudgetTestEnv(t *testing.T) *budgetTestEnv {
	t.Helper()
	env := &budgetTestEnv{store: map[string]gwmodels.Budget{}, sender: &recordingSender{}, channelAccess: true}
	env.budgets = &gwrepomocks.BudgetRepositoryMock{
		CreateForControlPlaneFunc: func(_ context.Context, b *gwmodels.Budget, name string) error {
			if name == "taken" {
				return gwerr.ErrBudgetAlreadyExists
			}
			b.ID, b.Name = uuid.New(), name
			b.CreatedAt = time.Date(2026, 11, 14, 9, 0, 0, 0, time.UTC)
			b.UpdatedAt = b.CreatedAt
			env.created = append(env.created, *b)
			env.store[name] = *b
			return nil
		},
		GetFunc: func(_ context.Context, _, name string) (*gwmodels.Budget, error) {
			b, ok := env.store[name]
			if !ok {
				return nil, gwerr.ErrBudgetNotFound
			}
			return &b, nil
		},
		UpdateFunc: func(_ context.Context, b *gwmodels.Budget) error {
			b.UpdatedAt = b.CreatedAt.Add(time.Hour)
			env.store[b.Name] = *b
			return nil
		},
		DeleteFunc: func(_ context.Context, _, name string) error {
			delete(env.store, name)
			return nil
		},
		CreateManyForControlPlaneFunc: func(_ context.Context, bs []*gwmodels.Budget, names []string, updates []*gwmodels.Budget) error {
			for i := range bs {
				if _, ok := env.store[names[i]]; ok {
					return &gwrepo.BudgetNameTakenError{Name: names[i]}
				}
			}
			for i, b := range bs {
				b.ID, b.Name = uuid.New(), names[i]
				b.CreatedAt = time.Date(2026, 11, 14, 9, 0, 0, 0, time.UTC)
				b.UpdatedAt = b.CreatedAt
				env.created = append(env.created, *b)
				env.store[names[i]] = *b
			}
			for _, b := range updates {
				env.store[b.Name] = *b
			}
			return nil
		},
		TakenNamesFunc: func(_ context.Context, _ string, names []string) ([]string, error) {
			taken := []string{}
			for _, n := range names {
				if _, ok := env.store[n]; ok || n == "taken" || n == "openai" {
					taken = append(taken, n)
				}
			}
			return taken, nil
		},
		ListFunc: func(context.Context, string) ([]gwmodels.Budget, error) {
			out := []gwmodels.Budget{}
			for _, n := range slices.Sorted(maps.Keys(env.store)) {
				out = append(out, env.store[n])
			}
			return out, nil
		},
	}
	artifacts := &gwrepomocks.ArtifactRepositoryMock{
		ExistsFunc: func(kind, handle, _ string) (bool, error) {
			return kind == gwmodels.KindLLMProvider && handle == "openai", nil
		},
	}
	core := &gwtest.Core{
		GetEnvironmentFunc: keyTestEnv,
		GetProjectFunc: func(_ context.Context, _, name string) (*modkit.Project, error) {
			if name != "api-platform" && name != "billing" {
				return nil, modkit.ErrNotFound
			}
			return &modkit.Project{ID: budgetTestProjectID, Name: name}, nil
		},
		GetOrgFunc: func(_ context.Context, id string) (modkit.Org, error) {
			return modkit.Org{ID: id, Handle: budgetTestOrgName}, nil
		},
		GetAgentFunc: func(_ context.Context, _, project, name string) (*modkit.Agent, error) {
			if (project != "api-platform" || name != "hotel-booking") && (project != "billing" || name != "invoice-bot") {
				return nil, modkit.ErrNotFound
			}
			return &modkit.Agent{Name: name}, nil
		},
	}
	apiKeys := &gwrepomocks.APIKeyRepositoryMock{
		ListPermanentByArtifactKindsFunc: func(_ string, kinds []string) ([]gwmodels.StoredAPIKey, error) {
			if !slices.Equal(kinds, budgetAPIKeyKinds()) && !slices.Equal(kinds, []string{gwmodels.KindLLMProvider}) {
				return nil, errors.New("unexpected kinds")
			}
			return []gwmodels.StoredAPIKey{{Name: "ci-pipeline"}, {Name: "team-alpha-key"}}, nil
		},
	}
	usageRepo := &gwrepomocks.BudgetUsageRepositoryMock{
		ForBudgetFunc: func(_ context.Context, _ string, id uuid.UUID) ([]gwmodels.BudgetUsage, error) {
			out := []gwmodels.BudgetUsage{}
			for _, u := range env.usage {
				if u.BudgetID == id {
					out = append(out, u)
				}
			}
			return out, nil
		},
		ForBudgetsFunc: func(_ context.Context, _ string, ids []uuid.UUID) ([]gwmodels.BudgetUsage, error) {
			out := []gwmodels.BudgetUsage{}
			for _, u := range env.usage {
				for _, id := range ids {
					if u.BudgetID == id {
						out = append(out, u)
					}
				}
			}
			return out, nil
		},
	}
	env.apiKeys = apiKeys
	perms := NewPermissions()
	perms.Use(func(_ context.Context, perm string) bool {
		// Lists provider keys, which are the two names the key repository returns.
		return perm == "llm_provider_gateway:api_key_manage" || (perm == "events:read" && env.channelAccess)
	})
	env.svc = NewBudgetService(env.budgets, &gwrepomocks.GatewayImportRepositoryMock{}, &gwrepomocks.GatewayRepositoryMock{}, artifacts, apiKeys, core, env.sender, usageRepo, env.channels, perms)
	env.svc.(*budgetService).now = func() time.Time { return budgetTestNow }
	return env
}

func TestBudgetService_CreateStoresTheBudgetKindWithDefaults(t *testing.T) {
	env := newBudgetTestEnv(t)
	resp, err := env.create(context.Background(), budgetTestOrg, "alice", budgetTestRequest())
	require.NoError(t, err)

	require.Len(t, env.created, 1)
	b := env.created[0]
	assert.Equal(t, budgetTestOrg, b.OrgID)
	assert.Equal(t, "alice", b.CreatedBy)
	stored, err := json.Marshal(b.Configuration)
	require.NoError(t, err)
	assert.JSONEq(t, `{
		"displayName": "API Platform, per agent on OpenAI",
		"description": "Every agent in API Platform gets $100 a month on OpenAI.",
		"status": "active",
		"limit": {
			"amount": "100.00", "period": "month", "action": "block", "blockAt": 100,
			"splitBy": {"type": "attribute", "expression": "request.Auth.Claims[\"email\"]"}
		},
		"filters": [
			{"type": "llmProvider", "id": "openai"},
			{"type": "attribute", "expression": "'research' in request.Auth.Claims[\"groups\"]"}
		],
		"exemptions": [{"type": "attribute", "expression": "request.Auth.Claims[\"role\"] == \"admin\""}],
		"warnings": {"thresholds": [80, 100], "channels": ["finance-email"]}
	}`, string(stored), "the Budget spec, with defaults filled in")

	assert.Equal(t, []string{"finance-email"}, resp.Spec.Warnings.Channels, "stored and returned by name")
	assert.Equal(t, "api-platform-per-agent-openai", resp.Metadata.Name)
	assert.Equal(t, "active", *resp.Spec.Status)
	assert.Equal(t, int32(100), *resp.Spec.Limit.BlockAt)
	assert.Equal(t, "alice", *resp.Status.CreatedBy)
	assert.Equal(t, b.CreatedAt, resp.Status.CreatedAt)
	out, err := json.Marshal(resp)
	require.NoError(t, err)
	assert.Contains(t, string(out), `"currentPeriod":{"periodStart":"2026-11-01","spent":"0","unpricedRequests":0}`,
		"a new budget has spent nothing this month")
}

func TestBudgetService_CreateAllowsAMinimalBudget(t *testing.T) {
	env := newBudgetTestEnv(t)
	resp, err := env.create(context.Background(), budgetTestOrg, "", budgetRequest{
		Name: "org-monthly", DisplayName: strPtr("Org monthly"),
		Limit: apiv1.BudgetLimit{Amount: "5000", Period: "month", Action: "allow"},
	})
	require.NoError(t, err)
	assert.Nil(t, resp.Spec.Limit.BlockAt, "blockAt is for block only")
	assert.Empty(t, resp.Spec.Filters)
	assert.NotNil(t, resp.Spec.Filters, "filters is always a list")
	assert.Nil(t, resp.Spec.Limit.SplitBy, "no splitBy: one shared limit")
	assert.Nil(t, resp.Status.CreatedBy)
}

func TestBudgetService_CreateRefusesInvalidPayloads(t *testing.T) {
	tests := []struct {
		name  string
		edit  func(*budgetRequest)
		code  string
		field string
	}{
		{"bad name", func(r *budgetRequest) { r.Name = "Team A" }, httpx.ErrCodeValidation, "metadata.name"},
		{"long display name", func(r *budgetRequest) { r.DisplayName = strPtr(strings.Repeat("x", 256)) }, httpx.ErrCodeValidation, "spec.displayName"},
		{"zero amount", func(r *budgetRequest) { r.Limit.Amount = "0.00" }, httpx.ErrCodeValidation, "spec.limit.amount"},
		{"three decimals", func(r *budgetRequest) { r.Limit.Amount = "1.005" }, httpx.ErrCodeValidation, "spec.limit.amount"},
		{"exponent amount", func(r *budgetRequest) { r.Limit.Amount = "1e1000000" }, httpx.ErrCodeValidation, "spec.limit.amount"},
		{"filter expression does not compile", func(r *budgetRequest) {
			r.Filters[1].Expression = strPtr("request.Headers[")
		}, gwerr.ErrCodeInvalidExpression, "spec.filters[1].expression"},
		{"filter expression returns a string", func(r *budgetRequest) {
			r.Filters[1].Expression = strPtr("'research'")
		}, gwerr.ErrCodeInvalidExpression, "spec.filters[1].expression"},
		{"splitBy expression returns bool", func(r *budgetRequest) {
			r.Limit.SplitBy.Expression = strPtr("1 == 1")
		}, gwerr.ErrCodeInvalidExpression, "spec.limit.splitBy.expression"},
		{"splitBy expression does not compile", func(r *budgetRequest) {
			r.Limit.SplitBy.Expression = strPtr("request.Auth.Claims[")
		}, gwerr.ErrCodeInvalidExpression, "spec.limit.splitBy.expression"},
		{"exemption expression does not compile", func(r *budgetRequest) {
			r.Exemptions[0].Expression = strPtr("request.Auth.Subject ==")
		}, gwerr.ErrCodeInvalidExpression, "spec.exemptions[0].expression"},
		{"long filter expression", func(r *budgetRequest) {
			r.Filters[1].Expression = strPtr("true || " + strings.Repeat("x", maxBudgetExpression))
		}, httpx.ErrCodeValidation, "spec.filters[1].expression"},
		{"long splitBy expression", func(r *budgetRequest) {
			r.Limit.SplitBy.Expression = strPtr("'x' + " + strings.Repeat("x", maxBudgetExpression))
		}, httpx.ErrCodeValidation, "spec.limit.splitBy.expression"},
		{"long exemption expression", func(r *budgetRequest) {
			r.Exemptions[0].Expression = strPtr("true || " + strings.Repeat("x", maxBudgetExpression))
		}, httpx.ErrCodeValidation, "spec.exemptions[0].expression"},
		{"bad period", func(r *budgetRequest) { r.Limit.Period = "year" }, httpx.ErrCodeValidation, "spec.limit.period"},
		{"bad action", func(r *budgetRequest) { r.Limit.Action = "warn" }, httpx.ErrCodeValidation, "spec.limit.action"},
		{"blockAt out of range", func(r *budgetRequest) { r.Limit.BlockAt = budgetI32(101) }, httpx.ErrCodeValidation, "spec.limit.blockAt"},
		{"blockAt with allow", func(r *budgetRequest) {
			r.Limit.Action, r.Limit.BlockAt = "allow", budgetI32(90)
		}, httpx.ErrCodeValidation, "spec.limit.blockAt"},
		{"unknown splitBy type", func(r *budgetRequest) {
			r.Limit.SplitBy = &apiv1.BudgetSplit{Type: "team"}
		}, httpx.ErrCodeValidation, "spec.limit.splitBy.type"},
		{"attribute splitBy without expression", func(r *budgetRequest) {
			r.Limit.SplitBy.Expression = nil
		}, httpx.ErrCodeValidation, "spec.limit.splitBy.expression"},
		{"agent splitBy with expression", func(r *budgetRequest) {
			r.Limit.SplitBy.Type = "agent"
		}, httpx.ErrCodeValidation, "spec.limit.splitBy.expression"},
		{"splitBy also a filter", func(r *budgetRequest) {
			r.Limit.SplitBy = &apiv1.BudgetSplit{Type: "llmProvider"}
		}, httpx.ErrCodeValidation, "spec.limit.splitBy.type"},
		{"unknown project", func(r *budgetRequest) {
			r.Filters = append(r.Filters, apiv1.BudgetFilter{Type: "project", Id: strPtr("other")})
		}, gwerr.ErrCodeReferenceNotFound, "spec.filters[2].id"},
		{"agent without its project", func(r *budgetRequest) {
			r.Filters = []apiv1.BudgetFilter{{Type: "agent", Id: strPtr("hotel-booking")}}
		}, httpx.ErrCodeValidation, "spec.filters[0].project"},
		{"project on a project filter", func(r *budgetRequest) {
			r.Filters = []apiv1.BudgetFilter{{Type: "project", Id: strPtr("api-platform"), Project: strPtr("api-platform")}}
		}, httpx.ErrCodeValidation, "spec.filters[0].project"},
		{"unknown agent", func(r *budgetRequest) {
			r.Filters = []apiv1.BudgetFilter{{Type: "agent", Project: strPtr("api-platform"), Id: strPtr("nope")}}
		}, gwerr.ErrCodeReferenceNotFound, "spec.filters[0].id"},
		{"agent with only its project", func(r *budgetRequest) {
			r.Filters = []apiv1.BudgetFilter{{Type: "agent", Project: strPtr("api-platform")}}
		}, httpx.ErrCodeValidation, "spec.filters[0].project"},
		{"llmProvider without id", func(r *budgetRequest) { r.Filters[0].Id = nil }, httpx.ErrCodeValidation, "spec.filters[0].id"},
		{"api key with an empty id", func(r *budgetRequest) {
			r.Filters = []apiv1.BudgetFilter{{Type: "apiKey", Id: strPtr(" ")}}
		}, httpx.ErrCodeValidation, "spec.filters[0].id"},
		{"id-less project listed with a named one", func(r *budgetRequest) {
			r.Filters = []apiv1.BudgetFilter{{Type: "project"}, {Type: "project", Id: strPtr("api-platform")}}
		}, httpx.ErrCodeValidation, "spec.filters[0].id"},
		{"a named project listed with an id-less one", func(r *budgetRequest) {
			r.Filters = []apiv1.BudgetFilter{{Type: "project", Id: strPtr("api-platform")}, {Type: "project"}}
		}, httpx.ErrCodeValidation, "spec.filters[1].id"},
		{"the same project listed twice", func(r *budgetRequest) {
			r.Filters = []apiv1.BudgetFilter{{Type: "project", Id: strPtr("api-platform")}, {Type: "project", Id: strPtr("api-platform")}}
		}, httpx.ErrCodeValidation, "spec.filters[1]"},
		{"the same agent listed twice", func(r *budgetRequest) {
			agent := apiv1.BudgetFilter{Type: "agent", Project: strPtr("api-platform"), Id: strPtr("hotel-booking")}
			r.Filters = []apiv1.BudgetFilter{agent, agent}
		}, httpx.ErrCodeValidation, "spec.filters[1]"},
		{"splitBy a type that has several named filters", func(r *budgetRequest) {
			r.Filters = []apiv1.BudgetFilter{
				{Type: "agent", Project: strPtr("api-platform"), Id: strPtr("hotel-booking")},
				{Type: "agent", Project: strPtr("billing"), Id: strPtr("invoice-bot")},
			}
			r.Limit.SplitBy = &apiv1.BudgetSplit{Type: "agent"}
		}, httpx.ErrCodeValidation, "spec.limit.splitBy.type"},
		{"unknown filter type", func(r *budgetRequest) {
			r.Filters = []apiv1.BudgetFilter{{Type: "team"}}
		}, httpx.ErrCodeValidation, "spec.filters[0].type"},
		{"attribute without expression", func(r *budgetRequest) {
			r.Filters = append(r.Filters, apiv1.BudgetFilter{Type: "attribute"})
		}, httpx.ErrCodeValidation, "spec.filters[2].expression"},
		{"attribute with id", func(r *budgetRequest) {
			r.Filters[1].Id = strPtr("x")
		}, httpx.ErrCodeValidation, "spec.filters[1].id"},
		{"expression on an id filter", func(r *budgetRequest) {
			r.Filters[0].Expression = strPtr("true")
		}, httpx.ErrCodeValidation, "spec.filters[0].expression"},
		{"too many filters", func(r *budgetRequest) {
			for len(r.Filters) <= maxBudgetFilters {
				r.Filters = append(r.Filters, apiv1.BudgetFilter{Type: "attribute", Expression: strPtr(budgetGroupExpr)})
			}
		}, httpx.ErrCodeValidation, "spec.filters"},
		{"unknown api key filter", func(r *budgetRequest) {
			r.Filters = append(r.Filters, apiv1.BudgetFilter{Type: "apiKey", Id: strPtr("nope")})
		}, gwerr.ErrCodeReferenceNotFound, "spec.filters[2].id"},
		{"unknown exempt api key", func(r *budgetRequest) {
			r.Exemptions = []apiv1.BudgetExemption{{Type: "attribute", Expression: strPtr(budgetAdminExpr)}, {Type: "apiKey", Id: strPtr("nope")}}
		}, gwerr.ErrCodeReferenceNotFound, "spec.exemptions[1].id"},
		{"unknown exempt agent", func(r *budgetRequest) {
			r.Exemptions = []apiv1.BudgetExemption{{Type: "agent", Project: strPtr("api-platform"), Id: strPtr("nope")}}
		}, gwerr.ErrCodeReferenceNotFound, "spec.exemptions[0].id"},
		{"attribute exemption without expression", func(r *budgetRequest) {
			r.Exemptions = []apiv1.BudgetExemption{{Type: "attribute"}}
		}, httpx.ErrCodeValidation, "spec.exemptions[0]"},
		{"threshold out of range", func(r *budgetRequest) {
			r.Warnings.Thresholds = []int32{1001}
		}, httpx.ErrCodeValidation, "spec.warnings.thresholds[0]"},
		{"repeated channel", func(r *budgetRequest) {
			r.Warnings.Channels = []string{"finance-email", "finance-email"}
		}, httpx.ErrCodeValidation, "spec.warnings.channels[1]"},
		{"unknown channel", func(r *budgetRequest) {
			r.Warnings.Channels = []string{"pagerduty"}
		}, gwerr.ErrCodeChannelNotAvailable, "spec.warnings.channels[0]"},
		{"project channel without that project", func(r *budgetRequest) {
			r.Filters = []apiv1.BudgetFilter{{Type: "llmProvider", Id: strPtr("openai")}}
			r.Warnings.Channels = []string{"finance-email", "platform-slack"}
		}, gwerr.ErrCodeChannelNotAvailable, "spec.warnings.channels[1]"},
		{"unknown provider", func(r *budgetRequest) { r.Filters[0].Id = strPtr("anthropic") }, gwerr.ErrCodeReferenceNotFound, "spec.filters[0].id"},
		{"name taken", func(r *budgetRequest) { r.Name = "taken" }, gwerr.ErrCodeBudgetAlreadyExists, "metadata.name"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := newBudgetTestEnv(t)
			req := budgetTestRequest()
			tt.edit(&req)
			_, err := env.create(context.Background(), budgetTestOrg, "alice", req)
			var be *BudgetError
			require.ErrorAs(t, err, &be)
			assert.Equal(t, tt.code, be.Code)
			assert.Equal(t, tt.field, be.Field)
			if tt.code != gwerr.ErrCodeBudgetAlreadyExists {
				assert.Empty(t, env.created, "nothing is stored")
			}
			assert.Empty(t, env.sender.sent, "nothing is sent to gateways")
		})
	}
}

func TestBudgetService_CreateKeepsRealErrors(t *testing.T) {
	env := newBudgetTestEnv(t)
	dbDown := errors.New("db down")
	env.budgets.CreateForControlPlaneFunc = func(context.Context, *gwmodels.Budget, string) error { return dbDown }
	_, err := env.create(context.Background(), budgetTestOrg, "alice", budgetTestRequest())
	assert.ErrorIs(t, err, dbDown)
	var be *BudgetError
	assert.False(t, errors.As(err, &be), "a database failure is not a refused request")

	_, err = env.create(context.Background(), "", "alice", budgetTestRequest())
	assert.ErrorIs(t, err, gwerr.ErrOrganizationNotFound)
}

func TestBuildGatewayBudget(t *testing.T) {
	env := newBudgetTestEnv(t)
	_, err := env.create(context.Background(), budgetTestOrg, "alice", budgetTestRequest())
	require.NoError(t, err)
	cfg := env.created[0].Configuration

	gw, err := json.Marshal(BuildGatewayBudget("api-platform-per-agent-openai", "", budgetTestOrgName, cfg))
	require.NoError(t, err)
	assert.Contains(t, string(gw), `"apiVersion":"gateway.choreolabs.com/v1","kind":"Budget"`)
	assert.Contains(t, string(gw), `"annotations":{"gateway.choreolabs.com/org-id":"choreo"}`, "gateways get the organization too")
	for _, absent := range []string{"displayName", "description", "warnings"} {
		assert.NotContains(t, string(gw), `"`+absent+`"`, "gateways never get %s", absent)
	}
	assert.Equal(t, "API Platform, per agent on OpenAI", cfg.DisplayName, "the stored budget is not changed")
}

// createTestBudget creates the design's example budget, named name.
func createTestBudget(t *testing.T, env *budgetTestEnv, name string) {
	t.Helper()
	req := budgetTestRequest()
	req.Name = name
	_, err := env.create(context.Background(), budgetTestOrg, "alice", req)
	require.NoError(t, err)
}

func budgetErrorCode(t *testing.T, err error) string {
	t.Helper()
	var be *BudgetError
	require.ErrorAs(t, err, &be)
	return be.Code
}

func TestBudgetService_GetReturnsTheBudgetOrNotFound(t *testing.T) {
	env := newBudgetTestEnv(t)
	createTestBudget(t, env, "team-a")
	resp, err := env.svc.Get(context.Background(), budgetTestOrg, "team-a")
	require.NoError(t, err)
	assert.Equal(t, "team-a", resp.Metadata.Name)

	_, err = env.svc.Get(context.Background(), budgetTestOrg, "missing")
	assert.Equal(t, gwerr.ErrCodeBudgetNotFound, budgetErrorCode(t, err))
}

func TestBudgetService_ListFiltersAndPages(t *testing.T) {
	env := newBudgetTestEnv(t)
	for _, n := range []string{"a", "b", "c"} {
		createTestBudget(t, env, n)
	}
	other := env.store["c"]
	other.Configuration.Filters = []gwmodels.BudgetFilter{}
	other.Configuration.Exemptions = []gwmodels.BudgetExemption{}
	env.store["c"] = other

	page, err := env.svc.List(context.Background(), budgetTestOrg, nil, nil, "", "", 2, 0)
	require.NoError(t, err)
	assert.Equal(t, int32(3), page.Total)
	assert.Equal(t, int32(2), page.Limit)
	require.Len(t, page.Budgets, 2)
	assert.Equal(t, "a", page.Budgets[0].Metadata.Name)

	page, err = env.svc.List(context.Background(), budgetTestOrg, nil, nil, "", "", 0, 2)
	require.NoError(t, err)
	assert.Equal(t, int32(20), page.Limit, "default page size")
	require.Len(t, page.Budgets, 1)
	assert.Equal(t, "c", page.Budgets[0].Metadata.Name)

	page, err = env.svc.List(context.Background(), budgetTestOrg, nil, nil, "", "", 20, 10)
	require.NoError(t, err)
	assert.Empty(t, page.Budgets)
	assert.Equal(t, int32(3), page.Total)

	for filter, want := range map[string]int{
		"llmProvider:openai":   2,
		"project:api-platform": 0,
		"agent:hotel-booking":  0,
		"llmProvider:other":    0,
	} {
		page, err = env.svc.List(context.Background(), budgetTestOrg, []string{filter}, nil, "", "", 20, 0)
		require.NoError(t, err)
		assert.Len(t, page.Budgets, want, filter)
	}
	page, err = env.svc.List(context.Background(), budgetTestOrg, []string{"project:api-platform", "llmProvider:other"}, nil, "", "", 20, 0)
	require.NoError(t, err)
	assert.Empty(t, page.Budgets, "filters combine with AND")

	for _, bad := range [][]string{{"team:a"}, {"project"}, {"project:"}} {
		_, err = env.svc.List(context.Background(), budgetTestOrg, bad, nil, "", "", 20, 0)
		assert.Equal(t, httpx.ErrCodeValidation, budgetErrorCode(t, err), bad)
	}
	_, err = env.svc.List(context.Background(), budgetTestOrg, nil, nil, "", "", 101, 0)
	assert.Equal(t, httpx.ErrCodeValidation, budgetErrorCode(t, err))
}

func TestBudgetService_UpdateReplacesTheEditableFields(t *testing.T) {
	env := newBudgetTestEnv(t)
	createTestBudget(t, env, "team-a")
	inactive := "inactive"
	resp, err := env.update(context.Background(), budgetTestOrg, "team-a", budgetUpdateRequest{
		DisplayName: strPtr("Team A"),
		Status:      &inactive,
		Limit:       budgetUpdateLimit{Amount: "150.00", Action: "block", BlockAt: budgetI32(90)},
		Warnings:    &apiv1.BudgetWarnings{Thresholds: []int32{100}, Channels: []string{"finance-email"}},
	})
	require.NoError(t, err)
	assert.Equal(t, "Team A", *resp.Spec.DisplayName)
	assert.Equal(t, "inactive", *resp.Spec.Status)
	assert.Nil(t, resp.Spec.Description, "omitted fields are replaced, not kept")
	assert.Empty(t, resp.Spec.Exemptions)
	assert.Equal(t, "150.00", resp.Spec.Limit.Amount)
	assert.Equal(t, int32(90), *resp.Spec.Limit.BlockAt)
	assert.Equal(t, "month", resp.Spec.Limit.Period, "period is fixed")
	assert.Len(t, resp.Spec.Filters, 2, "filters are fixed")
	assert.Equal(t, "openai", *resp.Spec.Filters[0].Id, "filters are fixed")
	assert.Equal(t, "attribute", resp.Spec.Limit.SplitBy.Type, "splitBy is fixed")
	assert.Equal(t, "inactive", env.store["team-a"].Configuration.Status)

	resp, err = env.update(context.Background(), budgetTestOrg, "team-a", budgetUpdateRequest{
		DisplayName: strPtr("Team A"), Limit: budgetUpdateLimit{Amount: "150.00", Action: "allow"},
	})
	require.NoError(t, err)
	assert.Equal(t, "active", *resp.Spec.Status, "status defaults to active")
	assert.Nil(t, resp.Spec.Limit.BlockAt)
}

func TestFixedFieldsUnchanged_FiltersAndSplitBy(t *testing.T) {
	stored := &gwmodels.Budget{Configuration: gwmodels.BudgetConfig{
		Limit:   gwmodels.BudgetLimit{Period: "month"},
		Filters: []gwmodels.BudgetFilter{},
	}}
	request := budgetRequest{Limit: apiv1.BudgetLimit{Period: "month"}}
	require.NoError(t, fixedFieldsUnchanged(stored, request), "no filters: omitted and empty are the same")
	request.Filters = []apiv1.BudgetFilter{}
	require.NoError(t, fixedFieldsUnchanged(stored, request))

	request.Filters = []apiv1.BudgetFilter{{Type: "llmProvider", Id: strPtr("openai")}}
	err := fixedFieldsUnchanged(stored, request)
	require.Error(t, err)
	var be *BudgetError
	require.ErrorAs(t, err, &be)
	assert.Equal(t, "spec.filters", be.Field, "filters cannot change")

	request.Filters = nil
	request.Limit.SplitBy = &apiv1.BudgetSplit{Type: "agent"}
	require.ErrorAs(t, fixedFieldsUnchanged(stored, request), &be)
	assert.Equal(t, "spec.limit.splitBy", be.Field, "splitBy cannot change")

	stored.Configuration.Limit.SplitBy = &gwmodels.BudgetSplit{Type: "agent"}
	require.NoError(t, fixedFieldsUnchanged(stored, request))
}

func TestBudgetService_UpdateRefusals(t *testing.T) {
	ok := func() budgetUpdateRequest {
		return budgetUpdateRequest{DisplayName: strPtr("Team A"), Limit: budgetUpdateLimit{Amount: "150.00", Action: "block"}}
	}
	tests := []struct {
		name   string
		budget string
		edit   func(*budgetUpdateRequest)
		code   string
	}{
		{"not found", "missing", func(*budgetUpdateRequest) {}, gwerr.ErrCodeBudgetNotFound},
		{"bad status", "team-a", func(r *budgetUpdateRequest) { r.Status = strPtr("paused") }, httpx.ErrCodeValidation},
		{"bad amount", "team-a", func(r *budgetUpdateRequest) { r.Limit.Amount = "0" }, httpx.ErrCodeValidation},
		// Amounts a gateway's schema refuses are refused here too, so none is saved unenforced.
		{"leading zero", "team-a", func(r *budgetUpdateRequest) { r.Limit.Amount = "0100" }, httpx.ErrCodeValidation},
		{"13 whole digits", "team-a", func(r *budgetUpdateRequest) { r.Limit.Amount = "1000000000000" }, httpx.ErrCodeValidation},
		{"blockAt with allow", "team-a", func(r *budgetUpdateRequest) {
			r.Limit.Action, r.Limit.BlockAt = "allow", budgetI32(50)
		}, httpx.ErrCodeValidation},
		{"unknown exempt agent", "team-a", func(r *budgetUpdateRequest) {
			r.Exemptions = []apiv1.BudgetExemption{{Type: "agent", Project: strPtr("api-platform"), Id: strPtr("nope")}}
		}, gwerr.ErrCodeReferenceNotFound},
		{"unknown exempt api key", "team-a", func(r *budgetUpdateRequest) {
			r.Exemptions = []apiv1.BudgetExemption{{Type: "apiKey", Id: strPtr("nope")}}
		}, gwerr.ErrCodeReferenceNotFound},
		{"unknown channel", "team-a", func(r *budgetUpdateRequest) {
			r.Warnings = &apiv1.BudgetWarnings{Thresholds: []int32{80}, Channels: []string{"pagerduty"}}
		}, gwerr.ErrCodeChannelNotAvailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := newBudgetTestEnv(t)
			createTestBudget(t, env, "team-a")
			before := env.store["team-a"].Configuration

			req := ok()
			tt.edit(&req)
			_, err := env.update(context.Background(), budgetTestOrg, tt.budget, req)
			assert.Equal(t, tt.code, budgetErrorCode(t, err))
			assert.Equal(t, before, env.store["team-a"].Configuration, "nothing is stored")
			assert.Empty(t, env.budgets.UpdateCalls())
		})
	}
}

func TestBudgetService_DeleteRemovesTheBudget(t *testing.T) {
	env := newBudgetTestEnv(t)
	createTestBudget(t, env, "team-a")

	require.NoError(t, env.svc.Delete(auditableCtx(t), budgetTestOrg, "team-a"))
	assert.NotContains(t, env.store, "team-a")

	err := env.svc.Delete(auditableCtx(t), budgetTestOrg, "team-a")
	assert.Equal(t, gwerr.ErrCodeBudgetNotFound, budgetErrorCode(t, err))

	dbDown := errors.New("db down")
	env.budgets.GetFunc = func(context.Context, string, string) (*gwmodels.Budget, error) { return nil, dbDown }
	assert.ErrorIs(t, env.svc.Delete(auditableCtx(t), budgetTestOrg, "x"), dbDown, "a real error is not masked as not found")
}

func TestBudgetService_SendsBudgetsToGateways(t *testing.T) {
	env := newBudgetTestEnv(t)
	createTestBudget(t, env, "team-a")
	inactive := "inactive"
	_, err := env.update(context.Background(), budgetTestOrg, "team-a", budgetUpdateRequest{
		DisplayName: strPtr("Team A"), Status: &inactive, Limit: budgetUpdateLimit{Amount: "150.00", Action: "block"},
	})
	require.NoError(t, err)
	require.NoError(t, env.svc.Delete(auditableCtx(t), budgetTestOrg, "team-a"))
	assert.Equal(t, []string{"created:team-a:active", "updated:team-a:inactive", "deleted:team-a"}, env.sender.sent,
		"disabling is an update")

	_, err = env.update(context.Background(), budgetTestOrg, "team-a", budgetUpdateRequest{
		DisplayName: strPtr("x"), Limit: budgetUpdateLimit{Amount: "1", Action: "allow"},
	})
	require.Error(t, err)
	assert.Len(t, env.sender.sent, 3, "a refused request sends nothing")
}

func TestBuildGatewayBudget_KeepsTheShape(t *testing.T) {
	cfg := gwmodels.BudgetConfig{
		DisplayName: "Org", Status: "active",
		Limit:   gwmodels.BudgetLimit{Amount: "10", Period: "day", Action: "allow", SplitBy: &gwmodels.BudgetSplit{Type: "agent"}},
		Filters: []gwmodels.BudgetFilter{}, Exemptions: []gwmodels.BudgetExemption{},
	}
	gw, err := json.Marshal(BuildGatewayBudget("org", "", budgetTestOrgName, cfg))
	require.NoError(t, err)
	assert.Contains(t, string(gw), `"splitBy":{"type":"agent"}`)
	assert.Contains(t, string(gw), `"filters":[]`, "no filters: all LLM usage")
}

func TestBudgetService_ProjectAgentAndAPIKeyBudgets(t *testing.T) {
	env := newBudgetTestEnv(t)
	req := budgetTestRequest()
	req.Limit.SplitBy = &apiv1.BudgetSplit{Type: "apiKey"}
	req.Filters = []apiv1.BudgetFilter{
		{Type: "agent", Project: strPtr("api-platform"), Id: strPtr("hotel-booking")},
	}
	req.Exemptions = []apiv1.BudgetExemption{{Type: "attribute", Expression: strPtr(budgetAdminExpr)}}
	resp, err := env.create(context.Background(), budgetTestOrg, "alice", req)
	require.NoError(t, err)
	require.Len(t, resp.Spec.Filters, 1, "an agent filter carries its project: no project filter is added")
	require.NotNil(t, env.created[0].Configuration.Filters[0].Project, "the agent is stored with its project")
	assert.Equal(t, "api-platform", *resp.Spec.Filters[0].Project, "and returned with it")
	assert.Equal(t, "apiKey", resp.Spec.Limit.SplitBy.Type)

	kind := BuildGatewayBudget(resp.Metadata.Name, "", budgetTestOrgName, env.created[0].Configuration)
	agent := kind.Spec.Filters[0]
	require.NotNil(t, agent.Project, "gateways get the agent with its project")
	assert.Equal(t, "api-platform", *agent.Project)
	assert.Equal(t, "hotel-booking", *agent.ID)

	for _, filters := range [][]string{
		{"agent:hotel-booking", "project:api-platform"},
		{"project:api-platform"},
	} {
		page, err := env.svc.List(context.Background(), budgetTestOrg, filters, nil, "", "", 20, 0)
		require.NoError(t, err)
		assert.Len(t, page.Budgets, 1, "an agent filter's project matches project:%v", filters)
	}

	req = budgetTestRequest()
	req.Name = "api-platform-project"
	req.Limit.SplitBy = nil
	req.Filters = []apiv1.BudgetFilter{{Type: "project", Id: strPtr("api-platform")}, {Type: "apiKey", Id: strPtr("ci-pipeline")}}
	_, err = env.create(context.Background(), budgetTestOrg, "alice", req)
	require.NoError(t, err)
	page, err := env.svc.List(context.Background(), budgetTestOrg, []string{"project:api-platform"}, nil, "", "", 20, 0)
	require.NoError(t, err)
	assert.Len(t, page.Budgets, 2, "a project filter matches too")
	page, err = env.svc.List(context.Background(), budgetTestOrg, []string{"apiKey:ci-pipeline"}, nil, "", "", 20, 0)
	require.NoError(t, err)
	assert.Len(t, page.Budgets, 1)
}

func spendRow(budgetID uuid.UUID, usage map[string]string, start time.Time, spent string, unpriced int64) gwmodels.BudgetUsage {
	return gwmodels.BudgetUsage{
		BudgetID: budgetID, BudgetUsageID: uuid.New(), Usage: usage, PeriodStart: start, Spent: spent, UnpricedRequests: unpriced,
	}
}

func TestBudgetPeriodStart(t *testing.T) {
	assert.Equal(t, time.Date(2026, 11, 12, 0, 0, 0, 0, time.UTC), budgetPeriodStart("day", budgetTestNow))
	assert.Equal(t, time.Date(2026, 11, 9, 0, 0, 0, 0, time.UTC), budgetPeriodStart("week", budgetTestNow), "weeks start Monday")
	sunday := time.Date(2026, 11, 15, 23, 0, 0, 0, time.UTC)
	assert.Equal(t, time.Date(2026, 11, 9, 0, 0, 0, 0, time.UTC), budgetPeriodStart("week", sunday), "Sunday ends the week")
	assert.Equal(t, time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), budgetPeriodStart("month", budgetTestNow))
	ist := time.FixedZone("IST", 5*3600+1800)
	assert.Equal(t, time.Date(2026, 10, 31, 0, 0, 0, 0, time.UTC),
		budgetPeriodStart("day", time.Date(2026, 11, 1, 2, 0, 0, 0, ist)), "UTC calendar, whatever the caller's zone")
}

func TestBudgetService_CurrentPeriodSumsThisPeriodsSpend(t *testing.T) {
	env := newBudgetTestEnv(t)
	createTestBudget(t, env, "team-a")
	createTestBudget(t, env, "team-b")
	a, b := env.store["team-a"].ID, env.store["team-b"].ID
	november := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	october := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	env.usage = []gwmodels.BudgetUsage{
		spendRow(a, map[string]string{"user": "alice"}, november, "80.144", math.MaxInt32),
		spendRow(a, map[string]string{"user": "bob"}, november, "20.006", 1),
		spendRow(a, map[string]string{"user": "carol"}, october, "99", 7),
		spendRow(b, map[string]string{"user": "dave"}, november, "5", 0),
	}

	got, err := env.svc.Get(context.Background(), budgetTestOrg, "team-a")
	require.NoError(t, err)
	require.NotNil(t, got.Status.CurrentPeriod)
	assert.Equal(t, apiv1.BudgetCurrentPeriod{PeriodStart: "2026-11-01", Spent: "100.15", UnpricedRequests: int64(math.MaxInt32) + 1}, *got.Status.CurrentPeriod,
		"October's row counts as $0")

	list, err := env.svc.List(context.Background(), budgetTestOrg, nil, nil, "", "", 20, 0)
	require.NoError(t, err)
	spent := map[string]string{}
	for _, r := range list.Budgets {
		spent[r.Metadata.Name] = r.Status.CurrentPeriod.Spent
	}
	assert.Equal(t, map[string]string{"team-a": "100.15", "team-b": "5.00"}, spent)
}

func TestBudgetService_UsageListsUsagesByHighestSpend(t *testing.T) {
	env := newBudgetTestEnv(t)
	createTestBudget(t, env, "team-a")
	id := env.store["team-a"].ID
	november := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	env.usage = []gwmodels.BudgetUsage{
		spendRow(id, map[string]string{"user": "bob"}, november, "20", 1),
		spendRow(id, map[string]string{"user": "alice"}, november, "80.14", 2),
		spendRow(id, map[string]string{"user": "carol"}, time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC), "99", 7),
		spendRow(id, map[string]string{"user": "erin"}, november, "20", 0),
	}

	page, err := env.svc.Usage(context.Background(), budgetTestOrg, "team-a", 3, 0)
	require.NoError(t, err)
	assert.Equal(t, "2026-11-01", page.PeriodStart)
	assert.Equal(t, int32(4), page.Total)
	require.Len(t, page.Usages, 3)
	assert.Equal(t, apiv1.BudgetUsageEntry{Usage: map[string]string{"user": "alice"}, Spent: "80.14", UnpricedRequests: 2}, page.Usages[0])
	assert.Equal(t, "bob", page.Usages[1].Usage["user"], "equal spend: ordered by usage")
	assert.Equal(t, "erin", page.Usages[2].Usage["user"])

	last, err := env.svc.Usage(context.Background(), budgetTestOrg, "team-a", 3, 3)
	require.NoError(t, err)
	require.Len(t, last.Usages, 1)
	assert.Equal(t, apiv1.BudgetUsageEntry{Usage: map[string]string{"user": "carol"}, Spent: "0", UnpricedRequests: 0}, last.Usages[0],
		"a row from an earlier period has spent nothing this period")

	_, err = env.svc.Usage(context.Background(), budgetTestOrg, "nope", 20, 0)
	assert.Equal(t, gwerr.ErrCodeBudgetNotFound, budgetErrorCode(t, err))
	_, err = env.svc.Usage(context.Background(), budgetTestOrg, "team-a", 101, 0)
	assert.Equal(t, httpx.ErrCodeValidation, budgetErrorCode(t, err))
}

func TestBudgetService_ListSearchesStatusAndAgent(t *testing.T) {
	env := newBudgetTestEnv(t)
	ctx := context.Background()
	str := func(s string) *string { return &s }
	for _, n := range []string{"shop-weekly", "payments-daily", "returns-only", "other-agent"} {
		createTestBudget(t, env, n)
	}
	set := func(name, display, status string, filters ...gwmodels.BudgetFilter) {
		b := env.store[name]
		b.Configuration.DisplayName, b.Configuration.Status = display, status
		b.Configuration.Filters, b.Configuration.Exemptions = filters, []gwmodels.BudgetExemption{}
		env.store[name] = b
	}
	set("shop-weekly", "Shop weekly", "active", gwmodels.BudgetFilter{Type: "project", ID: str("online-shop")})
	set("payments-daily", "Payments daily", "inactive")
	set("returns-only", "Returns bot", "active",
		gwmodels.BudgetFilter{Type: "agent", Project: str("online-shop"), ID: str("returns-bot")})
	set("other-agent", "Checkout bot", "active",
		gwmodels.BudgetFilter{Type: "agent", Project: str("online-shop"), ID: str("checkout")})

	names := func(filters []string, search, status string) []string {
		page, err := env.svc.List(ctx, budgetTestOrg, filters, nil, search, status, 20, 0)
		require.NoError(t, err)
		out := []string{}
		for _, b := range page.Budgets {
			out = append(out, b.Metadata.Name)
		}
		return out
	}
	assert.Equal(t, []string{"shop-weekly"}, names(nil, " SHOP ", ""), "display name, any case")
	assert.Equal(t, []string{"payments-daily"}, names(nil, "payments-d", ""), "name")
	assert.Equal(t, []string{"payments-daily"}, names(nil, "", "inactive"))
	assert.Equal(t, []string{"other-agent", "returns-only", "shop-weekly"}, names(nil, "", "active"), "by display name")
	assert.Equal(t, []string{"returns-only", "shop-weekly"}, names([]string{"agent:online-shop/returns-bot"}, "", ""),
		"the agent's own budget and its project's budget that names no agent")

	_, err := env.svc.List(ctx, budgetTestOrg, nil, nil, "", "paused", 20, 0)
	assert.Equal(t, httpx.ErrCodeValidation, budgetErrorCode(t, err))
}

func TestBudgetService_IdLessFiltersMatchAnyValue(t *testing.T) {
	env := newBudgetTestEnv(t)
	req := budgetTestRequest()
	req.Limit.SplitBy = &apiv1.BudgetSplit{Type: "llmProvider"}
	req.Filters = []apiv1.BudgetFilter{{Type: "project"}, {Type: "agent"}, {Type: "apiKey"}}
	resp, err := env.create(context.Background(), budgetTestOrg, "alice", req)
	require.NoError(t, err, "no id is any project, agent or API key; no reference is checked")
	stored := env.created[0].Configuration.Filters
	require.Len(t, stored, 3)
	for _, f := range stored {
		assert.Nil(t, f.ID, "%s is stored without an id", f.Type)
		assert.Nil(t, f.Project, "%s is stored without a project", f.Type)
	}
	assert.Equal(t, "llmProvider", resp.Spec.Limit.SplitBy.Type)
	assert.Empty(t, budgetProject(&env.created[0].Configuration), "an id-less project filter names no project")

	for _, filter := range []string{"agent:hotel-booking", "apiKey:ci-pipeline"} {
		page, err := env.svc.List(context.Background(), budgetTestOrg, []string{filter}, nil, "", "", 20, 0)
		require.NoError(t, err)
		assert.Empty(t, page.Budgets, "an id-less filter names no value: %s", filter)
	}
	page, err := env.svc.List(context.Background(), budgetTestOrg, []string{"project:api-platform"}, nil, "", "", 20, 0)
	require.NoError(t, err)
	assert.Len(t, page.Budgets, 1, "any agent, with no project named, counts the project's agents")
}

// A project's list holds every budget that counts one of its agents, also one for all agents
// that names no project.
func TestBudgetService_AProjectListHoldsItsAgentsBudgets(t *testing.T) {
	env := newBudgetTestEnv(t)
	ctx := context.Background()
	str := func(s string) *string { return &s }
	provider := gwmodels.BudgetFilter{Type: "llmProvider", ID: str("openai")}
	allAgents := gwmodels.BudgetFilter{Type: "agent"}
	add := func(name string, filters ...gwmodels.BudgetFilter) {
		createTestBudget(t, env, name)
		b := env.store[name]
		b.Configuration.DisplayName = name
		b.Configuration.Filters, b.Configuration.Exemptions = filters, []gwmodels.BudgetExemption{}
		env.store[name] = b
	}
	add("a-all-agents", provider, allAgents)
	add("b-all-agents-of-shop", gwmodels.BudgetFilter{Type: "project", ID: str("shop")}, allAgents)
	add("c-one-shop-agent", gwmodels.BudgetFilter{Type: "agent", Project: str("shop"), ID: str("bot")}, allAgents)
	add("d-all-projects", gwmodels.BudgetFilter{Type: "project"}, allAgents)
	add("e-org-wide", provider)

	list := func(filter string, limit, offset int32) ([]string, int32) {
		page, err := env.svc.List(ctx, budgetTestOrg, []string{filter}, nil, "", "", limit, offset)
		require.NoError(t, err)
		out := []string{}
		for _, b := range page.Budgets {
			out = append(out, b.Metadata.Name)
		}
		return out, page.Total
	}
	names, _ := list("project:support", 20, 0)
	assert.Equal(t, []string{"a-all-agents", "d-all-projects"}, names)
	names, _ = list("project:shop", 20, 0)
	assert.Equal(t, []string{"a-all-agents", "b-all-agents-of-shop", "c-one-shop-agent", "d-all-projects"}, names)
	names, total := list("project:support", 1, 1)
	assert.Equal(t, []string{"d-all-projects"}, names)
	assert.Equal(t, int32(2), total)
	for project, agent := range map[string]string{"support": "helper", "shop": "other"} {
		ofAgent, _ := list("agent:"+project+"/"+agent, 20, 0)
		ofProject, _ := list("project:"+project, 20, 0)
		assert.Subset(t, ofProject, ofAgent, "the project lists what its agent lists")
	}
}

func TestBudgetCountsAgent_AnyAgent(t *testing.T) {
	str := func(s string) *string { return &s }
	anyAgent := gwmodels.BudgetFilter{Type: "agent"}
	cases := []struct {
		name    string
		filters []gwmodels.BudgetFilter
		want    bool
	}{
		{"any agent, no project: every agent", []gwmodels.BudgetFilter{anyAgent}, true},
		{"any agent of the agent's project", []gwmodels.BudgetFilter{{Type: "project", ID: str("online-shop")}, anyAgent}, true},
		{"any agent of another project", []gwmodels.BudgetFilter{{Type: "project", ID: str("support")}, anyAgent}, false},
		{"any agent of any project", []gwmodels.BudgetFilter{{Type: "project"}, anyAgent}, true},
		{"any project, no agent filter", []gwmodels.BudgetFilter{{Type: "project"}}, false},
		{"another agent", []gwmodels.BudgetFilter{{Type: "agent", Project: str("online-shop"), ID: str("checkout")}}, false},
	}
	for _, tc := range cases {
		c := &gwmodels.BudgetConfig{Filters: tc.filters}
		assert.Equal(t, tc.want, budgetCountsAgent(c, "online-shop", "returns-bot"), tc.name)
	}
}

func TestBudgetService_LabelsAreStoredFilteredAndSearched(t *testing.T) {
	env := newBudgetTestEnv(t)
	ctx := context.Background()
	req := budgetTestRequest()
	req.Labels = []string{"finance", "prod"}
	resp, err := env.create(ctx, budgetTestOrg, "alice", req)
	require.NoError(t, err)
	assert.Equal(t, []string{"finance", "prod"}, resp.Metadata.Labels)

	assert.Equal(t, []string{"finance", "prod"}, env.created[0].Configuration.Labels)
	sent, err := json.Marshal(BuildGatewayBudget(env.created[0].Name, "", "", env.created[0].Configuration))
	require.NoError(t, err)
	assert.NotContains(t, string(sent), "labels", "never sent to gateways")

	list := func(labels []string, search string) int {
		page, err := env.svc.List(ctx, budgetTestOrg, nil, labels, search, "", 20, 0)
		require.NoError(t, err)
		return len(page.Budgets)
	}
	assert.Equal(t, 1, list([]string{"finance"}, ""))
	assert.Equal(t, 1, list([]string{"finance", "prod"}, ""), "every label must match")
	assert.Equal(t, 0, list([]string{"finance", "dev"}, ""))
	assert.Equal(t, 1, list(nil, "FIN"), "search matches a label, any case")

	for _, bad := range [][]string{{"two words"}, {"finance", "finance"}, {"-dash"}, {"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k"}} {
		r := budgetTestRequest()
		r.Name = "bad-labels"
		r.Labels = bad
		_, err = env.create(ctx, budgetTestOrg, "alice", r)
		assert.Equal(t, httpx.ErrCodeValidation, budgetErrorCode(t, err), "%v", bad)
	}
}

func TestBudgetService_RefusesAnExpressionTooCostlyForGateways(t *testing.T) {
	env := newBudgetTestEnv(t)
	list := "[" + strings.Repeat("1,", 99) + "1]"
	costly := list + ".all(a, " + list + ".all(b, " + list + ".all(c, a == b)))"
	req := budgetTestRequest()
	req.Filters = append(req.Filters, apiv1.BudgetFilter{Type: "attribute", Expression: &costly})
	_, err := env.create(context.Background(), budgetTestOrg, "alice", req)
	assert.Equal(t, gwerr.ErrCodeInvalidExpression, budgetErrorCode(t, err))

	cheap := `'R&D' in request.Auth.Claims["groups"]`
	req = budgetTestRequest()
	req.Filters = append(req.Filters, apiv1.BudgetFilter{Type: "attribute", Expression: &cheap})
	_, err = env.create(context.Background(), budgetTestOrg, "alice", req)
	require.NoError(t, err, "a claim check on an empty request errors, but is not too costly")
}

func TestExemptionsCanNameAnLLMProviderOrAnAPIKey(t *testing.T) {
	ok, err := normalizeBudgetExemptions([]apiv1.BudgetExemption{
		{Type: budgetTypeLLMProvider, Id: strPtr("openai")},
		{Type: budgetTypeAPIKey, Id: strPtr("team-alpha-key")},
	})
	require.NoError(t, err)
	assert.Len(t, ok, 2)

	for _, bad := range []apiv1.BudgetExemption{
		{Type: budgetTypeLLMProvider},
		{Type: budgetTypeAPIKey, Id: strPtr("k"), Project: strPtr("p")},
		{Type: "team", Id: strPtr("x")},
	} {
		_, err := normalizeBudgetExemptions([]apiv1.BudgetExemption{bad})
		assert.Error(t, err, "%v", bad)
	}
}

func TestBudgetService_APIKeyReferences(t *testing.T) {
	env := newBudgetTestEnv(t)
	req := budgetTestRequest()
	req.Filters = append(req.Filters, apiv1.BudgetFilter{Type: "apiKey", Id: strPtr("ci-pipeline")})
	req.Exemptions = []apiv1.BudgetExemption{{Type: "apiKey", Id: strPtr("team-alpha-key")}}
	_, err := env.create(context.Background(), budgetTestOrg, "alice", req)
	require.NoError(t, err, "keys named on a provider, proxy or agent exist")

	req.Name = "second"
	req.Exemptions = []apiv1.BudgetExemption{{Type: "apiKey", Id: strPtr("gone")}}
	_, err = env.create(context.Background(), budgetTestOrg, "alice", req)
	var be *BudgetError
	require.ErrorAs(t, err, &be)
	assert.Equal(t, gwerr.ErrCodeReferenceNotFound, be.Code)
	assert.Equal(t, "spec.exemptions[0].id", be.Field)
	assert.Equal(t, "Referenced API key not found", be.Message)

	env.apiKeys.ListPermanentByArtifactKindsFunc = func(string, []string) ([]gwmodels.StoredAPIKey, error) {
		return nil, errors.New("db down")
	}
	_, err = env.create(context.Background(), budgetTestOrg, "alice", req)
	assert.Error(t, err)
	assert.NotErrorAs(t, err, &be, "a failed lookup is not a missing key")
}

// budgetKeyEnv is the test environment with a repository that makes a key when none is sent,
// as the real one does; sent records the key each create arrived with.
func budgetKeyEnv(t *testing.T) (env *budgetTestEnv, sent *[]string) {
	t.Helper()
	env = newBudgetTestEnv(t)
	sent = &[]string{}
	create := env.budgets.CreateForControlPlaneFunc
	env.budgets.CreateForControlPlaneFunc = func(ctx context.Context, b *gwmodels.Budget, name string) error {
		*sent = append(*sent, b.Key)
		if b.Key == "" {
			b.Key = name + "-0a1b2c3d"
		}
		return create(ctx, b, name)
	}
	return env, sent
}

func TestBudgetKey_ACreateWithoutOneLeavesItToTheRepositoryAndReturnsIt(t *testing.T) {
	env, sent := budgetKeyEnv(t)
	ctx := context.Background()
	resp, err := env.create(ctx, budgetTestOrg, "alice", projectBudgetRequest("api-platform-agents"))
	require.NoError(t, err)
	assert.Equal(t, []string{""}, *sent, "the service asks for no particular key")
	require.NotNil(t, resp.Metadata.Annotations)
	assert.Equal(t, map[string]string{AnnotationOrgID: budgetTestOrgName}, *resp.Metadata.Annotations)
	assert.Equal(t, "api-platform-agents-0a1b2c3d", resp.Spec.GetBudgetKey(), "the key the budget was stored with")

	got, err := env.svc.Get(ctx, budgetTestOrg, "api-platform-agents")
	require.NoError(t, err)
	assert.Equal(t, "api-platform-agents-0a1b2c3d", got.Spec.GetBudgetKey())
	list, err := env.svc.List(ctx, budgetTestOrg, nil, nil, "", "", 10, 0)
	require.NoError(t, err)
	assert.Equal(t, "api-platform-agents-0a1b2c3d", list.Budgets[0].Spec.GetBudgetKey())
}

func TestBudgetKey_ACreateMayCarryItsOwnKeyAndItIsUsedAsSent(t *testing.T) {
	env, sent := budgetKeyEnv(t)
	req := projectBudgetRequest("api-platform-agents")
	req.Key = strPtr("Eng.2026_Q1-continue")
	resp, err := env.create(context.Background(), budgetTestOrg, "alice", req)
	require.NoError(t, err)
	assert.Equal(t, []string{"Eng.2026_Q1-continue"}, *sent)
	assert.Equal(t, "Eng.2026_Q1-continue", env.created[0].Key)
	assert.Equal(t, "Eng.2026_Q1-continue", resp.Spec.GetBudgetKey())

	longest := projectBudgetRequest("longest-key")
	longest.Key = strPtr(strings.Repeat("k", 64))
	_, err = env.create(context.Background(), budgetTestOrg, "alice", longest)
	require.NoError(t, err, "64 characters are the gateway's limit")
}

func TestBudgetKey_ABadKeyIsRefusedBeforeAnythingIsSaved(t *testing.T) {
	for name, key := range map[string]string{
		"empty":         "",
		"too long":      strings.Repeat("k", 65),
		"space":         "has space",
		"slash":         "a/b",
		"colon":         "a:b",
		"percent":       "a%b",
		"not ASCII":     "café",
		"leading space": " key",
	} {
		env, sent := budgetKeyEnv(t)
		req := projectBudgetRequest("api-platform-agents")
		req.Key = strPtr(key)
		_, err := env.create(context.Background(), budgetTestOrg, "alice", req)
		be := assertGenericError(t, err, name)
		assert.Equal(t, httpx.ErrCodeValidation, be.Code, name)
		assert.Equal(t, "spec.budgetKey", be.Field, name)
		assert.Equal(t, msgKey, be.Message, name)
		assert.ErrorIs(t, err, gwerr.ErrBudgetInvalid, name)
		assert.Empty(t, *sent, "%s: the repository is not asked", name)
		assert.Empty(t, env.sender.sent, name)
	}
}

// A key another budget of the organization has is refused as a taken name is: BUDGET_ALREADY_EXISTS
// and the same message, with the annotations as the field.
func TestBudgetKey_ATakenKeyIsRefusedLikeATakenName(t *testing.T) {
	env, _ := budgetKeyEnv(t)
	env.budgets.CreateForControlPlaneFunc = func(context.Context, *gwmodels.Budget, string) error {
		return &gwrepo.BudgetKeyTakenError{Key: "eng-2026"}
	}
	req := projectBudgetRequest("api-platform-agents")
	req.Key = strPtr("eng-2026")
	_, err := env.create(context.Background(), budgetTestOrg, "alice", req)
	be := assertGenericError(t, err, "key taken")
	assert.Equal(t, gwerr.ErrCodeBudgetAlreadyExists, be.Code)
	assert.Equal(t, "spec.budgetKey", be.Field)
	assert.Equal(t, msgExists, be.Message)
	assert.ErrorIs(t, err, gwerr.ErrBudgetConflict, "a conflict, like a taken name")
	assert.Empty(t, env.sender.sent, "nothing is sent to gateways")

	env.budgets.CreateForControlPlaneFunc = func(context.Context, *gwmodels.Budget, string) error {
		return &gwrepo.BudgetNameTakenError{Name: "api-platform-agents"}
	}
	_, err = env.create(context.Background(), budgetTestOrg, "alice", req)
	be = assertGenericError(t, err, "name taken")
	assert.Equal(t, "metadata.name", be.Field, "a taken name still names its own field")
}

func TestBudgetKey_AnUpdateMayCarryOnlyTheBudgetsOwnKey(t *testing.T) {
	env, _ := budgetKeyEnv(t)
	ctx := context.Background()
	_, err := env.create(ctx, budgetTestOrg, "alice", projectBudgetRequest("api-platform-agents"))
	require.NoError(t, err)
	own := "api-platform-agents-0a1b2c3d"

	// The console sends back what it loaded, key included.
	current, err := env.svc.Get(ctx, budgetTestOrg, "api-platform-agents")
	require.NoError(t, err)
	kind := *current
	kind.Status = nil
	resp, err := env.svc.Update(ctx, budgetTestOrg, "api-platform-agents", kind)
	require.NoError(t, err, "the budget's own key passes")
	assert.Equal(t, own, resp.Spec.GetBudgetKey())

	for name, other := range map[string]string{"another key": "api-platform-agents-ffffffff", "a bad key": "has space"} {
		kind.Spec.BudgetKey = strPtr(other)
		_, err = env.svc.Update(ctx, budgetTestOrg, "api-platform-agents", kind)
		be := assertGenericError(t, err, name)
		assert.Equal(t, httpx.ErrCodeValidation, be.Code, name)
		assert.Equal(t, "spec.budgetKey", be.Field, name)
		assert.Equal(t, msgKey, be.Message, name)
	}
	assert.Equal(t, own, env.store["api-platform-agents"].Key, "the stored key never changes")

	kind.Spec.BudgetKey = nil
	resp, err = env.svc.Update(ctx, budgetTestOrg, "api-platform-agents", kind)
	require.NoError(t, err, "left out, nothing is checked")
	assert.Equal(t, own, resp.Spec.GetBudgetKey(), "and it is still returned")
}

func TestBudgetKey_CSVUpdateKeepsTheKeyAndACreatedRowAsksForNone(t *testing.T) {
	env, sent := budgetKeyEnv(t)
	_, err := env.create(context.Background(), budgetTestOrg, "alice", budgetRequest{
		Name:    "team-a",
		Limit:   apiv1.BudgetLimit{Amount: "100", Period: "month", Action: "block"},
		Filters: []apiv1.BudgetFilter{{Type: "project", Id: strPtr("api-platform")}},
	})
	require.NoError(t, err)
	*sent, env.created, env.sender.sent = nil, nil, nil

	file := "name,amount,period,action,project\nteam-a,250,month,allow,api-platform\nnew-one,10,day,block,\n"
	result, err := env.svc.Import(context.Background(), budgetTestOrg, "alice", strings.NewReader(file), false, OnExistingUpdate)
	require.NoError(t, err)
	require.True(t, result.Applied, "%+v", result.Results)

	assert.Equal(t, "team-a-0a1b2c3d", env.store["team-a"].Key, "an updated row keeps its key")
	require.Len(t, env.created, 1)
	assert.Empty(t, env.created[0].Key, "a created row asks for none: the repository makes it")
}

// Gateways get the stored key, in events and in the list sent on connect: both use one builder.
func TestBudgetKey_GatewaysGetTheStoredKey(t *testing.T) {
	cfg := budgetConfigForTest("Org monthly")
	b := gwmodels.Budget{
		ID: uuid.MustParse("0193f1c2-0000-7000-8000-0000000000b1"), Name: "org-monthly", Key: "org-monthly-0a1b2c3d",
		OrgID: budgetTestOrg, OrgName: budgetTestOrgName, Configuration: cfg,
		UpdatedAt: time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC),
	}
	payload := gatewayPayload(&b)
	assert.Equal(t, map[string]string{GatewayAnnotationOrgID: budgetTestOrgName}, payload.Budget.Metadata.Annotations)
	assert.Equal(t, "org-monthly-0a1b2c3d", payload.Budget.Spec.BudgetKey)
	wire, err := json.Marshal(payload.Budget)
	require.NoError(t, err)
	assert.Contains(t, string(wire), `"metadata":{"name":"org-monthly","annotations":{"gateway.choreolabs.com/org-id":"choreo"}}`)
	assert.Contains(t, string(wire), `"spec":{"budgetKey":"org-monthly-0a1b2c3d","status":`)

	// The key is the stored one, not computed from the name again.
	b.Key = "org-monthly-ffffffff"
	assert.Equal(t, "org-monthly-ffffffff", gatewayPayload(&b).Budget.Spec.BudgetKey)

	// A budget without a key sends none.
	b.Key = ""
	assert.Empty(t, gatewayPayload(&b).Budget.Spec.BudgetKey)
}

const (
	orgAnnotationField = "metadata.annotations." + AnnotationOrgID
	keyAnnotationField = "spec.budgetKey"
)

// startsFromTheRoot says whether a field is a path from the root of the budget document, as
// the gateway names it: apiVersion, kind, metadata.<...> or spec.<...>.
func startsFromTheRoot(field string) bool {
	return field == "apiVersion" || field == "kind" ||
		strings.HasPrefix(field, "metadata.") || strings.HasPrefix(field, "spec.")
}

// The field of each refusal in invalidBudgetRequests.
var invalidBudgetFields = map[string]string{
	"bad name":                     "metadata.name",
	"bad key":                      keyAnnotationField,
	"long key":                     keyAnnotationField,
	"long display name":            "spec.displayName",
	"long description":             "spec.description",
	"bad status":                   "spec.status",
	"too many labels":              "metadata.labels",
	"bad label":                    "metadata.labels",
	"repeated label":               "metadata.labels",
	"amount zero":                  "spec.limit.amount",
	"amount text":                  "spec.limit.amount",
	"amount exponent":              "spec.limit.amount",
	"amount negative":              "spec.limit.amount",
	"bad period":                   "spec.limit.period",
	"bad action":                   "spec.limit.action",
	"block point low":              "spec.limit.blockAt",
	"block point high":             "spec.limit.blockAt",
	"block point, allow":           "spec.limit.blockAt",
	"bad split type":               "spec.limit.splitBy.type",
	"split expression on":          "spec.limit.splitBy.expression",
	"split without expression":     "spec.limit.splitBy.expression",
	"split bad expression":         "spec.limit.splitBy.expression",
	"split wrong result":           "spec.limit.splitBy.expression",
	"split long expression":        "spec.limit.splitBy.expression",
	"split against a filter":       "spec.limit.splitBy.type",
	"too many filters":             "spec.filters",
	"bad filter type":              "spec.filters[0].type",
	"attribute filter with id":     "spec.filters[0].id",
	"attribute without expression": "spec.filters[0].expression",
	"filter bad expression":        "spec.filters[0].expression",
	"filter wrong result":          "spec.filters[0].expression",
	"filter long expression":       "spec.filters[0].expression",
	"expression on a project":      "spec.filters[0].expression",
	"empty id":                     "spec.filters[0].id",
	"provider without id":          "spec.filters[0].id",
	"agent with only a project":    "spec.filters[0].project",
	"project on a project":         "spec.filters[0].project",
	"repeated filter":              "spec.filters[1]",
	"any with others":              "spec.filters[0].id",
	"too many exemptions":          "spec.exemptions",
	"project exemption without id": "spec.exemptions[0]",
	"agent exemption no project":   "spec.exemptions[0]",
	"attribute exemption no expr":  "spec.exemptions[0]",
	"exemption bad expression":     "spec.exemptions[0].expression",
	"exemption long expression":    "spec.exemptions[0].expression",
	"bad exemption type":           "spec.exemptions[0].type",
	"no thresholds":                "spec.warnings.thresholds",
	"repeated threshold":           "spec.warnings.thresholds[1]",
	"threshold out of range":       "spec.warnings.thresholds[0]",
	"no channels":                  "spec.warnings.channels",
	"repeated channel":             "spec.warnings.channels[1]",
	"blank channel":                "spec.warnings.channels[0]",
	"unknown channel":              "spec.warnings.channels[0]",
}

// Every error about a budget document names its field as the path from the document root,
// whatever the rule that refused it; the table covers every case of invalidBudgetRequests.
func TestBudgetErrors_NameTheFieldFromTheDocumentRoot(t *testing.T) {
	env := newBudgetTestEnv(t)
	cases := invalidBudgetRequests()
	var missing []string
	for name := range cases {
		if _, ok := invalidBudgetFields[name]; !ok {
			missing = append(missing, name)
		}
	}
	sort.Strings(missing)
	require.Empty(t, missing, "give each refusal its field in invalidBudgetFields")
	assert.Len(t, invalidBudgetFields, len(cases), "and no field for a refusal that is gone")

	for name, mutate := range cases {
		req := guardRequest("guard-budget")
		mutate(&req)
		if name == "split against a filter" {
			req.Filters = []apiv1.BudgetFilter{{Type: "project", Id: strPtr("api-platform")}}
		}
		_, err := env.create(context.Background(), budgetTestOrg, "alice", req)
		be := assertGenericError(t, err, name)
		assert.True(t, startsFromTheRoot(be.Field), "%s: %q is not a path from the document root", name, be.Field)
		assert.Equal(t, invalidBudgetFields[name], be.Field, name)
	}
}

// The same fields on update, which checks the editable fields with the same rules.
func TestBudgetErrors_NameTheFieldFromTheDocumentRootOnUpdate(t *testing.T) {
	env := newBudgetTestEnv(t)
	ctx := context.Background()
	_, err := env.create(ctx, budgetTestOrg, "alice", guardRequest("to-edit"))
	require.NoError(t, err)
	current, err := env.svc.Get(ctx, budgetTestOrg, "to-edit")
	require.NoError(t, err)

	for name, tc := range map[string]struct {
		edit  func(*apiv1.Budget)
		field string
	}{
		"display name": {func(k *apiv1.Budget) { k.Spec.DisplayName = strPtr(strings.Repeat("x", 5000)) }, "spec.displayName"},
		"description":  {func(k *apiv1.Budget) { k.Spec.Description = strPtr(strings.Repeat("x", 5000)) }, "spec.description"},
		"status":       {func(k *apiv1.Budget) { k.Spec.Status = strPtr("paused") }, "spec.status"},
		"amount":       {func(k *apiv1.Budget) { k.Spec.Limit.Amount = "0" }, "spec.limit.amount"},
		"action":       {func(k *apiv1.Budget) { k.Spec.Limit.Action = "pause" }, "spec.limit.action"},
		"block point":  {func(k *apiv1.Budget) { k.Spec.Limit.BlockAt = budgetI32(0) }, "spec.limit.blockAt"},
		"exemption":    {func(k *apiv1.Budget) { k.Spec.Exemptions = []apiv1.BudgetExemption{{Type: "project"}} }, "spec.exemptions[0]"},
		"threshold": {func(k *apiv1.Budget) {
			k.Spec.Warnings = &apiv1.BudgetWarnings{Thresholds: []int32{80, 80}, Channels: []string{"finance-email"}}
		}, "spec.warnings.thresholds[1]"},
		"channel": {func(k *apiv1.Budget) {
			k.Spec.Warnings = &apiv1.BudgetWarnings{Thresholds: []int32{80}, Channels: []string{"nowhere"}}
		}, "spec.warnings.channels[0]"},
		"label":        {func(k *apiv1.Budget) { k.Metadata.Labels = []string{"-bad-"} }, "metadata.labels"},
		"organization": {func(k *apiv1.Budget) { k.Metadata.Annotations = &map[string]string{AnnotationOrgID: "acme"} }, orgAnnotationField},
		"key":          {func(k *apiv1.Budget) { k.Spec.BudgetKey = strPtr("other") }, keyAnnotationField},
		"name":         {func(k *apiv1.Budget) { k.Metadata.Name = "renamed" }, "metadata.name"},
		"period":       {func(k *apiv1.Budget) { k.Spec.Limit.Period = "week" }, "spec.limit.period"},
		"filters":      {func(k *apiv1.Budget) { k.Spec.Filters = nil }, "spec.filters"},
	} {
		kind := *current
		kind.Status = nil
		tc.edit(&kind)
		_, err := env.svc.Update(ctx, budgetTestOrg, "to-edit", kind)
		var be *BudgetError
		if !assert.ErrorAs(t, err, &be, name) {
			continue
		}
		assert.True(t, startsFromTheRoot(be.Field), "%s: %q is not a path from the document root", name, be.Field)
		assert.Equal(t, tc.field, be.Field, name)
	}
}

// A document that is not a Budget names apiVersion or kind; a taken name names metadata.name.
func TestBudgetErrors_NameTheFieldOfTheDocumentItself(t *testing.T) {
	env := newBudgetTestEnv(t)
	ctx := context.Background()
	kind := asKind(guardRequest("a-budget"))
	kind.ApiVersion = "v2"
	_, err := env.svc.Create(ctx, budgetTestOrg, "alice", kind)
	assert.Equal(t, "apiVersion", assertGenericError(t, err, "apiVersion").Field)
	kind = asKind(guardRequest("a-budget"))
	kind.Kind = "Other"
	_, err = env.svc.Create(ctx, budgetTestOrg, "alice", kind)
	assert.Equal(t, "kind", assertGenericError(t, err, "kind").Field)

	_, err = env.create(ctx, budgetTestOrg, "alice", guardRequest("taken"))
	assert.Equal(t, "metadata.name", assertGenericError(t, err, "taken name").Field)

	other := guardRequest("acme-agents")
	other.OrgId = strPtr("acme")
	_, err = env.create(ctx, budgetTestOrg, "alice", other)
	assert.Equal(t, orgAnnotationField, assertGenericError(t, err, "other organization").Field)
}

// Parameters keep their own names: they are not part of a budget document.
func TestBudgetErrors_ParametersKeepTheirNames(t *testing.T) {
	env := newBudgetTestEnv(t)
	ctx := context.Background()
	for name, tc := range map[string]struct {
		call  func() error
		field string
	}{
		"page size": {func() error { _, err := env.svc.List(ctx, budgetTestOrg, nil, nil, "", "", 1000, 0); return err }, "limit"},
		"offset":    {func() error { _, err := env.svc.List(ctx, budgetTestOrg, nil, nil, "", "", 10, -1); return err }, "offset"},
		"status":    {func() error { _, err := env.svc.List(ctx, budgetTestOrg, nil, nil, "", "paused", 10, 0); return err }, "status"},
		"search": {func() error {
			_, err := env.svc.List(ctx, budgetTestOrg, nil, nil, strings.Repeat("a", 5000), "", 10, 0)
			return err
		}, "search"},
		"filter": {func() error {
			_, err := env.svc.List(ctx, budgetTestOrg, []string{"nonsense"}, nil, "", "", 10, 0)
			return err
		}, "filter[0]"},
		"usage page size": {func() error { _, err := env.svc.Usage(ctx, budgetTestOrg, "x", 1000, 0); return err }, "limit"},
		"usage offset":    {func() error { _, err := env.svc.Usage(ctx, budgetTestOrg, "x", 10, -1); return err }, "offset"},
		"on existing": {func() error {
			_, err := env.svc.Import(ctx, budgetTestOrg, "alice", strings.NewReader("name,amount,period,action\nx,1,day,block\n"), true, "sideways")
			return err
		}, "onExisting"},
	} {
		var be *BudgetError
		if assert.ErrorAs(t, tc.call(), &be, name) {
			assert.Equal(t, tc.field, be.Field, name)
		}
	}
}

// A CSV row error names the column of the field it is about, as before.
func TestBudgetImport_ColumnOfEachDocumentField(t *testing.T) {
	req := budgetRequest{Filters: []apiv1.BudgetFilter{
		{Type: "llmProvider"}, {Type: "project"}, {Type: "agent"}, {Type: "apiKey"}, {Type: "attribute"},
	}}
	for field, column := range map[string]string{
		"metadata.name":                 "name",
		"spec.displayName":              "displayName",
		"spec.description":              "description",
		"metadata.labels":               "labels",
		"spec.limit.amount":             "amount",
		"spec.limit.period":             "period",
		"spec.limit.action":             "action",
		"spec.limit.blockAt":            "blockAt",
		"spec.limit.splitBy.type":       "splitBy",
		"spec.limit.splitBy.expression": "splitByExpression",
		"spec.filters[0].id":            "llmProvider",
		"spec.filters[1].id":            "project",
		"spec.filters[2].project":       "agent",
		"spec.filters[3].id":            "apiKey",
		"spec.filters[4].expression":    "attributes",
		"spec.exemptions":               "exemptions",
		"spec.exemptions[1].expression": "exemptions",
		"spec.warnings.thresholds":      "thresholds",
		"spec.warnings.thresholds[2]":   "thresholds",
		"spec.warnings.channels":        "channels",
		"spec.warnings.channels[0]":     "channels",
		"spec.status":                   "",
		"spec.filters":                  "",
		"spec.budgetKey":                "",
	} {
		assert.Equal(t, column, budgetCSVColumn(field, req), field)
	}
}

// importCSV is an example, in the test environment's names.
const importCSV = `name,displayName,amount,period,action,blockAt,splitBy,splitByExpression,llmProvider,project,agent,apiKey,attributes,exemptions,thresholds,channels
choreo-monthly,Choreo monthly ceiling,10000,month,block,99,,,,,,,,"[{""type"": ""project"", ""id"": ""api-platform""}]",50;80;100,finance-email
api-platform-agents,"API Platform, per agent",100,month,block,,agent,,openai,api-platform,,,,"[{""type"": ""agent"", ""project"": ""api-platform"", ""id"": ""hotel-booking""}]",80;100,platform-slack
api-platform-cap,API Platform cap,500,month,block,,llmProvider,,,api-platform,,,,,80,finance-email
rnd-per-user,"R&D, per user",20,day,block,,attribute,"request.Auth.Claims[""email""]",,,,,"[""'research' in request.Auth.Claims[\""groups\""]""]",,80;100,finance-email
ci-key-daily,,20,day,block,,,,,,,ci-pipeline,,,,
hotel-booking-daily,,5,day,allow,,,,,,api-platform/hotel-booking,,,,,
`

func importBudgets(t *testing.T, env *budgetTestEnv, file string, dryRun bool) *apiv1.BudgetImportResult {
	t.Helper()
	result, err := env.svc.Import(context.Background(), budgetTestOrg, "alice", strings.NewReader(file), dryRun, "")
	require.NoError(t, err)
	return result
}

func TestBudgetImport_CreatesEveryRow(t *testing.T) {
	env := newBudgetTestEnv(t)
	result := importBudgets(t, env, importCSV, false)

	assert.True(t, result.Applied)
	assert.False(t, result.DryRun)
	assert.Equal(t, apiv1.BudgetImportSummary{Valid: 6, Created: 6}, result.Summary)
	require.Len(t, result.Results, 6)
	assert.Equal(t, int32(2), result.Results[0].Row, "the header is row 1")
	assert.Equal(t, "choreo-monthly", *result.Results[0].Name)
	assert.Empty(t, result.Results[0].Errors)

	require.Len(t, env.created, 6)
	byName := map[string]gwmodels.Budget{}
	for _, b := range env.created {
		byName[b.Name] = b
		assert.Equal(t, "alice", b.CreatedBy)
	}

	org := byName["choreo-monthly"].Configuration
	assert.Equal(t, int32(99), *org.Limit.BlockAt)
	assert.Equal(t, []int32{50, 80, 100}, org.Warnings.Thresholds)
	assert.Equal(t, []string{"finance-email"}, org.Warnings.Channels, "channels are named in the file and stored by name")

	agents := byName["api-platform-agents"]
	stored, err := json.Marshal(agents.Configuration.Filters)
	require.NoError(t, err)
	assert.JSONEq(t, `[
		{"type": "llmProvider", "id": "openai"},
		{"type": "project", "id": "api-platform"}
	]`, string(stored), "the llmProvider column, then the project column; a project's channels are available to it")
	assert.Equal(t, &gwmodels.BudgetSplit{Type: "agent"}, agents.Configuration.Limit.SplitBy)
	assert.Equal(t, "hotel-booking", *agents.Configuration.Exemptions[0].ID)

	limitedProject := byName["api-platform-cap"]
	assert.Equal(t, "llmProvider", limitedProject.Configuration.Limit.SplitBy.Type)
	assert.Equal(t, "api-platform", *limitedProject.Configuration.Filters[0].ID)

	users := byName["rnd-per-user"].Configuration
	require.Len(t, users.Filters, 1)
	assert.Equal(t, "attribute", users.Filters[0].Type, "each attributes item is an attribute filter")
	assert.Equal(t, `'research' in request.Auth.Claims["groups"]`, *users.Filters[0].Expression)
	assert.Equal(t, `request.Auth.Claims["email"]`, *users.Limit.SplitBy.Expression)

	key := byName["ci-key-daily"]
	assert.Equal(t, "ci-key-daily", key.Configuration.DisplayName, "no displayName: the name is shown")
	assert.Equal(t, "apiKey", key.Configuration.Filters[0].Type)
	assert.Nil(t, key.Configuration.Limit.SplitBy, "no splitBy: one shared limit")
	assert.Nil(t, key.Configuration.Warnings)

	agent := byName["hotel-booking-daily"].Configuration.Filters
	require.Len(t, agent, 1, "an agent carries its project: no project filter is added")
	assert.Equal(t, "hotel-booking", *agent[0].ID)
	assert.Equal(t, "api-platform", *agent[0].Project)

	assert.Len(t, env.sender.sent, 6, "each saved budget goes to the gateways")
}

func TestBudgetImport_DryRunSavesNothing(t *testing.T) {
	env := newBudgetTestEnv(t)
	result := importBudgets(t, env, importCSV, true)
	assert.True(t, result.DryRun)
	assert.False(t, result.Applied)
	assert.Equal(t, int32(6), result.Summary.Valid)
	assert.Empty(t, env.budgets.CreateManyForControlPlaneCalls())
	assert.Empty(t, env.sender.sent)
}

func TestBudgetImport_ReportsEachRowsErrorsAndSavesNothing(t *testing.T) {
	env := newBudgetTestEnv(t)
	createTestBudget(t, env, "existing")
	env.created, env.sender.sent = nil, nil
	file := `name,amount,period,action,blockAt,project,agent,exemptions,thresholds,channels
good,100,month,block,,,,,,
bad-amount,ten,month,block,,,,,,
bad-block-at,100,month,block,most,,,,,
no-such-agent,100,month,block,,,api-platform/ghost,,,
no-such-channel,100,month,block,,,,,80,pagerduty
bad-json,100,month,block,,,,[{,,
existing,100,month,block,,,,,,
good,50,day,allow,,,,,,
bad-agent,100,month,block,,,ghost,,,
`

	result := importBudgets(t, env, file, false)
	assert.False(t, result.Applied)
	assert.Equal(t, apiv1.BudgetImportSummary{Valid: 1, Error: 8, Created: 1}, result.Summary)
	assert.Empty(t, env.budgets.CreateManyForControlPlaneCalls(), "one bad row and nothing is saved")
	assert.Empty(t, env.sender.sent)

	type cell struct{ column, code string }
	got := map[int32]cell{}
	for _, r := range result.Results {
		if len(r.Errors) > 0 {
			column := ""
			if r.Errors[0].Column != nil {
				column = *r.Errors[0].Column
			}
			got[r.Row] = cell{column, r.Errors[0].Code}
			assert.NotEmpty(t, r.Errors[0].Message)
		}
	}
	assert.Equal(t, map[int32]cell{
		3:  {"amount", httpx.ErrCodeValidation},
		4:  {"blockAt", httpx.ErrCodeValidation},
		5:  {"agent", gwerr.ErrCodeReferenceNotFound},
		6:  {"channels", gwerr.ErrCodeChannelNotAvailable},
		7:  {"exemptions", httpx.ErrCodeValidation},
		8:  {"name", gwerr.ErrCodeBudgetAlreadyExists},
		9:  {"name", gwerr.ErrCodeBudgetNameRepeated},
		10: {"agent", httpx.ErrCodeValidation},
	}, got)
}

func TestBudgetImport_RefusesAFileItCannotRead(t *testing.T) {
	many := "name,amount,period,action\n" + strings.Repeat("x,1,day,allow\n", maxBudgetImportRows+1)
	cases := map[string]string{
		"empty":            "",
		"header only":      "name,amount,period,action\n",
		"unknown column":   "name,amount,period,action,owner\nx,1,day,allow,me\n",
		"no orgId column":  "name,orgId,amount,period,action\nx,choreo,1,day,allow\n",
		"repeated column":  "name,amount,period,action,name\nx,1,day,allow,y\n",
		"missing required": "name,amount,period\nx,1,day\n",
		"short row":        "name,amount,period,action\nx,1,day\n",
		"bad quotes":       "name,amount,period,action\n\"x,1,day,allow\n",
		"too many rows":    many,
	}
	for name, file := range cases {
		t.Run(name, func(t *testing.T) {
			env := newBudgetTestEnv(t)
			_, err := env.svc.Import(context.Background(), budgetTestOrg, "alice", strings.NewReader(file), false, "")
			assert.Equal(t, gwerr.ErrCodeInvalidCSV, budgetErrorCode(t, err))
			assert.Empty(t, env.created)
		})
	}
}

func TestBudgetImport_ReadsAnyColumnOrderAndAByteOrderMark(t *testing.T) {
	env := newBudgetTestEnv(t)
	result := importBudgets(t, env, "\xEF\xBB\xBFaction, period ,amount,name\nallow,day,5,tiny\n", false)
	require.True(t, result.Applied)
	require.Len(t, env.created, 1)
	b := env.created[0]
	assert.Equal(t, "tiny", b.Name)
	assert.Equal(t, "5", b.Configuration.Limit.Amount)
	assert.Equal(t, "allow", b.Configuration.Limit.Action)
}

func TestBudgetImport_ANameTakenWhileSavingSavesNothing(t *testing.T) {
	env := newBudgetTestEnv(t)
	env.budgets.CreateManyForControlPlaneFunc = func(context.Context, []*gwmodels.Budget, []string, []*gwmodels.Budget) error {
		return &gwrepo.BudgetNameTakenError{Name: "second"}
	}
	result := importBudgets(t, env, "name,amount,period,action\nfirst,1,day,allow\nsecond,1,day,allow\n", false)
	assert.False(t, result.Applied)
	assert.Equal(t, apiv1.BudgetImportSummary{Valid: 1, Error: 1, Created: 1}, result.Summary)
	assert.Equal(t, "name", *result.Results[1].Errors[0].Column)
	assert.Equal(t, gwerr.ErrCodeBudgetAlreadyExists, result.Results[1].Errors[0].Code)
	assert.Empty(t, env.sender.sent)
}

func TestBudgetService_DisplayNameDefaultsToTheName(t *testing.T) {
	env := newBudgetTestEnv(t)
	req := budgetTestRequest()
	req.DisplayName = nil
	resp, err := env.create(context.Background(), budgetTestOrg, "alice", req)
	require.NoError(t, err)
	assert.Equal(t, req.Name, *resp.Spec.DisplayName)

	updated, err := env.update(context.Background(), budgetTestOrg, req.Name, budgetUpdateRequest{
		DisplayName: strPtr(" "), Limit: budgetUpdateLimit{Amount: "100.00", Action: "block"},
	})
	require.NoError(t, err)
	assert.Equal(t, req.Name, *updated.Spec.DisplayName)
}

// existingBudgetEnv has a control-plane budget "team-a" ($100 a month, project api-platform
// filter).
func existingBudgetEnv(t *testing.T) *budgetTestEnv {
	t.Helper()
	env := newBudgetTestEnv(t)
	_, err := env.create(context.Background(), budgetTestOrg, "alice", budgetRequest{
		Name: "team-a", DisplayName: strPtr("Team A"),
		Limit:   apiv1.BudgetLimit{Amount: "100", Period: "month", Action: "block"},
		Filters: []apiv1.BudgetFilter{{Type: "project", Id: strPtr("api-platform")}},
	})
	require.NoError(t, err)
	env.created, env.sender.sent = nil, nil
	return env
}

const existingCSV = "name,displayName,amount,period,action,project,thresholds,channels\n" +
	"team-a,Team A (raised),250,month,allow,api-platform,80,finance-email\n" +
	"new-one,,10,day,block,,,\n"

func TestBudgetImport_AnExistingNameFailsWithAHintByDefault(t *testing.T) {
	env := existingBudgetEnv(t)
	result := importBudgets(t, env, existingCSV, false)
	assert.False(t, result.Applied)
	require.Len(t, result.Results[0].Errors, 1)
	e := result.Results[0].Errors[0]
	assert.Equal(t, gwerr.ErrCodeBudgetAlreadyExists, e.Code)
	assert.Equal(t, "name", *e.Column)
	assert.Equal(t, msgExists, e.Message)
	assert.Empty(t, env.created, "nothing is saved")
}

func TestBudgetImport_SkipLeavesAnExistingBudgetAsItIs(t *testing.T) {
	env := existingBudgetEnv(t)
	result, err := env.svc.Import(context.Background(), budgetTestOrg, "alice", strings.NewReader(existingCSV), false, OnExistingSkip)
	require.NoError(t, err)
	assert.True(t, result.Applied)
	assert.Equal(t, apiv1.BudgetImportSummary{Valid: 2, Created: 1, Skipped: 1}, result.Summary)
	assert.Equal(t, "skip", *result.Results[0].Action)
	assert.Equal(t, "create", *result.Results[1].Action)
	assert.Equal(t, "100", env.store["team-a"].Configuration.Limit.Amount, "left as it is")
	assert.Equal(t, []string{"created:new-one:active"}, env.sender.sent)
}

func TestBudgetImport_UpdateReplacesTheEditableFields(t *testing.T) {
	env := existingBudgetEnv(t)
	result, err := env.svc.Import(context.Background(), budgetTestOrg, "alice", strings.NewReader(existingCSV), false, OnExistingUpdate)
	require.NoError(t, err)
	require.True(t, result.Applied, "%+v", result.Results)
	assert.Equal(t, apiv1.BudgetImportSummary{Valid: 2, Created: 1, Updated: 1}, result.Summary)
	assert.Equal(t, "update", *result.Results[0].Action)
	updated := env.store["team-a"].Configuration
	assert.Equal(t, "250", updated.Limit.Amount)
	assert.Equal(t, "allow", updated.Limit.Action)
	assert.Equal(t, "Team A (raised)", updated.DisplayName)
	assert.Equal(t, []string{"finance-email"}, updated.Warnings.Channels)
	assert.Equal(t, "active", updated.Status, "the status stays")
	assert.ElementsMatch(t, []string{"updated:team-a:active", "created:new-one:active"}, env.sender.sent)
}

func TestBudgetImport_UpdateRefusesFixedChangesAndOtherNames(t *testing.T) {
	env := existingBudgetEnv(t)
	file := "name,amount,period,action,project\n" +
		"team-a,250,day,allow,api-platform\n" +
		"openai,1,day,allow,\n"
	result, err := env.svc.Import(context.Background(), budgetTestOrg, "alice", strings.NewReader(file), true, OnExistingUpdate)
	require.NoError(t, err)
	require.Equal(t, int32(2), result.Summary.Error)

	period := result.Results[0].Errors[0]
	assert.Equal(t, "period", *period.Column, "the period is fixed after creation")
	assert.Equal(t, httpx.ErrCodeValidation, period.Code)
	other := result.Results[1].Errors[0]
	assert.Equal(t, gwerr.ErrCodeBudgetAlreadyExists, other.Code, "a name held by another kind is never overwritten")
	assert.Equal(t, msgExists, other.Message)
}

func TestBudgetImport_RefusesAnUnknownOnExisting(t *testing.T) {
	env := newBudgetTestEnv(t)
	_, err := env.svc.Import(context.Background(), budgetTestOrg, "alice", strings.NewReader(existingCSV), true, "overwrite")
	assert.Equal(t, httpx.ErrCodeValidation, budgetErrorCode(t, err))
}

// A row lists every column that is wrong on its own, not only the first.
func TestBudgetImport_ListsEveryBadColumnOfARow(t *testing.T) {
	env := newBudgetTestEnv(t)
	file := "name,amount,period,action,splitBy,blockAt,thresholds\n" +
		"Bad Row,0100,decade,maybe,each,150,80;5000\n"
	result, err := env.svc.Import(context.Background(), budgetTestOrg, "alice", strings.NewReader(file), true, "")
	require.NoError(t, err)
	require.Len(t, result.Results, 1)
	columns := map[string]bool{}
	for _, e := range result.Results[0].Errors {
		columns[e.GetColumn()] = true
	}
	for _, c := range []string{"name", "amount", "period", "action", "splitBy", "blockAt", "thresholds"} {
		assert.True(t, columns[c], "column %s is reported", c)
	}
	assert.Empty(t, env.created, "nothing is stored")
}

func TestBudgetImport_AStarIsTheIdLessFilter(t *testing.T) {
	env := newBudgetTestEnv(t)
	file := "name,amount,period,action,splitBy,project,agent,apiKey\n" +
		"any-agent-daily,5,day,block,llmProvider,*,*,*\n"
	result := importBudgets(t, env, file, false)
	require.Len(t, result.Results, 1)
	assert.Empty(t, result.Results[0].Errors)
	require.Len(t, env.created, 1)
	stored, err := json.Marshal(env.created[0].Configuration.Filters)
	require.NoError(t, err)
	assert.JSONEq(t, `[{"type": "project"}, {"type": "agent"}, {"type": "apiKey"}]`, string(stored),
		"'*' is any project, agent or API key")

	env = newBudgetTestEnv(t)
	result = importBudgets(t, env, "name,amount,period,action,llmProvider\nany-provider,5,day,block,*\n", true)
	require.Len(t, result.Results, 1)
	assert.NotEmpty(t, result.Results[0].Errors, "an llmProvider filter always names its provider")
}

func TestBudgetImport_ReadsLabelsAndPointsAtABadOne(t *testing.T) {
	env := newBudgetTestEnv(t)
	file := "name,amount,period,action,labels\n" +
		"labelled,5,day,block,shop; finance\n"
	result := importBudgets(t, env, file, false)
	require.Len(t, result.Results, 1)
	assert.Empty(t, result.Results[0].Errors)
	require.Len(t, env.created, 1)
	assert.Equal(t, []string{"shop", "finance"}, env.created[0].Configuration.Labels)

	env = newBudgetTestEnv(t)
	result = importBudgets(t, env, "name,amount,period,action,labels\nbad-label,5,day,block,two words\n", true)
	require.Len(t, result.Results, 1)
	require.NotEmpty(t, result.Results[0].Errors)
	assert.Equal(t, "labels", *result.Results[0].Errors[0].Column, "the error points at the labels cell")
}

func TestBudgetImport_SeveralValuesInACellAreAlternatives(t *testing.T) {
	env := newBudgetTestEnv(t)
	file := "name,amount,period,action,llmProvider,project,agent\n" +
		"two-projects,5,day,block,openai,api-platform;billing,\n" +
		"two-agents,5,day,allow,,,api-platform/hotel-booking;billing/invoice-bot\n"
	result := importBudgets(t, env, file, false)
	require.Len(t, result.Results, 2)
	assert.Empty(t, result.Results[0].Errors)
	assert.Empty(t, result.Results[1].Errors)
	require.Len(t, env.created, 2)
	stored, err := json.Marshal(env.created[0].Configuration.Filters)
	require.NoError(t, err)
	assert.JSONEq(t, `[{"type": "llmProvider", "id": "openai"}, {"type": "project", "id": "api-platform"}, {"type": "project", "id": "billing"}]`,
		string(stored), "one filter for each value")
	stored, err = json.Marshal(env.created[1].Configuration.Filters)
	require.NoError(t, err)
	assert.JSONEq(t, `[{"type": "agent", "project": "api-platform", "id": "hotel-booking"}, {"type": "agent", "project": "billing", "id": "invoice-bot"}]`,
		string(stored), "an agent is <project>/<agent>")
}

func TestBudgetImport_ABadCellNamesItsColumnAndValue(t *testing.T) {
	env := newBudgetTestEnv(t)
	file := "name,amount,period,action,project,agent,apiKey\n" +
		"star-and-more,5,day,block,*;billing,,\n" +
		"bad-agent,5,day,block,,api-platform/hotel-booking;nope,\n" +
		"listed-twice,5,day,block,billing;billing,,\n" +
		"nothing-listed,5,day,block,,,;\n" +
		"unknown-project,5,day,block,api-platform;nowhere,,\n"
	result := importBudgets(t, env, file, true)
	require.Len(t, result.Results, 5)
	want := []struct{ column, message string }{
		{"project", msgFilter},
		{"agent", msgFilter},
		{"project", msgFilter},
		{"apiKey", msgFilter},
		{"project", ""},
	}
	for i, w := range want {
		errs := result.Results[i].Errors
		require.NotEmpty(t, errs, "row %d", i+1)
		assert.Equal(t, w.column, errs[0].GetColumn(), "row %d", i+1)
		assert.Contains(t, errs[0].Message, w.message, "row %d", i+1)
	}
	assert.Empty(t, env.created, "a dry run stores nothing")
}

var (
	budgetGwEgress  = uuid.MustParse("0193f1c2-0000-7000-8000-0000000000f1")
	budgetGwBoth    = uuid.MustParse("0193f1c2-0000-7000-8000-0000000000f2")
	budgetGwIngress = uuid.MustParse("0193f1c2-0000-7000-8000-0000000000f3")
)

// newBudgetGatewaysEnv has an egress and a both gateway, an ingress gateway and a budget.
func newBudgetGatewaysEnv(t *testing.T) (*BudgetGateways, *recordingEventHub, *[]gwrepo.GatewayFilterOptions) {
	t.Helper()
	var filters []gwrepo.GatewayFilterOptions
	gateways := map[uuid.UUID]*gwmodels.Gateway{
		budgetGwEgress:  {UUID: budgetGwEgress, OUID: budgetTestOrg, GatewayFunctionalityType: gwmodels.GatewayRoleEgress},
		budgetGwBoth:    {UUID: budgetGwBoth, OUID: budgetTestOrg, GatewayFunctionalityType: gwmodels.GatewayRoleBoth},
		budgetGwIngress: {UUID: budgetGwIngress, OUID: budgetTestOrg, GatewayFunctionalityType: gwmodels.GatewayRoleIngress},
	}
	gatewayRepo := &gwrepomocks.GatewayRepositoryMock{
		ListWithFiltersCtxFunc: func(_ context.Context, f gwrepo.GatewayFilterOptions) ([]*gwmodels.Gateway, error) {
			filters = append(filters, f)
			out := []*gwmodels.Gateway{}
			for _, gw := range []uuid.UUID{budgetGwEgress, budgetGwBoth} {
				out = append(out, gateways[gw])
			}
			return out, nil
		},
		GetByUUIDFunc: func(id string) (*gwmodels.Gateway, error) {
			return gateways[uuid.MustParse(id)], nil
		},
	}
	updated := time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC)
	budgets := &gwrepomocks.BudgetRepositoryMock{
		ListFunc: func(context.Context, string) ([]gwmodels.Budget, error) {
			return []gwmodels.Budget{
				{
					ID: uuid.MustParse("0193f1c2-0000-7000-8000-0000000000b1"), Name: "org-monthly", Key: "org-monthly-0a1b2c3d",
					OrgID: budgetTestOrg, Configuration: budgetConfigForTest("Org monthly"), UpdatedAt: updated,
				},
			}, nil
		},
	}
	hub := &recordingEventHub{}
	return NewBudgetGateways(NewGatewayEventsService(hub), gatewayRepo, budgets), hub, &filters
}

func budgetConfigForTest(displayName string) gwmodels.BudgetConfig {
	return gwmodels.BudgetConfig{
		DisplayName: displayName, Status: "active",
		Limit:      gwmodels.BudgetLimit{Amount: "5000", Period: "month", Action: "block", BlockAt: budgetI32(100)},
		Filters:    []gwmodels.BudgetFilter{{Type: "attribute", Expression: strPtr(budgetGroupExpr)}},
		Exemptions: []gwmodels.BudgetExemption{},
		Warnings:   &gwmodels.BudgetWarnings{Thresholds: []int32{80}, Channels: []string{"finance-email"}},
	}
}

func mustJSON(t *testing.T, value any) []byte {
	t.Helper()
	raw, err := json.Marshal(value)
	require.NoError(t, err)
	return raw
}

func TestBudgetGateways_SendsToTheEgressGatewaysOfTheBudget(t *testing.T) {
	g, hub, filters := newBudgetGatewaysEnv(t)
	b := &gwmodels.Budget{
		ID: uuid.MustParse("0193f1c2-0000-7000-8000-0000000000b1"), Name: "org-monthly", Key: "org-monthly-0a1b2c3d",
		OrgID: budgetTestOrg, Configuration: budgetConfigForTest("Org monthly"),
		UpdatedAt: time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC),
	}
	g.SendBudget(context.Background(), b, true)

	require.Len(t, *filters, 1)
	assert.Equal(t, gwmodels.EgressGatewayRoles, (*filters)[0].FunctionalityTypeIn)
	assert.Nil(t, (*filters)[0].EnvironmentID, "every egress gateway of the organization")
	require.Len(t, hub.published, 2)
	assert.ElementsMatch(t, []string{budgetGwEgress.String(), budgetGwBoth.String()},
		[]string{hub.published[0].GatewayID, hub.published[1].GatewayID})

	evt := hub.published[0]
	assert.Equal(t, b.ID.String(), evt.EntityID, "keyed by the budget, so a replay keeps its latest state")
	var envelope struct {
		Type    string                        `json:"type"`
		Payload gwmodels.BudgetGatewayPayload `json:"payload"`
	}
	require.NoError(t, json.Unmarshal([]byte(evt.EventData), &envelope))
	assert.Equal(t, BudgetEventCreated, envelope.Type)
	assert.Equal(t, b.ID.String(), envelope.Payload.BudgetID)
	assert.Equal(t, b.UpdatedAt, envelope.Payload.UpdatedAt)
	assert.Equal(t, "org-monthly", envelope.Payload.Budget.Metadata.Name)
	assert.Equal(t, "org-monthly-0a1b2c3d", envelope.Payload.Budget.Spec.BudgetKey, "the stored key")
	assert.Equal(t, b.Configuration.Filters, envelope.Payload.Budget.Spec.Filters, "the same filters as the control plane")
	// A gateway refuses a field it does not know, so the whole document is checked.
	var sent struct {
		Budget json.RawMessage `json:"budget"`
	}
	require.NoError(t, json.Unmarshal([]byte(envelopePayload(t, evt.EventData)), &sent))
	assert.JSONEq(t, `{
		"apiVersion": "gateway.choreolabs.com/v1",
		"kind": "Budget",
		"metadata": {"name": "org-monthly"},
		"spec": {
			"budgetKey": "org-monthly-0a1b2c3d",
			"status": "active",
			"limit": {"amount": "5000", "period": "month", "action": "block", "blockAt": 100},
			"filters": [{"type": "attribute", "expression": `+string(mustJSON(t, budgetGroupExpr))+`}],
			"exemptions": []
		}
	}`, string(sent.Budget), "without display name, description and warnings")

	hub.published = nil
	g.SendBudget(context.Background(), b, false)
	g.SendBudgetDeleted(context.Background(), b)
	require.Len(t, hub.published, 4)
	require.NoError(t, json.Unmarshal([]byte(hub.published[0].EventData), &envelope))
	assert.Equal(t, BudgetEventUpdated, envelope.Type)
	require.NoError(t, json.Unmarshal([]byte(hub.published[2].EventData), &envelope))
	assert.Equal(t, BudgetEventDeleted, envelope.Type)
	assert.JSONEq(t, `{"budgetId":"`+b.ID.String()+`"}`, envelopePayload(t, hub.published[2].EventData))
}

func envelopePayload(t *testing.T, data string) string {
	t.Helper()
	var envelope struct {
		Payload json.RawMessage `json:"payload"`
	}
	require.NoError(t, json.Unmarshal([]byte(data), &envelope))
	return string(envelope.Payload)
}

func TestBudgetGateways_ForGatewayListsTheBudgetsItEnforces(t *testing.T) {
	g, _, _ := newBudgetGatewaysEnv(t)
	got, err := g.ForGatewayID(context.Background(), budgetTestOrg, budgetGwEgress.String())
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "0193f1c2-0000-7000-8000-0000000000b1", got[0].BudgetID)
	assert.Equal(t, "org-monthly", got[0].Budget.Metadata.Name)
	assert.Equal(t, "org-monthly-0a1b2c3d", got[0].Budget.Spec.BudgetKey, "the same payload as an event")

	got, err = g.ForGatewayID(context.Background(), budgetTestOrg, budgetGwIngress.String())
	require.NoError(t, err)
	assert.Empty(t, got, "an ingress gateway enforces no budgets")
	assert.NotNil(t, got, "an empty list, not null")

	_, err = g.ForGatewayID(context.Background(), "another-org", budgetGwEgress.String())
	assert.ErrorIs(t, err, gwerr.ErrGatewayNotFound)
}

const (
	reportSource  = "6f1c1e0a-0000-4000-8000-000000000001"
	reportSource2 = "9a1c7d20-55e4-4b0f-b3c1-0d6e8f2a7b41"
)

// sourceRowJSON is one wire row; "cost" and the counters are written as given so a test
// can make them wrong.
func sourceRowJSON(source, key, month, cost, missing, unavailable string) string {
	quoted, _ := json.Marshal(source)
	return fmt.Sprintf(`{"source":%s,"month":%q,"costKey":%q,"project":"api-platform","agent":"support-agent","apiKey":"","user":"","llmProvider":"openai","model":"gpt-4o","cost":%s,"missingPriceRequests":%s,"usageUnavailableRequests":%s}`,
		quoted, month, key, cost, missing, unavailable)
}

// costRowJSON is a wire row of reportSource.
func costRowJSON(key, month, cost, missing, unavailable string) string {
	return sourceRowJSON(reportSource, key, month, cost, missing, unavailable)
}

func reportPayload(rows ...string) json.RawMessage {
	return json.RawMessage(`{"rows":[` + strings.Join(rows, ",") + `]}`)
}

// recordCall records what the repository was asked to keep.
type recordCall struct {
	ou   string
	rows []gwmodels.CostUsage
}

// costServiceWithRecord is a cost service whose writes go to record; calls holds every
// write that succeeded.
func costServiceWithRecord(t *testing.T, record func(ctx context.Context, call recordCall) error) (*costService, *[]recordCall) {
	t.Helper()
	s, repo := newCostTestService(nil)
	calls := &[]recordCall{}
	repo.RecordFunc = func(ctx context.Context, ou string, rows []gwmodels.CostUsage) error {
		c := recordCall{ou, rows}
		if err := record(ctx, c); err != nil {
			return err
		}
		*calls = append(*calls, c)
		return nil
	}
	return s, calls
}

func acceptRecord(context.Context, recordCall) error { return nil }

// holdAndWrite takes one message of rows and writes what is held.
func holdAndWrite(s *costService, ou string, rows ...string) {
	s.HoldCostReport(ou, reportPayload(rows...))
	s.WriteCostTotals(context.Background())
}

// writtenCosts are the rows of every write as "<cost key>/<source>" -> "<cost> <missing> <unavailable>".
func writtenCosts(calls []recordCall) map[string]string {
	out := map[string]string{}
	for _, c := range calls {
		for _, r := range c.rows {
			out[r.CostKey.String()+"/"+r.Source] = fmt.Sprintf("%s %d %d", r.Cost, r.MissingPriceRequests, r.UsageUnavailableRequests)
		}
	}
	return out
}

func TestCostReport_WritesTheValidRowsAndSkipsTheRest(t *testing.T) {
	bounded := false
	s, calls := costServiceWithRecord(t, func(ctx context.Context, _ recordCall) error {
		_, bounded = ctx.Deadline()
		return nil
	})
	key, oldest := uuid.NewString(), uuid.NewString()
	holdAndWrite(s, budgetTestOrg,
		costRowJSON(key, "2026-11-17", `"80.14"`, "3", "1"), // any day of a month is that month
		costRowJSON(oldest, "2026-09-01", `"1"`, "0", "0"),
		costRowJSON(uuid.NewString(), "2026-08-01", `"1"`, "0", "0"),                                        // older than the kept months
		costRowJSON(uuid.NewString(), "not-a-date", `"1"`, "0", "0"),                                        // bad month
		costRowJSON("x", "2026-11-01", `"1"`, "0", "0"),                                                     // bad costKey
		strings.Replace(costRowJSON(uuid.NewString(), "2026-11-01", `"1"`, "0", "0"), `"openai"`, `" "`, 1), // blank provider
		strings.Replace(costRowJSON(uuid.NewString(), "2026-11-01", `"1"`, "0", "0"), `"openai"`, `"open\u0000ai"`, 1),
	)
	require.Len(t, *calls, 1)
	assert.True(t, bounded, "a write is bounded in time")
	c := (*calls)[0]
	assert.Equal(t, budgetTestOrg, c.ou)
	assert.Equal(t, map[string]string{key + "/" + reportSource: "80.14 3 1", oldest + "/" + reportSource: "1 0 0"}, writtenCosts(*calls))
	for _, r := range c.rows {
		if r.CostKey.String() != key {
			continue
		}
		assert.Equal(t, budgetTestOrg, r.OUID)
		assert.Equal(t, time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), r.Month)
		assert.Equal(t, map[string]string{
			"project": "api-platform", "agent": "support-agent", "llmProvider": "openai", "model": "gpt-4o",
		}, r.Dimensions, "an empty value leaves its key out, and the source is no dimension")
	}
}

func TestCostReport_RowsOfTheWrongShapeAreSkipped(t *testing.T) {
	s, calls := costServiceWithRecord(t, acceptRecord)
	key := uuid.NewString()
	bad := func(cost, missing, unavailable string) string {
		return costRowJSON(uuid.NewString(), "2026-11-01", cost, missing, unavailable)
	}
	holdAndWrite(s, budgetTestOrg,
		costRowJSON(key, "2026-11-01", `"1.5"`, "0", "0"),
		`null`, `"not an object"`, `7`,
		bad(`1.5`, "0", "0"),                    // amount is not a string
		bad(`"1"`, "-1", "0"),                   // negative counter
		bad(`"1"`, "1.5", "0"),                  // non-integer counter
		bad(`"1"`, `"2"`, "0"),                  // counter as text
		bad(`"1"`, "0", "1e3"),                  // counter in exponent form
		bad(`"1"`, "99999999999999999999", "0"), // counter over int64
	)
	assert.Equal(t, map[string]string{key + "/" + reportSource: "1.5 0 0"}, writtenCosts(*calls))
}

func TestCostReport_NonCanonicalAmountsSkipTheRow(t *testing.T) {
	s, calls := costServiceWithRecord(t, acceptRecord)
	key := uuid.NewString()
	rows := []string{costRowJSON(key, "2026-11-01", `"42.1"`, "0", "0")}
	for _, v := range []string{"ten", "+5", "1/3", "0x10", "1e100", " 5", "5.", ".5", "-1", "00.5", ""} {
		rows = append(rows, costRowJSON(uuid.NewString(), "2026-11-01", fmt.Sprintf("%q", v), "0", "0"))
	}
	holdAndWrite(s, budgetTestOrg, rows...)
	assert.Equal(t, map[string]string{key + "/" + reportSource: "42.1 0 0"}, writtenCosts(*calls))
}

func TestCostReport_ABadSourceSkipsTheRow(t *testing.T) {
	s, calls := costServiceWithRecord(t, acceptRecord)
	key, longest := uuid.NewString(), strings.Repeat("é", maxCostSourceLen)
	rows := []string{
		sourceRowJSON(longest, key, "2026-11-01", `"1"`, "0", "0"),
		strings.Replace(costRowJSON(uuid.NewString(), "2026-11-01", `"1"`, "0", "0"), `"source"`, `"other"`, 1), // no source
	}
	for _, source := range []string{"", strings.Repeat("a", maxCostSourceLen+1), "a\nb", "a\x00b"} {
		rows = append(rows, sourceRowJSON(source, uuid.NewString(), "2026-11-01", `"1"`, "0", "0"))
	}
	holdAndWrite(s, budgetTestOrg, rows...)
	assert.Equal(t, map[string]string{key + "/" + longest: "1 0 0"}, writtenCosts(*calls), "64 characters are fine")
	assert.Error(t, checkCostSource("a\xffb"), "invalid UTF-8")
}

// A total reported again, late or lower changes nothing; each source keeps its own.
func TestCostReport_HeldTotalsKeepTheHigherOfEachSource(t *testing.T) {
	s, calls := costServiceWithRecord(t, acceptRecord)
	key := uuid.NewString()
	row := func(source, cost, missing, unavailable string) string {
		return sourceRowJSON(source, key, "2026-11-01", `"`+cost+`"`, missing, unavailable)
	}
	for _, r := range []string{
		row(reportSource, "10", "1", "0"), row(reportSource, "10", "1", "0"), row(reportSource, "9", "3", "1"),
		row(reportSource, "13", "0", "0"), row(reportSource, "12.5", "2", "0"), row(reportSource2, "4", "0", "0"),
	} {
		s.HoldCostReport(budgetTestOrg, reportPayload(r))
	}
	assert.Empty(t, *calls, "held until written: no database work per message")

	s.WriteCostTotals(context.Background())
	require.Len(t, *calls, 1, "one write for everything held")
	assert.Equal(t, map[string]string{key + "/" + reportSource: "13 3 1", key + "/" + reportSource2: "4 0 0"}, writtenCosts(*calls))
	s.WriteCostTotals(context.Background())
	assert.Len(t, *calls, 1, "nothing left held")
}

func TestCostReport_UnwrittenTotalsAreHeldAgainAndKeepTheHigher(t *testing.T) {
	var fail error
	s, calls := costServiceWithRecord(t, func(context.Context, recordCall) error { return fail })
	key := uuid.NewString()

	fail = &pgconn.PgError{Code: "40P01", Message: "deadlock detected"}
	holdAndWrite(s, budgetTestOrg, costRowJSON(key, "2026-11-01", `"20"`, "4", "0"))
	fail = errors.New("connection reset by peer")
	s.WriteCostTotals(context.Background())
	require.Empty(t, *calls)

	// A lower report arrives meanwhile; the failed write must not lose the total it held.
	s.HoldCostReport(budgetTestOrg, reportPayload(costRowJSON(key, "2026-11-01", `"15"`, "2", "0")))
	fail = nil
	s.WriteCostTotals(context.Background())
	assert.Equal(t, map[string]string{key + "/" + reportSource: "20 4 0"}, writtenCosts(*calls))
}

func TestCostReport_ARowTheDatabaseRejectsIsDroppedAndTheRestIsWritten(t *testing.T) {
	poison := uuid.NewString()
	writes := 0
	s, calls := costServiceWithRecord(t, func(_ context.Context, c recordCall) error {
		writes++
		for _, r := range c.rows {
			if r.CostKey.String() == poison {
				return fmt.Errorf("record: %w", &pgconn.PgError{Code: "22001", Message: "value too long"})
			}
		}
		return nil
	})
	rows := []string{costRowJSON(poison, "2026-11-01", `"1"`, "0", "0")}
	for range 5 {
		rows = append(rows, costRowJSON(uuid.NewString(), "2026-11-01", `"1"`, "0", "0"))
	}
	holdAndWrite(s, budgetTestOrg, rows...)
	assert.Len(t, writtenCosts(*calls), 5)

	writes = 0
	s.WriteCostTotals(context.Background())
	assert.Zero(t, writes, "the rejected row is not held for another write")
}

func TestCostReport_WholeMessageProblemsChangeNothing(t *testing.T) {
	s, calls := costServiceWithRecord(t, acceptRecord)
	tooMany := make([]string, maxCostReportRows+1)
	for i := range tooMany {
		tooMany[i] = costRowJSON(uuid.NewString(), "2026-11-01", `"1"`, "0", "0")
	}
	for name, payload := range map[string]json.RawMessage{
		"not JSON":         json.RawMessage(`nope`),
		"not an object":    json.RawMessage(`[1]`),
		"rows is a string": json.RawMessage(`{"rows":"many"}`),
		"rows is null":     json.RawMessage(`{"rows":null}`),
		"no rows":          json.RawMessage(`{}`),
		"empty rows":       reportPayload(),
		"501 rows":         reportPayload(tooMany...),
	} {
		s.HoldCostReport(budgetTestOrg, payload)
		s.WriteCostTotals(context.Background())
		assert.Empty(t, *calls, name)
	}

	holdAndWrite(s, budgetTestOrg, tooMany[:maxCostReportRows]...)
	require.Len(t, *calls, 1, "exactly 500 rows are fine")
	assert.Len(t, (*calls)[0].rows, maxCostReportRows)
}

// The same source and cost key in two organizations are two totals.
func TestCostReport_OrganizationsNeverMix(t *testing.T) {
	s, calls := costServiceWithRecord(t, acceptRecord)
	key := uuid.NewString()
	s.HoldCostReport(budgetTestOrg, reportPayload(costRowJSON(key, "2026-11-01", `"85"`, "0", "0")))
	s.HoldCostReport("another-org", reportPayload(costRowJSON(key, "2026-11-01", `"10"`, "0", "0")))
	s.WriteCostTotals(context.Background())

	got := map[string]string{}
	for _, c := range *calls {
		require.Len(t, c.rows, 1)
		assert.Equal(t, c.ou, c.rows[0].OUID)
		got[c.ou] = c.rows[0].Cost
	}
	assert.Equal(t, map[string]string{budgetTestOrg: "85", "another-org": "10"}, got)
}

func TestCostReport_ANewMonthDropsTheOldestMonthsOnce(t *testing.T) {
	s, repo := newCostTestService(nil)
	send := func() {
		holdAndWrite(s, budgetTestOrg,
			costRowJSON(uuid.NewString(), s.now().UTC().Format("2006-01")+"-01", `"1"`, "0", "0"))
	}
	send()
	send()
	require.Len(t, repo.DeleteBeforeAllOrgsCalls(), 1, "deleted once per month, on the first flush")
	assert.Equal(t, time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC), repo.DeleteBeforeAllOrgsCalls()[0].Before)

	s.now = func() time.Time { return time.Date(2026, 12, 1, 0, 5, 0, 0, time.UTC) }
	send()
	send()
	require.Len(t, repo.DeleteBeforeAllOrgsCalls(), 2)
	assert.Equal(t, time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC), repo.DeleteBeforeAllOrgsCalls()[1].Before)
}

func TestPricingSaveSanitizesThenPutsTheFileIntoTheOrganizationsCatalog(t *testing.T) {
	repo := &gwrepomocks.ModelPriceRepositoryMock{
		UpsertFunc: func(_ context.Context, _ string, rows []gwmodels.ModelPrice) (gwrepo.PriceChanges, error) {
			return gwrepo.PriceChanges{Added: len(rows) - 1, Updated: 1}, nil
		},
	}
	saved, err := NewPricingService(repo).Save(context.Background(), "org-1",
		[]byte(`{"a": {"input_cost_per_token": 1e-06}, "b": {}, "c": 3}`))
	require.NoError(t, err)
	assert.Equal(t, PricingSaved{Sent: 3, Skipped: 1, Added: 1, Updated: 1}, saved)
	require.Len(t, repo.UpsertCalls(), 1)
	assert.Equal(t, "org-1", repo.UpsertCalls()[0].OrgID, "the file goes into the gateway's organization")
	rows := repo.UpsertCalls()[0].Rows
	require.Len(t, rows, 2)
	assert.Equal(t, "a", rows[0].Model)
	assert.Equal(t, str("1.00"), rows[0].InputPerMillion)
}

func TestPricingSaveWritesNothingForARefusedFile(t *testing.T) {
	repo := &gwrepomocks.ModelPriceRepositoryMock{}
	_, err := NewPricingService(repo).Save(context.Background(), "org-1", []byte(`[]`))
	var refused *BudgetError
	require.ErrorAs(t, err, &refused)
	assert.Empty(t, repo.UpsertCalls())
}

func TestPricingSavePassesAStorageFailureOn(t *testing.T) {
	boom := errors.New("database is down")
	repo := &gwrepomocks.ModelPriceRepositoryMock{
		UpsertFunc: func(context.Context, string, []gwmodels.ModelPrice) (gwrepo.PriceChanges, error) {
			return gwrepo.PriceChanges{}, boom
		},
	}
	_, err := NewPricingService(repo).Save(context.Background(), "org-1", []byte(`{"a": {}}`))
	require.ErrorIs(t, err, boom)
	var refused *BudgetError
	assert.False(t, errors.As(err, &refused), "a storage failure is not the file's fault")
}

func catalogRepo(rows []gwmodels.ModelPrice, total int64, newest *time.Time) *gwrepomocks.ModelPriceRepositoryMock {
	return &gwrepomocks.ModelPriceRepositoryMock{
		ListFunc: func(context.Context, string, gwrepo.ModelPriceFilter) ([]gwmodels.ModelPrice, int64, error) {
			return rows, total, nil
		},
		ProvidersFunc: func(context.Context, string) ([]string, error) { return []string{"azure", "openai"}, nil },
		NewestFunc:    func(context.Context, string) (*time.Time, error) { return newest, nil },
	}
}

func TestPricingCatalogPagesAndFilters(t *testing.T) {
	repo := catalogRepo(nil, 0, nil)
	svc := NewPricingService(repo)
	for _, c := range []struct {
		name                  string
		in                    PricingQuery
		wantLimit, wantOffset int
	}{
		{"defaults", PricingQuery{}, 50, 0},
		{"a page", PricingQuery{Limit: 20, Offset: 40}, 20, 40},
		{"the cap", PricingQuery{Limit: 5000}, 200, 0},
		{"a negative offset", PricingQuery{Limit: 10, Offset: -5}, 10, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			out, err := svc.Catalog(context.Background(), "org-1", c.in)
			require.NoError(t, err)
			assert.EqualValues(t, c.wantLimit, out.Limit)
			assert.EqualValues(t, c.wantOffset, out.Offset)
			calls := repo.ListCalls()
			assert.Equal(t, c.wantLimit, calls[len(calls)-1].F.Limit)
			assert.Equal(t, c.wantOffset, calls[len(calls)-1].F.Offset)
		})
	}
	_, err := svc.Catalog(context.Background(), "org-1", PricingQuery{Search: "gpt", Provider: "openai"})
	require.NoError(t, err)
	last := repo.ListCalls()[len(repo.ListCalls())-1].F
	assert.Equal(t, "gpt", last.Search)
	assert.Equal(t, "openai", last.Provider)
}

func TestPricingCatalogShowsAMissingPriceAsNull(t *testing.T) {
	newest := time.Date(2026, 11, 25, 8, 0, 0, 0, time.UTC)
	repo := catalogRepo([]gwmodels.ModelPrice{
		{Model: "gpt-4o", Provider: str("openai"), InputPerMillion: str("2.50"), OutputPerMillion: str("10.00"), CachedInputPerMillion: str("1.25")},
		{Model: "dall-e-2"},
	}, 2, &newest)
	out, err := NewPricingService(repo).Catalog(context.Background(), "org-1", PricingQuery{})
	require.NoError(t, err)
	raw, err := json.Marshal(out)
	require.NoError(t, err)
	var got map[string]any
	require.NoError(t, json.Unmarshal(raw, &got))
	assert.Equal(t, "2026-11-25T08:00:00Z", got["updatedAt"])
	assert.Equal(t, []any{"azure", "openai"}, got["providers"])
	assert.EqualValues(t, 2, got["total"])
	models := got["models"].([]any)
	first := models[0].(map[string]any)
	assert.Equal(t, "2.50", first["inputPer1M"])
	assert.Equal(t, "1.25", first["cachedInputPer1M"])
	second := models[1].(map[string]any)
	for _, k := range []string{"provider", "inputPer1M", "outputPer1M", "cachedInputPer1M"} {
		v, present := second[k]
		assert.True(t, present, "%s is listed, as null", k)
		assert.Nil(t, v, k)
	}
}

func TestPricingCatalogIsEmptyBeforeAnyGatewaySends(t *testing.T) {
	out, err := NewPricingService(catalogRepo(nil, 0, nil)).Catalog(context.Background(), "org-1", PricingQuery{})
	require.NoError(t, err)
	raw, err := json.Marshal(out)
	require.NoError(t, err)
	var got map[string]any
	require.NoError(t, json.Unmarshal(raw, &got))
	assert.Nil(t, got["updatedAt"])
	assert.Equal(t, []any{}, got["models"])
}

func TestPricingCatalogReadsTheCallersOrganization(t *testing.T) {
	repo := catalogRepo(nil, 0, nil)
	_, err := NewPricingService(repo).Catalog(context.Background(), "org-7", PricingQuery{})
	require.NoError(t, err)
	assert.Equal(t, "org-7", repo.ListCalls()[0].OrgID)
	assert.Equal(t, "org-7", repo.ProvidersCalls()[0].OrgID)
	assert.Equal(t, "org-7", repo.NewestCalls()[0].OrgID)
}

// projectBudgetRequest is a budget limiting project api-platform's usage: each of its
// agents gets $100. It is an organization budget with a project filter.
func projectBudgetRequest(name string) budgetRequest {
	return budgetRequest{
		Name: name, DisplayName: strPtr(name),
		Limit: apiv1.BudgetLimit{
			Amount: "100", Period: "month", Action: "block", SplitBy: &apiv1.BudgetSplit{Type: "agent"},
		},
		Filters: []apiv1.BudgetFilter{{Type: "project", Id: strPtr("api-platform")}},
	}
}

func assertGenericError(t *testing.T, err error, label string) *BudgetError {
	t.Helper()
	var be *BudgetError
	require.ErrorAs(t, err, &be, label)
	assertGenericMessage(t, be.Message, label)
	return be
}

// invalidBudgetRequests is a table of budgets that each break one rule, reaching the branches of
// the validators that have a message.
func invalidBudgetRequests() map[string]func(*budgetRequest) {
	attribute := func(expression string) apiv1.BudgetFilter {
		return apiv1.BudgetFilter{Type: "attribute", Expression: strPtr(expression)}
	}
	long := strings.Repeat("a", 5000)
	return map[string]func(*budgetRequest){
		"bad name":            func(r *budgetRequest) { r.Name = "Not Valid" },
		"bad key":             func(r *budgetRequest) { r.Key = strPtr("not valid") },
		"long key":            func(r *budgetRequest) { r.Key = strPtr(strings.Repeat("k", 65)) },
		"long display name":   func(r *budgetRequest) { r.DisplayName = strPtr(long) },
		"long description":    func(r *budgetRequest) { r.Description = strPtr(long) },
		"bad status":          func(r *budgetRequest) { r.Status = strPtr("paused") },
		"too many labels":     func(r *budgetRequest) { r.Labels = strings.Split(strings.Repeat("l,", 11), ",")[:11] },
		"bad label":           func(r *budgetRequest) { r.Labels = []string{"-bad-"} },
		"repeated label":      func(r *budgetRequest) { r.Labels = []string{"a", "a"} },
		"amount zero":         func(r *budgetRequest) { r.Limit.Amount = "0" },
		"amount text":         func(r *budgetRequest) { r.Limit.Amount = "abc" },
		"amount exponent":     func(r *budgetRequest) { r.Limit.Amount = "1e3" },
		"amount negative":     func(r *budgetRequest) { r.Limit.Amount = "-5" },
		"bad period":          func(r *budgetRequest) { r.Limit.Period = "year" },
		"bad action":          func(r *budgetRequest) { r.Limit.Action = "pause" },
		"block point low":     func(r *budgetRequest) { r.Limit.BlockAt = int32Ptr(0) },
		"block point high":    func(r *budgetRequest) { r.Limit.BlockAt = int32Ptr(101) },
		"block point, allow":  func(r *budgetRequest) { r.Limit.Action, r.Limit.BlockAt = "allow", int32Ptr(90) },
		"bad split type":      func(r *budgetRequest) { r.Limit.SplitBy = &apiv1.BudgetSplit{Type: "colour"} },
		"split expression on": func(r *budgetRequest) { r.Limit.SplitBy = &apiv1.BudgetSplit{Type: "agent", Expression: strPtr("x")} },
		"split without expression": func(r *budgetRequest) {
			r.Limit.SplitBy = &apiv1.BudgetSplit{Type: "attribute"}
		},
		"split bad expression": func(r *budgetRequest) {
			r.Limit.SplitBy = &apiv1.BudgetSplit{Type: "attribute", Expression: strPtr("((")}
		},
		"split wrong result": func(r *budgetRequest) {
			r.Limit.SplitBy = &apiv1.BudgetSplit{Type: "attribute", Expression: strPtr("1 + 1")}
		},
		"split long expression": func(r *budgetRequest) {
			r.Limit.SplitBy = &apiv1.BudgetSplit{Type: "attribute", Expression: strPtr(strings.Repeat("a", 2000))}
		},
		"split against a filter": func(r *budgetRequest) {
			r.Limit.SplitBy = &apiv1.BudgetSplit{Type: "project"}
		},
		"too many filters": func(r *budgetRequest) {
			r.Filters = make([]apiv1.BudgetFilter, maxBudgetFilters+1)
			for i := range r.Filters {
				r.Filters[i] = attribute("true")
			}
		},
		"bad filter type": func(r *budgetRequest) { r.Filters = []apiv1.BudgetFilter{{Type: "colour"}} },
		"attribute filter with id": func(r *budgetRequest) {
			r.Filters = []apiv1.BudgetFilter{{Type: "attribute", Id: strPtr("a"), Expression: strPtr("true")}}
		},
		"attribute without expression": func(r *budgetRequest) { r.Filters = []apiv1.BudgetFilter{{Type: "attribute"}} },
		"filter bad expression":        func(r *budgetRequest) { r.Filters = []apiv1.BudgetFilter{attribute("((")} },
		"filter wrong result":          func(r *budgetRequest) { r.Filters = []apiv1.BudgetFilter{attribute("1 + 1")} },
		"filter long expression":       func(r *budgetRequest) { r.Filters = []apiv1.BudgetFilter{attribute(strings.Repeat("a", 2000))} },
		"expression on a project": func(r *budgetRequest) {
			r.Filters = []apiv1.BudgetFilter{{Type: "project", Id: strPtr("p"), Expression: strPtr("x")}}
		},
		"empty id":                  func(r *budgetRequest) { r.Filters = []apiv1.BudgetFilter{{Type: "project", Id: strPtr(" ")}} },
		"provider without id":       func(r *budgetRequest) { r.Filters = []apiv1.BudgetFilter{{Type: "llmProvider"}} },
		"agent with only a project": func(r *budgetRequest) { r.Filters = []apiv1.BudgetFilter{{Type: "agent", Project: strPtr("p")}} },
		"project on a project": func(r *budgetRequest) {
			r.Filters = []apiv1.BudgetFilter{{Type: "project", Id: strPtr("p"), Project: strPtr("q")}}
		},
		"repeated filter": func(r *budgetRequest) {
			r.Filters = []apiv1.BudgetFilter{{Type: "project", Id: strPtr("api-platform")}, {Type: "project", Id: strPtr("api-platform")}}
		},
		"any with others": func(r *budgetRequest) {
			r.Filters = []apiv1.BudgetFilter{{Type: "project"}, {Type: "project", Id: strPtr("api-platform")}}
		},
		"too many exemptions": func(r *budgetRequest) {
			r.Exemptions = make([]apiv1.BudgetExemption, maxBudgetExemptions+1)
			for i := range r.Exemptions {
				r.Exemptions[i] = apiv1.BudgetExemption{Type: "project", Id: strPtr("p")}
			}
		},
		"project exemption without id": func(r *budgetRequest) { r.Exemptions = []apiv1.BudgetExemption{{Type: "project"}} },
		"agent exemption no project":   func(r *budgetRequest) { r.Exemptions = []apiv1.BudgetExemption{{Type: "agent", Id: strPtr("a")}} },
		"attribute exemption no expr":  func(r *budgetRequest) { r.Exemptions = []apiv1.BudgetExemption{{Type: "attribute"}} },
		"exemption bad expression": func(r *budgetRequest) {
			r.Exemptions = []apiv1.BudgetExemption{{Type: "attribute", Expression: strPtr("((")}}
		},
		"exemption long expression": func(r *budgetRequest) {
			r.Exemptions = []apiv1.BudgetExemption{{Type: "attribute", Expression: strPtr(strings.Repeat("a", 2000))}}
		},
		"bad exemption type": func(r *budgetRequest) { r.Exemptions = []apiv1.BudgetExemption{{Type: "colour"}} },
		"no thresholds":      func(r *budgetRequest) { r.Warnings = &apiv1.BudgetWarnings{Channels: []string{"finance-email"}} },
		"repeated threshold": func(r *budgetRequest) {
			r.Warnings = &apiv1.BudgetWarnings{Thresholds: []int32{80, 80}, Channels: []string{"finance-email"}}
		},
		"threshold out of range": func(r *budgetRequest) {
			r.Warnings = &apiv1.BudgetWarnings{Thresholds: []int32{0}, Channels: []string{"finance-email"}}
		},
		"no channels": func(r *budgetRequest) { r.Warnings = &apiv1.BudgetWarnings{Thresholds: []int32{80}} },
		"repeated channel": func(r *budgetRequest) {
			r.Warnings = &apiv1.BudgetWarnings{Thresholds: []int32{80}, Channels: []string{"finance-email", "finance-email"}}
		},
		"blank channel": func(r *budgetRequest) {
			r.Warnings = &apiv1.BudgetWarnings{Thresholds: []int32{80}, Channels: []string{" "}}
		},
		"unknown channel": func(r *budgetRequest) {
			r.Warnings = &apiv1.BudgetWarnings{Thresholds: []int32{80}, Channels: []string{"nowhere"}}
		},
	}
}

func guardRequest(name string) budgetRequest {
	r := projectBudgetRequest(name)
	r.Limit.SplitBy = nil
	return r
}

func str(s string) *string { return &s }

func TestPricePerMillionIsTheExactDecimal(t *testing.T) {
	cases := []struct {
		name string
		in   string // a JSON number, as the file writes it
		want *string
	}{
		{"scientific", "2.75e-06", str("2.75")},
		{"three decimals", "1.375e-06", str("1.375")},
		{"fractions of a cent", "7.5e-08", str("0.075")},
		{"plain decimal", "0.0000025", str("2.50")},
		{"a whole price", "0.00001", str("10.00")},
		{"an integer zero", "0", str("0.00")},
		{"a float zero", "0.0", str("0.00")},
		{"very small, still exact", "1e-30", str("0.000000000000000000000001")},
		{"too small to be exact in 24 decimals", "1e-31", nil},
		{"very large, at the cap", "1000", str("1000000000.00")},
		{"above the cap", "1001", nil},
		{"negative", "-1e-06", nil},
		{"huge exponent", "1e400", nil},
		{"tiny exponent", "1e-400", nil},
		{"long digits", "0.12345678901234567890123456789012345678901", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, pricePerMillion(json.Number(c.in)))
		})
	}
}

// assertGenericMessage checks a message follows the convention: short and fixed, with no value,
// quote, field path or API term and no full stop, like the platform's "Invalid input". Where the
// problem is belongs to the error's field, not to the message.
func assertGenericMessage(t *testing.T, message, label string) {
	t.Helper()
	assert.NotEmpty(t, message, label)
	assert.LessOrEqual(t, len(message), 45, "%s: %q is too long to be generic", label, message)
	assert.NotRegexp(t, apiWording, message, "%s: %q is written for the API", label, message)
	assert.NotRegexp(t, `[0-9"'`+"`"+`]`, message, "%s: %q carries a value or a quote", label, message)
	assert.False(t, strings.HasSuffix(message, "."), "%s: %q ends in a full stop", label, message)
}

// apiWording matches what a message must not say: a field path ("limit.amount", "filters[0]",
// "spec.") or a term of the API ("splitBy", "blockAt"). "CEL" may only be named as the "CEL
// expression" the form itself asks for. The message is for a person; the exact field is the
// error's Field, which reaches the client as additionalData.field.
var apiWording = regexp.MustCompile(
	`\b(?:spec\.)?(?:limit|filters|exemptions|warnings|metadata)(?:\.[a-z]|\[\d)` +
		`|\bspec\.|\bCEL\b(?:[^ ]| [^e]|$)|\bsplitBy\b|\bgroupBy\b|\bapiVersion\b|\bblockAt\b|\bllmProvider\b|\bapiKey\b`)

// Text the database cannot store is refused on create, update and CSV import.
func TestBudgetService_RefusesTextThatCannotBeStored(t *testing.T) {
	for name, text := range map[string]string{"NUL": "a\x00b", "invalid UTF-8": "a\xffb"} {
		env := newBudgetTestEnv(t)
		ctx := context.Background()
		createTestBudget(t, env, "existing")

		req := budgetTestRequest()
		req.Description = &text
		_, err := env.create(ctx, budgetTestOrg, "alice", req)
		assert.Equal(t, httpx.ErrCodeValidation, budgetErrorCode(t, err), "create, %s in the description", name)
		req = budgetTestRequest()
		req.DisplayName = &text
		_, err = env.create(ctx, budgetTestOrg, "alice", req)
		assert.Equal(t, httpx.ErrCodeValidation, budgetErrorCode(t, err), "create, %s in the display name", name)

		_, err = env.update(ctx, budgetTestOrg, "existing", budgetUpdateRequest{
			Limit: budgetUpdateLimit{Amount: "100", Action: "block"}, Description: &text,
		})
		assert.Equal(t, httpx.ErrCodeValidation, budgetErrorCode(t, err), "update, %s in the description", name)

		result := importBudgets(t, env, "name,amount,period,action,description\nteam,100,month,block,"+text+"\n", true)
		assert.Equal(t, apiv1.BudgetImportSummary{Error: 1}, result.Summary, "CSV, %s", name)
	}
}

// Spend is shown to six decimals; whether the limit is reached is decided on the exact amount.
func TestBudgetList_LimitReachedComparesExactSpend(t *testing.T) {
	for spent, want := range map[string]int32{"99.9999996": 0, "100": 1} {
		env := newBudgetTestEnv(t)
		ctx := context.Background()
		_, err := env.create(ctx, budgetTestOrg, "alice", guardRequest("near-limit"))
		require.NoError(t, err)
		b := env.created[0]
		b.Configuration.Limit.Amount = "100"
		env.store[b.Name] = b
		env.usage = []gwmodels.BudgetUsage{{
			BudgetID: b.ID, Spent: spent,
			PeriodStart: budgetPeriodStart(b.Configuration.Limit.Period, budgetTestNow),
		}}
		list, err := env.svc.List(ctx, budgetTestOrg, nil, nil, "", budgetListStatusLimitReached, 10, 0)
		require.NoError(t, err)
		assert.Equal(t, want, list.Total, "spent %s of 100", spent)
	}
}

// The audit record of an import names the budgets it created and the ones it updated.
func TestBudgetImport_AuditRecordNamesTheBudgets(t *testing.T) {
	env := newBudgetTestEnv(t)
	_, err := env.create(context.Background(), budgetTestOrg, "alice", budgetRequest{
		Name:  "team-a",
		Limit: apiv1.BudgetLimit{Amount: "100", Period: "month", Action: "block"},
	})
	require.NoError(t, err)

	ctx, record := scopedCtx(context.Background())
	file := "name,amount,period,action\nteam-a,250,month,allow\nnew-one,10,day,block\n"
	result, err := env.svc.Import(ctx, budgetTestOrg, "alice", strings.NewReader(file), false, OnExistingUpdate)
	require.NoError(t, err)
	require.True(t, result.Applied, "%+v", result.Results)

	details := record("ai_gateway:budget:import").Details
	assert.Equal(t, []string{"new-one"}, details["createdNames"])
	assert.Equal(t, []string{"team-a"}, details["updatedNames"])
	// A key the action does not declare is dropped when the record is written.
	for _, action := range gwaudit.Actions {
		if action.Name == "budget:import" {
			assert.Equal(t, "name-list", action.Details["createdNames"])
			assert.Equal(t, "name-list", action.Details["updatedNames"])
			return
		}
	}
	t.Fatal("budget:import is not declared")
}

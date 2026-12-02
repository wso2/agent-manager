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
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/db/dbtest"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/notifyv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwconfig"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwspec"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
)

// moOrg is one organization of a multi-organization test.
type moOrg struct {
	id, handle string
	gateway    *gwmodels.Gateway
}

// moNotifier is notifications/v1 over a fixed set of channel names per organization; it
// records what is sent.
type moNotifier struct {
	mu       sync.Mutex
	channels map[string]map[string]bool // org id -> channel names
	sent     []notifyv1.Notification
}

func (n *moNotifier) Notify(_ context.Context, _ *gorm.DB, in notifyv1.Notification) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.sent = append(n.sent, in)
	return nil
}

func (n *moNotifier) Unusable(_ context.Context, orgID, _ string, names []string) ([]notifyv1.Unusable, error) {
	var out []notifyv1.Unusable
	for _, name := range names {
		if !n.channels[orgID][name] {
			out = append(out, notifyv1.Unusable{Name: name, Missing: true})
		}
	}
	return out, nil
}

type moSent struct{ org, name, event string }

// moSender records the budgets sent to gateways with the organization they belong to.
type moSender struct {
	mu   sync.Mutex
	sent []moSent
}

func (s *moSender) SendBudget(_ context.Context, b *gwmodels.Budget, created bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ev := "updated"
	if created {
		ev = "created"
	}
	s.sent = append(s.sent, moSent{b.OrgID, b.Name, ev})
}

func (s *moSender) SendBudgetDeleted(_ context.Context, b *gwmodels.Budget) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sent = append(s.sent, moSent{b.OrgID, b.Name, "deleted"})
}

type moEnv struct {
	gdb      *gorm.DB
	a, b     moOrg
	budgets  gwrepo.BudgetRepository
	usage    gwrepo.BudgetUsageRepository
	costRepo gwrepo.CostUsageRepository
	gateways gwrepo.GatewayRepository
	svc      BudgetService
	costs    CostService
	warn     *BudgetWarningService
	sync     *GatewayResourceSyncService
	notifier *moNotifier
	sender   *moSender
	core     modkit.CoreAPI
}

func newMOEnv(t *testing.T) *moEnv {
	t.Helper()
	gdb := db.GetDB()
	mk := func() moOrg {
		id := dbtest.Org(t, gdb)
		// The core has no organization rows: outside a request an organization's handle is its id.
		return moOrg{id: id, handle: id, gateway: gwtest.Gateway(t, gdb, id, gwmodels.GatewayRoleBoth)}
	}
	e := &moEnv{gdb: gdb, a: mk(), b: mk(), sender: &moSender{}}
	e.notifier = &moNotifier{channels: map[string]map[string]bool{
		e.a.id: {"finance": true, "a-only": true},
		e.b.id: {"finance": true, "b-only": true},
	}}
	core := &gwtest.Core{
		GetOrgFunc: func(_ context.Context, id string) (modkit.Org, error) {
			return modkit.Org{ID: id, Handle: id}, nil
		},
	}
	e.core = core
	e.budgets = gwrepo.NewBudgetRepository(gdb, core)
	e.usage = gwrepo.NewBudgetUsageRepository(gdb)
	e.costRepo = gwrepo.NewCostUsageRepository(gdb)
	e.gateways = gwrepo.NewGatewayRepo(gdb)
	e.costs = NewCostService(e.costRepo)
	e.svc = NewBudgetService(e.budgets, gwrepo.NewArtifactRepo(gdb, nil), gwrepo.NewAPIKeyRepo(gdb), core, e.sender, e.usage, e.notifier)
	e.warn = NewBudgetWarningService(e.budgets, e.usage, e.gateways, e.costs.(CostRecorder), e.notifier, gwconfig.Settings{})
	e.sync = NewGatewayResourceSyncService(e.gateways, e.budgets, core)
	return e
}

func moKind(name, amount string, channels ...string) gwspec.Budget {
	req := budgetRequest{
		Name: name, DisplayName: strPtr(name),
		Limit: gwspec.BudgetLimit{Amount: amount, Period: "month", Action: "allow"},
	}
	if len(channels) > 0 {
		req.Warnings = &gwspec.BudgetWarnings{Thresholds: []int32{80}, Channels: channels}
	}
	return asKind(req)
}

func moCode(t *testing.T, err error) string {
	t.Helper()
	require.Error(t, err)
	var be *BudgetError
	require.ErrorAs(t, err, &be, "got %v", err)
	return be.Code
}

func TestMultiOrg_BudgetServiceSameNamesInTwoOrgs(t *testing.T) {
	e := newMOEnv(t)
	ctx := context.Background()

	a, err := e.svc.Create(ctx, e.a.id, "alice", moKind("team-cap", "100"))
	require.NoError(t, err)
	b, err := e.svc.Create(ctx, e.b.id, "bob", moKind("team-cap", "200"))
	require.NoError(t, err, "the same name in another org is allowed")
	assert.Equal(t, "100", a.Spec.Limit.Amount)
	assert.Equal(t, "200", b.Spec.Limit.Amount)
	_, err = e.svc.Create(ctx, e.a.id, "alice", moKind("team-cap", "1"))
	assert.Equal(t, "BUDGET_ALREADY_EXISTS", moCode(t, err), "but not twice in one org")

	// The create event names the right org for each.
	assert.Contains(t, e.sender.sent, moSent{e.a.id, "team-cap", "created"})
	assert.Contains(t, e.sender.sent, moSent{e.b.id, "team-cap", "created"})

	// A name only B has is invisible to A on every call.
	_, err = e.svc.Create(ctx, e.b.id, "bob", moKind("only-b", "5"))
	require.NoError(t, err)
	_, err = e.svc.Get(ctx, e.a.id, "only-b")
	assert.Equal(t, "BUDGET_NOT_FOUND", moCode(t, err))
	_, err = e.svc.Usage(ctx, e.a.id, "only-b", 0, 0)
	assert.Equal(t, "BUDGET_NOT_FOUND", moCode(t, err))
	_, err = e.svc.Update(ctx, e.a.id, "only-b", moKind("only-b", "9"))
	assert.Equal(t, "BUDGET_NOT_FOUND", moCode(t, err))
	assert.Equal(t, "BUDGET_NOT_FOUND", moCode(t, e.svc.Delete(ctx, e.a.id, "only-b")))
	got, err := e.svc.Get(ctx, e.b.id, "only-b")
	require.NoError(t, err)
	assert.Equal(t, "5", got.Spec.Limit.Amount)

	// Update and delete of the shared name touch only the caller's.
	_, err = e.svc.Update(ctx, e.a.id, "team-cap", moKind("team-cap", "150"))
	require.NoError(t, err)
	gb, _ := e.svc.Get(ctx, e.b.id, "team-cap")
	assert.Equal(t, "200", gb.Spec.Limit.Amount)
	ga, _ := e.svc.Get(ctx, e.a.id, "team-cap")
	assert.Equal(t, "150", ga.Spec.Limit.Amount)
	require.NoError(t, e.svc.Delete(ctx, e.a.id, "team-cap"))
	_, err = e.svc.Get(ctx, e.b.id, "team-cap")
	require.NoError(t, err)
	assert.Contains(t, e.sender.sent, moSent{e.a.id, "team-cap", "deleted"})
	assert.NotContains(t, e.sender.sent, moSent{e.b.id, "team-cap", "deleted"})

	// List and counts.
	la, err := e.svc.List(ctx, e.a.id, nil, nil, "", "", 0, 0)
	require.NoError(t, err)
	assert.EqualValues(t, 0, la.Total)
	lb, err := e.svc.List(ctx, e.b.id, nil, nil, "", "", 1, 0)
	require.NoError(t, err)
	assert.EqualValues(t, 2, lb.Total, "the total counts B's own two, page size 1")
	assert.Len(t, lb.Budgets, 1)
	// Search for a name from the other org finds nothing.
	_, err = e.svc.Create(ctx, e.a.id, "alice", moKind("a-secret", "5"))
	require.NoError(t, err)
	lb, _ = e.svc.List(ctx, e.b.id, nil, nil, "a-secret", "", 0, 0)
	assert.EqualValues(t, 0, lb.Total)
}

func TestMultiOrg_BudgetOrgAnnotationAndReferencesUseTheCallersOrg(t *testing.T) {
	e := newMOEnv(t)
	ctx := context.Background()

	// An org-id annotation naming another org is refused, on create and update.
	kind := moKind("annotated", "5")
	kind.Metadata.Annotations = &map[string]string{AnnotationOrgID: e.b.handle}
	_, err := e.svc.Create(ctx, e.a.id, "alice", kind)
	assert.Equal(t, "VALIDATION_ERROR", strings.ToUpper(strings.ReplaceAll(moCode(t, err), "-", "_")), "a body naming B's handle cannot create in A")
	_, err = e.svc.Get(ctx, e.b.id, "annotated")
	assert.Equal(t, "BUDGET_NOT_FOUND", moCode(t, err), "and nothing was created in B either")
	kind.Metadata.Annotations = &map[string]string{AnnotationOrgID: e.a.handle}
	_, err = e.svc.Create(ctx, e.a.id, "alice", kind)
	require.NoError(t, err)
	kind.Metadata.Annotations = &map[string]string{AnnotationOrgID: e.b.handle}
	_, err = e.svc.Update(ctx, e.a.id, "annotated", kind)
	assert.Error(t, err)

	// Channels resolve in the caller's org: a-only exists only in A, b-only only in B,
	// finance in both.
	_, err = e.svc.Create(ctx, e.b.id, "bob", moKind("b-warn", "5", "a-only"))
	assert.Error(t, err, "B cannot warn to A's channel")
	_, err = e.svc.Create(ctx, e.a.id, "alice", moKind("a-warn", "5", "a-only", "finance"))
	require.NoError(t, err)
	_, err = e.svc.Create(ctx, e.b.id, "bob", moKind("b-warn", "5", "b-only", "finance"))
	require.NoError(t, err)

	// An LLM provider handle that exists only in B is unknown to A.
	now := time.Now().UTC()
	require.NoError(t, e.gdb.Create(&gwmodels.Artifact{
		UUID: uuid.New(), Handle: "openai", Name: "openai", Version: "v1.0", Kind: gwmodels.KindLLMProvider, OUID: e.b.id,
		CreatedAt: now, UpdatedAt: now,
	}).Error)
	withProvider := func(name string) gwspec.Budget {
		id := "openai"
		k := moKind(name, "5")
		k.Spec.Filters = []gwspec.BudgetFilter{{Type: "llmProvider", Id: &id}}
		return k
	}
	_, err = e.svc.Create(ctx, e.a.id, "alice", withProvider("a-prov"))
	assert.Error(t, err, "A has no provider openai")
	_, err = e.svc.Create(ctx, e.b.id, "bob", withProvider("b-prov"))
	require.NoError(t, err)
}

func TestMultiOrg_BudgetImportIsPerOrg(t *testing.T) {
	e := newMOEnv(t)
	ctx := context.Background()
	_, err := e.svc.Create(ctx, e.b.id, "bob", moKind("shared", "200"))
	require.NoError(t, err)
	csv := "name,displayName,amount,period,action\nshared,Shared,7,month,allow\nonly-a,Only A,8,month,allow\n"

	// Into A: "shared" is new there, so it is created, and B's is untouched.
	res, err := e.svc.Import(ctx, e.a.id, "alice", strings.NewReader(csv), false, "")
	require.NoError(t, err)
	assert.EqualValues(t, 2, res.Summary.Created)
	gb, _ := e.svc.Get(ctx, e.b.id, "shared")
	assert.Equal(t, "200", gb.Spec.Limit.Amount)
	_, err = e.svc.Get(ctx, e.b.id, "only-a")
	assert.Equal(t, "BUDGET_NOT_FOUND", moCode(t, err))

	// Re-import into A with update changes only A's.
	csv2 := "name,displayName,amount,period,action\nshared,Shared,9,month,allow\n"
	res, err = e.svc.Import(ctx, e.a.id, "alice", strings.NewReader(csv2), false, OnExistingUpdate)
	require.NoError(t, err)
	assert.EqualValues(t, 1, res.Summary.Updated)
	ga, _ := e.svc.Get(ctx, e.a.id, "shared")
	assert.Equal(t, "9", ga.Spec.Limit.Amount)
	gb, _ = e.svc.Get(ctx, e.b.id, "shared")
	assert.Equal(t, "200", gb.Spec.Limit.Amount)

	// Without onExisting it fails in A only because A has it; a failure in A does not
	// create or alter anything in B.
	res, err = e.svc.Import(ctx, e.a.id, "alice", strings.NewReader(csv2), false, "")
	require.NoError(t, err)
	assert.EqualValues(t, 1, res.Summary.Error)
	// An import naming B's handle in an org-id column is not a thing; the sent events all
	// belong to A or B as imported.
	for _, s := range e.sender.sent {
		assert.Contains(t, []string{e.a.id, e.b.id}, s.org)
	}
	for _, s := range e.sender.sent {
		if s.name == "only-a" {
			assert.Equal(t, e.a.id, s.org)
		}
	}
}

func moUsagePayload(t *testing.T, budget, usageUUID, cost string, costKey string, spent string) json.RawMessage {
	t.Helper()
	period := time.Now().UTC().Format("2006-01") + "-01"
	msg := GatewayUsageMessage{
		Usages: []GatewayUsageEntry{{Budget: budget, PeriodStart: period, UsageUUID: usageUUID, Usage: map[string]string{"agent": "p/x"}, Spent: spent}},
	}
	raw, err := json.Marshal(msg)
	require.NoError(t, err)
	return raw
}

// moCostReport is a cost.report payload of one row of the current month.
func moCostReport(t *testing.T, source string, seq int, costKey, cost string) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"source": source, "seq": seq, "rows": []GatewayCostUsage{{
		Month: time.Now().UTC().Format("2006-01") + "-01", CostKey: costKey, Project: "p", Agent: "x", LLMProvider: "openai", Model: "gpt", Cost: cost,
	}}})
	require.NoError(t, err)
	return raw
}

func TestMultiOrg_GatewayUsageLandsInTheGatewaysOrgOnly(t *testing.T) {
	e := newMOEnv(t)
	ctx := context.Background()
	_, err := e.svc.Create(ctx, e.a.id, "alice", moKind("shared", "100", "finance"))
	require.NoError(t, err)
	_, err = e.svc.Create(ctx, e.b.id, "bob", moKind("shared", "100", "finance"))
	require.NoError(t, err)
	_, err = e.svc.Create(ctx, e.b.id, "bob", moKind("only-b", "100"))
	require.NoError(t, err)

	usageUUID := uuid.NewString() // identical in both orgs
	costKey := uuid.NewString()   // identical in both orgs

	// Gateway A reports 85 (crosses 80%) on "shared" and also on "only-b" (B's only).
	e.warn.RecordUsage(ctx, e.a.gateway.UUID.String(), moUsagePayload(t, "shared", usageUUID, "85", costKey, "85"))
	e.warn.RecordUsage(ctx, e.a.gateway.UUID.String(), moUsagePayload(t, "only-b", usageUUID, "85", costKey, "85"))

	ba, _ := e.budgets.Get(ctx, e.a.id, "shared")
	bb, _ := e.budgets.Get(ctx, e.b.id, "shared")
	bOnly, _ := e.budgets.Get(ctx, e.b.id, "only-b")
	ua, _ := e.usage.ForBudget(ctx, ba.ID)
	ub, _ := e.usage.ForBudget(ctx, bb.ID)
	uOnly, _ := e.usage.ForBudget(ctx, bOnly.ID)
	require.Len(t, ua, 1)
	assert.Equal(t, "85", ua[0].Spent)
	assert.Equal(t, e.a.id, ua[0].OUID)
	assert.Empty(t, ub, "B's budget of the same name is not charged")
	assert.Empty(t, uOnly, "a budget only B has is ignored for A's gateway")

	// Exactly one warning, for A, to A's channels.
	require.Len(t, e.notifier.sent, 1)
	assert.Equal(t, e.a.id, e.notifier.sent[0].OrgID)
	assert.Equal(t, e.a.handle, e.notifier.sent[0].OrgName)
	assert.Contains(t, e.notifier.sent[0].ID, ba.ID.String())

	// Gateway B reports a lower total with the same usage uuid and key: independent.
	e.warn.RecordUsage(ctx, e.b.gateway.UUID.String(), moUsagePayload(t, "shared", usageUUID, "10", costKey, "10"))
	e.warn.HandleCostReport(ctx, e.a.gateway.UUID.String(), moCostReport(t, "gw", 1, costKey, "85"), nil)
	e.warn.HandleCostReport(ctx, e.b.gateway.UUID.String(), moCostReport(t, "gw", 1, costKey, "90"), nil)
	ua, _ = e.usage.ForBudget(ctx, ba.ID)
	ub, _ = e.usage.ForBudget(ctx, bb.ID)
	assert.Equal(t, "85", ua[0].Spent)
	require.Len(t, ub, 1)
	assert.Equal(t, "10", ub[0].Spent)
	require.Len(t, e.notifier.sent, 1, "B stayed under its threshold")

	// B crosses: a second warning, for B.
	e.warn.RecordUsage(ctx, e.b.gateway.UUID.String(), moUsagePayload(t, "shared", usageUUID, "90", costKey, "90"))
	require.Len(t, e.notifier.sent, 2)
	assert.Equal(t, e.b.id, e.notifier.sent[1].OrgID)
	assert.NotEqual(t, e.notifier.sent[0].ID, e.notifier.sent[1].ID, "warning ids never collide across orgs")

	// Costs: same key, separate totals per org.
	ra, err := e.costs.Costs(ctx, e.a.id, e.a.handle, "", nil)
	require.NoError(t, err)
	rb, err := e.costs.Costs(ctx, e.b.id, e.b.handle, "", nil)
	require.NoError(t, err)
	require.Len(t, ra.CostByGroup, 1)
	require.Len(t, rb.CostByGroup, 1)
	assert.Equal(t, "85.00", ra.CostByGroup[0].Cost)
	assert.Equal(t, "90.00", rb.CostByGroup[0].Cost)
	assert.Equal(t, e.a.handle, *ra.CostByGroup[0].Id.Get())

	// The budget as read through the API: spend this period per org.
	sa, _ := e.svc.Get(ctx, e.a.id, "shared")
	sb, _ := e.svc.Get(ctx, e.b.id, "shared")
	assert.Equal(t, "85.00", sa.Status.CurrentPeriod.Spent)
	assert.Equal(t, "90.00", sb.Status.CurrentPeriod.Spent)
}

func TestMultiOrg_CoalescedUsageIsKeptPerOrg(t *testing.T) {
	e := newMOEnv(t)
	ctx := context.Background()
	_, _ = e.svc.Create(ctx, e.a.id, "alice", moKind("shared", "100"))
	_, _ = e.svc.Create(ctx, e.b.id, "bob", moKind("shared", "100"))
	usageUUID, costKey := uuid.NewString(), uuid.NewString()

	// Started service: reports are coalesced per org, then flushed.
	require.NoError(t, e.warn.Start(ctx))
	e.warn.HandleUsage(ctx, e.a.gateway.UUID.String(), moUsagePayload(t, "shared", usageUUID, "30", costKey, "30"))
	e.warn.HandleUsage(ctx, e.b.gateway.UUID.String(), moUsagePayload(t, "shared", usageUUID, "5", costKey, "5"))
	e.warn.HandleUsage(ctx, e.a.gateway.UUID.String(), moUsagePayload(t, "shared", usageUUID, "20", costKey, "20")) // lower, same org
	require.NoError(t, e.warn.Stop())
	e.warn.HandleCostReport(ctx, e.a.gateway.UUID.String(), moCostReport(t, "gw", 1, costKey, "30"), nil)
	e.warn.HandleCostReport(ctx, e.b.gateway.UUID.String(), moCostReport(t, "gw", 1, costKey, "5"), nil)

	ba, _ := e.budgets.Get(ctx, e.a.id, "shared")
	bb, _ := e.budgets.Get(ctx, e.b.id, "shared")
	ua, _ := e.usage.ForBudget(ctx, ba.ID)
	ub, _ := e.usage.ForBudget(ctx, bb.ID)
	require.Len(t, ua, 1)
	require.Len(t, ub, 1)
	assert.Equal(t, "30", ua[0].Spent)
	assert.Equal(t, "5", ub[0].Spent, "B's total is not raised to A's by the coalescing map")
	ra, _ := e.costs.Costs(ctx, e.a.id, e.a.handle, "", nil)
	rb, _ := e.costs.Costs(ctx, e.b.id, e.b.handle, "", nil)
	assert.Equal(t, "30.00", ra.CostByGroup[0].Cost)
	assert.Equal(t, "5.00", rb.CostByGroup[0].Cost)
}

func moResource(dpid, name, extra string) gwmodels.GatewayResourceItem {
	doc := fmt.Sprintf(`{"apiVersion":"ai-control-plane.choreolabs.com/v1","kind":"Budget","metadata":{"name":%q%s},`+
		`"spec":{"status":"active","limit":{"amount":"50","period":"month","action":"allow"},"filters":[],"exemptions":[]}}`, name, extra)
	return gwmodels.GatewayResourceItem{DPID: dpid, Configuration: json.RawMessage(doc)}
}

func TestMultiOrg_GatewayResourcePushIsScopedToItsOrg(t *testing.T) {
	e := newMOEnv(t)
	ctx := context.Background()
	_, err := e.svc.Create(ctx, e.b.id, "bob", moKind("only-b", "200"))
	require.NoError(t, err)
	_, err = e.svc.Create(ctx, e.a.id, "alice", moKind("cp-a", "200"))
	require.NoError(t, err)

	// A credential of B presented for A's gateway is not found.
	_, err = e.sync.Sync(ctx, e.a.gateway.UUID.String(), e.b.id, gwmodels.GatewayResourcesRequest{})
	assert.ErrorIs(t, err, gwerr.ErrGatewayNotFound)

	// A's gateway pushes "only-b" (a name B holds), "cp-a" (A's control-plane budget), and
	// one naming B's handle in the org-id annotation.
	annotated := fmt.Sprintf(`,"annotations":{%q:%q}`, AnnotationOrgID, e.b.handle)
	resp, err := e.sync.Sync(ctx, e.a.gateway.UUID.String(), e.a.id, gwmodels.GatewayResourcesRequest{
		Resources: []gwmodels.GatewayResourceItem{
			moResource("d1", "only-b", ""), moResource("d2", "cp-a", ""), moResource("d3", "claims-b", annotated),
		},
	})
	require.NoError(t, err)
	assert.Equal(t, gwmodels.GatewayResourceStatusSynced, resp.Resources["d1"].Status, "A has no 'only-b': it is A's own budget now")
	assert.Equal(t, BudgetErrAlreadyExists, resp.Resources["d2"].Error)
	assert.Equal(t, GatewayResourceErrInvalid, resp.Resources["d3"].Error, "an annotation naming another org is refused")

	bb, _ := e.budgets.Get(ctx, e.b.id, "only-b")
	assert.Equal(t, gwmodels.BudgetOriginControlPlane, bb.Origin, "B's budget is unchanged")
	assert.Equal(t, "200", bb.Configuration.Limit.Amount)
	ba, err := e.budgets.Get(ctx, e.a.id, "only-b")
	require.NoError(t, err)
	assert.Equal(t, gwmodels.BudgetOriginGateway, ba.Origin)
	_, err = e.budgets.Get(ctx, e.b.id, "claims-b")
	assert.ErrorIs(t, err, gwerr.ErrBudgetNotFound)

	// Gateway B pushes the same name: both orgs hold a gateway budget of that name.
	resp, err = e.sync.Sync(ctx, e.b.gateway.UUID.String(), e.b.id, gwmodels.GatewayResourcesRequest{
		Resources: []gwmodels.GatewayResourceItem{moResource("d1", "gw-shared", "")},
	})
	require.NoError(t, err)
	assert.Equal(t, gwmodels.GatewayResourceStatusSynced, resp.Resources["d1"].Status)
	_, err = e.sync.Sync(ctx, e.a.gateway.UUID.String(), e.a.id, gwmodels.GatewayResourcesRequest{
		Resources: []gwmodels.GatewayResourceItem{moResource("d1", "gw-shared", "")},
	})
	require.NoError(t, err)

	// A complete push from A listing nothing, then a delete naming B's budget, leave B's.
	_, err = e.sync.Sync(ctx, e.a.gateway.UUID.String(), e.a.id, gwmodels.GatewayResourcesRequest{Complete: true})
	require.NoError(t, err)
	_, err = e.sync.Sync(ctx, e.a.gateway.UUID.String(), e.a.id, gwmodels.GatewayResourcesRequest{
		Deleted: []gwmodels.GatewayResourceItem{moResource("d9", "gw-shared", ""), moResource("d8", "only-b", "")},
	})
	require.NoError(t, err)
	_, err = e.budgets.Get(ctx, e.b.id, "gw-shared")
	require.NoError(t, err, "B's gateway budget survives A's complete push and delete")
	_, err = e.budgets.Get(ctx, e.b.id, "only-b")
	require.NoError(t, err)
	_, err = e.budgets.Get(ctx, e.a.id, "gw-shared")
	assert.ErrorIs(t, err, gwerr.ErrBudgetNotFound)
	_, err = e.budgets.Get(ctx, e.a.id, "cp-a")
	require.NoError(t, err, "A's control-plane budget is not a gateway budget")
}

func TestMultiOrg_GatewaysGetOnlyTheirOrgsBudgets(t *testing.T) {
	e := newMOEnv(t)
	ctx := context.Background()
	_, _ = e.svc.Create(ctx, e.a.id, "alice", moKind("a-one", "1"))
	_, _ = e.svc.Create(ctx, e.b.id, "bob", moKind("b-one", "1"))
	_, _ = e.svc.Create(ctx, e.b.id, "bob", moKind("a-one", "2"))
	bg := NewBudgetGateways(nil, e.gateways, e.budgets)

	got, err := bg.ForGatewayID(ctx, e.a.id, e.a.gateway.UUID.String())
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "a-one", got[0].Budget.Metadata.Name)
	assert.Equal(t, e.a.handle, got[0].Budget.Metadata.Annotations[AnnotationOrgID])
	got, err = bg.ForGatewayID(ctx, e.b.id, e.b.gateway.UUID.String())
	require.NoError(t, err)
	assert.Len(t, got, 2)

	// A's credential for B's gateway id, and vice versa: not found.
	_, err = bg.ForGatewayID(ctx, e.a.id, e.b.gateway.UUID.String())
	assert.ErrorIs(t, err, gwerr.ErrGatewayNotFound)

	// Broadcast targets are the org's own egress gateways.
	t1, err := bg.targets(ctx, e.a.id)
	require.NoError(t, err)
	assert.Equal(t, []string{e.a.gateway.UUID.String()}, t1)
	t2, _ := bg.targets(ctx, e.b.id)
	assert.Equal(t, []string{e.b.gateway.UUID.String()}, t2)
}

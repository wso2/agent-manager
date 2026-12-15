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

package gwsvc

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
)

// permsHolding holds the named permissions, as the module's manifest names them.
func permsHolding(held ...string) *Permissions {
	p := NewPermissions()
	p.Use(func(_ context.Context, perm string) bool { return slices.Contains(held, perm) })
	return p
}

func developerPerms() *Permissions {
	return permsHolding("llm_proxy:api_key_manage", "agent_api_key:manage")
}

func providerKeyPerms() *Permissions { return permsHolding("llm_provider_gateway:api_key_manage") }

// orgKeys answers ListPermanentByArtifactKinds: "default" names both an LLM proxy's key and
// a provider's.
func orgKeys(_ string, kinds []string) ([]gwmodels.StoredAPIKey, error) {
	byKind := map[string][]string{
		gwmodels.KindLLMProxy:    {"team-a", "default"},
		gwmodels.KindAgent:       {"ops-bot"},
		gwmodels.KindLLMProvider: {"org-openai", "default"},
	}
	out := []gwmodels.StoredAPIKey{}
	for _, kind := range kinds {
		for _, name := range byKind[kind] {
			out = append(out, gwmodels.StoredAPIKey{Name: name})
		}
	}
	return out, nil
}

// keyCostRows are one month's costs: two proxy keys (team-a is listed, shop-agent-key is
// the platform's), two direct provider calls and a request with no key.
var keyCostRows = []gwmodels.CostUsage{
	costRowFor(time.November, "shop", "", "team-a", "", "openai", "gpt-4o", "10", 0),
	costRowFor(time.November, "shop", "cart", "shop-agent-key", "", "openai", "gpt-4o", "5", 0),
	costRowFor(time.November, "", "", "org-openai", "", "openai", "gpt-4o", "3", 0),
	costRowFor(time.November, "", "", "team-a", "", "openai", "gpt-4o", "2", 0),
	costRowFor(time.November, "shop", "", "", "", "openai", "gpt-4o", "1", 0),
}

// costByKey is the cost report grouped by API key, as name to total.
func costByKey(t *testing.T, perms *Permissions, filters ...string) map[string]string {
	t.Helper()
	_, repo := newCostTestService(keyCostRows)
	keys := &gwrepomocks.APIKeyRepositoryMock{ListPermanentByArtifactKindsFunc: orgKeys}
	s := NewCostService(repo, keys, perms).(*costService)
	s.now = func() time.Time { return costTestNow }
	report, err := s.Costs(context.Background(), budgetTestOrg, "acme", "apiKey", filters)
	require.NoError(t, err)
	out := map[string]string{}
	for _, g := range report.CostByGroup {
		name := "(no key)"
		if id := g.Id.Get(); id != nil {
			name = *id
		}
		out[name] = g.Cost
	}
	return out
}

func TestCostService_NamesOnlyListedKeys(t *testing.T) {
	assert.Equal(t, map[string]string{"team-a": "10.00", "Other keys": "10.00", "(no key)": "1.00"},
		costByKey(t, developerPerms()),
		"the platform's proxy key and every direct provider call are other keys")
	assert.Equal(t, map[string]string{"team-a": "12.00", "shop-agent-key": "5.00", "org-openai": "3.00", "(no key)": "1.00"},
		costByKey(t, providerKeyPerms()))
	assert.Equal(t, map[string]string{"Other keys": "20.00", "(no key)": "1.00"}, costByKey(t, permsHolding()),
		"a caller who can list no key is shown no name")
	assert.Equal(t, map[string]string{"Other keys": "20.00", "(no key)": "1.00"}, costByKey(t, nil),
		"without a permission check, names are hidden")

	assert.Empty(t, costByKey(t, developerPerms(), "apiKey:org-openai"), "a hidden name matches nothing")
	assert.Empty(t, costByKey(t, developerPerms(), "apiKey:shop-agent-key"))
	assert.Equal(t, map[string]string{"org-openai": "3.00"}, costByKey(t, providerKeyPerms(), "apiKey:org-openai"))
	assert.Equal(t, map[string]string{"Other keys": "10.00"}, costByKey(t, developerPerms(), "apiKey:Other keys"))

	assert.Equal(t, "org-openai", keyCostRows[2].Dimensions[gwmodels.CostDimAPIKey], "the rows read are not changed")
}

// keyBudget is a budget naming keys in its filters and exemptions, read by a caller holding
// perms.
func keyBudget(t *testing.T, perms *Permissions) *budgetTestEnv {
	t.Helper()
	env := newBudgetTestEnv(t)
	createTestBudget(t, env, "by-key")
	b := env.store["by-key"]
	key := func(name string) gwmodels.BudgetFilter { return gwmodels.BudgetFilter{Type: "apiKey", ID: &name} }
	b.Configuration.Filters = []gwmodels.BudgetFilter{key("team-a"), key("org-openai"), key("shop-agent-key"), key("ops-bot")}
	hidden := "default"
	b.Configuration.Exemptions = []gwmodels.BudgetExemption{{Type: "apiKey", ID: &hidden}}
	env.store["by-key"] = b
	env.apiKeys.ListPermanentByArtifactKindsFunc = orgKeys
	env.svc.(*budgetService).perms = perms
	return env
}

// namedKeys are the key names of a budget's filters and exemptions, as returned.
func namedKeys(b apiv1.Budget) (filters, exemptions []string) {
	for _, f := range b.Spec.Filters {
		filters = append(filters, *f.Id)
	}
	for _, x := range b.Spec.Exemptions {
		exemptions = append(exemptions, *x.Id)
	}
	return filters, exemptions
}

func TestBudgetService_DefinitionsNameOnlyListedKeys(t *testing.T) {
	ctx := context.Background()
	env := keyBudget(t, developerPerms())

	got, err := env.svc.Get(ctx, budgetTestOrg, "by-key")
	require.NoError(t, err)
	filters, exemptions := namedKeys(*got)
	assert.Equal(t, []string{"team-a", "Other keys", "ops-bot"}, filters, "hidden names are listed once")
	assert.Equal(t, []string{"Other keys"}, exemptions, "a name a provider key also has is hidden")

	list, err := env.svc.List(ctx, budgetTestOrg, nil, nil, "", "", 20, 0)
	require.NoError(t, err)
	require.Len(t, list.Budgets, 1)
	filters, _ = namedKeys(list.Budgets[0])
	assert.Equal(t, []string{"team-a", "Other keys", "ops-bot"}, filters)

	for _, filter := range []string{"apiKey:org-openai", "apiKey:default"} {
		list, err = env.svc.List(ctx, budgetTestOrg, []string{filter}, nil, "", "", 20, 0)
		require.NoError(t, err)
		assert.Zero(t, list.Total, "%s: a hidden name matches nothing", filter)
	}

	env.svc.(*budgetService).perms = providerKeyPerms()
	got, err = env.svc.Get(ctx, budgetTestOrg, "by-key")
	require.NoError(t, err)
	filters, exemptions = namedKeys(*got)
	assert.Equal(t, []string{"team-a", "org-openai", "shop-agent-key", "ops-bot"}, filters, "the stored budget is not changed")
	assert.Equal(t, []string{"default"}, exemptions)
	list, err = env.svc.List(ctx, budgetTestOrg, []string{"apiKey:org-openai"}, nil, "", "", 20, 0)
	require.NoError(t, err)
	assert.Equal(t, int32(1), list.Total)
}

func TestBudgetService_UsageNamesOnlyListedKeys(t *testing.T) {
	ctx := context.Background()
	env := keyBudget(t, developerPerms())
	id := env.store["by-key"].ID
	november := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	env.usage = []gwmodels.BudgetUsage{
		spendRow(id, map[string]string{"apiKey": "team-a"}, november, "4", 0),
		spendRow(id, map[string]string{"apiKey": "org-openai"}, november, "6", 1),
		spendRow(id, map[string]string{"apiKey": "shop-agent-key"}, november, "1", 2),
	}

	page, err := env.svc.Usage(ctx, budgetTestOrg, "by-key", 20, 0)
	require.NoError(t, err)
	assert.Equal(t, int32(2), page.Total)
	assert.Equal(t, []apiv1.BudgetUsageEntry{
		{Usage: map[string]string{"apiKey": "Other keys"}, Spent: "7.00", UnpricedRequests: 3},
		{Usage: map[string]string{"apiKey": "team-a"}, Spent: "4.00", UnpricedRequests: 0},
	}, page.Usages, "hidden keys are one entry, ordered by its total")

	second, err := env.svc.Usage(ctx, budgetTestOrg, "by-key", 1, 1)
	require.NoError(t, err)
	require.Len(t, second.Usages, 1)
	assert.Equal(t, "team-a", second.Usages[0].Usage["apiKey"])
	assert.Equal(t, "org-openai", env.usage[1].Usage["apiKey"], "the rows read are not changed")

	env.svc.(*budgetService).perms = providerKeyPerms()
	page, err = env.svc.Usage(ctx, budgetTestOrg, "by-key", 20, 0)
	require.NoError(t, err)
	assert.Equal(t, int32(3), page.Total)
	assert.Equal(t, "org-openai", page.Usages[0].Usage["apiKey"])
}

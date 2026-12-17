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
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwperm"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
)

// permsHolding holds the named permissions, as the module's manifest names them.
func permsHolding(held ...string) *Permissions {
	p := NewPermissions()
	p.Use(func(_ context.Context, perm string) bool { return slices.Contains(held, perm) })
	return p
}

// The permissions that open a key list, as held by the predefined roles the callers below
// stand for: a Developer, an AI Lead or Platform Engineer, and an Admin.
var (
	developerKeyLists = []string{"llm_proxy:api_key_manage", "agent_api_key:manage", "agent:read"}
	leadKeyLists      = []string{"llm_provider_gateway:api_key_manage", "agent_api_key:manage", "agent:read"}
	adminKeyLists     = []string{"llm_provider_gateway:api_key_manage", "llm_proxy:api_key_manage", "agent_api_key:manage", "agent:read"}
)

func developerPerms() *Permissions { return permsHolding(developerKeyLists...) }
func leadPerms() *Permissions      { return permsHolding(leadKeyLists...) }
func adminPerms() *Permissions     { return permsHolding(adminKeyLists...) }

func providerKeyPerms() *Permissions { return permsHolding("llm_provider_gateway:api_key_manage") }

func TestKeyListPermissionsOfRoles(t *testing.T) {
	keyLists := adminKeyLists
	for role, want := range map[string][]string{
		gwperm.RoleAdmin:            adminKeyLists,
		gwperm.RoleAILead:           leadKeyLists,
		gwperm.RolePlatformEngineer: leadKeyLists,
		gwperm.RoleDeveloper:        developerKeyLists,
	} {
		var got []string
		for _, perm := range gwperm.RoleGrants[role] {
			if slices.Contains(keyLists, perm) {
				got = append(got, perm)
			}
		}
		if slices.Contains(rbac.PredefinedRolePermissions[role], rbac.AgentRead) {
			got = append(got, "agent:read")
		}
		assert.ElementsMatch(t, want, got, "%s: the key lists the callers in these tests stand for", role)
	}
}

// orgKeys answers ListPermanentByArtifactKinds: "default" names both an LLM proxy's key and
// a provider's, and "standalone-key" is on a proxy no agent uses.
func orgKeys(_ string, kinds []string) ([]gwmodels.StoredAPIKey, error) {
	byKind := map[string][]string{
		gwmodels.KindLLMProxy:    {"team-a", "standalone-key", "default"},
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

// keyTestEnvID is the organization's default environment in these tests.
const keyTestEnvID = "0193f1c2-0000-7000-8000-0000000000e1"

// keyTestEnv answers GetEnvironmentByName: the organization has its default environment only.
func keyTestEnv(_ context.Context, _, name string) (*modkit.Environment, error) {
	if name != gwmodels.DefaultEnvironmentName {
		return nil, modkit.ErrNotFound
	}
	return &modkit.Environment{ID: keyTestEnvID, Name: name}, nil
}

func keyTestCore() *gwtest.Core { return &gwtest.Core{GetEnvironmentFunc: keyTestEnv} }

// agentProxyKeys answers ListPermanentByAgentProxies: team-a is on the proxy an agent's model
// configuration maps to the default environment, and no other environment is asked for.
func agentProxyKeys(_ context.Context, _, envID string) ([]gwmodels.StoredAPIKey, error) {
	if envID != keyTestEnvID {
		return []gwmodels.StoredAPIKey{}, nil
	}
	return []gwmodels.StoredAPIKey{{Name: "team-a"}}, nil
}

// orgKeyRepo is the organization's keys: orgKeys and agentProxyKeys.
func orgKeyRepo() *gwrepomocks.APIKeyRepositoryMock {
	return &gwrepomocks.APIKeyRepositoryMock{
		ListPermanentByArtifactKindsFunc: orgKeys,
		ListPermanentByAgentProxiesFunc:  agentProxyKeys,
	}
}

// keyCostRows are one month's costs: three proxy keys (team-a is on an agent's proxy and
// standalone-key on another; shop-agent-key is the platform's and in no list), two direct
// provider calls and a request with no key.
var keyCostRows = []gwmodels.CostUsage{
	costRowFor(time.November, "shop", "", "team-a", "", "openai", "gpt-4o", "10", 0),
	costRowFor(time.November, "shop", "cart", "shop-agent-key", "", "openai", "gpt-4o", "5", 0),
	costRowFor(time.November, "", "", "org-openai", "", "openai", "gpt-4o", "3", 0),
	costRowFor(time.November, "", "", "team-a", "", "openai", "gpt-4o", "2", 0),
	costRowFor(time.November, "shop", "", "", "", "openai", "gpt-4o", "1", 0),
	costRowFor(time.November, "shop", "", "standalone-key", "", "openai", "gpt-4o", "4", 0),
}

// costByKey is the cost report grouped by API key, as name to total.
func costByKey(t *testing.T, perms *Permissions, filters ...string) map[string]string {
	t.Helper()
	_, repo := newCostTestService(keyCostRows)
	s := NewCostService(repo, orgKeyRepo(), keyTestCore(), perms).(*costService)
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

// A caller who can only read agents is shown the keys an agent's model configuration lists: those of
// the proxy it maps to the default environment. With no such environment there is no such list, and a
// lookup that fails fails the read rather than hiding or showing names by guess.
func TestShownKeysFor_AgentProxyKeysAreThoseOfTheDefaultEnvironment(t *testing.T) {
	ctx := context.Background()
	perms := permsHolding("agent:read")
	var asked []string
	repo := &gwrepomocks.APIKeyRepositoryMock{
		ListPermanentByArtifactKindsFunc: orgKeys,
		ListPermanentByAgentProxiesFunc: func(ctx context.Context, ouID, envID string) ([]gwmodels.StoredAPIKey, error) {
			asked = append(asked, envID)
			return agentProxyKeys(ctx, ouID, envID)
		},
	}

	shown, err := shownKeysFor(ctx, perms, repo, keyTestCore(), budgetTestOrg)
	require.NoError(t, err)
	assert.Equal(t, []string{keyTestEnvID}, asked)
	assert.Equal(t, "team-a", shown.ofName("team-a"))

	asked = nil
	noDefault := &gwtest.Core{GetEnvironmentFunc: func(context.Context, string, string) (*modkit.Environment, error) {
		return nil, modkit.ErrNotFound
	}}
	shown, err = shownKeysFor(ctx, perms, repo, noDefault, budgetTestOrg)
	require.NoError(t, err)
	assert.Empty(t, asked, "no environment, no lookup of keys")
	assert.Equal(t, otherKeys, shown.ofName("team-a"))

	broken := &gwtest.Core{GetEnvironmentFunc: func(context.Context, string, string) (*modkit.Environment, error) {
		return nil, errors.New("core unavailable")
	}}
	_, err = shownKeysFor(ctx, perms, repo, broken, budgetTestOrg)
	require.ErrorContains(t, err, "core unavailable")
	assert.Empty(t, asked)
}

func TestCostService_NamesOnlyListedKeys(t *testing.T) {
	// Rows: team-a 10 (agent proxy), shop-agent-key 5 (in no list), org-openai 3 (direct),
	// team-a 2 (direct), no key 1, standalone-key 4 (proxy no agent uses).
	assert.Equal(t, map[string]string{"team-a": "10.00", "standalone-key": "4.00", "Other keys": "10.00", "(no key)": "1.00"},
		costByKey(t, developerPerms()),
		"the platform's key and every direct provider call are other keys (5 + 3 + 2)")
	assert.Equal(t, map[string]string{"team-a": "10.00", "standalone-key": "4.00", "org-openai": "3.00", "Other keys": "7.00", "(no key)": "1.00"},
		costByKey(t, adminPerms()),
		"even with every list, the platform's key and a provider call named like a proxy key are other keys (5 + 2)")
	assert.Equal(t, map[string]string{"team-a": "10.00", "org-openai": "3.00", "Other keys": "11.00", "(no key)": "1.00"},
		costByKey(t, leadPerms()),
		"one who lists provider keys and reads agents is shown the agent proxies' keys, not a standalone proxy's (5 + 2 + 4)")
	assert.Equal(t, map[string]string{"team-a": "10.00", "Other keys": "14.00", "(no key)": "1.00"},
		costByKey(t, permsHolding("agent:read")),
		"one who only reads agents is shown the keys of their proxies (5 + 3 + 2 + 4)")
	assert.Equal(t, map[string]string{"Other keys": "24.00", "(no key)": "1.00"}, costByKey(t, permsHolding()),
		"a caller who can list no key is shown no name")
	assert.Equal(t, map[string]string{"Other keys": "24.00", "(no key)": "1.00"}, costByKey(t, nil),
		"without a permission check, names are hidden")

	assert.Empty(t, costByKey(t, developerPerms(), "apiKey:org-openai"), "a hidden name matches nothing")
	assert.Empty(t, costByKey(t, developerPerms(), "apiKey:shop-agent-key"))
	assert.Empty(t, costByKey(t, adminPerms(), "apiKey:shop-agent-key"))
	assert.Empty(t, costByKey(t, leadPerms(), "apiKey:standalone-key"), "a standalone proxy's key is hidden from one who cannot list proxy keys")
	assert.Equal(t, map[string]string{"team-a": "10.00"}, costByKey(t, leadPerms(), "apiKey:team-a"),
		"the direct call named team-a is not the agent proxy's key")
	assert.Equal(t, map[string]string{"org-openai": "3.00"}, costByKey(t, leadPerms(), "apiKey:org-openai"))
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
	b.Configuration.Filters = []gwmodels.BudgetFilter{
		key("team-a"), key("org-openai"), key("shop-agent-key"), key("ops-bot"), key("standalone-key"),
	}
	hidden := "default"
	b.Configuration.Exemptions = []gwmodels.BudgetExemption{{Type: "apiKey", ID: &hidden}}
	env.store["by-key"] = b
	env.apiKeys.ListPermanentByArtifactKindsFunc = orgKeys
	env.apiKeys.ListPermanentByAgentProxiesFunc = agentProxyKeys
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
	budgets := env.svc.(*budgetService)

	got, err := env.svc.Get(ctx, budgetTestOrg, "by-key")
	require.NoError(t, err)
	filters, exemptions := namedKeys(*got)
	assert.Equal(t, []string{"team-a", "Other keys", "ops-bot", "standalone-key"}, filters, "hidden names are listed once")
	assert.Equal(t, []string{"Other keys"}, exemptions, "a name a provider key also has is hidden")

	list, err := env.svc.List(ctx, budgetTestOrg, nil, nil, "", "", 20, 0)
	require.NoError(t, err)
	require.Len(t, list.Budgets, 1)
	filters, _ = namedKeys(list.Budgets[0])
	assert.Equal(t, []string{"team-a", "Other keys", "ops-bot", "standalone-key"}, filters)

	total := func(filter string) int32 {
		list, err := env.svc.List(ctx, budgetTestOrg, []string{filter}, nil, "", "", 20, 0)
		require.NoError(t, err)
		return list.Total
	}
	assert.Zero(t, total("apiKey:org-openai"), "a hidden name matches nothing")
	assert.Zero(t, total("apiKey:default"))

	budgets.perms = adminPerms()
	got, err = env.svc.Get(ctx, budgetTestOrg, "by-key")
	require.NoError(t, err)
	filters, exemptions = namedKeys(*got)
	assert.Equal(t, []string{"team-a", "org-openai", "Other keys", "ops-bot", "standalone-key"}, filters,
		"the platform's key is in no list, even an Admin's")
	assert.Equal(t, []string{"default"}, exemptions)
	assert.Equal(t, int32(1), total("apiKey:org-openai"))

	budgets.perms = leadPerms()
	got, err = env.svc.Get(ctx, budgetTestOrg, "by-key")
	require.NoError(t, err)
	filters, exemptions = namedKeys(*got)
	assert.Equal(t, []string{"team-a", "org-openai", "Other keys", "ops-bot"}, filters,
		"a key on an agent's proxy is shown to one who reads agents; a standalone proxy's is not")
	assert.Equal(t, []string{"default"}, exemptions, "a provider key's name is shown to one who lists provider keys")
	assert.Equal(t, int32(1), total("apiKey:team-a"))
	assert.Equal(t, int32(1), total("apiKey:org-openai"))
	assert.Zero(t, total("apiKey:standalone-key"))
	assert.Equal(t, "team-a", *env.store["by-key"].Configuration.Filters[0].ID, "the stored budget is not changed")
}

func TestBudgetService_UsageNamesOnlyListedKeys(t *testing.T) {
	ctx := context.Background()
	env := keyBudget(t, developerPerms())
	budgets := env.svc.(*budgetService)
	id := env.store["by-key"].ID
	november := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	env.usage = []gwmodels.BudgetUsage{
		spendRow(id, map[string]string{"apiKey": "team-a"}, november, "4", 0),
		spendRow(id, map[string]string{"apiKey": "org-openai"}, november, "6", 1),
		spendRow(id, map[string]string{"apiKey": "shop-agent-key"}, november, "1", 2),
		spendRow(id, map[string]string{"apiKey": "standalone-key"}, november, "2", 0),
	}
	entry := func(name, spent string, unpriced int64) apiv1.BudgetUsageEntry {
		return apiv1.BudgetUsageEntry{Usage: map[string]string{"apiKey": name}, Spent: spent, UnpricedRequests: unpriced}
	}

	page, err := budgets.Usage(ctx, budgetTestOrg, "by-key", 20, 0)
	require.NoError(t, err)
	assert.Equal(t, int32(3), page.Total)
	assert.Equal(t, []apiv1.BudgetUsageEntry{
		entry("Other keys", "7.00", 3), entry("team-a", "4.00", 0), entry("standalone-key", "2.00", 0),
	}, page.Usages, "hidden keys are one entry, ordered by its total (6 + 1)")

	second, err := budgets.Usage(ctx, budgetTestOrg, "by-key", 1, 1)
	require.NoError(t, err)
	require.Len(t, second.Usages, 1)
	assert.Equal(t, "team-a", second.Usages[0].Usage["apiKey"])
	assert.Equal(t, "org-openai", env.usage[1].Usage["apiKey"], "the rows read are not changed")

	budgets.perms = adminPerms()
	page, err = budgets.Usage(ctx, budgetTestOrg, "by-key", 20, 0)
	require.NoError(t, err)
	assert.Equal(t, int32(4), page.Total)
	assert.Equal(t, []apiv1.BudgetUsageEntry{
		entry("org-openai", "6.00", 1), entry("team-a", "4.00", 0), entry("standalone-key", "2.00", 0), entry("Other keys", "1.00", 2),
	}, page.Usages, "the platform's key is in no list, even an Admin's")

	budgets.perms = leadPerms()
	page, err = budgets.Usage(ctx, budgetTestOrg, "by-key", 20, 0)
	require.NoError(t, err)
	assert.Equal(t, int32(3), page.Total)
	assert.Equal(t, []apiv1.BudgetUsageEntry{
		entry("org-openai", "6.00", 1), entry("team-a", "4.00", 0), entry("Other keys", "3.00", 2),
	}, page.Usages, "a standalone proxy's key is combined with the platform's for one who cannot list proxy keys (1 + 2)")
}

// storedKeyNames are the API key names a budget stores in its filters and exemptions.
func storedKeyNames(c gwmodels.BudgetConfig) (filters, exemptions []string) {
	for _, f := range c.Filters {
		if f.Type == "apiKey" && f.ID != nil {
			filters = append(filters, *f.ID)
		}
	}
	for _, x := range c.Exemptions {
		if x.Type == "apiKey" && x.ID != nil {
			exemptions = append(exemptions, *x.ID)
		}
	}
	return filters, exemptions
}

// A budget read by a caller who is not shown some of its keys comes back with "Other keys" for
// them. Saving it again, as enabling or disabling it does, keeps the stored references.
func TestBudgetService_UpdateKeepsTheKeysTheCallerWasNotShown(t *testing.T) {
	ctx := context.Background()
	env := keyBudget(t, developerPerms())
	read := func() apiv1.Budget {
		got, err := env.svc.Get(ctx, budgetTestOrg, "by-key")
		require.NoError(t, err)
		kind := *got
		kind.Status = nil
		return kind
	}
	wantFilters, wantExemptions := storedKeyNames(env.store["by-key"].Configuration)

	kind := read()
	inactive := "inactive"
	kind.Spec.Status = &inactive
	resp, err := env.svc.Update(ctx, budgetTestOrg, "by-key", kind)
	require.NoError(t, err, "disabling a budget does not need the names")
	assert.Equal(t, "inactive", resp.Spec.GetStatus())
	filters, exemptions := storedKeyNames(env.store["by-key"].Configuration)
	assert.Equal(t, wantFilters, filters, "the filters are as stored")
	assert.Equal(t, wantExemptions, exemptions, "so are the exemptions")
	assert.NotContains(t, append(filters, exemptions...), otherKeys, "the aggregate is never stored")
	sentFilters, sentExemptions := storedKeyNames(env.sender.last.Configuration)
	assert.Equal(t, wantFilters, sentFilters, "gateways are sent the names")
	assert.Equal(t, wantExemptions, sentExemptions)
	// The answer names what a read does, and no more.
	answerFilters, answerExemptions := namedKeys(*resp)
	assert.Equal(t, []string{"team-a", otherKeys, "ops-bot", "standalone-key"}, answerFilters)
	assert.Equal(t, []string{otherKeys}, answerExemptions)
	readFilters, readExemptions := namedKeys(read())
	assert.Equal(t, readFilters, answerFilters)
	assert.Equal(t, readExemptions, answerExemptions)

	kind = read()
	kind.Spec.Exemptions = nil
	resp, err = env.svc.Update(ctx, budgetTestOrg, "by-key", kind)
	require.NoError(t, err, "taking the entry out takes the references out")
	filters, exemptions = storedKeyNames(env.store["by-key"].Configuration)
	assert.Equal(t, wantFilters, filters)
	assert.Empty(t, exemptions)
	_, answerExemptions = namedKeys(*resp)
	assert.Empty(t, answerExemptions)

	kind = read()
	kind.Spec.Filters = slices.DeleteFunc(kind.Spec.Filters, func(f apiv1.BudgetFilter) bool { return f.GetId() == otherKeys })
	_, err = env.svc.Update(ctx, budgetTestOrg, "by-key", kind)
	var be *BudgetError
	require.ErrorAs(t, err, &be, "the filters are fixed after creation, with or without the names")
	assert.Equal(t, "spec.filters", be.Field)
	filters, _ = storedKeyNames(env.store["by-key"].Configuration)
	assert.Equal(t, wantFilters, filters, "a refused update changes nothing")
}

// "Other keys" stands for stored references only: with none behind it, it names a key that does not
// exist, and a caller who is shown every name has no use for it.
func TestBudgetService_OtherKeysIsNotAKeyToName(t *testing.T) {
	ctx := context.Background()
	env := newBudgetTestEnv(t)
	createTestBudget(t, env, "plain")
	// A key that bears the reserved name, stored before it was refused, does not make it one to name.
	env.apiKeys.ListPermanentByArtifactKindsFunc = func(ouID string, kinds []string) ([]gwmodels.StoredAPIKey, error) {
		keys, err := orgKeys(ouID, kinds)
		return append(keys, gwmodels.StoredAPIKey{Name: otherKeys}), err
	}
	env.apiKeys.ListPermanentByAgentProxiesFunc = agentProxyKeys
	budgets := env.svc.(*budgetService)
	budgets.perms = adminPerms()
	for _, caller := range []*Permissions{adminPerms(), developerPerms(), permsHolding()} {
		budgets.perms = caller
		got, err := env.svc.Get(ctx, budgetTestOrg, "plain")
		require.NoError(t, err)
		kind := *got
		kind.Status = nil
		kind.Spec.Exemptions = []apiv1.BudgetExemption{{Type: "apiKey", Id: strPtr(otherKeys)}}
		_, err = env.svc.Update(ctx, budgetTestOrg, "plain", kind)
		var be *BudgetError
		require.ErrorAs(t, err, &be)
		assert.Equal(t, "spec.exemptions[0].id", be.Field)
		_, exemptions := storedKeyNames(env.store["plain"].Configuration)
		assert.Empty(t, exemptions, "nothing is stored")
	}
}

// A stored key that bears the reserved name cannot pass for the aggregate: it is read as part of it.
func TestKeyVisibility_AStoredKeyNamedLikeTheAggregateIsPartOfIt(t *testing.T) {
	ctx := context.Background()
	for _, caller := range []*Permissions{developerPerms(), adminPerms()} {
		shown, err := shownKeysFor(ctx, caller, orgKeyRepo(), keyTestCore(), budgetTestOrg)
		require.NoError(t, err)
		key := func(name string) gwmodels.BudgetFilter { return gwmodels.BudgetFilter{Type: "apiKey", ID: &name} }
		masked := hideKeys(gwmodels.BudgetConfig{Filters: []gwmodels.BudgetFilter{key("team-a"), key(otherKeys), key("shop-agent-key")}}, shown)
		filters, _ := storedKeyNames(masked)
		assert.Equal(t, []string{"team-a", otherKeys}, filters, "one entry for them all, whoever reads")
	}

	env := keyBudget(t, developerPerms())
	id := env.store["by-key"].ID
	november := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	env.usage = []gwmodels.BudgetUsage{
		spendRow(id, map[string]string{"apiKey": "team-a"}, november, "4", 0),
		spendRow(id, map[string]string{"apiKey": "org-openai"}, november, "6", 1),
		spendRow(id, map[string]string{"apiKey": otherKeys}, november, "5", 2),
	}
	page, err := env.svc.(*budgetService).Usage(ctx, budgetTestOrg, "by-key", 20, 0)
	require.NoError(t, err)
	assert.Equal(t, []apiv1.BudgetUsageEntry{
		{Usage: map[string]string{"apiKey": otherKeys}, Spent: "11.00", UnpricedRequests: 3},
		{Usage: map[string]string{"apiKey": "team-a"}, Spent: "4.00", UnpricedRequests: 0},
	}, page.Usages, "the key and the keys not shown are one entry")
}

// The reserved name is refused before a key is stored, whichever artifact it is for.
func TestAPIKeyBroadcaster_RefusesTheReservedName(t *testing.T) {
	stored := 0
	b := &apiKeyBroadcaster{apiKeyRepo: &gwrepomocks.APIKeyRepositoryMock{
		UpsertFunc: func(*gwmodels.StoredAPIKey) error { stored++; return nil },
	}}
	artifact := uuid.NewString()
	_, err := b.broadcastCreateToGateways(nil, "org", "api", artifact, &gwmodels.CreateAPIKeyRequest{Name: otherKeys})
	require.ErrorIs(t, err, httpx.ErrBadRequest)
	assert.Zero(t, stored, "nothing is stored")

	_, err = b.broadcastCreateToGateways(nil, "org", "api", artifact, &gwmodels.CreateAPIKeyRequest{Name: "team-a"})
	require.NoError(t, err)
	assert.Equal(t, 1, stored, "another name is stored as before")
}

// What the caller is shown is looked up before the write: a lookup that fails fails the update,
// and nothing is stored or sent, so a stored update never answers as a failure.
func TestBudgetService_UpdateFailsBeforeTheWriteWhenVisibilityCannotBeRead(t *testing.T) {
	ctx := context.Background()
	env := keyBudget(t, developerPerms())
	got, err := env.svc.Get(ctx, budgetTestOrg, "by-key")
	require.NoError(t, err)
	kind := *got
	kind.Status = nil
	inactive := "inactive"
	kind.Spec.Status = &inactive

	env.apiKeys.ListPermanentByArtifactKindsFunc = func(string, []string) ([]gwmodels.StoredAPIKey, error) {
		return nil, errors.New("db down")
	}
	sent := len(env.sender.sent)
	_, err = env.svc.Update(ctx, budgetTestOrg, "by-key", kind)
	require.Error(t, err)
	assert.NotEqual(t, "inactive", env.store["by-key"].Configuration.Status, "nothing is stored")
	assert.Len(t, env.sender.sent, sent, "nothing is sent to gateways")
}

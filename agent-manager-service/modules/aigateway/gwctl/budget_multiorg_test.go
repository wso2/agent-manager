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

package gwctl_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwperm"
)

// Two organizations, each with its own token and gateway, through the whole server.

func moBudgetBody(name, amount string) string {
	return fmt.Sprintf(`{"apiVersion":"ai-control-plane.choreolabs.com/v1","kind":"Budget","metadata":{"name":%q},`+
		`"spec":{"displayName":%q,"limit":{"amount":%q,"period":"month","action":"allow"}}}`, name, name, amount)
}

func moResourcesBody(name string) string {
	return fmt.Sprintf(`{"complete":false,"resources":[{"dpid":"d1","configuration":{"apiVersion":"ai-control-plane.choreolabs.com/v1",`+
		`"kind":"Budget","metadata":{"name":%q},"spec":{"limit":{"amount":"50","period":"month","action":"allow"}}}}],"deleted":[]}`, name)
}

func TestMultiOrgHTTP_BudgetsOfTwoOrganizations(t *testing.T) {
	a, b := newINTAPI(t), newINTAPI(t)
	require.NotEqual(t, a.org, b.org)

	expect(t, a.do(http.MethodPost, "/orgs/{org}/budgets", moBudgetBody("team-cap", "100")), http.StatusCreated)
	expect(t, b.do(http.MethodPost, "/orgs/{org}/budgets", moBudgetBody("team-cap", "200")), http.StatusCreated)
	expect(t, b.do(http.MethodPost, "/orgs/{org}/budgets", moBudgetBody("only-b", "5")), http.StatusCreated)
	rec := a.do(http.MethodPost, "/orgs/{org}/budgets", moBudgetBody("team-cap", "1"))
	assert.Equal(t, http.StatusConflict, rec.Code, "a second 'team-cap' in A conflicts only within A: %s", rec.Body.String())

	// Reads.
	ga := expect(t, a.do(http.MethodGet, "/orgs/{org}/budgets/team-cap", nil), http.StatusOK)
	gb := expect(t, b.do(http.MethodGet, "/orgs/{org}/budgets/team-cap", nil), http.StatusOK)
	assert.Equal(t, "100", ga["spec"].(map[string]any)["limit"].(map[string]any)["amount"])
	assert.Equal(t, "200", gb["spec"].(map[string]any)["limit"].(map[string]any)["amount"])
	for _, path := range []string{"/orgs/{org}/budgets/only-b", "/orgs/{org}/budgets/only-b/usage"} {
		assert.Equal(t, http.StatusNotFound, a.do(http.MethodGet, path, nil).Code, path)
	}
	// Write and delete across orgs.
	assert.Equal(t, http.StatusNotFound, a.do(http.MethodPut, "/orgs/{org}/budgets/only-b", moBudgetBody("only-b", "9")).Code)
	assert.Equal(t, http.StatusNotFound, a.do(http.MethodDelete, "/orgs/{org}/budgets/only-b", nil).Code)
	still := expect(t, b.do(http.MethodGet, "/orgs/{org}/budgets/only-b", nil), http.StatusOK)
	assert.Equal(t, "5", still["spec"].(map[string]any)["limit"].(map[string]any)["amount"])

	// Lists and totals.
	la := expect(t, a.do(http.MethodGet, "/orgs/{org}/budgets", nil), http.StatusOK)
	lb := expect(t, b.do(http.MethodGet, "/orgs/{org}/budgets?limit=1", nil), http.StatusOK)
	assert.EqualValues(t, 1, la["total"])
	assert.EqualValues(t, 2, lb["total"])
	assert.Len(t, lb["budgets"], 1)

	// The path's org segment is routing only: A's token on B's path is still A's org.
	viaB := a.raw(http.MethodGet, modulePrefix+"/orgs/"+b.handle+"/budgets/only-b", nil)
	assert.Equal(t, http.StatusNotFound, viaB.Code, "A's token with B's handle in the path does not reach B's budget: %s", viaB.Body.String())
	viaB = a.raw(http.MethodGet, modulePrefix+"/orgs/"+b.handle+"/budgets", nil)
	require.Equal(t, http.StatusOK, viaB.Code)
	assert.EqualValues(t, 1, expect(t, viaB, http.StatusOK)["total"])
	viaB = a.raw(http.MethodDelete, modulePrefix+"/orgs/"+b.handle+"/budgets/team-cap", nil)
	assert.Equal(t, http.StatusNoContent, viaB.Code, "it deletes A's own team-cap, the token's org")
	expect(t, b.do(http.MethodGet, "/orgs/{org}/budgets/team-cap", nil), http.StatusOK)

	// Import into A leaves B's budgets alone; import onExisting=update changes only A's.
	csv := "name,displayName,amount,period,action\nteam-cap,Team cap,7,month,allow\nonly-b,Only B in A,8,month,allow\n"
	rec = a.do(http.MethodPost, "/orgs/{org}/budgets/import", csv, withHeader("Content-Type", "text/csv"))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	gb = expect(t, b.do(http.MethodGet, "/orgs/{org}/budgets/only-b", nil), http.StatusOK)
	assert.Equal(t, "5", gb["spec"].(map[string]any)["limit"].(map[string]any)["amount"])
	rec = a.do(http.MethodPost, "/orgs/{org}/budgets/import?onExisting=update", "name,displayName,amount,period,action\nonly-b,Only B in A,9,month,allow\n",
		withHeader("Content-Type", "text/csv"))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	gb = expect(t, b.do(http.MethodGet, "/orgs/{org}/budgets/only-b", nil), http.StatusOK)
	assert.Equal(t, "5", gb["spec"].(map[string]any)["limit"].(map[string]any)["amount"])
	ga = expect(t, a.do(http.MethodGet, "/orgs/{org}/budgets/only-b", nil), http.StatusOK)
	assert.Equal(t, "9", ga["spec"].(map[string]any)["limit"].(map[string]any)["amount"])

	// Permissions are the caller's own: a token with only the read scope cannot write, in
	// either org, and the read scope reads only its org.
	ro := withScopes(scope(gwperm.CostRead))
	assert.Equal(t, http.StatusForbidden, a.do(http.MethodPost, "/orgs/{org}/budgets", moBudgetBody("x", "1"), ro).Code)
	assert.Equal(t, http.StatusForbidden, b.do(http.MethodDelete, "/orgs/{org}/budgets/only-b", nil, ro).Code)
	assert.Equal(t, http.StatusOK, a.do(http.MethodGet, "/orgs/{org}/budgets", nil, ro).Code)

	// Costs and pricing read as the org.
	assert.Equal(t, http.StatusOK, a.do(http.MethodGet, "/orgs/{org}/costs", nil).Code)
}

func TestMultiOrgHTTP_GatewaysCallInAsTheirOwnOrg(t *testing.T) {
	a, b := newINTAPI(t), newINTAPI(t)
	expect(t, a.do(http.MethodPost, "/orgs/{org}/budgets", moBudgetBody("shared", "100")), http.StatusCreated)
	expect(t, b.do(http.MethodPost, "/orgs/{org}/budgets", moBudgetBody("shared", "200")), http.StatusCreated)
	expect(t, b.do(http.MethodPost, "/orgs/{org}/budgets", moBudgetBody("only-b", "300")), http.StatusCreated)

	// GET /budgets answers each gateway with its own org's budgets.
	ra := a.call(http.MethodGet, "/budgets", nil)
	require.Equal(t, http.StatusOK, ra.Code, ra.Body.String())
	assert.Contains(t, ra.Body.String(), `"shared"`)
	assert.NotContains(t, ra.Body.String(), "only-b")
	assert.NotContains(t, ra.Body.String(), `"200"`)
	rb := b.call(http.MethodGet, "/budgets", nil)
	assert.Contains(t, rb.Body.String(), "only-b")

	// A's key on B's gateway id: refused for the pricing and resource pushes.
	for _, suffix := range []string{"/pricing", "/resources"} {
		rec := a.call(http.MethodPost, "/gateways/"+b.gateway.UUID.String()+suffix, moResourcesBody("pushed"))
		assert.Equal(t, http.StatusForbidden, rec.Code, suffix+": "+rec.Body.String())
	}
	_, err := b.budgetByName("pushed")
	assert.Error(t, err, "nothing was created in B")

	// A's gateway pushes "only-b" (a name B holds) and it becomes A's gateway budget.
	rec := a.call(http.MethodPost, "/gateways/"+a.gateway.UUID.String()+"/resources", moResourcesBody("only-b"))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), "synced")
	gb := expect(t, b.do(http.MethodGet, "/orgs/{org}/budgets/only-b", nil), http.StatusOK)
	assert.Equal(t, "300", gb["spec"].(map[string]any)["limit"].(map[string]any)["amount"])
	assert.Equal(t, "controlPlane", gb["status"].(map[string]any)["origin"], "B's stays a control-plane budget")
	ga := expect(t, a.do(http.MethodGet, "/orgs/{org}/budgets/only-b", nil), http.StatusOK)
	assert.Equal(t, "gatewayApi", ga["status"].(map[string]any)["origin"])

	// A complete push from A (nothing listed) removes nothing: which gateway made a budget
	// is not kept, so the budgets a gateway no longer has cannot be told apart.
	rec = a.call(http.MethodPost, "/gateways/"+a.gateway.UUID.String()+"/resources", `{"complete":true,"resources":[],"deleted":[]}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	ga = expect(t, a.do(http.MethodGet, "/orgs/{org}/budgets/only-b", nil), http.StatusOK)
	assert.Equal(t, "gatewayApi", ga["status"].(map[string]any)["origin"])

	// A deletion the gateway reports removes A's gateway budget of that name, and only A's.
	rec = a.call(http.MethodPost, "/gateways/"+a.gateway.UUID.String()+"/resources",
		`{"complete":false,"resources":[],"deleted":[{"dpid":"d1","configuration":{"apiVersion":"ai-control-plane.choreolabs.com/v1",`+
			`"kind":"Budget","metadata":{"name":"only-b"}}}]}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, http.StatusNotFound, a.do(http.MethodGet, "/orgs/{org}/budgets/only-b", nil).Code)
	expect(t, b.do(http.MethodGet, "/orgs/{org}/budgets/only-b", nil), http.StatusOK)
	expect(t, a.do(http.MethodGet, "/orgs/{org}/budgets/shared", nil), http.StatusOK)
}

// budgetByName reads a budget row of the org straight from the database.
func (a *intAPI) budgetByName(name string) (string, error) {
	var id string
	err := a.db.Raw(`SELECT id FROM mod_ai_gateway_budgets WHERE org_id = ? AND name = ?`, a.org, name).Scan(&id).Error
	if err == nil && id == "" {
		return "", fmt.Errorf("budget %s not found", name)
	}
	return id, err
}

// Each org has its own price catalog: what org A's gateway pushes is not what org B reads,
// and B's push of a different price for the same model changes only B's catalog.
func TestMultiOrgHTTP_PriceCatalogIsPerOrganization(t *testing.T) {
	emptyPriceCatalog(t)
	a, b := newINTAPI(t), newINTAPI(t)
	rec := a.call(http.MethodPost, "/gateways/"+a.gateway.UUID.String()+"/pricing", priceFile(3, "1e-06"))
	require.Equal(t, http.StatusNoContent, rec.Code)
	assert.Empty(t, getPrices(t, b, "")["models"], "org B has not been sent a price yet")
	rec = b.call(http.MethodPost, "/gateways/"+b.gateway.UUID.String()+"/pricing", priceFile(3, "9e-05"))
	require.Equal(t, http.StatusNoContent, rec.Code)
	seenByA := pricedModel(t, getPrices(t, a, "?search=model-0001"), "model-0001")
	seenByB := pricedModel(t, getPrices(t, b, "?search=model-0001"), "model-0001")
	assert.Equal(t, "1.00", seenByA["inputPer1M"], "A reads the price A's gateway pushed")
	assert.Equal(t, "90.00", seenByB["inputPer1M"], "B reads the price B's gateway pushed")
}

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

package gwapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/wso2/agent-manager/agent-manager-service/middleware"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwperm"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
)

// stubBudgetController counts the requests that reach a handler, so a test can tell a
// route that was let through from one the registrar refused.
type stubBudgetController struct{ reached *int }

func (s stubBudgetController) serve(w http.ResponseWriter, _ *http.Request) {
	*s.reached++
	w.WriteHeader(http.StatusNoContent)
}

func (s stubBudgetController) CreateBudget(w http.ResponseWriter, r *http.Request) { s.serve(w, r) }

func (s stubBudgetController) ImportBudgets(w http.ResponseWriter, r *http.Request) { s.serve(w, r) }

func (s stubBudgetController) ListBudgets(w http.ResponseWriter, r *http.Request) { s.serve(w, r) }

func (s stubBudgetController) GetBudget(w http.ResponseWriter, r *http.Request) { s.serve(w, r) }

func (s stubBudgetController) GetBudgetUsage(w http.ResponseWriter, r *http.Request) { s.serve(w, r) }

func (s stubBudgetController) UpdateBudget(w http.ResponseWriter, r *http.Request) { s.serve(w, r) }

func (s stubBudgetController) DeleteBudget(w http.ResponseWriter, r *http.Request) { s.serve(w, r) }

// TestBudgetRoutes_RequirePermissions pins which permissions each budget route needs. For
// every permission a route requires, a token holding all the cost and budget permissions
// except that one must be refused; a token holding exactly the required ones must reach
// the handler. The import route needs create and update together, so a token with only
// one of them is refused.
func TestBudgetRoutes_RequirePermissions(t *testing.T) {
	all := []string{gwperm.CostRead, gwperm.BudgetCreate, gwperm.BudgetUpdate, gwperm.BudgetDelete}
	without := func(missing string) []string {
		var rest []string
		for _, p := range all {
			if p != missing {
				rest = append(rest, p)
			}
		}
		return rest
	}

	routes := []struct {
		name   string
		method string
		path   string
		needs  []string
	}{
		{"list", http.MethodGet, "/budgets", []string{gwperm.CostRead}},
		{"create", http.MethodPost, "/budgets", []string{gwperm.BudgetCreate}},
		{"import", http.MethodPost, "/budgets/import", []string{gwperm.BudgetCreate, gwperm.BudgetUpdate}},
		{"get", http.MethodGet, "/budgets/org-monthly", []string{gwperm.CostRead}},
		{"usage", http.MethodGet, "/budgets/org-monthly/usage", []string{gwperm.CostRead}},
		{"update", http.MethodPut, "/budgets/org-monthly", []string{gwperm.BudgetUpdate}},
		{"delete", http.MethodDelete, "/budgets/org-monthly", []string{gwperm.BudgetDelete}},
	}

	reached := 0
	mux := http.NewServeMux()
	RegisterBudgetRoutes(coreRouter{middleware.NewRouteRegistrar(mux, nil, &auditCapture{})}, stubBudgetController{reached: &reached})

	call := func(method, path string, perms []string) *httptest.ResponseRecorder {
		scopes := make([]string, len(perms))
		for i, p := range perms {
			scopes[i] = rbac.Permission(p).Scope()
		}
		req := httptest.NewRequest(method, path, nil)
		req = req.WithContext(jwtassertion.ContextWithTokenClaimsAndScope(req.Context(), &jwtassertion.TokenClaims{
			Sub: "user-a", OuId: gatewayTestOU, OuHandle: "acme", Scope: strings.Join(scopes, " "),
		}))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	for _, rt := range routes {
		t.Run(rt.name+" is refused when a required permission is missing", func(t *testing.T) {
			for _, missing := range rt.needs {
				before := reached
				rec := call(rt.method, rt.path, without(missing))
				assert.Equal(t, http.StatusForbidden, rec.Code, "without %s: %s", missing, rec.Body.String())
				assert.Equal(t, before, reached, "the handler must not run without %s", missing)
			}
		})
		t.Run(rt.name+" is allowed with exactly the required permissions", func(t *testing.T) {
			before := reached
			rec := call(rt.method, rt.path, rt.needs)
			assert.Equal(t, http.StatusNoContent, rec.Code, "body: %s", rec.Body.String())
			assert.Equal(t, before+1, reached, "the handler must run once")
		})
	}
}

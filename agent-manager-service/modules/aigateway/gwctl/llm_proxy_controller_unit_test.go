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

package gwctl

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/middleware"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsvc"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwutil"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

const proxyTestOrg = "ou-acme"

var (
	proxyTestProject  = uuid.MustParse("00000000-0000-0000-0000-000000000003")
	proxyTestProvider = uuid.MustParse("00000000-0000-0000-0000-000000000004")
	proxyTestProxy    = uuid.MustParse("00000000-0000-0000-0000-000000000005")
	// proxyTestGateways are the gateways the harness knows, by handle.
	proxyTestGateways = map[string]uuid.UUID{
		"gw-a": uuid.MustParse("00000000-0000-0000-0000-00000000000a"),
		"gw-b": uuid.MustParse("00000000-0000-0000-0000-00000000000b"),
	}
)

// proxyHarness holds the fakes behind an LLM proxy controller; a test overrides only what it needs.
type proxyHarness struct {
	proxies   *gwrepomocks.LLMProxyRepositoryMock
	providers *gwrepomocks.LLMProviderRepositoryMock
	gateways  *gwrepomocks.GatewayRepositoryMock
	status    *gwrepomocks.DeploymentRepositoryMock
	core      *gwtest.Core
	perms     *gwsvc.Permissions
}

func newProxyHarness() *proxyHarness {
	return &proxyHarness{
		proxies: &gwrepomocks.LLMProxyRepositoryMock{
			GetByIDFunc: func(_, _ string) (*gwmodels.LLMProxy, error) {
				return &gwmodels.LLMProxy{
					UUID: proxyTestProxy, Handle: "px", ProjectUUID: proxyTestProject, ProviderUUID: proxyTestProvider,
				}, nil
			},
			ListByProjectFunc: func(_, _ string, _, _ int) ([]*gwmodels.LLMProxy, error) {
				return []*gwmodels.LLMProxy{{
					UUID: proxyTestProxy, Handle: "px", ProjectUUID: proxyTestProject, ProviderUUID: proxyTestProvider,
				}}, nil
			},
			CountByProjectFunc: func(_, _ string) (int, error) { return 1, nil },
			// A proxy that is already gone: discarding a failed create finds nothing to delete.
			GetByIDCtxFunc: func(context.Context, string, string) (*gwmodels.LLMProxy, error) { return nil, nil },
		},
		providers: &gwrepomocks.LLMProviderRepositoryMock{
			GetByUUIDFunc: func(_ context.Context, _, _ string) (*gwmodels.LLMProvider, error) {
				return &gwmodels.LLMProvider{
					UUID: proxyTestProvider, Artifact: &gwmodels.Artifact{UUID: proxyTestProvider, Handle: "openai"},
					Configuration: gwmodels.LLMProviderConfig{Handle: "openai"},
				}, nil
			},
			GetByHandleFunc: func(_ context.Context, _, _ string) (*gwmodels.LLMProvider, error) {
				return &gwmodels.LLMProvider{
					UUID: proxyTestProvider, Artifact: &gwmodels.Artifact{UUID: proxyTestProvider, Handle: "openai"},
					Configuration: gwmodels.LLMProviderConfig{Handle: "openai"},
				}, nil
			},
		},
		gateways: &gwrepomocks.GatewayRepositoryMock{
			GetByOrganizationIDFunc: func(_ context.Context, _ string) ([]*gwmodels.Gateway, error) { return nil, nil },
			GetByNameAndOrgIDFunc: func(name, ouID string) (*gwmodels.Gateway, error) {
				id, ok := proxyTestGateways[name]
				if !ok {
					return nil, gwerr.ErrGatewayNotFound
				}
				return &gwmodels.Gateway{UUID: id, OUID: ouID, Name: name}, nil
			},
		},
		status: &gwrepomocks.DeploymentRepositoryMock{
			StatusRecordsForFunc: func(_ context.Context, _ string, _ []uuid.UUID) ([]gwmodels.DeploymentStatusRecord, error) {
				return nil, nil
			},
		},
		core: &gwtest.Core{
			GetProjectFunc: func(_ context.Context, _, name string) (*modkit.Project, error) {
				return &modkit.Project{ID: proxyTestProject.String(), Name: name}, nil
			},
		},
		perms: allowAll(),
	}
}

func (h *proxyHarness) controller() LLMController {
	providerService := gwsvc.NewLLMProviderService(nil, h.providers, h.proxies, nil, h.gateways, h.status, nil, nil, nil)
	proxyService := gwsvc.NewLLMProxyService(h.proxies, h.providers)
	deployments := gwsvc.NewLLMProxyDeploymentService(nil, h.status, h.proxies, h.providers, h.gateways, nil, nil, nil, nil)
	return NewLLMController(nil, providerService, proxyService, nil, deployments, nil, h.core, h.perms)
}

func (h *proxyHarness) call(
	t *testing.T, handler func(LLMController, http.ResponseWriter, *http.Request), method, query, body string,
) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, "/llm-proxies/px"+query, strings.NewReader(body))
	req.SetPathValue(gwutil.PathParamProxyId, "px")
	req = req.WithContext(modkit.WithOrgID(middleware.WithResolvedOrg(req.Context(), middleware.ResolvedOrg{OUID: proxyTestOrg}), proxyTestOrg))
	recorder := httptest.NewRecorder()
	handler(h.controller(), recorder, req)
	return recorder
}

func proxyDocument(extraSpec string) string {
	return `{"apiVersion":"ai-control-plane.choreolabs.com/v1","kind":"LlmProxy",` +
		`"metadata":{"name":"px","annotations":{"ai-control-plane.choreolabs.com/project-id":"checkout"}},"spec":{"provider":"openai","version":"v1.0"` + extraSpec + `}}`
}

func TestGetLLMProxyFailures(t *testing.T) {
	get := func(c LLMController, w http.ResponseWriter, r *http.Request) { c.GetLLMProxy(w, r) }
	boom := errors.New("boom")
	tests := []struct {
		name  string
		setup func(*proxyHarness)
		want  int
	}{
		{"project not found", func(h *proxyHarness) {
			h.core.GetProjectFunc = func(context.Context, string, string) (*modkit.Project, error) { return nil, modkit.ErrNotFound }
		}, http.StatusNotFound},
		{"project lookup fails", func(h *proxyHarness) {
			h.core.GetProjectFunc = func(context.Context, string, string) (*modkit.Project, error) { return nil, boom }
		}, http.StatusInternalServerError},
		{"proxy in another project", func(h *proxyHarness) {
			h.proxies.GetByIDFunc = func(_, _ string) (*gwmodels.LLMProxy, error) {
				return &gwmodels.LLMProxy{UUID: proxyTestProxy, Handle: "px", ProjectUUID: uuid.New()}, nil
			}
		}, http.StatusNotFound},
		{"proxy lookup fails", func(h *proxyHarness) {
			h.proxies.GetByIDFunc = func(_, _ string) (*gwmodels.LLMProxy, error) { return nil, boom }
		}, http.StatusInternalServerError},
		{"placement read fails", func(h *proxyHarness) {
			h.gateways.GetByOrganizationIDFunc = func(context.Context, string) ([]*gwmodels.Gateway, error) { return nil, boom }
		}, http.StatusInternalServerError},
		{"provider read fails", func(h *proxyHarness) {
			h.providers.GetByUUIDFunc = func(_ context.Context, _, _ string) (*gwmodels.LLMProvider, error) { return nil, boom }
		}, http.StatusInternalServerError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newProxyHarness()
			tt.setup(h)
			require.Equal(t, tt.want, h.call(t, get, http.MethodGet, "?project=checkout", "").Code)
		})
	}

	t.Run("a deleted provider falls back to its id", func(t *testing.T) {
		h := newProxyHarness()
		h.providers.GetByUUIDFunc = func(_ context.Context, _, _ string) (*gwmodels.LLMProvider, error) { return nil, nil } //nolint:nilnil // the case under test is a lookup that finds nothing without an error
		recorder := h.call(t, get, http.MethodGet, "?project=checkout", "")
		require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
		require.Contains(t, recorder.Body.String(), proxyTestProvider.String())
	})
}

func TestListLLMProxies(t *testing.T) {
	list := func(c LLMController, w http.ResponseWriter, r *http.Request) { c.ListLLMProxies(w, r) }
	boom := errors.New("boom")

	h := newProxyHarness()
	recorder := h.call(t, list, http.MethodGet, "?project=checkout", "")
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.Contains(t, recorder.Body.String(), `"openai"`)

	tests := []struct {
		name  string
		setup func(*proxyHarness)
		want  int
	}{
		{"project not found", func(h *proxyHarness) {
			h.core.GetProjectFunc = func(context.Context, string, string) (*modkit.Project, error) { return nil, modkit.ErrNotFound }
		}, http.StatusNotFound},
		{"list fails", func(h *proxyHarness) {
			h.proxies.ListByProjectFunc = func(_, _ string, _, _ int) ([]*gwmodels.LLMProxy, error) { return nil, boom }
		}, http.StatusInternalServerError},
		{"placement read fails", func(h *proxyHarness) {
			h.gateways.GetByOrganizationIDFunc = func(context.Context, string) ([]*gwmodels.Gateway, error) { return nil, boom }
		}, http.StatusInternalServerError},
		{"provider read fails", func(h *proxyHarness) {
			h.providers.GetByUUIDFunc = func(_ context.Context, _, _ string) (*gwmodels.LLMProvider, error) { return nil, boom }
		}, http.StatusInternalServerError},
		{"a proxy without a handle cannot be rendered", func(h *proxyHarness) {
			h.proxies.ListByProjectFunc = func(_, _ string, _, _ int) ([]*gwmodels.LLMProxy, error) {
				return []*gwmodels.LLMProxy{{UUID: proxyTestProxy, ProjectUUID: proxyTestProject, ProviderUUID: proxyTestProvider}}, nil
			}
		}, http.StatusInternalServerError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newProxyHarness()
			tt.setup(h)
			require.Equal(t, tt.want, h.call(t, list, http.MethodGet, "?project=checkout", "").Code)
		})
	}
}

func TestCreateLLMProxyRefusals(t *testing.T) {
	create := func(c LLMController, w http.ResponseWriter, r *http.Request) { c.CreateLLMProxy(w, r) }
	boom := errors.New("boom")
	tests := []struct {
		name  string
		body  string
		setup func(*proxyHarness)
		want  int
	}{
		{"not JSON", "{", nil, http.StatusBadRequest},
		{"wrong kind", strings.Replace(proxyDocument(""), "LlmProxy", "LlmProvider", 1), nil, http.StatusBadRequest},
		{"gateways without the deploy permission", proxyDocument(`,"gateways":["gw-a"]`), func(h *proxyHarness) {
			h.perms = gwsvc.NewPermissions()
			h.perms.Use(func(context.Context, string) bool { return false })
		}, http.StatusForbidden},
		{"project not found", proxyDocument(""), func(h *proxyHarness) {
			h.core.GetProjectFunc = func(context.Context, string, string) (*modkit.Project, error) { return nil, modkit.ErrNotFound }
		}, http.StatusNotFound},
		{"an unknown gateway handle", proxyDocument(`,"gateways":["no-such-gw"]`), nil, http.StatusBadRequest},
		{"a gateway UUID instead of its handle", proxyDocument(`,"gateways":["` + uuid.NewString() + `"]`), nil, http.StatusBadRequest},
		{"a gateway listed twice", proxyDocument(`,"gateways":["gw-a","gw-a"]`), nil, http.StatusBadRequest},
		{"provider not found", proxyDocument(""), func(h *proxyHarness) {
			h.providers.GetByHandleFunc = func(_ context.Context, _, _ string) (*gwmodels.LLMProvider, error) { return nil, nil } //nolint:nilnil // the case under test is a lookup that finds nothing without an error
		}, http.StatusBadRequest},
		{"provider lookup fails", proxyDocument(""), func(h *proxyHarness) {
			h.providers.GetByHandleFunc = func(_ context.Context, _, _ string) (*gwmodels.LLMProvider, error) { return nil, boom }
		}, http.StatusInternalServerError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newProxyHarness()
			if tt.setup != nil {
				tt.setup(h)
			}
			require.Equal(t, tt.want, h.call(t, create, http.MethodPost, "", tt.body).Code)
		})
	}
}

func TestUpdateLLMProxyRefusals(t *testing.T) {
	update := func(c LLMController, w http.ResponseWriter, r *http.Request) { c.UpdateLLMProxy(w, r) }
	tests := []struct {
		name  string
		query string
		body  string
		setup func(*proxyHarness)
		want  int
	}{
		{"not JSON", "?project=checkout", "{", nil, http.StatusBadRequest},
		{"project differs from the query", "?project=other", proxyDocument(""), nil, http.StatusBadRequest},
		{"project not found", "?project=checkout", proxyDocument(""), func(h *proxyHarness) {
			h.core.GetProjectFunc = func(context.Context, string, string) (*modkit.Project, error) { return nil, modkit.ErrNotFound }
		}, http.StatusNotFound},
		{"proxy not found", "?project=checkout", proxyDocument(""), func(h *proxyHarness) {
			h.proxies.GetByIDFunc = func(_, _ string) (*gwmodels.LLMProxy, error) { return nil, nil } //nolint:nilnil // the case under test is a lookup that finds nothing without an error
		}, http.StatusNotFound},
		{
			"name differs from the proxy", "?project=checkout",
			strings.Replace(proxyDocument(""), `"name":"px"`, `"name":"other"`, 1), nil, http.StatusBadRequest,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newProxyHarness()
			if tt.setup != nil {
				tt.setup(h)
			}
			require.Equal(t, tt.want, h.call(t, update, http.MethodPut, tt.query, tt.body).Code)
		})
	}
}

// userManaged makes the harness's proxy one a user created, so a write is allowed to reach its checks.
func (h *proxyHarness) userManaged() {
	h.proxies.IsAgentOrMonitorProxyFunc = func(context.Context, string, string) (bool, error) { return false, nil }
}

func TestUpdateLLMProxyChecksBeforeWriting(t *testing.T) {
	update := func(c LLMController, w http.ResponseWriter, r *http.Request) { c.UpdateLLMProxy(w, r) }
	boom := errors.New("boom")
	tests := []struct {
		name  string
		body  string
		setup func(*proxyHarness)
		want  int
	}{
		{"an unknown gateway handle", proxyDocument(`,"gateways":["no-such-gw"]`), nil, http.StatusBadRequest},
		{"a gateway UUID instead of its handle", proxyDocument(`,"gateways":["` + uuid.NewString() + `"]`), nil, http.StatusBadRequest},
		{"a gateway listed twice", proxyDocument(`,"gateways":["gw-a","gw-a"]`), nil, http.StatusBadRequest},
		{"provider not found", proxyDocument(""), func(h *proxyHarness) {
			h.providers.GetByHandleFunc = func(_ context.Context, _, _ string) (*gwmodels.LLMProvider, error) { return nil, nil } //nolint:nilnil // the case under test is a lookup that finds nothing without an error
		}, http.StatusBadRequest},
		{"provider lookup fails", proxyDocument(""), func(h *proxyHarness) {
			h.providers.GetByHandleFunc = func(_ context.Context, _, _ string) (*gwmodels.LLMProvider, error) { return nil, boom }
		}, http.StatusInternalServerError},
		{
			"the proxy disappears while the gateways are checked",
			proxyDocument(`,"gateways":["gw-a"]`), func(h *proxyHarness) {
				calls := 0
				h.proxies.GetByIDFunc = func(_, _ string) (*gwmodels.LLMProxy, error) {
					calls++
					if calls > 1 {
						return nil, nil //nolint:nilnil // the case under test is a lookup that finds nothing without an error
					}
					return &gwmodels.LLMProxy{UUID: proxyTestProxy, Handle: "px", ProjectUUID: proxyTestProject}, nil
				}
			}, http.StatusNotFound,
		},
		{"the placement cannot be read", proxyDocument(`,"gateways":["gw-a"]`), func(h *proxyHarness) {
			calls := 0
			h.proxies.GetByIDFunc = func(_, _ string) (*gwmodels.LLMProxy, error) {
				calls++
				if calls > 1 {
					return nil, boom
				}
				return &gwmodels.LLMProxy{UUID: proxyTestProxy, Handle: "px", ProjectUUID: proxyTestProject}, nil
			}
		}, http.StatusInternalServerError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newProxyHarness()
			h.userManaged()
			if tt.setup != nil {
				tt.setup(h)
			}
			require.Equal(t, tt.want, h.call(t, update, http.MethodPut, "?project=checkout", tt.body).Code)
		})
	}
}

// A caller without the deploy permission may echo the stored gateways back, but not change them.
func TestUpdateLLMProxyDeployScopeNeedsAChange(t *testing.T) {
	update := func(c LLMController, w http.ResponseWriter, r *http.Request) { c.UpdateLLMProxy(w, r) }
	h := newProxyHarness()
	h.userManaged()
	h.perms = gwsvc.NewPermissions()
	h.perms.Use(func(context.Context, string) bool { return false })
	h.status.PlacedGatewaysFunc = func(context.Context, string, uuid.UUID) ([]string, error) {
		return []string{"00000000-0000-0000-0000-00000000000a"}, nil
	}

	other := proxyDocument(`,"gateways":["gw-b"]`)
	require.Equal(t, http.StatusForbidden, h.call(t, update, http.MethodPut, "?project=checkout", other).Code)

	h.status.PlacedGatewaysFunc = func(context.Context, string, uuid.UUID) ([]string, error) { return nil, errors.New("boom") }
	require.Equal(t, http.StatusInternalServerError, h.call(t, update, http.MethodPut, "?project=checkout", other).Code)
}

func TestSyncProxyPlacementRefusals(t *testing.T) {
	h := newProxyHarness()
	c := h.controller().(*llmController)
	ctx := modkit.WithOrgID(context.Background(), proxyTestOrg)

	// A list that cannot be applied is a 400, and a create that asked for it is not left behind.
	for _, createdIn := range []string{"", proxyTestProject.String()} {
		// The placement sync's read finds the proxy; a discarded create's later read finds it gone.
		reads, gone := 0, newProxyHarness().proxies.GetByIDCtxFunc
		h.proxies.GetByIDCtxFunc = func(ctx context.Context, id, org string) (*gwmodels.LLMProxy, error) {
			if reads++; reads == 1 {
				return h.proxies.GetByIDFunc(id, org)
			}
			return gone(ctx, id, org)
		}
		w := httptest.NewRecorder()
		warnings, ok := c.syncProxyPlacement(w, ctx, "test", proxyTestOrg, "px", createdIn, []string{"not-a-uuid"})
		require.False(t, ok)
		require.Nil(t, warnings)
		require.Equal(t, http.StatusBadRequest, w.Code)
	}

	// A valid list whose proxy cannot be read is a 500.
	h.proxies.GetByIDFunc = func(_, _ string) (*gwmodels.LLMProxy, error) { return nil, errors.New("boom") }
	h.proxies.GetByIDCtxFunc = func(context.Context, string, string) (*gwmodels.LLMProxy, error) {
		return nil, errors.New("boom")
	}
	w := httptest.NewRecorder()
	_, ok := c.syncProxyPlacement(w, ctx, "test", proxyTestOrg, "px", "", []string{uuid.NewString()})
	require.False(t, ok)
	require.Equal(t, http.StatusInternalServerError, w.Code)
}

func TestDiscardCreatedProxy(t *testing.T) {
	h := newProxyHarness()
	c := h.controller().(*llmController)
	ctx := modkit.WithOrgID(context.Background(), proxyTestOrg)

	require.False(t, c.discardCreatedProxy(ctx, "test", proxyTestOrg, "px", ""), "an update discards nothing")

	require.False(t, c.discardCreatedProxy(ctx, "test", proxyTestOrg, "px", proxyTestProject.String()),
		"a proxy that cannot be deleted is reported as still there")
}

// A proxy that is saved stays a successful create even when reading its placement back fails; failing it would
// make the caller retry into a 409.
func TestCreateLLMProxyKeepsTheCreateWhenReadBackFails(t *testing.T) {
	create := func(c LLMController, w http.ResponseWriter, r *http.Request) { c.CreateLLMProxy(w, r) }
	h := newProxyHarness()
	h.proxies.ExistsFunc = func(_, _ string) (bool, error) { return false, nil }
	h.proxies.CreateFunc = func(context.Context, *gwmodels.LLMProxy, string, string, string, string) error { return nil }
	h.gateways.GetByOrganizationIDFunc = func(context.Context, string) ([]*gwmodels.Gateway, error) {
		return nil, errors.New("boom")
	}

	recorder := h.call(t, create, http.MethodPost, "", proxyDocument(""))
	require.Equal(t, http.StatusCreated, recorder.Code, recorder.Body.String())
	require.Contains(t, recorder.Body.String(), "placement could not be read back")
	require.NotContains(t, recorder.Body.String(), "boom", "the backend error stays out of the response")
}

// Cleaning up a failed create must finish even when the request was cancelled meanwhile.
func TestDiscardCreatedProxyOutlivesTheRequest(t *testing.T) {
	h := newProxyHarness()
	var cleanupErr error
	deleted := false
	h.proxies.GetByIDCtxFunc = func(context.Context, string, string) (*gwmodels.LLMProxy, error) {
		return &gwmodels.LLMProxy{UUID: proxyTestProxy, Handle: "px", ProjectUUID: proxyTestProject}, nil
	}
	h.proxies.DeleteInProjectFunc = func(ctx context.Context, _, _, _ string) error {
		cleanupErr = ctx.Err()
		deleted = true
		return nil
	}
	providerService := gwsvc.NewLLMProviderService(nil, h.providers, h.proxies, nil, h.gateways, h.status, nil, nil, nil)
	proxyService := gwsvc.NewLLMProxyService(h.proxies, h.providers)
	c := NewLLMController(nil, providerService, proxyService, nil, nil, nil, h.core, h.perms).(*llmController)

	ctx, cancel := context.WithCancel(modkit.WithOrgID(context.Background(), proxyTestOrg))
	cancel()
	require.True(t, c.discardCreatedProxy(ctx, "test", proxyTestOrg, "px", proxyTestProject.String()))
	require.True(t, deleted)
	require.NoError(t, cleanupErr, "the delete ran under a context that the request's cancel did not reach")
}

// allowAll is a permission checker that holds every permission, for tests that exercise the handler past its checks.
func allowAll() *gwsvc.Permissions {
	perms := gwsvc.NewPermissions()
	perms.Use(func(context.Context, string) bool { return true })
	return perms
}

// Nothing may follow the budget in a request body.
func TestDecodeBudgetKind_RefusesContentAfterTheBudget(t *testing.T) {
	body := `{"apiVersion":"ai-control-plane.choreolabs.com/v1","kind":"Budget","metadata":{"name":"team-cap"},` +
		`"spec":{"displayName":"Team cap","limit":{"amount":"100","period":"month","action":"allow"}}}`
	decode := func(body string) (bool, int) {
		w := httptest.NewRecorder()
		_, ok := decodeBudgetKind(w, httptest.NewRequest(http.MethodPost, "/budgets", strings.NewReader(body)))
		return ok, w.Code
	}

	ok, _ := decode(body + "\n")
	require.True(t, ok)
	for _, trailing := range []string{" junk", " {}", "}"} {
		ok, code := decode(body + trailing)
		assert.False(t, ok, trailing)
		assert.Equal(t, http.StatusBadRequest, code, trailing)
	}
}

// emptyCatalog is a price catalog with nothing in it.
type emptyCatalog struct{ gwsvc.PricingService }

func (emptyCatalog) Catalog(context.Context, string, gwsvc.PricingQuery) (*apiv1.ModelPriceList, error) {
	return &apiv1.ModelPriceList{}, nil
}

// The query limits count characters, not bytes.
func TestGetPricing_CountsTheCharactersOfTheQuery(t *testing.T) {
	get := func(provider string) int {
		w := httptest.NewRecorder()
		target := "/pricing?provider=" + url.QueryEscape(provider)
		NewPricingController(emptyCatalog{}).GetPricing(w, httptest.NewRequest(http.MethodGet, target, nil))
		return w.Code
	}

	assert.Equal(t, http.StatusOK, get(strings.Repeat("é", pricingMaxProvider)))
	assert.Equal(t, http.StatusBadRequest, get(strings.Repeat("é", pricingMaxProvider+1)))
}

// stubBudgets answers each budget call with what its test sets.
type stubBudgets struct {
	gwsvc.BudgetService
	err      error
	imported *apiv1.BudgetImportResult
	gotName  string
	gotQuery []string
}

func (s *stubBudgets) Import(_ context.Context, _, _ string, file io.Reader, dryRun bool, onExisting string) (*apiv1.BudgetImportResult, error) {
	body, _ := io.ReadAll(file)
	s.gotQuery = []string{string(body), map[bool]string{true: "dry", false: "apply"}[dryRun], onExisting}
	return s.imported, s.err
}

func (s *stubBudgets) Get(_ context.Context, _, name string) (*apiv1.Budget, error) {
	s.gotName = name
	if s.err != nil {
		return nil, s.err
	}
	return &apiv1.Budget{Kind: "Budget", Metadata: apiv1.BudgetMetadata{Name: name}}, nil
}

func (s *stubBudgets) Usage(_ context.Context, _, name string, _, _ int32) (*apiv1.BudgetUsageListResponse, error) {
	s.gotName = name
	if s.err != nil {
		return nil, s.err
	}
	return &apiv1.BudgetUsageListResponse{}, nil
}

func (s *stubBudgets) Update(_ context.Context, _, _ string, kind apiv1.Budget) (*apiv1.Budget, error) {
	if s.err != nil {
		return nil, s.err
	}
	return &kind, nil
}

func (s *stubBudgets) Delete(_ context.Context, _, name string) error {
	s.gotName = name
	return s.err
}

// stubCosts answers a cost report with what its test sets.
type stubCosts struct {
	gwsvc.CostService
	err error
}

func (s *stubCosts) Costs(_ context.Context, _, orgName, groupBy string, _ []string) (*apiv1.CostReport, error) {
	if s.err != nil {
		return nil, s.err
	}
	return &apiv1.CostReport{CostByGroup: []apiv1.CostByGroup{{Id: *apiv1.NewNullableString(apiv1.PtrString(orgName + "/" + groupBy))}}}, nil
}

func budgetRequest(method, target string, body io.Reader) *http.Request {
	r := httptest.NewRequest(method, target, body)
	r.SetPathValue(PathParamBudgetName, "org-daily")
	return r.WithContext(modkit.WithOrgID(r.Context(), "ou-1"))
}

func errorCode(t *testing.T, w *httptest.ResponseRecorder) (string, map[string]any) {
	t.Helper()
	var body struct {
		Code           string         `json:"code"`
		AdditionalData map[string]any `json:"additionalData"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body), w.Body.String())
	return body.Code, body.AdditionalData
}

func TestBudgetController_GetsUsesAndDeletesByName(t *testing.T) {
	s := &stubBudgets{}
	c := NewBudgetController(s)

	w := httptest.NewRecorder()
	c.GetBudget(w, budgetRequest(http.MethodGet, "/budgets/org-daily", nil))
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "org-daily", s.gotName)

	w = httptest.NewRecorder()
	c.GetBudgetUsage(w, budgetRequest(http.MethodGet, "/budgets/org-daily/usage?limit=5&offset=10", nil))
	assert.Equal(t, http.StatusOK, w.Code)

	w = httptest.NewRecorder()
	c.GetBudgetUsage(w, budgetRequest(http.MethodGet, "/budgets/org-daily/usage?offset=x", nil))
	assert.Equal(t, http.StatusBadRequest, w.Code, "a bad offset is refused")

	w = httptest.NewRecorder()
	c.DeleteBudget(w, budgetRequest(http.MethodDelete, "/budgets/org-daily", nil))
	assert.Equal(t, http.StatusNoContent, w.Code)
}

func TestBudgetController_ErrorsMapToTheirStatus(t *testing.T) {
	cases := []struct {
		name   string
		err    error
		status int
		code   string
		field  string
	}{
		{"not found", &gwsvc.BudgetError{Code: gwerr.ErrCodeBudgetNotFound, Message: "no budget"}, http.StatusNotFound, gwerr.ErrCodeBudgetNotFound, ""},
		{"name taken", &gwsvc.BudgetError{Code: gwerr.ErrCodeBudgetAlreadyExists, Message: "taken"}, http.StatusConflict, gwerr.ErrCodeBudgetAlreadyExists, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := NewBudgetController(&stubBudgets{err: tc.err})
			w := httptest.NewRecorder()
			c.DeleteBudget(w, budgetRequest(http.MethodDelete, "/budgets/org-daily", nil))
			assert.Equal(t, tc.status, w.Code)
			code, extra := errorCode(t, w)
			assert.Equal(t, tc.code, code)
			if tc.field != "" {
				assert.Equal(t, tc.field, extra["field"], "the form shows the message beside the field")
			}
			assert.NotContains(t, w.Body.String(), "database unavailable", "internal errors are not shown")
		})
	}

	w := httptest.NewRecorder()
	update := budgetRequest(http.MethodPut, "/budgets/org-daily", strings.NewReader(budgetKindYAML))
	update.Header.Set("Content-Type", "application/yaml")
	NewBudgetController(&stubBudgets{err: &gwsvc.BudgetError{Code: gwerr.ErrCodeBudgetAlreadyExists, Message: "taken"}}).
		UpdateBudget(w, update)
	assert.Equal(t, http.StatusConflict, w.Code)
}

func TestBudgetController_ImportTakesACSVFile(t *testing.T) {
	csv := "name,amount\norg-daily,15.00\n"
	post := func(c BudgetController, query, contentType string) *httptest.ResponseRecorder {
		r := budgetRequest(http.MethodPost, "/budgets/import"+query, strings.NewReader(csv))
		r.Header.Set("Content-Type", contentType)
		w := httptest.NewRecorder()
		c.ImportBudgets(w, r)
		return w
	}

	s := &stubBudgets{imported: &apiv1.BudgetImportResult{Summary: apiv1.BudgetImportSummary{Valid: 1, Created: 1}}}
	w := post(NewBudgetController(s), "?dryRun=true&onExisting=update", "text/csv; charset=utf-8")
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, []string{csv, "dry", "update"}, s.gotQuery)

	w = post(NewBudgetController(&stubBudgets{imported: &apiv1.BudgetImportResult{Summary: apiv1.BudgetImportSummary{Error: 1}}}), "", "text/csv")
	assert.Equal(t, http.StatusBadRequest, w.Code, "a file with a failed row is refused, with the same result")

	w = post(NewBudgetController(&stubBudgets{}), "", "application/json")
	assert.Equal(t, http.StatusBadRequest, w.Code)
	code, _ := errorCode(t, w)
	assert.Equal(t, gwerr.ErrCodeInvalidCSV, code)

	w = post(NewBudgetController(&stubBudgets{}), "?dryRun=maybe", "text/csv")
	assert.Equal(t, http.StatusBadRequest, w.Code)

	w = post(NewBudgetController(&stubBudgets{err: &gwsvc.BudgetError{Code: gwerr.ErrCodeInvalidCSV, Message: "no header"}}), "", "text/csv")
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestCostController_ReportsByTheOrganizationsHandle(t *testing.T) {
	core := &gwtest.Core{GetOrgFunc: func(_ context.Context, id string) (modkit.Org, error) {
		return modkit.Org{ID: id, Handle: "acme"}, nil
	}}
	get := func(c CostController) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		c.GetCosts(w, budgetRequest(http.MethodGet, "/costs?groupBy=organization", nil))
		return w
	}

	w := get(NewCostController(&stubCosts{}, core))
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "acme/organization")

	w = get(NewCostController(&stubCosts{err: &gwsvc.BudgetError{Code: httpx.ErrCodeValidation, Message: "unknown groupBy", Field: "groupBy"}}, core))
	assert.Equal(t, http.StatusBadRequest, w.Code)

	failing := &gwtest.Core{GetOrgFunc: func(context.Context, string) (modkit.Org, error) {
		return modkit.Org{}, errors.New("core unavailable")
	}}
	w = get(NewCostController(&stubCosts{}, failing))
	assert.Equal(t, http.StatusInternalServerError, w.Code)
}

// kindCapturingBudgets records the Budget kind a create or update hands the service.
type kindCapturingBudgets struct {
	gwsvc.BudgetService
	got *apiv1.Budget
}

func (k *kindCapturingBudgets) Create(_ context.Context, _, _ string, kind apiv1.Budget) (*apiv1.Budget, error) {
	k.got = &kind
	return &kind, nil
}

func (k *kindCapturingBudgets) Update(_ context.Context, _, _ string, kind apiv1.Budget) (*apiv1.Budget, error) {
	k.got = &kind
	return &kind, nil
}

const budgetKindYAML = `apiVersion: ai-control-plane.choreolabs.com/v1
kind: Budget
metadata:
  name: api-platform-agents
spec:
  limit:
    amount: "100.00"
    period: month
    action: block
    splitBy:
      type: agent
status:
  createdAt: "2026-06-01T00:00:00Z"
  updatedAt: "2026-06-01T00:00:00Z"
`

func TestBudgetController_TakesTheKindAsYAMLOrJSON(t *testing.T) {
	json := `{"apiVersion":"ai-control-plane.choreolabs.com/v1","kind":"Budget","metadata":{"name":"api-platform-agents"},` +
		`"spec":{"limit":{"amount":"100.00","period":"month","action":"block"}}}`
	for _, tc := range []struct{ name, contentType, body string }{
		{"yaml", "application/yaml", budgetKindYAML},
		{"json", "application/json", json},
	} {
		t.Run(tc.name, func(t *testing.T) {
			budgets := &kindCapturingBudgets{}
			c := NewBudgetController(budgets)
			req := httptest.NewRequest(http.MethodPost, "/budgets", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", tc.contentType)
			w := httptest.NewRecorder()
			c.CreateBudget(w, req)
			require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
			require.NotNil(t, budgets.got)
			assert.Equal(t, "api-platform-agents", budgets.got.Metadata.Name)
			assert.Equal(t, "100.00", budgets.got.Spec.Limit.Amount)
			assert.Nil(t, budgets.got.Status, "status is the server's; a client's is ignored")
		})
	}
}

func TestBudgetController_RefusesUnknownFields(t *testing.T) {
	budgets := &kindCapturingBudgets{}
	c := NewBudgetController(budgets)
	req := httptest.NewRequest(http.MethodPut, "/budgets/x", strings.NewReader(budgetKindYAML+"extra: 1\n"))
	req.Header.Set("Content-Type", "application/yaml")
	w := httptest.NewRecorder()
	c.UpdateBudget(w, req)
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Nil(t, budgets.got)
}

// errorBody is the error a refusal answered: its message is generic and there is no reason; the
// code says what kind of refusal it is.
func errorBody(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var body map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body), w.Body.String())
	assert.NotContains(t, body, "reason", "a refusal carries a generic message and no reason")
	return body
}

func TestBudgetController_RefusalsAreGeneric(t *testing.T) {
	c := NewBudgetController(&kindCapturingBudgets{})
	post := func(contentType, query, body string, h func(http.ResponseWriter, *http.Request)) map[string]any {
		req := httptest.NewRequest(http.MethodPost, "/budgets"+query, strings.NewReader(body))
		req.Header.Set("Content-Type", contentType)
		w := httptest.NewRecorder()
		h(w, req)
		require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
		return errorBody(t, w)
	}
	assert.Equal(t, "Budget is invalid", post("application/yaml", "", ": : not yaml", c.CreateBudget)["message"])
	assert.Equal(t, "Budget is invalid", post("application/json", "", `{"unknown": 1}`, c.CreateBudget)["message"])
	assert.Equal(t, "CSV file is invalid", post("application/json", "", "name\nx", c.ImportBudgets)["message"])
	assert.Equal(t, "Query is invalid", post("text/csv", "?dryRun=maybe", "name\nx", c.ImportBudgets)["message"])

	for _, q := range []string{"limit=ten", "limit=0", "offset=-1"} {
		w := httptest.NewRecorder()
		c.ListBudgets(w, httptest.NewRequest(http.MethodGet, "/budgets?"+q, nil))
		require.Equal(t, http.StatusBadRequest, w.Code, q)
		assert.Equal(t, "Query is invalid", errorBody(t, w)["message"], q)
	}
}

func TestBudgetController_RefusesALimitBelowOne(t *testing.T) {
	c := NewBudgetController(&kindCapturingBudgets{})
	eleven := "label=a&label=b&label=c&label=d&label=e&label=f&label=g&label=h&label=i&label=j&label=k"
	for _, q := range []string{"limit=0", "limit=-1", "offset=-1", eleven} {
		w := httptest.NewRecorder()
		c.ListBudgets(w, httptest.NewRequest(http.MethodGet, "/budgets?"+q, nil))
		assert.Equal(t, http.StatusBadRequest, w.Code, q)
	}
}

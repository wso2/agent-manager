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
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

const (
	testIssuer      = "https://idp.example.com/tenant"
	testOrg         = "org-1"
	testClaimSecret = "Ledger.SuperSecret"
)

func claim(name string, values ...string) gwmodels.MCPToolClaim {
	return gwmodels.MCPToolClaim{Claim: name, Values: values}
}

func TestValidateIssuerAudience(t *testing.T) {
	str := func(s string) *string { return &s }
	tests := []struct {
		name string
		in   *string
		want string
		bad  bool
	}{
		{name: "nil means the default", in: nil},
		{name: "url", in: str(" https://gw.example.com/ledger/mcp "), want: "https://gw.example.com/ledger/mcp"},
		{name: "urn", in: str("api://ledger"), want: "api://ledger"},
		{name: "empty", in: str("  "), bad: true},
		{name: "relative", in: str("ledger/mcp"), bad: true},
		{name: "space inside", in: str("https://gw.example.com/a b"), bad: true},
		{name: "control char", in: str("https://gw.example.com/\x00"), bad: true},
		{name: "too long", in: str("https://gw.example.com/" + strings.Repeat("a", 512)), bad: true},
		{name: "exactly the limit", in: str("https://x.io/" + strings.Repeat("a", 512-13)), want: "https://x.io/" + strings.Repeat("a", 512-13)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, set, err := validateIssuerAudience(tc.in)
			if tc.bad {
				require.ErrorIs(t, err, httpx.ErrInvalidInput)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.in != nil, set)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestValidateToolRules(t *testing.T) {
	known := map[string]struct{}{"get_balance": {}, "transfer": {}}
	many := func(n int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = "v" + strings.Repeat("x", i)
		}
		return out
	}
	tests := []struct {
		name  string
		tools []gwmodels.MCPToolRuleInput
		known map[string]struct{}
		bad   string
	}{
		{name: "valid", tools: []gwmodels.MCPToolRuleInput{{Name: "get_balance", Claims: []gwmodels.MCPToolClaim{claim("roles", "Ledger.Read")}}}, known: known},
		{name: "no known tools accepts any name", tools: []gwmodels.MCPToolRuleInput{{Name: "anything", Claims: []gwmodels.MCPToolClaim{claim("roles", "a")}}}},
		{name: "unknown tool when known", tools: []gwmodels.MCPToolRuleInput{{Name: "drop_db", Claims: []gwmodels.MCPToolClaim{claim("roles", "a")}}}, known: known, bad: "discovered tools"},
		{name: "empty tool name", tools: []gwmodels.MCPToolRuleInput{{Name: " ", Claims: []gwmodels.MCPToolClaim{claim("roles", "a")}}}, bad: "tool names"},
		{name: "tool twice", tools: []gwmodels.MCPToolRuleInput{{Name: "a", Claims: []gwmodels.MCPToolClaim{claim("r", "a")}}, {Name: "a", Claims: []gwmodels.MCPToolClaim{claim("r", "a")}}}, bad: "twice"},
		{name: "reserved claim iss", tools: []gwmodels.MCPToolRuleInput{{Name: "a", Claims: []gwmodels.MCPToolClaim{claim("iss", "x")}}}, bad: "cannot be used"},
		{name: "reserved claim aud", tools: []gwmodels.MCPToolRuleInput{{Name: "a", Claims: []gwmodels.MCPToolClaim{claim("aud", "x")}}}, bad: "cannot be used"},
		{name: "reserved claim jti", tools: []gwmodels.MCPToolRuleInput{{Name: "a", Claims: []gwmodels.MCPToolClaim{claim(" jti ", "x")}}}, bad: "cannot be used"},
		{name: "empty claim name", tools: []gwmodels.MCPToolRuleInput{{Name: "a", Claims: []gwmodels.MCPToolClaim{claim("", "x")}}}, bad: "claim name"},
		{name: "duplicate claim", tools: []gwmodels.MCPToolRuleInput{{Name: "a", Claims: []gwmodels.MCPToolClaim{claim("r", "x"), claim("r", "y")}}}, bad: "twice"},
		{name: "no values", tools: []gwmodels.MCPToolRuleInput{{Name: "a", Claims: []gwmodels.MCPToolClaim{claim("r")}}}, bad: "values"},
		{name: "21 values", tools: []gwmodels.MCPToolRuleInput{{Name: "a", Claims: []gwmodels.MCPToolClaim{claim("r", many(21)...)}}}, bad: "values"},
		{name: "20 values", tools: []gwmodels.MCPToolRuleInput{{Name: "a", Claims: []gwmodels.MCPToolClaim{claim("r", many(20)...)}}}},
		{name: "blank value", tools: []gwmodels.MCPToolRuleInput{{Name: "a", Claims: []gwmodels.MCPToolClaim{claim("r", "  ")}}}, bad: "value"},
		{name: "value too long", tools: []gwmodels.MCPToolRuleInput{{Name: "a", Claims: []gwmodels.MCPToolClaim{claim("r", strings.Repeat("a", 257))}}}, bad: "value"},
		{name: "control char in value", tools: []gwmodels.MCPToolRuleInput{{Name: "a", Claims: []gwmodels.MCPToolClaim{claim("r", "a\nb")}}}, bad: "value"},
		{name: "format char in value", tools: []gwmodels.MCPToolRuleInput{{Name: "a", Claims: []gwmodels.MCPToolClaim{claim("r", "a\u202eb")}}}, bad: "value"},
		{name: "zero width in value", tools: []gwmodels.MCPToolRuleInput{{Name: "a", Claims: []gwmodels.MCPToolClaim{claim("r", "a\u200bb")}}}, bad: "value"},
		{name: "501 tools even when the tools are unknown", tools: func() []gwmodels.MCPToolRuleInput {
			out := make([]gwmodels.MCPToolRuleInput, 501)
			for i := range out {
				out[i] = gwmodels.MCPToolRuleInput{Name: fmt.Sprintf("t%d", i), Claims: []gwmodels.MCPToolClaim{claim("r", "v")}}
			}
			return out
		}(), bad: "at most 500"},
		{name: "11 claims", tools: []gwmodels.MCPToolRuleInput{{Name: "a", Claims: func() []gwmodels.MCPToolClaim {
			c := make([]gwmodels.MCPToolClaim, 11)
			for i := range c {
				c[i] = claim("c"+strings.Repeat("x", i), "v")
			}
			return c
		}()}}, bad: "more than"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := validateToolRules(tc.tools, tc.known)
			if tc.bad == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, httpx.ErrInvalidInput)
			assert.Contains(t, err.Error(), tc.bad)
		})
	}
}

func TestValidateToolRulesNormalizes(t *testing.T) {
	rules, err := validateToolRules([]gwmodels.MCPToolRuleInput{
		{Name: "zeta", Claims: []gwmodels.MCPToolClaim{claim(" roles ", " A ", "A", "B")}},
		{Name: "open", Claims: nil},
		{Name: "alpha", Claims: []gwmodels.MCPToolClaim{claim("tid", "t1")}},
	}, nil)
	require.NoError(t, err)
	require.Len(t, rules, 2, "a tool with no claims stores no row")
	assert.Equal(t, "alpha", rules[0].ToolName, "rules are sorted by tool")
	assert.JSONEq(t, `[{"claim":"roles","values":["A","B"]}]`, rules[1].Claims, "values are trimmed and de-duplicated")
}

func TestRuleViewsAccess(t *testing.T) {
	rules := []gwmodels.MCPProxyToolRule{
		{ToolName: "transfer", Claims: `[{"claim":"roles","values":["Pay"]}]`},
		{ToolName: "broken", Claims: `not json`},
		{ToolName: "empty", Claims: `[]`},
	}
	views, access := ruleViews(rules, []string{"transfer", "get_balance", "broken"})
	require.Len(t, views, 1)
	assert.Equal(t, []gwmodels.MCPToolAccess{
		{Name: "broken"}, {Name: "get_balance"}, {Name: "transfer", Restricted: true},
	}, access, "an unreadable rule never shows as a restriction; tools without a rule are open")

	_, access = ruleViews(rules[:1], nil)
	assert.Equal(t, []gwmodels.MCPToolAccess{{Name: "transfer", Restricted: true}}, access, "unknown server tools: only ruled tools are listed")
}

func TestEffectiveAudiences(t *testing.T) {
	defaults := []gwmodels.MCPEnvironmentAudience{{Environment: "default", Audience: "https://gw/ledger"}, {Environment: "stage"}}
	assert.Equal(t, []gwmodels.MCPEnvironmentAudience{{Environment: "default", Audience: "https://gw/ledger"}}, effectiveAudiences(defaults, nil))
	override := "api://ledger"
	assert.Equal(t, []gwmodels.MCPEnvironmentAudience{
		{Environment: "default", Audience: override}, {Environment: "stage", Audience: override},
	}, effectiveAudiences(defaults, &override))
}

type fakeProxies struct {
	redeployed int
	// onRedeploy runs when the proxy is re-emitted; its error is returned.
	onRedeploy func() error
	// identifierErr is returned by MCPResourceServerIdentifier when set.
	identifierErr error
	// readOnly is returned by RequireIssuersEditable when set: the proxy is a gateway's import.
	readOnly error
}

func (f *fakeProxies) RedeployMCPProxy(context.Context, *gwmodels.MCPProxy, string) error {
	f.redeployed++
	if f.onRedeploy != nil {
		return f.onRedeploy()
	}
	return nil
}

func (f *fakeProxies) MCPResourceServerIdentifier(context.Context, string, uuid.UUID, *gwmodels.MCPProxy) (string, error) {
	if f.identifierErr != nil {
		return "", f.identifierErr
	}
	return "https://gw.example.com/ledger/mcp", nil
}

func (f *fakeProxies) RequireIssuersEditable(context.Context, string, *gwmodels.MCPProxy) error {
	return f.readOnly
}

type issuerFixture struct {
	svc     *mcpProxyIssuerService
	repo    *gwrepomocks.MCPProxyIssuerRepositoryMock
	proxies *fakeProxies
	proxy   *gwmodels.MCPProxy
	logs    *bytes.Buffer
	agents  map[string]modkit.Agent
	stored  []gwmodels.MCPProxyIssuer
	locked  int // WithProxyLock calls
	// beforeLock runs as the lock is taken.
	beforeLock func()
}

func newIssuerFixture(t *testing.T, providers ...modkit.TrustedIssuer) *issuerFixture {
	t.Helper()
	f := &issuerFixture{proxies: &fakeProxies{}, logs: &bytes.Buffer{}, agents: map[string]modkit.Agent{}}
	f.proxy = &gwmodels.MCPProxy{UUID: uuid.New(), Artifact: &gwmodels.Artifact{}}
	f.repo = &gwrepomocks.MCPProxyIssuerRepositoryMock{
		WithProxyLockFunc: func(ctx context.Context, _ string, _ uuid.UUID, fn func(context.Context) error) error {
			f.locked++
			if f.beforeLock != nil {
				f.beforeLock() // a concurrent write that commits before the lock is taken
			}
			return fn(ctx)
		},
		ListByProxyFunc: func(context.Context, string, uuid.UUID) ([]gwmodels.MCPProxyIssuer, error) {
			return f.stored, nil
		},
		GetFunc: func(_ context.Context, _ string, _, id uuid.UUID) (*gwmodels.MCPProxyIssuer, error) {
			for i := range f.stored {
				if f.stored[i].UUID == id {
					// A copy, as a database read is: a later write to the stored row must not change what was read.
					cp := f.stored[i]
					cp.Rules = slices.Clone(f.stored[i].Rules)
					return &cp, nil
				}
			}
			return nil, gorm.ErrRecordNotFound
		},
		IssuerConfiguredFunc: func(_ context.Context, _ string, _ uuid.UUID, issuer string) (bool, error) {
			for _, s := range f.stored {
				if s.Issuer == issuer {
					return true, nil
				}
			}
			return false, nil
		},
		CreateFunc: func(_ context.Context, issuer *gwmodels.MCPProxyIssuer) error {
			issuer.UUID = uuid.New()
			f.stored = append(f.stored, *issuer)
			return nil
		},
		ReplaceFunc: func(_ context.Context, issuer *gwmodels.MCPProxyIssuer) error {
			for i := range f.stored {
				if f.stored[i].UUID == issuer.UUID {
					f.stored[i].Audience, f.stored[i].Rules = issuer.Audience, issuer.Rules
				}
			}
			return nil
		},
		DeleteFunc: func(_ context.Context, _ string, _, id uuid.UUID) error {
			for i := range f.stored {
				if f.stored[i].UUID == id {
					f.stored = append(f.stored[:i], f.stored[i+1:]...)
					return nil
				}
			}
			return gorm.ErrRecordNotFound
		},
		ConnectedAgentIDsFunc: func(context.Context, string, uuid.UUID) ([]string, error) {
			ids := make([]string, 0, len(f.agents))
			for id := range f.agents {
				ids = append(ids, id)
			}
			return ids, nil
		},
	}
	core := &gwtest.Core{
		TrustedIssuers: providers,
		ListEnvironmentsFunc: func(context.Context, string) ([]*modkit.Environment, error) {
			return []*modkit.Environment{{ID: uuid.NewString(), Name: "default"}}, nil
		},
		GetAgentByIDFunc: func(_ context.Context, _, id string) (modkit.Agent, error) {
			a, ok := f.agents[id]
			if !ok {
				return modkit.Agent{}, modkit.ErrNotFound
			}
			return a, nil
		},
	}
	proxyRepo := &gwrepomocks.MCPProxyRepositoryMock{
		GetByHandleFunc: func(_ context.Context, handle, _ string) (*gwmodels.MCPProxy, error) {
			if handle != "ledger" {
				return nil, gorm.ErrRecordNotFound
			}
			return f.proxy, nil
		},
	}
	f.svc = &mcpProxyIssuerService{
		repo: f.repo, proxyRepo: proxyRepo, core: core, proxies: f.proxies,
		logger: slog.New(slog.NewTextHandler(f.logs, nil)),
	}
	return f
}

func trustedFixture(t *testing.T) *issuerFixture {
	return newIssuerFixture(t, modkit.TrustedIssuer{Name: "corp", Issuer: testIssuer},
		modkit.TrustedIssuer{Name: "thunder", Issuer: "https://thunder.example.com", Platform: true})
}

func TestIssuerCreateRefusals(t *testing.T) {
	ctx := context.Background()
	f := trustedFixture(t)

	_, err := f.svc.Create(ctx, testOrg, "ledger", gwmodels.MCPProxyIssuerInput{Issuer: " "})
	require.ErrorIs(t, err, httpx.ErrInvalidInput)

	_, err = f.svc.Create(ctx, testOrg, "ledger", gwmodels.MCPProxyIssuerInput{Issuer: "https://untrusted.example.com"})
	require.ErrorIs(t, err, httpx.ErrInvalidInput)
	assert.NotContains(t, err.Error(), "untrusted.example.com", "the refusal does not echo the issuer")

	_, err = f.svc.Create(ctx, testOrg, "ledger", gwmodels.MCPProxyIssuerInput{Issuer: "https://thunder.example.com"})
	require.ErrorIs(t, err, httpx.ErrInvalidInput, "the platform issuer is configured through scopes")

	_, err = f.svc.Create(ctx, testOrg, "ghost", gwmodels.MCPProxyIssuerInput{Issuer: testIssuer})
	require.ErrorIs(t, err, gwerr.ErrMCPProxyNotFound)

	// A proxy published from a project's agent is read and delete only.
	f.proxy.Configuration.Source = &gwmodels.MCPProxySource{ComponentName: "agent", EndpointName: "mcp"}
	_, err = f.svc.Create(ctx, testOrg, "ledger", gwmodels.MCPProxyIssuerInput{Issuer: testIssuer})
	require.ErrorIs(t, err, gwerr.ErrMCPProxyProjectOwned)
	f.proxy.Configuration.Source = nil

	// So is a project proxy a gateway created: the gateway owns its settings.
	f.proxies.readOnly = gwerr.ErrMCPProxyProjectOwned
	_, err = f.svc.Create(ctx, testOrg, "ledger", gwmodels.MCPProxyIssuerInput{Issuer: testIssuer})
	require.ErrorIs(t, err, gwerr.ErrMCPProxyProjectOwned)
	f.proxies.readOnly = nil

	_, err = f.svc.Create(ctx, testOrg, "ledger", gwmodels.MCPProxyIssuerInput{Issuer: "https://idp.example.com/" + strings.Repeat("a", 512)})
	require.ErrorIs(t, err, httpx.ErrInvalidInput, "an issuer longer than its column is refused")

	bad := "relative"
	_, err = f.svc.Create(ctx, testOrg, "ledger", gwmodels.MCPProxyIssuerInput{Issuer: testIssuer, Audience: &bad})
	require.ErrorIs(t, err, httpx.ErrInvalidInput)
	assert.Zero(t, f.proxies.redeployed, "a refused write does not redeploy")
}

func TestIssuerCreateTwiceConflicts(t *testing.T) {
	ctx := context.Background()
	f := trustedFixture(t)
	in := gwmodels.MCPProxyIssuerInput{Issuer: testIssuer, Tools: []gwmodels.MCPToolRuleInput{{Name: "transfer", Claims: []gwmodels.MCPToolClaim{claim("roles", testClaimSecret)}}}}

	view, err := f.svc.Create(ctx, testOrg, "ledger", in)
	require.NoError(t, err)
	assert.True(t, view.Trusted)
	assert.Equal(t, 1, f.proxies.redeployed)
	require.Len(t, view.EffectiveAudiences, 1)
	assert.Equal(t, "https://gw.example.com/ledger/mcp", view.EffectiveAudiences[0].Audience, "the default audience is the proxy's public URL")

	_, err = f.svc.Create(ctx, testOrg, "ledger", in)
	require.ErrorIs(t, err, httpx.ErrConflict)
	assert.Equal(t, 1, f.proxies.redeployed)

	// A concurrent create that loses the unique-key race is a conflict too.
	f.repo.IssuerConfiguredFunc = func(context.Context, string, uuid.UUID, string) (bool, error) { return false, nil }
	f.repo.CreateFunc = func(context.Context, *gwmodels.MCPProxyIssuer) error { return gorm.ErrDuplicatedKey }
	_, err = f.svc.Create(ctx, testOrg, "ledger", in)
	require.ErrorIs(t, err, httpx.ErrConflict)
}

func TestIssuerUpdateAndGetNotFound(t *testing.T) {
	ctx := context.Background()
	f := trustedFixture(t)
	_, err := f.svc.Get(ctx, testOrg, "ledger", "not-a-uuid")
	require.ErrorIs(t, err, gwerr.ErrMCPProxyIssuerNotFound)
	_, err = f.svc.Update(ctx, testOrg, "ledger", uuid.NewString(), gwmodels.MCPProxyIssuerInput{})
	require.ErrorIs(t, err, gwerr.ErrMCPProxyIssuerNotFound)
	err = f.svc.Delete(ctx, testOrg, "ledger", uuid.NewString())
	require.ErrorIs(t, err, gwerr.ErrMCPProxyIssuerNotFound)

	view, err := f.svc.Create(ctx, testOrg, "ledger", gwmodels.MCPProxyIssuerInput{Issuer: testIssuer})
	require.NoError(t, err)
	aud := "api://ledger"
	updated, err := f.svc.Update(ctx, testOrg, "ledger", view.Issuer.UUID.String(), gwmodels.MCPProxyIssuerInput{
		Issuer: "https://ignored.example.com", Audience: &aud,
		Tools: []gwmodels.MCPToolRuleInput{{Name: "transfer", Claims: []gwmodels.MCPToolClaim{claim("roles", "Pay")}}},
	})
	require.NoError(t, err)
	assert.Equal(t, testIssuer, updated.Issuer.Issuer, "the issuer URL is fixed")
	assert.Equal(t, "api://ledger", updated.EffectiveAudiences[0].Audience)
	assert.Equal(t, []gwmodels.MCPToolAccess{{Name: "transfer", Restricted: true}}, updated.Tools)
	assert.Equal(t, 2, f.proxies.redeployed)
}

func TestIssuerDeleteRefusedWhileAgentsUseIt(t *testing.T) {
	ctx := context.Background()
	f := trustedFixture(t)
	view, err := f.svc.Create(ctx, testOrg, "ledger", gwmodels.MCPProxyIssuerInput{Issuer: testIssuer})
	require.NoError(t, err)
	id := view.Issuer.UUID.String()

	f.agents["a1"] = modkit.Agent{ID: "a1", Name: "invoicer", ProjectName: "finance", Identity: &modkit.AgentIdentity{Source: "trusted_idp", Issuer: testIssuer}}
	f.agents["a2"] = modkit.Agent{ID: "a2", Name: "other", ProjectName: "finance", Identity: &modkit.AgentIdentity{Source: "trusted_idp", Issuer: "https://another.example.com"}}
	f.agents["a3"] = modkit.Agent{ID: "a3", Name: "plain", ProjectName: "finance"}

	err = f.svc.Delete(ctx, testOrg, "ledger", id)
	require.ErrorIs(t, err, httpx.ErrConflict)
	assert.Contains(t, err.Error(), "1 connected agents")
	assert.NotContains(t, err.Error(), testIssuer)
	assert.Len(t, f.stored, 1)

	got, err := f.svc.Get(ctx, testOrg, "ledger", id)
	require.NoError(t, err)
	assert.Equal(t, []gwmodels.MCPAgentRef{{Name: "invoicer", Project: "finance"}}, got.ConnectedAgents,
		"only agents whose identity issuer matches are connected through it; agents without an identity are ignored")

	delete(f.agents, "a1")
	require.NoError(t, f.svc.Delete(ctx, testOrg, "ledger", id))
	assert.Empty(t, f.stored)
}

// The renderer enforces one audience for every issuer of a proxy, so a differing one is refused when written.
func TestIssuerAudienceMustMatchOtherIssuers(t *testing.T) {
	ctx := context.Background()
	const second = "https://second.example.com"
	f := newIssuerFixture(t, modkit.TrustedIssuer{Name: "corp", Issuer: testIssuer}, modkit.TrustedIssuer{Name: "second", Issuer: second})
	first, err := f.svc.Create(ctx, testOrg, "ledger", gwmodels.MCPProxyIssuerInput{Issuer: testIssuer})
	require.NoError(t, err)

	other := "api://ledger"
	_, err = f.svc.Create(ctx, testOrg, "ledger", gwmodels.MCPProxyIssuerInput{Issuer: second, Audience: &other})
	require.ErrorIs(t, err, httpx.ErrInvalidInput)
	assert.NotContains(t, err.Error(), "api://ledger", "the refusal names no audience")

	// Setting the proxy's own URL beside an issuer that leaves it empty is still mixing: that URL moves with the proxy.
	same := "https://gw.example.com/ledger/mcp"
	_, err = f.svc.Create(ctx, testOrg, "ledger", gwmodels.MCPProxyIssuerInput{Issuer: second, Audience: &same})
	require.ErrorIs(t, err, httpx.ErrInvalidInput)
	view, err := f.svc.Create(ctx, testOrg, "ledger", gwmodels.MCPProxyIssuerInput{Issuer: second})
	require.NoError(t, err, "both leave it empty")

	_, err = f.svc.Update(ctx, testOrg, "ledger", first.Issuer.UUID.String(), gwmodels.MCPProxyIssuerInput{Audience: &other})
	require.ErrorIs(t, err, httpx.ErrInvalidInput, "an update cannot move one issuer away from the others")
	_, err = f.svc.Update(ctx, testOrg, "ledger", view.Issuer.UUID.String(), gwmodels.MCPProxyIssuerInput{})
	require.NoError(t, err, "an issuer is not compared with itself")
}

// An agent without an external identity uses Thunder tokens, which cannot be mixed with external issuers.
func TestIssuerCreateRefusedWhileThunderAgentsConnected(t *testing.T) {
	ctx := context.Background()
	f := trustedFixture(t)
	f.agents["a1"] = modkit.Agent{ID: "a1", Name: "plain", ProjectName: "finance"}
	_, err := f.svc.Create(ctx, testOrg, "ledger", gwmodels.MCPProxyIssuerInput{Issuer: testIssuer})
	require.ErrorIs(t, err, httpx.ErrConflict)
	assert.NotContains(t, err.Error(), "https://")
	assert.Empty(t, f.stored)
	assert.Zero(t, f.proxies.redeployed)

	f.agents["a1"] = modkit.Agent{ID: "a1", Name: "invoicer", ProjectName: "finance", Identity: &modkit.AgentIdentity{Source: "trusted_idp", Issuer: testIssuer}}
	_, err = f.svc.Create(ctx, testOrg, "ledger", gwmodels.MCPProxyIssuerInput{Issuer: testIssuer})
	require.NoError(t, err, "agents with an external identity do not block it")
}

func TestIssuerUntrustedAfterIdentityProviderRemoved(t *testing.T) {
	ctx := context.Background()
	f := trustedFixture(t)
	f.stored = []gwmodels.MCPProxyIssuer{{UUID: uuid.New(), Issuer: "https://gone.example.com"}}
	views, err := f.svc.List(ctx, testOrg, "ledger")
	require.NoError(t, err)
	require.Len(t, views, 1)
	assert.False(t, views[0].Trusted, "an issuer no identity provider has any more is flagged")
	_, err = f.svc.Update(ctx, testOrg, "ledger", f.stored[0].UUID.String(), gwmodels.MCPProxyIssuerInput{})
	require.ErrorIs(t, err, httpx.ErrInvalidInput, "its rules cannot be changed until it is registered again")
}

func TestIssuerLogsCarryNoIssuerOrClaimValues(t *testing.T) {
	ctx := context.Background()
	f := trustedFixture(t)
	_, err := f.svc.Create(ctx, testOrg, "ledger", gwmodels.MCPProxyIssuerInput{
		Issuer: testIssuer, Tools: []gwmodels.MCPToolRuleInput{{Name: "transfer", Claims: []gwmodels.MCPToolClaim{claim("roles", testClaimSecret)}}},
	})
	require.NoError(t, err)
	out := f.logs.String()
	assert.Contains(t, out, "toolRuleCount=1")
	assert.NotContains(t, out, testClaimSecret)
	assert.NotContains(t, out, "idp.example.com")
}

func identityAgentService(t *testing.T, identity *modkit.AgentIdentity, configured bool) *agentConfigurationService {
	t.Helper()
	return &agentConfigurationService{
		logger: slog.New(slog.DiscardHandler),
		gatewayRepo: &gwrepomocks.GatewayRepositoryMock{
			ListWithFiltersFunc: func(gwrepo.GatewayFilterOptions) ([]*gwmodels.Gateway, error) {
				return []*gwmodels.Gateway{{UUID: uuid.MustParse(testEnvID), OUID: testOrg, IsActive: true, GatewayFunctionalityType: gwmodels.GatewayRoleEgress}}, nil
			},
		},
		ocClient: &gwtest.Core{
			GetAgentFunc: func(context.Context, string, string, string) (*modkit.Agent, error) {
				return &modkit.Agent{Name: "invoicer", ProjectName: "finance", Identity: identity}, nil
			},
			ListEnvironmentsFunc: func(context.Context, string) ([]*modkit.Environment, error) {
				return []*modkit.Environment{{ID: testEnvID, Name: "default"}}, nil
			},
		},
		mcpIssuerRepo: &gwrepomocks.MCPProxyIssuerRepositoryMock{
			IssuerConfiguredFunc: func(context.Context, string, uuid.UUID, string) (bool, error) { return configured, nil },
			// A proxy is marked external from its first issuer on.
			UsesExternalIssuersFunc: func(context.Context, string, uuid.UUID) (bool, error) { return configured, nil },
			ListByProxyFunc: func(context.Context, string, uuid.UUID) ([]gwmodels.MCPProxyIssuer, error) {
				if configured {
					return []gwmodels.MCPProxyIssuer{{Issuer: testIssuer}}, nil
				}
				return []gwmodels.MCPProxyIssuer{}, nil
			},
		},
	}
}

const testEnvID = "11111111-1111-1111-1111-111111111111"

func proxyWithSecurity(security *gwmodels.SecurityConfig) *gwmodels.MCPProxy {
	envID := uuid.MustParse(testEnvID)
	return &gwmodels.MCPProxy{
		UUID:     uuid.New(),
		Artifact: &gwmodels.Artifact{Handle: "ledger"},
		Endpoints: []gwmodels.MCPProxyEndpoint{{
			Configuration: gwmodels.MCPEndpointConfig{Security: security},
			Environments:  []gwmodels.MCPProxyEndpointEnvironment{{EnvironmentUUID: envID, ArtifactUUID: uuid.New()}},
		}},
	}
}

func oauthSecurity(on bool) *gwmodels.SecurityConfig {
	t := true
	return &gwmodels.SecurityConfig{Enabled: &t, Identity: &gwmodels.IdentitySecurity{Enabled: &on}}
}

func TestConnectTimeIdentityChecks(t *testing.T) {
	ctx := context.Background()
	trusted := &modkit.AgentIdentity{Source: "trusted_idp", Issuer: testIssuer, Claims: []modkit.AgentIdentityClaim{{Claim: "sub", Value: testClaimSecret}}}
	tests := []struct {
		name       string
		identity   *modkit.AgentIdentity
		configured bool
		security   *gwmodels.SecurityConfig
		bad        string
		conflict   bool
		marked     bool // external issuers were set up and have since all been removed
	}{
		{name: "agent without identity on a proxy without issuers", identity: nil, configured: false, security: nil},
		{name: "other identity source on a proxy without issuers", identity: &modkit.AgentIdentity{Source: "acp_managed", Issuer: testIssuer}, security: nil},
		{name: "agent without identity on a proxy with external issuers", identity: nil, configured: true, security: oauthSecurity(true), bad: "platform identity cannot connect", conflict: true},
		{name: "agent without identity on a proxy whose last issuer was removed", identity: nil, configured: false, marked: true, security: oauthSecurity(true), bad: "platform identity cannot connect", conflict: true},
		{name: "configured issuer on an OAuth endpoint", identity: trusted, configured: true, security: oauthSecurity(true)},
		{name: "issuer not configured", identity: trusted, configured: false, security: oauthSecurity(true), bad: "ask its owner to add it"},
		{name: "endpoint without OAuth", identity: trusted, configured: true, security: oauthSecurity(false), bad: "does not use OAuth"},
		{name: "endpoint without security", identity: trusted, configured: true, security: nil, bad: "does not use OAuth"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			svc := identityAgentService(t, tc.identity, tc.configured)
			if tc.marked {
				repo := svc.mcpIssuerRepo.(*gwrepomocks.MCPProxyIssuerRepositoryMock)
				repo.UsesExternalIssuersFunc = func(context.Context, string, uuid.UUID) (bool, error) { return true, nil }
			}
			_, err := svc.requireProxiesAcceptAgentIdentity(ctx, testOrg, "finance", "invoicer",
				map[string]*gwmodels.MCPProxy{"default": proxyWithSecurity(tc.security)})
			if tc.bad == "" {
				require.NoError(t, err)
				return
			}
			if tc.conflict {
				require.ErrorIs(t, err, httpx.ErrConflict)
			} else {
				require.ErrorIs(t, err, httpx.ErrInvalidInput)
			}
			assert.Contains(t, err.Error(), tc.bad)
			assert.NotContains(t, err.Error(), testIssuer, "the refusal never names the issuer")
			assert.NotContains(t, err.Error(), testClaimSecret, "nor claim values")
		})
	}
}

// An environment the proxy has no endpoint in yet is connected unbound, as before external issuers: only the issuer
// check applies to it.
func TestConnectTimeIdentityAllowsAnEnvironmentWithoutEndpoint(t *testing.T) {
	trusted := &modkit.AgentIdentity{Source: "trusted_idp", Issuer: testIssuer}
	proxy := &gwmodels.MCPProxy{UUID: uuid.New(), Artifact: &gwmodels.Artifact{Handle: "ledger"}}
	for configured, want := range map[bool]error{true: nil, false: httpx.ErrInvalidInput} {
		svc := identityAgentService(t, trusted, configured)
		_, err := svc.requireProxiesAcceptAgentIdentity(context.Background(), testOrg, "finance", "invoicer",
			map[string]*gwmodels.MCPProxy{"default": proxy})
		if want == nil {
			require.NoError(t, err)
		} else {
			require.ErrorIs(t, err, want)
		}
	}
}

func TestConnectTimeCheckSkippedWithoutIssuerRepo(t *testing.T) {
	svc := &agentConfigurationService{}
	identity, err := svc.requireProxiesAcceptAgentIdentity(context.Background(), testOrg, "p", "a", nil)
	require.NoError(t, err)
	assert.False(t, identity.checked)
}

// A create records the agent's connection in one transaction with a re-check of the proxy's issuers, under the proxy
// lock: an issuer removed (or, for a platform-identity agent, added) since the first check refuses the connection and
// nothing is recorded.
func TestConnectConfigToProxyRechecksUnderTheLock(t *testing.T) {
	ctx := context.Background()
	proxy := proxyWithSecurity(oauthSecurity(true))
	for name, tc := range map[string]struct {
		identity   agentMCPIdentity
		configured bool // the proxy's issuers as the lock finds them
		want       error
	}{
		"issuer still configured":               {agentMCPIdentity{checked: true, issuer: testIssuer}, true, nil},
		"issuer removed before the lock":        {agentMCPIdentity{checked: true, issuer: testIssuer}, false, httpx.ErrInvalidInput},
		"platform identity, still no issuers":   {agentMCPIdentity{checked: true}, false, nil},
		"platform identity, issuer added first": {agentMCPIdentity{checked: true}, true, httpx.ErrConflict},
	} {
		t.Run(name, func(t *testing.T) {
			svc := identityAgentService(t, nil, tc.configured)
			inLock, recorded := false, 0
			repo := svc.mcpIssuerRepo.(*gwrepomocks.MCPProxyIssuerRepositoryMock)
			repo.WithProxyLockFunc = func(ctx context.Context, _ string, id uuid.UUID, fn func(context.Context) error) error {
				assert.Equal(t, proxy.UUID, id)
				inLock = true
				defer func() { inLock = false }()
				return fn(ctx)
			}
			svc.agentConfigRepo = &gwrepomocks.AgentConfigurationRepositoryMock{
				SetMCPProxyRefFunc: func(context.Context, *gorm.DB, uuid.UUID, uuid.UUID) error {
					assert.True(t, inLock, "the reference is written under the lock")
					recorded++
					return nil
				},
			}
			config := &gwmodels.AgentConfiguration{UUID: uuid.New()}
			err := svc.connectConfigToProxy(ctx, testOrg, config, map[string]*gwmodels.MCPProxy{"default": proxy}, tc.identity)
			if tc.want == nil {
				require.NoError(t, err)
				assert.Equal(t, 1, recorded)
				require.NotNil(t, config.MCPProxyRef)
				assert.Equal(t, proxy.UUID, config.MCPProxyRef.MCPProxyUUID)
				return
			}
			require.ErrorIs(t, err, tc.want)
			assert.Zero(t, recorded, "nothing is recorded")
			assert.NotContains(t, err.Error(), testIssuer)
		})
	}
}

// With no marker and no issuer rows, the marker is read again: a concurrent delete of the last legacy issuer commits
// the marker with the removal, so the proxy is still configured.
func TestExternalAuthConfiguredRereadsMarkerWhenNoIssuers(t *testing.T) {
	f := trustedFixture(t)
	reads := 0
	f.repo.UsesExternalIssuersFunc = func(context.Context, string, uuid.UUID) (bool, error) {
		reads++
		return reads > 1, nil // the marker lands after the first read
	}
	ok, err := f.svc.ExternalAuthConfigured(context.Background(), testOrg, "ledger")
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, 2, reads)

	reads = -100 // never set
	ok, err = f.svc.ExternalAuthConfigured(context.Background(), testOrg, "ledger")
	require.NoError(t, err)
	assert.False(t, ok)

	// An upgraded proxy: issuer rows without the marker.
	f.repo.UsesExternalIssuersFunc = func(context.Context, string, uuid.UUID) (bool, error) { return false, nil }
	f.stored = []gwmodels.MCPProxyIssuer{{UUID: uuid.New(), Issuer: testIssuer}}
	ok, err = f.svc.ExternalAuthConfigured(context.Background(), testOrg, "ledger")
	require.NoError(t, err)
	assert.True(t, ok)
}

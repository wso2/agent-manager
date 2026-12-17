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
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/logger"
)

// auditRecorder is the audit scope of a request: the resource and details the code under test annotates.
type auditRecorder struct {
	resource string
	details  map[string]any
}

func (a *auditRecorder) AuditDetail(key string, value any) {
	if a.details == nil {
		a.details = map[string]any{}
	}
	a.details[key] = value
}

func (a *auditRecorder) AuditResource(_, id, _ string)                              { a.resource = id }
func (a *auditRecorder) AuditEnvironment(string)                                    {}
func (a *auditRecorder) AuditProject(string)                                        {}
func (a *auditRecorder) AuditInternalCaller(context.Context, modkit.InternalCaller) {}

func auditedCtx() (context.Context, *auditRecorder) {
	rec := &auditRecorder{}
	return modkit.WithAuditScope(context.Background(), rec), rec
}

func twoToolInput(values string) gwmodels.MCPProxyIssuerInput {
	return gwmodels.MCPProxyIssuerInput{Issuer: testIssuer, Tools: []gwmodels.MCPToolRuleInput{
		{Name: "transfer", Claims: []gwmodels.MCPToolClaim{claim("roles", values), claim("dept", values)}},
		{Name: "balance", Claims: []gwmodels.MCPToolClaim{claim("roles", values)}},
	}}
}

// The change is audited once it is committed and before the gateway is re-emitted, so a failed re-emission still
// leaves the record; the record names tools and claim keys, never values, the issuer or the audience.
func TestIssuerChangesAreAuditedBeforeRedeploy(t *testing.T) {
	f := trustedFixture(t)
	ctx, rec := auditedCtx()
	var seenAtRedeploy map[string]any
	f.proxies.onRedeploy = func() error {
		seenAtRedeploy = map[string]any{}
		for k, v := range rec.details {
			seenAtRedeploy[k] = v
		}
		return errors.New("gateway down")
	}

	_, err := f.svc.Create(ctx, testOrg, "ledger", twoToolInput(testClaimSecret))
	require.ErrorIs(t, err, gwerr.ErrMCPProxyIssuerNotApplied, "a redeploy failure still returns its error")
	require.Len(t, f.stored, 1, "the change is committed")
	assert.Equal(t, f.stored[0].UUID.String(), rec.resource)
	assert.Equal(t, map[string]any{
		"toolRuleCount": 2, "toolNames": []string{"balance", "transfer"}, "claimKeys": []string{"dept", "roles"},
		"audienceOverridden": false,
	}, seenAtRedeploy, "audited before the redeploy")
	assert.NotContains(t, rec.details, "audienceChanged", "a create has no earlier audience")
	assert.NotContains(t, fmt.Sprint(rec.details), testClaimSecret)
	assert.NotContains(t, fmt.Sprint(rec.details), "idp.example.com")
	id := f.stored[0].UUID.String()

	// An update that overrides the audience changed it; one that keeps it does not.
	aud := "api://ledger"
	in := twoToolInput("Pay")
	in.Audience = &aud
	f.proxies.onRedeploy = nil
	ctx, rec = auditedCtx()
	_, err = f.svc.Update(ctx, testOrg, "ledger", id, in)
	require.NoError(t, err)
	assert.Equal(t, true, rec.details["audienceChanged"])
	assert.Equal(t, true, rec.details["audienceOverridden"])
	assert.NotContains(t, fmt.Sprint(rec.details), aud)

	ctx, rec = auditedCtx()
	_, err = f.svc.Update(ctx, testOrg, "ledger", id, in)
	require.NoError(t, err)
	assert.Equal(t, false, rec.details["audienceChanged"])

	// A delete is audited with what it removed, also when the re-emission then fails.
	f.proxies.onRedeploy = func() error { return errors.New("gateway down") }
	ctx, rec = auditedCtx()
	require.ErrorIs(t, f.svc.Delete(ctx, testOrg, "ledger", id), gwerr.ErrMCPProxyIssuerNotApplied)
	assert.Equal(t, id, rec.resource)
	assert.Equal(t, []string{"balance", "transfer"}, rec.details["toolNames"])
	assert.Equal(t, 2, rec.details["toolRuleCount"])
}

func TestIssuerRefusedWriteIsNotAudited(t *testing.T) {
	f := trustedFixture(t)
	ctx, rec := auditedCtx()
	_, err := f.svc.Create(ctx, testOrg, "ledger", gwmodels.MCPProxyIssuerInput{Issuer: "https://untrusted.example.com"})
	require.Error(t, err)
	assert.Empty(t, rec.resource)
	assert.Empty(t, rec.details)
}

// Writes run under the proxy lock; a missing proxy there is the proxy's not-found.
func TestIssuerWritesRunUnderTheProxyLock(t *testing.T) {
	ctx := context.Background()
	f := trustedFixture(t)
	view, err := f.svc.Create(ctx, testOrg, "ledger", gwmodels.MCPProxyIssuerInput{Issuer: testIssuer})
	require.NoError(t, err)
	_, err = f.svc.Update(ctx, testOrg, "ledger", view.Issuer.UUID.String(), gwmodels.MCPProxyIssuerInput{})
	require.NoError(t, err)
	assert.Equal(t, 2, f.locked)

	f.repo.WithProxyLockFunc = func(context.Context, string, uuid.UUID, func(context.Context) error) error {
		return gorm.ErrRecordNotFound
	}
	_, err = f.svc.Create(ctx, testOrg, "ledger", gwmodels.MCPProxyIssuerInput{Issuer: testIssuer})
	require.ErrorIs(t, err, gwerr.ErrMCPProxyNotFound)

	// The issuer vanishing inside the lock is the issuer's not-found, not the proxy's.
	f.repo.WithProxyLockFunc = func(ctx context.Context, _ string, _ uuid.UUID, fn func(context.Context) error) error { return fn(ctx) }
	f.stored = nil
	f.repo.ListByProxyFunc = func(context.Context, string, uuid.UUID) ([]gwmodels.MCPProxyIssuer, error) {
		return []gwmodels.MCPProxyIssuer{}, nil
	}
	f.repo.GetFunc = func(context.Context, string, uuid.UUID, uuid.UUID) (*gwmodels.MCPProxyIssuer, error) {
		return &gwmodels.MCPProxyIssuer{UUID: view.Issuer.UUID, Issuer: testIssuer}, nil
	}
	_, err = f.svc.Update(ctx, testOrg, "ledger", view.Issuer.UUID.String(), gwmodels.MCPProxyIssuerInput{})
	require.ErrorIs(t, err, gwerr.ErrMCPProxyIssuerNotFound)
}

// No core call runs while the proxy lock is held: environments and agents are read before it or after it.
func TestIssuerCoreCallsRunOutsideTheLock(t *testing.T) {
	f := trustedFixture(t)
	inLock := false
	f.repo.WithProxyLockFunc = func(ctx context.Context, _ string, _ uuid.UUID, fn func(context.Context) error) error {
		inLock = true
		defer func() { inLock = false }()
		return fn(ctx)
	}
	f.proxies.onRedeploy = func() error {
		assert.False(t, inLock, "the redeploy runs after the lock is released")
		return nil
	}
	core := f.svc.core.(*gwtest.Core)
	listed := core.ListEnvironmentsFunc
	core.ListEnvironmentsFunc = func(ctx context.Context, org string) ([]*modkit.Environment, error) {
		assert.False(t, inLock, "environments are listed outside the lock")
		return listed(ctx, org)
	}
	_, err := f.svc.Create(context.Background(), testOrg, "ledger", gwmodels.MCPProxyIssuerInput{Issuer: testIssuer})
	require.NoError(t, err)
}

func TestDefaultAudiencesPropagateFailures(t *testing.T) {
	ctx := context.Background()
	f := trustedFixture(t)
	in := gwmodels.MCPProxyIssuerInput{Issuer: testIssuer}

	// An environment the proxy is not deployed to is absent, not an error.
	f.proxies.identifierErr = ErrMCPProxyNotDeployedToEnvironment
	view, err := f.svc.Create(ctx, testOrg, "ledger", in)
	require.NoError(t, err)
	assert.Empty(t, view.EffectiveAudiences)

	// Any other lookup failure is returned by reads. Writes do not need the defaults, so the write commits and the
	// failure to build its response is the saved error.
	lookupErr := errors.New("resource server unavailable")
	f.proxies.identifierErr = lookupErr
	_, err = f.svc.List(ctx, testOrg, "ledger")
	require.ErrorIs(t, err, lookupErr)
	_, err = f.svc.Get(ctx, testOrg, "ledger", view.Issuer.UUID.String())
	require.ErrorIs(t, err, lookupErr)
	_, err = f.svc.Update(ctx, testOrg, "ledger", view.Issuer.UUID.String(), in)
	require.ErrorIs(t, err, lookupErr)
	require.ErrorIs(t, err, gwerr.ErrMCPProxyIssuerSaved)
	f.stored = nil
	_, err = f.svc.Create(ctx, testOrg, "ledger", in)
	require.ErrorIs(t, err, gwerr.ErrMCPProxyIssuerSaved)
	assert.Len(t, f.stored, 1, "the write commits; only its response failed")

	// So is a failure to list the environments.
	f.proxies.identifierErr = nil
	listErr := errors.New("core unavailable")
	f.svc.core.(*gwtest.Core).ListEnvironmentsFunc = func(context.Context, string) ([]*modkit.Environment, error) { return nil, listErr }
	_, err = f.svc.List(ctx, testOrg, "ledger")
	require.ErrorIs(t, err, listErr)
}

func TestIssuerLogsCarryOrganizationAndCorrelation(t *testing.T) {
	f := trustedFixture(t)
	ctx := context.WithValue(context.Background(), logger.CorrelationIdCtxKey(), "corr-42")
	_, err := f.svc.Create(ctx, testOrg, "ledger", gwmodels.MCPProxyIssuerInput{Issuer: testIssuer})
	require.NoError(t, err)
	out := f.logs.String()
	for _, want := range []string{"op=create", "ouID=" + testOrg, "correlationID=corr-42", "proxyId=", "issuerId=", "toolRuleCount=0", "audienceOverridden=false"} {
		assert.Contains(t, out, want)
	}
}

// An agent that connects after the agents were checked, before the lock, refuses the write: the checks did not cover
// it. Create would otherwise add an external issuer beside a platform-identity agent; Delete would leave an agent bound
// to an issuer that is gone.
func TestIssuerWriteRefusedWhenAnAgentConnectsBeforeTheLock(t *testing.T) {
	ctx := context.Background()
	f := trustedFixture(t)
	in := gwmodels.MCPProxyIssuerInput{Issuer: testIssuer}
	connect := func() { f.agents["late"] = modkit.Agent{ID: "late", Name: "late", ProjectName: "p"} }

	f.beforeLock = connect
	_, err := f.svc.Create(ctx, testOrg, "ledger", in)
	require.ErrorIs(t, err, httpx.ErrConflict)
	assert.Contains(t, err.Error(), "retry")
	assert.Empty(t, f.stored, "nothing is written")

	delete(f.agents, "late")
	f.beforeLock = nil
	view, err := f.svc.Create(ctx, testOrg, "ledger", in)
	require.NoError(t, err)
	f.beforeLock = connect
	err = f.svc.Delete(ctx, testOrg, "ledger", view.Issuer.UUID.String())
	require.ErrorIs(t, err, httpx.ErrConflict)
	assert.Len(t, f.stored, 1, "the issuer is kept")

	// An agent already connected when the check ran is not new.
	f.beforeLock = nil
	_, err = f.svc.Update(ctx, testOrg, "ledger", view.Issuer.UUID.String(), in)
	require.NoError(t, err)
}

// The version deleted and audited is the one under the lock, not the one loaded before an update committed.
func TestIssuerDeleteAuditsTheVersionDeleted(t *testing.T) {
	f := trustedFixture(t)
	view, err := f.svc.Create(context.Background(), testOrg, "ledger", twoToolInput("Pay"))
	require.NoError(t, err)
	f.beforeLock = func() { // an update commits between the load and the lock
		f.stored[0].Rules = f.stored[0].Rules[:1]
	}
	ctx, rec := auditedCtx()
	require.NoError(t, f.svc.Delete(ctx, testOrg, "ledger", view.Issuer.UUID.String()))
	assert.Equal(t, 1, rec.details["toolRuleCount"], "audited from the version deleted")
	assert.Empty(t, f.stored)
}

// The issuers of a proxy all leave the audience empty or all set the same one: mixing is refused even when the set
// one equals the proxy's URL today, as that URL moves with the proxy's context, vhost and placement.
func TestRequireCommonAudience(t *testing.T) {
	aud, other := "api://ledger", "api://other"
	self := uuid.New()
	for name, tc := range map[string]struct {
		issuers  []gwmodels.MCPProxyIssuer
		audience *string
		refused  bool
	}{
		"first, default":                  {nil, nil, false},
		"first, explicit":                 {nil, &aud, false},
		"all default":                     {[]gwmodels.MCPProxyIssuer{{}}, nil, false},
		"all the same explicit":           {[]gwmodels.MCPProxyIssuer{{Audience: &aud}}, &aud, false},
		"explicit beside default":         {[]gwmodels.MCPProxyIssuer{{}}, &aud, true},
		"default beside explicit":         {[]gwmodels.MCPProxyIssuer{{Audience: &aud}}, nil, true},
		"different explicit":              {[]gwmodels.MCPProxyIssuer{{Audience: &aud}}, &other, true},
		"the only issuer switches freely": {[]gwmodels.MCPProxyIssuer{{UUID: self, Audience: &aud}}, nil, false},
	} {
		err := requireCommonAudience(tc.issuers, self, tc.audience)
		if tc.refused {
			require.ErrorIs(t, err, httpx.ErrInvalidInput, name)
			assert.NotContains(t, err.Error(), "api://", name)
		} else {
			require.NoError(t, err, name)
		}
	}
}

// A committed write whose re-emission fails returns the typed not-applied error, and the write stays committed.
func TestIssuerCommittedWriteWithFailedRedeployIsNotApplied(t *testing.T) {
	ctx := context.Background()
	f := trustedFixture(t)
	view, err := f.svc.Create(ctx, testOrg, "ledger", twoToolInput("Pay"))
	require.NoError(t, err)
	id := view.Issuer.UUID.String()
	f.proxies.onRedeploy = func() error { return errors.New("gateway down at 10.0.0.1") }

	aud := "api://ledger"
	in := twoToolInput("Admin")
	in.Audience = &aud
	_, err = f.svc.Update(ctx, testOrg, "ledger", id, in)
	require.ErrorIs(t, err, gwerr.ErrMCPProxyIssuerNotApplied)
	require.Len(t, f.stored, 1)
	require.NotNil(t, f.stored[0].Audience, "the update is committed")

	err = f.svc.Delete(ctx, testOrg, "ledger", id)
	require.ErrorIs(t, err, gwerr.ErrMCPProxyIssuerNotApplied)
	assert.Empty(t, f.stored, "the delete is committed")

	f.proxies.onRedeploy = func() error { return errors.New("gateway down") }
	_, err = f.svc.Create(ctx, testOrg, "ledger", twoToolInput("Pay"))
	require.ErrorIs(t, err, gwerr.ErrMCPProxyIssuerNotApplied)
	assert.Len(t, f.stored, 1, "the create is committed")
}

// The response is the version this request saved, whatever other requests did to the stored row since.
func TestIssuerWriteReturnsWhatItSaved(t *testing.T) {
	ctx := context.Background()
	f := trustedFixture(t)
	f.proxies.onRedeploy = func() error { // another request replaces, then removes, the issuer while this one redeploys
		f.stored[0].Rules = nil
		aud := "api://changed"
		f.stored[0].Audience = &aud
		return nil
	}
	created, err := f.svc.Create(ctx, testOrg, "ledger", twoToolInput("Pay"))
	require.NoError(t, err)
	require.Len(t, created.Rules, 2, "the created rules, not the reloaded ones")
	assert.Nil(t, created.Issuer.Audience)

	f.proxies.onRedeploy = func() error { f.stored = nil; return nil } // a DELETE landed
	in := twoToolInput("Admin")
	updated, err := f.svc.Update(ctx, testOrg, "ledger", created.Issuer.UUID.String(), in)
	require.NoError(t, err, "a removed row does not turn a committed write into an error")
	require.Len(t, updated.Rules, 2)
	assert.Equal(t, created.Issuer.UUID, updated.Issuer.UUID)
	assert.Equal(t, testIssuer, updated.Issuer.Issuer)
}

// Tool names are exact: one the server lists with a trailing space takes a rule for that name only.
func TestValidateToolRulesKeepsExactToolNames(t *testing.T) {
	known := map[string]struct{}{"search ": {}, "get_balance": {}}
	rule := func(name string) []gwmodels.MCPToolRuleInput {
		return []gwmodels.MCPToolRuleInput{{Name: name, Claims: []gwmodels.MCPToolClaim{claim("roles", "r")}}}
	}
	rules, err := validateToolRules(rule("search "), known)
	require.NoError(t, err)
	require.Len(t, rules, 1)
	assert.Equal(t, "search ", rules[0].ToolName, "stored exactly as submitted")
	assert.Equal(t, len("search "), rules[0].ToolNameLength)

	_, err = validateToolRules(rule("search"), known)
	require.ErrorIs(t, err, httpx.ErrInvalidInput)
	_, err = validateToolRules(rule(" get_balance"), known)
	require.ErrorIs(t, err, httpx.ErrInvalidInput, "a leading space is part of the name")
	_, err = validateToolRules(rule("   "), known)
	require.ErrorIs(t, err, httpx.ErrInvalidInput)
	rules, err = validateToolRules(rule("get_balance"), known)
	require.NoError(t, err)
	assert.Equal(t, "get_balance", rules[0].ToolName)
	_, err = validateToolRules(append(rule("search "), rule("search ")...), known)
	require.ErrorIs(t, err, httpx.ErrInvalidInput, "the same exact name twice")
}

func TestValidateClaimsCountsRunesInClaimNames(t *testing.T) {
	ok := strings.Repeat("é", 100) // 200 bytes
	_, err := validateClaims("t", []gwmodels.MCPToolClaim{claim(ok, "v")})
	require.NoError(t, err)
	_, err = validateClaims("t", []gwmodels.MCPToolClaim{claim(strings.Repeat("é", 128), "v")})
	require.NoError(t, err, "128 runes is the limit")
	_, err = validateClaims("t", []gwmodels.MCPToolClaim{claim(strings.Repeat("é", 129), "v")})
	require.ErrorIs(t, err, httpx.ErrInvalidInput)
}

// A write that committed and was applied, but whose response could not be built, returns the typed saved error:
// the client reads the issuer instead of repeating the mutation.
func TestIssuerCommittedWriteWithFailedResponseIsSaved(t *testing.T) {
	f := trustedFixture(t)
	core := f.svc.core.(*gwtest.Core)
	core.ListEnvironmentsFunc = func(context.Context, string) ([]*modkit.Environment, error) {
		return nil, errors.New("core down at 10.0.0.3") // only the response reads the environments
	}
	_, err := f.svc.Create(context.Background(), testOrg, "ledger", twoToolInput("Pay"))
	require.ErrorIs(t, err, gwerr.ErrMCPProxyIssuerSaved)
	assert.Len(t, f.stored, 1, "the create is committed")
}

// A PUT that drops a tool's rule names that tool, so removing a restriction is visible in the audit.
func TestIssuerUpdateAuditsRemovedTools(t *testing.T) {
	f := trustedFixture(t)
	view, err := f.svc.Create(context.Background(), testOrg, "ledger", twoToolInput("Pay"))
	require.NoError(t, err)
	ctx, rec := auditedCtx()
	_, err = f.svc.Update(ctx, testOrg, "ledger", view.Issuer.UUID.String(), gwmodels.MCPProxyIssuerInput{})
	require.NoError(t, err)
	assert.Equal(t, 0, rec.details["toolRuleCount"])
	assert.NotEmpty(t, rec.details["removedToolNames"], "the tools whose rules were removed are named")
	assert.NotEmpty(t, rec.details["removedClaimKeys"], "claim keys removed with the rules are named")
	assert.Equal(t, []string{}, removedToolNames(nil, nil))
}

func TestRemovedClaimKeysForRetainedTool(t *testing.T) {
	before := []gwmodels.MCPProxyToolRule{{ToolName: "transfer", Claims: `[{"claim":"scope","values":["pay"]},{"claim":"team","values":["billing"]}]`}}
	after := []gwmodels.MCPProxyToolRule{{ToolName: "transfer", Claims: `[{"claim":"team","values":["billing"]}]`}}
	assert.Equal(t, []string{"scope"}, removedClaimKeys(before, after))
	assert.Empty(t, removedToolNames(before, after))
}

func TestIssuerUpdateAuditsClaimRemovedFromRetainedTool(t *testing.T) {
	f := trustedFixture(t)
	view, err := f.svc.Create(context.Background(), testOrg, "ledger", twoToolInput("Pay"))
	require.NoError(t, err)
	ctx, rec := auditedCtx()
	_, err = f.svc.Update(ctx, testOrg, "ledger", view.Issuer.UUID.String(), gwmodels.MCPProxyIssuerInput{
		Tools: []gwmodels.MCPToolRuleInput{
			{Name: "transfer", Claims: []gwmodels.MCPToolClaim{claim("roles", "Pay")}},
			{Name: "balance", Claims: []gwmodels.MCPToolClaim{claim("roles", "Pay")}},
		},
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"dept"}, rec.details["removedClaimKeys"])
	assert.Equal(t, []string{}, rec.details["removedToolNames"])
}

// Issuers that set their audience do not need the derived URLs, so a failed lookup does not fail the read.
func TestIssuerViewsSkipDerivedURLsForExplicitAudiences(t *testing.T) {
	ctx := context.Background()
	f := trustedFixture(t)
	aud := "api://ledger"
	f.proxies.identifierErr = errors.New("resource server unavailable")
	in := gwmodels.MCPProxyIssuerInput{Issuer: testIssuer, Audience: &aud}
	created, err := f.svc.Create(ctx, testOrg, "ledger", in)
	require.NoError(t, err)
	_, err = f.svc.Update(ctx, testOrg, "ledger", created.Issuer.UUID.String(), in)
	require.NoError(t, err)
	views, err := f.svc.List(ctx, testOrg, "ledger")
	require.NoError(t, err)
	require.Len(t, views, 1)
	require.NotEmpty(t, views[0].EffectiveAudiences)
	assert.Equal(t, aud, views[0].EffectiveAudiences[0].Audience)
}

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
	"testing"
	"time"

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
	require.ErrorContains(t, err, "gateway re-emission failed", "a redeploy failure still returns its error")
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
	require.ErrorContains(t, f.svc.Delete(ctx, testOrg, "ledger", id), "re-emission failed")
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

// The default audiences are read before the lock is taken: no core call runs while it is held.
func TestIssuerDefaultAudiencesAreReadBeforeTheLock(t *testing.T) {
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

	// Any other lookup failure is returned by reads and by writes.
	lookupErr := errors.New("resource server unavailable")
	f.proxies.identifierErr = lookupErr
	_, err = f.svc.List(ctx, testOrg, "ledger")
	require.ErrorIs(t, err, lookupErr)
	_, err = f.svc.Get(ctx, testOrg, "ledger", view.Issuer.UUID.String())
	require.ErrorIs(t, err, lookupErr)
	_, err = f.svc.Update(ctx, testOrg, "ledger", view.Issuer.UUID.String(), in)
	require.ErrorIs(t, err, lookupErr)
	f.stored = nil
	_, err = f.svc.Create(ctx, testOrg, "ledger", in)
	require.ErrorIs(t, err, lookupErr)
	assert.Empty(t, f.stored, "nothing is written when the defaults cannot be read")

	// So is a failure to list the environments.
	f.proxies.identifierErr = nil
	listErr := errors.New("core unavailable")
	f.svc.core.(*gwtest.Core).ListEnvironmentsFunc = func(context.Context, string) ([]*modkit.Environment, error) { return nil, listErr }
	_, err = f.svc.Create(ctx, testOrg, "ledger", in)
	require.ErrorIs(t, err, listErr)
	f.stored = []gwmodels.MCPProxyIssuer{{UUID: uuid.New(), Issuer: testIssuer}}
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

// The default audiences are read before the lock, so a proxy that changed since it was resolved refuses the write.
func TestIssuerWriteRefusedWhenProxyChangedBeforeTheLock(t *testing.T) {
	ctx := context.Background()
	f := trustedFixture(t)
	in := gwmodels.MCPProxyIssuerInput{Issuer: testIssuer}
	view, err := f.svc.Create(ctx, testOrg, "ledger", in)
	require.NoError(t, err, "an unchanged proxy saves")
	_, err = f.svc.Update(ctx, testOrg, "ledger", view.Issuer.UUID.String(), in)
	require.NoError(t, err)

	f.beforeLock = func() { f.version = f.version.Add(time.Second) }
	_, err = f.svc.Update(ctx, testOrg, "ledger", view.Issuer.UUID.String(), in)
	require.ErrorIs(t, err, httpx.ErrConflict)
	assert.Contains(t, err.Error(), "retry")
	f.stored = nil
	f.beforeLock = func() { f.version = f.version.Add(time.Second) }
	_, err = f.svc.Create(ctx, testOrg, "ledger", in)
	require.ErrorIs(t, err, httpx.ErrConflict)
	assert.Empty(t, f.stored, "nothing is written")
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

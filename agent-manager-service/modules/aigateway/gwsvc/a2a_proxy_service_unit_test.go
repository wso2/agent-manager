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
	"math"
	"strings"
	"testing"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwperm"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

const proxyTestEnvUUID = "55555555-5555-5555-5555-555555555555"

// proxyHarness serves an external A2A agent whose dev environment has a registered card URL and is
// still direct. Writes are wired only on the tx-bound mocks, and only by acceptsWrites; tx-bound reads
// delegate to the plain mocks.
type proxyHarness struct {
	*publisherMocks
	svc                *a2aProxyService
	txProxies          *gwrepomocks.A2AProxyRepositoryMock
	cards, txCards     *gwrepomocks.A2AAgentCardRepositoryMock
	configs, txConfigs *gwrepomocks.AgentConfigRepositoryMock
	oc                 *gwtest.Core
	artifactUUID       uuid.UUID
	// steps records the order of the transition lock and the proxy reads.
	steps []string
}

func newProxyHarness(t *testing.T) *proxyHarness {
	m := newPublisherMocks(t)
	h := &proxyHarness{
		publisherMocks: m,
		txProxies:      &gwrepomocks.A2AProxyRepositoryMock{},
		txCards:        &gwrepomocks.A2AAgentCardRepositoryMock{},
		txConfigs:      &gwrepomocks.AgentConfigRepositoryMock{},
		artifactUUID:   uuid.New(),
	}
	m.proxies.WithTxFunc = func(tx *gorm.DB) gwrepo.A2AProxyRepository {
		assert.Same(t, txSentinel, tx)
		return h.txProxies
	}
	m.proxies.GetByEnvUUIDFunc = func(context.Context, string, string, string, uuid.UUID) (*gwmodels.A2AProxy, error) {
		return nil, gwrepo.ErrA2AProxyNotFound
	}
	m.proxies.PrepareUpstreamFunc = func(ctx context.Context, _, _, _ string, _ uuid.UUID, _ string) (context.Context, uuid.UUID, error) {
		return ctx, uuid.Nil, nil
	}
	h.txProxies.LockAgentEnvFunc = func(context.Context, string, string, string, uuid.UUID) error {
		h.steps = append(h.steps, "lock")
		return nil
	}
	h.txProxies.GetByEnvUUIDFunc = func(ctx context.Context, ouID, projectName, agentName string, envUUID uuid.UUID) (*gwmodels.A2AProxy, error) {
		h.steps = append(h.steps, "read-proxy")
		return m.proxies.GetByEnvUUIDFunc(ctx, ouID, projectName, agentName, envUUID)
	}
	h.txCards.GetFunc = func(ctx context.Context, ouID, projectName, agentName, envName string) (*gwmodels.A2AAgentCard, error) {
		return h.cards.GetFunc(ctx, ouID, projectName, agentName, envName)
	}
	m.artifacts.GetByHandleFunc = func(string, string) (*gwmodels.Artifact, error) {
		return &gwmodels.Artifact{UUID: h.artifactUUID, Kind: gwmodels.KindAgent}, nil
	}
	h.cards = &gwrepomocks.A2AAgentCardRepositoryMock{
		GetFunc: func(context.Context, string, string, string, string) (*gwmodels.A2AAgentCard, error) {
			return &gwmodels.A2AAgentCard{
				Source: gwmodels.A2AAgentCardSourceExternal, SourceURL: "https://agent.example/.well-known/agent-card.json",
			}, nil
		},
		WithTxFunc: func(tx *gorm.DB) gwrepo.A2AAgentCardRepository {
			assert.Same(t, txSentinel, tx)
			return h.txCards
		},
	}
	h.configs = &gwrepomocks.AgentConfigRepositoryMock{
		WithTxFunc: func(tx *gorm.DB) gwrepo.AgentConfigRepository {
			assert.Same(t, txSentinel, tx)
			return h.txConfigs
		},
	}
	h.oc = &gwtest.Core{
		GetAgentFunc: func(context.Context, string, string, string) (*modkit.Agent, error) {
			return externalAgent(), nil
		},
		GetEnvironmentFunc: func(_ context.Context, _, name string) (*modkit.Environment, error) {
			return &modkit.Environment{ID: proxyTestEnvUUID, Name: name}, nil
		},
	}
	h.svc = NewA2AProxyService(m.tx(), m.proxies, h.cards, h.configs, m.artifacts, m.publisher(), h.oc,
		testLogger(), tierPermissions()).(*a2aProxyService)
	return h
}

// cardAt registers sourceURL as the environment's external card URL.
func (h *proxyHarness) cardAt(sourceURL string) {
	h.cards.GetFunc = func(context.Context, string, string, string, string) (*gwmodels.A2AAgentCard, error) {
		return &gwmodels.A2AAgentCard{Source: gwmodels.A2AAgentCardSourceExternal, SourceURL: sourceURL}, nil
	}
}

// proxied makes the environment proxied; an empty secret means no upstream auth is stored.
func (h *proxyHarness) proxied(header, secret string) {
	h.proxies.GetByEnvUUIDFunc = func(context.Context, string, string, string, uuid.UUID) (*gwmodels.A2AProxy, error) {
		return &gwmodels.A2AProxy{
			EnvironmentUUID: uuid.MustParse(proxyTestEnvUUID), UpstreamAuthHeader: header, UpstreamAuthSecret: secret,
		}, nil
	}
}

// assertNothingWritten checks a refused transition wrote nothing; the transaction it opened rolls back.
func (h *proxyHarness) assertNothingWritten(t *testing.T) {
	t.Helper()
	assert.Empty(t, h.txProxies.UpsertCalls())
	assert.Empty(t, h.txProxies.DeleteCalls())
	assert.Empty(t, h.txCards.EnqueueCalls())
	assert.Empty(t, h.txCards.ClearCardCalls())
	assert.Empty(t, h.txCards.DeleteForAgentEnvCalls())
	assert.Empty(t, h.txExposures.UpsertCalls())
	assert.Empty(t, h.txExposures.DeleteForAgentEnvCalls())
	assert.Empty(t, h.deployments.BeginUndeployCalls())
}

// acceptsWrites lets every write a transition may make succeed, inside the transaction only.
func (h *proxyHarness) acceptsWrites() {
	h.txProxies.UpsertFunc = func(context.Context, *gwmodels.A2AProxy) error { return nil }
	h.txProxies.DeleteFunc = func(context.Context, string, string, string, uuid.UUID) error { return nil }
	h.txCards.EnqueueFunc = func(context.Context, *gwmodels.A2AAgentCard) error { return nil }
	h.txCards.ClearCardFunc = func(context.Context, string, string, string, uuid.UUID) error { return nil }
	h.txCards.RequeueFunc = func(context.Context, string, string, string, string) error { return nil }
	h.txCards.DeleteForAgentEnvFunc = func(context.Context, string, string, string, string) error { return nil }
	h.txConfigs.CreateIfAbsentFunc = func(context.Context, *gwmodels.AgentConfig) error { return nil }
	// txExposures.UpsertFunc is nil: an external agent's record is its proxy row, never an exposure.
	h.txExposures.DeleteForAgentEnvFunc = func(context.Context, string, string, string, uuid.UUID) error { return nil }
	h.artifacts.CreateFunc = func(*gorm.DB, *gwmodels.Artifact) error { return nil }
	h.artifacts.DeleteFunc = func(*gorm.DB, string) error { return nil }
	h.txDeployments.PlacedGatewaysFunc = func(context.Context, string, uuid.UUID) ([]string, error) {
		return []string{proxyTestGateway.String()}, nil
	}
	h.txDeployments.DeleteEventGatewaysFunc = func(context.Context, string, uuid.UUID) ([]string, error) {
		return []string{proxyTestGateway.String()}, nil
	}
	h.txDeployments.GetStatusRecordFunc = func(context.Context, gwmodels.Placement) (*gwmodels.DeploymentStatusRecord, error) {
		return &gwmodels.DeploymentStatusRecord{PerformedAt: gwmodels.NewPerformedAt(time.Now())}, nil
	}
	h.deployments.BeginUndeployFunc = func(context.Context, *gorm.DB, gwmodels.Placement) (bool, error) { return true, nil }
	h.deployments.QueueRenderFunc = func(context.Context, *gorm.DB, string, uuid.UUID, []uuid.UUID, string,
		gwrepo.QueueScope,
	) (int64, error) {
		return 0, nil
	}
}

// proxyTestGateway is the gateway the proxied environment's agent is placed on.
var proxyTestGateway = uuid.New()

// newSecretValue is the credential a row hands the repository to store.
func newSecretValue(t *testing.T, row *gwmodels.A2AProxy) string {
	t.Helper()
	require.NotNil(t, row.UpstreamAuthValue, "the row carries a new credential")
	return *row.UpstreamAuthValue
}

func devEnv() *modkit.Environment {
	return &modkit.Environment{ID: proxyTestEnvUUID, Name: "dev"}
}

// proxyWriteCtx holds the proxy's update and delete scopes that card-source writes on a proxied agent need.
func proxyWriteCtx(t *testing.T) context.Context {
	t.Helper()
	return tierCtx(t, gwperm.A2AProxyUpdate, gwperm.A2AProxyDelete)
}

// tierOnlyCtx authorises both tiers but carries no audit recorder.
func tierOnlyCtx() context.Context {
	return tierGrantedOn(context.Background())
}

// A failure to stage the credential is returned before the owning transaction opens.
func TestSetA2AProxyReturnsAStagingFailureBeforeTheTransaction(t *testing.T) {
	h := newProxyHarness(t)
	h.acceptsWrites()
	h.proxies.PrepareUpstreamFunc = func(ctx context.Context, _, _, _ string, _ uuid.UUID, _ string) (context.Context, uuid.UUID, error) {
		return ctx, uuid.Nil, errors.New("vault unavailable")
	}
	value := "s3cret"

	err := h.svc.SetA2AProxy(tierGrantedCtx(t), "org-1", "checkout", "weather", "dev", A2AProxyCreate,
		&gwmodels.A2AProxyAuthUpdate{Header: "X-Upstream-Key", Value: &value})

	require.ErrorContains(t, err, "vault unavailable")
	assert.Empty(t, h.txProxies.LockAgentEnvCalls(), "nothing runs inside the transaction")
	assert.Empty(t, h.txProxies.UpsertCalls())
}

func TestSetA2AProxySwitchesADirectEnvironmentToProxied(t *testing.T) {
	h := newProxyHarness(t)
	h.acceptsWrites()
	value := "s3cret"

	require.NoError(t, h.svc.SetA2AProxy(tierGrantedCtx(t), "org-1", "checkout", "weather", "dev", A2AProxyCreate,
		&gwmodels.A2AProxyAuthUpdate{Header: "X-Upstream-Key", Value: &value}))

	upserted := h.txProxies.UpsertCalls()
	require.Len(t, upserted, 1)
	assert.Equal(t, "X-Upstream-Key", upserted[0].Proxy.UpstreamAuthHeader)
	assert.Equal(t, value, newSecretValue(t, upserted[0].Proxy))
	assert.Equal(t, uuid.MustParse(proxyTestEnvUUID), upserted[0].Proxy.EnvironmentUUID)

	configs := h.txConfigs.CreateIfAbsentCalls()
	require.Len(t, configs, 1)
	assert.True(t, configs[0].Config.EnableApiKeySecurity, "inbound auth defaults on")
	assert.Contains(t, configs[0].Config.CORSAllowHeaders, "A2A-Version")
	assert.Nil(t, configs[0].Config.CardCORSEnabled, "the card inherits the agent's CORS")
	assert.False(t, configs[0].Config.OAuthForwardToken, "a caller's token is not forwarded to a third-party origin")

	require.Len(t, h.txCards.ClearCardCalls(), 1, "the card is parked")
	assert.Empty(t, h.txCards.RequeueCalls(), "and not made due before the gateway has the Agent")

	assert.Empty(t, h.txExposures.UpsertCalls(), "an external agent's record is its proxy row")
}

func TestSetA2AProxyNeedsARegisteredCardURL(t *testing.T) {
	h := newProxyHarness(t)
	h.cards.GetFunc = func(context.Context, string, string, string, string) (*gwmodels.A2AAgentCard, error) {
		return nil, gwrepo.ErrA2AAgentCardNotFound
	}

	err := h.svc.SetA2AProxy(tierGrantedCtx(t), "org-1", "checkout", "weather", "dev", A2AProxyCreate, nil)

	assert.ErrorIs(t, err, gwerr.ErrA2AProxyNeedsCardSource)
	h.assertNothingWritten(t)
}

// A URL the gateway could never front is refused before anything parks the card.
func TestSetA2AProxyRefusesACardURLTheGatewayCannotFront(t *testing.T) {
	h := newProxyHarness(t)
	h.cards.GetFunc = func(context.Context, string, string, string, string) (*gwmodels.A2AAgentCard, error) {
		return &gwmodels.A2AAgentCard{Source: gwmodels.A2AAgentCardSourceExternal, SourceURL: "https://agent.example/card.json"}, nil
	}

	err := h.svc.SetA2AProxy(tierGrantedCtx(t), "org-1", "checkout", "weather", "dev", A2AProxyCreate, nil)

	require.ErrorIs(t, err, gwerr.ErrA2ACardURLNotProxyable)
	assert.Contains(t, err.Error(), "/.well-known/agent-card.json")
	h.assertNothingWritten(t)
}

// A credential on an http origin would cross the network in cleartext, from the control plane and from the gateway.
func TestSetA2AProxyRefusesACredentialForAnHTTPCardURL(t *testing.T) {
	h := newProxyHarness(t)
	h.cardAt("http://agent.example/.well-known/agent-card.json")
	value := "s3cret"

	err := h.svc.SetA2AProxy(tierGrantedCtx(t), "org-1", "checkout", "weather", "dev", A2AProxyCreate,
		&gwmodels.A2AProxyAuthUpdate{Header: "X-Upstream-Key", Value: &value})

	assert.ErrorIs(t, err, gwerr.ErrA2AProxyUpstreamAuthNeedsHTTPS)
	h.assertNothingWritten(t)
}

// Keeping a stored secret behind a header rename is still storing it, so the same rule applies.
func TestSetA2AProxyRefusesToKeepAStoredSecretOnAnHTTPCardURL(t *testing.T) {
	h := newProxyHarness(t)
	h.proxied("X-Old", "b2xk")
	h.cardAt("http://agent.example/.well-known/agent-card.json")

	err := h.svc.SetA2AProxy(tierGrantedCtx(t), "org-1", "checkout", "weather", "dev", A2AProxyUpdate, &gwmodels.A2AProxyAuthUpdate{Header: "X-New"})

	assert.ErrorIs(t, err, gwerr.ErrA2AProxyUpstreamAuthNeedsHTTPS)
	h.assertNothingWritten(t)
}

// Without a credential there is nothing to leak, so an http origin stays allowed.
func TestSetA2AProxyAllowsAnHTTPCardURLWithoutACredential(t *testing.T) {
	h := newProxyHarness(t)
	h.acceptsWrites()
	h.cardAt("http://agent.example/.well-known/agent-card.json")

	require.NoError(t, h.svc.SetA2AProxy(tierGrantedCtx(t), "org-1", "checkout", "weather", "dev", A2AProxyCreate, nil))

	assert.Len(t, h.txProxies.UpsertCalls(), 1)
}

// A create refuses an agent the gateway already proxies, and an update one it does not.
func TestSetA2AProxyModeGuardsCreateAndUpdate(t *testing.T) {
	t.Run("create on a proxied agent", func(t *testing.T) {
		h := newProxyHarness(t)
		h.acceptsWrites()
		h.proxied("X-Key", "b2xk")

		err := h.svc.SetA2AProxy(tierGrantedCtx(t), "org-1", "checkout", "weather", "dev", A2AProxyCreate, nil)

		assert.ErrorIs(t, err, gwerr.ErrA2AProxyExists)
		assert.Empty(t, h.txProxies.UpsertCalls())
	})
	t.Run("update on a direct agent", func(t *testing.T) {
		h := newProxyHarness(t)
		h.acceptsWrites()

		err := h.svc.SetA2AProxy(tierGrantedCtx(t), "org-1", "checkout", "weather", "dev", A2AProxyUpdate, nil)

		assert.ErrorIs(t, err, gwerr.ErrEnvironmentNotProxied)
		assert.Empty(t, h.txProxies.UpsertCalls())
	})
}

// The stored card stays until the fetch after the republish replaces it.
func TestSetA2AProxyUpdatesAProxiedEnvironmentInPlace(t *testing.T) {
	h := newProxyHarness(t)
	h.acceptsWrites()
	h.proxied("X-Old", "b2xk")
	h.txCards.ClearCardFunc = nil
	h.txConfigs.CreateIfAbsentFunc = nil

	require.NoError(t, h.svc.SetA2AProxy(tierGrantedCtx(t), "org-1", "checkout", "weather", "dev", A2AProxyUpdate,
		&gwmodels.A2AProxyAuthUpdate{Header: "X-New"}))

	upserted := h.txProxies.UpsertCalls()
	require.Len(t, upserted, 1)
	assert.Equal(t, "X-New", upserted[0].Proxy.UpstreamAuthHeader)
	assert.Equal(t, "b2xk", upserted[0].Proxy.UpstreamAuthSecret, "a header alone keeps the stored secret")
	assert.Empty(t, h.txExposures.UpsertCalls())
}

func TestSetA2AProxySecretSemantics(t *testing.T) {
	replacement, empty := "n3w", ""
	cases := []struct {
		name       string
		stored     string
		auth       *gwmodels.A2AProxyAuthUpdate
		wantHeader string
		wantSecret string
		wantValue  string
		wantErr    error
	}{
		{name: "omitting auth clears it", stored: "b2xk", auth: nil},
		{
			name: "a header alone keeps the stored secret", stored: "b2xk",
			auth: &gwmodels.A2AProxyAuthUpdate{Header: "X-Key"}, wantHeader: "X-Key", wantSecret: "b2xk",
		},
		{
			name: "a value replaces it", stored: "b2xk",
			auth: &gwmodels.A2AProxyAuthUpdate{Header: "X-Key", Value: &replacement}, wantHeader: "X-Key", wantValue: "n3w",
		},
		{
			name: "an empty value is rejected", stored: "b2xk",
			auth: &gwmodels.A2AProxyAuthUpdate{Header: "X-Key", Value: &empty}, wantErr: gwerr.ErrInvalidUpstreamAuth,
		},
		{
			name: "a header alone needs a stored secret",
			auth: &gwmodels.A2AProxyAuthUpdate{Header: "X-Key"}, wantErr: gwerr.ErrInvalidUpstreamAuth,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newProxyHarness(t)
			h.acceptsWrites()
			h.proxied("X-Key", tc.stored)

			err := h.svc.SetA2AProxy(tierGrantedCtx(t), "org-1", "checkout", "weather", "dev", A2AProxyUpdate, tc.auth)

			if tc.wantErr != nil {
				assert.ErrorIs(t, err, tc.wantErr)
				h.assertNothingWritten(t)
				return
			}
			require.NoError(t, err)
			row := h.txProxies.UpsertCalls()[0].Proxy
			assert.Equal(t, tc.wantHeader, row.UpstreamAuthHeader)
			if tc.wantValue != "" {
				assert.Equal(t, tc.wantValue, newSecretValue(t, row))
				return
			}
			assert.Equal(t, tc.wantSecret, row.UpstreamAuthSecret)
		})
	}
}

func TestValidateA2AUpstreamAuth(t *testing.T) {
	value := func(v string) *string { return &v }
	for _, auth := range []*gwmodels.A2AProxyAuthUpdate{
		nil,
		{Header: "X-Upstream_Key-1"},
		{Header: "X-Key", Value: value(strings.Repeat("a", 8192))},
		{Header: "Authorization", Value: value("Bearer t")},
		{Header: "X-Proxy-Key", Value: value("v")},
	} {
		assert.NoError(t, validateA2AUpstreamAuth(auth))
	}
	for name, auth := range map[string]*gwmodels.A2AProxyAuthUpdate{
		"a header with a space":  {Header: "X Key", Value: value("v")},
		"an empty header":        {Header: "", Value: value("v")},
		"Host":                   {Header: "host", Value: value("v")},
		"Content-Length":         {Header: "content-length", Value: value("v")},
		"Transfer-Encoding":      {Header: "Transfer-Encoding", Value: value("v")},
		"Connection":             {Header: "CONNECTION", Value: value("v")},
		"Upgrade":                {Header: "Upgrade", Value: value("v")},
		"TE":                     {Header: "te", Value: value("v")},
		"Keep-Alive":             {Header: "Keep-Alive", Value: value("v")},
		"Trailer":                {Header: "Trailer", Value: value("v")},
		"a Proxy-* header":       {Header: "proxy-authorization", Value: value("v")},
		"a header alone":         {Header: "Proxy-Connection"},
		"a 256-character header": {Header: strings.Repeat("h", 256), Value: value("v")},
		"an empty value":         {Header: "X-Key", Value: value("")},
		"8194 bytes":             {Header: "X-Key", Value: value(strings.Repeat("é", 4097))},
		"a single quote":         {Header: "X-Key", Value: value("it's")},
		"a carriage return":      {Header: "X-Key", Value: value("a\rb")},
		"a line feed":            {Header: "X-Key", Value: value("a\nb")},
		"a percent sign":         {Header: "X-Key", Value: value("abc%2Fdef")},
		"an escape":              {Header: "X-Key", Value: value("a\x1bb")},
		"a tab":                  {Header: "X-Key", Value: value("a\tb")},
		"a DEL":                  {Header: "X-Key", Value: value("a\x7fb")},
		"a C1 control":           {Header: "X-Key", Value: value("a\u0085b")},
		// The gateway renders {{ }} with secret and env functions.
		"template syntax": {Header: "X-Key", Value: value(`{{ secret "openai" }}`)},
	} {
		t.Run(name, func(t *testing.T) {
			assert.ErrorIs(t, validateA2AUpstreamAuth(auth), gwerr.ErrInvalidUpstreamAuth)
		})
	}
}

func TestA2AProxyOnADirectEnvironmentIsNotFound(t *testing.T) {
	h := newProxyHarness(t)

	_, err := h.svc.GetA2AProxy(tierOnlyCtx(), "org-1", "checkout", "weather", "dev")
	assert.ErrorIs(t, err, gwerr.ErrEnvironmentNotProxied)
	assert.ErrorIs(t, h.svc.DeleteA2AProxy(tierGrantedCtx(t), "org-1", "checkout", "weather", "dev"), gwerr.ErrEnvironmentNotProxied)
	assert.ErrorIs(t, h.svc.RefreshA2AProxy(tierGrantedCtx(t), "org-1", "checkout", "weather", "dev"), gwerr.ErrEnvironmentNotProxied)
	h.assertNothingWritten(t)
}

// Every transition takes the environment's lock before reading the proxy row, so concurrent ones
// serialise instead of acting on a stale read or deadlocking on row locks taken in different orders.
func TestA2AProxyTransitionsLockBeforeReadingTheProxy(t *testing.T) {
	calls := map[string]func(h *proxyHarness) error{
		"set": func(h *proxyHarness) error {
			return h.svc.SetA2AProxy(tierGrantedCtx(t), "org-1", "checkout", "weather", "dev", A2AProxyCreate, nil)
		},
		"delete": func(h *proxyHarness) error {
			h.proxied("", "")
			return h.svc.DeleteA2AProxy(tierGrantedCtx(t), "org-1", "checkout", "weather", "dev")
		},
		"refresh": func(h *proxyHarness) error {
			h.proxied("", "")
			return h.svc.RefreshA2AProxy(tierGrantedCtx(t), "org-1", "checkout", "weather", "dev")
		},
		"card source stored": func(h *proxyHarness) error {
			h.proxied("", "")
			return h.svc.StoreCardSource(proxyWriteCtx(t), externalAgent(), "org-1", "checkout", devEnv(),
				"https://agent.example/v2/.well-known/agent-card.json")
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			h := newProxyHarness(t)
			h.acceptsWrites()

			require.NoError(t, call(h))

			require.NotEmpty(t, h.steps)
			assert.Equal(t, []string{"lock", "read-proxy"}, h.steps[:2])
			assert.Empty(t, h.proxies.GetByEnvUUIDCalls(), "the proxy row is never read outside the lock")
		})
	}
}

// On a direct environment the URL is stored as is, under the same lock a switch to proxied takes.
func TestStoreCardSourceQueuesADirectEnvironmentsURL(t *testing.T) {
	h := newProxyHarness(t)
	h.acceptsWrites()
	const url = "https://agent.example/card.json" // fine to fetch directly, though the gateway could not front it

	require.NoError(t, h.svc.StoreCardSource(context.Background(), externalAgent(), "org-1", "checkout", devEnv(), url))

	written := h.txCards.EnqueueCalls()
	require.Len(t, written, 1)
	assert.Equal(t, url, written[0].Card.SourceURL)
	assert.Equal(t, gwmodels.A2AAgentCardSourceExternal, written[0].Card.Source)
	assert.Equal(t, "dev", written[0].Card.EnvironmentName)
	assert.Equal(t, uuid.MustParse(proxyTestEnvUUID), written[0].Card.EnvironmentUUID)
	assert.Empty(t, h.txCards.ClearCardCalls(), "the card is fetched from the origin, not parked")
	assert.Empty(t, h.txExposures.UpsertCalls())
}

// A proxied environment reports what the user is shown for its artifact's row on the ingress gateway.
func TestGetA2AProxyReportsItsDeploymentStatus(t *testing.T) {
	due := time.Now()
	for name, tc := range map[string]struct {
		row  gwmodels.DeploymentStatusRecord
		want gwmodels.UserStatus
	}{
		"waiting for its first render": {
			gwmodels.DeploymentStatusRecord{
				Status: gwmodels.DeploymentStatusPending, StatusDesired: gwmodels.DeploymentStatusDeployed,
				NextAttemptAt: &due, RenderReason: "the origin's card can't be fetched",
			},
			gwmodels.UserStatus{Status: gwmodels.DeploymentStatusDeploying, Reason: "the origin's card can't be fetched"},
		},
		"deploying": {
			gwmodels.DeploymentStatusRecord{Status: gwmodels.DeploymentStatusDeploying, StatusDesired: gwmodels.DeploymentStatusDeployed},
			gwmodels.UserStatus{Status: gwmodels.DeploymentStatusDeploying},
		},
		"deployed": {
			gwmodels.DeploymentStatusRecord{Status: gwmodels.DeploymentStatusDeployed, StatusDesired: gwmodels.DeploymentStatusDeployed},
			gwmodels.UserStatus{Status: gwmodels.DeploymentStatusDeployed},
		},
		"failed": {
			gwmodels.DeploymentStatusRecord{
				Status: gwmodels.DeploymentStatusFailed, StatusDesired: gwmodels.DeploymentStatusDeployed,
				StatusReason: "DEPLOYMENT_TIMEOUT",
			},
			gwmodels.UserStatus{Status: gwmodels.DeploymentStatusFailed, Reason: "DEPLOYMENT_TIMEOUT"},
		},
		"undeploying": {
			gwmodels.DeploymentStatusRecord{Status: gwmodels.DeploymentStatusUndeploying, StatusDesired: gwmodels.DeploymentStatusUndeployed},
			gwmodels.UserStatus{Status: gwmodels.DeploymentStatusUndeploying},
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newProxyHarness(t)
			h.proxied("X-Key", "c2VjcmV0")
			h.gateways.ListWithFiltersFunc = func(f gwrepo.GatewayFilterOptions) ([]*gwmodels.Gateway, error) {
				require.NotNil(t, f.EnvironmentID)
				assert.Equal(t, proxyTestEnvUUID, *f.EnvironmentID)
				return []*gwmodels.Gateway{{Vhost: "agents.example.com", GatewayFunctionalityType: gwmodels.GatewayRoleIngress}}, nil
			}
			h.deployments.StatusRecordsFunc = func(_ context.Context, ouID string, artifactUUID uuid.UUID) ([]gwmodels.DeploymentStatusRecord, error) {
				assert.Equal(t, "org-1", ouID)
				assert.Equal(t, h.artifactUUID, artifactUUID)
				row := tc.row
				row.GatewayUUID = proxyTestGateway
				return []gwmodels.DeploymentStatusRecord{row}, nil
			}

			got, err := h.svc.GetA2AProxy(tierOnlyCtx(), "org-1", "checkout", "weather", "dev")

			require.NoError(t, err)
			assert.Equal(t, "weather", got.AgentName)
			assert.Equal(t, tc.want.Status, got.Status)
			assert.Equal(t, tc.want.Reason, got.StatusReason)
			assert.Equal(t, "X-Key", got.UpstreamAuthHeader)
			assert.Equal(t, "https://agents.example.com/weather", got.GatewayURL)
			require.Len(t, h.proxies.GetByEnvUUIDCalls(), 1)
			assert.Equal(t, uuid.MustParse(proxyTestEnvUUID), h.proxies.GetByEnvUUIDCalls()[0].EnvironmentUUID)
			assert.Empty(t, h.proxies.GetCalls(), "the name-keyed lookup is not used")
		})
	}
}

// The bootstrap job maps the ingress gateway after the environment exists. Until then nothing is placed and there
// is no URL to show: the environment reports that it has no gateway.
func TestGetA2AProxyWithoutAnIngressGatewayReportsNoGateway(t *testing.T) {
	h := newProxyHarness(t)
	h.proxied("", "")
	h.deployments.StatusRecordsFunc = func(context.Context, string, uuid.UUID) ([]gwmodels.DeploymentStatusRecord, error) {
		return nil, nil
	}

	got, err := h.svc.GetA2AProxy(tierOnlyCtx(), "org-1", "checkout", "weather", "dev")

	require.NoError(t, err)
	assert.Empty(t, got.GatewayURL)
	assert.Equal(t, gwmodels.DeploymentStatusUndeployed, got.Status)
	assert.Equal(t, "no gateway in this environment", got.StatusReason)
}

// With a gateway mapped but no row yet, the placement pass still owes the environment its deploy.
func TestGetA2AProxyNotYetPlacedIsDeploying(t *testing.T) {
	h := newProxyHarness(t)
	h.proxied("", "")
	h.gateways.ListWithFiltersFunc = func(gwrepo.GatewayFilterOptions) ([]*gwmodels.Gateway, error) {
		return []*gwmodels.Gateway{{Vhost: "agents.example.com", GatewayFunctionalityType: gwmodels.GatewayRoleIngress}}, nil
	}
	h.deployments.StatusRecordsFunc = func(context.Context, string, uuid.UUID) ([]gwmodels.DeploymentStatusRecord, error) {
		return nil, nil
	}

	got, err := h.svc.GetA2AProxy(tierOnlyCtx(), "org-1", "checkout", "weather", "dev")

	require.NoError(t, err)
	assert.Equal(t, gwmodels.DeploymentStatusDeploying, got.Status)
	assert.NotEmpty(t, got.StatusReason)
}

func TestGetA2AProxyReportsAGatewayLookupFailure(t *testing.T) {
	h := newProxyHarness(t)
	h.proxied("", "")
	h.gateways.ListWithFiltersFunc = func(gwrepo.GatewayFilterOptions) ([]*gwmodels.Gateway, error) {
		return nil, assert.AnError
	}

	_, err := h.svc.GetA2AProxy(tierOnlyCtx(), "org-1", "checkout", "weather", "dev")

	assert.ErrorIs(t, err, assert.AnError)
}

// The artifact, and the API keys bound to it, survive a switch to direct: the gateway is told to
// undeploy, which keeps the Agent's keys, not to delete, which drops them.
func TestDeleteA2AProxySwitchesOnlyThatEnvironmentToDirect(t *testing.T) {
	h := newProxyHarness(t)
	h.acceptsWrites()
	h.proxied("X-Key", "c2VjcmV0")
	// h.artifacts.DeleteFunc is nil: deleting the artifact would panic.

	require.NoError(t, h.svc.DeleteA2AProxy(tierGrantedCtx(t), "org-1", "checkout", "weather", "dev"))

	undeploys := h.deployments.BeginUndeployCalls()
	require.Len(t, undeploys, 1, "the agent is undeployed from its gateway, before the proxy row goes")
	assert.Equal(t, h.artifactUUID, undeploys[0].Placement.ArtifactUUID)
	assert.Equal(t, proxyTestGateway, undeploys[0].Placement.GatewayUUID)
	assert.Same(t, txSentinel, undeploys[0].Tx)
	exposures := h.txExposures.DeleteForAgentEnvCalls()
	require.Len(t, exposures, 1)
	assert.Equal(t, uuid.MustParse(proxyTestEnvUUID), exposures[0].EnvironmentUUID)
	require.Len(t, h.txProxies.DeleteCalls(), 1)
	require.Len(t, h.txCards.ClearCardCalls(), 1, "the gateway's card goes")
	require.Len(t, h.txCards.RequeueCalls(), 1, "and the origin's is fetched directly")
	require.Len(t, h.hub.published, 1, "the undeploy event is written in the transaction")
	assert.Same(t, txSentinel, h.hub.txs[0])
	assert.Equal(t, h.artifactUUID.String(), undeployedAgentID(t, h.hub.published[0]))
}

func TestRefreshA2AProxyNeverRequeuesTheCard(t *testing.T) {
	h := newProxyHarness(t)
	h.proxied("", "")
	// No card write is wired: a Requeue would un-park the card before the gateway has the Agent.

	require.NoError(t, h.svc.RefreshA2AProxy(tierGrantedCtx(t), "org-1", "checkout", "weather", "dev"))

	assert.Empty(t, h.txExposures.UpsertCalls())
}

func TestSetA2AProxyRejectsAnInternalAgent(t *testing.T) {
	cases := map[string]*modkit.Agent{
		"an internal A2A agent": {
			Name: "weather", ProjectName: "checkout", Provisioning: "internal",
		},
		"an internal non-A2A agent": {
			Name: "weather", ProjectName: "checkout", Provisioning: "internal",
		},
	}
	for name, agent := range cases {
		t.Run(name, func(t *testing.T) {
			h := newProxyHarness(t)
			h.oc.GetAgentFunc = func(context.Context, string, string, string) (*modkit.Agent, error) { return agent, nil }
			assert.ErrorIs(t, h.svc.SetA2AProxy(tierGrantedCtx(t), "org-1", "checkout", "weather", "dev", A2AProxyCreate, nil), gwerr.ErrA2AProxyAgentNotExternal)
		})
	}
}

func TestSetA2AProxyEnforcesTheEnvironmentTier(t *testing.T) {
	h := newProxyHarness(t)
	h.oc.GetEnvironmentFunc = func(_ context.Context, _, name string) (*modkit.Environment, error) {
		return &modkit.Environment{ID: proxyTestEnvUUID, Name: name, IsProduction: true}, nil
	}
	err := h.svc.SetA2AProxy(tierCtx(t, gwperm.DeployNonProduction), "org-1", "checkout", "weather", "prod", A2AProxyCreate, nil)
	assert.ErrorIs(t, err, httpx.ErrForbidden)
	assert.Zero(t, h.transactions)
}

// The agent deletion that ran first could not see these writes, so the request removes them itself.
func TestSetA2AProxyDropsItsWritesWhenTheAgentIsDeletedMeanwhile(t *testing.T) {
	h := newProxyHarness(t)
	h.acceptsWrites()
	h.artifacts.DeleteFunc = func(*gorm.DB, string) error { return nil }
	lookups := 0
	h.oc.GetAgentFunc = func(context.Context, string, string, string) (*modkit.Agent, error) {
		lookups++
		if lookups == 1 {
			return externalAgent(), nil
		}
		return nil, gwerr.ErrAgentNotFound
	}

	err := h.svc.SetA2AProxy(tierGrantedCtx(t), "org-1", "checkout", "weather", "dev", A2AProxyCreate, nil)

	assert.ErrorIs(t, err, gwerr.ErrAgentNotFound)
	assert.Len(t, h.artifacts.DeleteCalls(), 1)
	assert.Len(t, h.txProxies.DeleteCalls(), 1)
	assert.Len(t, h.txCards.DeleteForAgentEnvCalls(), 1, "the card row the proxy service may have written goes too")
	require.NotEmpty(t, h.hub.published)
	last := h.hub.published[len(h.hub.published)-1]
	assert.Equal(t, "agent.deleted", string(last.EventType), "the artifact's delete event is written with the delete")
}

// A write the agent-gone check rolls back is reported as the failure it is, so the route's record says it did not persist.
func TestSetA2AProxyReportsTheRollbackWhenTheAgentIsDeletedMeanwhile(t *testing.T) {
	h := newProxyHarness(t)
	h.acceptsWrites()
	h.artifacts.DeleteFunc = func(*gorm.DB, string) error { return nil }
	lookups := 0
	h.oc.GetAgentFunc = func(context.Context, string, string, string) (*modkit.Agent, error) {
		lookups++
		if lookups == 1 {
			return externalAgent(), nil
		}
		return nil, gwerr.ErrAgentNotFound
	}
	err := h.svc.SetA2AProxy(tierGrantedCtx(t), "org-1", "checkout", "weather", "dev", A2AProxyCreate, nil)

	require.ErrorIs(t, err, gwerr.ErrAgentNotFound)
}

// The write has committed, so a lookup failure in the agent-gone check is logged, not turned into a 500.
func TestSetA2AProxyKeepsACommittedWriteWhenTheAgentCheckFails(t *testing.T) {
	h := newProxyHarness(t)
	h.acceptsWrites()
	lookups := 0
	h.oc.GetAgentFunc = func(context.Context, string, string, string) (*modkit.Agent, error) {
		lookups++
		if lookups == 1 {
			return externalAgent(), nil
		}
		return nil, assert.AnError
	}
	err := h.svc.SetA2AProxy(tierGrantedCtx(t), "org-1", "checkout", "weather", "dev", A2AProxyCreate, nil)

	require.NoError(t, err)
	assert.Len(t, h.txProxies.UpsertCalls(), 1)
	assert.Empty(t, h.txProxies.DeleteCalls(), "nothing is torn down on an unanswered check")
}

// The URL write, the parking and the republish are one transaction: the row is never due in between.
// With no stored secret the URL may move to another origin.
func TestStoreCardSourceStoresTheURLParksTheCardAndRepublishes(t *testing.T) {
	h := newProxyHarness(t)
	h.acceptsWrites()
	h.proxied("", "")
	newURL := "https://other.example/.well-known/agent-card.json"

	require.NoError(t, h.svc.StoreCardSource(proxyWriteCtx(t), externalAgent(), "org-1", "checkout", devEnv(), newURL))

	written := h.txCards.EnqueueCalls()
	require.Len(t, written, 1, "the URL is written inside the transaction, never on the plain repo")
	assert.Equal(t, newURL, written[0].Card.SourceURL)
	assert.Equal(t, gwmodels.A2AAgentCardSourceExternal, written[0].Card.Source)
	assert.Equal(t, uuid.MustParse(proxyTestEnvUUID), written[0].Card.EnvironmentUUID)
	assert.Len(t, h.txCards.ClearCardCalls(), 1)
	assert.Empty(t, h.txExposures.UpsertCalls())
	assert.Empty(t, h.txCards.RequeueCalls())
	assert.Equal(t, 1, h.transactions)
}

func TestStoreCardSourceRefusesACardURLTheGatewayCannotFront(t *testing.T) {
	for name, newURL := range map[string]string{
		"another path": "https://agent.example/card.json",
		"a query":      "https://agent.example/.well-known/agent-card.json?v=1",
	} {
		t.Run(name, func(t *testing.T) {
			h := newProxyHarness(t)
			h.proxied("", "")

			err := h.svc.StoreCardSource(proxyWriteCtx(t), externalAgent(), "org-1", "checkout", devEnv(), newURL)

			require.ErrorIs(t, err, gwerr.ErrA2ACardURLNotProxyable)
			h.assertNothingWritten(t)
		})
	}
}

// The stored secret is sent to whatever the card URL names, so it may not follow the URL to another origin.
func TestStoreCardSourceRefusesToMoveAStoredSecretToAnotherOrigin(t *testing.T) {
	for name, newURL := range map[string]string{
		"another host":   "https://attacker.example/.well-known/agent-card.json",
		"another scheme": "http://agent.example/.well-known/agent-card.json",
		"another port":   "https://agent.example:8443/.well-known/agent-card.json",
	} {
		t.Run(name, func(t *testing.T) {
			h := newProxyHarness(t)
			h.proxied("X-Key", "c2VjcmV0")

			err := h.svc.StoreCardSource(proxyWriteCtx(t), externalAgent(), "org-1", "checkout", devEnv(), newURL)

			require.ErrorIs(t, err, gwerr.ErrA2AProxyOriginChangeNeedsAuthReset)
			assert.Len(t, h.txProxies.GetByEnvUUIDCalls(), 1, "the proxy is read inside the transaction")
			assert.Len(t, h.txCards.GetCalls(), 1, "the registered URL is read inside the transaction")
			assert.Empty(t, h.txCards.EnqueueCalls())
			assert.Empty(t, h.txCards.ClearCardCalls())
			assert.Empty(t, h.txExposures.UpsertCalls())
			assert.Empty(t, h.artifacts.CreateCalls())
		})
	}
}

func TestStoreCardSourceRefusesWhenNoRegisteredURLVouchesForTheSecret(t *testing.T) {
	h := newProxyHarness(t)
	h.proxied("X-Key", "c2VjcmV0")
	h.cards.GetFunc = func(context.Context, string, string, string, string) (*gwmodels.A2AAgentCard, error) {
		return nil, gwrepo.ErrA2AAgentCardNotFound
	}

	err := h.svc.StoreCardSource(proxyWriteCtx(t), externalAgent(), "org-1", "checkout", devEnv(),
		"https://agent.example/.well-known/agent-card.json")

	require.ErrorIs(t, err, gwerr.ErrA2AProxyOriginChangeNeedsAuthReset)
	assert.Empty(t, h.txCards.EnqueueCalls())
}

func TestStoreCardSourceKeepsTheSecretOnTheSameOrigin(t *testing.T) {
	h := newProxyHarness(t)
	h.acceptsWrites()
	h.proxied("X-Key", "c2VjcmV0")
	newURL := "https://AGENT.example:443/v2/.well-known/agent-card.json"

	require.NoError(t, h.svc.StoreCardSource(proxyWriteCtx(t), externalAgent(), "org-1", "checkout", devEnv(), newURL))

	written := h.txCards.EnqueueCalls()
	require.Len(t, written, 1)
	assert.Equal(t, newURL, written[0].Card.SourceURL)
	assert.Empty(t, h.txExposures.UpsertCalls())
}

func TestRemoveCardSourceTearsDownAndDeletesTheCard(t *testing.T) {
	h := newProxyHarness(t)
	h.acceptsWrites()
	h.proxied("X-Key", "c2VjcmV0")

	require.NoError(t, h.svc.RemoveCardSource(proxyWriteCtx(t), externalAgent(), "org-1", "checkout", devEnv()))

	assert.Len(t, h.txCards.DeleteForAgentEnvCalls(), 1)
	assert.Empty(t, h.txCards.RequeueCalls())
	assert.Len(t, h.txProxies.DeleteCalls(), 1)
}

// Removing the source of a direct environment just deletes its card row, with no proxy to audit.
func TestRemoveCardSourceOnADirectEnvironmentDeletesTheCard(t *testing.T) {
	h := newProxyHarness(t)
	h.acceptsWrites()

	require.NoError(t, h.svc.RemoveCardSource(context.Background(), externalAgent(), "org-1", "checkout", devEnv()))

	deleted := h.txCards.DeleteForAgentEnvCalls()
	require.Len(t, deleted, 1)
	assert.Equal(t, "dev", deleted[0].EnvironmentName)
	assert.Empty(t, h.txProxies.DeleteCalls())
}

func TestRefreshCardSource(t *testing.T) {
	t.Run("a direct environment requeues the row in place", func(t *testing.T) {
		h := newProxyHarness(t)
		h.acceptsWrites()

		require.NoError(t, h.svc.RefreshCardSource(context.Background(), externalAgent(), "org-1", "checkout", devEnv()))

		requeued := h.txCards.RequeueCalls()
		require.Len(t, requeued, 1, "update-only, so a removed row is not recreated")
		assert.Equal(t, "dev", requeued[0].EnvironmentName)
		assert.Empty(t, h.txExposures.UpsertCalls())
	})
	t.Run("a direct environment needs a registered source", func(t *testing.T) {
		h := newProxyHarness(t)
		h.txCards.RequeueFunc = func(context.Context, string, string, string, string) error {
			return gwrepo.ErrA2AAgentCardNotFound
		}

		err := h.svc.RefreshCardSource(context.Background(), externalAgent(), "org-1", "checkout", devEnv())

		assert.ErrorIs(t, err, gwerr.ErrAgentCardNotFound)
	})
	t.Run("a proxied environment republishes and leaves the card parked", func(t *testing.T) {
		h := newProxyHarness(t)
		h.acceptsWrites()
		h.proxied("", "")

		require.NoError(t, h.svc.RefreshCardSource(context.Background(), externalAgent(), "org-1", "checkout", devEnv()))

		assert.Empty(t, h.txExposures.UpsertCalls())
		assert.Empty(t, h.txCards.RequeueCalls(), "a requeue would un-park the card before the gateway has the Agent")
	})
}

func TestSetA2AProxyRejectsAnAgentFromAnotherProject(t *testing.T) {
	h := newProxyHarness(t)
	h.oc.GetAgentFunc = func(context.Context, string, string, string) (*modkit.Agent, error) {
		agent := externalAgent()
		agent.ProjectName = "other"
		return agent, nil
	}
	err := h.svc.SetA2AProxy(tierGrantedCtx(t), "org-1", "checkout", "weather", "dev", A2AProxyCreate, nil)
	assert.ErrorIs(t, err, gwerr.ErrAgentNotFound)
	assert.Zero(t, h.transactions)
}

// listHarness lists cart (header X-Key) and weather in checkout, beside rows of another project and of a gone agent.
func listHarness(t *testing.T, weatherRowAgent uuid.UUID) *proxyHarness {
	t.Helper()
	h := newProxyHarness(t)
	cartID := uuid.MustParse("0198c0de-0000-7000-8000-0000000000c1")
	h.oc.GetProjectFunc = func(context.Context, string, string) (*modkit.Project, error) {
		return &modkit.Project{ID: "proj-1", Name: "checkout"}, nil
	}
	h.oc.ListAgentsFunc = func(_ context.Context, orgID, projectID string) ([]modkit.Agent, error) {
		assert.Equal(t, "org-1", orgID)
		assert.Equal(t, "proj-1", projectID)
		cart := *externalAgent()
		cart.ID, cart.Name = cartID.String(), "cart"
		return []modkit.Agent{cart, *externalAgent()}, nil
	}
	h.oc.GetAgentFunc = func(context.Context, string, string, string) (*modkit.Agent, error) {
		t.Error("the list reads the project's agents once, never one by one")
		return nil, modkit.ErrNotFound
	}
	h.proxies.ListForEnvironmentFunc = func(_ context.Context, ouID string, envUUID uuid.UUID) ([]gwmodels.A2AProxy, error) {
		assert.Equal(t, "org-1", ouID)
		assert.Equal(t, uuid.MustParse(proxyTestEnvUUID), envUUID)
		return []gwmodels.A2AProxy{
			{ProjectName: "billing", AgentName: "invoices"},
			{ProjectName: "checkout", AgentName: "cart", AgentUUID: &cartID, UpstreamAuthHeader: "X-Key"},
			{ProjectName: "checkout", AgentName: "weather", AgentUUID: &weatherRowAgent},
			{ProjectName: "", AgentName: ""},
		}, nil
	}
	h.gateways.ListWithFiltersFunc = func(gwrepo.GatewayFilterOptions) ([]*gwmodels.Gateway, error) {
		return []*gwmodels.Gateway{{Vhost: "agents.example.com", GatewayFunctionalityType: gwmodels.GatewayRoleIngress}}, nil
	}
	h.deployments.StatusRecordsFunc = func(context.Context, string, uuid.UUID) ([]gwmodels.DeploymentStatusRecord, error) {
		return []gwmodels.DeploymentStatusRecord{}, nil
	}
	return h
}

// The list keeps the project's rows, pages them by agent name and leaves out a row whose agent is gone.
func TestListA2AProxiesPagesTheProjectsProxies(t *testing.T) {
	h := listHarness(t, uuid.MustParse(externalAgent().ID))

	page, total, err := h.svc.ListA2AProxies(tierOnlyCtx(), "org-1", "checkout", "dev", 1, 0)

	require.NoError(t, err)
	assert.Equal(t, 2, total)
	require.Len(t, page, 1)
	assert.Equal(t, "X-Key", page[0].UpstreamAuthHeader)

	page, total, err = h.svc.ListA2AProxies(tierOnlyCtx(), "org-1", "checkout", "dev", 20, 1)

	require.NoError(t, err)
	assert.Equal(t, 2, total)
	require.Len(t, page, 1)
	assert.Equal(t, "weather", page[0].AgentName)

	page, total, err = h.svc.ListA2AProxies(tierOnlyCtx(), "org-1", "checkout", "dev", 20, 5)

	require.NoError(t, err)
	assert.Equal(t, 2, total)
	assert.Empty(t, page)
}

// An offset near the int limit must not wrap the page bounds.
func TestListA2AProxiesTakesAHugeOffset(t *testing.T) {
	h := listHarness(t, uuid.MustParse(externalAgent().ID))

	page, total, err := h.svc.ListA2AProxies(tierOnlyCtx(), "org-1", "checkout", "dev", 20, math.MaxInt)

	require.NoError(t, err)
	assert.Equal(t, 2, total)
	assert.Empty(t, page)
}

// A row whose agent was deleted and re-created under its name since is not the new agent's proxy.
func TestListA2AProxiesSkipsARowOfAReCreatedAgent(t *testing.T) {
	h := listHarness(t, uuid.MustParse("0198c0de-0000-7000-8000-0000000000ff"))

	page, _, err := h.svc.ListA2AProxies(tierOnlyCtx(), "org-1", "checkout", "dev", 20, 0)

	require.NoError(t, err)
	require.Len(t, page, 1)
	assert.Equal(t, "cart", page[0].AgentName)
}

// A stale row ahead of a live one takes no page slot and is not counted.
func TestListA2AProxiesPagesOnlyLiveRows(t *testing.T) {
	h := listHarness(t, uuid.MustParse(externalAgent().ID))
	stale, weatherID := uuid.MustParse("0198c0de-0000-7000-8000-0000000000ff"), uuid.MustParse(externalAgent().ID)
	h.proxies.ListForEnvironmentFunc = func(context.Context, string, uuid.UUID) ([]gwmodels.A2AProxy, error) {
		return []gwmodels.A2AProxy{
			{ProjectName: "checkout", AgentName: "cart", AgentUUID: &stale},
			{ProjectName: "checkout", AgentName: "weather", AgentUUID: &weatherID},
		}, nil
	}

	page, total, err := h.svc.ListA2AProxies(tierOnlyCtx(), "org-1", "checkout", "dev", 1, 0)

	require.NoError(t, err)
	assert.Equal(t, 1, total)
	require.Len(t, page, 1)
	assert.Equal(t, "weather", page[0].AgentName)
}

// An agent deleted after the rows were read drops out of the list instead of failing it.
func TestListA2AProxiesSkipsADeletedAgent(t *testing.T) {
	h := listHarness(t, uuid.MustParse(externalAgent().ID))
	h.oc.ListAgentsFunc = func(context.Context, string, string) ([]modkit.Agent, error) {
		return []modkit.Agent{*externalAgent()}, nil
	}

	page, total, err := h.svc.ListA2AProxies(tierOnlyCtx(), "org-1", "checkout", "dev", 20, 0)

	require.NoError(t, err)
	assert.Equal(t, 1, total)
	require.Len(t, page, 1)
	assert.Equal(t, "weather", page[0].AgentName)
}

// Any other lookup failure still fails the list.
func TestListA2AProxiesFailsOnALookupError(t *testing.T) {
	h := listHarness(t, uuid.MustParse(externalAgent().ID))
	h.oc.ListAgentsFunc = func(context.Context, string, string) ([]modkit.Agent, error) {
		return nil, errors.New("core unavailable")
	}

	_, _, err := h.svc.ListA2AProxies(tierOnlyCtx(), "org-1", "checkout", "dev", 20, 0)

	assert.ErrorContains(t, err, "core unavailable")
}

func TestListA2AProxiesRefusesAnUnknownProject(t *testing.T) {
	h := newProxyHarness(t)
	h.oc.GetProjectFunc = func(context.Context, string, string) (*modkit.Project, error) {
		return nil, modkit.ErrNotFound
	}

	_, _, err := h.svc.ListA2AProxies(tierOnlyCtx(), "org-1", "nope", "dev", 20, 0)

	assert.ErrorIs(t, err, gwerr.ErrProjectNotFound)
}

// Re-pointing a proxied agent's card URL changes the proxy, so the agent permissions alone are not enough.
func TestStoreCardSourceOnAProxiedAgentNeedsTheProxyUpdateScope(t *testing.T) {
	for name, scopes := range map[string][]rbac.Permission{
		"no proxy scope":    {gwperm.DeployNonProduction},
		"only delete scope": {gwperm.DeployNonProduction, gwperm.A2AProxyDelete},
	} {
		t.Run(name, func(t *testing.T) {
			h := newProxyHarness(t)
			h.acceptsWrites()
			h.proxied("", "")

			err := h.svc.StoreCardSource(tierCtx(t, scopes...), externalAgent(), "org-1", "checkout", devEnv(),
				"https://agent.example/v2/.well-known/agent-card.json")

			require.ErrorIs(t, err, httpx.ErrForbidden)
			assert.Contains(t, err.Error(), gwperm.Scope(gwperm.A2AProxyUpdate))
			h.assertNothingWritten(t)
		})
	}
}

// Removing a proxied agent's card URL also removes its proxy, so it needs the proxy's delete scope.
func TestRemoveCardSourceOnAProxiedAgentNeedsTheProxyDeleteScope(t *testing.T) {
	for name, scopes := range map[string][]rbac.Permission{
		"no proxy scope":    {gwperm.DeployNonProduction},
		"only update scope": {gwperm.DeployNonProduction, gwperm.A2AProxyUpdate},
	} {
		t.Run(name, func(t *testing.T) {
			h := newProxyHarness(t)
			h.acceptsWrites()
			h.proxied("X-Key", "c2VjcmV0")

			err := h.svc.RemoveCardSource(tierCtx(t, scopes...), externalAgent(), "org-1", "checkout", devEnv())

			require.ErrorIs(t, err, httpx.ErrForbidden)
			assert.Contains(t, err.Error(), gwperm.Scope(gwperm.A2AProxyDelete))
			h.assertNothingWritten(t)
		})
	}
}

// Reading one proxy needs only the read permission the route checks, like the list: no deploy tier.
func TestGetA2AProxyNeedsNoDeployTier(t *testing.T) {
	h := newProxyHarness(t)
	h.proxied("", "")
	h.oc.GetEnvironmentFunc = func(_ context.Context, _, name string) (*modkit.Environment, error) {
		return &modkit.Environment{ID: proxyTestEnvUUID, Name: name, IsProduction: true}, nil
	}
	h.deployments.StatusRecordsFunc = func(context.Context, string, uuid.UUID) ([]gwmodels.DeploymentStatusRecord, error) {
		return []gwmodels.DeploymentStatusRecord{}, nil
	}

	_, err := h.svc.GetA2AProxy(tierCtx(t), "org-1", "checkout", "weather", "prod")

	require.NoError(t, err)
}

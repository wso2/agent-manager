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

package gwrepo

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/db/dbtest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsecret"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// A multi-provider proxy keeps each additional provider's key in its own secret, and its additional providers are
// in use while it routes to them: the provider delete guard sees them as it sees the primary.
func TestLLMProxyAdditionalProvidersLifecycle(t *testing.T) {
	gdb := db.GetDB()
	ctx := context.Background()
	secrets := gwtest.NewSecrets()
	proxies := NewLLMProxyRepo(gdb, secrets)
	providers := NewLLMProviderRepo(gdb, nil)
	ou := newOrg(t)
	project := dbtest.Project(t, gdb, ou, "route-"+uuid.NewString()[:8])
	primary := gwtest.LLMProvider(t, gdb, ou, "primary-"+uuid.NewString()[:8])
	extraA := gwtest.LLMProvider(t, gdb, ou, "extra-a-"+uuid.NewString()[:8])
	extraB := gwtest.LLMProvider(t, gdb, ou, "extra-b-"+uuid.NewString()[:8])

	additional := func(id uuid.UUID, key string) gwmodels.LLMProxyAdditionalProvider {
		authType, header := gwmodels.AuthTypeAPIKey, "X-API-Key"
		return gwmodels.LLMProxyAdditionalProvider{
			ProviderUUID: id.String(), Handle: "h-" + id.String()[:8],
			Auth: &gwmodels.UpstreamAuth{Type: &authType, Header: &header, Value: &key},
		}
	}
	inUse := func(id uuid.UUID) bool {
		t.Helper()
		has, err := providers.HasAssociatedProxies(ctx, id)
		require.NoError(t, err)
		_, users, err := LLMProxiesUsing(gdb, ou, id.String(), 10)
		require.NoError(t, err)
		assert.Equal(t, has, users > 0, "the guard and the listing agree")
		return has
	}
	secretOf := func(proxyID, providerID uuid.UUID) (string, error) {
		return secrets.Get(ctx, ou, gwsecret.LLMProxyProvider(proxyID, providerID.String()))
	}

	handle := "routed-" + uuid.NewString()[:8]
	proxy := &gwmodels.LLMProxy{ProjectUUID: project, ProviderUUID: primary, Configuration: gwmodels.LLMProxyConfig{
		Provider:            primary.String(),
		AdditionalProviders: []gwmodels.LLMProxyAdditionalProvider{additional(extraA, "key-a")},
	}}
	require.NoError(t, proxies.Create(ctx, proxy, handle, "routed", "v1", ou))

	// The key is sealed: the row keeps only its reference.
	stored, err := proxies.GetByIDCtx(ctx, handle, ou)
	require.NoError(t, err)
	require.Len(t, stored.Configuration.AdditionalProviders, 1)
	auth := stored.Configuration.AdditionalProviders[0].Auth
	assert.Nil(t, auth.Value)
	require.NotNil(t, auth.SecretRef)
	assert.Equal(t, gwsecret.LLMProxyProvider(proxy.UUID, extraA.String()), *auth.SecretRef)
	value, err := secretOf(proxy.UUID, extraA)
	require.NoError(t, err)
	assert.Equal(t, "key-a", value)
	assert.True(t, inUse(extraA))
	assert.False(t, inUse(extraB))

	// Routing to B instead of A frees A and deletes its key; A's stored reference is not carried along.
	stored.Configuration.AdditionalProviders = []gwmodels.LLMProxyAdditionalProvider{additional(extraB, "key-b")}
	require.NoError(t, proxies.Update(ctx, stored, handle, ou))
	assert.False(t, inUse(extraA))
	assert.True(t, inUse(extraB))
	_, err = secretOf(proxy.UUID, extraA)
	assert.Error(t, err, "a dropped provider's key is deleted")

	// Deleting the proxy frees every provider it routed to, with their keys.
	require.NoError(t, proxies.Delete(handle, ou))
	assert.False(t, inUse(extraB))
	assert.False(t, inUse(primary))
	_, err = secretOf(proxy.UUID, extraB)
	assert.Error(t, err)
}

// An update that keeps dropped providers leaves their records and keys, so the prior configuration can be restored;
// releasing then removes those the proxy does not route to again, and returns them with their key names.
func TestLLMProxyKeepsDroppedProvidersUntilReleased(t *testing.T) {
	gdb := db.GetDB()
	ctx := context.Background()
	secrets := gwtest.NewSecrets()
	proxies := NewLLMProxyRepo(gdb, secrets)
	providers := NewLLMProviderRepo(gdb, nil)
	ou := newOrg(t)
	project := dbtest.Project(t, gdb, ou, "keep-"+uuid.NewString()[:8])
	primary := gwtest.LLMProvider(t, gdb, ou, "primary-"+uuid.NewString()[:8])
	extraA := gwtest.LLMProvider(t, gdb, ou, "extra-a-"+uuid.NewString()[:8])
	extraB := gwtest.LLMProvider(t, gdb, ou, "extra-b-"+uuid.NewString()[:8])

	additional := func(id uuid.UUID, key string) gwmodels.LLMProxyAdditionalProvider {
		authType, header := gwmodels.AuthTypeAPIKey, "X-API-Key"
		return gwmodels.LLMProxyAdditionalProvider{
			ProviderUUID: id.String(), Handle: "h-" + id.String()[:8], KeyName: "key-of-" + id.String()[:8],
			Auth: &gwmodels.UpstreamAuth{Type: &authType, Header: &header, Value: &key},
		}
	}
	secretOf := func(proxyID, providerID uuid.UUID) (string, error) {
		return secrets.Get(ctx, ou, gwsecret.LLMProxyProvider(proxyID, providerID.String()))
	}

	handle := "keep-" + uuid.NewString()[:8]
	proxy := &gwmodels.LLMProxy{ProjectUUID: project, ProviderUUID: primary, Configuration: gwmodels.LLMProxyConfig{
		Provider: primary.String(),
		AdditionalProviders: []gwmodels.LLMProxyAdditionalProvider{
			additional(extraA, "key-a"), additional(extraB, "key-b"),
		},
	}}
	require.NoError(t, proxies.Create(ctx, proxy, handle, "keep", "v1", ou))
	prior, err := proxies.GetByIDCtx(ctx, handle, ou)
	require.NoError(t, err)

	// Dropping both keeps both records and keys: the provider guard still sees them in use.
	dropped := *prior
	dropped.Configuration.AdditionalProviders = nil
	require.NoError(t, proxies.Update(KeepDroppedProviders(ctx), &dropped, handle, ou))
	value, err := secretOf(proxy.UUID, extraA)
	require.NoError(t, err)
	assert.Equal(t, "key-a", value)
	inUse, err := providers.HasAssociatedProxies(ctx, extraB)
	require.NoError(t, err)
	assert.True(t, inUse)

	// Restoring A finds its stored reference intact.
	restore := *prior
	restore.Configuration.AdditionalProviders = append([]gwmodels.LLMProxyAdditionalProvider(nil),
		prior.Configuration.AdditionalProviders[0])
	require.NoError(t, proxies.Update(KeepDroppedProviders(ctx), &restore, handle, ou))

	// Marking finds only B, with its key name; B stays recorded, with its key, until it is forgotten.
	marked, err := proxies.MarkDroppedProviders(ctx, ou, proxy.UUID)
	require.NoError(t, err)
	require.Len(t, marked, 1)
	assert.Equal(t, extraB, marked[0].ProviderUUID)
	assert.Equal(t, "key-of-"+extraB.String()[:8], marked[0].KeyName)
	_, err = secretOf(proxy.UUID, extraB)
	require.NoError(t, err, "a provider being released keeps its key until its revocation succeeds")

	// While B is being released, an update read before it may not keep B's stored key, and none may give B a
	// new one, so its old key is never lost before it is revoked.
	stale := *prior
	assert.ErrorIs(t, proxies.Update(ctx, &stale, handle, ou), httpx.ErrConflict)
	readd := restore
	readd.Configuration.AdditionalProviders = []gwmodels.LLMProxyAdditionalProvider{
		prior.Configuration.AdditionalProviders[0], additional(extraB, "key-b2"),
	}
	readd.Configuration.AdditionalProviders[1].KeyName = "another-key"
	assert.ErrorIs(t, proxies.Update(ctx, &readd, handle, ou), httpx.ErrConflict)

	// A failed revocation leaves B marked: the next release finds it again.
	marked, err = proxies.MarkDroppedProviders(ctx, ou, proxy.UUID)
	require.NoError(t, err)
	require.Len(t, marked, 1)

	// Forgetting B deletes its record and key; A keeps both, even when named.
	// Forgetting B under another key name forgets nothing: B's record holds a newer key another release revokes.
	olderKey := marked[0]
	olderKey.KeyName = "an-older-key"
	require.NoError(t, proxies.ForgetProviders(ctx, ou, proxy.UUID, []gwmodels.LLMProxyProvider{olderKey}))
	_, err = secretOf(proxy.UUID, extraB)
	require.NoError(t, err, "a record released under another key name is kept")
	require.NoError(t, proxies.ForgetProviders(ctx, ou, proxy.UUID, []gwmodels.LLMProxyProvider{
		{ProviderUUID: extraA, KeyName: "key-of-" + extraA.String()[:8]}, marked[0],
	}))
	_, err = secretOf(proxy.UUID, extraA)
	assert.NoError(t, err, "a provider the proxy routes to keeps its key")
	_, err = secretOf(proxy.UUID, extraB)
	assert.Error(t, err, "a forgotten provider's key is deleted")
	inUse, err = providers.HasAssociatedProxies(ctx, extraB)
	require.NoError(t, err)
	assert.False(t, inUse)

	// Once B is forgotten, the stale update is still refused, and re-adding B with a new key works.
	assert.ErrorIs(t, proxies.Update(ctx, &stale, handle, ou), httpx.ErrConflict)
	readd.Configuration.AdditionalProviders[1] = additional(extraB, "key-b2")
	require.NoError(t, proxies.Update(ctx, &readd, handle, ou))
	value, err = secretOf(proxy.UUID, extraB)
	require.NoError(t, err)
	assert.Equal(t, "key-b2", value)

	// Before the proxy goes, its keys are recorded for revocation, once each; a revoked key is forgotten.
	require.NoError(t, proxies.RecordKeyRevocations(ctx, ou, proxy.UUID, handle))
	require.NoError(t, proxies.RecordKeyRevocations(ctx, ou, proxy.UUID, handle))
	pending, err := proxies.PendingKeyRevocations(ctx, ou)
	require.NoError(t, err)
	require.Len(t, pending, 2)
	byProvider := map[uuid.UUID]string{}
	for _, p := range pending {
		byProvider[p.ProviderUUID] = p.KeyName
	}
	assert.Equal(t, "key-of-"+extraA.String()[:8], byProvider[extraA])
	assert.Equal(t, "key-of-"+extraB.String()[:8], byProvider[extraB], "each provider's own key name is recorded")
	other, err := proxies.PendingKeyRevocations(ctx, uuid.NewString())
	require.NoError(t, err)
	assert.Empty(t, other, "another organization has none")

	// Deleting the proxy deletes what it still records, but not the pending revocations.
	require.NoError(t, proxies.Delete(handle, ou))
	pending, err = proxies.PendingKeyRevocations(ctx, ou)
	require.NoError(t, err)
	assert.Len(t, pending, 2)
	for _, p := range pending {
		require.NoError(t, proxies.ForgetKeyRevocation(ctx, p.ProviderUUID, p.KeyName))
	}
	pending, err = proxies.PendingKeyRevocations(ctx, ou)
	require.NoError(t, err)
	assert.Empty(t, pending)
	_, err = secretOf(proxy.UUID, extraA)
	assert.Error(t, err)
}

// A proxy's retirement is recorded in the caller's transaction, listed once old enough, and forgotten; IsMapped says
// whether a configuration still uses the proxy.
func TestLLMProxyRetirements(t *testing.T) {
	ctx := context.Background()
	gdb := db.GetDB()
	proxies := NewLLMProxyRepo(gdb, nil)
	ou := newOrg(t)
	handle, proxyID := seedLLMProxy(t, ou)

	mapped, err := proxies.IsMapped(ctx, proxyID)
	require.NoError(t, err)
	assert.False(t, mapped)
	mapLLMProxyToAgent(t, ou, proxyID)
	mapped, err = proxies.IsMapped(ctx, proxyID)
	require.NoError(t, err)
	assert.True(t, mapped)

	// A transaction that rolls back records nothing; recording twice keeps one retirement.
	_ = gdb.Transaction(func(tx *gorm.DB) error {
		require.NoError(t, proxies.RecordRetirement(ctx, tx, ou, proxyID, handle))
		return errors.New("roll back")
	})
	listed, err := proxies.Retirements(ctx, ou, time.Now().Add(time.Hour))
	require.NoError(t, err)
	assert.Empty(t, listed, "a rolled-back retirement is not recorded")
	for range 2 {
		require.NoError(t, gdb.Transaction(func(tx *gorm.DB) error {
			return proxies.RecordRetirement(ctx, tx, ou, proxyID, handle)
		}))
	}

	listed, err = proxies.Retirements(ctx, ou, time.Now().Add(-time.Hour))
	require.NoError(t, err)
	assert.Empty(t, listed, "a retirement newer than the cutoff waits")
	listed, err = proxies.Retirements(ctx, ou, time.Now().Add(time.Hour))
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, proxyID, listed[0].ProxyUUID)
	assert.Equal(t, handle, listed[0].ProxyHandle)
	other, err := proxies.Retirements(ctx, newOrg(t), time.Now().Add(time.Hour))
	require.NoError(t, err)
	assert.Empty(t, other, "another organization has none")

	require.NoError(t, proxies.ForgetRetirement(ctx, proxyID))
	listed, err = proxies.Retirements(ctx, ou, time.Now().Add(time.Hour))
	require.NoError(t, err)
	assert.Empty(t, listed)
}

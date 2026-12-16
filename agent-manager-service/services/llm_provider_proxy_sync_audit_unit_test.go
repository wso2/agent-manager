// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs licenses this file to you under the Apache License,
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

package services

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
)

// syncWithRecorder runs the fixture's sync with a context that keeps every record, inside a
// request scope as the detached sync has, and returns the scope.
func (f *proxySyncFixture) syncWithRecorder(t *testing.T) (*captureRecorder, *audit.RequestScope, bool, error) {
	t.Helper()
	rec := newCaptureRecorder()
	ctx := audit.WithRecorder(context.Background(), rec)
	ctx = audit.WithSource(ctx, audit.Source{Surface: audit.SurfaceAPI, Method: "PUT", Pattern: "/orgs/{orgName}/llm-providers/{providerId}"})
	ctx, scope := audit.NewRequestScope(ctx)
	changed, err := f.svc.syncProxyAuthHeader(ctx, f.proxy, "ou-acme", f.provider, proxySyncUpstreamHeader,
		f.proxySvc, f.deploySvc)
	return rec, scope, changed, err
}

func proxyAuthSyncRecords(rec *captureRecorder) []audit.Event {
	var out []audit.Event
	for _, e := range rec.events {
		if e.Action == audit.ActionLLMProxySyncAuth {
			out = append(out, e)
		}
	}
	return out
}

func TestSyncProxyAuthHeaderRecordsTheProxyChange(t *testing.T) {
	f := newProxySyncFixture(t)
	f.placeOnGateways([]uuid.UUID{uuid.New()}, func(uuid.UUID) error { return nil })

	rec, _, changed, err := f.syncWithRecorder(t)
	require.NoError(t, err)
	require.True(t, changed)

	records := proxyAuthSyncRecords(rec)
	require.Len(t, records, 1)
	e := records[0]
	assert.Equal(t, audit.OutcomeSuccess, e.Outcome)
	assert.Equal(t, "ou-acme", e.OUID)
	assert.Equal(t, audit.ResourceLLMProxy, e.ResourceType)
	assert.Equal(t, f.proxy.UUID.String(), e.ResourceID)
	assert.Equal(t, "acme-agent-proxy", e.ResourceName)
	assert.Equal(t, "/orgs/{orgName}/llm-providers/{providerId}", e.RequestPath, "the record names the provider update that caused it")
	assert.Equal(t, "acme-openai", e.Details["providerName"])
	assert.Equal(t, "acme-agent-proxy", e.Details["proxyName"])
	assert.Equal(t, "provision", e.Details["upstreamAuth"])
	assert.Equal(t, proxySyncUpstreamHeader, e.Details["upstreamHeader"])
	assert.Equal(t, true, e.Details["apiKeyRequired"])
	assert.Equal(t, "X-API-Key", e.Details["apiKeyHeader"])
	assert.Equal(t, true, e.Details["saved"])
	assert.Equal(t, true, e.Details["redeployQueued"])

	// Only declared keys, and nothing shaped like the key or its secret reference.
	schema := audit.DetailSchema(audit.ActionLLMProxySyncAuth)
	for key := range e.Details {
		assert.Contains(t, schema, key)
	}
	raw, err := json.Marshal(e.Details)
	require.NoError(t, err)
	require.Len(t, f.savedConfigs, 1)
	require.NotNil(t, f.savedConfigs[0].UpstreamAuth)
	require.NotNil(t, f.savedConfigs[0].UpstreamAuth.SecretRef)
	assert.NotContains(t, string(raw), *f.savedConfigs[0].UpstreamAuth.SecretRef)
}

// Only the ingress header moves here, so nothing is minted and the scope sees this record alone.
func TestSyncProxyAuthHeaderRecordKeepsTheProviderUpdatesRecord(t *testing.T) {
	f := newProxySyncFixture(t)
	f.proxy = goldenProxy()
	f.placeOnGateways([]uuid.UUID{uuid.New()}, func(uuid.UUID) error { return nil })

	rec, scope, changed, err := f.syncWithRecorder(t)
	require.NoError(t, err)
	require.True(t, changed)

	records := proxyAuthSyncRecords(rec)
	require.Len(t, records, 1)
	assert.Equal(t, true, records[0].Details["ingressChanged"])
	assert.Equal(t, "unchanged", records[0].Details["upstreamAuth"])
	assert.False(t, scope.SemanticEmitted(), "the provider update's own record must still be written")
}

func TestSyncProxyAuthHeaderRecordsAFailedSave(t *testing.T) {
	f := newProxySyncFixture(t)
	f.proxyRepo.UpdateFunc = func(*models.LLMProxy, string, string) error { return errors.New("connection reset") }

	rec, _, _, err := f.syncWithRecorder(t)
	require.Error(t, err)

	records := proxyAuthSyncRecords(rec)
	require.Len(t, records, 1)
	assert.Equal(t, audit.OutcomeFailure, records[0].Outcome)
	assert.Equal(t, false, records[0].Details["saved"])
	assert.Equal(t, false, records[0].Details["redeployQueued"])
}

func TestSyncProxyAuthHeaderRecordsAnUnqueuedRedeploy(t *testing.T) {
	f := newProxySyncFixture(t)
	f.deployRepo.QueueRenderFunc = func(context.Context, *gorm.DB, string, uuid.UUID, []uuid.UUID, string, repositories.QueueScope) (int64, error) {
		return 0, errors.New("connection reset")
	}

	rec, _, _, err := f.syncWithRecorder(t)
	require.Error(t, err)

	records := proxyAuthSyncRecords(rec)
	require.Len(t, records, 1)
	assert.Equal(t, audit.OutcomeFailure, records[0].Outcome)
	assert.Equal(t, true, records[0].Details["saved"], "the headers were stored")
	assert.Equal(t, false, records[0].Details["redeployQueued"], "but no gateway will pick them up")
}

func TestSyncProxyAuthHeaderRecordsNothingForAProxyInSync(t *testing.T) {
	f := newProxySyncFixture(t)
	f.proxy = goldenProxy()
	f.proxy.Configuration.Security = newProxyIngressSecurity(f.provider)
	// UpdateFunc would record a save; an in-sync proxy is never written.

	rec, _, changed, err := f.syncWithRecorder(t)
	require.NoError(t, err)
	assert.False(t, changed)
	assert.Empty(t, proxyAuthSyncRecords(rec))
	assert.Empty(t, f.savedConfigs)
}

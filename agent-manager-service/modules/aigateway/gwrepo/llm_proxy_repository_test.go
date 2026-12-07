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
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/db/dbtest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsecret"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
)

func TestIsAgentOrMonitorProxy(t *testing.T) {
	repo := NewLLMProxyRepo(db.GetDB(), gwtest.NewSecrets())
	ctx := context.Background()
	ouID := newOrg(t)

	agentProxy, agentProxyUUID := seedLLMProxy(t, ouID)
	mapLLMProxyToAgent(t, ouID, agentProxyUUID)
	userProxy, _ := seedLLMProxy(t, ouID)

	tests := []struct {
		name   string
		handle string
		ouID   string
		want   bool
	}{
		{name: "agent LLM config proxy", handle: agentProxy, ouID: ouID, want: true},
		{name: "user proxy", handle: userProxy, ouID: ouID, want: false},
		{name: "unknown handle", handle: "no-such-proxy", ouID: ouID, want: false},
		{name: "agent proxy handle in another org", handle: agentProxy, ouID: newOrg(t), want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := repo.IsAgentOrMonitorProxy(ctx, tt.handle, tt.ouID)
			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}

// seedProxyWithKey creates a proxy over a new provider with the description d, an OpenAPI spec and the upstream
// credential key, and returns it with its handle.
func seedProxyWithKey(t *testing.T, repo LLMProxyRepository, providers LLMProviderRepository, ou, key string) (
	*gwmodels.LLMProxy, string,
) {
	t.Helper()
	provider, _ := covProvider(t, providers, ou, "sk-provider")
	project := dbtest.Project(t, db.GetDB(), ou, "p-"+uuid.NewString()[:8])
	handle := "px-" + uuid.NewString()[:8]
	proxy := &gwmodels.LLMProxy{
		ProjectUUID: project, ProviderUUID: provider.UUID, Description: "d", OpenAPISpec: "openapi: 3.0.0",
		Configuration: gwmodels.LLMProxyConfig{UpstreamAuth: &gwmodels.UpstreamAuth{Type: covStr("api-key"), Value: &key}},
	}
	require.NoError(t, repo.Create(context.Background(), proxy, handle, handle, "v1", ou))
	return proxy, handle
}

// UpdateDescription writes only the description: the OpenAPI spec, provider, configuration and credential stay.
func TestLLMProxyRepo_UpdateDescriptionLeavesTheRest(t *testing.T) {
	secrets := gwtest.NewSecrets()
	repo := NewLLMProxyRepo(db.GetDB(), secrets)
	ou := newOrg(t)
	proxy, handle := seedProxyWithKey(t, repo, NewLLMProviderRepo(db.GetDB(), secrets), ou, "sk-proxy")
	before, err := repo.GetByID(handle, ou)
	require.NoError(t, err)

	require.NoError(t, repo.UpdateDescription(handle, ou, "edited"))

	got, err := repo.GetByID(handle, ou)
	require.NoError(t, err)
	require.Equal(t, "edited", got.Description)
	require.Equal(t, before.OpenAPISpec, got.OpenAPISpec)
	require.Equal(t, before.ProviderUUID, got.ProviderUUID)
	require.Equal(t, before.Configuration, got.Configuration)
	stored, err := secrets.Get(context.Background(), ou, gwsecret.LLMProxy(proxy.UUID))
	require.NoError(t, err)
	require.Equal(t, "sk-proxy", stored)

	require.ErrorIs(t, repo.UpdateDescription(handle, newOrg(t), "edited"), gorm.ErrRecordNotFound,
		"another organization's proxy is not found")
}

// UpdateRuntime writes the provider, configuration and credential, and leaves the description and OpenAPI spec.
func TestLLMProxyRepo_UpdateRuntimeLeavesTheDescription(t *testing.T) {
	secrets := gwtest.NewSecrets()
	providers := NewLLMProviderRepo(db.GetDB(), secrets)
	repo := NewLLMProxyRepo(db.GetDB(), secrets)
	ou := newOrg(t)
	proxy, handle := seedProxyWithKey(t, repo, providers, ou, "sk-proxy")
	other, _ := covProvider(t, providers, ou, "sk-other")
	context2 := "/pushed"
	rotated := "sk-rotated"

	require.NoError(t, repo.UpdateRuntime(&gwmodels.LLMProxy{
		Description: "pushed", OpenAPISpec: "openapi: 3.1.0", ProviderUUID: other.UUID,
		Configuration: gwmodels.LLMProxyConfig{
			Context: &context2, UpstreamAuth: &gwmodels.UpstreamAuth{Type: covStr("api-key"), Value: &rotated},
		},
	}, handle, ou))

	got, err := repo.GetByID(handle, ou)
	require.NoError(t, err)
	require.Equal(t, "d", got.Description)
	require.Equal(t, "openapi: 3.0.0", got.OpenAPISpec)
	require.Equal(t, other.UUID, got.ProviderUUID)
	require.Equal(t, "/pushed", *got.Configuration.Context)
	stored, err := secrets.Get(context.Background(), ou, gwsecret.LLMProxy(proxy.UUID))
	require.NoError(t, err)
	require.Equal(t, rotated, stored)
}

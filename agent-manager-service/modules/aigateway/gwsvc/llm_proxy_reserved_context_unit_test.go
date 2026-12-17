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
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// A proxy can't take the built-in model endpoint's context, neither when it is created nor by an update; nothing
// is saved.
func TestLLMProxyRefusesTheReservedModelContext(t *testing.T) {
	provider := goldenProvider()
	providers := &gwrepomocks.LLMProviderRepositoryMock{
		GetByUUIDFunc: func(context.Context, string, string) (*gwmodels.LLMProvider, error) { return provider, nil },
	}
	stored := goldenProxy()
	proxies := &gwrepomocks.LLMProxyRepositoryMock{
		GetByIDFunc: func(string, string) (*gwmodels.LLMProxy, error) {
			current := *stored
			return &current, nil
		},
	}
	svc := NewLLMProxyService(proxies, providers)
	for _, reserved := range []string{
		gwmodels.DefaultModelEndpointContext, gwmodels.DefaultModelEndpointContext + "/", "openai/v1", "/openai/v1/chat",
	} {
		proxy := goldenProxy()
		proxy.Configuration.Provider = provider.UUID.String()
		proxy.Configuration.Context = &reserved
		proxy.Configuration.Name, proxy.Configuration.Version = "chat-proxy", "v1.0"
		proxy.ProjectUUID = uuid.New()

		_, err := svc.Create(context.Background(), "org", "alice", proxy)
		require.Error(t, err, "create at %s", reserved)
		assert.ErrorIs(t, err, httpx.ErrInvalidInput)
		assert.ErrorIs(t, err, gwerr.ErrModelEndpointReserved)

		_, err = svc.Update(context.Background(), stored.Handle, "org", proxy)
		require.Error(t, err, "update to %s", reserved)
		assert.ErrorIs(t, err, httpx.ErrInvalidInput)
		assert.ErrorIs(t, err, gwerr.ErrModelEndpointReserved)
	}
	assert.Empty(t, proxies.CreateCalls(), "nothing is created")
	assert.Empty(t, proxies.UpdateCalls(), "nothing is saved")
}

// The reserved context is the built-in endpoint's and every path under it, compared as the gateway routes it. Its
// parent is not reserved: the gateway routes on the longest prefix.
func TestIsReservedModelContext(t *testing.T) {
	for _, c := range []string{"/openai/v1", "/openai/v1/", "openai/v1", " /openai/v1 ", "/openai/v1/chat/completions"} {
		assert.True(t, IsReservedModelContext(c), c)
	}
	for _, c := range []string{"/openai", "/openai/v10", "/openai/v", "/", "", "/other/openai/v1"} {
		assert.False(t, IsReservedModelContext(c), c)
	}
}

// A proxy already at the reserved context keeps it: an update that leaves the context alone (such as the provider's
// auth-header sync) is not refused.
func TestLLMProxyAtTheReservedContextCanStillBeUpdated(t *testing.T) {
	provider := goldenProvider()
	providers := &gwrepomocks.LLMProviderRepositoryMock{
		GetByUUIDFunc: func(context.Context, string, string) (*gwmodels.LLMProvider, error) { return provider, nil },
	}
	reserved := gwmodels.DefaultModelEndpointContext
	stored := goldenProxy()
	stored.Configuration.Context = &reserved
	proxies := &gwrepomocks.LLMProxyRepositoryMock{
		GetByIDFunc: func(string, string) (*gwmodels.LLMProxy, error) {
			current := *stored
			return &current, nil
		},
		UpdateFunc: func(context.Context, *gwmodels.LLMProxy, string, string) error { return nil },
	}
	svc := NewLLMProxyService(proxies, providers)
	update := *stored
	update.Configuration.Context = &reserved

	_, err := svc.Update(context.Background(), stored.Handle, "org", &update)

	assert.NotErrorIs(t, err, gwerr.ErrModelEndpointReserved)
	assert.Len(t, proxies.UpdateCalls(), 1, "the update is saved")
}

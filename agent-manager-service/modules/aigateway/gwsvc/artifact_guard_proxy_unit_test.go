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
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
)

// An insert refused for a taken handle, whichever kind holds it, is the proxy-exists conflict.
func TestLLMProxyServiceCreateMapsDuplicateHandle(t *testing.T) {
	providerUUID := uuid.New()
	providers := &gwrepomocks.LLMProviderRepositoryMock{
		GetByUUIDFunc: func(_, _ string) (*gwmodels.LLMProvider, error) {
			return &gwmodels.LLMProvider{UUID: providerUUID}, nil
		},
	}
	proxies := &gwrepomocks.LLMProxyRepositoryMock{
		ExistsFunc: func(_, _ string) (bool, error) { return false, nil },
		CreateFunc: func(context.Context, *gwmodels.LLMProxy, string, string, string, string) error {
			return fmt.Errorf("failed to create artifact: %w", gorm.ErrDuplicatedKey)
		},
	}

	_, err := NewLLMProxyService(proxies, providers).Create(context.Background(), "ou", "me", &gwmodels.LLMProxy{
		ProjectUUID:   uuid.New(),
		Configuration: gwmodels.LLMProxyConfig{Name: "dup", Version: "v1", Provider: providerUUID.String()},
	})

	require.ErrorIs(t, err, gwerr.ErrLLMProxyExists)
}

// Without the deployment service the placement of an import cannot be checked, so the delete does not go ahead.
func TestLLMProxyServiceDeleteImportedNeedsDeploymentService(t *testing.T) {
	deleted := false
	proxies := &gwrepomocks.LLMProxyRepositoryMock{
		GetByIDCtxFunc: func(context.Context, string, string) (*gwmodels.LLMProxy, error) {
			return &gwmodels.LLMProxy{UUID: uuid.New(), ProjectUUID: uuid.New(), Origin: gwmodels.OriginGatewayAPI}, nil
		},
		DeleteInProjectFunc: func(context.Context, string, string, string) error { deleted = true; return nil },
	}

	err := NewLLMProxyService(proxies, nil).Delete(context.Background(), "shop", "ou", nil)

	require.Error(t, err)
	assert.False(t, deleted)
}

// An update of an imported proxy saves the description and OpenAPI over the stored runtime, whatever else it carries.
func TestLLMProxyServiceUpdateImportedKeepsStoredRuntime(t *testing.T) {
	stored := &gwmodels.LLMProxy{
		UUID: uuid.New(), ProviderUUID: uuid.New(), Origin: gwmodels.OriginGatewayAPI,
		Configuration: gwmodels.LLMProxyConfig{Name: "Shop", Version: "v1", Provider: "stored"},
	}
	var saved *gwmodels.LLMProxy
	proxies := &gwrepomocks.LLMProxyRepositoryMock{
		GetByIDFunc: func(string, string) (*gwmodels.LLMProxy, error) { return stored, nil },
		UpdateFunc:  func(p *gwmodels.LLMProxy, _, _ string) error { saved = p; return nil },
	}

	_, err := NewLLMProxyService(proxies, nil).Update("shop", "ou", &gwmodels.LLMProxy{
		Description: "mine", OpenAPISpec: "spec", ProviderUUID: uuid.New(),
		Configuration: gwmodels.LLMProxyConfig{Name: "Hijacked", Provider: "other"},
	})

	require.NoError(t, err)
	assert.Equal(t, "mine", saved.Description)
	assert.Equal(t, "spec", saved.OpenAPISpec)
	assert.Equal(t, stored.ProviderUUID, saved.ProviderUUID)
	assert.Equal(t, stored.Configuration, saved.Configuration)
}

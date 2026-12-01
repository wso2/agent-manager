// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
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
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/repositories/repomocks"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// A provider mid-delete (LLMProviderService.Delete has claimed it via MarkDeleting)
// must reject new proxies. The authoritative check lives in LLMProxyRepo.Create,
// which locks and rechecks the provider's status inside the same transaction as the
// insert (see IsDeletingForUpdate) — this test only pins down that
// LLMProxyService.Create propagates that rejection rather than wrapping it into an
// opaque error (issue #1739 follow-up: TOCTOU between the proxies check and the
// delete completing).
func TestLLMProxyService_Create_PropagatesProviderBeingDeletedFromRepo(t *testing.T) {
	providerUUID := uuid.New()
	providerRepo := &repomocks.LLMProviderRepositoryMock{
		GetByUUIDFunc: func(_, _ string) (*models.LLMProvider, error) {
			return &models.LLMProvider{UUID: providerUUID}, nil
		},
	}
	proxyRepo := &repomocks.LLMProxyRepositoryMock{
		ExistsFunc: func(_, _ string) (bool, error) { return false, nil },
		CreateFunc: func(_ context.Context, _ *models.LLMProxy, _, _, _, _ string) error {
			return utils.ErrLLMProviderBeingDeleted
		},
	}
	svc := NewLLMProxyService(proxyRepo, providerRepo, make([]byte, 32))

	proxy := &models.LLMProxy{
		ProjectUUID: uuid.New(),
		Configuration: models.LLMProxyConfig{
			Name:     "my-proxy",
			Version:  "v1",
			Provider: providerUUID.String(),
		},
	}

	_, err := svc.Create(context.Background(), "ou-acme", "creator", proxy)

	require.Error(t, err)
	assert.ErrorIs(t, err, utils.ErrLLMProviderBeingDeleted)
}

// The name is the proxy's handle: its id in API paths and its file name in the gateway's deployment archive. A name
// that is not a single path element is refused before anything is stored.
func TestLLMProxyService_Create_RejectsNamesThatAreNotOnePathElement(t *testing.T) {
	for _, name := range []string{".", "..", "a/b", `a\b`, "x/../../d-2222/evil", "a\x00b"} {
		t.Run(name, func(t *testing.T) {
			proxyRepo, created := newRecordingLLMProxyRepo()
			svc := NewLLMProxyService(proxyRepo, newFoundLLMProviderRepo(), make([]byte, 32))

			_, err := svc.Create(context.Background(), "ou-acme", "creator", newTestLLMProxy(name))

			require.Error(t, err)
			assert.ErrorIs(t, err, utils.ErrInvalidInput)
			assert.False(t, *created, "nothing may be stored for a rejected name")
		})
	}
}

func TestLLMProxyService_Create_AcceptsSinglePathElementNames(t *testing.T) {
	for _, name := range []string{"my-proxy", "My Proxy", "v1.2-proxy", "my..proxy"} {
		t.Run(name, func(t *testing.T) {
			proxyRepo, created := newRecordingLLMProxyRepo()
			svc := NewLLMProxyService(proxyRepo, newFoundLLMProviderRepo(), make([]byte, 32))

			_, err := svc.Create(context.Background(), "ou-acme", "creator", newTestLLMProxy(name))

			require.NoError(t, err)
			assert.True(t, *created)
		})
	}
}

func newRecordingLLMProxyRepo() (*repomocks.LLMProxyRepositoryMock, *bool) {
	created := new(bool)
	return &repomocks.LLMProxyRepositoryMock{
		ExistsFunc: func(_, _ string) (bool, error) { return false, nil },
		CreateFunc: func(_ context.Context, _ *models.LLMProxy, _, _, _, _ string) error {
			*created = true
			return nil
		},
		GetByIDFunc: func(_, _ string) (*models.LLMProxy, error) { return &models.LLMProxy{}, nil },
	}, created
}

func newFoundLLMProviderRepo() *repomocks.LLMProviderRepositoryMock {
	return &repomocks.LLMProviderRepositoryMock{
		GetByUUIDFunc: func(_, _ string) (*models.LLMProvider, error) {
			return &models.LLMProvider{UUID: uuid.New()}, nil
		},
	}
}

func newTestLLMProxy(name string) *models.LLMProxy {
	return &models.LLMProxy{
		ProjectUUID: uuid.New(),
		Configuration: models.LLMProxyConfig{
			Name:     name,
			Version:  "v1",
			Provider: uuid.NewString(),
		},
	}
}

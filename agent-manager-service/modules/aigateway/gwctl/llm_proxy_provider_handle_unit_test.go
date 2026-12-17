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

package gwctl

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsvc"
)

// Only a provider that is gone is named by its UUID; any other read failure is returned.
func TestProviderHandleOnlyFallsBackWhenTheProviderIsGone(t *testing.T) {
	providerUUID := uuid.New()
	tests := []struct {
		name     string
		get      func() (*gwmodels.LLMProvider, error)
		expected string
		wantErr  bool
	}{
		{
			name: "found",
			get: func() (*gwmodels.LLMProvider, error) {
				return &gwmodels.LLMProvider{Configuration: gwmodels.LLMProviderConfig{Handle: "openai"}}, nil
			},
			expected: "openai",
		},
		{name: "gone", get: func() (*gwmodels.LLMProvider, error) { return nil, gorm.ErrRecordNotFound }, expected: providerUUID.String()},
		{name: "database error", get: func() (*gwmodels.LLMProvider, error) { return nil, errors.New("db down") }, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := &gwrepomocks.LLMProviderRepositoryMock{
				GetByUUIDFunc: func(context.Context, string, string) (*gwmodels.LLMProvider, error) { return tt.get() },
			}
			ctrl := &llmController{providerService: gwsvc.NewLLMProviderService(nil, repo, nil, nil, nil, nil, nil, nil, nil)}
			cache := map[uuid.UUID]string{}

			handle, err := ctrl.providerHandle(context.Background(), "ou", providerUUID, cache)

			if tt.wantErr {
				require.Error(t, err)
				require.Empty(t, cache, "a failed read is not cached")
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.expected, handle)
			require.Equal(t, handle, cache[providerUUID])
		})
	}
}

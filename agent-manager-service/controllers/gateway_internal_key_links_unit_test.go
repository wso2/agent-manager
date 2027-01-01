// Copyright (c) 2027, Choreo Labs LLC. (https://choreolabs.com).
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

package controllers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"

	"github.com/wso2/agent-manager/agent-manager-service/clients/clientmocks"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/repositories/repomocks"
	"github.com/wso2/agent-manager/agent-manager-service/services"
)

// A gateway can only link keys it has, so the links must follow its key sync. Its LLM proxy key request is the last
// one that matters for them.
func TestGetLLMProxyAPIKeys_SchedulesKeyLinks(t *testing.T) {
	tests := []struct {
		name       string
		serve      func(GatewayInternalController) http.HandlerFunc
		keysErr    error
		wantStatus int
		wantPushed bool
	}{
		{
			name:       "after the LLM proxy keys",
			serve:      func(c GatewayInternalController) http.HandlerFunc { return c.GetLLMProxyAPIKeys },
			wantStatus: http.StatusOK,
			wantPushed: true,
		},
		{
			name:       "not when the keys could not be served",
			serve:      func(c GatewayInternalController) http.HandlerFunc { return c.GetLLMProxyAPIKeys },
			keysErr:    errors.New("database unavailable"),
			wantStatus: http.StatusInternalServerError,
		},
		{
			name:       "not after the provider keys, which come first",
			serve:      func(c GatewayInternalController) http.HandlerFunc { return c.GetLLMProviderAPIKeys },
			wantStatus: http.StatusOK,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				prefix := uuid.NewString()
				plainToken, salt := prefix+"-secret", []byte("salt")
				hash := sha256.Sum256(append([]byte(plainToken), salt...))
				gateway := &models.Gateway{UUID: uuid.New(), OUID: "ou-1", Name: "edge"}
				gateways := &repomocks.GatewayRepositoryMock{
					GetActiveTokenByPrefixFunc: func(context.Context, string) (*models.GatewayToken, error) {
						return &models.GatewayToken{
							UUID: uuid.New(), GatewayUUID: gateway.UUID, TokenPrefix: prefix,
							TokenHash: hex.EncodeToString(hash[:]), Salt: hex.EncodeToString(salt),
						}, nil
					},
					GetByUUIDFunc: func(string) (*models.Gateway, error) { return gateway, nil },
				}
				keys := &repomocks.APIKeyRepositoryMock{
					ListByArtifactKindFunc: func(string, string) ([]models.StoredAPIKey, error) { return nil, tt.keysErr },
				}
				apps := &repomocks.AIApplicationRepositoryMock{
					ListByOrgFunc: func(context.Context, string) ([]models.AIApplication, error) { return nil, nil },
				}
				controller := NewGatewayInternalController(services.NewPlatformGatewayService(gateways, nil), nil, keys,
					services.NewAIApplicationService(apps, keys, gateways, nil, &clientmocks.OpenChoreoClientMock{}, slog.New(slog.DiscardHandler)))
				req := httptest.NewRequest(http.MethodGet, "/", http.NoBody)
				req.Header.Set("api-key", plainToken)
				rec := httptest.NewRecorder()

				tt.serve(controller)(rec, req)
				assert.Equal(t, tt.wantStatus, rec.Code)
				assert.Empty(t, apps.ListByOrgCalls(), "the gateway has not stored the keys yet")

				time.Sleep(time.Minute)
				synctest.Wait()
				assert.Equal(t, tt.wantPushed, len(apps.ListByOrgCalls()) > 0)
			})
		})
	}
}

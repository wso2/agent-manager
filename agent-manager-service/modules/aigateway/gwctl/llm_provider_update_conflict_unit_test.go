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
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwutil"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/middleware"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsvc"
)

// Exercise the real service through the handler: both layers must map a wrapped
// database collision, and a failed update must stop before any gateway sync.
func TestUpdateLLMProvider_UpdateErrors(t *testing.T) {
	duplicateName := &pgconn.PgError{Code: "23505", ConstraintName: "uq_artifact_name_version_ou_id"}
	tests := []struct {
		name    string
		err     error
		status  int
		code    string
		message string
	}{
		{
			name: "duplicate name and version", err: duplicateName,
			status: http.StatusConflict, code: "CONFLICT",
			message: "Another LLM provider already uses this name and version",
		},
		{
			name:   "wrapped duplicate name and version",
			err:    fmt.Errorf("failed to update artifact name: %w", duplicateName),
			status: http.StatusConflict, code: "CONFLICT",
			message: "Another LLM provider already uses this name and version",
		},
		{
			name:   "other database error",
			err:    &pgconn.PgError{Code: "23503", ConstraintName: "uq_artifact_name_version_ou_id"},
			status: http.StatusInternalServerError, code: "INTERNAL_ERROR", message: "Failed to update LLM provider",
		},
		{
			name: "unexpected error", err: errors.New("database unavailable"),
			status: http.StatusInternalServerError, code: "INTERNAL_ERROR", message: "Failed to update LLM provider",
		},
		{
			name: "provider removed concurrently", err: gorm.ErrRecordNotFound,
			status: http.StatusNotFound, code: "NOT_FOUND", message: "LLM provider not found",
		},
	}
	for _, tt := range tests {
		for _, gateways := range []struct {
			name string
			json string
		}{
			{name: "without gateway sync", json: ""},
			{name: "empty gateway sync", json: `,"gateways":[]`},
			{name: "with gateway sync", json: `,"gateways":["gw-1"]`},
		} {
			t.Run(tt.name+"/"+gateways.name, func(t *testing.T) {
				providerUUID := uuid.New()
				const ouID = "ou-acme"
				existing := &gwmodels.LLMProvider{
					UUID: providerUUID,
					Artifact: &gwmodels.Artifact{
						UUID: providerUUID, OUID: ouID, Handle: "provider-b", Name: "Provider B", Version: "v1.0",
					},
					Configuration: gwmodels.LLMProviderConfig{Name: "Provider B", Version: "v1.0"},
				}
				repo := &gwrepomocks.LLMProviderRepositoryMock{
					GetByUUIDFunc: func(id, org string) (*gwmodels.LLMProvider, error) {
						require.Equal(t, providerUUID.String(), id)
						require.Equal(t, ouID, org)
						return existing, nil
					},
					UpdateFunc: func(ctx context.Context, updates *gwmodels.LLMProvider, id, org string) error {
						orgContext, ok := middleware.GetResolvedOrg(ctx)
						require.True(t, ok)
						require.Equal(t, ouID, orgContext.OUID)
						require.Equal(t, providerUUID.String(), id)
						require.Equal(t, ouID, org)
						require.Equal(t, "Provider A", updates.Configuration.Name)
						require.Equal(t, "v1.0", updates.Configuration.Version)
						return tt.err
					},
				}
				gatewayRepo := &gwrepomocks.GatewayRepositoryMock{
					GetByNameAndOrgIDFunc: func(name, org string) (*gwmodels.Gateway, error) {
						require.Equal(t, "gw-1", name)
						require.Equal(t, ouID, org)
						return &gwmodels.Gateway{UUID: uuid.MustParse("00000000-0000-0000-0000-000000000001"), OUID: org, Name: name}, nil
					},
				}
				svc := gwsvc.NewLLMProviderService(nil, repo, nil, nil, nil, nil, gatewayRepo, nil, nil, nil)
				// A nil deployment service deliberately makes any attempted gateway I/O fail.
				ctrl := NewLLMController(nil, svc, nil, nil, nil, nil, nil, allowAll())
				body := `{"apiVersion":"ai-control-plane.choreolabs.com/v1","kind":"LlmProvider","metadata":{"name":"provider-b"},` +
					`"spec":{"displayName":"Provider A"` + gateways.json + `}}`
				req := httptest.NewRequest(http.MethodPut, "/llm-providers/"+providerUUID.String(), strings.NewReader(body))
				req.SetPathValue(gwutil.PathParamProviderId, providerUUID.String())
				req = req.WithContext(modkit.WithOrgID(middleware.WithResolvedOrg(req.Context(), middleware.ResolvedOrg{OUID: ouID}), ouID))
				recorder := httptest.NewRecorder()

				ctrl.UpdateLLMProvider(recorder, req)

				require.Equal(t, tt.status, recorder.Code, recorder.Body.String())
				var response struct {
					Code    string `json:"code"`
					Message string `json:"message"`
				}
				require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &response))
				require.Equal(t, tt.code, response.Code)
				require.Equal(t, tt.message, response.Message)
				require.Len(t, repo.UpdateCalls(), 1)
				require.Len(t, repo.GetByUUIDCalls(), 2, "must not refetch after a failed update")
			})
		}
	}
}

// A document naming another provider must not update the one in the path.
func TestUpdateLLMProvider_RejectsAMismatchedName(t *testing.T) {
	providerUUID := uuid.New()
	const ouID = "ou-acme"
	existing := &gwmodels.LLMProvider{
		UUID:          providerUUID,
		Artifact:      &gwmodels.Artifact{UUID: providerUUID, OUID: ouID, Handle: "provider-b", Version: "v1.0"},
		Configuration: gwmodels.LLMProviderConfig{Name: "Provider B", Version: "v1.0"},
	}
	repo := &gwrepomocks.LLMProviderRepositoryMock{
		GetByUUIDFunc: func(string, string) (*gwmodels.LLMProvider, error) { return existing, nil },
	}
	ctrl := NewLLMController(nil, gwsvc.NewLLMProviderService(nil, repo, nil, nil, nil, nil, nil, nil, nil, nil), nil, nil, nil, nil, nil, allowAll())
	body := `{"apiVersion":"ai-control-plane.choreolabs.com/v1","kind":"LlmProvider","metadata":{"name":"provider-a"},` +
		`"spec":{"displayName":"Provider A"}}`
	req := httptest.NewRequest(http.MethodPut, "/llm-providers/"+providerUUID.String(), strings.NewReader(body))
	req.SetPathValue(gwutil.PathParamProviderId, providerUUID.String())
	req = req.WithContext(modkit.WithOrgID(middleware.WithResolvedOrg(req.Context(), middleware.ResolvedOrg{OUID: ouID}), ouID))
	recorder := httptest.NewRecorder()

	ctrl.UpdateLLMProvider(recorder, req)

	require.Equal(t, http.StatusBadRequest, recorder.Code, recorder.Body.String())
	require.Contains(t, recorder.Body.String(), "metadata.name does not match")
	require.Empty(t, repo.UpdateCalls())
}

// allowAll is a permission checker that holds every permission, for tests that exercise the handler past its checks.
func allowAll() *gwsvc.Permissions {
	perms := gwsvc.NewPermissions()
	perms.Use(func(context.Context, string) bool { return true })
	return perms
}

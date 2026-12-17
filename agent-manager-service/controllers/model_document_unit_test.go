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

package controllers

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/modelv1"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// A Model document names its targets' providers by handle, and a document read back as input gives the same Model.
func TestModelDocumentRoundTrip(t *testing.T) {
	created := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	m := &models.ModelResponse{
		UUID: "m-1", Handle: "gpt", DisplayName: "GPT", Description: "d", Version: "v1.0", ModelName: "gpt-4o",
		Endpoints: []string{"openai", "partners"},
		Targets: []models.ModelTargetResponse{
			{ProviderID: "p-1", Provider: "openai-prod", Name: "gpt-4o"},
			{ProviderID: "p-2", Provider: "azure-eu", Name: "gpt-4o", Alias: "az"},
		},
		Routing: &models.ModelRouting{
			Policy: models.ModelRoutingPolicy{Name: "model-round-robin", Version: "v1"}, Params: map[string]any{"k": "v"},
		},
		CreatedBy: "alice", CreatedAt: created, UpdatedAt: created.Add(time.Hour),
	}
	managed := map[string]*models.ManagedStatus{"m-1": {Manager: "ai-gateway", SourceLabel: "gw-1", EditableFields: []string{"description"}}}

	doc := modelDocument(m, managed)

	assert.Equal(t, kindModel, doc.Kind)
	assert.Equal(t, documentGroupVersion, doc.ApiVersion)
	assert.Equal(t, "gpt", doc.Metadata.Name)
	assert.Equal(t, "m-1", doc.Metadata.GetUid())
	require.Len(t, doc.Spec.Targets, 2)
	assert.Equal(t, apiv1.ModelTarget{Provider: "openai-prod", Name: "gpt-4o"}, doc.Spec.Targets[0], "no provider id, no empty alias")
	assert.Equal(t, "az", doc.Spec.Targets[1].GetAlias())
	require.NotNil(t, doc.Spec.Routing)
	assert.Equal(t, "model-round-robin", doc.Spec.Routing.Policy.Name)
	require.NotNil(t, doc.Status)
	assert.Equal(t, "alice", *doc.Status.CreatedBy)
	require.NotNil(t, doc.Status.Managed)
	assert.Equal(t, "gw-1", doc.Status.Managed.SourceLabel)
	assert.Equal(t, created, *doc.Metadata.CreationTimestamp)
	assert.Equal(t, created.Add(time.Hour), *doc.Status.UpdateTimestamp)

	in := modelInput(&doc)
	assert.Equal(t, repositories.ModelInput{
		Handle: "gpt", DisplayName: "GPT", Description: "d", Version: "v1.0", ModelName: "gpt-4o",
		Endpoints: []string{"openai", "partners"},
		Targets: []repositories.ModelTargetInput{
			{Provider: "openai-prod", Name: "gpt-4o"}, {Provider: "azure-eu", Name: "gpt-4o", Alias: "az"},
		},
		Routing: m.Routing,
	}, in)

	bare := modelDocument(&models.ModelResponse{Handle: "x"}, nil)
	assert.Nil(t, bare.Metadata.Uid)
	assert.Nil(t, bare.Metadata.CreationTimestamp)
	assert.Nil(t, bare.Spec.Routing)
	assert.Nil(t, bare.Status.Managed)
}

func TestModelListPages(t *testing.T) {
	list := modelList([]*models.ModelResponse{{Handle: "a"}, {Handle: "b"}}, nil, 2, 4, 9)
	assert.Equal(t, int32(2), list.Count)
	assert.Equal(t, int32(9), *list.Pagination.Total)
	assert.Equal(t, int32(4), *list.Pagination.Offset)
	assert.Equal(t, "b", list.List[1].Metadata.Name)
}

// The built-in endpoint says so, and every endpoint says how many Models name it.
func TestModelEndpointDocument(t *testing.T) {
	builtIn := models.BuiltInModelEndpoint("org")
	builtIn.ModelCount = 3
	doc := modelEndpointDocument(&builtIn, nil)
	assert.Equal(t, kindModelEndpoint, doc.Kind)
	assert.Nil(t, doc.Metadata.Uid, "the built-in endpoint has no id until a gateway pushes it")
	require.NotNil(t, doc.Status.BuiltIn)
	assert.True(t, *doc.Status.BuiltIn)
	assert.Equal(t, int32(3), *doc.Status.ModelCount)
	assert.Equal(t, models.BuiltInModelEndpointContext, doc.Spec.Context)
	assert.Equal(t, "openai", doc.Spec.GetInboundFormat())

	e := &models.ModelEndpointResponse{UUID: "e-1", Handle: "partners", Version: "v1.0", Context: "/partners/v1", InboundFormat: "anthropic"}
	doc = modelEndpointDocument(e, nil)
	assert.Nil(t, doc.Status.BuiltIn)
	assert.Equal(t, int32(0), *doc.Status.ModelCount)
	assert.Equal(t, repositories.ModelEndpointInput{
		Handle: "partners", Version: "v1.0", Context: "/partners/v1", InboundFormat: "anthropic",
	}, modelEndpointInput(&doc))
}

func TestWriteModelError(t *testing.T) {
	cases := []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"not found", utils.ErrModelNotFound, http.StatusNotFound, utils.ErrCodeModelNotFound},
		{"exists", utils.ErrModelExists, http.StatusConflict, utils.ErrCodeModelAlreadyExists},
		{"modelName taken", fmt.Errorf("save: %w", utils.ErrModelNameInUse), http.StatusConflict, utils.ErrCodeModelNameInUse},
		{"endpoint not found", utils.ErrModelEndpointNotFound, http.StatusNotFound, utils.ErrCodeModelEndpointNotFound},
		{"endpoint exists", utils.ErrModelEndpointExists, http.StatusConflict, utils.ErrCodeModelEndpointAlreadyExists},
		{"built-in endpoint", utils.ErrModelEndpointBuiltIn, http.StatusBadRequest, utils.ErrCodeModelEndpointBuiltIn},
		{"a module's refusal", &modelv1.Refusal{Code: "MODEL_ENDPOINT_UNSERVABLE", Message: "no"}, http.StatusConflict, "MODEL_ENDPOINT_UNSERVABLE"},
		{"invalid", httpx.NewInvalidInputError("Invalid model", "spec.version"), http.StatusBadRequest, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			writeModelError(rec, tc.err, "failed")
			assert.Equal(t, tc.status, rec.Code)
			if tc.code != "" {
				var body httpx.ErrorResponse
				require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
				assert.Equal(t, tc.code, body.Code)
			}
		})
	}

	rec := httptest.NewRecorder()
	writeModelError(rec, &repositories.ModelEndpointInUseError{Endpoint: "partners", Models: []string{"a", "b"}}, "failed")
	assert.Equal(t, http.StatusConflict, rec.Code)
	var body struct {
		Code           string `json:"code"`
		AdditionalData struct {
			Models []struct {
				Model string `json:"model"`
			} `json:"models"`
		} `json:"additionalData"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	assert.Equal(t, utils.ErrCodeModelEndpointInUse, body.Code)
	require.Len(t, body.AdditionalData.Models, 2, "the Models that name the endpoint")
	assert.Equal(t, "b", body.AdditionalData.Models[1].Model)

	rec = httptest.NewRecorder()
	writeModelError(rec, errors.New("boom"), "failed")
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
}

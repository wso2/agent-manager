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
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsvc"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
)

// templatesFixture is an authenticated gateway of ou-1, whose organization has the template acme-llm beside the
// built-in openai; reading acme-llm's gateway settings fails when settingsErr is set.
func templatesFixture(t *testing.T, settingsErr error) secretsFixture {
	t.Helper()
	f := newSecretsFixture(t, noDeployments)
	core := &gwtest.Core{GetLLMProviderTemplateFunc: func(_ context.Context, orgID, handle string) (modkit.LLMProviderTemplate, error) {
		if orgID != "ou-1" {
			return modkit.LLMProviderTemplate{}, modkit.ErrNotFound
		}
		switch handle {
		case "acme-llm":
			return modkit.LLMProviderTemplate{Handle: "acme-llm", DisplayName: "Acme"}, nil
		case "openai":
			return modkit.LLMProviderTemplate{Handle: "openai", BuiltIn: true}, nil
		}
		return modkit.LLMProviderTemplate{}, modkit.ErrNotFound
	}}
	repo := &gwrepomocks.LLMProviderTemplateConfigRepositoryMock{
		GetFunc: func(string, string) (gwmodels.TokenExtraction, error) { return gwmodels.TokenExtraction{}, settingsErr },
	}
	f.controller.templateConfigs = gwsvc.NewLLMProviderTemplateConfigService(repo, core)
	return f
}

func (f secretsFixture) template(token, handle string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodGet, "/llm-provider-templates/"+handle, nil)
	request.SetPathValue("templateHandle", handle)
	if token != "" {
		request.Header.Set("api-key", token)
	}
	recorder := httptest.NewRecorder()
	f.controller.GetLLMProviderTemplate(recorder, request)
	return recorder
}

func TestGetLLMProviderTemplateServesTheOrganizationsTemplateAsAZip(t *testing.T) {
	f := templatesFixture(t, nil)

	got := f.template(f.token, "acme-llm")

	require.Equal(t, http.StatusOK, got.Code, got.Body.String())
	assert.Equal(t, "application/zip", got.Header().Get("Content-Type"))
	assert.Contains(t, got.Header().Get("Content-Disposition"), `filename="llm-provider-template-acme-llm.zip"`)
	r, err := zip.NewReader(bytes.NewReader(got.Body.Bytes()), int64(got.Body.Len()))
	require.NoError(t, err)
	require.Len(t, r.File, 1)
	assert.Equal(t, "llm-provider-template-acme-llm.yaml", r.File[0].Name)
	entry, err := r.File[0].Open()
	require.NoError(t, err)
	content, err := io.ReadAll(entry)
	require.NoError(t, err)
	assert.Contains(t, string(content), "kind: LlmProviderTemplate")
	assert.Contains(t, string(content), "name: acme-llm")
}

// The gateway ships the built-in templates, so the control plane serves only an organization's own; the gateway
// keeps what it has on a 404.
func TestGetLLMProviderTemplateOfABuiltInOrUnknownHandleIsNotFound(t *testing.T) {
	f := templatesFixture(t, nil)

	assert.Equal(t, http.StatusNotFound, f.template(f.token, "openai").Code)
	assert.Equal(t, http.StatusNotFound, f.template(f.token, "missing").Code)
	assert.Equal(t, http.StatusBadRequest, f.template(f.token, "").Code)
}

func TestGetLLMProviderTemplateFailsWhenItCannotBeRead(t *testing.T) {
	f := templatesFixture(t, errors.New("database unavailable"))

	assert.Equal(t, http.StatusInternalServerError, f.template(f.token, "acme-llm").Code,
		"a failed read is not reported as not found, which would leave the gateway on an old template")
}

func TestGetLLMProviderTemplateNeedsTheGatewaysToken(t *testing.T) {
	f := templatesFixture(t, nil)

	assert.Equal(t, http.StatusUnauthorized, f.template("", "acme-llm").Code)
	assert.Equal(t, http.StatusUnauthorized, f.template("wrong-token", "acme-llm").Code)
}

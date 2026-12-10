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

package services

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/repositories/repomocks"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// providerService is the provider service on repo, with the built-in templates and no organization templates.
func providerService(repo *repomocks.LLMProviderRepositoryMock) LLMProviderService {
	templates := NewLLMProviderTemplateService(&repomocks.LLMProviderTemplateRepositoryMock{
		GetFunc: func(context.Context, string, string) (*models.LLMProviderTemplateResponse, error) {
			return nil, utils.ErrLLMProviderTemplateNotFound
		},
	})
	return NewLLMProviderService(repo, templates)
}

// storing records what the repository is asked to create.
func storing(got *repositories.LLMProviderInput) *repomocks.LLMProviderRepositoryMock {
	return &repomocks.LLMProviderRepositoryMock{
		CreateFunc: func(_ context.Context, _ string, in repositories.LLMProviderInput) (*models.LLMProviderResponse, error) {
			*got = in
			return &models.LLMProviderResponse{Handle: in.Handle}, nil
		},
	}
}

func ptr(s string) *string { return &s }

// A provider takes what its template supplies and the caller left out: the main URL, the auth scheme and the
// prefix of a new credential.
func TestLLMProviderCreateFillsTheTemplateDefaults(t *testing.T) {
	var got repositories.LLMProviderInput
	_, err := providerService(storing(&got)).Create(context.Background(), "ou", repositories.LLMProviderInput{
		Handle: "openai-main", DisplayName: "OpenAI", Template: "openai",
		Upstream: models.LLMProviderUpstream{Main: &models.LLMProviderEndpoint{
			Auth: &models.LLMProviderEndpointAuth{Value: ptr("sk-1")},
		}},
	})
	require.NoError(t, err)
	main := got.Upstream.Main
	require.NotNil(t, main)
	assert.Equal(t, "https://api.openai.com/v1", main.URL)
	assert.Equal(t, "api-key", main.Auth.Type)
	assert.Equal(t, "Authorization", main.Auth.Header)
	assert.Equal(t, "Bearer sk-1", *main.Auth.Value)
}

// What the caller sets wins over the template, and a kept credential (no value) gets no prefix.
func TestLLMProviderCreateKeepsWhatTheCallerSet(t *testing.T) {
	var got repositories.LLMProviderInput
	_, err := providerService(storing(&got)).Create(context.Background(), "ou", repositories.LLMProviderInput{
		Handle: "openai-own", DisplayName: "OpenAI", Template: "openai",
		Upstream: models.LLMProviderUpstream{Main: &models.LLMProviderEndpoint{
			URL: "https://proxy.internal/v1", Auth: &models.LLMProviderEndpointAuth{Type: "api-key", Header: "x-key"},
		}},
	})
	require.NoError(t, err)
	assert.Equal(t, "https://proxy.internal/v1", got.Upstream.Main.URL)
	assert.Equal(t, "x-key", got.Upstream.Main.Auth.Header)
	assert.Nil(t, got.Upstream.Main.Auth.Value)
}

// A provider is refused before it is stored when its handle, template, upstream or auth type is wrong.
func TestLLMProviderCreateRefusals(t *testing.T) {
	endpoint := &models.LLMProviderEndpoint{URL: "https://llm.example.com"}
	for name, in := range map[string]repositories.LLMProviderInput{
		"bad handle":       {Handle: "bad handle", DisplayName: "x", Template: "openai"},
		"no template":      {Handle: "p", DisplayName: "x", Upstream: models.LLMProviderUpstream{Main: endpoint}},
		"unknown template": {Handle: "p", DisplayName: "x", Template: "missing", Upstream: models.LLMProviderUpstream{Main: endpoint}},
		"bad auth type": {Handle: "p", DisplayName: "x", Template: "openai", Upstream: models.LLMProviderUpstream{
			Sandbox: &models.LLMProviderEndpoint{URL: "https://s", Auth: &models.LLMProviderEndpointAuth{Type: "basic"}},
		}},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := providerService(&repomocks.LLMProviderRepositoryMock{}).Create(context.Background(), "ou", in)
			require.Error(t, err)
			assert.NotNil(t, httpx.IsValidationError(err), "a 400, got %v", err)
		})
	}
}

// An update gets no auth block from the template: an endpoint sent without one loses its credential.
func TestLLMProviderUpdateAddsNoAuthBlock(t *testing.T) {
	var got repositories.LLMProviderInput
	repo := &repomocks.LLMProviderRepositoryMock{
		UpdateFunc: func(_ context.Context, _ string, in repositories.LLMProviderInput) (*models.LLMProviderResponse, error) {
			got = in
			return &models.LLMProviderResponse{Handle: in.Handle}, nil
		},
	}
	_, err := providerService(repo).Update(context.Background(), "ou", repositories.LLMProviderInput{
		Handle: "openai-main", DisplayName: "OpenAI", Template: "openai",
		Upstream: models.LLMProviderUpstream{Main: &models.LLMProviderEndpoint{}},
	})
	require.NoError(t, err)
	assert.Equal(t, "https://api.openai.com/v1", got.Upstream.Main.URL, "the URL still comes from the template")
	assert.Nil(t, got.Upstream.Main.Auth)
}

// An empty api-key value is refused on either endpoint, on create and update: removing a credential is dropping
// the auth block (or type none), never an empty value.
func TestLLMProviderEmptyAPIKeyValueIsRefused(t *testing.T) {
	emptyKey := func(v string) *models.LLMProviderEndpoint {
		return &models.LLMProviderEndpoint{URL: "https://llm.example.com", Auth: &models.LLMProviderEndpointAuth{
			Type: "api-key", Header: "Authorization", Value: ptr(v),
		}}
	}
	ok := &models.LLMProviderEndpoint{URL: "https://llm.example.com"}
	repo := &repomocks.LLMProviderRepositoryMock{}
	for name, up := range map[string]models.LLMProviderUpstream{
		"main empty":         {Main: emptyKey("")},
		"main blank":         {Main: emptyKey("  ")},
		"sandbox empty":      {Main: ok, Sandbox: emptyKey("")},
		"template auth type": {Main: &models.LLMProviderEndpoint{Auth: &models.LLMProviderEndpointAuth{Value: ptr("")}}},
	} {
		in := repositories.LLMProviderInput{Handle: "p", DisplayName: "x", Template: "openai", Upstream: up}
		t.Run(name+" create", func(t *testing.T) {
			_, err := providerService(repo).Create(context.Background(), "ou", in)
			require.Error(t, err)
			v := httpx.IsValidationError(err)
			require.NotNil(t, v, "a 400, got %v", err)
			assert.Contains(t, v.Reason, "auth.value is empty")
		})
		t.Run(name+" update", func(t *testing.T) {
			_, err := providerService(repo).Update(context.Background(), "ou", in)
			require.Error(t, err)
			assert.NotNil(t, httpx.IsValidationError(err), "a 400, got %v", err)
		})
	}
	assert.Empty(t, repo.CreateCalls())
	assert.Empty(t, repo.UpdateCalls())
}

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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/repositories/repomocks"
)

const acmeOpenAPISpec = "openapi: 3.0.0\ninfo: {title: Acme, version: '1'}\n" +
	"servers:\n  - url: https://inference.acme.example/v1\npaths:\n  /chat/completions:\n    post: {}\n"

// templateRowStore keeps what the service writes the way the database does: identity columns and the
// serialized configuration only, so every read goes back through deserializeConfiguration.
func templateRowStore() *repomocks.LLMProviderTemplateRepositoryMock {
	var row *models.LLMProviderTemplate
	save := func(t *models.LLMProviderTemplate) error {
		row = &models.LLMProviderTemplate{
			UUID:          t.UUID,
			OUID:          t.OUID,
			Handle:        t.Handle,
			Name:          t.Name,
			Description:   t.Description,
			CreatedBy:     t.CreatedBy,
			Configuration: t.Configuration,
		}
		return nil
	}
	return &repomocks.LLMProviderTemplateRepositoryMock{
		ExistsFunc: func(templateID, orgUUID string) (bool, error) { return row != nil, nil },
		CreateFunc: save,
		UpdateFunc: save,
		GetByHandleFunc: func(templateHandle, orgUUID string) (*models.LLMProviderTemplate, error) {
			if row == nil {
				return nil, gorm.ErrRecordNotFound
			}
			copied := *row
			return &copied, nil
		},
	}
}

func acmeTemplateWithSpec() *models.LLMProviderTemplate {
	return &models.LLMProviderTemplate{
		Handle:       "acme-llm",
		Name:         "Acme Inference",
		PromptTokens: &models.ExtractionIdentifier{Location: "payload", Identifier: "$.usage.prompt_tokens"},
		OpenAPISpec:  acmeOpenAPISpec,
	}
}

func TestLLMProviderTemplateOpenAPI_CreateStoresAndReturnsSpec(t *testing.T) {
	repo := templateRowStore()
	svc := newTemplateManifestService(repo)

	created, err := svc.Create(templateManifestOUID, "jane", acmeTemplateWithSpec())
	require.NoError(t, err)

	assert.Equal(t, acmeOpenAPISpec, created.OpenAPISpec, "the spec comes back from the stored configuration")
	assert.Contains(t, repo.CreateCalls()[0].T.Configuration, `"openapi":`, "the spec is kept in the configuration column")

	fetched, err := svc.Get(templateManifestOUID, "acme-llm")
	require.NoError(t, err)
	assert.Equal(t, acmeOpenAPISpec, fetched.OpenAPISpec)
}

func TestLLMProviderTemplateOpenAPI_UpdateWithoutSpecClearsIt(t *testing.T) {
	repo := templateRowStore()
	svc := newTemplateManifestService(repo)
	_, err := svc.Create(templateManifestOUID, "jane", acmeTemplateWithSpec())
	require.NoError(t, err)

	// An update replaces the whole template: a client that leaves the spec out removes it.
	updates := acmeTemplateWithSpec()
	updates.OpenAPISpec = ""
	updated, err := svc.Update(templateManifestOUID, "acme-llm", updates)
	require.NoError(t, err)

	assert.Empty(t, updated.OpenAPISpec)
	assert.NotContains(t, repo.UpdateCalls()[0].T.Configuration, `"openapi"`)
}

func TestLLMProviderTemplateOpenAPI_TemplateWithoutSpecStoresNoKey(t *testing.T) {
	repo := templateRowStore()
	svc := newTemplateManifestService(repo)
	template := acmeTemplateWithSpec()
	template.OpenAPISpec = ""

	created, err := svc.Create(templateManifestOUID, "jane", template)
	require.NoError(t, err)

	assert.Empty(t, created.OpenAPISpec)
	assert.NotContains(t, repo.CreateCalls()[0].T.Configuration, `"openapi"`)
}

func TestLLMProviderTemplateOpenAPI_ManifestNeverCarriesSpec(t *testing.T) {
	repo := templateRowStore()
	svc := newTemplateManifestService(repo)
	_, err := svc.Create(templateManifestOUID, "jane", acmeTemplateWithSpec())
	require.NoError(t, err)

	manifest, err := svc.GetCustomTemplateManifest(templateManifestOUID, "acme-llm")
	require.NoError(t, err)

	parsed := parseTemplateManifest(t, manifest)
	assert.NotContains(t, parsed.Spec, "openapi", "the spec is authoring data; gateways never receive it")
	assert.NotContains(t, manifest, "/chat/completions")
	assert.Equal(t, map[string]any{"location": "payload", "identifier": "$.usage.prompt_tokens"}, parsed.Spec["promptTokens"])
}

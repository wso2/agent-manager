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
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/repositories/repomocks"
	"github.com/wso2/agent-manager/agent-manager-service/resources"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

const templateManifestOUID = "ou-templates"

// acmeTemplateRow is a custom template as the repository returns it: identity columns plus the
// serialized configuration the service deserializes.
func acmeTemplateRow() *models.LLMProviderTemplate {
	return &models.LLMProviderTemplate{
		Handle: "acme-llm",
		Name:   "Acme Inference",
		OUID:   templateManifestOUID,
		Configuration: `{"metadata":{"endpointUrl":"https://inference.acme.example/v1",` +
			`"auth":{"type":"api-key","header":"X-Acme-Key"}},` +
			`"promptTokens":{"location":"payload","identifier":"$.meta.tokens.in"},` +
			`"completionTokens":{"location":"payload","identifier":"$.meta.tokens.out"},` +
			`"remainingTokens":{"location":"header","identifier":"x-acme-tokens-left"},` +
			`"responseModel":{"location":"payload","identifier":"$.meta.model_used"}}`,
	}
}

func newTemplateManifestService(repo *repomocks.LLMProviderTemplateRepositoryMock) *LLMProviderTemplateService {
	store := NewLLMTemplateStore()
	store.Load(resources.BuiltInLLMProviderTemplates)
	return NewLLMProviderTemplateService(repo, store, &repomocks.GatewayRepositoryMock{
		GetByOrganizationIDFunc: func(context.Context, string) ([]*models.Gateway, error) { return []*models.Gateway{}, nil },
	}, NewGatewayEventsService(&recordingEventHub{}))
}

type renderedTemplateManifest struct {
	APIVersion string `yaml:"apiVersion"`
	Kind       string `yaml:"kind"`
	Metadata   struct {
		Name string `yaml:"name"`
	} `yaml:"metadata"`
	Spec map[string]any `yaml:"spec"`
}

func parseTemplateManifest(t *testing.T, manifest string) renderedTemplateManifest {
	t.Helper()
	var out renderedTemplateManifest
	require.NoError(t, yaml.Unmarshal([]byte(manifest), &out))
	return out
}

func TestGetCustomTemplateManifest_RendersOrgTemplate(t *testing.T) {
	repo := &repomocks.LLMProviderTemplateRepositoryMock{
		GetByHandleFunc: func(templateHandle, orgUUID string) (*models.LLMProviderTemplate, error) {
			return acmeTemplateRow(), nil
		},
	}
	svc := newTemplateManifestService(repo)

	manifest, err := svc.GetCustomTemplateManifest(templateManifestOUID, "acme-llm")
	require.NoError(t, err)

	calls := repo.GetByHandleCalls()
	require.Len(t, calls, 1)
	assert.Equal(t, "acme-llm", calls[0].TemplateHandle)
	assert.Equal(t, templateManifestOUID, calls[0].OrgUUID, "the lookup is scoped to the caller's organization")

	parsed := parseTemplateManifest(t, manifest)
	assert.Equal(t, "gateway.api-platform.wso2.com/v1", parsed.APIVersion)
	assert.Equal(t, "LlmProviderTemplate", parsed.Kind)
	assert.Equal(t, "acme-llm", parsed.Metadata.Name, "metadata.name is the handle a provider's spec.template references")
	assert.Equal(t, "Acme Inference", parsed.Spec["displayName"])
	assert.Equal(t, map[string]any{"location": "payload", "identifier": "$.meta.tokens.in"}, parsed.Spec["promptTokens"])
	assert.Equal(t, map[string]any{"location": "header", "identifier": "x-acme-tokens-left"}, parsed.Spec["remainingTokens"])
	assert.NotContains(t, parsed.Spec, "totalTokens", "an unset extraction field is not rendered")
	assert.NotContains(t, manifest, "endpointUrl", "the metadata block is authoring data the gateway never reads")
	assert.NotContains(t, manifest, "X-Acme-Key")
}

func TestGetCustomTemplateManifest_BuiltInHandleIsNotFound(t *testing.T) {
	repo := &repomocks.LLMProviderTemplateRepositoryMock{
		GetByHandleFunc: func(templateHandle, orgUUID string) (*models.LLMProviderTemplate, error) {
			return nil, gorm.ErrRecordNotFound
		},
	}
	svc := newTemplateManifestService(repo)

	_, err := svc.GetCustomTemplateManifest(templateManifestOUID, "openai")
	assert.ErrorIs(t, err, utils.ErrLLMProviderTemplateNotFound,
		"built-in templates are never served: every gateway ships its own")
}

func TestGetCustomTemplateManifest_UnknownHandleIsNotFound(t *testing.T) {
	repo := &repomocks.LLMProviderTemplateRepositoryMock{
		GetByHandleFunc: func(templateHandle, orgUUID string) (*models.LLMProviderTemplate, error) {
			return nil, gorm.ErrRecordNotFound
		},
	}
	svc := newTemplateManifestService(repo)

	_, err := svc.GetCustomTemplateManifest(templateManifestOUID, "no-such-template")
	assert.ErrorIs(t, err, utils.ErrLLMProviderTemplateNotFound)
}

func TestGetCustomTemplateManifest_RepositoryErrorIsNotMaskedAsNotFound(t *testing.T) {
	dbErr := errors.New("connection reset")
	repo := &repomocks.LLMProviderTemplateRepositoryMock{
		GetByHandleFunc: func(templateHandle, orgUUID string) (*models.LLMProviderTemplate, error) {
			return nil, dbErr
		},
	}
	svc := newTemplateManifestService(repo)

	_, err := svc.GetCustomTemplateManifest(templateManifestOUID, "acme-llm")
	require.Error(t, err)
	assert.ErrorIs(t, err, dbErr)
	assert.NotErrorIs(t, err, utils.ErrLLMProviderTemplateNotFound)
}

func TestGetCustomTemplateManifest_InvalidHandleRejectedBeforeLookup(t *testing.T) {
	// GetByHandleFunc is left nil: reaching the repository would panic.
	svc := newTemplateManifestService(&repomocks.LLMProviderTemplateRepositoryMock{})

	for _, handle := range []string{"", "../secrets", "acme llm", "acme/llm"} {
		_, err := svc.GetCustomTemplateManifest(templateManifestOUID, handle)
		assert.ErrorIs(t, err, utils.ErrInvalidInput, "handle %q", handle)
	}
}

func TestRenderLLMProviderTemplate_SparseTemplate(t *testing.T) {
	manifest, err := RenderLLMProviderTemplate(&models.LLMProviderTemplate{Handle: "bare", Name: "Bare"})
	require.NoError(t, err)

	parsed := parseTemplateManifest(t, manifest)
	assert.Equal(t, map[string]any{"displayName": "Bare"}, parsed.Spec,
		"a template with no extraction fields renders only displayName")
	assert.NotContains(t, manifest, "{}")
}

func TestRenderLLMProviderTemplate_DropsEmptyIdentifier(t *testing.T) {
	manifest, err := RenderLLMProviderTemplate(&models.LLMProviderTemplate{
		Handle:       "acme-llm",
		Name:         "Acme",
		PromptTokens: &models.ExtractionIdentifier{Location: "payload", Identifier: "  "},
		TotalTokens:  &models.ExtractionIdentifier{Location: "payload", Identifier: "$.usage.total"},
	})
	require.NoError(t, err)

	parsed := parseTemplateManifest(t, manifest)
	assert.NotContains(t, parsed.Spec, "promptTokens", "an identifier with nothing to extract is dropped")
	assert.Contains(t, parsed.Spec, "totalTokens")
}

func TestRenderLLMProviderTemplate_DisplayNameFallsBackToHandle(t *testing.T) {
	manifest, err := RenderLLMProviderTemplate(&models.LLMProviderTemplate{Handle: "acme-llm"})
	require.NoError(t, err)
	assert.Equal(t, "acme-llm", parseTemplateManifest(t, manifest).Spec["displayName"])
}

func TestRenderLLMProviderTemplate_RequiresHandle(t *testing.T) {
	_, err := RenderLLMProviderTemplate(nil)
	require.Error(t, err)
	_, err = RenderLLMProviderTemplate(&models.LLMProviderTemplate{Name: "No handle"})
	require.Error(t, err)
}

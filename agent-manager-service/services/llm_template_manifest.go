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
	"errors"
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/wso2/agent-manager/agent-manager-service/models"
)

const kindLLMProviderTemplate = "LlmProviderTemplate"

// llmProviderTemplateManifest is the gateway's LlmProviderTemplate resource. It carries only what the gateway
// consumes at request time — the display name and the extraction identifiers. The template's metadata block
// (endpoint, auth, logo, OpenAPI spec) is authoring data the gateway never reads, so it is not rendered.
type llmProviderTemplateManifest struct {
	APIVersion string                          `yaml:"apiVersion"`
	Kind       string                          `yaml:"kind"`
	Metadata   llmProviderTemplateManifestMeta `yaml:"metadata"`
	Spec       llmProviderTemplateManifestSpec `yaml:"spec"`
}

type llmProviderTemplateManifestMeta struct {
	Name string `yaml:"name"`
}

type llmProviderTemplateManifestSpec struct {
	DisplayName      string                        `yaml:"displayName"`
	PromptTokens     *manifestExtractionIdentifier `yaml:"promptTokens,omitempty"`
	CompletionTokens *manifestExtractionIdentifier `yaml:"completionTokens,omitempty"`
	TotalTokens      *manifestExtractionIdentifier `yaml:"totalTokens,omitempty"`
	RemainingTokens  *manifestExtractionIdentifier `yaml:"remainingTokens,omitempty"`
	RequestModel     *manifestExtractionIdentifier `yaml:"requestModel,omitempty"`
	ResponseModel    *manifestExtractionIdentifier `yaml:"responseModel,omitempty"`
}

type manifestExtractionIdentifier struct {
	Location   string `yaml:"location"`
	Identifier string `yaml:"identifier"`
}

// toManifestIdentifier drops an identifier with no identifier string: the gateway has nothing to extract with it.
func toManifestIdentifier(id *models.ExtractionIdentifier) *manifestExtractionIdentifier {
	if id == nil || strings.TrimSpace(id.Identifier) == "" {
		return nil
	}
	return &manifestExtractionIdentifier{Location: id.Location, Identifier: id.Identifier}
}

// RenderLLMProviderTemplate renders a template as the gateway's LlmProviderTemplate manifest: metadata.name is the
// handle a provider's spec.template references, spec.displayName the template's name, and each extraction field is
// rendered only when set.
func RenderLLMProviderTemplate(template *models.LLMProviderTemplate) (string, error) {
	if template == nil {
		return "", errors.New("template is required")
	}
	if strings.TrimSpace(template.Handle) == "" {
		return "", errors.New("template handle is required")
	}
	displayName := template.Name
	if strings.TrimSpace(displayName) == "" {
		displayName = template.Handle
	}

	manifest := llmProviderTemplateManifest{
		APIVersion: apiVersionLLMProvider,
		Kind:       kindLLMProviderTemplate,
		Metadata:   llmProviderTemplateManifestMeta{Name: template.Handle},
		Spec: llmProviderTemplateManifestSpec{
			DisplayName:      displayName,
			PromptTokens:     toManifestIdentifier(template.PromptTokens),
			CompletionTokens: toManifestIdentifier(template.CompletionTokens),
			TotalTokens:      toManifestIdentifier(template.TotalTokens),
			RemainingTokens:  toManifestIdentifier(template.RemainingTokens),
			RequestModel:     toManifestIdentifier(template.RequestModel),
			ResponseModel:    toManifestIdentifier(template.ResponseModel),
		},
	}

	out, err := yaml.Marshal(&manifest)
	if err != nil {
		return "", fmt.Errorf("failed to marshal LLM provider template manifest: %w", err)
	}
	return string(out), nil
}

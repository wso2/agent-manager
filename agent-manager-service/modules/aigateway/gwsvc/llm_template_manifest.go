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

package gwsvc

import (
	"errors"
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
)

// llmProviderTemplateManifest is the gateway's LlmProviderTemplate resource. It carries only what the gateway
// consumes at request time: the display name and where it finds token counts and models. The core's part of the
// template (endpoint, auth, logo, OpenAPI spec) is what a provider starts with; the gateway never reads it.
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
func toManifestIdentifier(id *gwmodels.ExtractionIdentifier) *manifestExtractionIdentifier {
	if id == nil || strings.TrimSpace(id.Identifier) == "" {
		return nil
	}
	return &manifestExtractionIdentifier{Location: id.Location, Identifier: id.Identifier}
}

// RenderLLMProviderTemplate renders the core's template with the module's token settings as the gateway's
// LlmProviderTemplate: metadata.name is the handle a provider's spec.template names, spec.displayName the
// template's display name (its handle when it has none), and each extraction field only when set.
func RenderLLMProviderTemplate(t modkit.LLMProviderTemplate, cfg gwmodels.TokenExtraction) (string, error) {
	if strings.TrimSpace(t.Handle) == "" {
		return "", errors.New("template handle is required")
	}
	displayName := t.DisplayName
	if strings.TrimSpace(displayName) == "" {
		displayName = t.Handle
	}
	manifest := llmProviderTemplateManifest{
		APIVersion: apiVersionLLMProvider,
		Kind:       kindLLMProviderTemplate,
		Metadata:   llmProviderTemplateManifestMeta{Name: t.Handle},
		Spec: llmProviderTemplateManifestSpec{
			DisplayName:      displayName,
			PromptTokens:     toManifestIdentifier(cfg.PromptTokens),
			CompletionTokens: toManifestIdentifier(cfg.CompletionTokens),
			TotalTokens:      toManifestIdentifier(cfg.TotalTokens),
			RemainingTokens:  toManifestIdentifier(cfg.RemainingTokens),
			RequestModel:     toManifestIdentifier(cfg.RequestModel),
			ResponseModel:    toManifestIdentifier(cfg.ResponseModel),
		},
	}
	out, err := yaml.Marshal(&manifest)
	if err != nil {
		return "", fmt.Errorf("failed to marshal LLM provider template manifest: %w", err)
	}
	return string(out), nil
}

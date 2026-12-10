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

package gwmodels

import "time"

// LLMProviderTemplateConfig is the gateway settings of an organization's own
// LLM provider template, a core resource, keyed by its handle. Built-in
// templates' settings ship with the module (resources.BuiltInTokenExtraction).
type LLMProviderTemplateConfig struct {
	OUID           string    `gorm:"column:org_id;primaryKey"`
	TemplateHandle string    `gorm:"column:template_handle;primaryKey"`
	Configuration  string    `gorm:"column:configuration"` // TokenExtraction as JSON
	CreatedAt      time.Time `gorm:"column:created_at"`
	UpdatedAt      time.Time `gorm:"column:updated_at"`
}

// TableName returns the table name for the LLMProviderTemplateConfig model
func (LLMProviderTemplateConfig) TableName() string {
	return "mod_ai_gateway_llm_provider_templates"
}

// TokenExtraction is where the gateway finds token counts and model names in
// the traffic of providers on a template.
type TokenExtraction struct {
	PromptTokens     *ExtractionIdentifier `json:"promptTokens,omitempty"`
	CompletionTokens *ExtractionIdentifier `json:"completionTokens,omitempty"`
	TotalTokens      *ExtractionIdentifier `json:"totalTokens,omitempty"`
	RemainingTokens  *ExtractionIdentifier `json:"remainingTokens,omitempty"`
	RequestModel     *ExtractionIdentifier `json:"requestModel,omitempty"`
	ResponseModel    *ExtractionIdentifier `json:"responseModel,omitempty"`
}

// ExtractionIdentifier represents an extraction identifier for LLM metadata
type ExtractionIdentifier struct {
	Location   string `json:"location"`
	Identifier string `json:"identifier"`
}

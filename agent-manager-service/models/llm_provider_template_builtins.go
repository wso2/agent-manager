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

package models

const connectorsBase = "https://raw.githubusercontent.com/nomadxd/openapi-connectors/main/openapi/"

// BuiltInLLMProviderTemplates are the templates every organization has. They
// ship with the server, are read-only and are listed before the
// organization's own. Each call returns fresh values, so a caller may change
// what it gets.
func BuiltInLLMProviderTemplates() []LLMProviderTemplateResponse {
	bearer := func() *LLMProviderTemplateAuth {
		return &LLMProviderTemplateAuth{Type: "api-key", Header: "Authorization", ValuePrefix: "Bearer "}
	}
	apiKey := func(header string) *LLMProviderTemplateAuth {
		return &LLMProviderTemplateAuth{Type: "api-key", Header: header}
	}
	return []LLMProviderTemplateResponse{
		{Handle: "openai", DisplayName: "OpenAI", BuiltIn: true, Metadata: &LLMProviderTemplateMetadata{
			EndpointURL: "https://api.openai.com/v1", Auth: bearer(),
			LogoURL: connectorsBase + "openai/icon.png", OpenapiSpecURL: connectorsBase + "openai/openapi.yaml",
		}},
		{Handle: "anthropic", DisplayName: "Anthropic", BuiltIn: true, Metadata: &LLMProviderTemplateMetadata{
			EndpointURL: "https://api.anthropic.com", Auth: apiKey("x-api-key"),
			LogoURL: connectorsBase + "anthropic.claude/icon.png", OpenapiSpecURL: connectorsBase + "anthropic.claude/openapi.yaml",
		}},
		// "bearer" is not a gateway upstream auth type; api-key sets the header verbatim.
		{Handle: "awsbedrock", DisplayName: "AWS Bedrock", BuiltIn: true, Metadata: &LLMProviderTemplateMetadata{
			EndpointURL: "https://bedrock-runtime.us-east-1.amazonaws.com", Auth: bearer(),
			LogoURL: connectorsBase + "aws.bedrock/icon.png", OpenapiSpecURL: connectorsBase + "aws.bedrock/openapi.yaml",
		}},
		{Handle: "azure-openai", DisplayName: "Azure OpenAI", BuiltIn: true, Metadata: &LLMProviderTemplateMetadata{
			Auth:    apiKey("api-key"),
			LogoURL: connectorsBase + "azure.openai/icon.png", OpenapiSpecURL: connectorsBase + "azure.openai/openapi.yaml",
		}},
		{Handle: "azureai-foundry", DisplayName: "Azure AI Foundry", BuiltIn: true, Metadata: &LLMProviderTemplateMetadata{
			Auth: apiKey("api-key"), LogoURL: connectorsBase + "azure.openai/icon.png",
		}},
		{Handle: "gemini", DisplayName: "Gemini", BuiltIn: true, Metadata: &LLMProviderTemplateMetadata{
			EndpointURL: "https://generativelanguage.googleapis.com", Auth: apiKey("x-goog-api-key"),
		}},
		{Handle: "mistralai", DisplayName: "Mistral", BuiltIn: true, Metadata: &LLMProviderTemplateMetadata{
			EndpointURL: "https://api.mistral.ai", Auth: bearer(),
			LogoURL: connectorsBase + "mistral/icon.png", OpenapiSpecURL: connectorsBase + "mistral/openapi.yaml",
		}},
	}
}

// BuiltInLLMProviderTemplate is the built-in template with the handle, if there is one.
func BuiltInLLMProviderTemplate(handle string) (LLMProviderTemplateResponse, bool) {
	for _, t := range BuiltInLLMProviderTemplates() {
		if t.Handle == handle {
			return t, true
		}
	}
	return LLMProviderTemplateResponse{}, false
}

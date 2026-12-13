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

package resources

import "github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"

// BuiltInTokenExtraction is the gateway settings of the core's built-in LLM
// provider template with the handle, if the module has some. Each call
// returns fresh values, so a caller may change what it gets.
func BuiltInTokenExtraction(handle string) (gwmodels.TokenExtraction, bool) {
	at := func(location, identifier string) *gwmodels.ExtractionIdentifier {
		return &gwmodels.ExtractionIdentifier{Location: location, Identifier: identifier}
	}
	openAICompatible := func(remaining string) gwmodels.TokenExtraction {
		return gwmodels.TokenExtraction{
			PromptTokens:     at("payload", "$.usage.prompt_tokens"),
			CompletionTokens: at("payload", "$.usage.completion_tokens"),
			TotalTokens:      at("payload", "$.usage.total_tokens"),
			RemainingTokens:  at("header", remaining),
			RequestModel:     at("payload", "$.model"),
			ResponseModel:    at("payload", "$.model"),
		}
	}
	switch handle {
	case "openai", "azure-openai", "azureai-foundry", "mistralai":
		return openAICompatible("x-ratelimit-remaining-tokens"), true
	case "anthropic":
		return gwmodels.TokenExtraction{
			PromptTokens:     at("payload", "$.usage.input_tokens"),
			CompletionTokens: at("payload", "$.usage.output_tokens"),
			RemainingTokens:  at("header", "anthropic-ratelimit-tokens-remaining"),
			RequestModel:     at("payload", "$.model"),
			ResponseModel:    at("payload", "$.model"),
		}, true
	case "awsbedrock":
		return gwmodels.TokenExtraction{
			PromptTokens:     at("payload", "$.usage.inputTokens"),
			CompletionTokens: at("payload", "$.usage.outputTokens"),
			TotalTokens:      at("payload", "$.usage.totalTokens"),
			RequestModel:     at("pathParam", "model/([A-Za-z0-9.:-]+)/"),
			ResponseModel:    at("pathParam", "model/([A-Za-z0-9.:-]+)/"),
		}, true
	case "gemini":
		return gwmodels.TokenExtraction{
			PromptTokens:     at("payload", "$.usageMetadata.promptTokenCount"),
			CompletionTokens: at("payload", "$.usageMetadata.candidatesTokenCount"),
			TotalTokens:      at("payload", "$.usageMetadata.totalTokenCount"),
			RemainingTokens:  at("header", "x-ratelimit-remaining-tokens"),
			RequestModel:     at("pathParam", "models/([A-Za-z0-9.-]+)"),
			ResponseModel:    at("payload", "$.modelVersion"),
		}, true
	}
	return gwmodels.TokenExtraction{}, false
}

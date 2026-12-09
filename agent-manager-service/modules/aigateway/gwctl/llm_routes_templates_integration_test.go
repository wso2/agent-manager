//go:build integration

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

package gwctl_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwperm"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
)

const llmTemplatesPath = "/llm-provider-templates"

// llmTemplateDoc is a core template document with the given handle and spec.
func llmTemplateDoc(handle string, spec map[string]any) map[string]any {
	return map[string]any{
		"apiVersion": "ai-control-plane.choreolabs.com/v1",
		"kind":       "LlmProviderTemplate",
		"metadata":   map[string]any{"name": handle},
		"spec":       spec,
	}
}

func templateGatewayConfig(handle string) string {
	return llmTemplatesPath + "/" + handle + "/gateway-config"
}

// A built-in template's gateway settings ship with the module and are read-only.
func TestLLMRoutesBuiltInTemplateGatewayConfig(t *testing.T) {
	a := newRouteAPI(t)

	cfg := expectInto[apiv1.LlmProviderTemplateGatewayConfig](t, a.do(http.MethodGet, templateGatewayConfig("anthropic"), nil), http.StatusOK)
	require.NotNil(t, cfg.PromptTokens)
	require.Equal(t, apiv1.ExtractionIdentifier{Location: "payload", Identifier: "$.usage.input_tokens"}, *cfg.PromptTokens)
	require.Nil(t, cfg.TotalTokens, "anthropic reports no total")

	rec := a.do(http.MethodPut, templateGatewayConfig("anthropic"), map[string]any{})
	require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
	require.Equal(t, "TEMPLATE_READ_ONLY", expect(t, rec, http.StatusConflict)["code"])
}

// An org template's gateway settings start empty, are replaced by a PUT, and
// go with the template: a template recreated under the handle starts empty.
func TestLLMRoutesTemplateGatewayConfigLifecycle(t *testing.T) {
	a := newRouteAPI(t)
	handle := unique("custom-tpl")
	expect(t, a.do(http.MethodPost, llmTemplatesPath, llmTemplateDoc(handle, map[string]any{"displayName": "Custom"})), http.StatusCreated)

	empty := expectInto[apiv1.LlmProviderTemplateGatewayConfig](t, a.do(http.MethodGet, templateGatewayConfig(handle), nil), http.StatusOK)
	require.Equal(t, apiv1.LlmProviderTemplateGatewayConfig{}, empty)

	put := map[string]any{
		"promptTokens": map[string]any{"location": "payload", "identifier": "$.usage.in"},
		"totalTokens":  map[string]any{"location": "header", "identifier": "x-total"},
	}
	expect(t, a.do(http.MethodPut, templateGatewayConfig(handle), put), http.StatusOK)
	got := expectInto[apiv1.LlmProviderTemplateGatewayConfig](t, a.do(http.MethodGet, templateGatewayConfig(handle), nil), http.StatusOK)
	require.NotNil(t, got.PromptTokens)
	require.Equal(t, "$.usage.in", got.PromptTokens.Identifier)
	require.NotNil(t, got.TotalTokens)
	require.Equal(t, "x-total", got.TotalTokens.Identifier)
	require.Nil(t, got.CompletionTokens)

	expect(t, a.do(http.MethodDelete, llmTemplatesPath+"/"+handle, nil), http.StatusNoContent)
	rec := a.do(http.MethodGet, templateGatewayConfig(handle), nil)
	require.Equal(t, http.StatusNotFound, rec.Code, rec.Body.String())

	expect(t, a.do(http.MethodPost, llmTemplatesPath, llmTemplateDoc(handle, map[string]any{"displayName": "Again"})), http.StatusCreated)
	again := expectInto[apiv1.LlmProviderTemplateGatewayConfig](t, a.do(http.MethodGet, templateGatewayConfig(handle), nil), http.StatusOK)
	require.Equal(t, apiv1.LlmProviderTemplateGatewayConfig{}, again, "the deleted template's settings went with it")
}

// A template the core does not have has no gateway settings.
func TestLLMRoutesTemplateGatewayConfigOfAMissingTemplate(t *testing.T) {
	a := newRouteAPI(t)
	missing := unique("missing-tpl")
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		rec := a.do(method, templateGatewayConfig(missing), map[string]any{})
		require.Equal(t, http.StatusNotFound, rec.Code, "%s: %s", method, rec.Body.String())
		require.Equal(t, "LLM provider template not found", errorMessage(t, rec))
	}
}

// A provider on an org template inherits the template's upstream, read from the core.
func TestLLMRoutesProviderInheritsTheCoreTemplate(t *testing.T) {
	a := newRouteAPI(t)
	handle := unique("inherit-tpl")
	expect(t, a.do(http.MethodPost, llmTemplatesPath, llmTemplateDoc(handle, map[string]any{
		"displayName": "Inherited",
		"metadata": map[string]any{
			"endpointUrl": "https://llm.example.com/v1",
			"auth":        map[string]any{"type": "api-key", "header": "x-llm-key"},
		},
	})), http.StatusCreated)

	provider := unique("on-tpl")
	doc := llmProviderDoc(provider)
	spec := doc["spec"].(map[string]any)
	spec["template"] = handle
	spec["upstream"] = map[string]any{"main": map[string]any{"auth": map[string]any{"value": "sk-test"}}}
	created := expectInto[apiv1.LlmProviderDocument](t, a.do(http.MethodPost, "/llm-providers", doc), http.StatusCreated)
	main := created.Spec.Upstream.Main
	require.NotNil(t, main)
	require.Equal(t, "https://llm.example.com/v1", main.GetUrl())
	require.Equal(t, "x-llm-key", main.Auth.GetHeader())

	doc = llmProviderDoc(unique("on-missing"))
	doc["spec"].(map[string]any)["template"] = unique("no-such-tpl")
	rec := a.do(http.MethodPost, "/llm-providers", doc)
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	require.Equal(t, "Referenced template not found", errorMessage(t, rec))
}

// The gateway settings need the gateway's own permissions, not the core template's.
func TestLLMRoutesTemplateGatewayConfigNeedsScope(t *testing.T) {
	a := newRouteAPI(t)
	coreOnly := withScopes(rbac.LLMProviderTemplateRead.Scope(), rbac.LLMProviderTemplateUpdate.Scope())
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		rec := a.do(method, templateGatewayConfig("openai"), map[string]any{}, coreOnly)
		require.Equal(t, http.StatusForbidden, rec.Code, "%s: %s", method, rec.Body.String())
	}
	expect(t, a.do(http.MethodGet, templateGatewayConfig("openai"), nil, withScopes(scope(gwperm.LLMProviderGatewayRead))), http.StatusOK)
}

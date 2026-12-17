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
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
)

const pushedKeyHeader = "X-API-Key"

// keySecurity is AMP's API-key security asking for name in in.
func keySecurity(name, in string) *gwmodels.SecurityConfig {
	on, keyOn := true, true
	return &gwmodels.SecurityConfig{Enabled: &on, APIKey: &gwmodels.APIKeySecurity{Enabled: &keyOn, Key: name, In: in}}
}

// llmAPIKeyAuth is an api-key-auth policy of version on one path, as a gateway pushes it.
func llmAPIKeyAuth(version, path string, methods []string, params map[string]any) gwmodels.LLMPolicy {
	return gwmodels.LLMPolicy{Name: apiKeyAuthPolicyName, Version: version, Paths: []gwmodels.LLMPolicyPath{
		{Path: path, Methods: methods, Params: params},
	}}
}

func keyParams(key, in string) map[string]any { return map[string]any{"key": key, "in": in} }

var otherLLMPolicy = gwmodels.LLMPolicy{Name: "word-count-guardrail", Version: "v1", Paths: []gwmodels.LLMPolicyPath{
	{Path: "/chat", Methods: []string{"POST"}, Params: map[string]any{"max": 10}},
}}

type llmSecurityCase struct {
	name     string
	pushed   *gwmodels.SecurityConfig
	policies []gwmodels.LLMPolicy
	security *gwmodels.SecurityConfig
	kept     []gwmodels.LLMPolicy
}

// llmSecurityCases are pushed LLM policies and the security and policies an import keeps of them.
func llmSecurityCases() []llmSecurityCase {
	exact := llmAPIKeyAuth("v1", "/*", []string{"*"}, keyParams(pushedKeyHeader, "header"))
	twoPaths := exact
	twoPaths.Paths = append(twoPaths.Paths, gwmodels.LLMPolicyPath{
		Path: "/chat", Methods: []string{"POST"}, Params: keyParams("X-Chat-Key", "header"),
	})
	odd := func(p gwmodels.LLMPolicy) []gwmodels.LLMPolicy { return []gwmodels.LLMPolicy{otherLLMPolicy, p} }
	withExtra := keyParams(pushedKeyHeader, "header")
	withExtra["allowAnonymous"] = true
	return []llmSecurityCase{
		{
			name:     "the exact shape AMP renders is security, and dropped",
			policies: []gwmodels.LLMPolicy{otherLLMPolicy, exact}, security: keySecurity(pushedKeyHeader, "header"),
			kept: []gwmodels.LLMPolicy{otherLLMPolicy},
		},
		{
			name: "a query key in the exact shape", policies: []gwmodels.LLMPolicy{
				llmAPIKeyAuth("v1", "/*", []string{"*"}, keyParams("api_key", "query")),
			},
			security: keySecurity("api_key", "query"), kept: []gwmodels.LLMPolicy{},
		},
		{name: "another version is kept", policies: odd(llmAPIKeyAuth("v2", "/*", []string{"*"},
			keyParams(pushedKeyHeader, "header"))), security: keySecurity(pushedKeyHeader, "header")},
		{name: "another path is kept", policies: odd(llmAPIKeyAuth("v1", "/chat", []string{"*"},
			keyParams(pushedKeyHeader, "header"))), security: keySecurity(pushedKeyHeader, "header")},
		{name: "other methods are kept", policies: odd(llmAPIKeyAuth("v1", "/*", []string{"POST"},
			keyParams(pushedKeyHeader, "header"))), security: keySecurity(pushedKeyHeader, "header")},
		{
			name: "another param is kept", policies: odd(llmAPIKeyAuth("v1", "/*", []string{"*"}, withExtra)),
			security: keySecurity(pushedKeyHeader, "header"),
		},
		{
			name: "more than one path is kept, the first key asked for", policies: odd(twoPaths),
			security: keySecurity(pushedKeyHeader, "header"),
		},
		{name: "a key AMP would trim is kept", policies: odd(llmAPIKeyAuth("v1", "/*", []string{"*"},
			keyParams(" X-API-Key ", "Header"))), security: keySecurity(pushedKeyHeader, "header")},
		{name: "a policy naming no usable key is no security", policies: odd(llmAPIKeyAuth("v1", "/*", []string{"*"},
			keyParams(pushedKeyHeader, "cookie")))},
		{name: "no policy is no security", policies: []gwmodels.LLMPolicy{otherLLMPolicy}},
		{
			name: "a pushed key requirement stands", pushed: keySecurity("X-Own", "header"),
			policies: odd(exact), security: keySecurity("X-Own", "header"),
		},
	}
}

func (c llmSecurityCase) wantPolicies() []gwmodels.LLMPolicy {
	if c.kept != nil {
		return c.kept
	}
	return c.policies
}

// A pushed api-key-auth policy is the provider's API-key security, as AMP would have rendered it.
func TestImportedLLMSecurityMapsAPIKeyAuthIntoSecurity(t *testing.T) {
	for _, c := range llmSecurityCases() {
		t.Run(c.name, func(t *testing.T) {
			security, policies := importedLLMSecurity(c.pushed, c.policies)

			assert.Equal(t, c.security, security)
			assert.Equal(t, c.wantPolicies(), policies)
		})
	}
}

func TestImportedMCPSecurityKeepsAPolicyItCannotRender(t *testing.T) {
	off := false
	condition := "request.path == '/admin'"
	params := map[string]any{"key": pushedKeyHeader, "in": "header"}
	rendered := gwmodels.MCPPolicy{Name: apiKeyAuthPolicyName, Version: apiKeyAuthPolicyVersion, Params: params}
	conditional := rendered
	conditional.ExecutionCondition = &condition
	other := gwmodels.MCPPolicy{Name: "cors", Version: "v1"}

	security, policies := importedMCPSecurity([]gwmodels.MCPPolicy{other, rendered})
	assert.Equal(t, keySecurity(pushedKeyHeader, "header"), security)
	assert.Equal(t, []gwmodels.MCPPolicy{other}, policies, "the render asks for the key")

	security, policies = importedMCPSecurity([]gwmodels.MCPPolicy{other, conditional})
	assert.Equal(t, keySecurity(pushedKeyHeader, "header"), security, "agents bound to it get keys")
	assert.Equal(t, []gwmodels.MCPPolicy{other, conditional}, policies, "the condition stays the key check")

	security, policies = importedMCPSecurity([]gwmodels.MCPPolicy{other})
	assert.Equal(t, &gwmodels.SecurityConfig{Enabled: &off}, security)
	assert.Equal(t, []gwmodels.MCPPolicy{other}, policies)
}

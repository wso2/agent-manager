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
	"slices"
	"strings"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
)

// importedLLMSecurity is the security and policies an import of an LLM provider or proxy keeps of pushed ones: an
// api-key-auth policy is API-key security, and is dropped only in the exact shape AMP renders from it.
func importedLLMSecurity(
	security *gwmodels.SecurityConfig, policies []gwmodels.LLMPolicy,
) (*gwmodels.SecurityConfig, []gwmodels.LLMPolicy) {
	if security.RequiresAPIKey() {
		return security, policies
	}
	for i, policy := range policies {
		if policy.Name != apiKeyAuthPolicyName {
			continue
		}
		for _, path := range policy.Paths {
			key, in, ok := pushedAPIKey(path.Params)
			if !ok {
				continue
			}
			if policy.Version == apiKeyAuthPolicyVersion && len(policy.Paths) == 1 && path.Path == "/*" &&
				slices.Equal(path.Methods, []string{"*"}) && renderedAPIKeyParams(path.Params) {
				policies = slices.Delete(slices.Clone(policies), i, i+1)
			}
			return apiKeySecurity(key, in), policies
		}
	}
	return security, policies
}

// importedMCPSecurity is importedLLMSecurity for an MCP proxy's endpoint. Security is on only for a policy in the
// exact shape AMP renders; any other policy stays the only key check, since a render would replace it.
func importedMCPSecurity(policies []gwmodels.MCPPolicy) (*gwmodels.SecurityConfig, []gwmodels.MCPPolicy) {
	off := false
	for i, policy := range policies {
		if policy.Name != apiKeyAuthPolicyName {
			continue
		}
		key, in, ok := pushedAPIKey(policy.Params)
		if !ok {
			continue
		}
		if policy.Version == apiKeyAuthPolicyVersion && policy.DisplayName == "" && policy.ExecutionCondition == nil &&
			renderedAPIKeyParams(policy.Params) {
			return apiKeySecurity(key, in), slices.Delete(slices.Clone(policies), i, i+1)
		}
		return &gwmodels.SecurityConfig{Enabled: &off}, policies
	}
	return &gwmodels.SecurityConfig{Enabled: &off}, policies
}

// pushedAPIKey is the key name and location an api-key-auth policy's params ask for, as AMP's render reads them;
// false when either is not one AMP can ask for.
func pushedAPIKey(params map[string]any) (key, in string, ok bool) {
	key, _ = params["key"].(string)
	in, _ = params["in"].(string)
	key, in = strings.TrimSpace(key), strings.ToLower(strings.TrimSpace(in))
	return key, in, key != "" && (in == "header" || in == "query")
}

// renderedAPIKeyParams reports whether params are exactly those AMP renders: the key and its location, as is.
func renderedAPIKeyParams(params map[string]any) bool {
	key, in, ok := pushedAPIKey(params)
	return ok && len(params) == 2 && params["key"] == key && params["in"] == in
}

func apiKeySecurity(key, in string) *gwmodels.SecurityConfig {
	enabled, keyEnabled := true, true
	return &gwmodels.SecurityConfig{
		Enabled: &enabled,
		APIKey:  &gwmodels.APIKeySecurity{Enabled: &keyEnabled, Key: key, In: in},
	}
}

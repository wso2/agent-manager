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

package api

// [model-split] The Model API arrives in parts: this part (the spec, generated types, CLI and e2e scopes) merges
// before the parts that register the Model routes and declare their permissions. Until they do, the invariant tests
// skip exactly these Model entries and keep checking everything else. Delete this file, and the three
// [model-split] skips, when the Model routes and permissions are registered.

// pendingModelEventRoutes are the spec's Model event routes the core registers in a later part.
var pendingModelEventRoutes = map[string]bool{
	"POST /models": true, "PUT /models/{}": true, "DELETE /models/{}": true,
	"POST /model-endpoints": true, "PUT /model-endpoints/{}": true, "DELETE /model-endpoints/{}": true,
}

// pendingModelGatewayOperations are the spec's AI Gateway Model operations the module mounts in a later part.
var pendingModelGatewayOperations = map[string]bool{
	"GET /llm-providers/models-only/handles":                  true,
	"GET /models/{modelId}/gateway-config":                    true,
	"PUT /models/{modelId}/gateway-config":                    true,
	"GET /model-endpoints/{endpointId}/gateway-config":        true,
	"PUT /model-endpoints/{endpointId}/gateway-config":        true,
	"GET /model-endpoints/{endpointId}/api-keys":              true,
	"POST /model-endpoints/{endpointId}/api-keys":             true,
	"PUT /model-endpoints/{endpointId}/api-keys/{keyName}":    true,
	"DELETE /model-endpoints/{endpointId}/api-keys/{keyName}": true,
}

// pendingModelScopes are the e2e client's Model scopes whose permissions a later part declares.
var pendingModelScopes = map[string]bool{
	"amp:model:create": true, "amp:model:read": true, "amp:model:update": true, "amp:model:delete": true,
	"amp:model_endpoint:create": true, "amp:model_endpoint:read": true,
	"amp:model_endpoint:update": true, "amp:model_endpoint:delete": true,
	"amp:ai_gateway:model_gateway:read": true, "amp:ai_gateway:model_gateway:update": true,
	"amp:ai_gateway:model_gateway:deploy": true, "amp:ai_gateway:model_gateway:api_key_manage": true,
}

// withoutPendingModelOperations drops the pending Model operations from a module's documented operations.
func withoutPendingModelOperations(documented []string) []string {
	out := make([]string, 0, len(documented))
	for _, op := range documented {
		if !pendingModelGatewayOperations[op] {
			out = append(out, op)
		}
	}
	return out
}

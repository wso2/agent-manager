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

package export

import (
	"context"

	"github.com/wso2/agent-manager/cli/pkg/apply/internal/apiutil"
	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
)

// LlmProvider exports an LLM provider as one LlmProvider document. Its AI
// Gateway settings come from a second route and go in spec.gatewayConfig, the
// place apply reads them from; a provider with no stored settings (404) simply
// has none. The upstream API keys become placeholders: API_KEY for the main
// endpoint and SANDBOX_API_KEY for the sandbox one, which can hold a different
// key. The server returns only ***REDACTED***, so a "Bearer " prefix a header
// needs must be added to the variable's value by the user.
func LlmProvider(ctx context.Context, c *amsvc.ClientWithResponses, handle string) (Result, error) {
	resp, err := c.GetLLMProviderWithResponse(ctx, handle)
	if err != nil {
		return Result{}, err
	}
	if resp.JSON200 == nil {
		return Result{}, apiutil.ServerErr(resp.HTTPResponse, apiutil.FirstErr(resp.JSON400, resp.JSON401, resp.JSON404, resp.JSON500))
	}
	doc, err := document(resp.JSON200, "")
	if err != nil {
		return Result{}, err
	}
	col := newCollector()
	spec := specOf(doc)
	if up, ok := spec["upstream"].(map[string]any); ok {
		redactAuth(up["main"], col, handle, "API_KEY")
		redactAuth(up["sandbox"], col, handle, "SANDBOX_API_KEY")
	}
	res := Result{}

	gw, err := c.GetLLMProviderGatewayConfigWithResponse(ctx, handle)
	if err != nil {
		return Result{}, err
	}
	switch {
	case apiutil.IsNotFound(gw.HTTPResponse):
	case apiutil.IsNotImplemented(gw.HTTPResponse):
		res.Warnings = append(res.Warnings, disabledWarning([]string{"gateway config"}))
	case gw.JSON200 == nil:
		return Result{}, apiutil.ServerErr(gw.HTTPResponse, apiutil.FirstErr(gw.JSON401, gw.JSON403, gw.JSON404, gw.JSON500))
	default:
		cfg, err := apiutil.ToMap(gw.JSON200)
		if err != nil {
			return Result{}, err
		}
		// warnings report a past deploy attempt; they are not settings.
		delete(cfg, "warnings")
		scrubPolicies(cfg["policies"], handle, col, map[string]bool{})
		if len(cfg) > 0 {
			spec["gatewayConfig"] = cfg
		}
	}
	res.Docs = []Doc{doc}
	res.Placeholders = col.sorted()
	return res, nil
}

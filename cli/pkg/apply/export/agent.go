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

// configPageSize is the page size used to read an agent's configs; a short
// page ends the list.
const configPageSize = 100

// Agent exports an agent as one Agent document with its AI Gateway parts in
// spec, where apply reads them: settings, modelConfigs, mcpConfigs and a2a.
// A part the agent lacks is omitted, never written empty: an empty
// modelConfigs or mcpConfigs list would delete every config when applied back.
// The Agent document carries the project annotation, since apply needs it to
// address the agent.
func Agent(ctx context.Context, c *amsvc.ClientWithResponses, project, name string) ([]Doc, error) {
	resp, err := c.GetAgentWithResponse(ctx, name, &amsvc.GetAgentParams{Project: project})
	if err != nil {
		return nil, err
	}
	if resp.JSON200 == nil {
		return nil, apiutil.ServerErr(resp.HTTPResponse, apiutil.FirstErr(resp.JSON404, resp.JSON500))
	}
	doc, err := document(resp.JSON200, project)
	if err != nil {
		return nil, err
	}
	spec := specOf(doc)

	settings, err := agentSettings(ctx, c, project, name)
	if err != nil {
		return nil, err
	}
	if len(settings) > 0 {
		spec["settings"] = settings
	}
	models, err := modelConfigs(ctx, c, project, name)
	if err != nil {
		return nil, err
	}
	if len(models) > 0 {
		spec["modelConfigs"] = models
	}
	mcps, err := mcpConfigs(ctx, c, project, name)
	if err != nil {
		return nil, err
	}
	if len(mcps) > 0 {
		spec["mcpConfigs"] = mcps
	}
	a2a, err := agentA2A(ctx, c, project, name)
	if err != nil {
		return nil, err
	}
	if a2a != nil {
		spec["a2a"] = a2a
	}
	return []Doc{doc}, nil
}

// agentSettings reads the agent's gateway settings in the shape the deploy
// settings request takes: the read response also names the agent, project and
// environment, which are not settings and which apply would not send. An agent
// with no configuration (404) has no settings.
func agentSettings(ctx context.Context, c *amsvc.ClientWithResponses, project, name string) (map[string]any, error) {
	resp, err := c.GetAgentConfigurationsWithResponse(ctx, name, &amsvc.GetAgentConfigurationsParams{Project: project})
	if err != nil {
		return nil, err
	}
	if apiutil.IsNotFound(resp.HTTPResponse) {
		return nil, nil
	}
	if resp.JSON200 == nil {
		return nil, apiutil.ServerErr(resp.HTTPResponse, apiutil.FirstErr(resp.JSON404, resp.JSON500))
	}
	read, err := apiutil.ToMap(resp.JSON200)
	if err != nil {
		return nil, err
	}
	var req amsvc.UpdateAgentDeploySettingsRequest
	if err := apiutil.DecodeInto(read, &req); err != nil {
		return nil, err
	}
	return apiutil.ToMap(req)
}

// configEntry is one item of spec.modelConfigs or spec.mcpConfigs: the name
// and spec only, since uid, annotations and status belong to the server.
func configEntry(name string, spec any) (map[string]any, error) {
	s, err := apiutil.ToMap(spec)
	if err != nil {
		return nil, err
	}
	return map[string]any{"metadata": map[string]any{"name": name}, "spec": s}, nil
}

func modelConfigs(ctx context.Context, c *amsvc.ClientWithResponses, project, name string) ([]any, error) {
	var out []any
	for offset := 0; ; offset += configPageSize {
		limit, off := configPageSize, offset
		resp, err := c.ListAgentModelConfigsWithResponse(ctx, name, &amsvc.ListAgentModelConfigsParams{Project: project, Limit: &limit, Offset: &off})
		if err != nil {
			return nil, err
		}
		if resp.JSON200 == nil {
			return nil, apiutil.ServerErr(resp.HTTPResponse, apiutil.FirstErr(resp.JSON500))
		}
		for _, d := range resp.JSON200.List {
			e, err := configEntry(d.Metadata.Name, d.Spec)
			if err != nil {
				return nil, err
			}
			out = append(out, e)
		}
		if len(resp.JSON200.List) < configPageSize {
			return out, nil
		}
	}
}

func mcpConfigs(ctx context.Context, c *amsvc.ClientWithResponses, project, name string) ([]any, error) {
	var out []any
	for offset := 0; ; offset += configPageSize {
		limit, off := configPageSize, offset
		resp, err := c.ListAgentMCPConfigsWithResponse(ctx, name, &amsvc.ListAgentMCPConfigsParams{Project: project, Limit: &limit, Offset: &off})
		if err != nil {
			return nil, err
		}
		if resp.JSON200 == nil {
			return nil, apiutil.ServerErr(resp.HTTPResponse, apiutil.FirstErr(resp.JSON500))
		}
		for _, d := range resp.JSON200.List {
			e, err := configEntry(d.Metadata.Name, d.Spec)
			if err != nil {
				return nil, err
			}
			out = append(out, e)
		}
		if len(resp.JSON200.List) < configPageSize {
			return out, nil
		}
	}
}

// agentA2A returns the agent's spec.a2a, or nil when it has none. Only an
// external card source is a setting: a platform card is fetched through the
// gateway and nothing in a file would reproduce it. The proxy block names the
// upstream auth header and never a value, because the server returns none and
// apply keeps the stored secret when the header is unchanged.
func agentA2A(ctx context.Context, c *amsvc.ClientWithResponses, project, name string) (map[string]any, error) {
	card, err := c.GetAgentCardWithResponse(ctx, name, &amsvc.GetAgentCardParams{Project: project})
	if err != nil {
		return nil, err
	}
	if apiutil.IsNotFound(card.HTTPResponse) {
		return nil, nil
	}
	if card.JSON200 == nil {
		return nil, apiutil.ServerErr(card.HTTPResponse, apiutil.FirstErr(card.JSON401, card.JSON404, card.JSON500))
	}
	if card.JSON200.Source != amsvc.AgentCardResponseSourceExternal {
		return nil, nil
	}
	a2a := map[string]any{"cardUrl": card.JSON200.SourceUrl}

	px, err := c.GetA2AProxyWithResponse(ctx, name, &amsvc.GetA2AProxyParams{Project: project})
	if err != nil {
		return nil, err
	}
	switch {
	case apiutil.IsNotFound(px.HTTPResponse):
	case px.JSON200 == nil:
		return nil, apiutil.ServerErr(px.HTTPResponse, apiutil.FirstErr(px.JSON401, px.JSON404, px.JSON500))
	default:
		proxy := map[string]any{}
		if h := px.JSON200.UpstreamAuthHeader; h != "" {
			proxy["upstreamAuth"] = map[string]any{"header": h}
		}
		a2a["proxy"] = proxy
	}
	return a2a, nil
}

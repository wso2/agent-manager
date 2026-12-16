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

// configPageSize is the page size used to read an agent's configs; where the
// list ends is decided by apiutil.NextPage.
const configPageSize = 100

// Agent exports an agent as one Agent document with its AI Gateway parts in
// spec, where apply reads them: settings, modelConfigs, mcpConfigs, a2a and a2aProxy.
// A part the agent lacks is omitted, never written empty: an empty
// modelConfigs or mcpConfigs list would delete every config when applied back.
// The Agent document carries the project annotation, since apply needs it to
// address the agent.
func Agent(ctx context.Context, c *amsvc.ClientWithResponses, project, name string) (Result, error) {
	resp, err := c.GetAgentWithResponse(ctx, name, &amsvc.GetAgentParams{Project: project})
	if err != nil {
		return Result{}, err
	}
	if resp.JSON200 == nil {
		return Result{}, apiutil.ServerErr(resp.HTTPResponse, apiutil.FirstErr(resp.JSON404, resp.JSON500))
	}
	doc, err := document(resp.JSON200, project)
	if err != nil {
		return Result{}, err
	}
	spec := specOf(doc)
	col := newCollector()
	// A 501 means the AI Gateway module is off: that part is left out and
	// named in one warning. Every part is checked so the warning is complete.
	var disabled []string

	settings, off, err := agentSettings(ctx, c, project, name)
	if err != nil {
		return Result{}, err
	}
	if off {
		disabled = append(disabled, "settings")
	}
	if len(settings) > 0 {
		spec["settings"] = settings
	}
	// A2A goes first so its fixed variable name is taken before any policy
	// parameter could claim it.
	a2a, a2aProxy, a2aOff, err := agentA2A(ctx, c, col, project, name)
	if err != nil {
		return Result{}, err
	}
	if a2a != nil {
		spec["a2a"] = a2a
	}
	if a2aProxy != nil {
		spec["a2aProxy"] = a2aProxy
	}
	models, off, err := modelConfigs(ctx, c, project, name)
	if err != nil {
		return Result{}, err
	}
	if off {
		disabled = append(disabled, "model configs")
	}
	scrubConfigs(models, name, col)
	if len(models) > 0 {
		spec["modelConfigs"] = models
	}
	mcps, off, err := mcpConfigs(ctx, c, project, name)
	if err != nil {
		return Result{}, err
	}
	if off {
		disabled = append(disabled, "MCP configs")
	}
	scrubConfigs(mcps, name, col)
	if len(mcps) > 0 {
		spec["mcpConfigs"] = mcps
	}
	if a2aOff {
		disabled = append(disabled, "A2A settings")
	}
	res := Result{Docs: []Doc{doc}, Placeholders: col.sorted()}
	if len(disabled) > 0 {
		res.Warnings = []string{disabledWarning(disabled)}
	}
	return res, nil
}

// scrubConfigs replaces credential-looking policy params in each config's
// spec.configuration.policies; the owner of the variable is agent plus config.
func scrubConfigs(list []any, agent string, c *collector) {
	for _, e := range list {
		em, _ := e.(map[string]any)
		meta, _ := em["metadata"].(map[string]any)
		cname, _ := meta["name"].(string)
		spec, _ := em["spec"].(map[string]any)
		cfg, _ := spec["configuration"].(map[string]any)
		scrubPolicies(cfg["policies"], agent+"_"+cname, c)
	}
}

// agentSettings reads the agent's gateway settings in the shape the deploy
// settings request takes: the read response also names the agent, project and
// environment, which are not settings and which apply would not send. An agent
// with no configuration (404) has no settings.
func agentSettings(ctx context.Context, c *amsvc.ClientWithResponses, project, name string) (map[string]any, bool, error) {
	resp, err := c.GetAgentConfigurationsWithResponse(ctx, name, &amsvc.GetAgentConfigurationsParams{Project: project})
	if err != nil {
		return nil, false, err
	}
	if apiutil.IsNotFound(resp.HTTPResponse) {
		return nil, false, nil
	}
	if apiutil.IsNotImplemented(resp.HTTPResponse) {
		return nil, true, nil
	}
	if resp.JSON200 == nil {
		return nil, false, apiutil.ServerErr(resp.HTTPResponse, apiutil.FirstErr(resp.JSON404, resp.JSON500))
	}
	read, err := apiutil.ToMap(resp.JSON200)
	if err != nil {
		return nil, false, err
	}
	var req amsvc.UpdateAgentDeploySettingsRequest
	if err := apiutil.DecodeInto(read, &req); err != nil {
		return nil, false, err
	}
	m, err := apiutil.ToMap(req)
	return m, false, err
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

func modelConfigs(ctx context.Context, c *amsvc.ClientWithResponses, project, name string) ([]any, bool, error) {
	var out []any
	seen := map[string]bool{} // a shortened page makes the next one overlap it
	for offset := 0; ; {
		limit, off := configPageSize, offset
		resp, err := c.ListAgentModelConfigsWithResponse(ctx, name, &amsvc.ListAgentModelConfigsParams{Project: project, Limit: &limit, Offset: &off})
		if err != nil {
			return nil, false, err
		}
		if apiutil.IsNotImplemented(resp.HTTPResponse) {
			return nil, true, nil
		}
		if resp.JSON200 == nil {
			return nil, false, apiutil.ServerErr(resp.HTTPResponse, apiutil.FirstErr(resp.JSON500))
		}
		fresh := 0
		for _, d := range resp.JSON200.List {
			if seen[d.Metadata.Name] {
				continue
			}
			seen[d.Metadata.Name] = true
			fresh++
			e, err := configEntry(d.Metadata.Name, d.Spec)
			if err != nil {
				return nil, false, err
			}
			out = append(out, e)
		}
		next, more := apiutil.NextPage(offset, len(resp.JSON200.List), fresh)
		if !more {
			return out, false, nil
		}
		offset = next
	}
}

func mcpConfigs(ctx context.Context, c *amsvc.ClientWithResponses, project, name string) ([]any, bool, error) {
	var out []any
	seen := map[string]bool{} // a shortened page makes the next one overlap it
	for offset := 0; ; {
		limit, off := configPageSize, offset
		resp, err := c.ListAgentMCPConfigsWithResponse(ctx, name, &amsvc.ListAgentMCPConfigsParams{Project: project, Limit: &limit, Offset: &off})
		if err != nil {
			return nil, false, err
		}
		if apiutil.IsNotImplemented(resp.HTTPResponse) {
			return nil, true, nil
		}
		if resp.JSON200 == nil {
			return nil, false, apiutil.ServerErr(resp.HTTPResponse, apiutil.FirstErr(resp.JSON500))
		}
		fresh := 0
		for _, d := range resp.JSON200.List {
			if seen[d.Metadata.Name] {
				continue
			}
			seen[d.Metadata.Name] = true
			fresh++
			e, err := configEntry(d.Metadata.Name, d.Spec)
			if err != nil {
				return nil, false, err
			}
			out = append(out, e)
		}
		next, more := apiutil.NextPage(offset, len(resp.JSON200.List), fresh)
		if !more {
			return out, false, nil
		}
		offset = next
	}
}

// agentA2A returns the agent's spec.a2a and spec.a2aProxy, nil when it has none; the bool
// reports a 501 on a route. Only an external card source is a setting: a
// platform card is fetched through the gateway and nothing in a file would
// reproduce it, and a proxy behind a platform card source is not exported
// either (apply leaves it alone). The proxy's spec names the upstream auth
// header and a value placeholder, CHOREO_AM_<AGENT>_A2A_AUTH: the server
// never returns the value, but a destination with no stored secret needs one
// (a header alone is refused there). Apply compares only the header, so a
// re-apply to the same server sends nothing. If the proxy route is
// disabled the whole block is omitted: a card URL without the proxy would make
// apply remove the proxy.
func agentA2A(
	ctx context.Context, c *amsvc.ClientWithResponses, col *collector, project, name string,
) (a2a, a2aProxy map[string]any, off bool, err error) {
	card, err := c.GetAgentCardWithResponse(ctx, name, &amsvc.GetAgentCardParams{Project: project})
	if err != nil {
		return nil, nil, false, err
	}
	if apiutil.IsNotFound(card.HTTPResponse) {
		return nil, nil, false, nil
	}
	if apiutil.IsNotImplemented(card.HTTPResponse) {
		return nil, nil, true, nil
	}
	if card.JSON200 == nil {
		return nil, nil, false, apiutil.ServerErr(card.HTTPResponse, apiutil.FirstErr(card.JSON401, card.JSON404, card.JSON500))
	}
	if card.JSON200.Source != amsvc.AgentCardResponseSourceExternal {
		return nil, nil, false, nil
	}
	a2a = map[string]any{"cardUrl": card.JSON200.SourceUrl}

	px, err := c.GetA2AProxyWithResponse(ctx, name, &amsvc.GetA2AProxyParams{Project: project})
	if err != nil {
		return nil, nil, false, err
	}
	switch {
	case apiutil.IsNotFound(px.HTTPResponse):
		return a2a, nil, false, nil
	case apiutil.IsNotImplemented(px.HTTPResponse):
		return nil, nil, true, nil
	case px.JSON200 == nil:
		return nil, nil, false, apiutil.ServerErr(px.HTTPResponse, apiutil.FirstErr(px.JSON401, px.JSON404, px.JSON500))
	}
	// An empty mapping proxies without upstream auth.
	if up := px.JSON200.Spec.Upstream; up != nil && up.Auth != nil && up.Auth.Header != "" {
		auth := map[string]any{"header": up.Auth.Header, "value": col.ref(name, "A2A_AUTH")}
		return a2a, map[string]any{"spec": map[string]any{"upstream": map[string]any{"auth": auth}}}, false, nil
	}
	return a2a, map[string]any{}, false, nil
}

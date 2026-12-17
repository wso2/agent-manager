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
	"sort"

	"github.com/wso2/agent-manager/cli/pkg/apply"
	"github.com/wso2/agent-manager/cli/pkg/apply/internal/apiutil"
	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
)

// McpServer exports an MCP server as one McpServer document, with the proxy
// that fronts it (if any) under spec.mcpProxy, followed by one McpProxyScope
// document per scope of that proxy. Its upstream credential becomes the TOKEN
// placeholder; see LlmProvider for why a prefix such as "Bearer " is not
// recoverable. With the AI Gateway off, the server is exported alone and a
// warning says so.
func McpServer(ctx context.Context, c *amsvc.ClientWithResponses, handle string) (Result, error) {
	resp, err := c.GetMCPServerWithResponse(ctx, handle)
	if err != nil {
		return Result{}, err
	}
	if resp.JSON200 == nil {
		return Result{}, apiutil.ServerErr(resp.HTTPResponse, apiutil.FirstErr(resp.JSON400, resp.JSON401, resp.JSON404, resp.JSON500))
	}
	doc, err := document(resp.JSON200, projectOf(resp.JSON200.Metadata.Annotations))
	if err != nil {
		return Result{}, err
	}
	col := newCollector()
	if up, ok := specOf(doc)["upstream"].(map[string]any); ok {
		redactAuth(up, col, handle, "TOKEN")
	}
	res := Result{Docs: []Doc{doc}}
	px, err := c.GetMCPProxyWithResponse(ctx, handle)
	if err != nil {
		return Result{}, err
	}
	switch {
	case apiutil.IsNotImplemented(px.HTTPResponse):
		res.Warnings = append(res.Warnings, "AI Gateway is disabled; the server's MCP proxy, if any, is not exported")
	case apiutil.IsNotFound(px.HTTPResponse):
	case px.JSON200 == nil:
		return Result{}, apiutil.ServerErr(px.HTTPResponse, apiutil.FirstErr(px.JSON400, px.JSON401, px.JSON500))
	case px.JSON200.Spec.McpServer != nil && *px.JSON200.Spec.McpServer == handle:
		spec, scopes, err := proxyParts(ctx, c, px.JSON200, col)
		if err != nil {
			return Result{}, err
		}
		// The proxy takes its name, project and server from the server.
		delete(spec, "mcpServer")
		if spec["displayName"] == specOf(doc)["displayName"] {
			delete(spec, "displayName")
		}
		specOf(doc)["mcpProxy"] = map[string]any{"spec": spec}
		res.Docs = append(res.Docs, scopes...)
	}
	res.Placeholders = col.sorted()
	return res, nil
}

// McpProxy exports an MCP proxy that calls a URL, followed by one McpProxyScope
// document per scope. Its upstream credential becomes the TOKEN placeholder.
// The proxy of an MCP server is exported with its server, and one an agent
// published before proxies had a source can't be applied, so both are refused.
func McpProxy(ctx context.Context, c *amsvc.ClientWithResponses, handle string) (Result, error) {
	resp, err := c.GetMCPProxyWithResponse(ctx, handle)
	if err != nil {
		return Result{}, err
	}
	if resp.JSON200 == nil {
		return Result{}, apiutil.ServerErr(resp.HTTPResponse, apiutil.FirstErr(resp.JSON400, resp.JSON401, resp.JSON404, resp.JSON500))
	}
	p := resp.JSON200
	if s := p.Spec.McpServer; s != nil && *s != "" {
		return Result{}, clierr.Newf(clierr.Validation,
			"%s is the proxy of the MCP server %s and is exported with it: amctl mcp-server export %s", handle, *s, *s)
	}
	if p.Spec.Upstream == nil {
		return Result{}, clierr.Newf(clierr.Validation,
			"%s was published from an agent and has no source of its own; it can be read or deleted, not exported for apply", handle)
	}
	col := newCollector()
	spec, scopes, err := proxyParts(ctx, c, p, col)
	if err != nil {
		return Result{}, err
	}
	if up, ok := spec["upstream"].(map[string]any); ok {
		redactAuth(up, col, handle, "TOKEN")
	}
	proxy, err := document(p, projectOf(p.Metadata.Annotations))
	if err != nil {
		return Result{}, err
	}
	proxy["spec"] = spec
	return Result{Docs: append([]Doc{proxy}, scopes...), Placeholders: col.sorted()}, nil
}

// proxyParts returns a proxy's spec as a file writes it, and its scopes, sorted
// by name so the output is stable. What the server fetches from a URL proxy's
// upstream is dropped, since a write ignores it, and policy params are
// scrubbed, since the server keeps them as given, credentials included. A
// scope's metadata.name is its action; its spec.scope is derived by the server
// from the proxy and action, so it is dropped (apply would ignore it and it
// would go stale on a rename).
func proxyParts(ctx context.Context, c *amsvc.ClientWithResponses, p *amsvc.McpProxyDocument, col *collector) (map[string]any, []Doc, error) {
	handle := p.Metadata.Name
	spec, err := apiutil.ToMap(p.Spec)
	if err != nil {
		return nil, nil, err
	}
	for _, k := range []string{"tools", "prompts", "resources", "mcpSpecVersions"} {
		delete(spec, k)
	}
	scrubPolicies(spec["policies"], handle, col)
	sc, err := c.ListMCPProxyScopesWithResponse(ctx, handle)
	if err != nil {
		return nil, nil, err
	}
	if sc.JSON200 == nil {
		return nil, nil, apiutil.ServerErr(sc.HTTPResponse, apiutil.FirstErr(sc.JSON404))
	}
	scopes := make([]Doc, 0, len(sc.JSON200.List))
	for i := range sc.JSON200.List {
		d, err := document(sc.JSON200.List[i], "")
		if err != nil {
			return nil, nil, err
		}
		delete(specOf(d), "scope")
		scopes = append(scopes, d)
	}
	sort.Slice(scopes, func(i, j int) bool { return docName(scopes[i]) < docName(scopes[j]) })
	return spec, scopes, nil
}

// projectOf is the project a resource's project-id annotation names, or "" for
// an org resource.
func projectOf(ann *map[string]string) string {
	if ann == nil {
		return ""
	}
	return (*ann)[apply.AnnotationProject]
}

func docName(d Doc) string {
	meta, _ := d["metadata"].(map[string]any)
	n, _ := meta["name"].(string)
	return n
}

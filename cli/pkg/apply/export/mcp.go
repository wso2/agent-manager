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

	"github.com/wso2/agent-manager/cli/pkg/apply/internal/apiutil"
	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
)

// McpServer exports an MCP server as one McpServer document. Its upstream
// credential becomes the TOKEN placeholder; see LlmProvider for why a prefix
// such as "Bearer " is not recoverable.
func McpServer(ctx context.Context, c *amsvc.ClientWithResponses, handle string) ([]Doc, error) {
	resp, err := c.GetMCPServerWithResponse(ctx, handle)
	if err != nil {
		return nil, err
	}
	if resp.JSON200 == nil {
		return nil, apiutil.ServerErr(resp.HTTPResponse, apiutil.FirstErr(resp.JSON400, resp.JSON401, resp.JSON404, resp.JSON500))
	}
	doc, err := document(resp.JSON200, "")
	if err != nil {
		return nil, err
	}
	if up, ok := specOf(doc)["upstream"].(map[string]any); ok {
		redactAuth(up, Placeholder(handle, "TOKEN"))
	}
	return []Doc{doc}, nil
}

// McpProxy exports an MCP proxy followed by one McpProxyScope document per
// scope, sorted by name so the output is stable. A scope's metadata.name is its
// action; its spec.scope is derived by the server from the proxy and action, so
// it is dropped (apply would ignore it and it would go stale on a rename).
func McpProxy(ctx context.Context, c *amsvc.ClientWithResponses, handle string) ([]Doc, error) {
	resp, err := c.GetMCPProxyWithResponse(ctx, handle)
	if err != nil {
		return nil, err
	}
	if resp.JSON200 == nil {
		return nil, apiutil.ServerErr(resp.HTTPResponse, apiutil.FirstErr(resp.JSON400, resp.JSON401, resp.JSON404, resp.JSON500))
	}
	proxy, err := document(resp.JSON200, "")
	if err != nil {
		return nil, err
	}
	sc, err := c.ListMCPProxyScopesWithResponse(ctx, handle)
	if err != nil {
		return nil, err
	}
	if sc.JSON200 == nil {
		return nil, apiutil.ServerErr(sc.HTTPResponse, apiutil.FirstErr(sc.JSON404))
	}
	scopes := make([]Doc, 0, len(sc.JSON200.List))
	for i := range sc.JSON200.List {
		d, err := document(sc.JSON200.List[i], "")
		if err != nil {
			return nil, err
		}
		delete(specOf(d), "scope")
		scopes = append(scopes, d)
	}
	sort.Slice(scopes, func(i, j int) bool { return docName(scopes[i]) < docName(scopes[j]) })
	return append([]Doc{proxy}, scopes...), nil
}

func docName(d Doc) string {
	meta, _ := d["metadata"].(map[string]any)
	n, _ := meta["name"].(string)
	return n
}

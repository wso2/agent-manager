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

package mcpproxy

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"

	"github.com/wso2/agent-manager/cli/pkg/iostreams"
	"github.com/wso2/agent-manager/cli/pkg/render"
)

const gwUID = "11111111-1111-1111-1111-111111111111"

func proxyBody() map[string]any {
	return map[string]any{
		"apiVersion": v1, "kind": "McpProxy",
		"metadata": map[string]any{"name": "gh-proxy", "creationTimestamp": "2026-12-15T03:12:48Z"},
		"spec":     map[string]any{"displayName": "GitHub proxy", "mcpServer": "github", "context": "/gh", "version": "v1.0"},
		"status": map[string]any{"gateways": []map[string]any{
			{"endpoint": "main", "gatewayId": gwUID, "gatewayName": "default", "status": "DEPLOYED", "vhost": "https://gw.local:8443"},
		}},
	}
}

func scopesBody() map[string]any {
	return map[string]any{"list": []map[string]any{
		{"apiVersion": v1, "kind": "McpProxyScope", "metadata": map[string]any{"name": "read"},
			"spec": map[string]any{"scope": "repo:read", "tools": []string{"search_repos", "get_issue"}}},
	}}
}

func run(t *testing.T, routes map[string]stubResp, asJSON bool, fn func(context.Context, *Options) error) (string, string, error) {
	t.Helper()
	ios, _, out, errOut := iostreams.Test()
	ios.JSON = asJSON
	err := fn(context.Background(), &Options{IO: ios, Client: serve(t, routes), Scope: render.Scope{Instance: "default"}, Name: "gh-proxy"})
	return out.String(), errOut.String(), err
}

func TestListTable(t *testing.T) {
	routes := map[string]stubResp{"GET /mcp-proxies": {200, map[string]any{"list": []any{proxyBody()}}}}
	out, _, err := run(t, routes, false, runList)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "gh-proxy\tGitHub proxy\tgithub\t/gh\t2026-12-15") {
		t.Fatalf("row missing in %q", out)
	}
}

func TestListEmptyJSON(t *testing.T) {
	routes := map[string]stubResp{"GET /mcp-proxies": {200, map[string]any{"list": []any{}}}}
	out, _, err := run(t, routes, true, runList)
	if err != nil || !strings.Contains(out, `"list": []`) {
		t.Fatalf("err=%v out=%q", err, out)
	}
}

func TestShowGatewaysAndScopes(t *testing.T) {
	routes := map[string]stubResp{
		"GET /mcp-proxies/gh-proxy":        {200, proxyBody()},
		"GET /mcp-proxies/gh-proxy/scopes": {200, scopesBody()},
	}
	out, _, err := run(t, routes, false, runShow)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"mcp server:    github", "context:       /gh", "version:       v1.0", "in catalog:    yes",
		"scopes:        repo:read (search_repos, get_issue)",
		"main\tdefault\tDEPLOYED\thttps://gw.local:8443/gh/mcp",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

func TestShowNoGatewaysNoScopes(t *testing.T) {
	body := proxyBody()
	delete(body, "status")
	routes := map[string]stubResp{
		"GET /mcp-proxies/gh-proxy":        {200, body},
		"GET /mcp-proxies/gh-proxy/scopes": {200, map[string]any{"list": []any{}}},
	}
	out, _, err := run(t, routes, false, runShow)
	if err != nil || !strings.Contains(out, "gateways:      none") || !strings.Contains(out, "scopes:        none") {
		t.Fatalf("err=%v out=%q", err, out)
	}
}

func TestShowJSON(t *testing.T) {
	routes := map[string]stubResp{
		"GET /mcp-proxies/gh-proxy":        {200, proxyBody()},
		"GET /mcp-proxies/gh-proxy/scopes": {200, scopesBody()},
	}
	out, _, err := run(t, routes, true, runShow)
	if err != nil {
		t.Fatal(err)
	}
	var env struct {
		Data struct {
			Proxy  map[string]any   `json:"proxy"`
			Scopes []map[string]any `json:"scopes"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &env); err != nil || env.Data.Proxy == nil || len(env.Data.Scopes) != 1 {
		t.Fatalf("err=%v out=%s", err, out)
	}
}

func TestShowNotFound(t *testing.T) {
	routes := map[string]stubResp{"GET /mcp-proxies/gh-proxy": {404, map[string]any{"code": "NOT_FOUND", "message": "no proxy"}}}
	if _, _, err := run(t, routes, false, runShow); err == nil {
		t.Fatal("want an error")
	}
}

// The URL column is what a client calls, as the server builds it for agents.
func TestInvokeURL(t *testing.T) {
	str := func(s string) *string { return &s }
	for _, c := range []struct {
		proxy, gw, ctx *string
		want           string
	}{
		{nil, str("https://gw.local:8443"), str("/gh"), "https://gw.local:8443/gh/mcp"},
		{nil, str("api.example.com/"), str("gh/"), "https://api.example.com/gh/mcp"},
		{str("proxy.example.com"), str("https://gw.local"), nil, "https://proxy.example.com/mcp"},
		{str("  "), str("http://gw.local"), str("/"), "http://gw.local/mcp"},
		{nil, nil, str("/gh"), "-"},
	} {
		if got := invokeURL(c.proxy, c.gw, c.ctx); got != c.want {
			t.Errorf("invokeURL(%v, %v, %v) = %q, want %q", c.proxy, c.gw, c.ctx, got, c.want)
		}
	}
}

// list reads every page, so a proxy past the first page still shows.
func TestListReadsEveryPage(t *testing.T) {
	const total = pageSize + 5
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		off, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		lim, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		list := []any{}
		for i := off; i < total && i < off+lim; i++ {
			list = append(list, map[string]any{"apiVersion": v1, "kind": "McpProxy",
				"metadata": map[string]any{"name": fmt.Sprintf("p%03d", i)}, "spec": map[string]any{"displayName": "x", "version": "v1"}})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"list": list})
	}))
	t.Cleanup(srv.Close)
	c, err := amsvc.NewClientWithResponses(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	ios, _, out, _ := iostreams.Test()
	ios.JSON = true
	err = runList(context.Background(), &Options{IO: ios, Scope: render.Scope{Instance: "default"},
		Client: func(context.Context) (*amsvc.ClientWithResponses, error) { return c, nil }})
	if err != nil {
		t.Fatal(err)
	}
	var env struct {
		Data struct {
			Count int              `json:"count"`
			List  []map[string]any `json:"list"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out.String()), &env); err != nil {
		t.Fatal(err)
	}
	if env.Data.Count != total || len(env.Data.List) != total {
		t.Fatalf("count=%d len=%d, want %d", env.Data.Count, len(env.Data.List), total)
	}
}

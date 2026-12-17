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

package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"

	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"

	"github.com/wso2/agent-manager/cli/pkg/iostreams"
	"github.com/wso2/agent-manager/cli/pkg/render"
)

func serverDoc(name string) map[string]any {
	return map[string]any{
		"apiVersion": v1, "kind": "McpServer",
		"metadata": map[string]any{"name": name, "creationTimestamp": "2026-12-15T03:12:48Z"},
		"spec": map[string]any{"displayName": "GitHub MCP", "mcpSpecVersions": []string{"2025-06-18"},
			"tools": []map[string]any{{"name": "search_repos"}, {"name": "get_issue"}},
			"upstream": map[string]any{"url": "https://api.githubcopilot.com/mcp",
				"auth": map[string]any{"type": "api-key", "header": "Authorization", "value": "ghp-SECRET"}}},
	}
}

func proxyDoc(name, server string) map[string]any {
	return map[string]any{"apiVersion": v1, "kind": "McpProxy", "metadata": map[string]any{"name": name},
		"spec": map[string]any{"displayName": name, "mcpServer": server}}
}

func run(t *testing.T, routes map[string]stubResp, asJSON bool, fn func(context.Context, *Options) error) (string, string, error) {
	t.Helper()
	ios, _, out, errOut := iostreams.Test()
	ios.SetTerminal(true, true, true)
	ios.JSON = asJSON
	err := fn(context.Background(), &Options{IO: ios, Client: serve(t, routes), Scope: render.Scope{Instance: "default"}, Name: "github"})
	return out.String(), errOut.String(), err
}

func TestListTable(t *testing.T) {
	routes := map[string]stubResp{"GET /mcp-servers": {200, map[string]any{"list": []any{serverDoc("github")}}}}
	out, _, err := run(t, routes, false, runList)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"PROJECT", "github", "GitHub MCP", "https://api.githubcopilot.com/mcp", "2026-12-15"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in %q", want, out)
		}
	}
}

func TestListEmpty(t *testing.T) {
	routes := map[string]stubResp{"GET /mcp-servers": {200, map[string]any{"list": []any{}}}}
	out, errOut, err := run(t, routes, false, runList)
	if err != nil || !strings.Contains(out+errOut, "No MCP servers found.") {
		t.Fatalf("err=%v out=%q errOut=%q", err, out, errOut)
	}
}

// A server has at most one proxy, named after it, so show reads it by name.
func TestShowNamesProxiesAndHidesSecret(t *testing.T) {
	server := serverDoc("github")
	server["metadata"].(map[string]any)["annotations"] = map[string]any{"ai-control-plane.choreolabs.com/project-id": "shop"}
	routes := map[string]stubResp{
		"GET /mcp-servers/github": {200, server},
		"GET /mcp-proxies":        {200, map[string]any{"list": []any{proxyDoc("github", "github")}}},
	}
	out, _, err := run(t, routes, false, runShow)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"url:            https://api.githubcopilot.com/mcp",
		"auth:           api-key in Authorization",
		"spec versions:  2025-06-18",
		"tools:          search_repos, get_issue",
		"project:        shop",
		"proxy:          github",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "ghp-SECRET") {
		t.Fatal("the auth value was printed")
	}
}

func TestShowJSON(t *testing.T) {
	routes := map[string]stubResp{
		"GET /mcp-servers/github": {200, serverDoc("github")},
		"GET /mcp-proxies":        {200, map[string]any{"list": []any{proxyDoc("github", "github")}}},
	}
	out, _, err := run(t, routes, true, runShow)
	if err != nil {
		t.Fatal(err)
	}
	var env struct {
		Data struct {
			UsedBy []string `json:"usedBy"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &env); err != nil || len(env.Data.UsedBy) != 1 || env.Data.UsedBy[0] != "github" {
		t.Fatalf("err=%v out=%s", err, out)
	}
}

func TestShowWithoutProxy(t *testing.T) {
	routes := map[string]stubResp{
		"GET /mcp-servers/github": {200, serverDoc("github")},
		"GET /mcp-proxies":        {200, map[string]any{"list": []any{proxyDoc("other", "slack")}}},
	}
	out, _, err := run(t, routes, false, runShow)
	if err != nil || !strings.Contains(out, "proxy:          none") {
		t.Fatalf("err=%v out=%q", err, out)
	}
}

// A proxy made before proxies were named after their server has a name of its own: it is found by listing, also
// beside the proxy that has the server's name.
func TestShowFindsLegacyProxiesByListing(t *testing.T) {
	for name, list := range map[string][]any{
		"alone":                    {proxyDoc("beta", "github"), proxyDoc("other", "slack")},
		"beside the server's name": {proxyDoc("github", "github"), proxyDoc("beta", "github"), proxyDoc("other", "slack")},
	} {
		t.Run(name, func(t *testing.T) {
			routes := map[string]stubResp{
				"GET /mcp-servers/github": {200, serverDoc("github")},
				"GET /mcp-proxies":        {200, map[string]any{"list": list}},
			}
			out, _, err := run(t, routes, true, runShow)
			var env struct {
				Data struct {
					UsedBy []string `json:"usedBy"`
				} `json:"data"`
			}
			if err != nil || json.Unmarshal([]byte(out), &env) != nil {
				t.Fatalf("err=%v out=%s", err, out)
			}
			want := []string{"beta"}
			if len(list) == 3 {
				want = []string{"beta", "github"}
			}
			if !reflect.DeepEqual(env.Data.UsedBy, want) {
				t.Errorf("usedBy = %v, want %v", env.Data.UsedBy, want)
			}
		})
	}
}

func TestShowGatewayOffStillShowsServer(t *testing.T) {
	routes := map[string]stubResp{
		"GET /mcp-servers/github": {200, serverDoc("github")},
		"GET /mcp-proxies":        {501, map[string]any{"code": "module_disabled", "message": "off"}},
	}
	out, errOut, err := run(t, routes, false, runShow)
	if err != nil || !strings.Contains(out, "GitHub MCP") || !strings.Contains(errOut, "AI Gateway is disabled") {
		t.Fatalf("err=%v out=%q errOut=%q", err, out, errOut)
	}
}

// list reads every page, so a server past the first page still shows.
func TestListReadsEveryPage(t *testing.T) {
	const total = pageSize + 5
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		off, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		lim, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		list := []any{}
		for i := off; i < total && i < off+lim; i++ {
			list = append(list, serverDoc(fmt.Sprintf("s%03d", i)))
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
	err = runList(context.Background(), &Options{IO: ios, Scope: render.Scope{Instance: "default"},
		Client: func(context.Context) (*amsvc.ClientWithResponses, error) { return c, nil }})
	if err != nil {
		t.Fatal(err)
	}
	last := fmt.Sprintf("s%03d", total-1)
	if !strings.Contains(out.String(), last) {
		t.Errorf("missing %s from the second page", last)
	}
}

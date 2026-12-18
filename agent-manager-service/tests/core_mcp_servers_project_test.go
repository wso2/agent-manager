//go:build integration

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

package tests

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
)

// inProject puts an MCP server document in a project, through the project-id annotation.
func inProject(doc map[string]any, project string) map[string]any {
	doc["metadata"].(map[string]any)["annotations"] = map[string]any{modkit.AnnotationProjectID: project}
	return doc
}

// projectServers lists MCP servers with the query and returns their handles, each with the project it names ("" for
// the organization).
func projectServers(t *testing.T, app http.Handler, query string) map[string]string {
	t.Helper()
	list := decodeAs[struct {
		List []struct {
			Metadata struct {
				Name        string            `json:"name"`
				Annotations map[string]string `json:"annotations"`
			} `json:"metadata"`
		} `json:"list"`
	}](t, mustCall(t, app, http.StatusOK, http.MethodGet, mcpServersPath(query), nil))
	out := map[string]string{}
	for _, s := range list.List {
		out[s.Metadata.Name] = s.Metadata.Annotations[modkit.AnnotationProjectID]
	}
	return out
}

// An MCP server lives at the organization or in a project, named by its project-id annotation. A list shows the
// organization's servers, those and one project's with ?project=, or every one with ?allProjects=true. A server's
// project is fixed, and a project is not deleted while it has MCP servers.
func TestMCPServersInProjects(t *testing.T) {
	app, _ := mcpServersApp(t, "")
	for _, p := range []string{"shop", "billing"} {
		mustCall(t, app, http.StatusAccepted, http.MethodPost, "/api/v1/projects", projectDocument(p, p, nil))
	}
	url := "https://mcp.example.com/mcp"
	mustCall(t, app, http.StatusCreated, http.MethodPost, mcpServersPath(""), mcpServerDocument("org-wide", "Org", url, nil))
	created := decodeAs[struct {
		Metadata struct {
			Annotations map[string]string `json:"annotations"`
		} `json:"metadata"`
	}](t, mustCall(t, app, http.StatusCreated, http.MethodPost, mcpServersPath(""),
		inProject(mcpServerDocument("cart", "Cart", url, nil), "shop")))
	assert.Equal(t, "shop", created.Metadata.Annotations[modkit.AnnotationProjectID])
	mustCall(t, app, http.StatusCreated, http.MethodPost, mcpServersPath(""),
		inProject(mcpServerDocument("invoices", "Invoices", url, nil), "billing"))

	t.Run("a server in an unknown project is refused", func(t *testing.T) {
		status, body := call(t, app, http.MethodPost, mcpServersPath(""),
			inProject(mcpServerDocument("lost", "Lost", url, nil), "ghost"))
		assert.Equal(t, http.StatusNotFound, status, string(body))
	})

	t.Run("lists by level", func(t *testing.T) {
		assert.Equal(t, map[string]string{"org-wide": ""}, projectServers(t, app, ""), "no filter lists the organization's")
		assert.Equal(t, map[string]string{"org-wide": "", "cart": "shop"}, projectServers(t, app, "?project=shop"))
		assert.Equal(t, map[string]string{"org-wide": "", "cart": "shop", "invoices": "billing"},
			projectServers(t, app, "?allProjects=true"))
		assert.Equal(t, map[string]string{"org-wide": ""}, projectServers(t, app, "?allProjects=false"))
	})

	t.Run("a bad list query is refused", func(t *testing.T) {
		for query, want := range map[string]int{
			"?project=shop&allProjects=true": http.StatusBadRequest,
			"?allProjects=maybe":             http.StatusBadRequest,
			"?project=ghost":                 http.StatusNotFound,
		} {
			status, body := call(t, app, http.MethodGet, mcpServersPath(query), nil)
			assert.Equal(t, want, status, "%s: %s", query, body)
		}
	})

	t.Run("a read names the project", func(t *testing.T) {
		got := decodeAs[struct {
			Metadata struct {
				Annotations map[string]string `json:"annotations"`
			} `json:"metadata"`
		}](t, mustCall(t, app, http.StatusOK, http.MethodGet, mcpServersPath("/cart"), nil))
		assert.Equal(t, "shop", got.Metadata.Annotations[modkit.AnnotationProjectID])
	})

	t.Run("the project is fixed", func(t *testing.T) {
		for name, doc := range map[string]map[string]any{
			"to another project":  inProject(mcpServerDocument("cart", "Cart", url, nil), "billing"),
			"to the organization": mcpServerDocument("cart", "Cart", url, nil),
		} {
			status, body := call(t, app, http.MethodPut, mcpServersPath("/cart"), doc)
			assert.Equal(t, http.StatusBadRequest, status, "%s: %s", name, body)
		}
		mustCall(t, app, http.StatusOK, http.MethodPut, mcpServersPath("/cart"),
			inProject(mcpServerDocument("cart", "Cart v2", url, nil), "shop"))
	})

	t.Run("a project with MCP servers is not deleted", func(t *testing.T) {
		status, body := call(t, app, http.MethodDelete, "/api/v1/projects/shop", nil)
		assert.Equal(t, http.StatusConflict, status, string(body))
		assert.Contains(t, string(body), "MCP server")

		mustCall(t, app, http.StatusNoContent, http.MethodDelete, mcpServersPath("/cart"), nil)
		status, body = call(t, app, http.MethodDelete, "/api/v1/projects/shop", nil)
		assert.Less(t, status, 300, "with its server gone, the project is deleted: %s", body)
	})
}

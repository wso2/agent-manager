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
	"net/http"
	"net/url"

	"github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/wso2/agent-manager/test/e2e/framework"
)

const mcpServersPath = "/api/v1/mcp-servers"

// FetchServerInfo connects to an upstream MCP server and returns what it offers.
func FetchServerInfo(g Gomega, client *framework.AMPClient, req framework.MCPServerInfoFetchRequest) framework.MCPServerInfoFetchResponse {
	return framework.CallJSON[framework.MCPServerInfoFetchResponse](g, client, http.MethodPost, mcpServersPath+"/fetch-server-info", req, http.StatusOK)
}

// CreateMCPServer registers a core MCP server. A proxy fronts it by its handle (spec.mcpServer).
func CreateMCPServer(g Gomega, client *framework.AMPClient, handle string, spec framework.MCPServerSpec) framework.MCPServerDocument {
	return framework.CallJSON[framework.MCPServerDocument](g, client, http.MethodPost, mcpServersPath,
		NewMCPServerDocument(handle, spec), http.StatusCreated)
}

// NewMCPServerDocument wraps a spec in an McpServer document.
func NewMCPServerDocument(handle string, spec framework.MCPServerSpec) framework.MCPServerDocument {
	return framework.MCPServerDocument{
		APIVersion: framework.MCPProxyAPIVersion,
		Kind:       framework.MCPServerKind,
		Metadata:   framework.DocumentMetadata{Name: handle},
		Spec:       spec,
	}
}

// CreateTestMCPServer registers TestMCPServerURL, with the tools it reports, under handle.
func CreateTestMCPServer(g Gomega, client *framework.AMPClient, handle string) framework.MCPServerDocument {
	info := FetchServerInfo(g, client, framework.MCPServerInfoFetchRequest{URL: framework.TestMCPServerURL})
	return CreateMCPServer(g, client, handle, framework.MCPServerSpec{
		DisplayName:     "E2E MCP server " + handle,
		Upstream:        framework.MCPServerUpstream{URL: framework.TestMCPServerURL},
		MCPSpecVersions: info.SupportedVersions,
		Tools:           info.Tools,
		Prompts:         info.Prompts,
		Resources:       info.Resources,
		ServerInfo:      info.ServerInfo,
	})
}

// GetMCPServer reads a core MCP server by handle.
func GetMCPServer(g Gomega, client *framework.AMPClient, handle string) framework.MCPServerDocument {
	return framework.CallJSON[framework.MCPServerDocument](g, client, http.MethodGet, mcpServersPath+"/"+url.PathEscape(handle), nil, http.StatusOK)
}

// DeleteMCPServer deletes a core MCP server by handle.
func DeleteMCPServer(g Gomega, client *framework.AMPClient, handle string) {
	framework.Call(g, client, http.MethodDelete, mcpServersPath+"/"+url.PathEscape(handle), nil, http.StatusNoContent)
}

// DeleteMCPServerBestEffort deletes a core MCP server, logging instead of failing: for teardown.
func DeleteMCPServerBestEffort(ctx context.Context, client *framework.AMPClient, handle string) {
	if handle == "" {
		return
	}
	response, err := client.DeleteWithContext(ctx, mcpServersPath+"/"+url.PathEscape(handle))
	if err != nil {
		ginkgo.GinkgoWriter.Printf("teardown: delete MCP server %q failed: %v\n", handle, err)
		return
	}
	defer response.Body.Close()
	ginkgo.GinkgoWriter.Printf("teardown: deleted MCP server %q (status %d)\n", handle, response.StatusCode)
}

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

package gwsvc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/reconcile"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// An org MCP proxy fronts a core MCP server: the server is its upstream, with the upstream's credential, its tools
// and its MCP versions, read through the core whenever they are needed.

// frontedServer is the core MCP server with the handle a proxy's spec.mcpServer names; a missing or unknown handle
// is the caller's error.
func (s *MCPProxyService) frontedServer(ctx context.Context, orgUUID string, handle *string) (modkit.MCPServer, error) {
	if handle == nil || strings.TrimSpace(*handle) == "" {
		return modkit.MCPServer{}, fmt.Errorf("%w: spec.mcpServer is required: the handle of the MCP server the proxy fronts",
			httpx.ErrInvalidInput)
	}
	server, err := s.coreAPI.GetMCPServer(ctx, orgUUID, strings.TrimSpace(*handle))
	if errors.Is(err, modkit.ErrNotFound) {
		return modkit.MCPServer{}, fmt.Errorf("%w: MCP server %q not found", httpx.ErrInvalidInput, *handle)
	}
	if err != nil {
		return modkit.MCPServer{}, fmt.Errorf("failed to read MCP server %q: %w", *handle, err)
	}
	return server, nil
}

// mcpServerHandles names the organization's MCP servers by id.
type mcpServerHandles map[string]string

// serverHandles reads the organization's MCP servers' handles.
func (s *MCPProxyService) serverHandles(ctx context.Context, orgUUID string) (mcpServerHandles, error) {
	servers, err := s.coreAPI.ListMCPServers(ctx, orgUUID)
	if err != nil {
		return nil, fmt.Errorf("failed to list MCP servers: %w", err)
	}
	handles := make(mcpServerHandles, len(servers))
	for _, server := range servers {
		handles[server.ID] = server.Handle
	}
	return handles, nil
}

// of is the handle of the server proxy fronts; nil when it fronts none.
func (h mcpServerHandles) of(proxy *gwmodels.MCPProxy) *string {
	if proxy.MCPServerID == nil {
		return nil
	}
	if handle, ok := h[*proxy.MCPServerID]; ok {
		return &handle
	}
	return nil
}

// MCPServerToolNames are the names of the tools an MCP server lists, as its tools/list returned them.
func MCPServerToolNames(server modkit.MCPServer) ([]string, error) {
	if len(server.Tools) == 0 {
		return nil, nil
	}
	var tools []map[string]any
	if err := json.Unmarshal(server.Tools, &tools); err != nil {
		return nil, fmt.Errorf("read the tools of MCP server %q: %w", server.Handle, err)
	}
	names := make([]string, 0, len(tools))
	for _, tool := range tools {
		if name, ok := tool["name"].(string); ok && name != "" {
			names = append(names, name)
		}
	}
	return names, nil
}

// RedeployProxiesOn redeploys every MCP proxy that fronts the MCP server serverID wherever it is placed, so the
// gateways pull the server's current upstream; each placement gets a new deployment. An artifact that does not
// render stays owed to its gateways, which the error does not repeat; only a failure to queue the redeploy is
// returned, to be retried.
func (s *MCPProxyService) RedeployProxiesOn(ctx context.Context, orgID, serverID string) error {
	artifacts, err := gwrepo.MCPProxyArtifactsFronting(ctx, s.db, orgID, serverID)
	if err != nil {
		return fmt.Errorf("list the MCP proxies of MCP server %s: %w", serverID, err)
	}
	var errs []error
	for _, artifact := range artifacts {
		err := s.core.MarkStale(ctx, gwmodels.KindMCPMapping, orgID, artifact, nil, "the MCP server changed")
		var failed *reconcile.RenderFailedError
		if err != nil && !errors.As(err, &failed) {
			errs = append(errs, fmt.Errorf("artifact %s: %w", artifact, err))
		}
	}
	return errors.Join(errs...)
}

// DeleteServerProxies is the mcp_server.deleted handler's work: it deletes the proxy of the deleted MCP server
// serverID, which goes with its server, taking it off its gateways. The server's delete refused while agents used
// the proxy. A proxy already gone is no error; anything else is returned, so the event is retried.
func (s *MCPProxyService) DeleteServerProxies(ctx context.Context, orgID, serverID string) error {
	handles, total, err := gwrepo.MCPProxiesFronting(s.db.WithContext(ctx), orgID, serverID, maxServerProxies)
	if err != nil {
		return fmt.Errorf("list the MCP proxies of MCP server %s: %w", serverID, err)
	}
	// A server made before it had one proxy may have more than a delete handles at once; the rest are left for
	// the event's retry, which lists them again.
	var errs []error
	if total > int64(len(handles)) {
		errs = append(errs, fmt.Errorf("MCP server %s has %d more MCP proxies to delete", serverID, total-int64(len(handles))))
	}
	for _, handle := range handles {
		proxy, err := s.repo.GetByHandle(gwmodels.LoadingToDelete(ctx), handle, orgID)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			continue
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("read MCP proxy %s: %w", handle, err))
			continue
		}
		// A server deleted and recreated under the same handle has a proxy of its own.
		if proxy.MCPServerID == nil || *proxy.MCPServerID != serverID {
			continue
		}
		if err := s.deleteServerProxy(ctx, orgID, proxy); err != nil && !errors.Is(err, gwerr.ErrMCPProxyNotFound) {
			errs = append(errs, fmt.Errorf("delete MCP proxy %s: %w", handle, err))
		}
	}
	return errors.Join(errs...)
}

// deleteServerProxy deletes one proxy of a deleted server. A proxy a gateway created is deleted as Delete deletes it:
// only the gateways it was sent to are told, and one a gateway still runs is kept until the event's retry finds it
// undeployed.
func (s *MCPProxyService) deleteServerProxy(ctx context.Context, orgID string, proxy *gwmodels.MCPProxy) error {
	imported, err := s.imported(ctx, orgID, proxy.UUID)
	if err != nil {
		return fmt.Errorf("check the origin of MCP proxy %s: %w", proxy.Handle, err)
	}
	sentOnly, err := s.guard.DeletesToSentGatewaysOnly(ctx, orgID, imported, proxy.MCPServerID)
	if err != nil {
		return err
	}
	return s.deleteLoadedMCPProxy(ctx, orgID, proxy, imported, sentOnly)
}

// maxServerProxies bounds the proxies of one server a delete handles at once; a server made now has one.
var maxServerProxies = 100

// SetMaxServerProxies sets how many proxies of one server a delete handles at once and returns what puts it back,
// so a test can reach the bound without making a hundred proxies. Not for use outside tests.
func SetMaxServerProxies(n int) (restore func()) {
	prev := maxServerProxies
	maxServerProxies = n
	return func() { maxServerProxies = prev }
}

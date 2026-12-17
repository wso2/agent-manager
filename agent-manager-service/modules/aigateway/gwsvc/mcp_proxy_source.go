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
	"net/url"
	"strings"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/mcpprobev1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// An MCP proxy fronts one source: a core MCP server (spec.mcpServer), whose upstream, credential and tools are read
// through the core when they are needed, or a public URL of its own (spec.upstream), whose tools the service fetches
// when the proxy is created and whenever the URL or its credential changes. The proxy keeps one internal endpoint,
// which carries its gateway settings and, for a URL proxy, its upstream.

// defaultMCPEndpointHandle is the handle of a new proxy's one internal endpoint. A proxy saved before the endpoint
// was hidden keeps the handle of its first one, so its gateway artifacts keep their names.
const defaultMCPEndpointHandle = "default"

// UseProbe sets the gateway's way to mcp.probe/v1, which reads what a URL proxy's upstream offers.
func (s *MCPProxyService) UseProbe(p *MCPProbe) {
	s.prober = p
}

// probe reads the MCP server at a URL proxy's upstream. A list the server didn't answer is stored as empty.
func (s *MCPProxyService) probe(ctx context.Context, orgUUID, url, header, value string) (mcpprobev1.Offers, error) {
	offers, ok, err := s.prober.Probe(ctx, orgUUID, url, header, value)
	switch {
	case !ok:
		return mcpprobev1.Offers{}, errors.New("the core does not provide mcp.probe/v1")
	case errors.Is(err, mcpprobev1.ErrBusy):
		return mcpprobev1.Offers{}, fmt.Errorf("%w: %w", gwerr.ErrMCPProbeBusy, err)
	case errors.Is(err, mcpprobev1.ErrRefused), errors.Is(err, mcpprobev1.ErrUnreachable),
		errors.Is(err, mcpprobev1.ErrUnauthorized):
		return mcpprobev1.Offers{}, fmt.Errorf("%w: spec.upstream: %w", httpx.ErrInvalidInput, err)
	case err != nil:
		return mcpprobev1.Offers{}, fmt.Errorf("failed to read the MCP server at spec.upstream.url: %w", err)
	}
	for _, list := range []*json.RawMessage{&offers.Tools, &offers.Prompts, &offers.Resources} {
		if *list == nil {
			*list = json.RawMessage(`[]`)
		}
	}
	return offers, nil
}

// mcpProxySource is what a create or update resolved the proxy's source to: exactly one of server and upstream.
type mcpProxySource struct {
	server *modkit.MCPServer
	// upstream is a URL proxy's, its auth carrying the new credential in Value or the kept one in SecretRef.
	upstream *gwmodels.UpstreamEndpoint
	// info is what the URL offers, fetched now; nil keeps what the proxy last fetched.
	info *mcpprobev1.Offers
	// keptFor is the stored URL the kept credential was checked against; "" when the request gives a credential or
	// none. A save goes ahead only while the proxy still stores it, so the credential stays with its origin.
	keptFor string
}

// keptCredentialMoved reports whether proxy no longer stores the URL a kept credential was checked against: another
// save changed the upstream, and the credential now stored may be for another origin.
func (src mcpProxySource) keptCredentialMoved(proxy *gwmodels.MCPProxy) bool {
	if src.keptFor == "" {
		return false
	}
	stored := mcpProxyUpstreamOf(proxy)
	return stored == nil || stored.URL != src.keptFor
}

// errMCPUpstreamMoved is the conflict of a save whose kept credential's upstream another save changed.
var errMCPUpstreamMoved = fmt.Errorf("%w: the MCP proxy's upstream changed while this update was checked; read it again",
	httpx.ErrConflict)

// url is the address the placement checks judge.
func (src mcpProxySource) url() string {
	if src.server != nil {
		return src.server.Upstream.URL
	}
	return src.upstream.URL
}

func (src mcpProxySource) serverID() *string {
	if src.server == nil {
		return nil
	}
	id := src.server.ID
	return &id
}

// requestProject is the project the request's project-id annotation names, or nil for an organization-level proxy.
func (s *MCPProxyService) requestProject(ctx context.Context, orgUUID string, name *string) (*modkit.Project, error) {
	if name == nil || strings.TrimSpace(*name) == "" {
		return nil, nil //nolint:nilnil // no project is an organization-level proxy, not an error
	}
	return LookupProject(ctx, s.coreAPI, orgUUID, strings.TrimSpace(*name))
}

// resolveMCPProxySource checks the request's source against the proxy's handle and project and, for a URL, fetches
// what it offers when it is new or changed. current is the proxy an update changes, nil on create.
func (s *MCPProxyService) resolveMCPProxySource(
	ctx context.Context, orgUUID, handle string, project *modkit.Project, req *gwmodels.MCPProxyDTO,
	current *gwmodels.MCPProxy,
) (mcpProxySource, error) {
	hasServer := req.McpServer != nil && strings.TrimSpace(*req.McpServer) != ""
	if hasServer == (req.Upstream != nil) {
		return mcpProxySource{}, fmt.Errorf("%w: give exactly one of spec.mcpServer (an MCP server's handle) and spec.upstream (a URL)",
			httpx.ErrInvalidInput)
	}
	if current != nil && hasServer != (current.MCPServerID != nil) {
		return mcpProxySource{}, fmt.Errorf("%w: a proxy's source cannot change between an MCP server and a URL; create another proxy",
			httpx.ErrInvalidInput)
	}
	if hasServer {
		return s.resolveServerSource(ctx, orgUUID, handle, project, strings.TrimSpace(*req.McpServer), current)
	}
	return s.resolveURLSource(ctx, orgUUID, req.Upstream, current)
}

// resolveServerSource: the server is named by handle, has at most one proxy, named after it, in its own scope.
func (s *MCPProxyService) resolveServerSource(
	ctx context.Context, orgUUID, handle string, project *modkit.Project, serverHandle string, current *gwmodels.MCPProxy,
) (mcpProxySource, error) {
	server, err := s.frontedServer(ctx, orgUUID, &serverHandle)
	if err != nil {
		// A server's handle may look like a UUID, so it is looked up before being taken for an id.
		if _, isID := uuid.Parse(serverHandle); isID == nil && errors.Is(err, httpx.ErrInvalidInput) {
			return mcpProxySource{}, fmt.Errorf("%w: spec.mcpServer takes the MCP server's handle, not its id", httpx.ErrInvalidInput)
		}
		return mcpProxySource{}, err
	}
	// A new proxy is named after its server. One made before that rule keeps its own name, so it can still be
	// edited (or undeployed with spec.gateways: []) while it fronts the same server.
	if current == nil && server.Handle != handle {
		return mcpProxySource{}, fmt.Errorf("%w: a proxy of an MCP server is named after it: metadata.name must be %q",
			httpx.ErrInvalidInput, server.Handle)
	}
	if current != nil && *current.MCPServerID != server.ID {
		return mcpProxySource{}, fmt.Errorf("%w: spec.mcpServer cannot change", httpx.ErrInvalidInput)
	}
	projectID := ""
	if project != nil {
		projectID = project.ID
	}
	if server.ProjectID != projectID {
		return mcpProxySource{}, fmt.Errorf("%w: the proxy of MCP server %q must be in the server's project: give it the server's project-id annotation",
			httpx.ErrInvalidInput, serverHandle)
	}
	return mcpProxySource{server: &server}, nil
}

// resolveURLSource checks the URL and its credential and fetches what the URL offers when the proxy is new, the URL
// changed or a new credential was given. An update that leaves upstream.auth.value out keeps the stored credential,
// unless the URL moved to another origin: the credential was given for the old one.
func (s *MCPProxyService) resolveURLSource(
	ctx context.Context, orgUUID string, in *gwmodels.MCPProxyUpstream, current *gwmodels.MCPProxy,
) (mcpProxySource, error) {
	rawURL := strings.TrimSpace(in.URL)
	next, err := url.Parse(rawURL)
	if rawURL == "" || err != nil || (next.Scheme != "https" && next.Scheme != "http") || next.Host == "" {
		return mcpProxySource{}, fmt.Errorf("%w: spec.upstream.url must be an http or https URL", httpx.ErrInvalidInput)
	}
	var stored *gwmodels.UpstreamEndpoint
	if current != nil {
		stored = mcpProxyUpstreamOf(current)
	}

	upstream := &gwmodels.UpstreamEndpoint{URL: rawURL}
	credentialChanged := false
	if a := in.Auth; a != nil && !strings.EqualFold(strings.TrimSpace(a.Type), "none") {
		authType := strings.TrimSpace(a.Type)
		header := ""
		if a.Header != nil {
			header = strings.TrimSpace(*a.Header)
		}
		if header == "" {
			return mcpProxySource{}, fmt.Errorf("%w: spec.upstream.auth.header is required", httpx.ErrInvalidInput)
		}
		auth := &gwmodels.UpstreamAuth{Type: &authType, Header: &header}
		switch {
		case a.Value != nil:
			value := *a.Value
			auth.Value = &value
			credentialChanged = true
		case stored != nil && stored.Auth != nil && stored.Auth.SecretRef != nil:
			prev, perr := url.Parse(stored.URL)
			if perr != nil || !isSameOrigin(prev, next) {
				return mcpProxySource{}, fmt.Errorf("%w: spec.upstream.url moves to another origin; give spec.upstream.auth.value again",
					httpx.ErrInvalidInput)
			}
			ref := *stored.Auth.SecretRef
			auth.SecretRef = &ref
		default:
			return mcpProxySource{}, fmt.Errorf("%w: spec.upstream.auth.value is required", httpx.ErrInvalidInput)
		}
		upstream.Auth = auth
	}

	src := mcpProxySource{upstream: upstream}
	if upstream.Auth != nil && upstream.Auth.SecretRef != nil {
		src.keptFor = stored.URL
	}
	// What was fetched stays while the URL and the way it is called stay: a new credential, or auth added, removed
	// or sent in another header, may reach other tools.
	if stored != nil && stored.URL == rawURL && !credentialChanged && sameAuthCall(stored.Auth, upstream.Auth) &&
		len(current.Configuration.Tools) > 0 {
		return src, nil
	}
	headerName, headerValue := "", ""
	if upstream.Auth != nil {
		headerName = *upstream.Auth.Header
		if upstream.Auth.Value != nil {
			headerValue = *upstream.Auth.Value
		} else if upstream.Auth.SecretRef != nil {
			if headerValue, err = s.secrets.Get(ctx, orgUUID, *upstream.Auth.SecretRef); err != nil {
				return mcpProxySource{}, fmt.Errorf("failed to read the MCP proxy's upstream credential: %w", err)
			}
			// A save commits the upstream and its credential together, so reading the proxy after the credential
			// shows whether the credential read is still the one checked against this origin.
			if s.repo != nil {
				latest, err := s.repo.GetByHandle(ctx, proxyHandleOf(current), orgUUID)
				if err != nil {
					return mcpProxySource{}, fmt.Errorf("failed to read MCP proxy %q again: %w", proxyHandleOf(current), err)
				}
				if src.keptCredentialMoved(latest) {
					return mcpProxySource{}, errMCPUpstreamMoved
				}
			}
		}
	}
	info, err := s.probe(ctx, orgUUID, rawURL, headerName, headerValue)
	if err != nil {
		return mcpProxySource{}, err
	}
	src.info = &info
	return src, nil
}

// mcpProxyUpstreamOf is a URL proxy's upstream, as its one endpoint stores it; nil for any other proxy.
func mcpProxyUpstreamOf(proxy *gwmodels.MCPProxy) *gwmodels.UpstreamEndpoint {
	if !proxy.FrontsURL() || len(proxy.Endpoints) == 0 {
		return nil
	}
	return proxy.Endpoints[0].Configuration.Upstream
}

// mcpEndpointHandleOf is the handle of the proxy's one endpoint: the stored one, or the default for a new proxy.
func mcpEndpointHandleOf(proxy *gwmodels.MCPProxy) string {
	if proxy != nil && len(proxy.Endpoints) > 0 && proxy.Endpoints[0].Handle != "" {
		return proxy.Endpoints[0].Handle
	}
	return defaultMCPEndpointHandle
}

// singleMCPEndpoint is the request's gateway settings as the proxy's one endpoint. gateways are the gateways it is
// placed on, by handle.
func singleMCPEndpoint(req *gwmodels.MCPProxyDTO, handle string, gateways []string) []gwmodels.MCPProxyEndpointDTO {
	return []gwmodels.MCPProxyEndpointDTO{{
		ID:         handle,
		Name:       handle,
		Resilience: req.Resilience,
		Policies:   req.Policies,
		Security:   req.Security,
		Gateways:   gateways,
	}}
}

// applyMCPProxySource sets the source on the proxy row: the server it fronts, or what its URL last offered.
func applyMCPProxySource(proxy *gwmodels.MCPProxy, src mcpProxySource, previous *gwmodels.MCPProxyConfig) {
	proxy.MCPServerID = src.serverID()
	switch {
	case src.info != nil:
		proxy.Configuration.SpecVersions = src.info.SpecVersions
		proxy.Configuration.Tools = src.info.Tools
		proxy.Configuration.Prompts = src.info.Prompts
		proxy.Configuration.Resources = src.info.Resources
	case src.upstream != nil && previous != nil:
		proxy.Configuration.SpecVersions = previous.SpecVersions
		proxy.Configuration.Tools = previous.Tools
		proxy.Configuration.Prompts = previous.Prompts
		proxy.Configuration.Resources = previous.Resources
	}
}

// flattenMCPProxyDTO fills the body's gateway settings and upstream from the proxy's one endpoint, once the
// placement has been reported on it.
func flattenMCPProxyDTO(dto *gwmodels.MCPProxyDTO, proxy *gwmodels.MCPProxy, server *string) {
	if dto == nil || proxy == nil {
		return
	}
	dto.McpServer = server
	if len(dto.Endpoints) > 0 {
		endpoint := dto.Endpoints[0]
		dto.Resilience, dto.Policies, dto.Security = endpoint.Resilience, endpoint.Policies, endpoint.Security
	}
	// A proxy published from an agent fronts the agent's in-cluster address, which is not reported.
	if upstream := mcpProxyUpstreamOf(proxy); upstream != nil && !proxy.PublishedFromAgent() {
		out := &gwmodels.MCPProxyUpstream{URL: upstream.URL}
		if a := upstream.Auth; a != nil && a.Type != nil && *a.Type != "none" {
			// A read never returns the credential.
			out.Auth = &gwmodels.MCPProxyUpstreamAuth{Type: *a.Type, Header: a.Header}
		}
		dto.Upstream = out
	}
	if proxy.FrontsURL() {
		dto.McpSpecVersions = proxy.Configuration.SpecVersions
		dto.Tools, dto.Prompts, dto.Resources = proxy.Configuration.Tools, proxy.Configuration.Prompts, proxy.Configuration.Resources
	}
	if proxy.ProjectUUID != nil {
		dto.ProjectName = proxy.ProjectName
	}
}

// upstreamAuthOf is the upstream's auth, nil for no upstream.
func upstreamAuthOf(upstream *gwmodels.UpstreamEndpoint) *gwmodels.UpstreamAuth {
	if upstream == nil {
		return nil
	}
	return upstream.Auth
}

// sameProject reports whether a request's project-id annotation names the proxy's project; both empty is the
// organization.
func sameProject(requested, stored *string) bool {
	a, b := "", ""
	if requested != nil {
		a = strings.TrimSpace(*requested)
	}
	if stored != nil {
		b = *stored
	}
	return a == b
}

// currentMCPEndpointEnvironments are the environments the proxy's one endpoint is bound to, with no gateway named:
// each binding resolves to the gateway it is already placed on.
func currentMCPEndpointEnvironments(proxy *gwmodels.MCPProxy) []gwmodels.MCPEndpointEnvironmentDTO {
	if len(proxy.Endpoints) == 0 {
		return nil
	}
	out := make([]gwmodels.MCPEndpointEnvironmentDTO, 0, len(proxy.Endpoints[0].Environments))
	for _, ee := range proxy.Endpoints[0].Environments {
		out = append(out, gwmodels.MCPEndpointEnvironmentDTO{EnvironmentUUID: ee.EnvironmentUUID.String()})
	}
	return out
}

// sameEnvironments reports whether a and b name the same environments, in any order.
func sameEnvironments(a, b []gwmodels.MCPEndpointEnvironmentDTO) bool {
	if len(a) != len(b) {
		return false
	}
	seen := make(map[string]int, len(a))
	for _, e := range a {
		seen[e.EnvironmentUUID]++
	}
	for _, e := range b {
		if seen[e.EnvironmentUUID] == 0 {
			return false
		}
		seen[e.EnvironmentUUID]--
	}
	return true
}

// sameAuthCall reports whether a and b send a credential the same way: both none, or the same type in the same
// header. The credential itself is compared by the caller.
func sameAuthCall(a, b *gwmodels.UpstreamAuth) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return strings.EqualFold(valueOrEmpty(a.Type), valueOrEmpty(b.Type)) &&
		strings.EqualFold(valueOrEmpty(a.Header), valueOrEmpty(b.Header))
}

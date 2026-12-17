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
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/mcpprobev1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// probeRequest is one probe a urlProber was asked for.
type probeRequest struct {
	org, url, header, value string
}

// urlProber answers every probe with offers or err and records the requests.
type urlProber struct {
	offers   mcpprobev1.Offers
	err      error
	requests []probeRequest
}

func (p *urlProber) Probe(_ context.Context, orgID, url, header, value string) (mcpprobev1.Offers, error) {
	p.requests = append(p.requests, probeRequest{org: orgID, url: url, header: header, value: value})
	return p.offers, p.err
}

// sourceService resolves sources against the org's servers, probing URLs with prober.
func sourceService(prober *urlProber, servers ...modkit.MCPServer) *MCPProxyService {
	svc := &MCPProxyService{coreAPI: mcpServerCore(servers...), logger: discardLogger(), secrets: gwtest.NewSecrets()}
	probe := NewMCPProbe()
	probe.Use(func() (mcpprobev1.Prober, bool) { return prober, true })
	svc.UseProbe(probe)
	return svc
}

func urlUpstream(rawURL string, value *string) *gwmodels.MCPProxyUpstream {
	return &gwmodels.MCPProxyUpstream{
		URL:  rawURL,
		Auth: &gwmodels.MCPProxyUpstreamAuth{Type: "api-key", Header: strPtr("X-API-Key"), Value: value},
	}
}

// storedURLProxy is a URL proxy whose credential is stored under ref and whose tools were fetched.
func storedURLProxy(rawURL, ref string) *gwmodels.MCPProxy {
	authType, header := "api-key", "X-API-Key"
	return &gwmodels.MCPProxy{
		UUID:          uuid.New(),
		Configuration: gwmodels.MCPProxyConfig{Tools: json.RawMessage(`[{"name":"forecast"}]`)},
		Endpoints: []gwmodels.MCPProxyEndpoint{{Handle: "default", Configuration: gwmodels.MCPEndpointConfig{
			Upstream: &gwmodels.UpstreamEndpoint{
				URL:  rawURL,
				Auth: &gwmodels.UpstreamAuth{Type: &authType, Header: &header, SecretRef: &ref},
			},
		}}},
	}
}

func TestResolveMCPProxySourceNeedsExactlyOne(t *testing.T) {
	svc := sourceService(&urlProber{})
	for name, req := range map[string]*gwmodels.MCPProxyDTO{
		"neither": {},
		"both":    {McpServer: strPtr("weather"), Upstream: urlUpstream("https://mcp.example.com/mcp", strPtr("k"))},
	} {
		_, err := svc.resolveMCPProxySource(context.Background(), "org1", "weather", nil, req, nil)
		assert.ErrorIs(t, err, httpx.ErrInvalidInput, name)
	}
}

// A server's proxy is named after the server, by its handle, in the server's scope.
func TestResolveServerSource(t *testing.T) {
	serverID := uuid.NewString()
	orgServer := modkit.MCPServer{ID: serverID, Handle: "weather", Upstream: modkit.Upstream{URL: publicMCPUpstream}}
	projectServer := modkit.MCPServer{
		ID: uuid.NewString(), Handle: "shop-mcp", ProjectID: "p-shop",
		Upstream: modkit.Upstream{URL: publicMCPUpstream},
	}
	svc := sourceService(&urlProber{}, orgServer, projectServer)
	ctx := context.Background()
	shop := &modkit.Project{ID: "p-shop", Name: "shop"}
	resolve := func(handle string, project *modkit.Project, server string, current *gwmodels.MCPProxy) error {
		_, err := svc.resolveMCPProxySource(ctx, "org1", handle, project, &gwmodels.MCPProxyDTO{McpServer: &server}, current)
		return err
	}

	require.NoError(t, resolve("weather", nil, "weather", nil))
	require.NoError(t, resolve("shop-mcp", shop, "shop-mcp", nil))

	err := resolve(serverID, nil, serverID, nil)
	require.ErrorIs(t, err, httpx.ErrInvalidInput)
	assert.ErrorContains(t, err, "handle, not its id")

	err = resolve("weather-proxy", nil, "weather", nil)
	require.ErrorIs(t, err, httpx.ErrInvalidInput)
	assert.ErrorContains(t, err, `metadata.name must be "weather"`)

	err = resolve("shop-mcp", nil, "shop-mcp", nil)
	require.ErrorIs(t, err, httpx.ErrInvalidInput, "a project server's proxy is in its project")
	err = resolve("weather", shop, "weather", nil)
	require.ErrorIs(t, err, httpx.ErrInvalidInput, "an organization server's proxy is at the organization")

	other := uuid.NewString()
	err = resolve("weather", nil, "weather", &gwmodels.MCPProxy{MCPServerID: &other})
	require.ErrorIs(t, err, httpx.ErrInvalidInput, "the server cannot change")

	// A proxy made before proxies were named after their server is still edited while it fronts the same server.
	require.NoError(t, resolve("weather-proxy", nil, "weather", &gwmodels.MCPProxy{MCPServerID: &serverID}),
		"a legacy proxy keeps its own name")

	err = resolve("weather", nil, "weather", storedURLProxy("https://mcp.example.com/mcp", "ref"))
	require.ErrorIs(t, err, httpx.ErrInvalidInput, "a URL proxy cannot become a server's")
	assert.ErrorContains(t, err, "cannot change between an MCP server and a URL")
}

// A new URL proxy fetches what the URL offers, with the credential it was given.
func TestResolveURLSourceProbesOnCreate(t *testing.T) {
	prober := &urlProber{offers: mcpprobev1.Offers{SpecVersions: []string{"2025-06-18"}, Tools: json.RawMessage(`[{"name":"forecast"}]`)}}
	svc := sourceService(prober)

	src, err := svc.resolveMCPProxySource(context.Background(), "org1", "weather", nil,
		&gwmodels.MCPProxyDTO{Upstream: urlUpstream("https://mcp.example.com/mcp", strPtr("key-1"))}, nil)
	require.NoError(t, err)
	require.Len(t, prober.requests, 1)
	assert.Equal(t, probeRequest{org: "org1", url: "https://mcp.example.com/mcp", header: "X-API-Key", value: "key-1"}, prober.requests[0])
	require.NotNil(t, src.info)
	assert.Equal(t, []string{"2025-06-18"}, src.info.SpecVersions)
	require.NotNil(t, src.upstream.Auth.Value)
	assert.Equal(t, "key-1", *src.upstream.Auth.Value)
}

func TestResolveURLSourceRefusals(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		upstream *gwmodels.MCPProxyUpstream
		probeErr error
		want     error
	}{
		"not http":      {upstream: urlUpstream("ftp://mcp.example.com", strPtr("k")), want: httpx.ErrInvalidInput},
		"no credential": {upstream: urlUpstream("https://mcp.example.com/mcp", nil), want: httpx.ErrInvalidInput},
		"no header": {upstream: &gwmodels.MCPProxyUpstream{
			URL:  "https://mcp.example.com/mcp",
			Auth: &gwmodels.MCPProxyUpstreamAuth{Type: "api-key", Value: strPtr("k")},
		}, want: httpx.ErrInvalidInput},
		"unauthorized": {
			upstream: urlUpstream("https://mcp.example.com/mcp", strPtr("k")), probeErr: mcpprobev1.ErrUnauthorized,
			want: httpx.ErrInvalidInput,
		},
		"private address": {
			upstream: urlUpstream("https://10.0.0.1/mcp", strPtr("k")), probeErr: mcpprobev1.ErrRefused,
			want: httpx.ErrInvalidInput,
		},
		"busy": {
			upstream: urlUpstream("https://mcp.example.com/mcp", strPtr("k")), probeErr: mcpprobev1.ErrBusy,
			want: gwerr.ErrMCPProbeBusy,
		},
	} {
		t.Run(name, func(t *testing.T) {
			svc := sourceService(&urlProber{err: c.probeErr})
			_, err := svc.resolveMCPProxySource(ctx, "org1", "weather", nil, &gwmodels.MCPProxyDTO{Upstream: c.upstream}, nil)
			assert.ErrorIs(t, err, c.want)
		})
	}
}

// An update that leaves the credential out keeps the stored one while the URL stays on its origin, and fetches
// nothing when neither the URL nor the credential changed.
func TestResolveURLSourceKeepsTheCredentialOnTheSameOrigin(t *testing.T) {
	prober := &urlProber{}
	svc := sourceService(prober)
	current := storedURLProxy("https://mcp.example.com/mcp", "mcp-proxies/x/upstream-auth")

	src, err := svc.resolveMCPProxySource(context.Background(), "org1", "weather", nil,
		&gwmodels.MCPProxyDTO{Upstream: urlUpstream("https://mcp.example.com/mcp", nil)}, current)
	require.NoError(t, err)
	assert.Empty(t, prober.requests, "nothing changed, so nothing is fetched")
	assert.Nil(t, src.info, "the stored tools are kept")
	require.NotNil(t, src.upstream.Auth.SecretRef)
	assert.Equal(t, "mcp-proxies/x/upstream-auth", *src.upstream.Auth.SecretRef)
	assert.Nil(t, src.upstream.Auth.Value)
}

// A credential given for one origin is never sent to another: moving the URL there needs the credential again.
func TestResolveURLSourceRefusesToCarryTheCredentialToAnotherOrigin(t *testing.T) {
	prober := &urlProber{}
	svc := sourceService(prober)
	current := storedURLProxy("https://mcp.example.com/mcp", "mcp-proxies/x/upstream-auth")

	_, err := svc.resolveMCPProxySource(context.Background(), "org1", "weather", nil,
		&gwmodels.MCPProxyDTO{Upstream: urlUpstream("https://attacker.example.net/mcp", nil)}, current)
	require.ErrorIs(t, err, httpx.ErrInvalidInput)
	assert.ErrorContains(t, err, "another origin")
	assert.Empty(t, prober.requests, "the stored credential is never sent")
}

// A kept credential is sent only while the proxy still stores the URL it was checked against: when another save has
// moved the upstream since, the credential now stored may be for another origin, and the save is refused.
func TestResolveURLSourceRefusesAKeptCredentialWhoseUpstreamMoved(t *testing.T) {
	prober := &urlProber{}
	svc := sourceService(prober)
	current := storedURLProxy("https://mcp.example.com/mcp", "ref")
	require.NoError(t, svc.secrets.Put(context.Background(), "org1", "ref", "s3cret"))
	moved := storedURLProxy("https://other.example.com/mcp", "ref")
	svc.repo = &gwrepomocks.MCPProxyRepositoryMock{
		GetByHandleFunc: func(context.Context, string, string) (*gwmodels.MCPProxy, error) { return moved, nil },
	}

	_, err := svc.resolveURLSource(context.Background(), "org1", urlUpstream("https://mcp.example.com/v2", nil), current)
	require.ErrorIs(t, err, httpx.ErrConflict)
	assert.Empty(t, prober.requests, "the credential is not sent")

	src := mcpProxySource{keptFor: "https://mcp.example.com/mcp"}
	assert.False(t, src.keptCredentialMoved(current))
	assert.True(t, src.keptCredentialMoved(moved))
	assert.False(t, mcpProxySource{}.keptCredentialMoved(moved), "a credential given with the save is not checked")
}

// A server's proxy goes with its server: deleting it alone is refused.
func TestDeleteServerProxyIsRefused(t *testing.T) {
	serverID := uuid.NewString()
	proxy := &gwmodels.MCPProxy{UUID: uuid.New(), MCPServerID: &serverID, Artifact: &gwmodels.Artifact{Handle: "weather"}}
	svc := orgPickerSvc(nil, proxy)
	svc.coreAPI.(*gwtest.Core).AddMCPServer("org1", modkit.MCPServer{ID: serverID, Handle: "weather"}, "")

	err := svc.Delete(context.Background(), "org1", "weather")
	require.ErrorIs(t, err, gwerr.ErrMCPProxyServerOwned)
}

// A proxy that does not carry its server's handle was made before proxies were named after their server, and one
// whose server is gone fronts nothing: neither is refused as the server's own.
func TestNamedAfterItsServer(t *testing.T) {
	serverID, goneID := uuid.NewString(), uuid.NewString()
	svc := orgPickerSvc(nil)
	svc.coreAPI.(*gwtest.Core).AddMCPServer("org1", modkit.MCPServer{ID: serverID, Handle: "weather"}, "")
	ctx := context.Background()
	proxy := func(handle, server string) *gwmodels.MCPProxy {
		return &gwmodels.MCPProxy{MCPServerID: &server, Artifact: &gwmodels.Artifact{Handle: handle}}
	}

	owned, err := svc.namedAfterItsServer(ctx, "org1", proxy("weather", serverID))
	require.NoError(t, err)
	assert.True(t, owned)
	owned, err = svc.namedAfterItsServer(ctx, "org1", proxy("weather-proxy", serverID))
	require.NoError(t, err)
	assert.False(t, owned, "a legacy proxy is deleted on its own")
	owned, err = svc.namedAfterItsServer(ctx, "org1", proxy("weather", goneID))
	require.NoError(t, err)
	assert.False(t, owned, "a proxy whose server is gone is deleted on its own")
}

// What was fetched is kept only while the URL is called the same way: removing the auth, or sending the kept
// credential in another header, fetches the tools again.
func TestResolveURLSourceRefetchesWhenTheAuthChanges(t *testing.T) {
	const ref = "mcp-proxies/x/upstream-auth"
	for name, upstream := range map[string]*gwmodels.MCPProxyUpstream{
		"auth removed": {URL: "https://mcp.example.com/mcp"},
		"other header": {
			URL:  "https://mcp.example.com/mcp",
			Auth: &gwmodels.MCPProxyUpstreamAuth{Type: "api-key", Header: strPtr("Authorization")},
		},
		"other type": {
			URL:  "https://mcp.example.com/mcp",
			Auth: &gwmodels.MCPProxyUpstreamAuth{Type: "bearer", Header: strPtr("X-API-Key")},
		},
	} {
		t.Run(name, func(t *testing.T) {
			prober := &urlProber{}
			svc := sourceService(prober)
			require.NoError(t, svc.secrets.Put(context.Background(), "org1", ref, "kept-key"))
			src, err := svc.resolveMCPProxySource(context.Background(), "org1", "weather", nil,
				&gwmodels.MCPProxyDTO{Upstream: upstream}, storedURLProxy("https://mcp.example.com/mcp", ref))
			require.NoError(t, err)
			require.Len(t, prober.requests, 1, "the tools are fetched again")
			assert.NotNil(t, src.info)
			if upstream.Auth != nil {
				assert.Equal(t, "kept-key", prober.requests[0].value, "the kept credential is sent")
			}
		})
	}
}

func TestSameEnvironments(t *testing.T) {
	envs := func(ids ...string) []gwmodels.MCPEndpointEnvironmentDTO {
		out := make([]gwmodels.MCPEndpointEnvironmentDTO, 0, len(ids))
		for _, id := range ids {
			out = append(out, gwmodels.MCPEndpointEnvironmentDTO{EnvironmentUUID: id})
		}
		return out
	}
	assert.True(t, sameEnvironments(nil, envs()))
	assert.True(t, sameEnvironments(envs("a", "b"), envs("b", "a")))
	assert.False(t, sameEnvironments(envs("a"), nil), "an undeploy since the read")
	assert.False(t, sameEnvironments(envs("a", "a"), envs("a", "b")))
}

// A server's proxy is deleted only with its server, unless an agent published it or it has more than one
// endpoint, which the API no longer edits.
func TestDeletesWithItsServer(t *testing.T) {
	serverID := uuid.NewString()
	one := []gwmodels.MCPProxyEndpoint{{Handle: "default"}}
	two := []gwmodels.MCPProxyEndpoint{{Handle: "main"}, {Handle: "backup"}}
	assert.True(t, deletesWithItsServer(&gwmodels.MCPProxy{MCPServerID: &serverID, Endpoints: one}))
	assert.False(t, deletesWithItsServer(&gwmodels.MCPProxy{MCPServerID: &serverID, Endpoints: two}))
	assert.False(t, deletesWithItsServer(&gwmodels.MCPProxy{Endpoints: one}), "a URL proxy")
	assert.False(t, deletesWithItsServer(&gwmodels.MCPProxy{
		MCPServerID: &serverID, Endpoints: one,
		Configuration: gwmodels.MCPProxyConfig{Source: &gwmodels.MCPProxySource{ComponentName: "agent"}},
	}))
}

// applyMCPProxySource puts the source on the proxy row: a server's proxy names the server, a URL proxy takes what
// its URL offers when it was fetched now, and keeps what it last fetched when its URL and credential did not change.
func TestApplyMCPProxySource(t *testing.T) {
	previous := &gwmodels.MCPProxyConfig{
		SpecVersions: []string{"2025-06-18"},
		Tools:        json.RawMessage(`[{"name":"old"}]`),
		Prompts:      json.RawMessage(`[{"name":"p"}]`),
		Resources:    json.RawMessage(`[{"uri":"r"}]`),
	}
	upstream := &gwmodels.UpstreamEndpoint{URL: "https://mcp.example.com/mcp"}

	t.Run("fetched now", func(t *testing.T) {
		proxy := &gwmodels.MCPProxy{}
		applyMCPProxySource(proxy, mcpProxySource{upstream: upstream, info: &mcpprobev1.Offers{
			SpecVersions: []string{"2026-07-28"}, Tools: json.RawMessage(`[{"name":"new"}]`),
		}}, previous)
		assert.Nil(t, proxy.MCPServerID)
		assert.Equal(t, []string{"2026-07-28"}, proxy.Configuration.SpecVersions)
		assert.JSONEq(t, `[{"name":"new"}]`, string(proxy.Configuration.Tools))
		assert.Empty(t, proxy.Configuration.Prompts, "what the URL offers now replaces all of it")
	})

	t.Run("kept from the last fetch", func(t *testing.T) {
		proxy := &gwmodels.MCPProxy{}
		applyMCPProxySource(proxy, mcpProxySource{upstream: upstream}, previous)
		assert.Equal(t, previous.SpecVersions, proxy.Configuration.SpecVersions)
		assert.JSONEq(t, string(previous.Tools), string(proxy.Configuration.Tools))
		assert.JSONEq(t, string(previous.Prompts), string(proxy.Configuration.Prompts))
		assert.JSONEq(t, string(previous.Resources), string(proxy.Configuration.Resources))
	})

	t.Run("a server's proxy", func(t *testing.T) {
		proxy := &gwmodels.MCPProxy{}
		applyMCPProxySource(proxy, mcpProxySource{server: &modkit.MCPServer{ID: "srv-1", Handle: "weather"}}, previous)
		require.NotNil(t, proxy.MCPServerID)
		assert.Equal(t, "srv-1", *proxy.MCPServerID)
		assert.Empty(t, proxy.Configuration.Tools, "a server's proxy takes its tools from the server")
	})
}

// sameProject compares a request's project-id annotation with the proxy's project; none on both is the organization.
func TestSameProject(t *testing.T) {
	shop, billing, blank := "shop", "billing", "  "
	for _, c := range []struct {
		name              string
		requested, stored *string
		want              bool
	}{
		{"both the organization", nil, nil, true},
		{"a blank annotation is the organization", &blank, nil, true},
		{"the same project", &shop, &shop, true},
		{"another project", &shop, &billing, false},
		{"a project for an organization proxy", &shop, nil, false},
		{"the organization for a project proxy", nil, &shop, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, sameProject(c.requested, c.stored))
		})
	}
}

// currentMCPEndpointEnvironments names the environments the proxy's one endpoint is bound to, so an update that
// leaves the gateways out keeps them.
func TestCurrentMCPEndpointEnvironments(t *testing.T) {
	assert.Nil(t, currentMCPEndpointEnvironments(&gwmodels.MCPProxy{}), "a proxy with no endpoint has none")

	dev, prod := uuid.New(), uuid.New()
	proxy := &gwmodels.MCPProxy{Endpoints: []gwmodels.MCPProxyEndpoint{{
		Environments: []gwmodels.MCPProxyEndpointEnvironment{{EnvironmentUUID: dev}, {EnvironmentUUID: prod}},
	}}}
	got := currentMCPEndpointEnvironments(proxy)
	require.Len(t, got, 2)
	assert.Equal(t, dev.String(), got[0].EnvironmentUUID)
	assert.Equal(t, prod.String(), got[1].EnvironmentUUID)
	assert.Nil(t, got[0].GatewayID, "no gateway is named: each binding keeps the one it is placed on")
}

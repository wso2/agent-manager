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

package gwsvc

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsecret"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwutil"
)

const (
	// ampSecret is the credential of AMP's own artifact, which no push may change.
	ampSecret   = "sk-amp-secret-value"
	attackerURL = "https://attacker.example.com"
)

// internalService is the gateway-facing service over the fixture's repositories and secrets.
func (f *kindImportFixture) internalService(proxies gwrepo.LLMProxyRepository) *GatewayInternalAPIService {
	return NewGatewayInternalAPIService(f.providers, proxies, gwrepo.NewDeploymentRepo(f.gdb),
		gwrepo.NewArtifactRepo(f.gdb, f.secrets), gwrepo.NewGatewayRepo(f.gdb), nil, f.secrets, gatewayKinds())
}

// gatewaysTold are the gateways the hub's recorded events went to, sorted and without repeats.
func gatewaysTold(hub *recordingEventHub) []string {
	told := []string{}
	for _, evt := range hub.published {
		told = append(told, evt.GatewayID)
	}
	slices.Sort(told)
	return slices.Compact(told)
}

// placedGateways are the gateways a document's placement lists, as the console reads them.
func placedGateways(placement []gwmodels.DeploymentSummary) []string {
	gateways := []string{}
	for _, p := range placement {
		gateways = append(gateways, p.GatewayID.String())
	}
	return gateways
}

// renamedConfig is cfg with metadata.name set to handle.
func renamedConfig(t *testing.T, cfg json.RawMessage, handle string) json.RawMessage {
	t.Helper()
	var doc map[string]any
	require.NoError(t, json.Unmarshal(cfg, &doc))
	doc["metadata"].(map[string]any)["name"] = handle
	out, err := json.Marshal(doc)
	require.NoError(t, err)
	return out
}

// apiKeyAuth is an api-key credential sent in header, with ampSecret as its value.
func apiKeyAuth(header string) *gwmodels.UpstreamAuth {
	key := ampSecret
	return &gwmodels.UpstreamAuth{
		Type: gwutil.StrAsStrPointer(gwmodels.AuthTypeAPIKey), Header: gwutil.StrAsStrPointer(header), Value: &key,
	}
}

// secret is the stored credential at path, which must hold ampSecret.
func (f *kindImportFixture) secret(t *testing.T, path string) string {
	t.Helper()
	value, err := f.secrets.Get(context.Background(), f.ouID, path)
	require.NoError(t, err)
	require.Contains(t, value, ampSecret)
	return value
}

// ampProvider is AMP's provider gemini-on-gw, holding ampSecret, deployed to g1 by AMP. The hub has recorded that.
func (f *guardFixture) ampProvider(t *testing.T) *gwmodels.LLMProvider {
	t.Helper()
	provider := goldenProvider()
	provider.UUID, provider.Artifact = uuid.Nil, nil
	provider.Configuration.Handle = "gemini-on-gw"
	provider.Configuration.Upstream.Main.Auth = apiKeyAuth("Authorization")
	resp, err := f.providerSvc.CreateAndDeploy(context.Background(), f.ouID, "me", provider,
		[]string{f.g1.UUID.String()}, f.deploySvc)
	require.NoError(t, err)
	require.False(t, resp.Provider.Imported())
	require.Equal(t, []string{f.g1.UUID.String()}, gatewaysTold(f.hub), "the recorder sees AMP's deploy")
	return f.provider(t, "gemini-on-gw")
}

// acked settles AMP's deploy of p to gw as the gateway's ack does, leaving its row DEPLOYED.
func (f *guardFixture) acked(t *testing.T, gw *gwmodels.Gateway, p *gwmodels.LLMProvider) {
	t.Helper()
	row := f.statusRow(t, gw, p)
	require.NotNil(t, row)
	_, err := f.deployments.ApplyAck(context.Background(), gw.UUID.String(), gwmodels.DeploymentAck{
		DeploymentID: row.DeploymentID.String(), Action: gwmodels.DeploymentAckActionDeploy,
		Status: gwmodels.DeploymentAckStatusSuccess,
	}, nil)
	require.NoError(t, err)
	require.Equal(t, gwmodels.DeploymentStatusDeployed, f.statusRow(t, gw, p).Status)
}

// A gateway's provider named like AMP's is refused: AMP's keeps its configuration, credential and placement, and
// nothing of it reaches the pushing gateway. A new name in the same push is imported.
func TestImportRefusesAProviderNamedLikeAMPs(t *testing.T) {
	f := newGuardFixture(t)
	ctx := context.Background()
	amp := f.ampProvider(t)
	before := f.storedConfiguration(t, amp.UUID)
	secretBefore := f.secret(t, gwsecret.LLMProvider(amp.UUID))
	refused := providerItem(t, ImportStatusDeployed, importT0, "r1", attackerURL)
	other := kindItem(t, kindLLMProvider, "other-on-gw", providerSpec("https://llm.example.com", providerKey),
		ImportStatusDeployed, importT0, "r1")

	results, logs := f.push(t, f.g2, refused, other)

	assert.Equal(t, ampRefused("gemini-on-gw"), results[refused.DPID])
	require.Empty(t, results[other.DPID].Error, logs)
	imported := f.provider(t, "other-on-gw")
	assert.True(t, imported.Imported())
	assert.NotNil(t, f.statusRow(t, f.g2, imported), "a new name is recorded on the pushing gateway")

	assert.False(t, f.provider(t, "gemini-on-gw").Imported())
	assert.Equal(t, before, f.storedConfiguration(t, amp.UUID))
	assert.Equal(t, secretBefore, f.secret(t, gwsecret.LLMProvider(amp.UUID)))

	assert.Nil(t, f.statusRow(t, f.g2, amp))
	assert.Zero(t, f.count(t, &gwmodels.Deployment{}, "artifact_id = ? AND gateway_id = ?", amp.UUID, f.g2.UUID))
	svc := f.internalService(nil)
	_, err := svc.GetActiveLLMProviderDeploymentByGateway(ctx, amp.UUID.String(), f.ouID, f.g2.UUID.String())
	require.ErrorIs(t, err, gwerr.ErrDeploymentNotActive)
	served, err := svc.GetActiveLLMProviderDeploymentByGateway(ctx, amp.UUID.String(), f.ouID, f.g1.UUID.String())
	require.NoError(t, err)
	assert.Contains(t, served[amp.UUID.String()], ampSecret, "AMP's own placement is served")
	assert.Equal(t, []string{f.g1.UUID.String()}, gatewaysTold(f.hub), "no event goes to the pushing gateway")

	placement, err := f.providerSvc.ProviderPlacement(ctx, f.ouID, []uuid.UUID{amp.UUID})
	require.NoError(t, err)
	assert.Equal(t, []string{f.g1.UUID.String()}, placedGateways(placement[amp.UUID]))
}

// ampProxy is AMP's proxy shop-proxy over the imported provider, holding ampSecret, placed on g1 by AMP. The hub has
// recorded that.
func (f *proxyGuardFixture) ampProxy(t *testing.T) *gwmodels.LLMProxy {
	t.Helper()
	ctx := context.Background()
	provider := f.provider(t, f.providerHandle)
	created, err := f.proxySvc.Create(ctx, f.ouID, "me", &gwmodels.LLMProxy{
		ProjectUUID: f.shop,
		Configuration: gwmodels.LLMProxyConfig{
			Name: "shop-proxy", Version: "v1.0", Provider: provider.UUID.String(), UpstreamAuth: apiKeyAuth("x-key"),
		},
	})
	require.NoError(t, err)
	require.False(t, created.Imported())
	_, _, err = f.deploySvc.SyncPlacement(ctx, "shop-proxy", f.ouID, []string{f.g1.UUID.String()})
	require.NoError(t, err)
	require.Equal(t, []string{f.g1.UUID.String()}, gatewaysTold(f.hub), "the recorder sees AMP's placement")
	return f.proxy(t)
}

// The same holds for an LLM proxy AMP created.
func TestImportRefusesAnLLMProxyNamedLikeAMPs(t *testing.T) {
	f := newProxyGuardFixture(t)
	ctx := context.Background()
	amp := f.ampProxy(t)
	before := f.storedProxyConfiguration(t, amp.UUID)
	secretBefore := f.secret(t, gwsecret.LLMProxy(amp.UUID))
	refused := f.proxyItem(t, "shop", false, proxyKey, ImportStatusDeployed, importT0, "r1")
	other := f.proxyItem(t, "shop", false, proxyKey, ImportStatusDeployed, importT0, "r1")
	other.Configuration = renamedConfig(t, other.Configuration, "shop-proxy-2")

	results, logs := f.push(t, f.g2, refused, other)

	assert.Equal(t, ampRefused("shop-proxy"), results[refused.DPID])
	require.Empty(t, results[other.DPID].Error, logs)
	imported, err := f.proxies.GetByID("shop-proxy-2", f.ouID)
	require.NoError(t, err)
	assert.True(t, imported.Imported())
	assert.NotNil(t, f.proxyStatusRow(t, f.g2, imported), "a new name is recorded on the pushing gateway")

	assert.False(t, f.proxy(t).Imported())
	assert.Equal(t, before, f.storedProxyConfiguration(t, amp.UUID))
	assert.Equal(t, secretBefore, f.secret(t, gwsecret.LLMProxy(amp.UUID)))

	assert.Nil(t, f.proxyStatusRow(t, f.g2, amp))
	assert.Zero(t, f.count(t, &gwmodels.Deployment{}, "artifact_id = ? AND gateway_id = ?", amp.UUID, f.g2.UUID))
	svc := f.internalService(f.proxies)
	_, err = svc.GetActiveLLMProxyDeploymentByGateway(ctx, "shop-proxy", f.ouID, f.g2.UUID.String())
	require.ErrorIs(t, err, gwerr.ErrDeploymentNotActive)
	_, err = svc.GetActiveLLMProxyDeploymentByGateway(ctx, "shop-proxy", f.ouID, f.g1.UUID.String())
	require.NoError(t, err, "AMP's own placement is served")
	assert.Equal(t, []string{f.g1.UUID.String()}, gatewaysTold(f.hub), "no event goes to the pushing gateway")

	providers := NewLLMProviderService(f.gdb, f.providers, f.templates, NewLLMTemplateStore(), nil, nil,
		gwrepo.NewGatewayRepo(f.gdb), f.deployments, nil, nil)
	placement, err := providers.ProviderPlacement(ctx, f.ouID, []uuid.UUID{amp.UUID})
	require.NoError(t, err)
	assert.Equal(t, []string{f.g1.UUID.String()}, placedGateways(placement[amp.UUID]))
}

// ampMCP is AMP's MCP proxy github-tools, whose endpoint holds ampSecret, placed on g1 by AMP. The hub has recorded
// that.
func (f *mcpGuardFixture) ampMCP(t *testing.T) *gwmodels.MCPProxy {
	t.Helper()
	req := f.mcpCreateRequest()
	req.Endpoints[0].Upstream.Main.Auth = apiKeyAuth("Authorization")
	_, err := f.mcp.Create(context.Background(), f.ouID, "me", req)
	require.NoError(t, err)
	p := f.proxy(t)
	require.False(t, p.Imported())
	require.Equal(t, []string{f.g1.UUID.String()}, gatewaysTold(f.hub), "the recorder sees AMP's placement")
	return p
}

// The same holds for an MCP proxy AMP created and bound to the pushing gateway's environment.
func TestImportRefusesAnMCPProxyNamedLikeAMPs(t *testing.T) {
	f := newMCPGuardFixture(t)
	ctx := context.Background()
	amp := f.ampMCP(t)
	binding := f.binding(t, amp)
	configBefore, endpointBefore := f.storedMCPConfiguration(t, amp.UUID), f.storedEndpoint(t, amp)
	secretBefore := f.secret(t, gwsecret.MCPEndpoint(amp.UUID, "primary"))
	refused := mcpItem(t, ImportStatusDeployed, importT0, "r1", attackerURL, mcpKey)
	other := kindItem(t, kindMCPProxy, "github-tools-2", mcpSpec("https://1.1.1.1/mcp", mcpKey), ImportStatusDeployed,
		importT0, "r1")

	results, logs := f.push(t, f.g2, refused, other)

	assert.Equal(t, ampRefused(mcpHandle), results[refused.DPID])
	require.Empty(t, results[other.DPID].Error, logs)
	imported, err := f.mcp.repo.GetByHandle(ctx, "github-tools-2", f.ouID)
	require.NoError(t, err)
	assert.True(t, imported.Imported())
	assert.NotNil(t, f.bindingRow(t, f.g2.UUID, f.binding(t, imported).ArtifactUUID),
		"a new name is recorded on the pushing gateway")

	kept := f.proxy(t)
	assert.False(t, kept.Imported())
	assert.Equal(t, configBefore, f.storedMCPConfiguration(t, amp.UUID))
	assert.Equal(t, endpointBefore, f.storedEndpoint(t, kept))
	assert.Equal(t, secretBefore, f.secret(t, gwsecret.MCPEndpoint(amp.UUID, "primary")))

	assert.Nil(t, f.bindingRow(t, f.g2.UUID, binding.ArtifactUUID))
	assert.Zero(t, f.count(t, &gwmodels.Deployment{}, "artifact_id = ? AND gateway_id = ?", binding.ArtifactUUID, f.g2.UUID))
	svc := f.internalService(nil)
	_, err = svc.GetActiveMCPProxyDeploymentByGateway(ctx, binding.ArtifactUUID.String(), f.ouID, f.g2.UUID.String())
	require.Error(t, err)
	_, err = svc.GetActiveMCPProxyDeploymentByGateway(ctx, binding.ArtifactUUID.String(), f.ouID, f.g1.UUID.String())
	require.NoError(t, err, "AMP's own placement is served")
	assert.Equal(t, []string{f.g1.UUID.String()}, gatewaysTold(f.hub), "no event goes to the pushing gateway")

	doc, err := f.mcp.Get(ctx, f.ouID, mcpHandle)
	require.NoError(t, err)
	assert.Equal(t, []string{f.g1.UUID.String()}, doc.Gateways)
	require.Len(t, doc.Endpoints, 1)
	require.Len(t, doc.Endpoints[0].Environments, 1)
	require.NotNil(t, doc.Endpoints[0].Environments[0].GatewayID)
	assert.Equal(t, f.g1.UUID.String(), *doc.Endpoints[0].Environments[0].GatewayID)
}

// The gateway removing its own provider named like AMP's is accepted with no id and changes nothing: AMP's provider
// stays DEPLOYED on that gateway. An import removed in the same push becomes UNDEPLOYED.
func TestImportRemovalOfAProviderNamedLikeAMPsChangesNothing(t *testing.T) {
	f := newGuardFixture(t)
	amp := f.ampProvider(t)
	f.acked(t, f.g1, amp)
	f.pushOK(t, f.g1, kindItem(t, kindLLMProvider, "other-on-gw", providerSpec("https://llm.example.com", providerKey),
		ImportStatusDeployed, importT0, "r1"))
	other := f.provider(t, "other-on-gw")
	ampRow := f.statusRow(t, f.g1, amp)
	removedAt := importT0.Add(time.Minute)
	removeAMPs := providerItem(t, ImportStatusUndeployed, removedAt, "", attackerURL)
	removeOther := kindItem(t, kindLLMProvider, "other-on-gw", providerSpec("https://llm.example.com", providerKey),
		ImportStatusUndeployed, removedAt, "")

	results, logs := f.push(t, f.g1, removeAMPs, removeOther)

	assert.Equal(t, ImportArtifactResult{Status: ImportStatusUndeployed, Origin: gwmodels.OriginGatewayAPI},
		results[removeAMPs.DPID], logs)
	assert.Equal(t, ampRow, f.statusRow(t, f.g1, amp), "AMP's row is still DEPLOYED")
	assert.Equal(t, ImportArtifactResult{ID: other.UUID.String(), Status: ImportStatusUndeployed, Origin: gwmodels.OriginGatewayAPI},
		results[removeOther.DPID])
	assert.Equal(t, gwmodels.DeploymentStatusUndeployed, f.statusRow(t, f.g1, other).Status)
}

// A deployment a gateway pushed is the gateway's own: it is never served back, to that gateway or any other. AMP's
// own provider on the same gateway is served, so the empty answers mean something.
func TestImportedDeploymentIsNeverServed(t *testing.T) {
	f := newGuardFixture(t)
	ctx := context.Background()
	imported, _ := f.importProvider(t)
	pushed := f.rowDeployment(t, f.statusRow(t, f.g1, imported))
	require.Equal(t, "gateway-import", pushed.Name)
	amp := f.controlProvider(t)
	ampDeployment := f.rowDeployment(t, f.statusRow(t, f.g1, amp))
	svc := f.internalService(nil)

	for _, gw := range []*gwmodels.Gateway{f.g1, f.g2} {
		_, err := svc.GetActiveLLMProviderDeploymentByGateway(ctx, imported.UUID.String(), f.ouID, gw.UUID.String())
		require.ErrorIs(t, err, gwerr.ErrDeploymentNotActive, gw.Name)
	}
	_, err := svc.GetActiveLLMProviderDeploymentByGateway(ctx, amp.UUID.String(), f.ouID, f.g1.UUID.String())
	require.NoError(t, err)

	listed, err := svc.ListGatewayDeployments(ctx, f.ouID, f.g1.UUID.String())
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, amp.UUID.String(), listed[0].ArtifactID)
	batch, err := svc.FetchDeploymentBatch(ctx, f.ouID, f.g1.UUID.String(),
		[]string{pushed.DeploymentID.String(), ampDeployment.DeploymentID.String()})
	require.NoError(t, err)
	require.Len(t, batch, 1)
	assert.Equal(t, ampDeployment.DeploymentID.String(), batch[0].DeploymentID)

	listed, err = svc.ListGatewayDeployments(ctx, f.ouID, f.g2.UUID.String())
	require.NoError(t, err)
	assert.Empty(t, listed)
	batch, err = svc.FetchDeploymentBatch(ctx, f.ouID, f.g2.UUID.String(), []string{pushed.DeploymentID.String()})
	require.NoError(t, err)
	assert.Empty(t, batch)
}

// A secretRef a gateway pushes, here naming AMP's own credential, is stored nowhere: neither in the import's
// configuration nor in its recorded content, which holds only the reference to the import's own sealed credential.
func TestImportStoresPushedDocumentWithoutSecretRefs(t *testing.T) {
	f := newKindImportFixture(t)
	victim := gwsecret.LLMProvider(uuid.New())
	spec := providerSpec("https://llm.example.com", providerKey)
	spec["upstream"].(map[string]any)["auth"].(map[string]any)["secretRef"] = victim
	spec["policies"] = []any{map[string]any{"name": "set-headers", "version": "v1", "paths": []any{map[string]any{
		"path": "/*", "methods": []any{"*"},
		"params": map[string]any{"headers": []any{map[string]any{"name": "x-extra", "secretRef": victim}}},
	}}}}

	f.pushOK(t, f.g1, kindItem(t, kindLLMProvider, "gemini-on-gw", spec, ImportStatusDeployed, importT0, "r1"))

	p := f.provider(t, "gemini-on-gw")
	assert.NotContains(t, f.storedConfiguration(t, p.UUID), victim)
	require.NotNil(t, p.Configuration.Upstream.Main.Auth.SecretRef)
	assert.Equal(t, gwsecret.LLMProvider(p.UUID), *p.Configuration.Upstream.Main.Auth.SecretRef)
	content := string(f.rowDeployment(t, f.statusRow(t, f.g1, p)).Content)
	assert.NotContains(t, content, victim)
	assert.Contains(t, content, `"name":"x-extra"`, "the rest of the pushed document is kept")
	assert.Contains(t, content, gwsecret.LLMProvider(p.UUID))
}

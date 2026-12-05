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
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/reconcile"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// goldenProxy is an agent's proxy in front of goldenProvider, with every part of the proxy render: api-key
// security, upstream auth, resilience and a user policy.
func goldenProxy() *gwmodels.LLMProxy {
	enabled := true
	ctxPath, vhost, timeout := "/agent-proxy", "proxy.example.com", "10s"
	authType, authHeader, ref := "api-key", "X-Upstream-Key", "llm-proxies/7a2d3b63-1e8f-4d2b-8b4f-1f6c7a8b9cad/upstream-auth"
	return &gwmodels.LLMProxy{
		UUID:   uuid.MustParse("7a2d3b63-1e8f-4d2b-8b4f-1f6c7a8b9cad"),
		Handle: "acme-agent-proxy",
		Configuration: gwmodels.LLMProxyConfig{
			Name: "Acme Agent Proxy", Version: "v1.0", Context: &ctxPath, Vhost: &vhost,
			Provider:     goldenProvider().UUID.String(),
			UpstreamAuth: &gwmodels.UpstreamAuth{Type: &authType, Header: &authHeader, SecretRef: &ref},
			Resilience:   &gwmodels.Resilience{Timeout: &timeout},
			Security: &gwmodels.SecurityConfig{
				Enabled: &enabled,
				APIKey:  &gwmodels.APIKeySecurity{Enabled: &enabled, Key: "X-Agent-Key", In: "Header"},
			},
			Policies: []gwmodels.LLMPolicy{{Name: "content-length-guardrail", Version: "v0.3.1", Paths: []gwmodels.LLMPolicyPath{
				{Path: "/*", Methods: []string{"*"}, Params: map[string]any{"maxRequestBytes": 4096}},
			}}},
		},
	}
}

func goldenProxyKind(proxy *gwmodels.LLMProxy) *LLMProxyKind {
	return &LLMProxyKind{
		load: func(context.Context, gwmodels.ArtifactRef) (*gwmodels.LLMProxy, *gwmodels.LLMProvider, error) {
			return proxy, goldenProvider(), nil
		},
		vhostOf: func(*gorm.DB, gwmodels.ArtifactRef) string { return proxyVhost(proxy) },
	}
}

func TestLLMProxyKindRendersTodaysYAML(t *testing.T) {
	proxy := goldenProxy()
	ref := gwmodels.ArtifactRef{OUID: "ou-1", ArtifactUUID: proxy.UUID, Kind: gwmodels.KindLLMProxy, Handle: proxy.Handle}

	rendered, err := goldenProxyKind(proxy).Render(context.Background(), ref)

	require.NoError(t, err)
	assert.Equal(t, readGolden(t, "llm_proxy.yaml"), string(rendered.Content))
	assert.Regexp(t, `^acme-agent-proxy-[0-9a-f]{8}$`, rendered.Name)
}

// An invalid security config is a validation error the save returns as a 4xx, and retrying never fixes it.
func TestLLMProxyKindRejectsAnInvalidSecurityConfig(t *testing.T) {
	proxy := goldenProxy()
	proxy.Configuration.Security.APIKey.Key = ""

	_, err := goldenProxyKind(proxy).Render(context.Background(), gwmodels.ArtifactRef{Handle: proxy.Handle})

	assert.ErrorIs(t, err, httpx.ErrInvalidInput)
	assert.True(t, reconcile.IsPermanent(err))
}

// Only a proxy serving one agent's configuration carries its project, agent and environment IDs, as metadata
// annotations; the rest of its YAML is unchanged. A shared proxy and a provider carry none.
func TestLLMProxyKindAnnotatesOnlyAnAgentsProxy(t *testing.T) {
	proxy := goldenProxy()
	ref := gwmodels.ArtifactRef{OUID: "ou-1", ArtifactUUID: proxy.UUID, Kind: gwmodels.KindLLMProxy, Handle: proxy.Handle}
	agent := proxyAgent{project: uuid.New(), agent: uuid.New(), environment: uuid.New()}
	kindServing := func(t *testing.T, served proxyAgent) *LLMProxyKind {
		kind := goldenProxyKind(proxy)
		kind.agentOf = func(_ context.Context, ouID string, p *gwmodels.LLMProxy) (proxyAgent, error) {
			assert.Equal(t, "ou-1", ouID)
			assert.Equal(t, proxy.UUID, p.UUID)
			return served, nil
		}
		return kind
	}

	t.Run("an agent's proxy", func(t *testing.T) {
		rendered, err := kindServing(t, agent).Render(context.Background(), ref)

		require.NoError(t, err)
		annotated := "    name: acme-agent-proxy\n    annotations:\n" +
			"        agent-manager/agent-uid: " + agent.agent.String() + "\n" +
			"        agent-manager/environment-uid: " + agent.environment.String() + "\n" +
			"        agent-manager/project-uid: " + agent.project.String() + "\n"
		assert.Equal(t, strings.Replace(readGolden(t, "llm_proxy.yaml"), "    name: acme-agent-proxy\n", annotated, 1),
			string(rendered.Content))
	})
	t.Run("a shared proxy", func(t *testing.T) {
		rendered, err := kindServing(t, proxyAgent{}).Render(context.Background(), ref)

		require.NoError(t, err)
		assert.Equal(t, readGolden(t, "llm_proxy.yaml"), string(rendered.Content))
	})
	t.Run("an agent's proxy with no project", func(t *testing.T) {
		rendered, err := kindServing(t, proxyAgent{agent: agent.agent, environment: agent.environment}).Render(context.Background(), ref)

		require.NoError(t, err)
		assert.Equal(t, readGolden(t, "llm_proxy.yaml"), string(rendered.Content))
	})
	t.Run("a provider", func(t *testing.T) {
		provider := goldenProvider()
		rendered, err := providerKindOf(provider).Render(context.Background(),
			gwmodels.ArtifactRef{OUID: "ou-1", ArtifactUUID: provider.UUID, Kind: gwmodels.KindLLMProvider, Handle: "acme-openai"})

		require.NoError(t, err)
		var doc struct {
			Metadata map[string]any `yaml:"metadata"`
		}
		require.NoError(t, yaml.Unmarshal(rendered.Content, &doc))
		assert.Equal(t, map[string]any{"name": "acme-openai"}, doc.Metadata)
	})
}

// A failed agent lookup fails the render, to be retried, rather than deploying the proxy without its annotations.
func TestLLMProxyKindRenderFailsWhenTheAgentLookupFails(t *testing.T) {
	proxy := goldenProxy()
	kind := goldenProxyKind(proxy)
	lookupErr := errors.New("database is down")
	kind.agentOf = func(context.Context, string, *gwmodels.LLMProxy) (proxyAgent, error) { return proxyAgent{}, lookupErr }

	_, err := kind.Render(context.Background(), gwmodels.ArtifactRef{OUID: "ou-1", Handle: proxy.Handle})

	require.ErrorIs(t, err, lookupErr)
	assert.False(t, reconcile.IsPermanent(err))
}

func TestLLMProxyKindEvents(t *testing.T) {
	proxy := goldenProxy()
	kind := goldenProxyKind(proxy)
	ref := gwmodels.ArtifactRef{OUID: "ou-1", ArtifactUUID: proxy.UUID, Kind: gwmodels.KindLLMProxy, Handle: proxy.Handle}
	p := gwmodels.Placement{ArtifactRef: ref, GatewayUUID: uuid.New()}
	at := gwmodels.NewPerformedAt(time.Now())

	assert.Equal(t, proxy.Handle, kind.GatewayArtifactID(ref), "gateways store proxies under their handle")

	deploy := kind.DeployEvent(reconcile.EventRef{Placement: p, DeploymentID: "d-1", PerformedAt: at})
	assert.Equal(t, "llmproxy.deployed", string(deploy.EventType))
	assert.Equal(t, "CREATE", deploy.Action)
	assert.Equal(t, proxy.Handle, deploy.EntityID)
	assert.Equal(t, map[string]any{
		"proxyId": proxy.Handle, "deploymentId": "d-1", "performedAt": at.Format(time.RFC3339Nano),
		"vhost": "proxy.example.com", "environment": "production", "gatewayId": p.GatewayUUID.String(),
		"organizationId": "ou-1", "status": "DEPLOYED",
	}, eventPayload(t, deploy.EventData))

	undeploy := kind.UndeployEvent(reconcile.EventRef{Placement: p, PerformedAt: at})
	assert.Equal(t, "llmproxy.undeployed", string(undeploy.EventType))
	assert.Equal(t, "DELETE", undeploy.Action)
	assert.Equal(t, map[string]any{
		"proxyId": proxy.Handle, "deploymentId": "", "performedAt": at.Format(time.RFC3339Nano),
		"vhost": "proxy.example.com", "environment": "production", "gatewayId": p.GatewayUUID.String(),
		"organizationId": "ou-1",
	}, eventPayload(t, undeploy.EventData))

	deleted := kind.DeleteEvent(ref)
	assert.Equal(t, "llmproxy.deleted", string(deleted.EventType))
	assert.Equal(t, map[string]any{"proxyId": proxy.Handle}, eventPayload(t, deleted.EventData))
}

// A provider placed on a self-hosted and a managed gateway in the environment: the self-hosted UUID sorts first
// (PlacedGateways is in UUID order), yet the agent's proxy must land on the managed one.
func TestLLMProxyTargets_PrefersManagedProviderAnchor(t *testing.T) {
	env := uuid.New()
	selfHosted := &gwmodels.Gateway{
		UUID: uuid.MustParse("00000000-0000-0000-0000-000000000001"), GatewayFunctionalityType: gwmodels.GatewayRoleBoth,
		Hosting: gwmodels.GatewayHostingSelfHosted, IsActive: true,
	}
	managed := &gwmodels.Gateway{UUID: uuid.MustParse("ffffffff-0000-0000-0000-000000000002"), GatewayFunctionalityType: gwmodels.GatewayRoleBoth, IsActive: true}
	proxy := goldenProxy()
	kind := goldenProxyKind(proxy)
	kind.gatewayRepo = gatewayFixtureRepo(t, env.String(), []*gwmodels.Gateway{selfHosted, managed})
	kind.deploymentRepo = &gwrepomocks.DeploymentRepositoryMock{
		PlacedGatewaysFunc: func(_ context.Context, _ string, artifact uuid.UUID) ([]string, error) {
			if artifact == proxy.UUID {
				return nil, nil
			}
			return []string{selfHosted.UUID.String(), managed.UUID.String()}, nil
		},
	}

	got, ok, err := kind.Targets(context.Background(), reconcile.Record{
		ArtifactRef: gwmodels.ArtifactRef{OUID: "ou-1", ArtifactUUID: proxy.UUID, Handle: proxy.Handle}, EnvironmentUUID: env,
	})

	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, managed.UUID, got)
}

// A provider placed only on a self-hosted gateway never anchors an agent's proxy, which runs in OpenChoreo:
// the proxy goes to the environment's managed gateway, or is not targeted when there is none.
func TestLLMProxyTargets_IgnoresSelfHostedOnlyProviderAnchor(t *testing.T) {
	env := uuid.New()
	selfHosted := &gwmodels.Gateway{
		UUID: uuid.MustParse("00000000-0000-0000-0000-000000000001"), GatewayFunctionalityType: gwmodels.GatewayRoleBoth,
		Hosting: gwmodels.GatewayHostingSelfHosted, IsActive: true,
	}
	managed := &gwmodels.Gateway{UUID: uuid.MustParse("ffffffff-0000-0000-0000-000000000002"), GatewayFunctionalityType: gwmodels.GatewayRoleBoth, IsActive: true}
	proxy := goldenProxy()
	placedOnSelfHostedOnly := &gwrepomocks.DeploymentRepositoryMock{
		PlacedGatewaysFunc: func(_ context.Context, _ string, artifact uuid.UUID) ([]string, error) {
			if artifact == proxy.UUID {
				return nil, nil
			}
			return []string{selfHosted.UUID.String()}, nil
		},
	}
	record := reconcile.Record{
		ArtifactRef: gwmodels.ArtifactRef{OUID: "ou-1", ArtifactUUID: proxy.UUID, Handle: proxy.Handle}, EnvironmentUUID: env,
	}

	t.Run("environment has a managed gateway", func(t *testing.T) {
		kind := goldenProxyKind(proxy)
		kind.gatewayRepo = gatewayFixtureRepo(t, env.String(), []*gwmodels.Gateway{selfHosted, managed})
		kind.deploymentRepo = placedOnSelfHostedOnly

		got, ok, err := kind.Targets(context.Background(), record)

		require.NoError(t, err)
		require.True(t, ok)
		assert.Equal(t, managed.UUID, got)
	})

	t.Run("environment has only the self-hosted gateway", func(t *testing.T) {
		kind := goldenProxyKind(proxy)
		kind.gatewayRepo = gatewayFixtureRepo(t, env.String(), []*gwmodels.Gateway{selfHosted})
		kind.deploymentRepo = placedOnSelfHostedOnly

		_, ok, err := kind.Targets(context.Background(), record)

		require.NoError(t, err)
		assert.False(t, ok)
	})
}

// An agent's or monitor's proxy anchored on a self-hosted gateway is refused rather than placed there or moved
// elsewhere.
func TestLLMProxyKindTargets_RefusesSelfHostedAnchor(t *testing.T) {
	env := uuid.New()
	selfHosted := &gwmodels.Gateway{
		UUID: uuid.New(), GatewayFunctionalityType: gwmodels.GatewayRoleEgress,
		Hosting: gwmodels.GatewayHostingSelfHosted, IsActive: true,
	}
	managed := &gwmodels.Gateway{UUID: uuid.New(), GatewayFunctionalityType: gwmodels.GatewayRoleEgress, IsActive: true}
	proxy := goldenProxy()
	kind := goldenProxyKind(proxy)
	kind.gatewayRepo = gatewayFixtureRepo(t, env.String(), []*gwmodels.Gateway{selfHosted, managed})
	kind.deploymentRepo = &gwrepomocks.DeploymentRepositoryMock{
		PlacedGatewaysFunc: func(_ context.Context, _ string, artifact uuid.UUID) ([]string, error) {
			if artifact == proxy.UUID {
				return []string{selfHosted.UUID.String()}, nil
			}
			return nil, nil
		},
	}

	_, ok, err := kind.Targets(context.Background(), reconcile.Record{
		ArtifactRef: gwmodels.ArtifactRef{OUID: "ou-1", ArtifactUUID: proxy.UUID, Handle: proxy.Handle}, EnvironmentUUID: env,
	})

	require.ErrorIs(t, err, errSelfHostedAnchor)
	assert.False(t, ok)
}

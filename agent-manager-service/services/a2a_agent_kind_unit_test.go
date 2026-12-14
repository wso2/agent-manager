// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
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

package services

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/clients/clientmocks"
	"github.com/wso2/agent-manager/agent-manager-service/clients/openchoreosvc/client"
	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/reconcile"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/repositories/repomocks"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// testdata/golden/a2a_agent_*.yaml were first produced by the a20829291 writer from this fixture (main's
// publication reconciler inputs, attemptPublish); they are hand-edited since: metadata.name is now agentGatewayName.

// goldenA2AConfig is an A2A agent's environment config with every part of the Agent render: API-key security,
// agent CORS and its own card CORS.
func goldenA2AConfig() *models.AgentConfig {
	cardCORS, cardCredentials := true, false
	return &models.AgentConfig{
		OUID: "ou-golden", ProjectName: "checkout", AgentName: "trip-planner", EnvironmentName: "dev",
		EnableApiKeySecurity: true,
		CORSEnabled:          true,
		CORSAllowOrigins:     []string{"https://client.example"},
		CORSAllowMethods:     []string{"GET", "POST", "OPTIONS"},
		CORSAllowHeaders:     []string{"Content-Type", "X-API-Key"},
		OAuthHeaderName:      "Authorization", OAuthAuthHeaderPrefix: "Bearer", OAuthForwardToken: true,
		CardCORSEnabled:          &cardCORS,
		CardCORSAllowOrigins:     []string{"*"},
		CardCORSAllowHeaders:     []string{"Content-Type"},
		CardCORSAllowCredentials: &cardCredentials,
	}
}

var goldenA2AEnvUUID = uuid.MustParse("11111111-2222-3333-4444-555555555555")

const (
	goldenA2APlatformURL = "http://trip-planner.dp-default:9099"
	goldenA2ACardURL     = "https://agent.example/team/.well-known/agent-card.json"
	goldenA2ACardBody    = `{"name":"Trip Planner","skills":[],"supportedInterfaces":[` +
		`{"protocolBinding":"JSONRPC","url":"https://agent.example/team/a2a/jsonrpc","protocolVersion":"1.0"},` +
		`{"protocolBinding":"HTTP+JSON","url":"https://agent.example/team/a2a/rest","protocolVersion":"1.0"}]}`
)

// goldenA2AProxy is the external agent's proxy, with an upstream credential.
func goldenA2AProxy() *models.A2AProxy {
	return &models.A2AProxy{
		OUID: "ou-golden", ProjectName: "checkout", AgentName: "trip-planner", EnvironmentName: "dev",
		EnvironmentUUID: goldenA2AEnvUUID, UpstreamAuthHeader: "X-Origin-Key",
		UpstreamAuthSecret: "VcsBaZXo9TyzcVjkEME432aIVqbceeyGcIdue/YLzutNtkkJoVTThPU=", // gitleaks:allow
	}
}

// goldenA2AKind renders the golden agent: as a platform agent through its exposure when proxy is nil, else as an
// external agent through proxy.
func goldenA2AKind(t *testing.T, proxy *models.A2AProxy, fetcher A2ACardFetcher) *A2AAgentKind {
	t.Helper()
	return goldenA2AKindAt(t, proxy, fetcher, goldenA2APlatformURL)
}

// goldenA2AKindAt is goldenA2AKind with the platform agent's release binding reporting serviceURL.
func goldenA2AKindAt(t *testing.T, proxy *models.A2AProxy, fetcher A2ACardFetcher, serviceURL string) *A2AAgentKind {
	t.Helper()
	return goldenA2AKindFrom(t, proxy, fetcher, a2aReleaseStub{serviceURL: serviceURL})
}

// a2aReleaseStub is what OpenChoreo reports for a hosted agent: its service URL, the release bound to the
// environment, that release's build (nil: no such build), and the agent's saved base path.
type a2aReleaseStub struct {
	serviceURL  string
	releaseName string
	build       *models.BuildDetailsResponse
	buildErr    error
	saved       string
}

func (r a2aReleaseStub) mock(oc *clientmocks.OpenChoreoClientMock) {
	oc.GetReleaseBindingServiceURLFunc = func(context.Context, string, string, string) (string, error) {
		return r.serviceURL, nil
	}
	oc.GetReleaseBindingRolloutFunc = func(context.Context, string, string, string) (client.ReleaseBindingRollout, error) {
		return client.ReleaseBindingRollout{ServiceURL: r.serviceURL, ReleaseName: r.releaseName}, nil
	}
	oc.GetBuildByNameFunc = func(context.Context, string, string) (*models.BuildDetailsResponse, error) {
		switch {
		case r.buildErr != nil:
			return nil, r.buildErr
		case r.build == nil:
			return nil, fmt.Errorf("%w: workflow run %q", utils.ErrNotFound, r.releaseName)
		}
		return r.build, nil
	}
	oc.GetComponentFunc = func(context.Context, string, string, string) (*models.AgentResponse, error) {
		return &models.AgentResponse{A2ABasePath: r.saved}, nil
	}
}

func goldenA2AKindFrom(t *testing.T, proxy *models.A2AProxy, fetcher A2ACardFetcher, release a2aReleaseStub) *A2AAgentKind {
	t.Helper()
	cfg := goldenA2AConfig()
	exposures := &repomocks.PlatformAgentExposureRepositoryMock{
		GetByArtifactFunc: func(_ context.Context, ouID string, artifactUUID uuid.UUID) (*models.PlatformAgentExposure, error) {
			if proxy != nil {
				return nil, repositories.ErrPlatformAgentExposureNotFound
			}
			return &models.PlatformAgentExposure{
				OUID: ouID, ProjectName: cfg.ProjectName, AgentName: cfg.AgentName, EnvironmentName: cfg.EnvironmentName,
				EnvironmentUUID: goldenA2AEnvUUID, ArtifactUUID: artifactUUID, Protocol: models.AgentExposureProtocolA2A,
			}, nil
		},
	}
	proxies := &repomocks.A2AProxyRepositoryMock{
		GetByArtifactFunc: func(context.Context, string, uuid.UUID) (*models.A2AProxy, error) { return proxy, nil },
		LockAgentEnvFunc:  func(context.Context, string, string, string, uuid.UUID) error { return nil },
		GetByEnvUUIDFunc: func(context.Context, string, string, string, uuid.UUID) (*models.A2AProxy, error) {
			return proxy, nil
		},
	}
	proxies.WithTxFunc = func(*gorm.DB) repositories.A2AProxyRepository { return proxies }
	cards := &repomocks.A2AAgentCardRepositoryMock{
		GetFunc: func(context.Context, string, string, string, string) (*models.A2AAgentCard, error) {
			return &models.A2AAgentCard{SourceURL: goldenA2ACardURL}, nil
		},
	}
	cards.WithTxFunc = func(*gorm.DB) repositories.A2AAgentCardRepository { return cards }
	configs := &repomocks.AgentConfigRepositoryMock{
		GetFunc: func(context.Context, string, string, string, string) (*models.AgentConfig, error) { return cfg, nil },
	}
	oc := &clientmocks.OpenChoreoClientMock{}
	release.mock(oc)
	return NewA2AAgentKind(sentinelTx, NewPlatformAgentExposures(exposures, nil, oc), proxies, cards, nil, configs, oc, fetcher, nil, nil,
		bytes.Repeat([]byte{7}, 32), testLogger())
}

func goldenA2AArtifact() models.ArtifactRef {
	return models.ArtifactRef{
		OUID: "ou-golden", ArtifactUUID: uuid.New(), Kind: models.KindAgent,
		Handle: agentEnvAPIArtifactHandle("checkout", "trip-planner", goldenA2AEnvUUID.String()),
	}
}

func TestA2AAgentKindRendersTodaysYAMLForAPlatformAgent(t *testing.T) {
	rendered, err := goldenA2AKind(t, nil, nil).Render(context.Background(), goldenA2AArtifact())

	require.NoError(t, err)
	assert.Equal(t, readGolden(t, "a2a_agent_platform.yaml"), string(rendered.Content))
	assert.Regexp(t, `^trip-planner-[0-9a-f]{8}$`, rendered.Name)
}

// Every A2A agent created without a base path has "/" on its endpoint, so its service URL ends in "/". That is
// not a base path: it renders exactly as before.
func TestA2AAgentKindRendersTodaysYAMLForALegacyRootEndpoint(t *testing.T) {
	rendered, err := goldenA2AKindAt(t, nil, nil, goldenA2APlatformURL+"/").
		Render(context.Background(), goldenA2AArtifact())

	require.NoError(t, err)
	assert.Equal(t, readGolden(t, "a2a_agent_platform.yaml"), string(rendered.Content))
}

func renderedA2ATransports(t *testing.T, release a2aReleaseStub) A2AAgentDeploymentSpec {
	t.Helper()
	rendered, err := goldenA2AKindFrom(t, nil, nil, release).Render(context.Background(), goldenA2AArtifact())
	require.NoError(t, err)
	var published A2AAgentDeploymentYAML
	require.NoError(t, yaml.Unmarshal(rendered.Content, &published))
	return published.Spec
}

func bothAt(prefix string) []A2ATransport {
	return []A2ATransport{{ProtocolBinding: "JSONRPC", PathPrefix: prefix}, {ProtocolBinding: "HTTP+JSON", PathPrefix: prefix}}
}

// The routes follow the image: the base path is the one the bound release's build recorded.
func TestA2AAgentKindPublishesTheBoundReleasesBasePath(t *testing.T) {
	spec := renderedA2ATransports(t, a2aReleaseStub{
		serviceURL: goldenA2APlatformURL + "/", releaseName: "trip-planner-build-7",
		build: &models.BuildDetailsResponse{BuildResponse: models.BuildResponse{A2ABasePath: "/v1"}}, saved: "/v2",
	})
	assert.Equal(t, goldenA2APlatformURL, spec.Upstream.URL)
	assert.Equal(t, bothAt("/v1"), spec.A2A.OperationConfigs.Transports)
}

func TestA2AAgentKindPublishesAtTheRootForARootBasePath(t *testing.T) {
	spec := renderedA2ATransports(t, a2aReleaseStub{
		serviceURL: goldenA2APlatformURL + "/", releaseName: "trip-planner-build-7",
		build: &models.BuildDetailsResponse{BuildResponse: models.BuildResponse{A2ABasePath: "/"}},
	})
	assert.Equal(t, bothAt("/"), spec.A2A.OperationConfigs.Transports)
}

// A build from before the base path existed recorded none, whatever the agent has saved since.
func TestA2AAgentKindKeepsDefaultsForABuildWithoutABasePath(t *testing.T) {
	spec := renderedA2ATransports(t, a2aReleaseStub{
		serviceURL: goldenA2APlatformURL + "/", releaseName: "trip-planner-build-7",
		build: &models.BuildDetailsResponse{}, saved: "/v1",
	})
	assert.Equal(t, a2aDefaultTransports(), spec.A2A.OperationConfigs.Transports)
}

// A kind agent's release is not a build, and a cleaned-up build is gone: the agent's saved base path stands in.
func TestA2AAgentKindFallsBackToTheAgentsBasePathWithoutABuild(t *testing.T) {
	spec := renderedA2ATransports(t, a2aReleaseStub{
		serviceURL: goldenA2APlatformURL, releaseName: "trip-planner-release", saved: "/v1",
	})
	assert.Equal(t, bothAt("/v1"), spec.A2A.OperationConfigs.Transports)
}

// Publishing defaults because OpenChoreo couldn't answer would break a /v1 agent; the render is retried instead.
func TestA2AAgentKindRetriesWhenTheBuildCannotBeRead(t *testing.T) {
	_, err := goldenA2AKindFrom(t, nil, nil, a2aReleaseStub{
		serviceURL: goldenA2APlatformURL, releaseName: "trip-planner-build-7", buildErr: errors.New("connection refused"),
	}).Render(context.Background(), goldenA2AArtifact())
	require.Error(t, err)
}

func TestA2AAgentKindRendersTodaysYAMLForAnExternalAgent(t *testing.T) {
	fetcher := &fakeA2ACardFetcher{
		FetchOriginFunc: func(context.Context, string, *A2ACardFetchHeader) (json.RawMessage, error) {
			return json.RawMessage(goldenA2ACardBody), nil
		},
	}

	rendered, err := goldenA2AKind(t, goldenA2AProxy(), fetcher).Render(context.Background(), goldenA2AArtifact())

	require.NoError(t, err)
	assert.Equal(t, readGolden(t, "a2a_agent_external.yaml"), string(rendered.Content))
	require.Len(t, fetcher.calls, 1)
	assert.Equal(t, goldenA2ACardURL, fetcher.calls[0].URL)
	assert.Equal(t, &A2ACardFetchHeader{Name: "X-Origin-Key", Value: "origin-secret"}, fetcher.calls[0].Header,
		"the origin card is fetched with the stored credential")
}

// A save's DeployRecord passes Targets a ctx carrying its transaction: the ingress gateway is read through it, not on
// the pool (the pool mock answers no reads).
func TestA2AAgentKindTargetsReadThroughTheSavesTransaction(t *testing.T) {
	env := uuid.New()
	ingress := &models.Gateway{UUID: uuid.New(), GatewayFunctionalityType: models.GatewayRoleIngress}
	txGateways := &repomocks.GatewayRepositoryMock{
		ListWithFiltersFunc: func(f repositories.GatewayFilterOptions) ([]*models.Gateway, error) {
			require.NotNil(t, f.EnvironmentID)
			assert.Equal(t, env.String(), *f.EnvironmentID)
			return []*models.Gateway{ingress}, nil
		},
	}
	pool := &repomocks.GatewayRepositoryMock{WithTxFunc: func(tx *gorm.DB) repositories.GatewayRepository {
		assert.Same(t, txSentinel, tx)
		return txGateways
	}}
	kind := NewA2AAgentKind(nil, NewPlatformAgentExposures(nil, pool, nil), nil, nil, nil, nil, nil, nil, nil, nil, nil, testLogger())

	gateway, ok, err := kind.Targets(db.CtxWithTx(context.Background(), txSentinel), reconcile.Record{
		ArtifactRef:     models.ArtifactRef{OUID: "ou-1", ArtifactUUID: uuid.New(), Kind: models.KindAgent},
		EnvironmentUUID: env,
	})

	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, ingress.UUID, gateway)
}

// a2aDriftKind is a hosted A2A agent whose release binding reports serviceURL and whose gateway copy is deployed.
func a2aDriftKind(t *testing.T, serviceURL string, deployed A2AAgentDeploymentYAML) *A2AAgentKind {
	t.Helper()
	return a2aDriftKindFrom(t, a2aReleaseStub{serviceURL: serviceURL}, deployed)
}

func a2aDriftKindFrom(t *testing.T, release a2aReleaseStub, deployed A2AAgentDeploymentYAML) *A2AAgentKind {
	t.Helper()
	content, err := yaml.Marshal(deployed)
	require.NoError(t, err)
	exposures := &repomocks.PlatformAgentExposureRepositoryMock{
		GetByArtifactFunc: func(_ context.Context, ouID string, artifactUUID uuid.UUID) (*models.PlatformAgentExposure, error) {
			return &models.PlatformAgentExposure{
				OUID: ouID, ProjectName: "checkout", AgentName: "trip-planner", EnvironmentName: "dev",
				EnvironmentUUID: goldenA2AEnvUUID, ArtifactUUID: artifactUUID, Protocol: models.AgentExposureProtocolA2A,
			}, nil
		},
	}
	oc := &clientmocks.OpenChoreoClientMock{}
	release.mock(oc)
	deployments := &repomocks.DeploymentRepositoryMock{
		GetPullableFunc: func(context.Context, string, uuid.UUID, string) (*models.Deployment, error) {
			return &models.Deployment{Content: content}, nil
		},
	}
	return NewA2AAgentKind(sentinelTx, NewPlatformAgentExposures(exposures, nil, oc), nil, nil, deployments, nil, oc, nil,
		nil, nil, bytes.Repeat([]byte{7}, 32), testLogger())
}

func a2aDeployedAt(upstream string, transports []A2ATransport) A2AAgentDeploymentYAML {
	return A2AAgentDeploymentYAML{Spec: A2AAgentDeploymentSpec{
		Upstream: A2AUpstream{URL: upstream},
		A2A:      A2AConfig{OperationConfigs: A2AOperationConfigs{Transports: transports}},
	}}
}

func TestA2AAgentDrifted(t *testing.T) {
	placement := models.Placement{ArtifactRef: goldenA2AArtifact(), GatewayUUID: uuid.New()}
	release := func(serviceURL, basePath string) a2aReleaseStub {
		return a2aReleaseStub{serviceURL: serviceURL, releaseName: "trip-planner-build-7",
			build: &models.BuildDetailsResponse{BuildResponse: models.BuildResponse{A2ABasePath: basePath}}}
	}
	atDefaults := a2aDeployedAt(goldenA2APlatformURL, a2aDefaultTransports())
	atV1 := a2aDeployedAt(goldenA2APlatformURL, bothAt("/v1"))

	cases := []struct {
		name     string
		release  a2aReleaseStub
		deployed A2AAgentDeploymentYAML
		drifted  bool
	}{
		{"the same endpoint is not", release(goldenA2APlatformURL, ""), atDefaults, false},
		{"a legacy root endpoint is not", release(goldenA2APlatformURL+"/", ""), atDefaults, false},
		{"the same base path is not", release(goldenA2APlatformURL+"/", "/v1"), atV1, false},
		{"another base path is", release(goldenA2APlatformURL+"/", "/v2"), atV1, true},
		{"a base path added is", release(goldenA2APlatformURL+"/", "/v1"), atDefaults, true},
		{"another host is", release("http://elsewhere.dp-default:9099", ""), atDefaults, true},
		{"an endpoint not ready is not", a2aReleaseStub{}, atDefaults, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reason, drifted, err := a2aDriftKindFrom(t, tc.release, tc.deployed).Drifted(context.Background(), placement)

			require.NoError(t, err)
			assert.Equal(t, tc.drifted, drifted)
			if tc.drifted {
				assert.Equal(t, "the agent's endpoint changed", reason)
			}
		})
	}
}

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
	"log/slog"
	"strings"
	"testing"
	"time"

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
// environment and the image it was cut with, the agent's builds, its kind's catalog versions and their builds, and
// the agent's kind and saved base path.
type a2aReleaseStub struct {
	serviceURL   string
	releaseName  string
	image        string
	releaseErr   error
	builds       []*models.BuildResponse
	buildsErr    error
	kindName     string
	kindVersions []models.AgentKindVersion
	kindBuilds   map[string]*models.BuildDetailsResponse
	saved        string
	// notServing is a release still rolling out: old pods may still serve the previous one.
	notServing bool
}

func (r a2aReleaseStub) mock(oc *clientmocks.OpenChoreoClientMock) {
	oc.GetReleaseBindingRolloutFunc = func(context.Context, string, string, string) (client.ReleaseBindingRollout, error) {
		return client.ReleaseBindingRollout{
			ServiceURL: r.serviceURL, ReleaseName: r.releaseName, Serving: !r.notServing, Deployed: true,
		}, nil
	}
	oc.GetComponentReleaseImageFunc = func(context.Context, string, string) (string, error) {
		return r.image, r.releaseErr
	}
	oc.ListBuildsFunc = func(context.Context, string, string, string) ([]*models.BuildResponse, error) {
		return r.builds, r.buildsErr
	}
	oc.GetBuildByNameFunc = func(_ context.Context, _, buildName string) (*models.BuildDetailsResponse, error) {
		if build, ok := r.kindBuilds[buildName]; ok {
			return build, nil
		}
		return nil, fmt.Errorf("%w: workflow run %q", utils.ErrNotFound, buildName)
	}
	oc.GetComponentFunc = func(context.Context, string, string, string) (*models.AgentResponse, error) {
		return &models.AgentResponse{KindName: r.kindName, A2ABasePath: r.saved}, nil
	}
}

// kinds is the catalog holding the agent's kind, if it has one.
func (r a2aReleaseStub) kinds(oc *clientmocks.OpenChoreoClientMock) AgentKindService {
	return newKindService(&repomocks.AgentKindRepositoryMock{
		GetKindFunc: func(_ context.Context, _, name string) (*models.AgentKind, error) {
			if name != r.kindName {
				return nil, gorm.ErrRecordNotFound
			}
			return &models.AgentKind{ID: uuid.New(), Name: name, Versions: r.kindVersions}, nil
		},
	}, oc)
}

// a2aBuildOf is an agent's build of image, recorded with basePath.
func a2aBuildOf(name, image, basePath string) *models.BuildResponse {
	return &models.BuildResponse{Name: name, ImageId: image, A2ABasePath: basePath}
}

func goldenA2AKindFrom(t *testing.T, proxy *models.A2AProxy, fetcher A2ACardFetcher, release a2aReleaseStub) *A2AAgentKind {
	t.Helper()
	return goldenA2AKindPublished(t, proxy, fetcher, release, nil)
}

// goldenA2AKindPublished is goldenA2AKindFrom with published as the Agent the environment's gateway currently holds
// (nil: nothing is published yet).
func goldenA2AKindPublished(
	t *testing.T, proxy *models.A2AProxy, fetcher A2ACardFetcher, release a2aReleaseStub, published *A2AAgentDeploymentYAML,
) *A2AAgentKind {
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
	ingress := &models.Gateway{UUID: uuid.New(), GatewayFunctionalityType: models.GatewayRoleIngress}
	gateways := &repomocks.GatewayRepositoryMock{
		ListWithFiltersFunc: func(repositories.GatewayFilterOptions) ([]*models.Gateway, error) {
			return []*models.Gateway{ingress}, nil
		},
	}
	deployments := &repomocks.DeploymentRepositoryMock{
		GetPullableFunc: func(context.Context, string, uuid.UUID, string) (*models.Deployment, error) {
			if published == nil {
				return nil, nil //nolint:nilnil // as the repository: nothing is deployed yet
			}
			content, err := yaml.Marshal(published)
			require.NoError(t, err)
			return &models.Deployment{Content: content}, nil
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
	return NewA2AAgentKind(sentinelTx, NewPlatformAgentExposures(exposures, gateways, oc), proxies, cards, deployments, configs,
		oc, release.kinds(oc), fetcher, nil, nil, bytes.Repeat([]byte{7}, 32), testLogger())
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
// not a base path: it renders as before, without the trailing "/" main kept in the upstream (the drift check reads
// main's copy by the same rule, so it is not republished for that).
func TestA2AAgentKindRendersTodaysYAMLForALegacyRootEndpoint(t *testing.T) {
	rendered, err := goldenA2AKindAt(t, nil, nil, goldenA2APlatformURL+"/").
		Render(context.Background(), goldenA2AArtifact())

	require.NoError(t, err)
	assert.Equal(t, readGolden(t, "a2a_agent_platform.yaml"), string(rendered.Content))
}

// The service URL and the bound release come from one read of the binding; the render waits while it has no URL.
func TestA2AAgentKindWaitsForTheEndpoint(t *testing.T) {
	_, err := goldenA2AKindFrom(t, nil, nil, a2aReleaseStub{}).Render(context.Background(), goldenA2AArtifact())
	require.ErrorIs(t, err, reconcile.ErrInputNotReady)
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

// generatedRelease is a release bound by deploy or promotion: OpenChoreo names it, so it is no build's name. Its
// image is the one run-b built.
func generatedRelease(basePath string) a2aReleaseStub {
	return a2aReleaseStub{
		serviceURL: goldenA2APlatformURL + "/", releaseName: "trip-planner-7f3c2", image: "img-b",
		builds: []*models.BuildResponse{a2aBuildOf("run-a", "img-a", "/v9"), a2aBuildOf("run-b", "img-b", basePath)},
	}
}

// The routes follow the image: the base path is the one recorded by the build that produced the bound release's
// image, whatever the agent has saved since.
func TestA2AAgentKindResolvesAGeneratedReleaseByItsImage(t *testing.T) {
	release := generatedRelease("/v1")
	release.saved = "/v2"

	spec := renderedA2ATransports(t, release)

	assert.Equal(t, goldenA2APlatformURL, spec.Upstream.URL)
	assert.Equal(t, bothAt("/v1"), spec.A2A.OperationConfigs.Transports)
}

// An agent created through the API before the base path existed may have a path on its endpoint. It was forwarded to
// <service URL>/rpc on main and still is.
func TestA2AAgentKindKeepsALegacyEndpointPath(t *testing.T) {
	spec := renderedA2ATransports(t, a2aReleaseStub{serviceURL: goldenA2APlatformURL + "/v1"})

	assert.Equal(t, goldenA2APlatformURL+"/v1", spec.Upstream.URL)
	assert.Equal(t, a2aDefaultTransports(), spec.A2A.OperationConfigs.Transports)
}

func TestA2AAgentKindPublishesAtTheRootForARootBasePath(t *testing.T) {
	spec := renderedA2ATransports(t, generatedRelease("/"))
	assert.Equal(t, bothAt("/"), spec.A2A.OperationConfigs.Transports)
}

// A build from before the base path existed recorded none, whatever the agent has saved since.
func TestA2AAgentKindKeepsDefaultsForABuildWithoutABasePath(t *testing.T) {
	release := generatedRelease("")
	release.saved = "/v1"

	spec := renderedA2ATransports(t, release)

	assert.Equal(t, a2aDefaultTransports(), spec.A2A.OperationConfigs.Transports)
}

// A kind agent's image was built from the kind's source agent: the base path is that build's.
func TestA2AAgentKindResolvesAKindVersionsBuild(t *testing.T) {
	spec := renderedA2ATransports(t, a2aReleaseStub{
		serviceURL: goldenA2APlatformURL + "/", releaseName: "trip-planner-9d1e4", image: "img-k", kindName: "travel",
		kindVersions: []models.AgentKindVersion{{Version: "1.0.0", ImageId: "img-k", BuildName: "run-k"}},
		kindBuilds: map[string]*models.BuildDetailsResponse{
			"run-k": {BuildResponse: *a2aBuildOf("run-k", "img-k", "/")},
		},
		saved: "/v2",
	})
	assert.Equal(t, bothAt("/"), spec.A2A.OperationConfigs.Transports)
}

// noBuildRelease is a kind agent whose kind version's source agent was deleted with its builds: no build produced
// the bound release's image.
func noBuildRelease(saved string) a2aReleaseStub {
	return a2aReleaseStub{
		serviceURL: goldenA2APlatformURL + "/", releaseName: "trip-planner-9d1e4", image: "img-k", kindName: "travel",
		kindVersions: []models.AgentKindVersion{{Version: "1.0.0", ImageId: "img-k", BuildName: "run-k"}},
		saved:        saved,
	}
}

// Without a build the base path is unknown: the transports already published stay, so nothing moves.
func TestA2AAgentKindKeepsPublishedTransportsWithoutABuild(t *testing.T) {
	published := a2aDeployedAt(goldenA2APlatformURL, bothAt("/v1"))

	rendered, err := goldenA2AKindPublished(t, nil, nil, noBuildRelease(""), &published).
		Render(context.Background(), goldenA2AArtifact())
	require.NoError(t, err)
	var spec A2AAgentDeploymentYAML
	require.NoError(t, yaml.Unmarshal(rendered.Content, &spec))
	assert.Equal(t, bothAt("/v1"), spec.Spec.A2A.OperationConfigs.Transports)

	placement := models.Placement{ArtifactRef: goldenA2AArtifact(), GatewayUUID: uuid.New()}
	_, drifted, err := a2aDriftKindFrom(t, noBuildRelease(""), published).Drifted(context.Background(), placement)
	require.NoError(t, err)
	assert.False(t, drifted)
}

// Only when nothing is published yet does the agent's saved base path stand in.
func TestA2AAgentKindUsesSavedBasePathOnFirstPublishWithoutABuild(t *testing.T) {
	spec := renderedA2ATransports(t, noBuildRelease("/v1"))
	assert.Equal(t, bothAt("/v1"), spec.A2A.OperationConfigs.Transports)
}

// A release OpenChoreo no longer has, or one cut without an image, names no build either.
func TestA2AAgentKindUsesSavedBasePathForAReleaseWithoutAnImage(t *testing.T) {
	gone := generatedRelease("/v9")
	gone.releaseErr, gone.saved = fmt.Errorf("%w: component release", utils.ErrNotFound), "/v1"
	assert.Equal(t, bothAt("/v1"), renderedA2ATransports(t, gone).A2A.OperationConfigs.Transports)

	imageless := generatedRelease("/v9")
	imageless.image, imageless.saved = "", "/v1"
	assert.Equal(t, bothAt("/v1"), renderedA2ATransports(t, imageless).A2A.OperationConfigs.Transports)
}

// Publishing defaults because OpenChoreo couldn't answer would break a /v1 agent; the render is retried instead.
func TestA2AAgentKindRetriesWhenTheReleaseCannotBeRead(t *testing.T) {
	release := generatedRelease("/v1")
	release.releaseErr = errors.New("connection refused")

	_, err := goldenA2AKindFrom(t, nil, nil, release).Render(context.Background(), goldenA2AArtifact())

	require.Error(t, err)
}

func TestA2AAgentKindRetriesWhenBuildsCannotBeListed(t *testing.T) {
	release := generatedRelease("/v1")
	release.buildsErr = errors.New("connection refused")

	_, err := goldenA2AKindFrom(t, nil, nil, release).Render(context.Background(), goldenA2AArtifact())

	require.Error(t, err)
}

// A release's image and a build's parameters never change, so a resolved release is not looked up again.
func TestA2AAgentKindCachesAResolvedRelease(t *testing.T) {
	ocOf := func(kind *A2AAgentKind) *clientmocks.OpenChoreoClientMock {
		return kind.ocClient.(*clientmocks.OpenChoreoClientMock)
	}
	artifact := goldenA2AArtifact()

	resolved := goldenA2AKindFrom(t, nil, nil, generatedRelease("/v1"))
	for range 2 {
		_, err := resolved.Render(context.Background(), artifact)
		require.NoError(t, err)
	}
	oc := ocOf(resolved)
	assert.Len(t, oc.GetComponentReleaseImageCalls(), 1)
	assert.Len(t, oc.ListBuildsCalls(), 1)
	assert.Len(t, oc.GetComponentCalls(), 1)
	assert.Len(t, oc.GetReleaseBindingRolloutCalls(), 2)
}

// A release no build produced is looked up again only after a while, since its build may be missing for now, and its
// warning is logged once, not on every drift pass.
func TestA2AAgentKindCachesAReleaseWithoutABuildForAWhile(t *testing.T) {
	var logs bytes.Buffer
	kind := goldenA2AKindFrom(t, nil, nil, noBuildRelease("/v1"))
	kind.logger = slog.New(slog.NewTextHandler(&logs, nil))
	clock := time.Now()
	kind.releaseBasePaths.now = func() time.Time { return clock }
	oc := kind.ocClient.(*clientmocks.OpenChoreoClientMock)
	artifact := goldenA2AArtifact()
	render := func() {
		t.Helper()
		_, err := kind.Render(context.Background(), artifact)
		require.NoError(t, err)
	}

	render()
	render()
	assert.Len(t, oc.GetComponentReleaseImageCalls(), 1)

	clock = clock.Add(releaseBasePathMissTTL + time.Second)
	render()
	assert.Len(t, oc.GetComponentReleaseImageCalls(), 2)
	assert.Equal(t, 1, strings.Count(logs.String(), "No build produced"))
}

// A failed lookup is never remembered: the next render asks again.
func TestA2AAgentKindDoesNotCacheAFailedLookup(t *testing.T) {
	release := generatedRelease("/v1")
	release.buildsErr = errors.New("connection refused")
	kind := goldenA2AKindFrom(t, nil, nil, release)

	for range 2 {
		_, err := kind.Render(context.Background(), goldenA2AArtifact())
		require.Error(t, err)
	}
	assert.Len(t, kind.ocClient.(*clientmocks.OpenChoreoClientMock).ListBuildsCalls(), 2)
}

func TestReleaseBasePathCacheIsBounded(t *testing.T) {
	cache := newReleaseBasePathCache(3)
	for i := range 5 {
		cache.storeFound(fmt.Sprintf("ou/r%d", i), "/v1")
	}
	assert.Len(t, cache.entries, 3)
	basePath, found, cached := cache.get("ou/r4")
	assert.True(t, cached)
	assert.True(t, found)
	assert.Equal(t, "/v1", basePath)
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
	kind := NewA2AAgentKind(nil, NewPlatformAgentExposures(nil, pool, nil), nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, testLogger())

	gateway, ok, err := kind.Targets(db.CtxWithTx(context.Background(), txSentinel), reconcile.Record{
		ArtifactRef:     models.ArtifactRef{OUID: "ou-1", ArtifactUUID: uuid.New(), Kind: models.KindAgent},
		EnvironmentUUID: env,
	})

	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, ingress.UUID, gateway)
}

// a2aDriftKindFrom is a hosted A2A agent whose release binding reports release and whose gateway copy is deployed.
func a2aDriftKindFrom(t *testing.T, release a2aReleaseStub, deployed A2AAgentDeploymentYAML) *A2AAgentKind {
	t.Helper()
	return goldenA2AKindPublished(t, nil, nil, release, &deployed)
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
		r := generatedRelease(basePath)
		r.serviceURL = serviceURL
		return r
	}
	noBuild := func(serviceURL string) a2aReleaseStub {
		r := noBuildRelease("/v2")
		r.serviceURL = serviceURL
		return r
	}
	atDefaults := a2aDeployedAt(goldenA2APlatformURL, a2aDefaultTransports())
	atV1 := a2aDeployedAt(goldenA2APlatformURL, bothAt("/v1"))
	// main published the raw service URL, which for an A2A agent's "/" endpoint ends in "/".
	publishedByMain := a2aDeployedAt(goldenA2APlatformURL+"/", a2aDefaultTransports())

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
		{"the same endpoint published by main is not", release(goldenA2APlatformURL+"/", ""), publishedByMain, false},
		{"another host than main published is", release("http://elsewhere.dp-default:9099/", ""), publishedByMain, true},
		{"an endpoint not ready is not", a2aReleaseStub{}, atDefaults, false},
		{"a release without a build keeps its transports", noBuild(goldenA2APlatformURL + "/"), atV1, false},
		{"a release without a build on another host is", noBuild("http://elsewhere.dp-default:9099"), atV1, true},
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

// An agent main published is republished at most once: what the branch renders for it is no drift afterwards.
func TestA2AAgentDriftedSettlesAfterARenderOfAnAgentMainPublished(t *testing.T) {
	release := generatedRelease("")
	placement := models.Placement{ArtifactRef: goldenA2AArtifact(), GatewayUUID: uuid.New()}

	rendered, err := goldenA2AKindFrom(t, nil, nil, release).Render(context.Background(), goldenA2AArtifact())
	require.NoError(t, err)
	var republished A2AAgentDeploymentYAML
	require.NoError(t, yaml.Unmarshal(rendered.Content, &republished))

	_, drifted, err := a2aDriftKindFrom(t, release, republished).Drifted(context.Background(), placement)
	require.NoError(t, err)
	assert.False(t, drifted)
}

// The regression from deploying a generated release: a Configure Build edit changes the agent's saved base path, not
// the bound image, so it is no drift until a release built with it is bound.
func TestA2AAgentDriftedIgnoresAConfigureBuildEdit(t *testing.T) {
	release := generatedRelease("/v1")
	release.saved = "/v2"
	placement := models.Placement{ArtifactRef: goldenA2AArtifact(), GatewayUUID: uuid.New()}

	_, drifted, err := a2aDriftKindFrom(t, release, a2aDeployedAt(goldenA2APlatformURL, bothAt("/v1"))).
		Drifted(context.Background(), placement)

	require.NoError(t, err)
	assert.False(t, drifted)
}

// A rebuild with another base path binds its release before its pods serve: until they do, the gateway keeps the
// routes the old pods serve, and only the service URL follows the binding.
func TestA2AAgentKindKeepsPublishedRoutesUntilTheReleaseServes(t *testing.T) {
	rolling := generatedRelease("/v2")
	rolling.notServing = true
	rolling.serviceURL = "http://elsewhere.dp-default:9099/"
	published := a2aDeployedAt(goldenA2APlatformURL, bothAt("/v1"))

	rendered, err := goldenA2AKindPublished(t, nil, nil, rolling, &published).Render(context.Background(), goldenA2AArtifact())
	require.NoError(t, err)
	var spec A2AAgentDeploymentYAML
	require.NoError(t, yaml.Unmarshal(rendered.Content, &spec))
	assert.Equal(t, bothAt("/v1"), spec.Spec.A2A.OperationConfigs.Transports)
	assert.Equal(t, "http://elsewhere.dp-default:9099", spec.Spec.Upstream.URL)
}

// Nothing published yet: there are no old routes to keep, so the first publish takes the release's.
func TestA2AAgentKindFirstPublishTakesARollingReleasesRoutes(t *testing.T) {
	rolling := generatedRelease("/v2")
	rolling.notServing = true
	assert.Equal(t, bothAt("/v2"), renderedA2ATransports(t, rolling).A2A.OperationConfigs.Transports)
}

// The drift pass picks up the new routes once the release serves.
func TestA2AAgentDriftedWaitsForTheReleaseToServe(t *testing.T) {
	placement := models.Placement{ArtifactRef: goldenA2AArtifact(), GatewayUUID: uuid.New()}
	atV1 := a2aDeployedAt(goldenA2APlatformURL, bothAt("/v1"))
	rolling := generatedRelease("/v2")
	rolling.notServing = true

	_, drifted, err := a2aDriftKindFrom(t, rolling, atV1).Drifted(context.Background(), placement)
	require.NoError(t, err)
	assert.False(t, drifted)

	rolling.serviceURL = "http://elsewhere.dp-default:9099/"
	_, drifted, err = a2aDriftKindFrom(t, rolling, atV1).Drifted(context.Background(), placement)
	require.NoError(t, err)
	assert.True(t, drifted, "a new service URL is drift while rolling out")

	_, drifted, err = a2aDriftKindFrom(t, generatedRelease("/v2"), atV1).Drifted(context.Background(), placement)
	require.NoError(t, err)
	assert.True(t, drifted)
}

// A drift pass that can't read the release still reports a new service URL: the URL needs no lookup.
func TestA2AAgentDriftedReportsANewURLWhenTheReleaseCannotBeRead(t *testing.T) {
	placement := models.Placement{ArtifactRef: goldenA2AArtifact(), GatewayUUID: uuid.New()}
	atV1 := a2aDeployedAt(goldenA2APlatformURL, bothAt("/v1"))
	unreadable := generatedRelease("/v1")
	unreadable.releaseErr = errors.New("connection refused")

	_, _, err := a2aDriftKindFrom(t, unreadable, atV1).Drifted(context.Background(), placement)
	require.Error(t, err)

	unreadable.serviceURL = "http://elsewhere.dp-default:9099/"
	_, drifted, err := a2aDriftKindFrom(t, unreadable, atV1).Drifted(context.Background(), placement)
	require.NoError(t, err)
	assert.True(t, drifted)
}

// A legacy agent rebuilt with a base path moves its upstream path and its transports together: while its new release
// rolls out both stay as published, so the old pods, which serve /api/rpc, are still reached.
func TestA2AAgentKindMovesALegacyAgentsUpstreamWithItsTransports(t *testing.T) {
	placement := models.Placement{ArtifactRef: goldenA2AArtifact(), GatewayUUID: uuid.New()}
	legacy := a2aDeployedAt(goldenA2APlatformURL+"/api", a2aDefaultTransports())
	rolling := generatedRelease("/v1")
	rolling.notServing = true

	rendered, err := goldenA2AKindPublished(t, nil, nil, rolling, &legacy).Render(context.Background(), goldenA2AArtifact())
	require.NoError(t, err)
	var spec A2AAgentDeploymentYAML
	require.NoError(t, yaml.Unmarshal(rendered.Content, &spec))
	assert.Equal(t, goldenA2APlatformURL+"/api", spec.Spec.Upstream.URL)
	assert.Equal(t, a2aDefaultTransports(), spec.Spec.A2A.OperationConfigs.Transports)

	_, drifted, err := a2aDriftKindFrom(t, rolling, legacy).Drifted(context.Background(), placement)
	require.NoError(t, err)
	assert.False(t, drifted)

	serving := generatedRelease("/v1")
	_, drifted, err = a2aDriftKindFrom(t, serving, legacy).Drifted(context.Background(), placement)
	require.NoError(t, err)
	assert.True(t, drifted)
	rendered, err = goldenA2AKindPublished(t, nil, nil, serving, &legacy).Render(context.Background(), goldenA2AArtifact())
	require.NoError(t, err)
	require.NoError(t, yaml.Unmarshal(rendered.Content, &spec))
	assert.Equal(t, goldenA2APlatformURL, spec.Spec.Upstream.URL)
	assert.Equal(t, bothAt("/v1"), spec.Spec.A2A.OperationConfigs.Transports)
}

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
	"log/slog"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/reconcile"
	"gorm.io/gorm"
)

// A redeploy renders every artifact before queueing any: one that fails leaves the others' gateways untouched.
func TestRedeployMCPProxyQueuesNothingWhenAnArtifactFailsToRender(t *testing.T) {
	healthy, broken := uuid.New(), uuid.New()
	loadErr := errors.New("connection reset")
	kind := &MCPProxyKind{load: func(_ context.Context, artifact gwmodels.ArtifactRef) (*mcpArtifact, error) {
		if artifact.ArtifactUUID == broken {
			return nil, loadErr
		}
		return &mcpArtifact{deployable: &gwmodels.MCPProxy{Handle: "proxy", Configuration: gwmodels.MCPProxyConfig{
			Upstream: gwmodels.UpstreamConfig{Main: &gwmodels.UpstreamEndpoint{URL: "https://mcp.example.com"}},
		}}, proxyHandle: "proxy"}, nil
	}}
	// QueueRenderFunc is nil: queueing a redeploy panics.
	core := reconcile.NewCore(nil, &gwrepomocks.DeploymentRepositoryMock{}, nil, reconcile.Kinds{kind}, reconcile.Config{},
		slog.New(slog.DiscardHandler))
	proxy := &gwmodels.MCPProxy{Endpoints: []gwmodels.MCPProxyEndpoint{{
		Environments: []gwmodels.MCPProxyEndpointEnvironment{{ArtifactUUID: healthy}, {ArtifactUUID: broken}},
	}}}
	repo := &gwrepomocks.MCPProxyRepositoryMock{
		GetByUUIDFunc: func(context.Context, string, string) (*gwmodels.MCPProxy, error) { return proxy, nil },
	}
	svc := NewMCPProxyService(nil, repo, nil, nil, nil, nil, nil, nil, nil, slog.New(slog.DiscardHandler), gwtest.NewSecrets(),
		nil, nil, core, kind, nil, nil, nil)

	err := svc.RedeployMCPProxy(context.Background(), proxy, "ou-1")

	assert.ErrorIs(t, err, loadErr)
}

// A redeploy works from the proxy as stored now, not the caller's copy: an environment a save added after the caller
// read the proxy is redeployed too, and a proxy deleted since needs nothing.
func TestRedeployMCPProxyRereadsTheProxy(t *testing.T) {
	known, added := uuid.New(), uuid.New()
	addedLoaded := errors.New("added environment loaded")
	kind := &MCPProxyKind{load: func(_ context.Context, artifact gwmodels.ArtifactRef) (*mcpArtifact, error) {
		if artifact.ArtifactUUID == added {
			return nil, addedLoaded
		}
		return nil, gorm.ErrRecordNotFound
	}}
	core := reconcile.NewCore(nil, &gwrepomocks.DeploymentRepositoryMock{}, nil, reconcile.Kinds{kind}, reconcile.Config{},
		slog.New(slog.DiscardHandler))
	read := &gwmodels.MCPProxy{UUID: uuid.New(), Endpoints: []gwmodels.MCPProxyEndpoint{{
		Environments: []gwmodels.MCPProxyEndpointEnvironment{{ArtifactUUID: known}},
	}}}
	stored := &gwmodels.MCPProxy{UUID: read.UUID, Endpoints: []gwmodels.MCPProxyEndpoint{{
		Environments: []gwmodels.MCPProxyEndpointEnvironment{{ArtifactUUID: known}, {ArtifactUUID: added}},
	}}}
	var current *gwmodels.MCPProxy
	repo := &gwrepomocks.MCPProxyRepositoryMock{
		GetByUUIDFunc: func(context.Context, string, string) (*gwmodels.MCPProxy, error) {
			if current == nil {
				return nil, gorm.ErrRecordNotFound
			}
			return current, nil
		},
	}
	svc := NewMCPProxyService(nil, repo, nil, nil, nil, nil, nil, nil, nil, slog.New(slog.DiscardHandler), gwtest.NewSecrets(),
		nil, nil, core, kind, nil, nil, nil)

	current = stored
	assert.ErrorIs(t, svc.RedeployMCPProxy(context.Background(), read, "ou-1"), addedLoaded)
	current = nil
	assert.NoError(t, svc.RedeployMCPProxy(context.Background(), read, "ou-1"))
}

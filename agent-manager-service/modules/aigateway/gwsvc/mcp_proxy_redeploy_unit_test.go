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
	svc := NewMCPProxyService(nil, nil, nil, nil, nil, nil, nil, nil, nil, slog.New(slog.DiscardHandler), gwtest.NewSecrets(),
		nil, nil, nil, core, kind, nil, nil)
	proxy := &gwmodels.MCPProxy{Endpoints: []gwmodels.MCPProxyEndpoint{{
		Environments: []gwmodels.MCPProxyEndpointEnvironment{{ArtifactUUID: healthy}, {ArtifactUUID: broken}},
	}}}

	err := svc.RedeployMCPProxy(context.Background(), proxy, "ou-1")

	assert.ErrorIs(t, err, loadErr)
}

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
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
)

func pushedMCP(t *testing.T, meta, spec map[string]any) json.RawMessage {
	t.Helper()
	if meta == nil {
		meta = map[string]any{}
	}
	if _, ok := meta["name"]; !ok {
		meta["name"] = "deepwiki"
	}
	base := map[string]any{
		"displayName": "DeepWiki", "version": "v1.0", "upstream": map[string]any{"url": "http://deepwiki:8080/mcp"},
	}
	for k, v := range spec {
		base[k] = v
	}
	raw, err := json.Marshal(map[string]any{"kind": kindMCPProxy, "metadata": meta, "spec": base})
	require.NoError(t, err)
	return raw
}

func TestDecodeImportedMCPDropsAnEmptyCredentialValue(t *testing.T) {
	cfg := pushedMCP(t, nil, map[string]any{"upstream": map[string]any{
		"url": "http://deepwiki:8080/mcp", "auth": map[string]any{"type": "api-key", "header": "X-Key", "value": ""},
	}})

	got, _, err := decodeImportedMCP(cfg)

	require.NoError(t, err)
	require.NotNil(t, got.Auth)
	assert.Nil(t, got.Auth.Value, "an empty value is no value, so nothing is sealed")
}

func TestDecodeImportedMCP(t *testing.T) {
	cfg := pushedMCP(t, nil, map[string]any{
		"context": "/deepwiki", "vhost": "mcp.example.com", "specVersions": []string{"2025-06-18", "2025-11-25"},
		"resilience": map[string]any{"timeout": "15s", "idleTimeout": "0s"},
		"upstream": map[string]any{
			"url":  "http://deepwiki:8080/mcp",
			"auth": map[string]any{"type": "api-key", "header": "X-Key", "value": "s3cret"},
		},
		"policies": []any{map[string]any{"name": "cors", "version": "v1"}},
	})

	got, _, err := decodeImportedMCP(cfg)

	require.NoError(t, err)
	assert.Equal(t, "deepwiki", got.Handle)
	assert.Equal(t, "DeepWiki", got.DisplayName)
	assert.Equal(t, "v1.0", got.Version)
	require.NotNil(t, got.Context)
	assert.Equal(t, "/deepwiki", *got.Context)
	require.NotNil(t, got.Vhost)
	assert.Equal(t, "mcp.example.com", *got.Vhost)
	assert.Equal(t, "http://deepwiki:8080/mcp", got.URL)
	assert.Equal(t, []string{"2025-06-18", "2025-11-25"}, got.SpecVersions)
	require.NotNil(t, got.Resilience)
	assert.Equal(t, "15s", *got.Resilience.Timeout)
	require.NotNil(t, got.Auth)
	assert.Equal(t, "s3cret", *got.Auth.Value)
	require.Len(t, got.Policies, 1)
	require.NotNil(t, got.Security)
	assert.False(t, *got.Security.Enabled, "no api-key policy leaves the endpoint's security off")
}

func TestDecodeImportedMCPDeprecatedSpecVersion(t *testing.T) {
	got, _, err := decodeImportedMCP(pushedMCP(t, nil, map[string]any{"specVersion": "2025-06-18"}))

	require.NoError(t, err)
	assert.Equal(t, []string{"2025-06-18"}, got.SpecVersions)
}

func TestDecodeImportedMCPApiKeyPolicyBecomesSecurity(t *testing.T) {
	got, _, err := decodeImportedMCP(pushedMCP(t, nil, map[string]any{
		"policies": []any{map[string]any{
			"name": apiKeyAuthPolicyName, "version": apiKeyAuthPolicyVersion,
			"params": map[string]any{"key": "X-API-Key", "in": "header"},
		}},
	}))

	require.NoError(t, err)
	assert.Empty(t, got.Policies, "the rendered policy became security")
	require.NotNil(t, got.Security)
	require.NotNil(t, got.Security.APIKey)
	assert.Equal(t, "X-API-Key", got.Security.APIKey.Key)
}

func TestDecodeImportedMCPRefAndErrors(t *testing.T) {
	got, _, err := decodeImportedMCP(pushedMCP(t, nil, map[string]any{
		"upstream": map[string]any{"ref": "wiki"},
		"upstreamDefinitions": []any{map[string]any{
			"name": "wiki", "basePath": "/mcp", "upstreams": []any{map[string]any{"url": "http://deepwiki:8080"}},
		}},
	}))
	require.NoError(t, err)
	assert.Equal(t, "http://deepwiki:8080/mcp", got.URL)

	_, _, err = decodeImportedMCP(pushedMCP(t, nil, map[string]any{"upstream": map[string]any{"ref": "gone"}}))
	assert.Equal(t, `upstream "gone" is not defined in upstreamDefinitions`, itemErrorText(err))

	_, _, err = decodeImportedMCP(pushedMCP(t, nil, map[string]any{"version": ""}))
	assert.Equal(t, "Mcp needs a displayName and a version", itemErrorText(err))

	_, _, err = decodeImportedMCP(json.RawMessage(`[]`))
	assert.Equal(t, "configuration is not a valid Mcp", itemErrorText(err))
}

func TestImportProjectRef(t *testing.T) {
	assert.Equal(t, "p1", importProjectRef(importMetadata{
		Annotations: map[string]string{importProjectAnnotation: "p1"}, Labels: map[string]string{importProjectLabel: "p2"},
	}), "the annotation wins")
	assert.Equal(t, "p2", importProjectRef(importMetadata{Labels: map[string]string{importProjectLabel: "p2"}}))
	assert.Empty(t, importProjectRef(importMetadata{}))
}

// skippedProjectFixture is an importer whose project proxy already holds the pushed revision on the gateway.
func skippedProjectFixture(t *testing.T) (*mcpImporter, importInput, uuid.UUID) {
	t.Helper()
	proxyID, env, binding, projectID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	proxies := &gwrepomocks.MCPProxyRepositoryMock{
		GetByHandleFunc: func(_ context.Context, handle, _ string) (*gwmodels.MCPProxy, error) {
			require.Equal(t, "deepwiki", handle)
			project := projectID.String()
			return &gwmodels.MCPProxy{
				UUID: proxyID, ProjectUUID: &project, Endpoints: []gwmodels.MCPProxyEndpoint{{
					Handle:       mcpImportEndpointHandle,
					Environments: []gwmodels.MCPProxyEndpointEnvironment{{EnvironmentUUID: env, ArtifactUUID: binding}},
				}},
			}, nil
		},
	}
	imports := &gwrepomocks.GatewayImportRepositoryMock{
		MarkFunc: func(_ context.Context, _ *gorm.DB, _ string, id uuid.UUID) (*gwmodels.ImportedArtifact, error) {
			return &gwmodels.ImportedArtifact{ArtifactUUID: id}, nil
		},
	}
	core := &gwtest.Core{GetProjectFunc: func(_ context.Context, _, name string) (*modkit.Project, error) {
		require.Equal(t, "proj-a", name)
		return &modkit.Project{ID: projectID.String(), Name: name}, nil
	}}
	svc := &ArtifactImportService{imports: imports, mcp: &MCPProxyService{repo: proxies}, core: core}
	in := importInput{
		OUID: "org-1", EnvironmentID: env, Handle: "deepwiki", Revision: 42, Status: gwmodels.DeploymentStatusDeployed,
		Config: pushedMCP(t, map[string]any{"annotations": map[string]any{importProjectAnnotation: "proj-a"}}, nil),
		Snapshot: &importSnapshot{Placed: map[uuid.UUID]gwmodels.ImportPlacement{
			binding: {Status: gwmodels.DeploymentStatusDeployed, Revision: 42},
		}},
	}
	return &mcpImporter{svc: svc}, in, proxyID
}

func TestMCPUnchangedProjectItemReportsProxyID(t *testing.T) {
	imp, in, proxyID := skippedProjectFixture(t)

	id, same := imp.unchanged(context.Background(), in)

	assert.True(t, same)
	assert.Equal(t, proxyID.String(), id, "a project proxy has no core row, so its id is the proxy's")
}

func TestMCPUnchangedFalseWhenRevisionDiffersOrProjectDiffers(t *testing.T) {
	imp, in, _ := skippedProjectFixture(t)
	in.Revision = 43
	_, same := imp.unchanged(context.Background(), in)
	assert.False(t, same, "a newer revision is applied")

	imp, in, _ = skippedProjectFixture(t)
	in.Config = pushedMCP(t, map[string]any{"annotations": map[string]any{importProjectAnnotation: "proj-b"}}, nil)
	imp.svc.core = &gwtest.Core{GetProjectFunc: func(context.Context, string, string) (*modkit.Project, error) {
		return &modkit.Project{ID: uuid.NewString(), Name: "proj-b"}, nil
	}}
	_, same = imp.unchanged(context.Background(), in)
	assert.False(t, same, "another project is for apply to refuse")
}

func TestMCPUnchangedFalseWithoutEnvironment(t *testing.T) {
	imp, in, _ := skippedProjectFixture(t)
	in.EnvironmentID = uuid.Nil

	_, same := imp.unchanged(context.Background(), in)

	assert.False(t, same)
}

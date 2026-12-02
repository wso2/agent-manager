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
	"bytes"
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/reconcile"
)

// namerStub is a ProjectNamer that records its calls.
type namerStub struct {
	name  string
	err   error
	calls int
}

func (n *namerStub) fn() ProjectNamer {
	return func(_ context.Context, _, _ string) (string, error) {
		n.calls++
		return n.name, n.err
	}
}

func projectProxy(project uuid.UUID, annotations map[string]string) *gwmodels.LLMProxy {
	return &gwmodels.LLMProxy{
		Handle:      "hotel-proxy",
		ProjectUUID: project,
		Configuration: gwmodels.LLMProxyConfig{
			Name: "hotel-proxy", Provider: "provider-uuid", Annotations: annotations,
		},
	}
}

func annotationsOf(t *testing.T, content string) map[string]any {
	t.Helper()
	var doc map[string]any
	require.NoError(t, yaml.Unmarshal([]byte(content), &doc))
	got, _ := doc["metadata"].(map[string]any)["annotations"].(map[string]any)
	return got
}

func logCapture(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

func TestProxyAnnotations(t *testing.T) {
	project := uuid.New()
	agent := map[string]string{AnnotationProjectID: "api-platform", AnnotationAgentID: "hotel-booking"}
	lookupFailed := errors.New("core unavailable")

	tests := []struct {
		name      string
		project   uuid.UUID
		preset    map[string]string
		namer     namerStub
		want      map[string]string
		wantErr   error
		wantCalls int
		wantWarn  bool
	}{
		{
			name: "project-level proxy is stamped", project: project, namer: namerStub{name: "api-platform"},
			want: map[string]string{AnnotationProjectID: "api-platform"}, wantCalls: 1,
		},
		{
			name: "other annotations are kept", project: project, preset: map[string]string{"a": "b"}, namer: namerStub{name: "api-platform"},
			want: map[string]string{"a": "b", AnnotationProjectID: "api-platform"}, wantCalls: 1,
		},
		{
			name: "agent proxy is left as it is", project: project, preset: agent, namer: namerStub{name: "other"},
			want: agent,
		},
		{
			name: "existing project-id wins", project: project, preset: map[string]string{AnnotationProjectID: "api-platform"}, namer: namerStub{name: "other"},
			want: map[string]string{AnnotationProjectID: "api-platform"},
		},
		{name: "no project: no lookup", namer: namerStub{name: "api-platform"}},
		{
			name: "unknown project: no stamp and a warning", project: project, namer: namerStub{err: modkit.ErrNotFound},
			wantCalls: 1, wantWarn: true,
		},
		{
			name: "lookup error is returned", project: project, namer: namerStub{err: lookupFailed},
			wantErr: lookupFailed, wantCalls: 1,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			logs := logCapture(t)
			got, err := proxyAnnotations(context.Background(), tc.namer.fn(), "org", projectProxy(tc.project, tc.preset))
			if tc.wantErr != nil {
				require.ErrorIs(t, err, tc.wantErr)
			} else {
				require.NoError(t, err)
				assert.Equal(t, tc.want, got)
			}
			assert.Equal(t, tc.wantCalls, tc.namer.calls)
			if tc.wantWarn {
				assert.Equal(t, 1, bytes.Count(logs.Bytes(), []byte("level=WARN")))
			} else {
				assert.NotContains(t, logs.String(), "level=WARN")
			}
		})
	}
}

func TestProxyAnnotationsDoesNotMutateTheStoredMap(t *testing.T) {
	stored := map[string]string{"a": "b"}
	namer := namerStub{name: "api-platform"}
	got, err := proxyAnnotations(context.Background(), namer.fn(), "org", projectProxy(uuid.New(), stored))
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"a": "b", AnnotationProjectID: "api-platform"}, got)
	assert.Equal(t, map[string]string{"a": "b"}, stored)
}

// Both render paths stamp the same project handle, and an agent's proxy renders as it always did.
func TestRenderPathsStampTheProjectAndAgree(t *testing.T) {
	provider := &gwmodels.LLMProvider{UUID: uuid.New(), Artifact: &gwmodels.Artifact{Handle: "openai"}}
	namer := namerStub{name: "api-platform"}

	render := func(t *testing.T, proxy *gwmodels.LLMProxy) (viaService, viaKind string) {
		t.Helper()
		svc := &LLMProxyDeploymentService{providerRepo: providerRepoMock(provider, nil), projectName: namer.fn()}
		viaService, err := svc.generateLLMProxyDeploymentYAML(proxy, "org")
		require.NoError(t, err)
		kind := &LLMProxyKind{
			projectName: namer.fn(),
			load: func(context.Context, gwmodels.ArtifactRef) (*gwmodels.LLMProxy, *gwmodels.LLMProvider, error) {
				return proxy, provider, nil
			},
		}
		rendered, err := kind.Render(context.Background(), gwmodels.ArtifactRef{Handle: proxy.Handle, OUID: "org"})
		require.NoError(t, err)
		return viaService, string(rendered.Content)
	}

	t.Run("project-level proxy", func(t *testing.T) {
		viaService, viaKind := render(t, projectProxy(uuid.New(), nil))
		assert.Equal(t, viaService, viaKind)
		assert.Equal(t, map[string]any{AnnotationProjectID: "api-platform"}, annotationsOf(t, viaKind))
	})
	t.Run("agent proxy is byte-identical to the plain render", func(t *testing.T) {
		agent := agentProxyAnnotations("hotel-project", "hotel-booking")
		proxy := projectProxy(uuid.New(), agent)
		want, err := renderLLMProxy(proxy, provider, agent)
		require.NoError(t, err)
		viaService, viaKind := render(t, proxy)
		assert.Equal(t, want, viaService)
		assert.Equal(t, want, viaKind)
	})
	t.Run("proxy without a project", func(t *testing.T) {
		viaService, viaKind := render(t, projectProxy(uuid.Nil, nil))
		assert.Equal(t, viaService, viaKind)
		assert.Nil(t, annotationsOf(t, viaKind))
	})
}

func TestRenderReturnsAProjectLookupErrorAsRetryable(t *testing.T) {
	provider := &gwmodels.LLMProvider{UUID: uuid.New(), Artifact: &gwmodels.Artifact{Handle: "openai"}}
	lookupFailed := errors.New("core unavailable")
	namer := namerStub{err: lookupFailed}
	proxy := projectProxy(uuid.New(), nil)
	kind := &LLMProxyKind{
		projectName: namer.fn(),
		load: func(context.Context, gwmodels.ArtifactRef) (*gwmodels.LLMProxy, *gwmodels.LLMProvider, error) {
			return proxy, provider, nil
		},
	}
	_, err := kind.Render(context.Background(), gwmodels.ArtifactRef{Handle: proxy.Handle, OUID: "org"})
	require.Error(t, err)
	assert.NotErrorIs(t, err, reconcile.ErrRecordGone)
	assert.ErrorIs(t, err, lookupFailed, "returned as it is, not marked permanent so the worker retries")

	svc := &LLMProxyDeploymentService{providerRepo: providerRepoMock(provider, nil), projectName: namer.fn()}
	_, err = svc.generateLLMProxyDeploymentYAML(proxy, "org")
	require.Error(t, err)
}

func TestWithAgent(t *testing.T) {
	proxy := projectProxy(uuid.New(), nil)
	lookupFailed := errors.New("database unavailable")
	kindWith := func(project, agent string, err error) *LLMProxyKind {
		return &LLMProxyKind{agentOf: func(context.Context, string, uuid.UUID) (string, string, error) {
			return project, agent, err
		}}
	}
	ctx := context.Background()

	stored := map[string]string{AnnotationProjectID: "api-platform"}
	got, err := kindWith("api-platform", "hotel-booking", nil).withAgent(ctx, "org", proxy, stored)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{AnnotationProjectID: "api-platform", AnnotationAgentID: "hotel-booking"}, got)
	assert.Equal(t, map[string]string{AnnotationProjectID: "api-platform"}, stored, "the stored map is not changed")

	own := map[string]string{AnnotationProjectID: "api-platform", AnnotationAgentID: "checkout"}
	got, err = kindWith("api-platform", "hotel-booking", nil).withAgent(ctx, "org", proxy, own)
	require.NoError(t, err)
	assert.Equal(t, own, got, "a stored agent wins")

	got, err = kindWith("", "", nil).withAgent(ctx, "org", proxy, nil)
	require.NoError(t, err)
	assert.Empty(t, got, "a proxy of no agent gets none")

	_, err = kindWith("", "", lookupFailed).withAgent(ctx, "org", proxy, nil)
	assert.ErrorIs(t, err, lookupFailed)
}

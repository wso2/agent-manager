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

func pushedLLMProxyConfig(t *testing.T, meta, spec map[string]any) json.RawMessage {
	t.Helper()
	if meta == nil {
		meta = map[string]any{}
	}
	meta["name"] = "shop-proxy"
	base := map[string]any{"displayName": "Shop", "version": "v1.0"}
	for k, v := range spec {
		base[k] = v
	}
	raw, err := json.Marshal(map[string]any{"kind": kindLLMProxy, "metadata": meta, "spec": base})
	require.NoError(t, err)
	return raw
}

func TestDecodeImportedLLMProxyLegacyShape(t *testing.T) {
	cfg := pushedLLMProxyConfig(t, nil, map[string]any{
		"context": "/shop", "vhost": "shop.example.com",
		"provider":   map[string]any{"id": "openai", "auth": map[string]any{"type": "api-key", "header": "x", "value": "sk-1"}},
		"resilience": map[string]any{"timeout": "15s"},
		"policies":   []any{map[string]any{"name": "cors", "version": "v1"}},
	})

	got, _, err := decodeImportedLLMProxy(cfg)

	require.NoError(t, err)
	assert.Equal(t, "Shop", got.DisplayName)
	assert.Equal(t, "v1.0", got.Version)
	assert.Equal(t, "openai", got.ProviderHandle)
	assert.Equal(t, []string{"spec", "provider", "auth"}, got.AuthPath)
	require.NotNil(t, got.Auth)
	assert.Equal(t, "sk-1", *got.Auth.Value)
	require.NotNil(t, got.Context)
	assert.Equal(t, "/shop", *got.Context)
	require.NotNil(t, got.Vhost)
	require.NotNil(t, got.Resilience)
	require.Len(t, got.Policies, 1)
}

func TestDecodeImportedLLMProxyDropsAnEmptyCredentialValue(t *testing.T) {
	cfg := pushedLLMProxyConfig(t, nil, map[string]any{
		"provider": map[string]any{"id": "openai", "auth": map[string]any{"type": "api-key", "header": "x", "value": ""}},
	})

	got, _, err := decodeImportedLLMProxy(cfg)

	require.NoError(t, err)
	require.NotNil(t, got.Auth)
	assert.Nil(t, got.Auth.Value, "an empty value is no value, so nothing is sealed")
}

func TestDecodeImportedLLMProxyCanonicalShape(t *testing.T) {
	cfg := pushedLLMProxyConfig(t, nil, map[string]any{
		"providers": []any{
			map[string]any{"id": "anthropic", "isPrimary": false, "auth": map[string]any{"type": "api-key", "value": "sk-2"}},
			map[string]any{"id": "openai", "isPrimary": true, "auth": map[string]any{"type": "api-key", "value": "sk-1"}},
		},
	})

	got, _, err := decodeImportedLLMProxy(cfg)

	require.NoError(t, err)
	assert.Equal(t, "openai", got.ProviderHandle)
	assert.Equal(t, []string{"spec", "providers", "1", "auth"}, got.AuthPath)
	assert.Equal(t, "sk-1", *got.Auth.Value)
}

func TestDecodeImportedLLMProxyErrors(t *testing.T) {
	want := "LlmProxy needs a displayName, a version and a provider"
	for name, spec := range map[string]map[string]any{
		"no provider":         {},
		"empty provider id":   {"provider": map[string]any{"id": ""}},
		"no primary provider": {"providers": []any{map[string]any{"id": "openai", "isPrimary": false}}},
		"primary without id":  {"providers": []any{map[string]any{"isPrimary": true}}},
	} {
		_, _, err := decodeImportedLLMProxy(pushedLLMProxyConfig(t, nil, spec))
		assert.Equal(t, want, itemErrorText(err), name)
	}
	_, _, err := decodeImportedLLMProxy(json.RawMessage(`{"spec":"text"}`))
	assert.Equal(t, "configuration is not a valid LlmProxy", itemErrorText(err))
	_, _, err = decodeImportedLLMProxy(json.RawMessage(
		`{"spec":{"displayName":"","version":"v1","provider":{"id":"openai"}}}`))
	assert.Equal(t, want, itemErrorText(err))
}

func TestDecodeImportedLLMProxyAmbiguousPrimary(t *testing.T) {
	want := "LlmProxy needs exactly one primary provider"
	for name, spec := range map[string]map[string]any{
		"two primaries": {"providers": []any{
			map[string]any{"id": "openai", "isPrimary": true}, map[string]any{"id": "anthropic", "isPrimary": true},
		}},
		"provider and providers": {
			"provider":  map[string]any{"id": "openai"},
			"providers": []any{map[string]any{"id": "anthropic", "isPrimary": true}},
		},
	} {
		_, _, err := decodeImportedLLMProxy(pushedLLMProxyConfig(t, nil, spec))
		assert.Equal(t, want, itemErrorText(err), name)
	}
}

func TestWithoutOtherProviderAuthValues(t *testing.T) {
	cfg := json.RawMessage(`{"spec":{
		"provider":{"id":"a","auth":{"type":"api-key","value":"keep-for-seal"}},
		"additionalProviders":[{"id":"b","auth":{"type":"api-key","header":"h","value":"sk-2","policyParams":{"bearerToken":"t"}}}],
		"Providers":[{"id":"c","isPrimary":true,"Auth":{"Value":"sk-3"}}]}}`)

	got, err := withoutOtherProviderAuthValues(cfg)

	require.NoError(t, err)
	assert.NotContains(t, string(got), "sk-2")
	assert.NotContains(t, string(got), "sk-3")
	assert.NotContains(t, string(got), `"t"`)
	assert.Contains(t, string(got), `"header":"h"`)
	assert.Contains(t, string(got), "keep-for-seal", "the primary's auth is replaced by the seal, not scrubbed here")
}

func TestWithSealedAuthInArray(t *testing.T) {
	ref := "llm-proxies/p/upstream-auth"
	sealed := &gwmodels.UpstreamAuth{SecretRef: &ref}
	cfg := json.RawMessage(`{"spec":{"providers":[{"id":"a","auth":{"value":"x"}},{"id":"b","isPrimary":true,"auth":{"value":"sk-raw"}}]}}`)

	got, err := withSealedAuth(cfg, sealed, "spec", "providers", "1", "auth")

	require.NoError(t, err)
	assert.JSONEq(t, `{"spec":{"providers":[{"id":"a","auth":{"value":"x"}},{"id":"b","isPrimary":true,"auth":{"type":null,"secretRef":"llm-proxies/p/upstream-auth"}}]}}`, string(got))
	for _, idx := range []string{"2", "x", "-1"} {
		_, err = withSealedAuth(cfg, sealed, "spec", "providers", idx, "auth")
		require.Error(t, err, idx)
	}
}

func TestWithSealedAuth(t *testing.T) {
	ref := "llm-proxies/p/upstream-auth"
	sealed := &gwmodels.UpstreamAuth{SecretRef: &ref}
	path := []string{"spec", "provider", "auth"}
	for name, tc := range map[string]struct {
		cfg  string
		auth *gwmodels.UpstreamAuth
		want string
	}{
		"replaces the pushed credential": {
			cfg:  `{"spec":{"provider":{"id":"p","auth":{"type":"api-key","value":"sk-raw"}},"x":1}}`,
			auth: sealed,
			want: `{"spec":{"provider":{"id":"p","auth":{"type":null,"secretRef":"llm-proxies/p/upstream-auth"}},"x":1}}`,
		},
		"adds the reference where the push has none": {
			cfg: `{"spec":null}`, auth: sealed,
			want: `{"spec":{"provider":{"auth":{"type":null,"secretRef":"llm-proxies/p/upstream-auth"}}}}`,
		},
		"drops a credential nothing is stored for": {
			cfg:  `{"spec":{"provider":{"id":"p","auth":{"value":"sk-raw"}}}}`,
			want: `{"spec":{"provider":{"id":"p"}}}`,
		},
		"leaves a push without a provider as it is": {cfg: `{"spec":{"x":1}}`, want: `{"spec":{"x":1}}`},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := withSealedAuth(json.RawMessage(tc.cfg), tc.auth, path...)

			require.NoError(t, err)
			assert.JSONEq(t, tc.want, string(got))
		})
	}
	_, err := withSealedAuth(json.RawMessage(`{"spec":[1]}`), sealed, path...)
	require.Error(t, err)

	// The typed decode matches keys in any case, so a variant would keep the pushed value.
	for name, cfg := range map[string]string{
		"auth":     `{"spec":{"provider":{"id":"p","Auth":{"value":"sk-raw"}}}}`,
		"provider": `{"spec":{"Provider":{"id":"p","auth":{"value":"sk-raw"}}}}`,
		"spec":     `{"Spec":{"provider":{"auth":{"value":"sk-raw"}}}}`,
	} {
		t.Run("refuses a case variant of "+name, func(t *testing.T) {
			for _, auth := range []*gwmodels.UpstreamAuth{sealed, nil} {
				got, err := withSealedAuth(json.RawMessage(cfg), auth, path...)

				var ie *itemError
				require.ErrorAs(t, err, &ie)
				assert.Contains(t, ie.msg, "is expected")
				assert.Nil(t, got)
			}
		})
	}
}

func skippedLLMProxyFixture(t *testing.T) (*llmProxyImporter, importInput, uuid.UUID) {
	t.Helper()
	projectID, proxyID := uuid.New(), uuid.New()
	proxies := &gwrepomocks.LLMProxyRepositoryMock{
		GetByIDCtxFunc: func(_ context.Context, handle, _ string) (*gwmodels.LLMProxy, error) {
			require.Equal(t, "shop-proxy", handle)
			return &gwmodels.LLMProxy{UUID: proxyID, ProjectUUID: projectID}, nil
		},
	}
	imports := &gwrepomocks.GatewayImportRepositoryMock{
		MarkFunc: func(_ context.Context, _ *gorm.DB, _ string, id uuid.UUID) (*gwmodels.ImportedArtifact, error) {
			return &gwmodels.ImportedArtifact{ArtifactUUID: id}, nil
		},
	}
	core := &gwtest.Core{GetProjectFunc: func(_ context.Context, _, name string) (*modkit.Project, error) {
		return &modkit.Project{ID: projectID.String(), Name: name}, nil
	}}
	svc := &ArtifactImportService{imports: imports, llmProxies: proxies, core: core}
	in := importInput{
		OUID: "org-1", Handle: "shop-proxy", Revision: 42, Status: gwmodels.DeploymentStatusDeployed,
		Config: pushedLLMProxyConfig(t, map[string]any{"annotations": map[string]any{importProjectAnnotation: "proj-a"}},
			map[string]any{"provider": map[string]any{"id": "openai"}}),
		Snapshot: &importSnapshot{Placed: map[uuid.UUID]gwmodels.ImportPlacement{
			proxyID: {Status: gwmodels.DeploymentStatusDeployed, Revision: 42},
		}},
	}
	return &llmProxyImporter{svc: svc}, in, proxyID
}

func TestLLMProxyUnchangedReportsProxyID(t *testing.T) {
	imp, in, proxyID := skippedLLMProxyFixture(t)

	id, same := imp.unchanged(context.Background(), in)

	assert.True(t, same)
	assert.Equal(t, proxyID.String(), id, "a module-only row has no core row, so its id is the proxy's")
}

func TestLLMProxyUnchangedFalse(t *testing.T) {
	imp, in, _ := skippedLLMProxyFixture(t)
	in.Revision = 43
	_, same := imp.unchanged(context.Background(), in)
	assert.False(t, same, "a newer revision is applied")

	imp, in, _ = skippedLLMProxyFixture(t)
	in.Status = gwmodels.DeploymentStatusFailed
	_, same = imp.unchanged(context.Background(), in)
	assert.False(t, same, "another status is recorded")

	imp, in, _ = skippedLLMProxyFixture(t)
	imp.svc.core = &gwtest.Core{GetProjectFunc: func(context.Context, string, string) (*modkit.Project, error) {
		return &modkit.Project{ID: uuid.NewString()}, nil
	}}
	_, same = imp.unchanged(context.Background(), in)
	assert.False(t, same, "another project is for apply to refuse")

	imp, in, _ = skippedLLMProxyFixture(t)
	imp.svc.imports = &gwrepomocks.GatewayImportRepositoryMock{
		MarkFunc: func(context.Context, *gorm.DB, string, uuid.UUID) (*gwmodels.ImportedArtifact, error) {
			return nil, nil //nolint:nilnil // no mark means the proxy is not an import
		},
	}
	_, same = imp.unchanged(context.Background(), in)
	assert.False(t, same, "an unmarked proxy is not an import")

	imp, in, _ = skippedLLMProxyFixture(t)
	in.Snapshot.Placed = nil
	_, same = imp.unchanged(context.Background(), in)
	assert.False(t, same, "no placement yet")
}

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
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
)

// projectCore is a core that knows the projects in byName (name to id), and reports any other as not found.
type projectCore struct {
	*gwtest.Core
	byName map[string]string
	err    error // returned for every lookup when set
}

func (c *projectCore) GetProject(_ context.Context, orgID, id string) (modkit.Project, error) {
	if c.err != nil {
		return modkit.Project{}, c.err
	}
	for name, pid := range c.byName {
		if pid == id {
			return modkit.Project{ID: pid, OrgID: orgID, Name: name}, nil
		}
	}
	return modkit.Project{}, modkit.ErrNotFound
}

func (c *projectCore) GetProjectByName(_ context.Context, orgID, name string) (modkit.Project, error) {
	if c.err != nil {
		return modkit.Project{}, c.err
	}
	if id, ok := c.byName[name]; ok {
		return modkit.Project{ID: id, OrgID: orgID, Name: name}, nil
	}
	return modkit.Project{}, modkit.ErrNotFound
}

// proxyImporterRepos are the mocked repositories behind the proxy importer. Every lookup finds the stored proxy and
// an LLM provider, and every write succeeds, until a test says otherwise.
type proxyImporterRepos struct {
	proxies   *gwrepomocks.LLMProxyRepositoryMock
	providers *gwrepomocks.LLMProviderRepositoryMock
	artifacts *gwrepomocks.ArtifactRepositoryMock
	core      *projectCore
	project   uuid.UUID
	provider  uuid.UUID
	stored    *gwmodels.LLMProxy // what GetByIDCtx reads
}

func newProxyImporterRepos() *proxyImporterRepos {
	ref := "llm-proxies/stored/upstream-auth"
	r := &proxyImporterRepos{project: uuid.New(), provider: uuid.New()}
	r.stored = &gwmodels.LLMProxy{
		UUID: uuid.New(), ProjectUUID: r.project, Description: "kept", OpenAPISpec: "openapi: 3.0.0", CreatedBy: "alice",
		Configuration: gwmodels.LLMProxyConfig{UpstreamAuth: &gwmodels.UpstreamAuth{SecretRef: &ref}},
	}
	r.core = &projectCore{Core: &gwtest.Core{}, byName: map[string]string{"shop": r.project.String()}}
	r.proxies = &gwrepomocks.LLMProxyRepositoryMock{
		CreateFunc: func(_ context.Context, p *gwmodels.LLMProxy, _, _, _, _ string) error {
			p.UUID = uuid.New()
			return nil
		},
		GetByIDCtxFunc:    func(context.Context, string, string) (*gwmodels.LLMProxy, error) { return r.stored, nil },
		UpdateFunc:        func(*gwmodels.LLMProxy, string, string) error { return nil },
		UpdateRuntimeFunc: func(*gwmodels.LLMProxy, string, string) error { return nil },
	}
	r.proxies.WithTxFunc = func(*gorm.DB) gwrepo.LLMProxyRepository { return r.proxies }
	r.providers = &gwrepomocks.LLMProviderRepositoryMock{
		GetByHandleFunc: func(string, string) (*gwmodels.LLMProvider, error) {
			return &gwmodels.LLMProvider{UUID: r.provider}, nil
		},
	}
	r.providers.WithTxFunc = func(*gorm.DB) gwrepo.LLMProviderRepository { return r.providers }
	r.artifacts = &gwrepomocks.ArtifactRepositoryMock{
		NameVersionTakenFunc: func(string, string, string, *uuid.UUID) (bool, error) { return false, nil },
		MarkImportedFunc:     func(*gorm.DB, string, ...uuid.UUID) error { return nil },
	}
	r.artifacts.WithTxFunc = func(*gorm.DB) gwrepo.ArtifactRepository { return r.artifacts }
	return r
}

func (r *proxyImporterRepos) importer() *proxyImporter {
	return &proxyImporter{proxies: r.proxies, providers: r.providers, artifacts: r.artifacts, core: r.core}
}

// proxyConfig is a pushed LlmProxy for the project named project ("" for none), as an annotation.
func proxyConfig(t *testing.T, project string, spec any) json.RawMessage {
	t.Helper()
	meta := map[string]any{"name": "shop-proxy"}
	if project != "" {
		meta["annotations"] = map[string]any{importProjectAnnotation: project}
	}
	cfg, err := json.Marshal(map[string]any{
		"apiVersion": "gateway.api-platform.wso2.com/v1", "kind": kindLLMProxy, "metadata": meta, "spec": spec,
	})
	require.NoError(t, err)
	return cfg
}

func importerProxySpec() map[string]any {
	return map[string]any{
		"displayName": "Shop", "version": "v1.0", "context": "/shop", "vhost": "shop.example.com",
		"provider": map[string]any{"id": "acme-gw", "auth": map[string]any{"type": "api-key", "value": "sk-raw"}},
	}
}

func proxyInput(t *testing.T, project string, spec any, existing *gwmodels.Artifact, mode metadataWriteMode) importInput {
	t.Helper()
	return importInput{
		OUID: uuid.NewString(), Handle: "shop-proxy", Config: proxyConfig(t, project, spec), Existing: existing, Mode: mode,
	}
}

func existingProxyArtifact(id uuid.UUID, origin string) *gwmodels.Artifact {
	return &gwmodels.Artifact{UUID: id, Handle: "shop-proxy", Kind: gwmodels.KindLLMProxy, Origin: origin}
}

// A pushed proxy the importer can't read or store is refused with a reason the gateway may see; a store that fails
// is an error only logged.
func TestProxyImporterFailures(t *testing.T) {
	for name, tc := range map[string]struct {
		spec     any
		project  string
		existing bool
		mode     metadataWriteMode
		fail     func(r *proxyImporterRepos)
		want     string // the item error; "" for an error only logged
	}{
		"configuration not an object": {spec: "text", project: "shop", want: "configuration is not a valid LlmProxy"},
		"no provider": {
			spec: map[string]any{"displayName": "Shop", "version": "v1"}, project: "shop",
			want: "LlmProxy needs a displayName, a version and a provider",
		},
		"no project": {want: "LlmProxy needs a project"},
		"unknown project": {
			project: "nowhere", want: `project "nowhere" does not exist in Agent Manager`,
		},
		"project lookup":        {project: "shop", fail: func(r *proxyImporterRepos) { r.core.err = errStoreDown }},
		"project id not a uuid": {project: "shop", fail: func(r *proxyImporterRepos) { r.core.byName["shop"] = "x" }},
		"unknown provider": {
			project: "shop",
			fail: func(r *proxyImporterRepos) {
				r.providers.GetByHandleFunc = func(string, string) (*gwmodels.LLMProvider, error) { return nil, gorm.ErrRecordNotFound }
			},
			want: `LLM provider "acme-gw" does not exist in Agent Manager`,
		},
		"provider lookup": {project: "shop", fail: func(r *proxyImporterRepos) {
			r.providers.GetByHandleFunc = func(string, string) (*gwmodels.LLMProvider, error) { return nil, errStoreDown }
		}},
		"name version lookup": {project: "shop", fail: func(r *proxyImporterRepos) {
			r.artifacts.NameVersionTakenFunc = func(string, string, string, *uuid.UUID) (bool, error) { return false, errStoreDown }
		}},
		"name version taken": {
			project: "shop",
			fail: func(r *proxyImporterRepos) {
				r.artifacts.NameVersionTakenFunc = func(string, string, string, *uuid.UUID) (bool, error) { return true, nil }
			},
			want: `an artifact named "Shop" version "v1.0" already exists in Agent Manager`,
		},
		"create": {project: "shop", fail: func(r *proxyImporterRepos) {
			r.proxies.CreateFunc = func(context.Context, *gwmodels.LLMProxy, string, string, string, string) error { return errStoreDown }
		}},
		"mark imported": {project: "shop", fail: func(r *proxyImporterRepos) {
			r.artifacts.MarkImportedFunc = func(*gorm.DB, string, ...uuid.UUID) error { return errStoreDown }
		}},
		"stored proxy read": {project: "shop", existing: true, mode: skipWorkingCopy, fail: func(r *proxyImporterRepos) {
			r.proxies.GetByIDCtxFunc = func(context.Context, string, string) (*gwmodels.LLMProxy, error) { return nil, errStoreDown }
		}},
		"other project": {
			project: "shop", existing: true, mode: skipWorkingCopy,
			fail: func(r *proxyImporterRepos) { r.stored.ProjectUUID = uuid.New() },
			want: `LLM proxy "shop-proxy" belongs to another project`,
		},
		"name version taken on update": {
			project: "shop", existing: true, mode: writeFullMetadata,
			fail: func(r *proxyImporterRepos) {
				r.artifacts.NameVersionTakenFunc = func(string, string, string, *uuid.UUID) (bool, error) { return true, nil }
			},
			want: `an artifact named "Shop" version "v1.0" already exists in Agent Manager`,
		},
		"update": {project: "shop", existing: true, mode: writeFullMetadata, fail: func(r *proxyImporterRepos) {
			r.proxies.UpdateRuntimeFunc = func(*gwmodels.LLMProxy, string, string) error { return errStoreDown }
		}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newProxyImporterRepos()
			if tc.fail != nil {
				tc.fail(r)
			}
			spec := tc.spec
			if spec == nil {
				spec = importerProxySpec()
			}
			var existing *gwmodels.Artifact
			if tc.existing {
				existing = existingProxyArtifact(r.stored.UUID, gwmodels.OriginGatewayAPI)
			}

			_, err := r.importer().apply(context.Background(), nil, proxyInput(t, tc.project, spec, existing, tc.mode))

			require.Error(t, err)
			assert.Equal(t, tc.want, itemErrorText(err))
			if tc.want == "" {
				assert.NotContains(t, err.Error(), "sk-raw")
			}
		})
	}
}

// The project may be named by label, when no annotation carries it, and by id.
func TestProxyImporterResolvesProject(t *testing.T) {
	r := newProxyImporterRepos()
	imp := r.importer()
	cfg := func(meta map[string]any) importMetadata {
		var doc proxyImportDoc
		raw, err := json.Marshal(map[string]any{"metadata": meta})
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(raw, &doc))
		return doc.Metadata
	}
	for name, meta := range map[string]map[string]any{
		"annotation": {"annotations": map[string]any{importProjectAnnotation: "shop"}},
		"label":      {"labels": map[string]any{importProjectLabel: "shop"}},
		"id":         {"annotations": map[string]any{importProjectAnnotation: r.project.String()}},
		"annotation before label": {
			"annotations": map[string]any{importProjectAnnotation: "shop"}, "labels": map[string]any{importProjectLabel: "nowhere"},
		},
	} {
		id, err := imp.resolveProject(context.Background(), "ou", cfg(meta))
		require.NoError(t, err, name)
		assert.Equal(t, r.project, id, name)
	}
}

// A new proxy is created by the gateway in its project and marked imported, and its deployment content holds the
// sealed reference the repository left in place of the pushed credential.
func TestProxyImporterCreates(t *testing.T) {
	r := newProxyImporterRepos()
	r.proxies.CreateFunc = func(_ context.Context, p *gwmodels.LLMProxy, _, _, _, _ string) error {
		p.UUID = uuid.New()
		ref := "llm-proxies/" + p.UUID.String() + "/upstream-auth"
		p.Configuration.UpstreamAuth.SecretRef, p.Configuration.UpstreamAuth.Value = &ref, nil
		return nil
	}
	in := proxyInput(t, "shop", importerProxySpec(), nil, writeFullMetadata)

	out, err := r.importer().apply(context.Background(), nil, in)

	require.NoError(t, err)
	created := r.proxies.CreateCalls()[0]
	assert.Equal(t, "shop-proxy", created.Handle)
	assert.Equal(t, importedBy, created.P.CreatedBy)
	assert.Equal(t, r.project, created.P.ProjectUUID)
	assert.Equal(t, r.provider, created.P.ProviderUUID)
	assert.Equal(t, r.provider.String(), created.P.Configuration.Provider)
	assert.Equal(t, proxyRef(in.OUID, created.P.UUID, "shop-proxy"), out.Deployed)
	require.Len(t, r.artifacts.MarkImportedCalls(), 1)
	assert.Equal(t, []uuid.UUID{created.P.UUID}, r.artifacts.MarkImportedCalls()[0].Ids)
	assert.Nil(t, r.artifacts.NameVersionTakenCalls()[0].Except)
	assert.NotContains(t, string(out.Content), "sk-raw")
	assert.Contains(t, string(out.Content), "llm-proxies/"+created.P.UUID.String()+"/upstream-auth")
}

// A newer push over an import writes only its runtime; the import's own name and version are not a clash.
func TestProxyImporterUpdatesAnImport(t *testing.T) {
	r := newProxyImporterRepos()
	in := proxyInput(t, "shop", importerProxySpec(), existingProxyArtifact(r.stored.UUID, gwmodels.OriginGatewayAPI), writeFullMetadata)

	out, err := r.importer().apply(context.Background(), nil, in)

	require.NoError(t, err)
	assert.Empty(t, r.proxies.CreateCalls())
	assert.Empty(t, r.artifacts.MarkImportedCalls(), "only what the import creates is marked")
	assert.Empty(t, r.proxies.UpdateCalls(), "a push never writes the description or OpenAPI spec")
	require.Len(t, r.proxies.UpdateRuntimeCalls(), 1)
	updated := r.proxies.UpdateRuntimeCalls()[0].P
	assert.Equal(t, r.stored.UUID, updated.UUID)
	assert.Equal(t, r.provider, updated.ProviderUUID)
	assert.Equal(t, "alice", updated.CreatedBy)
	assert.Equal(t, &r.stored.UUID, r.artifacts.NameVersionTakenCalls()[0].Except)
	assert.Equal(t, r.stored.UUID, out.Deployed.ArtifactUUID)
}

// With a push no newer than the working copy, nothing is written. The deployment is the push, with the stored
// credential reference.
func TestProxyImporterWritesNothingForAnOlderPush(t *testing.T) {
	r := newProxyImporterRepos()
	in := proxyInput(t, "shop", importerProxySpec(), existingProxyArtifact(r.stored.UUID, gwmodels.OriginGatewayAPI),
		skipWorkingCopy)

	out, err := r.importer().apply(context.Background(), nil, in)

	require.NoError(t, err)
	assert.Empty(t, r.proxies.CreateCalls())
	assert.Empty(t, r.proxies.UpdateCalls())
	assert.Empty(t, r.artifacts.MarkImportedCalls())
	assert.Empty(t, r.artifacts.NameVersionTakenCalls())
	assert.Equal(t, proxyRef(in.OUID, r.stored.UUID, "shop-proxy"), out.Deployed)
	assert.NotContains(t, string(out.Content), "sk-raw")
	assert.Contains(t, string(out.Content), "llm-proxies/stored/upstream-auth")
	assert.Contains(t, string(out.Content), "shop.example.com", "the content is what the gateway runs")
}

func TestProxyImporterDeployed(t *testing.T) {
	imp := newProxyImporterRepos().importer()
	ouID, id := uuid.NewString(), uuid.New()

	_, ok, err := imp.deployed(context.Background(), nil, importInput{OUID: ouID})
	require.NoError(t, err)
	assert.False(t, ok)

	ref, ok, err := imp.deployed(context.Background(), nil,
		importInput{OUID: ouID, Existing: existingProxyArtifact(id, gwmodels.OriginControlPlane)})
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, proxyRef(ouID, id, "shop-proxy"), ref)
	assert.Equal(t, gwmodels.KindLLMProxy, imp.artifactKind())
}

func TestNewArtifactImportServiceRegistersProxies(t *testing.T) {
	svc := NewArtifactImportService(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)

	require.Contains(t, svc.importers, kindLLMProxy)
	assert.Equal(t, gwmodels.KindLLMProxy, svc.importers[kindLLMProxy].artifactKind())
}
